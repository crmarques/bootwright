"""Joins the clusters whose logins it gets, and gives all of them one token."""

from bootwright.call import Failure
from lib.world import World, identity


def open_world(call):
    return World(call), "member/" + call.unit


def text(path):
    with open(path, encoding="utf-8") as stream:
        return stream.read()


def program(call):
    world, name = open_world(call)
    logins, clusters = world.about["kubeconfigs"], []
    for cluster, login in sorted(call.inputs["clusters"].items()):
        clusters.append(cluster.partition("/")[2])
        if text(login["kubeconfig"]) != logins[clusters[-1]] or not call.objects[cluster]["facts"]["appsDomain"].startswith("apps." + clusters[-1]):
            raise Failure("clusters.login", "This is another login, or another cluster.")
    here = next(cluster for cluster in clusters if logins[cluster] == text(call.inputs["cluster"]["kubeconfig"]))
    thing = world.thing(name) or {"owner": call.mark, "token": identity()}
    wanted = dict(thing, on="cluster/" + here, clusters=clusters, knows=sorted(call.objects), seed=bool(call.secrets.get("seed")))
    if wanted != world.thing(name):
        world.effect("member", name, wanted)
    world.secret("token", thing["token"])
    return world.result()


def read(call):
    world, name = open_world(call)
    thing = world.thing(name)
    if thing is None:
        return world.answer("absent")
    return world.answer("present" if thing["owner"] == call.mark else "foreign")


def remove(call):
    world, name = open_world(call)
    if world.thing(name):
        world.effect("no member", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.member(call)
