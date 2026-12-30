"""A hub in small. It puts the root of a group on a member, and only a test moves it from there."""

from lib.world import World


def open_world(call):
    return World(call), "mover/" + call.unit


def root(places, cluster):
    return "root/%s on %s" % (places["name"], cluster)


def program(call):
    world, name = open_world(call)
    places, group = call.inputs["places"], call.objects[call.inputs["objects"]["group"]]
    with open(call.inputs["cluster"]["kubeconfig"], encoding="utf-8") as stream:
        login = stream.read()
    here = next(cluster for cluster, its in world.about["kubeconfigs"].items() if its == login)  # the active hub, also of a group
    wanted = {"owner": call.mark, "on": "cluster/" + here, "mark": places["mark"],
              "objects": sorted("%(kind)s/%(name)s" % one for one in places["objects"])}
    if wanted != world.thing(name):
        world.effect("hub", name, wanted)
    if not any(world.thing(root(places, member)) for member in group["spec"]["clusterRefs"]):
        primary = group["spec"]["primaryRef"]
        world.effect("root", root(places, primary), {"owner": call.mark, "on": "cluster/" + primary})
    return world.result()


def read(call):
    world, name = open_world(call)
    thing = world.thing(name)
    if thing is None:
        return world.answer("absent")
    return world.answer("present" if thing["owner"] == call.mark else "foreign")


def remove(call):
    """The hub lets go. What the group has stays where it is, and its engine gets the root, with the mark of the group."""
    world, name = open_world(call)
    places = call.inputs["places"]
    for member in call.objects[call.inputs["objects"]["group"]]["spec"]["clusterRefs"]:
        engine = world.thing("engine/" + member)
        if world.thing(root(places, member)):
            if engine:
                world.write("engine/" + member, dict(engine, groups={places["name"]: places["mark"]}))
            world.effect("no root", root(places, member), None)
    if world.thing(name):
        world.effect("no hub", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.mover(call)
