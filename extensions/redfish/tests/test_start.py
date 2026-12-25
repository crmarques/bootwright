"""The start of a machine from a medium: the good way, the faults of real controllers, and what must never happen."""

import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import SECURITY, SYSTEM, UUID, Case, main  # noqa: E402

NEIGHBOUR = "/redfish/v1/Systems/2"
OTHER_UUID = "5c8f2a3e-1d2b-4c5d-9e6f-7a8b9c0d1e2f"
INSERT, EJECT, RESET = "VirtualMedia.InsertMedia", "VirtualMedia.EjectMedia", "ComputerSystem.Reset"


class StartCase(Case):
    def setUp(self):
        super().setUp()
        self.record = {"nativeID": UUID}

    def never_on(self):
        self.assertNotIn("reset", [effect[0] for effect in self.bmc.effects if isinstance(effect, tuple)])
        self.assertEqual("", self.record["started"])


class Good(StartCase):
    on = "On"

    # Proves: REDFISH-20, REDFISH-24, REDFISH-26, MACHINES-105
    def test_each_step_in_its_order(self):
        self.start()
        began = self.record["started"]
        self.assertRegex(began, r"\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ\Z")
        self.assertTrue(self.ago(60) < began <= self.ago())
        self.assertEqual([{"started": ""}, {"medium": main.mark_of(self.url())}, "insert", ("boot", "Cd"), {"started": began},
                          ("reset", self.on)], self.bmc.events)
        self.assertEqual(("On", self.inserted()), (self.bmc.power, self.bmc.image))
        self.assertEqual([("GET", "/" + self.url().partition("//")[2].partition("/")[2], "bytes=0-0")], self.medium_requests)
        sent = [json.loads(body) for method, path, _, body in self.bmc.requests if path.endswith(INSERT)]
        self.assertEqual([{"Image": self.url(), "Inserted": True, "TransferProtocolType": "HTTPS"}], sent)

    # Proves: SAFETY-16
    def test_the_machine_is_proved_right_before_the_insert_and_the_start(self):
        self.start()
        paths = [path for _, path, _, _ in self.bmc.requests]
        for effect in (INSERT, RESET):
            before = paths[:next(number for number, path in enumerate(paths) if path.endswith(effect))][-7:]
            for part in (SYSTEM, SYSTEM + "/EthernetInterfaces/1", SYSTEM + "/EthernetInterfaces/2"):
                self.assertIn(part, before)

    # Proves: REDFISH-22, REDFISH-23
    def test_verified_and_unverified_must_be_true(self):
        for checks, declared, fits in ((True, "verified", True), (False, "unverified", True), (False, "verified", False),
                                       (True, "unverified", False)):
            with self.subTest((checks, declared)):
                self.setUp()
                self.bmc.checks_server, self.verification = checks, declared
                if fits:
                    self.start()
                else:
                    self.fails("redfish.media-verification", self.start)
                    self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-28
    def test_the_verification_of_the_provider(self):
        for host, provider, fits in ((None, "unverified", True), ("unverified", "verified", True),
                                     ("verified", "unverified", False), (None, None, False)):
            with self.subTest((host, provider)):
                self.setUp()
                self.verification, self.default_verification = host, provider
                if fits:
                    self.start()
                else:
                    self.fails("redfish.media-verification", self.start)

    # Proves: BUILD-15, MACHINES-105
    def test_a_medium_of_an_earlier_try_goes_out_first(self):
        self.record["medium"], self.bmc.image, self.bmc.eject_delay = main.mark_of(self.url("old")), self.inserted("old"), 40
        self.start()
        self.assertEqual(["eject", {"medium": main.mark_of(self.url())}, "insert"], self.bmc.events[1:4])
        self.assertEqual(self.inserted(), self.bmc.image)


class GoodStandard(Good):
    style, on = "standard", "ForceOn"

    def setUp(self):
        super().setUp()
        self.bmc.resets = ["On", "ForceOn", "ForceOff", "GracefulShutdown"]


