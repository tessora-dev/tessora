"""Guest-local PostgreSQL fencing during complete loss of the guest NIC."""

import re
import socket
import time

import drill as d
import partition as p
from power import ssh


class Automatic(p.Cell):
    image = "localhost/tessora-autofence:local"

    def start_primary(self, args):
        args.extend(
            ["-c", "wal_receiver_status_interval=1s", "-c", "wal_receiver_timeout=10s"]
        )
        super().start_primary(args)

    def events(self):
        log = ssh("podman", "logs", self.cid)
        return re.findall(r"(?:WATCH|FAULT) (\w+) (\d+\.\d+)", log)


def reachable(port):
    # PostgreSQL SSLRequest. A TCP connect alone only reaches the forwarder.
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=2) as sock:
            sock.sendall(bytes.fromhex("0000000804d2162f"))
            return sock.recv(1) == b"S"
    except (TimeoutError, ConnectionError):
        return False


def exercise(cell, tmp, job):
    ids, remote = p.baseline(cell, tmp, job)
    admin = cell.tunnel("127.0.0.1", cell.pg)
    d.wait("management reachable", lambda: reachable(admin), 10)
    assert [name for name, _ in cell.events()] == ["armed"]
    # The signal starts the independent fault timer. No administrator
    # command or host inspection is used until the NIC comes back.
    cell.sql("CREATE TABLE public.inject_loss (id integer)")
    d.wait("management lost", lambda: not reachable(admin), 12)
    d.wait(
        "WAL receiver disconnected",
        lambda: p.standby("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
        20,
    )
    assert (
        p.standby(
            "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"
        )
        == "t"
    )
    time.sleep(4)
    with d.admin(tmp) as cli:
        p.probe(cli, "majority", True)
    assert not reachable(admin)
    print("standby read only, management still unavailable")
    d.wait("management restored", lambda: reachable(admin), 55)
    events = cell.events()
    print("guest monotonic seconds", events)
    assert [name for name, _ in events] == [
        "armed",
        "down",
        "expired",
        "evicted",
        "fenced",
        "up",
    ]
    _, down, expired, evicted, fenced, up = [float(t) for _, t in events]
    assert down < expired <= evicted <= fenced < up
    print("automatic fence seconds", round(fenced - down, 3))
    p.verify_fence(cell)
    d.wait(
        "streaming restored",
        lambda: p.standby("SELECT status FROM pg_stat_wal_receiver") == "streaming",
    )
    p.release(cell, tmp)
    p.probe(remote, "rejoined", True)
    d.launch(job, "healed")
    ids.append(d.finish("healed"))
    cell.check_streams(tmp, True, 0, markers=3)
    assert [name for name, _ in cell.events()] == [name for name, _ in events] + [
        "rearmed"
    ]
    print("watchdog rearmed")
    d.verify_runs(ids, cell.sql)
    print("PASS automatic fencing without management connectivity")


if __name__ == "__main__":
    p.run_drill(Automatic, exercise)
