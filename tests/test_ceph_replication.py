"""Offline Ceph replication withdrawal tests. No cluster, credential or service is used."""

import contextlib
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native as native
from ansible_collections.bootwright.core.plugins.module_utils import ceph_replication as relation
from ansible_collections.bootwright.core.plugins.module_utils import ceph_replication_native as mirror

PRIMARY, SECONDARY = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
PEER = "33333333-3333-4333-8333-333333333333"
DIGEST = "a" * 64


class Journal(dict):
    """Records keyed by name; every retraction is logged in order."""

    read = dict.get

    def __init__(self):
        super().__init__()
        self.removed = []

    def write(self, key, value):
        assert self.get(key) in (None, value)
        self[key] = value

    def remove(self, key, expected):
        if key in self:
            assert self[key] == expected
            del self[key]
        self.removed.append(key)


def request(mode="image", final=True):
    images = [{"name": "disk-a", "pool": "rbd"}, {"name": "disk-b", "pool": "rbd"}]
    side = lambda fsid: {"scope": {"owner": "ctx", "fsid": fsid, "bootstrap": "h1", "hosts": [{"name": "h1"}]}, "pool": {"name": "rbd"}}
    result = {"version": mirror.VERSION, "object": "mirror", "mode": mode, "images": images,
              "primary": side(PRIMARY), "secondary": side(SECONDARY)}
    if final:
        result["final"] = True
    return result


def worker(side, mode="image", held=True, final=True):
    w = object.__new__(mirror.ReplicationWorker)
    w.replication = request(mode, final)
    w.side = side
    w.endpoint = w.replication[side]
    w.request = {"owner": "ctx", "fsid": PRIMARY if side == "primary" else SECONDARY}
    w.markers = Journal()
    if held:
        w.markers[w.mark("attempt")] = w.intent()
    w.proved = Mock(return_value=held)
    w.native = Mock(return_value=b"")
    w.rbd_names = Mock(return_value=["disk-a", "disk-b"])
    return w


def info(mode="disabled", peers=()):
    return {"mode": mode, "peers": list(peers)}


