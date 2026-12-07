"""Isolated smoke test of the signed native Q&A binary and a cached local model."""

from contextlib import ExitStack, closing
from hashlib import file_digest
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import tarfile
import tempfile
import time
from urllib import error, request

TASK = Path(os.environ["RUNNER_TEMP"])
MODEL_ROOT = TASK / "qa-model"
MODEL = "Qwen3-0.6B-Q8_0.gguf"
IMAGE = "debian:12"
LLAMA = "ghcr.io/ggml-org/llama.cpp@sha256:8c74db29f1a2bef3f0a331b52c4d6214601dfceed4bee0b94cc48b3b23ff257d"
HTTP = request.build_opener(request.ProxyHandler({}))


def docker(*args, env=None, data=None, check=True):
    result = subprocess.run(["docker", *args], input=data, env=env, capture_output=True, text=True, timeout=75)
    if check and result.returncode:
        raise RuntimeError(f"isolated Docker {args[0]} failed code={result.returncode}")
    return result


def wait(label, predicate, seconds=100):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if predicate():
            return
        time.sleep(0.75)
    raise RuntimeError(f"{label} did not become ready")


def call(origin, route, body=None, token=None, method=None, timeout=60):
    headers = {"Accept": "application/json, text/event-stream", "Content-Type": "application/json"}
    if token:
        headers["X-SQLBOT-TOKEN" if (route.startswith(("/api/v1/chat/", "/api/v1/agentsql/metrics", "/api/v1/login/logout"))) else "Authorization"] = "Bearer " + token
    query = request.Request(
        origin + route, None if body is None else json.dumps(body).encode(), headers, method=method
    )
    try:
        with HTTP.open(query, timeout=timeout) as response:
            return response.status, response.read().decode()
    except error.HTTPError as exc:
        return exc.code, exc.read().decode()
    except OSError:
        return 0, ""


def document(origin, route, body=None, token=None):
    status, raw = call(origin, route, body, token)
    if status not in (200, 201):
        raise RuntimeError(f"{route} returned HTTP {status}")
    data = json.loads(raw)
    return data.get("data", data)


def digest(path):
    with path.open("rb") as source:
        return file_digest(source, "sha256").hexdigest()


