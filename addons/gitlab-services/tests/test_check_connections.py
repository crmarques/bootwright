"""The check of the services of GitLab, against a fake database client, Redis and object gateway on this host.

Proves: ADDONS-37, ADDONS-44 (gitlab-services), SECRETS-1, TRUST-7.
"""

import importlib.util
import io
import os
import pathlib
import shutil
import socketserver
import ssl
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parents[2] / "runtime" / "tests"), str(HERE.parent)]
from support import Server, certificate  # noqa: E402

from bootwright.call import Failure, NoAnswer  # noqa: E402
from bootwright.testing import FakeCall, Runbook  # noqa: E402

described = importlib.util.spec_from_file_location("main", str(HERE.parent / "programs" / "check-connections.py"))
main = importlib.util.module_from_spec(described)
described.loader.exec_module(main)

DATABASE, REDIS, KEY = "database-password'$x", "redis password", "example/secret+key"
# `exec` runs the command here, where `psql` is the fake below. `port-forward` names the port of the fake Redis.
CLIENT = """#!/bin/sh
shift 2
if [ "$1" = exec ]; then
  [ "$2 $3 $4 $5 $6" = "-i -n gitlab-services statefulset/postgres --" ] || exit 9
  shift 6
  exec "$@"
fi
[ "$*" = "-n gitlab-services port-forward --address=127.0.0.1 service/redis :6379" ] || exit 9
cat %s/forward
exec sleep 60
"""
PSQL = """#!%s
import os, re, sys
folder, info = %r, dict(one.split("=", 1) for one in sys.argv[-1].split())
wanted = {"host": "postgres.gitlab-services.svc", "dbname": "gitlabhq_production", "user": "gitlab", "sslmode": "verify-full", "sslrootcert": "/trust/ca.crt"}
assert wanted.items() <= info.items()
assert os.stat(info["sslkey"]).st_mode & 0o077 == 0
same = lambda name, text: open(folder + "/" + name).read() == text
if not (same("password", os.environ["PGPASSWORD"]) and same("client.crt", open(info["sslcert"]).read()) and same("client.key", open(info["sslkey"]).read())):
    print('psql: error: FATAL:  password authentication failed for user "gitlab"', file=sys.stderr)
    sys.exit(2)
print(open(folder + "/extensions").read())
"""


