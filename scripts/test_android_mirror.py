"""Offline release mirror checks. No account, production key or network."""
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


class PublicReferences(unittest.TestCase):
    tag = "v8.12.0"
    ref = "refs/tags/" + tag

    def test_retries_transport_failure_and_timeout_then_reads_both_refs(self):
        output = f"{'b' * 40}\t{self.ref}\n{'a' * 40}\t{self.ref}^{{}}\n"
        results = [subprocess.CompletedProcess([], 128), subprocess.TimeoutExpired(["git"], 25),
                   subprocess.CompletedProcess([], 0, stdout=output)]
        with patch.object(mirror.subprocess, "run", side_effect=results) as run, patch.object(mirror.time, "sleep") as sleep:
            self.assertEqual(mirror.refs(mirror.GITEE, self.tag), {self.ref: "b" * 40, self.ref + "^{}": "a" * 40})
        self.assertEqual([c.args[0] for c in sleep.call_args_list], [3, 9])
        self.assertEqual(run.call_count, 3)
        for call in run.call_args_list:
            self.assertIn("ls-remote", call.args[0])
            self.assertIn("credential.helper=", call.args[0])
            self.assertEqual(call.kwargs["env"]["GIT_TERMINAL_PROMPT"], "0")

    def test_successful_read_is_final_even_if_empty_or_divergent(self):
        for output, expected in [("", {}), (f"{'a' * 40}\t{self.ref}\n", {self.ref: "a" * 40})]:
            with patch.object(mirror.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, stdout=output)) as run, \
                 patch.object(mirror.time, "sleep") as sleep:
                self.assertEqual(mirror.refs(mirror.GITEE, self.tag), expected)
                run.assert_called_once()
                sleep.assert_not_called()

    def test_retry_limit_fails_closed(self):
        with patch.object(mirror.subprocess, "run", return_value=subprocess.CompletedProcess([], 128)) as run, \
             patch.object(mirror.time, "sleep"):
            with self.assertRaisesRegex(mirror.MirrorError, "public Git references"):
                mirror.refs(mirror.GITEE, self.tag)
        self.assertEqual(run.call_count, 3)


