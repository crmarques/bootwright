"""What must be right before GitLab starts, and the values that it reads. By the program, and by hand.

The clusters, the names and the object gateway are fakes on this host. `kubectl` and `openssl` are the real ones.

Proves: GITLAB-37, GITLAB-38, GROUPS-3, TRUST-7, SECRETS-1, ADDONS-37, ADDONS-44 (gitlab), RUNBOOK-7, RUNBOOK-14, RUNBOOK-38, RUNBOOK-40, RUNBOOK-41.
"""

import base64
import io
import json
import os
import pathlib
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parents[2] / "runtime" / "tests"), str(HERE.parent)]
from fake_cluster import CLIENT, Cluster  # noqa: E402
from support import Server, certificate  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/check-server.py")
keys = main.keys

HOST, SHARED, PROBE = "git.example.test", "192.0.2.18", "bootwright-check.apps.%s.example.test"
UNIT, GROUP = "AddonBinding/git-server on ClusterGroup/production", "ClusterGroup/production"
OUTPUTS = ("databaseLogin", "objectStorage", "backupStorage", "encryptionKeys")
PASSWORD, REDIS, KEY, TOKEN = "database-password'$x", "redis password", "example/secret+key", "example-token-" + "x" * 32
INPUTS = {"tls": HOST, "databaseTLS": "postgres.gitlab-system.svc", "redisTLS": "redis.gitlab-system.svc", "clientTLS": "gitlab"}
# As the job of the operator writes it. The key that signs has more than one line.
FILE = keys.document("another-token-" + "x" * 32, "-----BEGIN\nabc\n-----END")
real_names = socket.getaddrinfo


