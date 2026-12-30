#!/usr/bin/env bash
set -euo pipefail

# This fixture uses the same official multi-architecture image on every run.
image='mysql:8.4.13@sha256:dda33f32f0a2dce4cdbf3ffc3ea4db2a99d8f3fa4f22ad41986995f5b9fa46e5'
name="agentsql-mysql-join-$$"
export MYSQL_ROOT_PASSWORD=$(openssl rand -hex 16)
export AGENTSQL_TEST_MYSQL_READER_PASSWORD=$(openssl rand -hex 16)
export AGENTSQL_TEST_MYSQL_IDENTITY_PASSWORD=$(openssl rand -hex 16)
fixture=$(docker run -d --rm --name "$name" \
  -e MYSQL_ROOT_PASSWORD \
  --publish 127.0.0.1:3306:3306 "$image" --lower-case-table-names=0)
trap 'docker rm -f "$fixture" >/dev/null 2>&1 || true' EXIT

server_version=''
for attempt in $(seq 1 90); do
  if server_version=$(docker exec "$fixture" sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --protocol=tcp -h 127.0.0.1 -u root -Nse "SELECT VERSION()"' 2>/dev/null); then
    break
  fi
  sleep 2
done
if [[ "$server_version" != '8.4.13' ]]; then
  docker logs --tail 25 "$fixture" >&2
  echo 'The pinned MySQL 8.4.13 fixture did not become ready' >&2
  exit 1
fi

docker exec -i "$fixture" sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -u root' <<SQL
CREATE DATABASE app;
CREATE TABLE app.scope_orders(order_id BIGINT PRIMARY KEY, tenant_code VARCHAR(32) NOT NULL, owner_id VARCHAR(32) NOT NULL,
  region VARCHAR(32) NOT NULL, status VARCHAR(16) NOT NULL, private_note VARCHAR(32) NOT NULL, unsafe_code DECIMAL(8,2) DEFAULT 1.25)
  ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
INSERT INTO app.scope_orders(order_id,tenant_code,owner_id,region,status,private_note) VALUES
(101,'ACME','E101','EAST','paid','HIDDEN_NOTE'),(102,'ACME','E102','WEST','paid','HIDDEN_NOTE'),
(103,'ACME','E103','EAST','shipped','HIDDEN_NOTE'),(104,'ACME','E101','EAST','pending','HIDDEN_NOTE'),
(105,'OTHER','E101','EAST','paid','HIDDEN_NOTE'),(106,'ACME','E102','WEST','shipped','HIDDEN_NOTE'),
(107,'acme','E101','EAST','paid','HIDDEN_NOTE'),(108,'ACME','e101','east','paid','HIDDEN_NOTE'),
(109,'ACME','E101 ','EAST ','paid','HIDDEN_NOTE');
CREATE TABLE app.agentsql_access_fixture(fixture_order_id BIGINT PRIMARY KEY, status VARCHAR(16) NOT NULL) ENGINE=InnoDB;
INSERT INTO app.agentsql_access_fixture(fixture_order_id,status) SELECT order_id,status FROM app.scope_orders;
CREATE TABLE app.customers(id BIGINT PRIMARY KEY, phone VARCHAR(24) NOT NULL) ENGINE=InnoDB;
CREATE TABLE app.orders(id BIGINT PRIMARY KEY, customer_id BIGINT NOT NULL) ENGINE=InnoDB;
INSERT INTO app.customers VALUES (1,'13800005678'),(2,'13800009876');
INSERT INTO app.orders VALUES (101,1),(102,2);
CREATE USER 'reader'@'%' IDENTIFIED BY '$AGENTSQL_TEST_MYSQL_READER_PASSWORD';
CREATE USER 'identity'@'%' IDENTIFIED BY '$AGENTSQL_TEST_MYSQL_IDENTITY_PASSWORD';
GRANT SELECT ON app.* TO 'reader'@'%';
GRANT PROCESS ON *.* TO 'identity'@'%';
SQL

printf 'MySQL community fixture %s\n' "$server_version"
AGENTSQL_MYSQL_IDENTITY_E2E=1 AGENTSQL_MYSQL_JOIN_E2E=1 AGENTSQL_TEST_MYSQL_FIXTURE_NAME="$name" \
  go test -v ./internal/mcpserver -run '^TestMySQLColumnMCPRealServer$' -count=1 -timeout 4m

scope_log=$(mktemp)
trap 'rm -f "$scope_log"; docker rm -f "$fixture" >/dev/null 2>&1 || true' EXIT
AGENTSQL_MYSQL_SCOPE_E2E=1 go test -v ./internal/adminapi -run '^(TestMySQLMCPScopeRealServer|TestCASBridgeMySQLRealServer)$' -count=1 -timeout 6m | tee "$scope_log"
grep -q '^--- PASS: TestMySQLMCPScopeRealServer ' "$scope_log"
grep -q '^--- PASS: TestCASBridgeMySQLRealServer ' "$scope_log"
