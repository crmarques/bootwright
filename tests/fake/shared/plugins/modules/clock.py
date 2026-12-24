#!/usr/bin/python3
"""The file of one fake clock on its machine."""
import json
import uuid

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.fake.plugins.module_utils.machine import order


def main():
    module = AnsibleModule({
        "host": {"type": "dict", "required": True},
        "path": {"type": "str", "required": True},
        "state": {"type": "str", "choices": ["present", "absent"], "default": "present"},
        "wanted": {"type": "dict"},
        "owner": {"type": "str"},
        "creator": {"type": "str"},
    })
    host, path, wanted = (module.params[name] for name in ("host", "path", "wanted"))
    if module.params["state"] == "absent":
        module.exit_json(changed=order(host, "remove", path) is not None)
    seen = order(host, "read", path) or {}
    changed = {**seen, **wanted} != seen
    if changed:
        new = {"uuid": str(uuid.uuid4()), "owner": module.params["owner"], "creator": module.params["creator"]}
        seen = {**new, **seen, **wanted}
        order(host, "write", path, json.dumps(seen))
    module.exit_json(changed=changed, seen=seen)


if __name__ == "__main__":
    main()
