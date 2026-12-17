"""Drive the libvirt machine port against a fake virsh and a rendered domain."""

import base64
import json
from pathlib import Path
import sys
import tempfile
import unittest

from jinja2 import StrictUndefined, Template

COLLECTIONS = Path(__file__).resolve().parents[1] / "ansible/collections"
sys.path.insert(0, str(COLLECTIONS))
from ansible_collections.bootwright.core.plugins.module_utils import libvirt_machine_port as port
from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt as native

TEMPLATE = COLLECTIONS / "ansible_collections/bootwright/core/roles/substrate_libvirt_machine/templates/domain.xml.j2"
CREATOR = "op-" + "a" * 32
IDENTITY = "c" * 64
DRIVE = '<target dev="sdz" bus="sata"/>'


class Hypervisor:
    """One domain as virsh reports it: the rendered definition, its state and its CD-ROM."""

    def __init__(self, request, xml):
        self.request, self.xml = request, xml
        self.state, self.media, self.calls = "shut off", "", []

    def document(self):
        if not self.media:
            return self.xml
        return self.xml.replace(DRIVE, '<source file="%s"/>%s' % (self.media, DRIVE))

    def __call__(self, argv, **kwargs):
        if argv[0] == native.QEMU_IMG:
            size = next(d["sizeGiB"] for d in self.request["disks"] if d["path"] == argv[-1])
            return 0, json.dumps({"virtual-size": size << 30}), ""
        assert argv[:3] == [native.VIRSH, "--connect", "qemu:///system"], argv
        action = argv[3]
        if action == "dumpxml":
            return 0, self.document(), ""
        if action == "domstate":
            return 0, self.state + "\n", ""
        self.calls.append(argv[3:])
        if action == "change-media":
            if "--eject" in argv:
                self.media = ""
            else:
                assert "--insert" in argv and "--config" in argv and "--live" not in argv, argv
                self.media = argv[6]
            return 0, "", ""
        if action == "start":
            self.state = "running"
            return 0, "", ""
        if action in ("shutdown", "destroy"):
            self.state = "shut off"
            return 0, "", ""
        raise AssertionError(argv)


class PortTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = Path(folder.name)
        pool = root / "vmedia"
        pool.mkdir()
        disks = [dict(name="root", target="vda", sizeGiB=30, path=str(root / "root.qcow2"))]
        Path(disks[0]["path"]).touch()
        self.request = dict(
            version="machine-libvirt-v1", domain="bootwright-lab-node", uuid="80000000-0000-8000-8000-000000000000",
            identity=dict(context="lab", object="node", ownershipId="ctx-" + "b" * 32), uri="qemu:///system",
            vcpu=2, memoryMiB=4096, disks=disks, tpm=False, poolPath=str(pool), directory=str(root),
            interfaces=[dict(network="", bridge="br-lab", macAddress="02:00:00:12:34:56")])
        xml = Template(TEMPLATE.read_text(), undefined=StrictUndefined).render(
            bootwright_substrate_machine_request=self.request, bootwright_substrate_machine_values=dict(creator=CREATOR))
        self.host = Hypervisor(self.request, xml)
        self.image = root / "install.iso"
        self.image.write_bytes(b"installer")
        self.connection = root / "uri"
        self.connection.write_text("qemu:///system")

    def pin(self, request=None, creator=CREATOR):
        serial = json.dumps({"request": request or self.request, "creator": creator})
        encode = lambda text: base64.b64encode(text.encode()).decode()
        return port.target("libvirt:" + self.request["domain"], encode(self.request["uuid"]), encode(serial), str(self.connection))

    # Proves: MACHINES-70, MACHINES-71
    def test_insert_boot_and_eject(self):
        request, creator = self.pin()
        self.assertEqual(port.pre_boot(self.host, request, creator, expected=["02:00:00:12:34:56"])["power"], "Off")
        inserted = port.media_insert(self.host, request, creator, str(self.image), IDENTITY)
        wanted = Path(self.request["poolPath"]) / native.media_name(self.request["domain"], IDENTITY)
        self.assertEqual(inserted["media"], str(wanted))
        self.assertEqual(wanted.read_bytes(), b"installer")
        self.assertEqual(port.state_read(self.host, request, creator, IDENTITY)["media_state"], "own")
        self.assertEqual(port.state_read(self.host, request, creator, "d" * 64)["media_state"], "foreign")
        self.assertEqual(port.boot_media(self.host, request, creator, sleep=lambda _: None)["power"], "On")
        with self.assertRaises(port.Refused):
            port.boot_disk(self.host, request, creator, power_on=True)
        with self.assertRaises(port.Refused):
            port.media_eject(self.host, request, creator, "d" * 64)
        self.assertTrue(wanted.exists(), "a foreign eject removed the file")
        self.host.state = "shut off"
        self.assertEqual(port.media_eject(self.host, request, creator, IDENTITY)["media_state"], "none")
        self.assertFalse(wanted.exists())
        self.assertEqual(self.host.calls[-1][:3], ["change-media", self.request["uuid"], "sdz"])
        self.assertEqual(port.boot_disk(self.host, request, creator, power_on=True, sleep=lambda _: None)["power"], "On")

    # Proves: MACHINES-70
    def test_refusals(self):
        request, creator = self.pin()
        self.host.state = "running"
        with self.assertRaises(port.PortRefused) as running:
            port.pre_boot(self.host, request, creator)
        self.assertEqual(running.exception.code, "machine-running")
        with self.assertRaises(port.PortRefused):
            port.media_insert(self.host, request, creator, str(self.image), IDENTITY)
        self.assertEqual(list(Path(self.request["poolPath"]).iterdir()), [])
        self.host.state = "shut off"
        for kwargs, code in [(dict(expected=["02:00:00:00:00:01"]), "identity-mismatch"), (dict(require_tpm=True), "tpm-absent")]:
            with self.subTest(code=code), self.assertRaises(port.PortRefused) as refused:
                port.pre_boot(self.host, request, creator, **kwargs)
            self.assertEqual(refused.exception.code, code)
        with self.assertRaises(port.Refused):
            port.pre_boot(self.host, request, creator, firmware={"mode": "enforce"})
        with self.assertRaises(port.PortRefused):
            port.state_read(self.host, request, "op-" + "e" * 32)
        start = self.host.xml.index('<disk type="file" device="cdrom">')
        self.host.xml = self.host.xml[:start] + self.host.xml[self.host.xml.index("</disk>", start) + len("</disk>"):]
        with self.assertRaises(port.Refused):
            port.pre_boot(self.host, request, creator)
        self.assertEqual(self.host.calls, [])

    # Proves: MACHINES-73
    def test_installed_root_presents_its_wwn(self):
        from xml.etree import ElementTree
        disks = [dict(self.request["disks"][0], bus="scsi", target="sda", media="ssd", rotationRate=1, wwn="0x5" + "a" * 15)]
        request = dict(self.request, disks=disks)
        xml = Template(TEMPLATE.read_text(), undefined=StrictUndefined).render(
            bootwright_substrate_machine_request=request, bootwright_substrate_machine_values=dict(creator=CREATOR))
        self.assertIn("<wwn>5" + "a" * 15 + "</wwn>", xml)
        self.assertTrue(native.domain_disk_bindings(ElementTree.fromstring(xml), disks))
        self.assertFalse(native.domain_disk_bindings(ElementTree.fromstring(xml.replace("a" * 15, "b" * 15)), disks))
        self.assertFalse(native.domain_disk_bindings(ElementTree.fromstring(self.host.xml), disks))

    def test_pin(self):
        for change in ({"uuid": "90000000-0000-8000-8000-000000000000"}, {"uri": "qemu+ssh://hypervisor/system"}, {"version": "other"}):
            with self.subTest(change=change), self.assertRaises(port.PortRefused):
                self.pin(dict(self.request, **change))
        with self.assertRaises(port.PortRefused):
            self.pin(creator="creator")
        self.connection.write_text("qemu+ssh://hypervisor/system")
        with self.assertRaises(port.Refused):
            self.pin()


if __name__ == "__main__":
    unittest.main()
