"""Native service footprint claims across independent ownership IDs."""

from concurrent.futures import ThreadPoolExecutor
from dataclasses import replace
import os
import threading

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import infra_service, owned_service_directory, service_claims
from ansible_collections.bootwright.core.plugins.modules import infra_service_ownership


ORIGINAL = service_claims.Claim("ctx-" + "1" * 32, "op-" + "2" * 32, "alpha", "bootwright-alpha-dns-test",
                                "/var/lib/bootwright-hosted/alpha/services/dns/test", "192.0.2.15", (53,))
REPLACEMENT = replace(ORIGINAL, owner="ctx-" + "3" * 32, creator="op-" + "4" * 32)


@pytest.fixture
def journal(tmp_path):
    directory = os.open(tmp_path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        yield directory, str(tmp_path / "locks")
    finally:
        os.close(directory)


def absent():
    return True


def present():
    return False


def unexpected_probe():
    pytest.fail("a conflicting or already admitted claim reached the native absence probe")


def test_claim_survives_reopen_and_only_the_creator_can_release(journal):
    directory, locks = journal
    assert service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    assert not service_claims.acquire(directory, ORIGINAL, unexpected_probe, lock_root=locks)
    for other in (REPLACEMENT, replace(ORIGINAL, creator=REPLACEMENT.creator)):
        with pytest.raises(service_claims.Refused, match="another creator"):
            service_claims.acquire(directory, other, unexpected_probe, lock_root=locks)
        with pytest.raises(service_claims.Refused, match="another creator"):
            service_claims.release(directory, other, unexpected_probe, lock_root=locks)
    with pytest.raises(service_claims.Refused, match="remains present"):
        service_claims.release(directory, ORIGINAL, present, lock_root=locks)
    assert service_claims.release(directory, ORIGINAL, absent, lock_root=locks)
    assert not service_claims.release(directory, ORIGINAL, unexpected_probe, lock_root=locks)
    assert service_claims.acquire(directory, REPLACEMENT, absent, lock_root=locks)
    assert service_claims.read(directory) == [REPLACEMENT]


def test_idempotent_ledger_mutations_resync_a_visible_rename(monkeypatch, journal):
    directory, locks = journal
    sync = os.fsync
    seen = []
    interrupted = True

    def fail_once(descriptor):
        nonlocal interrupted
        if descriptor == directory:
            seen.append(descriptor)
            if interrupted:
                interrupted = False
                raise OSError("parent sync failed")
        sync(descriptor)

    monkeypatch.setattr(os, "fsync", fail_once)
    with pytest.raises(OSError, match="parent sync failed"):
        service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    assert not service_claims.acquire(directory, ORIGINAL, unexpected_probe, lock_root=locks)
    assert len(seen) == 2
    interrupted = True
    with pytest.raises(OSError, match="parent sync failed"):
        service_claims.release(directory, ORIGINAL, absent, lock_root=locks)
    assert not service_claims.release(directory, ORIGINAL, unexpected_probe, lock_root=locks)
    assert len(seen) == 4


def test_unclaimed_presence_or_unknown_does_not_authorize_a_claim(journal):
    directory, locks = journal
    with pytest.raises(service_claims.Refused, match="present without a matching claim"):
        service_claims.acquire(directory, ORIGINAL, present, lock_root=locks)

    def unanswered():
        raise OSError("unanswered")

    with pytest.raises(OSError, match="unanswered"):
        service_claims.acquire(directory, ORIGINAL, unanswered, lock_root=locks)
    assert service_claims.read(directory) == []


def test_independently_named_services_claim_the_same_socket_once(journal):
    directory, locks = journal
    other = replace(REPLACEMENT, context="beta", unit="bootwright-beta-dns-test", address="0.0.0.0",
                    root="/var/lib/bootwright-hosted/beta/services/dns/test")
    simultaneous = threading.Barrier(2)
    observed = []

    def worker(claim):
        def prove_absent():
            observed.append(claim)
            return True

        simultaneous.wait(timeout=5)
        try:
            return service_claims.acquire(directory, claim, prove_absent, lock_root=locks)
        except service_claims.Refused:
            return False

    with ThreadPoolExecutor(max_workers=2) as threads:
        assert sorted(threads.map(worker, (ORIGINAL, other))) == [False, True]
    assert service_claims.read(directory) == observed
    assert len(observed) == 1


def test_distinct_explicit_addresses_can_hold_the_same_port_and_bad_records_refuse(journal, tmp_path):
    directory, locks = journal
    other = replace(REPLACEMENT, context="beta", unit="bootwright-beta-dns-test", address="192.0.2.16",
                    root="/var/lib/bootwright-hosted/beta/services/dns/test")
    assert service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    assert service_claims.acquire(directory, other, absent, lock_root=locks)
    assert service_claims.read(directory) == [ORIGINAL, other]
    invalid = tmp_path / service_claims.FILE
    invalid.write_bytes(b'[{"owner":"unknown"}]\n')
    with pytest.raises(service_claims.Refused, match="invalid hosted-service claim ledger"):
        service_claims.release(directory, ORIGINAL, unexpected_probe, lock_root=locks)
    assert invalid.read_bytes() == b'[{"owner":"unknown"}]\n'


def test_native_footprint_checks_a_hidden_or_unanswered_unit_before_the_listener(monkeypatch):
    monkeypatch.setattr(infra_service.hosted_area, "prove", lambda *args: False)
    monkeypatch.setattr(infra_service, "has_path", lambda path: False)
    monkeypatch.setattr(infra_service, "quadlet_overrides", lambda claim: False)
    calls = []

    def sockets(path):
        calls.append(path)
        return [" sl  local_address rem_address   st"]

    def provider(load, active, podman_rc=1):
        def run(argv, **unused):
            if argv[0] == infra_service.SYSTEMCTL:
                return 0, "LoadState=%s\nActiveState=%s\n" % (load, active), ""
            assert argv == [infra_service.PODMAN, "container", "exists", ORIGINAL.unit]
            return podman_rc, "", ""

        return run

    assert not infra_service.footprint_absent(provider("loaded", "inactive"), ORIGINAL, ("tcp",), sockets)
    assert not infra_service.footprint_absent(provider("not-found", "failed"), ORIGINAL, ("tcp",), sockets)
    with pytest.raises(infra_service.Unanswered, match="systemctl show"):
        infra_service.footprint_absent(provider("not-found", ""), ORIGINAL, ("tcp",), sockets)
    with pytest.raises(infra_service.Unanswered, match="podman container exists"):
        infra_service.footprint_absent(provider("not-found", "inactive", podman_rc=127), ORIGINAL, ("tcp",), sockets)
    assert calls == []
    assert infra_service.footprint_absent(provider("not-found", "inactive"), ORIGINAL, ("tcp",), sockets)
    assert calls == ["/proc/1/net/tcp", "/proc/1/net/tcp6"]


def test_the_directory_mark_proves_its_inode_owner_creator_and_named_footprint(journal, tmp_path):
    directory, _locks = journal
    assert not service_claims.owns_root(directory, ORIGINAL)
    label = service_claims.ownership_label(ORIGINAL)
    assert label.startswith(ORIGINAL.owner + "." + ORIGINAL.creator + ".")
    mark = service_claims.root_mark(directory, ORIGINAL)
    marked = tmp_path / service_claims.ROOT_MARK
    marked.write_bytes(mark)
    marked.chmod(0o600)
    assert service_claims.owns_root(directory, ORIGINAL)
    assert not service_claims.owns_root(directory, REPLACEMENT)
    assert not service_claims.owns_root(directory, replace(ORIGINAL, ports=(123,)))
    copied = tmp_path / "copied"
    copied.mkdir()
    copied_mark = copied / service_claims.ROOT_MARK
    copied_mark.write_bytes(mark)
    copied_mark.chmod(0o600)
    other_descriptor = os.open(copied, os.O_RDONLY | os.O_DIRECTORY)
    try:
        assert not service_claims.owns_root(other_descriptor, ORIGINAL)
    finally:
        os.close(other_descriptor)


def test_a_quadlet_requires_its_one_exact_mark_in_the_container_section(monkeypatch, tmp_path):
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(tmp_path) + "/")
    unit = tmp_path / (ORIGINAL.unit + ".container")
    assert infra_service.quadlet_file_owner(ORIGINAL, os.geteuid()) is None
    mark = "Label=" + service_claims.UNIT_LABEL + "=" + service_claims.ownership_label(ORIGINAL) + "\n"
    for text in ("[Container]\n", "[Service]\n" + mark, "[Container]\n" + mark + mark):
        unit.write_text(text, encoding="utf-8")
        assert infra_service.quadlet_file_owner(ORIGINAL, os.geteuid()) is False
    unit.write_text("[Container]\n" + mark, encoding="utf-8")
    assert infra_service.quadlet_file_owner(ORIGINAL, os.geteuid()) is True
    assert infra_service.quadlet_file_owner(REPLACEMENT, os.geteuid()) is False


