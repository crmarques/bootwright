"""Joining a cluster to a hub: by the program, and by a person with the real `kubectl`.

Proves: CLUSTER-ADDONS-45, CLUSTER-ADDONS-46, CLUSTER-ADDONS-47, CLUSTER-ADDONS-48, CLUSTER-ADDONS-49, ADDONS-37, ADDONS-44 (acm-member),
RUNBOOK-7, RUNBOOK-14, RUNBOOK-40, RUNBOOK-43.
"""

import base64
import contextlib
import copy
import io
import json
import pathlib
import re
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "extensions/openshift/tests"))
import fake_api  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import kube, testing  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, program  # noqa: E402

main = program(HERE.parent / "programs/join.py")
UNIT, MEMBER, SECRET = "AddonBinding/fleet on KubernetesCluster/shop", "KubernetesCluster/shop", "example-token-of-the-hub"
# The words of the vendor. They stand here again, so that a wrong one in the program does not go unseen.
HUB, AGENT, WORK = ("%s.open-cluster-management.io/v1" % group for group in ("cluster", "operator", "work"))
SPACE, CRD = "open-cluster-management-agent", "klusterlets.operator.open-cluster-management.io"
BOOTSTRAP, LOGIN = "bootstrap-hub-kubeconfig", "hub-kubeconfig-secret"
KINDS = {HUB: [("managedclusters", "ManagedCluster", False)], WORK: [("manifestworks", "ManifestWork", True)],
         AGENT: [("klusterlets", "Klusterlet", False)]}
EAST, WEST, OTHER = ("https://api.%s.example.test:6443" % name for name in ("east", "west", "other"))
GROUP = {"spec": {"clusterRefs": ["east", "west"], "primaryRef": "east"}}
GOING = {"deletionTimestamp": "2030-01-01T00:00:00Z", "finalizers": ["example.test/cleanup"]}


def coded(text):
    return base64.b64encode(text.encode()).decode()


def login(server):
    return "apiVersion: v1\nclusters:\n- cluster:\n    server: %s\n  name: hub\nusers:\n- name: agent\n  user:\n    token: %s\n" % (server, SECRET)


def secret(name, server):
    return {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": name, "namespace": SPACE}, "data": {"kubeconfig": coded(login(server))}}


def klusterlet(name="shop", space=SPACE):
    return {"apiVersion": AGENT, "kind": "Klusterlet", "metadata": {"name": "klusterlet"}, "spec": {"clusterName": name, "namespace": space}}


def content(server):
    """What the hub makes for one cluster, in short."""
    objects = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": SPACE}}, secret(BOOTSTRAP, server), klusterlet()]
    return {"crds.yaml": coded(json.dumps({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "stands-for-the-crd", "namespace": "default"}})),
            "import.yaml": coded("\n---\n".join(json.dumps(one) for one in objects))}


class Side(fake_api.Api):
    """A cluster on which something follows when an object goes, whoever deletes it."""

    first = False  # whether what belongs to the object went before it

    def drop(self, one):
        super().drop(one)
        self.follow(one)

    def _answer(self, method, path, query, body, content):
        one = self.objects.get(path)
        found = super()._answer(method, path, query, body, content)
        if method == "DELETE" and one and path not in self.objects:
            self.first = json.loads(body)["propagationPolicy"] == "Foreground"
            self.follow(one)
        return found


