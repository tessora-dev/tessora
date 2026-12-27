"""Power loss of a disposable KVM guest only. Neither physical host is stopped."""

import contextlib
import json
import re
import shlex
import shutil
import subprocess as sp
import tempfile
import time
from pathlib import Path

import drill as d
from hosts import SSH, Friday

IMAGE = "localhost/tessora-drill-vm:local"


def ssh(*args, data=None):
    return d.run(*SSH, shlex.join(args), data=data)


class Guest(Friday):
    image = IMAGE
    expose_client = False
    manage = staticmethod(ssh)

    def open(self, tmp):
        self.ready()
        self.work = ssh("mktemp", "-d", ".tessora-vm.XXXXXXXXXX")
        if not re.fullmatch(r"\.tessora-vm\.[a-zA-Z0-9]{10}", self.work):
            raise RuntimeError("invalid temporary guest path")
        self.stack.callback(ssh, "rm", "-rf", "--", self.work)
        self.work = ssh("realpath", self.work)
        self.conf = (d.HERE / "nats.conf").read_text()
        identity = Path(tmp) / "identity"
        identity.mkdir()
        for name in [
            "ca.crt",
            "postgres.key",
            "postgres.crt",
            "replica.crt",
            "replica.key",
            "broker.crt",
            "broker.key",
        ]:
            shutil.copy(Path(tmp) / name, identity / name.replace("broker.", "tls."))
        passive = re.sub(
            r"routes: \[.*?\]",
            "routes: [nats://127.0.0.1:6222]",
            self.conf,
            flags=re.DOTALL,
        )
        (identity / "nats.conf").write_text(passive)
        (identity / "hba").write_text(
            "local all all trust\nhostssl postgres,tessora postgres 10.0.2.2/32 cert\nhostssl replication replica all cert\nhostssl tessora migration,api,scheduler,dispatcher all cert\n"
        )
        creds = sp.check_output(
            ["tar", "--no-xattrs", "-C", tmp, "-cf", "-", "identity"]
        )
        sp.run(
            [*SSH, shlex.join(["tar", "-C", self.work, "-xf", "-"])],
            input=creds,
            check=True,
            timeout=30,
        )
        ports = ssh(
            "python3",
            "-c",
            "import socket; a=[socket.socket() for _ in range(4)]; [s.bind(('127.0.0.1',0)) for s in a]; print(*(s.getsockname()[1] for s in a))",
        )
        self.pg, self.route, self.reverse, self.client = map(int, ports.split())
        self.boot("initial")

    def extra_args(self):
        return [str(self.client)] if self.expose_client else []

    def boot(self, mode):
        self.cid = ssh(
            "podman",
            "run",
            "-d",
            "--pull=never",
            "--network=host",
            "--device=/dev/kvm",
            "--name",
            self.ns + "-" + mode,
            "-v",
            self.work + ":/work",
            self.image,
            mode,
            str(self.pg),
            str(self.route),
            str(self.reverse),
            *self.extra_args(),
        )
        if not re.fullmatch("[0-9a-f]{64}", self.cid):
            raise RuntimeError("unknown guest ID")
        self.stack.callback(ssh, "podman", "rm", "-f", self.cid)
        print("guest", mode, self.cid[:12])

        def up():
            if (
                ssh("podman", "inspect", "--format", "{{.State.Status}}", self.cid)
                != "running"
            ):
                raise RuntimeError("guest exited")
            return "ready to accept" in ssh("podman", "logs", "--tail", "100", self.cid)

        try:
            d.wait("guest database", up, 70)
            assert self.sql("select pg_is_in_recovery()") == (
                "t" if mode == "reseed" else "f"
            )
        except Exception:
            print(ssh("podman", "logs", "--tail", "20", self.cid))
            raise

    def sql(self, stmt):
        return self.manage(
            "podman",
            "exec",
            "-i",
            self.cid,
            "psql",
            "-XqAt",
            "-v",
            "ON_ERROR_STOP=1",
            "-d",
            f"host=postgres.data.svc hostaddr=127.0.0.1 port={self.pg} dbname=postgres user=postgres sslmode=verify-full sslrootcert=/work/identity/ca.crt sslcert=/work/identity/postgres.crt sslkey=/work/identity/postgres.key connect_timeout=5",
            data=stmt,
        )

    def start_primary(self, args):
        self.connect_cell(self.conf)

    def forward(self, pod, port):
        return self.tunnel("127.0.0.1", self.pg if port == 5432 else self.route)

    def fence(self):
        if not ssh("podman", "exec", self.cid, "cat", "/proc/1/comm").startswith(
            "qemu-system"
        ):
            raise RuntimeError("expected a disposable QEMU process")
        ssh("podman", "kill", "--signal=KILL", self.cid)
        state = json.loads(
            ssh("podman", "inspect", "--format", "{{json .State}}", self.cid)
        )
        if state["Running"] or state["Pid"] or state["ExitCode"] != 137:
            raise RuntimeError("guest power loss not proven")
        print("QEMU SIGKILL confirmed, exit 137, PID 0")

    def rebuild(self, tmp, *, pod="standby-0", query=None, replicas=1):
        # TCP is loopback-only at both ends. PostgreSQL verifies the server
        # name independently of the address provided by the virtual network.
        def forward(port=""):
            pf = sp.Popen(
                [
                    *d.K,
                    "-n",
                    d.D,
                    "port-forward",
                    "--address=127.0.0.1",
                    "pod/" + pod,
                    f"{port}:5432",
                ],
                stdout=sp.PIPE,
                text=True,
            )
            self.stack.callback(self.close, pf)
            line = pf.stdout.readline()
            match = re.search(r"127.0.0.1:(\d+)", line)
            if not match:
                raise RuntimeError("could not establish loopback replication listener")
            return pf, int(match[1])

        pf, port = forward()
        reverse = sp.Popen(
            [
                *SSH[:-1],
                "-oExitOnForwardFailure=yes",
                "-N",
                "-R",
                f"127.0.0.1:{self.reverse}:127.0.0.1:{port}",
                SSH[-1],
            ]
        )
        self.stack.callback(self.close, reverse)
        self.boot("reseed")
        # kubectl can exit on the base backup client's TCP reset. Restore
        # only the listener. The WAL receiver owns its own reconnect and LSN.
        retries = 0

        def streaming():
            nonlocal pf, retries
            if reverse.poll() is not None:
                raise RuntimeError("reverse SSH tunnel exited")
            if pf.poll() is not None:
                if retries >= 3:
                    raise RuntimeError("replication listener repeatedly exited")
                retries += 1
                print("restoring replication listener", retries)
                pf, _ = forward(port)
            return (query or (lambda stmt: d.sql(stmt, "standby")))(
                "SELECT count(*) FROM pg_stat_replication WHERE state='streaming'"
            ) == str(replicas)

        d.wait("reverse replication streaming", streaming, 45)
        self.check_streams(tmp, before=True, messages=0)

    def failback(self, tmp, job, ids):
        self.rebuild(tmp)
        d.scale("dispatcher", 0)
        d.launch(job, "canary-return")
        queued = "\\connect tessora\nSELECT count(*) FROM wf.outbox WHERE published_at IS NULL"
        d.wait("two unpublished on OrbStack", lambda: d.sql(queued, "standby") == "2")
        # Quiesce the remaining application writers before capturing the barrier.
        for role in ["scheduler", "api"]:
            d.scale(role, 0)
        lsn = d.sql("SELECT pg_current_wal_flush_lsn()", "standby")
        assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", lsn)
        d.wait(
            "guest replayed " + lsn,
            lambda: (
                self.sql(
                    "SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='"
                    + lsn
                    + "'::pg_lsn"
                )
                == "t"
            ),
        )
        assert self.sql(queued) == "2"
        start = time.monotonic()
        d.k(d.D, "scale", "sts/standby", "--replicas=0")
        d.wait(
            "OrbStack writer stopped",
            lambda: not d.k(d.D, "get", "pod", "-l", "instance=standby", "-oname"),
            30,
        )
        assert (
            d.run(
                *d.K,
                "get",
                "node",
                "orbstack",
                '-ojsonpath={.status.conditions[?(@.type=="Ready")].status}',
            )
            == "True"
        )
        assert self.sql("SELECT pg_promote(true,20)") == "t"
        assert self.sql("SELECT pg_is_in_recovery()") == "f"
        d.k(
            d.D,
            "patch",
            "service/postgres",
            "--type=merge",
            "-p",
            '{"spec":{"selector":{"instance":"primary"}}}',
        )
        print("reverse promotion and service patch", round(time.monotonic() - start, 3))
        for role in ["api", "scheduler", "dispatcher"]:
            d.scale(role, 2)
        ids.append(d.finish("canary-return"))
        d.launch(job, "canary-final")
        ids.append(d.finish("canary-final"))
        assert len(ids) == 6
        d.verify_runs(ids, self.sql)
        self.check_streams(tmp, before=True, messages=0)
        print("PASS guest loss, quorum recovery and reverse cutover")


def main():
    if not __debug__:
        raise RuntimeError("assertions required")
    docs = d.render()
    with (
        d.isolated(),
        tempfile.TemporaryDirectory() as tmp,
        contextlib.ExitStack() as stack,
    ):
        guest = Guest(stack)
        d.credentials(
            tmp, [o["metadata"]["name"] for o in docs if o["kind"] == "ServiceAccount"]
        )
        guest.open(tmp)
        d.database(remote=guest)
        with d.admin(tmp) as cli:
            d.streams(cli, tmp)
        job = d.deploy(docs, primary_sql=guest.sql)
        ids = d.exercise(tmp, job, remote=guest)
        guest.failback(tmp, job, ids)


if __name__ == "__main__":
    main()
