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

    package = Path(os.environ["AGENTSQL_NATIVE_ARCHIVE"])
    with package.open("rb") as stream:
        checksum = file_digest(stream, "sha256").hexdigest()
    binary = Path(os.environ["AGENTSQL_GATEWAY_BINARY"])
    prefix = "v514-" + secrets.token_hex(5)
    metadata, audit_store, data = prefix + "-meta", prefix + "-audit", prefix + "-data"
    passwords = [secrets.token_hex(20) for _ in range(6)]
    adminpass, metapass, auditpass, datapass, readerpass, foreignpass = passwords
    secret = secrets.token_hex(16)
    with ExitStack() as stack:
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="agentsql-key-lifecycle-", dir=os.environ["RUNNER_TEMP"])))
        metaport = fixture_database(stack, metadata, metapass)
        auditport = fixture_database(stack, audit_store, auditpass)
        dataport = fixture_database(stack, data, datapass)
        sql_admin(data, f"""
            CREATE ROLE key_fixture_reader LOGIN PASSWORD '{readerpass}';
            CREATE TABLE public.orders(id int PRIMARY KEY);
            INSERT INTO public.orders VALUES (17);
            GRANT SELECT ON public.orders TO key_fixture_reader;
        """)
        env = {**os.environ, "AGENTSQL_SECRET": secret, "AGENTSQL_ADMIN_USER": "credential-admin",
               "AGENTSQL_ADMIN_PASSWORD": adminpass,
               "AGENTSQL_STORE_METADATA_DSN": f"postgres://postgres:{metapass}@127.0.0.1:{metaport}/postgres?sslmode=disable",
               "AGENTSQL_STORE_AUDIT_DSN": f"postgres://postgres:{auditpass}@127.0.0.1:{auditport}/postgres?sslmode=disable"}

        def start_node(index):
            port = reserve_port()
            conf = directory / f"node-{index}.yaml"
            conf.write_text(f'''server:
  http_listen: "127.0.0.1:{port}"
  console_enabled: true
store:
  metadata:
    driver: postgres
  audit:
    separate: true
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
  qps_per_agent: 60
theme:
  default: dark
''', encoding="utf-8")
            with (directory / f"node-{index}.log").open("wb") as log:
                proc = subprocess.Popen([binary, "serve", "--config", conf], env=env, stdout=log, stderr=subprocess.STDOUT)
            stack.callback(stop_process, proc)
            base = f"http://127.0.0.1:{port}"
            wait_ready(base, proc)
            assert document(base, "/healthz")["version"] == "v5.14.0"
            return base

        one, two = start_node(1), start_node(2)

        def api(base, method, route, token, body=None, expected=200):
            headers = {"Content-Type": "application/json", "Authorization": "Bearer " + token}
            req = request.Request(base + route, headers=headers, method=method,
                                  data=None if body is None else json.dumps(body).encode())
            try:
                with OPENER.open(req, timeout=35) as response:
                    assert response.status == expected, f"Unexpected {method} status {response.status}; expected {expected}"
                    return json.loads(response.read())["data"]
            except error.HTTPError as exc:
                assert exc.code == expected, f"Unexpected {method} status {exc.code}; expected {expected}"
                return None

        admin = document(one, "/api/v1/auth/login", {"username": "credential-admin", "password": adminpass})["token"]
        identity = document(two, "/api/v1/auth/me", token=admin)
        document(one, "/api/v1/tenants", {"id": "other-fixture", "name": "Other fixture workspace"}, admin)
        role = document(one, "/api/v1/roles", {"tenant_id": "other-fixture", "name": "Fixture credential editor", "permissions": ["datasource.manage"]}, admin)
        role_id = role.get("id") or role["ID"]
        document(one, "/api/v1/users", {"tenant_id": "other-fixture", "username": "foreign-operator", "display_name": "Fixture operator",
                 "password": foreignpass, "role_ids": [role_id]}, admin)
        foreign = document(two, "/api/v1/auth/login", {"tenant_id":"other-fixture","username":"foreign-operator","password":foreignpass})["token"]
        document(one, "/api/v1/datasources", {
            "id": "rollout-pg", "name": "Synthetic orders", "db_type": "postgres", "host": "127.0.0.1", "port": dataport,
            "database": "postgres", "username": "key_fixture_reader", "password": readerpass, "tls_mode": "disable",
            "row_limit": 10, "conn_limit": 4, "stmt_timeout_ms": 15000,
        }, admin)
        agent = document(one, "/api/v1/agents", {"id":"rollout-agent","name":"Rollout agent","level":"readonly"}, admin)
        document(one, "/api/v1/policies", {"id":"rollout-select","agent_id":"rollout-agent","datasource_id":"rollout-pg",
                 "object_type":"table","object_name":"public.orders","action":"allow"}, admin)
        pathname = "/api/v1/agents/rollout-agent"
        old_key = agent["api_key"]
        original = [MCP(origin, old_key) for origin in (one, two)]
        for client in original:
            require_allowed(client.query(datasource="rollout-pg"), 17)
        api(two, "POST", pathname+"/rotate-key", foreign, {"revision": 1,"grace_seconds":0}, expected=404)
        api(two, "POST", pathname+"/revoke-key", foreign, {"revision":1,"scope":"all"}, expected=404)
        expires = (datetime.now(timezone.utc) + timedelta(seconds=40)).strftime("%Y-%m-%dT%H:%M:%SZ")
        replacement = api(one, "POST", pathname+"/rotate-key", admin, {"revision":1,"grace_seconds":30,"expires_at":expires})
        new_key = replacement["api_key"]
        assert replacement["credential"]["revision"] == 2 and replacement["credential"]["previous_expires_at"]
        assert new_key != old_key
        active = [MCP(origin,new_key) for origin in (one,two)]
        for client in [*original,*active]:
            require_allowed(client.query(datasource="rollout-pg"),17)
        api(two,"POST",pathname+"/rotate-key",admin,{"revision":1,"grace_seconds":0},expected=409)
        revoked_previous = api(two,"POST",pathname+"/revoke-key",admin,{"revision":2,"scope":"previous"})
        assert revoked_previous["credential"]["revision"] == 3

        def require_denied(clients):
            for client in clients:
                payload={"id":2,"jsonrpc":"2.0","method":"tools/call","params":{"name":"query","arguments":{"datasource_id":"rollout-pg","sql":SQL}}}
                status, _, body = call(client.base,"/mcp",payload,client.headers)
                assert status==401 and '"result"' not in body,"Credential must fail at MCP authentication"

        require_denied(original)
        for client in active:
            require_allowed(client.query(datasource="rollout-pg"),17)
        until = datetime.strptime(expires,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
        time.sleep(max(0,(until-datetime.now(timezone.utc)).total_seconds())+1.0)
        require_denied(active)
        revoked_all = api(one,"POST",pathname+"/revoke-key",admin,{"revision":3,"scope":"all"})
        assert revoked_all["credential"]["revoked_at"] and revoked_all["credential"]["revision"] == 4
        require_denied([*original,*active])
        later = (datetime.now(timezone.utc) + timedelta(minutes=3)).strftime("%Y-%m-%dT%H:%M:%SZ")
        reinstated = api(one,"POST",pathname+"/rotate-key",admin,{"revision":4,"grace_seconds":0,"expires_at":later})
        prior_clients = [MCP(origin,reinstated["api_key"]) for origin in (one,two)]
        again = api(two,"POST",pathname+"/rotate-key",admin,{"revision":5,"grace_seconds":12})
        fresh_clients = [MCP(origin,again["api_key"]) for origin in (one,two)]
        for client in [*prior_clients,*fresh_clients]:
            require_allowed(client.query(datasource="rollout-pg"),17)
        time.sleep(13)
        require_denied(prior_clients)
        for client in fresh_clients:
            require_allowed(client.query(datasource="rollout-pg"),17)
        api(one,"POST",pathname+"/revoke-key",admin,{"revision":6,"scope":"all"})
        require_denied(fresh_clients)

        def load_events():
            rotate = document(two,"/api/v1/audit?agent_id=rollout-agent&action=agent_credential_rotate",token=admin)["list"]
            revoke = document(two,"/api/v1/audit?agent_id=rollout-agent&action=agent_credential_revoke",token=admin)["list"]
            return rotate+revoke

        wait("split audit credential events",lambda: len(load_events())==6,timeout=45)
        logs = load_events()
        assert all(event["actor_id"]==identity["id"] and event["agent_id"]=="rollout-agent" for event in logs)
        views = [document(origin,pathname,token=admin) for origin in (one,two)]
        public = json.dumps((views,logs))
        for value in (old_key,new_key,reinstated["api_key"],again["api_key"],admin,foreign,*passwords,secret):
            assert value not in public,"Credential metadata or audit returned a secret"
        assert all("api_key" not in view and view["credential"]["revision"]==7 for view in views)
        print(f"PACKAGED_NATIVE_SHA256={checksum}",flush=True)
        print("V5140_REAL_POSTGRES_DUAL_GATEWAY_CREDENTIALS=PASS grace=true expiry=true revoke=true split_audit=true isolation=true",flush=True)


if __name__ == "__main__":
    run()
