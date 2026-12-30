"""OpenShift until its API answers: the site of the vendor, the installer, and the machines that start its medium."""

import base64
import hashlib
import io
import json
import pathlib
import subprocess
import tarfile

import yaml

import box
import outside
import products  # noqa: F401  Its rules
import virtual  # noqa: F401
import fleet  # noqa: F401
import git  # noqa: F401
import metro  # noqa: F401
from cluster import Cluster, addresses, debug, execute, newer
from world import CONTROLLER, End, ceph

SITE = "mirror.openshift.com"
FILES = "/pub/openshift-v4/x86_64/clients/ocp/"
RELEASE = "quay.io/openshift-release-dev/ocp-release@sha256:" + "ab" * 32
KEY = pathlib.Path("/etc/bootwright/keys/openshift.asc")
# The real client of this computer. Only what a node or a registry must answer goes to the world.
OC = r"""#!/bin/sh
value=
for word; do
    [ -z "$value" ] || { value=; continue; }
    case $word in
        --kubeconfig | --namespace | -n) value=follows ;;
        -*) ;;
        exec | debug | image) exec /mnt/world/controller/bin/oc-$word "$@" ;;
        port-forward)
            port=$(/mnt/world/controller/bin/oc-port-forward "$@") || exit
            echo "Forwarding from 127.0.0.1:$port -> 6379"
            exec sleep 600 ;;
        *) break ;;
    esac
done
[ -e /mnt/world/oc ] || exec /mnt/world/kubectl "$@"
exec /mnt/world/oc "$@"
"""
INSTALLER = r'''#!/usr/bin/python3 -I
import base64, json, os, pathlib, secrets, ssl, subprocess, sys, time, urllib.request
import yaml

words = sys.argv[1:]
if words == ["version"]:
    print("openshift-install @VERSION@\nbuilt from commit 0123456789\nrelease image @RELEASE@\nrelease architecture amd64")
    sys.exit()
target, folder = words[2], pathlib.Path(words[words.index("--dir") + 1])


def say(level, text):
    line = 'time="%s" level=%s msg="%s"' % (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), level, text.replace('"', '\\"'))
    print(line, file=sys.stderr, flush=True)
    with open(folder / ".openshift_install.log", "a") as stream:
        stream.write(line + "\n")


def write(name, text):
    (folder / name).parent.mkdir(mode=0o750, exist_ok=True)
    (folder / name).write_text(text)
    (folder / name).chmod(0o640)


def pair(name, subject, *more):
    """A new key and its certificate."""
    files = [folder / (name + end) for end in (".key", ".crt")]
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "3650", "-subj", subject,
                    "-keyout", files[0], "-out", files[1], *more], check=True, capture_output=True)
    texts = [file.read_text() for file in files]
    for file in files:
        file.unlink()
    return texts


def data(text):
    return base64.b64encode(text.encode()).decode()


if words[1] == "create":
    given = {str(one.relative_to(folder)): one.read_text() for one in folder.rglob("*.yaml")}
    config = yaml.safe_load(given["install-config.yaml"])
    name = config["metadata"]["name"]
    if target == "cluster-manifests":
        write("cluster-manifests/agent-cluster-install.yaml", "apiVersion: extensions.hive.openshift.io/v1beta1\nkind: AgentClusterInstall\n"
              "metadata:\n  name: %s\nspec:\n  imageSetRef:\n    name: openshift-@VERSION@\nstatus:\n  debugInfo:\n    logsURL: \"\"\n" % name)
        sys.exit()
    for one in given:
        (folder / one).unlink()
    server = pair("server", "/CN=kube-apiserver-lb-signer", "-addext", "keyUsage=critical,keyCertSign")
    admin = pair("admin", "/O=system:masters/CN=system:admin")
    token, password = secrets.token_hex(16), "-".join(secrets.token_hex(3)[:5] for _ in range(4))
    write("agent.x86_64.iso", json.dumps({"kind": "openshift", "files": given, "server": server, "admin": admin[1], "token": token,
                                         "version": "@VERSION@", "release": "@RELEASE@"}))
    write("auth/kubeadmin-password", password)
    write("auth/kubeconfig", yaml.safe_dump({
        "clusters": [{"name": name, "cluster": {
            "server": "https://api.%s.%s:6443" % (name, config["baseDomain"]), "certificate-authority-data": data(server[1])}}],
        "contexts": [{"name": "admin", "context": {"cluster": name, "user": "admin"}}], "current-context": "admin",
        "users": [{"name": "admin", "user": {"client-certificate-data": data(admin[1]), "client-key-data": data(admin[0])}}]}))
    write(".openshift_install_state.json", json.dumps({
        "*gencrypto.AuthConfig": {"WatcherAuthToken": token}, "rendezvous": yaml.safe_load(given["agent-config.yaml"])["rendezvousIP"]}))
    say("info", "Generated ISO at %s." % (folder / "agent.x86_64.iso"))
    sys.exit()

state = json.loads((folder / ".openshift_install_state.json").read_text())
login = yaml.safe_load((folder / "auth/kubeconfig").read_text())
server, user = login["clusters"][0]["cluster"], login["users"][0]["user"]
trust = ssl.create_default_context(cadata=base64.b64decode(server["certificate-authority-data"]).decode())
write("auth/admin.pem", "".join(base64.b64decode(user[part]).decode() for part in ("client-certificate-data", "client-key-data")))
trust.load_cert_chain(folder / "auth/admin.pem")
(folder / "auth/admin.pem").unlink()
told = set()


def ask(url, **headers):
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers), context=trust if url.startswith("https") else None, timeout=5) as answer:
            return json.loads(answer.read())
    except (OSError, ValueError):
        return None


def tell(text):
    if text not in told:
        told.add(text)
        say("info", text)


while True:
    found = ask("http://%s:8090/api/assisted-install/v2/clusters?with_hosts=true" % state["rendezvous"],
                **{"Watcher-Authorization": state["*gencrypto.AuthConfig"]["WatcherAuthToken"]})
    for one in found[0]["hosts"] if found else []:
        tell("Host: %s, reached installation stage %s" % (one["requested_hostname"], one["status_info"]))
    if found and any(one["status"] == "error" for one in found[0]["hosts"]):
        say("error", "cluster has hosts in error")
        sys.exit(1)
    if target == "bootstrap-complete":
        found = ask(server["server"] + "/api/v1/namespaces/kube-system/configmaps/bootstrap")
        if found and found["data"]["status"] == "complete":
            tell("Bootstrap is complete")
            tell("cluster bootstrap is complete")
            break
    else:
        found = ask(server["server"] + "/apis/config.openshift.io/v1/clusterversions/version")
        if found and any(one["type"] == "Available" and one["status"] == "True" for one in found["status"]["conditions"]):
            tell("Cluster is installed")
            tell("Install complete!")
            password = (folder / "auth/kubeadmin-password").read_text()
            say("info", 'Login to the console with user: "kubeadmin", and password: "%s"' % password)
            break
    time.sleep(1)
write("auth/kubeconfig", yaml.safe_dump(dict(login, apiVersion="v1", kind="Config")))
'''


