"""Two-host data-plane failover. See README.md. Never connect to deployed services."""

import argparse
import contextlib
import hashlib
import ipaddress
import json
import os
import re
import secrets
import select
import shlex
import signal
import socket
import subprocess as sp
import tempfile
import time
from pathlib import Path

from fixture import DOCKER, TAILNET, run, sql_client
from ha_fixture import Cluster, certificate, eventually, require
from host_peer import jet_config
from run import HERE, ssh_args


def receive(proc, timeout=50):
    require(select.select([proc.stdout], [], [], timeout)[0], "phase timeout")
    data = proc.stdout.readline()
    require(data, "peer exited")
    return json.loads(data)


def tell(proc, msg):
    print(msg, file=proc.stdin, flush=True)


@contextlib.contextmanager
def pipe(args, *, group=False, **kwargs):
    with sp.Popen(
        args,
        stdin=sp.PIPE,
        stdout=sp.PIPE,
        text=True,
        start_new_session=group,
        **kwargs,
    ) as p:
        try:
            yield p
        finally:
            if group and p.returncode != 0:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(p.pid, signal.SIGKILL)
            p.stdin.close()
            try:
                p.wait(timeout=20)
            except sp.TimeoutExpired:
                p.kill()
                p.wait()


def remote(args):
    code = """import tempfile,sys
from pathlib import Path
with tempfile.TemporaryDirectory(prefix='tessora-code-',dir='/private/tmp') as folder:
    sys.path.insert(0,folder)
"""
    for f in ("fixture.py", "ha_fixture.py", "host_peer.py"):
        code += f"    Path(folder,{f!r}).write_text({(HERE / f).read_text()!r})\n"
    code += "    import host_peer\n    host_peer.main()\n"
    cmd = "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin; " + shlex.join(
        ["python3", "-I", "-u", "-c", code]
    )
    return [*ssh_args(args), "--", args.host, cmd]


def standby(c, info):
    opts, copy, start = c.pg_options()
    addr = ipaddress.ip_address(info["addr"])
    port = info["ports"][0]
    require(
        addr in TAILNET
        and all(type(p) is int and 0 < p < 65536 for p in info["ports"]),
        "invalid endpoint",
    )
    (c.root / "pass").write_text(
        f"{addr}:{port}:replication:mirror:{info['replica']}\n"
    )
    (c.root / "roots").write_text((c.root / "cert").read_text() + info["pem"])
    clone = """cp /fixture/roots /tls/roots
    chown postgres:postgres /tls/roots "$PGDATA"; chmod 700 "$PGDATA"
    su-exec postgres pg_basebackup --checkpoint=fast -D "$PGDATA" -R -X stream -w -d "$1"
    """
    conn = f"host={addr} port={port} application_name=mirror user=mirror sslmode=verify-full sslrootcert=/tls/roots passfile=/tls/pass connect_timeout=5"
    c.standby = c.launch(
        "mirror",
        5432,
        "-v",
        f"{c.root}/roots:/fixture/roots:ro",
        *opts,
        copy + clone + start + " -c cluster_name=survivor",
        "sh",
        conn,
    )
    cid = c.nodes["mirror"]
    c.sql = sql_client(cid)

    def started():
        if (
            sp.call(
                [*DOCKER, "exec", cid, "pg_isready", "-U", "postgres", "-d", "handoff"],
                stdout=sp.DEVNULL,
                stderr=sp.DEVNULL,
            )
            == 0
        ):
            return True
        if run(*DOCKER, "inspect", "-f", "{{.State.Running}}", cid) != "true":
            raise RuntimeError("standby bootstrap failed")
        return False

    eventually(started, "standby unavailable", 28)
    require(c.sql("SELECT pg_is_in_recovery()") == "t", "not standby")


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


@contextlib.contextmanager
def jets(c, info):
    remote = info["addr"]
    _, client, route = info["ports"]
    clients = [port(), port()]
    links = [port(), port()]
    nodes = []
    try:
        for i in range(2):
            name = f"js{i + 1}"
            routes = [f"nats://{remote}:{route}", f"nats://127.0.0.1:{links[1 - i]}"]
            cfg = jet_config(info["auth"], name, c.root, links[i], routes)
            cfg = cfg.replace("/secure/", str(c.root) + "/").replace(
                '"/data"', f'"{c.root}/{name}"'
            )
            cfg = cfg.replace(
                "port: 4222", f"host: 127.0.0.1\nport: {clients[i]}"
            ).replace("name: drill", "name: drill\n host: 127.0.0.1")
            path = c.root / (name + ".conf")
            path.write_text(cfg)
            nodes.append(
                sp.Popen(
                    ["nats-server", "-c", path], stdout=sp.DEVNULL, stderr=sp.DEVNULL
                )
            )
        time.sleep(1)
        require(all(p.poll() is None for p in nodes), "JetStream startup failed")
        yield (
            nodes,
            ",".join(
                [f"tls://{remote}:{client}", *(f"tls://127.0.0.1:{p}" for p in clients)]
            ),
        )
    finally:
        for p in nodes:
            if p.poll() is None:
                p.terminate()
            try:
                p.wait(timeout=5)
            except sp.TimeoutExpired:
                p.kill()
                p.wait()


