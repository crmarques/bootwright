"""Virtual machines of the made-up product, and for `demo-rack` physical ones, which are always there."""

import json

from bootwright.call import Failure
from lib.world import World, identity, load, moment, place


def validate(call):
    pass


def open_world(call):
    world = World(call)
    for name, one in call.objects.items():
        if name.startswith("KubernetesCluster/"):  # the login of the cluster that holds the virtual machine
            with open(one["facts"]["kubeconfig"], encoding="utf-8") as stream:
                if stream.read() != world.about["kubeconfigs"][one["metadata"]["name"]]:
                    raise Failure("clusters.login", "This is not the login of %s." % name)
            call.tool("demo-client")
    return world, place(call.object)


def physical(call):
    return "hostRef" in call.spec["hardware"]


def disk(name):
    return name.replace("machine/", "disk/")


def read(call):
    world, name = open_world(call)
    machine = world.thing(name)
    if machine is None:
        return world.answer("partial" if world.thing(disk(name)) else "absent")
    found = {"nativeID": machine["nativeID"], "macAddresses": machine["macAddresses"], "power": machine["power"],
             "medium": "ours" if ours(call, machine) else "foreign" if machine["medium"] else "empty", "disks": machine.get("disks", [])}
    if machine.get("restarts") and machine["disk"]:  # each second look finds it off
        with open(world.path("calls"), encoding="utf-8") as stream:
            found["power"] = "off" if stream.read().count(call.unit + " read\n") % 2 else "on"
    if machine["owner"] not in (None, call.mark) or call.record.get("nativeID", machine["nativeID"]) != machine["nativeID"]:
        return world.answer("foreign", **found)
    return world.answer("partial" if ours(call, machine) else "present", **found)


def create(call):
    world, name = open_world(call)
    if physical(call):
        machine = world.thing(name)
        host = call.objects["BareMetalHost/" + call.spec["hardware"]["hostRef"]]
        if machine["macAddresses"] != [nic["macAddress"] for nic in host["spec"]["nics"]]:
            raise Failure("safety.identity", "This is another machine.")
    else:
        cluster = "cluster/" + call.objects["MachineProvider/" + call.spec["hardware"]["providerRef"]]["spec"]["config"]["hostClusterRef"]
        world.effect("disk", disk(name), {"owner": call.mark, "on": cluster})
        machine = {"owner": call.mark, "nativeID": identity(), "power": "off", "medium": None, "disk": None, "on": cluster,
                   "macAddresses": [nic.get("macAddress", "02:00:00:00:99:01") for nic in call.spec["hardware"]["nics"]],
                   "spread": call.inputs.get("spread")}
        world.effect("machine", name, machine)
    return world.result(nativeID=machine["nativeID"], macAddresses=machine["macAddresses"])


def ours(call, machine):
    return machine["medium"] is not None and machine["medium"]["owner"] == call.mark


def start(call):
    import urllib.parse  # what only `start` needs takes longer to load than everything else here
    world, name = open_world(call)
    machine, medium = world.thing(name), call.inputs["medium"]
    if physical(call):
        address = call.objects["BareMetalHost/" + call.spec["hardware"]["hostRef"]]["spec"]["bmc"]["address"]
        world.alone("drive-" + urllib.parse.urlsplit(address).hostname)
    if machine["power"] != "off" or machine["medium"] and not ours(call, machine):
        raise Failure("safety.machine-on", "Somebody uses the machine.")
    world.keep(medium=identity())
    machine["medium"] = {"owner": call.mark, "from": "url" if physical(call) else "file"}
    world.effect("insert", name, machine)
    world.keep(started=moment())
    world.effect("power on", name, dict(machine, power="on"))
    boot(world, name, medium)
    return world.result()


def boot(world, name, medium):
    """What the machine does by itself: it reads the medium, installs what this says, and tells it."""
    import ssl
    import urllib.parse
    import urllib.request

    def fetch(url):
        with urllib.request.urlopen(url, context=ssl.create_default_context(cadata=medium.get("trustBundle"))) as stream:
            return stream.read()

    def report(stage, message):
        fetch(order["baseURL"] + "/report/" + stage + "?" + urllib.parse.quote(json.dumps(message)))
    if world.thing(name)["medium"]["from"] == "url":
        order = json.loads(fetch(medium["url"]))
    else:
        order = load(medium["file"])
        medium = dict(medium, trustBundle=order["trustBundle"])
    for file in order["files"]:
        fetch(order["baseURL"] + "/" + file)
    if order.get("rootDisk"):
        report("proved", dict(order["rootDisk"], path="/dev/sda"))
    machine = dict(world.thing(name), disk=order["disk"])
    if "members" not in order:
        machine["power"] = "off"
    world.write(name, machine)
    others = [world.thing(other) for other in order.get("members", [])]
    if others and all(other["disk"] == order["disk"] for other in others):
        world.write("cluster/" + order["name"], {"owner": order["disk"]["cluster"], "id": order["disk"]["id"], "members": order["members"], "labels": None,
                                                 "on": order["members"][0]})
    report("done", {"machine": name})


def eject(call):
    world, name = open_world(call)
    machine = world.thing(name)
    if machine["medium"]:
        if not ours(call, machine):
            raise Failure("safety.foreign", "The medium belongs to others.")
        world.effect("eject", name, dict(machine, medium=None))
    return world.result()


def off(call, world, name):
    """Turns the machine off. For a physical one the operator asks for it, or its install can still run (MACHINES-106).
    A real provider waits first until it is off by itself (MACHINES-113)."""
    machine = world.thing(name)
    installs = call.record.get("started", "") > moment(hours=6) and ours(call, machine)
    if machine["power"] == "on":
        if physical(call) and not installs and not call.inputs.get("proved"):
            raise Failure("safety.machine-on", "The machine is on, and others can use it now.")
        world.effect("power off", name, dict(machine, power="off"))


def power(call):
    world, name = open_world(call)
    state, machine = call.inputs["state"], world.thing(name)
    if state == "stop" and machine.get("deaf"):
        world.effect("stop", name, machine)
        raise Failure("demo.no-power-change", "The system does not stop.")
    if state != "on":
        off(call, world, name)
    elif machine["power"] != "on":
        world.effect("power on", name, dict(machine, power="on"))
    return world.result()


def remove(call):
    world, name = open_world(call)
    if not physical(call):
        for what in (name, disk(name)):
            if world.thing(what):
                world.effect("no " + what.split("/")[0], what, None)
        return world.result()
    if call.record.get("started"):  # else Bootwright never turned it on
        off(call, world, name)
        world.keep(started="")
    machine = world.thing(name)
    if ours(call, machine):
        world.effect("eject", name, dict(machine, medium=None))
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.provider(call)
