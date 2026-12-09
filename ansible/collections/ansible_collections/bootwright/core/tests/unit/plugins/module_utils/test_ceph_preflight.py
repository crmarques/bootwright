"""The vendor cephadm-ansible preflight: admission of the frozen tool, frozen inputs, no-op proofs, lock and the attempt row.

The captures under data/cephadm_preflight were read from the signature-verified frozen RPMs (their SHA-256 is recorded);
the synthetic tree reproduces each release's play, import and task structure under the captured names.
"""

import hashlib
import json
import os
import pathlib
import stat
import subprocess
import sys
import threading

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import (
    bounded_process, ceph_native, ceph_preflight, ceph_prerequisites, host_lock, native_resolution,
)

DATA = pathlib.Path(__file__).parent / "data" / "cephadm_preflight"
RELEASES = ("5.0.3-1.el9cp", "5.0.4-2.el9cp")
SIGNER = "0123456789ABCDEF0123456789ABCDEF01234567"
PLAN = "a" * 64
BINDING = "b" * 64
TOOL = "c" * 64


def capture(release):
    return json.loads((DATA / (release + ".json")).read_text())


def task_list(names, references):
    return [dict({"name": name}, **references.get(name, {})) for name in names]


def synthetic(release):
    """Files with the captured structure: every task name, the imports, the include and the role."""
    data = capture(release)
    tasks = data["tasks"]
    prerequisites = tasks["cephadm-preflight.yml"][2:-1]
    references = {"Import_role ceph_defaults": {"ansible.builtin.import_role": {"name": "ceph_defaults"}},
                  "Run Preflight Checks": {"ansible.builtin.include_tasks": "checks.yml"},
                  "Import ceph_defaults Role": {"ansible.builtin.import_role": {"name": "ceph_defaults"}}}
    text = " ".join(data["referenced"])
    files = {
        "cephadm-preflight.yml": [
            {"name": "Variables validations", "ansible.builtin.import_playbook": "validate/preflight.yml"},
            {"name": "Pre-requisites playbook", "hosts": "all", "vars": {"packages_to_uninstall": data["packagesToUninstall"], "refs": text},
             "tasks": task_list(prerequisites, references)},
            {"name": tasks["cephadm-preflight.yml"][-1], "ansible.builtin.import_playbook": "cephadm-set-container-insecure-registries.yml"}],
        "validate/preflight.yml": [
            {"name": "Import playbook insecure-registries.yml", "ansible.builtin.import_playbook": "insecure-registries.yml"},
            {"name": "Preflight", "hosts": "localhost", "tasks": task_list(tasks["validate/preflight.yml"][2:], references)}],
        "validate/insecure-registries.yml": [{"name": tasks["validate/insecure-registries.yml"][0], "hosts": "localhost",
                                              "tasks": task_list(tasks["validate/insecure-registries.yml"][1:], {})}],
        "cephadm-set-container-insecure-registries.yml": [
            {"name": "Variables validations", "ansible.builtin.import_playbook": "validate/insecure-registries.yml"},
            {"name": tasks["cephadm-set-container-insecure-registries.yml"][1], "hosts": "all",
             "tasks": task_list(tasks["cephadm-set-container-insecure-registries.yml"][2:], {})}],
        "checks.yml": task_list(tasks["checks.yml"], references),
        "roles/ceph_defaults/tasks/main.yml": task_list(tasks["roles/ceph_defaults/tasks/main.yml"], {}),
        "roles/ceph_defaults/defaults/main.yml": data["defaults"],
    }
    return {name: json.dumps(value).encode() for name, value in files.items()}


def tree(files):
    return ceph_preflight.Tree(root="/tool", reader=lambda path: files[path[len("/tool/"):]])


def digests(files):
    return {name: hashlib.sha256(data).hexdigest() for name, data in files.items()}


def admitted(release, files=None):
    files = files or synthetic(release)
    return ceph_preflight.admit(tree(files), release, digests(files))


def request(conditions=frozenset()):
    return {"playbook": ceph_preflight.PLAYBOOK, "origin": "custom", "packages": ceph_prerequisites.preflight_packages(set(conditions)),
            "upgrade": False, "signers": [SIGNER]}


def refused(reason, call, *args, **kwargs):
    with pytest.raises(ceph_native.Refusal) as caught:
        call(*args, **kwargs)
    assert str(caught.value) == reason
    return caught.value


@pytest.mark.parametrize("release", RELEASES)
def test_the_pinned_tool_is_admitted_by_its_interface_and_its_tasks_are_listed(release):
    names = {name for values in capture(release)["tasks"].values() for name in values}
    result = admitted(release)
    assert set(result["tasks"]) == names and set(result["digests"]) == set(synthetic(release))
    assert result["firewallSwitch"] is (ceph_preflight.FIREWALL_SWITCH in capture(release)["defaults"])