def test_active_container_and_socket_do_not_admit_foreign_service_marks(monkeypatch, journal):
    directory, locks = journal
    assert service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    monkeypatch.setattr(infra_service, "named_unit", lambda runner, unit: True)
    monkeypatch.setattr(infra_service, "container_owner", lambda runner, claim: True)
    monkeypatch.setattr(infra_service, "quadlet_file_owner", lambda claim, retiring=False: None if retiring else True)
    monkeypatch.setattr(infra_service, "quadlet_overrides", lambda claim: False)
    monkeypatch.setattr(infra_service, "content_root_owner", lambda claim: True)
    properties = {"SourcePath": infra_service.quadlet_path(ORIGINAL), "DropInPaths": "", "LoadState": "loaded", "FragmentPath": ""}
    monkeypatch.setattr(infra_service, "systemd_properties", lambda *args: properties)
    assert infra_service.prove_ownership(None, directory, ORIGINAL, ("tcp",), unexpected_probe) == (True, True)
    with pytest.raises(service_claims.Refused, match="another creator"):
        infra_service.prove_ownership(None, directory, REPLACEMENT, ("tcp",), unexpected_probe)
    properties["SourcePath"] = "/etc/containers/systemd/foreign.container"
    with pytest.raises(service_claims.Refused, match="different or overridden definition"):
        infra_service.prove_ownership(None, directory, ORIGINAL, ("tcp",), unexpected_probe)
    properties["SourcePath"] = infra_service.UNIT_DIRECTORY + ORIGINAL.unit + ".container"
    monkeypatch.setattr(infra_service, "content_root_owner", lambda claim: False)
    with pytest.raises(service_claims.Refused, match="unmarked or foreign resource"):
        infra_service.prove_ownership(None, directory, ORIGINAL, ("tcp",), unexpected_probe)


