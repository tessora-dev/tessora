"""Two physical Apple Silicon hosts. See tests/handoff/README.md."""

import argparse
import base64
import hashlib
import json
import os
import shlex
import subprocess as sp
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
OLD, NEW = "maintenance@1.0.0", "maintenance@1.1.0"


def require(ok, reason):
    if not ok:
        raise SystemExit(reason)


def exercise(ssh, tmp, binary, broker, ha):
    def receive():
        line = ssh.stdout.readline()
        require(line, "fixture disconnected")
        return json.loads(line)

    files = [Path("design/kernel.sql"), *sorted(Path("migrations").glob("*.sql"))]
    job = {
        "broker": broker,
        "binary": base64.b64encode(binary).decode(),
        "schema": "\n".join(f.read_text() for f in files),
    }
    print(json.dumps(job), file=ssh.stdin, flush=True)
    info = receive()
    digest = hashlib.sha256(binary).hexdigest()
    require(info["digest"] == digest, "binary drift")
    print("matching driver", digest, "PostgreSQL", info["version"])
    (tmp / "cert").write_text(info["pem"])
    dsn = (
        f"host={info['addr']} port={info['port']} user=runner dbname=handoff "
        f"password={info['password']} sslmode=verify-full sslrootcert=cert connect_timeout=5"
    )
    if ha:
        exercise_ha(ssh, tmp, dsn, info["broker"], receive)
        return
    if broker:
        exercise_broker(ssh, tmp, dsn, info["broker"], receive)
        return
    print(
        "host phase pack graph parent child runs attempts successes pending fired taskEvents timerEvents completions incidents quarantined history actions active"
    )
    old_state = None
    events = ["adopt", "stage", "activate", "stage", "activate"]
    for rev, phase, host, applied, fired in [
        (2, "begin", "A", 0, 0),
        (3, "adopt", "B", 0, 0),
        (3, "stale", "A", 0, 0),
        (3, "result", "B", 1, 0),
        (3, "ready-stale", "A", 1, 0),
        (3, "settle", "B", 1, 1),
        (4, "restart", "B", 1, 1),
        (5, "return", "A", 1, 1),
        (5, "retired", "B", 1, 1),
    ]:
        if host == "A":
            report = (
                sp.check_output(
                    ["./driver"],
                    cwd=tmp,
                    timeout=35,
                    input=json.dumps({"Phase": phase, "DSN": dsn}).encode(),
                    env={"TESSORA_HANDOFF": "ephemeral"},
                )
                .decode()
                .strip()
            )
        print("observe" if host == "A" else phase, file=ssh.stdin, flush=True)
        reply = receive()
        if host == "B":
            report = reply["report"]
        s = reply["state"]
        require(
            len(s) == 18
            and report.split() == [host, phase, OLD if host == "A" else NEW, s[2]],
            "missing phase or graph digest drift",
        )
        print(report, " ".join(s[3:]))
        expected = [
            "COMPLETED" if fired else "WAITING",
            "COMPLETED" if applied else "RUNNING",
            2,
            1,
            applied,
            1 - fired,
            fired,
            applied,
            fired,
            applied + fired,
            0,
            applied,
        ]
        require(s[3:15] == list(map(str, expected)), "unexpected run or event counts")
        require(
            s[16:] == [",".join(events[:rev]), NEW if rev in (3, 4) else OLD],
            "pack history drift",
        )
        if old_state:
            require(old_state[:3] == s[:3], "parent, release or digest changed")
            if phase not in ("result", "settle"):
                require(old_state[:16] == s[:16], "unexpected workflow progress")
        old_state = s
    print("stop", file=ssh.stdin, flush=True)
    require(receive() == {"clean": True}, "cleanup not confirmed")