def test_a_new_vendor_task_is_listed_and_never_refused():
    files = synthetic(RELEASES[0])
    checks = json.loads(files["checks.yml"])
    checks.append({"name": "Configure something new", "ansible.builtin.copy": {"dest": "/etc/x"}})
    files["checks.yml"] = json.dumps(checks).encode()
    assert "Configure something new" in admitted(RELEASES[0], files)["tasks"]


def test_a_reference_outside_the_tool_refuses_naming_only_the_coordinate():
    files = synthetic(RELEASES[0])
    checks = json.loads(files["checks.yml"])
    checks.append({"name": "x", "ansible.builtin.include_tasks": "../../etc/x.yml"})
    files["checks.yml"] = json.dumps(checks).encode()
    error = refused("preflight-unsupported", admitted, RELEASES[0], files)
    assert "cephadm-ansible " + RELEASES[0] in json.dumps(error.native_error) and "etc" not in json.dumps(error.native_error)


def test_a_playbook_digest_other_than_the_verified_payload_refuses():
    files = synthetic(RELEASES[0])
    expected = digests(files)
    expected[ceph_preflight.PLAYBOOK] = "0" * 64
    refused("preflight-unsupported", ceph_preflight.admit, tree(files), RELEASES[0], expected)


def test_an_unknown_preflight_variable_refuses_before_any_effect():
    files = synthetic(RELEASES[0])
    plays = json.loads(files[ceph_preflight.PLAYBOOK])
    plays[1]["vars"]["refs"] = "custom_repo_url"
    files[ceph_preflight.PLAYBOOK] = json.dumps(plays).encode()
    result = admitted(RELEASES[0], files)
    refused("preflight-unsupported", ceph_preflight.variables, request(), result, RELEASES[0], PLAN)


def test_a_vendor_package_the_table_lacks_refuses():
    files = synthetic(RELEASES[0])
    defaults = json.loads(files[ceph_preflight.DEFAULTS])
    defaults["ceph_defaults_infra_pkgs"].append("telnet")
    files[ceph_preflight.DEFAULTS] = json.dumps(defaults).encode()
    refused("preflight-unsupported", ceph_preflight.variables, request(), admitted(RELEASES[0], files), RELEASES[0], PLAN)


@pytest.mark.parametrize("release", RELEASES)
def test_the_preflight_runs_the_frozen_playbook_with_the_frozen_inputs(release):
    values = ceph_preflight.variables(request({"encryptedOSD"}), admitted(release), release, PLAN, root="/r")
    assert values["ceph_defaults_ceph_origin"] == "custom" and values["custom_repo_url"] == "file:///r/repo-" + PLAN
    assert values["custom_repo_gpgkey"] == "file:///r/repo-" + PLAN + "/signers.asc"
    assert values["ceph_defaults_upgrade_ceph_packages"] is False and values["set_insecure_registries"] is False
    assert "cryptsetup" in values["ceph_defaults_infra_pkgs"] and values["ceph_defaults_ceph_pkgs"] == ["ceph-common", "cephadm"]
    assert (ceph_preflight.FIREWALL_SWITCH in values) is (ceph_preflight.FIREWALL_SWITCH in capture(release)["defaults"])
    assert "rpcbind" not in values["ceph_defaults_infra_pkgs"] and "sos" in values["ceph_defaults_infra_pkgs"]
    nfs = ceph_preflight.variables(request({"nfsGanesha"}), admitted(release), release, PLAN, root="/r")
    assert {"rpcbind", "nfs-ganesha"} <= set(nfs["ceph_defaults_infra_pkgs"])
    assert ceph_preflight.command("ceph-1.example", "/s")[16:] == [
        "/s/python-isolated", "/s/ansible-playbook", "-c", "local", "-i", "ceph-1.example,", "--limit", "ceph-1.example", "-e", "@/s/vars.json",
        "/s/vendor/cephadm-preflight.yml"]


def launched(tmp_path, values, code=0, command_runner=None):
    seen = {}

    def run(argv, data, timeout, limit, **kwargs):
        seen.update(kwargs, argv=argv, timeout=timeout, repositories=sorted(os.listdir(tmp_path / "yum.repos.d")))
        return code, b"TOOL-SECRET", b"TOOL-SECRET"
    host = Installed(tmp_path / "packages")
    trees, unused_ansible, runtime, executable = host.prove()
    ceph_preflight.project_tool(str(tmp_path), trees, root=str(host.root))
    ceph_preflight.launch("ceph-1", str(tmp_path), values, 7, runtime, executable, run=command_runner or run, root=str(host.root))
    return seen


