"""Ceph host preparation through the user's pinned vendor cephadm-ansible preflight playbook (B1370, D308).

Before the run Bootwright proves the tool's files: every file, directory and link of the tool and of the collections
its run loads equals the file list of its installed package header, whose signature names a trusted signer, and every
variable and switch Bootwright sets is one the pinned tool declares or reads. It lists the tool's own task names for
the plan, as information. Under the shared host-packages lock it removes what an earlier cut-off run left, records
the host packages and settings in a pending attempt row, publishes the local repository and runs the
tool in a private mount namespace whose repository directory holds only the tool's own repository file and whose
package manager configuration loads no plugin, so no other repository is visible. After the run it removes the
local repository, proves the whole package delta lies in the frozen closure, and
proves the time service, firewall, SELinux and registries configuration as expected. Recovery re-runs the idempotent
tool and computes the delta from the pending row's before-inventory, never from a fresh read. The lock reaches the
run by an inherited descriptor and an independent watchdog limits how long the run can keep holding it. Preflight
requires the package transaction's signer keys already installed and never erases an RPM key. No tool-written text reaches a refusal.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int.
# pylint: disable=unidiomatic-typecheck

import contextlib
import hashlib
import os
import posixpath
import re
import shutil
import stat
import sys
import time

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process, canonical_json, ceph_native, ceph_prerequisites, host_lock,
)

TOOL = "/usr/share/cephadm-ansible"
TOOL_PACKAGE = "cephadm-ansible"
PLAYBOOK = "cephadm-preflight.yml"
DEFAULTS = "roles/ceph_defaults/defaults/main.yml"
EXECUTABLE = "/usr/bin/ansible-playbook"
UNSHARE = "/usr/bin/unshare"
TIMEOUT = "/usr/bin/timeout"
SHELL = "/usr/bin/sh"
RPM = "/usr/bin/rpm"
SYSTEMCTL = "/usr/bin/systemctl"
COLLECTIONS = "/usr/share/ansible/collections/ansible_collections"
COLLECTION_PACKAGES = {"ansible-collection-ansible-posix": "ansible/posix", "ansible-collection-community-general": "community/general"}
REPOSITORIES = "/etc/yum.repos.d"
DNF_CONFIGURATION = "/etc/dnf/dnf.conf"
REPOSITORY_FILE = REPOSITORIES + "/ceph_custom.repo"
REPOSITORY_SECTION = "ceph_custom"
REGISTRIES = "/etc/containers/registries.conf"
SELINUX_CONFIG = "/etc/selinux/config"
SELINUX_ENFORCE = "/sys/fs/selinux/enforce"
SIGNERS_FILE = "signers.asc"
ROOT = "/var/lib/bootwright/ceph-packages"
ATTEMPT = "preflight.json"
ATTEMPT_VERSION = "ceph-preflight-attempt-v1"
LOCK = "host-packages.lock"
LOCK_WAIT = 300
BUDGET = 1800
KILL_GRACE = 10
READBACK_RESERVE = 180
OUTPUT_LIMIT = 4 << 20
FILE_LIMIT = 256 << 10
RUNTIME_FILE_LIMIT = 32 << 20
TREE_LIMIT = 16384
FIREWALL_SWITCH = "ceph_defaults_configure_firewalld"
ORIGIN = "custom"
SELINUX_OWNERS = ("managed", "external")
PATH = "/usr/sbin:/usr/bin:/sbin:/bin"
PLUGIN_PATHS = ("action_plugins", "become_plugins", "cache_plugins", "callback_plugins", "cliconf_plugins", "connection_plugins",
                "filter_plugins", "httpapi_plugins", "inventory_plugins", "library", "lookup_plugins", "module_utils",
                "netconf_plugins", "shell_plugins", "strategy_plugins", "terminal_plugins", "test_plugins", "vars_plugins")
PYTHON_WRAPPER = """#!/bin/sh
exec /usr/bin/python3 -I -S -B -X "pycache_prefix=${0%/*}/pycache" -c '
import runpy
import sys
sys.path.insert(0, sys.argv[1])
sys.argv = sys.argv[2:]
if sys.argv[0] == "-c":
    exec(compile(sys.argv.pop(1), "<string>", "exec"), {"__name__": "__main__"})
elif sys.argv[0] == "-":
    exec(compile(sys.stdin.buffer.read(), "<stdin>", "exec"), {"__name__": "__main__", "__file__": "<stdin>"})
else:
    runpy.run_path(sys.argv[0], run_name="__main__")
