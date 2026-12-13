"""Blank a kept vSphere Machine's root VMDK under a staged destroy's mark.

Three guarded reconfigurations, each in the configuration revision its proof
was read from: the pending mark, the replacement (the owned root VMDK
destroyed and a blank one created in its slot) and the reseal of the disk
receipt under the sealed mark. A run stopped between any two resumes from
the pending mark; nothing is destroyed before that mark is on the VM.
"""

from __future__ import annotations

import hashlib
import json

from ansible_collections.bootwright.core.plugins.module_utils import vsphere_hardware as hw
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_machine as machine
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_media as media
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_session as api
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

ROOT = (0, 0)


def mark_of(removal, step):
    mark = "%s/%s" % (removal, step)
    api.require(isinstance(removal, str) and isinstance(step, str) and hw.RESET_MARK.fullmatch(mark), "invalid root reset mark")
    return mark


def pinned(session, req, material):
    owner = machine.validate_request(req, material)
    pin = json.loads(material.get("pinned") or "{}")
    api.require(not req.get("template"), "a root disk cloned from a template is not blanked")
    api.require(pin.get("moRef") and pin.get("owner") == owner and pin.get("postcondition") and not pin.get("retiring")
                and pin.get("disks") and pin["disks"][0].get("name") == "root",
                "the root reset needs the Machine's ready VM and VMDK receipt", "identity-mismatch")
    vm = session.pinned_vm(pin)
    api.require(vm is not None, "the Machine's VM is absent", "identity-mismatch")
    return pin, vm


def data_unchanged(vim, req, attached, held):
    for (name, _size, bus, unit), item in zip(hw.disk_layout(req)[1:], held[1:]):
        disk = attached.get((bus, unit))
        api.require(disk is not None and hw.disk_receipt(vim, name, disk) == item, "a data VMDK differs from its receipt", "identity-mismatch")
    api.require(len(attached) - (ROOT in attached) == len(held) - 1, "an unrecorded VMDK is attached to the VM", "identity-mismatch")


def target_of(home, mark):
    """The one file a reset under mark creates: named from the mark in the VM's own home folder (Go's RootResetBacking)."""
    api.require(isinstance(home, str) and "/" in home, "the VM home is unproved", "identity-mismatch")
    return "%s/root-%s.vmdk" % (home.rsplit("/", 1)[0], hashlib.sha256(mark.encode()).hexdigest()[:32])


def blank(vim, req, config, target):
    controllers = [d for d in config.hardware.device if isinstance(d, vim.vm.device.VirtualSCSIController) and d.busNumber == 0]
    api.require(len(controllers) == 1, "the VM has no single SCSI controller on bus zero")
    size = req["diskGiB"]
    backing = vim.vm.device.VirtualDisk.FlatVer2BackingInfo(fileName=target, diskMode="persistent", thinProvisioned=True)
    disk = vim.vm.device.VirtualDisk(key=-1000, controllerKey=controllers[0].key, unitNumber=0, capacityInKB=size * 1024 * 1024, backing=backing)
    return hw.device_change(vim, disk, file_operation="create")


def normal(uuid):
    return uuid.replace(" ", "").replace("-", "").lower()


def destroyed(session, dc, item):
    """Whether the old root VMDK is gone from its recorded file."""
    try:
        found = session.content.virtualDiskManager.QueryVirtualDiskUuid(name=item["backing"], datacenter=dc)
    except session.vim.fault.FileNotFound:
        return True
    return isinstance(found, str) and normal(found) != normal(item["uuid"])


def fresh(vim, req, disk, held, store, target):
    """Whether the root slot holds the blank VMDK this reset created: the file the mark names, at the frozen size."""
    return (disk is not None and hw.flat(vim, disk) and disk.capacityInKB == req["diskGiB"] * 1024 * 1024 and disk.backing.datastore == store
            and disk.backing.fileName == target and bool(disk.backing.uuid) and normal(disk.backing.uuid) != normal(held["uuid"]))


def replaced(held, current, target):
    """Whether current replaces only the held root VMDK, in its slot on its datastore, with the reset's own file."""
    return (len(current) == len(held) > 0 and current[1:] == held[1:] and current[0]["name"] == "root"
            and current[0]["datastore"] == held[0]["datastore"] and current[0]["backing"] == target
            and normal(current[0]["uuid"]) != normal(held[0]["uuid"]))


def home_of(pin, config, store):
    home = config.files.vmPathName
    api.require(isinstance(home, str) and home == pin.get("vmHome") and home.startswith("[%s] " % store.name), "the VM home changed", "identity-mismatch")
    return home


