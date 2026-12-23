# Retirement

- **Area:** `destroy` (the rules here keep the prefix `DESTROY-n` of
  [destroy](destroy.md), which also has the codes `destroy.*`)
- **Owns:** How an add-on run retires: dispositions, withdrawal through Git,
  runs under `--all`; and retirement records
- **Related:** [destroy](destroy.md), [evidence](evidence.md),
  [bindings](../gitops/bindings.md), [git](../gitops/git.md),
  [engine](../gitops/engine.md)

## Model

An add-on run on a living target retires with a disposition: `retain`,
`detach` or `remove`. Before `detach` or `remove`, the plan shows the exact
inventory and asks for the one fact that Bootwright cannot see: who uses the
thing, or who takes it. A run that was delivered through Git leaves Git before
its content leaves the cluster. `destroy --all` retires
runs without a disposition.

### Retirement records

| Record state | Entered by | Left by |
| --- | --- | --- |
| `retiring` | Recorded removal or detachment intent before the first effect of the retirement, with a stable retirement id. The provisioning attempt is kept. | A verified result enters the terminal state. An uncertain or interrupted effect stays `retiring`, and nothing acts until SAFETY-39 proves that the retirement attempt stopped (`safety.unknown-state`). |
| `removed` | Verified absence after `destroy` or `--disposition remove`, and each part or add-on step retired with its parent or target (DESTROY-37, DESTROY-60). | Terminal. After an ordinary teardown, the next `apply` may create the thing again. A run retired with `remove` is excluded from rebuilds (DESTROY-20). |
| `detached` | Verified `detach` (DESTROY-21). | Terminal. Rebuilds exclude the run and never take it back (DESTROY-20). |
| `forgotten` | `forget` (DESTROY-41). | Terminal. The next creation needs what DESTROY-46 asks, and then ends this state. |
| `released` | `release`, with no native effect, of a record whose thing Bootwright did not create, such as a claim, or of an add-on step without `undo` whose target stays (DESTROY-60). | Terminal. |

A terminal record leaves the current records, so the step is `none`
([plan](plan.md)), and stays in the retirement history. A `retain` decision
changes no record state: the run stays `done` with its recorded recipe.

## Rules

### Records