def test_the_preflight_runs_with_no_ambient_ansible_configuration(tmp_path, monkeypatch):
    monkeypatch.setenv("ANSIBLE_CALLBACKS_ENABLED", "foreign")
    seen = launched(tmp_path, {"a": 1})
    environment = seen["environment"]
    assert set(environment) == {"PATH", "HOME", "LANG", "LC_ALL", "ANSIBLE_CONFIG", "ANSIBLE_NOCOLOR", "ANSIBLE_LOCAL_TEMP", "ANSIBLE_REMOTE_TEMP"}
    assert all(value.startswith(str(tmp_path)) for key, value in environment.items() if key not in ("PATH", "LANG", "LC_ALL", "ANSIBLE_NOCOLOR"))
    assert seen["cwd"] == str(tmp_path) and seen["timeout"] > ceph_preflight.BUDGET + ceph_preflight.KILL_GRACE
    config = (tmp_path / "ansible.cfg").read_text()
    assert "log_path" not in config and "collections_scan_sys_path = False" in config
    assert all(name + " = " + str(tmp_path / "empty-plugins") in config for name in ceph_preflight.PLUGIN_PATHS)
    assert all(name + " = " in config for name in ("library", "module_utils", "callback_plugins", "vars_plugins", "action_plugins"))
    assert "collections_path = " + str(tmp_path / "collections") + "\n" in config
    for relative in ceph_preflight.COLLECTION_PACKAGES.values():
        collection = tmp_path / "collections" / "ansible_collections" / relative
        assert collection.is_dir() and not collection.is_symlink()
        assert (collection / "plugins/callback/json.py").read_bytes() == b"# callback\n"
    assert json.loads((tmp_path / "vars.json").read_text()) == {"a": 1, "ansible_python_interpreter": str(tmp_path / "python-isolated")}
    assert "/usr/bin/python3 -I -S -B" in (tmp_path / "python-isolated").read_text()


def test_the_run_sees_only_its_own_repository_directory_and_a_closed_package_manager(tmp_path):
    seen = launched(tmp_path, {})
    argv = seen["argv"]
    assert argv[:3] == ["/usr/bin/timeout", "--kill-after=%s" % ceph_preflight.KILL_GRACE, str(ceph_preflight.BUDGET)]
    assert argv[3:9] == ["/usr/bin/unshare", "--mount", "--propagation", "private", "--", "/usr/bin/sh"]
    assert argv[9:11] == ["-c", ceph_preflight.ISOLATE]
    want = [str(tmp_path / name) for name in ("yum.repos.d", "dnf.conf", "vendor", "collections/ansible_collections")]
    assert argv[12:16] == want
    assert 'mount --bind "$1" /etc/yum.repos.d' in argv[10] and 'mount -o bind,ro "$2" /etc/dnf/dnf.conf' in argv[10]
    assert 'mount -o bind,ro "$3" ' + ceph_preflight.TOOL in argv[10]
    assert 'mount -o bind,ro "$4" ' + ceph_preflight.COLLECTIONS in argv[10]
    assert argv[16:] == [str(tmp_path / "python-isolated"), str(tmp_path / "ansible-playbook"), "-c", "local", "-i", "ceph-1,", "--limit", "ceph-1",
                         "-e", "@" + str(tmp_path / "vars.json"),
                         str(tmp_path / "vendor" / ceph_preflight.PLAYBOOK)]
    assert seen["repositories"] == [] and seen["pass_fds"] == (7,)
    dnf = (tmp_path / "dnf.conf").read_text().splitlines()
    assert {"plugins=0", "install_weak_deps=False", "gpgcheck=1", "reposdir=/etc/yum.repos.d",
            "cachedir=" + str(tmp_path / "dnf-cache")} <= set(dnf)


def test_the_python_launcher_loads_only_the_projected_runtime_and_ignores_ambient_python(tmp_path):
    launched(tmp_path, {})
    (tmp_path / "python" / "projected.py").write_text("VALUE = 'verified'\n")
    ambient = tmp_path / "ambient"
    ambient.mkdir()
    (ambient / "sitecustomize.py").write_text("raise RuntimeError('ambient startup')\n")
    (ambient / "projected.py").write_text("raise RuntimeError('ambient module')\n")
    result = subprocess.run([str(tmp_path / "python-isolated"), "-c", "import projected, sys; print(projected.VALUE, 'site' in sys.modules)"],
                            env={"PYTHONPATH": str(ambient)}, capture_output=True, text=True, check=True, timeout=10)
    assert result.stdout == "verified False\n" and not result.stderr


def test_tool_output_never_reaches_the_refusal_text(tmp_path):
    error = refused("preflight-failed", launched, tmp_path, {}, code=2)
    assert "TOOL-SECRET" not in json.dumps(error.native_error) and "TOOL-SECRET" not in str(error)


def test_bounded_failures_never_carry_tool_text(tmp_path):
    def run(*args, **kwargs):
        raise bounded_process.Failure("timeout")
    error = refused("preflight-failed", launched, tmp_path, {}, command_runner=run)
    assert "timeout" in json.dumps(error.native_error)


def facts(**changes):
    value = {"os": "rhel", "chronyd": ("enabled", "active"), "firewalld": ("enabled", "active"), "selinux": ("enforcing", "targeted", "1"),
             "registries": ("e" * 64,)}
    value.update(changes)
    return value


def switch(present):
    return next(admitted(release) for release in RELEASES if admitted(release)["firewallSwitch"] is present)


