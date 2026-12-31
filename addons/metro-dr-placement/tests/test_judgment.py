"""What a move would lose, and what counts as proved: everything is there, then one part after the other is missing or wrong.

Proves: METRO-DR-10, METRO-DR-12
"""

import json
import pathlib
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import world  # noqa: E402
from world import ARGO, DATA, GROUP, NAMES, RAMEN, SPACE, TRACKING, WORK, Case, brought, protection, thing  # noqa: E402

OPTIONS = protection.OPTIONS


class Refused(Case):
    """Each case is refused before the first write, and also when the group is placed already."""

    def setUp(self):
        super().setUp()
        self.east, self.west = self.world.apis["east"], self.world.apis["west"]

    def both(self, change, *texts, **more):
        for placed in (False, True):
            with self.subTest(texts[0], placed=placed):
                self.world.reset()
                self.placed() if placed else self.world.apply()
                change()
                self.refused(*texts, **more)
                self.assertEqual({"preferredCluster": "east"} if placed else {}, self.world.says())
                self.assertIn(self.read(**more).name, ["partial"])

    def fine(self, change, **more):
        """The same without the fault."""
        self.world.reset()
        self.world.apply()
        change()
        self.run_it(**more)

    def test_another_pair(self):
        def pair(*names):
            return lambda: self.world.hub.find(RAMEN, "DRPolicy", "metro-dr")["spec"].update(drClusters=list(names))

        self.both(pair("east", "north"), "The pair on the hub has `east` and `north`, and the group `production` has `east` and `west`.")
        self.both(lambda: self.world.hub.drop(self.world.hub.find(RAMEN, "DRPolicy", "metro-dr")), "The pair on the hub has no member")
        self.fine(pair("west", "east"))

    def test_no_volume_where_the_hub_looks(self):
        self.world.apply()
        self.refused("No member has a volume claim in the namespace `other`", "Name the right one in `namespace` of the binding", space="other")

    def test_a_volume_in_another_namespace(self):
        def claim(space):
            return lambda: self.east.put(thing("v1", "PersistentVolumeClaim", "box", space, spec={"volumeName": "x"}))

        self.both(claim("other"), "in the namespace `other`, and there is the volume claim `box`", "only the volumes in `shop`",
                  more=[brought("v1", "ConfigMap", "settings", "other")])
        self.both(claim("other"), "in the namespace `other`, and there is the volume claim `box`",
                  more=[brought("v1", "Namespace", "other", "")])
        self.fine(claim("other"))  # nothing of the group is there
        # Everybody has something in the namespace of Argo CD, so only a claim of the group itself counts there.
        self.fine(claim(SPACE), more=[brought("v1", "ConfigMap", "settings", SPACE)])
        self.both(claim(SPACE), "in the namespace `openshift-gitops`, and there is the volume claim `box`",
                  more=[brought("v1", "PersistentVolumeClaim", "box", SPACE)])

        # Somebody brought it through Git later, so no record names it.
        self.placed()
        claim("later")()
        self.east.find(ARGO, "Application", "shop", SPACE)["status"]["resources"].append({"kind": "ConfigMap", "version": "v1", "namespace": "later", "name": "x"})
        self.world.still = True
        self.refused("in the namespace `later`, and there is the volume claim `box`")

    def test_a_claim_that_nothing_takes_away(self):
        def claim(**metadata):
            return lambda: self.world.claim("east", "left", "pvc-of-left", metadata=metadata)

        self.both(claim(), "Nothing takes the volume claim `left` in `shop` away", "sync its application once", "whenDeleted: Delete")
        self.fine(claim(annotations={TRACKING: "shop:/PersistentVolumeClaim:shop/left"}))
        self.fine(claim(ownerReferences=[{"kind": "StatefulSet", "name": "x"}]))
        self.fine(claim(), more=[brought("v1", "PersistentVolumeClaim", "left")])
        # One of the same name elsewhere is another one.
        self.both(claim(), "Nothing takes the volume claim `left` in `shop` away", more=[brought("v1", "PersistentVolumeClaim", "left", "other")])

    def test_while_nobody_knows_where_the_group_is(self):
        """Each member that has something of it is judged."""
        self.world.apply()
        self.world.workloads("west")
        self.world.claim("west", "left", "pvc-of-left")
        self.refused("Nothing takes the volume claim `left` in `shop` away")

    def test_an_application_that_goes_already(self):
        """Its content is gone, and Argo CD runs its last jobs. Nobody can or has to add the finalizer there."""
        self.placed()
        self.east.put(thing(ARGO, "Application", "old", SPACE, spec={"project": "content-apps"}, metadata={
            "deletionTimestamp": "2026-12-24T00:00:00Z", "finalizers": ["post-delete-finalizer.argocd.argoproj.io"],
            "annotations": {TRACKING: "root-production-east:argoproj.io/Application:openshift-gitops/old"}}))
        self.run_it()

    def test_a_namespace_that_would_go(self):
        def namespace(options):
            return lambda: self.east.put(thing("v1", "Namespace", "extra", metadata={"annotations": {OPTIONS: options}} if options else {}))

        more = [brought("v1", "Namespace", "extra", "")]
        self.west.kinds["v1"].append(("namespaces", "Namespace", False))
        for options in ("", "Prune=false"):
            self.both(namespace(options), "A move would delete the namespace `extra` with everything in it.", "`%s: Delete=false`" % OPTIONS, more=more)
        self.fine(namespace("Prune=false,Delete=false"), more=more)

    def test_an_operator(self):
        for version, kind in (("operators.coreos.com/v1alpha1", "Subscription"), ("operators.coreos.com/v1", "OperatorGroup"),
                              ("apiextensions.k8s.io/v1", "CustomResourceDefinition")):
            self.both(lambda: None, "The group brings an operator: %s `shops`." % kind, "Bind it to each member by itself", more=[brought(version, kind, "shops", "")])

    def test_a_kind_that_the_other_member_does_not_have(self):
        more = [brought("shop.example.test/v1", "Shop", "one")]
        text = "`west` does not know the kind `Shop` of `shop.example.test/v1`, so the group could not start there."
        for served in ({}, {"shop.example.test/v2": [("shops", "Shop", True)]}, {"shop.example.test/v1": [("carts", "Cart", True)]}):
            with mock.patch.dict(self.west.kinds, served):
                self.both(lambda: None, text, more=more)
        with mock.patch.dict(self.west.kinds, {"shop.example.test/v1": [("shops", "Shop", True)]}):
            self.fine(lambda: None, more=more)

    def test_an_application_by_itself(self):
        """As the README shows it, for a person: the root brings the content, and nobody has records of it."""
        def shows(*found):
            self.world.root("east")["status"] = {"resources": [dict(brought(version, kind, name, space), version=version, status="Synced")
                                                               for version, kind, name, space in found]}

        self.fine(lambda: None, more=None)
        shows(("v1", "PersistentVolumeClaim", "data", DATA), ("v1", "ConfigMap", "settings", "other"))
        self.refused("Nothing takes the volume claim `data` in `shop` away", more=None)
        self.east.find("v1", "PersistentVolumeClaim", "data", DATA)["metadata"]["annotations"] = {TRACKING: "root-production-east:/PersistentVolumeClaim:shop/data"}
        self.run_it(more=None)
        self.east.put(thing("v1", "PersistentVolumeClaim", "box", "other", spec={"volumeName": "x"}))
        self.refused("in the namespace `other`, and there is the volume claim `box`", more=None)

    def test_while_the_hub_works(self):
        """Then things are half there, and that is no reason to stop a person who waits for the end of the move."""
        self.placed()
        self.world.still = True
        self.world.claim("east", "left", "pvc-of-left")
        self.world.status("Relocating", "RunningFinalSync")
        self.refused("the hub works on the group: Relocating", limit=60)


