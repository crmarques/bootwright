# A cancelled Ansible run leaves workers or commands running

- **Rules:** PROTOCOL-5, PROTOCOL-12, ARCHITECTURE-4, SAFETY-37
- **Source:** observed with the pinned ansible-core 2.21
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_supervisor.py`

A task worker of ansible-core starts its own session. So a signal to the
process group of the playbook misses the workers, and the modules and commands
that they started. A parent-death `SIGKILL` of the playbook process alone also
leaves those workers behind.

## How main closes it

- A supervisor and its playbook child are Linux child subreapers
  (`PR_SET_CHILD_SUBREAPER`). Orphans are then adopted, and can be walked.
- The runner stops a run by a signal to the outer supervisor. The supervisor
  walks and kills its descendants until none runs, then exits with its own
  proven status. The runner kills the process group only after the supervisor
  has exited, or past its own bound.
- A zombie thread-group leader whose other threads still run must be walked
  too.
- When the supervisor is killed with `SIGKILL` (an out-of-memory kill, for
  example), the playbook child receives parent-death `SIGUSR2`, kills its own
  descendants and exits.
- Install the handler before the parent-death signal is armed, and check the
  original parent again afterwards. This closes the race at startup.
- Use `SIGUSR2`: the `TaskQueueManager` of Ansible replaces the handlers of
  `SIGTERM` and `SIGINT`, and not that of `SIGUSR2`.
- A child that runs a transaction of host packages was left unbound, so that a
  started transaction can finish.

## What a test must show

Start the pinned Ansible with a disposable command, kill the supervisor, and
prove that the worker, module and command processes ended. Also prove that a
run that ends normally still passes. A test environment that denies Unix IPC
may skip this case; the skip proves nothing.
