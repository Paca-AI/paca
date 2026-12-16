"""Check the remote MCP switch in install.sh and upgrade.sh without a daemon.

Run from any directory: python3 scripts/tests/test_remote_mcp_scripts.py
Docker Compose (standalone `docker-compose` or the `docker compose` plugin) is
needed for `config` only. docker and curl are stubbed: no container starts, no
image is pulled and nothing is downloaded. The scripts run under /bin/bash when
it exists (bash 3.2 on macOS), so the tests also guard bash 3.2 compatibility.
"""

import json
import os
import re
import shutil
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BASH = "/bin/bash" if os.path.exists("/bin/bash") else "bash"
SECRET = re.compile(r"^[a-f0-9]{64}$")

DOCKER_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$DOCKER_CALLS"
case "$1" in
  info|pull|rmi) exit 0 ;;
  image) exit 1 ;;
  compose)
    shift
    while [[ "${1:-}" == --env-file || "${1:-}" == --profile ]]; do shift 2; done
    case "$1" in
      version|pull) exit 0 ;;
      rm) # like Compose: naming a service the file does not have is an error
        grep -q "^  ${!#}:" docker-compose.yml || { echo "no such service: ${!#}" >&2; exit 1; } ;;
      ps) printf '%s\n' web postgres valkey ;;
      images) exit 0 ;;
      up) $REAL_COMPOSE --env-file .env config --format json > "$COMPOSE_CONFIG" ;;
      *) echo "unexpected compose operation: $1" >&2; exit 1 ;;
    esac
    ;;
  *) echo "unexpected docker operation: $1" >&2; exit 1 ;;
esac
"""

CURL_STUB = r"""#!/usr/bin/env bash
set -euo pipefail
url=""; dest=""
while (($#)); do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    --retry) shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  */docker-compose.yml) cp "$COMPOSE_SRC" "$dest" ;;
  */Caddyfile) cp "$PACA_SOURCE/deploy/caddy/Caddyfile" "$dest" ;;
  *) echo "unexpected download" >&2; exit 1 ;;
