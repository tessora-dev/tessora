"""Three independent guest kernels on two test hosts."""

import argparse
import base64
import contextlib
import hashlib
import io
import json
import os
import re
import secrets
import shlex
import subprocess as sp
import sys
import tarfile
import tempfile
import time
from pathlib import Path

from fixture import DOCKER, run
from ha_fixture import Cluster, eventually, require
from host_peer import jet_config
from hosts import pipe, receive, tell
from machine import IMAGE
from partition_peer import inventory, sync_wait
from run import HERE, ssh_args


def remote(args):
    program = """import sys,tempfile
from pathlib import Path
with tempfile.TemporaryDirectory(prefix='tessora-vm-',dir='/private/tmp') as root:
    sys.path.insert(0,root)
"""
    for name in ("fixture.py", "machine.py"):
        program += (
            f"    Path(root,{name!r}).write_text({(HERE / name).read_text()!r})\n"
        )
    program += "    import machine,asyncio\n    asyncio.run(machine.host())\n"
    return [
        *ssh_args(args),
        "--",
        args.host,
        "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin; "
        + shlex.join(["python3", "-I", "-u", "-c", program]),
    ]


def archive(files):
    data = io.BytesIO()
    with tarfile.open(mode="w", fileobj=data) as out:
        for name, body in files.items():
            item = tarfile.TarInfo(
                "admin.pass" if name == "admin.pass" else "identity/" + name
            )
            item.mode = 0o600
            item.size = len(body.encode())
            out.addfile(item, io.BytesIO(body.encode()))
    return base64.b64encode(data.getvalue()).decode()


class Machine:
    def __init__(self, stack, args, slot, addresses):
        self.slot = slot
        cmd = (
            remote(args)
            if slot != "A"
            else [sys.executable, "-B", "-u", str(HERE / "machine.py")]
        )
        self.proc = stack.enter_context(pipe(cmd))
        self.nonce = secrets.token_hex(16)
        tell(
            self.proc,
            json.dumps(
                {
                    "nonce": self.nonce,
                    "slot": slot,
                    "access": addresses,
                    "image": args.image,
                }
            ),
        )
        self.info = receive(self.proc)
        self.addr = self.info["addr"]
        require(self.addr == addresses[int(slot != "A")], "host mismatch")
        self.key, self.cert = slot + ".key", slot + ".crt"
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
                self.key,
                "-out",
                self.cert,
                "-subj",
                "/CN=vm-" + slot,
                "-addext",
                f"subjectAltName=IP:127.0.0.1,IP:10.0.2.2,IP:{self.addr},DNS:js1,DNS:js2,DNS:js3",
            ],
            check=True,
            stderr=sp.DEVNULL,
        )

    def endpoint(self, name):
        return [self.addr, self.info["ports"][name]]

    def call(self, action, **opts):
        tell(self.proc, json.dumps({"action": action, **opts}))
        return receive(self.proc, 65)["result"]

    def sql(self, stmt, db="handoff"):
        return self.call("sql", stmt=stmt, db=db)

    def snapshot(self):
        return Cluster.snapshot(self)

    def start(self, role, server, others, auth, admin, mirror):
        routes = [m.endpoint("route") for m in others if m != self]
        cfg = jet_config(
            auth,
            server,
            "/identity",
            6222,
            [f"nats://10.0.2.2:{7200 + i}" for i in range(len(routes))],
        )
        files = {
            "role": role,
            "slot": self.slot,
            "admin": admin + "\n",
            "admin.pass": f"127.0.0.1:5432:*:postgres:{admin}\n",
            "pass": f"10.0.2.2:7444:replication:mirror:{mirror}\n",
            "hba": "local all postgres trust\nhostssl all postgres all scram-sha-256\nhostssl handoff runner all scram-sha-256\nhostssl replication mirror all scram-sha-256\n",
            "roots": Path("roots").read_text(),
            "cert": Path(self.cert).read_text(),
            "key": Path(self.key).read_text(),
            "nats.conf": cfg.replace("/secure/", "/identity/").replace(
                '"/data"', '"/store"'
            ),
        }
        self.call("start", routes=routes, archive=archive(files))

    def ready(self):
        try:
            eventually(lambda: self.call("ready"), "guest not ready", 115)
        except RuntimeError:
            print("boot diagnostics", self.slot, self.call("diagnosis"))
            raise

    def stop(self):
        tell(self.proc, json.dumps({"action": "stop"}))
        require(
            receive(self.proc) == {"clean": True} and self.proc.wait(timeout=8) == 0,
            "cleanup failed",
        )


