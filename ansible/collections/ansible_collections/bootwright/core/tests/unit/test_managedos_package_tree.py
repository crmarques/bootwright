"""Shared publication replay, refusal and interrupted removal use the production tasks.

The tasks run against a host rooted in the test's directory: every absolute
path the frozen request and the role's defaults name is mapped beneath it, so
the request keeps the exact shape the role validates. Each assert is evaluated
as Ansible does, so a refusal the role makes stops the run where it would. The
stat module's result is read from the file it names: given follow false it
reports the link's own type, and given get_checksum with checksum_algorithm
sha256 a regular file's SHA-256 as checksum (ansible/modules/stat.py, main,
ansible-core 2.21).
"""
from __future__ import annotations

import errno
import hashlib
import os
import pathlib
import shutil
import stat
from contextlib import contextmanager
from types import SimpleNamespace

import pytest
import yaml
from ansible.template import Templar
from ansible_collections.bootwright.core.plugins.module_utils import hosted_area, owned_service_directory, service_claims
from ansible_collections.bootwright.core.plugins.modules import hosted_publication_owner
from ansible_collections.bootwright.core.plugins.module_utils.package_tree import observe
from ansible_collections.bootwright.core.plugins.action import managedos_tree_protocol as protocol
from ansible_collections.bootwright.core.tests.unit import listener_proof, role_tasks
from ansible_collections.bootwright.core.tests.unit.role_tasks import LOADER, Interpreter, TaskFailed

ROLE = pathlib.Path(__file__).resolve().parents[2] / "roles" / "managedos_package_tree"
SOURCE = b"the frozen installation DVD"
SHA = hashlib.sha256(SOURCE).hexdigest()
OWNER = "ctx-" + "2" * 32
CREATOR = "op-" + "3" * 32
PUBLICATION = "/var/lib/bootwright-hosted/lab/services/artifact-server/artifacts/public/os/trees/rhel-9-8/" + OWNER + "/tree"
MEDIA = "rhel-9.8-x86_64-dvd.iso"
MAPPED = ("/var/lib/bootwright-hosted/", "/var/lib/bootwright/media/")


@pytest.fixture(autouse=True)
def private_directories():
    """Every directory the test host creates is 0700, as the hosted directories the role proves are."""
    previous = os.umask(0o077)
    yield
    os.umask(previous)


def symbolic(spec, path):
    """The mode GNU chmod gives path for a spec of u=, g= and o= clauses over r, w, x and X."""
    current = path.stat().st_mode
    mode = 0
    for clause in spec.split(","):
        who, letters = clause.split("=")
        shift = {"u": 6, "g": 3, "o": 0}[who]
        bits = 0
        for letter in letters:
            bits |= {"r": 4, "w": 2, "x": 1}.get(letter, 1 if letter == "X" and (path.is_dir() or current & 0o111) else 0)
        mode |= bits << shift
    return mode


class Interrupted(Exception):
    pass


