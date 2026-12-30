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
import yaml
from fleet import STORE
from git import QUIET
from stage import Wrong

LOGIN, VOLUMES = pathlib.Path("/root/kubeconfig"), pathlib.Path("/root/gitlab-volumes.json")
MOVE = "addons/gitlab/README.md", "## Move it to the other member"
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


def replace_controller(stage):
    """The controller burns, and a new one takes the last export: specs/lifecycle/copies.md. Gives the name of its machine."""
    file = pathlib.Path("/root/platform.backup")
    file.unlink(missing_ok=True)
    stage.run("export", "--to", file, input="a passphrase")
    stage.world.controller.burn()
    stage.run("controller", "install", "--yes")
    stage.run("import", "--from", file, "--repository", stage.inputs.folder, "--yes", input="a passphrase")
    stage.run("context", "use", "--name", stage.inputs.context, "--yes")
    return next(name for name, spec in stage.inputs.all("Machine") if "local" in spec.get("access", {}))


def darken(stage, machines):
    """A site has no power, so not even its hardware controllers answer. Gives the machines that were on."""
    ran = [name for name in machines if stage.world.machines[name].on]
    for name in machines:
        stage.world.machines[name].power_off()
        if name in stage.world.bmcs:
            stage.world.bmcs[name].hide()
    return ran


def light(stage, machines, ran):
    """The power is back, and what was on starts by itself."""
    for name in machines:
        if name in stage.world.bmcs:
            stage.world.bmcs[name].show()
        if name in ran:
            stage.world.machines[name].power_on()


# --- The input -----------------------------------------------------------------------------------------------------------------------------

def follow(stage, loss):
    """Each group that lost its primary gets another one: metro-dr.md, "One site is lost", step 7."""
    for group, spec in stage.inputs.all("ClusterGroup"):
        stays = [name for name in spec["clusterRefs"] if name not in loss.clusters]
        if spec.get("primaryRef") in loss.clusters and stays:
            lead(stage, group, stays[0])


def lead(stage, group, cluster):
    """The input names another primary, and DNS follows."""
    stage.inputs.replace("ClusterGroup", group, "  primaryRef: %s\n" % stage.inputs.spec("ClusterGroup", group)["primaryRef"], "  primaryRef: %s\n" % cluster)
    stage.inputs.commit("Another primary of " + group)
    stage.names()


# --- The API of a cluster ----------------------------------------------------------------------------------------------------------------

def oc(stage, cluster, *words, input=None):
    """`oc` with the login that Bootwright keeps."""
    client = next(path for path in (box.WORLD / "oc", box.WORLD / "kubectl") if path.exists())
    LOGIN.write_text(stage.reveal("KubernetesCluster/%s/kubeconfig" % cluster))
    done = subprocess.run([client, "--kubeconfig", LOGIN, *words], input=input, capture_output=True, text=True, cwd=stage.inputs.folder)
    if done.returncode:
        raise Wrong("`oc %s` on %s failed: %s" % (" ".join(words), cluster, done.stderr))
    return done.stdout


def shell(stage, cluster, text):
    """Commands of a page in the folder of the input, with the login that Bootwright keeps for a cluster."""
    LOGIN.write_text(stage.reveal("KubernetesCluster/%s/kubeconfig" % cluster))
    stage.bash("set -euo pipefail\nexport KUBECONFIG=%s\ncd %s\n%s" % (LOGIN, stage.inputs.folder, text))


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
    wait("a new backup", lambda: any(name not in old and one.get("phase") == "Completed" for name, one in look("backups.velero.io", "-n", STORE).items()))


# --- Git -----------------------------------------------------------------------------------------------------------------------------------

def save_volumes(stage):
    """Right after the build: when the cluster is lost, nobody else knows which volumes GitLab has."""
    for cluster, _ in stage.inputs.once("gitlab"):
        shell(stage, cluster, "cd /root\n" + commands(*MOVE)[0])


