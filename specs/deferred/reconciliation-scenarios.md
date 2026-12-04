# Reconciliation scenarios beyond the admitted ones

This page holds the design of apply scenarios that change a realized object,
which no slice has delivered. Each one needs its own owner decision and named
slice. [State reconciliation](../state-reconciliation.md#lifecycle-unit) owns
the admitted scenarios, and
[adding an apply scenario](../state-reconciliation.md#adding-an-apply-scenario)
the places a new one plugs into. The
[change route](../project.md#design-priorities-and-non-goals), taking an object
back with `destroy --from-stage`, editing the input and applying again, is the
supported way to change an object that exists
([D298](../milestones/backlog.md#d298)).

## Direction for scenarios that change a realized object

The owner's direction of 2026-11-24 ([D288](../milestones/backlog.md#d288)) is
that a later scenario, such as changing one attribute of a realized object and
applying the change, builds on the [staged destroy](../state-reconciliation.md#staged-destroy)'s
pairing of every apply step with one destroy step: each destroy step
states its inverse, identity follows the creation of an effect, and an
admission classifies the fresh plan against what the context owns and refuses
by default.

[D298](../milestones/backlog.md#d298) (8) and (19) settle the first two cases:
once fields declare their class, an edit that changes only fields no step
reads settles with no step, and the restoring apply refuses an edit that no
step carries out ([B2086](../milestones/m1.md#b2086)). An edit of a field a step
reads goes through the change route. Updates to native fields in place and
successors over a paused apply each need a separate admission decision and
exit evidence. An edit of fields no step reads does not wait for the
[context ownership](context-ownership.md) identity (D298 (9)).

## Recipe: one more CephPool over a completed apply

The worked case is the smallest useful one: a completed apply realized a Ceph
cluster and its pools, and the operator adds one `CephPool`.

1. **Decision and slice.** Record a decision and name a slice. The change
   narrows a safety refusal, which the
   [scope rules](../milestones.md#scope-rules) reserve to a named slice, and it
   adds a day-2 operation the
   [project scope](../project.md#design-priorities-and-non-goals) excludes
   until one is explicitly defined.
2. **Prerequisites.** Each is its own item and lands first:
   - Ceph owner and FSID derive from a lineage id instead of the owning
     apply's id ([B79](../milestones/m2.md#b79)), a creation identity kept
     apart from the context's ownership identity
     ([B568](../milestones/backlog.md#b568)). Without it the second apply
     derives another FSID and the cluster's evidence reads as foreign.
   - Pool and client requests stop embedding the cluster request
     ([B577](../milestones/backlog.md#b577)), so `Compare` reports exactly
     one added block and every other block the same.
   - A retention rule bounds the operations a lineage keeps
     ([B258](../milestones/backlog.md#b258)).
3. **Spec.** Add one row to the
   [state machine](../state-reconciliation.md#state-machine): a completed
   apply under a changed input whose delta adds only admitted objects
   registers an additive apply over the lineage. Add the matching
   `stateMachineRows` case and the guard placement in the same commit as the
   code.
4. **Code at the one branch.** The scenario extends the additive admission
   path in `decision.go` and `additive.go`: it admits an added object only
   when its capability implements `DeltaAdmitter`, and it edits
   `TestApplyAdmitsOnlyItsFiveScenarios`.
5. **Proof.** Before admitting, the slice requires `diff --observe` to read the
   pool's cluster blocks present on the host; records alone never prove the
   cluster is still the one the frozen plan realized.
6. **Diff.** No change: `diff` already reports the new pool as `plan: added`.

## Design rules

Each rule becomes a test the reviving slice names.

1. **Identity is lineage-stable.** A scenario that registers a second apply
   over realized Ceph state first derives the Ceph owner and FSID from a
   lineage id
   ([bootstrap identity](../ceph.md#bootstrap-identity-and-continuation)); until
   then that scenario is refused.
2. **Requests embed only what gates them.** Adding one pool moves no sibling's
   digest, and editing the cluster moves every pool's. Part of the embedding is
   load-bearing: the OSD host count gates the pool size. A scenario that edits
   a shared parent first narrows the embedding.
3. **Evidence stays proof-shaped.** Observation for comparison uses its own
   read-only projection port, which reads the evidence the observation
   returned: the Ceph pool projection reads a pool's applications, autoscale,
   quotas, minimum size and size from that proof evidence by design
   ([B600](../milestones/m2.md#b600)). Widening proof evidence moves digests and
   turns in-flight operations into cross-build continuations.
4. **Observation stays outside compilation.** Diff and delta are composing
   services over the compile port and an observation port; the compiler keeps
   no application dependency
   ([compiler boundary](../api.md#compiler-boundary)).
5. **Compare canonical forms.** Comparison uses the schema's canonical form
   projected onto the fields a capability observes. `Value.Equal`
   (`api/v1alpha1/value.go`) compares desired with desired and keeps its
   positional list equality
   ([defaults and effective state](../api.md#defaults-normalization-and-effective-state)).
6. **Secrets render as references.** Each kind projects through an
   allow-list, and open maps keep only declared keys
   ([sensitive material](../security.md#sensitive-material)).
7. **Reads follow the lock rule.** A comparison read takes the shared reader
   hold of
   [storage, locking and publication](../contexts.md#storage-locking-and-publication).
8. **Seams need a present consumer.** Build a seam only where a consumer exists
   now: `diff` consumes `Compare`, and the additive apply consumes admission
   through `DeltaAdmitter`. Any further scenario stays on this page until a
   named slice and a decision promote it.
9. **Realized but undeclared objects stay visible.** A changed input over a
   completed apply can leave realized objects no longer declared. `diff`
   lists them; `status` builds its rows from the compiled catalog only
   (`internal/reconciliation/lifecycle/status.go`) until
   [B578](../milestones/backlog.md#b578) builds them from the union of
   declared and realized objects. A scenario never assumes the catalog lists
   everything it owns.

## What not to do

- **No amendment without a named slice and a decision.** A spec row, a
  `stateMachineRows` case or a guard placement changes only inside the slice
  that admits its scenario, together with the code.
- **Never treat settled as proof of equality.** What a settled apply attests
  is owned by
  [comparing desired and real state](../state-reconciliation.md#comparing-desired-and-real-state);
  a scenario never reuses it as evidence that real state equals desired
  state.
- **Never widen proof evidence.** A field a comparison needs enters a
  projection ([B600](../milestones/m2.md#b600) to
  [B605](../milestones/backlog.md#b605)), never a capability's proof
  evidence or its content digest.
- **No converter.** A scenario's durable-format move refuses earlier records
  and names the remedy; it adds no compatibility reader.
- **No widening of the default.** A capability without `DeltaAdmitter`, an
  object change other than an admitted addition, and any input that no
  longer compiles keep the changed-input refusal.
