"""Words with every awkward character reach the tool as they are: here, on a machine, from a variable and from a file. And the
shell functions of the pages stop where they must."""
import base64
import json
import os
import pathlib
import pty
import select
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

NASTY = ["a b", "$(touch PWNED)", "`touch PWNED`", "it's", '"q"', "a;touch PWNED", "line\nend", "tab\there", "\x1b[31m!x'\\", "*", "\\", "-n", "@@owner@@", "ä€", "$WORK", "~", "a&&b", "!x", "#c", "x\\", "```"]
SHOW = "#!/usr/bin/python3 -I\nimport json, sys\nprint(json.dumps(sys.argv[1:]))\n"
TOOLS = {
    "show": SHOW,
    "openssl": '#!/bin/bash\n[ "$FAIL" != openssl ] && exec /usr/bin/openssl "$@"\n',
    "bootwright": runbook.KEYRING.replace("group, verb = args.pop(0), args.pop(0)\n", """group, verb = args.pop(0), args.pop(0)
if os.environ.get("FAIL") == verb: sys.exit(print("error: the keyring does not answer", file=sys.stderr) or 3)
""", 1),
    "make-login": '#!/bin/bash\necho x >> "${0%/bin/*}/logins"; echo "password-$(wc -l < "${0%/bin/*}/logins")"\n',
    # ssh gives the words to the shell of the other side, and `sudo --` runs them.
    "ssh": '#!/bin/sh\n[ "$4" = nologin ] && exit 1\n[ "$4" = mute ] && exit 0\n[ "$1" = -F ] && [ "$3 $4" = "-- box" ] && [ -s "$2.known" ] || exit 9\nexec bash --posix -c "$5"\n',
    "sudo": '#!/bin/sh\n[ "$1" = -n ] && shift\n[ "$1" = -- ] && shift\ncommand -v "$1" > /dev/null || exit 1  # as the real one\nexec "$@"\n',
    # It makes something else of Ctrl-C.
    "sulky": "#!/bin/bash\ntrap 'exit 1' INT\necho waiting\nsleep 3 &\nwait\n",
    "cut-off": "#!/bin/sh\nexit 255\n",
    # It keeps what it got each time, and takes only the third one.
    "third": '#!/bin/bash\necho "try $(cat "$1.count" 2> /dev/null)" && cat >> "$1" && echo x >> "$1.count" && [ "$(wc -l < "$1.count")" -ge 3 ]\n',
    "touch-count": '#!/bin/bash\necho x >> "$1"\n[ "$(wc -l < "$1")" -ge 3 ]\n',
}
NAMES = [f"v{n}" for n in range(len(NASTY))]
LATER = [{"later": f"values/{name}"} for name in NAMES]
OWNER = "ctx-" + "0" * 32
SECRET = "p 'w\"\\ $(touch PWNED)\nsecond line"


def places(gives):
    return f"produced/Kind/one/{gives.replace('.', '/')}" if gives.startswith("pair.") else f"produced/Kind/one/{gives}/{gives}" if gives == "login" else f"produced/Kind/one/{gives}" if gives == "hash" else f"outputs/Kind/one/{gives}"


def whole(path):
    """How `store` names a value that Bootwright keeps."""
    pair = {f"pair.{part}": f"produced/Kind/one/pair/{part}" for part in ("user", "password")}
    return (["--of", "Kind/one"], {"login": path}) if path.endswith("/login/login") else (["--of", "Kind/one"], pair) if path in pair.values() else None


def asks(one):
    """Most questions here say `no` with 1."""
    return {"saysNo": [1], **one} if {"unless", "or"} & set(one) else one


