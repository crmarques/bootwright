"""Publish the host firewall's bounded lifecycle evidence."""
from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol, managedos_firewall_packages, managedos_firewall_worker as worker
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit
from ansible_collections.bootwright.core.plugins.module_utils.provided_ledger import valid_projection

VERSION = "os-host-firewall-evidence-v1"


def proves(services, removed):
    """Whether every service ends as the operation promised: absent and held by no zone for a removal, else owned, covered and held."""
    if removed:
        return all(entry["state"] == "absent" and not entry["memberships"] for entry in services)
    return all(entry["state"] == "owned" and entry["covered"] and entry["memberships"] for entry in services)


def completion(arguments):
    services = arguments.get("services")
    if not worker.valid_evidence(services):
        raise ValueError("host firewall services")
    removed = bool(arguments.get("removed"))
    ready = arguments.get("ready", True)
    if type(ready) is not bool:  # pylint: disable=unidiomatic-typecheck
        raise ValueError("host firewall readiness")
    evidence = {"ready": ready, "absent": removed, "postcondition": (ready or removed) and proves(services, removed),
                "request": adapter_protocol.request_digest(arguments.get("digest")),
                "services": [dict(entry, memberships=[dict(item) for item in entry["memberships"]]) for entry in services],
                "version": VERSION}
    restricted(arguments, evidence, removed)
    ssh = arguments.get("ssh_policy", "")
    if ssh:
        if ssh not in worker.SSH_STATES:
            raise ValueError("host firewall SSH policy")
        evidence["sshPolicy"] = ssh
        evidence["postcondition"] = evidence["postcondition"] and ssh == ("absent" if removed else "ready")
    ledgered(arguments, evidence, removed)
    if "packages" in arguments:
        packages = arguments["packages"]
        if removed or not managedos_firewall_packages.valid_readings(packages):
            raise ValueError("host firewall package proof")
        evidence["packages"] = packages
        evidence["postcondition"] = evidence["postcondition"] and len(packages) == len(managedos_firewall_packages.PACKAGES)
    if adapter_protocol.publishes(evidence, arguments.get("observed")):
        return evidence, None
    return evidence, adapter_protocol.unreached("the host firewall", "not proved", ["services"])


def restricted(arguments, evidence, removed):
    """Each listener source restriction's state; the postcondition needs every one ready, or absent for a removal."""
    restrictions = arguments.get("restrictions") or []
    if not worker.valid_restriction_evidence(restrictions):
        raise ValueError("host firewall restrictions")
    if restrictions:
        evidence["restrictions"] = [dict(entry) for entry in restrictions]
        wanted = "absent" if removed else "ready"
        evidence["postcondition"] = evidence["postcondition"] and all(entry["state"] == wanted for entry in restrictions)


def ledgered(arguments, evidence, removed):
    """A daemon preparation's provided-host record: whether an apply holds one, or the state and settings a release read."""
    if "recorded" in arguments:
        if type(arguments["recorded"]) is not bool or removed:  # pylint: disable=unidiomatic-typecheck
            raise ValueError("host firewall record")
        evidence["recorded"] = arguments["recorded"]
    if "ledger" in arguments:
        if not removed or arguments["ledger"] not in ("released", "held", "absent") or not valid_projection(arguments.get("settings")):
            raise ValueError("host firewall record release")
        evidence["ledger"], evidence["settings"] = arguments["ledger"], arguments["settings"]


# The refusals this publication names to its runner before the run fails, each
# one the runner reports as the publication's own diagnostic
# (internal/managedos/installation): a service file another owner holds, a
# network without an interface, a firewalld that is not running and a change
# firewalld did not accept. A detail names the service, never a value.
# A daemon preparation's provided-host record names its own three: another
# apply's record, its held lock and an unreadable record.
REFUSALS = ("host-firewall-foreign", "host-firewall-no-interface", "host-firewall-inactive", "host-firewall-failed",
            "firewall-record-foreign", "firewall-record-busy", "firewall-record-unknown")

CAPABILITY = adapter_protocol.Capability(
    "host-firewall",
    "the host firewall result could not be published",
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
