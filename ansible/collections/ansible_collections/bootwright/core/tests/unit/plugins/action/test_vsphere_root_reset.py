"""Synthetic vCenter for the root VMDK reset. No test opens a network connection."""

from __future__ import annotations

import hashlib
import json
from types import SimpleNamespace as NS
from unittest.mock import Mock

import pytest
from pyVmomi import vim

from ansible_collections.bootwright.core.plugins.module_utils import vsphere_hardware as hw
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_machine as machine
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_media as media
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_root_reset as root_reset
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_session as api
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

DEVICE = vim.vm.device
BUDGETS = {"cancelSeconds": 60, "createSeconds": 1500, "overheadSeconds": 900, "taskSeconds": 300, "tasks": 12}
REMOVAL = "op-" + "a" * 32
MARK = REMOVAL + "/machines"
# The file Go's RootResetBacking derives for MARK in the VM home [ds] node/.
TARGET = "[ds] node/root-c503831ddd1cec10a6201551aa483d5e.vmdk"
FOREIGN = "[ds] other/other.vmdk"
IDENTITY = {"block": "machine-node", "context": "sample", "object": "node", "ownershipId": "ctx-" + "c" * 32}
OWNER = hashlib.sha256("\0".join(("bootwright.substrate.vsphere.incarnation-v1", "sample", "node", IDENTITY["ownershipId"])).encode()).hexdigest()


class Killed(BaseException):
    """The resetting process dying at a vCenter write: nothing after it runs."""


class VCenter:
    """One VM with a root and a data VMDK, its datastore files and its reconfigurations."""

    def __init__(self, monkeypatch):
        stub = Mock()
        stub.InvokeAccessor.side_effect = lambda _mo, info: {"name": "ds", "summary": NS(accessible=True)}[info.name]
        self.store = vim.Datastore("datastore-1", stub)
        self.files = {}
        self.created = 0
        self.destroyed = []
        self.kill = None
        self.calls = 0
        self.keep_destroyed = False
        controller = DEVICE.ParaVirtualSCSIController(key=1000, busNumber=0)
        root = self.disk(2000, 0, "6000c290-0000-0000-0000-000000000001", "[ds] node/node.vmdk")
        data = self.disk(2001, 1, "6000c290-0000-0000-0000-000000000002", "[ds] node/node_1.vmdk")
        self.vm = NS(config=NS(instanceUuid="vm-uuid", changeVersion="1", files=NS(vmPathName="[ds] node/node.vmx"), template=False,
                               hardware=NS(device=[controller, root, data]), extraConfig=[], firmware="efi",
                               bootOptions=hw.order_options(vim, 2000)),
                     runtime=NS(powerState="poweredOff"), snapshot=None, recentTask=[], _moId="vm-1", name="node")
        self.receipts = [hw.disk_receipt(vim, "root", root), hw.disk_receipt(vim, "data", data)]
        self.set({api.OWNER: OWNER + ":op-42", api.OPERATION: "machine-node", machine.DISKS: canonical(self.receipts).decode(),
                  "disk.EnableUUID": "TRUE"})
        self.vm.ReconfigVM_Task = Mock(side_effect=self.reconfigure)
        session = Mock(vim=vim)
        session.vim, session.uuid = vim, "vc-uuid"
        session.pinned_vm.return_value = self.vm
        session.guard.side_effect = self.guard
        session.wait.side_effect = lambda task, **_: task
        session.content.virtualDiskManager.QueryVirtualDiskUuid.side_effect = self.query
        self.session = session
        self.dc = NS(datastore=[self.store])
        monkeypatch.setattr(api, "placement", lambda *_: (self.dc, None, None, None, self.store))
        monkeypatch.setattr(media, "resolve", lambda *_: (self.dc, self.store))

    def disk(self, key, unit, uuid, name):
        backing = DEVICE.VirtualDisk.FlatVer2BackingInfo(datastore=None, fileName=name, diskMode="persistent", uuid=uuid)
        backing.datastore = self.store
        self.files[name] = uuid
        return DEVICE.VirtualDisk(key=key, controllerKey=1000, unitNumber=unit, backing=backing, capacityInKB=2 << 20)

    def set(self, settings):
        current = api.options(self.vm.config)
        current.update(settings)
        self.vm.config.extraConfig = [vim.option.OptionValue(key=k, value=v) for k, v in current.items() if v != ""]

    def guard(self, checked):
        assert checked is self.vm
        return self.vm.config

    def query(self, name, datacenter):
        assert datacenter is self.dc
        if name not in self.files:
            raise vim.fault.FileNotFound()
        return self.files[name].replace("-", " ")

    def reconfigure(self, spec):
        self.calls += 1
        if self.kill == ("before", self.calls):
            raise Killed(self.calls)
        assert spec.changeVersion == self.vm.config.changeVersion
        devices = self.vm.config.hardware.device
        for change in spec.deviceChange or []:
            if change.operation == "remove":
                devices = [d for d in devices if d.key != change.device.key]
                if change.fileOperation == "destroy":
                    self.destroyed.append(change.device.backing.fileName)
                    if not self.keep_destroyed:
                        del self.files[change.device.backing.fileName]
            else:
                name = change.device.backing.fileName
                assert change.operation == "add" and change.fileOperation == "create" and name == TARGET and name not in self.files
                self.created += 1
                devices.append(self.disk(2001 + self.created, change.device.unitNumber, "6000c290-0000-0000-0000-00000000010%d" % self.created, name))
                devices[-1].capacityInKB = change.device.capacityInKB
        self.vm.config.hardware.device = devices
        self.set(api.options(spec))
        if spec.bootOptions:
            self.vm.config.bootOptions = spec.bootOptions
        self.vm.config.changeVersion = str(int(self.vm.config.changeVersion) + 1)
        if self.kill == ("after", self.calls):
            raise Killed(self.calls)

    def pin(self):
        return dict(answered=True, owned=True, postcondition=True, vcenterUUID="vc-uuid", moRef="vm-1", instanceUUID="vm-uuid",
                    owner=OWNER + ":op-42", power="poweredOff", disks=self.receipts, vmHome="[ds] node/node.vmx",
                    stagingDatastoreRef="datastore-1")


