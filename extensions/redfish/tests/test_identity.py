"""Which machine answers, and what `read` says about it."""

import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
from fake import MACS, MANAGER, SECURITY, SYSTEM, UUID, Case, certificate, main  # noqa: E402

NEW_MAC = "00:00:5e:00:53:99"


class Address(Case):
    # Proves: MACHINES-12
    def test_only_one_system_is_accepted(self):
        good = ["https://192.0.2.10/redfish/v1/Systems/1", "https://bmc.example.com:8443/redfish/v1/Systems/System.Embedded.1",
                "https://[2001:db8::10]/redfish/v1/Systems/437XR1138R2"]
        bad = ["https://192.0.2.10", "https://192.0.2.10/redfish/v1/Systems", "https://192.0.2.10/redfish/v1/Systems/",
               "https://192.0.2.10/redfish/v1/Systems/1/", "https://192.0.2.10/redfish/v1/Systems/..",
               "https://192.0.2.10/redfish/v1/Managers/1", "https://192.0.2.10/redfish/v1/Systems/1?x=y",
               "http://192.0.2.10/redfish/v1/Systems/1", "https://a@192.0.2.10/redfish/v1/Systems/1",
               "https://192.0.2.10/redfish/v1/Systems/%2e%2e"]
        for address in good + bad:
            with self.subTest(address):
                self.address = address
                self.run_operation("validate")
                self.assertEqual([] if address in good else [("BareMetalHost/store-01-host", "spec.bmc.address")],
                                 [(found["object"], found["path"]) for found in self.last.findings])

    def test_a_wrong_one_is_never_asked(self):
        self.address = "https://%s/redfish/v1/Systems" % self.server.name
        self.fails("input.invalid", self.run_operation, "create")
        self.assertEqual([], self.bmc.requests)


