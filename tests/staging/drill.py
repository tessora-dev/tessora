"""Run only against the local, single-node OrbStack cluster from the repo root."""

import contextlib
import json
import re
import subprocess as sp
import tempfile
import time
from pathlib import Path

import yaml

HERE = Path(__file__).resolve().parent
K = ["kubectl", "--context=orbstack", "--request-timeout=100s"]
PG = "postgres:16-alpine"
NATS = "nats:2.11-alpine"
T = "tessora"
D = "data"
# The cell's scope and pools. The checked-in cell.yaml and nats.conf use these.
TENANT = "acme"
NAMESPACE = "staging"
POOLS = ["echo", "length"]


def run(*args, data=None):
    return sp.check_output(args, input=data, text=True, timeout=125).strip()


def k(ns, *args, **kw):
    return run(*K, "-n", ns, *args, **kw)


def create(ns, obj, dry=False):
    return k(
        ns,
        "create",
        "--dry-run=server" if dry else "--dry-run=none",
        "-f",
        "-",
        data=json.dumps(obj),
    )


def wait(label, fn, seconds=90):
    start = time.monotonic()
    while time.monotonic() - start < seconds:
        result = fn()
        if result:
            print(label, round(time.monotonic() - start, 3), flush=True)
            return result
        time.sleep(1)
    raise RuntimeError("timeout: " + label)


@contextlib.contextmanager
def isolated():
    nodes = json.loads(run(*K, "get", "nodes", "-ojson"))["items"]
    if len(nodes) != 1 or nodes[0]["metadata"]["name"] != "orbstack":
        raise RuntimeError("requires local OrbStack")
    conditions = {c["type"]: c["status"] for c in nodes[0]["status"]["conditions"]}
    if conditions.get("Ready") != "True" or conditions.get("DiskPressure") != "False":
        raise RuntimeError("OrbStack needs a ready node with DiskPressure=False")
    if run("docker", "context", "show") != "orbstack":
        raise RuntimeError("local images must be on OrbStack")
    for image in [
        PG,
        NATS,
        "tessora-staging-control:drill",
        "tessora-staging-worker:drill",
    ]:
        print(
            image,
            run("docker", "image", "inspect", "--format", "{{.Id}}", image),
            flush=True,
        )
    owned = {}
    try:
        for name in [D, T]:
            owned[name] = run(
                *K, "create", "namespace", name, "-ojsonpath={.metadata.uid}"
            )
        yield
    except Exception:
        for name in owned:
            kpods = k(name, "get", "pod", "-owide")
            print(kpods, flush=True)
            for pod in k(name, "get", "pod", "-oname").splitlines():
                if re.fullmatch(
                    "pod/(js-[0-2]|primary-0|standby-0|migrate-r03-.*|api-.*|worker-.*|scheduler-.*|dispatcher-.*|canary-.*)",
                    pod,
                ):
                    sp.run(
                        [*K, "-n", name, "logs", pod, "--tail=5"],
                        timeout=12,
                        check=False,
                    )
        raise
    finally:
        for name, uid in reversed(owned.items()):
            if uid and run(*K, "get", "ns", name, "-ojsonpath={.metadata.uid}") == uid:
                print(run(*K, "delete", "ns", name, "--timeout=90s"), flush=True)


