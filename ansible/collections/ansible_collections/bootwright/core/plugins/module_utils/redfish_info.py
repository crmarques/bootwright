"""Endpoint diagnostics. No hardware proof, claim or disk eligibility decision."""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.plugins.module_utils import redfish_control, redfish_storage as storage

UNAVAILABLE = (redfish_control.ControllerError, storage.Unqualified)


def _label(value):
    if isinstance(value, str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9 ._()+,-]{0,79}", value):
        return value
    return "unknown"


def _drives(client, system, drives):
    doing = "reading"
    root = storage.link(system.get("Storage", system.get("Storages")))
    seen = set()
    complete = True
    for path in storage.collection(client, root, storage.MAX_STORAGE, doing):
        try:
            controller, _ = client._read(path, doing=doing)
            refs = storage.references(client, controller, storage.MAX_DRIVES, doing, "Drives")
        except UNAVAILABLE:
            complete = False
            continue
        for ref in refs:
            if ref in seen:
                complete = False
                continue
            if len(seen) >= storage.MAX_DRIVES:
                return "incomplete"
            seen.add(ref)
            try:
                drive, _ = client._read(ref, doing=doing)
            except UNAVAILABLE:
                complete = False
                continue
            status = storage.status_summary(drive)
            status["protocol"] = storage.enum_value(drive.get("Protocol"), storage.PROTOCOLS)
            status["media"] = storage.enum_value(drive.get("MediaType"), storage.MEDIA_TYPES)
            status["hotspareType"] = storage.hotspare_type(drive)
            status["identity"] = storage.identity_state(drive)
            drives.append(status)
    return "reported" if complete else "incomplete"


def report(client):
    system = client.system()
    media = "unknown"
    try:
        present, _ = client.media_state()
        if client.media_member():
            media = "present" if present else "none"
    except redfish_control.ControllerError:
        pass
    managers = [dict(storage.status_summary(body), manufacturer=_label(body.get("Manufacturer")),
                     model=_label(body.get("Model")), firmware=_label(body.get("FirmwareVersion")))
                for body in client.manager_reports()]
    drives = []
    try:
        coverage = _drives(client, system, drives)
    except UNAVAILABLE:
        coverage = "incomplete"
    power = storage._reported(system.get("PowerState"), ("On", "Off", "PoweringOn", "PoweringOff", "Paused"))
    return {"power": power.lower(), "media": media, "system": storage.status_summary(system),
            "managers": managers, "drives": drives, "storage": coverage}
