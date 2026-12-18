#!/usr/bin/python
"""One release-locked RHEL 9 DNF transaction on an enrolled Satellite host.

With reregisterFrom the host first moves from that server to the declared
Satellite: check the declared server with the bound CA alone, unregister,
trust the bound CA, point RHSM at the content host, register over the private
RHSM D-Bus API with the bound activation key and refresh the content.
"""

import base64
import configparser
import contextlib
import errno
import fcntl
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import select
import ssl
import stat
import subprocess
import tempfile
import termios
import time
from urllib.parse import urlsplit

RHSM_CONF = "/etc/rhsm/rhsm.conf"
CONSUMER = "/etc/pki/consumer/cert.pem"
CA_DIRECTORY = "/etc/rhsm/ca"
CA_NAME = "bootwright-satellite.pem"
ROOT = 0
HOST = re.compile(r"(?=.{1,253}$)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*")
SECRET = re.compile(r"[\x21-\x7e]{1,255}")
CERTIFICATE = re.compile(r"-----BEGIN CERTIFICATE-----\r?\n[A-Za-z0-9+/=\r\n \t]{1,65536}?\n-----END CERTIFICATE-----[ \t\r]*")
COLLISION = re.compile(r"The DMI UUID of this host \(.*\) matches other registered hosts")
TRUST_TEXT = ("CERTIFICATE_VERIFY_FAILED", "certificate verify failed")
UNAVAILABLE = ("ConnectionException", "ConnectionSetupException", "ConnectionOSErrorException", "ProxyException",
               "RemoteServerException", "RateLimitExceededException")
UNREGISTERED = " The host is unregistered from reregisterFrom. Correct the cause and run apply again to resume."
LOCK = "/run/bootwright-rhel-update.lock"
# The update lock's descriptor while this module holds it. Every child
# inherits it, so the lock lasts as long as any process this run started.
HELD = ()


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


# Matched against the command's own output, which never reaches the operator; the first match names the check.
SERVER_FAILURES = (
    (re.compile(r"proxy error|proxy authentication|proxy connection failed|http error \(407\b|\b407 - ", re.I),
     "Subscription Manager could not pass the proxy", "server-proxy"),
    (re.compile(r"certificate[_ ]verify[_ ]failed|ssl[_ ]?error|\bssl: |self[- ]signed certificate|"
                r"unable to get (local )?issuer certificate|certificate has expired|"
                r"server certificate verification failed", re.I),
     "Subscription Manager does not trust the Satellite certificate", "server-trust"),
    (re.compile(r"connection refused|error code 111|unable to reach the server|network error|timed out|timeout|"
                r"name or service not known|temporary failure in name resolution|no route to host|"
                r"network is unreachable|connection reset|could not resolve", re.I),
     "Subscription Manager could not reach the Satellite", "server-unreachable"),
)
LOGIN_FAILURES = (
    (re.compile(r"invalid (credentials|username or password)|unauthorized", re.I),
     "Satellite refused the login", "login-refused"),
    (re.compile(r"access denied|http error (code )?\(?403\b|\b403 - |forbidden|not authorized to|insufficient permissions",
                re.I),
     "Satellite denied the permission the login needs", "login-permission"),
)


# Subscription Manager exits 0 with this text when it cannot ask for the login.
CREDENTIALS_REQUIRED = re.compile(r"requires user credentials|required parameter in non-interactive mode", re.I)
PROMPTS = (re.compile(r"username:[ \t]*\Z", re.I), re.compile(r"password:[ \t]*\Z", re.I))
ESCAPE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]|\r")
SUBSCRIPTION_MANAGER = "/usr/sbin/subscription-manager"
RHSM_TIMEOUT = 120
OUTPUT_LIMIT = 1 << 20


def read_terminal(master, deadline):
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise subprocess.TimeoutExpired(SUBSCRIPTION_MANAGER, RHSM_TIMEOUT)
    if not select.select([master], [], [], remaining)[0]:
        return None
    try:
        return os.read(master, 65536)
    except OSError as exc:
        # The terminal reports EIO once the command and its children closed it.
        if exc.errno == errno.EIO:
            return b""
        raise


