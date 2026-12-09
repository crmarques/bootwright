"""Exercise the update boundaries with a fake solver, history and boot identity."""

from contextlib import nullcontext
import os
import sys
from types import SimpleNamespace

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_provided_update as update
from ansible_collections.bootwright.core.plugins.module_utils.managedos_update_worker import Refused

OWNER = "1" * 64
DIGEST = "2" * 64
STAMP = {"context": "lab", "ownership": "ctx-" + "1" * 32, "operation": "op-" + "a" * 32}
BLOCK = "os-update-machine-01"
BOOT = "11223344-5566-7788-99aa-bbccddeeff00"
SECOND_BOOT = "11223344-5566-7788-99aa-bbccddeeff11"


def ledger_of(root):
    return {"stamp": dict(STAMP), "block": BLOCK, "ledger_directory": str(root) + "-provided", "lock_root": str(root) + "-locks",
            "ledger_owner": os.getuid()}


def package(name, version, release="1.el9_8"):
    return SimpleNamespace(name=name, version=version, release=release, reponame="baseos")


def test_transaction_rejects_an_os_release_replacement_and_newer_tag():
    stable = package("redhat-release", "9.8")
    package_update = package("systemd", "1")
    exact = SimpleNamespace(install_set=[stable, package_update], remove_set=[stable])
    assert update.check_release_transaction(exact, "9.8", "9.8") == [stable, package_update]

    for changed, detail in (
        (SimpleNamespace(install_set=[package("redhat-release", "9.9")], remove_set=[stable]), "9.9@baseos"),
        (SimpleNamespace(install_set=[package_update], remove_set=[stable]), "removed@baseos"),
        (SimpleNamespace(install_set=[package("systemd", "1", "1.el9_9")], remove_set=[]), "9.9@baseos"),
        (SimpleNamespace(install_set=[package("systemd", "1", "1.el10_0")], remove_set=[]), "10.0@baseos"),
    ):
        with pytest.raises(Refused) as error:
            update.check_release_transaction(changed, "9.8", "9.8")
        assert error.value.reason == "update-release-drift"
        assert error.value.detail == detail


def test_a_move_from_an_earlier_minor_requires_the_release_identity_in_the_transaction():
    previous = package("redhat-release", "9.6", "1.el9")
    target = package("redhat-release", "9.8", "1.el9")
    systemd = package("systemd", "1")
    moving = SimpleNamespace(install_set=[target, systemd], remove_set=[previous])
    assert update.check_release_transaction(moving, "9.8", "9.6") == [target, systemd]

    for stuck in (
        SimpleNamespace(install_set=[package("systemd", "1", "1.el9_6")], remove_set=[]),
        SimpleNamespace(install_set=[], remove_set=[]),
    ):
        with pytest.raises(Refused) as error:
            update.check_release_transaction(stuck, "9.8", "9.6")
        assert error.value.reason == "update-release-unavailable"
        assert error.value.detail == "9.6"
    with pytest.raises(Refused) as error:
        update.check_release_transaction(SimpleNamespace(install_set=[package("redhat-release", "9.9")], remove_set=[previous]), "9.8", "9.6")
    assert error.value.reason == "update-release-drift"


def test_failed_or_incomplete_history_never_proves_a_transaction():
    event = SimpleNamespace(is_package=lambda: True, action="upgrade")
    entry = SimpleNamespace(comment=update.COMMENT + OWNER, return_code=1, tid=20, packages=lambda: [event])
    native = SimpleNamespace(
        Base=lambda: nullcontext(SimpleNamespace(
            conf=SimpleNamespace(read=lambda: None),
            history=SimpleNamespace(old=lambda: [entry]),
        )),
        transaction=SimpleNamespace(FORWARD_ACTIONS={"upgrade"}),
    )
    with pytest.raises(Refused) as error:
        update.history(OWNER, native)
    assert error.value.cause == "history"
    assert update.history("0" * 64, native) == (0, 0)
    entry.return_code = 0
    assert update.history(OWNER, native) == (20, 1)


class Receipt:
    digest = DIGEST

    def __init__(self):
        self.writes = []

    def write(self, value):
        self.writes.append(value)


def test_major_only_source_refuses_the_pin_before_writing_or_resolving_packages(monkeypatch):
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: "9.6")
    monkeypatch.setattr(update, "boot_id", lambda: BOOT)
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: (0, 0))
    monkeypatch.setattr(update, "upgrade", lambda *args: pytest.fail("DNF resolved without a pin"))
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: pytest.fail("changed a major-only subscription"))

    def capture(argv, timeout):
        assert argv == ["/usr/bin/python3", "-I", "-c", update.RHSM_RELEASE, "--list"] and timeout > 0
        return 0, b"Available Releases\n9\n"

    monkeypatch.setattr(update.rhsm, "bounded_capture", capture)
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "toRelease", pin=True, dnf=lambda: None)
    with pytest.raises(Refused) as error:
        machine.apply(None)
    assert error.value.reason == "update-pin-unavailable"
    assert "pin" not in receipt.writes[-1]


def test_lost_pin_write_finishes_local_convergence_before_updating_once(monkeypatch):
    current = {"pin": "", "local": "9.6", "boot": BOOT, "installed": "9.6", "history": (0, 0)}
    setters = []
    applied = []

    def capture(argv, timeout):
        assert argv[:-1] == ["/usr/bin/python3", "-I", "-c", update.RHSM_RELEASE] and timeout > 0
        if argv[-1] == "--list":
            return 0, b"Available Releases\n9\n9.8\n9.9\n"
        assert argv[-1] == "--show"
        return 0, f"Release: {current['pin']}\n".encode() if current["pin"] else b"Release not set\n"

    def lose_reply(argv, timeout):
        assert argv == ["/usr/bin/python3", "-I", "-c", update.RHSM_RELEASE, "--set=9.8"] and timeout > 0
        setters.append(argv[-1])
        current["pin"] = "9.8"
        if len(setters) == 1:
            return None
        current["local"] = "9.8"
        return 0

    def upgrade(owner, release, installed, dnf, repositories, pin):
        assert (owner, release, installed, repositories, pin) == (OWNER, "9.8", "9.6", (), True)
        assert receipt.writes[-1]["pin"] == release and current["pin"] == current["local"] == release
        applied.append(release)
        current.update(installed=release, history=(31, 3))
        return True

    monkeypatch.setattr(update.rhsm, "bounded_capture", capture)
    monkeypatch.setattr(update.rhsm, "bounded_run", lose_reply)
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: current["installed"])
    monkeypatch.setattr(update, "boot_id", lambda: current["boot"])
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: current["history"])
    monkeypatch.setattr(update, "upgrade", upgrade)
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "toRelease", pin=True, dnf=lambda: None)
    with pytest.raises(Refused) as error:
        machine.apply(None)
    assert error.value.cause == "timeout" and applied == []
    pending = receipt.writes[-1]
    assert pending["pin"] == "setting" and "pinnedRelease" not in machine.observe(pending)
    assert machine.apply(pending)["state"] == "upgraded"
    record = receipt.writes[-1]
    current["boot"] = SECOND_BOOT
    assert machine.finish(record, True)["pinnedRelease"] == "9.8"
    current["pin"] = "9.9"
    with pytest.raises(Refused) as error:
        machine.observe(receipt.writes[-1])
    assert error.value.reason == "update-pin-unproved" and setters == ["--set=9.8"] * 2 and applied == ["9.8"]


