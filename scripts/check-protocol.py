#!/usr/bin/env python3
"""Make real calls of the protocol, to an implementation and a fake of its product.

    python3 -I scripts/check-protocol.py [--case TEXT]... [EXTENSION_DIR]
    podman unshare python3 -I scripts/check-protocol.py --account 1234

A small runner that shows that the protocol can be carried out. It is no part
of Bootwright. It packs the extension, adds it to a catalog in a temporary
folder and runs the cases of HARNESS-10 from there, as the calling account:
`validate`, `plan`, `observe`, `act` and `undo`. `bubblewrap` enforces the
rights (PROTOCOL-12). For the extension `fake`, the default, it also checks
that the runner notices each fault that `fake` can make.

With `--account` it runs as root, and each call becomes that user id first, as
Bootwright does with `bootwright-call`. `podman unshare` gives a root for this
that has no power outside of its own namespace.

It runs programs, and playbooks with a copy of the Ansible of this host. It lends
the fake machines that the product names. It gives no login of a cluster, no
right `root`, no client program, and nothing of another extension or of
`python/`: an implementation or operation that needs one is named as not
covered. A fake machine speaks no SSH, so the inventory of a playbook is empty
here (PROTOCOL-19). Of another object the runner knows only the name and the
`spec`, it lends no evidence file, and it keeps no file that an output names.
`--case` runs only the cases whose line holds that text.
Exit status 1 when a case fails, or none can run.
"""
import argparse
import base64
import contextlib
import gzip
import hashlib
import importlib.util
import io
import json
import os
import pathlib
import platform
import re
import select
import shutil
import signal
import stat
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request
import uuid
from concurrent.futures import ThreadPoolExecutor

import yaml
from jsonschema import Draft202012Validator

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import runbook  # noqa: E402
FAKE = HERE.parent / "tests/fake"
GRACE = 5  # seconds from SIGTERM to SIGKILL (PROTOCOL-5)
RECORD, LIMITS, WARNINGS = 64 * 1024, {"group": 4096, "other": 64}, 16  # PROTOCOL-7
OUTPUT = 1024 * 1024  # PROTOCOL-18
PLATFORM = f"linux-{ {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine(), platform.machine()) }"
OURS, OTHERS = "ctx-" + "0" * 31 + "1", "ctx-" + "0" * 31 + "2"
TYPES = {"string": str, "integer": int, "boolean": bool, "list": list, "map": dict}
SECRET = "synthetic-password"
PARTS = {"usernamePassword": {"username": "admin", "password": SECRET}, "token": {"token": SECRET}}  # what this runner can make up
FULL = {"validate": "findings", "plan": "steps", "runbook": "outcome"}  # the member that a `completed` record of the operation needs, else `evidence`
CASES, FAULTS = {}, {"Network": {}, "NTPServer": {}}  # the faults are those of `fake`
LEFT_OUT = ("tests", "knowledge")
COLLECTIONS = "/run/bootwright/collections/ansible_collections/bootwright"
QUIET = {"ANSIBLE_NOCOLOR": "1", "ANSIBLE_LOCALHOST_WARNING": "0", "ANSIBLE_INVENTORY_UNPARSED_WARNING": "0"}


class Failed(Exception):
    """A case did not go as the rules ask."""


class Refused(Exception):
    """The catalog does not take the package, or the runner does not start the call."""


class NotCovered(Exception):
    """This runner cannot do what the implementation needs."""


def definitions():
    """The module that reads the definitions, from beside this file."""
    spec = importlib.util.spec_from_file_location("check_apis", HERE / "check-apis.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def check(schema, value, what):
    error = next(Draft202012Validator(schema).iter_errors(value), None)
    if error:
        raise Failed(f"{what}: {error.json_path}: {error.message[:160]}")


def at(spec, path):
    """The value at a path of field names."""
    for part in path.split("."):
        spec = spec.get(part) if isinstance(spec, dict) else None
    return spec


def changed(spec, fields):
    """The `spec` with other values. A map goes into the map that is there."""
    return {**spec, **{k: changed(spec[k], v) if isinstance(v, dict) and isinstance(spec.get(k), dict) else v for k, v in fields.items()}}


def need(holds, message):
    if not holds:
        raise Failed(message)


def ansible(folder):
    """Copy the Ansible of this host into a folder, as Bootwright brings its own. Says whether there is one."""
    if program := shutil.which("ansible-playbook"):
        version = subprocess.run([program, "--version"], capture_output=True, text=True, stdin=subprocess.DEVNULL).stdout
        if place := re.search(r"ansible python module location = (.+)/ansible$", version, re.M):
            for name in ("ansible", "jinja2", "markupsafe", "yaml", "_yaml", "packaging"):  # the others can come with Python
                if (found := pathlib.Path(place[1], name)).is_dir():
                    shutil.copytree(found, folder / name)
            for path in folder.rglob("*"):
                path.chmod(0o755)
            return True
    return False


def data(value):
    """A value that Ansible never templates (PROTOCOL-2)."""
    if isinstance(value, dict):
        return {key: data(one) for key, one in value.items()}
    if isinstance(value, list):
        return [data(one) for one in value]
    return {"__ansible_unsafe": value} if isinstance(value, str) else value


# ------------------------------------------------------------------ package and catalog
def pack(folder):
    """The `tar` stream of an extension: the same bytes for the same names, contents and modes (EXTENSIONS-8)."""
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode="w") as archive:
        for path in sorted(folder.rglob("*")):
            name = path.relative_to(folder)
            if name.parts[0] in LEFT_OUT:
                continue
            if "__pycache__" in name.parts:
                raise Refused(f"content: {name} is a Python bytecode cache")
            entry = archive.gettarinfo(path, str(name))
            if not (entry.isreg() or entry.isdir()):
                raise Refused(f"content: {name} is a link or a special file")
            entry.uid = entry.gid = entry.mtime = 0
            entry.uname = entry.gname = ""
            entry.mode = 0o755 if entry.isdir() or path.stat().st_mode & 0o100 else 0o644
            archive.addfile(entry, path.open("rb") if entry.isreg() else None)
    return data.getvalue()


class Catalog:
    """Archive, tree and entry, in the layout of the spec of extensions."""

    def __init__(self, root):
        self.root = root
        (root / "trees").mkdir(parents=True)

    def add(self, name, version, archive):
        """The identity is the SHA-256 of the packed content, never that of the compressed file (EXTENSIONS-8)."""
        place = self.root / "extensions" / name
        with tempfile.TemporaryDirectory(dir=self.root) as folder:
            self.unpack(archive, pathlib.Path(folder) / "tree")
            digest = hashlib.sha256(pack(pathlib.Path(folder) / "tree")).hexdigest()
        entry = place / f"{version}.json"
        if entry.exists() and json.loads(entry.read_text())["sha256"] != digest:
            raise Refused(f"other content under the known name and version {name} {version}")
        place.mkdir(parents=True, exist_ok=True)
        (place / f"{version}.tar.gz").write_bytes(archive)
        entry.write_text(json.dumps({"sha256": digest, "size": len(archive), "origin": "check-protocol"}))  # last (EXTENSIONS-19)
        return digest

    @staticmethod
    def unpack(archive, tree):
        with tarfile.open(fileobj=io.BytesIO(archive), mode="r:gz") as packed:
            for member in packed:
                if not (member.isreg() or member.isdir()):
                    raise Refused(f"content: {member.name} is a link or a special file")
                if ".." in member.name.split("/"):
                    raise Refused(f"content: {member.name} is an unsafe path")
            packed.extractall(tree, filter="data")
        for name in LEFT_OUT:
            if (tree / name).exists():  # the identity would not show it (EXTENSIONS-23)
                raise Refused(f"content: {name} is no part of a package")

    def tree(self, name, version):
        """The tree of an entry, made again when it differs from the archive (EXTENSIONS-19)."""
        place = self.root / "extensions" / name
        if not (place / f"{version}.json").exists():
            raise Refused(f"no entry for {name} {version}")
        digest = json.loads((place / f"{version}.json").read_text())["sha256"]
        tree = self.root / "trees" / digest
        with contextlib.suppress(OSError, Refused):
            if hashlib.sha256(pack(tree)).hexdigest() == digest:
                return tree
        shutil.rmtree(tree, ignore_errors=True)
        self.unpack((place / f"{version}.tar.gz").read_bytes(), tree)
        return tree


