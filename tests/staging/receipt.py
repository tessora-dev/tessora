"""Refuse a fully replayed but incomplete standby after losing west-0."""

import re
from dataclasses import dataclass

import drill as d
import partition as p
from domains import Domains, placement, query, replay
from lag import HISTORY, other
from power import Guest

LINEAGE = """SELECT system_identifier, timeline_id
 FROM pg_control_system() CROSS JOIN pg_control_checkpoint()"""
DISCONNECTED = "SELECT NOT EXISTS (SELECT FROM pg_stat_wal_receiver)"
READ_ONLY = (
    "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"
)


@dataclass(frozen=True)
class Barrier:
    lineage: str
    flush: str
    history: str


def position(lsn):
    if not re.fullmatch("[0-9A-F]{1,8}/[0-9A-F]{1,8}", lsn):
        raise ValueError("invalid WAL position")
    return int(lsn.split("/")[0], 16) << 32 | int(lsn.split("/")[1], 16)


def refusal(required, candidate, replayed):
    if not required.history or not re.fullmatch(r"\d+\|\d+", required.lineage):
        return "missing evidence"
    if candidate.lineage != required.lineage:
        return "wrong lineage"
    if position(candidate.flush) < position(required.flush):
        return "missing WAL"
    if position(replayed) < position(candidate.flush):
        return "replay behind"
    if candidate.history != required.history:
        return "history mismatch"
    return None


def receipt_position(received, prior):
    # After a cold restart the receiver statistic can be NULL. Require
    # local replay through the pre-crash receipt on the same disk and
    # through any newer receipt. Never substitute the required LSN.
    if prior is not None and (not received or position(received) < position(prior)):
        return prior
    return received


def promote(sql, required, *, quorum, prior_receipt=None):
    # Called after verified primary exit. Require quorum before any positive decision.
    if sql(READ_ONLY) != "t" or sql(DISCONNECTED) != "t":
        return "unsafe candidate state"
    if sql("SELECT pg_get_wal_replay_pause_state()") != "not paused":
        return "replay paused"
    received, replayed = sql(
        "SELECT pg_last_wal_receive_lsn(),pg_last_wal_replay_lsn()"
    ).split("|")
    if prior_receipt is not None:
        print(
            "cold restart, saved receipt",
            prior_receipt,
            "live receipt",
            received or "none",
        )
    received = receipt_position(received, prior_receipt)
    candidate = Barrier(sql(LINEAGE), received, sql(HISTORY))
    reason = refusal(required, candidate, replayed)
    if not quorum and reason is None:
        reason = "no broker quorum"
    print(
        "received",
        received,
        "replayed",
        replayed,
        "required",
        required.flush,
        "decision",
        reason or "promote",
    )
    if reason:
        return reason
    if (
        sql("SELECT pg_promote(true,20)") != "t"
        or sql("SELECT pg_is_in_recovery()") != "f"
    ):
        raise RuntimeError("promotion failed")
    return None


def route():
    return d.k(d.D, "get", "service/postgres", "-ojsonpath={.spec.selector.instance}")


def fork(job, name):
    d.launch(job, name)
    return d.finish(name)


def exercise(cell, tmp, job, *, outage=None):
    cell.current()
    cell.sql("""ALTER SYSTEM SET synchronous_standby_names = 'FIRST 1 ("js-0")'""")
    cell.sql("SELECT pg_reload_conf()")
    d.wait(
        "js-0 synchronous",
        lambda: (
            cell.sql("""SELECT count(*) FROM pg_stat_replication
        WHERE state='streaming' AND sync_state='sync' AND application_name='js-0'""")
            == "1"
        ),
    )
    assert (
        cell.sql(
            "SELECT current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'"
        )
        == "t"
    )
    baseline = fork(job, "baseline")
    cell.current()
    d.verify_runs([baseline], other)

    # Change only the disposable js-1 receiver. Leave replay and NATS live.
    restore = other("SELECT quote_literal(current_setting('primary_conninfo'))")
    assert restore and restore != "''"
    assert other("SELECT status FROM pg_stat_wal_receiver") == "streaming"
    other("ALTER SYSTEM SET primary_conninfo = ''")
    other("SELECT pg_reload_conf()")
    d.wait(
        "js-1 receiver stopped",
        lambda: other(DISCONNECTED) == "t" and other("SHOW primary_conninfo") == "",
    )
    d.wait(
        "all available WAL replayed",
        lambda: (
            other("SELECT pg_last_wal_replay_lsn()>=pg_last_wal_receive_lsn()") == "t"
        ),
    )
    frozen = other("SELECT pg_last_wal_receive_lsn()")
    ids = [baseline, fork(job, "missing-one"), fork(job, "missing-two")]
    d.verify_runs(ids, cell.sql)
    # Quiesce writers before sampling. In the double loss drill only the
    # harness submits API starts, and only after the primary is fenced.
    if outage:
        outage.prepare(tmp, baseline)
    else:
        d.scale("api", 0)
    for role in ("scheduler", "dispatcher"):
        d.scale(role, 0)
    barrier = Barrier(
        cell.sql(LINEAGE),
        cell.sql("SELECT pg_current_wal_flush_lsn()"),
        cell.sql(HISTORY),
    )
    assert position(barrier.flush) > position(frozen)
    replay(cell.sql, ("js-0", query))
    assert query(HISTORY) == barrier.history
    cell.check_streams(tmp, True, 0)
    assert route() == "primary"
    Guest.fence(cell)
    cell.check_streams(tmp, False, 0)
    d.wait("js-0 disconnected", lambda: query(DISCONNECTED) == "t")
    assert other("SELECT pg_last_wal_receive_lsn()") == frozen
    d.verify_runs([baseline], other)
    assert promote(other, barrier, quorum=True) == "missing WAL"
    assert other(READ_ONLY) == query(READ_ONLY) == "t" and route() == "primary"
    print(
        "js-1 refused, minimum missing bytes",
        position(barrier.flush) - position(frozen),
        "route unchanged",
    )
    prior = outage.interrupt(cell, tmp, barrier) if outage else None
    assert promote(query, barrier, quorum=True, prior_receipt=prior) is None
    d.k(
        d.D,
        "patch",
        "service/postgres",
        "--type=merge",
        "-p",
        '{"spec":{"selector":{"instance":"standby"}}}',
    )
    assert route() == "standby"
    other("ALTER SYSTEM SET primary_conninfo = " + restore)
    other("SELECT pg_reload_conf()")
    replay(query, ("js-1", other))
    assert other(HISTORY) == barrier.history
    assert (
        query(
            "SELECT application_name FROM pg_stat_replication WHERE state='streaming'"
        )
        == "js-1"
    )
    for role in ("dispatcher", "scheduler"):
        d.scale(role, 2)
    if outage:
        d.rollout("api")
        outage.verify(tmp)
    else:
        d.scale("api", 2)
    ids.append(fork(job, "recovered"))
    cell.rebuild(tmp, pod="js-0", query=query, replicas=2)
    replay(query, ("js-1", other), ("west-0", cell.sql))
    assert query(HISTORY) == other(HISTORY) == cell.sql(HISTORY)
    for sql in (query, other, cell.sql):
        d.verify_runs(ids, sql)
    assert placement() == cell.volumes
    print("PASS stale promotion refused, all four histories match on three databases")


if __name__ == "__main__":
    p.run_drill(Domains, exercise, standbys=Domains.start_guests)
