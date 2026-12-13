"""Run the vSphere Machine adapter inside the locked controller runtime."""

from __future__ import annotations

import json

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_fault
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_machine as machine
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_root_reset as root_reset
from ansible_collections.bootwright.core.plugins.module_utils import vsphere_session as api
from ansible_collections.bootwright.core.plugins.module_utils.vsphere_session import connect

BLOCKS = ("apply", "observe", "destroy", "intent", "root_reset")
READS = ("provider", "observe", "intent", "pre_boot", "state_read", "seed_read")
# The refusals a block names to its protocol, so the engine reports their own exit.
NAMED = ("in-flight", "creation-unrecorded", "history-unread")


def execute(operation, args, check_mode):
    api.require(not check_mode or operation in READS, "the vCenter mutation cannot run in check mode")
    if operation == "provider":
        req, files = args["request"], args["material"]
        with connect(req["server"], files["controllerUser"], files["controllerPassword"],
                     files.get("controllerCA"), req["tlsVerify"]) as session:
            for placement in req["placements"]:
                api.placement(session, placement)
            observation = dict(machine.evidence(), answered=True, postcondition=True, vcenterUUID=session.uuid)
            return {"changed": False, "observation": observation}
    if operation in BLOCKS:
        req = args["request"]
        materials = args.get("values", {}) | args["material"]
        owner = machine.validate_request(req, materials)
        with connect(req["server"], materials["controllerUser"], materials["controllerPassword"],
                     materials.get("controllerCA"), req["tlsVerify"]) as session:
            if operation == "intent":
                return {"changed": False, "intent": machine.intent(session, req, owner, json.loads(materials.get("pinned", "{}")))}
            if operation == "root_reset" or materials.get("rootReset"):
                # A staged destroy's reading of a kept Machine's root VMDK is
                # its observation under the mark; only root_reset writes.
                api.require(operation in ("observe", "root_reset") and materials.get("rootReset"), "invalid root reset operation")
                session.bind(req["budgets"])
                if operation == "observe":
                    return {"changed": False, "observation": root_reset.read(session, req, materials)}
                changed, observed = root_reset.reset(session, req, materials)
                return {"changed": changed, "observation": observed}
            changed, observed = machine.block(session, operation, req, materials)
            return {"changed": changed, "observation": observed}
    port = args["port"]
    with connect(port["endpoint"], port["user"], port["password"], port.get("ca"), port["verify"]) as session:
        return dict(machine.port(session, operation, port), changed=False)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp, task_vars
        args = dict(self._task.args)
        operation = args.get("operation")
        try:
            api.require(operation in (*BLOCKS, *READS, "boot_disk", "boot_media", "media_insert", "media_eject", "power", "seed_insert", "seed_eject"),
                        "unsupported vSphere operation")
            result = execute(operation, args, self._task.check_mode)
        except Exception as error:
            # SOAP faults can carry guestinfo, paths and private URLs. Only
            # locally constructed diagnoses cross the action boundary.
            code = getattr(error, "code", "")
            proved = getattr(error, "observation", None)
            if operation == "observe" and code not in NAMED:
                result = {"changed": False, "observation": proved or dict(machine.evidence(), foreign=code == "identity-mismatch")}
            elif isinstance(error, api.Refused):
                result = {"failed": True, "msg": str(error), "refusal": error.code}
                if proved is not None:
                    result.update(observation=proved, changed=getattr(error, "changed", False))
            else:
                reason = {
                    "NoPermission": "the vCenter principal lacks a privilege on the selected inventory objects",
                    "InvalidLogin": "vCenter refused the provisioning credential",
                    "SSLCertVerificationError": "vCenter TLS certificate verification failed",
                    "AlreadyExists": "the selected inventory or datastore name is already occupied",
                    "FileAlreadyExists": "the selected datastore path is already occupied",
                    "InvalidPowerState": "the VM power state changed during the operation",
                    "ConcurrentAccess": "the VM configuration changed concurrently; observe before retry",
                }.get(type(error).__name__, "vCenter did not prove this operation; check verified access, inventory, privileges and task state")
                result = {"failed": True, "msg": reason}
            if operation in ("apply", "destroy", "intent", "root_reset"):
                fault = error.fault if isinstance(error, api.Refused) else adapter_fault.classify(error)
                if fault:
                    result["transport_detail"] = adapter_fault.detail(fault)
        return dict(result, _ansible_no_log=True)
