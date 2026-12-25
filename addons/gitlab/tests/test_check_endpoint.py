"""The check of the name and the certificate of GitLab. The names are answered here, never by a real DNS server.

Proves: TRUST-7, ADDONS-44 (gitlab), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import importlib.util
import pathlib
import socket
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from support import certificate  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

described = importlib.util.spec_from_file_location("main", str(HERE.parent / "programs" / "check-endpoint.py"))
main = importlib.util.module_from_spec(described)
described.loader.exec_module(main)

HOST, PROBE = "git.example.com", "bootwright-check.apps.west.example.com"


class Endpoint(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        # Each one signs itself, so it is its own authority.
        cls.right, cls.other = ([pathlib.Path(file).read_text() for file in certificate(folder.name, name)] for name in (HOST, "www.example.com"))

    def setUp(self):
        self.names = {HOST: ["192.0.2.80"]}

        def resolve(name, port, **_):
            if name not in self.names:
                raise socket.gaierror(-2, "Name or service not known")
            return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, port)) for address in self.names[name]]

        patch = mock.patch.object(socket, "getaddrinfo", resolve)
        patch.start()
        self.addCleanup(patch.stop)

    def check(self, key=None, cert=None, trust=None, ingress="192.0.2.80", domain="apps.west.example.com"):
        target = {"spec": {"endpoints": {"ingress": {"address": ingress}}} if ingress else {}, "facts": {"appsDomain": domain} if domain else {}}
        main.program(FakeCall(
            "program", "AddonBinding/git-server on KubernetesCluster/west", inputs={"values": {"host": HOST}, "target": "KubernetesCluster/west"},
            objects={"KubernetesCluster/west": target}, secrets={
                "tls": {"tls.crt": cert or self.right[1], "tls.key": key or self.right[0]}, "trustBundle": {"ca.crt": trust or self.right[1]}}))

    def refused(self, code, **change):
        with self.assertRaises(Failure) as raised:
            self.check(**change)
        self.assertEqual(code, raised.exception.code)
        self.assertNotIn("PRIVATE", raised.exception.message + raised.exception.detail)
        return raised.exception.message

    def test_right(self):
        self.check()
        main.remove(FakeCall())

    def test_a_load_balancer_before_the_cluster(self):
        self.names = {HOST: ["198.51.100.7", "198.51.100.8"], PROBE: ["198.51.100.8", "198.51.100.7"]}
        self.check()
        self.check(ingress=None)

    def test_certificate(self):
        bad = "trust.tls-verification-failed"
        self.assertIn("Hostname mismatch", self.refused(bad, key=self.other[0], cert=self.other[1], trust=self.other[1]))
        self.assertRegex(self.refused(bad, trust=self.other[1]), "self.signed certificate")
        self.assertIn("does not fit its key", self.refused(bad, key=self.other[0]))

    def test_address(self):
        self.names[HOST] = ["192.0.2.81"]
        self.assertIn("leads to 192.0.2.81 and not to 192.0.2.80", self.refused("input.invalid"))
        # Half of the clients would go wrong.
        self.names[HOST] = ["192.0.2.80", "192.0.2.81"]
        self.refused("input.invalid")

    def test_no_answer_is_no_success(self):
        self.names = {}
        self.assertIn("leads to no address", self.refused("input.invalid"))
        # Neither the name nor its counterpart is known: two empty answers are not the same address.
        self.refused("input.invalid", ingress=None)
        self.names = {HOST: ["192.0.2.80"]}
        self.assertIn("any known address", self.refused("input.invalid", ingress=None, domain=None))

    def by_hand(self, names, key=None, cert=None, trust=None, ingress="192.0.2.80"):
        """What a person sees that goes wrong. Only `getent` is not the real program."""
        with tempfile.TemporaryDirectory() as folder:
            fake = pathlib.Path(folder, "getent")
            fake.write_text("#!/bin/sh\ncase $2 in\n%s*) exit 2 ;;\nesac\n" % "".join(
                "%s) printf '%s STREAM x\\n' ;;\n" % (name, " STREAM x\\n".join(found)) for name, found in names.items()))
            fake.chmod(0o755)
            book = Runbook(programs=folder, visible=("target",))
            target = {"spec": {"endpoints": {"ingress": {"address": ingress}}} if ingress else {}, "facts": {"appsDomain": "apps.west.example.com"}}
            book.ask(main.runbook, "program", "AddonBinding/git-server on KubernetesCluster/west", objects={"KubernetesCluster/west": target},
                     inputs={"values": {"host": HOST}, "target": "KubernetesCluster/west"},
                     secrets={"tls": {"tls.crt": cert or self.right[1], "tls.key": key or self.right[0]}, "trustBundle": {"ca.crt": trust or self.right[1]}})
            return "".join(text for _, text in book.follow(times=2))

    def test_by_hand(self):
        address, there = "192.0.2.80", {HOST: ["198.51.100.7", "198.51.100.8"], PROBE: ["198.51.100.8", "198.51.100.7"]}
        self.assertEqual("", self.by_hand({address: [address], HOST: [address]}))
        self.assertEqual("", self.by_hand(there, ingress=None))
        for said, change in (("does not lead", {"names": {HOST: ["192.0.2.81"], address: [address]}}), ("has no address", {"names": {address: [address]}}),
                             ("does not fit its key", {"key": self.other[0]}), ("self-signed certificate", {"trust": self.other[1]}),
                             ("ostname mismatch", {"key": self.other[0], "cert": self.other[1], "trust": self.other[1]})):
            with self.subTest(said):
                self.assertIn(said, self.by_hand(**dict({"names": there}, **change)))


if __name__ == "__main__":
    unittest.main()
