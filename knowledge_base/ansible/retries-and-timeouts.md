# A wait in Ansible retries once, never shrinks, or leaves a process behind

- **Rules:** ACCESS-51, PROTOCOL-5
- **Source:** observed with the pinned ansible-core 2.21; a later version is
  not checked
- **Code on main:** `ansible/ansible.cfg`, `internal/runner/ssh.go`

Every role that polls a hardware controller, a machine or a cluster meets
these. A wait written without the guards below fails at its first attempt with
a Jinja error instead of waiting.

- **`until` does not template the arguments again.** The arguments are templated
  once, before the retry loop. A remaining time written into `argv` is computed
  for the first attempt only. A wait that must shrink computes its bound inside
  each attempt, for example in an included file looped over a bounded list of
  attempt numbers.
- **`timeout:` ends the task, not the process of the module.**
  `command: sleep 25` with `timeout: 2` fails after two seconds, and the `sleep`
  still runs when the play ends. A task bounded this way must be safe to leave
  running.
- **GNU `timeout` through `command` reports the killed child as rc `-9`**, not
  `137`. Plain expiry is `124`. Classify a spent budget on `124` and `-9`. `-9`
  cannot be told from another kill.
- **An `until` that cannot be evaluated ends the task at once.** The expression
  runs over the result of every attempt, a failed one included, and an error
  becomes `An 'until' expression failed.` A failing module returns only its
  failure, so `result.power == 'Off'` has no `power`. Write
  `(result.power | default('')) == 'Off'`. Then a failed attempt spends one
  attempt, and when the attempts run out the task fails with the message of the
  module.
- **`failed_when: false` decides a poll that runs out.** The result is `ok` and
  `failed: false`, with `attempts` and the `msg` of the module. So the play goes
  on after an exhausted wait, unless a separate task reads the registered result
  and fails. That task can stand outside `no_log` and name the account, the
  address, the budget and the exit status. See [no_log and censored
  results](no-log-and-censored-results.md).
- **SSH `retries` repeats the whole command.** The `retries` of the connection
  plugin (`ANSIBLE_SSH_RETRIES`, default 0) wraps `_run`, which sends the module
  again whenever `ssh` exits 255. 255 means "cannot connect", or "the session
  dropped after the command started", or the own 255 of the remote command. An
  effect that is not idempotent can then run twice. Keep it at 0.
- **`ConnectionAttempts` of OpenSSH repeats only the TCP connect.** It is the
  safe place for a connect retry.
