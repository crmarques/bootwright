"""A storage cluster of the made-up product."""

from lib.world import World, identity


def validate(call):
    if call.spec["config"]["release"] == "0":
        call.finding("spec.config.release", "there is no release 0")
    if call.spec["config"]["release"] == "old":
        call.note("The release is old.", "demo.old")


def open_world(call):
    return World(call), "storage/" + call.object["metadata"]["name"]


def members(call):
    return [node["machineRef"] for node in call.spec["nodes"]]


def read(call):
    world, name = open_world(call)
    cluster = world.thing(name)
    if cluster is None:
        return world.answer("absent")
    if cluster["owner"] != call.mark or call.record.get("clusterID") != cluster["id"]:
        return world.answer("foreign")
    return world.answer("present" if cluster["members"] == members(call) else "partial", clusterID=cluster["id"])


def create(call):
    world, name = open_world(call)
    cluster = {"owner": call.mark, "id": identity(), "members": [], "release": call.spec["config"]["release"]}
    world.keep(clusterID=cluster["id"])
    world.effect("begin", name, cluster)
    for member in members(call):
        if not call.hosts[member]["hostKey"]:
            world.broken("it gets no host key of %s" % member)
        cluster["members"].append(member)
        world.effect("member " + member, name, cluster)
    return world.result(clusterID=cluster["id"])


def remove(call):
    world, name = open_world(call)
    cluster = world.thing(name)
    if cluster:
        while cluster["members"]:
            member = cluster["members"].pop()
            world.effect("no member " + member, name, cluster)
        world.effect("no cluster", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.storage(call)
