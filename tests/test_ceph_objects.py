"""Offline RGW worker tests. No cluster credentials or services are used."""

from concurrent.futures import ThreadPoolExecutor
import contextlib
import json
from pathlib import Path
import socket
import ssl
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.action import ceph_cluster_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import ceph_core as core
from ansible_collections.bootwright.core.plugins.module_utils import ceph_evidence as evidence
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native as native
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_object as rgw


class Journal(dict):
    read = dict.get

    def confirm_durable(self, key, value):
        assert self[key] == value

    def refresh(self, key, old, value):
        assert self.get(key) == old
        self[key] = value


class ObjectUser(unittest.TestCase):
    def setUp(self):
        self.worker = w = object.__new__(rgw.UserWorker)
        w.request = {"action": "object-user", "owner": "operation", "fsid": "cluster",
                     "objectUser": dict(name="writer", displayName="S3 Writer", gateway="gw", realm="realm", zoneGroup="group", zone="zone")}
        w.host = {"name": "admin"}
        w.verify_tool = Mock()
        w.proved_user_zone = Mock(return_value={"zone": "zone-id"})
        w.native_coordinate = Mock(return_value="rgw")
        w.markers = Journal()
        w.bootstrap_hold = contextlib.nullcontext
        w.admin_argv = lambda program: [program]
        w.run = self.command
        w.creation_claim = lambda _: contextlib.nullcontext()
        self.private = {"objectAccessKey": "fixture-access", "objectSecretKey": "fixture-secret"}
        native.bind_user(w, "object_user", self.private)
        self.pair = self.account = None
        self.writes = []
        self.fault = ""
        store = Mock()
        store.records.side_effect = lambda scope: (None, self.pair)
        store.prepare.side_effect = self.prepare
        store.material.side_effect = lambda scope: self.pair
        w.user_store = lambda: store

    def prepare(self, scope, generate):
        if self.pair is None:
            self.pair = rgw.user_material(generate(), "writer")
        return self.pair

    def command(self, argv, data, timeout):
        for value in self.private.values():
            self.assertNotIn(value, " ".join(argv))
        action = tuple(argv[3:5])
        if action == ("user", "list"):
            return 0, json.dumps(["writer"] if self.account else []).encode()
        if action == ("user", "create"):
            self.assertIn("--generate-key=false", argv)
            self.assertIsNone(self.account)
            self.writes.append("create")
            self.account = dict(user_id="writer", display_name=argv[argv.index("--display-name") + 1], keys=[], type="rgw",
                                email="", suspended=0, subusers=[], caps=[], swift_keys=[], account_id="", create_date="2026-01-01T00:00:00Z")
            if self.fault == "after-create":
                raise native.Refusal("interrupted")
        if action == ("user", "modify"):
            self.writes.append("modify")
            self.account["display_name"] = argv[argv.index("--display-name") + 1]
            if self.fault == "after-modify":
                raise native.Refusal("interrupted")
        if action in (("user", "info"), ("user", "create"), ("user", "modify")):
            return 0, json.dumps(self.account).encode()
        self.assertEqual("user:writer", argv[5])
        if action == ("metadata", "get"):
            doc = dict(key=argv[5], ver={"ver": 1, "tag": "unique"}, data=self.account)
            if self.fault == "concurrent":
                self.account["admin"] = True
            return 0, json.dumps(doc).encode()
        self.assertEqual(("metadata", "put"), action)
        self.writes.append("put")
        if self.fault == "collision":
            return 17, native.NativeOutput(data, data)
        doc = json.loads(data)
        self.assertEqual(2, doc["ver"]["ver"])
        self.account = doc["data"]
        if self.fault == "after-put":
            raise native.Refusal("interrupted")
        return 0, b""

    def test_private_pair_and_replay(self):
        self.assertEqual({"changed": True}, self.worker.object_user())
        self.assertEqual(self.account["keys"][0]["secret_key"], self.private["objectSecretKey"])
        self.assertEqual({"changed": False}, self.worker.object_user())
        for value in self.private.values():
            self.assertNotIn(value, json.dumps(self.worker.markers))
        self.assertEqual(self.pair, self.worker.completed_user_pair({"zone": "zone-id"}))
        native.bind_user(self.worker, "observe", dict(self.private, objectSecretKey="replacement"))
        with self.assertRaises(native.Refusal):
            self.worker.object_user()
        self.assertEqual(["create", "put"], self.writes)

    def test_display_change_needs_prior_proof_and_keeps_keys(self):
        w = self.worker
        w.object_user()
        pair = self.account["keys"].copy()
        w.user()["displayName"] = "New writer"
        with self.assertRaises(native.Refusal):
            w.object_user()
        w.user()["previous"] = {"id": "writer", "config": rgw.configuration("S3 Writer")}
        self.fault = "after-modify"
        with self.assertRaisesRegex(native.Refusal, "interrupted"):
            w.object_user()
        with self.assertRaises(native.Refusal):
            w.completed_user_pair({"zone": "zone-id"})
        w.object_user()
        self.assertEqual(["create", "put", "modify"], self.writes)
        self.assertEqual("New writer", self.account["display_name"])
        self.assertEqual(pair, self.account["keys"])
        self.assertEqual(self.pair, w.completed_user_pair({"zone": "zone-id"}))

    def test_after_create(self):
        self.interrupted("after-create")

    def test_after_write(self):
        self.interrupted("after-put")

    def interrupted(self, stage):
        self.fault = stage
        with self.assertRaisesRegex(native.Refusal, "interrupted"):
            self.worker.object_user()
        self.fault = ""
        self.worker.object_user()
        self.assertEqual(["create", "put"], self.writes)

    def test_unowned(self):
        self.account = {"user_id": "writer"}
        with self.assertRaises(native.Refusal):
            self.worker.object_user()
        self.assertEqual([], self.writes)

    def test_wrong_reservation(self):
        self.fault = "after-create"
        with self.assertRaises(native.Refusal):
            self.worker.object_user()
        self.account["display_name"] = "other"
        with self.assertRaises(native.Refusal):
            self.worker.object_user()
        self.assertEqual(["create"], self.writes)

    def test_metadata_change(self):
        self.fault = "concurrent"
        with self.assertRaises(native.Refusal):
            self.worker.object_user()
        self.assertEqual(["create"], self.writes)

    def test_collision_never_discloses_keys(self):
        self.fault = "collision"
        with self.assertRaisesRegex(native.Refusal, "^native-command$"):
            self.worker.object_user()
        self.assertFalse(self.worker.recorded_user()["nativeId"])
        self.assertEqual([], self.account["keys"])

    def test_generated_output_and_invalid_input_refused(self):
        with self.assertRaises(native.Refusal):
            core.admit_outputs(self.worker.request, "apply", {"object-user": "file"})
        for part in ("", "long" * 33, " ", "x&", "x>", "\n", "é"):
            with self.assertRaises(native.Refusal):
                native.bind_user(self.worker, "object_user", dict(self.private, objectSecretKey=part))


