"""Offline checks for the embedded controller and package automation."""

import ipaddress
import hashlib
import sys
from unittest.mock import MagicMock, Mock
import runpy
import subprocess
from unittest.mock import patch
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import yaml

ROOT = Path(__file__).resolve().parents[1]


class ScriptTests(unittest.TestCase):
    def test_libvirt_boot_needs_only_native_tools(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import libvirt_firewall_ready
        unit = libvirt_firewall_ready.unit_content("test.service", "test").decode()
        self.assertIn("After=firewalld.service", unit)
        self.assertIn("Before=virtnetworkd.service", unit)
        self.assertIn("ExecStartPre=/usr/bin/gdbus wait --system --timeout=60 org.fedoraproject.FirewallD1", unit)
        self.assertIn("ExecStart=/usr/bin/firewall-cmd --state", unit)
        self.assertNotIn("python", unit)

    # Proves: SERVICES-4, CONTROLLER-2, CONTROLLER-38.
    def test_runtime_only_on_service_apply(self):
        tasks = ROOT / "ansible/collections/ansible_collections/bootwright/core/roles/infra_managed_service/tasks"
        apply = yaml.safe_load((tasks / "apply.yml").read_text())
        argv = [task.get("ansible.builtin.command", {}).get("argv") for task in apply]
        install = argv.index(["/usr/bin/dnf", "-y", "install", "podman"])
        check = argv.index(["/usr/bin/podman", "--version"])
        self.assertEqual(apply[install]["when"], "not infra_managed_service_binary.stat.exists")
        self.assertEqual(apply[install-1]["ansible.builtin.stat"]["path"], "/usr/bin/podman")
        self.assertLess(next(i for i, task in enumerate(apply) if "bootwright.core.infra_service_inspect" in task), install)
        self.assertLess(install, check)
        self.assertLess(check, next(i for i, task in enumerate(apply) if "bootwright.core.infra_service_ownership" in task))
        for play in tasks.glob("*.yml"):
            if play.name != "apply.yml":
                self.assertNotIn("/usr/bin/dnf", play.read_text())

    # Proves: MACHINES-59, MACHINES-60, SAFETY-50.
    def test_root_collector_contract(self):
        worker, inventory, identity = Mock(), MagicMock(), Mock()
        inventory.Refused = ValueError
        disk = dict(fixed=True, writable=True, serialNumber="sample", sizeBytes=512, model="demo")
        inventory.collect.return_value = [disk]
        inventory.read_disk.return_value = inventory.read_identity.return_value = disk
        inventory.block_descriptor.return_value.__enter__.return_value = (9, 0)
        inventory.number_ioctl.return_value = 1
        request = dict(context="ctx-" + "a"*32, claim="b"*64, rootSerial="sample", uuid="test", macs=[])
        with patch.object(sys, "path", sys.path.copy()), patch.dict(sys.modules, {
                "disk_discovery_worker": worker, "disk_inventory": inventory, "physical_machine_identity": identity}):
            inspect = runpy.run_path(str(ROOT / "scripts/inspect-root.py"))["inspect"]
        device = MagicMock()
        with patch.object(Path, "iterdir", return_value=[device]), patch("os.pread", return_value=bytes(512)):
            result = inspect(request)
            self.assertEqual(set(result), {"checked", "expires", "context", "claim", "disks"})
            self.assertEqual(result["context"], request["context"])
            self.assertTrue(result["disks"][0]["blank"])
            with self.assertRaises(ValueError):
                inspect(dict(request, context="bad"))
            with patch("os.pread", return_value=b"x"*512):
                self.assertFalse(inspect(request)["disks"][0]["blank"])

    def test_automation_sources(self):
        for folder in ("ansible", "addons"):
            for source in sorted((ROOT / folder).rglob("*")):
                if not source.is_file() or "templates" in source.parts:
                    continue
                if folder == "addons" and "ansible" not in source.parts:
                    continue
                with self.subTest(source=source.relative_to(ROOT)):
                    if source.suffix == ".py":
                        compile(source.read_bytes(), str(source), "exec")
                    elif source.suffix in {".yaml", ".yml"}:
                        for document in yaml.compose_all(source.read_text(), Loader=yaml.SafeLoader):
                            self.check_collections(document, set())
                    elif source.suffix == ".sh":
                        subprocess.run(["bash", "-n", str(source)], check=True)

    def check_collections(self, node, seen):
        if node is None or id(node) in seen:
            return
        seen.add(id(node))
        if isinstance(node, yaml.CollectionNode) and node.value:
            self.assertFalse(node.flow_style, f"inline collection on line {node.start_mark.line + 1}")
            for item in node.value:
                self.check_collections(item[1] if isinstance(item, tuple) else item, seen)

    def test_probe_endpoints_require_local_addresses(self):
        path = ROOT / "ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/host_addresses.py"
        module = runpy.run_path(str(path))
        address = "192.0.2.5"
        local = {ipaddress.ip_address(address), ipaddress.ip_address("2001:db8::1")}
        resolve = module["local_endpoints"]
        with patch("socket.getaddrinfo") as lookup:
            self.assertEqual(resolve(address, address, local), [address])
            lookup.assert_not_called()
            lookup.return_value = [(None, None, None, None, (address, 0))]
            self.assertEqual(resolve("media.example.test", "0.0.0.0", local), [address])
            with self.assertRaises(ValueError):
                resolve("media.example.test", "2001:db8::1", local)
            lookup.return_value.append((None, None, None, None, ("192.0.2.99", 0)))
            with self.assertRaises(ValueError):
                resolve("media.example.test", "0.0.0.0", local)

    # Proves: MACHINES-45, MACHINES-64
    def test_machine_inventory_and_eject(self):
        with patch.object(sys, "dont_write_bytecode", True), patch.object(
            sys, "path", [str(ROOT / "ansible/collections"), *sys.path]
        ):
            from ansible_collections.bootwright.core.plugins.module_utils import (
                redfish_control, redfish_manager, redfish_root_disk, redfish_storage,
            )

        client = Mock()
        url = "https://media.example.test/private/image"
        digest = hashlib.sha256(url.encode()).hexdigest()
        client.media_state.return_value = (True, url)
        redfish_control.require_media(client, digest)
        client._read.return_value = ({"UUID": "fixture", "PowerState": "Off"}, {})
        with self.assertRaises(redfish_control.ControllerError):
            redfish_manager._idle(client, "fixture", "Off")
        for other in ("", url + "-changed"):
            client.media_state.return_value = (True, other)
            with self.assertRaises(redfish_control.ControllerError):
                redfish_control.require_media(client, digest)
        # Swap the image between approval and the final Redfish request.
        controller = redfish_control.Client("https://bmc.example.test/redfish/v1/Systems/1", "user", "fixture")
        with patch.object(controller, "media_state", side_effect=[(True, url), (True, url + "-new")]), patch.object(
            redfish_control, "_opener"
        ) as send:
            redfish_control.require_media(controller, digest)
            with self.assertRaises(redfish_control.ControllerError):
                controller.fetch("/redfish/v1/Managers/1/VirtualMedia/1", "POST", {}, doing="ejecting")
            send.assert_not_called()
        disk = dict(Status=dict(State="Enabled"), Removable=False, SerialNumber="serial", CapacityBytes=8192)
        with patch.object(redfish_storage, "plain_drives", return_value=[disk]):
            result = redfish_root_disk.inventory(client)
            self.assertEqual(result[0]["serialNumber"], "serial")
            self.assertNotIn("blank", result[0])
            # Proves: MACHINES-58.
            disk["Removable"] = True
            with self.assertRaises(redfish_root_disk.InventoryRefused) as refusal:
                redfish_root_disk.inventory(client)
            self.assertEqual(refusal.exception.issue, "fixed")
            disk["Removable"] = None
            with self.assertRaises(redfish_root_disk.Unproved) as unproved:
                redfish_root_disk.inventory(client)
            self.assertIn("protocol-unproved", unproved.exception.reasons)
        with patch.object(redfish_storage, "plain_drives", side_effect=redfish_storage.Unqualified("private")):
            with self.assertRaises(redfish_root_disk.Unproved) as unproved:
                redfish_root_disk.inventory(client)
            self.assertEqual(unproved.exception.reasons, ["storage-unproved"])

    # Proves: MACHINES-58, MACHINES-65.
    def test_standard_redfish_drive(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk
        client = Mock()
        client._own.side_effect = lambda link, _doing: link
        chassis = {"@odata.id": "/redfish/v1/Chassis/1"}
        storage = "/redfish/v1/Systems/1/Storage"
        drive = {"@odata.type": "#Drive.v1_17_0.Drive", "Status": {"State": "Enabled"},
                 "Protocol": "SAS", "MediaType": "SSD", "Links": {"Chassis": chassis},
                 "SerialNumber": "alpha", "CapacityBytes": 8192}
        client.system.return_value = {"Storage": {"@odata.id": storage}, "Links": {"Chassis": [chassis]}}
        resources = {storage: {"Members": [{"@odata.id": storage + "/1"}]},
                     storage + "/1": {"Drives": [{"@odata.id": storage + "/1/Drives/1"}]},
                     storage + "/1/Drives/1": drive}
        client._read.side_effect = lambda ref, doing: (resources[ref], {})
        self.assertEqual(redfish_root_disk.inventory(client)[0]["serialNumber"], "alpha")
        # Proves: MACHINES-58, MACHINES-65, MACHINES-S29.
        def linux(reason, serials=("alpha",)):
            observed = redfish_root_disk.observe_inventory(client)
            self.assertEqual(observed["diskIssue"], "linux-required")
            self.assertIn(reason, observed["driveEvidence"])
            self.assertEqual([d["serialNumber"] for d in observed["drives"]], list(serials))
            self.assertNotIn("private text", str(observed))
            with self.assertRaises(redfish_root_disk.Unproved):
                redfish_root_disk.inventory(client)

        def refused(issue):
            observed = redfish_root_disk.observe_inventory(client)
            self.assertEqual(observed["diskIssue"], issue)
            self.assertNotIn("drives", observed)
            self.assertNotIn("private text", str(observed))
            with self.assertRaises(redfish_root_disk.InventoryRefused):
                redfish_root_disk.inventory(client)

        for status in (None, {}, {"State": None}, {"State": "StandbyOffline"}, {"State": "Disabled"},
                       {"State": "UnavailableOffline"}, {"State": "Starting"}, {"State": "private text"}):
            with self.subTest(status=status), patch.dict(drive, Status=status):
                linux("state-unproved")
        for spare in (None, "None"):
            with patch.dict(drive, HotspareType=spare):
                self.assertEqual(redfish_root_disk.inventory(client)[0]["serialNumber"], "alpha")
        for spare in ("Dedicated", "Global", "Chassis"):
            for status in ({"Health": "OK"}, {"State": "Enabled"}):
                with self.subTest(spare=spare), patch.dict(drive, HotspareType=spare, Status=status):
                    refused("available")
        for spare in ("private text", "", False):
            with self.subTest(spare=spare), patch.dict(drive, HotspareType=spare):
                linux("spare-unproved")
        for status, failure in (({"State": "Enabled", "Health": "Critical"}, None), ({"HealthRollup": "Critical"}, None),
                                ({"State": "Enabled"}, True)):
            with self.subTest(status=status), patch.dict(drive, Status=status, FailurePredicted=failure):
                refused("drive-health")
        with patch.dict(drive, Status={"State": "Enabled", "HealthRollup": "Warning"}):
            linux("health-unproved")
        with patch.dict(drive, {"@odata.type": "#Drive.v1_17_0.Drive"}, clear=True):
            linux("identity-unproved", ())
        with patch.dict(drive, Removable=None):
            self.assertEqual(redfish_root_disk.inventory(client)[0]["serialNumber"], "alpha")
        for update in ({"Removable": True}, {"Protocol": "USB"}, {"Links": {"Chassis": {"@odata.id": "/redfish/v1/Chassis/2"}}},
                       {"Links": {"Chassis": chassis, "NetworkDeviceFunctions": [chassis]}}):
            with self.subTest(update=update), patch.dict(drive, update):
                refused("fixed")
        for update, reason in (({"MediaType": None}, "media-unproved"), ({"Links": {}}, "chassis-unproved"),
                               ({"Removable": "yes"}, "removable-unproved"), ({"Protocol": "Unknown"}, "protocol-unproved")):
            with self.subTest(update=update), patch.dict(drive, update):
                linux(reason)
        # A drive behind an unproved volume is still walked and checked.
        with patch.dict(drive, {"Links": {"Chassis": chassis, "Volumes": [chassis]}}):
            linux("volume-unproved")
        with patch.dict(drive, {"Links": {"Chassis": chassis, "Volumes": [chassis]}, "Removable": True}):
            refused("fixed")

    # Proves: MACHINES-58, MACHINES-65.
    # Proves: MACHINES-44, MACHINES-63
    def test_bmc_status_without_hardware_proof(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_info
        client = Mock()
        client.system.return_value = {"PowerState": "Off", "Storage": {"@odata.id": "/stores"}}
        client.media_state.return_value = True, "https://private.invalid/image"
        client.manager_reports.return_value = [{"FirmwareVersion": "1.2", "SerialNumber": "private"}]
        client._own.side_effect = lambda link, _doing: link
        data = {"/stores": {"Members": [{"@odata.id": "/storage"}]},
                "/storage": {"Drives": [{"@odata.id": "/first"}, {"@odata.id": "/second"}]},
                "/first": {"Status": {"Health": "OK"}, "SerialNumber": "private", "HotspareType": None},
                "/second": {"Status": {"State": "Disabled", "HealthRollup": "Warning"}, "HotspareType": "Dedicated"}}
        client._read.side_effect = lambda ref, doing: (data[ref], {})
        info = redfish_info.report(client)
        self.assertEqual(info["managers"][0]["firmware"], "1.2")
        self.assertEqual(info["power"], "off")
        self.assertEqual(info["media"], "present")
        self.assertEqual(info["drives"][0]["state"], "missing")
        self.assertEqual(info["drives"][1]["rollup"], "Warning")
        self.assertEqual([d["hotspareType"] for d in info["drives"]], ["missing", "Dedicated"])
        data["/second"]["HotspareType"] = "private"
        self.assertEqual(redfish_info.report(client)["drives"][1]["hotspareType"], "unrecognized")
        # Proves: MACHINES-44, MACHINES-S29.
        self.assertEqual([(d["protocol"], d["media"]) for d in info["drives"]], [("missing", "missing")] * 2)
        for protocol, media, shown in (("SAS", "SMR", ("SAS", "SMR")), ("PCIe", "SSD", ("PCIe", "SSD")),
                                       ("iSCSI", "HDD", ("iSCSI", "HDD")), ("OEM", "", ("OEM", "empty")),
                                       ("", "Tape", ("empty", "unrecognized")),
                                       ("Unknown", "private", ("unrecognized", "unrecognized")),
                                       (7, ["SSD"], ("unrecognized", "unrecognized"))):
            with patch.dict(data["/first"], Protocol=protocol, MediaType=media):
                drive = redfish_info.report(client)["drives"][0]
            self.assertEqual((drive["protocol"], drive["media"]), shown)
        # Proves: MACHINES-44, MACHINES-58, MACHINES-S29.
        self.assertEqual([d["identity"] for d in info["drives"]], ["missing", "missing"])
        for serial, capacity, shown in (("S1", 8192, "reported"), (None, 8192, "missing"), ("S1", None, "missing"),
                                        ("Unknown", 8192, "placeholder"), ("S1", 0, "placeholder"),
                                        (" ", "N/A", "placeholder"), ("bad serial", 8192, "invalid"),
                                        ("S1", 4097, "invalid"), ("Unknown", -1, "invalid"), ("S1", True, "invalid")):
            with patch.dict(data["/first"], SerialNumber=serial, CapacityBytes=capacity):
                self.assertEqual(redfish_info.report(client)["drives"][0]["identity"], shown)
        self.assertNotIn("private", str(info))
        del data["/storage"]["Drives"]
        self.assertEqual(redfish_info.report(client)["storage"], "incomplete")
        client.prove_write.assert_not_called()
        client.hardware_addresses.assert_not_called()

    # Proves: MACHINES-44, MACHINES-63
    def test_bmc_info_preserves_partial_manager_status(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_info
        client = redfish_control.Client("https://bmc.example.test/redfish/v1/Systems/1", "test", "fake")
        links = [{"@odata.id": "/manager/" + name} for name in ("first", "denied", "last")]
        client.system = Mock(return_value={"Links": {"ManagedBy": links}})
        client._view = Mock(return_value=[])
        client._read = Mock(side_effect=[({"Model": "First"}, {}), redfish_control.ControllerError("denied"),
                                        ({"Model": "Last"}, {})])
        report = redfish_info.report(client)
        self.assertEqual(report["media"], "unknown")
        self.assertEqual([entry["model"] for entry in report["managers"]], ["First", "Last"])
        self.assertEqual(client._read.call_count, 3)
        self.assertEqual(len(client._managers), 1)
        with self.assertRaises(redfish_control.ControllerError):
            client.media_state()

    def test_redfish_storage_inventory(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk
        client = Mock()
        client._own.side_effect = lambda link, _doing: link

        def link(ref):
            return {"@odata.id": ref}

        system = {"Storages": link("/storage"), "Links": {"Chassis": [link("/case")]}}
        client.system.return_value = system
        disk = {"@odata.id": "/disk", "@odata.type": "#Drive.v1_17_0.Drive",
                "Status": {"State": "Enabled"}, "Protocol": "SAS", "MediaType": "SSD",
                "SerialNumber": "alpha", "CapacityBytes": 8192}
        store = {"Drives": [link("/disk")]}
        chassis = {"Links": {"Drives": [link("/disk")]}}
        resources = {"/storage": {"Members": [link("/controller")]},
                     "/controller": store, "/disk": disk, "/case": chassis,
                     "/volumes": {"Members": [link("/volume")]}, "/volume": {}}
        client._read.side_effect = lambda ref, doing: (resources[ref], {})
        with patch.dict(store, {"Volumes": link("/volumes")}, clear=True):
            with self.assertRaises(redfish_root_disk.Unproved) as missing:
                redfish_root_disk.inventory(client)
            self.assertEqual(missing.exception.reasons, ["volume-unproved"])
        for value in ("naa.500000000000000A", "0x500000000000000a", "50:00:00:00:00:00:00:0a"):
            disk["Identifiers"] = [{"DurableNameFormat": "NAA", "DurableName": value}]
            self.assertEqual(redfish_root_disk.inventory(client)[0]["wwn"], "0x500000000000000a")
        # Proves: MACHINES-58.
        for target, change, refused, reason in (
            (store, {"Volumes": link("/volumes")}, False, "volume-unproved"),
            (disk, {"Links": {"Volumes": [link("/volume")]}}, False, "volume-unproved"),
            (disk, {"Identifiers": disk["Identifiers"] * 2}, False, "identity-unproved"),
            (disk, {"Identifiers": [{"DurableNameFormat": "NAA", "DurableName": "5!00000000000000a"}]}, False, "identity-unproved"),
            (chassis, {"Links": {"Drives": [link("/other")]}}, False, "chassis-unproved"),
            (system, {"Storage": None}, False, "storage-unproved"),
            (disk, {"Status": {}}, False, "state-unproved"),
            (disk, {"@odata.type": "#Other"}, False, "storage-unproved"),
            (store, {"Drives@odata.count": 2}, False, "storage-unproved"),
            (disk, {"Links": {"Chassis": link("/other")}}, True, "fixed"),
            (disk, {"Removable": True}, True, "fixed"),
            (disk, {"Status": {"State": "Enabled", "Health": "Critical"}}, True, "drive-health"),
        ):
            with self.subTest(change=change), patch.dict(target, change):
                with self.assertRaises(redfish_root_disk.InventoryRefused if refused else redfish_root_disk.Unproved) as error:
                    redfish_root_disk.inventory(client)
                if refused:
                    self.assertEqual(error.exception.issue, reason)
                else:
                    self.assertIn(reason, error.exception.reasons)

    # Proves: MACHINES-58, MACHINES-65.
    def test_raid_root_and_direct_drives(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import redfish_root_disk as disks

        def link(name):
            return {"@odata.id": "/" + name}

        def drive(serial):
            return {"@odata.type": "#Drive.v1_17_0.Drive", "SerialNumber": serial,
                    "Status": {"State": "Enabled", "Health": "OK"}, "CapacityBytes": 16384,
                    "MediaType": "SSD", "Protocol": "SAS", "Links": {"Chassis": link("case")}}

        client = Mock()
        client._own.side_effect = lambda ref, doing: "https://example.test" + ref if ref.startswith("/") else ref
        client.system.return_value = {"Storage": link("storage"), "Links": {"Chassis": [link("case")]}}
        members = [link("a"), link("b")]
        volume = {**link("volume"), "@odata.type": "#Volume.v1_5_0.Volume", "RAIDType": "RAID1",
                  "Status": {"State": "Enabled", "Health": "OK"}, "CapacityBytes": 8192,
                  "Links": {"Drives": members},
                  "Identifiers": [{"DurableNameFormat": "NAA", "DurableName": "60000000000000000000000000000001"}]}
        resources = {"storage": {"Members": [link("raid"), link("local")]},
                     "raid": {"Drives": members, "Volumes": link("volumes")},
                     "volumes": {"Members": [link("volume")]}, "volume": volume,
                     "a": drive("left"), "b": drive("right"), "local": {"Drives": [link("data")]},
                     "data": dict(drive("data"), Protocol="NVMe")}
        client._read.side_effect = lambda ref, doing: (resources[ref.rsplit("/", 1)[1]], {})
        root, data = disks.inventory(client)
        self.assertEqual((root["serialNumber"], data["serialNumber"]), ("", "data"))
        selector = {key: root[key] for key in ("wwn", "sizeBytes", "volumeProof")}
        client.power_state.return_value = "Off"
        with patch.dict(resources["a"], HotspareType="Dedicated"), self.assertRaises(disks.Refused):
            disks.inventory(client)
        # Proves: MACHINES-58, MACHINES-65, MACHINES-S29.
        linux_root = {"wwn": root["wwn"], "sizeBytes": 8192, "serialNumber": "logical", "linuxProof": "a" * 64}
        with patch.dict(resources["a"], HotspareType=None), patch.dict(resources["data"], Status={"Health": "OK"}, HotspareType=None):
            pending = disks.observe_inventory(client)
            self.assertEqual(pending["diskIssue"], "linux-required")
            self.assertEqual(pending["drives"], [root, data])
            disks.prove(client, linux_root)
            with patch.dict(resources["data"], SerialNumber="logical"), self.assertRaises(disks.Refused):
                disks.prove(client, linux_root)
            with patch.dict(volume, CapacityBytes=16384), self.assertRaises(disks.Refused):
                disks.prove(client, linux_root)
            later = dict(drive("late"), Status={"State": "Disabled"})
            with patch.dict(resources, late=later), patch.dict(resources["local"], Drives=[link("data"), link("late")]):
                pending = disks.observe_inventory(client)
                self.assertEqual(pending["driveStatus"]["state"], "missing")
                self.assertEqual(pending["diskIssue"], "linux-required")
        disks.prove(client, linux_root)
        disks.prove(client, selector)
        with patch.dict(resources["a"], SerialNumber="different"), self.assertRaises(disks.Refused):
            disks.prove(client, selector)
        for target, change in (
            (volume, {"@odata.id": "/different"}),
            (resources["b"], {"FailurePredicted": True}),
            (volume, {"Links": {"Drives": [link("external")]}}),
            (volume, {"Status": {"State": "Enabled", "Health": "Warning"}}),
            (volume, {"Identifiers": []}),
            (resources["data"], {"Identifiers": volume["Identifiers"]}),
            (resources["data"], {"SerialNumber": "left"}),
            (resources["b"], {"Links": {"Chassis": link("case"), "Volumes": [link("other")]}}),
            (resources["a"], {"Protocol": "FC", "Removable": False}),
            (resources["volumes"], {"Members": [link("volume"), link("other")]}),
        ):
            with self.subTest(change=change), patch.dict(target, change), self.assertRaises(disks.Refused):
                disks.inventory(client)

    # Proves: MACHINES-58, MACHINES-65.
    def test_inventory_media_and_local_storage(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_media as media, disk_inventory

        with TemporaryDirectory() as tmp:
            source = Path(tmp) / "catalog/artifacts/boot.iso/content"
            source.parent.mkdir(parents=True)
            source.write_bytes(b"content")
            source.chmod(0o600)
            request = {"bootMedia": {"name": "boot.iso", "size": 7, "sha256": hashlib.sha256(b"content").hexdigest()}}
            material = {"bootMediaPath": str(source)}
            with patch.object(media.private_records, "directory") as check:
                with media.verified_source(request, material) as held:
                    self.assertEqual(Path(held).read_bytes(), b"content")
                check.assert_called_once_with(source.parent, False, None)
                source.write_bytes(b"changed")
                with self.assertRaises(ValueError), media.verified_source(request, material):
                    self.fail("changed media")
                alias = source.with_name("media")
                alias.symlink_to(source)
                with self.assertRaises((ValueError, OSError)), media.verified_source(request, {"bootMediaPath": str(alias)}):
                    self.fail("followed symlink")
            for path in ("rport-1:0-0/block/sda", "session1/block/sda", "nvme-fabrics/nvme0n1"):
                device = Path(tmp) / path
                device.mkdir(parents=True)
                with self.assertRaises(disk_inventory.Refused):
                    disk_inventory.topology(device)

    # Proves: MACHINES-58.
    def test_inventory_bond_hash_policy(self):
        sys.path.insert(0, str(ROOT / "ansible/collections"))
        from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_worker as worker

        def bond(policy):
            options = ["mode=balance-xor", "xmit_hash_policy=" + policy]
            return worker.bond_commands("bond", ["port"], options, {"port": "eth0"})

        for policy in ("layer3+4", "encap2+3", "vlan+srcmac"):
            self.assertEqual(bond(policy)[0][-2:], ["xmit_hash_policy", policy])
        for policy in ("", "layer3+4 mode", "x;y", "x=y"):
            with self.assertRaises(ValueError):
                bond(policy)

    def test_toolchain_launcher(self):
        subprocess.run(["sh", "-n", str(ROOT / "scripts/go")], check=True)


if __name__ == "__main__":
    unittest.main()