def credentials(tmp, roles, *, mount=True, virtual_router=False, pools=None):
    """Issue one identity per account. pools maps an account whose role is
    not its own name, such as a worker of a Pack's pool, to that role."""
    pools = pools or {}

    def ssl(*args):
        sp.run(
            ["openssl", *args],
            check=True,
            cwd=tmp,
            stdout=sp.DEVNULL,
            stderr=sp.DEVNULL,
        )

    key = ["-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes"]
    ssl(
        "req",
        "-x509",
        *key,
        "-days",
        "1",
        "-subj",
        "/CN=drill-ca",
        "-keyout",
        "ca.key",
        "-out",
        "ca.crt",
        "-addext",
        "basicConstraints=critical,CA:true",
    )
    sans = {
        "api": "DNS:api.tessora.svc",
        "postgres": "DNS:postgres.data.svc",
        "broker": "DNS:nats.data.svc,DNS:*.peers.data.svc,IP:127.0.0.1,DNS:bridge.data.svc",
        # The stand-in identity provider of deployed.py.
        "issuer": "DNS:issuer.tessora.svc",
    }
    if virtual_router:
        sans["broker"] += ",IP:10.0.2.2"
    for role in [*roles, "postgres", "broker", "replica", "bootstrap"]:
        san = "URI:spiffe://tessora.internal/%s/%s/%s" % (
            TENANT,
            NAMESPACE,
            pools.get(role, role),
        )
        if role in sans:
            san += "," + sans[role]
        ssl(
            "req",
            "-new",
            *key,
            "-keyout",
            role + ".key",
            "-subj",
            "/CN=" + role,
            "-addext",
            "subjectAltName=" + san,
            "-out",
            "request",
        )
        ssl(
            "x509",
            "-req",
            "-in",
            "request",
            "-CA",
            "ca.crt",
            "-CAkey",
            "ca.key",
            "-copy_extensions",
            "copy",
            "-days",
            "1",
            "-out",
            role + ".crt",
        )
        if mount and role != "bootstrap":
            k(
                T if role in roles else D,
                "create",
                "secret",
                "generic",
                role + "-identity",
                "--from-file=ca.crt=" + tmp + "/ca.crt",
                "--from-file=tls.key=" + tmp + "/" + role + ".key",
                "--from-file=tls.crt=" + tmp + "/" + role + ".crt",
            )


def service(name, selector, port, headless=False):
    spec = {"selector": selector, "ports": [{"port": port}]}
    if headless:
        spec.update(clusterIP="None", publishNotReadyAddresses=True)
    create(
        D,
        {
            "apiVersion": "v1",
            "kind": "Service",
            "metadata": {"name": name},
            "spec": spec,
        },
    )


def stateful(name, app, args, identity, config, init=None, *, zones=False, submit=None):
    broker = app == "nats"
    uid = 1000 if broker else 70
    labels = {"app": app, "instance": name}
    volumes = [
        {
            "name": "identity",
            "secret": {"secretName": identity + "-identity", "defaultMode": 288},
        },
        {"name": "config", "configMap": {"name": config}},
    ]
    if name == "standby":
        volumes.append(
            {
                "name": "replica",
                "secret": {"secretName": "replica-identity", "defaultMode": 288},
            }
        )
    mounts = [
        {"name": v["name"], "mountPath": "/" + v["name"], "readOnly": True}
        for v in volumes
    ]
    mounts.append({"name": "store", "mountPath": "/store"})
    common = {
        "image": NATS if broker else PG,
        "imagePullPolicy": "Never",
        "volumeMounts": mounts,
        "securityContext": {
            "allowPrivilegeEscalation": False,
            "capabilities": {"drop": ["ALL"]},
        },
        "resources": {
            "requests": {"cpu": "100m", "memory": "128Mi"},
            "limits": {"cpu": "1", "memory": "512Mi"},
        },
    }
    main = dict(
        common,
        name=app,
        command=args,
        env=[
            {
                "name": "POD_NAME",
                "valueFrom": {"fieldRef": {"fieldPath": "metadata.name"}},
            }
        ],
        readinessProbe={
            "tcpSocket": {"port": 4222 if broker else 5432},
            "periodSeconds": 2,
        },
    )
    pod = {
        "automountServiceAccountToken": False,
        "containers": [main],
        "volumes": volumes,
        "securityContext": {
            "runAsUser": uid,
            "runAsGroup": uid,
            "fsGroup": uid,
            "runAsNonRoot": True,
            "seccompProfile": {"type": "RuntimeDefault"},
        },
    }
    if zones:
        zone = "topology.kubernetes.io/zone"
        if broker:
            pod["topologySpreadConstraints"] = [
                {
                    "maxSkew": 1,
                    "minDomains": 3,
                    "topologyKey": zone,
                    "whenUnsatisfiable": "DoNotSchedule",
                    "labelSelector": {"matchLabels": labels},
                }
            ]
        else:
            pod["nodeSelector"] = {zone: {"primary": "a", "standby": "b"}[name]}
    if init:
        pod["initContainers"] = [dict(common, name="initialize", command=init)]
    claim = {
        "metadata": {"name": "store"},
        "spec": {
            "accessModes": ["ReadWriteOnce"],
            "resources": {"requests": {"storage": "512Mi"}},
        },
    }
    spec = {
        "replicas": 3 if broker else 1,
        "serviceName": "peers" if broker else "postgres",
        "podManagementPolicy": "Parallel",
        "selector": {"matchLabels": labels},
        "template": {"metadata": {"labels": labels}, "spec": pod},
        "volumeClaimTemplates": [claim],
    }
    (submit or create)(
        D,
        {
            "apiVersion": "apps/v1",
            "kind": "StatefulSet",
            "metadata": {"name": name},
            "spec": spec,
        },
    )


