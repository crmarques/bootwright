"""Write the runbook of the example `existing-host`, with the small writer. The instructions of the two services are what their
extensions would give. `--check` writes it elsewhere and fails when the one of the example differs."""
import filecmp, pathlib, shutil, sys, tempfile, yaml
ROOT = pathlib.Path(__file__).resolve().parents[2]; sys.path.insert(0, str(ROOT/"scripts")); import runbook
E = ROOT/"apis/examples/existing-host/input-files"; BOOK = E/"runbook"; ENV = "lab"
CHECK = sys.argv[1:] == ["--check"]; OUT = pathlib.Path(tempfile.mkdtemp(prefix="bw-book-")) if CHECK else BOOK
HEAD = "<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->"
ONCE = "<!-- Written once by Bootwright. It is never written again. -->"
O = {"later": "owner"}; OP = {"later": "operation"}
def intro(makes, needs): return f"{HEAD}\n\n| | |\n| --- | --- |\n| Makes | {makes} |\n| Do first | {needs} |\n\nIf the instructions under \"Check\" succeed, this page is done."
def places(kind, name): return lambda g: f"outputs/{kind}/{name}/{g.replace('.', '/')}"

class Service:
    """What `host-services` says for each service."""
    def __init__(self, kind, name, image, program, command, conf, inside, ports, about):
        self.kind, self.name, self.image, self.conf, self.inside, self.ports, self.about = kind, name, image, conf, inside, ports, about
        self.unit = f"bootwright-{kind.lower()}-{name}"; self.folder = f"/var/lib/bootwright-hosted/{ENV}/services/{kind}/{name}"; self.program, self.command = program, command
        self.at = f"outputs/{kind}/{name}"
    def reference(self):
        return [self.image] if "@" in self.image else [self.image.partition(":")[0] + "@", {"later": f"{self.at}/digest"}]
    def configure(self, text): return {"text": "Write the configuration.", "machine": "bastion-01", "file": {"path": f"{self.folder}/{self.conf}", "mode": "0644", "content": text}}
    def act(self, text, checks):
        on = {"machine": "bastion-01"}
        digest = [] if "@" in self.image else [{"text": f"Read the digest of the image `{self.image}`. What follows uses exactly these bytes.",
            "run": ["skopeo", "inspect", "--no-tags", "--format", "{{.Digest}}", f"docker://{self.image}"], "gives": "digest"}]
        unit = [f"[Unit]\nDescription={self.about}\nAfter=network-online.target\nWants=network-online.target\n\n[Container]\nImage=", *self.reference(),
                f"\nContainerName={self.unit}\nLabel=io.bootwright.owner=", O, "/", OP, f"\nNetwork=host\nUser=0\nEntrypoint={self.program}\nExec={self.command}\n"
                f"Volume={self.folder}/{self.conf}:{self.inside}:ro,Z\n\n[Service]\nRestart=always\nTimeoutStartSec=180\n\n[Install]\nWantedBy=multi-user.target\n"]
        ports, port = [f"--add-port={p}" for p in self.ports], self.ports[0].partition("/")[0]
        return [*digest,
            {"text": "See that no other program holds the port on this address.", **on, "run": ["ss", "--listening", "--numeric", "--tcp", "--udp", "--processes", f"sport = :{port} and ( src = 192.0.2.20 or src = 0.0.0.0 or src = [::] )"],
             "expect": "It prints only the line with the names of the columns. When you follow this page again, the service itself is there. Stop when it names another program."},
            {"text": "Install `podman`. Nothing changes when it is there.", **on, "run": ["dnf", "install", "--assumeyes", "podman"]},
            {"text": "Read its version.", **on, "run": ["podman", "--version"], "expect": "It prints 5.0.0 or a newer one. An older one does not know `Entrypoint=` in a unit: stop, and run `dnf upgrade podman` there first."},
            {"text": "Mark the folder of the service with its owner.", **on, "file": {"path": f"{self.folder}/.owner", "content": {"parts": [O, "/", OP, "\n"]}}},
            self.configure(text), *checks,
            {"text": "Write the unit of the container.", **on, "file": {"path": f"/etc/containers/systemd/{self.unit}.container", "mode": "0644", "content": {"parts": unit}}},
            {"text": "Let the service manager read the unit.", **on, "run": ["systemctl", "daemon-reload"]},
            {"text": "Start the service. The first start downloads the image.", **on, "run": ["systemctl", "restart", f"{self.unit}.service"]},
            {"text": "See whether the firewall runs.", **on, "run": ["firewall-cmd", "--state"], "expect": "It prints `running`. Otherwise do not start it, and go on with \"Check\"."},
            {"text": "Make an opening in the firewall for this service. The answer `NAME_CONFLICT` says that it is there already: go on.", **on, "run": ["firewall-cmd", "--permanent", f"--new-service={self.unit}"]},
            {"text": "Mark it with its owner.", **on, "run": ["firewall-cmd", "--permanent", f"--service={self.unit}", {"parts": ["--set-description=", O, "/", OP]}]},
            {"text": "Give it the ports.", **on, "run": ["firewall-cmd", "--permanent", f"--service={self.unit}", *ports]},
            {"text": "Read which interface has the address.", **on, "run": ["ip", "-json", "address", "show", "to", "192.0.2.20"], "gives": "addresses"},
            {"text": "Keep its name.", "run": ["jq", "--raw-output", "--exit-status", ".[0].ifname"], "input": {"later": f"{self.at}/addresses"}, "gives": "interface"},
            {"text": "Read the default zone.", **on, "run": ["firewall-cmd", "--get-default-zone"], "gives": "zone"},
            {"text": "Read the zone of this interface. When the answer is the error `no zone`, go on: the default zone holds.", **on,
             "run": ["firewall-cmd", {"parts": ["--get-zone-of-interface=", {"later": f"{self.at}/interface"}]}], "gives": "zone"},
            {"text": "Use the opening in that zone.", **on, "run": ["firewall-cmd", "--permanent", {"parts": ["--zone=", {"later": f"{self.at}/zone"}]}, f"--add-service={self.unit}"]},
            {"text": "Load the firewall again. Open connections stay.", **on, "run": ["firewall-cmd", "--reload"]}]
    def look(self):
        return [{"text": "See that the service runs.", "machine": "bastion-01", "run": ["systemctl", "is-active", f"{self.unit}.service"], "expect": "It prints `active`."},
                {"text": "Read the mark of its owner.", "machine": "bastion-01", "run": ["podman", "inspect", "--format", '{{index .Config.Labels "io.bootwright.owner"}}', self.unit],
                 "expect": "It prints what `value owner` prints, a `/`, and the id of the pass that made it."}]

