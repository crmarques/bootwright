"""Installs one version, and finds no other one good enough."""

from lib.world import World


def open_world(call):
    cluster = call.inputs["target"].partition("/")[2]
    return World(call), "cache/" + cluster, "cluster/" + cluster


def program(call):
    world, name, cluster = open_world(call)
    wanted = {"owner": call.mark, "on": cluster, "values": call.inputs["values"]}
    if wanted != world.thing(name):
        world.effect("cache", name, wanted)
    return world.result()


def read(call):
    world, name, _ = open_world(call)
    thing = world.thing(name)
    if thing is None:
        return world.answer("absent")
    real, wanted = thing["values"]["version"], call.inputs["values"]["version"]
    return world.answer("present") if real == wanted else world.answer("partial", "The version is %s, not %s." % (real, wanted))


def remove(call):
    world, name, _ = open_world(call)
    if world.thing(name):
        world.effect("no cache", name, None)
    return world.result()
