"""One virtual machine: its definition, its running instance, its volumes, and its start and stop."""

import hashlib
import json
import re

from bootwright import kube, wait
from bootwright.call import Failure
from lib import host
from lib.host import CDI, OWNER, VM

NAME, SPREAD, STARTED = "medium", "bootwright.io/spread", "bootwright.io/started"
BIND = "cdi.kubevirt.io/storage.bind.immediate.requested"
UNITS = {"": 1, "k": 10**3, "K": 10**3, "M": 10**6, "G": 10**9, "T": 10**12, "Ki": 2**10, "Mi": 2**20,
         "Gi": 2**30, "Ti": 2**40}
# Seconds.
POWER, GONE, EVERY = 300, 600, 3
ENDED = "Succeeded", "Failed"


def name(call):
    return call.object["metadata"]["name"]


def root(call):
    return name(call) + "-root"


def medium(call):
    return name(call) + "-medium"


def mac_addresses(call):
    """The declared address of each NIC, else a locally administered one that is always the same (PROVIDERS-69)."""
    found = []
    for nic in call.spec["hardware"].get("nics", []):
        digest = hashlib.sha256(("%s/%s" % (call.mark, nic["name"])).encode("utf-8")).hexdigest()
        found.append(nic.get("macAddress")
                     or ":".join(["02"] + [digest[place:place + 2] for place in range(0, 10, 2)]))
    return found


def profile(call):
    return next(one for one in host.provider(call)["machineProfiles"]
                if one["name"] == call.spec["hardware"]["profileRef"])


