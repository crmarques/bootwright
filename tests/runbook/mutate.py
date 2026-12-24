"""Plant one fault at a time in a copy, and see that the runbook cases find it."""
import pathlib
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor

ROOT = pathlib.Path(__file__).resolve().parents[2]
NET, WRITER, SHELL = "tests/fake/Network/bin/linux-amd64/Network", "scripts/runbook.py", "scripts/functions.sh"
BOOK = "apis/examples/existing-host/input-files/runbook"
PERSON = ["scripts/check-protocol.py", "--case", "person", "--case", "instruction"]
QUOTING, FOLLOW = ["tests/runbook/quoting.py"], ["tests/runbook/follow-example.py"]
# what is wrong, file, old text (more than one: a tuple), new text, the test that must find it
FAULTS = [
    ("the owner mark is missing", NET, """'", "owner": "', {"later": "owner"}""", """'", "owner": "', "nobody\"""", PERSON),
    ("a volume is forgotten", NET, '"value": json.dumps(volumes)', '"value": json.dumps(volumes[:1])', PERSON),
    ("the check always passes", NET, 'whole_ = ".sizeGiB == $size', 'whole_ = "true or .sizeGiB == $size', PERSON),
    ("the removal does not say what is lost", NET, '"class": "data-loss"', '"class": "change"', PERSON),
    ("the writer changes the product", NET, '    given, kept, login = request["inputs"]', '    product("DELETE"); given, kept, login = request["inputs"]', PERSON),
    ("a page changes the thing of another owner", NET, "act_ = [whose, choose, put] if", "act_ = [choose, put] if", PERSON),
    ("a page removes the thing of another owner", NET, "undo_ = [whose, {", "undo_ = [{", PERSON),
    ("the check takes the thing of another owner", NET, """,
                        {"run": ["jq", "--raw-output", ".owner", "seen.json"], "prints": {"later": "owner"}}]},""", "]},", PERSON),
    ("a kept secret is made anew", WRITER, 'return [f"if absent {name}; then', 'return [f"if true; then', QUOTING),
    ("a produced secret is not stored", WRITER, "if whole else []", "if False else []", PERSON),
    ("a missing value is not noticed", WRITER, "if path not in self.given | made:", "if False:", PERSON),
    ("a secret may be a word", WRITER, "elif path.startswith(SECRET) and path not in self.public:", "elif False:", PERSON),
    ("a value of the input stands in an instruction", NET, '{"run": ["printf", "%s", at], "gives": "endpoint", "secret": False}', '{"run": ["printf", "%s", f"{config[\'url\']}/stores/{name}#{config[\'sizeGiB\']}"], "gives": "endpoint"}', PERSON),
    ("a command does not stop without its values", WRITER, "[self.begin(self.names.variable(p) for p in used), *block, OK]", "[self.begin([]), *block, OK]", QUOTING),
    ("a value may be a command", WRITER, "            return '\"' + \"\".join(one for _, one in out) + '\"'", "            return \"\".join(one for _, one in out)", QUOTING),
    ("a private file stays", SHELL, """trap "wipe_private_files${former[2]:+; ${former[2]}}" EXIT""", "true", QUOTING),
    ("the trap of the person is lost", SHELL, """trap "wipe_private_files${former[2]:+; ${former[2]}}" EXIT""", "trap wipe_private_files EXIT", QUOTING),
    ("another answer passes", SHELL, """  [ "$said" = "$1" ] ||""", "  true ||", QUOTING),
    ("a word for a machine is not quoted", SHELL, """words+=" '${word//\\'/\\'\\\\\\'\\'}'\"""", """words+=" $word\"""", QUOTING),
    ("no answer counts as `no`", SHELL, 'is_no() { [[ ",$2," == *",$1,"* ]] ||', "is_no() { true ||", QUOTING),
    ("a cluster that nobody reaches counts as `no`", SHELL, 'said=$(try "$@") || { is_no "$?" none; return; }', 'said=$(try "$@") || said=""', QUOTING),
    ("an account without a login counts as `no`", SHELL, 'if [ "$1" = on ] &&', "if false &&", QUOTING),
    ("another answer counts as `no`", SHELL, ("""it printed "%s"\\n' "$1" "${HIDDEN-$said}" >&2; return 126""",), ("""it printed "%s"\\n' "$1" "${HIDDEN-$said}" >&2; return 1""",), QUOTING),
    ("a value that is only in this shell is left behind", SHELL, '[ -z "${!name-}" ] || [ -n "${KEPT[$name]-}" ] ||', "true ||", QUOTING),
    ("a file is not written a second time", SHELL, "set +o noclobber", "true", QUOTING),
    ("nobody asks what means `no`", WRITER, 'if "saysNo" not in one:', "if False:", QUOTING),
    ("nobody asks about a copy of a file with a secret", WRITER, "(self.reads(one) or self.private and \"once\" not in one)", "self.reads(one)", QUOTING),
    ("a lost connection counts as `no`", f"{BOOK}/functions.sh", '",$2," == *",$1,"*', '",$2,255," == *",$1,"*', FOLLOW),
    ("Ctrl-C counts as `no`", SHELL, 'said=$(try "$@" 2>&1 > /dev/null) || status=$?', 'said="" && { try "$@" > /dev/null 2>&1 || status=$?; }', QUOTING),
    ("a program that the machine does not have counts as `no`", SHELL, """exec $root sh -c '\\''exec "$@"'\\'' sh'"$words\"""", """exec $root'"$words\"""", QUOTING),
    ("the page stops at the comment of `ssh-keyscan`", f"{BOOK}/functions.sh", "/^#/d; ", "", FOLLOW),
    ("an alias of the person takes the lines that come next", SHELL, ("shopt -u expand_aliases", "mv -f -T"), (":", "mv -T"), QUOTING),
    ("a secret that somebody took away comes back", SHELL, '[ -z "${KEPT[$1]-}" ] || unset', "true || unset", QUOTING),
    ("two shells follow one page", SHELL, 'flock --nonblock "$LOCK" ||', "true ||", QUOTING),
    ("a page keeps its lock for ever", SHELL, '[ -z "${LOCKED-}" ] || exec {LOCK}>&-', "true", QUOTING),
    ("one part of a pair is an old one", WRITER, '"fresh" if whole else "need"', '"need"', QUOTING),
    ("the trap of the person looks like ours", SHELL, "!= *wipe_private_files* ]]", "!= *wipe* ]]", QUOTING),
    ("a page works with the first line of another runbook", SHELL, '[ "$RUNBOOK" = "$ENVIRONMENT $WORK $PAGES" ] ||', "true ||", QUOTING),
    ("a page works without its folder in memory", SHELL, '[ -w "$PRIVATE" ] || { echo', "true || { echo", QUOTING),
    ("a page shows the answer to a login", WRITER, "hide = bool(judge) and", "hide = False and", QUOTING),
    ("nobody asks about a file with a secret", WRITER, 'self.private.add(last.strip("/"))', "pass", QUOTING),
    ("nobody asks whether a public part stays", WRITER, 'if not secret and self.whole(path) and "once" not in one:', "if False:", QUOTING),
    ("a word sets a variable", WRITER, ' or "=" in first else', " else", QUOTING),
    ("only the first try gets the input", SHELL, '  "${@:2}" < "$1"', '  "${@:2}" < <([ -e "$PRIVATE/once" ] || cat "$1"; touch "$PRIVATE/once")', QUOTING),
    ("the answers of all tries count", SHELL, '    [ "$status" -ne 0 ] || break\n', '    [ "$status" -ne 0 ] || break\n    printf "%s" "$said"\n', QUOTING),
    ("an old secret goes to the product", SHELL, """      read_again "$name" || status=$?
    fi
    if""", """    fi
    if""", QUOTING),
    ("a private file inside a word is not whole", SHELL, "[[ $* != */dev/null/unwritten* ]]", '[[ " $* " != *" /dev/null/unwritten"* ]]', QUOTING),
    ("a secret of an older pass counts", SHELL, '  read_again "$1" || status=$?\n  [ "$status" -ne 2 ] || unset', '  [ -n "${!1-}" ] || status=1\n  [ "$status" -ne 2 ] || unset', QUOTING),
    ("a keyring without an answer counts as empty", SHELL, '    cat -- "$PRIVATE/error" >&2\n    return 2', '    return 1', QUOTING),
    ("a login that could not be stored is made again", WRITER, """[ -n "${{{name}-}}" ] ||""", """false ||""", QUOTING),
    ("the later value of a shell counts", SHELL, 'ln -T -- ', 'mv -T -- ', QUOTING),
    ("a value is written in place", SHELL, '  need "$1" && printf %s "${!1}" > "$WORK/values/.$1.$BASHPID" && mv -f -T -- "$WORK/values/.$1.$BASHPID" "$WORK/values/$1"', '  need "$1" && printf %s "${!1}" > "$WORK/values/$1"', QUOTING),
    ("a private file that is not whole is used", SHELL, "  [[ $* != */dev/null/unwritten* ]] || return 126\n", "", QUOTING),
    ("everything is exported", SHELL, "  set +a  #", "  #", QUOTING),
    ("a failed line does not count", SHELL, "fail() {\n  FAILED=yes", "fail() {\n  true", QUOTING),
    ("a page works without the variables", SHELL, '  [ "${READY-}" = yes ] || {', '  true || {', QUOTING),
    ("two runbooks share a shell", SHELL, '[ "$RUNBOOK" != "$ENVIRONMENT $WORK $pages" ]', 'false', QUOTING),
    ("an account is a line for ssh", SHELL, '[[ $user =~ ^[A-Za-z0-9_][A-Za-z0-9._@+-]*$ ]]', 'true', QUOTING),
    ("an address is a line for ssh", SHELL, '[[ $address =~ ^[A-Za-z0-9:][A-Za-z0-9.:-]*$ && $port', '[[ $port', QUOTING),
    ("a host key is more than one", SHELL, '[[ $line =~ ^[a-z0-9@.-]+\\ [A-Za-z0-9+/=]+$ ]]', 'true', QUOTING),
    ("a secret is saved on the disk", WRITER, 'if one.get("once") and (secret or one.get("secret")):', "if False:", QUOTING),
    ("nobody asks whether an answer is a secret", WRITER, 'if not secret and "secret" not in one and', "if False and", QUOTING),
    ("a `Secret` manifest lies beside a page", WRITER, 'if manifest(MARK.sub("x", body)):', "if False:", QUOTING),
    ("a function of the page hides a program", WRITER, '["command"] if first in OWN or "=" in first else []', '["command"] if "=" in first else []', QUOTING),
    ("ssh takes the lines that come next", f"{BOOK}/functions.sh", "[ -t 0 ] && quiet=(-n)", "[ -t 0 ] && quiet=()", FOLLOW),
    ("a prompt takes the lines that come next", f"{BOOK}/README.md", ("```sh\n{\n# This runbook", "\nready\n}\n"), ("```sh\n# This runbook", "\nready\n"), FOLLOW),
    ("a missing file of a service", f"{BOOK}/build/LoadBalancer/front.md", 'on "$BASTION_01" systemctl daemon-reload &&\n', "", FOLLOW),
    ("the page does not look whose the service is", f"{BOOK}/build/LoadBalancer/front.md", ('  prints "$OWNER" on "$BASTION_01" head', '  prints "io.bootwright.owner=$OWNER" on'), ('  true prints "$OWNER" on "$BASTION_01" head', '  true prints "io.bootwright.owner=$OWNER" on'), FOLLOW),
]
ONLY = set(sys.argv[1:])