' "${0%/*}/python" "$@"
"""
# The namespace lends the run only its scratch repository, package configuration and verified code trees.
# The fixed script receives every path as a positional argument.
ISOLATE = (
    'mount --bind "$1" ' + REPOSITORIES + ' && mount -o bind,ro "$2" ' + DNF_CONFIGURATION
    + ' && mount -o bind,ro "$3" ' + TOOL + ' && mount -o bind,ro "$4" ' + COLLECTIONS + ' && shift 4 && exec "$@"'
)
HOST = re.compile(r"[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*")
FINGERPRINT = re.compile(r"[0-9A-F]{40}")
NEVRA = re.compile(r"[A-Za-z0-9_.+-]{1,256}-[0-9]{1,10}:[A-Za-z0-9_.+~^]{1,128}-[A-Za-z0-9_.+~^]{1,128}\.[a-z0-9_]{1,32}")
SHA256 = re.compile(r"[0-9a-f]{64}")
STATE = re.compile(r"[A-Za-z0-9_.-]{1,64}")
REPOSITORY_DIRECTORY = re.compile(r"repo-([0-9a-f]{64})")
FILE_QUERY = "%{FILEDIGESTALGO}\\n[%{FILEMODES}\\t%{FILEDIGESTS}\\t%{FILELINKTOS}\\t%{FILENAMES}\\n]"
PACKAGE_QUERY = "%{NAME}-%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}\\n"

IMPORT_PLAYBOOK = ("import_playbook", "ansible.builtin.import_playbook")
INCLUDE_TASKS = ("include_tasks", "import_tasks", "ansible.builtin.include_tasks", "ansible.builtin.import_tasks")
INCLUDE_ROLE = ("import_role", "include_role", "ansible.builtin.import_role", "ansible.builtin.include_role")
NESTED = ("block", "rescue", "always")
PLAY_TASKS = ("pre_tasks", "tasks", "post_tasks", "handlers")


def failure(reason, cause):
    return ceph_native.NativeFailure(reason, "cephadm-ansible preflight", cause)


def unsupported(coordinate):
    """The frozen tool asks for something the admission does not know; only the authored coordinate is named."""
    return ceph_native.NativeFailure("preflight-unsupported", "cephadm-ansible " + coordinate,
                                     "the pinned preflight lacks a file, variable, switch or package list Bootwright uses")


def validate_request(preflight):
    """The closed per-host preflight member of the frozen host request."""
    ceph_native.require(isinstance(preflight, dict) and set(preflight) == {"playbook", "origin", "packages", "upgrade", "signers"}, "request")
    ceph_native.require(preflight["playbook"] == PLAYBOOK and preflight["origin"] == ORIGIN and preflight["upgrade"] is False, "request")
    packages, signers = preflight["packages"], preflight["signers"]
    known = set(ceph_prerequisites.preflight_packages(ceph_prerequisites.CONDITIONS - {ceph_prerequisites.ALWAYS}))
    ceph_native.require(type(packages) is list and packages == sorted(set(packages)) and set(packages) <= known
                        and all(type(name) is str for name in packages), "request")
    ceph_native.require(type(signers) is list and 0 < len(signers) <= MAX_SIGNERS and signers == sorted(set(signers))
                        and all(type(value) is str and FINGERPRINT.fullmatch(value) for value in signers), "request")
    return preflight


SIGNER_ROLES = ("ceph", "platform")
MAX_SIGNERS = 16
ARMOR = b"-----BEGIN PGP PUBLIC KEY BLOCK-----"


def signer_material(declared):
    """The run's trusted signers from the request's declared package signers (packages.signers): declared maps each signer
    role to the keys its blocks hold, fingerprint to armored key, as the package verification derives them. It returns the
    sorted fingerprints the admission trusts and the key file the tool's repository checks signatures against."""
    ceph_native.require(isinstance(declared, dict) and declared and set(declared) <= set(SIGNER_ROLES), "package-signature")
    keys = {}
    for role in sorted(declared):
        ceph_native.require(isinstance(declared[role], dict) and declared[role], "package-signature")
        for fingerprint, block in declared[role].items():
            ceph_native.require(isinstance(fingerprint, str) and FINGERPRINT.fullmatch(fingerprint.upper()) is not None
                                and isinstance(block, bytes) and block.lstrip().startswith(ARMOR) and len(block) <= 64 << 10, "package-signature")
            keys[fingerprint.upper()] = block.strip() + b"\n"
    ceph_native.require(len(keys) <= MAX_SIGNERS, "package-signature")
    return sorted(keys), b"".join(keys[fingerprint] for fingerprint in sorted(keys))


def selinux_owner(host):
    """Who owns the host's SELinux enforcement, from the frozen request's host entry."""
    owner = host.get("selinux") if isinstance(host, dict) else None
    ceph_native.require(owner in SELINUX_OWNERS, "request")
    return owner


def header_files(query, arguments):
    """A package header's own file list: path to (kind, digest or link target); the header is the authority."""
    try:
        lines = query([*arguments[:-1], "--qf", FILE_QUERY, "--", arguments[-1]]).decode("utf-8").split("\n")
    except UnicodeError:
        raise ceph_native.Refusal("preflight-unsupported") from None
    ceph_native.require(len(lines) >= 2 and lines[0] == "8" and lines[-1] == "", "preflight-unsupported")
    files = {}
    for line in lines[1:-1]:
        fields = line.split("\t")
        ceph_native.require(len(fields) == 4 and fields[0].isdigit() and fields[3].startswith("/") and fields[3] not in files, "preflight-unsupported")
        mode = int(fields[0])
        if stat.S_ISREG(mode):
            ceph_native.require(SHA256.fullmatch(fields[1]) is not None, "preflight-unsupported")
            files[fields[3]] = ("file", fields[1])
        elif stat.S_ISDIR(mode):
            files[fields[3]] = ("directory", "")
        else:
            ceph_native.require(stat.S_ISLNK(mode) and fields[2], "preflight-unsupported")
            files[fields[3]] = ("link", fields[2])
    return files


