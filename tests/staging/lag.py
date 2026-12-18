"""Exercise synchronous WAL receipt with delayed replay under continuous starts."""

import re
import time
from collections import Counter

import drill as d
import partition as p
from domains import Domains, placement, query, replay
from power import Guest

DB = "\\connect tessora\n"
COUNT = DB + "SELECT count(*) FROM wf.runs"
HISTORY = (
    DB
    + """
SELECT r.business_key,r.id,
 count(*) FILTER(WHERE event_type='RUN_COMPLETED'),
 count(*) FILTER(WHERE event_type='RUN_COMPLETED' AND payload->'output'='{"length":5,"text":"hello"}'::jsonb),
 count(*) FILTER(WHERE event_type='JOIN_RELEASED'),
 count(*) FILTER(WHERE event_type='TASK_SUCCEEDED'),
 count(DISTINCT payload->>'taskId') FILTER(WHERE event_type='TASK_SUCCEEDED'),
 count(*) FILTER(WHERE event_type='INCIDENT_OPENED'),
 sha256(convert_to(string_agg(to_jsonb(h)::text,',' ORDER BY h.id),'UTF8'))
 FROM wf.runs r JOIN wf.history h ON (r.tenant,r.ns,r.id)=(h.tenant,h.ns,h.run_id)
 WHERE r.tenant='acme' AND r.ns='staging' AND r.state='COMPLETED'
 GROUP BY r.business_key,r.id ORDER BY r.business_key,r.id
"""
)


def other(stmt):
    return query(stmt, "js-1")


def logs():
    return d.k(d.T, "logs", "job/load", "--tail=-1").splitlines()


def eligible(watermark):
    assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", watermark)
    return (
        query(f"""SELECT pg_is_in_recovery() AND
       pg_get_wal_replay_pause_state()='not paused' AND
       pg_last_wal_replay_lsn()>='{watermark}'::pg_lsn AND
       pg_last_wal_replay_lsn()>=pg_last_wal_receive_lsn()""")
        == "t"
    )


def reconcile(lines, baseline, history):
    assert len(lines) == 90
    accepted = {}
    codes = Counter()
    unconfirmed = {}
    for i, line in enumerate(sorted(lines)):
        key, sent, end, code, rid = line.split()
        assert int(end) >= int(sent)
        assert key == f"lag-{i:03d}" and abs(int(sent) - 1000 * i) < 1000
        codes[code] += 1
        if rid != "-":
            assert 200 <= int(code) < 300
            accepted[key] = rid
        else:
            unconfirmed[key] = code
            assert code == "0" or 500 <= int(code) < 600
    runs = {}
    for row in history.splitlines():
        key, rid, *counts, digest = row.split("|")
        assert (
            key not in runs and counts == ["1", "1", "1", "2", "2", "0"] and digest
        ), row
        runs[key] = rid
    assert baseline in runs.values()
    for key, code in unconfirmed.items():
        print(key, code, "committed" if key in runs else "absent")
    del runs[next(k for k, v in runs.items() if v == baseline)]
    assert runs.keys() <= {f"lag-{i:03d}" for i in range(90)}
    assert accepted.items() <= runs.items()
    assert len(set(runs.values())) == len(runs)
    print(
        "responses",
        dict(codes),
        "acknowledged",
        len(accepted),
        "unconfirmed committed",
        len(runs) - len(accepted),
        "absent",
        90 - len(runs),
    )


