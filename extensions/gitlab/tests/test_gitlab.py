"""The Git server of the platform against a small GitLab on this host."""

import io
import json
import os
import pathlib
import signal
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

from fake_gitlab import Cut, GitLab, rule  # noqa: E402
from support import RUNTIME, certificate  # noqa: E402

from bootwright import http, run  # noqa: E402
from bootwright.call import Failure, NoAnswer, Stopped  # noqa: E402
from bootwright.testing import FakeCall  # noqa: E402
from GitServer import main  # noqa: E402

HERE = pathlib.Path(__file__).resolve().parent
FILES = {}
SECRET = "gitlab-owner-token"
SERVER, REPOSITORY = "GitServer/platform-git", "GitRepository/platform-base"


# Stands for `oc` as a program: it hands its arguments and its input to the fake.
OC = """#!%s -I
import json, ssl, sys, urllib.request
body = json.dumps({"argv": sys.argv, "input": sys.stdin.read()}).encode()
request = urllib.request.Request("%s/oc", body)
opener = urllib.request.build_opener(
    urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=ssl._create_unverified_context()))
answer = opener.open(request)
sys.stdout.write(answer.read().decode())
sys.exit(int(answer.headers["X-Code"]))
"""


def setUpModule():
    folder = tempfile.TemporaryDirectory()
    unittest.addModuleCleanup(folder.cleanup)
    FILES["pair"] = certificate(folder.name)
    FILES["ca"] = pathlib.Path(FILES["pair"][1]).read_text()


class Case(unittest.TestCase):
    """It keeps between the calls what the core keeps: the value of the Secret, and the outputs in `keeps`."""

    def setUp(self):
        self.addCleanup(setattr, sys, "stderr", sys.stderr)
        sys.stderr = self.log = io.StringIO()
        self.gitlab = GitLab(*FILES["pair"])
        self.addCleanup(self.gitlab.server.stop)
        self.saved = {SERVER: {}, REPOSITORY: {}}
        self.said = []
        request = http.Client.request

        def requested(client, *arguments, **more):
            if self.gitlab.dead:
                raise Cut()
            answer = request(client, *arguments, **more)
            self.gitlab.after()
            return answer

        for target, name, value in ((run, "command", self.gitlab.client), (http.Client, "request", requested),
                                    (http, "pause", lambda _: None), (main, "START_LIMIT", 0.2)):
            patch = mock.patch.object(target, name, value)
            patch.start()
            self.addCleanup(patch.stop)
        self.server = {"extension": "gitlab", "managed": True, "url": self.gitlab.url, "addonBindingRef": "git-server",
                       "namespace": "platform", "managementTokenRef": SECRET, "trustBundleRef": "git-ca"}
        self.repository = {"serverRef": "platform-git", "project": "platform/base", "branch": "main"}

    def call(self, operation, unit=SERVER):
        given = {"git-ca": {"caBundle": FILES["ca"]}}
        if "writeCredentials" in self.saved[SERVER] or "operator" in self.saved:
            given[SECRET] = {"token": self.saved.get("operator") or self.saved[SERVER]["writeCredentials"]}
        call = FakeCall(operation, unit, self.server if unit == SERVER else self.repository, secrets=given, limit=60,
                        objects={SERVER: {"spec": self.server}}, tools={"oc": "oc"},
                        inputs={"cluster": {"name": "hub", "kubeconfig": "kubeconfig"}, "namespace": "gitlab-system"})
        visible = ("temporaryCredentials", "readCredentials") if operation in ("create", "project") else self.saved[unit]
        for name, value in self.saved[unit].items():
            # One that the operator replaced does not come back (SECRETS-111).
            if name in visible and not (name == "writeCredentials" and "operator" in self.saved):
                call.record[name] = os.path.join(call.private, "record-" + name)
                pathlib.Path(call.record[name]).write_text(value)
        return call

    def do(self, operation, unit=SERVER):
        self.last = call = self.call(operation, unit)
        keep = call.keep

        def kept(**outputs):
            keep(**outputs)
            self.saved[unit].update({name: pathlib.Path(path).read_text() for name, path in outputs.items()})
            self.gitlab.changed()
            self.gitlab.after()

        call.keep = kept
        try:
            return getattr(main, operation)(call)
        except Failure as error:
            self.said.append(error.message + error.detail)
            raise
        finally:
            self.said += call.steps

    def refused(self, code, operation, unit=SERVER):
        with self.assertRaises(Failure) as caught:
            self.do(operation, unit)
        self.assertEqual(code, caught.exception.code, caught.exception.message)
        return caught.exception

    def build(self):
        self.do("create")
        return self.do("project", REPOSITORY)

    def assert_nothing_leaked(self):
        text = self.log.getvalue() + "".join(self.said) + str(self.gitlab.argv)
        values = [one["token"] for one in self.gitlab.tokens] + [
            one["token"] for found in self.gitlab.projects for one in found["deploy_tokens"]]
        self.assertTrue(values)
        self.assertEqual([], [value for value in values if value in text])

    def assert_good(self):
        """One user, one group, one project, one token of each kind, and none of `root`."""
        self.assertEqual(["root", "bootwright"], [one["username"] for one in self.gitlab.users])
        self.assertEqual([], self.gitlab.active(user=1))
        self.assertEqual([self.saved[SERVER]["writeCredentials"]], [one["token"] for one in self.gitlab.active()])
        self.assertEqual([self.server["namespace"]], [one["full_path"] for one in self.gitlab.groups])
        self.assertEqual([[self.saved[REPOSITORY]["readCredentials"]]],
                         [[one["token"] for one in found["deploy_tokens"]] for found in self.gitlab.projects])
        self.assertEqual(["present", "present"], [self.do("read").name, self.do("read", REPOSITORY).name])