def file_digest(path):
    descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    with os.fdopen(descriptor, "rb") as stream:
        status = os.fstat(stream.fileno())
        ceph_native.require(stat.S_ISREG(status.st_mode) and status.st_uid == os.geteuid() and not status.st_mode & 0o022,
                            "preflight-unsupported")
        digest = hashlib.sha256()
        for block in iter(lambda: stream.read(1 << 20), b""):
            digest.update(block)
    return digest.hexdigest()


def verify_tree(prefix, files, root="/"):
    """Every entry under prefix, and nothing else, is the header's: type, owner, mode, content digest or link target."""
    expected = {path: entry for path, entry in files.items() if path == prefix or path.startswith(prefix + "/")}
    ceph_native.require(expected.get(prefix, ("", ""))[0] == "directory", "preflight-unsupported")
    pending, seen = [prefix], set()
    try:
        while pending:
            path = pending.pop()
            seen.add(path)
            ceph_native.require(path in expected and len(seen) <= TREE_LIMIT, "preflight-unsupported")
            real = posixpath.join(root, path.lstrip("/"))
            info = os.lstat(real)
            writable = not stat.S_ISLNK(info.st_mode) and info.st_mode & 0o022
            ceph_native.require(info.st_uid == os.geteuid() and not writable, "preflight-unsupported")
            kind, value = expected[path]
            if kind == "directory":
                ceph_native.require(stat.S_ISDIR(info.st_mode), "preflight-unsupported")
                pending.extend(path + "/" + name for name in sorted(os.listdir(real)))
            elif kind == "file":
                ceph_native.require(stat.S_ISREG(info.st_mode) and file_digest(real) == value, "preflight-unsupported")
            else:
                ceph_native.require(stat.S_ISLNK(info.st_mode) and os.readlink(real) == value, "preflight-unsupported")
    except OSError:
        raise ceph_native.Refusal("preflight-unsupported") from None
    ceph_native.require(seen == set(expected), "preflight-unsupported")
    return expected


def installed_package(query, name):
    """The installed package's NEVRA, used only to look up its already authenticated archive."""
    try:
        lines = query(["-q", "--qf", PACKAGE_QUERY, "--", name]).decode("utf-8").split("\n")
    except UnicodeError:
        raise ceph_native.Refusal("preflight-unsupported") from None
    ceph_native.require(len(lines) == 2 and lines[1] == "", "preflight-unsupported")
    ceph_native.require(NEVRA.fullmatch(lines[0]) is not None, "preflight-unsupported")
    return lines[0]


def package_files(query, archives, name):
    """Read file authority from the signature-verified frozen RPM of the exact installed NEVRA."""
    installed = installed_package(query, name)
    ceph_native.require(installed in archives, "preflight-unsupported")
    return installed, header_files(query, ["-qp", archives[installed]])


def python_entries(query, archives, ansible, ansible_files):
    """The runtime's importable files from the authenticated ansible-core and Python dependency packages."""
    version = "%d.%d" % sys.version_info[:2]
    prefixes = tuple("/usr/%s/python%s/site-packages/" % (lib, version) for lib in ("lib", "lib64"))
    files = dict(ansible_files)
    for package, archive in sorted(archives.items()):
        if package != ansible and re.match(r"python3(?:\.[0-9]+)?-", package):
            for path, entry in header_files(query, ["-qp", archive]).items():
                if path.startswith(prefixes) and entry[0] != "directory":
                    ceph_native.require(path not in files or files[path] == entry, "preflight-unsupported")
                    files[path] = entry
    runtime = {}
    for path, (kind, digest) in sorted(files.items()):
        prefix = next((prefix for prefix in prefixes if path.startswith(prefix)), None)
        if prefix is None or kind == "directory" or path.endswith((".pyc", ".pth")):
            continue
        relative = path[len(prefix):]
        ceph_native.require(kind == "file" and relative not in runtime and posixpath.normpath(relative) == relative
                            and not relative.startswith(("/", "../")), "preflight-unsupported")
        runtime[relative] = (path, digest)
    ceph_native.require(len(runtime) <= TREE_LIMIT and "ansible/__init__.py" in runtime and "dnf/__init__.py" in runtime, "preflight-unsupported")
    return runtime


def prove_tool(query, archives, coordinate, root="/"):
    """Bind the tool, collections, executable and Python runtime to independently authenticated frozen RPM files."""
    try:
        packages = {TOOL_PACKAGE: TOOL}
        packages.update({name: COLLECTIONS + "/" + relative for name, relative in COLLECTION_PACKAGES.items()})
        trees = {}
        for name, prefix in packages.items():
            unused, files = package_files(query, archives, name)
            trees[prefix] = verify_tree(prefix, files, root)
        owner = query(["-qf", "--qf", "%{NAME}\\n", "--", EXECUTABLE]).decode("utf-8").strip()
        ceph_native.require(re.fullmatch(r"[A-Za-z0-9_.+-]{1,256}", owner) is not None, "preflight-unsupported")
        ansible, ansible_files = package_files(query, archives, owner)
        kind, digest = ansible_files.get(EXECUTABLE, ("", ""))
        ceph_native.require(kind == "file" and file_digest(posixpath.join(root, EXECUTABLE.lstrip("/"))) == digest, "preflight-unsupported")
        runtime = python_entries(query, archives, ansible, ansible_files)
    except (OSError, UnicodeError):
        raise unsupported(coordinate) from None
    except ceph_native.Refusal as refusal:
        if str(refusal) == "preflight-unsupported":
            raise unsupported(coordinate) from None
        raise
    return trees, ansible, runtime, digest


