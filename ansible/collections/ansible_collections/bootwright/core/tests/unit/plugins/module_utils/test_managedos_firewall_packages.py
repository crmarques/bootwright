"""Verify the package trust gate before any native transaction commits."""

from types import SimpleNamespace
from unittest.mock import MagicMock

import pytest

from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_packages as packages
from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker


def header(name):
    return (name + "\t0:1.2.3-1.noarch\tRSA/SHA256, date, Key ID ABCDEF0123456789\t(none)\n").encode("ascii")


@pytest.fixture
def transaction(monkeypatch):
    package = SimpleNamespace(name="firewalld", reponame="signed", localPkg=lambda: "/var/cache/dnf/firewalld.rpm")
    dependency = SimpleNamespace(name="dependency", reponame="signed", localPkg=lambda: "/var/cache/dnf/dependency.rpm")
    base = MagicMock()
    base.__enter__.return_value = base
    base.repos = {"signed": SimpleNamespace(gpgcheck=True)}
    base.transaction = SimpleNamespace(install_set=[package, dependency], remove_set=[])
    base.package_signature_check.return_value = (0, "")
    monkeypatch.setattr(packages, "checked_repositories", lambda config: {"signed"})
    commit = MagicMock()
    monkeypatch.setattr(packages.native_apply, "commit4", commit)
    return base, SimpleNamespace(Base=lambda: base), commit


def rpm(argv):
    assert argv[:3] == [packages.RPM, "-qp", "--qf"]
    return 0, header(argv[-1].rsplit("/", 1)[1].removesuffix(".rpm"))


def test_verifies_all_resolved_payloads_before_committing_the_same_transaction(transaction):
    base, dnf, commit = transaction

    def assert_verified(target):
        assert target.package_signature_check.call_count == 2

    commit.side_effect = assert_verified
    assert packages.install_missing(rpm, dnf, ["firewalld"]) == {
        "firewalld": {"name": "firewalld", "version": "0:1.2.3-1.noarch", "signer": "abcdef0123456789"},
    }
    base.resolve.assert_called_once_with(allow_erasing=False)
    commit.assert_called_once_with(base)


@pytest.mark.parametrize("cause", ["unchecked-source", "unsigned-dependency", "untrusted-key", "replacement"])
def test_refuses_before_committing_an_unproved_or_replacing_transaction(transaction, cause):
    base, dnf, commit = transaction
    run = rpm
    if cause == "unchecked-source":
        base.transaction.install_set[0].reponame = "unchecked"
    elif cause == "unsigned-dependency":
        def run(argv):
            status, reading = rpm(argv)
            if "dependency" in argv[-1]:
                reading = reading.replace(b"RSA/SHA256, date, Key ID ABCDEF0123456789", b"(none)")
            return status, reading
    elif cause == "untrusted-key":
        base.package_signature_check.side_effect = [(0, ""), (1, "missing key")]
    else:
        base.transaction.remove_set = [object()]
    with pytest.raises(worker.Refused):
        packages.install_missing(run, dnf, ["firewalld"])
    commit.assert_not_called()


def test_can_read_an_rpm6_signature_when_legacy_tags_are_empty():
    def rpm6(argv):
        assert argv[-1] == "firewalld"
        if argv[3] == packages.QUERY:
            return 0, b"firewalld\t0:1.2.3-1.noarch\t(none)\t(none)\n"
        assert argv[3] == packages.OPENPGP_QUERY
        return 0, header("firewalld")

    assert packages.query(rpm6, "-q", "firewalld")["signer"] == "abcdef0123456789"


@pytest.fixture
def transaction5(monkeypatch):
    base, goal, transaction, signature = MagicMock(), MagicMock(), MagicMock(), MagicMock()
    install, success, verified = object(), object(), object()
    dnf = SimpleNamespace(
        base=SimpleNamespace(Base=lambda: base, Goal=lambda _base: goal, GoalProblem_NO_PROBLEM=0),
        transaction=SimpleNamespace(TransactionItemAction_INSTALL=install),
        rpm=SimpleNamespace(RpmSignature=lambda _base: signature),
    )
    goal.resolve.return_value = transaction
    transaction.get_problems.return_value = 0
    transaction.TransactionRunResult_SUCCESS = success
    transaction.run.return_value = success
    signature.CheckResult_OK = verified
    signature.check_package_signature.return_value = verified
    items = []
    for name in ("firewalld", "dependency"):
        package, item = MagicMock(), MagicMock()
        package.get_name.return_value = name
        package.get_repo_id.return_value = "signed"
        package.get_package_path.return_value = "/var/cache/dnf/" + name + ".rpm"
        item.get_package.return_value = package
        item.get_action.return_value = install
        items.append(item)
    transaction.get_transaction_packages.return_value = items
    monkeypatch.setattr(packages, "checked_repositories5", lambda _base, _dnf: {"signed"})
    return dnf, transaction, signature


def test_dnf5_verifies_every_download_before_committing(transaction5):
    dnf, transaction, signature = transaction5

    def assert_verified():
        transaction.download.assert_called_once()
        assert signature.check_package_signature.call_count == 2
        return transaction.TransactionRunResult_SUCCESS

    transaction.run.side_effect = assert_verified
    assert packages.install_missing5(rpm, dnf, ["firewalld"])["firewalld"]["signer"] == "abcdef0123456789"
    transaction.run.assert_called_once()


@pytest.mark.parametrize("cause", ["unchecked-source", "skipped-signature", "replacement"])
def test_dnf5_refuses_an_unchecked_or_replacing_transaction(transaction5, cause):
    dnf, transaction, signature = transaction5
    item = transaction.get_transaction_packages.return_value[1]
    if cause == "unchecked-source":
        item.get_package.return_value.get_repo_id.return_value = "unchecked"
    elif cause == "skipped-signature":
        signature.check_package_signature.side_effect = [signature.CheckResult_OK, object()]
    else:
        item.get_action.return_value = object()
    with pytest.raises(worker.Refused):
        packages.install_missing5(rpm, dnf, ["firewalld"])
    transaction.run.assert_not_called()
