#!/usr/bin/python
"""One release-locked RHEL 9 DNF transaction on an enrolled Satellite host."""

import configparser
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.parse import urlsplit


class Refusal(Exception):
    """A safe diagnostic without host output."""


def require(condition, message):
    if not condition:
        raise Refusal(message)


def check_release(current, target, earlier):
    for value in (current, target):
        require(isinstance(value, str) and re.fullmatch(r"9\.(0|[1-9][0-9]?)", value),
                "An exact RHEL 9 minor is required")
    require(current == target or (earlier is True and int(current[2:]) < int(target[2:])),
            "The installed release is outside the allowed upgrade range")


def source(repo, url, view):
    require(repo.repofile == "/etc/yum.repos.d/redhat.repo" and repo.sslverify and repo.gpgcheck
            and repo.sslclientcert and repo.sslclientkey and not repo.metalink and not repo.mirrorlist
            and len(repo.baseurl) == 1, "Expected a signed, TLS-verified subscription repository")
    prefix = url.rstrip("/") + "/"
    actual = repo.baseurl[0]
    require(actual.startswith(prefix), "Unexpected Satellite content endpoint")
    parts = actual[len(prefix):].rstrip("/").split("/")
    require(len(parts) > 3 and parts[2] == view and
            all(re.fullmatch(r"[A-Za-z0-9_+-][A-Za-z0-9_.+-]*", part) for part in parts),
            "Check the enrolled Satellite content view and repository path")
    return tuple(parts[:2])


def validate_transaction(tx, current, target, selected):
    identities = {"redhat-release", "redhat-release-eula"}
    replacements = set()
    for package in tx.install_set:
        require(package.reponame in selected, "Package outside the approved repository set")
        if package.name in identities:
            require(package.version == target, "Unexpected RHEL release package")
            replacements.add(package.name)
        tag = re.search(r"(?:^|[.+])el(\d+)(?:[_.](\d+))?(?:$|[.+_])", package.release)
        if tag:
            require(tag[1] == "9" and int(tag[2] or 0) <= int(target[2:]),
                    "Package built for an incompatible RHEL release")
    for package in tx.remove_set:
        require(package.name not in identities or package.name in replacements, "Release removal refused")
    require(current == target or "redhat-release" in replacements, "Target release missing from transaction")


def rhsm(*args):
    result = subprocess.run(["/usr/sbin/subscription-manager", *args], stdin=subprocess.DEVNULL,
                            capture_output=True, text=True, timeout=120, check=False)
    require(result.returncode == 0, "Check Satellite registration and release availability")
    return result.stdout.strip()


def installed():
    info = configparser.ConfigParser(interpolation=None)
    info.read_string("[os]\n" + Path("/etc/os-release").read_text())
    require(info["os"]["ID"].strip('"') == "rhel", "Expected Red Hat Enterprise Linux")
    return info["os"]["VERSION_ID"].strip('"')


def repositories(base, request):
    ids = request.get("repositories")
    if ids is not None:
        require(isinstance(ids, list) and ids and all(isinstance(item, str) for item in ids)
                and len(set(ids)) == len(ids), "Supply distinct enabled repository IDs")
    selected, origins = set(), set()
    for repo in list(base.repos.iter_enabled()):
        if ids and repo.id not in ids:
            repo.disable()
            continue
        origins.add(source(repo, request["contentBaseURL"], request["contentView"]))
        selected.add(repo.id)
        repo.metadata_expire = 0
        repo.skip_if_unavailable = False
    require(len(origins) == 1 and (not ids or selected == set(ids)),
            "Enable the selected repositories in one Satellite environment")
    return selected


def configure(base, target):
    base.conf.read()
    base.conf.substitutions.update_from_etc("/", varsdir=base.conf.varsdir)
    base.conf.substitutions["releasever"] = target


