"""A call without a core, for the tests of modules, and a program that follows their runbook."""

import datetime
import importlib.util
import json
import os
import pathlib
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import threading

from bootwright import wait
from bootwright.call import Call, pause, write_private


class Clock(threading.local):
    """The time of `wait.until` in a test. It goes on only with the pauses, so a limit allows as many looks on a busy
    computer. Each look at the clock costs a moment too, because some tests take the pauses away."""

    now = 0.0

    def monotonic(self):
        self.now += 0.001
        return self.now

    def pause(self, seconds):
        pause(seconds)
        self.now += seconds


clock = wait.time = Clock()
wait.pause = clock.pause
# The same for a page: its clock goes on by one second with each pause. So `retry 1` looks twice.
PAGE_CLOCK = 'unset SECONDS; SECONDS=0; sleep() { SECONDS=$((SECONDS + 1)); command sleep "$@"; }'


class FakeCall(Call):
    """Like the call that a module gets. What it told the core is in `steps`, `notes`, `kept` and
    `findings`. A note is a dict with `message`, and `code` when it was given.

    `secrets` holds values, not paths: `{"login": {"username": "admin", "password": "example"}}`.
    """

    def __init__(self, operation="create", unit="Machine/store-01", spec=None, secrets=None, limit=3600, **fields):
        self._folder = tempfile.TemporaryDirectory(prefix="bootwright-test-")
        private, work = os.path.join(self._folder.name, "private"), os.path.join(self._folder.name, "work")
        os.mkdir(private)
        os.mkdir(work)
        files = {}
        for name, parts in (secrets or {}).items():
            files[name] = {part: os.path.join(private, "secret-%s-%s" % (name, part)) for part in parts}
            for part, value in parts.items():
                write_private(files[name][part], value)
        kind, _, name = unit.partition("/")
        end = datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(seconds=limit)
        request = {"operation": operation, "unit": unit, "context": "test", "mark": "0123456789abcdef/" + unit,
                   "deadline": end.isoformat(), "object": {"kind": kind, "metadata": {"name": name}, "spec": spec or {}},
                   "objects": {}, "inputs": {}, "secrets": files, "hosts": {}, "tools": {}, "record": {}, "work": work}
        unknown = set(fields) - set(request)
        if unknown:
            raise TypeError("a request has no field %s" % ", ".join(sorted(unknown)))
        request.update(fields)
        self.steps, self.notes = [], []
        super().__init__(request, private, self._told)
        self._end = clock.monotonic() + limit

    def remaining(self):
        return max(0.0, self._end - clock.monotonic())

    def _told(self, event):
        self.steps += [event["step"]] if "step" in event else []
        self.notes += [event["note"]] if "note" in event else []


def program(path):
    """The module in a file whose name can have a `-`, like the program of an add-on."""
    found = importlib.util.spec_from_file_location("main", path)
    module = sys.modules["main"] = importlib.util.module_from_spec(found)
    found.loader.exec_module(module)
    return module


FUNCTIONS = pathlib.Path(__file__).resolve().parents[2] / "internal/runbook/functions.sh"
# As in internal/runbook: the variables of a command and of a file, those that a page has without a word, and a command that
# prints a secret, unless the text goes only into a variable or a builtin of the shell.
VARIABLE, IN_FILE = re.compile(r"\$\{?[#!]?([A-Z][A-Z0-9_]*)"), re.compile(r"\$\{([A-Z][A-Z0-9_]*)\}")
GIVEN = {"COMMIT", "CONTEXT", "OWNER", "WORK"}
RESERVED = set("ARGS BASHPID BASH_REMATCH BASH_SUBSHELL EPOCHSECONDS EUID FILES HOME HOSTNAME IFS LINENO OPTARG OPTIND PATH PIPESTATUS PRIVATE PWD "
               "RANDOM REPLY RUNBOOK SECONDS SHELL TERM TMPDIR UID USER".split())