class Tree:
    """The frozen tool's files, read once each, bounded, never through a link, and digested."""

    def __init__(self, root=TOOL, reader=None):
        self.root = root
        self.reader = reader or (lambda path: ceph_native.read_regular(path, maximum=FILE_LIMIT))
        self.digests = {}
        self.texts = {}

    def text(self, relative):
        ceph_native.require(relative == posixpath.normpath(relative) and not relative.startswith(("/", "..")), "preflight-unsupported")
        if relative not in self.texts:
            try:
                data = self.reader(posixpath.join(self.root, relative))
                self.texts[relative] = data.decode("utf-8")
            except (OSError, KeyError, UnicodeError):
                raise ceph_native.Refusal("preflight-unsupported") from None
            self.digests[relative] = hashlib.sha256(data).hexdigest()
        return self.texts[relative]

    def document(self, relative):
        try:
            import yaml
        except ImportError:
            raise ceph_native.Refusal("preflight-unsupported") from None
        try:
            return yaml.safe_load(self.text(relative))
        except yaml.YAMLError:
            raise ceph_native.Refusal("preflight-unsupported") from None


def named(item, names):
    """A task's own name, kept only to list the vendor tasks in the plan; it decides nothing."""
    ceph_native.require(isinstance(item, dict), "preflight-unsupported")
    if isinstance(item.get("name"), str) and len(names) < 512:
        names.append(item["name"])


def reference(item, keys):
    found = [item[key] for key in keys if key in item]
    ceph_native.require(len(found) <= 1, "preflight-unsupported")
    return found[0] if found else None


def role_tasks(role):
    ceph_native.require(isinstance(role, dict) and isinstance(role.get("name"), str) and "/" not in role["name"], "preflight-unsupported")
    entry = role.get("tasks_from", "main")
    ceph_native.require(isinstance(entry, str) and "/" not in entry, "preflight-unsupported")
    return "roles/" + role["name"] + "/tasks/" + (entry if entry.endswith((".yml", ".yaml")) else entry + ".yml")


def walk_tasks(tree, directory, tasks, seen, names):
    ceph_native.require(isinstance(tasks, list), "preflight-unsupported")
    for task in tasks:
        named(task, names)
        for key in NESTED:
            if key in task:
                walk_tasks(tree, directory, task[key], seen, names)
        included = reference(task, INCLUDE_TASKS)
        if included is not None:
            ceph_native.require(isinstance(included, str), "preflight-unsupported")
            walk_file(tree, posixpath.normpath(posixpath.join(directory, included)), seen, names, plays=False)
        role = reference(task, INCLUDE_ROLE)
        if role is not None:
            walk_file(tree, role_tasks(role), seen, names, plays=False)


def walk_file(tree, relative, seen, names, plays):
    if relative in seen:
        return
    seen.add(relative)
    document = tree.document(relative)
    directory = posixpath.dirname(relative)
    if not plays:
        walk_tasks(tree, directory, document, seen, names)
        return
    ceph_native.require(isinstance(document, list) and document, "preflight-unsupported")
    for play in document:
        named(play, names)
        imported = reference(play, IMPORT_PLAYBOOK)
        if imported is not None:
            ceph_native.require(isinstance(imported, str), "preflight-unsupported")
            walk_file(tree, posixpath.normpath(posixpath.join(directory, imported)), seen, names, plays=True)
            continue
        ceph_native.require(not play.get("roles"), "preflight-unsupported")
        for key in PLAY_TASKS:
            if key in play:
                walk_tasks(tree, directory, play[key], seen, names)


def admit(tree, coordinate, expected):
    """Read and admit the frozen preflight before any effect; expected maps each tool file to its header digest."""
    try:
        seen, names = set(), []
        walk_file(tree, PLAYBOOK, seen, names, plays=True)
        defaults = tree.document(DEFAULTS)
        ceph_native.require(isinstance(defaults, dict), "preflight-unsupported")
        lists = {key: defaults.get(key) for key in ("ceph_defaults_ceph_pkgs", "ceph_defaults_infra_pkgs")}
        ceph_native.require(all(type(value) is list and value and all(type(name) is str for name in value)
                                for value in lists.values()), "preflight-unsupported")
        ceph_native.require(isinstance(expected, dict) and all(expected.get(name) == digest for name, digest in tree.digests.items()),
                            "preflight-unsupported")
    except ceph_native.Refusal as refusal:
        if str(refusal) == "preflight-unsupported":
            raise unsupported(coordinate) from None
        raise
    return {"digests": dict(sorted(tree.digests.items())), "tasks": names, "defaults": defaults,
            "cephPackages": lists["ceph_defaults_ceph_pkgs"], "infraPackages": lists["ceph_defaults_infra_pkgs"],
            "firewallSwitch": FIREWALL_SWITCH in defaults,
            "text": "\n".join(tree.texts[name] for name in sorted(tree.texts))}


def repository_path(plan_digest, root=ROOT):
    ceph_native.require(ceph_native.digest(plan_digest), "request")
    return posixpath.join(root, "repo-" + plan_digest)


