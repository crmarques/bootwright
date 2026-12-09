"""A lifecycle supervisor dies with its invocation and takes its whole tree.

Either supervisor ends its whole tree when it is terminated. The seams stand in
for prctl, /proc and signal delivery, so the decisions hold without privilege;
real runs prove main() arms the parent-death signal in lifecycle mode only.
The real runs use the controller Python and its Linux pidfd support.
"""

from __future__ import annotations

import os
import signal
import subprocess
import sys
import time

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    controller_supervisor as supervisor,
)


class Prctl:
    """Records each prctl call, also in a shared log when given one, and
    answers with a fixed result."""

    def __init__(self, result=0, log=None):
        self.result = result
        self.calls = []
        self.log = log

    def __call__(self, *arguments):
        self.calls.append(arguments)
        if self.log is not None:
            self.log.append(("prctl",) + arguments)
        return self.result


def parent(pid, log):
    """A getppid answering pid that records each call in a shared log."""

    def getppid():
        log.append("getppid")
        return pid

    return getppid


class Installer:
    """Records the handler installed for each signal."""

    def __init__(self):
        self.handlers = {}

    def __call__(self, signum, handler):
        self.handlers[signum] = handler


class Tree:
    """A process table under a child subreaper: a killed process's children
    are reparented to the supervisor, as the kernel does."""

    def __init__(self, parents, ancestry=(42,), spawn=None, unkillable=(), log=None, holders=(), terminable=()):
        self.holders = set(holders)
        self.terminable, self.terminated = dict(terminable), []
        self.released = []
        self.table = dict(parents)
        self.ancestry = list(ancestry)
        self.spawn = dict(spawn or {})
        self.unkillable = set(unkillable)
        self.killed, self.groups, self.ended = [], [], None
        self.now = 0.0
        self.log = [] if log is None else log

    def getpid(self):
        return 100

    def getppid(self):
        self.log.append("getppid")
        # Each call reads the next recorded parent; the last one persists.
        return self.ancestry.pop(0) if len(self.ancestry) > 1 else self.ancestry[0]

    def getpgrp(self):
        return 100

    def parents(self):
        for pid, end in list(getattr(self, "spawn_end", {}).items()):
            if self.now >= end and pid in self.table:
                del self.table[pid]
                for child, parent in list(self.table.items()):
                    if parent == pid:
                        self.table[child] = 100
        return dict(self.table)

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds

    def reap(self):
        pass

    def release_tree(self, descriptor):
        self.released.append(descriptor)
        return "probe"

    def tree_free(self, probe):
        assert probe == "probe"
        return not any(pid in self.table for pid in self.holders)

    def kill(self, pid, signum, parent):
        # A process reparented since the snapshot is spared this pass, as the
        # pidfd check spares it; the next pass reads its new parent.
        if pid in self.table and self.table[pid] != parent:
            return
        if signum == signal.SIGTERM:
            # A terminable process ends that many seconds after its SIGTERM.
            self.terminated.append((pid, self.now))
            if pid in self.terminable:
                self.spawn_end = getattr(self, "spawn_end", {})
                self.spawn_end[pid] = self.now + self.terminable[pid]
            return
        assert signum == signal.SIGKILL
        self.killed.append(pid)
        if pid in self.spawn:
            # A fork that completed just before the kill landed.
            self.table[self.spawn.pop(pid)] = pid
        if pid in self.unkillable or pid not in self.table:
            return
        del self.table[pid]
        for child, parent in list(self.table.items()):
            if parent == pid:
                self.table[child] = 100

    def killpg(self, group, signum):
        self.groups.append((group, signum, sorted(self.killed)))

    def end(self, status):
        self.ended = status


# The supervisor 100 runs ansible-playbook 101, whose worker 102 moved into a
# session of its own and runs module 103. Process 200 belongs to someone else.
TREE = {101: 100, 102: 101, 103: 102, 200: 1}

SETTINGS = supervisor.Supervision(lifecycle=True, tree_lock=5, bound=5.0, grace=0.0)


class Flags:
    """Stands in for sys.flags with the two flags the supervisor reads."""

    def __init__(self, isolated, dont_write_bytecode):
        self.isolated = isolated
        self.dont_write_bytecode = dont_write_bytecode


