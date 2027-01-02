"""The deployed composition, end to end, on one disposable cluster.

Phase 1 is done when a worker on a custom pool completes a run on
Kubernetes, and a failed task's incident is reviewed there. This test
deploys deploy/kubernetes as an operator would: its own tenant and
namespace, a publisher-signed Domain Pack release, a permit, member login
and a reconciliation key. Nothing in the control plane images knows these
values.

Phase 2 is done when a worker that has only curl completes a task through
the Runtime sidecar, an operator's pause holds against that worker without
its help, and the control API has no route for a worker. The second half
of the test replaces the custom pool's worker with such a pod.

Phase 3 is done when a task that fails twice and then succeeds completes
unattended, a task runs longer than a minute, and a pool runs more than
two tasks at once. The same pod does all three: it reports two retryable
failures for one asset, sleeps past a minute for another, and works on
four tasks side by side. The cell's configuration gives the pool a task
time of three minutes.

Phase 3a (ADR 008) is done when the core runs without the process
management module. The cell therefore starts as the core alone: the
control plane is the build of cmd/control with the tag "core", which
links no module, and the scope does not require two people. There an
outside system answers a wait and the run completes, a flow with a human
node is refused, and one operator closes an incident as failed. Then the
operator adds process management, as an operator would who started with
the core: the scope is made to require two people, which the core alone
refuses to serve, and the control plane becomes the default build with a
reconciliation key. The phases above run on that.

Run from the repository root, on Linux, with Docker and Go:

    sh tests/ci_suite.sh deployed

TESSORA_E2E_IMAGES=dockerfile builds the control and worker images from the
Dockerfile. The default outside GitHub Actions, "host", compiles the same
commands here and copies them into the same paths, for hosts whose image
builds have no network. TESSORA_E2E_KEEP=1 leaves the cluster running and
reuses one that a previous run left, for debugging only.
"""

import contextlib
import hashlib
import json
import os
import re
import secrets
import subprocess as sp
import sys
import tempfile
import time
from pathlib import Path

import drill as d

ROOT = Path(__file__).resolve().parents[2]
K3S = Path(os.environ.get("TESSORA_K3S_DIR", "/tmp/tessora-k3s"))
FIXTURE = "tessora-deployed-fixture:drill"
ISSUER = "https://issuer.tessora.svc:8443"
CLIENT = "tessora-operators"
REDIRECT = "https://api.tessora.svc:8444/auth/callback"
# Not the values of the checked-in cell.yaml, and not a default anywhere.
TENANT, NAMESPACE = "northwind", "pilot"
WORKER = "worker-inspection"
CONTROL = "tessora-staging-control:drill"
# The same command built with the tag "core": the control plane without
# the process management module.
CORE = "tessora-staging-core:drill"
ROLES = ["api", "scheduler", "dispatcher"]
# The outside system that answers a wait, as the cell's TESSORA_REPLY_ROLES
# names it. Its certificate has the role reply-ticket.
OUTSIDE = "ticket"
RUNTIME = "tessora-staging-runtime:drill"
# The whole worker of the phase 2 gate. The tag is fixed so that a run is
# repeatable; the image has a shell, curl, sed and nothing of Tessora.
CURL = "curlimages/curl:8.11.1"
# It knows the sidecar's loopback address and the token file, and keeps
# asking for work whatever the pool's state is. For the phase 3 gate it
# works on SLOTS tasks side by side, calls the first two attempts at a
# "flaky" asset a retryable failure, and takes SLOW seconds over a "slow"
# one without a heartbeat.
SLOTS, SLOW, TASK_SECONDS = 4, 70, 180
LOOP = r"""api=http://127.0.0.1:7410/v1/tasks
work() {
  while :; do
    token=$(cat /var/run/tessora/token 2>/dev/null)
    id=$(curl -s -m 20 -X POST -H "Authorization: Bearer $token" -D - -o /work/task$1 \
           --data '{"waitSeconds":5}' "$api/next" | tr -d '\r' | sed -n 's/^[Tt]essora-[Tt]ask-[Ii]d: //p')
    if [ -z "$id" ]; then sleep 1; continue; fi
    asset=$(sed -n 's/.*"asset":"\([^"]*\)".*/\1/p' /work/task$1)
    attempt=$(sed -n 's/.*"attempt":\([0-9]*\).*/\1/p' /work/task$1)
    case "$asset" in
      flaky-*)
        if [ "${attempt:-1}" -lt 3 ]; then
          curl -s -f -m 20 -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
               --data '{"retryable":true,"message":"not yet"}' "$api/$id/fail" > /dev/null && echo "failed a task"
          continue
        fi ;;
      slow-*) sleep %d ;;
    esac
    printf '{"output":{"asset":"%%s","hold":true}}' "$asset" > /work/out$1
    curl -s -f -m 20 -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
         --data-binary @/work/out$1 "$api/$id/complete" > /dev/null && echo "completed a task"
  done
}
for n in $(seq %d); do work $n & done
wait
""" % (SLOW, SLOTS)


def cluster(*args):
    sp.run(["sh", str(ROOT / "tests/deployed/k3s.sh"), *args], check=True, timeout=300)