names = Service("DNSServer", "names", "docker.io/4km3/dnsmasq@sha256:52e25fb2601156ab66f6a0872c180b285df7cafaa41267d8d65689f066490641", "/usr/sbin/dnsmasq",
                "--keep-in-foreground --conf-file=/etc/dnsmasq.conf", "dnsmasq.conf", "/etc/dnsmasq.conf", ["53/udp", "53/tcp"], "DNS server names")
DNS = "listen-address=192.0.2.20\nport=53\nbind-interfaces\nno-resolv\nno-hosts\ndomain-needed\nbogus-priv\n\nhost-record=bastion-01.example.test,192.0.2.20\n"
front = Service("LoadBalancer", "front", "docker.io/library/haproxy:3.0.8", "/usr/local/sbin/haproxy", "-W -db -f /usr/local/etc/haproxy/haproxy.cfg", "haproxy.cfg",
                "/usr/local/etc/haproxy/haproxy.cfg", ["443/tcp"], "Load balancer front")
def balance(targets):
    return ("global\n  log stdout format raw local0\n\ndefaults\n  mode tcp\n  log global\n  timeout connect 10s\n  timeout client 5m\n  timeout server 5m\n\nfrontend https\n  bind 192.0.2.20:443\n  default_backend https\n\n"
            "backend https\n  balance roundrobin\n" + "".join(f"  server {t} {t}:8443 check\n" for t in targets))
def judge(): return {"text": "Let the program check it.", "machine": "bastion-01", "run": ["podman", "run", "--rm", "--network", "none", "--user", "0", "--entrypoint", front.program, "--volume", f"{front.folder}/haproxy.cfg:{front.inside}:ro,Z",
                     {"parts": front.reference()}, "-c", "-f", front.inside], "expect": "It ends without an error. A warning is no error."}
