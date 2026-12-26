"""Controller for a split data plane with an independent Docker fence."""

import asyncio
import contextlib
import ipaddress
import json
import re
import secrets
import shlex
import sys
import time
from pathlib import Path

from fixture import TAILNET, run, serve
from ha_fixture import NATS, certificate, eventually, require
from hosts import pipe, receive, remote, tell
from partition_peer import inventory, marker, standby, sync_wait
from run import HERE, ssh_args
from voter_peer import launch


@contextlib.contextmanager
def voters(c, info, third, extra):
    remote_addr = info["addr"]
    _, client, route = info["ports"]
    addr = extra["addr"]
    roots = c.root / "roots"
    tell(
        third,
        json.dumps(
            {
                "auth": info["auth"],
                "pem": roots.read_text(),
                "route": f"nats://{remote_addr}:{info['third_route']}",
            }
        ),
    )
    routes = receive(third)
    (c.root / "pg-roots").write_text(roots.read_text())
    roots.write_text(roots.read_text() + extra["pem"])
    home, _ = launch(
        c,
        "js1",
        info["auth"],
        [f"nats://{remote_addr}:{route}", f"nats://{addr}:{routes['route']}"],
    )
    time.sleep(3)
    print("three voters", NATS)
    yield f"tls://{remote_addr}:{client},tls://127.0.0.1:{home},tls://{addr}:{routes['client']}"
    tell(third, "stop")
    require(
        receive(third) == {"clean": True} and third.wait(timeout=12) == 0,
        "voter cleanup",
    )


def manage(args, target):
    source = (HERE / "host_fence.py").read_text()
    cmd = "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin; " + shlex.join(
        ["python3", "-I", "-c", source]
    )
    return json.loads(
        run(*ssh_args(args), "--", args.host, cmd, data=json.dumps(target).encode())
    )


def position(value):
    require(re.fullmatch("[A-F0-9]{1,8}/[A-F0-9]{1,8}", value), "invalid WAL position")
    hi, lo = value.split("/")
    return int(hi, 16) << 32 | int(lo, 16)


def eligible(target, receipt, majority, wal, replayed, branch):
    return bool(
        receipt == {**target, "removed": True, "exit": 137}
        and receipt["removed"] is True
        and majority == {"majority": True}
        and majority["majority"] is True
        and position(wal) <= position(replayed) < position(branch)
    )


def promote(c, peer, driver, args, info, nonce):
    tell(peer, "cut")
    fork = receive(peer)
    require(fork["waiting"] is True, "no SyncRep evidence")
    require(fork["dropped"] > 0, "no one-way cut")
    print(
        "one-way PostgreSQL stall with reverse heartbeat, discarded bytes",
        fork["dropped"],
    )
    tell(driver, "gap")
    majority = receive(driver)
    require(majority == {"majority": True}, "quorum not established")
    print(
        "partition: live minority without ACK, majority ACK, three old commits blocked"
    )
    target = {
        "nonce": nonce,
        "primary": info["nodes"]["primary"],
        "network": info["network"],
    }
    receipt = manage(args, target)
    tell(driver, "fenced")
    require(receive(driver) == {"blocked": True}, "missing read-only interval")
    replay = c.sql("""SELECT pg_last_wal_replay_lsn() FROM pg_control_system()
            WHERE pg_is_in_recovery() AND NOT pg_is_wal_replay_paused()
              AND pg_last_wal_replay_lsn()>=pg_last_wal_receive_lsn()
              AND NOT EXISTS (SELECT FROM pg_stat_wal_receiver)""")
    require(
        eligible(target, receipt, majority, fork["lsn"], replay, fork["branch"])
        and c.snapshot() == fork["before"]
        and c.sql("SELECT count(*) FROM public.sentinel") == "0",
        "unsafe promotion",
    )
    print(
        "independent fence exit 137, removed. baseline / replay / divergent flush",
        fork["lsn"],
        replay,
        fork["branch"],
    )
    old_tli = int(c.sql("SELECT timeline_id FROM pg_control_checkpoint()"))
    require(c.sql("SELECT pg_promote(true,10)") == "t", "promotion failed")
    c.sql("CHECKPOINT")
    tli = int(c.sql("SELECT timeline_id FROM pg_control_checkpoint()"))
    require(tli == old_tli + 1, "wrong child timeline")
    history = c.sql(f"SELECT pg_read_file('pg_wal/{tli:08X}.history')")
    parent, lsn, *_ = history.splitlines()[-1].split()
    require(
        int(parent) == old_tli and position(lsn) == position(replay),
        "unexpected timeline fork",
    )
    require(
        c.sql("SHOW synchronous_standby_names") == "mirror"
        and c.sql("SHOW synchronous_commit") == "remote_apply",
        "async promotion",
    )
    print("timeline", old_tli, "->", tli, "fork", lsn)
    return tli, fork["before"]