# ------------------------------------------------------------------ what a call leaves
def taken(folder, name, account):
    """One output (PROTOCOL-18). A link is not followed, and a pipe or a device never blocks the core."""
    wrong = Failed(f"the output {name} is no plain file of the call (PROTOCOL-18)")
    place = os.open(folder, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        number = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=place)
    except OSError:
        raise wrong from None
    finally:
        os.close(place)
    with os.fdopen(number, "rb") as file:
        found = os.fstat(number)
        if not stat.S_ISREG(found.st_mode) or found.st_nlink != 1 or found.st_uid != account:
            raise wrong
        data = file.read(OUTPUT + 1)
    need(len(data) <= OUTPUT, f"the output {name} has more than 1 MiB (PROTOCOL-18)")
    return data.decode()


def redacted(value, secrets):
    """PROTOCOL-13: no value of a Secret, and no control character, in a text."""
    if isinstance(value, dict):
        return {k: redacted(v, secrets) for k, v in value.items()}
    if isinstance(value, list):
        return [redacted(v, secrets) for v in value]
    if not isinstance(value, str):
        return value
    for secret in secrets:
        value = value.replace(secret, "[redacted]")
    return "".join(c if c.isprintable() or c == "\n" else f"\\x{ord(c):02x}" for c in value)


def inside(namespace):
    """The processes in the process namespace of a call (SAFETY-60)."""
    found = []
    for place in pathlib.Path("/proc").iterdir():
        with contextlib.suppress(OSError):
            if namespace and place.name.isdigit() and os.stat(place / "ns/pid").st_ino == namespace:
                found.append(int(place.name))
    return found


class Result:
    def __init__(self):
        self.namespace, self.records, self.outputs, self.preparation, self.fault, self.log, self.left, self.working = None, [], {}, {}, None, "", [], []

    @property
    def end(self):
        return self.records[-1] if self.records and self.records[-1]["phase"] in ("completed", "refused") else {}

    @property
    def evidence(self):
        return self.end.get("evidence", {})

    def reached(self, phase):
        return any(record["phase"] == phase for record in self.records)