def same(service, text, what, expect): return {"text": f"Compare the configuration with {what}.", "machine": "bastion-01", "run": ["cmp", "-", f"{service.folder}/{service.conf}"], "input": text, "expect": expect}
NOW = "It prints nothing."
def dns_check():
    ask = [{"text": f"Ask it for a declared name over {how.upper()}.", "run": ["dig", "+short", *more, "@192.0.2.20", "bastion-01.example.test", "A"], "expect": "It prints `192.0.2.20`."} for how, more in (("udp", []), ("tcp", ["+tcp"]))]
    return [*names.look(), same(names, DNS, "the one of this page", NOW), *ask, {"text": "Keep where clients reach it.", "run": ["printf", "%s", '{"clients":"192.0.2.20:53"}'], "gives": "endpoints"}]
def lb_check(): return [*front.look(), same(front, balance(["192.0.2.31", "192.0.2.32"]), "the one of this page", NOW), {"text": "Open a connection from your host.", "run": ["nc", "-z", "-w", "5", "192.0.2.20", "443"], "expect": "It ends without an error. A web server that does not answer yet is no fault of this page."}]

shutil.rmtree(OUT) if not CHECK and (OUT/"input.yaml").is_file() else None
def put(path, text): p = OUT/path; p.parent.mkdir(parents=True, exist_ok=True); p.write_text(text)
def page(owner, place, given, *, makes, needs, title=None):
    kind, name = owner.split("/"); return runbook.Page(owner, title or owner, given, places(kind, name), (), intro(makes, needs), place)
def store(pg):
    put(f"{pg.place}/{pg.owner}.md", pg.markdown())
    for n, text in pg.files.items(): put(f"{pg.place}/{pg.owner}/{n}", text)
    return pg
put("env.sh", (ROOT/"scripts/env.sh").read_text()); put("changes/0001/env.sh", (ROOT/"scripts/env.sh").read_text())
BEFORE = f"""You need a Linux host that reaches the machines, with `bash` and these programs:

| Program | For |
| --- | --- |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
| `openssl` | Ids |
@PROGRAMS@

The work folder is private. It holds the secrets, so never put it into Git. In
each new shell, start with these lines, in the folder of this page:

```sh
export RUN="$HOME/bootwright-runs/{ENV}"
. ./env.sh
```
"""
FOLLOW = """Before the commands of a page, go to its folder, for example
`files @EXAMPLE@`. Stop when a command fails and the page does not say to
go on, or when you do not see what the page says. You can then follow the page
again from its first instruction."""
PASS = """Make the id of this pass. Keep it when you go on after an interruption.

```sh
have operation 2> /dev/null ||
keep operation printf 'op-%s\\n' "$(openssl rand -hex 16)"
```"""
STANDS = """Ask whoever built the platform for a copy of their work folder. When Bootwright
built it, take these values from there. Never make a new one: what stands has the
old one.

| Value | Where Bootwright has it | File in the work folder |
| --- | --- | --- |
| The owner id | `bootwright context current` | `owner` |
| `Secret/machine-key` | `bootwright secret reveal --name machine-key --part <part> --output-file <file>`, for `ssh-privatekey` and `ssh-publickey` | `secrets/machine-key/<part>` |
"""
given = {"owner", "operation"}
key = page("Secret/machine-key", "build", given, makes="The login of Bootwright and of this runbook on `bastion-01`: a value that you bring", needs="[The work folder](../../README.md#before-you-begin)")
key.text += ["## Do", ""]
key.raw("Put the private key for the account `automation` on `bastion-01` into the file `$RUN/secrets/machine-key/ssh-privatekey`, with the mode `0600`.")
key.raw("Make its public part.", ["have secrets/machine-key/ssh-privatekey &&", 'keep secrets/machine-key/ssh-publickey ssh-keygen -y -f "$RUN/secrets/machine-key/ssh-privatekey"'], gives=["secrets/machine-key/ssh-privatekey", "secrets/machine-key/ssh-publickey"])
key.text += ["## Check", ""]; key.raw("See that both parts are there.", ["have secrets/machine-key/ssh-privatekey secrets/machine-key/ssh-publickey"], "It prints nothing.")
key.text += ["## Used by", "", "- [Machine/bastion-01](../Machine/bastion-01.md)", ""]
SSH = "Host bastion-01\n  HostName 192.0.2.20\n  User automation\n  IdentityFile ${RUN}/secrets/machine-key/ssh-privatekey\n  IdentitiesOnly yes\n  UserKnownHostsFile ${RUN}/ssh/bastion-01.known\n  StrictHostKeyChecking yes\n  BatchMode yes\n"
def reach(box, inside):
    box.files["ssh"] = SSH
    box.text += ["## Reach it", ""]
    box.raw("Keep how the machine is reached.", [f'install -D -m 0600 "$PAGES/{inside}Machine/bastion-01/ssh" "$RUN/ssh/bastion-01"'])
    box.raw("Read its host key, and show the fingerprint.", ["keep ssh/bastion-01.seen ssh-keyscan -t ed25519 192.0.2.20 &&", 'ssh-keygen -l -f "$RUN/ssh/bastion-01.seen"'],
            warn="**This trusts something new:** the host key of `192.0.2.20`. Compare the fingerprint with the one that the owner of the machine gives you by another way. Stop when it differs.")
    box.raw("Trust exactly this key.", ['mv -- "$RUN/ssh/bastion-01.seen" "$RUN/ssh/bastion-01.known"'])
    box.text += ["## Check", ""]; box.raw("Run a command as root there.", ["on bastion-01 id --user"], "It prints `0`.")
    return box
