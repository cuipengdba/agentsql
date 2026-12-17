"""Offline Android release checks. No account, production key or network."""
import base64
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("mirror", Path(__file__).with_name("sync-gitee-release.py"))
mirror = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mirror)


class AndroidDelivery(unittest.TestCase):
    def test_boundaries(self):
        for tag in ("v7.7.0", "v6.20.0", "v7.80.0", "v7.8.0-rc1"):
            self.assertIsNone(mirror.android_artifact(tag))
        for minor in range(8, 21):
            tag = f"v7.{minor}.0"
            self.assertEqual(mirror.android_artifact(tag), f"agentsql-{tag}-android.apk")

    def test_detached_signature_rejects_replaced_apk(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)

            def openssl(*args):
                return subprocess.check_output(["openssl", *args], cwd=tmp, stderr=subprocess.PIPE)

            openssl("genpkey", "-algorithm", "ED25519", "-out", "ephemeral")
            public = openssl("pkey", "-in", "ephemeral", "-pubout", "-outform", "DER")[-32:]
            key = json.dumps({"publicKeyBase64": base64.b64encode(public).decode(), "keyId": "unit"}).encode()
            tag = "v7.8.0"
            apk = mirror.android_artifact(tag)
            files = {mirror.KEY_NAME: key}
            for name in ("SHA256SUMS", "provenance.json", f"agentsql-{tag}.spdx.json", apk):
                files[name] = name.encode()
                (root / "data").write_bytes(files[name])
                sig = openssl("pkeyutl", "-sign", "-rawin", "-inkey", "ephemeral", "-in", "data")
                files[name + ".sig.json"] = json.dumps({
                    "signedArtifact": name, "keyId": "unit", "keyClass": "release", "algorithm": "Ed25519",
                    "artifactSHA256": hashlib.sha256(files[name]).hexdigest(),
                    "signatureBase64": base64.b64encode(sig).decode(),
                }).encode()
            with patch.object(mirror, "KEY_HASH", hashlib.sha256(key).hexdigest()):
                mirror.verify_signatures(files, tag)
                files[apk] += b"changed"
                forged = json.loads(files[apk + ".sig.json"])
                forged["artifactSHA256"] = hashlib.sha256(files[apk]).hexdigest()
                files[apk + ".sig.json"] = json.dumps(forged).encode()
                with self.assertRaisesRegex(mirror.MirrorError, "Ed25519"):
                    mirror.verify_signatures(files, tag)

    def test_required_android_assets_and_limits(self):
        tag = "v7.8.0"
        apk = mirror.android_artifact(tag)
        with patch.object(mirror, "request", return_value=b"x"):
            info = dict(size=1, digest="sha256:" + hashlib.sha256(b"x").hexdigest(), browser_download_url="dummy")
            names = [mirror.KEY_NAME, "SHA256SUMS", "SHA256SUMS.sig.json", "VERIFYING-SIGNATURES.md",
                     "provenance.json", "provenance.json.sig.json", f"agentsql-{tag}.spdx.json",
                     f"agentsql-{tag}.spdx.json.sig.json", f"agentsql-{tag}-offline.tar.gz.sig.json"]
            assets = {n: info for n in names}
            for extra in ({}, {apk + ".sig.json": info}, {apk + ".sig.json": info, apk: {**info, "size": 100000001}}):
                with self.assertRaisesRegex(mirror.MirrorError, "Android release asset"):
                    mirror.load_verification_assets({**assets, **extra}, tag)


if __name__ == "__main__":
    unittest.main()
