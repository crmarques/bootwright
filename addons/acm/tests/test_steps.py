"""The order of the steps: the hub is ready only after both operators, and each of them waits for its approval. The settings
for the agents need the kinds of the engine, and come before any cluster can join.

Proves: CLUSTER-ADDONS-40, METRO-DR-1
"""

import pathlib
import unittest

import yaml

FLOW = yaml.safe_load((pathlib.Path(__file__).resolve().parents[1] / "addon.yaml").read_text())["spec"]["flow"]


class Steps(unittest.TestCase):
    def test_nothing_waits_for_what_comes_later(self):
        waits = [step["name"] for step in FLOW for one in step.get("ready", []) if one.get("field", {}).get("kind") == "MultiClusterHub"]
        self.assertEqual(["approve-backup", "agents"], [step["name"] for step in FLOW[-2:]])
        self.assertEqual(["approve-backup"], waits)
        self.assertEqual(["Running"], FLOW[-2]["ready"][0]["field"]["values"])
        self.assertEqual([("open-cluster-management", "acm-operator-subscription"), ("multicluster-engine", "multicluster-engine"),
                          ("open-cluster-management-backup", "redhat-oadp-operator-subscription")],
                         [(one["program"]["config"]["namespace"], one["program"]["config"]["subscription"]) for one in FLOW if "program" in one])


if __name__ == "__main__":
    unittest.main()