def test_pin_setter_success_must_be_read_back(monkeypatch):
    responses = iter(((0, b"9.8\n"), (0, b"Release not set\n"), (0, b"Release: 9.6\n")))
    monkeypatch.setattr(update.rhsm, "bounded_capture", lambda *args: next(responses))
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: 0)
    with pytest.raises(Refused) as error:
        update.converge_pin("9.8", lambda: None)
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "read-back")


def test_an_already_set_pin_does_not_run_the_setter(monkeypatch):
    responses = iter(((0, b"9.8\n"), (0, b"Release: 9.8\n")))
    monkeypatch.setattr(update.rhsm, "bounded_capture", lambda *args: next(responses))
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: pytest.fail("changed a matching lock"))
    update.converge_pin("9.8", lambda: pytest.fail("marked a setter that did not run"))


def test_updated_receipt_waits_for_reboot_and_recovers_without_running_again(monkeypatch):
    current = {"boot": BOOT, "history": (0, 0), "fips": "1"}
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    monkeypatch.setattr(update, "boot_id", lambda: current["boot"])
    monkeypatch.setattr(update, "fips_mode", lambda: current["fips"])
    monkeypatch.setattr(update, "history", lambda owner, dnf: current["history"])
    calls = []

    def upgrade(owner, release, installed, dnf, repositories, pin):
        assert repositories == () and pin is False
        calls.append((owner, release))
        current["history"] = (31, 3)
        return True

    monkeypatch.setattr(update, "upgrade", upgrade)
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "withinRelease", dnf=lambda: None)
    assert machine.apply(None) == {"changed": True, "state": "upgraded", "packages": 3, "transaction": 31, "rebooted": False}
    assert receipt.writes[-1]["boot"] == BOOT
    assert machine.observe(receipt.writes[-1])["state"] == "upgraded"

    # The network or controller can stop after the host restarts.
    current["boot"] = SECOND_BOOT
    assert machine.apply(receipt.writes[-1])["rebooted"]
    assert machine.observe(receipt.writes[-1])["state"] == "complete"
    assert machine.apply(receipt.writes[-1])["changed"] is False
    assert calls == [(OWNER, "9.8")]

    current["fips"] = "0"
    with pytest.raises(Refused) as error:
        machine.observe(receipt.writes[-1])
    assert error.value.reason == "update-reboot"


def test_pending_transaction_recovers_from_successful_history(monkeypatch):
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    monkeypatch.setattr(update, "boot_id", lambda: BOOT)
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: (31, 3))
    monkeypatch.setattr(update, "upgrade", lambda *args: pytest.fail("re-executed a completed DNF transaction"))
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "withinRelease", dnf=lambda: None)
    pending = {"request": DIGEST, "boot": BOOT, "fips": "0", "state": "pending", "transaction": 0, "packages": 0}
    assert machine.apply(pending)["state"] == "upgraded"
    assert receipt.writes[-1]["transaction"] == 31


def test_no_package_change_completes_without_reboot(monkeypatch):
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    monkeypatch.setattr(update, "boot_id", lambda: BOOT)
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: (0, 0))
    monkeypatch.setattr(update, "upgrade", lambda *args: False)
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "withinRelease", dnf=lambda: None)
    assert machine.apply(None)["state"] == "complete"
    assert machine.observe(receipt.writes[-1])["rebooted"] is False


def test_os_release_checks_distribution_as_well_as_minor(tmp_path):
    os_release = tmp_path / "os-release"
    os_release.write_text('ID="rhel"\nVERSION_ID="9.8"\n')
    update.prove_release("9.8", path=os_release)
    with pytest.raises(Refused):
        update.prove_release("9.9", path=os_release)
    os_release.write_text('ID="centos"\nVERSION_ID="9.8"\n')
    with pytest.raises(Refused):
        update.prove_release("9.8", path=os_release)


@pytest.mark.parametrize(("found", "admitted"), [
    ("9.6", True), ("9.0", True), ("9.8", True), ("9.9", False), ("8.10", False), ("10.0", False), ("9", False),
])
def test_only_a_move_admits_an_earlier_minor_of_the_same_major(tmp_path, found, admitted):
    os_release = tmp_path / "os-release"
    os_release.write_text('ID="rhel"\nVERSION_ID="%s"\n' % found)
    if admitted:
        assert update.prove_release("9.8", path=os_release, earlier=True) == found
    else:
        with pytest.raises(Refused) as error:
            update.prove_release("9.8", path=os_release, earlier=True)
        assert error.value.reason == "update-release-mismatch"
    if found != "9.8":
        with pytest.raises(Refused) as error:
            update.prove_release("9.8", path=os_release)
        assert error.value.detail == found


def test_a_move_upgrades_from_the_found_minor_and_proves_the_release_after(monkeypatch):
    current = {"release": "9.6", "boot": BOOT, "history": (0, 0)}

    def prove(release, earlier=False):
        if current["release"] != release and not (earlier and update.earlier_minor(current["release"], release)):
            raise Refused("update-release-mismatch", detail=current["release"])
        return current["release"]

    def upgrade(owner, release, installed, dnf, repositories, pin):
        assert (release, installed) == ("9.8", "9.6")
        assert repositories == ("snapshot-baseos",) and pin is False
        current.update(release="9.8", history=(40, 120))
        return True

    monkeypatch.setattr(update, "prove_release", prove)
    monkeypatch.setattr(update, "boot_id", lambda: current["boot"])
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: current["history"])
    monkeypatch.setattr(update, "upgrade", upgrade)

    within = update.Update(Receipt(), OWNER, "9.8", "withinRelease", dnf=lambda: None)
    with pytest.raises(Refused) as error:
        within.apply(None)
    assert error.value.detail == "9.6"
    assert within.receipt.writes == []

    receipt = Receipt()
    moving = update.Update(receipt, OWNER, "9.8", "toRelease", ("snapshot-baseos",), dnf=lambda: None)
    pending = {"request": DIGEST, "boot": BOOT, "fips": "0", "state": "pending", "transaction": 0, "packages": 0}
    assert moving.observe(pending)["state"] == "pending"
    assert moving.apply(None)["state"] == "upgraded"
    current["boot"] = SECOND_BOOT
    assert moving.apply(receipt.writes[-1])["rebooted"]

    # A completed receipt is proved against the release alone.
    current["release"] = "9.6"
    with pytest.raises(Refused) as error:
        moving.observe(receipt.writes[-1])
    assert error.value.reason == "update-release-mismatch"


class Substitutions(dict):
    def update_from_etc(self, installroot, varsdir):
        assert installroot == "/"
        assert varsdir == ["/etc/dnf/vars"]
        self["releasever"] = "9"


class Repository:
    def __init__(self, enabled):
        self.enabled = enabled

    def enable(self):
        self.enabled = True

    def disable(self):
        self.enabled = False


class Repositories(dict):
    def iter_enabled(self):
        return (repo for repo in self.values() if repo.enabled)


