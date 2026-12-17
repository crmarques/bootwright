#!/usr/bin/python
"""Execute a frozen Ceph core operation through isolated controller SSH."""

from __future__ import annotations

DOCUMENTATION = r"""
module: ceph_cluster
short_description: Execute one frozen Ceph core operation
version_added: "0.1.0"
description:
  - Uses strict host-key verification and a fixed privileged native worker.
  - Only qualified core services and concrete proved devices are accepted.
  - Observation never claims ownership or changes native configuration.
options:
  request:
    description: Frozen Ceph core request with durable runtime identity.
    type: dict
    required: true
  operation:
    description:
      - The fixed lifecycle operation.
      - C(suspend_prepare), C(suspend) and C(resume) run only a CephSignOn's oauth2-proxy unit.
      - C(update) and C(observe_update) place and read a CephObjectGateway's held LDAP bind password.
      - C(update) of a cluster narrows an installed cluster's cephadm SSH configuration in place.
    type: str
    choices:
      - apply
      - observe
      - destroy
      - suspend_prepare
      - suspend
      - resume
      - update
      - observe_update
    required: true
  digest:
    description: Digest of the frozen lifecycle request.
    type: str
    required: true
  values:
    description:
      - C(retirement) set to C(tiebreaker) selects a provided stretch tiebreaker's removal on destroy, or its read-only observation on observe.
      - C(retirement) set to C(kept) takes a never-used cluster back from every kept host while it runs on destroy, or reads that teardown on observe.
      - C(skipped), only beside C(retirement) set to C(managers), carries base64 of the sorted JSON list of Machines the destroy plan froze
        powered-off; the managers' round never reaches them.
      - C(reading) set to C(unrecorded) marks a cluster observation no operation records, which alone lists the cluster's pools and the
        OSDs no declared service places.
      - C(reading) set to C(hosts) reads only each cluster host's state, once, for every resource observation of one C(diff --observe)
        whose request has the same reading scope; it publishes that host reading as its evidence.
      - C(hosts) carries such a host reading, as JSON; a resource observation then replays it in place of its own host state reads.
      - C(signOn) set to C(suspended) observes a suspended sign-on; C(signOnBaseline) carries, as JSON, the before-state a suspension
        recorded before its first effect.
    type: dict
    default: {}
  material:
    description: Runner-owned private material file paths.
    type: dict
    required: true
  outputs:
    description:
      - Runner-owned private produced-material output paths.
      - C(client) receives a client action's generated CephX identity on apply and on a ready observe.
      - C(dashboard) receives a cluster action's dashboard administrator password on apply and on a ready observe.
    type: dict
    default: {}
author:
  - Bootwright contributors (@crmarques)
"""

EXAMPLES = r"""
- name: Observe the frozen Ceph cluster
  bootwright.core.ceph_cluster:
    request: '{{ bootwright_ceph_request }}'
    operation: observe
    digest: '{{ bootwright_ceph_digest }}'
    material: '{{ bootwright_ceph_material }}'
    values: '{{ bootwright_ceph_values }}'
"""

RETURN = r"""
evidence:
  description: Bounded Ceph identity and readiness observations without credentials.
  type: dict
  returned: success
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
from ansible_collections.bootwright.core.plugins.module_utils import ceph_core, ceph_transport


def main():
    module = AnsibleModule(
        argument_spec={
            "request": {"type": "dict", "required": True},
            "operation": {"type": "str", "required": True,
                          "choices": ["apply", "observe", "destroy", "suspend_prepare", "suspend", "resume", "update", "observe_update"]},
            "digest": {"type": "str", "required": True},
            "material": {"type": "dict", "required": True, "no_log": True},
            "values": {"type": "dict", "default": {}},
            "outputs": {"type": "dict", "default": {}, "no_log": True},
        },
        supports_check_mode=True,
    )
    if module.check_mode and module.params["operation"] not in ("observe", "observe_update"):
        module.fail_json(msg="check mode permits only Ceph cluster observation")
    params = module.params
    try:
        values = params["values"]
        retirement = values.get("retirement")
        skipped = ceph_core.skipped_machines(values.get("skipped"))
        reading = values.get("reading")
        shared = ceph_core.shared_hosts(values.get("hosts"))
        deadline = ceph_core.run_deadline(values.get("deadline"))
        signon = values.get("signOn")
        baseline = ceph_core.suspension_baseline(values.get("signOnBaseline"))
        transport = ceph_transport.Transport(params["request"], params["material"])
        result = ceph_core.execute(params["request"], params["operation"], params["digest"], transport, params["outputs"], retirement=retirement,
                                   reading=reading, shared=shared, deadline=deadline, signon=signon, baseline=baseline, skipped=skipped)
    except Exception as error:
        reason, detail = ceph_core.refusal(error, ceph_core.CLUSTER_REASONS)
        failure = {"reason": reason}
        native_error = getattr(error, "native_error", None)
        if native_diagnostics.valid(native_error):
            failure["nativeError"] = native_error
        if detail:
            failure["detail"] = detail
        module.fail_json(msg="Ceph operation refused", **failure)
    module.exit_json(**result)


if __name__ == "__main__":
    main()