def images(tmp):
    """Build the three images and load them, with the data images."""
    out = Path(tmp) / "bin"
    host = os.environ.get(
        "TESSORA_E2E_IMAGES",
        "dockerfile" if os.environ.get("GITHUB_ACTIONS") == "true" else "host",
    )
    assert host in ("host", "dockerfile")
    commands = ["./tests/deployed/fixture"]
    if host == "host":
        commands += ["./cmd/control", "./cmd/demo", "./cmd/worker", "./cmd/runtime"]
    sp.run(
        ["go", "build", "-trimpath", "-ldflags=-s -w", "-o", str(out) + "/", *commands],
        check=True,
        env=dict(os.environ, CGO_ENABLED="0", GOOS="linux"),
        timeout=900,
    )
    if host == "host":
        sp.run(
            ["go", "build", "-tags", "core", "-trimpath", "-ldflags=-s -w", "-o", str(out / "core"), "./cmd/control"],
            check=True,
            env=dict(os.environ, CGO_ENABLED="0", GOOS="linux"),
            timeout=900,
        )

    def assemble(tag, lines, files):
        ctx = Path(tempfile.mkdtemp(dir=tmp))
        for name, source in files.items():
            if Path(source).exists():
                sp.run(["cp", "-r", str(source), str(ctx / name)], check=True)
            else:
                (ctx / name).touch()  # A host without the public roots file.
        (ctx / "Dockerfile").write_text("FROM scratch\n" + lines + "USER 65532\n")
        sp.run(["docker", "build", "-q", "-t", tag, str(ctx)], check=True, timeout=300)

    assemble(
        FIXTURE,
        'COPY fixture /fixture\nENTRYPOINT ["/fixture"]\n',
        {"fixture": out / "fixture"},
    )
    if host == "host":
        # The same paths as the Dockerfile's control and worker stages.
        migrations = Path(tempfile.mkdtemp(dir=tmp))
        for f in ROOT.glob("migrations/0[1-9]?_*.sql"):
            sp.run(["cp", str(f), str(migrations)], check=True)
        # The two builds differ in the one binary, at the same path.
        for tag, binary in [(CONTROL, "control"), (CORE, "core")]:
            assemble(
                tag,
                "COPY roots.crt /etc/ssl/certs/ca-certificates.crt\n"
                "COPY control /control\nCOPY demo /demo\nCOPY fork.yaml /fork.yaml\n"
                'COPY migrations /migrations/\nENTRYPOINT ["/control"]\n',
                {
                    "roots.crt": "/etc/ssl/certs/ca-certificates.crt",
                    "control": out / binary,
                    "demo": out / "demo",
                    "fork.yaml": ROOT / "examples/fork.yaml",
                    "migrations": migrations,
                },
            )
        assemble(
            "tessora-staging-worker:drill",
            'COPY worker /worker-bin\nENTRYPOINT ["/worker-bin"]\n',
            {"worker": out / "worker"},
        )
        assemble(RUNTIME, 'COPY runtime /runtime\nENTRYPOINT ["/runtime"]\n', {"runtime": out / "runtime"})
    else:
        for target in ["control", "core", "worker", "runtime"]:
            sp.run(
                ["docker", "build", "-q", "--target", target, "-t",
                 "tessora-staging-%s:drill" % target, str(ROOT)],
                check=True,
                timeout=1200,
            )
    for image in [d.PG, d.NATS, CURL]:
        sp.run(["docker", "pull", "-q", image], check=True, timeout=600)
    cluster(
        "import", d.PG, d.NATS, CURL, FIXTURE,
        CONTROL, CORE, "tessora-staging-worker:drill", RUNTIME,
    )
    return out / "fixture", d.run("docker", "image", "inspect", "--format", "{{.Id}}", FIXTURE)


def nats_conf(tmp, pool):
    """The broker operator's permissions for this cell's tenant and pools."""
    workers = {"worker-echo": "echo", "worker-length": "length", WORKER: pool}
    kernel = "$JS.API.CONSUMER.INFO.RESULTS.kernel-" + TENANT
    info = ["$JS.API.STREAM.INFO.WORK", "$JS.API.STREAM.INFO.RESULTS", kernel]

    # The worker Runtime protocol of ADR 005. The api role answers it. Each
    # worker role sends requests under its own pool and reads its own replies.
    runtime = "ts.v1.%s.%s.runtime." % (TENANT, NAMESPACE)

    def user(name, inbox, publish, subscribe=()):
        return '  {user: "CN=%s", permissions: {publish: %s, subscribe: %s}}\n' % (
            name, json.dumps(publish), json.dumps(["_INBOX.%s.>" % inbox, *subscribe]),
        )

    users = '  {user: "CN=bootstrap"}\n' + user(
        "api", "api", info + [runtime + "*.*.*.reply.*", runtime + "*.desired"],
        [runtime + "*.*.*.rpc.*"],
    )
    users += user(
        "scheduler", "scheduler",
        info + ["$JS.API.CONSUMER.MSG.NEXT.RESULTS.kernel-" + TENANT,
                "$JS.ACK.RESULTS.kernel-%s.>" % TENANT],
    )
    users += user(
        "dispatcher", "dispatcher",
        info + ["cmd.v1.%s.%s.pure" % (TENANT, p) for p in workers.values()],
    )
    for name, p in workers.items():
        durable = "work-%s-%s" % (TENANT, p)
        # The inbox carries the verified role, the certificate name the account.
        users += user(
            name, "worker-" + p,
            ["$JS.API.CONSUMER.INFO.WORK." + durable, "$JS.API.CONSUMER.MSG.NEXT.WORK." + durable,
             "$JS.ACK.WORK.%s.>" % durable, "evt.v1.%s.%s.result" % (TENANT, p),
             runtime + p + ".*.*.rpc.*"],
            [runtime + p + ".*.*.reply.*", runtime + p + ".desired"],
        )
    base = (d.HERE / "nats.conf").read_text()
    conf = Path(tmp) / "nats.conf"
    conf.write_text(base[: base.index("authorization {")] + "authorization {\n users: [\n" + users + " ]\n}\n")
    return conf


@contextlib.contextmanager
def forwarded(pod, port):
    with sp.Popen(
        [*d.K, "-n", d.D, "port-forward", "--address=127.0.0.1", "pod/" + pod, ":%d" % port],
        text=True,
        stdout=sp.PIPE,
    ) as proc:
        try:
            yield re.search(r"127.0.0.1:(\d+)", proc.stdout.readline())[1]
        finally:
            proc.terminate()