def test_repositories_keep_the_hosts_own_release_substitution():
    # A Satellite content view can serve RHEL only at the major path, rhel9/9/;
    # a minor substitution would ask it for rhel9/9.8/ and fail on metadata.
    events = []
    pinned = Repository(enabled=False)
    rolling = Repository(enabled=True)
    repositories = Repositories({"snapshot-baseos": pinned, "rolling-baseos": rolling})
    substitutions = Substitutions()
    conf = SimpleNamespace(read=lambda: events.append("conf"), installroot="/", varsdir=["/etc/dnf/vars"],
                           substitutions=substitutions)

    def read_repos():
        assert substitutions == {"releasever": "9"}
        events.append("read-repos")

    base = SimpleNamespace(
        conf=conf, repos=repositories,
        init_plugins=lambda: events.append("init-plugins"), pre_configure_plugins=lambda: events.append("pre-configure"),
        read_all_repos=read_repos, configure_plugins=lambda: events.append("plugins"),
    )
    update.configure(base, OWNER)

    assert events == ["conf", "init-plugins", "pre-configure", "read-repos", "plugins"]
    assert conf.comment == update.COMMENT + OWNER
    assert conf.history_record is True
    assert rolling.metadata_expire == 0
    assert rolling.skip_if_unavailable is False
    assert list(repositories.iter_enabled()) == [rolling]

    with pytest.raises(Refused) as error:
        update.configure(base, OWNER, ("snapshot-baseos", "snapshot-appstream"))
    assert (error.value.reason, error.value.detail) == ("update-repository-missing", "snapshot-appstream")
    assert list(repositories.iter_enabled()) == [rolling]

    update.configure(base, OWNER, ("snapshot-baseos",))
    assert list(repositories.iter_enabled()) == [pinned]
    assert pinned.metadata_expire == 0
    assert pinned.skip_if_unavailable is False


def test_only_the_inspected_solver_transaction_can_commit(monkeypatch):
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    monkeypatch.setattr(update, "configure", lambda *args: None)
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    steps = []
    transaction = SimpleNamespace(install_set=[], remove_set=[])

    def download(packages):
        assert packages == transaction.install_set
        steps.append("download")

    base = SimpleNamespace(
        transaction=transaction, fill_sack=lambda **kwargs: steps.append("input"),
        upgrade_all=lambda: steps.append("upgrade"), resolve=lambda: steps.append("resolve"),
        download_packages=download, do_transaction=lambda progress: steps.append("commit"),
    )

    def signatures(selected, packages):
        assert selected is base
        assert packages == transaction.install_set
        steps.append("signatures")

    monkeypatch.setattr(update, "check_signatures", signatures)
    dnf = SimpleNamespace(Base=lambda: nullcontext(base))

    transaction.install_set = [package("redhat-release", "9.9")]
    with pytest.raises(Refused):
        update.upgrade(OWNER, "9.8", "9.8", dnf)
    assert steps == ["input", "upgrade", "resolve"]

    steps.clear()
    transaction.install_set = [package("systemd", "1")]
    with pytest.raises(Refused) as error:
        update.upgrade(OWNER, "9.8", "9.8", dnf, ("snapshot-baseos",))
    assert (error.value.reason, error.value.detail) == ("update-repository-drift", "baseos")
    assert steps == ["input", "upgrade", "resolve"]

    steps.clear()
    assert update.upgrade(OWNER, "9.8", "9.8", dnf, ("baseos",))
    assert steps == ["input", "upgrade", "resolve", "download", "signatures", "commit"]

    def drift(release):
        raise Refused("update-pin-unproved", "read-back")

    monkeypatch.setattr(update, "prove_pin", drift)
    steps.clear()
    with pytest.raises(Refused) as error:
        update.upgrade(OWNER, "9.8", "9.8", dnf, ("baseos",), pin=True)
    assert error.value.reason == "update-pin-unproved"
    assert steps == ["input", "upgrade", "resolve", "download", "signatures"]


def test_a_metadata_failure_names_the_first_unreadable_repository(monkeypatch):
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    monkeypatch.setattr(update, "configure", lambda *args: None)

    class Error(Exception):
        pass

    def repo(name, readable):
        def load():
            if not readable:
                raise Error(name)
        return SimpleNamespace(id=name, load=load)

    def fill_sack(**kwargs):
        raise Error("metadata")

    enabled = [repo("rhel-9-for-x86_64-baseos-rpms", True), repo("rhel-9-for-x86_64-appstream-rpms", False),
               repo("custom/elk", False)]
    base = SimpleNamespace(fill_sack=fill_sack, repos=SimpleNamespace(iter_enabled=lambda: enabled))
    dnf = SimpleNamespace(Base=lambda: nullcontext(base), exceptions=SimpleNamespace(Error=Error))
    for repositories, detail in (
        (enabled, "metadata@rhel-9-for-x86_64-appstream-rpms"),
        (enabled[2:], "metadata@unknown"),
        (enabled[:1], "metadata"),
    ):
        base.repos = SimpleNamespace(iter_enabled=lambda repositories=repositories: repositories)
        with pytest.raises(Refused) as error:
            update.upgrade(OWNER, "9.8", "9.8", dnf)
        assert (error.value.reason, error.value.cause, error.value.detail) == ("update-unavailable", "metadata", detail)


class RootView:
    """Map only the worker's view of this test directory to root ownership."""

    def __getattr__(self, name):
        return getattr(os, name)

    def fstat(self, descriptor):
        real = os.fstat(descriptor)
        return SimpleNamespace(st_uid=0, st_mode=real.st_mode, st_nlink=real.st_nlink)

    def geteuid(self):
        return 0


def test_receipt_namespace_is_read_only_until_apply_and_locked_across_owners(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    root = tmp_path / "bootwright"
    assert update.execute("observe", OWNER, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))["state"] == "absent"
    assert not root.exists()

    pending = {"request": DIGEST, "boot": BOOT, "fips": "0", "state": "pending", "transaction": 0, "packages": 0}
    other = "0" * 64
    with update.directory(root, True) as descriptor:
        receipt = update.Receipt(descriptor, OWNER, DIGEST)
        assert receipt.read() is None
        receipt.write(pending)
        assert receipt.read() == pending
        with pytest.raises(Refused) as error:
            update.execute("observe", other, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))
        assert error.value.cause == "busy"

    assert update.execute("observe", other, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))["state"] == "absent"
    owned_file, = (root / update.DIRECTORY).iterdir()
    assert owned_file.name == OWNER + ".json"
    assert owned_file.stat().st_mode & 0o777 == 0o600


def test_foreign_receipts_are_never_replaced(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    root = tmp_path / "bootwright"
    with update.directory(root, True):
        pass
    owned_file = root / update.DIRECTORY / (OWNER + ".json")
    outside = tmp_path / "outside"
    outside.write_bytes(b"another effect")
    owned_file.symlink_to(outside)
    with pytest.raises(Refused) as error:
        update.execute("apply", OWNER, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))
    assert error.value.reason == "update-foreign"
    assert outside.read_bytes() == b"another effect"

    owned_file.unlink()
    owned_file.write_bytes(b"not a receipt")
    for mode in (0o644, 0o600):
        owned_file.chmod(mode)
        with pytest.raises(Refused) as error:
            update.execute("apply", OWNER, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))
        assert error.value.reason == "update-foreign"
        assert owned_file.read_bytes() == b"not a receipt"

    owned_file.unlink()
    (root / update.DIRECTORY).chmod(0o744)
    with pytest.raises(Refused) as error:
        update.execute("observe", OWNER, DIGEST, "9.8", "withinRelease", root=root, **ledger_of(root))
    assert error.value.reason == "update-foreign"


