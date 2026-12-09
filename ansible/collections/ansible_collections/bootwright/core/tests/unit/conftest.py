"""A plain pytest run loads the collection the way ansible-test does.

ansible-test's unit runner installs Ansible's collection loader over the
collection before it collects a test, so a task that names a plugin by its
collection name, such as bootwright.core.to_installer_yaml, resolves. pytest
alone, with ansible/collections on PYTHONPATH, imports the collection as plain
namespace packages that carry no collection metadata, and the same lookup finds
nothing. When no runner has installed a loader, this installs the one
ansible-test would, over the collections directory this file sits in, before
any test imports the collection.
"""

from __future__ import annotations

import fcntl
import json
import os
import pathlib
import signal
import sys

import pytest
from ansible.module_utils.testing import patch_module_args
from ansible.utils.collection_loader import AnsibleCollectionConfig
from ansible.utils.collection_loader._collection_finder import _AnsibleCollectionFinder

COLLECTIONS = pathlib.Path(__file__).resolve().parents[5]


@pytest.fixture
def ceph_creation_locks(monkeypatch, tmp_path):
    """Use the real Ceph creation lock in a fixture-owned directory."""
    from ansible_collections.bootwright.core.plugins.module_utils import host_lock

    exclusive = host_lock.exclusive

    def isolated(name, holder, **options):
        options.setdefault("root", str(tmp_path / "locks"))
        return exclusive(name, holder, **options)

    monkeypatch.setattr(host_lock, "exclusive", isolated)


@pytest.fixture(autouse=True)
def ceph_registry_locks(monkeypatch, tmp_path):
    """Every test takes the real Ceph registry custody lock in a fixture-owned directory, never the host's /run/bootwright."""
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_native_registry

    monkeypatch.setattr(ceph_native_registry, "LOCK_ROOT", str(tmp_path / "registry-locks"))


@pytest.fixture(autouse=True)
def ceph_remote_leases(tmp_path_factory):
    """Every Ceph worker a test dispatches holds its block's real lease, in a test-owned lock root instead of /run/bootwright; a test's own
    monkeypatch.undo() keeps it."""
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, host_lock

    root = str(tmp_path_factory.mktemp("host-locks") / "run-bootwright")
    with pytest.MonkeyPatch.context() as patch:
        patch.setattr(host_lock, "ROOT", root)
        patch.setattr(ceph_native, "LEASE_ROOT", root + "/lease")
        yield root + "/lease"


def pytest_configure(config):
    config.addinivalue_line(
        "markers",
        "serial: forks or sends a process-directed signal, so the gate's plain loop runs it alone, in process, with no xdist worker thread",
    )
    if AnsibleCollectionConfig.collection_finder is None:
        _AnsibleCollectionFinder(paths=[str(COLLECTIONS)])._install()


@pytest.fixture(autouse=True)
def only_a_serial_test_forks_or_signals_itself(request, monkeypatch):
    """Refuse a fork or a process-directed signal from a test the plain loop does not run alone.

    Under pytest-xdist every worker has an I/O thread of its own: a fork there
    may deadlock in the child and a signal sent to the process may reach that
    thread. The gate runs the tests marked serial alone in process, so a test
    that forks, arms a timer or signals its own process carries the marker.
    """
    if request.node.get_closest_marker("serial"):
        return

    def refused(what):
        raise AssertionError(what + " needs @pytest.mark.serial: the gate runs only those tests alone, in process")

    kill, setitimer, alarm = os.kill, signal.setitimer, signal.alarm

    def guarded_fork():
        refused("os.fork")

    def guarded_forkpty():
        refused("os.forkpty")

    def guarded_kill(pid, number):
        if pid in (0, os.getpid()) and number != 0:
            refused("a signal sent to the test's own process")
        return kill(pid, number)

    def guarded_setitimer(which, seconds, interval=0.0):
        if seconds or interval:
            refused("signal.setitimer")
        return setitimer(which, seconds, interval)

    def guarded_alarm(seconds):
        if seconds:
            refused("signal.alarm")
        return alarm(seconds)

    def guarded_raise_signal(number):
        refused("signal.raise_signal")

    monkeypatch.setattr(os, "fork", guarded_fork)
    monkeypatch.setattr(os, "forkpty", guarded_forkpty)
    monkeypatch.setattr(os, "kill", guarded_kill)
    monkeypatch.setattr(signal, "setitimer", guarded_setitimer)
    monkeypatch.setattr(signal, "alarm", guarded_alarm)
    monkeypatch.setattr(signal, "raise_signal", guarded_raise_signal)


@pytest.fixture
def run_module(capsys):
    """run_module(module, arguments) runs the module's main() in process, as a task would, and returns what it printed.

    The arguments are its task arguments; exit_json and fail_json each end
    the run, and the result is the JSON they print.
    """
    def run(module, arguments):
        capsys.readouterr()
        with patch_module_args(arguments), pytest.raises(SystemExit):
            module.main()
        return json.loads(capsys.readouterr().out)

    return run


