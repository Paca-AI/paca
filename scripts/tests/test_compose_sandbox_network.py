"""Check that agent sandboxes get a Compose network without the data stores.

Run from any directory: python3 scripts/tests/test_compose_sandbox_network.py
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
FILES = [ROOT / f"deploy/docker-compose.{name}.yml" for name in ("prod", "dev", "e2e")]
# Variables the prod file requires with ${VAR:?}.
REQUIRED = {
    "POSTGRES_PASSWORD": "x",
    "STORAGE_ACCESS_KEY_ID": "x",
    "STORAGE_SECRET_ACCESS_KEY": "x",
    "VALKEY_PASSWORD": "x",
    "JWT_SECRET": "x",
    "ADMIN_PASSWORD": "x",
}
# Everything on the sandbox network: what a sandbox calls, and its caller.
ON_SANDBOX_NETWORK = {"api", "gateway", "agent-runner"}


def config(file, *args):
    cmd = ["docker-compose"] if shutil.which("docker-compose") else ["docker", "compose"]
    cmd += [*args, "-f", str(file), "config", "--format", "json"]
    env = {k: v for k, v in os.environ.items() if k != "COMPOSE_PROJECT_NAME"}
    env.update(REQUIRED)
    out = subprocess.run(cmd, env=env, capture_output=True, text=True, cwd=file.parent)
    if out.returncode:
        raise AssertionError(out.stderr)
    return json.loads(out.stdout)


class SandboxNetworkTests(unittest.TestCase):
    def test_only_what_sandboxes_call_is_on_their_network(self):
        for file in FILES:
            with self.subTest(file.name):
                services = config(file)["services"]
                on_it = {n for n, s in services.items() if "sandbox" in s.get("networks", {})}
                self.assertEqual(on_it, ON_SANDBOX_NETWORK)
                for name in ON_SANDBOX_NETWORK:
                    self.assertIn("default", services[name]["networks"], name)

    def test_agent_runner_is_told_the_real_network_name(self):
        for file in FILES:
            for args in ((), ("-p", "custom")):
                with self.subTest(file.name, args=args):
                    cfg = config(file, *args)
                    self.assertEqual(
                        cfg["services"]["agent-runner"]["environment"]["SANDBOX_NETWORK"],
                        cfg["networks"]["sandbox"]["name"],
                    )

    def test_sandboxes_keep_internet_access(self):
        for file in FILES:
            with self.subTest(file.name):
                self.assertFalse(config(file)["networks"]["sandbox"].get("internal", False))


if __name__ == "__main__":
    unittest.main()
