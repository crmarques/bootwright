"""Interrupted image work belongs to one machine; observations use private scratch."""

from __future__ import annotations

import os
import pathlib
import shutil
import stat
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.action import managedos_install_protocol as protocol
from ansible_collections.bootwright.core.plugins.modules.managedos_install_inspect import observe
from ansible_collections.bootwright.core.plugins.modules.lifecycle_scratch import manage
from ansible_collections.bootwright.core.plugins.module_utils import hosted_area, owned_service_directory, service_claims
from ansible_collections.bootwright.core.tests.unit import role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import Interpreter

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_install_anaconda"
DIGEST = "1" * 64
INSPECT = "bootwright.core.managedos_install_inspect"
PROTOCOL = "bootwright.core.managedos_install_protocol"
FILE = "ansible.builtin.file"
COMMAND = "ansible.builtin.command"
INCLUDE = "ansible.builtin.include_tasks"
STAT = "ansible.builtin.stat"
COPY = "ansible.builtin.copy"
SCRATCH = "bootwright.core.lifecycle_scratch"
HOSTED = "bootwright.core.hosted_area"
PUBLICATION = "bootwright.core.hosted_publication_owner"
MODELLED = (INSPECT, PROTOCOL, FILE, COMMAND, INCLUDE, STAT, COPY, SCRATCH, HOSTED, PUBLICATION)
OWNER = "ctx-" + "1" * 32
CREATOR = "op-" + "2" * 32
BOOT = {"name": "rhel-9.8-x86_64-boot.iso", "sha256": "b" * 64, "size": 1105199104}
DVD = {"name": "rhel-9.8-x86_64-dvd.iso", "sha256": "d" * 64, "size": 13107200000}
BUILD = "Build this machine's own installer image"


class ReadFailed(Exception):
    """A read of the machine failed."""


def tasks(name):
    return role_tasks.role_tasks(ROLE, name)


def a_policy_block(task):
    """The read-only policy check this publication model assumes passed: its refusal and rescue have separate tests,
    and no native SSH process is part of this filesystem model."""
    return len(task.get("block", [])) == 1 and "bootwright.core.ssh_key_policy" in task["block"][0]


def assert_no_rescue_is_reached(listed, through):
    """This model never runs a rescue: no block before the task it stops after holds one, the policy check aside."""
    for task in role_tasks.flatten(listed):
        if not a_policy_block(task):
            assert "rescue" not in task, task.get("name")
        if task.get("name") == through:
            return


def names(directory):
    return {entry.name for entry in directory.iterdir()}


