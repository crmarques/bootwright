"""Invocation-local child supervision for authorized controller actions."""

from __future__ import annotations

import collections
import ctypes
import fcntl
import os
import signal
import sys
import time

PR_SET_PDEATHSIG = 1
PR_SET_CHILD_SUBREAPER = 36

# Only the lifecycle runner passes this marker, ahead of the playbook
# arguments. A controller run never does: its authorized native transaction
# outlives the invocation, so nothing ties its supervisor to the invocation's
# death. Its supervisor still ends its whole tree on PARENT_DEATH, which the
# controller runner sends only before a native transaction is authorized.
LIFECYCLE = "--lifecycle"

# Either runner passes the descriptor of the execute's tree lock and the bound
# of this supervisor's termination sweep, ahead of the playbook arguments. The
# runner kills the group only past that bound, so nothing here repeats it.
TREE_LOCK = "--tree-lock"
TERMINATION = "--termination"

# A step with a last safe effect declares a stop grace: on the runner's stop
# every descendant is sent SIGTERM and given that long before the kill.
GRACE = "--grace"

# The signal a lifecycle supervisor receives when its invocation dies, and the
# one either runner sends to stop a supervisor's tree. The Go lifecycle runner
# arms the same signal before exec, which covers this process's startup.
PARENT_DEATH = signal.SIGTERM
PLAYBOOK_PARENT_DEATH = signal.SIGUSR2

# The status of a supervisor whose sweep passed its bound before it proved the
# tree ended. A process started through subprocess with close_fds holds no tree
# lock, so the runner reads this as an effect not proven ended, never canceled.
UNPROVEN = 124

# The status of a supervisor whose sweep proved its tree ended, and the only
# end of a stopped supervisor the runner reads as proven. A supervisor killed
# by a signal, such as the OOM killer's SIGKILL, mid-sweep proves nothing, so a
# proven sweep never ends by signalling a group that holds itself.
PROVEN = 123

Supervision = collections.namedtuple("Supervision", "lifecycle tree_lock bound grace")


def supervision(argv):
    """Consume the runner's leading options; ansible-playbook never sees them.

    The tree lock and the termination bound are required: a supervisor that
    cannot prove its tree ended, or that would sweep for a bound of its own,
    refuses to start.
    """
    lifecycle, tree_lock, bound, grace = False, None, None, 0.0
    while argv[1:2]:
        option = argv[1]
        if option == LIFECYCLE:
            lifecycle = True
            del argv[1]
        elif option in (TREE_LOCK, TERMINATION, GRACE) and len(argv) > 2:
            value = argv[2]
            del argv[1:3]
            if option == TREE_LOCK:
                tree_lock = int(value)
            elif option == TERMINATION:
                bound = float(value)
            else:
                grace = float(value)
        else:
            break
    if tree_lock is None or tree_lock < 3 or bound is None or bound <= 0 or grace < 0:
        raise ValueError("the runner passed no tree lock or termination bound")
    return Supervision(lifecycle, tree_lock, bound, grace)


def parent_guarded(prctl, getppid, parent, signum):
    """Arm the parent-death signal, then prove the original parent still lives.

    A parent that died before the signal was armed sends none, so only the
    re-check closes that window.
    """
    if prctl(PR_SET_PDEATHSIG, int(signum), 0, 0, 0) != 0:
        return False
    return getppid() == parent


def descendants(root, parents):
    """Every process whose parent chain reaches root, from {pid: parent}."""
    children = {}
    for pid, parent in parents.items():
        children.setdefault(parent, []).append(pid)
    found, pending = set(), [root]
    while pending:
        for pid in children.get(pending.pop(), ()):
            if pid not in found:
                found.add(pid)
                pending.append(pid)
    return found


def running_parents(proc="/proc"):
    """{pid: parent} of every process still running.

    A zombie runs nothing unless it is a thread-group leader whose other
    threads still run: they hold the group's descriptors, its children name
    the group as their parent, and a kill of the group ends them.
    """
    parents = {}
    for name in os.listdir(proc):
        if not name.isdigit():
            continue
        try:
            with open(proc + "/" + name + "/stat", "rb") as stream:
                stat = stream.read()
        except OSError:
            continue
        # The command name is parenthesized and may hold anything, so the state
        # and the parent are read after its last closing parenthesis.
        fields = stat[stat.rfind(b")") + 1 :].split()
        if len(fields) < 2 or fields[0] == b"X":
            continue
        if fields[0] == b"Z" and not live_threads(proc + "/" + name):
            continue
        parents[int(name)] = int(fields[1])
    return parents


