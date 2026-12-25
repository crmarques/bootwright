"""Proves: CALLS-27, SERVICES-41, SERVICES-81, SERVICES-84 (the part of the helpers)."""

import json
import os
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import support  # noqa: F401

from bootwright.access_log import AccessLog
from bootwright.call import Failure

PATH = "4f1c2a"


def line(uri, status=200, size=0):
    path, _, query = uri.partition("?")
    return json.dumps({"time": "2026-12-24T23:00:00+00:00", "client": "192.0.2.10", "method": "GET", "path": path, "query": query,
                       "range": "", "status": str(status), "bytes": str(size)}) + "\n"


class Log(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.file = pathlib.Path(folder.name, "access.log")
        self.log = AccessLog(str(self.file), PATH)

    def add(self, text):
        with open(self.file, "a", encoding="utf-8") as stream:
            stream.write(text)

    def test_reports_come_once_and_in_order(self):
        self.assertEqual([], self.log.poll())
        self.add(line("/%s/report/started" % PATH, 404) + line("/other/report/failed?no") + "no json\n[]\n" + line("/%s/ks.cfg" % PATH, 200, 9))
        self.assertEqual([("started", "")], [found[:2] for found in self.log.poll()])
        second = line("/%s/report/failed?disk%%20wwn-0x1+is%%20missing%%3F" % PATH, 204)
        self.add(second[:50])
        self.assertEqual([], self.log.poll())
        self.add(second[50:])
        self.assertEqual([("failed", "disk wwn-0x1 is missing?")], [found[:2] for found in self.log.poll()])
        self.assertEqual([], self.log.poll())
        self.assertEqual(["started", "failed"], [found.stage for found in self.log.reports])
        self.assertEqual(1798153200, self.log.reports[0].time)

    def test_a_new_file(self):
        self.add(line("/%s/report/one" % PATH) * 2)
        self.assertEqual(2, len(self.log.poll()))
        self.file.unlink()
        self.add(line("/%s/report/two" % PATH))
        self.assertEqual(["two"], [found.stage for found in self.log.poll()])

    def test_only_an_ordinary_file(self):
        real = self.file.with_name("real")
        real.write_text(line("/%s/report/one" % PATH))
        for make in (lambda: self.file.symlink_to(real), lambda: os.mkfifo(self.file), self.file.mkdir):
            make()
            with self.assertRaises(Failure) as raised:
                self.log.poll()
            self.assertIn("no ordinary file", raised.exception.message)
            self.file.rmdir() if self.file.is_dir() else self.file.unlink()
        self.assertEqual([], self.log.reports)

    def test_the_medium(self):
        self.log._start -= 1000
        # The last two are how the core proves the server before the start.
        self.add(line("/%s/boot.iso" % PATH, 404, 100) + line("/other/boot.iso", 200, 100) + line("/%s/boot.iso" % PATH, 206, 1) * 2)
        self.log.must_be_read("boot.iso", limit=2000)
        with self.assertRaises(Failure) as raised:
            self.log.must_be_read("boot.iso")
        self.assertEqual("calls.medium-not-read", raised.exception.code)
        self.assertIn("within 15 minutes", raised.exception.message)
        self.assertEqual(0, self.log.bytes_read("boot.iso"))
        self.add(line("/%s/boot.iso" % PATH, 206, 70) + line("/%s/boot.iso" % PATH, 206, 30))
        self.log.must_be_read("boot.iso")
        self.assertEqual(100, self.log.bytes_read("boot.iso"))


if __name__ == "__main__":
    unittest.main()
