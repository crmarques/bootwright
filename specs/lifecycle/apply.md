# Apply

`apply` makes the real state equal to the desired state. It builds what is
missing and changes in place what may change in place. It never removes
anything. This file states the order of one `apply`, and what happens on a
failure, a timeout, an interrupt, a rebuild and a Git server that does not
answer.

- **Area:** `apply` (rules `APPLY-n`, codes `apply.*`)
- **Owns:** the order of one `apply`; what happens when a step of any
  operation fails, times out or is interrupted; how a lost thing is built
  again; waiting for the Git server; what `apply` never does.
- **Related:** [plan](plan.md), [safety](safety.md), [destroy](destroy.md),
  [state](state.md), [engine](../gitops/engine.md), [git](../gitops/git.md),
  [versions](../gitops/versions.md), [output](../cli/output.md)

## Scope

- The step model, the request, the record, the outcomes, observation
  answers, the decision per step, notes, scope (`--kind`, `--name`,
  `--selector`), parallel execution and `diff`: [plan](plan.md).
- Validation of the input: [input](input.md).
- Ownership proof, holds, consent, the acceptance id and power rules:
  [safety](safety.md). `--yes`, `--accept` and `--dry-run`: [cli](../cli/cli.md).
- Removal of anything, and `forget`: [destroy](destroy.md).
- Publish, sync back and what Bootwright writes to Git: [git](../gitops/git.md).
- The bootstrap set and the hand-off: [engine](../gitops/engine.md).
- The rebuild way of an OpenShift cluster (`--release-rebuild`):
  [versions](../gitops/versions.md).
- The compatibility check: [compatibility](../gitops/compatibility.md).
- Operations, logs and the applied mark: [state](state.md).
- Text and JSON output, outcomes and exit codes: [output](../cli/output.md).

## Model

One `apply` is one operation. It goes through these phases, in this order:

| Phase | What Bootwright does | Detail in |
| --- | --- | --- |
| 1. Sync back | Fetches every published repository whose server answers, fast-forward only. | [git](../gitops/git.md) |
| 2. Pin | Pins the head commit of `foundation` and of each GitOps repository, and the current version of each Secret (`PLAN-1`). | [plan](plan.md) |
| 3. Validate | Checks the pinned input. An error refuses the command. | [input](input.md) |
| 4. Resolve | Observes every step whose record is `unknown` or whose last attempt did not end. | [plan](plan.md) |
| 5. Plan | Decides each step, refuses the command when a cluster is installed again without a needed `--release-rebuild` (`versions.rebuild-way-required`), runs the compatibility check, and lists the sensitive effects with the acceptance id. | [plan](plan.md), [versions](../gitops/versions.md), [compatibility](../gitops/compatibility.md), [safety](safety.md) |
| 6. Ask | Shows the plan and asks. `--dry-run` ends here. | [safety](safety.md), [cli](../cli/cli.md) |
| 7. Hold | Holds the objects that the plan changes. | [safety](safety.md) |
| 8. Act | Runs the steps. Each step is observed, acts, is observed again and is recorded. | [plan](plan.md) |
| 9. Report | Gives the outcome per object and the next command, and exits. | [output](../cli/output.md) |

Phases 1 to 6 change nothing on the platform. Phase 1 changes only the
copies, and only by a fast-forward.

After a failure or an interrupt, the operator runs `apply` again. It plans
again from the current heads ([plan](plan.md)). So the same command is the
way back from every failure.

The rules of Failure, Timeouts and Interrupt hold for `destroy` and `forget`
too.

The first `apply` builds the whole environment. A later `apply` usually does
little: it adds a new Machine, a new binding, a new label match or a changed
`live` value. After the hand-off, Git owns the Kubernetes content
([engine](../gitops/engine.md)).

## Rules

### Apply never removes

- **APPLY-1** During `apply`, Bootwright MUST NOT remove a native object that
  it owns.
