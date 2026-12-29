"""The identity of the central part, on a pair of hubs.

Proves: CLUSTER-ADDONS-51, CLUSTER-ADDONS-52, ADDONS-44 (acs-central), RUNBOOK-7, RUNBOOK-14, RUNBOOK-40.
"""

import base64
import copy
import json
import pathlib
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "extensions/openshift/tests"))
import fake_api  # noqa: E402
from support import Server, certificate  # noqa: E402

from bootwright import kube  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/share-identity.py")
UNIT, SPACE = "AddonBinding/security-center on ClusterGroup/hubs", main.SPACE
KINDS = {main.CENTRAL: [("centrals", "Central", True)]}
GROUP = {"spec": {"clusterRefs": ["east", "west"], "primaryRef": "east"}}
LOGIN = {"username": "admin", "password": "example-password"}
OLD, NEW = "old", "new"
MARK = {"bootwright.io/owner": kube.owner("0123456789abcdef/" + UNIT)}


def identity(authority=OLD, second=None, leaf="1"):
    parts = {"ca.pem": "authority " + authority, "ca-key.pem": "key of " + authority, "jwt-key.pem": "key for logins", "cert.pem": "leaf " + leaf}
    if second:
        parts.update({"ca-secondary.pem": "authority " + second, "ca-secondary-key.pem": "key of " + second})
    return {name: base64.b64encode(value.encode()).decode() for name, value in parts.items()}


def shared(found):
    return {name: value for name, value in found.items() if name != "cert.pem"}


class Hub(fake_api.Api):
    def identity(self, data, **labels):
        return self.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": main.NAME, "namespace": SPACE, "labels": labels}, "data": data})

    def central(self, host="central.example.test", name="stackrox-central-services", **labels):
        """After the hand-over, nothing on the object says that it is from Bootwright."""
        return self.put({"apiVersion": main.CENTRAL, "kind": "Central", "metadata": {"name": name, "namespace": SPACE, "labels": labels},
                         "spec": {"central": {"exposure": {"route": {"enabled": True, "host": host}}}}})

    def data(self):
        return (self.find("v1", "Secret", main.NAME, SPACE) or {}).get("data")