def page(t, *instructions, title="Do"):
    instructions = [{**one, **({"do": [asks(command) for command in one["do"]]} if "do" in one else {}), **({"when": {"saysNo": [1], **one["when"]}} if "when" in one else {})} for one in instructions]
    values = {name: {"text": "A value.", "value": text} for name, text in zip(NAMES, NASTY)}
    given = {"operation", "owner", "secrets/login/password"}
    names, one = runbook.Names(), None
    while one is None or names.again():
        one = runbook.Page("Kind/one", "Quoting", given, places, {"produced/Kind/one/pair/user"}, names=names, whole=whole)
        one.part(title, instructions, values)
    start = runbook.assign(names, one.values) + f"\n{names.variable('owner')}={OWNER} PASS=op-1 {names.variable('machines/box')}=box\n"
    start += f"secret {names.variable('secrets/login/password')} cat {t}/password\nBOX_KEY=k BOX_HOST_KEY='ssh-ed25519 AAAA'\nNOLOGIN=nologin MUTE=mute\nfor one in \"$BOX\" nologin mute; do machine $one root 192.0.2.1 22 BOX_KEY BOX_HOST_KEY; done\n{runbook.load([one])}\n"
    folder = t / "pages/build/Kind/one"
    folder.mkdir(parents=True, exist_ok=True)
    for name, text in one.files.items():
        (folder / name).write_text(text)
    return one, start


def follow(t, one, start, after="", **env):
    return runbook.follow(one.markdown(), t / "pages", t / "work", {"PATH": f"{t}/bin:/usr/bin", "XDG_RUNTIME_DIR": str(t / "memory"), **env}, start, after=after)


