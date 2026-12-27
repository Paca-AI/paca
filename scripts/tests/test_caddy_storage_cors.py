"""Check that the gateway answers CORS for the object-storage path.

The web app uploads avatars and files with a PUT straight to a presigned URL on
/storage/..., from the web app's own origin. When that origin differs from
STORAGE_PUBLIC_URL the browser first sends a preflight OPTIONS, and it needs
Access-Control-Allow-* headers on /storage/* to continue. The presigned URL is
the credential (no cookies), so the gateway answers with "*".

Run from any directory: python3 scripts/tests/test_caddy_storage_cors.py
Needs Docker (caddy:2-alpine). Starts small containers on a private network and
removes them again.
"""

import subprocess
import time
import unittest
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
FILES = ["deploy/caddy/Caddyfile", "deploy/caddy/Caddyfile.dev", "deploy/helm/paca/files/Caddyfile"]
IMAGE = "caddy:2-alpine"
PREFIX = f"paca-cors-{uuid.uuid4().hex[:8]}"
ORIGIN = "http://app.test"
UPSTREAM = """
:8080, :3000, :9000 {
	respond "ok"
}
"""


def docker(*args, check=True, input=None):
    return subprocess.run(["docker", *args], capture_output=True, text=True, check=check, timeout=120, input=input)


def start(name, *args, command=()):
    docker("run", "-d", "--name", f"{PREFIX}-{name}", "--memory", "128m", "--network", PREFIX,
           *args, IMAGE, *command)


def parse(raw):
    """(status, headers) of a raw HTTP/1.1 response; headers lower-cased name -> list of values."""
    lines = raw.replace("\r\n", "\n").split("\n")
    status = int(lines[0].split()[1])
    headers = {}
    for line in lines[1:]:
        name, sep, value = line.partition(": ")
        if sep:
            headers.setdefault(name.lower(), []).append(value)
    return status, headers


class StorageCorsTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.addClassCleanup(docker, "network", "rm", PREFIX, check=False)
        docker("network", "create", PREFIX)
        for name in ("upstream", "client", "gateway"):
            cls.addClassCleanup(docker, "rm", "-f", "-v", f"{PREFIX}-{name}", check=False)
        start("upstream", "--network-alias", "rustfs",
              command=["sh", "-c", f"printf '%s' '{UPSTREAM}' > /tmp/Caddyfile && "
                       "exec caddy run --config /tmp/Caddyfile --adapter caddyfile"])
        start("client", command=("sleep", "900"))

    def gateway(self, path):
        docker("rm", "-f", "-v", f"{PREFIX}-gateway", check=False)
        start("gateway", "--network-alias", "gateway", "-e", "SITE_ADDRESS=:80",
              "-v", f"{ROOT / path}:/etc/caddy/Caddyfile:ro")

    def raw(self, request):
        """Send one raw HTTP request from the client container to the gateway; return the response text."""
        for _ in range(50):
            # Keep the connection open after sending, or Caddy logs the request as a client disconnect (499).
            done = docker("exec", "-i", f"{PREFIX}-client", "sh", "-c",
                          "cat > /tmp/req && (cat /tmp/req; sleep 2) | nc gateway 80",
                          input=request, check=False)
            if done.stdout.startswith("HTTP/"):
                return done.stdout
            time.sleep(0.2)
        raise AssertionError(f"no response\n{docker('logs', f'{PREFIX}-gateway', check=False).stderr}")

    def test_storage_preflight_is_answered_for_any_origin(self):
        for f in FILES:
            self.gateway(f)
            with self.subTest(f=f):
                status, h = parse(self.raw(
                    "OPTIONS /storage/paca/a.png HTTP/1.1\r\nHost: gateway\r\n"
                    f"Origin: {ORIGIN}\r\nAccess-Control-Request-Method: PUT\r\n"
                    "Access-Control-Request-Headers: content-type\r\nConnection: close\r\n\r\n"))
                self.assertEqual(status, 204)
                self.assertEqual(h.get("access-control-allow-origin"), ["*"])
                methods = h.get("access-control-allow-methods", [""])[0]
                self.assertIn("PUT", methods.split(", "))
                self.assertEqual(h.get("access-control-allow-headers"), ["*"])

    def test_storage_responses_carry_cors_and_expose_etag(self):
        for f in FILES:
            self.gateway(f)
            with self.subTest(f=f):
                status, h = parse(self.raw(
                    f"GET /storage/paca/a.png HTTP/1.1\r\nHost: gateway\r\nOrigin: {ORIGIN}\r\n"
                    "Connection: close\r\n\r\n"))
                self.assertEqual(status, 200)
                self.assertEqual(h.get("access-control-allow-origin"), ["*"])
                self.assertEqual(h.get("access-control-expose-headers"), ["ETag"])

    def test_other_paths_get_no_cors_headers(self):
        for f in FILES:
            self.gateway(f)
            with self.subTest(f=f):
                _, h = parse(self.raw(
                    f"GET /api/v1/users/me HTTP/1.1\r\nHost: gateway\r\nOrigin: {ORIGIN}\r\n"
                    "Connection: close\r\n\r\n"))
                self.assertNotIn("access-control-allow-origin", h)


if __name__ == "__main__":
    unittest.main()