class Bucket(unittest.TestCase):
    def test_bucket_policy_changes_and_replay(self):
        w = object.__new__(rgw.BucketWorker)
        w.markers = Journal()
        w.request = {"owner": "operation", "fsid": "cluster", "action": "object-bucket",
                     "objectBucket": dict(name="archives", owner="writer", gateway="gw", realm="realm", zoneGroup="group", zone="zone",
                                          policy='{"Statement":[{"Effect":"Deny"}],"Version":"2012-10-17"}')}
        w.native_coordinate = Mock(return_value="rgw")
        w.verify_tool = Mock()
        w.proved_user_zone = Mock(return_value={"zonegroup": "zonegroup-id"})
        w.owner_pair = Mock()
        w.creation_claim = lambda _: contextlib.nullcontext()
        w.buckets = lambda: ["archives"] if self.created else []
        w.bucket_command = Mock(return_value=dict(id="zone.123", bucket="archives", tenant="", owner="writer", zonegroup="zonegroup-id"))
        self.created, self.policy, self.interrupt = False, b"", False
        self.calls = []

        def s3(method, query, body=b""):
            if method == "GET":
                if not self.policy:
                    return 404, "NoSuchBucketPolicy", "", None
                return 200, "", "", self.policy
            self.calls.append((method, query))
            self.created = True
            self.policy = body
            if self.interrupt:
                raise native.Refusal("interrupted")
            return 200, "", "", b""

        w.s3 = s3
        self.assertTrue(w.object_bucket()["changed"])
        self.assertFalse(w.object_bucket()["changed"])
        old = w.bucket()["policy"]
        w.bucket()["policy"] = ""
        with self.assertRaises(native.Refusal):
            w.object_bucket()
        w.bucket()["previous"] = {"id": "zone.123", "config": rgw.configuration(old)}
        self.policy = b"external change"
        with self.assertRaises(native.Refusal):
            w.object_bucket()
        self.policy, self.interrupt = old.encode(), True
        with self.assertRaisesRegex(native.Refusal, "interrupted"):
            w.object_bucket()
        self.assertTrue(w.object_bucket()["changed"])
        self.assertFalse(w.object_bucket()["changed"])
        self.assertEqual([("PUT", ""), ("PUT", "policy"), ("DELETE", "policy")], self.calls)
        self.assertEqual(w.recorded_bucket()["config"], rgw.EMPTY_SHA256)
        w.bucket_command.return_value["id"] = "recreated"
        with self.assertRaises(native.Refusal):
            w.object_bucket()

    def exchange(self, server, trust):
        def receive(sock):
            with server.wrap_socket(sock, server_side=True) as channel:
                data = b""
                while b"\r\n\r\n" not in data:
                    chunk = channel.recv(4096)
                    if not chunk or len(data) > 8192:
                        raise ValueError("incomplete S3 request")
                    data += chunk
                channel.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
                return data

        client, peer = socket.socketpair()
        client.settimeout(5)
        peer.settimeout(5)
        with client, peer, ThreadPoolExecutor(max_workers=1) as pool:
            reading = pool.submit(receive, peer)
            with patch.object(rgw.socket, "create_connection", return_value=client):
                answer = rgw.s3_exchange("gw.example.test", 443, "GET", "/archives", "policy", b"",
                                         {"accessKey": "writer", "secretKey": "private-fixture"}, "group", tls=trust, clock=lambda: 0)
            data = reading.result(timeout=6)
        self.assertEqual(answer, (200, "", "", b"ok"))
        self.assertTrue(data.startswith(b"GET /archives?policy HTTP/1.1\r\n"))
        self.assertIn(b"host: gw.example.test:443\r\n", data)
        self.assertIn(b"authorization: AWS4-HMAC-SHA256 Credential=writer/19700101/group/s3/aws4_request,", data)
        self.assertNotIn(b"private-fixture", data)

    def test_https_required(self):
        body = dict(name="archives", owner="writer", gateway="gw", realm="realm", zoneGroup="group", zone="zone",
                    backend="rgw.default", port=443, endpoint="gw.example.test", certificateRef="gw-tls", policy="")
        request = {"objectBucket": body}
        rgw.validate_bucket(request, [])
        with self.assertRaises(native.Refusal):
            rgw.validate_bucket({"objectBucket": dict(body, endpoint="", certificateRef="")}, [])
        with self.assertRaises(native.Refusal):
            rgw.bucket_material(request, "object_bucket", {"gatewayCertificate": "unknown"})
        with tempfile.TemporaryDirectory() as folder:
            cert = Path(folder) / "cert.pem"
            subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                            "-keyout", str(Path(folder) / "key.pem"), "-out", str(cert),
                            "-subj", "/CN=gw.example.test", "-addext", "subjectAltName=DNS:gw.example.test"],
                           check=True, capture_output=True)
            private = dict(gatewayCertificate=cert.read_text(), gatewayCA=cert.read_text())
            context, pin = rgw.bucket_material(request, "observe", private)
            server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
            server.load_cert_chain(cert, Path(folder) / "key.pem")
            self.exchange(server, (context, pin))
            w = object.__new__(rgw.ObjectWorker)
            w.request = {"gateway": dict(endpoint=body["endpoint"], bindings=["active"])}
            w.tls = rgw.material(w.request, "observe", private)
            with patch.object(rgw, "served", return_value=(rgw.leaf(private["gatewayCertificate"]), True)) as served:
                self.assertIsNone(w.secured("192.0.2.8", 443))
                served.assert_called_once_with("192.0.2.8", 443, body["endpoint"], ca=private["gatewayCA"])
            with self.assertRaises(native.Refusal):
                rgw.material(w.request, "observe", dict(private, gatewayCA="untrusted"))
            with self.assertRaises(native.Refusal):
                rgw.material(w.request, "observe", {"gatewayCertificate": private["gatewayCertificate"]})
        self.assertTrue(context.check_hostname)
        self.assertEqual(ssl.CERT_REQUIRED, context.verify_mode)
        self.assertEqual(32, len(pin))
        with patch.object(rgw.socket, "create_connection"), patch.object(context, "wrap_socket") as tls:
            channel = tls.return_value.__enter__.return_value
            channel.getpeercert.return_value = b"different leaf"
            answer = rgw.s3_exchange(body["endpoint"], 443, "GET", "/archives", "policy", b"",
                                     {"accessKey": "a", "secretKey": "s"}, "group", tls=(context, pin))
            self.assertIsNone(answer)
            self.assertEqual(body["endpoint"], tls.call_args.kwargs["server_hostname"])
            channel.sendall.assert_not_called()


