# Safety

- **Area:** `safety` (rules `SAFETY-n`, codes `safety.*`)
- **Owns:** Authorization to change native objects, ownership proof, claims, holds and
  consent for sensitive effects
- **Related:** [plan](plan.md), [machines](../base/machines.md), [destroy](destroy.md),
  [cli](../cli/cli.md)

## Model

| Concept | Meaning |
| --- | --- |
| context id | A random id (`ctx-` and 32 hex digits). `context init` makes it. One part of the ownership proof. |
| owner mark | The context id, put on a native object when Bootwright creates it. |
| ownership proof | The evidence in the table below. A mark without a record requires verified take-back. |
| take back | Record again a thing that carries this context's owner mark and has no record. It is a `trust` effect. |
| claim | A record in the area that all contexts on the controller share, saying that one context drives one physical machine. |
| hold | A record that one command is working on one object right now. |
| intent record | A durable record written before every effect. It identifies the request and everything the effect touches. |
| sensitive effect | An effect of class `data-loss` or `trust`. |
| acceptance id | Twelve hex digits that name the exact sensitive effects of one plan in one context. |

A name never proves ownership. Two contexts can declare the same names, for
example a lab context that uses a clone of the production `blueprint`.
`context init` makes the context id and never writes it to Git
([state](state.md)), so a lab context never owns what production built.

## Ownership proof

Each domain file has its own table, with one row for each of its native
objects. This table gives the rule that every row follows.