# --- The site of the vendor --------------------------------------------------------------------------------------------------------

def archive(name, text):
    """One program, packed as the vendor does it."""
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as packed:
        for file, content, mode in (("README.md", "# An example\n", 0o644), (name, text, 0o755)):
            entry = tarfile.TarInfo(file)
            entry.size, entry.mode = len(content), mode
            packed.addfile(entry, io.BytesIO(content.encode()))
    return stream.getvalue()


def gpg(*words, **more):
    home = box.WORLD / "authorities/gpg"
    home.mkdir(mode=0o700, parents=True, exist_ok=True)
    return subprocess.run(["gpg", "--homedir", home, "--batch", "--passphrase", "", "--pinentry-mode", "loopback", *words],
                          check=True, capture_output=True, **more).stdout


def site(versions):
    """The files of each release, and their checksums with an invented signature."""
    files = {}
    gpg("--quick-gen-key", "Example <security@example.test>", "rsa3072", "sign", "never")
    KEY.parent.mkdir(parents=True, exist_ok=True)
    KEY.write_bytes(gpg("--armor", "--export"))
    for version in versions:
        installer = INSTALLER.replace("@VERSION@", version).replace("@RELEASE@", RELEASE)
        here = {"openshift-client-linux-%s.tar.gz" % version: archive("oc", OC),
                "openshift-install-linux-%s.tar.gz" % version: archive("openshift-install", installer)}
        sums = "".join("%s  %s\n" % (hashlib.sha256(content).hexdigest(), name) for name, content in here.items())
        here["sha256sum.txt.gpg"] = gpg("--sign", input=sums.encode())
        files.update({FILES + version + "/" + name: content for name, content in here.items()})

    def answer(handler, method, path, body):
        return (200, {}, files[path]) if path in files else (404, {}, b"")
    return answer


