"""Exercise the same PostgreSQL query budget from two isolated gateway processes."""

from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, closing
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import tempfile
import time
from urllib import error, request

OPENER = request.build_opener(request.ProxyHandler({}))
POSTGRES = "postgres:18"
SQL = "SELECT id FROM public.orders ORDER BY id LIMIT 1"


def docker(*args, stdin=None, env=None, check=True):
    return subprocess.run(
        ["docker", *args], input=stdin, capture_output=True, text=True, timeout=100,
        check=check, env=env,
    )


def wait(label, predicate, timeout=45):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        try:
            if predicate():
                return
        except OSError:
            pass
        time.sleep(0.2)
    raise AssertionError(f"{label} did not become ready")


def call(base, route, body=None, headers=None):
    data = None if body is None else json.dumps(body).encode("utf-8")
    req = request.Request(base + route, data=data, headers={
        "Content-Type": "application/json", **(headers or {}),
    })
    try:
        with OPENER.open(req, timeout=40) as response:
            return response.status, response.headers, response.read().decode()
    except error.HTTPError as exc:
        return exc.code, exc.headers, exc.read().decode()


def document(base, route, body=None, token=None):
    headers = {"Authorization": "Bearer " + token} if token else {}
    status, _, raw = call(base, route, body, headers)
    assert status in (200, 201), f"{route} returned HTTP {status}"
    response = json.loads(raw)
    return response.get("data", response)


def require_allowed(response, value):
    data = response.get("data") or {}
    actual = data.get("result") or {}
    shape = {key: response.get(key) for key in ("decision", "error_code", "error_stage", "rpc_error")}
    assert response.get("decision") == "allow" and data.get("audit_id", 0) > 0, shape
    assert actual.get("Rows") == [[str(value)]], "Unexpected synthetic result"


class MCP:
    def __init__(self, base, key):
        self.base = base
        self.headers = {
            "Accept": "application/json, text/event-stream",
            "Authorization": "Bearer " + key,
            "MCP-Protocol-Version": "2025-06-18",
        }
        self.rpc("initialize", {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "shared-budget-fixture", "version": "1"},
        })
        self.rpc("notifications/initialized", {}, notification=True)

    def rpc(self, method, params, notification=False):
        payload = {"jsonrpc": "2.0", "method": method, "params": params}
        if not notification:
            payload["id"] = 1
        status, headers, text = call(self.base, "/mcp", payload, self.headers)
        if headers.get("Mcp-Session-Id"):
            self.headers["Mcp-Session-Id"] = headers["Mcp-Session-Id"]
        assert status in (200, 202), f"MCP {method} returned HTTP {status}"
        if notification:
            return {}
        if text.lstrip().startswith("{"):
            return json.loads(text)
        return next(json.loads(line[6:]) for line in text.splitlines() if line.startswith("data: "))

    def query(self, sql=SQL, datasource="fixture"):
        response = self.rpc("tools/call", {
            "name": "query", "arguments": {"datasource_id": datasource, "sql": sql},
        })
        if "error" in response:
            return {"rpc_error": response["error"]["code"]}
        result = response.get("result", {})
        if result.get("structuredContent"):
            return result["structuredContent"]
        for block in result.get("content", []):
            if "text" in block:
                try:
                    return json.loads(block["text"])
                except ValueError:
                    break
        raise AssertionError("The query did not return a controlled JSON result")


def reserve_port():
    with closing(socket.socket()) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def stop_process(proc):
    if proc.poll() is not None:
        return
    proc.terminate()
    try:
        proc.wait(timeout=8)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait(timeout=8)


def fixture_database(stack, name, password, *, survive_restart=False):
    env = {**os.environ, "POSTGRES_PASSWORD": password}
    host_port = reserve_port()
    storage = ["--tmpfs", "/var/lib/postgresql:rw,size=256m"]
    if survive_restart:
        volume = name + "-data"
        docker("volume", "create", volume)
        stack.callback(docker, "volume", "rm", volume, check=False)
        storage = ["--mount", f"type=volume,src={volume},dst=/var/lib/postgresql"]
    docker("run", "-d", "--name", name, "-p", f"127.0.0.1:{host_port}:5432",
           *storage, "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_INITDB_ARGS=--no-sync", POSTGRES, env=env)
    stack.callback(docker, "rm", "-f", name, check=False)
    try:
        wait(name, lambda: docker("exec", name, "pg_isready", "-h127.0.0.1",
                                 "-Upostgres", check=False).returncode == 0, timeout=150)
    except AssertionError:
        detail = docker("logs", "--tail", "20", name, check=False)
        print((detail.stdout+detail.stderr).replace(password, "[fixture secret]"), flush=True)
        raise
    assert docker("port", name, "5432/tcp").stdout.strip() == f"127.0.0.1:{host_port}"
    return host_port


