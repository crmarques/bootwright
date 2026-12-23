# Maintenance

- **Area:** `maintenance` (rules `MAINTENANCE-n`)
- **Owns:** Attended replacement of a cluster member or a disk: the
  `maintenance` commands, the freeze, resume, cancel and recover
- **Related:** [interfaces](../core/interfaces.md), [safety](safety.md),
  [consent](consent.md), [destroy](destroy.md), [recovery](recovery.md)

## Model

A replacement swaps one member of a cluster, or one data disk of a member,
for a prepared successor. The operator performs the vendor procedure.
Bootwright binds the transition, records two approvals and observes the
result. It issues no destructive vendor command.

| Phase | Command | What Bootwright does |
| --- | --- | --- |
| `prepare` | `maintenance replace member` or `maintenance replace disk` | Binds the transition, checks what the vendor asks before the change, records the intent and starts the freeze. |
| `verify` | `maintenance resume --id <id>` | Observes the result, records the new inventory and ends the freeze. |
| `cancel` | `maintenance cancel --id <id>` | Observes the original inventory again, records the cancellation and ends the freeze. |
| `recover` | `maintenance recover --id <id>` | Rebuilds the original plan from history when the successor or its draft is unusable, and ends the freeze. |

`maintenance status` shows the pending intent and its id.

```console
bootwright maintenance replace member --kind StorageCluster --name store --from store-03 --to store-04 --dry-run
bootwright maintenance replace disk --kind StorageCluster --name store --machine store-01 --from old-serial --to new-serial --dry-run
```

The core runs the phases. The extension of the cluster knows the product: its
features `replaceMember` and `replaceDisk` give the cases, observe each phase,
and name the confirmations that only a person can give.

The **maintenance freeze** is a durable suspension of changes to one cluster
and to what needs it. It is not a [hold](safety.md): a hold covers one object
and ends with the process of its command. Only a command of MAINTENANCE-9 ends
a freeze.

The operator's procedure:

1. Prepare the successor `Machine` with a machine-scoped `apply`.
2. Preview `maintenance replace ... --dry-run` and read what it shows
   (MAINTENANCE-3). Check the facts that it asks to confirm, then accept with
   `--accept <id>`.
3. Perform the vendor procedure of the case. Keep the previous writer fenced,
   and a provided host and its disks intact. After an interruption, inspect
   the native state before you continue.
4. Find the id with `maintenance status`. Preview
   `maintenance resume --id <id> --dry-run`, then accept it.
5. Run a full verification and capture a new independent backup.

This area has no codes of its own. The commands raise `apply.pending-object`
([apply](apply.md)) for a command that the freeze stops, `safety.unknown-state`
([evidence](evidence.md)) for an unproved swap, and
`state.recovery-required` and `state.recovery-incomplete`
([recovery](recovery.md)) for a pending recovery or restore.

## Rules

### The transition

- **MAINTENANCE-22** `maintenance replace member` MUST need the feature
  `replaceMember` of the implementation that serves the cluster, and
  `maintenance replace disk` the feature `replaceDisk`. Without it Bootwright
  refuses with `interfaces.unsupported` before any effect.