def request():
    return dict(version="machine-vsphere-v1", tlsVerify=True, budgets=BUDGETS, identity=IDENTITY, owner=OWNER, name="node", template="",
                cpu=2, memoryMiB=2048, diskGiB=2, dataDisks=[{"name": "data", "sizeGiB": 2}], interfaces=[{"name": "ens1", "mtu": 1500}],
                datacenter="/dc", stagingDatastore="/dc/datastore/ds", stagingFolder="stage")


def material(center, step="machines"):
    return dict(operation="op-42", block="machine-node", registered="", intents="[]", pinned=json.dumps(center.pin()),
                rootReset=REMOVAL, rootResetStep=step)


def sealed(center):
    options = api.options(center.vm.config)
    root = dict(hw.disks(vim, center.vm.config))[(0, 0)]
    return (options[hw.ROOT_RESET] == MARK and options[machine.DISKS] == canonical([hw.disk_receipt(vim, "root", root), center.receipts[1]]).decode()
            and root.backing.uuid != center.receipts[0]["uuid"] and root.capacityInKB == 2 << 20 and root.backing.fileName == TARGET
            and hw.boot_order(vim, center.vm.config, root.key))


def recorded(center, observed):
    """The Machine's evidence the engine recorded after the reset: the only pin a reset root is owned by."""
    return dict(center.pin(), disks=observed["disks"], rootReset=MARK)


def foreign_root(center, mark):
    """Another VM's VMDK attached in the root slot with a reseal and a reset mark written into the VM's own options."""
    root = center.disk(2005, 0, "6000c290-0000-0000-0000-000000000099", FOREIGN)
    center.vm.config.hardware.device = [d for d in center.vm.config.hardware.device if d.key != 2000] + [root]
    center.set({hw.ROOT_RESET: mark, machine.DISKS: canonical([hw.disk_receipt(vim, "root", root), center.receipts[1]]).decode()})


def test_root_reset_replaces_only_the_owned_root_vmdk_under_the_revision(monkeypatch):
    center = VCenter(monkeypatch)
    changed, observed = root_reset.reset(center.session, request(), material(center))
    assert changed and observed["postcondition"] and observed["rootReset"] == MARK and sealed(center)
    assert center.destroyed == ["[ds] node/node.vmdk"] and center.created == 1 and center.calls == 3
    assert observed["disks"][1] == center.receipts[1] and observed["disks"][0]["uuid"] != center.receipts[0]["uuid"]
    assert root_reset.reset(center.session, request(), material(center)) == (False, observed)
    assert center.calls == 3 and center.destroyed == ["[ds] node/node.vmdk"]


