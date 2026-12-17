"""The host lock helper: exclusion refuses busy naming the holder, liveness is a held lock and never an age."""

import errno
import fcntl
import os
import pathlib
import signal
import subprocess
import sys
import threading
import time

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, host_lock

NAME = "x.lock"


@pytest.fixture
def root(tmp_path):
    return str(tmp_path / "locks")


HOLDER = """
import importlib.util, sys, time
spec = importlib.util.spec_from_file_location("host_lock", sys.argv[1])
host_lock = importlib.util.module_from_spec(spec)
spec.loader.exec_module(host_lock)
root, name, label, seconds, liveness = sys.argv[2:]
if liveness == "1":
    host_lock.hold(name, label, root=root)
    print("ready", flush=True)
    time.sleep(float(seconds))
else:
    with host_lock.exclusive(name, label, root=root):
        print("ready", flush=True)
        time.sleep(float(seconds))
"""


@pytest.fixture
def children():
    started = []
    yield started
    for child in started:
        child.kill()
        child.wait()
        child.stdout.close()


def holder_process(children, root, name, label, seconds=60.0, liveness=False):
    """A process that holds the lock for seconds and says so once it does."""
    child = subprocess.Popen([sys.executable, "-I", "-c", HOLDER, host_lock.__file__, root, name, label, str(seconds), "1" if liveness else "0"],
                             stdout=subprocess.PIPE)
    children.append(child)
    assert child.stdout.readline() == b"ready\n", "the child never took the lock"
    return child


def test_an_exclusive_lock_refuses_busy_naming_its_holder(root, children):
    holder_process(children, root, NAME, "context a / block b")
    with pytest.raises(host_lock.Busy) as refused:
        with host_lock.exclusive(NAME, "other", root=root):
            raise AssertionError("a held lock was taken")
    assert refused.value.holder == "context a / block b"
    assert refused.value.name == NAME


def test_an_exclusive_lock_waits_within_its_bound_then_refuses(root, children):
    holder_process(children, root, NAME, "slow", seconds=60.0)
    begun = time.monotonic()
    with pytest.raises(host_lock.Busy):
        with host_lock.exclusive(NAME, "other", wait=0.3, root=root):
            raise AssertionError("a held lock was taken")
    assert time.monotonic() - begun >= 0.3
    assert time.monotonic() - begun < 5


def test_an_exclusive_lock_released_within_its_bound_is_taken(root, children):
    holder_process(children, root, NAME, "brief", seconds=0.2)
    with host_lock.exclusive(NAME, "other", wait=10.0, root=root):
        assert host_lock.probe(NAME, root=root) == "held"
    assert host_lock.probe(NAME, root=root) == "free"


def test_an_exclusive_lock_is_free_again_after_its_block(root):
    with host_lock.exclusive(NAME, "first", root=root):
        with pytest.raises(host_lock.Busy) as refused:
            host_lock.hold(NAME, "second", root=root)
        assert refused.value.holder == "first"
    descriptor = host_lock.hold(NAME, "second", root=root)
    os.close(descriptor)


def test_a_lock_whose_holder_died_is_free(root, children):
    child = holder_process(children, root, NAME, "doomed", liveness=True)
    assert host_lock.probe(NAME, root=root) == "held"
    child.send_signal(signal.SIGKILL)
    child.wait()
    assert host_lock.probe(NAME, root=root) == "free"
    with host_lock.exclusive(NAME, "after", root=root):
        pass


def test_a_live_holder_is_held_whatever_the_age(root, children):
    holder_process(children, root, NAME, "old", liveness=True)
    thirty_days = time.time() - 30 * 86400
    os.utime(os.path.join(root, NAME), (thirty_days, thirty_days))
    assert host_lock.probe(NAME, root=root) == "held"
    with pytest.raises(host_lock.Busy):
        host_lock.hold(NAME, "other", root=root)


DETACH = ("import subprocess, sys\n"
          "child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)'], close_fds=False, start_new_session=True,\n"
          "                         stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)\n"
          "print(child.pid)\n")


def detached_child(pass_fds):
    """Run a bounded child that leaves a descendant sleeping, and return that descendant's pid."""
    result = bounded_process.run([sys.executable, "-I", "-c", DETACH], environment={"PATH": "/usr/bin:/bin"}, session=False, pass_fds=pass_fds)
    assert result.code == 0
    return int(result.stdout)


