"""Check that the plugin scripts cannot be steered outside the plugin store.

Run from any directory: python3 scripts/tests/test_plugin_script_paths.py
jq is required. Everything happens in temporary directories; nothing is built
and no API is called.
"""

import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
STORES = ("backend", "frontend", "mcp", "skills")


class PluginScriptPathTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="paca-plugin-paths-")
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.paca = self.work / "paca"
        for store in STORES:
            (self.paca / "plugins/local" / store).mkdir(parents=True)
        self.plugin = self.work / "plugin"
        self.plugin.mkdir()

    def run_script(self, name, *args):
        return subprocess.run(
            ["bash", str(ROOT / "scripts" / name), *args, "--paca-dir", str(self.paca)],
            env={"PATH": os.environ["PATH"]},
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=30,
        )

    def install(self, plugin_id="com.paca.ok", version="1.0.0"):
        (self.plugin / "plugin.json").write_text(
            json.dumps({"id": plugin_id, "version": version})
        )
        return self.run_script(
            "install-local-plugin.sh", str(self.plugin), "--skip-build", "--skip-install"
        )

    def tree(self):
        return sorted(str(p.relative_to(self.work)) for p in self.work.rglob("*"))

    def test_plugin_id_cannot_leave_the_store(self):
        (self.plugin / "skills").mkdir()
        (self.plugin / "skills/SKILL.md").write_text("planted")
        for plugin_id in (
            "../../../../escaped",
            "a/../../../../escaped",
            "..",
            ".",
            ".hidden",
            "com.paca..x",
            "with space",
            "line\nbreak",
        ):
            with self.subTest(plugin_id=plugin_id):
                (self.plugin / "plugin.json").write_text("{}")
                before = self.tree()
                result = self.install(plugin_id)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual(self.tree(), before)

    def test_plugin_version_cannot_add_request_fields(self):
        result = self.install(version='1","approved_config_keys":["ENCRYPTION_KEY"],"x":"')
        self.assertNotEqual(result.returncode, 0, result.stdout)

    def test_valid_plugin_still_installs(self):
        (self.plugin / "skills/a-skill").mkdir(parents=True)
        (self.plugin / "skills/a-skill/SKILL.md").write_text("ok")
        for plugin_id, version in (("com.paca.ok", "1.0.0"), ("My_Plugin-2", "v2.0.0-rc.1+b")):
            with self.subTest(plugin_id=plugin_id):
                result = self.install(plugin_id, version)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                store = self.paca / "plugins/local"
                self.assertTrue((store / "skills" / plugin_id / "a-skill/SKILL.md").is_file())

    def test_links_in_a_plugin_are_not_copied_into_the_store(self):
        secret = self.work / "secret"
        secret.write_text("host secret")
        cases = {
            "skills": "skills/a-skill/SKILL.md",
            "frontend": "frontend/dist/remoteEntry.js",
            "mcp": "mcp/dist/mcp.js",
            "migrations": "backend/migrations/001.sql",
            "manifest": "plugin.json",
        }
        for case, path in cases.items():
            with self.subTest(case):
                manifest = secret.parent / "manifest.json"
                manifest.write_text('{"id":"com.paca.link","version":"1"}')
                link = self.plugin / path
                link.parent.mkdir(parents=True, exist_ok=True)
                link.unlink(missing_ok=True)
                (self.plugin / "plugin.json").unlink(missing_ok=True)
                link.symlink_to(manifest if case == "manifest" else secret)
                if case != "manifest":
                    (self.plugin / "plugin.json").write_text(manifest.read_text())
                result = self.run_script(
                    "install-local-plugin.sh",
                    str(self.plugin),
                    "--skip-build",
                    "--skip-install",
                )
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual(list((self.paca / "plugins/local").rglob("*com.paca.link*")), [])
                link.unlink()

    def test_remove_cannot_delete_outside_the_store(self):
        victim = self.work / "victim"
        victim.mkdir()
        (victim / "keep").write_text("data")
        for plugin_id in ("../../../../victim", "..", ".", "a/../.."):
            with self.subTest(plugin_id=plugin_id):
                before = self.tree()
                result = self.run_script("remove-plugin.sh", plugin_id, "--remove-artifacts-only")
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertEqual(self.tree(), before)

    def test_remove_still_removes_a_valid_plugin(self):
        target = self.paca / "plugins/local/backend/com.paca.ok"
        target.mkdir()
        result = self.run_script("remove-plugin.sh", "com.paca.ok", "--remove-artifacts-only")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(target.exists())


if __name__ == "__main__":
    unittest.main()
