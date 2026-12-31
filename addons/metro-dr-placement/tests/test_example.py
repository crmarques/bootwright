"""The chart against the engine whose root it writes, and the example for one application against the chart. So neither of them gets old.

Proves: ADDONS-47, METRO-DR-11
"""

import json
import pathlib
import re
import sys
import unittest

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parents[2] / "runtime"), str(HERE.parents[2] / "extensions/argocd")]
from lib import applications  # noqa: E402

CHART = {one["kind"]: one for one in yaml.safe_load((HERE / "render.yaml").read_text())[0]["objects"]}
ENGINES, SPACE = {"url": "https://git.example.test/platform/engines.git", "branch": "main"}, "openshift-gitops"


class Example(unittest.TestCase):
    def test_the_root_is_that_of_the_engine(self):
        """Else the hand-over would name each difference, and stop."""
        for member in ("ocp-east", "ocp-west"):
            template = json.loads(json.dumps(CHART["ApplicationSet"]["spec"]["template"]).replace("{{name}}", member))
            engines = applications.root("root-production-" + member, "production", ENGINES, SPACE)
            # The hub gives it the address of the member, and its controller writes that of the own cluster in its place.
            self.assertEqual("{{server}}", template["spec"]["destination"]["server"])
            template["spec"]["destination"]["server"] = "https://kubernetes.default.svc"
            self.assertEqual((engines["metadata"]["name"], engines["spec"]), (template["metadata"]["name"], template["spec"]))
            for name, one in engines["metadata"]["annotations"].items():
                self.assertEqual(one, template["metadata"]["annotations"][name])
            limits = applications.limits_of_root("root-production-" + member, "production", ENGINES, SPACE)
            self.assertEqual((limits["metadata"]["name"], limits["spec"]), (CHART["AppProject"]["metadata"]["name"], CHART["AppProject"]["spec"]))

    def test_the_example_for_one_application(self):
        """The same four objects with other names. Only what the application may do, and where its content is, is its own."""
        page = (HERE.parents[2] / "knowledge_base/operations/one-application.md").read_text()
        [objects, [namespace]] = [list(yaml.safe_load_all(one)) for one in re.findall(r"^```yaml\n(.*?)^```$", page, re.DOTALL | re.MULTILINE)]
        text = json.dumps({one["kind"]: one for one in objects}).replace("orders", "production").replace("web-shop", "shop")
        example, chart = json.loads(text), json.loads(json.dumps(CHART))
        self.assertEqual((4, "Delete=false"), (len(objects), namespace["metadata"]["annotations"]["argocd.argoproj.io/sync-options"]))
        limits, content = example["AppProject"]["spec"], example["ApplicationSet"]["spec"]["template"]["spec"]
        self.assertEqual(([content["source"]["repoURL"]], [content["destination"]["namespace"]]),
                         (limits["sourceRepos"], [one["namespace"] for one in limits["destinations"]]))
        self.assertIn({"group": "", "kind": "Namespace"}, limits["clusterResourceWhitelist"])
        self.assertEqual("shop", content["destination"]["namespace"])
        for one in (example, chart):
            del one["AppProject"]["spec"], one["ApplicationSet"]["spec"]["template"]["spec"]["source"]
            del one["ApplicationSet"]["spec"]["template"]["spec"]["destination"]["namespace"]
        self.assertEqual(chart, example)


if __name__ == "__main__":
    unittest.main()
