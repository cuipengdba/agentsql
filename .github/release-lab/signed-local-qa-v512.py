"""Isolated smoke test of the signed native Q&A binary and a cached local model."""

from contextlib import ExitStack, closing
from hashlib import file_digest
from pathlib import Path
import json
import os
import runpy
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
        headers["X-SQLBOT-TOKEN" if route.startswith(("/api/v1/chat/", "/api/v1/agentsql/")) else "Authorization"] = "Bearer " + token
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
    version = "v7.20.10"
    source = "5b63f1c753d6263316f8af8cee1f3db2ef7eaaf6"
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
        network = "v72010-local-qa-" + secrets.token_hex(4)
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
                 CREATE TABLE public.systemvar_rows(id int PRIMARY KEY, region text NOT NULL);
                 INSERT INTO public.systemvar_rows VALUES (1,'east'),(2,'west'),(3,'east@example.invalid');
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

        docker("exec", "-i", pg, "psql", "-X", "-Upostgres", "-dpostgres", "-v", "ON_ERROR_STOP=1", "-Atq",
               data="""CREATE TABLE public.agentsql_revocation_probe(id int PRIMARY KEY, marker text NOT NULL);
                       INSERT INTO public.agentsql_revocation_probe VALUES (1,'agentsql-revocation-canary');
                       GRANT SELECT ON public.agentsql_revocation_probe TO qa_reader;""")
        delivery_agent = document(gw_http, "/api/v1/agents", {
            "id": "delivery-reader", "name": "Isolated delivery fixture", "level": "readonly",
        }, admin)
        document(gw_http, "/api/v1/policies", {
            "id": "delivery-select", "agent_id": delivery_agent["id"], "datasource_id": "qa-postgres",
            "object_type": "table", "object_name": "public.agentsql_revocation_probe", "action": "allow",
        }, admin)
        manifest = root/"delivery-manifest.json"
        gateway_flags = ["--gateway-url", gw_http, "--gateway-datasource", "qa-postgres"]
        chat_flags = ["--chatbi-url", qa_http, "--qa-manifest", str(manifest)]
        qa_env = {}

        def verify_delivery(mode, fixture_flags, expected=version, blocked=False, blocked_stage=None):
            env = {**identity_env, **qa_env}
            if mode in ("gateway", "combined"):
                env["AGENTSQL_DELIVERY_AGENT_KEY"] = delivery_agent["api_key"]
            result = subprocess.run([str(binaries/"agentsqlctl"), "doctor", "delivery", "--isolated-fixture",
                                     "--mode", mode, "--expected-version", expected, "--request-timeout", "110s",
                                     *fixture_flags], env=env, capture_output=True, text=True, timeout=280)
            report = json.loads(result.stdout)
            assert report["version"] == expected and report["mode"] == mode, report
            if blocked or blocked_stage:
                assert result.returncode != 0 and report["status"] == "blocked", report
                assert report["stage"] == (blocked_stage or "gateway_health") and not report.get("gateway_audit_id"), report
            else:
                assert result.returncode == 0 and report["status"] == "verified" and report["stage"] == "complete", report
                if mode in ("gateway", "combined"):
                    assert report["gateway_audit_id"] > 0, report
                if mode in ("chatbi", "combined"):
                    cases = report["qa"]["cases"]
                    assert len(cases) == 1 and cases[0]["outcome"] == "result" and cases[0]["audit_id"] > 0, report
                    assert cases[0]["match"] and not cases[0].get("cleanup_required"), report
            assert delivery_agent["api_key"] not in result.stdout
            assert all(token not in result.stdout for token in qa_env.values())
            print(json.dumps(report, sort_keys=True), flush=True)
            return report

        gateway_only = verify_delivery("gateway", gateway_flags)
        verify_delivery("gateway", gateway_flags, expected="v6.1.0", blocked=True)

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
        login = document(qa_http, "/api/v1/agentsql/login", {"username": "smokeqa", "password": qapass})
        token = login.get("access_token") or login["token"]
        qa_env["AGENTSQL_QA_REGRESSION_MEMBER"] = token
        fixture_login = document(qa_http, "/api/v1/agentsql/login", {"username": "smokeqa", "password": qapass})
        qa_env["AGENTSQL_QA_REGRESSION_FIXTURE"] = fixture_login.get("access_token") or fixture_login["token"]
        assert qa_env["AGENTSQL_QA_REGRESSION_FIXTURE"] != token
        question = "Count rows in the PostgreSQL table public.systemvar_rows. Return only COUNT(*) in a single column."
        manifest.write_text(json.dumps({"schema":1,"workspace":"1","datasource":"10","cases":[{
            "name":"delivery-controlled-count","user":"1","token_slot":"MEMBER","question":question,
            "expect":"result","value":"3",
        }]}), encoding="utf-8")
        qa_only = verify_delivery("chatbi", chat_flags)
        combined = verify_delivery("combined", gateway_flags+chat_flags)
        chat = document(qa_http, "/api/v1/chat/start",
                        {"datasource": "10", "question": "AgentSQL synthetic regression", "origin": 0}, token)
        answer = document(qa_http, "/api/v1/agentsql/chat/ask",
                          {"chat_id": chat["id"], "question": question}, token)
        assert answer["finish"] and answer["data"]["audit_id"] > 0
        rows = answer["data"]["data"]
        assert len(rows) == 1 and [str(value) for value in rows[0].values()] == ["3"]
        record_id = answer["id"]
        history_path = f"/api/v1/chat/record/{record_id}/data"
        export_path = f"/api/v1/agentsql/record/{record_id}/export.csv"
        assert document(qa_http, history_path, token=token)["audit_id"] > 0
        assert call(qa_http, export_path, token=token)[0] == 200

        endpoint = "/api/v1/agents/delivery-reader/effective-access"
        sql = "SELECT marker FROM public.agentsql_revocation_probe WHERE id=1"
        payload = {"datasource_id": "qa-postgres", "sql": sql, "proposed_ceiling": "disabled"}
        sampled = document(gw_http, endpoint, payload, admin)
        assert sampled["current"]["sql_state"] == "table_candidate"
        assert sampled["current"]["sql_objects"][0]["allow_policy_ids"] == ["delivery-select"]
        assert sampled["proposed"]["key_state"] == "workspace_paused"
        assert sampled["proposed"]["sql_state"] == "identity_blocked"
        verify_delivery("gateway", gateway_flags)

        denied = document(gw_http, endpoint, {
            "datasource_id": "qa-postgres", "sql": "SELECT id FROM public.systemvar_rows",
        }, admin)
        assert denied["current"]["sql_state"] == "table_blocked"
        mcp = runpy.run_path("reviewed-source/scripts/test-gateway-query-budget-postgres.py")["MCP"]
        client = mcp(gw_http, delivery_agent["api_key"])
        hidden = client.query("SELECT id FROM public.systemvar_rows", "qa-postgres")
        assert hidden.get("decision") == "deny", "Gateway must match the inventory table denial"
        assert not (hidden.get("data") or {}).get("result")

        document(gw_http, "/api/v1/mask_rules", {
            "id": "delivery-mask-marker", "datasource_id": "qa-postgres",
            "schema_name": "public", "table_name": "agentsql_revocation_probe",
            "column_name": "marker", "sensitive_type": "generic", "algo": "block",
        }, admin)
        sampled = document(gw_http, endpoint, payload, admin)
        assert any(rule["id"] == "delivery-mask-marker" and rule["method"] == "block" for rule in sampled["mask_rules"])
        masked = client.query(sql, "qa-postgres")
        assert masked.get("decision") == "allow", "Approved query must return a masked result"
        data = masked.get("data") or {}
        assert data["audit_id"] > 0 and data["result"]["Rows"]
        assert "agentsql-revocation-canary" not in json.dumps(data["result"])

        ceiling = document(gw_http, "/api/v1/agent-access", token=admin)
        status, _ = call(gw_http, "/api/v1/agent-access", {"mode": "disabled", "revision": ceiling["revision"]},
                         admin, method="PUT")
        assert status == 200, f"Ceiling update returned HTTP {status}"
        sampled = document(gw_http, endpoint, payload, admin)
        assert sampled["current"]["key_state"] == "workspace_paused"
        assert sampled["current"]["sql_state"] == "identity_blocked"
        verify_delivery("gateway", gateway_flags, blocked_stage="gateway_query")
        history_status, history_body = call(qa_http, history_path, token=token)
        export_status, _ = call(qa_http, export_path, token=token)
        assert history_status in (401, 403, 404, 502, 503) or (
            history_status == 200 and json.loads(history_body).get("data") is None
        ), f"Unexpected access to revoked history: HTTP {history_status}"
        assert export_status in (401, 403, 404, 502, 503), f"Unexpected access to revoked export: HTTP {export_status}"
        print("V72010_EFFECTIVE_ACCESS=PASS table_allow=true table_deny=true mask=true ceiling_preview=true"
              f" ceiling_applied=true history_http={history_status} export_http={export_status}", flush=True)

        audit_ids = {
            gateway_only["gateway_audit_id"], qa_only["qa"]["cases"][0]["audit_id"],
            combined["gateway_audit_id"], combined["qa"]["cases"][0]["audit_id"],
        }
        assert len(audit_ids) == 4
        audit = document(gw_http, "/api/v1/audit", token=admin)
        assert "agentsql_revocation_probe" in json.dumps(audit) and "systemvar_rows" in json.dumps(audit)
        print("V72010_REAL_DELIVERY=PASS gateway=true chatbi=true combined=true stale_version_blocked=true", flush=True)


if __name__ == "__main__":
    run()
