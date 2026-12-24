"""Words with every awkward character reach the tool as they are: here, on a machine, from a variable and from a file. And the
shell functions of the pages stop where they must."""
import base64
import json
import os
import pathlib
import shlex
import shutil
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

NASTY = ["a b", "$(touch PWNED)", "`touch PWNED`", "it's", '"q"', "a;touch PWNED", "line\nend", "tab\there", "\x1b[31m!x'\\", "*", "\\", "-n", "@@owner@@", "ä€", "$WORK", "~", "a&&b", "!x", "#c", "x\\", "```"]
SHOW = "#!/usr/bin/python3 -I\nimport json, sys\nprint(json.dumps(sys.argv[1:]))\n"
TOOLS = {
    "show": SHOW,
    # ssh gives the words to the shell of the other side, and `sudo --` runs them.
    "ssh": '#!/bin/sh\n[ "$1" = -F ] && [ "$3 $4" = "-- box" ] && [ -s "$2.known" ] || exit 9\nexec bash --posix -c "$5"\n',
    "sudo": '#!/bin/sh\n[ "$1" = -- ] && shift\nexec "$@"\n',
    "touch-count": '#!/bin/bash\necho x >> "$1"\n[ "$(wc -l < "$1")" -ge 3 ]\n',
}
NAMES = [f"v{n}" for n in range(len(NASTY))]
LATER = [{"later": f"values/{name}"} for name in NAMES]
SECRET = "p 'w\"\\ $(touch PWNED)\nsecond line"


def places(gives):
    return f"outputs/Kind/one/{gives}"


def page(t, *instructions, title="Do"):
    values = {name: {"text": "A value.", "value": text} for name, text in zip(NAMES, NASTY)}
    given = {"operation", "owner", "secrets/login/password"}
    names, one = runbook.Names(), None
    while one is None or names.again():
        one = runbook.Page("Kind/one", "Quoting", given, places, names=names)
        one.part(title, instructions, values)
    start = runbook.assign(names, one.values) + f"\n{names.variable('owner')}=me PASS=op-1 {names.variable('machines/box')}=box\n"
    start += f"{names.variable('secrets/login/password')}={shlex.quote(SECRET)}\nBOX_KEY=k BOX_HOST_KEY=h\nmachine \"$BOX\" root 192.0.2.1 BOX_KEY BOX_HOST_KEY\nload\n"
    folder = t / "pages/build/Kind/one"
    folder.mkdir(parents=True, exist_ok=True)
    for name, text in one.files.items():
        (folder / name).write_text(text)
    return one, start


def follow(t, one, start):
    return runbook.follow(one.markdown(), t / "pages", t / "work", {"PATH": f"{t}/bin:/usr/bin", "XDG_RUNTIME_DIR": str(t / "memory")}, start)


