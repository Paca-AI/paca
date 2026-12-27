"""Check the security headers the gateway sends.

The web app gets a Content-Security-Policy that runs no inline script, and HSTS
is sent only on a connection the gateway itself served over TLS, so that a
plain-HTTP install is never pinned to https.

Run from any directory: python3 scripts/tests/test_caddy_security_headers.py
Needs Docker (caddy:2-alpine). Starts small containers on a private network and
removes them again.
"""

import json
import os
import shutil
import subprocess
import tempfile
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
FILES = ["deploy/caddy/Caddyfile", "deploy/helm/paca/files/Caddyfile"]
IMAGE = "caddy:2-alpine"
PREFIX = f"paca-sec-{uuid.uuid4().hex[:8]}"
WEB_PATHS = ["/", "/projects/1", "/oauth/consent", "/assets/app.js"]
OTHER_PATHS = ["/api/v1/users/me", "/storage/paca/a.png"]

UPSTREAM = """
:8080, :3000, :9000 {
	respond "ok"
}
"""


def docker(*args, check=True):
    return subprocess.run(["docker", *args], capture_output=True, text=True, check=check, timeout=120)


def start(name, *args, command=()):
    docker("run", "-d", "--name", f"{PREFIX}-{name}", "--memory", "128m", "--network", PREFIX,
           *args, IMAGE, *command)


class GatewaySecurityHeaderTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.addClassCleanup(docker, "network", "rm", PREFIX, check=False)
        docker("network", "create", PREFIX)
        for name in ("upstream", "client", "gateway"):
            cls.addClassCleanup(docker, "rm", "-f", "-v", f"{PREFIX}-{name}", check=False)
        start("upstream", "--network-alias", "api", "--network-alias", "web", "--network-alias", "rustfs",
              command=["sh", "-c", f"printf '%s' '{UPSTREAM}' > /tmp/Caddyfile && "
                       "exec caddy run --config /tmp/Caddyfile --adapter caddyfile"])
        start("client", command=("sleep", "900"))

    def gateway(self, path, env=None):
        """(Re)start the gateway with a real Caddyfile and these variables."""
        docker("rm", "-f", "-v", f"{PREFIX}-gateway", check=False)
        args = ["--network-alias", "gateway", "--network-alias", "paca.internal", "--network-alias", "paca.localhost",
                "-v", f"{ROOT / path}:/etc/caddy/Caddyfile:ro"]
        for name, value in (env or {}).items():
            args += ["-e", f"{name}={value}"]
        start("gateway", *args)

    def headers(self, url):
        """The response headers of url, lower-cased, as name -> list of values."""
        for _ in range(50):
            done = docker("exec", f"{PREFIX}-client", "wget", "-S", "-qO/dev/null", "-T", "5",
                          "--no-check-certificate", url, check=False)
            if done.returncode == 0:
                break
            time.sleep(0.2)
        else:
            raise AssertionError(f"{url}: {done.stderr}\n{docker('logs', f'{PREFIX}-gateway', check=False).stderr}")
        found = {}
        for line in done.stderr.splitlines():
            name, sep, value = line.strip().partition(": ")
            if sep:
                found.setdefault(name.lower(), []).append(value)
        return found

    def csp(self, url):
        values = self.headers(url).get("content-security-policy", [])
        self.assertEqual(len(values), 1, url)
        return dict((part.split()[0], part.split()[1:]) for part in values[0].split("; "))

    def test_the_web_app_gets_a_policy_without_inline_script(self):
        for f in FILES:
            self.gateway(f)
            for p in WEB_PATHS:
                with self.subTest(f=f, path=p):
                    policy = self.csp(f"http://gateway{p}")
                    self.assertEqual(policy["default-src"], ["'self'"])
                    self.assertIn("https:", policy["script-src"])
                    self.assertNotIn("'unsafe-inline'", policy["script-src"])
                    self.assertEqual(policy["object-src"], ["'none'"])
                    self.assertEqual(policy["frame-ancestors"], ["'none'"])
                    self.assertEqual(policy["base-uri"], ["'self'"])
            for p in OTHER_PATHS:
                with self.subTest(f=f, path=p):
                    self.assertNotIn("content-security-policy", self.headers(f"http://gateway{p}"))

    def test_plugin_script_hosts_are_configurable(self):
        for f in FILES:
            for value, hosts in (("https://cdn.example.com", ["https://cdn.example.com"]), ("", [])):
                self.gateway(f, {"CSP_SCRIPT_SOURCES": value})
                with self.subTest(f=f, value=value):
                    script = self.csp("http://gateway/")["script-src"]
                    self.assertNotIn("https:", script)
                    self.assertEqual([s for s in script if s.startswith("http")], hosts)

    def test_plain_http_never_gets_hsts(self):
        for f in FILES:
            self.gateway(f)
            for p in WEB_PATHS + OTHER_PATHS:
                with self.subTest(f=f, path=p):
                    self.assertNotIn("strict-transport-security", self.headers(f"http://gateway{p}"))

    def test_https_gets_hsts_except_on_localhost(self):
        for f in FILES:
            for site, env, want in (
                ("paca.internal", {}, ["max-age=31536000"]),
                ("paca.internal", {"HSTS_MAX_AGE": "0"}, ["max-age=0"]),
                ("paca.localhost", {}, None),
            ):
                self.gateway(f, {"SITE_ADDRESS": site, **env})
                for p in ("/", "/api/v1/users/me"):
                    with self.subTest(f=f, site=site, env=env, path=p):
                        self.assertEqual(self.headers(f"https://{site}{p}").get("strict-transport-security"), want)


