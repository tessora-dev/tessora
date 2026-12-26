"""Data-plane cut and rebuild helpers for the disposable split-host controller."""

import asyncio
import ipaddress
import subprocess as sp
import sys

from fixture import DOCKER, TAILNET, run, send, serve, sql_client
from ha_fixture import eventually, require
from host_peer import setup


def standby(c, info):
    addr = ipaddress.ip_address(info["addr"])
    port = info.get("replication_port", info["ports"][0])
    require(
        addr in TAILNET
        and all(type(p) is int and 0 < p < 65536 for p in [port, *info["ports"]]),
        "invalid endpoint",
    )
    opts, copy, start = c.pg_options(addr, port, info["replica"])
    (c.root / "roots").write_text((c.root / "cert").read_text() + info["pem"])
    (c.root / "upstream").write_text(info["pem"])
    clone = """cp /fixture/upstream /tls/roots
    chown postgres:postgres /tls/roots "$PGDATA"; chmod 700 "$PGDATA"
    su-exec postgres pg_basebackup --checkpoint=fast -D "$PGDATA" -R -X stream -w -d "$1"
    """
    conn = f"host={addr} port={port} application_name=mirror user=mirror sslmode=verify-full sslrootcert=/tls/roots passfile=/tls/pass connect_timeout=10"
    c.standby = c.launch(
        "mirror",
        5432,
        "-v",
        f"{c.root}/upstream:/fixture/upstream:ro",
        *opts,
        copy
        + clone
        + start
        + " -c cluster_name=survivor"
        + (
            " -c wal_receiver_status_interval=1 -c synchronous_standby_names=mirror"
            if info.get("probe")
            else ""
        ),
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
            log = sp.run(
                [*DOCKER, "logs", "--tail", "25", cid], check=False, capture_output=True
            )
            reason = log.stderr.decode(errors="replace").lower()
            # Never forward raw server output from the peer.
            hints = [
                k
                for k in (
                    "authentication",
                    "password authentication failed",
                    "authentication timeout",
                    "no password supplied",
                    "server signature",
                    "password retrieved",
                    "no pg_hba",
                    "scram",
                    "password file",
                    "fe_sendauth",
                    "error received",
                    "failed to receive",
                    "timed out",
                    "ssl",
                    "certificate",
                    "timeout",
                    "connection refused",
                    "closed",
                    "pg_basebackup",
                    "replication",
                    "no space",
                    "wal",
                    "recovery",
                )
                if k in reason
            ]
            raise RuntimeError(f"standby bootstrap failed: {hints}")
        return False

    eventually(started, "standby unavailable", 28)
    require(c.sql("SELECT pg_is_in_recovery()") == "t", "not standby")


# Tear down existing connections as well as rejecting new ones. Keep the
# separate js3 diagnostic listener alive to distinguish minority from death.
class Links:
    def __init__(self, peer, addr):
        self.peer = peer
        self.addr = addr
        self.open = []
        self.tasks = set()

    async def bind(self, target, port=0, source=None, drop=None):
        async def connection(reader, writer):
            task = asyncio.current_task()
            self.tasks.add(task)
            try:
                await serve(source or self.peer, target, reader, writer, 240, drop)
            finally:
                self.tasks.discard(task)

        server = await asyncio.start_server(connection, self.addr, port)
        self.open.append(server)
        return server.sockets[0].getsockname()[1]

    async def cut(self):
        for s in self.open:
            s.close()
            if hasattr(s, "abort_clients"):
                s.abort_clients()
        await asyncio.sleep(0)
        tasks = list(self.tasks)
        for t in tasks:
            t.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
        for s in self.open:
            await asyncio.wait_for(s.wait_closed(), 3)
        self.open.clear()


def sync_wait(sql, count=1):
    return sql(
        "SELECT count(*) FROM pg_stat_activity WHERE application_name='cut-probe' AND wait_event='SyncRep'"
    ) == str(count)


def marker(cid, tag):
    return sp.Popen(
        [
            *DOCKER,
            "exec",
            cid,
            "psql",
            "-XqAt",
            "-U",
            "postgres",
            "-d",
            "handoff",
            "-v",
            "ON_ERROR_STOP=1",
            "-c",
            f"SET ROLE runner; SET application_name='cut-probe'; INSERT INTO public.sentinel VALUES ('{tag}')",
        ],
        stdout=sp.DEVNULL,
        stderr=sp.DEVNULL,
    )


def sync_position(c):
    before = c.snapshot()
    lsn = c.sql("SELECT pg_current_wal_flush_lsn()")
    eventually(
        lambda: (
            c.sql(f"""SELECT count(*) FROM pg_stat_replication WHERE sync_state='sync'
            AND state='streaming' AND application_name='mirror' AND replay_lsn>='{lsn}'::pg_lsn""")
            == "1"
        ),
        "missing sync",
    )
    return before, lsn


def rebuilt_state(c):
    return c.sql("""SELECT system_identifier,received_tli,status,pg_is_in_recovery(),
         (SELECT count(*) FROM public.sentinel WHERE id LIKE 'divergent%')
         FROM pg_control_system(),pg_stat_wal_receiver""").split("|")


async def partition(c, job, peer):
    local = setup(c, job)
    links = Links(peer, c.addr)
    diagnostic = Links(peer, c.addr)
    blocked = []

    async def expect(action):
        line = await asyncio.to_thread(sys.stdin.readline)
        require(line.strip() == action, "interrupted at " + action)

    try:
        lost = None

        def drop(size):
            nonlocal lost
            if lost is None:
                return False
            lost += size
            return True

        pg = await links.bind(local[0])
        replication_port = await links.bind(local[0], drop=drop)
        client, route = [await links.bind(p) for p in local[1:]]
        third = job["voter"]
        require(
            ipaddress.ip_address(third) in TAILNET and third != c.addr,
            "invalid voter address",
        )
        third_route = await links.bind(local[2], source=third)
        probe = await diagnostic.bind(local[1])
        send(
            nonce=job["nonce"],
            network=c.net,
            system=c.sql("SELECT system_identifier FROM pg_control_system()"),
            nodes=c.nodes,
            addr=c.addr,
            ports=[pg, client, route],
            probe=probe,
            replication_port=replication_port,
            third_route=third_route,
            auth=c.auth,
            pem=(c.root / "cert").read_text(),
            password=c.password,
            replica=c.replica_secret,
        )
        await expect("sync")
        await asyncio.to_thread(c.synchronize)
        send(sync=True)
        await expect("cut")
        before, lsn = await asyncio.to_thread(sync_position, c)
        require(
            c.sql("SELECT pg_relation_size('public.sentinel')") == "0", "dirty baseline"
        )
        # Swallow B -> A PostgreSQL bytes while the receiver is still
        # reporting its old replay position over the reverse direction.
        lost = 0
        for number in range(3):
            blocked.append(marker(c.nodes["primary"], f"divergent-{number}"))
        await asyncio.to_thread(
            eventually, lambda: sync_wait(c.sql, 3), "old writer did not stall"
        )
        require(
            all(proc.poll() is None for proc in blocked)
            # A synchronous commit can still be invisible to MVCC readers.
            and c.sql("SELECT pg_relation_size('public.sentinel')>0") == "t",
            "missing divergent row",
        )
        branch = c.sql("SELECT pg_current_wal_flush_lsn()")
        # Both timestamps come from the same receiver. A stale heartbeat
        # cannot satisfy this even when B's clock is far behind A's.
        sample = c.sql(
            "SELECT pid,(extract(epoch from reply_time)*1000000)::bigint FROM pg_stat_replication WHERE application_name='mirror'"
        ).split("|")
        pid, previous = int(sample[0]), int(sample[1])
        await asyncio.to_thread(
            eventually,
            lambda: (
                c.sql(f"""SELECT count(*) FROM pg_stat_replication
            WHERE state='streaming' AND sync_state='sync' AND sent_lsn >= '{branch}'::pg_lsn
            AND replay_lsn < '{branch}'::pg_lsn AND pid={pid} AND (extract(epoch from reply_time)*1000000)::bigint > {previous}""")
                == "1"
            ),
            "no reverse heartbeat",
        )
        require(
            lost > 0
            and sync_wait(c.sql, 3)
            and all(proc.poll() is None for proc in blocked),
            "no silent stall",
        )
        await links.cut()
        await asyncio.to_thread(
            eventually,
            lambda: c.sql("SELECT count(*) FROM pg_stat_replication") == "0",
            "replication connected",
        )
        send(
            dropped=lost,
            lsn=lsn,
            before=before,
            branch=branch,
            waiting=True,
        )
        await expect("rebuild")
        # The host-level fencer destroyed the old container. Never restart its disk.
        require(
            all(proc.wait(timeout=6) != 0 for proc in blocked), "old write acknowledged"
        )
        require(
            not run(*DOCKER, "ps", "-aq", "--filter", "id=" + c.nodes["primary"]),
            "old container present",
        )
        del c.nodes["primary"]
        await links.bind(local[2], route)
        await links.bind(local[2], third_route, third)
        await links.bind(local[1], client)
        upstream = int(await asyncio.to_thread(sys.stdin.readline))
        await asyncio.to_thread(
            standby,
            c,
            {
                "addr": peer,
                "ports": [upstream],
                "replica": c.replica_secret,
                "pem": job["pem"],
            },
        )
        await asyncio.to_thread(
            eventually, lambda: len(rebuilt_state(c)) == 5, "receiver missing"
        )
        await links.bind(c.standby, pg)
        send(rebuilt=c.nodes["mirror"], state=rebuilt_state(c))
        await expect("pause")
        c.sql("SELECT pg_wal_replay_pause()")
        await asyncio.to_thread(
            eventually,
            lambda: c.sql("SELECT pg_get_wal_replay_pause_state()") == "paused",
            "not paused",
        )
        send(paused=True)
        await expect("resume")
        c.sql("SELECT pg_wal_replay_resume()")
        await asyncio.to_thread(
            eventually,
            lambda: c.sql("SELECT id FROM public.sentinel") == "sync-proof",
            "wrong branch after rejoin",
        )
        send(state=rebuilt_state(c), snapshot=c.snapshot(), digest=inventory(c.sql))
        await expect("stop")
    finally:
        await links.cut()
        await diagnostic.cut()
        for proc in blocked:
            if proc.poll() is None:
                proc.kill()
                proc.wait()


def inventory(sql):
    return sql("""SELECT encode(sha256(convert_to(jsonb_agg(to_jsonb(h) ORDER BY to_jsonb(h)::text)::text,'UTF8')),'hex'),
            (SELECT encode(sha256(convert_to(jsonb_agg(to_jsonb(o) ORDER BY to_jsonb(o)::text)::text,'UTF8')),'hex') FROM wf.outputs o)
             FROM wf.history h""")