def prompted(argv, fields):
    """Run argv on a new pseudo-terminal and type the fields at its Username and Password prompts.

    The terminal is the child's controlling terminal, so getpass reads it as
    at a console. Echo stays off; the values never enter argv, the
    environment or the returned output, which starts after the last answer.
    """
    try:
        master, slave = os.openpty()
    except OSError as exc:
        raise Refusal("Cannot open a terminal for subscription-manager", "login") from exc
    secrets = [bytearray(value.encode() + b"\n") for value in fields]
    output = bytearray()
    process = None
    try:
        attributes = termios.tcgetattr(slave)
        attributes[3] &= ~(termios.ECHO | termios.ECHONL)
        termios.tcsetattr(slave, termios.TCSANOW, attributes)
        try:
            process = subprocess.Popen(argv, stdin=slave, stdout=slave, stderr=slave, start_new_session=True, pass_fds=HELD,
                                       preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0))
        finally:
            os.close(slave)
        deadline, answered, start = time.monotonic() + RHSM_TIMEOUT, 0, 0
        while True:
            chunk = read_terminal(master, deadline)
            if chunk == b"":
                break
            if chunk is None:
                continue
            output += chunk
            require(len(output) <= OUTPUT_LIMIT, "Subscription Manager wrote too much output", "login")
            pending = ESCAPE.sub("", output[start:].decode(errors="replace"))
            if answered < len(secrets) and PROMPTS[answered].search(pending):
                view = memoryview(secrets[answered])
                while view:
                    view = view[os.write(master, view):]
                answered, start = answered + 1, len(output)
            elif answered == len(secrets) and any(prompt.search(pending) for prompt in PROMPTS):
                raise Refusal("Subscription Manager asked for the login again", "login-prompt")
        returncode = process.wait(timeout=max(deadline - time.monotonic(), 0.1))
        text = ESCAPE.sub("", output[start:].decode(errors="replace"))
        if answered < len(secrets) and CREDENTIALS_REQUIRED.search(text):
            raise Refusal("Subscription Manager did not ask for the login on its terminal", "login-prompt")
        return subprocess.CompletedProcess(argv, returncode, text, "")
    except (OSError, subprocess.TimeoutExpired, termios.error) as exc:
        raise Refusal("Cannot run subscription-manager", "login") from exc
    finally:
        if process is not None and process.poll() is None:
            process.kill()
            process.wait()
        os.close(master)
        for buffer in (*secrets, output):
            buffer[:] = bytes(len(buffer))


def rhsm(*args, login=None):
    check = {"identity": "registration", "refresh": "assignment", "config": "registration-config",
             "unregister": "unregister"}.get(args[0], "release-query")
    if args[0] == "environments":
        check = {"--list-enabled": "enabled-query", "--list": "catalog-query"}.get(args[1], "assignment")
    argv = [SUBSCRIPTION_MANAGER, *args]
    if login is not None:
        require(args[:2] in (("environments", "--list"), ("environments", "--set")),
                "Unexpected Satellite authorization request", "authorization")
        fields = [login.get(part) for part in ("username", "password")]
        require(all(isinstance(value, str) and value and value.isprintable() and len(value) <= 1024
                    for value in fields), "Use single-line Satellite credentials", "authorization")
        # Subscription Manager refuses a login on a pipe: answer its prompts on a terminal.
        check = "login"
        result = prompted(argv, fields)
    else:
        try:
            result = subprocess.run(argv, stdin=subprocess.DEVNULL, start_new_session=True, pass_fds=HELD,
                                    capture_output=True, text=True, timeout=RHSM_TIMEOUT, check=False)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise Refusal("Cannot run subscription-manager", check) from exc
    text = result.stdout + result.stderr
    if args[0] == "environments" and check in ("catalog-query", "assignment") and CREDENTIALS_REQUIRED.search(text):
        raise Refusal("Satellite user credentials required", "authorization")
    if (check == "enabled-query" and result.returncode == os.EX_UNAVAILABLE
            and "Server does not support multi-environment operations." in text):
        raise Refusal("Satellite does not support environment assignment", "unsupported")
    if result.returncode != 0 or CREDENTIALS_REQUIRED.search(text):
        for pattern, message, failed in SERVER_FAILURES + (LOGIN_FAILURES if check == "login" else ()):
            if pattern.search(text):
                raise Refusal(message, failed)
        raise Refusal("Check Satellite registration and release availability", check)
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


def rhsm_config():
    config = configparser.ConfigParser(interpolation=None)
    try:
        config.read(RHSM_CONF)
    except configparser.Error as exc:
        raise Refusal("Verify the registered Satellite endpoint and TLS settings", "server") from exc
    return config