def test_only_what_the_run_may_not_decide_is_checked_before_it():
    without, with_switch = switch(False), switch(True)
    ceph_preflight.require_preconditions(facts(chronyd=("disabled", "inactive")), without, "external")
    refused("preflight-firewall", ceph_preflight.require_preconditions, facts(firewalld=("disabled", "inactive")), without, "external")
    ceph_preflight.require_preconditions(facts(firewalld=("disabled", "inactive")), with_switch, "external")
    refused("preflight-host", ceph_preflight.require_preconditions, facts(os="other"), with_switch, "external")


def test_the_preflight_requires_a_frozen_selinux_owner():
    host = {"name": "ceph-1"}
    for owner in ("external", "managed"):
        assert ceph_preflight.selinux_owner(dict(host, selinux=owner)) == owner
    for value in (None, "", "operator", True):
        refused("request", ceph_preflight.selinux_owner, dict(host, selinux=value))
    refused("request", ceph_preflight.selinux_owner, host)
    refused("request", ceph_preflight.require_preconditions, facts(), switch(True), True)


def test_the_after_run_proof_names_each_setting_the_run_changed():
    assert ceph_preflight.changed_states(facts(), facts(), "external") == []
    assert ceph_preflight.changed_states(facts(firewalld=("disabled", "inactive")), facts(), "external") == ["firewalld"]
    assert ceph_preflight.changed_states(facts(), facts(chronyd=("disabled", "inactive"), selinux=("permissive", "targeted", "0")), "managed") == [
        "chronyd", "selinux"]
    assert ceph_preflight.changed_states(facts(), facts(registries=("absent",)), "external") == ["registries"]
    assert ceph_preflight.changed_states(facts(), facts(selinux=("enforcing", "targeted", "0")), "managed") == ["selinux"]


class Journal:
    def __init__(self):
        self.rows = {}
        self.writes = []

    def read(self, name):
        return self.rows.get(name)

    def write(self, name, value):
        assert name not in self.rows
        self.rows[name] = value
        self.writes.append(value["state"])

    def refresh(self, name, previous, value):
        assert self.rows[name] == previous
        self.rows[name] = value
        self.writes.append(value["state"])


def nevra(name, version="1"):
    return name + "-0:" + version + "-1.el9.x86_64"


IDENTITY = {"binding": BINDING, "planDigest": PLAN, "toolSHA256": TOOL, "ansible": nevra("ansible-core")}
KEY_BEFORE = "gpg-pubkey-fd431d51-4ae0493b"
KEY_FOREIGN = "gpg-pubkey-3228467c-613798eb"


class Host:
    def __init__(self, tmp_path, installed, adds, frozen=None, closure=None):
        self.installed = set(map(nevra, installed))
        self.adds = set(map(nevra, adds))
        self.frozen = set(map(nevra, frozen)) if frozen is not None else self.installed | self.adds
        self.closure = set(map(nevra, closure)) if closure is not None else self.adds
        self.removes = set()
        self.launches = 0
        self.kill = None
        self.lock_root = str(tmp_path / "locks")
        self.state = facts()
        self.state_after = None
        self.key_set = {KEY_BEFORE}
        self.foreign_keys = set()
        self.events = []
        self.repository = False

    def held(self):
        return host_lock.probe(ceph_preflight.LOCK, root=self.lock_root) == "held"

    def launcher(self, lock):
        assert self.held() and isinstance(lock, int) and self.repository
        self.events.append("launch")
        self.launches += 1
        self.key_set |= self.foreign_keys
        self.installed = (self.installed | self.adds) - set(map(nevra, self.removes))
        if self.state_after is not None:
            self.state = self.state_after
        if self.kill is not None:
            raise self.kill

    def inventory(self):
        self.events.append("inventory:" + ("held" if self.held() else "free"))
        return sorted(self.installed)

    def publish(self):
        assert self.held()
        self.events.append("publish")
        self.repository = True

    def remove(self):
        self.events.append("remove")
        self.repository = False

    def sweep(self):
        assert self.held()
        self.events.append("sweep")

    def run(self, selinux="external"):
        return ceph_preflight.Run(self.inventory, lambda after: set(after) == self.frozen, sorted(self.closure), lambda: dict(self.state),
                                  self.sweep, self.publish, self.launcher, self.remove,
                                  selinux, "ctx/op/block", lock_root=self.lock_root)


def prepare(journal, host, selinux="external"):
    return ceph_preflight.prepare(journal, IDENTITY, host.run(selinux))


