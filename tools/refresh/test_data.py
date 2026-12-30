import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import data


class RefreshTests(unittest.TestCase):
    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name)
        self.target = root / "prices.json"
        self.staged = root / "next.json"
        self.row = {"provider": "vendor", "id": "same", "as_of": "2026-01-01"}
        self.target.write_text(json.dumps([self.row]), encoding="utf-8")

    def test_invalid_json_does_not_silently_become_a_rate(self):
        for bad in ('{"rate":0,"rate":1}', 'NaN', '1e999', '-Infinity'):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                self.staged.write_text(bad, encoding="utf-8")
                data.read_json(self.staged)

    def test_archived_rates_do_not_count_for_route_coverage(self):
        other = dict(self.row, route="second")
        with self.assertRaises(ValueError):
            data.review("prices", [self.row, other], [self.row, dict(other, archived=True)])
        with patch("builtins.print"):
            data.review("prices", [self.row, dict(other, archived=True)], [self.row])

    def test_missing_route_and_older_or_empty_snapshots_fail(self):
        for after in ([], [dict(self.row, provider="other")], [dict(self.row, as_of="2025-12-31")]):
            with self.subTest(after=after), self.assertRaises(ValueError):
                data.review("prices", [self.row], after)

    def test_concurrent_changes_survive_publication(self):
        original = self.target.read_bytes()
        self.staged.write_bytes(b"candidate")
        self.target.write_bytes(b"edited")
        with self.assertRaises(ValueError):
            data.publish(self.target, self.staged, original)
        self.assertEqual(self.target.read_bytes(), b"edited")
        data.publish(self.target, self.staged, b"edited")
        self.assertEqual(self.target.read_bytes(), b"candidate")
        self.assertFalse(self.staged.exists())
