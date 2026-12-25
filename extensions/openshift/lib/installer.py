"""The agent-based installer: its version, the boot image, its state, and its two waits.

Its folder holds the login of the administrator and the pull secret. While it builds the image, the folder is on
disk, only for `root` and only until the image is made: the images of several clusters would fill the memory
(CALLS-26). The waits need no image, so theirs is in `call.private`.
"""

import collections
import http.client
import json
import os
import re
import time

from bootwright import run
from bootwright.call import Failure, pause, write_private
from lib import documents

FIPS = "/proc/sys/crypto/fips_enabled"
IMAGE = "agent.x86_64.iso"
STATE = ".openshift_install_state.json"
LOGIN = "auth/kubeconfig"
PASSWORD = "auth/kubeadmin-password"

# Seconds (OPENSHIFT-141).
BUILD, BOOTSTRAP, INSTALL, AGAIN = 3600, 5400, 5400, 30

# The installer says one of these when it did not find the base image in the release (OPENSHIFT-137).
FROM_INTERNET = ("Downloading base ISO", "Failed to extract base ISO from release payload")
ONLY_TIME = re.compile("bootstrap process timed out|failed to progress after all hosts available"
                       "|failed to prepare cluster installation|failed to initialize the cluster"
                       "|timed out waiting for the condition")
FINAL = re.compile("has hosts in error|updated status from [a-z-]+ to error(?![-a-z])")
MESSAGE = re.compile(r'level=(\w+) msg=(?:"((?:[^"\\]|\\.)*)"|(.*))')

# The service on the rendezvous host that checks and installs the members.
PORT, HOSTS = 8090, "/api/assisted-install/v2/clusters?with_hosts=true"


