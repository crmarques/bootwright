"""Emit the machine power protocol on the runner's result channel.

This runs on the controller, never the host that reaches the management
controller, because the inherited result descriptor belongs to the invoking
Bootwright process. A power request is not evidence: the state published here
is the state the controller reported once the operation settled.
"""

from __future__ import annotations

import re

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import (
    emit,
)

# The refusals a power run names to its runner before it fails, each one the
# runner reports as its caller's own diagnostic (internal/machine/power).
REFUSALS = ("controller-host", "hardware-mismatch", "identity-unproved", "identity-mismatch", "controller-media-held", "adapter-transport")
REPORTED = {"On": "on", "Off": "off", "": ""}
READINGS = {"On": "on", "Off": "off"}
VERBS = {"start": "on", "stop": "off", "restart": "on", "eject-media": None, "restart-bmc": None}
EJECT = "eject-media"
RESTART_BMC = "restart-bmc"
# A machine port reads its device as none, own, foreign or unknown; evidence
# says only whether it presents anything, never whose image it is.
MEDIA = {"none": "none", "own": "present", "foreign": "present", "unknown": "unknown"}


def state(value):
    """Translate one reported Redfish state, refusing anything else."""
    if value not in REPORTED:
        raise ValueError("power state")
    return REPORTED[value]


def media(value):
    """Translate one machine port media state, refusing anything else."""
    if value not in MEDIA:
        raise ValueError("media state")
    return MEDIA[value]


def evidence_for(arguments):
    verb = arguments.get("verb")
    if verb not in VERBS:
        raise ValueError("verb")
    machine = str(arguments.get("machine") or "")
    if not machine:
        raise ValueError("machine")
    power, previous = state(arguments.get("power")), state(arguments.get("previous"))
    evidence = {
        "changed": bool(arguments.get("changed")),
        "machine": machine,
        "postcondition": power == VERBS[verb],
        "power": power,
        "previous": previous,
        "request": adapter_protocol.request_digest(arguments.get("digest")),
    }
    if verb == EJECT:
        evidence["media"] = media(arguments.get("media"))
        evidence["previousMedia"] = media(arguments.get("previous_media"))
        evidence["postcondition"] = power in ("on", "off") and evidence["media"] == "none"
    elif arguments.get("media") is not None or arguments.get("previous_media") is not None:
        raise ValueError("media state")
    if verb == RESTART_BMC:
        evidence["postcondition"] = power in ("on", "off") and power == previous and evidence["changed"]
    return evidence


def observed(result, read_media):
    """One controller's answer, or unknown when it did not give one.

    A controller that refused, timed out or answered with something this build
    cannot name leaves its own machine unknown, so one silent controller never
    denies the answers every other controller in the same run already gave.

    The reported state is what decides that. A reading suppresses its own task
    failure to keep polling the rest, and ansible-core rewrites `failed` to
    false when it does, so a refusal arrives here as a result carrying no
    usable state rather than as a flagged failure. The flags are still read,
    because a result that does carry one is not an answer either.
    """
    if not isinstance(result, dict):
        raise ValueError("reading")
    if result.get("failed") or result.get("unreachable"):
        return "unknown"
    if read_media:
        value = result.get("media_state")
        return MEDIA.get(value, "unknown") if isinstance(value, str) else "unknown"
    return READINGS.get(result.get("power"), "unknown")


def reading_evidence_for(arguments):
    """Turn one loop of controller reads into evidence, in survey order."""
    readings = arguments.get("readings")
    if not isinstance(readings, list) or not readings:
        raise ValueError("readings")
    read_media = arguments.get("read_media", False)
    if not isinstance(read_media, bool):
        raise ValueError("reading type")
    field = "media" if read_media else "power"
    machines = []
    for result in readings:
        state = observed(result, read_media)
        target = result.get("item")
        if not isinstance(target, dict):
            raise ValueError("reading target")
        machine = str(target.get("object") or "")
        if not machine:
            raise ValueError("machine")
        entry = {"machine": machine, field: state}
        if read_media:
            entry["power"] = observed(result, False)
            digest = result.get("media_digest")
            if state == "present" and isinstance(digest, str) and re.fullmatch("[0-9a-f]{64}", digest):
                entry["mediaDigest"] = digest
        machines.append(entry)
    return {"machines": machines, "request": adapter_protocol.request_digest(arguments.get("digest"))}


def completion(arguments):
    """The evidence one completion publishes, or what it names when unmet.

    A reading publishes whatever each controller answered. A power verb
    publishes only the state it asked for, observed or not, because a request
    is not evidence.
    """
    if "hardware_checks" in arguments:
        return {
            "request": adapter_protocol.request_digest(arguments.get("digest")),
            "machine": arguments.get("machine"),
            "checks": arguments["hardware_checks"],
        }, None
    if "readings" in arguments:
        return reading_evidence_for(arguments), None
    evidence = evidence_for(arguments)
    if evidence["postcondition"]:
        return evidence, None
    if arguments.get("verb") == EJECT:
        return evidence, "the management controller did not prove the virtual-media device presents nothing"
    if arguments.get("verb") == RESTART_BMC:
        return evidence, "the management controller was not proved restarted with the host's power unchanged"
    return evidence, "the machine did not reach the power state this operation asked for"


CAPABILITY = adapter_protocol.Capability(
    "power",
    "the machine power result could not be published",
    completion,
    phases=adapter_protocol.REFUSING_PHASES,
    refusals=REFUSALS,
    transport_refusals=("adapter-transport",),
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
