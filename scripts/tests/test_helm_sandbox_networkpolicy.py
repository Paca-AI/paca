"""Render the Helm chart and check the NetworkPolicies that isolate sandboxes.

Run from any directory: python3 scripts/tests/test_helm_sandbox_networkpolicy.py
Helm 3 is required. The chart's subcharts are dropped from a temporary copy, so
nothing is downloaded and no cluster is needed.
"""

import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
CHART = ROOT / "deploy" / "helm" / "paca"
TEMPLATE = "templates/agent-runner/sandbox-networkpolicy.yaml"
CONTROL_PLANE = "templates/agent-runner/control-plane-networkpolicy.yaml"
DIND_PORT = 2375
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
        "storageAccessKeyId",
        "storageSecretAccessKey",
        "oauthHmacSecret",
    )
]


class SandboxNetworkPolicyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.chart = Path(tmp.name) / "paca"
        shutil.copytree(CHART, cls.chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
        chart_yaml = cls.chart / "Chart.yaml"
        chart_yaml.write_text(chart_yaml.read_text().split("\ndependencies:")[0] + "\n")

    def render_all(self, template, *values):
        """Return the documents one template rendered."""
        args = ["helm", "template", "paca", str(self.chart), "--namespace", "paca"]
        for value in [*REQUIRED, *values]:
            args += ["--set", value]
        out = subprocess.run(args, capture_output=True, text=True, check=True).stdout
        return [doc for doc in out.split("\n---") if f"# Source: paca/{template}" in doc]

    def render(self, *values):
        """Return the rendered sandbox NetworkPolicy, or None if not rendered."""
        docs = self.render_all(TEMPLATE, *values)
        return docs[0] if docs else None

    def test_default_install_blocks_only_the_dind_port(self):
        policy = self.render()
        self.assertIsNotNone(policy, "no sandbox NetworkPolicy in a default install")
        self.assertIn("namespace: paca-sandbox", policy)
        self.assertIn("paca.ai/managed-by: agent-runner", policy)
        self.assertRegex(policy, r"policyTypes:\s+- Ingress\s+- Egress")
        policy = policy.split("\n  ingress:")[1]
        # A rule with a "from" or without ports would not mean what is read below.
        self.assertNotIn("from:", policy)
        rules = re.findall(r"protocol: (\w+)\s+port: (\d+)\s+endPort: (\d+)", policy)
        self.assertEqual(len(rules), len(re.findall(r"protocol:", policy)))

        allowed = [(int(low), int(high)) for proto, low, high in rules if proto == "TCP"]
        self.assertFalse(any(low <= DIND_PORT <= high for low, high in allowed))
        covered = sum(high - low + 1 for low, high in allowed)
        self.assertEqual(covered, 65535 - 1, "every other TCP port must stay reachable")

    def test_egress_blocks_cloud_metadata(self):
        egress = self.render().split("\n  egress:")[1].split("\n  ingress:")[0]
        v4, v6 = egress.split("cidr: ::/0")
        self.assertIn("169.254.169.254/32", v4.split("cidr: 0.0.0.0/0")[1])
        self.assertIn("fd00:ec2::254/128", v6)
        self.assertNotIn("10.0.0.0/8", egress, "private Git hosts and LLMs stay reachable")
        self.assertRegex(egress, r"port: 53")

    def test_egress_takes_extra_blocked_ranges(self):
        policy = self.render("agentRunner.sandbox.networkPolicy.blockedCIDRs={10.1.0.0/16}")
        self.assertIn("- 10.1.0.0/16", policy)
        self.assertNotIn("169.254.169.254", policy)
        # An empty except list would be left out rather than rendered as null.
        self.assertEqual(policy.count("except:"), 1)

    def test_data_stores_and_agent_runner_refuse_sandboxes(self):
        docs = self.render_all(CONTROL_PLANE)
        self.assertEqual(len(docs), 2)
        stores, rustfs = sorted(docs, key=lambda d: "app.kubernetes.io/name: rustfs" in d)
        self.assertIn("app.kubernetes.io/name: rustfs", rustfs)
        for component in ("postgres", "valkey", "agent-runner"):
            self.assertRegex(stores, rf"- {component}\n")
        # Sandboxes call these two.
        for component in ("api", "gateway"):
            self.assertNotRegex(stores, rf"- {component}\n")
        for doc in docs:
            self.assertIn("namespace: paca\n", doc)
            self.assertRegex(doc, r"operator: NotIn\s+values:\s+- paca-sandbox")
            self.assertRegex(doc, r"key: paca.ai/managed-by\s+operator: DoesNotExist")

    def test_control_plane_policies_can_be_turned_off(self):
        for value in (
            "agentRunner.sandbox.networkPolicy.protectControlPlane=false",
            "agentRunner.sandbox.networkPolicy.enabled=false",
            "agentRunner.sandbox.backend=docker",
            "agentRunner.enabled=false",
        ):
            with self.subTest(value):
                self.assertEqual(self.render_all(CONTROL_PLANE, value), [])

    def test_follows_a_custom_sandbox_namespace(self):
        policy = self.render("agentRunner.sandbox.namespace=sandboxes")
        self.assertIn("namespace: sandboxes", policy)

    def test_not_rendered_when_it_cannot_apply(self):
        for value in (
            "agentRunner.sandbox.networkPolicy.enabled=false",
            "agentRunner.sandbox.backend=docker",
            "agentRunner.enabled=false",
        ):
            with self.subTest(value):
                self.assertIsNone(self.render(value))


if __name__ == "__main__":
    unittest.main()