class Withdrawal(unittest.TestCase):
    # Proves: CEPH-RESOURCES-55
    def test_peer_is_removed_before_its_pool_is_disabled(self):
        w = worker("secondary")
        w.markers[w.mark("import-attempt")] = w.intent()
        w.markers[w.mark("peer")] = {"uuid": PEER}
        w.mirror = Mock(side_effect=[info("image", [{"uuid": PEER}]), info("image"), info()])
        self.assertEqual(w.withdraw(), {"changed": True})
        self.assertEqual([call.args[1] for call in w.native.call_args_list],
                         [["mirror", "pool", "peer", "remove", "rbd", PEER], ["mirror", "pool", "disable", "rbd"]])
        self.assertTrue(all(call.kwargs == {"text": True} for call in w.native.call_args_list))

    # Proves: CEPH-RESOURCES-55
    def test_peer_without_a_record_of_this_relation_changes_nothing(self):
        w = worker("secondary")
        w.markers[w.mark("peer")] = {"uuid": "44444444-4444-4444-8444-444444444444"}
        w.mirror = Mock(return_value=info("image", [{"uuid": PEER}]))
        with self.assertRaises(native.Refusal):
            w.withdraw()
        w.native.assert_not_called()

    # Proves: CEPH-RESOURCES-55
    def test_primary_disables_each_enabled_image_then_the_pool(self):
        w = worker("primary")
        enabled = {"mirroring": {"state": "enabled", "mode": "journal", "primary": True}}
        states = {"disk-a": [enabled, {}], "disk-b": [{}]}
        w.rbd_info = Mock(side_effect=lambda image: states[image["name"]].pop(0))
        w.mirror = Mock(side_effect=[info("image"), info()])
        self.assertEqual(w.withdraw(), {"changed": True})
        self.assertEqual([call.args[1] for call in w.native.call_args_list],
                         [["mirror", "image", "disable", "rbd/disk-a"], ["mirror", "pool", "disable", "rbd"]])

    # Proves: CEPH-RESOURCES-55
    def test_pool_mode_disables_the_pool_alone(self):
        w = worker("primary", mode="pool")
        w.mirror = Mock(side_effect=[info("pool"), info()])
        w.withdraw()
        self.assertEqual([call.args[1] for call in w.native.call_args_list], [["mirror", "pool", "disable", "rbd"]])

    # Proves: CEPH-RESOURCES-55
    def test_a_pool_that_never_held_the_relation_is_only_checked(self):
        w = worker("primary", held=False)
        w.mirror = Mock(return_value=info())
        self.assertEqual(w.withdraw(), {"changed": False})
        w.native.assert_not_called()
        w.mirror = Mock(return_value=info("image"))
        with self.assertRaises(native.Refusal):
            w.withdraw()
        w.native.assert_not_called()

    # Proves: CEPH-RESOURCES-55
    def test_a_disable_that_does_not_read_back_fails(self):
        w = worker("primary", mode="pool")
        w.mirror = Mock(side_effect=[info("pool"), info("pool")])
        with self.assertRaises(native.Refusal):
            w.withdraw()

    # Proves: CEPH-RESOURCES-55, CEPH-RESOURCES-56
    def test_credential_names_and_token_are_removed_only_when_the_relation_created_them(self):
        w = worker("primary")
        intent = {key: w.intent()[key] for key in ("object", "owner", "primary", "secondary")}
        credential = native.journal_key("replication", "credential-attempt", "mirror")
        custody = Mock()
        w.token_custody = Mock(return_value=custody)
        present = {"client.rbd-mirror-peer": True, "rbd/mirror/peer_client_id": True}

        def run(program, args, **kwargs):
            name = args[2] if args[0] != "config-key" else args[2]
            if args[1] == "get":
                return b"secret" if present[name] else None
            present[name] = False
            return b""

        w.native = Mock(side_effect=run)
        self.assertEqual(w.withdraw_credential(), {"changed": False})
        w.native.assert_not_called()
        w.markers[credential] = intent
        self.assertEqual(w.withdraw_credential(), {"changed": True})
        removed = [call.args[1] for call in w.native.call_args_list if call.args[1][1] == "rm"]
        self.assertEqual(removed, [["auth", "rm", "client.rbd-mirror-peer"], ["config-key", "rm", "rbd/mirror/peer_client_id"]])
        custody.remove.assert_called_once_with(intent)
        self.assertNotIn(credential, w.markers)
        w.markers[credential] = dict(intent, owner="other")
        with self.assertRaises(native.Refusal):
            w.withdraw_credential()

    # Proves: CEPH-RESOURCES-55
    def test_credential_phase_belongs_to_the_last_pair_of_the_primary(self):
        for side, final in (("secondary", True), ("primary", False)):
            envelope = {"request": request(final=final), "host": "h1", "phase": "replication_credential", "side": side, "image": -1, "private": {}}
            with self.assertRaises(native.Refusal):
                mirror.dispatch(envelope)

    # Proves: CEPH-RESOURCES-55, CEPH-RESOURCES-57
    def test_retraction_ends_with_the_attempt_and_needs_a_disabled_pool(self):
        w = worker("secondary")
        for suffix in ("completed", "import-attempt"):
            w.markers[w.mark(suffix)] = w.intent()
        w.markers[w.mark("peer")] = {"uuid": PEER}
        w.markers[w.image_record("disk-a")] = {"id": "abc123", "globalID": PEER}
        w.mirror = Mock(return_value=info("image"))
        with self.assertRaises(native.Refusal):
            w.retract()
        self.assertEqual(w.markers.removed, [])
        w.mirror = Mock(return_value=info())
        w.retract()
        self.assertEqual(w.markers.removed[-1], w.mark("attempt"))
        self.assertEqual(dict(w.markers), {})
        w.retract()

    # Proves: CEPH-RESOURCES-57
    def test_a_foreign_record_is_never_retracted(self):
        w = worker("primary")
        w.markers[w.mark("completed")] = {"object": "someone else"}
        w.mirror = Mock(return_value=info())
        with self.assertRaises(AssertionError):
            w.retract()
        self.assertIn(w.mark("attempt"), w.markers)


