# Consent

- **Area:** `safety` (rules `SAFETY-n`, codes `safety.*`)
- **Owns:** The acceptance id, classes of sensitive effects, confirmations,
  and the second approver
- **Related:** [safety](safety.md), [evidence](evidence.md),
  [preview](preview.md), [cli](../cli/cli.md)

## Model

Before a plan changes something, three questions are open. Each has one
answer, and there is no fourth way.

| Question | Who answers | How |
| --- | --- | --- |
| Is it true? | Bootwright | It observes. An answer that contradicts a person wins. |
| Is it true, and Bootwright cannot see it? | The operator | A **confirmation**: one sentence in the plan, for one exact subject. |
| Is it wanted? | The operator | The **acceptance id** of exactly this plan. |

One acceptance answers for the whole plan: its sensitive effects and its
confirmations. No file is written for it. Two cases need more than the
operator's word:

- Another writer could still be alive. Then the controller administrator
  proves that it is cut off ([fencing file](evidence.md#fencing-file)).
- The environment asks for a second person. Then that person approves the
  same acceptance id ([below](#second-approver)).

Example of a plan that asks for both, a class and a confirmation:

```
data-loss  KubernetesCluster/east     remove the cluster 6f1c…, 3 disks
confirm    KubernetesCluster/east     "No consumer outside this platform
                                       uses 6f1c… any more."
                                       If false: that consumer loses its data.
Acceptance id: 3f9a1c0b2e7d
```

## Rules

### Acceptance

An answer, `--yes` or a matching `--accept` accepts an ordinary change.

- **SAFETY-4** Bootwright MUST do a sensitive effect only after the operator
  has accepted the acceptance id of the plan. `--yes` never accepts a
  sensitive effect or a confirmation.
- **SAFETY-19** The acceptance id MUST be the first 12 hex digits of the
  SHA-256 of a canonical encoding of exactly these fields, in this order:

  1. the context id
  2. the command path
  3. the resolved scope, including `--with-bindings`
  4. the selected recovery point, disposition or release choice
  5. the pinned commit of `blueprint`
  6. the pinned commit of every GitOps repository that the plan uses, by
     repository name
  7. the operation id of each unfinished operation that the plan takes over
     or resumes
  8. the controller tools and the extensions that the plan runs, each with
     its SHA-256
  9. the subject and SHA-256 of each fencing file that the plan rests on
  10. the ordered list of sensitive effects, each with the class, object and
      identities of SAFETY-20
  11. the ordered list of confirmations, each with the name and subject of
      SAFETY-69
  12. the list of confirmations that the operator left out (SAFETY-83)

  A field that the command does not have is empty. Each build chooses the
  encoding: an id holds only for the build that showed it.

- **SAFETY-20** Each sensitive effect in that list MUST name its class, its
  object and the identity that it acts on. For
  [changed content](../trust/trust.md), the shown effect and the acceptance id
  MUST include the reference, the previous and proposed identities (both
  digests for content addressed by digest) and every affected consumer. They
  never include secret bytes.
- **SAFETY-21** Bootwright MUST show every sensitive effect of a plan with its
  class, every confirmation, and the acceptance id, before it asks.
- **SAFETY-22** If the id given with `--accept` does not match the acceptance
  id of the plan, Bootwright MUST refuse the command with
  `safety.acceptance-required` before any change.
- **SAFETY-23** Bootwright MUST NOT let an acceptance select a target or relax
  a check.
- **SAFETY-24** With `--dry-run`, Bootwright MUST show the same sensitive
  effects, confirmations and acceptance id that the command would act on, and
  change nothing.
- **SAFETY-47** For a command that takes `--accept`, Bootwright MUST show an
  acceptance id for every plan that changes something, with or without
  sensitive effects.
- **SAFETY-48** Bootwright MUST take `--accept <id>` as the acceptance of a
  plan whose acceptance id equals `<id>`, with or without sensitive effects.
  `--yes` accepts only a plan without sensitive effects and confirmations.

A wrong id typed at the question means no. The commands of CLI-31 take the id
only at the question ([cli](../cli/cli.md)). To work without a person, take
the id from `--dry-run`. It stops working in another context, after the
hardware behind a name changes, or after a merged commit that the plan uses.
`operation resume` keeps the pins (PLAN-5), so a new commit does not change
its id. [Evidence](evidence.md) covers an identity that is learned only while
the plan runs.

### Confirmations

- **SAFETY-68** Bootwright MUST observe by itself each fact that an operation
  of an interface or a documented vendor tool can show, and MUST NOT ask for
  a confirmation of it.
- **SAFETY-69** When a step rests on a fact that Bootwright cannot observe,
  the plan MUST show a confirmation with these parts:

  | Part | Content |
  | --- | --- |
  | Name | From the [list](#list-of-confirmations) or from the descriptor of the extension. |
  | Sentence | What is true, as the operator would say it. |
  | Subject | The object with its native identity, generation and version, as recorded or as just observed. |
  | Step | The step that waits for it. |
  | Risk | What happens when it is false. |

- **SAFETY-70** The acceptance of a plan gives the confirmations that the plan
  showed, except those left out (SAFETY-83), and nothing else gives one. A
  confirmation holds only for that subject and only in the command that took it.
  A later command that continues the step asks again. Only `branch-protected`
  and `administrators-only` last longer (COMPATIBILITY-51, COMPATIBILITY-54).
- **SAFETY-83** With `--leave-out <name>:<step>`, once for each, the operator
  MUST be able to keep a confirmation out of the plan. `<step>` is a step as
  the plan prints it, or `<Kind>/<name>` for all steps of an object. That
  step, and what needs it, then stay `waiting`
  (`safety.confirmation-required`) and the rest runs, whatever code the owner
  of the confirmation names for a missing one. A name that the plan does not
  ask for is refused (`cli.usage`). So nobody confirms what is not true yet to
  get the other steps done.
- **SAFETY-71** Right before the effect, Bootwright MUST observe again what it
  can see of the subject. When that is not what the confirmation named, or
  contradicts it, the confirmation is void and the step is blocked
  (`safety.confirmation-required`).
- **SAFETY-72** A fact that can become true only while the plan runs MUST be
  shown in the plan as a later confirmation. When everything else that can run
  has ended, the step is `waiting` (`safety.confirmation-required`), and the
  next command shows the sentence with the subject that exists by then.
- **SAFETY-73** Bootwright MUST record each given confirmation with its parts,
  the local account and the time. Output, logs and reports call it "confirmed
  by the operator", never an observation.
- **SAFETY-74** A confirmation MUST NOT replace an ownership proof, a disk or
  machine identity, the answer of an observation that gave none, or a fencing
  file. A source that Git declares absent is no such observation (VERSIONS-29).
  After it, the checks of the step still decide.
- **SAFETY-75** An extension or an add-on that needs a confirmation MUST
  declare it in its descriptor (`confirmations`: name, sentence, subject
  fields, risk). The core shows, records and checks it like its own, and gives
  the call only the ones that were confirmed ([protocol](../core/protocol.md)).

### List of confirmations

The owner states when its confirmation is needed. A name that is not here or
in a descriptor does not exist.

| Name | Sentence | Owner |
| --- | --- | --- |
| `attempt-stopped` | Nothing of attempt n of this step still works at the named place. | [evidence](evidence.md) |
| `consumers-released` | No consumer outside this platform uses the thing any more. | [destroy](destroy.md), [retirement](retirement.md) |
| `receiver-ready` | The named owner can manage the thing without Bootwright. | [retirement](retirement.md) |
| `vendor-procedure-done` | The named manual step of the vendor's procedure is done. | [maintenance](maintenance.md) |
| `member-isolated` | The named member is lost for good, cut off and cannot join again. | [destroy](destroy.md), [maintenance](maintenance.md) |
| `forgotten-stopped` | What was forgotten under this name no longer runs and writes nowhere. | [destroy](destroy.md) |
| `data-restored` | The vendor's restore of the named service ended, and a sample was checked. | [recovery](recovery.md), [fleet](../gitops/fleet.md) |
| `branch-protected` | The named branch of the external server refuses a push that is not reviewed. | [compatibility](../gitops/compatibility.md) |
| `administrators-only` | Only administrators of the platform can change the named branch of the external server. | [compatibility](../gitops/compatibility.md) |
| `release-supported` | The vendor supports the shown installation of this release, or the shown update to it, today. | [versions](../gitops/versions.md) |
| `credential-overlap` | The old and the new credential both work at the named service. | [rotation](../trust/rotation.md) |
| `credential-released` | No holder outside the plan uses the old credential any more. | [rotation](../trust/rotation.md) |
| `trust-rolled-out` | Every client outside the plan trusts the new authority. | [rotation](../trust/rotation.md) |

### Second approver

- **SAFETY-76** `Environment.spec.approval` is `operator` (the default) or
  `independent`. With `independent`, a plan with a sensitive effect or a
  confirmation also needs the approval of a second person or of a policy
  service, in
  `/etc/bootwright/approvals/<context-id>/<acceptance-id>.json`, a
  [protected file](evidence.md) with [these fields](#approval-file). Without
  it, Bootwright MUST refuse before any change (`safety.approval-required`)
  and name the path and the whole SHA-256 of the plan (SAFETY-19). The file
  holds that value, because two plans could share the first 12 digits.
- **SAFETY-77** The approval counts only when `approvedBy` differs from the
  account that runs the command. That is the calling account of the session
  ([access](../trust/access.md)), not `root`.
- **SAFETY-78** A plan whose `blueprint` changes `independent` to `operator`
  MUST list that as a `trust` effect and still needs the approval. The value
  of the last accepted plan of the context decides that, not the new one.

`independent` separates duties. It does not limit a person with root on the
controller, who can write the file.

### Classes of sensitive effects

- **SAFETY-25** Bootwright MUST give every effect the strictest class that any
  of these states: the table below, the `class` of the operation, the
  spec that owns the effect, and the implementation or package that does it.
  So an extension or a package can make a class stricter, never weaker
  (EXTENSIONS-13). A sensitive class is stricter than an ordinary change. If
  they name `data-loss` and `trust` for one effect, Bootwright MUST list the
  effect under both.

The owner file states what the effect names. The spec of an extension has a
table with its own effects.

| `data-loss` effects | Owner |
| --- | --- |
| Overwriting or erasing a disk. | machines |
| An operating system install on a disk. | os |
| The install of a cluster member on a disk, also when the member joins later. | clusters |
| Removing content that the desired state and Git cannot create again: a cluster, an object in a cluster that holds data, the disks of a virtual machine, registry content, the content of the Git server. | destroy |
| Removing an add-on run from a living cluster when it has a `k8s` step or a placed Secret. The effect names the run and the cluster. | destroy |
| Removing externally managed contents with a cluster. | destroy |
| Direct ejection of physical media without a Bootwright receipt. The effect names the Machine, its hardware identity and the SHA-256 of the reported media address. | machines |
| A hard power stop or restart (`--hard`) of a Machine recorded as a member of a cluster. The effect names the cluster. | machines |
| Ending a credential that was given to a holder outside the plan. | rotation |
| Replacing a fleet route on a verified change of active hub. | fleet |
| Every `undo` playbook of a package. | packages |
| Every `forget`. | destroy |
| Removing a revoked extension without the check of what it left on the host. | extensions |
| `git publish --force`; a `git import` that makes commits unreachable; `git delete` of a copy that has commits the server lacks. | git |
| Removing the managed Git server after its last sync back failed. | destroy |
| `context delete`. | state |
| Displacing credentials or records with `recovery restore --replace`. | recovery |
| Selecting an older recovery point, or accepting uncovered changes or unrecoverable data in a recovery. | recovery |

| `trust` effects | Owner |
| --- | --- |
| A host key that `machine trust` records, new or changed. Host keys that Bootwright makes for its own install are not an effect. | trust |
| A new or changed declared exception to TLS verification. | trust |
| A new or changed CA bundle that verifies an endpoint, including a new version of a `caBundle` Secret. The effect names the old and new fingerprints and every affected endpoint. | trust |
| A Secret placed where it was not placed before. | secrets |
| A non-default source added or changed, or changed content under a recorded reference, even at a trusted endpoint. A package with conflicting bytes still fails its trust checks. | trust |
| Adding a package that the build does not ship to the catalog. The effect names what TRUST-54 lists, for an extension also what EXTENSIONS-12 lists. | trust |
| With `approval: independent`: the first use in this context of an extension identity that the build does not ship, so that the second person sees it. | extensions |
| The first list of others who can change an administrative repository, and each added writer or cluster (COMPATIBILITY-55). | trust |
| The first run in this context of an add-on identity (name, version and SHA-256) that the build does not ship, or a binding whose package identity changes. The effect lists the `localhost` plays of the package. | trust |
| An add-on step whose package declares `trust` for a value input that the binding sets. The effect names the action, the target, the binding, the shown inputs and the pinned versions of the bound Secrets. | packages |
| New or wider direct delivery rights, or a package transfer. | engine |
| Creating or widening a GitOps project grant, including a new target, source, namespace, kind or administrative role. | engine |
| Giving the engine administration of a whole cluster. The effect names the cluster. | engine |
| Publishing to a branch that an engine already follows. The effect names the repository, the branch, the expected commit and the new one. | compatibility |
| Repairing Git access. | rotation |
| Presenting a newer version of an access login to an `operation resume`, a maintenance command or a removal. The effect names the Secret, both versions and the steps. | secrets |
| Taking back a marked thing that has no record, or in place of a recorded one that is gone. | safety |
| Turning off the second approver. | this file |
| Recording a Git server as lost during `recovery activate --point`. The effect names the server. | git |
| `recovery restore`, replacement of a Git writer, or resumption of branch tracking after recovery. | recovery |
| Transfer to an external owner during detach. | destroy |

### No bypass

- **SAFETY-42** Bootwright MUST NOT offer a flag that skips or relaxes a
  safety rule.

`git publish --force` is no such flag: it forces Git history under the
acceptance id.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `safety.acceptance-required` | refused | SAFETY-22, SAFETY-48: a plan with sensitive effects or confirmations ran without `--accept`, `--accept` named a wrong id, or `--accept` was given for a plan that changes nothing. | Review the sensitive effects and confirmations with `--dry-run`. Then run the command and type the id, or pass `--accept <id>`. |
| `safety.confirmation-required` | waiting | SAFETY-71, SAFETY-72, SAFETY-83: a step needs a confirmation that could not be asked before or that was left out, or the subject of a given one changed. | Check the fact that the message names. Then run the same command again and accept the plan that shows it. |
| `safety.approval-required` | refused | SAFETY-76, SAFETY-77: the environment asks for a second approver, and the approval of this acceptance id is missing or not valid. | Give the acceptance id and the plan of `--dry-run` to the approver. When the file is at the path that the message names, run the command with `--accept <id>`. |

## Fields

### Approval file

`/etc/bootwright/approvals/<context-id>/<acceptance-id>.json` (SAFETY-76)

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `acceptance` | The acceptance id, as in the file name. |
| `plan` | The whole SHA-256 whose first 12 digits are the acceptance id. |
| `approvedBy` | The account of the approver, or the name of the policy service. |
| `reference` | Optional: the change ticket or the report. |
| `checked`, `expires` | RFC 3339 times, at most 24 hours apart. |
