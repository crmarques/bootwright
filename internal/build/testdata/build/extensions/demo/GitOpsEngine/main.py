"""An engine of the made-up product. It knows its applications, and whether each one works by itself."""

import subprocess

from bootwright.call import Failure
from lib.world import World, load


def validate(call):
    for name in call.objects:
        taken = "AddonBinding/root-" + name.partition("/")[2]
        if name.startswith("ClusterGroup/") and taken in call.objects:
            call.finding("metadata.name", "The root of a group has this name.", "demo.invalid", taken)


def open_world(call):
    world, cluster = World(call), call.inputs["cluster"]
    if "kubeconfig" in cluster:
        with open(cluster["kubeconfig"], encoding="utf-8") as stream:
            if stream.read() != world.about["kubeconfigs"][cluster["name"]]:
                raise Failure("clusters.login", "This is another login.")
        call.tool("demo-client")
    if call.inputs["namespace"] != "engine-system":
        raise Failure("engine.not-ready", "Its add-on gives another namespace.")
    return world, "engine/" + cluster["name"]


def folder(world, call, repository):
    project = next(one for one in call.inputs["repositories"] if one["name"] == repository)
    with open(project["login"]["password"], encoding="utf-8") as stream:
        login = stream.read()
    path = project["url"].split("/", 3)[3]
    made = world.thing("project/" + path[:-len(".git")])  # None for one that was there before
    if not login or not project["login"]["username"] or made and made["reader"] != login:
        raise Failure("engine.not-ready", "This login does not read %s." % repository)
    return world.path("git") + "/" + path


def source(call, one):
    """The folder and the repository of an application. One without a run says both only in its file (ENGINE-78)."""
    if "path" in one:
        return one["path"], one["repository"]
    return one["file"].get("path"), next((git["name"] for git in call.inputs["repositories"] if git["url"] == one["file"].get("url")), None)


def engine_file(call, one):
    return "clusters/%s/%s.yaml" % (one.get("group", call.inputs["cluster"]["name"]), one["name"])


def groups(call):
    """The groups whose root is here, each with its mark (GROUPS-9). One that something else places has none (GROUPS-13)."""
    found = {one["name"]: None if one.get("placed") else one["mark"] for one in [call.inputs.get("group")] if one}
    if any(one["group"] not in found for one in call.inputs["applications"] if "group" in one):
        raise Failure("engine.not-ready", "The call does not name the group of an application.")
    return found


def placed(world, call):
    """The root that something else placed here, or None."""
    return next((world.thing("root/%s on %s" % (group, call.inputs["cluster"]["name"])) for group in groups(call)), None)


def render(call):
    urls = {git["name"]: git["url"] for git in call.inputs["repositories"]}
    files = {engine_file(call, one): "path: %s\nurl: %s\n" % (one["path"], urls[one["repository"]]) for one in call.inputs["applications"]}
    if None in groups(call).values():  # whatever places the group has to take its applications away with the root
        files = {name: text + "goes: with the root\n" * name.startswith("clusters/%s/" % call.inputs["group"]["name"]) for name, text in files.items()}
    if call.context.startswith("$"):  # the files of a runbook, which has no world
        return {"files": files}
    return open_world(call)[0].result(files=files)


def create(call):
    world, name = open_world(call)
    thing, ours = world.thing(name), any(groups(call).values())
    if ours and placed(world, call):
        raise Failure("safety.foreign", "The root of the group does not have our mark.")
    if thing is None:
        thing = {"owner": call.mark, "applications": {}, "repositories": [], "on": "cluster/" + call.inputs["cluster"]["name"]}
        world.effect("engine", name, thing)
    for one in call.inputs["applications"]:
        if one["name"] not in thing["applications"]:
            path, repository = source(call, one)
            thing["applications"][one["name"]] = {"path": path, "repository": repository, "automatic": False}
            if "group" in one:
                thing["applications"][one["name"]]["group"] = one["group"]
    if ours:
        thing["groups"] = groups(call)
    thing["repositories"] = sorted(set(thing["repositories"]) | {one["name"] for one in call.inputs["repositories"]})
    # A test looks whether each login that the engine has still works.
    logins = world.path("logins-" + call.inputs["cluster"]["name"])
    kept = load(logins) or {}
    for one in call.inputs["repositories"]:
        folder(world, call, one["name"])
        with open(one["login"]["password"], encoding="utf-8") as stream:
            kept[one["name"]] = stream.read()
    world.whole(logins, kept)
    world.effect("applications", name, thing)
    return world.result()


