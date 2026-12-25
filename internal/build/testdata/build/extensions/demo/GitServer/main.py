"""A Git server of the made-up product. The test answers for it with real repositories."""

import os
import shutil
import time

from bootwright.call import Failure
from lib.world import World, identity


def validate(call):
    pass


def open_world(call):
    if call.object["kind"] == "GitServer":
        return World(call), "git/" + call.object["metadata"]["name"], None
    return World(call), "git/" + call.spec["serverRef"], "project/" + call.spec["project"]


def saved(call, name):
    if name not in call.record:
        return None
    with open(call.record[name], encoding="utf-8") as stream:
        return stream.read()


def last_day():
    return time.strftime("%Y-%m-%d", time.gmtime(time.time() + 300 * 86400))


def read(call):
    world, server, project = open_world(call)
    thing = world.thing(project or server)
    if thing is None:
        return world.answer("absent")
    if thing["owner"] != call.mark:
        return world.answer("foreign")
    if project:  # the login of the engines must work
        return world.answer("present" if thing["reader"] and saved(call, "readCredentials") == thing["reader"] else "partial")
    return world.answer("present" if thing["writer"] and thing["group"] == call.spec["namespace"] else "partial")


def create(call):
    world, server, _ = open_world(call)
    with open(call.inputs["cluster"]["kubeconfig"], encoding="utf-8") as stream:
        if stream.read() != world.about["kubeconfigs"][call.inputs["cluster"]["name"]]:
            raise Failure("clusters.login", "This is another login.")
    call.tool("demo-client")
    if call.inputs["namespace"] != "forge-system":
        raise Failure("demo.failed", "Its add-on gives another namespace.")
    if "temporaryCredentials" not in call.record:
        world.secret("temporaryCredentials", identity())
    thing = world.thing(server) or {"owner": call.mark, "group": None, "writer": None, "on": "cluster/" + call.inputs["cluster"]["name"]}
    if thing["group"] != call.spec["namespace"]:
        thing["group"] = call.spec["namespace"]
        world.effect("group", server, thing)
    name = call.spec["managementTokenRef"]
    if name in call.secrets and "writeCredentials" not in call.record:  # an operator gave one
        token = call.secret(name)
    else:
        token = thing["writer"] or identity()
        world.secret("writeCredentials", token)
    if not thing["writer"]:
        world.effect("login", server, dict(thing, writer=token))
    return world.result(expires=last_day())


def project(call):
    world, server, name = open_world(call)
    if call.secret(call.objects["GitServer/" + call.spec["serverRef"]]["spec"]["managementTokenRef"]) != world.thing(server)["writer"]:
        raise Failure("demo.failed", "This is another login.")
    if call.spec["project"].split("/")[0] != world.thing(server)["group"]:
        raise Failure("demo.failed", "The server has no such group.")
    thing = world.thing(name)
    if thing is None:
        shutil.copytree(world.path("empty.git"), world.path("git") + "/" + call.spec["project"] + ".git", dirs_exist_ok=True)
        thing = {"owner": call.mark, "reader": None, "on": "cluster/hub"}
        world.effect("project", name, thing)
    if not thing["reader"] or saved(call, "readCredentials") != thing["reader"]:  # else the one that is kept still works
        token = identity()
        world.secret("readCredentials", token)
        world.effect("login", name, dict(thing, reader=token))
    return world.result(expires=last_day(), url="%s/%s.git" % (call.objects["GitServer/" + call.spec["serverRef"]]["spec"]["url"], call.spec["project"]))


def remove(call):
    world, server, name = open_world(call)
    thing = world.thing(name or server)
    login, now = ("readCredentials", "reader") if name else ("writeCredentials", "writer")
    if thing and thing[now] and saved(call, login) not in (None, thing[now]):  # it is revoked now, so it must be ours (SECRETS-111)
        world.broken("`%s` is not what it gave" % login)
    if thing and name:
        world.effect("no login", name, dict(thing, reader=None))
    elif thing:
        world.effect("no server", server, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.git(call)
