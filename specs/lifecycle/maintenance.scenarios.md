# Maintenance: scenarios

Rules: [maintenance](maintenance.md).

### MAINTENANCE-S1 A member fails after an upgrade

Proves: MAINTENANCE-1, MAINTENANCE-4, PLAN-62.

- Given the cluster `east`, installed at release X, verified at Y, with Z
  proposed in Git
- When a member fails and the operator previews its replacement
- Then the plan is against Y
- And an unproved replacement or missing fencing stops the operation
- And a scoped repair cannot certify a new full recovery point or replay X

### MAINTENANCE-S2 The freeze stops work on the cluster

Proves: MAINTENANCE-5, MAINTENANCE-6, MAINTENANCE-9.

- Given an accepted `maintenance replace member` for `store` whose intent is
  pending
- When the operator runs `bootwright machine power stop --name store-01`, or
  changes `store` with `bootwright git update`
- Then each command stops with `apply.pending-object` before any effect
- And `bootwright apply` stops the steps of `store` and of what needs it with
  the same code, and goes on with the others
- And `bootwright status` and `bootwright maintenance status` still answer
- And a day later, with no command running, the freeze is still in force

### MAINTENANCE-S3 The cluster is not healthy at resume

Proves: MAINTENANCE-10, MAINTENANCE-17, SAFETY-74.

- Given a pending replacement of `store-01`, and `store` that still copies data
  to the new member
- When the operator runs `bootwright maintenance resume --id <id> --accept <id>`
- Then the implementation reports the check as failed, and Bootwright records
  no new inventory and reports `safety.unknown-state`
- And no confirmation replaces that check
- And the prior records and the freeze stay in force

### MAINTENANCE-S4 The member is dead and its successor fails too

Proves: MAINTENANCE-6, MAINTENANCE-9, MAINTENANCE-15, MAINTENANCE-16.

- Given a pending replacement of `store-01`, which the intent recorded as
  failed, and a successor that failed and was isolated
- When the operator runs `bootwright apply` for a machine of another cluster
- Then it runs, and an `apply` for `store` stops with `apply.pending-object`
- When the operator previews `bootwright maintenance recover --id <id>
  --dry-run`
- Then the preview shows the original plan from recorded history and requires
  the confirmations `vendor-procedure-done` and `member-isolated`
- And after acceptance Bootwright observes the membership that the intent
  recorded, in which `store-01` is still down, records a cancellation, keeps
  both drafts and ends the freeze
- Given instead that `store` is lost altogether
- Then `bootwright destroy` of `store` is possible, and its completion retires
  the intent

### MAINTENANCE-S5 A cluster without the feature

Proves: MAINTENANCE-22.

- Given `east`, whose implementation has `replaceMember` but not `replaceDisk`
- When the operator previews `bootwright maintenance replace disk --kind
  KubernetesCluster --name east --machine east-01 --from a --to b --dry-run`
- Then Bootwright refuses with `interfaces.unsupported`, names `east`, its
  extension and `replaceDisk`, and starts no freeze

### MAINTENANCE-S6 The successor dies after the old member left

Proves: MAINTENANCE-6, MAINTENANCE-26.

- Given a pending replacement of `store-03` by `store-04`, whose procedure
  already took `store-03` out of the cluster
- When `store-04` dies before it joined
- Then `bootwright maintenance resume` stays blocked, and its message names
  `maintenance recover`
- When the operator accepts `bootwright maintenance recover` with
  `member-isolated` for both
- Then the place of `store-03` is recorded as vacant and the freeze ends
- And `bootwright maintenance replace member --kind StorageCluster --name
  store --from store-03 --to store-05` fills it, without asking for `store-03`
