"""What a person does instead of the check, with fake clients. `openssl` is the real one.

Proves: RUNBOOK-7, RUNBOOK-14, RUNBOOK-38, RUNBOOK-40, RUNBOOK-41 (gitlab-services).
"""

import json
import pathlib
import sys
import tempfile
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import test_check_connections as checks  # noqa: E402
from support import certificate  # noqa: E402

from bootwright.testing import FakeCall, Runbook  # noqa: E402

main, UNIT = checks.main, "AddonBinding/gitlab-services on KubernetesCluster/west"
KUBECTL = """#!/bin/sh
[ "$1 $3 $4 $5 $6 $8" = "--kubeconfig exec --stdin --namespace gitlab-services --" ] || exit 9
shift 8
exec "$@"
"""
# As the real one prints it into a pipe: an error has an empty line after it, and the end is still 0.
REDIS = """#!%s
import json, os, sys
state = json.load(open(%r))
assert sys.argv[1:] == ["--tls", "--cacert", "/trust/ca.crt", "-h", "redis.gitlab-services.svc", "ping"]
given = os.environ.get("REDISCLI_AUTH", "")
if state["redis"] is None:
    sys.exit("Could not connect to Redis at redis.gitlab-services.svc:6379: Connection refused")
if given and given != state["redis"]:
    print("AUTH failed: WRONGPASS invalid username-password pair or user is disabled.", file=sys.stderr)
print("PONG" if given == state["redis"] or not state["redis"] else "NOAUTH Authentication required.\\n")
"""


