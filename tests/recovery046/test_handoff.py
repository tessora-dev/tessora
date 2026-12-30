import contextlib
import io
from pathlib import Path
import tempfile
import unittest

import handoff as h


class HandoffTest(unittest.TestCase):
    revision = "a" * 40

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name)
        self.report = {}
        self.snapshots = {}
        for tenant in ("acme", "beta"):
            rows = []
            for i in range(27):
                root = tenant + str(i)
                work = 3 if i < 22 else 1
                rows.append(dict(root=root, current=root + "a" if i < 2 else root,
                                 kind="map" if i < 22 else "review", status="COMPLETED",
                                 attempts=work, results=work, receipts=1, migrated=i < 2))
            self.snapshots[tenant] = rows
            self.report[tenant] = [dict(row, latency_ms=10) for row in rows]
        image = "sha256:" + "b" * 64
        restore = ["baseline 7cf9a75d153b442e966b1527d56c63ed12d8ea64 candidate "
                   + self.revision + " postgres " + image]
        for i, role in enumerate(("oldreader", "newreader", "recovery")):
            restore.append(f"image {role} {image} binary " + str(i)*64)
        restore.extend(["fresh cell 1", *h.RESTORE, "fresh cell 2", *h.RESTORE,
                        "PASS two clean pilot runs and cleanup"])
        effects = [f"--- PASS: Test{name} (1.00s)" for name in h.TESTS]
        effects += [f"    --- PASS: TestEffect046Reconcile/{name} (1.00s)" for name in h.SUBTESTS]
        effects += ["consumer exit=76, sequence=1, deliveries=2, blocked writers=2, ack floor=1"]
        self.data = {
            "mixed.txt": (h.PROBE + "\n--- PASS: TestPilot044 (1.00s)\n").encode(),
            "effects.txt": "\n".join(effects).encode(),
            "restore.txt": "\n".join(restore).encode(),
            "roots.json": h.encode(self.report),
            "summary.json": h.encode(h.audit(self.report, self.snapshots, 4, 5)),
        }
        for tenant, rows in self.snapshots.items():
            self.data[f"roots.json.{tenant}.json"] = h.encode(rows)
        self.write()

    def write(self):
        for name, value in self.data.items():
            (self.path / name).write_bytes(value)
        raw = h.manifest(self.revision, self.data)
        (self.path / "manifest.json").write_bytes(raw)
        self.pin = h.digest(raw)

    def verify(self):
        with contextlib.redirect_stdout(io.StringIO()):
            h.verify(self.path, self.revision, self.pin)

    def test_complete(self):
        self.verify()

    def test_external_pin(self):
        self.pin = "0" * 64
        self.assertRaises(ValueError, self.verify)

    def test_wrong_revision(self):
        self.revision = "b" * 40
        self.assertRaises(ValueError, self.verify)

    def test_interrupted(self):
        (self.path / "manifest.json").unlink()
        self.assertRaises(ValueError, self.verify)

    def test_symlink(self):
        p = self.path / "mixed.txt"
        p.unlink()
        p.symlink_to("summary.json")
        self.assertRaises(ValueError, self.verify)

    def test_census_difference(self):
        self.snapshots["beta"][1]["receipts"] = 0
        self.data["roots.json.beta.json"] = h.encode(self.snapshots["beta"])
        self.write()
        self.assertRaises(h.ReconciliationError, self.verify)

    def test_reject_incomplete_even_if_rehashed(self):
        for name, phrase in [("mixed.txt", h.PROBE), ("effects.txt", "withdrawn_record"),
                             ("restore.txt", h.RESTORE[-1]), ("summary.json", "completed")]:
            with self.subTest(name=name):
                original = self.data[name]
                self.data[name] = original.replace(phrase.encode(), b"missing", 1)
                self.write()
                self.assertRaises(ValueError, self.verify)
                self.data[name] = original