class Hub(Side):
    """It makes the content as soon as it knows a cluster, and takes a cluster in as soon as the agent is there."""

    # `hasty`: the operator of the agent is gone before it is done with the agent (seen on a real hub).
    address, member, deaf, hasty = EAST, None, False, False
    lacks = "none"  # the condition that does not come
    then = None  # what happens as soon as it knows the cluster

    def put(self, one, **metadata):
        done = super().put(one, **metadata)
        if one["kind"] == "ManagedCluster":
            name = one["metadata"]["name"]
            super().put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": name + "-import", "namespace": name}, "data": content(self.address)})
            self.look()
            if self.then:
                self.then()
        return done

    def look(self):
        known, agent = self.find(HUB, "ManagedCluster", "shop"), self.member.agent()
        if known:
            asks = self.member.find("v1", "Secret", BOOTSTRAP, SPACE)
            there = agent and "deletionTimestamp" not in agent["metadata"] and not self.deaf and asks and asks["data"]["kubeconfig"] == coded(login(self.address))
            if there:
                self.member.put(secret(LOGIN, self.address))
            held = {"HubAcceptedManagedCluster": True, "ManagedClusterJoined": there, "ManagedClusterConditionAvailable": there}
            known["status"] = {"conditions": [
                {"type": one, "status": "True" if true and one != self.lacks else "Unknown", "message": "the agent is silent"} for one, true in held.items()]}

    def follow(self, one):
        """While the agent answers, the hub takes it away with the cluster."""
        agent = self.member.agent()
        if one["kind"] == "ManagedCluster" and agent and not self.deaf:
            if self.hasty:
                self.member.orphan()
            else:
                self.member.drop(agent)

    def works(self, name, **labels):
        return self.put({"apiVersion": WORK, "kind": "ManifestWork", "metadata": {"name": name, "namespace": "shop", "labels": labels}})

    def _answer(self, method, path, query, body, content):
        """The answer of the real hub while it still deletes the namespace of a cluster that left."""
        space = self.find("v1", "Namespace", "shop")
        if method == "PATCH" and "/managedclusters/" in path and space:
            self.objects.pop(self.path(space))
            return self.status(403, "Forbidden", 'admission webhook denied the request: cluster namespace "shop" is terminating')
        return super()._answer(method, path, query, body, content)


class Member(Side):
    hub, slow, back = None, False, None  # `back`: what the agent of the old hub writes back once, before it sees the new one

    def agent(self):
        return self.find(AGENT, "Klusterlet", "klusterlet")

    def crd(self, **metadata):
        return self.put({"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": {"name": CRD},
                         "status": {"conditions": [{"type": "Established", "status": "True"}]}}, **metadata)

    def orphan(self):
        """An agent that somebody deleted, and whose operator is gone. So its finalizer stays."""
        self.crd()
        super().put(klusterlet(), **GOING)
        space = self.find("v1", "Namespace", SPACE)
        if space:
            self.drop(space)

    def put(self, one, **metadata):
        """The API takes away an object that is deleted, as soon as its last finalizer goes."""
        if one["kind"] == "Klusterlet" and not self.find("apiextensions.k8s.io/v1", "CustomResourceDefinition", CRD):
            self.crd()
        done = super().put(one, **metadata)
        if done["metadata"].get("deletionTimestamp") and done["metadata"].get("finalizers") == []:
            self.drop(done)
        elif one["kind"] == "Klusterlet" and self.hub:
            if self.back:
                back, self.back = self.back, None
                self.put(back)
            self.hub.look()
        return done

    def follow(self, one):
        """The namespace of the agent goes after it with all that is in it, and takes some time."""
        space = self.find("v1", "Namespace", SPACE)
        if one["kind"] == "Klusterlet" and space and self.slow:
            space["metadata"]["deletionTimestamp"], space["status"] = "2030-01-01T00:00:00Z", {"phase": "Terminating"}
        elif one["kind"] == "Klusterlet" and space:
            self.drop(space)
        elif one["kind"] == "Namespace":
            for name in (BOOTSTRAP, LOGIN):
                if self.find("v1", "Secret", name, SPACE):
                    self.drop(self.find("v1", "Secret", name, SPACE))