def provision(main, schema, runner, mirror):
    main.sql("create database handoff", "postgres")
    main.sql(schema)
    main.sql(f"""CREATE ROLE runner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '{runner}' IN ROLE tessora_runtime;
    INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES ('acme','lab','pilot','https://fixture.invalid','pilot','admin','test');
    CREATE ROLE mirror REPLICATION LOGIN PASSWORD '{mirror}';
    CREATE TABLE public.sentinel(id text primary key); GRANT INSERT ON public.sentinel TO runner;""")


def start(stack, args, order, schema, victim):
    addresses = [
        run("tailscale", "ip", "-4"),
        run(
            *ssh_args(args), "--", args.host, "printf '%s' \"$SSH_CONNECTION\""
        ).split()[2],
    ]
    require(addresses[0] != addresses[1], "same host")
    guests = [Machine(stack, args, name, addresses) for name in order]
    require(all(g.info["image"] == args.image for g in guests), "image mismatch")
    Path("roots").write_text("".join(Path(g.cert).read_text() for g in guests))
    auth = {"Control": secrets.token_hex(32), "Echo": secrets.token_hex(32)}
    admin, runner, mirror = [secrets.token_hex(32) for _ in range(3)]
    servers = dict(
        zip(
            order[victim] + order.replace(order[victim], ""),
            ("js3", "js1", "js2"),
            strict=True,
        )
    )
    for g, role in zip(guests, ("original", "survivor", "reserve"), strict=True):
        g.start(role, servers[g.slot], guests, auth, admin, mirror)
    old, new, _spare = guests
    print("started", order, old.info["image"])
    old.ready()
    print("original ready", old.call("identity")["boots"])
    provision(old, schema, runner, mirror)
    print("provisioned", order)
    new.call("follow", target=old.endpoint("pg"))
    new.ready()
    Cluster.synchronize(old)
    ids = [g.call("identity") for g in guests]
    print("synchronous", order, [i["boots"] for i in ids])
    return guests, ids, auth, runner


def guarded(order, identities, proof, ack, checked):
    if sorted(order) != list("ABC") or len(identities) != 3:
        return False
    if any(
        i["guest"] != slot
        or len(i["boots"]) != 1
        or not re.fullmatch(
            r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}", i["boots"][0]
        )
        or not re.fullmatch(r"[a-f0-9]{32}", i["nonce"])
        or not re.fullmatch(r"[a-f0-9]{64}", i["cid"])
        or not i["pid"].isdigit()
        or int(i["pid"]) <= 1
        for i, slot in zip(identities, order, strict=True)
    ):
        return False
    if any(len({i[key] for i in identities}) != 3 for key in ("nonce", "cid", "guest")):
        return False
    if len({i["boots"][0] for i in identities}) != 3:
        return False
    return (
        proof == {**identities[0], "exit": 137}
        and ack is True
        and checked is True
        and type(proof["exit"]) is int
    )