- **APPLY-2** When the plan finds an owned thing that the pinned `foundation`
  commit does not declare, or an add-on run that no binding selects,
  Bootwright MUST give the note `apply.undeclared-owned` with the exact
  `destroy` command that removes it.

[Destroy](destroy.md) is the only command that removes. So a deleted input
file, a smaller selection or a changed `immutable` field never makes `apply`
take something away. A cluster never gets smaller through `apply`: a member
Machine leaves through `destroy`. A changed `immutable` or `initial` field is
decided in [plan](plan.md), which also says which plans show a note.

What `apply` never does, by the rules of other files:

- act on a `foreign` or `unknown` thing (`SAFETY-2`, `SAFETY-3`);
- rewrite the history of a published repository or write over a file in Git
  (`GIT-1`);
- change what the engine applies after the hand-off (`ENGINE-1`);
- relax a check because of a flag ([safety](safety.md)).

### One operation, planned again

- **APPLY-3** Bootwright MUST finish validation, resolution and the whole plan
  before the first effect of the operation.

If a server does not answer at phase 1, Bootwright gives the note
`git.server-unreachable` and uses the copy. If the branch of a server and the
branch of its copy have diverged, the command is refused with `git.diverged`.
Both codes belong to [git](../gitops/git.md). A commit or a Secret version
that arrives while an operation acts waits for the next `apply` (`PLAN-1`).

A `partial` step continues only with its recorded request, and a step is
`done` only after an observation answers `present` ([plan](plan.md)). The
other objects of the plan go on.

### Failure

- **APPLY-4** When a step of an operation fails, Bootwright MUST report
  `apply.step-failed` with the object, the step and the message of the vendor
  tool.
- **APPLY-5** When an object does not start because a step that it needs is
  `failed`, `unknown` or blocked ([plan](plan.md)), Bootwright MUST report
  `apply.dependency-not-done` for that object.

A failure stops only what needs it. Every other branch of the plan goes on,
and the command then ends with exit code 1. No flag stops everything at the
first failure. At the next `apply`, a `failed` step acts again with the
current request ([plan](plan.md)).

### Timeouts

- **APPLY-6** Bootwright MUST bound every step by a time limit.
- **APPLY-7** When the time limit of a step of an operation passes,
  Bootwright MUST stop its own process for that step.
- **APPLY-8** When the time limit of a step of an operation passes,
  Bootwright MUST record the step as `unknown` with `safety.unknown-state`,
  naming the time limit, unless it proves that nothing of the attempt still
  works.

With that proof, the step is `failed` with `apply.step-failed`. The file of
each kind states the proof for its steps, for example the provider's task id,
the remote process or the installer's state. Nothing that needs an `unknown`
step acts, and the next command observes it first ([plan](plan.md)). The time
limits are internal and are not part of this contract.

### Interrupt

- **APPLY-9** When the operator interrupts an operation, Bootwright MUST NOT
  start another step.
- **APPLY-10** When the operator interrupts an operation, Bootwright MUST tell
  every running step to stop.
- **APPLY-11** After an interrupt, Bootwright MUST record as `unknown` every
  started step whose end it cannot prove.

An interrupted command ends with exit code 130 ([output](../cli/output.md)).
The next operation observes each `unknown` step before it decides it.

### Rebuild

A `done` step that observes `absent` is created again with no flag, and so is
every step that needs it ([plan](plan.md)). `apply` finds by itself what was
lost. It needs no mode and no list of objects. Only positive proof counts as
lost: a thing that does not answer is `unknown`, and `apply` does not build
it again (`SAFETY-3`). To replace a thing that stays `unknown`, the operator
uses `destroy` or `forget`, then `apply` ([destroy](destroy.md)).

When a cluster is built again, `apply` builds it from what Git holds at the
pinned commits:

- the install uses the input file. Where Git names another OpenShift version,
  the operator chooses the rebuild way with `--release-rebuild`
  ([versions](../gitops/versions.md)). This is the only flag a rebuild can
  need;