class Good(Case):
    # Proves: GITLAB-24, GITLAB-25, GITLAB-26, GITLAB-27, GITLAB-28, GITLAB-29, GITLAB-30, GITLAB-31, GIT-85, GIT-87
    def test_the_whole_way(self):
        self.assertEqual("absent", self.do("read").name)
        self.gitlab.before_script = lambda value: self.assertEqual(value, self.saved[SERVER].get("temporaryCredentials"))
        self.do("create")
        self.assertEqual("absent", self.do("read", REPOSITORY).name)
        self.assertEqual({"url": self.gitlab.url + "/platform/base.git"}, self.do("project", REPOSITORY))
        self.assert_good()
        user, found = self.gitlab.users[1], self.gitlab.projects[0]
        self.assertFalse(user["is_admin"])
        self.assertIn("0123456789abcdef/" + SERVER, user["note"])
        self.assertEqual(("private", "private"), (self.gitlab.groups[0]["visibility"], found["visibility"]))
        self.assertEqual([rule("main")], found["protected_branches"])
        self.assertEqual([("bootwright-read", "git", ["read_repository"])],
                         [(one["name"], one["username"], one["scopes"]) for one in found["deploy_tokens"]])
        self.assertEqual([["api", "write_repository"]], [one["scopes"] for one in self.gitlab.active()])
        self.assert_nothing_leaked()
        self.assertEqual({main.SCRIPT}, {argv[-1] for argv in self.gitlab.argv if "exec" in argv})
        # Again: nothing changes, and the login that clusters use stays.
        changes = self.gitlab.changes
        self.build()
        self.assertEqual(changes, self.gitlab.changes)

    # Proves: GITLAB-23
    def test_a_token_of_the_operator(self):
        self.saved["operator"] = "fixture-operator"
        self.assertIn("api", self.refused("gitlab.token", "create").message)
        one = self.gitlab.token("fixture-operator", 7, "mine", ["api"])
        self.refused("gitlab.token", "create")
        self.assertEqual([one], self.gitlab.tokens)
        one["scopes"].append("write_repository")
        self.assertEqual("absent", self.do("read").name)
        self.build()
        self.assertEqual(([one], []), (self.gitlab.tokens, self.gitlab.argv))
        self.assertEqual("present", self.do("read").name)
        self.do("remove", REPOSITORY)
        self.do("remove")
        self.assertTrue(one["active"])
        self.assertIn("the token that you gave", self.last.notes[-1]["message"])

    # Proves: GITLAB-21
    def test_validate(self):
        call = self.call("validate")
        call.objects["AddonBinding/git-server"] = {"spec": {"inputs": {"values": {"host": "localhost"}}, "overrides": []}}
        main.validate(call)
        self.assertEqual([], call.findings)
        call.spec["url"] += "/git"
        call.objects["AddonBinding/git-server"]["spec"]["overrides"] = [
            {"targets": ["hub"], "inputs": {"values": {"host": "other.example.com"}}}]
        main.validate(call)
        self.assertEqual([("spec.url", "gitlab.invalid")] * 2, [(one["path"], one["code"]) for one in call.findings])
        for project, wrong in (("platform/base", 0), ("base", 1), ("other/base", 1), ("platform/a/b", 1), ("platform/", 1)):
            self.repository["project"] = project
            call = self.call("validate", REPOSITORY)
            main.validate(call)
            self.assertEqual(wrong, len(call.findings), project)
        self.server["managed"] = False
        call = self.call("validate", REPOSITORY)
        main.validate(call)
        self.assertEqual([], call.findings)


