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
    candidate_binary = str(Path(os.environ["AGENTSQL_GATEWAY_BINARY"]).resolve(strict=True))
    old_binary = str(Path(os.environ["AGENTSQL_OLD_GATEWAY_BINARY"]).resolve(strict=True))
    expected_source = os.environ["AGENTSQL_GATEWAY_SOURCE"]
    secret = secrets.token_hex(16)
    passwords = [secrets.token_hex(20) for _ in range(4)]
    meta_password, data_password, reader_password, admin_password = passwords
    suffix = secrets.token_hex(5)
    metadata, data = "agentsql-budget-meta-" + suffix, "agentsql-budget-data-" + suffix
    independent_data = "agentsql-budget-independent-" + suffix

    with ExitStack() as stack:
        tmp_root = os.environ.get("RUNNER_TEMP") or os.environ["AGENTSQL_TEST_TMP"]
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="agentsql-budget-", dir=tmp_root)))
        metadata_port = fixture_database(stack, metadata, meta_password)
        data_port = fixture_database(stack, data, data_password)
        independent_port = fixture_database(stack, independent_data, data_password)
        for container, table, row in ((data, "orders", 17), (independent_data, "secondary", 29)):
            sql_admin(container, f"""
                CREATE ROLE budget_reader LOGIN PASSWORD '{reader_password}';
                CREATE TABLE public.{table}(id int PRIMARY KEY);
                INSERT INTO public.{table} VALUES ({row});
                GRANT USAGE ON SCHEMA public TO budget_reader;
                GRANT SELECT ON public.{table} TO budget_reader;
            """)
        env = {
            **os.environ, "AGENTSQL_SECRET": secret, "AGENTSQL_ADMIN_USER": "budget-admin",
            "AGENTSQL_ADMIN_PASSWORD": admin_password,
            "AGENTSQL_STORE_METADATA_DSN": f"postgres://postgres:{meta_password}@127.0.0.1:{metadata_port}/postgres?sslmode=disable",
        }

        def start_gateway(index, binary, version, port=None, shared=True):
            port = port or reserve_port()
            config = directory / f"gateway-{index}.yaml"
            config.write_text(f"""
server:
  http_listen: "127.0.0.1:{port}"
  console_enabled: true
store:
  metadata:
    driver: postgres
    max_open_conns: 16
  auto_migrate: true
  shared_query_budget: {str(shared).lower()}
column_authorization:
  enabled: false
mcp:
  http:
    stateful: true
defaults:
  statement_timeout_ms: 25000
  row_limit: 50
  max_conns_per_datasource: 16
  qps_per_agent: 20
theme:
  default: dark
""", encoding="utf-8")
            log = directory / f"gateway-{index}.log"
            with log.open("wb") as stream:
                proc = subprocess.Popen([binary, "serve", "--config", str(config)], env=env,
                                        stdout=stream, stderr=subprocess.STDOUT)
            stack.callback(stop_process, proc)
            base = f"http://127.0.0.1:{port}"
            try:
                wait_ready(base, proc, "postgres_shared" if shared else "local")
            except AssertionError:
                detail = "\n".join(log.read_text(encoding="utf-8", errors="replace").splitlines()[-7:])
                for fixture_secret in [*passwords, secret]:
                    detail = detail.replace(fixture_secret, "[fixture value]")
                print(f"GATEWAY_STARTUP_DIAGNOSTIC index={index}\n{detail[-1800:]}", flush=True)
                raise
            assert proc.poll() is None
            assert document(base, "/healthz")["version"] == version
            return base, proc

        first, _ = start_gateway(1, old_binary, "v5.11.0")
        token = document(first, "/api/v1/auth/login", {
            "username": "budget-admin", "password": admin_password,
        })["token"]
        for datasource_id, port in (("fixture", data_port), ("independent-fixture", independent_port)):
            document(first, "/api/v1/datasources", {
                "id": datasource_id, "name": datasource_id, "db_type": "postgres",
                "host": "127.0.0.1", "port": port, "database": "postgres", "username": "budget_reader",
                "password": reader_password, "conn_limit": 12, "row_limit": 50,
                "stmt_timeout_ms": 25000, "tls_mode": "disable",
            }, token)

        def add_agent(agent_id, datasource_id, table):
            agent = document(first, "/api/v1/agents", {
                "id": agent_id, "name": agent_id, "level": "readonly",
            }, token)
            document(first, "/api/v1/policies", {
                "id": agent_id + "-policy", "agent_id": agent["id"], "datasource_id": datasource_id,
                "object_type": "table", "object_name": "public." + table, "action": "allow",
            }, token)
            return agent["api_key"]

        key = add_agent("shared-budget", "fixture", "orders")
        separate = add_agent("independent-budget", "independent-fixture", "secondary")
        second_port = reserve_port()
        second, second_process = start_gateway(2, old_binary, "v5.11.0", second_port)
        assert first != second
        for address in (first, second):
            require_allowed(MCP(address, key).query(), 17)
        buckets = sql_admin(metadata, "SELECT count(*) FROM gateway_rate_buckets;")
        assert buckets == "1", f"Both gateways must reserve under one shared agent scope: {buckets}"
        print("TWO_EXACT_GATEWAY_PROCESSES_READY", flush=True)
        ctl = str(Path(os.environ["AGENTSQL_DOCTOR_BIN"]).resolve(strict=True))
        capture_env = {**env, "AGENTSQL_DOCTOR_SNAPSHOT_KEY": secrets.token_hex(32)}
        doctor = [ctl, "doctor", "--config", str(directory / "gateway-1.yaml"),
                  "--expected-version", "v5.11.0", "--require-shared-query-budget"]

        def capture(name, gateways, rc):
            path = directory / (name + ".json")
            args = doctor + ["--snapshot", str(path)]
            for gateway in gateways:
                args.extend(["--gateway-url", gateway])
            result = subprocess.run(args, env=capture_env, capture_output=True, check=False, text=True, timeout=40)
            assert result.returncode == rc, (name, result.returncode, result.stderr)
            raw = path.read_text(encoding="utf-8")
            for private in (first, second, *passwords, secret, str(directory), capture_env["AGENTSQL_DOCTOR_SNAPSHOT_KEY"]):
                assert private not in raw, "Snapshot retained a private fixture value"
            return path, json.loads(raw)

        def compare(left, right, rc, *allowed):
            args = [ctl, "doctor", "compare", "--before", str(left), "--after", str(right), *allowed]
            result = subprocess.run(args, env=env, capture_output=True, check=False, text=True, timeout=15)
            assert result.returncode == rc, (result.returncode, result.stderr)
            return json.loads(result.stdout)

        baseline, old = capture("baseline", [first, second], 0)
        reordered, _ = capture("reordered", [second, first], 0)
        assert baseline.read_bytes() == reordered.read_bytes()
        assert compare(baseline, reordered, 0)["status"] == "unchanged"
        _, single = capture("single-canary", [second], 0)
        target, = (row["target"] for row in single["checks"] if row["name"] == "gateway_health")
        shared, = (row for row in old["checks"] if row["name"] == "gateway_readiness" and row["target"] == target)
        assert shared["query_budget"] == "postgres_shared"
        print("V5120_REAL_POSTGRES_CANARY_BASELINE=PASS unchanged=true reordered=true", flush=True)

        stop_process(second_process)
        upgraded_origin, upgraded_process = start_gateway(2, candidate_binary, "v5.12.0", second_port)
        assert upgraded_origin == second
        require_allowed(MCP(upgraded_origin, key).query(), 17)
        candidate, _ = capture("candidate", [first, second], 1)
        unapproved = compare(baseline, candidate, 1)
        assert unapproved["status"] == "blocked" and len(unapproved["changes"]) == 1
        assert unapproved["changes"][0]["target"] == target
        allowed = ("--allow-version", "v5.12.0", "--allow-target", target)
        permitted = compare(baseline, candidate, 0, *allowed)
        assert permitted["status"] == "expected" and len(permitted["changes"]) == 1
        assert permitted["changes"][0]["allowed"] and not permitted["issues"]
        print("V5120_REAL_POSTGRES_CANARY_UPGRADE=PASS selected_only=true", flush=True)

        stop_process(upgraded_process)
        off, _ = capture("offline", [first, second], 1)
        assert any(issue["reason"] == "blocked" and issue["target"] == target
                   for issue in compare(baseline, off, 1, *allowed)["issues"])
        removed, _ = capture("removed", [first], 0)
        assert any(issue["reason"] == "missing_check" and issue["target"] == target
                   for issue in compare(baseline, removed, 1, *allowed)["issues"])
        local, _ = start_gateway(2, candidate_binary, "v5.12.0", second_port, shared=False)
        assert local == second
        quota, _ = capture("quota", [first, second], 1)
        assert any(issue["reason"] == "shared_query_budget_required" and issue["target"] == target
                   for issue in compare(baseline, quota, 1, *allowed)["issues"])
        damaged = directory / "malformed.json"
        damaged.write_text('{"schema_version":', encoding="utf-8")
        assert compare(baseline, damaged, 2)["error"] == "invalid_after"
        print("V5120_EXACT_CANARY_TWO_REAL_POSTGRES_GATEWAYS=PASS outage=true quota=true missing=true malformed=true", flush=True)


if __name__ == "__main__":
    run()
