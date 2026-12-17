# Maintenance

- **Area:** `maintenance` (rules `MAINTENANCE-n`, codes `maintenance.*`)
- **Owns:** Attended member and disk replacement: the `maintenance` commands,
  the maintenance freeze, resume, cancel, recover and the replacement evidence
- **Related:** [plan](plan.md), [safety](safety.md), [destroy](destroy.md),
  [state](state.md), [openshift](../base/openshift.md), [ceph](../base/ceph.md)

## Model

A replacement swaps one member of a cluster, or one data disk of a member,
for a prepared successor. The operator performs the vendor procedure.
Bootwright binds the transition, records two approvals and observes the
result. It issues no destructive vendor command.

| Phase | Command | What Bootwright does |
| --- | --- | --- |
| `prepare` | `maintenance replace member` or `maintenance replace disk` | Binds the transition, checks the `prepare` evidence, records the intent and starts the maintenance freeze. |
| `verify` | `maintenance resume --id <id>` | Observes the result, checks the `verify` evidence, records the new inventory and ends the freeze. |
| `cancel` | `maintenance cancel --id <id>` | Reobserves the original inventory, records the cancellation and ends the freeze. |
| `recover` | `maintenance recover --id <id>` | Rebuilds the original plan from history when the successor or its draft is unusable, and ends the freeze. |

`maintenance status` shows the pending intent and its id.

```console
bootwright maintenance replace member --kind CephCluster --name storage --from witness --to new-witness --dry-run
bootwright maintenance replace disk --kind CephCluster --name storage --machine data --from old-serial --to new-serial --dry-run
bootwright maintenance replace member --kind OpenShiftCluster --name compute --from worker-a --to worker-b --dry-run
```

The **maintenance freeze** is a durable suspension of the whole context. It
is not a [hold](safety.md): a hold covers one object and ends with its
command's process. Only the command named in `MAINTENANCE-9` ends a freeze.

The operator's procedure between the phases is:

1. Prepare the successor `Machine` with a machine-scoped `apply`.
2. Preview `maintenance replace ... --dry-run`. Inspect `transition`,
   `phase`, `evidenceFile` and `requiredChecks`. Write the `prepare`
   evidence, preview again and accept with `--accept <id>`.
3. Perform the vendor procedure for the case (`MAINTENANCE-18`). Keep the
   previous writer fenced and a provided host and its disks intact. After an
   interruption, inspect the native state before continuing.
4. Find the id with `maintenance status`. Write the `verify` evidence and
   preview `maintenance resume --id <id> --dry-run`, then accept it.
5. Run a full verification and capture a fresh independent backup.

## Rules

### The transition