class Interrupted(Case):
    # Proves: GITLAB-25, GITLAB-27, CALLS-5, SECRETS-113
    def test_a_cut_after_each_change(self):
        """The core stops the call, or the power goes away, right after the n-th change. The next try starts again."""
        for end in (Stopped, Cut):
            for number in range(1, 40):
                with self.subTest(end=end.__name__, number=number):
                    self.setUp()
                    self.gitlab.cut_after, self.gitlab.end = number, end
                    try:
                        self.build()
                        cut = False
                    except (Stopped, Cut):
                        cut = True
                    if end is Stopped:
                        # The clean-up of the same call did it.
                        self.assertEqual([], self.gitlab.active(user=1))
                    self.gitlab.dead = False
                    self.build()
                    self.assert_good()
                    self.assert_nothing_leaked()
                if not cut:
                    break
            self.assertGreater(number, 10)

    # Proves: GITLAB-27, GITLAB-32
    def test_an_answer_that_is_lost(self):
        """GitLab did what was asked, but the answer did not come. The call ends, and the next one looks first."""
        self.build()
        paths = [(method, path) for method, path in self.gitlab.log if method == "POST"]
        self.assertEqual(6, len(paths))
        for method, path in paths:
            with self.subTest(path):
                self.setUp()
                self.gitlab.lost = [(method, path)]
                with self.assertRaises(NoAnswer):
                    self.build()
                self.assertEqual([], self.gitlab.active(user=1))
                self.assertEqual([], self.gitlab.lost)
                self.build()
                self.assert_good()

    # Proves: GITLAB-25
    def test_the_first_token_cannot_be_revoked(self):
        own = "DELETE /api/v4/personal_access_tokens/self"
        self.gitlab.broken = [(own, None)] * 3
        self.assertIn("ends the next day", self.refused("safety.unknown", "create").message)
        self.assertEqual(1, len(self.gitlab.active(user=1)))
        self.do("create")
        self.assertEqual([], self.gitlab.active(user=1))
        # Together with another failure, both are said.
        self.setUp()
        self.gitlab.users.append({"id": 9, "username": "bootwright", "is_admin": False, "note": "a person"})
        self.gitlab.broken = [(own, None)] * 3
        message = self.refused("safety.foreign", "create").message
        self.assertIn("`bootwright` is there already", message)
        self.assertIn("ends the next day", message)
        self.refused("safety.foreign", "create")
        self.assertEqual([], self.gitlab.active(user=1))

    # Proves: GITLAB-25
    def test_a_script_that_ran_on(self):
        """The call had ended, then the script made its token. Only the token of this context goes."""
        late = self.gitlab.token("fixture-late", 1, "bootwright first token 0123456789abcdef/" + SERVER, ["api", "admin_mode"])
        person = self.gitlab.token("fixture-person", 1, "bootwright first token", ["api"])
        self.do("create")
        self.assertEqual((False, [person]), (late["active"], self.gitlab.active(user=1)))


