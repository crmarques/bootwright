"""Run the controller-local discovery procedure with live protocol progress."""

from __future__ import annotations

import json

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.action import managedos_disk_discovery_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical
from ansible_collections.bootwright.core.plugins.module_utils import disk_discovery_progress as progress
from ansible_collections.bootwright.core.plugins.module_utils.disk_discovery_runtime import execute, validate_arguments


def report(group, status):
    if group not in progress.GROUPS + progress.RETRIES or status not in adapter_protocol.GROUP_STATUSES:
        raise ValueError("discovery progress group")
    result = adapter_protocol.publish({"phase": "group", "group": group, "status": status}, protocol.CAPABILITY, protocol.emit)
    if result.get("failed"):
        raise ValueError("discovery progress channel")


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _requires_connection = False
    _supports_check_mode = True
    _supports_async = False

    def run(self, tmp=None, task_vars=None):
        result = super().run(tmp, task_vars)
        result.update(changed=False, _ansible_no_log=True)
        try:
            if self._task.check_mode and self._task.args.get("operation") != "observe":
                raise ValueError("check mode permits only disk discovery observation")
            validate_arguments(self._task.args)
            # Restore the module transport's JSON boundary: templated values
            # carry Ansible tags, but native exact-type checks need JSON types.
            arguments = json.loads(canonical(self._task.args))
            result.update(execute(arguments, report))
        except Exception:
            # No exception text, material path or native answer crosses the
            # action boundary. The enclosing role presents bounded causes.
            result.update(failed=True, discovery_failure="contract", discovery_phase="custody",
                          msg="disk discovery did not return a bounded result")
        return result
