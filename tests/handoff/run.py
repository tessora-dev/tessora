"""Two physical Apple Silicon hosts. See tests/handoff/README.md."""

import argparse
import base64
import hashlib
import json
import os
import shlex
import subprocess as sp
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
OLD, NEW = "maintenance@1.0.0", "maintenance@1.1.0"


def require(ok, reason):
    if not ok:
        raise SystemExit(reason)


def exercise(ssh, tmp, binary):
    def receive():
        line = ssh.stdout.readline()
        require(line, "fixture disconnected")
        return json.loads(line)

    files = [Path("design/kernel.sql"), *sorted(Path("migrations").glob("*.sql"))]
    job = {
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


def main():
    parser = argparse.ArgumentParser()
    for arg in ("host", "identity", "hosts"):
        parser.add_argument("--" + arg, required=True)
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
            + shlex.join(
                ["python3", "-I", "-u", "-c", (HERE / "fixture.py").read_text()]
            )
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
                exercise(process, tmp, (tmp / "driver").read_bytes())
            finally:
                process.stdin.close()
            require(process.wait(timeout=15) == 0, "remote exit")
        print("PASS two-host Store handoff, fixture removed")


if __name__ == "__main__":
    main()