def variables(preflight, admitted, coordinate, plan_digest, root=ROOT):
    """The extra variables of the run: every one the frozen tool declares or reads, and nothing an operator wrote."""
    packages = set(preflight["packages"])
    ceph, infra = admitted["cephPackages"], admitted["infraPackages"]
    if not set(ceph) | set(infra) <= ceph_prerequisites.vendor_packages() or not set(ceph) <= packages:
        raise unsupported(coordinate)
    repository = repository_path(plan_digest, root)
    values = {"ceph_defaults_ceph_origin": ORIGIN, "custom_repo_url": "file://" + repository,
              "custom_repo_gpgkey": "file://" + posixpath.join(repository, SIGNERS_FILE),
              "ceph_defaults_upgrade_ceph_packages": False, "ceph_defaults_ceph_pkgs": sorted(ceph),
              "ceph_defaults_infra_pkgs": sorted(packages - set(ceph)), "set_insecure_registries": False}
    if admitted["firewallSwitch"]:
        values[FIREWALL_SWITCH] = False
    for name in values:
        if name not in admitted["defaults"] and re.search(r"\b" + re.escape(name) + r"\b", admitted["text"]) is None:
            raise unsupported(coordinate)
    values["ansible_become"] = False
    return values


def configuration(scratch):
    """A private configuration: no inherited Ansible setting, plugin path, log, fact cache or callback beyond the bounded result,
    and collections only from the scratch view of the proved collection directories."""
    plugin_paths = tuple(name + " = " + posixpath.join(scratch, "empty-plugins") for name in PLUGIN_PATHS)
    return "\n".join((
        "[defaults]", "stdout_callback = ansible.posix.json", "callbacks_enabled =", "retry_files_enabled = False",
        "fact_caching = memory", "nocolor = True", "interpreter_python = auto_silent", "host_key_checking = False",
        "collections_path = " + posixpath.join(scratch, "collections"), "collections_scan_sys_path = False",
        "roles_path = " + posixpath.join(scratch, "vendor", "roles"), *plugin_paths,
        "local_tmp = " + posixpath.join(scratch, "local"), "remote_tmp = " + posixpath.join(scratch, "remote"), ""))


def dnf_configuration(scratch):
    """The namespace's package manager configuration: only the bound repository directory, no plugin (no subscription
    repository regeneration), no weak dependency the frozen solve did not install, signatures checked, metadata in scratch."""
    return "\n".join((
        "[main]", "gpgcheck=1", "localpkg_gpgcheck=1", "installonly_limit=3", "clean_requirements_on_remove=False", "best=True",
        "skip_if_unavailable=False", "install_weak_deps=False", "plugins=0", "reposdir=" + REPOSITORIES,
        "cachedir=" + posixpath.join(scratch, "dnf-cache"), "keepcache=False", ""))


def environment(scratch):
    return {"PATH": PATH, "HOME": posixpath.join(scratch, "home"), "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8",
            "ANSIBLE_CONFIG": posixpath.join(scratch, "ansible.cfg"), "ANSIBLE_NOCOLOR": "1",
            "ANSIBLE_LOCAL_TEMP": posixpath.join(scratch, "local"), "ANSIBLE_REMOTE_TEMP": posixpath.join(scratch, "remote")}


def command(host, scratch, seconds=BUDGET):
    ceph_native.require(isinstance(host, str) and len(host) <= 253 and HOST.fullmatch(host) is not None, "request")
    return [TIMEOUT, "--kill-after=%s" % KILL_GRACE, str(seconds),
            UNSHARE, "--mount", "--propagation", "private", "--", SHELL, "-c", ISOLATE, "preflight",
            posixpath.join(scratch, "yum.repos.d"), posixpath.join(scratch, "dnf.conf"),
            posixpath.join(scratch, "vendor"), posixpath.join(scratch, "collections", "ansible_collections"),
            posixpath.join(scratch, "python-isolated"), posixpath.join(scratch, "ansible-playbook"), "-c", "local", "-i", host + ",",
            "--limit", host, "-e", "@" + posixpath.join(scratch, "vars.json"),
            posixpath.join(scratch, "vendor", PLAYBOOK)]


def copy_verified(source, destination, digest):
    """Copy one frozen code file from a descriptor and admit only the signed bytes."""
    try:
        descriptor = os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
        with os.fdopen(descriptor, "rb") as stream:
            status = os.fstat(stream.fileno())
            ceph_native.require(stat.S_ISREG(status.st_mode) and status.st_uid == os.geteuid() and not status.st_mode & 0o022
                                and 0 <= status.st_size <= RUNTIME_FILE_LIMIT,
                                "preflight-unsupported")
            data = stream.read(status.st_size + 1)
        ceph_native.require(len(data) == status.st_size and hashlib.sha256(data).hexdigest() == digest, "preflight-unsupported")
        with open(destination, "xb") as output:
            output.write(data)
    except OSError:
        raise ceph_native.Refusal("preflight-unsupported") from None


def stage_runtime(scratch, runtime, executable, root="/"):
    copy_verified(posixpath.join(root, EXECUTABLE.lstrip("/")), posixpath.join(scratch, "ansible-playbook"), executable)
    for relative, (path, digest) in runtime.items():
        destination = posixpath.join(scratch, "python", relative)
        os.makedirs(posixpath.dirname(destination), 0o700, exist_ok=True)
        copy_verified(posixpath.join(root, path.lstrip("/")), destination, digest)