def exercise(cell, tmp, job):
    cell.current()
    cell.sql("""ALTER SYSTEM SET synchronous_standby_names = 'ANY 2 ("js-0","js-1")'""")
    cell.sql("SELECT pg_reload_conf()")
    d.wait(
        "both synchronous",
        lambda: (
            cell.sql("""SELECT count(*) FROM pg_stat_replication
      WHERE state='streaming' AND sync_state='quorum' AND application_name IN ('js-0','js-1')""")
            == "2"
        ),
    )
    assert (
        cell.sql(
            "SELECT current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'"
        )
        == "t"
    )
    d.launch(job, "baseline")
    baseline = d.finish("baseline")
    release = cell.sql(
        DB + "SELECT release_id FROM wf.runs WHERE id='" + baseline + "'"
    )
    cell.current()
    cell.check_streams(tmp, True, 0)
    container = job["spec"]["template"]["spec"]["containers"][0]
    container.update(image="tessora-load:drill", command=["/load"], args=[release])
    d.launch(job, "load")
    d.wait("initial starts", lambda: int(other(COUNT)) >= 6, 30)
    query("SELECT pg_wal_replay_pause()")
    d.wait(
        "replay paused",
        lambda: query("SELECT pg_get_wal_replay_pause_state()") == "paused",
    )
    frozen = int(query(COUNT))
    d.wait("20 more visible on js-1", lambda: int(other(COUNT)) >= frozen + 20, 35)
    watermark = cell.sql("SELECT pg_current_wal_flush_lsn()")
    assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", watermark)
    d.wait(
        "received " + watermark,
        lambda: (
            query(f"SELECT pg_last_wal_receive_lsn()>='{watermark}'::pg_lsn") == "t"
        ),
    )
    assert int(query(COUNT)) == frozen and not eligible(watermark)
    before = logs()
    print("pre-fault responses", dict(Counter(line.split()[3] for line in before)))
    assert sum(not line.endswith(" -") for line in before) >= 20
    print("starts before fault", len(before), "visible runs", frozen, int(other(COUNT)))
    start = time.monotonic()
    Guest.fence(cell)
    d.wait(
        "receiver disconnected",
        lambda: query("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
    )
    final, lag = query("""SELECT pg_last_wal_receive_lsn(),
     pg_wal_lsn_diff(pg_last_wal_receive_lsn(),pg_last_wal_replay_lsn())::bigint""").split(
        "|"
    )
    assert int(lag) > 0 and not eligible(watermark)
    print("promotion blocked at", final, "replay lag bytes", lag)
    cell.check_streams(tmp, False, None)
    resume = time.monotonic()
    query("SELECT pg_wal_replay_resume()")
    d.wait("final WAL replay", lambda: eligible(final))
    assert eligible(watermark)
    print("catch-up seconds", round(time.monotonic() - resume, 3))
    assert query("SELECT pg_promote(true,20)") == "t"
    assert query("SELECT pg_is_in_recovery()") == "f"
    d.k(
        d.D,
        "patch",
        "service/postgres",
        "--type=merge",
        "-p",
        '{"spec":{"selector":{"instance":"standby"}}}',
    )
    print("route switched seconds", round(time.monotonic() - start, 3))
    switched = logs()
    assert len(switched) > len(before)
    d.wait(
        "first further acknowledgement",
        lambda: any(not line.endswith(" -") for line in set(logs()) - set(switched)),
        30,
    )
    print("ack observed seconds", round(time.monotonic() - start, 3))
    d.k(d.T, "wait", "--for=condition=complete", "job/load", "--timeout=100s")
    lines = logs()
    assert len(lines) - len(switched) >= 10 and all(
        not line.endswith(" -") for line in sorted(lines)[-10:]
    )
    d.wait(
        "runs completed and published",
        lambda: (
            query(
                DB
                + """SELECT NOT EXISTS(SELECT FROM wf.runs WHERE state<>'COMPLETED')
    AND NOT EXISTS(SELECT FROM wf.outbox WHERE published_at IS NULL)"""
            )
            == "t"
        ),
    )
    history = query(HISTORY)
    assert int(query(COUNT)) == len(history.splitlines())
    assert int(query(DB + "SELECT count(*) FROM wf.outputs")) == 2 * len(
        history.splitlines()
    )
    reconcile(lines, baseline, history)
    cell.check_streams(tmp, False, 0)
    cell.rebuild(tmp, pod="js-0", query=query, replicas=2)
    replay(query, ("js-1", other), ("west-0", cell.sql))
    assert history == query(HISTORY) == other(HISTORY) == cell.sql(HISTORY)
    assert placement() == cell.volumes
    print("PASS sustained failover and identical histories on all three databases")


if __name__ == "__main__":
    p.run_drill(Domains, exercise, standbys=Domains.start_guests)
