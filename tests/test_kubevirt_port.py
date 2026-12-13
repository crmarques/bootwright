"""Check machine-port refusal on replacement between allocation and boot."""

import json
from pathlib import Path
import sys
import unittest
from unittest.mock import Mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ansible/collections"))
from ansible_collections.bootwright.core.plugins.module_utils import kubevirt_machine as arm
from ansible_collections.bootwright.core.plugins.module_utils.kubevirt_api import Refused


class Allocation(unittest.TestCase):
    def setUp(self):
        self.vm = arm.name("lab", "node")
        self.root = self.vm + "-root"
        self.owner = "ctx-" + "1" * 32
        pin = dict(vm="vm", rootVolume="volume", rootClaim="claim", owner=self.owner)
        self.host = h = arm.Host(Mock(), "guests", 0, pin=arm.port_pin("cluster", json.dumps(pin)))
        labels = arm.machine_labels(dict(context="lab", object="node", ownershipId=self.owner))
        self.machine = dict(metadata=dict(uid="vm", labels=labels), spec=dict(
            runStrategy="Manual", template=dict(spec=dict(volumes=[dict(name="root", dataVolume=dict(name=self.root))]))))
        self.volume = dict(metadata=dict(uid="volume", labels=labels,
                                        ownerReferences=[dict(uid="vm", controller=True)]),
                           spec=dict(source=dict(blank={})), status=dict(phase="Succeeded"))
        self.claim = dict(metadata=dict(uid="claim", ownerReferences=[dict(uid="volume", controller=True)]),
                          status=dict(phase="Bound"))
        objects = {h.vm(self.vm): self.machine, h.dv(self.root): self.volume, h.pvc(self.root): self.claim}
        h.client.get.side_effect = objects.get
        h.cluster_uid = lambda: "cluster"

    def test_replacement(self):
        self.assertIs(arm.port_vm(self.host, self.vm), self.machine)
        for resource in (self.machine, self.volume, self.claim):
            for key in ("uid", "deletionTimestamp"):
                original = resource["metadata"].copy()
                resource["metadata"][key] = "changed"
                with self.assertRaises(Refused):
                    arm.change_power(self.host, self.vm, "on")
                resource["metadata"] = original
        self.host.client.request.assert_not_called()

    def test_substitution(self):
        volumes = self.machine["spec"]["template"]["spec"]["volumes"]
        volumes[0]["dataVolume"]["name"] = "other"
        with self.assertRaises(Refused):
            arm.port_vm(self.host, self.vm)
        volumes[0]["dataVolume"]["name"] = self.root
        self.claim["metadata"]["ownerReferences"][0]["uid"] = "other"
        with self.assertRaises(Refused):
            arm.port_vm(self.host, self.vm)

    def test_missing_disk_evidence(self):
        for value in ("vm", "null", json.dumps(dict(vm="vm"))):
            with self.assertRaises(Refused):
                arm.port_pin("cluster", value)


if __name__ == "__main__":
    unittest.main()