class Host:
    def __init__(self, root, monkeypatch, area=True, server=True, context="lab"):
        self.root = root
        publication = PUBLICATION.replace("/lab/", "/%s/" % context)
        self.tree = self.local(publication)
        self.server = self.local(publication.split("/public/", maxsplit=1)[0])
        self.area, self.foreign = self.server.parent, None
        if area:
            self.area.mkdir(parents=True)
            if server:
                (self.server / "public").mkdir(parents=True)
        self.stage = pathlib.Path(str(self.tree) + ".staging")
        self.source = self.local("/var/lib/bootwright/media/" + MEDIA)
        self.source.parent.mkdir(parents=True)
        self.source.write_bytes(SOURCE)
        self.extracts, self.kill, self.evidence, self.proofs, self.modes = 0, False, [], [], None
        self.checksummed = []
        self.values = role_tasks.role_defaults(ROLE)
        self.values.update({"bootwright_os_tree_digest": "1" * 64, "bootwright_os_tree_material": {},
                            "bootwright_os_tree_values": {"creator": CREATOR}, "bootwright_os_tree_request": {
                                "version": "os-package-tree-v1",
                                "area": ["services", "artifact-server"],
                                "identity": {"context": context, "profile": "rhel-9-8", "ownershipId": OWNER},
                                "publication": {"path": publication, "url": "https://artifacts.example.test/os/rhel-9-8/tree"},
                                "servedRoot": publication.split("/os/", maxsplit=1)[0],
                                "server": publication.split("/public/", maxsplit=1)[0],
                                "media": {"name": MEDIA, "sha256": SHA, "size": len(SOURCE)}}})
        monkeypatch.setattr(protocol, "emit", lambda value, **kwargs: self.evidence.append(value))
        monkeypatch.setattr(hosted_publication_owner, "parent_for", self.publication_parent)
        monkeypatch.setattr(hosted_publication_owner, "open_child", self.open_publication_child)
        for name in ("proved", "publish", "retire"):
            original = getattr(owned_service_directory, name)

            def as_fixture_owner(parent, leaf, claim, owner=os.getuid(), *, call=original, **manifest):
                return call(parent, leaf, claim, owner, **manifest)

            monkeypatch.setattr(owned_service_directory, name, as_fixture_owner)
        remove_entries = owned_service_directory.remove_entries

        def interrupt_retirement(directory, mount, *, keep=""):
            if self.kill and keep == service_claims.ROOT_MARK:
                self.kill = False
                raise Interrupted()
            return remove_entries(directory, mount, keep=keep)

        monkeypatch.setattr(owned_service_directory, "remove_entries", interrupt_retirement)

    @contextmanager
    def publication_parent(self, claim, create):
        """Map the proved server's descendant to the fixture's directory."""
        parent = self.local(claim.root).parent
        served = self.local(self.values["bootwright_os_tree_request"]["servedRoot"])
        if create and served.is_dir():
            parent.mkdir(parents=True, exist_ok=True)
        try:
            descriptor = os.open(parent, hosted_area.FLAGS)
        except FileNotFoundError:
            yield None
        else:
            try:
                yield descriptor
            finally:
                os.close(descriptor)

    @staticmethod
    def open_publication_child(stack, parent, name):
        try:
            child = os.open(name, hosted_area.FLAGS, dir_fd=parent)
        except FileNotFoundError:
            return None
        stack.callback(os.close, child)
        return child

    def own_publication(self):
        request = self.values["bootwright_os_tree_request"]
        claim = hosted_publication_owner.claim_for(request, CREATOR, "package-tree")
        hosted_publication_owner.converge(claim, "present")
        return claim

    def local(self, path):
        """The test host's path for one absolute path the role names."""
        path = str(path)
        assert path.startswith(MAPPED), "a task would act on %s, outside the paths the role owns" % path
        return self.root / path.lstrip("/")

    def run(self, name):
        Interpreter(ROLE, self.values, self.model, omit=self.leaves_out).run(name)

    def leaves_out(self, task):
        """The tasks this model does not run: a download, the listener proof, and a task of no module."""
        key = self.module(task)
        return not key or key.endswith("uri") or listener_proof.includes(task)

    def module(self, task):
        return next((key for key in task if key.startswith(("ansible.builtin.", "bootwright.core."))), None)

    def model(self, task, templar):
        key = self.module(task)
        if key.endswith("assert"):
            return None
        return self.invoke(key, templar.template(task[key]))

    def refusals(self):
        return [record["reason"] for record in self.evidence if record.get("phase") == "refused"]

    def completed(self):
        return [record for record in self.evidence if record.get("phase") == "completed"]

    def invoke(self, key, args):
        if key.endswith("hosted_area"):
            assert args["state"] == "proved", args
            root = str(self.root / "var/lib/bootwright-hosted")
            try:
                exists = hosted_area.prove(args["context"], args["path"], root, os.getuid())
            except hosted_area.Refusal as refusal:
                return {"failed": True, "changed": False, "msg": str(refusal)}
            self.proofs.append(list(args["path"]))
            return {"changed": False, "exists": exists}
        if key.endswith("managedos_tree_inspect"):
            request = args["request"]
            return {"changed": False, "observation": observe(str(self.local(request["publication"]["path"])), request["media"]["sha256"])}
        if key.endswith("hosted_publication_owner"):
            try:
                claim = hosted_publication_owner.claim_for(args["request"], args["creator"], args["kind"])
                return hosted_publication_owner.converge(claim, args["state"])
            except service_claims.Refused as refusal:
                return {"failed": True, "changed": False, "msg": str(refusal)}
        if key.endswith("managedos_tree_protocol"):
            action = protocol.ActionModule.__new__(protocol.ActionModule)
            action._task = SimpleNamespace(args=args)
            result = action.run(task_vars={})
            assert not result.get("failed"), result
            return result
        if key.endswith("stat"):
            return {"changed": False, "stat": self.stat(args)}
        if key.endswith("copy"):
            self.local(args["dest"]).write_text(args["content"])
            self.local(args["dest"]).chmod(int(args["mode"], 8))
            return {"changed": True}
        if key.endswith("file"):
            return self.file(args)
        assert key.endswith("command"), key
        argv = args["argv"]
        if argv[0].endswith("xorriso"):
            assert self.local(argv[argv.index("-indev") + 1]) == self.source
            self.extracts += 1
            self.stage.mkdir(parents=True, exist_ok=True)
            (self.stage / ".treeinfo").write_text("complete")
            (self.stage / "Packages").mkdir()
        elif argv[0].endswith("chmod"):
            assert argv[1] == "--recursive", argv
            self.modes = argv[2]
            for path in [self.local(argv[-1]), *self.local(argv[-1]).rglob("*")]:
                path.chmod(symbolic(self.modes, path))
        elif argv[0].endswith("mv"):
            os.rename(self.local(argv[-2]), self.local(argv[-1]))
        elif argv[0].endswith("rmdir"):
            try:
                os.rmdir(self.local(argv[-1]))
            except OSError as error:
                if error.errno != errno.ENOTEMPTY:
                    raise
        else:
            assert argv[0].endswith("chcon")
        return {"changed": True}

    def stat(self, args):
        assert args.get("follow") is False, args
        path = self.local(args["path"])
        try:
            info = os.lstat(path)
        except FileNotFoundError:
            return {"exists": False}
        owner = 4242 if path == self.foreign else 0 if info.st_uid == os.getuid() else info.st_uid
        result = {"exists": True, "isreg": stat.S_ISREG(info.st_mode), "islnk": stat.S_ISLNK(info.st_mode),
                  "isdir": stat.S_ISDIR(info.st_mode), "size": info.st_size, "uid": owner,
                  "wgrp": bool(info.st_mode & stat.S_IWGRP), "woth": bool(info.st_mode & stat.S_IWOTH)}
        if args.get("get_checksum") and result["isreg"]:
            assert args.get("checksum_algorithm") == "sha256", args
            self.checksummed.append(path)
            result["checksum"] = hashlib.sha256(path.read_bytes()).hexdigest()
        return result

    def file(self, args):
        path = self.local(args["path"])
        exists = path.exists()
        if args["state"] == "directory":
            path.mkdir(parents=True, exist_ok=True)
            return {"changed": not exists}
        if self.kill and path == self.tree:
            self.kill = False
            raise Interrupted()
        if path.is_dir():
            shutil.rmtree(path)
        elif exists:
            path.unlink()
        return {"changed": exists}


