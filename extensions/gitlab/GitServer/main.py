"""GitLab as the Git server of the platform (`specs/extensions/gitlab/gitlab.md`).

`create` runs for a `GitServer`, `project` for a `GitRepository`. GitLab shows a token only once, so each one is given to
the core before the next request. What an interrupted call left is found by its mark, or by its name and revoked.
"""

import datetime
import json
import secrets
import urllib.parse

from bootwright import http, kube, wait
from bootwright.call import Failure, NoAnswer

from lib import contents
from lib.byhand import runbook  # noqa: F401
from lib.contents import MAINTAINER, READER, SCOPES, SCRIPT, USER

TOOLBOX_LIMIT = 600
START_LIMIT = 900  # seconds until a new server must answer
TRIES = 3  # for requests that change nothing, or do the same again
QUICK = 5  # seconds for each request that revokes: a call that ends has only 30


def validate(call):
    if call.object["kind"] == "GitServer":
        if not call.spec.get("managed", True):
            return
        url = urllib.parse.urlsplit(call.spec["url"])
        if url.path or url.query or url.fragment:
            call.finding("spec.url", "only the name of the server and a port are possible: GitLab has its own path for each "
                         "project", "gitlab.invalid")
        binding = call.objects.get("AddonBinding/" + call.spec["addonBindingRef"], {"spec": {}})["spec"]
        for given in [binding] + binding.get("overrides", []):
            host = given.get("inputs", {}).get("values", {}).get("host")
            if host and host != url.hostname:
                call.finding("spec.url", "the binding `%s` installs the server as `%s`" % (call.spec["addonBindingRef"], host),
                             "gitlab.invalid")
        return
    server = _server(call)
    if server.get("managed", True):
        namespace, _, name = call.spec["project"].partition("/")
        if namespace != server["namespace"] or not name or "/" in name:
            call.finding("spec.project", "it must be `%s/<name>`: this server has all projects in one group" % server["namespace"],
                         "gitlab.invalid")


def create(call):
    server = call.spec
    call.step("Waiting for GitLab")
    wait.until(call, "GitLab answers", lambda: _api(call).get("version", expect=(200, 401)), limit=START_LIMIT,
               passes=(http.Unreachable, http.Status), code="build.failed")
    token = _stored(call)
    if token is None:
        token = _first_token(call)
    else:
        _end_an_old_first_token(call)
    api = _api(call, token)
    login = _login(api)
    if login is None or _missing(login):
        raise Failure("gitlab.token", "GitLab refuses the token in the Secret `%s`, or it lacks a scope. It needs %s." % (
            server["managementTokenRef"], " and ".join("`%s`" % one for one in SCOPES)))
    call.step("Makes the group")
    _own(call, api, "groups", server["namespace"], contents.group(call.mark, server["namespace"]))
    return {"expires": login["expires_at"]} if login.get("expires_at") else {}


def project(call):
    server, path, branch = _server(call), call.spec["project"], call.spec["branch"]
    token = _stored(call)
    if token is None:
        raise Failure("gitlab.token", "The Secret `%s` has no token." % server["managementTokenRef"])
    api = _api(call, token)
    group = api.get("groups/%s?with_projects=false" % _quoted(server["namespace"]), tries=TRIES).json()
    call.step("Makes the project")
    found = _own(call, api, "projects", path, contents.project(call.mark, path.partition("/")[2], group["id"]))
    base = "projects/%d" % found["id"]
    call.step("Protects the branch")
    rules = [one for one in _all(api, base + "/protected_branches") if _covers(one["name"], branch)]
    for one in rules:
        # The most generous rule counts. So one with another name must not cover the branch either.
        if not _strict(one):
            api.request("DELETE", "%s/protected_branches/%s" % (base, _quoted(one["name"])), expect=(204, 404))
    if not any(one["name"] == branch and _strict(one) for one in rules):
        api.post(base + "/protected_branches", json=contents.rule(branch))
    _read_login(call, api, base)
    return {"url": _address(call)}