def parent_of(pid, proc="/proc"):
    """The parent /proc names for pid now, or None once it is gone."""
    try:
        with open("%s/%d/stat" % (proc, pid), "rb") as stream:
            stat = stream.read()
    except OSError:
        return None
    fields = stat[stat.rfind(b")") + 1 :].split()
    return int(fields[1]) if len(fields) > 1 else None


def live_threads(process):
    """Whether a zombie leader's thread group still lists another thread."""
    try:
        threads = os.listdir(process + "/task")
    except OSError:
        return False
    return any(thread != os.path.basename(process) for thread in threads)


def release_tree(descriptor):
    """Close this process's own copy of the tree lock, keeping a probe of it.

    The probe is a separate open of the same file, so it holds nothing.
    """
    try:
        probe = os.open("/proc/self/fd/%d" % descriptor, os.O_RDONLY | os.O_CLOEXEC)
    except OSError:
        probe = None
    try:
        os.close(descriptor)
    except OSError:
        pass
    return probe


def tree_free(probe):
    """Whether no process holds the tree lock; an unreadable lock is held."""
    if probe is None:
        return False
    try:
        fcntl.flock(probe, fcntl.LOCK_SH | fcntl.LOCK_NB)
    except OSError:
        return False
    fcntl.flock(probe, fcntl.LOCK_UN)
    return True


class System:
    """The process operations termination uses; tests substitute their own."""

    getpid = staticmethod(os.getpid)
    getppid = staticmethod(os.getppid)
    parents = staticmethod(running_parents)
    monotonic = staticmethod(time.monotonic)
    sleep = staticmethod(time.sleep)
    end = staticmethod(os._exit)
    release_tree = staticmethod(release_tree)
    tree_free = staticmethod(tree_free)

    @staticmethod
    def kill(pid, signum, parent):
        """Signal pid through a pidfd, and only while it still names the parent
        the sweep's snapshot read, so a reused process ID is never signaled."""
        try:
            descriptor = os.pidfd_open(pid)
        except OSError:
            return
        try:
            if parent_of(pid) == parent:
                signal.pidfd_send_signal(descriptor, signum)
        except OSError:
            pass
        finally:
            os.close(descriptor)

    @staticmethod
    def reap():
        """Collect every exited child, including orphans this subreaper inherited."""
        while True:
            try:
                descendant, _status = os.waitpid(-1, os.WNOHANG)
            except ChildProcessError:
                return
            if descendant == 0:
                return


def terminate(system, settings):
    """End the whole owned tree, then this supervisor with its own status.

    Ansible workers move into sessions of their own, beyond a group kill, but a
    child subreaper inherits every orphan, so each descendant stays in this
    process's tree until it is found and killed. Each pass kills what the last
    one left, including a child forked meanwhile. The tree has ended only once
    no descendant runs and no process holds the tree lock, or the bound passes.
    A declared grace first sends every descendant SIGTERM and waits for it, so
    a step's last safe effect, such as a firmware cycle's ForceOff, is sent.
    Every other member of this process's group is a descendant, so a proven
    sweep leaves none and exits PROVEN; a sweep that passes its bound proves
    nothing ended and exits UNPROVEN. Either way the runner kills the group.
    """
    own = system.getpid()
    probe = system.release_tree(settings.tree_lock)
    if settings.grace > 0:
        graced(system, own, probe, settings.grace)
    deadline = system.monotonic() + settings.bound
    while system.monotonic() < deadline:
        parents = system.parents()
        remaining = descendants(own, parents)
        if not remaining and system.tree_free(probe):
            system.end(PROVEN)
            return
        for pid in sorted(remaining):
            system.kill(pid, signal.SIGKILL, parents[pid])
        system.reap()
        system.sleep(0.01)
    system.end(UNPROVEN)


def graced(system, own, probe, grace):
    """Signal every descendant once, then reap until the tree ends or grace passes."""
    signaled = set()
    deadline = system.monotonic() + grace
    while system.monotonic() < deadline:
        parents = system.parents()
        remaining = descendants(own, parents)
        if not remaining and system.tree_free(probe):
            return
        for pid in sorted(remaining - signaled):
            system.kill(pid, signal.SIGTERM, parents[pid])
        signaled |= remaining
        system.reap()
        system.sleep(0.05)


