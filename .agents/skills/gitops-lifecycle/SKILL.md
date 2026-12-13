---
name: gitops-lifecycle
description: Trace Bootwright provisioning, GitOps hand-off, day-2 changes, upgrade routes, retirement and disaster recovery across targets and ownership boundaries.
---

# GitOps lifecycle

Trace a concrete target, its dependencies and one affected consumer.
For each transition identify the writer, authorized input, durable evidence,
native observation and next action after interruption. Select relevant cases
from the [rehearsal](../../../PLAN.md#end-to-end-rehearsal) and the
[backlog](../../../BACKLOG.md).

| Case | Counterexample to check | Owner |
| --- | --- | --- |
| Provisioning | Select a single cluster with and without `--with-bindings`. Trace every extra goal to its reason. Exercise a local service with no remote Git. | [Scope](../../../specs/lifecycle/plan.md#scope) |
| Direct delivery | Fail transfer after freezing the direct writer. Resume the same adoption and check every UID. | [Direct delivery](../../../specs/gitops/engine.md#direct-delivery) |
| Bootstrap | The Git service depends on a VM whose host still needs a cluster add-on. Trace the full dependency chain before the first push. | [Engine](../../../specs/gitops/engine.md#the-bootstrap-set) |
| Hand-off | A root already watches the branch. Interrupt a prerequisite or move the head before activation. Verify child identity, pinned content and native readiness. | [Transfer](../../../specs/gitops/engine.md#the-hand-off) |
| Day 2 | Edit a shared template while Bootwright is offline. Check every affected target at the reviewed commits and confirm who can authorize publication. | [Compatibility](../../../specs/gitops/compatibility.md) |
| Retry | Change a dependency while an effect has an unknown outcome. Compare continuation with an explicit replan. | [Apply](../../../specs/lifecycle/apply.md) |
| Upgrade | Revert the Git target or replace the cluster. Trace the route endpoint, native identity and proof of completed transitions. | [Versions](../../../specs/gitops/versions.md) |
| Retirement | Narrow a selector with a shared credential still in use. Compare retain, detach and remove on the next rebuild. | [Destroy](../../../specs/lifecycle/destroy.md) |
| Recovery | A pending blueprint change and different child revisions survive a partition. Contrast a fresh rebuild with restoration of the verified point. | [State](../../../specs/lifecycle/state.md#disaster-recovery), [Git](../../../specs/gitops/git.md), [hand-off](../../../specs/gitops/engine.md#the-hand-off) |

For a recovery review, include the last independent copy, decryption access,
fencing, data restoration and a new blueprint change. Exercise a Git-only
change for transferred content after release. Distinguish a
tested outcome from an exercise that still needs a live environment.
