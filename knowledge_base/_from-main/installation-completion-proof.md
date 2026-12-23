# A managed installation looks hung, or completes on weaker evidence

Symptom: `apply` sits on one row for minutes while the machine already shows a
login prompt, so the operator interrupts it. The next `apply` resolves the step
from an observation in seconds. The install contract is in
[managed OS](../../specs/base/os.md); the implementation is
[`roles/managedos_install_anaconda`](../../ansible/collections/ansible_collections/bootwright/core/roles/managedos_install_anaconda/tasks/apply.yml).

Four defects cost time, and each can recur in any waiting step:

1. **A row that names a check while it performs a wait.** A group labelled as an
   assertion held a long poll of the guest agent, and another wait sat inside a
   step described as "insert the image and boot". A healthy install could not be
   told from a hang. Give each wait its own presentation group
   (`await-installation`, `await-machine` in `apply.yml`), and have the group
   bracket exactly the wait it names. A bounded wait says it is waiting, because
   elapsed time alone cannot tell it from a hang.
2. **A proof that could never run.** A task dereferenced `.content` on a fact that
   was already a string, so the one task proving the fleet account can log in
   raised and never completed. It went unnoticed because only the observation
   path ever completed an installation. Run the proof on the apply path in a test.
3. **An observation that resolved a completed apply on weaker evidence.** The
   observation and the apply share one validator, but the observation gathered no
   reachability fact, so an interrupted apply resolved to `done` without proof the
   machine was usable. The observation must gather every fact the validator
   reads. It runs the same reachability probe with a single-attempt budget
   (`observe.yml`), and a machine that holds its marker but has not answered yet
   validates as partial, so the verb converges (sshd finishes starting after the
   identity channel answers).
4. **A poll that never returned early.** A `loop` around a dynamic
   `include_tasks`, with a `when` on a fact an iteration publishes, ran every
   iteration, every time, and so always took the whole budget before succeeding.
   A dynamic include expands its loop before the first iteration runs, so a
   fact one iteration publishes cannot gate the next.

Rules:

- Put a poll in `retries` and `until` on the task that does the reading
  (`identity.yml` does), where Ansible's own loop returns on the first success.
  The caller owns the budget, defaulting to one attempt so a pre-boot read and an
  observation take the answer that is already true.
- `until` with `failed_when: false` survives exhaustion, so the give-up path must
  be an explicit task reading the registered result. See
  [retries and timeouts](ansible-retries-and-timeouts.md).
- A hidden task still owes a reason. A probe whose command line names a
  credential keeps `no_log`, while the refusal beside it names the account, the
  address, the budget and the exit status, none of which is secret
  ([no_log](ansible-no-log-output.md)).
