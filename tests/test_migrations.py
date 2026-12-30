"""Every installer applies every migration, and new ones record themselves."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]
FILES = sorted(p.name for p in (ROOT / "migrations").glob("*.sql"))
LEDGER = 36


class Migrations(unittest.TestCase):
    def test_numbers(self):
        self.assertEqual([int(name[:3]) for name in FILES], list(range(2, len(FILES) + 2)))

    def test_ledger(self):
        text = (ROOT / "migrations/036_ledger.sql").read_text()
        rows = re.findall(r"\((\d+),'(\w+)',(true|false)\)", text)
        self.assertEqual(rows[0], ("1", "kernel", "true"))
        self.assertEqual([(int(v), n) for v, n, _ in rows[1:]],
                         [(int(f[:3]), f[4:-4]) for f in FILES if int(f[:3]) <= LEDGER])

    def test_later_steps_record_themselves(self):
        for name in FILES:
            version = int(name[:3])
            if version > LEDGER:
                text = re.sub(r"\s+", "", (ROOT / "migrations" / name).read_text())
                self.assertIn(f"INSERTINTOwf_meta.migration(version,name)VALUES({version},'{name[4:-4]}');", text)

    def test_installers(self):
        for path, first in (("deploy/core/install.psql", 2), ("deploy/pilot-upgrade.psql", 14), ("compose.yaml", 2)):
            text = (ROOT / path).read_text()
            order = re.findall(r"(?:\\ir |- \./)\S*?(\d{3}_\w+\.sql)", text)
            self.assertEqual(order, [f for f in FILES if int(f[:3]) >= first], path)
