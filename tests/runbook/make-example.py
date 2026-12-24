"""Write the runbook of the example `existing-host`, with the small writer. The instructions of the two services are what their
extensions would give. `--check` writes it elsewhere and fails when the one of the example differs."""
import filecmp
import pathlib
import shutil
import sys
import tempfile

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

INPUT, ENV = ROOT / "apis/examples/existing-host/input-files", "lab"
BOOK, CHECK = INPUT / "runbook", sys.argv[1:] == ["--check"]
OUT = pathlib.Path(tempfile.mkdtemp(prefix="bw-book-")) if CHECK else BOOK
HEAD = "<!-- Written by Bootwright. What you change here is lost: use `notes/`. -->"
ONCE = "<!-- Written once by Bootwright. It is never written again. -->"
HOST = {"machine": "bastion-01"}
KEY, HOST_KEY = "secrets/machine-key/ssh-privatekey", "outputs/Machine/bastion-01/host-key"
MACHINE = {"user": ("The account for the login", "automation"), "address": ("Where it answers", "192.0.2.20")}


class Service:
    """What `host-services` says for each service. A value of the input is always a `Later`."""

    def __init__(self, kind, name, image, program, command, conf, inside, protocols, values):
        self.kind, self.name, self.program, self.command, self.conf, self.inside, self.protocols = kind, name, program, command, conf, inside, protocols
        self.unit, self.pinned = f"bootwright-{kind.lower()}-{name}", "@" in image
        folder = f"/var/lib/bootwright-hosted/{ENV}/services/{kind}/{name}"
        self.values = {"folder": ("Its folder on the machine", folder), "image": ("Its container image", image)}
        if not self.pinned:
            self.values["repository"] = ("The image without its tag", image.rpartition(":")[0])
        self.values |= values
        self.reference = [self.value("image")] if self.pinned else [self.value("repository"), "@", self.found("digest")]

    def value(self, name):
        return {"later": f"values/{name}"}

    def found(self, name):
        return {"later": f"outputs/{self.kind}/{self.name}/{name}"}

    def told(self):
        return {name: {"text": text, "value": value} for name, (text, value) in self.values.items()}

    def at(self, file):
        return {"parts": [self.value("folder"), f"/{file}"]}

    def write(self, conf, checks=()):
        return {"title": "Write the configuration", "do": [{**HOST, "file": {"path": self.at(self.conf), "mode": "0644", "content": conf}}, *checks]}

    def act(self, conf, checks=()):
        unit = ["[Unit]\nDescription=", f"{self.kind} {self.name}", "\nAfter=network-online.target\nWants=network-online.target\n\n[Container]\nImage=", *self.reference,
                f"\nContainerName={self.unit}\nLabel=io.bootwright.owner=", {"later": "owner"}, "/", {"later": "operation"}, f"\nNetwork=host\nUser=0\nEntrypoint={self.program}\nExec={self.command}\nVolume=",
                self.value("folder"), f"/{self.conf}:{self.inside}:ro,Z\n\n[Service]\nRestart=always\nTimeoutStartSec=180\n\n[Install]\nWantedBy=multi-user.target\n"]
        busy = {"parts": ["sport = :", self.value("port"), " and ( src = ", self.value("address"), " or src = 0.0.0.0 or src = [::] )"]}
        wall = lambda *words: {**HOST, "run": ["firewall-cmd", "--permanent", *words]}  # noqa: E731
        digest = [] if self.pinned else [
            {"title": "Read which image the tag names today", "about": "What follows uses exactly these bytes.",
             "do": [{"run": ["skopeo", "inspect", "--no-tags", "--format", "{{.Digest}}", {"parts": ["docker://", self.value("image")]}], "gives": "digest"}]}]
        return [
            *digest,
            {"title": "See that the port is free", "about": "It stops when another program holds the port. When the service itself runs already, it goes on.",
             "do": [{**HOST, "unless": ["systemctl", "is-active", f"{self.unit}.service"], "run": ["ss", "--no-header", "--listening", "--numeric", "--tcp", "--udp", "--processes", busy], "prints": ""}]},
            {"title": "Install `podman`", "about": "It stops when the version is older than 5.0: such a one does not know `Entrypoint=` in a unit.",
             "do": [{**HOST, "run": ["dnf", "install", "--assumeyes", "podman"]}, {**HOST, "run": ["podman", "--version"], "matches": r"^podman version ([5-9]|[1-9][0-9]+)\."}]},
            self.write(conf, checks),
            {"title": "Write the unit of the container", "about": "The first file and the label name the owner. By them, Bootwright knows the service as its own.",
             "do": [{**HOST, "file": {"path": self.at(".owner"), "content": {"parts": [{"later": "owner"}, "/", {"later": "operation"}, "\n"]}}},
                    {**HOST, "file": {"path": f"/etc/containers/systemd/{self.unit}.container", "mode": "0644", "content": {"parts": unit}}}]},
            {"title": "Start the service", "about": "The first start downloads the image. This can take some minutes.",
             "do": [{**HOST, "run": ["systemctl", "daemon-reload"]}, {**HOST, "run": ["systemctl", "restart", f"{self.unit}.service"]}]},
            {"title": "Open the firewall", "about": "Only on a machine where the firewall runs. Open connections stay.",
             "when": {**HOST, "run": ["firewall-cmd", "--state"]},
             "do": [{**wall(f"--new-service={self.unit}"), "unless": ["firewall-cmd", "--permanent", f"--info-service={self.unit}"]},
                    wall(f"--service={self.unit}", {"parts": ["--set-description=", {"later": "owner"}, "/", {"later": "operation"}]}),
                    wall(f"--service={self.unit}", *({"parts": ["--add-port=", self.value("port"), f"/{one}"]} for one in self.protocols)),
                    {**HOST, "run": ["ip", "-json", "address", "show", "to", self.value("address")], "gives": "links"},
                    {"run": ["jq", "--raw-output", "--exit-status", ".[0].ifname"], "input": self.found("links"), "gives": "interface"},
                    {**HOST, "run": ["firewall-cmd", {"parts": ["--get-zone-of-interface=", self.found("interface")]}], "or": ["firewall-cmd", "--get-default-zone"], "gives": "zone"},
                    wall({"parts": ["--zone=", self.found("zone")]}, f"--add-service={self.unit}"),
                    {**HOST, "run": ["firewall-cmd", "--reload"]}]}]

    def same(self, conf, title="Compare the configuration"):
        return {"title": title, "do": [{**HOST, "run": ["cmp", "-", self.at(self.conf)], "input": conf}]}

    def look(self, conf):
        """An owner mark is the context id, a slash and the id of the pass. Only the first part has to be the same."""
        return [{"title": "See that the service runs", "do": [{**HOST, "run": ["systemctl", "is-active", f"{self.unit}.service"], "prints": "active"}]},
                {"title": "See that it is ours", "do": [{**HOST, "run": ["podman", "inspect", "--format", '{{slice (index .Config.Labels "io.bootwright.owner") 0 36}}', self.unit], "prints": {"later": "owner"}}]},
                self.same(conf)]


