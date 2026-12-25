"""What is inside a storage cluster of the made-up product. `create` completes a half made thing."""

from bootwright.call import Failure
from lib.world import World, identity


def validate(call):
    pass


def open_world(call):
    return World(call), "object/%s/%s/%s" % (call.spec["clusterRef"], call.object["kind"], call.object["metadata"]["name"])


def read(call):
    world, name = open_world(call)
    thing = world.thing(name)
    if thing is None:
        return world.answer("absent")
    if thing["owner"] != call.mark:
        return world.answer("foreign")
    return world.answer("present" if thing["complete"] else "partial")


def create(call):
    world, name = open_world(call)
    if world.thing("storage/" + call.spec["clusterRef"]) is None:
        raise Failure("demo.failed", "There is no cluster.")
    thing = world.thing(name)
    if thing is None:
        thing = {"owner": call.mark, "complete": False, "key": identity(), "on": "storage/" + call.spec["clusterRef"]}
        world.effect("object", name, thing)
    if not thing["complete"]:
        thing["complete"] = True
        world.effect("complete", name, thing)
    if call.object["kind"] == "ObjectUser":
        world.secret("accessKey", {"username": "user", "password": thing["key"]})
    return world.result()


def remove(call):
    world, name = open_world(call)
    if world.thing(name):
        world.effect("no object", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.inside(call)