TREE = {"certificateRef": "artifacts-tls", "media": "rhel-9.8-x86_64-dvd.iso", "profile": "rhel-9-8-dvd",
        "publicationPath": "/var/lib/bootwright-hosted/c/services/artifact-server/a/public/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree",
        "url": "https://192.0.2.1:8443/os/trees/rhel-9-8-dvd/ctx-cccccccccccccccccccccccccccccccc/tree"}
LIST = "3" * 64
CA = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"


class Tree:
    """The published DNF policy as the host would prove it."""

    def __init__(self):
        self.published = None
        self.prepared = 0

    def prepare(self, dnf, hawkey):
        self.prepared += 1
        self.published = LIST
        return LIST

    def prove(self, dnf, digest):
        if self.published != digest:
            raise Refused("update-package-policy", "read-back")


def test_a_package_tree_pin_publishes_its_policy_before_the_transaction_and_reproves_it(monkeypatch):
    current = {"boot": BOOT, "history": (0, 0), "installed": "9.6"}
    tree = Tree()

    def upgrade(owner, release, installed, dnf, repositories, pin, pinned):
        assert pinned == (tree, LIST) and pin is False and installed == "9.6"
        assert receipt.writes[-1]["pin"] == "9.8" and receipt.writes[-1]["index"] == LIST
        current.update(history=(31, 3), installed="9.8")
        return True

    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: current["installed"])
    monkeypatch.setattr(update, "boot_id", lambda: current["boot"])
    monkeypatch.setattr(update, "fips_mode", lambda: "0")
    monkeypatch.setattr(update, "history", lambda owner, dnf: current["history"])
    monkeypatch.setattr(update, "upgrade", upgrade)
    receipt = Receipt()
    machine = update.Update(receipt, OWNER, "9.8", "toRelease", dnf=lambda: None, tree=tree, hawkey=lambda: None)
    assert machine.apply(None)["state"] == "upgraded" and tree.prepared == 1
    record = receipt.writes[-1]
    assert update.valid_receipt(record, DIGEST)
    current["boot"] = SECOND_BOOT
    assert machine.finish(record, True)["pinnedRelease"] == "9.8"
    assert machine.observe(receipt.writes[-1])["pinnedRelease"] == "9.8"
    tree.published = "4" * 64
    with pytest.raises(Refused) as error:
        machine.observe(receipt.writes[-1])
    assert (error.value.reason, error.value.cause) == ("update-package-policy", "read-back")
    pending = dict(receipt.writes[0], pin="9.8", index=LIST)
    assert "pinnedRelease" not in machine.observe(pending)
    for broken in (dict(record, index="x"), dict(record, pin="setting", state="pending", transaction=0, packages=0),
                   {key: value for key, value in record.items() if key != "pin"}):
        assert not update.valid_receipt(broken, DIGEST)


def test_a_package_tree_solve_runs_under_its_loaded_plugin_with_the_dvd_as_a_selected_source(monkeypatch):
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    monkeypatch.setattr(update, "configure", lambda *args: None)
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    monkeypatch.setattr(update, "check_signatures", lambda *args: None)
    steps = []
    fix = SimpleNamespace(name="kernel", version="5.14.0", release="611.5.1.el9_8", reponame="bootwright-tree-baseos")
    base = SimpleNamespace(conf=SimpleNamespace(), transaction=SimpleNamespace(install_set=[fix], remove_set=[]),
                           fill_sack=lambda **kwargs: None, upgrade_all=lambda: None, resolve=lambda: None,
                           download_packages=lambda packages: None, do_transaction=lambda progress: steps.append("commit"))
    tree = SimpleNamespace(prove_loaded=lambda solver, digest: steps.append(("loaded", solver is base, digest)),
                           prove=lambda dnf, digest: steps.append(("proved", digest)))
    dnf = SimpleNamespace(Base=lambda: nullcontext(base))
    assert update.upgrade(OWNER, "9.8", "9.8", dnf, ("snapshot-baseos",), False, (tree, LIST))
    assert steps == [("loaded", True, LIST), ("proved", LIST), "commit"] and base.conf.best is True


def test_unreadable_dvd_metadata_or_an_unloadable_policy_refuses_before_solving(monkeypatch):
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    monkeypatch.setattr(update, "configure", lambda *args: None)

    class Error(Exception):
        pass

    class RepoError(Error):
        pass

    def broken(repository):
        def load():
            raise Error(repository)
        return SimpleNamespace(id=repository, load=load)

    for error, reason, detail in ((RepoError, "update-package-index", "metadata@bootwright-tree-appstream"),
                                  (Error, "update-package-policy", "")):
        def fill_sack(error=error, **kwargs):
            raise error("sack")

        base = SimpleNamespace(conf=SimpleNamespace(), fill_sack=fill_sack,
                               repos=SimpleNamespace(iter_enabled=lambda: [broken("bootwright-tree-appstream")]))
        dnf = SimpleNamespace(Base=lambda base=base: nullcontext(base), exceptions=SimpleNamespace(Error=Error, RepoError=RepoError))
        with pytest.raises(Refused) as refused:
            update.upgrade(OWNER, "9.8", "9.8", dnf, (), False, (Tree(), LIST))
        assert (refused.value.reason, refused.value.detail) == (reason, detail)


