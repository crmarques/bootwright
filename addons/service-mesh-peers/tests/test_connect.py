"""The connection of clusters, with two of them whose mesh behaves like the real one.

Proves: CLUSTER-ADDONS-60, CLUSTER-ADDONS-61, CLUSTER-ADDONS-62, CLUSTER-ADDONS-63, ADDONS-44 (service-mesh-peers), RUNBOOK-7,
RUNBOOK-14, RUNBOOK-40.
"""

import base64
import copy
import json
import pathlib
import sys
import tempfile
import time
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "extensions/openshift/tests"))
import fake_api  # noqa: E402
from support import certificate  # noqa: E402

from bootwright import kube, wait  # noqa: E402
from bootwright.call import Failure, Stopped  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/connect.py")
UNIT, SPACE, CHECK = "AddonBinding/peers on KubernetesCluster/%s", main.SPACE, main.CHECK
RULE = "security.istio.io/v1"
KINDS = {"v1": [("pods", "Pod", True), ("services", "Service", True), ("serviceaccounts", "ServiceAccount", True)],
         "apps/v1": [("deployments", "Deployment", True)], RULE: [("authorizationpolicies", "AuthorizationPolicy", True)]}
IMAGE, TOKEN = "registry.example.com/proxy@sha256:" + "0a" * 32, "the-token-of-"


def coded(text):
    return base64.b64encode(text.encode()).decode()


def owner(cluster):
    return {"bootwright.io/owner": kube.owner("0123456789abcdef/" + UNIT % cluster)}


class Member(fake_api.Api):
    """A cluster of the mesh. Its pods are ready when the real proxies would answer so."""

    def __init__(self, folder, name, mesh):
        super().__init__(folder, *certificate(folder), copy.deepcopy(KINDS))
        self.name, self.mesh, self.root, self.reached, self.lost = name, mesh, "root", True, False
        self.trust = json.loads(pathlib.Path(self.kubeconfig).read_text())["clusters"][0]["cluster"]["certificate-authority-data"]
        self.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "cacerts", "namespace": SPACE}, "data": {"ca.crt": coded("root")}})
        self.put({"apiVersion": "v1", "kind": "ServiceAccount", "metadata": {"name": main.ACCOUNT, "namespace": SPACE}})
        self.put({"apiVersion": "apps/v1", "kind": "Deployment", "metadata": {"name": "east-west", "namespace": SPACE, "labels": dict(main.GATEWAY)},
                  "spec": {"template": {"spec": {"containers": [{"image": IMAGE}]}}}})

    def put(self, one, **metadata):
        one = copy.deepcopy(one)
        if one.get("type") == main.TOKEN and self.find("v1", "ServiceAccount", main.ACCOUNT, SPACE) and self.find("v1", "Secret", one["metadata"]["name"], SPACE):
            one["data"] = {"token": coded(TOKEN + one["metadata"]["name"]), "ca.crt": coded("another authority")}
        if one["kind"] == "Pod":
            self.mesh.started.append((self.name, one))
        return super().put(one, **metadata)

    def takes(self, argv):
        return super().takes(argv) and argv[1] == "--kubeconfig=" + self.kubeconfig

    def answer(self, handler, method, path, body):
        return None if self.lost else super().answer(handler, method, path, body)

    def _answer(self, method, path, query, body, content):
        found = super()._answer(method, path, query, body, content)
        if method == "GET" and "/secrets/istio-reader-" in path:
            self.makes_logins()
        if method == "GET" and "/pods/" in path and isinstance(found, dict):
            return dict(found, status=self.mesh.status(self, found))
        return found

    def makes_logins(self):
        """A cluster puts the token into its Secret some moments after it is there."""
        for one in [one for one in self.objects.values() if one.get("type") == main.TOKEN and "data" not in one]:
            self.put({name: value for name, value in one.items() if name != "status"})

    def login(self, name):
        """The other cluster, when the login for it is good."""
        found = self.find("v1", "Secret", "istio-remote-secret-" + name, SPACE)
        there = self.mesh.members.get(name)
        if not found or not there or found["metadata"]["labels"].get("istio/multiCluster") != "true" or list(found["data"]) != [name] or \
                found["metadata"]["annotations"] != {"networking.istio.io/cluster": name}:
            return None
        text = json.loads(base64.b64decode(found["data"][name]))
        (cluster,), (user,), (context,) = text["clusters"], text["users"], text["contexts"]
        token = there.find("v1", "Secret", "istio-reader-" + self.name, SPACE)
        good = (cluster["cluster"], context["context"], text["current-context"]) == (
            {"server": there.server.url, "certificate-authority-data": there.trust}, {"cluster": cluster["name"], "user": user["name"]}, context["name"])
        return there if good and token and coded(user["user"]["token"]) == token["data"]["token"] else None


