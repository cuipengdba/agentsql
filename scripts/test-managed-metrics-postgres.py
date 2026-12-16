from contextlib import ExitStack
from base64 import urlsafe_b64encode
from decimal import Decimal
from hashlib import sha256
from pathlib import Path
import json
import os
import secrets
import subprocess
import time
from urllib import error, request

root = Path(os.environ["AGENTSQL_METRIC_FIXTURE_DIR"]).resolve()
source = os.environ["AGENTSQL_METRIC_TEST_SOURCE"]
version = os.environ.get("AGENTSQL_METRIC_TEST_VERSION", "v6.4.0-dev")
binary = root / "agentsql"
network = "agentsql-metric-private-" + str(os.getpid())
prefix = network + "-"
gateway_base = "http://127.0.0.1:19748"
chat_base = "http://127.0.0.1:19749"
model_alias = "Qwen3-4B-Instruct-2507"
opener = request.build_opener(request.ProxyHandler({}))

def run(*args, stdin=None, environment=None, check=True):
    proc = subprocess.run(
        ["docker", *args], input=stdin, env={**os.environ, **(environment or {})},
        capture_output=True, encoding="utf-8", errors="replace", timeout=480,
    )
    if check and proc.returncode:
        raise RuntimeError(f"Docker step {args[0]} exited {proc.returncode}")
    return proc

def wait_for(label, condition):
    stop = time.monotonic() + 180
    while time.monotonic() < stop:
        try:
            if condition():
                return
        except (OSError, RuntimeError, KeyError):
            pass
        time.sleep(2)
    raise RuntimeError(f"{label} did not become ready")

def req(base, path, body=None, auth=None, method=None, expected=200, extra_headers=None):
    headers = {"Content-Type": "application/json", **(extra_headers or {})}
    if auth:
        headers[auth[0]] = "Bearer " + auth[1]
    data = json.dumps(body).encode() if body is not None else None
    req_obj = request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with opener.open(req_obj, timeout=150) as response:
            status, raw = response.status, response.read()
    except error.HTTPError as exc:
        status, raw = exc.code, exc.read()
    allowed = expected if isinstance(expected, tuple) else (expected,)
    if status not in allowed:
        failure = json.loads(raw) if len(raw) < 1000 else None
        safe = failure if isinstance(failure, str) else None
        raise RuntimeError(f"{req_obj.get_method()} {path}: expected {allowed}; got HTTP {status}; {safe or ''}")
    return raw

def val(base, path, body=None, auth=None, method=None, expected=200):
    payload = json.loads(req(base, path, body, auth, method, expected))
    return payload.get("data", payload) if isinstance(payload, dict) else payload

def start_container(stack, key, args, env=None, stdin=None):
    name = prefix + key
    run("run", "-d", "--pull=never", "--name", name, "--network", network, *args,
        environment=env, stdin=stdin)
    stack.callback(run, "rm", "-f", name, check=False)
    return name

def stage_config(name, text):
    p = root / name
    p.write_text(text, encoding="utf-8")
    return str(p)

