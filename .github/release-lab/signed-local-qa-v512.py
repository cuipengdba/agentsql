"""Exercise exact packaged backup rehearsal with actual migrated, split PostgreSQL databases."""
from contextlib import ExitStack
from hashlib import file_digest
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import tarfile
import tempfile
import time
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

VERSION = "v5.19.0"
TASK = Path(os.environ["RUNNER_TEMP"])
HTTP = build_opener(ProxyHandler({}))

def command(*args, env=None, data=None, timeout=120, check=True):
    result = subprocess.run(args, env=env, input=data, capture_output=True, timeout=timeout)
    if check and result.returncode:
        raise RuntimeError(f"Isolated {Path(args[0]).name} failed with exit code {result.returncode}")
    return result

def digest(path):
    with path.open("rb") as source:
        return file_digest(source,"sha256").hexdigest()

def wait(predicate, seconds=60):
    deadline = time.monotonic()+seconds
    while time.monotonic()<deadline:
        if predicate():
            return
        time.sleep(.5)
    raise RuntimeError("Isolated service was not ready")

def api(origin, path, token=None, body=None):
    headers = {"Content-Type":"application/json"}
    if token:
        headers["Authorization"] = "Bearer "+token
    with HTTP.open(Request(origin+path, data=None if body is None else json.dumps(body).encode(), headers=headers), timeout=8) as response:
        payload = json.load(response)
    return payload.get("data",payload)

