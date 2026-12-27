"""Render the Helm chart and check its pod hardening, and the images behind it.

Run from any directory: python3 scripts/tests/test_helm_pod_security.py
Helm 3 and PyYAML are required. The chart's subcharts are dropped from a
temporary copy, so nothing is downloaded and no cluster is needed.
"""

import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / "deploy" / "helm" / "paca"
# Dummy values for the secrets the chart refuses to render without.
REQUIRED = [
    f"secrets.{key}={'x' * 64}"
    for key in (
        "jwtSecret",
        "adminPassword",
        "encryptionKey",
        "internalApiKey",
        "postgresPassword",
        "valkeyPassword",
        "oauthHmacSecret",
    )
] + ["mcp.enabled=true", "publicUrl=https://paca.example.com"]
WORKLOADS = {"api", "gateway", "web", "realtime", "mcp", "agent-runner", "postgres", "valkey"}
# The data stores' entrypoints start as root and drop to their own user.
ROOT_ENTRYPOINT = {"postgres", "valkey"}
ADDED = {
    "gateway": {"NET_BIND_SERVICE"},
    "web": {"NET_BIND_SERVICE"},
    "postgres": {"CHOWN", "DAC_OVERRIDE", "FOWNER", "SETGID", "SETUID"},
    "valkey": {"CHOWN", "DAC_OVERRIDE", "FOWNER", "SETGID", "SETUID"},
}


class PodSecurityTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.chart = Path(tmp.name) / "paca"
        shutil.copytree(CHART, cls.chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
        chart_yaml = cls.chart / "Chart.yaml"
        chart_yaml.write_text(chart_yaml.read_text().split("\ndependencies:")[0] + "\n")

    def pods(self, *values):
        """Return each workload's pod spec, keyed by component."""
        args = ["helm", "template", "paca", str(self.chart), "--namespace", "paca"]
        for value in [*REQUIRED, *values]:
            args += ["--set", value]
        out = subprocess.run(args, capture_output=True, text=True, check=True).stdout
        return {
            doc["metadata"]["labels"]["app.kubernetes.io/component"]: doc["spec"]["template"]["spec"]
            for doc in yaml.safe_load_all(out)
            if doc and doc["kind"] in ("Deployment", "StatefulSet")
        }

    def test_every_container_is_hardened(self):
        pods = self.pods()
        self.assertEqual(set(pods), WORKLOADS)
        for name, pod in pods.items():
            with self.subTest(name):
                self.assertEqual(pod["securityContext"]["seccompProfile"], {"type": "RuntimeDefault"})
                container = pod["containers"][0]["securityContext"]
                self.assertIs(container["allowPrivilegeEscalation"], False)
                self.assertEqual(container["capabilities"]["drop"], ["ALL"])
                self.assertEqual(set(container["capabilities"].get("add", [])), ADDED.get(name, set()))

    def test_services_run_as_non_root(self):
        for name, pod in self.pods().items():
            if name in ROOT_ENTRYPOINT:
                continue
            with self.subTest(name):
                self.assertIs(pod["securityContext"]["runAsNonRoot"], True)
                self.assertGreater(pod["securityContext"]["runAsUser"], 0)

    def test_only_the_kubernetes_sandbox_backend_gets_a_token(self):
        for name, pod in self.pods().items():
            with self.subTest(name):
                expected = None if name == "agent-runner" else False
                self.assertIs(pod.get("automountServiceAccountToken"), expected)
        runner = self.pods("agentRunner.sandbox.backend=docker")["agent-runner"]
        self.assertIs(runner["automountServiceAccountToken"], False)
        # Root, for the mounted Docker socket.
        self.assertNotIn("runAsUser", runner["securityContext"])

    def test_bundled_rustfs_gets_no_token_and_is_confined(self):
        values = yaml.safe_load((CHART / "values.yaml").read_text())
        self.assertIs(values["rustfs"]["serviceAccount"]["automount"], False)
        profile = values["rustfs"]["podSecurityContext"]["seccompProfile"]
        self.assertEqual(profile, {"type": "RuntimeDefault"})

    def test_plugin_volume_is_handed_to_the_api_user(self):
        pod = self.pods()["api"]
        (init,) = pod["initContainers"]
        api = pod["containers"][0]
        self.assertEqual(init["securityContext"]["runAsUser"], 0)
        self.assertEqual(init["volumeMounts"], api["volumeMounts"])
        ids = f"{pod['securityContext']['runAsUser']}:{pod['securityContext']['runAsGroup']}"
        self.assertIn(f"chown -R {ids} ", init["command"][-1])
        # The image's entrypoint only works when started as root.
        self.assertEqual(api["command"], ["/app/api"])
        dockerfile = (ROOT / "services" / "api" / "Dockerfile").read_text()
        uid, gid = ids.split(":")
        self.assertIn(f"addgroup -S -g {gid} app && adduser -S -u {uid} app", dockerfile)
        self.assertNotIn("initContainers", self.pods("api.plugins.store=s3")["api"])

    def test_gateway_reads_plugins_as_the_api_user_and_binds_low_ports(self):
        pods = self.pods()
        gateway = pods["gateway"]["securityContext"]
        self.assertEqual(gateway["runAsUser"], pods["api"]["securityContext"]["runAsUser"])
        self.assertIn(
            {"name": "net.ipv4.ip_unprivileged_port_start", "value": "0"}, gateway["sysctls"]
        )

    def test_valkey_drops_root_through_the_image_entrypoint(self):
        command = self.pods()["valkey"]["containers"][0]["command"]
        self.assertIn("exec docker-entrypoint.sh valkey-server ", command[-1])

    def test_can_be_turned_off(self):
        for name, pod in self.pods("podSecurity.enabled=false").items():
            with self.subTest(name):
                self.assertNotIn("securityContext", pod)
                self.assertNotIn("initContainers", pod)
                self.assertNotIn("securityContext", pod["containers"][0])
                if name in ("api", "valkey"):
                    self.assertNotIn("docker-entrypoint.sh", str(pod["containers"][0].get("command")))


class DockerfileTest(unittest.TestCase):
    def test_no_download_is_piped_into_a_shell(self):
        for path in ROOT.glob("*/*/Dockerfile*"):
            code = "\n".join(
                line for line in path.read_text().splitlines() if not line.lstrip().startswith("#")
            ).replace("\\\n", " ")
            with self.subTest(str(path.relative_to(ROOT))):
                self.assertIsNone(re.search(r"\b(curl|wget)\b[^;&\n]*\|\s*(ba)?sh\b", code))

    def test_web_image_is_not_root(self):
        dockerfile = (ROOT / "apps" / "web" / "Dockerfile").read_text()
        self.assertIn("\nUSER 10001:10001\n", dockerfile)


if __name__ == "__main__":
    unittest.main()