names = Service("DNSServer", "names", "docker.io/4km3/dnsmasq@sha256:52e25fb2601156ab66f6a0872c180b285df7cafaa41267d8d65689f066490641", "/usr/sbin/dnsmasq",
                "--keep-in-foreground --conf-file=/etc/dnsmasq.conf", "dnsmasq.conf", "/etc/dnsmasq.conf", ["udp", "tcp"],
                {"address": ("Where it listens", "192.0.2.20"), "port": ("Its port", "53"),
                 "record-1-name": ("The first name that it serves", "bastion-01.example.test"), "record-1-address": ("The address of this name", "192.0.2.20")})
DNS = {"parts": ["listen-address=", names.value("address"), "\nport=", names.value("port"), "\nbind-interfaces\nno-resolv\nno-hosts\ndomain-needed\nbogus-priv\n\nhost-record=",
                 names.value("record-1-name"), ",", names.value("record-1-address"), "\n"]}
TARGETS = ("192.0.2.31", "192.0.2.32")


def balancer(targets):
    more = {f"target-{n}": (f"The address of web server {n}", one) for n, one in enumerate(targets, 1)}
    return Service("LoadBalancer", "front", "docker.io/library/haproxy:3.0.8", "/usr/local/sbin/haproxy", "-W -db -f /usr/local/etc/haproxy/haproxy.cfg", "haproxy.cfg",
                   "/usr/local/etc/haproxy/haproxy.cfg", ["tcp"], {"address": ("Where clients connect", "192.0.2.20"), "port": ("Their port", "443"), "target-port": ("The port of the web servers", "8443"), **more})


def balance(service):
    servers = [part for name in service.values if name.startswith("target-") and name != "target-port"
               for part in (f"  server {name} ", service.value(name), ":", service.value("target-port"), " check\n")]
    return {"parts": ["global\n  log stdout format raw local0\n\ndefaults\n  mode tcp\n  log global\n  timeout connect 10s\n  timeout client 5m\n  timeout server 5m\n\nfrontend https\n  bind ",
                      service.value("address"), ":", service.value("port"), "\n  default_backend https\n\nbackend https\n  balance roundrobin\n", *servers]}


