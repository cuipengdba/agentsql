"""Materialize the iOS simulator project from the pinned Flutter SDK in a new build directory."""
import json
import plistlib
from pathlib import Path
import shutil
import subprocess
import sys

root = Path(__file__).resolve().parent
sdk = shutil.which("flutter")
if not sdk:
    raise SystemExit("Flutter is required")
info = json.loads(subprocess.check_output([sdk, "--version", "--machine"], text=True))
if info.get("frameworkRevision") != "493b58a7f990b9f69491a0116208c713946ece77":
    raise SystemExit("Use the pinned Flutter 3.50.3 SDK")
if len(sys.argv) != 2:
    raise SystemExit("Pass a fresh temporary build directory")
out = Path(sys.argv[1]).resolve()
if out.exists() or out.is_relative_to(root):
    raise SystemExit("Specify a new directory outside the mobile source tree")
subprocess.run([sdk, "create", "--no-pub", "--platforms=ios",
                "--org", "cn.agentsql", "--project-name", "agentsql_mobile", str(out)], check=True)
# This project has no dependency on the optional lint package in the sample app.
(out/"analysis_options.yaml").write_text("analyzer:\n  exclude:\n    - build/**\n",encoding="utf-8")
for name in ("pubspec.yaml", "pubspec.lock"):
    if (root/name).exists():
        shutil.copyfile(root/name, out/name)
for name in ("lib", "test"):
    for p in (out/name).glob("*.dart"):
        p.unlink()
    shutil.copytree(root/name, out/name, dirs_exist_ok=True)

info = out / "ios/Runner/Info.plist"
with info.open("rb") as f:
    values=plistlib.load(f)
values.update(
    CFBundleDisplayName="AgentSQL",
    CFBundleName="AgentSQL",
    NSCameraUsageDescription="扫描管理员提供的企业问数地址二维码。也可以手动输入，不需要相机权限。",
    CFBundleLocalizations=["zh-Hans","en"],
)
if values.get("NSAppTransportSecurity",{}).get("NSAllowsArbitraryLoads"):
    raise SystemExit("Unexpected iOS transport exception")
with info.open("wb") as f:
    plistlib.dump(values,f)
icons = out / "ios/Runner/Assets.xcassets/AppIcon.appiconset"
subprocess.run(["swift",str(root/"ios_icon.swift"),str(icons)],check=True)
subprocess.run([sdk,"pub","get","--enforce-lockfile"],cwd=out,check=True)