def saved(t):
    """What the pages saved, by variable."""
    return {p.name: p.read_text() for p in (t / "work/values").iterdir()}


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
                                    {"run": ["cat", "encoded"], "gives": "encoded", "secret": False}]},
        {"title": "Once", "do": [{"run": ["openssl", "rand", "-hex", "9"], "gives": "once", "once": True}]},
        {"title": "Input", "do": [{"machine": "box", "run": ["cat"], "input": {"later": "secrets/login/password"}, "gives": "input", "secret": False}]},
        {"title": "A private file", "do": [{"run": ["cat", {"later": "secrets/login/password", "as": "file"}], "prints": SECRET},
                                           {"run": ["stat", "--format", "%a", {"later": "secrets/login/password", "as": "file"}], "prints": "600"}]})
    ended = follow(t, one, start)
    assert ended.returncode == 0, ended.stderr
    kept = saved(t)
    assert follow(t, one, start).returncode == 0 and saved(t) == kept
    assert json.loads(kept["ONE_HERE"]) == json.loads(kept["ONE_THERE"]) == [*NASTY, ""]
    assert json.loads(kept["ONE_HERE_VALUE"]) == json.loads(kept["ONE_THERE_VALUE"]) == NASTY
    assert json.loads(kept["ONE_JOINED"]) == ["x=" + NASTY[1] + "$z" + NASTY[3]]
    assert pathlib.Path(deep).read_text() == "\n".join(w for w in NASTY if "@@" not in w) + "\n" + "\n".join(NASTY) + "\n"
    assert oct(os.stat(deep).st_mode)[-3:] == "640"
    assert json.loads(kept["ONE_ENCODED"]) == {"a": SECRET, "b": base64.b64encode(SECRET.encode()).decode()}
    assert kept["ONE_INPUT"] == SECRET
    assert not list(t.rglob("PWNED")) and not list((t / "memory").iterdir()), "something ran, or a private file stayed"
    assert SECRET not in one.markdown() + "".join(one.files.values()) + start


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
            ("no other way", [{"run": ["false"], "or": ["false"], "gives": "never"}], ""),
            ("nothing printed", [{"run": ["true"], "gives": "never"}], "printed nothing"),
            ("a tool that is missing, as a question", [{"run": ["touch", str(t / "AFTER")], "unless": ["no-such-tool"]}], "no answer (127)"),
            ("a line that is cut, as a question", [{"run": ["touch", str(t / "AFTER")], "unless": ["cut-off"]}], "no answer (255)"),
            ("a signal, as a question", [{"run": ["touch", str(t / "AFTER")], "unless": ["bash", "-c", "kill -INT $$"]}], "no answer (130)"),
            ("a time limit, as a question", [{"run": ["touch", str(t / "AFTER")], "unless": ["bash", "-c", "exit 124"]}], "no answer (124)"),
            ("another failure of a tool, as a question", [{"run": ["touch", str(t / "AFTER")], "unless": ["grep", "x", "/no-such-file"]}], "no answer (2)"),
            ("a failure that is not the `no` of this tool", [{"run": ["touch", str(t / "AFTER")], "unless": ["false"], "saysNo": [3]}], "no answer (1)"),
            ("a failure that is not the `no` of this tool, with another way", [{"run": ["false"], "or": ["echo", "default"], "saysNo": [3], "gives": "never"}], "no answer (1)"),
            ("a cluster that nobody reaches", [{"run": ["touch", str(t / "AFTER")], "unless": ["false"], "saysNo": "empty"}], "no answer (1)"),
            ("an account that may not log in", [{"machine": "nologin", "run": ["touch", str(t / "AFTER")], "unless": ["test", "-e", "/"]}], "no answer of the machine: nologin"),
            ("an account that runs another command", [{"machine": "mute", "run": ["touch", str(t / "AFTER")], "unless": ["ls", "/"], "saysNo": "empty"}], "no answer of the machine: mute"),
            ("another answer, with another way", [{"run": ["echo", "4"], "prints": "5", "or": ["touch", str(t / "AFTER")]}], "no answer (126)"),
            ("another pattern, with another way", [{"run": ["echo", "4"], "matches": "5", "or": ["touch", str(t / "AFTER")]}], "no answer (126)"),
            ("a tool that the machine does not have", [{"machine": "box", "run": ["touch", str(t / "AFTER")], "unless": ["no-such-tool"]}], "no answer (127)"),
            ("a word that sets a variable", [{"run": ["OWNER=ctx-other"]}, {"run": ["touch", str(t / "AFTER")]}], "OWNER=ctx-other"),
            ("an answer to a login", [{"run": ["cat"], "input": {"later": "secrets/login/password"}, "matches": "^x"}], '"(hidden)"'),
            ("a line that is cut, with another way", [{"run": ["cut-off"], "or": ["echo", "default"], "gives": "never"}], "no answer (255)"),
            ("a line that is cut, repeated, with another way", [{"run": ["cut-off"], "until": {"every": "1s", "limit": "1s"}, "or": ["echo", "default"], "gives": "never"}], "no answer (255)")):
        one, start = page(t, {"title": "Bad", "do": bad}, after)
        ended = follow(t, one, start + "FAR=far\n", "OWNER=")
        assert ended.returncode == 91 and says in ended.stderr and "stopped at block 1" in ended.stderr and SECRET[:9] not in ended.stderr + ended.stdout, (title, ended.returncode, ended.stderr)
        assert not (t / "AFTER").exists() and "ONE_NEVER" not in saved(t), title
    one, start = page(t, {"title": "Not needed", "when": {"run": ["false"]}, "do": [{"run": ["false"]}]}, {"title": "Far", "when": {"machine": "far", "run": ["true"]}, "do": [{"run": ["touch", str(t / "AFTER")]}]})
    ended = follow(t, one, start + "FAR=far\n")
    assert ended.returncode == 91 and "stopped at block 2" in ended.stderr and not (t / "AFTER").exists(), ended.stderr
    one, start = page(t, *({"title": f"Not needed {n}", "when": {"machine": "box", **when}, "do": [{"run": ["false"]}]} for n, when in enumerate(({"run": ["false"]}, {"run": ["true"], "saysNo": "empty"}))),
                      {"title": "There", "when": {"machine": "box", "run": ["echo", "name"], "saysNo": "empty"}, "do": [{"run": ["touch", str(t / "THERE")]}]}, {"title": "Far", "when": {"machine": "nologin", "run": ["true"]}, "do": [{"run": ["touch", str(t / "AFTER")]}]})
    ended = follow(t, one, start)
    assert ended.returncode == 91 and "stopped at block 4" in ended.stderr and (t / "THERE").exists() and not (t / "AFTER").exists(), ended.stderr
    one, start = page(t, {"title": "Needed", "when": {"machine": "box", "run": ["true"]}, "do": [{"run": ["touch", str(t / "WHEN")]}]}, {"title": "Good", "do": [
        {"run": ["false"], "or": ["echo", "other"], "gives": "other"}, {"run": ["false"], "unless": ["true"]}, {"run": ["touch", str(t / "UNLESS")], "unless": ["bash", "-c", "exit 4"], "saysNo": [3, 4]},
        {"run": ["cat"], "input": {"later": "secrets/login/password"}, "matches": "^p"},
        {"run": ["touch-count", str(t / "count")], "until": {"every": "1s", "limit": "9s"}}, {"run": ["echo", "5.6"], "matches": r"^5\."}]}, after)
    ended = follow(t, one, start)
    assert ended.returncode == 0 and (t / "AFTER").exists() and (t / "WHEN").exists() and (t / "UNLESS").exists() and (t / "count").read_text() == "x\n" * 3 and SECRET[:9] not in ended.stdout, ended.stderr


