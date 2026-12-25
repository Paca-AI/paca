"""Render the Helm chart and check when the API gets OAuth sign-in.

Run from any directory: python3 scripts/tests/test_helm_oauth.py
Helm 3 is required. The chart's subcharts are dropped from a temporary copy, so
nothing is downloaded and no cluster is needed.
"""

import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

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
        "storageAccessKeyId",
        "storageSecretAccessKey",
    )
]
SIGNING = f"secrets.oauthHmacSecret={'x' * 64}"
HTTPS = "publicUrl=https://paca.example.com"
OWN_SECRET = "secrets.existingSecret=mine"


class OAuthSignInTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.chart = Path(tmp.name) / "paca"
        shutil.copytree(CHART, cls.chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
        chart_yaml = cls.chart / "Chart.yaml"
        chart_yaml.write_text(chart_yaml.read_text().split("\ndependencies:")[0] + "\n")

    def helm(self, *values):
        args = ["helm", "template", "paca", str(self.chart)]
        for value in [*REQUIRED, *values]:
            args += ["--set", value]
        return subprocess.run(args, capture_output=True, text=True, check=False)

    def api(self, *values):
        """Return the rendered API Deployment."""
        out = self.helm(*values)
        self.assertEqual(out.returncode, 0, out.stderr)
        docs = out.stdout.split("\n---")
        return next(d for d in docs if "# Source: paca/templates/api/deployment.yaml" in d)

    def test_off_without_a_signing_secret(self):
        self.assertNotIn("OAUTH_ENABLED", self.api(HTTPS))

    def test_a_signing_secret_on_https_turns_it_on(self):
        self.assertIn("OAUTH_ENABLED", self.api(HTTPS, SIGNING))

    def test_a_signing_secret_on_plain_http_leaves_it_off(self):
        self.assertNotIn("OAUTH_ENABLED", self.api("publicUrl=http://paca.lan", SIGNING))

    def test_an_own_secret_is_left_alone(self):
        # Its keys cannot be read, and a missing one would stop the API pods.
        self.assertNotIn("OAUTH_ENABLED", self.api(HTTPS, OWN_SECRET))

    def test_oauth_enabled_turns_it_on_with_an_own_secret(self):
        api = self.api(HTTPS, OWN_SECRET, "oauth.enabled=true")
        self.assertIn("OAUTH_ENABLED", api)
        self.assertRegex(api, r"name: mine\s+key: OAUTH_HMAC_SECRET\n")

    def test_oauth_enabled_needs_a_url_the_api_accepts(self):
        out = self.helm("publicUrl=http://paca.lan", OWN_SECRET, "oauth.enabled=true")
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("publicUrl must be an https origin", out.stderr)


if __name__ == "__main__":
    unittest.main()
