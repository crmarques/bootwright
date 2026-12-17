"""Run a local, GET-only Redfish diagnostic through the trusted client."""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_fault, adapter_protocol, redfish_control, redfish_info
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit


def completion(args):
    digest = adapter_protocol.request_digest(args["digest"])
    if args["verification"] not in ("full", "certificate") or not args["endpoint"].startswith("https://"):
        raise ValueError("verified endpoint required")
    client = redfish_control.Client(args["endpoint"], args["user"], args["password"],
                                    True, args.get("ca_data", ""), args["verification"])
    return {"request": digest, "report": redfish_info.report(client)}, None


CAPABILITY = adapter_protocol.Capability(
    "machine-bmc-info", "could not read BMC status", completion, phases=adapter_protocol.REFUSING_PHASES,
    refusals=("adapter-transport",), transport_refusals=("adapter-transport",),
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False

    def run(self, tmp=None, task_vars=None):
        del tmp
        try:
            return adapter_protocol.publish(self._task.args, CAPABILITY, emit)
        except redfish_control.ControllerError as failure:
            detail = adapter_fault.detail(failure.fault)
            if detail:
                refusal = {"phase": "refused", "reason": "adapter-transport", "detail": detail}
                return adapter_protocol.publish(refusal, CAPABILITY, emit)
            return {"failed": True, "msg": "could not read BMC status"}