class Transports:
    def __init__(self, owned):
        self.calls = []
        self.owned = dict(owned)

    def __getitem__(self, side):
        outer = self

        class Side:
            def replication(self, host, phase, req, which, index=-1, private=None, timeout=660):
                outer.calls.append((side, phase))
                if phase == "replication_pool_observe":
                    return {"owned": outer.owned[side], "ready": False, "completed": False}
                if phase == "replication_image_observe":
                    return {"name": req["images"][index]["name"], "id": "", "globalID": "", "synced": False}
                if phase == "replication_retract":
                    outer.owned[side] = False
                return {"changed": True}
        return Side()


class Sequence(unittest.TestCase):
    # Proves: CEPH-RESOURCES-55, CEPH-RESOURCES-57
    def test_destroy_withdraws_the_peer_first_and_proves_both_pools_unowned(self):
        transports = Transports({"primary": True, "secondary": True})
        with patch.object(relation.native, "validate", lambda value: value):
            result = relation.execute(request(), "destroy", DIGEST, transports)
        phases = [call for call in transports.calls if call[1] not in ("replication_pool_observe", "replication_image_observe")]
        self.assertEqual(phases, [("secondary", "replication_withdraw"), ("primary", "replication_withdraw"),
                                  ("primary", "replication_credential"),
                                  ("secondary", "replication_retract"), ("primary", "replication_retract")])
        evidence = result["evidence"]
        self.assertTrue(result["changed"])
        self.assertFalse(evidence["exists"] or evidence["owned"] or evidence["ready"])
        self.assertEqual([image["synced"] for image in evidence["images"]], [False, False])
        self.assertNotIn("replication_image_observe", [call[1] for call in transports.calls])

    # Proves: CEPH-RESOURCES-55
    def test_only_the_final_pair_removes_the_credential(self):
        transports = Transports({"primary": True, "secondary": True})
        with patch.object(relation.native, "validate", lambda value: value):
            relation.execute(request(final=False), "destroy", DIGEST, transports)
        self.assertNotIn(("primary", "replication_credential"), transports.calls)

    # Proves: CEPH-RESOURCES-55
    def test_a_side_that_keeps_its_records_is_not_reported_removed(self):
        class Stuck(Transports):
            def __getitem__(self, side):
                inner = super().__getitem__(side)
                outer = self

                class Held:
                    def replication(self, host, phase, *args, **kwargs):
                        if phase == "replication_retract":
                            outer.calls.append((side, phase))
                            return {"changed": False}
                        return inner.replication(host, phase, *args, **kwargs)
                return Held()

        with patch.object(relation.native, "validate", lambda value: value):
            result = relation.execute(request(), "destroy", DIGEST, Stuck({"primary": True, "secondary": True}))
        self.assertTrue(result["evidence"]["exists"])

    # Proves: CEPH-RESOURCES-55
    def test_only_an_apply_or_observe_or_destroy_runs(self):
        with patch.object(relation.native, "validate", lambda value: value), self.assertRaises(native.Refusal):
            relation.execute(request(), "forget", DIGEST, Transports({"primary": True, "secondary": True}))