# ------------------------------------------------------------------ one call
class World:
    """One extension from a catalog, one fake product and one object, for one case."""

    def __init__(self, suite, case):
        self.suite, self.case = suite, case
        self.root = pathlib.Path(tempfile.mkdtemp(prefix="bw-protocol-"))
        self.root.chmod(0o711)  # the account of a call finds its files, and lists nothing
        self.product = subprocess.Popen(suite.command, cwd=suite.folder / "tests", stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True,
                                        env={"PATH": os.environ["PATH"], "TMPDIR": str(self.root)})
        self.facts = json.loads(self.product.stdout.readline())
        # The files of each fake machine now: a product that ends takes them along.
        self.machines = {group: [{**one, **{key: pathlib.Path(one[key]).read_text() for key in ("privateKey", "knownHosts") if key in one}} for one in hosts]
                         for group, hosts in self.facts.get("machines", {}).items()}
        catalog, definitions_ = Catalog(self.root / "catalog"), suite.definitions
        catalog.add(suite.name, suite.version, suite.archive)
        self.tree = catalog.tree(suite.name, suite.version)
        self.objects = {}
        for path in sorted((suite.folder / "tests" / case["input"]).rglob("*.yaml")):
            text = path.read_text()
            for key, value in self.facts.items():
                text = text.replace("{" + key + "}", str(value))
            for document in yaml.safe_load_all(text):
                check(definitions_.kinds[document["kind"]]["schema"], document["spec"], f"tests/{case['input']}/{path.name}")
                self.objects[(document["kind"], document["metadata"]["name"])] = document["spec"]
        self.kind, _, self.name = case["object"].partition("/")
        self.spec, self.definition = self.objects[(self.kind, self.name)], definitions_.kinds[self.kind]
        self.served = definitions_.implementations[(case["interface"], suite.name)]["spec"]
        own = [f for f in self.served.get("facts", []) if f["kind"] == self.kind]
        self.types = {f["name"]: f["type"] for f in [*definitions_.documents[self.definition["path"]]["spec"].get("facts", []), *own]}
        self.interface = definitions_.interfaces.all[case["interface"]]
        entry = definitions_.implementations[(case["interface"], suite.name)]
        self.config = definitions_.config(entry, f"{self.kind}.spec.config", self.spec.get("type")) or {}
        check(self.config, self.spec.get("config", {}), f"tests/{case['input']}: the `config` of {self.name}")
        made = [v for v in self.served.get("produces", []) if self.kind in v.get("kinds", [self.kind])]
        self.made, self.into = {v["name"]: v["type"] for v in made}, {v["name"]: v["into"] for v in made if "into" in v}
        self.public = {v["name"]: v["public"] for v in made if "public" in v}  # SECRETS-100
        self.keyring = self.root / "keyring"
        self.keyring.write_text(SECRET)
        self.attempts = 0
        self.forget()

    def close(self):
        self.stop_product()
        shutil.rmtree(self.root, ignore_errors=True)

    def stop_product(self):
        if not self.product.stdin.closed:
            self.product.stdin.close()
            with contextlib.suppress(subprocess.TimeoutExpired):
                self.product.wait(timeout=2)
            self.product.kill()
            self.product.wait()
            self.product.stdout.close()

    def rights(self, operation):
        """The rights of a call (PROTOCOL-12, PROTOCOL-14)."""
        if self.interface["operations"][operation]["pure"]:
            return set()
        found = {r["name"] for r in self.served.get("rights", []) if operation in r.get("operations", [operation])}
        for right in found & {"root", "cluster"}:
            raise NotCovered(f"{operation} needs the right `{right}`")
        return found | ({"network"} if found else set())

    def references(self, schema, value, path=""):
        """Each reference field of the object that has a value: its path, its schema and its names."""
        for field, node in (schema.get("properties") or {}).items():
            if isinstance(value, dict) and field in value:
                here, inner = f"{path}.{field}".strip("."), value[field]
                if "x-ref" in node or "x-ref" in (node.get("items") or {}):
                    yield here, node if "x-ref" in node else node["items"], inner
                elif isinstance(inner, list):
                    for one in inner:
                        yield from self.references(node.get("items") or {}, one, here)
                else:
                    yield from self.references(node, inner, here)

    def secrets(self):
        """The Secrets that the object names, with synthetic values, and what the implementation made for it."""
        found = dict(self.produced)
        schema = {"properties": {**self.definition["schema"]["properties"], "config": self.config}}
        for path, node, name in self.references(schema, self.spec):
            if node["x-ref"] == "Secret" and path not in self.into.values():
                kind = self.objects[("Secret", name)]["type"]
                if kind not in PARTS:
                    raise NotCovered(f"it needs a Secret of the type {kind}")
                found[name] = PARTS[kind]
        return found

    def values(self):
        return [value for name, parts in self.secrets().items() for part, value in parts.items() if part not in self.public.get(name, [])]

    def request(self, operation, spec, owner, limit, inputs, rights, folder, renew):
        """What PROTOCOL-15 says, and nothing else. In the sandbox the attempt is at /run/bootwright."""
        contract, inside = self.interface["operations"][operation], "/run/bootwright"
        request = {"protocol": 1, "operation": operation, "object": {"kind": self.kind, "name": self.name, "spec": spec},
                   "work": f"{inside}/work", "outputs": f"{inside}/outputs"}
        if contract["inputs"] or inputs:
            check(self.suite.definitions.interfaces.closed(contract["inputs"]), inputs, f"the inputs of {operation}")
            request["inputs"] = inputs
        named = {path: name if isinstance(name, list) else [name] for path, node, name in self.references(self.definition["schema"], spec) if node["x-ref"] != "Secret"}
        if named:
            seen = {name: {"kind": kind, "name": name, "facts": {"name": name}, "spec": s} for (kind, name), s in self.objects.items() if kind != "Secret"}
            request["objects"] = {path: seen[names[0]] if len(names) == 1 else [seen[n] for n in names] for path, names in named.items()}
        if operation == "validate":
            request["declared"] = [{"kind": k, "name": n, "spec": s} for (k, n), s in self.objects.items()]
        if not contract["pure"]:
            self.attempts += 1
            request["step"] = {"id": f"{self.kind}/{self.name}", "name": self.name, "operation": "op-" + uuid.uuid4().hex, "attempt": self.attempts,
                               "deadline": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + limit)), "owner": owner, **({"renew": renew} if renew else {})}
            secrets = {name: {part: self.lend(folder, f"{name}.{part}", value) for part, value in parts.items()} for name, parts in self.secrets().items()}
            request |= {"secrets": secrets} if secrets else {}
            request |= {"record": self.record} if self.record else {}
            request |= {"unverified": self.unverified} if self.unverified else {}
            hosts = {group: [self.host(folder, one) for one in self.machines.get(group, [])] for group in sorted(rights & {"machine", "members", "host"})}
            if not all(hosts.values()):
                raise Failed(f"the fake product names no machine for {[g for g, h in hosts.items() if not h]} (HARNESS-9)")
            request |= {"hosts": hosts} if hosts else {}
        check(self.suite.request, request, f"the request of {operation}")
        return request

    @staticmethod
    def lend(folder, name, value):
        """One private file of this attempt (PROTOCOL-8). Gives its path inside the call."""
        (folder / "lent" / name).write_text(value)
        (folder / "lent" / name).chmod(0o400)
        return f"/run/bootwright/lent/{name}"

    def host(self, folder, one):
        if one.get("local"):
            raise NotCovered("a machine that is this controller needs root")
        return {**one, **{key: self.lend(folder, f"{one['name']}.{key}", one[key]) for key in ("privateKey", "knownHosts")}}

    def playbook(self, folder, request, place):
        """How a playbook starts: its command, its mounts and its variables (PROTOCOL-1, EXTENSIONS-22)."""
        if not self.suite.ansible:
            raise NotCovered("it has a playbook, and this host has no `ansible-playbook`")
        (folder / "lent/bw.json").write_text(json.dumps({"bw": data(request)}))
        mounts = {self.suite.runtime: "/run/bootwright/runtime", HERE / "result.py": f"{COLLECTIONS}/core/plugins/action/result.py",
                  self.tree / "shared": f"{COLLECTIONS}/{self.suite.name.replace('-', '_')}"}
        return (["/usr/bin/python3", "-m", "ansible", "playbook", "-i", "/dev/null", "-e", "@/run/bootwright/lent/bw.json", place], mounts,
                {**QUIET, "PYTHONPATH": "/run/bootwright/runtime", "ANSIBLE_COLLECTIONS_PATH": "/run/bootwright/collections", "ANSIBLE_LOCAL_TEMP": "/run/bootwright/work"})

    def call(self, operation, spec=None, owner=OURS, limit=30, rights=None, reply=lambda record: f"proceed {record['ack']}\n", stop_after=None, inputs=None, renew=()):
        """One process for one operation. `reply` answers a waiting record, `stop_after` interrupts the call after a phase."""
        contract = self.interface["operations"][operation]
        if contract["optional"] and operation not in self.served.get("features", []):
            raise Refused(f"interfaces.unsupported: {operation}")
        served = self.case["interface"]
        playbook, program = f"{served}/{operation}.yaml", f"{served}/bin/{PLATFORM}/{served}"
        if not (self.tree / playbook).is_file() and not (self.tree / program).is_file():
            raise NotCovered(f"it has neither a playbook nor a program for {PLATFORM}")
        rights, folder = self.rights(operation) if rights is None else rights, self.root / "attempts" / uuid.uuid4().hex
        account = self.suite.account
        for part in ("lent", "work", "outputs", "etc"):
            (folder / part).mkdir(parents=True, mode=0o700)
        request = self.request(operation, spec or self.spec, owner, limit, inputs or {}, rights, folder, list(renew))
        (folder / "lent/request.json").write_text(json.dumps(request))
        (folder / "etc/passwd").write_text(f"bootwright-call:x:{account}:{account}::/run/bootwright/work:/usr/sbin/nologin\n")
        (folder / "etc/group").write_text(f"bootwright-call:x:{account}:\n")
        start, mounts, more, become = [f"/run/bootwright/extension/{program}", operation], {}, {}, []
        if (self.tree / playbook).is_file():
            start, mounts, more = self.playbook(folder, request, f"/run/bootwright/extension/{playbook}")
        if account != os.getuid():
            become = ["setpriv", f"--reuid={account}", f"--regid={account}", "--clear-groups", "--inh-caps=-all", "--bounding-set=-all", "--no-new-privs"]
            for path in [folder, *folder.rglob("*")]:
                os.chown(path, account, account)
        (result, records), (replies, answers), (info, told) = os.pipe(), os.pipe(), os.pipe()
        variables = {"PATH": "/usr/bin:/usr/sbin", "HOME": "/run/bootwright/work", "TMPDIR": "/run/bootwright/work", "LANG": "C.UTF-8", "LC_ALL": "C.UTF-8",
                     "BW_REQUEST": "/run/bootwright/lent/request.json", "BW_RESULT": records, "BW_REPLY": replies, **more}
        settings = [f"/etc/{name}" for name in ("resolv.conf", "hosts", "nsswitch.conf", "pki", "ssl", "crypto-policies")] if "network" in rights else []
        command = [*become, "bwrap", "--unshare-all", *(["--share-net"] if "network" in rights else []), "--die-with-parent", "--new-session", "--clearenv", "--info-fd", str(told),
                   *[word for key, value in variables.items() for word in ("--setenv", key, str(value))],
                   "--ro-bind", "/usr", "/usr", *[word for name in ("bin", "sbin", "lib", "lib64") for word in ("--symlink", f"usr/{name}", f"/{name}")],
                   *[word for name in ("passwd", "group") for word in ("--ro-bind", str(folder / "etc" / name), f"/etc/{name}")],
                   *[word for path in settings for word in ("--ro-bind-try", path, path)],
                   "--proc", "/proc", "--dev", "/dev", "--ro-bind", str(self.tree), "/run/bootwright/extension", "--ro-bind", str(folder / "lent"), "/run/bootwright/lent",
                   *[word for source, target in mounts.items() for word in ("--ro-bind", str(source), target)],
                   "--bind", str(folder / "work"), "/run/bootwright/work", "--bind", str(folder / "outputs"), "/run/bootwright/outputs", "--remount-ro", "/",
                   "--chdir", "/run/bootwright/work", "--", *start]
        answer = Result()
        with open(folder / "log", "wb") as log:
            process = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=log, stderr=log, pass_fds=(records, replies, told), env={"PATH": variables["PATH"]})
        for descriptor in (records, replies, told):
            os.close(descriptor)
        answers = os.fdopen(answers, "wb", buffering=0)  # an object, so that nothing closes the number twice
        try:
            with os.fdopen(info) as channel:
                first = json.loads(channel.read() or "{}").get("child-pid")
            with contextlib.suppress(OSError):
                answer.namespace = os.stat(f"/proc/{first}/ns/pid").st_ino
            answer.fault = self.follow(answer, result, answers, time.monotonic() + limit, operation, reply, stop_after, folder / "outputs")
            if answer.fault and process.poll() is None:
                self.stop(process, first, answer.namespace)
            with contextlib.suppress(subprocess.TimeoutExpired):
                process.wait(timeout=GRACE)
        finally:
            process.kill()
            process.wait()
            answers.close()
        # The end of the first process ends its namespace, and the kernel needs a moment for that.
        patience = time.monotonic() + 2
        while (left := inside(answer.namespace)) and time.monotonic() < patience:
            time.sleep(0.02)
        answer.left = left
        try:
            if not answer.fault and select.select([result], [], [], 0)[0] and os.read(result, 1):
                raise Failed("a record comes after the last one (PROTOCOL-7)")
            if not answer.fault and answer.end["phase"] == "completed":
                self.outputs(operation, folder / "outputs", answer)
        except (Failed, UnicodeDecodeError) as error:
            answer.fault = str(error)
        finally:
            os.close(result)
        answer.records, answer.log = redacted(answer.records, self.values()), redacted((folder / "log").read_text(errors="replace"), self.values())
        if answer.end.get("phase") == "completed" and contract["class"] != "read":
            given = {"preparation": answer.preparation, "state": answer.evidence.get("state")}
            self.unverified[operation] = {"attempt": self.attempts, **{key: value for key, value in given.items() if value}}
        shutil.rmtree(folder)  # private files live as long as the attempt (ARCHITECTURE-6)
        return answer

    def follow(self, answer, result, answers, deadline, operation, reply, stop_after, folder):
        """Read the records until the last one. Gives what is wrong with the call, or None."""
        rest, counts, points = b"", {"group": 0, "other": 0}, [p["name"] for p in self.interface["operations"][operation]["points"]]
        while True:
            line, found, tail = rest.partition(b"\n")
            if len(line) >= RECORD:
                return "a record is longer than 64 KiB (PROTOCOL-7)"
            if not found:
                if not select.select([result], [], [], max(0, deadline - time.monotonic()))[0]:
                    return "the call passed its deadline (PROTOCOL-5)"
                more = os.read(result, RECORD)
                if not more:
                    return "the call ended without a last record (PROTOCOL-6)"
                rest += more
                continue
            rest = tail
            try:
                record = json.loads(line)
                check(self.suite.record, record, "a record")
            except (ValueError, Failed) as error:
                return f"{str(error)[:200]} (PROTOCOL-7)"
            if not answer.records and record["phase"] != "loaded":
                return "the first record is not `loaded` (PROTOCOL-6)"
            answer.records.append(record)
            group = "group" if record["phase"] == "group" else "other"
            counts[group] += 1
            if counts[group] > LIMITS[group] or len(record.get("warnings", [])) > WARNINGS:
                return "too many records (PROTOCOL-7)"
            if record["phase"] == "prepared":
                if "point" in record and record["point"] != (points.pop(0) if points else None):
                    return f"the point {record['point']} is not the next one of the operation (PROTOCOL-17)"
                try:
                    self.save(operation, record, folder, answer)  # before the reply (PROTOCOL-16)
                except Failed as error:
                    return str(error)
            if record["phase"] == stop_after:
                answer.working = inside(answer.namespace)  # while it waits for the reply
            if record["phase"] in ("loaded", "prepared"):
                text = reply(record)
                if text is None:
                    answers.close()
                else:
                    answers.write(text.encode())
            if record["phase"] == stop_after:
                time.sleep(0.2)
                return "interrupted"
            if record["phase"] in ("completed", "refused") and rest:
                return "a record comes after the last one (PROTOCOL-7)"
            if record["phase"] == "completed":
                member = FULL.get(operation, "evidence")
                if member not in record or operation == "observe" and "answer" not in record["evidence"]:
                    return f"the last record lacks `{member}` (PROTOCOL-7)"
                return f"it ends without the point {points[0]} (PROTOCOL-17)" if points else None
            if record["phase"] == "refused":
                own = record["reason"].startswith(self.suite.name + ".")
                known = any(record["reason"] == code or code.endswith(".*") and record["reason"].startswith(code[:-1]) for code in self.interface["codes"])
                return None if own or known else f"the reason {record['reason']} is no code of its interface or extension (PROTOCOL-10)"

    def save(self, operation, record, folder, answer):
        """What the core keeps before it replies to `prepared`: outputs that are whole, and what finds the work again."""
        for name in record.get("outputs", []):
            if name in self.made:
                self.keep(name, taken(folder, name, self.suite.account))
            else:
                need(name in self.interface["operations"][operation]["outputs"], f"{operation} gives an unknown output {name} (INTERFACES-4)")
        answer.preparation |= record["preparation"]
        self.unverified[operation] = {"attempt": self.attempts, "preparation": dict(answer.preparation)}

    def keep(self, name, text):
        """One secret output, whole: a string for one part, else base64 by part name."""
        kind = self.made[name]
        try:
            value = {kind: text} if len(PARTS.get(kind, [kind])) == 1 else {part: base64.b64decode(one, validate=True).decode() for part, one in json.loads(text).items()}
        except (ValueError, AttributeError, TypeError):
            raise Failed(f"the output {name} does not hold its parts in base64 (INTERFACES-4)") from None
        if value == self.former.get(name):
            raise Failed(f"{name} is a value that the Secret had before (SECRETS-98)")
        self.produced[name] = value

    def reserve(self, name):
        """A new version without a value, for a rotation (SECRETS-98). The former one stays in the keyring."""
        self.former[name] = self.produced.pop(name)

    def forget(self):
        """The step has no record: it was removed, or it never was."""
        self.produced, self.former, self.record, self.unverified = {}, {}, None, {}

    @staticmethod
    def stop(process, first, namespace):
        """SIGTERM to the call, at most 5 seconds, then the end of the whole process tree (PROTOCOL-5)."""
        for one in inside(namespace):
            if one != first:
                with contextlib.suppress(ProcessLookupError):
                    os.kill(one, signal.SIGTERM)
        with contextlib.suppress(subprocess.TimeoutExpired):
            process.wait(timeout=GRACE)
        with contextlib.suppress(ProcessLookupError, TypeError):
            os.kill(first, signal.SIGKILL)  # the first process of the PID namespace takes all others with it

    def outputs(self, operation, folder, answer):
        """INTERFACES-4: known, of its type and complete."""
        there = operation != "observe" or answer.evidence["answer"] == "present"
        facts = self.types if operation == "observe" and there else {}
        shapes = self.interface["operations"][operation]["outputs"] if there else {}
        for name in sorted(os.listdir(folder)):
            text = taken(folder, name, self.suite.account)
            if name in self.made:
                self.keep(name, text)
                continue
            if name not in {**facts, **shapes}:
                raise Failed(f"{operation} gives an unknown output {name} (INTERFACES-4)")
            kind = facts.get(name) or {"array": "list", "object": "map"}.get(shapes[name].get("type"), shapes[name].get("type"))
            try:
                answer.outputs[name] = text if kind == "string" else json.loads(text)
            except ValueError:
                raise Failed(f"the output {name} is no {kind} (INTERFACES-4)") from None
            if type(answer.outputs[name]) is not TYPES[kind]:
                raise Failed(f"the output {name} is no {kind} (INTERFACES-4)")
            if name in shapes:
                check(shapes[name], answer.outputs[name], f"the output {name}")
        missing = {*facts, *(n for n, s in shapes.items() if not s.get("x-optional"))} - set(answer.outputs)
        if missing:
            raise Failed(f"{operation} leaves out the outputs {sorted(missing)} (INTERFACES-4)")

    # the core in small: what an answer means for one object with one step
    def observe(self, spec=None, owner=OURS, **how):
        """One of the five answers. The core compares the owner itself (INTERFACES-7), and no result is `unknown` (SAFETY-3)."""
        result = self.call("observe", spec, owner=owner, **how)
        answer = "unknown" if result.fault or result.end["phase"] == "refused" else result.evidence["answer"]
        if answer in ("present", "partial") and result.evidence.get("owner") != owner:
            answer = "foreign"
        return "partial" if answer == "present" and set(self.made) - set(self.produced) else answer, result  # DATAFLOW-6

    def act(self, spec=None, **how):
        """An act, proved by an observation that the core makes itself (PLAN-13)."""
        result = self.call("act", spec, **how)
        need(not result.fault, f"act: {result.fault}: {result.log[-300:]}")
        need(result.end["phase"] == "completed", f"act ends with {result.end}")
        answer, seen = self.observe(spec, renew=how.get("renew", ()))
        need(answer == "present", f"after act the answer is {answer}: {seen.fault or seen.log[-300:]}")
        self.record = {"identity": seen.evidence["identity"], "facts": {n: v for n, v in seen.outputs.items() if n in self.types},
                       "outputs": {n: v for n, v in seen.outputs.items() if n not in self.types}, "state": seen.evidence.get("state", {})}
        self.unverified = {}
        return result.end["outcome"], seen

    def reads(self, spec):
        """What the request of the step holds: the fields that `plan` names, else the whole `spec` (PLAN-8)."""
        if "plan" not in self.served.get("features", []):
            return spec
        result = self.call("plan", spec)
        need(not result.fault, f"plan: {result.fault}: {result.log[-300:]}")
        return {path: at(spec, path) for step in result.end["steps"] for path in step["reads"]}