def test_the_pending_row_precedes_the_launch_and_a_complete_row_skips_it_under_the_lock(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    assert prepare(journal, host) == {"changed": True, "added": [nevra("cephadm")], "ansible": nevra("ansible-core")}
    assert journal.writes == ["pending", "complete"] and journal.rows["preflight.json"]["before"] == [nevra("a")]
    assert host.key_set == {KEY_BEFORE}
    assert host.events[:2] == ["sweep", "inventory:held"] and not host.repository
    host.events.clear()
    assert prepare(journal, host) == {"changed": False, "added": [nevra("cephadm")], "ansible": nevra("ansible-core")}
    assert host.launches == 1 and host.events == ["sweep", "inventory:held"]


def test_the_preflight_reads_and_checks_again_after_taking_the_host_lock(tmp_path, monkeypatch):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    read = journal.read

    def read_held(name):
        assert host.held()
        return read(name)

    monkeypatch.setattr(journal, "read", read_held)
    run = host.run()

    def preconditions():
        assert host.held()
        raise ceph_native.Refusal("preflight-firewall")

    refused("preflight-firewall", ceph_preflight.prepare, journal, IDENTITY, run, preconditions=preconditions)
    assert not host.events and not journal.writes


@pytest.mark.parametrize("cut", ["exit", "timeout", "kill"])
def test_a_failed_or_killed_run_removes_its_repository_and_reruns_from_the_rows_before(tmp_path, cut):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm", "podman"])
    host.kill = {"exit": ceph_preflight.failure("preflight-failed", "the run exited 2"),
                 "timeout": ceph_preflight.failure("preflight-failed", "the run ended without an exit: timeout"),
                 "kill": KeyboardInterrupt()}[cut]
    with pytest.raises(type(host.kill)):
        prepare(journal, host)
    assert journal.writes == ["pending"] and not host.repository and host.key_set == {KEY_BEFORE}
    assert host.events.index("launch") < host.events.index("remove")
    host.kill = None
    assert prepare(journal, host)["added"] == [nevra("cephadm"), nevra("podman")]
    assert host.launches == 2 and journal.writes == ["pending", "complete"] and not host.repository


def test_a_package_present_before_is_never_recorded_as_added(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["podman"], ["podman", "cephadm"])
    assert prepare(journal, host)["added"] == [nevra("cephadm")]


def test_a_package_outside_the_frozen_closure_refuses_package_drift_and_is_still_recorded(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm", "weak-extra"], frozen=["a", "cephadm", "weak-extra"], closure=["cephadm"])
    refused("package-drift", prepare, journal, host)
    row = journal.rows["preflight.json"]
    assert row["state"] == "drifted" and row["added"] == [nevra("cephadm"), nevra("weak-extra")] and row["removed"] == []
    assert not host.repository and host.key_set == {KEY_BEFORE}
    refused("package-drift", prepare, journal, host)
    assert host.launches == 1


def test_a_removal_the_closure_does_not_replace_refuses_package_drift_naming_it(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a", "ceph-mon"], ["cephadm"], frozen=["a", "cephadm"])
    host.removes = {"ceph-mon"}
    refused("package-drift", prepare, journal, host)
    row = journal.rows["preflight.json"]
    assert row["state"] == "drifted" and row["removed"] == [nevra("ceph-mon")] and row["changed"] == []


def test_an_upgrade_to_a_closure_version_is_recorded_as_changed(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a", "podman"], [], closure=[])
    host.adds, host.removes = {nevra("podman", "2")}, {"podman"}
    host.closure = {nevra("podman", "2")}
    host.frozen = {nevra("a"), nevra("podman", "2")}
    prepare(journal, host)
    row = journal.rows["preflight.json"]
    assert (row["added"], row["removed"], row["changed"]) == ([nevra("podman", "2")], [nevra("podman")], ["podman.x86_64"])


def test_a_run_that_changes_a_host_setting_ends_the_apply_naming_it_and_keeps_its_record(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    host.state_after = facts(firewalld=("enabled", "inactive"), registries=("f" * 64,))
    error = refused("preflight-state", prepare, journal, host)
    assert "firewalld, registries" in json.dumps(error.native_error) and journal.rows["preflight.json"]["state"] == "complete"
    assert not host.repository
    refused("preflight-state", prepare, journal, host)
    assert host.launches == 1


def test_a_managed_host_whose_selinux_changed_refuses(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    host.state_after = facts(selinux=("enforcing", "targeted", "0"))
    error = refused("preflight-state", prepare, journal, host, "managed")
    assert "selinux" in json.dumps(error.native_error)


def test_a_key_another_tool_imported_during_the_run_is_never_removed(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    host.foreign_keys = {KEY_FOREIGN}
    prepare(journal, host)
    assert host.key_set == {KEY_BEFORE, KEY_FOREIGN}


def test_recovery_preserves_keys_imported_while_the_worker_is_down(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    host.kill = KeyboardInterrupt()
    with pytest.raises(KeyboardInterrupt):
        prepare(journal, host)
    host.kill, host.key_set = None, host.key_set | {KEY_FOREIGN}
    prepare(journal, host)
    assert host.key_set == {KEY_BEFORE, KEY_FOREIGN}


def test_the_preflight_refuses_an_earlier_row_that_recorded_keys_for_removal(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    host.kill = KeyboardInterrupt()
    with pytest.raises(KeyboardInterrupt):
        prepare(journal, host)
    journal.rows["preflight.json"]["imported"] = [KEY_FOREIGN]
    host.kill = None
    refused("package-journal", prepare, journal, host)
    assert host.key_set == {KEY_BEFORE}


def test_a_complete_row_with_a_drifted_inventory_refuses(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    prepare(journal, host)
    host.installed.add(nevra("foreign"))
    refused("package-drift", prepare, journal, host)


def test_a_row_of_another_plan_refuses(tmp_path):
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    prepare(journal, host)
    refused("package-journal", ceph_preflight.prepare, journal, dict(IDENTITY, planDigest="d" * 64), host.run())


@pytest.mark.parametrize("complete", [False, True])
def test_a_second_holder_refuses_busy_naming_the_first(tmp_path, monkeypatch, complete):
    monkeypatch.setattr(ceph_preflight, "LOCK_WAIT", 0.2)
    journal, host = Journal(), Host(tmp_path, ["a"], ["cephadm"])
    if complete:
        prepare(journal, host)
    ready, release = threading.Event(), threading.Event()

    def hold():
        with host_lock.exclusive(ceph_preflight.LOCK, "libvirt/op-1/host", root=host.lock_root):
            ready.set()
            release.wait(10)
    holder = threading.Thread(target=hold)
    holder.start()
    try:
        ready.wait(10)
        host.events.clear()
        error = refused("ceph-host-packages-busy", prepare, journal, host)
        assert "libvirt/op-1/host" in json.dumps(error.native_error) and host.events == []
    finally:
        release.set()
        holder.join()


def repository_file(path, repository, extra=()):
    lines = ["[ceph_custom]"] + [key + " = " + value for key, value in sorted(ceph_preflight.repository_text(repository).items())]
    path.write_text("\n".join(lines + list(extra)) + "\n")
    path.chmod(0o644)


def test_a_run_first_removes_what_an_earlier_run_left_and_never_a_foreign_file(tmp_path):
    root, path = tmp_path / "root", tmp_path / "ceph_custom.repo"
    for digest in ("1" * 64, "2" * 64):
        (root / ("repo-" + digest) / "repodata").mkdir(parents=True)
    (root / "4c0a4300-aa43-458c-86d7-ac2256d1fc00").mkdir()
    repository_file(path, str(root / ("repo-" + "1" * 64)))
    ceph_preflight.sweep(root=str(root), path=str(path))
    assert not path.exists() and sorted(os.listdir(root)) == ["4c0a4300-aa43-458c-86d7-ac2256d1fc00"]
    ceph_preflight.sweep(root=str(root), path=str(path))
    for extra, repository in (([], "/elsewhere/repo-" + "1" * 64), (["sslverify = 0"], str(root / ("repo-" + "1" * 64)))):
        repository_file(path, repository, extra)
        error = refused("preflight-repository", ceph_preflight.sweep, root=str(root), path=str(path))
        assert str(path) in json.dumps(error.native_error)
        assert path.exists()
    path.unlink()
    path.symlink_to(tmp_path / "operator.repo")
    error = refused("preflight-repository", ceph_preflight.sweep, root=str(root), path=str(path))
    assert str(path) in json.dumps(error.native_error) and path.is_symlink()


def header(entries):
    lines = ["8"]
    for path, (kind, value) in sorted(entries.items()):
        mode = {"directory": stat.S_IFDIR | 0o755, "file": stat.S_IFREG | 0o644, "link": stat.S_IFLNK | 0o777}[kind]
        lines.append("\t".join((str(mode), value if kind == "file" else "", value if kind == "link" else "", path)))
    return ("\n".join(lines) + "\n").encode()


class Installed:
    """A host root holding the tool and its collections, with the package database answers their headers give."""

    def __init__(self, tmp_path):
        self.root = tmp_path / "host"
        self.headers = {}
        self.signer = SIGNER
        self.add(ceph_preflight.TOOL_PACKAGE, ceph_preflight.TOOL, {"cephadm-preflight.yml": b"- hosts: all\n",
                                                                    "templates/preflight_report.j2": b"report\n",
                                                                    "roles/ceph_defaults/meta/main.yml": b"dependencies: []\n"},
                 links={"library": "./plugins/modules"})
        for name, relative in ceph_preflight.COLLECTION_PACKAGES.items():
            self.add(name, ceph_preflight.COLLECTIONS + "/" + relative, {"plugins/callback/json.py": b"# callback\n"})
        site = "/usr/lib/python%d.%d/site-packages" % sys.version_info[:2]
        self.add("ansible-core", site + "/ansible", {"__init__.py": b"# ansible\n"})
        self.add("python3-dnf", site + "/dnf", {"__init__.py": b"# dnf\n"})
        executable = self.root / ceph_preflight.EXECUTABLE.lstrip("/")
        executable.parent.mkdir()
        executable.write_bytes(b"# playbook\n")
        self.headers["ansible-core"][ceph_preflight.EXECUTABLE] = ("file", hashlib.sha256(executable.read_bytes()).hexdigest())
        self.archives = {nevra(name): "/archives/" + name + ".rpm" for name in self.headers}

    def add(self, package, prefix, files, links=None):
        entries = {}
        directory = self.root / prefix.lstrip("/")
        directory.mkdir(parents=True)
        entries[prefix] = ("directory", "")
        for relative, data in files.items():
            path = directory / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            parent = prefix
            for part in relative.split("/")[:-1]:
                parent += "/" + part
                entries[parent] = ("directory", "")
            path.write_bytes(data)
            entries[prefix + "/" + relative] = ("file", hashlib.sha256(data).hexdigest())
        for relative, target in (links or {}).items():
            (directory / relative).symlink_to(target)
            entries[prefix + "/" + relative] = ("link", target)
        self.headers[package] = entries
        for path in [self.root, *self.root.rglob("*")]:
            if not path.is_symlink():
                path.chmod(0o755 if path.is_dir() else 0o644)

    def query(self, arguments):
        if arguments[0] == "-qf":
            return b"ansible-core\n"
        name = arguments[-1]
        if "%{FILEDIGESTALGO}" in arguments[arguments.index("--qf") + 1]:
            assert arguments[0] == "-qp"
            name = pathlib.Path(name).stem
            return header(self.headers[name])
        return (nevra(name) + "\n").encode()

    def prove(self):
        return ceph_preflight.prove_tool(self.query, self.archives, RELEASES[0], root=str(self.root))


def test_every_tool_and_collection_file_is_the_signed_installed_headers(tmp_path):
    host = Installed(tmp_path)
    trees, ansible, runtime, digest = host.prove()
    tool = ceph_preflight.project_tool(str(tmp_path / "projected"), trees, root=str(host.root))
    assert ansible == nevra("ansible-core")
    assert set(tool) == {"cephadm-preflight.yml", "templates/preflight_report.j2", "roles/ceph_defaults/meta/main.yml"}
    assert set(runtime) == {"ansible/__init__.py", "dnf/__init__.py"} and digest == hashlib.sha256(b"# playbook\n").hexdigest()
    tool_root = host.root / ceph_preflight.TOOL.lstrip("/")
    collection = host.root / (ceph_preflight.COLLECTIONS + "/ansible/posix").lstrip("/")
    for damage in (lambda: (tool_root / "templates" / "preflight_report.j2").write_text("altered\n"),
                   lambda: (tool_root / "handlers.yml").write_text("- planted\n"),
                   lambda: (collection / "plugins" / "callback" / "json.py").write_text("# altered\n"),
                   lambda: os.unlink(tool_root / "roles" / "ceph_defaults" / "meta" / "main.yml"),
                   lambda: ((tool_root / "library").unlink(), (tool_root / "library").symlink_to("/tmp"))):
        host = Installed(tmp_path / str(len(list(tmp_path.iterdir()))))
        tool_root = host.root / ceph_preflight.TOOL.lstrip("/")
        collection = host.root / (ceph_preflight.COLLECTIONS + "/ansible/posix").lstrip("/")
        damage()
        error = refused("preflight-unsupported", host.prove)
        assert "cephadm-ansible " + RELEASES[0] in json.dumps(error.native_error)
    host = Installed(tmp_path / "missing")
    del host.archives[nevra(ceph_preflight.TOOL_PACKAGE)]
    refused("preflight-unsupported", host.prove)


def test_the_projected_vendor_tree_is_detached_from_its_installed_rpm_files(tmp_path):
    host = Installed(tmp_path)
    trees, unused_ansible, unused_runtime, unused_digest = host.prove()
    tool = host.root / ceph_preflight.TOOL.lstrip("/") / ceph_preflight.PLAYBOOK
    collection = host.root / ceph_preflight.COLLECTIONS.lstrip("/") / "ansible/posix/plugins/callback/json.py"
    projection = tmp_path / "projected"
    ceph_preflight.project_tool(str(projection), trees, root=str(host.root))
    tool.write_bytes(b"changed after proof")
    collection.write_bytes(b"changed after proof")
    assert (projection / "vendor" / ceph_preflight.PLAYBOOK).read_bytes() == b"- hosts: all\n"
    assert (projection / "collections/ansible_collections/ansible/posix/plugins/callback/json.py").read_bytes() == b"# callback\n"
    refused("preflight-unsupported", ceph_preflight.project_tool, str(tmp_path / "retry"), trees, root=str(host.root))


def test_the_ansible_executable_and_imports_are_bound_to_frozen_package_files(tmp_path):
    host = Installed(tmp_path)
    executable = host.root / ceph_preflight.EXECUTABLE.lstrip("/")
    executable.write_bytes(b"modified")
    refused("preflight-unsupported", host.prove)
    executable.write_bytes(b"# playbook\n")
    unused_tool, unused_ansible, runtime, digest = host.prove()
    dependency = host.root / runtime["dnf/__init__.py"][0].lstrip("/")
    dependency.write_bytes(b"modified")
    scratch = tmp_path / "scratch"
    scratch.mkdir()
    refused("preflight-unsupported", ceph_preflight.stage_runtime, str(scratch), runtime, digest, root=str(host.root))
    del host.archives[nevra("ansible-core")]
    refused("preflight-unsupported", host.prove)


def test_the_trusted_signers_come_only_from_the_declared_package_signers():
    block = b"-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n-----END PGP PUBLIC KEY BLOCK-----\n"
    other = "A" * 40
    fingerprints, keys = ceph_preflight.signer_material({"ceph": {SIGNER.lower(): block}, "platform": {other: block}})
    assert fingerprints == sorted([SIGNER, other]) and keys.count(b"BEGIN PGP PUBLIC KEY BLOCK") == 2
    for declared in ({}, {"ceph": {}}, {"vendor": {SIGNER: block}}, {"ceph": {"short": block}}, {"ceph": {SIGNER: b"not a key"}}, None):
        refused("package-signature", ceph_preflight.signer_material, declared)


def test_a_missing_include_refuses_as_unsupported_not_a_file_error():
    files = synthetic(RELEASES[0])
    del files["checks.yml"]
    refused("preflight-unsupported", admitted, RELEASES[0], files)
    files = synthetic(RELEASES[0])
    plays = json.loads(files[ceph_preflight.PLAYBOOK])
    plays[1]["tasks"].append({"name": "x", "ansible.builtin.include_role": {"name": "ceph_defaults", "tasks_from": "absent"}})
    files[ceph_preflight.PLAYBOOK] = json.dumps(plays).encode()
    refused("preflight-unsupported", admitted, RELEASES[0], files)


def test_the_request_member_is_closed_and_takes_declared_signers():
    ceph_preflight.validate_request(request({"encryptedOSD", "nfsGanesha"}))
    for change in ({"upgrade": True}, {"origin": "ibm"}, {"signers": []}, {"signers": ["not-a-fingerprint"]},
                   {"packages": ["telnet"]}, {"packages": ["podman", "cephadm"]}, {"extra": 1}):
        refused("request", ceph_preflight.validate_request, dict(request(), **change))


@pytest.mark.parametrize("release", RELEASES)
def test_the_vendor_package_lists_match_the_table(release):
    defaults = capture(release)["defaults"]
    assert set(defaults["ceph_defaults_ceph_pkgs"]) | set(defaults["ceph_defaults_infra_pkgs"]) == ceph_prerequisites.vendor_packages()
    assert all(row.stage == ceph_prerequisites.PREFLIGHT for row in ceph_prerequisites.ROWS if row.provider == ceph_prerequisites.VENDOR)


@pytest.mark.parametrize("release", RELEASES)
def test_the_frozen_tool_requires_only_what_the_bootstrap_resolves(release):
    assert capture(release)["requires"] == ["ansible-collection-ansible-posix", "ansible-collection-community-general", "ansible-core >= 2.9"]
    assert {"defaults", "files", "tasks"} <= set(capture(release))


def test_every_program_a_ceph_helper_runs_has_a_prerequisite_row():
    import re
    plugins = pathlib.Path(ceph_preflight.__file__).parent
    pattern = re.compile(r'"((?:/usr)?/(?:s?bin|libexec)/[A-Za-z0-9_.+-]+)"')
    programs = {match for path in plugins.glob("ceph_*.py") for match in pattern.findall(path.read_text())}
    programs -= ceph_prerequisites.IMAGE_PROGRAMS | {ceph_preflight.EXECUTABLE}
    assert programs and {program for program in programs if ceph_prerequisites.program_owner(program) is None} == set()


def test_every_current_package_root_has_a_prerequisite_row():
    roots = native_resolution.selected_roots({"policy": "ceph-package-transaction-v1", "requirements": {"cephPackages": True},
                                              "versions": {"ceph": "1", "ansible": "1", "license": "latest", "inheritedPolicy": "latest",
                                                           "nfsGanesha": "1"}})
    assert {root[1] for root in roots} <= {row.package for row in ceph_prerequisites.ROWS}


def test_the_vendor_launch_reserves_outer_worker_time_for_readback(monkeypatch):
    monkeypatch.setattr(ceph_preflight, "stage", lambda *args: None)
    monkeypatch.setattr(ceph_preflight.time, "monotonic", lambda: 100.0)
    observed = []

    def run(argv, data, timeout, limit, **kwargs):
        observed.append((argv[2], timeout))
        return 0, b"", b""

    ceph_preflight.launch("ceph-1", "/synthetic/preflight", {}, 7, {}, "", run=run, deadline=320)
    assert observed == [("20", 40)]
    with pytest.raises(ceph_native.NativeFailure, match="preflight-failed"):
        ceph_preflight.launch("ceph-1", "/synthetic/preflight", {}, 7, {}, "", run=run, deadline=300)
    assert observed == [("20", 40)]
