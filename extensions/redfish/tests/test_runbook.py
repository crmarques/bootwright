"""A person who follows the runbook brings the machine to the same end as the operations, on the fake BMC."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import MANAGER, SYSTEM, main  # noqa: E402
from pages import EJECT, INSERT, START, Pages  # noqa: E402


class Follow:
    """With each of the two controllers of `fake.py`."""

    # Proves: RUNBOOK-7, RUNBOOK-14, REDFISH-24, REDFISH-25
    def test_the_same_as_the_operations(self):
        def state():
            found = self.bmc.image, dict(self.bmc.boot), self.bmc.power, list(self.bmc.effects)
            self.bmc.effects.clear()
            return found

        def turned_off():
            self.bmc.power, self.bmc.boot["BootSourceOverrideEnabled"] = "Off", "Disabled"
        self.run_operation("create")
        self.start()
        started = state()
        turned_off()
        self.run_operation("eject")
        self.run_operation("power", state="on")
        ended, wanted = state(), dict(self.record)
        self.bmc.power, self.record = "Off", {}
        self.assertEqual({}, self.follow(self.book("create", "start"), **self.how))
        # A block that is pasted again while the machine is off fetches the medium again.
        again = ["insert", "eject"] if self.how else []
        self.assertEqual((*started[:3], again + started[3]), state())
        self.record = wanted
        turned_off()
        self.assertEqual("partial", self.run_operation("read").name)
        self.bmc.power = "On"
        self.bmc.after(0.5, turned_off)
        self.assertEqual({}, self.follow(self.book("off", "eject", "power", "read"), **self.how))
        self.assertEqual(ended, state())
        self.assertEqual("present", self.run_operation("read").name)

    # Proves: RUNBOOK-14, RUNBOOK-40, REDFISH-18
    def test_an_answer_that_got_lost(self):
        self.record["medium"] = main.mark_of(self.url())
        # The person waits a minute before the second try, and then everything can be seen.
        self.bmc.power_delay = self.bmc.eject_delay = self.bmc.fetch_delay = 0
        for operation, method, path, title in self.lost:
            with self.subTest(path):
                self.bmc.power, self.bmc.image = "Off", None if title == INSERT else self.inserted()
                self.bmc.boot = {}
                self.bmc.effects.clear()
                self.bmc.faults = [(method, path, self.how_lost)]
                book = self.book(operation, only=title)
                tries = book.blocks * 2
                if title == START and self.how_lost == "lost":
                    # The machine is off, and only the person can see that no installer ran.
                    tries += [("Let it start again", 'rm -- "$WORK/values/STORE_01_STARTED"', {}, [], []), *book.blocks]
                book.blocks = tries
                self.follow(book, shells=True)
                first, *more = [text for name, text in book.printed if name == title]
                self.assertIn("nobody knows whether", first)
                for text in more[:-1]:
                    self.assertRegex(text, r"The installer was started before[^\n]*\n  rm -- \S*/values/STORE_01_STARTED\n")
                self.assertTrue(more[-1].endswith("\nok\n"), more[-1])
                self.assertEqual("On" if title == START else "Off", self.bmc.power)
                self.assertEqual(None if title == EJECT else self.inserted(), self.bmc.image)
                self.assertLessEqual(self.bmc.effects.count(("reset", "On")), 1)

    # Proves: RUNBOOK-14, REDFISH-20
    def test_the_page_again_after_a_failed_installer(self):
        """The medium is still in the drive, and the new one has another address."""
        self.bmc.power, self.bmc.image = "On", self.inserted("first")
        book = self.book("start", only=INSERT, name="second")
        book.values["STORE_01_MEDIUM"] = main.mark_of(self.url("first"))
        self.assertIn("The machine must be off", self.follow(book)[INSERT])
        self.assertEqual(([], self.inserted("first")), (self.bmc.effects, self.bmc.image))
        self.bmc.power = "Off"
        self.assertEqual({}, self.follow(book, **self.how))
        self.assertEqual(("eject", self.inserted("second")), (self.bmc.effects[0], self.bmc.image))

    # Proves: RUNBOOK-14
    def test_a_finished_machine_is_not_started_again(self):
        self.installed()
        book = self.book("start", only=START)
        book.values["STORE_01_STARTED"] = self.record["started"]
        self.assertIn("The installer was started before (%s)" % self.record["started"], self.follow(book)[START])
        self.assertEqual(([], "Off"), (self.bmc.effects, self.bmc.power))
        self.bmc.power = "On"
        self.assertEqual({}, self.follow(book))
        self.assertIn("Nothing to do: this block started the machine at %s." % self.record["started"], book.printed[-1][1])
        self.assertEqual([], self.bmc.effects)


class Ibmc(Follow, Pages):
    how, how_lost = {"times": 2, "shells": True}, "lost after"
    lost = (("start", "POST", "InsertMedia", INSERT), ("start", "PATCH", SYSTEM, START), ("start", "POST", ".Reset", START),
            ("eject", "POST", "EjectMedia", EJECT))

    # Proves: REDFISH-26
    def test_a_busy_controller_is_asked_again(self):
        busy = self.bmc.error(503, "Base.1.0.ServiceTemporarilyUnavailable")
        self.bmc.faults = [(method, path, busy) for method, path in (
            ("GET", SYSTEM), ("GET", "/EthernetInterfaces/2"), ("GET", "/CD"), ("POST", "InsertMedia"), ("PATCH", SYSTEM), ("POST", ".Reset"))]
        self.assertEqual({}, self.follow(self.book("start")))
        self.assertEqual(([], "On"), (self.bmc.faults, self.bmc.power))

    # Proves: REDFISH-21
    def test_a_medium_that_does_not_arrive(self):
        self.bmc.failed_fetches, self.bmc.shows_early = 1, True
        book = self.book("start")
        failed = self.follow(book)
        self.assertIn("iBMC.1.0.ConnectionFailed", failed[INSERT])
        self.assertIn("The medium is not in the machine", failed[START])
        self.assertEqual("Off", self.bmc.power)
        self.assertEqual({}, self.follow(book))

    # Proves: REDFISH-19
    def test_a_controller_with_several_systems(self):
        self.bmc.managed = [SYSTEM, "/redfish/v1/Systems/2"]
        self.assertEqual({}, self.follow(self.book("start", only=INSERT)))
        self.assertFalse([path for method, path, *_ in self.bmc.requests if method == "POST" and path.startswith(MANAGER)])


class Standard(Follow, Pages):
    style, how, how_lost = "standard", {}, "lost"
    lost = (("start", "POST", "InsertMedia", INSERT), ("start", "POST", ".Reset", START))

    # Proves: REDFISH-19
    def test_a_controller_with_several_systems(self):
        self.bmc.managed = [SYSTEM, "/redfish/v1/Systems/2"]
        self.stopped(INSERT, "no CD drive that only this machine has", "start")
        self.assertEqual([], self.bmc.effects)


if __name__ == "__main__":
    unittest.main()
