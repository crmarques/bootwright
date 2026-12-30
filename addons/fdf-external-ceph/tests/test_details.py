"""The commands of the README for new keys and new rights, against the fake Ceph host and a fake operator.

Proves: DATA-FOUNDATION-21, DATA-FOUNDATION-23, SECRETS-1.
"""

import base64
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import test_export as exports  # noqa: E402

SECRETS = "/api/v1/namespaces/openshift-storage/secrets/"
DETAILS = "rook-ceph-external-cluster-details"
VOLUMES = ["rook-csi-rbd-node", "rook-csi-rbd-provisioner", "rook-csi-cephfs-node", "rook-csi-cephfs-provisioner"]
SAID = "are as in the new result"
PROGRAMS = {
    "ssh": """shift; exec sh -c "$*" """,
    "scp": """shift; exec cp "$1" "$2" "$3" "${4#*:}" """,
    "oc": """[ "$3 $4" != "rollout restart" ] || exec touch "%(folder)s/restarted"
exec kubectl --kubeconfig "%(kubeconfig)s" "$@" """}


@unittest.skipUnless(shutil.which("kubectl") and shutil.which("jq"), "`kubectl` or `jq` is not installed")
class Details(exports.CephCase):
    def setUp(self):
        super().setUp()
        for name, text in PROGRAMS.items():
            (self.folder / name).write_text("#!/bin/sh\n" + text % {"folder": self.folder, "kubeconfig": self.api.kubeconfig} + "\n")
            (self.folder / name).chmod(0o755)
        (self.folder / "shm").mkdir()
        readme = (exports.HERE.parent / "README.md").read_text()
        text = re.search(r"```bash\n(# bash details.sh .*?)```", readme, re.S)[1].replace("/dev/shm", str(self.folder / "shm"))
        (self.folder / "details.sh").write_text(text.replace("{1..60}", "{1..3}"))
        call = self.call()
        exports.main.program(call)
        self.secret(DETAILS, {"external_cluster_details": pathlib.Path(call.kept["details"]["details"]).read_text()})
        self.operator()
        self.before = self.details()

    def secret(self, name, data):
        self.api.put({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": name, "namespace": "openshift-storage", "labels": {"mine": "yes"}},
                      "data": {field: base64.b64encode(value.encode()).decode() for field, value in data.items()}})

    def read(self, name):
        return {field: base64.b64decode(value).decode() for field, value in self.api.objects[SECRETS + name]["data"].items()}

    def details(self):
        return {one["name"]: one["data"] for one in json.loads(self.read(DETAILS)["external_cluster_details"])}

    def operator(self):
        """It gives each Secret of the details its new content, and makes the ones that are missing."""
        for one in json.loads(self.read(DETAILS)["external_cluster_details"]):
            if one["kind"] == "Secret":
                self.secret(one["name"], one["data"])

    def again(self, *words, works=True):
        self.api.after = self.operator if works else None
        done = subprocess.run(["bash", str(self.folder / "details.sh"), "store-01", *words], stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                              env=dict(os.environ, PAUSE="0.05"), timeout=300, encoding="utf-8")
        state = self.host.read()
        for part in list(state["auth"].values()) + ["key-of-", "gateway-secret-key", "GATEWAYACCESS"]:
            self.assertNotIn(part, done.stdout + json.dumps(state["calls"]))
        self.assertEqual([], list((self.folder / "shm").iterdir()))
        return done.returncode, done.stdout

    def test_without_a_change(self):
        for monitoring in ("http://192.0.2.31:9283/", "https://192.0.2.31:9283/"):
            self.host.write(monitoring=monitoring)
            code, said = self.again()
            self.assertEqual((0, True), (code, SAID in said), said)
            self.assertEqual(self.before, self.details())
        self.assertEqual(exports.fake_ceph.AUTHORITY.strip(), self.host.read()["dialled"][1].strip())
        self.assertTrue((self.folder / "restarted").exists())
        self.assertEqual({"mine": "yes"}, self.api.objects[SECRETS + DETAILS]["metadata"]["labels"])

    def test_new_keys(self):
        users = self.host.read()["auth"]
        for number in (1, 2):
            code, said = self.again("renew")
            self.assertEqual((0, True), (code, SAID in said), said)
            now, there = self.details(), self.host.read()["auth"]
            self.assertEqual(self.before.keys(), now.keys())
            for name in VOLUMES:
                user = self.before[name]["userID"] + ".%d" % number
                self.assertEqual({"userID": user, "userKey": there["client." + user]}, now[name])
                self.assertEqual(now[name], self.read(name))
            # What an existing volume names is as before, and so is every old user.
            for name in ("ceph-rbd", "cephfs", "rook-ceph-operator-creds"):
                self.assertEqual(self.before[name], now[name])
            self.assertEqual(users, {name: there.get(name) for name in users})
        self.assertEqual((0, now), (self.again()[0], self.details()))

    def test_new_rights(self):
        text = self.read(DETAILS)["external_cluster_details"]
        for old in (text, text.replace('"userID": "csi-cephfs', '"adminID": "csi-cephfs')):  # as older scripts named it
            self.secret(DETAILS, {"external_cluster_details": old})
            self.host.write(upgraded=[])
            code, said = self.again("upgrade")
            self.assertEqual((0, True), (code, SAID in said), said)
            self.assertEqual(sorted(exports.USERS), sorted(self.host.read()["upgraded"]))
            self.assertEqual(self.before, self.details())

    def test_it_stops_before_the_secret_changes(self):
        users = self.host.read()["auth"]
        for task, state, said in (
                ("renew", {"wrong": "without rook-" + exports.USERS[1][7:]}, "The new result lacks rook-csi-rbd-node."),
                ("renew", {"wrong": "gateway"}, "lacks ceph-rgw, rgw-admin-ops-user"),
                ("renew", {"wrong": "stops"}, "The script failed: --cephx-key-rotate=rotate"),
                ("upgrade", {"auth": {name: key for name, key in users.items() if name != exports.USERS[2]}}, exports.USERS[2] + " has no new rights.")):
            with self.subTest(said):
                self.host.write(**dict({"wrong": "", "auth": users}, **state))
                code, text = self.again(task)
                self.assertEqual((1, True), (code, said in text), text)
                self.assertEqual(self.before, self.details())
        self.assertFalse((self.folder / "restarted").exists())

    def test_an_operator_that_does_not_take_it(self):
        code, said = self.again("renew", works=False)
        self.assertEqual((1, True), (code, "did not take the new keys" in said), said)


if __name__ == "__main__":
    unittest.main()
