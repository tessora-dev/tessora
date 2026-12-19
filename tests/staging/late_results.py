"""Late SDK publishes on the real RESULTS stream with valid and expired leases."""

import json
import re
import time
from pathlib import Path

import drill as d
import partition as p
from domains import Domains, placement, query, replay, restart_guest, stop_guest
from election import info
from lag import DB, HISTORY, other
from no_candidate import api_pods, start
from receipt import fork

POOLS = ("echo", "length")
IMAGE = "tessora-resultworker:drill"


def worker(pool, *args):
    return d.k(d.T, *args, "deployment/worker-" + pool)


def held(pool, rid):
    matches = re.findall(
        r"^held (\w+) (\w+) ([a-f0-9]{64})$", worker(pool, "logs"), re.MULTILINE
    )
    rows = [(attempt, digest) for run, attempt, digest in matches if run == rid]
    assert len(rows) <= 1
    return rows[0] if rows else None


def healthy(cell, tmp):
    cell.check_streams(tmp, False, None, survivors={"js-0", "west-0"})


def lead(tmp):
    with d.admin(tmp) as cli:
        if info(cli, "RESULTS")["cluster"]["leader"] != "js-0":
            d.run(
                *cli,
                "stream",
                "cluster",
                "step-down",
                "RESULTS",
                "--preferred=js-0",
                "--force",
            )
        streams = info(cli, "RESULTS")
        assert streams["cluster"]["leader"] == "js-0"
        return streams["state"]["last_seq"]


def verify_interval(tmp, first, held_results):
    with d.admin(tmp) as cli:
        print(
            d.run(
                str(Path(tmp) / "probe"),
                cli[1].removeprefix("--server="),
                tmp,
                "results",
                str(first),
                *held_results[0],
                *held_results[1],
            )
        )


def exercise_round(cell, tmp, release, expired):
    key = "expired" if expired else "valid"
    d.scale("scheduler", 0)
    healthy(cell, tmp)
    previous = lead(tmp)
    status, body = start(tmp, api_pods()[0], release, "election-" + key)
    assert status == 202 and re.fullmatch(r"\w+", body["id"])
    rid = body["id"]
    results = [
        d.wait("held " + pool, lambda pool=pool: held(pool, rid), 20) for pool in POOLS
    ]
    attempts = (
        DB
        + f"""SELECT a.id FROM wf.attempts a JOIN wf.tasks t ON (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id)
      WHERE t.run_id='{rid}' AND a.epoch=1 AND a.disposition IS NULL"""
    )
    assert set(query(attempts + " AND a.expires_at>now()").splitlines()) == {
        r[0] for r in results
    }
    assert (
        query(DB + "SELECT count(*) FROM wf.outbox WHERE published_at IS NULL") == "0"
    )
    # Disconnect only the forwarding process owned by this drill for the
    # broker route. PostgreSQL and replication remain connected to friday.
    index = next(i for i, (remote, _) in enumerate(cell.links) if remote == cell.route)
    remote, local = cell.links[index]
    assert (
        len(cell.links) == len(cell.tunnels) == 2 and cell.tunnels[index].poll() is None
    )
    cell.close(cell.tunnels.pop(index))
    began = time.monotonic()
    try:
        for pool in POOLS:
            d.k(
                d.T, "exec", "deployment/worker-" + pool, "--", "/worker-bin", "release"
            )
        for pool, (attempt, _) in zip(POOLS, results, strict=True):
            d.wait(
                "unconfirmed " + pool,
                lambda pool=pool, attempt=attempt: (
                    "unconfirmed " + attempt in worker(pool, "logs")
                ),
                7,
            )
        assert len(query(attempts).splitlines()) == 2
        # Let the isolated leader step down before restoring its route.
        time.sleep(max(0, 20 - (time.monotonic() - began)))
    finally:
        cell.tunnel("127.0.0.1", remote, local)
        cell.tunnels.insert(index, cell.tunnels.pop())
    healthy(cell, tmp)
    with d.admin(tmp) as cli:
        state = info(cli, "RESULTS")["state"]
        print("retained RESULTS", state["last_seq"], "prior", previous)
        assert state["last_seq"] == previous + 2
    verify_interval(tmp, previous + 1, results)
    assert len(query(attempts).splitlines()) == 2
    if expired:
        d.wait(
            "both original leases expired",
            lambda: len(query(attempts + " AND a.expires_at<=now()").splitlines()) == 2,
            70,
        )
    else:
        assert len(query(attempts + " AND a.expires_at>now()").splitlines()) == 2
    d.scale("scheduler", 2)
    d.wait(
        "completed " + rid,
        lambda: (
            query(DB + f"SELECT state FROM wf.runs WHERE id='{rid}'") == "COMPLETED"
        ),
        120,
    )
    print(key, "completed", rid)
    return rid, previous + 1, results


