"""A person who follows the runbook gets the same as `create` and `project`, in the small GitLab of the other tests."""

import copy
import itertools
import pathlib
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))

import test_gitlab  # noqa: E402
from fake_gitlab import rule  # noqa: E402
from test_gitlab import FILES, OC, REPOSITORY, SECRET, SERVER, main  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import PROGRAMS, Runbook  # noqa: E402

MARK = "0123456789abcdef"
FIRST, GROUP = "Make the user of Bootwright and its token", "Make the group"
PROJECT, BRANCH, LOGIN = "Make the project", "Protect the branch", "Make the login of the engines"
CHECK_SERVER, CHECK = "Check the group and the token", "Check the project"


def setUpModule():
    test_gitlab.setUpModule()


class Follow(test_gitlab.Case):
    def setUp(self):
        super().setUp()
        # A name of its own: the helper would take a part of `platform-git` for a value that a page shows.
        self.server["namespace"], self.repository["project"] = "shared-group", "shared-group/content"
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        folder = pathlib.Path(folder.name)
        self.programs, self.keyring = folder / "programs", folder / "keyring"
        self.programs.mkdir()
        self.keyring.mkdir()
        self.arguments = folder / "arguments"
        for name, text in {
                "kubectl": OC % (sys.executable, self.gitlab.url),
                # The keyring stays from one try to the next.
                "bootwright": PROGRAMS["bootwright"].replace("$VALUES", str(self.keyring)),
                "curl": '#!/bin/bash\nprintf "%%s\\n" "$*" >> %s\nexec %s "$@"\n' % (self.arguments, shutil.which("curl")),
        }.items():
            (self.programs / name).write_text(text)
            (self.programs / name).chmod(0o755)

    def value(self, unit, name, text=None):
        file = self.keyring / ("%s+%s:" % (unit.replace("/", "+"), name))
        if text is not None:
            file.write_text(text)
        return file.read_text() if file.exists() else None

    def server_book(self):
        book = Runbook(self.programs, visible=("extension",))
        # The helper would give this one the variable of `spec.namespace`. The core takes a free name.
        book.values["TOOLBOX_NAMESPACE"] = "gitlab-system"
        given = {"spec": self.server, "secrets": {"git-ca": {"caBundle": FILES["ca"]}}}
        made = book.ask(main.runbook, "create", SERVER, secret_outputs=("temporaryCredentials", "writeCredentials"), inputs={
            "cluster": {"name": "hub", "kubeconfig": "/run/example/kubeconfig"}, "namespace": "${TOOLBOX_NAMESPACE}"}, **given)
        book.ask(main.runbook, "read", SERVER, record=made["outputs"], **given)
        return book

    def project_book(self):
        book = Runbook(self.programs, visible=("extension",))
        given = {"spec": self.repository, "objects": {SERVER: {"spec": self.server}}, "secrets": {
            "git-ca": {"caBundle": FILES["ca"]}, SECRET: {"token": self.value(SERVER, "writeCredentials") or "none"}}}
        made = book.ask(main.runbook, "project", REPOSITORY, secret_outputs=("readCredentials",), **given)
        book.ask(main.runbook, "read", REPOSITORY, record=made["outputs"], **given)
        self.url = re.sub(r"\$\{(\w+)\}", lambda found: book.values[found[1]], made["outputs"]["url"])
        return book

    def follow(self, book, only=None, **how):
        """The titles of the blocks that failed, with what they said."""
        book.blocks = [one for one in book.blocks if only in (None, one[0])]
        failed = book.follow(**how)
        self.said += [text for _, text in book.printed]
        return failed

    def everything(self, **how):
        failed = self.follow(self.server_book(), **how) + self.follow(self.project_book(), **how)
        for unit, names in {SERVER: ("temporaryCredentials", "writeCredentials"), REPOSITORY: ("readCredentials",)}.items():
            self.saved[unit] = {name: self.value(unit, name) for name in names}
        return failed

    def state(self):
        """All of GitLab, without ids and values."""
        gitlab, names = self.gitlab, {one["id"]: one["username"] for one in self.gitlab.users}

        def plain(one):
            one = {name: value for name, value in one.items() if name not in ("id", "token")}
            for name in "user_id", "owner":
                if name in one:
                    one[name] = names[one[name]]
            return one
        projects = copy.deepcopy(gitlab.projects)
        for one in projects:
            one["deploy_tokens"] = [plain(found) for found in one["deploy_tokens"]]
        return [[plain(one) for one in things] for things in (gitlab.users, gitlab.active(), gitlab.groups, projects)]

    def leaks(self):
        self.assert_nothing_leaked()
        arguments = self.arguments.read_text()
        self.assertEqual([], [one["token"] for one in self.gitlab.tokens if one["token"] in arguments])