@unittest.skipUnless(CLIENT, "neither `oc` nor `kubectl` is installed")
class Check(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.gateway_pair = certificate(folder.name)
        # Each one signs itself, so it is its own authority.
        cls.pairs = {name: tuple(pathlib.Path(file).read_text() for file in certificate(folder.name, name)) for name in (*INPUTS.values(), "other")}
        cls.trust = pathlib.Path(cls.gateway_pair[1]).read_text() + "".join(cert for _, cert in cls.pairs.values())

    def setUp(self):
        self.folders = [tempfile.TemporaryDirectory() for _ in range(3)]
        for folder in self.folders:
            self.addCleanup(folder.cleanup)
        self.clusters = {"ocp-%s" % name: Cluster(folder.name, *certificate(folder.name)) for name, folder in zip(("east", "west"), self.folders)}
        for cluster in self.clusters.values():
            self.addCleanup(cluster.server.stop)
        self.stored, self.gone, self.buckets = {}, [], {"gitlab-artifacts", "gitlab-externaldiffs"}
        self.gateway = Server(self.answer, *self.gateway_pair)
        self.addCleanup(self.gateway.stop)
        self.names = {HOST: [SHARED], PROBE % "ocp-east": ["198.51.100.1"], PROBE % "ocp-west": ["198.51.100.2"]}
        self.login, self.change, self.log = ("ACCESS", KEY), None, io.StringIO()
        self.values = {"host": HOST, "address": SHARED, "bucketPrefix": "gitlab", "gateway": "localhost:%d" % self.gateway.server_port}
        self.secrets = {"encryptionKey": {"token": TOKEN}, "database": {"token": PASSWORD}, "redis": {"token": REDIS},
                        "storage": {"username": "ACCESS", "password": KEY}, "trustBundle": {"ca.crt": self.trust},
                        **{name: self.pair(server) for name, server in INPUTS.items()}}
        self.primary, self.target, self.ingress, self.domain = "ocp-east", GROUP, None, True
        for patch in (mock.patch.dict(os.environ, HOME=self.folders[2].name, KUBECACHEDIR=self.folders[2].name),
                      mock.patch.object(sys, "stderr", self.log), mock.patch.object(socket, "getaddrinfo", self.resolve)):
            patch.start()
            self.addCleanup(patch.stop)

    def pair(self, name, key=None):
        return {"tls.crt": self.pairs[name][1], "tls.key": self.pairs[key or name][0]}

    def resolve(self, name, port, *more, **words):
        if name in ("localhost", "127.0.0.1"):
            return real_names(name, port, *more, **words)
        if name not in self.names:
            raise socket.gaierror(-2, "Name or service not known")
        return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (address, port)) for address in self.names[name]]

    def answer(self, handler, method, path, body):
        """The object gateway. It takes only a request whose signature it finds itself."""
        host, now = handler.headers["Host"], handler.headers["x-amz-date"]
        if handler.headers["Authorization"] != main.probe.signed(method, host, path, body, self.login, now)["Authorization"]:
            return 403, {}, b"<Error><Code>SignatureDoesNotMatch</Code></Error>"
        if path.split("/")[1] not in self.buckets:
            return 404, {}, b"<Error><Code>NoSuchBucket</Code></Error>"
        changed = self.change and self.change(method)
        if changed:
            return changed
        if method == "PUT":
            self.stored[path] = body
        elif method == "DELETE":
            self.gone.append(path)
            return (204 if self.stored.pop(path, None) else 404), {}, b""
        return 200, {}, self.stored[path]

    def request(self, logins):
        """The input of both ways. A cluster that is lost has no login here."""
        spec = {"endpoints": {"ingress": {"address": self.ingress}}} if self.ingress else {}
        objects = {"KubernetesCluster/" + name: {"spec": spec, "facts": {"appsDomain": "apps.%s.example.test" % name} if self.domain else {}}
                   for name in self.clusters}
        objects[GROUP] = {"spec": {"clusterRefs": sorted(self.clusters), "primaryRef": self.primary}}
        return {"objects": objects, "inputs": {
            "target": self.target, "values": self.values, "clusters": {"KubernetesCluster/" + name: {"kubeconfig": logins(name)} for name in self.clusters},
            "objects": {"artifacts": "Bucket/gitlab-artifacts", "externalDiffs": "Bucket/gitlab-externaldiffs"}}}

    def check(self):
        self.call = FakeCall("program", UNIT, secrets=self.secrets, tools={"oc": CLIENT}, **self.request(lambda name: self.clusters[name].kubeconfig))
        main.program(self.call)
        self.quiet(" ".join(self.call.steps))
        return {name: {part: pathlib.Path(file).read_text() for part, file in parts.items()} for name, parts in self.call.kept.items()}

    def quiet(self, text):
        for secret in (PASSWORD, REDIS, KEY, TOKEN, "PRIVATE KEY", "value-of", keys.document(TOKEN, "").split()[2]):
            self.assertNotIn(secret, self.log.getvalue() + text)
        self.assertEqual({}, self.stored)

    def refused(self, code, words):
        with self.assertRaises(Failure) as raised:
            self.check()
        self.assertEqual(code, raised.exception.code)
        self.assertIn(words, raised.exception.message)
        self.assertEqual({}, self.call.kept)
        self.quiet(raised.exception.message + raised.exception.detail)

    def has(self, name, text):
        self.clusters[name].put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": main.KEYS, "namespace": main.SPACE},
                                 "data": {keys.FILE: base64.b64encode(text if isinstance(text, bytes) else text.encode()).decode()}})

    def with_change(self, change):
        """One planted mistake. A value of a dict changes only this part."""
        before = {name: getattr(self, name) for name in change}
        for name, value in change.items():
            setattr(self, name, dict(before[name], **value) if isinstance(value, dict) else value)
        return before

    # What goes wrong in both ways: the title of the page, what the page says, the code and words of the program, the change.
    def mistakes(self):
        def get(answer):
            return lambda method: answer if method == "GET" else None

        tls, dns, buckets = "Check the certificates", "Check the DNS record", "Check the buckets"
        trust, wrong = "trust.tls-verification-failed", "input.invalid"
        only = {"trustBundle": {"ca.crt": self.trust.replace(self.pairs[HOST][1], "")}}
        return [
            (tls, "ostname mismatch", trust, "`tls` cannot be used for %s with `trustBundle`: Hostname mismatch" % HOST, {"secrets": {"tls": self.pair("other")}}),
            (tls, "self-signed certificate", trust, "`tls` cannot be used", {"secrets": only}),
            (tls, "does not fit its key", trust, "does not fit its key", {"secrets": {"tls": self.pair(HOST, "other")}}),
            (tls, "ostname mismatch", trust, "`databaseTLS` cannot be used for postgres.gitlab-system.svc", {"secrets": {"databaseTLS": self.pair("other")}}),
            (tls, "ostname mismatch", trust, "`redisTLS` cannot be used for redis.gitlab-system.svc", {"secrets": {"redisTLS": self.pair("other")}}),
            (tls, "must be gitlab. It is other", wrong, "must be `gitlab`. It is `other`", {"secrets": {"clientTLS": self.pair("other")}}),
            (tls, "does not fit its key", trust, "`clientTLS` cannot be used for the database", {"secrets": {"clientTLS": self.pair("gitlab", "other")}}),
            (dns, "leads to another place", wrong, "leads to 192.0.2.81 and not to 192.0.2.18, the input `address`", {"names": {HOST: ["192.0.2.81"]}}),
            # The cluster itself is wrong when a load balancer stands before it, and so is half of the clients.
            (dns, "leads to another place", wrong, "leads to 198.51.100.1 and not to 192.0.2.18", {"names": {HOST: ["198.51.100.1"]}}),
            (dns, "leads to another place", wrong, "leads to 192.0.2.18, 192.0.2.81", {"names": {HOST: [SHARED, "192.0.2.81"]}}),
            (dns, "has no address", wrong, "leads to no address", {"names": {HOST: []}}),
            (buckets, "answers PUT with status 403", "build.failed", "the login is refused", {"login": ("ACCESS", "other")}),
            (buckets, "gitlab-externaldiffs does not work", "build.failed", "/gitlab-externaldiffs/", {"buckets": {"gitlab-artifacts"}}),
            (buckets, "answers GET with status 400", "build.failed", "status 400", {"change": get((400, {}, b""))}),
            (buckets, "gives another content", "addons.not-ready", "gives another content", {"change": get((200, {}, b"other"))})]

    def test_each_mistake(self):
        for number, (_, _, code, words, change) in enumerate(self.mistakes()):
            with self.subTest(number=number, words=words):
                before = self.with_change(change)
                self.refused(code, words)
                self.with_change(before)
        self.check()

    def test_what_gitlab_reads(self):
        given = self.check()
        self.assertEqual(set(OUTPUTS), set(given))
        self.assertEqual({"password": PASSWORD, "client.crt": self.pairs["gitlab"][1], "client.key": self.pairs["gitlab"][0], "ca.crt": self.trust},
                         given["databaseLogin"])
        address = self.values["gateway"]
        self.assertEqual('provider: "AWS"\nregion: "us-east-1"\naws_access_key_id: "ACCESS"\naws_secret_access_key: "%s"\n'
                         'endpoint: "https://%s"\npath_style: true\naws_signature_version: 4\n' % (KEY, address), given["objectStorage"]["connection"])
        self.assertIn("access_key = ACCESS\nsecret_key = %s\nhost_base = %s\n" % (KEY, address), given["backupStorage"]["config"])
        self.assertEqual(self.buckets, {path.split("/")[1] for path in self.gone})
        main.remove(self.call)

    def test_input(self):
        self.values["bucketPrefix"] = "git"
        self.refused("input.invalid", "`externalDiffs` is `gitlab-externaldiffs` and not `git-externaldiffs`")
        self.values["bucketPrefix"] = "gitlab"
        self.secrets["encryptionKey"] = {"token": "short"}
        self.refused("input.invalid", "`encryptionKey` is shorter than 32 characters")
        self.assertEqual([], self.gateway.requests)

    def test_without_a_load_balancer_the_name_leads_to_the_primary(self):
        del self.values["address"]
        self.refused("input.invalid", "leads to 192.0.2.18 and not to 198.51.100.1, the address for applications of `KubernetesCluster/ocp-east`")
        self.names[HOST] = ["198.51.100.1"]
        self.check()
        # A person moved GitLab to the other member, and DNS still leads to the old one.
        self.primary = "ocp-west"
        self.refused("input.invalid", "not to 198.51.100.2")
        self.names[HOST] = ["198.51.100.2"]
        self.check()
        self.target = "KubernetesCluster/ocp-west"
        self.check()

    def test_no_answer_is_no_success(self):
        del self.values["address"]
        # Neither the name nor its counterpart is known: two empty answers are not the same address.
        self.names = {}
        self.refused("input.invalid", "leads to no address")
        self.names, self.domain = {HOST: [SHARED]}, False
        self.refused("input.invalid", "any known address")
        self.ingress = SHARED
        self.check()

    def test_the_keys_come_from_the_token(self):
        text = self.check()["encryptionKeys"][keys.FILE]
        names = ["secret_key_base", "otp_key_base", "db_key_base", "encrypted_settings_key_base", "openid_connect_signing_key",
                 "active_record_encryption_primary_key", "active_record_encryption_deterministic_key", "active_record_encryption_key_derivation_salt"]
        self.assertEqual(names, re.findall(r"^  (\w+):", text, re.M))
        self.assertEqual(4, len(set(re.findall(r"^  \w+: ([0-9a-f]{128})$", text, re.M))))
        self.assertEqual(3, len(set(re.findall(r"^(?:  \w+:|    -) ([A-Za-z0-9]{32})$", text, re.M))))
        signing = "\n".join(line[4:] for line in text.split("\n") if line.startswith("    ") and not line.startswith("    - "))
        self.assertIn("2048 bit", subprocess.run(["openssl", "pkey", "-noout", "-text"], input=signing, capture_output=True, text=True, check=True).stdout)

        def stays(one):
            return re.sub(r"(?m)^    [^-\n].*\n|^    -----.*\n", "", one)

        # Everything was lost. Only the key that nothing stored needs is another one.
        again = self.check()["encryptionKeys"][keys.FILE]
        self.assertNotEqual(text, again)
        self.assertEqual(stays(text), stays(again))
        self.assertNotIn("BEGIN", stays(text))
        self.secrets["encryptionKey"] = {"token": TOKEN + "y"}
        self.assertNotEqual(stays(text), stays(self.check()["encryptionKeys"][keys.FILE]))

    def test_the_keys_that_a_member_has_win(self):
        # After an upgrade the operator adds a field of its own. No token gives it.
        self.has("ocp-west", FILE + "\n  added: west")
        self.assertEqual({keys.FILE: FILE + "\n  added: west"}, self.check()["encryptionKeys"])
        # The primary has all that the others have, and more.
        self.has("ocp-west", FILE + "\n")
        self.has("ocp-east", FILE + "\n  added: east")
        self.assertEqual({keys.FILE: FILE + "\n  added: east"}, self.check()["encryptionKeys"])

    # What the primary and the other member have, and what both ways say. Nothing of it may be written over.
    LOSSES = [
        (FILE, FILE + "\n  added: value-of-west", "`ocp-west` has `added`, which `ocp-east` lacks"),
        (FILE + "\n  added:\n    - value-of-east", FILE + "\n  added:\n    - value-of-east\n    - value-of-west", "`ocp-west` has `added`"),
        (FILE, FILE.replace("db_key_base: ", "db_key_base: value-of-west"), "`ocp-west` has `db_key_base`"),
        ("production: {}", None, "of `ocp-east` lacks `secret_key_base`, `otp_key_base`"),
        (FILE, "production: {}", "of `ocp-west` lacks `secret_key_base`"),
        (None, "", "of `ocp-west` lacks `secret_key_base`"),
        (None, FILE.replace("  otp_key_base: ", "  otp_key_base:\n  other: "), "of `ocp-west` lacks `otp_key_base`"),
        (None, FILE.encode("utf-16"), "of `ocp-west` lacks `secret_key_base`")]

    def lose(self, east, west, words):
        for cluster, text in zip(self.clusters, (east, west)):
            self.clusters[cluster].objects.clear()
            if text is not None:
                self.has(cluster, text)
        return words.replace("`ocp-", "`KubernetesCluster/ocp-")

    def test_no_keys_are_written_over(self):
        for number, one in enumerate(self.LOSSES):
            with self.subTest(number=number, words=one[2]):
                self.refused("build.failed", self.lose(*one))
        # A person named the other member. Now it counts first, and the old one has a key of its own.
        self.clusters["ocp-west"].objects.clear()
        self.has("ocp-west", FILE)
        self.has("ocp-east", FILE + "\n  added: value-of-east")
        self.primary = "ocp-west"
        self.refused("build.failed", "`KubernetesCluster/ocp-east` has `added`, which `KubernetesCluster/ocp-west` lacks")

    def test_a_silent_member_gets_no_other_keys(self):
        busy = 403, {"Content-Type": "application/json"}, b'{"kind": "Status", "apiVersion": "v1", "status": "Failure", "code": 403, "reason": "Forbidden"}'
        self.clusters["ocp-west"].broken = [("GET", busy)] * 20
        with self.assertRaises(Failure):
            self.check()
        self.assertEqual({}, self.call.kept)
        # Not even when the primary has keys: the other one can have more.
        self.has("ocp-east", FILE)
        self.clusters["ocp-west"].broken = [("GET", busy)] * 20
        with self.assertRaises(Failure):
            self.check()
        # One that is lost is not among the clusters.
        del self.clusters["ocp-west"]
        self.check()

    @unittest.skipUnless(shutil.which("curl"), "`curl` is not installed")
    def test_curl_signs_alike(self):
        path = "/gitlab-artifacts/bootwright-probe-1"
        subprocess.run(["curl", "--silent", "--noproxy", "*", "--cacert", self.gateway_pair[1], "--aws-sigv4", "aws:amz:us-east-1:s3",
                        "--user", "ACCESS:" + KEY, "--request", "DELETE", self.gateway.url + path], check=True, capture_output=True)
        method, asked, headers, _ = self.gateway.requests[0]
        self.assertEqual(("DELETE", path), (method, asked))
        ours = main.probe.signed("DELETE", headers["Host"], path, b"", self.login, headers["X-Amz-Date"])
        self.assertEqual(headers["Authorization"], ours["Authorization"])

    # --- By hand ---

    def book(self):
        """Only `getent` is not the real program."""
        folder = pathlib.Path(self.folders[2].name)
        found = "".join("%s) printf '%s STREAM x\\n' ;;\n" % (name, " STREAM x\\n".join(one)) for name, one in {**self.names, SHARED: [SHARED]}.items() if one)
        (folder / "getent").write_text("#!/bin/sh\ncase $2 in\n%s*) exit 2 ;;\nesac\n" % found)
        (folder / "getent").chmod(0o755)
        if not shutil.which("kubectl") and not (folder / "kubectl").exists():
            (folder / "kubectl").symlink_to(CLIENT)
        book = Runbook(programs=folder, visible=("target", "artifacts", "externalDiffs"))
        logins = {name: {"kubeconfig": pathlib.Path(cluster.kubeconfig).read_text()} for name, cluster in self.clusters.items()}
        book.ask(main.runbook, "program", UNIT, secrets={**self.secrets, **logins}, secret_outputs=OUTPUTS,
                 **self.request(lambda name: "${%s_FILE}" % name.upper().replace("-", "_")))
        return book

    def follow(self, **how):
        """The blocks that failed, and what the core would keep."""
        folder = pathlib.Path(self.folders[2].name)
        kept = folder / "kept"
        kept.unlink(missing_ok=True)
        (folder / "bootwright").write_text("""#!%s
import json, pathlib, sys
words = sys.argv[1:]
if words[0] == "context":
    sys.exit(print("0123456789abcdef"))
name, file = words[words.index("--name") + 1], pathlib.Path(%r)
kept = json.loads(file.read_text()) if file.exists() else {}
for place, word in enumerate(words):
    if word == "--part":
        kept.setdefault(name.rpartition("/")[2], {})[words[place + 1]] = pathlib.Path(words[place + 3]).read_text()
file.write_text(json.dumps(kept))
""" % (sys.executable, str(kept)))
        (folder / "bootwright").chmod(0o755)
        book = self.book()
        failed = dict(book.follow(**how))
        self.quiet("".join(text for _, text in book.printed))
        return failed, json.loads(kept.read_text()) if kept.exists() else {}

    def test_by_hand_the_same_as_the_program(self):
        for name in ("", "ocp-west", "ocp-east"):
            with self.subTest(name):
                if name:
                    self.has(name, FILE + "\n  added: both\n")
                failed, kept = self.follow(times=1 if name else 2, shells=not name)
                self.assertEqual({}, failed)
                want = self.check()
                for one in (kept, want):  # the key that is a new one each time
                    one["encryptionKeys"][keys.FILE] = re.sub(r"(?m)^    [^-\n].*\n|^    -----.*\n", "", one["encryptionKeys"][keys.FILE])
                self.assertEqual(want, kept)

    def test_by_hand_each_mistake(self):
        for number, (title, said, _, _, change) in enumerate(self.mistakes()):
            with self.subTest(number=number, said=said):
                before = self.with_change(change)
                failed, _ = self.follow()
                self.assertEqual([title], list(failed), failed)
                self.assertIn(said, failed[title])
                self.with_change(before)

    def test_by_hand_no_keys_are_written_over(self):
        for one in (self.LOSSES[0], self.LOSSES[5]):  # the page runs the same file as the program
            with self.subTest(words=one[2]):
                words = self.lose(*one)
                failed, kept = self.follow(times=1, shells=False)
                self.assertEqual(["Save the keys of GitLab"], list(failed), failed)
                self.assertIn(words, failed["Save the keys of GitLab"])
                self.assertNotIn("encryptionKeys", kept)
        # A member that gives no answer can have more.
        self.lose(FILE, FILE, "")
        self.clusters["ocp-west"].broken = [("GET", (403, {"Content-Type": "application/json"}, b"{}"))] * 20
        failed, kept = self.follow(times=1, shells=False)
        self.assertEqual(["Save the keys of GitLab"], list(failed), failed)
        self.assertNotIn("encryptionKeys", kept)

    def test_by_hand_the_other_cases(self):
        self.secrets["encryptionKey"] = {"token": "short"}
        self.assertIn("shorter than 32", self.follow()[0]["Save the keys of GitLab"])
        self.secrets["encryptionKey"] = {"token": TOKEN}
        del self.values["address"]
        self.assertIn("Check the DNS record", self.follow()[0])
        self.names[HOST] = self.names[PROBE % "ocp-east"]
        self.assertEqual({}, self.follow()[0])

    def test_other_values_give_the_same_blocks(self):
        one = self.book().blocks
        self.values["bucketPrefix"], self.secrets["database"] = "git-two", {"token": "other-password"}
        self.assertEqual(one, self.book().blocks)

    def test_the_shell(self):
        self.book().check_shell(self)


if __name__ == "__main__":
    unittest.main()
