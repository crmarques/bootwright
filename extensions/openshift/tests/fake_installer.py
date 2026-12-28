"""`openshift-install` and `oc image info` as far as this extension uses them, with the files and the messages of the real
ones. `script` in their folder says what goes wrong. `runs` in it lists what was started, and with which surroundings."""

import http.server
import json
import pathlib
import threading

from platform_input import VERSION, fake_tool

IMAGE = "quay.io/openshift-release-dev/ocp-release@sha256:" + "ab" * 32
PASSWORD = "Abcde-fghij-KLMNO-12345"
CERTIFICATE = "Q0VSVElGSUNBVEU="

INSTALLER = r'''
import json, os, pathlib, sys, time
here = pathlib.Path(sys.argv[0]).resolve().parent
script = json.loads((here / "script").read_text())
words = sys.argv[1:]
names = ("PATH", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "TMPDIR", "XDG_CACHE_HOME")
folder = pathlib.Path(words[words.index("--dir") + 1]) if "--dir" in words else None
former = [json.loads(line).get("env", {}) for line in open(here / "runs")] if (here / "runs").exists() else []
left = sorted({one[name] for one in former for name in ("TMPDIR", "XDG_CACHE_HOME") if os.path.exists(one.get(name) or "")})
before = sorted(str(one.relative_to(folder)) for one in folder.rglob("*") if one.is_file()) if folder else []
with open(here / "runs", "a") as stream:
    stream.write(json.dumps({"words": words, "files": before, "mode": folder and folder.stat().st_mode & 0o777, "left": left,
                             "env": {name: os.environ.get(name) for name in names}}) + "\n")
if words == ["version"]:
    print("openshift-install %s\nbuilt from commit 0123456789\nrelease image IMAGE\nrelease architecture amd64" % script.get("version", "VERSION"))
    sys.exit(0)

def say(level, text):
    text = text.replace('"', '\\"')
    if level != "debug" or "debug" in words:
        print('time="2026-12-24T10:00:00Z" level=%s msg="%s"' % (level, text), file=sys.stderr, flush=True)
    with open(folder / ".openshift_install.log", "a") as stream:
        stream.write('level=%s msg="%s"\n' % (level, text))

def write(name, text):
    (folder / name).parent.mkdir(mode=0o750, exist_ok=True)
    (folder / name).write_text(text)
    os.chmod(folder / name, 0o640)

login = script.get("login") or """clusters:
- cluster:
    server: https://api.east.clusters.example.com:6443
  name: east
users:
- name: admin
  user:
    client-certificate-data: %s
    client-key-data: S0VZ
""" % script.get("certificate", "CERTIFICATE")
target = words[2]
if words[1] == "create":
    for level, text in script.get(target, []):
        say(level, text)
    if any(level == "fatal" for level, _ in script.get(target, [])):
        sys.exit(1)
    if target == "cluster-manifests":
        write("cluster-manifests/agent-cluster-install.yaml", "apiVersion: extensions.hive.openshift.io/v1beta1\nkind: AgentClusterInstall\n"
              "metadata:\n  name: east\nspec:\n  imageSetRef:\n    name: openshift-VERSION\nstatus:\n  debugInfo:\n    logsURL: \"\"\n")
        sys.exit(0)
    if os.environ.get("TMPDIR"):  # the real one unpacks an image there, and leaves another in its cache
        pathlib.Path(os.environ["TMPDIR"], "rootfs.img").write_text("large")
    first = os.environ["PATH"].split(":")[0]
    assert os.path.exists(os.path.join(first, "oc"))
    manifest = folder / "cluster-manifests/agent-cluster-install.yaml"
    content = {"encrypted": manifest.exists() and "\nspec:\n  diskEncryption:\n    enableOn: all\n    mode: tpmv2\n" in manifest.read_text()}
    (here / "input").write_text(json.dumps({name: (folder / name).read_text() for name in before
                                            if name.endswith("-config.yaml") or name.startswith("openshift/")}))
    for name in before:
        if name != ".openshift_install.log":
            (folder / name).unlink()
    write("agent.x86_64.iso", json.dumps(content))
    write("auth/kubeconfig", login)
    write("auth/kubeadmin-password", "PASSWORD")
    write(".openshift_install_state.json", json.dumps({"*gencrypto.AuthConfig": {"WatcherAuthToken": "watcher-token"}}))
    say("info", "Generated ISO at %s." % (folder / "agent.x86_64.iso"))
    if script.get("hangs"):
        time.sleep(30)
    sys.exit(0)

# The state must be there, else the real one makes a new cluster in its memory.
assert (folder / ".openshift_install_state.json").exists() and (folder / "auth/kubeconfig").exists()
plan = script.get(target, [])
number = sum(target in line for line in open(here / "runs"))
code, messages = plan[number - 1] if number <= len(plan) else (0, [])
for level, text in messages:
    say(level, text)
if code == "hangs":
    time.sleep(30)
if code:
    sys.exit(code)
write("auth/kubeconfig", "apiVersion: v1\nkind: Config\n" + login)
if target == "install-complete":
    say("info", "Install complete!")
    say("info", 'Login to the console with user: "kubeadmin", and password: "PASSWORD"')
'''.replace("IMAGE", IMAGE).replace("PASSWORD", PASSWORD).replace("VERSION", VERSION).replace("CERTIFICATE",
    CERTIFICATE)