class Good(Follow):
    # Proves: RUNBOOK-7, RUNBOOK-12, RUNBOOK-14, GITLAB-24, GITLAB-25, GITLAB-26, GITLAB-28, GITLAB-29, GITLAB-30, GITLAB-31
    def test_the_same_as_create(self):
        self.assertEqual([], self.everything(times=2, shells=True), self.said)
        self.assert_good()
        self.leaks()
        followed, url = self.state(), self.url
        del self.gitlab.users[1:], self.gitlab.tokens[:], self.gitlab.groups[:], self.gitlab.projects[:]
        self.saved = {SERVER: {}, REPOSITORY: {}}
        self.assertEqual(url, self.build()["url"])
        self.assertEqual(self.state(), followed)

    # Proves: RUNBOOK-37, RUNBOOK-38
    def test_other_values_give_the_same_blocks(self):
        one = self.server_book().blocks, self.project_book().blocks
        self.server.update(url="https://git.example.com:8443", namespace="another-group")
        self.repository.update(project="another-group/other-content", branch="release")
        self.assertEqual(one, (self.server_book().blocks, self.project_book().blocks))

    # Proves: RUNBOOK-6
    def test_a_server_on_a_cluster_of_others(self):
        with self.assertRaises(Failure) as caught:
            Runbook(visible=("extension",)).ask(main.runbook, "create", SERVER, spec=self.server, secrets={"git-ca": {"caBundle": "x"}})
        self.assertEqual("runbook.unsupported", caught.exception.code)

    @unittest.skipUnless(shutil.which("shellcheck"), "shellcheck is not here")
    def test_shell(self):
        book, other = self.server_book(), self.project_book()
        texts = {title: run for title, run, *_ in book.blocks + other.blocks}
        texts["gitlab.sh"] = book.blocks[0][2]["gitlab.sh"]
        for title, run in texts.items():
            with self.subTest(title):
                text = "#!/bin/bash\n# shellcheck disable=SC1091,SC2034,SC2154\n{\n%s\n}\n" % run
                self.assertEqual("", subprocess.run(["shellcheck", "-"], input=text, capture_output=True, text=True).stdout)
                self.assertLess(max(map(len, run.splitlines())), 110)