box = reach(page("Machine/bastion-01", "build", given, makes="Nothing: others provide `bastion-01`. The page says how to reach it", needs="[Secret/machine-key](../Secret/machine-key.md)"), "build/")
again_box = reach(runbook.Page("Machine/bastion-01", "Machine/bastion-01: reach it", given, places("Machine", "bastion-01"), (), f"{ONCE}\n\nNothing changes on this machine. When the instruction under \"Check\" succeeds with your\nwork folder, you are done here.", "changes/0001"), "")
dns = page("DNSServer/names", "build", given, makes="A DNS server on `bastion-01`, at `192.0.2.20` port 53, with `dnsmasq`", needs="[Machine/bastion-01](../Machine/bastion-01.md)")
dns.part("Do", names.act(DNS, [])); dns.part("Check", dns_check())
lb = page("LoadBalancer/front", "build", given, makes="A load balancer on `bastion-01`, at `192.0.2.20` port 443, with `haproxy`", needs="[Machine/bastion-01](../Machine/bastion-01.md)")
lb.part("Do", front.act(balance(["192.0.2.31", "192.0.2.32"]), [judge()])); lb.part("Check", lb_check())
for one in (key, box, dns, lb): store(one)

up = runbook.Page("LoadBalancer/front", "LoadBalancer/front: change", given, places("LoadBalancer", "front"), (),
  f"{ONCE}\n\n| Field | Before | Now |\n| --- | --- | --- |\n| `spec.frontends[https].addresses` | `192.0.2.31` | `192.0.2.31`, `192.0.2.32` |\n\nThis changes the load balancer in place. Open connections end once, and clients connect again.", "changes/0001")
again = [{"text": "Read the image that runs, so that this change keeps it.", "machine": "bastion-01", "run": ["podman", "inspect", "--format", "{{.ImageDigest}}", front.unit], "gives": "digest"}]
up.part("Look first", [same(front, balance(["192.0.2.31"]), "the one from before this change", "It prints nothing: go on. When it prints a difference, follow \"Check\". If that succeeds, this change is done already. If it fails too, stop: somebody changed the load balancer in another way. When you stopped in the middle of this page before, skip this and begin again with \"Do\".")])
up.part("Do", [*again, front.configure(balance(["192.0.2.31", "192.0.2.32"])), judge(), {"text": "Start the service with it.", "machine": "bastion-01", "run": ["systemctl", "restart", f"{front.unit}.service"]}])
up.part("Check", lb_check()); store(up); store(again_box)

docs = []
for path in ("environment.yaml", "bastion-01.yaml", "names.yaml", "front.yaml", "secrets.yaml"):
    docs += [(yaml.safe_load(d)["kind"], d.strip("\n") + "\n") for d in (E/path).read_text().split("\n---\n")]
