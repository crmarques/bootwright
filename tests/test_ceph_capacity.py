"""Exercise native capacity updates with synthetic Ceph responses."""

from pathlib import Path
import sys
import unittest
from unittest.mock import Mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_resources as resources


class Journal(dict):
    read = dict.get

    def owned(self):
        return True

    def confirm_durable(self, key, value):
        assert self[key] == value

    def refresh(self, key, old, value):
        assert self[key] == old
        self[key] = value


class Capacity(unittest.TestCase):
    def setUp(self):
        self.w = w = object.__new__(resources.ResourceWorker)
        self.initial = image = dict(name="image", pool="data", dataPool="", features=[], sizeBytes=1024)
        self.info = dict(name="image", id="abc", size=1024, features=[], format=2)
        w.request = dict(owner="owner", fsid="cluster", action="rbd",
                         rbd=dict(image, sizeBytes=2048, previous=dict(id="abc", config="1024")))
        resources.validate(w.request, [])
        self.mark, self.attempt = w.rbd_marks(image)
        w.markers = Journal({self.mark: image, self.attempt: w.rbd_attempt(image, "abc")})
        w.owned_pool = Mock()
        w.pools = Mock(return_value=[dict(pool_name="data")])
        w.rbd_names = Mock(return_value=["image"])
        w.rbd_info = Mock(return_value=self.info)
        w.rbd_cli = Mock()

    def test_lost_reply(self):
        w = self.w
        evidence = {}
        self.assertFalse(w.observe_rbd(evidence, True))
        prior = w.request["rbd"].pop("previous")
        self.assertTrue(w.observe_rbd(evidence, True))
        w.request["rbd"]["previous"] = prior
        self.assertEqual(evidence["capacityBytes"], "1024")
        self.assertFalse(evidence["resizePending"])

        def resize(*args, **kwargs):
            self.info["size"] = 2048
            raise TimeoutError()

        w.rbd_cli.side_effect = resize
        with self.assertRaises(TimeoutError):
            w.rbd_locked()
        self.assertFalse(w.observe_rbd(evidence, True))
        prior = w.request["rbd"].pop("previous")
        self.assertTrue(w.observe_rbd(evidence, True))
        w.request["rbd"]["previous"] = prior
        self.assertTrue(evidence["resizePending"])
        self.assertTrue(w.rbd_locked()["changed"])
        self.assertTrue(w.observe_rbd(evidence, True))
        self.assertEqual(evidence["capacityBytes"], "2048")
        self.assertEqual(w.markers[self.attempt]["rbd"], self.initial)
        w.rbd_cli.assert_called_once_with("resize", "--size", "2048B", "data/image", json_result=False)

    def test_refusals(self):
        w = self.w
        for bad in (dict(size=4096), dict(id="def"), dict(features=["layering"])):
            w.rbd_info.return_value = dict(self.info, **bad)
            with self.assertRaises(resources.Refusal):
                w.rbd_locked()
        w.rbd_info.return_value = self.info
        w.request["rbd"]["sizeBytes"] = 512
        with self.assertRaises(resources.Refusal):
            w.rbd_locked()
        w.request["rbd"]["sizeBytes"] = 2048
        del w.request["rbd"]["previous"]
        with self.assertRaises(resources.Refusal):
            w.rbd_locked()
        w.rbd_cli.assert_not_called()

    def test_quota(self):
        w = self.w
        volume = dict(name="data", pool="pool", group="", filesystem="share", mode="750", uid=1000, gid=1000, sizeBytes=4096)
        identifier = "01234567-1234-1234-1234-0123456789ab"
        mark, attempt = w.subvolume_marks(volume)
        w.request = dict(owner="owner", fsid="cluster", action="subvolume",
                         subvolume=dict(volume, sizeBytes=0, previous=dict(id=identifier, config="4096")))
        resources.validate(w.request, [])
        w.markers = Journal({mark: volume, attempt: dict(w.subvolume_attempt(volume), nativeId=identifier)})
        w.subvolume_parent = Mock()
        w.subvolume_names = Mock(return_value=["data"])
        w.subvolume_owner = Mock(return_value="owner")
        info = dict(type="subvolume", state="complete", path=w.subvolume_prefix(volume)+identifier,
                    data_pool="pool", pool_namespace="", bytes_quota=4096, uid=1000, gid=1000, mode=0o750)
        w.subvolume_info = Mock(return_value=info)
        w.subvolume_cli = Mock(side_effect=lambda *args, **kwargs: info.update(bytes_quota="infinite"))
        self.assertTrue(w.subvolume_locked()["changed"])
        w.subvolume_cli.assert_called_once_with(("resize",), ("data", "infinite"), ("--no_shrink",), json_result=False)
        self.assertEqual(w.markers[mark]["sizeBytes"], 0)
        self.assertEqual(w.markers[attempt]["subvolume"], volume)
        w.request["subvolume"].update(sizeBytes=8192, previous=dict(id=identifier, config="0"))
        w.subvolume_owner.return_value = "other"
        with self.assertRaises(resources.Refusal):
            w.subvolume_locked()
        self.assertEqual(w.subvolume_cli.call_count, 1)


if __name__ == "__main__":
    unittest.main()
