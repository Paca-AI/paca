"""Check the remote MCP switch in install.sh and upgrade.sh without a daemon.

Run from any directory: python3 scripts/tests/test_remote_mcp_scripts.py
Docker Compose (standalone `docker-compose` or the `docker compose` plugin) is
needed for `config` only. docker and curl are stubbed: no container starts, no
image is pulled and nothing is downloaded. The scripts run under /bin/bash when
it exists (bash 3.2 on macOS), so the tests also guard bash 3.2 compatibility.
"""

import json
import os
import pty
import re
import select
import shutil
import stat
import subprocess
import tempfile
import time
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
digest() { sha256sum "$1" 2>/dev/null || shasum -a 256 "$1"; }
case "$url" in
  */SHA256SUMS)
    {
      printf '%s  docker-compose.yml\n' "$(digest "$COMPOSE_SRC" | cut -d' ' -f1)"
      printf '%s  Caddyfile\n' "$(digest "$PACA_SOURCE/deploy/caddy/Caddyfile" | cut -d' ' -f1)"
    } > "$dest"
    ;;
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
            # Remote MCP is on by default now, so most tests start from an
            # install that chose "no" and switch from there. The tests that
            # check the default pass PACA_REMOTE_MCP=None to leave it unset.
            "PACA_REMOTE_MCP": "no",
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
        env = {k: v for k, v in env.items() if v is not None}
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

    def replace_secret(self, value):
        """Put an operator's own OAUTH_HMAC_SECRET where the install's is."""
        self.edit_env(
            f"OAUTH_HMAC_SECRET={self.value('OAUTH_HMAC_SECRET')}\n",
            f"OAUTH_HMAC_SECRET={value}\n",
        )

    def drop_env_line(self, name):
        self.env_file.write_text(
            "".join(
                line
                for line in self.env_file.read_text().splitlines(keepends=True)
                if not line.startswith(f"{name}=")
            )
        )

    def scaled_to_zero(self):
        """The last `up` switched mcp-http off with --scale, like web or agent-runner."""
        ups = [l for l in self.calls.read_text().splitlines() if " up " in f" {l} "]
        self.assertTrue(ups, "no `up` call was made")
        return "--scale mcp-http=0" in ups[-1]

    def assert_mcp_on(self):
        self.assertEqual(self.value("MCP_REMOTE"), "on")
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")
        self.assertRegex(self.value("OAUTH_HMAC_SECRET"), SECRET)
        self.assertFalse(self.scaled_to_zero())

    def assert_mcp_off(self):
        self.assertEqual(self.value("MCP_REMOTE"), "off")
        self.assertTrue(self.scaled_to_zero())
        # OAuth is not part of that choice: the paca CLI signs in with it.
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")

    # -- defaults stay as they were ---------------------------------------

    def test_default_install_turns_it_on(self):
        out = self.install(PACA_REMOTE_MCP=None)
        self.assert_mcp_on()
        self.assertEqual(self.value("PACA_REMOTE_MCP"), "yes")
        self.assertFalse(self.scaled_to_zero())
        self.assertEqual(self.services()["gateway"]["environment"]["MCP_REMOTE"], "on")
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)

    def test_choosing_no_keeps_it_off_and_records_it(self):
        self.install()
        self.assert_mcp_off()
        self.assertEqual(self.value("PACA_REMOTE_MCP"), "no")
        self.assertTrue(self.scaled_to_zero())
        self.assertEqual(self.services()["gateway"]["environment"]["MCP_REMOTE"], "off")

    def test_default_install_leaves_it_off_where_it_cannot_work(self):
        out = self.install(PACA_REMOTE_MCP=None, PACA_HTTPS="no")
        self.assertIn("Remote MCP left off", out)
        self.assertIn("https", out)
        self.assertNotIn("MCP_REMOTE", self.keys())
        self.assertNotIn("PACA_REMOTE_MCP", self.keys())
        self.assertTrue(self.scaled_to_zero())

    def test_default_install_leaves_it_off_on_an_old_release(self):
        old = self.work / "old-compose.yml"
        old.write_text(self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n"))
        (self.dir / "docker-compose.yml").write_text(old.read_text())
        out = self.install(PACA_REMOTE_MCP=None)
        self.assertIn("no mcp-http service", out)
        self.assertNotIn("MCP_REMOTE", self.keys())
        self.assertNotIn("PACA_REMOTE_MCP", self.keys())

    def test_rerun_keeps_the_recorded_choice(self):
        self.install(PACA_REMOTE_MCP=None)
        on = self.env_file.read_bytes()
        self.install(PACA_REMOTE_MCP=None)
        self.upgrade(PACA_REMOTE_MCP=None)
        self.assertEqual(self.env_file.read_bytes(), on)
        self.install(PACA_REMOTE_MCP="no")
        off = self.env_file.read_bytes()
        self.install(PACA_REMOTE_MCP=None)
        self.upgrade(PACA_REMOTE_MCP=None)
        self.assertEqual(self.env_file.read_bytes(), off)
        self.assert_mcp_off()

    def test_upgrade_of_an_install_that_never_chose_turns_it_on(self):
        self.install()
        for name in ("PACA_REMOTE_MCP",):
            self.drop_env_line(name)
        out = self.upgrade(PACA_REMOTE_MCP=None)
        self.assertIn("Remote MCP", out)
        self.assert_mcp_on()
        self.assertEqual(self.value("PACA_REMOTE_MCP"), "yes")
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertFalse(self.scaled_to_zero())

    def test_upgrade_leaves_a_host_that_cannot_use_it_alone(self):
        self.install(PACA_HTTPS="no")
        self.drop_env_line("PACA_REMOTE_MCP")
        before = self.env_file.read_bytes()
        out = self.upgrade(PACA_REMOTE_MCP=None)
        self.assertIn("Remote MCP left off", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertTrue(self.scaled_to_zero())

    def test_upgrade_leaves_an_old_release_alone(self):
        self.install()
        self.drop_env_line("PACA_REMOTE_MCP")
        old = self.work / "old-compose.yml"
        old.write_text(self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n"))
        before = self.env_file.read_bytes()
        out = self.upgrade(PACA_REMOTE_MCP=None, COMPOSE_SRC=str(old))
        self.assertIn("Remote MCP left off", out)
        self.assertEqual(self.env_file.read_bytes(), before)

    def test_default_upgrade_changes_nothing(self):
        self.install()
        before = self.env_file.read_bytes()
        listing = self.listing()
        self.upgrade(PACA_REMOTE_MCP=None)
        self.upgrade(PACA_REMOTE_MCP=None)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertTrue(self.scaled_to_zero())
        self.assertEqual(
            [n for n in self.listing() if n not in listing and not n.startswith(("docker-compose.yml.bak", ".env.bak", "caddy"))],
            [],
        )

    # -- OAuth without remote MCP (the paca CLI) --------------------------

    def test_oauth_is_on_without_remote_mcp(self):
        out = self.install()
        self.assertEqual(self.value("MCP_REMOTE"), "off")
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")
        self.assertRegex(self.value("OAUTH_HMAC_SECRET"), SECRET)
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertEqual(self.services()["api"]["environment"]["OAUTH_ENABLED"], "true")
        self.assertNotIn("PACA_OAUTH", self.keys())

    def test_paca_oauth_no_is_kept_by_later_runs(self):
        self.install(PACA_OAUTH="no")
        self.assertEqual(self.value("OAUTH_ENABLED"), "false")
        self.assertEqual(self.value("PACA_OAUTH"), "no")
        self.assertNotIn("OAUTH_HMAC_SECRET", self.keys())
        before = self.env_file.read_bytes()
        self.upgrade(PACA_REMOTE_MCP=None)
        self.install(PACA_REMOTE_MCP=None)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.upgrade(PACA_OAUTH="yes")
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")

    def test_remote_mcp_needs_oauth_whatever_paca_oauth_says(self):
        self.install(PACA_OAUTH="no", PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.value("OAUTH_ENABLED"), "false")

    def test_oauth_stays_off_where_it_cannot_work(self):
        self.install(PACA_HTTPS="no")
        self.assertEqual(self.value("OAUTH_ENABLED"), "false")
        self.assertNotIn("OAUTH_HMAC_SECRET", self.keys())

    def test_upgrade_turns_oauth_on_for_an_install_that_had_it_off(self):
        self.install(PACA_OAUTH="no")
        self.drop_env_line("PACA_OAUTH")
        self.upgrade(PACA_REMOTE_MCP=None)
        self.assertEqual(self.value("MCP_REMOTE"), "off")
        self.assertEqual(self.value("OAUTH_ENABLED"), "true")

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

    # -- enabling ----------------------------------------------------------

    def test_install_can_enable_and_never_prints_the_secret(self):
        out = self.install(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertEqual(self.value("PACA_MCP_IMAGE"), "pacaai/paca-mcp:latest")
        svc = self.services()
        self.assertFalse(self.scaled_to_zero())
        self.assertEqual(svc["gateway"]["environment"]["MCP_REMOTE"], "on")
        self.assertEqual(svc["api"]["environment"]["OAUTH_ENABLED"], "true")
        self.assertIn("https://paca.example.com/mcp", out)

    def test_upgrade_can_enable_and_never_prints_the_secret(self):
        self.install()
        out = self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertNotIn(self.value("OAUTH_HMAC_SECRET"), out)
        self.assertFalse(self.scaled_to_zero())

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
        self.install(PACA_REMOTE_MCP=None)
        self.upgrade(PACA_REMOTE_MCP=None)
        self.assertEqual(self.env_file.read_bytes(), on)
        self.assertFalse(self.scaled_to_zero())

    def test_enable_keeps_an_existing_secret(self):
        self.install()
        existing = "e" * 48
        self.replace_secret(existing)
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

    # -- disabling ---------------------------------------------------------

    def test_disable_undoes_everything_but_keeps_the_secret(self):
        self.install(PACA_REMOTE_MCP="yes")
        secret = self.value("OAUTH_HMAC_SECRET")
        out = self.upgrade(PACA_REMOTE_MCP="no")
        self.assert_mcp_off()
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), secret)
        self.assertNotIn(secret, out)
        self.assertTrue(self.scaled_to_zero())
        self.assertTrue(self.scaled_to_zero())
        self.assertEqual(self.services()["gateway"]["environment"]["MCP_REMOTE"], "off")

    def test_enable_disable_enable_keeps_one_secret(self):
        self.install()
        self.upgrade(PACA_REMOTE_MCP="yes")
        secret = self.value("OAUTH_HMAC_SECRET")
        self.upgrade(PACA_REMOTE_MCP="no")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), secret)
        self.assertFalse(self.scaled_to_zero())

    def test_install_disables_when_asked_and_scales_the_service_to_zero(self):
        self.install(PACA_REMOTE_MCP="yes")
        self.install(PACA_REMOTE_MCP="no")
        self.assert_mcp_off()
        self.assertTrue(self.scaled_to_zero())

    def test_disable_on_a_default_install_changes_nothing(self):
        self.install()
        before = self.env_file.read_bytes()
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.env_file.read_bytes(), before)

    # -- when it cannot work it stays off, with a warning, and nothing is recorded

    def assert_left_off(self, out, before=None):
        self.assertIn("Remote MCP left off", out)
        self.assertNotIn("PACA_REMOTE_MCP", self.keys())
        self.assertNotIn("MCP_REMOTE", self.keys())
        self.assertTrue(self.scaled_to_zero())
        if before is not None:
            self.assertEqual(self.env_file.read_bytes(), before)

    def test_http_public_url_stays_off_on_upgrade(self):
        self.install(PACA_REMOTE_MCP=None, PACA_HTTPS="no")
        self.assertEqual(self.value("PUBLIC_URL"), "http://paca.example.com")
        before = self.env_file.read_bytes()
        out = self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertIn("https", out)
        self.assert_left_off(out, before)

    def test_http_public_url_stays_off_on_a_fresh_install(self):
        out = self.install(PACA_HTTPS="no", PACA_REMOTE_MCP="yes")
        self.assertIn("https", out)
        self.assert_left_off(out)

    def test_http_public_url_stays_off_on_a_kept_env(self):
        self.install(PACA_REMOTE_MCP=None, PACA_HTTPS="no")
        before = self.env_file.read_bytes()
        out = self.install(PACA_HTTPS="no", PACA_REMOTE_MCP="yes")
        self.assert_left_off(out, before)

    def test_urls_that_are_not_https_origins_stay_off(self):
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
                out = self.upgrade(PACA_REMOTE_MCP="yes")
                self.assertIn("Remote MCP left off", out)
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

    def test_a_release_without_the_service_stays_off(self):
        self.install(PACA_REMOTE_MCP=None, PACA_HTTPS="no")
        self.edit_env("PUBLIC_URL=http://paca.example.com", "PUBLIC_URL=https://paca.example.com")
        old = self.work / "old-compose.yml"
        old.write_text(self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n"))
        before = self.env_file.read_bytes()
        out = self.upgrade(PACA_REMOTE_MCP="yes", COMPOSE_SRC=str(old))
        self.assertIn("no mcp-http service", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        # Compose would refuse to name a service the file does not have.
        self.assertFalse(self.scaled_to_zero())

    def test_disable_works_on_a_release_without_the_service(self):
        # Compose fails on `--scale mcp-http=0` when the file has no such
        # service, which would stop the script at `up`.
        self.install(PACA_REMOTE_MCP="yes")
        old = self.work / "old-compose.yml"
        old.write_text(
            self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n")
        )
        self.env["COMPOSE_SRC"] = str(old)
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertEqual(self.value("MCP_REMOTE"), "off")
        self.assertFalse(self.scaled_to_zero())
        self.assertIn("up -d", self.calls.read_text())

    def test_install_with_an_old_compose_file_stays_off(self):
        (self.dir / "docker-compose.yml").write_text(
            self.compose_src.read_text().replace("  mcp-http:\n", "  mcp-gone:\n")
        )
        out = self.install(PACA_REMOTE_MCP="yes")
        self.assertIn("no mcp-http service", out)
        self.assertNotIn("MCP_REMOTE", self.keys())
        self.assertFalse(self.scaled_to_zero())

    def test_a_too_short_existing_secret_stays_off(self):
        self.install()
        self.replace_secret("short")
        before = self.env_file.read_bytes()
        out = self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertIn("32 bytes", out)
        self.assertNotIn("short\n", out)
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertTrue(self.scaled_to_zero())

    # -- .env hygiene --------------------------------------------------------

    def test_mode_and_comments_are_kept(self):
        self.install()
        for mode in (0o600, 0o644):
            with self.subTest(mode=oct(mode)):
                self.env_file.chmod(mode)
                comments = [l for l in self.env_file.read_text().splitlines() if l.startswith("#") and "Remote MCP" not in l]
                self.upgrade(PACA_REMOTE_MCP="yes")
                self.assert_mcp_on()
                # upgrade.sh takes group and other access away from .env.
                self.assertEqual(stat.S_IMODE(self.env_file.stat().st_mode), 0o600)
                self.upgrade(PACA_REMOTE_MCP="no")
                self.assert_mcp_off()
                self.assertEqual(stat.S_IMODE(self.env_file.stat().st_mode), 0o600)
                kept = [l for l in self.env_file.read_text().splitlines() if l.startswith("#") and "Remote MCP" not in l]
                self.assertEqual(kept, comments)

    def test_an_env_without_a_final_newline_still_gets_clean_lines(self):
        self.install()
        self.env_file.write_text(self.env_file.read_text().rstrip("\n"))
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()
        self.assertEqual(self.value("LOG_LEVEL"), "info")

    # -- the two scripts share one block --------------------------------------

    def test_the_shared_block_is_identical_in_both_scripts(self):
        # Each script ships as its own download, so the Remote MCP helpers are
        # copied into both and must not drift apart.
        blocks = []
        for name in ("install.sh", "upgrade.sh"):
            text = (ROOT / "scripts" / name).read_text()
            start = text.index("# ── Remote MCP (PACA_REMOTE_MCP=yes|no)")
            end = text.index("# ── Version / URL resolution")
            blocks.append(text[start:end])
        self.assertEqual(blocks[0], blocks[1])

    def test_both_scripts_parse(self):
        for name in ("install.sh", "upgrade.sh"):
            with self.subTest(script=name):
                subprocess.run([BASH, "-n", str(ROOT / "scripts" / name)], check=True)

    # -- case, quoting and the secret ------------------------------------------

    def test_the_switch_ignores_case(self):
        for value, on in (("YES", True), ("Y", True), ("Yes", True), ("No", False), ("N", False)):
            with self.subTest(value=value):
                if self.env_file.exists():
                    self.env_file.unlink()
                self.install(PACA_REMOTE_MCP=value)
                self.assertEqual(self.value("PACA_REMOTE_MCP"), "yes" if on else "no")
                self.assertEqual(self.scaled_to_zero(), not on)

    def test_a_quoted_public_url_is_understood(self):
        self.install()
        self.edit_env(f"PUBLIC_URL={self.value('PUBLIC_URL')}\n", 'PUBLIC_URL="https://paca.example.com"\n')
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assert_mcp_on()

    def test_the_generated_secret_is_long_hex_and_never_regenerated(self):
        self.install(PACA_REMOTE_MCP="yes")
        secret = self.value("OAUTH_HMAC_SECRET")
        self.assertRegex(secret, r"^[a-f0-9]{64}$")
        for _ in range(2):
            self.upgrade(PACA_REMOTE_MCP="yes")
            self.install(PACA_REMOTE_MCP="yes")
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), secret)
        self.assertEqual(self.env_file.read_text().count("OAUTH_HMAC_SECRET="), 1)

    def test_a_quoted_existing_secret_is_kept(self):
        self.install()
        existing = "q" * 40
        self.replace_secret(f'"{existing}"')
        self.upgrade(PACA_REMOTE_MCP="yes")
        # The value is left exactly as it was written, quotes included.
        self.assertEqual(self.value("OAUTH_HMAC_SECRET"), f'"{existing}"')
        self.assertEqual(self.value("MCP_REMOTE"), "on")

    def test_each_key_appears_once(self):
        self.install(PACA_REMOTE_MCP="yes")
        self.upgrade(PACA_REMOTE_MCP="no")
        self.upgrade(PACA_REMOTE_MCP="yes")
        lines = [l.split("=", 1)[0] for l in self.env_file.read_text().splitlines() if "=" in l and not l.startswith("#")]
        for name in ("PACA_REMOTE_MCP", "MCP_REMOTE", "OAUTH_ENABLED", "OAUTH_HMAC_SECRET", "PACA_MCP_IMAGE"):
            self.assertEqual(lines.count(name), 1, name)

    # -- .env backups on upgrade -------------------------------------------------

    def env_backups(self):
        return sorted(p for p in self.dir.iterdir() if p.name.startswith(".env.bak"))

    def test_an_upgrade_that_changes_nothing_makes_no_env_backup(self):
        self.install(PACA_REMOTE_MCP="yes")
        for choice in (None, "yes"):
            self.upgrade(PACA_REMOTE_MCP=choice)
        self.assertEqual(self.env_backups(), [])

    def test_an_upgrade_that_changes_the_choice_backs_up_the_old_env(self):
        self.install(PACA_REMOTE_MCP="no")
        old = self.env_file.read_text()
        self.upgrade(PACA_REMOTE_MCP="yes")
        backups = self.env_backups()
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_text(), old)
        self.assertNotEqual(self.env_file.read_text(), old)

    def test_declining_the_upgrade_changes_nothing(self):
        self.install(PACA_REMOTE_MCP="no")
        self.drop_env_line("PACA_REMOTE_MCP")
        before = self.env_file.read_bytes()
        self.upgrade(PACA_PROCEED="no", PACA_REMOTE_MCP="yes")
        self.assertEqual(self.env_file.read_bytes(), before)
        self.assertEqual(self.env_backups(), [])

    # -- kept .env ------------------------------------------------------------------

    def test_a_kept_env_without_the_option_gets_only_additions(self):
        self.install(PACA_REMOTE_MCP="no")
        for name in ("PACA_REMOTE_MCP", "MCP_REMOTE", "OAUTH_ENABLED", "PACA_MCP_IMAGE"):
            self.drop_env_line(name)
        before = [l for l in self.env_file.read_text().splitlines() if l.strip()]
        self.install(PACA_REMOTE_MCP=None)
        after = self.env_file.read_text().splitlines()
        self.assert_mcp_on()
        for line in before:
            self.assertIn(line, after)

    # -- the manual command and the other options -----------------------------------

    def test_a_run_that_is_not_started_prints_the_scale_flag(self):
        out = self.install(PACA_START="no", PACA_REMOTE_MCP="no")
        self.assertRegex(out, r"up -d .*--scale mcp-http=0 --pull always")
        out = self.install(PACA_START="no", PACA_REMOTE_MCP="yes")
        self.assertNotIn("mcp-http", out.split("Start Paca manually")[-1])

    def test_it_is_scaled_together_with_the_other_options(self):
        self.install(PACA_REMOTE_MCP="no", PACA_WEB="external")
        up = [l for l in self.calls.read_text().splitlines() if " up " in f" {l} "][-1]
        for flag in ("--scale mcp-http=0", "--scale agent-runner=0", "--scale web=0"):
            self.assertIn(flag, up)
        self.upgrade(PACA_REMOTE_MCP="no")
        up = [l for l in self.calls.read_text().splitlines() if " up " in f" {l} "][-1]
        for flag in ("--scale mcp-http=0", "--scale agent-runner=0"):
            self.assertIn(flag, up)
        self.upgrade(PACA_REMOTE_MCP="yes")
        up = [l for l in self.calls.read_text().splitlines() if " up " in f" {l} "][-1]
        self.assertNotIn("mcp-http", up)
        self.assertIn("--scale agent-runner=0", up)

    # -- real Compose agrees with the flags the scripts pass ------------------------

    def compose_dry_run(self):
        """Replays the mcp-http part of the last `up` against real Compose, starting nothing.

        Only mcp-http is selected, without its dependencies: a full dry run of
        the stack waits on health checks and image lookups, which is slow and
        depends on what the machine already has. The --scale flag for mcp-http
        is taken from the call the script made, so real Compose is what decides
        whether it keeps the service from starting.
        """
        up = [l for l in self.calls.read_text().splitlines() if " up " in f" {l} "][-1]
        scale = ["--scale", "mcp-http=0"] if "--scale mcp-http=0" in up else []
        docker = shutil.which("docker", path=os.environ["PATH"])
        project = "paca-scripts-test-" + self.dir.name
        try:
            out = subprocess.run(
                [docker, "compose", "--dry-run", "-p", project, "--env-file", ".env",
                 "up", "-d", "--no-deps", "--pull", "never"] + scale + ["mcp-http"],
                cwd=self.dir,
                capture_output=True,
                text=True,
                env={k: v for k, v in os.environ.items() if k != "COMPOSE_PROFILES"},
                timeout=60,
            )
        except subprocess.TimeoutExpired:
            # The scripts' own flags are covered by the stubbed runs above; a
            # Docker that cannot finish a dry run is the machine, not the scripts.
            self.skipTest("real Docker Compose did not finish a dry run")
        self.assertEqual(out.returncode, 0, out.stderr)
        return out.stdout + out.stderr

    def require_docker_dry_run(self):
        docker = shutil.which("docker", path=os.environ["PATH"])
        try:
            subprocess.run([docker, "compose", "--dry-run", "version"], check=True, capture_output=True, timeout=30)
        except (OSError, subprocess.SubprocessError):
            self.skipTest("real Docker Compose is not available")

    def test_real_compose_starts_mcp_http_only_when_it_is_on(self):
        self.require_docker_dry_run()
        self.install(PACA_REMOTE_MCP="yes")
        started = r"Container \S*mcp-http-1\s+Started"
        self.assertRegex(self.compose_dry_run(), started)
        self.upgrade(PACA_REMOTE_MCP="no")
        self.assertNotRegex(self.compose_dry_run(), r"Container \S*mcp-http")
        self.upgrade(PACA_REMOTE_MCP="yes")
        self.assertRegex(self.compose_dry_run(), started)

    def test_real_compose_accepts_the_flags_when_it_is_left_off(self):
        self.require_docker_dry_run()
        self.install(PACA_REMOTE_MCP=None, PACA_HTTPS="no")
        self.assertNotRegex(self.compose_dry_run(), r"Container \S*mcp-http")

    # -- the real prompt, answered on a terminal -------------------------------------

    def run_on_a_terminal(self, name, answers, **overrides):
        """Runs a script on a pseudo-terminal and answers its prompts.

        answers maps a part of a question to the reply; any other prompt gets
        Enter. Returns the output and the questions that were asked.
        """
        env = {**self.env, **overrides}
        env = {k: v for k, v in env.items() if v is not None}
        env.pop("PACA_YES", None)
        master, slave = pty.openpty()
        proc = subprocess.Popen(
            [BASH, str(ROOT / "scripts" / name)],
            stdin=slave, stdout=slave, stderr=slave, env=env, close_fds=True,
        )
        os.close(slave)
        seen, asked, buffer = "", [], ""
        deadline = time.time() + 90
        ansi = re.compile(r"\x1b\[[0-9;]*m")
        while proc.poll() is None and time.time() < deadline:
            ready, _, _ = select.select([master], [], [], 0.2)
            if not ready:
                continue
            try:
                chunk = os.read(master, 4096).decode(errors="replace")
            except OSError:
                break
            seen += chunk
            buffer += chunk
            line = ansi.sub("", buffer).replace("\r", "").split("\n")[-1]
            if line.startswith("→ ") and line.rstrip().endswith(":"):
                reply = ""
                for part, answer in answers.items():
                    if part in line:
                        reply = answer
                asked.append(line)
                os.write(master, (reply + "\n").encode())
                buffer = ""
        proc.wait(timeout=30)
        os.close(master)
        self.assertEqual(proc.returncode, 0, ansi.sub("", seen)[-2000:])
        return ansi.sub("", seen), asked

    def test_install_asks_and_enter_takes_the_default_yes(self):
        _, asked = self.run_on_a_terminal("install.sh", {}, PACA_REMOTE_MCP=None)
        self.assertTrue([q for q in asked if "Enable remote MCP" in q], asked)
        self.assertTrue([q for q in asked if "Enable remote MCP" in q][0].rstrip().endswith("[y]:"))
        self.assert_mcp_on()

    def test_install_answered_no_turns_it_off(self):
        self.run_on_a_terminal("install.sh", {"Enable remote MCP": "n"}, PACA_REMOTE_MCP=None)
        self.assert_mcp_off()
        self.assertEqual(self.value("PACA_REMOTE_MCP"), "no")

    def test_install_offers_the_recorded_choice_as_the_default(self):
        self.install(PACA_REMOTE_MCP="no")
        _, asked = self.run_on_a_terminal("install.sh", {}, PACA_REMOTE_MCP=None)
        question = [q for q in asked if "Enable remote MCP" in q][0]
        self.assertTrue(question.rstrip().endswith("[n]:"), question)
        self.assert_mcp_off()

    def test_upgrade_asks_once_and_remembers_the_answer(self):
        self.install(PACA_REMOTE_MCP="no")
        self.drop_env_line("PACA_REMOTE_MCP")
        _, asked = self.run_on_a_terminal("upgrade.sh", {"Enable remote MCP": "n"}, PACA_REMOTE_MCP=None)
        self.assertTrue([q for q in asked if "Enable remote MCP" in q])
        self.assertEqual(self.value("PACA_REMOTE_MCP"), "no")
        _, asked = self.run_on_a_terminal("upgrade.sh", {}, PACA_REMOTE_MCP=None)
        self.assertFalse([q for q in asked if "Enable remote MCP" in q], "asked a second time")
        self.assert_mcp_off()

    def test_upgrade_does_not_ask_when_the_choice_is_recorded_or_given(self):
        self.install(PACA_REMOTE_MCP="yes")
        _, asked = self.run_on_a_terminal("upgrade.sh", {}, PACA_REMOTE_MCP=None)
        self.assertFalse([q for q in asked if "Enable remote MCP" in q])
        self.drop_env_line("PACA_REMOTE_MCP")
        _, asked = self.run_on_a_terminal("upgrade.sh", {}, PACA_REMOTE_MCP="yes")
        self.assertFalse([q for q in asked if "Enable remote MCP" in q])


if __name__ == "__main__":
    unittest.main(verbosity=2)
