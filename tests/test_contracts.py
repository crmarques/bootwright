"""Offline consistency checks for the published fixtures. Requires PyYAML."""

import json
import re
import runpy
import subprocess
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import MagicMock, Mock, patch

import yaml

ROOT = Path(__file__).resolve().parents[1]
EXAMPLE = ROOT / "examples/cloud-platform"
INPUT = EXAMPLE / "input-files"
REPOS = EXAMPLE / "gitops-repos"
ADDONS = ROOT / "addons"
LOCAL = "https://kubernetes.default.svc"


def read(path):
    return yaml.safe_load(path.read_text(encoding="utf-8"))


class HubStorage(unittest.TestCase):
    # Proves: FLEET-17
    def test_ceph_backup_credentials_and_availability(self):
        package = ADDONS / "acm-ceph-backup-storage"
        spec = read(package / "addon.yaml")["spec"]
        self.assertEqual(spec["inputs"]["objects"], [{"name": "archive", "kind": "CephObjectBucket"}])
        prepare, place, storage = spec["flow"]
        self.assertEqual(prepare["ansible"]["secrets"], ["access", "trust"])
        self.assertEqual(place["placeSecrets"][0]["fromStep"]["stepRef"], prepare["name"])
        self.assertEqual(prepare["ansible"]["outputs"][0]["parts"], ["cloud", "ca.crt"])
        self.assertFalse(set(storage["k8s"]["values"]) & {"access", "trust"})
        self.assertEqual(storage["ready"], spec["delivers"][0]["ready"])
        location = storage["ready"][1]["field"]
        self.assertEqual(location["kind"], "BackupStorageLocation")
        self.assertEqual(location["values"], ["Available"])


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


class DataFoundationKeyType(unittest.TestCase):
    # Proves: PACKAGES-52
    def test_export_takes_and_checks_the_key_type(self):
        package = ADDONS / "fdf-external-ceph"
        spec = read(package / "addon.yaml")["spec"]
        declared = {item["name"]: item for item in spec["inputs"]["values"]}
        self.assertEqual(declared["cephxKeyType"]["type"], "string")
        self.assertIs(declared["cephxKeyType"]["required"], False)
        export = next(step for step in spec["flow"] if step["name"] == "ceph-details")
        self.assertEqual(export["ansible"]["values"], ["cephxKeyType"])
        playbook = (package / "ansible/export-ceph-details.yaml").read_text(encoding="utf-8")
        self.assertIn("--cephx-key-type=", playbook)
        self.assertIn("auth_allowed_ciphers", playbook)
        self.assertLess(playbook.index("auth_allowed_ciphers"), playbook.index("Reserve absent names"))
        self.assertIn("bw.objects.storageCluster.cephxKeyType", playbook)


