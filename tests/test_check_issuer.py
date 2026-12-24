"""Synthetic placeholders only. No edition keys or independent trust."""

from contextlib import redirect_stdout, redirect_stderr
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import check_issuer as issuer

A = dict(kid="synthetic-a", typ="alpha", alg="EdDSA", crv="Ed25519", kty="OKP", x="A"*43)
B = dict(kid="synthetic-b", typ="beta", alg="EdDSA", crv="Ed25519", kty="OKP", x="B"*42+"A", use="sig")
RAW = (json.dumps([A, B]) + "\n").encode()
PIN = "749d1cb6806ed19df53fc021e27b1dc58647fa03f131c176b13c3f08d7b50f10"
EXPECTED = {
    "synthetic-a": ("alpha", "-", "b045e4976148ee74c8be3c6a3dec831c896d85c563d2d62a874d8d2101a70661"),
    "synthetic-b": ("beta", "sig", "564a33b622ea26a6b9dadc736642c1e112744b85f19bc49097725f078fcf1b53"),
}


@unittest.skipUnless(os.name == "posix", "POSIX file intake")
class Intake(unittest.TestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.path = self.directory / "SENSITIVE"
        self.path.write_bytes(RAW)

    def run_check(self, code, path=None, pin=PIN, root=""):
        env = dict(TESSORA_TRUST=str(self.path if path is None else path),
                   TESSORA_TRUST_SHA256=pin, TESSORA_VERIFY_ROOT=str(root))
        output = io.StringIO()
        with patch.dict(os.environ, env), redirect_stdout(output), redirect_stderr(output):
            self.assertEqual(issuer.main(), code)
        for marker in ("SENSITIVE", PIN, A["kid"], A["x"]):
            self.assertNotIn(marker, output.getvalue())
        return output.getvalue()

    def test_edition_parent_excluded(self):
        root = self.directory / "spec"
        root.mkdir()
        (self.directory / "START-HERE.md").touch()
        with patch.object(issuer, "checklist", return_value=EXPECTED):
            self.run_check(1, root=root)

    def test_fixed_request(self):
        rows = issuer.checklist()
        self.assertEqual(len(rows), 23)
        self.assertEqual(rows["fixture"][:2], ("release", "sig"))
        self.assertEqual(rows["issuer1"][:2], ("tessora-bridge-v1", "-"))
        self.run_check(1)  # Synthetic input cannot match the actual request.
        self.path.write_bytes(issuer.REQUEST.read_bytes().replace(b"| release |", b"| changed |"))
        with patch.object(issuer, "REQUEST", self.path), self.assertRaises(ValueError):
            issuer.checklist()

    def test_exact_bytes(self):
        with patch.object(issuer, "checklist", return_value=EXPECTED):
            message = self.run_check(0)
            self.assertIn("content only", message)
            self.assertIn("verify signatures", message)
            for pin in (PIN.upper(), PIN + "\n", "0"*64, "SENSITIVE"):
                self.run_check(1, pin=pin)
            self.path.write_bytes(RAW.rstrip())
            self.run_check(1)

    def test_blocked(self):
        self.run_check(2, path="")
        self.run_check(2, pin="")
        self.run_check(2, path=self.directory / "missing")

    def test_unsafe(self):
        alias = self.directory / "alias"
        alias.symlink_to(self.directory)
        leaf = self.directory / "leaf"
        leaf.symlink_to(self.path)
        fifo = self.directory / "fifo"
        os.mkfifo(fifo)
        with patch.object(issuer, "checklist", return_value=EXPECTED):
            for path in (leaf, fifo, self.directory):
                self.run_check(1, path)
            self.run_check(1, alias / self.path.name, root=self.directory)
            with patch.object(issuer, "CHECKOUT", self.directory):
                self.run_check(1)
            os.link(self.path, self.directory / "second")
            self.run_check(1)

    def test_replace_after_read(self):
        original = os.fstat
        calls = 0

        def replace_on_second_check(fd):
            nonlocal calls
            calls += 1
            if calls == 2:
                self.path.rename(self.directory / "moved")
                self.path.write_bytes(RAW)
            return original(fd)

        with patch.object(issuer, "checklist", return_value=EXPECTED), \
                patch.object(os, "fstat", replace_on_second_check):
            self.run_check(1)
        self.assertEqual(calls, 2)

    def test_size_and_replacement(self):
        self.path.write_bytes(b" " * issuer.LIMIT)
        before = self.path.lstat()
        self.assertEqual(len(issuer.read_stable(self.path, (), before)), issuer.LIMIT)
        self.path.rename(self.directory / "old")
        self.path.write_bytes(b" " * issuer.LIMIT)
        with self.assertRaises(ValueError):
            issuer.read_stable(self.path, (), before)
        self.path.write_bytes(b" " * (issuer.LIMIT + 1))
        with self.assertRaises(ValueError):
            issuer.read_stable(self.path, (), self.path.lstat())


class Bindings(unittest.TestCase):
    def test_order(self):
        issuer.compare(json.dumps([B, A], sort_keys=True).encode(), EXPECTED)

    def test_shape(self):
        for raw in (b"{}", b"[] []", b"\xff", b"[null,null]", b"[" * 5000,
                    RAW.replace(b'"kid":', b'"k\\u0069d":"SENSITIVE","kid":', 1)):
            with self.assertRaises((ValueError, RecursionError)):
                issuer.compare(raw, EXPECTED)

    def test_mutations(self):
        cases = [[A], [A, B, A], [A, A], [A, {k: v for k, v in B.items() if k != "use"}]]
        cases.extend([{k: v for k, v in A.items() if k != field}, B] for field in A)
        for field, value in (("kid", "unknown"), ("kid", []), ("typ", "beta"), ("use", "sig"),
                             ("use", None), ("alg", "none"), ("kty", "EC"), ("crv", "other"),
                             ("x", B["x"]), ("x", "A"*42+"B"), ("x", A["x"]+"="),
                             ("d", "SENSITIVE"), ("extra", "SENSITIVE")):
            cases.append([{**A, field: value}, B])
        for i, entries in enumerate(cases):
            with self.subTest(case=i), self.assertRaises(ValueError):
                issuer.compare(json.dumps(entries).encode(), EXPECTED)