def test_the_dvd_certificate_is_lent_to_apply_alone_and_removed_after(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    root = tmp_path / "bootwright"
    pin = {"packageTree": TREE}
    for operation, ca, frozen in (("apply", None, pin), ("observe", CA, pin), ("apply", CA, None),
                                  ("apply", CA, {"subscriptionManager": {}}), ("apply", CA, {"packageTree": dict(TREE, url="http://h/os/x/tree")})):
        with pytest.raises(Refused) as error:
            update.execute(operation, OWNER, DIGEST, "9.8", "toRelease", pin=frozen, root=root, **ledger_of(root), tree_ca=ca)
        assert (error.value.reason, error.value.cause) == ("update-failed", "authority")
    seen = []

    def run(machine, operation, current):
        path = machine.tree.certificate
        seen.append((path, os.stat(path).st_mode & 0o777, open(path).read()))
        return {"state": "absent"}

    monkeypatch.setattr(update, "run", run)
    update.execute("apply", OWNER, DIGEST, "9.8", "toRelease", pin=pin, root=root, **ledger_of(root), tree_ca=CA)
    assert seen == [(str(root / update.DIRECTORY / (OWNER + ".tree-ca.pem")), 0o600, CA)]
    assert sorted(path.name for path in (root / update.DIRECTORY).iterdir()) == []
    with pytest.raises(Refused) as error:
        update.execute("apply", OWNER, DIGEST, "9.8", "toRelease", pin=pin, root=root, **ledger_of(root), tree_ca="not a certificate")
    assert (error.value.reason, error.value.cause) == ("update-package-index", "certificate")


MAJOR = "9"
PENDING = {"request": DIGEST, "boot": BOOT, "fips": "0", "state": "pending", "transaction": 0, "packages": 0}


class Query(list):
    def filter(self, name):
        return Query(item for item in self if item.name == name)


def offered(*versions):
    return [package("redhat-release", version, "1.el9") for version in versions]


def latest_base(sack, install, steps):
    """A solver whose sack holds the packages, whose transaction installs `install`, and which logs what ran."""
    transaction = SimpleNamespace(install_set=install, remove_set=[])
    return SimpleNamespace(
        conf=SimpleNamespace(), transaction=transaction, sack=SimpleNamespace(query=lambda: Query(sack)),
        fill_sack=lambda **kwargs: steps.append("sack"), upgrade_all=lambda: steps.append("upgrade"),
        resolve=lambda: steps.append("resolve"), download_packages=lambda packages: steps.append("download"),
        do_transaction=lambda progress: steps.append("commit"))


def solve(monkeypatch, base, installed, steps, recorded=None):
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    monkeypatch.setattr(update, "configure", lambda *args: None)
    monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
    monkeypatch.setattr(update, "check_signatures", lambda *args: steps.append("signatures"))
    goal = update.Latest(MAJOR, recorded, lambda target: steps.append(("record", target)))
    dnf = SimpleNamespace(Base=lambda: nullcontext(base))
    return goal, lambda: update.upgrade(OWNER, MAJOR, installed, dnf, latest=goal)


def test_an_update_to_the_latest_moves_an_earlier_minor_to_the_newest_offered(monkeypatch):
    steps = []
    sack = offered("9.6", "9.8", "9.10", "9.9", "10.0", "8.10")
    base = latest_base(sack, offered("9.10") + [package("systemd", "1")], steps)
    goal, run = solve(monkeypatch, base, "9.6", steps)
    assert run() is True
    assert goal.target == "9.10"
    assert steps == ["sack", "upgrade", "resolve", "download", "signatures", ("record", "9.10"), "commit"]


def test_an_update_to_the_latest_stays_when_nothing_newer_is_offered(monkeypatch):
    steps = []
    base = latest_base(offered("9.8", "9.7", "10.0"), [package("systemd", "1")], steps)
    goal, run = solve(monkeypatch, base, "9.8", steps)
    assert run() is True and goal.target == "9.8"
    assert ("record", "9.8") in steps

    steps.clear()
    base = latest_base(offered("9.8"), [], steps)
    goal, run = solve(monkeypatch, base, "9.8", steps)
    assert run() is False and goal.target == "9.8"
    assert steps == ["sack", "upgrade", "resolve"]


def test_an_update_to_the_latest_never_targets_below_the_installed_minor(monkeypatch):
    steps = []
    base = latest_base(offered("9.8", "9.6"), [], steps)
    goal, run = solve(monkeypatch, base, "9.9", steps)
    assert run() is False and goal.target == "9.9"


def test_an_update_to_the_latest_refuses_a_transaction_that_moves_the_release_elsewhere(monkeypatch):
    steps = []
    base = latest_base(offered("9.6", "9.8", "9.9"), offered("9.8"), steps)
    goal, run = solve(monkeypatch, base, "9.6", steps)
    with pytest.raises(Refused) as error:
        run()
    assert (error.value.reason, error.value.detail) == ("update-release-drift", "9.8@baseos")
    assert "commit" not in steps and ("record", "9.9") not in steps

    steps.clear()
    base = latest_base(offered("9.6", "9.9"), [package("systemd", "1", "1.el9_9")], steps)
    goal, run = solve(monkeypatch, base, "9.6", steps)
    with pytest.raises(Refused) as error:
        run()
    assert (error.value.reason, error.value.cause) == ("update-failed", "resolution")
    assert "commit" not in steps

    steps.clear()
    base = latest_base(offered("9.6", "9.9"), [package("systemd", "1", "1.el9_10")], steps)
    goal, run = solve(monkeypatch, base, "9.9", steps)
    with pytest.raises(Refused) as error:
        run()
    assert (error.value.reason, error.value.detail) == ("update-release-drift", "9.10@baseos")


def test_an_update_to_the_latest_resumes_the_recorded_target_instead_of_deriving_another(monkeypatch):
    steps = []
    base = latest_base(offered("9.6", "9.9", "9.10"), offered("9.9"), steps)
    goal, run = solve(monkeypatch, base, "9.6", steps, recorded="9.9")
    assert run() is True and goal.target == "9.9"
    assert steps[-2:] == [("record", "9.9"), "commit"]


def test_an_update_to_the_latest_proves_the_pin_cleared_before_its_transaction(monkeypatch):
    steps = []
    base = latest_base(offered("9.6", "9.9"), offered("9.9"), steps)
    goal, run = solve(monkeypatch, base, "9.6", steps)
    monkeypatch.setattr(update, "prove_pin", lambda release: pytest.fail("proved a minor lock under toLatest"))
    monkeypatch.setattr(update, "prove_unset", lambda: steps.append("unset"))
    monkeypatch.setitem(sys.modules, "dnf.callback", SimpleNamespace(TransactionProgress=object))
    dnf = SimpleNamespace(Base=lambda: nullcontext(base))
    assert update.upgrade(OWNER, MAJOR, "9.6", dnf, pin=True, latest=goal)
    assert steps.index("unset") < steps.index(("record", "9.9")) < steps.index("commit")


class Host:
    """The state a toLatest update reads and changes: os-release, the lock, the boot and the DNF history."""

    def __init__(self, release="9.6", lock="", target="9.9"):
        self.release = release
        self.lock = lock
        self.target = target
        self.boot = BOOT
        self.history = (0, 0)
        self.upgraded = []
        self.unsets = 0

    def prove_major(self, major, target=None, path=None):
        if not update.shared.of_major(self.release, major) or target is not None and not update.shared.reaches(self.release, major, target):
            raise Refused("update-release-mismatch", detail=self.release)
        return self.release

    def capture(self, argv, timeout):
        assert argv[:-1] == ["/usr/bin/python3", "-I", "-c", update.RHSM_RELEASE] and argv[-1] == "--show"
        return 0, f"Release: {self.lock}\n".encode() if self.lock else b"Release not set\n"

    def run(self, argv, timeout):
        assert argv == ["/usr/bin/python3", "-I", "-c", update.RHSM_RELEASE, "--unset"]
        self.unsets += 1
        self.lock = ""
        return 0

    def upgrade(self, owner, release, installed, dnf, repositories, pin, latest=None):
        assert (release, installed, repositories) == (MAJOR, self.release, ())
        latest.target = latest.target or self.target
        latest.keep(latest.target)
        self.upgraded.append((latest.target, pin))
        self.release = latest.target
        self.history = (31, 3)
        return True

    def install(self, monkeypatch):
        monkeypatch.setattr(update, "prove_major", self.prove_major)
        monkeypatch.setattr(update, "boot_id", lambda: self.boot)
        monkeypatch.setattr(update, "fips_mode", lambda: "0")
        monkeypatch.setattr(update, "history", lambda owner, dnf: self.history)
        monkeypatch.setattr(update, "upgrade", self.upgrade)
        monkeypatch.setattr(update, "release_policy_present", lambda dnf: False)
        monkeypatch.setattr(update, "releasever_paths", lambda dnf: [update.RELEASEVER])
        monkeypatch.setattr(update, "prove_releasever", lambda major, path: None)
        monkeypatch.setattr(update, "read_lock", lambda: self.lock)
        monkeypatch.setattr(update.rhsm, "bounded_capture", self.capture)
        monkeypatch.setattr(update.rhsm, "bounded_run", self.run)
        return self


def latest_update(receipt, pin=False):
    return update.Update(receipt, OWNER, MAJOR, "toLatest", pin=pin, dnf=lambda: None)


def test_an_update_to_the_latest_records_its_target_before_the_transaction_and_proves_it_after_the_reboot(monkeypatch):
    host = Host().install(monkeypatch)
    receipt = Receipt()
    machine = latest_update(receipt)
    answer = machine.apply(None)
    assert answer == {"changed": True, "state": "upgraded", "packages": 3, "transaction": 31, "rebooted": False,
                      "release": "9.9", "target": "9.9"}
    pending = [write for write in receipt.writes if write["state"] == "pending" and "target" in write]
    assert pending and pending[0]["target"] == "9.9" and pending[0]["transaction"] == 0
    assert all(update.valid_receipt(write, DIGEST, MAJOR) for write in receipt.writes)
    assert host.upgraded == [("9.9", False)] and "pin" not in receipt.writes[-1]

    host.boot = SECOND_BOOT
    answer = machine.observe(receipt.writes[-1])
    assert answer["state"] == "upgraded" and answer["release"] == answer["target"] == "9.9"
    done = machine.apply(receipt.writes[-1])
    assert done["rebooted"] is True and done["state"] == "complete" and "pinnedRelease" not in done
    assert machine.observe(receipt.writes[-1]) == dict(done, changed=False)
    assert host.upgraded == [("9.9", False)]


def test_an_update_to_the_latest_that_finds_nothing_newer_completes_without_a_reboot(monkeypatch):
    host = Host(release="9.9").install(monkeypatch)
    monkeypatch.setattr(update, "upgrade", lambda *args, latest=None, **kwargs: setattr(latest, "target", "9.9") or False)
    receipt = Receipt()
    answer = latest_update(receipt).apply(None)
    assert answer["state"] == "complete" and answer["release"] == answer["target"] == "9.9"
    assert answer["packages"] == 0 and answer["rebooted"] is False
    assert update.valid_receipt(receipt.writes[-1], DIGEST, MAJOR) and host.unsets == 0


def test_an_update_to_the_latest_admits_any_minor_of_the_major_and_nothing_else(monkeypatch):
    for found, admitted in (("9.0", True), ("9.9", True), ("9.12", True), ("8.10", False), ("10.0", False), ("9", False)):
        host = Host(release=found).install(monkeypatch)
        receipt = Receipt()
        if admitted:
            assert latest_update(receipt).apply(None)["state"] == "upgraded"
        else:
            with pytest.raises(Refused) as error:
                latest_update(receipt).apply(None)
            assert (error.value.reason, error.value.detail) == ("update-release-mismatch", found)
            assert receipt.writes == [] and host.upgraded == []


def test_an_update_to_the_latest_with_the_pin_clears_the_release_lock_and_proves_it_unset(monkeypatch):
    host = Host(lock="9.6").install(monkeypatch)
    monkeypatch.setattr(update, "read_lock", lambda: pytest.fail("the pin converges the lock without reading it as a refusal"))
    receipt = Receipt()
    machine = latest_update(receipt, pin=True)
    answer = machine.apply(None)
    assert host.unsets == 1 and host.lock == ""
    assert [write.get("pin") for write in receipt.writes if write["state"] == "pending"][1:3] == ["setting", "unset"]
    assert receipt.writes[-1]["pin"] == "unset" and "pinnedRelease" not in answer
    assert update.valid_receipt(receipt.writes[-1], DIGEST, MAJOR)

    host.boot = SECOND_BOOT
    assert "pinnedRelease" not in machine.observe(receipt.writes[-1])
    host.lock = "9.6"
    with pytest.raises(Refused) as error:
        machine.observe(receipt.writes[-1])
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "read-back")


