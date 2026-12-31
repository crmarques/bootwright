"""The program of the add-on with a hub, two members and their controllers: by the program, and by a person, who uses the real client.

Proves: METRO-DR-10, METRO-DR-11, METRO-DR-12, METRO-DR-13, ADDONS-37, ADDONS-44, RUNBOOK-7, RUNBOOK-14
"""

import json
import pathlib
import re
import sys
import unittest
from unittest import mock

import yaml

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import world  # noqa: E402
from world import ARGO, CASCADE, GROUP, MARK, RAMEN, SPACE, WORK, Case, protect, thing  # noqa: E402

from bootwright import kube  # noqa: E402

FLOW = {one["name"]: one for one in yaml.safe_load((world.HERE.parent / "addon.yaml").read_text())["spec"]["flow"]}
FAILED_OVER = {"preferredCluster": "east", "action": "Failover", "failoverCluster": "west"}


README = " ".join((world.HERE.parents[2] / "extensions/argocd/README.md").read_text().split())


class Protect(Case):
    def test_first_build(self):
        """The engines read Git only after it. So the root is there before and brings nothing yet."""
        self.world.apply()
        self.assertEqual("partial", self.read().name)
        before = self.world.runs()
        self.assertEqual([], self.run_it().notes)
        self.assertEqual({"preferredCluster": "east"}, self.world.says())
        self.assertEqual(["pvc-of-data", "pvc-of-data-cache-0", GROUP], [one[1] for one in self.world.writes()])
        self.assertEqual({}, self.world.children("east"))
        self.world.hand_over()
        self.assertEqual(before, {name: uid for name, uid in self.world.runs().items() if name in before})
        self.assertEqual({"shop", "cache"}, set(self.world.children("east")))
        self.run_it()
        self.assertEqual(3, len(self.world.writes()))
        self.assertEqual("present", self.read().name)

    def test_a_group_that_ran_before(self):
        """The hub takes the root over in place."""
        self.world.ran_before()
        before = self.world.runs()
        self.world.apply()
        self.run_it()
        self.assertEqual((before, []), (self.world.runs(), self.world.gone))

    def test_the_engine_files_have_no_finalizer_yet(self):
        self.world.git["cache"] = False
        self.world.ran_before()
        self.world.apply()
        said = self.refused("On `east`, the finalizer `%s` is missing at `cache`. " % CASCADE, "clusters/production/*.yaml", "commit and push")
        self.assertEqual({}, self.world.says())
        self.world.git["cache"] = True  # what the command does with the files is in the tests of the engine
        self.assertIn(re.search("`(grep.*?)`", said)[1].replace("clusters/production", "clusters/<group>"), README)
        self.run_it()

    def test_a_cut_at_each_write(self):
        for number in (1, 2, 3):
            for when in ("before", "after"):
                with self.subTest(number=number, when=when):
                    self.world.reset()
                    self.world.apply()
                    before, self.world.cut = self.world.runs(), (number, when)
                    with self.assertRaises(world.Cut):
                        self.run_it()
                    self.world.turns()
                    self.run_it()
                    self.assertEqual({"preferredCluster": "east"}, self.world.says())
                    self.assertEqual({"Retain"}, set(self.world.policies().values()))
                    self.world.hand_over()
                    self.assertEqual(before, {name: uid for name, uid in self.world.runs().items() if name in before})
                    self.assertEqual((3, []), (len(self.world.writes()), self.world.gone))

    def test_nobody_hears_of_a_write(self):
        self.world.apply()
        self.world.hub.lost = self.world.apis["east"].lost = True
        self.run_it()
        self.assertEqual(3, len(self.world.writes()))

    def test_each_volume_retains_before_the_hub_hears_of_the_group(self):
        self.world.apply()
        self.world.cut = (3, "before")
        with self.assertRaises(world.Cut):
            self.run_it()
        self.assertEqual(({"Retain"}, {}), (set(self.world.policies().values()), self.world.says()))

    def test_another_hub(self):
        """It comes from a backup without the place, or it was built anew. The members know where the group is."""
        for action, fields in ((None, {"preferredCluster": "west"}), ("Relocate", {"preferredCluster": "west", "action": "Relocate"}),
                               ("Failover", FAILED_OVER)):
            with self.subTest(action):
                self.world.reset()
                self.on_west(action)
                before = self.world.runs("west")
                self.run_it()
                self.assertEqual((fields, before), (self.world.says(), self.world.runs("west")))
                self.assertEqual({}, self.world.runs("east"))

    def test_an_old_place_from_a_backup(self):
        """The hub waits for a person, or asks for a fence of the member where the group runs. The command moves nothing."""
        for old, action in ((dict(FAILED_OVER, preferredCluster="west", failoverCluster="east"), "Relocate"),
                            ({"preferredCluster": "east"}, "Failover"), ({"preferredCluster": "east", "action": "Relocate"}, "Failover"),
                            (dict(FAILED_OVER, preferredCluster="west", failoverCluster="east"), None)):
            with self.subTest(old, action=action):
                self.world.reset()
                self.on_west(action)
                self.world.control()["spec"].update(old)
                before = self.world.runs("west")
                said = self.refused("The group runs on `west`", "do NOT cut `west` off", "moves nothing: ", json.dumps(old))
                self.assertEqual("partial", self.read().name)
                self.assertIn("do NOT cut `west` off", self.read().reason)
                self.patched(said)
                # Nothing of the old place is left, also not a field that the operator does not look at now.
                self.assertEqual(FAILED_OVER if action == "Failover" else {"preferredCluster": "west", **({"action": action} if action else {})}, self.world.says())
                self.run_it()
                self.assertEqual((before, {}), (self.world.runs("west"), self.world.runs("east")))
                self.assertEqual([], self.world.gone)

    def patched(self, said):
        """A person does what the last command of the text says."""
        command = re.findall("`oc (patch .*?)`", said)[-1]
        found = re.fullmatch(r"patch drplacementcontrol production -n openshift-gitops --type merge -p '(.*)'", command)
        control = self.world.control()
        control["spec"] = {name: value for name, value in {**control["spec"], **json.loads(found[1])["spec"]}.items() if value is not None}
        control["metadata"]["generation"] += 1

    def test_a_move_that_a_person_began_goes_on(self):
        """The hub works, and the program neither helps nor stops it."""
        self.placed()
        self.world.still = True
        self.world.control()["spec"].update(preferredCluster="west", action="Relocate")
        self.world.status("Relocating", "RunningFinalSync")
        self.refused("the hub works on the group: Relocating, RunningFinalSync", limit=60)

    def test_only_a_person_knows_where_the_group_is(self):
        for change, text in ((lambda: self.world.workloads("west"), "both members have volume claims in `shop`"),
                             (lambda: [self.world.guard_work(name, "primary") for name in world.NAMES], "both members say that they are the primary one"),
                             (lambda: [self.world.guard_work(name, "secondary") for name in world.NAMES], "so a move was cut off")):
            with self.subTest(text):
                self.world.reset()
                self.world.apply()
                change()
                for work in self.world.hub.all(WORK, "ManifestWork"):
                    self.world.hub.drop(work)
                self.refused("Only a person can say where the group is: ", text, "`Where a group is` in knowledge_base")
                self.assertEqual({}, self.world.says())

    def test_nobody_guesses_for_a_lost_member(self):
        """The living one has volumes, but they can be old ones. The group can run on the lost one with others."""
        self.world.apply()
        self.world.apis["west"].silent = True
        self.refused("Only a person can say where the group is: `west` is lost", "`Where a group is` in knowledge_base", lost=("west",))
        self.world.guard_work("east", "secondary")
        self.refused("Only a person can say where the group is: `west` is lost", lost=("west",))
        self.assertEqual({}, self.world.says())

    def test_a_refusal_of_the_hub(self):
        """Waiting does not help, so it ends at once."""
        self.world.apply()
        self.world.hub.broken = [("PATCH", self.world.hub.status(403, "Forbidden", "you may not change this"))]
        with self.assertRaises(kube.Refused) as raised:
            self.run_it()
        self.assertEqual("Forbidden", raised.exception.reason)
        self.assertEqual({}, self.world.says())

    def test_a_member_is_lost_and_the_group_is_on_the_other_one(self):
        """The fence of the lost one stays, and nothing says that all is well."""
        self.on_west("Failover")
        self.run_it()
        self.world.apis["east"].silent = True
        self.world.still = True
        self.world.status("FailedOver", "Cleaning Up", Available="True", Protected="False", PeerReady="False")
        self.world.decide("east", "west")
        self.world.stores["east"].status = 503
        [note] = self.run_it(lost=("east",)).notes
        self.assertIn("`east` is lost, so nothing can move there until it is back", note["message"])
        self.assertIn("runs on `west`", note["message"])
        self.assertEqual("present", self.read(lost=("east",)).name)
        self.world.status("FailedOver", "Cleaning Up", Available="False")
        self.refused("`Available` is `False`", limit=60, lost=("east",))
        self.world.status("FailedOver", "Cleaning Up", Available="True")
        for name, told in (("east", "present"), ("west", "partial")):  # the lost one is not asked for
            self.world.hub.find(world.JOINED, "ManagedCluster", name)["status"]["conditions"][1].update(status="Unknown")
            self.assertEqual(told, self.read(lost=("east",)).name)
        self.world.hub.find(world.JOINED, "ManagedCluster", "west")["status"]["conditions"][1].update(status="True")
        self.world.stores["west"].keys.remove("shop/production/v1.PersistentVolume/pvc-of-data")
        self.assertIn("the object store of `west` has no copy of the volume `data`", self.read(lost=("east",)).reason)

    def test_a_member_is_lost_with_the_hub(self):
        """Without the lost one, only a person says where the group is, also when the living one is sure."""
        self.on_west("Failover")
        self.world.apis["east"].silent = True
        said = self.refused("The group runs on `west`", "nothing about it", lost=("east",))
        self.patched(said)
        self.assertEqual(FAILED_OVER, self.world.says())

    def test_the_member_with_the_group_is_lost(self):
        """Bootwright stops before this program then (GROUPS-11). What the hub says is old, and it has decided for the lost one."""
        self.placed()
        self.world.still = self.world.apis["east"].silent = True
        self.refused("the hub has decided for `east`", limit=60, lost=("east",))

    def test_a_silent_member(self):
        self.world.apply()
        self.world.apis["west"].silent = True
        self.refused("gives no answer", limit=60)

    def test_a_person_says_it_at_the_same_time(self):
        self.world.apply()

        def person():
            self.world.control()["spec"]["preferredCluster"] = "west"
            self.world.hub.put(self.world.control())

        self.world.hub.before = person
        self.world.still = True
        self.refused("the hub works on the group", limit=60, writes=["pvc-of-data", "pvc-of-data-cache-0"])
        self.assertEqual({"preferredCluster": "west"}, self.world.says())

    def test_an_earlier_protection_still_ends(self):
        """The operator would take its work for the new one, and protect nothing."""
        self.world.apply()
        for name in world.NAMES:
            self.world.hub.put(thing(WORK, "ManifestWork", "production-shop-vrg-mw", name, metadata={"finalizers": ["x"], "deletionTimestamp": "now"}))
        self.world.still = True
        self.refused("the hub still takes an earlier protection away", limit=60, writes=["pvc-of-data", "pvc-of-data-cache-0"])
        self.world.guard_work("west", "secondary")  # that of the other member is gone already
        self.refused("the hub still takes an earlier protection away", limit=60)
        self.world.still = False
        self.run_it()
        self.assertEqual("primary", self.world.guard("east")["spec"]["replicationState"])

    def test_half_a_command_moves_nothing(self):
        """Without the first field, the operator ignores the other two. With it, they would start a move."""
        self.world.apply()
        self.world.control()["spec"].update(action="Failover", failoverCluster="west")
        self.run_it()
        self.assertEqual({"preferredCluster": "east"}, self.world.says())

    def test_a_volume_that_comes_later(self):
        self.placed()
        self.world.claim("east", "more", "pvc-of-more", metadata=world.CLAIMS["data-cache-0"])
        self.assertIn("the volume `more` on `east` is not protected yet", self.still_read().reason)
        self.world.turns(1)
        self.assertEqual("present", self.read().name)
        self.assertEqual("Retain", self.world.policies()["pvc-of-more"])

    def still_read(self):
        self.world.still, answer = True, self.read
        try:
            return answer()
        finally:
            self.world.still = False

    def test_read(self):
        self.assertEqual("absent", self.read().name)
        self.placed()
        self.world.stores["west"].keys.clear()
        found = self.read()
        self.assertEqual("partial", found.name)
        self.assertIn("the object store of `west` has no copy of the volume `data`", found.reason)

    # --- By hand ---

    def test_by_hand(self):
        self.assertEqual("%dm" % (protect.LIMIT // 60), FLOW["protect"]["timeout"])
        self.world.apply()
        before = self.world.runs()
        with mock.patch.object(protect, "LIMIT", 60):
            book = world.book(self.world)
        self.assertEqual([], book.follow(times=2))
        self.assertEqual({"preferredCluster": "east"}, self.world.says())
        self.assertEqual({"Retain"}, set(self.world.policies().values()))
        self.assertEqual(3, len(self.world.writes()))
        self.world.hand_over()
        self.assertEqual(before, {name: uid for name, uid in self.world.runs().items() if name in before})
        self.assertEqual("present", self.read().name)
        book.check_shell(self)

    def test_by_hand_refused(self):
        self.world.workloads("west")
        self.world.apply()
        with mock.patch.object(protect, "LIMIT", 2):
            book = world.book(self.world)
        [(_, printed)] = book.follow()
        self.assertIn("STOP. Only a person can say where the group is: both members have volume claims in `shop`", printed)
        for claim in self.world.apis["west"].all("v1", "PersistentVolumeClaim"):
            self.world.apis["west"].drop(claim)
        self.world.apis["west"].silent = True
        [(_, printed)] = book.follow()
        self.assertIn("This did not succeed in 2 seconds", printed)
        self.assertEqual([], self.world.writes())


class Remove(Case):
    """The workloads go on where they are, each object with its UID, and every volume retains its data."""

    def setUp(self):
        super().setUp()
        self.before = self.placed()
        self.take_finalizers()

    def take_finalizers(self):
        """The commit of a person: the engine brings it to the member."""
        self.world.git = dict.fromkeys(self.world.git, False)
        self.world.turns(1)

    def again(self):
        self.world.reset()
        self.before = self.placed()
        self.take_finalizers()

    def end(self):
        self.run_it("remove")
        self.world.clear()
        self.world.turns()

    def ended(self):
        self.assertEqual((self.before, [], []), (self.world.runs(), self.world.gone, self.world.early))
        self.assertEqual({}, self.world.runs("west"))
        self.assertEqual({"Retain"}, set(self.world.policies().values()))
        self.assertFalse(any(protect.KEPT in one["metadata"].get("annotations", {}) for one in self.world.apis["east"].all("v1", "PersistentVolume")))
        for kind, name in (("Application", "root-production-east"), ("AppProject", "root-production")):
            metadata = self.world.apis["east"].find(ARGO, kind, name, SPACE)["metadata"]
            self.assertEqual((kube.owner(MARK), False, False), (metadata["labels"][kube.OWNER], "finalizers" in metadata, "ownerReferences" in metadata))
        self.assertEqual([None, None], [self.world.guard(name) for name in world.NAMES])
        for version, kind in ((ARGO, "Application"), (ARGO, "ApplicationSet"), (ARGO, "AppProject"), (RAMEN, "DRPlacementControl"), (world.OCM, "Placement"),
                              (WORK, "ManifestWork")):
            self.assertEqual([], self.world.hub.all(version, kind), kind)

    def test_the_controllers_do_harm(self):
        """What the program is here for: the same deletion without it."""
        self.world.git = dict.fromkeys(self.world.git, True)
        self.world.turns(1)
        self.world.delete("hub-a", self.world.part("ApplicationSet"))
        self.world.turns()
        self.assertEqual(({}, [set(), set()]), (self.world.runs(), [{key for key in one.keys if "Persistent" in key} for one in self.world.stores.values()]))

    def test_the_end(self):
        self.end()
        self.ended()
        self.run_it("remove")
        self.ended()
        self.assertEqual("absent", self.read().name)

    def test_the_finalizers_are_still_there(self):
        self.world.git["shop"] = True
        self.world.turns(1)
        said = self.refused("On `east`, `shop` still have the finalizer", "clusters/production/*.yaml", operation="remove")
        self.assertIn(re.search("`(sed.*?)`", said)[1].replace("clusters/production", "clusters/<group>"), README)

    def test_a_cut_at_each_write(self):
        """It is cut before and after each write, and the controllers go on meanwhile. Then `destroy` ends it, or `apply` takes it back."""
        self.run_it("remove")
        number = self.world.count
        self.assertGreater(number, 9)
        for goes_on in (self.end, self.protect_again):
            for count in range(4, number + 1):  # the first three are those of `program`
                for when in ("before", "after"):
                    for turns in (0, 12):
                        with self.subTest(goes_on.__name__, count=count, when=when, turns=turns):
                            self.again()
                            self.world.cut = (count, when)
                            with self.assertRaises(world.Cut):
                                self.run_it("remove")
                            self.world.turns(turns)
                            goes_on()

    def protect_again(self):
        """`apply` brings the content again and connects the program."""
        self.world.apply()
        self.world.git = dict.fromkeys(self.world.git, True)
        self.world.turns(1)
        self.run_it()
        self.assertEqual("present", self.read().name)
        self.assertEqual((self.before, [], {}), (self.world.runs(), self.world.gone, self.world.runs("west")))
        self.assertIn(CASCADE, self.world.root("east")["metadata"]["finalizers"])
        self.assertEqual("primary", self.world.guard("east")["spec"]["replicationState"])

    def test_a_volume_that_was_made_under_protection(self):
        """Its policy is only a loan of the operator, who would take it back at the end."""
        self.world.claim("east", "more", "pvc-of-more", metadata=world.CLAIMS["data-cache-0"])
        self.world.turns(1)
        self.assertIn(protect.KEPT, self.world.volume("east", "pvc-of-more")["metadata"]["annotations"])
        self.before = self.world.runs()
        self.end()
        self.ended()

    def test_a_controller_takes_its_time(self):
        """Each deletion waits for what has to come first. At the end of the program, nothing of the protection is left."""
        for slow in (("sets",), ("pull",), ("sets", "pull"), ("agents",), ("operator",)):
            with self.subTest(slow):
                self.again()
                self.world.slow = slow
                self.run_it("remove")
                self.assertEqual([None, None, []], [self.world.guard("east"), self.world.guard("west"), self.world.hub.all(WORK, "ManifestWork")])
                self.world.slow = ()
                self.end()
                self.ended()

    def test_the_root_has_not_come_yet(self):
        """Its work still has the finalizer, and the agent would bring it like this."""
        self.world.apis["east"].drop(self.world.root("east"))
        self.world.slow = ("pull", "agents")
        self.run_it("remove")
        self.assertEqual([], self.world.early)
        self.assertEqual((None, []), (self.world.guard("east"), self.world.gone))

    def test_a_person_forced_the_protection_off_the_hub(self):
        """The members still have it. It is not over, and a new one would protect nothing."""
        self.run_it("remove")
        number = self.world.count
        self.again()
        self.world.cut = (number - 2, "before")  # after it come only the marks of the root and its project
        with self.assertRaises(world.Cut):
            self.run_it("remove")
        self.world.hub.drop(self.world.control())
        self.world.still = True
        self.refused("the operator still takes the protection away", operation="remove", limit=60)
        for name in world.NAMES:  # and now only the hub still has something of it
            self.world.apis[name].drop(self.world.guard(name))
        self.refused("the operator still takes the protection away", operation="remove", limit=60)

    def test_the_protection_goes_as_when_a_person_deletes_it(self):
        """The operator takes what belongs to it away, in an order of its own. The lab saw only this way."""
        self.run_it("remove")
        self.assertEqual([("DELETE", "Background")], [one[2:] for one in self.world.writes() if one[1] == GROUP and one[2] == "DELETE"])

    def test_the_labels_of_others_stay(self):
        root, project = self.world.root("east"), self.world.apis["east"].find(ARGO, "AppProject", "root-production", SPACE)
        for one in (root, project):
            one["metadata"]["labels"] = {"team": "shop"}
        self.end()
        self.ended()
        for kind, name in (("Application", "root-production-east"), ("AppProject", "root-production")):
            self.assertEqual("shop", self.world.apis["east"].find(ARGO, kind, name, SPACE)["metadata"]["labels"]["team"])

    def test_a_writing_that_was_on_its_way(self):
        """The hub makes the work again right after its end."""
        self.world.late = True
        self.end()
        self.ended()
        self.assertFalse(self.world.late)
        self.assertEqual(2, len([one for one in self.world.writes() if one[1:3] == ("root-production-east-5f2c1", "DELETE")]))

    def test_nothing_is_changed_while(self):
        def moves():
            self.world.control()["spec"].update(preferredCluster="west", action="Relocate")
            self.world.status("Relocating", "RunningFinalSync")

        def asked():
            self.world.control()["metadata"]["generation"] += 1

        def forgot():
            del self.world.control()["spec"]["preferredCluster"]
            self.world.status("WaitForUser", "Paused")

        def twice():
            self.world.decide("east", "west")
            self.world.still = False
            self.world.sets()
            self.world.still = True

        def behind():
            """The application for the old member is gone, and its work is not."""
            [work] = self.world.works()
            self.world.hub.put(dict(work, metadata=dict(work["metadata"], namespace="west")))

        for change, text, more in ((moves, "The hub works on the group `production`: Relocating, RunningFinalSync. Wait until it is done, and delete nothing.", {}),
                                   (asked, "The hub works on the group `production`: Deployed, Completed. Wait", {}),
                                   (forgot, "The hub works on the group `production`: WaitForUser, Paused.", {}),
                                   (twice, "The hub still has the group `production` on two members.", {}),
                                   (behind, "The hub still has the group `production` on two members. Wait", {}),
                                   (lambda: None, "`west` is lost. The protection of `production` can only end when both members answer", {"lost": ("west",)}),
                                   (lambda: setattr(self.world.apis["west"], "silent", True), "gives no answer", {"limit": 60}),
                                   (lambda: setattr(self.world.apis["east"], "silent", True), "gives no answer", {"limit": 60}),
                                   (lambda: setattr(self.world.hub, "silent", True), "gives no answer", {"limit": 60})):
            with self.subTest(text):
                self.again()
                self.world.still = True
                change()
                self.refused(text, operation="remove", **more)

    def test_a_group_that_was_never_placed(self):
        """The first `apply` was refused. The volumes stay as they were."""
        self.world.reset()
        before = self.world.runs(), self.world.policies()
        self.world.apply()
        self.end()
        self.assertEqual((before, []), ((self.world.runs(), self.world.policies()), self.world.gone))
        self.assertEqual([], self.world.hub.all(RAMEN, "DRPlacementControl"))

    def test_a_member_falls_silent_on_the_way(self):
        """It waits there, and the next `destroy` goes on when the member answers again."""
        self.world.cut = (5, "after")
        with self.assertRaises(world.Cut):
            self.run_it("remove")
        self.world.apis["east"].silent = True
        self.refused("gives no answer", operation="remove", limit=60)
        self.world.apis["east"].silent = False
        self.end()
        self.ended()

    def test_the_other_member_had_the_group_before(self):
        """The hub left the project of the root there, with the mark that it had on the hub at that time. For the engine of this member it
        would be that of somebody else, when the group comes back without the hub."""
        west, project = self.world.apis["west"], {"name": "root-production", "namespace": SPACE, "labels": {kube.OWNER: "the-run-that-places"}}
        west.put(dict(self.world.part("AppProject"), metadata=project))
        self.end()
        self.ended()
        self.assertEqual([], west.all(ARGO, "AppProject"))

    def test_a_cut_while_the_core_deletes_the_objects(self):
        for number in range(len(world.CHART) + 1):
            with self.subTest(number):
                self.again()
                self.run_it("remove")
                for one in list(reversed(world.CHART))[:number]:
                    self.world.delete("hub-a", one)
                self.world.turns()
                self.end()
                self.ended()


if __name__ == "__main__":
    unittest.main()