def exercise_broker(ssh, tmp, dsn, auth, receive):
    previous = None
    first = None
    for phase, host, revision, epoch, late, won, done in [
        ("publisher-exit", "A", 2, 0, 0, 0, 0),
        ("first-worker", "A", 2, 1, 0, 0, 0),
        ("activate", "B", 3, 1, 0, 0, 0),
        ("redrive", "B", 3, 1, 0, 0, 0),
        ("blocked-pull", "A", 3, 1, 0, 0, 0),
        ("claim-race", "A", 3, 1, 0, 0, 0),
        ("replacement", "B", 3, 2, 0, 0, 0),
        ("late-result", "B", 3, 2, 1, 0, 0),
        ("commit-exit", "B", 3, 2, 1, 1, 0),
        ("replay", "A", 3, 2, 1, 1, 0),
        ("resume", "B", 4, 2, 1, 1, 1),
        ("back", "A", 5, 2, 1, 1, 1),
    ]:
        if phase == "redrive":
            # Real database clock. Do not edit expiry, epoch or dispatch.
            time.sleep(61)
        if phase == "replay":
            time.sleep(4)
        if host == "A":
            proc = sp.run(
                ["./driver"],
                check=False,
                cwd=tmp,
                timeout=35,
                env={"TESSORA_HANDOFF": "ephemeral"},
                input=json.dumps({**auth, "DSN": dsn, "Phase": phase}).encode(),
            )
            require(
                proc.returncode
                == {"publisher-exit": 73, "first-worker": 74}.get(phase, 0),
                f"{phase} exit {proc.returncode}",
            )
        print("observe" if host == "A" else phase, file=ssh.stdin, flush=True)
        reply = receive()
        state, lease = reply["state"], reply["leases"]
        require(len(state) == 18 and len(lease) == 14, "fixture cardinality")
        print(
            host,
            phase,
            "runs",
            *state[3:5],
            "task",
            lease[2],
            "epoch",
            lease[3],
            "expired",
            lease[4],
            "outputs",
            lease[6],
            "late",
            lease[10],
            "history",
            state[15],
            "active",
            state[17],
        )
        queued = phase in ("redrive", "blocked-pull", "claim-race")
        if epoch == 0:
            first = (state[:3], lease[:2])
        require(
            first[0] == state[:3]
            and first[1][0] == lease[0]
            and (first[1][1] == lease[1]) == (epoch < 2 and not queued),
            "identity or dispatch drift",
        )
        expected = [
            "COMPLETED" if done else "WAITING",
            "COMPLETED" if won else "RUNNING",
            2,
            epoch,
            won,
            1 - done,
            done,
            won,
            done,
            won + done,
            0,
            0,
        ]
        require(
            state[3:15] == list(map(str, expected)), f"{phase} run counts {state[3:15]}"
        )
        require(
            state[16:]
            == [
                ",".join(
                    ["adopt", "stage", "activate", "stage", "activate"][:revision]
                ),
                OLD if revision in (2, 5) else NEW,
            ],
            "pack history drift",
        )
        expired = int(epoch == 2 or queued)
        expected = [
            "SUCCEEDED" if won else ("RUNNING" if epoch and not queued else "QUEUED"),
            epoch,
            expired,
            int(bool(epoch) and not won and not queued),
            won,
            won,
            expired,
            epoch,
            late,
            won,
            epoch + int(queued),
            int(epoch == 0),
        ]
        require(
            lease[2:] == list(map(str, expected)), f"{phase} lease counts {lease[2:]}"
        )
        if phase in (
            "activate",
            "blocked-pull",
            "claim-race",
            "late-result",
            "replay",
            "back",
        ):
            require(previous[:16] == state[:16], f"{phase} advanced history")
        previous = state
    print("stop", file=ssh.stdin, flush=True)
    require(receive() == {"clean": True}, "cleanup not confirmed")
    print(
        "PASS two active workers and a fenced worker, expired lease rejected, committed result redelivered and ACKed"
    )


