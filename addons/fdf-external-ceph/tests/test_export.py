"""The export of the Ceph users, against a fake Ceph host with a script that answers like that of the vendor.

Proves: DATA-FOUNDATION-4, DATA-FOUNDATION-5, DATA-FOUNDATION-6, DATA-FOUNDATION-7, DATA-FOUNDATION-8, DATA-FOUNDATION-17,
DATA-FOUNDATION-18, DATA-FOUNDATION-19, DATA-FOUNDATION-20, DATA-FOUNDATION-21, DATA-FOUNDATION-22, DATA-FOUNDATION-23, PACKAGES-52,
PACKAGES-54, SECRETS-1.
"""

import base64
import fcntl
import json
import os
import pathlib
import secrets
import sys
import threading
import time
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parents[2] / "runtime" / "tests"), str(HERE)]
import fake_ceph  # noqa: E402
from fake_cluster import CLIENT, Case  # noqa: E402

from bootwright import ssh, unit  # noqa: E402
from bootwright.call import Failure  # noqa: E402
from bootwright.testing import FakeCall, Runbook, program  # noqa: E402

main = program(HERE.parent / "programs/export-ceph-details.py")

BINDING = "AddonBinding/data-foundation on KubernetesCluster/"
UNIT = BINDING + "west"
# Another run of this file at the same time has other folders in memory.
CONTROLLER = secrets.token_hex(8) + "/"
MARK, OTHER = CONTROLLER + UNIT, "fedcba9876543210/" + UNIT
USERS = ["client.healthchecker-west", "client.csi-rbd-node-west-west-rbd", "client.csi-rbd-provisioner-west-west-rbd",
         "client.csi-cephfs-node-west-shared", "client.csi-cephfs-provisioner-west-shared"]
# The page and the program have the same lock, so that they wait for each other.
LOCK = "/run/lock"
TRUST = "-----BEGIN CERTIFICATE-----\ngateway\n-----END CERTIFICATE-----\n"


def waited_for():
    """Whether somebody waits for the lock. The kernel lists such a one with `->` and the number of the folder."""
    for _ in range(600):
        if any("->" in line and ":%d " % os.stat(LOCK).st_ino in line for line in pathlib.Path("/proc/locks").read_text().splitlines()):
            return True
        time.sleep(0.1)
    return False


@unittest.skipUnless(os.path.isdir(os.path.dirname(unit.base())), "this account has no folder in memory")
class CephCase(Case):
    """The cluster has the script of the operator, and `host` runs it."""

    def setUp(self):
        super().setUp()
        os.environ["PATH"] = "%s:/usr/bin" % self.folder
        self.host = fake_ceph.Host(self.folder)
        self.publish(base64.encodebytes(self.host.script.encode()).decode())

    def publish(self, script):
        self.api.put({"apiVersion": "v1", "kind": "ConfigMap", "data": {"script": script},
                      "metadata": {"name": "rook-ceph-external-cluster-script-config", "namespace": "openshift-storage"}})

    def call(self, gateway=True, trust=TRUST, key_type=None, change=None, cluster="west"):
        objects = {
            "KubernetesCluster/" + cluster: {"spec": {}, "facts": {"name": cluster}},
            "StorageCluster/main": {"facts": {"name": "main", "clusterID": fake_ceph.FSID}, "spec": {"nodes": [
                {"machineRef": "store-00", "labels": ["osd"]}, {"machineRef": "store-01", "labels": ["osd", "_admin"]},
                {"machineRef": "store-02", "labels": ["_admin"]}]}},
            "StoragePool/rbd": {"facts": {"name": "rbd", "nativeName": "west-rbd"}, "spec": {"clusterRef": "main"}},
            "FileSystem/shared": {"facts": {"name": "shared"}, "spec": {"clusterRef": "main"}},
            "ObjectGateway/s3": {"facts": {"name": "s3", "endpoint": "s3.example.com", "port": 443, "tls": True}, "spec": {
                "clusterRef": "main", "config": {"realm": "example", "zoneGroup": "main-group", "zone": "main-zone"}}}}
        names = {"storageCluster": "StorageCluster/main", "rbdPool": "StoragePool/rbd", "filesystem": "FileSystem/shared"}
        if gateway:
            names["objectGateway"] = "ObjectGateway/s3"
        if change:
            change(objects)
        return FakeCall("program", BINDING + cluster, mark=CONTROLLER + BINDING + cluster, limit=120, objects=objects, tools={"oc": CLIENT},
                        hosts={name: {"local": True} for name in ("store-01", "store-02")},
                        secrets={"gatewayTrust": {"ca.crt": trust}} if trust else {}, inputs={
                            "values": {"cephxKeyType": key_type} if key_type else {}, "objects": names, "config": {},
                            "target": "KubernetesCluster/" + cluster, "cluster": {"kubeconfig": self.api.kubeconfig}})