def test_claim_only_state_refuses_to_settle_and_a_later_owner_blocks_old_inverse(monkeypatch, journal):
    directory, locks = journal
    monkeypatch.setattr(infra_service, "footprint_absent", lambda *args: True)
    monkeypatch.setattr(infra_service, "content_root_owner", lambda claim: None)
    monkeypatch.setattr(infra_service, "quadlet_file_owner", lambda *args, **kwargs: None)
    monkeypatch.setattr(infra_service, "container_owner", lambda *args: None)
    monkeypatch.setattr(infra_service, "named_unit", lambda *args: False)
    monkeypatch.setattr(infra_service, "quadlet_overrides", lambda claim: False)
    monkeypatch.setattr(infra_service.host_sockets, "foreign_sockets", lambda *args: [])
    monkeypatch.setattr(infra_service, "stop_owned_unit", lambda *args: unexpected_probe())
    assert infra_service_ownership.apply_claim(None, directory, ORIGINAL, ("tcp",), "stopped") == {"changed": False}
    service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    assert infra_service.prove_ownership(None, directory, ORIGINAL, ("tcp",)) == (True, False)
    service_claims.release(directory, ORIGINAL, absent, lock_root=locks)
    service_claims.acquire(directory, REPLACEMENT, absent, lock_root=locks)
    with pytest.raises(service_claims.Refused, match="another creator"):
        infra_service_ownership.apply_claim(None, directory, ORIGINAL, ("tcp",), "stopped")
    with pytest.raises(service_claims.Refused, match="another creator"):
        infra_service_ownership.apply_claim(None, directory, ORIGINAL, ("tcp",), "removed-unit")


def test_quadlet_source_overrides_refuse_even_without_a_running_container(monkeypatch, tmp_path, journal):
    directory, locks = journal
    service_claims.acquire(directory, ORIGINAL, absent, lock_root=locks)
    unit_root = tmp_path / "admin"
    unit_root.mkdir()
    other_root = tmp_path / "vendor"
    other_root.mkdir()
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(unit_root) + "/")
    monkeypatch.setattr(infra_service, "QUADLET_SEARCH", (str(other_root),))
    monkeypatch.setattr(infra_service, "content_root_owner", lambda claim: True)
    monkeypatch.setattr(infra_service, "quadlet_file_owner", lambda claim, retiring=False: None if retiring else True)
    monkeypatch.setattr(infra_service, "container_owner", lambda *args: None)
    monkeypatch.setattr(infra_service, "named_unit", lambda *args: False)
    unit = unit_root / (ORIGINAL.unit + ".container")
    unit.write_text("[Container]\n", encoding="utf-8")
    assert not infra_service.quadlet_overrides(ORIGINAL)
    for root, name in ((unit_root, ORIGINAL.unit + ".container.d"), (other_root, "bootwright-.container.d"), (other_root, "container.d")):
        override = root / name
        override.mkdir()
        config = override / "01-override.conf"
        config.write_text("[Container]\nContainerName=other\n", encoding="utf-8")
        with pytest.raises(service_claims.Refused, match="Quadlet override"):
            infra_service.prove_ownership(None, directory, ORIGINAL, ("tcp",), unexpected_probe)
        config.unlink()


