"""Reconcile a sealed synthetic stream before PostgreSQL promotion."""

import argparse
import json
import os
import secrets
import signal
import subprocess as sp
from pathlib import Path

import drill as d
import no_candidate
import partition as p
import receipt
from domains import Domains, query


def info(cli, name):
    return json.loads(d.run(*cli, "stream", "info", name, "-j"))


def current(cli, leader=None, all_nodes=False):
    try:
        group = info(cli, "ELECTION")["cluster"]
    except sp.CalledProcessError:
        return False
    live = {
        r["name"]
        for r in group.get("replicas", [])
        if r.get("current") and not r.get("offline")
    }
    expected = {"js-0", "js-1"}
    if all_nodes:
        expected.add("west-0")
    elected = group.get("leader")
    return (
        elected in expected
        and (leader is None or leader == elected)
        and expected <= live | {elected}
    )


def snapshot(cli):
    results = {}
    for name in ("WORK", "RESULTS", "CHECK"):
        stream = info(cli, name)
        state = stream["state"]
        results[name] = (
            stream["created"],
            state["first_seq"],
            state["last_seq"],
            state["messages"],
        )
    return results


class Election:
    def __init__(self, crash=False):
        self.crash = crash
        self.run = secrets.token_hex(12)

    def record(self, event):
        with self.path.open("a", encoding="utf-8") as f:
            print(json.dumps(event), file=f)
            f.flush()
            os.fsync(f.fileno())

    def probe(self, cli, mode, *ids):
        return d.run(
            str(self.path.parent / "probe"),
            cli[1].removeprefix("--server="),
            str(self.path.parent),
            "election",
            mode,
            *ids,
        ).splitlines()

    def prepare(self, tmp):
        self.path = Path(tmp) / "attempts.jsonl"
        self.path.touch(mode=0o600, exist_ok=False)
        with d.admin(tmp, "js-1") as cli:
            cfg = Path(tmp) / "election.json"
            cfg.write_text(
                json.dumps(
                    {
                        "name": "ELECTION",
                        "subjects": ["probe.election"],
                        "storage": "file",
                        "num_replicas": 3,
                        "deny_delete": True,
                        "deny_purge": True,
                    }
                )
            )
            d.run(*cli, "stream", "add", "ELECTION", "--config", cfg, "--defaults")
            self.probe(cli, "open", self.run + "-open")
            d.wait("election replicas current", lambda: current(cli, all_nodes=True))
            self.created = info(cli, "ELECTION")["created"]

    def arm(self, tmp):
        with d.admin(tmp, "js-1") as cli:
            d.wait("two surviving election replicas", lambda: current(cli))
            if not current(cli, "js-1"):
                d.run(
                    *cli,
                    "stream",
                    "cluster",
                    "step-down",
                    "ELECTION",
                    "--preferred=js-1",
                    "--force",
                )
            d.wait("js-1 election leader", lambda: current(cli, "js-1"))
            self.before = snapshot(cli)
            print("pre-fence streams", self.before)

    def attempt(self, tmp, i):
        key = f"{self.run}-{i}"
        with d.admin(tmp, "js-1") as cli:
            self.record([key, "pending"])
            (outcome,) = self.probe(cli, "attempt", key)
            self.record([key, outcome])
            print("isolated publish", i, outcome)

    def capture_cut(self, cli, ids):
        # Keep the acknowledgment outside the killed seal process. No mutation
        # is retried if this receipt or the independently synced journal is lost.
        path = self.path.with_name("cut.json")
        with path.open("xb") as f:
            proc = sp.run(
                [
                    str(self.path.parent / "probe"),
                    cli[1].removeprefix("--server="),
                    str(self.path.parent),
                    "election",
                    "crash",
                    *ids,
                ],
                stdout=f,
                timeout=25,
                check=False,
            )
            f.flush()
            os.fsync(f.fileno())
        if proc.returncode != -signal.SIGKILL:
            raise RuntimeError("controller SIGKILL not proven")
        ack = json.loads(path.read_bytes())
        stream = info(cli, "ELECTION")
        assert not stream["config"].get("sealed", False)
        assert ack["IDs"] == ids and ack["Sequence"] == stream["state"]["last_seq"]
        assert stream["created"] == self.created and snapshot(cli) == self.before
        assert receipt.route() == "primary" and query(receipt.READ_ONLY) == "t"
        print(
            "controller SIGKILL after PubAck",
            ack["Sequence"],
            "unsealed, routing closed",
        )
        return ack

    def crash_controller(self, cli, ids):
        self.capture_cut(cli, ids)
        entries = [json.loads(line) for line in self.path.read_text().splitlines()]
        restored = [self.run + "-open", *journal(self.run, entries), self.run + "-cut"]
        assert restored == ids
        late = self.probe(cli, "resume", *restored)
        assert self.probe(cli, "resume", *restored) == late
        print("independent controller restart and repeat review matched")
        return late

    def check(self, tmp, *, final=False, outage=None, barrier=None, prior=None):
        entries = [json.loads(line) for line in self.path.read_text().splitlines()]
        unknown = journal(self.run, entries)
        with d.admin(tmp, "js-1") as cli:
            d.wait("election quorum restored", lambda: current(cli, all_nodes=final))
            assert info(cli, "ELECTION")["created"] == self.created
            if not final:
                assert snapshot(cli) == self.before
            ids = [self.run + "-open", *unknown, self.run + "-cut"]
            if self.crash and not final:
                late = self.crash_controller(cli, ids)
            else:
                late = self.probe(cli, "audit" if final else "seal", *ids)
            print(
                "timed out",
                len(unknown),
                "quarantined",
                len(late),
                "absent",
                len(unknown) - len(late),
            )
            if final:
                assert late == self.late
            else:
                assert snapshot(cli) == self.before
                self.late = late
                if not late:
                    raise RuntimeError("late commit not reproduced, promotion withheld")
                print("late sequence inventory", list(enumerate(late, 2)))


def journal(run, entries):
    if len(entries) != 6:
        raise RuntimeError("incomplete attempt journal")
    unknown = []
    for i in range(3):
        key = f"{run}-{i}"
        pending, result = entries[2 * i : 2 * i + 2]
        if pending != [key, "pending"] or result not in (
            [key, "unknown"],
            [key, "unrouted"],
        ):
            raise RuntimeError("invalid attempt journal")
        if result[1] == "unknown":
            unknown.append(key)
    return unknown


def exercise(cell, tmp, job, *, crash=False):
    election = Election(crash)
    no_candidate.exercise(cell, tmp, job, election=election)
    election.check(tmp, final=True)
    print("PASS sealed election inventory unchanged after three-voter recovery")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--crash",
        action="store_true",
        help="Kill the seal controller immediately after closing PubAck",
    )
    args = parser.parse_args()
    p.run_drill(
        Domains,
        lambda cell, tmp, job: exercise(cell, tmp, job, crash=args.crash),
        standbys=Domains.start_guests,
    )
