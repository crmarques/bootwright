"""The libvirt boot entry point's selections over the emulated controller's boot-order transform.

`emulator_select` models `set_boot_device` of the pinned sushy-tools image (knowledge page
sushy-tools-emulated-bmc.md, "Boot override is per device"): it removes every `<os><boot>`,
removes every per-device `<boot>`, then numbers the selected device type first and, after it,
the disks the removed `<os><boot dev="hd">` named or else every device that held a per-device
entry. An insert adds a `cdrom` with no entry; an eject selects `Hdd`. The test drives the
selections `boot_media.yml` makes, in its own order, over a fresh domain and over one after an
eject, and proves the agent installer's postcondition: the root disk boots first and the
inserted media is bootable after it.
"""

from __future__ import annotations

import pathlib
from xml.etree import ElementTree

import pytest
from ansible.template import Templar

from ansible_collections.bootwright.core.tests.unit import role_tasks

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "substrate_libvirt_machine"
DEVICE = {"Cd": "cdrom", "Hdd": "disk"}

FRESH = """<domain><os><boot dev="hd"/><boot dev="cdrom"/></os><devices>
<disk device="disk"><target dev="vda"/></disk><disk device="disk"><target dev="vdb"/></disk>
</devices></domain>"""


def emulator_select(domain, target):
    declared = []
    for os_element in domain.findall("os"):
        for boot in os_element.findall("boot"):
            declared.append(boot.get("dev"))
            os_element.remove(boot)
    selected, after_declared, after_entries = [], [], []
    for disk in domain.find("devices").findall("disk"):
        entries = disk.findall("boot")
        if disk.get("device") == DEVICE[target]:
            selected.append(disk)
        elif "hd" in declared:
            after_declared.append(disk)
        elif entries:
            after_entries.append(disk)
        for entry in entries:
            disk.remove(entry)
    ordered = selected + (sorted(after_declared, key=lambda disk: disk.find("target").get("dev")) if after_declared else after_entries)
    for order, disk in enumerate(ordered):
        ElementTree.SubElement(disk, "boot").set("order", str(order + 1))


def emulator_insert(domain):
    for cdrom in domain.find("devices").findall("disk[@device='cdrom']"):
        domain.find("devices").remove(cdrom)
    ElementTree.SubElement(ElementTree.SubElement(domain.find("devices"), "disk", device="cdrom"), "target", dev="sda")


def order(domain):
    """Each device's boot position, by its target; a device with no entry is absent."""
    if domain.find("os/boot") is not None:
        kinds = [boot.get("dev") for boot in domain.findall("os/boot")]
        return {disk.find("target").get("dev"): kinds.index("hd" if disk.get("device") == "disk" else "cdrom") + 1
                for disk in domain.find("devices").findall("disk")}
    return {disk.find("target").get("dev"): int(disk.find("boot").get("order"))
            for disk in domain.find("devices").findall("disk") if disk.find("boot") is not None}


def boot_media_selections(powers_off):
    """The device each boot selection of the libvirt boot entry point selects, in its order."""
    variables = {"substrate_libvirt_machine_boot_installer_powers_off": powers_off}
    selections = []
    for task in role_tasks.flatten(role_tasks.load_tasks(ROLE / "tasks" / "boot_media.yml")):
        module = task.get("bootwright.core.redfish_boot") or {}
        applies = "when" not in task or Templar(loader=role_tasks.LOADER, variables=variables).evaluate_conditional(task["when"])
        if module.get("operation") == "boot" and applies:
            selections.append(module["target"])
    return selections


def domain(after_eject):
    tree = ElementTree.fromstring(FRESH)
    if after_eject:
        emulator_insert(tree)
        emulator_select(tree, "Hdd")
        for cdrom in tree.find("devices").findall("disk[@device='cdrom']"):
            tree.find("devices").remove(cdrom)
    emulator_insert(tree)
    return tree


@pytest.mark.parametrize("after_eject", [False, True])
def test_the_agent_installer_boots_the_disk_first_and_the_inserted_media_after_it(after_eject):
    tree = domain(after_eject)
    for target in boot_media_selections(powers_off=False):
        emulator_select(tree, target)
    positions = order(tree)
    assert positions["vda"] == 1
    assert "sda" in positions and positions["sda"] > max(positions[disk] for disk in ("vda", "vdb"))


def test_after_an_eject_the_declared_order_alone_leaves_the_inserted_media_unbootable():
    tree = domain(after_eject=True)
    assert "sda" not in order(tree)


@pytest.mark.parametrize("after_eject", [False, True])
def test_an_installer_that_powers_off_boots_the_inserted_media_first(after_eject):
    tree = domain(after_eject)
    for target in boot_media_selections(powers_off=True):
        emulator_select(tree, target)
    assert order(tree)["sda"] == 1