class Interrupted(Follow):
    def each_change(self, book, forget):
        """After each change of a page the connection breaks: it is done, but the block does not know it. Then the person
        pastes the block again. It gives the number of the changes."""
        for number in itertools.count(1):
            forget()
            self.gitlab.changes, self.gitlab.lost_at = 0, number
            failed = self.follow(book, times=2)
            if not failed:
                self.gitlab.lost_at = None
                return number - 1
            self.assertEqual(1, len(failed), failed)
            self.assertIn("NOT OK", failed[0][1])
            self.assertEqual([], self.gitlab.active(user=1))
            for one in self.gitlab.users[1:]:
                self.assertEqual(1, len(self.gitlab.active(user=one["id"])))

    # Proves: RUNBOOK-14, RUNBOOK-40, GITLAB-25, GITLAB-27
    def test_an_answer_that_is_lost(self):
        def forget():
            del self.gitlab.users[1:], self.gitlab.tokens[:], self.gitlab.groups[:]
            for file in self.keyring.iterdir():
                file.unlink()

        # The first token, the user and its token, the end of the first token, the group.
        self.assertEqual(5, self.each_change(self.server_book(), forget))
        # The project, the rule of its branch, its login.
        self.assertEqual(3, self.each_change(self.project_book(), self.gitlab.projects.clear))
        self.gitlab.projects.clear()  # The keyring still has the login of the project that is gone.
        self.assertEqual([], self.everything())
        self.assert_good()
        self.leaks()

    # Proves: RUNBOOK-40, GITLAB-25
    def test_no_way_to_end_the_first_token(self):
        self.gitlab.broken = [("DELETE /api/v4/personal_access_tokens/self", None)]
        self.assertEqual([FIRST], [title for title, _ in self.follow(self.server_book())])
        # The keyring has it, so another computer or another day can end it.
        self.assertEqual([self.value(SERVER, "temporaryCredentials")], [one["token"] for one in self.gitlab.active(user=1)])
        # An answer is no proof that it ended.
        self.gitlab.broken = [("DELETE /api/v4/personal_access_tokens/self", (204, {}, b""))]
        self.assertIn("personal_access_tokens/self with the status 200", self.follow(self.server_book())[0][1])
        self.assertEqual(1, len(self.gitlab.active(user=1)))
        self.assertEqual([], self.follow(self.server_book()))
        self.assertEqual([], self.gitlab.active(user=1))

    # Proves: RUNBOOK-40
    def test_answers_that_are_no_answer(self):
        """Nothing may take one of them for \"it is not there\"."""
        self.assertEqual([], self.everything())
        good, server, project = self.state(), self.server_book(), self.project_book()
        for book, start in ((server, "GET /api/v4/groups/"), (server, "GET /api/v4/personal_access_tokens/self"),
                            (project, "GET /api/v4/projects/"), (project, "GET /shared-group/")):
            for answer in None, (500, {}, b"<html>"):
                with self.subTest(start, answer=answer):
                    self.gitlab.broken = [(start, answer)]
                    self.assertNotEqual([], self.follow(book))
                    self.assertEqual((good, []), (self.state(), self.gitlab.broken))


