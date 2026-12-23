# Destroy and forget

- **Area:** `destroy` (rules `DESTROY-n`, codes `destroy.*`)
- **Owns:** What `destroy` selects, the order of removal, what goes, what
  stays, and `forget`
- **Related:** [retirement](retirement.md) (add-on runs and retirement
  records), [plan](plan.md), [safety](safety.md), [apply](apply.md),
  [interfaces](../core/interfaces.md)

## Model

Removal starts from recorded effects. Declarations and observations add the
consumers, changes of ownership and present safety limits.

1. Sync, take the current input and read the records. An unfinished `apply`
   or `destroy` needs no other command first ([apply](apply.md)).
2. Settle uncertain effects and prove ownership.
3. Show the full impact: data, active Git writers, every consumer. Ask. A
   preview changes nothing.
4. Take holds, check the evidence again, stop the writers, and remove
   consumers before providers. Verify each result.
5. Report what was removed, kept, detached or left unresolved.

Almost every `destroy` loses data, so the operator accepts the plan with its
acceptance id ([consent](consent.md)). Destroy is apply in reverse: the same
plan, consent, records, parallel run and way to go on after a failure.

### What goes with a selected object

The middle column lists the **parts** of the object.

| Selected object | Goes with it | Stays |
| --- | --- | --- |
| Any object | The add-on runs that target it. For a cluster, an `undo` runs only under DESTROY-17. | Effects without an inverse, listed. |
| Machine that a provider creates | Its system and registration, the virtual machine with its disks, its allocation record, and every medium that the provider still holds for it. | The provider. |
| Machine on a physical host | Its system and registration, inserted media, the erase of each disk that declares one, its claim. | The host, and each disk without an erase. |
| Provided Machine | Its claim. | The host, its operating system and its disks. |
| Cluster | Its child objects (DESTROY-61), its hand-off objects (the roots, the project limits, the engine's Git credential) and its placed Secrets. | Its Machines. Everything in Git. |
| Child object of a cluster | The native object. | The cluster. |
| Provider, or a managed `Network` | Only what Bootwright created for it. | The host or cluster that it runs on. |
| Managed service | Its program, files, listener and opened ports. | Host packages and images. An external service is never touched. |
| `AddonBinding` | Every recorded run of the binding, or only that of `--target`, under a [disposition](retirement.md). | As the disposition states. |
| `GitOpsBinding` | The root and the project limits of each pair that it wires, and the engine's Git credential of a cluster that no other pair on that server uses. | Git content. |
| `GitRepository` | Nothing on the server or the controller (DESTROY-31). `git delete` removes the copy. | The repository. |
| `GitServer` | For a managed server, the add-on run that it names (DESTROY-34, DESTROY-35). | An external server and all projects on it. |
| `GitOpsEngine` | The add-on run of its binding. | Git content. |

### What counts as a dependent

An object that is not selected depends on a selected one when a row fits.

| Dependent | Example |
| --- | --- |
| It references the selected object. | A Machine on a selected `Network` or `MachineProvider`; a `GitRepository` on a selected `GitServer`; a binding that names a selected repository or engine. |
| It is a Machine that runs on a selected cluster. | `hub-03` of provider `cloud`, on `west`. |
| It is an add-on run that binds the selected object as an input. | The runs of `storage` bind `store`. |
| It is an add-on run that reads an output of a selected run (`inputs.from`), or needs a capability that only the selected run delivers on its target. | `git-service` on `hub` reads the storage class of `storage`. |
| It is a Machine whose provider needs a capability that a selected run delivers on the host cluster. | The Machines of `hub` need virtualization on `west`. |
| It is a cluster whose engine reads a Git server that a selected object runs. | `east` reads `git`, which runs on `hub`. |
| It is an add-on run with a step that a selected engine or `GitOpsBinding` delivers. | Every run with a `k8s` step on `east` needs `engine` there. |
| It is a cluster whose selected member cannot leave (DESTROY-11). | `west`, when a control-plane Machine of it is selected. |
| It is a native object of another owner in or on a selected provider object. | A foreign virtual machine on an owned network. |

## Rules

### Selection

- **DESTROY-2** Bootwright MUST take the selection of `destroy` from exactly
  one of `--all`, `--kind` with `--name` or `--selector`, `--name` with
  kind-qualified names (DESTROY-57), or `--undeclared`. A selector of
  `destroy` or `forget` matches declarations at the pinned `blueprint` commit;
  their names then follow the same rules. A selector with `--undeclared` is
  refused, because a removed object has no labels.
- **DESTROY-3** With `--all`, Bootwright MUST select every recorded owned
  effect and each claimed Machine. It observes declared targets without a
  record, infers no ownership from them and never removes a provided host.
- **DESTROY-62** `--all` MUST exclude reservations made before an install,
  which only [context deletion](state.md) releases (SAFETY-13). When the plan
  is empty, Bootwright MUST report their count and show how to preview the
  context deletion. When an empty plan leaves installation claims, it MUST
  refuse with `destroy.in-use` and name the machines.
- **DESTROY-4** With `--undeclared`, Bootwright MUST select only recorded
  objects absent from the pinned declaration, and deselected runs that await a
  disposition. The given kind, names and target narrow the set.
- **DESTROY-5** When `--undeclared` comes with `--kind` and `--name` of a
  declared object, Bootwright MUST also select the owned parts of that object
  that its declaration no longer names: the `parts` that `observe` marks
  `undeclared`, which `undo` then removes by their names, and the members that
  it no longer lists. Such a member leaves the cluster but keeps its Machine,
  unless its product refuses that. A part is gone when a new observation no
  longer lists it. See DEC-98, DEC-187.
- **DESTROY-57** Without `--kind`, `destroy` and `forget` MUST read `--name`
  as a comma-separated list of `<Kind>/<name>`, alone or with `--undeclared`.
  The list may name several kinds. The selection is the union of what each
  kind's names select with `--kind`, and dependents are checked against all
  of it. Every entry MUST name a kind of `blueprint`. A qualified entry with
  `--kind`, an unqualified one without it, an empty name or another kind is
  refused with `cli.usage`.

A name that is neither declared at the pinned commit nor recorded is refused
([cli](../cli/cli.md)). Anyone who can merge into `blueprint` can change a
label, so a label never authorizes removal: the plan shows every resolved
identity for approval.

### Dependents

- **DESTROY-1** `destroy` MUST remove only the selected objects and their own
  parts. It MUST refuse before any change while an object that is not
  selected depends on one of them (`destroy.in-use`). A cluster is no such
  dependent of a member Machine that can leave it the vendor's way: that
  Machine leaves first.
- **DESTROY-6** Bootwright MUST find dependents in the pinned declarations, in
  the records and in what it observes, so that a reference removed from an
  input file hides no real user. One exception: a declared dependent without
  a record does not count when the selected step never finished an attempt,
  has no identity, receipt or earlier attempt, and was never retired. A
  dependent acts only after what it needs is done.
- **DESTROY-7** If an observation that could show a dependent gives no answer,
  Bootwright MUST treat that dependent as present. That holds for every
  recorded or declared dependent, and for everything outside the removal.
  Inside a cluster that the same removal takes away as a whole, DESTROY-18
  holds.
- **DESTROY-8** When it refuses with `destroy.in-use`, Bootwright MUST name
  each dependent and what can resolve it: select it too, retire it first, or,
  for a foreign or shared effect, ask its owner. `destroy` never widens the
  selection by itself.
- **DESTROY-61** Bootwright MUST cover an object whose kind has `memberOf` by
  the removal of its parent: no own removal runs, the consent of the parent
  names it, and its record retires with the parent's proved absence. A child
  that also references a second cluster is not covered. It is a dependent of
  both clusters, and its own removal runs before theirs.

### A member that leaves

- **DESTROY-9** When a selected Machine is a member of a cluster that is not
  selected, Bootwright MUST first run a leave step (`leave`), which drains the
  member and removes it from the cluster with the vendor's tool.
- **DESTROY-10** If the vendor's own safety check for a leave step does not
  pass, Bootwright MUST refuse the command before any change and name the
  check (`destroy.leave-unsafe`).
- **DESTROY-11** If the implementation of the cluster cannot take out the
  selected member, because it lacks the feature `leave` or refuses the role
  of that member, Bootwright MUST refuse the command (`destroy.in-use`).
- **DESTROY-12** Bootwright MUST use a vendor's offline removal of a member
  only when all of these hold (`destroy.leave-unsafe`): the identity of the
  member is the recorded one, the vendor's tool shows it down, the vendor's
  safety checks pass, the operator accepted the data at risk, and the plan got
  the confirmation `member-isolated`. A timeout proves none of them.
- **DESTROY-13** When a leaving Machine cannot be reached, Bootwright MUST
  record the removal steps of the Machine itself as `unknown`. A removed
  member record never proves that the Machine was erased.

[Apply](apply.md) never removes a member.

### Removal and its order

- **DESTROY-14** When Bootwright removes an object, it MUST include its
  owned [parts](#what-goes-with-a-selected-object) after proving their
  identity.
- **DESTROY-16** Bootwright MUST remove a thing only with `undo` or `leave` of
  its implementation, which follows the documented procedure of the vendor
  and gives what this table asks.

  | When | The implementation gives |
  | --- | --- |
  | Planning | The exact inventory that will be lost: the `parts` of `observe`. |
  | Before the effect | The native identity and owner mark that it reads now. They must equal the record. A foreign, different or partly read inventory stops the removal. |
  | During | Changes only to things that the approved inventory names. |
  | After an interruption | Continuation against that same inventory. Parts already proved absent are skipped. |
  | After | A positive proof of absence, and the list of what stays. No answer is never absence. |

- **DESTROY-56** A removal MUST NOT refuse a thing only because its install
  failed or stopped part-way, because it is degraded, or because it was
  upgraded after its install. A leave still passes its safety checks
  (DESTROY-10, DESTROY-12).
- **DESTROY-59** `destroy` and `forget`, with or without `--dry-run`, MUST
  rebuild and retire each step only from recorded evidence: its record, the
  request at its recorded commit and the proofs that its attempt saved. They
  run no step that produces an input, so they MUST NOT wait for one, such as
  a new RAM-only disk inventory. A removal step that still asks for such an
  input refuses with `destroy.input-unavailable`, names the input, and names
  the `forget` preview of its object as the next command.
- **DESTROY-15** Bootwright MUST remove consumers before providers, by the
  recorded dependency graph and verified live dependencies. Each inverse uses
  the recorded request, the recorded add-on package, and the extension version
  of EXTENSIONS-11. Independent branches run under PLAN-23. Parts join the
  graph of their parent, and their retirement is published in one journal
  update with it.
- **DESTROY-17** Bootwright MUST run a declared `undo` playbook only for
  observed external effects that the selected run still owns, after proof
  that their consumers released them.
- **DESTROY-30** Bootwright MUST start the erase of a disk only after the
  leave step of its Machine is done and, when the Machine's cluster is
  selected too, after the removal of that cluster is done.

A removal step that fails, ends `unknown` or waits stops only the steps that
need it ([plan](plan.md)); [apply](apply.md) says how it is reported.
[Machines](../infra/machines.md) says which disks are erased and when an
erase is done. No flag skips a declared erase: the operator commits a change
of `onRemoval`.

### Removal of a whole cluster

- **DESTROY-18** Before it removes a whole cluster, Bootwright MUST list all
  affected workloads, also transferred, detached and externally managed ones,
  and include their loss in the consent. It MUST fence external consumers and
  check shared storage again. It MUST also make sure that the roots, their
  children and native controllers can no longer write:

  | The cluster | Proof |
  | --- | --- |
  | Answers | It observes that they are suspended or gone. |
  | Does not answer, and its installer starts its members (`bootsMembers`) | It powers off every member first and observes each one off. |
  | Does not answer, and runs on running machines | `undo` first stops the programs of the product on every member, before it removes anything. |

  For a cluster that does not answer, the plan lists what nobody could read,
  as part of the subject of `consumers-released` (DESTROY-48). An unproved
  boundary blocks the removal. External effects are removed only under
  DESTROY-17.
- **DESTROY-48** Before it retires a whole cluster that has a recorded native
  identity, Bootwright MUST observe that no other known writer or consumer
  uses it, and the plan MUST ask for the confirmation `consumers-released`.
  Its subject is the native identity, the generation and the digest of the
  recorded receipts. The plan lists what the observation could not reach. A
  cluster whose install never recorded a native identity needs neither.
- **DESTROY-49** Bootwright MUST keep the hold of the cluster through the
  final native check, record a stable retirement id apart from the
  provisioning attempt, and refuse an unknown disk, host, incarnation or
  consumer, except a consumer that DESTROY-18 listed as unread. A cluster
  retirement MUST NOT authorize a later Machine erase.

### Git and the Git server

- **DESTROY-31** `destroy` MUST NOT delete a repository, on the Git server or
  on the controller.
- **DESTROY-32** `destroy` MUST NOT delete a step folder or a `metadata.yaml`
  in Git.
- **DESTROY-33** When Bootwright removes a whole cluster, it MUST NOT commit
  to any Git repository for it. The entries stay for a rebuild.
- **DESTROY-34** Before it removes the add-on run of a managed Git server,
  alone or with its cluster, Bootwright MUST freeze Git writes, sync back
  every repository and verify the saved Git objects and the independent
  recovery material. It records the final branch heads and policy identities,
  and reports before consent what independent backups of the service cover.
- **DESTROY-35** If that sync back fails for a repository, Bootwright MUST
  list the removal as a `data-loss` effect that names the repository, its last
  synced commit, the time of that sync, and the newest independent copy or
  that none exists (`destroy.last-sync-failed`).
- **DESTROY-36** After a successful final sync and a verified teardown,
  Bootwright MUST mark the kept copies as current unpublished authorities,
  from which an ordinary `apply` can rebuild. If the final sync failed, it
  MUST mark them stale. The next `apply` that would publish a stale copy shows
  its last synced commit and needs a new acceptance of that loss
  (`data-loss`).

### Records and the report

- **DESTROY-37** Bootwright MUST retire a removal record only after confirmed
  absence or a verified disposition, and keep the evidence that prevents a
  second creation or a repeated clean-up.
- **DESTROY-38** When a `destroy` ends, Bootwright MUST list per object what
  it left in place (`destroy.left-in-place`): disks without an erase, step
  folders in Git, effects of a step without `undo`, and a registration that it
  could not remove.
- **DESTROY-39** `destroy --all` MUST NOT delete the context, its copies, its
  keyring, the catalog, `blueprint` or a recorded retirement decision.

A record that stays `unknown` keeps its object, and the next `destroy`
observes it first. When it can never be observed again, `forget` is the way
out, also after an unfinished operation (DESTROY-55).

### After an unfinished operation

- **DESTROY-55** Bootwright MUST NOT refuse a `destroy` or a `forget` because
  an operation is unfinished. Its plan continues each unfinished step of the
  selected objects as a removal and names the earlier operations
  (`continuedFrom`). A step of an object that is not selected keeps its state,
  and the next `apply` goes on with it.
- **DESTROY-69** A removal MUST remove a started attempt without a verified
  identity only when it is observed absent with its worker stopped, or present
  with verified ownership. Otherwise it stops with `safety.unknown-state`.
  `destroy` still needs the stop of SAFETY-39 for an `unknown` effect;
  `forget` needs none (DESTROY-40). An inventory boot that is recorded
  `failed` holds no effect, so its record is released without an identity.

An unfinished `destroy` goes on in the same way: run it again, with the same
or another selection.

### Forget

`forget` is for a thing that Bootwright can no longer reach, for example a
machine whose hardware controller burned. It takes `--kind` with `--name` or
`--selector`, or the names of DESTROY-57. It is attended only: an unattended
`forget` is refused ([cli](../cli/cli.md)).

- **DESTROY-40** `forget` MUST NOT act on any native object.
- **DESTROY-41** `forget` MUST give up management of the selected objects and
  their parts, and keep their identities and unresolved effects in a
  retirement record.
- **DESTROY-42** `forget` MUST list what may still exist of each object.
- **DESTROY-43** Bootwright MUST list every `forget` as a `data-loss` effect,
  with its own line for each disk whose declared erase will not happen, for
  each cluster member that holds data, and for each produced value that the
  `forget` removes from the keyring. That line names
  `secret reveal --of <Kind>/<name>` to save the value first.
- **DESTROY-44** If a selected Machine has not left a cluster that this context
  still records and that is not selected too, Bootwright MUST refuse the
  `forget` and name `destroy` (`destroy.still-member`).
- **DESTROY-45** Bootwright MUST accept `forget` for an object whether
  `blueprint` declares it or not.
- **DESTROY-46** Bootwright MUST NOT treat `forget` as proof of absence, as
  release of external consumers or as authority to create again. The next
  creation under that name MUST need two things (`safety.isolation-required`):
  an observation that the new target holds no such thing, and the confirmation
  `forgotten-stopped`, whose subject is the retirement record. When both are
  there, the retirement ends. On the same physical disk, MACHINES-98 takes the
  place of that observation. A `provided` Machine needs neither: Bootwright
  did not create it, and its next `apply` records its hardware claim again.

### Replace or reset

No flag resets a thing. Each job uses the commands above:

| Job | Commands |
| --- | --- |
| Replace a failed machine | Remove it from `blueprint`; `destroy --undeclared --kind Machine --name <m>`; `forget` when its removal stays `unknown`; add the new Machine; `apply`. |
| Shrink a cluster | Remove the member's entry and its Machine from `blueprint` in one commit; `destroy --undeclared --kind Machine --name <m>`. |
| Reset a cluster that never completed | `destroy --kind <Kind> --name <c>`; `apply`. Its Machines stay. |
| Reset an install that failed in several kinds | `destroy --name <Kind>/<c>,Machine/<m>,...`; `apply`. |
| Change an `immutable` field | `destroy` the object and its dependents; `apply`. |
| Remove an add-on run from one cluster | Review `destroy --kind AddonBinding --name <b> --target <cluster> --disposition remove --dry-run` and approve the exact run. |
| Rebuild a lost object | `apply` after positive proof of absence. Lost Git authority needs [recovery](recovery.md). |
| Move a GitOps repository route | No supported sequence yet. The recorded route stays active (GIT-58) until an authorized rebuild or replacement proves the new identity, history, grants and hand-off. |
| Retire the environment | `destroy --all`. |

An ordinary teardown leaves declarations available for the next `apply`. An
explicit run retirement survives a renewed selector match.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `destroy.absence-not-proved` | failed | DESTROY-37: a removal ran, and the observation after it does not prove the thing absent. This code wins over the removal or observation failure that the message also names. | Read the named failure and fix its cause. Then run the same `destroy` again; it observes the object before it acts. |
| `destroy.input-unavailable` | refused | DESTROY-59: a removal step asked for an input that only a planned step produces, and a removal runs none. | The removal of that kind lacks a path from recorded evidence: report it with the message. To stop managing the object and leave what it made in place, review the named `forget --name <Kind>/<name> --dry-run`. |
| `destroy.disposition-required` | refused | DESTROY-19, DESTROY-60 | Preview the named binding and target with `--disposition retain`, `detach` or `remove`. Separate unrelated objects first. For `--all`, retire each named run with the named preview, or `forget` it where the message names no disposition, then run `--all` again. |
| `destroy.in-use` | refused | DESTROY-1, DESTROY-7, DESTROY-11, DESTROY-21, DESTROY-62, DESTROY-64; a delete, uninstall or `context delete` would remove something that a named object, binding, context or declaration still uses. | Add each named dependent to the selection, or remove it first (`destroy`, `forget`, a change of the input files, or `context delete`). For a member that cannot leave, destroy its cluster. For controller uninstall, review the named contexts and shared catalog entries with the suggested dry runs. Then run the same command again. For a context whose records cannot be read, preview `context delete --name <name> --abandon --dry-run` or `controller uninstall --discard-unreadable --dry-run`. |
| `destroy.leave-unsafe` | refused | DESTROY-10, DESTROY-12: the vendor's leave check fails, a proof of loss is missing, or the leave breaks a limit of the cluster kind, such as its minimum of members. | Repair the cluster, wait until the vendor check passes, or add a member first; then run the same command again. |
| `destroy.still-member` | refused | DESTROY-44 | Run `destroy` for the Machine, so that it leaves its cluster first. |
| `destroy.last-sync-failed` | note | DESTROY-35 | Read the named commits. Accept the loss, or repair the Git server and run the same command. |
| `destroy.left-in-place` | note | DESTROY-38, and a registration of another consumer. | Read the list. Remove each thing with its vendor tool when it must go. |