class ProjectDescription(unittest.TestCase):
    def setUp(self):
        self.tag = "v8.10.3"
        self.gh = {"tag_name": self.tag, "draft": False, "prerelease": False}
        self.gt = {"tag_name": self.tag, "target_commitish": "a" * 40, "prerelease": False}
        self.project = {"id": 1, "name": "AgentSQL", "full_name": "dbaer/agentsql",
                        "homepage": "https://agentsql.cn", "private": False, "default_branch": "main",
                        "description": "正文 v1.2.3 · https://agentsql.cn · 当前正式版 v5.0.0"}
        self.writes = []
        self.apply = True
        self.clear_homepage = False
        self.interrupt = False

    def api(self, url, **options):
        if url == mirror.GITHUB_API + "/releases/latest":
            return self.gh
        if url == mirror.GITEE_API + "/latest":
            return self.gt
        self.assertEqual(url, mirror.GITEE_PROJECT)
        if options.get("method") == "PATCH":
            self.assertEqual(options["token"], "mock")
            self.writes.append(options["fields"])
            if self.apply:
                self.project.update(options["fields"])
                if self.clear_homepage or "homepage" not in options["fields"]:
                    self.project["homepage"] = None
            if self.interrupt:
                raise mirror.ReadInterrupted("no response")
        else:
            self.assertNotIn("token", options)
        return self.project.copy()

    def sync(self, *, allow_upstream=False):
        ref = "refs/tags/" + self.tag
        with patch.dict(mirror.os.environ, {"GITEE_TOKEN": "mock"}), \
             patch.object(mirror, "refs", return_value={ref: "b" * 40, ref + "^{}": "a" * 40}), \
             patch.object(mirror, "api", side_effect=self.api), patch.object(mirror.time, "sleep"):
            return mirror.sync_description(self.tag, allow_upstream=allow_upstream)

    def test_web_release_then_mirror_catches_up(self):
        self.gh["target_commitish"] = "main"
        self.gt["tag_name"] = "v8.9.8"
        with self.assertRaises(mirror.MirrorError):
            self.sync()
        self.assertEqual(self.writes, [])
        self.sync(allow_upstream=True)
        self.assertTrue(self.project["description"].endswith(" · GitHub 当前正式版 v8.10.3"))
        self.assertEqual(self.sync(allow_upstream=True)["description"], "verified unchanged")
        self.gt["tag_name"] = self.tag
        self.sync()
        self.assertEqual(self.project["description"], "正文 v1.2.3 · https://agentsql.cn · 当前正式版 v8.10.3")
        self.assertEqual(len(self.writes), 2)
        self.assertEqual(self.sync(allow_upstream=True)["description"], "verified unchanged")

    def test_upstream_mode_rejects_conflicts_and_downgrades(self):
        for key, value in (("target_commitish", "b" * 40), ("tag_name", "v8.11.0"),
                           ("tag_name", "v8.10.2-rc1"), ("prerelease", True)):
            with self.subTest(key=key), patch.dict(self.gt, {key: value}), self.assertRaises(mirror.MirrorError):
                self.sync(allow_upstream=True)
        self.assertEqual(self.writes, [])

    def test_release_changed_before_writing(self):
        original = self.api

        def advance(url, **options):
            if url == mirror.GITEE_PROJECT:
                self.gh["tag_name"] = "v8.10.4"
            return original(url, **options)

        with patch.object(self, "api", side_effect=advance), self.assertRaises(mirror.MirrorError):
            self.sync(allow_upstream=True)
        self.assertEqual(self.writes, [])

    def test_preserves_text_and_replay_is_read_only(self):
        self.assertEqual(self.sync()["previous"], "v5.0.0")
        self.assertEqual(self.sync()["description"], "verified unchanged")
        self.assertEqual(self.writes, [{"name": "AgentSQL",
                                      "homepage": "https://agentsql.cn",
                                      "description": "正文 v1.2.3 · https://agentsql.cn · 当前正式版 v8.10.3"}])

    def test_repair_missing_homepage_with_current_tag(self):
        self.project.update(homepage=None, description="已有正文 · 当前正式版 " + self.tag)
        self.assertEqual(self.sync()["description"], "verified updated")
        self.assertEqual(self.project["homepage"], "https://agentsql.cn")
        self.assertEqual(self.project["description"], "已有正文 · 当前正式版 " + self.tag)
        self.assertEqual(self.sync()["description"], "verified unchanged")
        self.assertEqual(len(self.writes), 1)

    def test_custom_homepage_survives_upgrade(self):
        self.project["homepage"] = "https://example.org/custom"
        self.sync()
        self.assertEqual(self.project["homepage"], "https://example.org/custom")

    def test_failed_homepage_verification_blocks_success(self):
        self.clear_homepage = True
        with self.assertRaisesRegex(mirror.MirrorError, "verification failed"):
            self.sync()
        self.assertEqual(len(self.writes), 1)

    def test_historical_run_cannot_reset_latest(self):
        self.gh["tag_name"] = "v8.11.0"
        self.assertIn("skipped", self.sync()["description"])
        self.assertEqual(self.writes, [])

    def test_mismatched_or_unstable_release_is_rejected(self):
        for report, key, value in ((self.gh, "prerelease", True), (self.gh, "draft", True),
                                   (self.gt, "prerelease", True), (self.gt, "tag_name", "v8.10.2"),
                                   (self.gt, "target_commitish", "b" * 40)):
            with self.subTest(key=key), patch.dict(report, {key: value}), self.assertRaises(mirror.MirrorError):
                self.sync()
        self.assertEqual(self.writes, [])

    def test_preserves_custom_text_and_newer_release(self):
        for text in ("custom", "当前正式版 v9.0.0", "当前正式版 v5.0.0 · 当前正式版 v8.10.2"):
            self.project["description"] = text
            with self.assertRaises(mirror.MirrorError):
                self.sync()
        self.assertEqual(self.writes, [])

    def test_interrupted_write_verified_without_replay(self):
        self.interrupt = True
        self.assertEqual(self.sync()["description"], "verified updated")
        self.assertEqual(len(self.writes), 1)

    def test_failed_anonymous_readback_fails_workflow(self):
        self.apply = False
        with self.assertRaisesRegex(mirror.MirrorError, "verification failed"):
            self.sync()
        self.assertEqual(len(self.writes), 1)


