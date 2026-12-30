"""What a person does instead of the program, against the same fake Ceph host.

Proves: DATA-FOUNDATION-4, DATA-FOUNDATION-5, DATA-FOUNDATION-8, DATA-FOUNDATION-17, DATA-FOUNDATION-19, DATA-FOUNDATION-20,
DATA-FOUNDATION-21, DATA-FOUNDATION-23, RUNBOOK-7, RUNBOOK-14, RUNBOOK-37, RUNBOOK-38, RUNBOOK-40, RUNBOOK-41, RUNBOOK-43, SECRETS-1.
"""

import fcntl
import json
import os
import pathlib
import shutil
import sys
import threading
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import fake_ceph  # noqa: E402
import test_export as exports  # noqa: E402

from bootwright.call import Failure  # noqa: E402
from bootwright.testing import Runbook  # noqa: E402

MARK_USERS, EXPORT = "Mark the Ceph users of this cluster", "Run the script of the operator on a Ceph host"
MARK = "0123456789abcdef/" + exports.UNIT
VISIBLE = ("target", "storageCluster", "rbdPool", "filesystem", "objectGateway")
# The keyring of a person. It prints nothing of a value.
KEYRING = """#!/bin/sh
[ "$1" != context ] || { echo 0123456789abcdef; exit; }
[ "$1 $2 $7 $9" = "secret set --part --from-file" ] || exit 9
cp "${10}" %s
"""