def test_only_the_isolated_controller_venv_runs_the_supervisor():
    venv, base = "/var/lib/bootwright/controller/install/runtimes/abc", "/usr"
    assert supervisor.controller_runtime(Flags(1, 1), venv, base)
    assert not supervisor.controller_runtime(Flags(0, 1), venv, base)
    assert not supervisor.controller_runtime(Flags(1, 0), venv, base)
    # The OS interpreter itself, outside any venv, is refused.
    assert not supervisor.controller_runtime(Flags(1, 1), base, base)


def test_the_supervisor_pins_no_import_path():
    with open(supervisor.__file__, encoding="utf-8") as stream:
        source = stream.read()
    assert "sys.path" not in source
    assert "no_site" not in source


def test_only_the_lifecycle_runner_ties_the_supervisor_to_its_invocation():
    argv = ["-c", "--lifecycle", "--tree-lock", "5", "--termination", "5", "-i", "inventory.json", "apply.yml"]
    assert supervisor.supervision(argv) == supervisor.Supervision(True, 5, 5.0, 0.0)
    assert argv == ["-c", "-i", "inventory.json", "apply.yml"]
    argv = ["-c", "--tree-lock", "5", "--termination", "2.5", "--grace", "180", "-i", "--lifecycle", "setup.yml"]
    assert supervisor.supervision(argv) == supervisor.Supervision(False, 5, 2.5, 180.0)
    assert argv == ["-c", "-i", "--lifecycle", "setup.yml"]


@pytest.mark.parametrize("argv", [
    ["-c", "--lifecycle", "-i", "inventory.json", "apply.yml"],
    ["-c", "--tree-lock", "5", "-i", "inventory.json", "apply.yml"],
    ["-c", "--termination", "5", "-i", "inventory.json", "apply.yml"],
    ["-c", "--tree-lock", "1", "--termination", "5", "apply.yml"],
    ["-c", "--tree-lock", "5", "--termination", "0", "apply.yml"],
    ["-c", "--tree-lock", "5", "--termination", "5", "--grace", "-1", "apply.yml"],
])
def test_a_supervisor_without_its_tree_lock_or_bound_refuses_to_start(argv):
    with pytest.raises(ValueError):
        supervisor.supervision(argv)


def test_the_parent_death_signal_is_armed_before_the_parent_is_rechecked():
    # A check before the arming misses a parent that dies between the two,
    # and that parent sends no signal either.
    log = []
    assert supervisor.parent_guarded(
        Prctl(log=log), parent(42, log), 42, signal.SIGTERM
    )
    assert log == [("prctl", 1, int(signal.SIGTERM), 0, 0, 0), "getppid"]
    log = []
    assert supervisor.bind_child(Prctl(log=log), parent(100, log), 100, Installer(), SETTINGS)
    assert log == [("prctl", 36, 1, 0, 0, 0), ("prctl", 1, int(signal.SIGUSR2), 0, 0, 0), "getppid"]
    # The supervisor records its parent before arming, then re-checks it.
    log = []
    supervisor.guard_parent(Prctl(log=log), Tree(TREE, log=log), Installer(), SETTINGS)
    assert log == ["getppid", ("prctl", 1, int(signal.SIGTERM), 0, 0, 0), "getppid"]
    # A parent that died before the signal was armed sends none: only the
    # re-check sees it, as a new parent.
    assert not supervisor.parent_guarded(Prctl(), lambda: 1, 42, signal.SIGTERM)
    assert not supervisor.parent_guarded(Prctl(-1), lambda: 42, 42, signal.SIGTERM)


def test_parent_death_kills_every_descendant_then_ends_proven():
    tree, installer = Tree(TREE), Installer()
    supervisor.guard_parent(Prctl(), tree, installer, SETTINGS)
    assert tree.killed == [] and tree.ended is None
    installer.handlers[signal.SIGTERM](signal.SIGTERM, None)
    # The worker in its own session and its module are gone before the
    # supervisor ends; nothing outside the tree is touched.
    assert sorted(tree.killed) == [101, 102, 103]
    assert 200 not in tree.killed and 100 not in tree.killed
    assert tree.ended == supervisor.PROVEN


def test_a_parent_that_died_before_arming_ends_the_tree_at_once():
    tree = Tree(TREE, ancestry=(42, 1))
    supervisor.guard_parent(Prctl(), tree, Installer(), SETTINGS)
    assert sorted(tree.killed) == [101, 102, 103]
    assert tree.ended == supervisor.PROVEN


