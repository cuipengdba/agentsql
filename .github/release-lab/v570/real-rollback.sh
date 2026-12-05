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
with sqlite3.connect('/var/lib/agentsql/agentsql.db') as c:
    c.execute("UPDATE tenants SET agent_access_mode='read_only', agent_access_revision=7 WHERE id='tenant_default'")
    c.execute('CREATE TABLE IF NOT EXISTS release_probe (marker TEXT NOT NULL)')
    c.execute('INSERT INTO release_probe(marker) VALUES (?)', ('v570-f64b138a-rollback',))
    assert c.execute('PRAGMA integrity_check').fetchone()[0] == 'ok'
PY
sha256sum /etc/agentsql/config.yaml /etc/agentsql/agentsql.env /etc/agentsql/install-state /etc/agentsql/chatbi.yaml /etc/agentsql/chatbi.env /etc/agentsql/chatbi-install-state /usr/local/bin/agentsql /usr/local/lib/agentsql/chatbi/agentsql /usr/local/lib/agentsql/chatbi/model/model.onnx /etc/systemd/system/agentsql-chatbi-assistant.service >/tmp/old-hashes

phase=install-fault
cat >/usr/local/bin/agentsql-v411-fault-once <<'SH'
#!/bin/sh
if [ ! -e /var/lib/agentsql/agentsql-v411-fault-fired ]; then
    touch /var/lib/agentsql/agentsql-v411-fault-fired
    echo INJECTED_FIRST_START_FAILURE >&2
    exit 73
fi
exit 0
SH
chmod 755 /usr/local/bin/agentsql-v411-fault-once
mkdir -p /etc/systemd/system/agentsql.service.d
cat >/etc/systemd/system/agentsql.service.d/90-v411-fault.conf <<'CONF'
[Service]
ExecStartPre=/usr/local/bin/agentsql-v411-fault-once
CONF
systemctl daemon-reload

phase=new-upgrade-expected-failure
if python3 /bundle/install-offline.py upgrade --trusted-public-key /trusted/key.json >/var/tmp/new-upgrade.log 2>&1; then
    echo 'upgrade unexpectedly succeeded despite injected startup failure' >&2
    exit 1
fi
test -f /var/lib/agentsql/agentsql-v411-fault-fired
grep -q INJECTED_FIRST_START_FAILURE /var/tmp/new-upgrade.log || journalctl -u agentsql.service --no-pager | grep -q INJECTED_FIRST_START_FAILURE

phase=rollback-state
systemctl is-active --quiet agentsql.service
systemctl is-active --quiet agentsql-chatbi.service
systemctl is-enabled --quiet agentsql.service
systemctl is-enabled --quiet agentsql-chatbi.service
curl -fsS http://127.0.0.1:7780/healthz | grep -q v5.6.0
curl -fsS http://127.0.0.1:8000/healthz | grep -q v5.6.0
grep -q '^SOFTWARE_VERSION=v5.6.0$' /etc/agentsql/install-state
test "$(cat /etc/agentsql/chatbi-install-state)" = v5.6.0
python3 - <<'PY'
import sqlite3
with sqlite3.connect('file:/var/lib/agentsql/agentsql.db?mode=ro', uri=True) as conn:
    assert conn.execute("SELECT agent_access_mode, agent_access_revision FROM tenants WHERE id='tenant_default'").fetchone() == ('read_only', 7)
print('V570_ROLLBACK_RESTORED_V500_METADATA_POLICY=PASS')
PY
test -f /etc/systemd/system/agentsql-chatbi-assistant.service
test "$(systemctl is-enabled agentsql-chatbi-assistant.service)" = disabled
sha256sum -c /tmp/old-hashes >/dev/null
python3 - <<'PY'
import sqlite3
with sqlite3.connect('/var/lib/agentsql/agentsql.db') as c:
    assert c.execute('SELECT count(*) FROM release_probe WHERE marker=?', ('v570-f64b138a-rollback',)).fetchone()[0] == 1
    assert c.execute('PRAGMA integrity_check').fetchone()[0] == 'ok'
PY
echo "V570_EXACT_HEAD_REAL_SYSTEMD_ROLLBACK=PASS arch=${arch} network=none"
