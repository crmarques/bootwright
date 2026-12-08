"""One package transaction under host-packages.lock records exactly what it added, across holders and cut-offs."""

import json
import os
import threading

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import host_lock, host_packages, libvirt_host_packages

OWNER = "ctx-" + "a" * 32
REQUEST = {"identity": {"context": "lab", "object": "lab-libvirt", "ownershipId": OWNER}, "packages": ["libvirt", "qemu-kvm"],
           "routingUnit": "bootwright-lab-lab-libvirt-routing.service",
           "provisioned": True}
BASE = ["bash.x86_64 0:5.2-1", "coreutils.x86_64 0:9.4-1", "libvirt.x86_64 0:10.0-1"]


class Host:
    """The installed set as rpm reports it; install adds each missing name with its dependencies."""

    def __init__(self, installed, closure=None):
        self.installed = set(installed)
        self.closure = closure or {}
        self.transactions = 0

    def inventory(self):
        return sorted(self.installed)

    def install(self, names, cut=False):
        def transaction():
            self.transactions += 1
            for name in names:
                for package in [name, *self.closure.get(name, [])]:
                    if not any(entry.startswith(package + ".") for entry in self.installed):
                        self.installed.add(package + ".x86_64 0:1.0-1")
            if cut:
                raise host_packages.Unknown("transaction")
        return transaction


@pytest.fixture
def places(tmp_path):
    return {"directory": str(tmp_path / "records"), "lock_root": str(tmp_path / "locks"), "owner": os.getuid(),
            "settings": str(tmp_path / "settings")}


def journal(places, name="lab.json"):
    return host_packages.FileJournal(places["directory"], name, places["owner"])


def test_the_added_set_is_exact_and_never_names_a_package_present_before(places):
    host = Host(BASE, {"qemu-kvm": ["qemu-img", "libvirt"]})
    row = host_packages.record_added(journal(places), "lab.holder", host.install(["qemu-kvm"]), host.inventory, 1, places["lock_root"])
    assert row["added"] == ["qemu-img.x86_64 0:1.0-1", "qemu-kvm.x86_64 0:1.0-1"]
    assert row["state"] == "complete" and journal(places).read() == row


def test_the_pending_row_carries_the_before_set_before_the_transaction_runs(places):
    host = Host(BASE)
    seen = []

    def transaction():
        seen.append(journal(places).read())
        host.installed.add("qemu-kvm.x86_64 0:1.0-1")

    host_packages.record_added(journal(places), "lab.holder", transaction, host.inventory, 1, places["lock_root"])
    assert seen == [{"version": host_packages.VERSION, "state": "pending", "before": BASE, "added": []}]


def test_a_kill_after_the_transaction_is_recovered_from_the_rows_before_set(places):
    host = Host(BASE)
    with pytest.raises(host_packages.Unknown):
        host_packages.record_added(journal(places), "lab.holder", host.install(["qemu-kvm"], cut=True), host.inventory, 1, places["lock_root"])
    assert journal(places).read()["state"] == "pending" and "qemu-kvm.x86_64 0:1.0-1" in host.installed
    row = host_packages.record_added(journal(places), "lab.holder", host.install(["qemu-kvm"]), host.inventory, 1, places["lock_root"])
    assert row["added"] == ["qemu-kvm.x86_64 0:1.0-1"] and host.transactions == 2


def test_a_later_attempt_keeps_what_earlier_attempts_added(places):
    host = Host(BASE)
    host_packages.record_added(journal(places), "lab.holder", host.install(["qemu-kvm"]), host.inventory, 1, places["lock_root"])
    row = host_packages.record_added(journal(places), "lab.holder", host.install(["swtpm"]), host.inventory, 1, places["lock_root"])
    assert row["added"] == ["qemu-kvm.x86_64 0:1.0-1", "swtpm.x86_64 0:1.0-1"]


def test_a_held_lock_refuses_busy_naming_its_holder_after_the_wait(places):
    held = host_lock.take(host_packages.LOCK, "other." + OWNER, 0, False, places["lock_root"])
    try:
        host = Host(BASE)
        with pytest.raises(host_packages.Busy) as busy:
            host_packages.record_added(journal(places), "lab.holder", host.install(["qemu-kvm"]), host.inventory, 0.1, places["lock_root"])
        assert busy.value.holder == "other." + OWNER and host.transactions == 0 and journal(places).read() is None
    finally:
        host_lock.release(held)


def test_two_holders_serialize_and_each_records_only_its_own_additions(places):
    host = Host(BASE)
    inside, order = threading.Lock(), []

    def transaction(name):
        def run():
            assert inside.acquire(blocking=False), "two transactions overlapped"
            order.append(name)
            threading.Event().wait(0.05)
            host.installed.add(name + ".x86_64 0:1.0-1")
            inside.release()
        return run

    rows = {}

    def attempt(name):
        rows[name] = host_packages.record_added(journal(places, name + ".json"), name + ".holder", transaction(name), host.inventory, 5,
                                                places["lock_root"])

    threads = [threading.Thread(target=attempt, args=(name,)) for name in ("one", "two")]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    assert sorted(order) == ["one", "two"]
    assert rows["one"]["added"] == ["one.x86_64 0:1.0-1"] and rows["two"]["added"] == ["two.x86_64 0:1.0-1"]


