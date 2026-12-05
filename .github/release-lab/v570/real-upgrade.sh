#!/bin/sh
set -eu
phase=start
trap 'rc=$?; if [ "$rc" -ne 0 ]; then echo "FAILED_PHASE=$phase rc=$rc" >&2; journalctl -u agentsql.service -u agentsql-chatbi.service -u agentsql-chatbi-assistant.service -n 12 --no-pager >&2 || true; fi' EXIT
case "$(uname -m)" in x86_64) arch=amd64;; aarch64) arch=arm64;; *) echo unsupported >&2; exit 2;; esac

phase=old-verify
cp /candidate-ctl /var/tmp/agentsqlctl
chmod 755 /var/tmp/agentsqlctl
oldassets=$(readlink -f /oldassets)
case "$oldassets" in /oldassets|/offline/oldassets) ;; *) echo 'unexpected old asset directory' >&2; exit 2;; esac
/var/tmp/agentsqlctl release verify --directory "$oldassets" --public-key /trusted/key.json --version v5.6.0 >/var/tmp/old-verified.json
grep -q '"status":"verified"' /var/tmp/old-verified.json

phase=old-install
python3 /oldbundle/install-offline.py install --trusted-public-key /trusted/key.json --no-start >/var/tmp/old-install.log 2>&1 || { tail -n 20 /var/tmp/old-install.log >&2; exit 1; }
systemctl daemon-reload
systemctl enable agentsql.service agentsql-chatbi.service >/dev/null
systemctl start agentsql.service
old_ready=0
for i in $(seq 1 120); do
    if curl -fsS http://127.0.0.1:7780/readyz >/dev/null 2>&1; then old_ready=1; break; fi
    sleep 2
done
test "$old_ready" -eq 1
systemctl start agentsql-chatbi.service
chatbi_ready=0
for i in $(seq 1 120); do
    if curl -fsS http://127.0.0.1:8000/healthz >/dev/null 2>&1; then chatbi_ready=1; break; fi
    sleep 2
done
test "$chatbi_ready" -eq 1
systemctl is-active --quiet agentsql.service
systemctl is-active --quiet agentsql-chatbi.service
curl -fsS http://127.0.0.1:7780/healthz | grep -q v5.6.0
curl -fsS http://127.0.0.1:8000/healthz | grep -q v5.6.0
test -f /etc/systemd/system/agentsql-chatbi-assistant.service
test "$(systemctl is-enabled agentsql-chatbi-assistant.service)" = disabled

phase=old-marker
python3 - <<'PY'
import sqlite3
p='/var/lib/agentsql/agentsql.db'
with sqlite3.connect(p) as c:
    c.execute("UPDATE tenants SET agent_access_mode='read_only', agent_access_revision=7 WHERE id='tenant_default'")
    c.execute('CREATE TABLE IF NOT EXISTS release_probe (marker TEXT NOT NULL)')
    c.execute('INSERT INTO release_probe(marker) VALUES (?)', ('v570-f64b138a-upgrade',))
    assert c.execute('PRAGMA integrity_check').fetchone()[0] == 'ok'
PY

phase=new-upgrade
python3 /bundle/install-offline.py upgrade --trusted-public-key /trusted/key.json >/var/tmp/new-upgrade.log 2>&1 || { tail -n 25 /var/tmp/new-upgrade.log >&2; exit 1; }

phase=new-state
echo 'NEW_UPGRADE_RETURNED'
for unit in agentsql.service agentsql-chatbi.service; do
  ready=0
  for i in $(seq 1 120); do
    if systemctl is-active --quiet "$unit"; then ready=1; break; fi
    sleep 2
  done
  echo "SERVICE_READY unit=$unit ready=$ready"
  test "$ready" -eq 1
done
systemctl is-enabled --quiet agentsql.service
systemctl is-enabled --quiet agentsql-chatbi.service
test -f /etc/systemd/system/agentsql-chatbi-assistant.service
test "$(systemctl is-enabled agentsql-chatbi-assistant.service)" = disabled
systemctl enable --now agentsql-chatbi-assistant.service
systemctl is-active --quiet agentsql-chatbi-assistant.service
systemctl is-enabled --quiet agentsql-chatbi-assistant.service
ready=0
for attempt in $(seq 1 45); do
    if curl -fsS --max-time 2 http://127.0.0.1:8002/healthz 2>/dev/null | grep -q v5.7.0; then
        ready=1
        break
    fi
    sleep 2
done
test "$ready" -eq 1
test "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:8002/api/v1/agentsql/login)" = 404
curl -fsS http://127.0.0.1:7780/healthz | grep -q v5.7.0
curl -fsS http://127.0.0.1:8000/healthz | grep -q v5.7.0
grep -q '^SOFTWARE_VERSION=v5.7.0$' /etc/agentsql/install-state
test "$(cat /etc/agentsql/chatbi-install-state)" = v5.7.0
python3 - <<'PY'
import sqlite3
with sqlite3.connect('file:/var/lib/agentsql/agentsql.db?mode=ro', uri=True) as conn:
    assert conn.execute("SELECT agent_access_mode, agent_access_revision FROM tenants WHERE id='tenant_default'").fetchone() == ('read_only', 7)
print('V570_UPGRADED_TENANT_POLICY_PRESERVED=PASS')
PY
echo '716d380a65efde09842642540749bc0535b05f2c66737fea1106731b8b0d7ffb  /usr/local/lib/agentsql/chatbi/model/model.onnx' | sha256sum -c - >/dev/null
python3 - <<'PY'
import sqlite3
with sqlite3.connect('/var/lib/agentsql/agentsql.db') as c:
    assert c.execute('SELECT count(*) FROM release_probe WHERE marker=?', ('v570-f64b138a-upgrade',)).fetchone()[0] == 1
    assert c.execute('PRAGMA integrity_check').fetchone()[0] == 'ok'
PY
echo "V570_EXACT_HEAD_REAL_SYSTEMD_UPGRADE=PASS arch=${arch} network=none"
