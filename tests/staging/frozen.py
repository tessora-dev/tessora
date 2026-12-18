"""Verify external exclusion of a frozen writer before standby promotion."""

import json
import time
from concurrent.futures import ThreadPoolExecutor

import drill as d
import partition as p
from automatic import Automatic, reachable
from power import ssh


class Frozen(Automatic):
    def excluded(self):
        state = json.loads(
            self.manage("podman", "inspect", "--format", "{{json .State}}", self.cid)
        )
        return (
            state["Status"] == "exited"
            and state["Running"] is False
            and state["Pid"] == 0
            and state["ExitCode"] == 137
        )

    def fence(self):
        if [name for name, _ in self.events()] != ["armed"]:
            raise RuntimeError("guest watchdog not armed")
        admin = self.tunnel("127.0.0.1", self.pg)
        d.wait("management reachable", lambda: reachable(admin), 10)
        with ThreadPoolExecutor(max_workers=1) as pool:
            controller = pool.submit(
                ssh,
                "python3",
                "-",
                self.cid,
                self.ns + "-initial",
                str(self.pg),
                self.work,
                data=(d.HERE / "host_fence.py").read_text(),
            )

            def armed():
                if controller.done():
                    controller.result()
                    raise RuntimeError("controller exited before fault")
                return "armed" in ssh("ls", "-1", self.work).splitlines()

            d.wait("independent host watchdog armed", armed, 15)
            started = time.monotonic()
            ssh("podman", "kill", "--signal=STOP", self.cid)
            assert not reachable(admin)
            d.wait(
                "WAL receiver disconnected",
                lambda: p.standby("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
                20,
            )
            if self.excluded():
                raise RuntimeError("missed frozen-state check")
            assert (
                p.standby(
                    "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"
                )
                == "t"
            )
            print("promotion blocked while primary frozen")
            print(controller.result(timeout=30))
        d.wait("confirmed exit 137 and PID 0", self.excluded, 10)
        if [name for name, _ in self.events()] != ["armed"]:
            raise RuntimeError("guest fence intervened")
        self.check_streams(self.tmp, before=False)
        assert (
            p.standby(
                "SELECT pg_is_in_recovery() AND (SELECT count(*) FROM pg_stat_wal_receiver)=0"
            )
            == "t"
        )
        if not self.excluded():
            raise RuntimeError("lost host fence")
        print(
            "external fence and quorum verified", round(time.monotonic() - started, 3)
        )


def exercise(cell, tmp, job):
    cell.tmp = tmp
    ids = d.exercise(tmp, job, remote=cell)
    cell.image = p.Cell.image
    cell.rebuild(tmp)
    assert cell.sql("SELECT pg_is_in_recovery()") == "t"
    d.verify_runs(ids, cell.sql)
    print("PASS frozen writer fenced, replacement read-only")


if __name__ == "__main__":
    p.run_drill(Frozen, exercise)
