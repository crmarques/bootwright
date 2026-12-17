# An Ansible wait retries once, never shrinks or kills its process

Observed with the pinned ansible-core 2.21 (`scripts/tools/ansible-requirements.txt`).
A later patch is unverified. Every collection role that polls follows the rules
below, and the runner's SSH arm sets its retry policy by the last one.

- **`until` does not re-template arguments.** The task's arguments are
  templated once before the retry loop. A remaining time written into `argv` is
  computed for the first attempt only. A wait that must shrink computes its bound
  inside each attempt, for example in an included file looped over bounded
  attempt numbers.
- **`timeout:` ends the task, not the module's process.** `command: sleep 25`
  with `timeout: 2` fails after two seconds and the `sleep` is still running when
  the play ends. A task bounded this way must be safe to leave running.
- **GNU `timeout` through `command` reports the killed child as rc `-9`**, not
  `137`. Plain expiry is `124`. Classify a spent budget on `124` and `-9`, and
  note that `-9` cannot be told from another kill.
- **An unevaluable `until` ends the task at once.** The expression runs over
  every attempt's result, a failed one included, and an evaluation error becomes
  `An 'until' expression failed.` A failing module returns only its failure, so
  `result.power == 'Off'` has no `power`. Write
  `(result.power | default('')) == 'Off'`: a failed attempt then spends one
  attempt, and when the attempts run out the task fails with the module's own
  message.
- **`failed_when: false` decides a poll that runs out.** The result is `ok`,
  `failed: false`, with `attempts` and the module's `msg`. That lets a hidden task
  hand its refusal to a separate step outside `no_log`. See
  [no_log and censored output](ansible-no-log-output.md).
- **SSH `retries` retries the whole command.** The connection plugin's
  `retries` (`ANSIBLE_SSH_RETRIES`, default 0) wraps `_run`, which sends the
  module again whenever ssh exits 255, and 255 means both "cannot connect" and
  "the session dropped after the command started", or the remote command's own 255.
  A non-idempotent effect can run twice. Keep it at 0
  ([`ansible.cfg`](../../ansible/ansible.cfg) sets none). OpenSSH's
  `ConnectionAttempts` repeats only the TCP connect, and the runner's SSH
  client carries it ([`ssh.go`](../../internal/runner/ssh.go)).

A Redfish or cluster wait written without these guards fails at its first
attempt with a Jinja error instead of waiting. The owning rules are the
runner's process boundary in [the controller spec](../../specs/base/controller.md)
and [no secrets in output](../../specs/cli/output.md#outside-text-and-secrets).