@pytest.mark.parametrize("when", ["before", "after"])
@pytest.mark.parametrize("point", [1, 2, 3])
def test_root_reset_killed_at_each_write_resumes_without_recreating(monkeypatch, point, when):
    """A kill before or after vCenter applies the pending mark, the replacement or the reseal leaves a VM the
    next reset converges: the owned root VMDK destroyed once, one blank VMDK created, the data VMDK untouched."""
    center = VCenter(monkeypatch)
    center.kill = (when, point)
    with pytest.raises(Killed):
        root_reset.reset(center.session, request(), material(center))
    center.kill = None
    changed, observed = root_reset.reset(center.session, request(), material(center))
    assert observed["postcondition"] and sealed(center) and changed == (point < 3 or when == "before")
    assert center.destroyed == ["[ds] node/node.vmdk"] and center.created == 1
    assert center.files["[ds] node/node_1.vmdk"] == center.receipts[1]["uuid"]


def test_a_pending_mark_over_the_untouched_root_replaces_it(monkeypatch):
    center = VCenter(monkeypatch)
    center.set({hw.ROOT_RESET: MARK + hw.PENDING})
    assert root_reset.reset(center.session, request(), material(center))[1]["postcondition"]
    assert center.calls == 2 and center.destroyed == ["[ds] node/node.vmdk"]


@pytest.mark.parametrize("change", ["uuid", "size", "key"])
def test_root_reset_refuses_a_foreign_root(monkeypatch, change):
    center = VCenter(monkeypatch)
    root = center.vm.config.hardware.device[1]
    if change == "uuid":
        root.backing.uuid = "6000c290-0000-0000-0000-000000000099"
    elif change == "size":
        root.capacityInKB = 4 << 20
    else:
        root.key = 2005
    with pytest.raises(api.Refused) as refusal:
        root_reset.reset(center.session, request(), material(center))
    assert (change == "size" or refusal.value.code == "identity-mismatch") and center.calls == 0 and not center.destroyed


def test_a_pending_reset_over_a_disk_it_did_not_create_refuses(monkeypatch):
    center = VCenter(monkeypatch)
    center.set({hw.ROOT_RESET: MARK + hw.PENDING})
    root = center.vm.config.hardware.device[1]
    root.backing.uuid, root.capacityInKB = "6000c290-0000-0000-0000-000000000099", 4 << 20
    with pytest.raises(api.Refused, match="did not create"):
        root_reset.reset(center.session, request(), material(center))
    assert center.calls == 0 and not center.destroyed


def test_a_pending_reset_adopts_only_the_file_it_named_never_a_fresh_looking_disk(monkeypatch):
    """A flat, persistent, unshared VMDK of the frozen size on the selected datastore, with a new identity,
    is still not the blank this reset created unless its backing is the file the mark names in the VM home."""
    center = VCenter(monkeypatch)
    center.set({hw.ROOT_RESET: MARK + hw.PENDING})
    foreign = center.disk(2005, 0, "6000c290-0000-0000-0000-000000000099", FOREIGN)
    center.vm.config.hardware.device = [d for d in center.vm.config.hardware.device if d.key != 2000] + [foreign]
    with pytest.raises(api.Refused, match="did not create") as refusal:
        root_reset.reset(center.session, request(), material(center))
    assert refusal.value.code == "identity-mismatch" and center.calls == 0 and not center.destroyed
    assert api.options(center.vm.config)[machine.DISKS] == canonical(center.receipts).decode()


def test_a_sealed_mark_over_a_foreign_root_never_reads_blank(monkeypatch):
    center = VCenter(monkeypatch)
    foreign_root(center, MARK)
    changed, observed = root_reset.reset(center.session, request(), material(center))
    assert not changed and not observed["postcondition"] and center.calls == 0 and not center.destroyed


