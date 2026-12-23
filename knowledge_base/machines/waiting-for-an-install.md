# An install looks hung, or counts as done on weak proof

- **Rules:** OS-45, OS-48
- **Source:** seen on the old code
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/roles/managedos_install_anaconda/tasks/apply.yml`

Symptom: `apply` stays on one row for minutes while the machine already shows a
login prompt. The operator interrupts it, and the next `apply` settles the step
from an observation in seconds.

Each of these defects can come back in any step that waits:

- **A wait hides behind another name.** A long poll of the guest agent ran in a
  group named as a check. A healthy install could not be told from a hang. Give
  each wait its own shown step, and say that it is waiting.
- **A proof that could never run.** A task read `.content` of a value that was
  already a string, so the proof of the login raised on every apply. Nobody saw
  it, because only the observation had ever completed an install. Run the proof
  of the apply path in a test.
- **The observation accepted less than the apply.** Both used one check, but
  the observation did not gather the fact about reachability. So an interrupted
  apply became `done` without proof that the machine was usable. The
  observation must gather every fact that the check reads.
- **The guest agent answers before `sshd`.** A machine that holds its owner
  mark but does not yet answer over SSH is `partial`, not failed.
- **An Ansible loop that never ends early.** A `loop` around a dynamic
  `include_tasks`, with a `when` on a fact that an iteration publishes, ran
  every iteration and used the whole time budget before it succeeded. A dynamic
  include expands its loop before the first iteration runs. Put the poll in
  `retries` and `until` on the task that reads, where the loop returns at the
  first success.