class Proof(Case):
    def setUp(self):
        super().setUp()
        self.placed()
        self.world.still = True

    def missing(self, change, text):
        with self.subTest(text):
            self.world.reset()
            self.placed()
            self.world.still = True
            change()
            found = self.read()
            self.assertEqual("partial", found.name)
            self.assertIn(text, found.reason)

    def test_what_the_hub_says(self):
        def says(**more):
            return lambda: self.world.status("Deployed", "Completed", **more)

        def condition(kind, **more):
            return lambda: next(one for one in self.world.control()["status"]["conditions"] if one["type"] == kind).update(more)

        def newer():
            self.world.control()["metadata"]["generation"] += 1

        self.missing(newer, "the hub works on the group: Deployed, Completed.")
        self.missing(lambda: self.world.status("Deployed", "SettingUpVolRep"), "the hub works on the group: Deployed, SettingUpVolRep. `Available` is `False`")
        self.missing(lambda: self.world.control().pop("status"), "the hub works on the group: no phase, no progress.")
        for kind in ("Available", "PeerReady", "Protected"):
            self.missing(says(**{kind: "False"}), "`%s` is `False`: of %s" % (kind, kind))
            self.missing(says(**{kind: "Unknown"}), "`%s` is `Unknown`" % kind)
            self.missing(condition(kind, observedGeneration=0), "DRPlacementControl/production does not say `%s` yet" % kind)
            self.missing(lambda: [one.pop("observedGeneration") for one in self.world.control()["status"]["conditions"] if one["type"] == kind],
                         "DRPlacementControl/production does not say `%s` yet" % kind)
        self.missing(lambda: self.world.control()["status"].pop("observedGeneration"), "the hub works on the group: Deployed, Completed.")
        self.missing(lambda: self.world.control()["status"]["resourceConditions"]["resourceMeta"].update(namespace=SPACE),
                     "the hub protects the volumes in the namespace `openshift-gitops`, and not those in `shop`")
        self.missing(lambda: self.world.control()["status"].pop("resourceConditions"), "the hub does not say yet which volumes it protects")

    def test_the_hub_has_lost_a_member(self):
        """It still calls the group protected and ready for a move, but no move could end (seen in the lab)."""
        def member(name):
            return self.world.hub.find(world.JOINED, "ManagedCluster", name)

        for name in NAMES:
            for status in ("Unknown", "False"):
                self.missing(lambda: member(name)["status"]["conditions"][1].update(status=status),
                             "the hub has no contact with `%s` now: `ManagedClusterConditionAvailable` is `%s`" % (name, status))
            self.missing(lambda: member(name).pop("status"), "the hub has no contact with `%s` now" % name)
            self.missing(lambda: self.world.hub.drop(member(name)), "the hub has no contact with `%s` now" % name)

    def test_where_the_hub_wants_the_group(self):
        for names, text in (((), "the hub has decided for no member"), (("east", "west"), "the hub has decided for `east` and `west`"),
                            (("north",), "the hub has decided for `north`"), (("west",), "the protection on `west` is not the primary one yet")):
            self.missing(lambda: self.world.decide(*names), text)
        self.missing(lambda: self.world.hub.drop(self.world.hub.find(world.OCM, "PlacementDecision", GROUP + "-decision-1", SPACE)), "for no member")

    def test_the_member_with_the_group(self):
        east = self.world.apis["east"]

        def guard(**status):
            return lambda: self.world.guard("east")["status"].update(status)

        def root(**metadata):
            return lambda: self.world.root("east")["metadata"].update(metadata)

        self.missing(guard(state="Unknown"), "the protection on `east` is not the primary one yet")
        self.missing(lambda: self.world.guard("east")["spec"].update(replicationState="secondary"), "the protection on `east` is not the primary one yet")
        self.missing(guard(protectedPVCs=[{"name": "data"}]), "the volume `data-cache-0` on `east` is not protected yet")
        self.missing(lambda: [east.drop(one) for one in east.all("v1", "PersistentVolumeClaim")], "`east` has no volume claim in the namespace `shop`")
        self.missing(lambda: self.world.volume("east", "pvc-of-data")["spec"].update(persistentVolumeReclaimPolicy="Delete"),
                     "the volume `pvc-of-data` would lose its data together with its claim")
        self.missing(lambda: east.drop(self.world.root("east")), "the root of the group is not on `east` yet")
        for change in ({"annotations": {}}, {"finalizers": []}, {"annotations": {protection.PLACED: "openshift-gitops/other"}}):
            self.missing(root(**change), "the hub has not taken `root-production-east` on `east` over yet")

    def test_the_root_is_that_of_a_lost_hub(self):
        """All that the root says is old. One day after the loss, it would go, with the content. Only a work on this hub holds it."""
        def work(**metadata):
            return lambda: self.world.works()[0]["metadata"].update(metadata)

        for change in (lambda: self.world.hub.drop(self.world.works()[0]), work(annotations={protection.PLACED: "openshift-gitops/other"}),
                       work(deletionTimestamp="2026-12-24T00:00:00Z")):
            self.missing(change, "the hub has not taken `root-production-east` on `east` over yet")

    def test_the_root_is_held_for_the_other_member(self):
        def moved():
            [work] = self.world.works()
            self.world.hub.drop(work)
            self.world.hub.put(dict(work, metadata=dict(work["metadata"], namespace="west")))

        self.missing(moved, "the hub has not taken `root-production-east` on `east` over yet")
        self.assertEqual([1], [len(self.world.hub.all(WORK, "ManifestWork", "west")) - 1])  # the other one is that of the protection

    def test_the_other_member(self):
        west = self.world.apis["west"]
        for change, text in (
                (lambda: self.world.guard("west")["status"].update(state="Unknown"), "the protection on `west` is not the second one yet"),
                (lambda: west.drop(self.world.guard("west")), "the protection on `west` is not the second one yet"),
                (lambda: self.world.guard("west")["spec"].update(replicationState="primary"), "the protection on `west` is not the second one yet"),
                (lambda: west.put(thing("v1", "PersistentVolumeClaim", "data", DATA, spec={})), "`west` still has `data`"),
                (lambda: west.put(thing(ARGO, "Application", "root-production-west", SPACE, spec={"project": "root-production"})), "`west` still has `root-production-west`"),
                (lambda: west.put(thing(ARGO, "Application", "shop", SPACE, spec={"project": "x"}, metadata={"annotations": {
                    TRACKING: "root-production-west:argoproj.io/Application:openshift-gitops/shop"}})), "`west` still has `shop`")):
            self.missing(change, text)
        west.put(thing(ARGO, "Application", "of-others", SPACE, spec={"project": "x"}))

    def test_another_group_ends_in_the_same_namespace(self):
        for name in NAMES:
            self.world.hub.put(thing(WORK, "ManifestWork", "orders-shop-vrg-mw", name, metadata={"deletionTimestamp": "2026-12-24T00:00:00Z"}))
        self.assertEqual("present", self.read().name)

    def test_the_object_stores(self):
        """The hub calls the group protected in each of these cases."""
        for name in NAMES:
            store = self.world.stores[name]
            for key, claim in (("v1.PersistentVolume/pvc-of-data", "data"), ("v1.PersistentVolumeClaim/shop/data-cache-0", "data-cache-0")):
                self.missing(lambda: store.keys.remove("shop/production/" + key), "the object store of `%s` has no copy of the volume `%s`" % (name, claim))
            self.missing(lambda: store.keys.remove("shop/production/v1alpha1.VolumeReplicationGroup/a"),
                         "the object store of `%s` has no copy of the protection itself" % name)
            self.missing(lambda: setattr(store, "status", 503), "the object store of `%s` gives no answer: status 503, AccessDenied" % name)
            self.missing(lambda: self.world.hub.drop(self.world.hub.find("v1", "Secret", "secret-" + name, "openshift-operators")),
                         "the object store of `%s` gives no answer: status 403" % name)
            self.missing(lambda: self.world.hub.find(RAMEN, "DRCluster", name)["spec"].update(s3ProfileName="other"),
                         "the object store of `%s` gives no answer: the operator of the hub does not know it yet" % name)
        self.missing(lambda: self.world.hub.drop(self.world.hub.find("v1", "ConfigMap", "ramen-hub-operator-config", "openshift-operators")), "does not know it yet")
        self.missing(lambda: self.world.hub.drop(self.world.hub.find("v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed")),
                     "gives no answer: the hub trusts no authority")
        self.missing(lambda: self.world.hub.find("v1", "ConfigMap", "trusted-ca-bundle", "openshift-config-managed")["data"].update({
            "ca-bundle.crt": pathlib.Path(self.world.stores["east"].cert).read_text()}), "the object store of `west` gives no answer: [SSL")

    def test_a_store_with_the_certificate_of_another_one(self):
        """The authority is right, but the certificate is for `localhost`."""
        def elsewhere():
            settings = self.world.hub.find("v1", "ConfigMap", "ramen-hub-operator-config", "openshift-operators")["data"]
            settings["ramen_manager_config.yaml"] = settings["ramen_manager_config.yaml"].replace("https://localhost", "https://127.0.0.1")

        self.missing(elsewhere, "the object store of `east` gives no answer: [SSL")

    def test_one_store_for_both(self):
        """The loss of that site would take all copies."""
        def same():
            self.world.hub.find(RAMEN, "DRCluster", "west")["spec"].update(s3ProfileName="s3profile-east-ocs")

        self.missing(same, "both members have their copies in the same object store")

    def test_a_volume_without_a_disk_yet(self):
        self.world.apis["east"].put(thing("v1", "PersistentVolumeClaim", "late", DATA, spec={}, metadata=world.CLAIMS["data-cache-0"]))
        self.world.guard("east")["status"]["protectedPVCs"].append({"name": "late"})
        self.assertIn("has no copy of the volume `late`", self.read().reason)


