"""The runbook writer in small: turns the instructions of an implementation into a page, and follows a page.

It shows that the contract of `lifecycle/runbook.md` can be carried out, before the core has a writer."""
import pathlib
import re
import shlex
import subprocess

MARK = re.compile(r"^( *)```sh\n(.*?)^ *```$", re.S | re.M)
SECRET = ("secrets/", "produced/")


class Invalid(Exception):
    """An instruction that cannot stand in a runbook (`runbook.invalid-instruction`)."""


def seconds(text):
    return sum(int(n) * {"h": 3600, "m": 60, "s": 1}[u] for n, u in re.findall(r"(\d+)([hms])", text))


def quoted(text):
    """One word on one line: a control character would end the line of the page."""
    if any(ord(c) < 32 or ord(c) == 127 for c in text):
        return "$'" + "".join(f"\\x{ord(c):02x}" if ord(c) < 32 or ord(c) == 127 else "\\" + c if c in "\\'" else c for c in text) + "'"
    return shlex.quote(text)


def pieces(text):
    return text["parts"] if isinstance(text, dict) and "parts" in text else [text]


def laters(text):
    return [one["later"] for one in pieces(text) if isinstance(one, dict)]


def words(text, public, remote):
    """One word for the shell. Fixed text is quoted, a value is read when the command runs."""
    out = ""
    for one in pieces(text):
        if isinstance(one, str):
            out += quoted(one) if one or len(pieces(text)) == 1 else ""
        elif one.get("as") == "file":
            if remote:
                raise Invalid(f"{one['later']}: a file of the work folder is not on the machine")
            out += f'"$RUN/{one["later"]}"'
        elif one["later"].startswith(SECRET) and one["later"] not in public:
            raise Invalid(f"{one['later']}: a secret value is no word of a command (RUNBOOK-12)")
        else:
            how = one.get("encode", "plain")
            out += f'"$(value {one["later"]})"' if how == "plain" else f'"$(encode {how} {one["later"]})"'
    return out


