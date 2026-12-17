"""Open and close a managed service's firewalld service against a fake firewall-cmd, never a real firewall."""

import ipaddress
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import (  # noqa: E402
    host_addresses, managed_unit, service_claims as claims, service_firewall as firewall,
)

UNIT = "bootwright-lab-dns-name"
MARK = "ctx-" + "1" * 32 + ".op-" + "2" * 32 + "." + "3" * 64
ADDRESS = "192.0.2.5"


class Firewalld:
    """firewall-cmd and firewall-offline-cmd over an in-memory permanent and runtime configuration."""

    def __init__(self, running=True, zone_of=None):
        self.running = running
        self.zone_of = {"eth0": "internal"} if zone_of is None else zone_of
        self.default = "public"
        self.services = {"ssh": {"description": "", "ports": {"22/tcp"}}}
        self.zones = {name: set() for name in ("block", "internal", "public", "trusted")}
        self.zones["public"].add("ssh")
        self.runtime_services = {"ssh": {"22/tcp"}}
        self.runtime_zones = {name: set(items) for name, items in self.zones.items()}
        self.effects = []

    def __call__(self, argv, check_rc=False, environ_update=None, handle_exceptions=True):
        command, arguments = argv[0], argv[1:]
        if command == firewall.FIREWALL_CMD and arguments == ["--state"]:
            return (0, "running\n", "") if self.running else (firewall.NOT_RUNNING, "not running\n", "")
        if command == firewall.OFFLINE_CMD:
            if self.running:
                return 253, "", "FirewallD is active"
            persistent = True
        elif not self.running:
            return firewall.NOT_RUNNING, "", "FirewallD is not running"
        else:
            persistent = "--permanent" in arguments
        options = dict(argument.partition("=")[::2] for argument in arguments if argument != "--permanent")
        services = self.services if persistent else None
        zones = self.zones if persistent else self.runtime_zones
        known = set(self.services) if persistent else set(self.runtime_services)
        if "--get-zones" in options:
            return 0, " ".join(sorted(zones)), ""
        if "--get-default-zone" in options:
            return 0, self.default, ""
        if "--get-zone-of-interface" in options:
            zone = self.zone_of.get(options["--get-zone-of-interface"])
            return (0, zone, "") if zone else (firewall.NO_ZONE, "no zone", "")
        if "--info-service" in options:
            name = options["--info-service"]
            if name not in self.runtime_services:
                return firewall.INVALID_SERVICE, "", ""
            return 0, "%s\n  ports: %s\n  protocols: \n" % (name, " ".join(sorted(self.runtime_services[name]))), ""
        if "--reload" in options:
            self.effects.append(("reload",))
            self.runtime_services = {name: set(value["ports"]) for name, value in self.services.items()}
            self.runtime_zones = {name: set(items) for name, items in self.zones.items()}
            return 0, "success", ""
        if "--new-service" in options:
            self.effects.append(("new", options["--new-service"]))
            services[options["--new-service"]] = {"description": "", "ports": set()}
            return 0, "success", ""
        if "--delete-service" in options:
            name = options["--delete-service"]
            self.effects.append(("delete", name))
            if any(name in items for items in self.zones.values()):
                return 12, "", "service in use"
            del services[name]
            return 0, "success", ""
        if "--service" in options:
            name = options["--service"]
            if services is None or name not in services:
                return firewall.INVALID_SERVICE, "", ""
            if "--get-description" in options:
                return 0, services[name]["description"] + "\n", ""
            if "--get-ports" in options:
                return 0, " ".join(sorted(services[name]["ports"])), ""
            for option, change in (("--set-description", "description"), ("--add-port", "add"), ("--remove-port", "remove")):
                if option in options:
                    self.effects.append((change, name, options[option]))
                    if change == "description":
                        services[name]["description"] = options[option]
                    elif change == "add":
                        services[name]["ports"].add(options[option])
                    else:
                        services[name]["ports"].discard(options[option])
                    return 0, "success", ""
        if "--zone" in options:
            zone = zones[options["--zone"]]
            if "--query-service" in options:
                return (0, "yes", "") if options["--query-service"] in zone else (1, "no", "")
            for option, add in (("--add-service", True), ("--remove-service", False)):
                if option in options:
                    name = options[option]
                    if add and name not in known:
                        return firewall.INVALID_SERVICE, "", ""
                    self.effects.append(("zone", persistent, options["--zone"], add, name))
                    (zone.add if add else zone.discard)(name)
                    return 0, "success", ""
        raise AssertionError("unexpected firewall command %r" % argv)