def sql_admin(container, sql):
    return docker("exec", "-i", container, "psql", "-X", "-Upostgres", "-dpostgres",
                  "-Atq", "-v", "ON_ERROR_STOP=1", stdin=sql).stdout.strip()


def wait_ready(base, process=None, budget="postgres_shared"):
    last_probe = {}

    def ready():
        if process is not None and process.poll() is not None:
            raise AssertionError(f"Gateway exited before readiness: {process.returncode}")
        status, _, body = call(base, "/readyz")
        state = json.loads(body)
        last_probe.update(http=status, budget=state.get("gateway_query_budget"), b2=state.get("b2", {}).get("state"))
        return status == 200 and last_probe["budget"] == budget

    try:
        wait("shared-budget HTTP readiness", ready, timeout=240)
    except AssertionError as exc:
        raise AssertionError(f"{exc}. Last probe: {last_probe}") from exc



def run():
    from datetime import datetime, timedelta, timezone
    from hashlib import file_digest
    import queue
    from threading import Thread

    package = Path(os.environ["AGENTSQL_NATIVE_ARCHIVE"])
    with package.open("rb") as stream:
        checksum = file_digest(stream, "sha256").hexdigest()
    path = Path(os.environ["AGENTSQL_GATEWAY_BINARY"])
    ctl = Path(os.environ["AGENTSQL_DOCTOR_BIN"])
    prefix = "v513-" + secrets.token_hex(5)
    metadata, data = prefix+"-meta", prefix+"-data"
    passwords = [secrets.token_hex(20) for _ in range(5)]
    adminpass, reviewerpass, metapass, datapass, readerpass = passwords
    secret = secrets.token_hex(16)
    sql = "SELECT marker FROM public.agentsql_revocation_probe WHERE id = 1"
    with ExitStack() as stack:
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="agentsql-revocation-", dir=os.environ["RUNNER_TEMP"])))
        metaport = fixture_database(stack, metadata, metapass)
        dataport = fixture_database(stack, data, datapass)
        sql_admin(data, f"""
            CREATE ROLE revocation_reader LOGIN PASSWORD '{readerpass}';
            CREATE TABLE public.agentsql_revocation_probe(id int PRIMARY KEY, marker text NOT NULL);
            INSERT INTO public.agentsql_revocation_probe VALUES (1, 'agentsql-revocation-canary');
            GRANT SELECT ON public.agentsql_revocation_probe TO revocation_reader;
        """)
        env = {**os.environ, "AGENTSQL_SECRET": secret, "AGENTSQL_ADMIN_USER": "revocation-admin",
               "AGENTSQL_ADMIN_PASSWORD": adminpass,
               "AGENTSQL_STORE_METADATA_DSN": f"postgres://postgres:{metapass}@127.0.0.1:{metaport}/postgres?sslmode=disable"}

        def start_node(index):
            port = reserve_port()
            config = directory / f"node-{index}.yaml"
            config.write_text(f'''server:
  http_listen: "127.0.0.1:{port}"
  console_enabled: true
store:
  metadata:
    driver: postgres
  auto_migrate: true
  shared_query_budget: true
mcp:
  http:
    stateful: true
column_authorization:
  enabled: false
defaults:
  statement_timeout_ms: 15000
  row_limit: 25
  max_conns_per_datasource: 5
  qps_per_agent: 30
theme:
  default: dark
''', encoding="utf-8")
            with (directory / f"node-{index}.log").open("wb") as log:
                proc = subprocess.Popen([path, "serve", "--config", config], env=env, stdout=log, stderr=subprocess.STDOUT)
            stack.callback(stop_process, proc)
            base = f"http://127.0.0.1:{port}"
            wait_ready(base, proc)
            assert document(base, "/healthz")["version"] == "v5.13.0"
            return base

        one, two = start_node(1), start_node(2)

        def api(base, method, route, token, body=None):
            headers = {"Content-Type": "application/json", "Authorization": "Bearer " + token}
            req = request.Request(base+route, headers=headers, method=method,
                                  data=None if body is None else json.dumps(body).encode())
            try:
                with OPENER.open(req, timeout=35) as response:
                    return json.loads(response.read())["data"]
            except error.HTTPError as exc:
                raise AssertionError(f"fixture API {method} {route.split('?')[0]} HTTP {exc.code}") from None

        admin = document(one, "/api/v1/auth/login", {"username": "revocation-admin", "password": adminpass})["token"]
        workspace = document(one, "/api/v1/auth/me", token=admin)["tenant_id"]
        document(one, "/api/v1/users", {
            "username": "grant-reviewer", "display_name": "Fixture reviewer", "password": reviewerpass,
            "role_ids": ["role_default_operator"],
        }, admin)
        reviewer = document(two, "/api/v1/auth/login", {"username": "grant-reviewer", "password": reviewerpass})["token"]
        document(one, "/api/v1/datasources", {
            "id": "probe-pg", "name": "Isolated revocation rows", "db_type": "postgres", "host": "127.0.0.1", "port": dataport,
            "database": "postgres", "username": "revocation_reader", "password": readerpass, "tls_mode": "disable",
            "row_limit": 10, "conn_limit": 4, "stmt_timeout_ms": 15000,
        }, admin)
        agent = document(one, "/api/v1/agents", {"id": "probe-agent", "name": "Revocation fixture", "level": "readonly"}, admin)
        document(one, "/api/v1/policies", {"id": "probe-select", "agent_id": "probe-agent", "datasource_id": "probe-pg",
                 "object_type": "table", "object_name": "public.agentsql_revocation_probe", "action": "allow"}, admin)
        pending = document(one, "/api/v1/task-read-grant-requests", {
            "agent_id": "probe-agent", "datasource_id": "probe-pg", "sql": sql, "max_uses": 5,
            "expires_at": (datetime.now(timezone.utc) + timedelta(minutes=20)).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "idempotency_key": secrets.token_hex(12),
        }, admin)
        issuance = "/api/v1/task-read-grant-requests/" + pending["id"]
        api(two, "POST", issuance+"/approve", reviewer)
        grant = api(one, "POST", issuance+"/issue", admin)

        cli_env = {**os.environ, "AGENTSQL_REVOCATION_AGENT_KEY": agent["api_key"],
                   "AGENTSQL_REVOCATION_TASK_KEY": grant["api_key"], "AGENTSQL_REVOCATION_AUDIT_TOKEN": admin}
        arguments = [ctl, "doctor", "revocation", "--isolated-fixture", "--gateway-url", one,
                     "--gateway-url", two, "--expected-version", "v5.13.0", "--workspace", workspace,
                     "--agent", "probe-agent", "--datasource", "probe-pg", "--grant", grant["id"]]

        def query_audits():
            return set(row["id"] for row in document(one, "/api/v1/audit?agent_id=probe-agent&datasource_id=probe-pg&mcp_tool=query&page_size=100", token=admin)["list"])

        proc = subprocess.Popen(arguments, env=cli_env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        stack.callback(stop_process, proc)
        prompts = queue.Queue()
        Thread(target=lambda: [prompts.put(line) for line in proc.stderr], daemon=True).start()

        def expect_prompt(expected):
            try:
                line = prompts.get(timeout=50)
            except queue.Empty:
                report = proc.stdout.read() if proc.poll() is not None else ""
                raise AssertionError(f"CLI did not issue {expected}; report={report}") from None
            if not line.startswith(expected):
                report = proc.stdout.read() if proc.poll() is not None else ""
                raise AssertionError(f"Unexpected CLI stage; expected {expected}; report={report}")

        def confirm(phase):
            proc.stdin.write(phase+"\n")
            proc.stdin.flush()

        expect_prompt("Baseline verified.")
        before = query_audits()
        assert len(before) == 4, "Both nodes must persist a separate Agent and task audit"
        api(one, "PUT", "/api/v1/agents/probe-agent", admin, {"status": "disabled"})
        api(two, "POST", "/api/v1/task-read-grants/"+grant["id"]+"/revoke", admin)
        confirm("revoked")
        expect_prompt("Old sessions denied.")
        assert query_audits() == before, "Authentication rejection must not execute another query"
        api(two, "PUT", "/api/v1/agents/probe-agent", admin, {"status": "active"})
        confirm("restored")
        assert proc.wait(timeout=45) == 0, proc.stdout.read()
        output = proc.stdout.read()
        result = json.loads(output)
        assert result["status"] == "verified" and len(result["nodes"]) == 2
        assert result["revocation_audit_id"] > 0
        for node in result["nodes"]:
            assert node["agent_before_audit_id"] in before and node["grant_before_audit_id"] in before
            assert node["old_agent_session_denied"] and node["old_grant_session_denied"] and node["old_grant_still_denied"]
        assert query_audits() - before == {node["agent_restored_audit_id"] for node in result["nodes"]}
        for sensitive in (agent["api_key"], grant["api_key"], admin, one, two, sql, "agentsql-revocation-canary", *passwords):
            assert sensitive not in output, "The report disclosed a fixture value"
        print(output.strip(), flush=True)
        print(f"PACKAGED_NATIVE_SHA256={checksum}", flush=True)
        print("V5130_REAL_POSTGRES_DUAL_GATEWAY_REVOCATION=PASS old_sessions=true audit=true restored=true", flush=True)


if __name__ == "__main__":
    run()
