"""Exercise marked publication lifecycle with synthetic local directories."""

from __future__ import annotations

from contextlib import contextmanager
import os
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import owned_service_directory, service_claims
from ansible_collections.bootwright.core.plugins.modules import hosted_publication_owner

OWNER = "ctx-" + "a" * 32
CREATOR = "op-" + "b" * 32
BASE = "/var/lib/bootwright-hosted/sample/services/artifact-server/artifacts/public"


def test_main_proves_the_exact_publication_and_locks_only_a_mutation(monkeypatch, run_module):
    calls = []

    @contextmanager
    def locked(_target, creator, *, wait):
        assert creator == CREATOR and wait == hosted_publication_owner.host_lock.GRACE
        calls.append("lock")
        yield
        calls.append("unlock")

    def converge(claim, state, manifest):
        assert manifest is None and claim.creator == CREATOR and claim.root == BASE + "/os/trees/profile/" + OWNER
        calls.append(state)
        return {"changed": state != "proved", "exists": True}

    monkeypatch.setattr(hosted_publication_owner.host_lock, "exclusive", locked)
    monkeypatch.setattr(hosted_publication_owner, "converge", converge)
    arguments = {
        "request": {"identity": {"context": "sample", "profile": "profile", "ownershipId": OWNER},
                    "publication": {"path": BASE + "/os/trees/profile/" + OWNER + "/tree"}},
        "creator": CREATOR, "kind": "package-tree",
    }
    proof = run_module(hosted_publication_owner, dict(arguments, state="proved", _ansible_check_mode=True))
    assert proof["exists"] and not proof["changed"] and calls == ["proved"]
    refused = run_module(hosted_publication_owner, dict(arguments, state="present", _ansible_check_mode=True))
    assert refused["failed"] and calls == ["proved"]
    present = run_module(hosted_publication_owner, dict(arguments, state="present"))
    assert present["exists"] and present["changed"] and calls == ["proved", "lock", "present", "unlock"]


def test_package_tree_accepts_only_its_frozen_publication():
    request = {"identity": {"context": "sample", "profile": "profile", "ownershipId": OWNER},
               "publication": {"path": BASE + "/os/trees/profile/" + OWNER + "/tree"}}
    claimed = hosted_publication_owner.claim_for(request, CREATOR, "package-tree")
    assert claimed.root == BASE + "/os/trees/profile/" + OWNER
    for path in (BASE + "/os/machines/profile/" + OWNER + "/tree", BASE + "/os/trees/profile/" + OWNER + "/install.iso",
                 BASE + "/os/trees/foreign/" + OWNER + "/tree", "/tmp/tree"):
        with pytest.raises(service_claims.Refused):
            hosted_publication_owner.claim_for(dict(request, publication={"path": path}), CREATOR, "package-tree")


def test_work_is_rebuilt_only_after_its_owner_mark_is_proved(tmp_path, monkeypatch):
    request = {"identity": {"context": "sample", "object": "node", "ownershipId": OWNER}}
    claimed = hosted_publication_owner.claim_for(request, CREATOR, "installer-work")

    @contextmanager
    def parent(_claim, _create):
        descriptor = os.open(tmp_path, os.O_DIRECTORY)
        try:
            yield descriptor
        finally:
            os.close(descriptor)

    monkeypatch.setattr(hosted_publication_owner, "parent_for", parent)

    def local_owner(method):
        def owned(parent_fd, name, claim, owner=None, **manifest):
            return method(parent_fd, name, claim, os.geteuid() if owner is None else owner, **manifest)
        return owned

    for method in ("publish", "proved", "retire"):
        monkeypatch.setattr(owned_service_directory, method, local_owner(getattr(owned_service_directory, method)))
    converge = hosted_publication_owner.converge
    assert converge(claimed, "proved") == {"changed": False, "exists": False}
    assert converge(claimed, "present") == {"changed": True, "exists": True}
    content = tmp_path / "install" / "installer.iso"
    content.write_bytes(b"synthetic")
    foreign = hosted_publication_owner.claim_for(request, "op-" + "c" * 32, "installer-work")
    for state in ("proved", "rebuilt", "absent"):
        with pytest.raises(service_claims.Refused):
            converge(foreign, state)
    assert content.read_bytes() == b"synthetic"
    assert converge(claimed, "rebuilt") == {"changed": True, "exists": True}
    assert not content.exists()
    assert converge(claimed, "absent") == {"changed": True, "exists": False}
    assert converge(claimed, "absent") == {"changed": False, "exists": False}


