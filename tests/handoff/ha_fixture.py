"""Disposable physical replication and JetStream quorum on host B only."""

import asyncio
import base64
import hashlib
import ipaddress
import json
import os
import secrets
import subprocess as sp
import sys
import tempfile
import time
from pathlib import Path

from fixture import (
    DOCKER,
    PG,
    TAILNET,
    broker_config,
    provision,
    run,
    send,
    serve,
    sql_client,
)

NATS = "nats@sha256:c6beb2ccb1910ecaead46588e2f37422c2e3922c7a0cb1930234429579c8443e"
NODES = ("js1", "js2", "js3")


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def eventually(predicate, message, timeout=15):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if predicate():
            return
        time.sleep(0.15)
    raise RuntimeError(message)


class Cluster:
    def __init__(self, root, addr):
        self.root = root
        self.net = "tessora-ha-" + secrets.token_hex(8)
        self.nodes = {}
        self.addr = addr
        self.auth = {"Control": secrets.token_hex(32), "Echo": secrets.token_hex(32)}

    def launch(self, name, port, *args):
        cid = run(
            *DOCKER,
            "run",
            "--pull=never",
            "-d",
            "--network",
            self.net,
            "--network-alias",
            name,
            "--label",
            "tessora.drill=" + self.net,
            "-p",
            f"127.0.0.1::{port}",
            *args,
        )
        self.nodes[name] = cid
        bind = run(*DOCKER, "port", cid, str(port))
        require(bind.startswith("127.0.0.1:"), "non-loopback publication")
        return int(bind.split(":")[1])

    def stop(self, name):
        cid = self.nodes[name]
        run(*DOCKER, "kill", cid)
        require(
            run(*DOCKER, "inspect", "-f", "{{.State.Running}}", cid) == "false",
            "old authority still running",
        )

    def cleanup(self):
        try:
            if self.nodes:
                run(*DOCKER, "rm", "-f", "-v", *self.nodes.values())
        finally:
            run(*DOCKER, "network", "rm", self.net)

    def pg_options(self, upstream="primary", port=5432, replica=None):
        root = self.root
        (root / "admin").write_text(secrets.token_hex(32))
        secret = self.replica_secret = replica or secrets.token_hex(32)
        passfile = "upstream.pass" if replica else "pass"
        (root / passfile).write_text(f"{upstream}:{port}:replication:mirror:{secret}\n")
        (root / "hba").write_text(
            "local all postgres trust\nhostssl handoff runner all scram-sha-256\nhostssl replication mirror all scram-sha-256\n"
        )
        mounts = []
        for f in ("key", "cert", "admin", "hba", "pass"):
            src = passfile if f == "pass" else f
            mounts.extend(["-v", f"{root / src}:/fixture/{f}:ro"])
        opts = [
            "--tmpfs",
            "/var/lib/postgresql/data:rw,size=384m",
            "--tmpfs",
            "/tls:rw,size=1m",
            *mounts,
            "--entrypoint",
            "sh",
            "-e",
            "POSTGRES_PASSWORD_FILE=/fixture/admin",
            "-e",
            "POSTGRES_DB=handoff",
            PG,
            "-ec",
        ]
        copy = """cp /fixture/cert /fixture/key /fixture/hba /fixture/pass /tls/

        chown postgres:postgres /tls/*; chmod 600 /tls/*
        """
        start = """exec docker-entrypoint.sh postgres -c hba_file=/tls/hba -c ssl=on -c ssl_cert_file=/tls/cert -c ssl_key_file=/tls/key -c synchronous_commit=remote_apply"""
        return opts, copy, start

    def primary_pg(self, job, *labels):
        opts, copy, start = self.pg_options()
        self.primary = self.launch(
            "primary", 5432, *labels, *opts, copy + start + " -c cluster_name=original"
        )
        self.sql, _, self.password = provision(job, self.nodes["primary"])
        self.sql(
            f"CREATE ROLE mirror REPLICATION LOGIN PASSWORD '{self.replica_secret}';"
        )
        return opts, copy, start

    def postgres(self, job):
        opts, copy, start = self.primary_pg(job)
        clone = """chown postgres:postgres "$PGDATA"; chmod 700 "$PGDATA"
        su-exec postgres pg_basebackup --checkpoint=fast -D "$PGDATA" -R -X stream -w -d 'host=primary port=5432 application_name=mirror user=mirror sslmode=verify-full sslrootcert=/tls/cert passfile=/tls/pass'
        """
        self.standby = self.launch("mirror", 5432, *opts, copy + clone + start)
        self.synchronize()
        self.other = sql_client(self.nodes["mirror"])
        require(self.other("SELECT pg_is_in_recovery()") == "t", "not in recovery")

    def synchronize(self):
        eventually(
            lambda: (
                self.sql(
                    "SELECT count(*) FROM pg_stat_replication WHERE application_name='mirror' AND state='streaming'"
                )
                == "1"
            ),
            "no streaming standby",
            25,
        )
        self.sql(
            "ALTER SYSTEM SET synchronous_standby_names='mirror'; SELECT pg_reload_conf();"
        )
        eventually(
            lambda: (
                self.sql(
                    "SELECT count(*) FROM pg_stat_replication WHERE sync_state='sync' AND state='streaming'"
                )
                == "1"
            ),
            "standby not synchronous",
        )
        require(
            self.sql("SHOW synchronous_commit") == "remote_apply",
            "replication policy",
        )

    def promote(self):
        lsn = self.sql("SELECT pg_current_wal_flush_lsn()")
        eventually(
            lambda: (
                self.other(
                    f"SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='{lsn}'::pg_lsn"
                )
                == "t"
            ),
            "standby behind cutover",
        )
        self.stop("primary")
        require(
            self.other(
                f"SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='{lsn}'::pg_lsn"
            )
            == "t",
            "lost WAL",
        )
        require(self.other("SELECT pg_promote(true,10)") == "t", "promotion failed")
        self.sql = self.other
        require(
            self.sql(
                "SELECT NOT pg_is_in_recovery() AND NOT current_setting('transaction_read_only')::boolean"
            )
            == "t",
            "promotion read-only",
        )
        return lsn

    def jets(self):
        self.ports = {}
        for name in NODES:
            cfg = broker_config(self.auth["Control"], self.auth["Echo"])
            routes = ", ".join(
                f'"nats://{peer}:6222"' for peer in NODES if peer != name
            )
            cfg += f"""
server_name: {name}
cluster {{
 name: drill
 port: 6222
 no_advertise: true
 tls {{cert_file: "/secure/cert", key_file: "/secure/key", ca_file: "/secure/cert", verify: true}}
 routes: [{routes}]
}}
"""
            path = self.root / (name + ".conf")
            path.write_text(cfg)
            self.ports[name] = self.launch(
                name,
                4222,
                "--tmpfs",
                "/data:rw,size=96m",
                "-v",
                f"{path}:/secure/nats.conf:ro",
                "-v",
                f"{self.root}/cert:/secure/cert:ro",
                "-v",
                f"{self.root}/key:/secure/key:ro",
                NATS,
                "-c",
                "/secure/nats.conf",
            )

    def snapshot(self):
        return self.sql("""SELECT r.id,r.release_id,l.digest,c.id,t.id,t.dispatch_id,a.id,a.epoch,
          r.state,c.state,(SELECT count(*) FROM wf.attempts),
          (SELECT count(*) FROM wf.outputs),
          (SELECT count(*) FROM wf.history),
          (SELECT count(*) FROM wf.history WHERE event_type='TASK_SUCCEEDED'),
          (SELECT count(*) FROM wf.history WHERE event_type='TIMER_FIRED'),
          (SELECT count(*) FROM wf.history WHERE event_type='INCIDENT_OPENED'),
          (SELECT count(*) FROM wf.inbox i WHERE i.id=a.id AND i.disposition->>'Value'='true'),
          (SELECT count(*) FROM wf.outputs o WHERE o.task_id=t.id AND o.epoch=1 AND o.payload->>'text'='abc'),
          (a.expires_at>clock_timestamp()),(SELECT active FROM wf.pack_event ORDER BY revision DESC LIMIT 1)
          FROM wf.runs r JOIN wf.releases l ON (r.tenant,r.ns,r.release_id)=(l.tenant,l.ns,l.id)
          JOIN wf.children ch ON ch.run_id=r.id JOIN wf.runs c ON c.id=ch.child_id
          JOIN wf.tasks t ON t.run_id=c.id JOIN wf.attempts a ON a.task_id=t.id
          WHERE r.tenant='acme' AND r.ns='lab' AND r.business_key='handoff'""").split(
            "|"
        )

    def driver(self, phase, bus):
        # The standby negative control deliberately allows a read-only connection.
        # Every normal process uses the same ordered pair across promotion.
        address = f"host=127.0.0.1,127.0.0.1 port={self.standby},{self.primary} target_session_attrs=read-write"
        if phase == "ha-standby":
            address = f"host=127.0.0.1 port={self.standby} target_session_attrs=any"
        if phase == "ha-readonly":
            address = f"host=127.0.0.1 port={self.primary} target_session_attrs=any default_transaction_read_only=on"
        config = dict(
            self.auth,
            Phase=phase,
            Bus=f"tls://127.0.0.1:{bus}",
            DSN=f"{address} user=runner dbname=handoff password={self.password} sslmode=verify-full sslrootcert=cert application_name={phase}",
        )
        p = sp.run(
            ["./driver"],
            check=False,
            input=json.dumps(config).encode(),
            env={"TESSORA_HANDOFF": "ephemeral"},
            stdout=sp.PIPE,
            timeout=30,
        )
        require(p.returncode == 0, phase + " failed")
        return p.stdout.decode().strip()


