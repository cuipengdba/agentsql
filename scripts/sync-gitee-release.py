#!/usr/bin/env python3
"""Mirror an already published, signed AgentSQL release to Gitee."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener
import uuid


GITHUB = "https://github.com/cuipengdba/agentsql"
GITHUB_API = "https://api.github.com/repos/cuipengdba/agentsql"
GITEE = "https://gitee.com/dbaer/agentsql"
GITEE_PROJECT = "https://gitee.com/api/v5/repos/dbaer/agentsql"
GITEE_API = GITEE_PROJECT + "/releases"
KEY_HASH = "83d507dd59659aff490725184b2e65a5c1036181fc79c350028905df723a1542"
KEY_NAME = "ed25519-release-public-key.json"
FILE_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,179}")
SHA256 = re.compile(r"[0-9a-f]{64}")
NOTES_MARKER = "<!-- agentsql-github-release-assets -->"
MAX_VERIFICATION_BYTES = 4_000_000
MAX_ANDROID_BYTES = 100_000_000


def android_artifact(tag):
    if re.fullmatch(r"v(?:7\.(?:[89]|1[0-9])\.0|7\.20\.(?:[0-9]|10)|8\.(?:[1-9]|10|11|12|13|14|15|16|17|18|19|20)\.0|8\.20\.[12]|8\.10\.[12345678])", tag):
        return f"agentsql-{tag}-android.apk"
    return None


class MirrorError(RuntimeError):
    pass


class AttachmentTooLarge(MirrorError):
    pass


class ReadInterrupted(MirrorError):
    pass


class Redirects(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        host = urlsplit(newurl)
        if req.has_header("Authorization") or host.scheme != "https" or host.username or host.password:
            raise MirrorError("Unsafe release download redirect")
        if not (host.hostname in {"github.com", "gitee.com"} or
                (host.hostname or "").endswith((".githubusercontent.com", ".gitee.com", ".giteeusercontent.com"))):
            raise MirrorError("Unexpected release download host")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def request(url, *, method="GET", token="", data=None, content_type="", limit=MAX_VERIFICATION_BYTES):
    # Never replay writes automatically. An ambiguous upload requires a fresh listing.
    for attempt in range(3):
        try:
            return request_once(url, method, token, data, content_type, limit)
        except ReadInterrupted:
            if method != "GET" or attempt == 2:
                raise
            time.sleep(5 * (attempt + 1))


def request_once(url, method, token, data, content_type, limit):
    headers = {"User-Agent": "AgentSQL-release-mirror"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    if content_type:
        headers["Content-Type"] = content_type
    try:
        timeout = 165 if method == "POST" else 60
        with build_opener(Redirects()).open(Request(url, data=data, headers=headers, method=method), timeout=timeout) as stream:
            data = stream.read(limit + 1)
    except HTTPError as exc:
        if method == "POST" and url.endswith("/attach_files") and exc.code in (400, 413, 422):
            msg = exc.read(4096).decode("utf-8", "replace").lower()
            if exc.code == 413 or ("大小" in msg and "超出" in msg) or "file too large" in msg:
                raise AttachmentTooLarge("Gitee rejected the attachment size") from None
        raise MirrorError(f"Release request {method} failed with HTTP {exc.code}") from None
    except (URLError, TimeoutError, OSError):
        raise ReadInterrupted(f"Release request {method} failed to connect or read") from None
    if len(data) > limit:
        raise MirrorError("Response exceeded the permitted download size")
    return data


def api(url, *, method="GET", token="", fields=None):
    form = None if fields is None else urlencode(fields).encode()
    return json.loads(request(url, method=method, token=token, data=form,
                              content_type="application/x-www-form-urlencoded" if form else ""))


def refs(repo, tag):
    ref = f"refs/tags/{tag}"
    cmd = ["git", "-c", "credential.helper=", "ls-remote", f"{repo}.git", ref, ref + "^{}"]
    # Retry failed public reads only. A successful read, including an absent
    # or different tag, must go straight to the existing comparison.
    for delay in (0, 3, 9):
        if delay:
            time.sleep(delay)
        try:
            result = subprocess.run(cmd, capture_output=True, text=True, timeout=25, check=False,
                                    env={**os.environ, "GIT_TERMINAL_PROMPT": "0"})
        except subprocess.TimeoutExpired:
            continue
        if result.returncode == 0:
            return dict(line.split("\t", 1)[::-1] for line in result.stdout.splitlines())
    raise MirrorError("Could not read the public Git references")


def github_release(tag):
    report = api(f"{GITHUB_API}/releases/tags/{tag}", token=os.environ.get("GH_TOKEN", ""))
    if report["tag_name"] != tag or report["draft"] or report["prerelease"]:
        raise MirrorError("The exact GitHub tag must be a public stable release")
    assets = {}
    for asset in report["assets"]:
        name = asset["name"]
        expected_url = f"{GITHUB}/releases/download/{tag}/{name}"
        digest = asset.get("digest") or ""
        if not (FILE_NAME.fullmatch(name) and name not in assets and SHA256.fullmatch(digest.removeprefix("sha256:")) and
                digest.startswith("sha256:") and asset["browser_download_url"] == expected_url and
                asset["state"] == "uploaded" and asset["size"] > 0):
            raise MirrorError("GitHub release asset metadata is incomplete or inconsistent")
        assets[name] = asset
    return report, assets


def validate_bytes(name, data, asset):
    if len(data) != asset["size"] or f"sha256:{hashlib.sha256(data).hexdigest()}" != asset["digest"]:
        raise MirrorError(f"Asset SHA-256 or size differs for {name}")


def decode_base64(value):
    return base64.b64decode(value + "=" * (-len(value) % 4), validate=True)


def verify_signatures(files, tag):
    key_data = files[KEY_NAME]
    if hashlib.sha256(key_data).hexdigest() != KEY_HASH:
        raise MirrorError("Release public key does not match the independently pinned key")
    key = json.loads(key_data)
    public_der = bytes.fromhex("302a300506032b6570032100") + decode_base64(key["publicKeyBase64"])
    with tempfile.TemporaryDirectory(prefix="agentsql-gitee-signatures-") as directory:
        root = Path(directory)
        (root / "public.der").write_bytes(public_der)
        payloads = ["SHA256SUMS", "provenance.json", f"agentsql-{tag}.spdx.json"]
        if apk := android_artifact(tag):
            payloads.append(apk)
        for name in payloads:
            content = files[name]
            signature = json.loads(files[f"{name}.sig.json"])
            if (signature["signedArtifact"] != name or signature["keyId"] != key["keyId"] or
                    signature["keyClass"] != "release" or signature["algorithm"] != "Ed25519" or
                    signature["artifactSHA256"] != hashlib.sha256(content).hexdigest()):
                raise MirrorError(f"Signature envelope differs for {name}")
            (root / "payload").write_bytes(content)
            (root / "signature").write_bytes(decode_base64(signature["signatureBase64"]))
            verified = subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-keyform", "DER",
                                       "-inkey", "public.der", "-rawin", "-in", "payload", "-sigfile", "signature"],
                                      cwd=root, capture_output=True, timeout=15, check=False)
            if verified.returncode:
                raise MirrorError(f"Ed25519 verification failed for {name}")


def load_verification_assets(assets, tag):
    sbom = f"agentsql-{tag}.spdx.json"
    outer = f"agentsql-{tag}-offline.tar.gz"
    names = (KEY_NAME, "SHA256SUMS", "SHA256SUMS.sig.json", "VERIFYING-SIGNATURES.md",
             "provenance.json", "provenance.json.sig.json", sbom, f"{sbom}.sig.json", f"{outer}.sig.json")
    files = {}
    for name in names:
        asset = assets.get(name)
        if not asset or asset["size"] > MAX_VERIFICATION_BYTES:
            raise MirrorError(f"Required verification asset is missing or too large: {name}")
        files[name] = request(asset["browser_download_url"])
        validate_bytes(name, files[name], asset)
    # Android is shipped independently of the Linux offline archive. It must
    # pass detached release verification before the mirror is allowed to write.
    apk = android_artifact(tag)
    if apk:
        for name, bound in ((apk + ".sig.json", 4096), (apk, MAX_ANDROID_BYTES)):
            asset = assets.get(name)
            if not asset or not 0 < asset["size"] <= bound:
                raise MirrorError(f"Android release asset missing or too large: {name}")
            files[name] = request(asset["browser_download_url"], limit=bound)
            validate_bytes(name, files[name], asset)
    verify_signatures(files, tag)
    manifest = {}
    for line in files["SHA256SUMS"].decode("utf-8").splitlines():
        digest, name = line.split("  ", 1)
        if not SHA256.fullmatch(digest) or name in manifest:
            raise MirrorError("Invalid entry in the signed SHA-256 manifest")
        manifest[name] = f"sha256:{digest}"
    unhashed = {"SHA256SUMS", "SHA256SUMS.sig.json", outer, f"{outer}.sig.json"}
    if apk:
        unhashed.update((apk, apk + ".sig.json"))
    if set(manifest) != assets.keys() - unhashed or any(assets[n]["digest"] != value for n, value in manifest.items()):
        raise MirrorError("GitHub assets differ from the signed SHA-256 inventory")
    outer_signature = json.loads(files[f"{outer}.sig.json"])
    if outer_signature["signedArtifact"] != outer or f"sha256:{outer_signature['artifactSHA256']}" != assets[outer]["digest"]:
        raise MirrorError("The offline archive metadata differs from its detached signature")
    return files


def release_notes(report, tag, assets, body=None, limited=()):
    github_body = (report["body"] or "").replace(f"{GITHUB}/blob/{tag}/", f"{GITEE}/blob/{tag}/")
    body = github_body if body is None else body.partition(NOTES_MARKER)[0].rstrip()
    links = [
        f"- [{name}]({asset['browser_download_url']})" +
        ("（因 Gitee 附件大小限制未上传，请下载 GitHub 原件）"
         if name in limited or asset["size"] > 100_000_000 else "")
        for name, asset in sorted(assets.items())
    ]
    return "\n".join([body.rstrip(), "", NOTES_MARKER, "", "## GitHub 原始发行版与完整下载",
                     "", f"[GitHub 原始发行版]({GITHUB}/releases/tag/{tag})",
                     "", "可用的验签附件见本页附件区。下列链接指向同一批 GitHub 原件。", "", *links, ""])


def upload(url, token, name, data):
    boundary = f"agentsql-{uuid.uuid4().hex}"
    header = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
              "Content-Type: application/octet-stream\r\n\r\n").encode()
    end = f"\r\n--{boundary}--\r\n".encode()
    request(url, method="POST", token=token, data=header + data + end,
            content_type=f"multipart/form-data; boundary={boundary}")


def apk_quota_blocked(name, apk, files, limited):
    # A large POST may disconnect before the client receives the quota response.
    # Infer a quota block only from explicit size rejections in this same run.
    return (name == apk and bool(limited) and limited == files.keys() - {apk}
            and all(len(files[n]) < len(files[apk]) for n in limited))


def sync(tag, check_only, wait_seconds):
    report, assets = github_release(tag)
    gh_ref = refs(GITHUB, tag)
    ref = f"refs/tags/{tag}"
    source = gh_ref.get(ref + "^{}", gh_ref.get(ref, ""))
    if not re.fullmatch(r"[a-f0-9]{40}", source):
        raise MirrorError("GitHub did not expose the release tag")
    deadline = time.monotonic() + wait_seconds
    while True:
        mirror_ref = refs(GITEE, tag)
        if mirror_ref == gh_ref:
            break
        if mirror_ref or time.monotonic() >= deadline:
            raise MirrorError("Gitee tag must match the exact GitHub tag and commit")
        time.sleep(10)
    files = load_verification_assets(assets, tag)
    provenance = json.loads(files["provenance.json"])
    if (provenance["version"] != tag or provenance["source"]["commit"] != source or
            provenance["source"]["repository"] != GITHUB or provenance["source"]["dirtyAtBuild"] is not False):
        raise MirrorError("Signed build provenance differs from the mirrored release")
    if check_only:
        return {"tag": tag, "source": source, "githubAssets": len(assets), "verifiedOriginals": len(files), "checkOnly": True}
    token = os.environ.get("GITEE_TOKEN", "")
    if not token:
        raise MirrorError("The GITEE_TOKEN release secret is not configured")
    release_url = f"{GITEE_API}/tags/{tag}"
    release = api(release_url, token=token)
    if release is None:
        release = api(GITEE_API, method="POST", token=token, fields={
            "tag_name": tag, "name": report["name"], "target_commitish": source,
            "body": release_notes(report, tag, assets), "prerelease": "false",
        })
    if (release["tag_name"] != tag or release["target_commitish"] != source or release["prerelease"] or
            not isinstance(release["id"], int) or release["id"] < 1):
        raise MirrorError("Gitee release does not match the GitHub release commit")
    gitee_release = f"{GITEE_API}/{release['id']}"
    gitee_assets = f"{gitee_release}/attach_files"
    attachments = api(gitee_assets, token=token)
    existing = {asset["name"]: asset["browser_download_url"] for asset in attachments}
    if len(existing) != len(attachments):
        raise MirrorError("Duplicate Gitee attachment names require review")
    limited = set()
    quota_skipped = set()
    for name, data in sorted(files.items(), key=lambda pair: len(pair[1])):
        print(f"Checking {name} ({len(data)} bytes)", flush=True)
        public = f"{GITEE}/releases/download/{tag}/{name}"
        if name in existing and existing[name] != public:
            raise MirrorError(f"Unexpected Gitee attachment URL for {name}")
        if name not in existing:
            if apk_quota_blocked(name, android_artifact(tag), files, limited):
                if any(a["name"] == name for a in api(gitee_assets, token=token)):
                    raise MirrorError("Check the conflicting Gitee attachment")
                quota_skipped.add(name)
                print(f"All smaller attachments rejected by size, retaining verified GitHub link for {name}", flush=True)
                continue
            for attempt in range(3):
                try:
                    upload(gitee_assets, token, name, data)
                    break
                except AttachmentTooLarge:
                    # A repository quota can also block small files. Keep the verified
                    # GitHub original only after ruling out an ambiguous successful write.
                    if any(a["name"] == name for a in api(gitee_assets, token=token)):
                        raise MirrorError("Check the conflicting Gitee attachment")
                    limited.add(name)
                    print(f"Attachment limit confirmed for {name}, retaining verified GitHub link", flush=True)
                    break
                except MirrorError as error:
                    print(f"{name} attempt {attempt+1}: {error}", flush=True)
                    time.sleep(5 + attempt * 5)
                    refreshed = api(gitee_assets, token=token)
                    matches = [a for a in refreshed if a["name"] == name]
                    if len(matches) == 1 and matches[0]["browser_download_url"] == public:
                        break
                    if matches or attempt == 2 or "HTTP 403" in str(error) or "HTTP 401" in str(error):
                        raise
        if name not in limited:
            size_limit = MAX_ANDROID_BYTES if name == android_artifact(tag) else MAX_VERIFICATION_BYTES
            validate_bytes(name, request(public, limit=size_limit), assets[name])

    fallback = limited | quota_skipped
    body = release_notes(report, tag, assets, release["body"] or None, fallback)
    if (release["body"] or "").strip() != body.strip():
        api(gitee_release, method="PATCH", token=token, fields={
            "tag_name": tag, "name": release["name"], "body": body, "prerelease": "false",
            "target_commitish": source,
        })
    published = api(release_url)
    if (published["id"] != release["id"] or published["target_commitish"] != source or published["prerelease"] or
            published["name"] != report["name"] or
            any(f"]({assets[n]['browser_download_url']})（因 Gitee 附件大小限制未上传" not in published["body"] for n in fallback) or
            any(f"]({item['browser_download_url']})" not in published["body"] for item in assets.values())):
        raise MirrorError("Anonymous Gitee release verification failed")
    latest = api(f"{GITHUB_API}/releases/latest", token=os.environ.get("GH_TOKEN", ""))["tag_name"]
    if latest == tag and api(f"{GITEE_API}/latest")["tag_name"] != tag:
        raise MirrorError("The latest published GitHub release is missing from Gitee latest")
    return {"tag": tag, "source": source, "githubAssets": len(assets), "giteeAssetsVerified": sorted(files.keys() - fallback),
            "githubOnly": sorted(assets.keys() - (files.keys() - fallback) - existing.keys()),
            "sizeRejected": sorted(limited), "quotaSkipped": sorted(quota_skipped),
            "ed25519Verified": ["SHA256SUMS", "provenance.json", f"agentsql-{tag}.spdx.json"] +
                               ([android_artifact(tag)] if android_artifact(tag) else []),
            "url": f"{GITEE}/releases/tag/{tag}"}


def version_number(tag):
    if not re.fullmatch(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)", tag):
        raise MirrorError("Expected a stable version number")
    return tuple(map(int, tag[1:].split(".")))


def sync_description(tag, *, allow_upstream=False):
    """A metadata-only dispatch may explicitly credit a newer upstream release."""
    latest = api(f"{GITHUB_API}/releases/latest", token=os.environ.get("GH_TOKEN", ""))
    if latest["draft"] is not False or latest["prerelease"] is not False:
        raise MirrorError("Expected a stable GitHub release")
    if latest["tag_name"] != tag:
        # Replaying a historical release must never move the project backwards.
        return {"tag": tag, "description": "skipped non-latest release"}
    ref = f"refs/tags/{tag}"
    github_refs = refs(GITHUB, tag)
    source = github_refs.get(ref + "^{}", github_refs.get(ref, ""))
    release = api(f"{GITEE_API}/latest")
    # GitHub's web UI can set target_commitish to a branch. Use the public tag
    # for its commit. Never disguise a conflicting Gitee release as a lagging one.
    pending = allow_upstream and version_number(release["tag_name"]) < version_number(tag)
    if (not re.fullmatch(r"[a-f0-9]{40}", source) or release["prerelease"] is not False or
            (not pending and (release["tag_name"] != tag or release["target_commitish"] != source))):
        raise MirrorError("Gitee latest must match the stable GitHub tag and commit")

    project = api(GITEE_PROJECT)
    if project["full_name"] != "dbaer/agentsql" or project["private"] is not False:
        raise MirrorError("Unexpected Gitee project")
    text = project["description"]
    suffix = re.search(r"(?:GitHub )?当前正式版\s+(v[0-9]+\.[0-9]+\.[0-9]+)(\s*)\Z", text)
    if not suffix or text.count("当前正式版") != 1:
        raise MirrorError("Review the missing or ambiguous Gitee version suffix")
    old = suffix.group(1)
    # Gitee clears an omitted homepage on PATCH. Retain custom URLs and repair
    # the missing official link even if an earlier write already set the tag.
    homepage = project["homepage"] or "https://agentsql.cn"
    marker = "GitHub 当前正式版 " if pending else "当前正式版 "
    updated = text[:suffix.start()] + marker + tag + suffix.group(2)
    if updated == text and project["homepage"] == homepage:
        return {"tag": tag, "description": "verified unchanged"}
    if version_number(old) > version_number(tag):
        raise MirrorError("Refusing a Gitee description downgrade")
    token = os.environ.get("GITEE_TOKEN", "")
    if not token:
        raise MirrorError("The GITEE_TOKEN release secret is not configured")
    if api(f"{GITHUB_API}/releases/latest", token=os.environ.get("GH_TOKEN", ""))["tag_name"] != tag:
        raise MirrorError("Latest GitHub release changed before the description update")
    try:
        api(GITEE_PROJECT, method="PATCH", token=token,
            fields={"name": project["name"], "description": updated, "homepage": homepage})
    except ReadInterrupted:
        # The write may have succeeded. Read it back rather than issuing a second PATCH.
        pass
    for delay in (0, 3, 9):
        if delay:
            time.sleep(delay)
        public = api(GITEE_PROJECT)
        if any(public[k] != project[k] for k in ("id", "name", "full_name", "private", "default_branch")):
            raise MirrorError("Gitee project metadata changed during description verification")
        if public["description"] == updated and public["homepage"] == homepage:
            return {"tag": tag, "source": source, "description": "verified updated", "previous": old}
        if public["description"] not in (text, updated) or public["homepage"] not in (project["homepage"], homepage):
            break
    raise MirrorError("Public Gitee description verification failed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--check", action="store_true", help="Verify public Git references and signed assets without publishing")
    mode.add_argument("--description-only", action="store_true", help="Reconcile only the Gitee stable version suffix")
    parser.add_argument("--allow-upstream", action="store_true", help="Label a newer stable release as GitHub-only")
    parser.add_argument("--wait-for-tag", type=int, default=0)
    args = parser.parse_args()
    if args.allow_upstream and not args.description_only:
        parser.error("--allow-upstream requires --description-only")
    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", args.tag) or not 0 <= args.wait_for_tag <= 300:
        parser.error("an exact stable release tag and a wait of up to 300 seconds are required")
    try:
        if args.description_only:
            result = sync_description(args.tag, allow_upstream=args.allow_upstream)
        else:
            result = sync(args.tag, args.check, args.wait_for_tag)
        print(json.dumps(result, ensure_ascii=False))
    except MirrorError as exc:
        parser.exit(1, f"{exc}\n")
    except (KeyError, TypeError, ValueError, OSError, subprocess.TimeoutExpired):
        parser.exit(1, "Release API data, signatures, or local verification tools were not usable\n")


if __name__ == "__main__":
    main()