def compare(call):
    world, _ = open_world(call)
    differences = []
    for one in call.inputs["repositories"]:
        last = subprocess.run(["git", "-C", folder(world, call, one["name"]), "rev-parse", "main"], capture_output=True, text=True, check=False)
        # Else what people pushed since would be applied unseen (ENGINE-66). The engine of another cluster can push its own files now.
        if not one["engine"] and last.stdout.strip() != call.inputs["commits"][one["name"]]:
            world.broken("it compares %s at an old commit" % one["name"])
    for one in call.inputs["applications"]:
        path, repository = source(call, one)
        if repository not in call.inputs["commits"]:
            differences.append({"application": one["name"], "message": "its repository is not declared"})
            continue
        found = subprocess.run(["git", "-C", folder(world, call, repository), "ls-tree", "-r", "--name-only", call.inputs["commits"][repository], path],
                               capture_output=True, text=True, check=False)
        if not found.stdout:
            differences.append({"application": one["name"], "message": "the commit has no such folder", "path": path})
    return world.result(differences=differences)


def activate(call):
    world, name = open_world(call)
    thing, engine = world.thing(name), next(one["name"] for one in call.inputs["repositories"] if one["engine"])
    if None in groups(call).values() and placed(world, call) is None:
        raise Failure("engine.not-ready", "The root of the group does not come.")
    for one in call.inputs["applications"]:
        file = engine_file(call, one)
        subprocess.run(["git", "-C", folder(world, call, engine), "cat-file", "-e", call.inputs["commits"][engine] + ":" + file], check=True)
        thing["applications"][one["name"]]["automatic"] = True
    world.effect("activate", name, thing)
    return world.result()


def read(call):
    world, name = open_world(call)
    thing = world.thing(name)
    if thing is None and None in groups(call).values() and placed(world, call):  # what places it was faster than the engine
        thing = {"owner": call.mark, "applications": {}}
    if thing is None:
        return world.answer("absent", commits={})
    if thing["owner"] != call.mark:
        return world.answer("foreign", commits={})
    found = {"commits": {}}
    if groups(call):
        root, ours = placed(world, call), any(groups(call).values())
        if ours and root:
            return world.answer("foreign", "The root of the group does not have our mark.", **found)
        there = thing.get("groups") == groups(call) if ours else root is not None
        found["group"] = ["root"] * there + sorted(one for one in thing["applications"] if "group" in thing["applications"][one])
        if root and root.get("leaves"):
            found["leaving"] = ["root"]
        if not there:
            return world.answer("partial", "It does not have the root of the group.", **found)
    for one in call.inputs["applications"]:
        known = thing["applications"].get(one["name"], {})
        if not known.get("automatic"):
            return world.answer("partial", **found)
        for wanted in one.get("objects", []) if "applied" in known else []:  # a test says what the engine applied
            if wanted["metadata"]["name"] not in known["applied"]:
                return world.answer("partial", "The engine did not apply %s for %s." % (wanted["metadata"]["name"], one["name"]), **found)
    return world.answer("present", **found)


def remove(call):
    world, name = open_world(call)
    if None in groups(call).values():
        world.broken("it would take away what something else places")
    if set((world.thing(name) or {}).get("groups") or {}) - set(groups(call)):
        world.broken("it leaves the root of a group")
    if world.thing(name):
        world.effect("no engine", name, None)
    return world.result()


def runbook(call):
    from lib import byhand  # not at the top: every other call would read it too
    return byhand.engine(call)
