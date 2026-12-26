"""SSH peer for hosts.py. stdout is a private protocol, never a log."""

import asyncio
import ipaddress
import json
import os
import socket
import sys
import tempfile
from pathlib import Path

from fixture import DOCKER, TAILNET, broker_config, run, send, serve
from ha_fixture import NATS, Cluster, certificate, eventually, require


def jet_config(auth, name, folder, port, routes):
    return (
        broker_config(auth["Control"], auth["Echo"])
        + f"""
server_name: {name}
cluster {{
 name: drill
 port: {port}
 no_advertise: true
 tls {{cert_file: "{folder}/cert", key_file: "{folder}/key", ca_file: "{folder}/roots", verify: true}}
 routes: {json.dumps(routes)}
}}
"""
    )


def closed(addr, port):
    with socket.socket() as s:
        s.settimeout(1)
        return s.connect_ex((addr, port)) != 0


def setup(c, job):
    certificate(c.addr)
    root = c.root
    (root / "roots").write_text(
        job["pem"] + job.get("voter_pem", "") + (root / "cert").read_text()
    )
    if job.get("partition"):
        c.primary_pg(job, "--label", "tessora.partition=" + job["nonce"])
        c.sql(
            "CREATE TABLE public.sentinel(id text primary key); GRANT INSERT ON public.sentinel TO runner"
        )
    else:
        c.primary_pg(job)
    (root / "js.conf").write_text(
        jet_config(c.auth, "js3", "/secure", 6222, ["nats://127.0.0.1:6222"])
    )
    mounts = [
        arg
        for f in ("js.conf", "key", "cert", "roots")
        for arg in ("-v", f"{root / f}:/secure/{f}:ro")
    ]
    client = c.launch(
        "js3",
        4222,
        "-p",
        "127.0.0.1::6222",
        "--tmpfs",
        "/data:rw,size=96m",
        *mounts,
        NATS,
        "-c",
        "/secure/js.conf",
    )
    bind = run(*DOCKER, "port", c.nodes["js3"], "6222")
    require(bind.startswith("127.0.0.1:"), "unsafe route")
    return [c.primary, client, int(bind.split(":")[1])]


async def exercise(c, job, peer):
    local = setup(c, job)
    servers = []
    try:
        for port in local:
            servers.append(
                await asyncio.start_server(
                    lambda reader, writer, p=port: serve(peer, p, reader, writer, 180),
                    c.addr,
                    0,
                )
            )
        ports = [s.sockets[0].getsockname()[1] for s in servers]
        identity = {
            "nonce": job["nonce"],
            "nodes": c.nodes,
            "system": c.sql("SELECT system_identifier FROM pg_control_system()"),
        }
        send(
            **identity,
            addr=c.addr,
            ports=ports,
            pem=(c.root / "cert").read_text(),
            password=c.password,
            replica=c.replica_secret,
            auth=c.auth,
        )

        async def expect(action):
            line = await asyncio.to_thread(sys.stdin.readline)
            require(line.strip() == action, "missing step " + action)

        await expect("sync")
        await asyncio.to_thread(c.synchronize)
        send(sync=True)
        await expect("fence")
        before = await asyncio.to_thread(c.snapshot)
        lsn = await asyncio.to_thread(c.sql, "SELECT pg_current_wal_flush_lsn()")
        await asyncio.to_thread(
            eventually,
            lambda: (
                c.sql(
                    f"SELECT count(*) FROM pg_stat_replication WHERE application_name='mirror' AND state='streaming' AND sync_state='sync' AND replay_lsn>='{lsn}'::pg_lsn"
                )
                == "1"
            ),
            "not caught up",
        )
        await asyncio.gather(*(asyncio.to_thread(c.stop, n) for n in c.nodes))
    finally:
        for server in servers:
            server.close()
            await server.wait_closed()
    eventually(
        lambda: (
            all(closed("127.0.0.1", p) for p in local)
            and all(closed(c.addr, p) for p in ports)
        ),
        "still listening",
    )
    send(**identity, stopped=True, lsn=lsn, before=before)


def main():
    os.umask(0o077)
    peer, _, addr, _ = os.environ["SSH_CONNECTION"].split()
    require(
        peer != addr
        and all(ipaddress.ip_address(ip) in TAILNET for ip in (peer, addr)),
        "tailnet only",
    )
    job = json.loads(sys.stdin.readline())
    with tempfile.TemporaryDirectory(
        prefix="tessora-split-", dir="/private/tmp"
    ) as folder:
        os.chdir(folder)
        c = Cluster(Path(folder), addr)
        run(*DOCKER, "network", "create", c.net)
        try:
            if job.get("partition"):
                from partition_peer import partition

                asyncio.run(partition(c, job, peer))
            else:
                asyncio.run(exercise(c, job, peer))
        finally:
            c.cleanup()
            os.chdir("/")
    send(clean=True)