class Installer(run.Process):
    """One run of `openshift-install`. Its messages become steps. `look` runs every 10 seconds and can end it."""

    def __init__(self, call, arguments, folder, limit, environment, look=None):
        argv = [program(call), *arguments, "--dir", folder, "--log-level", "info"]
        super().__init__(argv, None, max(0, min(limit, call.remaining())), "openshift-install", environment)
        self.call, self.look, self.next = call, look, 0
        self.code, self.final, self.messages = None, False, collections.deque(maxlen=200)

    def line(self, stream, text):
        # The last message of a good install holds the password of the administrator.
        if "and password:" in text:
            return
        super().line(stream, text)
        found = MESSAGE.search(text)
        if found:
            text = re.sub(r"\\(.)", lambda one: " " if one.group(1) in "nt" else one.group(1),
                          found.group(2) or found.group(3) or "")
            if not self.messages or self.messages[-1] != (found.group(1), text):
                self.messages.append((found.group(1), text))
                self.call.step(text)
            self.final = self.final or bool(FINAL.search(text))

    def check(self):
        super().check()
        if self.final:
            raise Failure("openshift.install-failed", "A member is in error.")
        if self.look and time.monotonic() > self.next:
            self.next = time.monotonic() + 10
            self.look()

    def run(self):
        """Whether it did its work. It did not when its time was over or a member is in error."""
        try:
            self.code = self.finish().code
        except Failure as failure:
            if failure.code not in ("calls.time-limit", "openshift.install-failed"):
                raise
        return self.code == 0 and not self.final

    def reason(self):
        """What it said about its end: that of a member first, then its last error, then its last words."""
        texts = [text for _, text in self.messages if FINAL.search(text)][:1]
        texts += [text for level, text in reversed(self.messages) if level in ("fatal", "error")][:1]
        texts += [text for _, text in reversed(self.messages)] + self.tail().splitlines()[-1:] + [
            "it gave no message"]
        if not self.final and self.code is None:
            texts[0] = "its time of %d minutes was over. It said last: %s" % (self.timeout // 60, texts[0])
        return texts[0].rstrip(".")


def environment(call, proxy):
    """Its `oc` comes first in `PATH` (OPENSHIFT-137). Only the build uses the proxy of the cluster: the members
    are reached directly (NETWORKS-44)."""
    tools = os.path.join(call.work, "tools")
    if not os.path.isdir(tools):
        os.mkdir(tools)
        os.symlink(call.tool("oc"), os.path.join(tools, "oc"))
    found = {"PATH": tools + ":" + os.environ["PATH"]}
    for name, field in (("HTTP_PROXY", "httpProxy"), ("HTTPS_PROXY", "httpsProxy"), ("NO_PROXY", "noProxy")):
        found[name] = found[name.lower()] = proxy.get(field, "")
    return found


def program(call):
    return call.tool("openshift-install-fips" if documents.fips(call) else "openshift-install")


def release_image(call):
    """Proves that the installer is that of the release and can run here. It gives the image of the release."""
    if documents.fips(call):
        with open(FIPS, encoding="ascii") as stream:
            if stream.read().strip() != "1":
                raise Failure("openshift.controller-not-fips",
                              "The kernel of the controller is not in FIPS mode, and %s needs it." % call.unit)
    lines = run.command([program(call), "version"], timeout=60, env=environment(call, {})).out.splitlines()
    if not lines or lines[0].split()[-1] != call.spec["version"]:
        raise Failure("openshift.installer-version-mismatch",
                      "`%s` is the installer of `%s`, and %s has the version %s." % (
            program(call), lines[0] if lines else "no release", call.unit, call.spec["version"]))
    return next(line.split()[-1] for line in lines if line.startswith("release image "))


def build(call, folder):
    """Makes the boot image in this private folder (OPENSHIFT-140)."""
    for name, content in documents.files(call).items():
        os.makedirs(os.path.dirname(os.path.join(folder, name)), mode=0o700, exist_ok=True)
        write_private(os.path.join(folder, name), content)
    end = time.monotonic() + BUILD
    steps = [("cluster-manifests", encrypt)] if documents.encrypted(call) else []
    for target, then in steps + [("image", from_release)]:
        started = Installer(call, ["agent", "create", target], folder, end - time.monotonic(),
                            environment(call, documents.proxy(call)))
        if not started.run():
            raise Failure("openshift.install-failed", "The boot image of %s was not made: %s."
                          % (call.unit, started.reason()), started.tail())
        then(folder)


def encrypt(folder):
    """Adds the disk encryption to the manifest of the installer, whose only `spec` starts a line."""
    file = os.path.join(folder, "cluster-manifests/agent-cluster-install.yaml")
    with open(file, encoding="utf-8") as stream:
        text = stream.read()
    if (text.count("\nspec:\n  ") != 1 or "\nkind: AgentClusterInstall\n" not in text
            or "\n  diskEncryption:" in text):
        raise Failure("openshift.install-failed",
                      "The installer wrote an `agent-cluster-install.yaml` of an unknown form.")
    write_private(file, text.replace("\nspec:\n",
                                     "\nspec:\n  diskEncryption:\n    enableOn: all\n    mode: tpmv2\n"))


def from_release(folder):
    with open(os.path.join(folder, ".openshift_install.log"), encoding="utf-8", errors="replace") as stream:
        log = stream.read()
    if any(text in log for text in FROM_INTERNET):
        raise Failure("openshift.install-failed", "The installer did not get its base image from the release. "
                      "Check the registries of the cluster and their logins in the pull secret.")


def image(machine):
    return machine + ".iso"


def save(call, folder):
    """Gives the logins and the state (OPENSHIFT-16). Only with them the running members can be reached."""
    kept = {}
    for name in (STATE, LOGIN, PASSWORD):
        with open(os.path.join(folder, name), encoding="utf-8") as stream:
            kept[name] = stream.read()
    call.output_secret("kubeadmin-password", {"username": "kubeadmin", "password": kept[PASSWORD].strip()})
    call.output_secret("installer-state", json.dumps(kept))
    call.output_secret("kubeconfig", whole(kept[LOGIN]))


def whole(kubeconfig):
    """The installer leaves out what kind of document this is until its first wait ends."""
    known = re.search("^kind:", kubeconfig, re.MULTILINE)
    return kubeconfig if known else "apiVersion: v1\nkind: Config\n" + kubeconfig


def restore(call):
    """Fills a new folder from `installer-state` and gives it with the content."""
    with open(call.record["installer-state"], encoding="utf-8") as stream:
        kept = json.load(stream)
    folder = os.path.join(call.private, "install")
    os.makedirs(os.path.join(folder, "auth"), mode=0o700)
    for name, content in kept.items():
        write_private(os.path.join(folder, name), content)
    return folder, kept


def wait_for(call, folder, milestone, budget, look):
    """Runs one wait of the installer, again and again while only its own time was over (OPENSHIFT-141). It gives
    `None`, or the reason why the install stopped."""
    end = time.monotonic() + min(budget, call.remaining())
    while True:
        started = Installer(call, ["agent", "wait-for", milestone], folder, end - time.monotonic(),
                            environment(call, {}), look)
        if started.run():
            return None
        ended = started.code is not None and not started.final
        only_time = ended and any(ONLY_TIME.search(text) for _, text in started.messages)
        if not only_time or time.monotonic() + AGAIN > end:
            return started.reason()
        pause(AGAIN)


def hosts(kept, address):
    """What the service on the rendezvous host knows about each member, or `None` when it gives no answer. The
    installer asks it in the same way: over plain HTTP, with this token."""
    connection = http.client.HTTPConnection(address, PORT, timeout=10)
    try:
        token = json.loads(kept[STATE])["*gencrypto.AuthConfig"]["WatcherAuthToken"]
        connection.request("GET", HOSTS, headers={"Accept": "application/json", "Watcher-Authorization": token})
        return json.loads(connection.getresponse().read())[0]["hosts"]
    except (OSError, http.client.HTTPException, ValueError, LookupError, TypeError):
        return None
    finally:
        connection.close()


def not_ready(members, found):
    """One text per member that never reported, is in error or did not pass a check (OPENSHIFT-28)."""
    texts = []
    for member in members:
        host = next((one for one in found if member.fqdn in (
            one.get("requested_hostname"), parsed(one, "inventory").get("hostname"))), None)
        if host is None:
            texts.append("%s never reported to the installer: it did not start from its boot image, or its network "
                         "does not work." % member.fqdn)
            continue
        failed = [check.get("message") or check["id"] for checks in parsed(host, "validations_info").values()
                  for check in checks or [] if check.get("status") == "failure"]
        if failed or host.get("status") in ("error", "disconnected", "insufficient",
                                            "installing-pending-user-action"):
            texts.append("%s is `%s`: %s."
                         % (member.fqdn, host.get("status"), "; ".join(failed) or host.get("status_info")))
    return texts


def parsed(host, field):
    """What the service gives as JSON in a text. It can be empty or cut."""
    try:
        return json.loads(host.get(field) or "{}") or {}
    except ValueError:
        return {}
