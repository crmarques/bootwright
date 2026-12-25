"""A small GitLab: users, tokens, one level of groups, projects, protected branches and deploy tokens, as its API shows
them. It also plays the cluster on which it runs, with the Toolbox pod."""

import base64
import copy
import datetime
import json
import pathlib
import re
import socket
import sys
import threading
import urllib.parse

HERE = pathlib.Path(__file__).resolve().parent
RUNTIME = HERE.parent.parent.parent / "runtime"
sys.path[:0] = [str(HERE.parent), str(RUNTIME), str(RUNTIME / "tests")]

from bootwright.run import Result  # noqa: E402
from support import Server  # noqa: E402


class Cut(BaseException):
    """The power of the controller goes away: nothing of the call runs any more, no clean-up either."""


class GitLab:
    def __init__(self, key, cert):
        self.count, self.log = 0, []
        self.users = [{"id": 1, "username": "root", "is_admin": True, "note": None}]
        self.tokens, self.groups, self.projects = [], [], []
        # After this number of changes, `end` is raised in the call. `None`: never.
        self.changes, self.cut_after, self.end, self.dead = 0, None, None, False
        self.pods, self.script_works = [self.pod("toolbox-1", True)], True
        # Pairs of a start of `METHOD path` and an answer instead of the real one; `None` as answer: the connection breaks.
        self.broken, self.lost = [], []
        # The number of the change after which the connection breaks.
        self.lost_at = None
        self.argv, self.before_script = [], lambda value: None
        # A request that waits before it is answered: `(method, path)`, and the events that say so and let it go on.
        self.slow, self.reached, self.go = None, threading.Event(), threading.Event()
        self.server = Server(self.answer, key, cert)
        self.url = self.server.url

    def number(self):
        self.count += 1
        return self.count + 100

    @staticmethod
    def pod(name, ready, container="toolbox", **metadata):
        return {"metadata": dict(metadata, name=name), "status": {"containerStatuses": [{"name": container, "ready": ready}]}}

    def token(self, value, user, name, scopes, expires=None):
        one = {"id": self.number(), "name": name, "user_id": user, "scopes": scopes, "expires_at": expires, "revoked": False,
               "active": True, "token": value}
        self.tokens.append(one)
        return one

    def active(self, user=None, name=None):
        return [one for one in self.tokens if one["active"] and user in (None, one["user_id"]) and name in (None, one["name"])]

    def changed(self):
        self.changes += 1

    # The cluster

    def client(self, argv, input=None, **_):
        """Stands for `oc`."""
        if self.dead:
            raise Cut()
        self.argv.append(argv)
        words = argv[3:]
        if words == ["--namespace", "gitlab-system", "get", "pods", "--selector", "app=toolbox", "--output", "json"]:
            return Result(0, json.dumps({"items": self.pods}), "")
        if words[:2] == ["get", "--raw"]:
            if words[2] == "/api/v1":
                return Result(0, json.dumps({"kind": "APIResourceList", "resources": [
                    {"name": "pods", "kind": "Pod", "namespaced": True}]}), "")
            assert words[2] == "/api/v1/namespaces/gitlab-system/pods?labelSelector=app%3Dtoolbox", words
            return Result(0, json.dumps({"kind": "PodList", "items": self.pods}), "")
        assert words[:-1] in ([*start, "--", "gitlab-rails", "runner"] for start in (
            ["exec", "-i", "-n", "gitlab-system", "toolbox-1", "-c", "toolbox"],
            ["--namespace", "gitlab-system", "exec", "-i", "toolbox-1", "--container", "toolbox"])), words
        if not self.script_works:
            return Result(1, "", "The script failed: NoMethodError\ncommand terminated with exit code 1")
        given = json.loads(input)
        assert len(given["value"]) == 20
        self.before_script(given["value"])
        if not any(one["token"] == given["value"] for one in self.tokens):
            tomorrow = datetime.date.today() + datetime.timedelta(days=1)
            self.token(given["value"], 1, given["name"], ["api", "admin_mode"], tomorrow.isoformat())
        self.changed()
        self.after()
        return Result(0, "", "")

    def after(self):
        """Ends the call after a change, in the thread of the call."""
        if self.cut_after is not None and self.changes >= self.cut_after:
            self.cut_after = None
            self.dead = self.end is Cut
            raise self.end()

    # The API

    def answer(self, handler, method, path, body):
        # Else each answer waits 40 ms, because its head and its body are two writes.
        handler.connection.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
        path, _, query = path.partition("?")
        if path == "/oc":  # From the program that stands for `oc` when the call is a real process.
            before, done = self.changes, self.client(**json.loads(body))
            if before < self.changes == self.lost_at:
                return None
            return 200, {"X-Code": str(done.code)}, (done.out or done.err).encode()
        self.log.append((method, path))
        if (method, path) == self.slow:
            self.slow = None
            self.reached.set()
            self.go.wait(20)
        for number, (start, answer) in enumerate(self.broken):
            if (method + " " + path).startswith(start):
                del self.broken[number]
                return answer
        status, found = self.git(handler, path) if ".git/" in path else self.api(
            handler, method, path[len("/api/v4/"):], dict(urllib.parse.parse_qsl(query)), json.loads(body) if body else {})
        if method != "GET" and status < 400:
            self.changed()
            if self.changes == self.lost_at:
                return None
            if self.lost and self.lost[0] == (method, path):
                self.lost.pop(0)
                return None
        return status, {"Content-Type": "application/json"}, b"" if status == 204 else json.dumps(found).encode()

    def git(self, handler, path):
        login = base64.b64decode(handler.headers.get("Authorization", "Basic ").split()[1]).decode()
        for one in self.projects:
            if path == "/%s.git/info/refs" % one["path_with_namespace"]:
                good = any(login == "%s:%s" % (found["username"], found["token"]) for found in one["deploy_tokens"])
                return (200 if good else 401), {}
        return 401, {}

    def api(self, handler, method, path, query, body):
        value = handler.headers.get("Authorization", "").partition("Bearer ")[2]
        me = next((one for one in self.tokens if one["token"] == value and value), None)
        if me is None:
            return 401, {"message": "401 Unauthorized"}
        if not me["active"]:
            return 401, {"error": "invalid_token", "error_description": "Token was revoked. You have to re-authorize from the user."}
        admin = "admin_mode" in me["scopes"]
        parts = [urllib.parse.unquote(part) for part in path.split("/")]
        if parts[0] == "personal_access_tokens":
            return self.personal(method, parts, query, me, admin)
        if parts[0] == "users" and (admin or method == "GET"):
            status, found = self.user(method, parts, query, body)
            # Only an administrator sees the note.
            return status, found if admin else [{"id": one["id"], "username": one["username"]} for one in found]
        if parts[0] in ("groups", "projects"):
            return self.tree(method, parts, body, me, query)
        return 403, {"message": "403 Forbidden"}

    @staticmethod
    def shown(one):
        return {name: value for name, value in one.items() if name != "token"}

    def personal(self, method, parts, query, me, admin):
        if method == "GET" and len(parts) == 1:
            if not admin and query["user_id"] != str(me["user_id"]):
                return 401, {"message": "401 Unauthorized"}
            return 200, [self.shown(one) for one in self.active() if str(one["user_id"]) == query["user_id"]]
        one = me if parts[1] == "self" else next((one for one in self.tokens if str(one["id"]) == parts[1]
                                                  and (admin or one["user_id"] == me["user_id"])), None)
        if one is None:
            return 404, {"message": "404 Not found"}
        if method == "DELETE":
            one.update(active=False, revoked=True)
            return 204, None
        return 200, self.shown(one)

    def user(self, method, parts, query, body):
        if method == "GET":
            return 200, [one for one in self.users if one["username"].lower() == query["username"].lower()]
        if len(parts) == 3:
            assert set(body) == {"name", "scopes", "expires_at"}
            if (datetime.date.fromisoformat(body["expires_at"]) - datetime.datetime.now(datetime.timezone.utc).date()).days > 365:
                return 400, {"message": "expiration date is too late"}
            return 201, self.token("fixture-%d-lasting" % self.number(), int(parts[1]), body["name"], body["scopes"], body["expires_at"])
        assert body["force_random_password"] and body["can_create_group"] and not body["admin"] and body["email"]
        self.users.append({"id": self.number(), "username": body["username"], "is_admin": body["admin"], "note": body["note"]})
        return 201, self.users[-1]

    def tree(self, method, parts, body, me, query):
        kind, things = parts[0], getattr(self, parts[0])
        key = "full_path" if kind == "groups" else "path_with_namespace"
        if method == "POST" and len(parts) == 1:
            path = body["path"]
            if kind == "projects":
                assert "default_branch" not in body, "only with initialize_with_readme"
                path = next(one for one in self.groups if one["id"] == body["namespace_id"])["full_path"] + "/" + path
            if any(one[key].lower() == path.lower() for one in things):
                return 400, {"message": {"path": ["has already been taken"]}}
            things.append({"id": self.number(), key: path, "visibility": body.get("visibility", "public"), "owner": me["user_id"],
                           "description": body["description"], "protected_branches": [], "deploy_tokens": []})
            return 201, things[-1]
        # A stranger does not learn that it exists. GitLab also knows the path of before a move.
        one = next((one for one in things if parts[1] in (str(one["id"]), one[key], one.get("old"))
                    and me["user_id"] in (one["owner"], one.get("member"))), None)
        if one is None:
            return 404, {"message": "404 Not Found"}
        if len(parts) == 2:
            if method == "PUT":
                one.update(body)
            return 200, {name: value for name, value in one.items() if name not in ("deploy_tokens", "protected_branches")}
        items = one[parts[2]]
        if method == "GET":
            page, size = int(query.get("page", 1)), int(query["per_page"])
            return 200, [self.shown(found) for found in items[(page - 1) * size:page * size]]
        if method == "DELETE":
            before = len(items)
            items[:] = [found for found in items if parts[3] not in (str(found.get("id")), found["name"])]
            return (204 if len(items) < before else 404), None
        if parts[2] == "protected_branches":
            if any(found["name"] == body["name"] for found in items):
                return 409, {"message": "Protected branch '%s' already exists" % body["name"]}
            items.append(rule(body["name"], body["push_access_level"], body["merge_access_level"], body["allow_force_push"]))
        else:
            assert re.fullmatch("[a-z_]+", "".join(body["scopes"])) and "expires_at" not in body
            items.append(dict(copy.deepcopy(body), id=self.number(), token="fixture-%d-reader" % self.number(), revoked=False))
        return 201, items[-1]


def rule(name, push=40, merge=40, force=False):
    return {"name": name, "allow_force_push": force, "push_access_levels": [{"access_level": push, "deploy_key_id": None}],
            "merge_access_levels": [{"access_level": merge}]}