def test_a_child_forked_during_termination_is_found_on_the_next_pass():
    tree = Tree(TREE, spawn={103: 104})
    supervisor.terminate(tree, SETTINGS)
    assert sorted(tree.killed) == [101, 102, 103, 104] and tree.ended == supervisor.PROVEN


def test_termination_is_bounded_when_a_descendant_cannot_die_yet():
    tree = Tree(TREE, unkillable={103})
    supervisor.terminate(tree, SETTINGS._replace(bound=2.5))
    assert 2.5 <= tree.now < 2.6


def test_a_sweep_past_its_bound_reports_its_tree_unproven():
    # A process started through subprocess with close_fds holds no tree
    # lock, so a sweep that passes its bound proves nothing ended: the
    # supervisor exits with its own status and leaves the group kill to the
    # runner, which reads the effect as not proven ended, never canceled.
    for tree in (Tree(TREE, unkillable={103}), Tree(TREE, holders={300})):
        tree.table.setdefault(300, 1)
        supervisor.terminate(tree, SETTINGS)
        assert tree.ended == supervisor.UNPROVEN == 124
        assert tree.groups == []
    tree = Tree(TREE)
    supervisor.terminate(tree, SETTINGS)
    assert tree.ended == supervisor.PROVEN


def test_a_proven_sweep_ends_with_its_own_status_and_never_signals_itself():
    # A supervisor killed by SIGKILL, such as by the OOM killer, proves
    # nothing, so a proven sweep must not end that way: it signals no group
    # holding itself and exits with a status no other end of it shares.
    tree = Tree(TREE)
    supervisor.terminate(tree, SETTINGS)
    assert tree.groups == [] and 100 not in tree.killed
    assert tree.ended == supervisor.PROVEN
    assert supervisor.PROVEN not in (supervisor.UNPROVEN, 125, 128 + signal.SIGKILL)


@pytest.mark.parametrize("child, status", [
    (0, 0), (2, 2), (supervisor.UNPROVEN, supervisor.UNPROVEN), (supervisor.PROVEN, 1), (-signal.SIGKILL, 137),
])
def test_only_a_sweep_exits_with_the_proven_status(child, status):
    assert supervisor.child_status(child) == status


def test_termination_releases_its_own_copy_of_the_tree_lock_first():
    tree = Tree(TREE)
    supervisor.terminate(tree, SETTINGS._replace(tree_lock=7))
    assert tree.released == [7]


def test_termination_sweeps_until_the_tree_lock_is_free():
    # Process 300 outside the parent chains, such as a thread group whose
    # leader read as gone, still holds the lock: the sweep keeps going, so
    # the group kill waits for the bound rather than reading the tree ended.
    tree = Tree(TREE, holders={300})
    tree.table[300] = 1
    supervisor.terminate(tree, SETTINGS)
    assert tree.now >= SETTINGS.bound
    tree = Tree(TREE, holders={103})
    supervisor.terminate(tree, SETTINGS)
    assert tree.now < 0.1 and sorted(tree.killed) == [101, 102, 103] and tree.ended == supervisor.PROVEN


def test_descendants_follow_parent_chains_from_the_root_only():
    assert supervisor.descendants(100, TREE) == {101, 102, 103}
    assert supervisor.descendants(102, TREE) == {103}
    assert supervisor.descendants(100, {}) == set()


def test_running_parents_reads_proc_and_skips_what_runs_nothing(tmp_path):
    stats = {
        "10": b"10 (ansible-playbook) S 1 10 10 0",
        "11": b"11 (a) S (b)) R 10 10 10 0",
        "12": b"12 (python3) Z 10 10 10 0",
        "13": b"13 (python3) X 10 10 10 0",
        "15": b"15 (python3) Z 10 10 10 0",
    }
    for name, stat in stats.items():
        (tmp_path / name).mkdir()
        (tmp_path / name / "stat").write_bytes(stat)
    (tmp_path / "12" / "task" / "12").mkdir(parents=True)
    (tmp_path / "15" / "task" / "15").mkdir(parents=True)
    (tmp_path / "15" / "task" / "16").mkdir()
    (tmp_path / "14").mkdir()
    (tmp_path / "self").mkdir()
    # 15 is a zombie leader whose thread 16 still runs.
    assert supervisor.running_parents(str(tmp_path)) == {10: 1, 11: 10, 15: 10}


