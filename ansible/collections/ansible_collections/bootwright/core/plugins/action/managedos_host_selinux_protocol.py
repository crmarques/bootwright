"""Publish a managed SELinux preparation's bounded evidence."""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit
from ansible_collections.bootwright.core.plugins.module_utils.managedos_host_selinux import KERNEL_ARGUMENT, MODES, POLICY, REFUSALS, RUNTIMES

VERSION = "host-selinux-evidence-v1"
PUBLISHED = ("absent", "partial", "complete", "unknown")
PRIOR = frozenset(("mode", "policy", "runtime", "kernelArguments"))


def prior_state(value):
    """The host's SELinux state before the first change, as a completed apply reports it; destroy names it."""
    if not isinstance(value, dict) or set(value) != PRIOR or value["mode"] not in MODES + (None,) or value["runtime"] not in RUNTIMES:
        raise ValueError("managed SELinux prior state")
    if value["policy"] is not None and not (isinstance(value["policy"], str) and POLICY.fullmatch(value["policy"])):
        raise ValueError("managed SELinux prior state")
    arguments = value["kernelArguments"]
    if not isinstance(arguments, list) or len(arguments) > 4 or not all(isinstance(item, str) and KERNEL_ARGUMENT.fullmatch(item) for item in arguments):
        raise ValueError("managed SELinux prior state")
    return {"mode": value["mode"], "policy": value["policy"], "runtime": value["runtime"], "kernelArguments": sorted(set(arguments))}


def completion(arguments):
    answer = arguments.get("answer")
    if not isinstance(answer, dict) or answer.get("ok") is not True or answer.get("state") not in PUBLISHED:
        raise ValueError("managed SELinux answer")
    state, changed, rebooted, postcondition = answer["state"], answer.get("changed"), answer.get("rebooted"), answer.get("postcondition")
    observed = arguments.get("observed") is True
    if any(type(value) is not bool for value in (changed, rebooted, postcondition)):  # pylint: disable=unidiomatic-typecheck
        raise ValueError("managed SELinux evidence")
    if postcondition != (state == "complete") or (changed or rebooted) and (state != "complete" or observed) or rebooted and not changed:
        raise ValueError("managed SELinux postcondition")
    if not observed and not postcondition:
        return None, "the managed SELinux preparation did not prove completion"
    if ("prior" in answer) == observed:
        raise ValueError("managed SELinux prior state")
    evidence = {"version": VERSION, "request": adapter_protocol.request_digest(arguments.get("digest")),
                "state": state, "postcondition": postcondition, "changed": changed, "rebooted": rebooted}
    if not observed:
        evidence["prior"] = prior_state(answer["prior"])
    return evidence, None


CAPABILITY = adapter_protocol.Capability(
    "host-selinux",
    "the managed SELinux result could not be published",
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
