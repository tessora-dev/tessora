"""Three disposable VM failure domains on two physical machines."""

import copy
import json
import re

import drill as d
import partition as p
from hosts import SOCAT

PODS = ("js-0", "js-1")
IMAGE = "tessora-domain:drill"
DSN = (
    "host=postgres.data.svc hostaddr=127.0.0.1 port=15432 user=postgres dbname=postgres "
    "sslmode=verify-full sslrootcert=/tmp/identity/ca.crt sslcert=/tmp/identity/postgres.crt "
    "sslkey=/tmp/identity/postgres.key connect_timeout=3"
)


def query(stmt, pod="js-0"):
    return d.k(
        d.D,
        "exec",
        "-i",
        pod,
        "--",
        "psql",
        "-XqAt",
        "-v",
        "ON_ERROR_STOP=1",
        "-d",
        DSN,
        data=stmt,
    )


def replay(primary, *standbys):
    lsn = primary("SELECT pg_current_wal_flush_lsn()")
    assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", lsn)
    for name, sql in standbys:
        d.wait(
            name + " replayed " + lsn,
            lambda sql=sql: (
                sql(
                    "SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='"
                    + lsn
                    + "'::pg_lsn"
                )
                == "t"
            ),
        )


def placement():
    volumes = {}
    for pod in PODS:
        spec = json.loads(d.k(d.D, "get", "pod", pod, "-ojson"))["spec"]
        claims = {
            v["name"]: v["persistentVolumeClaim"]["claimName"]
            for v in spec["volumes"]
            if "persistentVolumeClaim" in v
        }
        assert claims == {name: name + "-" + pod for name in ("database", "store")}
        for claim in claims.values():
            pv = d.k(d.D, "get", "pvc", claim, "-ojsonpath={.spec.volumeName}")
            assert pv and pv not in volumes.values()
            volumes[claim] = pv
    print("separate volumes", volumes)
    return volumes


def vm(target, *args):
    assert target in PODS
    return d.k(d.D, "exec", target, "--", *args)


def stop_guest(target):
    pid = vm(target, "cat", "/tmp/guest.pid")
    assert (
        pid.isdigit()
        and int(pid) > 1
        and vm(target, "cat", "/proc/" + pid + "/comm").startswith("qemu-system")
    )
    vm(target, "kill", "-9", pid)
    d.k(d.D, "wait", "--for=condition=Ready=false", "pod/" + target, "--timeout=20s")
    assert vm(target, "cat", "/tmp/fenced") == "137"
    print(target, "guest stopped, exit 137")
    return pid


def restart_guest(target, pid):
    vm(target, "touch", "/tmp/restore")
    d.k(d.D, "wait", "--for=condition=Ready", "pod/" + target, "--timeout=90s")
    assert vm(target, "cat", "/tmp/guest.pid") != pid


