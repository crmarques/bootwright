"""What a person does beside `bootwright`: in the input, in Git, at the products, and with new hardware.

Each function follows a page of the repository, and names it. So when a page is wrong, a scenario fails.
"""

import json
import pathlib
import re
import shutil
import subprocess
import textwrap
import time

import box
from fleet import STORE
from git import QUIET
from stage import Wrong

LOGIN = pathlib.Path("/root/kubeconfig")
RESTORE = """
apiVersion: cluster.open-cluster-management.io/v1beta1
kind: Restore
metadata:
  name: takeover
  namespace: open-cluster-management-backup

spec:
  cleanupBeforeRestore: None
  veleroManagedClustersBackupName: latest
  veleroCredentialsBackupName: latest
  veleroResourcesBackupName: latest
"""


class Loss:
    """Machines that are gone, and what stood on them."""

    def __init__(self, inputs, machines):
        self.named, self.machines, self.clusters = sorted(machines), set(machines), []
        for _ in inputs.all("KubernetesCluster"):  # one cluster can run the machines of another
            for name, _ in inputs.all("KubernetesCluster"):
                if name not in self.clusters and self.machines.issuperset(inputs.members(name)):
                    self.clusters.append(name)
                    self.machines.update(one for one, _ in inputs.all("Machine") if inputs.below(one) == name)

    def has(self, inputs, addon):
        """Whether something that exists only once was there."""
        return any(cluster in self.clusters for cluster, _ in inputs.once(addon))

    def names(self, path):
        """Whether something carries the name of a lost thing."""
        return any(name in path for name in (*self.clusters, *self.machines))


# --- The hardware, and what other products still know of it ----------------------------------------------------------------------------

def burn(stage, machines):
    """They are lost, with everything on their disks. New ones take their places, and their numbers go into the input."""
    loss = Loss(stage.inputs, machines)
    for name in loss.named:
        host = stage.inputs.below(name)
        others = (stage.world.platforms[host].guests if host else stage.world.machines)[name].burn()
        if name in stage.world.bmcs:
            stage.world.bmcs[name].show()
            stage.inputs.renumber(others)
    if loss.machines.intersection(stage.world.bmcs):
        stage.inputs.commit("New machines")
    return loss


def tidy(stage, loss):
    """What still knows the lost things. The central part of the security refuses a cluster that it has already
    (addons/acs-member/README.md), and a virtual machine stays in the cluster that runs it."""
    for name in loss.machines:
        host = stage.inputs.below(name)
        if host and host not in loss.clusters:
            provider = stage.inputs.spec("MachineProvider", stage.inputs.spec("Machine", name)["hardware"]["providerRef"])
            oc(stage, host, "delete", "virtualmachines.kubevirt.io", name, "-n", provider["config"]["namespace"])
    for one in stage.world.platforms.values():
        center = one.up and getattr(one, "center", None)
        for key in [key for key, entry in center.clusters.items() if entry["name"] in loss.clusters] if center else []:
            del center.clusters[key]


# --- The input -----------------------------------------------------------------------------------------------------------------------------

def replace(stage, group, *changes):
    """Changes lines in the file of a group."""
    for old, new in changes:
        stage.inputs.replace("ClusterGroup", group, old, new)


def leave(stage, loss):
    """When a group lost its primary, takes the lost clusters out of their groups, and names another primary: metro-dr.md, step 7. Gives the
    groups with who left."""
    left = {}
    if not any(spec.get("primaryRef") in loss.clusters for _, spec in stage.inputs.all("ClusterGroup")):
        return left
    for group, spec in stage.inputs.all("ClusterGroup"):
        gone = [name for name in spec["clusterRefs"] if name in loss.clusters]
        stays = [name for name in spec["clusterRefs"] if name not in gone]
        if gone and stays and spec.get("primaryRef") in gone:
            replace(stage, group, ("  primaryRef: %s\n" % spec["primaryRef"], "  primaryRef: %s\n" % stays[0]))
        if gone and stays:
            replace(stage, group, *(("    - %s\n" % name, "") for name in gone))
            left[group] = gone
    stage.inputs.commit("Without what is lost")
    stage.names()
    return left


def come_back(stage, left):
    for group, names in left.items():
        replace(stage, group, ("  clusterRefs:\n", "  clusterRefs:\n" + "".join("    - %s\n" % name for name in names)))
    stage.inputs.commit("With what was built again")


# --- The API of a cluster ----------------------------------------------------------------------------------------------------------------

def oc(stage, cluster, *words, input=None):
    """`oc` with the login that Bootwright keeps."""
    client = next(path for path in (box.WORLD / "oc", box.WORLD / "kubectl") if path.exists())
    LOGIN.write_text(stage.reveal("KubernetesCluster/%s/kubeconfig" % cluster))
    done = subprocess.run([client, "--kubeconfig", LOGIN, *words], input=input, capture_output=True, text=True, cwd=stage.inputs.folder)
    if done.returncode:
        raise Wrong("`oc %s` on %s failed: %s" % (" ".join(words), cluster, done.stderr))
    return done.stdout