@unittest.skipUnless(shutil.which("kubectl") and shutil.which("jq"), "`kubectl` or `jq` is not installed")
class ByHand(exports.CephCase):
    def book(self, rename=lambda text: text, **more):
        given = self.call(**more)
        renamed = json.loads(rename(json.dumps(given.objects)))
        secrets = {"west-kubeconfig": {"kubeconfig": pathlib.Path(self.api.kubeconfig).read_text()}}
        secrets.update({name: {"ca.crt": exports.TRUST} for name in given.secrets})
        (self.folder / "bootwright").write_text(KEYRING % (self.folder / "kept"))
        (self.folder / "bootwright").chmod(0o755)
        # `mktemp` of the page works in the folder of all hosts. Here it is one of this test.
        book = Runbook(programs=self.folder, machines={"store-01": "local"}, visible=VISIBLE)
        book.ask(exports.main.runbook, "program", exports.UNIT, objects=renamed, secrets=secrets, secret_outputs=("details",),
                 inputs=dict(given.inputs, cluster={"kubeconfig": "${WEST_KUBECONFIG_FILE}"}))
        (self.folder / "shm").mkdir(exist_ok=True)
        book.blocks = [(title, run.replace("/dev/shm", str(self.folder / "shm")), *rest) for title, run, *rest in book.blocks]
        return book

    def follow(self, book, **how):
        failed = book.follow(**how)
        shown, state = "".join(text for _, text in book.printed), self.host.read()
        for part in list(state["auth"].values()) + ["key-of-", "gateway-secret-key", "GATEWAYACCESS"]:
            self.assertNotIn(part, shown + json.dumps(state["calls"]))
        self.assertEqual([], list((self.folder / "shm").iterdir()))
        return dict(failed)

    @staticmethod
    def entries(file):
        return {one["name"]: one["data"] for one in json.loads(pathlib.Path(file).read_text())}

    def same(self, **more):
        """The program gives, for the same input, the same result, the same marks and the same call of the script."""
        book = self.book(**more)
        self.assertEqual({}, self.follow(book), book.printed)
        ours, state = self.entries(self.folder / "kept"), self.host.read()
        script = [one for one in state["calls"] if "exporter.py" in one]
        self.assertEqual({"owner/CephUser/" + user: MARK for user in exports.USERS}, state["marks"])
        self.host.write(marks={}, auth={name: key for name, key in state["auth"].items() if name not in exports.USERS}, calls=[])
        call = self.call(**more)
        exports.main.program(call)
        self.assertEqual(self.entries(call.kept["details"]["details"]), ours)
        after = self.host.read()
        self.assertEqual((state["auth"], state["trust"]), (after["auth"], after["trust"]))
        self.assertEqual([one for one in after["calls"] if "exporter.py" in one], [one.replace("env python3", "python3") for one in script])
        return ours

    def test_the_same_as_the_program(self):
        data = self.same()
        self.assertEqual("openshift-storage", data["ceph-rbd"]["csi.storage.k8s.io/controller-publish-secret-namespace"])
        self.assertEqual("rook-csi-rbd-node", data["ceph-rbd"]["csi.storage.k8s.io/node-stage-secret-name"])
        self.assertIn("rook-csi-rbd-node", data)

    def test_without_a_gateway_and_with_a_certificate_of_the_monitoring(self):
        self.host.write(monitoring="https://192.0.2.31:9283/", wrong="older")
        self.same(gateway=False, trust=None, key_type="aes256k")
        self.assertEqual(fake_ceph.AUTHORITY.strip(), self.host.read()["dialled"][1].strip())

    def test_pasted_again(self):
        book = self.book()
        self.assertEqual({}, self.follow(book, times=2, shells=True), book.printed)
        self.assertEqual(9, len(self.host.read()["auth"]) + 1)
        self.host.write(wrong="stops")
        self.assertIn("The script failed", self.follow(book)[EXPORT])
        self.host.write(wrong="")
        self.assertEqual({}, self.follow(book))

    def test_it_waits_for_an_export_of_the_program(self):
        book, failed = self.book(), []
        other = os.open(exports.LOCK, os.O_RDONLY)
        fcntl.flock(other, fcntl.LOCK_EX)
        thread = threading.Thread(target=lambda: failed.append(self.follow(book)))
        thread.start()
        waited = exports.waited_for()
        self.assertEqual([], [one for one in self.host.read()["calls"] if "exporter.py" in one])
        os.close(other)
        thread.join(60)
        self.assertEqual((True, [{}]), (waited, failed))

    def test_other_values_give_the_same_blocks(self):
        def rename(text):
            return text.replace("west-rbd", "east-pool").replace("s3.example.com", "s3.example.net").replace("main-zone", "east-zone")
        mine, other = self.book(), self.book(rename)
        folder = str(self.folder)
        self.assertEqual([(one[0], one[1].replace(folder, "")) for one in mine.blocks], [(one[0], one[1].replace(folder, "")) for one in other.blocks])

    def test_what_belongs_to_others(self):
        for marks in ({}, {"owner/CephUser/" + exports.USERS[1]: exports.OTHER}):
            self.host.write(auth={exports.USERS[1]: "AQsomebody=="}, marks=marks, calls=[])
            failed = self.follow(self.book())
            self.assertIn("The Ceph user %s belongs to somebody else." % exports.USERS[1], failed[MARK_USERS])
            self.assertEqual(marks, self.host.read()["marks"])

    def test_the_host(self):
        def pool(objects):
            objects["StoragePool/rbd"]["facts"]["nativeName"] = "west_rbd"

        for said, state, more in (
                ("belongs to another Ceph cluster", {"fsid": "9"}, {}), ("does not resolve the name", {"names": []}, {}),
                ("do not allow keys", {"ciphers": ["aes256k"]}, {"key_type": "aes"}), ("do not allow keys", {"ciphers": []}, {"key_type": "aes256k"}),
                ("prometheus of Ceph does not run", {"monitoring": ""}, {}), ("access denied", {"refuses": ["mgr services"]}, {}),
                ("Ceph does not list its users", {"refuses": ["auth ls"]}, {}),
                ("cuts a name at a dot", {}, {"change": pool}),
                ("Ceph has new keys for %s2.1," % exports.USERS[1], {"auth": {exports.USERS[1] + "2.1": "AQlonger=="}}, {}),
                ("Ceph has new keys for %s.1," % exports.USERS[3], {"auth": {exports.USERS[3] + ".1": "AQnewer=="}}, {})):
            with self.subTest(said):
                before = self.host.read()
                self.host.write(**state)
                self.assertIn(said, self.follow(self.book(**more))[MARK_USERS])
                self.assertEqual({}, self.host.read()["marks"])
                self.host.write(**dict({name: before[name] for name in state if name in before}, refuses=[]))

    def test_input_that_does_not_go_together(self):
        def other(objects):
            objects["StoragePool/rbd"]["spec"]["clusterRef"] = "other"

        for said, more in (("`gatewayTrust` is needed", {"trust": None}), ("`gatewayTrust` has a value", {"gateway": False}),
                           ("`StoragePool/rbd` is not of", {"change": other})):
            with self.assertRaises(Failure) as raised:
                self.book(**more)
            self.assertIn(said, raised.exception.message)

    def test_a_script_that_fails(self):
        for script, said in (("", "holds no script"), ("no base64!", "NOT OK")):
            self.publish(script)
            self.assertIn(said, self.follow(self.book())[EXPORT])
        self.assertEqual([], [one for one in self.host.read()["calls"] if "exporter.py" in one])
        self.publish(exports.base64.encodebytes(self.host.script.encode()).decode())
        for wrong, said in (("error", "The script gave no result"), ("stops", "The script failed"), ("half", "The result has another form"),
                            ("gateway", "The result does not have the declared gateway, the keys of its user"),
                            ("gateway", "The script says: unable to connect to endpoint")):
            with self.subTest(wrong):
                self.host.write(wrong=wrong)
                self.assertIn(said, self.follow(self.book())[EXPORT])
                self.assertFalse((self.folder / "kept").exists())

    def test_every_row_of_the_tables(self):
        wrong = "without rook-" + exports.USERS[2][7:]
        for state, said in (
                ({"wrong": "without rook-ceph-mon-endpoints"}, "a monitor with an address"),
                ({"change": {"rook-ceph-mon-endpoints": {"data": "a="}}}, "a monitor with an address"),
                ({"change": {"monitoring-endpoint": {"MonitoringPort": ""}}}, "the address of the monitoring"),
                ({"wrong": wrong}, "exactly the users of this cluster, a Secret for each storage class"),
                ({"change": {"rook-ceph-operator-creds": {"userKey": None}}}, "a key for each user"),
                ({"change": {"ceph-rbd": {"pool": "other"}}}, "the storage class of the pool"),
                ({"change": {"cephfs": {"fsName": "other"}}}, "the storage class of the file system"),
                ({"change": {"ceph-rgw": {"poolPrefix": "default"}}}, "the declared gateway"),
                ({"change": {"rgw-admin-ops-user": {"secretKey": ""}}}, "the keys of its user"),
                ({"wrong": "without ceph-rgw-tls-cert"}, "its certificate, or none without TLS")):
            with self.subTest(said):
                self.host.write(**dict({"wrong": "", "change": {}}, **state))
                self.assertIn("The result does not have " + said, self.follow(self.book())[EXPORT])
        self.host.write(wrong="", change={})
        self.assertIn("a key for each user, of the declared type", self.follow(self.book(key_type="aes256k"))[EXPORT])


if __name__ == "__main__":
    unittest.main()
