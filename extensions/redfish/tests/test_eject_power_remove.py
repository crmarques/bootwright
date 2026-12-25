"""The end of an install, the power and the removal."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import SYSTEM, UUID, Case, main  # noqa: E402

OTHER_UUID = "5c8f2a3e-1d2b-4c5d-9e6f-7a8b9c0d1e2f"
UNCLEAR = {"Inserted": True, "Image": None, "ConnectedVia": "URI"}
EJECT, RESET = "VirtualMedia.EjectMedia", "ComputerSystem.Reset"


class Eject(Case):
    def setUp(self):
        super().setUp()
        self.record = {"nativeID": UUID, "medium": main.mark_of(self.url())}
        self.bmc.image = self.inserted()

    # Proves: REDFISH-25
    def test_our_medium_goes_out_and_the_disk_is_next(self):
        self.bmc.boot = {"BootSourceOverrideEnabled": "Once", "BootSourceOverrideTarget": "Cd"}
        self.run_operation("eject")
        self.assertEqual((["eject", ("boot", "Hdd")], None), (self.bmc.effects, self.bmc.image))
        self.run_operation("eject")
        self.assertEqual(2, len(self.bmc.effects))

    # Proves: REDFISH-24, REDFISH-25
    def test_no_boot_choice_while_the_machine_is_on(self):
        for state in ("On", "PoweringOn"):
            self.bmc.power, self.bmc.image = state, self.inserted()
            self.run_operation("eject")
        self.assertEqual(["eject", "eject"], self.bmc.effects)

    # Proves: REDFISH-25
    def test_no_boot_choice_that_the_bmc_does_not_offer(self):
        self.bmc.targets = ["None", "Cd"]
        self.run_operation("eject")
        self.assertEqual(["eject"], self.bmc.effects)

    # Proves: REDFISH-17, REDFISH-25
    def test_an_etag_that_moved(self):
        self.bmc.faults = [("PATCH", SYSTEM, self.bmc.error(412, "Base.1.0.PreconditionFailed"))]
        self.run_operation("eject")
        self.assertEqual(["eject", ("boot", "Hdd")], self.bmc.effects)

    # Proves: REDFISH-25
    def test_a_refused_disk_is_only_a_note(self):
        for fault in (self.bmc.error(412, "Base.1.0.PreconditionFailed"), self.bmc.error(400, "x"), self.bmc.error(403, "x")):
            with self.subTest(fault[0]):
                self.setUp()
                self.bmc.faults = [("PATCH", SYSTEM, fault)] * 3
                self.run_operation("eject")
                self.assertEqual((["eject"], None), (self.bmc.effects, self.bmc.image))
                self.assertIn("The disk is not selected for the next start.", self.noted()[0])

    # Proves: REDFISH-25
    def test_a_disk_that_reads_back_differently_is_only_a_note(self):
        self.at("write_boot", lambda: self.bmc.boot.update({"BootSourceOverrideEnabled": "Continuous"}))
        self.run_operation("eject")
        self.assertIn("The disk is not selected for the next start.", self.noted()[0])

    # Proves: REDFISH-25, SAFETY-16
    def test_another_machine_after_the_eject_is_no_note(self):
        self.at("eject", lambda: self.bmc.after(1, lambda: setattr(self.bmc, "uuid", OTHER_UUID)))
        self.fails("safety.identity", self.run_operation, "eject")
        self.assertEqual(["eject"], self.bmc.effects)

    # Proves: REDFISH-20, REDFISH-25
    def test_out_means_that_the_device_says_empty(self):
        self.at("eject", lambda: self.bmc.device_says.update(UNCLEAR))
        self.fails("redfish.failed", self.run_operation, "eject")
        self.assertEqual(["eject"], self.bmc.effects)
        self.setUp()

        def unclear():
            self.bmc.device_says = dict(UNCLEAR)
            self.bmc.after(40, self.bmc.device_says.clear)
        self.at("eject", unclear)
        self.run_operation("eject")
        self.assertEqual(["eject", ("boot", "Hdd")], self.bmc.effects)

    # Proves: REDFISH-26
    def test_a_busy_bmc_gets_the_eject_again(self):
        self.bmc.faults = [("POST", EJECT, self.bmc.error(503, "x"))] * 2
        self.run_operation("eject")
        self.assertEqual((3, ["eject", ("boot", "Hdd")]), (self.sent(EJECT), self.bmc.effects))

    # Proves: REDFISH-25, MACHINES-104
    def test_a_medium_of_others_stays(self):
        self.bmc.image = self.inserted("other")
        self.run_operation("eject")
        self.record = {}
        self.run_operation("eject")
        self.assertEqual(([], self.inserted("other")), (self.bmc.effects, self.bmc.image))
        self.setUp()
        self.at("eject", lambda: self.bmc.after(3, lambda: setattr(self.bmc, "image", self.inserted("other"))))
        self.run_operation("eject")
        self.assertEqual((["eject"], self.inserted("other")), (self.bmc.effects, self.bmc.image))
        self.assertIn("a medium of others", self.noted()[0])
        self.assertLess(sum(self.clock.pauses), 30)

    # Proves: SAFETY-16
    def test_another_machine(self):
        self.bmc.uuid = OTHER_UUID
        for operation, more in (("eject", {}), ("remove", {}), ("power", {"state": "off"}), ("power", {"state": "on"})):
            self.fails("safety.identity", self.run_operation, operation, **more)
        self.assertEqual([], self.bmc.effects)


class EjectStandard(Eject):
    style = "standard"


class Power(Case):
    # Proves: REDFISH-26, MACHINES-42
    def test_each_state_has_its_own_reset(self):
        for before, state, kind, after in (("Off", "on", "On", "On"), ("On", "stop", "GracefulShutdown", "Off"),
                                           ("On", "off", "ForceOff", "Off"), ("PoweringOff", "off", "ForceOff", "Off")):
            self.bmc.power, self.bmc.effects = before, []
            self.run_operation("power", state=state, proved=True)
            self.assertEqual(([("reset", kind)], after), (self.bmc.effects, self.bmc.power))
            self.run_operation("power", state=state, proved=True)
            self.assertEqual(1, len(self.bmc.effects))

    # Proves: MACHINES-106
    def test_a_machine_that_runs_needs_a_proof_to_go_off(self):
        ours = main.mark_of(self.url())
        for state in ("off", "stop"):
            for record in ({}, {"medium": ours}, {"medium": ours, "started": ""}):
                self.bmc.power, self.bmc.image = "On", self.inserted()
                self.fails("safety.machine-on", self.run_operation, "power", state=state, record=dict(record, nativeID=UUID))
        self.assertEqual(([], []), (self.bmc.effects, self.clock.pauses))
        self.run_operation("power", state="off", record={"nativeID": UUID, "medium": ours, "started": self.ago(60)})
        self.assertEqual([("reset", "ForceOff")], self.bmc.effects)

    # Proves: REDFISH-26
    def test_no_reset_stands_in_for_another(self):
        self.bmc.resets, self.bmc.power = ["PushPowerButton", "ForceRestart"], "On"
        failure = self.fails("redfish.no-power-change", self.run_operation, "power", state="stop", proved=True)
        self.assertIn("PushPowerButton", failure.message)
        self.bmc.power = "Off"
        self.fails("redfish.no-power-change", self.run_operation, "power", state="on")
        self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-26
    def test_a_system_that_takes_its_time_to_stop(self):
        self.bmc.power, self.bmc.power_delay = "On", 290
        self.run_operation("power", state="stop", proved=True)
        self.bmc.power, self.bmc.power_delay = "On", 310
        self.fails("redfish.no-power-change", self.run_operation, "power", state="stop", proved=True)

    def test_a_machine_that_is_coming_up_is_not_turned_on_twice(self):
        self.bmc.power = "PoweringOn"
        self.bmc.after(20, lambda: setattr(self.bmc, "power", "On"))
        self.run_operation("power", state="on")
        self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-17
    def test_a_bmc_that_is_away_while_it_waits(self):
        original = self.bmc.reset

        def reset(sent):
            self.bmc.faults = [("GET", SYSTEM, "lost before")] * 7
            return original(sent)
        self.bmc.reset = reset
        self.run_operation("power", state="on")
        self.assertEqual([("reset", "On")], self.bmc.effects)

    # Proves: REDFISH-26, MACHINES-99
    def test_a_busy_bmc_gets_the_reset_again_but_never_a_refused_login(self):
        self.bmc.power, self.bmc.faults = "On", [("POST", RESET, self.bmc.error(status, "x")) for status in (429, 503)]
        self.run_operation("power", state="off", proved=True)
        self.assertEqual((3, [("reset", "ForceOff")]), (self.sent(RESET), self.bmc.effects))
        self.bmc.power, self.bmc.faults = "On", [("POST", RESET, self.bmc.error(401, "x"))]
        self.bmc.requests.clear()
        self.fails("redfish.refused", self.run_operation, "power", state="off", proved=True)
        self.assertEqual(1, self.sent(RESET))
        self.assertTrue(self.bmc.requests[-1][1].endswith(RESET))

    # Proves: SAFETY-16, REDFISH-18
    def test_the_proof_is_repeated_before_a_reset_is_sent_again(self):
        self.unsent, self.bmc.power = 1, "On"
        self.meanwhile = lambda: setattr(self.bmc, "uuid", OTHER_UUID)
        self.fails("safety.identity", self.run_operation, "power", state="off", proved=True)
        self.assertEqual([], self.bmc.effects)
        self.unsent, self.bmc.uuid, self.bmc.power = 1, UUID, "Off"
        self.fails("safety.identity", self.run_operation, "power", state="on")
        self.assertEqual([], self.bmc.effects)

    # Proves: SAFETY-16
    def test_a_proof_that_takes_too_long_is_none(self):
        self.bmc.slowness, self.bmc.power = 12, "On"
        self.fails("redfish.no-answer", self.run_operation, "power", state="off", proved=True)
        self.assertEqual([], self.bmc.effects)


class PowerStandard(Power):
    style = "standard"


class Remove(Case):
    def setUp(self):
        super().setUp()
        self.record = {"nativeID": UUID, "medium": main.mark_of(self.url()), "started": self.ago(3600)}
        self.bmc.power, self.bmc.image = "On", self.inserted()

    # Proves: MACHINES-106, SAFETY-16
    def test_our_install_that_still_runs_is_cut(self):
        self.run_operation("remove")
        self.assertEqual([("reset", "ForceOff"), {"started": ""}, "eject", ("boot", "Hdd")], self.bmc.events)
        self.assertEqual(("Off", None), (self.bmc.power, self.bmc.image))

    # Proves: MACHINES-106
    def test_a_machine_that_bootwright_never_turned_on_stays_as_it_is(self):
        self.record["started"] = ""
        self.run_operation("remove")
        self.assertEqual((["eject"], "On"), (self.bmc.effects, self.bmc.power))
        self.assertIn("The machine is on and stays so", self.noted()[0])
        self.bmc.power, self.bmc.image = "Off", self.inserted()
        self.run_operation("remove")
        self.assertEqual([], self.noted())

    # Proves: MACHINES-106, MACHINES-113, SAFETY-84
    def test_a_record_alone_never_cuts_the_power(self):
        for image in (None, self.inserted("other")):
            with self.subTest(image):
                self.setUp()
                self.bmc.image, begin, started = image, self.clock.monotonic(), self.record["started"]
                for operation, more in (("remove", {}), ("power", {"state": "off"}), ("power", {"state": "stop"})):
                    self.fails("safety.machine-on", self.run_operation, operation, **more)
                self.assertEqual(([], image, started), (self.bmc.events, self.bmc.image, self.record["started"]))
                self.assertGreater(self.clock.monotonic() - begin, 3 * 290)

    # Proves: MACHINES-106
    def test_our_medium_proves_nothing_after_six_hours(self):
        hour = 3600
        for started in (self.ago(6 * hour + 1), self.ago(9000 * hour), self.ago(-hour), "2026-13-01T08:00:00Z", "yesterday", True):
            with self.subTest(started):
                self.setUp()
                self.record["started"] = started
                failure = self.fails("safety.machine-on", self.run_operation, "remove")
                self.assertIn("bootwright forget --name Machine/store-01", failure.message)
                self.assertEqual(([], self.inserted()), (self.bmc.events, self.bmc.image))
        self.setUp()
        self.record["started"] = self.ago(6 * hour - 60)
        self.run_operation("remove")
        self.assertIn(("reset", "ForceOff"), self.bmc.effects)

    # Proves: MACHINES-106
    def test_the_six_hours_end_before_the_cut_is_sent_again(self):
        self.record["started"] = self.ago(6 * 3600 - 60)
        self.busy(RESET, lambda: setattr(self.clock, "skipped", self.clock.skipped + 120))
        self.fails("safety.machine-on", self.run_operation, "remove")
        self.assertEqual([], self.bmc.effects)

    # Proves: MACHINES-106
    def test_our_medium_goes_out_right_before_the_cut(self):
        self.busy(RESET, lambda: setattr(self.bmc, "image", None))
        self.fails("safety.machine-on", self.run_operation, "remove")
        self.assertEqual([], self.bmc.effects)

    # Proves: MACHINES-113
    def test_an_orderly_stop_is_waited_for(self):
        for seconds in (40, 290):
            with self.subTest(seconds):
                self.setUp()
                self.bmc.image = None
                self.bmc.after(seconds, lambda: setattr(self.bmc, "power", "Off"))
                self.run_operation("remove")
                self.assertEqual([{"started": ""}, ("boot", "Hdd")], self.bmc.events)

    # Proves: MACHINES-113
    def test_the_step_says_why_nothing_told_the_system_to_go_off(self):
        why = "store-01 refuses the login of `lifecycle`"
        for more, says in (({"reason": why}, " (%s)" % why), ({}, "")):
            with self.subTest(says):
                self.setUp()
                self.bmc.image = None
                self.fails("safety.machine-on", self.run_operation, "remove", **more)
                self.assertEqual(["Waiting: the machine turns itself off" + says], [step for step in self.last.steps if "Waiting" in step])

    # Proves: MACHINES-113, SAFETY-16
    def test_another_machine_that_is_off_ends_no_wait(self):
        self.bmc.image = None
        self.bmc.after(40, lambda: (setattr(self.bmc, "power", "Off"), setattr(self.bmc, "uuid", OTHER_UUID)))
        self.fails("safety.identity", self.run_operation, "remove")
        self.assertTrue(self.record["started"])

    # Proves: MACHINES-99, MACHINES-113
    def test_a_login_that_is_refused_ends_the_wait(self):
        self.bmc.image = None
        refused = ("GET", SYSTEM, self.bmc.error(401, "x"))
        self.bmc.after(40, lambda: self.bmc.faults.append(refused))
        self.fails("redfish.refused", self.run_operation, "remove")
        self.assertEqual(SYSTEM, self.bmc.requests[-1][1])
        self.assertLess(sum(self.clock.pauses), 50)

    # Proves: MACHINES-106, SAFETY-84
    def test_a_machine_that_was_off_once_belongs_to_nobody_later(self):
        self.bmc.power = "Off"
        self.bmc.ignores = {EJECT}
        self.fails("redfish.failed", self.run_operation, "remove")
        self.assertEqual("", self.record["started"])
        # Its owner turns it on, with our medium still in it.
        self.bmc.power, self.bmc.ignores = "On", set()
        self.run_operation("remove")
        self.assertEqual((["eject"], "On"), (self.bmc.effects, self.bmc.power))

    # Proves: REDFISH-25, MACHINES-106
    def test_a_refused_disk_stops_no_removal(self):
        self.bmc.faults = [("PATCH", SYSTEM, self.bmc.error(412, "Base.1.0.PreconditionFailed"))] * 3
        self.run_operation("remove")
        self.assertEqual([("reset", "ForceOff"), {"started": ""}, "eject"], self.bmc.events)

    # Proves: CALLS-5, MACHINES-108
    def test_a_machine_that_was_never_touched_is_not_asked(self):
        self.record = {"nativeID": UUID, "started": ""}
        self.run_operation("remove")
        self.assertEqual([], self.bmc.requests)


if __name__ == "__main__":
    unittest.main()