class DeploySettingTests(unittest.TestCase):
    def test_compose_passes_the_variables(self):
        required = ("POSTGRES_PASSWORD", "STORAGE_ACCESS_KEY_ID", "STORAGE_SECRET_ACCESS_KEY",
                    "VALKEY_PASSWORD", "JWT_SECRET", "ADMIN_PASSWORD")
        base = {k: v for k, v in os.environ.items()
                if k not in ("HSTS_MAX_AGE", "CSP_SCRIPT_SOURCES", "CORS_ORIGINS")}
        base.update(dict.fromkeys(required, "x"))
        for extra, gateway, cors in (
            ({}, {"HSTS_MAX_AGE": "31536000", "CSP_SCRIPT_SOURCES": "https:"}, ""),
            ({"HSTS_MAX_AGE": "0", "CSP_SCRIPT_SOURCES": "", "CORS_ORIGINS": "https://a.test"},
             {"HSTS_MAX_AGE": "0", "CSP_SCRIPT_SOURCES": ""}, "https://a.test"),
        ):
            with self.subTest(extra=extra):
                out = subprocess.run(
                    ["docker", "compose", "-f", str(ROOT / "deploy/docker-compose.prod.yml"), "config",
                     "--format", "json"],
                    env={**base, **extra}, capture_output=True, text=True, check=True,
                ).stdout
                services = json.loads(out)["services"]
                for name, value in gateway.items():
                    self.assertEqual(services["gateway"]["environment"][name], value)
                self.assertEqual(services["api"]["environment"]["CORS_ORIGINS"], cors)

    @unittest.skipUnless(shutil.which("helm"), "Helm is not installed")
    def test_helm_passes_the_values(self):
        with tempfile.TemporaryDirectory() as tmp:
            # Without the subcharts, so nothing is downloaded.
            chart = Path(tmp) / "paca"
            shutil.copytree(ROOT / "deploy/helm/paca", chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
            meta = chart / "Chart.yaml"
            meta.write_text(meta.read_text().split("\ndependencies:")[0] + "\n")
            secrets = [f"secrets.{k}={'x' * 64}" for k in (
                "jwtSecret", "adminPassword", "encryptionKey", "internalApiKey", "postgresPassword",
                "valkeyPassword", "storageAccessKeyId", "storageSecretAccessKey", "oauthHmacSecret")]

            def render(template, *extra):
                args = ["helm", "template", "paca", str(chart), "--show-only", template]
                for value in secrets:
                    args += ["--set", value]
                return subprocess.run(args + list(extra), capture_output=True, text=True, check=True).stdout

            gateway = render("templates/gateway/deployment.yaml")
            self.assertRegex(gateway, r'name: HSTS_MAX_AGE\s+value: "31536000"\n')
            self.assertRegex(gateway, r'name: CSP_SCRIPT_SOURCES\s+value: "https:"\n')
            gateway = render("templates/gateway/deployment.yaml",
                             "--set", "gateway.hstsMaxAge=0", "--set-string", "gateway.cspScriptSources=")
            self.assertRegex(gateway, r'name: HSTS_MAX_AGE\s+value: "0"\n')
            self.assertRegex(gateway, r'name: CSP_SCRIPT_SOURCES\s+value: ""\n')
            # An upgrade that reuses an older chart's values has neither key.
            gateway = render("templates/gateway/deployment.yaml",
                             "--set", "gateway.hstsMaxAge=null", "--set", "gateway.cspScriptSources=null")
            self.assertNotIn("HSTS_MAX_AGE", gateway)
            self.assertNotIn("CSP_SCRIPT_SOURCES", gateway)
            self.assertRegex(render("templates/api/deployment.yaml"), r'name: CORS_ORIGINS\s+value: ""\n')


if __name__ == "__main__":
    unittest.main()
