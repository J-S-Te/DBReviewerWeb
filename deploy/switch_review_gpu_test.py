import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import switch_review_gpu as gpu


class SwitchTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.route = Path(tmp.name) / "paddle.json"
        self.old = b'{"url":"http://127.0.0.1:18596"}'
        self.route.write_bytes(self.old)
        self.patch("ROUTE", self.route)
        self.health = self.patch("check_gpu")
        self.restart = self.patch("restart")
        self.query = self.patch("query")

    def patch(self, attr, *args):
        p = patch.object(gpu, attr, *args)
        self.addCleanup(p.stop)
        return p.start()

    def test_drain(self):
        self.query.side_effect = ["t", "t", "2", "1", "0", "0", "1"]
        with patch.object(gpu.time, "sleep") as sleep:
            gpu.switch(None, 18597)
        self.assertEqual(sleep.call_count, 2)
        self.restart.assert_called_once()
        self.assertTrue(json.loads(self.route.read_bytes())["url"].endswith(":18597"))

    def test_refuse(self):
        for answers in [["f"], ["t", "f"], ["t", "t", "0", "1"], ["t", "t", OSError()]]:
            self.query.side_effect = answers
            with self.assertRaises((RuntimeError, OSError)):
                gpu.switch(None, 18597)
            self.restart.assert_not_called()
            self.assertEqual(self.route.read_bytes(), self.old)

    def test_bad_health(self):
        self.health.side_effect = [None, RuntimeError()]
        self.query.side_effect = ["t", "t", "0"]
        with self.assertRaises(RuntimeError):
            gpu.switch(None, 18597)
        self.restart.assert_not_called()
        self.assertEqual(self.route.read_bytes(), self.old)

    def test_rollback(self):
        self.health.side_effect = [None, None, RuntimeError()]
        self.query.side_effect = ["t", "t", "0", "0", "0"]
        with self.assertRaises(RuntimeError):
            gpu.switch(None, 18597)
        self.assertEqual(self.restart.call_count, 2)
        self.assertEqual(self.route.read_bytes(), self.old)


if __name__ == "__main__":
    unittest.main()