def exercise_ha(ssh, tmp, dsn, auth, receive):
    def invoke(phase):
        cfg = dict(
            auth,
            Phase=phase,
            DSN=dsn + f" target_session_attrs=read-write application_name={phase}",
        )
        return (
            sp.check_output(
                ["./driver"],
                input=json.dumps(cfg).encode(),
                cwd=tmp,
                env={"TESSORA_HANDOFF": "ephemeral"},
                timeout=35,
            )
            .decode()
            .strip()
        )

    require(invoke("ha-start") in ("js1", "js2", "js3"), "no initial quorum")
    print("activate", file=ssh.stdin, flush=True)
    report = receive()
    s = report["state"]
    require(
        len(s) == 20
        and s[7:]
        == [
            "1",
            "WAITING",
            "RUNNING",
            "1",
            "0",
            "6",
            "0",
            "0",
            "0",
            "0",
            "0",
            "t",
            OLD,
        ],
        "unexpected initial state",
    )
    print(
        "R3 downgrade and read-only pulls refused, live epoch 1 renewed, primary stopped, promoted at WAL lower bound",
        report["wal"],
        "RESULTS",
        report["old"],
        "->",
        report["new"],
        "elapsed seconds",
        report["seconds"],
    )
    require(receive() == {"first": "B"}, "first delivery did not block")
    require(invoke("ha-a") == "ha-a acked 2", "redelivery failed")
    print("finish", file=ssh.stdin, flush=True)
    final = receive()
    a, d = final["applied"], final["done"]
    require(s[:8] == a[:8] == d[:8], "identity drift")
    require(
        a[8:]
        == ["WAITING", "COMPLETED", "1", "1", "8", "1", "0", "0", "1", "1", "t", NEW],
        "unexpected result disposition",
    )
    require(
        d[8:]
        == [
            "COMPLETED",
            "COMPLETED",
            "1",
            "1",
            "12",
            "1",
            "1",
            "0",
            "1",
            "1",
            "t",
            NEW,
        ],
        "unexpected final disposition",
    )
    print(
        "PASS B held receipt, A blocked on B, sequence 1 delivered twice, ACK floor 1, one success, one output, one timer, history 6/8/12, zero incidents"
    )
    print("stop", file=ssh.stdin, flush=True)
    require(receive() == {"clean": True}, "cleanup")


def remote_source(ha):
    source = (HERE / "fixture.py").read_text()
    if not ha:
        return source
    # Transfer exactly the two reviewed helper modules alongside the driver.
    return f"""import tempfile,sys
from pathlib import Path
with tempfile.TemporaryDirectory(prefix='tessora-code-',dir='/private/tmp') as folder:
    Path(folder,'fixture.py').write_text({source!r})
    Path(folder,'ha_fixture.py').write_text({(HERE / "ha_fixture.py").read_text()!r})
    sys.path.insert(0,folder)
    import ha_fixture
    ha_fixture.main()
"""


def main():
    parser = argparse.ArgumentParser()
    for arg in ("host", "identity", "hosts"):
        parser.add_argument("--" + arg, required=True)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--broker", action="store_true")
    mode.add_argument("--ha", action="store_true")
    args = parser.parse_args()
    os.umask(0o077)
    with tempfile.TemporaryDirectory() as folder:
        tmp = Path(folder)
        sp.run(
            ["go", "build", "-trimpath", "-o", tmp / "driver", "./tests/handoff"],
            check=True,
        )
        command = (
            "export PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin; "
            + shlex.join(["python3", "-I", "-u", "-c", remote_source(args.ha)])
        )
        options = [
            "BatchMode=yes",
            "IdentitiesOnly=yes",
            "StrictHostKeyChecking=yes",
            "UpdateHostKeys=no",
            "ForwardAgent=no",
            "ClearAllForwardings=yes",
            "ConnectTimeout=8",
            "ServerAliveInterval=10",
            "ServerAliveCountMax=3",
            "PreferredAuthentications=publickey",
            "GlobalKnownHostsFile=/dev/null",
            f'UserKnownHostsFile="{Path(args.hosts).resolve()}"',
        ]
        ssh = ["ssh", "-4", "-T", "-F", "/dev/null", "-i", args.identity]
        for opt in options:
            ssh.extend(["-o", opt])
        with sp.Popen(
            [*ssh, "--", args.host, command], stdin=sp.PIPE, stdout=sp.PIPE, text=True
        ) as process:
            try:
                exercise(
                    process, tmp, (tmp / "driver").read_bytes(), args.broker, args.ha
                )
            finally:
                process.stdin.close()
            require(process.wait(timeout=15) == 0, "remote exit")
        print("PASS two-host handoff, fixture removed")


if __name__ == "__main__":
    main()