@pytest.fixture(autouse=True)
def no_host_network_manager_keyfiles(tmp_path_factory, monkeypatch):
    """Keep an observation from reading this machine's NetworkManager keyfiles: a test names its own directory."""
    from ansible_collections.bootwright.core.plugins.module_utils import libvirt_nm_connections
    monkeypatch.setattr(libvirt_nm_connections, "CONNECTIONS", str(tmp_path_factory.getbasetemp() / "no-system-connections"))


@pytest.fixture(scope="session")
def once_per_run(tmp_path_factory):
    """once_per_run(name, compute) is compute()'s JSON result, once per run."""
    return lambda name, compute: computed_once(tmp_path_factory, name, compute)


def computed_once(tmp_path_factory, name, compute):
    """compute()'s JSON result, computed once per test run.

    pytest-xdist hands a module's tests to several workers and tears a
    module-scoped fixture down between them, so a fixture that runs a playbook
    would run once per test. Under xdist the first worker computes the result
    under a lock in the run's shared temporary directory and the others read
    it; a computation that fails writes nothing, so every worker fails alike.
    Outside xdist, compute() runs as a module-scoped fixture runs.
    """
    run = os.environ.get("PYTEST_XDIST_TESTRUNUID")
    if not run:
        return compute()
    shared = tmp_path_factory.getbasetemp().parent / ("once-" + run)
    shared.mkdir(exist_ok=True)
    result = shared / (name + ".json")
    with open(shared / (name + ".lock"), "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if result.exists():
            return json.loads(result.read_text())
        value = compute()
        partial = shared / (name + ".partial")
        partial.write_text(json.dumps(value))
        os.replace(partial, result)
        return value


# The controller's SSH crypto policy, which a Ceph transport reads and
# evaluates with ssh -G, is host state: a unit test sees a fixed policy that
# admits every pinned key type unless it supplies its own.
CEPH_TEST_POLICY = {
    "configuration": "",
    "hostKeyAlgorithms": "ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,ssh-ed25519,rsa-sha2-256,rsa-sha2-512",
}


@pytest.fixture(autouse=True)
def hermetic_host_selinux(request, monkeypatch):
    """A Ceph host proves SELinux through the host's own files and tools; a unit test sees an enforcing targeted host unless it
    answers otherwise. The SELinux worker's own tests read their fake host."""
    from ansible_collections.bootwright.core.plugins.module_utils import managedos_host_selinux
    if not request.module.__name__.endswith("test_managedos_host_selinux"):
        monkeypatch.setattr(managedos_host_selinux.Host, "unproved", lambda host: None)


@pytest.fixture(autouse=True)
def hermetic_ceph_ssh_policy(monkeypatch):
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_ssh_policy
    monkeypatch.setattr(ceph_ssh_policy, "controller_policy", lambda: dict(CEPH_TEST_POLICY))


def observing_phase():
    """The innermost Ceph observation or seed proof on the stack, which must read the manager only through its bounded repeat."""
    frame = sys._getframe(1)  # pylint: disable=protected-access
    while frame is not None:
        if frame.f_code.co_name in MANAGER_READ_PHASES and os.path.basename(frame.f_code.co_filename).startswith("ceph_native"):
            return frame.f_code.co_name
        frame = frame.f_back
    return None


MANAGER_READ_PHASES = ("bootstrap_state", "observe", "prove_seed", "prove_mounted_seed")


@pytest.fixture(autouse=True)
def declared_ceph_commands(monkeypatch):
    """Record every native command a Ceph worker runs in any test: a cluster program's command that the native command table does not
    declare fails the test that reached it, so the table covers every exercised call while a host still runs an undeclared one."""
    from ansible_collections.bootwright.core.plugins.module_utils import ceph_native
    command = ceph_native.Worker.command

    def served(self, argv):
        if ceph_native.served_by(argv) == "mgr" and not getattr(self, "manager_scopes", 0):
            phase = observing_phase()
            assert phase is None, "a manager-served command outside manager_served in " + str(phase) + ": " + " ".join(ceph_native.native_command(argv))

    def recorded(self, argv, *args, **options):
        entry = ceph_native.native_command(argv)
        assert entry[0] not in ceph_native.NATIVE_COMMANDS or ceph_native.served_by(argv) is not None, (
            "undeclared native command: " + " ".join(argv[:1] + [word for word in argv[1:] if not word.startswith("/")][:12]))
        served(self, argv)
        return command(self, argv, *args, **options)

    def guarded(worker, function):
        def call(*args, **options):
            served(worker, ["/usr/bin/ceph", *[arg for arg in args if isinstance(arg, str)]])
            return function(*args, **options)
        return call

    def assign(self, name, value):
        # A test that answers the cluster's reads itself is held to the same rule.
        object.__setattr__(self, name, guarded(self, value) if name in ("ceph", "ceph_text") and callable(value) else value)

    monkeypatch.setattr(ceph_native.Worker, "command", recorded)
    monkeypatch.setattr(ceph_native.Worker, "__setattr__", assign)
