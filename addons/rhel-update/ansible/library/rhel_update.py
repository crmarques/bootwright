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

    def __init__(self, message, check="update", detail=None):
        super().__init__(message)
        self.check = check
        self.detail = detail


def require(condition, message, check="update"):
    if not condition:
        raise Refusal(message, check)


def check_release(current, target, earlier):
    for value in (current, target):
        require(isinstance(value, str) and re.fullmatch(r"9\.(0|[1-9][0-9]?)", value),
                "An exact RHEL 9 minor is required", "release")
    require(current == target or (earlier is True and int(current[2:]) < int(target[2:])),
            "The installed release is outside the allowed upgrade range", "release")


REPOSITORY_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}")
ORIGIN = re.compile(r"https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*"
                    r"(?::[1-9][0-9]{0,4})?")
ORIGIN_CHECKS = ("repo-host", "repo-port", "repo-path")


def origin(url):
    port = url.port or 443
    return "https://" + url.hostname + ("" if port == 443 else ":" + str(port))


def mismatch(repo, actual, expected, message, check):
    # Only a validated repository ID and two bare origins ever leave the host.
    found, wanted = origin(actual), origin(expected)
    valid = (isinstance(repo.id, str) and REPOSITORY_ID.fullmatch(repo.id)
             and all(ORIGIN.fullmatch(item) and len(item) <= 8 + 253 + 6 for item in (found, wanted)))
    raise Refusal(message, check, {"repository": repo.id, "found": found, "expected": wanted} if valid else None)


def qualified(check, failure):
    detail = failure.detail if check in ORIGIN_CHECKS and isinstance(failure, Refusal) else None
    if not detail:
        return "unknown:" + check
    return "unknown:" + check + "".join(" %s=%s" % (key, detail[key]) for key in ("repository", "found", "expected"))


def content_url(value, check):
    message = "Expected a verified Satellite HTTPS content URL"
    require(isinstance(value, str) and re.fullmatch(r"[!-~]+", value)
            and not any(c in value for c in ("?", "#", "\\")), message, check)
    try:
        url = urlsplit(value)
        valid = (url.scheme == "https" and url.hostname and url.username is None
                 and not url.netloc.endswith(":") and url.port != 0 and "%" not in url.netloc)
    except ValueError as exc:
        raise Refusal(message, check) from exc
    require(valid, message, check)
    return url


def source(repo, url, view):
    require(repo.repofile == "/etc/yum.repos.d/redhat.repo" and repo.sslverify and repo.gpgcheck
            and repo.sslclientcert and repo.sslclientkey and not repo.metalink and not repo.mirrorlist
            and len(repo.baseurl) == 1, "Expected a signed, TLS-verified subscription repository", "repo-trust")
    expected = content_url(url, "endpoint")
    actual = content_url(repo.baseurl[0], "repo-url")
    if actual.hostname != expected.hostname:
        mismatch(repo, actual, expected, "Unexpected Satellite repository host", "repo-host")
    if (actual.port or 443) != (expected.port or 443):
        mismatch(repo, actual, expected, "Unexpected Satellite repository port", "repo-port")
    prefix = expected.path.rstrip("/") + "/"
    if not actual.path.startswith(prefix):
        mismatch(repo, actual, expected, "Unexpected Satellite content path", "repo-path")
    parts = actual.path[len(prefix):].rstrip("/").split("/")
    require(len(parts) > 3 and parts[2] == view and
            all(re.fullmatch(r"[A-Za-z0-9_+-][A-Za-z0-9_.+-]*", part) for part in parts),
            "Check the enrolled Satellite content view and repository path", "view")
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


def rhsm(*args, login=None):
    check = {"identity": "registration", "refresh": "assignment"}.get(args[0], "release-query")
    if args[0] == "environments":
        check = {"--list-enabled": "enabled-query", "--list": "catalog-query"}.get(args[1], "assignment")
    transport = {"stdin": subprocess.DEVNULL}
    if login is not None:
        require(args[:2] in (("environments", "--list"), ("environments", "--set")),
                "Unexpected Satellite authorization request", "authorization")
        fields = [login.get(part) for part in ("username", "password")]
        require(all(isinstance(value, str) and value and value.isprintable() for value in fields),
                "Use single-line Satellite credentials", "authorization")
        # Detach from any controlling terminal so getpass reads the private pipe.
        transport = {"input": "\n".join(fields) + "\n"}
        check = "login"
    try:
        result = subprocess.run(["/usr/sbin/subscription-manager", *args], **transport, start_new_session=True,
                                capture_output=True, text=True, timeout=120, check=False)
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise Refusal("Cannot run subscription-manager", check) from exc
    if (check == "catalog-query" and result.returncode != 0
            and "This operation requires user credentials" in result.stdout + result.stderr):
        raise Refusal("Satellite user credentials required", "authorization")
    if (check == "enabled-query" and result.returncode == os.EX_UNAVAILABLE
            and "Server does not support multi-environment operations." in result.stdout + result.stderr):
        raise Refusal("Satellite does not support environment assignment", "unsupported")
    require(result.returncode == 0, "Check Satellite registration and release availability", check)
    return result.stdout.strip()