class ByHand(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.key, cls.cert = (pathlib.Path(one).read_text() for one in certificate(folder.name, "redis.gitlab-services.svc"))
        cls.gateway_pair = certificate(folder.name)
        cls.other = pathlib.Path(certificate(folder.name, "redis.example.com")[1]).read_text()

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        self.state = {"redis": checks.REDIS}
        self.stored, self.gone, self.buckets = {}, [], {"gitlab-artifacts", "gitlab-externaldiffs"}
        self.login, self.change = ("ACCESS", checks.KEY), None
        self.gateway = checks.Server(lambda *asked: checks.Services.answer(self, *asked), *self.gateway_pair)
        self.addCleanup(self.gateway.stop)
        self.address = "localhost:%d" % self.gateway.server_port
        self.trust = "".join((self.cert, self.other, pathlib.Path(self.gateway_pair[1]).read_text()))
        state = str(self.folder / "state")
        for name, text in (("kubectl", KUBECTL), ("psql", checks.PSQL % (sys.executable, str(self.folder))),
                           ("redis-cli", REDIS % (sys.executable, state))):
            (self.folder / name).write_text(text)
            (self.folder / name).chmod(0o755)
        for name, text in (("password", checks.DATABASE), ("client.crt", "certificate\n"), ("client.key", "key\n"),
                           ("extensions", "plpgsql\namcheck\nbtree_gist\npg_trgm")):
            (self.folder / name).write_text(text)

    def book(self, prefix="gitlab", **change):
        secrets = {"database": {"username": "gitlab", "password": checks.DATABASE}, "redis": {"token": checks.REDIS},
                   "clientTLS": {"tls.crt": "certificate\n", "tls.key": "key\n"}, "storage": {"username": "ACCESS", "password": checks.KEY},
                   "redisTLS": {"tls.crt": self.cert, "tls.key": self.key}, "trust": {"ca.crt": self.trust},
                   "west-kubeconfig": {"kubeconfig": "{}"}}
        secrets.update(change)
        book = Runbook(programs=self.folder, visible=("artifacts", "externalDiffs"))
        book.ask(main.runbook, "program", UNIT, secrets=secrets,
                 secret_outputs=("databasePassword", "redisPassword", "objectStorageConnection", "backupStorageConfig"),
                 inputs={"cluster": {"kubeconfig": "${WEST_KUBECONFIG_FILE}"},
                         "values": {"bucketPrefix": prefix, "gateway": self.address},
                         "objects": {"artifacts": "Bucket/gitlab-artifacts", "externalDiffs": "Bucket/gitlab-externaldiffs"}})
        return book

    def follow(self, book, **how):
        (self.folder / "state").write_text(json.dumps(self.state))
        failed = book.follow(**how)
        shown = "".join(text for _, text in book.printed)
        for secret in (checks.DATABASE, checks.REDIS, checks.KEY):
            self.assertNotIn(secret, shown)
        self.assertEqual({}, self.stored)
        return failed

    def test_the_same_as_the_program(self):
        fake = self.folder / "bootwright"
        fake.write_text("""#!%s
import json, pathlib, sys
words = sys.argv[1:]
if words[0] == "context":
    sys.exit(print("0123456789abcdef"))
name, file = words[words.index("--name") + 1], pathlib.Path(%r)
kept = json.loads(file.read_text()) if file.exists() else {}
for place, word in enumerate(words):
    if word == "--part":
        kept.setdefault(name, {})[words[place + 1]] = pathlib.Path(words[place + 3]).read_text()
file.write_text(json.dumps(kept))
""" % (sys.executable, str(self.folder / "kept")))
        fake.chmod(0o755)
        book = self.book()
        self.assertEqual([], self.follow(book, times=2, shells=True), book.printed)
        self.assertEqual(self.buckets, {path.split("/")[1] for path in self.gone})
        kept = json.loads((self.folder / "kept").read_text())
        call = FakeCall("program", UNIT, secrets={"storage": {"username": "ACCESS", "password": checks.KEY}})
        login = (call.secret("storage", "username"), call.secret("storage", "password"))
        self.assertEqual({
            "databasePassword": {"password": checks.DATABASE, "client.crt": "certificate\n", "client.key": "key\n", "ca.crt": self.trust},
            "redisPassword": {"password": checks.REDIS},
            "objectStorageConnection": {"connection": main.connection(login, self.address)},
            "backupStorageConfig": {"config": main.BACKUP % (*login, self.address, self.address)}},
            {name.rpartition("/")[2]: parts for name, parts in kept.items()})

    def test_other_values_give_the_same_blocks(self):
        self.assertEqual(self.book().blocks, self.book("git-two", database={"username": "gitlab", "password": "other-password"}).blocks)

    def failed(self, book=None):
        found = dict(self.follow(book or self.book()))
        self.assertEqual(1, len(found), found)
        return next(iter(found.items()))

    def test_postgresql(self):
        for said, change in (("password authentication failed", {"password": "other"}), ("btree_gist is missing", {"extensions": "plpgsql\namcheck"})):
            with self.subTest(said):
                before = {name: (self.folder / name).read_text() for name in change}
                for name, text in change.items():
                    (self.folder / name).write_text(text)
                title, text = self.failed()
                self.assertEqual("Check PostgreSQL", title)
                self.assertIn(said, text)
                for name, text in before.items():
                    (self.folder / name).write_text(text)
        # The server ends the connection after the last row.
        (self.folder / "psql").write_text("#!/bin/sh\ncat %s/extensions\nexit 2\n" % self.folder)
        self.assertIn("complete is missing", self.failed()[1])
        (self.folder / "kubectl").write_text("#!/bin/sh\nexit 0\n")
        self.assertIn("is missing", dict(self.follow(self.book()))["Check PostgreSQL"])

    def test_redis(self):
        for said, state, change in (("WRONGPASS", {"redis": "other"}, {}), ("It says: PONG", {"redis": ""}, {}),
                                    ("Could not connect", {"redis": None}, {}), ("ostname mismatch", {}, {"redisTLS": {"tls.crt": self.other, "tls.key": self.key}})):
            with self.subTest(said):
                before = dict(self.state)
                self.state.update(state)
                title, text = self.failed(self.book(**change))
                self.assertEqual("Check Redis", title)
                self.assertIn(said, text)
                self.state = before

    def test_buckets(self):
        def get(answer):
            return lambda method, path: answer if method == "GET" else None

        for said, change in (
                ("answers PUT with status 403", {"login": ("ACCESS", "other")}),
                ("gitlab-externaldiffs does not work: the gateway answers PUT with status 404", {"buckets": {"gitlab-artifacts"}}),
                ("answers GET with status 500", {"change": get((500, {}, b""))}), ("answers GET with status 302", {"change": get((302, {}, b""))}),
                ("gives another content", {"change": get((200, {}, b"other"))}), ("certificate verify failed", {"trust": self.cert})):
            with self.subTest(said):
                before = {name: getattr(self, name) for name in change}
                for name, value in change.items():
                    setattr(self, name, value)
                title, text = self.failed()
                self.assertEqual("Check the buckets", title)
                self.assertIn(said, text)
                for name, value in before.items():
                    setattr(self, name, value)
        self.gateway.stop()
        self.assertIn("Connection refused", self.failed()[1])


if __name__ == "__main__":
    unittest.main()