def test_a_journal_refuses_a_row_it_did_not_write_and_a_link(places, tmp_path):
    record = journal(places)
    record.write({"version": host_packages.VERSION, "state": "complete", "before": [], "added": []})
    path = tmp_path / "records" / "lab.json"
    path.write_text(json.dumps({"version": "other"}))
    with pytest.raises(host_packages.Unknown):
        record.read()
    path.unlink()
    os.symlink("/etc/passwd", path)
    with pytest.raises(host_packages.Unknown):
        record.read()
    with pytest.raises(ValueError):
        record.write({"version": host_packages.VERSION, "state": "complete", "before": [], "added": ["not a package"]})


def test_a_provider_with_its_closure_present_installs_nothing(places):
    host = Host(BASE + ["qemu-kvm.x86_64 0:1.0-1"])
    result = libvirt_host_packages.manage(REQUEST, "present", host.inventory, host.install, places["directory"], places["owner"], 1,
                                          places["lock_root"])
    assert result == {"changed": False, "added": []} and host.transactions == 0


def test_a_provider_records_what_it_added_and_its_removal_releases_the_record(places):
    host = Host(BASE, {"qemu-kvm": ["qemu-img"]})
    result = libvirt_host_packages.manage(REQUEST, "present", host.inventory, host.install, places["directory"], places["owner"], 1,
                                          places["lock_root"])
    assert result == {"changed": True, "added": ["qemu-img.x86_64 0:1.0-1", "qemu-kvm.x86_64 0:1.0-1"]}
    again = libvirt_host_packages.manage(REQUEST, "present", host.inventory, host.install, places["directory"], places["owner"], 1,
                                         places["lock_root"])
    assert again == {"changed": False, "added": result["added"]} and host.transactions == 1
    gone = libvirt_host_packages.manage(REQUEST, "absent", directory=places["directory"], owner=places["owner"], settings=places["settings"])
    assert gone == {"changed": True, "added": result["added"], "priorForwarding": ""} and "qemu-kvm.x86_64 0:1.0-1" in host.installed
    assert libvirt_host_packages.manage(REQUEST, "absent", directory=places["directory"], owner=places["owner"],
                                        settings=places["settings"])["changed"] is False


def test_a_cut_off_provider_attempt_is_completed_by_the_next_apply(places):
    host = Host(BASE)

    def cut(names):
        return host.install(names, cut=True)

    with pytest.raises(host_packages.Unknown):
        libvirt_host_packages.manage(REQUEST, "present", host.inventory, cut, places["directory"], places["owner"], 1, places["lock_root"])
    result = libvirt_host_packages.manage(REQUEST, "present", host.inventory, host.install, places["directory"], places["owner"], 1,
                                          places["lock_root"])
    assert result == {"changed": True, "added": ["qemu-kvm.x86_64 0:1.0-1"]}


def test_a_provider_names_only_frozen_package_names():
    with pytest.raises(ValueError):
        libvirt_host_packages.frozen(dict(REQUEST, packages=["--repofrompath=x"]))
    assert libvirt_host_packages.frozen(dict(REQUEST, provisioned=False)) == []
    assert libvirt_host_packages.holder(REQUEST) == "lab." + OWNER


# A realistic `rpm --query --all` answer in the queryformat the helper asks:
# imported signing keys are gpg-pubkey entries whose arch rpm prints "(none)".
RPM_SAMPLE = """bash.x86_64 0:5.2.26-6.el10
gpg-pubkey.(none) 0:fd431d51-4ae0493b
gpg-pubkey.(none) 0:5a6340b3-6229229e
glibc.x86_64 0:2.39-37.el10
tzdata.noarch 0:2025b-1.el10
kernel-core.x86_64 0:6.12.0-55.9.1.el10_0
"""


def test_an_inventory_with_imported_signing_keys_is_read():
    """Review: gpg-pubkey entries carry the arch "(none)" on nearly every real host."""
    entries = host_packages.parsed(RPM_SAMPLE)
    assert "gpg-pubkey.(none) 0:fd431d51-4ae0493b" in entries and len(entries) == 6


def test_a_signing_key_a_transaction_imported_is_recorded_as_added(places):
    host = Host(host_packages.parsed(RPM_SAMPLE))

    def transaction():
        host.installed.update({"qemu-kvm.x86_64 0:9.1.0-15.el10", "gpg-pubkey.(none) 0:aaaa0000-11112222"})

    row = host_packages.record_added(journal(places), "lab.holder", transaction, host.inventory, 1, places["lock_root"])
    assert row["added"] == ["gpg-pubkey.(none) 0:aaaa0000-11112222", "qemu-kvm.x86_64 0:9.1.0-15.el10"]
