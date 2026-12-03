# Lifecycle soundness audit 009, follow-up 001: what audit 010 carries, and a pack for the rest

[Audit directory format](../../../README.md) · [Audit 009 navigation](../../README.md) · [Audit 009 report](../../report-fable.md) · [Audit 010 report](../../../010-lifecycle-coherence/report-fable.md)

Source audit: [audit 009](../../report-fable.md), assessed at `c35280a67`. Follow-up 001. Reviewer: Claude Opus 5.5, orchestrating Claude Sonnet 5.5 and Claude Opus 5.5 agents. Assessment date: 2026-12-02. Assessed: the audit 009 report and its finding data; the [audit 010 report](../../../010-lifecycle-coherence/report-fable.md) (commit `867064507`, tree `b98fa0e18`) and its plan data; the code at `b98fa0e18` where a cited file changed between the two trees. Main was at `050f9bb11` when this was written, while audit 010's phase 1 was in progress.

Scope: audit 010 says its plan absorbs audit 009's program (its [Appendix G](../../../010-lifecycle-coherence/report-fable.md#appendix-g-audit-009s-program-in-this-plan)), and its lanes were told not to report a 009 finding again. This follow-up checks, finding by finding, whether each of audit 009's 333 findings is still evaluated or carried by audit 010's plan, and packs what is not into work that fits between audit 010's phases. It is an editorial reassessment of two plans, not a fresh code audit: no product code was assessed except to confirm that a gap still holds at `b98fa0e18`. Like both audits, it authorizes nothing.

