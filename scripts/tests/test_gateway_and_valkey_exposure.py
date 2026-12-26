"""Check the internal gateway port and the Valkey password are not exposed.

The gateway's :8080 serves plugin bundles to in-cluster callers only, so a
LoadBalancer or NodePort gateway Service must not publish it. The bundled
Valkey must get its password without it appearing in a command line.

Run from any directory: python3 scripts/tests/test_gateway_and_valkey_exposure.py
Needs Helm 3 and Docker (with Compose and valkey/valkey:8-alpine). The chart's
subcharts are dropped from a temporary copy, so nothing is downloaded for it and
no cluster is needed.
"""

import json
import os
import re
import shutil
import subprocess
import tempfile
import textwrap
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / "deploy" / "helm" / "paca"
COMPOSE = ROOT / "deploy" / "docker-compose.prod.yml"
IMAGE = "valkey/valkey:8-alpine"
# Everything a config line treats specially, plus what a shell would expand.
PASSWORD = """p a"ss\\word#$HOME'`x"""
REQUIRED = [
    f"secrets.{key}={'x' * 64}"
    for key in (
        "jwtSecret",
        "adminPassword",
        "encryptionKey",
        "internalApiKey",
        "postgresPassword",
        "valkeyPassword",
        "storageAccessKeyId",
        "storageSecretAccessKey",
    )
]
# Stands in for valkey-server: reports what it was started with.
FAKE_SERVER = """#!/bin/sh
printf '%s\\n' "$@" > "$OUT/argv"
cat > "$OUT/stdin"
"""


def run(*args, **kwargs):
    return subprocess.run(args, capture_output=True, text=True, timeout=120, **kwargs)


class HelmTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.chart = Path(tmp.name) / "paca"
        shutil.copytree(CHART, cls.chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
        chart_yaml = cls.chart / "Chart.yaml"
        chart_yaml.write_text(chart_yaml.read_text().split("\ndependencies:")[0] + "\n")

    def render(self, *values):
        args = ["helm", "template", "paca", str(self.chart)]
        for value in [*REQUIRED, *values]:
            args += ["--set", value]
        out = run(*args)
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout.split("\n---")

    def services(self, *values):
        """Map each rendered Service's name to (type, ports)."""
        found = {}
        for doc in self.render(*values):
            if not re.search(r"^kind: Service$", doc, re.M):
                continue
            name = re.search(r"^  name: (\S+)", doc, re.M)[1]
            kind = re.search(r"^  type: (\S+)", doc, re.M)
            ports = {int(p) for p in re.findall(r"^\s+- port: (\d+)", doc, re.M)}
            found[name] = (kind[1] if kind else "ClusterIP", ports)
        return found

    def test_public_gateway_service_does_not_publish_the_internal_port(self):
        for kind in ("LoadBalancer", "NodePort"):
            with self.subTest(kind=kind):
                services = self.services(f"gateway.service.type={kind}")
                self.assertEqual(services["paca-gateway"][0], kind)
                self.assertNotIn(8080, services["paca-gateway"][1])
                self.assertEqual(services["paca-gw-internal"], ("ClusterIP", {8080}))

    def test_cluster_ip_gateway_service_keeps_the_old_port(self):
        services = self.services()
        self.assertEqual(services["paca-gateway"], ("ClusterIP", {80, 8080}))
        self.assertEqual(services["paca-gw-internal"], ("ClusterIP", {8080}))

    def test_agent_runner_uses_the_internal_service(self):
        docs = self.render("gateway.service.type=LoadBalancer")
        runner = next(d for d in docs if "templates/agent-runner/deployment.yaml" in d)
        url = re.search(r'name: PACA_GATEWAY_URL\n\s+value: "([^"]+)"', runner)[1]
        self.assertEqual(url, "http://paca-gw-internal.default.svc:8080")

    def valkey_script(self):
        doc = next(d for d in self.render() if "templates/valkey/statefulset.yaml" in d)
        block = re.search(r"command:\n\s+- sh\n\s+- -c\n\s+- \|\n(.*?)\n\s+env:", doc, re.S)
        self.assertIsNotNone(block, "valkey must start from a shell script:\n" + doc)
        return textwrap.dedent(block[1])

    def test_valkey_password_is_not_an_argument(self):
        check_argv(self, self.valkey_script())

    def test_valkey_requires_exactly_that_password(self):
        check_server(self, self.valkey_script())


class ComposeTest(unittest.TestCase):
    def valkey_script(self):
        env = {**os.environ, "VALKEY_PASSWORD": "x", "POSTGRES_PASSWORD": "x",
               "ADMIN_PASSWORD": "x", "JWT_SECRET": "x", "ENCRYPTION_KEY": "x",
               "INTERNAL_API_KEY": "x", "AGENT_API_KEY": "x",
               "STORAGE_ACCESS_KEY_ID": "x", "STORAGE_SECRET_ACCESS_KEY": "x"}
        out = run("docker", "compose", "-f", str(COMPOSE), "config", "--format", "json", env=env)
        self.assertEqual(out.returncode, 0, out.stderr)
        command = json.loads(out.stdout)["services"]["valkey"]["command"]
        self.assertEqual(command[:2], ["sh", "-c"])
        # `config` prints a literal $ escaped, as the file has it.
        return command[2].replace("$$", "$")

    def test_valkey_password_is_not_an_argument(self):
        check_argv(self, self.valkey_script())

    def test_valkey_requires_exactly_that_password(self):
        check_server(self, self.valkey_script())


def check_argv(test, script):
    with tempfile.TemporaryDirectory() as tmp:
        fake = Path(tmp) / "valkey-server"
        fake.write_text(FAKE_SERVER)
        fake.chmod(0o755)
        # A script may start the server through the image's entrypoint.
        entrypoint = Path(tmp) / "docker-entrypoint.sh"
        entrypoint.write_text('#!/bin/sh\nexec "$@"\n')
        entrypoint.chmod(0o755)
        env ={"PATH": f"{tmp}:{os.environ['PATH']}", "OUT": tmp, "VALKEY_PASSWORD": PASSWORD}
        out = run("sh", "-c", script, env=env)
        test.assertEqual(out.returncode, 0, out.stderr)
        argv = (Path(tmp) / "argv").read_text()
        test.assertNotIn("word#", argv, "the password is on the command line")
        test.assertIn("requirepass ", (Path(tmp) / "stdin").read_text())


def check_server(test, script):
    """Start the real server with the script and sign in with the password."""
    name = f"paca-valkey-{uuid.uuid4().hex[:8]}"
    out = run("docker", "run", "-d", "--name", name, "--memory", "128m",
              "-e", "VALKEY_PASSWORD", IMAGE, "sh", "-c", script,
              env={**os.environ, "VALKEY_PASSWORD": PASSWORD})
    test.assertEqual(out.returncode, 0, out.stderr)
    test.addCleanup(run, "docker", "rm", "-f", "-v", name)
    ping = ["docker", "exec", name, "sh", "-c"]
    for _ in range(50):
        authed = run(*ping, 'REDISCLI_AUTH="$VALKEY_PASSWORD" valkey-cli ping').stdout.strip()
        if authed == "PONG":
            break
        time.sleep(0.2)
    test.assertEqual(authed, "PONG", run("docker", "logs", name).stdout)
    test.assertIn("NOAUTH", run(*ping, "valkey-cli ping").stdout)
    # No shell is left between the runtime and the server: SIGTERM stops it
    # cleanly (a kill after the timeout would exit 137).
    run("docker", "stop", "-t", "10", name)
    test.assertEqual(run("docker", "inspect", "-f", "{{.State.ExitCode}}", name).stdout.strip(), "0")


if __name__ == "__main__":
    unittest.main()