def quantity(mebibytes):
    """The form in which the API gives it back."""
    return "%dGi" % (mebibytes // 1024) if mebibytes % 1024 == 0 else "%dMi" % mebibytes


def size(text):
    """The bytes of a quantity such as `32Gi`."""
    found = re.fullmatch(r"(\d+)([A-Za-z]*)", str(text or ""))
    return int(found.group(1)) * UNITS[found.group(2)] if found and found.group(2) in UNITS else None


def body(call, storage_class, computed=None):
    """KUBEVIRT-10. A runbook gives variables in the place of the values that are computed."""
    wanted, computed = profile(call), computed or computes(call)
    memory, nics = computed["memory"], list(zip(host.attachments(call), computed["addresses"]))
    template = {"metadata": {"annotations": {OWNER: call.mark}}, "spec": {
        "domain": {
            "cpu": {"cores": wanted["cpu"], "sockets": 1, "threads": 1},
            "memory": {"guest": memory},
            "resources": {"requests": {"memory": memory}},
            "firmware": {"bootloader": {"efi": {"secureBoot": False}}},
            "devices": {
                "disks": [{"name": "root", "bootOrder": 1, "disk": {"bus": "virtio"}}],
                "interfaces": [{"name": "nic%d" % number, "bridge": {}, "macAddress": address}
                               for number, (_, address) in enumerate(nics)]}},
        "evictionStrategy": "LiveMigrate",
        "terminationGracePeriodSeconds": POWER,
        "networks": [{"name": "nic%d" % number, "multus": {"networkName": host.network_name(call, one)}}
                     for number, (one, _) in enumerate(nics)],
        "volumes": [{"name": "root", "dataVolume": {"name": root(call)}}]}}
    spread(call, template, computed["group"])
    disk = volume(call, root(call), {"blank": {}}, "%sGi" % wanted["diskGiB"], storage_class)
    return {"apiVersion": VM, "kind": "VirtualMachine",
            "metadata": {"name": name(call), "namespace": host.namespace(call),
                         "annotations": {OWNER: call.mark}},
            "spec": {"runStrategy": "Manual", "dataVolumeTemplates": [disk], "template": template}}


def computes(call):
    group = call.inputs.get("spread", {}).get("group")
    return {"memory": quantity(profile(call)["memoryMiB"]), "addresses": mac_addresses(call),
            "group": group and kube.owner(group)}


def spread(call, template, group):
    """PROVIDERS-45."""
    wanted = call.inputs.get("spread")
    if not wanted:
        return
    label = {SPREAD: group}
    term = {"labelSelector": {"matchLabels": label}, "topologyKey": "kubernetes.io/hostname"}
    template["metadata"]["labels"] = label
    template["spec"]["affinity"] = {"podAntiAffinity": (
        {"requiredDuringSchedulingIgnoredDuringExecution": [term]} if wanted["enforcement"] == "required"
        else {"preferredDuringSchedulingIgnoredDuringExecution": [{"weight": 100, "podAffinityTerm": term}]})}


def volume(call, title, source, storage, storage_class):
    """The metadata and `spec` of a data volume. CDI chooses the mode that fits the class: a file system on a block
    device made the disks too slow for an install."""
    return {"metadata": {"name": title, "annotations": {OWNER: call.mark, BIND: "true"}},
            "spec": {"source": source, "storage": {"storageClassName": storage_class,
                                                   "resources": {"requests": {"storage": storage}}}}}


def find(call, cluster):
    """The machine when it is ours, `None` when there is none, and a failure when it belongs to somebody else."""
    found = cluster.get(VM, "VirtualMachine", name(call), host.namespace(call))
    if found and not host.mine(call, found):
        raise Failure("safety.foreign", "VirtualMachine/%s in %s does not belong to this context."
                      % (name(call), host.namespace(call)))
    if found and call.record.get("nativeID", found["metadata"]["uid"]) != found["metadata"]["uid"]:
        raise Failure("safety.foreign",
                      "VirtualMachine/%s in %s is not the one that was created: its UID differs." % (
            name(call), host.namespace(call)))
    return found


def existing(call, cluster):
    machine = find(call, cluster)
    if machine is None:
        raise Failure("build.failed", "VirtualMachine/%s in %s does not exist."
                      % (name(call), host.namespace(call)))
    return machine


def volumes(call, cluster):
    """What exists of the root disk and the medium: each data volume before its claim."""
    found = [cluster.get(version, kind, title, host.namespace(call)) for title in (root(call), medium(call))
             for version, kind in ((CDI, "DataVolume"), ("v1", "PersistentVolumeClaim"))]
    return [one for one in found if one]


def title(found):
    return "%s/%s" % (found["kind"], found["metadata"]["name"])


def delete(call, cluster, found):
    """Never in the foreground: the pod of an upload that broke off and its second volume would then wait for each other."""
    try:
        cluster.delete(found, limit=GONE, dependents="Background")
    except Failure as error:
        if error.code != "calls.time-limit":
            raise
        raise Failure("kubevirt.not-gone", "%s in %s was not deleted. %s"
                      % (title(found), host.namespace(call), error.message)) from None


def disk_lacks(call, cluster):
    """Why the root disk cannot be used yet, or an empty text. CDI can remove a data volume that is filled."""
    found = {one["kind"]: kube.field(one, "status.phase") for one in volumes(call, cluster)
             if one["metadata"]["name"] == root(call)}
    if found.get("PersistentVolumeClaim") == "Bound" and found.get("DataVolume", "Succeeded") == "Succeeded":
        return ""
    phases = ", ".join("its %s is `%s`" % one for one in found.items())
    return "The root disk `%s` is not ready: %s." % (root(call), phases or "it does not exist")


def wait_for_disk(call, cluster):
    def look():
        late = disk_lacks(call, cluster)
        if late:
            raise wait.NotYet(late)
        return True

    wait.until(call, "the root disk of %s is ready" % call.unit, look, limit=GONE, every=EVERY,
               passes=(kube.Unavailable,))


def renew_disk(call, cluster, machine):
    """A machine that was started before can have a system on its disk, and the firmware would start that and not
    the medium. The host cluster makes an empty disk again from the definition of the machine."""
    if STARTED in machine["metadata"]["annotations"]:
        call.step("Replaces the disk of an earlier try")
        for one in volumes(call, cluster):
            if one["metadata"]["name"] == root(call) and host.mine(call, one):
                cluster.delete(one, limit=GONE)
        wait_for_disk(call, cluster)


def latest(cluster, machine):
    """Its instance, also one that ended. KubeVirt keeps that until the next start."""
    return cluster.get(VM, "VirtualMachineInstance", machine["metadata"]["name"], machine["metadata"]["namespace"])


def instance(cluster, machine):
    """The running instance of a machine, or `None`."""
    return runs(latest(cluster, machine), machine)


def orphan(call, cluster):
    """Whether its instance runs although the machine is gone. A deletion with `--cascade=orphan` leaves it."""
    found = cluster.get(VM, "VirtualMachineInstance", name(call), host.namespace(call))
    return bool(found) and kube.field(found, "status.phase") not in ENDED


def runs(found, machine):
    if not found or kube.field(found, "status.phase") in ENDED:
        return None
    if not belongs(found, machine):
        raise Failure("safety.foreign", "The instance `%s` that runs does not belong to our virtual machine."
                      % found["metadata"]["name"])
    return found


def belongs(instance, machine):
    return machine["metadata"]["uid"] in [one["uid"] for one in instance["metadata"].get("ownerReferences", [])]


def forget_instance(cluster, machine):
    """The pod of an instance that ended holds the claims of all volumes."""
    found = latest(cluster, machine)
    if kube.field(found, "status.phase") in ENDED and belongs(found, machine):
        cluster.delete(found, limit=GONE)


def cdroms(machine):
    """The data volume behind each CD-ROM, `None` for another kind of volume. The key is the name of the disk."""
    inner = machine["spec"]["template"]["spec"]
    sources = {one["name"]: kube.field(one, "dataVolume.name") for one in inner.get("volumes", [])}
    return {one["name"]: sources.get(one["name"]) for one in inner["domain"]["devices"].get("disks", [])
            if "cdrom" in one}


def request(cluster, machine, verb, options):
    """Asks for a start or a stop. `Conflict` says that it is on its way or done, or that the machine starts by itself."""
    path = "/apis/subresources.kubevirt.io/v1/namespaces/%s/virtualmachines/%s/%s" % (
        machine["metadata"]["namespace"], machine["metadata"]["name"], verb)
    try:
        cluster.command(["replace", "--raw", path, "-f", "-"], input=json.dumps(options))
    except kube.Refused as error:
        if error.reason != "Conflict":
            raise


def turn_on(call, cluster, machine):
    seen = []

    def look():
        last = latest(cluster, machine)
        found = runs(last, machine)
        seen.append(kube.field(last, "metadata.uid"))
        if kube.field(found, "status.phase") == "Running":
            return True
        if not found:
            # The answer to the start was lost, and the installer has turned the machine off meanwhile (KUBEVIRT-21).
            if seen[-1] not in (None, seen[0]) and kube.field(last, "status.phase") == "Succeeded" and belongs(last, machine):
                return True
            request(cluster, machine, "start", {})
        raise wait.NotYet(waits_for(found))

    wait.until(call, "VirtualMachine/%s runs" % name(call), look, limit=POWER, every=EVERY,
               passes=(kube.Unavailable,), code="kubevirt.not-running")


def waits_for(found):
    """What an instance says about itself, first of all why no node takes it."""
    failing = [one for one in kube.field(found, "status.conditions") or [] if one.get("status") != "True"]
    failing.sort(key=lambda one: one.get("type") != "PodScheduled")
    said = "%s: %s" % (failing[0].get("reason"), failing[0].get("message")) if failing else "no message"
    return "%s, %s" % (kube.field(found, "status.phase") or "no instance yet", said)


def is_on(running, machine):
    """Whether it runs or is about to: with `Always`, the host cluster starts a machine again whose guest ended."""
    return bool(running) or kube.field(machine, "spec.runStrategy") == "Always"


def turn_off(call, cluster, machine, options):
    def look():
        found = instance(cluster, machine)
        if not found and not is_on(found, find(call, cluster)):
            return True
        if not kube.field(found, "metadata.deletionTimestamp"):
            request(cluster, machine, "stop", options)
        raise wait.NotYet("it is `%s`" % kube.field(found, "status.phase") if found else "it was about to start again")

    # A process that does not end at its signal is killed only when the time of its pod is over: POWER and 30 seconds.
    wait.until(call, "VirtualMachine/%s is off" % name(call), look, limit=GONE if options else POWER, every=EVERY,
               passes=(kube.Unavailable,), code="kubevirt.not-gone")


def declared(call, machine):
    """KUBEVIRT-17."""
    inner, hardware = machine["spec"]["template"]["spec"], call.spec["hardware"]
    domain = inner["domain"]
    cpu = domain.get("cpu", {})
    disk = kube.field(machine, "spec.dataVolumeTemplates[0].spec.storage.resources.requests.storage")
    real = (cpu.get("cores", 1) * cpu.get("sockets", 1) * cpu.get("threads", 1),
            size(kube.field(domain, "memory.guest")), size(disk))
    fitting = [one["name"] for one in host.provider(call)["machineProfiles"]
               if (one["cpu"], one["memoryMiB"] * 2**20, one["diskGiB"] * 2**30) == real]
    values = {"profileRef": choose(hardware["profileRef"], fitting)}
    networks = {one["name"]: kube.field(one, "multus.networkName") for one in inner.get("networks", [])}
    addresses = {one["name"]: one.get("macAddress") for one in domain["devices"].get("interfaces", [])}
    for number, nic in enumerate(hardware.get("nics", [])):
        if "attachmentRef" in nic:  # else the provider has only one, so there is no other to tell (PROVIDERS-67)
            there = [one["name"] for one in host.provider(call)["networkAttachments"]
                     if host.network_name(call, one) == networks.get("nic%d" % number)]
            values["nics[name=%s].attachmentRef" % nic["name"]] = choose(nic["attachmentRef"], there)
        if "macAddress" in nic:
            values["nics[name=%s].macAddress" % nic["name"]] = addresses.get("nic%d" % number)
    return {"Machine.spec.hardware." + field: value for field, value in values.items() if value}


def choose(wanted, fitting):
    """The declared name when it fits, else the only one that does."""
    return wanted if wanted in fitting else fitting[0] if len(fitting) == 1 else None
