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
    ("a kept secret is made anew", WRITER, 'return f"if absent {name}; then', 'return f"if true; then', PERSON),
    ("a produced secret is not stored", WRITER, "        last = all(p in self.given for p in parts.values())", "        last = False", PERSON),
    ("a missing value is not noticed", WRITER, "if path not in self.given | made:", "if False:", PERSON),
    ("a secret may be a word", WRITER, "elif path.startswith(SECRET) and path not in self.public:", "elif False:", PERSON),
    ("a value of the input stands in an instruction", NET, '{"run": ["printf", "%s", at], "gives": "endpoint"}', '{"run": ["printf", "%s", f"{config[\'url\']}/stores/{name}#{config[\'sizeGiB\']}"], "gives": "endpoint"}', PERSON),
    ("a command does not stop without its values", WRITER, "[need, *block, OK] if used else", "[*block, OK] if used else", QUOTING),
    ("a value may be a command", WRITER, "            return '\"' + \"\".join(one for _, one in out) + '\"'", "            return \"\".join(one for _, one in out)", QUOTING),
    ("a private file stays", SHELL, """trap 'rm -rf -- "$PRIVATE"' EXIT""", "true", QUOTING),
    ("another answer passes", SHELL, """  [ "$said" = "$1" ] ||""", "  true ||", QUOTING),
    ("a word for a machine is not quoted", SHELL, """words+=" '${word//\\'/\\'\\\\\\'\\'}'\"""", """words+=" $word\"""", QUOTING),
    ("a machine that nobody reaches counts as `no`", SHELL, '[ "$status" -ne 255 ] ||', "true ||", QUOTING),
    ("ssh takes the lines that come next", f"{BOOK}/functions.sh", "[ -t 0 ] && quiet=(-n)", "[ -t 0 ] && quiet=()", FOLLOW),
    ("a prompt takes the lines that come next", f"{BOOK}/README.md", ("```sh\n{\n# This runbook", "echo ready\n}\n"), ("```sh\n# This runbook", "echo ready\n"), FOLLOW),
    ("a missing file of a service", f"{BOOK}/build/LoadBalancer/front.md", 'need BASTION_01 &&\non "$BASTION_01" systemctl daemon-reload &&', "need BASTION_01 &&", FOLLOW),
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


with ThreadPoolExecutor(4) as pool:
    results = list(pool.map(plant, [fault for fault in FAULTS if not ONLY or fault[0] in ONLY]))
print("\n".join(results))
sys.exit(any(line.startswith("NOT FOUND") for line in results))
