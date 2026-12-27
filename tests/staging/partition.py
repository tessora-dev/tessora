"""Two disposable guests. Never change a physical host's network or power."""

import contextlib
import json
import re
import subprocess as sp
import tempfile
import time
from pathlib import Path

import drill as d
from power import Guest

LOCAL = "tessora-majority:drill"


class Cell(Guest):
    image = "localhost/tessora-minority:local"
    expose_client = True

    def forward(self, pod, port):
        remote = self.pg if port == 5432 else self.route
        local = self.tunnel("127.0.0.1", remote)
        self.links.append((remote, local))
        return local

    def local_brokers(self, conf, args):
        configs = {}
        for i, name in enumerate(["zero", "one"]):
            peer = 6223 - i
            text = conf.replace("$POD_NAME", f"js-{i}").replace(
                "/store", f"/store/js-{i}"
            )
            text = text.replace("port: 4222", f"port: {4222 + i}").replace(
                "port: 6222", f"port: {6222 + i}"
            )
            configs[name + ".conf"] = re.sub(
                r"routes: \[.*?\]",
                f"routes: [nats://127.0.0.1:{peer},nats://10.0.2.2:6224]",
                text,
                flags=re.DOTALL,
            )
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "nats"},
                "data": configs,
            },
        )

        def vm(ns, obj):
            spec = obj["spec"]
            spec["replicas"] = 1
            spec["template"]["spec"]["terminationGracePeriodSeconds"] = 4
            c = spec["template"]["spec"]["containers"][0]
            c.pop("command")
            c["image"] = LOCAL
            c["resources"]["limits"] = {"cpu": "3", "memory": "1Gi"}
            c["readinessProbe"] = {
                "exec": {"command": ["sh", "-c", 'kill -0 "$(cat /tmp/guest.pid)"']},
                "periodSeconds": 2,
                "failureThreshold": 1,
            }
            d.create(ns, obj)

        d.stateful("js", "nats", args, "broker", "nats", submit=vm)
        d.k(d.D, "rollout", "status", "sts/js", "--timeout=60s")
        d.wait(
            "majority guest booted",
            lambda: "Server is ready" in d.k(d.D, "logs", "js-0"),
            60,
        )

    def start_primary(self, args):
        self.links = []
        super().start_primary(args)

    def cut(self):
        assert len(self.tunnels) == 2
        for proc in self.tunnels:
            self.close(proc)
        self.tunnels.clear()

    def heal(self):
        for remote, local in self.links:
            self.tunnel("127.0.0.1", remote, local)


def run_drill(cell_type, scenario, *, standbys=None):
    if not __debug__:
        raise RuntimeError("assertions required")
    docs = d.render()
    with (
        d.isolated(),
        tempfile.TemporaryDirectory() as tmp,
        contextlib.ExitStack() as stack,
    ):
        d.run("go", "build", "-o", str(Path(tmp) / "probe"), "./tests/staging/probe")
        cell = cell_type(stack)
        d.credentials(
            tmp,
            [o["metadata"]["name"] for o in docs if o["kind"] == "ServiceAccount"],
            virtual_router=True,
        )
        cell.open(tmp)
        d.database(remote=cell, standbys=standbys)
        with d.admin(tmp) as cli:
            # Allow initial metadata election under software emulation.
            d.streams([*cli, "--timeout=20s"], tmp)
        cell.check_streams(tmp, True, 0)
        print("READY")
        job = d.deploy(docs, primary_sql=cell.sql)
        scenario(cell, tmp, job)


def standby(stmt):
    return d.sql(stmt, "standby")


def probe(cli, marker, expect_ack, *, unrouted=False):
    directory = Path(cli[2].removeprefix("--tlsca=")).parent
    print(
        d.run(
            str(directory / "probe"),
            cli[1].removeprefix("--server="),
            str(directory),
            marker,
            "ack" if expect_ack else "unrouted" if unrouted else "blocked",
        )
    )


def barrier(cell):
    lsn = cell.sql("SELECT pg_current_wal_flush_lsn()")
    assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", lsn)
    d.wait(
        "standby replayed " + lsn,
        lambda: (
            standby(
                "SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='"
                + lsn
                + "'::pg_lsn"
            )
            == "t"
        ),
    )


def fence(cell):
    cell.sql(
        "ALTER DATABASE tessora ALLOW_CONNECTIONS false; SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='tessora'"
    )
    verify_fence(cell)