def test_retiring_quadlet_survives_an_interrupted_reload_and_reproves_the_original_unit(monkeypatch, tmp_path):
    monkeypatch.setattr(infra_service, "UNIT_DIRECTORY", str(tmp_path) + "/")
    monkeypatch.setattr(infra_service, "QUADLET_SEARCH", ())
    unit = tmp_path / (ORIGINAL.unit + ".container")
    retired = tmp_path / ("." + ORIGINAL.unit + ".retiring")
    mark = "Label=" + service_claims.UNIT_LABEL + "=" + service_claims.ownership_label(ORIGINAL) + "\n"
    unit.write_text("[Container]\n" + mark, encoding="utf-8")
    file_owner = infra_service.quadlet_file_owner
    monkeypatch.setattr(infra_service, "quadlet_file_owner", lambda claim, retiring=False: file_owner(claim, os.geteuid(), retiring=retiring))
    monkeypatch.setattr(infra_service, "container_identity", lambda *args: None)
    loaded = True
    failed = True
    interrupt = True
    calls = []

    def command(argv, **unused):
        nonlocal loaded, failed, interrupt
        calls.append(argv[1])
        if argv[1] == "daemon-reload":
            if interrupt:
                interrupt = False
                raise OSError("interrupted reload")
            loaded = False
        elif argv[1] == "reset-failed":
            failed = False
        elif argv[1] == "show":
            properties = {"ActiveState": "failed" if failed else "inactive", "LoadState": "loaded" if loaded else "not-found",
                          "SourcePath": str(unit) if loaded else "", "FragmentPath": "/run/systemd/generator/example.service" if loaded else "",
                          "DropInPaths": ""}
            return 0, "\n".join(key + "=" + properties[key] for key in (option.split("=", 1)[1] for option in argv[2:-1])), ""
        return 0, "", ""

    with pytest.raises(OSError, match="interrupted reload"):
        infra_service.remove_owned_unit(command, ORIGINAL)
    assert not unit.exists() and retired.is_file()
    assert infra_service.remove_owned_unit(command, ORIGINAL)
    assert not retired.exists() and not loaded and not failed
    assert calls.count("daemon-reload") == 2
    assert calls.count("reset-failed") == 1


def test_directory_publication_installs_the_mark_and_refuses_a_foreign_owner(journal):
    parent, _locks = journal
    assert owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    assert owned_service_directory.proved(parent, "test", ORIGINAL, os.geteuid())
    assert not owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    with pytest.raises(service_claims.Refused, match="no matching owner mark"):
        owned_service_directory.publish(parent, "test", REPLACEMENT, os.geteuid())


def test_exclusive_rename_preserves_a_directory_that_appears_after_proof(monkeypatch, journal, tmp_path):
    parent, _locks = journal
    rename = owned_service_directory.rename_exclusive

    def appeared(directory, stage, name):
        os.mkdir(name, 0o755, dir_fd=directory)
        rename(directory, stage, name)

    monkeypatch.setattr(owned_service_directory, "rename_exclusive", appeared)
    with pytest.raises(FileExistsError):
        owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    assert sorted(path.name for path in tmp_path.iterdir()) == ["test"]
    assert list((tmp_path / "test").iterdir()) == []


def test_a_staged_removal_reopens_its_marked_directory_after_interruption(monkeypatch, journal, tmp_path):
    parent, _locks = journal
    assert owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    outside = tmp_path / "outside"
    outside.write_text("held", encoding="utf-8")
    (tmp_path / "test" / "linked").symlink_to(outside)
    remove_entries = owned_service_directory.remove_entries

    def interrupted(directory, mount, *, keep):
        assert keep == service_claims.ROOT_MARK
        raise OSError("interrupted tree removal")

    monkeypatch.setattr(owned_service_directory, "remove_entries", interrupted)
    with pytest.raises(OSError, match="interrupted tree removal"):
        owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())
    stage, record = owned_service_directory.removal_names(ORIGINAL)
    assert (tmp_path / stage / "linked").is_symlink()
    assert (tmp_path / stage / service_claims.ROOT_MARK).is_file()
    assert (tmp_path / record).is_file()
    assert not (tmp_path / "test").exists()
    with pytest.raises(service_claims.Refused, match="being removed"):
        owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    monkeypatch.setattr(owned_service_directory, "remove_entries", remove_entries)
    assert owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())
    assert sorted(path.name for path in tmp_path.iterdir()) == ["outside"]
    assert outside.read_text(encoding="utf-8") == "held"
    assert not owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())