def test_an_update_to_the_latest_with_the_pin_never_runs_the_unsetter_on_a_host_without_a_lock(monkeypatch):
    host = Host().install(monkeypatch)
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: pytest.fail("cleared a release that is not set"))
    receipt = Receipt()
    assert latest_update(receipt, pin=True).apply(None)["state"] == "upgraded"
    assert receipt.writes[-1]["pin"] == "unset" and host.lock == ""


@pytest.mark.parametrize(("outcome", "cause"), [(None, "timeout"), (2, "set")])
def test_an_update_to_the_latest_refuses_an_unsetter_that_fails_before_any_transaction(monkeypatch, outcome, cause):
    host = Host(lock="9.6").install(monkeypatch)
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: outcome)
    receipt = Receipt()
    with pytest.raises(Refused) as error:
        latest_update(receipt, pin=True).apply(None)
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", cause)
    assert host.upgraded == [] and host.lock == "9.6"


def test_an_unset_that_is_not_read_back_refuses_and_a_lost_reply_repeats_the_unsetter(monkeypatch):
    host = Host(lock="9.6").install(monkeypatch)
    runs = []

    def lose_reply(argv, timeout):
        runs.append(argv[-1])
        host.lock = ""
        return None if len(runs) == 1 else 0

    monkeypatch.setattr(update.rhsm, "bounded_run", lose_reply)
    receipt = Receipt()
    machine = latest_update(receipt, pin=True)
    with pytest.raises(Refused) as error:
        machine.apply(None)
    assert error.value.cause == "timeout" and receipt.writes[-1]["pin"] == "setting"
    assert machine.apply(receipt.writes[-1])["state"] == "upgraded"
    assert runs == ["--unset", "--unset"] and host.upgraded == [("9.9", True)]

    stuck = Host(lock="9.6").install(monkeypatch)
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: 0)
    with pytest.raises(Refused) as error:
        latest_update(Receipt(), pin=True).apply(None)
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "read-back") and stuck.upgraded == []


def test_an_update_to_the_latest_without_the_pin_refuses_a_held_release_and_changes_nothing(monkeypatch):
    host = Host(lock="9.6").install(monkeypatch)
    monkeypatch.setattr(update.rhsm, "bounded_run", lambda *args: pytest.fail("cleared a lock nobody asked it to"))
    receipt = Receipt()
    with pytest.raises(Refused) as error:
        latest_update(receipt).apply(None)
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "locked")
    assert receipt.writes == [] and host.upgraded == [] and host.lock == "9.6"
    host.lock = "9"
    assert latest_update(receipt).apply(None)["state"] == "upgraded"


def test_a_release_lock_is_read_only_from_a_registered_host_with_subscription_manager(monkeypatch):
    host = Host(lock="9.6")
    monkeypatch.setattr(update.rhsm, "bounded_capture", host.capture)
    monkeypatch.setattr(update, "os", SimpleNamespace(path=SimpleNamespace(exists=lambda path: False)))
    assert update.read_lock() == ""
    monkeypatch.setattr(update, "os", SimpleNamespace(path=SimpleNamespace(exists=lambda path: True)))
    assert update.read_lock() == "9.6"
    host.lock = ""
    assert update.read_lock() == ""
    monkeypatch.setattr(update.rhsm, "bounded_capture", lambda argv, timeout: (1, b""))
    with pytest.raises(Refused) as error:
        update.read_lock()
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "query")


@pytest.mark.parametrize(("content", "refused"), [
    (None, False), ("9\n", False), ("9.6\n", True), ("8\n", True), ("", True), ("$stream\n", True), ("9" * 80, True),
])
def test_a_releasever_variable_that_is_not_the_major_refuses_and_is_never_changed(tmp_path, content, refused):
    path = tmp_path / "releasever"
    if content is not None:
        path.write_text(content)
    if not refused:
        update.prove_releasever(MAJOR, path=str(path))
    else:
        with pytest.raises(Refused) as error:
            update.prove_releasever(MAJOR, path=str(path))
        assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "releasever")
        assert path.read_text() == content


