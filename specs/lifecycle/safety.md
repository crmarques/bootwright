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
| claim | A record in the area that all contexts on the controller share, saying that one context drives one physical machine, through its BMC or over SSH as a `provided` Machine. |
| hold | A record that one command is working on one object right now. |
| intent record | A durable record written before every effect. It identifies the request and everything the effect touches. |
| sensitive effect | An effect of class `data-loss` or `trust`. |
| acceptance id | Twelve hex digits that name the pins, the scope and the exact sensitive effects of one plan in one context. |
| protected evidence file | A root-owned JSON file under `/etc/bootwright` that attests a check done outside Bootwright. |

A name never proves ownership. Two contexts can declare the same names, for
example a lab context that uses a clone of the production `blueprint`.
`context init` makes the context id and never writes it to Git
([state](state.md)), so a lab context never owns what production built.

## Ownership proof

Each domain file has its own table, with one row for each of its native
objects. This table gives the rule that every row follows.

| Native object | Proof | What absent means |
| --- | --- | --- |
| A thing that can carry a mark: a virtual machine, an installed RHEL system, an OpenShift cluster, a Ceph cluster, a pool, a hand-off object, a placed Secret. | The owner mark with this context id and the matching recorded native id (UUID, FSID or cluster id). Without a record, follow [taking back](#taking-back) first. After an interrupted creation, the proof of `SAFETY-59`. | The vendor tool answers that no thing with the recorded native id exists. Without a record: none with the expected name or place. |
| A thing that cannot carry a mark: a registration, a Ceph user that Bootwright creates itself (`CephClient`). | The native id that Bootwright recorded when it created the thing. | The vendor tool answers that the recorded native id does not exist. |
| A thing that a playbook creates outside a cluster, for example the Ceph users of `fdf-external-ceph`. | The mark that the playbook sets from `bw.addonRun.id` ([packages](../gitops/packages.md)). | The package's read-only observer proves absence ([PACKAGES-19](../gitops/packages.md)); without that proof the answer is `unknown`. |
| A Kubernetes resource of a step folder. | Before transfer, a recorded creation with matching cluster id and resource UID. An object that Bootwright updated but did not create is never deleted, only reported ([DESTROY-27](destroy.md)). After transfer, [engine evidence](../gitops/engine.md) and explicit [retirement](destroy.md) are required for removal. Cluster ownership alone grants no rights over individual contents. | A successful lookup in the verified cluster proves absence of the recorded resource. A replacement UID conflicts. |
| A physical machine. | Never owned, because Bootwright does not create it. It is declared, identified by the hardware identity read at the first contact, and claimed. Bootwright owns the system that it installs on it. | Never absent. After its system is removed, the machine is released: the claim is dropped and the machine stays. |
| A `provided` Machine. | Not owned. Bootwright reaches it, claims the server behind an SSH login (SAFETY-58) and runs add-ons on it. | Never absent. Bootwright drops only its own records of it and its claim. |

## Rules

### Ownership

- **SAFETY-1** Bootwright MUST change or remove a native object only when the
  observation right before the effect shows that the ownership proof of its
  kind holds; a name, a place or an address never counts as proof.
- **SAFETY-7** When Bootwright creates a native object it will own that can carry a mark,
  it MUST set the owner mark of its context in the creating call or, where
  the vendor tool cannot set it there, in its next call on the object,
  before it records the step `done` (`SAFETY-59`).
- **SAFETY-59** An interruption at any point of the creation of a native
  object that can carry a mark MUST leave the object absent or provably this
  context's. The proof is the owner mark that the creating call set or,
  where the vendor tool cannot set it in that call, a native id that the
  intent record (`PLAN-11`) held before the call; a name or a place is
  neither (`SAFETY-1`). The next observation never answers `foreign` for
  such an object.
- **SAFETY-2** When an observation finds a native object with the expected
  name or place whose ownership proof does not hold, Bootwright MUST report it
  as `foreign` and MUST NOT change, record as its own or remove it.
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

A take back is a `record` decision ([plan](plan.md)). Its `trust` effect
names the object, its native id, the owner mark and the operation that the
mark names as the creator. The acceptance records that operation as the
creator of the thing. Without a record, a `present` answer for a step that
creates or changes native objects counts as `foreign` unless the driver
proves the mark (SAFETY-2). A driver that cannot read the creator from the
mark keeps the answer `foreign`.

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
  A direct pre-install action reserves the same hardware until the
  matching apply takes the claim or the unused context is deleted.
  This reservation proves no OS ownership and grants no erase authority.
- **SAFETY-14** If another context on the controller holds a claim on the
  BMC endpoint, the system UUID or a MAC address of a Machine, Bootwright
  MUST block that Machine before any effect, power commands included. A
  claim through a BMC and a claim over SSH (SAFETY-58) conflict the same way,
  whichever came first.
- **SAFETY-15** When `destroy` or `forget` drops the records of a physical
  Machine or of a `provided` Machine reached over SSH, Bootwright MUST
  release its claim.
- **SAFETY-16** Before an effect through the BMC of a Machine, Bootwright MUST
  check that the BMC reports the recorded system UUID and MAC set, or, before
  the first record, the declared MAC set.
  [hardware]
- **SAFETY-58** Before the first `apply` effect on a `provided` Machine
  reached over SSH, or on anything that it hosts, Bootwright MUST read over
  that login, changing nothing on the host, the permanent MAC address of each
  network interface that a device backs, and the system UUID when the
  firmware reports a set one. It MUST record them as the claim of the Machine
  in the shared area of SAFETY-13 before the step is recorded, and record the
  claim digest beside the host key that identifies the Machine. A `done`
  record of the Machine without its claim digest MUST block the Machine as
  unknown, before any read or effect. A host that
  cannot report its interfaces in full, or reports neither a MAC address nor
  a UUID, MUST block the Machine as unknown. A reading that differs from the
  recorded claim MUST block it with `safety.identity-mismatch`. The read and
  the claim change nothing else on the machine (DEC-79). `machine enroll`
  changes only the login and takes no claim. A `provided` Machine with
  `access.local` is the controller (SAFETY-30) and takes no claim.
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
  digits of the SHA-256 of a canonical encoding of exactly these fields, in
  this order: the context id; the command path; the resolved scope,
  including `--with-bindings`; the selected recovery point or disposition;
  the pinned commit of `blueprint`; the pinned commit of every GitOps
  repository that the plan uses, by repository name; the operation id that
  the command continues or replans, when it has one; the controller tools
  that the plan runs; the operation that it supersedes
  ([DESTROY-55](destroy.md)), when it has one; the admitted controller review
  of a recovery, when it has one; and the ordered list of sensitive effects,
  each with the class, object and identities that SAFETY-20 names.
- **SAFETY-20** Each sensitive effect in that list MUST name its class, its
  object and the identity it acts on. For [changed content](../trust/trust.md),
  include the reference, previous and proposed identities (both digests
  for digest-addressed material) and every affected consumer in the
  displayed effect and the acceptance id. Never include secret bytes.
- **SAFETY-21** Bootwright MUST show every sensitive effect of a plan, with
  its class, and the acceptance id, before it asks.
- **SAFETY-22** If the id given with `--accept` does not match the plan's
  acceptance id, Bootwright MUST refuse the command with
  `safety.acceptance-required` before any change.
- **SAFETY-23** Bootwright MUST NOT let an acceptance select a target or relax
  any check.
- **SAFETY-24** With `--dry-run`, Bootwright MUST show the same sensitive
  effects and acceptance id that the command would act on, and change
  nothing.
- **SAFETY-47** For a command that takes `--accept`, Bootwright MUST show an
  acceptance id for every plan that changes something, with or without
  sensitive effects.
- **SAFETY-48** Bootwright MUST take `--accept <id>` as the acceptance of a
  plan whose acceptance id equals `<id>`, with or without sensitive effects.
  `--yes` accepts only a plan without sensitive effects (SAFETY-4).

A wrong id typed at the question is the answer no ([cli](../cli/cli.md)).
The attended-only commands and flags of [CLI-31](../cli/cli.md) take the id only at the question, and
[cli](../cli/cli.md) refuses them when they are unattended.

Because the id covers the context id, an id from a lab context never accepts
the same effects in production. Because it covers native identities, an id
stops working after the hardware behind a name changes. Because it covers the
pinned commits, an id from a dry run stops working when a commit is merged
into `blueprint` or a GitOps repository that the plan uses. To work without a
person, the operator takes the id from `--dry-run` and passes `--accept <id>`.
A continuation keeps the pins of its operation (`PLAN-1`), so a new commit
does not change its id.

### Identities first learned during execution

- **SAFETY-44** If an existing target cannot be identified read-only,
  Bootwright MUST block its dependent writes. Where discovery needs a
  media boot, the plan holds it as a step that the dependent writes need
  ([MACHINES-33](../base/machines.md)); preview cannot start it. Where the
  approval named exact identities, the discovered target must match them
  exactly, or the dependent writes stay blocked; where it named only a
  selection rule, review the identities that discovery found before the
  writes.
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
  states, and MUST NOT take a class from a package. Where this table and a
  domain file differ, the stricter class applies: a sensitive class is
  stricter than an ordinary change. Where they name `data-loss` and `trust`
  for one effect, Bootwright MUST list the effect under both classes.

This table is the single index of sensitive effects. The owner file states
what each effect names.

| Class | Effects | Owner |
| --- | --- | --- |
| `data-loss` | Overwriting or erasing a disk. | [machines](../base/machines.md) |
| `data-loss` | An OS install on a disk. | [os](../base/os.md) |
| `data-loss` | The install or a `join` step of an OpenShift node on its disk. | [openshift](../base/openshift.md) |
| `data-loss` | Creating an OSD on a disk that holds no OSD of this cluster, removing an OSD for replacement, or removing a Ceph host as offline. | [ceph](../base/ceph.md) |
| `data-loss` | Removing content that the desired state and Git cannot create again: a cluster, a pool, a bucket, a file system, an RBD image, the disks of a virtual machine, registry content, the content of the Git server. | [destroy](destroy.md) |
| `data-loss` | Removing an add-on run from a living cluster when it has a `k8s` step or a placed Secret. The effect names the add-on run and the cluster. | [destroy](destroy.md) |
| `data-loss` | Removing externally managed contents with a cluster. | [destroy](destroy.md) |
| `data-loss` | Direct ejection of physical media without a Bootwright receipt. Include the Machine, hardware identity and SHA-256 of the reported media address. | [machines](../base/machines.md) |
| `data-loss` | A hard power stop or restart (`--hard`) of a Machine recorded as a member of an OpenShiftCluster or a CephCluster. The effect names the cluster. | [machines](../base/machines.md) |
| `data-loss` | Ending a credential that was given to a holder outside the plan. | [secrets](../trust/secrets.md) |
| `data-loss` | Replacing a [fleet route](../gitops/fleet.md) on a verified change of active hub. | [fleet](../gitops/fleet.md) |
| `data-loss` | Every `undo` playbook of a package. | [packages](../gitops/packages.md) |
| `data-loss` | Every `forget`. | [destroy](destroy.md) |
| `data-loss` | `git publish --force`; a `git import` that makes commits unreachable; `git delete` of a copy that has commits the server lacks. | [git](../gitops/git.md) |
| `data-loss` | Removing the managed Git server after its last sync back failed. | [destroy](destroy.md) |
| `data-loss` | `context delete`. | [state](state.md) |
| `data-loss` | Displacing credentials or records with `recovery restore --replace`. | [state](state.md) |
| `data-loss` | Selecting an older recovery point, or accepting uncovered changes or unrecoverable data in a recovery. | [state](state.md) |
| `trust` | A host key that `machine trust` records, new or changed. Host keys that Bootwright makes for its own install are not an effect. | [trust](../trust/trust.md) |
| `trust` | A new or changed declared exception to TLS verification. | [trust](../trust/trust.md) |
| `trust` | A new or changed CA bundle that verifies an endpoint, including a new version of a `caBundle` Secret. The effect names the old and new fingerprints and every affected endpoint. | [trust](../trust/trust.md) |
| `trust` | A Secret placed where it was not placed before. | [secrets](../trust/secrets.md) |
| `trust` | A non-default source added or changed, or changed content under a recorded reference even at a trusted endpoint. A package with conflicting bytes still fails [trust checks](../trust/trust.md). | [trust](../trust/trust.md) |
| `trust` | The first run in this context of a package identity (name, version and SHA-256) that the build does not ship, or a binding whose package identity changes. The effect lists the package's `localhost` plays. | [trust](../trust/trust.md) |
| `trust` | New or wider direct delivery rights, or a package transfer. | [engine](../gitops/engine.md) |
| `trust` | Creating or widening a GitOps project grant, including a new target, source, namespace, kind or administrative role. | [engine](../gitops/engine.md) |
| `trust` | Turning on `grantClusterAdmin` for a cluster. The effect names the cluster. | [engine](../gitops/engine.md) |
| `trust` | Creating or widening a Ceph grant: a bucket policy, `CephClient` access, NFS clients, access type or squash, NVMe-oF hosts, or SMB access. | [ceph-resources](../base/ceph-resources.md) |
| `trust` | Repairing Git access. | [secrets](../trust/secrets.md) |
| `trust` | Presenting a newer version of an access login to a continuation or a removal. The effect names the Secret, both versions and the steps. | [secrets](../trust/secrets.md) |
| `trust` | Taking back a marked thing that has no record. | [safety](#taking-back) |
| `trust` | A run of an add-on step whose package declares `trust` for a value input that the binding sets, such as moving a Machine's registration to another Satellite. The effect names the action, the target, the binding, the shown inputs and the pinned versions of the bound Secrets. | [packages](../gitops/packages.md) |
| `trust` | Recording an external Git server as lost during `recovery activate --point`. The effect names the server. | [git](../gitops/git.md) |
| `trust` | `recovery restore`, `recovery reconstruct --from-git`, replacement of a Git writer, or resumption of branch tracking after recovery. | [state](state.md) |
| `trust` | Transfer to an external owner during detach. | [destroy](destroy.md) |

The catalog is shared by every context on the controller, so adding a
package to it is no effect. The `trust` gate on a package is its first run in
each context.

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
- **SAFETY-32** Every command marked C or S ([commands](../cli/commands.md)),
  except those of SAFETY-34, MUST hold each object that it acts on,
  from before its first effect on that object until its last one ends. Under
  the holds, recheck ownership, dependencies and sensitive targets. A
  changed target invalidates the accepted effect.
- **SAFETY-33** If another command holds an object, Bootwright MUST block that
  object with `safety.object-busy`. A command that takes the operation hold
  MUST record its process id, command, start time and, once known, its
  operation id with the hold. The refusal MUST name the holding command, its
  operation id when recorded and its start time, and MUST point to waiting or
  to `bootwright operation show --id`. If the recorded process no longer runs
  while the hold remains, the refusal MUST say that the holder is stale. It
  MUST NOT release the hold; a supervised worker may keep it.
- **SAFETY-34** Bootwright MUST NOT take a hold for `git update`,
  `secret set`, `secret generate`, `catalog ... add`, `git sync` or the
  sync timer, because they only add input.
- **SAFETY-35** While an operation runs in the context, Bootwright MUST
  refuse `recovery backup`, `recovery restore`, `context delete`,
  `git publish`, `git import`, `git delete` and
  `secret rekey`.
- **SAFETY-37** A hold MUST end when its command releases it or, if that
  command is gone, when the last process that the command left behind ends.

A command on a single held object ends without acting. A running operation
keeps the commits and Secret versions that it pinned at its start (`PLAN-1`),
so new input never changes it.

- **SAFETY-38** Bootwright MUST serialize users of a shared BMC, disk,
  media slot or mutable credential, including steps in the same operation.
  Use the shared native identity even when the consumers have different
  targets. Hold it from observation through verification and recording.
  See [PACKAGES-46](../gitops/packages.md#the-default-add-ons).

### Protected evidence files

Some steps need a fact that Bootwright cannot observe itself, for example
that a former hub is fenced or that a remote worker has stopped. A root
administrator checks it outside Bootwright and attests it in a protected
evidence file. Each owner gives each of its kinds one numbered rule that
names the path, cites this section and states the maximum lifetime and the
diagnostic, plus a field table. A path holds the context id as
`<context-id>`.

| Directory under `/etc/bootwright` | What a file attests | Owner |
| --- | --- | --- |
| `inventory` | The blank-disk inspection of a Machine's root disk. | [machines](../base/machines.md) |
| `joins` | A node's client or serving certificate request. | [openshift](../base/openshift.md) |
| `reviews` | The review of a Git publication. | [compatibility](../gitops/compatibility.md) |
| `closures` | Branch protection restored after a publication exception. | [compatibility](../gitops/compatibility.md) |
| `engine-upgrades` | The review of an engine upgrade. | [engine](../gitops/engine.md) |
| `fleets` | One active hub, the fencing of the former hub and its recovery. | [fleet](../gitops/fleet.md) |
| `releases` | Vendor support and payloads of a release for a new installation. | [versions](../gitops/versions.md) |
| `retirements` | The review of a cluster or a direct retirement. | [destroy](destroy.md) |
| `replacements` | The checks of one member replacement phase. | [maintenance](maintenance.md) |
| `stopped` | That an earlier attempt of a step no longer works, when Bootwright cannot prove it itself (SAFETY-61). | [safety](#unfinished-work) |
| `recoveries` | Fencing or isolation for a recovery activation. | [state](state.md) |
| `reconstruction` | Isolation of the former controller for a reconstruction. | [state](state.md) |
| `services` | Overlap of a changed service credential. | [secrets](../trust/secrets.md) |
| `authorities` | A phase of a CA rollout. | [secrets](../trust/secrets.md) |
| `rotations` | A Git management credential rotation. | [secrets](../trust/secrets.md) |
| `repairs` | A read-only Git access repair. | [secrets](../trust/secrets.md) |

- **SAFETY-49** Before it uses a protected evidence file, Bootwright MUST
  check that the file is a regular file of at most 1 MiB, owned by root,
  with no group or other write permission; that no component of its path is
  a symbolic link; and that every parent directory is owned by root with no
  group or other write permission. It MUST decode the file as one JSON
  object with no unknown member and no trailing data. A file that fails a
  check counts as missing.
- **SAFETY-50** Bootwright MUST admit a protected evidence file only when
  its `context` is the context id, its subject fields match the exact
  subject that Bootwright is about to act on, `checked` and `expires` are
  RFC 3339 times, `checked` is not in the future, the current time is
  before `expires`, and `expires` is at most the owner's maximum lifetime
  after `checked`. Where the owner states no lifetime, it is 15 minutes.
  A kind whose owner states that it has no `expires`, the
  [closure](../gitops/compatibility.md#closure-file), lasts until it is
  replaced, and a file of that kind with an `expires` is invalid.
- **SAFETY-51** `expires` MUST limit admission only. Every later recheck
  of the same file in the same operation MUST find a file with the same
  SHA-256 digest of its bytes as the admitted one, never only the same
  decoded fields. A missing or changed file stops
  progress with the owner's diagnostic; an expiry after admission does not.
- **SAFETY-52** Bootwright MUST NOT read a secret value from a protected
  evidence file. A credential that a check needs comes from the keyring
  ([secrets](../trust/secrets.md)).
- **SAFETY-53** Bootwright MUST present a protected evidence file as a root
  attestation of checks done outside Bootwright, never as a native
  observation.
- **SAFETY-54** Bootwright MUST apply the file and path checks of SAFETY-49
  to the administrator inputs `/etc/bootwright/tools.json` and
  `/etc/bootwright/trust/signers/*` ([controller](../base/controller.md)), and
  `/etc/bootwright/trust/rpm/*` ([trust](../trust/trust.md)). These inputs
  have no `context`, no subject fields and no expiry, and a key file there
  is not JSON.

Whoever is root on the controller can write these files, Bootwright and its
playbooks included. Bootwright does not enforce that their author is
independent of the operator (DEC-30, DEC-102).

### Unfinished work

An attempt that did not end cleanly has two sides. Its controller-local
worker is the Bootwright process that dispatched it and every process that
process started for it: playbooks, their forks, SSH clients and tools.
Bootwright proves the end of that side itself (SAFETY-60, SAFETY-61). The
remote side, the native job, queued work and remote descendants, is
proved by the step's own observation (SAFETY-39, SAFETY-57). Work that a
daemon runs on Bootwright's request, such as a libvirt domain, a container
under podman's `conmon` or a D-Bus or systemd service, is started by the
daemon, never carries the marker, and only that observation gates it. The
proof of both sides admits the stop only for a step whose driver declares
that its observation shows its remote side stopped. A worker that
Bootwright cannot see, and the remote side of any other step, need an
administrator, who checks it and writes the stop proof of SAFETY-56. No
Bootwright command writes that file.

- **SAFETY-55** Before it dispatches a remote write, Bootwright MUST record
  the step's operation, request, attempt and approval pin.
- **SAFETY-60** In the same record, Bootwright MUST record the identity of
  the attempt's controller-local worker: the kernel boot id, the process id,
  start time and user id of the dispatching process, and a worker marker
  unique to the attempt. Every process that Bootwright starts for the
  attempt, built-in and add-on playbook runs included, MUST carry the marker
  in its environment as `BOOTWRIGHT_WORKER`. If the identity cannot be read,
  Bootwright MUST NOT dispatch.
- **SAFETY-61** Bootwright MUST find that the controller-local worker of a
  recorded attempt stopped when the boot id differs from the recorded one,
  or when the dispatching process with the recorded start time no longer
  runs and no running process carries the attempt's marker in two
  consecutive reads of the process table. When such a process still runs,
  Bootwright MUST block the step with `safety.unknown-state`, name each
  process, leave it alone and admit no stop proof file for that attempt.
  When it cannot read the environment of a process of the recorded user,
  or of any process while it does not run as root, it MUST NOT find the
  worker stopped, and only a stop proof file (SAFETY-56) can admit. A
  stopped worker admits the stop by itself only for a step whose driver
  declares that its observation shows that no remote work of the attempt
  still runs (SAFETY-39); for any other step only a stop proof file admits
  it.
- **SAFETY-56** When the last attempt of a step that dispatched a remote
  write did not end cleanly, Bootwright MUST NOT act on the step until it
  admits the stop of the attempt's worker, by SAFETY-61 or by a stop proof:
  a protected evidence file at
  `/etc/bootwright/stopped/<context-id>/<step-hash>.json`, where
  `<step-hash>` is the lowercase hex SHA-256 of the JSON-encoded step id.
  The proof follows [Protected evidence files](#protected-evidence-files),
  lasts at most 15 minutes, applies only to the recorded attempt and pin,
  and has a `checked` time no earlier than the last observation of the step.
  Without an admitted stop, Bootwright MUST block the step with
  `safety.unknown-state`.
- **SAFETY-62** A block for an unadmitted stop MUST name what is missing:
  the processes of SAFETY-61 that still run, each with its command name,
  process group and session, and the command that stops all of them; or
  the stop proof path with the recorded operation, attempt, request and pin
  when no identity is recorded, it cannot be checked or the driver does not
  observe its remote side. Its next command MUST be
  `bootwright operation resume --context <context> --id <operation>` for the
  unfinished operation.
- **SAFETY-63** When an effect fails and the observation after it does not
  show that it stopped, the step's stop MUST give the effect's own cause
  under [OUTPUT-33](../cli/output.md) and its code when it has one, and name
  `bootwright operation resume --context <context> --id <operation>` as its
  next command. That resume then reports the block of SAFETY-62.
- **SAFETY-57** An admitted stop, by SAFETY-61 or by a stop proof, MUST be
  necessary and never sufficient: after
  Bootwright admits it, a fresh native observation still decides whether
  the step may act (SAFETY-39, SAFETY-43). A stop proof grants no ownership
  and no permission to erase, and a stop proof for a removal leaves the
  recorded provisioning attempt intact.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `step` | The recorded step id. |
| `operation` | The operation id of the recorded attempt. |
| `attempt` | The recorded attempt number. For an interrupted removal or detachment, the recorded `retirementAttempt`. |
| `request` | The recorded request digest of the step. |
| `pin` | The recorded approval pin. For an interrupted removal or detachment, the recorded `retirementPin`. |
| `stopped` | `true`. |
| `checked` | RFC 3339 time of the check. |
| `expires` | RFC 3339 time, at most 15 minutes after `checked`. |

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
- Then that command reports `safety.object-busy`, names the `apply`, its
  operation id and when it started, and ends without acting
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

### SAFETY-S11 A commit merged after the dry run

Proves: SAFETY-19, SAFETY-22, SAFETY-47, SAFETY-48.

- Given `bootwright apply --kind OpenShiftCluster --name ocp-east --dry-run`
  showed ordinary changes only and the acceptance id `5d02e81c47aa`
- And then a commit that changes an input of `ocp-east` was merged into
  `blueprint`
- When a pipeline runs
  `bootwright apply --kind OpenShiftCluster --name ocp-east --accept 5d02e81c47aa`
- Then the plan pins the new commit and shows another acceptance id
- And Bootwright refuses with `safety.acceptance-required` before any change
- When the pipeline runs a new dry run and passes its id with `--accept`
- Then Bootwright starts the steps without a question

### SAFETY-S12 A stop proof does not end an unknown state

Proves: SAFETY-43, SAFETY-55, SAFETY-56, SAFETY-57.

- Given an export of `ceph-stretch` whose worker connection was lost after
  dispatch, so the step's record holds its operation, request, attempt and
  pin and the outcome `unknown`
- When the operator runs `bootwright apply` with no stop proof
- Then Bootwright blocks the step with `safety.unknown-state` and does not
  dispatch again
- When an administrator writes a matching stop proof and the operator runs
  `bootwright apply` again, and the native job observation times out
- Then the step stays `unknown` and does not act
- When the next observation shows the job ended
- Then the step acts on the recorded attempt

### SAFETY-S13 A protected evidence file that does not hold

Proves: SAFETY-49, SAFETY-50, SAFETY-51.

- Given a fleet review under `/etc/bootwright/fleets/<context-id>/` that is
  writable by its group
- When the operator runs `bootwright apply`
- Then Bootwright treats the file as missing and reports the fleet owner's
  diagnostic
- When the file is root-owned and correct but names another context id
- Then Bootwright does not admit it
- When a correct file is admitted, and an administrator replaces it with
  other content during the operation
- Then the next recheck stops progress with the owner's diagnostic
- And an admitted file that only reaches `expires` during the operation
  does not stop it

### SAFETY-S14 A step that targets the controller host

Proves: SAFETY-30, SAFETY-31.

- Given a Machine `edge-01` without `spec.access.local` whose recorded
  system UUID equals the system UUID of the controller host
- When the operator runs `bootwright apply --kind Machine --name edge-01`
- Then Bootwright refuses with `safety.controller-target` before any change
- And `bootwright machine power restart --name edge-01` is refused the same
  way

### SAFETY-S15 Power off only what Bootwright installed

Proves: SAFETY-25, SAFETY-26, SAFETY-27, SAFETY-28.

- Given a physical Machine `ocp-east-04` that is on and whose system
  Bootwright did not install, and a `provided` Machine `bastion-01`
- When `bootwright apply` reaches the install step of `ocp-east-04`
- Then Bootwright does not power it off and inserts no media
- And it blocks the Machine with `safety.machine-on`
- And `bootwright machine power stop --name bastion-01` is refused
- When the operator runs `bootwright machine power stop --name ceph-dc1-01 --hard`
  on a recorded member of `ceph-stretch`
- Then the plan shows a `data-loss` effect that names `ceph-stretch` and an
  acceptance id, and `--yes` alone does not accept it

### SAFETY-S16 A hold left by a command that is gone

Proves: SAFETY-33, SAFETY-37.

- Given an `apply` that started the install step of `ocp-west` and was
  killed while the playbook of that step still runs
- When the operator runs `bootwright forget --kind OpenShiftCluster --name
  ocp-west` with the acceptance id
- Then the command reports `safety.object-busy`, names the killed `apply` as
  a stale holder and ends without acting, and the hold stays
- When the playbook has ended and the operator runs the same command again
- Then the command takes the hold

### SAFETY-S17 One server used over SSH and through its BMC

Proves: SAFETY-14, SAFETY-15, SAFETY-58.

- Given a context `prod` that applied `ceph-dc1-04` as a `provided` Machine
  over SSH, so it claimed the MAC addresses and the UUID that the host reports
- And a context `lab` on the same controller that declares a physical Machine
  whose `BareMetalHost` lists one of those MAC addresses
- When the operator runs `bootwright apply` in `lab`
- Then `lab` blocks that Machine with `safety.claimed-elsewhere` before any
  power or media effect
- And had `lab` claimed the server first, `prod` would block `ceph-dc1-04`
  with `safety.claimed-elsewhere` before any add-on run or Ceph host on it
- When the operator runs `bootwright forget --kind Machine --name ceph-dc1-04`
  in `prod`
- Then the claim is released and `lab` can claim the server
- And a `done` record of a `provided` Machine without its claim digest blocks
  with `safety.unknown-state` before any read or add-on run

### SAFETY-S18 A creation cut at any point

Proves: SAFETY-59.

- Given an `apply` that was killed while it created the firewall service of
  a managed `DNSServer`, and the stop proof of that attempt (`SAFETY-56`)
- When the operator runs `bootwright apply` again
- Then the firewall service is absent or carries the owner mark of the
  context, at whichever call the earlier command was killed
- And the step continues, and nothing reports `safety.foreign`

### SAFETY-S19 The command dies during a long apply

Proves: SAFETY-56, SAFETY-57, SAFETY-60, SAFETY-61, SAFETY-62.

- Given an `apply` whose command died while it installed `ocp-east` and ran
  the `rhel-update` binding on `bastion-01`, so both records are `unknown`
  with the boot id, the dispatching process and a worker marker
- And the driver of the `ocp-east` install declares that it observes its
  remote side, and the driver of the binding does not
- And no process of either attempt runs any more in two reads of the
  process table
- When the operator runs `bootwright operation resume --context lab --id
  <operation>` with no stop proof file
- Then Bootwright admits the stop of the install by itself and observes it,
  and an install that still progresses is waited for
- And the binding stays blocked with `safety.unknown-state`, and the message
  names the stop proof path with the recorded operation, attempt, request and
  pin, which only a valid stop proof file then admits
- When instead an SSH client with the marker of the `ocp-east` attempt still
  runs as process 4242
- Then that step is blocked with `safety.unknown-state`, the message names
  process 4242 with its command name, process group and session and the
  command that stops it, Bootwright does not signal it, and the next command
  is the same `operation resume`
- And a valid stop proof file for that attempt is not admitted while process
  4242 runs
- When the controller rebooted since the dispatch
- Then the stop of the install is admitted whatever the process table holds
- And a record written without a worker identity names the stop proof path
  and the recorded operation, attempt, request and pin

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `safety.isolation-required` | blocked | MACHINES-59, MACHINES-60, MACHINES-65: disk identity, permission to overwrite, blank-disk evidence or controller isolation could not be verified. | Verify disk identity and isolation or fence the former controller. Renew the relevant evidence and review the plan again. |
| `safety.acceptance-required` | refused | SAFETY-22, SAFETY-48: no matching acceptance id was given: a plan with sensitive effects ran without `--accept`, `--accept` named a wrong id, or `--accept` was given for a plan that changes nothing. | Run the command with `--dry-run` and review the sensitive effects. Then run it again and type the id, or pass `--accept <id>`. |
| `safety.context-busy` | refused | SAFETY-35: an operation runs, and this command changes what every operation rests on; also `controller install` while an operation runs in any context, and any operation, `controller install` or `controller uninstall` while `controller install` or `controller uninstall` works ([controller](../base/controller.md)). | Wait until `bootwright status` shows no running operation and no `controller install` or `controller uninstall` works, then run the command again. |
| `safety.object-busy` | blocked | SAFETY-5, SAFETY-33, STATE-84, CONTROLLER-46, CONTROLLER-48: another command holds the object or a lock of the context, or changed `tools.json` while a `controller trust` question was open. | Wait for the command named in the message to end, or inspect it with `bootwright operation show --id <id>`. A stale holder means its worker is still running: wait for it. Run the same command again after it ends. |
| `safety.claimed-elsewhere` | blocked | SAFETY-14, SAFETY-58: another context on this controller drives the physical machine, through its BMC or over SSH. | Run `destroy` or `forget` for the Machine in the context that claims it, or remove the Machine from this `blueprint`. |
| `safety.foreign` | blocked | SAFETY-2: a thing with the expected name exists, and its ownership proof does not hold. | Find its owner. Remove it with its owner's tools, or change the declared name or place. Then run `bootwright apply` again. |
| `safety.unknown-state` | blocked | SAFETY-3, SAFETY-39, SAFETY-56, SAFETY-58, SAFETY-61, SAFETY-62, ARCHITECTURE-14: an observation gave no answer, a `provided` Machine is recorded without its hardware claim, or the stop of an unfinished attempt's worker is not admitted. OPENSHIFT-67, OPENSHIFT-68: the work folder of a cluster install that saved no boot intent holds a boot mark, an insert record or a receipt that cannot be read. | Restore access to the BMC, API or host that the message names, then run the same command again. When it names a work folder that a node may have booted from, power off the cluster's node Machines and eject their virtual media, then review the `forget` that the message names. When the message names processes of the attempt that still run, wait for them to end, or stop them by their process ids, then run `bootwright operation resume --context <context> --id <operation>`. When it names a stop proof path, check that nothing of the attempt still works, write that file with the values in the message and run the same resume command. After you confirm that the thing is gone for good, run `bootwright forget --kind <K> --name <n>`, which also works during an unfinished operation (DESTROY-55). |
| `safety.identity-mismatch` | blocked | SAFETY-6, SAFETY-16, SAFETY-18, SAFETY-58: a machine or a disk is not the recorded one. OPENSHIFT-67, OPENSHIFT-68: the installer's work folder of a cluster names other install inputs than the approved ones. | Check the hardware, or the work folder that the message names. For a `provided` Machine whose network cards changed, run `bootwright forget` for it, then `bootwright apply`. For a replaced disk, declare its new serial number or WWN with `bootwright git update`, then run `bootwright apply`. For a replaced machine, follow the replacement path in [destroy](destroy.md). |
| `safety.duplicate-hardware` | refused | SAFETY-12: duplicate inventory identity, host claim, MAC address or disk identifier. | Correct the input files so that each identity is declared once, commit them with `bootwright git update`, then run the command again. |
| `safety.machine-on` | blocked | SAFETY-26, SAFETY-27: a step needs a Machine off, or needs the guests on a network or trunk off, and Bootwright may not or could not power them off. | Run `bootwright machine power stop --name <m>` for each Machine that the message names, or power it off by its own means when the message says Bootwright may not. Then run the same command again. |
| `safety.controller-target` | refused | SAFETY-30, SAFETY-31: a step or command would install, erase, remove, power, change the media of or reset the BMC of the controller host. | Remove the controller from the selection, or correct its Machine declaration. Then run the command again. |
| `safety.power-left-on` | note | SAFETY-29: Bootwright could not put a Machine back in the power state it found. | Power the Machine off by its own means if it must be off; Bootwright leaves it on. |