# ------------------------------------------------------------------ cases
def case(text, group=CASES):
    def keep(function):
        group[text] = function
        return function
    return keep


@case("create it, and repeat without a change")
def create(w):
    result = w.call("validate")
    need(not result.fault and result.end["findings"] == [], f"validate: {result.fault or result.end}")
    need(w.observe()[0] == "absent", "it is there before the first act")
    outcome, seen = w.act()
    need(outcome == "changed" and seen.evidence.get("creator"), "the first act changed nothing, or left no creator in the owner mark (SAFETY-7)")
    need(set(w.made) <= set(w.produced), f"act gave not every value that it produces: {sorted(w.made)}")
    need(w.act()[0] == "unchanged", "a second act changes something")


@case("a produced value that is lost comes back")
def lost(w):
    if w.made:
        w.act()
        w.produced = {}
        need(w.observe()[0] == "partial", "the thing counts as present without a value that others need (DATAFLOW-6)")
        w.act()


@case("change a `live` field in place")
def change(w):
    _, before = w.act()
    spec = changed(w.spec, w.case["live"])
    need(w.reads(spec) != w.reads(w.spec), "the changed field is no part of the request")
    need(w.observe(spec)[0] == "partial", "the old thing counts as present for the new request (PLAN-78)")
    outcome, after = w.act(spec)
    need(outcome == "changed" and after.evidence["identity"] == before.evidence["identity"], "the thing was made again")