def workload(docs, release, files):
    """What the operator adds to the base: configuration, never code."""
    by = {(x["kind"], x["metadata"]["name"]): x for x in docs}
    by["ConfigMap", "cell"]["data"] = {
        # Work item 12. A task of the custom pool may run for three minutes
        # without a heartbeat, and its consumer is sized for the pod's slots.
        "TESSORA_POOL_LIMITS": json.dumps({release["pool"]: {"taskSeconds": TASK_SECONDS, "slots": SLOTS}}),
        "TESSORA_TENANT": TENANT,
        "TESSORA_NAMESPACE": NAMESPACE,
        "TESSORA_DOMAIN_PACK": release["selector"],
        "TESSORA_PACK_FILE": "/pack/pack.json",
        "TESSORA_PACK_SHA256": release["pin"],
        "TESSORA_PACK_RELEASE": "/pack/release.json",
        "TESSORA_PACK_PUBLISHER": release["publisherKey"],
        "TESSORA_PACK_PROOF": "/pack/proof.json",
        "TESSORA_PACK_BUILDER": release["builderKey"],
        "TESSORA_OIDC_ISSUER": ISSUER,
        "TESSORA_OIDC_CLIENT_ID": CLIENT,
        "TESSORA_OIDC_REDIRECT_URL": REDIRECT,
        "TESSORA_OIDC_SECRET_FILE": "/oidc/client-secret",
        "TESSORA_OIDC_CA_FILE": "/oidc/ca.crt",
        "TESSORA_WORKFLOW_RECOVERY": "1",
        # The cell starts as the core alone, which has no review by two
        # people and refuses a reconciliation key. The operator adds the
        # key with the process management module, in exercise below.
        "TESSORA_REPLY_ROLES": OUTSIDE,
    }
    d.k(d.T, "create", "configmap", "pack",
        "--from-file=pack.json=" + files + "/pack.json",
        "--from-file=release.json=" + files + "/release.json",
        "--from-file=proof.json=" + files + "/proof.json")
    d.k(d.T, "create", "secret", "generic", "oidc",
        "--from-literal=client-secret=" + secrets.token_hex(24),
        "--from-file=ca.crt=" + files + "/ca.crt")
    d.k(d.T, "create", "configmap", "authority", "--from-file=ca.crt=" + files + "/ca.crt")
    d.k(d.T, "create", "secret", "generic", "reconciliation",
        "--from-file=key=" + files + "/reconciliation.key")
    pack = {"name": "pack", "configMap": {"name": "pack"}}
    mount = {"name": "pack", "mountPath": "/pack", "readOnly": True}

    # The Pack author's worker, as a copy of a built-in worker's Deployment.
    worker = json.loads(json.dumps(by["Deployment", "worker-echo"]))
    text = json.dumps(worker).replace("worker-echo", WORKER)
    worker = json.loads(text)
    pod = worker["spec"]["template"]["spec"]
    pod["volumes"].append(pack)
    main = pod["containers"][0]
    main.update(image=FIXTURE, args=["worker"])
    main["volumeMounts"].append(mount)
    for probe, action in [("readinessProbe", "ready"), ("livenessProbe", "live")]:
        main[probe]["exec"]["command"] = ["/fixture", action]
    account = {"apiVersion": "v1", "kind": "ServiceAccount",
               "metadata": {"name": WORKER}, "automountServiceAccountToken": False}

    def fixture(name, labels, args, volumes, env=()):
        mounts = [{"name": v["name"], "mountPath": "/" + v["name"], "readOnly": True} for v in volumes]
        return {
            "automountServiceAccountToken": False,
            "enableServiceLinks": False,
            "securityContext": {"runAsNonRoot": True, "runAsUser": 65532, "fsGroup": 65532,
                                "seccompProfile": {"type": "RuntimeDefault"}},
            "volumes": volumes,
            "containers": [{
                "name": "main", "image": FIXTURE, "imagePullPolicy": "Never", "args": args,
                "envFrom": [{"configMapRef": {"name": "cell"}}], "env": list(env),
                "volumeMounts": mounts,
                "securityContext": {"readOnlyRootFilesystem": True, "allowPrivilegeEscalation": False,
                                    "capabilities": {"drop": ["ALL"]}},
                "resources": {"requests": {"cpu": "50m", "memory": "32Mi"},
                              "limits": {"cpu": "500m", "memory": "128Mi"}},
            }],
        }

    identity = lambda name: {"name": "identity", "secret": {"secretName": name + "-identity", "defaultMode": 288}}
    issuer = fixture(
        "issuer", {"app": "issuer"}, ["issuer"],
        [identity("issuer"), {"name": "oidc", "secret": {"secretName": "oidc", "defaultMode": 288}}],
        [{"name": "ISSUER_URL", "value": ISSUER}, {"name": "ISSUER_CLIENT_ID", "value": CLIENT},
         {"name": "ISSUER_REDIRECT_URL", "value": REDIRECT}],
    )
    issuer["containers"][0]["readinessProbe"] = {"tcpSocket": {"port": 8443}, "periodSeconds": 2}
    objects = [
        account,
        {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "issuer"},
         "spec": {"selector": {"app": "issuer"}, "ports": [{"port": 8443}]}},
        {"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "issuer"},
         "spec": {"replicas": 1, "selector": {"matchLabels": {"app": "issuer"}},
                  "template": {"metadata": {"labels": {"app": "issuer"}}, "spec": issuer}}},
    ]

    def policy(name, selector, **rules):
        objects.append({"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
                        "metadata": {"name": name},
                        "spec": {"podSelector": {"matchLabels": selector},
                                 "policyTypes": [r.capitalize() for r in rules], **rules}})

    pods = lambda app: {"podSelector": {"matchLabels": {"app": app}}}
    # The identity provider and the operators' gateway are the deployment's
    # own. The base admits the gateway. Their remaining paths are added here.
    policy("issuer", {"app": "issuer"},
           ingress=[{"from": [pods("api"), pods("review")], "ports": [{"port": 8443}]}])
    policy("api-issuer", {"app": "api"}, egress=[{"to": [pods("issuer")], "ports": [{"port": 8443}]}])
    policy("review", {"app": "review"},
           egress=[{"to": [pods("api")], "ports": [{"port": 8444}]},
                   {"to": [pods("issuer")], "ports": [{"port": 8443}]}])

    def job(name, spec, labels):
        spec["restartPolicy"] = "Never"
        return {"apiVersion": "batch/v1", "kind": "Job", "metadata": {"name": name},
                "spec": {"backoffLimit": 0, "activeDeadlineSeconds": 300,
                         "template": {"metadata": {"labels": labels}, "spec": spec}}}

    def flow(name, asset):
        return job(name, fixture(name, {}, ["flow", asset], [identity("canary"), pack]),
                   {"app": "canary", "api-client": "allowed"})

    def review(run, reference, evidence):
        volumes = [{"name": "authority", "configMap": {"name": "authority"}},
                   {"name": "reconciliation", "secret": {"secretName": "reconciliation", "defaultMode": 288}}]
        return job("review", fixture("review", {}, ["review", run, reference, evidence], volumes),
                   {"app": "review", "operator-gateway": "allowed"})

    def runtimes(name, action, pool):
        # One operator at the same gateway as the review.
        volumes = [{"name": "authority", "configMap": {"name": "authority"}}]
        return job(name, fixture(name, {}, ["runtimes", action, pool], volumes),
                   {"app": "review", "operator-gateway": "allowed"})

    def wait(name, asset):
        return job(name, fixture(name, {}, ["wait", asset], [identity("canary"), pack]),
                   {"app": "canary", "api-client": "allowed"})

    def human(name):
        return job(name, fixture(name, {}, ["human"], [identity("canary"), pack]),
                   {"app": "canary", "api-client": "allowed"})

    def reply(name, run, visit):
        # The outside system. It has its own certificate and no Pack, no
        # member session and no other identity of the cell.
        return job(name, fixture(name, {}, ["reply", run, visit], [identity("reply-" + OUTSIDE)]),
                   {"app": "outside", "api-client": "allowed"})

    def close(name, run, mode):
        # One operator at the same gateway as the review.
        volumes = [{"name": "authority", "configMap": {"name": "authority"}}]
        return job(name, fixture(name, {}, ["close", run, mode], volumes),
                   {"app": "review", "operator-gateway": "allowed"})

    return objects, worker, flow, review, runtimes, (wait, human, reply, close)


