"""Native OSD devices: stable device paths, identities, OSD creation windows, partial-OSD and DB/WAL clearing, orphan purging, variant proofs
and preparation."""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import hashlib
import os
import re

from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical
from ansible_collections.bootwright.core.plugins.module_utils.ceph_native import (
    CEPH_VOLUME_BLOCK, CEPH_VOLUME_GROUP, DEVICE_IDENTITIES, DEVICE_IDENTITIES_VERSION, DEVICE_TREE, LVM_UUID, NativeFailure, OSD_CLEAR_SECONDS,
    OSD_CLEAR_VERSION, OSD_UUID, Refusal, auxiliary_device_paths, cluster_scope, device_path, lvm_devices_lists, never_booted, osd_service_keys,
    require, unstarted_osd, volume_tool_running,
    journal_key,
)

# The cluster's OSD creation window: the opening `osd dump` of the apply in flight and the OSDs each ended apply allocated.
OSD_WINDOW_VERSION = "ceph-osd-window-v1"
OSD_WINDOW_LIMIT = 4096
# The host's OSD creation window: before its first preparation, the PVs, VGs and LVs each declared device holds.
OSD_DEVICE_WINDOW_VERSION = "ceph-osd-device-window-v1"
# The bounded clear of the one DB or WAL volume an interrupted OSD creation left on a declared device.
OSD_LV_CLEAR_VERSION = "ceph-osd-lv-clear-v1"
# lv_attr's sixth character is o while the volume is open.
LVM_OPEN = 5
# ceph-volume names a DB or WAL volume osd-<role>-<a fresh UUID> (objectstore/lvm.py _handle_physical_device), not by the OSD fsid.
CEPH_VOLUME_AUXILIARY = re.compile(r"osd-(db|wal)-[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")


def booted_fsids(private):
    """The OSD fsids the controller lends OSD preparation as booted, or None when it lends none: then no tagged DB or WAL volume clears."""
    if not private:
        return None
    require(isinstance(private, dict) and set(private) == {"booted"} and isinstance(private["booted"], list) and len(private["booted"]) <= OSD_WINDOW_LIMIT
            and all(isinstance(value, str) and OSD_UUID.fullmatch(value) is not None for value in private["booted"])
            and len(set(private["booted"])) == len(private["booted"]), "request")
    return frozenset(private["booted"])


