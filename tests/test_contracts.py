"""Offline consistency checks for the published fixtures. Requires PyYAML."""

import re
import unittest
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]
EXAMPLE = ROOT / "examples/cloud-platform"
INPUT = EXAMPLE / "input-files"
REPOS = EXAMPLE / "gitops-repos"
ADDONS = ROOT / "addons"
LOCAL = "https://kubernetes.default.svc"


def read(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


def targets(query, clusters):
    """Resolve only the OpenShift selectors used by this example."""
    if query["kind"] != "OpenShiftCluster":
        raise ValueError(query)
    if "names" in query:
        names = set(query["names"])
        if names <= clusters.keys():
            return names
        raise ValueError(names - clusters.keys())
    selector = query["selector"]
    if selector.keys() - {"matchLabels", "matchExpressions"}:
        raise ValueError(selector)
    expressions = selector.get("matchExpressions", [])
    if any(expr["operator"] != "In" for expr in expressions):
        raise ValueError(expressions)
    return {
        name
        for name, labels in clusters.items()
        if selector.get("matchLabels", {}).items() <= labels.items()
        and all(labels.get(expr["key"]) in expr["values"] for expr in expressions)
    }


class PlatformContracts(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.clusters = {}
        for path in INPUT.glob("clusters/*/cluster.yaml"):
            obj = read(path)
            if obj["kind"] == "OpenShiftCluster":
                cls.clusters[obj["metadata"]["name"]] = obj["metadata"]["labels"]
        cls.bindings = {
            path.stem: read(path)["spec"]
            for path in INPUT.glob("addon-bindings/*.yaml")
        }

    def test_prerequisites(self):
        for name, binding in self.bindings.items():
            local = binding.get("afterRefs", [])
            global_refs = binding.get("afterAllRefs", [])
            self.assertEqual(len(local + global_refs), len(set(local + global_refs)))
            for ref in local + global_refs:
                with self.subTest(binding=name, prerequisite=ref):
                    providers = targets(self.bindings[ref]["targets"], self.clusters)
                    self.assertTrue(providers)
                    if ref in local:
                        self.assertLessEqual(
                            targets(binding["targets"], self.clusters), providers
                        )

    def test_child_applications(self):
        expected = set()
        for name, binding in self.bindings.items():
            if "gitOps" not in binding:
                continue
            placement = binding["gitOps"]
            layer = placement["repositoryRef"]
            repo = read(INPUT / f"git/repositories/{layer}.yaml")["spec"]
            server = read(INPUT / f"git/servers/{repo['serverRef']}.yaml")["spec"]
            url = f"{server['managed']['url']}/{repo['project']}.git"
            access = read(INPUT / f"gitops/bindings/{layer}.yaml")["spec"]
            self.assertEqual(access["repositoryRef"], layer)
            eligible = targets(access["destination"], self.clusters)
            addon = binding["addon"]["name"]
            package = read(ADDONS / addon / "addon.yaml")["spec"]
            self.assertEqual(package["version"], binding["addon"]["version"])
            for cluster in targets(binding["targets"], self.clusters):
                self.assertIn(cluster, eligible)
                for step in package["flow"]:
                    if "k8s" not in step:
                        continue
                    prefix = f"{addon}-{name}" if package.get("repeatable") else addon
                    child = f"{prefix}-{step['name']}"
                    file = REPOS / layer / "argocd/clusters" / cluster / f"{child}.yaml"
                    self.assertNotIn(file, expected)
                    expected.add(file)
                    folder = placement.get("path", addon)
                    if "path" not in placement or placement.get("perCluster"):
                        folder += f"/clusters/{cluster}/{step['name']}"
                    with self.subTest(child=child, cluster=cluster):
                        self.assertTrue((REPOS / layer / folder).is_dir())
                        app = read(file)
                        self.assertEqual(app["apiVersion"], "argoproj.io/v1alpha1")
                        self.assertEqual(app["kind"], "Application")
                        self.assertEqual(
                            app["metadata"],
                            {"name": child, "namespace": "openshift-gitops"},
                        )
                        spec = app["spec"]
                        self.assertNotIn("sources", spec)
                        self.assertEqual(spec["project"], layer)
                        self.assertEqual(
                            spec["source"],
                            {
                                "repoURL": url,
                                "path": folder,
                                "targetRevision": repo["branch"],
                            },
                        )
                        destination = {"server": LOCAL}
                        if not access["access"].get("admin"):
                            (namespace,) = access["access"]["namespaces"]
                            destination["namespace"] = namespace
                        self.assertEqual(spec["destination"], destination)
        self.assertEqual(expected, set(REPOS.glob("*/argocd/clusters/*/*")))

    def test_delegated_project(self):
        docs = (
            (EXAMPLE / "README.md").read_text(encoding="utf-8").split("```yaml\n", 1)[1]
        )
        parent, project, root = yaml.safe_load_all(docs.split("```", 1)[0])
        self.assertEqual(root["spec"]["project"], parent["metadata"]["name"])
        self.assertEqual(root["spec"]["source"]["path"], "argocd/clusters/ocp-east")
        self.assertEqual(
            parent["spec"]["namespaceResourceWhitelist"],
            [
                {"group": "argoproj.io", "kind": "Application"},
            ],
        )
        grant = read(INPUT / "gitops/bindings/platform.yaml")["spec"]["access"]
        self.assertNotIn("admin", grant)
        self.assertEqual(project["metadata"]["name"], "platform")
        self.assertEqual(project["spec"]["clusterResourceWhitelist"], [])
        self.assertEqual(
            project["spec"]["destinations"], [{"server": LOCAL, "namespace": "shop"}]
        )
        allowed = [{"group": "", "kind": item["kind"]} for item in grant["kinds"]]
        self.assertTrue(all(item["group"] == "core" for item in grant["kinds"]))
        self.assertCountEqual(project["spec"]["namespaceResourceWhitelist"], allowed)
        for file in read(REPOS / "platform/apps/kustomization.yaml")["resources"]:
            obj = read(REPOS / "platform/apps" / file)
            self.assertEqual(obj["apiVersion"], "v1")
            self.assertIn({"group": "", "kind": obj["kind"]}, allowed)
            self.assertEqual(obj["metadata"]["namespace"], "shop")

    def test_playbook_contracts(self):
        for descriptor in ADDONS.glob("*/addon.yaml"):
            for step in read(descriptor)["spec"]["flow"]:
                if "ansible" in step:
                    action = step["ansible"]
                    self.assertIn(action["retry"], {"safe", "manual"})
                    for field in ("observe", "playbook"):
                        self.assertTrue(
                            (descriptor.parent / action[field]).is_file(), descriptor
                        )
                    self.assertNotEqual(action["observe"], action["playbook"])

    def test_ceph_source(self):
        hop = self.bindings["ceph-upgrade-01"]
        (cluster,) = hop["targets"]["names"]
        source = read(INPUT / f"clusters/{cluster}/cluster.yaml")["spec"]
        values = hop["inputs"]["values"]
        self.assertEqual(values["fromImage"], source["image"])
        self.assertEqual(values["fromPackagesVersion"], source["packages"]["version"])
        self.assertNotEqual(values["fromImage"], values["image"])

    def test_release_route(self):
        spec = (ROOT / "specs/gitops/versions.md").read_text(encoding="utf-8")
        (route,) = [
            doc
            for doc in re.findall(r"```yaml\n(.*?)```", spec, re.S)
            if "kind: ReleasePath" in doc
        ]
        obj = yaml.safe_load(route)
        cluster = obj["metadata"]["name"]
        release = read(INPUT / f"clusters/{cluster}/cluster.yaml")["spec"]["release"]
        current = release["version"]
        for step in obj["spec"]["steps"]:
            self.assertEqual(step["from"], current)
            self.assertLess(
                tuple(map(int, current.split("."))),
                tuple(map(int, step["to"].split("."))),
            )
            current = step["to"]
        # This is the hypothetical target stated in the release example.
        self.assertEqual((current, step["channel"]), ("4.22.27", "stable-4.22"))


if __name__ == "__main__":
    unittest.main()
