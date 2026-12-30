"""The check of addresses and names. The names are answered here, never by a real DNS server.

Proves: CLUSTER-ADDONS-34, ADDONS-44 (global-load-balancer), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import copy
import pathlib
import socket
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
import support  # noqa: E402,F401

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/check-names.py")
UNIT = "AddonBinding/applications on KubernetesCluster/east"
VALUES = {"address": "192.0.2.10", "subnet": "192.0.2.0/24", "gateway": "192.0.2.1", "applications": [{"host": "git.example.com"}, {"host": "shop.example.com"}],
          "clusters": {"east": {"ingress": "198.51.100.10", "peers": ["192.0.2.11", "192.0.2.12"]},
                       "west": {"ingress": "198.51.100.20", "peers": ["192.0.2.21", "192.0.2.22"]}}}


class Names(unittest.TestCase):
    def setUp(self):
        self.names, self.values = {"git.example.com": ["192.0.2.10"], "shop.example.com": ["192.0.2.10"]}, copy.deepcopy(VALUES)

        def resolve(name, port, **_):
            if name not in self.names:
                raise socket.gaierror(-2, "Name or service not known")
            return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, port)) for address in self.names[name]]

        patch = mock.patch.object(socket, "getaddrinfo", resolve)
        patch.start()
        self.addCleanup(patch.stop)

    def check(self, target="east"):
        main.program(FakeCall("program", UNIT, inputs={"values": self.values, "target": "KubernetesCluster/" + target}))

    def refused(self, **change):
        with self.assertRaises(Failure) as raised:
            self.check(**change)
        self.assertEqual("input.invalid", raised.exception.code)
        return raised.exception.message

    def test_right(self):
        self.check()
        self.check("west")
        # The clusters can have their address in the shared network too.
        self.values["clusters"]["east"]["ingress"] = "192.0.2.100"
        self.check()
        main.remove(FakeCall())

    def test_names(self):
        self.names["shop.example.com"] = ["192.0.2.10", "198.51.100.10"]
        self.assertIn("shop.example.com leads to 192.0.2.10, 198.51.100.10", self.refused())
        del self.names["shop.example.com"]
        message = self.refused()
        self.assertIn("shop.example.com leads to no address", message)
        self.assertNotIn("git.example.com leads", message)
        self.values["applications"] *= 2
        self.assertIn("names git.example.com, shop.example.com more than once", self.refused())

    def test_domains(self):
        gateways = {"east": "198.51.100.11", "west": "198.51.100.21"}
        self.values["domains"] = [{"domain": "mesh.example.com", "gateways": gateways}]
        self.assertIn("*.mesh.example.com leads to no address", self.refused())
        # The record of the domain itself says nothing about the names below it.
        self.names["mesh.example.com"] = ["192.0.2.10"]
        self.assertIn("*.mesh.example.com leads to no address", self.refused())
        self.names["balancer-check.mesh.example.com"] = ["198.51.100.11"]
        self.assertIn("*.mesh.example.com leads to 198.51.100.11", self.refused())
        self.names["balancer-check.mesh.example.com"] = ["192.0.2.10"]
        self.check()
        # Behind the ingress of its own cluster, and the same one for two domains.
        gateways["west"] = "198.51.100.20"
        self.values["domains"].append({"domain": "shop.example.com", "gateways": gateways})
        self.names["balancer-check.shop.example.com"] = ["192.0.2.10"]
        self.check()
        self.values["domains"][1]["domain"] = "mesh.example.com"
        self.assertIn("`domains` names mesh.example.com more than once", self.refused())

    def test_gateways(self):
        self.names["balancer-check.mesh.example.com"] = ["192.0.2.10"]
        for gateways, text in (
                ({"east": "192.0.2.10"}, "192.0.2.10 has more than one use"),
                ({"east": "192.0.2.21"}, "192.0.2.21 has more than one use"),
                ({"east": "198.51.100.20"}, "198.51.100.20 has more than one use"),
                ({"east": "198.51.100.11", "west": "198.51.100.11"}, "198.51.100.11 has more than one use"),
                ({"esat": "198.51.100.11"}, "`domains` names `esat`, which is no entry of `clusters`"),
                ({"east": "gateway.example.com"}, "An address is wrong")):
            with self.subTest(gateways=gateways):
                self.values["domains"] = [{"domain": "mesh.example.com", "gateways": gateways}]
                self.assertIn(text, self.refused())

    def test_it_comes_first(self):
        text = (HERE.parent / "addon.yaml").read_text()
        steps = [text.index("    - name: %s\n" % name) for name in ("names", "balancer", "trust", "answers")]
        self.assertEqual(sorted(steps), steps)

    def test_addresses(self):
        self.assertIn("no entry for `north`", self.refused(target="north"))
        for place, value, text in (
                (("address",), "198.51.100.9", "198.51.100.9 is no address of a host in 192.0.2.0/24"),
                (("gateway",), "192.0.2.255", "192.0.2.255 is no address of a host"),
                (("subnet",), "192.0.2.7/24", "has host bits set"),
                (("address",), "2001:db8::1", "An address is wrong"),
                (("clusters", "west", "peers"), ["192.0.2.11"], "192.0.2.11 has more than one use"),
                (("clusters", "west", "ingress"), "192.0.2.10", "192.0.2.10 has more than one use")):
            with self.subTest(place=place, value=value):
                self.values = copy.deepcopy(VALUES)
                inner = self.values
                for name in place[:-1]:
                    inner = inner[name]
                inner[place[-1]] = value
                self.assertIn(text, self.refused())

    def test_by_hand(self):
        def follow(answer):
            folder = pathlib.Path(self.enterContext(tempfile.TemporaryDirectory()))
            (folder / "getent").write_text("#!/bin/bash\n%s\n" % answer)
            (folder / "getent").chmod(0o755)
            book = Runbook(programs=folder)
            book.ask(main.runbook, "program", UNIT, inputs={"values": self.values, "target": "KubernetesCluster/east"})
            book.check_shell(self)
            return "".join(text for _, text in book.follow(times=1))

        self.values["domains"] = [{"domain": "mesh.example.com", "gateways": {"east": "198.51.100.11"}}]
        self.assertEqual("", follow('printf "%s\\n" "192.0.2.10 STREAM $2" "192.0.2.10 DGRAM"'))
        said = follow('[ "$2" = git.example.com ] && echo "192.0.2.10 STREAM" || echo "198.51.100.10 STREAM"')
        self.assertIn("shop.example.com leads to 198.51.100.10", said)
        self.assertNotIn("git.example.com leads", said)
        self.assertIn("These names do not lead to 192.0.2.10", said)
        self.assertIn("git.example.com leads to no address", follow("exit 2"))
        self.assertIn("balancer-check.mesh.example.com leads to 198.51.100.11",
                      follow('[ "$2" = balancer-check.mesh.example.com ] && echo "198.51.100.11 STREAM" || echo "192.0.2.10 STREAM"'))
        self.values["applications"] = []
        self.assertEqual("", follow('echo "192.0.2.10 STREAM"'))


if __name__ == "__main__":
    unittest.main()
