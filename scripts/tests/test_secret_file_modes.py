"""Check that .env, its backups and database dumps are readable by the owner only.

Run from any directory: python3 scripts/tests/test_secret_file_modes.py
Docker Compose v2 is required for the config of the db-backup service; no
daemon. Container operations, downloads, pg_dump and crond are stubbed.
"""

import json
import os
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]

DOCKER_STUB = r"""#!/usr/bin/env bash
case "$*" in
  *" run "*|run*) [[ "$*" == *" size "* ]] && echo '{"count":1,"bytes":1}' ;;
esac
exit 0
"""


def mode(path):
    return stat.S_IMODE(path.stat().st_mode)


class SecretFileModeTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="paca-modes-")
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.install_dir = self.work / "install"
        (self.install_dir / "caddy").mkdir(parents=True)
        self.compose = (ROOT / "deploy/docker-compose.prod.yml").read_text()
        (self.install_dir / "docker-compose.yml").write_text(self.compose)
        (self.install_dir / "caddy/Caddyfile").write_text(
            (ROOT / "deploy/caddy/Caddyfile").read_text()
        )
        self.bin_dir = self.work / "bin"
        self.bin_dir.mkdir()
        self.stub("docker", DOCKER_STUB)
        self.stub(
            "curl",
            "#!/usr/bin/env bash\n"
            'while (($#)); do case "$1" in -o) d="$2"; shift ;; http*) u="$1" ;; esac; shift; done\n'
            'case "$u" in\n'
            f'  */docker-compose.yml) cp "{ROOT}/deploy/docker-compose.prod.yml" "$d" ;;\n'
            f'  */Caddyfile) cp "{ROOT}/deploy/caddy/Caddyfile" "$d" ;;\n'
            "  *) exit 22 ;;\n"
            "esac\n",
        )
        self.env = {
            "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
            "PACA_DIR": str(self.install_dir),
            "PACA_YES": "1",
            "PACA_START": "no",
            "PACA_PRUNE_IMAGES": "no",
            "PACA_SKIP_CHECKSUMS": "1",
        }
        self.dotenv = self.install_dir / ".env"

    def stub(self, name, source):
        path = self.bin_dir / name
        path.write_text(source)
        path.chmod(0o755)

    def run_script(self, name, *args, **env):
        result = subprocess.run(
            ["bash", "-c", 'umask 022; exec bash "$0" "$@"', str(ROOT / "scripts" / name), *args],
            env={**self.env, **env},
            cwd=self.install_dir,
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def assert_private(self):
        files = [self.dotenv, *self.install_dir.glob(".env.bak.*")]
        self.assertEqual({p.name: oct(mode(p)) for p in files}, {p.name: "0o600" for p in files})
        return files

    def write_old_env(self):
        self.dotenv.write_text(
            "POSTGRES_PASSWORD=x\nJWT_SECRET=x\nADMIN_PASSWORD=x\n"
            f"ENCRYPTION_KEY={'0' * 64}\nPUBLIC_URL=http://localhost\n"
            "STORAGE_PROVIDER=rustfs\nSTORAGE_ACCESS_KEY_ID=x\nSTORAGE_SECRET_ACCESS_KEY=x\n"
        )
        self.dotenv.chmod(0o644)

    def test_install_creates_a_private_env(self):
        self.run_script("install.sh")
        self.assertIn("JWT_SECRET=", self.dotenv.read_text())
        self.assert_private()
        # Only the file holding secrets is narrowed: containers read the rest.
        self.assertEqual(mode(self.install_dir / "docker-compose.yml") & 0o044, 0o044)

    def test_install_narrows_a_kept_env(self):
        self.write_old_env()
        self.run_script("install.sh")
        self.assert_private()

    def test_upgrade_narrows_the_env_and_its_backups(self):
        self.write_old_env()
        old = self.install_dir / ".env.bak.1"
        old.write_text("JWT_SECRET=x\n")
        old.chmod(0o644)
        self.run_script("upgrade.sh")
        self.assertGreater(len(self.assert_private()), 2, "expected a new backup")

    def test_storage_migration_backup_is_private(self):
        self.write_old_env()
        self.run_script(
            "migrate-storage.sh",
            "--to",
            "s3",
            PACA_COMPOSE_NETWORK="paca_default",
            DEST_STORAGE_BUCKET="b",
            DEST_STORAGE_ACCESS_KEY_ID="k",
            DEST_STORAGE_SECRET_ACCESS_KEY="s",
        )
        self.assertEqual(len(self.assert_private()), 2)

    def test_database_dumps_are_private(self):
        env = {
            **os.environ,
            "POSTGRES_PASSWORD": "x",
            "STORAGE_ACCESS_KEY_ID": "x",
            "STORAGE_SECRET_ACCESS_KEY": "x",
            "VALKEY_PASSWORD": "x",
            "JWT_SECRET": "x",
            "ADMIN_PASSWORD": "x",
        }
        for name in ("prod", "dev"):
            with self.subTest(name):
                out = subprocess.run(
                    ["docker", "compose", "-f", str(ROOT / f"deploy/docker-compose.{name}.yml"),
                     "config", "--format", "json"],
                    env=env,
                    capture_output=True,
                    text=True,
                    check=True,
                ).stdout
                script = json.loads(out)["services"]["db-backup"]["command"][0]
                self.run_backup_service(name, script.replace("$$", "$"))

    def run_backup_service(self, name, script):
        root = self.work / name
        backups = root / "backups"
        backups.mkdir(parents=True)
        old = backups / "paca-20260101-000000.sql.gz"
        old.write_text("dump")
        old.chmod(0o644)
        for path in ("/etc/backup.env", "/usr/local/bin/run-backup.sh", "/var/spool/cron/crontabs"):
            (root / path.lstrip("/")).parent.mkdir(parents=True, exist_ok=True)
            script = script.replace(path, str(root) + path)
        script = script.replace("/backups", str(backups))
        self.stub("crond", "#!/bin/sh\nexit 0\n")
        self.stub("pg_dump", "#!/bin/sh\necho 'password_hash'\n")
        env = {
            "PATH": self.env["PATH"],
            "DATABASE_URL": "postgres://x",
            "BACKUP_CRON": "0 2 * * *",
            "BACKUP_RETENTION_DAYS": "3650",
        }
        runner = str(root) + "/usr/local/bin/run-backup.sh"
        for command in (["bash", "-c", "umask 022\n" + script], ["bash", "-c", 'umask 022; bash "$0"', runner]):
            result = subprocess.run(command, env=env, capture_output=True, text=True, timeout=30)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        dumps = list(backups.glob("*.sql.gz"))
        self.assertEqual(len(dumps), 2)
        self.assertEqual([oct(mode(p)) for p in dumps], ["0o600", "0o600"])


if __name__ == "__main__":
    unittest.main()