- then the engine, the add-on runs of the bootstrap set, and the steps that
  the engine applies from the folders as they are in Git
  ([engine](../gitops/engine.md));
- playbook steps act again and Secrets are placed again, because Git keeps
  neither;
- the hand-off happens again for each repository of the cluster.

A plan that builds something again also runs the compatibility check at level
3. When a folder of a cluster that is built again fails the check, the install
of that cluster does not start ([compatibility](../gitops/compatibility.md)).

### Waiting for the Git server

- **APPLY-12** If a Git server does not answer, Bootwright MUST record as
  `waiting`, with `apply.waiting-for-git`, only the steps that need it to
  answer and the steps that need them.
- **APPLY-13** While steps wait for a Git server, Bootwright MUST run every
  step that does not need that server.
- **APPLY-14** When steps wait and no step is `failed`, `unknown` or blocked,
  Bootwright MUST end the command with exit code 4.
- **APPLY-15** When the observation of the objects of a Git server, or of the
  cluster that runs it, answers `absent`, Bootwright MUST plan to build the
  server again and MUST NOT make steps wait for it.

A step needs the server to answer when the engine applies it, or when its
folder must be written to a published repository on that server. Everything
else goes on: Machines, clusters, Ceph, the engines, playbook steps, placed
Secrets and the add-on runs of the bootstrap set, which Bootwright applies
from its copy ([engine](../gitops/engine.md)). A person repairs a server that
does not answer. Meanwhile the operator can still change the input with
`context update --local` ([state](state.md)).

When the server is built again, Bootwright publishes the copies to it, as at
the first build ([git](../gitops/git.md)). Then the steps that need the
server go on in the same operation; none of them was `waiting`.

### Report

- **APPLY-16** When an operation ends, Bootwright MUST report the outcome of
  every object in its plan, with the next command for each object that is not
  done.

The outcomes and exit codes are in [output](../cli/output.md). If an `apply`
is not scoped and every object ends done, the applied mark moves
([state](state.md)).

## Scenarios

### APPLY-S1 The first apply of the example platform

Proves: APPLY-3, APPLY-16.

- Given a new context whose `foundation` declares `cloud-platform`, and no
  record
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright validates and plans everything before the first effect
- And it builds `ceph-stretch` and its six data Machines, and at the same
  time `ocp-east` and `ocp-west`
- And it applies the bootstrap set on `ocp-east`, `ocp-west` and `hub-east`
- And once `git-server` is done, it publishes the six repositories
- And the steps that the engine applies follow, then the hand-off of each
  cluster and repository
- And the command reports every object as done and ends with exit code 0

### APPLY-S2 A failure in one branch

Proves: APPLY-4, APPLY-5.

- Given an `apply` where the `data-foundation` add-on run on `hub-east` fails
  its `ready` check
- Then Bootwright reports `apply.step-failed` for that add-on run
- And `git-server` on `hub-east` is blocked with `apply.dependency-not-done`
- And `ceph-upgrade-01`, `ceph-tuning` and the add-on runs of the bootstrap
  set on `ocp-east` and `ocp-west` run to their end
- And the command ends with exit code 1
- When the operator fixes the cause and runs `bootwright apply` again
- Then the failed step acts again with the current request, and every done
  step is skipped

### APPLY-S3 The Git server does not answer

Proves: APPLY-12, APPLY-13, APPLY-14.

- Given a handed-off platform where `gitlab` does not answer
- And a `foundation` commit, made with `context update --local`, that adds
  the hop binding `ceph-upgrade-02` and adds `hub-west` to the targets of
  `cert-manager`
- When the operator runs `bootwright apply`
- Then Bootwright gives the note `git.server-unreachable` and uses the copies
- And `ceph-upgrade-02` runs to its end
- And the `cert-manager` add-on run on `hub-west` is `waiting` with
  `apply.waiting-for-git`
