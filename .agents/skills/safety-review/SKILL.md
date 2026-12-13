---
name: safety-review
description: Review Bootwright effects that change privilege, secret custody, ownership evidence, destructive operations, trusted content or durable state. Use for adversarial checks before release or integration.
---

# Safety review

Start at the first irreversible or privileged action. Follow the inputs back
to their authority and the outputs through interruption, retry and retirement.
Use code inspection and isolated fixtures under [agent guidance](../../../AGENTS.md).

- **Authority.** Trace untrusted inputs to commands, paths, credentials and
  rendered resources. Try a changed package under the same identity, a
  redirected source and a proposed change to the checker itself. See
  [trust](../../../specs/trust/trust.md) and [publication](../../../specs/gitops/compatibility.md).
- **Identity.** Replace a resource under the same name between plan and action.
  For new allocations trace the approved request to the returned identity.
  Challenge it with an unrelated existing disk after a lost reply.
  Inspect the last ownership check, actual target set, consumer checks,
  authorization and handling of inconclusive evidence. For deletion,
  include implicit effects of cascading, finalizers and shared dependencies.
  See [safety](../../../specs/lifecycle/safety.md).
- **Custody.** Trace each secret through tooling, temporary files, process
  arguments, logs, errors, copies and backup. Use synthetic values. Test
  interruption between creating a replacement, migrating the last reader
  and revoking the old credential. Exercise expired fetch access and
  renewal of a CA under the same name with one consumer offline. See [secrets](../../../specs/trust/secrets.md).
- **Durability.** Interrupt before a remote result is recorded. Reopen state
  from the last durable write. Check how a second invocation distinguishes
  absence, incomplete work, foreign ownership and uncertainty. See
  [planning](../../../specs/lifecycle/plan.md) and [recovery](../../../specs/lifecycle/state.md).

Report the first unsafe action, the failing precondition, affected scope and
a concrete regression case. Separate confirmed failures from missing proof.
For an independent review, evaluate the changed paths directly before
comparing with the author's conclusions.
