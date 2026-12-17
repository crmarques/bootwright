"""Guards over the embedded collection's Python: OS-tool spelling and the Ceph adapter's module structure.

Both guards read source with ast and never import the collection. Each baseline below may only
shrink: a new literal, lazy import or cross-module write fails the test, and an entry that no
longer matches the source fails it too, so the batch that removes a use also removes its entry.
"""

import ast
import collections
import functools
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
COLLECTION = ROOT / "ansible/collections/ansible_collections/bootwright/core"
PLUGINS = COLLECTION / "plugins"
UTILS = PLUGINS / "module_utils"
PACKAGE = "ansible_collections.bootwright.core.plugins.module_utils"

# Spelled as a whole word in a string constant, with or without a /usr/bin style prefix.
OS_TOOLS = ("rpm", "dnf", "dnf4", "libdnf5", "yum", "microdnf", "firewall-cmd", "firewalld", "subscription-manager",
            "subscription_manager", "rhsm", "chronyc", "chronyd", "restorecon", "semanage", "setenforce", "getenforce")
OS_TOOL = re.compile(r"(?<![\w.-])(%s)(?![\w-])" % "|".join(re.escape(tool) for tool in OS_TOOLS), re.I)

CEPH_HOST = "Ceph host automation is RHEL-specific by design (C13, C20): it drives the vendor preflight, rpm and dnf on the Ceph hosts"
LIBVIRT_HOST = "libvirt host automation is RHEL-specific (C20): it queries rpm and dnf and reads firewalld on the hypervisor"
MANAGED_OS = "managed-OS capability worker (C20): it drives rhsm, dnf, firewalld or chrony on a managed host"
SHARED = "shared helper that still spells an OS tool (C20): new tool knowledge belongs behind its own seam, not in another shared file"
# Python files under plugins/ that may spell an OS tool in a string. Add a file only with its owner and reason.
OS_TOOL_ALLOWLIST = {
    "module_utils/ceph_local_repository.py": CEPH_HOST,
    "module_utils/ceph_native.py": CEPH_HOST,
    "module_utils/ceph_native_resources.py": CEPH_HOST,
    "module_utils/ceph_native_units.py": CEPH_HOST,
    "module_utils/ceph_package_sources.py": CEPH_HOST,
    "module_utils/ceph_packages.py": CEPH_HOST,
    "module_utils/ceph_preflight.py": CEPH_HOST,
    "module_utils/ceph_prerequisites.py": CEPH_HOST,
    "module_utils/native_resolution.py": CEPH_HOST,
    "module_utils/native_signatures.py": CEPH_HOST,
    "module_utils/dnf_release_policy.py": SHARED,
    "module_utils/host_packages.py": SHARED,
    "module_utils/managed_service_projection.py": "names the chronyd binary inside the chrony service container image, not a host tool",
    "module_utils/kubevirt_bootstrap.py": "writes a guest file label with restorecon inside the guest bootstrap script",
    "module_utils/libvirt_firewall_ready.py": LIBVIRT_HOST,
    "module_utils/libvirt_host_packages.py": LIBVIRT_HOST,
    "module_utils/substrate_libvirt.py": LIBVIRT_HOST,
    "modules/libvirt_host_packages.py": LIBVIRT_HOST,
    "module_utils/managedos_firewall_packages.py": MANAGED_OS,
    "module_utils/managedos_firewall_worker.py": MANAGED_OS,
    "module_utils/managedos_host_selinux.py": MANAGED_OS,
    "module_utils/managedos_provided_registration.py": MANAGED_OS,
    "module_utils/managedos_provided_time.py": MANAGED_OS,
    "module_utils/managedos_provided_update.py": MANAGED_OS,
    "module_utils/managedos_release_index.py": MANAGED_OS,
    "module_utils/managedos_rhsm_worker.py": MANAGED_OS,
    "module_utils/managedos_update_worker.py": MANAGED_OS,
    "modules/managedos_firewall.py": MANAGED_OS,
    "modules/managedos_host_firewall.py": MANAGED_OS,
    "modules/managedos_host_selinux.py": MANAGED_OS,
    "modules/managedos_provided_time.py": MANAGED_OS,
    "modules/managedos_provided_update.py": MANAGED_OS,
    "modules/managedos_registration.py": MANAGED_OS,
    "modules/managedos_update.py": MANAGED_OS,
}