class Shared(StartCase):
    # Proves: REDFISH-19
    def test_the_medium_goes_into_the_device_of_this_system(self):
        self.bmc.managed = [SYSTEM, NEIGHBOUR]
        self.start()
        inserts = [path for _, path, _, _ in self.bmc.requests if path.endswith(INSERT)]
        self.assertEqual([SYSTEM + "/VirtualMedia/CD/Actions/" + INSERT], inserts)


class Refused(StartCase):
    # Proves: SAFETY-26, MACHINES-103, MACHINES-106
    def test_a_machine_that_is_on(self):
        self.record["started"] = self.ago(60)  # of an earlier try
        for state in ("On", "PoweringOff"):
            self.bmc.power = state
            message = self.fails("safety.machine-on", self.start).message
            for command in ("bootwright forget --name Machine/store-01", "bootwright machine power --name store-01 --off"):
                self.assertIn(command, message)
        self.assertEqual([], self.bmc.effects)
        self.never_on()
        self.run_operation("remove")
        self.assertEqual(([], "PoweringOff"), (self.bmc.effects, self.bmc.power))

    # Proves: MACHINES-104, REDFISH-20
    def test_a_medium_of_others_or_one_that_is_not_clear(self):
        self.bmc.image = self.inserted("other")
        self.fails("redfish.foreign-medium", self.start)
        self.bmc.image = None
        for says in ({"ConnectedVia": "Applet"}, {"ConnectedVia": None}, {"Inserted": True}, {"Inserted": "false", "Image": "x"},
                     {"Image": "https://[bad/install.iso", "Inserted": True}):
            self.bmc.device_says = says
            self.fails("redfish.foreign-medium", self.start)
        self.assertEqual([], self.bmc.effects)
        self.assertNotIn("medium", self.record)

    # Proves: SAFETY-16
    def test_another_machine(self):
        self.bmc.uuid = OTHER_UUID
        self.fails("safety.identity", self.start)
        self.assertEqual([], self.bmc.effects)

    def test_the_artifact_server_does_not_give_the_medium(self):
        self.medium_status = 404
        self.assertIn("status 404", self.fails("redfish.medium-server", self.start).message)
        self.files = self.serve(self.give_medium, self.other_key, self.other_cert)
        self.fails("redfish.medium-server", self.start)
        self.assertEqual([], self.bmc.requests)

    # Proves: REDFISH-22
    def test_the_switch_of_the_manager_decides(self):
        self.verification, self.bmc.device_says = "verified", {"VerifyCertificate": True}
        self.fails("redfish.media-verification", self.start)
        self.bmc.more = {SECURITY: {}}
        self.start()

    def test_no_cd_device(self):
        for says in ({"MediaTypes": ["USBStick"]}, {"Actions": {}}):
            self.bmc.device_says = says
            self.fails("redfish.no-device", self.start)
        self.assertEqual([], self.bmc.effects)

    # Proves: SAFETY-16, SAFETY-26, MACHINES-106
    def test_somebody_else_is_faster(self):
        turned_on = ("safety.machine-on", lambda: setattr(self.bmc, "power", "On"))
        exchanged = ("safety.identity", lambda: setattr(self.bmc, "uuid", OTHER_UUID))
        recabled = ("safety.identity", lambda: self.bmc.ports.update({"2": {"MACAddress": "00:00:5e:00:53:99"}}))
        for step, effects in (("eject", ["eject"]), ("insert", ["eject", "insert"]), ("write_boot", ["eject", "insert", ("boot", "Cd")])):
            for code, action in (turned_on, exchanged, recabled):
                # The boot choice alone does not look at the ports.
                with self.subTest((step, code)):
                    self.setUp()
                    self.record["medium"], self.bmc.image = main.mark_of(self.url("old")), self.inserted("old")
                    self.at(step, action)
                    self.fails(code, self.start)
                    self.assertEqual(effects + ([("boot", "Cd")] if step == "insert" and action is recabled[1] else []),
                                     self.bmc.effects)
                    self.never_on()

    # Proves: REDFISH-21
    def test_a_medium_of_others_that_comes_in_between_stays(self):
        self.record["medium"], self.bmc.image = main.mark_of(self.url("old")), self.inserted("old")
        self.bmc.failed_fetches = 1
        self.at("eject", lambda: self.bmc.after(30, lambda: setattr(self.bmc, "image", self.inserted("other"))))
        self.fails("redfish.foreign-medium", self.start)
        self.assertEqual((["eject", "insert"], self.inserted("other")), (self.bmc.effects, self.bmc.image))