def judge(service):
    """The program itself checks the file, before anything starts with it."""
    return [{**HOST, "run": ["podman", "run", "--rm", "--network", "none", "--user", "0", "--entrypoint", service.program, "--volume",
                             {"parts": [service.value("folder"), f"/{service.conf}:{service.inside}:ro,Z"]}, {"parts": service.reference}, "-c", "-f", service.inside]}]


def dns_check():
    ask = [{"run": ["dig", "+short", *more, "-p", names.value("port"), {"parts": ["@", names.value("address")]}, names.value("record-1-name"), "A"], "prints": names.value("record-1-address")} for more in ([], ["+tcp"])]
    ends = {"parts": ['{"clients":"', names.value("address"), ":", names.value("port"), '"}']}
    return [*names.look(DNS), {"title": "Ask it for a name", "about": "Over UDP and over TCP, from your host.", "do": ask}, {"title": "Keep where clients reach it", "do": [{"run": ["printf", "%s", ends], "gives": "endpoints"}]}]


def lb_check(service):
    return [*service.look(balance(service)), {"title": "Connect to it", "about": "From your host. A web server that does not answer yet is no fault of this page.",
                                              "do": [{"run": ["nc", "-z", "-w", "5", service.value("address"), service.value("port")]}]}]


def put(path, text):
    place = OUT / path
    place.parent.mkdir(parents=True, exist_ok=True)
    place.write_text(text)


def intro(makes, needs):
    return f"{HEAD}\n\n| | |\n| --- | --- |\n| **Makes** | {makes} |\n| **Do first** | {needs} |"


class Book:
    """The pages of one folder, with one name for each value."""

    def __init__(self, place):
        self.place, self.names, self.pages = place, runbook.Names(), []

    def write(self, make):
        """`make` adds the pages. It runs again when two values want one name."""
        while not self.pages or self.names.again():
            self.pages = []
            make(self)
        for page in self.pages:
            put(f"{self.place}/{page.owner}.md", page.markdown())
            for name, text in page.files.items():
                put(f"{self.place}/{page.owner}/{name}", text)

    def page(self, owner, title, text):
        kind, name = owner.split("/")
        self.pages.append(runbook.Page(owner, title, {"owner", "operation", KEY, HOST_KEY}, lambda gives: f"outputs/{kind}/{name}/{gives}", (), text, self.place, self.names))
        return self.pages[-1]

    def machine(self, title, text):
        """The page that the core writes for a machine of others."""
        page, name = self.page("Machine/bastion-01", title, text), self.names.variable
        page.declare({one: {"text": about, "value": value} for one, (about, value) in MACHINE.items()})
        address, seen, trusted = name("values/Machine/bastion-01/address"), name("outputs/Machine/bastion-01/seen"), name(HOST_KEY)
        page.text += ["## Reach it", ""]
        page.raw("Read its host key", f'need {address} &&\n{{ given {trusted} ||\n  {{ {seen}=$(ssh-keyscan -t ed25519 "${address}" | cut --delimiter=" " --fields=2-) && need {seen} &&\n    printf \'host %s\\n\' "${seen}" | ssh-keygen -l -f -; }}; }}',
                 expect="It prints the fingerprint. It prints nothing when you trusted the key before: then go on with \"Check\".")
        page.raw("Compare the fingerprint", about="Compare it with the one that the owner of the machine gives you in another way, for example from its console. Stop when it differs.")
        page.raw("Trust exactly this key", f'{{ given {trusted} || {{ need {seen} && {trusted}=${seen} && save {trusted}; }}; }} &&\n{self.reach()}',
                 effect="**This trusts something new.** The host key that you just compared.")
        page.text += ["## Check", ""]
        page.raw("Run a command as root there", f'prints 0 on "${name("machines/bastion-01")}" id --user')
        return page

    def reach(self):
        name = self.names.variable
        return runbook.lines([f'"${name("machines/bastion-01")}"', f'"${name("values/Machine/bastion-01/user")}"', f'"${name("values/Machine/bastion-01/address")}"', name(KEY), name(HOST_KEY)], "machine")

    def variables(self, work):
        """The block that sets every variable (RUNBOOK-39)."""
        name = self.names.variable
        out = ["{", "# This runbook", f"ENVIRONMENT={ENV}", f"WORK=$HOME/bootwright-runs/{work}", ". ./functions.sh",
               "OWNER=$(bootwright context current -o json |", '  jq --raw-output --exit-status --arg name "$ENVIRONMENT" \'.result | select(.name == $name) | .id\')', "",
               "# Secret/machine-key", runbook.fetch(self.names, KEY)]
        needed = ["OWNER", name(KEY)]
        for page in self.pages:
            out += ["", f"# {page.owner}"] + ([f"{name('machines/' + page.owner.split('/')[1])}={page.owner.split('/')[1]}"] if page.owner.startswith("Machine/") else [])
            out += [runbook.assign(self.names, page.values)]
        return "\n".join([*out, "", "# What an earlier shell found", "load", "given PASS || { PASS=op-$(openssl rand -hex 16) && save PASS; }", self.reach(), "", f"need {' '.join(needed)} && echo ready", "}"])