def awkward(t):
    """Every word arrives as it is, on each way."""
    deep, both = str(t / "made/deep/file"), {"parts": ["x=", LATER[1], "$z", LATER[3]]}
    lines = [part for later in LATER for part in (later, "\n")]
    one, start = page(
        t,
        {"title": "Here", "do": [{"run": ["show", *NASTY, ""], "gives": "here"}, {"run": ["show", *LATER], "gives": "here-value"}]},
        {"title": "There", "do": [{"machine": "box", "run": ["show", *NASTY, ""], "gives": "there"}, {"machine": "box", "run": ["show", *LATER], "gives": "there-value"},
                                  {"machine": "box", "run": ["show", both], "gives": "joined"}]},
        {"title": "A file", "do": [{"machine": "box", "file": {"path": deep, "mode": "0640", "content": {"parts": ["\n".join(w for w in NASTY if "@@" not in w) + "\n", *lines]}}}]},
        {"title": "Encoded", "do": [{"file": {"path": "encoded", "content": {"parts": ['{"a": ', {"later": "secrets/login/password", "encode": "json"}, ', "b": "', {"later": "secrets/login/password", "encode": "base64"}, '"}\n']}}},
                                    {"run": ["cat", "encoded"], "gives": "encoded"}]},
        {"title": "Once", "do": [{"run": ["openssl", "rand", "-hex", "9"], "gives": "once", "once": True}]},
        {"title": "Input", "do": [{"machine": "box", "run": ["cat"], "input": {"later": "secrets/login/password"}, "gives": "input", "secret": False}]},
        {"title": "A private file", "do": [{"run": ["cat", {"later": "secrets/login/password", "as": "file"}], "prints": SECRET},
                                           {"run": ["stat", "--format", "%a", {"later": "secrets/login/password", "as": "file"}], "prints": "600"}]})
    ended = follow(t, one, start)
    assert ended.returncode == 0, ended.stderr
    first = (t / "work/values").read_text()
    assert follow(t, one, start).returncode == 0 and (t / "work/values").read_text().count("[ONE_ONCE]") == 1 < (t / "work/values").read_text().count("[ONE_HERE]") and first.count("ONE_ONCE") == 1
    kept = subprocess.run(["bash", "-c", 'declare -A SAVED; . "$1"; for n in "${!SAVED[@]}"; do printf "%s\\0%s\\0" "$n" "${SAVED[$n]}"; done', "-", t / "work/values"], capture_output=True, text=True, check=True).stdout.split("\0")
    kept = dict(zip(kept[::2], kept[1::2]))
    assert json.loads(kept["ONE_HERE"]) == json.loads(kept["ONE_THERE"]) == [*NASTY, ""]
    assert json.loads(kept["ONE_HERE_VALUE"]) == json.loads(kept["ONE_THERE_VALUE"]) == NASTY
    assert json.loads(kept["ONE_JOINED"]) == ["x=" + NASTY[1] + "$z" + NASTY[3]]
    assert pathlib.Path(deep).read_text() == "\n".join(w for w in NASTY if "@@" not in w) + "\n" + "\n".join(NASTY) + "\n"
    assert oct(os.stat(deep).st_mode)[-3:] == "640"
    assert json.loads(kept["ONE_ENCODED"]) == {"a": SECRET, "b": base64.b64encode(SECRET.encode()).decode()}
    assert kept["ONE_INPUT"] == SECRET
    assert not list(t.rglob("PWNED")) and not list((t / "memory").iterdir()), "something ran, or a private file stayed"
    assert SECRET not in one.markdown() + "".join(one.files.values()) + start.replace(shlex.quote(SECRET), "")


def stops(t):
    """What fails, and what is missing, stops the page. The commands after it do not run."""
    after = {"title": "After", "do": [{"run": ["touch", str(t / "AFTER")]}]}
    for title, bad, says in (
            ("a command that fails", [{"run": ["false"], "gives": "never"}], ""),
            ("the first of two", [{"run": ["false"]}, {"run": ["touch", str(t / "AFTER")]}], ""),
            ("another answer", [{"run": ["echo", "no"], "prints": "yes"}], 'it must print "yes", and it printed "no"'),
            ("a pattern", [{"run": ["echo", "4.9"], "matches": "^5"}], "does not fit"),
            ("a failure behind an answer", [{"run": ["bash", "-c", "echo yes; exit 1"], "prints": "yes"}], ""),
            ("a missing value", [{"run": ["show", {"later": "owner"}]}], "missing: OWNER"),
            ("a missing value in a file", [{"file": {"path": "f", "content": {"later": "owner"}}}], "missing: OWNER"),
            ("a limit", [{"run": ["false"], "until": {"every": "1s", "limit": "1s"}}], "gave up"),
            ("a machine that nobody reaches", [{"machine": "far", "run": ["true"]}], "no trusted host key of the machine: far"),
            ("no other way", [{"run": ["false"], "or": ["false"], "gives": "never"}], "")):
        one, start = page(t, {"title": "Bad", "do": bad}, after)
        ended = follow(t, one, start + "OWNER= FAR=far\n")
        assert ended.returncode == 91 and says in ended.stderr and "stopped at block 2" in ended.stderr, (title, ended.returncode, ended.stderr)
        assert not (t / "AFTER").exists() and "NEVER" not in (t / "work/values").read_text(), title
    one, start = page(t, {"title": "Not needed", "when": {"run": ["false"]}, "do": [{"run": ["false"]}]}, {"title": "Far", "when": {"machine": "far", "run": ["true"]}, "do": [{"run": ["touch", str(t / "AFTER")]}]})
    ended = follow(t, one, start + "FAR=far\n")
    assert ended.returncode == 91 and "stopped at block 3" in ended.stderr and not (t / "AFTER").exists(), ended.stderr
    one, start = page(t, {"title": "Needed", "when": {"machine": "box", "run": ["true"]}, "do": [{"run": ["touch", str(t / "WHEN")]}]}, {"title": "Good", "do": [
        {"run": ["false"], "or": ["echo", "other"], "gives": "other"}, {"run": ["false"], "unless": ["true"]}, {"run": ["touch", str(t / "UNLESS")], "unless": ["false"]},
        {"run": ["touch-count", str(t / "count")], "until": {"every": "1s", "limit": "9s"}}, {"run": ["echo", "5.6"], "matches": r"^5\."}]}, after)
    ended = follow(t, one, start)
    assert ended.returncode == 0 and (t / "AFTER").exists() and (t / "WHEN").exists() and (t / "UNLESS").exists() and (t / "count").read_text() == "x\n" * 3, ended.stderr