class Join(unittest.TestCase):
    def setUp(self):
        self.east, self.west, self.shop = (self.cluster(one) for one in (Hub, Hub, Member))
        self.west.address = WEST
        self.east.member = self.west.member = self.shop
        self.shop.hub = self.east
        self.group, self.left_out, self.known_address = copy.deepcopy(GROUP), (), False
        often = mock.patch.object(kube, "EVERY", 0.2)
        often.start()
        self.addCleanup(often.stop)

    def cluster(self, kind):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        made = kind(folder.name, *certificate(folder.name), copy.deepcopy(KINDS))
        self.addCleanup(made.server.stop)
        return made

    def objects(self):
        facts = {"shop": "https://api.shop.example.test:6443", "east": EAST, "west": WEST}
        return {"ClusterGroup/hubs": self.group, **{"KubernetesCluster/" + name: {"spec": {}, "facts": {} if name in self.left_out and not self.known_address else {"apiURL": url}}
                                                    for name, url in facts.items()}}

    def inputs(self, path, target=MEMBER):
        return {"target": target, "values": {"labels": {"example.test/role": "workload-of-shop"}}, "objects": {"hub": "ClusterGroup/hubs"},
                "cluster": {"kubeconfig": path("shop")},
                "clusters": {"KubernetesCluster/" + name: {"kubeconfig": path(name)} for name in ("east", "west", "shop") if name not in self.left_out}}

    def run_(self, operation, limit=60, **more):
        """Runs one function of the program, and proves that nothing of the content of the hub is left anywhere."""
        call = FakeCall(operation, UNIT, inputs=self.inputs(lambda name: getattr(self, name).kubeconfig, **more), limit=limit,
                        objects=self.objects(), tools={"kubectl": fake_api.REAL})
        log, words = io.StringIO(), ""
        try:
            with contextlib.redirect_stderr(log):
                return getattr(main, operation)(call)
        except Failure as error:
            words = "%s %s" % (error.message, error.detail)
            raise
        finally:
            words += log.getvalue() + json.dumps([call.steps, call.notes, call.kept])
            words += "".join(one.read_text(errors="replace") for one in pathlib.Path(call._folder.name).rglob("*") if one.is_file())
            for held in (SECRET, coded(login(EAST)), content(EAST)["import.yaml"]):
                self.assertNotIn(held, words)

    def join(self):
        self.run_("program")

    def leave(self):
        self.run_("remove")

    def read(self):
        answer = self.run_("read")
        return answer.name, answer.reason

    def refused(self, code, operation="program", **more):
        with self.assertRaises(Failure) as raised:
            self.run_(operation, **more)
        self.assertEqual(code, raised.exception.code, raised.exception.message)
        return raised.exception.message

    def book(self, limit=60, **more):
        usual, main.LIMIT = main.LIMIT, limit
        self.addCleanup(setattr, main, "LIMIT", usual)
        book = testing.Runbook(visible=("target",))  # the owner mark names it too
        logins = {name: {"kubeconfig": pathlib.Path(getattr(self, name).kubeconfig).read_text()} for name in ("east", "west", "shop")}
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, UNIT, secrets=logins, objects=self.objects(), inputs=self.inputs(lambda name: "${%s_FILE}" % name.upper(), **more))
        return book

    def printed(self, limit=60):
        """What the page says when it does not come to its end. Only a test that wants the end of a wait gives a short limit: on
        a busy computer, a page needs its time until it stops by itself."""
        [(_, printed)] = self.book(limit).follow()
        self.assertNotIn(SECRET, printed)
        return printed

    def agent(self, server, login=LOGIN, **spec):
        """An agent that is there before, with the login of a hub. No hub hears of it."""
        hub, self.shop.hub = self.shop.hub, None
        self.shop.put({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": SPACE}, "status": {"phase": "Active"}})
        self.shop.put(klusterlet(**spec))
        self.shop.put(secret(login, server))
        self.shop.hub = hub

    def both(self, act):
        """The same by the program, then by hand on new clusters."""
        act(self.join)
        self.setUp()
        act(lambda: self.assertEqual([], self.book().follow(times=2)))

    def untouched(self, act):
        before = self.east.count, self.shop.count, json.dumps(self.shop.objects)
        act()
        self.assertEqual(before, (self.east.count, self.shop.count, json.dumps(self.shop.objects)))

    # --- The usual way ---

    def test_join_and_leave(self):
        def act(join):
            self.assertEqual(("absent", ""), self.read())
            join()
            self.assertEqual(("present", ""), self.read())
            known = self.east.find(HUB, "ManagedCluster", "shop")
            mark = {kube.OWNER: kube.owner("0123456789abcdef/" + UNIT)}
            self.assertEqual({"cloud": "auto-detect", "vendor": "auto-detect", "example.test/role": "workload-of-shop", **mark}, known["metadata"]["labels"])
            # Without this, the hub turns no policy and no application on for the cluster.
            self.assertEqual({"agent.open-cluster-management.io/create-with-default-klusterletaddonconfig": "true"}, known["metadata"]["annotations"])
            self.assertIsNone(self.west.find(HUB, "ManagedCluster", "shop"))
            # The hub never gets a login of the cluster.
            held = json.dumps(self.east.objects)
            for one in (self.shop.server.url, coded(self.shop.server.url), coded(pathlib.Path(self.shop.kubeconfig).read_text())):
                self.assertNotIn(one, held)
            self.leave()
            self.assertEqual(("absent", ""), self.read())
            self.assertFalse(self.east.first, "the hub must take its orders to the agent away itself")
            self.leave()
        self.both(act)

    def test_what_is_there_stays(self):
        self.join()
        self.east.find(HUB, "ManagedCluster", "shop")["metadata"]["labels"]["cloud"] = "BareMetal"
        self.untouched(self.join)
        self.shop.drop(self.shop.agent())  # also when the join was cut and starts again
        self.join()
        self.assertEqual("BareMetal", self.east.find(HUB, "ManagedCluster", "shop")["metadata"]["labels"]["cloud"])

    def test_a_hub_joins_no_hub(self):
        target = "KubernetesCluster/west"
        self.assertIn("is a hub of this group", self.refused("input.invalid", target=target))
        with self.assertRaises(Failure) as raised:
            self.book(target=target)
        self.assertEqual("input.invalid", raised.exception.code)
        self.assertEqual("absent", self.run_("read", target=target).name)
        self.run_("remove", target=target)
        self.assertEqual(0, self.east.count)
        # It joined before somebody made it a hub: its removal is not forgotten.
        self.join()
        self.group["spec"]["clusterRefs"].append("shop")
        self.refused("input.invalid")
        self.assertEqual(("present", ""), self.read())
        self.leave()
        self.assertEqual((None, None), (self.east.find(HUB, "ManagedCluster", "shop"), self.shop.agent()))
        self.assertEqual(("absent", ""), self.read())

    def test_the_page(self):
        self.book().check_shell(self)
        minutes = re.search(r"path: join.py\n      timeout: (\d+)m", (HERE.parent / "addon.yaml").read_text())[1]
        self.assertEqual(int(minutes) * 60, main.LIMIT if main.LIMIT != 60 else 1800)

    # --- When it is done ---

    def test_it_waits_for_each_state(self):
        for lacks in ("HubAcceptedManagedCluster", "ManagedClusterJoined", "ManagedClusterConditionAvailable"):
            self.setUp()
            self.east.lacks = lacks
            self.assertIn(lacks + " is Unknown: the agent is silent", self.refused("addons.not-ready", limit=10))
            self.assertIn(lacks + " is not true yet", self.printed(1))
            self.assertEqual("partial", self.read()[0])

    def test_a_hub_that_was_off_shows_what_was_true_before(self):
        def act(join):
            self.join()
            shown = copy.deepcopy(self.east.find(HUB, "ManagedCluster", "shop")["status"])
            for again in ("no agent", "the agent of the other hub"):
                self.shop.drop(self.shop.agent())
                if again != "no agent":
                    self.agent(WEST)
                self.east.find(HUB, "ManagedCluster", "shop")["status"] = copy.deepcopy(shown)
                self.assertEqual(("partial", "the agent of this cluster does not work for this hub"), self.read(), again)
                if again == "no agent" or join == self.join:  # the page takes a cluster from no hub
                    join()
                    self.assertEqual(("present", ""), self.read(), again)
        self.both(act)

    def test_the_word_of_the_hub_is_not_enough(self):
        # The agent never comes, and the hub says that all is well.
        self.join()
        shown = copy.deepcopy(self.east.find(HUB, "ManagedCluster", "shop")["status"])
        self.shop.drop(self.shop.agent())
        self.shop.hub = None
        self.east.find(HUB, "ManagedCluster", "shop")["status"] = shown
        self.assertIn("does not work for this hub", self.refused("addons.not-ready", limit=10))
        put = self.east.put
        with mock.patch.object(self.east, "put", lambda one, **metadata: dict(put(one, **metadata), status=shown)):
            self.east.look = lambda: self.east.find(HUB, "ManagedCluster", "shop").update(status=shown)
            self.assertIn("does not work for this hub", self.printed(1))
        # An agent that is on its way out does not work either.
        self.shop.put(secret(LOGIN, EAST))
        self.assertEqual("present", self.read()[0])
        self.shop.agent()["metadata"].update(GOING)
        self.assertEqual("partial", self.read()[0])
        for act in (lambda: self.refused("addons.not-ready", limit=3), lambda: self.printed(3)):  # somebody deletes it at once
            self.setUp()
            take = self.shop.put
            with mock.patch.object(self.shop, "put", lambda one, **metadata: take(one, **{**metadata, **(GOING if one["kind"] == "Klusterlet" else {})})):
                self.east.deaf = False
                self.east.member = mock.Mock(agent=klusterlet, put=self.shop.put, find=self.shop.find)  # the hub does not see it
                self.assertIn("does not work for this hub", act())

    def test_the_hub_is_deleting_the_cluster(self):
        self.join()
        self.east.find(HUB, "ManagedCluster", "shop")["metadata"].update(GOING)
        self.assertEqual(("partial", "the hub is deleting this cluster"), self.read())
        self.refused("calls.time-limit", limit=2)
        for act in (lambda: self.refused("addons.not-ready", limit=3), lambda: self.printed(3)):  # it begins while the cluster joins
            self.setUp()
            take = self.shop.put

            def put(one, **metadata):
                done = take(one, **metadata)
                if one["kind"] == "Klusterlet":
                    self.east.find(HUB, "ManagedCluster", "shop")["metadata"].update(GOING)
                return done
            with mock.patch.object(self.shop, "put", put):
                self.assertIn("he hub is deleting this cluster", act())

    # --- Others ---

    def test_a_hub_of_others(self):
        for name in (LOGIN, BOOTSTRAP):
            self.setUp()
            self.agent(OTHER, name)

            def act():
                for operation in ("program", "remove"):
                    self.assertIn("The hub at %s manages this cluster" % OTHER, self.refused("safety.foreign", operation))
                self.assertEqual("foreign", self.read()[0])
                self.assertIn("The hub at %s manages this cluster" % OTHER, self.printed())
            self.untouched(act)

    def test_an_agent_with_another_name_or_place(self):
        # What the hub brought to the old name would be deleted, and in another namespace there is a login of others.
        for spec in ({"name": "shop-by-hand"}, {"space": "agent-of-others"}):
            self.setUp()
            self.agent(EAST, **spec)

            def act():
                for operation in ("program", "remove"):
                    self.assertIn(*spec.values(), self.refused("safety.foreign", operation))
                self.assertEqual("foreign", self.read()[0])
                self.assertIn(*spec.values(), self.printed())
            self.untouched(act)

    def test_another_hub_takes_the_cluster_while_this_one_waits(self):
        for act in (lambda: self.refused("safety.foreign"), self.printed):
            self.setUp()
            self.east.then = lambda: self.agent(OTHER)
            self.assertIn("The hub at %s manages" % OTHER, act())
            self.assertIn(OTHER, base64.b64decode(self.shop.find("v1", "Secret", LOGIN, SPACE)["data"]["kubeconfig"]).decode())
            self.assertIsNone(self.shop.find("v1", "Secret", BOOTSTRAP, SPACE))

    def test_no_answer_is_no_proof(self):
        silent = self.shop.status(503, "ServiceUnavailable")
        for path, server, spec, words in (("/api/v1/namespaces/%s/secrets/%s" % (SPACE, LOGIN), OTHER, {}, "The hub at %s manages" % OTHER),
                                          ("/apis/%s/klusterlets/klusterlet" % AGENT, EAST, {"name": "shop-by-hand"}, "shop-by-hand"),
                                          ("/apis/apiextensions.k8s.io/v1/customresourcedefinitions/" + CRD, EAST, {"name": "shop-by-hand"}, "shop-by-hand")):
            for act in (lambda: self.refused("safety.foreign"), self.printed):
                self.setUp()
                self.agent(server, **spec)
                if "customresource" not in path or act == self.printed:  # the program asks for the agent alone
                    self.shop.broken = [(path, silent)] * 4
                self.assertIn(words, act(), path)
                self.assertEqual([], self.shop.broken)
                self.assertEqual(0, self.east.count)
        self.setUp()
        self.join()
        self.east.works("volumes-of-the-shop")
        self.east.broken = [("/apis/%s/namespaces/shop/manifestworks" % WORK, silent)] * 4
        self.assertIn("volumes-of-the-shop", self.refused("addons.not-ready", "remove"))
        self.assertEqual(([], "present"), (self.east.broken, self.read()[0]))

    def test_an_agent_that_names_no_hub(self):
        self.agent(OTHER)
        self.shop.find("v1", "Secret", LOGIN, SPACE)["data"]["kubeconfig"] = coded("clusters: []\n")
        self.refused("safety.unknown")
        self.assertIn(LOGIN + " of the agent names no hub", self.printed())
        self.assertEqual(0, self.east.count)

    def test_a_cluster_of_others_on_the_hub(self):
        self.east.put({"apiVersion": HUB, "kind": "ManagedCluster", "metadata": {"name": "shop"}, "spec": {}})

        def act():
            self.refused("safety.foreign")
            self.refused("safety.foreign", "remove")
            self.assertEqual("foreign", self.read()[0])
            self.printed()
        self.untouched(act)

    # --- The hub changes ---

    def moved(self):
        """The other hub took over with a backup, so it knows the cluster, but the agent still works for the old one."""
        self.join()
        self.group["spec"]["primaryRef"], self.shop.hub, self.west.deaf = "west", self.west, True
        self.west.put(self.east.find(HUB, "ManagedCluster", "shop"))
        self.assertEqual("partial", self.read()[0])
        self.west.deaf = False

    def test_the_hub_moved(self):
        self.moved()
        self.assertIn("The hub at %s manages this cluster" % EAST, self.printed())
        # What the old hub brought would be deleted when the new one does not have it.
        self.east.works("volumes-of-the-shop")
        self.assertIn("the hub east brings ManifestWork/volumes-of-the-shop", self.refused("addons.not-ready", limit=10))
        self.assertEqual("partial", self.read()[0])
        # Only the login after joining says for whom it works. The other one can be new after a cut.
        self.shop.put(secret(BOOTSTRAP, WEST))
        self.assertIn("the hub east brings ManifestWork/volumes-of-the-shop", self.refused("addons.not-ready", limit=10))
        # To detach it at the new hub would take the agent of the old one away.
        self.assertIn("still works for the hub at " + EAST, self.refused("addons.not-ready", "remove"))
        self.assertTrue(self.shop.agent())
        self.west.works("volumes-of-the-shop")
        self.shop.back = secret(BOOTSTRAP, EAST)  # an order of the old hub, as long as its agent works (seen on a real hub)
        self.join()
        self.assertIsNone(self.shop.back)
        self.assertEqual(("present", ""), self.read())
        self.assertIn(WEST, base64.b64decode(self.shop.find("v1", "Secret", BOOTSTRAP, SPACE)["data"]["kubeconfig"]).decode())

    def test_the_old_hub_is_lost(self):
        # Its login is still on the cluster. Only a person knows that this hub is lost, and moves the cluster. The hub is out
        # of the group, or still in it: without its address, or with it, when it is just built again.
        for lost, facts in (("out", False), ("no address", False), ("not done", True)):
            self.setUp()
            self.moved()
            self.east.works("volumes-of-the-shop")
            if lost == "out":
                self.group["spec"]["clusterRefs"] = ["west"]
            self.left_out, self.known_address = ("east",), facts
            for operation in ("program", "remove"):
                self.assertIn("The hub at %s manages this cluster" % EAST, self.refused("safety.foreign", operation), lost)
            for name in (BOOTSTRAP, LOGIN):
                self.shop.drop(self.shop.find("v1", "Secret", name, SPACE))
            self.join()
            self.assertEqual(("present", ""), self.read())

    # --- An old agent ---

    def test_an_old_agent_that_still_goes(self):
        # What comes into its namespace now goes away with it.
        self.join()
        self.shop.slow = True
        self.assertIn("Namespace/open-cluster-management-agent", self.refused("addons.not-ready", "remove", limit=20))
        self.assertEqual("partial", self.read()[0])
        self.assertIn("the old agent is on its way out", self.refused("addons.not-ready", limit=20))
        self.assertIn("The old agent is on its way out", self.printed(3))
        self.assertIsNone(self.shop.agent())
        self.shop.drop(self.shop.find("v1", "Namespace", SPACE))
        self.assertEqual([], self.book().follow())

    def test_an_agent_without_its_operator(self):
        def act(join):
            self.shop.orphan()
            self.assertEqual("partial", self.read()[0])
            join()
            self.assertEqual(("present", ""), self.read())
        self.both(act)
        self.east.hasty = True
        self.leave()
        self.assertEqual(("absent", ""), self.read())
        self.shop.orphan()
        self.shop.broken = [("PATCH", self.shop.status(422, "Invalid", "the server rejected our request"))]  # somebody else writes to it
        self.leave()
        self.assertEqual(("absent", ""), self.read())

    def test_the_finalizer_belongs_to_the_operator(self):
        # It is only taken away when the agent is deleted and the namespace of its operator is gone.
        self.agent(EAST)
        self.shop.hub = None
        self.shop.agent()["metadata"].update(GOING)
        for operation in ("remove", "program"):
            self.refused("addons.not-ready", operation, limit=3)
        self.assertIn("The old agent is on its way out", self.printed(3))
        self.assertEqual(GOING["finalizers"], self.shop.agent()["metadata"]["finalizers"])
        self.setUp()
        self.shop.put(klusterlet(), finalizers=GOING["finalizers"])
        self.east.deaf = True  # else it is joined before anybody looks at the old agent
        self.refused("addons.not-ready", limit=3)
        self.assertEqual(GOING["finalizers"], self.shop.agent()["metadata"]["finalizers"])

    def test_the_kind_of_an_old_agent_still_goes(self):
        # A write to it is taken, and then it goes nevertheless (seen on a real cluster).
        def act(join):
            crd = self.shop.crd(deletionTimestamp=GOING["deletionTimestamp"])
            self.assertIn("the old agent is on its way out", self.refused("addons.not-ready", limit=10))
            self.assertIsNone(self.shop.agent())
            self.assertIn("The old agent is on its way out", self.printed(3))
            self.shop.drop(crd)
            join()
            self.assertEqual(("present", ""), self.read())
        self.both(act)

    def test_another_namespace_of_an_old_agent_still_goes(self):
        def act(join):
            self.shop.broken = [("PATCH", self.shop.status(403, "Forbidden", "unable to create new content in namespace x because it is being terminated"))]
            join()
            self.assertEqual(("present", ""), self.read())
        self.both(act)

    def test_the_hub_still_deletes_the_old_namespace(self):
        self.east.put({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "shop"}}, deletionTimestamp=GOING["deletionTimestamp"])
        self.assertIn("The hub still deletes the old namespace", self.printed(3))
        self.join()
        self.assertEqual(("present", ""), self.read())

    # --- It leaves ---

    def test_other_work_of_the_hub(self):
        # To detach deletes all that the hub brought to the cluster.
        self.join()
        for name, label in (("shop-klusterlet", "x"), ("shop-klusterlet-crds", "x"), ("volumes-of-the-shop", "x"),
                            ("addon-search-deploy-0", "open-cluster-management.io/addon-name"),
                            ("addon-managed-serviceaccount-import", "open-cluster-management.io/addon-name-work")):
            self.east.works(name, **{label: "y"})
        words = self.refused("addons.not-ready", "remove")
        self.assertIn("more work on this cluster: ManifestWork/volumes-of-the-shop in the namespace", words)
        self.assertEqual(("present", ""), self.read())
        self.east.drop(self.east.find(WORK, "ManifestWork", "volumes-of-the-shop", "shop"))
        self.leave()
        self.assertEqual(("absent", ""), self.read())

    def test_an_agent_that_the_hub_gave_up(self):
        # The hub forgot the cluster while it was off. So the agent is still there, and only this cluster can take it away.
        self.join()
        self.east.deaf = True
        self.east.look()
        self.assertEqual(("partial", "ManagedClusterJoined is Unknown: the agent is silent"), self.read())
        self.east.drop(self.east.find(HUB, "ManagedCluster", "shop"))
        self.assertEqual(("partial", "the hub does not know this cluster"), self.read())
        self.leave()
        self.assertEqual(("absent", ""), self.read())

    # --- Secrets ---

    def test_words_of_the_cluster_are_not_shown(self):
        # `run_` and `printed` look for the secret everywhere.
        for reason, words in (("Invalid", "(Invalid)"), ("", "did not take the agent")):
            answer = self.shop.status(422, reason, "wrong value %s %s" % (SECRET, coded(login(EAST))))
            self.shop.broken = [("PATCH", answer)]
            self.assertIn(words, self.refused("addons.refused"))
            self.shop.broken = [("PATCH", answer)] * 90
            printed = self.printed(3)
            self.assertNotIn(coded(login(EAST))[:40], printed)
            self.assertIn("The request is invalid" if reason else "it gives no reason", printed)


if __name__ == "__main__":
    unittest.main()