def test_a_releasever_that_is_not_a_regular_file_refuses(tmp_path):
    with pytest.raises(Refused) as error:
        update.prove_releasever(MAJOR, path=str(tmp_path))
    assert error.value.cause == "releasever"


def test_every_variable_directory_dnf_reads_is_checked_for_a_releasever():
    dnf = SimpleNamespace(Base=lambda: nullcontext(SimpleNamespace(
        conf=SimpleNamespace(read=lambda: None, varsdir=["/etc/dnf/vars", "/etc/yum/vars", "/srv/vars"]))))
    assert update.releasever_paths(dnf) == ["/etc/dnf/vars/releasever", "/etc/yum/vars/releasever", "/srv/vars/releasever"]
    alone = SimpleNamespace(Base=lambda: nullcontext(SimpleNamespace(conf=SimpleNamespace(read=lambda: None, varsdir=["/srv/vars"]))))
    assert update.releasever_paths(alone) == ["/etc/dnf/vars/releasever", "/srv/vars/releasever"]


@pytest.mark.parametrize("name", ["bootwright_release_policy.json", "bootwright_release_policy.py"])
def test_a_present_dvd_release_policy_is_found_in_every_plugin_directory_and_never_removed_by_reading(tmp_path, name):
    native, other = tmp_path / "native", tmp_path / "other"
    native.mkdir()
    other.mkdir()
    dnf = SimpleNamespace(const=SimpleNamespace(PLUGINPATH=str(native)),
                          Base=lambda: nullcontext(SimpleNamespace(conf=SimpleNamespace(read=lambda: None, pluginpath=[str(other)]))))
    assert update.release_policy_present(dnf) is False
    for directory in (native, other):
        policy = directory / name
        policy.write_text("owned")
        assert update.release_policy_present(dnf) is True and policy.read_text() == "owned"
        policy.unlink()


def test_an_update_to_the_latest_refuses_what_bounds_the_packages_before_any_change(monkeypatch):
    host = Host().install(monkeypatch)
    for name, refusal in (("release_policy_present", ("update-package-policy", "present")),
                          ("prove_releasever", ("update-pin-unproved", "releasever"))):
        def stop(*args, refusal=refusal, name=name):
            if name == "release_policy_present":
                return True
            raise Refused(*refusal)

        monkeypatch.setattr(update, name, stop)
        receipt = Receipt()
        with pytest.raises(Refused) as error:
            latest_update(receipt, pin=True).apply(None)
        assert (error.value.reason, error.value.cause) == refusal
        assert receipt.writes == [] and host.unsets == 0 and host.upgraded == []
        host.install(monkeypatch)


def test_a_receipt_with_a_target_resumes_that_target_after_a_stop_before_the_transaction(monkeypatch):
    host = Host().install(monkeypatch)
    seen = []

    def upgrade(owner, release, installed, dnf, repositories, pin, latest=None):
        seen.append(latest.target)
        return Host.upgrade(host, owner, release, installed, dnf, repositories, pin, latest)

    monkeypatch.setattr(update, "upgrade", upgrade)
    receipt = Receipt()
    machine = latest_update(receipt)
    pending = dict(PENDING, target="9.8")
    assert machine.apply(pending)["target"] == "9.8" and seen == ["9.8"]
    assert update.valid_receipt(receipt.writes[-1], DIGEST, MAJOR) and host.upgraded == [("9.8", False)]


def test_a_receipt_with_a_target_and_a_finished_transaction_resumes_without_running_again(monkeypatch):
    host = Host(release="9.9").install(monkeypatch)
    host.history = (31, 3)
    monkeypatch.setattr(update, "upgrade", lambda *args, **kwargs: pytest.fail("ran a second transaction"))
    receipt = Receipt()
    answer = latest_update(receipt).apply(dict(PENDING, target="9.9"))
    assert (answer["state"], answer["transaction"], answer["release"], answer["target"]) == ("upgraded", 31, "9.9", "9.9")
    assert receipt.writes[-1]["target"] == "9.9"

    lost = Receipt()
    with pytest.raises(Refused) as error:
        latest_update(lost).apply(dict(PENDING))
    assert (error.value.reason, error.value.cause) == ("update-failed", "history") and lost.writes == []


def test_an_update_to_the_latest_observes_a_pending_receipt_without_a_target(monkeypatch):
    host = Host().install(monkeypatch)
    answer = latest_update(Receipt()).observe(dict(PENDING))
    assert answer["state"] == "pending" and answer["release"] == "9.6" and "target" not in answer
    assert latest_update(Receipt()).observe(None) == {"changed": False, "state": "absent", "packages": 0, "transaction": 0,
                                                      "rebooted": False, "release": "9.6"}
    host.release = "8.10"
    with pytest.raises(Refused) as error:
        latest_update(Receipt()).observe(None)
    assert error.value.reason == "update-release-mismatch"


def test_completion_under_the_latest_accepts_a_release_not_below_the_target_and_refuses_below_or_another_major(monkeypatch):
    host = Host(release="9.9").install(monkeypatch)
    receipt = Receipt()
    machine = latest_update(receipt)
    complete = dict(PENDING, state="complete", transaction=31, packages=3, target="9.9")
    host.boot = SECOND_BOOT
    host.history = (31, 3)
    assert machine.observe(complete)["release"] == "9.9"
    host.release = "9.10"
    answer = machine.observe(complete)
    assert (answer["release"], answer["target"]) == ("9.10", "9.9")
    assert machine.apply(complete)["release"] == "9.10"
    for found in ("9.8", "10.0", "8.10"):
        host.release = found
        for run in (machine.observe, machine.apply):
            with pytest.raises(Refused) as error:
                run(complete)
            assert (error.value.reason, error.value.detail) == ("update-release-mismatch", found)
        with pytest.raises(Refused):
            update.run(machine, "complete", dict(complete, state="upgraded"))


@pytest.mark.parametrize(("found", "target", "admitted"), [
    ("9.9", "9.9", True), ("9.10", "9.9", True), ("9.8", "9.9", False), ("10.0", "9.9", False), ("8.10", "9.9", False),
    ("9.9", None, True), ("9", None, False), ("9.9.1", "9.9", False),
])
def test_the_proof_of_the_latest_names_the_major_and_the_target(tmp_path, found, target, admitted):
    os_release = tmp_path / "os-release"
    os_release.write_text('ID="rhel"\nVERSION_ID="%s"\n' % found)
    if admitted:
        assert update.prove_major(MAJOR, target, path=os_release) == found
    else:
        with pytest.raises(Refused) as error:
            update.prove_major(MAJOR, target, path=os_release)
        assert (error.value.reason, error.value.detail) == ("update-release-mismatch", update.shared.token(found))
    os_release.write_text('ID="centos"\nVERSION_ID="%s"\n' % found)
    with pytest.raises(Refused):
        update.prove_major(MAJOR, target, path=os_release)