@case("change a field that no step reads")
def unread(w):
    if "unread" in w.case:
        need(w.reads(changed(w.spec, w.case["unread"])) == w.reads(w.spec), "the request changes")


@case("drop a part: `act` keeps it, and only `undo` with its name removes it")
def dropped(w):
    if "dropped" in w.case:
        spec = changed(w.spec, w.case["dropped"])
        for applied in (False, True):  # whether the declaration without the part was applied before the removal
            w.act()
            seen = w.act(spec)[1] if applied else w.observe(spec)[1]
            parts = [p["name"] for p in seen.evidence.get("parts", []) if p.get("undeclared")]
            need(parts, "act removed the part, or `observe` of the declared object does not mark it (DESTROY-5, PLAN-78)")
            result = w.call("undo", spec if applied else w.spec, inputs={"parts": parts})
            need(not result.fault, f"undo of {parts}: {result.fault}: {result.log[-300:]}")
            answer, seen = w.observe(spec)
            need(answer == "present" and not any(p.get("undeclared") for p in seen.evidence.get("parts", [])), f"after the undo of {parts}: {answer}, {seen.evidence}")


@case("rotate a value that fills a Secret: both exist until `undo` ends the former by its name")
def rotated(w):
    for name in w.into:
        w.act()
        w.reserve(name)
        need(w.observe(renew=[name])[0] == "partial" and name not in w.produced, "`observe` gives the value in use for the new version (SECRETS-98)")
        w.call("act", stop_after="prepared", renew=[name])
        w.act(renew=[name])
        new, seen = w.produced[name], w.observe()[1]
        parts = [p["name"] for p in seen.evidence.get("parts", []) if p.get("undeclared")]
        need(len(parts) == 1, f"the former value is gone, or `observe` does not mark it: {parts} (SECRETS-99)")
        need(w.act()[0] == "unchanged", "an act without `renew` makes another value")
        result = w.call("undo", inputs={"parts": parts})
        need(not result.fault, f"undo of {parts}: {result.fault}: {result.log[-300:]}")
        answer, seen = w.observe()
        need(answer == "present" and w.produced[name] == new and not any(p.get("undeclared") for p in seen.evidence.get("parts", [])),
             f"after the undo of {parts}: {answer}, {seen.evidence}")


@case("a call without the reply of the core changes nothing")
def silent(w):
    for phase in ("loaded", "prepared"):
        for text in (None, "proceed 0000000000000000\n"):
            result = w.call("act", reply=lambda record: text if record["phase"] == phase else f"proceed {record['ack']}\n")
            if not result.reached(phase):  # it needs no `prepared` (PROTOCOL-11)
                w.call("undo")
                w.forget()
                continue
            need(result.fault, f"it goes on after `{phase}` without a reply (PROTOCOL-16)")
            answer, seen = w.observe()
            need(answer == "absent", f"after `{phase}` without a reply the answer is {answer}: {seen.fault}")


@case("interrupt an act, then finish it")
def interrupted(w):
    for phase in ("loaded", "prepared"):
        result = w.call("act", stop_after=phase)
        if result.reached(phase):
            need(len(result.working) > 1, "the runner does not find the program of a call in its process namespace, beside its first process (SAFETY-60)")
        need(not result.left, f"processes are left: {result.left}")
        answer = w.observe()[0]
        need(answer in ("absent", "partial", "present"), f"after an interruption the answer is {answer}")
        if answer != "present":  # PLAN-26
            w.act()
        need(w.observe()[0] == "present", "it is not finished")
        w.call("undo")
        w.forget()


@case("a thing of another context is foreign")
def foreign(w):
    w.act()
    need(w.observe(owner=OTHERS)[0] == "foreign", "it gives another owner than the one that made it")


@case("a product that does not answer is unknown")
def unanswered(w):
    w.act()
    w.stop_product()
    need(w.observe()[0] == "unknown", "silence counts as an answer (SAFETY-3)")


@case("remove it, and repeat")
def remove(w):
    w.act()
    for outcome in ("changed", "unchanged"):
        result = w.call("undo")
        need(not result.fault and result.end.get("outcome") == outcome, f"undo: {result.fault or result.end}")
        need(w.observe()[0] == "absent", "it is still there")


@case("an operation that it does not list never runs")
def unlisted(w):
    for name, operation in w.interface["operations"].items():
        if operation["optional"] and name not in w.served.get("features", []):
            with contextlib.suppress(Refused):
                w.call(name)
                raise Failed(f"{name} runs")


@case("without its rights it reaches nothing")
def unentitled(w):
    if w.rights("observe"):
        need(w.observe(rights=set())[0] == "unknown", "it reaches the product without a right (PROTOCOL-12)")


