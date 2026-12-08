"""Exercise an artifact mirror's per-entry labeling and removal over synthetic local directories."""

from __future__ import annotations

from contextlib import contextmanager
import os

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import bounded_process, owned_service_directory, service_claims
from ansible_collections.bootwright.core.plugins.modules import hosted_publication_owner

OWNER = "ctx-" + "a" * 32
CREATOR = "op-" + "b" * 32
SERVED = "/var/lib/bootwright-hosted/lab/services/artifact-server/artifacts/public"
FILES = ["helm/v4.3.1/helm.tar.gz", "kubectl/v1.37.2/kubectl", "kubectl/v1.37.2/kubectl.sha256"]
REQUEST = {
    "identity": {"context": "lab", "environment": "lab", "ownershipId": OWNER, "server": "artifacts"},
    "root": SERVED + "/mirror/lab/" + OWNER,
    "files": [{"path": path} for path in FILES],
}


@pytest.fixture(name="mirror")
def fixture_mirror(tmp_path, monkeypatch):
    """A served root holding mirror/lab with this incarnation's marked mirror and every manifest file."""
    served = tmp_path / "public"
    environment = served / "mirror" / "lab"
    environment.mkdir(parents=True)
    for directory in (served, served / "mirror", environment):
        directory.chmod(0o755)

    @contextmanager
    def parent(_claim, _create):
        descriptor = os.open(environment, os.O_DIRECTORY)
        try:
            yield descriptor
        finally:
            os.close(descriptor)

    monkeypatch.setattr(hosted_publication_owner, "parent_for", parent)
    retire, label_mirror = owned_service_directory.retire, hosted_publication_owner.label_mirror
    monkeypatch.setattr(owned_service_directory, "retire", lambda *args, **kwargs: retire(*args, owner=os.geteuid(), **kwargs))
    monkeypatch.setattr(hosted_publication_owner, "label_mirror", lambda *args: label_mirror(*args, owner=os.geteuid()))
    claim = hosted_publication_owner.claim_for(REQUEST, CREATOR, "mirror-files")
    descriptor = os.open(environment, os.O_DIRECTORY)
    try:
        assert owned_service_directory.publish(descriptor, OWNER, claim, os.geteuid())
    finally:
        os.close(descriptor)
    root = environment / OWNER
    for path in FILES:
        (root / path).parent.mkdir(parents=True, exist_ok=True)
        (root / path).write_bytes(b"synthetic")
    for directory in ("helm", "helm/v4.3.1", "kubectl", "kubectl/v1.37.2"):
        (root / directory).chmod(0o755)
    return claim, served, root


def manifest():
    return hosted_publication_owner.manifest_for(REQUEST, "mirror-files")


def removed(claim):
    return hosted_publication_owner.converge(claim, "absent", manifest())


def stage_and_record(root):
    return sorted(name for name in os.listdir(root.parent) if name.startswith(".service-remov"))


def test_a_removal_unlinks_each_manifest_file_then_each_emptied_directory_bottom_up(mirror, monkeypatch):
    claim, _served, root = mirror
    order = []
    remove_at = owned_service_directory.remove_at
    monkeypatch.setattr(owned_service_directory, "remove_at", lambda held, mount, path, kind: (order.append(path), remove_at(held, mount, path, kind)))
    monkeypatch.setattr(owned_service_directory, "remove_entries", lambda *_args, **_kwargs: pytest.fail("the mirror is never removed recursively"))
    assert removed(claim) == {"changed": True, "exists": False}
    assert order == sorted(FILES) + ["helm/v4.3.1", "kubectl/v1.37.2", "helm", "kubectl"]
    assert not root.exists() and os.listdir(root.parent) == []
    assert removed(claim) == {"changed": False, "exists": False}


@pytest.mark.parametrize("plant", ("file", "file-link", "directory-link", "directory", "fifo"))
def test_an_unexpected_entry_refuses_before_any_removal_and_no_link_is_followed(mirror, tmp_path, plant):
    claim, _served, root = mirror
    outside = tmp_path / "outside"
    outside.mkdir()
    (outside / "kubectl").write_bytes(b"foreign")
    if plant == "file":
        (root / "kubectl" / "stray").write_bytes(b"stray")
    elif plant == "file-link":
        (root / "kubectl" / "v1.37.2" / "kubectl").unlink()
        (root / "kubectl" / "v1.37.2" / "kubectl").symlink_to(outside / "kubectl")
    elif plant == "directory-link":
        (root / "kubectl" / "v1.37.2" / "kubectl").unlink()
        (root / "kubectl" / "v1.37.2" / "kubectl.sha256").unlink()
        (root / "kubectl" / "v1.37.2").rmdir()
        (root / "kubectl" / "v1.37.2").symlink_to(outside)
    elif plant == "directory":
        (root / "helm" / "v4.3.1" / "extra").mkdir()
    else:
        os.mkfifo(root / "helm" / "stray")
    before = sorted(str(path.relative_to(root)) for path in root.rglob("*"))
    with pytest.raises(owned_service_directory.ForeignEntry):
        removed(claim)
    assert sorted(str(path.relative_to(root)) for path in root.rglob("*")) == before
    assert stage_and_record(root) == [] and (root / service_claims.ROOT_MARK).exists()
    assert (outside / "kubectl").read_bytes() == b"foreign"