def sidecar(worker, pool):
    """The custom pool's pod again, as a Runtime sidecar beside a worker
    that has only curl. The sidecar has the pod's certificate and so the
    broker. The worker container has the token file and nothing else."""
    doc = json.loads(json.dumps(worker))
    pod = doc["spec"]["template"]["spec"]
    main = pod["containers"][0]
    pod["volumes"] = [v for v in pod["volumes"] if v["name"] != "pack"] + [
        {"name": "token", "emptyDir": {"medium": "Memory"}},
        {"name": "spool", "emptyDir": {}},
        {"name": "work", "emptyDir": {}},
    ]
    runtime = dict(main, name="runtime", image=RUNTIME, args=["-pool", pool, "-slots", str(SLOTS)])
    runtime["volumeMounts"] = [m for m in main["volumeMounts"] if m["name"] != "pack"] + [
        {"name": "token", "mountPath": "/var/run/tessora"},
        {"name": "spool", "mountPath": "/var/lib/tessora/spool"},
    ]
    for probe, action in [("readinessProbe", "ready"), ("livenessProbe", "live")]:
        runtime[probe] = dict(main[probe], exec={"command": ["/runtime", action]})
    curl = {
        "name": "worker", "image": CURL, "imagePullPolicy": "Never",
        "command": ["sh", "-c", LOOP],
        "volumeMounts": [{"name": "token", "mountPath": "/var/run/tessora", "readOnly": True},
                         {"name": "work", "mountPath": "/work"}],
        "securityContext": main["securityContext"],
        "resources": {"requests": {"cpu": "50m", "memory": "32Mi"},
                      "limits": {"cpu": "500m", "memory": "64Mi"}},
    }
    pod["containers"] = [runtime, curl]
    return doc


def fit(docs):
    """The base sized for this test's one node, as an operator sizes it for
    theirs. Its pods ask for a quarter of a CPU each, 2.25 CPUs with the
    custom pool's worker. The node offers two, as a hosted runner does, and
    the brokers, the database and the cluster's own pods need a part of
    them. The limits stay as the base states them. The API server checks
    each Deployment as the base states it first, since a request it would
    refuse, one above its limit, would otherwise be replaced unseen."""
    for doc in docs:
        if doc["kind"] == "Deployment":
            d.create(d.T, doc, dry=True)
            for container in doc["spec"]["template"]["spec"]["containers"]:
                container["resources"]["requests"]["cpu"] = "100m"


def finish(name):
    def complete():
        status = json.loads(d.k(d.T, "get", "job/" + name, "-ojson")).get("status", {})
        if status.get("failed"):
            raise RuntimeError(name + " failed: " + d.k(d.T, "logs", "job/" + name, "--tail=20"))
        return status.get("succeeded") == 1

    d.wait(name + " completed", complete, 240)
    log = d.k(d.T, "logs", "job/" + name)
    print(name, log, flush=True)
    return log.split()


def query(stmt):
    return d.sql("\\connect tessora\n" + stmt)


