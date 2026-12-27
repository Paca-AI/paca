"""Check which client address the gateway hands to the API behind a proxy.

The API rate-limits sign-in per client IP and reads it from the rightmost
X-Forwarded-For entry. So the gateway must send exactly the client's address,
also behind a load balancer, without believing what a client wrote itself.

Run from any directory: python3 scripts/tests/test_caddy_trusted_proxies.py
Needs Docker (caddy:2-alpine). Starts small containers on a private network
(client -> load balancer -> gateway -> echo upstream) and removes them again.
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
FILES = [
    "deploy/caddy/Caddyfile",
    "deploy/caddy/Caddyfile.dev",
    "deploy/helm/paca/files/Caddyfile",
]
IMAGE = "caddy:2-alpine"
PREFIX = f"paca-xff-{uuid.uuid4().hex[:8]}"
SPOOFED = "6.6.6.6"
PATHS = ["/api/v1/auth/login", "/oauth/token", "/.well-known/oauth-authorization-server", "/mcp", "/mcp/healthz"]

# Answers in place of the API and MCP server with the header they would read.
UPSTREAM = """
:8080, :3100 {
	respond "{header.X-Forwarded-For}"
}
"""
# A load balancer that appends to X-Forwarded-For, as nginx ingress (with
# use-forwarded-headers) or a cloud load balancer does.
BALANCER = """
{
	servers {
		trusted_proxies static private_ranges
	}
}
:80 {
	reverse_proxy gateway:80
}
"""


def docker(*args, check=True):
    return subprocess.run(["docker", *args], capture_output=True, text=True, check=check, timeout=120)


def start(name, *args, command=()):
    docker("run", "-d", "--name", f"{PREFIX}-{name}", "--memory", "128m", "--network", PREFIX,
           *args, IMAGE, *command)


def address(name):
    out = docker("inspect", f"{PREFIX}-{name}").stdout
    return json.loads(out)[0]["NetworkSettings"]["Networks"][PREFIX]["IPAddress"]


def caddy_with(config):
    return ["sh", "-c", f"printf '%s' '{config}' > /tmp/Caddyfile && exec caddy run --config /tmp/Caddyfile --adapter caddyfile"]


def forwarded_for(client, target, path, spoof=None):
    """The X-Forwarded-For the upstream received for a request from client."""
    cmd = ["exec", f"{PREFIX}-{client}", "wget", "-qO-", "-T", "5"]
    if spoof:
        cmd += ["--header", f"X-Forwarded-For: {spoof}"]
    return docker(*cmd, f"http://{target}{path}").stdout.strip()


def wait_for(client, target):
    for _ in range(50):
        try:
            forwarded_for(client, target, "/api/ready")
            return
        except subprocess.CalledProcessError:
            time.sleep(0.2)
    raise AssertionError(f"{target} did not answer:\n{docker('logs', f'{PREFIX}-{target}', check=False).stderr}")


class GatewayClientAddressTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.addClassCleanup(docker, "network", "rm", PREFIX, check=False)
        docker("network", "create", PREFIX)
        for name in ("upstream", "balancer", "alice", "bob", "gateway"):
            cls.addClassCleanup(docker, "rm", "-f", "-v", f"{PREFIX}-{name}", check=False)
        start("upstream", "--network-alias", "api", "--network-alias", "mcp-http", command=caddy_with(UPSTREAM))
        for name in ("alice", "bob"):
            start(name, command=("sleep", "600"))
        start("balancer", "--network-alias", "balancer", command=caddy_with(BALANCER))
        cls.alice, cls.bob, cls.balancer = address("alice"), address("bob"), address("balancer")

    def gateway(self, path, trusted):
        """(Re)start the gateway with a real Caddyfile. trusted=None leaves the variable unset."""
        docker("rm", "-f", "-v", f"{PREFIX}-gateway", check=False)
        args = ["--network-alias", "gateway", "-v", f"{ROOT / path}:/etc/caddy/Caddyfile:ro", "-e", "MCP_REMOTE=on"]
        if trusted is not None:
            args += ["-e", f"TRUSTED_PROXIES={trusted}"]
        start("gateway", *args)
        wait_for("alice", "gateway")
        wait_for("alice", "balancer")

    def test_behind_a_trusted_balancer_each_client_has_its_own_address(self):
        for f in FILES:
            self.gateway(f, f"{self.balancer}/32")
            for p in PATHS:
                with self.subTest(f=f, path=p):
                    self.assertEqual(forwarded_for("alice", "balancer", p), self.alice)
                    self.assertEqual(forwarded_for("bob", "balancer", p), self.bob)

    def test_behind_a_trusted_balancer_a_client_cannot_choose_its_address(self):
        for f in FILES:
            self.gateway(f, f"{self.balancer}/32")
            for p in PATHS:
                with self.subTest(f=f, path=p):
                    self.assertEqual(forwarded_for("alice", "balancer", p, spoof=SPOOFED), self.alice)

    def test_a_direct_client_cannot_choose_its_address(self):
        for f in FILES:
            for trusted in (None, "", f"{self.balancer}/32"):
                self.gateway(f, trusted)
                for p in PATHS:
                    with self.subTest(f=f, trusted=trusted, path=p):
                        self.assertEqual(forwarded_for("alice", "gateway", p, spoof=SPOOFED), self.alice)

    def test_no_proxy_is_trusted_by_default(self):
        for f in FILES:
            for trusted in (None, ""):
                self.gateway(f, trusted)
                with self.subTest(f=f, trusted=trusted):
                    self.assertEqual(
                        forwarded_for("alice", "balancer", "/api/v1/auth/login", spoof=SPOOFED), self.balancer
                    )


class DeploySettingTests(unittest.TestCase):
    def test_compose_files_pass_the_variable_to_the_gateway(self):
        required = ("POSTGRES_PASSWORD", "STORAGE_ACCESS_KEY_ID", "STORAGE_SECRET_ACCESS_KEY",
                    "VALKEY_PASSWORD", "JWT_SECRET", "ADMIN_PASSWORD")
        env = {**os.environ, **dict.fromkeys(required, "x")}
        for f in ("deploy/docker-compose.prod.yml", "deploy/docker-compose.dev.yml"):
            for value in ("", "10.0.0.5 192.168.10.0/24"):
                with self.subTest(f=f, value=value):
                    out = subprocess.run(
                        ["docker", "compose", "-f", str(ROOT / f), "config", "--format", "json"],
                        env={**env, "TRUSTED_PROXIES": value}, capture_output=True, text=True, check=True,
                    ).stdout
                    self.assertEqual(json.loads(out)["services"]["gateway"]["environment"]["TRUSTED_PROXIES"], value)

    @unittest.skipUnless(shutil.which("helm"), "Helm is not installed")
    def test_helm_passes_the_value_to_the_gateway(self):
        with tempfile.TemporaryDirectory() as tmp:
            # Without the subcharts, so nothing is downloaded.
            chart = Path(tmp) / "paca"
            shutil.copytree(ROOT / "deploy/helm/paca", chart, ignore=shutil.ignore_patterns("charts", "Chart.lock"))
            meta = chart / "Chart.yaml"
            meta.write_text(meta.read_text().split("\ndependencies:")[0] + "\n")
            secrets = [f"secrets.{k}={'x' * 64}" for k in (
                "jwtSecret", "adminPassword", "encryptionKey", "internalApiKey", "postgresPassword",
                "valkeyPassword", "storageAccessKeyId", "storageSecretAccessKey", "oauthHmacSecret")]
            for extra, want in (([], '""'), (["gateway.trustedProxies=10.244.0.0/16"], '"10.244.0.0/16"')):
                args = ["helm", "template", "paca", str(chart), "--show-only", "templates/gateway/deployment.yaml"]
                for value in secrets + extra:
                    args += ["--set", value]
                with self.subTest(want=want):
                    out = subprocess.run(args, capture_output=True, text=True, check=True).stdout
                    self.assertRegex(out, rf"name: TRUSTED_PROXIES\s+value: {want}\n")


if __name__ == "__main__":
    unittest.main()