READS = re.compile(r"\$\((?:\s*cat(?:\s+--)?\s*|\s*<\s*)\"?\$\{?([A-Z][A-Z0-9_]*)_FILE\}?\"?\s*\)")
STAYS = re.compile(r"(?:^|[;&|({]|\b(?:local|then|do|else|if))\s*(?:[A-Za-z_][A-Za-z0-9_]*\+?=\S*|(?:printf|echo|test|\[\[?)\s[^|;&]*)$")
# jq 1.6 takes none of these names for a variable.
KEYWORD = re.compile(r"--(?:arg|argjson) (and|as|catch|def|elif|else|end|foreach|if|import|include|label|module|or|reduce|then|try)\b")
# What stands for `bootwright secret`, with the values in the folder $VALUES, and for a `sudo` that asks nothing. The start
# block looks for the id of the context.
PROGRAMS = {"bootwright": r"""#!/bin/bash
[ "$1" != context ] || { echo 0123456789abcdef; exit; }
shift; action=$1 value='' part=''; shift
declare -A given=()
while [ $# -gt 0 ]; do case $1 in
  --name) value=${2//\//+}; shift ;;
  --part) part=$2; shift ;;
  --from-file) given[$value:$part]=$2; shift ;;
  --context) shift ;;
esac; shift; done
[ "$action" != reveal ] || cat -- "$VALUES/$value:$part" 2> /dev/null || { echo 'cli.unknown: there is no such value' >&2; exit 2; }
for one in $(grep -s "^$value:" "$VALUES.parts"); do  # those that a value must have
  [ -n "${given[$one]-}" ] || [ -s "$VALUES/$one" ] || { echo "secrets.value-invalid: the part ${one##*:} is missing" >&2; exit 2; }
done
for one in "${!given[@]}"; do cp -- "${given[$one]}" "$VALUES/$one"; done
""", "sudo": r"""#!/bin/sh
while [ "$1" != -- ]; do shift; done; shift; exec "$@"
"""}


