"""Run the controller-local cluster apply with live cephadm bootstrap progress."""

from __future__ import annotations

import json

from ansible.plugins.action.normal import ActionModule as ModuleAction
from ansible_collections.bootwright.core.plugins.action import ceph_cluster_protocol as protocol
from ansible_collections.bootwright.core.plugins.module_utils import (
    adapter_protocol, canonical_json, ceph_core, ceph_native, ceph_transport, native_diagnostics,
)
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit_progress


def report(token):
    adapter_protocol.publish({"phase": "group", "group": "cephadm", "status": "running", "detail": token}, protocol.CAPABILITY, emit_progress)


def apply(arguments):
    material = dict(arguments["material"])
    deadline = ceph_core.run_deadline(material.pop("deadline", None))
    # Only cluster apply takes this path. Other operations keep their own
    # selectors and the normal Ansible module path.
    transport = ceph_transport.Transport(arguments["request"], material, bootstrap_progress=report)
    return ceph_core.execute(arguments["request"], "apply", arguments["digest"], transport, arguments.get("outputs"), deadline=deadline)


class ActionModule(ModuleAction):
    def run(self, tmp=None, task_vars=None):
        # Preserve Ansible's module admission and privilege handling when the
        # task is not the synchronous controller-local execution Bootwright owns.
        if ((task_vars or {}).get("bootwright_ceph_live_bootstrap_progress") is not True
                or self._task.check_mode or self._task.async_val or self._task.become
                or self._connection.become is not None or self._connection.transport != "local"):
            return super().run(tmp, task_vars)
        arguments = self._task.args
        request = arguments.get("request")
        if arguments.get("operation") != "apply" or not isinstance(request, dict) or request.get("action") != "cluster":
            return super().run(tmp, task_vars)
        return cluster_apply(arguments)


def cluster_apply(arguments):
    result = {"changed": False, "_ansible_no_log": True}
    try:
        # Templated collections carry Ansible tags. Give native admission the
        # same plain JSON types it receives through the module transport.
        normalized = json.loads(canonical_json.canonical(arguments))
        ceph_native.require({"request", "operation", "digest", "material"} <= set(normalized)
                            <= {"request", "operation", "digest", "material", "outputs"}, "request")
        result.update(apply(normalized))
    except Exception as error:
        reason, detail = ceph_core.refusal(error, ceph_core.CLUSTER_REASONS)
        result.update(failed=True, msg="Ceph operation refused", reason=reason)
        if detail:
            result["detail"] = detail
        native_error = getattr(error, "native_error", None)
        if native_diagnostics.valid(native_error):
            result["nativeError"] = native_error
    return result