| Native object | Proof | What absent means |
| --- | --- | --- |
| A thing that can carry a mark: a virtual machine, an installed RHEL system, an OpenShift cluster, a Ceph cluster, a pool, a hand-off object, a placed Secret. | The owner mark with this context id and the matching recorded native id (UUID, FSID or cluster id). Without a record, follow [taking back](#taking-back) first. | The vendor tool answers that no thing with the recorded native id exists. Without a record: none with the expected name or place. |
| A thing that cannot carry a mark: a registration, a Ceph user that Bootwright creates itself (`CephClient`). | The native id that Bootwright recorded when it created the thing. | The vendor tool answers that the recorded native id does not exist. |
| A thing that a playbook creates outside a cluster, for example the Ceph users of `fdf-external-ceph`. | The mark that the playbook sets from `bw.addonRun.id` ([packages](../gitops/packages.md)). | The package decides. |
| A Kubernetes resource of a step folder. | Before transfer, a recorded creation or authorized update with matching cluster id and resource UID. After transfer, [engine evidence](../gitops/engine.md) and explicit [retirement](destroy.md) are required for removal. Cluster ownership alone grants no rights over individual contents. | A successful lookup in the verified cluster proves absence of the recorded resource. A replacement UID conflicts. |
| A physical machine. | Never owned, because Bootwright does not create it. It is declared, identified by the hardware identity read at the first contact, and claimed. Bootwright owns the system that it installs on it. | Never absent. After its system is removed, the machine is released: the claim is dropped and the machine stays. |
| A `provided` Machine. | Not owned. Bootwright reaches it and runs add-ons on it. | Never absent. Bootwright drops only its own records of it. |

## Rules

### Ownership

- **SAFETY-1** Bootwright MUST change or remove a native object only when the
  observation right before the effect shows that the ownership proof of its
  kind holds; a name, a place or an address never counts as proof.
- **SAFETY-7** When Bootwright creates a native object it will own that can carry a mark,
  it MUST create it with the owner mark of its context.
- **SAFETY-2** When an observation finds a native object with the expected
  name or place whose ownership proof does not hold, Bootwright MUST report it
  as `foreign` and MUST NOT change, adopt or remove it.
- **SAFETY-3** When an observation gives no answer (no connection, a timeout,
  no permission, or an answer that does not make sense), Bootwright MUST treat
  the state as `unknown` and MUST NOT treat it as `absent`.
- **SAFETY-8** If an object is `foreign` or `unknown`, Bootwright MUST block
  that object; [plan](plan.md) stops what needs it.

How an answer becomes `foreign` and what a blocked object stops are in
[plan](plan.md). A thing that carries this context's mark but has another
native id than its record is `foreign`. This happens, for example, with a
virtual machine cloned from a template that was made from an owned virtual
machine.

### Taking back

- **SAFETY-9** When an observation finds a thing that carries this context's
  owner mark and has no record, Bootwright MUST verify its native identity
  and provenance before proposing a `trust` effect to take it back. Exclude
  transferred and detached objects. A conflicting identity stays foreign.
- **SAFETY-10** While a take back is not accepted, Bootwright MUST NOT change
  or remove the thing.
- **SAFETY-11** When a take back is accepted, Bootwright MUST record the
  thing with its native id before any other effect on it.

A marked thing without a record exists after `recovery restore`, or on a new
controller that has no backup. [state](state.md) says what comes back for each
kind, and how `recovery reconstruct --from-git` takes its context id.

### Physical machines and disks

- **SAFETY-12** Bootwright MUST reject duplicate [physical inventory](../base/machines.md#baremetalhost)
  identities, multiple claims on one host and conflicting disk or MAC
  identities in a blueprint before any change. Resolve `hostRef` before
  comparing Machines.
- **SAFETY-13** Before its first effect on a physical machine, Bootwright MUST
  record a claim on the machine's BMC endpoint and system UUID in the area
  that all contexts on the controller share.
- **SAFETY-14** If another context on the controller holds a claim on the
  BMC endpoint or the system UUID of a Machine, Bootwright MUST block that
  Machine before any effect, power commands included.
- **SAFETY-15** When `destroy` or `forget` drops the records of a physical
  Machine, Bootwright MUST release its claim.
- **SAFETY-16** Before an effect through the BMC of a Machine, Bootwright MUST
  check that the BMC reports the recorded system UUID and MAC set, or, before
  the first record, the declared MAC set.
  [hardware]
- **SAFETY-6** Before an effect that overwrites or erases a disk, Bootwright
  MUST prove the identity of the machine and of the disk from the recorded
  identifiers: for a physical machine, the system UUID and the full set of
  MAC addresses, then the serial number or WWN and the size of the disk; for
  a virtual machine, the native id of the machine and of the disk that its
  provider recorded ([providers](../base/providers.md)).
  [hardware]
- **SAFETY-17** Bootwright MUST name each target disk to the component that
  writes it only by serial number or WWN, with its size. Where the vendor tool
  takes only a path, Bootwright MUST give the stable path that is made from
  the serial number or WWN (`/dev/disk/by-id/...`), never a kernel name such
  as `/dev/sdb`, and MUST check the size of the disk at that path right
  before the write.
- **SAFETY-18** If the component that writes a disk finds, right before its
  first write, no disk that matches the given identity, it MUST stop and MUST
  NOT write to any disk.
  [hardware]

The erase itself, its methods and its read-back belong to
[machines](../base/machines.md).

### Consent

An ordinary change is accepted by answering the question, by `--yes`, or by a
matching `--accept`. A sensitive effect needs more.

- **SAFETY-4** Bootwright MUST do a sensitive effect only after the operator
  has accepted the acceptance id of the plan; `--yes` never accepts a
  sensitive effect.
- **SAFETY-19** Bootwright MUST make the acceptance id from the first 12 hex
  digits of the SHA-256 of a canonical encoding of the context id, command,
  resolved scope, selected recovery point or disposition, and the ordered
  list of sensitive effects with their target identities and inputs.
- **SAFETY-20** Each sensitive effect in that list MUST name its class, its
  object and the identity it acts on. For [changed content](../trust/trust.md),
  include the reference, previous and proposed identities (both digests
  for digest-addressed material) and every affected consumer in the
  displayed effect and the acceptance id. Never include secret bytes.
- **SAFETY-21** Bootwright MUST show every sensitive effect of a plan, with
  its class, and the acceptance id, before it asks.
- **SAFETY-22** If the id given with `--accept` does not match the plan's
  sensitive effects, Bootwright MUST refuse the command with
  `safety.acceptance-required` before any change.
- **SAFETY-23** Bootwright MUST NOT let an acceptance select a target or relax
  any check.
- **SAFETY-24** With `--dry-run`, Bootwright MUST show the same sensitive
  effects and acceptance id that the command would act on, and change
  nothing.

A wrong id typed at the question is the answer no ([cli](../cli/cli.md)).
`forget` and `recovery reconstruct --from-git` take the id only at the question, and
[cli](../cli/cli.md) refuses them when they are unattended.

Because the id covers the context id, an id from a lab context never accepts
the same effects in production. Because it covers native identities, an id
stops working after the hardware behind a name changes. To work without a
person, the operator takes the id from `--dry-run` and passes `--accept <id>`.

### Identities first learned during execution

- **SAFETY-44** If an existing target cannot be identified read-only,
  Bootwright MUST block its dependent writes. Where discovery needs a
  media boot, offer a separately authorized `machine discover`. Review the
  exact identities before the next apply. Preview cannot start discovery.
- **SAFETY-45** Only for a new resource in the same plan, Bootwright MUST
  bind consent to its exact creation request, proved parent, generation,
  native location and intended dependent effects. Show that its new ID is
  pending. Before first use, verify and persist the provider receipt and
  link the resulting identity to that request. Require unused media proof
  for a new disk. Recheck SAFETY-6 at the write. A matching name never
  permits reuse of an existing resource.
- **SAFETY-46** After interruption, Bootwright MUST recover the same
  verified mapping or stop with `safety.unknown-state`. A changed target
  requires fresh consent. A verified receipt completing the exact accepted
  request leaves its acceptance id stable.

### Classes of sensitive effects

- **SAFETY-25** Bootwright MUST give every effect the class that this table
  and the owning domain file state, and MUST NOT take a class from a package.

| Class | Effects |
| --- | --- |
| `data-loss` | Overwriting or erasing a disk. An OS install on a disk is one. |
| `data-loss` | Removing content that the desired state and Git cannot create again: a cluster, a pool, a bucket, a file system, an RBD image, the disks of a virtual machine, registry content, the content of the Git server. |
| `data-loss` | Removing an add-on run from a living cluster when it has a `k8s` step or a placed Secret. The effect names the add-on run and the cluster. |
| `data-loss` | Ending a credential that was given to a holder outside the plan. |
| `data-loss` | Replacing a [fleet route](../gitops/fleet.md) on a verified change of active hub. |
| `data-loss` | Every `undo` playbook of a package. |
| `data-loss` | Every `forget`. |
| `data-loss` | `git publish --force`; a `git import` that makes commits unreachable; `git delete` of a copy that has commits the server lacks. |
| `data-loss` | Removing the managed Git server after its last sync back failed. |
| `data-loss` | `context delete`. |
| `trust` | A host key that `machine trust` records, new or changed; a new or changed declared exception to TLS verification; a Secret placed where it was not placed before. Host keys that Bootwright makes for its own install are not an effect. |
| `trust` | A non-default source added or changed, or changed content under a recorded reference even at a trusted endpoint. A package with conflicting bytes still fails [trust checks](../trust/trust.md). |
| `trust` | New or wider direct delivery rights, a package transfer, widening a bucket policy or repairing Git access. |
| `trust` | Creating or widening a GitOps project grant, including a new target, source, namespace, kind or administrative role. |
| `trust` | Taking back a marked thing that has no record. |
| `trust` | `recovery restore`, `recovery reconstruct --from-git`, replacement of a Git writer, resumption of branch tracking after recovery, or transfer to an external owner during detach. |
| `data-loss` | Displacing credentials or records, selecting an older recovery point, accepting uncovered changes or unrecoverable data, or removing externally managed contents with a cluster. |

Each domain file lists its own effects with their class and links here.

### Power

- **SAFETY-26** Before a step inserts media, writes firmware or boots an
  installer, Bootwright MUST prove that the Machine is off.
  [hardware]
- **SAFETY-27** In a step, Bootwright MUST NOT power off a Machine unless its
  system was installed by Bootwright (`install`) or by an installer that
  Bootwright booted (`clusterInstalled`), or the Machine is a virtual machine
  that the plan removes.
- **SAFETY-28** Bootwright MUST NOT power off, install, erase or remove a
  `provided` Machine.
- **SAFETY-29** When Bootwright powers on a Machine for a short task, it MUST
  leave the Machine in the power state that it found, or report that the
  Machine stays on.

### The controller

- **SAFETY-30** Bootwright MUST refuse, before any change, a step or a command
  that would install, erase, remove, power, change the media of or reset the
  BMC of the controller host, the Machine with `spec.access.local`
  ([machines](../base/machines.md)).
- **SAFETY-31** Bootwright MUST treat as the controller host also every
  Machine whose recorded or observed system UUID or MAC address equals one of
  the controller host's own.

### One command at a time on an object

Independent work can run concurrently. Holds cover the actual resources
that each step uses, including effects on another target.

- **SAFETY-5** Bootwright MUST NOT let two commands act on the same object at
  the same time; the second command reports the object as busy and never
  waits.
- **SAFETY-32** Every changing command MUST hold each object that it acts on,
  from before its first effect on that object until its last one ends. Under
  the holds, recheck ownership, dependencies and sensitive targets. A
  changed target invalidates the accepted effect.
- **SAFETY-33** If another command holds an object, Bootwright MUST block that
  object with `safety.object-busy`.
- **SAFETY-34** Bootwright MUST NOT take a hold for `git update`,
  `secret set`, `secret generate`, `catalog ... add`, `git sync` or the
  sync timer, because they only add input.
- **SAFETY-35** While an operation runs in the context, Bootwright MUST
  refuse `recovery backup`, `recovery restore`, `context delete`,
  `git publish`, `git import`, `git delete` and
  `secret rekey`.
- **SAFETY-36** Bootwright MUST record with each hold the command that holds
  it.
- **SAFETY-37** When the process of a holding command is gone, the next
  command that meets the hold MUST release it and record as `unknown`, until
  it is observed, every step that the gone command had started.

A command on a single held object ends without acting. A running operation
keeps the commits and Secret versions that it pinned at its start (`PLAN-1`),
so new input never changes it.

- **SAFETY-38** Bootwright MUST serialize users of a shared BMC, disk,
  media slot or mutable credential, including steps in the same operation.
  Use the shared native identity even when the consumers have different
  targets. Hold it from observation through verification and recording.
  See [PACKAGES-46](../gitops/packages.md#the-default-add-ons).

### Unfinished work

Before dispatching a remote write, record the operation, request, attempt
and approval pin. If completion is uncertain, require the independent
operator to check the native job, queued work and remote descendants.
While any may still execute, keep the attempt blocked. Once stopped, place
a root-owned proof at `/etc/bootwright/stopped/<owner>/<step hash>.json`.
The filename uses SHA-256 of the JSON-encoded step ID. Include `context`,
`step`, `operation`, `attempt`, `request`, `pin`, `stopped` set to true,
`checked` and `expires`. The proof lasts at most 15 minutes and applies
only to this attempt. A fresh native observation must still authorize any
retry. For interrupted removal or detachment, use the recorded
`retirementAttempt` and `retirementPin` in the proof's `attempt` and `pin`
fields. Keep the provisioning attempt intact. A stop proof grants no
ownership or permission to erase.

- **SAFETY-39** A step whose last attempt did not end cleanly MUST NOT act
  until an observation proves that nothing of that attempt still works: no
  local process, no open task at the provider, no remote worker.
- **SAFETY-40** Before every effect, Bootwright MUST record the exact
  [intent](plan.md), including disk identities for OSD creation.
  If the effect cannot be proved afterwards, keep it unknown.
- **SAFETY-41** A clean-up of half-done work MUST touch only what its intent
  record names.

### No bypass

- **SAFETY-42** Bootwright MUST NOT offer a flag that skips or relaxes a
  safety rule.
- **SAFETY-43** Bootwright MUST end an `unknown` state only with an
  observation that gives an answer, never because of time, an acceptance or a
  new Bootwright build.

`git publish --force` forces Git history under the acceptance id. It
skips no safety rule.

## Scenarios

### SAFETY-S1 A lab context finds the production virtual machines

Proves: SAFETY-1, SAFETY-2, SAFETY-8.

- Given a context `lab` on another controller, whose `blueprint` is a clone
  of the production one
- And its provider `kubevirt-ocp-east` reaches the same host cluster as
  production
- When the operator runs `bootwright apply` in `lab`
- Then the observation finds the virtual machine `hub-east-master-01`, with
  the owner mark of the production context
- And Bootwright reports it with `safety.foreign` and blocks `hub-east` and
  everything that needs it
- And it changes nothing on that virtual machine

### SAFETY-S2 An unattended install after a disk was replaced

Proves: SAFETY-4, SAFETY-19, SAFETY-20, SAFETY-22.

- Given the system on `ceph-dc1-03` was lost, and `bootwright apply --dry-run`
  showed the install on its root disk as a `data-loss` effect with the
  disk's serial number and the acceptance id `3f9a1c0b2e7d`
- And then the root disk was replaced, and the operator declared the new
  serial number with `git update`
- When a pipeline runs `bootwright apply --accept 3f9a1c0b2e7d`
- Then the plan's list of sensitive effects names the new serial number
- And Bootwright refuses with `safety.acceptance-required` before any change
- And `--yes` without `--accept` would be refused the same way

### SAFETY-S3 A BMC that does not answer

Proves: SAFETY-3, SAFETY-8, SAFETY-39.

- Given the last install of `ceph-dc2-02` ended `unknown`
- When the operator runs `bootwright apply` and the BMC of `ceph-dc2-02`
  times out
- Then Bootwright keeps the state `unknown` and reports
  `safety.unknown-state`
- And it does not install the machine again
- And `ceph-stretch` and what needs it are blocked, while the installs of
  `ocp-east` and `ocp-west` continue
- And the command ends with exit code 1

### SAFETY-S4 A second command during an apply

Proves: SAFETY-5, SAFETY-33, SAFETY-34, SAFETY-35.

- Given an `apply` that is installing the six data machines of `ceph-stretch`
- When the operator runs `bootwright machine power stop --name ceph-dc1-01`
- Then that command reports `safety.object-busy` and ends without acting
- When the operator runs `bootwright secret set --name gitlab-root-password`
- Then the value is stored, and the running apply keeps its pinned version
- When the operator runs `bootwright recovery backup --output-file b.enc`
- Then it is refused with `safety.context-busy`

### SAFETY-S5 Two contexts declare one server

Proves: SAFETY-12, SAFETY-13, SAFETY-14.

- Given a context `prod` that has installed `ceph-dc1-01` and claimed it
- And a context `lab` on the same controller that declares a Machine with the
  same BMC endpoint
- When the operator runs `bootwright apply` in `lab`
- Then `lab` blocks that Machine with `safety.claimed-elsewhere` before any
  power or media effect
- And if one `blueprint` declared that BMC endpoint twice, Bootwright would
  refuse it with `safety.duplicate-hardware`

### SAFETY-S6 The installer finds another disk

Proves: SAFETY-6, SAFETY-17, SAFETY-18.

- Given the root disk of `ocp-east-02` is declared by serial number
- And someone replaced that disk with another disk of the same size
- When the installer of `ocp-east` checks the disk right before its first
  write
- Then it finds no disk with that serial number and size, and it stops
- And it writes no disk
- And Bootwright reports `safety.identity-mismatch` and blocks `ocp-east`

### SAFETY-S7 Taking back after a restore

Proves: SAFETY-9, SAFETY-10, SAFETY-11.

- Given a context that was restored from a backup older than its last
  operation
- And the pool `fdf-hub-west-rbd` carries the context's owner mark but has no
  record
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then the plan shows "take back CephPool fdf-hub-west-rbd" as a `trust`
  effect, with its native id
- And the pool is not changed until the operator accepts the acceptance id
- And after the acceptance Bootwright records the pool and compares its
  request

### SAFETY-S8 Two external exports against one Ceph cluster

Proves: SAFETY-32, SAFETY-39, SAFETY-40, SAFETY-38, PACKAGES-46.

- Given two binding targets that use the same recorded Ceph FSID
- When the first export loses its worker connection
- Then the second cannot change credentials while the first may still run
- And a repeated command observes the first intent before attempting another export

### SAFETY-S9 A changed artifact at the same trusted address

Proves: SAFETY-19, SAFETY-20, SAFETY-22, SAFETY-25.

- Given a reviewed plan and a changed image digest at its trusted source
- When a fresh operation resolves that reference
- Then consent lists both digests and consumers, and the old id fails
- And a pinned continuation cannot accept a different digest

### SAFETY-S10 Identity after creation

Proves: SAFETY-6, SAFETY-19, SAFETY-24, SAFETY-44, SAFETY-45, SAFETY-46.

- Given a new VM and an existing host whose disk needs an inventory boot
- When the operator previews the plan
- Then the VM creation and new disk write have linked identities and the
  existing host needs discovery before approval
- After losing the VM creation reply, retry observes the same task
- A different disk or a missing receipt stops the write

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `safety.isolation-required` | blocked | Independent proof of exclusive control is missing for a disk or a replacement controller. | Verify disk identity and isolation or fence the former controller. Renew the relevant evidence and review the plan again. |
| `safety.acceptance-required` | refused | SAFETY-4, SAFETY-22: the plan has sensitive effects and no matching acceptance id was given. | Run the command with `--dry-run` and review the sensitive effects. Then run it again and type the id, or pass `--accept <id>`. |
| `safety.context-busy` | refused | SAFETY-35: an operation runs, and this command changes what every operation rests on; also `controller install` while an operation runs in any context, and any operation, `controller install` or `controller uninstall` while `controller install` or `controller uninstall` works ([controller](../base/controller.md)). | Wait until `bootwright status` shows no running operation and no `controller install` or `controller uninstall` works, then run the command again. |
| `safety.object-busy` | blocked | SAFETY-5, SAFETY-33: another command holds the object. | Find the holding command with `bootwright status`. Run the same command again after it ends. |
| `safety.claimed-elsewhere` | blocked | SAFETY-14: another context on this controller drives the physical machine. | Run `destroy` or `forget` for the Machine in the context that claims it, or remove the Machine from this `blueprint`. |
| `safety.foreign` | blocked | SAFETY-2: a thing with the expected name exists, and its ownership proof does not hold. | Find its owner. Remove it with its owner's tools, or change the declared name or place. Then run `bootwright apply` again. |
| `safety.unknown-state` | blocked | SAFETY-3, SAFETY-37, SAFETY-39: an observation gave no answer. | Restore access to the BMC, API or host that the message names, then run the same command again. If the thing is gone for good, run `bootwright forget --kind <K> --name <n>`. |
| `safety.identity-mismatch` | blocked | SAFETY-6, SAFETY-16, SAFETY-18: a machine or a disk is not the recorded one. | Check the hardware. For a replaced disk, declare its new serial number or WWN with `bootwright git update`, then run `bootwright apply`. For a replaced machine, follow the replacement path in [destroy](destroy.md). |
| `safety.duplicate-hardware` | refused | SAFETY-12: duplicate inventory identity, host claim, MAC address or disk identifier. | Correct the input files so that each identity is declared once, commit them with `bootwright git update`, then run the command again. |
| `safety.machine-on` | blocked | SAFETY-26, SAFETY-27: a step needs a Machine off, or needs the guests on a network or trunk off, and Bootwright may not or could not power them off. | Run `bootwright machine power stop --name <m>` for each Machine that the message names, or power it off by its own means when the message says Bootwright may not. Then run the same command again. |
| `safety.controller-target` | refused | SAFETY-30, SAFETY-31: a step or command would install, erase, remove, power, change the media of or reset the BMC of the controller host. | Remove the controller from the selection, or correct its Machine declaration. Then run the command again. |
| `safety.power-left-on` | note | SAFETY-29: Bootwright could not put a Machine back in the power state it found. | Power the Machine off by its own means if it must be off; Bootwright leaves it on. |