order = ["Environment", "Secret", "Machine", "DNSServer", "LoadBalancer"]
put("input.yaml", "---\n".join(t for _, t in sorted(docs, key=lambda x: order.index(x[0]))))
put("changes/0001/README.md", f"""# Change 0001

{ONCE}

For a platform that was built before this change. This folder has everything that
you need.

| Order | Object | What changed | Do |
| --- | --- | --- | --- |
| 1 | `Machine/bastion-01` | Nothing | [Reach it](Machine/bastion-01.md) |
| 2 | `LoadBalancer/front` | A second web server: `spec.frontends[https].addresses` | [Change it in place](LoadBalancer/front.md) |

Nothing is to remove.

## Before you begin

{BEFORE.replace("@PROGRAMS@", "| `nc` | `LoadBalancer/front` |")}
You need the work folder with which this platform was built. {STANDS}
Begin a new pass:

```sh
keep operation printf 'op-%s\\n' "$(openssl rand -hex 16)"
```

{FOLLOW.replace("@EXAMPLE@", "LoadBalancer/front")}
""")
put("notes/done.md", "# What is done\n\nThis file belongs to people. Bootwright never writes it.\n\n| When | Platform | What | Who |\n| --- | --- | --- | --- |\n| 2026-12-21 | lab | `build/`, at the commit before change 0001 | A. Example |\n")
PROGRAMS = "| `jq` | `DNSServer/names`, `LoadBalancer/front` |\n| `dig` | `DNSServer/names` |\n| `nc`, `skopeo` | `LoadBalancer/front` |"
hand = [(p.owner, t) for p in (key, box, dns, lb) for t in p.byhand]
put("README.md", f"""# Runbook of `{ENV}`

{HEAD}

These pages say how a person makes what the input files beside this folder
describe, with the tools of the vendors and without Bootwright. The result is the
same as after `bootwright apply`.

**Who provisions: both.** Bootwright changes this platform. Follow the pages only
while nobody runs `bootwright apply`. The next `apply` shows what you changed by
hand.

| You have | Do |
| --- | --- |
| Nothing yet | [Build it](#build) |
| The platform, built from older input files | Each [change](#changes) that it did not get yet, in their order |
| The platform, and no work folder | [Fill one](#the-platform-stands-and-you-have-no-work-folder) first |

Write what you did into [notes/](notes/done.md). Everything else here is written
by Bootwright, together with each change of the input files.

## Before you begin

{BEFORE.replace("@PROGRAMS@", PROGRAMS)}
### Nothing is built yet

Make the id that marks what you build. Keep it for as long as the platform
stands: with it, Bootwright can take over later.

```sh
have owner 2> /dev/null ||
keep owner printf 'ctx-%s\\n' "$(openssl rand -hex 16)"
```

{PASS}

{FOLLOW.replace("@EXAMPLE@", "DNSServer/names")}

### The platform stands, and you have no work folder

{STANDS}
Then follow only "Reach it" and "Check" of each page, in the order of
[Build](#build). They change nothing on the platform.

## Bring

| Value | File in the work folder |
| --- | --- |
| The private key for `automation` on `bastion-01` | `secrets/machine-key/ssh-privatekey` |

By hand, without a command: [Secret/machine-key](build/Secret/machine-key.md),
instruction 1.

## Build

| Order | Page | After |
| --- | --- | --- |
| 1 | [Secret/machine-key](build/Secret/machine-key.md) | |
| 2 | [Machine/bastion-01](build/Machine/bastion-01.md) | 1 |
| 3 | [DNSServer/names](build/DNSServer/names.md) | 2 |
| 3 | [LoadBalancer/front](build/LoadBalancer/front.md) | 2 |

Pages with the same number can be followed at the same time.

## Changes

| Change | What it does |
| --- | --- |
| [0001](changes/0001/README.md) | `LoadBalancer/front`: a second web server |

## Written with

| | Version |
| --- | --- |
| Bootwright | 0.1.0 |
| `dnsmasq` | 0.1.0 |
| `haproxy` | 0.1.0 |
| `host-services` | 0.1.0 |
""")
print(sum(1 for p in OUT.rglob("*") if p.is_file()), "files,", len(hand), "by hand")
if CHECK:
    files = lambda root: {str(p.relative_to(root)) for p in root.rglob("*") if p.is_file()}
    wrong = sorted(files(OUT) ^ files(BOOK)) + filecmp.cmpfiles(OUT, BOOK, sorted(files(OUT) & files(BOOK)), shallow=False)[1]; shutil.rmtree(OUT)
    sys.exit(f"the runbook of the example differs, run make-example.py: {wrong}" if wrong else 0)