def shells(t):
    """What the shell of a person does to the functions, and what they do to it."""
    good = f"cd {t}/pages; ENVIRONMENT=lab; WORK={t}/other; . ./functions.sh; OWNER={OWNER}\n"
    env = {"PATH": f"{t}/bin:/usr/bin", "HOME": str(t), "KEYRING": str(t / "keys"), "XDG_RUNTIME_DIR": str(t / "memory")}

    def shell(script, **more):
        return subprocess.run(["bash", "-c", script], capture_output=True, text=True, timeout=60, stdin=subprocess.DEVNULL, env={**env, **more})
    injected = 'x"\n  ProxyCommand touch PWNED "'
    for title, script, more in (
            ("no context name", f"cd {t}/pages; WORK={t}/other; . ./functions.sh; OWNER={OWNER}", {}),
            ("another folder", f"{good} ready > /dev/null; cd /; . ./functions.sh; OWNER={OWNER}", {}),
            ("a secret that nobody can read", good + "secret A_KEY false", {}),
            ("a secret without a value", good + "secret A_KEY true", {}),
            ("a keyring that does not answer", good + "made A_KEY sh -c 'echo locked >&2; exit 3'", {}),
            ("no id for the pass", good + "new_pass", {"FAIL": "openssl"}),
            ("no owner", good + "OWNER=", {}),
            ("another owner id", good + "OWNER=me", {}),
            ("an account that is a line for ssh", good + f"K=k; machine box {shlex.quote(injected)} 192.0.2.1 22 K H", {}),
            ("an address that is a line for ssh", good + f"K=k; machine box me {shlex.quote(injected)} 22 K H", {}),
            ("an account that ssh would change", good + "K=k; machine box we%ird 192.0.2.1 22 K H", {}),
            ("a port that is no number", good + "K=k; machine box me 192.0.2.1 '22 x' K H", {}),
            ("a host key that is more", good + "K=k; H=$'ssh-ed25519 AAAA\\n@cert-authority * ssh-ed25519 AAAA'; machine box me 192.0.2.1 22 K H", {}),
            ("another runbook in this shell", f"{good} ready > /dev/null; cd {t}/pages; ENVIRONMENT=prod; WORK={t}/prod; . ./functions.sh; OWNER={OWNER}", {}),
            ("the first line of another runbook in this shell", good + "ready > /dev/null; ENVIRONMENT=prod; ready() { :; }", {})):
        ended = shell(f"{script}\nready; page build/Kind/one && echo went-on", **more)
        assert "ready" not in ended.stdout and "went-on" not in ended.stdout and ("stop: first paste" in ended.stderr or "another runbook" in ended.stderr), (title, ended.stdout, ended.stderr)
    # A folder in memory is there also without a session, and goes at the end. What the shell had to do at its end, it still does.
    ended = shell(f"trap 'echo \"bye $PRIVATE\"' EXIT\n{good}{good}ready", XDG_RUNTIME_DIR=str(t / "gone"))
    assert ended.stdout.startswith("ready\nbye /dev/shm/runbook.") and not pathlib.Path(ended.stdout.split()[-1]).exists(), (ended.stdout, ended.stderr)
    ended = shell(f"trap 'echo swiped' EXIT\n{good}ready")
    assert ended.stdout == "ready\nswiped\n" and not list((t / "memory").iterdir()), (ended.stdout, ended.stderr)
    # A folder in memory that is gone, and one shell for each page.
    ended = shell(good + f"ready; page build/a; mv $PRIVATE {t}/gone; page build/a && echo went-on; mv {t}/gone $PRIVATE")
    assert ended.stdout == "ready\n" and "is gone" in ended.stderr, (ended.stdout, ended.stderr)
    ended = shell(good + "ready; mkdir -p $WORK/locks; flock $WORK/locks/build-a sleep 2 > /dev/null & sleep 0.3; page build/a && echo went-on; page build/b && page build/b && echo b; page build/c && flock --nonblock $WORK/locks/build-b echo free")
    assert ended.stdout == "ready\nb\nfree\n" and "another shell follows this page" in ended.stderr, (ended.stdout, ended.stderr)
    # No program gets a secret in its environment, also when the person exported this name before.
    ended = shell(f"export A_KEY=old A_HASH=old; set -a\n{good}secret A_KEY echo s3cret; load A_HASH; ready && page build/Kind/one A_KEY && take A_HASH echo d3rived && env")
    assert ended.returncode == 0 and "s3cret" not in ended.stdout and "d3rived" not in ended.stdout and "=old" not in ended.stdout, ended.stdout
    # Another shell: the first value that a page made counts, and the newest one of a secret.
    ended = shell(good + f"echo one > {t}/now; secret A_KEY cat {t}/now; load A_PATH; ready; A_PATH=mine; echo two > {t}/now; printf theirs > $WORK/values/A_PATH; keep A_PATH; page build/Kind/one A_KEY A_PATH && echo $A_KEY $A_PATH")
    assert ended.stdout == "ready\ntwo theirs\n", (ended.stdout, ended.stderr)
    # A full disk: what was saved before stays whole.
    ended = shell(good + "load A_ID; ready; A_ID=first; save A_ID; trap '' XFSZ; A_ID=second; (ulimit -f 0; save A_ID) || echo failed; cat $WORK/values/A_ID; echo; ls $WORK/values")
    assert ended.stdout == "ready\nfailed\nfirst\nA_ID\nA_PATH\n", (ended.stdout, ended.stderr)
    ended = shell(good + "ready; trap '' XFSZ; A_KEY=s3cret; (ulimit -f 0; answer 1 cat \"$(as_file A_KEY)\" || echo stopped; answer 1 cat \"--config=$(as_file A_KEY)\" || echo stopped; feed \"$(raw A_KEY)\" cat || echo stopped)")
    assert ended.stdout == "ready\nstopped\nstopped\nstopped\n", (ended.stdout, ended.stderr)


