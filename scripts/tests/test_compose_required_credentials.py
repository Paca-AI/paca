"""The production Compose file must not fall back to known credentials.

Run from any directory: python3 scripts/tests/test_compose_required_credentials.py
Docker Compose v2 is required (config parsing only, no daemon).
"""

import os
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
COMPOSE = ROOT / "deploy/docker-compose.prod.yml"

COMPLETE = {
    "POSTGRES_PASSWORD": "pg-test",
    "STORAGE_ACCESS_KEY_ID": "storage-id-test",
    "STORAGE_SECRET_ACCESS_KEY": "storage-secret-test",
    "VALKEY_PASSWORD": "valkey-test",
    "JWT_SECRET": "jwt-test",
    "ADMIN_PASSWORD": "admin-test",
    "INTERNAL_API_KEY": "internal-test",
}


def render(env):
    with tempfile.TemporaryDirectory() as tmp:
        env_file = Path(tmp) / ".env"
        env_file.write_text("".join(f"{k}={v}\n" for k, v in env.items()))
        return subprocess.run(
            ["docker", "compose", "--env-file", str(env_file), "-f", str(COMPOSE), "config"],
            capture_output=True,
            text=True,
            env={"PATH": os.environ["PATH"], "HOME": tmp},
        )


class RequiredCredentialsTests(unittest.TestCase):
    def test_complete_env_renders(self):
        result = render(COMPLETE)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_each_credential_is_required(self):
        for name in ("POSTGRES_PASSWORD", "STORAGE_ACCESS_KEY_ID", "STORAGE_SECRET_ACCESS_KEY"):
            with self.subTest(name=name):
                result = render({k: v for k, v in COMPLETE.items() if k != name})
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(name, result.stderr)

    def test_s3_with_an_iam_role_takes_empty_keys(self):
        env = dict(COMPLETE, STORAGE_PROVIDER="s3", STORAGE_ACCESS_KEY_ID="", STORAGE_SECRET_ACCESS_KEY="")
        result = render(env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("rustfsadmin", result.stdout)

    def test_external_database_needs_no_postgres_password(self):
        env = {k: v for k, v in COMPLETE.items() if k != "POSTGRES_PASSWORD"}
        env["DATABASE_URL"] = "postgres://u:p@db.example.test/paca"
        result = render(env)
        self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
