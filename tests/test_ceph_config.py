"""Exercise the closed cluster configuration of the native Ceph worker."""

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, ceph_native_validate

POOLS = {"osd_pool_default_size": "2", "osd_pool_default_min_size": "2"}
MEMORY = {"osd_memory_target_autotune": "false", "osd_memory_target": "4294967296"}


class ClusterConfig(unittest.TestCase):
    def test_admits_the_closed_pairs(self):
        # Proves: CEPH-85
        for config in ({"global": POOLS}, {"osd": MEMORY}, {"global": POOLS, "osd": MEMORY}):
            ceph_native_validate.validate_config({"config": config})
        ceph_native_validate.validate_config({"config": {}})

    def test_refuses_anything_else(self):
        # Proves: CEPH-85
        for config in (
            [],
            {"mon": {"mon_max_pg_per_osd": "250"}},
            {"global": {**POOLS, "osd_pool_default_pg_num": "8"}},
            {"global": {"osd_pool_default_size": "2"}},
            {"global": {**POOLS, "osd_pool_default_size": 2}},
            {"osd": {"osd_memory_target": "4294967296"}},
            {"osd": {**MEMORY, "osd_memory_target_autotune": "maybe"}},
            {"osd": {**MEMORY, "osd_memory_target": "4G"}},
        ):
            with self.assertRaises(ceph_native.Refusal, msg=config):
                ceph_native_validate.validate_config({"config": config})

    def test_the_bootstrap_configuration_carries_the_options(self):
        # Proves: CEPH-86
        request = {"config": {"global": POOLS, "osd": MEMORY}, "singleHostDefaults": False}
        self.assertEqual(ceph_native.cluster_config(request), {"global": POOLS, "osd": MEMORY})
        self.assertEqual(ceph_native.cluster_config({"config": {}, "singleHostDefaults": False}), {})


if __name__ == "__main__":
    unittest.main()