class Export(CephCase):
    def export(self, **more):
        call = self.call(**more)
        main.program(call)
        self.nothing_secret(call)
        return {one["name"]: one["data"] for one in json.loads(pathlib.Path(call.kept["details"]["details"]).read_text())}

    def refused(self, code, words, **more):
        call = self.call(**more)
        with self.assertRaises(Failure) as raised:
            main.program(call)
        self.assertEqual(code, raised.exception.code, raised.exception.message)
        self.assertIn(words, raised.exception.message)
        self.assertEqual({}, call.kept)
        self.nothing_secret(call, raised.exception.message + raised.exception.detail)

    def nothing_secret(self, call, text=""):
        shown = self.log.getvalue() + text + " ".join(call.steps) + json.dumps(self.host.read()["calls"])
        for part in list(self.host.read()["auth"].values()) + ["key-of-", "gateway-secret-key", "GATEWAYACCESS"]:
            self.assertNotIn(part, shown)
        self.assertEqual([], [folder for folder in self.host.read()["folders"] if os.path.exists(folder)])

    def scripts(self):
        return [one for one in self.host.read()["calls"] if "exporter.py" in one]

    def untouched(self):
        """No user was made, and no mark was written."""
        state = self.host.read()
        self.assertEqual([], self.scripts())
        self.assertEqual({}, state["marks"])

    # The good way.

    def test_with_a_gateway(self):
        data = self.export()
        state = self.host.read()
        self.assertEqual({"client.admin", "mgr.store-01.abcdef", "osd.0", *USERS}, set(state["auth"]))
        self.assertEqual({"owner/CephUser/" + user: MARK for user in USERS}, state["marks"])
        self.assertEqual(
            "python3 /mnt/export/exporter.py --rbd-data-pool-name=west-rbd --cephfs-filesystem-name=shared --k8s-cluster-name=west "
            "--run-as-user=client.healthchecker-west --restricted-auth-permission=true --rgw-endpoint=s3.example.com:443 --rgw-realm-name=example "
            "--rgw-zonegroup-name=main-group --rgw-zone-name=main-zone --rgw-pool-prefix=main-zone --rgw-tls-cert-path=/mnt/export/gateway-ca.crt "
            "--format=json --output=/mnt/export/details.json", state["calls"][-1])
        self.assertEqual({"gateway-ca.crt": TRUST}, state["trust"])
        self.assertEqual(TRUST.strip(), data["ceph-rgw-tls-cert"]["cert"])
        for name, kind in (("ceph-rbd", "rbd"), ("cephfs", "cephfs")):
            for use, role in (("provisioner", "provisioner"), ("controller-expand", "provisioner"), ("controller-publish", "provisioner"),
                              ("node-stage", "node")):
                self.assertEqual("rook-csi-%s-%s" % (kind, role), data[name]["csi.storage.k8s.io/%s-secret-name" % use])
            self.assertEqual("openshift-storage", data[name]["csi.storage.k8s.io/controller-publish-secret-namespace"])
        self.assertEqual({"rook-" + "-".join(user[7:].split("-")[:3]): user[7:] for user in USERS[1:]},
                         {name: fields["userID"] for name, fields in data.items() if name.startswith("rook-csi-")})
        # A new start uses the same users.
        again = self.export()
        self.assertEqual(data, again)
        self.assertEqual(state["auth"], self.host.read()["auth"])
        self.assertEqual(5, sum("config-key set" in one for one in self.host.read()["calls"]))
        self.assertFalse(hasattr(main, "remove"))

    def test_two_clusters_with_one_pool(self):
        west, before = self.export(), self.host.read()
        east, after = self.export(cluster="east"), self.host.read()
        for kind in ("auth", "marks"):
            self.assertEqual(before[kind], {name: after[kind].get(name) for name in before[kind]})
        self.assertEqual({user.replace("-west", "-east", 1) for user in USERS}, set(after["auth"]) - set(before["auth"]))
        # A volume of one cluster names a pool, a file system and Secrets that the other one has, too.
        for name in ("ceph-rbd", "cephfs"):
            self.assertEqual(west[name], east[name])
            for field in ("provisioner", "controller-expand", "controller-publish", "node-stage"):
                secret = west[name]["csi.storage.k8s.io/%s-secret-name" % field]
                self.assertNotEqual(west[secret], east[secret])
        self.assertEqual(west, self.export())

    def test_without_a_gateway_and_with_a_certificate_of_the_monitoring(self):
        self.host.write(monitoring="https://192.0.2.31:9283/")
        data = self.export(gateway=False, trust=None, key_type="aes256k")
        self.assertNotIn("ceph-rgw", data)
        self.assertTrue(data["rook-ceph-operator-creds"]["userKey"].startswith("Ag"))
        self.assertEqual(fake_ceph.AUTHORITY.strip(), self.host.read()["dialled"][1].strip())
        self.assertIn("--cephx-key-type=aes256k", self.scripts()[0])

    def test_a_script_that_names_its_own_values(self):
        name = "csi.storage.k8s.io/controller-publish-secret-name"
        self.host.write(wrong="older", change={"ceph-rbd": {name: "other"}})
        self.assertEqual("other", self.export()["ceph-rbd"][name])

    # Whose users they are.

    def test_a_user_of_somebody_else(self):
        for marks in ({}, {"owner/CephUser/" + USERS[1]: OTHER}):
            self.host.write(auth={USERS[1]: "AQsomebody=="}, marks=marks, calls=[])
            self.refused("safety.foreign", "`%s`" % USERS[1])
            self.assertEqual([], self.scripts())
            self.assertEqual(marks, self.host.read()["marks"])

    def test_a_mark_without_a_user_is_replaced(self):
        self.host.write(marks={"owner/CephUser/" + USERS[1]: OTHER})
        self.export()
        self.assertEqual(MARK, self.host.read()["marks"]["owner/CephUser/" + USERS[1]])

    def test_a_new_start_after_an_interruption(self):
        self.host.write(wrong="stops")
        self.refused("data-foundation.incomplete", "gave no result")
        before = self.host.read()["auth"]
        self.assertIn(USERS[0], before)
        self.host.write(wrong="")
        self.export()
        self.assertEqual(before, self.host.read()["auth"])

    def test_one_export_at_a_time(self):
        self.export()
        self.host.write(calls=[])
        other = os.open(LOCK, os.O_RDONLY)
        fcntl.flock(other, fcntl.LOCK_EX)
        thread = threading.Thread(target=self.export)
        thread.start()
        waited = waited_for()
        self.assertEqual([], self.host.read()["calls"])
        os.close(other)
        thread.join(60)
        self.assertTrue(waited)
        self.assertEqual(1, len(self.scripts()))

    # Refused before anything is made.

    def test_input(self):
        def pool(objects):
            objects["StoragePool/rbd"]["facts"]["nativeName"] = "west_rbd.1"

        def other(objects):
            for name in ("StoragePool/rbd", "FileSystem/shared", "ObjectGateway/s3"):
                objects[name]["spec"]["clusterRef"] = "other"

        def plain(objects):
            objects["ObjectGateway/s3"]["facts"]["tls"] = False

        def system(objects):
            objects["FileSystem/shared"]["facts"]["name"] = "shared.1"

        for words, more in (("`west_rbd.1`", {"change": pool}), ("`shared.1`", {"change": system}), ("`FileSystem/shared` is not of", {"change": other}),
                            ("`gatewayTrust` is needed", {"trust": None}), ("`gatewayTrust` has a value", {"gateway": False}),
                            ("`gatewayTrust` has a value", {"change": plain}), ("`cephxKeyType` is `des`", {"key_type": "des"}),
                            ("has the label `_admin`", {"change": lambda objects: objects["StorageCluster/main"]["spec"]["nodes"].__delitem__(slice(1, 3))})):
            with self.subTest(words):
                self.refused("data-foundation.refused", words, **more)
        self.assertEqual([], self.host.read()["calls"])

    def test_the_host(self):
        for code, words, state, more in (
                ("safety.identity", "belongs to the Ceph cluster 9", {"fsid": "9"}, {}),
                ("data-foundation.refused", "does not resolve the gateway `s3.example.com`", {"names": []}, {}),
                ("data-foundation.refused", "allow keys of type aes256k, and not `aes`", {"ciphers": ["aes256k"]}, {"key_type": "aes"}),
                ("data-foundation.refused", "allow keys of type aes, and not `aes256k`", {"ciphers": []}, {"key_type": "aes256k"}),
                ("data-foundation.incomplete", "`prometheus`", {"monitoring": ""}, {}),
                ("build.failed", "access denied", {"refuses": ["mgr services"]}, {}),
                ("build.failed", "`ceph auth ls` ended with exit code 1: its output can hold a secret", {"refuses": ["auth ls"]}, {}),
                # The script takes the user of a longer pool name for one of this pool.
                ("data-foundation.refused", "were renewed", {"auth": {USERS[1] + "2.1": "AQlonger=="}}, {}),
                ("data-foundation.refused", "were renewed", {"auth": {USERS[3] + ".1": "AQnewer=="}}, {})):
            with self.subTest(words):
                before = self.host.read()
                self.host.write(**state)
                self.refused(code, words, **more)
                self.untouched()
                self.host.write(**dict({"refuses": []}, **{name: before[name] for name in state if name in before}))

    def test_the_host_that_can_ask_the_cluster(self):
        """A lost host does not answer. One that was installed again does, and has no login of the cluster. The script runs
        on one host only, also when the connection breaks there."""
        real, away, without, breaks, used = ssh.Host.program, set(), set(), False, []

        def there(host, function, *given, **more):
            if host.name in away:
                raise ssh.NotConnected("%s does not answer over SSH." % host.name)
            if function.__name__ == "has_login":
                return host.name not in without
            used.append(host.name)
            found = real(host, function, *given, **more)
            if breaks:
                raise ssh.Lost("The connection to %s broke." % host.name)
            return found
        with mock.patch.object(ssh.Host, "program", there):
            for away, without, name in ((), (), "store-01"), ({"store-01"}, (), "store-02"), ((), {"store-01"}, "store-02"):
                self.export()
                self.assertEqual([name], used)
                used.clear()
            away = {"store-01", "store-02"}
            self.refused("safety.unknown", "store-01 does not answer over SSH. store-02 does not answer over SSH.")
            # None has the login: what Ceph says on the first one that answers counts.
            away, without = {"store-01"}, {"store-02"}
            self.host.write(refuses=["mon dump"])
            self.refused("build.failed", "`ceph mon dump` ended with exit code 1: Error EACCES")
            self.host.write(refuses=[])
            used.clear()
            away, without, breaks = (), (), True
            self.refused("safety.unknown", "The connection to store-01 broke")
            self.assertEqual(["store-01"], used)

    def test_the_script_of_the_operator_only(self):
        for script in ("", "no base64!", "/w=="):
            self.publish(script)
            self.refused("addons.not-ready", "holds no script")
        self.api.objects.clear()
        self.refused("addons.not-ready", "holds no script")
        self.assertEqual([], self.host.read()["calls"])

    # The script ended, but its result is not right.

    def test_a_script_that_fails(self):
        for wrong, words in (("error", "gave no result"), ("stops", "can hold keys"), ("half", "another form"),
                             ("gateway", "did not answer with status 200"), ("without cephfs", "`cephfs` is not for")):
            with self.subTest(wrong):
                self.host.write(wrong=wrong)
                self.refused("data-foundation.incomplete", words)

    def test_every_row_of_the_tables(self):
        data = self.export()
        for name, change, words in (
                ("rook-ceph-mon-endpoints", None, "no monitor"), ("rook-ceph-mon-endpoints", {"data": "a="}, "no monitor"),
                ("monitoring-endpoint", None, "the monitoring"), ("rook-csi-rbd-provisioner", None, "not exactly those"),
                ("rook-ceph-operator-creds", {"userID": "client.x"}, "not exactly"), ("rook-ceph-operator-creds", {"userKey": None}, "has no key"),
                ("ceph-rbd", {"pool": "other"}, "for the pool `west-rbd`"), ("cephfs", {"fsName": "other"}, "for the file system `shared`"),
                ("cephfs", {"csi.storage.k8s.io/provisioner-secret-name": "rook-x"}, "names no Secret"),
                ("ceph-rgw", None, "the gateway"), ("ceph-rgw", {"poolPrefix": "default"}, "the gateway"),
                ("ceph-rgw", {"endpoint": "s3.example.com:80"}, "the gateway"), ("rgw-admin-ops-user", None, "`rgw-admin-ops-user` has no keys"),
                ("rgw-admin-ops-user", {"secretKey": None}, "has no keys"), ("ceph-rgw-tls-cert", None, "the certificate")):
            with self.subTest(words):
                wrong = {one: dict(fields, **(change or {}) if one == name else {}) for one, fields in data.items() if change or one != name}
                with self.assertRaises(Failure) as raised:
                    self.check(wrong)
                self.assertEqual("data-foundation.incomplete", raised.exception.code)
                self.assertIn(words, raised.exception.message)
        with self.assertRaises(Failure) as raised:
            self.check(data, gateway=False, trust=None)
        self.assertIn("a gateway that nobody declared", raised.exception.message)
        self.check(data)

    def check(self, data, **more):
        entries = [{"name": name, "data": fields} for name, fields in data.items()]
        main.checked({"text": json.dumps(entries), "said": []}, main.declared(self.call(**more)))

    def test_an_old_key_of_another_type(self):
        self.export()
        self.refused("data-foundation.incomplete", "the key of `%s` is not of type `aes256k`" % USERS[0], key_type="aes256k")


if __name__ == "__main__":
    unittest.main()
