"""What the installer gets, and what `validate` refuses."""

import base64
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import platform_input as given  # noqa: E402

from bootwright import network  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from KubernetesCluster import main  # noqa: E402
from lib import documents, installer  # noqa: E402


def call(spec, operation="media", objects=None):
    members = [given.given(one["machineRef"]) for one in spec["nodes"]]
    return FakeCall(operation, "KubernetesCluster/east", spec=spec, objects=objects or given.objects(),
                    secrets=given.secrets(), inputs={"members": members})


class Documents(unittest.TestCase):
    maxDiff = None

    # Proves: OPENSHIFT-59, OPENSHIFT-64, OPENSHIFT-70, OPENSHIFT-78, OPENSHIFT-139
    def test_install_config_of_physical_machines(self):
        found = documents.install_config(call(given.physical()))
        secret = json.loads(found.pop("pullSecret"))
        self.assertEqual({"quay.io": given.auth("pull", "example"),
                          "mirror.example.com:8443": given.auth("pull", "example")}, secret["auths"])
        proxy = "http://user%40example.com:p%40ss%3Aw%2Frd@proxy.example.com:3128"
        self.assertEqual({
            "apiVersion": "v1", "metadata": {"name": "east"}, "baseDomain": "clusters.example.com",
            "controlPlane": {"name": "master", "replicas": 3}, "compute": [{"name": "worker", "replicas": 0}],
            "platform": {"baremetal": {"apiVIPs": ["203.0.113.100"], "ingressVIPs": ["203.0.113.101"],
                                       "provisioningNetwork": "Disabled"}},
            "networking": {"networkType": "OVNKubernetes", "machineNetwork": [{"cidr": "203.0.113.64/26"}],
                           "clusterNetwork": [{"cidr": "198.18.0.0/17", "hostPrefix": 23}],
                           "serviceNetwork": ["198.19.0.0/20"]},
            "fips": False, "sshKey": given.KEY,
            "additionalTrustBundlePolicy": "Always",
            "additionalTrustBundle": "".join(given.secrets()[name]["ca.crt"]
                                             for name in ("extra-ca", "mirror-ca", "proxy-ca")),
            "imageDigestSources": [{"source": "quay.io/openshift-release-dev",
                                    "mirrors": ["mirror.example.com:8443/copies"]}],
            "proxy": {"httpProxy": proxy, "httpsProxy": proxy,
                      "noProxy": ".example.com,198.51.100.0/24,.east.clusters.example.com,203.0.113.64/26"}},
                      found)

    # Proves: OPENSHIFT-70, OPENSHIFT-86
    def test_virtual_machines(self):
        alone = documents.install_config(call(given.virtual()))
        self.assertEqual(({"none": {}}, [{"cidr": "203.0.113.64/26"}]),
                         (alone["platform"], alone["networking"]["machineNetwork"]))
        self.assertFalse({"proxy", "additionalTrustBundle", "additionalTrustBundlePolicy", "imageDigestSources"}
                         & set(alone))
        host = documents.agent_config(call(given.virtual()))["hosts"][0]
        self.assertNotIn("rootDeviceHints", host)
        self.assertEqual([{"name": "eth0", "macAddress": "02:00:5e:00:53:01"}], host["interfaces"])

    # Proves: OPENSHIFT-86, NETWORKS-9, NETWORKS-16, NETWORKS-20, NETWORKS-24, NETWORKS-26
    def test_agent_config(self):
        found = documents.agent_config(call(given.physical()))
        self.assertEqual("203.0.113.71", found["rendezvousIP"])
        self.assertEqual(["192.0.2.5", "ntp.example.com"], found["additionalNTPSources"])
        first, second, third = found["hosts"]
        self.assertEqual(("master-1.east.clusters.example.com", "master"), (first["hostname"], first["role"]))
        self.assertEqual([{"name": "eno1", "macAddress": "00:00:5e:00:53:11"},
                          {"name": "eno2", "macAddress": "00:00:5e:00:53:12"}], first["interfaces"])
        self.assertEqual({"serialNumber": "S1", "wwn": "0x5000000000000001"}, first["rootDeviceHints"])
        self.assertEqual({"serialNumber": "S2", "wwn": "eui.00000000000000010000000000000002"}, second["rootDeviceHints"])
        self.assertEqual({"wwn": "0x60000000000000000000000000000003"}, third["rootDeviceHints"])
        state = first["networkConfig"]
        self.assertEqual({"search": ["example.com"], "server": ["192.0.2.2", "192.0.2.3"]},
                         state["dns-resolver"]["config"])
        by_name = {one["name"]: one for one in state["interfaces"]}
        self.assertEqual({"enabled": True, "dhcp": False,
                          "address": [{"ip": "203.0.113.71", "prefix-length": 26}]}, by_name["bond0.101"]["ipv4"])
        self.assertEqual([{"ip": "198.51.100.11", "prefix-length": 24}],
                         by_name["br-storage"]["ipv4"]["address"])
        self.assertEqual({"mode": "active-backup", "options": {"miimon": "100"}, "port": ["eno1", "eno2"]},
                         by_name["bond0"]["link-aggregation"])

    # Proves: OPENSHIFT-57
    def test_manifests(self):
        found = documents.manifests(call(given.physical()))
        self.assertEqual({"owner": given.MARK}, found["bootwright-owner"]["data"])
        self.assertEqual(given.physical()["config"]["ovnKubernetesConfig"],
                         found["bootwright-network"]["spec"]["defaultNetwork"]["ovnKubernetesConfig"])
        for role in ("master", "worker"):
            chrony = found["bootwright-chrony-" + role]
            self.assertEqual({"machineconfiguration.openshift.io/role": role}, chrony["metadata"]["labels"])
            file, = chrony["spec"]["config"]["storage"]["files"]
            text = base64.b64decode(file["contents"]["source"].partition("base64,")[2]).decode()
            self.assertEqual(["server 192.0.2.5 iburst", "server ntp.example.com iburst"],
                             text.splitlines()[:2])
            self.assertNotIn("pool", text)
            self.assertEqual({"pools.operator.machineconfiguration.openshift.io/" + role: ""},
                             found["bootwright-kubelet-" + role]["spec"]["machineConfigPoolSelector"]["matchLabels"])
        self.assertEqual({"bootwright-owner"}, set(documents.manifests(call(given.virtual()))))

    # Proves: OPENSHIFT-138
    def test_text_is_always_quoted(self):
        text = documents.to_yaml({"a": "no", "b": "Größe 😀\n\x7f", "c": 1, "d": True})
        self.assertEqual('{\n  "a": "no",\n  "b": "Gr\\U000000f6\\U000000dfe \\U0001f600\\n\\U0000007f",\n  "c": 1,\n  "d": true\n}\n', text)