Sections: [1. Executive summary](#1-executive-summary) · [2. Remaining work](#2-remaining-work) · [3. Quality assessment](#3-quality-assessment) · [4. Implementation plan](#4-implementation-plan) · [5. Verification and limits](#5-verification-and-limits) · [6. Complete findings](#6-complete-findings) · [7. Structured ledger](#7-structured-ledger)

## 1. Executive summary

| Status in audit 010 | Meaning | High | Medium | Low | All |
| --- | --- | --- | --- | --- | --- |
| re-found | an audit 010 finding states the same defect | 3 | 20 | 19 | 42 |
| named-in-010 | audit 010 names the 009 finding and evaluates it | 1 | 20 | 21 | 42 |
| in-plan-text | an audit 010 package states the fix | 0 | 44 | 55 | 99 |
| package-only | carried only because audit 010 carries the 009 package; not evaluated again | 0 | 13 | 69 | 82 |
| partly-carried | audit 010 carries part; the rest is in this pack | 1 | 13 | 23 | 37 |
| dropped | nothing in audit 010 carries it; it is in this pack | 0 | 2 | 22 | 24 |
| disposition-only | audit 009 gave it no package; audit 010 says nothing | 0 | 0 | 6 | 6 |
| obsolete | no longer holds in audit 010's tree | 0 | 0 | 1 | 1 |
| total | | 5 | 112 | 216 | 333 |

Audit 010 evaluates or states the fix of 183 of audit 009's findings, four of the five High ones among them. It carries 82 more only by the name of a 009 package. 67 are carried in part, not at all, or were left by audit 009 with only a disposition. The consequential ones:

- **The lifetime limits are only half fixed.** Audit 010's phase 1 delivers the continuation fix of [S2-01](../../report-fable.md#s2-01) as a raised fixed ceiling, while its text still says a continuation is never refused. Its history compaction (WP8.21) runs only after a completed whole destroy, so a context that is never destroyed still fills its operation area, and nothing removes the 4,096 selection-receipt limit ([S3-04](../../report-fable.md#s3-04)).
- **A reproduced erase defect lost its schedule.** [C3-01](../../report-fable.md#c3-01): after an install is refused as foreign, the destroy its remedy names overwrites disks this context never wrote. Audit 009 fixed it in its phase 1; audit 010 keeps it only as a placement note of a window B package whose text and gates do not state it.
- **Removal gates and stops.** [E6-04](../../report-fable.md#e6-04) and [E7-04](../../report-fable.md#e7-04) (reproduced) lost the parts that tell an unreadable host from a live one and that give a partial root reset its own stop.
- **Two Medium findings are carried nowhere:** [C6-07](../../report-fable.md#c6-07) (one read of the Ceph cluster identity, and a marker that mixes fixed and changeable fields) and [X4-07](../../report-fable.md#x4-07) (the test that a patch build continues an unfinished operation is skipped in every gate).
- **Three 009 packages lost most of their content in the merge.** The spec and message sweep (009 P3.14) went into a dependency-graph package that covers none of it; the record schemas (009 P3.3) became a catalog of record kinds without member tables; the test seam (009 P4.2) lost its test builder.

The pack: 17 packages in three phases placed between audit 010's phases (G1 after its phase 1, G2 after its phase 4, G3 after its phase 7); 11 additions that ride audit 010's format windows because they move a record or a destroy plan; 37 audit 010 packages that must also close named 009 findings; and 8 owner questions that audit 010's decisions dropped. Nothing in the pack runs inside audit 010's phase 1.

## 2. Remaining work

Every audit 009 finding that audit 010 carries in part, not at all, or leaves with only audit 009's disposition, with what is missing and where this pack puts it.

| 009 finding | Severity | Status in 010 | What audit 010 lacks | Packed in |
| --- | --- | --- | --- | --- |
| [S2-01](../../report-fable.md#s2-01): policy trade-off: the 256-entry invocation ledger never compacts and strands a healthy context, refusing even the continuation of its own paused apply | High | partly-carried | Continuations are exempt only up to a fixed hard ceiling (a raised cap), so they are not truly exempt. The 009 fix (b), compaction of settled receipts at admission near the cap, is carried only in the narrower WP8.21, phase 8, which runs only over a completed whole destroy. A long-lived context that is never destroyed can still reach operations.retention-full through fresh, additive or preparation receipts, and its only exit is still destroy plus purge. | G1.6; Window B via WP8.21 |
| [C1-03](../../report-fable.md#c1-03): policy trade-off: one fingerprint per implementation makes any pin edit refuse destroy of a completed Ceph context with engine.other-build until its recorded commit is rebuilt | Medium | partly-carried | The production-readiness item to split the Ceph fingerprint per (implementation, kind) and per verb, the removal-compatible contract registry, and an engine.other-build message that names the moved contract section. No 010 text states any of these. | not packed |
| [C3-01](../../report-fable.md#c3-01): Erase counts an installation refused as foreign as started, so the destroy its remedy names overwrites the declared disks of a retained installation this context never wrote | Medium | package-only | Audit 010 keeps the pre-boot half of 009 P1.3 only as a placement note (its TD design and section 9.15 assign it to WP8.52, window B). WP8.52's outcome and gates never state the rule or test it, so it can be lost when WP8.52 is built, and it waits for window B where audit 009 fixed it in its phase 1. The code is unchanged at b98fa0e18. | G1.1; Window A1 via WP3.2 |
| [C6-07](../../report-fable.md#c6-07): Ceph blocks derive the cluster FSID and owner separately from their own apply operation, and object-user markers include mutable fields that could block future updates | Medium | dropped | Two parts. One read of {fsid, owner} from the cluster proof through ProvedCluster in place of FSIDFor(e.ApplyOperation, ...) outside bootstrap, which is P5.8's 'every Ceph step reads the cluster identity from one place'. And the split of the object-user marker into an immutable identity and mutable attributes. | Window A2 via WP6.2; Window B via WP8.3 |
| [E6-04](../../report-fable.md#e6-04): An unreadable target is still refused as 'still in use' with a stop remedy, and no removal gate names the exit for a host lost for good | Medium | partly-carried | The note cuts the start-power and stop-group remedies to WP1.13, whose text does not state the unproved/live split or the purge exit. The in-use (proveQuiescent) part is not cut by the note and stays in the WP1.12 text. No 010 finding restates it, though: Unproved treated as Live, and a KubeVirt Stop remedy offered for an unreadable target. A full purge-exit naming across all stops lands only with WP4.3, phase 4. No stops.md rows for the unreadable case are stated. | G1.2 |
| [E7-04](../../report-fable.md#e7-04): A failed or partial root-disk reset reports destroy.postcondition-unknown, whose catalog meaning says 'performed no effect' | Medium | partly-carried | The specific destroy.root-reset-unproved stop: certainty possible, a remedy that repeats the destroy and reads each reset by its mark, a message naming the Machine and the count of resets done, its catalog row, keep-going acceptance, and the test with two targets where the second reset is partial. | G1.2 |
| [P2-06](../../report-fable.md#p2-06): The operation record contract is split between prose and Go tags, with an undocumented member, a missing file in the layout tree, and size bounds missing from the bounds table | Medium | partly-carried | Member-level schema tables (deferredSourceProofs, created, updated) with a docs test that fails on a missing member, apply-invocations.json in the layout tree, one absence encoding for links, and possibly moving the 1 MiB/64 KiB/256 KiB bounds into the contexts.md bounds table (M4 adds owner and retirement columns but does not say it adds these rows). | G2.1 |
| [P4-07](../../report-fable.md#p4-07): The Staged destroy contract is one narrated mechanism; it needs a removal model with scenario tables | Medium | partly-carried | The single 'Removal model' restructure is not carried. Its five parts (what is removed, order, a gates table with when/reads/stop/remedy, a kept-host decision table by Machine kind, and exits per terminal state) are absent. So are the rewrite of the Removal ownership and Contradictory records prose (2020-2136) and 'each deferred design is an item'. A stop code and remedy for the leaves-with refusal are not explicitly given. | G2.2 |
| [P7-03](../../report-fable.md#p7-03): The store schema omits the X802 selection pointer, the receipt record and its directory; the commit protocol is told twice | Medium | partly-carried | The verification part of the fix: a docs test that compares each record table's rows with the json tags of the record structs (like TestDocumentedBoundsMatchCode). 010's M4 explicitly replaces it with a kind-level catalog test, so a future omitted member such as selectionSequence would again go undetected. | G2.1 |
| [P10-05](../../report-fable.md#p10-05): The status --history result and the apply-invocation ledger bound have no output contract, no outcome words and no bounds-table row in the specs | Medium | partly-carried | The output.md 'History results' contract: row shapes, paging (--history-cursor), coverage values, attempt states such as start-uncommitted, and the invocation outcome words. In 009 this was in slice W4.7 (P3.3), and WP4.17 turned that into a record catalog of durable records, not an output table. No 010 package states it. | G2.1 |
| [P12-01](../../report-fable.md#p12-01): The specs give no single decided identity model for an effect that outlives its creating operation, and deferred texts use incarnation with four meanings | Medium | partly-carried | Correcting the deferred texts that contradict the decision: reconciliation-scenarios.md design rule 1 and lines 101-105, which derive the Ceph owner and FSID from a merged lineage id, and B568's 'merge with the Ceph lineage id of B79' sentence. Also retiring 'incarnation' in its four meanings, and 009's optional lineage-identity layer, which 010's three layers replace. | G2.3 |
| [P12-02](../../report-fable.md#p12-02): Field-update items X800, X804 and X805 shipped without a decision or open item, and the later plan steps have no backlog item, which leaves a gap in the delivery trail | Medium | partly-carried | The retroactive decision naming X800-X806 (and X802/X803/X806) as authorized first steps of a field-update direction, and one open B item per remaining follow-up-001 step (R2-R4, desired-only write, native replacement, paused successor, the B568-gated acceptance). 010 reframes the direction as take-back (OD83), so the field-update delivery-trail gap is not closed. 009's proposed number D293 is now used by another decision. | G2.3 |
| [P12-05](../../report-fable.md#p12-05): The deferred staged-destroy page mixes delivered state with contract and keeps an open question about physical OpenShift nodes that D288 clause 8 already decided | Medium | partly-carried | Only the generic pruning of delivered state from deferred pages (WP4.18) is carried. Cut: deleting the page and moving its Why paragraph, step contract and refusal table (with a lifted-by column) into state-reconciliation.md. 010 does the opposite and keeps the Capabilities table in the deferred page, now generated. Also cut: the glossary terms stage, trimmed, kept and restoring apply, and the open items for the dry-run header and the operation-area reserve. Contradicted, not carried: the finding that D288 clause 8 already decided the 'Open for the owner' question. 010 restates it as an open owner question. | G2.3 |
| [U2-02](../../report-fable.md#u2-02): Apply and destroy goldens render hand-built results that differ from what production renders, and whole journeys have no golden | Medium | partly-carried | Rendering a plan through writeLifecyclePlan is cut: the staged destroy's Floor, Keeps, Residue and Restore, and widened or restoring plans. WP2.6 pins frozen plans, not the CLI rendering. No package states the confirmation-prompt goldens for whole, staged and abandon destroys. Result goldens land in phase 5. | addition to WP5.9 |
| [X4-02](../../report-fable.md#x4-02): Cross-build stops offer only 'run the build that registered it', but Bootwright keeps no copy of that build and names it by a commit that may be unbuildable or ambiguous | Medium | partly-carried | Keeping the registering binary content-addressed under the state root (the real answer to 'that build cannot be run'), remedies that name a runnable path or a --build re-exec, the modified flag, computing otherBuild from the digest, and the Makefile SOURCE untracked-files and devel+sha[.dirty] stamping. | Window B via WP8.2 |
| [X4-07](../../report-fable.md#x4-07): TestFixPackContinuation is skipped in every gate, covers one capability and five scenarios, and its overlay ties the baseline build to the candidate's test helpers | Medium | dropped | The record-corpus test, the black-box fix-pack harness without the overlay, the CI job with BOOTWRIGHT_FIX_PACK_BASE set, and the store-breaking commit trailer. TestFixPackContinuation stays skipped in every gate. | G1.7 |
| [X7-01](../../report-fable.md#x7-01): The lifecycle engine is one package of about 99 files and 25k production lines with no compiler boundary between concerns, and 32 packages import it for its ports | Medium | partly-carried | 010 keeps P4.12 and so carries the port-vocabulary move by reference only. No 010 text states moving Capability, PlanInput, Execution and the other port types, updating the 32 importers, or the 'domains never import lifecycle' fitness test. Nothing in 010 or 009 carries the rest of the finding's fix: the inspection package split and one exported Runtime port replacing adminExecution and decisionProofs. | addition to WP5.17 |
| [C1-08](../../report-fable.md#c1-08): Kept-host and root-reset contract implementations are listed twice, in each capability and in the wiring admission list, and the existing test compares the list with a copy of itself | Low | dropped | Deriving the operationstore KeptContracts admission list from the bound capabilities (009 W6.5 'Derive KeptContracts from bindings in cmd/bootwright/wiring_reconciliation.go'), or any test that compares the list with what the capabilities answer. | G3.2 |
| [C3-08](../../report-fable.md#c3-08): A waived physical erase always records that data and the installed OS remain, so after a partial earlier erase that wording can overstate what is on the disks | Low | dropped | The whole fix: word Retains after a recorded prepared receipt of an earlier attempt as 'whatever the interrupted erase of <operation> left on the declared disks of <m>, possibly partly overwritten', computed in Relax from lifecycle records, with its test. | G1.4 |
| [C5-05](../../report-fable.md#c5-05): No command shows the per-instance owned-object list that a GitOps source must exclude, though the spec requires the exclusion | Low | dropped | A read-only handoff view (command or status --json member) that lists each add-on instance's owned objects (group/kind/namespace/name/uid, owning block) from completion evidence for GitOps exclusion, with spec and golden. | G3.3 |
| [C6-08](../../report-fable.md#c6-08): The spec section 'Removal and concurrency' does not say which opening sentences are live and which are B491 target state, and does not index the live inverses | Low | partly-carried | The ceph.md part is not carried. Nothing marks which opening sentences of Removal and concurrency are live and which are B491. The decision table of step families by cases is missing, as is moving the target paragraphs under Not yet met, and the table-walking test. WP6.2 (the absorbing package) is code-only. | G2.2 |
| [E2-04](../../report-fable.md#e2-04): The spec tells the registration protocol only in prose, with no ordered write table or per-step crash recovery rule, which makes review harder and hid the plan.json-only case | Low | dropped | The ordered 'Registration writes' table per transition with crash-after/next-verb/status columns, the one-sentence commit point (the index write), the claim/raise/bind/reserve invariant list, the docs-check rule tying rows to kill keys, and the missing spec cause for evidence that is not its operation's projection (a fresh removal that raised evidence and did not register, register_run.go:87-91). | G2.1 |
| [E3-04](../../report-fable.md#e3-04): A dry-run preview shows no plan digest, so a later apply or destroy without a data-loss token cannot be bound to the reviewed plan | Low | partly-carried | Not carried: the plan and input digests in PlanResult and the dry-run preview for every plan, the --expect-plan flag on apply and destroy, and the apply.plan-changed / destroy.plan-changed stops. Only the interactive prompt and history are bound to a digest; an unattended `apply --yes` after a dry-run is still not bound to the plan the operator reviewed. | addition to WP9.16 |
| [E3-08](../../report-fable.md#e3-08): A plan can depend on earlier operations' evidence but has no generic typed list of which records it read, although the disk choice does keep its own proof | Low | dropped | Having AppliedEvidence return record identity, freezing evidenceInputs in plan.json under the plan digest, showing it in status --history/explain, and the 'Plan and execution' spec sentence. | Window B via WP8.1 |
| [E3-09](../../report-fable.md#e3-09): planning.go mixes seven concerns; graph shaping is spread across five files | Low | dropped | The split of planning.go into graph, template-refusal, reservation and compile-cache files, and the json.Marshal error that compiledKey discards. | G2.5 |
| [E5-02](../../report-fable.md#e5-02): Handoff reads ready while an admin password update is pending, and it lists a running block twice, once as an unresolved unknown outcome, which the spec does not describe | Low | partly-carried | Dropping the second loop in handoff.go:36-40 that lists a running block twice (once as an unresolved unknown outcome), and the spec text for the added reasons. This part was not explicit even in 009's W1.5 changes, and no 010 text mentions it. | addition to WP7.33 |
| [E5-07](../../report-fable.md#e5-07): 'Projection' names two unrelated things: the lifecycle evidence projection and the diff field projection | Low | dropped | Renaming the lifecycle sense ('evidence projection' or 'implied evidence'; project -> publishImpliedEvidence, projectionOf -> impliedEvidence), renaming projection.go to field_projection.go, and glossary entries for both senses. | G2.4 |
| [E6-09](../../report-fable.md#e6-09): Phase assignment does not skip blocks whose inverse is frozen as nothing, so disk discovery puts every block in the pre-stop set, with no present impact | Low | partly-carried | No 010 finding or package states the rule that a block whose frozen inverse is nothing or leavesWith gets phase none. Nothing gives the phase table (inverse kind x opt-in -> phase) or its table test over fake capabilities, and nothing addresses the spec 3256 mismatch for diskdiscovery's pre-stop opt-in. Freezing the phase would freeze diskdiscovery's pre-stop as it is. | Window A2 via WP6.5 |
| [E9-04](../../report-fable.md#e9-04): policy trade-off: the data-loss authorization digest covers plan content only, so a digest copied from a dry-run approves any later identical plan in the same context and never expires | Low | dropped | The freshness binding: AuthorizationDigest hashing the context incarnation and decided basis so a digest from an earlier lifecycle is refused authorize.stale. 009 W5.9 ('a recorded digest cannot approve a later lifecycle') and W7.8 ('an old data-loss approval cannot approve a later life of the context') stated it; WP5.21, WP5.22 and WP9.13 keep only 'tied to the digest shown' and 'plan identity for reviewers'. | addition to WP5.21 |
| [E9-06](../../report-fable.md#e9-06): Entry power readings run after the confirmation and password prompts by design, so a confirmed apply or destroy can still be refused by lifecycle.start-power | Low | dropped | The advisory pre-reading of entry power under the shared lock before the confirmation and password prompts, for targets with custodied credentials, and the cli.md 272-277 change that allows it. | G3.4 |
| [E10-02](../../report-fable.md#e10-02): The spec says the adapter bounds process count and inherited resources, but no rlimit or cgroup exists, so the sentence overclaims; no harm is shown | Low | dropped | The correction of specs/security.md:318 to drop the claimed process-count and inherited-resources bound, or the cgroup/rlimit alternative. | G1.8 |
| [E10-07](../../report-fable.md#e10-07): The runner has no idle timer and no last-report age, and operators cannot tune the deadline, so a hung adapter holds its context until the deadline | Low | partly-carried | The optional per-group idle budget that ends a silent run early (runner.idle). One amendment row says it moves into M5, but the M5 design and WP8.29 state only stop grace, tree-lock proof and derived deadlines. | addition to WP8.29 |
| [P2-08](../../report-fable.md#p2-08): One failure, this build cannot read this record, reaches the operator as three different stops, and a message tailored to an old record shape remains despite the policy | Low | partly-carried | The single operations.record-unsupported stop for every closed-decode, version or canonical failure, deleting the 'operation execution contracts are missing' branch (records.go:288), and the one-paragraph spec rewrite. | G2.4 |
| [P3-05](../../report-fable.md#p3-05): A refused apply that skips a running or unknown controller block uses the generic apply.stage-empty code and a remedy with --dry-run, which resolves nothing | Low | dropped | All of it: the controller-unproved refusal using apply.stage-empty (certainty none), the --dry-run --stage controller remedy that resolves nothing, the proposed apply.controller-unproved code, and separate codes for the target refusals. At best WP4.3's generic exit check could catch the remedy, and only in phase 4. | G1.3 |
| [P4-03](../../report-fable.md#p4-03): Two destroy modifier pairings are enforced but not stated in the owning spec: a staged destroy with abandon, and a stage over an unfinished whole destroy | Low | partly-carried | The 'Destroy modifiers' matrix (modifiers by entry states) and a spec statement of the refusal of --authorize abandon= with --stage (staged.go engine.input-invalid). Only the stage-over-unfinished-whole-destroy cell is plausibly covered by WP9.12's standings-by-commands matrix. | G2.2 |
| [P5-06](../../report-fable.md#p5-06): Only bounded machine power refuses to act on the controller host; the bare-metal target proof does not check controller identity, though other proofs block the case | Low | partly-carried | The code half of the fix: passing the controller host identity into bare-metal and port-pinned Machine requests and asserting controllerHost == false in target_proof.yml and identity_read.yml, with the role and lifecycle tests. Only the spec rule (a controller-preservation catalog row) rides on WP4.22; note 009's own W4.11 also carried only the spec part, so 010 did not cut it, it inherited the gap. | Window B via WP8.1 |
| [P5-07](../../report-fable.md#p5-07): The field update policy spec does not list the verdict values and reason codes, and the inspector has a Network-specific field and a catch-all reason code | Low | partly-carried | The contract respecification (closed verdict enum and reason-code table with meanings), dropping the Network-specific descriptionSourceProved field and networkDescriptionsReplaced counter for a generic per-rule counter, and emitting source-change-unproved only when the proof was attempted. Field classes in the schema survive; the vocabulary and receipt parts do not. | addition to WP7.3 |
| [P7-07](../../report-fable.md#p7-07): Selection receipts carry no content identity, so history cannot show what changed, a revert, or link to operations | Low | partly-carried | The 'same content as sequence N' marker in status --history, the receipt-level content digest and its record-table row, and selectionSequence in operation registrations. Only the content identity of revisions arrives, as a side effect of WP8.19. | Window B via WP8.19 |
| [P7-09](../../report-fable.md#p7-09): The contexts spec puts test and function names inline and describes its lock table and deletion modes in prose instead of the project's spec form | Low | partly-carried | The command-to-lock-class table (contexts.md:397-404), the deletion mode table (default, orphan acknowledgement, lost directory, retry), and the per-record schema section with versions. The schema part was cut with P3.3's narrowing, and the two tables are in no 010 text. | G2.1 |
| [P8-05](../../report-fable.md#p8-05): The lifecycle JSON result has no schema: about 33 optional members, with variants and the receipt keys not specified and presence rules only in prose | Low | partly-carried | The variant tables (preview, executed, settled, refused) with required and optional members and the receipt keys, a generated JSON Schema for result DTOs with an export flag, golden validation against it, reversing the registry test direction, and the table of human plan closing fields. | addition to WP7.32 |
| [P12-09](../../report-fable.md#p12-09): Open question Q130 recommends a named retirement path that conflicts with the development policy, and B568 still promises migration, so both need rewording | Low | partly-carried | The point that Q130's option (a) (a named retirement refusal for old stores and marks) conflicts with the development policy: OD13 repeats that wording and recommends it instead of rewording Q130 to 'fresh stores only, no retirement refusal'. Stripping 'migration' from B568's exit evidence is stated nowhere. | G2.3 |
| [S1-07](../../report-fable.md#s1-07): Durable records use four version conventions (a named constant, literal 1, a string tag, none for `plan.json`), which is inconsistent in code but not a live risk while versions stay at 1 | Low | dropped | One RecordVersion constant (or one per type) used by every validator and encoder, an int Suspension.Version, the version constant listed per record in 'Record encoding and versions', and a per-record golden that fails when the field set changes without the constant moving. | G2.1 |
| [S2-06](../../report-fable.md#s2-06): `status --history --history-cursor` pages only selection receipts, so operations and all invocations repeat on every page in a different order, and no flag narrows them | Low | partly-carried | The finding's main defect is that the cursor pages only selection receipts while operations and invocations repeat in another order. Its fix is one order and one cursor over all sections. 010 does not carry that, nor the --invocation filter, the help text fix (commands_reconciliation.go:17 omits invocations) or the exact caveat wording. Only the --operation and --failed filters are stated. | addition to WP7.34 |
| [S3-03](../../report-fable.md#s3-03): If a commit fails after Publish, the unselected frozen revision stays on a non-pristine context and uses a revision slot; this is a rare, bounded leak | Low | dropped | Two fixes. First, discarding the frozen revision when Commit does not commit (009 W3.6 exit evidence and W1.13). Second, collecting revisions by reachability on any context (009 W3.7, P5.6's 'revisions are kept by reference'). | Window B via WP8.21 |
| [S3-04](../../report-fable.md#s3-04): policy trade-off: selection history is capped at 4096 receipts, and the refusal at the cap names actions that free nothing and omits the real exit, delete and recreate | Low | dropped | Everything. The rolling selection-receipt window with a selection-base record (009 W3.7, so the 4097th selection succeeds) and the remedy text naming only actions that free capacity. | G1.6; Window B via WP8.21 |
| [S4-02](../../report-fable.md#s4-02): A holding keeps only the creating apply's frozen block, so the fold cannot express a field update to a held block until a separate current-request field is added | Low | dropped | The record of the Holding split (Origin/Current/Generation) and the Amend member as a design item for field updates; no 010 package, design, backlog record or decision writes it. | addition to WP7.3 |
| [S4-08](../../report-fable.md#s4-08): A restoring apply folds a staged destroy with every taken-back step absent, so retained or abandoned residue leaves the fold and ownership report; this is deliberate, and history still lists it | Low | dropped | Folding a restored staged destroy with its real records, recording 'Residue: <life, operation>' on the new holding, showing it in status and destroy --dry-run, and the spec 961-962 and Step life updates. | Window B via WP8.1 |
| [S5-03](../../report-fable.md#s5-03): The 256-receipt invocation ledger and 2 MiB history bounds are missing from the bounds tables, the selection-limit refusal names no exit that frees space, and plain status shows no usage | Low | partly-carried | The status 'capacity' block (used/limit for invocations, selections, revisions, operations, entries and bytes) and its warning line at 80% or more. These were not in 009's slices W1.2 or W5.1 either. The selection-limit exit is covered only by the generic rule that no remedy at a bound names an exit that frees nothing. | G1.6 |
| [S6-03](../../report-fable.md#s6-03): The spec's one-line role statement for the evidence record understates its use, since several lifecycle decisions read it, and the section has no states table | Low | dropped | The evidence section's opening stating its three roles (guard projection, owed-finalization marker, registration protection), the Evidence states and transition tables with a spec-table test against EvidenceFor/projectionOf/Guard.Check, the line-776 correction, and the glossary Evidence entry. | G2.1 |
| [S6-04](../../report-fable.md#s6-04): Over a completed apply, every refused additive apply leaves an idle claim that nothing reclaims until a later registration, and at the bound the remedy is a whole destroy | Low | partly-carried | The finding's own case. Over a completed apply the evidence is {applied, retained}, and a refused additive apply still leaves its idle claim. reclaim() at b98fa0e18 registration.go:318-326 still returns unless the evidence is pristine or {none, retained}, and the B267 fix keeps that gate. No reclaim of the invocation's own idle claim in restoreEvidence, whatever the evidence, is planned. | Window B via WP8.21 |
| [S7-02](../../report-fable.md#s7-02): The two description rules are hard-coded with kind-specific literals, and the CLI derives a redundant public field from one of them, so a third rule needs edits in three places | Low | partly-carried | Deleting the redundant public descriptionSourceProved alias and NetworkDescriptionRule from the CLI, the spec and the goldens. With the no-format-move note, it is also unclear that updateRules' kind-specific literals go away. | addition to WP7.3 |
| [S7-07](../../report-fable.md#s7-07): The proposed ownership design does not say how a claim record is cleared after the owning context is purged and the native object is removed by hand | Low | partly-carried | Three parts are not stated. The purge message does not list each claimed key with its owner id (WP7.24 lists objects, not ownership keys). No step releases an abandoned claim record. There is no test of a re-apply after the leftover is removed by hand. All are mostly moot in 010's design, where the owner mark lives on the native object, but 010 does not say so. | addition to WP8.3 |
| [S7-10](../../report-fable.md#s7-10): The pilot byte-level source proof accepts only plain inline YAML scalars, so descriptions that need quotes or block style are reported as source-change-unproved | Low | dropped | Generalising the proof to node-tree equality for quoted and block YAML scalars, or deleting the pilot byte-level proof (W3.4). | addition to WP7.3 |
| [U1-04](../../report-fable.md#u1-04): The lifecycle spec says apply and destroy accept no partial selector, but the catalog defines several, and one precedence step is dead code | Low | partly-carried | The dead precedence step 6 and its code: classify.unavailable, unavailableSelection (invocation.go:85-88, still present at b98fa0e18) and Runner.unavailableSelection. Also the root and short help 'Apply/Destroy the complete selected lifecycle unit' (help-root.golden:9-10 unchanged) and the `add-ons info` shorthand at cli.md:823. | G2.4 |
| [U6-01](../../report-fable.md#u6-01): policy trade-off: a log write failure under /var/log cancels in-flight effects, records unknowns and sets a sticky fault that blocks apply and destroy until space is freed | Low | disposition-only | The Low policy trade-off is not evaluated: a log write failure (a full /var/log included) cancels in-flight effects, records unknowns and sets the sticky LogFault, which blocks apply and destroy. 009 promised a wording-only change under P3.14, and 010 replaced P3.14 with an unrelated design, so that wording change is not carried either. | G1.4 |
| [U6-06](../../report-fable.md#u6-06): Log timestamps are whole seconds and show no date by default, and raw output files carry no time, so ordering within one second follows plan order, not occurrence | Low | partly-carried | The per-log sequence number as the tie-break, which 010 refused and replaced with line position within one file, so cross-log ties inside one millisecond still follow plan order. The censored callback's UTC timestamps on TASK/PLAY banners for --raw output are not stated. The default-mode date header is covered only by the outcome's generic 'timestamps carry a date'. | addition to WP7.35 |
| [U6-07](../../report-fable.md#u6-07): No single command gathers the redacted evidence for a lifecycle defect report; the operator must run several commands by hand | Low | disposition-only | The rejected-for-now support-bundle command (one command that gathers redacted evidence for a defect report) is not reconsidered. | not packed |
| [U6-09](../../report-fable.md#u6-09): The not-found log message says the log root keeps the newest 64 logs, but the 128 MiB bound can retire more, and other counts are hard-coded in the text | Low | dropped | The bounds-table row for retainedLogBytes and the corrected 64 row, building the not-found remedy from exported constants (64 logs or 128 MiB, 16 runs, 8 installs), and a 'logs retired' marker in history. | G1.4 |
| [X4-03](../../report-fable.md#x4-03): policy trade-off: whether another build may continue a frozen operation depends on the author's 'Contract: unchanged' line, because playbook and role content is not in the contract fingerprint | Low | disposition-only | Nothing in 010 evaluates or plans this: playbook and role content sits outside the contract fingerprint, so whether another build may continue an operation depends on the author's 'Contract: unchanged' line. The fix of a per-implementation automation digest is not carried. | not packed |
| [X4-04](../../report-fable.md#x4-04): Nothing tests that an omitted optional record member means 'no such member', so a future additive omitempty member could be misread; the two earlier cases are not live | Low | dropped | The reviewed classification of what each omitempty record member's absence means, the rule that a member whose absence means more than 'none' drops omitempty (TestEveryOptionalRecordMemberIsClassified), and named constants for the literal version 1 comparisons in records.go so TestDevelopmentVersionsRemainFixed covers them. | G3.1 |
| [X4-06](../../report-fable.md#x4-06): The operator guide's pre-upgrade stocktake lists only unfinished operations and misses completed contexts a new build may refuse; the guide does not mention the read-only commands that would show this | Low | partly-carried | A check that gives a verdict on completed contexts a new build's stricter record shapes would refuse (bootwright context check run by the candidate binary), and the change to the operator guide's pre-install stocktake at docs/operator-guide.md:1026. | Window A1 via WP3.1 |
| [X4-08](../../report-fable.md#x4-08): Production-readiness items such as migration, N-1 matrix, deprecation policy and release signing are a deferred roadmap, not a defect; releases already ship checksums | Low | disposition-only | The production-readiness roadmap (migration, N-1 matrix, deprecation policy, release signing) is not evaluated in 010. Only the timing decision O32 is carried, as OD79. | not packed |
| [X5-07](../../report-fable.md#x5-07): policy trade-off: the keyring's decryption keys sit beside the ciphertext, so any full backup is plaintext-equivalent | Low | disposition-only | The 'state it in the security page' action is not carried: with the keyring's keys beside the ciphertext, a full backup is equivalent to plaintext. | G1.8 |
| [X6-05](../../report-fable.md#x6-05): Most lifecycle tests (162 of 182 files) are white-box and set unexported Service fields directly, which raises the cost of later changes to the Service shape | Low | dropped | lifecycle.NewForTest(TestConfig), migrating the tests that assign unexported Service fields, the fitness rule against '.service.<unexported>' writes, and folding the harness constructors into one builder. | G2.5 |
| [X6-06](../../report-fable.md#x6-06): No test models power loss, so a missing or reordered fsync is invisible to tests; Area.Sync has no production caller, though production contextfs syncs parents today | Low | partly-carried | The power-loss (write-back) replay mode in the contextfs checkpoint harness. A per-method durability statement in the operationstore.Area interface with an areacontract clause (Append and the other methods). Removing Area.Sync or giving it a caller. | G3.1 |
| [X6-09](../../report-fable.md#x6-09): engine.records-full blames the record filesystems for any errno-typed ENOSPC, and its only test drives it from a capability error | Low | dropped | The recordFault origin wrapper at the operationstore boundary, matching engine.records-* only on that type, and re-aimed ENOSPC tests (a store write against a capability error). | G1.5 |
| [X7-07](../../report-fable.md#x7-07): policy trade-off: the shrink-only comment ceiling counts invariant comments like narration, and the lifecycle package sits 2 lines below its ceiling, so adding a comment needs removing another | Low | disposition-only | The friction of the shrink-only comment ceiling for the lifecycle package is not evaluated. | not packed |
| [X9-09](../../report-fable.md#x9-09): Tamper evidence is uneven: only selection receipts are chained; operations, attempts and the invocation ledger can be rewritten undetectably | Low | partly-carried | Tamper evidence itself: a chain of journal events with its head in the registry, the head digest in exports, tombstones and terminal events, and the byte-identity check on earlier receipts. 009 already left these out of P5.1, and 010 carries that unchained journal without comment. | not packed |

## 3. Quality assessment

Audit 010's plan is wider and in several places better informed than audit 009's: it rests on the environment-ha template, a measured dependency graph and every component, and it overrides audit 009 with evidence where 009 was wrong (009's erase fix for C3-02 would have made the template's Ceph destroy refuse). Its weakness against audit 009 is the merge, not the judgment: it placed 009's packages by package, and checked coverage by package, so findings that sat inside a package it narrowed, absorbed or replaced fell out without anyone deciding to drop them. Its [Appendix G](../../../010-lifecycle-coherence/report-fable.md#appendix-g-audit-009s-program-in-this-plan) records every package's fate, but no finding's.

Audit 010 is also inconsistent with itself in three places that a session implementing it will meet:

- [WP1.16](../../../010-lifecycle-coherence/report-fable.md#wp1-16)'s outcome says a continuation reuses its operation's receipt and is never refused; its note delivers a new receipt per call up to a fixed ceiling. G1.6 states the ceiling.
- Its durable-record design (TR, section 8.10) keeps stored operation and block states and says it adds no derived state, while OD27 and WP5.10 recommend computing the operation state.
- WP8.19 makes the existing input digest the revision identity, which audit 009 measured as depending on the checkout path ([S3-02](../../report-fable.md#s3-02)), while its gate requires one identity from two checkouts.

Audit 010 does not repeat several of audit 009's measurements (the decision table, status over 26 context states, 75 spec rules sampled against the code, 25 test citations, the 17 history questions, the scored output goldens, the operator journeys); its plan rests on 009's numbers for those. That is not work for this pack; it is a reason to keep audit 009's report as the source of those numbers.

Sampling depth: every one of the 333 findings was judged; the code was read only where a gap's cited file changed between the trees.

## 4. Implementation plan

### 4.1 Where the pack fits

Audit 010 moves stored formats only in three windows: A1 (its phase 3), A2 (its phase 6) and B (its phase 8), and its rule is that a package outside a window that turns out to move a contract golden, a plan digest or a record stops and joins the next fitting window. The pack follows the same rule: G1, G2 and G3 move no format, and everything that moves one is listed in 4.5 as an addition to the window it belongs to, built on that window's branch.

| Order | Work |
| --- | --- |
| audit 010 phase 1 | running now; nothing of this pack |
| **G1** | the hazards and stops audit 010 lost |
| audit 010 phases 2 to 4 | with the additions of 4.5 (A1) and 4.6 |
| **G2** | the record and spec contracts audit 010 lost |
| audit 010 phases 5 to 7 | with the additions of 4.5 (A2) and 4.6 |
| **G3** | tests that judge window B, and three operator gaps |
| audit 010 phases 8 and 9 | with the additions of 4.5 (B) and 4.6 |

A session that picks this up opens the items of one G phase when that phase starts, as audit 010's plan does, and reads the 009 record of each finding it closes: the audit 009 report holds each finding's verified statement and proposed fix (Appendix A) and the panel slice behind each package (section 8).

### 4.2 G1: After audit 010 phase 1: the hazards and stops audit 010 lost

When: After audit 010's phase 1 (F1) is on main and before its phase 2 (F2). No record format, contract golden or plan digest moves; a package that turns out to move one stops and joins the next window, as audit 010's own rule says.

Entry: F1 is on main. Read what F1's WP1.12, WP1.13, WP1.16 and WP1.17 delivered first: G1.2 and G1.6 do only what F1 left.

Exit: Each defect package has a regression test that fails when its fix is reverted; make check passes; no contract golden moved.

| Package | What | Closes | Needs | Size | Format | Exit evidence |
| --- | --- | --- | --- | --- | --- | --- |
| **G1.1** No erase after an install refused before its installer booted | An installation refused because the Machine answers with another installation's marker (install.foreign-installation) is counted as started, so the destroy its remedy names overwrites the declared disks of an installation this context never wrote. installationStarted returns not started for a typed pre-boot refusal, using the failed attempt's recorded stop code, so the destroy plans the frozen nothing instead of an erase; the refusal's remedy stops naming that destroy. Audit 009 reproduced the defect with a test (Appendix D, probe of C3-01) and planned it in its phase 1; audit 010 kept it only as a placement note of WP8.52 (window B), whose text and gates do not state it. | [C3-01](../../report-fable.md#c3-01) | nothing | M | Expected none (009 slice W6.1). If the change moves the os-erase contract golden, it stops and rides window A1 (F3) with WP3.2, not window B. | An erase test over a foreign-installation refusal that plans nothing; the refusal golden names no destroy; the reverted fix fails the test. |
| **G1.2** Removal gates that tell an unreadable host from a live one, and a stop for a partial root reset | proveQuiescent, proveStartPower and the stop groups treat an unproved target as live: an unreadable libvirt or KubeVirt target is refused as still in use with a stop remedy, and no gate names the exit for a host lost for good (deletion with acknowledged orphans, and what it abandons). Split unproved from live in all three gates and name the real exit. A failed or partial reset of a kept Machine's root disk reports destroy.postcondition-unknown, whose catalog row says the removal performed no effect: add destroy.root-reset-unproved (certainty possible, a remedy that repeats the destroy and reads each reset by its mark, the Machine and the count of resets done), accepted by keep-going confinement. Audit 010 kept only the start-power tokens (WP1.13) and part of the wording (WP1.12). | [E6-04](../../report-fable.md#e6-04), [E7-04](../../report-fable.md#e7-04) | F1 WP1.12, F1 WP1.13 | M | None: stops, remedies and the stop catalog. | Gate tests over unproved Machines show the split text and the named exit; a two-target test where the second reset is partial raises the new stop and keep-going still admits it; the stops catalog test passes. |
| **G1.3** A controller refusal that names its cause and a remedy that works | A refused apply that skips a running or unknown controller block uses the generic apply.stage-empty code (certainty none) and a remedy with --dry-run --stage controller, which resolves nothing. Give it its own code (apply.controller-unproved) and a remedy that resolves it, and separate codes for the target refusals. Audit 010 moved the package that held it (009 P3.14) into a dependency-graph package (WP8.34) that does not cover it. | [P3-05](../../report-fable.md#p3-05) | nothing | S | None. | A refusal test with a running controller block shows the new code and a remedy that a test runs from the state left. |
| **G1.4** Honest wording: waived erase, log failure, log bounds | A waived physical erase always records that data and the installed system remain; after a recorded prepared receipt of an earlier interrupted erase, word Retains as what that erase may have left, possibly partly overwritten. A log write failure under /var/log cancels in-flight effects and sets a sticky fault: state it in the stop's cause and remedy (audit 009's disposition planned this wording). The not-found log message says 64 logs although the 128 MiB bound can retire more: build it from the exported constants and add the bytes row to the bounds table. | [C3-08](../../report-fable.md#c3-08), [U6-01](../../report-fable.md#u6-01), [U6-09](../../report-fable.md#u6-09) | nothing | S | None: frozen plans in flight keep their text; only new plans change wording. | A Relax test after a recorded prepared receipt; the log-fault and not-found messages built from constants; make docs-check. |
| **G1.5** Store write failures blamed on the right place | engine.records-full blames the record filesystems for any errno-typed ENOSPC, including one a capability returned. Wrap store write errors at the operationstore boundary (recordFault) and match engine.records-* only on that type; re-aim the ENOSPC tests. | [X6-09](../../report-fable.md#x6-09) | nothing | S | None. | A store write ENOSPC raises engine.records-full; a capability ENOSPC does not. |
| **G1.6** Capacity in plain status, and the limits stated before they bite | Until window B removes the lifetime limits, an operator meets them with no warning. Plain status shows a capacity block (used and limit for invocations, selections, revisions, operations, entries and bytes) and a warning line at 80 percent. The spec and status state the continuation ceiling that F1's WP1.16 delivers (its outcome text still says a continuation is never refused). The selection-limit refusal names only actions that free capacity: deleting and recreating the context. | [S5-03](../../report-fable.md#s5-03), [S2-01](../../report-fable.md#s2-01), [S3-04](../../report-fable.md#s3-04) | F1 WP1.16, F1 WP1.17 | M | None: an additive status output field set, documented in output.md. | Status goldens with the capacity block and with the warning; a selection-limit refusal test whose remedy is the only exit that frees room. |
| **G1.7** A patch build is proved to continue an unfinished operation, in CI | TestFixPackContinuation is skipped in every gate, covers one capability and five scenarios, and its overlay ties the baseline build to the candidate's test helpers. Before audit 010's first format window (F3), run a black-box continuation test without the overlay in a nightly job with BOOTWRIGHT_FIX_PACK_BASE set, over a record corpus of real store shapes. | [X4-07](../../report-fable.md#x4-07) | nothing | M | None: tests and CI. | The nightly job is green; a planted store-shape change fails the corpus test. |
| **G1.8** Two spec sentences that claim more than the code | specs/security.md says the adapter bounds its process count and inherited resources, but no rlimit or cgroup exists: drop the claim. State in the security page that the keyring's keys sit beside the ciphertext, so a full backup of the state root is equivalent to plaintext. | [E10-02](../../report-fable.md#e10-02), [X5-07](../../report-fable.md#x5-07) | nothing | S | None. | make docs-check. |

### 4.3 G2: After audit 010 phase 4: the record and spec contracts audit 010 lost

When: After audit 010's phase 4 (F4: typed exits, the spec-truth packages WP4.17 to WP4.23) and before its phase 5. Mostly spec text and tests; two lanes: specs, and code with tests.

Entry: F4 is on main; the owner has answered Q-G and Q-H below before G2.2 starts.

Exit: Every durable record has a member table that a reflection test compares with its JSON tags; the removal model and the registration writes are tables; make check passes; no record format moved.

| Package | What | Closes | Needs | Size | Format | Exit evidence |
| --- | --- | --- | --- | --- | --- | --- |
| **G2.1** Member-level record tables held by a reflection test | Audit 010's WP4.17 makes a catalog of record kinds; audit 009 asked for member tables. Write a member table for the index, operation (deferredSourceProofs, created, updated), plan block, block record, attempt and resolution, invocation ledger, suspension and evidence records, and for the context record with its selection pointer and receipt; add apply-invocations.json and selection-history/ to the layout trees; one version constant per record used by every validator and encoder (Suspension.Version becomes an int). A reflection test fails on a member missing from a table. Add the evidence record's three roles and its states table, the ordered registration writes table with a crash-after column and the commit point, the contexts.md lock-class and deletion-mode tables, and the output.md 'History results' contract (row shapes, paging, coverage values, outcome words). | [P2-06](../../report-fable.md#p2-06), [P7-03](../../report-fable.md#p7-03), [S1-07](../../report-fable.md#s1-07), [S6-03](../../report-fable.md#s6-03), [P7-09](../../report-fable.md#p7-09), [E2-04](../../report-fable.md#e2-04), [P10-05](../../report-fable.md#p10-05) | F4 WP4.17, F4 WP4.19 | L | None: constants keep their values. | A planted extra or missing member fails the reflection test; make docs-check. |
| **G2.2** The removal model and the destroy modifiers in the spec | The staged destroy is one narrated mechanism. Restate the destroy contract as a removal model: what is removed, the order, a gates table (when, what it reads, stop, remedy), a kept-host decision table by Machine kind, and the exits per terminal state; add the destroy modifiers matrix (modifiers by entry state, including the refused --authorize abandon= with --stage). In ceph.md 'Removal and concurrency', mark which opening sentences are live and which are the B491 target, and index the live inverses. | [P4-07](../../report-fable.md#p4-07), [P4-03](../../report-fable.md#p4-03), [C6-08](../../report-fable.md#c6-08) | F4 WP4.19, F4 WP4.21 | M | None. | make docs-check, with a table-walking test over the modifier matrix. |
| **G2.3** The decision trail and the deferred pages | After the owner answers Q-G and Q-H: record the field-update slices X800 to X806 in the decision trail and open one item per remaining step of audit 006 follow-up 001; correct the deferred texts that derive the Ceph owner and FSID from a merged lineage id, and retire 'incarnation' in its four meanings; move the staged-destroy page's delivered contract into state-reconciliation.md and close the question D288 clause 8 decided; reword Q130 and B568 to fresh stores only, with no migration. | [P12-01](../../report-fable.md#p12-01), [P12-02](../../report-fable.md#p12-02), [P12-05](../../report-fable.md#p12-05), [P12-09](../../report-fable.md#p12-09) | F4 WP4.18, Q-G, Q-H | M | None. | make docs-check; the milestone checks pass. |
| **G2.4** One stop for a record this build cannot read, and the dead selector step | One failure (this build cannot read this record) reaches the operator as three stops: give it one, operations.record-unsupported, and delete the branch tailored to an old record shape. Delete the dead precedence step 6 (classify.unavailable, unavailableSelection) and correct the root and short help that say apply and destroy take the complete unit. Rename the lifecycle sense of 'projection' (evidence projection) so it no longer shares a name with the diff field projection, with glossary entries for both. | [P2-08](../../report-fable.md#p2-08), [U1-04](../../report-fable.md#u1-04), [E5-07](../../report-fable.md#e5-07) | F4 WP4.1, F4 WP4.3 | M | None. | Decode-failure tests of three kinds raise the one stop; help goldens; make check. |
| **G2.5** A test seam before the engine changes of phases 5 to 7 | 162 of the 182 engine test files sit inside the package and about 235 writes set unexported Service fields. Add lifecycle.NewForTest(TestConfig), move the tests that assign private fields onto it, fold the harness constructors into one builder, and add a fitness rule against new writes. Split planning.go into graph, template-refusal, reservation and compile-cache files, and stop discarding compiledKey's encoding error; F2's plan goldens must stay byte-identical. | [X6-05](../../report-fable.md#x6-05), [E3-09](../../report-fable.md#e3-09) | F2 WP2.1, F2 WP2.6 | L | None. | The fitness rule fails on a planted private write; every plan golden unchanged; make check. |

### 4.4 G3: After audit 010 phase 7: ready for window B, and three operator gaps

When: After audit 010's phase 7 (F7) and before its phase 8 (window B). G3.1 and G3.2 prepare the window; the record changes of 'Window B additions' are built on the window B branch itself.

Entry: F7 is on main; the owner has answered Q-A before G3.1's window part is designed.

Exit: The tests G3.1 adds pass on today's records and are ready to judge the window branch; make check passes.

| Package | What | Closes | Needs | Size | Format | Exit evidence |
| --- | --- | --- | --- | --- | --- | --- |
| **G3.1** Tests that judge the window: optional members and power loss | Classify what each optional (omitempty) record member's absence means and drop omitempty where absence means more than 'none' (TestEveryOptionalRecordMemberIsClassified); name the literal version comparisons in records.go. Add a power-loss (write-back) replay mode to the contextfs checkpoint harness, state each Area method's durability, and remove Area.Sync or give it a caller. | [X4-04](../../report-fable.md#x4-04), [X6-06](../../report-fable.md#x6-06) | nothing | M | None on today's records; the window branch must pass both. | A planted unclassified member fails; the replay mode catches a planted missing fsync. |
| **G3.2** Kept contracts derived from the bindings | Kept-host and root-reset contract implementations are listed twice, in each capability and in the wiring admission list, and the test compares the list with a copy of itself. Derive the operationstore KeptContracts list from the bound capabilities, using the Contract() record F5 adds. | [C1-08](../../report-fable.md#c1-08) | F5 WP5.17 | S | None. | A capability that answers kept without being listed fails the test. |
| **G3.3** The objects a GitOps source must exclude | The spec requires a GitOps source to exclude each add-on instance's owned objects, but no command shows them. Add a read-only view (a command or a status JSON member) listing each instance's owned objects (group, kind, namespace, name, uid and owning step) from completion evidence. | [C5-05](../../report-fable.md#c5-05) | F7 WP7.33 | M | None: output only. | A golden over an applied add-on; make check. |
| **G3.4** Entry power read before the prompts | Entry power readings run after the confirmation and password prompts, so a confirmed apply or destroy can still be refused by lifecycle.start-power. For targets with custodied credentials, read entry power advisorily under the shared lock before the prompts, and change cli.md to allow it. | [E9-06](../../report-fable.md#e9-06) | F5 WP5.19 | S | None. | A test where a powered-on target is reported before the confirmation. |

### 4.5 Additions to audit 010's format windows

These move a record, a plan digest or a destroy plan, so they cannot run between phases. Each joins the window named, beside the audit 010 package named, and is rehearsed and drained with it.

| Window | Beside | Closes | What |
| --- | --- | --- | --- |
| Window A1 (F3) | [WP3.1](../../../010-lifecycle-coherence/report-fable.md#wp3-1) | [X4-06](../../report-fable.md#x4-06) | Extend the read-only in-flight check to completed contexts a new build's stricter record shapes would refuse, and correct the operator guide's pre-install stocktake (docs/operator-guide.md, 'pre-upgrade' paragraph). |
| Window A1 (F3) | [WP3.2](../../../010-lifecycle-coherence/report-fable.md#wp3-2) | [C3-01](../../report-fable.md#c3-01) | Only if G1.1 moves the os-erase contract golden: deliver it here, beside WP3.2's coverage change. |
| Window A2 (F6) | [WP6.5](../../../010-lifecycle-coherence/report-fable.md#wp6-5) | [E6-09](../../report-fable.md#e6-09) | When the phase of each removal is frozen, a block whose frozen inverse is nothing or leaves-with gets phase none; give the phase table (inverse kind by opt-in) a table test, and fix disk discovery's pre-stop opt-in first, or the freeze keeps today's error. |
| Window A2 (F6) | [WP6.2](../../../010-lifecycle-coherence/report-fable.md#wp6-2) | [C6-07](../../report-fable.md#c6-07) | Every Ceph step reads the cluster FSID and owner once, from the cluster proof (ProvedCluster), not FSIDFor(applying operation) outside bootstrap. |
| Window B (F8) | [WP8.21](../../../010-lifecycle-coherence/report-fable.md#wp8-21) | [S3-03](../../report-fable.md#s3-03), [S3-04](../../report-fable.md#s3-04), [S6-04](../../report-fable.md#s6-04), [S1-01](../../report-fable.md#s1-01), [S2-01](../../report-fable.md#s2-01) | Keep a revision while the registry, a retained operation or a receipt in the window names it, and collect the rest on any context; discard a frozen revision whose commit failed; selection history becomes a rolling window behind a selection-base record, so the 4,097th selection succeeds; reclaim the idle claim a refused additive apply leaves; and, after Q-A, compaction for a context that is never destroyed (WP8.21 compacts only after a completed whole destroy). |
| Window B (F8) | [WP8.19](../../../010-lifecycle-coherence/report-fable.md#wp8-19) | [P7-07](../../report-fable.md#p7-07) | Selection receipts carry the content digest of the revision they select, operation registrations record the selection sequence, and history marks 'same content as sequence N'. |
| Window B (F8) | [WP8.3](../../../010-lifecycle-coherence/report-fable.md#wp8-3) | [C6-07](../../report-fable.md#c6-07) | Split the Ceph object-user marker into an immutable identity and mutable attributes, in the same move as the ownership identity marks. |
| Window B (F8) | [WP8.2](../../../010-lifecycle-coherence/report-fable.md#wp8-2) | [X4-02](../../report-fable.md#x4-02) | Operation and attempt record the executable digest and a modified-tree flag, otherBuild compares digests, remedies name the digest, and the build stamps an untracked or dirty tree. Keeping a copy of the registering binary stays an owner question (009 O24, option b). |
| Window B (F8) | [WP8.1](../../../010-lifecycle-coherence/report-fable.md#wp8-1) | [E3-08](../../report-fable.md#e3-08) | A plan that depends on earlier operations' evidence freezes the identities of the records it read (evidenceInputs) under the plan digest, and history and explain show them. |
| Window B (F8) | [WP8.1](../../../010-lifecycle-coherence/report-fable.md#wp8-1) | [S4-08](../../report-fable.md#s4-08) | A restoring apply records the retained or abandoned residue of the staged destroy it restores ('Residue: life, operation') on the new holding, and status and destroy --dry-run show it. |
| Window B (F8) | [WP8.1](../../../010-lifecycle-coherence/report-fable.md#wp8-1) | [P5-06](../../report-fable.md#p5-06) | Pass the controller host's identity into bare-metal and port-pinned Machine requests and assert it is not the target in the target proof and the identity read (only the spec rule rides on WP4.22). |

### 4.6 Audit 010 packages that must also close these 009 findings

Audit 010 carries these findings inside a package it kept or absorbed from audit 009, but the package text does not name them. Whoever builds the package closes them too, from their audit 009 record.

| Audit 010 package | Phase | Also closes | What to add |
| --- | --- | --- | --- |
| [WP1.16](../../../010-lifecycle-coherence/report-fable.md#wp1-16) A continuation is never refused by the apply ledger | 1 | [E2-05](../../report-fable.md#e2-05) | Carried without being named; close each from its audit 009 record. |
| [WP1.17](../../../010-lifecycle-coherence/report-fable.md#wp1-17) The bound is stated and status is honest at it | 1 | [U5-02](../../report-fable.md#u5-02) | Carried without being named; close each from its audit 009 record. |
| [WP2.6](../../../010-lifecycle-coherence/report-fable.md#wp2-6) Whole-plan goldens | 2 | [C1-05](../../report-fable.md#c1-05) | Carried without being named; close each from its audit 009 record. |
| [WP2.13](../../../010-lifecycle-coherence/report-fable.md#wp2-13) Exact stops and a stop coverage ratchet | 2 | [E8-05](../../report-fable.md#e8-05), [P11-04](../../report-fable.md#p11-04), [P11-05](../../report-fable.md#p11-05) | Carried without being named; close each from its audit 009 record. |
| [WP3.3](../../../010-lifecycle-coherence/report-fable.md#wp3-3) Host facts and frozen survivors | 3 | [X7-09](../../report-fable.md#x7-09) | Carried without being named; close each from its audit 009 record. |
| [WP4.18](../../../010-lifecycle-coherence/report-fable.md#wp4-18) Governance repairs and the direction recorded | 4 | [P12-04](../../report-fable.md#p12-04), [P12-08](../../report-fable.md#p12-08), [S7-06](../../report-fable.md#s7-06) | Carried without being named; close each from its audit 009 record. |
| [WP4.19](../../../010-lifecycle-coherence/report-fable.md#wp4-19) The lifecycle contract says what the code does | 4 | [P1-07](../../report-fable.md#p1-07), [P1-09](../../report-fable.md#p1-09), [P2-05](../../report-fable.md#p2-05), [P3-06](../../report-fable.md#p3-06), [P3-07](../../report-fable.md#p3-07), [P4-04](../../report-fable.md#p4-04), [P4-06](../../report-fable.md#p4-06), [P6-03](../../report-fable.md#p6-03), [P7-08](../../report-fable.md#p7-08), [P9B-05](../../report-fable.md#p9b-05), [P10-07](../../report-fable.md#p10-07), [X8-08](../../report-fable.md#x8-08) | Carried without being named; close each from its audit 009 record. |
| [WP4.20](../../../010-lifecycle-coherence/report-fable.md#wp4-20) A lifecycle glossary | 4 | [P5-08](../../report-fable.md#p5-08), [P7-06](../../report-fable.md#p7-06), [P8-08](../../report-fable.md#p8-08) | Carried without being named; close each from its audit 009 record. |
| [WP4.21](../../../010-lifecycle-coherence/report-fable.md#wp4-21) The state table completed; one table for attempts and resolutions | 4 | [P2-04](../../report-fable.md#p2-04) | Carried without being named; close each from its audit 009 record. |
| [WP4.22](../../../010-lifecycle-coherence/report-fable.md#wp4-22) A safety catalog, the erase proof chain and a table of dead ends | 4 | [E9-02](../../report-fable.md#e9-02) | Carried without being named; close each from its audit 009 record. |
| [WP5.9](../../../010-lifecycle-coherence/report-fable.md#wp5-9) Lifecycle goldens rendered from the real engine | 5 | [U2-02](../../report-fable.md#u2-02) | Render the plan goldens through writeLifecyclePlan (staged destroy floor, keeps, residue, restore; widened and restoring plans) and add confirmation-prompt goldens for whole, staged and abandon destroys. |
| [WP5.10](../../../010-lifecycle-coherence/report-fable.md#wp5-10) A proved outcome is never lost and the operation state follows the durable records | 5 | [E4-08](../../report-fable.md#e4-08), [P1-05](../../report-fable.md#p1-05), [P9A-01](../../report-fable.md#p9a-01), [P9A-05](../../report-fable.md#p9a-05) | Carried without being named; close each from its audit 009 record. |
| [WP5.11](../../../010-lifecycle-coherence/report-fable.md#wp5-11) Adapter protocol uniformity | 5 | [C7-05](../../report-fable.md#c7-05), [E10-08](../../report-fable.md#e10-08) | Carried without being named; close each from its audit 009 record. |
| [WP5.13](../../../010-lifecycle-coherence/report-fable.md#wp5-13) Engine and test sweep (Low findings) | 5 | [X3-05](../../report-fable.md#x3-05), [X6-08](../../report-fable.md#x6-08), [X7-05](../../report-fable.md#x7-05), [X7-06](../../report-fable.md#x7-06) | Carried without being named; close each from its audit 009 record. |
| [WP5.17](../../../010-lifecycle-coherence/report-fable.md#wp5-17) Contract record and composition guard | 5 | [X7-01](../../report-fable.md#x7-01) | State the port vocabulary move: Capability, PlanInput, Execution and the other port types, the 32 importers, and a fitness test that domains never import lifecycle. |
| [WP5.21](../../../010-lifecycle-coherence/report-fable.md#wp5-21) One confirmer port and a plan-bound question | 5 | [E9-04](../../report-fable.md#e9-04) | A data-loss digest also binds the context's incarnation and decided basis, so a digest from an earlier life is refused authorize.stale. If this records anything new, it joins window B. |
| [WP5.22](../../../010-lifecycle-coherence/report-fable.md#wp5-22) A repeated destroy continues; approvals name the loss | 5 | [E7-05](../../report-fable.md#e7-05) | Carried without being named; close each from its audit 009 record. |
| [WP6.2](../../../010-lifecycle-coherence/report-fable.md#wp6-2) Impacts and dispositions from Effects; one Ceph removal helper (finishes TD-W4) | 6 | [C6-03](../../report-fable.md#c6-03) | Carried without being named; close each from its audit 009 record. |
| [WP7.2](../../../010-lifecycle-coherence/report-fable.md#wp7-2) One typed field delta and an honest diff | 7 | [E12-06](../../report-fable.md#e12-06), [E12-07](../../report-fable.md#e12-07), [E12-08](../../report-fable.md#e12-08), [S7-09](../../report-fable.md#s7-09) | Carried without being named; close each from its audit 009 record. |
| [WP7.3](../../../010-lifecycle-coherence/report-fable.md#wp7-3) One change admission with claims | 7 | [P5-07](../../report-fable.md#p5-07), [S7-02](../../report-fable.md#s7-02), [S7-10](../../report-fable.md#s7-10), [S4-02](../../report-fable.md#s4-02) | Close the update-policy vocabulary (verdict enum, reason-code table), drop the Network-specific descriptionSourceProved and networkDescriptionsReplaced for a per-rule counter, generalize or delete the byte-level source proof, and record the Holding split (origin, current, generation) as the design item for field updates. |
| [WP7.31](../../../010-lifecycle-coherence/report-fable.md#wp7-31) Bounded lease waits, holder records and command pairs | 7 | [X3-01](../../report-fable.md#x3-01), [X3-03](../../report-fable.md#x3-03), [X3-06](../../report-fable.md#x3-06) | Carried without being named; close each from its audit 009 record. |
| [WP7.32](../../../010-lifecycle-coherence/report-fable.md#wp7-32) Results tell one truth, in JSON and on screen | 7 | [P8-05](../../report-fable.md#p8-05) | Add the result variant tables (preview, executed, settled, refused) with required and optional members and the receipt keys. Audit 009 rejected a JSON Schema export; it stays out. |
| [WP7.32](../../../010-lifecycle-coherence/report-fable.md#wp7-32) Results tell one truth, in JSON and on screen | 7 | [E13-05](../../report-fable.md#e13-05), [P8-10](../../report-fable.md#p8-10), [U2-01](../../report-fable.md#u2-01), [U2-06](../../report-fable.md#u2-06), [U2-08](../../report-fable.md#u2-08), [U3-05](../../report-fable.md#u3-05), [U3-06](../../report-fable.md#u3-06), [U3-08](../../report-fable.md#u3-08), [U4-07](../../report-fable.md#u4-07) | Carried without being named; close each from its audit 009 record. |
| [WP7.33](../../../010-lifecycle-coherence/report-fable.md#wp7-33) Status, guard and handoff tell the truth | 7 | [E5-02](../../report-fable.md#e5-02) | Drop the second loop that lists a running block twice in the handoff reasons, and state the added reasons in the spec. |
| [WP7.34](../../../010-lifecycle-coherence/report-fable.md#wp7-34) History shows what the store already holds | 7 | [S2-06](../../report-fable.md#s2-06) | One order and one cursor over all history sections, an --invocation filter, and the help text that names invocations. |
| [WP7.34](../../../010-lifecycle-coherence/report-fable.md#wp7-34) History shows what the store already holds | 7 | [X9-08](../../report-fable.md#x9-08) | Carried without being named; close each from its audit 009 record. |
| [WP7.35](../../../010-lifecycle-coherence/report-fable.md#wp7-35) Logs sweep (Low findings) | 7 | [U6-06](../../report-fable.md#u6-06) | UTC timestamps on the task and play banners of --raw output, and a date header in the default mode. |
| [WP7.36](../../../010-lifecycle-coherence/report-fable.md#wp7-36) Typed exits; status, plan and receipt from one decision | 7 | [E13-02](../../report-fable.md#e13-02), [E13-07](../../report-fable.md#e13-07), [P8-03](../../report-fable.md#p8-03) | Carried without being named; close each from its audit 009 record. |
| [WP7.37](../../../010-lifecycle-coherence/report-fable.md#wp7-37) Exit statuses from one function, with the table of receipt, exit and next step | 7 | [E11-09](../../report-fable.md#e11-09), [E12-04](../../report-fable.md#e12-04), [P8-09](../../report-fable.md#p8-09) | Carried without being named; close each from its audit 009 record. |
| [WP8.3](../../../010-lifecycle-coherence/report-fable.md#wp8-3) Context ownership identity in every mark | 8 | [S7-07](../../report-fable.md#s7-07) | The purge message lists each claimed key with its owner, and a re-apply after a leftover removed by hand is tested. |
| [WP8.16](../../../010-lifecycle-coherence/report-fable.md#wp8-16) A context journal for every verb, with the actor, and a store writer stamp | 8 | [E2-02](../../report-fable.md#e2-02), [S2-08](../../report-fable.md#s2-08) | Carried without being named; close each from its audit 009 record. |
| [WP8.18](../../../010-lifecycle-coherence/report-fable.md#wp8-18) Mutation evidence names its operation and doubles as the registration intent | 8 | [S6-05](../../report-fable.md#s6-05), [S6-06](../../report-fable.md#s6-06) | Carried without being named; close each from its audit 009 record. |
| [WP8.29](../../../010-lifecycle-coherence/report-fable.md#wp8-29) Local termination proof and one deadline rule | 8 | [E10-07](../../report-fable.md#e10-07) | An optional per-group idle budget that ends a silent adapter run early (runner.idle). |
| [WP9.12](../../../010-lifecycle-coherence/report-fable.md#wp9-12) The spec matrix and the model checks in CI | 9 | [P1-10](../../report-fable.md#p1-10), [P9B-06](../../report-fable.md#p9b-06), [S4-06](../../report-fable.md#s4-06) | Carried without being named; close each from its audit 009 record. |
| [WP9.13](../../../010-lifecycle-coherence/report-fable.md#wp9-13) History complete | 9 | [S7-01](../../report-fable.md#s7-01), [U6-02](../../report-fable.md#u6-02), [X8-06](../../report-fable.md#x8-06) | Carried without being named; close each from its audit 009 record. |
| [WP9.16](../../../010-lifecycle-coherence/report-fable.md#wp9-16) One review digest and typed flags for what changes a plan | 9 | [E3-04](../../report-fable.md#e3-04) | The dry run shows the plan and input digests for every plan, and apply and destroy accept --expect-plan, refusing apply.plan-changed or destroy.plan-changed, so an unattended run is bound to the plan reviewed (with OD74, 009's O27). |
| [WP9.16](../../../010-lifecycle-coherence/report-fable.md#wp9-16) One review digest and typed flags for what changes a plan | 9 | [P6-06](../../report-fable.md#p6-06) | Carried without being named; close each from its audit 009 record. |
| [WP9.17](../../../010-lifecycle-coherence/report-fable.md#wp9-17) One preview name, flag relations, structured help and a `history` command | 9 | [U1-07](../../report-fable.md#u1-07) | Carried without being named; close each from its audit 009 record. |
| [WP9.18](../../../010-lifecycle-coherence/report-fable.md#wp9-18) "Held by" lines, then the split of the page | 9 | [P3-09](../../report-fable.md#p3-09), [P6-10](../../report-fable.md#p6-10), [P11-07](../../report-fable.md#p11-07) | Carried without being named; close each from its audit 009 record. |
| [WP9.19](../../../010-lifecycle-coherence/report-fable.md#wp9-19) A guide that teaches the lifecycle | 9 | [U5-03](../../report-fable.md#u5-03), [U5-06](../../report-fable.md#u5-06), [U5-07](../../report-fable.md#u5-07), [U5-08](../../report-fable.md#u5-08) | Carried without being named; close each from its audit 009 record. |

### 4.7 Owner questions audit 010 no longer asks

Audit 010 asks every audit 009 decision again (its Appendix G), but some lost an option or a part. Each question belongs with the audit 010 decision named, so it is answered once.

| Question | Ask with | What to decide | Recommended |
| --- | --- | --- | --- |
| Q-A | OD63 (009 O20) | Should old history also be dropped for a context that is never destroyed (a rolling window over operations and a fold checkpoint), and should the selection receipts and input revisions keep a rolling window? OD63 only compacts after a completed whole destroy. | Yes. Without it a long-lived context still reaches the operation-area and selection limits, whose only exit is deleting and recreating it. |
| Q-B | OD12 and OD83 (009 O7) | Audit 009 asked whether Bootwright will ever apply an edit of an applied object step by step (yes, replace only, or not yet). OD12 and OD83 ask only about inert fields and take-back. | Ask the wide question once, so the field-update work has a recorded direction. |
| Q-C | OD47 (009 O16) | Which exact exit status means what (0, 1, 2, 3, 4, 130, 255), and which number does diff return for 'could not read'? | 009's table: 4 for refused with nothing changed, and a separate diff status the owner picks. |
| Q-D | OD70 (009 O21) | Record the user id and login name, or the user id only; and write a privacy rule for it in the security page? | Name and id, with a privacy rule. |
| Q-E | OD74 (009 O27) | Must every unattended run, not only a risky one, carry the digest of the plan that was reviewed? | Only risky ones, as 009 and 010 recommend; the option should still be asked. |
| Q-F | OD53, OD79 | A build change refuses often (one fingerprint covers all twelve Ceph kinds; playbook and role content is outside the fingerprint). OD53 widens the fingerprint. Split it per kind and add the automation content, or accept more refusals? | Decide it with OD53, on the production road (009 C1-03, X4-03). |
| Q-G | OD12 | Record slices X800 to X806 as authorized first steps of a field-update direction, and open one item per remaining step? | Yes; today nothing authorizes them in the trail. |
| Q-H | OD13 | Is D288 clause 8 the answer to the staged-destroy page's open question about physical OpenShift nodes, and does Q130 become 'fresh stores only, no retirement refusal'? | Yes to both, as the development policy already says. |

### 4.8 Not packed

| 009 findings | Why |
| --- | --- |
| [X9-09](../../report-fable.md#x9-09) | Audit 009 decided to build no hash chain over the journal: only root can rewrite the store and could recompute a chain. Tamper evidence belongs to the production road. |
| [U6-07](../../report-fable.md#u6-07) | A support bundle was rejected for now by audit 009's operator panel: no consumer yet. |
| [X4-08](../../report-fable.md#x4-08) | The production-readiness roadmap; its timing is OD79 (009 O32). |
| [X7-07](../../report-fable.md#x7-07) | The comment ceiling is an owner rule; OD81 (009 O34) asks it. |
| [C1-03](../../report-fable.md#c1-03), [X4-03](../../report-fable.md#x4-03) | Owner question Q-F. |
| [E4-06](../../report-fable.md#e4-06) | Fixed before audit 010's tree by 7a12f0f44. |

## 5. Verification and limits

- Each of the 333 findings was judged by a Claude Sonnet 5.5 agent against the audit 010 report, its finding records, its plan data and, where a cited file changed between `c35280a67` and `b98fa0e18`, the code at `b98fa0e18`. A Claude Opus 5.5 agent then re-checked every judgment at the sources, trying to find coverage for each gap and to disprove each claim of coverage: 333 verified, 26 overturned. The verifier's status is the one recorded.
- The 86 findings that an audit 010 finding cites by id were judged like the others: a citation sometimes names a related finding, not the same defect (S2-01 is cited by a finding about the scheduler).
- Four Claude Opus 5.5 readers compared what audit 009 evaluated beyond its findings (measurements, designs, decisions); their results inform sections 3 and 4.7 and were spot-checked, not verified by a second reader.
- The pack was placed by the orchestrator against audit 010's phase list and window rule. Sizes are estimates. Whether a package moves a format was judged from its description; audit 010's stop rule applies if review finds otherwise.
- No test, build or Bootwright command ran for this follow-up. Gates of the commit that adds it are in its message.

## 6. Complete findings

One row per audit 009 finding (duplicates merged, as in audit 009's catalog). "Where in audit 010" names the audit 010 finding, package or section the verification found; "Pack" names where this follow-up puts what is missing.

| 009 finding | Severity | Status in 010 | Where in audit 010 | Pack |
| --- | --- | --- | --- | --- |
| [C1-01](../../report-fable.md#c1-01) | Medium | named-in-010 | Report line 7578 absorbs C1-01 into TA-W7 (WP5.17), TA-W8, TA-W9 and TA-W14. Line 7897: 'C1-01 (removal by optional interfaces) \| amend \| HostBound, NodeBound and OnlineRetirementHosts become the one mandatory Hosts answer. The other r... | - |
| [C1-02](../../report-fable.md#c1-02) | Medium | re-found | D03-F02 (tracked '009:C1-02 (E6-01, phases recomputed)'): 'Removal phases are recomputed on every invocation and only leavesWith is frozen and proved'. WP6.5 freezes each block's phase and stop group, checked by proveInverse. WP8.65: 'Di... | - |
| [C1-03](../../report-fable.md#c1-03) | Medium | partly-carried | WP3.1 (009:P5.2 narrowed: read-only check listing contexts with an operation in flight); WP8.2 (build-identity stamp; 'the drain check names the build each context needs'); OD79 (merges 009 O32, production-readiness timing, 'After B'); T... | not packed |
| [C1-04](../../report-fable.md#c1-04) | Low | re-found | D05-F06 does not cite C1-04 in its tracked field ('009:C1-01 (adjacent), 009:X7-03'). It is about graph facets: requirements, catalog rows, stage, exclusive and throttle keys, and 'how the removal is ordered and phased'. It is not about... | - |
| [C1-05](../../report-fable.md#c1-05) | Low | package-only | 009:P2.4 absorbed into WP2.6, WP2.7 and WP2.8 (TG-W7); P2.1 amended into WP2.11 ('covers ... abandonment'); P5.10 kept as WP9.13. No 010 finding states the test gap. | addition to WP2.6 |
| [C1-07](../../report-fable.md#c1-07) | Low | in-plan-text | WP5.18 (TA-W8, absorbs TC-W6): 'Removal(block) grows into Facts(block) ... HostBound, NodeBound ... are gone', with the note 'removes OnlineRemoval, OnlineRetirement, PreStopRemoval, OnlineKeptHosts' and the gate 'A decode error refuses... | - |
| [C1-08](../../report-fable.md#c1-08) | Low | dropped | Report line 7562: "P2.4 / W6.5 (conformance and phase goldens) \| absorb \| Becomes TA-W4: a per-binding facets golden, a per-example-block facts golden and a host-preparation truth table". WP2.6/WP2.7/WP2.8 text has no derivation of Kep... | G3.2 |
| [C2-01](../../report-fable.md#c2-01) | Medium | re-found | MX-F06 (confirmed): 'Libvirt domain and disk ownership rests on names alone, so a same-named leftover is adopted and later deleted; already tracked as B568 and 009:C2-01'. Also R11-F06 and C01-F03. WP8.3: 'Every mark and context-derived... | - |
| [C2-02](../../report-fable.md#c2-02) | High | re-found | C03-F01 (High): 'vSphere VM left by an apply that failed before readiness cannot be destroyed ... unchanged since 009 C2-02'. WP1.7 is a temporary phase-1 guard. WP8.31 is the final fix and 'replaces 009:P1.4'. | - |
| [C2-03](../../report-fable.md#c2-03) | Low | in-plan-text | WP1.6 outcome: 'an owned KubeVirt disk left without its VM is removed'; note keeps the KubeVirt part of 009:P1.5 | - |
| [C2-04](../../report-fable.md#c2-04) | Low | re-found | C01-F04 (host half: libvirt HostCapability.Removal states no Retains for packages and daemons) and R10-F01 (report line 15563: 'host half is 009:C2-04'). Backlog B167 (line 21838): 'HostCapability.Removal declares Retains for the hypervi... | - |
| [C2-05](../../report-fable.md#c2-05) | Low | re-found | C02-F04 (tracked 009:C2-05) states the defect: bare-metal removal runs through the adapter, lends the BMC user, password and CA, and publishes 'changed' for a no-op, unlike the hardware release. Row 7578 absorbs C2-05, closed by TA-W14.... | - |
| [C2-06](../../report-fable.md#c2-06) | Low | re-found | C03-F05 (tracked 009:C2-06, B733) reports that vSphere is the only virtual arm without a root-disk reset. Row 8866: 'TE-W2 states it as a generated refusal row; the reset itself stays B733.' WP8.32 (window B, with TF-W5) implements machi... | - |
| [C3-01](../../report-fable.md#c3-01) | Medium | package-only | Report line 8547 (TD design, P1.3 replace): 'Its second half (no erase after a refusal before boot) is kept in TD-W9'; line 10869: 'the part about installs refused before boot goes to WP8.52 (TD-W9)'. WP8.52 and TD M7 text and gates do n... | G1.1; Window A1 via WP3.2 |
| [C3-02](../../report-fable.md#c3-02) | High | re-found | C07-F01 (High, tracked B1640 and 009:C3-02): 'Data-only or waived physical erase retires the host firewall without contact'. It cites the same code lines. WP3.2 'closes C07-F01, absorbs 009:P1.3': 'A data-only or waived erase never recor... | - |
| [C3-03](../../report-fable.md#c3-03) | Medium | named-in-010 | Line 8561: 'C3-03 (computed on-destroy line in the apply preview) \| absorb \| The apply preview renders the same M1 and M2 dispositions, computed and not frozen.' Line 8236: P3.10's provided-host parts (C3-03, C3-04, C3-06) move into TC... | - |
| [C3-04](../../report-fable.md#c3-04) | Medium | re-found | C10-F03 (line 15505): 'Provided hosts keep chrony pointed at a managed NTPServer a destroy removes; survivor warning covers only Ceph storage effects'. Theme TD/TC root (line 15496) has D08-F03 also reported as: 'a destroy removes a mana... | - |
| [C3-05](../../report-fable.md#c3-05) | Low | re-found | C06-F01, R12-F03 and S4-F05 each state that a kept physical install retains the bootwright account with sudo and the fleet key, unnamed in the plan, and each tracks 009:C3-05. Report line 1604 states the residue. Row 8555: 'The access a... | - |
| [C3-06](../../report-fable.md#c3-06) | Low | re-found | K05-F01 and R3-F01 (tracked 009:C3-06): retaining removals including the provided time and registration steps answer completed unread. C08-F01 (tracked 009:C3-06): the records are unkeyed and retained on destroy. Report line 8236 says 00... | - |
| [C3-07](../../report-fable.md#c3-07) | Low | in-plan-text | The audit 010 report names C3-07 only in C09-F06's 'Already tracked' line (report 15803). C09-F06 is about the daemon's prior state not being recorded, so it does not re-find this defect. The plan text does cover the fix. Section 8 TD M1... | - |
| [C3-08](../../report-fable.md#c3-08) | Low | dropped | Appendix G row 23273: 009:P3.14 'replaced' by WP8.34, note 'Merged.'; stance row 7891 says P3.14 was 'Replaced by declared need classes and a generated table (M9)'. WP8.34 text covers only provisions, need classes and the generated Refer... | G1.4 |
| [C4-01](../../report-fable.md#c4-01) | Medium | re-found | C11-F01 (tracked 009:C4-01, C4-02, C4-03, B1799): 'Image and release fills state nothing to take back but still run an adapter'. It cites the same lines (fill.go:171, infrastructure-services.md:1054). WP6.1: 'Removals declaring no action... | - |
| [C4-02](../../report-fable.md#c4-02) | Medium | re-found | Two findings state the defect. C11-F01's second point: an unread removal check answers completed, and a prior apply block is recorded no-effect. R3-F01: retaining removals answer completed unread, the fills included. WP6.7 (replaces 009:... | - |
| [C4-03](../../report-fable.md#c4-03) | Low | re-found | C11-F01 (Medium, narrowed) has the same cause: the inverse vocabulary has no member for 'taken back by another block', so the image and release fills state 'nothing' in free text, run an adapter, and synthesize Absent evidence without an... | - |
| [C4-04](../../report-fable.md#c4-04) | Low | re-found | MX-F08 (tracked 009:C4-04, report 15051) has the same cause and consequence. Row 8237: 'The bridge cycle (C4-04) gets a working staged exit in TC-W10 by moving bridge-use to the attaching Machines; TC-W1 names purge until then.' This is... | - |
| [C4-05](../../report-fable.md#c4-05) | Medium | named-in-010 | Report 7376: 'The cross-context use of managed services (part of B571, 009 C4-05) stays parked in every theme.' Row 8240: 'Recorded as outside the M8 guarantee. It gets an M7 use key only when a second consumer context becomes supported.... | - |
| [C4-06](../../report-fable.md#c4-06) | Low | in-plan-text | No 010 finding states it. C09-F06 cites it but is about the provided firewalld. WP8.43: 'Every apply impact is reversed or named in Retains, and a test checks this' (gate: 'A pairing test over the real frozen plans of every example'). Th... | - |
| [C4-07](../../report-fable.md#c4-07) | Low | re-found | R14-F02 (line 15649, tracked 009:C4-07): 'The managed-service and artifact-server removal (service.go:199) sets no Retains, although the spec says the pulled image stays in the host store ... destroy --dry-run therefore does not show the... | - |
| [C4-08](../../report-fable.md#c4-08) | Low | named-in-010 | Appendix C record B323 (still open, disposition do, recommends final inspect with foreign: true and a 'socket-held' refusal, In the plan WP6.7); component section 'Q25 ... violated, tracked as B323'; WP6.7 items include B323; WP7.38 outc... | - |
| [C5-01](../../report-fable.md#c5-01) | Medium | re-found | C13-F06 (tracked B1799 and 009:C5-01): 'A fresh destroy records an unknown add-on or network apply block as no-effect, from a removal check that reads nothing'. WP6.7 records an unread completion as (unknown, failed). WP7.16 removes the... | - |
| [C5-02](../../report-fable.md#c5-02) | Medium | re-found | C12-F01 (line 15363): 'On bare-metal nodes, the installation block's frozen inverse retains ... which leaves with node Machines this removal deletes (install.go:215). The clause after the comma is false: the same plan's bare-metal Machin... | - |
| [C5-03](../../report-fable.md#c5-03) | Medium | re-found | R20-F01 (merged at line 15382: 'Physical-cluster destroy withdraws only kubeconfig access without warning; already recorded as 009:C5-03') and C19-F01. Report: 'C5-03 ... \| replace \| Replaced by M4: a frozen, confirmed impact ...' (TD-... | - |
| [C5-04](../../report-fable.md#c5-04) | Medium | named-in-010 | Line 8857: '009 P4.7 / E8-04 / C5-04 ... \| absorb \| Delivered by TE-W3. C5-04 is largely made moot by placement (TE-W1)'. R18-F03 restates 'destroy --stage add-ons can never remove a started instance (009:C5-04)'. WP4.7: refusals 'name... | - |
| [C5-05](../../report-fable.md#c5-05) | Low | dropped | P3.14 replaced by WP8.34 ('Merged.'). The report has no hits for resource.exclusions, handoff.objects or 'must exclude'. The 'Owned objects' status section in B578/B591/WP7.24 (M6 Inventory) lists Bootwright objects (kind and name, Life)... | G3.3 |
| [C5-06](../../report-fable.md#c5-06) | Low | re-found | C18-F04 (with R18-F05) reports that the CustomPlaybook reserved kind has no inverse and defaults to enabled, and proposes 'As 009:C5-06 proposes: remove CustomPlaybook and ClusterAddon.spec.steps'. The verifier says this conflicts with D... | - |
| [C6-01](../../report-fable.md#c6-01) | Low | in-plan-text | WP1.6 outcome: 'the Ceph kept-host removal re-checks user data on every attempt' | - |
| [C6-02](../../report-fable.md#c6-02) | Medium | in-plan-text | WP4.23 (009:P3.10, amended/narrowed): 'the Ceph surviving-host stop is the one the catalog promises' | - |
| [C6-03](../../report-fable.md#c6-03) | Low | package-only | 009:P5.8 is absorbed into WP6.2 ('The five Ceph removal dispatches share one helper that outputs Effects with coverage'), with fate note 'Merged; the helper outputs Effects'. R16-F02 cites C6-03 only for spec wording. | addition to WP6.2 |
| [C6-04](../../report-fable.md#c6-04) | Low | named-in-010 | Line 7578: '009 findings ... C6-04/C6-05 ... \| absorb \| Closed by TA-W7, TA-W8, TA-W9 and TA-W14'. C14-F04 (line 13878ff, tracked 009:C6-04) re-states the image part: 'Image removal states release-image and no inverse, yet runs a playb... | - |
| [C6-05](../../report-fable.md#c6-05) | Medium | re-found | K05-F01 (Medium, narrowed): many removal checks build their evidence in Go and read nothing, including the non-physical Ceph host (host.go:737) and the Ceph image (image.go:389). Its verdict calls it a roll-up of 009 C3-06, C4-02, C5-01... | - |
| [C6-06](../../report-fable.md#c6-06) | Medium | named-in-010 | R16-F03: 'the code duplication is already 009 C6-06'. Its verifier puts the code part in the C6-06 work. WP6.2: 'The five Ceph removal dispatches share one helper that outputs Effects with coverage'. | - |
| [C6-07](../../report-fable.md#c6-07) | Medium | dropped | WP6.2 (absorbs P5.8, note 'Merged; the helper outputs Effects') states only 'The five Ceph removal dispatches share one helper that outputs Effects with coverage'. The Appendix G amend at line 8553 keeps only the helper. Line 2330 praise... | Window A2 via WP6.2; Window B via WP8.3 |
| [C6-08](../../report-fable.md#c6-08) | Low | partly-carried | C16-F03 and R16-F02 state the same ambiguity on ceph-resources.md and cite '009:C6-08 (same issue on ceph.md)'. The verifier says 'Fold it into the 009:C6-08 spec fix so both pages change together'. WP1.23 corrects the TS-P01 pages and m... | G2.2 |
| [C7-02](../../report-fable.md#c7-02) | Low | re-found | MX-F07 (Low, 'Tracked as 009:C7-02'): libvirt Machine removal checks shut off once, then undefines and deletes disks with no re-read. WP1.5: 'stops its BMC first. It reads the domain again by UUID before undefine and before each disk dir... | - |
| [C7-03](../../report-fable.md#c7-03) | Low | re-found | C11-F06 (tracked 009:C7-03): a failure in the files-fill block that does not contain 'checksum' is reported as origin unreachable, even for a local disk error. Verifier: closed refusal code plus a separate code for local storage. Carried... | - |
| [C7-04](../../report-fable.md#c7-04) | Low | in-plan-text | WP5.11 (009:P2.7, kept): 'The two protocol plugins that publish by hand use the shared implementation.' | - |
| [C7-05](../../report-fable.md#c7-05) | Low | package-only | WP5.11 (009:P2.7, kept), text only 'uniformity' and 'presentation bounds'. The exactly-one-completion test is in 009's W6.8 outcome. | addition to WP5.11 |
| [C7-06](../../report-fable.md#c7-06) | Low | in-plan-text | WP7.38 note: 'F7 keeps C7-06 (observe plays in check mode, with declared check-mode support)'; outcome 'read-only observe plays'. | - |
| [E1-01](../../report-fable.md#e1-01) | Low | named-in-010 | Report line 20977 (B1564, 'Why not the cheapest'): "those are where 009 found the state lying (E1-01, E4-01, P9A-01)"; B1564 recommends "(c) One writeOperationState(store, id) that reads the block records" (WP1.21). WP5.10: "A crashed de... | - |
| [E1-03](../../report-fable.md#e1-03) | Low | in-plan-text | WP5.12 (009:P2.8, kept): 'Delete the preview without a verb. No decision path exists that no command reaches; the conformance test drives the two dry runs with no hidden floor.' OD28: 'Delete it.' | - |
| [E1-04](../../report-fable.md#e1-04) | Medium | in-plan-text | WP4.21 (009:P3.5 kept, 'Phase 4.'): 'The state machine table has a cell for every state and command, including `destroy --stage` over each apply state'. WP9.12 (P4.4 kept): 'tests check it against the table in both directions'. | - |
| [E1-06](../../report-fable.md#e1-06) | Low | in-plan-text | WP9.11 (009:P4.3): "the staged destroy, the restore, the relaxations and finalization are rows of it"; B1564 Recommended (b): 'classify, decideStaged, the restoring and relaxation checks and finalization become rows of it'. WP5.14 keeps... | - |
| [E2-02](../../report-fable.md#e2-02) | Low | package-only | 009:P5.1 kept as WP8.16 (note 'Window B (phase 8)'). P5.1 merges 009 W7.6, whose changes include "aborted registrations reclaimed or listed" and whose findings list E2-02. P5.6 was absorbed into WP8.21, which keeps only the compaction ('... | addition to WP8.16 |
| [E2-03](../../report-fable.md#e2-03) | Medium | in-plan-text | WP8.18 'Mutation evidence names its operation and doubles as the registration intent ... re-proof is one comparison; an interrupted registration is identified by id' | - |
| [E2-04](../../report-fable.md#e2-04) | Low | dropped | 009:P3.3 was absorbed into WP4.17/TR-W1 M4 (record catalog with owner, bound, retirement and exits; the catalog test compares rows 'with an explicit Go list of durable record types'). It has no ordered registration-writes table, commit-p... | G2.1 |
| [E2-05](../../report-fable.md#e2-05) | Low | package-only | WP1.16 (kept 009:P1.1): 'A refusal before any protection takes no receipt'; report line 10968: 'The W1.1 part (selection-pointer check moved to the named context; refusals before protection take no receipt) moves nothing.' 009 slice W1.1... | addition to WP1.16 |
| [E2-06](../../report-fable.md#e2-06) | Low | in-plan-text | WP7.33 outcome: 'it names ... an interrupted registration; `context update` and `context delete` refuse with the real reason'. | - |
| [E3-01](../../report-fable.md#e3-01) | Medium | re-found | R4-F02 (live, narrowed): two hard-coded passes, dependOnEnrollment and dependOnProvidedUpdates (planning.go:748, 772, called at 274), with no recorded rule per edge. D01-F03 adds that the frozen plan does not record which pass made an ed... | - |
| [E3-02](../../report-fable.md#e3-02) | Low | named-in-010 | OD64/TB-Q1 recommendation text says 'Audit 009 asked this as 009 E3-02 (a clarifying sentence only)'. Appendix G row (report line 7896) says 'E3-01, E3-02, X7-04, X7-08 ... absorb: Closed by ... M11 or the stated criterion (TB-Q1)'. C13-... | - |
| [E3-03](../../report-fable.md#e3-03) | Low | in-plan-text | WP5.22: 'The floor flag of destroy gets its own name.' | - |
| [E3-04](../../report-fable.md#e3-04) | Low | partly-carried | No finding states it (R9-F01 and R9-F03 cite other 009 ids). WP5.21: the confirmation 'names the plan digest and the step and data-loss counts'. WP5.22: the prompt before an irreversible plan 'is tied to the digest shown'. WP9.13: histor... | addition to WP9.16 |
| [E3-06](../../report-fable.md#e3-06) | Low | re-found | D04-F03 (tracked 009:E3-01, 009:E3-06): 'An edge-only change between builds is ... refused as an input change by additive, restoring and post-preparation applies'. Appendix G line 8865: 'E3-01 / E3-06 (edge identity) amend: Only the smal... | - |
| [E3-07](../../report-fable.md#e3-07) | Low | named-in-010 | C20-F06 (line 14795, tracked 009:E3-07): 'stage.go:110 drops frozen cluster owners from Machine blocks outside the clusters stage'. Its reviewer fix: 'freeze cluster owners only where they are honored (009:E3-07 option a)'. WP6.6: 'The p... | - |
| [E3-08](../../report-fable.md#e3-08) | Low | dropped | P3.14 replaced by WP8.34. There are no hits for evidenceInputs anywhere. AppliedEvidence appears only in M1 PlanOffline (a test seam that takes the evidence function as an input) and in B1180's day-2 reader. K36-F01, D05-F03, R4-F02 and... | Window B via WP8.1 |
| [E3-09](../../report-fable.md#e3-09) | Low | dropped | 009:P4.10 fate 'replaced' by WP8.38. Design rows at report 7563 ('amend: Delivered by TA-W9 ... one engine rule reads it') and 7886 ('replace ... HostReadiness chain'). No 010 text mentions splitting planning.go, compiledKey or the compi... | G2.5 |
| [E4-01](../../report-fable.md#e4-01) | Medium | named-in-010 | Report line 20977 (B1564 rationale cites E4-01); B1564 option 2(c) one writeOperationState that reads block records; WP5.10: "The operation state is computed from the step records by four fixed rules". | - |
| [E4-02](../../report-fable.md#e4-02) | Low | in-plan-text | WP5.10 (009:P2.5, kept): 'A cut between the attempt write and the block write rolls forward with no live observation.' XOC-F02 is about engine-owned power effects, a different defect. | - |
| [E4-03](../../report-fable.md#e4-03) | Low | re-found | MX-F10 (line 16751): 'the engine runs stopRemovalGroup before calling the capability (attempts.go:595-604). If that stop fails or loses its reply, the engine returns OutcomeFailed whatever the error certifies ... Only capability call sit... | - |
| [E4-05](../../report-fable.md#e4-05) | Medium | re-found | D02-F03 states the stop-all policy, tracked 009:E4-05, and S3-F02, S3-F03, S2-F04, S6-F03 and D12c-F04 are template scenarios of it. Row 7895: 'Stop-all stays the default. TB-Q5 adds an opt-in apply keep-going limited to graph-independen... | - |
| [E4-06](../../report-fable.md#e4-06) | Low | obsolete | Commit 7a12f0f44 (fix(reconciliation): throttle lifecycle recovery observations, Refs X811 B1944) adds throttleAvailable(block) to the StepResolve branch of scheduler.next(), adds TestResolutionSkipsAFullThrottleWithoutBlockingOtherObser... | not packed |
| [E4-07](../../report-fable.md#e4-07) | Low | in-plan-text | WP5.13 (009:P2.10, kept): "the notes on cohesion become items". B1564's design in WP1.21 (one writeOperationState) touches the empty-state convention only indirectly. | - |
| [E4-08](../../report-fable.md#e4-08) | Low | package-only | WP5.10 carries 009:P2.5 (kept, note 'F5.'). The fix is in 009's slice W1.4 ('a resolution whose log failed completes as unknown'), not in the package text. K04-F03 and C13-F01 are different defects. | addition to WP5.10 |
| [E5-01](../../report-fable.md#e5-01) | Medium | named-in-010 | B1170 record (K17, report line ~20592): option 2 'Leaves: Another ad hoc day-2 path with no history entry (009 E5-01, E5-04)'; 'Why not the cheapest: ... a fourth unrecorded day-2 path'. WP8.16 'Every admitted apply, preparation, destroy... | - |
| [E5-02](../../report-fable.md#e5-02) | Low | partly-carried | WP7.33 outcome: 'the handoff is not ready after a preparation-only apply, with an owed finalization or a pending credential update'. R7-F05 (lineage, 009:P5-03) and R7-F01 (field observation) are other defects. | addition to WP7.33 |
| [E5-03](../../report-fable.md#e5-03) | Medium | in-plan-text | WP7.33 (keeps 009:P3.8): "it names an owed finalization and an interrupted registration"; "the handoff is not ready ... with an owed finalization". Candidates XUS-F01/F02/F05 concern the stale cli.md:737 lifecycle sentence, a different d... | - |
| [E5-04](../../report-fable.md#e5-04) | Medium | named-in-010 | Line 8862: '009 P5.11 / O26 / E5-04 (day-2 helper for credentials and sign-on) \| amend \| Credential rotation moves to the update member. P5.11 keeps only the shared helper for sign-on suspend and resume.' Line 20594 calls a bespoke rep... | - |
| [E5-05](../../report-fable.md#e5-05) | Low | in-plan-text | WP9.14 'work on the clusters a staged destroy kept' (narrowed to the sign-on suspend and resume helper); OD61 'May a held Secret be rotated without taking back its holder, also on clusters a staged destroy kept?' (one question for 009 O2... | - |
| [E5-06](../../report-fable.md#e5-06) | Low | named-in-010 | B670 record (report line 20632): 'Where 009 E5-06 or the cluster design rewrites credential types, hold candidates as []byte with constant-time comparison.' | - |
| [E5-07](../../report-fable.md#e5-07) | Low | dropped | None. No 010 finding record contains projectionOf or 'implied evidence'. The TA M12 split-words list and WP4.20's term list omit 'projection'. 009:P3.3 (slice W1.2) was absorbed into WP4.17, which has no rename. | G2.4 |
| [E6-02](../../report-fable.md#e6-02) | Medium | re-found | D03-F02 (live, narrowed): 'Pre-stop blocks run first, ahead of their frozen dependencies, and the stage preview does not show this', with nextPreStop checking no dependencies; 'already recorded as 009:E6-01 and 009:E6-02'. WP6.5 (absorbs... | - |
| [E6-03](../../report-fable.md#e6-03) | Low | named-in-010 | Line 8229: '009 E6-03 (extra boot cycles) \| amend \| The extra boot of hosts cleaned online is kept and stated, because the all-off entry rule stays (TC-Q8)...'. OD7/TC-Q8 recommends keeping the rule (line 8367: 'Audit 009 asked this as... | - |
| [E6-04](../../report-fable.md#e6-04) | Medium | partly-carried | C02-F01 (tracked 009:E6-04) re-finds only the bare-metal start-power part: 'The refusal text still does not name the purge exit'. WP1.12 outcome: 'Every start-power, stop-group and in-use refusal separates unproved from live and names th... | G1.2 |
| [E6-05](../../report-fable.md#e6-05) | Low | named-in-010 | Line 8238 says E6-05 (survivor-rule scope) is corrected together with the M8 rule text in TC-W11. WP7.10 note: 'Carries 009:P3.2's E6-05 text'. Its outcome 'A consumer on a kept managed Machine refuses for every provider' takes the code-... | - |
| [E6-06](../../report-fable.md#e6-06) | Low | re-found | MX-F01 (Low): 'The start-power refusal prints a repeat command without the --authorize tokens or the selection ... already recorded as 009:E6-06'. WP1.13: 'The start-power remedy carries tokens and selection'. | - |
| [E6-09](../../report-fable.md#e6-09) | Low | partly-carried | D03-F02 names 009:E6-09 only in its tracked line (report 14157). Its text is about phases being recomputed on every invocation. WP6.5 (TB-W8, which absorbs P5.9) freezes each block's phase and refuses a block that is both online and pre-... | Window A2 via WP6.5 |
| [E7-01](../../report-fable.md#e7-01) | Medium | in-plan-text | WP7.36 outcome: "... says why a restore is refused and offers the lower floor. The screen, the receipt, the error text and the JSON give the same next command." R1-F02 covers missing reason prose in the spec's Restoring apply section, no... | - |
| [E7-03](../../report-fable.md#e7-03) | Low | re-found | R6-F05 (tracked 009:E7-03, 009:P4-07): 'Kept-host eligibility spread over about nine optional interfaces in one function, with no complete per-capability table'. The M3 design replaces the presence checks in keptHosts, keptNamed, retires... | - |
| [E7-04](../../report-fable.md#e7-04) | Medium | partly-carried | WP4.1 (TF M2): 'pre-effect sites have certainty-none codes'. The TF M2 rule: 'A stop fired both before and after an effect is split into two codes, the pre-effect one with certainty none.' The P1.6 absorb into TF-W2 (WP1.13) drops the 'p... | G1.2 |
| [E7-05](../../report-fable.md#e7-05) | Medium | package-only | 009:P3.11 amended into WP5.22 (whose outcome is P3.11's verbatim, 'see audit 009') and WP5.21. P3.11's slice W5.3 lists E7-05 and says 'Preview gains a Kept power field; help qualifies every target off'. The placement note ('Phase 5, wit... | addition to WP5.22 |
| [E7-07](../../report-fable.md#e7-07) | Low | in-plan-text | WP5.15 (B243, B998, B267): "Once admitted, the context can always take back everything it owns or plans to own, including a replacing removal, its retries, a resolution under a predecessor and a widened staged destroy." Gate: "a chain of... | - |
| [E8-01](../../report-fable.md#e8-01) | Medium | named-in-010 | Appendix G line 8864: '009 E8-01 / E8-07 (one changed-input policy per preparation) absorb: admitChange is the one rule for every preparation (TE-W5)'. WP7.3 has admitChange judging additive, restoring and post-preparation applies. TE-P0... | - |
| [E8-02](../../report-fable.md#e8-02) | Medium | re-found | R1-F04 (live, narrowed): the mode list at state-reconciliation.md:15-24 and project.md:176-179 omit the restoring apply and staged destroy. XPO-F01 and XAD-F01 add the preparation and the other omissions. Root problem TS-P07 is resolved... | - |
| [E8-03](../../report-fable.md#e8-03) | Medium | in-plan-text | WP4.19 (009:P3.2, amended only to move E6-05 to WP7.10): 'The contradicting, stale and missing sentences found by the lanes are corrected in place: ... the extension rules for a new scenario.' WP7.3 (absorbs 009:P4.8) replaces the admiss... | - |
| [E8-04](../../report-fable.md#e8-04) | Medium | named-in-010 | Appendix G: '009 P4.7 / E8-04 / C5-04 ... absorb: delivered by TE-W3'. TE-W3 lists 'also: E8-04'. WP4.7: 'The changed-input, restore, held-material and kept-host refusals and the additive preview name the admitted seed with the least imp... | - |
| [E8-05](../../report-fable.md#e8-05) | Low | package-only | WP2.13 (009:P2.2, kept) carries slice W7.4, which lists "preparation rows in the scenario guard". WP7.3 (absorbing 009:P4.8 with W3.5) has the gate "A table test of every flow times every difference class asserts one claim or one refusal... | addition to WP2.13 |
| [E8-07](../../report-fable.md#e8-07) | Low | named-in-010 | Appendix G line 8864 (E8-01 / E8-07 absorbed into TE-W5). TE-W5 lists 'also: E8-07'. WP7.3: 'additive.go names no kind. The enrollment Advance check is gone.' D04-F01 cites E8-07 only as adjacent. | - |
| [E9-02](../../report-fable.md#e9-02) | Low | package-only | 009 fix sits in W4.11 ('declined-confirmation remedy drops --yes', P3.6) and W5.9 ('a declined prompt never suggests --yes', P3.11). 010: WP4.22 = P3.6 outcome verbatim; WP5.22 = P3.11 outcome verbatim; WP5.21 (TH-W15) prompt port; repor... | addition to WP4.22 |
| [E9-03](../../report-fable.md#e9-03) | Low | named-in-010 | Report 9817: '009 P3.11 / W5.9 (approvals name the loss, tied to the digest shown; resolves E9-03) \| keep' with M9 design; WP5.21, WP5.22, OD30 | - |
| [E9-04](../../report-fable.md#e9-04) | Low | dropped |  | addition to WP5.21 |
| [E9-06](../../report-fable.md#e9-06) | Low | dropped | WP7.38 note lists the kept F7 parts (C7-06, E10-06, E10-09, E10-07 display), with C2-06 in WP8.32; E9-06 is in none of the seven carriers of P6.7. WP5.19 makes TC-W2 entry power a before-effect row but says nothing about running it befor... | G3.4 |
| [E10-01](../../report-fable.md#e10-01) | Medium | in-plan-text | S6-F03 cites 009:E10-01 only as related. WP1.18: 'An attempt whose host link was lost after the request loaded is recorded unknown, so it is observed before any retry'. OD4/O3 keeps answer (a), unknown, and brings the B573 lease into scope. | - |
| [E10-02](../../report-fable.md#e10-02) | Low | dropped | 009:P1.8 'Narrowed' into WP1.18, WP7.16 and WP9.2. WP1.18's note lists what remains: the lost link, the controller sweep, clone clearing and the file mask. WP9.2's 'rule text' is lent-file custody and a routes table. 009 slices W6.4 and... | G1.8 |
| [E10-03](../../report-fable.md#e10-03) | Low | in-plan-text | WP5.11 outcome (kept 009:P2.7): 'the presentation bounds are not a reason to end a run as unknown' | - |
| [E10-04](../../report-fable.md#e10-04) | Low | in-plan-text | WP7.16 outcome: 'The preparation rule is stated and checked by Judge'; gate: 'A Judge test: a completion with no preparation refuses where one is required'; note: 'Carries 009:P1.8's PrepareRequired' | - |
| [E10-05](../../report-fable.md#e10-05) | Low | named-in-010 | TF-Q7 (report 9325): 'Recommended (a) now; (b) as a later item ... Audit 009 asked this as 009 U2-07, E10-05.' The B881 options (report 20334) evaluate '(2) Fixed global grace (009 E10-05)' and choose a declared per-step grace instead. W... | - |
| [E10-06](../../report-fable.md#e10-06) | Low | in-plan-text | WP7.38 note: 'E10-06 (streaming redaction of adapter output written from now on)'; 'E10-06 rewrites no retained log'. | - |
| [E10-07](../../report-fable.md#e10-07) | Low | partly-carried | WP7.38 note keeps 'E10-07's last-report display'; TF amendment row 'P6.7 \| amend \| The runner grace window and idle timer move into M5's declared stop grace and termination order'; TF M5 text (report line 9084) and WP8.29 have no idle... | addition to WP8.29 |
| [E10-08](../../report-fable.md#e10-08) | Low | package-only | WP5.11 (009:P2.7 kept with no cut). P2.7's slice W6.8 lists E10-08 and says 'Named ending wins in outcome(), records after refused are ignored'. | addition to WP5.11 |
| [E10-09](../../report-fable.md#e10-09) | Low | in-plan-text | WP7.38 note: 'E10-09 (a correlation member on the live adapter channel only)'; 'E10-09's member never enters the operation store'. | - |
| [E11-01](../../report-fable.md#e11-01) | Medium | named-in-010 | Decision line 20960: closing the ledger only 'Leaves: ... a raise site can still override a remedy without a test (009 E11-01)'. WP4.3 gates: 'Stop.Fail refuses a caller remedy on a non-variable row'. Its outcome: 'typed exits rendered b... | - |
| [E11-02](../../report-fable.md#e11-02) | Low | in-plan-text | WP4.3: "Recovery is computed; the exit check passes over classify and the named guards"; the M1 design (line 9064): "Recovery is computed from the first exit"; line 9372: "Exits is the declaration; Recovery is computed from the first exi... | - |
| [E11-04](../../report-fable.md#e11-04) | Medium | in-plan-text | WP9.15 note: 'F9 keeps all of W5.13 except one thing: Stop.Severity and Warn(), ... the output.md wording'. | - |
| [E11-05](../../report-fable.md#e11-05) | Low | named-in-010 | K20 record (line 20960): 'Code renames under one naming rule (009 E11-05) wait for owner decision O28 (OD75)'. WP9.15: 'codes are renamed once under one rule' (renames limited to codes never compared after storage), and WP8.57/N43 covers... | - |
| [E11-06](../../report-fable.md#e11-06) | Low | in-plan-text | WP9.15 note: 'the declared registry codes so explain covers them'. | - |
| [E11-07](../../report-fable.md#e11-07) | Low | in-plan-text | WP9.15: 'The Go declarations are the source; the spec tables and the operator's stop reference are generated and checked'. The note adds 'stops.md and the operator reference generated from Go with a freshness test'. | - |
| [E11-08](../../report-fable.md#e11-08) | Low | in-plan-text | WP9.15 note: 'F9 keeps all of W5.13 except one thing: ... the output.md wording'; WP8.57 takes only the four relayed warning-code renames (N43). | - |
| [E11-09](../../report-fable.md#e11-09) | Low | package-only | 009:P4.6 (which merges W5.7, the certainty diagnostics) is kept as WP7.37 with the same outcome text, fate 'kept', note 'F7'. K05-F02 cites E11-09 but is about per-code certainty leaving Ceph prerequisite refusals unknown. | addition to WP7.37 |
| [E12-01](../../report-fable.md#e12-01) | Medium | in-plan-text | WP7.2: '`diff` separates drift from the operator's own edit' | - |
| [E12-02](../../report-fable.md#e12-02) | Medium | in-plan-text | WP1.19 outcome: 'After a staged destroy, the observing diff reads every step the context still holds, or says that there is nothing to observe' | - |
| [E12-03](../../report-fable.md#e12-03) | Medium | in-plan-text | WP7.2: 'never shows an unread object as equal' | - |
| [E12-04](../../report-fable.md#e12-04) | Medium | package-only | WP7.37 (009:P4.6 kept) 'for apply, destroy and diff'; WP7.2 'Its exit statuses change once, in P4.6'; OD47; report 19499 passing mention | addition to WP7.37 |
| [E12-06](../../report-fable.md#e12-06) | Low | package-only | WP7.2 (009:P3.12), WP7.37 (009:P4.6) | addition to WP7.2 |
| [E12-07](../../report-fable.md#e12-07) | Low | package-only | WP7.2 (009:P3.12) | addition to WP7.2 |
| [E12-08](../../report-fable.md#e12-08) | Low | package-only | WP7.2 (009:P3.12) | addition to WP7.2 |
| [E13-01](../../report-fable.md#e13-01) | Medium | named-in-010 | K11/B267 record (report line 19821): "Patching status with its own copy of the bound check repeats the drift 009 E13-01 reports. Reading one Capacity keeps status and admission answering the same way"; line 19820: status's next-step deci... | - |
| [E13-02](../../report-fable.md#e13-02) | Medium | package-only | 009:P4.5 amended into WP7.36 and WP4.3 ('typed exits are already in TF-W9'). Its slice W5.5 says 'Contradictions and lost hosts name delete-context' and lists E13-02. WP4.3: 'Every lifecycle stop has typed exits ... accepted-terminal ...... | addition to WP7.36 |
| [E13-03](../../report-fable.md#e13-03) | Medium | in-plan-text | WP7.33 outcome: 'Status probes the context lease without waiting and says "running in another process" or "interrupted"'. | - |
| [E13-05](../../report-fable.md#e13-05) | Medium | package-only | P3.7 kept as WP7.32 ('the screen and the JSON hold the same facts'); P4.5 amended to WP7.36 ('The screen, the receipt, the error text and the JSON give the same next command'). S8-F07 (no per-Machine roll-up) is a different defect. | addition to WP7.32 |
| [E13-06](../../report-fable.md#e13-06) | Low | in-plan-text | WP7.36 outcome: "... leads with a verdict, prints the cause before the next step ...". The 010 report does not name E13-06. | - |
| [E13-07](../../report-fable.md#e13-07) | Low | package-only | WP7.36 (009:P4.5 amended; the fate note moves only typed exits to WP4.3/TF-W9; the package note says 'Narrowed to status, plan and receipt from one decision (OD48)'). 009 W2.10 'treats a completed whole destroy as idle' and W5.5 'Status... | addition to WP7.36 |
| [P1-01](../../report-fable.md#p1-01) | Medium | in-plan-text | WP4.19 (009:P3.2 amended; note cuts only E6-05): 'The contradicting, stale and missing sentences found by the lanes are corrected in place: the settle rule over a trimmed context, ...'. | - |
| [P1-02](../../report-fable.md#p1-02) | Medium | re-found | XPO-F01 (live, narrowed): R1-16 names only the additive apply as an exception, though the restoring apply and the apply after a preparation also register their own plans, and the supported-modes list omits them. TS-P07 and WP4.28 cover i... | - |
| [P1-04](../../report-fable.md#p1-04) | Medium | in-plan-text | WP8.18 'The evidence record carries the operation and a generation; re-proof is one comparison; an interrupted registration is identified by id; then ... the directory-listing proofs and their spec prose are deleted' | - |
| [P1-05](../../report-fable.md#p1-05) | Low | package-only | WP5.10 (009:P2.5) and WP4.21 (009:P3.5), both kept. The fix sits in 009's W2.2 (EvidenceFor reads the derived state) and W4.6 (one table), and neither package text names EvidenceFor or an evidence-projection table. | addition to WP5.10 |
| [P1-06](../../report-fable.md#p1-06) | Low | re-found | XAD-F02 (live, narrowed): the lifecycle-unit sentence names only add-on instances, while the additive-apply section also admits CephSignOn and others. TS-P07 says the state table row and the stop catalog restate the addable kinds as add-... | - |
| [P1-07](../../report-fable.md#p1-07) | Low | package-only | WP4.19 carries 009:P3.2 (slice W4.2 holds P1-07); the note cuts only E6-05. WP4.20 glossary names 'lineage' and 'taken back' but does not state that lineage includes restored staged destroys. XAD-F03, XPO-F01 and R1-F01 are different def... | addition to WP4.19 |
| [P1-09](../../report-fable.md#p1-09) | Low | package-only | WP4.19 carries 009:P3.2 (W4.2 'settle as an exception list'); the fate note cuts only E6-05. No 010 finding or package names the missing settle exceptions. | addition to WP4.19 |
| [P1-10](../../report-fable.md#p1-10) | Low | package-only | 009:P4.4 (W4.9 lists P1-10) kept as WP9.12; its note cuts only the generation counter. WP4.20 glossary (009:P3.4) defines lineage and trimmed but not settle, finalization, claim, pristine, projection or custody. B1564 (a) names an 'owed... | addition to WP9.12 |
| [P2-04](../../report-fable.md#p2-04) | Low | package-only | 009:P3.5 -> WP4.21 (kept; 'one table for unknown outcomes (OD16)') and 009:P5.10 -> WP9.13 (kept). 009 slices W4.6 and W2.14 hold 'LifeAfter reads the recorded abandoned outcome' and 'done plus no-effect without abandoned is rejected as... | addition to WP4.21 |
| [P2-05](../../report-fable.md#p2-05) | Low | package-only | WP4.19 carries P3.2 (W4.2 'link-reader sentences corrected'). P3.3 was absorbed into WP4.17 and P4.9 into WP2.7. XIV-F07 and R2-F03 concern inverse member lists. | addition to WP4.19 |
| [P2-06](../../report-fable.md#p2-06) | Medium | partly-carried | 009:P3.3 was absorbed into WP4.17/TR-W1 M4 ('Delivered by TR-W1 and M4, widened with owner, retirement and exit columns'). Its catalog test checks record types, 'not every type that has json tags'. 009:P4.9 -> WP2.7 has no record-schema... | G2.1 |
| [P2-08](../../report-fable.md#p2-08) | Low | partly-carried | WP8.16 (009:P5.1 kept, the store writer stamp; 009 W1.9 adds the writer build to index.json): "A record written by another build reads as 'another build', not as damage." Its 009 carrier W2.13 went into P4.9, then WP2.7 (capability contr... | G2.4 |
| [P3-01](../../report-fable.md#p3-01) | Low | in-plan-text | WP4.21: 'the unknown-outcome rules are one table' (009 P3.5 kept). WP9.12 carries P4.4 in a narrowed form. S3-F02 is related only. | - |
| [P3-05](../../report-fable.md#p3-05) | Low | dropped | S3-F04 cites 009:P3-05 only as related; it is about a stopped artifact server. OD at line 9313 ('asked as Q31, B106, 009 P3-05') is about the same artifact-server repair. 010 treats 009 P3.14 only as P3-08: line 7891 '(catalog tested onl... | G1.3 |
| [P3-06](../../report-fable.md#p3-06) | Low | package-only | 009 P3.2 is kept as WP4.19 with the same outcome text ('contradicting, stale and missing sentences found by the lanes are corrected in place'). The fate note ('F4; E6-05 rides with TC-W11') cuts nothing. No 010 finding states that the de... | addition to WP4.19 |
| [P3-07](../../report-fable.md#p3-07) | Low | package-only | WP4.19 carries P3.2 (W4.2 'determinism, --until and link-reader sentences corrected'). D02-F03, D12c-F04 and S2-F04 are scheduling trade-offs. | addition to WP4.19 |
| [P3-08](../../report-fable.md#p3-08) | Low | re-found | D08-F04 (live, narrowed) says the catalog lists only rows some tracked example plans, because TestEveryRequirementMatchesTheEdgeCatalog fails on a row no example plans (B1800 and B1767 disclosed), and 'Audit 009 recorded the same weaknes... | - |
| [P3-09](../../report-fable.md#p3-09) | Low | package-only | WP9.18 (P6.5, outcome identical to 009's); 009 W4.13 lists 'Resolves: P3-09' (mechanism moved out of rule text into architecture.md). | addition to WP9.18 |
| [P4-02](../../report-fable.md#p4-02) | Medium | named-in-010 | OD16 (merges 009 O5, whose refs D2-Q7/D4-Q4 are this finding): 'What does paused mean for a keep-going destroy that waits for a proof it deferred?', recommendation 'Define it now; a recorded cause can follow in window B.' WP5.10 and WP4.... | - |
| [P4-03](../../report-fable.md#p4-03) | Low | partly-carried | WP9.12: matrix of standings by commands (009 W2.9: 'destroy --stage over every apply standing'). 009:P4.9 (W4.12, the modifier matrix) is absorbed into WP2.7, whose text is only the contract goldens. The TA design row 7575 amends W4.12 o... | G2.2 |
| [P4-04](../../report-fable.md#p4-04) | Low | package-only | 009 P3.2 is kept as WP4.19 with the same outcome text, and the fate note cuts nothing. R6-F03 and R6-F04 are about other content on the staged-destroy page. No 010 text states the three corrections. | addition to WP4.19 |
| [P4-05](../../report-fable.md#p4-05) | Low | in-plan-text | WP4.20 (009:P3.4, kept, 'widened with the TA M12 split words'): 'Operation, attempt, resolution, invocation, revision, lineage, stage, phase, floor, kept, taken back, trimmed and the kinds of receipt are each defined once'. 009 slice W4.... | - |
| [P4-06](../../report-fable.md#p4-06) | Low | package-only | WP4.19 carries P3.2 (W4.2 'Afterwards and Widening defer to rows 776/777'). XCU-F03 and R14-F04 concern other pages' omissions of the staged destroy. | addition to WP4.19 |
| [P4-07](../../report-fable.md#p4-07) | Medium | partly-carried | R6-F05 cites 009:P4-07 for the missing per-capability table. 009:P4.9 is absorbed into WP2.7 (goldens plus the 'Capability contract' section). M2's 'Seeds' and 'Exits from a refused change', M3's 'Kept and released hosts' paragraph, and... | G2.2 |
| [P5-01](../../report-fable.md#p5-01) | Medium | re-found | R8-F01 (confirmed, tracked 009:P5-01): 'Machine power need is decided by four separate rules, and no step declares which power state it needs'. S6-F01: 'an additive apply requires every managed Machine of the lineage powered off, so addi... | - |
| [P5-02](../../report-fable.md#p5-02) | Medium | re-found | C02-F01 (tracked 009:P5-02, E9-05, E6-04): an unreadable or replaced bare-metal BMC blocks every fresh destroy, and purge is the only exit. S4-F04 covers the stretch-site case. TF-Q1 (od35) reopens Q92, and its recommended Machine-locus... | - |
| [P5-03](../../report-fable.md#p5-03) | Medium | in-plan-text | WP7.33: 'the handoff is not ready after a preparation-only apply'. R7-F05 cites it as related. | - |
| [P5-04](../../report-fable.md#p5-04) | Low | in-plan-text | WP4.22 outcome: 'Each safety rule is a row with its risk, precondition, proof, stop, exit and test'; note 'Safety catalog and the erase proof chain'. WP8.51: 'the online zaps are safety-catalog rows'. | - |
| [P5-06](../../report-fable.md#p5-06) | Low | partly-carried | WP4.22 (safety catalog rows; 009 W4.11 'the power, quiescence and controller paragraphs'). No 010 text on controllerHost, machine_identity or substrate_baremetal_machine target_proof; R8-F06 is about online Ceph zaps. | Window B via WP8.1 |
| [P5-07](../../report-fable.md#p5-07) | Low | partly-carried | 009 W3.4 (P4.8) deleted updateRules() and respecified the update-policy section as a contract. 010: P4.8 absorbed into WP7.3/WP7.7/WP7.8; WP7.7 note 'updateRules feeds only the read-only diff inspector', gate 'update-policy goldens'; rep... | addition to WP7.3 |
| [P5-08](../../report-fable.md#p5-08) | Low | package-only | 009:P3.4 -> WP4.20 (kept; 'the kinds of receipt are each defined once'). 009 slice W4.8: 'Receipt widened; stop, drift, selection, --stage qualified'. The TA M12 split words do not include the comparison vocabulary. No 010 finding states... | addition to WP4.20 |
| [P6-03](../../report-fable.md#p6-03) | Medium | package-only | WP4.19 carries P3.2 (W4.2 'erase identity split into controller pre-insertion and RAM-worker proofs'). WP9.19 (P6.4) is the guide only. XIV-F03 concerns the update-removal packages text, and XSC-F01 a WWN hint of another claim. | addition to WP4.19 |
| [P6-04](../../report-fable.md#p6-04) | Low | in-plan-text | WP4.22 outcome: 'the chain from a declared disk to an erased device is a numbered list; ... every stop names a supported exit'; note 'Safety catalog and the erase proof chain.' P6.4 kept as WP9.19. | - |
| [P6-06](../../report-fable.md#p6-06) | Low | package-only | Registry-login half: B1735, carried as WP8.28 ('After a rebind, every Ceph phase that can cause a native pull rewrites the retained login'). Preview half: 009:P6.1 is kept 'Unchanged' (line 9818) as WP9.16, and its slice W5.10 says 'plan... | addition to WP9.16 |
| [P6-07](../../report-fable.md#p6-07) | Medium | re-found | MX-F09: 'Install admission accepts bond option values like xmit_hash_policy=layer3+4 that the erase image refuses, so the refusal comes only at destroy (B1545)'. Report line 7579: '009 P6-07 ... \| absorb \| Delivered by TA-W1 through th... | - |
| [P6-08](../../report-fable.md#p6-08) | Low | re-found | C07-F05 (tracked 009:P6-08) states the 896 GiB bound and that the template's 3.84 TB OSDs can only be metadata-cleared. Row 8556: 'keep \| Stays a parked policy. The Remains view now names the residue cleared, not sanitized.' Report 8690... | - |
| [P6-09](../../report-fable.md#p6-09) | Low | named-in-010 | B1791 record (report 18647-18648): option 2 'Leaves: The exit is still a manual root step (009 P6-09 trade-off)'; recommended: 'Risk: an operator who hits real corruption needs root once. That matches the existing drift exit.' Plan: WP8.52. | - |
| [P6-10](../../report-fable.md#p6-10) | Low | package-only | WP9.18 (prior 009:P6.5), outcome identical to 009 P6.5: 'Each section of the lifecycle contract ends with the tests that hold it ... with a rule census before and after'; note 'Held-by lines in TA M12 form (OD77)'. TA M12 (report line 74... | addition to WP9.18 |
| [P7-01](../../report-fable.md#p7-01) | Medium | named-in-010 | B325 record (report 19885-19899): option 2 'Scope verification (009 P7-01)', recommended Damage design with exits by class; WP7.22 (absorbs 009:P3.13), OD44, WP8.15 purge by directory | - |
| [P7-02](../../report-fable.md#p7-02) | Medium | in-plan-text | WP4.17 outcome: 'No remedy names a backup or a delete that frees nothing'; gate: 'A stops test finds no remedy naming a backup restore or a hand removal'; TR design 'It replaces: ... The restore from a matching backup remedies' (report l... | - |
| [P7-03](../../report-fable.md#p7-03) | Medium | partly-carried | WP4.19 carries P3.2 (009 slice W3.2: 'contexts.md: selection fields, receipt row with exported SelectionReceiptVersion, selection-history/ path, commit order stated once'). P3.3 was absorbed into WP4.17 / M4 (10050-10054): 'A catalog tes... | G2.1 |
| [P7-05](../../report-fable.md#p7-05) | Medium | in-plan-text | B325 record (Appendix C, K12) is carried by WP7.22. It says 'three damage classes have only an unsupported exit' and gives 'Exits by class, in a table in specs/contexts.md ... A replaced directory or an unsafe entry: ...'; its independen... | - |
| [P7-06](../../report-fable.md#p7-06) | Low | package-only | 009 P3.4 is kept as WP4.20 with the same outcome text plus the TA M12 split words. Lines 7171 and 7187 list those words (prepared record, host readiness, preparation plan, reach, influence, claim, shared identity, containment, taken back... | addition to WP4.20 |
| [P7-07](../../report-fable.md#p7-07) | Low | partly-carried | WP8.19 / TE-W8 Content-addressed revisions (absorbs 009:P5.5; B598 record at 21442-21448): 'The revision identity is digestOf. Re-imported applied bytes select the verified retained revision and settle.' P3.14 itself was replaced by WP8.... | Window B via WP8.19 |
| [P7-08](../../report-fable.md#p7-08) | Low | package-only | WP4.19 carries P3.2 (W4.2 'contexts.md:22 incarnation'). The report mentions it once, at 19993 in B1341 ('009 P7-08 notes the incarnation concept'), as a passing reference in an inode-reuse record. | addition to WP4.19 |
| [P7-09](../../report-fable.md#p7-09) | Low | partly-carried | Section 8 TA table: 'W4.13 / P6.5 (Held-by lines) \| keep \| M12 uses the same form'. 009 slice W4.13 includes 'contexts.md ordered as identity, schema, locks, damage exits'. 009:P6.5 -> WP9.18 (OD77: table rows plus Held-by lines). 009:... | G2.1 |
| [P8-01](../../report-fable.md#p8-01) | Low | in-plan-text | WP7.37 (009:P4.6 kept): "Exit statuses from one function ... The spec states, per state, the receipt, the exit status and the next step in one table." C20-F01 is a different defect. | - |
| [P8-03](../../report-fable.md#p8-03) | Medium | package-only | 009:P4.5 -> WP7.36 (amended, narrowed to 'status, plan and receipt from one decision (OD48)'; typed exits moved to WP4.3/TF-W9); 009:P3.2 -> WP4.19 (amended only to send E6-05 to WP7.10). 009 slices W5.5 ('Status cases for trimmed contex... | addition to WP7.36 |
| [P8-05](../../report-fable.md#p8-05) | Low | partly-carried | 009:P3.7 -> WP7.32 (kept): 'results carry a kind; `context` has one shape; the screen and the JSON hold the same facts'. 009:P3.3 (W4.7) was absorbed into WP4.17 with no result schema. No 010 text mentions a JSON Schema for results, vari... | addition to WP7.32 |
| [P8-06](../../report-fable.md#p8-06) | Low | in-plan-text | WP7.36 outcome: "The screen, the receipt, the error text and the JSON give the same next command." OD48: "Receipt, status and result agree". | - |
| [P8-07](../../report-fable.md#p8-07) | Low | in-plan-text | WP9.17 (009:P6.2 kept): "help is a short synopsis, a table of flags and their relations, and examples". S4-F02 is unrelated. R6-F01 is about keep-going semantics, not the help's combination rules. | - |
| [P8-08](../../report-fable.md#p8-08) | Low | package-only | 009:P3.4 -> WP4.20 and 009:P3.7 -> WP7.32 (both kept unchanged). 009 slice W4.8 qualifies 'stop', and W5.4 lists 'power wording'. C15-F02 and R8-F01 mention stopsAfterOnline and 'Stop first' for other defects. | addition to WP4.20 |
| [P8-09](../../report-fable.md#p8-09) | Low | package-only | WP7.37 (009:P4.6 kept, note 'Exit statuses (OD47)'). 009 W5.7 inside P4.6 says "context.busy split by phase". No 010 finding or text mentions context.busy. K05-F02 covers per-code certainty of Ceph prerequisite refusals, a different stop... | addition to WP7.37 |
| [P8-10](../../report-fable.md#p8-10) | Low | package-only | P3.7 kept as WP7.32 (fate note 'F7.'); no 010 text on diagnostics.Compare, severity/remediation sort keys or stopOf. | addition to WP7.32 |
| [P9A-01](../../report-fable.md#p9a-01) | Medium | package-only | WP5.10 (009:P2.5: 'computed ... by four fixed rules') and WP4.21 (009:P3.5), both kept. The precedence fix is in 009's W2.2 ('paused only when clean') and W4.5 ('no operation reads paused while a block runs'). The report cites P9A-01 onl... | addition to WP5.10 |
| [P9A-03](../../report-fable.md#p9a-03) | Medium | named-in-010 | B1564 record (report 20972): 'classify is still described as the state machine's one transition rule ... staged, restoring and finalization decisions run outside it (009 P9A-03 and E7-02 confirm decision.go:198)'; Recommended (b): a firs... | - |
| [P9A-04](../../report-fable.md#p9a-04) | Medium | in-plan-text | WP5.10: 'The operation state is computed from the step records by four fixed rules; the stored field stays as the finished and paused facts.' OD27 (O4): 'Computed now; store only finished and paused.' | - |
| [P9A-05](../../report-fable.md#p9a-05) | Low | package-only | WP5.10 (009:P2.5, kept). The fix 'running ranks as unproved' is in 009's W2.2 outcome, not in the package text. No 010 finding or text mentions standingOf or continue-apply. | addition to WP5.10 |
| [P9A-07](../../report-fable.md#p9a-07) | Low | in-plan-text | B1564 record Recommended (report 20976): '(d) The block transition table as Go data, including the could-not-start rows.' WP1.21: 'Each item is done as its record in Appendix C recommends' (items B1564; 'B1564 is delivered in slices with... | - |
| [P9A-08](../../report-fable.md#p9a-08) | Low | in-plan-text | WP9.12 (009:P4.4 kept) outcome: "The spec owns one matrix of standings by commands, over a closed list of states that the production code declares, with rule identifiers; tests check it against the table in both directions and run the mo... | - |
| [P9B-01](../../report-fable.md#p9b-01) | Medium | in-plan-text | WP9.11 (one first-match table over standing, event and guard facts); WP9.12 ('one matrix of standings by commands, over a closed list of states ... with rule identifiers; tests check it against the table in both directions'). The only id... | - |
| [P9B-04](../../report-fable.md#p9b-04) | Medium | re-found | Four findings restate it, citing 009:P9B-04. C09-F05: 'a dead provided host blocks destroy through firewall and Ceph host blocks (already 009:P9B-04)'. R9-F02, C05-F02 and S6-F02 state the same dead end. TF-Q1 (od35) reopens Q92. WP6.8 c... | - |
| [P9B-05](../../report-fable.md#p9b-05) | Low | package-only | 009:P3.2 -> WP4.19 (fate amended; note only moves E6-05 to TC-W11). 009 slice W2.6 holds 'trimmed() requires no pending block (one-line code change with a lost-record test)'. B581 (lost block record reads pending, WP5.2) and TE-W6/B1869... | addition to WP4.19 |
| [P9B-06](../../report-fable.md#p9b-06) | Low | package-only | WP9.12 (009:P4.4 kept, W2.9 'destroy --stage same/wider/narrower/covered, relaxation added/differs' columns). No 010 finding or text names the gap in how the trimmed-row oracle samples. XUS-F04 and R10-F03 are other defects. | addition to WP9.12 |
| [P10-01](../../report-fable.md#p10-01) | Medium | in-plan-text | WP9.18: 'with a rule census before and after; then the page is split along its headings if the owner reopens B965'; OD78 'Split the 3,862-line lifecycle page?' (merges 009 O31); OD77 rule identifiers (merges O30). | - |
| [P10-02](../../report-fable.md#p10-02) | Low | in-plan-text | WP4.20: 'Operation, attempt, resolution, invocation, revision, lineage, stage, phase, floor, kept, taken back, trimmed and the kinds of receipt are each defined once, with the word the operator sees.' WP2.7 absorbs 009 P4.9's removal terms. | - |
| [P10-05](../../report-fable.md#p10-05) | Medium | partly-carried | WP1.17 (kept 009:P1.2 with no cut). 009 slice W4.4 in P1.2: the ledger row in the bounds table, and stops.md operations.retention-full names the ledger cause. WP4.17 bounds gate. WP9.13 and WP7.34 change what history shows. | G2.1 |
| [P10-07](../../report-fable.md#p10-07) | Low | package-only | WP4.19 carries 009:P3.2 (W4.2 'link-reader sentences corrected'). The candidates (R8-F02, K10-F01/F02, C02-F01/F05, C04-F03) concern power and abandonment, not this sentence. | addition to WP4.19 |
| [P11-01](../../report-fable.md#p11-01) | Medium | in-plan-text | D04-F05 cites it only as adjacent. WP2.13 (009:P2.2 kept): 'Tests assert the stop a spec sentence names, not "any refusal before an effect"; the count of lifecycle stops named by no test only goes down.' | - |
| [P11-02](../../report-fable.md#p11-02) | Medium | in-plan-text | WP2.13: "Tests assert the stop a spec sentence names ...; the count of lifecycle stops named by no test only goes down." | - |
| [P11-03](../../report-fable.md#p11-03) | Medium | in-plan-text | WP9.11: 'the states are a closed list the production code owns'; WP9.12: 'one matrix of standings by commands, over a closed list of states that the production code declares ... tests check it against the table in both directions'; B1564... | - |
| [P11-04](../../report-fable.md#p11-04) | Low | package-only | WP2.13 carries 009:P2.2 (kept); slice W7.4 "complete the partial citations" and W4.3 "P11-04 missing cases" are not restated in 010 text. | addition to WP2.13 |
| [P11-05](../../report-fable.md#p11-05) | Low | package-only | WP2.13 carries 009:P2.2 (kept); slice W7.4 "anchor the step-life condition grammar" is not restated in 010; no 010 finding names effectIs or lifeStates. | addition to WP2.13 |
| [P11-07](../../report-fable.md#p11-07) | Medium | package-only | WP9.18 (P6.5) note 'Held-by lines in TA M12 form (OD77)'; OD77 options 'Table rows plus Held by lines' (recommended) / 'Every prose rule' (weeks), the same as 009 O30 (a)/(b), where 009 also recommended (a). | addition to WP9.18 |
| [P12-01](../../report-fable.md#p12-01) | Medium | partly-carried | OD13 (merges 009 O8, closes Q130): ownershipId. Section 8 identity row (line 7158): 'Three identities with three questions: ownershipId ... creation witness ... directory birth'. TA M12 puts them in the glossary, and TR M1 says 'The dire... | G2.3 |
| [P12-02](../../report-fable.md#p12-02) | Medium | partly-carried | WP4.18 (009:P3.1, amended; note 'take-back is the supported change route (OD83)'); OD83; report 8860 'Field updates stay spec only'; WP7.2 carries the typed field delta (R1-like step); no 010 text names X800-X806 as authorized or opens i... | G2.3 |
| [P12-04](../../report-fable.md#p12-04) | Low | package-only | WP4.18 outcome 'the review queue of pending clauses is cut into batches the owner can answer'; OD14 (62 pending decisions, review in batches) | addition to WP4.18 |
| [P12-05](../../report-fable.md#p12-05) | Medium | partly-carried | WP4.18 (009 P3.1 amended): 'the deferred pages hold only what is not delivered'. 010 otherwise keeps and extends the page: design lines 8786/8791 make 'specs/deferred/staged-destroy.md Capabilities table generated' and add 'per-component... | G2.3 |
| [P12-07](../../report-fable.md#p12-07) | Low | in-plan-text | WP4.19 (009:P3.2): 'the list of modes as one table of apply scenarios, the extension rules for a new scenario' | - |
| [P12-08](../../report-fable.md#p12-08) | Low | package-only | WP4.18 (009:P3.1); Appendix C B1566 record (report 20916 'Answer D276 clause 5 with D283'); B1564 record (20967); B569 record (20923) | addition to WP4.18 |
| [P12-09](../../report-fable.md#p12-09) | Low | partly-carried | OD13 (merges 009 O8 and Q130): option A 'old stores and marks are refused with a named way out (window B)'; WP4.18 'Decisions: O7, O8, O9' | G2.3 |
| [S1-01](../../report-fable.md#s1-01) | High | named-in-010 | B258 record (line 19804): 'The cluster design, Part 3 (= 009 P5.6, widened) ... resets apply-invocations.json into the summary', with disposition '009 P5.6 already plans it, and the template's 88-block plan reaches the bound in about a d... | Window B via WP8.21 |
| [S1-02](../../report-fable.md#s1-02) | Low | in-plan-text | WP8.16 title '... and a store writer stamp'; outcome 'A record written by another build reads as "another build", not as damage.' | - |
| [S1-03](../../report-fable.md#s1-03) | Low | in-plan-text | WP8.17 'The bytes of an operation record never change after registration; state, pause cause and bindings live in a status record beside it'; B1564 review 'Make the operation-state writer a field-scoped store API ... admin_credentials.go... | - |
| [S1-06](../../report-fable.md#s1-06) | Low | in-plan-text | WP5.13: "unmeasured costs of publication and lineage walks are measured before any change". | - |
| [S1-07](../../report-fable.md#s1-07) | Low | dropped | None. 009 slice W1.2 ('Code: exported version constants') sat in 009:P3.3, which was absorbed into WP4.17/M4. M4 gives each record its owner, bound, retirement and exits, not a version constant. No 010 finding or report text names Operat... | G2.1 |
| [S2-01](../../report-fable.md#s2-01) | High | partly-carried | No live 010 finding states the 256-receipt stranding. S2-F04 cites 009:S2-01 only for the ledger; S2-F04 is about the scheduler. WP1.16 (kept P1.1) outcome: 'A continuation is never refused by the apply ledger'. Its note narrows it: 'a c... | G1.6; Window B via WP8.21 |
| [S2-02](../../report-fable.md#s2-02) | Medium | in-plan-text | WP8.16 'Every admitted apply, preparation, destroy and day-2 command leaves an admitted event and a terminal event with verb, actor, build, scope, kinds of authorization and confirmation mode'; WP9.13 'status --history shows every admitt... | - |
| [S2-03](../../report-fable.md#s2-03) | Low | in-plan-text | WP1.17 (009:P1.2): 'The ledger bound and its exit are in the spec and the bounds table; status stops offering an apply the bound will refuse; no remedy at a bound names an exit that frees nothing'. WP4.17: 'No remedy names a backup or a... | - |
| [S2-04](../../report-fable.md#s2-04) | Medium | in-plan-text | WP7.34 (keeps 009:P3.9): "History shows how operations link, the stage floor, the build of each attempt and its failure code"; WP9.13 (009:P5.10) "with its links, build, failure code". | - |
| [S2-05](../../report-fable.md#s2-05) | Medium | in-plan-text | WP8.16 'A context journal for every verb ... Every admitted apply, preparation, destroy and day-2 command leaves an admitted event and a terminal event ... one file per event in a rolling window outside the operation budget' | - |
| [S2-06](../../report-fable.md#s2-06) | Low | partly-carried | WP7.34: "with filters by operation and by failure"; WP9.13 'shows every admitted command ... reads the journal'. K27-F01 (wiring of dry-run checks) is a different defect. | addition to WP7.34 |
| [S2-08](../../report-fable.md#s2-08) | Low | package-only | WP8.16 (kept from 009:P5.1, 'Window B (F8)'); 009 slice W1.9 'An open event followed by a later admission reads as interrupted' | addition to WP8.16 |
| [S3-01](../../report-fable.md#s3-01) | Medium | re-found | S5-F06 (Medium, narrowed): 're-importing the applied bytes after a trial update still refuses apply until a whole destroy (B598, 009:S3-01)', at decision.go:388. The B598 record (report line 21445) recommends content-addressed revisions.... | - |
| [S3-02](../../report-fable.md#s3-02) | Medium | named-in-010 | B598 record, line 21446: settling on an equal digest 'does not cover the moved-checkout case that 009 S3-02 found'. Line 15963, the verifier: the design 'must also cover ... the path-move case (009:S3-02)'. WP8.19 gate: 'the same bytes f... | - |
| [S3-03](../../report-fable.md#s3-03) | Low | dropped | WP8.21 (absorbs P5.6, 'Merged') covers only operations, logs and holdings. Line 10134: 'The summary keeps lingering holdings and the logs it names'. The WP8.19 gates dropped W3.6's 'a failed-commit revision is removed'. No 010 text has d... | Window B via WP8.21 |
| [S3-04](../../report-fable.md#s3-04) | Low | dropped | WP8.21 and TR-W13 cover only operation compaction. The only 'rolling window' in 010 is WP8.16's journal, which is outside the operation budget and is not the selection receipts. No 010 hit for selection-base or the selection capacity ref... | G1.6; Window B via WP8.21 |
| [S3-07](../../report-fable.md#s3-07) | Low | in-plan-text | WP4.20 (009:P3.4, kept): 'Operation, attempt, resolution, invocation, revision, lineage, ... are each defined once, with the word the operator sees.' 009 slice W3.2 (P3.2 -> WP4.19) also adds 'Glossary: input revision roles'. R2-F01 is a... | - |
| [S4-02](../../report-fable.md#s4-02) | Low | dropped | TE amendment row: '009 W3.14 (in-place update model as spec only) \| replace \| ... M5 is built behind TE-Q5. Field updates stay spec only.' TE M5 (update member for held Secrets) and WP7.7/WP8.62 do not touch Holding Origin/Current/Gene... | addition to WP7.3 |
| [S4-03](../../report-fable.md#s4-03) | Low | in-plan-text | WP7.48 (009:P2.6, kept): 'a typed link that differs from the previously published operation cannot be registered'. | - |
| [S4-04](../../report-fable.md#s4-04) | Medium | in-plan-text | WP7.48: 'One bounded walk with one stop code serves lineage, removal admission, replacement chains and history'; the note puts TR-W3's RemovalRoom onto the walker. | - |
| [S4-05](../../report-fable.md#s4-05) | Medium | in-plan-text | WP4.19 outcome: 'The contradicting, stale and missing sentences ... are corrected in place: ... removal over a lineage ...'. 009 slices W4.2 and W2.6 (kept with P3.2) add 'replaces widened' / 'replaces definition'. 010's C13-F02 (confirm... | - |
| [S4-06](../../report-fable.md#s4-06) | Low | package-only | WP9.12 outcome ends "the crash classes are data with a small reference model". That is 009 W7.14's 'test-only reference model of fold and ownership rules with seeded sequences', and S4-06 is listed under W7.14. The WP9.12 note forbids on... | addition to WP9.12 |
| [S4-07](../../report-fable.md#s4-07) | Low | in-plan-text | WP5.13: "unmeasured costs of publication and lineage walks are measured before any change". | - |
| [S4-08](../../report-fable.md#s4-08) | Low | dropped | P3.14 replaced by WP8.34. There are no report or f010 hits for restoredMember, and no hits for residue across a restoring apply. Line 8898 covers residue after a cluster-scoped release, a different case. R3-F01, K05-F01 and C13-F06 are a... | Window B via WP8.1 |
| [S5-03](../../report-fable.md#s5-03) | Low | partly-carried | WP1.17 ('The ledger bound and its exit are in the spec and the bounds table'; 'no remedy at a bound names an exit that frees nothing'); WP4.17 (bounds table with owner and retirement; gate TestDocumentedBoundsMatchCode) | G1.6 |
| [S6-01](../../report-fable.md#s6-01) | Medium | in-plan-text | WP8.18 'Mutation evidence names its operation ... carries the operation and a generation; re-proof is one comparison ... the directory-listing proofs and their spec prose are deleted' | - |
| [S6-02](../../report-fable.md#s6-02) | Medium | in-plan-text | WP7.33: "`context update` and `context delete` refuse with the real reason" and "names an owed finalization"; 009:P4.7 absorbed into WP4.7/WP4.3 (typed exits, remedies); B1563 record: 'Turn the last context.state site into a stop'. | - |
| [S6-03](../../report-fable.md#s6-03) | Low | dropped | None. 009 slice W1.2 ('the three roles of evidence', evidence schema table) was cut when 009:P3.3 became WP4.17's record-kind catalog. WP8.18 (009:P5.4) makes the evidence record carry its operation but states no roles or states table. C... | G2.1 |
| [S6-04](../../report-fable.md#s6-04) | Low | partly-carried | B267 record, part 2: 'In protect(), when tx.Evidence() reads pristine or resting, call reclaim ... before store.ClaimAdding'. It is planned in WP5.15, whose outcome says 'protect() reclaims before it claims'. WP5.15 also gives removal ro... | Window B via WP8.21 |
| [S6-05](../../report-fable.md#s6-05) | Low | package-only | WP8.18 (kept from 009:P5.4), which merges 009 slice W1.11 ('{version, state (six values), operation, generation} ... A guard table test covers the six states') | addition to WP8.18 |
| [S6-06](../../report-fable.md#s6-06) | Low | package-only | WP8.18 (kept from 009:P5.4, note 'Window B (F8).') has the same text as P5.4: 'The evidence record carries the operation and a generation; re-proof is one comparison'. 009 W1.11, which P5.4 merges, resolved S6-06 ('read canonical-only ..... | addition to WP8.18 |
| [S7-01](../../report-fable.md#s7-01) | Medium | package-only | WP9.13 (kept from 009:P5.10, note 'F9') keeps P5.10's outcome word for word. P5.10 merges W5.12, whose changes include a 'rule-neutral selection summary'. WP8.19 dropped P5.5's 'receipts carry rule identifiers and counts' (W3.6). No 010... | addition to WP9.13 |
| [S7-02](../../report-fable.md#s7-02) | Low | partly-carried | WP7.7: "Each field has an identity, attribute or inert class in the schema"; M7 design (lines 8809-8810): "the update-policy inspector reads the schema" ... "It replaces: updateRules() in internal/reconciliation/lifecycle/update_policy.g... | addition to WP7.3 |
| [S7-03](../../report-fable.md#s7-03) | Medium | in-plan-text | WP7.2 (009 P3.12 amended): 'One walker answers "what changed" for the additive admission, the policy inspector, the refusals and the selection summary, and names list members by key.' C18-F02 ('partly 009:S7-03') and C20-F05 cite it only... | - |
| [S7-04](../../report-fable.md#s7-04) | Low | in-plan-text | WP7.2: '...the policy inspector... and names list members by key.' | - |
| [S7-05](../../report-fable.md#s7-05) | Medium | named-in-010 | Section 12.5 S5-F06 verifier: 'The more coherent design is 009:S7-05's accepted desired revision, or revisions keyed by content'; listed as related in S5-F06 and S5-F01; TE table absorbs 009 W3.13 into WP7.7 behind TE-Q4. | - |
| [S7-06](../../report-fable.md#s7-06) | Low | package-only | WP4.18 'Decisions: O7, O8, O9'; OD13 question '...and must the first accepted edit wait for it?', recommendation 'inert edits do not wait' | addition to WP4.18 |
| [S7-07](../../report-fable.md#s7-07) | Low | partly-carried | WP8.3/WP8.7 (TD-W12, absorbs P5.7, widened). The section 8 table, line 8592, covers a context purged with --allow-orphans and created again: leftover marks refuse as foreign, and the exit is 'Remove the named leftovers by hand, or use an... | addition to WP8.3 |
| [S7-09](../../report-fable.md#s7-09) | Low | package-only | WP7.2 (009:P3.12); WP7.3 'An inert-only edit refuses with revert the edit' (apply path, different) | addition to WP7.2 |
| [S7-10](../../report-fable.md#s7-10) | Low | dropped | The 010 report, packages and findings have no hit for scalar_replacement, 'inline plain', byte-level proof or source-change-unproved. 009 W3.4 (deleting scalar_replacement.go, inertness by plan-digest equality) went into WP7.7, whose tex... | addition to WP7.3 |
| [U1-01](../../report-fable.md#u1-01) | Low | in-plan-text | WP5.22: 'A plain `destroy` over an unfinished staged destroy continues it; taking back more needs an explicit lower floor, shown as "widens".'; OD31 | - |
| [U1-02](../../report-fable.md#u1-02) | Medium | in-plan-text | WP9.16: '`--authorize` is replaced by typed flags for erase, abandonment, a removed registration and a credential rebind'. WP5.22 (009 P3.11): 'help lists every token'. R9-F03 is a different defect. | - |
| [U1-04](../../report-fable.md#u1-04) | Low | partly-carried | XUS-F01 and XUS-F02 (Low, narrowed): the stale sentence at specs/cli.md:737 that bans partial selectors the catalog defines. 009:P3.2 -> WP4.19 and 009:P3.11 -> WP5.21/WP5.22 are kept. Nothing in 010 names unavailableSelection, classify.... | G2.4 |
| [U1-05](../../report-fable.md#u1-05) | Low | in-plan-text | WP9.17 (kept from P6.2): 'Every preview is `--dry-run`; ... the renames land at once, without aliases.' (OD76/O29). | - |
| [U1-06](../../report-fable.md#u1-06) | Low | in-plan-text | WP9.17: 'help is a short synopsis, a table of flags and their relations, and examples'. S4-F02 is about staged-destroy policy, a different defect. | - |
| [U1-07](../../report-fable.md#u1-07) | Low | package-only | WP9.17, kept from P6.2: 'History becomes a command of its own' and 'the renames land at once'. P6.2's slice W5.11 includes 'logs --tools removed'. The 010 hits for update-policy concern field-update inspection, not the name collision. | addition to WP9.17 |
| [U1-09](../../report-fable.md#u1-09) | Low | in-plan-text | WP9.17: 'help is a short synopsis, a table of flags and their relations, and examples'. K27-F01 is about dry-run wiring. | - |
| [U2-01](../../report-fable.md#u2-01) | Low | package-only | P3.7 kept as WP7.32; W5.4 'lifecycleOutcomes renders BlockResult.Failure/Unresolved as a why line; headline names step N of M'. WP7.32's 'real state of every step' is U3-01, not this. | addition to WP7.32 |
| [U2-02](../../report-fable.md#u2-02) | Medium | partly-carried | D03-F06 cites it only as related. WP5.9's note: 'Narrowed to status and result rendering goldens; plan goldens are TG-W7'. Its outcome: 'apply, destroy and status goldens come from journeys driven through the engine, with new ones for a... | addition to WP5.9 |
| [U2-03](../../report-fable.md#u2-03) | Medium | in-plan-text | OD48 (merges O18), referenced by WP7.36 'Decisions: O18': 'After a stop the operator asked for, what does Next say?' Options are 'The plain continuation, with what remains' (receipt, status and result agree) and 'The preview' (spec chang... | - |
| [U2-06](../../report-fable.md#u2-06) | Medium | package-only | P3.7 kept as WP7.32; grep of the 010 report for heartbeat/last update finds nothing. | addition to WP7.32 |
| [U2-07](../../report-fable.md#u2-07) | Medium | named-in-010 | S3-F05's verifier notes that the first Ctrl-C prints nothing (009:U2-07) and says to decide it with 009:U2-07 (line 16770-16771). OD at line 9325 decides on one-stage cancel now and a drain later ('Audit 009 asked this as 009 U2-07, E10-... | - |
| [U2-08](../../report-fable.md#u2-08) | Low | package-only | P3.7 kept as WP7.32; no 010 text on the outcome suffix, plan markers or running headline mapping. | addition to WP7.32 |
| [U3-01](../../report-fable.md#u3-01) | Medium | in-plan-text | WP7.32: 'The executed apply and destroy JSON reports the real state of every step'. Line 8019 names 009 U3-01 only for the keep-going policy question. D02-F03 is related only. | - |
| [U3-02](../../report-fable.md#u3-02) | Low | in-plan-text | WP7.37 outcome: "A script can tell 'refused, nothing changed' from 'something may have changed' by the exit status alone, for apply, destroy and diff."; OD47 recommends 'Split'. | - |
| [U3-03](../../report-fable.md#u3-03) | Medium | in-plan-text | WP7.32 outcome: 'results carry a kind; `context` has one shape'. Also WP7.34 (P3.9) and WP7.3/WP7.2 (P3.12). | - |
| [U3-04](../../report-fable.md#u3-04) | Low | named-in-010 | Appendix C B1227 'A JSON apply or destroy can stream its progress events' (keep parked; recorded solution replaced by a JSON-lines follow of bootwright logs); K30 row 'B1226 and B1227 stay parked'; backlog table 'not in the plan (keep pa... | - |
| [U3-05](../../report-fable.md#u3-05) | Low | package-only | P3.7 kept as WP7.32; W5.4 'newEnvelope with one constant holding v1alpha1'; grep of the 010 report for schemaVersion/newEnvelope finds nothing. | addition to WP7.32 |
| [U3-06](../../report-fable.md#u3-06) | Low | package-only | P3.7 kept as WP7.32 (W5.4 'naming table added'); WP7.36 'same next command' touches only part (a). | addition to WP7.32 |
| [U3-08](../../report-fable.md#u3-08) | Low | package-only | P3.7 kept as WP7.32; W5.4 'escaping in history and update-policy presenters'; no escapeDisplay text in 010. | addition to WP7.32 |
| [U4-06](../../report-fable.md#u4-06) | Medium | in-plan-text | WP7.36 outcome: "Status ... leads with a verdict, prints the cause before the next step". No 010 text names the headline, the explain --code hint or U4-06. | - |
| [U4-07](../../report-fable.md#u4-07) | Low | package-only | P3.7 kept as WP7.32 (W5.4 'step numbers in human text with a lint against block ids', 'logs --block becomes --step'). Only change at the cited golden is the --parallelism default 8 to 16. R7-F05 is the handoff lineage predicate. | addition to WP7.32 |
| [U5-01](../../report-fable.md#u5-01) | Medium | in-plan-text | WP9.19 outcome: 'Concepts, a quick start, how-to pages, generated references and troubleshooting by stop and by state'. | - |
| [U5-02](../../report-fable.md#u5-02) | Medium | package-only | WP1.17 (kept 009:P1.2 with no cut). P1.2's slice W7.1 says 'rewrite docs/operator-guide.md build-change section to link state-reconciliation.md#dependency-safety-during-recovery'. WP9.19 (kept 009:P6.4, the guide rewrite). | addition to WP1.17 |
| [U5-03](../../report-fable.md#u5-03) | Low | package-only | WP9.19 (009:P6.4 kept, note 'The guide, last'): 'checks keep the commands it shows true'. | addition to WP9.19 |
| [U5-06](../../report-fable.md#u5-06) | Low | package-only | WP9.19 (P6.4 kept). S3-F05 is about the first Ctrl-C killing running effects, not about the guide's second-signal claim. | addition to WP9.19 |
| [U5-07](../../report-fable.md#u5-07) | Medium | package-only | WP9.19 (P6.4 kept). | addition to WP9.19 |
| [U5-08](../../report-fable.md#u5-08) | Low | package-only | WP9.19 (P6.4 kept). | addition to WP9.19 |
| [U6-01](../../report-fable.md#u6-01) | Low | disposition-only | No 010 report line names U6-01. The only LogFault hits (B1564, lines 18446 and 20979) are about the field-scoped operation-state writer, not the log fault boundary. Candidates K04-F02, C13-F04, D12d-F05, XFS-F01, XFS-F03 and S3-F04 are a... | G1.4 |
| [U6-02](../../report-fable.md#u6-02) | Low | package-only | WP9.13 (kept from 009:P5.10, 'F9'), which merges 009 slice W5.12 ('Opening log record names invocation and build ... points at each call's log'); TR-W6/WP7.23 covers remedy logs commands only | addition to WP9.13 |
| [U6-03](../../report-fable.md#u6-03) | Low | named-in-010 | Format-verdict row 10969 for 009:P3.15: 'U6-03 (a degraded reader) ... write no new shape' and 'U6-03 (degraded reader) ... keep the marker shape unchanged'. WP7.35 (P3.15 kept), outcome: '`logs` reads a log whose records do not decode'. | - |
| [U6-04](../../report-fable.md#u6-04) | Medium | named-in-010 | B1424 record (report 21951-21964): 'Disposition: do. A confirmed defect (009 U6-04)'; independent review re-confirms invocation.go:287-288 and show.go:76; recommends typed OutputRef plus `--resolution M`; plan WP7.23 'Every remedy that n... | - |
| [U6-05](../../report-fable.md#u6-05) | Low | named-in-010 | Row 10969: 'U6-05 (a truncation marker written at the first drop) write no new shape'. WP7.35 note: "U6-05's marker written at the first drop keep the marker shape"; outcome: 'a truncated log is marked when it is cut, not at close'. | - |
| [U6-06](../../report-fable.md#u6-06) | Low | partly-carried | Row 10969 evaluates U6-06 by name and keeps it only in a form that moves no format. WP7.35 note: log lines stamped with RFC3339Nano cut to milliseconds through a log-only clock and validator; 'logview sorts on parsed time'; 'It must add... | addition to WP7.35 |
| [U6-07](../../report-fable.md#u6-07) | Low | disposition-only |  | not packed |
| [U6-09](../../report-fable.md#u6-09) | Low | dropped | P3.14 replaced by WP8.34. There are no hits for 'newest 64', retainedLogBytes, maxOperationLogs or 'logs retired'. WP4.17 (M4) adds owner and retirement columns to counting rows of the bounds table and bans remedies naming a backup or a... | G1.4 |
| [X1-02](../../report-fable.md#x1-02) | Medium | in-plan-text | WP2.11 (carries 009:P2.1, fate amended by WP4.3, WP5.8, WP2.12, WP2.11): "The harness reads the history page at every kill point". No 010 finding, section or refuted candidate cites X1-02 or E2-07. | - |
| [X1-03](../../report-fable.md#x1-03) | Medium | in-plan-text | S3-F05 cites X1-03 only as related. WP2.11 (009:P2.1 kept): 'sweeps cancellation by signal write by write, keeps judging a run after its first failed write'. Its note adds 'the mode that runs the exit status names after each kill point'. | - |
| [X1-04](../../report-fable.md#x1-04) | Medium | in-plan-text | WP2.11: "covers the additive apply, a paused continuation, keep-going, abandonment, erase relaxation and a credential rebind". WP7.3 gate also requires "the kill harness over an additive apply unchanged". | - |
| [X1-05](../../report-fable.md#x1-05) | Low | in-plan-text | WP9.12 (009:P4.4, kept): "the crash classes are data with a small reference model"; WP2.11: "Its kill points are a reviewed list, so a new write without a recovery assertion fails the build"; WP4.3 items include B1565. | - |
| [X1-07](../../report-fable.md#x1-07) | Low | in-plan-text | WP2.17 (TR-W2, Durable on-demand directory creation) gates: "Kill-harness landings at each directory creation converge." Part (2) is carried only by WP2.11 (009:P2.1, whose slices W1.3/W7.3 include "process kills at every occurrence unde... | - |
| [X3-01](../../report-fable.md#x3-01) | Low | package-only | WP7.31 (009:P2.9, kept): '... can wait a bounded time'. The post-effect lease wait for closeInvocation, completeRemoval, restoreEvidence and reclaimIdle is in 009's W7.5, not in the text. | addition to WP7.31 |
| [X3-02](../../report-fable.md#x3-02) | Low | named-in-010 | Report line 10970 (the format-check row for 009:P4.4): "Until WP9.12 (009:P4.4) lands, status run during an apply can briefly report a false Contradictions section (X3-02, Low). A second status read clears it". It replaces the counter wi... | - |
| [X3-03](../../report-fable.md#x3-03) | Low | package-only | WP7.31 (009:P2.9, kept). awaitRoot in prepareBoundedController is in W7.5 only. | addition to WP7.31 |
| [X3-04](../../report-fable.md#x3-04) | Medium | in-plan-text | WP7.31: 'A command that meets a held lock says who holds it, since when and whether that process is alive, and can wait a bounded time.' | - |
| [X3-05](../../report-fable.md#x3-05) | Low | package-only | WP5.13 carries 009:P2.10 (fate kept, note "F5."). The 010 report mentions the root lock only in other designs (store backup, capacity ledger, X05-04 reservation); no 010 finding, package or decision splits the lock. | addition to WP5.13 |
| [X3-06](../../report-fable.md#x3-06) | Low | package-only | WP7.31 (009:P2.9, kept). The 5 s read bound for withRead is in W7.5 only. | addition to WP7.31 |
| [X3-07](../../report-fable.md#x3-07) | Low | in-plan-text | WP7.31: 'the thirteen command pairs are tests.' | - |
| [X4-01](../../report-fable.md#x4-01) | Medium | in-plan-text | WP1.16 outcome: 'A context created before the selection receipts refuses only itself, by name'; note: 'the selection-pointer check moves to the resolution of the named context'; report line 10968 | - |
| [X4-02](../../report-fable.md#x4-02) | Medium | partly-carried | WP8.2 'Each operation records the digest of the binary that registered it, and the drain check names the build each context needs'; WP3.1 narrowed to a read-only in-flight check; 010 text repeatedly assumes 'finished or removed with the... | Window B via WP8.2 |
| [X4-03](../../report-fable.md#x4-03) | Low | disposition-only |  | not packed |
| [X4-04](../../report-fable.md#x4-04) | Low | dropped | None states it. Nearest: B584/WP2.4 TestEveryRecordFieldIsPinnedByAGolden (field reach, 'omitempty included'), which pins key presence in goldens, not what absence means; WP3.1 note narrows 009:P5.2 to the in-flight check and WP8.2 to th... | G3.1 |
| [X4-06](../../report-fable.md#x4-06) | Low | partly-carried | WP3.1 note 'a read-only check, from today's records, that lists each context with an operation in flight'; WP8.2 'the drain check names the build each context needs'; window B 'one drain of every applied context' | Window A1 via WP3.1 |
| [X4-07](../../report-fable.md#x4-07) | Medium | dropped | No 010 finding, package, design or decision. Only Appendix E row 'Reading and continuing frozen operations made by an earlier release \| no \| B1927 \| This is forbidden on purpose until the owner declares production readiness.' | G1.7 |
| [X4-08](../../report-fable.md#x4-08) | Low | disposition-only |  | not packed |
| [X5-04](../../report-fable.md#x5-04) | Low | named-in-010 | Report line 9816 lists 009 P1.8 with 'the controller-side sweep of unheld /run jobs, X5-04' as 'amend': 'The controller sweep and the clone clearing stay in P1.8. Its rule text moves into the one Lent material routes table ... a held loc... | - |
| [X5-05](../../report-fable.md#x5-05) | Low | in-plan-text | WP1.18 outcome: 'A restrictive file mask ... land[s] with it'; note: 'plus ... the file mask' | - |
| [X5-06](../../report-fable.md#x5-06) | Low | in-plan-text | WP1.18 outcome: 'cleared secret bytes land with it'; note: 'clone clearing' | - |
| [X5-07](../../report-fable.md#x5-07) | Low | disposition-only |  | G1.8 |
| [X6-01](../../report-fable.md#x6-01) | Low | in-plan-text | WP2.11: "keeps judging a run after its first failed write" (the 009 W7.3 faulted-live and transient modes). WP2.13: "the count of lifecycle stops named by no test only goes down" covers the three untested engine.records-* stops. Candidat... | - |
| [X6-02](../../report-fable.md#x6-02) | Low | named-in-010 | B180 record (report 22410): 'audit 009 found the same gap for capability doubles (X6-02)'; its option (2): 'Capability doubles stay with audit 009 package P4.2'. TA design row 7570: 'P4.2 \| amend \| Test doubles must return a Contract()... | - |
| [X6-03](../../report-fable.md#x6-03) | Low | in-plan-text | WP9.12: 'run the model checks; the crash classes are data with a small reference model'; WP9.11 closed state list; B1565 'sequences against an oracle'. | - |
| [X6-04](../../report-fable.md#x6-04) | Low | named-in-010 | Row 9518: '009 X6-04 (acceptance debt is the delivery model) \| amend \| The model stays. M8 makes each gate declared and structurally checked, and the e2e cases lower the cost of each owner run.' TG-W9 (WP5.6) and TG-W11 (WP5.7) list 00... | - |
| [X6-05](../../report-fable.md#x6-05) | Low | dropped | TG design row 9510: 'NewForTest for the Service stays in 009's plan'. P4.2 is absorbed into WP2.1 (PlanOffline), WP2.9 (real-binding conformance) and WP5.17 (Contract()). No 010 package or decision contains NewForTest. | G2.5 |
| [X6-06](../../report-fable.md#x6-06) | Low | partly-carried | WP2.17 / B510 (report 19963-19967): 'Store.ensureDirectory, operationArea.child and the selectionfs .bootwright creator sync the parent on the created, opened and EEXIST paths'; the rule is stated once in specs/contexts.md, and 'a syscal... | G3.1 |
| [X6-08](../../report-fable.md#x6-08) | Low | package-only | WP5.13 carries 009:P2.10. 010 mentions mutation only as per-package planted-mutation gates (TB-W3 narrowing, TG contract-suite mutation tests), never a pinned mutation tool over the lifecycle safety gates; no WP text names gremlins or go... | addition to WP5.13 |
| [X6-09](../../report-fable.md#x6-09) | Low | dropped | P4.2 (W7.12: 'recordFault origin wrapper so a capability ENOSPC is not engine.records-full') is absorbed into WP2.1/WP2.9/WP5.17, none of which mentions it. Report 13846 ('Drop the ENOSPC engine stop wording') is about capacity admission... | G1.5 |
| [X7-01](../../report-fable.md#x7-01) | Medium | partly-carried | Design rows 7569 ('P4.12 / W6.11 \| keep \| The Contract and BlockFacts types live in internal/reconciliation/capability') and 7890 (keep); WP3.3 'Creates internal/reconciliation/capability with HostUse (seeds 009:P4.12)'; WP5.17 'comple... | addition to WP5.17 |
| [X7-02](../../report-fable.md#x7-02) | Medium | in-plan-text | WP7.48: 'the partition guard traces calls through function-typed options.' | - |
| [X7-04](../../report-fable.md#x7-04) | Medium | re-found | D01-F03 (tracked 009:X7-04): 'Provided-host waits are an engine-owned family list gated by stage'. R4-F02: 'Host-preparation waits are hard-coded in two engine passes over seven family constants'. WP8.38: 'dependOnEnrollment, dependOnPro... | - |
| [X7-05](../../report-fable.md#x7-05) | Low | package-only | WP5.13 carries 009:P2.10 ("the notes on cohesion become items"). B1564's recommended design (WP1.21) puts the Standing type and Rule table "In internal/reconciliation", which settles where B1564's tables go but not the move of firstAdmis... | addition to WP5.13 |
| [X7-06](../../report-fable.md#x7-06) | Low | package-only | WP5.13 carries 009:P2.10; no 010 finding, section or package states splitting per-invocation fields out of lifecycle.Service. | addition to WP5.13 |
| [X7-07](../../report-fable.md#x7-07) | Low | disposition-only |  | not packed |
| [X7-08](../../report-fable.md#x7-08) | Low | named-in-010 | Appendix G line 7896 names X7-08 ('KubeVirt rule in composition ... M3 (declared chain, no family list in the engine or in composition)'). The M3 design 'It replaces' list at line 7815 includes 'the KubeVirt host rule in composition (cmd... | - |
| [X7-09](../../report-fable.md#x7-09) | Low | package-only | 009:P4.12 (slice W6.11: 'lifecycle results stop exposing operationstore records to the CLI') has stance 'keep' in the TA design (7569) and the TB design (7890). Appendix G marks it absorbed into WP3.3/WP5.17, and WP5.17's note says 'comp... | addition to WP3.3 |
| [X8-02](../../report-fable.md#x8-02) | High | re-found | MX-F06 and C06-F06 (install marker has no incarnation, a B568 instance). WP8.3 gate: 'A recreated same-name context refuses foreign before any effect on libvirt, KubeVirt, vSphere, the provider host, the install marker, managed services... | - |
| [X8-06](../../report-fable.md#x8-06) | Low | package-only | WP9.13 (kept from 009:P5.10), which merges 009 slice W3.10 ('status adds lifecycle.revision and lifecycle.input'); S8-F07 and R7-F05 cover other gaps | addition to WP9.13 |
| [X8-08](../../report-fable.md#x8-08) | Low | package-only | 009:P3.2 -> WP4.19 (amended only for E6-05). 009 slice W3.2 carries 'rule action renamed update'. WP4.20 defines 'lineage'. No 010 text mentions Terraform, Kubernetes or term collisions. | addition to WP4.19 |
| [X9-02](../../report-fable.md#x9-02) | Medium | in-plan-text | WP8.16 'with verb, actor, build, scope, kinds of authorization and confirmation mode'; OD70 'Should records name the user who ran each command? ... User id and login ... Recommendation. Yes.' (one question for 009 O21) | - |
| [X9-04](../../report-fable.md#x9-04) | Medium | named-in-010 | Appendix C, B324 (report line 19835): 'Optionally write the list into the deletion receipt, which gives 009 X9-04 its 'what was abandoned' record.' B324 is still open and is placed in WP4.3 and WP7.24. | - |
| [X9-08](../../report-fable.md#x9-08) | Low | package-only | 009:P3.9 kept as WP7.34 (W1.6: 'selection receipts use the injected clock with second precision'); 009:P5.1 kept as WP8.16 (W7.6). Neither package text names the clock. The WP7.35 log-clock form (report 10969) is for log lines only, whic... | addition to WP7.34 |
| [X9-09](../../report-fable.md#x9-09) | Low | partly-carried | WP8.16 journal (one file per event, so the whole-file ledger rewrite goes); no 010 text on a hash chain, a head digest or tamper evidence of operations or receipts; 009 report line 1354 'Settled: no chain ... the dispute of X9-09 stands' | not packed |

## 7. Structured ledger

<details>
<summary>Ledger: one entry per audit 009 finding (JSON)</summary>

```json
[
 {
  "id": "C1-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.4",
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   },
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "009's single RemovalProfile is split. Only the Hosts answer becomes mandatory early. The other optional interfaces stay until later packages (phase 5 to 8), so a missing opt-in still silently means no until then. The goldens pin it as a reviewed diff in phase 2.",
  "pack": []
 },
 {
  "id": "C1-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "Freezing ReplaySafe and RetiresOffline and comparing the quiescence-probe set are not stated in WP6.5's text. The flip-RequiresOnlineRemoval test refusing destroy.inverse-moved is not in a gate. The fix lands in phase 6, and WP8.65 may be retired if OD53/OD54 are answered no.",
  "pack": []
 },
 {
  "id": "C1-03",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The production-readiness item to split the Ceph fingerprint per (implementation, kind) and per verb, the removal-compatible contract registry, and an engine.other-build message that names the moved contract section. No 010 text states any of these.",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "C1-04",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.4"
  ],
  "fates_in_010": [
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   }
  ],
  "left_out": "Missing: the 'Declare its removal profile' checklist step, and a removal-profile-by-block-kind table naming every optional removal interface. QuiescenceProber, RemovalRelaxer, RemovalAbandoner and OfflineRetirement are still unnamed in any spec. Also missing: the docs-check rule that every optional interface in contracts.go is in a table, and the contract-registration step linking to Frozen requests and contract guards. WP2.7 carries only a Graph step and a Capability contract section; the other removal answers stay optional until W6.14.",
  "pack": []
 },
 {
  "id": "C1-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1",
   "P2.4",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   },
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP2.6"
  ]
 },
 {
  "id": "C1-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "C1-08",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.4"
  ],
  "fates_in_010": [
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   }
  ],
  "left_out": "Deriving the operationstore KeptContracts admission list from the bound capabilities (009 W6.5 'Derive KeptContracts from bindings in cmd/bootwright/wiring_reconciliation.go'), or any test that compares the list with what the capabilities answer.",
  "pack": [
   "G3.2"
  ]
 },
 {
  "id": "C2-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.7"
  ],
  "fates_in_010": [
   {
    "package": "P5.7",
    "fate": "absorbed",
    "by": [
     "WP8.3",
     "WP8.7"
    ]
   }
  ],
  "left_out": "Delivered as a context ownershipId rather than a per-operation mark. It lands in phase 8 window B.",
  "pack": []
 },
 {
  "id": "C2-02",
  "severity": "High",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.4"
  ],
  "fates_in_010": [
   {
    "package": "P1.4",
    "fate": "amended",
    "by": [
     "WP8.31",
     "WP1.7"
    ]
   }
  ],
  "left_out": "The final fix (intent record, clone-task cancellation, format move) is in phase 8, window B. Phase 1 has only the temporary guarded form.",
  "pack": []
 },
 {
  "id": "C2-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.5"
  ],
  "fates_in_010": [
   {
    "package": "P1.5",
    "fate": "amended",
    "by": [
     "WP1.5",
     "WP1.6"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "C2-04",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.4",
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   },
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "Everything lands only in phase 8 (WP8.43), not in 009's early package. The B167 Retains wording names the hypervisor closure and podman but not the enabled driver daemons in so many words. Correction to the first check: the unit removals and the carrier policy are carried, through B1229's owned-unit design.",
  "pack": []
 },
 {
  "id": "C2-05",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "Delivered in phase 6 (WP6.1), not as the small arm fix 009's P6.7 sweep proposed. C02-F04 does not describe the sudo-placement unreachable-host failure, but it disappears once the runner call is removed.",
  "pack": []
 },
 {
  "id": "C2-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "The reset itself lands only in phase 8 (window B). Until then only the refusal row exists, which is 009's first alternative.",
  "pack": []
 },
 {
  "id": "C3-01",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.3"
  ],
  "fates_in_010": [
   {
    "package": "P1.3",
    "fate": "replaced",
    "by": [
     "WP3.2",
     "WP8.52"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "G1.1",
   "Window A1 via WP3.2"
  ]
 },
 {
  "id": "C3-02",
  "severity": "High",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.3"
  ],
  "fates_in_010": [
   {
    "package": "P1.3",
    "fate": "replaced",
    "by": [
     "WP3.2",
     "WP8.52"
    ]
   }
  ],
  "left_out": "The fix lands in phase 3 (WP3.2), not phase 1. 010 replaced 009's simple RemovesHost predicate with declared Ceph service coverage, because that predicate alone would make the template's destroy refuse (K01-F01). The managed-os.md wording correction is not stated in the WP3.2 text.",
  "pack": []
 },
 {
  "id": "C3-03",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "The inverse is computed in the preview, not frozen in plan.json as steps[].inverse. WP8.22's ledger lists registration, time, update, the firewall daemon and the Ceph Podman drop-in, but not the provided hostname, although TC-Q4 names it. Restoring prior values stays a later option (TC-Q4 b). All of it lands in phase 8.",
  "pack": []
 },
 {
  "id": "C3-04",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "009's fix (a), restoring the pre-apply chrony.conf, is deferred (TC-Q4 recommends (a) keep and report). 009's option (b), refusing without an authorize token, becomes a named retained impact plus a warning; the verifier rejects a refusal. Lands in phases 7 and 8.",
  "pack": []
 },
 {
  "id": "C3-05",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "Only the disclosure alternative is carried. 009's preferred withdrawal (remove the sudoers drop-in, the fleet key line and the sshd drop-in, then prove them absent before the release receipt) is not planned. No WP text names the bootwright account. The 'keep-root-access' confirmed impact is not stated (TD-Q4's kept-access impact concerns kubeconfig).",
  "pack": []
 },
 {
  "id": "C3-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "009's remedy (roll back an unfinished apply's record on destroy, keep the no-contact retain only for completed blocks) is replaced. WP8.22 marks the record released and keeps the settings, and WP8.65 bars resolving an unproved block via the declared removal. Both are phase 8, and WP8.65 depends on OD53/OD54 yes answers. The spec decision-table row 'removal of an unfinished provided step' is not stated.",
  "pack": []
 },
 {
  "id": "C3-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "Audit 010 does not carry 009's own fix: a Retained flag on FirewallEvidence, a FirewallEvidenceVersion bump, and an evidence test that the preparation removal reads 'retained'. 010 removes the Go-built constant evidence instead. That only happens in phase 6 (WP6.1), and no WP gate names the firewall preparation removal. Until then the constant Absent:true evidence stays.",
  "pack": []
 },
 {
  "id": "C3-08",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "The whole fix: word Retains after a recorded prepared receipt of an earlier attempt as 'whatever the interrupted erase of <operation> left on the declared disks of <m>, possibly partly overwritten', computed in Relax from lifecycle records, with its test.",
  "pack": [
   "G1.4"
  ]
 },
 {
  "id": "C4-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.7",
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P1.7",
    "fate": "replaced",
    "by": [
     "WP6.7",
     "WP6.1"
    ]
   },
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "The fix lands in phase 6 through the engine-settled declared removal, not as the phase-1 short-circuit of 009 P1.7. 009's test asserting that the runner is not called is not stated.",
  "pack": []
 },
 {
  "id": "C4-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.7",
    "fate": "replaced",
    "by": [
     "WP6.7",
     "WP6.1"
    ]
   }
  ],
  "left_out": "The fix lands in phase 6, not phase 1. It records unknown instead of 009's step of first running the apply's own observation.",
  "pack": []
 },
 {
  "id": "C4-03",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "Delivered in phase 6 (WP6.1, WP6.7). The interrupted-apply resolution depends on the B1799 outcome choice that WP6.7 settles.",
  "pack": []
 },
 {
  "id": "C4-04",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "009's fix is not adopted: per-block release of bridge-use claims so both whole destroys complete, plus cycle detection at registration. In 010 a whole destroy still refuses. The exit is a staged destroy, delivered in phase 8, and until then only the purge wording.",
  "pack": []
 },
 {
  "id": "C4-05",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The cross-context service-use claim and the controller.conflict refusal at the holder's destroy are not planned and stay under parked B571. Only the in-context and provided-host survivor case is carried (TD-W7).",
  "pack": []
 },
 {
  "id": "C4-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "The Part-specific description and Retains (controller-prerequisites retains host packages; mirrored-clients retains clients) are not named. They come only through the generic Effects rewrite in phase 6 and the pairing test in phase 8.",
  "pack": []
 },
 {
  "id": "C4-07",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.4",
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.4",
    "fate": "absorbed",
    "by": [
     "WP2.6",
     "WP2.7",
     "WP2.8"
    ]
   },
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "No 010 package names the pull-image apply impact or the image Retains line. The fix comes only through the generic Effects rewrite in phase 6 and the pairing test in phase 8.",
  "pack": []
 },
 {
  "id": "C4-08",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "C5-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.7",
    "fate": "replaced",
    "by": [
     "WP6.7",
     "WP6.1"
    ]
   }
  ],
  "left_out": "Delivered in phase 6 (WP6.7) and phase 7 (WP7.16), not phase 1. The C13-F06 verdict asks for an explicit rule so that an unknown offline retirement does not block removal; no package text states it.",
  "pack": []
 },
 {
  "id": "C5-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "The physical branch is fixed only with the engine-derived dispositions in phase 6. The add-ons.md:646 and capability.go:128 wording waits for the text corrections.",
  "pack": []
 },
 {
  "id": "C5-03",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "Lands only in phase 8. The consent form is left to owner decision TD-Q4, and 009's cheap early plan.cluster-outlives-destroy warning is not kept as an interim step.",
  "pack": []
 },
 {
  "id": "C5-04",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "The dedicated destroy.stage-retires-offline stop is not carried, nor the rule stated in the Scope bullet, the help and the catalog row. 010 relies on the exit search (phase 4) and on placement/online inverse (WP8.40, WP8.64, phase 8).",
  "pack": []
 },
 {
  "id": "C5-05",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "A read-only handoff view (command or status --json member) that lists each add-on instance's owned objects (group/kind/namespace/name/uid, owning block) from completion evidence for GitOps exclusion, with spec and golden.",
  "pack": [
   "G3.3"
  ]
 },
 {
  "id": "C5-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "No package removes the kind or ClusterAddon.spec.steps, deletes customplaybooks/, or adds the inverse contract to B102. No owner decision asks whether to reverse D183.",
  "pack": []
 },
 {
  "id": "C6-01",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.5"
  ],
  "fates_in_010": [
   {
    "package": "P1.5",
    "fate": "amended",
    "by": [
     "WP1.5",
     "WP1.6"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "C6-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "C6-03",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.8"
  ],
  "fates_in_010": [
   {
    "package": "P5.8",
    "fate": "absorbed",
    "by": [
     "WP6.2"
    ]
   }
  ],
  "left_out": "No 010 text deletes the generic Python destroy branches (execute_cluster, execute_resource, the unit executor, Worker.destroy) or requires a retirement selector for destroy. The Go refusal of cephHostsSurvive after identity() is covered only implicitly by the shared helper. WP6.2 is phase 6.",
  "pack": [
   "addition to WP6.2"
  ]
 },
 {
  "id": "C6-04",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "No 010 text names routing kept dependents through keptWithRemoval or the retired-block preview line ('retires with Machine; makes no call'). That part comes only through the generic Effects rewrite (phases 6 and 8).",
  "pack": []
 },
 {
  "id": "C6-05",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "009's interim guard, an observeKept length check (len(teardown.Hosts) == len(r.Hosts) > 0), is not carried. The full fix arrives in phases 6 to 8. No 010 text names kept_removal.go, kept_dependents.go, or the SMB, sign-on, consumer and replication retirement rebuilds, although the WP6.7 conformance test over every capability would reach them.",
  "pack": []
 },
 {
  "id": "C6-06",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.8"
  ],
  "fates_in_010": [
   {
    "package": "P5.8",
    "fate": "absorbed",
    "by": [
     "WP6.2"
    ]
   }
  ],
  "left_out": "009's P5.8 'one shape of retirement evidence' (one versioned Retirement record and one evaluator) and 'one read of the cluster identity' are missing from WP6.2's text. The fate note recasts the helper as outputting Effects. It lands in phase 6.",
  "pack": []
 },
 {
  "id": "C6-07",
  "severity": "Medium",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.8"
  ],
  "fates_in_010": [
   {
    "package": "P5.8",
    "fate": "absorbed",
    "by": [
     "WP6.2"
    ]
   }
  ],
  "left_out": "Two parts. One read of {fsid, owner} from the cluster proof through ProvedCluster in place of FSIDFor(e.ApplyOperation, ...) outside bootstrap, which is P5.8's 'every Ceph step reads the cluster identity from one place'. And the split of the object-user marker into an immutable identity and mutable attributes.",
  "pack": [
   "Window A2 via WP6.2",
   "Window B via WP8.3"
  ]
 },
 {
  "id": "C6-08",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.8"
  ],
  "fates_in_010": [
   {
    "package": "P5.8",
    "fate": "absorbed",
    "by": [
     "WP6.2"
    ]
   }
  ],
  "left_out": "The ceph.md part is not carried. Nothing marks which opening sentences of Removal and concurrency are live and which are B491. The decision table of step families by cases is missing, as is moving the target paragraphs under Not yet met, and the table-walking test. WP6.2 (the absorbing package) is code-only.",
  "pack": [
   "G2.2"
  ]
 },
 {
  "id": "C7-02",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.5"
  ],
  "fates_in_010": [
   {
    "package": "P1.5",
    "fate": "amended",
    "by": [
     "WP1.5",
     "WP1.6"
    ]
   }
  ],
  "left_out": "009 fix part (4) is in neither MX-F07 nor WP1.5: proving by realpath and regular-file checks before the recursive disk-directory delete. 009 also asked for a unit test pinning the order BMC stop, assert, undefine. WP1.5's gates name a read before undefine but no BMC-stop ordering assertion.",
  "pack": []
 },
 {
  "id": "C7-03",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.7"
  ],
  "fates_in_010": [
   {
    "package": "P2.7",
    "fate": "kept",
    "by": [
     "WP5.11"
    ]
   }
  ],
  "left_out": "Nothing material. The closed reasons arrive in phase 7; phase 1 has only a text correction.",
  "pack": []
 },
 {
  "id": "C7-04",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.7"
  ],
  "fates_in_010": [
   {
    "package": "P2.7",
    "fate": "kept",
    "by": [
     "WP5.11"
    ]
   }
  ],
  "left_out": "The architecture.md sentence naming controller_protocol as the exception, and the unit test that every *_protocol.py calls adapter_protocol.publish.",
  "pack": []
 },
 {
  "id": "C7-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.7"
  ],
  "fates_in_010": [
   {
    "package": "P2.7",
    "fate": "kept",
    "by": [
     "WP5.11"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.11"
  ]
 },
 {
  "id": "C7-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E1-01",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E1-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.8"
  ],
  "fates_in_010": [
   {
    "package": "P2.8",
    "fate": "kept",
    "by": [
     "WP5.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E1-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.5",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E1-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.1"
  ],
  "fates_in_010": [
   {
    "package": "P4.1",
    "fate": "kept",
    "by": [
     "WP5.14"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E2-02",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1",
   "P5.6"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   },
   {
    "package": "P5.6",
    "fate": "absorbed",
    "by": [
     "WP8.21"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP8.16"
  ]
 },
 {
  "id": "E2-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.4"
  ],
  "fates_in_010": [
   {
    "package": "P5.4",
    "fate": "kept",
    "by": [
     "WP8.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E2-04",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "The ordered 'Registration writes' table per transition with crash-after/next-verb/status columns, the one-sentence commit point (the index write), the claim/raise/bind/reserve invariant list, the docs-check rule tying rows to kill keys, and the missing spec cause for evidence that is not its operation's projection (a fresh removal that raised evidence and did not register, register_run.go:87-91).",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "E2-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.1"
  ],
  "fates_in_010": [
   {
    "package": "P1.1",
    "fate": "kept",
    "by": [
     "WP1.16"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP1.16"
  ]
 },
 {
  "id": "E2-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E3-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "010 deliberately does not freeze edge origins in the plan digest (they are computed), so a stored plan cannot say which rule made an edge. The passes are removed only in phase 8 (WP8.38), and the order the remaining passes must run in is not stated.",
  "pack": []
 },
 {
  "id": "E3-02",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "The clarifying sentence and the Stages-section rewrite are not in any package. They exist only under TB-Q1 option (b), and (b) is not the recommendation. Under option (a), WP8.40 in phase 8 removes the lower-stage-on-higher-stage edges instead of explaining them. Its golden over every example's floors stands in for the ocp-on-ocp test. The fate note 'replaced by WP8.38' names the wrong carrier.",
  "pack": []
 },
 {
  "id": "E3-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E3-04",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.11",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "Not carried: the plan and input digests in PlanResult and the dry-run preview for every plan, the --expect-plan flag on apply and destroy, and the apply.plan-changed / destroy.plan-changed stops. Only the interactive prompt and history are bound to a digest; an unattended `apply --yes` after a dry-run is still not bound to the plan the operator reviewed.",
  "pack": [
   "addition to WP9.16"
  ]
 },
 {
  "id": "E3-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "Only a two-way split (request and edge) is planned. The five-class Delta, the Members list, first-member rendering in apply.not-an-addition, records.lineage-reshaped, engine.other-build and diff are all cut by the 'amend: only the small form' note. The fix lands in phase 7 (WP7.2/WP7.3), not in WP8.38 as the fate claims.",
  "pack": []
 },
 {
  "id": "E3-07",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "C20-F06's main defect is the unstated stage tests, so it does not re-find E3-07's frozen-but-ignored member as such. The plan follows 009's option (b) (freeze and honour every owner, WP6.6 phase 6, with stage tests removed in WP8.40 phase 8), not option (a). It states no test that apply plans carry no owners, and no spec sentence that --clusters selects node Machines directly.",
  "pack": []
 },
 {
  "id": "E3-08",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "Having AppliedEvidence return record identity, freezing evidenceInputs in plan.json under the plan digest, showing it in status --history/explain, and the 'Plan and execution' spec sentence.",
  "pack": [
   "Window B via WP8.1"
  ]
 },
 {
  "id": "E3-09",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "The split of planning.go into graph, template-refusal, reservation and compile-cache files, and the json.Marshal error that compiledKey discards.",
  "pack": [
   "G2.5"
  ]
 },
 {
  "id": "E4-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E4-02",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E4-03",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "Neither 010 text states 009's spec amendment of state-reconciliation.md 827-829 verbatim. The fix comes as the wider outcome join in phase 4/5, not as 009's one-line runAttempt change.",
  "pack": []
 },
 {
  "id": "E4-05",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The opt-in apply keep-going comes only in phase 9, only on a yes to TB-Q5 (a), and is limited to graph-independent branches. 009's option B, a transient recovery with a bounded automatic retry, is not carried. The default stays stop-all.",
  "pack": []
 },
 {
  "id": "E4-06",
  "severity": "Low",
  "status": "obsolete",
  "holds_at_b98fa0e18": "no",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "E4-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E4-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.10"
  ]
 },
 {
  "id": "E5-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E5-02",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   }
  ],
  "left_out": "Dropping the second loop in handoff.go:36-40 that lists a running block twice (once as an unresolved unknown outcome), and the spec text for the added reasons. This part was not explicit even in 009's W1.5 changes, and no 010 text mentions it.",
  "pack": [
   "addition to WP7.33"
  ]
 },
 {
  "id": "E5-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E5-04",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.6",
   "P5.11"
  ],
  "fates_in_010": [
   {
    "package": "P2.6",
    "fate": "kept",
    "by": [
     "WP7.48"
    ]
   },
   {
    "package": "P5.11",
    "fate": "amended",
    "by": [
     "WP8.62",
     "WP9.14"
    ]
   }
  ],
  "left_out": "WP7.48 does keep the shared day-2 helper, but neither WP7.48 nor WP9.14 states the single intent-record home or moving the login catalog and Grafana knowledge out of the lifecycle package. The credential engine is moved into the update member (WP8.62, phase 8), not into 009's DayTwoAction/RunAction port. WP7.48 and WP9.14 disagree on how far the helper reaches.",
  "pack": []
 },
 {
  "id": "E5-05",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.11"
  ],
  "fates_in_010": [
   {
    "package": "P5.11",
    "fate": "amended",
    "by": [
     "WP8.62",
     "WP9.14"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E5-06",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.11"
  ],
  "fates_in_010": [
   {
    "package": "P5.11",
    "fate": "amended",
    "by": [
     "WP8.62",
     "WP9.14"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E5-07",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "Renaming the lifecycle sense ('evidence projection' or 'implied evidence'; project -> publishImpliedEvidence, projectionOf -> impliedEvidence), renaming projection.go to field_projection.go, and glossary entries for both senses.",
  "pack": [
   "G2.4"
  ]
 },
 {
  "id": "E6-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7",
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   },
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "WP6.5 does not say that the pre-stop edges are rewritten into the frozen DAG or that nextPreStop and preStopDone are deleted. The stopProof field is not named. The fix lands in phase 6.",
  "pack": []
 },
 {
  "id": "E6-03",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "Option B is rejected by the recommendation. Option A's rename ('Started again for cleanup') and merging the start-power and in-use refusal codes for Machine targets are not named.",
  "pack": []
 },
 {
  "id": "E6-04",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6",
   "P4.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   },
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   }
  ],
  "left_out": "The note cuts the start-power and stop-group remedies to WP1.13, whose text does not state the unproved/live split or the purge exit. The in-use (proveQuiescent) part is not cut by the note and stays in the WP1.12 text. No 010 finding restates it, though: Unproved treated as Live, and a KubeVirt Stop remedy offered for an unreadable target. A full purge-exit naming across all stops lands only with WP4.3, phase 4. No stops.md rows for the unreadable case are stated.",
  "pack": [
   "G1.2"
  ]
 },
 {
  "id": "E6-05",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "The fix moves from phase 4 to phase 7. 010 does not take the retired[block.ID] filter alternative. No WP7.10 gate pins the 009 test of a non-retiring host-bound provider with a surviving consumer.",
  "pack": []
 },
 {
  "id": "E6-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   }
  ],
  "left_out": "The relaxation flags (abandon=, erase=) are not named separately in WP1.13's text. WP4.3 renderExit generalizes the repeat command later.",
  "pack": []
 },
 {
  "id": "E6-09",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "No 010 finding or package states the rule that a block whose frozen inverse is nothing or leavesWith gets phase none. Nothing gives the phase table (inverse kind x opt-in -> phase) or its table test over fake capabilities, and nothing addresses the spec 3256 mismatch for diskdiscovery's pre-stop opt-in. Freezing the phase would freeze diskdiscovery's pre-stop as it is.",
  "pack": [
   "Window A2 via WP6.5"
  ]
 },
 {
  "id": "E7-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "The LifecycleSummary restore object, and plan refusing with the restore's stop instead of previewing the whole destroy, are not stated.",
  "pack": []
 },
 {
  "id": "E7-03",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.9",
   "P5.9"
  ],
  "fates_in_010": [
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   },
   {
    "package": "P5.9",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP6.5",
     "WP6.1",
     "WP6.4",
     "WP8.65"
    ]
   }
  ],
  "left_out": "Frozen onKept/onReleased modes and facts take the place of 009's KeptHostVerdict sum. The unblankable exemption sentence is not explicitly carried.",
  "pack": []
 },
 {
  "id": "E7-04",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   }
  ],
  "left_out": "The specific destroy.root-reset-unproved stop: certainty possible, a remedy that repeats the destroy and reads each reset by its mark, a message naming the Machine and the count of resets done, its catalog row, keep-going acceptance, and the test with two targets where the second reset is partial.",
  "pack": [
   "G1.2"
  ]
 },
 {
  "id": "E7-05",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6",
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   },
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.22"
  ]
 },
 {
  "id": "E7-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "009's specific rule (a staged destroy refuses with retention-full at the bound, naming the whole destroy) is replaced by a context-wide RemovalRoom reserve.",
  "pack": []
 },
 {
  "id": "E8-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "009's admitOver kernel with a typed admissionPolicy record is replaced by claim types, with no per-scenario policy record. It lands in phase 7, on the route OD83 confirms, and the inert and update claims wait on TE-Q4/TE-Q5.",
  "pack": []
 },
 {
  "id": "E8-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "No 010 finding states that the scenario count disagrees (four modes, 'the fifth scenario', five on the scenarios page, seven decision words) or that the guard test is still named ...FiveScenarios. The closed table with one row per decision word, its state, policy, links and stop code appears only as WP4.19's generic text.",
  "pack": []
 },
 {
  "id": "E8-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1",
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   },
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "The specific seam content (catalog accounting step, Compare, per-scenario policy, full port list) and the move to an 'Adding an apply scenario' section are not spelled out.",
  "pack": []
 },
 {
  "id": "E8-04",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.7",
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   },
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "The 'Changing a realized object today' paragraph is replaced by M2's 'Exits from a refused change'. The add-on-value-edit lifecycle test naming --stage addons is not stated in a gate.",
  "pack": []
 },
 {
  "id": "E8-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.2",
   "P4.4",
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P2.2",
    "fate": "kept",
    "by": [
     "WP2.13"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   },
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP2.13"
  ]
 },
 {
  "id": "E8-07",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "The stub-preparation test with a permissive Advance is not in a gate. The text does not explicitly say that the additive guards (DeltaAdmitter, ApplyOnlyMaterial, SecretReferencer, refuseUnnamedSecrets, refuseNewReservations) run on the post-preparation apply.",
  "pack": []
 },
 {
  "id": "E9-02",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6",
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.22"
  ]
 },
 {
  "id": "E9-03",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E9-04",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.11",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "The freshness binding: AuthorizationDigest hashing the context incarnation and decided basis so a digest from an earlier lifecycle is refused authorize.stale. 009 W5.9 ('a recorded digest cannot approve a later lifecycle') and W7.8 ('an old data-loss approval cannot approve a later life of the context') stated it; WP5.21, WP5.22 and WP9.13 keep only 'tied to the digest shown' and 'plan identity for reviewers'.",
  "pack": [
   "addition to WP5.21"
  ]
 },
 {
  "id": "E9-06",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "The advisory pre-reading of entry power under the shared lock before the confirmation and password prompts, for targets with custodied credentials, and the cli.md 272-277 change that allows it.",
  "pack": [
   "G3.4"
  ]
 },
 {
  "id": "E10-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "The host-side remote run lease fence comes later: B573, WP9.4 and WP8.59 in window B. WP8.59 covers Ceph workers only. Until then a detached remote worker may still run while its outcome is unknown.",
  "pack": []
 },
 {
  "id": "E10-02",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "The correction of specs/security.md:318 to drop the claimed process-count and inherited-resources bound, or the cgroup/rlimit alternative.",
  "pack": [
   "G1.8"
  ]
 },
 {
  "id": "E10-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8",
   "P2.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   },
   {
    "package": "P2.7",
    "fate": "kept",
    "by": [
     "WP5.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E10-04",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E10-05",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "009's fixed SIGTERM-first grace of about 10 s for every adapter descendant before SIGKILL is not carried. 010's grace is opt-in per step, so an ordinary step's controller-local tool is still SIGKILLed at once. Delivery is in phase 8.",
  "pack": []
 },
 {
  "id": "E10-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E10-07",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "The optional per-group idle budget that ends a silent run early (runner.idle). One amendment row says it moves into M5, but the M5 design and WP8.29 state only stop grace, tree-lock proof and derived deadlines.",
  "pack": [
   "addition to WP8.29"
  ]
 },
 {
  "id": "E10-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8",
   "P2.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   },
   {
    "package": "P2.7",
    "fate": "kept",
    "by": [
     "WP5.11"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.11"
  ]
 },
 {
  "id": "E10-09",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.7"
  ],
  "fates_in_010": [
   {
    "package": "P6.7",
    "fate": "amended",
    "by": [
     "WP7.14",
     "WP8.39",
     "WP6.1",
     "WP7.12",
     "WP8.29",
     "WP8.32",
     "WP7.38"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10",
   "P4.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   },
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   }
  ],
  "left_out": "Correction to the first check: the Fail refusal is in WP4.3's gates. Rows declared variable can still take a caller remedy, where 009 said not to override at all. 010 does not state declaring separate stops for different exits or a ratchet test for free remedies.",
  "pack": []
 },
 {
  "id": "E11-02",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.7"
  ],
  "fates_in_010": [
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.3"
  ],
  "fates_in_010": [
   {
    "package": "P6.3",
    "fate": "amended",
    "by": [
     "WP8.57",
     "WP9.15"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-05",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.3"
  ],
  "fates_in_010": [
   {
    "package": "P6.3",
    "fate": "amended",
    "by": [
     "WP8.57",
     "WP9.15"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.3"
  ],
  "fates_in_010": [
   {
    "package": "P6.3",
    "fate": "amended",
    "by": [
     "WP8.57",
     "WP9.15"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.3"
  ],
  "fates_in_010": [
   {
    "package": "P6.3",
    "fate": "amended",
    "by": [
     "WP8.57",
     "WP9.15"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-08",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.3"
  ],
  "fates_in_010": [
   {
    "package": "P6.3",
    "fate": "amended",
    "by": [
     "WP8.57",
     "WP9.15"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E11-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "No 010 text names serializing certainty in stop output, replacing repeatHelps with next, or adding severity and spec to explainedStop. These are inherited only through 009:P4.6/W5.7. WP7.37 is phase 7 and depends on owner decision OD47 (default_ok no).",
  "pack": [
   "addition to WP7.37"
  ]
 },
 {
  "id": "E12-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E12-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.9"
  ],
  "fates_in_010": [
   {
    "package": "P1.9",
    "fate": "kept",
    "by": [
     "WP1.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E12-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12",
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   },
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E12-04",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12",
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   },
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.37"
  ]
 },
 {
  "id": "E12-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12",
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   },
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.2"
  ]
 },
 {
  "id": "E12-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.2"
  ]
 },
 {
  "id": "E12-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.2"
  ]
 },
 {
  "id": "E13-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E13-02",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6",
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   },
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.36"
  ]
 },
 {
  "id": "E13-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8",
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   },
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "E13-05",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7",
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   },
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "E13-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "Annotating each next step with its precondition, and the output.md and golden updates, are not stated.",
  "pack": []
 },
 {
  "id": "E13-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.36"
  ]
 },
 {
  "id": "P1-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P1-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   }
  ],
  "left_out": "No 010 finding names the 'apply done after a preparation' state-machine row or the missing preparation case in TestTransitionTablesMatchSpec and stateMachineRows. Moving the preparation admission rules out of managed-os.md is not named.",
  "pack": []
 },
 {
  "id": "P1-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.4"
  ],
  "fates_in_010": [
   {
    "package": "P5.4",
    "fate": "kept",
    "by": [
     "WP8.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P1-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5",
   "P3.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   },
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.10"
  ]
 },
 {
  "id": "P1-06",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "The 009 closed 'Additions admitted over a completed lineage' table and its docs check against AddedObjectsAdmitter implementers are not carried as such (WP7.3 redesigns with claims instead). 010 does not mention that the admission bullet embeds two test names.",
  "pack": []
 },
 {
  "id": "P1-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P1-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P1-10",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.12"
  ]
 },
 {
  "id": "P2-04",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.5",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.21"
  ]
 },
 {
  "id": "P2-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.3",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P2-06",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P3.10",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "Member-level schema tables (deferredSourceProofs, created, updated) with a docs test that fails on a missing member, apply-invocations.json in the layout tree, one absence encoding for links, and possibly moving the 1 MiB/64 KiB/256 KiB bounds into the contexts.md bounds table (M4 adds owner and retirement columns but does not say it adds these rows).",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "P2-08",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "The single operations.record-unsupported stop for every closed-decode, version or canonical failure, deleting the 'operation execution contracts are missing' branch (records.go:288), and the one-paragraph spec rewrite.",
  "pack": [
   "G2.4"
  ]
 },
 {
  "id": "P3-01",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.5",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "Not named: the loose 'or no effect' sentence about cancellation, the undefined 'independent positive evidence', and the decision to stop downgrading a typed failure on a log fault (attempt against resolution asymmetry).",
  "pack": []
 },
 {
  "id": "P3-05",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "All of it: the controller-unproved refusal using apply.stage-empty (certainty none), the --dry-run --stage controller remedy that resolves nothing, the proposed apply.controller-unproved code, and separate codes for the target refusals. At best WP4.3's generic exit check could catch the remedy, and only in phase 4.",
  "pack": [
   "G1.3"
  ]
 },
 {
  "id": "P3-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "The plan never names the sentence or its replacement wording, or the scheduler test that pins both orders. B579's rationale ('against the rule that what starts never depends on order') reaffirms the false invariant, so WP7.5 may pull the text the other way.",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P3-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P3-08",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "The 009 fix tested the catalog against the requirement emitters right away. 010 solves it with a generated table only in phase 8 (WP8.34, graph window 1). Until then the test stays example-driven.",
  "pack": []
 },
 {
  "id": "P3-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.18"
  ]
 },
 {
  "id": "P4-02",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5",
   "P3.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   },
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   }
  ],
  "left_out": "The detailed 009 fix is not in any 010 text: the destroy-paused row naming its exits, the amended pause definition, the transitions-table case, and 009 O5(a)'s 'never paused beside a running step'.",
  "pack": []
 },
 {
  "id": "P4-03",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "The 'Destroy modifiers' matrix (modifiers by entry states) and a spec statement of the refusal of --authorize abandon= with --stage (staged.go engine.input-invalid). Only the stage-over-unfinished-whole-destroy cell is plausibly covered by WP9.12's standings-by-commands matrix.",
  "pack": [
   "G2.2"
  ]
 },
 {
  "id": "P4-04",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "Not named: the 'hardware claims Always kept' row against MachineRelease/B1864 and its relation to the 'Physical OpenShift nodes after a boot' row, the unowned log-area promise, and the Words section restating owned definitions.",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P4-05",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.4",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.4",
    "fate": "kept",
    "by": [
     "WP4.20"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P4-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P4-07",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "The single 'Removal model' restructure is not carried. Its five parts (what is removed, order, a gates table with when/reads/stop/remedy, a kept-host decision table by Machine kind, and exits per terminal state) are absent. So are the rewrite of the Removal ownership and Contradictory records prose (2020-2136) and 'each deferred design is an item'. A stop code and remedy for the leaves-with refusal are not explicitly given.",
  "pack": [
   "G2.2"
  ]
 },
 {
  "id": "P5-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.11"
  ],
  "fates_in_010": [
   {
    "package": "P4.11",
    "fate": "replaced",
    "by": [
     "WP9.8",
     "WP4.6"
    ]
   }
  ],
  "left_out": "The fix lands in phase 9 (WP9.8) and depends on the owner's answer to TE-Q2, which replaced 009's O19. Before then the whole-lineage outage stays. WP4.6 only starts reach Machines for added blocks.",
  "pack": []
 },
 {
  "id": "P5-02",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   }
  ],
  "left_out": "Abandonment for managed Machines comes only in WP6.8, phase 6, and only if the owner picks TF-Q1 option (b). The marked arms wait for N17 in window B. Until then, only the refusal text changes.",
  "pack": []
 },
 {
  "id": "P5-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   }
  ],
  "left_out": "The typed predicate with closed reason codes, the table test over operation shapes and the golden are not stated. Phase 7.",
  "pack": []
 },
 {
  "id": "P5-04",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P5-06",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   }
  ],
  "left_out": "The code half of the fix: passing the controller host identity into bare-metal and port-pinned Machine requests and asserting controllerHost == false in target_proof.yml and identity_read.yml, with the role and lifecycle tests. Only the spec rule (a controller-preservation catalog row) rides on WP4.22; note 009's own W4.11 also carried only the spec part, so 010 did not cut it, it inherited the gap.",
  "pack": [
   "Window B via WP8.1"
  ]
 },
 {
  "id": "P5-07",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6",
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "The contract respecification (closed verdict enum and reason-code table with meanings), dropping the Network-specific descriptionSourceProved field and networkDescriptionsReplaced counter for a generic per-rule counter, and emitting source-change-unproved only when the proof was attempted. Field classes in the schema survive; the vocabulary and receipt parts do not.",
  "pack": [
   "addition to WP7.3"
  ]
 },
 {
  "id": "P5-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.4",
    "fate": "kept",
    "by": [
     "WP4.20"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.20"
  ]
 },
 {
  "id": "P6-03",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P6-04",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6",
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P6-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.1"
  ],
  "fates_in_010": [
   {
    "package": "P6.1",
    "fate": "kept",
    "by": [
     "WP9.16"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.16"
  ]
 },
 {
  "id": "P6-07",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   }
  ],
  "left_out": "The refusal is at the fresh apply plan, not at Machine admission (a minor difference). Correction to the first check: the operator learns at apply, not at destroy, and the shared vector test is carried. The keyfile erase image is a later follow-up (N23).",
  "pack": []
 },
 {
  "id": "P6-08",
  "severity": "Low",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "No sanitization above 896 GiB is planned: not 009's request-derived deadline, not its native sanitize method, and not C07-F05's resumable overwrite. Only the Remains-view disclosure is carried (TD-W2).",
  "pack": []
 },
 {
  "id": "P6-09",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P6-10",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4",
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   },
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.18"
  ]
 },
 {
  "id": "P7-01",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.13"
  ],
  "fates_in_010": [
   {
    "package": "P3.13",
    "fate": "absorbed",
    "by": [
     "WP7.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P7-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.2",
   "P3.3",
   "P3.6",
   "P3.10",
   "P4.7"
  ],
  "fates_in_010": [
   {
    "package": "P1.2",
    "fate": "kept",
    "by": [
     "WP1.17"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P3.10",
    "fate": "amended",
    "by": [
     "WP1.4",
     "WP8.22",
     "WP6.1",
     "WP7.11",
     "WP8.50",
     "WP4.23"
    ]
   },
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P7-03",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "The verification part of the fix: a docs test that compares each record table's rows with the json tags of the record structs (like TestDocumentedBoundsMatchCode). 010's M4 explicitly replaces it with a kind-level catalog test, so a future omitted member such as selectionSequence would again go undetected.",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "P7-05",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P3.6"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P7-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P3.4"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P3.4",
    "fate": "kept",
    "by": [
     "WP4.20"
    ]
   }
  ],
  "left_out": "No 010 text names the selection, reservation or snapshot collisions or their renames (current marker, revision selection, name reservation, input revision, admission read). Those were in 009 lane slice W4.8, not in the package outcome text, which 010 copied word for word.",
  "pack": [
   "addition to WP4.20"
  ]
 },
 {
  "id": "P7-07",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "The 'same content as sequence N' marker in status --history, the receipt-level content digest and its record-table row, and selectionSequence in operation registrations. Only the content identity of revisions arrives, as a side effect of WP8.19.",
  "pack": [
   "Window B via WP8.19"
  ]
 },
 {
  "id": "P7-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P7-09",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "The command-to-lock-class table (contexts.md:397-404), the deletion mode table (default, orphan acknowledgement, lost directory, retry), and the per-record schema section with versions. The schema part was cut with P3.3's narrowing, and the two tables are in no 010 text.",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "P8-01",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "A receipt line that tells a failed pause from a chosen pause, and a lifecycle test over a real stop-gate pause, are not stated.",
  "pack": []
 },
 {
  "id": "P8-03",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.36"
  ]
 },
 {
  "id": "P8-05",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3",
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   },
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "The variant tables (preview, executed, settled, refused) with required and optional members and the receipt keys, a generated JSON Schema for result DTOs with an export flag, golden validation against it, reversing the registry test direction, and the table of human plan closing fields.",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "P8-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "The delete-context and install tokens, and the dead-end states as rows of the P8-01 table, are not stated.",
  "pack": []
 },
 {
  "id": "P8-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.6",
   "P6.2"
  ],
  "fates_in_010": [
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   },
   {
    "package": "P6.2",
    "fate": "kept",
    "by": [
     "WP9.17"
    ]
   }
  ],
  "left_out": "The --authorize token grammar in help and completion, and aligning the keep-going row with commands.md, are not stated.",
  "pack": []
 },
 {
  "id": "P8-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.4",
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.4",
    "fate": "kept",
    "by": [
     "WP4.20"
    ]
   },
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.20"
  ]
 },
 {
  "id": "P8-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.37"
  ]
 },
 {
  "id": "P8-10",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "P9A-01",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5",
   "P3.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   },
   {
    "package": "P3.5",
    "fate": "kept",
    "by": [
     "WP4.21"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.10"
  ]
 },
 {
  "id": "P9A-03",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.3"
  ],
  "fates_in_010": [
   {
    "package": "P4.3",
    "fate": "kept",
    "by": [
     "WP9.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P9A-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "The 'completed' write-ahead marker for the finalization effects, and retiring the finalization-due and finalization-incomplete concept. Neither 009's package nor 010 states them; 009's W2.2 even keeps the 'finalization due' rule.",
  "pack": []
 },
 {
  "id": "P9A-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.5"
  ],
  "fates_in_010": [
   {
    "package": "P2.5",
    "fate": "kept",
    "by": [
     "WP5.10"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.10"
  ]
 },
 {
  "id": "P9A-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P9A-08",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P9B-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.3",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.3",
    "fate": "kept",
    "by": [
     "WP9.11"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P9B-04",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.6"
  ],
  "fates_in_010": [
   {
    "package": "P1.6",
    "fate": "absorbed",
    "by": [
     "WP1.13",
     "WP1.12",
     "WP4.7"
    ]
   }
  ],
  "left_out": "The 010 findings are mostly scoped to provided hosts. The general abandonment is recommended option (b) of an open owner decision and lands in WP6.8, phase 6, with the marked arms in window B. Ceph data hosts and erase stay never abandonable.",
  "pack": []
 },
 {
  "id": "P9B-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P9B-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.12"
  ]
 },
 {
  "id": "P10-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P10-02",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.4",
   "P4.9"
  ],
  "fates_in_010": [
   {
    "package": "P3.4",
    "fate": "kept",
    "by": [
     "WP4.20"
    ]
   },
   {
    "package": "P4.9",
    "fate": "absorbed",
    "by": [
     "WP2.7"
    ]
   }
  ],
  "left_out": "'custody', 'input revision' and 'run' are not listed. The Receipt redefinition and the docs gate on bare terms are not stated.",
  "pack": []
 },
 {
  "id": "P10-05",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.2"
  ],
  "fates_in_010": [
   {
    "package": "P1.2",
    "fate": "kept",
    "by": [
     "WP1.17"
    ]
   }
  ],
  "left_out": "The output.md 'History results' contract: row shapes, paging (--history-cursor), coverage values, attempt states such as start-uncommitted, and the invocation outcome words. In 009 this was in slice W4.7 (P3.3), and WP4.17 turned that into a record catalog of durable records, not an output table. No 010 package states it.",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "P10-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "P11-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.2"
  ],
  "fates_in_010": [
   {
    "package": "P2.2",
    "fate": "kept",
    "by": [
     "WP2.13"
    ]
   }
  ],
  "left_out": "The refusedAs helper, the migration of 35 sites and the stale 'lifecycle.state' messages are not itemised; only the outcome is stated.",
  "pack": []
 },
 {
  "id": "P11-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.2"
  ],
  "fates_in_010": [
   {
    "package": "P2.2",
    "fate": "kept",
    "by": [
     "WP2.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P11-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.3",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.3",
    "fate": "kept",
    "by": [
     "WP9.11"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P11-04",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.2"
  ],
  "fates_in_010": [
   {
    "package": "P2.2",
    "fate": "kept",
    "by": [
     "WP2.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP2.13"
  ]
 },
 {
  "id": "P11-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.2"
  ],
  "fates_in_010": [
   {
    "package": "P2.2",
    "fate": "kept",
    "by": [
     "WP2.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP2.13"
  ]
 },
 {
  "id": "P11-07",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.5"
  ],
  "fates_in_010": [
   {
    "package": "P6.5",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.18"
  ]
 },
 {
  "id": "P12-01",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "Correcting the deferred texts that contradict the decision: reconciliation-scenarios.md design rule 1 and lines 101-105, which derive the Ceph owner and FSID from a merged lineage id, and B568's 'merge with the Ceph lineage id of B79' sentence. Also retiring 'incarnation' in its four meanings, and 009's optional lineage-identity layer, which 010's three layers replace.",
  "pack": [
   "G2.3"
  ]
 },
 {
  "id": "P12-02",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "The retroactive decision naming X800-X806 (and X802/X803/X806) as authorized first steps of a field-update direction, and one open B item per remaining follow-up-001 step (R2-R4, desired-only write, native replacement, paused successor, the B568-gated acceptance). 010 reframes the direction as take-back (OD83), so the field-update delivery-trail gap is not closed. 009's proposed number D293 is now used by another decision.",
  "pack": [
   "G2.3"
  ]
 },
 {
  "id": "P12-04",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.18"
  ]
 },
 {
  "id": "P12-05",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1",
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   },
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "Only the generic pruning of delivered state from deferred pages (WP4.18) is carried. Cut: deleting the page and moving its Why paragraph, step contract and refusal table (with a lifted-by column) into state-reconciliation.md. 010 does the opposite and keeps the Capabilities table in the deferred page, now generated. Also cut: the glossary terms stage, trimmed, kept and restoring apply, and the open items for the dry-run header and the operation-area reserve. Contradicted, not carried: the finding that D288 clause 8 already decided the 'Open for the owner' question. 010 restates it as an open owner question.",
  "pack": [
   "G2.3"
  ]
 },
 {
  "id": "P12-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1",
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   },
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "P12-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.18"
  ]
 },
 {
  "id": "P12-09",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "The point that Q130's option (a) (a named retirement refusal for old stores and marks) conflicts with the development policy: OD13 repeats that wording and recommends it instead of rewording Q130 to 'fresh stores only, no retirement refusal'. Stripping 'migration' from B568's exit evidence is stated nowhere.",
  "pack": [
   "G2.3"
  ]
 },
 {
  "id": "S1-01",
  "severity": "High",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.6"
  ],
  "fates_in_010": [
   {
    "package": "P5.6",
    "fate": "absorbed",
    "by": [
     "WP8.21"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "Window B via WP8.21"
  ]
 },
 {
  "id": "S1-02",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1",
   "P5.2"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   },
   {
    "package": "P5.2",
    "fate": "amended",
    "by": [
     "WP8.2",
     "WP3.1"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S1-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.3"
  ],
  "fates_in_010": [
   {
    "package": "P5.3",
    "fate": "kept",
    "by": [
     "WP8.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S1-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S1-07",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "One RecordVersion constant (or one per type) used by every validator and encoder, an int Suspension.Version, the version constant listed per record in 'Record encoding and versions', and a per-record golden that fails when the field set changes without the constant moving.",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "S2-01",
  "severity": "High",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.1",
   "P1.2",
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P1.1",
    "fate": "kept",
    "by": [
     "WP1.16"
    ]
   },
   {
    "package": "P1.2",
    "fate": "kept",
    "by": [
     "WP1.17"
    ]
   },
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "Continuations are exempt only up to a fixed hard ceiling (a raised cap), so they are not truly exempt. The 009 fix (b), compaction of settled receipts at admission near the cap, is carried only in the narrower WP8.21, phase 8, which runs only over a completed whole destroy. A long-lived context that is never destroyed can still reach operations.retention-full through fresh, additive or preparation receipts, and its only exit is still destroy plus purge.",
  "pack": [
   "G1.6",
   "Window B via WP8.21"
  ]
 },
 {
  "id": "S2-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S2-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S2-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.9",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.9",
    "fate": "kept",
    "by": [
     "WP7.34"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S2-05",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S2-06",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.9",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P3.9",
    "fate": "kept",
    "by": [
     "WP7.34"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "The finding's main defect is that the cursor pages only selection receipts while operations and invocations repeat in another order. Its fix is one order and one cursor over all sections. 010 does not carry that, nor the --invocation filter, the help text fix (commands_reconciliation.go:17 omits invocations) or the exact caveat wording. Only the --operation and --failed filters are stated.",
  "pack": [
   "addition to WP7.34"
  ]
 },
 {
  "id": "S2-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP8.16"
  ]
 },
 {
  "id": "S3-01",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.5"
  ],
  "fates_in_010": [
   {
    "package": "P5.5",
    "fate": "absorbed",
    "by": [
     "WP8.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S3-02",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.5"
  ],
  "fates_in_010": [
   {
    "package": "P5.5",
    "fate": "absorbed",
    "by": [
     "WP8.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S3-03",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.6"
  ],
  "fates_in_010": [
   {
    "package": "P5.6",
    "fate": "absorbed",
    "by": [
     "WP8.21"
    ]
   }
  ],
  "left_out": "Two fixes. First, discarding the frozen revision when Commit does not commit (009 W3.6 exit evidence and W1.13). Second, collecting revisions by reachability on any context (009 W3.7, P5.6's 'revisions are kept by reference').",
  "pack": [
   "Window B via WP8.21"
  ]
 },
 {
  "id": "S3-04",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.6"
  ],
  "fates_in_010": [
   {
    "package": "P5.6",
    "fate": "absorbed",
    "by": [
     "WP8.21"
    ]
   }
  ],
  "left_out": "Everything. The rolling selection-receipt window with a selection-base record (009 W3.7, so the 4097th selection succeeds) and the remedy text naming only actions that free capacity.",
  "pack": [
   "G1.6",
   "Window B via WP8.21"
  ]
 },
 {
  "id": "S3-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S4-02",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.6"
  ],
  "fates_in_010": [
   {
    "package": "P6.6",
    "fate": "replaced",
    "by": [
     "WP7.7",
     "WP8.62"
    ]
   }
  ],
  "left_out": "The record of the Holding split (Origin/Current/Generation) and the Amend member as a design item for field updates; no 010 package, design, backlog record or decision writes it.",
  "pack": [
   "addition to WP7.3"
  ]
 },
 {
  "id": "S4-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.6",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.6",
    "fate": "kept",
    "by": [
     "WP7.48"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "Freezing all link fields in UpdateOperation, and the history walk's equality check. Both are in 009's W1.7, not in the package text.",
  "pack": []
 },
 {
  "id": "S4-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.6"
  ],
  "fates_in_010": [
   {
    "package": "P2.6",
    "fate": "kept",
    "by": [
     "WP7.48"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S4-05",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "partly",
  "audit_009_packages": [
   "P3.2",
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S4-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.12"
  ]
 },
 {
  "id": "S4-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S4-08",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "Folding a restored staged destroy with its real records, recording 'Residue: <life, operation>' on the new holding, showing it in status and destroy --dry-run, and the spec 961-962 and Step life updates.",
  "pack": [
   "Window B via WP8.1"
  ]
 },
 {
  "id": "S5-03",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.1",
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P1.1",
    "fate": "kept",
    "by": [
     "WP1.16"
    ]
   },
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "The status 'capacity' block (used/limit for invocations, selections, revisions, operations, entries and bytes) and its warning line at 80% or more. These were not in 009's slices W1.2 or W5.1 either. The selection-limit exit is covered only by the generic rule that no remedy at a bound names an exit that frees nothing.",
  "pack": [
   "G1.6"
  ]
 },
 {
  "id": "S6-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.4"
  ],
  "fates_in_010": [
   {
    "package": "P5.4",
    "fate": "kept",
    "by": [
     "WP8.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S6-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.8",
   "P4.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.8",
    "fate": "kept",
    "by": [
     "WP7.33"
    ]
   },
   {
    "package": "P4.7",
    "fate": "absorbed",
    "by": [
     "WP4.7",
     "WP4.3"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S6-03",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.3"
  ],
  "fates_in_010": [
   {
    "package": "P3.3",
    "fate": "absorbed",
    "by": [
     "WP4.17"
    ]
   }
  ],
  "left_out": "The evidence section's opening stating its three roles (guard projection, owed-finalization marker, registration protection), the Evidence states and transition tables with a spec-table test against EvidenceFor/projectionOf/Guard.Check, the line-776 correction, and the glossary Evidence entry.",
  "pack": [
   "G2.1"
  ]
 },
 {
  "id": "S6-04",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.6"
  ],
  "fates_in_010": [
   {
    "package": "P5.6",
    "fate": "absorbed",
    "by": [
     "WP8.21"
    ]
   }
  ],
  "left_out": "The finding's own case. Over a completed apply the evidence is {applied, retained}, and a refused additive apply still leaves its idle claim. reclaim() at b98fa0e18 registration.go:318-326 still returns unless the evidence is pristine or {none, retained}, and the B267 fix keeps that gate. No reclaim of the invocation's own idle claim in restoreEvidence, whatever the evidence, is planned.",
  "pack": [
   "Window B via WP8.21"
  ]
 },
 {
  "id": "S6-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.4"
  ],
  "fates_in_010": [
   {
    "package": "P5.4",
    "fate": "kept",
    "by": [
     "WP8.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP8.18"
  ]
 },
 {
  "id": "S6-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.4"
  ],
  "fates_in_010": [
   {
    "package": "P5.4",
    "fate": "kept",
    "by": [
     "WP8.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP8.18"
  ]
 },
 {
  "id": "S7-01",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.5",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P5.5",
    "fate": "absorbed",
    "by": [
     "WP8.19"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.13"
  ]
 },
 {
  "id": "S7-02",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "Deleting the redundant public descriptionSourceProved alias and NetworkDescriptionRule from the CLI, the spec and the goldens. With the no-format-move note, it is also unclear that updateRules' kind-specific literals go away.",
  "pack": [
   "addition to WP7.3"
  ]
 },
 {
  "id": "S7-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "Not named: the explicit overflow verdict in place of the 32 and 256 caps, per-renderer display caps, the table test over all four consumers, and the correction of reconciliation-scenarios.md ('decides nothing'). Lands in phase 7.",
  "pack": []
 },
 {
  "id": "S7-04",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S7-05",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.6"
  ],
  "fates_in_010": [
   {
    "package": "P6.6",
    "fate": "replaced",
    "by": [
     "WP7.7",
     "WP8.62"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "S7-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.1",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP4.18"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.18"
  ]
 },
 {
  "id": "S7-07",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.7"
  ],
  "fates_in_010": [
   {
    "package": "P5.7",
    "fate": "absorbed",
    "by": [
     "WP8.3",
     "WP8.7"
    ]
   }
  ],
  "left_out": "Three parts are not stated. The purge message does not list each claimed key with its owner id (WP7.24 lists objects, not ownership keys). No step releases an abandoned claim record. There is no test of a re-apply after the leftover is removed by hand. All are mostly moot in 010's design, where the owner mark lives on the native object, but 010 does not say so.",
  "pack": [
   "addition to WP8.3"
  ]
 },
 {
  "id": "S7-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.2"
  ]
 },
 {
  "id": "S7-10",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.8"
  ],
  "fates_in_010": [
   {
    "package": "P4.8",
    "fate": "absorbed",
    "by": [
     "WP7.3",
     "WP7.7",
     "WP7.8"
    ]
   }
  ],
  "left_out": "Generalising the proof to node-tree equality for quoted and block YAML scalars, or deleting the pilot byte-level proof (W3.4).",
  "pack": [
   "addition to WP7.3"
  ]
 },
 {
  "id": "U1-01",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U1-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.6",
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.6",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP2.8",
     "WP8.51",
     "WP4.22"
    ]
   },
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "WP9.16 lands in phase 9 and only 'Pulled when an unattended run of a risky plan is wanted', so it may never land. Until then the enum and completion ('values: data-loss') stay wrong: WP5.22 fixes only the help listing, not the enum, completion or per-verb acceptance (dry-run subset). No 010 finding re-finds it.",
  "pack": []
 },
 {
  "id": "U1-04",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P3.11"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P3.11",
    "fate": "amended",
    "by": [
     "WP5.21",
     "WP5.22"
    ]
   }
  ],
  "left_out": "The dead precedence step 6 and its code: classify.unavailable, unavailableSelection (invocation.go:85-88, still present at b98fa0e18) and Runner.unavailableSelection. Also the root and short help 'Apply/Destroy the complete selected lifecycle unit' (help-root.golden:9-10 unchanged) and the `add-ons info` shorthand at cli.md:823.",
  "pack": [
   "G2.4"
  ]
 },
 {
  "id": "U1-05",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.2"
  ],
  "fates_in_010": [
   {
    "package": "P6.2",
    "fate": "kept",
    "by": [
     "WP9.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U1-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.2"
  ],
  "fates_in_010": [
   {
    "package": "P6.2",
    "fate": "kept",
    "by": [
     "WP9.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U1-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.2"
  ],
  "fates_in_010": [
   {
    "package": "P6.2",
    "fate": "kept",
    "by": [
     "WP9.17"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.17"
  ]
 },
 {
  "id": "U1-09",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.2"
  ],
  "fates_in_010": [
   {
    "package": "P6.2",
    "fate": "kept",
    "by": [
     "WP9.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U2-01",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U2-02",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.3",
   "P4.2",
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.3",
    "fate": "amended",
    "by": [
     "WP2.2",
     "WP2.6",
     "WP5.9"
    ]
   },
   {
    "package": "P4.2",
    "fate": "absorbed",
    "by": [
     "WP2.1",
     "WP2.9",
     "WP5.17"
    ]
   },
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "Rendering a plan through writeLifecyclePlan is cut: the staged destroy's Floor, Keeps, Residue and Restore, and widened or restoring plans. WP2.6 pins frozen plans, not the CLI rendering. No package states the confirmation-prompt goldens for whole, staged and abandon destroys. Result goldens land in phase 5.",
  "pack": [
   "addition to WP5.9"
  ]
 },
 {
  "id": "U2-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2",
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U2-06",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U2-07",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "The 009 fix itself is not carried: the Interrupting(n) progress hook with one stderr line, and the frozen progress rows and heartbeats. WP7.32's 'the screen and the JSON hold the same facts' does not cover it, and WP8.29 is an adapter stop grace.",
  "pack": []
 },
 {
  "id": "U2-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U3-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "No 010 finding re-finds it. The output.md contract choice and the steps-equal-blocks test are not named. Phase 7.",
  "pack": []
 },
 {
  "id": "U3-02",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.6"
  ],
  "fates_in_010": [
   {
    "package": "P4.6",
    "fate": "kept",
    "by": [
     "WP7.37"
    ]
   }
  ],
  "left_out": "Adding certainty, level and fault to the diagnostic JSON DTO is not stated.",
  "pack": []
 },
 {
  "id": "U3-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7",
   "P3.9",
   "P3.12"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   },
   {
    "package": "P3.9",
    "fate": "kept",
    "by": [
     "WP7.34"
    ]
   },
   {
    "package": "P3.12",
    "fate": "amended",
    "by": [
     "WP7.3",
     "WP7.2"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U3-04",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U3-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U3-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U3-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U4-06",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.5"
  ],
  "fates_in_010": [
   {
    "package": "P4.5",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP7.36"
    ]
   }
  ],
  "left_out": "Role labels on each next step, the explain --code hint and a golden per state are not stated.",
  "pack": []
 },
 {
  "id": "U4-07",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.32"
  ]
 },
 {
  "id": "U5-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U5-02",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.2",
   "P3.2",
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P1.2",
    "fate": "kept",
    "by": [
     "WP1.17"
    ]
   },
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   },
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP1.17"
  ]
 },
 {
  "id": "U5-03",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.19"
  ]
 },
 {
  "id": "U5-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.19"
  ]
 },
 {
  "id": "U5-07",
  "severity": "Medium",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.19"
  ]
 },
 {
  "id": "U5-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P6.4"
  ],
  "fates_in_010": [
   {
    "package": "P6.4",
    "fate": "kept",
    "by": [
     "WP9.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.19"
  ]
 },
 {
  "id": "U6-01",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The Low policy trade-off is not evaluated: a log write failure (a full /var/log included) cancels in-flight effects, records unknowns and sets the sticky LogFault, which blocks apply and destroy. 009 promised a wording-only change under P3.14, and 010 replaced P3.14 with an unrelated design, so that wording change is not carried either.",
  "pack": [
   "G1.4"
  ]
 },
 {
  "id": "U6-02",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.13"
  ]
 },
 {
  "id": "U6-03",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.15"
  ],
  "fates_in_010": [
   {
    "package": "P3.15",
    "fate": "kept",
    "by": [
     "WP7.35"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U6-04",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.7"
  ],
  "fates_in_010": [
   {
    "package": "P3.7",
    "fate": "kept",
    "by": [
     "WP7.32"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U6-05",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.15"
  ],
  "fates_in_010": [
   {
    "package": "P3.15",
    "fate": "kept",
    "by": [
     "WP7.35"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "U6-06",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.15"
  ],
  "fates_in_010": [
   {
    "package": "P3.15",
    "fate": "kept",
    "by": [
     "WP7.35"
    ]
   }
  ],
  "left_out": "The per-log sequence number as the tie-break, which 010 refused and replaced with line position within one file, so cross-log ties inside one millisecond still follow plan order. The censored callback's UTC timestamps on TASK/PLAY banners for --raw output are not stated. The default-mode date header is covered only by the outcome's generic 'timestamps carry a date'.",
  "pack": [
   "addition to WP7.35"
  ]
 },
 {
  "id": "U6-07",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The rejected-for-now support-bundle command (one command that gathers redacted evidence for a defect report) is not reconsidered.",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "U6-09",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.14"
  ],
  "fates_in_010": [
   {
    "package": "P3.14",
    "fate": "replaced",
    "by": [
     "WP8.34"
    ]
   }
  ],
  "left_out": "The bounds-table row for retainedLogBytes and the corrected 64 row, building the not-found remedy from exported constants (64 logs or 128 MiB, 16 runs, 8 installs), and a 'logs retired' marker in history.",
  "pack": [
   "G1.4"
  ]
 },
 {
  "id": "X1-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X1-03",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   }
  ],
  "left_out": "Not stated: cancel-then-kill (a second interruption inside the cleanup transactions), and a kill-point ledger keyed by mode.",
  "pack": []
 },
 {
  "id": "X1-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X1-05",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X1-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X3-01",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.9",
    "fate": "kept",
    "by": [
     "WP7.31"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.31"
  ]
 },
 {
  "id": "X3-02",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X3-03",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.9",
    "fate": "kept",
    "by": [
     "WP7.31"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.31"
  ]
 },
 {
  "id": "X3-04",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.9",
    "fate": "kept",
    "by": [
     "WP7.31"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X3-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.13"
  ]
 },
 {
  "id": "X3-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.9",
    "fate": "kept",
    "by": [
     "WP7.31"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.31"
  ]
 },
 {
  "id": "X3-07",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.9"
  ],
  "fates_in_010": [
   {
    "package": "P2.9",
    "fate": "kept",
    "by": [
     "WP7.31"
    ]
   }
  ],
  "left_out": "The assertion that no root-lock holder waits on a lease, or calls awaitRoot while it holds one (W7.5).",
  "pack": []
 },
 {
  "id": "X4-01",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.1",
   "P1.2"
  ],
  "fates_in_010": [
   {
    "package": "P1.1",
    "fate": "kept",
    "by": [
     "WP1.16"
    ]
   },
   {
    "package": "P1.2",
    "fate": "kept",
    "by": [
     "WP1.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X4-02",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.2"
  ],
  "fates_in_010": [
   {
    "package": "P5.2",
    "fate": "amended",
    "by": [
     "WP8.2",
     "WP3.1"
    ]
   }
  ],
  "left_out": "Keeping the registering binary content-addressed under the state root (the real answer to 'that build cannot be run'), remedies that name a runnable path or a --build re-exec, the modified flag, computing otherBuild from the digest, and the Makefile SOURCE untracked-files and devel+sha[.dirty] stamping.",
  "pack": [
   "Window B via WP8.2"
  ]
 },
 {
  "id": "X4-03",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "Nothing in 010 evaluates or plans this: playbook and role content sits outside the contract fingerprint, so whether another build may continue an operation depends on the author's 'Contract: unchanged' line. The fix of a per-implementation automation digest is not carried.",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "X4-04",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.2"
  ],
  "fates_in_010": [
   {
    "package": "P5.2",
    "fate": "amended",
    "by": [
     "WP8.2",
     "WP3.1"
    ]
   }
  ],
  "left_out": "The reviewed classification of what each omitempty record member's absence means, the rule that a member whose absence means more than 'none' drops omitempty (TestEveryOptionalRecordMemberIsClassified), and named constants for the literal version 1 comparisons in records.go so TestDevelopmentVersionsRemainFixed covers them.",
  "pack": [
   "G3.1"
  ]
 },
 {
  "id": "X4-06",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.2"
  ],
  "fates_in_010": [
   {
    "package": "P5.2",
    "fate": "amended",
    "by": [
     "WP8.2",
     "WP3.1"
    ]
   }
  ],
  "left_out": "A check that gives a verdict on completed contexts a new build's stricter record shapes would refuse (bootwright context check run by the candidate binary), and the change to the operator guide's pre-install stocktake at docs/operator-guide.md:1026.",
  "pack": [
   "Window A1 via WP3.1"
  ]
 },
 {
  "id": "X4-07",
  "severity": "Medium",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.2"
  ],
  "fates_in_010": [
   {
    "package": "P5.2",
    "fate": "amended",
    "by": [
     "WP8.2",
     "WP3.1"
    ]
   }
  ],
  "left_out": "The record-corpus test, the black-box fix-pack harness without the overlay, the CI job with BOOTWRIGHT_FIX_PACK_BASE set, and the store-breaking commit trailer. TestFixPackContinuation stays skipped in every gate.",
  "pack": [
   "G1.7"
  ]
 },
 {
  "id": "X4-08",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The production-readiness roadmap (migration, N-1 matrix, deprecation policy, release signing) is not evaluated in 010. Only the timing decision O32 is carried, as OD79.",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "X5-04",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "The package text says only 'controller sweep'. Missing: the tmpfiles boot cleanup and age limit, unlinking in the elevated child on cancellation, and a sweep at the start of every elevated command. The rule text moves to TH-W7 later.",
  "pack": []
 },
 {
  "id": "X5-05",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X5-06",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P1.8"
  ],
  "fates_in_010": [
   {
    "package": "P1.8",
    "fate": "amended",
    "by": [
     "WP7.16",
     "WP9.2",
     "WP1.18"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X5-07",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The 'state it in the security page' action is not carried: with the keyring's keys beside the ciphertext, a full backup is equivalent to plaintext.",
  "pack": [
   "G1.8"
  ]
 },
 {
  "id": "X6-01",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.1"
  ],
  "fates_in_010": [
   {
    "package": "P2.1",
    "fate": "amended",
    "by": [
     "WP4.3",
     "WP5.8",
     "WP2.12",
     "WP2.11"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X6-02",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.2"
  ],
  "fates_in_010": [
   {
    "package": "P4.2",
    "fate": "absorbed",
    "by": [
     "WP2.1",
     "WP2.9",
     "WP5.17"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X6-03",
  "severity": "Low",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.3",
   "P4.4"
  ],
  "fates_in_010": [
   {
    "package": "P4.3",
    "fate": "kept",
    "by": [
     "WP9.11"
    ]
   },
   {
    "package": "P4.4",
    "fate": "kept",
    "by": [
     "WP9.12"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X6-04",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "009's CI 'container rehearsal' tier (a UBI9-init sshd, sudo and systemd target, apply then inverse then apply, with a pristine-snapshot diff) appears nowhere in 010, and no package carries it. Owner-run acceptance stays.",
  "pack": []
 },
 {
  "id": "X6-05",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.2"
  ],
  "fates_in_010": [
   {
    "package": "P4.2",
    "fate": "absorbed",
    "by": [
     "WP2.1",
     "WP2.9",
     "WP5.17"
    ]
   }
  ],
  "left_out": "lifecycle.NewForTest(TestConfig), migrating the tests that assign unexported Service fields, the fitness rule against '.service.<unexported>' writes, and folding the harness constructors into one builder.",
  "pack": [
   "G2.5"
  ]
 },
 {
  "id": "X6-06",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.2"
  ],
  "fates_in_010": [
   {
    "package": "P4.2",
    "fate": "absorbed",
    "by": [
     "WP2.1",
     "WP2.9",
     "WP5.17"
    ]
   }
  ],
  "left_out": "The power-loss (write-back) replay mode in the contextfs checkpoint harness. A per-method durability statement in the operationstore.Area interface with an areacontract clause (Append and the other methods). Removing Area.Sync or giving it a caller.",
  "pack": [
   "G3.1"
  ]
 },
 {
  "id": "X6-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.13"
  ]
 },
 {
  "id": "X6-09",
  "severity": "Low",
  "status": "dropped",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.2"
  ],
  "fates_in_010": [
   {
    "package": "P4.2",
    "fate": "absorbed",
    "by": [
     "WP2.1",
     "WP2.9",
     "WP5.17"
    ]
   }
  ],
  "left_out": "The recordFault origin wrapper at the operationstore boundary, matching engine.records-* only on that type, and re-aimed ENOSPC tests (a store write against a capability error).",
  "pack": [
   "G1.5"
  ]
 },
 {
  "id": "X7-01",
  "severity": "Medium",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.12"
  ],
  "fates_in_010": [
   {
    "package": "P4.12",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP5.17"
    ]
   }
  ],
  "left_out": "010 keeps P4.12 and so carries the port-vocabulary move by reference only. No 010 text states moving Capability, PlanInput, Execution and the other port types, updating the 32 importers, or the 'domains never import lifecycle' fitness test. Nothing in 010 or 009 carries the rest of the finding's fix: the inspection package split and one exported Runtime port replacing adminExecution and decisionProofs.",
  "pack": [
   "addition to WP5.17"
  ]
 },
 {
  "id": "X7-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.6"
  ],
  "fates_in_010": [
   {
    "package": "P2.6",
    "fate": "kept",
    "by": [
     "WP7.48"
    ]
   }
  ],
  "left_out": "The file-class half: 009's W6.10 deletes the unused file classes, and the finding's alternative was to give them constraints. WP7.48's text does not mention it.",
  "pack": []
 },
 {
  "id": "X7-04",
  "severity": "Medium",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "Delivered as a declared host-readiness chain (OD66), not 009's OrderingPolicy port. It lands in a phase 8 format window, so plans move and are not kept byte-identical as 009 intended.",
  "pack": []
 },
 {
  "id": "X7-05",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.13"
  ]
 },
 {
  "id": "X7-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P2.10"
  ],
  "fates_in_010": [
   {
    "package": "P2.10",
    "fate": "kept",
    "by": [
     "WP5.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP5.13"
  ]
 },
 {
  "id": "X7-07",
  "severity": "Low",
  "status": "disposition-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "The friction of the shrink-only comment ceiling for the lifecycle package is not evaluated.",
  "pack": [
   "not packed"
  ]
 },
 {
  "id": "X7-08",
  "severity": "Low",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.10"
  ],
  "fates_in_010": [
   {
    "package": "P4.10",
    "fate": "replaced",
    "by": [
     "WP8.38"
    ]
   }
  ],
  "left_out": "WP8.38's package text never names the composition rule. kubevirtAuthoredProviders and the networking requirement are not named, and the architecture.md:394 update or a named exception is not stated. The report does not say what declares the add-on-instance requirement after the rule leaves composition. It lands in phase 8.",
  "pack": []
 },
 {
  "id": "X7-09",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P4.12"
  ],
  "fates_in_010": [
   {
    "package": "P4.12",
    "fate": "absorbed",
    "by": [
     "WP3.3",
     "WP5.17"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP3.3"
  ]
 },
 {
  "id": "X8-02",
  "severity": "High",
  "status": "re-found",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.7"
  ],
  "fates_in_010": [
   {
    "package": "P5.7",
    "fate": "absorbed",
    "by": [
     "WP8.3",
     "WP8.7"
    ]
   }
  ],
  "left_out": "WP8.3 and WP8.7 do not say that status and history show the incarnation, and there is no fold test for operation records. The gap and its warning stay until phase 8.",
  "pack": []
 },
 {
  "id": "X8-06",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.10"
  ],
  "fates_in_010": [
   {
    "package": "P5.10",
    "fate": "kept",
    "by": [
     "WP9.13"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP9.13"
  ]
 },
 {
  "id": "X8-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.2"
  ],
  "fates_in_010": [
   {
    "package": "P3.2",
    "fate": "amended",
    "by": [
     "WP7.10",
     "WP4.19"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP4.19"
  ]
 },
 {
  "id": "X9-02",
  "severity": "Medium",
  "status": "in-plan-text",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "",
  "pack": []
 },
 {
  "id": "X9-04",
  "severity": "Medium",
  "status": "named-in-010",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [],
  "fates_in_010": [],
  "left_out": "A store-level record of the purge itself, outside the purged context, is not planned. It stays deferred under O32/OD79, as the 009 disposition said.",
  "pack": []
 },
 {
  "id": "X9-08",
  "severity": "Low",
  "status": "package-only",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P3.9",
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P3.9",
    "fate": "kept",
    "by": [
     "WP7.34"
    ]
   },
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "",
  "pack": [
   "addition to WP7.34"
  ]
 },
 {
  "id": "X9-09",
  "severity": "Low",
  "status": "partly-carried",
  "holds_at_b98fa0e18": "yes",
  "audit_009_packages": [
   "P5.1"
  ],
  "fates_in_010": [
   {
    "package": "P5.1",
    "fate": "kept",
    "by": [
     "WP8.16"
    ]
   }
  ],
  "left_out": "Tamper evidence itself: a chain of journal events with its head in the registry, the head digest in exports, tombstones and terminal events, and the byte-identity check on earlier receipts. 009 already left these out of P5.1, and 010 carries that unchained journal without comment.",
  "pack": [
   "not packed"
  ]
 }
]
```

</details>