- **DESTROY-54** Bootwright MUST change the state of a retirement record only
  as the table of [retirement records](#retirement-records) states, and decide
  each retirement step with one of `remove`, `detach`, `retain`, `release` or
  `forget`.

### Dispositions

- **DESTROY-19** Bootwright MUST require `--disposition` when
  `--kind AddonBinding` or `--undeclared` selects runs for retirement, and
  refuse a missing or ambiguous choice with `destroy.disposition-required`.
  With one named binding, `--target <name>` selects one recorded target;
  without it, all matching targets are shown. A selection that mixes
  undeclared objects and add-on runs permits only `remove`. `--target` without
  one named binding, and any disposition with `--all`, are refused. Ordinary
  teardown, `--all` included, removes owned parts without retiring
  declarations.
- **DESTROY-20** Bootwright MUST persist the accepted choice and its
  completion for each [run identity](../gitops/bindings.md), with the recipe,
  prior ownership, native ids and Git entries, and follow it on every
  rebuild. A missing folder or a renewed selector match never overrides it;
  only a [reviewed reactivation](../gitops/git.md) does.

  | Disposition | Current effects | Rebuild |
  | --- | --- | --- |
  | `retain` | The run, its prerequisites, its credentials and the engine's work stay. Needs a complete recorded recipe. | Uses the last effective binding and selected Git content, also after deselection. |
  | `detach` | Management ends: only the verified Git entries and children are removed, without cascade. Workloads, credentials and external effects stay. The receiving owner and any remaining shared access are recorded. | Leaves the run out. Shows surviving dependencies and never takes them back by itself. |
  | `remove` | Management stops, and only the verified effects that the run alone owns are removed. | Leaves the run out. Templates and overlays stay in Git. |

- **DESTROY-21** Before `detach` or `remove`, Bootwright MUST verify the
  target generation and the live inventory, and compare the impact with the
  approved set under holds. For content that an engine tracks, it verifies
  transfer, source, commit, project, destination and native identity of the
  child. A new consumer, unexpected owner, replacement or unverifiable
  inventory is refused (`destroy.in-use`).
- **DESTROY-63** Before `detach` deletes a tracking object, Bootwright MUST
  verify the next owner's access and that the deletion cannot cascade.
  `detach` MUST run no `undo` and delete no Secret.
- **DESTROY-70** As its last effect, `detach` MUST take this context's owner
  mark off each Kubernetes object that it leaves, with the access of a direct
  `k8s` step, and read that back. So no later restore of an older backup finds
  the object as its own (SAFETY-9). After an interruption, an object with the
  recorded UID and without the mark counts as done, not as `foreign`. A thing
  that a playbook made outside the cluster keeps its mark: the plan lists it,
  and its `undo` is a `data-loss` effect in any later plan.
- **DESTROY-26** For direct resources under `remove`, Bootwright MUST delete
  only the recorded native objects that still match. A newly rendered
  manifest never enlarges the set.
- **DESTROY-27** Bootwright MUST keep and report resources that their owner
  marked to survive deletion, shared effects and effects without a safe
  inverse.
- **DESTROY-28** Bootwright MUST delete only placed Secrets that are proved
  exclusive to a removed run, after their consumers stop. Ending external
  access needs its own [consent](consent.md).
- **DESTROY-29** Bootwright MUST follow the [outage rules](apply.md) of the
  Git server. An unconfirmed Git withdrawal blocks every dependent removal.
- **DESTROY-50** Before it detaches or removes an add-on run, Bootwright MUST
  read the live inventory of the run and show it in the plan: the cluster
  identity, and each recorded resource with its UID and resource version. The
  plan asks for one confirmation ([consent](consent.md)): `receiver-ready` for
  `detach`, `consumers-released` for `remove`.
- **DESTROY-51** Bootwright MUST stop the engine's own writes to the run
  through the end of the retirement, read the inventory again right before
  each effect, and stop at a difference. The next plan shows the new
  inventory. A retry MAY omit a resource that is gone only after its durable
  removal intent. Bootwright MUST NOT infer an inverse for a resource that a
  vendor manages.
- **DESTROY-53** When an `undo` ends access at an external system, Bootwright
  MUST keep the original attempt and sealed output identities. It MUST run the
  `undo` of the pinned package only when the accepted plan lists the end of
  that access as an effect of its own, and after its consumers are gone, and
  observe the external state again after it. On `detach`, conflicting keys or
  missing evidence, the access stays.

### Withdrawal through Git

- **DESTROY-22** For `detach` or `remove`, Bootwright MUST withdraw the Git
  entry of each child by a [reviewed branch update](../gitops/git.md), and
  record the intended change before it writes. After an interruption it
  observes the actual branch and root before it repeats a write.
- **DESTROY-52** For an active root, Bootwright MUST withdraw a run in one
  commit whose only change deletes all child entries of the run and whose
  only parent is the original branch head. It MUST publish exactly the commit
  that the accepted plan names, only under the
  [publication rules](../gitops/git.md), with the original lease. It observes
  the branch through both accounts, and repeats only that exact commit.
- **DESTROY-23** If a root is active, Bootwright MUST prove that its pruning
  cannot delete the child, and wait until the recorded root observes the
  withdrawal commit with pruning disabled. Only then does it stop the child's
  automatic sync. It MUST verify that no controller can bring the child back
  and that no sync still runs.
- **DESTROY-24** For `remove`, Bootwright MUST recheck the tracked resources
  and their ownership before it lets the engine delete what the child applied
  (a **cascade**). A cascade is a `data-loss` effect that names each resource,
  and needs a complete, exclusive live inventory. Each deletion or recorded
  retention is verified. An unexpected change stops the step.
- **DESTROY-64** Bootwright MUST refuse a cascade that would delete a protected
  kind (`destroy.in-use`). These are the storage kinds of Kubernetes
  (`StorageClass`, `PersistentVolume`, `PersistentVolumeClaim`,
  `VolumeAttachment`, and the snapshot kinds of volumes and volume groups), and
  each kind that any extension of the catalog or of the build lists in
  `protectedResources` ([definitions](../api/definitions.md)), for example for
  node networks, hub management, backup or disaster recovery. The operator
  detaches them and uses the vendor's procedure, or the run's own `undo`
  reverts them: a step that another step `reverts` (PACKAGES-56) is withdrawn
  without cascade and without deleting its resources, and that `undo` runs
  after it.
- **DESTROY-25** Before hand-off, Bootwright MUST check for a transfer that
  completed during an interruption. It skips the withdrawal from the root
  only if the entry was never exposed and no controller owns the child.
- **DESTROY-47** Bootwright MUST retire a direct run by its recorded target
  generation, delivery owner and exact native inventory, with a disposition,
  consumer checks and consent. It MUST NOT withdraw a Git entry for it, or
  delete a resource that a live engine owns. During a pending transfer,
  ownership is settled first. External services, host clusters and foreign
  projects stay in every scope.

### Add-on runs under `--all`

- **DESTROY-60** `destroy --all` MUST retire each recorded step of an add-on
  run as ordinary teardown and record no disposition, so that the next `apply`
  builds the run again from the Git entries that stay. A recorded `retain`
  is retired the same way, and the preview names each such step and what it
  retires with. The first row that fits decides a step. See DEC-153.

  | The step | Bootwright |
  | --- | --- |
  | Its target is a cluster or Machine that the same plan removes, and DESTROY-65 does not hold it back. | Retires it with the target. The target's removal lists it as a `data-loss` effect. Its record leaves with the target's verified absence in the same journal update (DESTROY-15, DESTROY-37). No entry is withdrawn, nothing is committed and no `undo` runs. |
  | Its target stays, and it is an `ansible` step whose package declares no `undo`. | Releases its record, whatever its attempt finished, once its worker is proved stopped (SAFETY-56). |
  | Any other. | Refuses before any change with `destroy.disposition-required`. It names the step, the object that stays and the preview of `--disposition remove` for that run, or of `forget` where no disposition can retire it. |

  A removal that keeps the target does not remove it: that of a claimed
  Machine, and that of an external cluster (CLUSTERS-26).
- **DESTROY-65** An `ansible` step without `reverts` may have effects on what
  its run needs. When its pinned package declares an `undo`, or the pinned
  `blueprint` no longer holds its package, the step MUST retire with its
  target only when the plan also removes each needed object and the runs
  concerned use no external service.
- **DESTROY-66** Bootwright MUST leave in place and list the effects of an
  `ansible` step without `undo` on a target or a needed object that stays
  (DESTROY-27, DESTROY-38).
- **DESTROY-67** A run step whose worker may still run MUST have an admitted
  stop (SAFETY-56) before its target is removed, also when the step declares
  `provesStop`: nothing observes a step that retires with its target.

The **needed objects** are those that the first step of the run records as
needed, followed through the run's earlier steps and the steps of every other
run it needs, with the external services of those runs. The kinds Secret,
MachineOS and GitOpsBinding do not count, because an `undo` writes nothing
to them. Every other kind counts, such as an identity provider, DNS server,
load balancer, Git repository or engine.