def server():
    config = rhsm_config()
    try:
        return (config.get("server", "hostname", fallback="").lower(), config.getint("server", "port", fallback=443),
                config.getboolean("server", "insecure", fallback=False))
    except (configparser.Error, ValueError) as exc:
        raise Refusal("Verify the registered Satellite endpoint and TLS settings", "server") from exc


def bypassed(host, exclusions):
    for entry in (item.strip().lower().lstrip(".") for item in exclusions.split(",")):
        if entry == "*" or entry and (host == entry or host.endswith("." + entry)):
            return True
    return False


def precheck(url, bundle):
    # Read-only proof before the irreversible unregister: the bound bundle
    # alone verifies the declared server, through the proxy RHSM would use.
    message = "The declared Satellite did not answer /rhsm/status over TLS verified by the bound CA bundle alone. Nothing changed."
    host, port = url.hostname, url.port or 443
    try:
        context = ssl.create_default_context(cadata=bundle.decode("ascii"))
    except (ssl.SSLError, ValueError) as exc:
        raise Refusal("The bound Satellite CA bundle holds no usable certificate. Nothing changed.",
                      "registration-precheck") from exc
    config = rhsm_config()
    proxy = config.get("server", "proxy_hostname", fallback="").strip()
    if proxy and bypassed(host, config.get("server", "no_proxy", fallback="")):
        proxy = ""
    try:
        if proxy:
            require(config.get("server", "proxy_scheme", fallback="http").strip() in ("", "http"),
                    "Only an http proxy in rhsm.conf is supported for re-registration. Nothing changed.",
                    "registration-precheck")
            headers = {}
            user = config.get("server", "proxy_user", fallback="")
            if user:
                token = (user + ":" + config.get("server", "proxy_password", fallback="")).encode()
                headers["Proxy-Authorization"] = "Basic " + base64.b64encode(token).decode("ascii")
            # RHSM leaves proxy_port empty for its default port.
            proxy_port = int(config.get("server", "proxy_port", fallback="").strip() or "3128")
            connection = http.client.HTTPSConnection(proxy, proxy_port, context=context, timeout=60)
            connection.set_tunnel(host, port, headers=headers)
        else:
            connection = http.client.HTTPSConnection(host, port, context=context, timeout=60)
    except ValueError as exc:
        raise Refusal("Verify the proxy settings in rhsm.conf. Nothing changed.", "registration-precheck") from exc
    try:
        connection.request("GET", "/rhsm/status", headers={"Accept": "application/json"})
        response = connection.getresponse()
        body = response.read(65537)
    except (OSError, http.client.HTTPException) as exc:
        raise Refusal(message, "registration-precheck") from exc
    finally:
        connection.close()
    try:
        status = json.loads(body) if len(body) <= 65536 else None
    except ValueError:
        status = None
    require(response.status == 200 and isinstance(status, dict), message, "registration-precheck")


def declared(url):
    return url.hostname, url.port or 443, False


def check_server(url):
    # Do not send the assignment credential to a different registered server.
    require(server() == declared(url), "Verify the registered Satellite endpoint and TLS settings", "server")


def consumer_present():
    try:
        status = os.lstat(CONSUMER)
    except FileNotFoundError:
        return False
    require(stat.S_ISREG(status.st_mode), "Inspect the consumer certificate of this host", "registration")
    return True


def former(request, url):
    value = request.get("reregisterFrom")
    if value is None or value == "":
        return None
    require(isinstance(value, str) and HOST.fullmatch(value.lower()) and value.lower() != url.hostname,
            "Name the earlier Subscription Manager server host in reregisterFrom", "registration-input")
    return value.lower()


def credentials(registration):
    message = "Bind the organization, activation key and Satellite CA bundle for re-registration"
    require(isinstance(registration, dict) and set(registration) == {"organization", "activationKey", "trust"}
            and all(isinstance(value, str) for value in registration.values()), message, "registration-input")
    organization, key = (registration[name].removesuffix("\n") for name in ("organization", "activationKey"))
    require(SECRET.fullmatch(organization) and SECRET.fullmatch(key),
            "Use single-line organization and activation key values", "registration-input")
    bundle = registration["trust"]
    blocks = CERTIFICATE.findall(bundle)
    require(len(bundle) <= 65536 and 1 <= len(blocks) <= 32 and not CERTIFICATE.sub("", bundle).strip(),
            "Supply 1 to 32 PEM certificates in the Satellite CA bundle", "registration-input")
    return organization, key, bundle.encode("ascii")