def test_an_inherited_liveness_lock_outlives_its_taker(root):
    descriptor = host_lock.hold(NAME, "run", inherit=True, root=root)
    child = detached_child((descriptor,))
    try:
        os.close(descriptor)
        assert host_lock.probe(NAME, root=root) == "held"
    finally:
        os.kill(child, signal.SIGKILL)
    deadline = time.monotonic() + 5
    while host_lock.probe(NAME, root=root) != "free" and time.monotonic() < deadline:
        time.sleep(0.05)
    assert host_lock.probe(NAME, root=root) == "free"


def test_a_child_started_without_pass_fds_does_not_keep_the_lock(root):
    descriptor = host_lock.hold(NAME, "run", inherit=True, root=root)
    child = detached_child(())
    try:
        os.close(descriptor)
        assert host_lock.probe(NAME, root=root) == "free"
    finally:
        os.kill(child, signal.SIGKILL)


def test_a_liveness_lock_is_not_inherited_by_default(root):
    descriptor = host_lock.hold(NAME, "run", root=root)
    child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"], close_fds=False)
    try:
        os.close(descriptor)
        assert host_lock.probe(NAME, root=root) == "free"
    finally:
        child.kill()
        child.wait()


def test_a_released_lock_leaves_no_label_and_a_busy_holder_without_one_is_unknown(root):
    with host_lock.exclusive(NAME, "first", root=root):
        assert pathlib.Path(root, NAME).read_bytes() == b"first"
    assert pathlib.Path(root, NAME).read_bytes() == b""
    descriptor = host_lock.hold(NAME, "second", root=root)
    assert pathlib.Path(root, NAME).read_bytes() == b"second"
    host_lock.release(descriptor)
    assert pathlib.Path(root, NAME).read_bytes() == b""
    raw = os.open(os.path.join(root, NAME), os.O_RDWR)
    try:
        fcntl.flock(raw, fcntl.LOCK_EX | fcntl.LOCK_NB)
        with pytest.raises(host_lock.Busy) as refused:
            host_lock.hold(NAME, "third", root=root)
    finally:
        os.close(raw)
    assert refused.value.holder == "" and str(refused.value) == "host lock %s is held" % NAME


def test_a_probe_in_flight_does_not_refuse_a_hold(root, monkeypatch):
    os.close(host_lock.hold(NAME, "prepare", root=root))
    real = fcntl.flock
    calls = []

    def probed(descriptor, operation):
        calls.append(operation)
        if len(calls) == 1:
            raise BlockingIOError(errno.EAGAIN, "a probe holds the lock for an instant")
        return real(descriptor, operation)

    monkeypatch.setattr(host_lock.fcntl, "flock", probed)
    descriptor = host_lock.hold(NAME, "winner", root=root)
    monkeypatch.undo()
    host_lock.release(descriptor)
    assert len(calls) == 2


def test_a_lock_lost_to_more_races_than_the_bound_is_retried_while_the_wait_lasts(root, monkeypatch):
    os.close(host_lock.hold(NAME, "prepare", root=root))
    real = host_lock.names_inode
    calls = []

    def racing(root_fd, name, descriptor):
        calls.append(name)
        return len(calls) > host_lock.LOST_RACES + 4 and real(root_fd, name, descriptor)

    monkeypatch.setattr(host_lock, "names_inode", racing)
    with host_lock.exclusive(NAME, "patient", wait=5.0, root=root):
        pass
    calls.clear()
    with pytest.raises(host_lock.Busy):
        with host_lock.exclusive(NAME, "impatient", root=root):
            raise AssertionError("a lock lost in every race was taken")
    assert len(calls) == host_lock.LOST_RACES