def fence(stage, cluster, command="add <address>/32 157680000"):
    """The storage takes nothing from the nodes of a cluster any more, or with `rm <address>/32` it does again."""
    networks = [name for _, spec in stage.inputs.all("StorageCluster") for name in spec["networks"]["publicRefs"]]
    for name in stage.inputs.members(cluster):
        for one in stage.inputs.spec("Machine", name)["network"]["addresses"]:
            if one["name"] in networks:
                ceph(stage, "osd blocklist range " + command.replace("<address>", one["address"]))


def cut_gitlab(stage, old):
    """Its cluster is lost and must not write any more: step 1 of the page."""
    fence(stage, old, commands(*MOVE)[1].splitlines()[0].removeprefix("ceph osd blocklist range "))
    stage.run("capture", "--yes", code=1)  # for the content in the folder of the input


def stop_gitlab(stage, old, group):
    """Its cluster works, and gives it away: the other row of step 1."""
    space, volumes = ("-n", "gitlab-system"), json.loads(VOLUMES.read_text())["items"]
    files = stage.inputs.folder.glob("gitops-repos/*/clusters/%s/*.yaml" % group)
    oc(stage, old, "delete", "applications.argoproj.io", "-n", "openshift-gitops", "root-" + group,
       *(yaml.safe_load(file.read_text())["metadata"]["name"] for file in files))
    shell(stage, old, re.search("`(oc delete %s .*?)`" % " ".join(space), (box.REPOSITORY / MOVE[0]).read_text())[1])
    wait("the end of its pods", lambda: not json.loads(oc(stage, old, "get", "pods", *space, "-o", "json"))["items"])
    oc(stage, old, "delete", "pvc", *space, *(one["spec"]["claimRef"]["name"] for one in volumes))
    oc(stage, old, "delete", "pv", *(one["metadata"]["name"] for one in volumes))


def start_gitlab(stage, new):
    """It goes on with its volumes on another member of its group: steps 2 to 4."""
    binding, _ = next(stage.inputs.bindings("gitlab"))
    content = commands(*MOVE)[2].replace("<repository>", binding["gitOps"]["repositoryRef"]).replace("<group>", binding["targets"]["names"][0])
    shell(stage, new, "oc create -f %s\n%s" % (VOLUMES, content))
    wait("GitLab on " + new, lambda: oc(stage, new, "get", "gitlab", "gitlab", "-n", "gitlab-system", "-o", "jsonpath={.status.phase}") == "Running")


def push(stage, repository, message, change):
    """A commit in a repository of the platform. `change` gets its folder."""
    bare = next(file for one in stage.world.volumes.values() if one.user and one.user.up for file in one.folder.glob("*/%s.git" % repository))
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


def ceph(stage, words):
    """A command of Ceph, on a host of the storage that answers."""
    nodes = [one for _, spec in stage.inputs.all("StorageCluster") for one in spec["nodes"]]
    good = next(one["machineRef"] for one in nodes if "_admin" in one["labels"] and stage.world.machines[one["machineRef"]].addresses)
    return stage.run("ssh", "--name", good, "--", "sudo cephadm shell -- ceph " + words, quiet=True)


def rejoin(stage, loss):
    """New hosts take the places of the lost ones: extensions/ceph/README.md, "Replace a host"."""
    script = commands("extensions/ceph/README.md", "### Replace a host")[1]
    for _, spec in stage.inputs.all("StorageCluster"):
        nodes = {one["machineRef"]: one["labels"] for one in spec["nodes"]}
        good = next((name for name, labels in nodes.items() if "_admin" in labels and name not in loss.machines), None)

        for name in loss.machines.intersection(nodes) if good else []:
            host, place = stage.inputs.fqdn(name), stage.inputs.spec("Machine", name)["siteRef"]
            short, stretched = host.partition(".")[0], "stretch" in spec
            values = {"good": good, "new": name, "host": host, "address": stage.world.hosts[name]["address"], "labels": ",".join(nodes[name]),
                      "site": place if stretched and "mon" in nodes[name] else ""}
            ceph(stage, "orch host rm %s --offline --force" % host)
            stage.bash("\n".join("%s=%s" % one for one in values.items()) + "\n" + script[script.index("set -euo"):])
            if stretched:
                wait("the OSDs of " + name, lambda: short in ceph(stage, "osd tree"))
                ceph(stage, "osd crush move %s root=default datacenter=%s" % (short, place))
