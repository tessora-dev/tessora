import unittest
from audit044 import audit
from reconcile044 import ReconciliationError


class AuditTest(unittest.TestCase):
    def setUp(self):
        self.report, self.sql = {}, {}
        for tenant in ("acme", "beta"):
            rows = []
            for i in range(5):
                root = tenant + str(i)
                count = 3 if i < 4 else 1
                rows.append(dict(root=root, current=root + "a" if i < 2 else root,
                                 kind="map" if i < 4 else "review", status="COMPLETED",
                                 attempts=count, results=count, receipts=1, migrated=i < 2))
            self.sql[tenant] = rows
            self.report[tenant] = [dict(row, latency_ms=10) for row in reversed(rows)]

    def test_order_independent(self):
        self.assertTrue(audit(self.report, self.sql, 2, 1)["database_verified"])

    def test_duplicate_replaces_missing_root(self):
        self.sql["beta"][0] = self.sql["beta"][1]
        self.assertRaises(ReconciliationError, audit, self.report, self.sql, 2, 1)

    def test_tenant_swap(self):
        self.sql["beta"] = self.sql["acme"]
        self.assertRaises(ReconciliationError, audit, self.report, self.sql, 2, 1)

    def test_missing_in_both(self):
        self.sql["beta"].pop(3)
        self.report["beta"].pop(1)
        self.assertRaises(ReconciliationError, audit, self.report, self.sql, 2, 1)

    def test_forged_completion(self):
        self.sql["acme"][0]["status"] = "INCIDENT"
        self.assertRaises(ReconciliationError, audit, self.report, self.sql, 2, 1)

    def test_matching_under_count(self):
        for row in (self.sql["acme"][0], self.report["acme"][-1]):
            row.update(attempts=1, results=1)
        self.assertRaises(ReconciliationError, audit, self.report, self.sql, 2, 1)