def fence_ok(info, proof, system, replayed):
    return bool(
        proof.get("stopped") is True
        and proof.get("nodes") == info["nodes"]
        and set(info["nodes"]) == {"primary", "js3"}
        and proof.get("nonce") == info["nonce"]
        and proof.get("system") == info["system"] == system
        and re.fullmatch("[0-9A-F]+/[0-9A-F]+", proof.get("lsn", ""))
        and replayed
    )


def exercise(c, args, files):
    certificate("127.0.0.2")
    nonce = secrets.token_hex(16)
    with pipe(remote(args)) as peer:
        tell(
            peer,
            json.dumps(
                {
                    "nonce": nonce,
                    "pem": Path("cert").read_text(),
                    "schema": "\n".join(f.read_text() for f in files),
                }
            ),
        )
        info = receive(peer)
        require(info["nonce"] == nonce, "wrong peer")
        print("B primary and js3 online")
        standby(c, info)
        tell(peer, "sync")
        require(receive(peer) == {"sync": True}, "replication failed")
        system = c.sql("SELECT system_identifier FROM pg_control_system()")
        require(system == info["system"], "wrong cluster")
        print("A physical standby synchronously replaying B")
        with (
            jets(c, info) as (nodes, bus),
            pipe(
                ["./driver"], group=True, env={"TESSORA_HANDOFF": "ephemeral"}
            ) as driver,
        ):
            dsn = (
                f"host={info['addr']},127.0.0.1 port={info['ports'][0]},{c.standby} user=runner dbname=handoff "
                f"password={info['password']} target_session_attrs=read-write sslmode=verify-full sslrootcert=roots connect_timeout=2"
            )
            tell(
                driver, json.dumps(dict(info["auth"], Phase="hosts", Bus=bus, DSN=dsn))
            )
            first = receive(driver, 85)
            require(first["prepared"] == driver.pid, "driver identity")
            print("prepared", first)
            start = time.monotonic()
            tell(peer, "fence")
            proof = receive(peer)
            lsn = proof.get("lsn", "")
            require(fence_ok(info, proof, system, True), "missing fence")
            require(
                receive(peer) == {"clean": True} and peer.wait(timeout=10) == 0,
                "B cleanup failed",
            )
            tell(driver, "gap")
            require(
                receive(driver) == {"blocked": True}, "writable during promotion gap"
            )
            replayed = (
                c.sql(
                    f"SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='{lsn}'::pg_lsn"
                )
                == "t"
            )
            require(
                fence_ok(info, proof, system, replayed)
                and c.snapshot() == proof["before"],
                "standby state drift",
            )
            print(
                "B containers stopped, ports closed, standby refused writer connection, snapshot matched at",
                lsn,
            )
            require(c.sql("SELECT pg_promote(true,10)") == "t", "promotion failed")
            tell(driver, "promoted")
            after = receive(driver)
            require(after["recovered"] == driver.pid, "driver changed")
            print("recovered", after, "seconds", round(time.monotonic() - start, 3))
            snap = c.snapshot()
            require(snap[:8] == proof["before"][:8], "identity drift")
            print("state", snap[8:18])
            require(
                snap[8:18]
                == ["COMPLETED", "COMPLETED", "2", "2", "24", "2", "2", "0", "1", "1"],
                "unexpected history",
            )
            require(
                c.sql("""SELECT count(*) FROM wf.runs WHERE state='COMPLETED'""") == "4"
                and c.sql(
                    """SELECT count(DISTINCT task_id) FROM wf.outputs WHERE epoch=1 AND payload->>'text'='abc'"""
                )
                == "2",
                "missing completions",
            )
            nodes[1].kill()
            nodes[1].wait(timeout=5)
            tell(driver, "minority")
            require(
                receive(driver) == {"minority": True} and driver.wait(timeout=10) == 0,
                "minority ready",
            )
            print("minority has no readiness or publish acknowledgement")


def main():
    parser = argparse.ArgumentParser()
    for name in ("host", "identity", "hosts"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    files = [
        Path("design/kernel.sql").resolve(),
        *sorted(Path("migrations").resolve().glob("*.sql")),
    ]
    with tempfile.TemporaryDirectory(
        prefix="tessora-split-", dir="/private/tmp"
    ) as folder:
        root = Path(folder)
        sp.run(
            ["go", "build", "-trimpath", "-o", root / "driver", "./tests/handoff"],
            check=True,
        )
        os.chdir(root)
        print("local", run("nats-server", "-v"))
        print("driver", hashlib.sha256(Path("driver").read_bytes()).hexdigest())
        c = Cluster(root, "127.0.0.1")
        run(*DOCKER, "network", "create", c.net)
        try:
            exercise(c, args, files)
        finally:
            c.cleanup()
            os.chdir("/")
    print("PASS split data hosts, temporary services removed")


if __name__ == "__main__":
    main()
