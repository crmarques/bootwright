"""A person who follows the pages of pools, file systems, gateways, users and buckets gets the same things as
`create`, and stops where `create` would.

The suite breaks the connection after some of the changes. `BOOTWRIGHT_ALL_CUTS=1` does it after each one.
"""

import json
import os
import pathlib
import re
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_case  # noqa: E402
import objects_fake as fake  # noqa: E402
import objects_input as given  # noqa: E402
import test_objects_gateway as endpoint  # noqa: E402

import cluster_case  # noqa: E402
from bootwright.testing import Runbook  # noqa: E402
from StorageObject import main  # noqa: E402

POOL, FILES, GATEWAY = "StoragePool/vms", "FileSystem/files", "ObjectGateway/s3"
USER, BUCKET = "ObjectUser/backup", "Bucket/backups"
UNITS = [POOL, "StoragePool/files-meta", "StoragePool/files-data", "StoragePool/s3-data", FILES, GATEWAY, USER,
         BUCKET]
STAGES = {}  # the cluster before each unit, and at the end
# The fields that hold a word of a list or a name. All others are variables on a page.
WORDS = ("role", "service_type", "service_id", "backend_service", "nativeName")
PROGRAMS = {
    # The host is this computer. A test can put commands into `before` and `after`.
    "ssh": r"""#!/bin/bash
# `ssh -F <config> <host> <command>`
cd FOLDER && command=$4 && printf '%s\n' "$command" >> commands
[ ! -e before ] || source ./before
env -i PATH="$PWD:/usr/bin:/bin" http_proxy=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 \
  /bin/sh -c "$command" > answer.$$
code=$?
[ ! -e after ] || source ./after
cat answer.$$
exit "$code"
""",
    "getent": "#!/bin/sh\nprintf '%-15s %s\\n' 127.0.0.1 'STREAM s3' 127.0.0.1 DGRAM 127.0.0.1 RAW\n",
    # The real one, and no request leaves this computer. That of RHEL 9 signs something else without these two
    # headers, and a real gateway then gave this answer.
    "curl": r"""#!/bin/sh
case "$*" in
  *--aws-sigv4*"--header Host: "*"--header x-amz-content-sha256: "*) ;;
  *--aws-sigv4*) printf '<Code>AccessDenied</Code>\n403'; exit ;;
esac
exec /usr/bin/curl --connect-to ::127.0.0.1: "$@"
"""}
# After the change with this number, the connection breaks, and nobody gets the answer.
BREAK = """[ "$(wc -l < changes)" -lt %d ] ||
  { rm after; echo 'Connection closed by remote host.' >&2; exit 255; }"""


def setUpModule():
    endpoint.setUpModule()
    PageCase.server = fake.Gateway(None, endpoint.FOLDER.name)


def tearDownModule():
    PageCase.server.shutdown()
    PageCase.server.server_close()
    endpoint.tearDownModule()


