"""Run the collection's pytest-style unit tests with the standard library alone.

The collection's unit tests under
ansible/collections/ansible_collections/bootwright/core/tests/unit keep their
pytest form: module-level `test_*` functions, fixtures, parametrization,
`pytest.raises` and `monkeypatch`. This module supplies that subset, and
tests/test_collection_units.py installs it as `pytest`, so the files run
unchanged on a host with no third-party package. `suite` turns each test
function into one unittest case per parameter set, with its own fixtures.
Fixtures are function-scoped. The conftest every test runs under is kept
below: hermetic lock roots, SSH policy and SELinux answers, and the guard that
every native Ceph command a test reaches is declared.
"""

from __future__ import annotations

import contextlib
import importlib
import inspect
import io
import itertools
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

COLLECTIONS = Path(__file__).resolve().parents[1] / "ansible/collections"
if str(COLLECTIONS) not in sys.path:
    sys.path.insert(0, str(COLLECTIONS))

from ansible.utils.collection_loader import AnsibleCollectionConfig  # noqa: E402
from ansible.utils.collection_loader._collection_finder import _AnsibleCollectionFinder  # noqa: E402

if AnsibleCollectionConfig.collection_finder is None:
    _AnsibleCollectionFinder(paths=[str(COLLECTIONS)])._install()  # pylint: disable=protected-access



def keep_bytecode_out():
    """Start every Python child with -B, because -I makes it ignore PYTHONDONTWRITEBYTECODE and a custom env drops it."""
    original = subprocess.Popen.__init__

    def init(self, args, *positional, **keywords):
        if isinstance(args, (list, tuple)) and args and (args[0] == sys.executable or os.path.basename(str(args[0])).startswith("python")):
            args = [args[0], "-B", *args[1:]]
        original(self, args, *positional, **keywords)

    if not getattr(subprocess.Popen.__init__, "keeps_bytecode_out", False):
        init.keeps_bytecode_out = True
        subprocess.Popen.__init__ = init


keep_bytecode_out()
NOTSET = object()


class Failed(AssertionError):
    pass


def fail(reason="", pytrace=True):
    del pytrace
    raise Failed(reason)


def skip(reason=""):
    raise unittest.SkipTest(reason)


def importorskip(name, **options):
    del options
    try:
        return importlib.import_module(name)
    except ImportError:
        raise unittest.SkipTest("could not import " + name) from None


class Raises:
    def __init__(self, expected, match=None):
        self.expected, self.match, self.value, self.type = expected, match, None, None

    def __enter__(self):
        return self

    def __exit__(self, kind, value, trace):
        if kind is None:
            raise Failed("DID NOT RAISE " + repr(self.expected))
        if not issubclass(kind, self.expected):
            return False
        self.type, self.value = kind, value
        if self.match is not None and re.search(self.match, str(value)) is None:
            raise AssertionError("Regex pattern did not match.\n Regex: %r\n Input: %r" % (self.match, str(value)))
        return True


def raises(expected, match=None):
    return Raises(expected, match)


@contextlib.contextmanager
def warns(expected, match=None):
    import warnings
    with warnings.catch_warnings(record=True) as caught:
        warnings.simplefilter("always")
        yield caught
    if not any(issubclass(item.category, expected) and (match is None or re.search(match, str(item.message))) for item in caught):
        raise Failed("DID NOT WARN " + repr(expected))


class approx:
    def __init__(self, expected, rel=None, abs=None):  # pylint: disable=redefined-builtin
        self.expected, self.rel, self.abs = expected, 1e-6 if rel is None else rel, 1e-12 if abs is None else abs

    def __eq__(self, other):
        return abs(other - self.expected) <= max(self.rel * abs(self.expected), self.abs)

    def __repr__(self):
        return "approx(%r)" % (self.expected,)


class Mark:
    def __init__(self, name, args, kwargs):
        self.name, self.args, self.kwargs = name, args, kwargs


class MarkDecorator:
    def __init__(self, mark):
        self.mark = mark

    def __call__(self, *args, **kwargs):
        if len(args) == 1 and not kwargs and (callable(args[0]) or inspect.isclass(args[0])):
            attach(args[0], self.mark)
            return args[0]
        return MarkDecorator(Mark(self.mark.name, args, kwargs))


