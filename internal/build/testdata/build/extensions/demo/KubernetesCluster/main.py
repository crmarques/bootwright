"""A cluster of the made-up product. Its API is a server of the test."""

import json
import os

from bootwright.call import Failure
from lib.world import World, identity, place


def validate(call):
    pass


def open_world(call):
    return World(call), call.object["metadata"]["name"]


def api(name):
    return "https://api.%s.example.test:6443" % name


def media(call):
    world, name = open_world(call)
    machines = {one["machine"]: place(call.objects["Machine/" + one["machine"]]) for one in call.inputs["members"]}
    for one in call.inputs["members"]:
        if world.thing(machines[one["machine"]])["macAddresses"] != one["macAddresses"]:
            raise Failure("safety.identity", "The inputs name another machine.")
    folder, private = call.inputs["folder"], name + ".ign"
    with open(os.path.join(folder, private), "w", encoding="utf-8") as stream:
        stream.write("private")
    first = None
    for machine in machines:
        path = os.path.join(folder, machine + ".iso")
        if first:
            os.link(first, path)
            continue
        first = path
        with open(path, "w", encoding="utf-8") as stream:
            json.dump({"name": name, "baseURL": call.inputs["baseURL"], "trustBundle": call.inputs["trustBundle"], "files": [private],
                       "members": sorted(machines.values()), "disk": {"cluster": call.mark, "id": identity()}}, stream)
    world.secret("kubeconfig", world.about["kubeconfigs"][name])
    return world.result(media=[{"machine": machine, "file": machine + ".iso", "files": [private]} for machine in machines], apiURL=api(name))


def wait(call):
    from bootwright.access_log import AccessLog
    world, name = open_world(call)
    cluster = world.thing("cluster/" + name)
    done = [one for one in AccessLog(call.inputs["accessLog"], call.inputs["path"]).poll() if one.stage == "done"]
    if cluster is None or len(done) != len(call.inputs["members"]) or os.listdir(call.inputs["folder"]):
        raise Failure("calls.medium-not-read", "The cluster is not complete.")
    world.secret("kubeconfig", world.about["kubeconfigs"][name])
    return world.result(clusterID=cluster["id"], apiURL=api(name), appsDomain="apps.%s.example.test" % name)


def create(call):
    world, name = open_world(call)
    with open(call.record["kubeconfig"], encoding="utf-8") as stream:
        if stream.read() != world.about["kubeconfigs"][name]:
            raise Failure("demo.failed", "This is not the login of the cluster.")
    cluster, labels = world.thing("cluster/" + name), call.spec.get("config", {}).get("labels")
    if cluster["labels"] != labels:
        cluster = dict(cluster, labels=labels)
        world.effect("labels", "cluster/" + name, cluster)
    if not cluster.get("closed"):  # `read` does not compare it
        world.effect("closes", "cluster/" + name, dict(cluster, closed=True))
    return world.result()


def read(call):
    world, name = open_world(call)
    if call.spec.get("managed") is False:
        login = call.secret(call.spec["kubeconfigRef"])
    elif "kubeconfig" in call.record:
        with open(call.record["kubeconfig"], encoding="utf-8") as stream:
            login = stream.read()
    else:
        return world.answer("absent")
    cluster = world.thing("cluster/" + name)
    if cluster is None or login != world.about["kubeconfigs"][name] or any(
            world.thing(member)["power"] == "off" for member in cluster["members"]):
        return world.answer("unknown")
    found = {"clusterID": cluster["id"], "apiURL": api(name), "kubernetesVersion": "v1.34.2", "appsDomain": "apps.%s.example.test" % name,
             "declared": {"KubernetesCluster.spec.version": "1.0"}}
    if cluster["owner"] not in (None, call.mark) or call.record.get("clusterID", cluster["id"]) != cluster["id"]:
        return world.answer("foreign", **found)
    labels = call.spec.get("config", {}).get("labels")
    return world.answer("present" if cluster["owner"] is None or cluster["labels"] == labels else "partial", **found)


def remove(call):
    world, name = open_world(call)
    for member in world.thing("cluster/" + name)["members"]:  # from inside. So a machine that has left the cluster stays on
        world.write(member, dict(world.thing(member), power="off"))
    world.effect("no cluster", "cluster/" + name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.kubernetes(call)
