---
name: safety-review
description: Review Bootwright changes for unsafe effects on privilege, secrets, ownership, disks, deletion or records. Use before landing such a change, or when asked for an adversarial review.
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

- **Loss** ([safety](../../../specs/lifecycle/safety.md)). Which disk, machine, cluster
  or object can it write or delete? What proves right before the effect that it is the
  declared one? Swap a cable, a disk or an address between the plan and the effect.
- **Ownership.** Replace a thing under the same name. Let the product answer nothing,
  an error, an empty list. For a deletion, include what goes with it.
- **Secrets** ([secrets](../../../specs/trust/secrets.md)). Follow each one through
  arguments, environment, temporary files, events, errors, logs, Git and boot media.
- **Untrusted text.** Follow input values, answers of products and access logs to
  commands, paths and rendered files.
- **Interruption** ([build](../../../specs/lifecycle/build.md)). Kill it before and
  after each effect. Open the record again. The next command must tell absent, partial,
  foreign and unknown apart.
- **Advice.** Do literally what each error text says. What is lost, when the problem was
  only a wrong owner, a missing answer or a copied file?

Report the first unsafe action, the condition that fails, what it reaches and a concrete
case for a test. Keep apart confirmed failures and missing proof. Form your own judgment
on the files before you read the conclusions of the author.