def makes(t):
    """A secret that a page makes: there is one, whatever happens between making and keeping it (RUNBOOK-14)."""
    one, start = page(t, {"title": "Make a login", "do": [{"run": ["touch-count", str(t / "asked")], "or": ["true"]}, {"run": ["make-login"], "gives": "login"}]},
                      {"title": "Use it", "do": [{"run": ["cat", {"later": "produced/Kind/one/login/login", "as": "file"}], "prints": "password-1"}]})
    start += runbook.fetch(one.names, "produced/Kind/one/login/login") + "\n"
    env, keyring, logins = {"KEYRING": str(t / "keys")}, t / "keys/Kind/one/login", t / "logins"
    ended = follow(t, one, start, FAIL="reveal", **env)
    assert ended.returncode == 90 and not logins.exists(), ended.stderr
    ended = follow(t, one, start, "FAIL=reveal; export FAIL", **env)
    assert ended.returncode == 91 and "keyring" in ended.stderr and not logins.exists(), ended.stderr
    # Storing it fails once: in the same shell, the page goes on with the same one.
    [first, _] = runbook.blocks(one.markdown())
    ended = follow(t, one, start, f"export FAIL=set\n{{\n{first}}} && echo wrong\nunset FAIL", **env)
    assert ended.returncode == 0 and "wrong" not in ended.stdout and logins.read_text() == "x\n" and keyring.read_text() == "password-1", (ended.stdout, ended.stderr)
    # Again in a new shell, and in one that was open before another shell made it.
    assert follow(t, one, start, **env).returncode == 0 and logins.read_text() == "x\n" == (t / "asked").read_text()
    keyring.rename(t / "aside")
    ended = follow(t, one, start, f"mv {t}/aside {keyring}", **env)
    assert ended.returncode == 0 and logins.read_text() == "x\n" and keyring.read_text() == "password-1", ended.stderr
    # A shell that could not store it does not go to another page, where it would lose the value or its lock.
    keyring.rename(t / "aside")
    logins.write_text("")
    ended = follow(t, one, start, f"export FAIL=set\n{{\n{first}}}; page build/other && echo wrong\nunset FAIL", **env)
    assert ended.returncode == 0 and "wrong" not in ended.stdout and "only this shell has ONE_LOGIN. End the page build-Kind-one first" in ended.stderr and logins.read_text() == "x\n" and keyring.read_text() == "password-1", ended.stderr
    # `set -o noclobber` of the person changes nothing: no file is kept from an earlier read.
    keyring.unlink()
    logins.write_text("")
    ended = follow(t, one, "set -o noclobber\n. ./functions.sh\n" + start, f"{{\n{first}}}\n{{\n{first}}}\npage build/other", **env)
    assert ended.returncode == 0 and logins.read_text() == "x\n" and keyring.read_text() == "password-1", ended.stderr
    # What somebody takes away from the keyring is made again, and the old one does not come back.
    ended = follow(t, one, start, f"rm {keyring}", **env)
    assert ended.returncode == 91 and logins.read_text() == "x\n" * 2 and keyring.read_text() == "password-2", (ended.stdout, ended.stderr)
    # A shell that was open before another one made the pair: it uses both parts of the new one.
    use = {"run": ["show", {"later": "produced/Kind/one/pair/user"}], "input": {"later": "produced/Kind/one/pair/password"}, "gives": "used", "secret": False}
    one, start = page(t, {"title": "Make a pair", "do": [{"run": ["openssl", "rand", "-hex", "4"], "gives": "pair.user", "once": True}, {"run": ["make-login"], "gives": "pair.password"}, use]})
    several = {"Kind/one/pair"}
    start = "\n".join([line for line in start.split("\n") if not line.startswith("load ")] + [runbook.fetch(one.names, f"produced/Kind/one/pair/{part}", several=several) for part in ("user", "password")] + [runbook.load([one])]) + "\n"
    ended = follow(t, one, start, **env)
    first = json.loads(saved(t)["ONE_USED"])
    assert ended.returncode == 0 and first == [(t / "keys/Kind/one/pair.user").read_text()] and logins.read_text() == "x\n" * 3, ended.stderr
    ended = follow(t, one, start, f"printf other > {t}/keys/Kind/one/pair.user; printf new > {t}/keys/Kind/one/pair.password", **env)
    assert ended.returncode == 0 and json.loads(saved(t)["ONE_USED"]) == ["other"] and logins.read_text() == "x\n" * 3, ended.stderr


