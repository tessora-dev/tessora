"""Simultaneous frozen VM and loss of the drill's only SSH transport."""

import json
import secrets
import shlex
import socket
import subprocess as sp
import tempfile
import time
from pathlib import Path

import drill as d
import partition as p
from automatic import reachable
from frozen import Frozen, exercise
from hosts import SSH


def verify_receipt(receipt, cid, pid, nonce, cut_delay, outage):
    # Arming precedes STOP, which precedes disconnect. Bound the exit on
    # both sides of the outage without comparing clocks on different hosts.
    if not (
        receipt["cid"] == cid
        and receipt["nonce"] == nonce
        and receipt["pid"] == pid > 1
        and receipt["failures"] >= 3
        and cut_delay < 16 <= receipt["seconds"] <= receipt["since_armed"] < outage
    ):
        raise RuntimeError("invalid host fence receipt")


class Blackout(Frozen):
    def open(self, tmp):
        self.control = (
            Path(self.stack.enter_context(tempfile.TemporaryDirectory(dir="/tmp")))
            / "ssh"
        )
        self.connect()
        super().open(tmp)

    def connect(self):
        self.master = sp.Popen(
            [
                *SSH[:-1],
                "-M",
                "-N",
                "-oControlPersist=no",
                "-S",
                str(self.control),
                SSH[-1],
            ]
        )
        self.stack.callback(self.close, self.master)
        d.wait(
            "management channel ready",
            lambda: self.master.poll() is None and self.control.is_socket(),
            12,
        )

    def command(self, *opts):
        # If the multiplex socket disappears, prohibit SSH from dialing directly.
        return [
            *SSH[:-1],
            "-S",
            str(self.control),
            "-oControlMaster=no",
            "-oProxyCommand=/usr/bin/false",
            *opts,
            SSH[-1],
        ]

    def manage(self, *args, data=None):
        return d.run(*self.command(), shlex.join(args), data=data)

    def tunnel(self, remote, port, local=0):
        if not local:
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                local = sock.getsockname()[1]
        d.run(
            *self.command("-O", "forward", "-L", f"127.0.0.1:{local}:{remote}:{port}")
        )
        return local

    def blocked(self):
        try:
            self.excluded()
        except sp.CalledProcessError as exc:
            if exc.returncode != 255:
                raise
        else:
            raise RuntimeError("host was reachable during management outage")
        assert (
            p.standby(
                "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"
            )
            == "t"
        )
        assert (
            d.k(d.D, "get", "service/postgres", "-ojsonpath={.spec.selector.instance}")
            == "primary"
        )
        print("host proof unavailable, standby read only, service unchanged")

    def fence(self):
        assert [name for name, _ in self.events()] == ["armed"]
        admin = self.tunnel("127.0.0.1", self.pg)
        assert reachable(admin) and not self.excluded()
        pid = int(
            self.manage("podman", "inspect", "--format", "{{.State.Pid}}", self.cid)
        )
        nonce = secrets.token_hex(16)
        self.manage(
            "python3",
            "-",
            self.cid,
            self.ns + "-initial",
            str(self.pg),
            self.work,
            nonce,
            data=(d.HERE / "host_fence.py").read_text(),
        )
        d.wait(
            "detached controller armed",
            lambda: "armed" in self.manage("ls", "-1", self.work).splitlines(),
            10,
        )
        start = time.monotonic()
        self.manage("podman", "kill", "--signal=STOP", self.cid)
        self.close(self.master)
        cut = time.monotonic()
        assert not self.control.exists() and not reachable(admin)
        print("guest frozen and SSH closed", round(cut - start, 3))
        d.wait(
            "WAL receiver disconnected",
            lambda: p.standby("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
            15,
        )
        self.blocked()
        self.check_streams(self.tmp, before=False)
        time.sleep(max(0, cut + 23 - time.monotonic()))
        self.blocked()
        outage = time.monotonic() - cut
        print("management outage seconds", round(outage, 3))
        self.connect()
        receipt = json.loads(self.manage("cat", self.work + "/exit.json"))
        verify_receipt(receipt, self.cid, pid, nonce, cut - start, outage)
        print(
            "host pidfd exit",
            self.cid[:12],
            receipt["failures"],
            "failed probes",
            round(receipt["seconds"], 3),
            "seconds, from arming",
            round(receipt["since_armed"], 3),
        )
        if not self.excluded() or [name for name, _ in self.events()] != ["armed"]:
            raise RuntimeError("host exclusion not confirmed")
        self.heal()
        self.check_streams(self.tmp, before=False)
        if not self.excluded() or p.standby("SELECT pg_is_in_recovery()") != "t":
            raise RuntimeError("lost exclusion before promotion")
        print(
            "exit 137, PID zero and surviving quorum verified",
            round(time.monotonic() - start, 3),
        )


if __name__ == "__main__":
    p.run_drill(Blackout, exercise)