def project_tree(prefix, files, destination, root):
    """Create a private tree from the frozen file list, rechecking each copied file's signed digest."""
    for path, (kind, value) in sorted(files.items()):
        relative = posixpath.relpath(path, prefix)
        ceph_native.require(not relative.startswith("../"), "preflight-unsupported")
        target = posixpath.join(destination, relative)
        if kind == "directory":
            os.makedirs(target, 0o700, exist_ok=True)
        elif kind == "file":
            copy_verified(posixpath.join(root, path.lstrip("/")), target, value)
        else:
            resolved = posixpath.normpath(posixpath.join(posixpath.dirname(path), value))
            ceph_native.require(resolved == prefix or resolved.startswith(prefix + "/"), "preflight-unsupported")
            os.symlink(posixpath.relpath(resolved, posixpath.dirname(path)), target)


def project_tool(scratch, trees, root="/"):
    """Use the projected vendor and collection trees for admission and execution."""
    project_tree(TOOL, trees[TOOL], posixpath.join(scratch, "vendor"), root)
    for relative in COLLECTION_PACKAGES.values():
        prefix = posixpath.join(COLLECTIONS, relative)
        project_tree(prefix, trees[prefix], posixpath.join(scratch, "collections", "ansible_collections", relative), root)
    return {path[len(TOOL) + 1:]: value for path, (kind, value) in trees[TOOL].items() if kind == "file"}


def stage(scratch, values, runtime, executable, root="/"):
    for name in ("home", "local", "remote", "pycache", "dnf-cache", "empty-plugins", "python"):
        os.mkdir(posixpath.join(scratch, name), 0o700)
    repository = posixpath.join(scratch, "yum.repos.d")
    os.mkdir(repository, 0o700)
    os.chmod(repository, 0o755, follow_symlinks=False)
    wrapper = posixpath.join(scratch, "python-isolated")
    values = dict(values, ansible_python_interpreter=wrapper)
    for name, data, mode in (("ansible.cfg", configuration(scratch).encode(), 0o600), ("dnf.conf", dnf_configuration(scratch).encode(), 0o644),
                             ("vars.json", canonical_json.canonical(values), 0o600), ("python-isolated", PYTHON_WRAPPER.encode(), 0o700)):
        descriptor = os.open(posixpath.join(scratch, name), os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, mode)
        with os.fdopen(descriptor, "wb") as stream:
            os.fchmod(stream.fileno(), mode)
            stream.write(data)
    stage_runtime(scratch, runtime, executable, root)


def launch(host, scratch, values, lock, runtime, executable, run=bounded_process.run, root="/", *, deadline=None, worker_lease=None):
    """One bounded run of the frozen playbook in its private namespace; only its exit status crosses back. The held host lock
    descriptor reaches the run, so the lock lasts as long as any process of it."""
    stage(scratch, values, runtime, executable, root)
    seconds = BUDGET
    if deadline is not None:
        seconds = min(seconds, int(deadline - time.monotonic()) - READBACK_RESERVE - 2 * KILL_GRACE)
    if seconds < 1:
        raise failure("preflight-failed", "the package worker has no time left for the playbook and its readback")
    descriptors = (lock,) if worker_lease is None else (lock, worker_lease)
    try:
        code = run(command(host, scratch, seconds), b"", seconds + 2 * KILL_GRACE, OUTPUT_LIMIT, environment=environment(scratch), cwd=scratch, session=True,
                   umask=0o022, pass_fds=descriptors)[0]
    except bounded_process.Failure as error:
        raise failure("preflight-failed", "the run ended without an exit: " + error.kind) from None
    if code != 0:
        raise failure("preflight-failed", "the run exited " + str(code))


STATES = ("chronyd", "firewalld", "selinux", "registries")
ACTIVE = ("enabled", "active")
ENFORCING = ("enforcing", "targeted", "1")


def validate_facts(facts):
    ceph_native.require(isinstance(facts, dict) and set(facts) == {"os", *STATES}, "evidence")
    typed = all(type(facts[key]) is tuple and all(type(value) is str and STATE.fullmatch(value) for value in facts[key]) for key in STATES)
    ceph_native.require(facts["os"] in ("rhel", "other") and typed, "evidence")
    return facts


def unit_state(command_runner, unit):
    values = []
    for verb in ("is-enabled", "is-active"):
        output = command_runner([SYSTEMCTL, verb, "--", unit], timeout=30, limit=4096)[1]
        word = output.decode("ascii", "replace").strip().split("\n")[0] or "unknown"
        values.append(word if STATE.fullmatch(word) else "unknown")
    return tuple(values)


def read_small(path, limit=64 << 10):
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
    except FileNotFoundError:
        return None
    with os.fdopen(descriptor, "rb") as stream:
        data = stream.read(limit + 1)
    ceph_native.require(len(data) <= limit, "evidence")
    return data


def selinux_state():
    config = (read_small(SELINUX_CONFIG) or b"").decode("utf-8", "replace")
    found = {"SELINUX": "absent", "SELINUXTYPE": "absent"}
    for line in config.splitlines():
        key, equals, value = line.strip().partition("=")
        if equals and key.strip() in found and STATE.fullmatch(value.strip()):
            found[key.strip()] = value.strip()
    enforce = (read_small(SELINUX_ENFORCE, 8) or b"absent").decode("ascii", "replace").strip()
    return (found["SELINUX"], found["SELINUXTYPE"], enforce if STATE.fullmatch(enforce) else "unknown")