def interactive(t):
    """The shell of a person: with the aliases of root, and with Ctrl-C."""
    pid, terminal = pty.fork()
    if not pid:
        os.environ.update({"PATH": f"{t}/bin:/usr/bin", "XDG_RUNTIME_DIR": str(t / "memory"), "TERM": "dumb", "HISTFILE": ""})
        os.execv("/usr/bin/bash", ["bash", "--noprofile", "--norc", "-i"])
    said, end = "", time.monotonic() + 30

    def until(sign, times):
        nonlocal said
        while said.count(sign) < times:
            assert time.monotonic() < end and select.select([terminal], [], [], 12)[0], f"the terminal waits: {said[-600:]}"
            said += os.read(terminal, 65536).decode(errors="replace")

    def paste(text, times):
        os.write(terminal, text.encode())
        until("<next>", times)
    paste("bind 'set enable-bracketed-paste off'; PS1='<ne''xt>'; PS2=; alias mv='mv -i' rm='rm -i' cp='cp -i'\n", 1)
    paste(f"{{\ncd {t}/pages; ENVIRONMENT=lab; WORK={t}/terminal\n. ./functions.sh\nOWNER={OWNER}\nload A_ID\nready\n}}\n", 2)
    paste("A_ID=one; save A_ID; A_ID=two; save A_ID; cat $WORK/values/A_ID; page build/a && echo ' went on'\n", 5 - 2)
    assert "two went on" in said.replace("\r\n", ""), said
    for count, block in enumerate(("{ answer 1 sulky && echo acted-$ANSWER; }\n", "{ take A_ID sulky || { said_no 1 && echo acted-default; }; }\n", "{ prints x sulky || { said_no 1 && echo acted-default; }; }\n"), 1):
        # What is in `$( )` or goes to /dev/null shows nothing, so this waits until the tool runs.
        os.write(terminal, block.encode())
        while subprocess.run(["pgrep", "--full", f"{t}/bin/sulky"], stdout=subprocess.DEVNULL, check=False).returncode:
            time.sleep(0.05)
        time.sleep(0.2)
        os.write(terminal, b"\x03")
        until("<next>", 3 + count)
    assert not [n for n in ("no", "yes", "default") if f"acted-{n}\r" in said], said
    os.write(terminal, b"exit\n")
    os.waitpid(pid, 0)


