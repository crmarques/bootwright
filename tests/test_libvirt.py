"""Render domain XML and check actual libvirt guards with a read-only fixture."""

import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

from jinja2 import StrictUndefined, Template

COLLECTIONS = Path(__file__).resolve().parents[1] / "ansible/collections"
sys.path.insert(0, str(COLLECTIONS))
from ansible_collections.bootwright.core.plugins.action import substrate_libvirt_machine_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import substrate_libvirt as native


from ansible_collections.bootwright.core.plugins.modules import libvirt_network as network


class NetworkTests(unittest.TestCase):
    def test_network(self):
        for mode in ("nat", "bridge"):
            with self.subTest(mode=mode):
                self.lifecycle(mode)

    def lifecycle(self, mode):
        creator = "op-" + "a" * 32
        host = dict(identity=dict(context="lab", ownershipId="ctx-" + "d" * 32, object="vms"),
                    uri="qemu:///system", routing=dict(managedDevices=["br-test"]))
        key = "11111111-2222-8333-8444-555555555555"
        net = dict(name="bootwright-lab-test", uuid=key, bridge="br-test", forward=mode,
                   mtu=1500, address="192.0.2.1/24", managed=True)
        template = COLLECTIONS / "ansible_collections/bootwright/core/roles/substrate_libvirt_host/templates/network.xml.j2"
        xml = Template(template.read_text(), undefined=StrictUndefined).render(
            item=net, bootwright_substrate_host_request=host, bootwright_substrate_host_values=dict(creator=creator))
        state = dict(doc="", active=False, auto=False, guest=False, swapped=False)
        writes = []

        def run(args, **kwargs):
            self.assertEqual(args[:3], [native.VIRSH, "--connect", host["uri"]])
            action = args[3]
            if action == "net-dumpxml":
                doc = state["doc"]
                if state["swapped"] and "--inactive" in args:
                    doc = doc.replace("br-test", "replacement")
                return int(not doc), doc, ""
            if action == "net-list":
                return 0, "", ""
            if action == "net-info":
                return 0, ("Active:         %s\nAutostart:      %s\n" % tuple(
                    "yes" if state[k] else "no" for k in ("active", "auto"))), ""
            if action == "list":
                self.assertIn("--all", args)
                return 0, key if state["guest"] else "", ""
            if action == "dumpxml":
                definition = '<interface><source network="%s"/></interface>' % net["name"] if "--inactive" in args else ""
                return 0, f"<domain><uuid>{key}</uuid><devices>{definition}</devices></domain>", ""
            writes.append(action)
            if action == "net-define":
                state["doc"] = Path(args[4]).read_text()
            else:
                self.assertEqual(args[4], key)
                if action == "net-start":
                    state["active"] = True
                elif action == "net-autostart":
                    state["auto"] = True
                elif action == "net-destroy":
                    state["active"] = False
                elif action == "net-undefine":
                    state["doc"] = ""
                else:
                    self.fail(action)
            return 0, "", ""

        def invoke(op, who=creator):
            return network.reconcile(run, dict(provider=host, network=net), who, xml, op)

        with (patch.object(network, "isolated"), patch.object(native, "bridge_mtu", return_value=1500),
              patch.object(native, "bridge_present", side_effect=lambda name: mode == "bridge" or state["active"]),
              patch.object(native, "host_conflicts", return_value=([], [], True))):
            self.assertTrue(invoke("observe")[1]["absent"])
            self.assertTrue(invoke("apply")[0])
            self.assertFalse(invoke("apply")[0])
            self.assertEqual(invoke("observe")[1]["system"], key)
            with self.assertRaises(ValueError):
                invoke("destroy", "op-" + "b" * 32)
            state["swapped"] = True
            with self.assertRaises(ValueError):
                invoke("destroy")
            state.update(swapped=False, guest=True)
            with self.assertRaises(ValueError):
                invoke("destroy")
            state["guest"] = False
            self.assertEqual(writes, ["net-define", "net-start", "net-autostart"])
            self.assertTrue(invoke("destroy")[1]["absent"])
            self.assertFalse(invoke("destroy")[0])
            self.assertEqual(writes[-2:], ["net-destroy", "net-undefine"])


