"""Remote half of run.py. Own only this run's disposable PostgreSQL container."""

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

PG = "postgres@sha256:e7642ac3e515e24afb33f63eb6a21f3326e4c0ae6110129f5ef206ee48502c93"
DOCKER = ["docker", "--context", "orbstack"]
TAILNET = ipaddress.ip_network("100.64.0.0/10")


def run(*args, data=None, env=None):
    return sp.check_output(args, input=data, timeout=35, env=env).decode().strip()


def send(**fields):
    print(json.dumps(fields), flush=True)


# OrbStack publishes inside its VM. Keep its host port loopback-only and
# expose just this PostgreSQL TLS service to the initiating tailnet peer.
async def serve(peer, port, reader, writer):
    async def pump(src, dst):
        while chunk := await asyncio.wait_for(src.read(65536), 30):
            dst.write(chunk)
            await dst.drain()
        dst.close()

    try:
        if writer.get_extra_info("peername")[0] != peer:
            return
        db, sink = await asyncio.open_connection("127.0.0.1", port)
        try:
            await asyncio.gather(pump(reader, sink), pump(db, writer))
        finally:
            sink.close()
    except (TimeoutError, OSError):
        pass
    finally:
        writer.close()


def provision(job, cid):
    def sql(text):
        return run(
            *DOCKER,
            "exec",
            "-i",
            cid,
            "psql",
            "-XqAt",
            "-U",
            "postgres",
            "-d",
            "handoff",
            "-v",
            "ON_ERROR_STOP=1",
            data=text.encode(),
        )

    bind = run(*DOCKER, "port", cid, "5432")
    if not bind.startswith("127.0.0.1:"):
        raise RuntimeError("unexpected port publication")
    port = int(bind.split(":")[1])
    for _ in range(50):
        if (
            sp.call(
                [
                    *DOCKER,
                    "exec",
                    cid,
                    "pg_isready",
                    "-h",
                    "127.0.0.1",
                    "-U",
                    "runner",
                    "-d",
                    "handoff",
                ],
                stdout=sp.DEVNULL,
            )
            == 0
        ):
            break
        time.sleep(0.3)
    else:
        raise RuntimeError("database timeout")
    sql(job["schema"])
    # Generate a fresh isolated login. Do not include the password in argv.
    password = secrets.token_hex(32)
    sql(f"""CREATE ROLE runner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '{password}' IN ROLE tessora_runtime;
        INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit)
        VALUES ('acme','lab','pilot','https://fixture.invalid','pilot','admin','test');""")
    return sql, port, password


async def exercise(root, job, addr, peer, cid):
    sql, port, password = provision(job, cid)
    server = await asyncio.start_server(lambda r, w: serve(peer, port, r, w), addr, 0)
    async with server:
        send(
            addr=addr,
            port=server.sockets[0].getsockname()[1],
            pem=(root / "cert").read_text(),
            password=password,
            digest=hashlib.sha256((root / "driver").read_bytes()).hexdigest(),
            version=sql("SHOW server_version"),
        )
        stream = asyncio.StreamReader()
        await asyncio.get_running_loop().connect_read_pipe(
            lambda: asyncio.StreamReaderProtocol(stream), sys.stdin.buffer
        )
        while line := await asyncio.wait_for(stream.readline(), 65):
            phase = line.decode().strip()
            if phase == "stop":
                return
            report = ""
            if phase != "observe":
                cfg = {
                    "Phase": phase,
                    "DSN": f"host=127.0.0.1 port={port} user=runner dbname=handoff password={password} sslmode=verify-full sslrootcert=cert",
                }
                report = run(
                    "./driver",
                    data=json.dumps(cfg).encode(),
                    env={"TESSORA_HANDOFF": "ephemeral"},
                )
            state = sql("""SELECT r.id,r.release_id,l.digest,r.state,child.state,
             (SELECT count(*) FROM wf.runs),(SELECT count(*) FROM wf.attempts),
             (SELECT count(*) FROM wf.attempts WHERE disposition='success'),
             (SELECT count(*) FROM wf.timers WHERE NOT cancelled AND fired_at IS NULL),
             (SELECT count(*) FROM wf.timers WHERE NOT cancelled AND fired_at IS NOT NULL),
             (SELECT count(*) FROM wf.history WHERE run_id=child.id AND event_type='TASK_SUCCEEDED'),
             (SELECT count(*) FROM wf.history WHERE run_id=r.id AND event_type='TIMER_FIRED'),
             (SELECT count(*) FROM wf.history WHERE event_type='RUN_COMPLETED'),
             (SELECT count(*) FROM wf.history WHERE event_type='INCIDENT_OPENED'),
             (SELECT count(*) FROM wf.quarantine WHERE id='result-1'),
             (SELECT count(*) FROM wf.history),
             (SELECT string_agg(action,',' ORDER BY revision) FROM wf.pack_event),
             (SELECT active FROM wf.pack_event ORDER BY revision DESC LIMIT 1)
             FROM wf.runs r JOIN wf.releases l ON (r.tenant,r.ns,r.release_id)=(l.tenant,l.ns,l.id)
             JOIN wf.children c ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.run_id)
             JOIN wf.runs child ON (c.tenant,c.ns,c.child_id)=(child.tenant,child.ns,child.id)
             WHERE r.tenant='acme' AND r.ns='lab' AND r.business_key='handoff'""")
            send(report=report, state=state.split("|"))


def main():
    peer, _, addr, _ = os.environ["SSH_CONNECTION"].split()
    if peer == addr or any(
        ipaddress.ip_address(ip) not in TAILNET for ip in (addr, peer)
    ):
        raise SystemExit("two distinct private tailnet hosts required")
    os.umask(0o077)
    job = json.loads(sys.stdin.buffer.readline())
    with tempfile.TemporaryDirectory(prefix="tessora-", dir="/private/tmp") as folder:
        root = Path(folder)
        os.chdir(root)
        (root / "driver").write_bytes(base64.b64decode(job["binary"], validate=True))
        (root / "driver").chmod(0o700)
        (root / "hba").write_text(
            "local all postgres trust\nhostssl handoff runner all scram-sha-256\n"
        )
        (root / "admin").write_text(secrets.token_hex(32))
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
                "/CN=handoff",
                "-addext",
                f"subjectAltName=IP:127.0.0.1,IP:{addr}",
            ],
            check=True,
            stderr=sp.DEVNULL,
            timeout=20,
        )
        cid = run(
            *DOCKER,
            "run",
            "--pull=never",
            "--rm",
            "-d",
            "-p",
            "127.0.0.1::5432",
            "--tmpfs",
            "/var/lib/postgresql/data:rw,size=192m",
            "--tmpfs",
            "/tls:rw,size=1m",
            "-v",
            folder + ":/fixture:ro",
            "-e",
            "POSTGRES_PASSWORD_FILE=/fixture/admin",
            "-e",
            "POSTGRES_DB=handoff",
            "--entrypoint",
            "sh",
            PG,
            "-ec",
            """cp /fixture/key /fixture/cert /fixture/hba /tls/
                  chown postgres:postgres /tls/*
                  chmod 600 /tls/*
                  exec docker-entrypoint.sh postgres -c hba_file=/tls/hba -c ssl=on \
                  -c ssl_cert_file=/tls/cert -c ssl_key_file=/tls/key""",
        )
        try:
            asyncio.run(exercise(root, job, addr, peer, cid))
        finally:
            run(*DOCKER, "stop", "-t", "3", cid)
            os.chdir("/")
    send(clean=True)


if __name__ == "__main__":
    main()
