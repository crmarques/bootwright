"""Plant one fault at a time in a copy, and see that the runbook cases find it."""
import pathlib, shutil, subprocess, sys, tempfile
from concurrent.futures import ThreadPoolExecutor
ROOT = pathlib.Path(__file__).resolve().parents[2]; NET = "tests/fake/Network/bin/linux-amd64/Network"
FAULTS = [
 ("the owner mark is missing", NET, """'", "owner": "', {"later": "owner"}""", """'", "owner": "', "nobody\""""),
 ("a volume is forgotten", NET, 'known = {"sizeGiB": config["sizeGiB"], "volumes": volumes}', 'known = {"sizeGiB": config["sizeGiB"], "volumes": volumes[:1]}'),
 ("the check always passes", NET, 'whole_ = f".sizeGiB == {config[\'sizeGiB\']}', 'whole_ = f"true or .sizeGiB == {config[\'sizeGiB\']}'),
 ("a kept secret is made anew", "scripts/runbook.py", "stays = path if path.startswith(SECRET) else None", "stays = None"),
 ("a missing value is not noticed", "scripts/runbook.py", """if path not in self.given:""", """if False:"""),
 ("a secret may be a word", "scripts/runbook.py", """and one["later"] not in public:""", """and False:"""),
 ("the removal does not say what is lost", NET, '"class": "data-loss"', '"class": "change"'),
 ("the writer changes the product", NET, '    given, kept = request["inputs"]', '    product("DELETE"); given, kept = request["inputs"]'),
]
ONLY = set(sys.argv[1:])
def one(fault):
    name, file, old, new = fault
    with tempfile.TemporaryDirectory(prefix="bw-mutate-") as t:
        h = pathlib.Path(t)
        for part in ("scripts", "tests/fake", "apis"): shutil.copytree(ROOT/part, h/part, ignore=shutil.ignore_patterns("__pycache__"))
        p = h/file; text = p.read_text(); assert text.count(old) == 1, (name, text.count(old)); p.write_text(text.replace(old, new))
        r = subprocess.run([sys.executable, "-I", "-B", h/"scripts/check-protocol.py", "--case", "person", "--case", "instruction"], capture_output=True, text=True, timeout=120)
        wrong = [l for l in r.stdout.splitlines() if l.startswith("WRONG") and ("person" in l or "instruction" in l)]
        return f"{'found    ' if wrong else 'NOT FOUND'} {name}: {wrong[0][15:230] if wrong else r.stdout[-200:] + r.stderr[-300:]}"
with ThreadPoolExecutor(4) as pool: lines = list(pool.map(one, [f for f in FAULTS if not ONLY or f[0] in ONLY]))
print("\n".join(lines)); sys.exit(any(line.startswith("NOT FOUND") for line in lines))