def publish_trust(bundle):
    # Same root-only CA file as the installed-machine registration (OS-29).
    try:
        parent = os.open(CA_DIRECTORY, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    except OSError as exc:
        raise Refusal("Make /etc/rhsm/ca a directory that only root can write", "registration-trust-path") from exc
    temporary = "." + CA_NAME + ".tmp"
    try:
        status = os.fstat(parent)
        require(status.st_uid == ROOT and not status.st_mode & 0o022,
                "Make /etc/rhsm/ca a directory that only root can write", "registration-trust-path")
        try:
            os.unlink(temporary, dir_fd=parent)
        except FileNotFoundError:
            pass
        descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o644,
                             dir_fd=parent)
        try:
            os.fchmod(descriptor, 0o644)
            view = memoryview(bundle)
            while view:
                view = view[os.write(descriptor, view):]
            os.fsync(descriptor)
        finally:
            os.close(descriptor)
        os.replace(temporary, CA_NAME, src_dir_fd=parent, dst_dir_fd=parent)
        os.fsync(parent)
    finally:
        os.close(parent)


def classify(error):
    # Match the service text, never carry it.
    name = error.get_dbus_name() or ""
    message = error.get_dbus_message()
    text, exception = (message if isinstance(message, str) else ""), ""
    try:
        parsed = json.loads(text)
    except ValueError:
        parsed = None
    if isinstance(parsed, dict):
        text = parsed.get("message") if isinstance(parsed.get("message"), str) else ""
        exception = parsed.get("exception") if isinstance(parsed.get("exception"), str) else ""
    if exception == "SSLCertVerificationError" or any(marker in text for marker in TRUST_TEXT):
        return Refusal("Subscription Manager failed TLS verification of the declared Satellite with the CA files in "
                       "/etc/rhsm/ca, which include the bound bundle." + UNREGISTERED, "registration-trust")
    if COLLISION.search(text):
        return Refusal("Satellite holds another host with this machine's DMI UUID." + UNREGISTERED,
                       "registration-collision")
    if exception in UNAVAILABLE or name.startswith("org.freedesktop.DBus.Error."):
        return Refusal("Subscription Manager could not reach the declared Satellite." + UNREGISTERED,
                       "registration-unavailable")
    return Refusal("The declared Satellite refused the activation key registration." + UNREGISTERED,
                   "registration-refused")


def quietly(action):
    try:
        action()
    except Exception:  # pylint: disable=broad-exception-caught
        pass


