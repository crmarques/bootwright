"""Publish the core Ceph capability on the shared bounded result channel."""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol, ceph_core, ceph_evidence, ceph_native
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit


def completion(arguments):
    observed = arguments.get("observed", False)
    removed = arguments.get("removed", False)
    if type(observed) is not bool or type(removed) is not bool:
        raise ValueError("operation")
    value = arguments.get("evidence")
    if isinstance(value, dict) and value.get("version") == ceph_evidence.MANAGERS_EVIDENCE:
        result = ceph_evidence.managers_evidence(value, arguments.get("digest"))
        if observed != removed and (observed or result["stopped"]):
            return result, None
        return result, "the Ceph operation has not proved its postcondition"
    if isinstance(value, dict) and value.get("version") == ceph_evidence.TIEBREAKER_EVIDENCE:
        result = ceph_evidence.tiebreaker_evidence(value, arguments.get("digest"))
        if observed or removed and result["removed"]:
            return result, None
        return result, "the Ceph operation has not proved its postcondition"
    if isinstance(value, dict) and value.get("version") == ceph_evidence.GATEWAY_UPDATE_EVIDENCE:
        result = ceph_evidence.gateway_update_evidence(value, arguments.get("digest"))
        if not removed and (observed or result["state"] == "completed"):
            return result, None
        return result, "the Ceph operation has not proved its postcondition"
    if isinstance(value, dict) and value.get("version") == ceph_evidence.SIGNON_SUSPENSION_EVIDENCE:
        return ceph_evidence.suspension_evidence(value, arguments.get("digest")), None
    if isinstance(value, dict) and value.get("version") == ceph_core.HOST_READING:
        result = ceph_core.host_reading(value, arguments.get("digest"))
        if observed and not removed:
            return result, None
        return result, "the Ceph operation has not proved its postcondition"
    result = ceph_evidence.evidence(value, arguments.get("digest"))
    if observed or result["removed" if removed else "ready"]:
        return result, None
    return result, "the Ceph operation has not proved its postcondition"


def projection_reading(arguments):
    """Only cluster observations can publish a separate live projection."""
    if arguments.get("observed") is not True or arguments.get("removed") is not False:
        raise ValueError("projection operation")
    evidence = arguments.get("evidence")
    if not isinstance(evidence, dict) or evidence.get("action") != "cluster" or evidence.get("owned") is not True:
        raise ValueError("projection scope")
    return arguments["projection"]


def pending(arguments):
    """Each check that kept a read-only observation from ready, and each scoped health check a cluster's unrecorded observation
    passed, as a warning; a mutation reaches ready or refuses, so it reports none."""
    entries = arguments.get("pending")
    if arguments.get("observed") is not True or arguments.get("removed") or not isinstance(entries, list):
        return []
    return [warning(entry) for entry in entries if ceph_core.blocking_entry(entry)]


def warning(entry):
    note = ceph_native.HEALTH_NOTE.fullmatch(entry)
    if note is None:
        return {"code": "ceph.unready", "message": "not ready: " + entry}
    return {"code": "ceph.unhealthy", "message": "health: " + note[1] + " names " + ("pool " if note[2] == "pool" else "filesystem ") + note[3]}


REFUSALS = tuple(dict.fromkeys(ceph_core.HOST_REASONS + ceph_core.CLUSTER_REASONS))
CAPABILITY = adapter_protocol.Capability(
    "Ceph core", "the Ceph capability result could not be published", completion,
    phases=adapter_protocol.REFUSING_PHASES, refusals=REFUSALS, detail=True, native_error=True, warnings=pending, projection=projection_reading,
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp, task_vars
        return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