def rebuild(c, peer, driver, info, upstream, tli, before):
    tell(peer, "rebuild")
    tell(peer, str(upstream))
    rebuild = receive(peer)
    expected = [info["system"], str(tli), "streaming", "t", "0"]
    require(
        rebuild["rebuilt"] != info["nodes"]["primary"] and rebuild["state"] == expected,
        "incorrect standby identity",
    )
    c.synchronize()
    require(c.sql("SHOW synchronous_standby_names") == "mirror", "missing sync policy")
    print(
        "fresh basebackup, old endpoint read-only, streaming timeline",
        tli,
        "sync remote_apply",
    )
    tell(driver, "promoted")
    after = receive(driver)
    require(after["recovered"] == driver.pid and after["ack"] == 2, "driver changed")
    snap = c.snapshot()
    require(
        snap[:8] == before[:8]
        and snap[8:18]
        == ["COMPLETED", "COMPLETED", "2", "2", "24", "2", "2", "0", "1", "1"]
        and c.sql("SELECT count(*) FROM wf.runs WHERE state='COMPLETED'") == "4",
        "workflow drift",
    )
    print(
        "recovered",
        after,
        "two workflows, two outputs, 24 history rows, zero incidents",
    )
    tell(peer, "pause")
    require(receive(peer) == {"paused": True}, "pause failed")
    with marker(c.nodes["mirror"], "sync-proof") as probe:
        try:
            eventually(lambda: sync_wait(c.sql), "missing sync wait")
            require(probe.poll() is None, "acknowledged while paused")
            tell(peer, "resume")
            require(probe.wait(timeout=10) == 0, "no acknowledgement after resume")
        finally:
            if probe.poll() is None:
                probe.kill()
    report = receive(peer)
    require(
        report["state"] == expected
        and report["snapshot"] == snap
        and report["digest"] == inventory(c.sql),
        "replay drift",
    )
    tell(driver, "minority")
    require(
        receive(driver) == {"restored": True} and driver.wait(timeout=10) == 0,
        "broker rejoin failed",
    )
    tell(peer, "stop")
    require(
        receive(peer) == {"clean": True} and peer.wait(timeout=12) == 0, "peer cleanup"
    )
    print(
        "PASS pause held commit until replay, matching history and outputs, three current voters"
    )


async def restore(c, peer, driver, info, local, tli, before):
    async with await asyncio.start_server(
        lambda r, w: serve(info["addr"], c.standby, r, w, 180), local, 0
    ) as relay:
        upstream = relay.sockets[0].getsockname()[1]
        await asyncio.to_thread(rebuild, c, peer, driver, info, upstream, tli, before)


def recover(c, args, files):
    local = run("tailscale", "ip", "-4")
    require(ipaddress.ip_address(local) in TAILNET, "no tailnet")
    certificate(local)
    nonce = secrets.token_hex(16)
    command = (
        remote(args, True)
        if args.voter_host
        else [sys.executable, "-B", str(HERE / "voter_peer.py")]
    )
    with pipe(command) as third, pipe(remote(args)) as peer:
        extra = receive(third)
        require(
            ipaddress.ip_address(extra["addr"]) in TAILNET
            and (extra["addr"] != local) == bool(args.voter_host),
            "unexpected voter placement",
        )
        print(
            "js2 on separate Linux target"
            if args.voter_host
            else "js2 collocated with js1 on A"
        )
        tell(
            peer,
            json.dumps(
                {
                    "partition": True,
                    "nonce": nonce,
                    "pem": Path("cert").read_text(),
                    "voter_pem": extra["pem"],
                    "voter": extra["addr"],
                    "schema": "\n".join(f.read_text() for f in files),
                }
            ),
        )
        info = receive(peer)
        require(
            info["nonce"] == nonce and info["addr"] not in (local, extra["addr"]),
            "wrong peer",
        )
        standby(c, info)
        tell(peer, "sync")
        require(
            receive(peer) == {"sync": True}
            and c.sql("SELECT system_identifier FROM pg_control_system()")
            == info["system"],
            "standby mismatch",
        )
        with (
            voters(c, info, third, extra) as bus,
            pipe(
                ["./driver"], group=True, env={"TESSORA_HANDOFF": "ephemeral"}
            ) as driver,
        ):
            dsn = (
                f"host={info['addr']},127.0.0.1 port={info['ports'][0]},{c.standby} user=runner dbname=handoff "
                f"password={info['password']} target_session_attrs=read-write sslmode=verify-full sslrootcert=pg-roots connect_timeout=2"
            )
            tell(
                driver,
                json.dumps(
                    dict(
                        info["auth"],
                        Phase="hosts",
                        Bus=bus,
                        DSN=dsn,
                        Probe=f"tls://{info['addr']}:{info['probe']}",
                    )
                ),
            )
            first = receive(driver, 85)
            require(first["prepared"] == driver.pid, "driver identity")
            print("prepared", first)
            started = time.monotonic()
            tli, before = promote(c, peer, driver, args, info, nonce)
            asyncio.run(restore(c, peer, driver, info, local, tli, before))
            print(
                "cut through rejoin and checks, seconds",
                round(time.monotonic() - started, 3),
            )
