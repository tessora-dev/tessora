"""Lose the election supervisor and both local files before sealing."""

import argparse
import json
import multiprocessing as mp
import os
import signal
from dataclasses import asdict
from pathlib import Path

import drill as d
import no_candidate
import partition as p
import receipt
from domains import Domains, query
from election import Election, current, info, journal, snapshot
from hosts import Friday
from local_election import Local


class MissingEvidence(RuntimeError):
    pass


def evidence(items, uid, run, barrier, prior):
    if len(items) != 1:
        raise MissingEvidence("expected exactly one released witness")
    obj = items[0]
    if (
        not obj
        or not uid
        or obj["metadata"]["uid"] != uid
        or obj["metadata"]["name"] != "cut-" + run
        or obj.get("immutable") is not True
    ):
        raise MissingEvidence("missing or replaced witness")
    data = json.loads(obj["data"]["checkpoint"])
    if (
        data["run"] != run
        or data["required"] != asdict(barrier)
        or data["received"] != prior
    ):
        raise MissingEvidence("wrong election or WAL checkpoint")
    ids = [run + "-open", *journal(run, data["entries"]), run + "-cut"]
    if data["ack"]["IDs"] != ids or not 2 <= data["ack"]["Sequence"] <= len(ids):
        raise MissingEvidence("invalid closing acknowledgment")
    return data, ids


def witness(namespace, *args, data=None):
    if namespace == d.D:
        return d.k(namespace, *args, data=data)
    return FridayClient(namespace).k(*args, data=data)


class FridayClient(Friday):
    def __init__(self, namespace):
        self.ns = namespace


def supervise(pipe, tmp, namespace, run):
    e = Election()
    e.run = run
    e.prepare(tmp)
    pipe.send("ready")
    if pipe.recv() != "arm":
        raise RuntimeError("expected arm")
    e.arm(tmp)
    pipe.send("armed")
    for i in range(3):
        if pipe.recv() != i:
            raise RuntimeError("wrong attempt")
        e.attempt(tmp, i)
        pipe.send("attempted")
    required, prior = pipe.recv()
    entries = [json.loads(line) for line in e.path.read_text().splitlines()]
    ids = [run + "-open", *journal(run, entries), run + "-cut"]
    with d.admin(tmp, "js-1") as cli:
        d.wait("election quorum restored", lambda: current(cli))
        assert snapshot(cli) == e.before
        ack = e.capture_cut(cli, ids)
    checkpoint = {
        "run": run,
        "required": required,
        "received": prior,
        "entries": entries,
        "ack": ack,
        "created": e.created,
        "before": e.before,
    }
    obj = {
        "apiVersion": "v1",
        "kind": "ConfigMap",
        "immutable": True,
        "metadata": {"name": "cut-" + run},
        "data": {"checkpoint": json.dumps(checkpoint)},
    }
    uid = witness(
        namespace,
        "create",
        "-f",
        "-",
        "-ojsonpath={.metadata.uid}",
        data=json.dumps(obj),
    )
    # Only this process holds the unlinked inodes. SIGKILL drops the final
    # descriptors and all cached supervisor state together.
    with e.path.open() as attempts, e.path.with_name("cut.json").open() as cut:
        for f in (attempts, cut):
            os.unlink(f.name)
            assert os.fstat(f.fileno()).st_nlink == 0
        pipe.send(uid)
        signal.pause()


