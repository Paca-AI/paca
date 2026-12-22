"""Check the optional remote MCP service in the prod and dev Compose files.

Run from any directory: python3 scripts/tests/test_compose_remote_mcp.py
Needs Docker Compose (the `docker compose` plugin or `docker-compose`). Only
`config` runs; no daemon and no image pull.
"""

import json
import os
import shutil
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PROD = ROOT / "deploy/docker-compose.prod.yml"
DEV = ROOT / "deploy/docker-compose.dev.yml"
# Variables the prod file requires with ${VAR:?}.
REQUIRED = {
    "POSTGRES_PASSWORD": "x",
    "STORAGE_ACCESS_KEY_ID": "x",
    "STORAGE_SECRET_ACCESS_KEY": "x",
    "VALKEY_PASSWORD": "x",
    "JWT_SECRET": "x",
    "ADMIN_PASSWORD": "x",
}


def compose(file, profile=False, **env):
    if shutil.which("docker-compose"):
        cmd = ["docker-compose"]
    else:
        cmd = ["docker", "compose"]
    cmd += ["-f", str(file)] + (["--profile", "remote-mcp"] if profile else []) + ["config", "--format", "json"]
    # Empty strings must reach Compose, so build the environment by hand.
    base = {k: v for k, v in os.environ.items() if k not in ("MCP_REMOTE", "PUBLIC_URL", "COMPOSE_PROFILES")}
    base.update(REQUIRED if file == PROD else {})
    base.update(env)
    out = subprocess.run(cmd, env=base, capture_output=True, text=True, cwd=file.parent)
    if out.returncode:
        raise AssertionError(out.stderr)
    return json.loads(out.stdout)["services"]


class ProdComposeTests(unittest.TestCase):
    def test_service_is_a_plain_service_not_a_profile(self):
        # It is switched with --scale like the other optional services.
        svc = compose(PROD, PUBLIC_URL="https://paca.example.com")["mcp-http"]
        self.assertNotIn("profiles", svc)

    def test_missing_public_url_does_not_break_an_install(self):
        compose(PROD)  # no PUBLIC_URL at all

    def test_service_is_locked_down(self):
        svc = compose(PROD, PUBLIC_URL="https://p.example.com")["mcp-http"]
        self.assertNotIn("ports", svc)
        self.assertEqual(svc["environment"]["PACA_MCP_PUBLIC_URL"], "https://p.example.com")
        self.assertEqual(
            svc["environment"]["PACA_MCP_RESOURCE_METADATA_URL"],
            "https://p.example.com/.well-known/oauth-protected-resource/mcp",
        )
        self.assertEqual(svc["environment"]["PACA_API_URL"], "http://api:8080")
        self.assertNotIn("OAUTH_HMAC_SECRET", svc["environment"])
        self.assertNotIn("PACA_API_KEY", svc["environment"])

    def test_oauth_is_off_with_no_secret_by_default(self):
        env = compose(PROD)["api"]["environment"]
        self.assertEqual(env["OAUTH_ENABLED"], "false")
        self.assertEqual(env["OAUTH_HMAC_SECRET"], "")

    def test_gateway_mcp_remote_defaults_to_off(self):
        # An empty value must become "off": Caddy's own default ignores empty.
        for value, want in [(None, "off"), ("", "off"), ("off", "off"), ("on", "on")]:
            with self.subTest(value=value):
                env = {} if value is None else {"MCP_REMOTE": value}
                self.assertEqual(compose(PROD, **env)["gateway"]["environment"]["MCP_REMOTE"], want)


class DevComposeTests(unittest.TestCase):
    def test_service_is_absent_without_the_profile(self):
        self.assertNotIn("mcp-http", compose(DEV))

    def test_profile_adds_the_service(self):
        svc = compose(DEV, profile=True)["mcp-http"]
        self.assertNotIn("ports", svc)
        self.assertNotIn("OAUTH_HMAC_SECRET", svc["environment"])

    def test_gateway_mcp_remote_defaults_to_off(self):
        for value, want in [(None, "off"), ("", "off"), ("on", "on")]:
            with self.subTest(value=value):
                env = {} if value is None else {"MCP_REMOTE": value}
                self.assertEqual(compose(DEV, **env)["gateway"]["environment"]["MCP_REMOTE"], want)


class DevComposeExposureTests(unittest.TestCase):
    def test_data_services_listen_on_loopback_only(self):
        # Their credentials are absent or public (GHSA-crhx-xhhf-v6v8).
        services = compose(DEV)
        for name in ("postgres", "valkey", "rustfs"):
            for port in services[name].get("ports", []):
                with self.subTest(service=name, port=port["target"]):
                    self.assertEqual(port.get("host_ip"), "127.0.0.1")


if __name__ == "__main__":
    unittest.main()