class Host:
    """A directory standing in for the host an installation publishes through,
    and the role's tasks run over it."""

    def __init__(self, root, monkeypatch, machine="rhel-01", job=1):
        self.root = root
        self.tree = root / "public" / "os" / "trees" / "rhel-9-8" / OWNER / "tree"
        self.staging = self.tree.parent / "tree.staging"
        self.image = root / "public" / "os" / "machines" / machine / OWNER / "install.iso"
        self.parent = root / "var" / "lib" / "bootwright-hosted"
        self.machine = machine
        self.work = self.parent / "lab" / "machines" / machine / "install"
        self.scratch_root = root / "var" / "lib" / "bootwright-staging" / "runs" / ("bootwright-scratch-%d-1" % job)
        self.scratch_root.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.scratch_root.parent.chmod(0o700)
        self.scratch = self.scratch_root / "managedos-install"
        self.variables = role_tasks.role_defaults(ROLE)
        self.variables.update({
            "bootwright_run_scratch": str(self.scratch_root),
            "bootwright_os_install_digest": DIGEST,
            "bootwright_os_install_material": {},
            "bootwright_os_install_values": {"creator": CREATOR},
            "bootwright_os_install_request": {
                "identity": {"context": "lab", "object": machine, "ownershipId": OWNER},
                "placement": {"connection": "local"},
                "address": "198.51.100.11",
                "bootMedia": dict(BOOT),
                "image": {"path": str(self.image)},
                "installerArguments": ["ifname=enp1s0:52:54:00:00:00:01", "ifname=enp2s0:52:54:00:00:00:02"],
                "requires": {"fips": False, "registration": False, "rootEncryption": False, "rootWWN": False, "selinux": False, "update": False},
                "servedRoot": str(root / "public"),
                "tree": {"path": str(self.tree)},
                "treeMedia": dict(DVD),
            },
            "managedos_install_anaconda_media": str(root / "media"),
            "managedos_install_anaconda_media_present": {"results": [
                {"item": {"size": media["size"], "sha256": media["sha256"]},
                 "stat": {"exists": True, "isreg": True, "size": media["size"], "checksum": media["sha256"]}}
                for media in (BOOT, DVD)
            ]},
            "managedos_install_anaconda_work_parent": str(self.parent),
            "managedos_install_anaconda_work": str(self.work),
            "managedos_install_anaconda_network_result": {"network": True, "networkReboot": True,
                                                          "networkDifferences": [], "changed": False},
        })
        self.emitted = []
        self.built = None
        self.build_failure = False
        self.reads = {}
        self.after = {}
        self.environment = {}
        self.monkeypatch = monkeypatch

    def run(self, name, through=None):
        """Run one task file in order, stopping after the task named through."""
        listed = tasks(name)
        assert_no_rescue_is_reached(listed, through)
        interpreter = Interpreter(ROLE, self.variables, self.model, omit=self.leaves_out)
        reached = interpreter.run_tasks(listed, through)
        assert reached or through is None, "%s holds no task named %s" % (name, through)

    def leaves_out(self, task):
        """The tasks this model does not run: modules it has no model of, loops, and every copy but the tree's identity."""
        module = next((candidate for candidate in MODELLED if candidate in task), None)
        return (module is None or "loop" in task
                or (module == COPY and not str(task[COPY].get("dest", "")).endswith("/.bootwright-tree-identity")))

    def model(self, task, templar):
        module = next(candidate for candidate in MODELLED if candidate in task)
        self.environment = task.get("environment") or {}
        result = getattr(self, module.rsplit(".", 1)[-1])(templar.template(task[module]))
        self.after.get(task.get("name"), lambda: None)()
        return result

    def inside(self, path):
        path = pathlib.Path(path)
        assert path.is_relative_to(self.root), "a task would act on %s, outside the test's host" % path
        return path

    def managedos_install_inspect(self, arguments):
        return {"changed": False, "observation": observe(arguments["request"], arguments["staging"], arguments["work"])}

    def managedos_install_protocol(self, arguments):
        self.monkeypatch.setattr(protocol, "emit", lambda message, **kwargs: self.emitted.append(message))
        module = protocol.ActionModule.__new__(protocol.ActionModule)
        module._task = SimpleNamespace(args=arguments)
        result = module.run(task_vars={})
        assert not result.get("failed"), result.get("msg")
        return result

    def file(self, arguments):
        path = self.inside(arguments["path"])
        if arguments.get("state") == "directory":
            existed = path.is_dir()
            path.mkdir(parents=True, exist_ok=True)
            if arguments.get("mode"):
                path.chmod(int(arguments["mode"], 8))
            return {"changed": not existed}
        assert arguments.get("state") == "absent", arguments
        if path.is_dir() and not path.is_symlink():
            shutil.rmtree(path)
        elif os.path.lexists(path):
            path.unlink()
        else:
            return {"changed": False}
        return {"changed": True}

    def copy(self, arguments):
        path = self.inside(arguments["dest"])
        path.write_text(arguments["content"])
        return {"changed": True}

    def include_tasks(self, name):
        self.reads.get(name, lambda: None)()
        return {"changed": False}

    def stat(self, arguments):
        assert not arguments.get("follow"), arguments
        path = self.inside(arguments["path"])
        if not os.path.lexists(path):
            return {"changed": False, "stat": {"exists": False}}
        return {"changed": False, "stat": {"exists": True, "isdir": path.is_dir() and not path.is_symlink()}}

    def lifecycle_scratch(self, arguments):
        path = manage(arguments["root"], arguments["scope"], arguments.get("state", "present"),
                      str(self.scratch_root.parent), os.getuid())
        return {"changed": False, "path": path}

    def hosted_area(self, arguments):
        context, path, state = arguments["context"], list(arguments["path"]), arguments.get("state", "present")
        found = {"present": hosted_area.ensure, "proved": hosted_area.prove, "absent": hosted_area.remove}[state]
        result = found(context, path, str(self.parent), os.getuid())
        return {"changed": bool(result) and state != "proved", "exists": bool(result) if state == "proved" else None}

    def hosted(self):
        """Create this Machine's hosted ancestors as an apply would, private to the test's user."""
        self.parent.parent.mkdir(parents=True, exist_ok=True)
        hosted_area.ensure("lab", ["machines", self.machine], str(self.parent), os.getuid())

    def hosted_publication_owner(self, arguments):
        kind, state = arguments["kind"], arguments["state"]
        identity = arguments["request"]["identity"]
        assert arguments["creator"] == CREATOR
        assert identity == {"context": "lab", "object": self.machine, "ownershipId": OWNER}
        if kind == "installer-work":
            root = self.work
            logical = "/var/lib/bootwright-hosted/lab/machines/" + self.machine + "/install"
            if state in ("present", "rebuilt"):
                self.hosted()
        else:
            assert kind == "installer-public", kind
            root = self.image.parent
            logical = "/var/lib/bootwright-hosted/lab/services/artifact-server/media/public/os/machines/" + self.machine + "/" + OWNER
            if state in ("present", "rebuilt"):
                root.parent.mkdir(parents=True, exist_ok=True)
        claim = service_claims.PublicationClaim(OWNER, CREATOR, "lab", logical, self.machine, kind)
        try:
            parent = os.open(root.parent, hosted_area.FLAGS)
        except FileNotFoundError:
            assert state in ("proved", "absent"), state
            return {"changed": False, "exists": False}
        try:
            leaf = pathlib.Path(logical).name
            if state == "proved":
                return {"changed": False, "exists": owned_service_directory.proved(parent, leaf, claim, os.getuid())}
            changed = state in ("rebuilt", "absent") and owned_service_directory.retire(parent, leaf, claim, os.getuid())
            if state in ("present", "rebuilt"):
                changed = owned_service_directory.publish(parent, leaf, claim, os.getuid()) or changed
            return {"changed": changed, "exists": state != "absent"}
        finally:
            os.close(parent)

    def command(self, arguments):
        argv = [str(argument) for argument in arguments["argv"]]
        if argv[0] == "/usr/bin/mv":
            os.rename(self.inside(argv[-2]), self.inside(argv[-1]))
        elif argv[0] == "/usr/bin/unshare":
            self.built = argv
            output = self.inside(argv[-1])
            assert not output.exists(), "%s already exists" % output
            if self.build_failure:
                output.write_bytes(b"unfinished")
                (self.scratch / "known_hosts").write_text("synthetic pin")
                return {"failed": True, "changed": True, "rc": 1, "msg": "Lorax did not build the image"}
            output.write_bytes(b"built")
        else:
            assert argv[0] == "/usr/bin/chcon", argv
        return {"changed": True, "rc": 0, "stdout": "", "stderr": ""}

    def completion(self):
        completed = [message for message in self.emitted if message.get("phase") == "completed"]
        assert len(completed) == 1, self.emitted
        return completed[0]


