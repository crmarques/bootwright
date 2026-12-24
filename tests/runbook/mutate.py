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
    ("a produced secret is not stored", WRITER, "if set(parts.values()) <= self.given else []", "if False else []", PERSON),
    ("a missing value is not noticed", WRITER, "if path not in self.given | made:", "if False:", PERSON),
    ("a secret may be a word", WRITER, "elif path.startswith(SECRET) and path not in self.public:", "elif False:", PERSON),
    ("a value of the input stands in an instruction", NET, '{"run": ["printf", "%s", at], "gives": "endpoint"}', '{"run": ["printf", "%s", f"{config[\'url\']}/stores/{name}#{config[\'sizeGiB\']}"], "gives": "endpoint"}', PERSON),
    ("a command does not stop without its values", WRITER, "[self.begin(self.names.variable(p) for p in used), *block, OK]", "[self.begin([]), *block, OK]", QUOTING),
    ("a value may be a command", WRITER, "            return '\"' + \"\".join(one for _, one in out) + '\"'", "            return \"\".join(one for _, one in out)", QUOTING),
    ("a private file stays", SHELL, """trap "wipe${former[2]:+; ${former[2]}}" EXIT""", "true", QUOTING),
    ("the trap of the person is lost", SHELL, """trap "wipe${former[2]:+; ${former[2]}}" EXIT""", "trap wipe EXIT", QUOTING),
    ("another answer passes", SHELL, """  [ "$said" = "$1" ] ||""", "  true ||", QUOTING),
    ("a word for a machine is not quoted", SHELL, """words+=" '${word//\\'/\\'\\\\\\'\\'}'\"""", """words+=" $word\"""", QUOTING),
    ("no answer counts as `no`", SHELL, "settled() { (($1 < 126", "settled() { ((1 || $1 < 126", QUOTING),
    ("a lost connection counts as `no`", f"{BOOK}/functions.sh", "$1 < 255)))", "$1 < 256)))", FOLLOW),
    ("only the first try gets the input", SHELL, '  "${@:2}" < "$1"', '  "${@:2}" < <([ -e "$PRIVATE/once" ] || cat "$1"; touch "$PRIVATE/once")', QUOTING),
    ("the answers of all tries count", SHELL, '    [ "$status" -ne 0 ] || break\n', '    [ "$status" -ne 0 ] || break\n    printf "%s" "$said"\n', QUOTING),
    ("an old secret goes to the product", SHELL, """      read_again "$name" || status=$?
    fi
    if""", """    fi
    if""", QUOTING),
    ("a secret of an older pass counts", SHELL, '  read_again "$1" || status=$?\n  [ "$status" -ne 2 ] || unset', '  [ -n "${!1-}" ] || status=1\n  [ "$status" -ne 2 ] || unset', QUOTING),
    ("a keyring without an answer counts as empty", SHELL, '    cat -- "$PRIVATE/error" >&2\n    return 2', '    return 1', QUOTING),
    ("a login that could not be stored is made again", WRITER, """[ -n "${{{name}-}}" ] ||""", """false ||""", QUOTING),
    ("the later value of a shell counts", SHELL, 'ln -T -- ', 'mv -T -- ', QUOTING),
    ("a value is written in place", SHELL, '  need "$1" && printf %s "${!1}" > "$WORK/values/.$1.$BASHPID" && mv -T -- "$WORK/values/.$1.$BASHPID" "$WORK/values/$1"', '  need "$1" && printf %s "${!1}" > "$WORK/values/$1"', QUOTING),
    ("a private file that is not whole is used", SHELL, '  [[ " $* " != *" /dev/null/unwritten"* ]] || return 126\n', "", QUOTING),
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
    ("a function of the page hides a program", WRITER, '["command"] if isinstance(first, str) and first in OWN else []', "[]", QUOTING),
    ("ssh takes the lines that come next", f"{BOOK}/functions.sh", "[ -t 0 ] && quiet=(-n)", "[ -t 0 ] && quiet=()", FOLLOW),
    ("a prompt takes the lines that come next", f"{BOOK}/README.md", ("```sh\n{\n# This runbook", "\nready\n}\n"), ("```sh\n# This runbook", "\nready\n"), FOLLOW),
    ("a missing file of a service", f"{BOOK}/build/LoadBalancer/front.md", 'on "$BASTION_01" systemctl daemon-reload &&\n', "", FOLLOW),
    ("the page does not look whose the service is", f"{BOOK}/build/LoadBalancer/front.md", ('  prints "$OWNER" on "$BASTION_01" head', '  prints "io.bootwright.owner=$OWNER" on'), ('  true prints "$OWNER" on "$BASTION_01" head', '  true prints "io.bootwright.owner=$OWNER" on'), FOLLOW),
]
ONLY = set(sys.argv[1:])


def plant(fault):
    name, file, old, new, test = fault
    with tempfile.TemporaryDirectory(prefix="bw-mutate-") as folder:
        copy = pathlib.Path(folder)
        for part in ("scripts", "tests", "apis"):
            shutil.copytree(ROOT / part, copy / part, ignore=shutil.ignore_patterns("__pycache__"))
        place = copy / file
        text = place.read_text()
        for one, other in zip(*(part if isinstance(part, tuple) else (part,) for part in (old, new))):
            assert text.count(one) == 1, (name, text.count(one))
            text = text.replace(one, other)
        place.write_text(text)
        ran = subprocess.run([sys.executable, "-I", "-B", copy / test[0], *test[1:]], capture_output=True, text=True, timeout=180)
        lines = [line for line in ran.stdout.splitlines() if line.startswith("WRONG")] if test is PERSON else ran.stderr.strip().splitlines()[-1:] if ran.returncode else []
        return f"{'found    ' if lines else 'NOT FOUND'} {name}: {lines[0][:230] if lines else ran.stdout[-200:] + ran.stderr[-300:]}"


with ThreadPoolExecutor(8) as pool:
    results = list(pool.map(plant, [fault for fault in FAULTS if not ONLY or fault[0] in ONLY]))
print("\n".join(results))
sys.exit(any(line.startswith("NOT FOUND") for line in results))
