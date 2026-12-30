"""The input: a copy of the example as a Git repository of its own, with what a person replaces in it, and the secret values."""

import base64
import hashlib
import json
import pathlib
import re
import shutil
import subprocess

import yaml

import box

INVENTED = "0" * 64  # the checksum of the image in the example
PASSWORD = "example-password-1"  # what the hardware controllers of the tests expect


class Inputs:
    """Every object of the input, and what a person gives in secret."""

    def __init__(self, example):
        self.folder = box.WORLD / "platform"
        shutil.copytree(example, self.folder)
        self.load()
        self.context = next(name for name, _ in self.all("Environment"))
        self.secrets = {"satellite-organization": {"token": "Example_Org"}, "satellite-activation-key": {"token": "key-9f3a"}}

    def load(self):
        self.objects, self.files = {}, {}
        for file in sorted((self.folder / "input-files").rglob("*.yaml")):
            for one in yaml.safe_load_all(file.read_text()):
                if one:
                    self.objects[one["kind"], one["metadata"]["name"]] = one
                    self.files[one["kind"], one["metadata"]["name"]] = file

    def all(self, kind):
        return [(name, one["spec"]) for (other, name), one in self.objects.items() if other == kind]

    def spec(self, kind, name):
        return self.objects[kind, name]["spec"]

    def bound(self, addon):
        """The values that each binding of an add-on has, once for each of its overrides."""
        for _, spec in self.all("AddonBinding"):
            if spec["addon"] == addon:
                values = spec.get("inputs", {}).get("values", {})
                yield from [dict(values, **more.get("inputs", {}).get("values", {})) for more in spec.get("overrides", [{}])]

    def once(self, addon):
        """The values of an add-on that exists only once, with the cluster that has it: the primary, when it is bound to a group."""
        for _, spec in self.all("AddonBinding"):
            if spec["addon"] == addon:
                name = spec["targets"]["names"][0]
                yield self.spec("ClusterGroup", name)["primaryRef"] if spec["targets"]["kind"] == "ClusterGroup" else name, spec.get("inputs", {}).get("values", {})

    def bindings(self, addon):
        """Each binding of an add-on, with the clusters that it leads to by their names, their labels or their group."""
        for spec in [spec for _, spec in self.all("AddonBinding") if spec["addon"] == addon]:
            chosen, found = spec["targets"], []
            for name, _ in self.all("KubernetesCluster"):
                labels = self.objects["KubernetesCluster", name]["metadata"].get("labels", {})
                groups = [group for group, one in self.all("ClusterGroup") if chosen["kind"] == "ClusterGroup" and name in one["clusterRefs"]]
                if {name, *groups}.intersection(chosen.get("names", [])) or chosen.get("selector", {"matchLabels": {"": ""}})["matchLabels"].items() <= labels.items():
                    found.append(name)
            yield spec, found

    def members(self, cluster):
        return [one["machineRef"] for one in self.spec("KubernetesCluster", cluster)["nodes"]]

    def below(self, machine):
        """The cluster that runs this virtual machine, or nothing."""
        provider = self.spec("Machine", machine).get("hardware", {}).get("providerRef")
        return provider and self.spec("MachineProvider", provider)["config"].get("hostClusterRef")

    def fqdn(self, machine):
        return "%s.%s" % (machine, self.all("Environment")[0][1]["domains"]["machines"])

    def endpoint(self, cluster, name):
        return "%s.%s.%s" % (name, cluster, self.all("Environment")[0][1]["domains"]["clusters"])

    def renumber(self, others):
        """Other numbers on the parts of a machine, by the old ones."""
        for file in {path for (kind, _), path in self.files.items() if kind in ("Machine", "BareMetalHost")}:
            old = file.read_text()
            new = re.sub("|".join(map(re.escape, others)), lambda found: others[found[0]], old)
            if new != old:
                file.write_text(new)
        self.load()

    def replace(self, kind, name, old, new):
        """What the README of the example tells a person to replace."""
        file = self.files[kind, name]
        text = file.read_text()
        assert old in text, (kind, name, old)
        file.write_text(text.replace(old, new))
        self.load()

    def image(self, name):
        """An image of a vendor. Its first line tells the stand-in of the installer which release it holds."""
        spec = self.spec("MachineOS", name)
        file = pathlib.Path(spec["image"]["file"])
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(json.dumps({"version": spec["version"]}) + "\n" + "x" * 4096)
        self.replace("MachineOS", name, INVENTED, hashlib.sha256(file.read_bytes()).hexdigest())

    def git(self, *words):
        return subprocess.run(["git", "-C", self.folder, "-c", "user.name=Example", "-c", "user.email=person@example.test", *words],
                              check=True, capture_output=True, text=True).stdout

    def commit(self, message):
        if not (self.folder / ".git").exists():
            self.git("init", "--quiet", "--initial-branch=main")
        self.git("add", "--all")
        self.git("commit", "--quiet", "--message", message)

    def invent(self, world):
        """The values of part 1 of the secrets. The world expects the same ones."""
        login = base64.b64encode(("cp:" + PASSWORD).encode()).decode()
        pull = {"auths": {registry: {"auth": login} for registry in ("cloud.openshift.com", "quay.io", "registry.redhat.io", "registry.connect.redhat.com",
                                                                     "cp.icr.io", "docker.io")}}
        self.secrets.update({
            "openshift-pull-secret": {".dockerconfigjson": json.dumps(pull)}, "ceph-registry-credentials": {"username": "cp", "password": PASSWORD},
            "ceph-bmc-credentials": {"username": "operator", "password": PASSWORD}, "openshift-bmc-credentials": {"username": "operator", "password": PASSWORD},
            "directory-bind-password": {"token": PASSWORD}, "ceph-dashboard-client": {"token": "client-secret-1"},
            "ceph-object-gateway-sts-key": {"token": "Abcdef0123456789"}})
        for name in ("ceph-bmc-ca-bundle", "openshift-bmc-ca-bundle", "satellite-ca-bundle", "directory-ca-bundle"):
            self.secrets[name] = {"ca.crt": world.trust(name)}