def test_an_unlinked_lock_is_never_held_twice(root, monkeypatch):
    os.close(host_lock.hold(NAME, "prepare", root=root))
    path = os.path.join(root, NAME)
    rival = []
    real = fcntl.flock
    calls = []

    def racing(descriptor, operation):
        calls.append(operation)
        if len(calls) == 1:
            os.unlink(path)
            second = os.open(path, os.O_RDWR | os.O_CREAT | os.O_CLOEXEC, 0o600)
            rival.append(second)
            real(second, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return real(descriptor, operation)

    monkeypatch.setattr(host_lock.fcntl, "flock", racing)
    try:
        with pytest.raises(host_lock.Busy):
            host_lock.hold(NAME, "loser", root=root)
    finally:
        monkeypatch.undo()
        for descriptor in rival:
            os.close(descriptor)
    assert len(calls) >= 2


def test_a_lock_unlinked_with_no_other_taker_is_taken_on_the_new_file(root, monkeypatch):
    os.close(host_lock.hold(NAME, "prepare", root=root))
    real = fcntl.flock
    calls = []

    def racing(descriptor, operation):
        calls.append(operation)
        if len(calls) == 1:
            os.unlink(os.path.join(root, NAME))
        return real(descriptor, operation)

    monkeypatch.setattr(host_lock.fcntl, "flock", racing)
    descriptor = host_lock.hold(NAME, "winner", root=root)
    monkeypatch.undo()
    try:
        assert os.fstat(descriptor).st_ino == os.stat(os.path.join(root, NAME)).st_ino
        assert host_lock.probe(NAME, root=root) == "held"
    finally:
        os.close(descriptor)


def test_a_symlinked_or_foreign_lock_refuses_unsafe(root, tmp_path, monkeypatch):
    os.close(host_lock.hold("seed.lock", "seed", root=root))
    target = tmp_path / "target"

    os.symlink(target, os.path.join(root, "link.lock"))
    for taker in (lambda: host_lock.hold("link.lock", "a", root=root), lambda: host_lock.probe("link.lock", root=root),
                  lambda: host_lock.retire("link.lock", root=root)):
        with pytest.raises(host_lock.Unsafe) as refused:
            taker()
        assert refused.value.reason == "lock-unsafe"
    assert not target.exists()

    plain = pathlib.Path(root) / "plain.lock"
    plain.write_bytes(b"")
    plain.chmod(0o600)
    os.link(plain, os.path.join(root, "second.lock"))
    for name in ("plain.lock", "second.lock"):
        with pytest.raises(host_lock.Unsafe) as refused:
            host_lock.hold(name, "a", root=root)
        assert refused.value.reason == "lock-unsafe"

    open_mode = pathlib.Path(root) / "open.lock"
    open_mode.write_bytes(b"")
    open_mode.chmod(0o644)
    with pytest.raises(host_lock.Unsafe) as refused:
        host_lock.hold("open.lock", "a", root=root)
    assert refused.value.reason == "lock-unsafe"

    fifo = os.path.join(root, "fifo.lock")
    os.mkfifo(fifo, 0o600)
    with pytest.raises(host_lock.Unsafe) as refused:
        host_lock.hold("fifo.lock", "a", root=root)
    assert refused.value.reason == "lock-unsafe"

    other = os.geteuid() + 1
    with monkeypatch.context() as foreign:
        foreign.setattr(host_lock.os, "geteuid", lambda: other)
        with pytest.raises(host_lock.Unsafe) as refused:
            host_lock.hold("seed.lock", "a", root=root)
        assert refused.value.reason == "root-unsafe"


def _refusal_thread(taker):
    outcome = []

    def call():
        try:
            taker()
        except host_lock.Unsafe as refused:
            outcome.append(refused.reason)

    thread = threading.Thread(target=call, daemon=True)
    thread.start()
    return thread, outcome


def test_a_fifo_is_refused_as_lock_unsafe_without_hanging(root):
    os.close(host_lock.hold("seed.lock", "seed", root=root))
    fifo = os.path.join(root, "fifo.lock")
    os.mkfifo(fifo, 0o600)
    for kind, taker in (("probe", lambda: host_lock.probe("fifo.lock", root=root)), ("retire", lambda: host_lock.retire("fifo.lock", root=root))):
        thread, outcome = _refusal_thread(taker)
        thread.join(5)
        if thread.is_alive():
            os.close(os.open(fifo, os.O_WRONLY))
            thread.join(5)
            pytest.fail("%s hung on a FIFO" % kind)
        assert outcome == ["lock-unsafe"], kind
    assert os.path.exists(fifo)


@pytest.mark.skipif(os.geteuid() == 0, reason="root reads any directory")
def test_an_unreadable_root_propagates_its_os_error(tmp_path):
    closed = tmp_path / "closed"
    closed.mkdir(mode=0o700)
    closed.chmod(0)
    try:
        with pytest.raises(PermissionError):
            host_lock.probe(NAME, root=str(closed))
    finally:
        closed.chmod(0o700)


def test_an_unsafe_root_refuses_and_creates_nothing(tmp_path):
    shared = tmp_path / "shared"
    shared.mkdir()
    shared.chmod(0o755)
    for taker in (lambda: host_lock.hold(NAME, "a", root=str(shared)), lambda: host_lock.probe(NAME, root=str(shared)),
                  lambda: host_lock.retire(NAME, root=str(shared))):
        with pytest.raises(host_lock.Unsafe) as refused:
            taker()
        assert refused.value.reason == "root-unsafe"
    assert list(shared.iterdir()) == []

    real = tmp_path / "real"
    real.mkdir(mode=0o700)
    link = tmp_path / "link"
    link.symlink_to(real)
    with pytest.raises(host_lock.Unsafe) as refused:
        host_lock.hold(NAME, "a", root=str(link))
    assert refused.value.reason == "root-unsafe"
    assert list(real.iterdir()) == []

    plain = tmp_path / "file"
    plain.write_bytes(b"")
    with pytest.raises(host_lock.Unsafe) as refused:
        host_lock.hold(NAME, "a", root=str(plain))
    assert refused.value.reason == "root-unsafe"


def test_a_missing_root_is_created_private(root):
    os.close(host_lock.hold(NAME, "a", root=root))
    assert os.stat(root).st_mode & 0o777 == 0o700
    assert os.stat(os.path.join(root, NAME)).st_mode & 0o777 == 0o600


def test_probe_creates_nothing(root, tmp_path):
    assert host_lock.probe(NAME, root=root) == "absent"
    assert not os.path.exists(root)
    os.mkdir(root, 0o700)
    assert host_lock.probe(NAME, root=root) == "absent"
    assert os.listdir(root) == []


def test_probe_answers_free_for_an_unheld_file_and_leaves_it(root):
    os.close(host_lock.hold(NAME, "gone", root=root))
    assert host_lock.probe(NAME, root=root) == "free"
    assert os.listdir(root) == [NAME]


def test_the_holder_label_is_written_bounded_and_read_back(root):
    with host_lock.exclusive(NAME, "a" * 256, root=root):
        assert pathlib.Path(root, NAME).read_bytes() == b"a" * 256
    for label in ("a" * 257, "line\nbreak", "café", b"bytes", None):
        with pytest.raises(ValueError):
            host_lock.hold(NAME, label, root=root)
    pathlib.Path(root, NAME).write_bytes(b"x" * 300)
    descriptor = os.open(os.path.join(root, NAME), os.O_RDONLY)
    try:
        assert host_lock.holder_of(descriptor) == ""
    finally:
        os.close(descriptor)


def test_a_new_holder_replaces_the_previous_label(root):
    with host_lock.exclusive(NAME, "a much longer first label", root=root):
        pass
    with host_lock.exclusive(NAME, "short", root=root):
        assert pathlib.Path(root, NAME).read_bytes() == b"short"


def test_retire_removes_only_a_free_lock(root, children):
    assert host_lock.retire(NAME, root=root) is False
    holder_process(children, root, NAME, "busy", liveness=True)
    with pytest.raises(host_lock.Busy) as refused:
        host_lock.retire(NAME, root=root)
    assert refused.value.holder == "busy"
    assert os.path.exists(os.path.join(root, NAME))
    children[-1].send_signal(signal.SIGKILL)
    children[-1].wait()
    assert host_lock.retire(NAME, root=root) is True
    assert not os.path.exists(os.path.join(root, NAME))
    assert host_lock.probe(NAME, root=root) == "absent"


def test_retire_leaves_a_lock_file_that_replaced_the_one_it_holds(root, monkeypatch):
    os.close(host_lock.hold(NAME, "prepare", root=root))
    path = os.path.join(root, NAME)
    real = fcntl.flock

    def replacing(descriptor, operation):
        result = real(descriptor, operation)
        os.unlink(path)
        os.close(os.open(path, os.O_RDWR | os.O_CREAT, 0o600))
        return result

    monkeypatch.setattr(host_lock.fcntl, "flock", replacing)
    assert host_lock.retire(NAME, root=root) is False
    monkeypatch.undo()
    assert os.path.exists(path)


def test_a_name_is_never_a_path(root):
    for name in ("../x.lock", "/etc/x.lock", "x", "X.lock", "a/b.lock", ".lock", "x.lock\n", "", None, "a" * 64 + ".lock"):
        for call in (host_lock.hold, host_lock.probe, host_lock.retire):
            arguments = (name,) if call is not host_lock.hold else (name, "label")
            with pytest.raises(ValueError):
                call(*arguments, root=root)
        with pytest.raises(ValueError):
            with host_lock.exclusive(name, "label", root=root):
                pass
    assert not os.path.exists(root)


def test_host_lock_runs_alone(tmp_path):
    alone = tmp_path / "alone"
    alone.mkdir()
    source = pathlib.Path(host_lock.__file__).read_bytes()
    (alone / "host_lock.py").write_bytes(source)
    ran = subprocess.run([sys.executable, "-I", str(alone / "host_lock.py")], cwd=str(alone), capture_output=True, check=False)
    assert ran.returncode == 0, ran.stderr.decode()
    assert ran.stdout == b""


@pytest.fixture
def area(tmp_path, monkeypatch):
    """An area directly under a test-owned ROOT, as the remote run leases use."""
    top = str(tmp_path / "run-bootwright")
    monkeypatch.setattr(host_lock, "ROOT", top)
    return top + "/lease"


def test_a_lease_area_under_the_root_is_created_root_only(area):
    descriptor = host_lock.hold(NAME, "run", root=area)
    try:
        for path in (host_lock.ROOT, area):
            info = os.lstat(path)
            assert not os.path.islink(path) and os.path.isdir(path) and info.st_mode & 0o777 == 0o700 and info.st_uid == os.geteuid()
        assert host_lock.listed(area) == [NAME]
        assert host_lock.probe(NAME, root=area) == "held"
    finally:
        host_lock.release(descriptor)


def test_a_symlinked_root_or_area_refuses_root_unsafe(area, tmp_path):
    elsewhere = tmp_path / "elsewhere"
    elsewhere.mkdir(mode=0o700)
    os.symlink(elsewhere, host_lock.ROOT)
    for taker in (lambda: host_lock.hold(NAME, "a", root=area), lambda: host_lock.probe(NAME, root=area), lambda: host_lock.listed(area)):
        with pytest.raises(host_lock.Unsafe) as refused:
            taker()
        assert refused.value.reason == "root-unsafe"
    assert list(elsewhere.iterdir()) == []
    os.unlink(host_lock.ROOT)
    os.mkdir(host_lock.ROOT, 0o700)
    os.symlink(elsewhere, area)
    for taker in (lambda: host_lock.hold(NAME, "a", root=area), lambda: host_lock.probe(NAME, root=area), lambda: host_lock.remove_area(area)):
        with pytest.raises(host_lock.Unsafe) as refused:
            taker()
        assert refused.value.reason == "root-unsafe"
    assert os.path.islink(area) and list(elsewhere.iterdir()) == []
    os.unlink(area)
    os.mkdir(area, 0o755)
    with pytest.raises(host_lock.Unsafe) as refused:
        host_lock.hold(NAME, "a", root=area)
    assert refused.value.reason == "root-unsafe"


def test_retire_held_unlinks_the_callers_own_lock_then_releases_it(area):
    descriptor = host_lock.hold(NAME, "run", root=area)
    with pytest.raises(host_lock.Busy):
        host_lock.retire(NAME, root=area)
    assert host_lock.retire_held(descriptor, NAME, root=area) is True
    assert host_lock.listed(area) == [] and host_lock.probe(NAME, root=area) == "absent"
    with pytest.raises(OSError):
        os.fstat(descriptor)


def test_retire_held_of_a_replaced_entry_removes_nothing(area):
    descriptor = host_lock.hold(NAME, "run", root=area)
    os.unlink(os.path.join(area, NAME))
    os.close(host_lock.hold(NAME, "next", root=area))
    assert host_lock.retire_held(descriptor, NAME, root=area) is False
    assert host_lock.listed(area) == [NAME] and host_lock.probe(NAME, root=area) == "free"


def test_remove_root_keeps_an_area_that_still_names_a_lease(area):
    os.close(host_lock.hold(NAME, "other", root=area))
    assert host_lock.remove_area(area) is False and host_lock.listed(area) == [NAME]
    assert host_lock.retire(NAME, root=area) is True
    assert host_lock.remove_area(area) is True and not os.path.lexists(area)
    assert os.path.isdir(host_lock.ROOT)
    assert host_lock.remove_area(area) is False
    with pytest.raises(ValueError):
        host_lock.remove_area(host_lock.ROOT)


def test_take_reopens_an_area_removed_between_open_and_create(area, monkeypatch):
    os.close(host_lock.hold("seed.lock", "seed", root=area))
    assert host_lock.retire("seed.lock", root=area)
    opened = []
    real = host_lock.open_root

    def remove_after_open(root, create):
        descriptor = real(root, create)
        if not opened:
            assert host_lock.remove_area(area)
        opened.append(root)
        return descriptor

    monkeypatch.setattr(host_lock, "open_root", remove_after_open)
    descriptor = host_lock.hold(NAME, "after", root=area)
    try:
        assert len(opened) == 2, "the area was never removed under the taker"
        assert host_lock.probe(NAME, root=area) == "held"
    finally:
        host_lock.release(descriptor)