class Identity(unittest.TestCase):
    def setUp(self):
        folders = [tempfile.TemporaryDirectory() for _ in range(3)]
        for folder in folders:
            self.addCleanup(folder.cleanup)
        self.east, self.west = (Hub(one.name, *certificate(one.name), copy.deepcopy(KINDS)) for one in folders[:2])
        for hub in (self.east, self.west):
            self.addCleanup(hub.server.stop)
        self.hubs, self.group = {"east": self.east, "west": self.west}, copy.deepcopy(GROUP)
        self.status, self.asked = 200, []
        key, cert = certificate(folders[2].name)
        self.trust = pathlib.Path(cert).read_text()
        self.center = Server(self.answer, key, cert)
        self.addCleanup(self.center.stop)
        self.host = "localhost:%d" % self.center.server_address[1]

    def built(self, data, hub=None):
        """The central part that we built, whose operator made the Secret."""
        (hub or self.east).identity(data)
        (hub or self.east).central(self.host)

    def answer(self, handler, method, path, body):
        self.asked.append((method, path, handler.headers["Authorization"]))
        return self.status, {"Content-Type": "application/json"}, b"{}"

    def call(self, operation, when="after", limit=0, target="ClusterGroup/hubs"):
        logins = {"KubernetesCluster/" + name: {"kubeconfig": hub.kubeconfig} for name, hub in self.hubs.items()}
        return FakeCall(operation, UNIT, limit=limit, tools={"kubectl": fake_api.REAL}, objects={"ClusterGroup/hubs": self.group},
                        secrets={"adminLogin": LOGIN, "trustBundle": {"ca.crt": self.trust}},
                        inputs={"target": target, "clusters": logins, "config": {"when": when},
                                "values": {"host": self.host}})

    def run_it(self, operation="program", **more):
        call = self.call(operation, **more)
        found = getattr(main, operation)(call)
        said = json.dumps([call.steps, call.notes])
        self.assertNotIn("key of", said)
        self.assertNotIn(identity()["ca-key.pem"], said)
        return found

    def fails(self, code, text, **more):
        with self.assertRaises(Failure) as raised:
            self.run_it(**more)
        self.assertEqual(code, raised.exception.code)
        self.assertIn(text, raised.exception.message)
        self.assertNotIn(identity()["ca-key.pem"], raised.exception.message + raised.exception.detail)

    def book(self, when="after", limit=60):
        usual, main.LIMIT = main.LIMIT, limit
        self.addCleanup(setattr, main, "LIMIT", usual)
        book = Runbook(visible=("target",))  # the owner mark names it too
        logins = {name: {"kubeconfig": pathlib.Path(hub.kubeconfig).read_text()} for name, hub in self.hubs.items()}
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, UNIT, objects={"ClusterGroup/hubs": self.group},
                     secrets={"adminLogin": LOGIN, "trustBundle": {"ca.crt": self.trust}, **logins},
                     inputs={"target": "ClusterGroup/hubs", "config": {"when": when},
                             "values": {"host": self.host},
                             "clusters": {"KubernetesCluster/" + name: {"kubeconfig": "${%s_FILE}" % name.upper()} for name in self.hubs}})
        return book

    def follow(self, *says, **more):
        """Pastes the page twice. `says` are the words of the block that ends it."""
        book = self.book(**more)
        failed = book.follow(times=1 if says else 2)
        printed = "".join(text for _, text in book.printed)
        for one in ("key of", "example-password", *identity().values()):
            self.assertNotIn(one, printed)
        self.assertEqual(len(says) > 0, len(failed) > 0, printed)
        for one in says:
            self.assertIn(one, failed[0][1])
        return book

    def test_by_hand(self):
        self.built(identity())
        self.follow()
        self.assertEqual(shared(identity()), self.west.data())
        self.adopted(self.west)
        self.assertEqual("present", self.run_it("read").name)
        for renewed in (identity(OLD, NEW), identity(NEW, OLD)):
            self.east.identity(renewed)
            self.follow()
            self.assertEqual(shared(renewed), self.west.data())
        self.run_it("remove", limit=60)  # it has our mark
        self.assertIsNone(self.west.data())

    def test_by_hand_before_the_build(self):
        self.follow(when="before")
        self.assertIsNone(self.east.data())
        self.west.identity(identity())
        self.follow(when="before")
        self.assertEqual(shared(identity()), self.east.data())
        self.adopted(self.east)
        self.east.identity(identity(NEW))
        self.follow(when="before")
        self.assertEqual(identity(NEW), self.east.data())

    def adopted(self, hub):
        """The operator only takes over a Secret that says this."""
        self.assertEqual("operator", hub.find("v1", "Secret", main.NAME, SPACE)["metadata"]["labels"]["app.stackrox.io/managed-by"])

    def test_by_hand_a_hub_refuses_it(self):
        self.east.identity(identity())
        self.west.broken = [("PATCH", self.west.status(403, "Forbidden", "no data: %s" % identity()["ca-key.pem"]))]
        self.follow("The hub did not take the identity")

    def test_by_hand_what_others_have_stays(self):
        self.east.identity(identity())
        theirs = dict(identity(), **{"jwt-key.pem": identity(NEW)["ca.pem"]})  # the same authority, and no mark of ours
        self.west.identity(theirs)
        self.follow("of somebody else")
        self.assertEqual(theirs, self.west.data())
        self.east.drop(self.east.find("v1", "Secret", main.NAME, SPACE))
        self.west.central()
        self.follow("runs a central part, and nothing says that it is from here", when="before")
        self.assertIsNone(self.east.data())

    def test_by_hand_it_stops(self):
        self.follow("has not made the identity yet")
        self.east.identity(identity())
        self.west.identity(identity("of somebody else"))
        self.follow("another authority")
        self.assertEqual(identity("of somebody else"), self.west.data())
        self.west.identity(identity(OLD, NEW))
        self.west.central()
        self.follow()
        self.assertEqual(identity(OLD, NEW), self.west.data())
        self.status = 401
        self.follow("refuses the login")

    def test_the_page_is_clean(self):
        for when in ("before", "after"):
            self.book(when).check_shell(self)

    def test_the_other_hub_gets_it(self):
        self.built(identity())
        self.assertEqual("partial", self.run_it("read").name)
        self.run_it()
        self.assertEqual(shared(identity()), self.west.data())
        self.adopted(self.west)
        self.assertEqual("present", self.run_it("read").name)
        self.assertEqual([("GET", "/v1/auth/status", "Basic " + base64.b64encode(b"admin:example-password").decode())], self.asked)

    def test_a_renewed_leaf_changes_nothing(self):
        self.east.identity(identity())
        self.run_it()
        before = copy.deepcopy(self.west.objects)
        self.east.identity(identity(leaf="2"))
        self.run_it()
        self.assertEqual(before, self.west.objects)

    def test_a_new_authority_of_the_operator_follows(self):
        self.east.identity(identity())
        self.run_it()
        for renewed in (identity(OLD, NEW), identity(NEW, OLD), identity(NEW)):
            self.east.identity(renewed)
            self.run_it()
            self.assertEqual(shared(renewed), self.west.data())

    def test_another_authority_stays(self):
        self.east.identity(identity())
        self.west.identity(identity("of somebody else"))
        before = copy.deepcopy(self.west.objects)
        self.fails("safety.foreign", "west has another authority", limit=60)
        self.assertEqual(before, self.west.objects)

    def test_a_hub_with_a_central_part_keeps_its_own_secret(self):
        self.built(identity(OLD, NEW))
        self.west.identity(identity())
        self.west.central()
        self.run_it()
        self.assertEqual(identity(), self.west.data())
        self.assertEqual("present", self.run_it("read").name)

    def test_the_central_part_of_others_gives_nothing(self):
        self.west.identity(identity("of somebody else"))
        self.west.central()
        self.fails("safety.foreign", "west runs a central part in stackrox, and nothing says that it is from here", when="before", limit=60)
        self.assertIsNone(self.east.data())

    def test_our_own_central_part_gives_it(self):
        # Its operator made the Secret, so this has no mark. The other hub is new, and now gets the central part.
        for central in (lambda: self.west.central(self.host), lambda: self.west.central(**MARK)):
            for take in (self.run_it, self.follow):
                self.west.identity(identity())
                central()
                take(when="before")
                self.assertEqual(shared(identity()), self.east.data())
                self.east.drop(self.east.find("v1", "Secret", main.NAME, SPACE))

    def test_a_copy_with_the_same_authority_and_no_mark_stays(self):
        self.east.identity(identity())
        theirs = dict(identity(), **{"jwt-key.pem": identity(NEW)["ca.pem"]})
        self.west.identity(theirs)
        self.fails("safety.foreign", "", limit=60)
        self.assertEqual(theirs, self.west.data())

    def test_it_waits_for_the_operator(self):
        self.fails("addons.not-ready", "the operator has not made Secret/central-tls yet")
        found = identity()
        del found["jwt-key.pem"]
        self.built(found)
        self.fails("addons.not-ready", "is not complete")
        self.assertIsNone(self.west.data())
        self.assertEqual("partial", self.run_it("read").name)
        self.west.identity(identity())
        for take in (self.run_it, self.follow):  # it is there, so the operator looks after it
            take(when="before")
            self.assertEqual(found, self.east.data())

    def test_a_rebuilt_primary_takes_it_back(self):
        self.west.identity(identity())
        self.run_it(when="before")
        self.assertEqual(shared(identity()), self.east.data())
        self.assertEqual([], self.asked)

    def test_before_the_build_the_own_one_counts(self):
        self.run_it(when="before")
        self.assertIsNone(self.east.data())
        self.east.identity(identity(NEW))
        self.west.identity(identity(OLD))
        self.run_it(when="before")
        self.assertEqual(identity(NEW), self.east.data())

    def test_a_lost_hub_is_left_out(self):
        self.group["spec"]["primaryRef"] = "west"
        del self.hubs["east"]
        self.built(identity(), self.west)
        self.run_it()
        self.assertEqual("present", self.run_it("read").name)

    def test_one_cluster_alone(self):
        del self.hubs["west"]
        self.east.identity(identity())
        self.run_it(target="KubernetesCluster/east")

    def test_the_login_and_the_certificate_count(self):
        self.east.identity(identity())
        self.status = 503
        self.fails("addons.not-ready", "status 503")
        self.status = 401
        self.fails("build.failed", "the login is refused", limit=60)
        self.trust = pathlib.Path(certificate(tempfile.mkdtemp(dir=self.enterContext(tempfile.TemporaryDirectory())), "other")[1]).read_text()
        self.fails("trust.tls-verification-failed", "cannot be trusted", limit=60)
        self.assertIsNone(self.west.data())

    def test_only_the_copy_goes(self):
        self.built(identity())
        self.run_it()
        self.run_it("remove", limit=60)
        self.assertIsNone(self.west.data())
        self.assertIsNotNone(self.east.data())
        self.east.drop(self.east.find(main.CENTRAL, "Central", "stackrox-central-services", SPACE))
        self.run_it("remove", when="before", limit=60)
        self.assertIsNotNone(self.east.data())  # somebody else wrote it, so it is not in the way
        for when in ("after", "before"):
            self.assertEqual("absent", self.run_it("read", when=when).name)

    def test_nothing_is_left_after_a_try_that_was_cut(self):
        self.west.identity(identity(), **MARK)
        self.run_it(when="before")
        for when in ("after", "before"):
            self.assertEqual("present", self.run_it("read", when=when).name)
        for when in ("after", "before"):
            self.run_it("remove", when=when, limit=60)
        self.assertEqual((None, None), (self.east.data(), self.west.data()))
        for when in ("after", "before"):
            self.assertEqual("absent", self.run_it("read", when=when).name)

    def test_a_copy_in_use_and_one_of_others_stay(self):
        self.east.identity(identity())
        self.run_it()
        self.west.central()
        self.run_it("remove")
        self.assertIsNotNone(self.west.data())
        self.west.drop(self.west.find(main.CENTRAL, "Central", "stackrox-central-services", SPACE))
        self.west.identity(identity())
        self.run_it("remove")
        self.assertIsNotNone(self.west.data())


if __name__ == "__main__":
    unittest.main()