def test_registry_guard_refuses_a_same_named_containers_other_storage(monkeypatch):
    request = {"identity": {"context": "sample", "registry": "images", "ownershipId": OWNER}}
    claim = hosted_publication_owner.claim_for(request, CREATOR, "registry-mirror")
    assert claim.root == "/var/lib/bootwright-hosted/sample/services/registry/images/data/" + OWNER
    runner = object()
    infra = hosted_publication_owner.infra_service
    monkeypatch.setattr(infra, "command_runner", lambda: runner)
    monkeypatch.setattr(infra, "container_identity", lambda given, binding: "a" * 64)
    mount = [claim.root]
    held = (8, 1000)
    monkeypatch.setattr(infra, "podman", lambda given, args: (0, "123\n" + "\n".join(mount) + "\n"))
    monkeypatch.setattr(hosted_publication_owner, "container_storage_identity", lambda pid: held)
    hosted_publication_owner.prove_registry_mount(claim, claim.root, held)
    with pytest.raises(service_claims.Refused, match="directory inode"):
        hosted_publication_owner.prove_registry_mount(claim, claim.root, (8, 1001))
    for foreign in ([claim.root.replace(OWNER, "ctx-" + "d" * 32)], [claim.root, claim.root]):
        mount[:] = foreign
        with pytest.raises(service_claims.Refused):
            hosted_publication_owner.prove_registry_mount(claim, claim.root, held)
    with pytest.raises(service_claims.Refused):
        hosted_publication_owner.converge(claim, "absent")


def test_only_the_proved_package_tree_stage_is_cleaned(tmp_path, monkeypatch):
    request = {"identity": {"context": "sample", "profile": "profile", "ownershipId": OWNER},
               "publication": {"path": BASE + "/os/trees/profile/" + OWNER + "/tree"}}
    claim = hosted_publication_owner.claim_for(request, CREATOR, "package-tree")
    root = tmp_path / OWNER
    root.mkdir()
    stage = root / "tree.staging"
    stage.mkdir()
    (stage / "fixture").write_text("temporary")
    kept = root / "tree"
    kept.mkdir()
    (kept / "fixture").write_text("published")
    open_child = hosted_publication_owner.open_child

    def opened(stack, parent, name):
        return open_child(stack, parent, name, owner=os.geteuid())

    monkeypatch.setattr(hosted_publication_owner, "open_child", opened)
    monkeypatch.setattr(service_claims, "owns_root", lambda _root, _claim: False)
    parent = os.open(tmp_path, os.O_DIRECTORY)
    try:
        with pytest.raises(service_claims.Refused, match="owner proof"):
            hosted_publication_owner.remove_tree_stage(parent, OWNER, claim)
        assert (stage / "fixture").read_text() == "temporary"
        monkeypatch.setattr(service_claims, "owns_root", lambda _root, _claim: True)
        assert hosted_publication_owner.remove_tree_stage(parent, OWNER, claim) == (True, True)
        assert hosted_publication_owner.remove_tree_stage(parent, OWNER, claim) == (False, True)
        assert hosted_publication_owner.remove_tree_stage(parent, "missing", claim) == (False, False)
    finally:
        os.close(parent)
    assert (kept / "fixture").read_text() == "published"


@pytest.mark.parametrize("shape", ["owned store", "absent service", "foreign owner", "absent store"])
def test_registry_parent_proves_ownership_before_lending_a_descriptor(tmp_path, monkeypatch, shape):
    install = hosted_publication_owner
    request = {"identity": {"context": "sample", "registry": "images", "ownershipId": OWNER}}
    claim = install.claim_for(request, CREATOR, "registry-mirror")
    hosted = install.hosted_area.target("sample", ["services", "registry"])
    instance = tmp_path / "images"
    data = instance / "data"
    store = data / OWNER
    if shape == "owned store":
        store.mkdir(parents=True)
    elif shape != "absent service":
        data.mkdir(parents=True)
    entries = [SimpleNamespace(owner=claim.owner, root=hosted + "/images")] if shape != "foreign owner" else []

    def walk(context, components, root, owner, create):
        assert context == "sample" and list(components) == ["services", "registry"]
        assert root == install.hosted_area.ROOT and owner == 0 and not create
        found = [] if shape == "absent service" else [hosted]
        return [os.open(tmp_path, os.O_DIRECTORY)], found or [root], False

    @contextmanager
    def ledger():
        yield object()

    original = install.open_child

    def opener(stack, parent, name):
        return original(stack, parent, name, owner=os.geteuid())

    proved = []
    monkeypatch.setattr(install.hosted_area, "walk", walk)
    monkeypatch.setattr(install, "open_child", opener)
    monkeypatch.setattr(service_claims, "hosted_root", ledger)
    monkeypatch.setattr(service_claims, "read", lambda _fd: entries)
    monkeypatch.setattr(service_claims, "owns_root", lambda fd, proof: os.fstat(fd).st_ino == instance.stat().st_ino and proof in entries)
    monkeypatch.setattr(install, "prove_registry_mount", lambda proof, root, held: proved.append((proof, root, held)))

    if shape in ("foreign owner", "absent store"):
        with pytest.raises(service_claims.Refused):
            with install.parent_for(claim, False):
                pytest.fail("a registry without an owned store lent a descriptor")
        assert not proved
    else:
        with install.parent_for(claim, False) as parent:
            if shape == "absent service":
                assert parent is None and not proved
            else:
                assert os.fstat(parent).st_ino == data.stat().st_ino
                assert proved == [(entries[0], claim.root, (store.stat().st_dev, store.stat().st_ino))]
