#!/usr/bin/python
"""Prepare one Ceph host for its frozen cluster through isolated controller SSH."""

from __future__ import annotations

DOCUMENTATION = r"""
module: ceph_host
short_description: Prepare one Ceph host for its frozen cluster
version_added: "0.1.0"
description:
  - Installs the signed packages, pulls the frozen image digest and proves its runtime, route and device identities.
  - Uses strict host-key verification and the fixed privileged native workers.
  - Observation never pulls, installs or changes host state; release retains the shared packages and image.
options:
  request:
    description: Frozen Ceph host request with its cluster's host scope and durable runtime identity.
    type: dict
    required: true
  operation:
    description:
      - The fixed lifecycle operation.
      - C(narrow) and C(widen) change only the host's listener narrowing of its frozen request, an update and a removal.
    type: str
    choices:
      - apply
      - observe
      - destroy
      - narrow
      - widen
    required: true
  step:
    description:
      - One phase of an apply, run in this order by the role so each reports as its own progress group.
      - Only C(verify) returns evidence; an observation or a release names no step.
    type: str
    choices:
      - packages
      - images
      - profile
      - route
      - devices
      - listeners
      - verify
  pull:
    description:
      - The progress group of one C(images) step, C(pull-ceph-image) or one of the frozen request's C(pulls) batches, naming what it pulls.
      - Only an C(images) step names one.
    type: str
  seconds:
    description:
      - What remains of the images budget for an C(images) step, as the previous C(images) step returned it.
      - Omitted, the whole budget the frozen request's C(imagesSeconds) carries.
    type: int
  plan_digest:
    description: The package decision digest the C(packages) step returned, which C(verify) proves the host holds.
    type: str
    default: ""
  applied:
    description: The specialization ids the earlier steps returned, which C(verify) names in its evidence.
    type: list
    elements: str
    default: []
  digest:
    description: Digest of the frozen lifecycle request.
    type: str
    required: true
  values:
    description:
      - C(removal) set to C(true) observes the host's release instead of its preparation.
      - C(kept) set to C(true) releases a kept host that stays running, removing its preparation records and keeping packages and image.
      - C(waivedRoot) set to C(true), only in a removal, removes the owned FSID from a physical host whose root erase the destroy plan waived,
        as from a root the request keeps.
    type: dict
    default: {}
  material:
    description: Runner-owned private material file paths.
    type: dict
    required: true
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe one Ceph host preparation
  bootwright.core.ceph_host:
    request: '{{ bootwright_ceph_host_request }}'
    operation: observe
    digest: '{{ bootwright_ceph_host_digest }}'
    material: '{{ bootwright_ceph_host_material }}'
    values: '{{ bootwright_ceph_host_values }}'
"""

RETURN = r"""
evidence:
  description: Bounded host preparation observations without credentials.
  type: dict
  returned: success of an observation, a release or the verify step
planDigest:
  description: The package decision digest the packages step completed.
  type: str
  returned: success of the packages step
specializations:
  description: The specialization ids a step's native phases applied.
  type: list
  elements: str
  returned: success of a step other than verify
seconds:
  description: What remains of the images budget after an C(images) step, for the next one.
  type: int
  returned: success of an images step
nativeError:
  description: Bounded redacted native cause and selected public coordinate.
  type: dict
  returned: failure
reason:
  description: Fixed refusal the block's caller names, without native output or credentials.
  type: str
  returned: failure
detail:
  description: Non-secret cause, a refusal name or an exception type and code site.
  type: str
  returned: failure
"""

from ansible.module_utils.basic import AnsibleModule
from ansible_collections.bootwright.core.plugins.module_utils import native_diagnostics
from ansible_collections.bootwright.core.plugins.module_utils import ceph_core, ceph_transport, ceph_native


def main():
    module = AnsibleModule(
        argument_spec={
            "request": {"type": "dict", "required": True},
            "operation": {"type": "str", "required": True, "choices": ["apply", "observe", "destroy", "narrow", "widen"]},
            "step": {"type": "str", "choices": list(ceph_core.HOST_STEPS)},
            "pull": {"type": "str"},
            "seconds": {"type": "int"},
            "plan_digest": {"type": "str", "default": ""},
            "applied": {"type": "list", "elements": "str", "default": []},
            "digest": {"type": "str", "required": True},
            "material": {"type": "dict", "required": True, "no_log": True},
            "values": {"type": "dict", "default": {}},
        },
        required_if=[("operation", "apply", ("step",))],
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] != "observe":
        module.fail_json(msg="check mode permits only Ceph host observation")
    params = module.params
    try:
        removal = params["values"].get("removal", "false")
        kept = params["values"].get("kept", "false")
        waived = params["values"].get("waivedRoot", "false")
        ceph_native.require(removal in ("true", "false") and (removal == "false" or params["operation"] == "observe"), "request")
        ceph_native.require(kept in ("true", "false") and (kept == "false" or params["operation"] == "destroy" or removal == "true"), "request")
        ceph_native.require(params["operation"] not in ("narrow", "widen") or kept == waived == "false", "request")
        ceph_native.require(waived in ("true", "false") and (waived == "false" or kept == "false" and (params["operation"] == "destroy" or removal == "true")),
                            "request")
        request = ceph_core.host_request(params["request"], removal=params["operation"] in ("destroy", "widen") or removal == "true")
        if waived == "true":
            request = ceph_core.waived_root(request)
        transport = ceph_transport.Transport(request["cluster"], params["material"], scope=True)
        if params["operation"] == "apply":
            result = ceph_core.host_step(request, params["step"], params["digest"], transport, plan_digest=params["plan_digest"],
                                         applied=params["applied"], pull=params["pull"], seconds=params["seconds"])
        else:
            if params["step"] is not None or params["pull"] is not None:
                raise ceph_native.Refusal("request")
            operation = "observe-remove" if params["operation"] == "observe" and removal == "true" else params["operation"]
            result = ceph_core.execute_host(request, operation, params["digest"], transport, **({"kept": True} if kept == "true" else {}))
    except Exception as error:
        reason, detail = ceph_core.refusal(error, ceph_core.HOST_REASONS)
        failure = {"reason": reason}
        native_error = getattr(error, "native_error", None)
        if native_diagnostics.valid(native_error):
            failure["nativeError"] = native_error
        if detail:
            failure["detail"] = detail
        module.fail_json(msg="Ceph host preparation refused", **failure)
    module.exit_json(**result)


if __name__ == "__main__":
    main()
