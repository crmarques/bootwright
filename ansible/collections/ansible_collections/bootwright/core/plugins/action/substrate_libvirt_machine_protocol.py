"""Emit the machine capability protocol on the runner's result channel.

This runs on the controller, never the provider host, because the inherited
result and authorization descriptors belong to the invoking Bootwright process.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.adapter_protocol import publishes, unreached
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)

POWER_STATES = ("", "On", "Off")
# The domain's own state, in libvirt's vocabulary. It is what a removal reads
# to prove the machine is not in use; the controller's power state is the
# second opinion for a host whose hypervisor will not answer, which `answered`
# reports, because an empty domain from a silent hypervisor proves nothing.
DOMAIN_STATES = ("", "running", "idle", "paused", "in shutdown", "shut off", "crashed", "pmsuspended")
MAX_DISKS = 32
# The one target form an attached disk is published under, since its target names it in diff: a short kernel-style name.
ATTACHED_TARGET = re.compile(r"[a-z]{1,8}[0-9a-z]{0,8}\Z")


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


def listener(observation):
    """Whether anything listens on the controller's socket, as observed.

    Evidence without it proves the socket neither held nor free, so an
    observation that does not report it is never published.
    """
    value = observation.get("listener")
    if not isinstance(value, bool):
        raise ValueError("listener")
    return value


def disks_of(observation):
    disks = observation.get("disks") or []
    if len(disks) > MAX_DISKS:
        raise ValueError("disk count")
    return [disk_evidence(entry) for entry in disks]


def attached_of(observation):
    """The disks the domain holds beyond the frozen ones, bounded like the frozen ones, each under a bounded target."""
    attached = observation.get("attached") or []
    if len(attached) > MAX_DISKS:
        raise ValueError("disk count")
    return [disk for disk in map(disk_evidence, attached) if ATTACHED_TARGET.fullmatch(disk.get("target", "")) and disk["name"] == disk["target"]]


def held_footprints(observation):
    return {key: True for key in ("controllerClaimHeld", "diskDirectoryHeld") if observation.get(key) is True}


def presence(observation, power, system, request_digest):
    if power not in POWER_STATES:
        raise ValueError("power state")
    evidence = {
        "absent": False,
        "answered": bool(observation.get("answered")),
        "controller": str(observation.get("controller", "")),
        "disks": disks_of(observation),
        "domain": str(observation.get("domain", "")),
        "listener": listener(observation),
        "owned": bool(observation.get("owned")),
        "postcondition": False,
        "power": str(power),
        "request": adapter_protocol.request_digest(request_digest),
        "state": state(observation.get("state")),
        "system": str(system or ""),
        "unit": str(observation.get("unit", "")),
    }
    evidence.update(held_footprints(observation))
    complete = (
        evidence["answered"] and bool(evidence["domain"]) and evidence["owned"] and evidence["unit"] == "active"
        and bool(evidence["controller"]) and bool(evidence["system"]) and bool(evidence["power"])
        and all(entry["present"] for entry in evidence["disks"]) and bool(evidence["disks"])
    )
    evidence["postcondition"] = complete
    if observation.get("definition") is not None:
        evidence["definition"] = observation["definition"]
    attached = attached_of(observation)
    if attached:
        evidence["attached"] = attached
    if observation.get("custodyDrift") is True:
        evidence["custodyDrift"] = True
        evidence["postcondition"] = False
    return evidence


def remaining(observation):
    """What an absence proof still sees, named so the refusal can say so.

    These are field names, never values, so naming them is safe in a message
    that `no_log` would otherwise censor along with the evidence.
    """
    names = list(held_footprints(observation))
    for name in ("domain", "unit", "controller", "listener"):
        if observation.get(name):
            names.append(name)
    if any(entry.get("present") for entry in observation.get("disks") or []):
        names.append("disks")
    return names


def unproved(evidence):
    """What a presence proof still lacks, named for the same reason."""
    names = []
    if not evidence["answered"]:
        names.append("answered")
    if not evidence["domain"]:
        names.append("domain")
    if not evidence["owned"]:
        names.append("ownership")
    if evidence.get("custodyDrift"):
        names.append("disk bindings")
    if evidence["unit"] != "active":
        names.append("unit")
    for name in ("controller", "system", "power"):
        if not evidence[name]:
            names.append(name)
    if not evidence["disks"] or not all(entry["present"] for entry in evidence["disks"]):
        names.append("disks")
    return names


def gone(evidence):
    """Whether the evidence proves every part of the machine gone.

    A silent hypervisor reports no domain too, so its absence is never proved
    by an empty field alone, and a socket something still listens on is not
    free to release.
    """
    return (
        evidence["answered"] is True
        and not any(evidence[name] for name in ("domain", "unit", "controller", "state", "power", "system"))
        and not any(entry["present"] for entry in evidence["disks"])
        and not held_footprints(evidence)
        and evidence["listener"] is False
    )


def absence(observation, power, system, request_digest):
    """Removal evidence carrying what was observed, proved only by gone()."""
    power, system = str(power or ""), str(system or "")
    if power not in POWER_STATES:
        raise ValueError("power state")
    evidence = {
        "absent": True,
        "answered": bool(observation.get("answered")),
        "controller": str(observation.get("controller", "")),
        "disks": disks_of(observation),
        "domain": str(observation.get("domain", "")),
        "listener": listener(observation),
        "owned": bool(observation.get("owned")),
        "postcondition": False,
        "power": power,
        "request": adapter_protocol.request_digest(request_digest),
        "state": state(observation.get("state")),
        "system": system,
        "unit": str(observation.get("unit", "")),
    }
    evidence.update(held_footprints(observation))
    evidence["postcondition"] = gone(evidence)
    return evidence


def completion(arguments):
    """The evidence one completion publishes, and what it names when unmet.

    A removal publishes the absence form. An observation publishes it exactly
    when everything is gone and the presence form otherwise, so what is still
    there reaches the engine; asking an observation for a removal's form is a
    malformed call.
    """
    request_digest = arguments.get("digest")
    observation = arguments.get("observation") or {}
    power, system = arguments.get("power"), arguments.get("system")
    if arguments.get("removed"):
        if arguments.get("observed"):
            raise ValueError("an observation proves no removal")
        evidence = absence(observation, power, system, request_digest)
        if not evidence["answered"]:
            return evidence, ["domain"], "the hypervisor, or systemd and podman for its controller, did not answer for"
        return evidence, remaining(observation), "still present"
    if arguments.get("observed"):
        evidence = absence(observation, power, system, request_digest)
        if evidence["postcondition"]:
            return evidence, [], "still present"
    evidence = presence(observation, power, system, request_digest)
    return evidence, unproved(evidence), "not proved"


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
