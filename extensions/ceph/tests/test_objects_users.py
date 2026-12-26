"""Users and buckets: keys that nobody sees, signed requests, and things of others."""

import json
import pathlib
import sys
import threading
import time
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_case  # noqa: E402

import objects_fake as fake  # noqa: E402
import objects_input as given  # noqa: E402

from bootwright import ssh  # noqa: E402
from lib import s3, users  # noqa: E402

USER, BUCKET = "ObjectUser/backup", "Bucket/backups"
SECOND = {"access_key": "SECOND", "secret_key": "second-secret"}


class Contents(objects_case.Case):
    def setUp(self):
        super().setUp()
        self.assertEqual([self.answer(name) for name in (USER, BUCKET)], ["absent", "absent"])
        self.assertEqual(self.ran("radosgw-admin"), [], "a read made pools")
        state = self.ceph.state
        for kind, name in ("realm", "objects"), ("zonegroup", "eu"), ("zone", "main"):
            state[kind][name] = {"id": name}
        state["services"]["rgw.default"] = {"service_type": "rgw", "service_id": "default", "spec": {}}
        for name in ".rgw.root", "main.rgw.meta":
            self.ceph.pool(name, "rgw")
        self.gateway = fake.Gateway(self.ceph)
        self.addCleanup(self.gateway.server_close)
        self.addCleanup(self.gateway.shutdown)
        state["port"] = self.gateway.server_port
        self.save()

    def save(self):
        self.ceph.file.write_text(json.dumps(self.ceph.state))

    def key(self, name="backup"):
        key = self.ceph.load()["users"][name]["keys"][0]
        return {"username": key["access_key"], "password": key["secret_key"]}

    def saved(self):
        return {part: pathlib.Path(path).read_text() for part, path in self.records[USER]["access-key"].items()}

    def test_the_key_goes_only_into_the_output(self):
        # Proves: CEPH-RESOURCES-73, CEPH-198
        self.build(USER)
        self.assertEqual(self.saved(), self.key())
        self.build(BUCKET)
        self.assertEqual(self.ceph.load()["buckets"]["backups"]["owner"], "backup")
        self.assertNoSecret()

    @unittest.skipUnless(objects_case.USER_UNITS, "this account has no systemd")
    def test_the_whole_way_with_real_programs(self):
        # Proves: CEPH-RESOURCES-73, CEPH-RESOURCES-92, CEPH-198
        self.with_real_programs()
        self.ceph.state["services"]["ingress.rgw.default"] = {
            "service_type": "ingress", "service_id": "rgw.default", "spec": {"ssl_key": given.PRIVATE_KEY}}
        self.save()
        self.build(USER, BUCKET)
        self.assertEqual(self.saved(), self.key())
        self.assertIn("make_bucket", self.log.getvalue())
        self.assertIn("radosgw-admin user create --uid=backup", self.log.getvalue())
        self.assertNoSecret()
        self.do(BUCKET, "remove")
        self.do(USER, "remove")
        self.assertEqual(self.ceph.load()["keys"], {})

    def test_an_interruption_before_any_change(self):
        # Proves: CEPH-RESOURCES-73, CEPH-RESOURCES-85, CEPH-RESOURCES-93
        self.assertEqual(self.interrupted(USER, "create", "present"), 2)
        self.assertEqual(self.interrupted(BUCKET, "create", "present"), 2)
        self.interrupted(BUCKET, "remove", "absent")
        self.interrupted(USER, "remove", "absent")
        self.assertEqual((self.ceph.load()["users"], self.ceph.state["buckets"], self.ceph.state["keys"]), ({}, {}, {}))

    def test_a_key_that_was_not_saved_is_given_again(self):
        # Proves: CEPH-RESOURCES-73
        self.build(USER)
        self.records.clear()
        # The core knows that it has no key. It also gives none back when an operator set another one (SECRETS-111).
        self.assertEqual(self.answer(USER), "present")
        self.build(USER)
        self.assertEqual(self.saved(), self.key())

    def test_a_new_key_of_the_operator(self):
        # Proves: CEPH-RESOURCES-97, SECRETS-111
        """The way of the README: a second key pair, then the first one goes, then `secret set`."""
        self.build(USER)
        first = self.ceph.load()["users"]["backup"]["keys"][0]
        found = []
        for keys, record in (([SECOND, first], self.records), ([SECOND], self.records), ([SECOND], {}), ([], {})):
            self.ceph.state["users"]["backup"]["keys"], self.records = keys, record
            self.save()
            answer = self.do(USER, "read")
            found.append((answer.name, answer.reason))
        self.assertEqual(found, [("present", ""), ("partial", "none of its key pairs is the saved one"),
                                 ("present", ""), ("partial", "it has no key pair")])
        self.assertNoSecret(SECOND["secret_key"])

    def test_two_key_pairs_are_not_guessed_about(self):
        # Proves: CEPH-RESOURCES-73
        self.build(USER)
        self.ceph.load()["users"]["backup"]["keys"].append(SECOND)
        self.save()
        self.fails("ceph.command", USER, "create", "2 key pairs")
        self.assertNoSecret()

    def test_a_user_and_a_bucket_of_others(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-93
        self.build(USER)
        self.ceph.state["users"]["other"] = {"user_id": "other", "keys": [{"access_key": "OTHER", "secret_key": "other-secret"}]}
        self.ceph.state["buckets"]["backups"] = {"id": "x", "owner": "other"}
        self.ceph.state["keys"] = {}
        self.save()
        for name in USER, BUCKET:
            self.assertEqual(self.answer(name), "foreign")
            for operation in "create", "remove":
                self.fails("safety.foreign", name, operation)
                self.assertEqual(self.changes, [])

    def test_somebody_is_faster(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-92
        self.build(USER)
        ask = self.gateway.make

        def second(handler):
            self.ceph.load()["buckets"]["backups"] = {"id": "x", "owner": "other"}
            self.save()
            return ask(handler)
        self.gateway.make = second
        self.fails("safety.foreign", BUCKET, "create", "at the same time")
        self.assertNotIn("owner/Bucket/backups", self.ceph.load()["keys"])
        self.assertEqual(self.answer(BUCKET), "foreign")

        self.ceph.state["users"]["backup"]["keys"][0]["access_key"] = "OTHER"
        self.ceph.state["keys"] = {}
        self.save()
        with objects_case.mock.patch.object(users, "find", side_effect=[None]):
            self.fails("safety.foreign", USER, "create", "at the same time")
        self.assertEqual(self.ceph.load()["keys"], {})
        self.assertEqual(self.ceph.state["users"]["backup"]["keys"][0]["access_key"], "OTHER")

        # Another refusal says nothing about others.
        self.ceph.state["users"] = {}
        self.save()
        content = self.ceph.content

        def refuse(argv, kind, verb, *more):
            if (kind, verb) == ("user", "create"):
                raise objects_case.fake.Refused(5, "could not create user: input/output error")
            return content(argv, kind, verb, *more)
        self.ceph.content = refuse
        self.fails("ceph.command", USER, "create", "exit code 5")

    def left(self):
        """Somebody interrupts the removal of the bucket. Its deletion goes on. Gives the id of the bucket."""
        with objects_case.mock.patch.object(ssh.Unit, "wait", side_effect=objects_case.Stopped("by the operator")):
            with self.assertRaises(objects_case.Stopped):
                self.do(BUCKET, "remove")
        return self.ceph.load()["buckets"].get("backups", {}).get("id")

    def test_a_deletion_that_goes_on_does_not_take_the_new_bucket(self):
        # Proves: BUILD-15, CEPH-RESOURCES-93
        """`apply` follows an interrupted `destroy`. The module is repeatable, so the core reads and calls `create`."""
        self.build(USER, BUCKET)
        with self.slow_deletion() as slow:
            old = self.left()
            found = self.do(BUCKET, "read")
            self.assertEqual((found.name, found.reason), ("partial", "Its removal has begun."))
            end = threading.Timer(0.5, slow.unlink)
            end.start()
            self.addCleanup(end.join)
            self.do(BUCKET, "create")
            self.assertFalse(slow.exists(), "`create` did not wait for the deletion")
        self.assertNotIn(self.ceph.load()["buckets"]["backups"]["id"], (old, None))
        self.assertNotIn("removing", self.ceph.state["keys"]["owner/" + BUCKET])
        self.assertEqual(self.answer(BUCKET), "present")

    def test_the_end_of_a_former_deletion_counts_for_nothing(self):
        # Proves: CEPH-RESOURCES-93, CALLS-22
        self.build(USER, BUCKET)
        self.left()
        while "backups" in self.ceph.load()["buckets"]:
            time.sleep(0.02)
        self.do(BUCKET, "remove")
        self.build(BUCKET)
        self.do(BUCKET, "remove")
        self.assertEqual(self.answer(BUCKET), "absent")

    def test_a_user_with_a_bucket_stays(self):
        # Proves: CEPH-RESOURCES-51
        self.build(USER, BUCKET)
        self.ceph.state["buckets"]["made-by-a-client"] = {"id": "y", "owner": "backup"}
        self.save()
        self.do(BUCKET, "remove")
        self.fails("ceph.in-use", USER, "remove", "`made-by-a-client`")
        self.assertEqual(self.changes, [])
        self.assertFalse([argv for argv in self.ceph.commands if "--purge-data" in argv])

    def test_the_request_is_signed_with_the_key_of_the_owner(self):
        # Proves: CEPH-RESOURCES-92
        self.build(USER)
        ask, users = self.gateway.make, {"backup": {"keys": [{"access_key": self.key()["username"], "secret_key": "another"}]}}

        def other_key(handler):
            signed = fake.signer(handler.command, handler.path, handler.headers, users, ["eu"])
            return (200, "") if signed else (403, "<Error><Code>SignatureDoesNotMatch</Code></Error>")
        self.gateway.make = other_key
        self.fails("ceph.command", BUCKET, "create", "status 403 SignatureDoesNotMatch")
        self.assertNoSecret()
        self.gateway.make = ask
        self.build(BUCKET)

    def test_a_gateway_that_does_not_answer_yet(self):
        # Proves: CEPH-RESOURCES-92
        self.build(USER)
        ask, answers = self.gateway.make, [503, 503]

        def busy(handler):
            return (answers.pop(), "") if answers else ask(handler)
        self.gateway.make = busy
        self.build(BUCKET)
        self.assertEqual(len(self.gateway.seen), 3)

    def test_the_other_owner_of_a_bucket_is_named(self):
        # Proves: CEPH-RESOURCES-95
        self.build(USER, BUCKET)
        self.ceph.load()["buckets"]["backups"]["owner"] = "other"
        self.save()
        found = self.do(BUCKET, "read")
        self.assertEqual((found.name, found.outputs["declared"]), ("present", {"Bucket.spec.ownerRef": "other"}))

    def test_a_deletion_goes_on_after_the_connection_broke(self):
        # Proves: CEPH-RESOURCES-93, CALLS-22
        self.build(USER, BUCKET)
        with self.slow_deletion() as slow:
            self.left()
            wait = ssh.Unit.wait

            def release(unit, what):
                slow.unlink()
                return wait(unit, what)
            with objects_case.mock.patch.object(ssh.Unit, "start", side_effect=AssertionError("started twice")), \
                    objects_case.mock.patch.object(ssh.Unit, "wait", release):
                self.do(BUCKET, "remove")
        self.assertEqual(self.answer(BUCKET), "absent")

    def test_no_answer_is_no_absence(self):
        # Proves: SAFETY-3
        self.ceph.state["realm"] = {}
        self.save()
        for name in USER, BUCKET:
            self.fails("ceph.command", name, "read")
        self.assertNotIn("default", self.ceph.load()["zone"])

    def test_a_cluster_that_still_settles(self):
        # Proves: CEPH-209, SAFETY-3
        self.build("StoragePool/files-meta", "StoragePool/files-data", "FileSystem/files", USER)
        self.ceph.state["unreached"] = "Reduced data availability: 3 pgs peering"
        self.save()
        self.assertEqual(self.answer("StoragePool/files-data"), "present")
        for name, code in ((USER, "safety.unknown"), ("FileSystem/files", "ceph.not-ready")):
            with objects_case.short():
                self.fails(code, name, "read", " After a change, Ceph needs some minutes to settle")


class Signature(unittest.TestCase):
    def test_the_example_of_the_specification(self):
        # Proves: CEPH-RESOURCES-92 (the case `get-vanilla` of the test suite of AWS)
        header = s3.authorization("GET", "/", {"host": "example.amazonaws.com", "x-amz-date": "20150830T123600Z"}, "AKIDEXAMPLE",
                                  "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "service")
        self.assertEqual(header, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, "
                                 "Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31")


if __name__ == "__main__":
    unittest.main()