- **MAINTENANCE-1** A replacement MUST bind the old and new identities, the
  cluster generation, the verified active release, the reviewed final
  inventory and the exact effects. A missing declaration, a changed serial
  number or a reused name gives no permission, and a failed check permits no
  destructive action. A temporary overlap stays in the operation record,
  outside both stable inventories. The
  [safety of a leaving member](destroy.md#a-member-that-leaves) applies, and
  provided machines are preserved.
- **MAINTENANCE-23** Bootwright MUST NOT start a swap from `apply` or from
  `destroy --undeclared`.
- **MAINTENANCE-2** `maintenance replace` MUST refuse, before any effect
  (`safety.unknown-state`), a cluster without a completed installation and
  retained identity receipts, a successor without a distinct name and
  verified hardware, and a successor that a machine-scoped `apply` has not
  prepared. The member keeps its role, site and position in the list.
- **MAINTENANCE-24** A disk replacement MUST change only one serial number and
  its persistent device mapping. It preserves the root device, every other
  device and the removal policy.
- **MAINTENANCE-3** The preview MUST show `transition`, `phase`, each check
  with its observed result, and each confirmation. The operation MUST bind the
  exact Git commits, credential versions, hardware records, cluster generation
  and completed release that the preview showed.
- **MAINTENANCE-4** Bootwright MUST take the release of a replacement from
  the surviving cluster: a cluster installed at release X and upgraded to Y
  is repaired at the verified, completed Y. The running release wins over an
  older installation setting and over a pending Git target Z, and Z grants no
  upgrade. X stays only for reconstruction. The implementation verifies the
  cluster identity, its generation and the completed release. Bootwright
  refuses while an upgrade of the cluster is unfinished
  (`safety.unknown-state`).
- **MAINTENANCE-5** `maintenance replace` MUST record the intent only after
  every check of the phase passed (MAINTENANCE-17) and its acceptance id was
  accepted ([consent](consent.md)). Recording the intent starts the freeze.

### The maintenance freeze

- **MAINTENANCE-6** While a replacement intent is pending, Bootwright MUST
  stop, before any effect, every command that would change the cluster of the
  intent, its Machines, a run on it, an object that needs it, or the
  declaration or credentials that they use (`apply.pending-object`). That
  holds for `apply`, power changes, `git` commands and `secret` commands
  alike. These stay possible:

  - work on other objects;
  - a sync of the copies (PLAN-3): only the steps of the frozen objects are
    blocked;
  - a new version of an access login (SECRETS-71). The maintenance commands
    take it with a `trust` effect, as APPLY-26 does;
  - `destroy` and `forget` of the whole cluster. They count the successor of
    the intent as a member.
- **MAINTENANCE-7** Bootwright MUST check the freeze in the same publication
  of records ([state](state.md)) that publishes a command's records. A
  command that finds a freeze it did not start publishes nothing for the
  objects of MAINTENANCE-6, except a command of MAINTENANCE-9.
- **MAINTENANCE-8** A recovery restore MUST NOT displace a pending
  transition or erase its history (`state.recovery-incomplete`). A pending
  transition is a recovery gap.
- **MAINTENANCE-9** Only an accepted `maintenance resume`, `maintenance
  cancel` or `maintenance recover` of the pending id MUST end the freeze, or
  the completed `destroy` or `forget` of the whole cluster, which retires the
  intent with it. No age, timeout, missing successor or ended process ends it.

### Resume

- **MAINTENANCE-10** `maintenance resume --id <id>` MUST check the pending
  intent again. It reads hardware, native identities, readiness and release
  receipts before it records the new inventory. A different intent, a failed
  check or a failed observation leaves the prior records and the freeze in
  force (`safety.unknown-state`).
- **MAINTENANCE-11** Verification MUST reject the old member identity under
  any name, an unrelated new member and work of the cluster that still runs
  on the retired member. It MUST require one release identity and a stable,
  available release. A replaced disk MUST keep a required WWN check, be a
  different device and leave the other devices intact.
- **MAINTENANCE-12** A completed swap MUST NOT erase the old host or
  authorize its reuse, and Bootwright MUST NOT replay a completed membership
  change or disk removal.
- **MAINTENANCE-13** When members joined after the installation, Bootwright
  MUST require that one retained `blueprint` commit reproduces the original
  installation and every completed join. It MUST verify every unaffected
  member identity before it folds the joins into the final cluster inventory,
  and keep the separate join receipts in history.
- **MAINTENANCE-14** Bootwright MUST refuse a replacement after loss of
  quorum, a second concurrent replacement, a same-name swap and an
  incomplete upgrade (`safety.unknown-state`). These need vendor recovery.

### Cancel and recover

- **MAINTENANCE-15** `maintenance cancel --id <id>` MUST observe the original
  hardware and cluster again and compare them with the state that the intent
  recorded: the original identity, no successor in the cluster, the same
  devices, and health that is no worse. A member or disk that the intent
  recorded as failed or missing may still be so. The command asks for the
  confirmation `vendor-procedure-done` that the maintenance stopped. Missing
  or changed membership receipts keep the freeze. After acceptance it records
  the cancellation apart and ends only the freeze.
- **MAINTENANCE-25** Cancellation MUST perform no vendor rollback, disk change
  or ownership transfer. Bootwright keeps the prepared draft until the
  cancellation succeeds.
- **MAINTENANCE-16** If the successor or its draft is unusable, `maintenance
  recover --id <id> --dry-run` MUST reconstruct the original plan from
  recorded history. It needs what a cancellation needs, and the confirmation
  `member-isolated` for the successor. The approval binds the unchanged
  freeze, the current draft head and the tool and credential selections.
  Bootwright compares the original hardware, the release and the membership
  with what the intent recorded (MAINTENANCE-15), before and after consent. It
  records the recovery as a cancellation and keeps both drafts and all
  credentials.
- **MAINTENANCE-26** The vendor's procedure may have taken the old member or
  disk out before the successor failed. So `maintenance recover` MUST also
  accept a cluster with quorum whose health is no worse than that one loss
  explains, in one of these states, and record it:

  | Found | What it needs, and what is recorded |
  | --- | --- |
  | Neither the old nor the new member belongs to the cluster. | `member-isolated` for each of the two. The old one is retired and its place is vacant. A later `maintenance replace member --from` the old name fills the place; it checks nothing of the old member. |
  | Neither the old nor the new disk is in use. | The place of the disk is vacant. A later `maintenance replace disk --from` the old serial number fills it. |
  | The old member is back on its recorded hardware under a new native id. | Its hardware claim and owner mark. The new id is recorded. |

Before a recovery, the operator isolates a failed successor and restores the
cluster with the vendor procedure. Expired access is restored through its
native owner first. If the successor is already healthy, use
`maintenance resume`. A mixed roster stays blocked under MAINTENANCE-14.
After a cancellation or recovery, the operator corrects the draft before the
next `apply`, and prepares a new replacement separately.

### Checks of a phase

- **MAINTENANCE-17** For each phase, the implementation MUST observe what the
  vendor's procedure asks and the product shows: quorum, health, placement,
  capacity and the running release. For the rest it names a confirmation with
  the intent, the phase and the member or device as subject. A check that
  failed or gave no answer blocks the phase (`safety.unknown-state`), and no
  confirmation replaces it (SAFETY-74).

### Cases

- **MAINTENANCE-18** Bootwright MUST accept only a case that the
  implementation declares, with its vendor procedure, checks and completion
  evidence. It MUST observe that completion evidence before
  `maintenance resume` records the new inventory.

| Case | What every implementation asks | Completion evidence |
| --- | --- | --- |
| A member that carries workloads | Check local data, disruption limits and capacity. Drain it, or prove its isolation. | New hardware and member identity, placement and workloads. The old membership is retired explicitly. |
| A member with a vote | Only a single loss with quorum. | Independent verification of the new member. Loss of quorum enters [disaster recovery](recovery.md). |
| A data disk | Map all data on it to its host and persistent device ids. Review capacity, encryption, shared devices and automatic disk selection. | Safety before the irreversible removal, then recovery, placement and client I/O. |
| Several failures, or a returning server | Calculate quorum, failure domains, capacity and fencing again after each change. Quarantine returning identities. | Each change on its own. Stop for vendor recovery if another change could lose data or quorum. |

- **MAINTENANCE-19** Loss of the host that first formed a cluster MUST NOT
  lead Bootwright to form that cluster again.