class Fetch(StartCase):
    def pauses(self):
        return [pause for pause in self.clock.pauses if pause in main.FETCH_PAUSES]

    # Proves: REDFISH-21
    def test_a_fetch_that_fails_twice(self):
        self.bmc.failed_fetches = 2
        self.start()
        self.assertEqual(([15, 30], 3), (self.pauses(), self.bmc.effects.count("insert")))
        self.assertTrue([step for step in self.last.steps if "iBMC.1.0.ConnectionFailed" in step])

    # Proves: REDFISH-21, MACHINES-105
    def test_a_fetch_that_never_works(self):
        self.bmc.failed_fetches = 9
        self.assertIn("iBMC.1.0.ConnectionFailed", self.fails("redfish.no-medium", self.start).message)
        self.assertEqual(([15, 30, 60, 120], ["insert"] * 5), (self.pauses(), self.bmc.effects))
        self.never_on()

    # Proves: REDFISH-21
    def test_a_medium_that_is_shown_but_not_fetched(self):
        self.bmc.shows_early, self.bmc.failed_fetches, self.bmc.fetch_delay = True, 1, 60
        self.start()
        self.assertEqual(["insert", "insert", ("boot", "Cd"), ("reset", "On")], self.bmc.effects)

    # Proves: REDFISH-21
    def test_a_medium_that_comes_late_is_not_inserted_twice(self):
        self.bmc.fetch_delay = 245
        self.start()
        self.assertEqual(([15], ["insert", ("boot", "Cd"), ("reset", "On")]), (self.pauses(), self.bmc.effects))

    def test_a_task_that_is_gone_leaves_the_word_to_the_device(self):
        self.bmc.more = {"/redfish/v1/TaskService/Tasks/1": None}
        self.start()

    # Proves: REDFISH-18
    def test_an_insert_without_an_answer_is_not_sent_twice(self):
        self.bmc.faults = [("POST", INSERT, "lost after")]
        self.start()
        self.assertEqual(1, self.bmc.effects.count("insert"))

    # Proves: REDFISH-18, REDFISH-21
    def test_an_insert_that_got_lost_is_a_failed_try(self):
        self.bmc.faults = [("POST", INSERT, "lost before")]
        self.start()
        self.assertEqual(([15], 1), (self.pauses(), self.bmc.effects.count("insert")))

    # Proves: REDFISH-17
    def test_a_refused_insert_ends_at_once(self):
        self.bmc.faults = [("POST", INSERT, self.bmc.error(400, "Base.1.0.ActionParameterValueFormatError"))]
        self.assertIn("ActionParameterValueFormatError", self.fails("redfish.failed", self.start).message)
        self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-26
    def test_a_busy_bmc_gets_the_insert_again(self):
        for status in (409, 429, 503):
            with self.subTest(status):
                self.setUp()
                self.bmc.faults = [("POST", INSERT, self.bmc.error(status, "Base.1.0.ResourceInUse"))] * 2
                self.start()
                self.assertEqual((3, ["insert", ("boot", "Cd"), ("reset", "On")]), (self.sent(INSERT), self.bmc.effects))
        self.setUp()
        self.bmc.faults = [("POST", INSERT, self.bmc.error(503, "x"))] * 9
        self.assertIn("status 503", self.fails("redfish.failed", self.start).message)
        self.assertEqual((3, []), (self.sent(INSERT), self.bmc.effects))

    # Proves: REDFISH-26, SAFETY-16, MACHINES-104
    def test_a_busy_bmc_is_looked_at_before_the_insert_goes_again(self):
        turned_on = ("safety.machine-on", lambda: setattr(self.bmc, "power", "On"))
        exchanged = ("safety.identity", lambda: setattr(self.bmc, "uuid", OTHER_UUID))
        occupied = ("redfish.foreign-medium", lambda: setattr(self.bmc, "image", self.inserted("other")))
        for code, action in (turned_on, exchanged, occupied):
            with self.subTest(code):
                self.setUp()
                self.busy(INSERT, action)
                self.fails(code, self.start)
                self.assertEqual([], self.bmc.effects)
                self.never_on()

    # Proves: REDFISH-20
    def test_a_device_that_is_not_clear_right_after_the_eject(self):
        self.record["medium"], self.bmc.image = main.mark_of(self.url("old")), self.inserted("old")

        def unclear():
            self.bmc.device_says = {"Inserted": True, "Image": None, "ConnectedVia": "URI"}
            self.bmc.after(40, self.bmc.device_says.clear)
        self.at("eject", unclear)
        self.start()
        self.assertEqual((["eject", "insert"], self.inserted()), (self.bmc.effects[:2], self.bmc.image))

    # Proves: REDFISH-20, REDFISH-21
    def test_no_insert_into_a_device_that_never_gets_clear(self):
        self.record["medium"], self.bmc.image = main.mark_of(self.url("old")), self.inserted("old")
        self.at("eject", lambda: self.bmc.device_says.update({"Inserted": True, "Image": None, "ConnectedVia": "URI"}))
        self.fails("redfish.failed", self.start)
        self.assertEqual(["eject"], self.bmc.effects)
        self.never_on()

    def test_an_eject_that_does_nothing(self):
        self.record["medium"], self.bmc.image = main.mark_of(self.url("old")), self.inserted("old")
        self.bmc.ignores = {EJECT}
        self.fails("redfish.failed", self.start)
        self.assertEqual(1, self.sent(EJECT))
        self.never_on()