def solve(request, current, commit=None):
    import dnf
    from dnf.callback import TransactionProgress

    class Progress(TransactionProgress):
        failed = False

        def error(self, message):
            self.failed = True

    target = request["release"]
    with dnf.Base() as base:
        configure(base, target)
        base.conf.best = True
        base.conf.exit_on_lock = True
        base.conf.assumeno = True
        base.init_plugins()
        base.pre_configure_plugins()
        base.read_all_repos()
        base.configure_plugins()
        selected = repositories(base, request)
        base.fill_sack(load_system_repo=True)
        require(any(p.version == target for p in base.sack.query().available().filter(name="redhat-release")),
                "The selected view does not serve the requested RHEL minor")
        base.upgrade_all()
        if not base.resolve():
            require(current == target, "No upgrade to the requested minor")
            return False
        validate_transaction(base.transaction, current, target, selected)
        packages = list(base.transaction.install_set)
        require(packages, "Unexpected removal-only transaction")
        require(commit is not None, "Updates remain after the transaction")
        base.download_packages(packages)
        for package in packages:
            require(base.package_signature_check(package)[0] == 0, "Untrusted package signature")
        require(installed() == current and pinned(target), "Release changed before commit")
        commit()
        progress = Progress()
        base.do_transaction(progress)
        require(not progress.failed, "DNF transaction failed")
        return True


def pinned(target):
    return rhsm("release", "--show") == "Release: " + target


def save(path, record):
    with tempfile.NamedTemporaryFile(dir=path.parent, mode="w", delete=False) as stream:
        json.dump(record, stream)
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(stream.name, path)
    directory = os.open(path.parent, os.O_DIRECTORY)
    try:
        os.fsync(directory)
    finally:
        os.close(directory)


def preflight(request):
    import dnf

    target = request["release"]
    require(not any(Path("/var/lib/ceph").glob("*/mon.*")), "Coordinate maintenance of an existing Ceph monitor")
    offered = rhsm("release", "--list").splitlines()
    require(target in {line.strip() for line in offered}, "Satellite does not offer this release pin")
    # Inspect the enrolled sources before changing the persistent release lock.
    with dnf.Base() as base:
        configure(base, target)
        base.read_all_repos()
        repositories(base, request)


def update(operation, request, path, boot):
    target = request["release"]
    current = installed()
    check_release(current, target, request["allowEarlierMinor"])
    url = urlsplit(request["contentBaseURL"])
    require(url.scheme == "https" and url.hostname and not (url.username or url.password or url.query or url.fragment)
            and re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", request["contentView"])
            and not request["contentView"].startswith("REPLACE_"), "Supply the Satellite endpoint and view label")
    rhsm("identity")
    digest = hashlib.sha256(json.dumps(request, sort_keys=True).encode()).hexdigest()
    if path.exists():
        record = json.loads(path.read_text())
        require(record["request"] == digest and record["state"] in ("verify", "done")
                and current == target and pinned(target), "Inspect the previous transaction and release lock")
        if record["state"] == "done":
            return {"observation": "present", "changed": False, "reboot": False}
        require(record["reboot"] is None or re.fullmatch(r"[0-9a-f-]{36}", record["reboot"]),
                "Invalid pre-update boot ID")
        reboot = record["reboot"] == boot
        if operation != "verify":
            return {"observation": "partial", "changed": False, "reboot": reboot}
        require(not reboot, "Waiting for a new boot")
        solve(request, current)
        save(path, dict(record, state="done"))
        return {"changed": False}

    require(operation != "verify", "Missing update receipt")
    preflight(request)
    if operation == "observe":
        return {"observation": "absent", "changed": False}
    change_pin = not pinned(target)
    if change_pin:
        rhsm("release", "--set=" + target)
    require(pinned(target), "Cannot verify the release lock")
    pending = {"request": digest, "state": "pending"}
    changed = solve(request, current, lambda: save(path, pending))
    save(path, dict(pending, state="verify", reboot=boot if changed else None))
    return {"changed": change_pin or changed, "reboot": changed}


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["observe", "apply", "verify"]},
        "run": {"required": True},
        "request": {"required": True, "type": "dict"},
    })
    try:
        run = module.params["run"]
        require(re.fullmatch("[0-9a-f]{64}", run), "Invalid run identity")
        path = Path("/var/lib") / ("bootwright-rhel-update-" + run + ".json")
        boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
        require(re.fullmatch(r"[0-9a-f-]{36}", boot), "Missing boot identity")
        operation = module.params["operation"]
        if operation == "observe":
            result = update(operation, module.params["request"], path, boot)
        else:
            with open("/run/bootwright-rhel-update.lock", "a", encoding="utf-8") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                result = update(operation, module.params["request"], path, boot)
        module.exit_json(**result)
    except Refusal as error:
        module.fail_json(msg=str(error))
    except Exception:
        module.fail_json(msg="Cannot verify RHEL, Satellite or DNF state. Inspect the host and DNF history.")


if __name__ == "__main__":
    main()