class DataFoundationObjects(unittest.TestCase):
    # Proves: PACKAGES-54
    def test_gateway_and_trust_reach_the_export_and_are_checked(self):
        package = ADDONS / "fdf-external-ceph"
        spec = read(package / "addon.yaml")["spec"]
        gateway = next(item for item in spec["inputs"]["objects"] if item["name"] == "objectGateway")
        self.assertEqual(gateway["kind"], "CephObjectGateway")
        self.assertIs(gateway["required"], False)
        trust = next(item for item in spec["inputs"]["secrets"] if item["name"] == "gatewayTrust")
        self.assertEqual((trust["type"], trust["required"]), ("caBundle", False))
        export = next(step for step in spec["flow"] if step["name"] == "ceph-details")["ansible"]
        self.assertIn("objectGateway", export["objects"])
        self.assertEqual(export["secrets"], ["gatewayTrust"])
        playbook = (package / "ansible/export-ceph-details.yaml").read_text(encoding="utf-8")
        for flag in ("--rgw-endpoint=", "--rgw-realm-name=", "--rgw-zonegroup-name=", "--rgw-zone-name=", "--rgw-pool-prefix=", "--rgw-tls-cert-path="):
            self.assertIn(flag, playbook)
        for refusal in ("bw.objects.objectGateway.cluster", "bw.secrets.gatewayTrust is defined", "ahosts", "rgw-admin-ops-user", "ceph-rgw-tls-cert"):
            self.assertIn(refusal, playbook)
        self.assertLess(playbook.index("ahosts"), playbook.index("Reserve absent names"))
        self.assertLess(playbook.index("bw.objects.objectGateway.cluster"), playbook.index("Reserve absent names"))
        self.assertNotIn("bw.secrets.gatewayTrust }}", playbook)

    def test_no_gateway_adds_no_flag_and_a_gateway_adds_all(self):
        # Proves: PACKAGES-54
        try:
            from jinja2.nativetypes import NativeEnvironment
        except ImportError:
            self.skipTest("jinja2 is not installed")
        current = read(ADDONS / "fdf-external-ceph/ansible/export-ceph-details.yaml")
        env = NativeEnvironment()

        def flags(gateway):
            return env.from_string(current[1]["vars"]["gateway_flags"].strip()).render(gateway=gateway, gateway_endpoint="")

        self.assertEqual(flags({}), [])
        plain = {"endpoint": "s3.example.test", "port": 80, "tls": False, "realm": "r", "zoneGroup": "zg", "zone": "z"}
        self.assertEqual([item.split("=")[0] for item in flags(plain)], ["--rgw-endpoint", "--rgw-realm-name", "--rgw-zonegroup-name", "--rgw-zone-name", "--rgw-pool-prefix"])
        self.assertEqual(flags({**plain, "tls": True})[-1], "--rgw-tls-cert-path=/mnt/export/gateway-ca.crt")

    def test_example_binding_hands_over_its_gateway(self):
        binding = read(INPUT / "addon-bindings/data-foundation.yaml")["spec"]["inputs"]
        gateway = read(INPUT / "clusters/ceph-stretch/object-gateways" / (binding["objects"]["objectGateway"] + ".yaml"))
        self.assertEqual(gateway["kind"], "CephObjectGateway")
        self.assertEqual(gateway["spec"]["clusterRef"], binding["objects"]["storageCluster"])
        bundle = next(
            doc
            for path in (INPUT / "secrets").glob("*.yaml")
            for doc in yaml.safe_load_all(path.read_text(encoding="utf-8"))
            if doc and doc["metadata"]["name"] == binding["secrets"]["gatewayTrust"]
        )
        self.assertEqual(bundle["spec"]["type"], "caBundle")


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


