# Add-on playbooks: scenarios

Rules: [playbooks](playbooks.md).

### PACKAGES-S4 An interrupted playbook continues

Proves: PACKAGES-19, PACKAGES-22.

- Given the operator interrupted `bootwright apply` while the step `details`
  of `storage` on `hub` created users on the cluster `store`
- When the operator runs `bootwright apply` again, with the same binding
- Then the observer verifies the identity of `store`, the expected users,
  their marks and live keys against the recorded output in the keyring
- And a `present` result recovers the step without creating users again
- And an unconfirmed mark beside a live user blocks with
  `safety.unknown-state`
- And missing protected outputs block the step until the operator resolves it

### PACKAGES-S16 A changed request of a step with outputs

Proves: PACKAGES-21, PACKAGES-55, PACKAGES-66.

- Given the step `details` of `storage` on `hub` is done, and a new package
  version changes its request
- When the operator runs `bootwright apply`
- Then the observer proves the recorded users `present` with the recorded
  output, and the plan shows an `update` of `details` with a note that it
  runs again to refresh its outputs
- And the step `details-secret` waits for the run and places the new value in
  the next plan
- And the new output counts only after the observer verified the live keys
  against it
- And a failed run keeps the recorded output, and the next apply runs the
  step again
- And with `retry: manual` the step blocks with `safety.unknown-state`

### PACKAGES-S18 A package asks for consent through an input

Proves: PACKAGES-58, PACKAGES-67, SAFETY-21.

- Given the add-on `host-update`, whose step `update` declares `trust` with
  the action `re-register`, the input `reregisterFrom` and the shown input
  `contentBaseURL`
- And a binding on Machine `store-01` sets `reregisterFrom:
  updates-a.example.com` and `contentBaseURL:
  https://updates-b.example.com/content`
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists a `trust` effect `re-register` on `Machine/store-01`
  that names the binding, both values and the pinned version of the bound
  Secret `updates-ca`, and the acceptance id covers it
- And a new version of `updates-ca` changes the acceptance id
- And the same binding without `reregisterFrom` lists no such effect
- And a binding whose `reregisterFrom` comes from another binding's pending
  output blocks only that step with `safety.unknown-state`

### PACKAGES-S19 Removal of content that a playbook reverts

Proves: PACKAGES-24, PACKAGES-25, PACKAGES-56, PACKAGES-68.

- Given an add-on run on `east` is done, and its step `record` names the
  `k8s` step `policies` in `reverts` and has an `undo`
- When the operator runs `bootwright destroy --kind AddonBinding --name
  <binding> --target east --disposition remove`
- Then the plan lists the `undo` of `record` as a `data-loss` effect, and
  retires `policies` before it
- And the withdrawal of `policies` deletes no resource
- And the `undo` removes only objects with the recorded `uid` and the mark of
  the run
- And adding a package whose `record` step has `reverts` and no `undo` is
  refused with `packages.invalid`

### PACKAGES-S22 A host update is interrupted

Proves: PACKAGES-72, PACKAGES-73.

- Given the add-on `host-update` with the role `hostUpdate`, whose step
  `update` declares `provesStop: true` and runs on `store-01`
- When the connection drops while the update runs, and the operator runs
  `bootwright apply` again
- Then the observer answers `unknown` while the update still runs, and nothing
  starts it a second time
- And no other step runs on `store-01` in that time, while `store-02` continues

### PACKAGES-S23 Independent playbooks

Proves: PACKAGES-74, SAFETY-38.

- Given three bindings without a dependency: `tuning` and `mounts` on
  `store-01`, and `tuning` on `store-02`
- When the operator runs `bootwright apply`
- Then both runs of `tuning` run in parallel
- And `mounts` starts only when `tuning` on `store-01` is recorded
- Given two runs on different targets whose object input with `exclusive`
  names `store`
- Then the second starts only when the first is recorded