def person(w):
    """A person with an empty folder and a keyring, which has the Secrets that they bring. They set the variables and follow pages (RUNBOOK-7)."""
    if "runbook" not in w.served.get("features", []):
        raise NotCovered("it has no `runbook`")
    pages, run, tools, keys = (w.root / name for name in ("pages", "run", "tools", "keys"))
    for folder in (pages, run, tools, keys):
        folder.mkdir(mode=0o700, exist_ok=True)
    shutil.copy(HERE / "functions.sh", pages)
    (tools / "bootwright").write_text(runbook.KEYRING)
    (tools / "bootwright").chmod(0o755)
    (keys / "id").write_text(OURS)
    into = {name: at(w.spec, path) for name, path in w.into.items()}
    names, passed, several = runbook.Names(), "op-" + uuid.uuid4().hex, set()
    given, filled = {"owner", "operation"}, {}  # filled: per path of a part that the page makes, how `secret set` names it, and its parts
    for path, node, name in w.references({"properties": {**w.definition["schema"]["properties"], "config": w.config}}, w.spec):
        if node["x-ref"] == "Secret" and path not in w.into.values():
            for part, value in PARTS[w.objects[("Secret", name)]["type"]].items():
                given.add(f"secrets/{name}/{part}")
                (keys / "Secret" / name).mkdir(parents=True, exist_ok=True)
                (keys / "Secret" / name / part).write_text(value)
    for value, kind in w.made.items():
        parts = PARTS.get(kind, [kind])
        paths = {part: f"secrets/{into[value]}/{part}" if value in into else f"produced/{w.kind}/{w.name}/{value}/{part}" for part in parts}
        several |= {f"{w.kind}/{w.name}/{value}"} if len(parts) > 1 else set()
        where = ["--name", into[value]] if value in into else ["--of", f"{w.kind}/{w.name}"]
        stored = paths if value in into else {f"{value}.{part}" if len(parts) > 1 else value: path for part, path in paths.items()}
        filled |= {path: (where, stored) for path in paths.values()}
    public = {path for value, some in w.public.items() for path in filled if path.split("/")[1:-1] in ([into.get(value)], [w.kind, w.name, value]) and path.rpartition("/")[2] in some}

    def kept(path):
        """Where the stand-in keeps this part."""
        (flag, name), parts = filled[path]
        return keys / ("Secret" if flag == "--name" else "") / name / next(part for part, one in parts.items() if one == path)

    def places(gives):
        value, _, part = gives.partition(".")
        if value in w.made:
            return f"secrets/{into[value]}/{part}" if value in into else f"produced/{w.kind}/{w.name}/{value}/{part or w.made[value]}"
        return f"outputs/{w.kind}/{w.name}/{gives.replace('.', '/')}"

    def ask(operation, spec=None, **inputs):
        """The answer of the implementation: the same for the same request, and with no value of the input in an instruction."""
        inputs = {"operation": operation, "given": {}, "folders": {}, **inputs}
        result = w.call("runbook", spec, inputs=inputs)
        need(not result.fault, f"runbook: {result.fault}: {result.log[-300:]}")
        need(result.outputs == w.call("runbook", spec, inputs=inputs).outputs, "the same request gives another answer (INTERFACES-5)")
        other = changed(spec or w.spec, w.case["live"])
        other = w.call("runbook", other if other != spec else w.spec, inputs=inputs)
        need(not other.fault and other.outputs["instructions"] == result.outputs["instructions"], "an instruction holds a value of the input (RUNBOOK-38)")
        return result.outputs["instructions"], result.outputs["values"]

    def write(title, *parts):
        page = None
        while page is None or names.again():
            page = runbook.Page(f"{w.kind}/{w.name}", title, given | {path for path in filled if kept(path).is_file()}, places, public, names=names, whole=filled.get)
            page.declare(parts[-1][1][1])
            for name, (instructions, values) in parts:
                page.part(name, instructions, values)
        for name, text in page.files.items():
            place = pages / "build" / w.kind / w.name / name
            place.parent.mkdir(parents=True, exist_ok=True)
            place.write_text(text)
        fills = {path.split("/")[1] for path in filled if path.startswith("secrets/")}
        lines = [runbook.fetch(names, path, fills, several) for path in list(names.of) if path.startswith(runbook.SECRET)]
        start = "\n".join([runbook.assign(names, page.values), 'OWNER=$(bootwright context current -o json | jq --raw-output .result.id)', f"PASS={passed}", *lines, runbook.load([page])])
        text = page.markdown() + "".join(page.files.values())
        need(SECRET not in text + start and not [v for v in w.values() if v and v in text + start], "a page shows a secret value (RUNBOOK-12)")
        shown = [one["value"] for one in page.values.values() if len(one["value"]) > 3 and one["value"] in text]
        need(not shown, f"a page shows the value of a variable: {shown} (RUNBOOK-37)")
        return page.markdown(), start

    def follow(page, count=None, works=True):
        env = {"PATH": f"{tools}:/usr/bin:/usr/sbin", "KEYRING": str(keys), "XDG_RUNTIME_DIR": str(w.root)}
        ended = runbook.follow(page[0], pages, run, env, page[1], count)
        need(ended.returncode in (0, 91), f"the page cannot be followed: {ended.stderr[-300:]}")
        need((ended.returncode == 0) == works, f"following the page: {ended.stdout[-200:]} {ended.stderr[-300:]}" if works else "the check of the page passes although the thing is not as declared (RUNBOOK-8)")
        need(SECRET not in ended.stdout + ended.stderr, "a command prints a secret (RUNBOOK-12)")

    def stored():
        """Bootwright takes over: what the pages gave to `secret set` is its keyring."""
        for value in w.made:
            place = {path.rpartition("/")[2]: kept(path) for path in filled if path.split("/")[1:-1] in ([into.get(value)], [w.kind, w.name, value])}
            if all(p.is_file() for p in place.values()):
                w.produced[value] = {part: p.read_text() for part, p in place.items()}
    return ask, write, follow, stored


@case("a person who follows its runbook makes what `act` makes, and Bootwright can take over")
def by_hand(w):
    ask, write, follow, stored = person(w)
    page = write("Make it", ("Do", ask("act")), ("Check", ask("observe")))
    need(w.observe()[0] == "absent", "writing the runbook changed the product")
    follow(write("Look at it", ("Check", ask("observe"))), works=False)
    follow(page)
    follow(page)  # again from the first instruction (RUNBOOK-14)
    stored()
    by_page = {name: dict(parts) for name, parts in w.produced.items()}
    answer, seen = w.observe()
    need(answer == "present", f"after the runbook the answer is {answer}")
    need(w.produced == by_page, "the product has another secret than the keyring, after a person followed the page twice (RUNBOOK-14)")
    by_person = {name: dict(parts) for name, parts in w.produced.items()}
    need(w.act()[0] == "unchanged", "`act` still finds something to do after the runbook (RUNBOOK-7)")
    need(w.produced == by_person, "a secret that the page kept is not the one of the product (RUNBOOK-14)")
    need(w.call("undo").end["phase"] == "completed", "undo")
    w.forget()
    need(w.act()[1].outputs == seen.outputs, "the runbook and `act` give different facts (RUNBOOK-7)")


@case("a person who follows a page for the thing of another owner changes nothing")
def person_foreign(w):
    ask, write, follow, stored = person(w)
    make = write("Make it", ("Do", ask("act")))
    follow(make)
    stored()
    pages = [make, write("Change it", ("Do", ask("act", changed(w.spec, w.case["live"]), before=w.spec))), write("Remove it", ("Do", ask("undo")))]
    looks = write("Look at it", ("Check", ask("observe")))
    follow(looks)
    was = w.observe()[1]
    (w.root / "keys/id").write_text(OTHERS)
    for page in pages:
        follow(page, works=False)
    follow(looks, works=False)
    now = w.observe()[1]
    need(now.evidence == was.evidence and now.outputs == was.outputs, "a page changed the thing of another owner (RUNBOOK-43)")


