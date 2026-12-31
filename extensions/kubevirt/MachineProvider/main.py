"""Virtual machines on a Kubernetes cluster with KubeVirt."""

import time

from bootwright import kube, wait
from bootwright.call import Failure
from lib import host, machine, media
from lib.byhand import runbook  # noqa: F401


def validate(call):
    objects = dict(call.objects)
    objects["%s/%s" % (call.object["kind"], call.object["metadata"]["name"])] = call.object
    providers = [name for name, one in objects.items()
                 if name.startswith("MachineProvider/") and one["spec"].get("extension") == "kubevirt"]
    for name in providers:
        for number, one in enumerate(objects[name]["spec"].get("networkAttachments", [])):
            if (not one.get("config", {}).get("hostNetwork") or not one.get("untaggedNetworkRef")
                    or one.get("taggedNetworkRefs")):
                call.finding("spec.networkAttachments[%d]" % number,
                             "It must name a host network in `config.hostNetwork` and an untagged Network, "
                             "and no tagged one.", code="input.invalid", object=name)
    for name, one in objects.items():
        kind, _, title = name.partition("/")
        provider = "MachineProvider/%s" % one["spec"].get("hardware", {}).get("providerRef")
        if kind == "Machine" and provider in providers and len(title) > 50:
            call.finding("metadata.name",
                         "The name has more than 50 characters. The names of its volumes follow from it.",
                         code="input.invalid", object=name)


def read(call):
    cluster = host.connect(call)
    try:
        found = machine.find(call, cluster)
        running = found and machine.instance(cluster, found)
    except Failure as error:
        if error.code != "safety.foreign":
            raise
        return call.answer("foreign", error.message)
    volumes = machine.volumes(call, cluster)
    if found is None:
        others = [one for one in volumes if not host.mine(call, one)]
        if others:
            return call.answer("foreign", "%s does not belong to this context." % title(others[0]))
        if volumes:
            return call.answer("partial", "The machine is gone, but not %s." % ", ".join(map(title, volumes)))
        return call.answer("absent")
    discs = machine.cdroms(found).values()
    medium = "empty" if not discs else "ours" if set(discs) == {machine.medium(call)} else "foreign"
    nics = found["spec"]["template"]["spec"]["domain"]["devices"].get("interfaces", [])
    outputs = {"nativeID": found["metadata"]["uid"], "medium": medium,
               "power": "on" if running else "off",
               "macAddresses": [one.get("macAddress") for one in nics],
               "declared": machine.declared(call, found)}
    if medium == "ours":
        return call.answer("partial", "The install medium of Bootwright is still in the machine.", **outputs)
    late = machine.disk_lacks(call, cluster)
    return call.answer("partial", late, **outputs) if late else call.answer("present", **outputs)


def title(found):
    return "%s/%s" % (found["kind"], found["metadata"]["name"])


def create(call):
    cluster = host.connect(call)
    # It never takes what is there already, not even its own rest (PROVIDERS-68).
    for one in [machine.find(call, cluster)] + machine.volumes(call, cluster):
        if one:
            raise Failure("kubevirt.not-gone" if host.mine(call, one) else "safety.foreign",
                          "%s in %s is there already, and a new machine takes only new disks."
                          % (title(one), host.namespace(call)))
    host.check(call, cluster)
    host.make_namespace(call, cluster)
    made = cluster.apply([machine.body(call, host.storage_class(call, cluster))])[0]
    call.keep(nativeID=made["metadata"]["uid"], macAddresses=machine.mac_addresses(call))
    machine.wait_for_disk(call, cluster)


def start(call):
    cluster = host.connect(call)
    found = machine.existing(call, cluster)
    if machine.instance(cluster, found):
        raise Failure("safety.machine-on",
                      "VirtualMachine/%s runs. A medium goes only into a machine that is off."
                      % machine.name(call))
    if set(machine.cdroms(found).values()) - {machine.medium(call)}:
        raise Failure("kubevirt.foreign-medium",
                      "VirtualMachine/%s has a CD-ROM that Bootwright did not put in." % machine.name(call))
    media.take_out(call, cluster, found)
    machine.renew_disk(call, cluster, found)
    call.keep(medium=machine.medium(call))
    media.insert(call, cluster, machine.existing(call, cluster), call.inputs["medium"]["file"])
    call.keep(started=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()))
    machine.turn_on(call, cluster, found)


def eject(call):
    cluster = host.connect(call)
    found = machine.find(call, cluster)
    if found:
        media.take_out(call, cluster, found)


def power(call):
    cluster = host.connect(call)
    found = machine.existing(call, cluster)
    if call.inputs["state"] != "on":
        machine.turn_off(call, cluster, found, {} if call.inputs["state"] == "stop" else {"gracePeriod": 0})
        return
    # During the install a machine that turns itself off must stay off. After it, the machine must start again with its
    # node (KUBEVIRT-16).
    installs = machine.medium(call) in machine.cdroms(found).values()
    if not installs and found["spec"]["runStrategy"] != "Always":
        cluster.patch(found, [{"op": "replace", "path": "/spec/runStrategy", "value": "Always"}])
    machine.turn_on(call, cluster, found)


def remove(call):
    """Deletes only what has our mark, the running instance first (KUBEVIRT-18)."""
    cluster = host.connect(call)
    found = machine.find(call, cluster)
    if not found and not any(host.mine(call, one) for one in machine.volumes(call, cluster)):
        return
    if found:
        machine.turn_off(call, cluster, found, {"gracePeriod": 0})
        delete(call, cluster, found)

    def look():
        rest = machine.volumes(call, cluster)
        for one in rest:
            if host.mine(call, one):
                delete(call, cluster, one)
        if rest:
            raise wait.NotYet("%s is still there" % ", ".join(map(title, rest)))
        return True

    wait.until(call, "the volumes of %s are gone" % call.unit, look, limit=machine.GONE, every=machine.EVERY,
               passes=(kube.Unavailable,),
               code="kubevirt.not-gone")


def delete(call, cluster, found):
    """Never in the foreground: the pod of an upload that broke off and its second volume would then wait for each other."""
    try:
        cluster.delete(found, limit=machine.GONE, dependents="Background")
    except Failure as error:
        if error.code != "calls.time-limit":
            raise
        raise Failure("kubevirt.not-gone", "%s in %s was not deleted. %s"
                      % (title(found), host.namespace(call), error.message)) from None