def test_a_removal_cut_off_after_its_first_unlink_completes_on_the_next_run(mirror, monkeypatch):
    claim, _served, root = mirror
    remove_at = owned_service_directory.remove_at
    calls = []

    def interrupted(held, mount, path, kind):
        if calls:
            raise KeyboardInterrupt
        calls.append(path)
        return remove_at(held, mount, path, kind)

    monkeypatch.setattr(owned_service_directory, "remove_at", interrupted)
    with pytest.raises(KeyboardInterrupt):
        removed(claim)
    assert not root.exists() and len(stage_and_record(root)) == 2
    assert hosted_publication_owner.converge(claim, "proved", manifest()) == {"changed": False, "exists": False, "retiring": True}
    monkeypatch.setattr(owned_service_directory, "remove_at", remove_at)
    assert removed(claim) == {"changed": True, "exists": False}
    assert os.listdir(root.parent) == []


def test_a_removal_after_a_cut_off_refuses_an_entry_planted_in_the_staged_directory(mirror, monkeypatch):
    claim, _served, root = mirror
    remove_manifest = owned_service_directory.remove_manifest

    def cut_off(*_args):
        raise KeyboardInterrupt

    monkeypatch.setattr(owned_service_directory, "remove_manifest", cut_off)
    with pytest.raises(KeyboardInterrupt):
        removed(claim)
    stage = root.parent / next(name for name in stage_and_record(root) if name.startswith(".service-removing-"))
    (stage / "helm" / "planted").write_bytes(b"planted")
    monkeypatch.setattr(owned_service_directory, "remove_manifest", remove_manifest)
    with pytest.raises(owned_service_directory.ForeignEntry):
        removed(claim)
    assert (stage / "helm" / "planted").exists() and (stage / FILES[0]).exists()


def labeled(monkeypatch):
    """Record, for each chcon run, the reference and the entry it reaches through the held descriptor."""
    seen = []

    def run(argv, *, timeout, limit, environment, pass_fds):
        assert argv[0] == "/usr/bin/chcon" and len(argv) == 3 and "--recursive" not in argv and timeout and limit
        assert environment["PATH"] == "/usr/bin:/usr/sbin"
        reference = argv[1].removeprefix("--reference=")
        assert [reference, argv[2]] == ["/proc/self/fd/%d" % fd for fd in pass_fds]
        seen.append((os.readlink(reference), os.readlink(argv[2])))
        return bounded_process.Result(0, b"", b"")

    monkeypatch.setattr(hosted_publication_owner.bounded_process, "run", run)
    return seen


def test_apply_labels_each_published_entry_once_like_the_served_root(mirror, monkeypatch):
    claim, served, root = mirror
    (root / FILES[2]).unlink()
    (root / "stray").write_bytes(b"not in the manifest")
    seen = labeled(monkeypatch)
    assert hosted_publication_owner.converge(claim, "labeled", manifest()) == {"changed": True, "exists": True}
    assert owned_service_directory.recorded_manifest(os.open(root, os.O_DIRECTORY), os.geteuid()) == manifest()
    assert {reference for reference, _entry in seen} == {str(served)}
    expected = [served / "mirror", served / "mirror" / "lab", root] + [root / path for path in (
        "helm", "kubectl", "helm/v4.3.1", "kubectl/v1.37.2", FILES[0], FILES[1])]
    assert [entry for _reference, entry in seen] == [str(path) for path in expected]