class MarkGenerator:
    def __getattr__(self, name):
        return MarkDecorator(Mark(name, (), {}))


mark = MarkGenerator()


def attach(target, *marks):
    target.pytestmark = list(getattr(target, "pytestmark", [])) + list(marks)


def marks_of(value):
    return [item.mark if isinstance(item, MarkDecorator) else item for item in (value if isinstance(value, (list, tuple)) else [value])]


class Param:
    def __init__(self, values, id=None, marks=()):  # pylint: disable=redefined-builtin
        self.values, self.id, self.marks = values, id, marks_of(list(marks))


def param(*values, id=None, marks=()):  # pylint: disable=redefined-builtin
    return Param(values, id, marks)


class Fixture:
    def __init__(self, function, name, autouse, params):
        self.function, self.name, self.autouse, self.params = function, name, autouse, params


def fixture(function=None, *, scope="function", params=None, autouse=False, name=None, ids=None):
    del scope, ids

    def register(target):
        target.fixture = Fixture(target, name or target.__name__, autouse, None if params is None else list(params))
        return target
    return register(function) if function is not None else register


class MonkeyPatch:
    def __init__(self):
        self.attributes, self.items, self.directory, self.paths = [], [], None, []

    @classmethod
    @contextlib.contextmanager
    def context(cls):
        patch = cls()
        try:
            yield patch
        finally:
            patch.undo()

    @staticmethod
    def resolve(name):
        parts = name.split(".")
        used, found = parts.pop(0), None
        found = importlib.import_module(used)
        for part in parts:
            used += "." + part
            try:
                found = getattr(found, part)
            except AttributeError:
                found = importlib.import_module(used)
        return found

    def setattr(self, target, name=NOTSET, value=NOTSET, raising=True):
        if value is NOTSET:
            if not isinstance(target, str):
                raise TypeError("use setattr(target, name, value) or setattr(target, value) with a dotted import string")
            value = name
            module, _, name = target.rpartition(".")
            target = self.resolve(module)
        old = getattr(target, name, NOTSET)
        if raising and old is NOTSET:
            raise AttributeError("%r has no attribute %r" % (target, name))
        if inspect.isclass(target):
            old = target.__dict__.get(name, NOTSET)
        self.attributes.append((target, name, old))
        setattr(target, name, value)

    def delattr(self, target, name=NOTSET, raising=True):
        if name is NOTSET:
            module, _, name = target.rpartition(".")
            target = self.resolve(module)
        if not hasattr(target, name):
            if raising:
                raise AttributeError(name)
            return
        self.attributes.append((target, name, target.__dict__.get(name, NOTSET) if inspect.isclass(target) else getattr(target, name)))
        delattr(target, name)

    def setitem(self, mapping, name, value):
        self.items.append((mapping, name, mapping.get(name, NOTSET)))
        mapping[name] = value

    def delitem(self, mapping, name, raising=True):
        if name not in mapping:
            if raising:
                raise KeyError(name)
            return
        self.items.append((mapping, name, mapping[name]))
        del mapping[name]

    def setenv(self, name, value, prepend=None):
        value = str(value)
        if prepend and name in os.environ:
            value = value + prepend + os.environ[name]
        self.setitem(os.environ, name, value)

    def delenv(self, name, raising=True):
        self.delitem(os.environ, name, raising)

    def syspath_prepend(self, path):
        self.paths.append(list(sys.path))
        sys.path.insert(0, str(path))
        importlib.invalidate_caches()

    def chdir(self, path):
        if self.directory is None:
            self.directory = os.getcwd()
        os.chdir(path)

    def undo(self):
        for target, name, old in reversed(self.attributes):
            if old is NOTSET:
                with contextlib.suppress(AttributeError):
                    delattr(target, name)
            else:
                setattr(target, name, old)
        for mapping, name, old in reversed(self.items):
            if old is NOTSET:
                mapping.pop(name, None)
            else:
                mapping[name] = old
        if self.paths:
            sys.path[:] = self.paths[0]
        if self.directory is not None:
            os.chdir(self.directory)
        self.attributes, self.items, self.directory, self.paths = [], [], None, []