class Runbook:
    """The runbook of a module, made and followed like the real one, but by a program.

        book = Runbook(programs=folder, machines={"store-01": "local"}, visible=("mode",))
        made = book.ask(main.runbook, "create", "StoragePool/fast", spec=SPEC, objects=OBJECTS, secrets=SECRETS)
        book.ask(main.runbook, "read", "StoragePool/fast", spec=SPEC, objects=OBJECTS, secrets=SECRETS, record=made["outputs"])
        self.assertEqual([], book.follow())

    `programs` is a folder with the fake tools, found before the real ones. `machines` says per Machine `local`, or how
    `machine` of `functions.sh` gets it. `visible` names the fields that hold a word of an enumeration. `secrets` holds the
    parts that a value has. The module also sees an optional one that is not there, and its file is empty.
    """

    def __init__(self, programs=None, machines=None, visible=()):
        self.programs, self.machines, self.visible = programs, machines or {}, visible
        self.values, self.secrets, self.later, self.made, self.blocks, self.printed = {}, {}, {}, set(), [], []
        self.optional, self.recorded = set(), set()

    def ask(self, function, operation, unit, spec=None, secrets=None, secret_outputs=(), **fields):
        """Calls `runbook` for one operation, checks the answer like the core, and gives it."""
        kind, _, name = unit.partition("/")
        binding, _, target = name.partition(" on ")
        prefix = _upper(name) if not target else _upper("%s_%s" % (binding, target.rpartition("/")[2]))
        # The names of the keyring. The step of an add-on is not in its unit, so it has a made-up name here.
        place = unit if not target else "%s@%s/step" % (binding, target.rpartition("/")[2])
        real = {"object": fields.pop("object", {"kind": kind, "metadata": {"name": name}, "spec": spec or {}}),
                "objects": fields.pop("objects", {}), "inputs": fields.pop("inputs", {})}
        masked = {"object": self._mask(real["object"], prefix),
                  "objects": {one: self._mask(value, _upper(one.partition("/")[2])) for one, value in real["objects"].items()}}
        inputs = dict(self._mask(real["inputs"], prefix), operation=operation, prefix=prefix, real=real)
        declared = set(self.values)
        masked["record"] = self._mask(fields.pop("record", {}), prefix)
        self.recorded |= set(self.values) - declared
        shown = {}
        for secret, parts in (secrets or {}).items():
            parts = dict(parts, **{"ca.crt": parts.get("ca.crt", "")} if "tls.crt" in parts else {})
            for part, text in parts.items():
                variable = _upper(secret) + ("" if len(parts) == 1 else "_" + _upper(part))
                self.secrets[variable] = text
                if part == "ca.crt" and "tls.crt" in parts:
                    self.optional.add(variable)
                shown.setdefault(secret, {})[part] = "${%s}" % variable
        call = FakeCall("runbook", unit, secrets=shown, inputs=inputs, context="${CONTEXT}", mark="${OWNER}/" + unit, **masked, **fields)
        with call._folder:
            answer = function(call)
        assert set(answer) <= {"instructions", "variables", "outputs", "programs"}, "unknown fields: %s" % list(answer)
        for one in answer.get("variables", []):
            assert one["name"].startswith(prefix + "_") and one["about"], one
            self.values[one["name"]] = one["value"]
        for output in secret_outputs:
            given = answer["outputs"][output]
            for part, text in given.items() if isinstance(given, dict) else [("", given)]:
                assert re.fullmatch(r"\$\{%s_\w+_FILE\}" % prefix, text), "a secret output is the path of its file: %s" % text
                self.later[text[2:-len("_FILE}")]] = ("%s/%s" % (place, output), part)
        for one in answer["instructions"]:
            self._add(one, prefix)
        return answer

    def _mask(self, value, name, field=""):
        if isinstance(value, dict):
            return {key: self._mask(one, name if key in ("spec", "facts", "config") else name + "_" + _upper(key), key)
                    for key, one in value.items()}
        if isinstance(value, list):
            return [self._mask(one, "%s_%s" % (name, _upper(one["name"]) if isinstance(one, dict) and "name" in one else number), field)
                    for number, one in enumerate(value, 1)]
        if value is None or isinstance(value, bool) or value == "" or field in self.visible or "${" in str(value) \
                or re.search(r"^(name|kind|machine)$|Refs?$", field):
            return value
        variable, number = name, 2
        while self.values.get(variable, value) != value:  # `spec.namespace` and `inputs.namespace`, for example
            variable, number = "%s_%d" % (name, number), number + 1
        self.values[variable] = value
        return "${%s}" % variable

    def _add(self, one, prefix):
        assert one["title"] and set(one) <= {"title", "about", "run", "files", "makes", "loses"}, one
        files, makes, title = one.get("files", {}), one.get("makes", []), one["title"]
        shown = " ".join(one.get(field, "") for field in ("title", "about", "loses", "run"))
        text = "\n".join([shown, *files.values()])
        for name, value in self.values.items():
            assert not isinstance(value, str) or len(value) < 8 or value not in text, "`%s` holds the value of %s" % (title, name)
        assert "\t" not in one.get("run", ""), "`%s` has a tab, and a terminal takes it for a question" % title
        for name in KEYWORD.findall(one.get("run", "")):
            raise AssertionError("`%s` has the jq variable $%s, and jq 1.6 refuses this name" % (title, name))
        secret, known, own = {*self.secrets, *self.later}, {*GIVEN, *self.values, *self.made, *self.secrets}, {*makes, *(name + "_FILE" for name in makes)}
        known |= {name + "_FILE" for name in known & secret}
        for name in set(IN_FILE.findall("\n".join(files.values()))) - known:
            raise AssertionError("`%s` has a file with %s, which is unknown, or which only this block makes" % (title, name))
        for name in set(VARIABLE.findall(shown)) - known - RESERVED - own:
            raise AssertionError("`%s` uses the unknown variable %s" % (title, name))
        for name in set(VARIABLE.findall(shown)) & secret:
            raise AssertionError("`%s` shows the secret %s. Only a file may hold it, and `call.secret_file` gives its path" % (title, name))
        for line in one.get("run", "").splitlines():
            for found in READS.finditer(line):
                assert found[1] not in secret or STAYS.search(line[:found.start()]), \
                    "`%s` gives the secret %s to a program as an argument" % (title, found[1])
        for name in makes:
            assert name.startswith(prefix + "_"), "`%s` makes %s, which does not begin with %s_" % (title, name, prefix)
            assert name not in set(self.values) - self.recorded, "`%s` makes %s, and a field has this name" % (title, name)
        self.made |= set(makes)
        files = {name: re.sub(r'"(\$\{(\w+)\})"', lambda found: found[1] if _number(self.values.get(found[2])) else found[0], content)
                 if name.endswith((".json", ".yaml", ".yml")) else content for name, content in files.items()}
        if "run" in one:
            needs = {*VARIABLE.findall(one["run"])} & known - own
            self.blocks.append((title, one["run"].strip("\n"), files, sorted(needs), makes))

    def follow(self, times=1, shells=False):
        """Pastes each block into a real `bash`, `times` times, and gives the title and the text of each one that failed.
        With `shells`, each block gets a new `bash`, as after an interruption. `printed` has all that they printed."""
        with tempfile.TemporaryDirectory(prefix="bootwright-runbook-") as folder:
            folder = pathlib.Path(folder)
            for name in ("bin", "values", "secrets"):
                (folder / name).mkdir()
            for name, text in PROGRAMS.items():
                (folder / "bin" / name).write_text(text)
                (folder / "bin" / name).chmod(0o755)
            shutil.copy(FUNCTIONS, folder / "functions.sh")
            start = [PAGE_CLOCK, "source %s/functions.sh" % folder, "context test 0123456789abcdef c0ffee"]
            (folder / "README.md").write_text(start[-1] + "\n")
            for name, value in self.values.items():
                start.append("value %s %s" % (name, shlex.quote(value if isinstance(value, str) else json.dumps(value))))
            for name, text in self.secrets.items():
                (folder / "secrets" / name).write_text(text)
                start.append("%s %s cat %s/secrets/%s" % ("optional" if name in self.optional else "secret", name, folder, name))
            start += ["later %s %s %s" % (name, *place) for name, place in self.later.items()]
            (folder / "values.parts").write_text("".join("%s:%s\n" % (place.replace("/", "+"), part) for place, part in self.later.values()))
            start += ["machine %s %s" % one for one in self.machines.items()] + ["ready"]
            path = [str(self.programs)] if self.programs else []
            environment = dict(os.environ, PATH=":".join(path + [str(folder / "bin"), os.environ["PATH"]]), VALUES=str(folder / "values"),
                               XDG_STATE_HOME=str(folder / "state"), RUNBOOK_PAUSE="0.05")
            script = []
            for number, (title, run, files, uses, makes) in enumerate(self.blocks):
                for name, text in files.items():
                    path = folder / str(number) / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(text)
                fill = ["fill %d %s" % (number, " ".join(files))] if files else []
                block = ["(", "set -e", " ".join(["begin", *uses]), *fill, run, *(["keep " + " ".join(makes)] if makes else []), ")"]
                script += [(title, "\n".join(block + ["echo \"=== $?\"", ""]))] * times
            self.printed, failed = [], []
            groups = [[one] for one in script] if shells else [script]
            for group in groups:
                done = subprocess.run(["bash", "--norc", "--noprofile"], input="\n".join(start + ["echo '=== 0'"] + [text for _, text in group]),
                                      env=environment, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=300, encoding="utf-8")
                parts = re.split(r"^=== (\d+)\n", done.stdout, flags=re.M)
                for (title, _), text, code in zip([("start", "")] + group, parts[::2], parts[1::2]):
                    self.printed.append((title, text))
                    if code != "0" or title != "start" and not text.endswith("ok\n"):
                        failed.append((title, text))
            return failed

    def check_shell(self, case, *codes, width=110, folder=""):
        """Lets `shellcheck` read each block and its files `.sh`, and wants lines that fit on a page. A text can use what another
        one sets, read a file of the page and loop over one name. `codes` does not count either, and a line without `folder`."""
        if not shutil.which("shellcheck"):
            case.skipTest("shellcheck is not here")
        texts = {}
        for title, run, files, *_ in self.blocks:
            texts.update({title: run, **{name: text for name, text in files.items() if name.endswith(".sh")}})
        leave = ",".join(["SC1091", "SC2034", "SC2043", "SC2066", "SC2153", "SC2154", *codes])
        for title, text in texts.items():
            with case.subTest(title):
                case.assertEqual("", subprocess.run(["shellcheck", "--shell", "bash", "--exclude", leave, "-"], input="{\n%s\n}\n" % text,
                                                    capture_output=True, text=True).stdout)
                case.assertLess(max(map(len, text.replace(folder, "").splitlines())), width)


def _upper(text):
    return re.sub(r"[^A-Z0-9]+", "_", re.sub(r"([a-z0-9])([A-Z])", r"\1_\2", str(text)).upper()).strip("_")


def _number(value):
    return isinstance(value, (int, float)) and not isinstance(value, bool)