def wait(what, look, limit=180):
    end = time.monotonic() + limit
    while not look():
        if time.monotonic() > end:
            raise Wrong("a person waits in vain for " + what)
        time.sleep(2)


def take_over(stage, loss):
    """Another hub becomes the active one: addons/acm-backup-schedule/README.md, "The active hub is lost", steps 2 to 7."""
    binding = next(spec for _, spec in stage.inputs.all("AddonBinding") if spec["addon"] == "acm-backup-schedule")
    group = binding["targets"]["names"][0]
    hub = next(name for name in stage.inputs.spec("ClusterGroup", group)["clusterRefs"] if name not in loss.clusters)
    restores = "restore.cluster.open-cluster-management.io"
    living = {name for _, names in stage.inputs.bindings("acm-member") for name in names if name not in loss.clusters}

    def look(kind, *words):
        found = json.loads(oc(stage, hub, "get", kind, *words, "-o", "json"))
        return {one["metadata"]["name"]: one.get("status", {}) for one in found["items"]}

    for name in look(restores, "-n", STORE):
        oc(stage, hub, "delete", restores, name, "-n", STORE)
    oc(stage, hub, "apply", "-f", "-", input=RESTORE)
    wait("the restore", lambda: look(restores, "-n", STORE)["takeover"].get("phase") == "Finished")
    wait("the clusters", lambda: living <= {name for name, status in look("managedclusters").items() if any(
        (one["type"], one["status"]) == ("ManagedClusterConditionAvailable", "True") for one in status.get("conditions", []))})
    oc(stage, hub, "delete", restores, "takeover", "-n", STORE)
    old = set(look("backups.velero.io", "-n", STORE))
    if loss.has(stage.inputs, "gitlab"):
        # No Git server brings the schedule now. The content comes from the copy on the controller.
        stage.run("capture", "--yes", code=1)
        oc(stage, hub, "apply", "-k", "gitops-repos/%s/acm-backup-schedule/clusters/%s/schedule" % (binding["gitOps"]["repositoryRef"], group))
        for center, _ in stage.inputs.bindings("acs-central"):
            text = commands("addons/acs-central/README.md", "## After the loss of a hub")[0]
            stage.bash("set -e\nexport KUBECONFIG=%s\ncd %s\n" % (LOGIN, stage.inputs.folder)
                       + text.replace("<repository>", center["gitOps"]["repositoryRef"]).replace("<group>", group))
    wait("a new backup", lambda: any(name not in old and one.get("phase") == "Completed" for name, one in look("backups.velero.io", "-n", STORE).items()))


# --- Git -----------------------------------------------------------------------------------------------------------------------------------

def push(stage, repository, message, change):
    """A commit in a repository of the platform. `change` gets its folder."""
    bare = next(file for one in stage.world.platforms.values() if one.up for file in one.folder.glob("*/*/%s.git" % repository))
    place = pathlib.Path("/root/clone")
    shutil.rmtree(place, ignore_errors=True)

    def git(*words):
        subprocess.run(["git", "-c", "safe.directory=*", "-c", "user.name=Example", "-c", "user.email=person@example.test", *map(str, words)],
                       env=QUIET, check=True, capture_output=True)
    git("clone", "--quiet", bare, place)
    change(place)
    git("-C", place, "add", "--all")
    git("-C", place, "commit", "--quiet", "--message", message)
    git("-C", place, "push", "--quiet", "origin", "HEAD:main")


# --- The storage ---------------------------------------------------------------------------------------------------------------------------

def commands(page, heading):
    """The commands of a page, below a heading."""
    found = re.findall(r"^( *)```sh\n(.*?)\n\1```$", (box.REPOSITORY / page).read_text().partition("\n%s\n" % heading)[2], re.M | re.S)
    return [textwrap.dedent(text) for _, text in found]


def rejoin(stage, loss):
    """New hosts take the places of the lost ones: extensions/ceph/README.md, "Replace a host"."""
    script = commands("extensions/ceph/README.md", "### Replace a host")[1]
    for _, spec in stage.inputs.all("StorageCluster"):
        nodes = {one["machineRef"]: one["labels"] for one in spec["nodes"]}
        good = next((name for name, labels in nodes.items() if "_admin" in labels and name not in loss.machines), None)

        def ceph(words):
            return stage.run("ssh", "--name", good, "--", "sudo cephadm shell -- ceph " + words, quiet=True)

        for name in loss.machines.intersection(nodes) if good else []:
            host, place = stage.inputs.fqdn(name), stage.inputs.spec("Machine", name)["siteRef"]
            short, stretched = host.partition(".")[0], "stretch" in spec
            values = {"good": good, "new": name, "host": host, "address": stage.world.hosts[name]["address"], "labels": ",".join(nodes[name]),
                      "site": place if stretched and "mon" in nodes[name] else ""}
            ceph("orch host rm %s --offline --force" % host)
            stage.bash("\n".join("%s=%s" % one for one in values.items()) + "\n" + script[script.index("set -euo"):])
            if stretched:
                wait("the OSDs of " + name, lambda: short in ceph("osd tree"))
                ceph("osd crush move %s root=default datacenter=%s" % (short, place))