def sql(stmt, pod="primary", execute=k):
    return execute(
        D,
        "exec",
        "-i",
        pod + "-0",
        "-c",
        "postgres",
        "--",
        "psql",
        "-h",
        "/tmp",
        "-qAtX",
        "-v",
        "ON_ERROR_STOP=1",
        "-U",
        "postgres",
        "-d",
        "postgres",
        data=stmt,
    )


def database(zones=False, remote=None, *, standbys=None):
    primary_sql = remote.sql if remote else sql
    service("postgres", {"app": "postgres", "instance": "primary"}, 5432)
    k(
        D,
        "create",
        "configmap",
        "pg",
        "--from-literal=hba=local all all trust\n"
        "hostssl replication replica all cert\nhostssl tessora migration,api,scheduler,dispatcher all cert\n",
    )
    args = [
        "postgres",
        "-D",
        "/store/db",
        "-h",
        "*",
        "-k",
        "/tmp",
        "-c",
        "ssl=on",
        "-c",
        "ssl_cert_file=/identity/tls.crt",
        "-c",
        "ssl_key_file=/identity/tls.key",
        "-c",
        "ssl_ca_file=/identity/ca.crt",
        "-c",
        "hba_file=/config/hba",
        "-c",
        "wal_keep_size=64MB",
    ]
    if remote:
        remote.start_primary(args)
    else:
        stateful(
            "primary",
            "postgres",
            args,
            "postgres",
            "pg",
            ["initdb", "--auth-local=trust", "--auth-host=reject", "-D", "/store/db"],
            zones=zones,
        )
        k(D, "rollout", "status", "sts/primary", "--timeout=70s")

        # Require the service to resolve and accept connections from the pod.
        def accepting():
            return (
                sp.run(
                    [
                        *K,
                        "-n",
                        D,
                        "exec",
                        "primary-0",
                        "-c",
                        "postgres",
                        "--",
                        "pg_isready",
                        "-h",
                        "postgres.data.svc",
                        "-U",
                        "postgres",
                    ],
                    stdout=sp.DEVNULL,
                    timeout=10,
                    check=False,
                ).returncode
                == 0
            )

        wait("primary service", accepting)
    primary_sql(
        "CREATE ROLE replica LOGIN REPLICATION; CREATE ROLE migration LOGIN; CREATE DATABASE tessora OWNER migration;"
    )
    files = [Path("design/kernel.sql"), *sorted(Path("migrations").glob("00*.sql"))]
    primary_sql(
        "\\connect tessora\n"
        + "\n".join(f.read_text() for f in files)
        + """
    CREATE ROLE api LOGIN IN ROLE tessora_runtime;
    CREATE ROLE scheduler LOGIN IN ROLE tessora_runtime;
    CREATE ROLE dispatcher LOGIN IN ROLE tessora_runtime;
    """
        + Path("tests/staging/migration-grants.sql").read_text()
    )
    if standbys is not None:
        standbys(remote)
        return
    conn = "host=postgres.data.svc user=replica sslmode=verify-full sslrootcert=/replica/ca.crt sslcert=/replica/tls.crt sslkey=/replica/tls.key"
    stateful(
        "standby",
        "postgres",
        args,
        "postgres",
        "pg",
        [
            "pg_basebackup",
            "--checkpoint=fast",
            *(["--wal-method=fetch", "--verbose", "--progress"] if remote else []),
            "-D",
            "/store/db",
            "-R",
            "-d",
            conn,
        ],
        zones=zones,
    )
    k(D, "rollout", "status", "sts/standby", "--timeout=70s")
    wait(
        "streaming",
        lambda: (
            primary_sql(
                "SELECT count(*) FROM pg_stat_replication WHERE state='streaming'"
            )
            == "1"
        ),
    )