class Others(Follow):
    def stops(self, book, title, words):
        before = self.state()
        failed = self.follow(book())
        self.assertEqual(title, failed[0][0])
        self.assertIn(words, failed[0][1])
        return before

    # Proves: RUNBOOK-43, GITLAB-26, SAFETY-2
    def test_a_user_of_others(self):
        for one in {"is_admin": False, "note": "somebody"}, {"is_admin": True, "note": MARK + "/" + SERVER}:
            self.gitlab.users[1:] = [dict(one, id=7, username="bootwright")]
            person = self.gitlab.token("fixture-person", 7, "bootwright", ["api"])
            before = self.stops(self.server_book, FIRST, "The user bootwright is there already and belongs to somebody else.")
            self.assertEqual((before, True), (self.state(), person["active"]))

    # Proves: RUNBOOK-43, GITLAB-28, GITLAB-29
    def test_a_group_or_project_of_others(self):
        self.assertEqual([], self.everything())
        for things, book, title in ((self.gitlab.projects, self.project_book, PROJECT), (self.gitlab.groups, self.server_book, GROUP)):
            things[0].update(description="Made by Bootwright: 0123456789abcdefg/x", visibility="internal")
            self.assertEqual(self.stops(book, title, "belongs to somebody else: shared-group"), self.state())
            things[0]["owner"] = 1  # Now the token does not see it.
            self.assertEqual(self.stops(book, title, "has already been taken"), self.state())
            things[0].update(description="Made by Bootwright: %s/%s" % (MARK, SERVER), owner=self.gitlab.users[1]["id"])

    # Proves: GITLAB-23, SECRETS-111
    def test_a_token_of_the_operator(self):
        self.gitlab.users.append({"id": 7, "username": "person", "is_admin": False, "note": None})
        self.gitlab.token("fixture-operator", 7, "mine", ["api"])
        self.value(SERVER, "writeCredentials", "fixture-operator")
        self.stops(self.server_book, GROUP, "needs the scopes api and write_repository")
        self.gitlab.tokens[0]["scopes"].append("write_repository")
        self.assertEqual([], self.everything())
        self.assertEqual((["mine"], ["root", "person"], []), (
            [one["name"] for one in self.gitlab.active()], [one["username"] for one in self.gitlab.users], self.gitlab.argv))
        self.gitlab.tokens[0].update(active=False, revoked=True)
        program = self.programs / "bootwright"  # The real one does not replace it either.
        program.write_text(program.read_text().replace(
            "shift;", "[[ $* != 'secret set '*writeCredentials* ]] || { echo '(from: operator)' >&2; exit 2; }\nshift;", 1))
        self.stops(self.server_book, FIRST, "(from: operator)")
        self.assertIn("GitLab refuses the token of Bootwright", dict(self.follow(self.server_book()))[GROUP])
        self.assertEqual("fixture-operator", self.value(SERVER, "writeCredentials"))

    # Proves: GITLAB-30
    def test_other_protections(self):
        self.assertEqual([], self.everything())
        good, rules = self.state(), self.gitlab.projects[0]["protected_branches"]
        for weak in rule("main", force=True), rule("main", push=30), rule("main", merge=30), {
                **rule("main"), "push_access_levels": [{"access_level": 40, "user_id": 7}]}:
            rules[:] = [weak]
            self.assertEqual([], self.follow(self.project_book()))
            self.assertEqual(good, self.state())
        rules[:] = [rule("ma*", push=30), rule("release-*")]
        self.assertEqual(self.stops(self.project_book, BRANCH, "The rule ma* lets more people push."), self.state())
        rules[:] = [rule("release-*"), rule("main")]
        self.assertEqual([], self.follow(self.project_book()))
        self.assertEqual(2, len(rules))

    # Proves: GITLAB-28, GITLAB-29, GITLAB-30, GITLAB-32
    def test_what_people_changed(self):
        """The check finds it, and the blocks repair it."""
        self.assertEqual([], self.everything())
        good, group, project = self.state(), self.gitlab.groups[0], self.gitlab.projects[0]
        rules, logins = project["protected_branches"], project["deploy_tokens"]
        for book, title, change, words in (
                (self.server_book, CHECK_SERVER, lambda: group.update(visibility="internal"), "The group is not private."),
                (self.project_book, CHECK, lambda: project.update(visibility="internal"), "The project is not private."),
                (self.project_book, CHECK, rules.clear, "The branch is not protected."),
                (self.project_book, CHECK, logins.clear, "The engines cannot read the project.")):
            change()
            self.assertIn(words, self.follow(book(), only=title)[0][1])
            self.assertEqual([], self.follow(book()))
            self.assertEqual(good, self.state())

    # Proves: GITLAB-25, GITLAB-27, GITLAB-31
    def test_what_an_earlier_try_left(self):
        """Its values are lost with the keyring. The tokens of people have other names."""
        self.assertEqual([], self.everything())
        self.gitlab.token("fixture-late", 1, "bootwright first token %s/%s" % (MARK, SERVER), ["api", "admin_mode"])
        self.gitlab.token("fixture-person", 1, "bootwright first token", ["api"])
        for file in self.keyring.iterdir():
            file.unlink()
        self.assertEqual([], self.everything())
        self.assertEqual(["fixture-person"], [one["token"] for one in self.gitlab.active(user=1)])
        self.assertEqual(["present", "present"], [self.do("read").name, self.do("read", REPOSITORY).name])
        self.assertEqual((2, 1), (len(self.gitlab.active()), len(self.gitlab.projects[0]["deploy_tokens"])))

    # Proves: RUNBOOK-14, RUNBOOK-46
    def test_a_server_that_was_built_again(self):
        """The keyring still has the token of the server that is gone."""
        self.assertEqual([], self.everything())
        old = self.value(SERVER, "writeCredentials")
        del self.gitlab.users[1:], self.gitlab.tokens[:], self.gitlab.groups[:], self.gitlab.projects[:]
        self.assertEqual([], self.everything())
        self.assertNotEqual(old, self.value(SERVER, "writeCredentials"))
        self.assert_good()
        self.leaks()

    # Proves: GITLAB-24
    def test_no_toolbox(self):
        for pods in [], [self.gitlab.pod("toolbox-1", False)], [self.gitlab.pod("toolbox-1", True, deletionTimestamp="now")]:
            self.gitlab.pods = pods
            self.assertIn("No Toolbox pod of GitLab is ready.", dict(self.follow(self.server_book()))[FIRST])
        self.gitlab.pods, self.gitlab.script_works = [self.gitlab.pod("toolbox-1", True)], False
        self.assertIn("The script in the Toolbox failed.", dict(self.follow(self.server_book()))[FIRST])


if __name__ == "__main__":
    unittest.main()