def test_an_unmarked_removal_stage_with_content_is_never_walked(monkeypatch, journal, tmp_path):
    parent, _locks = journal
    owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    sentinel = tmp_path / "test" / "kept"
    sentinel.write_text("held", encoding="utf-8")
    remove_entries = owned_service_directory.remove_entries

    def interrupted(directory, mount, *, keep):
        os.unlink(keep, dir_fd=directory)
        raise OSError("lost the mark")

    monkeypatch.setattr(owned_service_directory, "remove_entries", interrupted)
    with pytest.raises(OSError, match="lost the mark"):
        owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())
    monkeypatch.setattr(owned_service_directory, "remove_entries", remove_entries)
    with pytest.raises(service_claims.Refused, match="content without its owner mark"):
        owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())
    stage, _record = owned_service_directory.removal_names(ORIGINAL)
    assert (tmp_path / stage / "kept").read_text(encoding="utf-8") == "held"


def test_recursive_removal_leaves_a_nested_mount_untouched(monkeypatch, journal, tmp_path):
    parent, _locks = journal
    owned_service_directory.publish(parent, "test", ORIGINAL, os.geteuid())
    mounted = tmp_path / "test" / "mounted"
    mounted.mkdir()
    sentinel = mounted / "kept"
    sentinel.write_text("held", encoding="utf-8")
    mounted_inode = mounted.stat().st_ino
    monkeypatch.setattr(owned_service_directory, "mount_id", lambda descriptor: 2 if os.fstat(descriptor).st_ino == mounted_inode else 1)
    with pytest.raises(service_claims.Refused, match="mounted directory"):
        owned_service_directory.retire(parent, "test", ORIGINAL, os.geteuid())
    stage, _record = owned_service_directory.removal_names(ORIGINAL)
    assert (tmp_path / stage / "mounted" / "kept").read_text(encoding="utf-8") == "held"


def test_an_installer_work_directory_refuses_a_leftover_from_a_recreated_context(journal, tmp_path):
    parent, ignored = journal
    path = "/var/lib/bootwright-hosted/alpha/machines/test/install"
    ours = service_claims.PublicationClaim(ORIGINAL.owner, ORIGINAL.creator, "alpha", path, "test", "installer-work")
    recreated = replace(ours, owner=REPLACEMENT.owner, creator=REPLACEMENT.creator)
    assert owned_service_directory.publish(parent, "install", ours, os.geteuid())
    assert (tmp_path / "install").stat().st_mode & 0o777 == 0o700
    data = tmp_path / "install" / "image.iso"
    data.write_bytes(b"synthetic")
    assert owned_service_directory.proved(parent, "install", ours, os.geteuid())
    assert not owned_service_directory.proved(parent, "install", recreated, os.geteuid())
    with pytest.raises(service_claims.Refused):
        owned_service_directory.publish(parent, "install", recreated, os.geteuid())
    with pytest.raises(service_claims.Refused):
        owned_service_directory.retire(parent, "install", recreated, os.geteuid())
    assert data.read_bytes() == b"synthetic"
    assert owned_service_directory.retire(parent, "install", ours, os.geteuid())


def test_a_tree_claim_cannot_be_retargeted_to_a_machine_or_other_incarnation():
    path = "/var/lib/bootwright-hosted/alpha/services/artifact-server/artifacts/public/os/trees/test/" + ORIGINAL.owner
    original = service_claims.PublicationClaim(ORIGINAL.owner, ORIGINAL.creator, "alpha", path, "test", "package-tree")
    for change in (dict(owner=REPLACEMENT.owner), dict(context="other"), dict(subject="other"),
                   dict(kind="installer-public"), dict(root=path.replace("/trees/", "/machines/")),
                   dict(root=path + "/../" + REPLACEMENT.owner)):
        with pytest.raises(service_claims.Refused):
            replace(original, **change)
