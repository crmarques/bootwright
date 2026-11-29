# Lifecycle audit 006, follow-up 001 — Progressive reconciliation

Codex, 2026-11-29. The [source audit](../../report-fable.md) assessed the full
lifecycle at `91f6e71b9`. The subsequent apply and destroy review used
`a8e149aed`. This round reassesses field admission, ownership, history and
recovery at `b65a5ead5`, after the [X798 safety fixes](../../../../specs/milestones/delivered.md#x798--bind-lifecycle-approval-to-its-effects-and-preserve-recovery-scope).
The plan is a proposal for future decisions.

[Executive summary](#executive-summary) · [Remaining work](#remaining-work) ·
[Quality assessment](#quality-assessment) · [Implementation plan](#implementation-plan) ·
[Verification and limits](#verification-and-limits) · [Complete findings](#complete-findings) ·
[Structured ledger and retained output](#structured-ledger-and-retained-output)

## Executive summary

**Start by explaining every proposed change. Admit zero field updates in that release.**
Next, let operators see which revision was selected, which attempts ran, and
which values Bootwright could actually prove. The first proposed write accepts
one replacement of an existing `Network.spec.description` after a completed
apply. The field is explicitly inert. The observable success is a new accepted
desired revision, zero adapter calls and the same owner for eventual destroy.
This exercises most of the new machinery without risking a network change.
[Network field contract](../../../../specs/api/networks.md#network)

Four design gaps remain open in this review. The existing state machine is a
sound basis for exact continuation and the five shipped scenarios. Its field
display, ownership fold and operation records each answer a narrower question
than live field updates require. Advance only when one scenario has its own
proof and recovery path. A native update and a successor over a partial apply
are separate decisions. Either can stay deferred indefinitely. The source
audit's 380 findings and 14 refuted candidates retain their historical
dispositions.

## Remaining work

| ID | What the current evidence establishes | Consequence |
| --- | --- | --- |
| R1 | `objectFields` caps sorted changes at 32 paths. Open maps and some lists yield one display path. The revision digest covers files and markers beyond the selected effective catalog. [Display comparison](../../../../internal/reconciliation/lifecycle/diff_compare.go) · [Input identity](../../../../internal/reconciliation/lifecycle/decision.go) | An allowed path in the display cannot clear the rest of the input. Use a complete typed delta with an explicit failure when the work exceeds its bound. |
| R2 | `Compare` compares frozen block effects. The additive path requires a new block. The ownership fold rejects a repeated live block ID and tracks the operation that created each holding. [Effect comparison](../../../../internal/reconciliation/delta.go) · [Additive plan](../../../../internal/reconciliation/lineage.go) · [Ownership fold](../../../../internal/reconciliation/ownership.go) | Accept an inert revision separately from creating effects. A native update needs a way to amend a holding and still destroy the original incarnation exactly once. |
| R3 | The operation index names the current operation. Interrupted registration can leave an unindexed directory. Continuation rewrites the operation's state. Numbered attempts and resolutions survive, and some unselected input revisions can be collected. [Operation records](../../../../specs/state-reconciliation.md#operation-records) · [Revision collection](../../../../specs/contexts.md#publication-and-collection) | Build history from committed links and receipts. Returning all directories, grouping by timestamps or showing the final operation status alone gives a misleading history. |
| R4 | The context guard protects unfinished apply input. A missing block record can read as pending. Name-derived ownership still admits same-name ambiguity, and a retained physical consumer's quiescence is unresolved. [Frozen input](../../../../specs/contexts.md#frozen-input-and-provenance) · [Contradictory records](../../../../specs/state-reconciliation.md#contradictory-records) · [B568](../../../../specs/milestones/backlog.md#b568) · [B571](../../../../specs/milestones/backlog.md#b571) | Preserve the old continuation until a successor publishes. Require positive identity and effect evidence wherever a proposed update could touch a native object or disrupt a consumer. |

## Quality assessment

A field name describes intent. Updating it safely also depends on the
operation, lifecycle state, implementation, native identity and other consumers.
The alternatives differ most when one of those conditions changes.

| Alternative | Assessment |
| --- | --- |
| Add a mutable flag to each public schema field, or keep a YAML path list in the CLI | Easy to discover. A single flag would give the same answer for replacing a value, clearing it, switching providers and editing it after an interrupted apply. A CLI list also leaves other callers unguarded. |
| Let each adapter attempt a generic patch or rerun its create procedure | Reuses execution code, but can recreate objects, regenerate credentials or overwrite another writer. It has no complete view of dependent blocks or the removal lineage. |
| Have Reconciliation enforce a closed set of typed rules supplied by the owner of each field | **Recommended.** One service decides for preview and execution. The schema defines a path's meaning, the capability proves its narrow effect, and the engine can reject the entire proposal. New fields can ship individually. |
| Keep raw before/after snapshots, replay logs or introduce a separate event store | Snapshots and logs can disclose credentials and confuse intended values with observations. A second authoritative store introduces a second commit boundary during recovery. Use bounded receipts at the existing publication points and derive a read-only view. |

Kubernetes demonstrates both field ownership conflicts and conditional updates
against a resource version. Bootwright should require an equivalent native
precondition for its first live field, with no force path. Terraform's saved
plan illustrates the value of review and the disclosure risk of storing full
plans containing hidden values. For Bootwright, the review handle should
identify an exact, private, secret-safe decision. These are design inferences.
[Kubernetes field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/#conflicts) ·
[Kubernetes conditional updates](https://kubernetes.io/docs/reference/using-api/api-concepts/#updates-to-existing-resources) ·
[Terraform saved plans](https://developer.hashicorp.com/terraform/cli/commands/plan)

## Implementation plan

### 1. Classify the complete proposal in read-only mode

Start with one consumer in the existing comparison journey. Read the frozen
baseline and candidate under the shared lock. Identify authored changes, then
derive their effective changes after selection, defaults and inheritance.
Use structured path segments and the schema's list semantics for keys, sets
and ordered lists. Preserve distinctions between absence, explicit null where
admitted, zero, replacement, addition and deletion. Compare both full inputs,
including paths, acquired content and markers. Treat unexplained bytes,
unknown schema, ambiguous list identity, out-of-scope objects, an unavailable
baseline or a comparison limit as blocking. Show cosmetic differences as such
where proved. They receive no implicit permission to change the accepted revision.

Use the existing `Compare` for block effects and account separately for the
plan envelope, dependency closure, consumers, reservations, material bindings,
build contracts and inverse/removal targets. Every change must be accounted
for on **both** sides. A rule can accept a source change only if the derived
effects are exactly the ones it declares. Start with every rule disabled for
execution. A disabled or unknown rule and a mixture of allowed and unsupported
changes refuse the whole proposal before binding, registration or dispatch.
Stage selection, targets and confirmation cannot hide an unsupported change.

**Proposed rule shape.** Reconciliation owns matching, scope checks and the
default refusal. A domain owns its inert-field declaration, or a specific
capability implementation owns its native rule. Each registration supplies the
following information.

| Part | Required meaning |
| --- | --- |
| Identity | Stable rule ID and semantic revision, public kind, exact typed field path, supported operation and exact implementation or domain scope. An ambiguous match refuses. |
| Admission | Allowed lifecycle states, old/new value predicate, required companions or forbidden combinations, complete affected block set, impact class and maximum scope. Initially one leaf on one existing object. |
| Execution and recovery | Desired-only or field-specific native operation, precondition and postcondition, safe replay or refusal, owner of the resulting evidence, and effect on eventual destroy. |
| Exposure and approval | Display and history projection, redaction, applicability of interactive approval and eligibility for unattended execution. The reviewed decision binds the rule revision. |

Generate the discoverable support table from these registrations. A read-only
catalog entry can list kind, implementation, path, operation, lifecycle scope
and whether the running build supports preview or execution. The contextual
diff gives the verdict for this particular object and revision. A descriptor can
serve discovery and shadow evaluation while execution stays closed. Implement
the native port with its first qualified consumer. Avoid wildcard paths,
editable runtime allowlists and generic adapters. Adding a rule requires
schema-path and overlap checks, an omission/deletion test, mixed and overflow
refusals, an independently reviewed capability proof and a versioned recovery
test. Disabling a rule must stop new admissions and leave an explicit route
to resolve, continue or remove previously registered work with its frozen contract.

**Exit evidence:** the same proposal yields deterministic reasons through the
engine and CLI. Include an unsupported 33rd path, an ignored file edited beside
the allowed leaf, a default affecting a second object, a changed inverse, an
unknown implementation and a failed compile. Assert zero effects and zero
durable writes. Continue to run the existing five-scenario guard.

### 2. Publish history before enabling reconciliation writes

First expose an **offline, read-only view** of the selected revision and the
reachable registered operations, blocks, attempts and resolutions. Use the
shared read lock. Include unsuccessful attempts beneath an eventually
successful apply and label missing revisions or observations unavailable.
Give the operator operation and attempt IDs for support. An earlier desired
value reconstructed from input and a recorded completion each carry their own
source. A live observation is evidence only for the fields and time it covers.
The current diff overlay includes authored values for unobserved fields.
[Comparison semantics](../../../../specs/state-reconciliation.md#comparing-desired-and-real-state)

Extend the owning publications in independently testable increments. Desired
selection and invocation receipts precede the inert pilot. The capability
supplies its field-specific before/after receipts with the first native rule,
before that rule can dispatch.

| Fact to retain | Publication and contents |
| --- | --- |
| Desired selected, including a revision never applied | Workspace publishes a bounded receipt with the revision selection. Link previous and new revision identities and allowed field summaries. Record acceptance for reconciliation as a separate fact linked to the owning apply. Collection may leave only the summary. |
| Apply admitted, failed, paused, canceled, succeeded or interrupted | Registration links to the previous **published** operation independently of creation, removal and replacement links. For each actual admitted invocation, record its identity, selection, revision, start and terminal outcome. Attribute its attempts and resolutions by ID. Recovery can establish interruption or an unknown outcome if the process died. A retry appends a new invocation. |
| Real field observed before or after an attempt | The capability records a bounded, typed before-observation with native incarnation and version in the acknowledged preparation, before the write. Record the post-observation with completion or a later resolution. Include field coverage, source, time and verdict. Preserve the failed attempt and append later evidence. |

History should answer, for example, “revision B was selected, attempt 1 lost
its response, resolution 1 later observed the requested value.” The failed
invocation stays visible. A matching value alone cannot attribute the write
to Bootwright. When nothing observed a field, show “unobserved”. Two samples
establish a difference between their times. They cannot date all intervening
changes. Out-of-band drift is visible historically only if an operation sampled
it. Persisting a separately requested inspection would need its own explicit
checkpoint and retention decision. Preview and admission refusals return
their reasons directly and create no apply or effect record. History starts
at the first supported receipt for each fact, with explicit gaps for older operations.

For a changed record contract, test existing supported records and
continuation across builds under the project's fixed-version policy. When a
build cannot interpret a frozen rule or record, identify the compatible build
and the safe continuation or removal path. Reconstruct no historical value
from today's registry or the current contents of the input directory.

Use private, bounded, typed projections. Store old and new values only for
explicitly safe fields. For free text record the field and change type, for
sensitive material use only permitted references. Exclude raw manifests,
adapter payloads, credentials, secret-derived value hashes and authorization
tokens from the history projection. Order by durable sequence with timestamps
as context. Put limits on records, reads and pagination. History and effect
receipts must fit before admission, including space for an unknown outcome,
resolution and the whole lineage's removal. At the limit, refuse new work
while recovery stays available. Define retention, truncation markers and purge
behavior under B258 before enabling repeated successors. Protect referenced
lineage, unresolved evidence, bindings and removal reserves.
[Store bounds](../../../../internal/reconciliation/operationstore/records.go) ·
[Retention work](../../../../specs/milestones/backlog.md#b258)

**Exit evidence:** selected but never applied, failed then successful retry,
lost reply followed by resolution, crash before publication, interrupted
registration, exhausted space, collected revision, corrupt link and context
purge. Verify the human and JSON output for each. A history read performs
no probe or write. A torn or unindexed record never appears as admitted.

### 3. Accept one inert desired change after a completed apply

Pilot only replacement of an already present `Network.spec.description` on
one existing selected Network. Start with a single ordinary completed apply
and consistent, fully proved records. Compare against the last accepted intent
anchored to that apply. Require one changed scalar, identical source paths
and markers, and byte equality outside that scalar in the initial grammar.
Require equal full effect plans, bindings, ownership, inverse targets and
execution contracts. Respect D155's incarnation prerequisite for later
deltas when promoting this first write. An exception for a receipt-only
change would need an explicit owner decision. The read-only stages can
ship independently. [D155](../../../../specs/milestones/backlog.md#d155)

Adding or clearing the field, changing VLAN or MTU,
changing a second description or combining a comment edit with the replacement
all refuse in this pilot.

Publish a desired acceptance receipt atomically against the expected current
selection, previous acceptance and operation head. The original apply keeps
its frozen input and ownership. Settle, diff, status and handoff readiness,
context-update warnings, next actions and the existing additive admission
all need the accepted desired baseline. Destroy and exact recovery read the
effect owner. A newly selected revision stays only selected until acceptance
publishes. A repeat of that acceptance settles. Native history contains no
new observation. Start interactive, name the exact context and path, and say “desired revision
accepted, no native changes”. No new authorization token is needed here.

**Exit evidence:** kill before and after publication, race two candidates,
repeat the accepted one, check readiness, then preview and apply an already
supported add-on addition and destroy the lineage. Also select a third
unsupported revision and check the warning, diff and next action. Exactly
one acceptance becomes visible and accepting the description calls no host.
The original inverse and custody still remove the original effect.

### 4. Qualify one native replacement after success

Keep the executable inventory empty for native updates until a candidate
passes all gates. A small-looking example is `CephObjectUser.spec.displayName`.
Its create path can generate S3 credentials, and `UserWorker.user_intent`
includes the display name in both the ownership marker and the key custody
scope. Changing it today can strand the original credentials. Investigate
this as a **rejected pilot today**. Pool quota changes affect capacity,
replication affects durability, node labels can affect scheduling, and
network or disk edits can interrupt access or destroy data. Each warrants
its own future decision.
[Object user field contract](../../../../specs/ceph-resources.md#cephobjectuser-field-record) ·
[Marker and custody implementation](../../../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_object.py)

A qualifying first native rule must replace one explicitly set scalar in
place on one proved incarnation, with no recreation, reboot, consumer outage,
credential change or data loss. Require B568 where native ownership is
name-derived, and B571 before admitting any scenario relying on physical
consumer quiescence. A Ceph pilot also needs lineage-stable owner/FSID and
stable key custody. Require a field-specific read and a conditional write
using the expected old value and native generation, or a proved equivalent
fence covering other writers. A local lease alone cannot fence a native writer.
Take the precondition again at dispatch. If the native system offers no safe
primitive, the field remains read-only.
[Ceph lineage prerequisite](../../../../specs/milestones/m2.md#b79)

Compare last accepted value, requested value and fresh native evidence. If
the target is absent, foreign, unknown or drifted, stop. A native value that
already equals the request before a registered attempt is a conflict with an
unexpected baseline. Adoption would require a separate decision. If
interrupted after dispatch, resolve the *same* attempt against its stable
identity and receipt. A proved target value can resolve the effect under the
capability contract. A proved unchanged old value permits a fresh conditional
attempt only when the earlier write cannot still arrive. Otherwise record
unknown and block further mutation of that holding.

Register an immutable successor for the update. Preserve the original creator
and native incarnation in the ownership fold and route current desired value,
last proved effect and custody to their respective records. Destroy operates
on one holding with one inverse across success, failure and interrupted
updates. Reverting a desired edit is a newly reviewed change. A failure
triggers observation and recovery, never an automatic rollback.

**Exit evidence:** two competing writers, same-name replacement, stale
preview, lost reply, late completion, denied precondition, changed credential
or rule version, failed post-proof and destroy after each interruption.
For the RGW candidate additionally prove unchanged keys, capabilities,
suspension and working custody readback through eventual destroy. Qualify the
first native setter with independent review and operator acceptance on an
isolated target. Only then consider a second rule.

### 5. Consider one deliberately paused partial apply

Defer this decision until exact replay, history and successor publication have
been qualified. Start only at an intentional pause with a consistent ordinary
apply. Constrain the change to one declared rule for a never-attempted block
beyond that boundary. Prove zero attempts from consistent block and attempt
records, including absence of preparation, resolution, custody or a worker in
flight for that block. Prove the complete transitive impact stays on the
unstarted side. Re-prove identity and prerequisites for retained effects.
Any affected started block, failed or unknown attempt, ambiguous pending
record, changed binding, inconsistent evidence, or active removal refuses.
Initially exclude additive, restored, trimmed and preparation lineages.

Keep the frozen input runnable throughout review. A partial proposal uses an
explicit candidate input that can be previewed without changing selection.
On admission, publish immutable candidate and successor with one commit point
under the established lock order. If the stores require separate writes, use
a recoverable intent with one authoritative head and finish publication before
any dispatch. Before that point the operator can continue the old operation.
After it, recovery recognizes exactly one successor, carries prior proofs and
runs only admitted pending work under its frozen request. Preserve the
operator's stage and target limits, and account for removal across both
operations. Never silently widen a bound or run old and new plans together.

**Exit evidence:** kill on both sides of each publication and dispatch,
race candidate selection with plain continuation and destroy, then verify
one runnable head, no replay of a realized effect and exactly one inverse per
holding. A generic changed-input apply after failure remains outside this slice.

### Operator journey and approval

Use existing command families. A proposed `status --history` view could show
the sequence within the selected context and drill into one operation's
attempts. Ordinary status stays focused on what the operator can do next.
For design purposes, `diff` explains the
whole proposal and `apply --reconcile --dry-run` previews the exact future
decision. The proposed `--reconcile` opt-in is reserved for an explicitly
promoted write slice. Plain apply keeps its existing journey. Offline output
can say “eligible for live checks”. A preview that depends on a live reading
states whether the check ran and when. Every mutation rechecks the decision
under the exclusive lease and rechecks the native precondition at dispatch.
Ordinary reads and previews make no durable acceptance.

Show context, operation and revision, object, exact path and operation, rule
revision, effect scope, reason and next safe action. For example, a proposal
changing both description and MTU says “blocked as a whole”, names MTU and
suggests removing the MTU change and previewing again. On contradictory
native evidence, suggest inspection. On an unfinished apply, offer exact
continuation only when possible. Keep the same stable reasons in a single
JSON document, deterministic order and a distinct nonzero refusal status
for executable previews and execution. A read-only diff can succeed while
reporting blocked rows as data. Display safe values or show that a value was
withheld. A summary that omits rows states how many and retains the overall
verdict.

Start every new write scenario interactive. Reject noninteractive input and
`--yes` for those scenarios until unattended approval has its own decision.
Bind confirmation to the displayed decision and invalidate it if the basis
changes while the prompt is open. Revisit unattended approval only
after the first native rule is qualified. Prefer one applicable
`--authorize reconcile=<digest>` over a token per field. Bind it to the
context incarnation, operation head, baseline and candidate, field and verb,
rule and implementation version, complete effects and selection, and expected
native incarnation and version. Reject a missing, bare, stale, extra or
inapplicable token before registration. Completion or a changed head
invalidates replay. Previewing a different candidate requires a new approval.
`--yes` suppresses only a prompt where allowed. No token supplies missing
identity, allows drift, overrides a blocked field or substitutes for existing
loss gates. Keep destructive transitions out of the initial rules.
[Existing authorization semantics](../../../../specs/state-reconciliation.md#confirmation-and-authorization)

Each numbered package is independently deferrable after its predecessors.
Reconciliation and CLI own classification, Workspace and Reconciliation own
their respective history publications, the Network domain owns the inert
pilot, and the selected capability owns a native setter. Promote each write
through a named slice, with the state-machine row, decision tests, operator
journey and failure tests delivered together. The proposed partial rule also
needs its own field and workload selected at promotion.

## Verification and limits

The review followed the production decision, display, registration, attempt,
ownership and custody paths identified above. Seven existing targeted tests
passed across three packages. They exercise the current scenario guard,
inverse reset targets, observation permissions, plan publication order,
before-effect preparation, ownership routing and reserved removal capacity.
The new field classifier, receipts, CLI options and native update paths are
designs. The review ran no live apply, destroy or native setter. Product-wide
remediation of the historical source catalog was outside this round.

## Complete findings

R1–R4 are open design prerequisites. X798 is the delivered hardening baseline.
In the historical catalog each of the 380 verified IDs retains its source
finding and each of the 14 refuted IDs retains its refutation, qualified
**not reassessed in this round**. The historical ID sets are defined by the
linked source rows and are disjoint. No historical ID is closed by this plan.
[Verified findings and refuted candidates](../../report-fable.md#12-findings-catalog)

## Structured ledger and retained output

```json
{
  "baseline": "b65a5ead5",
  "round": 1,
  "open": ["R1", "R2", "R3", "R4"],
  "historical": [
    {"source": "report-fable.md#high-16", "count": 16, "each": "verified at source, not reassessed"},
    {"source": "report-fable.md#medium-126", "count": 126, "each": "verified at source, not reassessed"},
    {"source": "report-fable.md#low-238", "count": 238, "each": "verified at source, not reassessed"},
    {"source": "report-fable.md#refuted-candidates", "count": 14, "each": "refuted at source, not reassessed"}
  ]
}
```

The baseline check ran on 2026-11-29 at `b65a5ead5` using the pinned wrapper.

```sh
./scripts/go test ./internal/reconciliation ./internal/reconciliation/lifecycle ./internal/reconciliation/operationstore -run 'Test(ApplyAdmitsOnlyItsFiveScenarios|CompareIncludesTheKeptRootsABlockBlanks|AControllerStageInspectionCannotAuthorizeAnEffect|RegisterPublishesThePlanBeforeTheIndexNamesIt|PreparationIsPublishedOnceBeforeTheEffect|AnAdditiveApplyKeepsTheReserveOfItsWholeLineagesRemoval|TheFoldRoutesEachStepToItsCreatorAndListsWhatAppliesLeaveUnfinished)$'
```

```text
ok  	github.com/crmarques/bootwright/internal/reconciliation	0.008s
ok  	github.com/crmarques/bootwright/internal/reconciliation/lifecycle	0.015s
ok  	github.com/crmarques/bootwright/internal/reconciliation/operationstore	0.005s
```