class Devices:
    """Native OSD devices: stable device paths, identities, partial-OSD clearing, orphan purging, variant proofs and preparation."""

    def __init__(self, worker):
        self.worker = worker

    def prove_completed_osd_variants(self, physical=None, services=None):
        services = services if services is not None else [
            s for s in self.worker.request["services"] if s["service_type"] == "osd" and self.worker.host["name"] in s["placement"]["hosts"]
            and any(s["spec"].get(k) for k in ("encrypted", "tpm2", "db_devices", "wal_devices"))]
        if not services:
            return
        require(self.worker.markers.owned() and self.worker.markers.read(journal_key("osd-device", "intent")) == self.worker.osd_device_scope(), "ownership")
        physical = self.worker.physical_devices() if physical is None else physical
        observed = self.worker.command(list(DEVICE_TREE))
        output = self.worker.command(["/usr/sbin/lvs", "--reportformat", "json", "--options", "lv_path,lv_uuid,lv_tags,devices"])
        require(isinstance(observed, dict) and isinstance(observed.get("blockdevices"), list), "native-output")
        require(isinstance(output, dict) and isinstance(output.get("report"), list) and len(output["report"]) == 1, "native-output")
        rows = output["report"][0].get("lv")
        require(isinstance(rows, list) and len(rows) <= 1024, "native-output")
        for service in services:
            spec, allocations = service["spec"], {}
            for field, role in (("data_devices", "block"), ("db_devices", "db"), ("wal_devices", "wal")):
                for path in map(device_path, spec.get(field, {}).get("paths", [])):
                    device = physical.get(path) or next(d for d in self.worker.host["devices"] if d["path"] == path)
                    node = self.worker.node_of(path, physical)
                    disks = [d for d in observed["blockdevices"] if d.get("path") == node]
                    require(len(disks) == 1, "device-identity")
                    disk = disks[0]
                    require(disk.get("type") == "disk" and disk.get("serial") == device["serial"]
                            and disk.get("size") == device["sizeBytes"] and not any(disk.get("mountpoints") or []), "device-identity")
                    selected = []
                    for row in rows:
                        require(isinstance(row, dict) and isinstance(row.get("devices"), str), "native-output")
                        paths = [p.strip().split("(", 1)[0] for p in row["devices"].split(",")]
                        if node not in paths:
                            continue
                        require(paths == [node] and isinstance(row.get("lv_tags"), str), "foreign-osd")
                        tags = {}
                        for tag in row["lv_tags"].split(","):
                            key, separator, value = tag.strip().partition("=")
                            require(separator and key not in tags, "foreign-osd")
                            tags[key] = value
                        require(tags.get("ceph.cluster_fsid") == self.worker.request["fsid"] and tags.get("ceph.type") == role, "foreign-osd")
                        require(re.fullmatch(r"[0-9]+", tags.get("ceph.osd_id", "")) is not None
                                and re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", tags.get("ceph.osd_fsid", "")), "foreign-osd")
                        require(isinstance(row.get("lv_uuid"), str) and row["lv_uuid"] and isinstance(row.get("lv_path"), str), "foreign-osd")
                        self.prove_osd_crypto(row, tags, disk.get("children") or [], spec)
                        if role == "block":
                            retained = self.worker.markers.read(self.worker.osd_identity_marker(node))
                            identity = {"path": node, "id": int(tags["ceph.osd_id"]),
                                        "uuid": tags["ceph.osd_fsid"], "lvUUID": row["lv_uuid"]}
                            require(retained is None or retained == identity, "foreign-osd")
                        selected.append((row, tags))
                    if role == "block" and not selected and not disk.get("children") and not disk.get("fstype"):
                        # A data disk of the service that holds no OSD yet: no DB or WAL volume may name it below.
                        continue
                    require(selected and (role != "block" or len(selected) == 1), "foreign-osd")
                    require(len(disk.get("children") or []) == len(selected), "foreign-osd")
                    allocations.setdefault(role, []).extend(selected)
            blocks = allocations.get("block", [])
            require(len({t["ceph.osd_id"] for r, t in blocks}) == len(blocks), "foreign-osd")
            for role in ("db", "wal"):
                auxiliary = allocations.get(role, [])
                require(len({r["lv_uuid"] for r, t in auxiliary}) == len(auxiliary), "foreign-osd")
                for row, tags in auxiliary:
                    matches = [t for r, t in blocks if t["ceph.osd_id"] == tags["ceph.osd_id"]
                               and t["ceph.osd_fsid"] == tags["ceph.osd_fsid"] and t.get("ceph." + role + "_uuid") == row["lv_uuid"]]
                    require(len(matches) == 1, "foreign-osd")
                if role in allocations:
                    require(len(auxiliary) == len(blocks), "foreign-osd")

    def prove_osd_crypto(self, row, tags, children, spec):
        require(tags.get("ceph.encrypted", "0") == str(int(spec.get("encrypted", False)))
                and tags.get("ceph.with_tpm", "0") == str(int(spec.get("tpm2", False))), "foreign-osd")
        matches = [c for c in children if os.path.realpath(c.get("path", "")) == os.path.realpath(row["lv_path"])]
        require(len(matches) == 1 and matches[0].get("type") == "lvm" and not any(matches[0].get("mountpoints") or []), "foreign-osd")
        volume = matches[0]
        if spec.get("encrypted"):
            mappings = volume.get("children") or []
            require(volume.get("fstype") in (None, "", "crypto_LUKS"), "foreign-osd")
            require(len(mappings) == 1, "foreign-osd")
            volume = mappings[0]
            require(volume.get("type") == "crypt"
                    and os.path.realpath(volume.get("path", "")) == os.path.realpath("/dev/mapper/" + row["lv_uuid"]), "foreign-osd")
            metadata = self.worker.command(["/usr/sbin/cryptsetup", "luksDump", row["lv_path"]], json_result=False)
            require(isinstance(metadata, bytes) and len(metadata) <= 128 << 10, "native-output")
            require(re.match(rb"LUKS header information(?: for \S+\n)?\n", metadata) is not None, "foreign-osd")
            if spec.get("tpm2"):
                tokens = metadata.split(b"Tokens:\n")
                require(len(tokens) == 2 and re.search(rb"(?m)^\s+[0-9]+: systemd-tpm2\s*$", tokens[1].split(b"Digests:", 1)[0]), "foreign-osd")
        require(not volume.get("children") and not any(volume.get("mountpoints") or [])
                and volume.get("fstype") in (None, "", "ceph_bluestore"), "foreign-osd")

    def osd_device_scope(self):
        return {"version": "ceph-osd-device-intent-v1", "owner": self.worker.request["owner"], "fsid": self.worker.request["fsid"],
                "host": self.worker.host["name"], "devices": self.worker.host["devices"], "image": self.worker.request["image"]}

    def owned_osd_device(self, actual, item, signatures, device, alias):
        require(self.worker.markers.owned() and self.worker.markers.read(journal_key("osd-device", "intent")) == self.worker.osd_device_scope(),
                "device-not-empty")
        require(item.get("fstype") in (None, "", "LVM2_member") and not any(item.get("mountpoints") or []), "device-not-empty")
        require(all(isinstance(value, dict) and value.get("type") == "LVM2_member" for value in signatures), "device-not-empty")
        output = self.worker.command(["/usr/sbin/lvs", "--reportformat", "json", "--options", "lv_path,lv_uuid,lv_tags,devices"])
        require(isinstance(output, dict) and isinstance(output.get("report"), list) and len(output["report"]) == 1, "native-output")
        rows = output["report"][0].get("lv")
        require(isinstance(rows, list) and len(rows) <= 1024, "native-output")
        listed = []
        for row in rows:
            require(isinstance(row, dict) and isinstance(row.get("devices"), str), "native-output")
            paths = [part.strip().split("(", 1)[0] for part in row["devices"].split(",")]
            if actual not in paths:
                continue
            require(paths == [actual] and isinstance(row.get("lv_tags"), str), "foreign-osd")
            tags = {}
            for tag in row["lv_tags"].split(",") if row["lv_tags"] else []:
                key, separator, value = tag.strip().partition("=")
                require(separator and key not in tags, "foreign-osd")
                tags[key] = value
            listed.append((row, tags))
        if not listed or any("ceph.osd_id" not in tags for unused, tags in listed):
            return self.worker.owned_partial_osd(actual, item, signatures, listed, rows, device, alias)
        candidates = []
        for row, tags in listed:
            require(tags.get("ceph.cluster_fsid") == self.worker.request["fsid"] and tags.get("ceph.type") == "block", "foreign-osd")
            require(re.fullmatch(r"[0-9]+", tags.get("ceph.osd_id", "")) is not None
                    and re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", tags.get("ceph.osd_fsid", "")), "foreign-osd")
            require(isinstance(row.get("lv_uuid"), str) and row["lv_uuid"] and isinstance(row.get("lv_path"), str), "foreign-osd")
            children = item.get("children") or []
            specs = self.worker.osd_data_specs(actual)
            require(len(specs) == 1 and len(children) == 1, "foreign-osd")
            self.prove_osd_crypto(row, tags, children, specs[0])
            candidates.append({"path": actual, "id": int(tags["ceph.osd_id"]), "uuid": tags["ceph.osd_fsid"], "lvUUID": row["lv_uuid"]})
        require(len(candidates) == 1, "foreign-osd")
        retained = self.worker.markers.read(self.worker.osd_identity_marker(actual))
        require(retained is None or retained == candidates[0], "foreign-osd")
        return candidates[0]

    def osd_data_specs(self, actual):
        return [s["spec"] for s in self.worker.request["services"] if s["service_type"] == "osd" and self.worker.host["name"] in s["placement"]["hosts"]
                and any(self.worker.node_of(device_path(path), self.worker.bound_devices) == actual for path in s["spec"]["data_devices"]["paths"])]

    def owned_partial_osd(self, actual, item, signatures, listed, rows, device, alias):
        """The clear of a declared data disk that holds only this operation's own interrupted OSD creation; any other
        partial shape refuses osd-partial, since an interrupted creation and a foreign write cannot otherwise be told apart.

        Every condition is read-only: the intent the caller proved, no retained OSD identity, one declared OSD service
        without DB or WAL devices, one LVM signature, exactly one PV whose volume group ceph-volume named and that holds no
        other PV, exactly one block volume ceph-volume named, whose name carries the OSD fsid ceph-volume allocated,
        carrying no OSD ID and no other cluster's FSID, active as the disk's only holder and itself held by nothing,
        nothing mounted, and no ceph-volume running on the host. A disk this operation already cleared once is never
        cleared again. A clear an interrupted call left unfinished also admits its volume group without a volume, or its
        PV without a volume group, of the same recorded PV, disk and OSD fsid. A service that declares DB or WAL devices is
        admitted only because devices() classifies each of them first: complete, or the one owned volume clear_auxiliary_lvs
        removes, and any other shape refuses there."""
        require(all(tags.get("ceph.cluster_fsid", self.worker.request["fsid"]) == self.worker.request["fsid"] for unused, tags in listed), "foreign-osd")
        retained = self.osd_clear_record(alias, device)
        require(self.worker.markers.read(self.worker.osd_cleared_marker(alias)) is None, "osd-partial")
        specs = self.worker.osd_data_specs(actual)
        require(self.worker.markers.read(self.worker.osd_identity_marker(actual)) is None and len(specs) == 1, "osd-partial")
        require(len(signatures) == 1 and not any(item.get("mountpoints") or []), "osd-partial")
        volumes = self.physical_volumes()
        mine = [value for value in volumes if value["pv_name"] == actual]
        require(len(mine) == 1 and LVM_UUID.fullmatch(mine[0]["pv_uuid"]) is not None, "osd-partial")
        volume = mine[0]
        group = volume["vg_name"]
        if group:
            require(CEPH_VOLUME_GROUP.fullmatch(group) is not None and [value for value in volumes if value["vg_name"] == group] == [volume], "osd-partial")
        prefix = "/dev/" + group + "/"
        require(group or not listed, "osd-partial")
        require(len(listed) <= 1 and all(not isinstance(row.get("lv_path"), str) or not row["lv_path"].startswith(prefix)
                                         or any(row is mine_row for mine_row, unused in listed) for row in rows), "osd-partial")
        children = item.get("children") or []
        require(len(children) == len(listed), "osd-partial")
        osd = ""
        for (row, tags), child in zip(listed, children):
            path = row.get("lv_path")
            require(isinstance(path, str) and path.startswith(prefix) and CEPH_VOLUME_BLOCK.fullmatch(path[len(prefix):]) is not None, "osd-partial")
            require(all(key.startswith("ceph.") for key in tags) and "ceph.osd_id" not in tags and tags.get("ceph.type", "block") == "block", "osd-partial")
            require(isinstance(child, dict) and child.get("type") == "lvm" and not any(child.get("mountpoints") or []) and not child.get("children")
                    and isinstance(child.get("path"), str) and os.path.realpath(child["path"]) == os.path.realpath(path), "osd-partial")
            osd = path[len(prefix) + len("osd-block-"):]
        record = {"version": OSD_CLEAR_VERSION, "owner": self.worker.request["owner"], "fsid": self.worker.request["fsid"], "host": self.worker.host["name"],
                  "device": alias, "serial": device["serial"], "sizeBytes": device["sizeBytes"], "pvUUID": volume["pv_uuid"], "osdUUID": osd}
        if retained is None:
            # Without its block volume the OSD fsid ceph-volume allocated is unknown, so no OSD in the map can be attributed to it.
            require(osd, "osd-partial")
        else:
            require({key: value for key, value in retained.items() if key != "osdUUID"} == {key: value for key, value in record.items() if key != "osdUUID"}
                    and osd in ("", retained["osdUUID"]), "osd-partial")
            record = retained
        require(not volume_tool_running(), "osd-partial")
        return {"record": record, "path": actual, "shape": self.partial_shape(actual, group, volumes, rows)}

    def physical_volumes(self):
        output = self.worker.command(["/usr/sbin/pvs", "--reportformat", "json", "--options", "pv_name,pv_uuid,vg_name"])
        require(isinstance(output, dict) and isinstance(output.get("report"), list) and len(output["report"]) == 1, "native-output")
        volumes = output["report"][0].get("pv")
        require(isinstance(volumes, list) and len(volumes) <= 1024, "native-output")
        require(all(isinstance(value, dict) and all(isinstance(value.get(key), str) for key in ("pv_name", "pv_uuid", "vg_name"))
                    for value in volumes), "native-output")
        return volumes

    def logical_volumes(self):
        output = self.worker.command(["/usr/sbin/lvs", "--reportformat", "json", "--options", "lv_path,lv_uuid,lv_tags,devices"])
        require(isinstance(output, dict) and isinstance(output.get("report"), list) and len(output["report"]) == 1, "native-output")
        rows = output["report"][0].get("lv")
        require(isinstance(rows, list) and len(rows) <= 1024 and all(isinstance(row, dict) for row in rows), "native-output")
        return rows

    @staticmethod
    def partial_shape(actual, group, volumes, rows):
        """The PVs and volumes a zap of this disk touches: ceph-volume's --destroy removes every PV of the disk's volume group."""
        prefix = "/dev/" + group + "/"
        return canonical({"pvs": [value for value in volumes if value["pv_name"] == actual or group and value["vg_name"] == group],
                          "lvs": [row for row in rows if actual in str(row.get("devices", "")) or group and str(row.get("lv_path", "")).startswith(prefix)]})

    def osd_clear_record(self, alias, device, stage=b"clear"):
        """A retained clear record, which names the disk by its declared stable alias, serial and size."""
        record = self.worker.markers.read(self.worker.osd_clear_marker(alias, stage))
        require(record is None or isinstance(record, dict) and record.get("version") == OSD_CLEAR_VERSION and record.get("device") == alias
                and record.get("serial") == device["serial"] and record.get("sizeBytes") == device["sizeBytes"]
                and isinstance(record.get("pvUUID"), str) and LVM_UUID.fullmatch(record["pvUUID"]) is not None
                and isinstance(record.get("osdUUID"), str) and (record["osdUUID"] == "" or OSD_UUID.fullmatch(record["osdUUID"]) is not None),
                "osd-partial")
        return record

    @staticmethod
    def osd_clear_marker(alias, stage=b"clear"):
        """A clear's intent, or with stage b"cleared" its completion: OSD device records keyed by the stable alias, apart from the identity record."""
        return journal_key("osd-device", stage.decode("ascii"), hashlib.sha256(alias.encode()).hexdigest())

    @classmethod
    def osd_cleared_marker(cls, alias):
        return cls.osd_clear_marker(alias, b"cleared")

    def clear_partial_osds(self):
        """Zap each disk owned_partial_osd proved, after its intent and an unchanged re-read of its PVs and volumes; prove every
        disk empty again; then complete each clear, dropping only the zapped PV's own LVM devices-file entry once no PV of that
        UUID remains, a step an interrupted call's replay finishes."""
        recorded = {row["uuid"] for row in self.worker.observed_device_ids}
        require(all(clear["record"]["osdUUID"] not in recorded for clear in self.worker.osd_clears), "osd-partial")
        if self.worker.osd_clears:
            self.worker.verify_tool()
        for clear in self.worker.osd_clears:
            record, actual = clear["record"], clear["path"]
            self.worker.markers.write(self.worker.osd_clear_marker(record["device"]), record)
            volumes, rows = self.physical_volumes(), self.logical_volumes()
            group = next((value["vg_name"] for value in volumes if value["pv_name"] == actual), "")
            require(self.partial_shape(actual, group, volumes, rows) == clear["shape"] and not volume_tool_running(), "osd-partial")
            try:
                self.worker.command([self.worker.tool, "--image", self.worker.request["image"], "ceph-volume", "--fsid", self.worker.request["fsid"], "--",
                                     "lvm", "zap", "--destroy", actual], timeout=OSD_CLEAR_SECONDS, json_result=False)
            except NativeFailure as error:
                refused = Refusal("osd-clear-failed")
                refused.native_error = error.native_error
                raise refused from None
        cleared = [clear["record"]["device"] for clear in self.worker.osd_clears]
        self.worker.devices()
        require(not self.worker.osd_clears and set(cleared) <= {record["device"] for record in self.worker.osd_settled}, "osd-clear-unproved")
        for record in self.worker.osd_settled:
            identifier = record["pvUUID"].replace("-", "")
            if lvm_devices_lists(identifier):
                require(all(value["pv_uuid"] != record["pvUUID"] for value in self.physical_volumes()), "osd-clear-unproved")
                self.worker.command(["/usr/sbin/lvmdevices", "--yes", "--delpvid", identifier], json_result=False)
                require(not lvm_devices_lists(identifier), "osd-clear-unproved")
            self.worker.markers.write(self.worker.osd_cleared_marker(record["device"]), record)
            if record["osdUUID"]:
                self.worker.osd_orphans.append(record["osdUUID"])

    def purge_orphan_osds(self, orphans):
        """Purge only the never-booted OSD each completed clear's zapped volume named, settled from the map: none is done. Like
        every leftover, it is owned only when an ended attempt of the OSD creation window allocated it; any other refuses."""
        changed, record = False, None
        for osd in orphans:
            osdmap = self.osd_dump()
            matches = [value for value in osdmap["osds"] if value.get("uuid") == osd]
            require(len(matches) <= 1, "osd-orphan-unproved")
            if not matches:
                continue
            item = matches[0]
            require(type(item.get("osd")) is int and item["osd"] >= 0 and never_booted(item), "osd-orphan-booted")
            record = self.window_record() if record is None else record
            require(self.window_owns(item, record), "foreign-osd")
            self.purge_one(osd, item["osd"])
            changed = True
        return changed

    def purge_one(self, osd, identifier):
        """The purge record, then `osd purge-new` of one never-booted OSD, settled from a fresh map read."""
        self.worker.markers.write(self.worker.osd_purge_marker(osd),
                                  {"version": OSD_CLEAR_VERSION, "fsid": self.worker.request["fsid"], "osdUUID": osd, "id": identifier})
        self.worker.ceph("osd", "purge-new", "osd." + str(identifier), "--yes-i-really-mean-it", json_result=False)
        require(all(value.get("uuid") != osd for value in self.osd_map()), "osd-orphan-unproved")

    def osd_dump(self):
        osdmap = self.worker.ceph("osd", "dump")
        require(isinstance(osdmap, dict) and isinstance(osdmap.get("osds"), list) and len(osdmap["osds"]) <= 65536
                and all(isinstance(item, dict) for item in osdmap["osds"]), "native-output")
        return osdmap

    def osd_map(self):
        return self.osd_dump()["osds"]

    @staticmethod
    def osd_purge_marker(osd):
        return journal_key("osd-device", "purge", osd)

    @staticmethod
    def osd_identity_marker(path):
        return journal_key("osd-device", "identity", hashlib.sha256(path.encode()).hexdigest())

    def stable_device_path(self, host, device, *, submission=False):
        """Only the authored immutable physical WWN, the bound alias of a physical serial selection, or qualified QEMU disk identities."""
        if host.get("physical"):
            if device["path"].startswith("/dev/disk/by-serial/"):
                # The frozen device carries no alias; a submission reads the row host preparation bound and services published.
                row = self.worker.published_row(host, device) if submission else device
                require(isinstance(row, dict) and row.get("path") == device["path"] and isinstance(row.get("alias"), str)
                        and re.fullmatch(r"/dev/disk/by-id/[A-Za-z0-9_.:+-]{1,200}", row["alias"]) is not None, "device-identity")
                require(submission or os.path.realpath(row["alias"]) == row["kernelPath"], "device-identity")
                return row["alias"]
            require(device.get("wwn") and device["path"] == "/dev/disk/by-id/wwn-" + device["wwn"], "device-identity")
            return device["path"]
        if re.fullmatch(r"/dev/vd[a-z]+", device["path"]):
            return "/dev/disk/by-id/virtio-" + device["serial"]
        require(re.fullmatch(r"/dev/sd[a-z]+", device["path"]) is not None, "device-identity")
        identifier = "QEMU_QEMU_HARDDISK_" + device["serial"]
        if submission:
            identities = self.worker.device_identities()
            require(identities is not None and identities.get((host["name"], device["path"])) == identifier, "device-identity")
        return "/dev/disk/by-id/scsi-0" + identifier

    def node_of(self, path, physical=None):
        """The kernel node a requested device path names: a serial selection's bound kernel path, any other path's resolution."""
        if not path.startswith("/dev/disk/by-serial/"):
            return os.path.realpath(path)
        physical = self.worker.physical_devices() if physical is None else physical
        row = physical.get(path)
        require(isinstance(row, dict) and isinstance(row.get("kernelPath"), str), "device-identity")
        return row["kernelPath"]

    def physical_devices(self):
        if not self.worker.host.get("physical"):
            return {}
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime
        reader = ceph_host_runtime.HostRuntime(cluster_scope(self.worker.request), self.worker.host["name"])
        return {value["path"]: value for value in reader.host_devices()["devices"]}

    def devices(self):
        physical = self.worker.bound_devices = self.worker.physical_devices()
        self.worker.observed_device_ids, self.worker.osd_clears, self.worker.osd_settled, self.worker.osd_orphans = [], [], [], []
        self.worker.lv_clears, self.worker.lv_settled, self.worker.declared_devices = [], [], []
        if self.worker.markers.owned() and self.worker.markers.read(journal_key("registry", "file")) is not None:
            self.worker.prove_registry()
        observed = self.worker.command(list(DEVICE_TREE))
        require(isinstance(observed, dict) and isinstance(observed.get("blockdevices"), list), "device-unproved")
        flattened = []

        def visit(items):
            require(isinstance(items, list) and len(flattened) + len(items) <= 4096, "device-unproved")
            for item in items:
                require(isinstance(item, dict), "device-unproved")
                flattened.append(item)
                visit(item.get("children", []))

        visit(observed["blockdevices"])
        resolved = set()
        for frozen_device in self.worker.host["devices"]:
            device = physical.get(frozen_device["path"], frozen_device)
            actual = self.worker.node_of(device["path"], physical)
            require(actual not in resolved, "device-identity")
            resolved.add(actual)
            alias = self.worker.stable_device_path(self.worker.host, device)
            require(os.path.realpath(alias) == actual, "device-identity")
            matches = [value for value in flattened if value.get("path") == actual]
            require(len(matches) == 1, "device-unproved")
            item = matches[0]
            require(item.get("type") == "disk" and str(item.get("serial", "")).strip() == device["serial"]
                    and item.get("size") == device["sizeBytes"], "device-identity")
            self.worker.declared_devices.append({"device": device, "alias": alias, "path": actual})
            if alias.startswith("/dev/disk/by-id/scsi-"):
                from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime as runtime
                raw = self.worker.command(["/usr/bin/udevadm", "info", "--query=property", "--name=" + actual], json_result=False)
                require(isinstance(raw, bytes) and 0 < len(raw) <= 128 << 10, "device-identity")
                values = {}
                for line in raw.splitlines():
                    require(b"=" in line and len(line) <= 4096, "device-identity")
                    name, value = line.split(b"=", 1)
                    if name in (b"ID_SERIAL", b"ID_SCSI_SERIAL", b"ID_VENDOR", b"ID_MODEL"):
                        require(name not in values and all(32 <= byte <= 126 for byte in value), "device-identity")
                        values[name] = value
                environment = {name.decode("ascii"): value.decode("ascii") for name, value in values.items()}
                require(environment.get("ID_SCSI_SERIAL") == device["serial"]
                        and environment.get("ID_SERIAL") == "0QEMU_QEMU_HARDDISK_" + device["serial"]
                        and runtime.native_form(environment) == "QEMU_QEMU_HARDDISK_" + device["serial"]
                        and os.path.realpath(alias) == actual, "device-identity")
            signatures = self.worker.command(["/usr/sbin/wipefs", "--no-act", "--json", actual])
            require(isinstance(signatures, dict) and isinstance(signatures.get("signatures"), list), "device-not-empty")
            if item.get("children") or item.get("fstype") or any(item.get("mountpoints") or []) or signatures["signatures"]:
                if device["path"] in auxiliary_device_paths(self.worker.request, self.worker.host["name"]):
                    self.classify_auxiliary({"device": device, "alias": alias, "path": actual}, item, signatures["signatures"], physical)
                    continue
                found = self.owned_osd_device(actual, item, signatures["signatures"], device, alias)
                (self.worker.osd_clears if "record" in found else self.worker.observed_device_ids).append(found)
                if "record" in found:
                    continue
                observed = found["uuid"]
            else:
                require(self.worker.markers.read(self.worker.osd_identity_marker(actual)) is None, "foreign-osd")
                observed = ""
            pending, done = self.osd_clear_record(alias, device), self.osd_clear_record(alias, device, b"cleared")
            require(done is None or done == pending, "osd-partial")
            if pending is not None and done is None and (not observed or self.zapped_before(actual, pending, observed)):
                self.worker.osd_settled.append(pending)
            elif done is not None and done["osdUUID"] and done["osdUUID"] != observed:
                # A completed clear names its orphan even after the OSD service created the disk's OSD again.
                self.worker.osd_orphans.append(done["osdUUID"])
        return {"devices": len(self.worker.host["devices"])}

    def completed_auxiliary(self, path, item, signatures, physical):
        require(self.worker.markers.owned() and self.worker.markers.read(journal_key("osd-device", "intent")) == self.worker.osd_device_scope(),
                "device-not-empty")
        require(item.get("fstype") in (None, "", "LVM2_member") and not any(item.get("mountpoints") or [])
                and item.get("children") and all(child.get("type") == "lvm" for child in item["children"])
                and all(isinstance(value, dict) and value.get("type") == "LVM2_member" for value in signatures), "device-not-empty")
        services = [s for s in self.worker.request["services"] if s["service_type"] == "osd" and self.worker.host["name"] in s["placement"]["hosts"]
                    and any(path in s["spec"].get(field, {}).get("paths", []) for field in ("db_devices", "wal_devices"))]
        require(len(services) == 1, "device-not-empty")
        self.worker.prove_completed_osd_variants(physical, services)

    def zapped_before(self, actual, pending, observed):
        """Whether a clear whose completion was never recorded zapped the disk before the OSD service created a complete OSD on it
        again: that OSD carries neither the OSD fsid nor the PV the clear's intent proved, so the clear completes and names its orphan."""
        mine = [value["pv_uuid"] for value in self.physical_volumes() if value["pv_name"] == actual]
        return bool(pending["osdUUID"]) and pending["osdUUID"] != observed and len(mine) == 1 and mine[0] != pending["pvUUID"]

    def osd_prepare(self, private=None):
        """Prove the declared devices, record the host's creation window and intent once, clear the owned leftovers devices() proved,
        and report whether ceph-volume was idle here throughout and every OSD fsid a volume on this host names, for the purge of the
        window's never-booted OSDs on the bootstrap host. The controller lends the OSD fsids the cluster's map showed booted, when its
        first observation read the map."""
        require(self.worker.markers.owned(), "ownership")
        self.worker.booted = booted_fsids(private)
        scope = self.worker.osd_device_scope()
        retained = self.worker.markers.read(journal_key("osd-device", "intent"))
        require(retained is None or retained == scope, "ownership")
        idle = not volume_tool_running()
        self.worker.devices()
        if retained is None:
            self.record_host_window()
            self.worker.markers.write(journal_key("osd-device", "intent"), scope)
        changed = retained is None
        if self.worker.osd_clears or self.worker.osd_settled:
            self.clear_partial_osds()
            changed = True
        if self.worker.lv_clears or self.worker.lv_settled:
            self.clear_auxiliary_lvs()
            changed = True
        orphans = sorted(set(self.worker.osd_orphans))
        for row in self.worker.observed_device_ids:
            marker = self.worker.osd_identity_marker(row["path"])
            previous = self.worker.markers.read(marker)
            require(previous is None or previous == row, "foreign-osd")
            if previous is None:
                self.worker.markers.write(marker, row)
                changed = True
        result = {"changed": changed, "fsids": self.volume_fsids(), "idle": idle and not volume_tool_running()}
        if orphans:
            result["orphans"] = orphans
        return result

    def device_identities(self, publish=None):
        """The cluster's OSD device identities, as each host's preparation derived them."""
        record = self.worker.markers.read(DEVICE_IDENTITIES)
        if publish is not None:
            expected = {"version": DEVICE_IDENTITIES_VERSION, "fsid": self.worker.request["fsid"], "devices": publish}
            self.worker.identity_rows(expected)
            require(record is None or canonical(record) == canonical(expected), "device-identity")
            if record is None:
                require(self.worker.markers.owned(), "ownership")
                self.worker.markers.write(DEVICE_IDENTITIES, expected)
                record = self.worker.markers.read(DEVICE_IDENTITIES)
        return None if record is None else self.worker.identity_rows(record)

    def identity_rows(self, record):
        from ansible_collections.bootwright.core.plugins.module_utils import ceph_host_runtime
        wanted = [(host["name"], device) for host in self.worker.request["hosts"] for device in host["devices"]]
        require(isinstance(record, dict) and set(record) == {"version", "fsid", "devices"}, "device-identity")
        require(record["version"] == DEVICE_IDENTITIES_VERSION and record["fsid"] == self.worker.request["fsid"], "device-identity")
        rows = record["devices"]
        require(isinstance(rows, list) and len(rows) == len(wanted), "device-identity")
        result = {}
        for value, (host, device) in zip(rows, wanted):
            ceph_host_runtime.row(value, self.worker.request, host)
            require(value["path"] == device["path"], "device-identity")
            result[(host, device["path"])] = value["deviceID"]
        ceph_host_runtime.distinct_devices(rows)
        return result

    # The cluster's OSD creation window, on the bootstrap host: one record over every OSD service.

    @staticmethod
    def window_marker():
        return journal_key("osd-window", "attempt")

    def map_reading(self):
        """One `osd dump` of this cluster: its epoch, every OSD ID and OSD fsid it holds, all distinct, and each ID with its fsid."""
        dump = self.worker.ceph("osd", "dump")
        require(isinstance(dump, dict) and dump.get("fsid") == self.worker.request["fsid"] and type(dump.get("epoch")) is int and dump["epoch"] >= 0
                and isinstance(dump.get("osds"), list) and len(dump["osds"]) <= OSD_WINDOW_LIMIT, "native-output")
        pairs = []
        for item in dump["osds"]:
            require(isinstance(item, dict) and type(item.get("osd")) is int and 0 <= item["osd"] <= 65535
                    and isinstance(item.get("uuid"), str) and OSD_UUID.fullmatch(item["uuid"]) is not None, "native-output")
            pairs.append({"id": item["osd"], "uuid": item["uuid"]})
        ids, uuids = [pair["id"] for pair in pairs], [pair["uuid"] for pair in pairs]
        require(len(set(ids)) == len(ids) and len(set(uuids)) == len(uuids), "native-output")
        return {"epoch": dump["epoch"], "ids": sorted(ids), "uuids": sorted(uuids)}, pairs

    @staticmethod
    def opening_shape(value):
        return (isinstance(value, dict) and set(value) == {"epoch", "ids", "uuids"} and type(value["epoch"]) is int and value["epoch"] >= 0
                and isinstance(value["ids"], list) and all(type(item) is int for item in value["ids"]) and value["ids"] == sorted(set(value["ids"]))
                and isinstance(value["uuids"], list) and all(isinstance(item, str) and OSD_UUID.fullmatch(item) for item in value["uuids"])
                and value["uuids"] == sorted(set(value["uuids"])))

    @staticmethod
    def allocation_shape(value):
        return (isinstance(value, list) and len(value) <= OSD_WINDOW_LIMIT
                and all(isinstance(item, dict) and set(item) == {"id", "uuid"} and type(item["id"]) is int and 0 <= item["id"] <= 65535
                        and isinstance(item["uuid"], str) and OSD_UUID.fullmatch(item["uuid"]) is not None for item in value)
                and value == sorted(value, key=lambda item: (item["id"], item["uuid"]))
                and len({(item["id"], item["uuid"]) for item in value}) == len(value))

    def window_record(self):
        """The cluster's retained window of this owner, or None: the opening read of the attempt in flight, if any, and every OSD,
        by ID and fsid, an ended attempt allocated."""
        record = self.worker.markers.read(self.window_marker())
        if record is None:
            return None
        require(isinstance(record, dict) and set(record) == {"version", "owner", "fsid", "scope", "open", "allocated"}
                and record["version"] == OSD_WINDOW_VERSION and record["owner"] == self.worker.request["owner"]
                and record["fsid"] == self.worker.request["fsid"] and isinstance(record["scope"], dict)
                and (record["open"] is None or self.opening_shape(record["open"])) and self.allocation_shape(record["allocated"]), "ownership")
        return record

    def end_attempt(self, record):
        """Under the window's claim, end the attempt in flight: every map entry whose ID and fsid its opening read both lacked is
        what it allocated; then no attempt is open. A window with no attempt in flight is returned unchanged, with no read."""
        if record is None or record["open"] is None:
            return record
        opening, pairs = self.map_reading()
        allocated = {(item["id"], item["uuid"]) for item in record["allocated"]}
        allocated.update((pair["id"], pair["uuid"]) for pair in pairs
                         if pair["id"] not in record["open"]["ids"] and pair["uuid"] not in record["open"]["uuids"])
        require(len(allocated) <= OSD_WINDOW_LIMIT and opening["epoch"] >= record["open"]["epoch"], "native-output")
        value = dict(record, open=None, allocated=[{"id": osd, "uuid": uuid} for osd, uuid in sorted(allocated)])
        self.worker.markers.refresh(self.window_marker(), record, value)
        return value

    def admit_service_attempt(self):
        """Require a closed prior native intent before the services call can write."""
        record = self.window_record()
        if record is None:
            require(all(self.worker.markers.read(journal_key("service", "attempt", key)) is None
                        for key in osd_service_keys(self.worker.request)), "ownership")
            return
        require(canonical(record["scope"]) == canonical(self.worker.recovery_scope()), "ownership")
        require(record["open"] is None, "osd-window-open")

    def open_attempt(self, scope):
        """Before the services call submits anything, after its purges: this run's attempt opens on one map read. Every apply that
        reaches the services call is an attempt, since cephadm goes on creating the OSDs of a service already submitted."""
        if not osd_service_keys(self.worker.request):
            return
        record = self.window_record()
        opening, unused = self.map_reading()
        value = {"version": OSD_WINDOW_VERSION, "owner": self.worker.request["owner"], "fsid": self.worker.request["fsid"], "scope": scope,
                 "open": opening, "allocated": [] if record is None else record["allocated"]}
        self.worker.markers.refresh(self.window_marker(), record, value)

    def purge_consistent(self, osd, uuid):
        """No purge of this fsid was recorded under another ID: a fsid purged once never returns under a new ID as ours."""
        purged = self.worker.markers.read(self.osd_purge_marker(uuid))
        return purged is None or isinstance(purged, dict) and purged.get("id") == osd

    @staticmethod
    def entry_identity(entry):
        osd, uuid = entry.get("osd"), entry.get("uuid")
        if type(osd) is not int or not isinstance(uuid, str) or OSD_UUID.fullmatch(uuid) is None:
            return None
        return osd, uuid

    def window_owns(self, entry, record):
        """Whether an ended attempt allocated this exact map entry, its ID with its fsid: the only never-booted OSD a purge may take."""
        identity = self.entry_identity(entry)
        return (identity is not None and record is not None and {"id": identity[0], "uuid": identity[1]} in record["allocated"]
                and self.purge_consistent(*identity))

    def window_in_flight(self, entry, record, epoch):
        """Whether the attempt in flight may have allocated this map entry: its opening read held neither its ID nor its fsid and is
        not newer than this map. Observation tolerates it; no purge takes it until the attempt ends."""
        identity = self.entry_identity(entry)
        opening = None if record is None else record["open"]
        return (identity is not None and opening is not None and type(epoch) is int and epoch >= opening["epoch"]
                and identity[0] not in opening["ids"] and identity[1] not in opening["uuids"] and self.purge_consistent(*identity))

    def attributed_unbooted(self, metadata, osdmap):
        """The never-booted map entries whose metadata names no device, split into those the window attributes, allocated by an
        ended attempt or possibly by the one in flight, and the rest."""
        unbooted = [entry for entry in (unstarted_osd(item, osdmap["osds"]) for item in metadata) if entry is not None]
        if not unbooted:
            return [], []
        record = self.window_record()
        owned = [entry for entry in unbooted if self.window_owns(entry, record) or self.window_in_flight(entry, record, osdmap.get("epoch"))]
        return owned, [entry for entry in unbooted if not any(entry is value for value in owned)]

    def purge_window_orphans(self, candidates):
        """Purge each never-booted OSD the run's first observation attributed to the window and no host's volume names, which the
        controller passes only once every OSD host read ceph-volume idle. One that booted, took a device or changed ID since is
        skipped; one no ended attempt allocated refuses."""
        changed, record = False, None
        for candidate in candidates:
            osdmap = self.osd_dump()
            metadata = self.worker.ceph("osd", "metadata")
            require(isinstance(metadata, list) and all(isinstance(item, dict) for item in metadata), "native-output")
            entries = [value for value in osdmap["osds"] if value.get("uuid") == candidate["uuid"] or value.get("osd") == candidate["id"]]
            items = [item for item in metadata if item.get("id") == candidate["id"]]
            if len(entries) != 1 or len(items) > 1:
                continue
            entry = unstarted_osd(items[0] if items else {"id": candidate["id"]}, osdmap["osds"])
            if entry is None or entry.get("uuid") != candidate["uuid"]:
                continue
            record = self.window_record() if record is None else record
            require(self.window_owns(entry, record), "foreign-osd")
            self.purge_one(candidate["uuid"], candidate["id"])
            changed = True
        return changed

    def close_windows(self):
        """Record the end of a creation attempt after the cluster was proved ready."""
        require(self.worker.request["action"] == "cluster" and self.worker.host["name"] == self.worker.request["bootstrap"], "request")
        require(self.worker.markers.owned(), "ownership")
        with self.worker.creation_claim("osd-window", ""):
            self.end_attempt(self.window_record())
        return {"changed": False}

    # The host's creation window and the bounded clear of one DB or WAL volume.

    def lvm_reading(self):
        """One pvs and one lvs pass with the UUIDs, names, tags, devices and states the host window and DB/WAL clears compare."""
        found = []
        for argv, kind, fields in ((["/usr/sbin/pvs", "--reportformat", "json", "--options", "pv_name,pv_uuid,vg_name,vg_uuid"], "pv",
                                    ("pv_name", "pv_uuid", "vg_name", "vg_uuid")),
                                   (["/usr/sbin/lvs", "--reportformat", "json", "--options", "lv_uuid,vg_uuid,lv_name,vg_name,lv_path,lv_tags,devices,lv_attr"],
                                    "lv", ("lv_uuid", "vg_uuid", "lv_name", "vg_name", "lv_path", "lv_tags", "devices", "lv_attr"))):
            output = self.worker.command(argv)
            require(isinstance(output, dict) and isinstance(output.get("report"), list) and len(output["report"]) == 1
                    and isinstance(output["report"][0], dict), "native-output")
            rows = output["report"][0].get(kind)
            require(isinstance(rows, list) and len(rows) <= 1024
                    and all(isinstance(row, dict) and all(isinstance(row.get(field), str) for field in fields) for row in rows), "native-output")
            found.append(rows)
        return found[0], found[1]

    @staticmethod
    def volume_paths(row):
        return [part.strip().split("(", 1)[0] for part in str(row.get("devices", "")).split(",")]

    @staticmethod
    def volume_tags(row):
        """An LV's tags, or None when a tag has no value separator or repeats."""
        tags = {}
        for tag in str(row.get("lv_tags", "")).split(",") if row.get("lv_tags") else []:
            key, separator, value = tag.strip().partition("=")
            if not separator or key in tags:
                return None
            tags[key] = value
        return tags

    def record_host_window(self):
        """Before the host's intent is first written, each declared device's PVs, VGs and LVs, from one pvs and one lvs pass after
        devices() proved every alias's serial and size; replaced while no intent exists, frozen once it does."""
        volumes, logical = self.lvm_reading()
        devices = []
        for declared in self.worker.declared_devices:
            node, device = declared["path"], declared["device"]
            mine = [value for value in volumes if value["pv_name"] == node]
            devices.append({"device": declared["alias"], "serial": device["serial"], "sizeBytes": device["sizeBytes"],
                            "pvUUIDs": sorted(value["pv_uuid"] for value in mine), "vgUUIDs": sorted({value["vg_uuid"] for value in mine if value["vg_uuid"]}),
                            "lvUUIDs": sorted(row["lv_uuid"] for row in logical if node in self.volume_paths(row))})
        value = {"version": OSD_DEVICE_WINDOW_VERSION, "owner": self.worker.request["owner"], "fsid": self.worker.request["fsid"],
                 "host": self.worker.host["name"], "devices": devices}
        marker = journal_key("osd-device", "window")
        self.worker.markers.refresh(marker, self.worker.markers.read(marker), value)

    def host_window_entry(self, declared):
        """The frozen host window's entry for one declared device, or None when the host recorded no window."""
        record = self.worker.markers.read(journal_key("osd-device", "window"))
        if record is None:
            return None
        require(isinstance(record, dict) and set(record) == {"version", "owner", "fsid", "host", "devices"} and record["version"] == OSD_DEVICE_WINDOW_VERSION
                and record["owner"] == self.worker.request["owner"] and record["fsid"] == self.worker.request["fsid"]
                and record["host"] == self.worker.host["name"] and isinstance(record["devices"], list), "osd-partial")
        entries = [entry for entry in record["devices"] if isinstance(entry, dict) and entry.get("device") == declared["alias"]]
        require(len(entries) == 1 and entries[0].get("serial") == declared["device"]["serial"]
                and entries[0].get("sizeBytes") == declared["device"]["sizeBytes"]
                and all(isinstance(entries[0].get(field), list) and all(isinstance(value, str) for value in entries[0][field])
                        for field in ("pvUUIDs", "vgUUIDs", "lvUUIDs")), "osd-partial")
        return entries[0]

    def referenced_volumes(self, logical):
        """The LV UUIDs a block volume of this cluster names as its DB or WAL volume."""
        found = set()
        for row in logical:
            tags = self.volume_tags(row) or {}
            if tags.get("ceph.type") == "block" and tags.get("ceph.cluster_fsid") == self.worker.request["fsid"]:
                found.update(tags[name] for name in ("ceph.db_uuid", "ceph.wal_uuid") if tags.get(name))
        return found

    def auxiliary_role(self, path):
        roles = {role for s in self.worker.request["services"] if s["service_type"] == "osd" and self.worker.host["name"] in s["placement"]["hosts"]
                 for field, role in (("db_devices", "db"), ("wal_devices", "wal")) if path in s["spec"].get(field, {}).get("paths", [])}
        require(len(roles) == 1, "osd-partial")
        return roles.pop()

    def classify_auxiliary(self, declared, item, signatures, physical):
        """Classify a nonempty declared DB or WAL device, read-only. With no volume outside the host window that no block volume of
        this cluster names it holds complete owned allocations, or only the volume group a completed clear emptied; with one, the
        owned leftover of an interrupted creation lv_clear_proof proves; a clear's intent replays or settles. Anything else refuses."""
        device, alias = declared["device"], declared["alias"]
        require(self.worker.markers.owned() and self.worker.markers.read(journal_key("osd-device", "intent")) == self.worker.osd_device_scope(),
                "device-not-empty")
        require(item.get("fstype") in (None, "", "LVM2_member") and not any(item.get("mountpoints") or [])
                and all(isinstance(value, dict) and value.get("type") == "LVM2_member" for value in signatures), "device-not-empty")
        pending, done = self.lv_clear_record(alias, device), self.lv_clear_record(alias, device, cleared=True)
        require(done is None or done == pending, "osd-partial")
        # Children other than volumes, or an LVM signature with no volume that no clear of ours emptied, are not ours to judge.
        require(all(isinstance(child, dict) and child.get("type") == "lvm" for child in item.get("children") or [])
                and (item.get("children") or pending is not None), "device-not-empty")
        window = self.host_window_entry(declared)
        if pending is not None and done is None:
            return self.replay_lv_clear(declared, item, window, pending)
        logical = self.logical_volumes()
        known = set(window["lvUUIDs"]) if window is not None else set()
        referenced = self.referenced_volumes(logical)
        mine = [row for row in logical if declared["path"] in self.volume_paths(row)]
        new = [row for row in mine if row.get("lv_uuid") not in known and row.get("lv_uuid") not in referenced]
        if new:
            # At most one clear per device and operation: a new volume after a completed clear refuses.
            require(done is None, "osd-partial")
            self.worker.lv_clears.append(self.lv_clear_proof(declared, item, window))
            return None
        if done is not None and done["osdUUID"]:
            self.worker.osd_orphans.append(done["osdUUID"])
        if not mine:
            # Only the volume group and PV a completed clear left, in which the next OSD creation allocates again.
            volumes, unused = self.lvm_reading()
            require(done is not None and sorted(v["pv_uuid"] for v in volumes if v["vg_uuid"] == done["vgUUID"]) == done["pvUUIDs"]
                    and [v["pv_name"] for v in volumes if v["vg_uuid"] == done["vgUUID"]] == [declared["path"]], "osd-partial")
            return None
        return self.completed_auxiliary(device["path"], item, signatures, physical)

    def lv_clear_proof(self, declared, item, window):
        """The one owned leftover volume of an interrupted OSD creation on a declared DB or WAL device, proved read-only.

        ceph-volume's prepare (objectstore/lvm.py) runs `osd new`, creates the data volume group and its block volume tagged only
        ceph.type, then for DB and then WAL creates the volume osd-<role>-<fresh UUID> in the device's ceph volume group (a new one
        on an empty device) and tags it with the whole set at once, ceph.osd_fsid and ceph.osd_id included, before the block volume
        is tagged. So the leftover is untagged, or fully tagged with a ceph.osd_fsid no tagged block volume carries. Every other
        condition: the host window exists; the device's one PV is the whole device and its volume group, named ceph-<uuid>, spans
        no other device and is the one the window recorded or new on a device the window recorded empty; every other volume of the
        group is a window volume or one a block volume of this cluster names; the leftover is not open, has no holder or dm-crypt
        child, and no ceph-volume runs on the host."""
        device, node = declared["device"], declared["path"]
        require(window is not None, "osd-partial")
        volumes, logical = self.lvm_reading()
        mine = [value for value in volumes if value["pv_name"] == node]
        require(len(mine) == 1 and LVM_UUID.fullmatch(mine[0]["pv_uuid"]) is not None and CEPH_VOLUME_GROUP.fullmatch(mine[0]["vg_name"]) is not None
                and mine[0]["vg_uuid"], "osd-partial")
        group = mine[0]
        require([value["pv_name"] for value in volumes if value["vg_uuid"] == group["vg_uuid"]] == [node]
                and window["vgUUIDs"] in ([], [group["vg_uuid"]]) and window["pvUUIDs"] in ([], [group["pv_uuid"]]), "osd-partial")
        members = [row for row in logical if row["vg_uuid"] == group["vg_uuid"]]
        require(all(self.volume_paths(row) == [node] for row in members)
                and sorted(row["lv_uuid"] for row in logical if node in self.volume_paths(row)) == sorted(row["lv_uuid"] for row in members), "osd-partial")
        referenced = self.referenced_volumes(logical)
        new = [row for row in members if row["lv_uuid"] not in window["lvUUIDs"] and row["lv_uuid"] not in referenced]
        require(len(new) == 1, "osd-partial")
        volume, role = new[0], self.auxiliary_role(device["path"])
        require(volume["vg_name"] == group["vg_name"] and CEPH_VOLUME_AUXILIARY.fullmatch(volume["lv_name"]) is not None
                and volume["lv_name"].startswith("osd-" + role + "-") and len(volume["lv_attr"]) > LVM_OPEN and volume["lv_attr"][LVM_OPEN] != "o",
                "osd-partial")
        osd = self.leftover_osd(volume, role, logical)
        children = item.get("children") or []
        target = os.path.realpath(volume["lv_path"])
        matches = [child for child in children if isinstance(child, dict) and os.path.realpath(str(child.get("path", ""))) == target]
        require(len(children) == len(members) and all(isinstance(child, dict) and child.get("type") == "lvm" for child in children)
                and len(matches) == 1 and not matches[0].get("children") and not any(matches[0].get("mountpoints") or []), "osd-partial")
        require(not volume_tool_running(), "osd-partial")
        record = {"version": OSD_LV_CLEAR_VERSION, "device": declared["alias"], "serial": device["serial"], "sizeBytes": device["sizeBytes"],
                  "pvUUIDs": [group["pv_uuid"]], "vgUUID": group["vg_uuid"], "vgName": group["vg_name"], "lvUUID": volume["lv_uuid"],
                  "lvName": volume["lv_name"], "osdUUID": osd, "kept": sorted(row["lv_uuid"] for row in members if row is not volume)}
        return {"record": record, "path": node, "shape": self.lv_shape(group["vg_uuid"], volumes, logical),
                "kept": {row["lv_uuid"]: row["lv_tags"] for row in members if row is not volume}}

    def leftover_osd(self, volume, role, logical):
        """The OSD fsid a fully tagged leftover names, or "" when it carries no tag; any other tag state refuses."""
        tags = self.volume_tags(volume)
        require(tags is not None, "osd-partial")
        if not tags:
            return ""
        require(all(key.startswith("ceph.") for key in tags) and tags.get("ceph.type") == role
                and tags.get("ceph.cluster_fsid") == self.worker.request["fsid"] and re.fullmatch(r"[0-9]+", tags.get("ceph.osd_id", "")) is not None
                and OSD_UUID.fullmatch(tags.get("ceph.osd_fsid", "")) is not None, "osd-partial")
        osd = tags["ceph.osd_fsid"]
        for row in logical:
            other = self.volume_tags(row)
            require(other is not None and not (other.get("ceph.type") == "block" and other.get("ceph.osd_fsid") == osd), "osd-partial")
        return osd

    @staticmethod
    def lv_shape(group, volumes, logical):
        """The PVs and volumes of one volume group, which an LV clear re-reads unchanged before it removes anything."""
        return canonical({"pvs": sorted(([value["pv_name"], value["pv_uuid"]] for value in volumes if value["vg_uuid"] == group)),
                          "lvs": sorted(([row["lv_uuid"], row["lv_name"], row["vg_name"], row["lv_tags"], row["devices"]] for row in logical
                                         if row["vg_uuid"] == group))})

    def replay_lv_clear(self, declared, item, window, pending):
        """An LV clear whose completion is absent: its volume still present is proved and removed again, and once absent with the kept
        volumes and PVs intact it settles without a command; any other shape refuses."""
        unused, logical = self.lvm_reading()
        if any(row["lv_uuid"] == pending["lvUUID"] for row in logical):
            clear = self.lv_clear_proof(declared, item, window)
            require(clear["record"] == pending, "osd-partial")
            self.worker.lv_clears.append(clear)
        else:
            self.prove_lv_cleared(pending, declared["path"], "osd-partial")
            self.worker.lv_settled.append({"record": pending, "path": declared["path"]})

    def prove_lv_cleared(self, record, node, reason, kept=None):
        """The proof after: the volume group holds exactly its kept volumes (with their tags when known) and its same PV, no volume of
        the removed UUID exists anywhere, no device-mapper node of it remains, and the device's children are the kept volumes."""
        volumes, logical = self.lvm_reading()
        members = [row for row in logical if row["vg_uuid"] == record["vgUUID"]]
        require(sorted(value["pv_uuid"] for value in volumes if value["vg_uuid"] == record["vgUUID"]) == record["pvUUIDs"]
                and [value["pv_name"] for value in volumes if value["vg_uuid"] == record["vgUUID"]] == [node]
                and sorted(row["lv_uuid"] for row in members) == record["kept"] and all(row["lv_uuid"] != record["lvUUID"] for row in logical)
                and (kept is None or all(row["lv_tags"] == kept[row["lv_uuid"]] for row in members)), reason)
        mapper = "/dev/mapper/" + record["vgName"].replace("-", "--") + "-" + record["lvName"].replace("-", "--")
        observed = self.worker.command(list(DEVICE_TREE))
        require(isinstance(observed, dict) and isinstance(observed.get("blockdevices"), list), reason)
        disks = [disk for disk in observed["blockdevices"] if isinstance(disk, dict) and disk.get("path") == node]
        require(not os.path.lexists(mapper) and len(disks) == 1 and len(disks[0].get("children") or []) == len(record["kept"]), reason)

    def clear_auxiliary_lvs(self):
        """Remove each DB or WAL volume classify_auxiliary proved, under its device's exclusive claim: the intent, an unchanged re-read
        of its volume group, `lvremove` selecting the volume by UUID (never by a name read earlier), then the proof after and the
        completion, whose OSD fsid joins the orphans; a replayed clear whose volume is gone settles the same way without a command."""
        for clear in self.worker.lv_clears:
            record = clear["record"]
            # A tagged volume of an OSD the map shows booted is that OSD's DB or WAL, even while its block volume is unlisted.
            require(not record["osdUUID"] or self.worker.booted is not None and record["osdUUID"] not in self.worker.booted, "osd-partial")
            with self.worker.creation_claim("osd-device", record["device"]):
                self.worker.markers.write(self.lv_clear_marker(record["device"]), record)
                volumes, logical = self.lvm_reading()
                require(self.lv_shape(record["vgUUID"], volumes, logical) == clear["shape"] and not volume_tool_running(), "osd-partial")
                try:
                    self.worker.command(["/usr/sbin/lvremove", "--yes", "--select", "lv_uuid=" + record["lvUUID"], record["vgName"]],
                                        timeout=OSD_CLEAR_SECONDS, json_result=False)
                except NativeFailure as error:
                    refused = Refusal("osd-clear-failed")
                    refused.native_error = error.native_error
                    raise refused from None
                self.prove_lv_cleared(record, clear["path"], "osd-clear-unproved", clear["kept"])
                self.complete_lv_clear(record)
        for settled in self.worker.lv_settled:
            with self.worker.creation_claim("osd-device", settled["record"]["device"]):
                self.prove_lv_cleared(settled["record"], settled["path"], "osd-clear-unproved")
                self.complete_lv_clear(settled["record"])

    def complete_lv_clear(self, record):
        self.worker.markers.write(self.lv_cleared_marker(record["device"]), record)
        if record["osdUUID"]:
            self.worker.osd_orphans.append(record["osdUUID"])

    def lv_clear_record(self, alias, device, cleared=False):
        """A retained LV clear intent, or with cleared its completion, naming the device by its stable alias, serial and size."""
        record = self.worker.markers.read(self.lv_cleared_marker(alias) if cleared else self.lv_clear_marker(alias))
        fields = {"version", "device", "serial", "sizeBytes", "pvUUIDs", "vgUUID", "vgName", "lvUUID", "lvName", "osdUUID", "kept"}
        require(record is None or isinstance(record, dict) and set(record) == fields
                and record["version"] == OSD_LV_CLEAR_VERSION and record["device"] == alias and record["serial"] == device["serial"]
                and record["sizeBytes"] == device["sizeBytes"] and isinstance(record["osdUUID"], str)
                and (record["osdUUID"] == "" or OSD_UUID.fullmatch(record["osdUUID"]) is not None), "osd-partial")
        return record

    @staticmethod
    def lv_clear_marker(alias):
        return journal_key("osd-device", "lv-clear", hashlib.sha256(alias.encode()).hexdigest())

    @staticmethod
    def lv_cleared_marker(alias):
        return journal_key("osd-device", "lv-cleared", hashlib.sha256(alias.encode()).hexdigest())

    def volume_fsids(self):
        """Every OSD fsid a volume on this host names, by its ceph.osd_fsid tag or its block volume name."""
        found = set()
        for row in self.logical_volumes():
            for tag in str(row.get("lv_tags", "")).split(","):
                key, unused, value = tag.strip().partition("=")
                if key == "ceph.osd_fsid" and OSD_UUID.fullmatch(value):
                    found.add(value)
            name = os.path.basename(str(row.get("lv_path", "")))
            if CEPH_VOLUME_BLOCK.fullmatch(name):
                found.add(name[len("osd-block-"):])
        return sorted(found)
