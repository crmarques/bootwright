"""A process that ends anywhere in between, and the command after it."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import UUID, Case, Stopped, main  # noqa: E402


class Interrupted(Case):
    """What `apply` does after a command that ended anywhere in `start`: read, remove, create, start (BUILD-15)."""

    def go_on(self):
        self.bmc.events, self.killed, before = [], False, dict(self.record)
        self.clock.skipped += 30
        found = self.run_operation("read", record=before)
        self.assertIn(found.name, ("present", "partial"))
        self.record = before
        self.run_operation("remove")
        self.assertEqual(("Off", None), (self.bmc.power, self.bmc.image))
        self.record = {"medium": before["medium"]} if "medium" in before else {}
        self.run_operation("create")
        self.start("second")
        self.assertEqual(("On", self.inserted("second"), ("reset", "On")), (self.bmc.power, self.bmc.image, self.bmc.effects[-1]))

    # Proves: BUILD-15, BUILD-16, MACHINES-105, MACHINES-106, REDFISH-18
    def test_after_any_cut(self):
        cuts = 0
        for when in ("before", "after"):
            for number in range(20):
                with self.subTest((number, when)):
                    self.setUp()
                    self.record = {"nativeID": UUID}
                    self.cut = [number, when]
                    try:
                        self.start()
                    except Stopped:
                        cuts += 1
                    else:
                        self.cut = None
                        break
                    # Never an effect of which the record says nothing.
                    self.assertTrue("insert" not in self.bmc.effects or "medium" in self.record)
                    self.assertTrue(("reset", "On") not in self.bmc.effects or self.record["started"])
                    self.go_on()
        self.assertEqual(12, cuts)  # before and after three outputs and three effects

    # Proves: CALLS-5, DESTROY-85
    def test_a_removal_after_any_cut(self):
        for when in ("before", "after"):
            for number in range(4):
                with self.subTest((number, when)):
                    self.setUp()
                    self.record = {"nativeID": UUID, "medium": main.mark_of(self.url()), "started": self.ago(60)}
                    self.bmc.power, self.bmc.image, self.cut = "On", self.inserted(), [number, when]
                    self.assertRaises(Stopped, self.run_operation, "remove")
                    self.killed = False
                    self.clock.skipped += 30
                    self.run_operation("remove")
                    self.assertEqual([("reset", "ForceOff"), "eject", ("boot", "Hdd")], self.bmc.effects)
                    self.assertEqual("present", self.run_operation("read", record=self.record).name)


class InterruptedStandard(Interrupted):
    style = "standard"


if __name__ == "__main__":
    unittest.main()