# Lazy imports (an import inside a function) per Ceph-adapter file. A lazy import hides a cycle
# that the ordered source-shipping loader forces; the count may only fall.
LAZY_IMPORTS = {
    "module_utils/ceph_host_device_probe.py": 2,
    "module_utils/ceph_host_image_probe.py": 1,
    "module_utils/ceph_host_route_probe.py": 1,
    "module_utils/ceph_host_runtime.py": 2,
    "module_utils/ceph_host_worker.py": 2,
    "module_utils/ceph_monitoring_template.py": 4,
    "module_utils/ceph_native.py": 137,
    "module_utils/ceph_native_bootstrap.py": 14,
    "module_utils/ceph_native_kept.py": 1,
    "module_utils/ceph_native_nfs.py": 1,
    "module_utils/ceph_native_osd.py": 3,
    "module_utils/ceph_native_stretch.py": 4,
    "module_utils/ceph_native_validate.py": 1,
    "module_utils/ceph_native_worker.py": 2,
    "module_utils/ceph_package_sources.py": 4,
    "module_utils/ceph_packages.py": 1,
    "module_utils/ceph_preflight.py": 1,
    "module_utils/ceph_registry_proxy.py": 1,
    "module_utils/ceph_tunnel.py": 1,
    "module_utils/native_apply.py": 3,
    "module_utils/native_resolution.py": 6,
    "module_utils/native_signatures.py": 6,
}

# Writes to another module's constant-style attribute, or a global statement: process-wide state
# the Ceph workers set at run time. The list may only shrink.
GLOBAL_WRITES = {
    "module_utils/ceph_host_worker.py": {"store native.BOOTSTRAP_PROGRESS"},
    "module_utils/ceph_native.py": {"global WORKER_LEASE"},
    "module_utils/ceph_native_worker.py": {"store [].COMMAND_SESSION", "store [].BOOTWRIGHT_SOURCE", "store native.WORKER_DEADLINE"},
}

CONSTANT = re.compile(r"_*[A-Z][A-Z0-9_]*\Z")


def read(path):
    return Path(path).read_text(encoding="utf-8")


@functools.cache
def parse(path):
    return ast.parse(read(path), filename=str(path))


def relative(path):
    return str(path.relative_to(PLUGINS))


def plugin_files():
    return [path for path in sorted(PLUGINS.rglob("*.py")) if "/tests/" not in str(path)]


def docstrings(tree):
    found = set()
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)) and node.body:
            first = node.body[0]
            if isinstance(first, ast.Expr) and isinstance(first.value, ast.Constant) and isinstance(first.value.value, str):
                found.add(id(first.value))
    return found


def os_tool_hits(path):
    tree = parse(path)
    skip = docstrings(tree)
    return sorted({match.lower() for node in ast.walk(tree)
                   if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in skip
                   for match in OS_TOOL.findall(node.value)})


def module_tuple(path, name):
    for node in ast.walk(parse(path)):
        if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == name for t in node.targets):
            return ast.literal_eval(node.value)
    raise AssertionError("%s has no %s" % (path.name, name))


def tuple_of_names(path, function, variable):
    """The module names an assignment of a tuple of names builds inside one function, in order."""
    for node in ast.walk(parse(path)):
        if isinstance(node, ast.FunctionDef) and node.name == function:
            for statement in ast.walk(node):
                if (isinstance(statement, ast.Assign) and isinstance(statement.value, ast.Tuple)
                        and any(isinstance(t, ast.Name) and t.id == variable for t in statement.targets)):
                    return tuple(element.id for element in statement.value.elts)
    raise AssertionError("%s.%s builds no %s tuple" % (path.name, function, variable))


NATIVE_WORKER = UTILS / "ceph_native_worker.py"
PACKAGE_WORKER = UTILS / "ceph_package_worker.py"
TRANSPORT = UTILS / "ceph_transport.py"


def bundles():
    return {"native": module_tuple(NATIVE_WORKER, "MODULES"), "package": module_tuple(PACKAGE_WORKER, "MODULES")}


def ceph_scope():
    """The Ceph adapter's Python: every ceph_ file plus each module a shipped worker bundle carries."""
    found = {path for directory in ("module_utils", "modules", "action") for path in (PLUGINS / directory).glob("ceph_*.py")}
    for names in bundles().values():
        found.update(UTILS / (name + ".py") for name in names)
    return sorted(found)


class OSTools(unittest.TestCase):
    def test_os_tools_are_spelled_only_in_allowlisted_files(self):
        spelled = {relative(path): os_tool_hits(path) for path in plugin_files()}
        spelled = {name: tools for name, tools in spelled.items() if tools}
        new = {name: tools for name, tools in spelled.items() if name not in OS_TOOL_ALLOWLIST}
        self.assertEqual(new, {}, "a file spells an OS tool outside the allowlist; reach the tool through its owner's seam")

    def test_allowlist_has_no_stale_entries(self):
        stale = [name for name in OS_TOOL_ALLOWLIST if not (PLUGINS / name).is_file() or not os_tool_hits(PLUGINS / name)]
        self.assertEqual(stale, [], "allowlisted file no longer spells an OS tool or is gone: delete the entry")
        for name, reason in OS_TOOL_ALLOWLIST.items():
            self.assertTrue(len(reason) > 20, name)


