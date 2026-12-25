---
name: safety-review
description: Review Bootwright changes for unsafe effects on privilege, secrets, ownership, destructive operations, trusted content or durable state, and trace bootstrap, hand-off to Git, day-2 changes, upgrades, retirement and disaster recovery. Use before landing such a change, or when asked for an adversarial review.
---

# Safety review

Start at the first action that needs privilege or cannot be undone. Follow its
inputs back to who allowed them, and its results forward through interruption,
repetition and removal. Read code and use isolated fixtures. Never use a live
system or a real credential.

Take only the questions that the change touches. When it is not clear whether a
party is trusted or a gap is accepted, read the
[threat model](../../../knowledge_base/operations/threat-model.md). A broken rule
is always a finding, also against somebody who is trusted there.

- **Authority** ([trust](../../../specs/trust/trust.md),
  [publication](../../../specs/gitops/compatibility.md)). Follow untrusted input
  to commands, paths, credentials and rendered resources. Try a changed package
  under the same identity, a redirected source, and a change to the check itself.
  Prove that no code of a package from outside the build runs before a person
  accepted it (TRUST-54). Ask for the reason of each `root` and `host` right
  (PROTOCOL-12).
- **Identity** ([safety](../../../specs/lifecycle/safety.md)). Replace a resource
  under the same name between plan and action. After a lost reply, offer an
  unrelated disk to a new allocation. Look at the last ownership check, the real
  set of targets, and what happens on no answer. For a deletion, include
  cascades, finalizers and shared dependencies.
- **Custody** ([secrets](../../../specs/trust/secrets.md),
  [rotation](../../../specs/trust/rotation.md)). Follow each secret through
  tools, temporary files, arguments, logs, errors, copies and backups. Stop
  between the new credential, the move of the last reader and the end of the old
  one. Renew a CA under the same name while one consumer is offline.
- **Durability** ([plan](../../../specs/lifecycle/plan.md),
  [recovery](../../../specs/lifecycle/recovery.md)). Stop before a remote result
  is recorded, and open the state again from the last durable write. The next run
  must tell apart absent, incomplete, foreign and unknown.

For a change that crosses a step of the life of a platform, also take its row
from the [lifecycle cases](lifecycle-cases.md).

Report the first unsafe action, the condition that fails, what it reaches and a
concrete case for a regression test. Keep apart confirmed failures and missing
proof. If you review the work of somebody else, form your own judgment on the
changed files before you read their conclusions.