def host_facts(platform_os, command_runner=ceph_native.bounded_command):
    """The host settings the run may touch, read read-only: time service, firewall, SELinux and the registries configuration."""
    registries = read_small(REGISTRIES, 1 << 20)
    return validate_facts({"os": "rhel" if platform_os == "rhel" else "other", "chronyd": unit_state(command_runner, "chronyd.service"),
                           "firewalld": unit_state(command_runner, "firewalld.service"), "selinux": selinux_state(),
                           "registries": ("absent",) if registries is None else (hashlib.sha256(registries).hexdigest(),)})


def require_preconditions(facts, admitted, selinux):
    """A pinned tool without the firewalld switch requires firewalld already enabled and active."""
    validate_facts(facts)
    ceph_native.require(selinux in SELINUX_OWNERS, "request")
    if facts["os"] != "rhel":
        raise failure("preflight-host", "the host is not a RHEL host the pinned preflight supports")
    if not admitted["firewallSwitch"] and facts["firewalld"] != ACTIVE:
        raise failure("preflight-firewall", "firewalld is not enabled and active, and the pinned preflight would enable it")


def changed_states(before, after, selinux):
    """The closed names of host settings the run left other than expected: time, firewall and registries unchanged; SELinux
    enforcing, and for a Bootwright-managed host exactly as before."""
    validate_facts(before)
    validate_facts(after)
    changed = [key for key in ("chronyd", "firewalld", "registries") if after[key] != before[key]]
    if after["chronyd"] != ACTIVE and "chronyd" not in changed:
        changed.append("chronyd")
    if after["selinux"] != ENFORCING or selinux == "managed" and after["selinux"] != before["selinux"]:
        changed.append("selinux")
    return sorted(changed)


def state_failure(changed):
    return failure("preflight-state", "changed: " + ", ".join(changed))


def repository_text(repository):
    """The repository file the tool's custom origin writes for the frozen inputs, as option pairs."""
    return {"baseurl": "file://" + repository, "enabled": "1", "gpgcheck": "1", "gpgkey": "file://" + posixpath.join(repository, SIGNERS_FILE),
            "name": "Ceph custom repo", "priority": "2"}