class AndroidDelivery(unittest.TestCase):
    def test_full_mirror_quota_on_smaller_files_keeps_signed_apk_link(self):
        tag = "v7.8.0"
        source = "a" * 40
        apk = mirror.android_artifact(tag)
        release = {"id": 123, "name": tag, "tag_name": tag, "target_commitish": source,
                   "prerelease": False, "body": "release"}
        report = {"body": "release", "name": tag}
        provenance = {"version": tag, "source": {"commit": source, "dirtyAtBuild": False,
                                                 "repository": mirror.GITHUB}}
        files = {"provenance.json": json.dumps(provenance).encode(), apk + ".sig.json": b"sig",
                 apk: bytes(1024)}
        assets = {n: {"browser_download_url": f"{mirror.GITHUB}/releases/download/{tag}/{n}",
                      "size": len(data)} for n, data in files.items()}
        seen = []

        def api(url, **options):
            if url.endswith("/attach_files"):
                return []
            if options.get("method") == "PATCH":
                release["body"] = options["fields"]["body"]
            return release

        def upload(url, token, name, data):
            seen.append(name)
            raise mirror.AttachmentTooLarge("limit")

        with patch.dict(mirror.os.environ, {"GITEE_TOKEN": "mock"}), \
             patch.object(mirror, "github_release", return_value=(report, assets)), \
             patch.object(mirror, "refs", return_value={"refs/tags/" + tag: source}), \
             patch.object(mirror, "load_verification_assets", return_value=files), \
             patch.object(mirror, "api", side_effect=api), patch.object(mirror, "upload", side_effect=upload):
            result = mirror.sync(tag, False, 0)
        self.assertEqual(seen, [apk + ".sig.json", "provenance.json"])
        self.assertEqual(result["quotaSkipped"], [apk])
        self.assertNotIn(apk, result["sizeRejected"])
        self.assertIn(apk, result["githubOnly"])
        self.assertIn(f"]({assets[apk]['browser_download_url']})（因 Gitee 附件大小限制未上传", release["body"])

    def test_quota_requires_confirmed_limits_for_every_other_smaller_asset(self):
        apk = mirror.android_artifact("v7.8.0")
        files = {apk: b"large", "x": b"1", "y": b"2"}
        self.assertTrue(mirror.apk_quota_blocked(apk, apk, files, {"x", "y"}))
        self.assertFalse(mirror.apk_quota_blocked(apk, apk, files, {"x"}))
        self.assertFalse(mirror.apk_quota_blocked(apk, apk, files, set()))
        self.assertFalse(mirror.apk_quota_blocked("x", apk, files, {apk, "y"}))
        self.assertFalse(mirror.apk_quota_blocked(apk, apk, {apk: b"x"}, set()))
        self.assertFalse(mirror.apk_quota_blocked(apk, apk, {apk: b"x", "y": b"bigger"}, {"y"}))

    def test_boundaries(self):
        for tag in ("v7.7.0", "v6.20.0", "v7.80.0", "v7.8.0-rc1"):
            self.assertIsNone(mirror.android_artifact(tag))
        for minor in range(8, 21):
            tag = f"v7.{minor}.0"
            self.assertEqual(mirror.android_artifact(tag), f"agentsql-{tag}-android.apk")

        for index in range(1, 11):
            for tag in (f"v7.20.{index}", f"v8.{index}.0"):
                self.assertEqual(mirror.android_artifact(tag), f"agentsql-{tag}-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.1"), "agentsql-v8.10.1-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.2"), "agentsql-v8.10.2-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.3"), "agentsql-v8.10.3-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.4"), "agentsql-v8.10.4-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.5"), "agentsql-v8.10.5-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.6"), "agentsql-v8.10.6-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.7"), "agentsql-v8.10.7-android.apk")
        self.assertEqual(mirror.android_artifact("v8.10.8"), "agentsql-v8.10.8-android.apk")
        self.assertEqual(mirror.android_artifact("v8.11.0"), "agentsql-v8.11.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.12.0"), "agentsql-v8.12.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.13.0"), "agentsql-v8.13.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.14.0"), "agentsql-v8.14.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.15.0"), "agentsql-v8.15.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.16.0"), "agentsql-v8.16.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.17.0"), "agentsql-v8.17.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.18.0"), "agentsql-v8.18.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.19.0"), "agentsql-v8.19.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.20.0"), "agentsql-v8.20.0-android.apk")
        self.assertEqual(mirror.android_artifact("v8.20.1"), "agentsql-v8.20.1-android.apk")
        self.assertEqual(mirror.android_artifact("v8.20.2"), "agentsql-v8.20.2-android.apk")
        for tag in ("v8.10.9", "v7.19.1", "v7.20.01", "v7.20.11", "v7.21.0", "v8.0.0", "v8.1.1",
                    "v8.01.0", "v8.10.0-rc1", "v8.20.3", "v8.21.0", "v8.1.0\n"):
            self.assertIsNone(mirror.android_artifact(tag))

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