class Read(Case):
    def read(self, answer, reason="", **record):
        found = self.run_operation("read", record=record)
        self.assertEqual(answer, found.name, found.reason)
        self.assertIn(reason, found.reason)
        self.assertEqual([], self.bmc.effects)
        return found.outputs

    # Proves: SAFETY-16
    def test_the_declared_machine(self):
        found = self.read("present", nativeID=UUID)
        self.assertEqual((UUID, MACS, "off", "empty"), tuple(found[name] for name in ("nativeID", "macAddresses", "power", "medium")))
        self.assertEqual({"nativeID": UUID, "macAddresses": MACS}, self.run_operation("create"))

    # Proves: MACHINES-108
    def test_our_medium_in_it_is_partial(self):
        self.bmc.image, self.bmc.power = self.inserted(), "On"
        found = self.read("partial", medium=main.mark_of(self.url()))
        self.assertEqual(("ours", "on"), (found["medium"], found["power"]))

    # Proves: REDFISH-20
    def test_a_medium_of_others(self):
        self.bmc.image = self.inserted("other")
        self.assertEqual("foreign", self.read("present", medium=main.mark_of(self.url()))["medium"])
        self.assertEqual("foreign", self.read("present")["medium"])

    def test_a_machine_between_two_power_states_is_on(self):
        self.bmc.power = "PoweringOff"
        self.assertEqual("on", self.read("present")["power"])
        self.bmc.power = None
        self.fails("safety.unknown", self.run_operation, "read")

    # Proves: SAFETY-16, MACHINES-100
    def test_another_machine_is_foreign(self):
        self.read("foreign", "the record has", nativeID="5c8f2a3e-1d2b-4c5d-9e6f-7a8b9c0d1e2f")
        self.bmc.ports["2"] = {"MACAddress": NEW_MAC}
        self.assertEqual([MACS[0], NEW_MAC], self.read("foreign", "More: %s. Missing: %s." % (NEW_MAC, MACS[1]))["macAddresses"])
        self.fails("safety.identity", self.run_operation, "create")
        self.bmc.ports = {"1": {"MACAddress": MACS[0]}, "2": {"MACAddress": MACS[1]}, "3": {"MACAddress": NEW_MAC}}
        self.read("foreign", NEW_MAC)

    # Proves: MACHINES-100
    def test_the_permanent_address_counts_and_the_link_to_the_bmc_does_not(self):
        self.bmc.ports["2"] = {"MACAddress": MACS[0], "PermanentMACAddress": MACS[1].replace(":", "-")}
        self.bmc.ports["usb"] = {"MACAddress": NEW_MAC, "Links": {"HostInterface": {"@odata.id": MANAGER + "/HostInterfaces/1"}}}
        self.read("present")

    # Proves: MACHINES-100
    def test_infiniband_and_virtual_ports_do_not_count(self):
        infiniband = "80:00:02:08:fe:80:00:00:00:00:00:00:00:00:5e:00:53:00:00:99"
        self.bmc.ports["ib0"] = {"MACAddress": infiniband}
        self.bmc.ports["ib1"] = {"MACAddress": infiniband, "PermanentMACAddress": NEW_MAC}
        self.bmc.ports["vf0"] = {"MACAddress": NEW_MAC, "EthernetInterfaceType": "Virtual"}
        self.bmc.ports["vf1"] = {"MACAddress": None, "EthernetInterfaceType": "Virtual"}
        self.assertEqual(MACS, self.read("present")["macAddresses"])
        self.bmc.ports["3"] = {"MACAddress": NEW_MAC, "EthernetInterfaceType": "Physical"}
        self.read("foreign", NEW_MAC)
        # What is declared is never proved by a port that does not count.
        del self.bmc.ports["3"]
        self.bmc.ports["2"]["EthernetInterfaceType"] = "Virtual"
        self.read("unknown", MACS[1])

    # Proves: MACHINES-23
    def test_what_the_bmc_leaves_out_proves_nothing(self):
        ports = dict(self.bmc.ports)
        for text in (None, "", "N/A", "00:00:00:00:00:00"):
            self.bmc.ports = dict(ports, NIC7={"MACAddress": text})
            self.read("unknown", "no MAC address for the port NIC7")
        self.fails("safety.unknown", self.run_operation, "create")
        for left in ({}, {"1": ports["1"]}):
            self.bmc.ports = left
            self.read("unknown", "does not report the declared MAC address")
        self.fails("safety.unknown", self.run_operation, "create")
        self.bmc.ports = ports
        for members in ({"Members@odata.count": 3}, {"Members@odata.nextLink": "/redfish/v1/next"}, {"Members": None}):
            path = SYSTEM + "/EthernetInterfaces"
            self.bmc.more = {path: dict(self.bmc.resources()[path], **members)}
            self.fails("safety.unknown", self.run_operation, "read")
            self.bmc.more = {}
        self.bmc.uuid = ""
        self.read("unknown", "no system UUID")

    # Proves: MACHINES-101
    def test_a_uuid_that_is_not_set_is_refused(self):
        for uuid in ("00000000-0000-0000-0000-000000000000", "ffffffff-ffff-ffff-ffff-ffffffffffff",
                     "03000200-0400-0500-0006-000700080009"):
            self.bmc.uuid = uuid
            self.read("unknown", "none is set")
            self.fails("safety.identity", self.run_operation, "create")

    # Proves: MACHINES-102
    def test_the_controller_host_itself_is_refused(self):
        self.write_sys("net/bond0/address", MACS[1])
        self.read("foreign", "controller host itself")
        self.fails("safety.identity", self.run_operation, "power", state="off")
        self.write_sys("net/bond0/address", NEW_MAC)
        self.write_sys("net/eno1/bonding_slave/perm_hwaddr", MACS[0])
        self.read("foreign", "controller host itself")
        self.write_sys("net/eno1/bonding_slave/perm_hwaddr", NEW_MAC)
        self.read("present")
        self.write_sys("dmi/id/product_uuid", UUID.upper())
        self.read("foreign", "controller host itself")

    # Proves: REDFISH-19
    def test_a_list_of_devices_that_cannot_be_read_is_not_empty(self):
        view = MANAGER + "/VirtualMedia"
        self.bmc.faults = [("GET", view, self.bmc.error(404, "Base.1.0.ResourceMissingAtURI"))]
        self.fails("redfish.failed", self.run_operation, "read")
        self.bmc.more = {view: {"Members": [], "Members@odata.count": 3}}
        self.fails("safety.unknown", self.run_operation, "read")

    # Proves: REDFISH-19
    def test_a_machine_without_a_cd_device(self):
        self.bmc.device_says = {"MediaTypes": ["USBStick"]}
        self.assertEqual("empty", self.read("present")["medium"])
        for operation in ("read", "eject"):
            failure = self.fails("redfish.no-device", self.run_operation, operation, record={"medium": main.mark_of(self.url())})
            self.assertIn("`bootwright forget --name Machine/store-01`", failure.message)

    # Proves: REDFISH-19
    def test_a_manager_of_several_systems_does_not_count(self):
        links = [{"ManagerForServers": [{"@odata.id": SYSTEM}, {"@odata.id": "/redfish/v1/Systems/2"}]},
                 {"ManagerForServers": [{"@odata.id": "/redfish/v1/Systems/2"}]},
                 {"ManagerForServers": [{"@odata.id": SYSTEM}], "ManagerForServers@odata.count": 2},
                 {"ManagerForServers": [None]}]
        alone = [{"ManagerForServers": [{"@odata.id": SYSTEM.lower() + "/"}]}, {}, {"ManagerForServers": []}]
        own = self.style == "ibmc"
        for number, found in enumerate(links + alone):
            with self.subTest(found):
                self.bmc.more = {}
                self.bmc.more = {MANAGER: dict(self.bmc.resources()[MANAGER], Links=found)}
                self.bmc.requests.clear()
                self.read("present")
                paths = [path for _, path, _, _ in self.bmc.requests]
                self.assertEqual(number >= len(links), MANAGER + "/VirtualMedia/CD" in paths)
                if number < len(links) and not own:
                    self.fails("redfish.no-device", self.start)

    # Proves: REDFISH-19
    def test_a_manager_that_does_not_say_what_it_manages(self):
        systems = SYSTEM.rpartition("/")[0]
        for members, counts in (([SYSTEM], True), ([SYSTEM, systems + "/2"], False), ([systems + "/2"], False), ([], False)):
            for says in ({}, {"Links": {}}, {"Links": {"ManagerForServers": []}}, {"Links": {"ManagerForServers": None}}):
                with self.subTest((members, says)):
                    self.bmc.managed, self.bmc.more = None, {}
                    self.bmc.more = {systems: {"Members": [{"@odata.id": path} for path in members]},
                                     MANAGER: dict(self.bmc.resources()[MANAGER], **says)}
                    self.bmc.requests.clear()
                    self.read("present")
                    self.assertEqual(counts, MANAGER + "/VirtualMedia/CD" in [path for _, path, _, _ in self.bmc.requests])
        for answer in ({"Members": [{"@odata.id": SYSTEM}], "Members@odata.count": 2}, {}):
            self.bmc.more[systems] = answer
            self.fails("safety.unknown", self.run_operation, "read")

    # Proves: REDFISH-27
    def test_disks_are_shown_and_prove_nothing(self):
        storage = SYSTEM + "/Storage"
        system = dict(self.bmc.system(), Storage={"@odata.id": storage})
        drive = {"Name": "Disk0", "SerialNumber": " S1 ", "CapacityBytes": 480103981056, "Model": "N/A", "MediaType": "Unknown",
                 "Identifiers": [{"DurableName": "5000c50012345678", "DurableNameFormat": "NAA"}]}
        self.bmc.more = {SYSTEM: system, storage: {"Members": [{"@odata.id": storage + "/R"}]},
                         storage + "/R": {"Drives": [{"@odata.id": storage + "/R/0"}, {"@odata.id": storage + "/R/1"}],
                                          "Volumes": {"@odata.id": storage + "/R/Volumes"}},
                         storage + "/R/0": drive, storage + "/R/1": {"CapacityBytes": 0, "SerialNumber": None}}
        found = self.read("present")["disks"]
        self.assertEqual({"kind": "drive", "name": "Disk0", "model": "not reported", "serialNumber": "S1", "wwn": "5000c50012345678",
                          "sizeBytes": 480103981056, "media": "not reported", "state": "not reported"}, found[0])
        self.assertEqual({"drive", "not reported"}, set(found[1].values()))
        self.assertIn("status 404", found[2]["problem"])