class CephModules(unittest.TestCase):
    def test_lazy_imports_never_grow(self):
        counts = {}
        for path in ceph_scope():
            lazy = 0

            def visit(node, inside):
                nonlocal lazy
                for child in ast.iter_child_nodes(node):
                    deeper = inside or isinstance(child, (ast.FunctionDef, ast.AsyncFunctionDef, ast.Lambda))
                    if inside and isinstance(child, (ast.Import, ast.ImportFrom)):
                        lazy += 1
                    visit(child, deeper)

            visit(parse(path), False)
            if lazy:
                counts[relative(path)] = lazy
        grown = {name: (count, LAZY_IMPORTS.get(name, 0)) for name, count in counts.items() if count > LAZY_IMPORTS.get(name, 0)}
        self.assertEqual(grown, {}, "new lazy import in a Ceph module (found, allowed)")
        self.assertEqual(sorted(set(LAZY_IMPORTS) - set(counts)), [], "baseline names a file with no lazy import: delete the entry")

    def test_cross_module_global_writes_never_grow(self):
        found = collections.defaultdict(set)
        for path in ceph_scope():
            for node in ast.walk(parse(path)):
                if isinstance(node, ast.Global):
                    found[relative(path)].update("global " + name for name in node.names)
                targets = []
                if isinstance(node, ast.Assign):
                    targets = [item for target in node.targets for item in (target.elts if isinstance(target, ast.Tuple) else [target])]
                elif isinstance(node, (ast.AugAssign, ast.AnnAssign)):
                    targets = [node.target]
                for target in targets:
                    if not (isinstance(target, ast.Attribute) and isinstance(target.ctx, ast.Store) and CONSTANT.match(target.attr)):
                        continue
                    owner = target.value.id if isinstance(target.value, ast.Name) else "[]" if isinstance(target.value, ast.Subscript) else None
                    if owner and owner not in ("self", "cls"):
                        found[relative(path)].add("store %s.%s" % (owner, target.attr.lstrip("_")))
        self.assertEqual({name: sorted(writes) for name, writes in found.items()},
                         {name: sorted(writes) for name, writes in GLOBAL_WRITES.items()},
                         "Ceph module global state changed; the baseline may only shrink")

    def test_worker_bundles_match_the_shipped_sources(self):
        names = bundles()
        shipped = tuple(name for name in tuple_of_names(TRANSPORT, "shipped_native_sources", "modules"))
        self.assertEqual(shipped, tuple(name for name in names["native"] if name != "ceph_native_worker"), "native bundle and shipped sources")
        self.assertEqual(self.package_tuple(), names["package"], "package bundle and shipped sources")
        for label, bundle in names.items():
            self.assertEqual(len(bundle), len(set(bundle)), label + " bundle lists a module twice")
            for name in bundle:
                self.assertTrue((UTILS / (name + ".py")).is_file(), "%s bundle names a missing module %s" % (label, name))

    def package_tuple(self):
        """The module tuple the package worker is sent, the one assignment of `modules` that precedes ceph_package_worker."""
        for node in ast.walk(parse(TRANSPORT)):
            if isinstance(node, ast.FunctionDef):
                text = ast.get_source_segment(read(TRANSPORT), node) or ""
                if "inspect.getsource(ceph_package_worker)" in text:
                    return tuple_of_names(TRANSPORT, node.name, "modules")
        raise AssertionError("ceph_transport no longer ships the package worker")

    def test_bundled_modules_import_only_bundled_modules_at_load(self):
        for label, bundle in bundles().items():
            for position, name in enumerate(bundle):
                tree = parse(UTILS / (name + ".py"))
                body = list(tree.body) + [item for node in tree.body if isinstance(node, ast.If) for item in node.body]
                for node in body:
                    imported = []
                    if isinstance(node, ast.ImportFrom) and node.module == PACKAGE:
                        imported = [alias.name for alias in node.names]
                    elif isinstance(node, ast.ImportFrom) and node.module and node.module.startswith(PACKAGE + "."):
                        imported = [node.module.rsplit(".", 1)[1]]
                    for dependency in imported:
                        self.assertIn(dependency, bundle, "%s bundle: %s imports %s at load, but the worker does not ship it" % (label, name, dependency))
                        if label == "package":
                            self.assertLess(bundle.index(dependency), position + 1,
                                            "package bundle: %s imports %s before the loader runs it" % (name, dependency))


if __name__ == "__main__":
    unittest.main()