def brokers(zones=False, conf=None):
    service("peers", {"app": "nats"}, 6222, True)
    service("nats", {"app": "nats"}, 4222)
    k(
        D,
        "create",
        "configmap",
        "nats",
        "--from-file=nats.conf=" + str(conf or HERE / "nats.conf"),
    )
    stateful(
        "js",
        "nats",
        ["nats-server", "-c", "/config/nats.conf"],
        "broker",
        "nats",
        zones=zones,
    )


@contextlib.contextmanager
def admin(tmp, pod="js-0"):
    with sp.Popen(
        [*K, "-n", D, "port-forward", "--address=127.0.0.1", "pod/" + pod, ":4222"],
        text=True,
        stdout=sp.PIPE,
    ) as proc:
        try:
            port = re.search(r"127.0.0.1:(\d+)", proc.stdout.readline())[1]
            yield [
                "nats",
                "--server=tls://127.0.0.1:" + port,
                "--tlsca=" + tmp + "/ca.crt",
                "--tlscert=" + tmp + "/bootstrap.crt",
                "--tlskey=" + tmp + "/bootstrap.key",
            ]
        finally:
            proc.terminate()


def streams(cli, tmp):
    config = Path(tmp) / "config.json"
    for name, subject in [
        ("WORK", "cmd.v1.*.*.pure"),
        ("RESULTS", "evt.v1.*.*.result"),
    ]:
        cfg = {
            "name": name,
            "subjects": [subject],
            "storage": "file",
            "num_replicas": 3,
            "max_msg_size": 65536,
        }
        if name == "WORK":
            cfg.update(
                retention="workqueue",
                discard="new",
                discard_new_per_subject=True,
                max_msgs_per_subject=32,
            )
        else:
            cfg.update(retention="limits", max_age=86400 * 10**9)
        config.write_text(json.dumps(cfg))
        run(*cli, "stream", "add", name, "--config", config, "--defaults")
        for pool in POOLS if name == "WORK" else ["kernel"]:
            durable = (
                "kernel-" + TENANT if pool == "kernel" else "work-%s-%s" % (TENANT, pool)
            )
            filt = subject.replace("*", TENANT, 1)
            if pool != "kernel":
                filt = filt.replace("*", pool)
            cfg = {
                "durable_name": durable,
                "filter_subject": filt,
                "ack_policy": "explicit",
                "ack_wait": 90 * 10**9,
                "max_deliver": 10,
                "max_ack_pending": 4 if pool == "kernel" else 2,
                "num_replicas": 3,
            }
            config.write_text(json.dumps(cfg))
            run(
                *cli, "consumer", "add", name, durable, "--config", config, "--defaults"
            )


def render(zones=False):
    docs = list(yaml.safe_load_all(run(K[0], "kustomize", "deploy/kubernetes")))
    for doc in docs:
        if doc["kind"] not in ["Deployment", "Job"]:
            continue
        pod = doc["spec"]["template"]["spec"]
        if not zones:
            pod.pop("topologySpreadConstraints", None)
        container = pod["containers"][0]
        image = container["image"].split("/")[-1].split(":")[0]
        container.update(
            image="tessora-staging-" + image + ":drill", imagePullPolicy="Never"
        )
    return [d for d in docs if not d["apiVersion"].startswith("keda.sh/")]