class ReadStandard(Read):
    style = "standard"


class Requests(Case):
    # Proves: MACHINES-99, REDFISH-17
    def test_a_refused_login_is_sent_once(self):
        self.bmc.faults = [("GET", SYSTEM, self.bmc.error(401, "Base.1.0.NoValidSession"))]
        self.assertIn("Base.1.0.NoValidSession", self.fails("redfish.refused", self.run_operation, "read").message)
        self.assertEqual(1, len(self.bmc.requests))

    # Proves: REDFISH-17
    def test_a_missing_right_can_have_any_status(self):
        self.bmc.faults = [("GET", SECURITY, self.bmc.error(400, "iBMC.1.0.PropertyModificationNeedPrivilege"))]
        self.fails("redfish.refused", self.start)
        self.assertEqual([], self.bmc.effects)

    # Proves: REDFISH-17
    def test_a_busy_bmc_is_asked_three_times(self):
        busy = [("GET", SYSTEM, self.bmc.error(503, "Base.1.0.ServiceTemporarilyUnavailable")), ("GET", SYSTEM, "lost before")]
        self.bmc.faults = list(busy)
        self.assertEqual("present", self.run_operation("read").name)
        self.assertEqual([2, 4], self.clock.pauses)
        self.bmc.requests.clear()
        self.bmc.faults = busy + busy[:1]
        self.assertIn("status 503", self.fails("redfish.no-answer", self.run_operation, "read").message)
        self.assertEqual(3, len(self.bmc.requests))

    # Proves: REDFISH-17
    def test_an_answer_that_makes_no_sense(self):
        for answer in ((200, {}, b"<html>free text</html>"), (200, {}, b"[]"), (302, {"Location": "/redfish/v1/Systems/2"}, b""),
                       self.bmc.error(200, "Base.1.0.InternalError")):
            self.bmc.faults = [("GET", SYSTEM, answer)]
            self.fails("redfish.failed", self.run_operation, "read")

    # Proves: REDFISH-16
    def test_a_reference_leads_nowhere_else(self):
        other = self.serve(lambda *request: self.fail("another server was asked"))
        for reference in ("https://%s/redfish/v1/x" % other.name, "//%s/redfish/v1/x" % other.name, "https://x:y/", "", None,
                          "/redfish/v1/Systems/2/VirtualMedia", "/redfish/v1/Systems/1/../2/VirtualMedia",
                          "/redfish/v1/%53ystems/2/VirtualMedia", "https://%s//redfish/v1/systems/2" % self.server.name):
            with self.subTest(reference):
                self.bmc.more = {MANAGER: {"VirtualMedia": {"@odata.id": reference}}}
                self.fails("redfish.failed", self.run_operation, "read")
        self.assertFalse([path for _, path, _, _ in self.bmc.requests if "ystems/2" in path or ".." in path])
        self.bmc.more = {MANAGER: {"VirtualMedia": {"@odata.id": "https://%s%s/VirtualMedia" % (self.server.name, MANAGER)}}}
        self.assertEqual("present", self.run_operation("read").name)


