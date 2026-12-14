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

    def test_reference_placement(self):
        self.assertEqual(set(self.clusters), {"ocp-east", "ocp-west", "hub-east", "hub-west"})
        sites = {site["name"] for site in read(INPUT / "environment.yaml")["spec"]["sites"]}
        self.assertEqual(sites, {"dc1", "dc2", "dc3"})
        machines = {}
        for path in (INPUT / "infra/machines").rglob("*.yaml"):
            for doc in yaml.safe_load_all(path.read_text()):
                machines[doc["metadata"]["name"]] = doc["spec"]
        for side, site in (("east", "dc1"), ("west", "dc2")):
            host = "ocp-" + side
            for cluster in (host, "hub-" + side):
                nodes = read(INPUT / f"clusters/{cluster}/cluster.yaml")["spec"]["nodes"]
                self.assertGreaterEqual(len(nodes), 3)
                for node in nodes:
                    machine = machines[node["machineRef"]]
                    self.assertEqual(machine["siteRef"], site)
                    backend = machine["hardware"]
                    if cluster == host:
                        self.assertTrue(backend["hostRef"])
                    else:
                        provider = read(INPUT / f"infra/providers/{backend['providerRef']}.yaml")
                        self.assertEqual(provider["spec"]["kubevirt"]["hostClusterRef"], host)
        storage = read(INPUT / "clusters/ceph-stretch/cluster.yaml")["spec"]["topology"]
        stretch = storage["stretch"]
        self.assertEqual(set(stretch["dataSiteRefs"]), {"dc1", "dc2"})
        self.assertEqual(machines[stretch["tiebreakerMachineRef"]]["siteRef"], "dc3")
        data_sites = {machines[h["machineRef"]]["siteRef"] for h in storage["hosts"]
                      if "osd" in h.get("labels", [])}
        self.assertEqual(data_sites, set(stretch["dataSiteRefs"]))
        fleet = read(INPUT / "fleets/cloud-platform.yaml")["spec"]
        self.assertEqual(fleet["hubs"], {"activeClusterRef": "hub-east", "passiveClusterRefs": ["hub-west"]})
        self.assertEqual(targets({"kind": "OpenShiftCluster", **fleet["members"]}, self.clusters),
                         {"ocp-east", "ocp-west"})
        self.assertEqual(self.bindings["fleet-policies"]["targets"]["names"], ["hub-east"])

    def test_prerequisites(self):
        for name, binding in self.bindings.items():
            dependencies = binding.get("dependsOn", {})
            local = dependencies.get("sameTargetRefs", [])
            global_refs = dependencies.get("allTargetRefs", [])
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
            if "path" not in placement or placement.get("perCluster"):
                folder = placement.get("path", addon)
                meta = read(REPOS / layer / folder / "metadata.yaml")
                self.assertEqual(meta["spec"]["addon"], binding["addon"])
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
                        self.assertEqual(spec["project"], f"layer-{layer}")
                        # ENGINE-29 applies to the managed server and its
                        # same-cluster dependencies, independent of the VM host.
                        policy = dict(access["initialSyncPolicy"])
                        if cluster == "hub-east" and name in {
                            "git-server", "gitlab-services", "cert-manager", "data-foundation"
                        }:
                            policy["selfHeal"] = False
                        sync = step["k8s"].get("sync", {})
                        for key in ("selfHeal", "prune"):
                            policy[key] = sync.get(key, policy[key])
                        self.assertEqual(spec["syncPolicy"]["automated"], policy)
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
                            grant = access["access"]
                            namespace = grant.get("defaultNamespace")
                            if namespace is None:
                                (namespace,) = grant["namespaces"]
                            self.assertIn(namespace, grant["namespaces"])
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
        self.assertEqual(project["metadata"]["name"], "layer-platform")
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
        self.assertEqual(values["from"], source["release"])
        self.assertNotEqual(values["from"], values["to"])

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


class GitLabReleaseTests(unittest.TestCase):
    def test_namespaced_openshift_release(self):
        root = Path(__file__).resolve().parents[1]
        package = root / "addons/gitlab"
        operator = package / "k8s/operator"
        descriptor = yaml.safe_load((package / "addon.yaml").read_text())["spec"]
        self.assertEqual([s["name"] for s in descriptor["flow"]], ["operator", "dependencies", "secrets", "instance"])
        self.assertNotIn("approve", descriptor["flow"][0])
        check = descriptor["flow"][1]["ansible"]
        self.assertTrue(check["target"]["access"])
        for path in (check["playbook"], check["observe"]):
            self.assertIn("dependencies.py", (package / path).read_text())
        docs = list(yaml.safe_load_all((operator / "release.yaml").read_text()))
        resources = {(item["kind"], item["metadata"]["name"]): item for item in docs}
        self.assertEqual(len(resources), len(docs))
        manager = resources["Deployment", "gitlab-controller-manager"]
        self.assertEqual(manager["metadata"]["namespace"], "gitlab-system")
        container, = manager["spec"]["template"]["spec"]["containers"]
        self.assertEqual(container["image"], "registry.gitlab.com/gitlab-org/cloud-native/gitlab-operator:3.6.1")
        env = {e["name"]: e for e in container["env"]}
        self.assertEqual(env["WATCH_NAMESPACE"]["valueFrom"]["fieldRef"]["fieldPath"], "metadata.namespace")
        self.assertIn(("Certificate", "gitlab-serving-cert"), resources)
        self.assertIn(("CustomResourceDefinition", "gitlabs.apps.gitlab.com"), resources)
        self.assertFalse(any(kind in ("Subscription", "OperatorGroup") for kind, _ in resources))
        example = root / "examples/cloud-platform/gitops-repos/management/gitlab/common/operator"
        for source in operator.glob("*.yaml"):
            self.assertEqual(source.read_bytes(), (example / source.name).read_bytes())


if __name__ == "__main__":
    unittest.main()