def test_the_playbook_child_dies_with_its_supervisor():
    prctl, installer = Prctl(), Installer()
    assert supervisor.bind_child(prctl, lambda: 100, 100, installer, SETTINGS)
    # The inherited handler would end the supervisor's own tree from the child.
    assert installer.handlers[signal.SIGTERM] == signal.SIG_DFL
    assert callable(installer.handlers[signal.SIGUSR2])
    assert prctl.calls == [(36, 1, 0, 0, 0), (1, int(signal.SIGUSR2), 0, 0, 0)]
    assert not supervisor.bind_child(Prctl(), lambda: 1, 100, Installer(), SETTINGS)


def test_only_a_lifecycle_playbook_child_is_bound_and_an_orphan_never_loads_ansible():
    ended, prctl, installer = [], Prctl(), Installer()
    supervisor.enter_child(SETTINGS, prctl, lambda: 100, 100, installer, ended.append)
    assert prctl.calls == [(36, 1, 0, 0, 0), (1, int(signal.SIGUSR2), 0, 0, 0)]
    assert installer.handlers[signal.SIGTERM] == signal.SIG_DFL
    assert callable(installer.handlers[signal.SIGUSR2])
    assert ended == []
    # Its supervisor died before the binding: the child ends before Ansible.
    supervisor.enter_child(SETTINGS, Prctl(), lambda: 1, 100, Installer(), ended.append)
    assert ended == [125]
    # A controller child is never bound, whatever became of its supervisor,
    # but it drops the supervisor's termination handler.
    ended, prctl, installer = [], Prctl(), Installer()
    supervisor.enter_child(SETTINGS._replace(lifecycle=False), prctl, lambda: 1, 100, installer, ended.append)
    assert prctl.calls == []
    assert installer.handlers == {signal.SIGTERM: signal.SIG_DFL}
    assert ended == []


PLAYBOOK = r"""
import importlib.util, os, sys, time, types
source, record = sys.argv.pop(1), sys.argv.pop(1)
module = types.ModuleType("ansible.cli.playbook")
def playbook():
    if os.fork() == 0:
        os.setsid()
        task = os.fork()
        if task == 0:
            time.sleep(600)
            os._exit(0)
        with open(record, "a") as stream:
            stream.write("%d %d %d\n" % (os.getppid(), os.getpid(), task))
        time.sleep(600)
        os._exit(0)
    time.sleep(600)
module.main = playbook
sys.modules["ansible.cli.playbook"] = module
spec = importlib.util.spec_from_file_location("controller_supervisor_run", source)
implementation = importlib.util.module_from_spec(spec)
spec.loader.exec_module(implementation)
implementation.main()
"""

INVOCATION = r"""
import fcntl, os, subprocess, sys, tempfile, time
lock = tempfile.TemporaryFile()
fcntl.flock(lock, fcntl.LOCK_EX)
os.dup2(lock.fileno(), 9)
lock.close()
child = subprocess.Popen(sys.argv[1:], start_new_session=True, pass_fds=(9,))
os.close(9)
print(child.pid, flush=True)
time.sleep(600)
"""

# The runner's own options: the tree lock the invocation holds at descriptor 9
# and gives up once the supervisor starts, and the termination bound.
RUNNER = ["--tree-lock", "9", "--termination", "5"]


SETTLE = 30


def running(pid):
    try:
        with open("/proc/%d/stat" % pid, "rb") as stream:
            stat = stream.read()
    except OSError:
        return False
    return stat[stat.rfind(b")") + 2 :][:1] not in (b"Z", b"X")


def kill_invocation(invocation, _signum):
    invocation.kill()
    invocation.wait()


def signal_supervisor(signum):
    return lambda _invocation, pid: os.kill(pid, signum)


def stopped_tree_runs(tmp_path, marker, stop, watched, settle):
    """Run a supervisor whose worker left its session under an invocation,
    stop it with stop(invocation, supervisor pid), and report whether the
    supervisor, playbook, worker and task each still run once the watched ones
    have ended or settle seconds pass. A tree expected to end is given SETTLE
    seconds, a bound its processes outlast by sleeping far longer, so a loaded
    host delays the end and only a tree that never empties fails."""
    record = tmp_path / "record"
    record.touch()
    command = [sys.executable, "-I", "-B", "-c", PLAYBOOK]
    command += [supervisor.__file__, str(record)] + marker + RUNNER
    invocation = subprocess.Popen(
        [sys.executable, "-I", "-c", INVOCATION] + command, stdout=subprocess.PIPE
    )
    with invocation.stdout:
        pids = [int(invocation.stdout.readline())]
    try:
        deadline = time.monotonic() + SETTLE
        while record.read_text().count("\n") < 1 and time.monotonic() < deadline:
            time.sleep(0.02)
        pids += [int(value) for value in record.read_text().split()]
        assert len(pids) == 4, "the supervised tree did not start"
        stop(invocation, pids[0])
        deadline = time.monotonic() + settle
        while any(running(pids[i]) for i in watched) and time.monotonic() < deadline:
            time.sleep(0.02)
        return [running(pid) for pid in pids]
    finally:
        invocation.kill()
        invocation.wait()
        for pid in filter(running, pids):
            os.kill(pid, signal.SIGKILL)


