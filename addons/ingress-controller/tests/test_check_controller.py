"""The check of the controller, with the real client, a fake API and a router on this computer.

Proves: CLUSTER-ADDONS-32, ADDONS-44 (ingress-controller), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import pathlib
import shutil
import socketserver
import ssl
import sys
import tempfile
import threading
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from fake_cluster import CLIENT, Case  # noqa: E402
from support import certificate  # noqa: E402

from bootwright.call import Failure, NoAnswer  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/check-controller.py")

DOMAIN, UNIT = "guests.example.com", "AddonBinding/guests on KubernetesCluster/west"
OWNER = "ingresscontroller.operator.openshift.io/owning-ingresscontroller"


class Router(socketserver.ThreadingTCPServer):
    """It shows its certificate only for a name of the domain, like a router with several of them."""

    daemon_threads = True

    def __init__(self, right, other):
        self.contexts = []
        for key, cert in (right, other):
            self.contexts.append(ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER))
            self.contexts[-1].load_cert_chain(cert, key)
        self.contexts[1].sni_callback = self.choose
        outer = self

        class Handler(socketserver.BaseRequestHandler):
            def handle(self):
                try:
                    with outer.contexts[1].wrap_socket(self.request, server_side=True) as connection:
                        connection.recv(1)  # until the client ends it. A router does not hang up either
                except OSError:
                    pass

        super().__init__(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.serve_forever, daemon=True).start()

    def choose(self, connection, name, _):
        if name and name.endswith("." + DOMAIN):
            connection.context = self.contexts[0]


class Controller(Case):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.right, cls.other = (certificate(folder.name, name) for name in ("wild." + DOMAIN, "www.example.com"))

    def setUp(self):
        super().setUp()
        self.router = Router(self.right, self.other)
        self.addCleanup(self.router.server_close)
        self.addCleanup(self.router.shutdown)
        self.port, main.PORT = main.PORT, self.router.server_address[1]
        self.addCleanup(setattr, main, "PORT", self.port)
        self.api.kinds["v1"].append(("services", "Service", True))
        self.api.kinds["operator.openshift.io/v1"] = [("ingresscontrollers", "IngressController", True)]
        self.api.kinds["metallb.io/v1beta1"] = [("ipaddresspools", "IPAddressPool", True)]
        self.controller()
        self.service("127.0.0.1")
        self.pool()

    def controller(self, **conditions):
        return self.api.put({"apiVersion": "operator.openshift.io/v1", "kind": "IngressController",
                             "metadata": {"name": "guests", "namespace": "openshift-ingress-operator"}, "status": {"conditions": [
                                 dict({"type": name, "status": status}, **{"message": "because of " + name} if status == "False" else {})
                                 for name, status in dict({"Admitted": "True", "Available": "True"}, **conditions).items()]}})

    def service(self, *addresses):
        self.api.put({"apiVersion": "v1", "kind": "Service",
                      "metadata": {"name": "router-guests", "namespace": "openshift-ingress", "labels": {OWNER: "guests"}},
                      "status": {"loadBalancer": {"ingress": [{"ip": one} for one in addresses]} if addresses else {}}})

    def pool(self, *addresses, labels=None, **spec):
        allocation = {"serviceAllocation": {"serviceSelectors": [{"matchLabels": labels}]}} if labels else {}
        self.api.put({"apiVersion": "metallb.io/v1beta1", "kind": "IPAddressPool", "metadata": {"name": "guests", "namespace": "metallb-system"},
                      "spec": dict({"addresses": list(addresses or ("127.0.0.0/29",))}, **allocation, **spec)})

    def gone(self, part):
        self.api.objects = {path: one for path, one in self.api.objects.items() if part not in path}

    def inputs(self, address=None):
        return {"name": "guests", "domain": DOMAIN, "addressPool": "guests", **({"address": address} if address else {})}

    def secrets(self, pair=None, more=""):
        key, cert = (pathlib.Path(file).read_text() for file in pair or self.right)
        return {"tls": {"tls.crt": cert + more, "tls.key": key}}

    def check(self, limit=0.5, address=None, **change):
        self.call = FakeCall("program", UNIT, limit=limit, tools={"oc": CLIENT}, secrets=self.secrets(**change),
                              inputs={"values": self.inputs(address), "cluster": {"kubeconfig": self.api.kubeconfig}})
        main.program(self.call)

    def refused(self, kind=Failure, limit=0.5, **change):
        with self.assertRaises(kind) as raised:
            self.check(limit, **change)
        self.assertNotIn("PRIVATE", raised.exception.message)
        return raised.exception

    def test_it_answers(self):
        self.check()
        self.check(address="127.0.0.1")
        # The router also shows the authorities above it. Only the first certificate is its own.
        self.check(more=pathlib.Path(self.other[1]).read_text())
        for ranges in (["127.0.0.1-127.0.0.9"], ["2001:db8::/64", "127.0.0.1/32"]):
            self.pool(*ranges)
            self.check()
        main.remove(FakeCall())

    def test_no_service(self):
        self.gone("/services/")
        self.assertIn("the cluster did not make the Service router-guests yet", self.refused().message)
        self.controller(Admitted="False", Available="False")
        self.assertIn("the controller is not admitted: because of Admitted", self.refused().message)

    def test_no_address(self):
        self.service()
        self.assertIn("the Service router-guests has no address yet", self.refused().message)
        self.pool(autoAssign=False)
        self.assertIn("the pool `guests` has `autoAssign: false`", self.refused().message)
        self.pool(labels={"app": "shop"})
        self.assertIn("no entry of `serviceSelectors` of the pool `guests` fits the label `%s: guests`" % OWNER, self.refused().message)
        self.pool(labels={OWNER: "guests"})
        self.assertIn("the Service router-guests has no address yet", self.refused().message)
        self.gone("/ipaddresspools/")
        self.assertIn("there is no pool `guests`", self.refused().message)

    def test_the_address_of_another_pool_ends_the_step(self):
        self.pool("127.0.1.0/24", "127.0.0.2-127.0.0.9")
        failure = self.refused(limit=60)
        self.assertEqual("addons.not-ready", failure.code)
        self.assertIn("the address 127.0.0.1, which is not in the pool `guests`", failure.message)
        self.pool()
        self.assertIn("the address 127.0.0.1, not 127.0.0.2", self.refused(limit=60, address="127.0.0.2").message)

    def test_not_available(self):
        self.controller(Available="False")
        self.assertIn("because of Available", self.refused().message)

    def test_another_certificate(self):
        self.assertIn("127.0.0.1 shows another certificate than the input `tls`", self.refused(pair=self.other).message)

    def test_nobody_answers(self):
        self.router.shutdown()
        self.router.server_close()
        self.assertIn("127.0.0.1 port %d does not answer this computer" % main.PORT, self.refused().message)
        self.assertEqual([], self.call.notes)
        # The segment can be closed for this computer. That stops nobody for ever.
        with mock.patch.object(main, "SILENT", 0):
            self.check()
        self.assertIn("Nobody has seen 127.0.0.1 answer", self.call.notes[0]["message"])

    def test_it_answered_before(self):
        found = iter([main.connect])
        # Without the programs of the first two steps, a busy computer cannot use up the time for the second look.
        with mock.patch.object(main, "SILENT", 0), mock.patch.object(main.kube, "EVERY", 0.1), \
                mock.patch.object(main, "address_of", lambda cluster, values: "127.0.0.1"), \
                mock.patch.object(main, "available", lambda cluster, name: True), \
                mock.patch.object(main, "connect", lambda address: next(found, self.silent)(address)):
            self.assertIn("nobody there", self.refused(limit=5, pair=self.other).message)
        self.assertEqual([], self.call.notes)

    @staticmethod
    def silent(address):
        raise main.wait.NotYet("nobody there")

    def test_no_answer(self):
        self.api.broken = [("GET", self.api.status(503, "ServiceUnavailable"))] * 2
        self.check()
        self.api.broken = [("GET", self.api.status(401, "Unauthorized"))]
        self.refused(NoAnswer, limit=60)

    def follow(self, limit=None, address=None, **change):
        book = self.book = Runbook()
        book.ask(main.runbook, "program", UNIT, secrets=dict(
            self.secrets(**change), **{"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}}),
            inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}, "values": self.inputs(address)})
        book.check_shell(self)
        if limit:
            book.blocks = [(title, run.replace("retry 1200", "retry " + limit), *rest) for title, run, *rest in book.blocks]
        return "".join(text for _, text in book.follow(times=1 if limit else 2))

    @unittest.skipUnless(shutil.which("kubectl"), "`kubectl` is not installed")
    def test_by_hand(self):
        self.assertEqual("", self.follow())
        self.assertEqual("", self.follow(address="127.0.0.1", more=pathlib.Path(self.other[1]).read_text()))
        self.assertIn("127.0.0.1 is not the address 127.0.0.2", self.follow("1", address="127.0.0.2"))
        self.assertIn("127.0.0.1 shows another certificate", self.follow("1", pair=self.other))
        self.pool("127.0.0.2-127.0.0.9")
        self.assertIn("127.0.0.1 is not in the pool", self.follow("1"))
        self.service()
        self.assertIn("The Service has no address yet.", self.follow("1"))
        self.pool()
        self.service("127.0.0.1")
        self.router.shutdown()
        self.router.server_close()
        self.assertIn("127.0.0.1 does not answer this computer", self.follow("1"))
        self.assertNotIn("Is the segment closed", self.follow("1"))
        with mock.patch.object(main, "BY_HAND", main.BY_HAND.replace("SECONDS + 300", "SECONDS")):
            self.assertEqual("", self.follow("1"))
        self.assertIn("Is the segment closed for this computer?", self.book.printed[-1][1])
        self.controller(Available="False")
        self.assertIn("The controller is not available: because of Available", self.follow("1"))


if __name__ == "__main__":
    unittest.main()
