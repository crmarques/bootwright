"""The login of the bucket for Velero, and that the steps fit together.

Proves: CLUSTER-ADDONS-41 (the login), ADDONS-44 (acm-backup-storage), RUNBOOK-7, RUNBOOK-14.
"""

import configparser
import os
import pathlib
import sys
import unittest

import yaml

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[2] / "runtime" / "tests"))
import support  # noqa: E402,F401

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/velero-login.py")
UNIT = "AddonBinding/hub-backup-storage on KubernetesCluster/east"
LOGIN = {"username": "EXAMPLEKEY", "password": "exam/ple+secret%s"}


class Login(unittest.TestCase):
    def made(self, bucket="Bucket/hub-backups", **login):
        call = FakeCall("program", UNIT, secrets={"storage": dict(LOGIN, **login)}, inputs={
            "values": {"bucketName": "hub-backups"}, "objects": {"bucket": bucket} if bucket else {}})
        main.program(call)
        with open(os.path.join(call.private, "output-login-cloud"), encoding="utf-8") as stream:
            return stream.read()

    def test_what_velero_reads(self):
        for bucket in ("Bucket/hub-backups", None):
            text = self.made(bucket=bucket)
            found = configparser.RawConfigParser()
            found.read_string(text)
            self.assertEqual({"aws_access_key_id": LOGIN["username"], "aws_secret_access_key": LOGIN["password"], "region": "us-east-1"},
                             dict(found["default"]))
            # Only in this form does the OADP operator see that it has nothing to add.
            self.assertIn("\nregion = us-east-1\n", text)
        main.remove(FakeCall())

    def test_refused(self):
        for change, text in (({"bucket": "Bucket/other"}, "`bucket` names Bucket/other"), ({"password": "two\nlines"}, "a new line")):
            with self.assertRaises(Failure) as raised:
                self.made(**change)
            self.assertEqual("input.invalid", raised.exception.code)
            self.assertIn(text, raised.exception.message)

    def test_by_hand(self):
        book = Runbook()
        book.ask(main.runbook, "program", UNIT, secret_outputs=["login"], secrets={"storage": LOGIN}, inputs={
            "values": {"bucketName": "hub-backups"}, "objects": {}})
        # A block after it finds in the file what the program would have given.
        book._add({"title": "Compare", "run": 'cat -- "$HUB_BACKUP_STORAGE_EAST_LOGIN_CLOUD_FILE"'}, "HUB_BACKUP_STORAGE_EAST")
        self.assertEqual([], book.follow(times=2))
        self.assertIn(self.made(), dict(book.printed)["Compare"])


class Steps(unittest.TestCase):
    def test_what_the_content_names(self):
        # Proves: CLUSTER-ADDONS-41
        steps = {one["name"]: one for one in yaml.safe_load((HERE.parent / "addon.yaml").read_text())["spec"]["flow"]}
        content, = [one["objects"][0] for one in yaml.safe_load((HERE / "render.yaml").read_text())]
        space, location = content["metadata"]["namespace"], content["spec"]["backupLocations"][0]
        login, trust = location["velero"]["credential"], location["velero"]["objectStorage"]["caCertRef"]
        self.assertEqual([(space, login["name"], "cloud"), (space, trust["name"], trust["key"])],
                         [(one["namespace"], one["name"], one.get("key", login["key"])) for one in steps["credentials"]["secrets"]])
        self.assertEqual({"apiVersion": "velero.io/v1", "kind": "BackupStorageLocation", "namespace": space, "name": location["name"],
                          "path": "status.phase", "values": ["Available"]}, steps["storage"]["ready"][0]["field"])


if __name__ == "__main__":
    unittest.main()