def loss(guests, victim, ids, driver):
    from partition import position
    from partition_peer import rebuilt_state, sync_position

    writer, standby, reserve = guests
    old = guests[victim]
    new, spare = [g for g in guests if g != old]
    identities = [ids[guests.index(g)] for g in (old, new, spare)]
    order = old.slot + new.slot + spare.slot
    before, lsn = sync_position(writer)
    sid = writer.sql("SELECT system_identifier FROM pg_control_system()")
    require(standby.snapshot() == before, "pre-fault standby drift")
    require(
        writer.sql("SHOW cluster_name") == "original"
        and standby.sql("SHOW cluster_name") == "survivor"
        and not reserve.call("ready"),
        "wrong roles",
    )
    print(
        "roles before loss", writer.slot, standby.slot, reserve.slot, "target", old.slot
    )
    print("confirmed replay", lsn, "WAITING", before[8:18])
    require(before[8] == "WAITING" and before[11] == "0", "result already applied")
    started = time.monotonic()
    old.call("crash", expected=identities[0])
    eventually(lambda: old.call("observe") is not None, "no external stop proof")
    proof = old.call("observe")
    tell(driver, "gap")
    ack = receive(driver)
    tell(driver, "fenced")
    blocked = receive(driver)
    require(
        guarded(
            order,
            identities,
            proof,
            ack.get("majority"),
            blocked.get("retained" if victim else "blocked"),
        ),
        "unfenced writer",
    )
    print(
        "off",
        order[0],
        proof["boots"][0],
        "exit",
        proof["exit"],
        "majority ACK",
        blocked,
    )
    if not victim:
        replay = new.sql(f"""SELECT pg_last_wal_replay_lsn() FROM pg_control_system() WHERE system_identifier={int(sid)}
          AND pg_is_in_recovery() AND NOT pg_is_wal_replay_paused()
          AND pg_last_wal_replay_lsn()>=pg_last_wal_receive_lsn()
          AND NOT EXISTS(SELECT FROM pg_stat_wal_receiver)""")
        require(
            position(replay) >= position(lsn) and new.snapshot() == before,
            "missing acknowledged workflow",
        )
        require(
            new.sql("SHOW synchronous_standby_names") == "mirror"
            and new.sql("SHOW synchronous_commit") == "remote_apply",
            "lost synchronous policy",
        )
        require(new.sql("SELECT pg_promote(true,12)") == "t", "promotion refused")
        new.sql("CHECKPOINT")
        fork = new.sql("SELECT pg_read_file('pg_wal/00000002.history')").split()
        require(
            fork[0] == "1" and position(fork[1]) == position(replay), "wrong timeline"
        )
        print("timeline 2 at", replay, "rebuilding on", order[2])
    else:
        require(
            new.snapshot() == before
            and new.sql("SELECT NOT pg_is_in_recovery()") == "t",
            "retained writer drift",
        )
    require(
        new.sql("SHOW synchronous_standby_names") == "mirror"
        and new.sql("SHOW synchronous_commit") == "remote_apply",
        "synchronous policy disabled",
    )
    if spare is reserve:
        spare.call("follow", target=new.endpoint("pg"))
        spare.ready()
    expected = [sid, "1" if victim else "2", "streaming", "t", "0"]
    eventually(lambda: rebuilt_state(spare) == expected, "wrong replica")
    eventually(
        lambda: (
            new.sql(
                "SELECT count(*) FROM pg_stat_replication WHERE state='streaming' AND application_name='mirror' AND sync_state='sync'"
            )
            == "1"
        ),
        "no synchronous peer",
    )
    print("sync restored while victim down", round(time.monotonic() - started, 3))
    tell(driver, "promoted")
    after = receive(driver, 75)
    require(
        after["recovered"] == driver.pid
        and after["ack"] == 2
        and after["reconnects"] >= 1,
        "wrong durable or scheduler",
    )
    snap = new.snapshot()
    require(
        snap[:8] == before[:8]
        and snap[8:18]
        == ["COMPLETED", "COMPLETED", "2", "2", "24", "2", "2", "0", "1", "1"]
        and new.sql("SELECT count(*) FROM wf.runs WHERE state='COMPLETED'") == "4",
        "workflow drift",
    )
    require(
        spare.snapshot() == snap and inventory(new.sql) == inventory(spare.sql),
        "replica history or output drift",
    )
    require(old.call("observe") == proof, "early return")
    print(
        "two workflows complete with victim offline",
        after,
        "history=24 outputs=2 incidents=0 seconds",
        round(time.monotonic() - started, 3),
    )
    print(
        "last logged meta by survivor", {g.slot: g.call("meta") for g in (new, spare)}
    )
    # Pause only after the two workflow results have been made durable.
    spare.sql("SELECT pg_wal_replay_pause()")
    eventually(
        lambda: spare.sql("SELECT pg_get_wal_replay_pause_state()") == "paused",
        "pause failed",
    )
    new.call("probe")
    try:
        eventually(
            lambda: spare.sql("SELECT count(*) FROM public.sentinel") == "0",
            "visible while paused",
        )
        eventually(lambda: sync_wait(new.sql), "commit not waiting")
        require(new.call("pending"), "unexpected commit acknowledgement")
    finally:
        spare.sql("SELECT pg_wal_replay_resume()")
    new.call("finish")
    require(
        spare.sql("SELECT id FROM public.sentinel") == "proof", "failed remote apply"
    )
    old.call("rejoin")
    eventually(
        lambda: len(old.call("identity")["boots"]) == 2, "guest did not restart", 55
    )
    returned = old.call("identity")["boots"]
    require(
        returned[0] != returned[1] and not old.call("ready"), "stale primary returned"
    )
    tell(driver, "minority")
    require(
        receive(driver, 65) == {"restored": True} and driver.wait(timeout=10) == 0,
        "failed R3 healing",
    )
    for g, ident in zip((new, spare), identities[1:], strict=True):
        require(g.call("identity") == ident, "survivor rebooted")
    print(
        "rejoined broker only", returned[1], "three current, commit paused and resumed"
    )
    return proof["guest"], victim, proof["boots"][0]