async def read(stream, want):
    line = await asyncio.wait_for(stream.readline(), 40)
    require(line.decode().strip() == want, "unexpected coordinator phase")


async def race(c, bus):
    # Lock the child without changing it. B must reserve the inbox and
    # block on the child. A must block specifically behind B's reservation.
    gate = await asyncio.create_subprocess_exec(
        *DOCKER,
        "exec",
        "-i",
        c.nodes["mirror"],
        "psql",
        "-XqAt",
        "-v",
        "ON_ERROR_STOP=1",
        "-U",
        "postgres",
        "handoff",
        stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE,
    )
    try:
        gate.stdin.write(
            b"BEGIN; SET LOCAL idle_in_transaction_session_timeout='22s'; SELECT pg_backend_pid() FROM wf.runs WHERE state='RUNNING' FOR UPDATE;\n"
        )
        await gate.stdin.drain()
        pid = int(await asyncio.wait_for(gate.stdout.readline(), 5))
        task = asyncio.create_task(asyncio.to_thread(c.driver, "ha-b", bus))
        query = f"""SELECT pid FROM pg_stat_activity WHERE application_name='ha-b' AND wait_event_type='Lock'
                       AND query LIKE 'SELECT snapshot,%FOR UPDATE' AND {pid}=ANY(pg_blocking_pids(pid))"""

        def await_lock():
            eventually(lambda: c.sql(query).isdigit(), "B never locked inbox", 10)

        await asyncio.to_thread(await_lock)
        send(first="B")

        def contend():
            eventually(
                lambda: (
                    c.sql(f"""SELECT count(*) FROM pg_stat_activity WHERE application_name='ha-a'
                 AND wait_event_type='Lock' AND query LIKE 'INSERT INTO wf.inbox%'
                 AND ({query})=ANY(pg_blocking_pids(pid))""")
                    == "1"
                ),
                "no concurrent inbox wait",
                12,
            )

        await asyncio.to_thread(contend)
    finally:
        gate.stdin.close()
        require(await asyncio.wait_for(gate.wait(), 5) == 0, "gate transaction failed")
    require(await task == "ha-b acked 1", "first delivery not handled")