class DomainTests(unittest.TestCase):
    def test_identity_and_disks(self):
        template = COLLECTIONS / "ansible_collections/bootwright/core/roles/substrate_libvirt_machine/templates/domain.xml.j2"
        creator = "op-" + "a" * 32
        owner = "ctx-" + "b" * 32
        uuid = "80000000-0000-8000-8000-000000000000"
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        disks = [
            dict(name="root", target="vda", sizeGiB=30),
            dict(name="data", target="sda", media="hdd", bus="scsi", rotationRate=7200, sizeGiB=50, serial="bw0123456789abcdef01"),
        ]
        for disk in disks:
            path = Path(directory.name) / (disk["name"] + ".qcow2")
            path.touch()
            disk["path"] = str(path)
        pool = "/var/lib/libvirt/images/bootwright/lab/providers/vms/vmedia"
        req = dict(domain="bootwright-lab-guest", uuid=uuid, identity=dict(context="lab", object="guest", ownershipId=owner),
                   uri="qemu:///system", vcpu=2, memoryMiB=4096, disks=disks, tpm=True, poolPath=pool,
                   interfaces=[dict(network="", bridge="br-lab", macAddress="02:00:00:12:34:56")])
        xml = Template(template.read_text(), undefined=StrictUndefined).render(
            bootwright_substrate_machine_request=req, bootwright_substrate_machine_values=dict(creator=creator))

        def check(document):
            def run(argv, **kwargs):
                if argv[0] == native.QEMU_IMG:
                    size = next(d["sizeGiB"] for d in disks if d["path"] == argv[-1])
                    return 0, json.dumps({"virtual-size": size << 30}), ""
                self.assertEqual(argv[0], native.VIRSH)
                return 0, {"dumpxml": document, "domstate": "shut off", "domname": req["domain"]}[argv[3]], ""

            observed = native.observe_machine(run, req, creator=creator)
            observed["definition"], _ = native.definition_fields(run, req["uri"], req["domain"], req["identity"], uuid, creator=creator)
            observed["uuidHolder"] = native.uuid_holder(run, req["uri"], uuid, req["domain"])
            evidence, failure = protocol.concluded(dict(observed=True, request=req, storage=True,
                                                        observation=observed, digest="d" * 64))
            self.assertIsNone(failure)
            return evidence["postcondition"]

        self.assertTrue(check(xml))
        # Proves: MACHINES-69
        drive = '<target dev="sdz" bus="sata"/>'
        self.assertEqual(xml.count('device="cdrom"'), 1)
        self.assertIn(drive, xml)
        start = xml.index('<disk type="file" device="cdrom">')
        earlier = xml[:start] + xml[xml.index("</disk>", start) + len("</disk>"):]
        self.assertNotIn('device="cdrom"', earlier)
        self.assertTrue(check(earlier), "a guest defined before the CD-ROM existed keeps its custody")
        inserted = xml.replace(drive,'<source file="%s/%s"/>%s' % (pool, native.media_name(req["domain"], "c" * 64), drive))
        self.assertTrue(check(inserted))
        for old, new in [(drive, '<source file="/tmp/other.iso"/>' + drive), (drive, '<source file="%s/foreign.iso"/>%s' % (pool, drive)),
                         (drive, drive.replace("sata", "scsi")), ("<readonly/>", "")]:
            with self.subTest(media=new):
                self.assertFalse(check(xml.replace(old, new, 1)))
        for old, new in [(owner, "ctx-" + "a" * 32), (creator, "op-" + "e" * 32), ("br-lab", "br-other"),
                         ("root.qcow2", "other.qcow2"), ("7200", "1"), ("4096", "2048"),
                         ("</devices>", "<disk device='cdrom'/></devices>")]:
            with self.subTest(field=old):
                self.assertFalse(check(xml.replace(old, new)))

        # Proves: SAFETY-9
        def marked(document, who):
            def run(argv, **kwargs):
                if argv[0] == native.QEMU_IMG:
                    size = next(d["sizeGiB"] for d in disks if d["path"] == argv[-1])
                    return 0, json.dumps({"virtual-size": size << 30}), ""
                return 0, {"dumpxml": document, "domstate": "shut off", "domname": req["domain"]}[argv[3]], ""

            observed = native.observe_machine(run, req, creator=who)
            observed["definition"], _ = native.definition_fields(run, req["uri"], req["domain"], req["identity"], uuid, creator=who)
            observed["uuidHolder"] = ""
            evidence, _ = protocol.concluded(dict(observed=True, request=req, storage=False, observation=observed, digest="d" * 64))
            return evidence.get("markedCreator", "")

        later = "op-" + "f" * 32
        self.assertEqual(marked(xml, later), creator)
        self.assertEqual(marked(xml, creator), "")
        for old, new in [(owner, "ctx-" + "a" * 32), ("<uuid>" + uuid, "<uuid>90000000-0000-8000-8000-000000000000"), (creator, "creator")]:
            with self.subTest(marked=old):
                self.assertEqual(marked(xml.replace(old, new), later), "")

    # Proves: MACHINES-75
    def test_retiring_reading_reports_what_an_undefined_domain_left(self):
        req = dict(domain="bootwright-lab-guest", uuid="80000000-0000-8000-8000-000000000000")
        undefined = dict(answered=True, uuidHolder="", domain="", owned=False, uuid="", state="", disks=[])

        def read(**extra):
            evidence, failure = protocol.concluded(dict(observed=True, request=req, observation=undefined, digest="d" * 64, **extra))
            self.assertIsNone(failure)
            return evidence

        self.assertNotIn("media", read(storage=False))
        self.assertNotIn("held", read(storage=True))
        gone = read(storage=False, media=["bootwright-lab-guest-" + "a" * 32 + ".iso"])
        self.assertEqual((gone["absent"], gone["held"], gone["media"]), (True, False, 1))
        held = read(storage=True, media=[])
        self.assertEqual((held["absent"], held["postcondition"], held["held"], held["media"]), (False, False, True, 0))
        for media in ("one.iso", [1], ["x.iso"] * (protocol.MAX_MEDIA + 1)):
            with self.subTest(media=media), self.assertRaises(ValueError):
                read(storage=False, media=media)


if __name__ == "__main__":
    unittest.main()