def build(book):
    first = "[The variables](../../README.md#2-set-the-variables)"
    book.machine("Machine/bastion-01", intro("Nothing: others provide this machine. The page says how you reach it", first))
    after = "[Machine/bastion-01](../Machine/bastion-01.md)"
    page = book.page("DNSServer/names", "DNSServer/names", intro("A DNS server on `bastion-01`, with `dnsmasq`", after))
    page.part("Do", names.act(DNS), names.told())
    page.part("Check", dns_check(), names.told())
    front = balancer(TARGETS)
    page = book.page("LoadBalancer/front", "LoadBalancer/front", intro("A load balancer on `bastion-01`, with `haproxy`", after))
    page.part("Do", front.act(balance(front), judge(front)), front.told())
    page.part("Check", lb_check(front), front.told())


def change(book):
    book.machine("Machine/bastion-01: reach it", f"{ONCE}\n\nNothing changes on this machine.")
    old, new, name = balancer(TARGETS[:1]), balancer(TARGETS), lambda one: f"`${book.names.variable('values/LoadBalancer/front/' + one)}`"
    page = book.page("LoadBalancer/front", "LoadBalancer/front: change it in place", f"{ONCE}\n\n| Field | Before | Now |\n| --- | --- | --- |\n"
                     f"| `spec.frontends[https].addresses` | {name('target-1')} | {name('target-1')}, {name('target-2')} |\n\nOpen connections end once, and clients connect again.\n\n"
                     "When you stopped in the middle of this page before, begin again with \"Do\".")
    page.declare(new.told())
    page.part("Look first", [old.same(balance(old), "See that nobody changed it since") | {
        "expect": "When this fails, follow \"Check\". If that succeeds, this change is done already. If it fails too, stop: somebody changed the load balancer in another way."}], old.told())
    running = {"title": "Read which image runs", "about": "This change keeps it.", "do": [{**HOST, "run": ["podman", "inspect", "--format", "{{.ImageDigest}}", new.unit], "gives": "digest"}]}
    page.part("Do", [running, new.write(balance(new), judge(new)), {"title": "Start the service with it", "do": [{**HOST, "run": ["systemctl", "restart", f"{new.unit}.service"]}]}], new.told())
    page.part("Check", lb_check(new), new.told())


if not CHECK and (OUT / "input.yaml").is_file():
    shutil.rmtree(OUT)
functions = (ROOT / "scripts/functions.sh").read_text()
put("functions.sh", functions)
put("changes/0001/functions.sh", functions)
pages, one = Book("build"), Book("changes/0001")
pages.write(build)
one.write(change)

docs = []
for path in ("environment.yaml", "bastion-01.yaml", "names.yaml", "front.yaml", "secrets.yaml"):
    docs += [(yaml.safe_load(d)["kind"], d.strip("\n") + "\n") for d in (INPUT / path).read_text().split("\n---\n")]
order = ["Environment", "Secret", "Machine", "DNSServer", "LoadBalancer"]
put("input.yaml", "---\n".join(text for _, text in sorted(docs, key=lambda x: order.index(x[0]))))


def ready(programs):
    return f"""You work on a Linux host that reaches the machines, in `bash`. It needs these
programs:

| Program | For |
| --- | --- |
| `bootwright` | The variables: it has the secrets and the owner id |
| `jq`, `openssl` | The variables |
| `ssh`, `ssh-keygen`, `ssh-keyscan` | Every machine |
{programs}"""