class Alone(unittest.TestCase):
    """What a person runs has no runtime of Bootwright."""

    def test_the_signature(self):
        """The example of the vendor, https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html"""
        found = protection.signed("/", "max-keys=2&prefix=J", "examplebucket.s3.amazonaws.com", "20130524T000000Z",
                                  ["AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"], "us-east-1")
        self.assertEqual("AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-content-sha256;x-amz-date,"
                         " Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7", found["authorization"])

    def test_the_pages_that_the_messages_name(self):
        root = world.HERE.parents[2]
        self.assertIn("\n## Where a group is\n", (root / "knowledge_base/operations/metro-dr.md").read_text())
        self.assertIn("\n## The copies are gone\n", (world.HERE.parent / "README.md").read_text())


@unittest.skipUnless(world.fake_api.REAL, "neither `oc` nor `kubectl` is installed")
class ByHand(Case):
    def client(self, name):
        return protection.Client(self.world.apis[name].kubeconfig)

    def test_what_is_not_there(self):
        """Only what the API names is surely not there. A kind that it does not serve can come later."""
        self.assertIsNone(self.client("hub-a").raw("/apis/%s/namespaces/%s/drplacementcontrols/none" % (RAMEN, SPACE)))
        with mock.patch.dict(self.world.hub.kinds, clear=False):
            del self.world.hub.kinds[RAMEN]
            self.world.hub.broken = [("/apis/%s/drpolicies/x" % RAMEN, world.fake_api.fake_cluster.NOT_SERVED)]
            with self.assertRaises(protection.NoAnswer) as raised:
                self.client("hub-a").raw("/apis/%s/drpolicies/x" % RAMEN)
        self.assertIn("could not find the requested resource", str(raised.exception))

    def test_a_change_at_the_same_time(self):
        found = json.loads(json.dumps(self.world.hub.find(RAMEN, "DRPolicy", "metro-dr")))
        self.client("hub-a").patch(found, [{"op": "add", "path": "/spec/x", "value": 1}])
        with self.assertRaises(protection.NoAnswer):
            self.client("hub-a").patch(found, [{"op": "add", "path": "/spec/x", "value": 2}])
        self.assertEqual(1, self.world.hub.find(RAMEN, "DRPolicy", "metro-dr")["spec"]["x"])


if __name__ == "__main__":
    unittest.main()