def execute():
    mysql = os.environ.get("AGENTSQL_METRIC_MYSQL") == "1"
    schema = "metricdb" if mysql else "public"
    image = "mysql:8.4.13@sha256:dda33f32f0a2dce4cdbf3ffc3ea4db2a99d8f3fa4f22ad41986995f5b9fa46e5" if mysql else "postgres:17-bookworm"
    assert binary.is_file(), "Exact local development binary is missing"
    for ref in (image, "debian:12-slim"):
        run("pull", ref)
    binary_hash = sha256(binary.read_bytes()).hexdigest()
    pg_password, reader_password, control_password, chat_password = [secrets.token_hex(20) for _ in range(4)]
    admin_env = {"AGENTSQL_SECRET": secrets.token_hex(16), "AGENTSQL_ADMIN_USER": "metric-admin", "AGENTSQL_ADMIN_PASSWORD": control_password}
    chat_env = {"AGENTSQL_CHATBI_SECRET": secrets.token_hex(16), "AGENTSQL_CHATBI_ADMIN_PASSWORD": chat_password}
    with ExitStack() as stack:
        # The test client reaches only loopback-mapped gateway and ChatBI
        # ports. The fixture database has no published ports.
        run("network", "create", network)
        stack.callback(run, "network", "rm", network, check=False)
        if mysql:
            pg = start_container(stack, "mysql", [
                "--network-alias", "sales-mysql", "--memory", "1250m",
                "--tmpfs", "/var/lib/mysql:rw,size=512m", "-e", "MYSQL_ROOT_PASSWORD",
                "-e", "MYSQL_DATABASE=metricdb", image, "--lower-case-table-names=0",
            ], {"MYSQL_ROOT_PASSWORD": pg_password})
            client = ["exec", "-i", pg, "sh", "-c",
                      'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --protocol=tcp -h 127.0.0.1 -u root -N metricdb']
            wait_for("MySQL fixture", lambda: run(*client, stdin="SELECT VERSION();", check=False).stdout.strip() == "8.4.13")
            run(*client, stdin=f"""
                CREATE TABLE orders(id int PRIMARY KEY, amount decimal(12,2), hidden_amount decimal(12,2), region varchar(8));
                INSERT INTO orders VALUES (1,10,700,'e'),(2,20,800,'w'),(3,30,900,'e');
                CREATE USER 'metric_reader'@'%' IDENTIFIED BY '{reader_password}';
                GRANT SELECT ON metricdb.orders TO 'metric_reader'@'%';
            """)
        else:
            pg = start_container(stack, "pg", [
                "--network-alias", "sales-pg", "--memory", "768m",
                "--tmpfs", "/var/lib/postgresql/data:rw,size=256m",
                "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_DB=metricdb", "postgres:17-bookworm"
            ], {"POSTGRES_PASSWORD": pg_password})
            wait_for("fixture PostgreSQL", lambda: run("exec", pg, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", "metricdb", check=False).returncode == 0)
            pg_sql = f"""
            CREATE ROLE metric_reader LOGIN PASSWORD '{reader_password}';
            CREATE TABLE public.orders(id int PRIMARY KEY, amount numeric(12,2), hidden_amount numeric(12,2), region text);
            CREATE TABLE public.service_regions(id int PRIMARY KEY, region text, region_name text);
            INSERT INTO public.orders VALUES (1,10,700,'e'),(2,20,800,'w'),(3,30,900,'e');
            INSERT INTO public.service_regions VALUES (1,'e','East'),(2,'e','East'),(3,'w','West');
            GRANT USAGE ON SCHEMA public TO metric_reader;
            GRANT SELECT ON public.orders, public.service_regions TO metric_reader;
            """
            run("exec", "-i", pg, "psql", "-U", "postgres", "-d", "metricdb", "-v", "ON_ERROR_STOP=1", stdin=pg_sql)
        native = ["--mount", f"type=bind,src={binary},dst=/native/agentsql,readonly", "--entrypoint", "/native/agentsql"]
        # Exercise the supported table-policy installation with a synthetic
        # reader and datasource. B2-native aggregate support has a separate
        # acceptance path with real catalog enrollment and the native binder.
        shipping_config = Path("examples/docker/config.yaml").read_text(encoding="utf-8")
        b2_config = "column_authorization:\n  enabled: true\n"
        assert shipping_config.count(b2_config) == 1
        gateway_cfg = stage_config("gateway-table-policy.yaml", shipping_config.replace(
            b2_config, "column_authorization:\n  enabled: false\n", 1))
        gateway = start_container(stack, "gateway", [
            "--network-alias", "gateway", "-p", "127.0.0.1:19748:7780", "--cpus", "1",
            "--tmpfs", "/var/lib/agentsql:rw,size=128m", "--mount", f"type=bind,src={gateway_cfg},dst=/fixture.yaml,readonly",
            *[part for key in admin_env for part in ["-e", key]], *native,
            "debian:12-slim", "serve", "--config", "/fixture.yaml"
        ], admin_env)
        def gateway_is_ready():
            status = run("inspect", gateway, "--format", "{{.State.Status}} {{.State.ExitCode}}").stdout.strip()
            if status.startswith(("exited ", "dead ")):
                logs = run("logs", "--tail", "8", gateway, check=False)
                details = logs.stdout + logs.stderr
                for value in [*admin_env.values(), pg_password, reader_password, chat_password]:
                    details = details.replace(value, "[fixture value]")
                raise ValueError(f"Development gateway failed at startup ({status}): {details[-600:]}")
            return val(gateway_base, "/healthz")["version"] == version
        wait_for("exact development gateway", gateway_is_ready)
        print("EXACT_GATEWAY_AND_MYSQL_READY" if mysql else "EXACT_GATEWAY_AND_POSTGRES_READY", flush=True)
        login = val(gateway_base, "/api/v1/auth/login", {"username": "metric-admin", "password": control_password})
        gw_auth = ("Authorization", login["token"])
        def manage(path, body=None, method=None, expected=(200, 201)):
            return val(gateway_base, "/api/v1" + path, body, gw_auth, method, expected)
        role = manage("/roles", {"name": "metric-readonly", "permissions": ["query.execute"]})
        subject = manage("/users", {"username": "metric-reader", "display_name": "Synthetic metric reader", "password": secrets.token_hex(20), "role_ids": [role["id"]]})
        ds = manage("/datasources", {"id": "metric-mysql" if mysql else "metric-postgres",
            "name": "Metric MySQL" if mysql else "Metric PostgreSQL", "db_type": "mysql" if mysql else "postgres",
            "host": "sales-mysql" if mysql else "sales-pg", "port": 3306 if mysql else 5432,
            "database": "metricdb", "username": "metric_reader", "password": reader_password, "conn_limit": 2, "row_limit": 100,
            "stmt_timeout_ms": 5000, "tls_mode": "disable"})
        agent = manage("/agents", {"id": "metric-agent", "name": "Synthetic metric agent", "level": "readonly"})
        policy = manage("/policies", {"id": "metric-orders", "agent_id": agent["id"], "datasource_id": ds["id"], "object_type": "table", "object_name": schema + ".orders", "action": "allow"})
        print("EXACT_GATEWAY_POLICY_READY", flush=True)
        def diagnostic_mcp():
            headers = {"Accept": "application/json, text/event-stream", "Content-Type": "application/json",
                       "Authorization": "Bearer " + agent["api_key"], "MCP-Protocol-Version": "2025-06-18"}
            def call(payload):
                body = json.dumps({"jsonrpc":"2.0", **payload}).encode()
                with opener.open(request.Request(gateway_base + "/mcp", data=body, headers=headers), timeout=30) as response:
                    session = response.headers.get("Mcp-Session-Id")
                    if session:
                        headers["Mcp-Session-Id"] = session
                    raw = response.read().decode()
                if not raw:
                    return {}
                if raw.startswith("{"):
                    return json.loads(raw)
                return next((json.loads(line[6:]) for line in raw.splitlines() if line.startswith("data: ")), {})
            try:
                call({"id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},
                     "clientInfo":{"name":"metric-fixture","version":"1"}}})
                call({"method":"notifications/initialized"})
                for number, sql in enumerate(("SELECT pg_catalog.count(*) AS value FROM public.orders",
                       'SELECT pg_catalog.sum("amount") AS "value" FROM "public"."orders"'), 2):
                    result = call({"id":number,"method":"tools/call","params":{"name":"query","arguments":{
                                   "datasource_id":ds["id"],"sql":sql}}})
                    payload = result.get("result", {})
                    content = payload.get("structuredContent") or {}
                    if not content and payload.get("content"):
                        try:
                            content = json.loads(payload["content"][0]["text"])
                        except (KeyError, json.JSONDecodeError):
                            content = {}
                    print(f"DIRECT_GATEWAY_QUERY test={number} decision={content.get('decision')} "
                          f"code={content.get('error_code')} stage={content.get('error_stage')} rpc={result.get('error', {}).get('code')}", flush=True)
            except OSError as exc:
                print(f"DIRECT_GATEWAY_DIAGNOSTIC_FAILED kind={type(exc).__name__}", flush=True)
        if not mysql:
            pg_diagnostic = run("exec", pg, "psql", "-U", "postgres", "-d", "metricdb", "-At", "-c",
                'SET ROLE metric_reader; SELECT count(*),sum("amount") FROM "public"."orders";')
            assert "3|60.00" in pg_diagnostic.stdout
            print("DIRECT_SYNTHETIC_PG_READER=PASS", flush=True)
            diagnostic_mcp()

        binding = manage("/integrations/sqlbot/bindings", {"workspace_id": "1", "sqlbot_user_id": "1", "datasource_name": "Synthetic orders",
            "agentsql_user_id": subject["id"], "agent_id": agent["id"], "datasource_id": ds["id"], "schema_name": schema,
            "numeric_columns": ["amount"], "enabled": True})
        chat_cfg = stage_config("chat-live-540-r10.yaml", 'listen: "0.0.0.0:8000"\n'
            'store_path: "/var/lib/agentsql/chatbi.db"\ngateway: "http://gateway:7780/mcp"\nallow_gateway_http: true\n')
        chat = start_container(stack, "chat", [
            "--cpus", "2", "--memory", "2g", "-p", "127.0.0.1:19749:8000",
            "--tmpfs", "/var/lib/agentsql:rw,size=96m",
            "--mount", f"type=bind,src={binary},dst=/native/agentsql,readonly",
            "--mount", f"type=bind,src={chat_cfg},dst=/fixture.yaml,readonly",
            *[part for key in chat_env for part in ["-e", key]],
            "--entrypoint", "/bin/sleep", "debian:12-slim", "infinity",
        ], chat_env)
        chat_cmd = ["/native/agentsql", "chatbi", "--config", "/fixture.yaml"]
        run("exec", chat, *chat_cmd, "init", "--admin-user", "admin")
        print("EXACT_CHATBI_METADATA_INIT=PASS storage=isolated-tmpfs", flush=True)
        enrollment = {"models": [{"workspace": "1", "model": {"id": "1", "name": "Local Qwen", "base_model": model_alias,
                       "api_domain": "http://qwen:8080/v1", "api_key": "", "allow_http": True, "max_tokens": 768}}],
                      "bindings": [{"datasource": "10", "workspace": "1", "user": "1", "name": "Synthetic orders", "dialect": "mysql" if mysql else "pg",
                       "binding_id": binding["binding"]["id"], "connector_token": binding["connector_token"], "agent_key": agent["api_key"]}]}
        run("exec", "-i", chat, *chat_cmd, "configure", "--from", "/dev/stdin", stdin=json.dumps(enrollment))
        run("exec", "-d", chat, *chat_cmd, "serve")
        wait_for("exact development ChatBI", lambda: val(chat_base, "/healthz")["version"] == version)
        for name in [chat, gateway]:
            assert run("exec", name, "sha256sum", "/native/agentsql").stdout.split()[0] == binary_hash
        logged = val(chat_base, "/api/v1/agentsql/login", {"username": "admin", "password": chat_password})
        auth = ("X-SQLBOT-TOKEN", logged["access_token"])
        def bi(path, body=None, method=None, expected=200):
            return val(chat_base, "/api/v1" + path, body, auth, method, expected)
        definition = {"name":"订单总金额", "schema":schema, "table":"orders", "column":"amount", "aggregate":"sum"}
        if mysql:
            definition["verified_questions"] = ["计算订单总金额"]
        draft = bi("/agentsql/metrics", {"datasource":"10", "definition":definition, "revision":0}, "PUT")
        metric_url = "/agentsql/metrics/" + draft["id"]
        first = bi(metric_url + "/activate", {"revision":draft["revision"]})
        chat_id = bi("/chat/start", {"datasource":"10","question":"订单总金额","origin":0})["id"]
        try:
            result = bi(metric_url + "/ask", {"chat_id":chat_id, "question":"计算订单总金额", "version":1})
        except RuntimeError:
            history = bi(f"/chat/{chat_id}/with_data")
            for item in history.get("records", [])[-2:]:
                print(f"CHAT_AUDIT_CHECK stage={item.get('error_stage')} code={item.get('error_code')} result_present={bool(item.get('data'))}", flush=True)
            audits = manage("/audit?page=1&page_size=12")
            for item in audits.get("list", [])[:12]:
                print(f"GATEWAY_AUDIT_CHECK id={item.get('id')} decision={item.get('decision')} action={item.get('action')} tool={item.get('mcp_tool')} code={item.get('error_code')} safe_error_category={json.dumps(item.get('error_msg'), ensure_ascii=True)}", flush=True)
            captured = run("logs", "--tail", "160", gateway, check=False)
            raw_logs = captured.stdout + "\n" + captured.stderr
            print(f"GATEWAY_LOG_DIAGNOSTIC capture_exit={captured.returncode} lines={len(raw_logs.splitlines())} query_errors={raw_logs.count(chr(34) + 'error_detail' + chr(34))}", flush=True)
            for line in raw_logs.splitlines():
                try:
                    event = json.loads(line)
                except json.JSONDecodeError:
                    continue
                if event.get("tool") == "query" and "error_detail" in event:
                    detail = str(event["error_detail"])
                    for value in [*admin_env.values(), *chat_env.values(), pg_password, reader_password,
                                  agent["api_key"], binding["connector_token"]]:
                        detail = detail.replace(value, "[fixture value]")
                    print(f"SYNTHETIC_QUERY_DIAGNOSTIC={detail[:600]}", flush=True)
            raise
        assert result["metric"]["version"] == 1 and result["data"]["audit_id"] > 0
        assert Decimal(str(result["data"]["data"][0]["value"])) == Decimal("60")
        engine = "MYSQL" if mysql else "POSTGRES"
        print(f"MANAGED_AGGREGATE_{engine}=PASS source={source} version=1 value=60 audit={result['data']['audit_id']}", flush=True)
        average = {**definition, "name":"平均订单金额", "aggregate":"avg"}
        second_draft = bi("/agentsql/metrics", {"id":draft["id"],"datasource":"10","definition":average,"revision":first["revision"]}, "PUT")
        second = bi(metric_url + "/activate", {"revision":second_draft["revision"]})
        bi(metric_url + "/ask", {"chat_id":chat_id, "question":"旧口径","version":1}, expected=409)
        current = bi(metric_url + "/ask", {"chat_id":chat_id, "question":"计算平均订单金额", "version":2})
        assert current["metric"]["version"] == 2 and current["data"]["audit_id"] > 0
        assert Decimal(str(current["data"]["data"][0]["value"])) == Decimal("20")
        restored = bi(metric_url + "/activate", {"revision":second["revision"],"restore_version":1})
        assert restored["active_version"] == 1
        result = bi(metric_url + "/ask", {"chat_id":chat_id,"question":"恢复后的订单总金额","version":1})
        assert Decimal(str(result["data"]["data"][0]["value"])) == Decimal("60")
        print("PUBLICATION_STALE_SELECTION_AND_RESTORE=PASS", flush=True)
        if mysql:
            items = bi("/agentsql/metrics/available/10")
            assert next(row for row in items if row["id"] == draft["id"])["verified_questions"] == ["计算订单总金额"]
            assert result["data"]["audit_id"] > 0
            print("MYSQL_VERIFIED_QUESTION_RESTORED=PASS", flush=True)
        else:
            region_policy = manage("/policies", {"id": "metric-regions", "agent_id": agent["id"],
                "datasource_id": ds["id"], "object_type": "table", "object_name": "public.service_regions", "action": "allow"})
            table_ids = {row["table_name"]: str(row["id"]) for row in bi("/datasource/tableList/10", {})}
            orders_id, regions_id = table_ids["orders"], table_ids["service_regions"]

            def region_field(table_id):
                fields = bi(f"/datasource/fieldList/10/{table_id}", {})
                return str(next(row["id"] for row in fields if row["field_name"] == "region"))

            graph = [
                {"id": orders_id, "shape": "er-rect", "position": {"x": 10, "y": 10}},
                {"id": regions_id, "shape": "er-rect", "position": {"x": 200, "y": 10}},
                {"id": "region-join", "shape": "edge", "source": {"cell": orders_id, "port": region_field(orders_id)},
                 "target": {"cell": regions_id, "port": region_field(regions_id)}},
            ]
            bi("/table_relation/save/10", graph)
            question = "各服务区域的订单金额是多少？"
            grouped_definition = {**definition, "name": "按服务区域统计订单金额",
                "join": {"fact_column": "region", "lookup_key": {"schema": "public", "table": "service_regions", "name": "region"}},
                "dimension": {"schema": "public", "table": "service_regions", "name": "region_name"},
                "verified_questions": [question]}
            grouped = bi("/agentsql/metrics", {"datasource": "10", "definition": grouped_definition, "revision": 0}, "PUT")
            grouped_url = "/agentsql/metrics/" + grouped["id"]
            bi(grouped_url + "/activate", {"revision": grouped["revision"]})
            available = bi("/agentsql/metrics/available/10")
            assert next(item for item in available if item["id"] == grouped["id"])["verified_questions"] == [question]
            grouped_chat = bi("/chat/start", {"datasource": "10", "question": question, "origin": 0})["id"]
            grouped_input = {"chat_id": grouped_chat, "question": question, "version": 1}
            answer = bi(grouped_url + "/ask", grouped_input)
            groups = {row["dimension"]: Decimal(str(row["value"])) for row in answer["data"]["data"]}
            assert groups == {"East": Decimal("80"), "West": Decimal("20")}
            assert answer["data"]["audit_id"] > 0 and answer["metric"]["version"] == 1
            print("REGISTERED_GROUPED_METRIC_AND_VERIFIED_QUESTION=PASS matching_pairs=5", flush=True)
            bi("/table_relation/save/10", [])
            rejected = bi(grouped_url + "/ask", grouped_input, expected=(403, 404))
            assert isinstance(rejected, str) or isinstance(rejected, dict) and "sql" not in rejected and "data" not in rejected
            assert all(item["id"] != grouped["id"] for item in bi("/agentsql/metrics/available/10"))
            bi("/table_relation/save/10", graph)

            # Restoring the relation graph revises the source binding. Both
            # records must come from this revision so only the later table
            # revocation can invalidate the second card.
            total = bi(metric_url + "/ask", {**grouped_input, "question": "计算订单总金额"})
            regional = bi(grouped_url + "/ask", grouped_input)
            cards = [
                {"id": "1", "kind": "table", "title": "Total", "record_id": total["id"]},
                {"id": "2", "kind": "bar", "title": "By region", "record_id": regional["id"]},
            ]
            saved = bi("/agentsql/dashboards", {"name": "Sales", "cards": cards})
            assert saved["revision"] == 1 and saved["cards"] == cards and "results" not in saved
            dashboard_path = "/agentsql/dashboards/" + saved["id"]
            audits = {total["data"]["audit_id"], regional["data"]["audit_id"]}
            assert len(audits) == 2 and min(audits) > 0
            for _ in range(2):
                view = bi(dashboard_path)
                assert view["revision"] == saved["revision"] and view["cards"] == cards
                results = view["results"]
                assert set(results) == {"1", "2"}
                assert [Decimal(str(row["value"])) for row in results["1"]["data"]] == [Decimal("60")]
                assert sorted((row["dimension"], Decimal(str(row["value"]))) for row in results["2"]["data"]) == [
                    ("East", Decimal("80")), ("West", Decimal("20"))]
                for card in results.values():
                    assert card["audit_id"] > 0 and card["audit_id"] not in audits and not card["truncated"]
                    audits.add(card["audit_id"])
            print("PRIVATE_DASHBOARD_REFRESH=PASS cards=2 reads=2 fresh_audits=4", flush=True)

            encoded_regions = urlsafe_b64encode(b"metric-regions").decode().rstrip("=")
            req(gateway_base, "/api/v1/policies/metric-regions", auth=gw_auth, method="DELETE", expected=(200, 204),
                extra_headers={"If-Match": f'"policy-{encoded_regions}-r{region_policy["revision"]}"'})
            # Orders alone remain readable. Never return that first card as
            # a partial response after access to service_regions is removed.
            remaining = bi(f"/chat/record/{total['id']}/data")
            assert Decimal(str(remaining["data"][0]["value"])) == Decimal("60")
            assert remaining["audit_id"] > 0 and remaining["audit_id"] not in audits
            denied = json.loads(req(chat_base, "/api/v1" + dashboard_path, auth=auth, expected=403))
            assert denied == "Controlled query was not authorized or could not be audited"
            print("PRIVATE_DASHBOARD_PARTIAL_WITHDRAWAL=PASS orders_readable=true dashboard_http=403", flush=True)
            rejected = bi(grouped_url + "/ask", grouped_input, expected=(403, 404))
            assert isinstance(rejected, str) or isinstance(rejected, dict) and "sql" not in rejected and "data" not in rejected
            assert all(item["id"] != grouped["id"] for item in bi("/agentsql/metrics/available/10"))
            print("GROUPED_METRIC_RELATION_AND_PERMISSION_WITHDRAWAL=PASS", flush=True)
        encoded_policy = urlsafe_b64encode(b"metric-orders").decode().rstrip("=")
        etag = f'"policy-{encoded_policy}-r{policy["revision"]}"'
        req(gateway_base, "/api/v1/policies/metric-orders", auth=gw_auth, method="DELETE",
            expected=(200, 204), extra_headers={"If-Match": etag})
        blocked = bi(metric_url + "/ask", {"chat_id":chat_id,"question":"撤销后重新查询","version":1}, expected=(403, 404))
        assert isinstance(blocked, str) or isinstance(blocked, dict) and "sql" not in blocked and "data" not in blocked
        print("METRIC_SOURCE_PERMISSION_WITHDRAWAL=PASS", flush=True)

if __name__ == "__main__":
    execute()