def reset(session, req, material):
    """Blank the root disk under this step's mark; a repeat reads it again."""
    mark = mark_of(material["rootReset"], material["rootResetStep"])
    pin, vm = pinned(session, req, material)
    dc, _cluster, _pool, _folder, store = api.placement(session, req)
    config = session.guard(vm)
    options = api.options(config)
    api.require(not options.get("bootwright.removed"), "the VM is retiring; its root disk is not blanked")
    held = pin["disks"]
    target = target_of(home_of(pin, config, store), mark)
    current = options.get(hw.ROOT_RESET) or ""
    if current == mark:
        return False, read(session, req, material)
    api.require(current == mark + hw.PENDING or not current.endswith(hw.PENDING),
                "another staged destroy's root reset of this VM is unfinished; continue it first")
    api.require(options.get(machine.DISKS) == canonical(held).decode(), "the VM disk receipt differs from the original operation")
    api.off(vm)
    api.require(not vm.snapshot, "a snapshot holds the root VMDK; remove it before the reset")
    vim = session.vim
    if current != mark + hw.PENDING:
        # The mark lands before any VMDK changes, in the revision the owned
        # disks were proved in, so a run stopped after it resumes this reset.
        api.require(hw.observed_disks(vim, vm, req, store, config=config) == held, "the live disks differ from the VM receipt", "identity-mismatch")
        api.config_change(session, vm, settings={hw.ROOT_RESET: mark + hw.PENDING}, revision=config.changeVersion)
        config = session.guard(vm)
        api.off(vm)
    attached = dict(hw.disks(vim, config))
    data_unchanged(vim, req, attached, held)
    root = attached.get(ROOT)
    if root is not None and root.key == held[0]["key"] and hw.disk_receipt(vim, "root", root) == held[0]:
        # Only the proved root VMDK is destroyed, in the very revision its
        # identity was read from; the blank one takes its slot in the same task.
        api.config_change(session, vm, [hw.device_change(vim, root, "remove", "destroy"), blank(vim, req, config, target)],
                          revision=config.changeVersion)
    elif root is None:
        api.config_change(session, vm, [blank(vim, req, config, target)], revision=config.changeVersion)
    else:
        api.require(fresh(vim, req, root, held[0], store, target), "the root slot holds a VMDK this reset did not create", "identity-mismatch")
    config = session.guard(vm)
    api.off(vm)
    receipts = hw.observed_disks(vim, vm, req, store, config=config)
    api.require(replaced(held, receipts, target) and fresh(vim, req, dict(hw.disks(vim, config)).get(ROOT), held[0], store, target),
                "the root slot holds a VMDK this reset did not create", "identity-mismatch")
    api.require(destroyed(session, dc, held[0]),
                "the replaced root VMDK %s still exists, detached; delete that file in vCenter once no VM uses it, then repeat" % held[0]["backing"])
    api.config_change(session, vm, settings={machine.DISKS: canonical(receipts).decode(), hw.ROOT_RESET: mark, "bootwright.bootISO": ""},
                      revision=config.changeVersion, boot=hw.order_options(vim, receipts[0]["key"]))
    return True, read(session, req, material)


def read(session, req, material):
    """The VM's root disk reading under this step's mark; postcondition only once it is sealed over the reset's own file."""
    mark = mark_of(material["rootReset"], material["rootResetStep"])
    pin, vm = pinned(session, req, material)
    dc, _cluster, _pool, _folder, store = api.placement(session, req)
    _staging_dc, staging = media.resolve(session, machine.volume_for(req))
    config = session.guard(vm)
    options = api.options(config)
    target = target_of(home_of(pin, config, store), mark)
    held = pin["disks"]
    attached = dict(hw.disks(session.vim, config))
    data_unchanged(session.vim, req, attached, held)
    current = options.get(hw.ROOT_RESET) or ""
    if ROOT not in attached:
        api.require(current == mark + hw.PENDING, "the root VMDK is missing outside this reset", "identity-mismatch")
        receipts = held[1:]
    else:
        receipts = hw.observed_disks(session.vim, vm, req, store, config=config)
    sealed = (current == mark and vm.runtime.powerState == "poweredOff"
              and not options.get("bootwright.bootISO") and options.get(machine.DISKS) == canonical(receipts).decode()
              and replaced(held, receipts, target) and hw.boot_order(session.vim, config, receipts[0]["key"])
              and destroyed(session, dc, held[0]))
    return dict(machine.evidence(), answered=True, owned=True, postcondition=sealed, vcenterUUID=session.uuid, moRef=vm._moId,
                instanceUUID=config.instanceUuid, owner=pin["owner"], power=vm.runtime.powerState, disks=receipts,
                vmHome=config.files.vmPathName, stagingDatastoreRef=staging._moId, rootReset=options.get(hw.ROOT_RESET) or "")