@pytest.mark.parametrize("plant", ("file-link", "directory-link"))
def test_apply_refuses_a_link_where_the_manifest_names_an_entry_and_never_labels_its_target(mirror, tmp_path, monkeypatch, plant):
    claim, _served, root = mirror
    outside = tmp_path / "outside"
    outside.mkdir()
    if plant == "file-link":
        (root / FILES[0]).unlink()
        (root / FILES[0]).symlink_to(outside / "target")
        (outside / "target").write_bytes(b"foreign")
    else:
        for path in FILES[1:]:
            (root / path).unlink()
        (root / "kubectl" / "v1.37.2").rmdir()
        (root / "kubectl" / "v1.37.2").symlink_to(outside)
    seen = labeled(monkeypatch)
    with pytest.raises(owned_service_directory.ForeignEntry):
        hosted_publication_owner.converge(claim, "labeled", manifest())
    assert not [entry for _reference, entry in seen if entry.startswith(str(outside))]


def test_a_foreign_entry_fails_the_module_with_its_closed_reason(monkeypatch, run_module):
    def converge(_claim, _state, given):
        assert given == manifest()
        raise owned_service_directory.ForeignEntry("planted")

    @contextmanager
    def locked(*_args, **_kwargs):
        yield

    monkeypatch.setattr(hosted_publication_owner.host_lock, "exclusive", locked)
    monkeypatch.setattr(hosted_publication_owner, "converge", converge)
    result = run_module(hosted_publication_owner, {"request": REQUEST, "creator": CREATOR, "kind": "mirror-files", "state": "absent"})
    assert result["failed"] and result["refused"] == "mirror-files-foreign"


@pytest.mark.parametrize("paths", (
    [], ["a/../b"], ["a//b"], ["/a/b"], ["a/b", "a/b"], ["a", "a/b"], ["f%d/x" % index for index in range(129)],
))
def test_a_manifest_outside_normal_form_or_its_bounds_refuses(paths):
    with pytest.raises(service_claims.Refused):
        owned_service_directory.manifest_tree(paths)


def test_a_mirror_change_without_its_manifest_refuses():
    claim = hosted_publication_owner.claim_for(REQUEST, CREATOR, "mirror-files")
    for state in ("labeled", "absent", "present"):
        with pytest.raises(service_claims.Refused):
            hosted_publication_owner.converge(claim, state)


def narrowed(paths):
    request = dict(REQUEST, files=[{"path": path} for path in paths])
    return hosted_publication_owner.manifest_for(request, "mirror-files")


def test_an_apply_that_drops_a_file_prunes_it_and_a_later_removal_still_completes(mirror, monkeypatch):
    """Review: an entry an earlier apply recorded and today's manifest drops is pruned, never left to block removal."""
    claim, _served, root = mirror
    labeled(monkeypatch)
    assert hosted_publication_owner.converge(claim, "labeled", manifest())["exists"]
    kept = [FILES[0]]
    assert hosted_publication_owner.converge(claim, "labeled", narrowed(kept))["exists"]
    assert (root / FILES[0]).exists() and not (root / "kubectl").exists()
    assert hosted_publication_owner.converge(claim, "absent", narrowed(kept)) == {"changed": True, "exists": False}
    assert not root.exists()


def test_a_removal_takes_back_every_file_a_recorded_manifest_named(mirror, monkeypatch):
    """A fill cut off before its label step left a file the request no longer names; the record keeps it owned."""
    claim, _served, root = mirror
    labeled(monkeypatch)
    assert hosted_publication_owner.converge(claim, "labeled", manifest())["exists"]
    assert hosted_publication_owner.converge(claim, "absent", narrowed([FILES[0]])) == {"changed": True, "exists": False}
    assert not root.exists()


def test_a_dropped_entry_holding_a_foreign_file_refuses_the_prune_and_keeps_it(mirror, monkeypatch):
    claim, _served, root = mirror
    labeled(monkeypatch)
    assert hosted_publication_owner.converge(claim, "labeled", manifest())["exists"]
    (root / "kubectl" / "v1.37.2" / "stray").write_bytes(b"foreign")
    with pytest.raises(owned_service_directory.ForeignEntry):
        hosted_publication_owner.converge(claim, "labeled", narrowed([FILES[0]]))
    assert (root / "kubectl" / "v1.37.2" / "stray").read_bytes() == b"foreign"


def test_a_hard_linked_manifest_file_is_never_labeled(mirror, tmp_path, monkeypatch):
    """Review: a second link could name a file outside the mirror; chcon would relabel it too."""
    claim, _served, root = mirror
    os.link(root / FILES[0], tmp_path / "elsewhere")
    seen = labeled(monkeypatch)
    with pytest.raises(owned_service_directory.ForeignEntry):
        hosted_publication_owner.converge(claim, "labeled", manifest())
    assert str(root / FILES[0]) not in [entry for _reference, entry in seen]
