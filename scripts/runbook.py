"""The runbook writer in small: turns the instructions of an implementation into a page, and follows a page.

It shows that the contract of `lifecycle/runbook.md` can be carried out, before the core has a writer."""
import pathlib
import re
import shlex
import subprocess

BLOCK = re.compile(r"^```sh\n(.*?)^```$", re.S | re.M)
MARK = re.compile(r"@@((base64|json):)?[A-Z][A-Z0-9_]*@@")
PLAIN = re.compile(r"[A-Za-z0-9 _./:=@%+,{}()\[\]~^#|&;<>*?'-]*")  # between double quotes the shell leaves these as they are
SECRET = ("secrets/", "produced/")
# What the shell, a common tool or the pages themselves read under this name (RUNBOOK-37).
TAKEN = re.compile(r"(?:PATH|HOME|SHELL|USER|LOGNAME|UID|EUID|PPID|IFS|PWD|OLDPWD|TERM|LANG|LANGUAGE|MAIL|EDITOR|VISUAL|PAGER|TZ|TMPDIR|HOSTNAME|HOSTTYPE|OSTYPE|MACHTYPE|RANDOM|SECONDS|LINENO|COLUMNS|LINES|REPLY|DISPLAY|KUBECONFIG"
                   r"|ENVIRONMENT|WORK|PAGES|HERE|PRIVATE|OWNER|PASS|ABSENT|ANSWER|SAVED|(?:BASH|LC|LD|SSH|SUDO|GIT|XDG|DBUS|PS|PROMPT|HIST|COMP|FUNC|OPT|ANSIBLE|PYTHON|GPG|CURL|OPENSSL|REGISTRY|CONTAINERS?|PODMAN|LIBVIRT|[A-Z]+_PROXY)(?:_.*|[0-9]*))")
WIDTH, OK = 100, "echo ok"  # a block that ends without `ok` has failed: some commands fail without a word


class Invalid(Exception):
    """An instruction that cannot stand in a runbook (`runbook.invalid-instruction`)."""


class Names:
    """The variable of each value (RUNBOOK-37). When two want one name, write everything again: then both have their kind."""

    def __init__(self, run="PASS"):
        self.run, self.of, self.long, self.stable = run, {}, set(), True

    def variable(self, path):
        if path not in self.of:
            name = self.short(path)
            other = next((p for p, n in self.of.items() if n == name), None)
            if other:
                if {path, other} <= self.long:
                    name = f"{name}_{sum(n.startswith(name) for n in self.of.values()) + 1}"
                else:
                    self.long |= {path, other}
                    self.stable = False
            self.of[path] = name
        return self.of[path]

    def again(self):
        """True when the text has to be written once more."""
        if self.stable:
            return False
        self.of, self.stable = {}, True
        return True

    def short(self, path):
        if path in ("owner", "operation"):
            return {"owner": "OWNER", "operation": self.run}[path]
        group, _, rest = path.partition("/")
        kind, rest = {"secrets": ("Secret", rest), "machines": ("Machine", rest)}.get(group) or rest.split("/", 1)
        words = rest.split("/")
        if len(words) > 2 and words[-1] == words[-2]:
            words.pop()  # the only part of a value has the name of its type
        name = re.sub(r"[^A-Z0-9]+", "_", "_".join(w.strip(".") for w in words).upper())
        return f"{kind.upper()}_{name}" if path in self.long or TAKEN.fullmatch(name) or name[0].isdigit() else name


def seconds(text):
    return sum(int(n) * {"h": 3600, "m": 60, "s": 1}[u] for n, u in re.findall(r"(\d+)([hms])", text))


def quoted(text):
    """One word on one line: a control character would end the line of the page."""
    if any(ord(c) < 32 or ord(c) == 127 for c in text):
        return "$'" + "".join(f"\\x{ord(c):02x}" if ord(c) < 32 or ord(c) == 127 else "\\x21" if c == "!" else "\\" + c if c in "\\'" else c for c in text) + "'"
    return shlex.quote(text)


def pieces(text):
    return text["parts"] if isinstance(text, dict) and "parts" in text else [text]


def laters(text):
    return [one["later"] for one in pieces(text) if isinstance(one, dict)]


def lines(tokens, before=""):
    """The words of a command, with a line for each group that does not fit any more."""
    out, now = [], before
    for word in tokens:
        if now.strip() and len(now) + 1 + len(word) > WIDTH:
            out, now = [*out, now + " \\"], "  " + word
        else:
            now = f"{now} {word}" if now.strip() else now + word
    return "\n".join([*out, now])