class Redis(socketserver.ThreadingTCPServer):
    allow_reuse_address = daemon_threads = True

    def __init__(self, key, cert):
        self.password, self.closes = REDIS, False
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.load_cert_chain(cert, key)
        outer = self

        class Handler(socketserver.StreamRequestHandler):
            def handle(self):
                try:
                    with context.wrap_socket(self.request, server_side=True) as connection, connection.makefile("rb") as words:
                        login = not outer.password
                        while not outer.closes:
                            count = words.readline()
                            if not count:
                                return
                            asked = [words.read(int(words.readline()[1:]) + 2)[:-2].decode() for _ in range(int(count[1:]))]
                            answer = "+PONG"
                            if asked[0] == "AUTH":
                                login = login or asked[1] == outer.password
                                answer = "+OK" if login else "-WRONGPASS invalid username-password pair or user is disabled."
                            elif not login:
                                answer = "-NOAUTH Authentication required."
                            connection.sendall(answer.encode() + b"\r\n")
                except OSError:
                    pass

        super().__init__(("127.0.0.1", 0), Handler)
        threading.Thread(target=self.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()


class Services(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.gateway_pair = certificate(folder.name)
        cls.redis_pair = certificate(folder.name, "redis.gitlab-services.svc")
        cls.other_pair = certificate(folder.name, "redis.example.com")

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        (self.folder / "tmp").mkdir()
        for name, text in (("oc", CLIENT % self.folder), ("psql", PSQL % (sys.executable, str(self.folder)))):
            (self.folder / name).write_text(text)
            (self.folder / name).chmod(0o755)
        for name, text in (("password", DATABASE), ("client.crt", "certificate\n"), ("client.key", "key\n"),
                           ("extensions", "plpgsql\namcheck\nbtree_gist\npg_trgm")):
            (self.folder / name).write_text(text)
        self.log = io.StringIO()
        for patch in (mock.patch.dict(os.environ, PATH="%s:/usr/bin" % self.folder, TMPDIR=str(self.folder / "tmp")),
                      mock.patch.object(sys, "stderr", self.log)):
            patch.start()
            self.addCleanup(patch.stop)
        self.redis(self.redis_pair)
        self.stored, self.gone, self.buckets = {}, [], {"gitlab-artifacts", "gitlab-externaldiffs"}
        self.gateway = Server(self.answer, *self.gateway_pair)
        self.addCleanup(self.gateway.stop)
        self.login, self.change = ("ACCESS", KEY), None

    def redis(self, pair):
        self.server = Redis(*pair)
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        (self.folder / "forward").write_text("Forwarding from 127.0.0.1:%d -> 6379\n" % self.server.server_address[1])

    def answer(self, handler, method, path, body):
        """The object gateway. It takes only a request whose signature it finds itself."""
        host, now = handler.headers["Host"], handler.headers["x-amz-date"]
        if handler.headers["Authorization"] != main.probe.signed(method, host, path, body, self.login, now)["Authorization"]:
            return 403, {}, b"<Error><Code>SignatureDoesNotMatch</Code></Error>"
        if path.split("/")[1] not in self.buckets:
            return 404, {}, b"<Error><Code>NoSuchBucket</Code></Error>"
        if self.change:
            changed = self.change(method, path)
            if changed:
                return changed
        if method == "PUT":
            self.stored[path] = body
        elif method == "DELETE":
            self.gone.append(path)
            return (204 if self.stored.pop(path, None) else 404), {}, b""
        return 200, {}, self.stored[path]

    def call(self, **change):
        secrets = {"database": {"username": "gitlab", "password": DATABASE}, "administrator": {"token": "administrator"}, "redis": {"token": REDIS},
                   "clientTLS": {"tls.crt": "certificate\n", "tls.key": "key\n"}, "storage": {"username": "ACCESS", "password": KEY},
                   "trust": {"ca.crt": "".join(pathlib.Path(pair[1]).read_text() for pair in (self.gateway_pair, self.redis_pair, self.other_pair))}}
        secrets.update(change)
        return FakeCall("program", "AddonBinding/gitlab-services on KubernetesCluster/west", secrets=secrets, tools={"oc": str(self.folder / "oc")},
                        inputs={"cluster": {"kubeconfig": "/private/kubeconfig"},
                                "values": {"bucketPrefix": "gitlab", "gateway": "localhost:%d" % self.gateway.server_port},
                                "objects": {"artifacts": "Bucket/gitlab-artifacts", "externalDiffs": "Bucket/gitlab-externaldiffs"}})

    def refused(self, code, words, kind=Failure, **change):
        call = self.call(**change)
        with self.assertRaises(kind) as raised:
            main.program(call)
        self.assertEqual(code, raised.exception.code)
        self.assertIn(words, raised.exception.message)
        self.assertEqual({}, call.kept)
        self.nothing_secret(call, raised.exception.message + raised.exception.detail)
        self.assertEqual({}, self.stored)

    def nothing_secret(self, call, text=""):
        for secret in (DATABASE, REDIS, KEY):
            self.assertNotIn(secret, self.log.getvalue() + text + " ".join(call.steps))
        self.assertEqual([], os.listdir(str(self.folder / "tmp")))

    def test_the_good_way(self):
        call = self.call()
        main.program(call)
        given = {name: {part: pathlib.Path(file).read_text() for part, file in parts.items()} for name, parts in call.kept.items()}
        self.assertEqual({"password": DATABASE, "client.crt": "certificate\n", "client.key": "key\n", "ca.crt": call.secret("trust")},
                         given["databasePassword"])
        self.assertEqual({"password": REDIS}, given["redisPassword"])
        address = "localhost:%d" % self.gateway.server_port
        self.assertEqual('provider: "AWS"\nregion: "us-east-1"\naws_access_key_id: "ACCESS"\naws_secret_access_key: "%s"\n'
                         'endpoint: "https://%s"\npath_style: true\naws_signature_version: 4\n' % (KEY, address),
                         given["objectStorageConnection"]["connection"])
        self.assertIn("access_key = ACCESS\nsecret_key = %s\nhost_base = %s\n" % (KEY, address), given["backupStorageConfig"]["config"])
        self.assertEqual({}, self.stored)
        self.assertEqual(self.buckets, {path.split("/")[1] for path in self.gone})
        self.nothing_secret(call)
        main.remove(call)

    def test_input(self):
        self.refused("input.invalid", "must be `gitlab`", database={"username": "git", "password": "x"})
        call = self.call()
        call.inputs["objects"]["externalDiffs"] = "Bucket/gitlab-external-diffs"
        with self.assertRaises(Failure) as raised:
            main.program(call)
        self.assertIn("`externalDiffs` is `gitlab-external-diffs` and not `gitlab-externaldiffs`", raised.exception.message)
        self.assertEqual([], self.gateway.requests)

    def test_database(self):
        self.refused("addons.not-ready", "password authentication failed", database={"username": "gitlab", "password": "wrong"})
        (self.folder / "extensions").write_text("plpgsql\namcheck")
        self.refused("addons.not-ready", "lacks the extensions btree_gist, pg_trgm")
        (self.folder / "psql").unlink()
        self.refused("addons.not-ready", "psql")

    def test_no_answer_of_the_database_is_no_success(self):
        (self.folder / "oc").write_text("#!/bin/sh\nexit 0\n")
        self.refused("addons.not-ready", "no answer")

    def test_redis(self):
        self.refused("addons.not-ready", "WRONGPASS", redis={"token": "other"})
        self.server.password = ""
        self.refused("addons.not-ready", "does not refuse a client without a password")
        self.server.closes = True
        self.refused("safety.unknown", "answer", NoAnswer)

    def test_the_certificate_that_redis_really_shows(self):
        self.redis(self.other_pair)
        self.refused("trust.tls-verification-failed", "Hostname mismatch")

    def test_no_way_to_redis(self):
        (self.folder / "forward").write_text("error: unable to forward port because pod is not running\n")
        self.refused("safety.unknown", "pod is not running", NoAnswer)

    def test_buckets(self):
        self.refused("build.failed", "the login is refused", storage={"username": "ACCESS", "password": "other"})
        self.buckets = {"gitlab-artifacts"}
        self.refused("build.failed", "/gitlab-externaldiffs/")

    def test_a_probe_is_deleted_also_after_a_failure(self):
        self.change = lambda method, path: (400, {}, b"") if method == "GET" else None
        self.refused("build.failed", "status 400")
        self.change = lambda method, path: (200, {}, b"other") if method == "GET" else None
        self.refused("addons.not-ready", "gives another content")
        self.assertEqual(4, len(self.gone))

    @unittest.skipUnless(shutil.which("curl"), "`curl` is not installed")
    def test_curl_signs_alike(self):
        path = "/gitlab-artifacts/bootwright-probe-1"
        subprocess.run(["curl", "--silent", "--noproxy", "*", "--cacert", self.gateway_pair[1], "--aws-sigv4", "aws:amz:us-east-1:s3",
                        "--user", "ACCESS:" + KEY, "--request", "DELETE", self.gateway.url + path], check=True, capture_output=True)
        method, asked, headers, _ = self.gateway.requests[0]
        self.assertEqual(("DELETE", path), (method, asked))
        ours = main.probe.signed("DELETE", headers["Host"], path, b"", self.login, headers["X-Amz-Date"])
        self.assertEqual(headers["Authorization"], ours["Authorization"])


if __name__ == "__main__":
    unittest.main()