- **MAINTENANCE-1** A replacement MUST bind the old and new identities, the
  cluster generation, the verified active release, the reviewed final
  inventory and the exact effects. Infer no permission from a missing
  declaration, a changed serial number or a reused name. Keep temporary
  overlap in the operation record, outside both stable inventories. Apply
  [member safety](destroy.md#a-member-leaving) and preserve provided
  machines. A failed check grants no destructive action. Neither `apply` nor
  `destroy --undeclared` may start a swap.
- **MAINTENANCE-2** `maintenance replace` MUST refuse, before any effect,
  a cluster without a completed installation and retained identity receipts,
  a successor without a distinct name and verified hardware, and a successor
  that a machine-scoped `apply` has not prepared (`safety.unknown-state`).
  Preserve the member's role, site and position in the list. A disk
  replacement changes one serial and its persistent device mapping only, and
  preserves the root device, every other device and the removal policy.
- **MAINTENANCE-3** The preview MUST show `transition`, `phase`,
  `evidenceFile` and `requiredChecks`, and the operation MUST bind the exact
  Git revisions, credential versions, hardware records, cluster generation
  and completed release that the preview showed.
- **MAINTENANCE-4** Bootwright MUST take the release of a replacement from
  the surviving cluster: a cluster installed at release X and upgraded to Y
  is repaired at the verified, completed Y. The running release wins over an
  older installation setting and over a pending Git target Z, and Z grants no
  upgrade permission. Keep X only for reconstruction. For OpenShift verify
  the cluster identity, the completed payload and the current pool
  configuration. For Ceph verify the cluster generation, FSID, completed
  hops, current daemon digest and compatible host packages. Refuse while an
  upgrade of the cluster is unfinished (`safety.unknown-state`).
- **MAINTENANCE-5** `maintenance replace` MUST record the intent only after
  valid `prepare` evidence (`MAINTENANCE-17`) and acceptance of its
  acceptance id ([safety](safety.md)). Recording the intent starts the
  maintenance freeze.

### The maintenance freeze

- **MAINTENANCE-6** While a replacement intent is pending, Bootwright MUST
  stop in its context, before any effect, `apply`, `destroy`, `forget`,
  power changes, `git sync`, publication, local input edits, imported heads,
  login changes and credential mutations (`apply.pending-object`). Commands
  that only read, backup and the `maintenance` commands stay available.
- **MAINTENANCE-7** Bootwright MUST check the freeze in the same records
  publication ([state](state.md)) that publishes a command's records. A
  command that finds a freeze it did not start publishes nothing.
- **MAINTENANCE-8** A recovery restore MUST NOT displace a pending
  transition or erase its history (`state.recovery-incomplete`). A pending
  transition is a recovery gap.
- **MAINTENANCE-9** Only an accepted `maintenance resume`, `maintenance
  cancel` or `maintenance recover` of the pending id MUST end the freeze. No
  age, timeout, missing successor or ended process ends it.

### Resume

- **MAINTENANCE-10** `maintenance resume --id <id>` MUST recheck the pending
  intent with fresh `verify` evidence that postdates the preparation. Read
  hardware, native identities, readiness and release receipts before
  recording the new inventory. A different intent, missing evidence or a
  failed observation leaves the prior records and the freeze in force
  (`safety.unknown-state`).
- **MAINTENANCE-11** Verification MUST reject the old Node UID under any
  name, an unrelated new node and a daemon still on a retired Ceph host, and
  MUST require one release identity and a stable, available OpenShift
  release. A disk replacement MUST keep a required WWN check, use a
  different device and leave the other devices intact.
- **MAINTENANCE-12** A completed swap MUST NOT erase the old host or
  authorize its reuse, and Bootwright MUST NOT replay a completed monitor
  change or disk removal.
- **MAINTENANCE-13** When workers joined after the installation, Bootwright
  MUST require that one retained blueprint reproduces the original
  installation and every completed join, and MUST verify every unaffected
  Node UID before it folds the joins into the final cluster inventory. Keep
  the separate join receipts in history.
- **MAINTENANCE-14** Bootwright MUST refuse a replacement after loss of
  quorum, a second concurrent replacement, a same-name swap and an
  incomplete upgrade (`safety.unknown-state`). These need vendor recovery.

### Cancel and recover

- **MAINTENANCE-15** `maintenance cancel --id <id>` MUST require `cancel`
  evidence of stopped maintenance, the original identity, the successor's
  absence from the cluster, unchanged devices and health. Reobserve the
  original hardware and cluster against the recorded inventory. Missing or
  changed membership receipts keep the freeze. After acceptance, record the
  cancellation separately and end only the freeze. Keep the prepared draft
  until cancellation succeeds. Cancellation performs no vendor rollback,
  disk change or ownership transfer.
- **MAINTENANCE-16** If the successor or its draft is unusable, `maintenance
  recover --id <id> --dry-run` MUST reconstruct the original plan from
  recorded history. Require fresh `recover` evidence with the cancellation
  checks plus `vendorRecovery` and `successorIsolated`. Bind approval to the
  unchanged freeze, current draft head, tool and credential selections.
  Reobserve the original hardware and cluster, including release and full
  membership, before and after consent. Record the recovery as a
  cancellation and preserve both drafts and all credentials.

After a cancellation, the operator reconciles the draft before the next
`apply`. A failed successor is isolated and restored with the vendor procedure before
recovery. Expired access is restored through the native owner first. If the
successor is already healthy, use `maintenance resume`. A mixed roster stays
blocked under `MAINTENANCE-14`. After recovery, review the draft and prepare a new replacement
separately.

### Replacement evidence

- **MAINTENANCE-17** Each phase MUST read its evidence from the protected
  evidence file `/etc/bootwright/replacements/<context-id>/<intent>.<phase>.json`,
  where `<phase>` is `prepare`, `verify`, `cancel` or `recover`. The file
  follows the [protected evidence files](safety.md#protected-evidence-files) contract, lives at most
  15 minutes and has the fields of the table below. A missing, expired,
  changed or mismatched file blocks the phase (`safety.unknown-state`). The
  file attests checks done outside Bootwright, for quorum, backup, fencing,
  workloads and vendor-specific safety. Bootwright does not enforce the
  independence of its author.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `intent` | The id of the pending intent. |
| `phase` | The phase of the file name. |
| `generation`, `version`, `image` | The cluster generation, release and image that the preview showed. |
| `checked`, `expires` | RFC 3339 times at most 15 minutes apart. For `verify`, `checked` is later than the preparation. |
| `checks` | One entry for each name in `requiredChecks`: the lowercase SHA-256 digest of its evidence. `nodeUID` holds the actual Node UID. |

The file never holds a credential.

### Cases

- **MAINTENANCE-18** Bootwright MUST accept only the cases of the table
  below, and before `maintenance resume` records the new inventory it MUST
  observe the completion evidence that the case names.

| Case | Vendor procedure | Completion evidence |
| --- | --- | --- |
| Physical worker or infra node, including a failed boot disk | Check local volumes, virtual machines, disruption budgets and capacity. Drain or prove isolation. Join through the running cluster's [node-image flow](../base/openshift.md#adding-a-worker). | New hardware, CSR keys, Node UID, pool convergence, placement and workloads. The old membership is retired explicitly. |
| Control-plane server or system disk | Keep the fixed membership of DEC-77. Use the [matching etcd procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index) for a single loss with quorum. | Independent verification of the new member. Quorum loss enters [disaster recovery](state.md). |
| Ceph data disk, DB or WAL | Map every affected OSD to its host, persistent device ids and service specification. Review automatic disk selection, capacity, encryption and shared devices. Use the supported [drive replacement](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=osds-replacing-osd-drive). | Safety before irreversible removal, recovery, placement and client I/O. |
| Ceph server or OS disk | Tell [surviving disks from new media](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=operations-handling-node-failure). Move monitor, manager, gateway and administrative roles as needed. | Surviving OSDs and keys are preserved. |
| Provided tiebreaker moving to managed RHEL | Prepare a separate `Machine` with `spec.os.install` at an eligible third site and move the monitor role (`MAINTENANCE-20`). | The provided OS and its disks are preserved. |
| Several failures or a returning server | Recalculate quorum, failure-domain budgets, capacity and fencing after each change. Quarantine returning identities. | Each change separately. Stop for vendor recovery if another change could lose data or quorum. |

- **MAINTENANCE-19** Loss of the original bootstrap host MUST NOT lead
  Bootwright to bootstrap the Ceph cluster again.

### Stretch tiebreaker

- **MAINTENANCE-20** Bootwright MUST keep one designated monitor-only
  tiebreaker in each stable topology and both data sites fixed. Preview the
  changes to `spec.topology.hosts`, `spec.topology.stretch.tiebreakerMachineRef`
  and the affected placements together. Preserve the old identity even when
  the desired revision omits it. Validate the new OS, network, credentials,
  location and package compatibility before monitor placement changes.
- **MAINTENANCE-21** Before it records a new tiebreaker designation,
  Bootwright MUST observe the new monitor in quorum, and before it records
  the former monitor as retired, it MUST observe the monitor map. Then check
  stretch health, client endpoints, external storage access and the affected
  GitOps resources. Bootwright MUST NOT simulate a failure to enable a forced
  removal.

For a [failed tiebreaker](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=mode-replacing-tiebreaker-new-monitor),
the operator follows the monitor procedure of the installed release. A
healthy OS migration needs a supported planned hand-off for that release, or
vendor-assisted maintenance whose result Bootwright verifies.

## Scenarios

### MAINTENANCE-S1 A member fails after an upgrade

Proves: MAINTENANCE-1, MAINTENANCE-4, PLAN-62.

- Given a cluster installed at X, verified at Y with Z proposed
- When a worker fails, require explicit review against Y
- Then an unproved replacement or missing fencing stops the operation
- And a scoped repair cannot certify a new full recovery point or replay X

### MAINTENANCE-S2 The freeze stops other work

Proves: MAINTENANCE-5, MAINTENANCE-6, MAINTENANCE-9.

- Given an accepted `maintenance replace member` for `ceph-stretch` whose
  intent is pending
- When the operator runs `bootwright apply`, `bootwright git sync` and
  `bootwright machine power stop --name ceph-dc1-01`
- Then each command stops with `apply.pending-object` before any effect
- And `bootwright status` and `bootwright maintenance status` still answer
- And a day later, with no command running, the freeze is still in force

### MAINTENANCE-S3 Expired evidence at resume

Proves: MAINTENANCE-10, MAINTENANCE-17.

- Given a pending replacement and a `verify` file whose `expires` has passed
- When the operator runs `bootwright maintenance resume --id <id> --accept <id>`
- Then Bootwright records no new inventory and reports `safety.unknown-state`
- And the prior records and the freeze stay in force

### MAINTENANCE-S4 An unusable successor

Proves: MAINTENANCE-15, MAINTENANCE-16.

- Given a pending replacement whose successor failed and was isolated
- When the operator previews `bootwright maintenance recover --id <id> --dry-run`
- Then the preview shows the original plan from recorded history and requires
  `vendorRecovery` and `successorIsolated` among its checks
- And after acceptance Bootwright reobserves the original membership, records
  a cancellation, keeps both drafts and ends the freeze

## Diagnostics

The `maintenance` commands raise codes of other owners: `apply.pending-object`
([apply](apply.md)) for a command refused by the freeze, `safety.unknown-state`
([safety](safety.md)) for missing evidence or an unproved swap, and
`state.recovery-required` and `state.recovery-incomplete` ([state](state.md))
for a pending recovery or restore. This file has no codes of its own yet.