async def exercise(c, peer):
    stream = asyncio.StreamReader()
    await asyncio.get_running_loop().connect_read_pipe(
        lambda: asyncio.StreamReaderProtocol(stream), sys.stdin.buffer
    )
    ports = [c.primary, c.ports["js1"]]

    def listener(index):
        return asyncio.start_server(
            lambda r, w: serve(peer, ports[index], r, w), c.addr, 0
        )

    async with await listener(0) as pg, await listener(1) as js:
        send(
            addr=c.addr,
            port=pg.sockets[0].getsockname()[1],
            pem=(c.root / "cert").read_text(),
            password=c.password,
            broker=dict(c.auth, Bus=f"tls://{c.addr}:{js.sockets[0].getsockname()[1]}"),
            digest=hashlib.sha256((c.root / "driver").read_bytes()).hexdigest(),
            version=c.sql("SHOW server_version"),
        )
        await read(stream, "activate")
        before = c.snapshot()
        require(
            c.driver("ha-standby", ports[1]) == "read-only blocked", "standby admitted"
        )
        require(
            c.driver("ha-readonly", ports[1]) == "read-only blocked",
            "read-only primary session admitted",
        )
        expiry = c.sql("SELECT extract(epoch from expires_at) FROM wf.attempts")
        leader = c.driver("ha-activate", ports[1])
        require(leader in NODES, "unknown leader")
        active = c.snapshot()
        require(
            active[:-1] == before[:-1] and active[-1] == "maintenance@1.1.0",
            "activation mutated task",
        )
        started = time.monotonic()
        lsn = c.promote()
        ports[0] = c.standby
        c.stop(leader)
        ports[1] = next(v for k, v in c.ports.items() if k != leader)
        new = c.driver("ha-promoted", ports[1])
        require(
            new in NODES and new != leader and c.snapshot() == active,
            "failover lost state",
        )
        require(
            c.sql(
                f"SELECT expires_at > to_timestamp({expiry}) AND clock_timestamp() < to_timestamp({expiry}) FROM wf.attempts"
            )
            == "t",
            "late renewal or unchanged deadline",
        )
        send(
            old=leader,
            new=new,
            wal=lsn,
            seconds=round(time.monotonic() - started, 3),
            state=before,
        )
        await race(c, ports[1])
        await read(stream, "finish")
        applied = c.snapshot()
        require(
            c.sql(f"SELECT clock_timestamp() < to_timestamp({expiry})") == "t",
            "original lease would have expired",
        )
        require(c.driver("ha-finish", ports[1]) == "settled", "final ACK")
        send(applied=applied, done=c.snapshot())
        await read(stream, "stop")


