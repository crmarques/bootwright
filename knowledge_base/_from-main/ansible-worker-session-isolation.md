# A cancelled Ansible run leaves workers or commands running

The pinned ansible-core task worker starts its own session. A signal to the
playbook's process group therefore misses its workers and the modules and
commands they spawned, and a parent-death `SIGKILL` of the playbook process
alone leaves session-isolated workers behind.

How [`controller_supervisor.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_supervisor.py)
closes it:

- The supervisor and its playbook child are Linux child subreapers
  (`PR_SET_CHILD_SUBREAPER`), so orphans are adopted and walked.
- The runner stops a run by signaling the outer supervisor. The supervisor
  walks and kills its descendants until none runs and the tree lock is free, then
  exits with its own proven status. The runner kills the process group only
  after the supervisor exits or past its own bound. A zombie thread-group
  leader whose other threads run is still walked.
- If the supervisor is `SIGKILL`ed (an OOM kill, for instance), the surviving
  playbook child receives parent-death `SIGUSR2`, kills its own descendants and
  exits. The handler is installed before arming the signal and the original
  parent is checked again afterward, which closes the startup race.
- `SIGUSR2` is used because the Ansible `TaskQueueManager` replaces `SIGTERM`
  and `SIGINT` handlers and does not replace `SIGUSR2`.
- A controller-setup child stays unbound so an acknowledged native transaction
  can finish.

The process boundary is owned by [the controller spec](../../specs/base/controller.md).
A test must start the pinned Ansible with a disposable command, kill the supervisor
and prove that the worker, module and command processes ended, and that ordinary
completion still passes. A test environment that denies Unix IPC may skip the
native case; that skip is not qualification.