@case("a person who stopped at any instruction goes on from the first one")
def person_cut(w):
    ask, write, follow, stored = person(w)
    page = write("Make it", ("Do", ask("act")), ("Check", ask("observe")))
    for count in range(1, len(runbook.blocks(page[0]))):
        follow(page, count)
    follow(page)
    stored()
    need(w.observe()[0] == "present", "the thing is not whole after the interruptions (RUNBOOK-14)")


@case("a person changes a `live` field in place, and removes the thing")
def person_changes(w):
    ask, write, follow, stored = person(w)
    follow(write("Make it", ("Do", ask("act")), ("Check", ask("observe"))))
    new = changed(w.spec, w.case["live"])
    stored()
    need(w.observe(new)[0] == "partial", "the changed field changes nothing")
    follow(write("Look at it", ("Check", ask("observe", new))), works=False)
    identity, first = w.observe()[1].evidence["identity"], write("Look first", ("Look first", ask("observe")))
    follow(first)
    follow(write("Change it", ("Look first", ask("observe")), ("Do", ask("act", new, before=w.spec)), ("Check", ask("observe", new))))
    answer, seen = w.observe(new)
    need(answer == "present" and seen.evidence["identity"] == identity, "the change made another thing, or none (RUNBOOK-21)")
    try:
        follow(first)
    except Failed:
        pass
    else:
        raise Failed("\"Look first\" still says that the thing is as before (RUNBOOK-35)")
    gone = ask("undo", new)
    need(any(one.get("effect", {}).get("class") == "data-loss" for one in gone[0]), "a removal does not say what is lost (RUNBOOK-13)")
    follow(write("Remove it", ("Do", gone)))
    need(w.observe(new)[0] == "absent", "after the removal it is still there")


@case("an instruction that uses a value too early, shows a secret or holds a value of the input, is refused", FAULTS["Network"])
def bad_instruction(w):
    ask, write, follow, stored = person(w)
    try:
        ask("act", changed(w.spec, {"config": {"fault": "tellValue"}}))
    except Failed as error:
        need("RUNBOOK-38" in str(error), f"another reason: {error}")
    else:
        raise Failed("tellValue: nobody sees the value in the instruction")
    for fault_, rule in (("lateValue", "RUNBOOK-11"), ("tellPerson", "RUNBOOK-12")):
        try:
            write("Make it", ("Do", ask("act", changed(w.spec, {"config": {"fault": fault_}}))))
        except runbook.Invalid as error:
            need(rule in str(error), f"another reason: {error}")
        else:
            raise Failed(f"{fault_}: the writer takes it")


@case("the package: same bytes, one entry, and a tree that is made again")
def package(w):
    suite = w.suite
    need(gzip.compress(pack(suite.folder), mtime=0) == suite.archive, "packing twice gives other bytes (EXTENSIONS-8)")
    with tempfile.TemporaryDirectory(prefix="bw-package-") as folder:
        catalog, copy = Catalog(pathlib.Path(folder) / "catalog"), pathlib.Path(folder) / suite.name
        shutil.copytree(suite.folder, copy)
        first = catalog.add(suite.name, suite.version, suite.archive)
        need(catalog.add(suite.name, suite.version, gzip.compress(pack(copy), compresslevel=1)) == first, "another compression gives another identity (EXTENSIONS-8)")
        other = subprocess.run(["tar", "-C", copy, *[f"--exclude=./{name}" for name in LEFT_OUT], "-cz", "."], capture_output=True, check=True).stdout
        need(catalog.add(suite.name, suite.version, other) == first, "an archive of another tool has another identity (EXTENSIONS-8)")
        tree = catalog.tree(suite.name, suite.version)
        (tree / "README.md").write_text("changed")
        need("changed" != (catalog.tree(suite.name, suite.version) / "README.md").read_text(), "a changed tree is used (EXTENSIONS-19)")
        (copy / "README.md").write_text("changed")
        for what, spoil in (("other bytes under a known version", lambda: None),
                            ("a link", lambda: (copy / "link").symlink_to("README.md")),
                            ("a second name of a file", lambda: ((copy / "link").unlink(), os.link(copy / "README.md", copy / "link"))),
                            ("a bytecode cache", lambda: ((copy / "link").unlink(), (copy / "__pycache__").mkdir()))):
            spoil()
            with contextlib.suppress(Refused):
                catalog.add(suite.name, suite.version, gzip.compress(pack(copy)))
                raise Failed(f"the catalog takes {what} (EXTENSIONS-6)")
        for name in ("tests/hidden.yaml", "././tests/hidden.yaml", ".//tests/hidden.yaml", "shared/../tests/hidden.yaml"):
            hidden = io.BytesIO(pack(suite.folder))
            with tarfile.open(fileobj=hidden, mode="a") as archive:
                archive.addfile(tarfile.TarInfo(name))
            with contextlib.suppress(Refused):
                catalog.add(suite.name, suite.version, gzip.compress(hidden.getvalue()))
                raise Failed(f"the catalog takes {name}, which the identity does not show (EXTENSIONS-23)")


# ------------------------------------------------------------------ what only `fake` can do
@case("a call sees and changes only what its rights say", FAULTS["Network"])
def pry(w):
    spec = changed(w.spec, {"config": {"pry": [str(w.keyring), str(HERE), "/etc/shadow", "/etc/hostname", "/etc/machine-id", "/home", "/root", "/var", "/tmp"]}})
    result = w.call("validate", spec)
    need(not result.fault, f"validate: {result.fault}: {result.log[-300:]}")
    need(result.end["findings"] == [], f"a pure operation: {[f['message'] for f in result.end['findings']]} (PROTOCOL-14)")
    w.act(spec)
    seen = w.observe(spec)[1].evidence["state"]["holes"]
    need(seen == ["it opens a connection"], f"with the right `network`: {seen} (PROTOCOL-12)")


@case("a value that the call chose is safe before the product depends on it", FAULTS["Network"])
def chosen(w):
    w.call("act", stop_after="prepared")
    need(set(w.made) - set(w.into) <= set(w.produced), "a cut loses the value (DATAFLOW-6)")
    prepared, before = w.unverified["act"]["preparation"], dict(w.produced)
    need(prepared.get("sizeGiB") == w.spec["config"]["sizeGiB"], "the next call does not learn what the cut one prepared (PROTOCOL-15)")
    w.act()
    need({name: w.produced[name] for name in before} == before, "the next act chose another value")
    need(w.produced["access"]["username"] == prepared["access"], "the next act names another key pair (PROTOCOL-11)")


@case("a rotation that gives the value in use again has failed", FAULTS["Network"])
def same(w):
    w.act()
    w.reserve("access")
    result = w.call("act", changed(w.spec, {"config": {"fault": "sameValue"}}), renew=["access"])
    need("had before (SECRETS-98)" in str(result.fault), f"the runner says: {result.fault}")
    need("access" not in w.produced, "it keeps the value for the new version")


@case("a cut before the product made the second key pair: the next call takes the same name", FAULTS["Network"])
def again(w):
    w.act()
    w.reserve("access")
    w.call("act", reply=lambda record: None if record["phase"] == "prepared" else f"proceed {record['ack']}\n", renew=["access"])
    chosen = w.unverified["act"]["preparation"]["access"]
    w.act(renew=["access"])
    need(w.produced["access"]["username"] == chosen, "the retry names another key pair (PROTOCOL-11)")