class Page:
    """One page for one object, and the files beside it."""

    def __init__(self, owner, title, given, places, public=(), intro="", place="build", names=None, whole=None, former=None, paths=()):
        """`given`: the paths that have a value. `places`: the path of what an instruction gives. `whole`: for a part of a produced
        value, how `store` names the object and its parts. `former`: the values that the page writes with `_BEFORE`.
        `paths`: the values that are no text, so that the variable names a file."""
        self.owner, self.title, self.given, self.places, self.public, self.place = owner, title, given, places, set(public), place
        self.names, self.whole, self.former = names or Names(), whole or (lambda path: None), former or {}
        self.prefix, self.files, self.count, self.byhand, self.paths, self.values = "", {}, 0, [], set(paths), {}
        self.look = False
        self.text = [f"# {title}", ""] + ([intro.strip(), ""] if intro else [])
        folder = f"build/{owner}" if place == "build" else owner
        self.text += ["Begin here, in a shell that has the [variables]({}#2-set-the-variables):".format("../../README.md" if place == "build" else "../README.md"), "", "```sh", f"page {folder}", "```", ""]

    # --- values and variables

    def path(self, later):
        """The path of a value in the whole runbook."""
        if not later.startswith("values/"):
            return later
        path = f"values/{self.owner}/{later[7:]}"
        return path + "/before" if self.look and path in self.former else path

    def name(self, later):
        return self.names.variable(self.path(later))

    def declare(self, values):
        """What `values` of the answer holds. With a former text it is a value of "Look first"."""
        for short, one in values.items():
            path = f"values/{self.owner}/{short}"
            if self.look and self.values.get(path, one) != one:
                self.former[path] = one
                path += "/before"
            self.values[path] = one
            self.given.add(path)

    def words(self, text, remote=None):
        """One word for the shell. The shell puts in a value when the command runs, and reads nothing in it."""
        parts, out = pieces(text), []
        for n, one in enumerate(parts):
            if isinstance(one, str):
                out.append((False, one))
                continue
            path = self.path(one["later"])
            name = self.names.variable(path)
            if one.get("as") == "file":
                if remote:
                    raise Invalid(f"{path}: a private file is not on the machine")
                out.append((True, f"${name}" if path in self.paths else f"$(file {name})"))
            elif path in self.paths:
                raise Invalid(f"{path}: this is a file, and no word of a command")
            elif path.startswith(SECRET) and path not in self.public:
                raise Invalid(f"{path}: a secret value is no word of a command (RUNBOOK-12)")
            elif one.get("encode", "plain") != "plain":
                out.append((True, f"$(encode {one['encode']} {name})"))
            else:
                follows = parts[n + 1] if n + 1 < len(parts) and isinstance(parts[n + 1], str) else ""
                out.append((True, f"${{{name}}}" if re.match(r"[A-Za-z0-9_]", follows) else f"${name}"))
        if not any(value for value, _ in out):
            return quoted("".join(one for _, one in out))
        if all(value or PLAIN.fullmatch(one) for value, one in out):
            return '"' + "".join(one for _, one in out) + '"'
        return "".join(f'"{one}"' if value else quoted(one) for value, one in out if one)

    # --- parts and instructions

    def part(self, title, instructions, values=None):
        self.look = title == "Look first"
        self.prefix = "before-" if self.look else ""
        self.declare(values or {})
        self.text += [f"## {title}", ""]
        for one in instructions:
            self.add(one)

    def raw(self, title, block="", about="", expect="", gives=(), effect=""):
        """An instruction that the core writes itself."""
        self.count += 1
        self.given |= set(gives)
        self.text += [f"### {self.count}. {title}" + ("" if block else " (by hand)"), ""]
        if not block:
            self.byhand.append(title)
        self.text += [x for one in (about, effect and "> " + effect) if one for x in (one, "")]
        if block:
            self.text += ["```sh", block.rstrip("\n") + " &&\n" + OK, "```", ""]
        if expect:
            self.text += [expect, ""]

    def beside(self, name, text):
        """Keep a file beside the page. Gives its name, and whether it has marks to fill in."""
        for one in pieces(text):
            if isinstance(one, str) and MARK.search(one):
                raise Invalid(f"{name}: the text looks like the mark of a variable")
        body = "".join(one if isinstance(one, str) else "@@" + ("" if one.get("encode", "plain") == "plain" else one["encode"] + ":") + self.name(one["later"]) + "@@" for one in pieces(text))
        body = body if body.endswith("\n") else body + "\n"
        name = next((n for n, there in self.files.items() if there == body), self.prefix + name)
        if self.files.get(name, body) != body:
            name = f"{self.count}-{name}"
        self.files[name] = body
        return f'"$(fill {shlex.quote(name)})"' if laters(text) else f'"$HERE/{name}"'

    def source(self, one):
        """What a command gets on standard input: a prefix, and a redirection."""
        text = pieces(one["input"])
        if len(text) == 1 and isinstance(text[0], dict):
            path = self.path(text[0]["later"])
            return ("", f' < "${self.names.variable(path)}"') if path in self.paths else (f"value {self.names.variable(path)} | ", "")
        return "", " < " + self.beside("input" if one["run"][0] != "cmp" else pathlib.PurePath("".join(p for p in pieces(one["run"][-1]) if isinstance(p, str))).name, one["input"])

    def command(self, one):
        """One command of an instruction, as lines for the shell."""
        machine = one.get("machine")
        prefix = f'on "${self.names.variable("machines/" + machine)}" ' if machine else ""
        say = lambda text: [self.words(w, machine) for w in text]  # noqa: E731
        if "file" in one:
            file = one["file"]
            path = file["path"]
            last = next(p for p in reversed(pieces(path)) if isinstance(p, str))
            return lines(["install", "-D", "-m", file.get("mode", "0600"), "/dev/stdin", self.words(path, machine)], prefix.rstrip()) + " < " + self.beside(pathlib.PurePath(last).name, file["content"])
        judge = f"prints {self.words(one['prints'])} " if "prints" in one else f"matches {quoted(one['matches'])} " if "matches" in one else ""
        repeat = f"again {seconds(one['until']['every'])} {seconds(one['until']['limit'])} " if "until" in one else ""
        before, after = self.source(one) if "input" in one else ("", "")
        text = before + lines(say(one["run"]), (repeat + judge + prefix).rstrip()) + after
        if "or" in one:
            text = f"{text} ||\n{indent(lines(say(one['or']), prefix.rstrip()))}"
        if "gives" not in one:
            if "unless" in one:
                return "{ " + lines(say(one["unless"]), prefix.rstrip()) + " > /dev/null 2>&1 ||\n" + indent(text) + "; }"
            return f"{{ {text}; }}" if "or" in one else text
        path = self.places(one["gives"])
        name = self.names.variable(path)
        text = f"{name}=$({text})"
        if one.get("path"):
            self.paths.add(path)
        self.given.add(path)
        if one.get("secret") and not path.startswith(SECRET):
            raise Invalid(f"{path}: an output is no secret")
        whole = self.whole(path)
        if one.get("once"):
            return f"{{ given {name} ||\n{indent(f'{{ {text} &&')}\n    save {name}; }}; }}"
        if not whole:
            return text if path.startswith(SECRET) else f"{text} &&\nsave {name}"  # a derived secret stays in this shell
        # A value that the product or a page makes, and that Bootwright keeps (RUNBOOK-14).
        if path in self.public:
            return f'if absent {name} && [ -z "${name}" ]; then\n{indent(text)} &&\n  save {name}\nfi'
        where, parts = whole
        last = all(p in self.given for p in parts.values())
        keep = f" &&\n{indent(lines(['store', *where, *(f"{part}={'@' * (p in self.paths)}{self.names.variable(p)}" for part, p in parts.items())]))}" if last else ""
        return f"if absent {name}; then\n{indent(text)}{keep}\nfi"

    def add(self, one):
        if any("```" in one.get(text, "") for text in ("title", "about", "expect")):
            raise Invalid(f"a command stands in the text: {one['title']}")
        self.count += 1
        effect, commands = one.get("effect"), one.get("do", [])
        made, used = set(), []
        if "when" in one and set(map(self.path, (p for text in one["when"]["run"] for p in laters(text)))) - self.given:
            raise Invalid(f"nothing before this instruction gives what `when` needs: {one['title']} (RUNBOOK-11)")
        for command in commands:
            texts = [*command.get("run", []), *command.get("unless", []), *command.get("or", []), command.get("input", ""), command.get("prints", "")]
            texts += [command["file"]["path"], command["file"]["content"]] if "file" in command else []
            for path in [self.path(p) for text in texts for p in laters(text)]:
                if path not in self.given | made:
                    raise Invalid(f"{path}: nothing before this command gives it: {one['title']} (RUNBOOK-11)")
                if path not in made:
                    used.append(path)
            if "machine" in command:
                used.insert(0, f"machines/{command['machine']}")
            if "gives" in command:
                made.add(self.places(command["gives"]))
        self.text += [f"### {self.count}. {one['title']}" + ("" if commands else " (by hand)"), ""]
        if not commands:
            self.byhand.append(one["title"])
        if "about" in one:
            self.text += [one["about"], ""]
        if effect:
            proof = []
            for key, value in effect.get("identity", {}).items():
                short = re.sub(r"(?<=[a-z0-9])(?=[A-Z])", "-", key).lower()
                if self.values.get(f"values/{self.owner}/{short}", {}).get("value") != value:
                    self.declare({short: {"text": f"What proves that it is the right one: {key}", "value": value}})
                proof.append(f"`${self.name('values/' + short)}`")
            loses = {"data-loss": "This loses data.", "trust": "This trusts something new."}.get(effect["class"], "This changes something.")
            self.text += [f"> **{loses}** {effect['action']}: {effect['object']}." + (f" The right one has the value of {', '.join(proof)}." if proof else ""), ""]
        if commands:
            if "when" in one:
                asked = "answer " + self.command(one["when"])
                used += [p for text in one["when"]["run"] for p in map(self.path, laters(text))] + ([f"machines/{one['when']['machine']}"] if "machine" in one["when"] else [])
            block = [self.command(command) for command in commands]
            if "when" in one:
                block = [asked, "if [ $ANSWER = yes ]; then\n" + indent(" &&\n".join(block)) + "\nfi"]
            need = lines([self.names.variable(p) for p in dict.fromkeys(used)], "need")
            self.text += ["```sh", " &&\n".join([need, *block, OK] if used else [*block, OK]), "```", ""]
        if "expect" in one:
            self.text += [one["expect"], ""]

    def markdown(self):
        return "\n".join(self.text).rstrip("\n") + "\n"