def refused(t):
    """What the writer never puts into a page."""
    password = {"later": "secrets/login/password"}
    for title, one in (
            ("a secret as a word", {"title": "x", "do": [{"run": ["show", password]}]}),
            ("a secret as a word of another way", {"title": "x", "do": [{"run": ["show"], "or": ["show", password]}]}),
            ("a secret in what it must print", {"title": "x", "do": [{"run": ["show"], "prints": password}]}),
            ("a derived secret as a word", {"title": "x", "do": [{"run": ["show"], "gives": "hash", "secret": True}, {"run": ["show", {"later": "outputs/Kind/one/hash"}]}]}),
            ("a value too early", {"title": "x", "do": [{"run": ["show", {"later": "outputs/Kind/one/none"}]}]}),
            ("a private file on a machine", {"title": "x", "do": [{"machine": "box", "run": ["show", {**password, "as": "file"}]}]}),
            ("a command in the text", {"title": "x", "about": "Do this:\n```sh\nrm x\n```"}),
            ("a mark in a file", {"title": "x", "do": [{"file": {"path": "f", "content": "@@OWNER@@"}}]})):
        try:
            page(t, one)
        except runbook.Invalid:
            continue
        sys.exit(f"the writer takes {title}")


def names():
    """RUNBOOK-37: no variable is one that a tool reads, and two values never share one."""
    many = runbook.Names()
    paths = ["values/Kind/path/home", "secrets/path/password", "values/Kind/lc/all", "values/Machine/ssh/port", "values/A/x-y/z", "values/B/x/y-z", "values/C/x-y/z", "outputs/A/x-y/z", "machines/1st", "secrets/ld/preload"]
    while many.stable and [many.variable(p) for p in paths] and many.again():
        pass
    [many.variable(p) for p in paths]
    found = list(many.of.values())
    assert len(set(found)) == len(paths), found
    assert not [n for n in found if runbook.TAKEN.fullmatch(n) or not n.isidentifier()], found


with tempfile.TemporaryDirectory(prefix="bw-quoting-") as folder:
    top = pathlib.Path(folder)
    for part in ("pages", "work", "bin", "memory"):
        (top / part).mkdir()
    shutil.copy(ROOT / "scripts/functions.sh", top / "pages")
    for tool, text in TOOLS.items():
        (top / "bin" / tool).write_text(text)
        (top / "bin" / tool).chmod(0o755)
    awkward(top)
    stops(top)
    refused(top)
    names()
print("each word arrives as it is, and each fault stops the page")
