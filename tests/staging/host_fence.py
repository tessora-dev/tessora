"""Run on friday outside the disposable VM. No guest commands or credentials."""

import json
import os
import re
import select
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path


def inspect(cid, name):
    raw = subprocess.check_output(["podman", "container", "inspect", cid], timeout=5)
    (obj,) = json.loads(raw)
    if (
        obj["Id"] != cid
        or obj["Name"] != name
        or obj["RestartCount"] != 0
        or obj["HostConfig"]["RestartPolicy"]["Name"] != "no"
    ):
        raise RuntimeError("unexpected VM identity or restart")
    return obj["State"]


def responding(port):
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=1) as sock:
            sock.sendall(bytes.fromhex("0000000804d2162f"))
            return sock.recv(1) == b"S"
    except (ConnectionError, TimeoutError):
        return False


def supervise(cid, name, port, work):
    if not re.fullmatch("[0-9a-f]{64}", cid) or not re.fullmatch(
        "tessora-drill-[0-9a-f]{12}-initial", name
    ):
        raise ValueError("requires disposable VM")
    if work.parent != Path.home() or not re.fullmatch(
        r"\.tessora-vm\.\w{10}", work.name
    ):
        raise ValueError("unexpected guest directory")
    pid = inspect(cid, name)["Pid"]
    if pid <= 1:
        raise RuntimeError("no live guest")
    # Pin the process before checking its identity again. Never signal by PID.
    fd = os.pidfd_open(pid)
    proc = Path("/proc") / str(pid)
    if (
        not (proc / "comm").read_text().startswith("qemu-system")
        or inspect(cid, name)["Pid"] != pid
    ):
        raise RuntimeError("guest changed")

    def stopped():
        return (proc / "stat").read_text().rsplit(")", 1)[1].split()[0] == "T"

    if stopped() or not responding(port):
        raise RuntimeError("unhealthy before injection")
    armed = time.monotonic()
    (work / "armed").touch(exist_ok=False)
    deadline = time.monotonic() + 45
    while not stopped():
        if time.monotonic() > deadline:
            raise RuntimeError("no freeze observed")
        time.sleep(0.1)
    start = time.monotonic()
    failures = 0
    while time.monotonic() - start < 16:
        if not stopped() or responding(port):
            raise RuntimeError("freeze interrupted")
        failures += 1
        time.sleep(0.5)
    if failures < 3 or inspect(cid, name)["Pid"] != pid or not stopped():
        raise RuntimeError("ambiguous target")
    signal.pidfd_send_signal(fd, signal.SIGKILL)
    if not select.select([fd], [], [], 5)[0]:
        raise RuntimeError("missing exit notification")
    exited = time.monotonic()
    elapsed = exited - start
    os.close(fd)
    print(
        "pidfd confirmed exit",
        cid[:12],
        "failed probes",
        failures,
        "seconds",
        round(elapsed, 3),
    )
    return {
        "cid": cid,
        "pid": pid,
        "failures": failures,
        "seconds": elapsed,
        "since_armed": exited - armed,
    }


if __name__ == "__main__":
    args = (sys.argv[1], sys.argv[2], int(sys.argv[3]), Path(sys.argv[4]))
    if len(sys.argv) == 5:
        supervise(*args)
    else:
        nonce = sys.argv[5]
        if not re.fullmatch("[0-9a-f]{32}", nonce):
            raise ValueError("invalid drill nonce")
        if os.fork():
            sys.exit(0)
        os.setsid()
        with open(os.devnull, "r+b") as null:
            for stream in range(3):
                os.dup2(null.fileno(), stream)
        receipt = supervise(*args)
        receipt["nonce"] = nonce
        work = args[3]
        pending = work / "exit.pending"
        with pending.open("x") as out:
            json.dump(receipt, out)
            out.flush()
            os.fsync(out.fileno())
        pending.rename(work / "exit.json")