@pytest.mark.parametrize("partial", ["staging", "unmarked", "none"])
def test_publication_recovers_partial_work_and_replays_without_extracting(tmp_path, monkeypatch, partial):
    host = Host(tmp_path, monkeypatch)
    if partial != "none":
        host.own_publication()
        path = host.stage if partial == "staging" else host.tree
        path.mkdir(parents=True)
        (path / "partial").write_text("partial")
    host.run("apply.yml")
    assert observe(str(host.tree), SHA) == {"content": True, "tree": True, "identity": SHA, "staging": False}
    host.run("apply.yml")
    assert host.extracts == 1
    assert host.evidence[-1]["outcome"] == "unchanged"


def test_interrupted_removal_withdraws_owned_tree_and_retry_proves_absence(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    host.kill = True
    with pytest.raises(Interrupted):
        host.run("destroy.yml")
    assert not observe(str(host.tree), SHA)["content"]
    assert any(host.tree.parent.parent.glob(".service-remov*"))
    host.run("destroy.yml")
    assert not host.tree.exists() and not host.stage.exists()
    assert host.evidence[-1]["evidence"]["postcondition"]


def test_inspection_refuses_a_link_or_unreadable_identity(tmp_path):
    tree = tmp_path / "tree"
    tree.symlink_to(tmp_path, target_is_directory=True)
    with pytest.raises(OSError):
        observe(str(tree), SHA)
    tree.unlink()
    tree.mkdir()
    (tree / ".bootwright-tree-identity").write_text("malformed")
    with pytest.raises(OSError):
        observe(str(tree), SHA)


def test_removal_takes_only_its_profile_incarnation_directory(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.own_publication()
    sibling = host.tree.parent.parent / "another-incarnation"
    sibling.mkdir()
    (sibling / "unrelated").write_text("preserve")
    host.run("destroy.yml")
    assert not host.tree.parent.exists()
    assert (sibling / "unrelated").read_text() == "preserve"
    assert host.evidence[-1]["outcome"] == "changed"


def test_removal_withdraws_drifted_payload_only_from_owned_path(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    (host.tree / ".bootwright-tree-identity").write_text("a" * 64 + "\n")
    unrelated = host.tree.parent.parent / "unrelated"
    unrelated.write_text("preserve")
    host.run("destroy.yml")
    assert not host.tree.exists()
    assert unrelated.read_text() == "preserve"
    assert host.evidence[-1]["evidence"]["postcondition"]


@pytest.mark.parametrize("operation", ["apply.yml", "destroy.yml", "observe.yml"])
def test_the_same_path_claimed_by_another_creator_is_preserved(tmp_path, monkeypatch, operation):
    host = Host(tmp_path, monkeypatch)
    host.own_publication()
    host.tree.mkdir()
    foreign = host.tree / "preserved"
    foreign.write_text("no ownership transfer")
    host.values["bootwright_os_tree_values"]["creator"] = "op-" + "4" * 32
    with pytest.raises(TaskFailed, match="owner|proved"):
        host.run(operation)
    assert foreign.read_text() == "no ownership transfer"
    assert host.extracts == 0 and not host.completed()


def contents(directory):
    return {str(path.relative_to(directory)): path.read_bytes() for path in sorted(directory.rglob("*")) if path.is_file()}


def test_apply_refuses_a_tree_published_from_another_source(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.own_publication()
    host.tree.mkdir()
    (host.tree / ".treeinfo").write_text("[general]\n")
    (host.tree / ".bootwright-tree-identity").write_text("a" * 64 + "\n")
    before = contents(host.tree)
    with pytest.raises(TaskFailed, match="Refuse an existing tree from another source"):
        host.run("apply.yml")
    assert host.refusals() == ["tree-source-drift"]
    assert host.extracts == 0 and not host.stage.exists()
    assert contents(host.tree) == before
    assert not host.completed()


def test_a_tree_from_another_source_over_a_pruned_dvd_names_the_drift(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.own_publication()
    host.tree.mkdir()
    (host.tree / ".treeinfo").write_text("[general]\n")
    (host.tree / ".bootwright-tree-identity").write_text("a" * 64 + "\n")
    host.source.unlink()
    with pytest.raises(TaskFailed, match="Refuse an existing tree from another source"):
        host.run("apply.yml")
    assert host.refusals() == ["tree-source-drift"]
    assert host.checksummed == [] and host.extracts == 0


@pytest.mark.parametrize("change", ["size", "checksum", "link", "absent"])
def test_apply_refuses_source_media_changed_after_planning_before_extraction(tmp_path, monkeypatch, change):
    host = Host(tmp_path, monkeypatch)
    if change == "size":
        host.source.write_bytes(SOURCE + b"appended")
    elif change == "checksum":
        host.source.write_bytes(SOURCE.upper())
        assert len(SOURCE.upper()) == len(SOURCE)
    elif change == "link":
        frozen = host.source.with_name("elsewhere.iso")
        host.source.rename(frozen)
        host.source.symlink_to(frozen)
    else:
        host.source.unlink()
    with pytest.raises(TaskFailed, match="Refuse source media that changed after planning"):
        host.run("apply.yml")
    assert host.refusals() == ["media-changed-tree"]
    assert host.extracts == 0 and not host.tree.exists() and not host.stage.exists()
    assert not host.completed()


def test_a_replay_over_a_complete_tree_reads_no_dvd(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    assert host.checksummed == [host.source]
    host.checksummed.clear()
    host.run("apply.yml")
    assert host.checksummed == [] and host.extracts == 1
    assert host.evidence[-1]["outcome"] == "unchanged"


def test_a_pruned_dvd_with_a_complete_tree_succeeds(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    host.source.unlink()
    host.run("apply.yml")
    assert not host.refusals() and host.extracts == 1
    assert host.evidence[-1]["outcome"] == "unchanged"


@pytest.mark.parametrize("partial", ["staging", "unmarked"])
def test_an_incomplete_tree_with_a_changed_dvd_still_refuses(tmp_path, monkeypatch, partial):
    host = Host(tmp_path, monkeypatch)
    host.own_publication()
    path = host.stage if partial == "staging" else host.tree
    path.mkdir(parents=True)
    (path / "partial").write_text("partial")
    host.source.write_bytes(SOURCE + b"appended")
    with pytest.raises(TaskFailed, match="Refuse source media that changed after planning"):
        host.run("apply.yml")
    assert host.refusals() == ["media-changed-tree"]
    assert host.extracts == 0 and not host.completed()


def test_apply_from_the_frozen_source_names_no_refusal(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    assert not host.refusals()
    assert host.extracts == 1 and host.completed()[-1]["evidence"]["postcondition"]


@pytest.mark.parametrize("operation", ["apply.yml", "destroy.yml", "observe.yml"])
def test_every_entry_point_proves_the_artifact_servers_hosted_directories_before_any_effect(tmp_path, monkeypatch, operation):
    host = Host(tmp_path, monkeypatch)
    host.area.chmod(0o755)
    host.tree.mkdir(parents=True)
    (host.tree / "preserved").write_text("kept")
    with pytest.raises(TaskFailed, match="is not a directory only root may enter"):
        host.run(operation)
    assert host.extracts == 0 and not host.evidence[1:]
    assert not host.stage.exists() and (host.tree / "preserved").read_text() == "kept"


def test_the_proof_names_the_servers_service_directories(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    assert host.proofs == [["services", "artifact-server"]]


# The artifact server creates its content root 0755, so its container can read
# what it serves; only the private directories above it are the hosted area
# (B1293).
@pytest.mark.parametrize("operation", ["apply.yml", "destroy.yml", "observe.yml"])
def test_the_servers_own_content_root_is_never_refused(tmp_path, monkeypatch, operation):
    host = Host(tmp_path, monkeypatch)
    host.server.chmod(0o755)
    host.run(operation)
    assert not host.refusals()


def test_the_tree_proves_exactly_the_area_the_artifact_server_proves():
    server = role_tasks.role_defaults(ROLE.parent / "infra_managed_service")
    tree = role_tasks.role_defaults(ROLE)
    content_root = PUBLICATION.split("/public/", maxsplit=1)[0]
    values = {"bootwright_managed_service_request": {"contentRoot": content_root},
              "bootwright_os_tree_request": {"area": ["services", "artifact-server"], "publication": {"path": PUBLICATION}}}
    proved = [Templar(loader=LOADER, variables=dict(values, **source)).template(source[name])
              for source, name in ((server, "infra_managed_service_area"), (tree, "managedos_package_tree_area"))]
    assert proved[0] == proved[1] == ["services", "artifact-server"]


def hosted(host):
    return sorted(str(path.relative_to(host.root)) for path in (host.root / "var/lib/bootwright-hosted").rglob("*"))


# Only the artifact server creates its directories, the private ones 0700 and
# its content root 0755; a tree applied before it must not make them with the
# default mode, which the server's own next apply would refuse (B1294). The
# refusal is named, so the runner reports its remedy.
def unapplied(host):
    return pytest.raises(TaskFailed, match="Refuse an artifact server that is not applied before any effect")


@pytest.mark.parametrize("present", [None, 1, 0], ids=["no hosted root", "context only", "services only"])
def test_apply_refuses_a_missing_artifact_server_area_before_any_effect(tmp_path, monkeypatch, present):
    host = Host(tmp_path, monkeypatch, area=False)
    if present is not None:
        host.area.parents[present].mkdir(parents=True)
    before = hosted(host)
    with unapplied(host):
        host.run("apply.yml")
    assert hosted(host) == before
    assert host.refusals() == ["artifact-server-not-applied"]
    assert host.extracts == 0 and not host.completed()


def break_server(host, how):
    if how == "missing":
        (host.server / "public").rmdir()
        host.server.rmdir()
    elif how == "file":
        (host.server / "public").rmdir()
        host.server.rmdir()
        host.server.write_text("not a directory")
    elif how == "link":
        (host.server / "public").rmdir()
        host.server.rmdir()
        host.server.symlink_to(host.root, target_is_directory=True)
    elif how == "group-writable":
        host.server.chmod(0o775)
    elif how == "other-writable":
        host.server.chmod(0o757)
    else:
        host.foreign = host.server


SERVER_FAULTS = ["missing", "file", "link", "group-writable", "other-writable", "not root"]


@pytest.mark.parametrize("how", SERVER_FAULTS)
def test_apply_refuses_a_missing_or_unsafe_content_root_before_any_effect(tmp_path, monkeypatch, how):
    host = Host(tmp_path, monkeypatch)
    break_server(host, how)
    before = hosted(host)
    with unapplied(host):
        host.run("apply.yml")
    assert hosted(host) == before
    assert host.refusals() == ["artifact-server-not-applied"]
    assert host.extracts == 0 and not host.tree.parent.exists() and not host.completed()


@pytest.mark.parametrize("operation", ["destroy.yml", "observe.yml"])
@pytest.mark.parametrize("where", ["no area", "no content root"])
def test_removal_and_observation_of_a_host_without_the_server_create_nothing_and_do_not_refuse(tmp_path, monkeypatch, operation, where):
    host = Host(tmp_path, monkeypatch, area=where == "no content root", server=False)
    before = hosted(host)
    host.run(operation)
    host.run(operation)
    assert hosted(host) == before and not host.refusals()
    for record in host.completed():
        assert record["outcome"] == "unchanged"
        assert record["evidence"]["content"] is False and record["evidence"]["tree"] is False
        if operation == "destroy.yml":
            assert record["evidence"]["absent"] and record["evidence"]["postcondition"]
    assert len(host.completed()) == 2


_ROOT = "/var/lib/bootwright-hosted/lab/services/artifact-server/artifacts"
_MALFORMED = {
    "an extra component before the tree": PUBLICATION.removesuffix("/tree") + "/extra/tree",
    "an extra component after the tree": PUBLICATION + "/extra",
    "an extra component in the content root": _ROOT + "/nested/public/os/rhel-9-8/tree",
    "a trailing slash": PUBLICATION + "/",
    "another service kind": PUBLICATION.replace("/artifact-server/", "/dns/"),
    "another area": PUBLICATION.replace("/services/", "/machines/"),
    "another hosted root": PUBLICATION.replace("/bootwright-hosted/", "/bootwright/"),
    "another context": PUBLICATION.replace("/lab/", "/other/"),
    "another profile": PUBLICATION.replace("/rhel-9-8/", "/rhel-8-10/"),
    "another served directory": PUBLICATION.replace("/public/", "/private/"),
    "another consumer": PUBLICATION.replace("/os/", "/iso/"),
    "another leaf": PUBLICATION.removesuffix("/tree") + "/install.iso",
    "another incarnation": PUBLICATION.replace(OWNER, "ctx-" + "4" * 32),
    "an empty server name": PUBLICATION.replace("/artifacts/", "//"),
    "an empty component": PUBLICATION.replace("/public/os/", "/public//"),
    "a dot server name": PUBLICATION.replace("/artifacts/", "/./"),
    "a dot-dot server name": PUBLICATION.replace("/artifacts/", "/../"),
    "a dot-dot in place of the served directory": PUBLICATION.replace("/public/", "/../"),
    "a dot in place of the consumer": PUBLICATION.replace("/os/", "/./"),
    "a relative path": PUBLICATION.lstrip("/"),
}
# The hosted roots the request froze are proved against each other and the
# context before any of them is used.
_MALFORMED_ROOTS = {
    "an area of another service": {"area": ["services", "dns"]},
    "an empty area": {"area": []},
    "a dot-dot area": {"area": ["services", ".."]},
    "a server in another context": {"server": _ROOT.replace("/lab/", "/other/")},
    "a server beneath another area": {"server": _ROOT.replace("/services/", "/machines/")},
    "a nested server": {"server": _ROOT + "/nested"},
    "a served root outside its server": {"servedRoot": _ROOT.replace("/artifacts", "/other") + "/public"},
    "a dot-dot served root": {"servedRoot": _ROOT + "/.."},
}


@pytest.mark.parametrize("operation", ["apply.yml", "destroy.yml", "observe.yml"])
@pytest.mark.parametrize("name", sorted(_MALFORMED))
def test_every_entry_point_refuses_a_publication_path_not_in_the_servers_normal_form(tmp_path, monkeypatch, operation, name):
    host = Host(tmp_path, monkeypatch)
    host.values["bootwright_os_tree_request"]["publication"]["path"] = _MALFORMED[name]
    before = hosted(host)
    with pytest.raises(TaskFailed, match="Validate the frozen package tree request"):
        host.run(operation)
    assert hosted(host) == before
    assert not host.evidence and host.extracts == 0 and not host.proofs


@pytest.mark.parametrize("operation", ["apply.yml", "destroy.yml", "observe.yml"])
@pytest.mark.parametrize("name", sorted(_MALFORMED_ROOTS))
def test_every_entry_point_refuses_hosted_roots_not_in_the_servers_normal_form(tmp_path, monkeypatch, operation, name):
    host = Host(tmp_path, monkeypatch)
    host.values["bootwright_os_tree_request"].update(_MALFORMED_ROOTS[name])
    before = hosted(host)
    with pytest.raises(TaskFailed, match="Validate the frozen package tree request"):
        host.run(operation)
    assert hosted(host) == before
    assert not host.evidence and host.extracts == 0 and not host.proofs


def test_a_server_of_another_name_publishes_in_normal_form(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    publication = PUBLICATION.replace("/artifacts/", "/lab-artifacts-v2/")
    host.values["bootwright_os_tree_request"]["publication"]["path"] = publication
    host.values["bootwright_os_tree_request"]["servedRoot"] = publication.split("/os/", maxsplit=1)[0]
    host.values["bootwright_os_tree_request"]["server"] = publication.split("/public/", maxsplit=1)[0]
    host.tree = host.local(publication)
    host.stage = pathlib.Path(str(host.tree) + ".staging")
    host.local(host.values["bootwright_os_tree_request"]["servedRoot"]).mkdir(parents=True)
    host.run("apply.yml")
    assert host.proofs == [["services", "artifact-server"]]
    assert host.completed()[-1]["evidence"]["postcondition"]


def test_a_context_named_with_digits_and_dashes_publishes_in_normal_form(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch, context="lab-6-nodes-ceph-network-matrix")
    host.run("apply.yml")
    assert host.proofs == [["services", "artifact-server"]]
    assert host.completed()[-1]["evidence"]["postcondition"]
    host.run("destroy.yml")
    assert not host.tree.exists()


# The extractor runs under the elevated process's private creation mask
# (audit 010 WP1.18), so its files arrive 0600 and its directories 0700, which
# the serving workers, group root, cannot read: the modes are set explicitly.
def served_tree_modes(host):
    return {str(path.relative_to(host.tree)): stat.S_IMODE(path.lstat().st_mode)
            for path in [host.tree, *sorted(host.tree.rglob("*"))]}


def test_the_published_tree_is_readable_by_group_root_and_by_no_other_account(tmp_path, monkeypatch):
    host = Host(tmp_path, monkeypatch)
    host.run("apply.yml")
    assert host.modes == "u=rwX,g=rX,o="
    modes = served_tree_modes(host)
    assert modes[".treeinfo"] == 0o640 and modes["Packages"] == 0o750 and modes["."] == 0o750
    assert all(mode & 0o040 and not mode & 0o007 for mode in modes.values()), modes


def test_the_extracted_tree_modes_are_set_between_the_extraction_and_the_label_and_move():
    tasks = list(role_tasks.flatten(yaml.safe_load((ROLE / "tasks" / "apply.yml").read_text())))
    commands = [(index, task["ansible.builtin.command"]["argv"]) for index, task in enumerate(tasks)
                if isinstance(task.get("ansible.builtin.command"), dict)]
    where = {argv[0].rsplit("/", 1)[-1]: index for index, argv in commands}
    assert where["xorriso"] < where["chmod"] < where["chcon"] < where["mv"], where
    argv = dict(commands)[where["chmod"]]
    assert argv == ["/usr/bin/chmod", "--recursive", "u=rwX,g=rX,o=", "{{ managedos_package_tree_staging }}"]
