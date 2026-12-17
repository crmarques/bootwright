"""Emit the machine capability protocol on the runner's result channel.

This runs on the controller, never the provider host, because the inherited
result and authorization descriptors belong to the invoking Bootwright process.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils.substrate_libvirt import matches_domain
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.adapter_protocol import publishes, unreached
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)

DOMAIN_STATES = ("", "running", "idle", "paused", "in shutdown", "shut off", "crashed", "pmsuspended")
MAX_DISKS = 32
MAX_MEDIA = 64
CREATOR = re.compile(r"op-[0-9a-f]{32}\Z")


def state(value):
    """Accept one domain state, refusing a word libvirt does not use."""
    value = str(value or "")
    if value not in DOMAIN_STATES:
        raise ValueError("domain state")
    return value


def disk_evidence(entry):
    fields = {"name", "present", "sizeGiB"}
    media = {"bus", "target", "rotationRate"}
    if set(entry) not in (fields, fields | media):
        raise ValueError("disk evidence")
    if not isinstance(entry["sizeGiB"], int) or isinstance(entry["sizeGiB"], bool):
        raise ValueError("disk size")
    result = {"name": str(entry["name"]), "present": bool(entry["present"]), "sizeGiB": int(entry["sizeGiB"])}
    if set(entry) == fields | media:
        if not isinstance(entry["bus"], str) or not isinstance(entry["target"], str) or type(entry["rotationRate"]) is not int:
            raise ValueError("disk media")
        result.update({key: entry[key] for key in media})
    return result


def disks_of(observation):
    disks = observation.get("disks") or []
    if len(disks) > MAX_DISKS:
        raise ValueError("disk count")
    return [disk_evidence(entry) for entry in disks]


def completion(arguments):
    observation = arguments["observation"]
    request = arguments["request"]
    held = arguments["storage"]
    answered = observation["answered"] is True and observation["uuidHolder"] == ""
    gone = answered and not observation["domain"] and held is False and not any(disk["present"] for disk in disks_of(observation))
    owned = (answered and observation["owned"] is True and held is True and observation["domain"] == request["domain"]
             and observation["uuid"] == request["uuid"] and matches_domain(request, observation))
    verified = gone if arguments.get("removed") else owned
    if arguments.get("observed") and gone:
        verified = True
    evidence = {"absent": gone, "answered": answered, "owned": owned, "postcondition": verified,
                "domain": observation["domain"], "state": state(observation["state"]), "system": observation["uuid"],
                "request": adapter_protocol.request_digest(arguments["digest"]),
                "memoryMiB": observation.get("memoryMiB", 0), "diskGiB": observation.get("diskGiB", 0)}
    if "media" in arguments:
        # MACHINES-75: a retiring reading also reports what an interrupted removal left of an undefined domain.
        media = arguments["media"]
        if type(media) is not list or len(media) > MAX_MEDIA or any(type(name) is not str for name in media):
            raise ValueError("media evidence")
        evidence["media"], evidence["held"] = len(media), held is True
    marked = observation.get("markedCreator", "")
    if marked and answered and not owned:
        if not isinstance(marked, str) or not CREATOR.fullmatch(marked):
            raise ValueError("marked creator")
        evidence["markedCreator"] = marked
    return evidence, [] if verified else ["domain"], "not proved"


# ROOT_MARK is the mark a kept machine's blanked root disk carries: the staged destroy and the step whose removal blanked it.
ROOT_MARK = re.compile(r"op-[0-9a-f]{32}/[a-z0-9](?:[a-z0-9-]{0,251}[a-z0-9])?\Z")


def root_reset(arguments):
    """The evidence of a root disk's reset or its reading, and whether it is blank under this mark.

    Only the domain's identity and state, the root disk and the mark read beside
    it are published; a reset proves its postcondition only for this context's
    own domain, shut off, whose root disk carries this mark at its frozen size.
    """
    if arguments.get("removed") or arguments.get("power_only"):
        raise ValueError("a root reset is no removal and no power reading")
    expected, size = arguments.get("root_reset"), arguments.get("root_size")
    if not isinstance(expected, str) or not ROOT_MARK.fullmatch(expected) or type(size) is not int:
        raise ValueError("root reset mark")
    observed = arguments.get("observation") or {}
    mark = observed.get("mark", "")
    if not isinstance(mark, str) or (mark and not ROOT_MARK.fullmatch(mark)):
        raise ValueError("root reset mark")
    disks = disks_of(observed)
    if len(disks) != 1 or disks[0]["name"] != "root":
        raise ValueError("root disk")
    evidence = {
        "absent": observed.get("absent") is True, "answered": observed.get("answered") is True, "disks": disks,
        "domain": str(observed.get("domain", "")), "owned": observed.get("owned") is True, "postcondition": False,
        "request": adapter_protocol.request_digest(arguments.get("digest")), "rootReset": mark,
        "state": state(observed.get("state")), "system": str(observed.get("uuid", "")),
    }
    evidence["postcondition"] = (evidence["answered"] and evidence["owned"] and bool(evidence["domain"]) and evidence["state"] == "shut off"
                                 and mark == expected and disks[0]["present"] and disks[0]["sizeGiB"] == size)
    if publishes(evidence, arguments.get("observed")):
        return evidence, None
    return evidence, unreached("the root disk", "not proved blank under", ["rootReset"])


def concluded(arguments):
    """The evidence one completion publishes, or the refusal naming what is unmet."""
    if "root_reset" in arguments:
        return root_reset(arguments)
    if arguments.get("power_only"):
        if not arguments.get("observed") or arguments.get("removed"):
            raise ValueError("a power reading is read-only")
        observed = arguments["observation"]
        return {"absent": observed["absent"], "answered": observed["answered"], "domain": observed["domain"],
                "hostIdle": observed["hostIdle"] is True, "owned": observed["owned"], "state": state(observed["state"]), "system": observed["uuid"],
                "request": adapter_protocol.request_digest(arguments["digest"])}, None
    evidence, unmet, verb = completion(arguments)
    if publishes(evidence, arguments.get("observed")):
        return evidence, None
    return evidence, unreached("the machine", verb, unmet)


CAPABILITY = adapter_protocol.Capability(
    "machine",
    "the machine capability result could not be published",
    concluded,
    phases=adapter_protocol.REFUSING_PHASES,
    refusals=("content-unpublished", "machine-not-shut-off", "machine-shutdown-unproved"),
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        arguments = dict(self._task.args)
        if arguments.get("phase") == "refused" and arguments.get("reason") not in CAPABILITY.refusals:
            return {"failed": True, "msg": "unsupported machine protocol phase"}
        return adapter_protocol.publish(arguments, CAPABILITY, emit)
