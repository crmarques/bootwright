"""The libvirt boot entry points select no boot device: the domain's own order decides.

The domain template boots the disk first and the CD-ROM second (MACHINES-69), so a
blank disk falls through to the inserted media, and a disk an installer wrote boots
itself at the next start, whether the installer powers the machine off (Anaconda) or
reboots into what it wrote (the Agent). Starting the domain is the whole boot, so no
entry point changes the order a later start depends on.
"""

from __future__ import annotations

import pathlib
from xml.etree import ElementTree

import pytest
from jinja2 import StrictUndefined, Template

from ansible_collections.bootwright.core.tests.unit import role_tasks

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "substrate_libvirt_machine"
REQUEST = {
    "version": "machine-libvirt-v1", "domain": "bootwright-lab-node", "uuid": "80000000-0000-8000-8000-000000000000",
    "identity": {"context": "lab", "object": "node", "ownershipId": "ctx-" + "b" * 32}, "uri": "qemu:///system",
    "vcpu": 2, "memoryMiB": 4096, "tpm": False, "poolPath": "/var/lib/libvirt/images/bootwright/lab/providers/vms/vmedia",
    "directory": "/var/lib/libvirt/images/bootwright/lab/machines/node",
    "disks": [{"name": "root", "target": "vda", "sizeGiB": 30, "path": "/var/lib/libvirt/images/bootwright/lab/machines/node/root.qcow2"}],
    "interfaces": [{"network": "", "bridge": "br-lab", "macAddress": "02:00:00:12:34:56"}],
}


def rendered():
    text = (ROLE / "templates" / "domain.xml.j2").read_text(encoding="utf-8")
    return ElementTree.fromstring(Template(text, undefined=StrictUndefined).render(
        bootwright_substrate_machine_request=REQUEST, bootwright_substrate_machine_values={"creator": "op-" + "a" * 32}))


# Proves: MACHINES-69
def test_the_domain_boots_its_disk_first_and_its_cd_rom_second():
    domain = rendered()
    assert [boot.get("dev") for boot in domain.findall("os/boot")] == ["hd", "cdrom"]
    assert not domain.findall("devices/disk/boot"), "a per-device entry would override the declared order"
    assert len(domain.findall("devices/disk[@device='cdrom']")) == 1


@pytest.mark.parametrize("entry", ["pre_boot", "boot_media", "boot_disk", "media_insert", "media_eject", "power", "state_read"])
def test_no_entry_point_selects_a_boot_device(entry):
    tasks = role_tasks.flatten(role_tasks.load_tasks(ROLE / "tasks" / (entry + ".yml")))
    assert not [task for task in tasks if "bootwright.core.redfish_boot" in task]
    ports = [task["bootwright.core.libvirt_machine_port"] for task in tasks if "bootwright.core.libvirt_machine_port" in task]
    assert [port["operation"] for port in ports] == [entry]
