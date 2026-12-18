"""Storage-side exclusion while friday cannot supply host or guest proof."""

import json
import re
import secrets
import socket
import subprocess as sp
import time

import drill as d
import partition as p
from blackout import Blackout
from hosts import SSH

SERVER = "tessora-disk:drill"
CLIENT = "localhost/tessora-disk:local"


def docker(*args):
    return d.run("docker", "--context", "orbstack", *args)


class Disk(Blackout):
    image = CLIENT

    def extra_args(self):
        return [self.export] if self.image == CLIENT else super().extra_args()

    def boot(self, mode):
        if mode == "initial":
            self.export = secrets.token_hex(24)
            self.volume = docker("volume", "create")
            assert re.fullmatch("[0-9a-f]{64}", self.volume)
            self.stack.callback(docker, "volume", "rm", self.volume)
            self.server = docker(
                "run",
                "-d",
                "--pull=never",
                "--name",
                self.ns + "-disk",
                "-v",
                self.volume + ":/disk",
                "-p",
                "127.0.0.1::10809",
                SERVER,
                self.export,
            )
            assert re.fullmatch("[0-9a-f]{64}", self.server)
            self.stack.callback(self.cleanup_disk)
            info = self.inspect_disk()
            self.port = int(
                info["NetworkSettings"]["Ports"]["10809/tcp"][0]["HostPort"]
            )
            d.wait("NBD export online", self.listening, 15)
            # Reverse forwarding carries only the virtual disk protocol.
            self.storage = sp.Popen(
                [
                    *SSH[:-1],
                    "-S",
                    "none",
                    "-oExitOnForwardFailure=yes",
                    "-N",
                    "-R",
                    f"127.0.0.1:{self.reverse}:127.0.0.1:{self.port}",
                    SSH[-1],
                ]
            )
            self.stack.callback(self.close, self.storage)
            print("disk server", self.server[:12], "volume", self.volume[:12])
        super().boot(mode)

    def cleanup_disk(self):
        if (
            docker("ps", "-aq", "--no-trunc", "--filter", "id=" + self.server)
            == self.server
        ):
            docker("rm", "-f", self.server)

    def inspect_disk(self):
        (info,) = json.loads(docker("container", "inspect", self.server))
        (mount,) = info["Mounts"]
        if (
            info["Id"] != self.server
            or info["Name"] != "/" + self.ns + "-disk"
            or mount["Name"] != self.volume
            or mount["Destination"] != "/disk"
            or not mount["RW"]
            or info["RestartCount"] != 0
            or info["HostConfig"]["RestartPolicy"]["Name"] != "no"
            or info["Config"]["Cmd"] != [self.export]
        ):
            raise RuntimeError("unexpected disk owner")
        return info

    def listening(self):
        try:
            with socket.create_connection(("127.0.0.1", self.port), timeout=1) as sock:
                return sock.recv(8) == b"NBDMAGIC"
        except OSError:
            return False

    def attached(self):
        return bool(
            docker("ps", "-aq", "--filter", "volume=" + self.volume)
            or docker("ps", "-aq", "--filter", "id=" + self.server)
        )

    def sealed_hash(self):
        if self.attached():
            raise RuntimeError("storage owner remains")
        if (
            self.listening()
            or docker("volume", "inspect", "--format", "{{.Name}}", self.volume)
            != self.volume
        ):
            raise RuntimeError("storage exclusion missing")
        digest = docker(
            "run",
            "--rm",
            "--network=none",
            "--read-only",
            "--entrypoint",
            "sha256sum",
            "-v",
            self.volume + ":/disk:ro",
            SERVER,
            "/disk/primary",
        ).split()[0]
        assert re.fullmatch("[0-9a-f]{64}", digest)
        return digest

    def revoke(self):
        if not self.inspect_disk()["State"]["Running"] or not self.attached():
            raise RuntimeError("disk server exited before revocation")
        print("promotion blocked while disk attached")
        docker("kill", self.server)
        state = self.inspect_disk()["State"]
        if (
            state["Status"] != "exited"
            or state["ExitCode"] != 137
            or state["Pid"] != 0
            or state["Running"]
        ):
            raise RuntimeError("unconfirmed disk server termination")
        docker("rm", self.server)
        self.digest = self.sealed_hash()
        print("export revoked, PID zero, detached disk SHA256", self.digest)

    def fence(self):
        assert not self.excluded()
        args = json.loads(
            self.manage("podman", "inspect", "--format", "{{json .Args}}", self.cid)
        )
        # Inspect the live QEMU device rather than relying on the image tag.
        live = self.manage("podman", "exec", self.cid, "cat", "/proc/1/cmdline").split(
            "\x00"
        )
        assert (
            self.export in args
            and f"file=nbd://127.0.0.1:{self.reverse}/{self.export},format=raw,if=virtio,cache=none,werror=report,rerror=report"
            in live
        )
        assert (
            self.sql(
                "SELECT current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'"
            )
            == "t"
        )
        self.sql(
            "CREATE TABLE public.fence_probe(id integer PRIMARY KEY); INSERT INTO public.fence_probe VALUES (1)"
        )
        d.wait(
            "local stale client sleeping",
            lambda: (
                self.sql(
                    "SELECT count(*) FROM pg_stat_activity WHERE application_name='stale-writer' AND wait_event='PgSleep'"
                )
                == "1"
            ),
            8,
        )
        p.barrier(self)
        assert p.standby("SELECT array_agg(id) FROM public.fence_probe") == "{1}"
        start = time.monotonic()
        self.manage("podman", "kill", "--signal=STOP", self.cid)
        self.close(self.master)
        assert not self.control.exists()
        self.blocked()
        self.revoke()
        self.close(self.storage)
        d.wait(
            "WAL receiver disconnected",
            lambda: p.standby("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
            15,
        )
        self.check_streams(self.tmp, before=False)
        self.blocked()
        assert self.sealed_hash() == self.digest
        print(
            "storage exclusion and quorum without host access",
            round(time.monotonic() - start, 3),
        )

    def thaw(self):
        assert not self.control.exists()
        assert p.standby("SELECT NOT pg_is_in_recovery()") == "t"
        self.connect()
        assert (
            self.manage("podman", "inspect", "--format", "{{.State.Status}}", self.cid)
            == "running"
        )
        self.manage("podman", "kill", "--signal=CONT", self.cid)

        def denied():
            log = self.manage("podman", "logs", self.cid)
            if "STALE WRITE ACKNOWLEDGED" in log:
                raise RuntimeError("stale writer acknowledged commit")
            return "STALE WRITE FAILED" in log and (
                "I/O error" in log or "Input/output error" in log
            )

        d.wait("thawed writer failed with disk I/O error", denied, 40)
        assert self.sealed_hash() == self.digest
        assert p.standby("SELECT array_agg(id) FROM public.fence_probe") == "{1}"
        print("old disk unchanged and only pre-failure marker present")
        if (
            self.manage("podman", "inspect", "--format", "{{.State.Status}}", self.cid)
            == "running"
        ):
            self.manage("podman", "kill", "--signal=KILL", self.cid)
        self.heal()


def exercise(cell, tmp, job):
    cell.tmp = tmp
    ids = d.exercise(tmp, job, remote=cell)
    cell.thaw()
    cell.image = p.Cell.image
    cell.rebuild(tmp)
    assert cell.sql("SELECT pg_is_in_recovery()") == "t"
    d.verify_runs(ids, cell.sql)
    print("PASS independent storage fencing and fresh standby")


if __name__ == "__main__":
    p.run_drill(Disk, exercise)