def variables(book, work):
    return f"""Open a shell in this folder and paste this block. Do it again in each new shell.
No other page and no file beside a page holds a value: they name these variables.

```sh
{book.variables(work)}
```

It prints `ready`. Otherwise the message names what is missing.

- **Secrets** come from the keyring of Bootwright. When you keep them in another
  vault, put its command on the right side of the `=`. Never write a secret here.
- **What a page finds**, such as an id, it saves in `$WORK`, and `load` reads it
  in the next shell. A tool that needs a folder of its own has it there too, and
  that can hold a secret. So the folder is private: never put it into Git, and
  delete it when everything is built.
"""


FOLLOW = """On each page, paste the blocks in their order, one at a time. The commands judge
the result themselves. A block that worked ends with `ok`. Without `ok` it failed,
and the rest of it did not run: stop, find the cause, and begin the page again.
Following a page twice does no harm."""

put("changes/0001/README.md", f"""# Change 0001

{ONCE}

A second web server behind the load balancer. This is for a platform that was
built before this change. This folder has everything that you need.

## 1. Get ready

{ready("| `nc` | `LoadBalancer/front` |")}

The context `{ENV}` is the current one (`bootwright context use --name {ENV}`).

## 2. Set the variables

{variables(one, ENV + "-0001")}
## 3. Change

{FOLLOW}

| Order | Page | What changed |
| --- | --- | --- |
| 1 | [Machine/bastion-01](Machine/bastion-01.md) | Nothing: reach it |
| 2 | [LoadBalancer/front](LoadBalancer/front.md) | A second web server: `spec.frontends[https].addresses` |

Nothing is to remove.
""")
put("notes/done.md", "# What is done\n\nThis file belongs to people. Bootwright never writes it.\n\n| When | Platform | What | Who |\n| --- | --- | --- | --- |\n| 2026-12-21 | lab | `build/`, at the commit before change 0001 | A. Example |\n")
hand = [f"| [{page.owner}](build/{page.owner}.md) | {title} |" for page in pages.pages for title in page.byhand]
put("README.md", f"""# Runbook of `{ENV}`

{HEAD}

Follow this runbook from top to bottom, and you have what `bootwright apply`
makes from the input files beside this folder. Each page uses the tools of the
vendors.

> **Who provisions: both.** Bootwright changes this platform too. Follow the pages
> only while nobody runs `bootwright apply`. The next `apply` shows what you
> changed by hand.

| You have | Do |
| --- | --- |
| Nothing yet | [1. Get ready](#1-get-ready), [2. Set the variables](#2-set-the-variables), [3. Build](#3-build) |
| The platform, built from older input files | Each [change](#4-changes) that it did not get yet, in their order |
| The platform, and it is new to you | Steps 1 and 2. Then "Reach it" and "Check" of each page: they change nothing |

## 1. Get ready

{ready('''| `dig` | `DNSServer/names` |
| `nc`, `skopeo` | `LoadBalancer/front` |''')}

Make the context, when this host has none for this platform yet. In the folder of
the input files:

```sh
bootwright context init --name {ENV} --from-dir .
```

Then select it, and see which secrets have no value yet:

```sh
bootwright context use --name {ENV}
bootwright secret list
```

Give each one its value once.

| Secret | What it is | Give it |
| --- | --- | --- |
| `machine-key` | The key pair for the login on `bastion-01`. You bring it. | `bootwright secret set --name machine-key --part ssh-privatekey --from-file <file>` |

> **The platform stands already, and this host has no context for it?** Never make
> new values: what stands has the old ones. Restore a backup of its context
> (`bootwright recovery restore --from-file <file>`), or work on the host that has
> the context.

## 2. Set the variables

{variables(pages, ENV)}
## 3. Build

{FOLLOW}

| Order | Page | After |
| --- | --- | --- |
| 1 | [Machine/bastion-01](build/Machine/bastion-01.md) | |
| 2 | [DNSServer/names](build/DNSServer/names.md) | 1 |
| 2 | [LoadBalancer/front](build/LoadBalancer/front.md) | 1 |

Pages with the same number can be followed at the same time. These have work by
hand:

| Page | What |
| --- | --- |
{chr(10).join(hand)}

Write what you did into [notes/](notes/done.md). Everything else here is written
by Bootwright, together with each change of the input files.

## 4. Changes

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
    def files(root):
        return {str(p.relative_to(root)) for p in root.rglob("*") if p.is_file()}
    wrong = sorted(files(OUT) ^ files(BOOK)) + filecmp.cmpfiles(OUT, BOOK, sorted(files(OUT) & files(BOOK)), shallow=False)[1]
    shutil.rmtree(OUT)
    sys.exit(f"the runbook of the example differs, run make-example.py: {wrong}" if wrong else 0)