def read(call):
    token = _stored(call)
    if call.object["kind"] == "GitServer":
        return _read_server(call, token)
    if token is None:
        raise NoAnswer("Without the token in the Secret `%s` nobody can look at `%s`." % (
            _server(call)["managementTokenRef"], call.spec["project"]))
    api = _api(call, token)
    found = _look(api, "projects", call.spec["project"])
    if found is None:
        # Only a token that sees the group may say that the project does not exist (GITLAB-32).
        api.get("groups/%s?with_projects=false" % _quoted(_server(call)["namespace"]), tries=TRIES)
        return call.answer("absent")
    if not _ours(call, found, call.spec["project"]):
        return call.answer("foreign", "The project `%s` does not belong to %s." % (call.spec["project"], call.unit))
    branch, reader, problems = call.spec["branch"], _saved(call, "readCredentials"), []
    rules = [one for one in _all(api, "projects/%d/protected_branches" % found["id"]) if _covers(one["name"], branch)]
    if found["visibility"] != "private":
        problems.append("it is not private")
    if not any(one["name"] == branch for one in rules) or not all(map(_strict, rules)):
        problems.append("its branch `%s` is not protected as declared" % branch)
    if reader is None or not _reads(call, reader):
        problems.append("no read login works")
    if problems:
        return call.answer("partial", "The project `%s` is not complete: %s." % (call.spec["project"], ", ".join(problems)))
    return call.answer("present")


def _read_server(call, token):
    if token is None:
        return call.answer("absent")
    api, group = _api(call, token), call.spec["namespace"]
    answer = api.get("personal_access_tokens/self", expect=(200, 401), tries=TRIES)
    if answer.status == 401:
        if "revoked" in answer.text:
            return call.answer("absent")  # `remove` did it.
        raise http.LoginRefused("GitLab refuses the token in the Secret `%s`." % call.spec["managementTokenRef"], answer)
    found = _look(api, "groups", group)
    if found is None:
        # An operator can give a token before the first `apply`. Then nothing is there yet.
        return call.answer("absent")
    if not _ours(call, found, group):
        return call.answer("foreign", "The group `%s` does not belong to %s." % (group, call.unit))
    missing = _missing(answer.json())
    if missing or found["visibility"] != "private":
        return call.answer("partial", "The token lacks the scope `%s`." % missing[0] if missing else
                           "The group `%s` is not private." % group)
    return call.answer("present")


def remove(call):
    if call.object["kind"] == "GitServer":
        _end_an_old_first_token(call)
        _revoke_ours(call)
        call.note("In GitLab, the group `%s` with its projects and the user `%s` stay%s." % (
            call.spec["namespace"], USER, "" if _saved(call, "writeCredentials") else ", and the token that you gave"))
        return
    token = _stored(call)
    if token is None:
        raise NoAnswer("Without the token in the Secret `%s` the read login of `%s` cannot be revoked." % (
            _server(call)["managementTokenRef"], call.spec["project"]))
    api = _api(call, token)
    found = _look(api, "projects", call.spec["project"])
    if found is None:
        api.get("groups/%s?with_projects=false" % _quoted(_server(call)["namespace"]), tries=TRIES)
        return
    if not _ours(call, found, call.spec["project"]):
        raise _foreign(call, "The project `%s`" % call.spec["project"])
    _revoke(api, "projects/%d/deploy_tokens" % found["id"], READER)
    value = _saved(call, "readCredentials")
    if value and _reads(call, value):
        # The record goes with the login, because the project stays (DESTROY-85).
        raise Failure("build.failed", "GitLab still accepts the read login of `%s` that was revoked." % call.spec["project"])
    call.note("In GitLab, the project `%s` stays." % call.spec["project"])


# The first token

def _first_token(call):
    """Makes the user of Bootwright and its token, with a token of `root` that lives only for this. It is revoked in any
    case, also when the core stops the call (GITLAB-25)."""
    value = _saved(call, "temporaryCredentials")
    api = _api(call, value) if value else None
    failure = None
    try:
        if not api or _login(api) is None:
            value = secrets.token_urlsafe(15)  # The document of the vendor asks for exactly 20 characters.
            call.output_secret("temporaryCredentials", value)
            api = _api(call, value)
            _run_script(call, value)
        login = _login(api)
        if login is None:
            raise Failure("gitlab.toolbox", "The script in the Toolbox ended well, but GitLab refuses the token that it made.")
        # A script that ran on after its call had ended may have made another one.
        _revoke(api, "personal_access_tokens", contents.first_token(call.mark)["name"], user=login["user_id"], but=login["id"])
        return _lasting_token(call, api)
    except BaseException as error:
        failure = error
        raise
    finally:
        problem = api and _revoke_self(api)
        if problem:
            problem = "The first token of `root` could not be revoked, and it ends the next day. " + problem
            call.step(problem)
            if failure is None:
                raise NoAnswer(problem)
            if isinstance(failure, Failure):
                failure.message += " " + problem


def _end_an_old_first_token(call):
    """An interrupted call can have left one, while the lasting token is stored already."""
    value = _saved(call, "temporaryCredentials")
    problem = value and _revoke_self(_api(call, value))
    if problem:
        raise NoAnswer("The first token of `root` could not be revoked, and it ends the next day. " + problem)