class Person:
    """Follows the pages in a cluster of their own, with its files in a folder."""

    def __init__(self, case, folder=None):
        self.folder, self.objects, self.printed = pathlib.Path(folder or case.temporary()), case.objects, []
        self.secrets = dict(given.SECRETS)
        self.ceph = fake.Ceph(self.folder, case.stretch)
        self.file = self.ceph.file
        fake.program(self.folder)
        for name, text in PROGRAMS.items():
            self.write(name, text.replace("FOLDER", str(self.folder)))
            (self.folder / name).chmod(0o755)
        server = fake.Gateway(self.ceph)
        case.addCleanup(server.server_close)
        case.addCleanup(server.shutdown)
        self.make, server.make = server.make, self.put
        self.port = server.server_port
        self.save(self.ceph.state)

    def write(self, name, text):
        (self.folder / name).write_text(text)

    def save(self, state):
        self.write("state.json", json.dumps(dict(state, port=self.port)))
        self.write("changes", "")

    def put(self, handler):
        with open(self.folder / "changes", "a") as file:
            file.write("the bucket\n")
        return self.make(handler)

    def changes(self):
        return (self.folder / "changes").read_text().splitlines()

    def pages(self, unit, *operations):
        """The blocks of a unit, for `create` and `read` or one of them."""
        ways = {"ceph-01": "root@192.0.2.1 22 STS_KEY S3_ENDPOINT"}
        book, blocks, outputs = Runbook(programs=self.folder, machines=ways, visible=WORDS), [], {}
        about = {"object": self.objects[unit], "objects": self.objects, "secrets": self.secrets}
        for operation in "create", "read":
            made = book.ask(main.runbook, operation, unit, record=outputs, **about, secret_outputs=(
                ["access-key"] if (operation, unit) == ("create", USER) else ()))
            outputs = outputs or made["outputs"]
            blocks += book.blocks if operation in (operations or [operation]) else []
            book.blocks = []
        book.blocks = blocks
        return book

    def follow(self, unit, *operations, limit=None, **how):
        """Pastes these blocks, each into a new shell, and gives what the failed ones said. With `limit`, no wait is
        longer."""
        book = self.pages(unit, *operations)
        if limit:
            book.blocks = [(title, re.sub(r"\bretry \d+", "retry %d" % limit, run), *more)
                           for title, run, *more in book.blocks]
        failed = book.follow(shells=True, **how)
        self.printed += book.printed
        return [text for _, text in failed]

    def meanwhile(self, command, change):
        """Somebody changes the cluster right before the first command with this text."""
        self.write("before", """[[ $command != *"%s"* ]] ||
  { rm before; jq '%s' state.json > new && mv new state.json; }""" % (command, change))

    def picture(self):
        """What there is. On a page, a value loses its last newline."""
        state = self.ceph.load()
        for one in state["filesystems"].values():
            one["looks"] = 0
        state["keys"] = {name: json.loads(value) for name, value in state["keys"].items()}
        text = json.dumps({key: value for key, value in state.items() if key not in ("starting", "port", "number")},
                          indent=1)
        return text.replace('\\n"', '"')


class PageCase(objects_case.Case):
    maxDiff = None
    together = cluster_case.Case.together

    def setUp(self):
        super().setUp()
        self.server.status = 200
        for one in self.objects["StorageCluster/ceph"]["spec"]["config"]["services"]:
            if one["service_type"] == "ingress":
                one["spec"]["frontend_port"] = self.server.server_port
        if self.stretch not in STAGES:
            person = Person(self)
            stages = [person.file.read_text()]
            for unit in UNITS:
                self.assertEqual([], person.follow(unit))
                stages.append(person.file.read_text())
            STAGES[self.stretch] = stages

    def at(self, unit=None):
        """A person who has done everything before this unit, or everything."""
        person = Person(self)
        person.save(json.loads(STAGES[self.stretch][UNITS.index(unit) if unit else -1]))
        return person

    def after(self, unit):
        """What there is after this unit."""
        return self.at((UNITS + [None])[UNITS.index(unit) + 1]).picture()

    def stops(self, person, unit, *reasons, changes=0, operation="create"):
        """Each block stops, for the reason with the same number. Only so many changes come before."""
        said = person.follow(unit, operation, limit=2)
        missing = [one for one, text in zip(reasons, said) if one not in text]
        self.assertEqual((len(reasons), []), (len(said), missing), said)
        self.assertEqual(changes, len(person.changes()), person.changes())