class Trust(Case):
    # Proves: MACHINES-77
    def test_a_wrong_certificate_gets_no_login(self):
        for tls in ({"trustBundleRef": "other-ca"}, {}, {"trustBundleRef": "other-ca", "verification": "certificate"}):
            self.tls = tls
            self.fails("redfish.not-trusted", self.run_operation, "read")
        self.tls = {"verification": "certificate"}
        self.fails("input.invalid", self.run_operation, "read")
        self.assertEqual([], self.bmc.requests)
        self.tls = {"verification": "unverified"}
        self.assertEqual("present", self.run_operation("read").name)

    # Proves: PROVIDERS-10
    def test_the_trust_of_the_provider(self):
        self.tls, self.default_tls = {}, {"trustBundleRef": "bmc-ca"}
        self.assertEqual("present", self.run_operation("read").name)
        self.tls = {"verification": "certificate"}
        self.fails("input.invalid", self.run_operation, "read")

    # Proves: REDFISH-1
    def test_one_exact_certificate_with_any_name(self):
        self.server = self.serve(self.bmc.answer, self.other_key, self.other_cert)
        self.address = "https://%s%s" % (self.server.name, SYSTEM)
        self.tls = {"trustBundleRef": "other-ca"}
        self.assertIn("ostname", self.fails("redfish.not-trusted", self.run_operation, "read").message)
        self.tls["verification"] = "certificate"
        self.assertEqual("present", self.run_operation("read").name)
        # Also not one that the declared certificate signed.
        self.bmc.requests.clear()
        signed = certificate(self.folder, "localhost", "-CA", self.other_cert, "-CAkey", self.other_key)
        self.address = "https://%s%s" % (self.serve(self.bmc.answer, *signed).name, SYSTEM)
        self.assertIn("another certificate", self.fails("redfish.not-trusted", self.run_operation, "read").message)
        self.assertEqual([], self.bmc.requests)


if __name__ == "__main__":
    unittest.main()