OC = r'''
import json, os, pathlib, sys
here = pathlib.Path(sys.argv[0]).resolve().parent
script = json.loads((here / "script").read_text())
words = sys.argv[1:]
logins = json.load(open(words[words.index("--registry-config") + 1]))
trust = pathlib.Path(os.environ["SSL_CERT_DIR"], "ca.crt").read_text()
with open(here / "runs", "a") as stream:
    stream.write(json.dumps({"words": words, "logins": sorted(logins["auths"]), "trust": trust}) + "\n")
if script.get("unreadable"):
    print("error: unable to read image %s: unauthorized: access denied" % words[2], file=sys.stderr)
    sys.exit(1)
print(json.dumps({"name": words[2], "digest": "sha256:" + "ab" * 32}))
'''


class Tools:
    def __init__(self, folder):
        self.folder = pathlib.Path(folder)
        self.paths = {"openshift-install": fake_tool(folder, "openshift-install", INSTALLER),
                      "oc": fake_tool(folder, "oc", OC)}
        self.paths["openshift-install-fips"] = self.paths["openshift-install"]
        self.script()

    def script(self, **wrong):
        """What goes wrong from now on. A wait takes one `(exit code, messages)` after the other, then it works."""
        (self.folder / "script").write_text(json.dumps(wrong))
        (self.folder / "runs").write_text("")

    def runs(self):
        return [json.loads(line) for line in (self.folder / "runs").read_text().splitlines()]

    def verbs(self):
        return [" ".join(one["words"][:3]) if one["words"][0] == "agent" else one["words"][0]
                for one in self.runs()]


class Service:
    """The service on the rendezvous host. It speaks plain HTTP, and only to who has the token."""

    def __init__(self, hosts):
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                good = self.headers["Watcher-Authorization"] == "watcher-token" and self.path == "/api/assisted-install/v2/clusters?with_hosts=true"
                body = json.dumps([{"hosts": hosts}] if good else {"code": 401}).encode()
                self.send_response(200 if good else 401)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *_):
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self.server.server_port
        threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True).start()

    def stop(self):
        self.server.shutdown()
        self.server.server_close()


def host(name, status="installed", info="Done", failed=None):
    """One member as the service gives it: with JSON in texts."""
    checks = [{"id": "connected", "status": "success", "message": "Host is connected"}]
    if failed:
        checks.append({"id": "ntp-synced", "status": "failure", "message": failed})
    return {"requested_hostname": name, "status": status, "status_info": info,
            "inventory": json.dumps({"hostname": name}),
            "validations_info": json.dumps({"network": checks, "hardware": None})}