def killed_build(host):
    host.hosted_publication_owner({"kind": "installer-work", "state": "present", "creator": CREATOR,
                                   "request": host.variables["bootwright_os_install_request"]})
    (host.work / "install.iso").write_bytes(b"stale")


def test_an_apply_clears_only_its_own_interrupted_build(tmp_path, monkeypatch):
    first, second = Host(tmp_path, monkeypatch), Host(tmp_path, monkeypatch, "other", 2)
    killed_build(first)
    killed_build(second)
    first.run("apply.yml", through=BUILD)
    assert (first.work / "install.iso").read_bytes() == b"built"
    assert (second.work / "install.iso").read_bytes() == b"stale"
    second.run("apply.yml", through=BUILD)
    assert (first.work / "install.iso").read_bytes() == b"built"
    assert (second.work / "install.iso").read_bytes() == b"built"
    second.run("destroy.yml")
    assert first.work.exists() and not second.work.exists()


def test_the_installer_image_boots_with_the_frozen_installer_arguments(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml", through=BUILD)
    assert host.built == [
        "/usr/bin/unshare", "--mount", "--propagation", "private", "--",
        "/usr/bin/mkksiso", "--ks", str(host.work / "ks.cfg"),
        "--cmdline", "ifname=enp1s0:52:54:00:00:00:01 ifname=enp2s0:52:54:00:00:00:02",
        "--rm-args", "rd.live.check", str(tmp_path / "media" / BOOT["name"]), str(host.work / "install.iso"),
    ]


def test_a_native_image_failure_cleans_connection_scratch_and_never_publishes(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.build_failure = True
    with pytest.raises(role_tasks.TaskFailed, match="Lorax did not build the image"):
        host.run("apply.yml", through=BUILD)
    assert not host.scratch.exists()
    assert not host.image.exists()
    assert (host.work / "install.iso").read_bytes() == b"unfinished"
    assert not any(message.get("phase") == "completed" for message in host.emitted)

    host.build_failure = False
    host.run("apply.yml", through=BUILD)
    assert (host.work / "install.iso").read_bytes() == b"built"


def test_an_install_never_changes_the_shared_tree(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.tree.mkdir(parents=True)
    (host.tree / ".treeinfo").write_text("[general]\n")
    (host.tree / ".bootwright-tree-identity").write_text(DVD["sha256"] + "\n")
    host.staging.mkdir()
    (host.staging / "partial").write_text("other publication")
    before = {str(path): path.read_bytes() for path in host.tree.parent.rglob("*") if path.is_file()}
    host.run("apply.yml", through=BUILD)
    host.run("destroy.yml")
    after = {str(path): path.read_bytes() for path in host.tree.parent.rglob("*") if path.is_file()}
    assert before == after
    assert host.completion()["evidence"]["postcondition"] is True


def test_an_apply_completion_reads_after_its_work_area_is_gone():
    applied = [task for task in role_tasks.flatten(tasks("apply.yml")) if "block" not in task]
    removals = [index for index, task in enumerate(applied)
                if task.get(PUBLICATION, {}).get("kind") == "installer-work"
                and task[PUBLICATION]["state"] in ("rebuilt", "absent")]
    readings = [index for index, task in enumerate(applied) if INSPECT in task]
    assert len(removals) == 2 and len(readings) == 2
    assert readings[0] < removals[0] < removals[1] < readings[1]


@pytest.mark.parametrize("left", [False, True])
def test_a_removal_reports_its_own_work_only(tmp_path, monkeypatch, left):
    host = Host(tmp_path, monkeypatch)
    if left:
        killed_build(host)
    host.run("destroy.yml")
    assert not host.work.exists()
    assert host.completion()["outcome"] == ("changed" if left else "unchanged")
    assert host.completion()["evidence"]["postcondition"] is True


def test_a_removal_takes_back_the_directories_its_apply_created(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml", through=BUILD)
    assert host.work.is_dir()
    host.run("destroy.yml")
    assert not os.path.lexists(host.parent / "lab")
    assert host.parent.is_dir() and stat.S_IMODE(host.parent.stat().st_mode) == 0o700
    assert host.completion()["outcome"] == "changed"
    assert host.completion()["evidence"]["postcondition"] is True


# Directories an earlier removal left empty are still this Machine's to take
# back, so taking them back is a change even when no work area remains.
def test_a_removal_of_only_empty_directories_is_a_change(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.hosted()
    host.run("destroy.yml")
    assert not os.path.lexists(host.parent / "lab") and host.parent.is_dir()
    assert host.completion()["outcome"] == "changed"


def test_a_removal_leaves_a_sibling_machines_work(tmp_path, monkeypatch):
    first, second = Host(tmp_path, monkeypatch), Host(tmp_path, monkeypatch, "rhel-02", 2)
    first.run("apply.yml", through=BUILD)
    second.run("apply.yml", through=BUILD)
    first.run("destroy.yml")
    assert not os.path.lexists(first.work.parent)
    assert second.work.parent.parent.is_dir()
    assert (second.work / "install.iso").read_bytes() == b"built"


# Sibling Machines' removals run concurrently on one installer host: one that
# runs while a sibling's emptied directory is still there leaves the shared
# directories to the sibling, which takes them back once it is the last.
def test_sibling_removals_interleaved_both_complete(tmp_path, monkeypatch):
    first, second = Host(tmp_path, monkeypatch), Host(tmp_path, monkeypatch, "rhel-02", 2)
    first.run("apply.yml", through=BUILD)
    second.run("apply.yml", through=BUILD)
    second.after["Remove the work area an interrupted attempt left"] = lambda: first.run("destroy.yml")
    second.run("destroy.yml")
    assert first.variables["managedos_install_anaconda_parents"]["changed"] is True
    assert second.variables["managedos_install_anaconda_parents"]["changed"] is True
    assert not os.path.lexists(first.parent / "lab") and first.parent.is_dir()
    for host in (first, second):
        assert host.completion()["evidence"]["postcondition"] is True


# An unsafe hosted ancestor refuses the removal before anything is removed.
def test_a_removal_refuses_an_ancestor_not_private_to_root(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    killed_build(host)
    (host.parent / "lab" / "machines").chmod(0o755)
    with pytest.raises(hosted_area.Refusal, match="only root may enter"):
        host.run("destroy.yml")
    assert names(host.work) == {"install.iso", service_claims.ROOT_MARK}


# Observation leaves durable work as found and cleans its own connection files.
def test_an_observation_leaves_no_work_area_it_did_not_find(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("observe.yml")
    assert not os.path.lexists(host.work)
    assert not host.scratch.exists()
    assert host.completion()["evidence"]["work"] is False


def test_an_observation_whose_read_fails_leaves_no_work_area_it_did_not_find(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)

    def pinned_then_failed():
        (host.scratch / "known_hosts").write_text("198.51.100.11 ssh-ed25519 AAAAHOST\n")
        raise ReadFailed()

    host.reads["identity.yml"] = pinned_then_failed
    with pytest.raises(ReadFailed):
        host.run("observe.yml")
    assert not os.path.lexists(host.work)
    assert not host.scratch.exists()


# A work area it found is what an interrupted attempt left, which the evidence
# reports and a removal takes back, so the observation leaves it as it was.
def test_an_observation_leaves_the_work_area_it_found_as_it_was(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    killed_build(host)
    host.run("observe.yml")
    assert names(host.work) == {"install.iso", service_claims.ROOT_MARK}
    assert host.completion()["evidence"]["work"] is True