class Captured(SimpleNamespace):
    def __iter__(self):
        return iter((self.out, self.err))


class Capture:
    def __init__(self):
        self.out, self.err = io.StringIO(), io.StringIO()
        self.saved = sys.stdout, sys.stderr
        sys.stdout, sys.stderr = self.out, self.err

    def readouterr(self):
        result = Captured(out=self.out.getvalue(), err=self.err.getvalue())
        self.out.seek(0)
        self.out.truncate()
        self.err.seek(0)
        self.err.truncate()
        return result

    def close(self):
        sys.stdout, sys.stderr = self.saved


def remove_tree(path):
    def writable(function, target, error):
        del error
        os.chmod(os.path.dirname(target), 0o700)
        os.chmod(target, 0o700)
        function(target)
    shutil.rmtree(path, onexc=writable)


class TempFactory:
    def __init__(self, scope):
        self.base = Path(tempfile.mkdtemp(prefix="bootwright-unit-"))
        scope.trees.append(self.base)
        self.count = 0

    def getbasetemp(self):
        return self.base

    def mktemp(self, name, numbered=True):
        self.count += 1
        path = self.base / (name + str(self.count) if numbered else name)
        path.mkdir()
        return path


class Request:
    def __init__(self, scope, name=None, value=NOTSET):
        self.module, self.fixturename = scope.module, name
        self.node = SimpleNamespace(get_closest_marker=lambda marker: next((m for m in scope.marks if m.name == marker), None),
                                    callspec=SimpleNamespace(params=scope.values))
        self.scope = scope
        if value is not NOTSET:
            self.param = value

    def addfinalizer(self, function):
        self.scope.case.addCleanup(function)

    def getfixturevalue(self, name):
        return self.scope.value(name)


class Scope:
    """The fixtures of one test: resolved on first request, finalized in reverse order."""

    def __init__(self, case, module, table, values, indirect, marks):
        self.case, self.module, self.table, self.values, self.indirect, self.marks = case, module, table, values, indirect, marks
        self.cache, self.trees = {}, []
        case.addCleanup(self.remove_trees)

    def remove_trees(self):
        """Runs after every other finalizer, so a patched os call is undone before a directory is removed."""
        for tree in self.trees:
            remove_tree(tree)

    def value(self, name):
        if name in self.cache:
            return self.cache[name]
        if name in self.values and name not in self.indirect:
            result = self.values[name]
        elif name == "request":
            result = Request(self)
        elif name == "monkeypatch":
            result = MonkeyPatch()
            self.case.addCleanup(result.undo)
        elif name == "tmp_path":
            result = Path(tempfile.mkdtemp(prefix="bootwright-unit-"))
            self.trees.append(result)
        elif name == "tmp_path_factory":
            result = TempFactory(self)
        elif name in ("capsys", "capfd"):
            result = Capture()
            self.case.addCleanup(result.close)
        elif name in self.table:
            result = self.build(self.table[name])
        else:
            raise LookupError("fixture %r not found" % name)
        self.cache[name] = result
        return result

    def known(self, name):
        return name in self.table or name in self.values or name in BUILTIN

    def build(self, found):
        function, name = found.function, found.name
        indirect = self.values.get(name, NOTSET)
        arguments = {}
        for argument, parameter in inspect.signature(function).parameters.items():
            if argument == "request":
                arguments[argument] = Request(self, name, indirect)
            elif parameter.default is inspect.Parameter.empty or self.known(argument):
                arguments[argument] = self.value(argument)
        if inspect.isgeneratorfunction(function):
            generator = function(**arguments)
            result = next(generator)
            self.case.addCleanup(lambda: next(generator, None))
            return result
        return function(**arguments)


BUILTIN = ("request", "monkeypatch", "tmp_path", "tmp_path_factory", "capsys", "capfd")


def table_of(namespace):
    found = {}
    for value in list(namespace.values()):
        entry = getattr(value, "fixture", None)
        if isinstance(entry, Fixture) and entry.function is value:
            found[entry.name] = entry
    return found