def run():
    archive = Path(os.environ["AGENTSQL_QA_NATIVE_ARCHIVE"])
    print("PACKAGED_NATIVE_SHA256="+digest(archive),flush=True)
    with ExitStack() as stack:
        root=Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="agentsql-restore-live-",dir=TASK)))
        with tarfile.open(archive,"r:gz") as source:
            source.extractall(root,filter="data")
        binary=root/f"agentsql-{VERSION}-linux-amd64"
        ctl=str(binary/"agentsqlctl")

        command("docker","pull","--quiet","postgres:16")
        image=command("docker","image","inspect","--format","{{index .RepoDigests 0}}","postgres:16").stdout.decode().strip()
        pinned="postgres:16@"+image.rsplit("@",1)[1]
        assert pinned.startswith("postgres:16@sha256:") and len(pinned.rsplit(":",1)[1])==64
        label="v519-source-"+secrets.token_hex(6)
        password=secrets.token_hex(24)
        pg_env={**os.environ,"POSTGRES_PASSWORD":password}
        command("docker","run","-d","--pull","never","--name",label,"-p","127.0.0.1::5432",
                "--tmpfs","/var/lib/postgresql/data:rw,size=256m","-e","POSTGRES_PASSWORD","postgres:16",env=pg_env)
        stack.callback(command,"docker","rm","-f","-v",label,check=False)
        wait(lambda:command("docker","exec",label,"pg_isready","-h","127.0.0.1",check=False).returncode==0)
        for role in ("metadata_store","audit_store"):
            command("docker","exec",label,"createdb","-U","postgres",role)
        address=command("docker","port",label,"5432/tcp").stdout.decode().strip()
        assert address.startswith("127.0.0.1:") and address.count(":")==1
        with socket.socket() as listener:
            listener.bind(("127.0.0.1",0))
            endpoint=f"127.0.0.1:{listener.getsockname()[1]}"
        user="rehearsal-owner"
        admin_password=secrets.token_hex(24)
        env={**os.environ,"AGENTSQL_SECRET":secrets.token_hex(16),
             "AGENTSQL_ADMIN_USER":user,"AGENTSQL_ADMIN_PASSWORD":admin_password,
             "LD_LIBRARY_PATH":f"{binary}/lib/yashandb:{binary}/lib",
             "AGENTSQL_STORE_METADATA_DSN":f"postgres://postgres:{password}@{address}/metadata_store?sslmode=disable",
             "AGENTSQL_STORE_AUDIT_DSN":f"postgres://postgres:{password}@{address}/audit_store?sslmode=disable"}
        config=root/"gateway.yaml"
        config.write_text(f"""server:
  http_listen: "{endpoint}"
  console_enabled: true
store:
  metadata:
    driver: postgres
  audit:
    separate: true
    driver: postgres
  auto_migrate: false
defaults:
  statement_timeout_ms: 15000
  row_limit: 25
  max_conns_per_datasource: 5
  qps_per_agent: 60
theme:
  default: dark
""")
        result=command(ctl,"migrate","--config",str(config),env=env,check=False)
        if result.returncode:
            error = result.stderr.decode(errors="replace")
            for secret in (password,admin_password,env["AGENTSQL_SECRET"],env["AGENTSQL_STORE_METADATA_DSN"],env["AGENTSQL_STORE_AUDIT_DSN"]):
                error=error.replace(secret,"[synthetic redaction]")
            raise RuntimeError("Exact migration rejected the isolated fixture: "+error[:500])
        assert b"metadata migration driver=postgres" in result.stdout and b"audit migration driver=postgres" in result.stdout
        work=stack.enter_context((root/"isolated-gateway.log").open("wb"))
        gateway=subprocess.Popen([str(binary/"agentsql"),"serve","--config",str(config)],env=env,stdout=work,stderr=work)
        def stop():
            if gateway.poll() is None:
                gateway.terminate()
                try:
                    gateway.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    gateway.kill()
                    gateway.wait(timeout=10)
        stack.callback(stop)

        origin="http://"+endpoint
        def ready():
            try:
                return api(origin,"/readyz")["status"]=="ready"
            except OSError:
                return False

        wait(ready)
        assert api(origin,"/healthz")["version"]==VERSION
        admin=api(origin,"/api/v1/auth/login",body={"username":user,"password":admin_password})["token"]
        agent=api(origin,"/api/v1/agents",admin,{"id":"backup-fixture-reader","name":"Backup fixture","level":"readonly"})
        api(origin,"/api/v1/datasources",admin,{"id":"backup-fixture-pg","name":"Isolated fixture database",
            "db_type":"postgres","host":"127.0.0.1","port":int(address.split(":")[1]),"database":"postgres",
            "username":"postgres","password":password,"tls_mode":"disable","stmt_timeout_ms":3000})
        api(origin,"/api/v1/policies",admin,{"id":"backup-fixture-policy","agent_id":agent["id"],
            "datasource_id":"backup-fixture-pg","object_type":"table","object_name":"public.synthetic_fixture",
            "action":"allow"})
        stop()

        def query(database, sql):
            return command("docker","exec",label,"psql","-X","-U","postgres","-d",database,"-qAt","-v","ON_ERROR_STOP=1",
                           "-c",sql).stdout.decode().strip()
        workspace="tenant_default"
        assert query("metadata_store","SELECT count(*) FROM agents WHERE id='backup-fixture-reader' AND tenant_id='tenant_default'")=="1"
        meta=json.loads(query("metadata_store","""SELECT json_build_object(
            'agents',(SELECT COUNT(*) FROM agents WHERE tenant_id='tenant_default'),
            'active_agents',(SELECT COUNT(*) FROM agents WHERE tenant_id='tenant_default' AND status='active'
                             AND to_jsonb(agents)->>'credential_revoked_at' IS NULL),
            'policies',(SELECT COUNT(*) FROM policies WHERE tenant_id='tenant_default'))"""))
        aud=json.loads(query("audit_store","""SELECT json_build_object('audit_events', COUNT(*),'last_audit_id',coalesce(max(id),0))
            FROM audit_logs WHERE tenant_id='tenant_default'"""))
        assert min(meta.values())>0 and min(aud.values())>0
        pair={"schema":"agentsql.postgres-backup-pair/v1","pair_id":"v519-native-coordinated","agentsql_version":VERSION,
              "workspace":workspace,"postgres_major":16,"attestation":{**meta,**aud}}
        for role in ("metadata","audit"):
            path=root/(role+".dump")
            with path.open("wb") as sink:
                result=subprocess.run(["docker","exec",label,"pg_dump","-U","postgres","-Fc",role+"_store"],stdout=sink,
                                      stderr=subprocess.PIPE,timeout=30)
            assert result.returncode==0
            pair[role]={"name":path.name,"bytes":path.stat().st_size,"sha256":digest(path),
                        "migration":int(query(role+"_store","SELECT max(version) FROM schema_migrations"))}
        seed=secrets.token_bytes(32)
        secret_path=root/"private-seed.hex"
        secret_path.write_text(seed.hex())
        secret_path.chmod(0o600)
        der=bytes.fromhex("302e020100300506032b657004220420")+seed
        public=command("openssl","pkey","-inform","DER","-pubout","-outform","DER",data=der).stdout
        assert public.startswith(bytes.fromhex("302a300506032b6570032100")) and len(public)==44
        public_key=root/"public.hex"
        public_key.write_text(public[-32:].hex())
        manifest=root/"pair.json"
        scratch=root/"restore-scratch"
        scratch.mkdir(mode=0o700)
        signature=root/"pair.sig"
        def sign(payload):
            nonlocal signature
            signature=root/("pair-"+secrets.token_hex(6)+".sig")
            manifest.write_text(json.dumps(payload))
            command(ctl,"doctor","backup-pair-sign","--manifest",str(manifest),"--private-seed-file",str(secret_path),
                    "--signature",str(signature),env=env)
        def rehearsal(*args):
            process=command(ctl,"doctor","restore-rehearsal","--manifest",str(manifest),"--signature",str(signature),
                            "--public-key-file",str(public_key),*args,env=env,timeout=240,check=False)
            report=json.loads(process.stdout)
            print(json.dumps(report),flush=True)
            return process.returncode,report
        def active_restore_targets():
            listing=command("docker","ps","-aq","--filter","label=com.agentsql.restore-rehearsal=true").stdout
            return sorted(listing.split())
        before=active_restore_targets()
        sign(pair)
        rc, checked=rehearsal("--verify-only")
        assert rc==0 and checked["verified_pair"] and not checked["restored"]
        options=("--isolated-fixture","--postgres-image",pinned,"--scratch-dir",str(scratch))
        rc, restored=rehearsal(*options)
        assert rc==0 and restored["restored"] and restored["verified_pair"] and restored["isolated_target_removed"]
        assert active_restore_targets()==before and not list(scratch.iterdir())
        # A signed but inaccurate boundary is rejected after actual restore and the target is removed.
        sign({**pair,"attestation":{**pair["attestation"],"policies":pair["attestation"]["policies"]+1}})
        rc, wrong=rehearsal(*options)
        assert rc!=0 and wrong["stage"]=="attestation" and not wrong["restored"] and wrong["isolated_target_removed"]
        assert active_restore_targets()==before and not list(scratch.iterdir())
        manifest.write_text(json.dumps(pair))
        rc, tampered=rehearsal(*options)
        assert rc!=0 and tampered["stage"]=="signature" and active_restore_targets()==before
        print("V5190_REAL_RESTORE=PASS migrated_split=true active_agents=true policy=true audit_head=true wrong_pair_blocked=true cleanup=true",flush=True)

if __name__=="__main__":
    run()