esac
"""


def real_compose():
    if shutil.which("docker-compose"):
        return shutil.which("docker-compose")
    docker = shutil.which("docker")
    if docker:
        subprocess.run([docker, "compose", "version"], check=True, capture_output=True)
        return f"{docker} compose"
    raise RuntimeError("Docker Compose is required (no daemon needed)")


class RemoteMcpScriptTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="paca-mcp-scripts-")
        self.addCleanup(self.tmp.cleanup)
        self.work = Path(self.tmp.name)
        self.dir = self.work / "install"
        (self.dir / "caddy").mkdir(parents=True)
        self.compose_src = ROOT / "deploy/docker-compose.prod.yml"
        shutil.copy(self.compose_src, self.dir / "docker-compose.yml")
        shutil.copy(ROOT / "deploy/caddy/Caddyfile", self.dir / "caddy/Caddyfile")
        bin_dir = self.work / "bin"
        bin_dir.mkdir()
        for name, source in (("docker", DOCKER_STUB), ("curl", CURL_STUB)):
            script = bin_dir / name
            script.write_text(source)
            script.chmod(0o755)
        self.calls = self.work / "docker-calls.log"
        self.config = self.work / "compose.json"
        self.env = {
            "PATH": f"{bin_dir}:{os.environ['PATH']}",
            "PACA_SOURCE": str(ROOT),
            "COMPOSE_SRC": str(self.compose_src),
            "REAL_COMPOSE": real_compose(),
            "DOCKER_CALLS": str(self.calls),
            "COMPOSE_CONFIG": str(self.config),
            "PACA_DIR": str(self.dir),
            "PACA_YES": "1",
            "PACA_START": "yes",
            "PACA_AGENT_RUNNER": "no",
            "PACA_PRUNE_IMAGES": "no",
            "PACA_ADDRESS": "paca.example.com",
            "ADMIN_PASSWORD": "fixture-password",
            "ENCRYPTION_KEY": "0" * 64,
        }
        for key in ("HOME", "DOCKER_CONFIG", "TMPDIR"):
            if key in os.environ:
                self.env[key] = os.environ[key]
        self.calls.write_text("")

    # -- helpers ---------------------------------------------------------

    def run_script(self, name, expect=0, **overrides):
        self.calls.write_text("")
        env = {**self.env, **overrides}
        result = subprocess.run(
            [BASH, str(ROOT / "scripts" / name)],
            env=env,
            capture_output=True,
            text=True,
            timeout=60,
        )
        out = result.stdout + result.stderr
        if expect == 0:
            self.assertEqual(result.returncode, 0, out)
        else:
            self.assertNotEqual(result.returncode, 0, out)
        return out

    def install(self, **kw):
        return self.run_script("install.sh", **kw)

    def upgrade(self, **kw):
        return self.run_script("upgrade.sh", **kw)

    @property
    def env_file(self):
        return self.dir / ".env"

    def value(self, name):
        for line in self.env_file.read_text().splitlines():
            if line.startswith(f"{name}="):
                return line.split("=", 1)[1]
        return None

    def keys(self):
        return {
            line.split("=", 1)[0]
            for line in self.env_file.read_text().splitlines()
            if "=" in line and not line.startswith("#")
        }

    def listing(self):
        return sorted(p.name for p in self.dir.iterdir())

    def services(self):
        return json.loads(self.config.read_text())["services"]

    def edit_env(self, old, new):
        text = self.env_file.read_text()
        self.assertIn(old, text)
        self.env_file.write_text(text.replace(old, new, 1))

    def drop_env_line(self, name):
        self.env_file.write_text(
            "".join(
                line
                for line in self.env_file.read_text().splitlines(keepends=True)
                if not line.startswith(f"{name}=")
            )
        )

    def assert_mcp_on(self):
        self.assertEqual(self.value("MCP_REMOTE"), "on")
        self.assertIn("remote-mcp", self.value("COMPOSE_PROFILES").split(","))
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")
        self.assertRegex(self.value("OAUTH_HMAC_SECRET"), SECRET)

    def assert_mcp_off(self):
        self.assertEqual(self.value("MCP_REMOTE"), "off")
        self.assertNotIn("remote-mcp", (self.value("COMPOSE_PROFILES") or "").split(","))
        self.assertEqual(self.value("OAUTH_ENABLED"), "false")

    def removed_container(self):
        return any(
            "rm -sf mcp-http" in line and "--profile remote-mcp" in line
            for line in self.calls.read_text().splitlines()
        )

    # -- defaults stay as they were ---------------------------------------

    def test_default_install_has_no_mcp_state(self):
        self.install()
        keys = self.keys()
        for name in ("MCP_REMOTE", "COMPOSE_PROFILES", "OAUTH_ENABLED", "OAUTH_HMAC_SECRET"):
            self.assertNotIn(name, keys)
        self.assertNotIn("mcp-http", self.services())
        self.assertEqual(self.services()["gateway"]["environment"]["MCP_REMOTE"], "off")
        self.assertFalse(self.removed_container())

    def test_default_upgrade_changes_nothing(self):
        self.install()
        before = self.env_file.read_bytes()
        listing = self.listing()
        self.upgrade()
        self.upgrade()
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertNotIn("mcp-http", self.services())
        self.assertFalse(self.removed_container())
        self.assertEqual(
            [n for n in self.listing() if n not in listing and not n.startswith(("docker-compose.yml.bak", ".env.bak", "caddy"))],
            [],
        )

    # -- image pin (review bot on #993) -----------------------------------

    def test_install_pins_the_mcp_image(self):
        self.install(PACA_VERSION="v1.2.3")
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:1.2.3")
        self.assertEqual(self.value("PACA_API_IMAGE"), "pacaai/paca-api:1.2.3")

    def test_install_default_mcp_image_follows_the_other_images(self):
        self.install()
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:latest")

    def test_upgrade_repins_the_mcp_image(self):
        self.install(PACA_VERSION="v1.2.3")
        self.upgrade(PACA_VERSION="v2.0.0")
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:2.0.0")
        self.assertEqual(self.value("PACA_API_IMAGE"), "pacaai/paca-api:2.0.0")
        self.assertNotIn("MCP_REMOTE", self.keys())

    # -- enabling ----------------------------------------------------------

    def test_install_can_enable_and_never_prints_the_secret(self):
        out = self.install(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:latest")
        svc = self.services()
        self.assertIn("mcp-http", svc)
        self.assertEqual(svc["gateway"]["environment"]["MCP_REMOTE"], "on")
        self.assertEqual(svc["api"]["environment"]["OAUTH_ENABLED"], "true")
        self.assertIn("https://paca.example.com/mcp", out)
        self.assertFalse(self.removed_container())

    def test_upgrade_can_enable_and_never_prints_the_secret(self):
        self.install()
        out = self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertIn("mcp-http", self.services())

    def test_enable_twice_is_a_no_op_the_second_time(self):
        for script in ("install.sh", "upgrade.sh"):
            with self.subTest(script=script):
                if self.env_file.exists():
                    self.env_file.unlink()
                self.install()
                self.run_script(script, PACA_REMOTE_MCP="yes")
                self.assert_mcp_on()
                first = self.env_file.read_bytes()
                self.run_script(script, PACA_REMOTE_MCP="yes")
                self.assertEqual(self.env_file.read_bytes(), first)

    def test_rerun_without_saying_anything_keeps_it_on(self):
        self.install(PACA_REMOTE_MCP="yes")
        on = self.env_file.read_bytes()
        self.install()
        self.upgrade()
        self.assertEqual(self.env_file.read_bytes(), on)
        self.assertIn("mcp-http", self.services())
        self.assertFalse(self.removed_container())

    def test_enable_keeps_an_existing_secret(self):
        self.install()
        existing = "e" * 48
        self.env_file.write_text(self.env_file.read_text() + f"OAUTH_HMAC_SECRET={existing}\n")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), existing)
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")

    def test_enable_keeps_a_custom_mcp_image_and_pins_a_missing_one(self):
        self.install(PACA_VERSION="v1.2.3")
        self.edit_env("PACA_MCP_IMAGE=pacaai/paca-mcp:1.2.3", "PACA_MCP_IMAGE=registry.test/mcp:custom")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "registry.test/mcp:custom")
        self.drop_env_line("PACA_MCP_IMAGE")
        self.upgrade(PACA_REMOTE_MCP="no")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:1.2.3")

    def test_loopback_http_is_allowed(self):
        self.install(PACA_ADDRESS="localhost", PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("PUBLIC_URL"), "http://localhost")
        self.assert_mcp_on()

    # -- COMPOSE_PROFILES is merged, never overwritten ---------------------

    def test_existing_profiles_are_merged_and_restored(self):
        self.install()
        self.env_file.write_text(self.env_file.read_text() + "COMPOSE_PROFILES=extra,other\n")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("COMPOSE_PROFILES"), "extra,other,remote-mcp")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("COMPOSE_PROFILES"), "extra,other,remote-mcp")
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.value("COMPOSE_PROFILES"), "extra,other")

    def test_profile_in_the_middle_and_quoted_values(self):
        self.install()
        self.env_file.write_text(self.env_file.read_text() + 'COMPOSE_PROFILES="a,remote-mcp,b"\n')
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("COMPOSE_PROFILES").count("remote-mcp"), 1)
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.value("COMPOSE_PROFILES"), "a,b")

    # -- disabling ---------------------------------------------------------

    def test_disable_undoes_everything_but_keeps_the_secret(self):
        self.install(PACA_REMOTE_MCP="yes")
        secret = self.value("OAUTH_HMAC_SECRET")
        out = self.upgrade(PACA_REMOTE_MCP="no")
        self.assert_mcp_off()
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), secret)
        self.assertNotIn(secret, out)
        self.assertIn("kept", out)
        self.assertTrue(self.removed_container())
        self.assertNotIn("mcp-http", self.services())
        self.assertEqual(self.services()["gateway"]["environment"]["MCP_REMOTE"], "off")

    def test_enable_disable_enable_keeps_one_secret(self):
        self.install()
        self.upgrade(PACA_REMOTE_MCP="yes")
        secret = self.value("OAUTH_HMAC_SECRET")
        self.upgrade(PACA_REMOTE_MCP="no")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), secret)
        self.assertIn("mcp-http", self.services())

    def test_install_disables_when_asked_and_removes_the_container(self):
        self.install(PACA_REMOTE_MCP="yes")
        self.install(PACA_REMOTE_MCP="no")
        self.assert_mcp_off()
        self.assertTrue(self.removed_container())

    def test_disable_on_a_default_install_changes_nothing(self):
        self.install()
        before = self.env_file.read_bytes()
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.env_file.read_bytes(), before)

    # -- refusals leave .env alone -----------------------------------------

    def test_http_public_url_is_refused_on_upgrade(self):
        self.install(PACA_HTTPS="no")
        self.assertEqual(self.value("PUBLIC_URL"), "http://paca.example.com")
        before, listing, compose = (
            self.env_file.read_bytes(),
            self.listing(),
            (self.dir / "docker-compose.yml").read_bytes(),
        )
        out = self.upgrade(expect=1, PACA_REMOTE_MCP="yes")
        self.assertIn("https", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertEqual(self.listing(), listing)
        self.assertEqual((self.dir / "docker-compose.yml").read_bytes(), compose)
        self.assertNotIn(" up ", self.calls.read_text())

    def test_http_public_url_is_refused_on_a_fresh_install(self):
        out = self.install(expect=1, PACA_HTTPS="no", PACA_REMOTE_MCP="yes")
        self.assertIn("https", out)
        self.assertFalse(self.env_file.exists())
        self.assertNotIn(" up ", self.calls.read_text())

    def test_http_public_url_is_refused_on_a_kept_env(self):
        self.install(PACA_HTTPS="no")
        before, listing = self.env_file.read_bytes(), self.listing()
        self.install(expect=1, PACA_HTTPS="no", PACA_REMOTE_MCP="yes")
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertEqual(self.listing(), listing)

    def test_urls_that_are_not_https_origins_are_refused(self):
        self.install()
        for url in (
            "http://localhost.example.com",
            "http://10.0.0.5",
            "https://paca.example.com/sub",
            "ftp://paca.example.com",
            "https://user@paca.example.com",
            "https://paca.example.com?x=1",
        ):
            with self.subTest(url=url):
                self.edit_env(f"PUBLIC_URL={self.value('PUBLIC_URL')}\n", f"PUBLIC_URL={url}\n")
                before = self.env_file.read_bytes()
                self.upgrade(expect=1, PACA_REMOTE_MCP="yes")
                self.assertEqual(self.env_file.read_bytes(), before)

    def test_https_origins_and_loopback_are_accepted(self):
        self.install()
        for url in ("https://paca.example.com:8443", "https://paca.example.com/", "http://127.0.0.1:8080", "http://[::1]"):
            with self.subTest(url=url):
                if self.value("MCP_REMOTE"):
                    self.upgrade(PACA_REMOTE_MCP="no")
                self.edit_env(f"PUBLIC_URL={self.value('PUBLIC_URL')}\n", f"PUBLIC_URL={url}\n")
                self.upgrade(PACA_REMOTE_MCP="yes")
                self.assert_mcp_on()

    def test_a_release_without_the_service_is_refused(self):
        self.install()
        old = self.work / "old-compose.yml"
        old.write_text(self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n"))
        before, compose = self.env_file.read_bytes(), (self.dir / "docker-compose.yml").read_bytes()
        listing = self.listing()
        out = self.upgrade(expect=1, PACA_REMOTE_MCP="yes", COMPOSE_SRC=str(old))
        self.assertIn("does not include the remote MCP", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertEqual((self.dir / "docker-compose.yml").read_bytes(), compose)
        self.assertEqual(self.listing(), listing)

    def test_disable_works_on_a_release_without_the_service(self):
        # Compose fails on `rm mcp-http` when the file has no such service,
        # which would stop the script before `up`.
        self.install(PACA_REMOTE_MCP="yes")
        old = self.work / "old-compose.yml"
        old.write_text(
            self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n")
        )
        self.env["COMPOSE_SRC"] = str(old)
        out = self.upgrade(PACA_REMOTE_MCP="no")
        self.assert_mcp_off()
        self.assertIn("mcp-http container", out)
        self.assertIn("up -d", self.calls.read_text())

    def test_install_with_an_old_compose_file_is_refused(self):
        (self.dir / "docker-compose.yml").write_text(
            self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n")
        )
        out = self.install(expect=1, PACA_REMOTE_MCP="yes")
        self.assertIn("does not include the remote MCP", out)
        self.assertFalse(self.env_file.exists())

    def test_a_too_short_existing_secret_is_refused(self):
        self.install()
        self.env_file.write_text(self.env_file.read_text() + "OAUTH_HMAC_SECRET=short\n")
        before = self.env_file.read_bytes()
        out = self.upgrade(expect=1, PACA_REMOTE_MCP="yes")
        self.assertIn("32 bytes", out)
        self.assertNotIn("short\n", out)
        self.assertEqual(self.env_file.read_bytes(), before)

    def test_an_unknown_switch_value_is_refused(self):
        self.install()
        before = self.env_file.read_bytes()
        out = self.upgrade(expect=1, PACA_REMOTE_MCP="maybe")
        self.assertIn("PACA_REMOTE_MCP", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.install(expect=1, PACA_REMOTE_MCP="maybe")

    # -- .env hygiene --------------------------------------------------------

    def test_mode_and_comments_are_kept(self):
        self.install()
        for mode in (0o600, 0o644):
            with self.subTest(mode=oct(mode)):
                self.env_file.chmod(mode)
                comments = [l for l in self.env_file.read_text().splitlines() if l.startswith("#") and "Remote MCP" not in l]
                self.upgrade(PACA_REMOTE_MCP="yes")
                self.assert_mcp_on()
                self.assertEqual(stat.S_IMODE(self.env_file.stat().st_mode), mode)
                self.upgrade(PACA_REMOTE_MCP="no")
                self.assert_mcp_off()
                self.assertEqual(stat.S_IMODE(self.env_file.stat().st_mode), mode)
                kept = [l for l in self.env_file.read_text().splitlines() if l.startswith("#") and "Remote MCP" not in l]
                self.assertEqual(kept, comments)

    def test_an_env_without_a_final_newline_still_gets_clean_lines(self):
        self.install()
        self.env_file.write_text(self.env_file.read_text().rstrip("\n"))
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertEqual(self.value("LOG_LEVEL"), "info")


if __name__ == "__main__":
    unittest.main(verbosity=2)