def needs(function, table, marks):
    """The fixture names a test reaches, through its arguments, its marks and the autouse fixtures."""
    wanted = [name for name in inspect.signature(function).parameters]
    for item in marks:
        if item.name == "usefixtures":
            wanted += list(item.args)
    wanted += [name for name, entry in table.items() if entry.autouse]
    seen, order = set(), []
    while wanted:
        name = wanted.pop()
        if name in seen:
            continue
        seen.add(name)
        order.append(name)
        if name in table:
            wanted += [argument for argument in inspect.signature(table[name].function).parameters]
    return order


def sets_of(items):
    """The parameter sets of one parametrize mark: a list of (id, {name: value}, marks)."""
    names = items.args[0]
    names = [part.strip() for part in names.split(",")] if isinstance(names, str) else list(names)
    given, result = items.kwargs.get("ids"), []
    for position, entry in enumerate(items.args[1]):
        extra = []
        if isinstance(entry, Param):
            values, label, extra = entry.values, entry.id, entry.marks
        else:
            values, label = (entry if len(names) > 1 else (entry,)), None
        if label is None and callable(given):
            label = "-".join(str(given(value)) for value in values)
        elif label is None and given is not None:
            label = str(list(given)[position])
        if label is None:
            label = "-".join(describe(name, value, position) for name, value in zip(names, values))
        result.append((label, dict(zip(names, values)), extra))
    return result


def describe(name, value, position):
    if isinstance(value, (str, int, float, bool, type(None))):
        return str(value)
    if isinstance(value, type) or callable(value) and hasattr(value, "__name__"):
        return value.__name__
    return name + str(position)


def combinations(function, table, marks):
    """Each parameter set of a test: its id, its values, the names fed through a fixture and the marks the set adds."""
    dimensions, indirect = [], set()
    for item in reversed([m for m in marks if m.name == "parametrize"]):
        dimensions.append(sets_of(item))
        names = item.args[0]
        names = [part.strip() for part in names.split(",")] if isinstance(names, str) else list(names)
        flag = item.kwargs.get("indirect", False)
        indirect.update(names if flag is True else [name for name in names if name in (flag or ())])
    for name in sorted(needs(function, table, marks)):
        entry = table.get(name)
        if entry is not None and entry.params is not None and not any(name in sets[0][1] for sets in dimensions if sets):
            dimensions.append([(describe(name, value, position), {name: value}, []) for position, value in enumerate(entry.params)])
            indirect.add(name)
    for chosen in itertools.product(*dimensions):
        values, extra = {}, []
        for _, assignment, more in chosen:
            values.update(assignment)
            extra += more
        yield "-".join(item[0] for item in chosen), values, indirect, extra


def run_test(case, module, function, table, values, indirect, marks):
    for item in marks:
        if item.name == "skip":
            raise unittest.SkipTest(item.kwargs.get("reason", item.args[0] if item.args else ""))
        if item.name == "skipif" and item.args[0]:
            raise unittest.SkipTest(item.kwargs.get("reason", ""))
    scope = Scope(case, module, table, values, indirect, marks)
    for name in [name for name, entry in table.items() if entry.autouse] + [name for item in marks if item.name == "usefixtures" for name in item.args]:
        scope.value(name)
    arguments = {name: scope.value(name) for name, parameter in inspect.signature(function).parameters.items()
                 if parameter.default is inspect.Parameter.empty or scope.known(name)}
    function(**arguments)


def suite(module, loader=None):
    """The tests of one test module: its test functions as cases, one per parameter set, beside its unittest classes."""
    loader = loader or unittest.defaultTestLoader
    namespace = vars(module)
    table = {**CONFTEST, **table_of(namespace)}
    base = marks_of(namespace.get("pytestmark", []))
    body = {}
    for name, function in sorted(namespace.items()):
        if not (name.startswith("test_") and inspect.isfunction(function) and function.__module__ == module.__name__):
            continue
        marks = base + marks_of(getattr(function, "pytestmark", []))
        for label, values, indirect, extra in combinations(function, table, marks):
            def method(self, function=function, values=values, indirect=indirect, marks=marks + extra):
                run_test(self, module, function, table, values, indirect, marks)
            method.__doc__ = function.__doc__
            key = name + ("[" + label + "]" if label else "")
            while key in body:
                key += "_"
            body[key] = method
    case = type("Functions", (unittest.TestCase,), body)
    case.__module__ = module.__name__
    return unittest.TestSuite([loader.loadTestsFromModule(module), loader.loadTestsFromTestCase(case)])