def pairs(old, new):
    return zip(*(part if isinstance(part, tuple) else (part,) for part in (old, new)))


def plant(fault):
    name, file, old, new, test = fault
    with tempfile.TemporaryDirectory(prefix="bw-mutate-") as folder:
        copy = pathlib.Path(folder)
        for part in ("scripts", "tests", "apis"):
            shutil.copytree(ROOT / part, copy / part, ignore=shutil.ignore_patterns("__pycache__"))
        place = copy / file
        text = place.read_text()
        for one, other in pairs(old, new):
            text = text.replace(one, other)
        place.write_text(text)
        ran = subprocess.run([sys.executable, "-I", "-B", copy / test[0], *test[1:]], capture_output=True, text=True, timeout=180)
        lines = [line for line in ran.stdout.splitlines() if line.startswith("WRONG")] if test is PERSON else ran.stderr.strip().splitlines()[-1:] if ran.returncode else []
        return f"{'found    ' if lines else 'NOT FOUND'} {name}: {lines[0][:230] if lines else ran.stdout[-200:] + ran.stderr[-300:]}"


lost = [name for name, file, old, new, _ in FAULTS if any((ROOT / file).read_text().count(one) != 1 for one, _ in pairs(old, new))]
if lost:
    sys.exit(f"the text to change is not there, or not once: {lost}")
with ThreadPoolExecutor(14) as pool:
    results = list(pool.map(plant, [fault for fault in FAULTS if not ONLY or fault[0] in ONLY]))
print("\n".join(results))
sys.exit(any(line.startswith("NOT FOUND") for line in results))
