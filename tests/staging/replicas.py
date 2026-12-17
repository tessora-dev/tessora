"""Isolated data-plane failover checks, independent of Kubernetes scheduling."""

import contextlib
import json
import os
import secrets
import socket
import subprocess as sp
import tempfile
import time
from pathlib import Path

from drill import HERE, PG, credentials, run, streams, wait


def free_ports(count):
    with contextlib.ExitStack() as stack:
        ports = []
        for _ in range(count):
            sock = stack.enter_context(socket.socket())
            sock.bind(("127.0.0.1", 0))
            ports.append(sock.getsockname()[1])
        return ports


def election(tmp):
    credentials(tmp, [], mount=False)
    ports = free_ports(6)
    text = (
        (HERE / "nats.conf")
        .read_text()
        .replace("/identity/", tmp + "/")
        .replace("tls.crt", "broker.crt")
        .replace("tls.key", "broker.key")
    )
    for i in range(3):
        text = text.replace(f"js-{i}.peers.data.svc:6222", f"127.0.0.1:{ports[i + 3]}")
    procs = {}

    def cli(i, *args):
        cmd = [
            "nats",
            "--server=tls://127.0.0.1:" + str(ports[i]),
            "--tlsca=" + tmp + "/ca.crt",
            "--tlscert=" + tmp + "/bootstrap.crt",
            "--tlskey=" + tmp + "/bootstrap.key",
        ]
        return run(*cmd, *args) if args else cmd

    def launch(i):
        conf = Path(tmp) / f"js-{i}.conf"
        conf.write_text(
            text.replace("$POD_NAME", f"js-{i}")
            .replace("port: 4222", f"listen: 127.0.0.1:{ports[i]}")
            .replace("port: 6222", f"listen: 127.0.0.1:{ports[i + 3]}")
            .replace("/store", tmp + f"/store-{i}")
        )
        procs[i] = sp.Popen(["nats-server", "-c", str(conf), "-l", tmp + f"/{i}.log"])

    def info(i):
        try:
            return json.loads(cli(i, "stream", "info", "WORK", "-j"))
        except sp.CalledProcessError:
            return {}

    try:
        for i in range(3):
            launch(i)
        wait(
            "metadata elected",
            lambda: any(
                "metadata leader:" in p.read_text() for p in Path(tmp).glob("*.log")
            ),
            20,
        )
        streams(cli(0), tmp)
        marker = secrets.token_hex(10)
        cli(0, "request", "cmd.v1.acme.echo.pure", marker, "--raw")
        before = info(0)
        assert before["state"]["messages"] == 1
        leader = int(before["cluster"]["leader"][-1])
        peer = (leader + 1) % 3
        start = time.monotonic()
        procs[leader].kill()
        procs[leader].wait()

        def replaced():
            current = info(peer)
            name = current.get("cluster", {}).get("leader")
            if name and name != f"js-{leader}" and current["state"]["messages"] == 1:
                return name

        new = wait("WORK leader election", replaced, 35)
        print(
            "old",
            leader,
            "new",
            new,
            "seconds",
            round(time.monotonic() - start, 3),
            flush=True,
        )
        assert (
            cli(peer, "consumer", "next", "WORK", "work-acme-echo", "--ack", "--raw")
            == marker
        )
        launch(leader)

        def healthy():
            current = info(peer)
            others = current.get("cluster", {}).get("replicas", [])
            return (
                len(others) == 2
                and all(r.get("current") for r in others)
                and current["state"]["messages"] == 0
            )

        wait("replicas current, no pending messages", healthy, 40)
        print("PASS JetStream", marker)
    finally:
        for proc in procs.values():
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=10)


def promotion():
    active = []

    def start(network, *args):
        cid = sp.check_output(
            [
                "docker",
                "run",
                "--rm",
                "-d",
                "--network",
                network,
                "-e",
                "POSTGRES_PASSWORD",
                PG,
                *args,
            ],
            env={**os.environ, "POSTGRES_PASSWORD": secrets.token_hex(24)},
            text=True,
            timeout=100,
        ).strip()
        active.append(cid)
        return cid

    def exec_pg(cid, *args, data=None):
        return run("docker", "exec", "-i", "-u", "postgres", cid, *args, data=data)

    def query(cid, stmt):
        return exec_pg(
            cid,
            "psql",
            "-XqAt",
            "-v",
            "ON_ERROR_STOP=1",
            "-p",
            "5432" if cid == primary else "5433",
            data=stmt,
        )

    def stop(cid):
        run("docker", "stop", "-t", "15", cid)
        active.remove(cid)

    try:
        primary = start("none", "postgres", "-c", "wal_keep_size=64MB")

        def ready():
            try:
                return exec_pg(primary, "pg_isready", "-h", "127.0.0.1")
            except sp.CalledProcessError:
                return False

        wait("postgres ready", ready, 40)
        query(primary, Path("design/kernel.sql").read_text())
        # Share only the isolated loopback network. Keep data directories independent.
        standby = start("container:" + primary, "sleep", "600")
        exec_pg(
            standby,
            "pg_basebackup",
            "-h",
            "127.0.0.1",
            "-U",
            "postgres",
            "-D",
            "/tmp/db",
            "--checkpoint=fast",
            "-R",
        )
        exec_pg(
            standby,
            "pg_ctl",
            "-D",
            "/tmp/db",
            "-o",
            "-p 5433",
            "-l",
            "/tmp/recovery.log",
            "-w",
            "start",
        )
        marker = secrets.token_hex(10)
        query(
            primary,
            "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES('acme','staging','"
            + marker
            + "','notify.v1.acme.human','{}')",
        )
        lsn = query(primary, "SELECT pg_current_wal_flush_lsn()")
        wait(
            "replayed " + lsn,
            lambda: (
                query(
                    standby,
                    "SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='"
                    + lsn
                    + "'::pg_lsn",
                )
                == "t"
            ),
        )
        start_time = time.monotonic()
        stop(primary)
        assert query(standby, "SELECT pg_promote(true,20)") == "t"
        assert (
            query(standby, "SELECT id FROM wf.outbox WHERE published_at IS NULL")
            == marker
        )
        assert (
            query(
                standby,
                "UPDATE wf.outbox SET owner_id='drill' WHERE owner_id IS NULL RETURNING id",
            )
            == marker
        )
        print(
            "PASS fenced promotion",
            marker,
            "seconds",
            round(time.monotonic() - start_time, 3),
        )
    finally:
        for cid in reversed(active.copy()):
            stop(cid)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions required")
    with tempfile.TemporaryDirectory() as tmp:
        election(tmp)
    promotion()
