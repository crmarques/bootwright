"""Proves: NETWORKS-7, NETWORKS-9, NETWORKS-14, NETWORKS-16, NETWORKS-20, NETWORKS-26, NETWORKS-40 (the part of the helpers)."""

import copy
import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import support  # noqa: F401

from bootwright import network
from bootwright.call import Failure
from bootwright.testing import FakeCall

NMSTATE = {
    "interfaces": [
        {"name": "eno1", "type": "ethernet", "state": "up", "ethtool": {"feature": {"rx-gro": False}}},
        {"name": "eno1.20", "type": "vlan", "state": "up", "vlan": {"base-iface": "eno1", "id": 20}, "ipv4": {"enabled": False, "dhcp": False}}],
    "dns-resolver": {"config": {"search": ["example.com"]}},
    "routes": {"config": [
        {"destination": "0.0.0.0/0", "next-hop-interface": "eno1", "next-hop-address": "203.0.113.1", "table-id": 200},
        {"destination": "0.0.0.0/0", "next-hop-interface": "eno1", "state": "absent"},
        {"destination": "0.0.0.0/0", "next-hop-interface": "eno1.20", "next-hop-address": "192.0.2.1", "table-id": 254},
        {"destination": "203.0.113.0/24", "next-hop-interface": "eno1", "next-hop-address": "198.51.100.1"}]},
    "ovn": {"bridge-mappings": []}}
OBJECTS = {
    "Network/elsewhere": {"siteRefs": ["far"], "ipv4": {"cidr": "192.0.2.0/25"}},
    "Network/machines": {"siteRefs": ["near", "other"], "ipv4": {"cidr": "192.0.2.0/24"}, "ipv6": {"cidr": "2001:db8:20::/64"}},
    "Network/storage": {"mtu": 9000, "ipv4": {"cidr": "198.51.100.0/26"}},
    "BareMetalHost/host-01": {"nics": [{"name": "eno1", "macAddress": "02:00:00:00:00:0A"}]},
    "MachineNetworkConfig/tagged": {"dns": [{"serverRef": "second"}, {"serverRef": "first"}], "nmstate": NMSTATE},
    "DNSServer/first": {"address": "192.0.2.53"}, "DNSServer/second": {"address": "192.0.2.54"},
    "Machine/guest": {"hardware": {"providerRef": "virtual", "nics": [{"name": "eth0"}, {"name": "eth1", "macAddress": "02:00:00:00:00:02"}]},
                      "network": {"addresses": [{"name": "main", "address": "198.51.100.8", "interface": "eth0"}]}}}
MACHINE = {"siteRef": "near", "hardware": {"hostRef": "host-01"}, "network": {"configRef": "tagged", "addresses": [
    {"name": "storage", "address": "198.51.100.7", "interface": "eno1"}, {"name": "main", "address": "192.0.2.10", "interface": "eno1.20"}]}}


class Network(unittest.TestCase):
    def setUp(self):
        self.spec = copy.deepcopy(MACHINE)
        self.call = FakeCall(spec=self.spec, objects={name: {"spec": copy.deepcopy(spec)} for name, spec in OBJECTS.items()})
        self.addCleanup(self.call._folder.cleanup)

    def refuses(self, code, text, function, *arguments):
        with self.assertRaises(Failure) as raised:
            function(self.call, *arguments)
        self.assertEqual(code, raised.exception.code)
        self.assertIn(text, raised.exception.message)

    def test_nics(self):
        # What a provider read of a physical machine is no reason to believe another address than the declared one.
        for given in (None, [], ["02:00:00:00:00:ff"]):
            self.assertEqual([{"name": "eno1", "macAddress": "02:00:00:00:00:0a"}], network.nics(self.call, "store-01", given))
        self.assertEqual([{"name": "eth0", "macAddress": "02:00:00:00:00:01"}, {"name": "eth1", "macAddress": "02:00:00:00:00:02"}],
                         network.nics(self.call, "guest", ["02:00:00:00:00:01", "02:00:00:00:00:02"]))
        self.assertEqual([None, "02:00:00:00:00:02"], [nic["macAddress"] for nic in network.nics(self.call, "guest")])
        for given in ([], ["02:00:00:00:00:01"]):
            self.refuses("safety.identity", "gave %d MAC addresses for the 2 NICs of Machine/guest" % len(given), network.nics, "guest", given)

    def test_subnet(self):
        self.assertEqual("192.0.2.0/24", str(network.subnet(self.call, "store-01", "192.0.2.10")))
        self.assertEqual("2001:db8:20::/64", str(network.subnet(self.call, "store-01", "2001:db8:20::7")))
        self.assertEqual("198.51.100.0/26", str(network.subnet(self.call, "guest", "198.51.100.8")))
        # Without a site it reaches only what is at every site.
        self.refuses("input.invalid", "192.0.2.10 of Machine/guest", network.subnet, "guest", "192.0.2.10")
        self.refuses("input.invalid", "203.0.113.5 of Machine/store-01", network.subnet, "store-01", "203.0.113.5")

    def test_document(self):
        self.spec["network"]["addresses"].append({"name": "six", "address": "2001:DB8:20:0::7", "interface": "eno1.20"})
        before = json.dumps(self.call.objects)
        wanted = copy.deepcopy(NMSTATE)
        wanted["interfaces"][0]["ipv4"] = {"enabled": True, "dhcp": False, "address": [{"ip": "198.51.100.7", "prefix-length": 26}]}
        wanted["interfaces"][1]["ipv4"] = {"enabled": True, "dhcp": False, "address": [{"ip": "192.0.2.10", "prefix-length": 24}]}
        wanted["interfaces"][1]["ipv6"] = {"enabled": True, "dhcp": False, "address": [{"ip": "2001:db8:20::7", "prefix-length": 64}]}
        wanted["dns-resolver"]["config"]["server"] = ["192.0.2.54", "192.0.2.53"]
        for _ in range(2):
            self.assertEqual(wanted, network.document(self.call, "store-01"))
        self.assertEqual(before, json.dumps(self.call.objects))

    def test_document_without_a_configuration(self):
        self.assertEqual({"interfaces": [{"name": "eth0", "type": "ethernet", "state": "up", "ipv4": {
            "enabled": True, "dhcp": False, "address": [{"ip": "198.51.100.8", "prefix-length": 26}]}}]}, network.document(self.call, "guest"))

    def test_install_address(self):
        def chosen(machine="store-01"):
            return network.install_address(self.call, machine)["name"]
        self.assertEqual("main", chosen())
        self.assertEqual("main", chosen("guest"))
        self.spec["network"]["installAddressRef"] = "storage"
        self.assertEqual("storage", chosen())
        del self.spec["network"]["installAddressRef"]
        # Two on the interface of the default route, as with IPv4 and IPv6: the core refuses this too.
        self.spec["network"]["addresses"].append({"name": "six", "address": "2001:db8:20::7", "interface": "eno1.20"})
        self.refuses("input.invalid", "Machine/store-01", network.install_address, "store-01")
        self.spec["network"]["addresses"].pop()
        routes = self.call.objects["MachineNetworkConfig/tagged"]["spec"]["nmstate"]["routes"]["config"]
        routes[2]["destination"] = "::/0"
        self.assertEqual("main", chosen())
        del routes[2]
        self.refuses("input.invalid", "Machine/store-01", network.install_address, "store-01")


if __name__ == "__main__":
    unittest.main()