def once(action):
    """A handler that runs action once; a signal during it is ignored, so the
    sweep never releases a descriptor number its own reads have reused."""
    started = []

    def handler(*_):
        if not started:
            started.append(True)
            action()

    return handler


def guard_termination(system, install, settings):
    """End the supervisor's whole tree when it receives PARENT_DEATH."""
    install(PARENT_DEATH, once(lambda: terminate(system, settings)))


def guard_parent(prctl, system, install, settings):
    """Tie a lifecycle supervisor to the invocation that started it."""
    parent = system.getppid()
    ungraced = settings._replace(grace=0.0)

    # The runner's stop and its death send the same signal; a dead parent
    # leaves this supervisor another, and nothing waits for a grace.
    stop = once(lambda: terminate(system, settings if system.getppid() == parent else ungraced))
    install(PARENT_DEATH, stop)
    if not parent_guarded(prctl, system.getppid, parent, PARENT_DEATH):
        stop()


def bind_child(prctl, getppid, supervisor, install, settings):
    """A surviving playbook reaps its workers when its supervisor is killed."""
    install(PARENT_DEATH, signal.SIG_DFL)
    if prctl(PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) != 0:
        return False
    install(PLAYBOOK_PARENT_DEATH, once(lambda: terminate(System(), settings._replace(grace=0.0))))
    return parent_guarded(prctl, getppid, supervisor, PLAYBOOK_PARENT_DEATH)


def enter_child(settings, prctl, getppid, supervisor, install, end):
    """Prepare the forked ansible-playbook child before Ansible loads.

    A lifecycle child is bound to its supervisor and ends at once if the
    supervisor is already gone. A controller child is left unbound, so an
    authorized native transaction it runs can finish, but it still drops the
    supervisor's termination handler, which would end the supervisor's tree
    from the child.
    """
    if not settings.lifecycle:
        install(PARENT_DEATH, signal.SIG_DFL)
    elif not bind_child(prctl, getppid, supervisor, install, settings):
        end(125)


def controller_runtime(flags, prefix, base_prefix):
    """Report whether the interpreter is the isolated controller venv.

    The venv's own site module supplies its packages, so isolation, no
    bytecode writes and a venv prefix are required and nothing pins the
    import path.
    """
    return bool(flags.isolated and flags.dont_write_bytecode and prefix != base_prefix)


def main():
    if not controller_runtime(sys.flags, sys.prefix, sys.base_prefix):
        raise RuntimeError("the isolated controller runtime is required")
    settings = supervision(sys.argv)
    libc = ctypes.CDLL(None, use_errno=True)
    libc.prctl.argtypes = [
        ctypes.c_int,
        ctypes.c_ulong,
        ctypes.c_ulong,
        ctypes.c_ulong,
        ctypes.c_ulong,
    ]
    libc.prctl.restype = ctypes.c_int
    if libc.prctl(PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) != 0:
        os._exit(125)
    if settings.lifecycle:
        guard_parent(libc.prctl, System(), signal.signal, settings)
    else:
        guard_termination(System(), signal.signal, settings)
    supervisor = os.getpid()
    child = os.fork()
    if child == 0:
        enter_child(
            settings, libc.prctl, os.getppid, supervisor, signal.signal, os._exit
        )
        try:
            # This controller-only supervisor deliberately invokes the pinned CLI.
            # pylint: disable=ansible-bad-module-import
            from ansible.cli.playbook import main

            # pylint: enable=ansible-bad-module-import

            # The SSH connection plugin finds its askpass helper beside
            # argv[0]. Use the pinned venv even with a minimal host PATH.
            sys.argv[0] = os.path.join(sys.prefix, "bin", "ansible-playbook")
            os.environ["PYTHONDONTWRITEBYTECODE"] = "1"
            main()
        except SystemExit as failure:
            os._exit(
                failure.code
                if isinstance(failure.code, int)
                else int(bool(failure.code))
            )
        except BaseException:
            os._exit(1)
        os._exit(0)
    status = 125
    while True:
        try:
            descendant, result = os.waitpid(-1, 0)
        except InterruptedError:
            continue
        except ChildProcessError:
            break
        if descendant == child:
            status = child_status(os.waitstatus_to_exitcode(result))
    os._exit(status)


def child_status(code):
    """The supervisor's own status for its playbook child's end.

    A child killed by a signal reads 128 plus its number. PROVEN is only a
    sweep's, so a child that exits with it reads as a plain failure.
    """
    if code < 0:
        return 128 - code
    return 1 if code == PROVEN else code


if __name__ == "__main__":
    main()