def installed():
    info = configparser.ConfigParser(interpolation=None)
    info.read_string("[os]\n" + Path("/etc/os-release").read_text())
    require(info["os"]["ID"].strip('"') == "rhel", "Expected Red Hat Enterprise Linux", "release")
    return info["os"]["VERSION_ID"].strip('"')


def repositories(base, request):
    ids = request.get("repositories")
    if ids is not None:
        require(isinstance(ids, list) and ids and all(isinstance(item, str) for item in ids)
                and len(set(ids)) == len(ids), "Supply distinct enabled repository IDs", "repositories")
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
            "Enable the selected repositories in one Satellite environment", "repositories")
    if request.get("lifecycleEnvironment"):
        bound = assignment(rhsm("identity"))
        require(next(iter(origins)) == bound[1:3] and bound[2:] == (request["lifecycleEnvironment"], request["contentView"]),
                "Check the repository organization and lifecycle environment", "view")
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


def assignment(identity):
    def field(label):
        matches = re.findall(r"^" + label + r":[ \t]*(.+)$", identity, re.MULTILINE)
        require(len(matches) == 1, "Missing Satellite identity", "assignment")
        return matches[0].strip()

    consumer = field("system identity")
    org = field("org ID")
    parts = field("environment name").split("/")
    require(re.fullmatch(r"[0-9a-fA-F-]{36}", consumer) and len(parts) == 2
            and all(re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", item) for item in (org, *parts)),
            "Expected one lifecycle environment and content view", "environments")
    return consumer, org, *parts


def environments(option, **authorization):
    return [line.split(":", 1)[1].strip() for line in rhsm("environments", option, **authorization).splitlines()
            if line.lstrip().startswith("Name:")]


def check_assignment(before, destination, *, changing=False):
    try:
        enabled = environments("--list-enabled")
    except Refusal as failure:
        # A single-environment server cannot list enabled views or perform
        # --set. Only verify an already assigned host, never authorize a move.
        if failure.check != "unsupported" or changing or before[2:] != destination:
            raise
    else:
        require(len(enabled) == 1, "Expected one enabled content view", "environments")
        require(enabled[0] == "/".join(destination), "Unexpected enabled content view", "assignment")
    require(assignment(rhsm("identity")) == (*before[:2], *destination),
            "Cannot verify the assigned content view", "assignment")


def preflight(request, check_minor=True):
    try:
        import dnf
    except ImportError as exc:
        raise Refusal("Missing system DNF bindings", "dnf") from exc

    target = request["release"]
    require(not any(Path("/var/lib/ceph").glob("*/mon.*")), "Coordinate maintenance of an existing Ceph monitor", "monitor")
    if check_minor:
        offered = rhsm("release", "--list").splitlines()
        require(target in {line.strip() for line in offered}, "Satellite does not offer this release pin", "not-offered")
    # Inspect the enrolled sources before changing the persistent release lock.
    try:
        with dnf.Base() as base:
            configure(base, target)
            base.read_all_repos()
            repositories(base, request)
    except Refusal:
        raise
    except Exception as exc:
        raise Refusal("Cannot inspect DNF repositories", "dnf") from exc


def check_server(url):
    # Do not send the assignment credential to a different registered server.
    config = configparser.ConfigParser(interpolation=None)
    config.read("/etc/rhsm/rhsm.conf")
    require(config.get("server", "hostname", fallback="").lower() == url.hostname
            and config.getint("server", "port", fallback=443) == (url.port or 443)
            and not config.getboolean("server", "insecure", fallback=False),
            "Verify the registered Satellite endpoint and TLS settings", "server")


def update(operation, request, path, boot, login=None):
    target = request["release"]
    current = installed()
    check_release(current, target, request["allowEarlierMinor"])
    url = content_url(request["contentBaseURL"], "endpoint")
    require(re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", request["contentView"])
            and not request["contentView"].startswith("REPLACE_"), "Supply the Satellite endpoint and view label", "endpoint")
    identity = rhsm("identity")
    environment = request.get("lifecycleEnvironment")
    require(environment is None or (re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", environment)
                                    and not environment.startswith("REPLACE_")),
            "Invalid lifecycle environment", "environments")
    before = assignment(identity) if environment else None
    desired = (environment, request["contentView"])
    switch = before is not None and before[2:] != desired
    if operation == "probe":
        if switch:
            check_server(url)
        return {"changed": False, "needs_login": switch}
    proof = (request, before[:2]) if before else request
    digest = hashlib.sha256(json.dumps(proof, sort_keys=True).encode()).hexdigest()
    record = json.loads(path.read_text()) if path.exists() else None
    assigning = record is not None and record.get("state") == "assign"
    if before and not switch:
        check_assignment(before, desired)
    if assigning:
        require(before and record["request"] == digest and before[2:] in (tuple(record["previous"]), desired),
                "Inspect the interrupted view assignment", "receipt")
    elif record is not None and record.get("state") == "assigned":
        require(before and not switch and record["request"] == digest,
                "The refreshed assignment changed", "receipt")
    elif record is not None:
        require(not switch, "The assigned view changed after the update", "assignment")
        require(record["request"] == digest and record["state"] in ("verify", "done")
                and current == target and pinned(target), "Inspect the previous transaction and release lock", "receipt")
        if record["state"] == "done":
            return {"observation": "present", "changed": False, "reboot": False}
        require(record["reboot"] is None or re.fullmatch(r"[0-9a-f-]{36}", record["reboot"]),
                "Invalid pre-update boot ID", "receipt")
        reboot = record["reboot"] == boot
        if operation != "verify":
            return {"observation": "partial", "changed": False, "reboot": reboot}
        require(not reboot, "Waiting for a new boot")
        solve(request, current)
        save(path, dict(record, state="done"))
        return {"changed": False}

    require(operation != "verify", "Missing update receipt")
    if switch:
        # Only the target view needs to offer the requested minor. Verify
        # the current signed source and the full replacement list first.
        check_assignment(before, before[2:], changing=True)
        destination = "/".join(desired)
        authorization = {}
        preflight(dict(request, lifecycleEnvironment=before[2], contentView=before[3]), check_minor=False)
        if login is not None:
            check_server(url)
            authorization["login"] = login
        require(environments("--list", **authorization).count(destination) == 1,
                "Requested environment and view unavailable", "view-unavailable")
        if operation == "apply":
            save(path, {"request": digest, "state": "assign", "previous": before[2:]})
            check_assignment(before, before[2:], changing=True)
            if login is not None:
                check_server(url)
            rhsm("environments", "--set", destination, **authorization)
    if switch or assigning:
        if operation == "observe":
            # A lost reply may leave stale local entitlements until refresh.
            return {"observation": "partial" if assigning else "absent", "changed": False}
        rhsm("refresh")
        check_assignment(before, desired, changing=True)
        save(path, {"request": digest, "state": "assigned"})
    preflight(request)
    if operation == "observe":
        return {"observation": "partial" if record else "absent", "changed": False}
    change_pin = not pinned(target)
    if change_pin:
        rhsm("release", "--set=" + target)
    require(pinned(target), "Cannot verify the release lock")
    pending = {"request": digest, "state": "pending"}
    changed = solve(request, current, lambda: save(path, pending))
    save(path, dict(pending, state="verify", reboot=boot if changed else None))
    return {"changed": switch or change_pin or changed, "reboot": changed}


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["probe", "observe", "apply", "verify"]},
        "run": {"required": True},
        "request": {"required": True, "type": "dict"},
        "login": {"type": "dict", "no_log": True},
    })
    try:
        run = module.params["run"]
        require(re.fullmatch("[0-9a-f]{64}", run), "Invalid run identity")
        path = Path("/var/lib") / ("bootwright-rhel-update-" + run + ".json")
        boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
        require(re.fullmatch(r"[0-9a-f-]{36}", boot), "Missing boot identity")
        operation = module.params["operation"]
        if operation in ("observe", "probe"):
            result = update(operation, module.params["request"], path, boot, module.params.get("login"))
        else:
            with open("/run/bootwright-rhel-update.lock", "a", encoding="utf-8") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                result = update(operation, module.params["request"], path, boot, module.params.get("login"))
        module.exit_json(**result)
    except Exception as error:
        if module.params["operation"] in ("observe", "probe"):
            check = error.check if isinstance(error, Refusal) else "update"
            if check == "authorization" and module.params["operation"] == "observe" and module.params.get("login") is None:
                module.exit_json(observation="credentials:satellite", changed=False)
            module.exit_json(observation=qualified(check, error), changed=False)
        if isinstance(error, Refusal):
            module.fail_json(msg=str(error))
        module.fail_json(msg="Cannot verify RHEL, Satellite or DNF state. Inspect the host and DNF history.")


if __name__ == "__main__":
    main()
