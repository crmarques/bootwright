"""What counts as a proved pair: everything is there, then one part after the other is missing or wrong.

Proves: METRO-DR-1, METRO-DR-4, METRO-DR-5, METRO-DR-7, METRO-DR-8
"""

import json
import pathlib
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import world  # noqa: E402
from world import NAMES, pair  # noqa: E402


class Judgment(unittest.TestCase):
    def setUp(self):
        self.hub, self.members = world.on_the_hub(), {name: [*world.on_a_member(name), *world.answers()] for name in NAMES}

    def part(self, kind, name, member=None):
        return pair.one_of(self.members[member] if member else self.hub, kind, name)

    def driver(self, node):
        """What the storage driver of a node says about the addresses."""
        return self.part("CSIAddonsNode", node + "-nodeplugin", node.partition("-")[0])["status"]["networkFenceClientStatus"][0]

    def judge(self):
        return pair.Pair(NAMES, self.hub, self.members)

    def by_hand(self):
        """The same as a person gets it: from files, and the answers about the right in one of their own, one after the other."""
        with tempfile.TemporaryDirectory() as folder:
            files = []
            for name, items in [("hub", self.hub), *self.members.items()]:
                said = [json.dumps(one, indent=4) for one in items if one["kind"] == "SubjectAccessReview"]
                rest = json.dumps({"kind": "List", "items": [one for one in items if one["kind"] != "SubjectAccessReview"]})
                for number, content in enumerate([rest, "\n".join(said) + "\n"] if said else [rest]):
                    file = pathlib.Path(folder, "%s-%d" % (name, number))
                    file.write_text(content)
                    files.append(str(file) if name == "hub" else "%s=%s" % (name, file))
            done = subprocess.run([sys.executable, "-I", pair.__file__, *NAMES, *files],
                                  capture_output=True, text=True, check=True)
        return done.stdout.rstrip("\n")

    def missing(self, text):
        found = self.judge()
        self.assertEqual(("", {}), (found.refusal(), found.additions()))
        self.assertIn(text, found.problem())
        self.assertEqual(found.problem(), self.by_hand())

    def refused(self, *texts):
        found = self.judge()
        for text in texts:
            self.assertIn(text, found.refusal())
        self.assertEqual(found.refusal(), found.problem())
        self.assertEqual("!" + found.refusal(), self.by_hand())

    def test_proved(self):
        self.assertEqual("", self.judge().problem())
        self.assertEqual("", self.by_hand())

    def test_each_part_on_the_hub(self):
        for kind, name, change, text in [
            ("MirrorPeer", "metro-dr", {"phase": "Configuring", "message": "no agent"}, "MirrorPeer/metro-dr is `Configuring`: no agent"),
            ("MirrorPeer", "metro-dr", {}, "MirrorPeer/metro-dr is `not there`"),
            ("GitOpsCluster", "metro-dr", {"phase": "failed"}, "GitOpsCluster/metro-dr is `failed`"),
            ("DRCluster", "west", {"conditions": world.true("Clean", "CIDRsValidated")}, "DRCluster/west has no condition `Validated`"),
            ("DRCluster", "west", {"conditions": world.true("Clean", "Validated")}, "DRCluster/west has no condition `CIDRsValidated`"),
            ("DRCluster", "west", {"conditions": world.true("Validated", "CIDRsValidated")}, "DRCluster/west has no condition `Clean`"),
            ("DRCluster", "east", {"conditions": [dict(world.true("Clean")[0], observedGeneration=2)]}, "is from an older state"),
            ("DRCluster", "east", {"conditions": [*world.true("Clean"), {"type": "Validated", "status": "False", "message": "s3BucketNotFound"}]},
             "`Validated` of DRCluster/east is `False`: s3BucketNotFound"),
            ("DRPolicy", "metro-dr", {}, "DRPolicy/metro-dr has no condition `Validated`"),
            ("DRPolicy", "metro-dr", {"conditions": world.true("Validated")}, "no storage class is on both members"),
            ("DRPolicy", "metro-dr", {"conditions": world.true("Validated"), "sync": {"peerClasses": [
                {"clusterIDs": ["id-of-east"]}, {"clusterIDs": ["id-of-west"]}]}}, "no storage class is on both members"),
            ("ManagedCluster", "west", {"clusterClaims": []}, "no storage class is on both members"),
        ]:
            with self.subTest(text):
                self.setUp()
                self.part(kind, name)["status"] = change
                self.missing(text)

    def test_what_the_hub_has_not_made_yet(self):
        for kind, text in [("DRCluster", "the hub has no DRCluster/east yet"), ("DRPolicy", "the hub has no DRPolicy/metro-dr yet"),
                           ("MirrorPeer", "MirrorPeer/metro-dr is `not there`")]:
            with self.subTest(kind):
                self.setUp()
                self.hub = [one for one in self.hub if one["kind"] != kind]
                self.missing(text)

    def test_the_time_to_keep_work(self):
        for time, enough in [("24h0m0s", True), ("48h", True), ("INFINITE", True), ("23h59m0s", False), ("60m0s", False), (None, False)]:
            with self.subTest(time):
                self.part("Klusterlet", "klusterlet", "west")["spec"] = {"workConfiguration": {"appliedManifestWorkEvictionGracePeriod": time}}
                if enough:
                    self.assertEqual("", self.judge().problem())
                else:
                    self.missing("the agent of `west` keeps what a lost hub brought for")

    def test_the_right_of_the_agent(self):
        for number, one in enumerate(pair.REVIEWS["items"]):
            with self.subTest(one["spec"]["resourceAttributes"]):
                self.setUp()
                self.members["west"][number - 6]["status"] = {"allowed": False}
                self.missing("the agent of the hub may not %(verb)s %(resource)s of Argo CD on `west` yet" % one["spec"]["resourceAttributes"])
        self.members["west"] = [one for one in self.members["west"] if one["kind"] != "SubjectAccessReview"]
        self.missing("may not create applications of Argo CD on `west`")

    def test_a_node_without_an_address(self):
        """The product says nothing about it. More addresses of another node do not count for this one."""
        self.driver("east-1")["ClientDetails"][0]["cidrs"].append("192.0.2.12/32")
        self.driver("east-2")["ClientDetails"].clear()
        self.missing("a fence of `east` would miss east-2: the storage driver there did not tell its address")
        self.members["east"] = [one for one in self.members["east"] if one["metadata"].get("name") != "east-1-nodeplugin"]
        self.missing("a fence of `east` would miss east-1, east-2")
        self.members["east"] = [one for one in self.members["east"] if one["kind"] != "CSINode"]
        self.missing("a fence of `east` would miss each node")

    def test_addresses_are_added_and_none_goes(self):
        for before, more in [(None, ["192.0.2.11/32", "192.0.2.12/32"]), (["192.0.2.12"], ["192.0.2.11/32"]),
                             (["203.0.113.9/32", "192.0.2.8/30"], ["192.0.2.12/32"])]:
            with self.subTest(before):
                spec = self.part("DRCluster", "east")["spec"]
                spec.pop("cidrs", None)
                spec.update({"cidrs": before} if before else {})
                self.part("DRCluster", "east")["metadata"].update(uid="u", resourceVersion="7")
                patch = [{"op": "add", "path": "/spec/cidrs", "value": (before or []) + more}]
                self.assertEqual({"east": patch}, self.judge().additions())
                self.assertIn("the fence of `east` lacks addresses", self.judge().problem())
                sign, name, given = self.by_hand().split(" ", 2)
                self.assertEqual(("+", "east", [{"op": "test", "path": "/metadata/uid", "value": "u"},
                                                {"op": "test", "path": "/metadata/resourceVersion", "value": "7"}, *patch]), (sign, name, json.loads(given)))
        self.part("DRCluster", "east")["spec"]["cidrs"] = ["192.0.2.0/28"]  # a person chose a wider one, and it holds no other cluster
        self.assertEqual("", self.judge().problem())

    def test_a_fence_that_would_do_harm(self):
        for name, cidrs, texts in [
            ("east", ["192.0.2.0/24"], ["A fence of `east` would block 192.0.2.0/24", "a monitor of Ceph has 192.0.2.101/32"]),
            ("east", ["198.51.100.12/32"], ["A fence of `east` would block 198.51.100.12/32", "`west` uses the storage from 198.51.100.12/32"]),
            ("west", ["0.0.0.0/0"], ["A fence of `west`", "`east` uses the storage from 192.0.2.11/32"]),
            ("west", ["2001:db8::/64"], ["a monitor of Ceph has 2001:db8::3/128"]),
            ("west", ["storage.example.test"], ["no address", "storage.example.test"]),
        ]:
            with self.subTest(cidrs):
                self.setUp()
                self.part("DRCluster", name)["spec"]["cidrs"] = cidrs
                self.refused(*texts)

    def test_both_members_behind_one_address(self):
        for name in NAMES:
            self.driver(name + "-1")["ClientDetails"].append({"id": "x", "cidrs": ["203.0.113.1/32"]})
        self.refused("A fence of `east` would block 203.0.113.1/32", "`west` uses the storage from")

    def test_a_fenced_member(self):
        for state in ("Fenced", "ManuallyFenced"):
            self.part("DRCluster", "west")["spec"]["clusterFence"] = state
            self.refused("`west` is cut off from the storage", state)
        # Nobody wants the fence, and the storage still blocks the cluster.
        self.part("DRCluster", "west")["spec"]["clusterFence"] = ""
        self.assertEqual("", self.judge().problem())
        self.part("DRCluster", "west")["status"]["conditions"][0].update(status="False", message="Cluster successfully fenced")
        self.missing("`Clean` of DRCluster/west is `False`: Cluster successfully fenced")

    def test_the_value_of_a_lifted_fence(self):
        """A hub that gets it back from a backup lifts the fence once more. For this time it takes the member for a fenced one,
        and an old request can start the group on the other member, while it still runs on this one."""
        for state in ("Unfenced", "ManuallyUnfenced"):
            self.part("DRCluster", "west")["spec"]["clusterFence"] = state
            self.refused("`clusterFence` of DRCluster/west still is `%s`" % state, "When the phase is `Unfenced` and the condition `Clean` is `True`",
                         """oc patch drcluster west --type merge -p '{"spec":{"clusterFence":null}}'""")

    def test_a_lost_member(self):
        """The other one is still judged, also against the fence of the lost one, which has the most to do now."""
        del self.members["west"]
        self.part("DRCluster", "west")["spec"]["clusterFence"] = "Fenced"
        self.part("DRCluster", "west")["status"] = {}
        self.part("MirrorPeer", "metro-dr")["status"] = {"phase": "Configuring"}
        self.part("DRPolicy", "metro-dr")["status"] = {}
        self.assertEqual("", self.judge().problem())
        self.members["east"][-1]["status"] = {"allowed": False}
        self.missing("may not delete appprojects of Argo CD on `east`")
        self.part("DRCluster", "west")["spec"]["cidrs"].append("192.0.2.12/32")
        self.refused("A fence of `west` would block 192.0.2.12/32")


if __name__ == "__main__":
    unittest.main()