def register(organization, key, url):
    # The private registration bus keeps both values out of argv and logs.
    # The connection options fix the server instead of the service's cached configuration.
    try:
        import dbus
        import dbus.connection
        import dbus.exceptions
    except ImportError as exc:
        raise Refusal("Missing the system D-Bus bindings of Subscription Manager." + UNREGISTERED,
                      "registration-unavailable") from exc
    try:
        bus = dbus.SystemBus()
        broker = dbus.Interface(bus.get_object("com.redhat.RHSM1", "/com/redhat/RHSM1/RegisterServer"),
                                "com.redhat.RHSM1.RegisterServer")
        address = broker.Start("", timeout=300)
    except dbus.exceptions.DBusException as error:
        raise classify(error) from None
    private = None
    try:
        private = dbus.connection.Connection(address)
        call = dbus.Interface(private.get_object(None, "/com/redhat/RHSM1/Register", introspect=False),
                              "com.redhat.RHSM1.Register")
        connection = {"host": url.hostname, "port": str(url.port or 443), "handler": "/rhsm"}
        reply = call.RegisterWithActivationKeys(organization, dbus.Array([key], signature="s"),
                                                dbus.Dictionary({}, signature="sv"),
                                                dbus.Dictionary(connection, signature="sv"), "", timeout=300)
    except dbus.exceptions.DBusException as error:
        raise classify(error) from None
    finally:
        if private is not None:
            quietly(private.close)
        quietly(lambda: broker.Stop("", timeout=300))
    try:
        consumer = json.loads(str(reply)).get("uuid")
    except (ValueError, AttributeError):
        consumer = None
    require(isinstance(consumer, str) and re.fullmatch(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", consumer),
            "Cannot read the new consumer. Run subscription-manager identity as root.", "registration")
    return consumer


def consumer_of(identity):
    matches = re.findall(r"^system identity:[ \t]*(\S+)[ \t]*$", identity, re.MULTILINE)
    return matches[0] if len(matches) == 1 else None


def reregister(operation, request, url, path, registration=None, bound=False):
    """Move a registration on reregisterFrom to the contentBaseURL host (OS-67).

    Returns None when nothing is pending, "moved" after apply registered
    the host, or the observation of a pending move. Never registers a host
    that has no earlier registration on reregisterFrom.
    """
    previous = former(request, url)
    if previous is None:
        return None
    present = consumer_present()
    current = server()
    record = receipt(path)
    state = None if record is None else record["state"]
    require(state in (None, "unregister", "register", "registered"), "Inspect the malformed re-registration receipt",
            "receipt")
    if present and current == declared(url):
        if state in ("unregister", "register") and operation == "apply":
            refresh()
            save(path, dict(record, state="registered"))
        return None
    if state == "registered":
        # The host left the declared server after a completed move. Only a
        # return to reregisterFrom is a new move; the plan asks again.
        require(present and current[0] == previous and not current[2],
                "The host left the declared Satellite after Bootwright moved it and is not registered to reregisterFrom",
                "registration-left")
        record = None
    if record is None:
        require(present or current[0] == previous,
                "Bootwright never registers a host without an earlier registration on reregisterFrom", "registration")
    if record is None or present:
        require(current[0] == previous and not current[2],
                "The host is registered to neither reregisterFrom nor contentBaseURL", "registration-server")
    if operation in ("probe", "observe"):
        require(bound, "Bind the organization, activation key and Satellite CA bundle for re-registration",
                "registration-input")
        return "partial" if record is not None else "absent"
    require(operation == "apply", "The host is not registered to the declared Satellite", "registration")
    organization, key, bundle = credentials(registration)
    require(not any(Path("/var/lib/ceph").glob("*/mon.*")), "Coordinate maintenance of an existing Ceph monitor", "monitor")
    precheck(url, bundle)
    # An interrupted move may resume toward a changed destination: the plan asked again.
    move = {"from": previous, "to": [url.hostname, url.port or 443]}
    save(path, dict(move, state="unregister"))
    if present:
        try:
            rhsm("unregister")
        except Refusal as exc:
            raise Refusal("The host is still registered to reregisterFrom. Make that server reachable, or run "
                          "subscription-manager clean as root, then run apply again.", "unregister") from exc
        require(not consumer_present(), "The earlier registration remains. Inspect subscription-manager identity.",
                "unregister")
    try:
        publish_trust(bundle)
        rhsm("config", "--server.hostname=" + url.hostname, "--server.port=" + str(url.port or 443),
             "--server.prefix=/rhsm", "--server.insecure=0", "--rhsm.baseurl=" + request["contentBaseURL"],
             "--rhsm.repo_ca_cert=" + CA_DIRECTORY + "/" + CA_NAME)
    except Refusal as exc:
        raise Refusal(str(exc) + UNREGISTERED, exc.check) from exc
    except OSError as exc:
        raise Refusal("Cannot write the Satellite CA bundle." + UNREGISTERED, "registration-trust-path") from exc
    require(server() == declared(url), "Subscription Manager does not name the declared Satellite." + UNREGISTERED,
            "registration-config")
    save(path, dict(move, state="register"))
    consumer = register(organization, key, url)
    require(consumer_present() and consumer_of(rhsm("identity")) == consumer and server() == declared(url),
            "Cannot verify the new registration. Run subscription-manager identity as root.", "registration")
    refresh()
    save(path, dict(move, state="registered", consumer=consumer))
    return "moved"


def refresh():
    # Fetch the content certificates now instead of waiting for rhsmcertd.
    try:
        rhsm("refresh")
    except Refusal as exc:
        raise Refusal("The host is registered to the declared Satellite but its content did not refresh. "
                      "Run apply again.", "registration-refresh") from exc


def receipt(path):
    if not path.exists():
        return None
    try:
        record = json.loads(path.read_text())
    except (OSError, ValueError) as exc:
        raise Refusal("Inspect the unreadable receipt", "receipt") from exc
    require(isinstance(record, dict) and isinstance(record.get("state"), str), "Inspect the malformed receipt", "receipt")
    return record


def update(operation, request, path, boot, login=None, registration=None, bound=False):
    target = request["release"]
    current = installed()
    check_release(current, target, request["allowEarlierMinor"])
    url = content_url(request["contentBaseURL"], "endpoint")
    require(re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", request["contentView"])
            and not request["contentView"].startswith("REPLACE_"), "Supply the Satellite endpoint and view label", "endpoint")
    environment = request.get("lifecycleEnvironment")
    require(environment is None or (re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]*", environment)
                                    and not environment.startswith("REPLACE_")),
            "Invalid lifecycle environment", "environments")
    moved = reregister(operation, request, url, path.with_suffix(".registration.json"), registration, bound)
    if moved == "absent" or moved == "partial":
        if operation == "probe":
            return {"changed": False, "needs_login": environment is not None, "needs_registration": True}
        return {"observation": moved, "changed": False}
    identity = rhsm("identity")
    before = assignment(identity) if environment else None
    desired = (environment, request["contentView"])
    switch = before is not None and before[2:] != desired
    if operation == "probe":
        if switch:
            check_server(url)
        return {"changed": False, "needs_login": switch}
    # Bind the receipt to the consumer it updated, not to the consent that moved it.
    consumer = consumer_of(identity)
    stable = {name: value for name, value in request.items() if name != "reregisterFrom"}
    proof = (stable, before[:2] if before else consumer)
    digest = hashlib.sha256(json.dumps(proof, sort_keys=True).encode()).hexdigest()
    record = receipt(path)
    require(record is None or isinstance(record.get("request"), str), "Inspect the malformed receipt", "receipt")
    if record is not None and record["state"] == "done" and record.get("consumer") != consumer:
        # A later registration move: the finished update proves nothing about this consumer.
        record = None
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
            save(path, {"request": digest, "state": "assign", "previous": before[2:], "consumer": consumer})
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
        save(path, {"request": digest, "state": "assigned", "consumer": consumer})
    preflight(request)
    if operation == "observe":
        return {"observation": "partial" if record else "absent", "changed": False}
    change_pin = not pinned(target)
    if change_pin:
        rhsm("release", "--set=" + target)
    require(pinned(target), "Cannot verify the release lock")
    pending = {"request": digest, "state": "pending", "consumer": consumer}
    changed = solve(request, current, lambda: save(path, pending))
    save(path, dict(pending, state="verify", reboot=boot if changed else None))
    return {"changed": moved == "moved" or switch or change_pin or changed, "reboot": changed}