def repeats(t):
    """Each try gets the whole input, and only the answer of the last one counts."""
    one, start = page(t, {"title": "Try", "do": [
        {"run": ["third", str(t / "a")], "input": {"later": "secrets/login/password"}, "until": {"every": "1s", "limit": "9s"}, "gives": "a", "secret": False},
        {"run": ["third", str(t / "b")], "input": {"parts": [LATER[0], "\n"]}, "until": {"every": "1s", "limit": "9s"}, "gives": "b"},
        {"run": ["third", str(t / "c")], "input": "x\n", "until": {"every": "1s", "limit": "9s"}, "matches": "^try", "gives": "c"}]})
    ended = follow(t, one, start)
    assert ended.returncode == 0, ended.stderr
    assert (t / "a").read_text() == (SECRET + "\n") * 3 and (t / "b").read_text() == (NASTY[0] + "\n") * 3 and (t / "c").read_text() == "x\n" * 3
    assert saved(t)["ONE_A"] == saved(t)["ONE_B"] == saved(t)["ONE_C"] == "try x\nx", saved(t)


def refused(t):
    """What the writer never puts into a page."""
    password = {"later": "secrets/login/password"}
    hash_ = {"later": "produced/Kind/one/hash"}
    manifest = {"parts": ["apiVersion: v1\nkind: Secret\nstringData:\n  a: ", {**password, "encode": "json"}, "\n"]}
    for title, do, why in (
            ("a secret as a word", [{"run": ["show", password]}], "no word of a command"),
            ("a secret as a word of another way", [{"run": ["show"], "or": ["show", password]}], "no word of a command"),
            ("a secret in what it must print", [{"run": ["show"], "prints": password}], "no word of a command"),
            ("a derived secret as a word", [{"run": ["show"], "gives": "hash", "secret": True}, {"run": ["show", hash_]}], "no word of a command"),
            ("a secret that `once` would save", [{"run": ["show"], "gives": "hash", "once": True, "secret": True}], "`once` saves the value"),
            ("a kept secret that `once` would save", [{"run": ["show"], "gives": "login", "once": True}], "`once` saves the value"),
            ("an output that is a secret", [{"run": ["show"], "gives": "id", "secret": True}], "an output is no secret"),
            ("an answer that may be a secret", [{"run": ["cat"], "input": password, "gives": "id"}], "nothing says whether"),
            ("an answer of a file with a secret", [{"file": {"path": "conf/login", "content": {"parts": ["p=", password]}}}, {"run": ["cat", "conf/login"], "gives": "id"}], "nothing says whether"),
            ("an answer of a copy of it", [{"file": {"path": "conf/login", "content": password}}, {"run": ["cp", "conf/login", "other"]}, {"run": ["cat", "other"], "gives": "id"}], "nothing says whether"),
            
            ("another way without an exit code", [{"run": ["show"], "or": ["show"], "saysNo": "empty"}], "goes by the exit code"),
            ("a public part that may be another one", [{"run": ["show"], "gives": "pair.user"}], "nothing says whether a second pass keeps"),
            ("a `Secret` manifest", [{"file": {"path": "f", "content": manifest}}], "a `Secret` manifest"),
            ("a list with a `Secret` manifest", [{"file": {"path": "f", "content": '{"kind": "List", "items": [{"kind": "Secret"}]}'}}], "a `Secret` manifest"),
            ("what is no program", [{"run": ["cd", "/"]}], "this is no program"),
            ("a value too early", [{"run": ["show", {"later": "outputs/Kind/one/none"}]}], "RUNBOOK-11"),
            ("a private file on a machine", [{"machine": "box", "run": ["show", {**password, "as": "file"}]}], "not on the machine"),
            ("a mark in a file", [{"file": {"path": "f", "content": "@@OWNER@@"}}], "looks like the mark"),
            ("a command in the text", None, "a command stands in the text")):
        try:
            page(t, {"title": "x", "do": do} if do else {"title": "x", "about": "Do this:\n```sh\nrm x\n```"})
        except runbook.Invalid as error:
            assert why in str(error), (title, error)
            continue
        sys.exit(f"the writer takes {title}")
    try:
        runbook.Page.no({"unless": ["show"]})
        sys.exit("the writer takes a question that does not say its `no`")
    except runbook.Invalid:
        pass
    one, _ = page(t, {"title": "x", "do": [{"run": ["file", "x"]}, {"run": ["time", "x"]}, {"machine": "box", "run": ["cd", "x"]}, {"file": {"path": "f", "content": "kind: ExternalSecret\nspec:\n  kind: Secret\n"}}]})
    assert "\ncommand time x &&" in one.markdown() and "\nfile x &&" in one.markdown()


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


def alone(case):
    """One case in a folder of its own."""
    with tempfile.TemporaryDirectory(prefix="bw-quoting-") as folder:
        top = pathlib.Path(folder)
        for part in ("pages", "work", "bin", "memory"):
            (top / part).mkdir()
        shutil.copy(ROOT / "scripts/functions.sh", top / "pages")
        for tool, text in TOOLS.items():
            (top / "bin" / tool).write_text(text)
            (top / "bin" / tool).chmod(0o755)
        (top / "password").write_text(SECRET + "\n")
        case(top)


names()
alone(interactive)  # it forks, so before the threads
with ThreadPoolExecutor() as pool:
    list(pool.map(alone, (awkward, stops, shells, makes, repeats, refused)))
print("each word arrives as it is, and each fault stops the page")
