"""What stops a person who follows the runbook, and what does not. All of it with `bash`, `curl` and the fake BMC."""

import os
import pathlib
import subprocess
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import MACS, SYSTEM, UUID, Failure, main  # noqa: E402
from pages import CHECK, EJECT, INSERT, POWER, PROVE, START, Pages  # noqa: E402


class Refuse(Pages):
    """What stops a person, and what does not."""

    # Proves: MACHINES-23, SAFETY-16, RUNBOOK-43
    def test_another_machine_is_not_touched(self):
        self.installed()
        failed = self.follow(self.changed(ports=[MACS[0], "00:00:5e:00:53:09"]).book("start", "eject", "power", "read"))
        self.assertEqual([INSERT, START, EJECT, POWER, CHECK], list(failed))
        for text in failed.values():
            self.assertRegex(text, r"< %s\n(.*\n)?> 00:00:5e:00:53:09\nSTOP. The ports of this machine are not" % MACS[1])
        for change, said in (({"ports": MACS[:1]}, r"< %s STOP. The ports of this machine are not" % MACS[1]),
                             ({"ports": [*MACS, "00:00:00:00:00:00"]}, "> a port without an address STOP"),
                             ({"uuid": UUID.replace("8", "9")}, "another UUID"), ({"uuid": "0" * 8}, "gives no UUID")):
            with self.subTest(said):
                self.changed(**change).stopped(EJECT, said, "eject")
        self.assertEqual([], self.bmc.effects)

    def changed(self, ports=MACS, uuid=UUID):
        self.bmc.ports, self.bmc.uuid = {str(number): {"MACAddress": mac} for number, mac in enumerate(ports)}, uuid
        return self

    # Proves: MACHINES-100
    def test_ports_that_do_not_count(self):
        self.bmc.ports.update({"ib": {"PermanentMACAddress": ":".join(["80"] * 19 + ["01"])},
                               "bmc": {"MACAddress": "00:00:5e:00:53:0a", "Links": {"HostInterface": {"@odata.id": "/x"}}},
                               "vf": {"MACAddress": "00:00:5e:00:53:0b", "EthernetInterfaceType": "Virtual"}})
        self.bmc.ports["1"] = {"PermanentMACAddress": MACS[0].upper(), "MACAddress": "02:00:5e:00:53:01"}
        self.followed("create")

    def test_this_computer_is_not_the_machine(self):
        own = [path.read_text().strip() for path in pathlib.Path("/sys/class/net").glob("*/address")]
        own = [mac for mac in own if len(mac) == 17 and len(set(mac.replace(":", ""))) > 1]
        if not own:
            self.skipTest("this host has no network port with an address")
        self.bmc.ports["1"]["MACAddress"] = own[0]
        original = self.call

        def call(*arguments, **more):
            made = original(*arguments, **more)
            made.objects["BareMetalHost/store-01-host"]["spec"]["nics"][0]["macAddress"] = own[0]
            return made
        self.call = call
        self.stopped(PROVE, "the computer on which you type", "create")

    # Proves: MACHINES-106, SAFETY-16
    def test_a_machine_that_is_on(self):
        for power in ("On", "PoweringOff", None):
            self.bmc.power = power
            with self.subTest(power):
                self.stopped(INSERT, "must be off, but the BMC says", "start")
        self.assertEqual([], self.bmc.effects)

    # Proves: MACHINES-106
    def test_a_machine_that_others_turned_on_with_the_medium_in(self):
        self.bmc.image, self.bmc.power = self.inserted(), "On"
        self.stopped(START, "must be off, but the BMC says: On", "start")
        self.assertEqual([], self.bmc.effects)

    def test_a_controller_that_forgets_the_choice_of_the_cd(self):
        self.bmc.image, self.bmc.forgets_boot = self.inserted(), True
        self.stopped(START, "did not keep the choice Cd", "start")
        self.assertEqual([("boot", "Cd")], self.bmc.effects)

    # Proves: MACHINES-106, REDFISH-24
    def test_somebody_turns_the_machine_on_meanwhile(self):
        def on():
            self.bmc.power = "On"
        self.bmc.image = self.inserted()
        self.at("write_boot", on)
        self.stopped(START, "must be off, but the BMC says: On", "start")
        self.assertEqual([("boot", "Cd")], self.bmc.effects)
        self.bmc.power = "Off"
        self.busy("ComputerSystem.Reset", on)
        self.assertIn("must be off, but the BMC says: On", self.follow(self.book("start", only=START))[START])
        self.assertEqual([("boot", "Cd")], self.bmc.effects)

    # Proves: REDFISH-20, REDFISH-21
    def test_a_medium_of_others_stays(self):
        self.installed()
        for image, says in ((self.inserted("other"), {}), (None, {"Inserted": True, "Image": None})):
            self.bmc.image, self.bmc.device_says = image, says
            with self.subTest(says):
                failed = self.follow(self.book("start", "eject"))
                self.assertIn("a medium of somebody else", failed[INSERT])
                self.assertIn("a medium of somebody else", failed[EJECT])
                self.assertIn(START, failed)
        self.assertEqual([], self.bmc.effects)

    def test_the_server_of_the_medium(self):
        self.medium_status = 404
        self.stopped(INSERT, "The server of the medium gave the status 404", "start")
        self.stopped(INSERT, "does not give it to this computer", "start", trust=False)
        self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-20
    def test_a_medium_of_others_comes_meanwhile(self):
        self.busy("VirtualMedia.InsertMedia", lambda: setattr(self.bmc, "image", self.inserted("other")))
        self.assertIn("a medium of somebody else", self.follow(self.book("start", only=INSERT))[INSERT])
        self.assertEqual(([], self.inserted("other")), (self.bmc.effects, self.bmc.image))

    # Proves: REDFISH-22, REDFISH-28
    def test_who_checks_the_server_of_the_medium(self):
        self.verification = "verified"
        self.stopped(INSERT, "The input says verified, but the BMC does something else", "start")
        self.bmc.checks_server, self.verification = True, "unverified"
        self.stopped(INSERT, "The input says unverified, but the BMC does something else", "start")
        self.assertEqual([], self.bmc.effects)
        self.verification = "verified"
        self.assertEqual({}, self.follow(self.book("start", only=INSERT)))

    # Proves: REDFISH-16
    def test_a_reference_to_elsewhere_is_not_followed(self):
        paths = ("/redfish/v1/Systems/2/Eject", "/redfish/v1/systems/2", "https://192.0.2.7/x", "//192.0.2.7/x", "",
                 "/redfish/v1/%53ystems/2", "/redfish/v1/x/../Systems/2", self.address.replace("Systems/1", "SYSTEMS/11"))
        book = self.book("create")
        title, run, files, uses, _ = book.blocks[0]
        ask = "stop() { echo \"STOP. $*\"; exit 1; }\nfor path in '%s'; do\n(send GET \"$path\") || echo refused\ndone"
        book.blocks = [(title, run.split("\nprove\n")[0] + "\n" + ask % "' '".join(paths), files, uses, [])]
        self.assertEqual({}, self.follow(book))
        self.assertEqual(len(paths), book.printed[-1][1].count("\nrefused\n"))
        self.assertEqual([], self.bmc.requests)
        self.bmc.device_says = {"Actions": {"#VirtualMedia.InsertMedia": {"target": paths[0]}}}
        self.stopped(INSERT, "The BMC leads to another machine", "start")
        self.assertEqual({"GET"}, {method for method, *_ in self.bmc.requests})

    def test_a_refused_login_is_not_repeated(self):
        self.bmc.faults = [("GET", SYSTEM, self.bmc.error(401, "Base.1.0.NoValidSession"))]
        self.stopped(PROVE, "refuses the login", "create")
        self.assertEqual(1, len(self.bmc.requests))

    # Proves: REDFISH-1
    def test_trust(self):
        other = self.serve(self.bmc.answer, self.other_key, self.other_cert)

        def pinned(name):
            return {"verification": "certificate", "trustBundleRef": name}
        for tls in ({"verification": "unverified"}, pinned("bmc-ca")):
            self.assertEqual({}, self.follow(self.book("create", tls=tls)))
        self.address = "https://%s%s" % (other.name, SYSTEM)
        # The name in this certificate is another one, and that does not matter.
        self.assertEqual({}, self.follow(self.book("create", tls=pinned("other-ca"))))
        self.bmc.requests.clear()
        self.stopped(PROVE, "pinned public key", "create", tls=pinned("bmc-ca"))
        self.stopped(PROVE, "certificate", "create", tls={"trustBundleRef": "bmc-ca"})
        self.stopped(PROVE, "certificate", "create", tls={"verification": "verified"})
        self.assertEqual([], self.bmc.requests)

    # Proves: REDFISH-25
    def test_eject_while_the_machine_is_on(self):
        self.installed()
        self.bmc.power = "On"
        self.followed("eject")
        self.assertEqual((["eject"], None, "On"), (self.bmc.effects, self.bmc.image, self.bmc.power))

    # Proves: REDFISH-25
    def test_a_disk_that_the_controller_does_not_take(self):
        self.installed()
        self.bmc.forgets_boot = True
        book = self.book("eject")
        self.assertEqual({}, self.follow(book))
        self.assertIn("did not take the disk", book.printed[-1][1])
        self.assertIsNone(self.bmc.image)

    def test_a_medium_that_is_still_in(self):
        self.installed()
        self.stopped(CHECK, "still in the machine", "read")

    def test_only_on(self):
        call = self.call("runbook", {"operation": "power", "state": "off", "prefix": "STORE_01"})
        self.addCleanup(call._folder.cleanup)
        with self.assertRaises(Failure) as raised:
            main.runbook(call)
        self.assertEqual("runbook.unsupported", raised.exception.code)

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_other_values_give_the_same_blocks(self):
        operations = "create", "start", "off", "eject", "power", "read"
        one = self.book(*operations)
        self.address = "https://bmc.example.com/redfish/v1/Systems/example"
        self.assertEqual(one.blocks, self.book(*operations, name="other").blocks)
        for value in (UUID, MACS[0], "localhost", "operator"):
            self.assertNotIn(value, str(one.blocks))

    def test_shell(self):
        if not os.path.exists("/usr/bin/shellcheck"):
            self.skipTest("shellcheck is not here")
        book = self.book("create", "start", "off", "eject", "power", "read",
                         tls={"verification": "certificate", "trustBundleRef": "bmc-ca"})
        texts = [(title, run) for title, run, *_ in book.blocks] + [("bmc.sh", book.blocks[0][2]["bmc.sh"])]
        for title, text in texts:
            with self.subTest(title):
                # SC2154, SC2034: one part sets what the other one uses. SC1091: it is no file here.
                head = "#!/bin/bash\n# shellcheck disable=SC2154,SC2034,SC1091,SC2153\n{\n%s\n}\n"
                done = subprocess.run(["shellcheck", "-"], input=head % text, capture_output=True, text=True)
                self.assertEqual("", done.stdout)
                self.assertLess(max(map(len, text.splitlines())), 121 if title == "bmc.sh" else 110)


if __name__ == "__main__":
    unittest.main()
