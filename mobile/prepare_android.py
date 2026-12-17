"""Materialize the Android shell from the pinned Flutter SDK in a new build directory."""
import json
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
subprocess.run([sdk, "create", "--no-pub", "--platforms=android",
                "--org", "cn.agentsql", "--project-name", "agentsql_mobile", str(out)], check=True)
# This project has no dependency on the optional lint package in the sample app.
(out/"analysis_options.yaml").write_text("analyzer:\n  language:\n    strict-casts: false\n",encoding="utf-8")
for name in ("pubspec.yaml", "pubspec.lock"):
    if (root/name).exists():
        shutil.copyfile(root/name, out/name)
for name in ("lib", "test"):
    for p in (out/name).glob("*.dart"):
        p.unlink()
    shutil.copytree(root/name, out/name, dirs_exist_ok=True)

def patch(file, before, after):
    data = file.read_text(encoding="utf-8")
    if data.count(before) != 1:
        raise SystemExit(f"Unexpected Android template in {file.name}")
    file.write_text(data.replace(before, after), encoding="utf-8", newline="\n")

app = out/"android/app"
main = app/"src/main"
patch(main/"AndroidManifest.xml", "<application", """<uses-permission android:name="android.permission.INTERNET" />
    <uses-permission android:name="android.permission.CAMERA" />
    <uses-feature android:name="android.hardware.camera" android:required="false" />
    <application
        android:allowBackup="false"
        android:usesCleartextTraffic="false"
        """)
patch(main/"AndroidManifest.xml", 'android:label="agentsql_mobile"', 'android:label="AgentSQL"')
patch(main/"AndroidManifest.xml", 'android:icon="@mipmap/ic_launcher"', 'android:icon="@drawable/agentsql"')
shutil.copyfile(root/"icon.xml", main/"res/drawable/agentsql.xml")
patch(main/"kotlin/cn/agentsql/agentsql_mobile/MainActivity.kt",
      "class MainActivity : FlutterActivity()", """class MainActivity : FlutterActivity() {
    override fun onCreate(state: android.os.Bundle?) {
        window.addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE)
        super.onCreate(state)
    }
}""")
# No private key is supplied to Flutter, Gradle or CI. Sign verified unsigned
# release outputs separately on the controlled packaging host.
patch(app/"build.gradle.kts", 'signingConfig = signingConfigs.getByName("debug")', 'signingConfig = null')
print("Prepared Android project", out)