class MetalLBPools(unittest.TestCase):
    # Proves: PACKAGES-53
    def test_pool_input_chart_and_example_agree(self):
        package = read(ADDONS / "metallb/addon.yaml")["spec"]
        inputs = {i["name"]: i for i in package["inputs"]["values"]}
        self.assertEqual(inputs["pools"]["type"], "addressPools")
        self.assertFalse({"poolName", "addresses", "autoAssign"} & set(inputs))
        (step,) = [s for s in package["flow"] if s["name"] == "pool"]
        self.assertEqual(step["k8s"]["values"], ["pools"])
        chart = ADDONS / "metallb/k8s/pool"
        template = (chart / "templates/pools.yaml").read_text()
        for field in ("serviceAllocation", "interfaces", "ipAddressPools"):
            self.assertIn(field, template)
        schema = json.loads((chart / "values.schema.json").read_text())
        row = schema["properties"]["pools"]["items"]["properties"]
        self.assertEqual(
            set(row), {"name", "addresses", "autoAssign", "networkRef", "interfaces", "serviceAllocation"}
        )
        shipped = REPOS / "infra-basic/metallb/common/pool"
        for file in chart.rglob("*"):
            if file.is_file():
                self.assertEqual(
                    file.read_bytes(), (shipped / file.relative_to(chart)).read_bytes(), file
                )
        binding = read(INPUT / "addon-bindings/load-balancer.yaml")["spec"]
        for override in binding["overrides"]:
            (cluster,) = override["targets"]["names"]
            values = read(REPOS / f"infra-basic/metallb/clusters/{cluster}/pool/values.yaml")
            self.assertEqual(
                values["metallb-pool"], {"pools": override["inputs"]["values"]["pools"]}
            )

    @staticmethod
    def render(pools):
        result = subprocess.run(
            ["helm", "template", "pools", str(ADDONS / "metallb/k8s/pool"), "-f", "-"],
            text=True, capture_output=True, input=yaml.safe_dump({"pools": pools}),
        )
        return result

    # Proves: PACKAGES-53
    def test_chart_renders_each_pool_with_its_advertisement(self):
        pools = [
            {"name": "services", "autoAssign": False, "addresses": ["192.0.2.100-192.0.2.109"]},
            {
                "name": "storage",
                "addresses": ["198.51.100.16/28"],
                "interfaces": ["br-storage", "br-backup"],
                "serviceAllocation": {
                    "namespaces": ["apps"],
                    "serviceSelectors": [{"matchLabels": {"tier": "edge"}}],
                },
            },
        ]
        result = self.render(pools)
        self.assertEqual(result.returncode, 0, result.stderr)
        docs = {
            (d["kind"], d["metadata"]["name"]): d["spec"]
            for d in yaml.safe_load_all(result.stdout) if d
        }
        self.assertEqual(len(docs), 4)
        self.assertIs(docs[("IPAddressPool", "services")]["autoAssign"], False)
        self.assertNotIn("serviceAllocation", docs[("IPAddressPool", "services")])
        self.assertNotIn("interfaces", docs[("L2Advertisement", "services")])
        self.assertIs(docs[("IPAddressPool", "storage")]["autoAssign"], True)
        self.assertEqual(docs[("IPAddressPool", "storage")]["serviceAllocation"], pools[1]["serviceAllocation"])
        self.assertEqual(docs[("L2Advertisement", "storage")]["interfaces"], ["br-storage", "br-backup"])
        self.assertEqual(docs[("L2Advertisement", "storage")]["ipAddressPools"], ["storage"])

    # Proves: PACKAGES-53
    def test_chart_schema_refuses_a_bad_pool(self):
        for pools in (
            [],
            [{"name": "Bad_Name", "addresses": ["192.0.2.1"]}],
            [{"name": "services", "addresses": []}],
            [{"name": "services", "addresses": ["192.0.2.1"], "interfaces": []}],
            [{"name": "p%d" % i, "addresses": ["192.0.2.1"]} for i in range(17)],
        ):
            with self.subTest(pools=pools):
                self.assertNotEqual(self.render(pools).returncode, 0)


class GitLabReleaseTests(unittest.TestCase):
    # Proves: GIT-5, GIT-6
    def test_initial_administrator(self):
        package = ADDONS / "gitlab"
        steps = read(package / "addon.yaml")["spec"]["flow"]
        binding = read(INPUT / "addon-bindings/git-server.yaml")["spec"]
        name = binding["inputs"]["secrets"]["rootPassword"]
        secrets = yaml.safe_load_all((INPUT / "secrets/git.yaml").read_text())
        admin, = [item["spec"] for item in secrets if item["metadata"]["name"] == name]
        self.assertEqual(admin["type"], "usernamePassword")
        self.assertEqual(admin["generate"]["username"], "root")
        server = read(INPUT / "git/servers/platform-git.yaml")["spec"]["managed"]
        self.assertNotEqual(name, server["managementTokenRef"])
        placed, = [entry for step in steps for entry in step.get("placeSecrets", [])
                   if entry.get("inputRef") == "rootPassword"]
        self.assertEqual(placed["namespace"], "gitlab-system")
        self.assertNotIn("rootPassword", steps[-1]["k8s"]["values"])
        template = Path("instance/templates/gitlab.yaml")
        source = (package / "k8s" / template).read_text()
        self.assertIn(f"initialRootPassword:\n          secret: {placed['name']}\n          key: password", source)
        self.assertEqual(source, (REPOS / "management/gitlab/common" / template).read_text())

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


