"""Check what install-paca-skills.sh will write and fetch for a server or plugin.

Run from any directory: python3 scripts/tests/test_skills_installer_fetch.py
curl and jq are required. A local HTTP server stands in for Paca, reached as
paca.test, and another on 127.0.0.2 for an internal service the script must
never reach (Linux; macOS needs a 127.0.0.2 loopback alias). HOME is a
temporary directory.
"""

import json
import os
import shutil
import subprocess
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SKILL = "---\nname: x\ndescription: d\n---\nbody\n"

# Records https URLs instead of connecting to them; everything else is real,
# with paca.test resolving to the local server.
CURL_STUB = r"""#!/usr/bin/env bash
for arg in "$@"; do
  case "$arg" in
    [Hh][Tt][Tt][Pp][Ss]://*) printf '%s\n' "$arg" >> "$HTTPS_CALLS"; exit 22 ;;
  esac
done
exec "$REAL_CURL" --resolve "paca.test:$API_PORT:127.0.0.1" "$@"
"""


def serve(address, routes, seen):
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            seen.append(self.path)
            status, body = routes.get(self.path, (200, SKILL))
            self.send_response(status)
            if status in (301, 302, 307, 308):
                self.send_header("Location", body)
                body = ""
            self.end_headers()
            self.wfile.write(body.encode())

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer((address, 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


class SkillsInstallerTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="paca-skills-")
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.home = self.work / "a/b/c/home"
        self.home.mkdir(parents=True)
        bin_dir = self.work / "bin"
        bin_dir.mkdir()
        (bin_dir / "curl").write_text(CURL_STUB)
        (bin_dir / "curl").chmod(0o755)
        self.https_calls = self.work / "https-calls"
        self.https_calls.write_text("")
        self.env = {
            "PATH": f"{bin_dir}:{os.environ['PATH']}",
            "HOME": str(self.home),
            "REAL_CURL": shutil.which("curl"),
            "HTTPS_CALLS": str(self.https_calls),
            "PACA_SKILL_PLATFORMS": "claude",
        }
        self.routes, self.internal_routes = {}, {}
        self.seen, self.internal_seen = [], []
        api = serve("127.0.0.1", self.routes, self.seen)
        internal = serve("127.0.0.2", self.internal_routes, self.internal_seen)
        for server in (api, internal):
            self.addCleanup(server.server_close)
            self.addCleanup(server.shutdown)
        self.env["API_PORT"] = str(api.server_address[1])
        self.api = f"paca.test:{api.server_address[1]}"
        self.internal = f"127.0.0.2:{internal.server_address[1]}"

    def install(self, plugins=(), bundled=("paca",), api=None):
        self.routes["/api/v1/skills"] = (
            200,
            json.dumps({"data": {"skills": [{"name": n, "content": SKILL} for n in bundled]}}),
        )
        self.routes["/api/v1/plugins"] = (
            200,
            json.dumps(
                {
                    "data": {
                        "plugins": [
                            {
                                "name": f"com.paca.p{i}",
                                "enabled": True,
                                "manifest": {"skills": {"baseUrl": base, "names": names}},
                            }
                            for i, (base, names) in enumerate(plugins)
                        ]
                    }
                }
            ),
        )
        return subprocess.run(
            ["bash", str(ROOT / "scripts/install-paca-skills.sh")],
            env={**self.env, "PACA_API_URL": f"http://{api or self.api}"},
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=60,
            start_new_session=True,  # no /dev/tty to prompt on
        )

    def installed(self):
        return sorted(str(p.relative_to(self.work)) for p in self.work.rglob("SKILL.md"))

    def skill_path(self, name):
        return f"a/b/c/home/.claude/skills/{name}/SKILL.md"

    def test_skill_names_cannot_leave_the_skill_folder(self):
        result = self.install(
            bundled=("paca", "../../../escaped-bundled", "a/b", "..", "UPPER"),
            plugins=[("/plugins-skills/p", ["../../../escaped-plugin", "good-one"])],
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(
            self.installed(), [self.skill_path("good-one"), self.skill_path("paca")]
        )
        self.assertFalse([p for p in self.seen if ".." in p], self.seen)

    def test_plugin_base_url_cannot_reach_an_internal_service(self):
        for base in (
            f"http://{self.internal}/s",
            f"http://{self.internal}/x@localhost",
            f"http://{self.internal}?@localhost",
            f"http://{self.internal}#@localhost",
            f"http://localhost@{self.internal}",
            f"http://localhost:1\\@{self.internal}",
            f"HTTP://{self.internal}/s",
            f"@{self.internal}",
        ):
            with self.subTest(base=base):
                self.internal_seen.clear()
                result = self.install(plugins=[(base, ["stolen"])])
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertEqual(self.internal_seen, [], result.stdout + result.stderr)
                self.assertNotIn(self.skill_path("stolen"), self.installed())

    def test_redirects_are_checked_too(self):
        self.routes["/plugins-skills/p/stolen/SKILL.md"] = (
            302,
            f"http://{self.internal}/latest/meta-data",
        )
        result = self.install(plugins=[("/plugins-skills/p", ["stolen"])])
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(self.internal_seen, [])
        self.assertNotIn(self.skill_path("stolen"), self.installed())

    def test_redirect_within_the_instance_is_followed(self):
        self.routes["/plugins-skills/p/moved/SKILL.md"] = (302, "/elsewhere/SKILL.md")
        self.install(plugins=[("/plugins-skills/p", ["moved"])])
        self.assertIn("/elsewhere/SKILL.md", self.seen)
        self.assertIn(self.skill_path("moved"), self.installed())

    def test_loopback_is_allowed_only_for_a_loopback_instance(self):
        port = self.env["API_PORT"]
        plugins = [(f"http://localhost:{port}/s", ["loopback"])]
        self.install(plugins=plugins)
        self.assertNotIn(self.skill_path("loopback"), self.installed())
        self.install(plugins=plugins, api=f"127.0.0.1:{port}")
        self.assertIn(self.skill_path("loopback"), self.installed())

    def test_https_base_url_to_a_private_address_is_refused(self):
        bases = [
            "https://127.0.0.1/s",
            "https://127.1/s",
            "https://2130706433/s",
            "https://0x7f000001/s",
            "https://0177.0.0.1/s",
            "https://10.0.0.1./s",
            "https://100.64.0.1/s",
            "https://169.254.169.254/latest",
            "https://localhost./s",
            "https://api.localhost/s",
            "https://[::1]/s",
            "https://[fd00::1]/s",
            "https://[::ffff:127.0.0.1]/s",
            "https://169.254.169.254/@example.com",
            "https://exa%6dple.com/s",
        ]
        self.install(plugins=[(base, ["stolen"]) for base in bases])
        self.assertEqual(self.https_calls.read_text(), "")

    def test_allowed_base_urls_still_work(self):
        self.install(
            plugins=[
                ("/plugins-skills/p", ["relative"]),
                (f"HTTP://PACA.test:{self.env['API_PORT']}/s", ["same-host"]),
                ("https://skills.example.com/s", ["external"]),
                ("https://1.1.1.1/s", ["public-ip"]),
            ]
        )
        for name in ("relative", "same-host"):
            self.assertIn(self.skill_path(name), self.installed())
        self.assertEqual(
            self.https_calls.read_text().split(),
            [
                "https://skills.example.com/s/external/SKILL.md",
                "https://1.1.1.1/s/public-ip/SKILL.md",
            ],
        )


if __name__ == "__main__":
    unittest.main()