def indent(text):
    return "\n".join("  " + line if line else line for line in text.split("\n"))


def assign(names, values):
    """The lines of the start page for the values of one object."""
    rows = [(f"{names.variable(path)}={quoted(one['value'])}", one["text"]) for path, one in values.items()]
    wide = max((len(row) for row, _ in rows if len(row) < 60), default=0)
    return "\n".join(f"{row:<{wide}}  # {text}" for row, text in rows)


def fetch(names, path, filled=(), several=(), paths=()):
    """The line of the start page for a secret value (RUNBOOK-39). `filled`: the Secrets that a page fills. `several`: the
    produced values with more than one part, as `<Kind>/<name>/<value>`. `paths`: those that are no text."""
    group, *middle, part = path.split("/")
    if group == "secrets":
        [name] = middle
        return (f'made {names.variable(path)} --name {name} --part {part}' if name in filled else
                f'{names.variable(path)}=$(bootwright secret reveal --context "$ENVIRONMENT" --name {name} --part {part})')
    kind, name, value = middle
    return f"made {'@' * (path in paths)}{names.variable(path)} --of {kind}/{name} --part {value}" + (f".{part}" if f"{kind}/{name}/{value}" in several else "")


def blocks(markdown):
    return BLOCK.findall(markdown)


KEYRING = r'''#!/usr/bin/python3 -I
"""It plays `bootwright` for a page: the keyring of the context `lab`, as files below $KEYRING."""
import json, os, pathlib, re, stat, sys
args, keyring = sys.argv[1:], pathlib.Path(os.environ["KEYRING"])
def take(flag):
    i = args.index(flag); value = args[i + 1]; del args[i:i + 2]; return value
if args[:2] == ["context", "current"]:
    sys.exit(print(json.dumps({"result": {"name": "lab", "id": (keyring/"id").read_text()}})))
group, verb = args.pop(0), args.pop(0)
assert group == "secret" and take("--context") == "lab", sys.argv
place = keyring/(f"Secret/{take('--name')}" if "--name" in args else take("--of"))
if verb == "reveal":
    part, out = place/take("--part"), take("--output-file") if "--output-file" in args else None; assert not args, args
    if not part.is_file():
        sys.exit(print(f"error: {place.name} has no value (secrets.value-missing)", file=sys.stderr) or 3)
    os.write(1 if out is None else os.open(out, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), part.read_bytes())
elif verb == "set":
    found = {}
    while args:
        part, source = take("--part"), pathlib.Path(take("--from-file"))
        assert source.is_file() and stat.S_IMODE(source.stat().st_mode) == 0o600, "the file is not private"
        found[part] = source.read_bytes()
    place.mkdir(parents=True, exist_ok=True)
    for part, data in found.items(): (place/part).write_bytes(data)
else:
    sys.exit(f"no such command: {verb}")
'''


def follow(page, pages, run, env, start="", count=None):
    """What a person does: set the variables, then paste every block of the page in order. Here it stops at the first that fails."""
    script = [f"cd {shlex.quote(str(pages))} && ENVIRONMENT=lab WORK={shlex.quote(str(run))} && . ./functions.sh || exit 90", start]
    script += [f"{{\n{block}}} || {{ echo 'stopped at block {n}' >&2; exit 91; }}" for n, block in enumerate(blocks(page)[:count], 1)]
    return subprocess.run(["bash", "-c", "\n".join(script)], capture_output=True, text=True, timeout=60, stdin=subprocess.DEVNULL,
                          env={"PATH": "/usr/bin:/usr/sbin", "HOME": str(run), **env})