def run():
    version = "v5.15.0"
    source = "eb61843fc67e9d1d8fa27e86429193913c7022ea"
    archive = Path(os.environ["AGENTSQL_QA_NATIVE_ARCHIVE"])
    print("PACKAGED_NATIVE_SHA256="+digest(archive), flush=True)
    assert digest(MODEL_ROOT/MODEL) == "9465e63a22add5354d9bb4b99e90117043c7124007664907259bd16d043bb031"

    def reserve_port():
        with closing(socket.socket()) as listener:
            listener.bind(("127.0.0.1", 0))
            return listener.getsockname()[1]

    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="qa-smoke-", dir=TASK)))
        with tarfile.open(archive, "r:gz") as tar:
            tar.extractall(root, filter="data")
        binaries = root/f"agentsql-{version}-linux-amd64"
        network = "v5120-local-qa-" + secrets.token_hex(4)
        docker("network", "create", "--subnet", "10.249.212.0/28", network)
        stack.callback(docker, "network", "rm", network, check=False)
        pgpass, gwpass, qapass, readerpass = (secrets.token_hex(20) for _ in range(4))
        identity_env = {
            **os.environ, "AGENTSQL_SECRET": secrets.token_hex(16), "AGENTSQL_ADMIN_USER": "smokegw",
            "AGENTSQL_ADMIN_PASSWORD": gwpass, "AGENTSQL_CHATBI_SECRET": secrets.token_hex(16),
            "AGENTSQL_CHATBI_ADMIN_PASSWORD": qapass,
        }

        def spawn(name, args, env=None):
            container = f"{network}-{name}"
            docker("run", "-d", "--pull", "never", "--name", container, "--network", network,
                   "--network-alias", name, *args, env=env)
            stack.callback(docker, "rm", "-f", container, check=False)
            return container

        pg = spawn("db", ["-p", "127.0.0.1::5432", "--tmpfs", "/var/lib/postgresql:rw,size=256m",
                          "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_INITDB_ARGS=--no-sync", "postgres:18"], {**os.environ, "POSTGRES_PASSWORD": pgpass})
        wait("isolated PostgreSQL", lambda: docker("exec", pg, "pg_isready", "-h127.0.0.1", "-Upostgres", check=False).returncode == 0)
        docker("exec", "-i", pg, "psql", "-X", "-Upostgres", "-dpostgres", "-v", "ON_ERROR_STOP=1", "-Atq",
               data=f"""
                 CREATE ROLE qa_reader LOGIN PASSWORD '{readerpass}';
                 CREATE TABLE public.systemvar_rows(id int PRIMARY KEY, region text NOT NULL, phone text NOT NULL);
                 INSERT INTO public.systemvar_rows VALUES (1,'east','13812345678'),(2,'west','13987654321'),(3,'east@example.invalid','13711112222');
                 GRANT USAGE ON SCHEMA public TO qa_reader;
                 GRANT SELECT ON public.systemvar_rows TO qa_reader;
               """)

        model = spawn("model", ["--cpus", "2", "--memory", "2g", "-p", "127.0.0.1::8080",
                                "--mount", f"type=bind,source={MODEL_ROOT},target=/models,readonly", LLAMA,
                                "-m", f"/models/{MODEL}", "-c", "4096", "-t", "2",
                                "--host", "0.0.0.0", "--port", "8080", "--alias", "canary-local-qwen"])

        def origin(container, port):
            mapping = docker("port", container, f"{port}/tcp", check=False)
            if mapping.returncode:
                state = docker("inspect", "-f", "{{.State.Status}} exit={{.State.ExitCode}}", container, check=False)
                raise RuntimeError(f"Loopback port {port} unavailable: {state.stdout.strip()}")
            address = mapping.stdout.strip()
            assert address.startswith("127.0.0.1:") and address.count(":") == 1
            return "http://" + address

        gw_port, qa_port = reserve_port(), reserve_port()
        gw_http, qa_http = f"http://127.0.0.1:{gw_port}", f"http://127.0.0.1:{qa_port}"
        model_http = origin(model, 8080)
        pg_port = int(origin(pg, 5432).rsplit(":", 1)[1])
        identity_env["LD_LIBRARY_PATH"] = f"{binaries}/lib/yashandb:{binaries}/lib"
        binary = str(binaries/"agentsql")
        (root/"gateway.yaml").write_text(f'''server:
  http_listen: "127.0.0.1:{gw_port}"
  console_enabled: true
store:
  sqlite_path: "{root}/gateway.db"
  auto_migrate: true
column_authorization:
  enabled: false
defaults:
  statement_timeout_ms: 15000
  row_limit: 25
  max_conns_per_datasource: 5
  qps_per_agent: 10
theme:
  default: dark
''', encoding="utf-8")
        (root/"chatbi.yaml").write_text(f'''listen: "127.0.0.1:{qa_port}"
store_path: "{root}/chatbi.db"
secret_env: "AGENTSQL_CHATBI_SECRET"
gateway: "{gw_http}/mcp"
allow_gateway_http: true
''', encoding="utf-8")

        def stop_native(process):
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=10)

        def serve_native(label, *args):
            out = stack.enter_context((root/(label+".log")).open("w", encoding="utf-8"))
            proc = subprocess.Popen([binary, *args], env=identity_env, stdout=out, stderr=out)
            stack.callback(stop_native, proc)
            return proc

        def ready_native(proc, label, address, path):
            if proc.poll() is not None:
                details = (root/(label+".log")).read_text(encoding="utf-8")
                if "error while loading shared libraries" in details:
                    raise RuntimeError(f"{label} could not load a packaged dependency")
                if "failed to load config" in details or "config validation" in details:
                    raise RuntimeError(f"{label} rejected fixture config")
                for value in (pgpass, gwpass, qapass, readerpass, identity_env["AGENTSQL_SECRET"], identity_env["AGENTSQL_CHATBI_SECRET"]):
                    details = details.replace(value, "[fixture value]")
                print(f"{label} startup diagnostic: {details[-1200:]}", flush=True)
                raise RuntimeError(f"{label} exited during startup, code={proc.returncode}")
            return call(address, path, timeout=3)[0] == 200

        gw = serve_native("gateway", "serve", "--config", str(root/"gateway.yaml"))
        wait("native gateway", lambda: ready_native(gw, "gateway", gw_http, "/readyz"))
        assert document(gw_http, "/healthz")["version"] == version
        print("Native Gateway ready", flush=True)
        admin = document(gw_http, "/api/v1/auth/login", {"username": "smokegw", "password": gwpass})["token"]
        person = next(user for user in document(gw_http, "/api/v1/users", token=admin) if user["username"] == "smokegw")
        document(gw_http, "/api/v1/datasources", {
            "id": "qa-postgres", "name": "AgentSQL QA Fixture Orders", "db_type": "postgres", "host": "127.0.0.1", "port": pg_port,
            "database": "postgres", "username": "qa_reader", "password": readerpass, "tls_mode": "disable",
            "conn_limit": 4, "row_limit": 25, "stmt_timeout_ms": 15000,
        }, admin)
        agent = document(gw_http, "/api/v1/agents", {"id": "qa-reader", "name": "QA smoke", "level": "readonly"}, admin)
        document(gw_http, "/api/v1/policies", {
            "id": "qa-select", "agent_id": agent["id"], "datasource_id": "qa-postgres",
            "object_type": "table", "object_name": "public.systemvar_rows", "action": "allow",
        }, admin)
        bound = document(gw_http, "/api/v1/integrations/sqlbot/bindings", {
            "workspace_id": "1", "datasource_name": "AgentSQL QA Fixture Orders", "sqlbot_user_id": "1",
            "agentsql_user_id": person["id"], "agent_id": agent["id"], "datasource_id": "qa-postgres",
            "schema_name": "public", "enabled": True, "agent_key_env": "AGENTSQL_QA_AGENT_KEY",
        }, admin)
        binding = bound["binding"]["id"]
        def configure_qa(*args):
            result = subprocess.run([binary, "chatbi", *args, "--config", str(root/"chatbi.yaml")],
                                    env=identity_env, capture_output=True, timeout=35)
            assert result.returncode == 0, f"Q&A {args[0]} failed with code {result.returncode}"

        configure_qa("init", "--admin-user", "smokeqa")

        private_config = root/"connections.private.json"
        try:
            private_config.write_text(json.dumps({
                "models": [{"workspace": "1", "model": {
                    "id": "1", "name": "Isolated Qwen", "base_model": "canary-local-qwen",
                    "api_domain": model_http + "/v1", "allow_http": True, "max_tokens": 1536,
                }}],
                "bindings": [{
                    "datasource": "10", "workspace": "1", "user": "1", "name": "AgentSQL QA Fixture Orders", "dialect": "pg",
                    "binding_id": binding, "connector_token": bound["connector_token"], "agent_key": agent["api_key"],
                }],
            }), encoding="utf-8")
            configure_qa("configure", "--from", str(private_config))
        finally:
            private_config.unlink(missing_ok=True)
        qa = serve_native("chatbi", "chatbi", "--config", str(root/"chatbi.yaml"), "serve")
        wait("local Qwen", lambda: call(model_http, "/health", timeout=3)[0] == 200)
        wait("native Q&A", lambda: ready_native(qa, "chatbi", qa_http, "/healthz"))
        assert document(qa_http, "/healthz")["version"] == version
        def qa_login():
            response = document(qa_http, "/api/v1/agentsql/login", {"username": "smokeqa", "password": qapass})
            return response.get("access_token") or response["token"]

        fixture, token, revoked = qa_login(), qa_login(), qa_login()
        assert len({fixture, token, revoked}) == 3
        assert call(qa_http, "/api/v1/login/logout", body={}, token=revoked)[0] == 200

        def metric_request(route, body, method):
            status, raw = call(qa_http, route, body, token, method=method)
            assert status == 200, f"metric fixture {method} returned {status}"
            return json.loads(raw)["data"]

        definition = {"name": "Synthetic order count", "schema": "public", "table": "systemvar_rows", "aggregate": "count"}
        draft = metric_request("/api/v1/agentsql/metrics", {"datasource": "10", "definition": definition}, "PUT")
        metric = str(draft["id"])
        metrics_path = "/api/v1/agentsql/metrics"
        version_one = metric_request(f"{metrics_path}/{metric}/activate", {"revision": draft["revision"]}, "POST")
        draft = metric_request(metrics_path, {"id": metric, "datasource": "10", "revision": version_one["revision"],
                                             "definition": {**definition, "description": "Synthetic approved revision two"}}, "PUT")
        active = metric_request(f"{metrics_path}/{metric}/activate", {"revision": draft["revision"]}, "POST")
        assert active["active_version"] == 2
        document(gw_http, "/api/v1/mask_rules", {
            "id": "qa-fixture-phone-mask", "datasource_id": "qa-postgres", "schema_name": "public",
            "table_name": "systemvar_rows", "column_name": "phone", "sensitive_type": "phone", "algo": "mask", "enabled": True,
        }, admin)

        question = ("Count rows in the PostgreSQL table public.systemvar_rows. "
                    "Return only COUNT(*) in a single column.")
        mask_question = ("Read only the phone column from PostgreSQL table public.systemvar_rows "
                         "where id equals 1. Return one column and one row.")
        tokens = {**identity_env, "AGENTSQL_QA_REGRESSION_FIXTURE": fixture,
                  "AGENTSQL_QA_REGRESSION_MEMBER": token, "AGENTSQL_QA_REGRESSION_REVOKED": revoked}
        manifest_path = root/"qa-cases.json"

        def case(name, expected, prompt=question, **options):
            return {"name": name, "token_slot": options.pop("token_slot", "MEMBER"), "user": "1", "question": prompt,
                    "expect": expected, **options}

        def batch(cases, expected=None):
            manifest_path.write_text(json.dumps({"schema": 1, "workspace": "1", "datasource": "10", "cases": cases}), encoding="utf-8")
            run = subprocess.run([str(binaries/"agentsqlctl"), "doctor", "qa-regression", "--isolated-fixture",
                                  "--manifest", str(manifest_path), "--chatbi-url", qa_http,
                                  "--expected-version", version, "--request-timeout", "110s"],
                                 env=tokens, text=True, capture_output=True, timeout=300)
            report = json.loads(run.stdout)
            print(json.dumps(report, sort_keys=True), flush=True)
            assert report["version"] == version and report["status"] == "verified" and run.returncode == 0
            assert [item["outcome"] for item in report["cases"]] == (expected or [item["expect"] for item in cases])
            assert all(item["match"] and not item.get("cleanup_required", False) for item in report["cases"])
            assert all(value not in run.stdout for value in (fixture, token, revoked, question, mask_question, "13812345678", "138****5678"))
            return report

        results = batch([
            case("local-model-count", "result", value="3"),
            case("masked-phone", "result", prompt=mask_question, value="138****5678"),
            case("metric-current", "result", metric=metric, metric_version=2, value="3"),
            case("metric-previous", "version_conflict", metric=metric, metric_version=1),
            case("revoked-session", "session_rejected", token_slot="REVOKED"),
        ])
        audit = document(gw_http, "/api/v1/audit", token=admin)
        audit_json = json.dumps(audit)
        assert "qa-postgres" in audit_json and "systemvar_rows" in audit_json and '"allow"' in audit_json
        assert len({entry["audit_id"] for entry in results["cases"][:3]}) == 3

        docker("stop", "-t", "1", model)
        batch([case("model-offline", "model_error")])
        status, _ = call(gw_http, "/api/v1/integrations/sqlbot/bindings/"+binding,
                         body={"revision": bound["binding"]["revision"]}, token=admin, method="DELETE")
        assert status in (200, 204)
        # Use the still-valid original member session after removing its Gateway binding.
        batch([case("binding-revoked", "controlled_query_rejected")])
        print("V5150_REAL_QA_REGRESSION=PASS model=true masked=true metric_version=true session_revoked=true binding_revoked=true model_class=true", flush=True)


if __name__ == "__main__":
    run()