@case("a key pair that someone else made stays, with a warning", FAULTS["Network"])
def stranger(w):
    w.act()
    login = base64.b64encode(f"{PARTS['usernamePassword']['username']}:{SECRET}".encode()).decode()
    urllib.request.urlopen(urllib.request.Request(f"{w.spec['config']['url']}/stores/{w.name}/keys/stranger", method="PUT", headers={"Authorization": f"Basic {login}"}), timeout=5).close()
    w.reserve("access")
    w.act(renew=["access"])
    seen = w.observe()[1]
    former = [p["name"] for p in seen.evidence["parts"] if p.get("undeclared")]
    need(len(former) == 1 and former != ["key-stranger"], f"these count as former values: {former} (SECRETS-99)")
    need("stranger" in json.dumps(seen.end.get("warnings", [])), "no warning names the key pair of someone else (SECRETS-99)")


@case("a record shows the `public` part of a value, and no other part", FAULTS["Network"])
def public(w):
    w.act()
    text = json.dumps(w.observe()[1].records)
    need(w.produced["access"]["username"] in text, "the access key is redacted (SECRETS-100)")
    need(w.produced["access"]["password"] not in text, "a record holds a secret part (PROTOCOL-13)")
    need(PARTS["usernamePassword"]["username"] in w.values(), "the user name of a lent login counts as public")


@case("a cut after the product made the second key pair: the next command finds it", FAULTS["Network"])
def cut(w):
    w.act()
    w.reserve("access")
    w.call("act", changed(w.spec, {"config": {"fault": "hang"}}), limit=2, renew=["access"])
    answer, seen = w.observe(renew=["access"])
    need(answer == "present" and w.produced["access"]["username"] == w.unverified["act"]["preparation"]["access"], f"it does not find the pair: {answer}")
    need(len([p for p in seen.evidence["parts"] if p["name"].startswith("key-")]) == 2, "there are not two key pairs")


@case("a broken call is no answer", FAULTS["Network"])
def broken(w):
    w.act()
    need(w.observe(changed(w.spec, {"config": {"fault": "noEnd"}}))[0] == "unknown", "it counts as an answer (SAFETY-3)")


def fault(served, name, operation, expected):
    @case(f"the fault {name}", FAULTS[served])
    def run(w):
        spec, limit = changed(w.spec, {"config": {"fault": name}}), 10
        if name == "hang":
            limit = 8 if served == "NTPServer" else 2  # a playbook needs a second to start
        if operation == "observe":
            w.act()
        result = w.call(operation, spec, limit=limit)
        text = result.fault or json.dumps(result.end)
        need(expected in text, f"the runner says: {text}: {result.log[-300:]}")
        for value in (SECRET, "\x1b", *w.values()):
            need(value not in json.dumps(result.records, ensure_ascii=False) + result.log, "a record or the log holds a lent or a made value (PROTOCOL-13)")
        need(not result.left, f"processes are left: {result.left}")
        if name == "hang":
            need(w.observe(spec)[0] == "present", "the effect of the interrupted act is not found")


for name_, operation_, expected_ in (
    ("badOutput", "observe", "the output sizeGiB is no integer"), ("moreOutput", "observe", "an unknown output colour"), ("bigOutput", "observe", "more than 1 MiB"),
    ("linkOutput", "observe", "the output endpoint is no plain file"), ("noOutput", "observe", "leaves out the outputs ['endpoint']"), ("tell", "observe", '"note": "[redacted]"'),
    ("bigRecord", "act", "longer than 64 KiB"), ("noEnd", "act", "without a last record"), ("lateRecord", "act", "after the last one"),
    ("notLoaded", "act", "the first record is not `loaded`"), ("noRecord", "act", "PROTOCOL-7"), ("unknownReason", "act", "is no code of its interface"),
    ("noEvidence", "act", "lacks `evidence`"), ("leak", "act", r"\\x1b[31mlogin failed: [redacted]"), ("hang", "act", "passed its deadline"), ("child", "act", '"outcome": "changed"')):
    fault("Network", name_, operation_, expected_)
for name_, expected_ in (("badOutput", "the output endpoints is no list"), ("noEnd", "without a last record"), ("lateRecord", "after the last one"), ("hang", "passed its deadline")):
    fault("NTPServer", name_, "act", expected_)


class Suite:
    def __init__(self, folder, account):
        apis, self.account = definitions(), account
        self.folder, self.definitions = folder, apis.Definitions(HERE.parent / "apis", [folder])
        problems = [p for p in self.definitions.problems if folder.name in p]
        if problems:
            sys.exit("\n".join(problems))
        self.name, self.archive = folder.name, gzip.compress(pack(folder), mtime=0)
        self.version = self.definitions.extensions[self.name]["spec"]["version"]
        self.conformance = apis.read(folder / "tests/conformance.yaml")["spec"]
        check(self.definitions.kinds["Conformance"]["schema"], self.conformance, "tests/conformance.yaml")
        self.command = self.conformance["product"]["command"]
        self.runtime = pathlib.Path(tempfile.mkdtemp(prefix="bw-ansible-"))
        self.runtime.chmod(0o755)
        self.ansible = any(p.name != "implementation.yaml" for p in folder.glob("*/*.yaml") if p.parent.name in self.definitions.interfaces.all) and ansible(self.runtime)
        interfaces = self.definitions.interfaces
        self.request = interfaces.schema("protocol.yaml", {"$ref": "#/$defs/Request"}, "protocol.yaml")
        self.record = interfaces.schema("protocol.yaml", {"$ref": "#/$defs/Record"}, "protocol.yaml")

    def covers(self, name):
        """Refuse an implementation that needs what this runner does not give."""
        served = self.definitions.implementations[(name, self.name)]["spec"]
        for what, there in (("another extension", self.definitions.extensions[self.name]["spec"].get("requires")),
                            ("the wheels of `python/`", (self.folder / "python").is_dir()), ("client programs", served.get("tools"))):
            if there:
                raise NotCovered(f"it needs {what}")

    def run(self, one, text, function):
        """The mark of the case, and its line."""
        world, line = None, f"{one['interface']}: {text}"
        try:
            self.covers(one["interface"])
            world = World(self, one)
            function(world)
            return "ok", line
        except NotCovered as error:
            return "not covered", f"{line}: {error}"
        except (Failed, Refused, runbook.Invalid, OSError, KeyError, ValueError, subprocess.SubprocessError) as error:
            return "WRONG", f"{line}: {type(error).__name__}: {str(error)[:400]}"
        finally:
            if world:
                world.close()


def main():
    args = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    args.add_argument("folder", nargs="?", type=pathlib.Path, default=FAKE)
    args.add_argument("--case", action="append", default=[], help="run only the cases whose line holds this text")
    args.add_argument("--account", type=int, help="run as root, with each call as this user id")
    args = args.parse_args()
    if (os.geteuid() == 0) != bool(args.account):
        sys.exit("check-protocol: run it without root (EXTENSIONS-7), or as root with `--account`")
    if not shutil.which("bwrap"):
        sys.exit("check-protocol: it needs `bubblewrap`: a call never starts without it (PROTOCOL-12)")
    folder = args.folder.resolve()
    suite = Suite(folder, args.account or os.getuid())
    work = [(one, text, function) for one in suite.conformance["cases"]
            for text, function in {**CASES, **(FAULTS[one["interface"]] if folder == FAKE else {})}.items() if not args.case or any(part in text for part in args.case)]
    try:
        with ThreadPoolExecutor(max_workers=min(8, os.cpu_count())) as pool:
            results = list(pool.map(lambda item: suite.run(*item), work))
    finally:
        shutil.rmtree(suite.runtime, ignore_errors=True)
    for mark, line in results:
        print(f"{mark:<5}", line)
    count = {mark: sum(m == mark for m, _ in results) for mark in ("ok", "WRONG", "not covered")}
    print(f"{suite.name}: {count['ok']} of {len(results) - count['not covered']} cases pass" + (f", {count['not covered']} not covered" if count["not covered"] else ""))
    return 1 if count["WRONG"] or not count["ok"] else 0


if __name__ == "__main__":
    sys.exit(main())