class Process(Case):
    def start(self, folder):
        """The real launcher with `create`. `call` keeps the files of the request alive."""
        call = self.call("create")
        call.tools["oc"] = str(folder / "oc")
        files = pathlib.Path(tempfile.mkdtemp(dir=folder))
        (files / "private").mkdir()
        (files / "request.json").write_text(json.dumps({name: getattr(call, name) for name in call.FIELDS}))
        (files / "launch.json").write_text(json.dumps({"files": [main.__file__], "folders": [str(HERE.parent)]}))
        return call, files, subprocess.Popen(
            [sys.executable, "-I", "-B", "-u", str(RUNTIME / "launcher.py"), str(files)], text=True,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)

    # Proves: GITLAB-25, CALLS-13, CALLS-16
    def test_the_core_ends_the_call(self):
        """`SIGTERM` while GitLab makes the user, then a new start."""
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        program = pathlib.Path(folder.name, "oc")
        program.write_text(OC % (sys.executable, self.gitlab.url))
        program.chmod(0o700)

        self.gitlab.slow = "POST", "/api/v4/users"
        call, files, process = self.start(pathlib.Path(folder.name))
        self.addCleanup(process.kill)
        process.stdin.write("saved\n" * 9)
        process.stdin.flush()
        self.assertTrue(self.gitlab.reached.wait(20))
        self.assertEqual(1, len(self.gitlab.active(user=1)))
        process.send_signal(signal.SIGTERM)
        out, err = process.communicate(timeout=25)
        self.gitlab.go.set()
        self.said += [out, err]
        self.assertEqual((1, False), (process.returncode, (files / "result.json").exists()), err)
        self.assertEqual([], self.gitlab.active(user=1))

        self.saved[SERVER]["temporaryCredentials"] = (files / "private/output-temporaryCredentials").read_text()
        call, files, process = self.start(pathlib.Path(folder.name))
        self.addCleanup(process.kill)
        out, err = process.communicate("saved\n" * 9, timeout=25)
        self.said += [out, err]
        result = json.loads((files / "result.json").read_text())
        self.assertTrue(result["ok"], result)
        kept = [name for line in out.splitlines() for name in json.loads(line).get("output", {})]
        self.assertEqual((["temporaryCredentials", "writeCredentials"], ["expires"]), (kept, list(result["outputs"])))
        self.assertEqual([], self.gitlab.active(user=1))
        self.assertEqual((files / "private/output-writeCredentials").read_text(), self.gitlab.active()[0]["token"])
        self.assert_nothing_leaked()
        del call


class Toolbox(Case):
    # Proves: GITLAB-24
    def test_no_toolbox(self):
        for pods in ([], [self.gitlab.pod("toolbox-1", False)], [self.gitlab.pod("toolbox-1", True, deletionTimestamp="now")]):
            self.gitlab.pods = pods
            self.refused("gitlab.toolbox", "create")
        self.gitlab.pods = [self.gitlab.pod("toolbox-0", False), self.gitlab.pod("toolbox-1", True)]
        self.gitlab.script_works = False
        self.refused("gitlab.toolbox", "create")
        self.assertEqual([], self.gitlab.tokens)
        self.gitlab.script_works = True
        self.do("create")

    # Proves: GITLAB-24
    def test_the_script(self):
        self.assertIn("rescue StandardError", main.SCRIPT)
        self.assertNotIn("message", main.SCRIPT)
        self.assertEqual(1, main.SCRIPT.count("save!"))

    # Proves: SAFETY-3
    def test_gitlab_is_not_ready(self):
        self.gitlab.broken = [("GET /api/v4/version", (502, {}, b"")), ("GET /api/v4/version", None)]
        with mock.patch.object(main, "START_LIMIT", 30), mock.patch("bootwright.wait.pause", lambda _: None):
            self.do("create")
        self.gitlab.server.stop()
        for operation, unit in (("read", SERVER), ("read", REPOSITORY), ("remove", SERVER), ("remove", REPOSITORY)):
            with self.assertRaises(NoAnswer):
                self.do(operation, unit)