# --- The install -------------------------------------------------------------------------------------------------------------------

class Install:
    """What the first member does with all of them, once the last one is there: it installs them, and starts the cluster."""

    def __init__(self, world, content):
        self.world, self.content, self.stage = world, content, "waiting"
        self.files = {name: yaml.safe_load(text) for name, text in content["files"].items()}
        self.agent = self.files["agent-config.yaml"]
        self.members = {}  # by host name, the machine that reported

    def arrive(self, machine):
        """The medium runs in the memory of a machine. It knows its host by the network cards."""
        cards = {address.lower() for address in machine.nics}
        found = [one for one in self.agent["hosts"] if {nic["macAddress"].lower() for nic in one["interfaces"]} <= cards]
        if len(found) != 1:
            return self.world.wrong("%s starts a medium that does not know its network cards" % machine.name)
        for name, value in found[0].get("rootDeviceHints", {}).items():
            if machine.disks[0].get(name) != value:
                return self.world.wrong("%s has no root disk with the %s %s" % (machine.name, name, value))
        machine.answer_at(*addresses(found[0]))
        self.members[found[0]["hostname"]] = machine
        if self.agent["rendezvousIP"] in machine.addresses:
            self.world.listen(self.agent["rendezvousIP"], 8090, self.service)
        if len(self.members) == len(self.agent["hosts"]):
            self.world.say("all members of %s are there" % self.agent["metadata"]["name"])
            self.world.soon(2, self.write)

    def service(self, handler, method, path, body):
        """The service of the first member. It speaks plain HTTP, and only to who has the token."""
        if handler.headers["Watcher-Authorization"] != self.content["token"] or path != "/api/assisted-install/v2/clusters?with_hosts=true":
            return 401, {}, b'{"code": 401}'
        hosts = [{"requested_hostname": name, "status": "known" if self.stage == "waiting" else "installing", "status_info": self.stage,
                  "inventory": json.dumps({"hostname": name}), "validations_info": "{}"} for name in self.members]
        return 200, {"Content-Type": "application/json"}, json.dumps([{"hosts": hosts}]).encode()

    def write(self):
        """Every member writes its disk. All but the first one start from it, and then the first one follows them."""
        with self.world.lock:
            if not all(machine.addresses for machine in self.members.values()):
                return
            self.stage = "Writing image to disk"
            made = Cluster(self.world, self.files, self.content, self.members)
            for machine in self.members.values():
                machine.hold(made.member)
                if machine is not self.members[made.first]:
                    self.world.soon(1, machine.restart)
            self.world.soon(6, self.follow, self.members[made.first])

    def follow(self, first):
        if first.addresses:
            self.world.close(self.agent["rendezvousIP"], 8090)
            first.restart()


def medium(machine, content):
    """A machine starts from the boot image. All images of one install have the same token."""
    with machine.world.lock:
        if content["token"] not in machine.world.installs:
            machine.world.installs[content["token"]] = Install(machine.world, content)
        machine.world.installs[content["token"]].arrive(machine)


# --- The client, for what only a node or a registry can answer ----------------------------------------------------------------------

def image(world, *words):
    """`oc image info`: the registry gives nothing without a login."""
    reference, logins = words[2], json.loads(pathlib.Path(words[words.index("--registry-config") + 1]).read_text())["auths"]
    host = reference.partition("/")[0]
    if host not in logins or base64.b64decode(logins[host]["auth"]).decode().partition(":")[0] != "cp":
        raise End(1, err="error: unable to read image %s: unauthorized: access to the requested resource is not authorized" % reference)
    return json.dumps({"name": reference, "digest": reference.partition("@")[2]})


def furnish(world, inputs):
    """Before anybody asks for something in the internet."""
    world.installs, world.platforms = {}, {}
    world.volumes, world.blocked = {}, set()  # what is in the storage by its handle, and the addresses that must not write there
    world.media["openshift"] = medium
    clusters = [spec for _, spec in inputs.all("KubernetesCluster") if spec.get("extension") == "openshift"]
    if clusters:
        outside.SITES[SITE] = site(sorted({one for spec in clusters for one in (spec["version"], newer(spec["version"]))}))
    ceph.PROGRAMS.update({"oc-image": image, "oc-debug": debug, "oc-exec": execute})
    world.give(CONTROLLER, "oc-image", "oc-debug", "oc-exec", "oc-port-forward")
