#!/usr/bin/python
"""Run or observe the release-bound package update on one provided RHEL host."""

from __future__ import annotations

DOCUMENTATION = r"""
module: managedos_provided_update
short_description: Update a provided RHEL host within one minor release or to the newest minor of its major
version_added: "0.1.0"
description:
  - Applies or reads the root-owned receipt for one provided host update.
  - Completes a changed transaction only after the host boot ID has changed.
  - Records the release lock and the hosted-DVD release policy in the block's provided-host record before the first change.
  - Under C(toLatest) removes a release policy that a released earlier Bootwright apply left, and refuses any other.
  - Release marks the block's record released for a destroy and reports its prior values without changing any setting.
options:
  operation:
    description: The receipt operation.
    type: str
    required: true
    choices:
      - apply
      - complete
      - observe
      - release
      - inspect
  owner:
    description: The SHA-256 identity of the original apply.
    type: str
    required: true
  request:
    description: The SHA-256 digest of the frozen request.
    type: str
    required: true
  release:
    description:
      - The required major and minor RHEL release, or with C(toLatest) the major alone.
    type: str
    required: true
  policy:
    description:
      - The update policy. C(toRelease) also admits a host on an earlier minor of the same major
        and moves it to the release.
      - C(toLatest) admits a host on any minor of the major, moves it to the newest release of that
        major its repositories offer, and records that target before the transaction. A Subscription
        Manager C(pin) then clears the sticky release; without it a held release refuses.
    type: str
    required: true
    choices:
      - withinRelease
      - toRelease
      - toLatest
  repositories:
    description:
      - Exact DNF repository IDs to use exclusively for this transaction.
      - With none selected, uses the host's enabled repositories.
    type: list
    elements: str
    default: []
  pin:
    description:
      - Optional persistent release lock.
      - Choose C(subscriptionManager) with an empty mapping, or C(packageTree) with the hosted DVD's frozen
        C(certificateRef), C(media), C(profile), C(publicationPath) and HTTPS C(url).
      - With C(toLatest) only C(subscriptionManager) is accepted, and it means no release lock.
    type: dict
  tree_ca:
    description:
      - The PEM certificates the hosted DVD's HTTPS server is verified against.
      - Required by C(apply) with a C(packageTree) pin and refused otherwise.
    type: str
  stamp:
    description: The context, its ownership identity and the original apply operation that own the block's record.
    type: dict
    required: true
  block:
    description: The block identity that keys the record.
    type: str
    required: true
  rollback:
    description: Whether the operator's rollback token adopts foreign records and moves unreadable ones aside.
    type: bool
    default: false
  destroy:
    description: The destroy operation that releases the record; empty only reads it for a removal's observation and writes nothing.
    type: str
    default: ""
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe a provided RHEL host update
  bootwright.core.managedos_provided_update:
    operation: observe
    owner: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    request: 123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0
    release: "9.8"
    policy: withinRelease
    stamp:
      context: lab
      ownership: ctx-0123456789abcdef0123456789abcdef
      operation: op-0123456789abcdef0123456789abcdef
    block: os-update-machine-01
"""

RETURN = r"""
ok:
  description: The operation returned bounded evidence.
  returned: always
  type: bool
state:
  description: The receipt state.
  returned: on success
  type: str
packages:
  description: The number of packages installed by the transaction.
  returned: on success
  type: int
transaction:
  description: The DNF history transaction ID, or zero when nothing changed.
  returned: on success
  type: int
rebooted:
  description: A changed boot ID was proved after the transaction.
  returned: on success
  type: bool
pinnedRelease:
  description: The persistent release lock or DNF release policy proved on the host; never returned with C(toLatest).
  returned: when a pin is proved
  type: str
release:
  description: With C(toLatest) the release the host runs, a minor of the major.
  returned: on success with C(toLatest)
  type: str
target:
  description: With C(toLatest) the release the transaction moves to, once it is recorded.
  returned: on success with C(toLatest) once the transaction is recorded
  type: str
recorded:
  description: The host holds this apply's provided-host record, so a destroy that finds none refuses.
  returned: on apply and observe
  type: bool
reason:
  description: A closed refusal reason.
  returned: on refusal
  type: str
detail:
  description: A bounded detail or cause for the refusal.
  returned: on refusal
  type: str
"""


import contextlib
import os
import sys

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import managedos_provided_update as update
from ansible_collections.bootwright.core.plugins.module_utils.managedos_update_worker import Refused


@contextlib.contextmanager
def quiet_native():
    """Keep package manager and RPM scriptlet output out of the module channel."""
    descriptors = [os.dup(stream) for stream in (1, 2)]
    try:
        with open(os.devnull, "wb") as null:
            for stream in (1, 2):
                os.dup2(null.fileno(), stream)
        yield
    finally:
        sys.stdout.flush()
        sys.stderr.flush()
        for stream, saved in enumerate(descriptors, 1):
            os.dup2(saved, stream)
            os.close(saved)


def execute(params):
    try:
        with quiet_native():
            result = update.execute(params["operation"], params["owner"], params["request"], params["release"], params["policy"],
                                    params["repositories"], pin=params["pin"], tree_ca=params["tree_ca"], stamp=params["stamp"],
                                    block=params["block"], rollback=params["rollback"], destroy=params["destroy"])
        return dict(result, ok=True)
    except Refused as refused:
        reason = refused.reason if refused.reason in update.REFUSALS else "update-failed"
        return {"changed": False, "ok": False, "reason": reason, "detail": refused.detail or refused.cause or ""}
    except Exception:  # pylint: disable=broad-exception-caught
        return {"changed": False, "ok": False, "reason": "update-failed", "detail": "transaction"}


def main():
    module = AnsibleModule(
        argument_spec={
            "operation": {"type": "str", "required": True, "choices": ["apply", "complete", "observe", "release", "inspect"]},
            "owner": {"type": "str", "required": True},
            "request": {"type": "str", "required": True},
            "release": {"type": "str", "required": True},
            "policy": {"type": "str", "required": True, "choices": ["withinRelease", "toRelease", "toLatest"]},
            "repositories": {"type": "list", "elements": "str", "default": []},
            "pin": {"type": "dict"},
            "tree_ca": {"type": "str", "no_log": True},
            "stamp": {"type": "dict", "required": True},
            "block": {"type": "str", "required": True},
            "rollback": {"type": "bool", "default": False},
            "destroy": {"type": "str", "default": ""},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only provided update observation")
    module.exit_json(**execute(module.params))


if __name__ == "__main__":
    main()