class Vendor(unittest.TestCase):
    """The real tools read the files, without a network."""

    @unittest.skipUnless(shutil.which("openshift-install") and shutil.which("unshare"),
                         "`openshift-install` or `unshare` is not on this host")
    def test_installer(self):
        for spec in (given.physical(), given.virtual()):
            with self.subTest(nodes=len(spec["nodes"])), tempfile.TemporaryDirectory() as folder:
                spec.get("security", {}).pop("diskEncryption", None)
                objects = given.objects()
                # The installer reads each certificate of the bundle.
                bundle = pathlib.Path(folder, "ca.crt")
                subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout",
                                "/dev/null", "-out", str(bundle), "-days", "2",
                                "-subj", "/CN=Example CA"], check=True, capture_output=True)
                subprocess.run(["ssh-keygen", "-q", "-t", "rsa", "-b", "2048", "-N", "", "-C",
                                "core@example.com", "-f", os.path.join(folder, "key")], check=True,
                                capture_output=True)
                one = call(spec, objects=objects)
                shutil.move(os.path.join(folder, "key.pub"), one.secret_file("ssh", "ssh-publickey"))
                for name in ("extra-ca", "mirror-ca", "proxy-ca"):
                    pathlib.Path(one.secret_file(name)).write_text(bundle.read_text())
                for name, content in documents.files(one).items():
                    os.makedirs(os.path.dirname(os.path.join(folder, name)), exist_ok=True)
                    pathlib.Path(folder, name).write_text(content)
                done = subprocess.run(["unshare", "--user", "--map-root-user", "--net", "openshift-install",
                                       "agent", "create", "cluster-manifests",
                                       "--dir", folder], capture_output=True, text=True, timeout=60,
                                       env=dict(os.environ, HOME=folder, XDG_CACHE_HOME=folder))
                self.assertEqual(0, done.returncode, done.stderr[-3000:])
                text = pathlib.Path(folder, "cluster-manifests/agent-cluster-install.yaml").read_text()
                self.assertIn("platformType: " + ("BareMetal" if len(spec["nodes"]) == 3 else "None"), text)
                self.assertIn("controlPlaneAgents: %d" % len(spec["nodes"]), text)
                # The installer drops some fields without a word. This one it takes over.
                self.assertEqual(len(spec["nodes"]) == 3, '{"additionalTrustBundlePolicy":"Always"}' in text)
                installer.encrypt(folder)
                self.assertEqual(text.replace("\nspec:\n", "\nspec:\n  diskEncryption:\n    enableOn: all\n    mode: tpmv2\n"),
                                 pathlib.Path(folder, "cluster-manifests/agent-cluster-install.yaml").read_text())

    @unittest.skipUnless(shutil.which("nmstatectl"), "`nmstatectl` is not on this host")
    def test_network(self):
        for spec in (given.physical(), given.virtual()):
            one = call(spec)
            text = documents.to_yaml(network.document(one, documents.members(one)[0].machine))
            done = subprocess.run(["nmstatectl", "gc", "-"], input=text, capture_output=True, text=True,
                                  timeout=30)
            self.assertEqual(0, done.returncode, done.stderr[-2000:])


