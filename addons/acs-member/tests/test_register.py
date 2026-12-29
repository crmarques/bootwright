"""The registration of a cluster, with a central part that answers like the real one.

Proves: CLUSTER-ADDONS-53, CLUSTER-ADDONS-54, CLUSTER-ADDONS-55, CLUSTER-ADDONS-56, CLUSTER-ADDONS-57, ADDONS-44 (acs-member),
RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import base64
import copy
import json
import pathlib
import subprocess
import sys
import tempfile
import unittest
import unittest.mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "extensions/openshift/tests"))
import fake_api  # noqa: E402
from support import Server, certificate  # noqa: E402

from bootwright import kube  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/register.py")
UNIT, SPACE = "AddonBinding/security-members on KubernetesCluster/shop", main.SPACE
KINDS = {main.KIND: [("securedclusters", "SecuredCluster", True)], "apps/v1": [("deployments", "Deployment", True)], "v1": [("pods", "Pod", True)]}
LOGIN = {"username": "admin", "password": "example-password"}
OURS = {"bootwright.io/owner": kube.owner("0123456789abcdef/" + UNIT)}
SECRET = "the-only-secret-of-ticket-"


def coded(text):
    return base64.b64encode(text.encode()).decode()


class Center:
    """The central part: what it knows, and what its source says about a cluster that registers."""

    def __init__(self, folder):
        key, cert = certificate(folder)
        self.trust, self.clusters, self.tickets, self.status, self.asked = pathlib.Path(cert).read_text(), {}, [], 200, []
        self.server, self.number, self.loses = Server(self.answer, key, cert), 0, False
        self.minute, self.alive = 0, True  # whether the sensors still talk

    def answer(self, handler, method, path, body):
        if handler.headers["Authorization"] != "Basic " + coded("admin:example-password"):
            return 401, {}, b"{}"
        if self.status != 200:
            return self.status, {}, b"{}"
        self.asked.append((method, path))
        if (method, path) == ("GET", "/v1/clusters"):
            for one in self.clusters.values():
                if self.alive and "healthStatus" in one:
                    self.minute += 1
                    one["healthStatus"]["lastContact"] = "2026-12-29T%02d:%02d:00Z" % divmod(self.minute, 60)
            return 200, {}, json.dumps({"clusters": list(self.clusters.values())}).encode()
        if method == "DELETE":  # an id that it does not know is an error of its own there
            known = self.clusters.pop(path.rpartition("/")[2], None)
            return (500 if not known else 504 if self.loses else 200), {}, b"{}"
        if (method, path) == ("POST", "/v1/cluster-init/crs-extended"):
            asked = json.loads(body)
            if asked["name"] in [one["name"] for one in self.tickets]:
                return 409, {}, b"{}"
            self.tickets.append(asked)
            text = "# A comment of the vendor.\napiVersion: v1\ndata:\n  crs: %s\nkind: Secret\nmetadata:\n  name: %s\n" % (
                coded(SECRET + str(len(self.tickets))), main.TICKET)
            return 200, {}, json.dumps({"meta": {"name": asked["name"]}, "crs": coded(text)}).encode()
        return 404, {}, b"{}"

    def registers(self, name, ticket, uid):
        """What it does when a sensor comes with a ticket. It gives the id of the entry."""
        assert ticket == SECRET + str(len(self.tickets)), "only the last ticket counts here"
        known = next((one for one in self.clusters.values() if one["name"] == name), None)
        if known and known["healthStatus"].get("lastContact"):
            raise AssertionError("the cluster was heard before, so its ticket is refused")
        if not known:
            self.number += 1
            known = self.clusters["id-%d" % self.number] = {"id": "id-%d" % self.number, "name": name}
        self.hears(known, uid)
        return known["id"]

    def hears(self, entry, uid, state="HEALTHY"):
        entry.update(healthStatus={"sensorHealthStatus": state, "lastContact": "2026-12-29T08:00:00Z"}, mostRecentSensorId={"systemNamespaceId": uid})


class Registration(unittest.TestCase):
    def setUp(self):
        folders = [tempfile.TemporaryDirectory() for _ in range(3)]
        for folder in folders:
            self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folders[2].name)
        self.shop = fake_api.Api(folders[0].name, *certificate(folders[0].name), copy.deepcopy(KINDS))
        self.addCleanup(self.shop.server.stop)
        self.center = Center(folders[1].name)
        self.addCleanup(self.center.server.stop)
        self.uid = self.shop.put({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "kube-system"}})["metadata"]["uid"]

    # What happens on the cluster.

    def secret(self, name):
        return self.shop.find("v1", "Secret", name, SPACE)

    def install(self, labels=None, **spec):
        """What the next step does. After the hand-over, nothing on the object says that it is from Bootwright."""
        self.shop.put({"apiVersion": main.KIND, "kind": "SecuredCluster", "metadata": {"name": main.SENSORS, "namespace": SPACE, "labels": labels or {}},
                       "spec": dict({"clusterName": "shop", "centralEndpoint": self.center.server.name + ":443"}, **spec)})
        self.pod()

    def pod(self):
        self.shop.put({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "sensor-1", "namespace": SPACE, "labels": {"app": "sensor"}}})

    def sensor(self):
        """The start of a sensor. With a certificate it only connects."""
        if not self.secret(main.CERTIFICATE):
            ticket = base64.b64decode(self.secret(main.TICKET)["data"]["crs"]).decode()
            self.certified(self.center.registers("shop", ticket, self.uid))
        self.pod()

    def certified(self, name):
        made = subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-keyout", "/dev/null",
                               "-days", "2", "-subj", "/OU=SENSOR_SERVICE/CN=SENSOR_SERVICE: " + name], check=True, capture_output=True, text=True).stdout
        for part in ("sensor", "collector"):
            self.shop.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "tls-cert-" + part, "namespace": SPACE}, "data": {"cert.pem": coded(made)}})

    # The two ways to the same.

    def inputs(self, when, kubeconfig):
        return {"target": "KubernetesCluster/shop", "values": {"host": self.center.server.name}, "objects": {"center": "ClusterGroup/hubs"},
                "config": {"when": when}, "cluster": {"kubeconfig": kubeconfig}}

    def run_it(self, operation="program", when="before", limit=60):
        call = FakeCall(operation, UNIT, limit=limit, tools={"kubectl": fake_api.REAL}, inputs=self.inputs(when, self.shop.kubeconfig),
                        secrets={"adminLogin": LOGIN, "trustBundle": {"ca.crt": self.center.trust}})
        found = getattr(main, operation)(call)
        for one in (SECRET, coded(SECRET)[:20]):
            self.assertNotIn(one, json.dumps([call.steps, call.notes]))
        return found

    def follow(self, when="before", limit=60, times=1):
        usual = dict(main.LIMITS)
        self.addCleanup(main.LIMITS.update, usual)
        main.LIMITS[when] = limit
        book = Runbook(visible=("target",))  # the owner mark names it too
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, UNIT, inputs=self.inputs(when, "${SHOP_FILE}"),
                     secrets={"adminLogin": LOGIN, "trustBundle": {"ca.crt": self.center.trust}, "shop": {"kubeconfig": pathlib.Path(self.shop.kubeconfig).read_text()}})
        failed = book.follow(times=times)
        printed = "".join(text for _, text in book.printed)
        for one in (SECRET, coded(SECRET)[:20], "example-password"):
            self.assertNotIn(one, printed)
        main.LIMITS.update(usual)
        return failed[0][1] if failed else ""

    def both(self, act):
        """The same by the program, and by hand on a new cluster."""
        def by_hand():
            self.assertEqual("", self.follow())
        for register in (self.run_it, by_hand):
            with self.subTest(register.__name__):
                act(register)
            self.setUp()

    def fails(self, code, text, by_hand, **more):
        with self.assertRaises(Failure) as raised:
            self.run_it(limit=1, **more)
        self.assertEqual(code, raised.exception.code, raised.exception.message)
        self.assertIn(text, raised.exception.message)
        self.assertIn(by_hand, self.follow(limit=1, **more))

    def states(self):
        return self.run_it("read").name, self.run_it("read", "after").name

    def test_a_cluster_joins_and_leaves(self):
        def act(register):
            self.assertEqual(("absent", "absent"), self.states())
            register()
            self.assertEqual(["3600s", 1], [self.center.tickets[0]["validFor"], self.center.tickets[0]["maxRegistrations"]])
            self.assertEqual(OURS, {name: value for name, value in self.secret(main.TICKET)["metadata"]["labels"].items() if name in OURS})
            self.install()
            self.sensor()
            self.assertEqual(("present", "present"), self.states())
            self.run_it(when="after")
            self.assertEqual("", self.follow("after", times=2))
            self.run_it("remove", "after")
            self.assertEqual(["id-1"], list(self.center.clusters))
            self.shop.drop(self.shop.find(main.KIND, "SecuredCluster", main.SENSORS, SPACE))
            for part in ("sensor", "collector"):  # they belong to the sensor
                self.shop.drop(self.secret("tls-cert-" + part))
            self.run_it("remove")
            self.assertEqual({}, self.center.clusters)
            self.assertEqual([], [one for one in self.shop.objects.values() if one["kind"] == "Secret"])
            self.assertEqual(("absent", "absent"), self.states())
        self.both(act)

    def test_a_known_cluster_keeps_its_registration(self):
        def act(register):
            register()
            self.install()
            self.sensor()
            before = copy.deepcopy(self.shop.objects)
            register()
            self.assertEqual((1, before), (len(self.center.tickets), self.shop.objects))
        self.both(act)

    def test_an_empty_central_part_gets_it_again(self):
        def act(register):
            register()
            self.install()
            self.sensor()
            self.shop.put({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "collector-1", "namespace": SPACE, "labels": {"app": "collector"}}})
            self.center.clusters.clear()
            register()
            self.assertIsNone(self.secret(main.CERTIFICATE))
            self.assertIsNone(self.shop.find("v1", "Pod", "sensor-1", SPACE))
            self.assertIsNotNone(self.shop.find("v1", "Pod", "collector-1", SPACE))
            self.sensor()
            self.run_it(when="after")
            self.assertEqual(["id-2"], list(self.center.clusters))
        self.both(act)

    def test_an_entry_that_the_sensor_does_not_know(self):
        # An older backup came back, or the cluster lost the certificate of the sensor.
        for lost in (False, True):
            def act(register):
                register()
                self.install()
                self.sensor()
                if lost:
                    self.shop.drop(self.secret(main.CERTIFICATE))
                else:
                    self.certified("id-9")
                register()
                self.assertEqual({}, self.center.clusters)
                self.sensor()
                self.run_it(when="after")
            self.both(act)

    def test_an_interrupted_registration(self):
        def act(register):
            register()
            register()  # the sensor never came
            self.assertEqual(2, len(self.center.tickets))
            self.sensor()
            self.run_it(when="after")
        self.both(act)

    def test_a_lost_registration_secret(self):
        # The operator wants to see it at each look. Nothing else changes.
        def act(register):
            register()
            self.install()
            self.sensor()
            before = copy.deepcopy(self.shop.objects)
            self.shop.drop(self.secret(main.TICKET))
            self.assertEqual("partial", self.run_it("read").name)
            register()
            self.assertEqual("present", self.run_it("read").name)
            self.assertEqual((before.keys(), ["id-1"]), (self.shop.objects.keys(), list(self.center.clusters)))
            self.assertEqual("uid", self.secret(main.CERTIFICATE)["metadata"]["uid"][:3])
        self.both(act)

    def test_the_answer_to_a_removal_gets_lost(self):
        self.run_it()
        self.install()
        self.sensor()
        self.center.loses = True
        self.run_it("remove")
        self.assertEqual(({}, None), (self.center.clusters, self.secret(main.TICKET)))

    def test_a_central_part_that_is_away_proves_nothing(self):
        # Without anything on the cluster, no sensor ran here. So a try with a wrong address is not in the way of the next one.
        self.center.status = 503
        self.assertEqual(("absent", "absent"), self.states())
        self.install(clusterName="of-others")
        self.assertEqual(("foreign", "foreign"), self.states())
        self.install()
        self.assertEqual(("unknown", "unknown"), self.states())
        self.shop.drop(self.shop.find(main.KIND, "SecuredCluster", main.SENSORS, SPACE))
        self.center.status = 200
        self.run_it()
        self.center.status = 503
        self.assertEqual(("unknown", "unknown"), self.states())

    def test_the_address_was_corrected(self):
        def act(register):
            register()
            self.install(OURS, centralEndpoint="wrong.example.test:443")
            register()
            self.assertEqual("present", self.run_it("read").name)
        self.both(act)

    def test_the_health_of_a_backup_proves_nothing(self):
        self.run_it()
        self.install()
        self.sensor()
        self.center.alive = False
        self.fails("addons.not-ready", "no news from the sensor", "no news from the sensor", when="after")

    def test_a_cluster_that_refuses_the_secret(self):
        refused = self.shop.status(403, "Forbidden", "no crs: %s" % coded(SECRET))
        self.shop.broken = [("PATCH", refused)]
        self.assertIn("did not get the secret for its registration", self.follow())
        self.assertIsNone(self.secret(main.TICKET))

    def test_the_removal_leaves_what_others_have(self):
        self.shop.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": main.TICKET, "namespace": SPACE}, "data": {}})
        before = copy.deepcopy(self.shop.objects)
        self.run_it("remove")
        self.assertEqual(before, self.shop.objects)

    def test_another_cluster_with_this_name_stays(self):
        self.center.clusters["id-7"] = {"id": "id-7", "name": "shop"}
        self.center.hears(self.center.clusters["id-7"], "another-cluster")
        self.center.alive = False
        before = copy.deepcopy((self.center.clusters, self.shop.objects))
        self.fails("safety.foreign", "another cluster with the name `shop`", "another cluster with this name")
        self.assertEqual("foreign", self.run_it("read").name)
        self.run_it("remove")
        self.assertEqual(before, (self.center.clusters, self.shop.objects))
        self.assertEqual([], self.center.tickets)

    def test_sensors_of_others_stay(self):
        others = (lambda: self.install(centralEndpoint="central.example.test:443"),
                  lambda: self.install(clusterName="of-others"),
                  lambda: self.shop.put({"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "sensor", "namespace": SPACE}}),
                  lambda: self.shop.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": main.TICKET, "namespace": SPACE}, "data": {}}))
        for number, put in enumerate(others):
            with self.subTest(number):
                put()
                before = copy.deepcopy(self.shop.objects)
                self.fails("safety.foreign", "Somebody else installed sensors", "Somebody else installed sensors")
                self.assertEqual("foreign", self.run_it("read").name)
                self.assertEqual((before, []), (self.shop.objects, self.center.tickets))
            self.setUp()

    def test_only_a_healthy_sensor_of_this_cluster_counts(self):
        self.fails("addons.not-ready", "does not know this cluster yet", "not there yet", when="after")
        self.run_it()
        self.install()
        self.sensor()
        entry = self.center.clusters["id-1"]
        self.center.hears(entry, self.uid, "UNHEALTHY")
        self.fails("addons.not-ready", "the sensor is UNHEALTHY", "the sensor is UNHEALTHY", when="after")
        self.assertEqual("partial", self.run_it("read", "after").name)
        self.center.hears(entry, "another-cluster")
        self.fails("addons.not-ready", "hears the sensor of another cluster", "hears the sensor of another cluster", when="after")

    def test_the_removal_needs_the_central_part(self):
        self.run_it()
        self.install()
        self.sensor()
        before = copy.deepcopy(self.shop.objects)
        self.center.status = 503
        for when in ("after", "before"):
            with self.assertRaises(Failure) as raised:
                self.run_it("remove", when, limit=1)
            self.assertEqual("addons.not-ready", raised.exception.code)
        self.assertEqual(before, self.shop.objects)

    def test_a_refused_login_ends_the_wait(self):
        self.center.status = 401
        with self.assertRaises(Failure) as raised:
            self.run_it()
        self.assertIn("the login is refused", raised.exception.message)

    def test_an_unknown_form_of_the_secret(self):
        with unittest.mock.patch.object(main, "FIELD", main.re.compile("never")):
            with self.assertRaises(Failure) as raised:
                self.run_it()
        self.assertEqual("build.failed", raised.exception.code)
        self.assertIsNone(self.secret(main.TICKET))

    def test_the_page_is_clean(self):
        for when in ("before", "after"):
            book = Runbook(visible=("target",))
            book.ask(main.runbook, "program", UNIT, inputs=self.inputs(when, "${SHOP_FILE}"),
                     secrets={"adminLogin": LOGIN, "trustBundle": {"ca.crt": self.center.trust}, "shop": {"kubeconfig": "x"}})
            book.check_shell(self)


if __name__ == "__main__":
    unittest.main()
