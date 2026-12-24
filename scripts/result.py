"""The action plugin `bootwright.core.result`: a playbook writes its records with it.

It is here because `check-protocol` needs it. With the runner of the core it
moves to the core collection, `plugins/action/result.py`.
"""
import json
import os

from ansible.plugins.action import ActionBase


class ActionModule(ActionBase):
    def run(self, tmp=None, task_vars=None):
        """Write one record. After `loaded` and `prepared` the core has to answer first (PROTOCOL-16)."""
        result, record, reply = super().run(tmp, task_vars), dict(self._task.args), b""
        waits = record["phase"] in ("loaded", "prepared")
        if waits:
            record["ack"] = os.urandom(8).hex()
        os.write(int(os.environ["BW_RESULT"]), (json.dumps(record) + "\n").encode())
        while waits and not reply.endswith(b"\n") and (more := os.read(int(os.environ["BW_REPLY"]), 64)):
            reply += more
        result["failed"] = waits and reply != f"proceed {record['ack']}\n".encode()
        return result