class Mesh:
    def __init__(self):
        self.members, self.started, self.looks, self.went, self.kept, self.lax = {}, [], {}, set(), set(), False
        self.before = self.seen = lambda name: None  # called before each look, and after a good one

    def status(self, here, pod):
        """Each call is a look of the node at each container that runs: the last one starts after the others got an answer."""
        first, (last,), uid = pod["spec"]["initContainers"], pod["spec"]["containers"], (here.name, pod["metadata"]["uid"])
        assert all(one["restartPolicy"] == "Always" and one["startupProbe"]["httpGet"] == one["readinessProbe"]["httpGet"] for one in first)
        runs = {one["name"]: {"running": {}} for one in first}
        runs[last["name"]] = {"running": {}} if uid in self.went or not first else {"waiting": {"reason": "PodInitializing"}}
        # The last one first: its look can be a moment older.
        ready = {one["name"]: "running" in runs[one["name"]] and self.ready(here, pod, one) for one in [last, *first]}
        if all(ready[one["name"]] for one in first):
            self.went.add(uid)
        each = {one["name"]: {"name": one["name"], "ready": ready[one["name"]], "state": runs[one["name"]]} for one in [*first, last]}
        return {"conditions": [{"type": "Ready", "status": str(all(ready.values()))}],
                "initContainerStatuses": [each[one["name"]] for one in first], "containerStatuses": [each[last["name"]]]}

    def ready(self, here, pod, container):
        """At the first look, the proxy of the node does not know the pod yet."""
        probe, key = container["readinessProbe"], (here.name, pod["metadata"]["uid"], container["name"])
        self.before(container["name"])
        looks, was = self.looks.get(key, ([], False))
        looks = [*looks, self.answers(here, pod, container, bool(looks))]
        good, bad = looks[-probe["successThreshold"]:], looks[-probe["failureThreshold"]:]
        is_ready = all(good) and len(good) == probe["successThreshold"] or was and any(bad)
        self.looks[key] = looks, is_ready
        if is_ready:
            self.seen(container["name"])
        return is_ready

    @staticmethod
    def listeners(container):
        """The ports of a proxy, each with what it does."""
        assert container["image"] == IMAGE and container["env"] == [{"name": "POD_IP", "valueFrom": {"fieldRef": {"fieldPath": "status.podIP"}}}]
        found = {}
        for one in json.loads(container["command"][-1])["static_resources"]["listeners"]:
            assert one["address"]["socket_address"]["address"] == "$(POD_IP)"
            found[one["address"]["socket_address"]["port_value"]] = one["filter_chains"][0]["filters"][0]["typed_config"]
        return found

    def answers(self, here, pod, container, known):
        assert pod["metadata"]["annotations"] == {"openshift.io/required-scc": "restricted-v2"}
        does = self.listeners(container)[container["readinessProbe"]["httpGet"]["port"]]
        route = does["route_config"]["virtual_hosts"][0]["routes"][0]
        if "direct_response" in route:
            return route["direct_response"]["status"] == 200
        (cluster,) = json.loads(container["command"][-1])["static_resources"]["clusters"]
        there = cluster["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]["address"]["socket_address"]
        key = here.name, pod["metadata"]["uid"], container["name"]
        status = 200 if key in self.kept else self.asks(here, pod, there["address"].split(".")[0], there["port_value"], key) if known else 503
        for one in does.get("local_reply_config", {}).get("mappers", []) if status == 503 else []:
            status = one["status_code"]
        return status == 200

    def asks(self, here, pod, name, port, key):
        """What a pod gets that asks a Service. When it is refused, or nobody is there, its proxy says 503. A connection with an
        answer stays, and is used again, unless the server ends it."""
        for there in filter(None, (here.login(one) for one in self.members)):
            service, stub = (one.find("v1", "Service", name, CHECK) for one in (there, here))
            if there.lost or not there.reached or not service or not stub or there.root != here.root or "selector" in stub["spec"] or \
                    any(one["metadata"]["labels"].get("istio.io/global") != "true" or port not in [each["port"] for each in one["spec"]["ports"]]
                        for one in (service, stub)):
                continue
            for server in there.objects.values():
                labels = server["metadata"].get("labels") or {}
                if server["kind"] != "Pod" or not service["spec"]["selector"].items() <= labels.items():
                    continue
                asks, allowed = "*/ns/%s/sa/%s" % (CHECK, pod["spec"]["serviceAccountName"]), []
                for rule in there.objects.values():
                    if rule["kind"] == "AuthorizationPolicy" and rule["spec"]["selector"]["matchLabels"].items() <= labels.items():
                        allowed += [asks in each["from"][0]["source"]["principals"] and str(port) in each["to"][0]["operation"]["ports"]
                                    for each in rule["spec"]["rules"]]
                if allowed and not self.lax and not any(allowed):
                    return 503
                (container,) = server["spec"]["containers"]
                does = self.listeners(container)[port]
                if does.get("common_http_protocol_options") != {"max_requests_per_connection": 1}:
                    self.kept.add(key)
                return does["route_config"]["virtual_hosts"][0]["routes"][0]["direct_response"]["status"]
        return 503


class Connection(unittest.TestCase):
    def setUp(self):
        self.mesh = Mesh()
        self.east, self.west, self.north = map(self.member, ("east", "west", "north"))
        self.group = ["east", "west"]
        for module, field, value in ((kube, "EVERY", 0.05), (main, "CLEANING", 0.5), (main, "PROOF", 3)):
            self.addCleanup(setattr, module, field, getattr(module, field))
            setattr(module, field, value)

    def member(self, name):
        """A new cluster. With a name that is there, it is a rebuilt one."""
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.mesh.members[name] = member = Member(folder.name, name, self.mesh)
        self.addCleanup(member.server.stop)
        stand_in = member.client()
        stand_in.start()
        self.addCleanup(stand_in.stop)
        return member

    def fields(self, here, logins, clusters):
        return {"inputs": {"target": "KubernetesCluster/" + here, "objects": {"group": "ClusterGroup/shop"}, "cluster": {"kubeconfig": logins(here)},
                           "clusters": {"KubernetesCluster/" + one: {"kubeconfig": logins(one)} for one in clusters}},
                "objects": dict({"KubernetesCluster/" + one: {"kind": "KubernetesCluster", "metadata": {"name": one}, "facts": {
                    "apiURL": self.mesh.members[one].server.url}} for one in clusters}, **{"ClusterGroup/shop": {"spec": {"clusterRefs": self.group}}})}

    def run_it(self, operation="program", here="east", limit=60, clusters=None, tool=fake_api.STAND_IN, whole=None):
        """`limit` is the number of pauses in the proof, as in `follow`."""
        main.PROOF = limit * kube.EVERY
        call = FakeCall(operation, UNIT % here, limit=whole or main.PROOF + 2 * main.CLEANING, tools={"kubectl": tool},
                        **self.fields(here, lambda one: self.mesh.members[one].kubeconfig, clusters or self.group))
        self.notes = call.notes
        try:
            return getattr(main, operation)(call)
        finally:
            for one in (TOKEN, coded(TOKEN)[:16]):
                self.assertNotIn(one, json.dumps([call.steps, call.notes]))

    def follow(self, here="east", limit=60, times=1, clusters=None):
        usual = dict(main.LIMITS)
        self.addCleanup(main.LIMITS.update, usual)
        main.LIMITS.update(dict.fromkeys(usual, limit))
        book, clusters = Runbook(visible=("target",)), clusters or self.group
        for operation in ("program", "read"):
            book.ask(main.runbook, operation, UNIT % here, **self.fields(here, lambda one: "${%s_FILE}" % one.upper(), clusters),
                     secrets={one: {"kubeconfig": pathlib.Path(self.mesh.members[one].kubeconfig).read_text()} for one in self.mesh.members})
        failed = book.follow(times=times)
        self.printed = printed = "".join(text for _, text in book.printed)
        for one in (TOKEN, coded(TOKEN)[:16]):
            self.assertNotIn(one, printed)
        main.LIMITS.update(usual)
        return failed[0][1] if failed else ""

    def both(self, act):
        """The same by the program, and by hand on new clusters."""
        def by_hand(**more):
            self.assertEqual("", self.follow(**more))
        for connect in (self.run_it, by_hand):
            with self.subTest(connect.__name__):
                act(connect)
            self.setUp()

    def fails(self, code, text, by_hand, limit=1, **more):
        with self.assertRaises(Failure) as raised:
            self.run_it(limit=limit, **more)
        self.assertEqual(code, raised.exception.code, raised.exception.message)
        self.assertIn(text, raised.exception.message)
        self.assertIn(by_hand, self.follow(limit=limit, **more))
        self.assertEqual([], self.proof())

    def killed(self, there):
        """What a killed proof from `east` leaves on another cluster."""
        stage = main.objects("check-east", IMAGE, {role: json.dumps(one) for role, one in main.settings("check-east").items()})
        for one in stage["there"]:
            there.put(dict(one, metadata=dict(one["metadata"], labels=dict(one["metadata"]["labels"], **owner("east")))))

    def proof(self):
        return ["%s/%s on %s" % (one["kind"], one["metadata"]["name"], name) for name, member in self.mesh.members.items()
                for one in member.objects.values() if one["metadata"].get("namespace") == CHECK]

    def remotes(self, member):
        return [one["metadata"]["name"].rpartition("-")[2] for one in member.objects.values() if (one["metadata"].get("labels") or {}).get("istio/multiCluster")]

    def tokens(self, member):
        return [one["metadata"]["name"] for one in member.objects.values() if one.get("type") == main.TOKEN]

    def test_a_cluster_is_connected_and_leaves(self):
        def act(connect):
            self.assertEqual("absent", self.run_it("read").name)
            connect()
            self.assertIs(self.west, self.east.login("west"))
            self.assertEqual(([], ["west"], ["istio-reader-east"], []), (self.remotes(self.west), self.remotes(self.east), self.tokens(self.west), self.tokens(self.east)))
            for one in (self.east.find("v1", "Secret", "istio-remote-secret-west", SPACE), self.west.find("v1", "Secret", "istio-reader-east", SPACE)):
                self.assertLessEqual(owner("east").items(), one["metadata"]["labels"].items())
            self.assertEqual([], self.proof())
            roles = [(name, one["metadata"]["labels"]["role"]) for name, one in self.mesh.started]
            self.assertEqual([("west", "server"), ("east", "client")], roles)
            self.assertEqual("present", self.run_it("read").name)
            connect()  # again, for example when the members changed
            self.killed(self.west)
            self.run_it("remove")
            self.assertEqual(([], [], []), (self.remotes(self.east), self.tokens(self.west), self.proof()))
            self.assertEqual("absent", self.run_it("read").name)
        self.both(act)

    def test_the_real_client(self):
        self.run_it(tool=fake_api.REAL)
        self.assertIs(self.west, self.east.login("west"))
        self.assertEqual("present", self.run_it("read", tool=fake_api.REAL).name)
        self.run_it("remove", tool=fake_api.REAL)
        self.assertEqual(([], [], []), (self.remotes(self.east), self.tokens(self.west), self.proof()))

    def test_three_clusters(self):
        def act(connect):
            self.group = ["west", "east", "north"]
            connect()
            connect(here="west")
            self.assertEqual((["west", "north"], ["east", "north"]), (self.remotes(self.east), self.remotes(self.west)))
            self.assertEqual(["istio-reader-east", "istio-reader-west"], self.tokens(self.north))
            self.run_it("remove", here="west")
            self.assertEqual((["west", "north"], [], ["istio-reader-east"]), (self.remotes(self.east), self.remotes(self.west), self.tokens(self.north)))
        self.both(act)

    def test_one_proof_is_none_for_the_next_member(self):
        def act(connect):
            self.group, self.north.reached = ["east", "west", "north"], False
            if connect == self.run_it:
                with self.assertRaises(Failure) as raised:
                    connect(limit=8)
                self.assertIn("gets from north", raised.exception.message)
            else:
                self.assertIn(main.HOPES["allowed"], self.follow(limit=8))
            self.assertEqual([], self.proof())
        self.both(act)

    def test_a_lost_member_goes_and_comes_back(self):
        def act(connect):
            connect()
            theirs = {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "istio-remote-secret-far", "namespace": SPACE, "labels": dict(main.REMOTE)}, "data": {}}
            self.east.put(theirs)
            connect(clusters=["east"])
            self.assertEqual(["far"], self.remotes(self.east))
            said = self.notes[0]["message"] if connect == self.run_it else self.printed
            for part in ("Secret/istio-reader-west in istio-system", "there: Secret/istio-reader-east"):
                self.assertIn(part, said)
            self.assertEqual("absent", self.run_it("read", clusters=["east"]).name)
            self.assertEqual(("partial", "absent"), (self.run_it("read").name, self.run_it("read", here="west").name))
            # It comes back as another cluster with the same name.
            self.west = self.member("west")
            connect()
            self.assertIs(self.west, self.east.login("west"))
        self.both(act)

    def test_a_rebuilt_member_gets_a_new_login_at_once(self):
        def act(connect):
            connect()
            self.west = self.member("west")
            self.assertIsNone(self.east.login("west"))
            self.assertEqual("partial", self.run_it("read").name)
            connect()
            self.assertIs(self.west, self.east.login("west"))
        self.both(act)

    def test_other_roots_are_refused(self):
        self.west.find("v1", "Secret", "cacerts", SPACE)["data"]["ca.crt"] = coded("another root")
        self.fails("addons.not-ready", "were not signed by the same one", "were not signed by the same one")
        self.east.drop(self.east.find("v1", "Secret", "cacerts", SPACE))
        self.west.drop(self.west.find("v1", "Secret", "cacerts", SPACE))
        self.fails("addons.not-ready", "were not signed by the same one", "were not signed by the same one")
        self.assertEqual(([], []), (self.remotes(self.east), self.tokens(self.west)))

    def test_one_other_root_of_three(self):
        self.group = ["east", "west", "north"]
        self.north.find("v1", "Secret", "cacerts", SPACE)["data"]["ca.crt"] = coded("another root")
        self.fails("addons.not-ready", "The authorities of east and north were not signed", "The authorities of east and north were not signed")
        self.assertEqual(([], []), (self.remotes(self.east), self.tokens(self.west)))

    def test_the_login_of_somebody_else_stays(self):
        theirs = {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "istio-remote-secret-west", "namespace": SPACE, "labels": dict(main.REMOTE)},
                  "data": {"west": coded("theirs")}}
        self.east.put(theirs)
        self.fails("safety.foreign", "Secret/istio-remote-secret-west", "belongs to somebody else: Secret istio-remote-secret-west in istio-system")
        self.assertEqual("foreign", self.run_it("read").name)
        self.run_it("remove")
        self.assertEqual({"west": coded("theirs")}, self.east.find("v1", "Secret", "istio-remote-secret-west", SPACE)["data"])

    def test_the_account_is_not_there_yet(self):
        self.west.drop(self.west.find("v1", "ServiceAccount", main.ACCOUNT, SPACE))
        self.fails("addons.not-ready", "ServiceAccount/%s is not there yet" % main.ACCOUNT, "did not succeed in 1 seconds")
        self.assertEqual([], self.tokens(self.west))

    def test_no_way_to_the_other_cluster(self):
        self.west.reached = False
        self.fails("addons.not-ready", "what the rule allows gets no answer", "what the rule allows gets no answer")

    def test_a_mesh_without_rules(self):
        self.mesh.lax = True
        # The first looks say something else.
        self.fails("addons.not-ready", "what no rule allows is not refused", "what no rule allows is not refused", limit=8)

    def test_a_way_that_breaks_is_no_refusal(self):
        # Nothing is refused here. The way breaks as soon as the allowed request got its answer.
        self.mesh.lax = True
        self.mesh.seen = lambda name: name == "allowed" and setattr(self.west, "reached", False)
        self.fails("addons.not-ready", "what the rule allows gets no answer", "what the rule allows gets no answer", limit=8)

    def test_a_way_that_works_late_is_no_refusal(self):
        # Nothing is refused here. Until the way works, no request gets an answer.
        def act(connect):
            looks = []

            def before(name):
                looks.extend([name] if name == "allowed" else [])
                self.west.reached = len(looks) > 4
            self.mesh.lax, self.mesh.before = True, before
            if connect == self.run_it:
                with self.assertRaises(Failure):
                    connect(limit=12)
            else:
                self.assertIn("what no rule allows is not refused", self.follow(limit=12))
            self.assertGreater(len(looks), 5)
        self.both(act)

    def test_the_other_cluster_is_lost_during_the_proof(self):
        def lose(name):
            self.west.lost = name == "server"
        self.mesh.seen = lose
        with self.assertRaises(Failure) as raised:
            self.run_it(limit=1)
        # The first reason, and not that nobody could clean up there.
        self.assertIn("a workload of this cluster gets from west", raised.exception.message)
        self.assertEqual([], [one for one in self.proof() if one.endswith("on east")])
        self.west.lost, self.mesh.seen = False, lambda name: None
        self.assertTrue(self.proof())
        self.run_it()
        self.assertEqual([], self.proof())

    def test_the_other_cluster_refuses_after_the_proof(self):
        """The rest of the proof still runs there. So this is no success."""
        real = main.Mesh.ready

        def ready(cluster, name):
            real(cluster, name)
            if name.endswith("-client"):
                self.west.broken = [("GET", self.west.status(403, "Forbidden", "no longer"))] * 40
        with mock.patch.object(main.Mesh, "ready", staticmethod(ready)), self.assertRaises(Failure) as raised:
            self.run_it()
        self.assertIn("no longer", raised.exception.message)
        self.west.broken = []
        self.assertTrue(self.proof())
        self.run_it()
        self.assertEqual([], self.proof())

    def test_an_api_that_restarts_after_the_proof(self):
        """What passes by itself ends nothing, as long as the step has time. A proof that failed would only get `CLEANING`."""
        real, clean, back = main.Mesh.ready, main.Mesh.clean, []

        def ready(cluster, name):
            real(cluster, name)
            if name.endswith("-client"):
                back.append(time.monotonic() + 2 * main.CLEANING)

        def restarts(mesh):
            if back and time.monotonic() < back[0]:
                raise kube.Unavailable("the API starts again")
            return clean(mesh)
        with mock.patch.object(main, "CLEANING", 0.5), mock.patch.object(main.Mesh, "ready", staticmethod(ready)), \
                mock.patch.object(main.Mesh, "clean", restarts):
            self.run_it()
        self.assertEqual([1, []], [len(back), self.proof()])

    def test_a_stop_while_it_waits_for_a_lost_cluster(self):
        """It answers late or never, so this cluster is cleaned before."""
        real, looks = kube.Cluster.list, []

        def slow(cluster, version, kind, *more, **other):
            if cluster.kubeconfig == self.west.kubeconfig and looks:
                raise Stopped
            return real(cluster, version, kind, *more, **other)

        def ready(cluster, name):
            looks.append(name)
            raise Failure("addons.not-ready", "no")
        with mock.patch.object(kube.Cluster, "list", slow), mock.patch.object(main.Mesh, "ready", side_effect=ready), self.assertRaises(Stopped):
            self.run_it()
        self.assertEqual([], [one for one in self.proof() if one.endswith("on east")])

    def test_a_stopped_proof(self):
        with mock.patch.object(main.Mesh, "ready", side_effect=Stopped), self.assertRaises(Stopped):
            self.run_it()
        self.assertEqual([], self.proof())
        # Also when all is proved, and the first object is just taken away.
        real, asked = kube.Cluster.gone, []

        def stopped(cluster, one, *more):
            asked.append(one)
            if len(asked) == 2:
                raise Stopped
            return real(cluster, one, *more)
        with mock.patch.object(kube.Cluster, "gone", stopped), self.assertRaises(Stopped):
            self.run_it()
        self.assertEqual([], self.proof())

    def test_time_is_left_to_clean_up(self):
        self.west.reached = False
        real, looks = main.Mesh.clean, []

        def clean(mesh):
            looks.append(1)
            if len(looks) == 2:  # the first one after the proof
                raise wait.NotYet("busy")
            real(mesh)
        with mock.patch.object(main.Mesh, "clean", clean), self.assertRaises(Failure):
            self.run_it(whole=main.CLEANING + 0.3)
        self.assertEqual([], self.proof())

    def test_the_rest_of_an_earlier_proof_does_not_answer(self):
        # A try was killed, and its workload on another cluster still answers for the same name.
        def act(connect):
            self.group = ["east", "west", "north"]
            self.killed(self.north)
            self.west.reached = False
            if connect == self.run_it:
                with self.assertRaises(Failure):
                    connect(limit=1)
            else:
                self.assertNotEqual("", self.follow(limit=1))
            self.assertEqual([], self.proof())
        self.both(act)

    def test_what_an_earlier_try_left(self):
        def act(connect):
            left = {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "check-east", "namespace": CHECK, "labels": dict(owner("east"), app="check-east")},
                    "spec": {"selector": {"app": "old"}, "ports": [{"port": 1}]}}
            theirs = {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "theirs", "namespace": CHECK, "labels": {"app": "check-east"}}, "spec": {}}
            self.east.put(left)
            self.west.put(theirs)
            connect()
            self.assertEqual(["Service/theirs on west"], self.proof())
        self.both(act)

    def test_a_cluster_that_refuses_does_not_save_the_others(self):
        self.group = ["east", "west", "north"]
        self.killed(self.north)
        self.west.broken = [("GET", self.west.status(403, "Forbidden", "no")) for _ in range(20)]
        with self.assertRaises(Failure):
            self.run_it()
        self.assertEqual([], self.proof())

    def test_nobody_to_connect(self):
        self.group = ["east"]
        for ask in (self.run_it, self.follow):
            with self.assertRaises(Failure) as raised:
                ask()
            self.assertEqual("input.invalid", raised.exception.code)

    def test_a_target_outside_of_the_group(self):
        for ask in (self.run_it, self.follow):
            with self.assertRaises(Failure) as raised:
                ask(here="north")
            self.assertEqual("input.invalid", raised.exception.code)
        # It was a member before, so it can still be removed.
        self.group = ["east", "west", "north"]
        self.run_it(here="north")
        self.group = ["east", "west"]
        self.assertEqual("present", self.run_it("read", here="north").name)
        self.run_it("remove", here="north")
        self.assertEqual("absent", self.run_it("read", here="north").name)
        self.assertEqual(([], [], []), tuple(map(self.tokens, (self.east, self.west, self.north))))

    def test_the_page_is_clean(self):
        book = Runbook(visible=("target",))
        book.ask(main.runbook, "program", UNIT % "east", **self.fields("east", lambda one: "${%s_FILE}" % one.upper(), self.group),
                 secrets={one: {"kubeconfig": "x"} for one in self.mesh.members})
        book.check_shell(self)


if __name__ == "__main__":
    unittest.main()