LINUX = pytest.mark.skipif(not os.path.isdir("/proc/self"), reason="needs /proc")


ALL = range(4)


@LINUX
def test_a_killed_invocation_takes_its_lifecycle_supervisor_tree(tmp_path):
    runs = stopped_tree_runs(tmp_path, ["--lifecycle"], kill_invocation, ALL, SETTLE)
    assert runs == [False] * 4


@LINUX
def test_a_terminated_lifecycle_supervisor_ends_its_tree(tmp_path):
    # The lifecycle runner cancels and refuses this way, not by a group kill,
    # which never reaches the worker in its own session.
    stop = signal_supervisor(signal.SIGTERM)
    assert stopped_tree_runs(tmp_path, ["--lifecycle"], stop, ALL, SETTLE) == [False] * 4


@LINUX
def test_a_killed_lifecycle_supervisor_leaves_no_playbook_worker_or_task(tmp_path):
    # The surviving playbook receives the parent-death signal and owns the
    # orphaned worker and task even after their session separation.
    stop = signal_supervisor(signal.SIGKILL)
    runs = stopped_tree_runs(tmp_path, ["--lifecycle"], stop, ALL, SETTLE)
    assert runs == [False] * 4


@LINUX
def test_a_controller_supervisor_outlives_its_invocation(tmp_path):
    # Acknowledgement gating, not parent death, stops a controller run: its
    # authorized native transaction must be able to finish.
    assert stopped_tree_runs(tmp_path, [], kill_invocation, ALL, 1) == [True] * 4


@LINUX
def test_a_terminated_controller_supervisor_ends_its_tree(tmp_path):
    # The controller runner cancels this way before a native transaction is
    # authorized, so a worker in its own session ends with the tree.
    stop = signal_supervisor(signal.SIGTERM)
    assert stopped_tree_runs(tmp_path, [], stop, ALL, SETTLE) == [False] * 4


@LINUX
def test_a_controller_playbook_outlives_its_killed_supervisor(tmp_path):
    stop = signal_supervisor(signal.SIGKILL)
    runs = stopped_tree_runs(tmp_path, [], stop, (1,), 1)
    assert runs == [False, True, True, True]


def test_a_playbook_refuses_if_it_cannot_reap_orphaned_workers():
    prctl, installer = Prctl(result=-1), Installer()
    assert not supervisor.bind_child(prctl, lambda: 100, 100, installer, SETTINGS)
    assert prctl.calls == [(36, 1, 0, 0, 0)]
    assert signal.SIGUSR2 not in installer.handlers


def test_the_surviving_playbook_installs_its_handler_before_arming_parent_death():
    events = []

    def installed(signum, callback):
        events.append(("handler", signum, callable(callback)))

    assert supervisor.bind_child(Prctl(log=events), parent(100, events), 100, installed, SETTINGS)
    handler = events.index(("handler", signal.SIGUSR2, True))
    armed = events.index(("prctl", 1, int(signal.SIGUSR2), 0, 0, 0))
    assert handler < armed < events.index("getppid")


ZOMBIE_LEADER = r"""
import ctypes, os, sys, threading, time
record = sys.argv[1]
def adopt():
    child = os.fork()
    if child == 0:
        time.sleep(600)
        os._exit(0)
    with open(record + ".partial", "w") as stream:
        stream.write("%d %d" % (os.getpid(), child))
    os.rename(record + ".partial", record)
    time.sleep(600)
threading.Thread(target=adopt, daemon=False).start()
while not os.path.exists(record):
    time.sleep(0.01)
ctypes.CDLL(None).syscall(60, 0)
"""


def state(pid):
    with open("/proc/%d/stat" % pid, "rb") as stream:
        stat = stream.read()
    return stat[stat.rfind(b")") + 2 :][:1]


