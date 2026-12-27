"""A program of an add-on."""

from bootwright.call import Failure
from lib.world import World, identity


def open_world(call):
    return World(call), "probe/" + call.inputs["target"]


def program(call):
    world, name = open_world(call)
    login = call.secret("login", "password")
    if login != world.thing("object/store/ObjectUser/user")["key"] or sorted(call.hosts) != ["store-01"]:
        raise Failure("demo.failed", "This is another login, or there are other hosts.")
    thing = world.thing(name) or {"owner": call.mark, "token": identity(), "on": "cluster/" + call.inputs["target"].partition("/")[2]}
    wanted = dict(thing, size=call.inputs["config"]["size"], **{"class": call.inputs["values"]["class"]})
    if wanted != world.thing(name):
        world.effect("probe", name, wanted)
    world.secret("token", {"token": thing["token"]})
    return world.result(address="192.0.2.99")


def read(call):
    world, name = open_world(call)
    thing = world.thing(name)
    if thing is None:
        return world.answer("absent")
    return world.answer("present" if thing["owner"] == call.mark else "foreign")


def remove(call):
    world, name = open_world(call)
    if world.thing(name):
        world.effect("no probe", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.probe(call)