# Proves: OS-39, OS-61, OS-62
class SatelliteUpdate(unittest.TestCase):
    def setUp(self):
        code = runpy.run_path(str(ADDONS / "rhel-update/ansible/library/rhel_update.py"))
        self.check = code["check_release"]
        self.source = code["source"]
        self.transaction = code["validate_transaction"]
        self.error = code["Refusal"]
        self.url = "https://satellite.example.test/pulp/content"
        self.repo = SimpleNamespace(repofile="/etc/yum.repos.d/redhat.repo", sslverify=True,
                                    gpgcheck=True, metalink=None, mirrorlist=None, sslclientcert="cert",
                                    sslclientkey="key", id="rhel-9-for-x86_64-baseos-rpms", baseurl=[self.url + "/org/env/view/content/dist/9.8"])
        self.code = code

    # Proves: OS-61, PACKAGES-19.
    def test_satellite_content_origin(self):
        suffix = "/org/env/view/content/dist/9.8"
        explicit = "https://SATELLITE.example.test:443/pulp/content"
        for declared, actual in ((self.url, explicit), (explicit, self.url), (self.url + "/", self.url)):
            self.repo.baseurl = [actual + suffix]
            self.assertEqual(self.source(self.repo, declared, "view"), ("org", "env"))
        for bad in ("http://satellite.example.test", "https://satellite.example.test.other",
                    "https://satellite.example.test:444", "https://user@satellite.example.test",
                    "https://satellite.example.test:0", "https://satellite.example.test:bad",
                    "https://satellite.example.test:", "https://satellite.example.test\n"):
            self.repo.baseurl = [bad + "/pulp/content" + suffix]
            with self.subTest(bad=bad), self.assertRaises(self.error):
                self.source(self.repo, self.url, "view")
        for tail in ("-other" + suffix, "/../" + suffix, suffix + "?other", suffix + "#other"):
            self.repo.baseurl = [self.url + tail]
            with self.subTest(tail=tail), self.assertRaises(self.error):
                self.source(self.repo, self.url, "view")

    # Proves: OS-61, PACKAGES-19.
    def test_repository_origin_refusal_names_both_origins(self):
        suffix = "/org/env/view/content/dist/9.8"
        for actual, declared, check, found, expected in (
                ("https://capsule.example.test:8443/pulp/content", self.url, "repo-host",
                 "https://capsule.example.test:8443", "https://satellite.example.test"),
                ("https://satellite.example.test:8443/pulp/content", self.url, "repo-port",
                 "https://satellite.example.test:8443", "https://satellite.example.test"),
                ("https://satellite.example.test/other/secret/path", self.url, "repo-path",
                 "https://satellite.example.test", "https://satellite.example.test")):
            self.repo.baseurl = [actual + suffix]
            with self.subTest(check=check), self.assertRaises(self.error) as failure:
                self.source(self.repo, declared, "view")
            self.assertEqual(failure.exception.check, check)
            line = self.code["qualified"](check, failure.exception)
            self.assertEqual(line, "unknown:%s repository=rhel-9-for-x86_64-baseos-rpms found=%s expected=%s"
                             % (check, found, expected))
            self.assertNotIn("secret", line)
            self.assertNotIn("org/env", line)
        self.repo.id = "bad id\nwith text"
        self.repo.baseurl = ["https://capsule.example.test/pulp/content" + suffix]
        with self.assertRaises(self.error) as failure:
            self.source(self.repo, self.url, "view")
        self.assertEqual(self.code["qualified"]("repo-host", failure.exception), "unknown:repo-host")
        self.assertEqual(self.code["qualified"]("registration", self.error("x", "registration")), "unknown:registration")

    # Proves: OS-61, PACKAGES-19.
    def test_observation_refusal_checks(self):
        with self.assertRaises(self.error) as unavailable:
            self.check("9.9", "9.8", True)
        self.assertEqual(unavailable.exception.check, "release")
        with self.assertRaises(self.error) as wrong:
            self.source(self.repo, self.url, "other")
        self.assertEqual(wrong.exception.check, "view")
        with self.assertRaises(self.error) as refused:
            with patch("subprocess.run", return_value=SimpleNamespace(returncode=1, stdout="", stderr="")):
                self.code["rhsm"]("identity")
        self.assertEqual(refused.exception.check, "registration")

    # Proves: OS-61, PACKAGES-19.
    def test_environment_query_errors(self):
        for option, status, reason in (("--list-enabled", 69, "unsupported"),
                                       ("--list-enabled", 70, "enabled-query"),
                                       ("--list", 70, "catalog-query")):
            with self.subTest(option=option, status=status), patch(
                "subprocess.run", return_value=SimpleNamespace(returncode=status, stdout="",
                    stderr="Error: Server does not support multi-environment operations.")
            ), self.assertRaises(self.error) as failure:
                self.code["environments"](option)
            self.assertEqual(failure.exception.check, reason)

    # Proves: OS-61, PACKAGES-19.
    def test_satellite_login_transport(self):
        login = {"username": "test-user", "password": "test-pass"}
        rhsm = self.code["rhsm"]
        terminal = Mock(return_value=SimpleNamespace(returncode=0, stdout="Name: demo/view", stderr=""))
        with patch("subprocess.run") as command, patch.dict(rhsm.__globals__, prompted=terminal):
            for option in ("--list", "--set"):
                rhsm("environments", option, login=login)
                (argv, fields), _ = terminal.call_args
                self.assertNotIn(login["username"], str(argv))
                self.assertNotIn(login["password"], str(argv))
                self.assertEqual(fields, ["test-user", "test-pass"])
            command.assert_not_called()
            terminal.reset_mock()
            for bad in ("", "user\nextra", "user\rname", "user\0name", "user\x7fname", "u" * 1025):
                with self.assertRaises(self.error):
                    rhsm("environments", "--list", login=dict(login, username=bad))
            with self.assertRaises(self.error):
                rhsm("identity", login=login)
            terminal.assert_not_called()
            command.assert_not_called()

    # Proves: OS-61, SECRETS-6.
    def test_assignment_uses_login_only_during_switch(self):
        update = self.code["update"]
        request = dict(release="9.8", allowEarlierMinor=True, contentBaseURL=self.url,
                       contentView="new", lifecycleEnvironment="next")
        login = {"username": "account", "password": "fixture-password"}
        current = ["lab/old"]
        authorized = []

        def query(*args, **options):
            if options:
                self.assertEqual(options, {"login": login})
                authorized.append(args)
            if args == ("identity",):
                return ("system identity: 12345678-abcd-4321-abcd-123456789012\n"
                        "org ID: org\nenvironment name: " + current[0])
            if args == ("environments", "--list-enabled"):
                return "Name: " + current[0]
            if args == ("environments", "--list"):
                return "Name: next/new"
            if args == ("environments", "--set", "next/new"):
                current[0] = "next/new"
                return ""
            if args == ("refresh",):
                return ""
            self.fail(args)

        with tempfile.TemporaryDirectory() as directory, patch.dict(
            update.__globals__, installed=lambda: "9.8", rhsm=query, preflight=Mock(),
            pinned=lambda target: True, solve=lambda *args: False
        ):
            path = Path(directory) / "receipt"
            with patch("configparser.ConfigParser.read", return_value=[]), self.assertRaises(self.error):
                update("observe", request, path, "a" * 36, login)
            self.assertEqual(authorized, [])
            with patch.dict(update.__globals__, check_server=Mock()):
                self.assertTrue(update("probe", request, path, "a" * 36)["needs_login"])
                update("observe", request, path, "a" * 36, login)
                self.assertFalse(path.exists())
                update("apply", request, path, "a" * 36, login)
                self.assertFalse(update("probe", request, path, "a" * 36)["needs_login"])
                update("verify", request, path, "a" * 36)
                self.assertNotIn(login["password"], path.read_text())
                self.assertEqual(authorized, [("environments", "--list")] * 2 +
                                 [("environments", "--set", "next/new")])

    def test_catalog_authorization_prompt(self):
        result = SimpleNamespace(returncode=1, stdout="This operation requires user credentials\nUsername: ",
                                 stderr="untrusted detail")
        with patch("subprocess.run", return_value=result), self.assertRaises(self.error) as failure:
            self.code["environments"]("--list")
        self.assertEqual(failure.exception.check, "authorization")
        self.assertNotIn(result.stderr, str(failure.exception))

    # Proves: OS-61.
    def test_environment_capability_and_assignment(self):
        check = self.code["check_assignment"]
        consumer = "12345678-abcd-4321-abcd-123456789012"
        before = (consumer, "org", "lab", "view")
        identity = "system identity: " + consumer + "\norg ID: org\nenvironment name: lab/view"

        def query(*args):
            if args == ("identity",):
                return identity
            self.assertEqual(args, ("environments", "--list-enabled"))
            raise self.error("capability", "unsupported")

        with patch.dict(check.__globals__, rhsm=query):
            check(before, before[2:])
            with self.assertRaises(self.error):
                check(before, ("next", "new"))
            with self.assertRaises(self.error):
                check(before, before[2:], changing=True)
            with self.assertRaises(self.error):
                check(("different", *before[1:]), before[2:])
            identity += ",other/view"
            with self.assertRaises(self.error):
                check(before, before[2:])

    def test_minor_hop_is_explicit(self):
        self.check("9.6", "9.8", True)
        self.check("9.8", "9.8", False)
        for current, target, allow in (("9.6", "9.8", False), ("9.10", "9.8", True),
                                       ("8.9", "9.8", True), ("9.8", "9", True)):
            with self.assertRaises(self.error):
                self.check(current, target, allow)

    def test_satellite_origin_and_view(self):
        self.assertEqual(self.source(self.repo, self.url, "view"), ("org", "env"))
        for field, value in (("sslverify", False), ("gpgcheck", False), ("mirrorlist", self.url),
                             ("baseurl", [self.url + "/org/env/wrong/content/view/"]),
                             ("baseurl", [self.url + "/org/env/view/../wrong/content/"]),
                             ("baseurl", ["https://other.example.test/org/env/view/content/"])):
            repo = SimpleNamespace(**(vars(self.repo) | {field: value}))
            with self.assertRaises(self.error):
                self.source(repo, self.url, "view")

    # Proves: OS-61, OS-62.
    def test_explicit_environment_switch_before_pin(self):
        update = self.code["update"]
        request = dict(release="9.8", allowEarlierMinor=True, contentBaseURL=self.url,
                       contentView="new", lifecycleEnvironment="next")
        selection = ["lab/old"]
        offered = ["next/new"]
        calls = []

        def rhsm(*args):
            calls.append(args)
            if args == ("identity",):
                return ("system identity: 12345678-abcd-4321-abcd-123456789012\n"
                        "org ID: org\nenvironment name: " + selection[0])
            if args == ("environments", "--list-enabled"):
                return "\n".join("Name:   " + item for item in selection)
            if args == ("environments", "--list"):
                return "\n".join("Name:   " + item for item in offered)
            if args == ("environments", "--set", "next/new"):
                selection[0] = "next/new"
                raise InterruptedError
            if args == ("refresh",):
                return ""
            self.fail(args)

        def preflight(values, check_minor=True):
            self.assertEqual(values["lifecycleEnvironment"] + "/" + values["contentView"], selection[0])
            self.assertEqual(check_minor, selection[0] == "next/new")

        with tempfile.TemporaryDirectory() as directory, patch.dict(
            update.__globals__, installed=lambda: "9.8", rhsm=rhsm, preflight=preflight,
            pinned=lambda target: True, solve=lambda *args: False
        ):
            path = Path(directory) / "receipt"

            def run(operation):
                return update(operation, request, path, "a" * 36)
            selection.append("lab/extra")
            with self.assertRaises(self.error):
                run("apply")
            selection.pop()
            offered.clear()
            with self.assertRaises(self.error) as unavailable:
                run("observe")
            self.assertEqual(unavailable.exception.check, "view-unavailable")
            offered.append("next/new")
            self.assertEqual(run("observe")["observation"], "absent")
            self.assertFalse(path.exists())
            self.assertNotIn(("refresh",), calls)
            with self.assertRaises(InterruptedError):
                run("apply")
            self.assertEqual(run("observe")["observation"], "partial")
            run("apply")
            run("verify")
            self.assertEqual(run("observe")["observation"], "present")
            self.assertEqual(calls.count(("environments", "--set", "next/new")), 1)
            self.assertEqual(calls.count(("refresh",)), 1)
            selection[0] = "lab/old"
            with self.assertRaises(self.error):
                run("apply")
            path.unlink()
            with self.assertRaises(InterruptedError):
                run("apply")
            with patch.dict(update.__globals__, preflight=Mock(side_effect=self.error("no release", "not-offered"))):
                with self.assertRaises(self.error):
                    run("apply")
                with self.assertRaises(self.error) as missing:
                    run("observe")
                self.assertEqual(missing.exception.check, "not-offered")
            self.assertEqual(run("observe")["observation"], "partial")

    def test_update_recovery_and_settled_replay(self):
        request = dict(release="9.8", allowEarlierMinor=True, contentBaseURL=self.url, contentView="view")
        update = self.code["update"]
        old, new = "a" * 36, "b" * 36
        installed = Mock(return_value="9.6")
        rhsm = Mock(return_value="system identity: 12345678-abcd-4321-abcd-123456789012")
        pinned = Mock(return_value=False)
        preflight = Mock()

        def solve(request, current, commit=None):
            if commit:
                commit()
                installed.return_value = request["release"]
                return True
            return False

        solver = Mock(side_effect=solve)
        with tempfile.TemporaryDirectory() as directory, patch.dict(
            update.__globals__, installed=installed, pinned=pinned, rhsm=rhsm, solve=solver, preflight=preflight
        ):
            path = Path(directory) / "receipt"
            self.assertEqual(update("observe", request, path, old)["observation"], "absent")
            self.assertFalse(path.exists())
            rhsm.assert_called_once_with("identity")
            preflight.side_effect = self.error("wrong view")
            with self.assertRaises(self.error):
                update("apply", request, path, old)
            self.assertFalse(path.exists())
            solver.assert_not_called()
            preflight.side_effect = None
            pinned.side_effect = [False, True]
            self.assertTrue(update("apply", request, path, old)["reboot"])
            rhsm.assert_called_with("release", "--set=9.8")
            pinned.side_effect = None
            pinned.return_value = True
            self.assertEqual(update("observe", request, path, old)["observation"], "partial")
            with self.assertRaises(self.error):
                update("verify", request, path, old)
            self.assertFalse(update("apply", request, path, new)["reboot"])
            update("verify", request, path, new)
            self.assertEqual(update("observe", request, path, new)["observation"], "present")
            self.assertFalse(update("apply", request, path, new)["changed"])
            self.assertEqual(solver.call_count, 2)
            with self.assertRaises(self.error):
                update("observe", dict(request, contentView="other"), path, new)
            # Proves: OS-67
            # The finished receipt ignores the consent to move and follows the consumer it updated.
            with patch.dict(update.__globals__, reregister=Mock(return_value=None)):
                moving = dict(request, reregisterFrom="sat-a.example.com")
                self.assertEqual(update("observe", moving, path, new)["observation"], "present")
            rhsm.return_value = "system identity: 87654321-abcd-4321-abcd-123456789012"
            self.assertEqual(update("observe", request, path, new)["observation"], "absent")
            rhsm.return_value = "system identity: 12345678-abcd-4321-abcd-123456789012"
            path.write_text("[]")
            with self.assertRaises(self.error) as caught:
                update("observe", request, path, new)
            self.assertEqual(caught.exception.check, "receipt")
            path.write_text("{")
            with self.assertRaises(self.error) as caught:
                update("observe", request, path, new)
            self.assertEqual(caught.exception.check, "receipt")

            # Even on the exact minor, a fresh binding solves for all packages.
            second = Path(directory) / "next"
            def interrupted(request, current, commit):
                commit()
                raise InterruptedError

            solver.side_effect = interrupted
            with self.assertRaises(InterruptedError):
                update("apply", request, second, new)
            with self.assertRaises(self.error):
                update("observe", request, second, new)
            with self.assertRaises(self.error):
                update("apply", request, second, new)
            self.assertEqual(solver.call_count, 3)

    def test_dnf_upgrades_all_and_checks_signatures_before_commit(self):
        request = dict(release="9.8", contentBaseURL=self.url, contentView="view")
        base = MagicMock()
        dnf = MagicMock()
        dnf.Base.return_value.__enter__.return_value = base
        self.repo.id = "base"
        base.repos.iter_enabled.return_value = [self.repo]
        release = SimpleNamespace(version="9.8")
        base.sack.query.return_value.available.return_value.filter.return_value = [release]
        package = SimpleNamespace(name="bash", version="5", release="1.el9_8", reponame="base")
        base.transaction = SimpleNamespace(install_set=[package], remove_set=[])
        solve = self.code["solve"]
        commit = Mock()
        with patch.dict("sys.modules", {"dnf": dnf, "dnf.callback": SimpleNamespace(TransactionProgress=object)}), \
             patch.dict(solve.__globals__, installed=lambda: "9.8", pinned=lambda target: True):
            base.resolve.return_value = False
            self.assertFalse(solve(request, "9.8", commit))
            base.upgrade_all.assert_called_once_with()
            self.assertEqual(self.repo.metadata_expire, 0)
            self.assertFalse(self.repo.skip_if_unavailable)
            base.resolve.return_value = True
            base.package_signature_check.return_value = (1, "missing key")
            with self.assertRaises(self.error):
                solve(request, "9.8", commit)
            commit.assert_not_called()
            base.do_transaction.assert_not_called()
            base.package_signature_check.return_value = (0, "")
            self.assertTrue(solve(request, "9.8", commit))
            commit.assert_called_once_with()
            base.do_transaction.assert_called_once()
            with self.assertRaises(self.error):
                solve(request, "9.8")
            base.do_transaction.assert_called_once()

    def test_full_solver_result_is_checked(self):
        package = SimpleNamespace(name="bash", version="5", release="1.el9_8", reponame="base")
        release = SimpleNamespace(name="redhat-release", version="9.8", release="1.el9", reponame="base")
        tx = SimpleNamespace(install_set=[package], remove_set=[])
        self.transaction(tx, "9.8", "9.8", {"base"})
        with self.assertRaises(self.error):
            self.transaction(tx, "9.6", "9.8", {"base"})
        tx.install_set.append(release)
        self.transaction(tx, "9.6", "9.8", {"base"})
        for field, value in (("release", "1.el9_9"), ("reponame", "other"), ("version", "9.9")):
            bad = SimpleNamespace(**(vars(release) | {field: value}))
            with self.assertRaises(self.error):
                self.transaction(SimpleNamespace(install_set=[bad], remove_set=[]), "9.6", "9.8", {"base"})


if __name__ == "__main__":
    unittest.main()
