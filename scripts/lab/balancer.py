#!/usr/bin/env python3
"""Runs the balancers of the add-on `global-load-balancer` with the real HAProxy and keepalived, and breaks them.

It needs no root: everything lies in network namespaces of its own. Two clusters have two balancers each and a fake
router of OpenShift and a fake gateway of a service mesh. One client is in the shared network, another one behind its
router. The addresses of the clusters are in the shared network too, which is the hardest case for the routes of a balancer.

It takes about three minutes, and says for each case what came out.
"""

import argparse
import os
import pathlib
import shutil
import signal
import subprocess
import sys
import tempfile
import time

import yaml

CHART = pathlib.Path(__file__).resolve().parents[2] / "addons/global-load-balancer/k8s/balancer"
ADDRESS, ROUTER = "192.0.2.10", "192.0.2.1"
PODS = {"east-0": ("east", 0), "east-1": ("east", 1), "west-0": ("west", 0), "west-1": ("west", 1)}
OTHER = {"east": "west", "west": "east"}
NAMES = ["git.example.test", "both.example.test"]
DOMAIN = "mesh.example.test"
IMAGE = "registry.example.test/none@sha256:" + "0" * 64
VALUES = {"address": ADDRESS, "subnet": "192.0.2.0/24", "gateway": ROUTER, "bridge": "br-services", "routerID": 77,
          "clusters": {"east": {"ingress": "192.0.2.101", "peers": ["192.0.2.11", "192.0.2.12"]},
                       "west": {"ingress": "192.0.2.102", "peers": ["192.0.2.21", "192.0.2.22"]}},
          "domains": [{"domain": DOMAIN, "gateways": {"east": "192.0.2.111", "west": "192.0.2.112"}}],
          "proxyImage": IMAGE, "keepalivedImage": IMAGE}

# Like a router of OpenShift: 503 and another certificate for a name that has no application there. `-NAME` in the file
# of the applications is one with pages of its own for errors, whose certificate also covers the name: it answers 404.
# A gateway is the same with another certificate: it has one for all names, answers 404 for a name without a route, and 503
# for an application without a copy that it reaches.
FAKE = r'''
import http.server, pathlib, ssl, sys, time
name, address, tls, apps = sys.argv[1], sys.argv[2], pathlib.Path(sys.argv[3]), pathlib.Path(sys.argv[4])

class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def do_GET(self):
        host, words = self.headers["Host"].split(":")[0], apps.read_text().split()
        there = host in words
        slow = there and self.path == "/slow"
        body = b"x" * 40 if slow else ("%s %s\n" % (name, self.client_address[0])).encode()
        self.send_response(200 if there else 404 if "-" + host in words else 503)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        for n in range(len(body)):
            self.wfile.write(body[n:n + 1])
            time.sleep(0.5 if slow else 0)
    def log_message(self, *_):
        pass

def context(host):
    made = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    made.load_cert_chain(tls / (host + ".crt"), tls / (host + ".key"))
    return made

known = {one.stem: context(one.stem) for one in tls.glob("*.example.test.crt")}
main = context(sys.argv[5])
def choose(connection, host, _):
    if host in known and {host, "-" + str(host)} & set(apps.read_text().split()):
        connection.context = known[host]
main.sni_callback = choose

class Server(http.server.ThreadingHTTPServer):
    daemon_threads = True
    def finish_request(self, request, client):
        try:
            super().finish_request(main.wrap_socket(request, server_side=True), client)
        except OSError:
            pass
    def handle_error(self, *_):
        pass
Server((address, 443), Handler).serve_forever()
'''

# Many clients that keep their connection and say nothing.
CROWD = r'''
import socket, ssl, sys, time
context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
context.check_hostname, context.verify_mode = False, ssl.CERT_NONE
kept = []
for _ in range(int(sys.argv[2])):
    try:
        kept.append(context.wrap_socket(socket.create_connection((sys.argv[1], 443), 2), server_hostname="git.example.test"))
    except OSError:
        pass
print(len(kept), flush=True)
time.sleep(60)
'''


def sh(text, space=None, check=True):
    done = subprocess.run((["ip", "netns", "exec", space] if space else []) + ["bash", "-c", text], capture_output=True, text=True)
    if check and done.returncode:
        raise SystemExit("%s: %s\n%s" % (space, text, done.stderr))
    return done.stdout.strip()


def below(pid):
    """A process with everything that it started, the innermost first."""
    return [one for child in sh("pgrep -P %d" % pid, check=False).split() for one in below(int(child))] + [pid]


