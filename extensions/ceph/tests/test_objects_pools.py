"""Pools: whose they are, their protection, and a start after an interruption at every point."""

import json
import pathlib
import sys
import unittest

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import objects_case  # noqa: E402

from bootwright import ssh  # noqa: E402


class Pools(objects_case.Case):
    def test_each_role_gets_its_protection_and_its_application(self):
        # Proves: CEPH-RESOURCES-58, CEPH-RESOURCES-85, CEPH-RESOURCES-95
        self.objects["StoragePool/files-data"]["spec"]["replicated"] = {"size": 4, "minSize": 3}
        self.build("StoragePool/vms", "StoragePool/files-meta", "StoragePool/files-data", "StoragePool/s3-data")
        found = {name: (one["size"], one["min_size"], list(one["application_metadata"]), one["flags_names"])
                 for name, one in self.ceph.load()["pools"].items()}
        self.assertEqual(found, {".mgr": (3, 2, ["mgr"], "hashpspool"), "vms": (3, 2, ["rbd"], "hashpspool"),
                                 "files-meta": (3, 2, ["cephfs"], "hashpspool"), "files-data": (4, 3, ["cephfs"], "hashpspool"),
                                 "s3-data": (3, 2, ["rgw"], "hashpspool,bulk")})
        self.assertEqual(self.ran("rbd"), [["rbd", "pool", "init", "vms"]])
        entry = json.loads(self.ceph.state["keys"]["owner/StoragePool/vms"])
        self.assertEqual(entry, {"mark": "0123456789abcdef/StoragePool/vms", "id": self.ceph.state["pools"]["vms"]["pool_id"]})

    def test_an_interruption_before_any_change(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-93
        for name in "StoragePool/vms", "StoragePool/s3-data":
            self.assertGreater(self.interrupted(name, "create", "present"), 3)
            before = self.ceph.load()["pools"][".mgr"]
            self.assertGreater(self.interrupted(name, "remove", "absent"), 3)
            self.assertEqual((self.ceph.load()["pools"], self.ceph.state["keys"], self.ceph.state["allowed"]), ({".mgr": before}, {}, []))

    def test_the_name_for_others(self):
        # Proves: CEPH-RESOURCES-96
        """Also when the pool is there already."""
        self.assertEqual([self.do("StoragePool/vms", "create") for _ in range(2)], [{"nativeName": "vms"}] * 2)

    def test_a_pool_of_others_is_never_changed(self):
        # Proves: CEPH-RESOURCES-85, CEPH-RESOURCES-93, SAFETY-2
        self.ceph.pool("vms")
        number = self.ceph.state["pools"]["vms"]["pool_id"]
        for entry in (None, {"mark": "fedcba9876543210/StoragePool/vms", "id": number}, {"mark": "0123456789abcdef/StoragePool/vms", "id": number + 7}):
            self.ceph.state["keys"] = {"owner/StoragePool/vms": json.dumps(entry)} if entry else {}
            self.ceph.file.write_text(json.dumps(self.ceph.state))
            with self.subTest(entry=entry):
                self.assertEqual(self.answer("StoragePool/vms"), "foreign")
                for operation in "create", "remove":
                    self.fails("safety.foreign", "StoragePool/vms", operation, "`vms`")
                    self.assertEqual(self.changes, [])

    def test_somebody_makes_the_pool_right_before_us(self):
        # Proves: CEPH-RESOURCES-85
        write = self.ceph.pool_create

        def second(argv, name, rule):
            self.ceph.pool(name)
            return write(argv, name, rule)
        self.ceph.pool_create = second
        self.fails("safety.foreign", "StoragePool/vms", "create", "at the same time")
        self.assertEqual(self.ceph.load()["keys"], {})
        self.assertEqual(self.answer("StoragePool/vms"), "foreign")

    def test_a_name_that_ceph_refused_is_free_for_others(self):
        # Proves: CEPH-RESOURCES-85, SAFETY-1
        """Else our entry would make a later pool of others ours, and `destroy` would delete it with its data."""
        self.build("StoragePool/files-meta")
        self.ceph.state["budget"] = 2
        self.save()
        self.fails("ceph.command", "StoragePool/vms", "create", "too many placement groups")
        self.assertNotIn("owner/StoragePool/vms", self.ceph.load()["keys"])
        self.ceph.pool("vms", "rbd")
        self.save()
        self.assertEqual(self.answer("StoragePool/vms"), "foreign")

    def test_a_pool_that_ceph_made_before_it_failed_stays_ours(self):
        # Proves: CEPH-RESOURCES-85
        write = self.ceph.pool_create

        def half(*arguments):
            write(*arguments)
            raise objects_case.fake.Refused(5, "Error EIO: input/output error")
        with objects_case.mock.patch.object(self.ceph, "pool_create", half):
            self.fails("ceph.command", "StoragePool/vms", "create", "exit code 5")
        self.assertEqual(self.answer("StoragePool/vms"), "partial")
        self.build("StoragePool/vms")

    def test_deletion_is_allowed_only_for_its_own_command(self):
        # Proves: CEPH-RESOURCES-93
        self.build("StoragePool/vms")
        self.do("StoragePool/vms", "remove")
        self.assertEqual([" ".join(argv[1:5]) for argv in self.changes], [
            *["tell mon.ceph-0%d config set" % number for number in (1, 2, 3)], "osd pool rm vms",
            *["tell mon.ceph-0%d config unset" % number for number in (1, 2, 3)], "config-key rm owner/StoragePool/vms"])
        self.do("StoragePool/vms", "remove")
        self.assertEqual(self.changes, [])

        # Also when Ceph refuses the deletion.
        self.build("StoragePool/files-meta", "StoragePool/files-data", "FileSystem/files")
        self.fails("ceph.command", "StoragePool/files-meta", "remove", "in use by CephFS")
        self.assertEqual(self.ceph.load()["allowed"], [])
        self.assertEqual(self.answer("StoragePool/files-meta"), "present")

    def test_a_pool_that_others_deleted_is_made_again(self):
        # Proves: CEPH-RESOURCES-85
        self.build("StoragePool/vms")
        first = self.ceph.load()["pools"].pop("vms")
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        self.assertEqual(self.answer("StoragePool/vms"), "absent")
        self.build("StoragePool/vms")
        self.assertNotEqual(self.ceph.load()["pools"]["vms"]["pool_id"], first["pool_id"])

    def test_too_many_placement_groups(self):
        # Proves: CEPH-RESOURCES-83
        self.build("StoragePool/s3-data")
        self.ceph.state["budget"] = 2
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        self.fails("ceph.command", "StoragePool/vms", "create", "too many placement groups. Pools with `bulk` start with their full share. These have it: `s3-data`.")

        def refuse(argv, name, rule):
            raise objects_case.fake.Refused(22, "Error EINVAL: unknown option")
        self.ceph.pool_create = refuse
        message = self.fails("ceph.command", "StoragePool/vms", "create", "exit code 22: Error EINVAL: unknown option")
        self.assertNotIn("placement groups", message)

    def test_real_values_for_capture(self):
        # Proves: CEPH-RESOURCES-95, CALLS-4
        self.build("StoragePool/vms", "StoragePool/s3-data")
        self.assertEqual(self.do("StoragePool/vms", "read").outputs["declared"], {})
        self.ceph.state["pools"]["vms"].update(size=5, flags_names="hashpspool,bulk")
        self.ceph.state["pools"]["s3-data"].update(min_size=1)
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        found = self.do("StoragePool/vms", "read")
        self.assertEqual((found.name, found.outputs["declared"]), ("present", {
            "StoragePool.spec.replicated": {"size": 5}, "StoragePool.spec.config.autoscale.bulk": True}))
        found = self.do("StoragePool/s3-data", "read")
        self.assertEqual((found.name, found.outputs["declared"]), ("present", {
            "StoragePool.spec.replicated": {"minSize": 1}, "StoragePool.spec.config.autoscale.bulk": True}))
        # What no field of the input shows was not finished.
        self.ceph.state["pools"]["s3-data"].update(application_metadata={})
        self.ceph.file.write_text(json.dumps(self.ceph.state))
        found = self.do("StoragePool/s3-data", "read")
        self.assertEqual((found.name, found.reason), ("partial", "it is not enabled for `rgw`"))

    def test_no_answer_is_no_absence(self):
        # Proves: SAFETY-3
        self.away = {"ceph-01"}
        self.assertEqual(self.answer("StoragePool/vms"), "absent")
        self.away = {"ceph-01", "ceph-02", "ceph-03"}
        for operation in "read", "create", "remove":
            with self.assertRaises(ssh.NotConnected):
                self.do("StoragePool/vms", operation)


class Stretch(objects_case.Case):
    stretch = True

    def test_every_pool_is_on_the_rule_of_both_sites(self):
        # Proves: CEPH-RESOURCES-8, CEPH-RESOURCES-97
        self.build("StoragePool/vms")
        pool = self.ceph.load()["pools"]["vms"]
        self.assertEqual((pool["size"], pool["min_size"], pool["crush_rule"]), (4, 2, 9))
        self.interrupted("StoragePool/files-meta", "create", "present")
        # The input has no field for either, so the core could not see that it is not finished.
        for changed, reason in (({"crush_rule": 0}, "the pool `vms` is not on `stretch_rule`"),
                                ({"size": 3}, "the pool `vms` has 3 replicas and a minimum of 2 instead of 4 and 2"),
                                ({"min_size": 1}, "the pool `vms` has 4 replicas and a minimum of 1 instead of 4 and 2")):
            state = dict(self.ceph.load(), pools=dict(self.ceph.state["pools"], vms=dict(pool, **changed)))
            self.ceph.file.write_text(json.dumps(state))
            self.assertEqual(self.do("StoragePool/vms", "read").outputs["declared"], {})
            found = self.do("StoragePool/vms", "read")
            self.assertEqual((found.name, found.reason), ("partial", reason))


if __name__ == "__main__":
    unittest.main()
