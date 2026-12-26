# A stopped or cut call leaves processes or private files behind

- **Rules:** CALLS-10, CALLS-16, CALLS-18, CALLS-22, BUILD-16
- **Source:** "tried" means on Fedora 44 as a normal account, with Go 1.26. The rest was
  seen in runs of the old code or read where a link says so.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/controller_supervisor.py`

## A signal to the process group does not reach everything

- A child that starts its own session (`setsid`) or its own process group is not in the
  group of the call. Programs that put themselves into the background do this: daemons,
  `ssh -f`, the monitor of a podman container. They live on after `SIGTERM` and
  `SIGKILL` to the group (seen). Tried: when the parent ended, all 4 detached children
  stayed.
- `Pdeathsig` sends its signal when the **thread** that started the child ends, not when
  the process ends ([Go issue 27505](https://go.dev/issue/27505)). Go ends threads. Lock
  the goroutine to its thread as long as the child runs.
- A grandchild that keeps standard output open makes `Cmd.Wait` in Go wait for ever. Set
  `WaitDelay`.
- The kernel can kill the supervisor and not its child when the memory is used up.
- Nothing on the controller ends a command on another host. It goes on after `ssh` was
  killed.

## Two ways that find every process

| Way | How | State |
| --- | --- | --- |
| A cgroup for each call | Start the child in it (`UseCgroupFD`), write `1` to `cgroup.kill`, wait until `cgroup.procs` is empty. After a crash, the next command can still empty it. | Tried: nothing was left. **Not tried** as `root` below `sudo`, on RHEL 9 and 10, and in a container, where `/sys/fs/cgroup` is often read-only |
| A supervisor as child subreaper (`PR_SET_CHILD_SUBREAPER`) | It adopts orphans, walks its descendants and kills until none runs | The old code used it. It was about 400 lines. |

## Private files after a crash

Clean-up code does not run after `SIGKILL`. The old code put secret files into
`/dev/shm`, and after a kill they stayed there until the next start of the host. Put
them below one known folder, for example in `/run`, and let the next command empty it.

`/tmp` is in memory on Fedora, and `noexec` on some hardened hosts. Put no large image
and no program there.