@contextlib.contextmanager
def exclusive(path):
    """Hold the host's update lock for one module run.

    An observer answers only while it holds the lock, so a module whose SSH
    session died and that still resolves, downloads or commits keeps the step
    unknown instead of reading absent (SAFETY-39). The lock is never waited
    for and never broken. Every child this run starts inherits the locked
    descriptor, so a subscription-manager that outlives the module keeps the
    lock held too.
    """
    global HELD
    with open(path, "a", encoding="utf-8") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise Refusal("An earlier rhel-update module still runs on this host", "running") from exc
        HELD = (lock.fileno(),)
        try:
            yield
        finally:
            HELD = ()


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["probe", "observe", "apply", "verify"]},
        "run": {"required": True},
        "request": {"required": True, "type": "dict"},
        "login": {"type": "dict", "no_log": True},
        "registration": {"type": "dict", "no_log": True},
        "bound": {"type": "bool", "default": False},
    })
    try:
        run = module.params["run"]
        require(re.fullmatch("[0-9a-f]{64}", run), "Invalid run identity")
        path = Path("/var/lib") / ("bootwright-rhel-update-" + run + ".json")
        boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
        require(re.fullmatch(r"[0-9a-f-]{36}", boot), "Missing boot identity")
        operation = module.params["operation"]
        arguments = (operation, module.params["request"], path, boot, module.params.get("login"),
                     module.params.get("registration"), module.params["bound"])
        if operation == "probe":
            result = update(*arguments)
        else:
            with exclusive(LOCK):
                result = update(*arguments)
        module.exit_json(**result)
    except Exception as error:
        if module.params["operation"] in ("observe", "probe"):
            check = error.check if isinstance(error, Refusal) else "update"
            if module.params["operation"] == "observe" and module.params.get("login") is None and check == "authorization":
                module.exit_json(observation="credentials:satellite", changed=False)
            if module.params["operation"] == "observe" and module.params.get("login") is not None and check == "login-refused":
                module.exit_json(observation="credentials-refused:satellite", changed=False)
            module.exit_json(observation=qualified(check, error), changed=False)
        if isinstance(error, Refusal):
            module.fail_json(msg=str(error))
        module.fail_json(msg="Cannot verify RHEL, Satellite or DNF state. Inspect the host and DNF history.")


if __name__ == "__main__":
    main()