- And the command ends with exit code 4

### APPLY-S4 An interrupt during an install

Proves: APPLY-9, APPLY-10, APPLY-11.

- Given an `apply` that is installing `hub-west`
- When the operator interrupts the command
- Then Bootwright starts no other step and tells the running steps to stop
- And it records the install of `hub-west` as `unknown`, and the command ends
  with exit code 130
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install first
- And if the cluster answers that its install completed, the step is
  recorded `done` and the steps that need it are planned

### APPLY-S5 An install passes its time limit

Proves: APPLY-7, APPLY-8.

- Given an `apply` whose install of `ocp-west` passes its time limit
- And the installer's state does not prove that the install stopped
- Then Bootwright stops its own process for that step
- And it records the install as `unknown` with `safety.unknown-state`, which
  names the time limit
- And no step that needs `ocp-west` starts, while `ocp-east` and
  `ceph-stretch` go on
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install of `ocp-west` before it decides it

### APPLY-S6 A lost hub

Proves: APPLY-15.

- Given the observations of `hub-east` and of its six KubeVirt Machines
  answer `absent`, and their records say `done`
- When the operator runs `bootwright apply`
- Then Bootwright plans to build the Machines, `hub-east`, its engine, and
  `data-foundation`, `cert-manager` and `git-server` on it again
- And no step waits for `gitlab`
- And after the server is built again, Bootwright publishes the copies, the
  steps of `hub-east` follow from Git, and the hand-off happens again

### APPLY-S7 A binding is removed

Proves: APPLY-1, APPLY-2.

- Given the `fleet-policies` add-on run on `hub-east` is done
- When a commit removes the binding `fleet-policies` from `foundation`, and
  the operator runs `bootwright apply`
- Then the plan lists the add-on run with `apply.undeclared-owned` and the
  `destroy` command that removes it
- And Bootwright removes nothing, and the engine goes on applying the folder

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `apply.immutable-field-changed` | blocked | An `immutable` field of a `present` thing changed ([plan](plan.md)). | Restore the value in `foundation` and run `bootwright apply`. Or run the `destroy` command that the message names, then `bootwright apply`. |
| `apply.pending-object` | blocked | The request of a `partial` step differs from the recorded one ([plan](plan.md)). | Restore the declaration that the record holds and run `bootwright apply`. Or run the `destroy` command that the message names, then `bootwright apply`. |
| `apply.step-failed` | failed | APPLY-4; APPLY-8 with proof that nothing of the attempt still works; also a firmware setting that does not read back ([machines](../base/machines.md)), a Ceph resource whose read-back differs ([ceph-resources](../base/ceph-resources.md)), a release origin that cannot be read ([services](../base/services.md)), a push that the server refuses ([git](../gitops/git.md)), a host package that the repositories cannot supply ([controller](../base/controller.md)), and a host validation or install that the installer reports as failed ([openshift](../base/openshift.md)). | Read the message and `bootwright logs --operation <id>`, fix the cause, and run the same command again. |
| `apply.dependency-not-done` | blocked | APPLY-5 | Handle the diagnostic of the step that the message names, then run `bootwright apply` again. |
| `apply.waiting-for-git` | waiting | APPLY-12; also a step of `destroy` that needs the Git server ([destroy](destroy.md)). | Run the same command again when the Git server answers. If the server is lost (a `destroy` waits for it), run `bootwright apply`, which builds it again, then the same `destroy`. To change the input in the meantime, use `bootwright context update --local`. |
| `apply.undeclared-owned` | note | APPLY-2; also a member that a Ceph resource no longer lists and that stays on the cluster ([ceph-resources](../base/ceph-resources.md)). | Nothing, to keep the thing. To remove it, run the `destroy` command that the note names. |
| `apply.initial-field-changed` | note | An `initial` field of a `present` thing changed ([plan](plan.md)). | Nothing. The new value is used when the thing is next created. For a value that Git owns, change it in Git. |
