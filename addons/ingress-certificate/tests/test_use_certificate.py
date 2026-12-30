"""The default controller gets the certificate and gives it back, with the real client, a fake API and a router on this computer.

Proves: CLUSTER-ADDONS-65, ADDONS-37, ADDONS-44 (ingress-certificate), RUNBOOK-7, RUNBOOK-14.
"""

import pathlib
import socket
import socketserver
import ssl
import sys
import tempfile
import threading
import unittest
from unittest import mock

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
from fake_cluster import CLIENT, Case  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import wait  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/use-certificate.py")

DOMAIN, UNIT = "apps.west.example.test", "AddonBinding/applications-certificate on KubernetesCluster/west"
STEPS = yaml.safe_load((HERE.parent / "addon.yaml").read_text())["spec"]["flow"]
connect = socket.create_connection


class Router(socketserver.ThreadingTCPServer):
    """It shows the certificate `pair`, which the test changes."""

    daemon_threads = True

    def __init__(self, pair):
        self.pair, outer = pair, self

        class Handler(socketserver.BaseRequestHandler):
            def handle(self):
                context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
                context.load_cert_chain(outer.pair[1], outer.pair[0])
                try:
                    with context.wrap_socket(self.request, server_side=True) as connection:
                        connection.recv(1)
                except OSError:
                    pass

        super().__init__(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.serve_forever, daemon=True).start()


