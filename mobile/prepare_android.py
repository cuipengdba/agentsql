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
(out/"analysis_options.yaml").write_text("analyzer:\n  exclude:\n    - build/**\n",encoding="utf-8")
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
    override fun configureFlutterEngine(engine: io.flutter.embedding.engine.FlutterEngine) {
        super.configureFlutterEngine(engine)
        io.flutter.plugin.common.MethodChannel(engine.dartExecutor.binaryMessenger, "cn.agentsql.mobile/managed").setMethodCallHandler { call, result ->
            if (call.method != "read") { result.notImplemented(); return@setMethodCallHandler }
            try {
                val manager = getSystemService(android.content.Context.RESTRICTIONS_SERVICE) as android.content.RestrictionsManager
                val conf = manager.applicationRestrictions
                val values = mutableMapOf<String, Any>()
                if (conf.getBoolean(android.os.UserManager.KEY_RESTRICTIONS_PENDING, false)) {
                    result.error("pending","Configuration pending",null)
                    return@setMethodCallHandler
                }
                for (key in conf.keySet().filter { it.startsWith("agentsql_") }) {
                    @Suppress("DEPRECATION")
                    val value = conf.get(key)
                    if (value is String || value is Int) values[key] = value
                    else throw IllegalArgumentException()
                }
                result.success(values)
            } catch (e: Exception) { result.error("policy","Configuration unavailable",null) }
        }
    }
    override fun onCreate(state: android.os.Bundle?) {
        window.addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE)
        super.onCreate(state)
    }
}""")
xml = main/"res/xml"
xml.mkdir(exist_ok=True)
(xml/"managed.xml").write_text("""<restrictions xmlns:android="http://schemas.android.com/apk/res/android">
    <restriction android:key="agentsql_ask" android:title="@string/ask_host" android:restrictionType="string" />
    <restriction android:key="agentsql_gateway" android:title="@string/gateway_host" android:restrictionType="string" />
    <restriction android:key="agentsql_floor" android:title="@string/client_floor" android:restrictionType="integer" />
    <restriction android:key="agentsql_ring" android:title="@string/release_ring" android:restrictionType="string" />
</restrictions>""",encoding="utf-8")
(main/"res/values/managed.xml").write_text("""<resources>
    <string name="ask_host">企业问数 HTTPS 地址</string>
    <string name="gateway_host">安全网关 HTTPS 地址</string>
    <string name="client_floor">最低客户端构建号</string>
    <string name="release_ring">发布批次 pilot / wave / stable / hold</string>
</resources>""",encoding="utf-8")
patch(main/"AndroidManifest.xml","</application>",'<meta-data android:name="android.content.APP_RESTRICTIONS" android:resource="@xml/managed" />\n    </application>')
# No private key is supplied to Flutter, Gradle or CI. Sign verified unsigned
# release outputs separately on the controlled packaging host.
patch(app/"build.gradle.kts", 'signingConfig = signingConfigs.getByName("debug")', 'signingConfig = null')
print("Prepared Android project", out)