class BootAndPower(StartCase):
    # Proves: REDFISH-17
    def test_a_boot_choice_is_sent_again_with_a_new_etag(self):
        for fault in (self.bmc.error(412, "Base.1.0.PreconditionFailed"), self.bmc.error(503, "x"), self.bmc.error(409, "x"),
                      "lost before", "lost after"):
            with self.subTest(fault):
                self.setUp()
                self.bmc.faults = [("PATCH", SYSTEM, fault)]
                self.start()
                self.assertEqual(1, self.bmc.effects.count(("boot", "Cd")))
                self.assertIn(5, self.clock.pauses)

    def test_a_boot_choice_that_is_refused(self):
        self.bmc.faults = [("PATCH", SYSTEM, self.bmc.error(412, "Base.1.0.PreconditionFailed"))] * 3
        self.assertIn("status 412", self.fails("redfish.failed", self.start).message)
        self.never_on()

    # Proves: REDFISH-24
    def test_a_boot_choice_that_does_not_stay(self):
        self.bmc.forgets_boot = True
        self.fails("redfish.no-boot-choice", self.start)
        self.never_on()

    # Proves: REDFISH-24
    def test_a_boot_choice_that_is_gone_at_the_last_look(self):
        case = self

        class Events(list):
            def append(self, event):
                super().append(event)
                if isinstance(event, dict) and event.get("started"):
                    case.bmc.boot = {"BootSourceOverrideEnabled": "Disabled", "BootSourceOverrideTarget": "None"}
        self.bmc.events = Events()
        self.assertIn("forgot", self.fails("redfish.no-boot-choice", self.start).message)
        self.never_on()

    # Proves: REDFISH-18
    def test_a_start_without_an_answer_is_not_sent_twice(self):
        self.bmc.power_delay = 90
        self.bmc.faults = [("POST", RESET, "lost after")]
        self.start()
        self.assertEqual(1, self.bmc.effects.count(("reset", "On")))

    # Proves: REDFISH-18, MACHINES-105
    def test_a_start_that_never_left_is_sent_again(self):
        self.at("write_boot", lambda: setattr(self, "unsent", 2))
        self.start()
        self.assertEqual((("reset", "On"), True), (self.bmc.effects[-1], bool(self.record["started"])))
        self.setUp()
        self.at("write_boot", lambda: setattr(self, "unsent", 3))
        self.fails("redfish.no-answer", self.start)
        self.never_on()

    def refuse_reset(self, *answers):
        faults = [("POST", RESET, answer) for answer in answers]
        self.at("write_boot", lambda: setattr(self.bmc, "faults", faults))

    # Proves: REDFISH-26
    def test_a_busy_bmc_gets_the_start_again(self):
        self.refuse_reset(self.bmc.error(503, "x"), self.bmc.error(409, "x"))
        self.start()
        self.assertEqual((3, 1), (self.sent(RESET), self.bmc.effects.count(("reset", "On"))))
        self.assertTrue(self.record["started"])

    # Proves: REDFISH-26, MACHINES-105, MACHINES-106
    def test_a_start_that_is_refused_did_not_happen(self):
        for sends, answers in ((3, [self.bmc.error(409, "Base.1.0.ResourceInUse")] * 9), (1, [self.bmc.error(400, "x")]),
                               (2, [self.bmc.error(503, "x"), self.bmc.error(400, "x")])):
            with self.subTest(sends):
                self.setUp()
                self.refuse_reset(*answers)
                self.fails("redfish.failed", self.start)
                self.assertEqual(sends, self.sent(RESET))
                self.never_on()

    # Proves: MACHINES-99
    def test_a_refused_login_is_not_sent_again_after_the_start(self):
        self.refuse_reset(self.bmc.error(403, "Base.1.0.InsufficientPrivilege"))
        self.fails("redfish.refused", self.start)
        self.assertTrue(self.bmc.requests[-1][1].endswith(RESET))
        self.never_on()
        self.setUp()
        refused = ("GET", SYSTEM, self.bmc.error(401, "Base.1.0.NoValidSession"))
        self.busy(RESET, lambda: self.bmc.faults.append(refused))
        self.fails("redfish.refused", self.start)
        self.assertEqual([RESET, "1"], [path.rpartition("/")[2] for _, path, _, _ in self.bmc.requests[-2:]])

    # Proves: MACHINES-105, REDFISH-18
    def test_a_machine_that_comes_up_after_a_refusal_stays_in_the_record(self):
        self.busy(RESET, lambda: setattr(self.bmc, "power", "On"))
        self.fails("safety.machine-on", self.start)
        self.assertEqual((1, True), (self.sent(RESET), bool(self.record["started"])))

    # Proves: MACHINES-106
    def test_a_refused_insert_says_nothing_about_the_start(self):
        self.busy(INSERT, lambda: None)
        self.at("write_boot", lambda: setattr(self.bmc, "power", "On"))
        self.fails("safety.machine-on", self.start)
        self.never_on()

    # Proves: REDFISH-18, MACHINES-106
    def test_others_turn_it_on_before_the_start_is_sent_again(self):
        self.at("write_boot", lambda: setattr(self, "unsent", 1))
        self.meanwhile = lambda: setattr(self.bmc, "power", "On")
        self.fails("safety.machine-on", self.start)
        self.never_on()

    # Proves: REDFISH-26, MACHINES-105
    def test_a_machine_that_does_not_come_up(self):
        self.bmc.ignores = {RESET}
        self.assertIn("`Off`", self.fails("redfish.no-power-change", self.start).message)
        self.assertTrue(self.record["started"])


if __name__ == "__main__":
    unittest.main()