def verify_fence(cell):
    assert (
        cell.sql(
            "SELECT NOT datallowconn AND NOT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname='tessora') FROM pg_database WHERE datname='tessora'"
        )
        == "t"
    )
    try:
        cell.sql("\\connect tessora\nSELECT 1")
    except sp.CalledProcessError:
        assert cell.sql("SELECT NOT pg_is_in_recovery()") == "t"
    else:
        raise RuntimeError("fenced database accepted connection")
    assert (
        standby(
            "SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'"
        )
        == "t"
    )
    print("primary admission closed, standby read only")


def release(cell, tmp):
    barrier(cell)
    cell.check_streams(tmp, True, 0, markers=2)
    assert (
        standby("SELECT NOT datallowconn FROM pg_database WHERE datname='tessora'")
        == "t"
    )
    cell.sql("ALTER DATABASE tessora ALLOW_CONNECTIONS true")
    barrier(cell)
    print("admission restored after quorum and WAL replay")


def vm(*args):
    return d.k(d.D, "exec", "js-0", "--", *args)


def baseline(cell, tmp, job):
    ids = []
    d.launch(job, "baseline")
    ids.append(d.finish("baseline"))
    monitor = cell.tunnel("127.0.0.1", cell.client)
    with d.admin(tmp) as cli:
        remote = [*cli]
        remote[1] = "--server=tls://127.0.0.1:" + str(monitor)
        cfg = Path(tmp) / "check.json"
        cfg.write_text(
            json.dumps(
                {
                    "name": "CHECK",
                    "subjects": ["probe.write"],
                    "storage": "file",
                    "num_replicas": 3,
                }
            )
        )
        d.run(*cli, "stream", "add", "CHECK", "--config", cfg, "--defaults")
        probe(remote, "baseline", True)
    cell.check_streams(tmp, True, 0, markers=1)
    cell.tunnels.pop()  # separate monitor survives the data-plane cut
    barrier(cell)
    return ids, remote


def exercise(cell, tmp, job):
    ids, remote = baseline(cell, tmp, job)
    cell.cut()
    print("database and route tunnels disconnected")
    d.wait(
        "WAL receiver disconnected",
        lambda: standby("SELECT count(*) FROM pg_stat_wal_receiver") == "0",
    )
    fence(cell)
    time.sleep(10)
    probe(remote, "isolated", False)
    with d.admin(tmp) as cli:
        probe(cli, "majority", True)
    cell.heal()
    d.wait(
        "streaming restored",
        lambda: standby("SELECT status FROM pg_stat_wal_receiver") == "streaming",
    )
    release(cell, tmp)
    probe(remote, "rejoined", True)
    d.launch(job, "healed")
    ids.append(d.finish("healed"))

    for role in ["worker-echo", "worker-length"]:
        d.scale(role, 0)
    d.launch(job, "queued")
    d.wait(
        "two published",
        lambda: (
            cell.sql(
                "\\connect tessora\nSELECT count(*) FROM wf.tasks t JOIN wf.outbox o ON (t.tenant,t.ns,t.dispatch_id)=(o.tenant,o.ns,o.id) WHERE t.state='QUEUED' AND o.published_at IS NOT NULL"
            )
            == "2"
        ),
    )
    cell.check_streams(tmp, True, 2, markers=3)
    barrier(cell)
    pid = vm("cat", "/tmp/guest.pid")
    assert (
        pid.isdigit()
        and int(pid) > 1
        and vm("cat", "/proc/" + pid + "/comm").startswith("qemu-system")
    )
    vm("kill", "-9", pid)
    d.wait(
        "guest exit observed",
        lambda: (
            vm("sh", "-c", "test -f /tmp/fenced && cat /tmp/fenced || true") == "137"
        ),
        10,
    )
    print("majority guest lost, SIGKILL exit 137")
    d.k(d.D, "wait", "--for=condition=Ready=false", "pod/js-0", "--timeout=10s")
    time.sleep(8)
    probe(remote, "sole-voter", False)
    assert (
        cell.sql(
            "\\connect tessora\nSELECT count(*) FROM wf.tasks WHERE state='QUEUED'"
        )
        == "2"
    )
    vm("touch", "/tmp/restore")
    d.wait("guest restarted", lambda: vm("cat", "/tmp/guest.pid") != pid)
    d.k(d.D, "wait", "--for=condition=Ready", "pod/js-0", "--timeout=15s")
    time.sleep(4)
    cell.check_streams(tmp, True, 2, markers=3)
    probe(remote, "restored", True)
    for role in ["worker-echo", "worker-length"]:
        d.scale(role, 1)
    ids.append(d.finish("queued"))
    d.launch(job, "final")
    ids.append(d.finish("final"))
    cell.check_streams(tmp, True, 0, markers=4)
    d.verify_runs(ids, cell.sql)
    print("PASS partition fencing and majority guest recovery")


if __name__ == "__main__":
    run_drill(Cell, exercise)