def test_a_receipt_of_an_update_to_the_latest_names_a_target_of_the_major_from_the_transaction_on():
    complete = dict(PENDING, state="complete", transaction=31, packages=3, target="9.9", pin="unset")
    upgraded = dict(complete, state="upgraded")
    assert all(update.valid_receipt(value, DIGEST, MAJOR) for value in (PENDING, dict(PENDING, target="9.9"), complete, upgraded))
    assert update.valid_receipt({key: value for key, value in complete.items() if key != "pin"}, DIGEST, MAJOR)
    for broken in (
        {key: value for key, value in complete.items() if key != "target"},
        {key: value for key, value in upgraded.items() if key != "target"},
        dict(complete, target="10.0"), dict(complete, target="9"), dict(complete, target=9.9), dict(complete, target=None),
        dict(complete, target="9.9\n"), dict(complete, target="9." + "9" * 70), dict(complete, pin="9.8"),
        dict(complete, pin="unset", index=LIST), dict(complete, extra=1),
    ):
        assert not update.valid_receipt(broken, DIGEST, MAJOR)
    assert not update.valid_receipt(dict(PENDING, pin="unset"), DIGEST) and not update.valid_receipt(dict(complete), DIGEST)
    assert update.valid_receipt(dict(PENDING, pin="setting"), DIGEST, MAJOR)


def test_a_receipt_of_another_policy_refuses_a_target(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    root = tmp_path / "bootwright"
    with update.directory(root, True) as descriptor:
        update.Receipt(descriptor, OWNER, DIGEST).write(dict(PENDING, target="9.9"))
    for policy, release in (("withinRelease", "9.8"), ("toRelease", "9.8")):
        with pytest.raises(Refused) as error:
            update.execute("observe", OWNER, DIGEST, release, policy, root=root, **ledger_of(root))
        assert error.value.reason == "update-foreign"


def test_a_latest_request_names_a_major_and_at_most_the_subscription_manager_pin(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    monkeypatch.setattr(update, "prove_major", lambda major, target=None: "9.8")
    root = tmp_path / "bootwright"
    for release, policy in (("9.8", "toLatest"), ("9", "toRelease"), ("9", "withinRelease"), ("9.", "toLatest"), ("09", "toLatest")):
        with pytest.raises(Refused) as error:
            update.execute("observe", OWNER, DIGEST, release, policy, root=root, **ledger_of(root))
        assert (error.value.reason, error.value.cause) == ("update-failed", "authority")
    with pytest.raises(Refused) as error:
        update.execute("apply", OWNER, DIGEST, "9", "toLatest", pin={"packageTree": TREE}, root=root, **ledger_of(root), tree_ca=CA)
    assert (error.value.reason, error.value.cause) == ("update-failed", "authority")
    assert not root.exists()
    assert update.execute("observe", OWNER, DIGEST, "9", "toLatest", root=root, **ledger_of(root))["release"] == "9.8"
    assert update.execute("observe", OWNER, DIGEST, "9", "toLatest", pin={"subscriptionManager": {}}, root=root, **ledger_of(root))["state"] == "absent"


def test_a_pin_recorded_for_the_latest_is_the_cleared_lock_and_never_a_release(tmp_path, monkeypatch):
    monkeypatch.setattr(update, "os", RootView())
    monkeypatch.setattr(update, "prove_major", lambda major, target=None: "9.8")
    root = tmp_path / "bootwright"
    with update.directory(root, True) as descriptor:
        update.Receipt(descriptor, OWNER, DIGEST, MAJOR).write(dict(PENDING, pin="unset"))
    assert update.execute("observe", OWNER, DIGEST, "9", "toLatest", pin={"subscriptionManager": {}}, root=root, **ledger_of(root))["state"] == "pending"
    with pytest.raises(Refused) as error:
        update.execute("observe", OWNER, DIGEST, "9", "toLatest", root=root, **ledger_of(root))
    assert (error.value.reason, error.value.cause) == ("update-pin-unproved", "receipt")


def test_the_answers_of_the_other_policies_name_neither_a_release_nor_a_target(monkeypatch):
    complete = dict(PENDING, state="complete", transaction=31, packages=3)
    for policy in ("withinRelease", "toRelease"):
        monkeypatch.setattr(update, "prove_release", lambda release, **kwargs: release)
        monkeypatch.setattr(update, "fips_mode", lambda: "0")
        monkeypatch.setattr(update, "boot_id", lambda: SECOND_BOOT)
        monkeypatch.setattr(update, "history", lambda owner, dnf: (31, 3))
        answer = update.Update(Receipt(), OWNER, "9.8", policy, dnf=lambda: None).observe(complete)
        assert answer == {"changed": False, "state": "complete", "packages": 3, "transaction": 31, "rebooted": True}


def ledger_at(tmp_path, stamp, monkeypatch):
    user = os.getuid()
    monkeypatch.setattr(update.host_lock, "owned_private", lambda info, kind: kind(info.st_mode) and info.st_uid == user and not info.st_mode & 0o077)
    return update.provided_ledger.Ledger("update", stamp, BLOCK, DIGEST, False, str(tmp_path / "provided"), str(tmp_path / "locks"), user)


def test_pin_destroy_tolatest_replaces_the_released_policy_plugin(tmp_path, monkeypatch):
    host = Host().install(monkeypatch)
    present = {"policy": True}
    withdrawn = []
    monkeypatch.setattr(update, "release_policy_present", lambda dnf: present["policy"])
    monkeypatch.setattr(update.release_index, "withdraw", lambda dnf: withdrawn.append(True) or present.update(policy=False))
    pinned = dict(STAMP, operation="op-" + "b" * 32)
    with ledger_at(tmp_path, pinned, monkeypatch) as ledger:
        ledger.begin({"release-lock": ("setting", ""), "dnf-release-policy": ("file", None)}, {})
        ledger.settle({"release-lock": "9.8", "dnf-release-policy": "present"})
    update.provided_ledger.release("update", pinned, BLOCK, "op-" + "d" * 32, str(tmp_path / "provided"), str(tmp_path / "locks"), os.getuid())
    receipt = Receipt()
    with ledger_at(tmp_path, STAMP, monkeypatch) as ledger:
        machine = update.Update(receipt, OWNER, MAJOR, "toLatest", dnf=lambda: None, ledger=ledger)
        answer = machine.apply(None)
        own = ledger.own
    policy = next(item for item in own["settings"] if item["key"] == "dnf-release-policy")
    assert withdrawn == [True] and answer["state"] == "upgraded" and host.upgraded
    assert policy["prior"] is None and policy["found"] == "present" and own["state"] == "pending"
    assert os.listdir(tmp_path / "provided") == ["%s-%s.json" % (STAMP["operation"], BLOCK)]


def test_a_present_policy_no_record_names_still_refuses_before_any_change(tmp_path, monkeypatch):
    host = Host().install(monkeypatch)
    monkeypatch.setattr(update, "release_policy_present", lambda dnf: True)
    monkeypatch.setattr(update.release_index, "withdraw", lambda dnf: pytest.fail("a foreign policy was removed"))
    receipt = Receipt()
    with ledger_at(tmp_path, STAMP, monkeypatch) as ledger:
        with pytest.raises(Refused) as error:
            update.Update(receipt, OWNER, MAJOR, "toLatest", dnf=lambda: None, ledger=ledger).apply(None)
        assert ledger.own is None
    assert (error.value.reason, error.value.cause) == ("update-package-policy", "present") and receipt.writes == [] and host.upgraded == []
