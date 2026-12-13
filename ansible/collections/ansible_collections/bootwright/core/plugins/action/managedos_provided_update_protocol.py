"""Publish a provided operating system update's bounded evidence."""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit
from ansible_collections.bootwright.core.plugins.module_utils.managedos_provided_update import REFUSALS, STATES
from ansible_collections.bootwright.core.plugins.module_utils.managedos_update_worker import MAJOR, RELEASE, of_major, reaches
from ansible_collections.bootwright.core.plugins.module_utils.provided_ledger import valid_projection

VERSION = "provided-os-update-evidence-v1"


def realized(release, answer):
    """Under toLatest the evidence names the minor the host runs and, once recorded, the target; no release lock."""
    found, target = answer.get("release"), answer.get("target")
    if not isinstance(found, str) or len(found) > 64 or not of_major(found, release) or "pinnedRelease" in answer:
        raise ValueError("provided update release")
    if (target is not None) != (answer.get("state") not in ("absent", "pending")):
        raise ValueError("provided update target")
    if target is not None and not (isinstance(target, str) and len(target) <= 64 and of_major(target, release)
                                   and reaches(found, release, target)):
        raise ValueError("provided update target")
    return found, target


def completion(arguments):
    release = arguments.get("release")
    answer = arguments.get("answer")
    latest = arguments.get("policy") == "toLatest"
    if not isinstance(release, str) or len(release) > 64 or not (MAJOR if latest else RELEASE).fullmatch(release):
        raise ValueError("provided update release")
    if not isinstance(answer, dict) or answer.get("ok") is not True or answer.get("state") not in STATES:
        raise ValueError("provided update answer")
    state, packages, rebooted = answer["state"], answer.get("packages"), answer.get("rebooted")
    if arguments.get("released") is True:
        if state not in ("released", "held", "absent") or packages != 0 or rebooted is not False or not valid_projection(answer.get("settings")):
            raise ValueError("provided update release")
        return {"version": VERSION, "request": adapter_protocol.request_digest(arguments.get("digest")), "state": state, "release": release,
                "packages": 0, "rebooted": False, "postcondition": True, "settings": answer["settings"]}, None
    if state in ("released", "held"):
        raise ValueError("provided update answer")
    recorded = answer.get("recorded")
    if (type(packages) is not int or not 0 <= packages <= 2147483647  # pylint: disable=unidiomatic-typecheck
            or type(rebooted) is not bool or type(recorded) is not bool):  # pylint: disable=unidiomatic-typecheck
        raise ValueError("provided update evidence")
    if (rebooted != (state == "complete" and packages > 0)
            or (state in ("absent", "pending") and packages != 0) or (state == "upgraded" and packages == 0)):
        raise ValueError("provided update postcondition")
    if arguments.get("observed") is not True and state != "complete":
        return None, "the provided host update did not prove completion"
    evidence = {"version": VERSION, "request": adapter_protocol.request_digest(arguments.get("digest")),
                "state": state, "release": release, "packages": packages, "rebooted": rebooted,
                "postcondition": state == "complete", "recorded": recorded}
    if latest:
        evidence["release"], target = realized(release, answer)
        if target is not None:
            evidence["target"] = target
    elif "pinnedRelease" in answer:
        if state == "absent" or answer["pinnedRelease"] != release:
            raise ValueError("provided update release lock evidence")
        evidence["pinnedRelease"] = release
    return evidence, None


CAPABILITY = adapter_protocol.Capability(
    "provided-update",
    "the provided host update result could not be published",
    completion,
    phases=adapter_protocol.REFUSING_PHASES,
    refusals=REFUSALS,
    detail=True,
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
