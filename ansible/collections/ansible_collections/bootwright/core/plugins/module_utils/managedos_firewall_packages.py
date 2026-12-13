"""Acquire the provided firewall's packages under the host's RPM trust."""

from __future__ import annotations

import re

from ansible_collections.bootwright.core.plugins.module_utils import managedos_firewall_worker as worker, native_apply

PACKAGES = ("firewalld", "nftables")
RPM = "/usr/bin/rpm"
QUERY = "%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}\t%{RSAHEADER:pgpsig}\t%{DSAHEADER:pgpsig}\n"
OPENPGP_QUERY = "%{NAME}\t%{EPOCHNUM}:%{VERSION}-%{RELEASE}.%{ARCH}\t%{OPENPGP:pgpsig}\t(none)\n"
VERSION = re.compile(r"[0-9]{1,10}:[A-Za-z0-9._+~^-]{1,160}")
KEY_ID = re.compile(r"\bKey ID ([0-9a-fA-F]{16}|[0-9a-fA-F]{8})$")
SIGNER = re.compile(r"(?:[0-9a-f]{16}|[0-9a-f]{8})")
MAX_TRANSACTION = 64


class TransactionUnknown(ValueError):
    """The package transaction may have changed the host."""


def package_reading(line):
    """Version and signer key ID from one RPM header."""
    name, version, *signatures = line.split("\t")
    if not name or not VERSION.fullmatch(version) or len(signatures) != 2:
        raise worker.failed("package-proof")
    signers = set()
    for signature in signatures:
        if signature == "(none)":
            continue
        match = KEY_ID.search(signature)
        if match is None:
            raise worker.failed("package-proof")
        signers.add(match[1].lower())
    if len(signers) != 1:
        raise worker.failed("package-proof")
    return {"name": name, "version": version, "signer": next(iter(signers))}


def query(run, option, target, fmt=QUERY):
    """Read one installed header or the header of an exact transaction payload."""
    status, output = run([RPM, option, "--qf", fmt, "--", target])
    if option == "-q" and status == 1 and output == ("package " + target + " is not installed\n").encode("ascii"):
        return None
    if status != 0 or output.count(b"\n") != 1 or not output.endswith(b"\n"):
        raise worker.failed("package-proof")
    if fmt == QUERY and output.endswith(b"\t(none)\t(none)\n"):
        return query(run, option, target, OPENPGP_QUERY)
    try:
        return package_reading(output[:-1].decode("ascii"))
    except (UnicodeError, ValueError):
        raise worker.failed("package-proof") from None


def installed(run):
    result = []
    for name in PACKAGES:
        reading = query(run, "-q", name)
        if reading is not None:
            if reading["name"] != name:
                raise worker.failed("package-proof")
            result.append(reading)
    return result


def valid_readings(readings):
    if not isinstance(readings, list) or len(readings) > len(PACKAGES):
        return False
    names = []
    for entry in readings:
        if not isinstance(entry, dict) or set(entry) != {"name", "version", "signer"} or not all(isinstance(value, str) for value in entry.values()):
            return False
        if entry["name"] not in PACKAGES or not VERSION.fullmatch(entry["version"]) or not SIGNER.fullmatch(entry["signer"]):
            return False
        names.append(entry["name"])
    return names == sorted(set(names))


def checked_repositories(base):
    base.conf.read()
    base.conf.substitutions.update_from_etc(base.conf.installroot, varsdir=base.conf.varsdir)
    base.conf.exit_on_lock = True
    base.init_plugins()
    base.pre_configure_plugins()
    base.read_all_repos()
    base.configure_plugins()
    for repository in list(base.repos.iter_enabled()):
        if not repository.gpgcheck:
            repository.disable()
    return {repository.id for repository in base.repos.iter_enabled()}


def payload_readings(run, missing, payloads):
    readings = {}
    for name, path in payloads:
        reading = query(run, "-qp", path)
        if reading["name"] != name:
            raise worker.failed("package-proof")
        if name in missing:
            if name in readings:
                raise worker.failed("package-proof")
            readings[name] = reading
    return readings