class Follow(PageCase):
    def test_the_same_things(self):
        # Proves: RUNBOOK-7, RUNBOOK-12, RUNBOOK-14, CEPH-198
        """Each block is pasted twice. `read` of the module finds everything."""
        person, whole = Person(self), Person(self, folder=self.folder)
        for unit in UNITS:
            self.assertEqual([], person.follow(unit, times=2))
        self.ceph = whole.ceph
        self.build(*UNITS)
        self.assertEqual(whole.picture(), person.picture())
        self.ceph = person.ceph
        for unit in UNITS:
            found = self.do(unit, "read")
            self.assertEqual(("present", "", {}), (found.name, found.reason, self.changed(unit, found)))
        self.assertEqual([], self.seen(person))

    def seen(self, person):
        """The secrets that a person or a program could see."""
        shown = json.dumps(person.printed) + (person.folder / "commands").read_text()
        self.assertGreater(len(shown), 10000)
        (key,) = person.ceph.load()["users"]["backup"]["keys"]
        values = [given.STS_KEY, given.BIND_PASSWORD, given.PRIVATE_KEY.splitlines()[1], fake.SYSTEM_KEY,
                  key["access_key"], key["secret_key"]]
        return [value for value in values if value in shown]

    def test_the_connection_breaks(self):
        # Proves: RUNBOOK-14, RUNBOOK-40
        """After a change of the cluster. The person overlooks it, and goes on. Then all blocks are pasted again. One
        that waits for something has not failed."""
        def cut(case):
            unit, number = case
            person = self.at(unit)
            person.write("after", BREAK % number)
            said = [text for text in person.follow(unit, "create") if "The connection to ceph-01 failed" not in text
                    and "Paste that one again first" not in text]
            stood = (person.folder / "after").exists()
            return (False, [], [], ends[unit]), (stood, said, person.follow(unit), person.picture())
        units, cases = [POOL, FILES, GATEWAY, USER, BUCKET], []
        ends = {unit: self.after(unit) for unit in units}
        for unit in units:
            person = self.at(unit)
            self.assertEqual([], person.follow(unit, "create"))
            cases += [(unit, number + 1) for number in range(len(person.changes()))]
        self.together(cut, cases if os.environ.get("BOOTWRIGHT_ALL_CUTS") else cases[::4])


class Stretch(Follow):
    stretch = True

    def test_a_pool_on_one_site(self):
        # Proves: RUNBOOK-5, CEPH-RESOURCES-8, CEPH-RESOURCES-97
        person = self.at()
        state = person.ceph.load()
        state["pools"]["vms"]["crush_rule"] = 0
        person.save(state)
        self.stops(person, POOL, "its copies or its use are not as declared.", operation="read")