def rollout(name):
    k(T, "rollout", "status", "deployment/" + name, "--timeout=75s")


def deploy(docs, primary_sql=sql):
    for doc in docs:
        if doc["kind"] == "Job" and doc["spec"].get("suspend"):
            canary = doc
        elif doc["kind"] != "Deployment":
            create(T, doc)
    k(T, "wait", "--for=condition=complete", "job/migrate-r03", "--timeout=70s")
    primary_sql(
        "\\connect tessora\n"
        + Path("deploy/tenant-isolation.sql").read_text()
        + "\\set tenant %s\n\\set ns %s\n" % (TENANT, NAMESPACE)
        + Path("deploy/staging-binding.sql").read_text()
    )
    print("migration and login binding complete", flush=True)
    deployments = [d for d in docs if d["kind"] == "Deployment"]
    for d in deployments:
        create(T, d, True)
        create(T, d)
    for d in deployments:
        rollout(d["metadata"]["name"])
    print("all staging deployments ready", flush=True)
    canary["spec"]["suspend"] = False
    return canary


def main():
    docs = render()
    with isolated(), tempfile.TemporaryDirectory() as tmp:
        credentials(
            tmp, [d["metadata"]["name"] for d in docs if d["kind"] == "ServiceAccount"]
        )
        brokers()
        database()
        with admin(tmp) as cli:
            streams(cli, tmp)
        print("streams ready", flush=True)
        canary = deploy(docs)
        exercise(tmp, canary)


def launch(job, name):
    job["metadata"]["name"] = name
    create(T, job)


def finish(name):
    def complete():
        status = json.loads(k(T, "get", "job/" + name, "-ojson")).get("status", {})
        if status.get("failed"):
            raise RuntimeError(name + " failed")
        return status.get("succeeded") == 1

    wait(name + " completed", complete, 100)
    log = k(T, "logs", "job/" + name)
    print(name, log, flush=True)
    return re.search(r"execution (\w+)", log)[1]


def scale(name, count):
    k(T, "scale", "deployment/" + name, "--replicas=" + str(count))
    if count:
        rollout(name)
    else:
        wait(
            "stopped " + name,
            lambda: not k(T, "get", "pods", "-l", "app=" + name, "-oname"),
        )


