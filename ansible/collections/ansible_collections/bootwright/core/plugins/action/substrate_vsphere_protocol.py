"""Publish bounded vSphere machine evidence on the inherited result channel."""

from __future__ import annotations

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit
from ansible_collections.bootwright.core.plugins.module_utils.vsphere_session import integer


def bounded(value, size):
    if not isinstance(value, str) or len(value) > size or any(ord(ch) < 32 for ch in value):
        raise ValueError("invalid evidence string")
    return value


def completion(args):
    raw = args["observation"]
    obs = {"request": adapter_protocol.request_digest(args["digest"])}
    for field in ("answered", "absent", "owned", "foreign", "postcondition", "retiring"):
        if not isinstance(raw[field], bool):
            raise ValueError("invalid evidence status")
        obs[field] = raw[field]
    for field in ("vcenterUUID", "instanceUUID", "moRef", "owner", "power"):
        obs[field] = bounded(raw[field], 256)
    obs["vmHome"] = bounded(raw["vmHome"], 4096)
    obs["stagingDatastoreRef"] = bounded(raw["stagingDatastoreRef"], 128)
    if not isinstance(raw["disks"], list) or len(raw["disks"]) > 60:
        raise ValueError("invalid disk evidence")
    obs["disks"] = []
    for d in raw["disks"]:
        if not integer(d["key"]) or not 0 < d["key"] <= (1 << 31) - 1:
            raise ValueError("invalid disk key")
        obs["disks"].append(dict(name=bounded(d["name"], 253), key=d["key"], backing=bounded(d["backing"], 4096),
                                 uuid=bounded(d["uuid"], 128), datastore=bounded(d["datastore"], 128)))
    if raw.get("biosUUID"):
        obs["biosUUID"] = bounded(raw["biosUUID"], 36)
    if raw.get("sourcePin"):
        obs["sourcePin"] = bounded(raw["sourcePin"], 256)
    if raw.get("rootReset"):
        obs["rootReset"] = bounded(raw["rootReset"], 300)
    if raw.get("inFlight") is True:
        obs["inFlight"] = True
    if raw.get("refusal"):
        obs["refusal"] = bounded(raw["refusal"], 256)
    if adapter_protocol.publishes(obs, args.get("observed")):
        return obs, None
    return obs, "the vSphere Machine did not reach its postcondition"


REFERENCES = {"datacenter": r"datacenter-[0-9]+", "folder": r"group-v[0-9]+", "source": r"vm-[0-9]+|create"}


def preparation(args):
    """The creation intent an apply records before its first vCenter effect, exactly as the engine reads it."""
    raw = args["intent"]
    if not isinstance(raw, dict) or set(raw) != {"block", "datacenter", "eventSince", "folder", "name", "owner", "source", "vcenterUUID"}:
        raise ValueError("intent")
    intent = {field: bounded(raw[field], 256) for field in ("block", "name", "owner", "vcenterUUID")}
    for field, pattern in REFERENCES.items():
        if not isinstance(raw[field], str) or not re.fullmatch(pattern, raw[field]):
            raise ValueError("intent reference")
        intent[field] = raw[field]
    since = raw["eventSince"]
    if (not isinstance(since, dict) or set(since) != {"key", "time"} or not integer(since["key"]) or not 0 <= since["key"] < 2**63
            or not isinstance(since["time"], str) or not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", since["time"])):
        raise ValueError("intent position")
    intent["eventSince"] = {"key": since["key"], "time": since["time"]}
    return intent


CAPABILITY = adapter_protocol.Capability(
    "vSphere Machine", "the vSphere Machine result could not be published", completion,
    phases=adapter_protocol.PREPARING_PHASES, refusals=("adapter-transport", "in-flight", "creation-unrecorded", "history-unread"),
    transport_refusals=("adapter-transport",), preparation=preparation,
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp, task_vars
        return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