def request(ports=("53/tcp", "53/udp"), address=ADDRESS, bind=ADDRESS):
    return {
        "unit": UNIT, "bindAddress": bind,
        "endpoints": [{"address": address, "name": "clients"}],
        "firewall": {"service": UNIT, "ports": list(ports)},
    }


INTERFACES = {ipaddress.ip_address(ADDRESS): {"eth0"}, ipaddress.ip_address("127.0.0.1"): {"lo"}}


class ServiceFirewall(unittest.TestCase):
    # Proves: SERVICES-10, SERVICES-12
    def test_opens_in_the_interface_zone_and_reads_back(self):
        fake = Firewalld()
        result = firewall.open_service(fake, request(), MARK, INTERFACES)
        self.assertEqual(result, {"active": True, "changed": True, "opened": True, "zones": ["internal"], "ports": ["53/tcp", "53/udp"]})
        self.assertEqual(fake.services[UNIT], {"description": MARK, "ports": {"53/tcp", "53/udp"}})
        self.assertEqual({zone for zone, items in fake.zones.items() if UNIT in items}, {"internal"})
        self.assertEqual({zone for zone, items in fake.runtime_zones.items() if UNIT in items}, {"internal"})
        self.assertEqual(fake.effects.count(("reload",)), 1)
        # The SSH rule and every other service stay as they were.
        self.assertEqual(fake.zones["public"], {"ssh"})
        self.assertEqual(fake.runtime_zones["public"], {"ssh"})
        self.assertEqual(fake.services["ssh"], {"description": "", "ports": {"22/tcp"}})
        fake.effects.clear()
        again = firewall.open_service(fake, request(), MARK, INTERFACES)
        self.assertFalse(again["changed"])
        self.assertEqual(fake.effects, [])
        self.assertEqual(firewall.observe(fake, request(), INTERFACES), {"active": True, "present": True, "opened": True, "zones": ["internal"]})

    # Proves: SERVICES-10
    def test_interface_without_zone_uses_the_default_zone(self):
        fake = Firewalld(zone_of={})
        self.assertEqual(firewall.open_service(fake, request(), MARK, INTERFACES)["zones"], ["public"])
        self.assertEqual(fake.runtime_zones["public"], {"ssh", UNIT})

    # Proves: SERVICES-10
    def test_loopback_endpoint_opens_no_zone(self):
        fake = Firewalld()
        result = firewall.open_service(fake, request(address="127.0.0.1", bind="127.0.0.1"), MARK, INTERFACES)
        self.assertEqual(result["zones"], [])
        self.assertFalse(any(UNIT in items for items in fake.runtime_zones.values()))

    # Proves: SERVICES-10
    def test_reconciles_ports_and_stray_zones(self):
        fake = Firewalld()
        firewall.open_service(fake, request(), MARK, INTERFACES)
        fake.zones["trusted"].add(UNIT)
        fake.runtime_zones["block"].add(UNIT)
        fake.runtime_zones["internal"].discard(UNIT)
        self.assertFalse(firewall.observe(fake, request(), INTERFACES)["opened"])
        fake.effects.clear()
        result = firewall.open_service(fake, request(ports=("53/tcp", "5353/tcp")), MARK, INTERFACES)
        self.assertTrue(result["changed"] and result["opened"])
        self.assertEqual(fake.services[UNIT]["ports"], {"53/tcp", "5353/tcp"})
        self.assertEqual(fake.runtime_services[UNIT], {"53/tcp", "5353/tcp"})
        self.assertEqual({zone for zone, items in fake.zones.items() if UNIT in items}, {"internal"})
        self.assertEqual({zone for zone, items in fake.runtime_zones.items() if UNIT in items}, {"internal"})
        self.assertIn(("remove", UNIT, "53/udp"), fake.effects)

    # Proves: SERVICES-13
    def test_foreign_service_is_never_changed(self):
        fake = Firewalld()
        fake.services[UNIT] = {"description": "someone else", "ports": {"53/udp"}}
        with self.assertRaises(claims.Refused):
            firewall.open_service(fake, request(), MARK, INTERFACES)
        with self.assertRaises(claims.Refused):
            firewall.close_service(fake, request(), MARK)
        self.assertEqual(fake.effects, [])
        self.assertIs(firewall.owner(fake, UNIT, MARK), False)

    # Proves: SERVICES-11
    def test_inactive_firewall_is_left_stopped(self):
        fake = Firewalld(running=False)
        result = firewall.open_service(fake, request(), MARK, INTERFACES)
        self.assertEqual(result, {"active": False, "changed": False, "opened": False, "zones": [], "ports": ["53/tcp", "53/udp"]})
        self.assertFalse(fake.running)
        self.assertEqual(fake.effects, [])
        self.assertEqual(firewall.observe(fake, request(), INTERFACES), {"active": False, "present": False, "opened": False, "zones": []})

    # Proves: SERVICES-11
    def test_host_without_firewalld(self):
        def missing(argv, **_options):
            raise FileNotFoundError(argv[0])
        self.assertFalse(firewall.open_service(missing, request(), MARK, INTERFACES)["active"])
        self.assertIsNone(firewall.owner(missing, UNIT, MARK))
        self.assertFalse(firewall.close_service(missing, request(), MARK))

    # Proves: SERVICES-17, SERVICES-18
    def test_close_takes_back_every_zone_then_deletes(self):
        fake = Firewalld()
        firewall.open_service(fake, request(), MARK, INTERFACES)
        fake.zones["trusted"].add(UNIT)
        self.assertTrue(firewall.close_service(fake, request(), MARK))
        self.assertNotIn(UNIT, fake.services)
        self.assertFalse(any(UNIT in items for items in fake.zones.values()))
        self.assertFalse(any(UNIT in items for items in fake.runtime_zones.values()))
        self.assertEqual(fake.zones["public"], {"ssh"})
        self.assertIsNone(firewall.owner(fake, UNIT, MARK))
        self.assertFalse(firewall.close_service(fake, request(), MARK))

    # Proves: SERVICES-11, SERVICES-17
    def test_close_while_stopped_uses_the_offline_tool(self):
        fake = Firewalld()
        firewall.open_service(fake, request(), MARK, INTERFACES)
        fake.running = False
        self.assertTrue(firewall.observe(fake, request(), INTERFACES)["present"])
        self.assertTrue(firewall.close_service(fake, request(), MARK))
        self.assertFalse(fake.running)
        self.assertNotIn(UNIT, fake.services)
        self.assertFalse(any(UNIT in items for items in fake.zones.values()))

    def test_refuses_a_malformed_request(self):
        for ports in ([], ["53/sctp"], ["53/udp", "53/tcp"], ["70000/tcp"]):
            with self.assertRaises(ValueError):
                firewall.requested(request(ports=ports))
        other = request()
        other["firewall"]["service"] = "bootwright-lab-other"
        with self.assertRaises(ValueError):
            firewall.requested(other)

    # Proves: SERVICES-14, SERVICES-18
    def test_completion_evidence_carries_the_firewall(self):
        unit = managed_unit.managed_unit_capability("managed-service", "the managed service", (), "answers", dict)
        ready = {"unit": "active", "contentRoot": True, "startedAfterFiles": True, "claimHeld": True}
        digest = "a" * 64
        for state, postcondition in (({"active": True, "opened": True, "zones": ["internal"]}, True),
                                     ({"active": False, "opened": False, "zones": []}, True),
                                     ({"active": True, "opened": False, "zones": ["internal"]}, False)):
            evidence = unit.presence(dict(ready, firewall=state), [], digest)
            self.assertEqual(evidence["postcondition"], postcondition)
            self.assertEqual(evidence["firewall"], {"active": state["active"], "opened": state["opened"], "zones": state["zones"]})
        self.assertFalse(unit.presence(ready, [], digest)["postcondition"])
        self.assertFalse(unit.absence({"firewall": {"present": True}}, digest)["postcondition"])
        self.assertTrue(unit.absence({"firewall": {"present": False}}, digest)["postcondition"])
        self.assertEqual(unit.remaining({"firewall": {"present": True}}), ["firewall"])

    def test_interfaces_name_each_address(self):
        dump = [(2, ipaddress.ip_address(ADDRESS)), (3, ipaddress.ip_address(ADDRESS)), (1, ipaddress.ip_address("127.0.0.1"))]
        names = {1: "lo", 2: "eth0", 3: "br0"}
        with patch.object(host_addresses, "address_dump", return_value=dump), patch("socket.if_indextoname", side_effect=names.get):
            self.assertEqual(host_addresses.assigned_interfaces(),
                             {ipaddress.ip_address(ADDRESS): {"eth0", "br0"}, ipaddress.ip_address("127.0.0.1"): {"lo"}})
            self.assertEqual(host_addresses.assigned_addresses(), {ipaddress.ip_address(ADDRESS), ipaddress.ip_address("127.0.0.1")})


if __name__ == "__main__":
    unittest.main()
