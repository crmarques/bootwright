"""Both programs of the pair, with a small API for each cluster: by the program, and by a person, who uses the real client.

Proves: METRO-DR-3, METRO-DR-5, METRO-DR-6, METRO-DR-7, METRO-DR-8, METRO-DR-9, ADDONS-37, ADDONS-44, RUNBOOK-7, RUNBOOK-14
"""

import pathlib
import sys
import tempfile
import unittest
from unittest import mock

import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import world  # noqa: E402
from world import ADDRESSES, NAMES, RAMEN, check, pair, prove  # noqa: E402

from bootwright import kube, wait  # noqa: E402
from bootwright.call import Failure  # noqa: E402

FLOW = {one["name"]: one for one in yaml.safe_load((world.HERE.parent / "addon.yaml").read_text())["spec"]["flow"]}


class Case(unittest.TestCase):
    def setUp(self):
        self.apis = {}
        for patch in (mock.patch.object(wait, "pause", lambda _: setattr(wait.time, "now", wait.time.now + 5)),
                      mock.patch.object(kube, "pause", lambda _: None)):
            patch.start()
            self.addCleanup(patch.stop)

    def folder(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        return folder.name

    def add(self, name, kinds, objects):
        self.apis[name] = world.Api(self.folder(), kinds, objects)
        self.addCleanup(self.apis[name].server.stop)
        client = self.apis[name].client()
        client.start()
        self.addCleanup(client.stop)

    def refused(self, code, *texts, operation="program", module=prove, limit=60, **values):
        with self.assertRaises(Failure) as raised:
            getattr(module, operation)(world.call(operation, self.apis, limit, **values))
        self.assertEqual(code, raised.exception.code)
        for text in texts:
            self.assertIn(text, raised.exception.message)

    def writes(self):
        return [(name, *one) for name, api in sorted(self.apis.items()) for one in api.writes]


class Prove(Case):
    def setUp(self):
        super().setUp()
        for name in ("hub-a", "hub-b"):
            self.add(name, world.HUB, world.on_the_hub())
        for name in NAMES:
            self.add(name, world.MEMBER, world.on_a_member(name))

    def cluster(self, name, hub="hub-a"):
        return self.apis[hub].find(RAMEN, "DRCluster", name)

    def fresh(self, hub="hub-a"):
        """As the orchestrator makes both: without an address."""
        for name in NAMES:
            del self.cluster(name, hub)["spec"]["cidrs"]

    def program(self, limit=60, **more):
        call = world.call("program", self.apis, limit, **more)
        prove.program(call)
        return call

    def test_the_addresses_come_and_nothing_else(self):
        self.fresh()
        self.assertEqual("partial", prove.read(world.call("read", self.apis)).name)
        self.assertEqual([], self.writes())
        self.assertEqual([], self.program(client=world.fake_api.REAL).notes)
        for name in NAMES:
            self.assertEqual({"s3ProfileName": "s3profile-" + name, "cidrs": ADDRESSES[name]}, self.cluster(name)["spec"])
        self.assertEqual([("hub-a", name) for name in NAMES], [one[:2] for one in self.writes()])
        self.assertEqual("present", prove.read(world.call("read", self.apis)).name)

    def test_again_without_a_change(self):
        self.program()
        self.assertEqual([], self.writes())

    def test_the_question_about_the_right(self):
        self.program()
        for name in NAMES:
            self.assertEqual([{"user": "system:serviceaccount:open-cluster-management-agent:klusterlet-work-sa", "resourceAttributes": {
                "namespace": "openshift-gitops", "group": "argoproj.io", "resource": resource, "verb": verb}}
                for resource in ("applications", "appprojects") for verb in ("create", "update", "delete")], self.apis[name].asked)
        self.apis["west"].denied = ["update"]
        self.refused("addons.not-ready", "may not update applications of Argo CD on `west`")

    def test_a_cut_after_each_effect(self):
        """Nobody hears of the write, or the program ends right after it. The next run ends the work and repeats nothing."""
        for done in (0, 1):
            with self.subTest(done):
                self.setUp()
                self.fresh()
                if done:
                    self.cluster("east")["spec"]["cidrs"] = ADDRESSES["east"]
                self.apis["hub-a"].lost = True
                self.program()
                self.assertEqual([ADDRESSES[name] for name in NAMES], [self.cluster(name)["spec"]["cidrs"] for name in NAMES])
                self.assertEqual(NAMES[done:], [one[1] for one in self.writes()])

    def test_somebody_changes_it_at_the_same_time(self):
        self.fresh()

        def change():
            with_fence = self.cluster("east")
            with_fence["spec"]["cidrs"] = ["203.0.113.7/32"]
            self.apis["hub-a"].put(with_fence)

        self.apis["hub-a"].before = change
        self.program()
        self.assertEqual(["203.0.113.7/32", *ADDRESSES["east"]], self.cluster("east")["spec"]["cidrs"])

    def test_nothing_is_written_when_a_fence_would_do_harm(self):
        self.fresh()
        self.cluster("west")["spec"]["cidrs"] = ["192.0.2.0/24"]
        self.refused("addons.not-ready", "A fence of `west` would block 192.0.2.0/24")
        self.assertEqual([], self.writes())
        self.assertEqual("partial", prove.read(world.call("read", self.apis)).name)

    def test_a_fence_stays(self):
        """Also what is left of a lifted one: it is named, and a person takes it away."""
        for state, text in [("Fenced", "`west` is cut off from the storage"), ("Unfenced", "The fence of `west` was lifted, but")]:
            self.cluster("west")["spec"]["clusterFence"] = state
            self.refused("addons.not-ready", text)
            self.assertEqual("partial", prove.read(world.call("read", self.apis)).name)
            self.assertEqual(([], state), (self.writes(), self.cluster("west")["spec"]["clusterFence"]))

    def test_another_hub(self):
        """It comes from a backup, or with nothing. The old one is off and is not asked."""
        self.fresh("hub-b")
        self.apis["hub-a"].silent = True
        with mock.patch.dict(world.GROUPS["ClusterGroup/hubs"]["spec"], primaryRef="hub-b"):
            call = world.call("program", {name: api for name, api in self.apis.items() if name != "hub-a"} | {"hub-a": self.apis["hub-b"]}, 60)
        prove.program(call)
        self.assertEqual([ADDRESSES[name] for name in NAMES], [self.cluster(name, "hub-b")["spec"]["cidrs"] for name in NAMES])

    def test_a_lost_member(self):
        lost = self.apis.pop("west")
        self.cluster("west")["spec"]["clusterFence"] = "Fenced"
        self.cluster("east")["spec"]["cidrs"] = []
        [note] = self.program().notes
        self.assertIn("`west` is lost, so there is no pair until it is back", note["message"])
        self.assertEqual(ADDRESSES["east"], self.cluster("east")["spec"]["cidrs"])
        self.assertNotIn("cidrs", note["message"])
        self.assertEqual("Fenced", self.cluster("west")["spec"]["clusterFence"])
        # Nobody can fence it now, and the product does not say so.
        gone = self.cluster("west")
        gone["spec"]["cidrs"] = []
        for change in (lambda: None, lambda: self.apis["hub-a"].drop(gone)):
            change()
            [note] = self.program().notes
            self.assertIn("No address of `west` is in `spec.cidrs` of DRCluster/west. So it cannot be cut off", note["message"])
        self.apis["hub-a"].put(gone)
        self.apis["west"] = lost
        self.refused("addons.not-ready", "`west` is cut off from the storage")

    def test_a_silent_member(self):
        self.apis["west"].silent = True
        self.refused("addons.not-ready", "gives no answer", limit=8)

    def test_read(self):
        self.assertEqual("present", prove.read(world.call("read", self.apis)).name)
        self.apis["west"].denied = ["update"]
        found = prove.read(world.call("read", self.apis))
        self.assertEqual("partial", found.name)
        self.assertIn("may not update applications of Argo CD on `west`", found.reason)
        self.apis["hub-a"].drop(self.apis["hub-a"].find(RAMEN, "DRPolicy", "metro-dr"))
        self.assertEqual("absent", prove.read(world.call("read", self.apis)).name)

    def test_removal(self):
        prove.remove(world.call("remove", self.apis, 60))
        self.apis["hub-a"].put(world.thing(RAMEN, "DRPlacementControl", "other", "openshift-gitops", spec={"drPolicyRef": {"name": "of-others"}}))
        prove.remove(world.call("remove", self.apis, 60))
        self.apis["hub-a"].put(world.thing(RAMEN, "DRPlacementControl", "shop", "openshift-gitops", spec={"drPolicyRef": {"name": "metro-dr"}}))
        self.refused("addons.not-ready", "The pair protects shop", operation="remove")
        self.apis["hub-a"].drop(self.apis["hub-a"].find(RAMEN, "DRPlacementControl", "shop", "openshift-gitops"))
        # The product cannot delete a DRCluster while the field has any value, also after the fence was lifted.
        for state in ("Fenced", "ManuallyFenced", "Unfenced", "ManuallyUnfenced"):
            self.cluster("east")["spec"]["clusterFence"] = state
            self.refused("addons.not-ready", "`clusterFence` is set in DRCluster/east", "wait until `status.phase` is `Unfenced`", operation="remove")
        del self.cluster("east")["spec"]["clusterFence"]
        prove.remove(world.call("remove", self.apis, 60))
        self.assertEqual([], self.writes())

    # --- By hand ---

    def page(self, limit=60):
        with mock.patch.object(prove, "LIMIT", limit):
            return world.book(prove.runbook, self.apis)

    def test_by_hand(self):
        self.assertEqual("%dm" % (prove.LIMIT // 60), FLOW["prove"]["timeout"])
        self.fresh()
        book = self.page()
        self.assertEqual([], book.follow(times=2))
        self.assertEqual([ADDRESSES[name] for name in NAMES], [self.cluster(name)["spec"]["cidrs"] for name in NAMES])
        self.assertEqual(NAMES, [one[1] for one in self.writes()])
        self.assertEqual("present", prove.read(world.call("read", self.apis)).name)
        book.check_shell(self)

    def test_by_hand_refused(self):
        self.apis["west"].denied = ["update"]
        [(_, printed)] = self.page(0).follow()
        self.assertIn("may not update applications of Argo CD on `west`", printed)
        self.fresh()
        self.cluster("west")["spec"]["cidrs"] = ["192.0.2.0/24"]
        self.apis["east"].asked.clear()
        [(_, printed)] = self.page().follow()
        self.assertIn("A fence of `west` would block 192.0.2.0/24", printed)
        self.assertEqual(([], 6), (self.writes(), len(self.apis["east"].asked)))  # it does not wait and look again
        self.apis["west"].silent = True
        self.assertEqual(1, len(self.page(0).follow()))


class Check(Case):
    def setUp(self):
        super().setUp()
        self.stores, self.trust, self.status = {}, {}, 403
        for name in NAMES:
            key, cert = world.certificate(self.folder())
            self.stores[name] = world.Server(lambda *_: (self.status, {}, b"<Error/>"), key, cert)
            self.addCleanup(self.stores[name].stop)
            self.trust[name] = pathlib.Path(cert).read_text()
        for name in ("hub-a", "hub-b"):
            self.add(name, world.HUB, [])
        for name in NAMES:
            self.add(name, world.MEMBER, world.on_a_member(name, self.stores[name].url.partition("//")[2]))
        for name in self.apis:
            self.trusts(name, *NAMES)

    def trusts(self, name, *stores):
        """Between the authorities stand names that are not all ASCII, as on a real cluster."""
        text = "# Főtanúsítvány\n" + "".join("\n# %s\n%s" % (one, self.trust[one]) for one in stores)
        self.apis[name].put({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "trusted-ca-bundle", "namespace": "openshift-config-managed"},
                             "data": {"ca-bundle.crt": text}})

    def test_all_trust_all(self):
        check.program(world.call("program", self.apis, 60))
        check.remove(world.call("remove", self.apis))
        self.assertEqual([], self.writes())

    def test_each_cluster_must_trust_each_store(self):
        other = pathlib.Path(world.certificate(self.folder())[1]).read_text()
        for name in self.apis:
            for owner in NAMES:
                with self.subTest(name=name, owner=owner):
                    self.trust["other"] = other
                    self.trusts(name, "other", *(one for one in NAMES if one != owner))
                    self.refused("trust.tls-verification-failed", "`%s` does not trust the object store of `%s`" % (name, owner), "`Trust` in the README",
                                 module=check)
                    self.trusts(name, *NAMES)

    def test_the_members_are_those_of_the_group(self):
        for members in (["east", "north"], ["east", "hub-a"]):
            self.refused("input.invalid", "`members` names %s and %s" % tuple(members), "has east and west", module=check, members=members)
        check.program(world.call("program", self.apis, 60, members=["west", "east"]))

    def test_no_store(self):
        self.apis["west"].drop(self.apis["west"].find("route.openshift.io/v1", "Route", "s3", "openshift-storage"))
        self.refused("addons.not-ready", "`west` has an object store", "multiCloudGateway: true", module=check, limit=8)

    def test_a_store_that_does_not_work(self):
        self.status = 503
        self.refused("addons.not-ready", "answers with the status 503", module=check, limit=8)
        self.stores["west"].stop()
        self.status = 403
        self.refused("addons.not-ready", "can use the object store of `west`", module=check, limit=8)

    def test_a_lost_member(self):
        self.stores["west"].stop()
        del self.apis["west"]
        check.program(world.call("program", self.apis, 60))
        self.trusts("hub-b", "west")
        self.refused("trust.tls-verification-failed", "`hub-b` does not trust the object store of `east`", module=check)

    def test_a_silent_member(self):
        self.apis["west"].silent = True
        self.refused("addons.not-ready", "gives no answer", module=check, limit=8)

    def test_by_hand(self):
        self.assertEqual("%dm" % (check.LIMIT // 60), FLOW["check"]["timeout"])
        # A route has no port, so on a page both stores are the same server.
        port = int(self.stores["east"].url.rpartition(":")[2])
        for name in NAMES:
            self.apis[name].find("route.openshift.io/v1", "Route", "s3", "openshift-storage")["spec"]["host"] = "localhost"
        with mock.patch.object(check, "PORT", port):
            with mock.patch.object(check, "LIMIT", 0):
                book = world.book(check.runbook, self.apis)
                self.assertEqual([], book.follow(times=2))
                book.check_shell(self)
                self.trusts("west", "west")
                [(_, printed)] = book.follow()
                self.assertIn("west cannot use the object store of east. See Trust in the README", printed)
                self.assertIn("erif", printed)
        with self.assertRaises(Failure) as raised:
            world.testing.Runbook().ask(check.runbook, "program", world.UNIT, objects=world.GROUPS, inputs=world.inputs(str, self.apis, members=["east", "x"]))
        self.assertEqual("input.invalid", raised.exception.code)


if __name__ == "__main__":
    unittest.main()