class Foreign(Case):
    # Proves: GITLAB-26, GITLAB-28, SAFETY-1, SAFETY-2
    def test_a_user_or_group_of_others(self):
        for note, admin in ((None, False), ("Made by Bootwright: another/" + SERVER, False),
                            ("Made by Bootwright: 0123456789abcdef/%s-2" % SERVER, False),
                            ("Made by Bootwright: 0123456789abcdef/" + SERVER, True)):
            self.gitlab.users[1:] = [{"id": 9, "username": "bootwright", "is_admin": admin, "note": note}]
            self.refused("safety.foreign", "create")
            self.assertEqual([], self.gitlab.active())
        del self.gitlab.users[1:]
        hidden = {"id": 5, "full_path": "platform", "visibility": "private", "description": "ours", "owner": 3}
        self.gitlab.groups.append(hidden)
        self.refused("safety.foreign", "create")
        hidden["member"] = self.gitlab.users[1]["id"]
        before = dict(hidden)
        self.refused("safety.foreign", "create")
        self.assertEqual("foreign", self.do("read").name)
        self.assertEqual(before, hidden)

    # Proves: GITLAB-29, SAFETY-1, SAFETY-2
    def test_a_project_of_others(self):
        self.build()
        one = self.gitlab.projects[0]
        ours = one["description"]
        for change in ({"description": None}, {"description": "Made by Bootwright: 0123456789abcdef/GitRepository/other"},
                       {"description": ours, "path_with_namespace": "archive/base", "old": "platform/base"}):
            one.update(change)
            changes = self.gitlab.changes
            self.refused("safety.foreign", "project", REPOSITORY)
            self.assertEqual("foreign", self.do("read", REPOSITORY).name)
            self.refused("safety.foreign", "remove", REPOSITORY)
            self.assertEqual(changes, self.gitlab.changes)

    # Proves: GITLAB-32
    def test_a_project_behind_a_hidden_group(self):
        self.build()
        self.gitlab.groups[0]["owner"] = self.gitlab.projects[0]["owner"] = 3
        for operation in ("read", "remove", "project"):
            with self.assertRaises(Failure):
                self.do(operation, REPOSITORY)


class Project(Case):
    # Proves: GITLAB-30
    def test_other_protections(self):
        self.build()
        one = self.gitlab.projects[0]
        far = rule("release/*", push=30)
        for rules in ([], [rule("main", push=30)], [rule("main", force=True)], [rule("main"), rule("*", merge=30)],
                      [rule("main"), rule("m*n", force=True)]):
            one["protected_branches"][:] = rules + [far]
            self.assertEqual("partial", self.do("read", REPOSITORY).name)
            self.do("project", REPOSITORY)
            self.assertCountEqual([rule("main"), far], one["protected_branches"])
            self.assertEqual("present", self.do("read", REPOSITORY).name)
        person = rule("main")
        person["push_access_levels"][0]["user_id"] = 12
        one["protected_branches"][:] = [person]
        self.do("project", REPOSITORY)
        self.assertEqual([rule("main")], one["protected_branches"])

    # Proves: GITLAB-30
    def test_which_rules_cover_a_branch(self):
        for name, branch, yes in (("main", "main", True), ("mai", "main", False), ("*", "main", True), ("m*", "main", True),
                                  ("*/x", "a/x", True), ("a*a", "a", False), ("a*b*c", "a-b-c", True), ("a*c*b", "a-b-c", False),
                                  ("m.in", "main", False), ("*-stable", "main", False)):
            self.assertEqual(yes, main._covers(name, branch), name)

    # Proves: GITLAB-29, GITLAB-31
    def test_repairs(self):
        self.build()
        one = self.gitlab.projects[0]
        one["visibility"] = self.gitlab.groups[0]["visibility"] = "public"
        self.assertEqual(["partial", "partial"], [self.do("read").name, self.do("read", REPOSITORY).name])
        one["deploy_tokens"][0]["token"] = "another"
        one["deploy_tokens"].append({"id": 77, "name": "of-a-person", "username": "x", "token": "fixture-x", "revoked": False})
        self.build()
        self.assertEqual(("private", "private"), (one["visibility"], self.gitlab.groups[0]["visibility"]))
        self.assertEqual({"of-a-person", "bootwright-read"}, {found["name"] for found in one["deploy_tokens"]})
        self.assertEqual("present", self.do("read", REPOSITORY).name)

    # Proves: GITLAB-31
    def test_no_answer_of_git_is_no_refusal(self):
        """The login that clusters use must not go because of a short failure."""
        self.build()
        before = list(self.gitlab.projects[0]["deploy_tokens"])
        self.gitlab.broken = [("GET /platform/base.git", None)] * 3
        with self.assertRaises(NoAnswer):
            self.do("project", REPOSITORY)
        self.assertEqual(before, self.gitlab.projects[0]["deploy_tokens"])