def _run_script(call, value):
    call.step("Makes the first token in the Toolbox")
    namespace = call.inputs.get("namespace")
    if not call.inputs.get("cluster") or not namespace:
        raise Failure("gitlab.toolbox", "The cluster of this server is not in the input, so nothing reaches its Toolbox.")
    cluster = kube.Cluster(call, call.inputs["cluster"]["kubeconfig"])
    pods = [one["metadata"]["name"] for one in cluster.list("v1", "Pod", namespace, {"app": "toolbox"})
            if not one["metadata"].get("deletionTimestamp")
            and any(found["name"] == "toolbox" and found["ready"] for found in kube.field(one, "status.containerStatuses") or [])]
    if not pods:
        raise Failure("gitlab.toolbox", "No pod with the label `app=toolbox` is ready in `%s`." % namespace)
    try:
        cluster.command(["exec", "-i", "-n", namespace, pods[0], "-c", "toolbox", "--", "gitlab-rails", "runner", SCRIPT],
                        input=json.dumps(dict(contents.first_token(call.mark), value=value)), timeout=TOOLBOX_LIMIT)
    except Failure as error:
        # The end of a call does not end the script. So a token can come after `_revoke_self` has looked.
        raise Failure("gitlab.toolbox", "The script for the first token failed in the pod `%s` of `%s`. If it still runs there, it "
                      "can make a token of `root` that ends the next day, or that the next `apply` revokes." % (pods[0], namespace),
                      error.message + "\n" + error.detail) from None


def _lasting_token(call, root):
    """The user and the token of Bootwright, made as `root` (GITLAB-26, GITLAB-27)."""
    call.step("Makes the user and the token of Bootwright")
    host = urllib.parse.urlsplit(call.spec["url"]).hostname
    found = root.get("users?username=" + USER, tries=TRIES).json()
    if found:
        user = found[0]
        if not _marked(call, user.get("note")) or user.get("is_admin"):
            raise _foreign(call, "The user `%s`" % USER)
    else:
        user = root.post("users", json=contents.user(call.mark, host)).json()
    _revoke(root, "personal_access_tokens", USER, user=user["id"])
    end = datetime.datetime.now(datetime.timezone.utc).date() + datetime.timedelta(days=365)
    made = root.post("users/%d/personal_access_tokens" % user["id"], json={
        "name": USER, "scopes": SCOPES, "expires_at": end.isoformat()}).json()
    call.output_secret("writeCredentials", made["token"])
    return made["token"]


# Tokens

def _login(api):
    """What GitLab says about the token of this client, or `None` when it refuses it."""
    answer = api.get("personal_access_tokens/self", expect=(200, 401), tries=TRIES)
    return answer.json() if answer.status == 200 else None


def _missing(login):
    return [one for one in SCOPES if one not in login["scopes"]]


def _revoke(api, path, name, user=None, but=None):
    """Revokes every active token of this name by its id. The core has the value of none of them."""
    for one in _all(api, path, "" if user is None else "user_id=%d&state=active" % user):
        if one["name"] == name and one["id"] != but and not one.get("revoked"):
            api.request("DELETE", "%s/%d" % (path, one["id"]), expect=(204, 404), tries=TRIES)


def _revoke_self(api):
    """Revokes the token of this client and sees that it is refused. It gives a text when that did not work: it runs
    also at the end of a call that fails."""
    try:
        # After an answer that was lost, the second try is refused: then it is done.
        api.request("DELETE", "personal_access_tokens/self", expect=(204, 401), timeout=QUICK, tries=TRIES)
        if api.get("personal_access_tokens/self", expect=(200, 401), timeout=QUICK, tries=TRIES).status == 401:
            return None
        return "GitLab still accepts it."
    except Failure as error:
        return error.message


def _revoke_ours(call):
    """Revokes every token that Bootwright made for its user, but not one that the operator gave (GITLAB-33). Only a
    token of the same user sees them."""
    made, secret = _saved(call, "writeCredentials"), call.spec["managementTokenRef"]
    token = made or _stored(call)
    if token is None:
        return
    api = _api(call, token)
    login = _login(api)
    if login is None:
        if made:
            return  # An earlier `remove` revoked the others first, and then this one.
        raise NoAnswer("GitLab refuses the token in the Secret `%s`. So nobody sees whether one that Bootwright made is left." % secret)
    users = api.get("users?username=" + USER, tries=TRIES).json()
    if made or users and users[0]["id"] == login["user_id"]:
        _revoke(api, "personal_access_tokens", USER, user=login["user_id"], but=login["id"])
    elif users:
        raise NoAnswer("The token in the Secret `%s` is not one of the user `%s`. So nobody sees whether one that Bootwright "
                       "made for this user is left. Put a token of this user there, then run the command again." % (secret, USER))
    problem = made and _revoke_self(api)
    if problem:
        raise NoAnswer("The token of Bootwright could not be revoked. " + problem)


