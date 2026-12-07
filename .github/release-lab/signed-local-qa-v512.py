"""Isolated smoke test of the signed native Q&A binary and a cached local model."""

from contextlib import ExitStack
from hashlib import file_digest
from pathlib import Path
import json
import os
import secrets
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
        headers["Authorization"] = "Bearer " + token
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
    version = "v5.12.0"
    source = "1a7d28c510cccc9eeed9f20f1540e6f1ac9e4dbd"
    archive = Path(os.environ["AGENTSQL_QA_NATIVE_ARCHIVE"])
    assert digest(archive) == "505ab408dbc8a91a778025bbec47ffbe13724780d5ab94b0e3e2eace9e820522"
    assert digest(MODEL_ROOT/MODEL) == "9465e63a22add5354d9bb4b99e90117043c7124007664907259bd16d043bb031"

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
            **os.environ, "AGENTSQL_SECRET": secrets.token_hex(24), "AGENTSQL_ADMIN_USER": "smokegw",
            "AGENTSQL_ADMIN_PASSWORD": gwpass, "AGENTSQL_CHATBI_SECRET": secrets.token_hex(24),
            "AGENTSQL_CHATBI_ADMIN_PASSWORD": qapass,
        }

        def spawn(name, args, env=None):
            container = f"{network}-{name}"
            docker("run", "-d", "--pull", "never", "--name", container, "--network", network,
                   "--network-alias", name, *args, env=env)
            stack.callback(docker, "rm", "-f", container, check=False)
            return container

        pg = spawn("db", ["--tmpfs", "/var/lib/postgresql:rw,size=256m",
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

        gateway_yaml = """server:
  http_listen: "0.0.0.0:7780"
  console_enabled: true
store:
  sqlite_path: "/work/gateway.db"
  auto_migrate: true
column_authorization:
  enabled: false
defaults:
  statement_timeout_ms: 15000
  row_limit: 25
  max_conns_per_datasource: 5
  qps_per_agent: 10
"""
        (root/"gateway.yaml").write_text(gateway_yaml, encoding="utf-8")
        (root/"chatbi.yaml").write_text("""listen: "0.0.0.0:8000"
store_path: "/work/chatbi.db"
secret_env: "AGENTSQL_CHATBI_SECRET"
gateway: "http://gw:7780/mcp"
allow_gateway_http: true
""", encoding="utf-8")
        mounts = ["--mount", f"type=bind,source={root},target=/work",
                  "--mount", f"type=bind,source={binaries},target=/package,readonly",
                  "-e", "LD_LIBRARY_PATH=/package/lib/yashandb:/package/lib"]
        gw = spawn("gw", [*mounts, "-p", "127.0.0.1::7780", "-e", "AGENTSQL_SECRET",
                          "-e", "AGENTSQL_ADMIN_USER", "-e", "AGENTSQL_ADMIN_PASSWORD",
                          IMAGE, "/package/agentsql", "serve", "--config", "/work/gateway.yaml"], identity_env)
        gw_http = origin(gw, 7780)
        wait("native gateway", lambda: call(gw_http, "/readyz", timeout=3)[0] == 200)
        assert document(gw_http, "/healthz")["version"] == version
        admin = document(gw_http, "/api/v1/auth/login", {"username": "smokegw", "password": gwpass})["token"]
        person = next(user for user in document(gw_http, "/api/v1/users", token=admin) if user["username"] == "smokegw")
        document(gw_http, "/api/v1/datasources", {
            "id": "qa-postgres", "name": "Isolated QA", "db_type": "postgres", "host": "db", "port": 5432,
            "database": "postgres", "username": "qa_reader", "password": readerpass, "tls_mode": "disable",
            "conn_limit": 4, "row_limit": 25, "stmt_timeout_ms": 15000,
        }, admin)
        agent = document(gw_http, "/api/v1/agents", {"id": "qa-reader", "name": "QA smoke", "level": "readonly"}, admin)
        document(gw_http, "/api/v1/policies", {
            "id": "qa-select", "agent_id": agent["id"], "datasource_id": "qa-postgres",
            "object_type": "table", "object_name": "public.systemvar_rows", "action": "allow",
        }, admin)
        bound = document(gw_http, "/api/v1/integrations/sqlbot/bindings", {
            "workspace_id": "1", "datasource_name": "Isolated QA", "sqlbot_user_id": "1",
            "agentsql_user_id": person["id"], "agent_id": agent["id"], "datasource_id": "qa-postgres",
            "schema_name": "public", "enabled": True, "agent_key_env": "AGENTSQL_QA_AGENT_KEY",
        }, admin)
        binding = bound["binding"]["id"]
        qa_env = ["-e", "AGENTSQL_CHATBI_SECRET", "-e", "AGENTSQL_CHATBI_ADMIN_PASSWORD"]
        docker("run", "--rm", "--pull", "never", "--network", network, *mounts, *qa_env, IMAGE,
               "/package/agentsql", "chatbi", "init", "--config", "/work/chatbi.yaml",
               "--admin-user", "smokeqa", env=identity_env)

        private_config = root/"connections.private.json"
        try:
            private_config.write_text(json.dumps({
                "models": [{"workspace": "1", "model": {
                    "id": "1", "name": "Isolated Qwen", "base_model": "canary-local-qwen",
                    "api_domain": "http://model:8080/v1", "allow_http": True, "max_tokens": 1536,
                }}],
                "bindings": [{
                    "datasource": "10", "workspace": "1", "user": "1", "name": "Isolated QA", "dialect": "pg",
                    "binding_id": binding, "connector_token": bound["connector_token"], "agent_key": agent["api_key"],
                }],
            }), encoding="utf-8")
            docker("run", "--rm", "--pull", "never", "--network", network, *mounts, *qa_env, IMAGE,
                   "/package/agentsql", "chatbi", "configure", "--config", "/work/chatbi.yaml",
                   "--from", "/work/connections.private.json", env=identity_env)
        finally:
            private_config.unlink(missing_ok=True)
        qa = spawn("qa", [*mounts, *qa_env, "-p", "127.0.0.1::8000", IMAGE,
                          "/package/agentsql", "chatbi", "--config", "/work/chatbi.yaml", "serve"], identity_env)
        qa_http = origin(qa, 8000)
        model_http = origin(model, 8080)
        wait("local Qwen", lambda: call(model_http, "/health", timeout=3)[0] == 200)
        wait("native Q&A", lambda: call(qa_http, "/healthz", timeout=3)[0] == 200)
        assert document(qa_http, "/healthz")["version"] == version
        login = document(qa_http, "/api/v1/agentsql/login", {"username": "smokeqa", "password": qapass})
        token = login.get("access_token") or login["token"]
        question = ("List region from public.systemvar_rows, at most 10 rows. "
                    "Use the schema-qualified name public.systemvar_rows in SQL.")
        chat = document(qa_http, "/api/v1/chat/start", {"datasource": "10", "question": question}, token)
        status, response = call(qa_http, "/api/v1/chat/question", {"chat_id": chat["id"], "question": question}, token, timeout=240)
        assert status == 200, f"Q&A ask status {status}"
        events = [json.loads(line[6:]) for line in response.splitlines() if line.startswith("data: ")]
        assert not any(event.get("type") == "error" for event in events), f"Q&A event types: {[event.get('type') for event in events]}"
        record, = (event["id"] for event in events if event.get("type") == "id")
        data = document(qa_http, f"/api/v1/chat/record/{record}/data", token=token)
        serialized = json.dumps(data)
        assert all(region in serialized for region in ('"east"', '"west"', '"east@example.invalid"')) and "region" in serialized
        audit = document(gw_http, "/api/v1/audit", token=admin)
        audit_serialized = json.dumps(audit)
        assert "qa-postgres" in audit_serialized and "systemvar_rows" in audit_serialized and '"allow"' in audit_serialized
        print("V5120_SIGNED_REAL_LOCAL_QWEN_POSTGRES=PASS rows=3 audited=true", flush=True)
        status, _ = call(gw_http, "/api/v1/integrations/sqlbot/bindings/"+binding, token=admin, method="DELETE")
        assert status in (200, 204)
        status, response = call(qa_http, f"/api/v1/chat/record/{record}/data", token=token)
        assert status in (401, 403, 404) and "east@example.invalid" not in response
        print("V5120_SIGNED_REAL_LOCAL_QWEN_REVOKED_HISTORY=PASS", flush=True)


if __name__ == "__main__":
    run()