def parse_repository(data):
    section, options = None, {}
    for raw in data.decode("utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("[") and line.endswith("]"):
            ceph_native.require(section is None, "preflight-repository")
            section = line[1:-1]
            continue
        key, delimiter, value = line.partition("=")
        ceph_native.require(section is not None and delimiter and key.strip() not in options, "preflight-repository")
        options[key.strip()] = value.strip()
    return section, options


def sweep(root=ROOT, path=REPOSITORY_FILE):
    """Before any run: remove a repository file an earlier build's run left on the host, proved to be one the tool wrote
    for a Bootwright local repository, and every local repository an earlier cut-off run left."""
    try:
        data = ceph_native.read_regular(path, maximum=64 << 10)
    except FileNotFoundError:
        data = None
    except (ceph_native.Refusal, OSError) as error:
        raise repository_conflict(path) from error
    if data is not None:
        try:
            section, options = parse_repository(data)
        except (UnicodeError, ceph_native.Refusal):
            raise repository_conflict(path) from None
        base = options.get("baseurl", "")
        directory = base[len("file://" + root) + 1:] if base.startswith("file://" + root + "/") else ""
        if (section != REPOSITORY_SECTION or REPOSITORY_DIRECTORY.fullmatch(directory) is None
                or options != repository_text(posixpath.join(root, directory))):
            raise repository_conflict(path)
        os.unlink(path)
    try:
        names = sorted(os.listdir(root))
    except FileNotFoundError:
        names = []
    for name in names:
        if REPOSITORY_DIRECTORY.fullmatch(name):
            remove_repository(posixpath.join(root, name))
    if os.path.lexists(path):
        raise repository_conflict(path)


def repository_conflict(path):
    return failure("preflight-repository", "inspect " + path + " and move the conflicting repository file before retrying")


def remove_repository(repository):
    if os.path.lexists(repository):
        ceph_native.require(os.path.isdir(repository) and not os.path.islink(repository), "preflight-repository")
        shutil.rmtree(repository)
    ceph_native.require(not os.path.lexists(repository), "preflight-repository")


def encode_facts(facts):
    return {key: list(value) if type(value) is tuple else value for key, value in facts.items()}


def decode_facts(value):
    ceph_native.require(isinstance(value, dict) and set(value) == {"os", *STATES}, "package-journal")
    ceph_native.require(all(type(value[key]) is list for key in STATES), "package-journal")
    return validate_facts({key: tuple(item) if type(item) is list else item for key, item in value.items()})


DELTA = ("added", "removed", "changed")
PENDING_KEYS = frozenset(("version", "binding", "planDigest", "toolSHA256", "ansible", "before", "host", "state"))


def attempt(identity, before, host, state, delta=None):
    row = dict(identity, version=ATTEMPT_VERSION, before=before, host=encode_facts(host), state=state)
    if delta is not None:
        row.update(delta)
    return row


def sorted_names(values, pattern):
    return type(values) is list and values == sorted(set(values)) and all(type(v) is str and pattern.fullmatch(v) for v in values)


def validate_row(row, identity):
    ceph_native.require(isinstance(row, dict) and row.get("version") == ATTEMPT_VERSION
                        and all(row.get(key) == value for key, value in identity.items()), "package-journal")
    ceph_native.require(row.get("state") in ("pending", "complete", "drifted")
                        and set(row) == (PENDING_KEYS if row["state"] == "pending" else PENDING_KEYS | set(DELTA)), "package-journal")
    ceph_native.require(all(sorted_names(row.get(name, []), NEVRA) for name in ("before", "added", "removed")), "package-journal")
    ceph_native.require(sorted_names(row.get("changed", []), re.compile(r"[A-Za-z0-9_.+-]{1,256}\.[a-z0-9_]{1,32}")), "package-journal")
    decode_facts(row["host"])
    return row


def name_arch(nevra):
    name, unused, rest = nevra.rpartition("-")
    return name.rpartition("-")[0] + "." + rest.rpartition(".")[2]


def package_delta(before, after, closure):
    """The whole package change of the run, and whether it stays in the frozen closure: every added identity is a closure
    package, and every removed identity was replaced by one of the same name and architecture."""
    added = sorted(set(after) - set(before))
    removed = sorted(set(before) - set(after))
    replaced = {name_arch(value) for value in added}
    changed = sorted(replaced & {name_arch(value) for value in removed})
    inside = set(added) <= set(closure) and all(name_arch(value) in replaced for value in removed)
    return {"added": added, "removed": removed, "changed": changed}, inside


def busy(error):
    return ceph_native.NativeFailure("ceph-host-packages-busy", "host packages lock", "held by " + error.holder if error.holder else "held")


@contextlib.contextmanager
def held(holder, root):
    """The host-packages lock, waited for within its bound, as an inheritable descriptor the run keeps."""
    deadline = time.monotonic() + LOCK_WAIT
    while True:
        try:
            descriptor = host_lock.hold(LOCK, holder, inherit=True, root=root)
            break
        except host_lock.Busy as error:
            if time.monotonic() >= deadline:
                raise busy(error) from None
            time.sleep(0.05)
    try:
        yield descriptor
    finally:
        host_lock.release(descriptor)


class Run:
    """The effect-bearing collaborators of one host's preflight; tests replace each.

    inventory lists installed NEVRAs; proof says whether a list is the frozen after inventory; closure lists the frozen
    closure's NEVRAs; facts reads host_facts; sweep removes what an earlier
    run left; publish builds the local repository; launcher runs the tool with the lock descriptor; remove deletes the local
    repository; selinux is the frozen SELinux owner."""

    def __init__(self, inventory, proof, closure, facts, sweep_left, publish, launcher, remove, selinux, holder,
                 lock_root=host_lock.ROOT):
        self.inventory = inventory
        self.proof = proof
        self.closure = closure
        self.facts = facts
        self.sweep = sweep_left
        self.publish = publish
        self.launcher = launcher
        self.remove = remove
        self.selinux = selinux
        self.holder = holder
        self.lock_root = lock_root


@contextlib.contextmanager
def cleaned(run):
    """The local repository goes on every path; on a failed path the original failure stays the one raised,
    and the pending row lets the next run finish what a failed cleanup left."""
    try:
        yield
    except BaseException:
        with contextlib.suppress(Exception):
            run.remove()
        raise
    run.remove()


def complete_row(run, row):
    ceph_native.require(run.proof(sorted(run.inventory())), "package-drift")
    changed = changed_states(decode_facts(row["host"]), run.facts(), run.selinux)
    if changed:
        raise state_failure(changed)
    return {"changed": False, "added": row["added"], "ansible": row["ansible"]}


def prepare(journal, identity, run, preconditions=None):
    """The attempt row's state machine, wholly under the host-packages lock. identity is the row's binding, planDigest,
    toolSHA256 and the ansible-playbook package NEVRA. A complete row skips the launch once its frozen proofs still hold."""
    with held(run.holder, run.lock_root) as lock:
        row = journal.read(ATTEMPT)
        if row is not None:
            validate_row(row, identity)
            if row["state"] == "drifted":
                raise failure("package-drift", "compare the recorded preflight package changes with the frozen package plan before retrying")
        if preconditions is not None:
            preconditions()
        run.sweep()
        if row is not None and row["state"] == "complete":
            return complete_row(run, row)
        if row is None:
            row = attempt(identity, sorted(run.inventory()), run.facts(), "pending")
            journal.write(ATTEMPT, row)
        with cleaned(run):
            run.publish()
            run.launcher(lock)
        after = sorted(run.inventory())
        host = run.facts()
        delta, inside = package_delta(row["before"], after, run.closure)
        final = attempt(identity, row["before"], decode_facts(row["host"]),
                        "complete" if inside and run.proof(after) else "drifted", delta)
        journal.refresh(ATTEMPT, row, final)
    ceph_native.require(final["state"] == "complete", "package-drift")
    changed = changed_states(decode_facts(row["host"]), host, run.selinux)
    if changed:
        raise state_failure(changed)
    return {"changed": True, "added": delta["added"], "ansible": identity["ansible"]}