def _read_login(call, api, base):
    """The login of the engines (GITLAB-31). One that works stays: clusters can use it already."""
    value = _saved(call, "readCredentials")
    if value and _reads(call, value):
        return
    call.step("Makes the read login")
    _revoke(api, base + "/deploy_tokens", READER)
    value = api.post(base + "/deploy_tokens", json=contents.read_login()).json()["token"]
    call.output_secret("readCredentials", value)
    if not _reads(call, value):
        raise Failure("build.failed", "GitLab refuses the new read login of `%s`." % call.spec["project"])


def _reads(call, value):
    """Whether Git reads the repository with this login. The first request of `git fetch` shows it."""
    client = http.Client(_address(call), ca=_authority(call), user="git", password=value)
    return client.get("info/refs?service=git-upload-pack", expect=(200, 401, 403, 404), tries=TRIES).status == 200


# Groups and projects

def _own(call, api, kind, path, content):
    """The group or project at a path, private and with our mark (GITLAB-28, GITLAB-29)."""
    what = "The %s `%s`" % (kind[:-1], path)
    found = _look(api, kind, path)
    if found is None:
        try:
            return api.post(kind, json=content).json()
        except http.Status as error:
            # Somebody else has it, and this token does not see it.
            if error.status in (400, 409) and "taken" in error.answer.text:
                raise _foreign(call, what) from None
            raise
    if not _ours(call, found, path):
        raise _foreign(call, what)
    if found["visibility"] != "private":
        api.request("PUT", "%s/%d" % (kind, found["id"]), json={"visibility": "private"})
    return found


def _look(api, kind, path):
    answer = api.get("%s/%s%s" % (kind, _quoted(path), "?with_projects=false" if kind == "groups" else ""),
                     expect=(200, 404), tries=TRIES)
    return answer.json() if answer.status == 200 else None


def _ours(call, found, path):
    # GitLab also answers for the former path of something that was moved.
    return found.get("path_with_namespace", found.get("full_path")) == path and _marked(call, found.get("description"))


def _marked(call, text):
    return call.mark in (text or "").split()


def _foreign(call, what):
    return Failure("safety.foreign", "%s is there already and does not belong to %s." % (what, call.unit))


def _covers(name, branch):
    """Whether a rule covers a branch. Its name can hold `*`, and nothing else is special."""
    first, *rest = name.split("*")
    if not rest:
        return name == branch
    if not branch.startswith(first):
        return False
    place = len(first)
    for part in rest[:-1]:
        place = branch.find(part, place)
        if place < 0:
            return False
        place += len(part)
    return branch.endswith(rest[-1]) and len(branch) - len(rest[-1]) >= place


def _strict(rule):
    """Whether only maintainers push and merge, and nobody by force (GITLAB-30)."""
    return not rule.get("allow_force_push") and all(
        [one["access_level"] for one in rule[name]] == [MAINTAINER]
        and not any(rule[name][0].get(who) for who in ("user_id", "group_id", "deploy_key_id"))
        for name in ("push_access_levels", "merge_access_levels"))


# The server

def _server(call):
    if call.object["kind"] == "GitServer":
        return call.spec
    return call.objects["GitServer/" + call.spec["serverRef"]]["spec"]


def _authority(call):
    name = _server(call).get("trustBundleRef")
    return call.secret(name) if name else None


def _api(call, token=None):
    return http.Client(_server(call)["url"] + "/api/v4", ca=_authority(call), token=token)


def _address(call):
    return "%s/%s.git" % (_server(call)["url"], call.spec["project"])


def _stored(call):
    """The value of the Secret in `managementTokenRef`, or `None`."""
    name = _server(call)["managementTokenRef"]
    return call.secret(name) if call.secrets.get(name) else None


def _saved(call, name):
    """The value of a secret output of an earlier call, or `None`."""
    if not call.record.get(name):
        return None
    with open(call.record[name], encoding="utf-8", newline="") as stream:
        return stream.read()


def _all(api, path, query=""):
    """Every item of a list. GitLab gives at most 100 in one answer."""
    found, page = [], 1
    while True:
        items = api.get("%s?%s&per_page=100&page=%d" % (path, query, page), tries=TRIES).json()
        found += items
        if len(items) < 100:
            return found
        page += 1


def _quoted(path):
    return urllib.parse.quote(path, safe="")
