"""Report only the read-only placement privilege proof to the runner."""

from __future__ import annotations

from ansible.plugins.action import ActionBase
from ansible_collections.bootwright.core.plugins.module_utils import adapter_protocol
from ansible_collections.bootwright.core.plugins.module_utils.controller_channel import emit


def completion(arguments):
    """The evidence of an observed root user id, or a refusal of anything else."""
    uid = arguments.get("uid")
    if set(arguments) != {"phase", "outcome", "uid"} or isinstance(uid, bool) or not isinstance(uid, int) or uid != 0:
        raise ValueError("privilege proof")
    if arguments["outcome"] != "unchanged":
        raise ValueError("privilege proof")
    return {"uid": uid}, None


CAPABILITY = adapter_protocol.Capability(
    "machine-privilege",
    "The privilege proof could not report its result",
    completion,
    phases=adapter_protocol.PROVING_PHASES,
)


class ActionModule(ActionBase):
    TRANSFERS_FILES = False
    _supports_check_mode = False
    _supports_async = False

    def run(self, tmp=None, task_vars=None):
        result = super().run(tmp, task_vars)
        result.update(changed=False, _ansible_no_log=True)
        arguments = self._task.args
        if arguments.get("phase") == "loaded" and set(arguments) != {"phase"}:
            return dict(result, failed=True, msg=CAPABILITY.unpublished)
        return dict(result, **adapter_protocol.publish(arguments, CAPABILITY, emit))