class World:
    def __init__(self, folder, helm, root):
        self.folder, self.helm, self.root, self.running, self.results = folder, helm, root, {}, []

    # What there is

    def render(self, names):
        """The files of the pods, as the chart gives them. A second time it is like a commit that adds an application."""
        values = self.folder / "values.yaml"
        values.write_text(yaml.safe_dump(dict(VALUES, applications=[{"host": name} for name in names])))
        for cluster in "east", "west":
            made = subprocess.run([self.helm, "template", "balancer", CHART, "-f", values, "--set", "target.name=" + cluster],
                                  check=True, capture_output=True, text=True).stdout
            for one in yaml.safe_load_all(made):
                if one and one["kind"] == "ConfigMap":
                    place = self.folder / "config" / cluster / one["metadata"]["name"]
                    place.mkdir(parents=True, exist_ok=True)
                    for name, text in one["data"].items():
                        # So few clients are enough to fill HAProxy.
                        (place / name).write_text(text.replace("maxconn 19000", "maxconn 60"))

    def certificates(self, names):
        tls = self.folder / "tls"
        tls.mkdir()
        new = "-newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes"
        sh("cd %s; openssl req -x509 %s -days 2 -subj /CN=test -keyout ca.key -out ca.crt" % (tls, new))
        sh("cd %s; openssl req -x509 %s -days 2 -subj /CN=other -keyout other.key -out other.crt" % (tls, new))
        for name, covers in [(name, name) for name in names + ["default.apps.test"]] + [(DOMAIN, "*." + DOMAIN)]:
            sh("cd %s; openssl req %s -subj /CN=%s -keyout %s.key -out request; openssl x509 -req -in request -CA ca.crt -CAkey ca.key"
               " -CAcreateserial -days 2 -extfile <(echo subjectAltName=DNS:%s) -out %s.crt" % (tls, new, name, name, covers, name))
        (self.folder / "trust").mkdir()
        shutil.copy(tls / "ca.crt", self.folder / "trust")

    def link(self, space, device, bridge, address=None):
        outside = "%s-%s" % (space, device)
        sh("ip link add %s type veth peer name %s netns %s; ip link set %s master %s up" % (outside, device, space, outside, bridge))
        if address:
            sh("ip address add %s dev %s; ip link set %s up" % (address, device, device), space)

    def networks(self):
        # The shared network has one half at each site and a link between them.
        sh("mount -t tmpfs none /run; mkdir -p /run/netns; ip link set lo up; echo 1 > /proc/sys/net/ipv4/ip_forward")
        sh("for one in site-east site-west pods empty; do ip link add $one type bridge; ip link set $one up; done;"
           "ip link add between type veth peer name back; ip link set between master site-east up; ip link set back master site-west up;"
           "ip address add %s/24 dev site-east; ip address add 10.0.0.1/24 dev pods" % ROUTER)
        for space in [*PODS, "r-east", "r-west", "near", "far", "lost"]:
            sh("ip netns add %s" % space)
            sh("ip link set lo up", space)
        for n, pod in enumerate([*PODS, "lost"]):
            self.link(pod, "eth0", "pods", "10.0.0.%d/24" % (11 + n))
            self.link(pod, "net1", "site-" + pod.split("-")[0] if pod in PODS else "empty")
            sh("ip route add default via 10.0.0.1; sysctl -qw net.ipv4.conf.all.rp_filter=1 net.ipv4.conf.net1.rp_filter=1", pod)
        for space, bridge, address in (("r-east", "site-east", 101), ("r-west", "site-west", 102), ("near", "site-east", 50)):
            self.link(space, "eth0", bridge, "192.0.2.%d/24" % address)
            sh("ip route add default via " + ROUTER, space)
        for cluster, address in VALUES["domains"][0]["gateways"].items():
            sh("ip address add %s/24 dev eth0" % address, "r-" + cluster)
        sh("ip link add far0 type veth peer name eth0 netns far; ip address add 198.51.100.1/24 dev far0; ip link set far0 up")
        sh("ip address add 198.51.100.50/24 dev eth0; ip link set eth0 up; ip route add default via 198.51.100.1", "far")

    def applications(self, cluster, *names):
        (self.folder / ("apps-" + cluster)).write_text(" ".join(names))

    # The processes

    def box(self, pod, script):
        """The command of a container, with its files and about its rights. `run.sh` is the one of HAProxy."""
        cluster, index = PODS.get(pod, ("east", 0))
        files, config = self.folder / "config" / cluster, "balancer" if script == "run.sh" else "address"
        environment = {"INDEX": index, "ADDRESS": ADDRESS, "SUBNET": VALUES["subnet"], "GATEWAY": ROUTER, "PATH": "/usr/bin:/usr/sbin"}
        command = ["bwrap", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib64", "/lib64", "--symlink", "usr/lib",
                   "/lib", "--ro-bind", "/etc", "/etc", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/run", "--tmpfs", "/tmp", "--die-with-parent",
                   "--ro-bind", files / config, "/config", "--ro-bind", files / "scripts", "/scripts", "--ro-bind", self.folder / "trust", "/trust",
                   "--dir", "/run/balancer", "--dir", "/run/keepalived", "--clearenv", "--cap-drop", "ALL"]
        # The pod lets everybody use port 80. Here it takes a right.
        for right in ["NET_BIND_SERVICE"] if script == "run.sh" else ["NET_ADMIN", "NET_RAW"]:
            command += ["--cap-add", "CAP_" + right]
        if self.root:
            command += ["--ro-bind", self.root, "/opt"]
            environment.update(PATH="/opt/usr/bin:/opt/usr/sbin:" + environment["PATH"], LD_LIBRARY_PATH="/opt/usr/lib64")
        for name, value in environment.items():
            command += ["--setenv", name, str(value)]
        return ["ip", "netns", "exec", pod, *map(str, command), "/bin/bash", "/scripts/" + script]

    def start(self, name, command):
        with open(self.folder / (name + ".log"), "ab") as log:
            self.running[name] = subprocess.Popen(command, stdout=log, stderr=log, stdin=subprocess.DEVNULL)

    def router(self, cluster):
        self.fake("r-" + cluster, cluster, VALUES["clusters"][cluster]["ingress"], "apps-" + cluster, "default.apps.test")

    def gateway(self, cluster, certificate=DOMAIN):
        self.fake("r-%s-gateway" % cluster, cluster, VALUES["domains"][0]["gateways"][cluster], "apps-gateway", certificate)

    def fake(self, name, cluster, address, applications, certificate):
        self.start(name, ["ip", "netns", "exec", "r-" + cluster, sys.executable, "-I", str(self.folder / "fake.py"), cluster, address,
                          str(self.folder / "tls"), str(self.folder / applications), certificate])

    def begin(self, pod, script):
        self.start("%s-%s" % (pod, script), self.box(pod, script))

    def kill(self, name):
        process = self.running.pop(name)
        for pid in below(process.pid):
            try:
                os.kill(pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        process.wait()

    # What a client sees

    def holders(self):
        return [pod for pod in PODS if ADDRESS + "/32" in sh("ip -4 -o address show dev net1", pod, check=False)]

    def ask(self, host="git.example.test", client="far", path="/", limit=2):
        return " ".join(sh("curl -sS --max-time %d --cacert %s/tls/ca.crt --resolve %s:443:%s -w ' %%{http_code}' https://%s%s 2>&1" % (
            limit, self.folder, host, ADDRESS, host, path), client, check=False).split())

    def works(self, **more):
        return self.ask(**more).endswith(" 200")

    def until(self, look, limit=60):
        begin = time.monotonic()
        while not look():
            if time.monotonic() - begin > limit:
                return None
            time.sleep(0.2)
        return round(time.monotonic() - begin, 1)

    def say(self, good, text):
        self.results.append(bool(good))
        print("ok    " if good else "WRONG ", text, sep="", flush=True)

    def after(self, text, look, limit=60):
        took = self.until(look, limit)
        self.say(took is not None, "%s: %s; held by %s" % (text, "after %s s" % took if took is not None else "not in %d s" % limit, self.holders()))

    def moved(self, old):
        return lambda: self.holders() and old not in self.holders() and self.works()

    # The cases

    def run(self):
        self.certificates(NAMES + ["new.example.test"])
        self.render(NAMES)
        self.networks()
        (self.folder / "fake.py").write_text(FAKE)
        self.applications("east", *NAMES)
        self.applications("west", "both.example.test")
        self.applications("gateway", "pay." + DOMAIN, "-none." + DOMAIN)
        for cluster in "east", "west":
            self.router(cluster)
            self.gateway(cluster)
        for pod in PODS:
            subprocess.run(self.box(pod, "join.sh"), check=True, timeout=30, stdout=subprocess.DEVNULL)
            self.begin(pod, "run.sh")
            self.begin(pod, "hold.sh")
        self.clients()
        self.domains()
        self.failures()
        self.changes()
        self.sites()

    def clients(self):
        self.after("the first start", self.works)
        time.sleep(4)
        self.say(len(self.holders()) == 1, "one balancer holds the address: %s" % self.holders())
        for client in "near", "far":
            self.say(self.ask(client=client).startswith("east "), "an application of east, for the client `%s`: %s" % (client, self.ask(client=client)))
        self.say(self.works(host="both.example.test"), "an application on both: " + self.ask("both.example.test"))
        self.say(self.ask("other.example.test").endswith(" 000"), "a name that is not listed is refused")
        there = sh("curl -s -o /dev/null -w '%%{http_code} %%{redirect_url}' --resolve git.example.test:80:%s http://git.example.test/a" % ADDRESS, "far")
        self.say(there == "301 https://git.example.test/a", "port 80: " + there)
        self.applications("east", "both.example.test")
        self.applications("west", *NAMES)
        self.after("the application moved to west", lambda: self.ask().startswith("west "))
        self.applications("east", "both.example.test", "-git.example.test")
        time.sleep(8)
        wrong = [one for one in (self.ask(client=client) for client in ("near", "far") * 4) if not one.startswith("west ")]
        self.say(not wrong, "east answers 404 for it, and nobody goes there: %s" % wrong)
        self.applications("east", "both.example.test")

    def domains(self):
        own = self.holders()[0].split("-")[0]
        other, pay = OTHER[own], "pay." + DOMAIN
        there = lambda cluster: self.ask(pay).startswith(cluster + " ")
        answers = [self.ask(pay) for _ in range(8)]
        self.say(all(one.startswith(own + " ") and one.endswith(" 200") for one in answers),
                 "a name below the domain goes to the gateway of the holder's cluster, %s: %s" % (own, answers[0]))
        answers = [self.ask(name + DOMAIN) for name in ("none.", "down.") * 6 if not time.sleep(0.5)]
        self.say(sorted({" ".join((one.split()[0], one.split()[-1])) for one in answers}) == [own + " 404", own + " 503"] and there(own),
                 "no route, or no copy that runs: this gateway says so, and stays: %s, %s" % tuple(answers[:2]))
        self.say(self.ask(DOMAIN).endswith(" 000"), "the domain itself is refused")
        self.kill("r-%s-gateway" % own)
        self.after("this gateway is gone, and %s takes over" % other, lambda: there(other))
        self.gateway(own)
        self.until(lambda: there(own))
        address = "ip address %%s %s/24 dev eth0" % VALUES["domains"][0]["gateways"][own]
        sh(address % "del", "r-" + own)
        self.after("nobody answers at its address any more", lambda: there(other))
        sh(address % "add", "r-" + own)
        self.kill("r-%s-gateway" % own)
        self.gateway(own, "default.apps.test")
        time.sleep(8)
        self.say(there(other), "it is back without its certificate, and nobody goes there: " + self.ask(pay))
        self.kill("r-%s-gateway" % own)
        self.gateway(own)
        self.after("it has its certificate again", lambda: there(own))
        for cluster in own, other:
            self.kill("r-%s-gateway" % cluster)
        self.after("no gateway is there: the connection is closed", lambda: self.ask(pay).endswith(" 000"))
        self.say(self.works(host="both.example.test"), "and the applications of the list go on: " + self.ask("both.example.test"))
        for cluster in own, other:
            self.gateway(cluster)
        self.after("both are back", lambda: there(own))

    def failures(self):
        old = self.holders()[0]
        self.kill(old + "-run.sh")
        self.after("HAProxy of the holder died", self.moved(old))
        new = self.holders()
        self.begin(old, "run.sh")
        time.sleep(12)
        self.say(self.holders() == new, "it is back and does not take the address: %s" % self.holders())

        old = self.holders()[0]
        frozen = below(self.running[old + "-run.sh"].pid)
        for pid in frozen:
            os.kill(pid, signal.SIGSTOP)
        self.after("HAProxy of the holder hangs", self.moved(old))
        for pid in reversed(frozen):
            os.kill(pid, signal.SIGCONT)

        old = self.holders()[0]
        sh("ip link set eth0 down", old)
        self.after("the holder lost the network of its pod", self.moved(old))
        sh("ip link set eth0 up; ip route replace default via 10.0.0.1", old)

        old = self.holders()
        crowd = subprocess.Popen(["ip", "netns", "exec", "near", sys.executable, "-I", "-c", CROWD, ADDRESS, "70"],
                                 stdout=subprocess.PIPE, text=True)
        kept = int(crowd.stdout.readline())
        time.sleep(12)
        self.say(kept == 60 and self.holders() == old, "HAProxy is full with %d clients, and the address stays: %s" % (kept, self.holders()))
        crowd.kill()
        crowd.communicate()
        self.after("the clients are gone", self.works)

        old = self.holders()[0]
        self.kill(old + "-hold.sh")
        self.after("keepalived of the holder crashed, so its pod still has the address", lambda: len(self.holders()) == 2)
        self.begin(old, "hold.sh")
        self.after("it is back, and only one holds the address", lambda: len(self.holders()) == 1 and self.works())

        old = self.holders()[0]
        for pid in below(self.running[old + "-hold.sh"].pid):
            words = pathlib.Path("/proc/%d/cmdline" % pid).read_text().split("\0")
            if words[:2] == ["/bin/bash", "/scripts/hold.sh"]:
                os.kill(pid, signal.SIGTERM)
                break
        self.after("the pod of the holder is stopped in order", self.moved(old))
        self.kill(old + "-hold.sh")
        self.begin(old, "hold.sh")

    def changes(self):
        self.applications("west", *NAMES, "new.example.test")
        download = subprocess.Popen(["ip", "netns", "exec", "near", "curl", "-s", "--max-time", "40", "--cacert", str(self.folder / "tls/ca.crt"),
                                     "--resolve", "git.example.test:443:" + ADDRESS, "https://git.example.test/slow"], stdout=subprocess.PIPE)
        time.sleep(2)
        self.render(NAMES + ["new.example.test"])
        begin, first, answers = time.monotonic(), None, []
        while time.monotonic() - begin < 14:
            answers.append(self.ask())
            if first is None and self.works(host="new.example.test"):
                first = round(time.monotonic() - begin, 1)
        self.say(first, "a new application works after %s s" % first)
        wrong = [one for one in answers if not one.startswith("west ")]
        self.say(not wrong, "%d other connections in this time, wrong: %s" % (len(answers), wrong[:3]))
        self.say(len(download.communicate()[0]) == 40, "a download went on through the change")
        for cluster in "east", "west":
            with open(self.folder / "config" / cluster / "balancer/haproxy.cfg", "a") as config:
                config.write("\nnonsense here\n")
        time.sleep(8)
        self.say(self.works() and self.works(host="pay." + DOMAIN), "a configuration that HAProxy refuses changes nothing")
        shutil.copy(self.folder / "tls/other.crt", self.folder / "trust/ca.crt")
        self.render(NAMES + ["new.example.test"])
        self.after("only a new authority: every name is gone, as the README says", lambda: not self.works())
        both = (self.folder / "tls/ca.crt").read_text() + (self.folder / "tls/other.crt").read_text()
        (self.folder / "trust/ca.crt").write_text(both)
        self.after("the old and the new authority together", self.works)

    def sites(self):
        sh("ip link set between down")
        self.after("the link between the sites broke: one holder per site", lambda: sorted(one[:4] for one in self.holders()) == ["east", "west"])
        sh("ip link set between up")
        self.after("the link is back: one holder", lambda: len(self.holders()) == 1 and self.works())

        self.applications("east", *NAMES)
        self.applications("west", *NAMES)
        time.sleep(8)
        lost = self.holders()[0].split("-")[0]
        other = OTHER[lost]
        for name in [one for one in self.running if one.startswith((lost, "r-" + lost))]:
            self.kill(name)
        for pod in [one for one in PODS if one.startswith(lost)]:
            sh("ip link set net1 down", pod)
        self.after("the site of the holder is lost", lambda: self.ask().startswith(other + " "))
        self.after("a name below the domain", lambda: self.ask("pay." + DOMAIN).startswith(other + " "))
        try:
            subprocess.run(self.box("lost", "join.sh"), capture_output=True, timeout=8)
            self.say(False, "a balancer without the shared network joined")
        except subprocess.TimeoutExpired:
            self.say(True, "a balancer without the shared network waits")


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--helm", default=shutil.which("helm") or CHART.parents[3] / ".cache/render/helm", help="the program `helm`")
    parser.add_argument("--root", type=pathlib.Path, help="a folder with unpacked packages of HAProxy and keepalived, when the host has none")
    parser.add_argument("--inside", action="store_true", help=argparse.SUPPRESS)
    given = parser.parse_args()
    if not given.inside:
        os.execvp("unshare", ["unshare", "--user", "--map-root-user", "--net", "--mount", "--pid", "--fork", "--mount-proc", sys.executable, "-I", "-B",
                              *map(os.path.abspath, sys.argv[:1]), *sys.argv[1:], "--inside"])
    with tempfile.TemporaryDirectory(prefix="balancer-", dir="/var/tmp") as folder:
        world = World(pathlib.Path(folder), given.helm, given.root and given.root.resolve())
        try:
            world.run()
        finally:
            for name in list(world.running):
                world.kill(name)
    print("%d of %d as expected" % (sum(world.results), len(world.results)))
    return 0 if all(world.results) else 1


if __name__ == "__main__":
    sys.exit(main())