class GatewayUpdateEvidence(unittest.TestCase):
    DIGEST = "a" * 64

    def evidence(self, **changes):
        value = {"version": evidence.GATEWAY_UPDATE_EVIDENCE, "request": self.DIGEST, "owner": "operation", "gateway": "rgw-default",
                 "fsid": "00000000-0000-4000-8000-000000000001", "state": "completed", "daemons": 2}
        value.update(changes)
        return value

    # Proves: CEPH-RESOURCES-54
    def test_publishes_update_and_observation(self):
        for state in ("completed", "pinned", "partial"):
            result, refused = protocol.completion({"evidence": self.evidence(state=state), "digest": self.DIGEST, "observed": True})
            self.assertIsNone(refused)
            self.assertEqual(result["state"], state)
        self.assertIsNone(protocol.completion({"evidence": self.evidence(), "digest": self.DIGEST, "observed": False})[1])
        for state in ("pinned", "partial"):
            self.assertIsNotNone(protocol.completion({"evidence": self.evidence(state=state), "digest": self.DIGEST, "observed": False})[1])

    # Proves: CEPH-RESOURCES-54
    def test_refuses_open_or_foreign_evidence(self):
        for value, digest in ((self.evidence(state="unknown"), self.DIGEST), (self.evidence(daemons=-1), self.DIGEST),
                              (self.evidence(daemons=True), self.DIGEST), (self.evidence(), "b" * 64),
                              (dict(self.evidence(), rgwSTSKey="AAAAbbbbCCCCdd01"), self.DIGEST)):
            with self.assertRaises(native.Refusal):
                evidence.gateway_update_evidence(value, digest)


if __name__ == "__main__":
    unittest.main()
