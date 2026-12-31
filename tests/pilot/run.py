"""Offline single-cluster pilot. Only disposable, private Docker resources."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import tarfile
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
HERE = ROOT / "tests/pilot"
OLD = "7cf9a75d153b442e966b1527d56c63ed12d8ea64"
sys.path.insert(0, str(ROOT / "deploy"))
from pilot_client import DOCKER, credential_input
ROLES = {"start": "oldreader", "denied": "oldreader", "app": "newreader", "probe": "newreader",
         "pack": "newreader", "finish": "newreader", "offline": "newreader", "fenced": "newreader",
         "seal": "recovery", "activate": "recovery", "retry": "recovery", "offline-recovery": "recovery"}


def need(ok, description):
    if not ok:
        raise RuntimeError(description)


def run(*cmd, data=None, cwd=ROOT, failure=None, env=None):
    result = subprocess.run(cmd, input=data, cwd=cwd, timeout=180, capture_output=True, env=env)
    if failure:
        need(result.returncode != 0 and failure.encode() in result.stderr, "expected " + failure)
        return b""
    if result.returncode:
        # pg_dump output and database credentials must never go to a log.
        detail = result.stderr.decode(errors="replace")
        detail = re.sub(r"[0-9a-f]{48,}", "[digest]", detail)
        raise RuntimeError(f"{cmd[0]} failed ({result.returncode}): {detail[:550]}")
    return result.stdout


def docker(*args, **kw):
    return run(*DOCKER, *args, **kw).decode().strip()


def sha(data):
    return hashlib.sha256(data).hexdigest()


def build(path, revision, stack):
    path.mkdir()
    archive = path.with_suffix(".tar")
    run("git", "archive", revision, "-o", archive)
    run("tar", "-xf", archive, "-C", path)
    client = path / "cmd/pilot"
    client.mkdir()
    old = revision == OLD
    for name in ("main.go", "flow.yaml", "legacy.go" if old else "current.go"):
        shutil.copyfile(HERE / "testdata" / name, client / name)
    result = {}
    for login in (["oldreader"] if old else ["newreader", "recovery"]):
        binary = path / "client"
        run("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X=main.login=" + login,
            "-o", binary, "./cmd/pilot", cwd=path,
            env=os.environ | dict(GOOS="linux", CGO_ENABLED="0", GOTOOLCHAIN="local",
                                  GOWORK="off", GOPROXY="off", GONOPROXY="none", GOENV="off"))
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w") as tar:
            for name, content in [("Dockerfile", b'FROM scratch\nCOPY client /client\nUSER 65534:65534\nENTRYPOINT ["/client"]\n'),
                                  ("client", binary.read_bytes())]:
                item = tarfile.TarInfo(name)
                item.mode, item.size = 0o555, len(content)
                tar.addfile(item, io.BytesIO(content))
        tag = "tessora-pilot-" + secrets.token_hex(12)
        docker("build", "--network=none", "--pull=false", "-q", "-t", tag, "-", data=buf.getvalue())
        stack.callback(docker, "image", "rm", tag)
        result[login] = docker("image", "inspect", "-f", "{{.Id}}", tag)
        print("image", login, result[login], "binary", sha(binary.read_bytes()), flush=True)
    return result


class Pilot:
    def __init__(self, stack, images, postgres):
        self.images, self.secrets = images, {}
        self.stack = stack
        self.net = docker("network", "create", "--internal", "pilot-" + secrets.token_hex(12))
        stack.callback(docker, "network", "rm", self.net)
        self.cid = docker("run", "-d", "--network", self.net, "--network-alias", "cell",
                          "--tmpfs=/var/lib/postgresql/data:rw,size=512m", "--log-driver=none",
                          "-e", "POSTGRES_PASSWORD", postgres,
                          env=os.environ | {"POSTGRES_PASSWORD": secrets.token_hex(24)})
        stack.callback(docker, "rm", "-fv", self.cid)
        for _ in range(80):
            if not subprocess.run([*DOCKER, "exec", self.cid, "pg_isready", "-U", "postgres",
                                   "-h", "127.0.0.1"], capture_output=True, timeout=10).returncode:
                break
            time.sleep(.25)
        else:
            raise RuntimeError("PostgreSQL unavailable")
        self.sql("CREATE DATABASE pilot TEMPLATE template0", db="postgres")

    def sql(self, s, user="postgres", db="pilot", failure=None):
        return docker("exec", "-i", self.cid, "psql", "-X", "-Aqt", "-v", "ON_ERROR_STOP=1",
                      "-v", "retiring=oldreader", "-v", "replacement=newreader", "-v", "owner=migration",
                      "-v", "ns=lab", "-v", "tenant=acme", "-U", user, "-d", db,
                      data=s.encode(), failure=failure)

    def restrict(self, db, allow):
        # Only logins on the allowlist may connect. Revocation is prospective.
        self.sql(f"REVOKE CONNECT ON DATABASE {db} FROM PUBLIC, newreader, recovery, migration",
                 db="postgres")
        for role in allow:
            self.sql(f"GRANT CONNECT ON DATABASE {db} TO {role}", db="postgres")
        actual = self.sql(f"SELECT rolname FROM pg_roles WHERE rolcanlogin AND NOT rolsuper "
                          f"AND has_database_privilege(oid,'{db}','CONNECT') ORDER BY 1", db="postgres")
        need(actual.splitlines() == sorted(allow), "unexpected effective CONNECT grants")
        need(self.sql(f"SELECT count(*) FROM pg_stat_activity WHERE datname='{db}' "
                      "AND backend_type='client backend'", db="postgres") == "0", "live client at handoff")

    def provision(self, role):
        secret = secrets.token_hex(24)
        self.sql(f"CREATE ROLE {role} LOGIN PASSWORD '{secret}' IN ROLE tessora_runtime")
        self.secrets[role] = secret

    def client(self, mode, db="pilot", image=None):
        cid = docker("create", "-i", "--network", self.net, "--user=65534:65534",
                     "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
                     "--log-driver=none", image or self.images[ROLES[mode]], mode, db)
        self.stack.callback(docker, "rm", "-fv", cid)
        return cid

    def deliver(self, cid, mode, db="pilot", seal=""):
        role = ROLES[mode]
        data = credential_input(cid, self.images[role], self.net, [mode, db], lambda: self.secrets[role])
        return data + ((seal + "\n").encode() if seal else b"")

    def execute(self, mode, db="pilot", seal=""):
        cid = self.client(mode, db)
        data = self.deliver(cid, mode, db, seal)
        return docker("start", "-ai", cid, data=data)

    def wait(self, label):
        for _ in range(100):
            pid = self.sql("SELECT pid FROM pg_stat_activity WHERE usename='oldreader' "
                           f"AND application_name='{label}' AND datname='pilot'")
            if pid.isdigit():
                return int(pid)
            time.sleep(.1)
        raise RuntimeError("missing live session " + label)

    def drain(self):
        guard = (self.current / "deploy/pilot-preflight.sql").read_text()
        cid = self.client("start")
        data = self.deliver(cid, "start")
        with ThreadPoolExecutor(1) as executor:
            proc = executor.submit(docker, "start", "-ai", cid, data=data)
            try:
                pid = self.wait("old_ready")
                self.sql(guard, "migration", failure="unsafe role transition")
                self.sql("ALTER ROLE oldreader NOLOGIN; NOTIFY cutover")
                need(self.wait("old_still_live") == pid, "session changed")
                need(self.execute("denied") == "denied", "old login still enabled")
                self.sql("REVOKE tessora_runtime FROM oldreader; NOTIFY cutover")
                need(self.wait("old_write_denied") == pid, "revoked session changed")
                self.sql(guard, "migration", failure="cell is not drained")
                need(self.sql(f"SELECT pg_terminate_backend(pid,5000) FROM pg_stat_activity "
                              f"WHERE pid={pid} AND usename='oldreader'") == "t", "termination")
                need(proc.result(timeout=15) == "terminated", "old client did not observe termination")
            finally:
                if not proc.done():
                    docker("stop", "-t", "2", cid)
        need(docker("inspect", "-f", "{{.State.Status}}", cid) == "exited", "old process alive")
        need(self.execute("denied") == "denied", "old login accepted after termination")
        need(self.sql("SELECT NOT rolcanlogin AND NOT pg_has_role(oid,'tessora_runtime','MEMBER') "
                      "AND NOT has_table_privilege(oid,'wf.runs','UPDATE') "
                      "FROM pg_roles WHERE rolname='oldreader'") == "t", "old writer still has access")
        self.sql(guard, "migration", failure="other logins can connect")
        self.sql("REVOKE CONNECT ON DATABASE pilot FROM PUBLIC; GRANT CONNECT ON DATABASE pilot TO migration")
        self.sql(guard, "migration")
        print("PASS NOLOGIN alone leaves original session alive, preflight rejects until drain", flush=True)
        print("PASS revoked live writer denied with 42501, terminated login stays blocked", flush=True)

    def rollout(self, base, current, steps):
        self.current = current
        self.sql((base / "design/kernel.sql").read_text())
        for path in steps[:12]:
            self.sql((base / "migrations" / path.name).read_text())
        self.sql("""
          CREATE ROLE migration LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEROLE NOCREATEDB;
          GRANT CREATE ON DATABASE pilot TO migration;
          ALTER SCHEMA wf OWNER TO migration;
          DO $$ DECLARE r record; BEGIN
           FOR r IN SELECT tablename FROM pg_tables WHERE schemaname='wf' LOOP
            EXECUTE format('ALTER TABLE wf.%I OWNER TO migration',r.tablename);
           END LOOP;
          END $$;
          INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit)
            VALUES ('acme','lab','pilot','https://fixture.invalid','pilot','admin','test');
        """)
        self.provision("oldreader")
        self.drain()
        need(self.sql("""SELECT count(*) FROM wf.runs r JOIN wf.children c ON
            (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.run_id) JOIN wf.tasks t ON
            (t.tenant,t.ns,t.run_id)=(c.tenant,c.ns,c.child_id)
            WHERE r.business_key='inflight' AND r.state='WAITING' AND t.state='QUEUED'""") == "1",
             "missing in-flight legacy work")
        release = self.release()
        # Ship the exact deployment entrypoint, including its relative imports.
        data = io.BytesIO()
        with tarfile.open(fileobj=data, mode="w") as tar:
            for path in [*steps[12:], current / "deploy/tenant-isolation.sql",
                         current / "deploy/pilot-preflight.sql", current / "deploy/pilot-upgrade.psql"]:
                tar.add(path, arcname=path.parent.name + "/" + path.name, recursive=False)
        docker("exec", "-i", self.cid, "tar", "-xf", "-", "-C", "/tmp", data=data.getvalue())
        upgrade = r"\i /tmp/deploy/pilot-upgrade.psql"
        self.sql(upgrade, "migration")
        self.sql(upgrade, "migration", failure="expected a verified 013 baseline")
        need(self.sql("""SELECT count(*) FROM pg_class c JOIN pg_policy p ON p.polrelid=c.oid
                         WHERE c.relnamespace='wf'::regnamespace
                         AND c.relname IN ('upgrade_job','upgrade_item','upgrade_log','upgrade_auto','upgrade_traffic','traffic_start')
                         AND c.relrowsecurity AND c.relforcerowsecurity
                         AND p.polname='login_scope' AND NOT p.polpermissive AND p.polcmd='*'""",
                      "migration") == "6", "upgrade isolation policies")
        need(self.sql("SET wf.tenant='acme'; SET wf.ns='lab'; SELECT count(*) FROM wf.runs",
                      "migration") == "0", "unmapped owner read application data")
        self.sql("SET wf.tenant='acme'; SET wf.ns='lab'; "
                 "INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES('acme','lab','test','owner','x')",
                 "migration", failure="row-level security")
        for role in ("newreader", "recovery"):
            self.provision(role)
            self.sql(f"GRANT CONNECT ON DATABASE pilot TO {role}")
            self.sql(f"INSERT INTO wf_security.binding VALUES ('{role}','{role}'::regrole,'acme','lab')",
                     "migration")
        self.sql("ALTER ROLE migration NOLOGIN")
        self.restrict("pilot", ["newreader", "recovery"])
        # Prove both dimensions of login isolation against populated controls.
        self.sql("CREATE DATABASE scopecheck TEMPLATE pilot", db="postgres")
        self.restrict("scopecheck", ["newreader"])
        self.sql("""INSERT INTO wf.quarantine(tenant,ns,source,id,digest)
                    VALUES ('acme','lab','pilot','control','x'),('acme','other','pilot','control','x'),
                    ('other','lab','pilot','control','x')""", db="scopecheck")
        need(self.execute("probe", "scopecheck") == "isolated", "scope check")
        self.sql("DROP DATABASE scopecheck", db="postgres")
        # Exact target arguments, same user and isolation. Only image ID differs.
        old = self.client("app", image=self.images["oldreader"])
        try:
            self.deliver(old, "app")
        except PermissionError as e:
            need(str(e) == "unapproved image", "unexpected credential failure")
        else:
            raise RuntimeError("old image got replacement secret")
        need(self.execute("denied") == "denied", "old reconnect")
        need(self.execute("app") == "ok", "app rollout")
        self.counts("pilot", 1, release)
        need(self.sql("SELECT count(*) FROM wf.pack_event") == "1", "pack changed during app rollout")
        print("PASS 014-038 migration login, upgrade isolation policies, scoped reads and writes, old workload excluded, app takeover", flush=True)
        need(self.execute("pack") == "ok", "pack rollback")
        self.counts("pilot", 2, release)
        need(self.sql("SELECT string_agg(action,',' ORDER BY revision) FROM wf.pack_event")
             == "adopt,stage,activate,stage,activate", "unexpected pack history")
        print("PASS same image and database, Pack 1.0 to 1.1 to 1.0, stale claims denied", flush=True)
        self.handoff(current, release)

    def release(self, db="pilot"):
        rows = self.sql("SELECT to_jsonb(r)::text FROM wf.releases r ORDER BY tenant,ns,id", db=db)
        need(bool(rows), "missing release")
        return sha(rows.encode())

    def counts(self, db, n, release):
        need(self.release(db) == release, "changed release")
        got = self.sql("""SELECT (SELECT count(*) FROM wf.runs WHERE state='COMPLETED' AND
                        business_key IN ('inflight','upgrade','rollback')),
                        (SELECT count(*) FROM wf.attempts WHERE disposition='success'),
                        (SELECT count(*) FROM wf.attempts),(SELECT count(*) FROM wf.outputs),
                        (SELECT count(*) FROM wf.runs WHERE business_key='forbidden')""", db=db)
        need(got == f"{n}|{n}|{n}|{n}|0", "root or result counts " + got)

    def history(self, db):
        return sha(self.sql("SELECT to_jsonb(h)::text FROM wf.history h ORDER BY tenant,ns,run_id,sequence",
                            db=db).encode())

    def handoff(self, current, release):
        self.sql("CREATE DATABASE tessora_witness TEMPLATE template0", db="postgres")
        self.restrict("tessora_witness", ["recovery"])
        self.sql((current / "deploy/recovery-witness.sql").read_text(), db="tessora_witness")
        seal = self.execute("seal")
        need(re.fullmatch("[0-9a-f]{64}", seal) and self.execute("seal") == seal, "non-repeatable seal")
        frozen = self.history("pilot")
        dump = run(*DOCKER, "exec", self.cid, "pg_dump", "-Fc", "-U", "postgres", "pilot")
        targets = ("east", "west")
        for db in targets:
            self.sql(f"CREATE DATABASE {db} TEMPLATE template0", db="postgres")
            self.restrict(db, [])
            run(*DOCKER, "exec", "-i", self.cid, "pg_restore", "-e", "-U", "postgres", "-d", db, data=dump)
            self.restrict(db, ["newreader", "recovery"])
            need(self.history(db) == frozen, "history changed on restore")
            self.counts(db, 2, release)
            need(self.execute("fenced", db) == "fenced", "premature writer")
        with ThreadPoolExecutor(2) as executor:
            responses = list(executor.map(lambda db: self.execute("activate", db, seal), targets))
        need(sorted(responses) == ["lost", "won"], "expected one activation")
        winner, loser = targets[responses.index("won")], targets[responses.index("lost")]
        need(self.sql("SELECT dbname FROM custody.activation", db="tessora_witness") == winner,
             "wrong witness")
        need(self.execute("retry", winner, seal) == "already", "lost receipt")
        for db in ("pilot", loser):
            need(self.execute("fenced", db) == "fenced", "stale writer")
            need(self.history(db) == frozen, "fenced history changed")
            self.counts(db, 2, release)
            self.restrict(db, [])
            need(self.execute("offline", db) == "offline", "loser still accepts runtime login")
            need(self.execute("offline-recovery", db) == "offline", "loser accepts recovery login")
        self.restrict(winner, ["newreader"])
        need(self.execute("offline-recovery", winner) == "offline", "winner accepts recovery login")
        need(self.execute("finish", winner) == "ok", "new writer")
        self.counts(winner, 3, release)
        need(self.history(winner) != frozen, "winner history did not advance")
        for db in ("pilot", loser):
            need(self.execute("offline", db) == "offline", "source or loser re-enabled runtime login")
            need(self.execute("offline-recovery", db) == "offline", "source or loser re-enabled recovery login")
            need(self.history(db) == frozen, "source or loser history changed after winner completion")
            self.counts(db, 2, release)
        witness = self.sql("SELECT count(*), min(dbname::text), min(digest) FROM custody.activation",
                           db="tessora_witness")
        need(witness == f"1|{winner}|{seal}", "witness drift after winner completion")
        print("PASS sealed dump, two restores, one witnessed writer, three completions, three outputs", flush=True)
        print("PASS post-handoff source and loser offline, histories unchanged, unique witness", flush=True)


def main():
    revision = run("git", "rev-parse", "HEAD").decode().strip()
    need(not run("git", "status", "--porcelain", "--untracked-files=all"), "clean checkout required")
    postgres = docker("image", "inspect", "-f", "{{.Id}}", "postgres:16-alpine")
    print("baseline", OLD, "candidate", revision, "postgres", postgres, flush=True)
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        base, current = Path(tmp) / "base", Path(tmp) / "current"
        images = build(base, OLD, stack) | build(current, revision, stack)
        need(len(set(images.values())) == 3, "duplicate image identity")
        steps = sorted((current / "migrations").glob("*.sql"))
        need([p.name[:4] for p in steps] == [f"{n:03d}_" for n in range(2, 39)], "migration inventory")
        need((base / "design/kernel.sql").read_bytes() == (current / "design/kernel.sql").read_bytes()
             and [p.name for p in sorted((base / "migrations").glob("*.sql"))] == [p.name for p in steps[:12]]
             and all((base / "migrations" / p.name).read_bytes() == p.read_bytes() for p in steps[:12]),
             "historical migration drift")
        for i in range(2):
            print("fresh cell", i+1, flush=True)
            with ExitStack() as resources:
                Pilot(resources, images, postgres).rollout(base, current, steps)
    need(revision == run("git", "rev-parse", "HEAD").decode().strip()
         and not run("git", "status", "--porcelain", "--untracked-files=all"), "checkout drift")
    print("PASS two clean pilot runs and cleanup")


if __name__ == "__main__":
    main()
