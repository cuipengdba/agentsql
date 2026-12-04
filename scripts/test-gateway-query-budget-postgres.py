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
           *storage, "-e", "POSTGRES_PASSWORD", POSTGRES, env=env)
    stack.callback(docker, "rm", "-f", name, check=False)
    wait(name, lambda: docker("exec", name, "pg_isready", "-h127.0.0.1",
                             "-Upostgres", check=False).returncode == 0)
    assert docker("port", name, "5432/tcp").stdout.strip() == f"127.0.0.1:{host_port}"
    return host_port


def sql_admin(container, sql):
    return docker("exec", "-i", container, "psql", "-X", "-Upostgres", "-dpostgres",
                  "-Atq", "-v", "ON_ERROR_STOP=1", stdin=sql).stdout.strip()


def wait_ready(base, process=None):
    last_probe = {}

    def ready():
        if process is not None and process.poll() is not None:
            raise AssertionError(f"Gateway exited before readiness: {process.returncode}")
        status, _, body = call(base, "/readyz")
        state = json.loads(body)
        last_probe.update(http=status, budget=state.get("gateway_query_budget"), b2=state.get("b2", {}).get("state"))
        return status == 200 and last_probe["budget"] == "postgres_shared"

    try:
        wait("shared-budget HTTP readiness", ready)
    except AssertionError as exc:
        raise AssertionError(f"{exc}. Last probe: {last_probe}") from exc


def run():
    binary = str(Path(os.environ["AGENTSQL_GATEWAY_BINARY"]).resolve(strict=True))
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
        metadata_port = fixture_database(stack, metadata, meta_password, survive_restart=True)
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

        def start_gateway(index):
            port = reserve_port()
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
  shared_query_budget: true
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
                wait_ready(base, proc)
            except AssertionError:
                detail = "\n".join(log.read_text(encoding="utf-8", errors="replace").splitlines()[-7:])
                for fixture_secret in [*passwords, secret]:
                    detail = detail.replace(fixture_secret, "[fixture value]")
                print(f"GATEWAY_STARTUP_DIAGNOSTIC index={index}\n{detail[-1800:]}", flush=True)
                raise
            assert proc.poll() is None
            assert document(base, "/healthz")["version"] == "v5.8.0-dev"
            return base

        first = start_gateway(1)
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
        second = start_gateway(2)
        assert first != second
        for address in (first, second):
            require_allowed(MCP(address, key).query(), 17)
        buckets = sql_admin(metadata, "SELECT count(*) FROM gateway_rate_buckets;")
        assert buckets == "1", f"Both gateways must reserve under one shared agent scope: {buckets}"
        print("TWO_EXACT_GATEWAY_PROCESSES_READY", flush=True)

        # Four unexpired reservations model callers whose processes exited.
        # Hold a real fifth request briefly at the synthetic business database
        # and check that the other gateway shares its last admission slot.
        fixture_leases = ", ".join(f"decode('{secrets.token_hex(16)}','hex')" for _ in range(4))
        sql_admin(metadata, f"""
            INSERT INTO gateway_rate_leases(scope_hash, lease_id, expires_at)
            SELECT scope_hash, lease, clock_timestamp()+interval '40 seconds'
            FROM gateway_rate_buckets CROSS JOIN unnest(ARRAY[{fixture_leases}]) AS held(lease);
        """)

        def active_leases():
            return int(sql_admin(metadata, """
                SELECT count(*) FROM gateway_rate_leases WHERE expires_at > clock_timestamp();
            """))

        assert active_leases() == 4
        first_gateway = MCP(first, key)
        other_gateway = MCP(second, key)
        unrelated_agent = MCP(second, separate)
        docker("pause", data)
        with ThreadPoolExecutor(max_workers=1) as workers:
            try:
                held = workers.submit(first_gateway.query)
                wait("the live fifth shared lease", lambda: active_leases() == 5, timeout=1.5)
                denied = other_gateway.query()
                deny_data = denied.get("data") or {}
                assert denied.get("decision") == "deny" and not deny_data.get("result")
                assert any(hit.get("RuleID") == "R008" and "并发" in hit.get("Message", "")
                           for hit in deny_data.get("hits", [])), "Expected the gateway concurrency rule to deny"
            finally:
                docker("unpause", data)
            require_allowed(held.result(timeout=25), 17)
        assert active_leases() == 4, "The live query must release its own lease"
        require_allowed(unrelated_agent.query("SELECT id FROM public.secondary LIMIT 1", "independent-fixture"), 29)
        sql_admin(metadata, f"""
            UPDATE gateway_rate_leases SET expires_at=clock_timestamp()-interval '1 second'
            WHERE lease_id=ANY(ARRAY[{fixture_leases}]);
        """)
        require_allowed(other_gateway.query(), 17)
        assert active_leases() == 0, "Expired fixture leases must not occupy admission slots"
        print(f"SHARED_GATEWAY_CONCURRENCY=PASS source={expected_source} live=1 retained=4 denied=1 independent_agent=1", flush=True)

        docker("stop", "-t", "5", metadata)
        for address in (first, second):
            status, _, body = call(address, "/readyz")
            assert status == 503 and json.loads(body).get("gateway_query_budget") == "unavailable"
        # Already authenticated transport sessions must not release a result
        # when the store that backs gateway admission is unavailable.
        try:
            failed = other_gateway.query()
        except AssertionError as exc:
            assert str(exc) in {
                "MCP tools/call returned HTTP 401", "MCP tools/call returned HTTP 403",
                "MCP tools/call returned HTTP 500", "MCP tools/call returned HTTP 503",
            }, str(exc)
        else:
            assert failed.get("decision") != "allow" and not (failed.get("data") or {}).get("result")
        print("SHARED_GATEWAY_METADATA_OUTAGE=PASS no_result=true both_unready=true", flush=True)

        docker("start", metadata)
        assert docker("port", metadata, "5432/tcp").stdout.strip() == f"127.0.0.1:{metadata_port}"
        wait("restarted PostgreSQL", lambda: docker("exec", metadata, "pg_isready",
             "-h127.0.0.1", "-Upostgres", check=False).returncode == 0)
        assert sql_admin(metadata, "SELECT count(*) FROM gateway_rate_buckets;") == "2", (
            "Both agent scopes must survive the metadata restart"
        )
        for address in (first, second):
            wait_ready(address)
            require_allowed(MCP(address, key).query(), 17)
        print("SHARED_GATEWAY_METADATA_RECOVERY=PASS both_ready=true controlled_query=true", flush=True)


if __name__ == "__main__":
    run()