def chained(rows):
    """Check the hash chain of every run and return the number of events.

    The proof of an event is the SHA-256, in hex, of the proof before it
    followed by the event as the kernel writes it in JSON: the keys id,
    type, sequence and data in that order, the keys of data sorted, no
    spaces, and the characters <, > and & escaped. The proof before a
    run's first event is the hash of a fixed label.
    """
    def whole(value):
        if isinstance(value, float) and value.is_integer():
            return int(value)
        if isinstance(value, dict):
            return {k: whole(v) for k, v in value.items()}
        if isinstance(value, list):
            return [whole(v) for v in value]
        return value

    previous, count = {}, 0
    for run, sequence, event, kind, data, stored in rows:
        before, last = previous.get(run, (hashlib.sha256(b"tessora/active-history/v1").hexdigest(), 0))
        assert sequence == last + 1, (run, sequence)
        text = json.dumps({"id": event, "type": kind, "sequence": sequence, "data": whole(data)},
                          ensure_ascii=False, separators=(",", ":"))
        head, _, body = text.partition(',"data":')
        body = json.dumps(whole(data), ensure_ascii=False, separators=(",", ":"), sort_keys=True)
        text = head + ',"data":' + body + "}"
        for plain, escaped in (("&", "\\u0026"), ("<", "\\u003c"), (">", "\\u003e"),
                               ("\u2028", "\\u2028"), ("\u2029", "\\u2029")):
            text = text.replace(plain, escaped)
        proof = hashlib.sha256((before + text).encode()).hexdigest()
        assert stored == proof, (run, sequence, stored, proof)
        previous[run], count = (proof, sequence), count + 1
    return count


def show(*args, capture=False, timeout=60):
    """One diagnostic of a failed run. A cluster that no longer answers
    hides neither the next diagnostic nor the failure itself."""
    try:
        done = sp.run([*d.K, *args], check=False, timeout=timeout, capture_output=capture, text=True)
        return done.stdout or ""
    except (sp.TimeoutExpired, OSError) as err:
        print("diagnostic failed:", err, flush=True)
        return ""


def main():
    d.K = [str(K3S / "bin/kubectl"), "--kubeconfig=" + str(K3S / "kubeconfig"), "--request-timeout=100s"]
    d.TENANT, d.NAMESPACE = TENANT, NAMESPACE
    keep = os.environ.get("TESSORA_E2E_KEEP") == "1"
    with tempfile.TemporaryDirectory() as tmp:
        if keep and (K3S / "kubeconfig").exists():
            for ns in [d.T, d.D]:
                sp.run([*d.K, "delete", "namespace", ns, "--ignore-not-found", "--timeout=120s"],
                       check=True, timeout=150)
        else:
            cluster("up")
        try:
            exercise(tmp)
        except BaseException:
            for ns in [d.D, d.T]:
                show("-n", ns, "get", "pods,jobs", "-owide")
                # Why a pod is Pending, or was killed, is an event and in no log.
                show("-n", ns, "get", "events", "--field-selector=type!=Normal", "--sort-by=.lastTimestamp")
                for pod in show("-n", ns, "get", "pods", "-oname", capture=True).split():
                    print("--", pod, flush=True)
                    show("-n", ns, "logs", pod, "--tail=15", "--all-containers", timeout=30)
            raise
        finally:
            if not keep:
                cluster("down")