class Use(Case):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        authority = certificate(folder.name, "authority")
        signed = "-CA", authority[1], "-CAkey", authority[0], "-addext", "basicConstraints=critical,CA:FALSE"
        cls.trust = pathlib.Path(authority[1]).read_text()
        cls.pairs = {name: certificate(folder.name, name, *signed) for name in ("*." + DOMAIN, "*.apps.east.example.test", "localhost")}
        cls.pairs["alone"] = certificate(folder.name, "alone." + DOMAIN)
        cls.of_openshift = certificate(folder.name, "openshift")

    def setUp(self):
        super().setUp()
        self.api.kinds["operator.openshift.io/v1"] = [("ingresscontrollers", "IngressController", True)]
        self.api.kinds["apps/v1"] = [("deployments", "Deployment", True)]
        self.name, self.domain = "*." + DOMAIN, DOMAIN
        self.router = Router(self.of_openshift)
        self.addCleanup(self.router.server_close)
        self.addCleanup(self.router.shutdown)
        self.stuck, self.seen = 0, 4  # so many pods keep what they had, and the state of the pods is about this generation
        for patch in (  # Each pause is long for the clock and short for us. So what never comes ends after some looks.
                      mock.patch.object(wait, "pause", lambda _: setattr(wait.time, "now", wait.time.now + 15)),
                      mock.patch.object(main, "PORT", self.router.server_address[1]),
                      mock.patch.object(main.socket, "create_connection", lambda place, limit: connect(
                          ("127.0.0.1", place[1]) if place[0].endswith(".example.test") else place, limit))):
            patch.start()
            self.addCleanup(patch.stop)
        self.trusts(self.trust)
        self.controller()

    def trusts(self, authority):
        # Between the authorities stand names that are not all ASCII, as on a real cluster.
        self.api.put({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "trusted-ca-bundle", "namespace": "openshift-config-managed"},
                      "data": {"ca-bundle.crt": "# Főtanúsítvány\n" + authority}})

    def controller(self, **spec):
        self.api.put({"apiVersion": "operator.openshift.io/v1", "kind": "IngressController", "metadata": {
            "name": "default", "namespace": "openshift-ingress-operator"}, "spec": dict({"replicas": 2}, **spec), "status": {"domain": self.domain}})
        self.operator()

    def spec(self):
        found = self.api.objects["/apis/operator.openshift.io/v1/namespaces/openshift-ingress-operator/ingresscontrollers/default"]
        self.assertEqual({"domain": self.domain}, found["status"])
        return found["spec"]

    def watch(self):
        self.operator()
        self.api.after = self.watch

    def operator(self):
        """The operator of the cluster: it brings the certificate that the controller names to the pods."""
        name = self.spec().get("defaultCertificate", {}).get("name", "router-certs-default")
        self.router.pair = self.pairs[self.name] if name == main.SECRET else self.of_openshift
        self.api.put({"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "router-default", "namespace": "openshift-ingress", "generation": 4},
                      "spec": {"replicas": 2, "template": {"spec": {"volumes": [{"name": "default-certificate", "secret": {"secretName": name}},
                                                                               {"name": "stats", "emptyDir": {}}]}}},
                      "status": {"observedGeneration": self.seen, "replicas": 2, "updatedReplicas": 2 - self.stuck, "availableReplicas": 2}})

    def secrets(self, key=None):
        return {"tls": {"tls.crt": pathlib.Path(self.pairs[self.name][1]).read_text(), "tls.key": pathlib.Path(self.pairs[key or self.name][0]).read_text()}}

    def call(self, operation="program", limit=0.5, key=None):
        self.api.after = self.watch
        return FakeCall(operation, UNIT, limit=limit, tools={"oc": CLIENT}, secrets=self.secrets(key), inputs={"cluster": {"kubeconfig": self.api.kubeconfig}})

    def refused(self, code, *texts, operation="program", **more):
        with self.assertRaises(Failure) as raised:
            getattr(main, operation)(self.call(operation, **more))
        self.assertEqual(code, raised.exception.code)
        for text in texts:
            self.assertIn(text, raised.exception.message)
        self.assertNotIn("PRIVATE", raised.exception.message)

    def writes(self):
        return [one for one in self.api.server.requests if one[0] != "GET"]

    def test_it_goes_there_and_back(self):
        self.assertEqual("absent", main.read(self.call("read")).name)
        main.program(self.call(limit=60))
        self.assertEqual({"replicas": 2, "defaultCertificate": {"name": "apps-certificate"}}, self.spec())
        self.assertEqual("present", main.read(self.call("read")).name)
        main.program(self.call(limit=60))
        self.assertEqual(1, len(self.writes()))
        main.remove(self.call("remove", limit=60))
        self.assertEqual({"replicas": 2}, self.spec())  # the controller itself stays, and OpenShift makes a certificate again
        self.assertEqual("absent", main.read(self.call("read")).name)
        main.remove(self.call("remove", limit=60))
        self.assertEqual(2, len(self.writes()))

    def test_a_certificate_that_is_no_good_changes_nothing(self):
        code = "trust.tls-verification-failed"
        self.refused(code, "is no good for `*.%s`" % DOMAIN, "does not fit its key", key="localhost")
        self.name = "*.apps.east.example.test"
        self.refused(code, "is no good for `*.%s`" % DOMAIN, "ostname mismatch")
        self.name = "alone"
        self.refused(code, "is no good for `*.%s`" % DOMAIN, "self-signed certificate")
        self.assertEqual([], self.writes())

    def test_the_certificate_of_somebody_else_stays(self):
        self.controller(defaultCertificate={"name": "company"})
        self.refused("safety.foreign", "already has the certificate `company`")
        self.assertEqual("absent", main.read(self.call("read")).name)
        main.remove(self.call("remove", limit=60))
        self.assertEqual(([], {"name": "company"}), (self.writes(), self.spec()["defaultCertificate"]))

    def test_every_pod_must_have_it(self):
        self.stuck = 1
        self.refused("addons.not-ready", "1 of 2 pods of the controller are changed")
        self.assertEqual("partial", main.read(self.call("read")).name)
        self.refused("addons.not-ready", "1 of 2 pods of the controller are changed", operation="remove")
        self.assertNotIn("defaultCertificate", self.spec())
        self.stuck, self.seen = 0, 3  # all is well there, but it tells of the time before the change
        self.operator()
        self.refused("addons.not-ready", "all pods of the controller have the certificate")
        self.seen = 4
        self.operator()
        main.remove(self.call("remove", limit=60))

    def test_the_router_must_show_it(self):
        self.operator = lambda: (Use.operator(self), setattr(self.router, "pair", self.of_openshift))
        self.refused("addons.not-ready", "shows another certificate than the input `tls`")
        self.router.shutdown()
        self.router.server_close()
        self.refused("addons.not-ready", "does not answer this computer")

    def test_a_cut_and_a_change_of_somebody_else(self):
        self.api.lost = True
        main.program(self.call(limit=60))
        self.assertEqual(1, len(self.writes()))
        self.api.lost = True
        main.remove(self.call("remove", limit=60))
        self.assertEqual({"replicas": 2}, self.spec())
        self.api.before = lambda: self.controller(replicas=3)
        main.program(self.call(limit=60))
        self.assertEqual({"replicas": 3, "defaultCertificate": {"name": "apps-certificate"}}, self.spec())

    def test_nothing_there_yet(self):
        self.domain = None
        self.controller()
        self.refused("addons.not-ready", "has no domain yet")
        self.api.objects.clear()
        self.refused("addons.not-ready", "has no domain yet")
        main.remove(self.call("remove"))

    # --- By hand ---

    def follow(self, limit=1200, times=1, key=None):
        self.api.after = self.watch
        book = Runbook()
        with mock.patch.object(main, "LIMIT", limit), mock.patch.object(main, "PROBE", ""):
            book.ask(main.runbook, "program", UNIT, secrets=dict(
                self.secrets(key), **{"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}}),
                inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"}})
        book.check_shell(self)
        return "".join(text for _, text in book.follow(times=times))

    def test_by_hand(self):
        self.assertEqual("%dm" % (main.LIMIT // 60), STEPS[1]["timeout"])
        self.assertEqual(main.SECRET, STEPS[0]["secrets"][0]["name"])
        self.name = self.domain = "localhost"  # a page finds its server by name
        self.controller()
        self.assertEqual("", self.follow(times=2))
        self.assertEqual({"replicas": 2, "defaultCertificate": {"name": "apps-certificate"}}, self.spec())
        self.assertEqual(1, len(self.writes()))
        self.router.pair = self.of_openshift
        self.assertIn("localhost shows another certificate than the declared one", self.follow(0))

    def test_by_hand_refused(self):
        self.name = self.domain = "localhost"
        self.controller()
        self.assertIn("The certificate does not fit its key.", self.follow(key="alone"))
        self.name = "*." + DOMAIN
        self.assertIn("The certificate is no good for", self.follow())
        self.name = "localhost"
        self.trusts(pathlib.Path(self.of_openshift[1]).read_text())
        self.assertIn("The certificate is no good for", self.follow())
        self.trusts(self.trust)
        self.controller(defaultCertificate={"name": "company"})
        self.assertIn("already has the certificate company", self.follow())
        self.assertEqual([], self.writes())
        self.controller()
        self.api.before = lambda: self.controller(defaultCertificate={"name": "company"})  # between the look and the write
        self.assertIn("already has the certificate company", self.follow())
        self.assertEqual({"name": "company"}, self.spec()["defaultCertificate"])
        for self.stuck, self.seen in ((1, 4), (0, 3)):
            self.controller()
            self.assertIn("Not every pod of the controller has the certificate yet.", self.follow(0))


if __name__ == "__main__":
    unittest.main()