def collection(*parts):
    return importlib.import_module("ansible_collections.bootwright.core." + ".".join(parts))


@fixture
def ceph_creation_locks(monkeypatch, tmp_path):
    host_lock = collection("plugins", "module_utils", "host_lock")
    exclusive = host_lock.exclusive

    def isolated(name, holder, **options):
        options.setdefault("root", str(tmp_path / "locks"))
        return exclusive(name, holder, **options)

    monkeypatch.setattr(host_lock, "exclusive", isolated)


@fixture(autouse=True)
def ceph_registry_locks(monkeypatch, tmp_path):
    monkeypatch.setattr(collection("plugins", "module_utils", "ceph_native_registry"), "LOCK_ROOT", str(tmp_path / "registry-locks"))


@fixture(autouse=True)
def ceph_remote_leases(tmp_path_factory, monkeypatch):
    host_lock, ceph_native = collection("plugins", "module_utils", "host_lock"), collection("plugins", "module_utils", "ceph_native")
    root = str(tmp_path_factory.mktemp("host-locks") / "run-bootwright")
    monkeypatch.setattr(host_lock, "ROOT", root)
    monkeypatch.setattr(ceph_native, "LEASE_ROOT", root + "/lease")
    return root + "/lease"


@fixture
def run_module(capsys):
    from ansible.module_utils.testing import patch_module_args
    import json

    def run(module, arguments):
        capsys.readouterr()
        with patch_module_args(arguments), raises(SystemExit):
            module.main()
        return json.loads(capsys.readouterr().out)

    return run


@fixture
def once_per_run():
    return lambda name, compute: compute()


@fixture(autouse=True)
def no_host_network_manager_keyfiles(tmp_path_factory, monkeypatch):
    monkeypatch.setattr(collection("plugins", "module_utils", "libvirt_nm_connections"), "CONNECTIONS",
                        str(tmp_path_factory.getbasetemp() / "no-system-connections"))


CEPH_TEST_POLICY = {
    "configuration": "",
    "hostKeyAlgorithms": "ecdsa-sha2-nistp256,ecdsa-sha2-nistp384,ecdsa-sha2-nistp521,ssh-ed25519,rsa-sha2-256,rsa-sha2-512",
}


@fixture(autouse=True)
def hermetic_host_selinux(request, monkeypatch):
    selinux = collection("plugins", "module_utils", "managedos_host_selinux")
    if not Path(request.module.__file__).stem.endswith("test_managedos_host_selinux"):
        monkeypatch.setattr(selinux.Host, "unproved", lambda host: None)


@fixture(autouse=True)
def hermetic_ceph_ssh_policy(monkeypatch):
    monkeypatch.setattr(collection("plugins", "module_utils", "ceph_ssh_policy"), "controller_policy", lambda: dict(CEPH_TEST_POLICY))


MANAGER_READ_PHASES = ("bootstrap_state", "observe", "prove_seed", "prove_mounted_seed")


def observing_phase():
    frame = sys._getframe(1)  # pylint: disable=protected-access
    while frame is not None:
        if frame.f_code.co_name in MANAGER_READ_PHASES and os.path.basename(frame.f_code.co_filename).startswith("ceph_native"):
            return frame.f_code.co_name
        frame = frame.f_back
    return None


@fixture(autouse=True)
def declared_ceph_commands(monkeypatch):
    """A native Ceph command a test reaches must be in the native command table, and a manager-served read must run in its bounded repeat."""
    ceph_native = collection("plugins", "module_utils", "ceph_native")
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
        object.__setattr__(self, name, guarded(self, value) if name in ("ceph", "ceph_text") and callable(value) else value)

    monkeypatch.setattr(ceph_native.Worker, "command", recorded)
    monkeypatch.setattr(ceph_native.Worker, "__setattr__", assign)


CONFTEST = table_of(globals())