class Protocol(unittest.TestCase):
    # Proves: CEPH-RESOURCES-55
    def test_removed_evidence_completes_only_when_nothing_is_owned(self):
        from ansible_collections.bootwright.core.plugins.action import ceph_replication_protocol as protocol
        evidence = {"version": relation.EVIDENCE_VERSION, "request": DIGEST, "owner": "ctx", "object": "mirror",
                    "primaryFSID": PRIMARY, "secondaryFSID": SECONDARY, "owned": False, "exists": False, "ready": False, "images": []}
        arguments = {"observed": False, "removed": True, "digest": DIGEST, "evidence": evidence}
        self.assertEqual(protocol.completion(arguments)[1], None)
        held = dict(evidence, owned=True, exists=True)
        self.assertIn("withdrawal", protocol.completion(dict(arguments, evidence=held))[1])
        with self.assertRaises(ValueError):
            protocol.completion(dict(arguments, observed=True))


class Retraction(unittest.TestCase):
    # Proves: CEPH-RESOURCES-55
    def test_markers_remove_only_an_unchanged_record(self):
        with tempfile.TemporaryDirectory() as root:
            markers = native.Markers({"fsid": PRIMARY}, root=root)
            os.makedirs(markers.path)
            path = os.path.join(markers.path, "record")
            Path(path).write_bytes(native.canonical({"a": 1}))

            def read(name=None):
                try:
                    return json.loads(Path(markers.path, name).read_bytes())
                except FileNotFoundError:
                    return None

            @contextlib.contextmanager
            def bound(name, expected):
                fd = os.open(markers.path, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    if native.canonical(markers.read(name)) != native.canonical(expected):
                        raise native.Refusal("ownership")
                    yield fd
                finally:
                    os.close(fd)

            markers.read, markers.bound_record = read, bound
            with self.assertRaises(native.Refusal):
                markers.remove("record", {"a": 2})
            self.assertTrue(os.path.exists(path))
            markers.remove("record", {"a": 1})
            self.assertFalse(os.path.exists(path))
            markers.remove("record", {"a": 1})

    # Proves: CEPH-RESOURCES-56
    def test_retained_token_is_deleted_under_its_recorded_identity(self):
        with tempfile.TemporaryDirectory() as root:
            journal = Journal()
            journal.path = root
            custody = native.Custody(Mock(markers=journal), "replication", "-mirror", 1023, lambda data: data)
            scope = {"object": "mirror"}
            material = Path(root, custody.name("material"))
            material.write_bytes(b"token")
            identity = custody.metadata(os.stat(material))
            journal[custody.name("reserved")] = {"version": custody.version, "scope": scope, "custodyID": "0" * 32, "metadata": identity}
            journal[custody.name("id")] = dict(journal[custody.name("reserved")], metadata=custody.metadata(os.stat(material), complete=True))

            @contextlib.contextmanager
            def directory():
                fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    yield fd
                finally:
                    os.close(fd)

            with patch.object(custody, "directory", directory), patch.object(custody, "metadata_record"), \
                    patch.object(native, "registry_exists", lambda handle, name: False):
                custody.remove(scope)
                self.assertFalse(material.exists())
                self.assertEqual(dict(journal), {})
                custody.remove(scope)

    # Proves: CEPH-RESOURCES-56
    def test_swapped_token_file_is_not_deleted(self):
        with tempfile.TemporaryDirectory() as root:
            journal = Journal()
            journal.path = root
            custody = native.Custody(Mock(markers=journal), "replication", "-mirror", 1023, lambda data: data)
            material = Path(root, custody.name("material"))
            material.write_bytes(b"token")
            recorded = custody.metadata(os.stat(material))
            recorded["inode"] += 1
            journal[custody.name("reserved")] = {"version": custody.version, "scope": {"o": 1}, "custodyID": "0" * 32, "metadata": recorded}

            @contextlib.contextmanager
            def directory():
                fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY)
                try:
                    yield fd
                finally:
                    os.close(fd)

            with patch.object(custody, "directory", directory), patch.object(custody, "metadata_record"):
                with self.assertRaises(native.Refusal):
                    custody.remove({"o": 1})
            self.assertTrue(material.exists())


if __name__ == "__main__":
    unittest.main()