def verify(sql, rid, expired):
    counts = sql(
        DB
        + f"""SELECT count(*),count(*) FILTER(WHERE a.epoch=1 AND a.disposition='EXPIRED'),
     count(*) FILTER(WHERE a.epoch={2 if expired else 1} AND a.disposition='success' AND o.epoch=a.epoch)
     FROM wf.tasks t JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id)
     LEFT JOIN wf.outputs o ON (o.tenant,o.ns,o.task_id)=(t.tenant,t.ns,t.id)
     WHERE t.run_id='{rid}'"""
    )
    assert counts == ("4|2|2" if expired else "2|0|2"), counts
    receipts = sql(
        DB
        + f"""SELECT count(*),count(DISTINCT a.id) FILTER(WHERE
        i.disposition->>'Stale'='{str(expired).lower()}' AND
        i.disposition->>'Value'='{str(not expired).lower()}')
        FROM wf.tasks t JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id)
        JOIN wf.inbox i ON (i.tenant,i.ns,i.id)=(a.tenant,a.ns,a.id)
        WHERE t.run_id='{rid}' AND a.epoch=1"""
    )
    assert receipts == "2|2", receipts
    print("attempts, expired, winning outputs", rid, counts)


def exercise(cell, tmp, job):
    baseline = fork(job, "baseline")
    cell.current()
    cell.check_streams(tmp, True, 0)
    release = query(DB + f"SELECT release_id FROM wf.runs WHERE id='{baseline}'")
    assert release
    pid = stop_guest("js-1")
    healthy(cell, tmp)
    for pool in POOLS:
        worker_name = "worker-" + pool
        d.scale(worker_name, 0)
        d.k(d.T, "set", "image", "deployment/" + worker_name, "main=" + IMAGE)
        d.scale(worker_name, 1)
    rounds = [exercise_round(cell, tmp, release, expired) for expired in (False, True)]

    # Unacknowledged WORK messages drain on their original 90 s redelivery.
    def drained():
        with d.admin(tmp) as cli:
            consumer = json.loads(
                d.run(*cli, "consumer", "info", "RESULTS", "kernel-acme", "-j")
            )
            return (
                info(cli, "WORK")["state"]["messages"] == 0
                and consumer["num_pending"] == consumer["num_ack_pending"] == 0
            )

    d.wait("WORK and RESULTS consumer drained", drained, 120)
    restart_guest("js-1", pid)
    cell.current()
    cell.check_streams(tmp, True, 0)
    assert placement() == cell.volumes
    for _, first, results in rounds:
        verify_interval(tmp, first, results)
    replay(cell.sql, ("js-0", query), ("js-1", other))
    assert query(HISTORY) == other(HISTORY) == cell.sql(HISTORY)
    for sql in (query, other, cell.sql):
        d.verify_runs([baseline, rounds[0][0], rounds[1][0]], sql)
        for i, (rid, _, _) in enumerate(rounds):
            verify(sql, rid, bool(i))
    print("PASS late active worker results reconciled across three databases")


if __name__ == "__main__":
    p.run_drill(Domains, exercise, standbys=Domains.start_guests)