class Domains(p.Cell):
    def stop_primary(self):
        super().fence()

    def local_brokers(self, conf, args):
        # Defer launching both guests until the replication role exists.
        self.conf_template = conf

    def start_guests(self):
        config = {
            "hba": "local all all trust\nhostssl postgres,tessora postgres 10.0.2.2/32 cert\nhostssl replication replica all cert\nhostssl tessora migration,api,scheduler,dispatcher all cert\n"
        }
        for pod in PODS:
            config[pod + ".conf"] = re.sub(
                r"routes: \[.*?\]",
                "routes: [nats://10.0.2.2:6224,nats://10.0.2.2:6225]",
                self.conf_template.replace("$POD_NAME", pod),
                flags=re.DOTALL,
            )
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "nats"},
                "data": config,
            },
        )

        def submit(ns, obj):
            spec = obj["spec"]
            spec["replicas"] = 2
            db = copy.deepcopy(spec["volumeClaimTemplates"][0])
            db["metadata"]["name"] = "database"
            db["spec"]["resources"]["requests"]["storage"] = "1Gi"
            spec["volumeClaimTemplates"].append(db)
            pod = spec["template"]["spec"]
            pod["terminationGracePeriodSeconds"] = 4
            c = pod["containers"][0]
            c.pop("command")
            c["image"] = IMAGE
            c["resources"]["limits"] = {"cpu": "3", "memory": "1400Mi"}
            c["volumeMounts"].append({"name": "database", "mountPath": "/database"})
            for role in ("postgres", "replica"):
                pod["volumes"].append(
                    {
                        "name": role,
                        "secret": {
                            "secretName": role + "-identity",
                            "defaultMode": 288,
                        },
                    }
                )
                c["volumeMounts"].append(
                    {"name": role, "mountPath": "/" + role, "readOnly": True}
                )
            c["readinessProbe"] = {
                "exec": {"command": ["psql", "-XqAt", "-d", DSN, "-c", "SELECT 1"]},
                "periodSeconds": 3,
                "timeoutSeconds": 5,
                "failureThreshold": 1,
            }
            d.create(ns, obj)

        d.stateful("js", "nats", [], "broker", "nats", submit=submit)

        def ready():
            pods = json.loads(d.k(d.D, "get", "pods", "-l", "app=nats", "-ojson"))[
                "items"
            ]
            statuses = [
                c for pod in pods for c in pod["status"].get("containerStatuses", [])
            ]
            if any(c["restartCount"] for c in statuses):
                for pod in pods:
                    if any(
                        c["restartCount"]
                        for c in pod["status"].get("containerStatuses", [])
                    ):
                        print(
                            d.k(
                                d.D, "logs", pod["metadata"]["name"], "--previous"
                            ).splitlines()[:6]
                        )
                raise RuntimeError("guest restarted during bootstrap")
            return len(statuses) == 2 and all(c["ready"] for c in statuses)

        d.wait("both local databases accepting queries", ready, 90)
        # Preserve database-only egress without granting all broker pods
        # database access. TLS terminates inside the designated guest.
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "Pod",
                "metadata": {
                    "name": "standby-relay",
                    "labels": {"app": "postgres", "instance": "standby"},
                },
                "spec": {
                    "automountServiceAccountToken": False,
                    "securityContext": {
                        "runAsUser": 65532,
                        "runAsGroup": 65532,
                        "runAsNonRoot": True,
                        "seccompProfile": {"type": "RuntimeDefault"},
                    },
                    "containers": [
                        {
                            "name": "postgres",
                            "image": SOCAT,
                            "imagePullPolicy": "Never",
                            "args": [
                                "TCP4-LISTEN:5432,reuseaddr,fork",
                                "TCP4:js-0.peers.data.svc:5432,connect-timeout=3",
                            ],
                            "securityContext": {
                                "allowPrivilegeEscalation": False,
                                "readOnlyRootFilesystem": True,
                                "capabilities": {"drop": ["ALL"]},
                            },
                        }
                    ],
                },
            },
        )
        d.k(d.D, "wait", "--for=condition=Ready", "pod/standby-relay", "--timeout=30s")
        self.volumes = placement()
        self.current()

    def current(self):
        d.wait(
            "two distinct standbys",
            lambda: (
                self.sql(
                    "SELECT string_agg(application_name,',' ORDER BY application_name) FROM pg_stat_replication WHERE state='streaming'"
                )
                == "js-0,js-1"
            ),
        )
        replay(self.sql, ("js-0", query), ("js-1", lambda stmt: query(stmt, "js-1")))

    def interrupt(self, tmp, job, target, survivor):
        self.current()
        self.check_streams(tmp, True, 0)
        pid = stop_guest(target)
        d.wait(
            "sole standby " + survivor,
            lambda: (
                self.sql(
                    "SELECT string_agg(application_name,',') FROM pg_stat_replication WHERE state='streaming'"
                )
                == survivor
            ),
        )
        self.check_streams(tmp, False, 0, survivors={survivor, "west-0"}, pod=survivor)
        name = "without-" + target
        d.launch(job, name)
        rid = d.finish(name)
        replay(self.sql, (survivor, lambda stmt: query(stmt, survivor)))
        assert (
            query(
                "\\connect tessora\nSELECT state FROM wf.runs WHERE tenant='acme' AND ns='staging' AND id='"
                + rid
                + "'",
                survivor,
            )
            == "COMPLETED"
        )
        restart_guest(target, pid)
        self.current()
        self.check_streams(tmp, True, 0)
        return rid

    def fence(self):
        self.current()
        super().fence()
        self.check_streams(self.tmp, False, 2)


def exercise(cell, tmp, job):
    cell.tmp = tmp
    extra = [cell.interrupt(tmp, job, *PODS), cell.interrupt(tmp, job, *reversed(PODS))]
    ids = d.exercise(
        tmp,
        job,
        remote=cell,
        standby_sql=query,
        prior=extra,
    )
    cell.rebuild(tmp, pod="js-0", query=query, replicas=2)

    def other(stmt):
        return query(stmt, "js-1")

    replay(query, ("js-1", other), ("west-0", cell.sql))
    for sql in (other, cell.sql):
        d.verify_runs(ids, sql)
    assert placement() == cell.volumes
    print("PASS three VM domains, all six histories on all three databases")


if __name__ == "__main__":
    p.run_drill(Domains, exercise, standbys=Domains.start_guests)
