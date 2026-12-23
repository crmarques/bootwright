# Retirement: scenarios

Rules: [retirement](retirement.md).

### DESTROY-S3 Remove an add-on from a living cluster

Proves: DESTROY-4, DESTROY-22, DESTROY-23, DESTROY-24, DESTROY-32.

- Given `ingress` on `east` and `west`, handed off, with the steps `operator`,
  `instance` and `pool`, and nothing requires its capability
- When the operator deletes `addon-bindings/ingress.yaml`, commits it, and
  runs `bootwright destroy --undeclared --kind AddonBinding --name ingress
  --disposition remove` with the acceptance id
- Then for `pool`, `instance` and `operator`, in this order, Bootwright
  commits the deletion of each child entry in `infra`, waits for the root to
  sync, and removes the child with a cascade
- And the step folders stay in `infra`, and the report lists them

### DESTROY-S6 The Git server does not answer

Proves: DESTROY-29.

- Given a local edit that deselects an add-on run while published Git is
  unreachable
- When the operator runs `bootwright destroy --undeclared --disposition remove`
- Then the command waits for current intent with `apply.waiting-for-git`
- And no child, workload or credential is removed

### DESTROY-S8 Retirement under a running root

Proves: DESTROY-19, DESTROY-20, DESTROY-21, DESTROY-23.

- Given two unselected runs under an existing root
- When the operator retains one and detaches the other
- Then only the detached child's tracking is removed, with no cascade
- And its workloads, credentials and external effects remain
- And a rebuild restores only the retained run
- And a replaced child blocks removal even if its name is unchanged

### DESTROY-S9 An interrupted transfer

Proves: DESTROY-47.

- Given a direct run whose hand-off stopped after the child began syncing
- When the operator asks to remove the run
- Then unresolved ownership blocks removal until verification identifies
  the active writer and the native resources covered by consent

### DESTROY-S11 A changed inventory during add-on run removal

Proves: DESTROY-50, DESTROY-51.

- Given an accepted `--disposition remove` of `ingress` on `east`, whose plan
  listed each recorded resource with its UID
- When a recorded resource gets a new `uid` before its deletion
- Then Bootwright deletes nothing more and blocks the run
  (`safety.identity-mismatch`)
- And the engine writes nothing to the run meanwhile
- When the operator runs the command again
- Then the plan shows the new inventory and needs a new acceptance

### DESTROY-S16 Retiring a context with add-on runs

Proves: DESTROY-17, DESTROY-19, DESTROY-60, DESTROY-65, DESTROY-66.

- Given context `lab` with the cluster `east` and its Machines, the add-on run
  `ingress` on `east`, and the run `host-update`, whose `ansible` step has no
  `undo`, on the provided host `bastion`
- When the operator runs `bootwright destroy --all --dry-run`
- Then the plan removes `east` with the steps of `ingress` as its `data-loss`
  effects, plans nothing in Git and releases the record of `host-update` on
  `bastion`, whose effects it lists as left in place
- And after the removal no disposition is recorded, and `apply` builds
  `ingress` and `host-update` again
- Given instead the run `storage` on `east`, whose step `details` has an
  `undo` and makes logins in a storage cluster that another context provides
- Then `bootwright destroy --all --dry-run` refuses with
  `destroy.disposition-required` before any change, names the step `details`
  of `storage` on `east` and the storage cluster, and names
  `bootwright destroy --context lab --kind AddonBinding --name storage
  --target east --disposition remove --dry-run`
- When the operator accepts that removal with its confirmation
- Then the `undo` of `details` removes the marked logins after their
  consumers on `east` are gone, and `destroy --all` then retires the rest
- Given instead a run on a Fleet whose hub `hub` is removed
- Then `--all` refuses that run, because removing a Fleet takes nothing with
  it, and names `bootwright forget --context lab --kind AddonBinding --name
  <binding> --dry-run`, which leaves the run's objects on the hub until the
  hub goes

### DESTROY-S20 A detached run stays detached after a restore

Proves: DESTROY-63, DESTROY-70, SAFETY-9.

- Given the run `monitoring` was detached last week, and a backup from before
  that
- When the operator restores that backup and previews the activation
- Then the observation finds no owner mark on the things of `monitoring` and
  reports them as `foreign`
- And no plan changes or removes them