@pytest.mark.parametrize("mark", [MARK, "op-" + "b" * 32 + "/x", MARK + hw.PENDING])
def test_a_root_the_vm_claims_reset_is_never_destroyed_by_its_removal(monkeypatch, mark):
    """The confused deputy: another VM's VMDK in the root slot, with a reseal and a reset mark the VM's own
    options claim, is a changed disk to the Machine's removal, which destroys nothing."""
    center = VCenter(monkeypatch)
    foreign_root(center, mark)
    monkeypatch.setattr(media, "attachment", lambda *_: (None, None))
    monkeypatch.setattr(media, "prove_empty", lambda *_: None)
    center.vm.UnregisterVM = Mock()
    applied = dict(material(center))
    del applied["rootReset"], applied["rootResetStep"]
    with pytest.raises(api.Refused, match="differs from the original operation"):
        machine.block(center.session, "destroy", request(), applied)
    with pytest.raises(api.Refused):
        hw.port_disks(vim, center.vm.config, dict(center.pin()))
    assert center.calls == 0 and not center.destroyed and FOREIGN in center.files and not center.vm.UnregisterVM.called


def test_a_replaced_root_that_survives_names_its_file_and_the_manual_remedy(monkeypatch):
    center = VCenter(monkeypatch)
    center.keep_destroyed = True
    with pytest.raises(api.Refused) as refusal:
        root_reset.reset(center.session, request(), material(center))
    assert "[ds] node/node.vmdk" in str(refusal.value) and "delete" in str(refusal.value) and center.calls == 2
    assert api.options(center.vm.config)[hw.ROOT_RESET] == MARK + hw.PENDING


def test_a_changed_revision_refuses_the_reset(monkeypatch):
    center = VCenter(monkeypatch)
    reads = []

    def moving(checked):
        reads.append(checked)
        if len(reads) == 2:
            center.vm.config.changeVersion = "7"
        return center.guard(checked)
    center.session.guard.side_effect = moving
    with pytest.raises(api.Refused, match="changed after the hardware proof"):
        root_reset.reset(center.session, request(), material(center))
    assert center.calls == 0 and not center.destroyed


@pytest.mark.parametrize("setting", [{hw.ROOT_RESET: "op-" + "b" * 32 + "/machines" + hw.PENDING}, {"bootwright.removed": "x"}])
def test_another_reset_or_a_retiring_vm_refuses(monkeypatch, setting):
    center = VCenter(monkeypatch)
    center.set(setting)
    with pytest.raises(api.Refused):
        root_reset.reset(center.session, request(), material(center))
    assert center.calls == 0 and not center.destroyed


def test_a_running_or_template_machine_is_not_reset(monkeypatch):
    center = VCenter(monkeypatch)
    center.vm.runtime.powerState = "poweredOn"
    with pytest.raises(api.Refused) as refusal:
        root_reset.reset(center.session, request(), material(center))
    assert refusal.value.code == "machine-running"
    with pytest.raises(api.Refused, match="template"):
        root_reset.reset(center.session, dict(request(), template="/dc/vm/source"), material(center))
    assert center.calls == 0


def test_the_reading_names_the_mark_and_proves_it_only_once_sealed(monkeypatch):
    center = VCenter(monkeypatch)
    observed = root_reset.read(center.session, request(), material(center))
    assert not observed["postcondition"] and observed["rootReset"] == "" and observed["disks"] == center.receipts
    root_reset.reset(center.session, request(), material(center))
    assert not root_reset.read(center.session, request(), material(center, step="other"))["postcondition"]


def test_reading_a_pending_reset_with_no_root_allows_continuation(monkeypatch):
    center = VCenter(monkeypatch)
    center.set({hw.ROOT_RESET: MARK + hw.PENDING})
    center.vm.config.hardware.device = [d for d in center.vm.config.hardware.device if d.key != 2000]
    del center.files[center.receipts[0]["backing"]]
    observed = root_reset.read(center.session, request(), material(center))
    assert not observed["postcondition"] and observed["disks"] == center.receipts[1:] and center.calls == 0
    changed, observed = root_reset.reset(center.session, request(), material(center))
    assert changed and observed["postcondition"] and center.destroyed == [] and center.created == 1


@pytest.mark.parametrize("difference", ["old backing", "boot order", "boot ISO"])
def test_a_sealed_mark_does_not_replace_the_live_reset_proofs(monkeypatch, difference):
    center = VCenter(monkeypatch)
    original = center.receipts[0]
    root_reset.reset(center.session, request(), material(center))
    if difference == "old backing":
        center.files[original["backing"]] = original["uuid"]
    elif difference == "boot order":
        center.vm.config.bootOptions = hw.order_options(vim, original["key"])
    else:
        center.set({"bootwright.bootISO": "[ds] node/old.iso"})
    observed = root_reset.read(center.session, request(), material(center))
    assert not observed["postcondition"] and center.calls == 3