@LINUX
def test_a_zombie_leader_with_live_threads_and_their_children_are_swept(tmp_path):
    # The leader's main thread exits alone: the leader reads Z while a thread
    # it started still runs and holds the group's descriptors, and the child
    # that thread forked names the group as its parent.
    record = tmp_path / "record"
    process = subprocess.Popen([sys.executable, "-I", "-c", ZOMBIE_LEADER, str(record)])
    child = None
    try:
        deadline = time.monotonic() + SETTLE
        while not record.exists() and time.monotonic() < deadline:
            time.sleep(0.02)
        leader, child = (int(value) for value in record.read_text().split())
        while state(leader) != b"Z" and time.monotonic() < deadline:
            time.sleep(0.02)
        assert state(leader) == b"Z"
        parents = supervisor.running_parents()
        assert parents.get(leader) == os.getpid() and parents.get(child) == leader
        assert {leader, child} <= supervisor.descendants(os.getpid(), parents)
    finally:
        process.kill()
        process.wait()
        if child is not None and running(child):
            os.kill(child, signal.SIGKILL)


def test_a_declared_grace_sends_sigterm_before_the_kill():
    # The module 103 ends 2 seconds after its SIGTERM, as a firmware step does
    # once its ForceOff is polled; the kill waits for it within the grace.
    tree = Tree(TREE, terminable={101: 0, 102: 0, 103: 2.0})
    supervisor.terminate(tree, SETTINGS._replace(grace=180.0))
    assert sorted(pid for pid, _at in tree.terminated) == [101, 102, 103]
    assert all(at == 0.0 for _pid, at in tree.terminated)
    assert 2.0 <= tree.now < 2.1 and tree.killed == []
    assert tree.groups == [] and tree.ended == supervisor.PROVEN


def test_a_grace_ends_in_the_kill_when_it_passes():
    tree = Tree(TREE)
    supervisor.terminate(tree, SETTINGS._replace(grace=3.0))
    assert tree.now >= 3.0 and sorted(tree.killed)[:3] == [101, 102, 103]


def test_no_grace_kills_at_once():
    tree = Tree(TREE)
    supervisor.terminate(tree, SETTINGS)
    assert tree.terminated == [] and tree.now < 0.1


def test_parent_death_never_waits_for_a_grace():
    graced = SETTINGS._replace(grace=180.0)
    # The runner's stop: the parent is still the original one.
    tree, installer = Tree(TREE), Installer()
    supervisor.guard_parent(Prctl(), tree, installer, graced)
    installer.handlers[signal.SIGTERM](signal.SIGTERM, None)
    assert tree.terminated
    # The parent died: the supervisor was reparented, and nothing waits.
    tree, installer = Tree(TREE, ancestry=(42, 42, 1)), Installer()
    supervisor.guard_parent(Prctl(), tree, installer, graced)
    installer.handlers[signal.SIGTERM](signal.SIGTERM, None)
    assert tree.terminated == [] and tree.now < 0.1
    # A parent dead before arming, and the playbook child's binding, neither.
    tree = Tree(TREE, ancestry=(42, 1))
    supervisor.guard_parent(Prctl(), tree, Installer(), graced)
    assert tree.terminated == []


def test_a_second_stop_signal_never_reenters_termination():
    # A re-entered sweep would release descriptor 5 again, which the first
    # sweep's own /proc reads may by then have reused.
    for guard in ("parent", "termination"):
        tree, installer = Tree(TREE), Installer()
        if guard == "parent":
            supervisor.guard_parent(Prctl(), tree, installer, SETTINGS)
        else:
            supervisor.guard_termination(tree, installer, SETTINGS)
        installer.handlers[signal.SIGTERM](signal.SIGTERM, None)
        installer.handlers[signal.SIGTERM](signal.SIGTERM, None)
        assert tree.released == [5]


def test_a_kill_reaches_only_the_process_its_parent_still_names():
    # The sweep signals through a pidfd and only while the process still
    # names the parent its snapshot read, so a reused process ID is spared.
    child = subprocess.Popen(["sleep", "30"])
    try:
        supervisor.System.kill(child.pid, signal.SIGKILL, os.getpid() + 1)
        time.sleep(0.1)
        assert child.poll() is None
        supervisor.System.kill(child.pid, signal.SIGKILL, os.getpid())
        assert child.wait(timeout=5) == -signal.SIGKILL
    finally:
        child.kill()
        child.wait()
