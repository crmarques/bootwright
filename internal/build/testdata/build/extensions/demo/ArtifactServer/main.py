"""A file server of the made-up product. The test itself answers for it, as long as the thing is there."""

import os
import shutil
import stat

from bootwright.call import Failure
from lib.world import World


def validate(call):
    pass


def open_world(call):
    return World(call), "server/" + call.object["metadata"]["name"]


def read(call):
    world, name = open_world(call)
    server = world.thing(name)
    if server is None:
        return world.answer("absent")
    return world.answer("present" if server["owner"] == call.mark else "foreign")


def create(call):
    world, name = open_world(call)
    served = call.inputs["served"]
    if stat.S_IMODE(os.stat(served).st_mode) != 0o711:
        raise Failure("demo.failed", "The folder has another mode.")
    call.secret_file(call.spec["tls"]["secretRef"], "tls.key")
    if not call.hosts[call.spec["machineRef"]].get("local"):
        raise Failure("demo.failed", "This is not the controller.")
    log = os.path.join(os.path.dirname(served), "log")
    os.makedirs(log, exist_ok=True)
    world.effect("server", name, {"owner": call.mark, "served": True})
    contacts = {one["name"]: one["address"] for one in call.objects["Machine/" + call.spec["machineRef"]]["spec"]["network"]["contacts"]}
    return world.result(urls={one["name"]: "https://%s:%d" % (contacts[one["addressRef"]], call.spec["port"]) for one in call.spec["endpoints"]},
                        accessLog=os.path.join(log, "access.log"))


def remove(call):
    world, name = open_world(call)
    if world.thing(name):
        world.effect("no server", name, None)
    if call.record.get("accessLog"):
        shutil.rmtree(os.path.dirname(call.record["accessLog"]), ignore_errors=True)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.files(call)