class Stops(PageCase):
    def entry(self, person, unit):
        return json.loads(person.ceph.load()["keys"].get("owner/" + unit, "null"))

    def test_a_thing_of_somebody_else(self):
        # Proves: RUNBOOK-43, SAFETY-2, CEPH-RESOURCES-85
        """The list of the cluster has no entry, that of another context, or one for a former thing with this name."""
        def check(case):
            unit, entry = case
            person = self.at()
            state = person.ceph.load()
            state["keys"]["owner/" + unit] = json.dumps(entry)
            if not entry:
                del state["keys"]["owner/" + unit]
            person.save(state)
            before = person.picture()
            self.stops(person, unit, *["it belongs to somebody else."] * (2 if unit == GATEWAY else 1))
            return before, person.picture()
        others = [None, {"mark": "feedfeedfeedfeed/x"}]
        cases = [(unit, entry) for unit in (POOL, FILES, GATEWAY, USER, BUCKET) for entry in others]
        cases += [(unit, {"mark": "0123456789abcdef/" + unit, "id": 99}) for unit in (POOL, FILES, GATEWAY, BUCKET)]
        self.together(check, cases)

    def test_an_empty_answer(self):
        # Proves: RUNBOOK-40, RUNBOOK-43, SAFETY-2
        """Ceph ends with 0 and says nothing. That is no "no", so the list still names the owner of each thing."""
        def check(case):
            unit, question = case
            person = self.at()
            state = person.ceph.load()
            state["keys"]["owner/" + unit] = json.dumps({"mark": "feedfeedfeedfeed/x"})
            person.save(state)
            person.write("after", '[[ $command != *"%s"* ]] || : > answer.$$' % question)
            before, later = person.picture(), [] if unit != GATEWAY else [
                "This command ended with 1" if question == "config-key dump" else "it belongs to somebody else."]
            self.stops(person, unit, "This command ended with 1", *later)
            return before, person.picture()
        self.together(check, [(unit, "config-key dump") for unit in (POOL, FILES, GATEWAY, USER, BUCKET)] + [
            (POOL, "osd pool ls"), (FILES, "fs dump"), (USER, "user list"), (BUCKET, "bucket list"),
            (GATEWAY, "osd pool ls"), (GATEWAY, "orch ls"), (GATEWAY, "realm list"), (GATEWAY, "zone list")])

    def test_a_part_of_a_gateway_of_somebody_else(self):
        # Proves: RUNBOOK-43, CEPH-RESOURCES-91
        def check(case):
            part, first, second = case
            person = self.at(GATEWAY)
            state = person.ceph.load()
            if part == "service":
                state["services"]["ingress.rgw.default"] = {"service_type": "ingress", "service_id": "rgw.default"}
            elif part == "pool":
                person.ceph.pool("main.rgw.meta", "rgw")
            else:
                person.ceph.pool(".rgw.root", "rgw")
                state[part]["main" if part == "zone" else "other"] = {"id": "x"}
            person.save(state)
            self.stops(person, GATEWAY, first, second)
            return True, True
        whose, early = "it belongs to somebody else.", "Paste that one again first."
        self.together(check, [
            ("service", whose, early), ("pool", whose, early), ("zone", whose, whose),
            ("realm", "The cluster has a gateway of somebody else: realm other", early),
            ("zonegroup", "The cluster has a gateway of somebody else: zonegroup other", early)])

    def test_somebody_is_faster(self):
        # Proves: RUNBOOK-43, CEPH-RESOURCES-85
        """After the look. The list must not say that the thing is ours."""
        refused = "Ceph did not make it. To see why: less "
        other = {"owner": "other", "id": 9, "pool_id": 9, "looks": 0, "joinable": False, "max_mds": 1,
                 "standby_count_wanted": 1, "allow_standby_replay": False, "metadata_pool": "files-meta",
                 "data_pool": "files-data"}

        def check(case):
            unit, command, kind, reason = case
            person, name = self.at(unit), unit.split("/")[1]
            person.meanwhile(command, ".%s.%s = %s" % (kind, name, json.dumps(other)))
            self.stops(person, unit, reason, changes=3)
            return (None, "other"), (self.entry(person, unit), person.ceph.load()[kind][name]["owner"])
        self.together(check, [
            (POOL, "osd pool create", "pools", refused), (FILES, "fs new", "filesystems", refused),
            (USER, "user create", "users", refused),
            (BUCKET, "--request PUT", "buckets", "The gateway refuses the bucket: 409 BucketAlreadyExists")])

    def test_no_answer_in_time(self):
        # Proves: RUNBOOK-14, CEPH-RESOURCES-85
        """Nobody knows whether Ceph did it. So the list says that it is ours, and the block works again."""
        def check(case):
            unit, command, hook, code = case
            person = self.at(unit)
            person.write(hook, '[[ $command != *"%s"* ]] || { rm %s; exit %d; }' % (command, hook, code))
            said = person.follow(unit, "create")
            entry = self.entry(person, unit)
            return ([True], {"mark": "0123456789abcdef/" + unit}, [], self.after(unit)), (
                ["Ceph gave no answer in time. Paste this block again." in text for text in said], entry,
                person.follow(unit), person.picture())
        self.together(check, [(unit, command, *when) for when in (("before", 124), ("before", 137), ("after", 124))
                              for unit, command in (
            (POOL, "osd pool create"), (FILES, "fs new"), (USER, "user create"))])

    def test_it_is_there_although_the_command_failed(self):
        # Proves: RUNBOOK-14, CEPH-RESOURCES-85
        """Somebody ended the program, or Ceph made the thing and then said no. It stays ours, and the same block goes
        on."""
        def check(case):
            unit, command, change = case
            person = self.at(unit)
            person.write("after", '[[ $command != *"%s"* ]] || { rm after; %s; }' % (command, change))
            said = person.follow(unit, "create")
            entry = self.entry(person, unit)
            return ([True], {"mark": "0123456789abcdef/" + unit}, [], self.after(unit)), (
                ["It is there, although the command failed. Paste this block again." in text for text in said],
                entry, person.follow(unit), person.picture())
        self.together(check, [(unit, command, "code=%d" % code) for code in (143, 1) for unit, command in (
            (POOL, "osd pool create"), (FILES, "fs new"), (USER, "user create"))] + [
            (BUCKET, "--request PUT", r"printf '<Code>NoSuchKey</Code>\n404' > answer.$$")])

    def test_what_ceph_refuses(self):
        # Proves: RUNBOOK-40, CEPH-185, CEPH-RESOURCES-89
        """Also with the exit code 0. When the cause is gone, the same block works."""
        def check(case):
            unit, option, value, changes, reasons = case
            person = self.at(unit)
            state = person.ceph.load()
            usual, state[option] = state[option], value
            person.save(state)
            operation = "read" if option == "ignored" else "create"
            if operation == "read":
                self.assertEqual([], person.follow(unit, "create"))
                person.write("changes", "")
            self.stops(person, unit, *reasons, changes=changes, operation=operation)
            known = self.entry(person, unit) is not None
            person.save(dict(person.ceph.load(), **{option: usual}))
            return (unit == GATEWAY, [], self.after(unit)), (known, person.follow(unit), person.picture())
        refused = "Ceph did not make it. To see why: less "
        self.together(check, [
            (POOL, "budget", 1, 3, [refused]), (FILES, "used", ["files-meta"], 3, [refused]),
            (GATEWAY, "refused", "ingress.rgw.default", 8, ["cephadm refused the document of ingress.rgw.default."]),
            (GATEWAY, "ignored", "rgw_sts_key", 0, ["the gateway default.ceph-01.abcdef does not have rgw_sts_key"])])

    def test_a_secret_that_never_works(self):
        # Proves: CEPH-RESOURCES-22
        def check(case):
            name, value, reason = case
            person = self.at(GATEWAY)
            person.secrets[name] = {"token": value}
            self.stops(person, GATEWAY, reason, "Paste that one again first.")
            return True, True
        key, password = "is not exactly 16 letters and digits.", "The bind password of the directory is empty"
        values = ["short", given.STS_KEY + "\n", "Abcdef-123456789", "Abcdef01234567890"]
        self.together(check, [("sts-key", value, key) for value in values] + [
            ("bind-password", value, password) for value in ("  ", " one", "one ", "one\n", "one\ntwo", "x" * 1024)])

    def test_two_key_pairs(self):
        # Proves: CEPH-RESOURCES-73
        person = self.at()
        state = person.ceph.load()
        state["users"]["backup"]["keys"].append({"access_key": "SECOND", "secret_key": "second-secret"})
        person.save(state)
        self.stops(person, USER, "The user has 2 key pairs instead of one.")

    def test_another_key_pair(self):
        # Proves: RUNBOOK-5, CEPH-RESOURCES-97
        """The user gets it between the two blocks."""
        person = self.at(USER)
        person.write("before", """[[ $command != *"user info"* || $(grep -c "user info" commands) = 1 ]] ||
  { rm before; jq '.users.backup.keys[0].secret_key = "other"' state.json > new && mv new state.json; }""")
        (said,) = person.follow(USER)
        self.assertIn("The key pair that you have is not one of this user.", said)

    def test_what_the_checks_find(self):
        # Proves: RUNBOOK-5, RUNBOOK-40, CEPH-RESOURCES-90
        def check(case):
            unit, change, reason = case
            person = self.at()
            state = person.ceph.load()
            change(state)
            person.save(state)
            self.stops(person, unit, reason, operation="read")
            return True, True
        pool = "The pool is not there, or its copies or its use are not as declared."
        rgw = "services", "rgw.default"
        self.together(check, [
            (POOL, lambda state: state["pools"].pop("vms"), pool),
            (POOL, lambda state: state["pools"]["vms"].update(size=2), pool),
            (POOL, lambda state: state["pools"]["vms"].update(min_size=1), pool),
            (POOL, lambda state: state["pools"]["vms"].update(application_metadata={}), pool),
            (FILES, lambda state: state.update(mds=[]), "a part of the file system has no active metadata server"),
            (FILES, lambda state: state["filesystems"]["files"].update(allow_standby_replay=False),
             "no metadata server follows an active one"),
            (FILES, lambda state: state["filesystems"]["files"].update(max_mds=2, allow_standby_replay=False),
             "no metadata server follows an active one"),
            (GATEWAY, lambda state: state["services"]["rgw.default"]["spec"]["config"].update(rgw_ldap_dnattr="cn"),
             "does not have rgw_ldap_dnattr"),
            (GATEWAY, lambda state: state["services"].pop("rgw.default"), "no gateway runs"),
            (BUCKET, lambda state: state["buckets"]["backups"].update(owner="other"),
             "The bucket belongs to another user: other")])

    def test_too_few_metadata_servers(self):
        # Proves: RUNBOOK-5, RUNBOOK-40
        """Nobody declared that one follows. One of `other` waits too, and does not count."""
        self.objects[FILES]["spec"]["config"]["mds"]["standbyReplay"] = False
        person = self.at(FILES)
        person.save(dict(person.ceph.load(), mds=["files.ceph-01.a", "other.ceph-01.d"]))
        self.assertEqual([], person.follow(FILES, "create"))
        person.write("changes", "")
        self.stops(person, FILES, "too few metadata servers wait", operation="read")

    def test_the_endpoint(self):
        # Proves: CEPH-RESOURCES-90
        def address(*found):
            text = "#!/bin/sh\nprintf '%s STREAM\\n' " + " ".join(found) if found else "#!/bin/sh\nexit 2\n"
            return lambda person: person.write("getent", text)

        def authority(text):
            return lambda person: person.secrets.update({"s3-tls": dict(given.SECRETS["s3-tls"], **{"ca.crt": text})})
        with tempfile.TemporaryDirectory() as folder:
            other = fake.certificate(folder, "other.example.test")["ca.crt"]
        name = "the name %s leads to " % self.objects[GATEWAY]["spec"]["endpoint"]["fqdn"]

        def check(case):
            change, reason = case
            person = self.at()
            change(person)
            self.stops(person, GATEWAY, reason, operation="read")
            return True, True
        self.together(check, [
            (address(), name + "no address and not to "),
            (address("192.0.2.7"), name + "192.0.2.7 and"), (address("127.0.0.1", "192.0.2.7"), name + "127.0.0.1"),
            (authority(other), "certificate"), (authority(""), "certificate")])
        self.server.status = 503
        self.stops(self.at(), GATEWAY, "503", operation="read")

    def test_a_gateway_without_sign_on(self):
        # Proves: RUNBOOK-7, CEPH-RESOURCES-81, CEPH-RESOURCES-94
        person, spec = self.at(GATEWAY), self.objects[GATEWAY]["spec"]
        del spec["authentication"], spec["config"]["sts"]
        self.assertEqual([], person.follow(GATEWAY))
        self.assertNotIn("config", person.ceph.load()["services"]["rgw.default"]["spec"])
        self.ceph = person.ceph
        self.assertEqual("present", self.answer(GATEWAY))

    def test_other_values_give_the_same_pages(self):
        # Proves: RUNBOOK-37, RUNBOOK-38
        """`Runbook.ask` refuses a page that shows a value. Here no value changes what a page says."""
        self.objects[POOL]["spec"]["replicated"] = {"size": 3, "minSize": 2}
        one, text = Person(self), json.dumps(self.objects)
        for old, new in (('"size": 3, "minSize": 2', '"size": 5, "minSize": 4'), (given.FSID, "f" * 36),
                         ('"activeCount": 1, "standbyCountWanted": 1', '"activeCount": 2, "standbyCountWanted": 3'),
                         ('"realm": "objects", "zoneGroup": "eu", "zone": "main"',
                          '"realm": "store", "zoneGroup": "west", "zone": "first"'),
                         (given.ENDPOINT, "s3.example.org"), ("8080", "8090"), ("127.0.0.1/24", "127.0.0.9/16"),
                         ('"label": "osd"', '"label": "front"'),
                         ("ou=people", "ou=staff"), ("(objectClass=person)", "(memberOf=x)"), ('"uid"', '"cn"')):
            self.assertIn(old, text)
            text = text.replace(old, new)
        self.objects = json.loads(text)
        other = Person(self)
        for unit in UNITS:
            self.assertEqual(one.pages(unit).blocks, other.pages(unit).blocks)
        self.assertNotEqual(one.pages(GATEWAY).values, other.pages(GATEWAY).values)


if __name__ == "__main__":
    unittest.main()