class Loss:
    def __init__(self, cell):
        self.run = os.urandom(12).hex()
        self.namespace = d.D
        self.stack = cell.stack
        if not isinstance(cell, Local):
            self.namespace = cell.ns
            uid = d.run(
                *cell.cmd("create", "namespace", cell.ns, "-ojsonpath={.metadata.uid}")
            )
            self.stack.callback(self.cleanup, uid)

    def cleanup(self, uid):
        client = FridayClient(self.namespace)
        if (
            uid
            and client.k("get", "ns", self.namespace, "-ojsonpath={.metadata.uid}")
            == uid
        ):
            client.k("delete", "namespace", self.namespace, "--timeout=90s")

    def prepare(self, tmp):
        ctx = mp.get_context("spawn")
        self.pipe, child = ctx.Pipe()
        self.stack.callback(self.pipe.close)
        self.proc = ctx.Process(
            target=supervise, args=(child, tmp, self.namespace, self.run)
        )
        self.proc.start()
        self.stack.callback(self.stop)
        child.close()
        assert self.receive() == "ready"

    def stop(self):
        if self.proc.is_alive():
            self.proc.kill()
        self.proc.join(10)
        if self.proc.exitcode != -signal.SIGKILL:
            raise RuntimeError("supervisor SIGKILL not confirmed")

    def receive(self):
        if not self.pipe.poll(130):
            raise RuntimeError("supervisor deadline")
        return self.pipe.recv()

    def arm(self, tmp):
        self.pipe.send("arm")
        assert self.receive() == "armed"

    def attempt(self, tmp, i):
        self.pipe.send(i)
        assert self.receive() == "attempted"

    def read(self, uid, barrier, prior):
        records = json.loads(
            witness(
                self.namespace,
                "get",
                "configmaps",
                "-l",
                "released=" + self.run,
                "-ojson",
            )
        )
        return evidence(records["items"], uid, self.run, barrier, prior)

    def check(self, tmp, *, outage, barrier, prior):
        self.pipe.send((asdict(barrier), prior))
        uid = self.receive()
        self.stop()
        path = Path(tmp) / "cut.json"
        assert uid and not path.exists() and not (Path(tmp) / "attempts.jsonl").exists()
        print("supervisor SIGKILL, local receipts lost, witness UID", uid)
        with d.admin(tmp, "js-1") as cli:
            before = info(cli, "ELECTION")
            assert not before["config"].get("sealed", False)
            # Withhold the independent copy. Even a matching, fully replayed
            # database and an observable closing marker cannot replace it.
            try:
                self.read(uid, barrier, prior)
            except MissingEvidence as err:
                print("recovery refused", err)
            else:
                raise RuntimeError("recovery without witness")
            assert receipt.route() == "primary" and query(receipt.READ_ONLY) == "t"
            assert current(cli) and receipt.position(
                query("SELECT pg_last_wal_replay_lsn()")
            ) >= receipt.position(prior)
            state = query(
                r"""\connect tessora
\set ON_ERROR_STOP off
BEGIN;
UPDATE wf.runs SET state=state WHERE false;
\echo :SQLSTATE
ROLLBACK;
"""
            )
            assert state == "25006", state
            print("current database refused UPDATE without witness", state)
            for i, pod in enumerate(outage.pods):
                no_candidate.assert_closed(
                    no_candidate.start(tmp, pod, outage.release, f"closed-witness-{i}")
                )
            assert not info(cli, "ELECTION")["config"].get("sealed", False)
            witness(
                self.namespace,
                "label",
                "configmap",
                "cut-" + self.run,
                "released=" + self.run,
            )
            data, ids = self.read(uid, barrier, prior)
            assert (
                before["created"] == data["created"]
                and before["state"]["last_seq"] == data["ack"]["Sequence"]
            )
            expected = {k: tuple(v) for k, v in data["before"].items()}
            assert snapshot(cli) == expected
            e = Election()
            e.path = Path(tmp) / "attempts.jsonl"
            with e.path.open("x") as f:
                for entry in data["entries"]:
                    print(json.dumps(entry), file=f)
            with path.open("x") as f:
                json.dump(data["ack"], f)
            e.run = self.run
            e.created = data["created"]
            e.late = e.probe(cli, "resume", *ids)
            if not e.late or e.late != e.probe(cli, "resume", *ids):
                raise RuntimeError("incomplete late commit evidence")
            assert snapshot(cli) == expected and current(cli)
            print(
                "witness verified, sealed inventory reviewed twice",
                list(enumerate(e.late, 2)),
            )
            self.restored = e


def exercise(cell, tmp, job):
    loss = Loss(cell)
    no_candidate.exercise(cell, tmp, job, election=loss)
    loss.restored.check(tmp, final=True)
    print("PASS supervisor and receipt loss, independent witness required")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--local", action="store_true", help="Single-host OrbStack control"
    )
    args = parser.parse_args()
    p.run_drill(
        Local if args.local else Domains, exercise, standbys=Domains.start_guests
    )
