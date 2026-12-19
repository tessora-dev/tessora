"""Single-host control. Only js-0 and js-1 run in disposable QEMU guests."""

import re

import drill as d
from domains import Domains


class Local(Domains):
    def open(self, tmp):
        print("SINGLE HOST OrbStack, no friday fault coverage")
        self.db = "primary"

    def sql(self, stmt):
        return d.sql(stmt, self.db)

    def start_primary(self, args):
        self.args = args
        d.stateful(
            "primary",
            "postgres",
            args,
            "postgres",
            "pg",
            ["initdb", "--auth-local=trust", "--auth-host=reject", "-D", "/store/db"],
        )
        d.k(d.D, "rollout", "status", "sts/primary", "--timeout=70s")
        d.service("peers", {"app": "nats"}, 6222, True)
        d.service("nats", {"app": "nats"}, 4222)
        d.service("bridge", {"instance": "west"}, 6222)
        self.conf_template = (d.HERE / "nats.conf").read_text()
        passive = re.sub(
            r"routes: \[.*?\]",
            "routes: [nats://127.0.0.1:6222]",
            self.conf_template,
            flags=re.DOTALL,
        )
        d.create(
            d.D,
            {
                "apiVersion": "v1",
                "kind": "ConfigMap",
                "metadata": {"name": "west"},
                "data": {"nats.conf": passive},
            },
        )

        def one(ns, obj):
            obj["spec"]["replicas"] = 1
            # Only the two VM pods should be client endpoints.
            obj["spec"]["selector"]["matchLabels"]["app"] = "west"
            d.create(ns, obj)

        d.stateful(
            "west",
            "nats",
            ["nats-server", "-c", "/config/nats.conf"],
            "broker",
            "west",
            submit=one,
        )

    def stop_primary(self):
        for name in ("primary", "west"):
            d.k(d.D, "scale", "sts/" + name, "--replicas=0")
            d.wait(
                "stopped " + name,
                lambda name=name: (
                    not d.k(d.D, "get", "pods", "-l", "instance=" + name, "-oname")
                ),
            )

    def rebuild(self, tmp, *, pod, query, replicas):
        # Keep the new replica out of the promoted primary service.
        def replica(ns, obj):
            obj["spec"]["selector"]["matchLabels"]["instance"] = "reseed"
            d.create(ns, obj)

        conn = "host=postgres.data.svc user=replica sslmode=verify-full sslrootcert=/replica/ca.crt sslcert=/replica/tls.crt sslkey=/replica/tls.key"
        d.stateful(
            "standby",
            "postgres",
            self.args,
            "postgres",
            "pg",
            [
                "pg_basebackup",
                "--checkpoint=fast",
                "--wal-method=fetch",
                "-D",
                "/store/db",
                "-R",
                "-d",
                conn,
            ],
            submit=replica,
        )
        d.k(d.D, "scale", "sts/west", "--replicas=1")
        d.k(d.D, "rollout", "status", "sts/standby", "--timeout=90s")
        self.db = "standby"
        d.wait(
            "streaming",
            lambda: (
                query(
                    "SELECT count(*) FROM pg_stat_replication WHERE state='streaming'"
                )
                == str(replicas)
            ),
        )
        self.check_streams(tmp, True, 0)