def test_a_reset_root_is_owned_only_through_the_recorded_evidence(monkeypatch):
    center = VCenter(monkeypatch)
    _changed, observed = root_reset.reset(center.session, request(), material(center))
    hw.port_disks(vim, center.vm.config, recorded(center, observed))
    with pytest.raises(api.Refused):
        hw.port_disks(vim, center.vm.config, dict(center.pin()))


def test_a_reset_root_is_destroyed_with_the_machine_from_the_recorded_evidence(monkeypatch):
    center = VCenter(monkeypatch)
    _changed, observed = root_reset.reset(center.session, request(), material(center))
    monkeypatch.setattr(media, "attachment", lambda *_: (None, None))
    monkeypatch.setattr(media, "prove_empty", lambda *_: None)
    absent = Mock(return_value={"absent": True})
    monkeypatch.setattr(machine, "prove_absent", absent)
    center.vm.UnregisterVM = Mock(side_effect=lambda: setattr(center.session.pinned_vm, "return_value", None))
    applied = dict(material(center), pinned=json.dumps(recorded(center, observed)))
    del applied["rootReset"], applied["rootResetStep"]
    assert machine.block(center.session, "destroy", request(), applied) == (True, {"absent": True})
    assert sorted(center.destroyed) == ["[ds] node/node.vmdk", "[ds] node/node_1.vmdk", TARGET] and not center.files
    assert absent.call_args.args[2]["disks"] == observed["disks"]


def test_a_removal_resumed_after_unregister_proves_the_reset_root_file_absent(monkeypatch):
    center = VCenter(monkeypatch)
    _changed, observed = root_reset.reset(center.session, request(), material(center))
    center.session.lookup.return_value = center.store
    del center.files["[ds] node/node_1.vmdk"]
    req = dict(request(), datastore="/dc/datastore/ds")
    with pytest.raises(api.Refused, match="still exists"):
        machine.prove_disks_absent(center.session, req, recorded(center, observed), center.dc)
    del center.files[TARGET]
    machine.prove_disks_absent(center.session, req, recorded(center, observed), center.dc)


def test_the_action_routes_only_a_marked_observe_or_root_reset_to_the_reset(monkeypatch):
    from contextlib import nullcontext
    from ansible_collections.bootwright.core.plugins.action import substrate_vsphere_api as action

    session = Mock(uuid="vc-uuid")
    monkeypatch.setattr(action, "connect", Mock(return_value=nullcontext(session)))
    block = Mock(return_value=(False, {"from": "machine"}))
    read = Mock(return_value={"from": "read"})
    reset = Mock(return_value=(True, {"from": "reset"}))
    monkeypatch.setattr(machine, "block", block)
    monkeypatch.setattr(root_reset, "read", read)
    monkeypatch.setattr(root_reset, "reset", reset)
    req = dict(request(), server="https://vc.example.test:8443")
    secrets = dict(controllerUser="u", controllerPassword="p", controllerCA="c")
    marked = dict(operation="op-42", block="machine-node", rootReset=REMOVAL, rootResetStep="machines")
    assert action.execute("observe", dict(request=req, material=secrets, values=marked), False) == {"changed": False, "observation": {"from": "read"}}
    assert action.execute("root_reset", dict(request=req, material=secrets, values=marked), False) == {"changed": True, "observation": {"from": "reset"}}
    for operation in ("apply", "destroy"):
        with pytest.raises(api.Refused, match="invalid root reset operation"):
            action.execute(operation, dict(request=req, material=secrets, values=marked), False)
    with pytest.raises(api.Refused, match="invalid root reset operation"):
        action.execute("root_reset", dict(request=req, material=secrets, values=dict(marked, rootReset="")), False)
    unmarked = dict(request=req, material=secrets, values=dict(operation="op-42", block="machine-node"))
    assert action.execute("observe", unmarked, False)["observation"] == {"from": "machine"}
    assert read.call_count == 1 and reset.call_count == 1 and block.call_count == 1