def exercise(tmp):
    # The invariants of the manifests, rendered by the cluster's own kubectl.
    path = os.pathsep.join([os.environ["PATH"], str(K3S / "bin")])
    sp.run([sys.executable, "-B", "tests/kubernetes.py"], check=True, timeout=120,
           env=dict(os.environ, PATH=path))
    fixture, image = images(tmp)
    release = json.loads(d.run(str(fixture), "release", tmp, TENANT, NAMESPACE, image))
    pool = release["pool"]
    assert re.fullmatch("dp_[0-9a-f]{64}", pool)
    d.POOLS = ["echo", "length", pool]
    print("cell", TENANT, NAMESPACE, "custom pool", pool, flush=True)
    for name in [d.D, d.T]:
        d.run(*d.K, "create", "namespace", name)
    docs = d.render()
    fit(docs)
    # Phase 3a. The cell starts as the core alone: every pod of the control
    # plane, the migration included, runs the build without a module.
    for doc in docs:
        if doc["kind"] in ["Deployment", "Job"]:
            for container in doc["spec"]["template"]["spec"]["containers"]:
                if container["image"] == CONTROL:
                    container["image"] = CORE
    accounts = [x["metadata"]["name"] for x in docs if x["kind"] == "ServiceAccount"]
    d.credentials(tmp, [*accounts, WORKER, "issuer", "reply-" + OUTSIDE], pools={WORKER: "worker-" + pool})
    d.brokers(conf=nats_conf(tmp, pool))
    d.database(standbys=lambda remote: None)
    d.k(d.D, "rollout", "status", "sts/js", "--timeout=120s")
    with forwarded("js-0", 4222) as port:
        # The custom pool's consumer is sized for its slots, as the cell's
        # TESSORA_POOL_LIMITS states them.
        d.run(str(fixture), "streams", "tls://127.0.0.1:" + port, tmp + "/ca.crt",
              tmp + "/bootstrap.crt", tmp + "/bootstrap.key", TENANT, "echo", "length", "%s:%d" % (pool, SLOTS))
    print("streams ready", flush=True)

    objects, worker, flow, review, runtimes, (wait, human, reply, close) = workload(docs, release, tmp)
    deployments = [x for x in docs if x["kind"] == "Deployment"] + [worker]
    for doc in docs + objects:
        suspended = doc["kind"] == "Job" and doc["spec"].get("suspend")
        if doc["kind"] != "Deployment" and not suspended or doc["metadata"]["name"] == "issuer":
            d.create(d.T, doc)
    d.k(d.T, "wait", "--for=condition=complete", "job/migrate-r03", "--timeout=120s")
    # The database operator: runtime scope, the developer's registration,
    # the approved build and two memberships. The scope does not require
    # two people yet.
    publisher = Path("deploy/pack-publisher.sql").read_text()
    query(
        Path("deploy/tenant-isolation.sql").read_text()
        + "\\set tenant %s\n\\set ns %s\n" % (TENANT, NAMESPACE)
        + Path("deploy/staging-binding.sql").read_text()
        + "".join("\\set %s %s\n" % (name, release[key]) for name, key in [
            ("developer", "developer"), ("publisher", "publisher"), ("builder", "builder"),
            ("digest", "permit"), ("source", "source"), ("release", "release")])
        + "\\set reference PACK-1\n\\set action enroll\n" + publisher
        + "\\set action approve\n" + publisher
        + "".join(
            "INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) "
            "VALUES('%s','%s','%s','%s','%s','workflow-operator','operations');\n"
            % (TENANT, NAMESPACE, name, ISSUER, name)
            for name in ["ops", "john"]
        )
    )
    d.k(d.T, "rollout", "status", "deployment/issuer", "--timeout=120s")
    for doc in deployments:
        d.create(d.T, doc)
    for doc in deployments:
        d.k(d.T, "rollout", "status", "deployment/" + doc["metadata"]["name"], "--timeout=240s")
    started = lambda role: d.k(d.T, "logs", "deployment/" + role, "-c", "main", "--tail=200")
    for role in ROLES:
        assert '"composition":"core"' in started(role), (role, started(role))
    print("deployed composition ready: the core alone", flush=True)

    scope = "tenant='%s' AND ns='%s'" % (TENANT, NAMESPACE)
    in_run = scope + " AND run_id='%s'"
    # A flow with a human node is refused when it is published. That is the
    # cell's compiler and not the missing module: a signed Pack declares no
    # assignment, so the flow is refused the same way after the module is
    # added, below. That the core alone has no handler for such a node is
    # shown where a Pack written in Go supplies the assignment, in
    # tests/layers/core.
    d.create(d.T, human("human-core"))
    assert finish("human-core") == ["refused", "human", "INVALID_SCHEMA"]
    # An outside system answers a wait, and the run completes. No case, no
    # member and no human task is involved.
    d.create(d.T, wait("wait-core", "valve-3"))
    word, asked, visit = finish("wait-core")
    assert word == "waiting", word
    assert query("SELECT state FROM wf.runs WHERE %s AND id='%s'" % (scope, asked)) == "WAITING"
    d.create(d.T, reply("reply-core", asked, visit))
    assert finish("reply-core") == ["replied", asked, "COMPLETED"]
    # A task fails on purpose, and one operator closes the incident as failed.
    d.create(d.T, flow("flow-breaks", "unreadable"))
    _, broken, state, claimed, code = finish("flow-breaks")
    assert state == "INCIDENT" and claimed == "worker-" + pool, (state, claimed, code)
    d.create(d.T, close("close-alone", broken, "alone"))
    assert finish("close-alone") == ["closed", broken, "FAILED"]
    for stmt, want in [
        ("SELECT state FROM wf.runs WHERE %s AND id='%s'" % (scope, asked), "COMPLETED"),
        ("SELECT actor||' '||role||' '||outcome FROM wf.wait_reply WHERE " + in_run % asked,
         "reply-%s %s approved" % (OUTSIDE, OUTSIDE)),
        ("SELECT string_agg(event_type||':'||actor,',' ORDER BY sequence) FROM wf.history WHERE %s "
         "AND event_type IN ('WAIT_OPENED','WAIT_REPLIED')" % in_run % asked,
         "WAIT_OPENED:canary,WAIT_REPLIED:reply-" + OUTSIDE),
        ("SELECT payload->'output'->>'ticket' FROM wf.history WHERE %s AND event_type='RUN_COMPLETED'"
         % in_run % asked, "T-1"),
        ("SELECT state FROM wf.runs WHERE %s AND id='%s'" % (scope, broken), "FAILED"),
        # The event of the close names the one operator and the reason,
        # and no proposal came before it.
        ("SELECT string_agg(event_type||':'||actor||':'||coalesce(payload->>'actor','')||':'||"
         "coalesce(payload->>'reason','')||':'||coalesce(payload->>'reference',''),',' ORDER BY sequence) "
         "FROM wf.history WHERE %s AND event_type IN ('INCIDENT_REVIEW_PROPOSED','INCIDENT_CLOSED_FAILED')"
         % in_run % broken, "INCIDENT_CLOSED_FAILED:ops:ops:unrecoverable:OPS-7"),
        # Nothing of the process management module was written.
        ("SELECT (SELECT count(*) FROM wf.human_task WHERE %s)+(SELECT count(*) FROM wf.case_record WHERE %s)"
         "+(SELECT count(*) FROM wf.incident_policy WHERE %s)+(SELECT count(*) FROM wf.reconciliation_record WHERE %s)"
         % (scope, scope, scope, scope), "0"),
        ("SELECT count(*) FROM wf.outbox WHERE published_at IS NULL", "0"),
    ]:
        got = query(stmt)
        assert got == want, (stmt, got, want)
    print("PASS: on the core alone an outside system answered the wait of", asked,
          "and one operator closed the incident of", broken, flush=True)

    # The operator adds process management. First the database operator
    # makes the scope require two people. The core alone does not serve
    # such a scope: every replica of its control plane stops being ready.
    query("INSERT INTO wf.incident_policy(tenant,ns,public_key) VALUES('%s','%s','%s')"
          % (TENANT, NAMESPACE, release["reconciliation"]))
    ready = lambda role: d.k(d.T, "get", "deployment/" + role, "-ojsonpath={.status.readyReplicas}")
    d.wait("the core alone left the scope that requires two people",
           lambda: all(ready(role) in ("", "0") for role in ROLES), 120)
    # Then the cell's configuration gets the reconciliation key, and the
    # control plane becomes the default build, which has the review.
    d.k(d.T, "patch", "configmap/cell", "--type=merge", "-p",
        json.dumps({"data": {"TESSORA_RECONCILIATION_KEY": release["reconciliation"]}}))
    for role in ROLES:
        d.k(d.T, "set", "image", "deployment/" + role, "main=" + CONTROL)
    for role in ROLES:
        d.k(d.T, "rollout", "status", "deployment/" + role, "--timeout=240s")
        assert '"composition":"bpm"' in started(role), (role, started(role))
    print("deployed composition ready: with process management", flush=True)
    # The same flow with a human node, refused the same way.
    d.create(d.T, human("human-bpm"))
    assert finish("human-bpm") == ["refused", "human", "INVALID_SCHEMA"]

    # A worker on the custom pool completes a run.
    d.create(d.T, flow("flow-completes", "pump-7"))
    _, done, state, claimed, output = finish("flow-completes")
    assert state == "COMPLETED" and claimed == "worker-" + pool, (state, claimed)
    assert json.loads(output) == {"asset": "pump-7", "hold": True}
    # A task fails on purpose, and the run waits as an incident.
    d.create(d.T, flow("flow-fails", "unreadable"))
    _, failed, state, claimed, code = finish("flow-fails")
    assert state == "INCIDENT" and claimed == "worker-" + pool, (state, claimed, code)
    # Here one operator cannot close: the status offers no event to close
    # and the command that closed an incident on the core alone is refused.
    d.create(d.T, close("close-refused", failed, "refused"))
    assert finish("close-refused") == ["refused", failed, "INCIDENT"]
    # The reconciliation authority records its evidence, then two operators
    # review and close the incident through the deployed control plane.
    reference, evidence = "OPS-1", hashlib.sha256(b"inspection of the unreadable tag").hexdigest()
    query(
        "INSERT INTO wf.reconciliation_record(tenant,ns,run_id,reference,evidence_sha256) "
        "VALUES('%s','%s','%s','%s','%s')" % (TENANT, NAMESPACE, failed, reference, evidence)
    )
    d.create(d.T, review(failed, reference, evidence))
    assert finish("review")[:3] == ["reviewed", failed, "FAILED"]

    for stmt, want in [
        ("SELECT state FROM wf.runs WHERE %s AND id='%s'" % (scope, done), "COMPLETED"),
        ("SELECT state FROM wf.runs WHERE %s AND id='%s'" % (scope, failed), "FAILED"),
        ("SELECT count(*) FROM wf.runs WHERE NOT (%s)" % scope, "0"),
        ("SELECT string_agg(login||':'||tenant||'/'||ns,',' ORDER BY login) FROM wf_security.binding",
         ",".join("%s:%s/%s" % (r, TENANT, NAMESPACE) for r in ["api", "dispatcher", "scheduler"])),
        ("SELECT active||' '||action FROM wf.pack_event WHERE " + scope, release["selector"] + " adopt"),
        ("SELECT count(*) FROM wf.history WHERE %s AND run_id='%s' AND event_type IN "
         "('TASK_SUCCEEDED','RUN_COMPLETED')" % (scope, done), "2"),
        ("SELECT string_agg(event_type||':'||actor,',' ORDER BY sequence) FROM wf.history WHERE %s AND run_id='%s' "
         "AND event_type IN ('INCIDENT_REVIEW_PROPOSED','INCIDENT_CLOSED_FAILED')" % (scope, failed),
         "INCIDENT_REVIEW_PROPOSED:ops,INCIDENT_CLOSED_FAILED:john"),
        ("SELECT count(*) FROM wf.history WHERE %s AND run_id='%s' AND event_type IN "
         "('TASK_SUCCEEDED','RUN_COMPLETED')" % (scope, failed), "0"),
        ("SELECT count(*) FROM wf.outbox WHERE published_at IS NULL", "0"),
    ]:
        got = query(stmt)
        assert got == want, (stmt, got, want)
    print("PASS: a custom-pool worker completed", done, "and operators closed the incident of", failed, flush=True)

    # Phase 2. The pool's worker is now a container that has only curl,
    # beside a Runtime sidecar. Its pod replaces the Go worker's.
    d.k(d.T, "delete", "deployment/" + WORKER, "--wait=true", "--timeout=120s")
    d.wait("the Go worker's pod is gone",
           lambda: d.k(d.T, "get", "pods", "-l", "app=" + WORKER, "-oname") == "", 120)
    d.create(d.T, sidecar(worker, pool))
    d.k(d.T, "rollout", "status", "deployment/" + WORKER, "--timeout=240s")
    # The worker container has no certificate and no broker address.
    spec = json.loads(d.k(d.T, "get", "deployment/" + WORKER, "-ojson"))["spec"]["template"]["spec"]
    curl = [c for c in spec["containers"] if c["name"] == "worker"]
    assert len(curl) == 1 and [m["name"] for m in curl[0]["volumeMounts"]] == ["token", "work"], curl
    assert "env" not in curl[0] and "envFrom" not in curl[0], curl
    absent = sp.run([*d.K, "-n", d.T, "exec", "deployment/" + WORKER, "-c", "worker", "--", "ls", "/identity"],
                    capture_output=True, timeout=60)
    assert absent.returncode != 0, absent

    def listed(name):
        d.create(d.T, runtimes(name, "list", pool))
        word, action, answer = finish(name)
        assert (word, action) == ("runtimes", "list"), (word, action)
        return [r for r in json.loads(answer)["runtimes"] if r["mode"] == "sidecar"]

    d.create(d.T, flow("flow-sidecar", "pump-9"))
    _, through, state, claimed, output = finish("flow-sidecar")
    assert state == "COMPLETED" and claimed == "worker-" + pool, (state, claimed)
    assert json.loads(output) == {"asset": "pump-9", "hold": True}
    cell = "t.tenant='%s' AND t.ns='%s'" % (TENANT, NAMESPACE)
    held = "SELECT s.mode FROM wf.tasks t JOIN wf.runtime_hold h ON (h.tenant,h.ns,h.task_id)=(t.tenant,t.ns,t.id) " \
           "JOIN wf.runtime_session s ON (s.tenant,s.ns,s.id)=(h.tenant,h.ns,h.session) WHERE %s AND t.run_id='%s'"
    assert query(held % (cell, through)) == "sidecar"
    active = listed("runtimes-active")
    assert len(active) == 1 and active[0]["desired"]["state"] == "ACTIVE", active

    # An operator pauses the pool. The worker is told nothing and keeps
    # asking: the Controller refuses the claim and the sidecar hands out
    # no task.
    d.create(d.T, runtimes("runtimes-pause", "pause", pool))
    assert finish("runtimes-pause")[:2] == ["runtimes", "pause"]
    d.create(d.T, flow("flow-paused", "pump-10"))
    waiting = "SELECT count(*) FROM wf.tasks t JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id) " \
              "WHERE %s AND r.input->>'asset'='pump-10' AND t.state='QUEUED' AND t.epoch=0" % cell
    d.wait("the task of the paused pool is queued", lambda: query(waiting) == "1", 120)
    # Longer than the 15 seconds between two reports of a sidecar.
    time.sleep(20)
    assert query(waiting) == "1", "a paused pool took work"
    paused = listed("runtimes-paused")
    assert [(r["desired"]["state"], r["observed"], r["inHand"]) for r in paused] == [("PAUSED", "PAUSED", 0)], paused
    log = d.k(d.T, "logs", "deployment/" + WORKER, "-c", "worker", "--tail=5")
    assert log.split("\n") == ["completed a task"], log
    d.create(d.T, runtimes("runtimes-resume", "resume", pool))
    assert finish("runtimes-resume")[:2] == ["runtimes", "resume"]
    _, resumed, state, claimed, output = finish("flow-paused")
    assert state == "COMPLETED" and claimed == "worker-" + pool, (state, claimed)
    assert json.loads(output) == {"asset": "pump-10", "hold": True}
    assert query(held % (cell, resumed)) == "sidecar"
    assert query("SELECT count(*) FROM wf.outbox WHERE published_at IS NULL") == "0"
    print("PASS: a worker with only curl completed", through, "through the sidecar, and a pause held",
          resumed, "until an operator resumed the pool", flush=True)

    # Phase 3. A task that fails twice and then succeeds completes
    # unattended: the worker calls two attempts retryable failures.
    run = "tenant='%s' AND ns='%s' AND run_id='%%s'" % (TENANT, NAMESPACE)
    task = "t.tenant='%s' AND t.ns='%s' AND t.run_id='%%s'" % (TENANT, NAMESPACE)
    attempts = "SELECT count(*)||' '||coalesce(string_agg(a.disposition,',' ORDER BY a.epoch),'') FROM wf.attempts a " \
               "JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(a.tenant,a.ns,a.task_id) WHERE " + task
    d.create(d.T, flow("flow-retries", "flaky-1"))
    _, retried, state, claimed, output = finish("flow-retries")
    assert state == "COMPLETED" and claimed == "worker-" + pool, (state, claimed)
    assert json.loads(output) == {"asset": "flaky-1", "hold": True}
    for stmt, want in [
        ("SELECT string_agg(payload->>'epoch'||':'||(payload->>'delaySeconds'),',' ORDER BY sequence) FROM wf.history "
         "WHERE %s AND event_type='TASK_RETRY_SCHEDULED'" % run % retried, "1:1,2:2"),
        ("SELECT count(*) FROM wf.history WHERE %s AND event_type IN ('INCIDENT_OPENED','TASK_FAILED')" % run % retried, "0"),
        ("SELECT t.state||' '||t.epoch FROM wf.tasks t WHERE " + task % retried, "SUCCEEDED 3"),
        ("SELECT count(*) FROM wf.attempts a JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(a.tenant,a.ns,a.task_id) "
         "WHERE " + task % retried, "3"),
    ]:
        got = query(stmt)
        assert got == want, (stmt, got, want)
    print("PASS: a task that failed twice completed", retried, "on its third attempt, unattended", flush=True)

    # A pool runs more than two tasks at once, and each of them runs
    # longer than a minute: three slow tasks side by side in the one pod.
    slow = ["slow-%d" % n for n in (1, 2, 3)]
    for asset in slow:
        d.create(d.T, flow("flow-" + asset, asset))
    leases = "SELECT count(*) FROM wf.attempts a JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(a.tenant,a.ns,a.task_id) " \
             "WHERE %s AND t.pool='%s' AND a.disposition IS NULL AND a.expires_at>clock_timestamp()" % (cell, pool)
    d.wait("three tasks are in hand at once", lambda: query(leases) == "3", 60)
    busy = listed("runtimes-busy")
    assert [(r["desired"]["state"], r["inHand"]) for r in busy] == [("ACTIVE", 3)], busy
    for asset in slow:
        _, took, state, claimed, output = finish("flow-" + asset)
        assert state == "COMPLETED" and claimed == "worker-" + pool, (asset, state, claimed)
        assert json.loads(output) == {"asset": asset, "hold": True}
        # One claim, held from the first event to the last through more
        # than one lease of 60 seconds.
        seconds = query(
            "SELECT floor(extract(epoch FROM max(created_at) FILTER(WHERE event_type='TASK_SUCCEEDED')"
            "-min(created_at) FILTER(WHERE event_type='TASK_CLAIMED'))) FROM wf.history WHERE " + run % took)
        assert SLOW <= int(seconds) < TASK_SECONDS, (asset, seconds)
        assert query(attempts % took) == "1 success", (asset, query(attempts % took))
    assert query("SELECT count(*) FROM wf.outbox WHERE published_at IS NULL") == "0"
    # Work item 19. Every event that this deployment wrote is a link of
    # its run's hash chain. The chain is computed here, not by the store.
    links = chained(json.loads(query(
        "SELECT json_agg(json_build_array(run_id,sequence,id,event_type,payload,live_prefix) ORDER BY run_id,sequence)"
        " FROM wf.history")))
    assert links > 20, links
    print("PASS: three tasks ran at once for over a minute each in one pool, and all", links,
          "events are chained", flush=True)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions required")
    os.chdir(ROOT)
    main()
