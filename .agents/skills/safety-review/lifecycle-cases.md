# Lifecycle cases

Take one real target, what it depends on and one consumer. For each transition
name who writes, which input allows it, what is recorded, what the product itself
shows, and what comes next after an interruption.

| Case | Try this | Rules |
| --- | --- | --- |
| Provisioning | Select one cluster, with and without `--with-bindings`. Find the reason of every extra goal. Take a local service without any remote Git. | [scope](../../../specs/lifecycle/apply.md#scope) |
| Direct delivery | Let the transfer fail after the direct writer is frozen. Continue the same transfer and check every UID. | [direct delivery](../../../specs/gitops/engine.md#direct-delivery) |
| Bootstrap | The Git server needs a machine whose host still waits for a cluster add-on. Follow the whole chain before the first push. | [bootstrap set](../../../specs/gitops/engine.md#the-bootstrap-set) |
| Hand-off | An engine watches the branch already. Interrupt a prerequisite, or move the head before the activation. | [hand-off](../../../specs/gitops/engine.md#the-hand-off) |
| Day 2 | Change a shared template while Bootwright is offline. Check every target at the reviewed commits, and who may publish. | [compatibility](../../../specs/gitops/compatibility.md) |
| Repetition | Change a dependency while the result of an effect is unknown. Compare `apply` with the new input and `operation resume` with the old one. | [apply](../../../specs/lifecycle/apply.md#continuing-unfinished-work) |
| Upgrade | Take the target in Git back, or replace the cluster. Follow the end of the route, the native identity and the proof of finished hops. | [versions](../../../specs/gitops/versions.md) |
| Retirement | Narrow a selector while a shared credential is still in use. Compare the dispositions at the next rebuild. | [retirement](../../../specs/lifecycle/retirement.md#dispositions), [destroy](../../../specs/lifecycle/destroy.md) |
| Recovery | A change of `blueprint` waits, and child revisions differ after a partition. Compare a rebuild with a restore of the verified point. | [recovery](../../../specs/lifecycle/recovery.md#freeze-and-activation) |

For a recovery, include the last independent copy, access to its key, the fence
against the former controller, the restore of data, and one new change of
`blueprint`. After the hand-off, make one change only in Git. Say which outcome
was tested and which still needs a live environment.
