import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location(
    "offline_release", Path(__file__).with_name("install-offline-release.py")
)
INSTALLER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(INSTALLER)


class OfflinePreflightTests(unittest.TestCase):
    def setUp(self):
        scratch = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(scratch)
        self.assets = self.root / "assets"
        self.assets.mkdir()
        self.trusted = self.root / "trusted.json"
        self.args = SimpleNamespace(no_start=True, action="install", require_postgres_binder=False, runtime_role=None)
        self.names = {"first", "second"}
        for name in self.names:
            (self.assets / name).write_bytes(b"12345")
        self.enterContext(patch.object(INSTALLER.platform, "system", return_value="Linux"))
        self.libc = self.enterContext(patch.object(INSTALLER.platform, "libc_ver", return_value=("glibc", "2.28")))
        self.enterContext(patch.object(INSTALLER.shutil, "which", return_value="/fixture/program"))
        self.enterContext(patch.object(INSTALLER.tempfile, "TemporaryDirectory", side_effect=lambda **_: contextlib.nullcontext(scratch)))
        self.verifier = self.enterContext(patch.object(INSTALLER, "verify_assets"))
        self.disk = self.enterContext(patch.object(INSTALLER.shutil, "disk_usage", return_value=SimpleNamespace(free=512)))

    def preflight(self):
        sink = io.StringIO()
        with contextlib.redirect_stdout(sink):
            INSTALLER.offline_preflight(self.args, self.root, self.assets, "v5.9.0", "amd64", self.names, self.trusted, "openssl")
        return json.loads(sink.getvalue())

    def test_checks_signed_asset_inventory_without_running_installer(self):
        with patch.object(INSTALLER.subprocess, "run") as subprocess_runner:
            report = self.preflight()
        self.verifier.assert_called_once()
        subprocess_runner.assert_not_called()
        self.assertEqual(report["status"], "preflight_pass")
        self.assertEqual(report["architecture"], "amd64")
        self.assertEqual(report["glibc_version"], "2.28")
        self.assertEqual(report["minimum_asset_staging_bytes"], 10)
        self.assertTrue(report["separate_extraction_and_backup_capacity_required"])
        self.assertFalse(report["installation_performed"])

    def test_refuses_bad_signatures_and_insufficient_staging_space(self):
        self.verifier.side_effect = ValueError("fixture signature rejected")
        with self.assertRaisesRegex(ValueError, "signature rejected"):
            self.preflight()
        self.verifier.side_effect = None
        self.disk.return_value = SimpleNamespace(free=9)
        with self.assertRaisesRegex(ValueError, "cannot hold the authenticated asset copy"):
            self.preflight()

    def test_missing_required_tools_makes_no_verification_attempt(self):
        with patch.object(INSTALLER.shutil, "which", return_value=None):
            with self.assertRaisesRegex(ValueError, "missing installer tools"):
                self.preflight()
        self.verifier.assert_not_called()

    def test_rejects_musl_and_older_glibc(self):
        for host in (("musl", "1.2"), ("glibc", "2.17"), ("glibc", "unknown")):
            with self.subTest(host=host):
                self.libc.return_value = host
                with self.assertRaisesRegex(ValueError, "glibc 2.28 or newer"):
                    self.preflight()
        self.verifier.assert_not_called()

    def test_rejects_systemd_runtime_directory_without_systemd_pid_one(self):
        self.args.no_start = False
        with patch.object(Path, "is_dir", return_value=True), patch.object(Path, "is_file", return_value=True), \
                patch.object(Path, "read_text", return_value="tini\n"):
            with self.assertRaisesRegex(ValueError, "systemd must be PID 1"):
                self.preflight()
        self.verifier.assert_not_called()


if __name__ == "__main__":
    unittest.main()
