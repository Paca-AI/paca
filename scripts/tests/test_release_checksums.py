"""Check the installers refuse a release file that does not match SHA256SUMS.

Run from any directory: python3 scripts/tests/test_release_checksums.py
curl and cosign are stubbed: nothing is downloaded. GHSA-q6g7-6rw4-r4ff MED-04.
"""

import hashlib
import io
import os
import platform
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BASH = "/bin/bash" if os.path.exists("/bin/bash") else "bash"
SCRIPT = os.environ.get("ACP_INSTALL_SCRIPT", str(ROOT / "scripts/install-cli.sh"))
BLOCK_START = "# ── Release integrity ─"
BLOCK_END = '    rm -rf "$dir"\n}\n'

CURL_STUB = r"""#!/usr/bin/env bash
url=""; dest=""
while (($#)); do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    --retry) shift 2 ;;
    https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
cp "$RELEASE_DIR/${url##*/}" "$dest" 2>/dev/null || exit 22
"""

COSIGN_STUB = r"""#!/usr/bin/env bash
if [[ "$1" == version ]]; then echo "GitVersion:    ${COSIGN_VERSION}"; exit 0; fi
exit "${COSIGN_EXIT}"
"""


def archive_name():
    system = {"Linux": "linux", "Darwin": "darwin"}[platform.system()]
    arch = "arm64" if platform.machine() in ("arm64", "aarch64") else "amd64"
    return f"paca_1.0.0_{system}_{arch}.tar.gz"


class ReleaseChecksumTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="paca-checksums-")
        self.addCleanup(self.tmp.cleanup)
        work = Path(self.tmp.name)
        self.release = work / "release"
        self.install_dir = work / "installed"
        bin_dir = work / "bin"
        self.release.mkdir()
        bin_dir.mkdir()
        for name, source in (("curl", CURL_STUB), ("cosign", COSIGN_STUB)):
            stub = bin_dir / name
            stub.write_text(source)
            stub.chmod(0o755)

        buffer = io.BytesIO()
        with tarfile.open(fileobj=buffer, mode="w:gz") as tar:
            info = tarfile.TarInfo("paca")
            info.size = 4
            tar.addfile(info, io.BytesIO(b"good"))
        self.archive = self.release / archive_name()
        self.archive.write_bytes(buffer.getvalue())
        self.sums(self.archive.read_bytes())
        (self.release / "SHA256SUMS.sigstore.json").write_text("{}")

        self.env = {
            "PATH": f"{bin_dir}:{os.environ['PATH']}",
            "HOME": self.tmp.name,
            "RELEASE_DIR": str(self.release),
            "PACA_ACP_BRIDGE_VERSION": "v1.0.0",
            "PACA_ACP_BRIDGE_INSTALL_DIR": str(self.install_dir),
            "COSIGN_VERSION": "v3.1.3",
            "COSIGN_EXIT": "0",
        }

    def sums(self, content, name=None):
        digest = hashlib.sha256(content).hexdigest()
        (self.release / "SHA256SUMS").write_text(f"{digest}  {name or archive_name()}\n")

    def install(self, **env):
        result = subprocess.run(
            [BASH, SCRIPT], env={**self.env, **env}, capture_output=True, text=True, timeout=60
        )
        installed = (self.install_dir / "paca-acp-bridge").exists()
        return result, installed

    def assert_refused(self, message, **env):
        result, installed = self.install(**env)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(installed, "the binary was installed anyway")
        self.assertIn(message, result.stderr)

    def test_matching_download_is_installed(self):
        result, installed = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(installed)

    def test_replaced_archive_is_refused(self):
        self.sums(b"the archive that was published")
        self.assert_refused("does not match SHA256SUMS")

    def test_archive_missing_from_the_list_is_refused(self):
        self.sums(self.archive.read_bytes(), name="something-else.tar.gz")
        self.assert_refused("does not match SHA256SUMS")

    def test_release_without_checksums_is_refused_unless_skipped(self):
        (self.release / "SHA256SUMS").unlink()
        self.assert_refused("no SHA256SUMS")
        result, installed = self.install(PACA_SKIP_CHECKSUMS="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(installed)

    def test_bad_signature_is_refused(self):
        self.assert_refused("not signed by Paca's release workflow", COSIGN_EXIT="1")

    def test_missing_signature_is_refused(self):
        (self.release / "SHA256SUMS.sigstore.json").unlink()
        self.assert_refused("Could not download the signature")

    def test_old_cosign_falls_back_to_checksums(self):
        result, installed = self.install(COSIGN_VERSION="v2.4.0", COSIGN_EXIT="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(installed)
        self.assertIn("not who published them", result.stdout)

    def test_every_installer_has_the_same_block(self):
        blocks = []
        for name in ("install.sh", "upgrade.sh", "install-cli.sh"):
            text = (ROOT / "scripts" / name).read_text()
            start = text.index(BLOCK_START)
            blocks.append(text[start : text.index(BLOCK_END, start)])
        self.assertEqual(blocks[0], blocks[1])
        self.assertEqual(blocks[0], blocks[2])


if __name__ == "__main__":
    unittest.main()