def certificate(addr, role="handoff"):
    sp.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-days",
            "1",
            "-keyout",
            "key",
            "-out",
            "cert",
            "-subj",
            f"/CN={role}-{addr}",
            "-addext",
            f"subjectAltName=IP:127.0.0.1,IP:{addr},DNS:primary,DNS:js1,DNS:js2,DNS:js3",
        ],
        check=True,
        stderr=sp.DEVNULL,
        timeout=20,
    )


def main():
    peer, _, addr, _ = os.environ["SSH_CONNECTION"].split()
    require(
        peer != addr
        and all(ipaddress.ip_address(ip) in TAILNET for ip in (addr, peer)),
        "two tailnet peers required",
    )
    os.umask(0o077)
    job = json.loads(sys.stdin.buffer.readline())
    with tempfile.TemporaryDirectory(
        prefix="tessora-ha-", dir="/private/tmp"
    ) as folder:
        root = Path(folder)
        os.chdir(root)
        (root / "driver").write_bytes(base64.b64decode(job["binary"], validate=True))
        (root / "driver").chmod(0o700)
        certificate(addr)
        c = Cluster(root, addr)
        run(*DOCKER, "network", "create", c.net)
        try:
            c.postgres(job)
            c.jets()
            asyncio.run(exercise(c, peer))
        finally:
            c.cleanup()
            os.chdir("/")
    send(clean=True)