class Page:
    """One page for one object, and the files beside it."""

    def __init__(self, owner, title, given, places, public=(), intro="", place="build"):
        self.place = place
        self.owner, self.title, self.given, self.places, self.public = owner, title, given, places, set(public)
        self.prefix, self.files, self.text, self.count, self.byhand = "", {}, [f"# {title}", "", intro.strip(), ""] if intro else [f"# {title}", ""], 0, []

    def part(self, title, instructions):
        self.text += [f"## {title}", ""]
        self.prefix = "before-" if title == "Look first" else ""
        for one in instructions:
            self.count += 1
            self.add(one)

    def raw(self, text, lines=(), expect="", gives=(), warn=""):
        """An instruction that the core writes itself."""
        self.count += 1
        pad = " " * len(f"{self.count}. ")
        self.given |= set(gives)
        self.text += [f"{self.count}. {text}" + ("" if lines else " (by hand)"), ""] + ([pad + warn, ""] if warn else [])
        if not lines:
            self.byhand.append(text)
        if lines:
            self.text += [pad + line for line in ("```sh", *lines, "```")] + [""]
        if expect:
            self.text += [pad + expect, ""]

    def beside(self, name, text):
        """Keep a file beside the page. Gives its name and the values that have to be filled in."""
        used = laters(text)
        body = "".join(one if isinstance(one, str) else "@@" + ("" if one.get("encode", "plain") == "plain" else one["encode"] + ":") + one["later"] + "@@" for one in pieces(text))
        for path in used:
            if any(f"@@{path}@@" in one for one in pieces(text) if isinstance(one, str)):
                raise Invalid(f"{name}: the text holds the mark of {path}")
        body = body if body.endswith("\n") else body + "\n"
        name = next((n for n, there in self.files.items() if there == body), self.prefix + name)
        if self.files.get(name, body) != body:
            name = f"{self.count}-{name}"
        self.files[name] = body
        inside = self.place + "/" if self.place == "build" else ""  # a change has its own `env.sh` (RUNBOOK-31)
        return f'"$PAGES/{inside}{self.owner}/{name}"', used

    def add(self, one):
        used = [p for w in one.get("run", []) for p in laters(w)] + laters(one.get("input", "")) + laters(one.get("file", {}).get("content", ""))
        for path in used:
            if path not in self.given:
                raise Invalid(f"{path}: nothing before this instruction gives it: {one['text']} (RUNBOOK-11)")
        lines, remote = [], one.get("machine")
        if effect := one.get("effect"):
            proof = "".join(f", {k} `{v}`" for k, v in effect.get("identity", {}).items())
            lines += [f"**{'This loses data' if effect['class'] == 'data-loss' else 'This trusts something new'}:** {effect['action']}: {effect['object']}{proof}. Check that it is the right one first.", ""]
        block = [f"have {' '.join(dict.fromkeys(used))} &&"] if used else []
        prefix = f"on {remote} " if remote else ""
        if "file" in one:
            name, filled = self.beside(pathlib.PurePath(one["file"]["path"]).name, one["file"]["content"])
            source = f"fill {name} {' '.join(dict.fromkeys(filled))} |" if filled else ""
            block.append(" ".join(filter(None, [source, f"{prefix}install -D -m {one['file'].get('mode', '0600')} /dev/stdin {shlex.quote(one['file']['path'])}", "" if filled else f"< {name}"])))
        elif "run" in one:
            command = " ".join(words(w, self.public, remote) for w in one["run"])
            command, stays = prefix + command, None
            if "gives" in one:
                path = self.places(one["gives"])
                if one.get("secret"):
                    path = f"produced/{self.owner}/{one['gives']}"
                command = f"keep {path} {command}"
                stays = path if path.startswith(SECRET) else None  # a value that is there stays (RUNBOOK-14)
                self.given.add(path)
            if "until" in one:
                command = f"again {seconds(one['until']['every'])} {seconds(one['until']['limit'])} {command}"
            if "input" in one:
                text = pieces(one["input"])
                if len(text) == 1 and isinstance(text[0], dict):
                    command += f' < "$RUN/{text[0]["later"]}"'
                else:
                    name, filled = self.beside(pathlib.PurePath(str(one["run"][-1])).name if one["run"][0] == "cmp" else "input", one["input"])
                    command = f"fill {name} {' '.join(dict.fromkeys(filled))} | {command}" if filled else f"{command} < {name}"
            block.append(command)
            if stays:
                block = [f"have {stays} 2> /dev/null ||", *(["{ " + block[0], block[1] + "; }"] if used else block)]
        else:
            self.byhand.append(one["text"])
        number = f"{self.count}. "
        pad = " " * len(number)
        self.text.append(number + one["text"] + ("" if block else " (by hand)"))
        self.text.append("")
        for line in lines:
            self.text.append(pad + line if line else "")
        if block:
            self.text += [pad + line for line in ("```sh", *block, "```")] + [""]
        if "expect" in one:
            self.text += [pad + one["expect"], ""]

    def markdown(self):
        return "\n".join(self.text).rstrip("\n") + "\n"


def blocks(markdown):
    return ["".join(line.removeprefix(pad) + "\n" for line in body.splitlines()) for pad, body in MARK.findall(markdown)]


def follow(markdown, pages, run, kind, name, env, prelude=""):
    """What a person does: every command of the page, in order, and stop at the first that fails."""
    script = [f"cd {shlex.quote(str(pages))} && . ./env.sh && files {kind}/{name} || exit 90", prelude]
    script += [f"{{\n{block}}} || {{ echo 'stopped at block {n}' >&2; exit 91; }}" for n, block in enumerate(blocks(markdown), 1)]
    return subprocess.run(["bash", "-c", "\n".join(script)], capture_output=True, text=True, timeout=60, stdin=subprocess.DEVNULL,
                          env={"PATH": "/usr/bin:/usr/sbin", "HOME": str(run), "RUN": str(run), **env})