def install_missing(run, dnf, missing):
    with dnf.Base() as base:
        sources = checked_repositories(base)
        if not sources:
            raise worker.failed("package-trust")
        base.fill_sack(load_system_repo=True)
        for name in missing:
            base.install(name, strict=True)
        base.resolve(allow_erasing=False)
        packages = list(base.transaction.install_set)
        if (base.transaction.remove_set or not 0 < len(packages) <= MAX_TRANSACTION
                or not set(missing).issubset({package.name for package in packages})):
            raise worker.failed("package-transaction")
        if any(package.reponame not in sources or not base.repos[package.reponame].gpgcheck for package in packages):
            raise worker.failed("package-trust")
        base.download_packages(packages)
        readings = payload_readings(run, missing, ((package.name, package.localPkg()) for package in packages))
        try:
            # This verifies every payload natively against the existing RPM
            # trust database before committing the same resolved transaction.
            native_apply.verify4(base, packages)
        except ValueError:
            raise worker.failed("package-trust") from None
        try:
            native_apply.commit4(base)
        except (dnf.exceptions.Error, OSError, ValueError):
            raise TransactionUnknown("firewall package commit did not settle") from None
        return readings


def checked_repositories5(base, dnf):
    base.load_config()
    base.setup()
    sack = base.get_repo_sack()
    sack.create_repos_from_system_configuration()
    enabled = dnf.repo.RepoQuery(base)
    enabled.filter_enabled(True)
    sources = set()
    for repository in enabled:
        if repository.get_config().get_pkg_gpgcheck_option().get_value():
            sources.add(repository.get_id())
        else:
            repository.disable()
    if not sources:
        raise worker.failed("package-trust")
    sack.load_repos()
    return sources


def install_missing5(run, dnf, missing):
    base = dnf.base.Base()
    sources = checked_repositories5(base, dnf)
    goal = dnf.base.Goal(base)
    for name in missing:
        goal.add_install(name)
    transaction = goal.resolve()
    if transaction.get_problems() != dnf.base.GoalProblem_NO_PROBLEM:
        raise worker.failed("package-transaction")
    items = transaction.get_transaction_packages()
    if not 0 < len(items) <= MAX_TRANSACTION or any(
        item.get_action() != dnf.transaction.TransactionItemAction_INSTALL for item in items
    ):
        raise worker.failed("package-transaction")
    packages = [item.get_package() for item in items]
    if not set(missing).issubset({package.get_name() for package in packages}):
        raise worker.failed("package-transaction")
    if any(package.get_repo_id() not in sources for package in packages):
        raise worker.failed("package-trust")
    transaction.download()
    paths = [(package.get_name(), package.get_package_path()) for package in packages]
    readings = payload_readings(run, missing, paths)
    signer = dnf.rpm.RpmSignature(base)
    if any(signer.check_package_signature(path) != signer.CheckResult_OK for _name, path in paths):
        raise worker.failed("package-trust")
    try:
        if transaction.run() != transaction.TransactionRunResult_SUCCESS:
            raise TransactionUnknown("firewall package commit did not settle")
    except (OSError, RuntimeError):
        raise TransactionUnknown("firewall package commit did not settle") from None
    return readings


def native_dnf():
    """The two supported host bindings execute the same signed-only policy."""
    try:
        import dnf  # pylint: disable=import-outside-toplevel
        import dnf.exceptions  # pylint: disable=import-outside-toplevel
    except ImportError:
        try:
            import libdnf5  # pylint: disable=import-outside-toplevel
        except ImportError:
            return None
        return libdnf5, install_missing5, (OSError, RuntimeError)
    return dnf, install_missing, (dnf.exceptions.Error, OSError)


def ensure(run):
    before = {reading["name"]: reading for reading in installed(run)}
    missing = [name for name in PACKAGES if name not in before]
    if not missing:
        return False
    backend = native_dnf()
    if backend is None:
        raise worker.failed("package-transaction")
    dnf, install, errors = backend
    try:
        added = install(run, dnf, missing)
    except errors:
        raise worker.failed("package-transaction") from None
    try:
        if {entry["name"]: entry for entry in installed(run)} != dict(before, **added):
            raise TransactionUnknown("firewall package result differs from the verified payloads")
    except worker.Refused:
        raise TransactionUnknown("firewall package result could not be read") from None
    return True