class Remove(Case):
    # Proves: GITLAB-33, DESTROY-85, CALLS-5
    def test_remove(self):
        self.build()
        self.gitlab.broken = [("DELETE /api/v4/projects/", (204, {}, b""))]  # It says so, and does nothing.
        self.assertIn("still accepts", self.refused("build.failed", "remove", REPOSITORY).message)
        for _ in range(2):
            self.do("remove", REPOSITORY)
            self.assertIn("`platform/base` stays", self.last.notes[-1]["message"])
        self.assertEqual([[]], [one["deploy_tokens"] for one in self.gitlab.projects])
        for _ in range(2):
            self.do("remove")
            self.assertIn("the group `platform`", self.last.notes[-1]["message"])
        self.assertEqual([], self.gitlab.active())
        self.assertEqual("absent", self.do("read").name)
        self.assertEqual((2, 1), (len(self.gitlab.users), len(self.gitlab.groups)))

    # Proves: GITLAB-33, SECRETS-111
    def test_the_operator_gave_another_token(self):
        self.build()
        made, user = self.gitlab.tokens[-1], self.gitlab.users[1]["id"]
        given = self.gitlab.token("fixture-operator", user, "bootwright", ["api", "write_repository"])
        other = self.gitlab.token("fixture-elsewhere", user, "used elsewhere", ["api"])
        self.saved["operator"] = "fixture-operator"
        self.do("remove", REPOSITORY)
        for _ in range(2):
            self.do("remove")
            self.assertIn("the token that you gave", self.last.notes[-1]["message"])
            self.assertEqual((False, [given, other]), (made["active"], self.gitlab.active()))
        self.assert_nothing_leaked()

    # Proves: GITLAB-33, SAFETY-3
    def test_a_token_that_does_not_see_ours(self):
        self.build()
        made = self.gitlab.tokens[-1]
        # An own user of the operator, who also has a token of this name.
        self.gitlab.token("fixture-operator", 7, "mine", ["api", "write_repository"])
        named = self.gitlab.token("fixture-named", 7, "bootwright", ["api"])
        self.saved["operator"] = "fixture-operator"
        self.assertIn("not one of the user `bootwright`", self.refused("safety.unknown", "remove").message)
        self.assertEqual((True, True), (made["active"], named["active"]))
        self.gitlab.tokens[-2]["active"] = False
        self.assertIn("GitLab refuses the token", self.refused("safety.unknown", "remove").message)
        # The way out that the message names.
        self.saved["operator"] = "fixture-second"
        self.gitlab.token("fixture-second", self.gitlab.users[1]["id"], "second", ["api"])
        self.do("remove")
        self.assertEqual((False, True), (made["active"], named["active"]))

    # Proves: GITLAB-25, GITLAB-33, CALLS-5
    def test_what_an_interrupted_call_left_goes_too(self):
        self.gitlab.cut_after, self.gitlab.end = 2, Cut
        with self.assertRaises(Cut):
            self.do("create")
        self.gitlab.dead = False
        self.assertEqual(1, len(self.gitlab.active(user=1)))
        self.do("remove")
        self.assertEqual([], self.gitlab.active(user=1))
        self.build()
        left = self.gitlab.token("fixture-left", self.gitlab.users[1]["id"], "bootwright", ["api", "write_repository"])
        del self.saved[SERVER]["temporaryCredentials"]
        self.gitlab.broken = [("DELETE /api/v4/personal_access_tokens/self", None)] * 3
        self.assertIn("could not be revoked", self.refused("safety.unknown", "remove").message)
        self.assertFalse(left["active"])
        self.do("remove")
        self.assertEqual([], self.gitlab.active())

    # Proves: SAFETY-3
    def test_a_refused_token_is_unknown(self):
        self.build()
        self.gitlab.tokens[-1]["token"] = "another"
        for operation, unit in (("read", SERVER), ("read", REPOSITORY), ("remove", REPOSITORY)):
            with self.assertRaises(http.LoginRefused):
                self.do(operation, unit)


if __name__ == "__main__":
    unittest.main()
