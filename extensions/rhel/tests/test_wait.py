"""`wait`: what the installer says in the access log becomes the end of the unit.

Proves: RHEL-70, RHEL-73, RHEL-74, OS-89, OS-91, OS-92, CALLS-27, DISKS-8
"""

import pathlib
import sys
import tempfile
import unittest
import unittest.mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from support import MIB, Server, call_for, machine, objects, quiet

from MachineOS import main
from bootwright.call import Failure
from lib import installer

ROOT = {"serialNumber": "ROOT1", "wwn": "0x5000000000000001", "sizeBytes": 64 * MIB}


class Wait(unittest.TestCase):
    def setUp(self):
        quiet(self)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.server = Server(self, folder.name)
        self.addCleanup(setattr, main, "EVERY", main.EVERY)
        main.EVERY = 0.01
        self.addCleanup(setattr, main, "SILENCE", main.SILENCE)

    def call(self, spec=None, limit=3600):
        return call_for("wait", spec, limit=limit, inputs={"accessLog": str(self.server.log), "path": self.server.path})

    def say(self, stage, **members):
        self.server.write("report/" + stage, 204, installer.encode(members))

    def fails(self, code, call=None):
        with self.assertRaises(Failure) as raised:
            main.wait(call or self.call())
        self.assertEqual(code, raised.exception.code)
        return raised.exception

    def test_good_end(self):
        self.server.write("install.iso", 206, size=2048)
        self.say("started")
        self.say("proved", **ROOT)
        self.say("installing")
        self.say("configuring")
        self.say("finished")
        for _ in range(2):  # the second time after an interruption: the log still says everything
            call = self.call()
            self.assertIsNone(main.wait(call))
            self.assertEqual({"rootDisk": ROOT}, call.kept)
            self.assertEqual(5, len(call.steps))

    def test_the_disk_is_saved_before_the_end(self):
        self.say("proved", **ROOT, reason="not an output")
        self.say("stopped", code="rhel.installer", message="It broke.")
        call = self.call()
        self.fails("rhel.installer", call)
        self.assertEqual({"rootDisk": ROOT}, call.kept)

    def test_reason_with_evidence(self):
        self.say("disk", name="sda", model="EXAMPLE", serialNumber="A1+B/2 é", wwn="", sizeBytes=5, reason="too small")
        self.say("log", file="anaconda.log", part=1, text="first\nsecond")
        self.say("stopped", code="safety.identity", message="None fits: 100%.")
        failure = self.fails("safety.identity")
        self.assertEqual("None fits: 100%.", failure.message)
        self.assertEqual("sda: EXAMPLE, serial number A1+B/2 é, WWN none, 5 bytes: too small\n[anaconda.log] first\n[anaconda.log] second", failure.detail)

    def test_code_that_makes_no_sense(self):
        self.say("stopped", code="Not A Code", message="")
        self.assertIn("without a reason", self.fails("rhel.installer").message)

    def test_reports_of_another_path(self):
        self.server.path, path = "fedcba9876543210", self.server.path
        self.say("finished")
        self.server.path = path
        self.fails("os.no-report", self.call(limit=1))

    def test_nothing_read_the_medium(self):
        limit, main.AccessLog.must_be_read.__defaults__ = main.AccessLog.must_be_read.__defaults__, (0,)
        self.addCleanup(setattr, main.AccessLog.must_be_read, "__defaults__", limit)
        self.server.write("other.iso", 200, size=10)
        self.fails("calls.medium-not-read")
        # The medium of a virtual machine can come to it in another way.
        main.SILENCE = 0
        virtual = machine(providerRef="virtual", profileRef="small", nics=[{"name": "eno1", "macAddress": "02:00:00:00:00:01"},
                                                                           {"name": "eno2", "macAddress": "02:00:00:00:00:02"}])
        self.fails("os.no-report", self.call(virtual))

    def test_no_report(self):
        main.SILENCE = 0
        self.server.write("install.iso", 206, size=2048)
        message = self.fails("os.no-report").message
        for text in ("192.0.2.10", "VLAN 20", "`bond0`", "firewall", "clock"):
            self.assertIn(text, message)

    def test_reports_that_come_between_two_looks(self):
        """Each question about the log reads it again, and can meet new reports."""
        real = main.AccessLog.bytes_read

        def bytes_read(log, name):
            found = real(log, name)
            if not log.reports:
                self.server.write("install.iso", 206, size=2048)
                self.say("started")
                self.say("proved", **ROOT)
                self.say("finished")
                real(log, name)
            return found
        with unittest.mock.patch.object(main.AccessLog, "bytes_read", bytes_read):
            call = self.call(limit=62)
            self.assertIsNone(main.wait(call))
        self.assertEqual({"rootDisk": ROOT}, call.kept)
        self.assertEqual(3, len(call.steps))

    def test_no_end(self):
        self.say("started")
        self.say("installing")
        failure = self.fails("os.installer-unfinished", self.call(limit=1))
        self.assertRegex(failure.message, r"`installing` at 20\d\d-")


if __name__ == "__main__":
    unittest.main()
