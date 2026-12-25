"""An operating system of the made-up product."""

import json
import os

from bootwright.call import Failure
from lib.world import World, identity, place


def validate(call):
    pass


def open_world(call):
    return World(call, "system"), place(call.object)


def media(call):
    world, name = open_world(call)
    machine, name = world.thing(name), call.object["metadata"]["name"]
    if call.inputs["macAddresses"] != machine["macAddresses"] or call.inputs["nativeID"] != machine["nativeID"]:
        raise Failure("safety.identity", "The inputs name another machine.")
    if not os.path.exists(call.objects["MachineOS/" + call.spec["os"]["install"]["osRef"]]["spec"]["image"]["file"]):
        raise Failure("os.image", "The image is missing.")
    key = "ssh-ed25519 " + identity()
    answers = name + ".conf"
    with open(os.path.join(call.inputs["folder"], answers), "w", encoding="utf-8") as stream:
        stream.write("private")
    with open(os.path.join(call.inputs["folder"], name + ".iso"), "w", encoding="utf-8") as stream:
        json.dump({"baseURL": call.inputs["baseURL"], "trustBundle": call.inputs["trustBundle"], "files": [answers],
                   "rootDisk": call.spec["hardware"].get("rootDisk", {"sizeBytes": 64 << 30}), "disk": {"system": key, "owner": None}}, stream)
    return world.result(media=[{"machine": name, "file": name + ".iso", "files": [answers]}], hostKey=key)


def wait(call):
    from bootwright.access_log import AccessLog
    world, name = open_world(call)
    told = {report.stage: json.loads(report.message) for report in AccessLog(call.inputs["accessLog"], call.inputs["path"]).poll()}
    if told.get("done") != {"machine": name}:
        raise Failure("calls.medium-not-read", "Nobody read the medium.")
    world.keep(rootDisk={name: told["proved"][name] for name in ("serialNumber", "wwn", "sizeBytes") if name in told["proved"]})
    return world.result()


def login(call, machine):
    """Fails when nothing answers, or not the system that has the key and the login that the core knows."""
    host = call.hosts[call.object["metadata"]["name"]]
    if machine["power"] != "on" or not machine["disk"] or machine.get("silent"):
        raise Failure("safety.unknown", "The system does not answer.")
    if not machine["disk"].get("system") == call.inputs["hostKey"] == host["hostKey"]:
        raise Failure("calls.host-key", "Another system answers.")
    with open(host["keyFile"], encoding="utf-8") as stream:
        if "BEGIN OPENSSH PRIVATE KEY" not in stream.read():
            raise Failure("safety.unknown", "The system refuses the login.")


def create(call):
    world, name = open_world(call)
    machine = world.thing(name)
    login(call, machine)
    machine["disk"]["owner"] = call.mark
    world.effect("mark", name, machine)
    return world.result(hostKey=call.inputs["hostKey"])


def read(call):
    world, name = open_world(call)
    machine = world.thing(name)
    login(call, machine)
    owner = machine["disk"]["owner"]
    return world.answer("partial" if owner is None else "present" if owner == call.mark else "foreign")


def remove(call):
    world, name = open_world(call)
    machine = world.thing(name)
    login(call, machine)
    world.effect("clear", name, dict(machine, disk=None, power="off"))
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.system(call)