CASES = {
    "A": ("ABC", 0),
    "B": ("BCA", 0),
    "C": ("CAB", 0),
    "standby": ("ABC", 1),
    "reserve": ("ABC", 2),
}


def exercise(args, case, schema):
    order, victim = CASES[case]
    with contextlib.ExitStack() as stack:
        guests, ids, auth, password = start(stack, args, order, schema, victim)
        old, new, _ = guests
        require(
            all(
                i["nonce"] == g.nonce and i["cid"] == g.info["cid"]
                for g, i in zip(guests, ids, strict=True)
            ),
            "wrong supervisor",
        )
        bus = ",".join(
            f"tls://{g.addr}:{g.info['ports']['js']}"
            for g in [guests[victim]] + [g for g in guests if g != guests[victim]]
        )
        dsn = (
            f"host={old.addr},{new.addr} port={old.info['ports']['pg']},{new.info['ports']['pg']} user=runner dbname=handoff "
            f"password={password} target_session_attrs=read-write sslmode=verify-full sslrootcert=roots connect_timeout=3"
        )
        with pipe(
            ["./driver"], group=True, env={"TESSORA_HANDOFF": "ephemeral"}
        ) as driver:
            tell(
                driver,
                json.dumps(
                    dict(
                        auth,
                        Phase="hosts",
                        Guest=True,
                        KeepWriter=bool(victim),
                        Bus=bus,
                        DSN=dsn,
                    )
                ),
            )
            prepared = receive(driver, 95)
            require(
                prepared["prepared"] == driver.pid and prepared["leader"] == "js3",
                "client mismatch",
            )
            print(
                "prepared",
                prepared,
                "last logged meta by slot",
                {g.slot: g.call("meta") for g in guests},
            )
            boot = loss(guests, victim, ids, driver)
        for g in guests:
            g.stop()
    print(
        "PASS",
        case,
        order[victim],
        "failed, writer and sync peer",
        order.replace(order[victim], ""),
    )
    return boot


def main():
    parser = argparse.ArgumentParser()
    for name in ("host", "identity", "hosts"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--case", choices=CASES)
    args = parser.parse_args()
    args.identity = str(Path(args.identity).resolve())
    args.hosts = str(Path(args.hosts).resolve())
    os.umask(0o077)
    args.image = run(*DOCKER, "image", "inspect", "-f", "{{.Id}}", IMAGE)
    schema = "\n".join(
        p.read_text()
        for p in [Path("design/kernel.sql"), *sorted(Path("migrations").glob("*.sql"))]
    )
    with tempfile.TemporaryDirectory(
        prefix="tessora-matrix-", dir="/private/tmp"
    ) as folder:
        driver = Path(folder) / "driver"
        sp.run(
            ["go", "build", "-trimpath", "-o", str(driver), "./tests/handoff"],
            check=True,
        )
        print("driver", hashlib.sha256(driver.read_bytes()).hexdigest())
        os.chdir(folder)
        proofs = []
        try:
            for case in CASES:
                if not args.case or case == args.case:
                    proofs.append(exercise(args, case, schema))
        finally:
            os.chdir("/")
        if not args.case:
            require(
                {(slot, role) for slot, role, _ in proofs}
                == {("A", 0), ("B", 0), ("C", 0), ("B", 1), ("C", 2)}
                and len({boot for _, _, boot in proofs}) == 5,
                "incomplete guest matrix",
            )
            print("PASS all three guest failures on two physical hosts")


if __name__ == "__main__":
    main()
