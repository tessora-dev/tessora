"""A separately supervised js2. Receives broker credentials only, no database login."""

import asyncio
import ipaddress
import json
import os
import sys
import tempfile
from pathlib import Path

from fixture import DOCKER, TAILNET, run, send, serve
from ha_fixture import NATS, Cluster, certificate, require
from host_peer import jet_config


def launch(c, name, auth, routes):
    cfg = name + ".conf"
    (c.root / cfg).write_text(jet_config(auth, name, "/secure", 6222, routes))
    mounts = [
        arg
        for f in ("cert", "key", "roots", cfg)
        for arg in ("-v", f"{c.root / f}:/secure/{f}:ro")
    ]
    client = c.launch(
        name,
        4222,
        "-p",
        "127.0.0.1::6222",
        "--tmpfs",
        "/data:rw,size=96m",
        *mounts,
        NATS,
        "-c",
        "/secure/" + cfg,
    )
    bind = run(*DOCKER, "port", c.nodes[name], "6222")
    require(bind.startswith("127.0.0.1:"), "unsafe route")
    return client, int(bind.split(":")[1])


async def voter(c, peer):
    certificate(c.addr, "js2")
    send(addr=c.addr, pem=Path("cert").read_text())
    job = json.loads(sys.stdin.readline())
    Path("roots").write_text(job["pem"] + Path("cert").read_text())
    ports = launch(c, "js2", job["auth"], [job["route"]])
    servers = []
    try:
        for port in ports:
            servers.append(
                await asyncio.start_server(
                    lambda r, w, p=port: serve(peer, p, r, w, 240), c.addr, 0
                )
            )
        client, route = [s.sockets[0].getsockname()[1] for s in servers]
        send(client=client, route=route)
        require(
            (await asyncio.to_thread(sys.stdin.readline)).strip() == "stop",
            "controller interrupted",
        )
    finally:
        for s in servers:
            s.close()


def main(local=False):
    if local:
        addr = peer = run("tailscale", "ip", "-4")
    else:
        peer, _, addr, _ = os.environ["SSH_CONNECTION"].split()
        require(
            addr != peer and sys.platform == "linux", "distinct Linux host required"
        )
        DOCKER[2] = "default"
    require(
        all(ipaddress.ip_address(ip) in TAILNET for ip in (addr, peer)), "tailnet only"
    )
    os.umask(0o077)
    with tempfile.TemporaryDirectory(
        prefix="tessora-voter-", dir="/private/tmp" if local else "/tmp"
    ) as folder:
        os.chdir(folder)
        c = Cluster(Path(folder), addr)
        run(*DOCKER, "network", "create", c.net)
        try:
            asyncio.run(voter(c, peer))
        finally:
            c.cleanup()
            os.chdir("/")
    send(clean=True)


if __name__ == "__main__":
    main(local=True)