def exercise(tmp, job, lose_node=None, remote=None, *, standby_sql=None, prior=()):
    standby_sql = standby_sql or (lambda stmt: sql(stmt, "standby"))
    primary_sql = remote.sql if remote else sql

    def queued(published):
        state = "NOT NULL" if published else "NULL"
        return (
            primary_sql(
                "\\connect tessora\nSELECT count(*) FROM wf.tasks t JOIN wf.outbox o "
                "ON (t.tenant,t.ns,t.dispatch_id)=(o.tenant,o.ns,o.id) "
                "WHERE t.tenant='%s' AND t.ns='%s' AND t.state='QUEUED' AND o.published_at IS "
                % (TENANT, NAMESPACE)
                + state
            )
            == "2"
        )

    launch(job, "canary-start")
    ids = [finish("canary-start")]
    for name in ["worker-echo", "worker-length"]:
        scale(name, 0)
    launch(job, "canary-js")
    wait("both dispatches published", lambda: queued(True))

    def info(cli):
        return json.loads(run(*cli, "stream", "info", "WORK", "-j"))

    with admin(tmp) as cli:
        before = info(cli)
        leader = before["cluster"]["leader"]
        assert (
            before["state"]["messages"] == 2 and len(before["cluster"]["replicas"]) == 2
        )
    if remote:
        remote.check_streams(tmp, before=True)
    else:
        replace_leader(tmp, leader, info)
        scheduler = k(T, "get", "pods", "-l", "app=scheduler", "-oname").splitlines()[0]
        k(T, "delete", scheduler, "--wait=false")
        for name in ["worker-echo", "worker-length"]:
            scale(name, 1)
        ids.append(finish("canary-js"))
        rollout("scheduler")

    scale("dispatcher", 0)
    launch(job, "canary-pg")
    wait("both dispatches unpublished", lambda: queued(False))
    lsn = primary_sql("SELECT pg_current_wal_flush_lsn()")
    assert re.fullmatch("[0-9A-F]+/[0-9A-F]+", lsn)
    wait(
        "standby replayed " + lsn,
        lambda: (
            standby_sql(
                "SELECT pg_is_in_recovery() AND pg_last_wal_replay_lsn()>='"
                + lsn
                + "'::pg_lsn",
            )
            == "t"
        ),
    )
    started = time.monotonic()
    if remote:
        remote.fence()
    elif lose_node:
        lose_node()
    else:
        k(D, "scale", "statefulset/primary", "--replicas=0")
        k(D, "wait", "--for=delete", "pod/primary-0", "--timeout=50s")
        assert not k(D, "get", "pods", "-l", "instance=primary", "-oname")
    assert standby_sql("SELECT pg_promote(true,20)") == "t"
    assert standby_sql("SELECT pg_is_in_recovery()") == "f"
    k(
        D,
        "patch",
        "service/postgres",
        "--type=merge",
        "-p",
        '{"spec":{"selector":{"instance":"standby"}}}',
    )
    print("promoted after fencing", round(time.monotonic() - started, 3), flush=True)
    if remote:
        remote.check_streams(tmp, before=False)
        for name in ["worker-echo", "worker-length"]:
            scale(name, 1)
        ids.append(finish("canary-js"))
    scale("dispatcher", 2)
    ids.append(finish("canary-pg"))
    launch(job, "canary-end")
    ids.append(finish("canary-end"))
    assert len(ids) == 4
    ids = [*prior, *ids]
    verify_runs(ids, standby_sql)
    print("PASS: four durable canaries, no pending publications", flush=True)
    return ids


def verify_runs(ids, query):
    assert len(set(ids)) == len(ids)
    assert query(
        "\\connect tessora\nSELECT count(*) FROM wf.runs WHERE state='COMPLETED'"
    ) == str(len(ids))
    assert query("\\connect tessora\nSELECT count(*) FROM wf.outputs") == str(
        2 * len(ids)
    )
    for rid in ids:
        result = query(
            """\\connect tessora
SELECT count(*) FILTER(WHERE event_type='RUN_COMPLETED'),
 count(*) FILTER(WHERE event_type='JOIN_RELEASED'),
 count(*) FILTER(WHERE event_type='TASK_SUCCEEDED'),
 count(DISTINCT payload->>'taskId') FILTER(WHERE event_type='TASK_SUCCEEDED'),
 max(id) FILTER(WHERE event_type='RUN_COMPLETED')
 FROM wf.history WHERE tenant='%s' AND ns='%s' AND run_id='"""
            % (TENANT, NAMESPACE)
            + rid
            + "'"
        )
        assert result.startswith("1|1|2|2|")
        print("verified", rid, result, flush=True)
    assert (
        query(
            "\\connect tessora\nSELECT count(*) FROM wf.outbox WHERE published_at IS NULL"
        )
        == "0"
    )


def replace_leader(tmp, leader, info):
    with admin(tmp, "js-1" if leader == "js-0" else "js-0") as cli:
        print("terminating WORK leader", leader, flush=True)
        started = time.monotonic()
        k(D, "delete", "pod", leader, "--wait=false")

        def changed():
            try:
                current = info(cli)
            except sp.CalledProcessError:
                return False
            group = current["cluster"]
            if (
                group.get("leader")
                and group["leader"] != leader
                and current["state"]["messages"] == 2
            ):
                return group["leader"]

        replacement = wait("new leader with both messages", changed)
        print(
            "leader",
            replacement,
            "elapsed",
            round(time.monotonic() - started, 3),
            flush=True,
        )

        def healed():
            replicas = info(cli)["cluster"]["replicas"]
            return len(replicas) == 2 and all(r.get("current") for r in replicas)

        wait("R3 current", healed)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions required")
    main()
