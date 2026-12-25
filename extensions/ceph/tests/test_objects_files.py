"""File systems: the metadata servers, the groups, the pools, and a start after an interruption at every point."""

import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_case  # noqa: E402

FILES = "FileSystem/files"


class Files(objects_case.Case):
    def setUp(self):
        super().setUp()
        self.build("StoragePool/files-meta", "StoragePool/files-data")

    def test_the_file_system_serves_as_declared(self):
        # Proves: CEPH-RESOURCES-15, CEPH-RESOURCES-87, CEPH-RESOURCES-95
        self.build(FILES)
        self.assertEqual(self.ran("ceph", "fs", "new"), [["ceph", "fs", "new", "files", "files-meta", "files-data"]])
        self.assertEqual(self.ran("ceph", "fs", "set"), [["ceph", "fs", "set", "files", "allow_standby_replay", "true"]])
        self.assertFalse([argv for argv in self.ceph.commands if "--force" in argv or "volume" in argv])
        self.assertEqual(self.do(FILES, "read").outputs["declared"], {
            "FileSystem.spec.metadataPoolRef": "files-meta", "FileSystem.spec.defaultDataPoolRef": "files-data",
            "FileSystem.spec.config.mds": {"activeCount": 1, "standbyCountWanted": 1, "standbyReplay": True},
            "FileSystem.spec.config.subvolumeGroups": [{"name": "csi"}]})

    def test_an_interruption_before_any_change(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-93
        before = self.ceph.load()["pools"]
        self.assertEqual(self.interrupted(FILES, "create", "present"), 5)
        self.assertEqual(self.interrupted(FILES, "remove", "absent"), 3)
        self.assertEqual((self.ceph.load()["filesystems"], self.ceph.state["pools"]), ({}, before))
        self.assertNotIn("owner/FileSystem/files", self.ceph.state["keys"])

    def test_a_removal_that_was_interrupted_can_be_taken_back(self):
        # Proves: CEPH-RESOURCES-85
        self.build(FILES)
        try:
            self.do(FILES, "remove", stop=2)
        except objects_case.Stopped:
            pass
        self.assertFalse(self.ceph.load()["filesystems"]["files"]["joinable"])
        self.build(FILES)

    def test_a_file_system_of_others(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-93
        self.ceph.fs_new("files", "files-meta", "files-data")
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        self.assertEqual(self.answer(FILES), "foreign")
        for operation in "create", "remove":
            self.fails("safety.foreign", FILES, operation, "`files`")
            self.assertEqual(self.changes, [])

    def test_somebody_makes_it_right_before_us(self):
        # Proves: CEPH-RESOURCES-85
        write = self.ceph.fs_new

        def second(*names):
            write(*names)
            return write(*names)
        self.ceph.fs_new = second
        self.fails("safety.foreign", FILES, "create", "at the same time")
        self.assertNotIn("owner/FileSystem/files", self.ceph.load()["keys"])

    def test_a_pool_with_data_is_refused_by_ceph(self):
        # Proves: CEPH-RESOURCES-15
        self.build(FILES)
        self.do(FILES, "remove")
        self.fails("ceph.command", FILES, "create", "destroy `files-meta` and `files-data` too, then apply again.")
        self.assertIn("already contains some objects", self.said[-1])

    def test_real_values_for_capture(self):
        # Proves: CEPH-RESOURCES-95, CALLS-4
        self.build(FILES)
        one = self.ceph.state["filesystems"]["files"]
        one.update(max_mds=2, allow_standby_replay=False, groups=["other"])
        self.ceph.pool("faster", "cephfs")
        one["data_pool"] = "faster"
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        found = self.do(FILES, "read")
        self.assertEqual((found.name, found.reason, self.changed(FILES, found)), ("present", "", {
            "FileSystem.spec.defaultDataPoolRef": "faster",
            "FileSystem.spec.config.mds": {"activeCount": 2, "standbyCountWanted": 1, "standbyReplay": False},
            "FileSystem.spec.config.subvolumeGroups": [{"name": "other"}]}))
        # A field that the input leaves out is given only when it is not what `create` sets.
        del self.objects[FILES]["spec"]["config"]
        self.assertEqual(self.do(FILES, "read").outputs["declared"]["FileSystem.spec.config.mds"], {"activeCount": 2})

    def test_too_few_metadata_servers(self):
        # Proves: CEPH-RESOURCES-95, SAFETY-1, CEPH-40
        self.build(FILES)
        self.ceph.state["mds"] = ["files.ceph-01.a", "other.ceph-01.d"]
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        found = self.do(FILES, "read")
        self.assertEqual((found.name, found.reason), ("partial", "an active metadata server has no follower"))
        # It needs what Ceph wants now, and not what the input says.
        self.ceph.state["filesystems"]["files"].update(max_mds=2)
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        found = self.do(FILES, "read")
        self.assertEqual((found.name, found.reason), ("partial", "rank 1 has no active metadata server"))
        # The standby of another file system does not count, and the wait names what is missing.
        self.objects[FILES]["spec"]["config"]["mds"] = {"activeCount": 1, "standbyCountWanted": 1}
        self.ceph.state["unplaced"] = "Failed to place 1 daemon(s)"
        self.save()
        with objects_case.short():
            self.fails("ceph.not-ready", FILES, "create", "Last seen: 0 of 1 standby metadata servers are there; "
                       "Failed to place 1 daemon(s)")


if __name__ == "__main__":
    unittest.main()