class Validate(unittest.TestCase):
    def paths(self, change, spec=None):
        spec, objects = spec or given.physical(), given.objects()
        change(spec, {name: one["spec"] for name, one in objects.items()})
        one = call(spec, "validate", objects)
        main.validate(one)
        self.assertEqual({"input.invalid"} if one.findings else set(),
                         {found["code"] for found in one.findings})
        return [found["path"] for found in one.findings]

    def test_good(self):
        self.assertEqual([], self.paths(lambda spec, objects: None))
        self.assertEqual([], self.paths(lambda spec, objects: None, given.virtual()))
        self.assertEqual([], self.paths(lambda spec, objects: None, given.virtual(3)))

    # Proves: OPENSHIFT-2, OPENSHIFT-3, OPENSHIFT-8, OPENSHIFT-58, OPENSHIFT-126, OPENSHIFT-127, OPENSHIFT-138
    def test_cluster(self):
        self.assertEqual(["version"], self.short(lambda spec, objects: spec.update(version="4.22")))
        self.assertEqual(["nodes"], self.short(lambda spec, objects: spec["nodes"].pop()))
        self.assertEqual(["nodes"], self.short(lambda spec, objects: [node.update(role="worker")
            for node in spec["nodes"]]))
        self.assertEqual(["nodes"], self.short(lambda spec, objects: None, given.virtual(1, 2)))
        self.assertEqual(["ssh"], self.short(lambda spec, objects: spec.pop("ssh")))
        self.assertEqual(["hibernate"], self.short(lambda spec, objects: spec.update(hibernate=True)))

        def ed25519(spec, objects):
            spec["security"]["fips"]["enabled"] = True
            objects["Secret/ssh"]["generate"]["keyType"] = "ed25519"

        self.assertEqual(["ssh.keyPairRef"], self.short(ed25519))
        self.assertEqual(["security.diskEncryption"], self.short(lambda spec,
            objects: spec["nodes"][0].update(machineRef="guest-1")))

    def short(self, change, spec=None):
        return [path[len("spec."):] for path in self.paths(change, spec)]

    # Proves: OPENSHIFT-156
    def test_a_network_that_only_the_first_member_refuses(self):
        for cidr, paths in (("192.0.2.128/26", ["networks"]), ("198.51.100.0/24", []), ("192.0.0.0/16", [])):
            def change(spec, objects):
                spec["networks"]["machineRefs"] = ["other-site"]
                objects["Network/other-site"]["ipv4"]["cidr"] = cidr
            self.assertEqual(paths, self.short(change), cidr)

    # Proves: OPENSHIFT-7, OPENSHIFT-59, OPENSHIFT-63, OPENSHIFT-71
    def test_networks(self):
        self.assertEqual(["networks"], self.short(lambda spec,
                                                  objects: spec["networks"].update(
                                                      services=["2001:db8::/112"])))
        self.assertEqual(["registries"], self.short(lambda spec,
                                                    objects: spec["registries"][0].update(
                                                        repositoryPrefix="openshift-release-dev/ocp-release")))
        self.assertEqual(["config.ovnKubernetesConfig.mtu"] * 3,
                         self.short(lambda spec, objects: spec["config"]["ovnKubernetesConfig"].update(
                             mtu=1401)))

        def interface(**fields):
            return lambda spec, objects: objects["MachineNetworkConfig/bond"]["nmstate"]["interfaces"].append(
                dict({"name": "x"}, **fields))

        wrong = [interface(type="ovs-bridge"), interface(name="br-ex", type="linux-bridge"),
                 interface(type="linux-bridge", bridge={"port": [{"name": "bond0.101"}]})]
        for change in wrong:
            self.assertEqual(["nmstate.interfaces"] * 3, self.short(change))
        self.assertEqual([], self.short(interface(type="linux-bridge", bridge={"port": [{"name": "eno9"}]})))


if __name__ == "__main__":
    unittest.main()
