"""Words with every awkward character reach the tool as they are: here, on a machine, from a value and from a file."""
import json, os, pathlib, sys, tempfile
import shutil
ROOT = pathlib.Path(__file__).resolve().parents[2]; sys.path.insert(0, str(ROOT/"scripts")); import runbook
NASTY = ["a b", "$(touch PWNED)", "`touch PWNED`", "it's", '"q"', "a;touch PWNED", "line\nend", "*", "\\", "-n", "", "@@owner@@", "ä€", "$RUN", "~", "a&&b", "!x", "#c"]
with tempfile.TemporaryDirectory() as t:
    t = pathlib.Path(t); pages, run, tools = t/"pages", t/"run", t/"bin"
    for d in (pages, run, tools): d.mkdir()
    shutil.copy(ROOT/"scripts/env.sh", pages)
    show = '#!/usr/bin/python3 -I\nimport json, sys\nprint(json.dumps(sys.argv[1:]))\n'
    # ssh gives the words to the shell of the other side, and `sudo --` runs them.
    for name, text in {"show": show, "ssh": '#!/bin/sh\n[ "$1 $3 $4" = "-F -- box" ] || exit 9\nexec bash --posix -c "$5"\n', "sudo": '#!/bin/sh\n[ "$1" = -- ] && shift\nexec "$@"\n'}.items():
        (tools/name).write_text(text); (tools/name).chmod(0o755)
    (run/"operation").write_text(NASTY[1] + " 'x' \"y\"\n"); (run/"owner").write_text("OWNER\n")
    page = runbook.Page("Kind/one", "Quoting", {"operation", "owner"}, lambda g: f"outputs/Kind/one/{g}")
    page.part("Do", [{"text": "Here.", "run": ["show", *NASTY], "gives": "here"}, {"text": "There.", "machine": "box", "run": ["show", *NASTY], "gives": "there"},
                     {"text": "A value.", "machine": "box", "run": ["show", {"parts": ["x=", {"later": "operation"}, "$z"]}], "gives": "value"},
                     {"text": "A file.", "machine": "box", "file": {"path": str(t/"made/deep/file"), "mode": "0640", "content": {"parts": ["\n".join(NASTY) + "\n", {"later": "operation"}, "\n"]}}},
                     {"text": "Input.", "machine": "box", "run": ["cat"], "input": {"later": "operation"}, "gives": "input"}]) if "@@owner@@" not in "" else None
    (pages/"build/Kind/one").mkdir(parents=True)
    for n, x in page.files.items(): (pages/"build/Kind/one"/n).write_text(x)
    ended = runbook.follow(page.markdown(), pages, run, "Kind", "one", {"PATH": f"{tools}:/usr/bin"})
    out = run/"outputs/Kind/one"; value = (run/"operation").read_text().rstrip("\n")
    assert ended.returncode == 0, ended.stderr
    assert json.loads((out/"here").read_text()) == NASTY; assert json.loads((out/"there").read_text()) == NASTY
    assert json.loads((out/"value").read_text()) == ["x=" + value + "$z"]
    assert (t/"made/deep/file").read_text() == "\n".join(NASTY) + "\n" + value + "\n", (t/"made/deep/file").read_text()
    assert oct((t/"made/deep/file").stat().st_mode)[-3:] == "640"; assert (out/"input").read_text().rstrip("\n") == value
    assert not list(t.rglob("PWNED"))
    for bad in ({"text": "Fails.", "run": ["false"], "gives": "never"}, {"text": "Gone.", "run": ["show", {"later": "operation"}]}):
        p = runbook.Page("Kind/one", "x", {"operation"}, lambda g: f"outputs/Kind/one/{g}"); p.part("Do", [bad, {"text": "After.", "run": ["touch", str(t/"AFTER")]}])
        if "Gone" in bad["text"]: (run/"operation").unlink()
        e = runbook.follow(p.markdown(), pages, run, "Kind", "one", {"PATH": f"{tools}:/usr/bin"}); assert e.returncode == 91 and not (t/"AFTER").exists() and not (out/"never").exists(), (e.returncode, e.stderr); print("stops:", e.stderr.strip().replace(str(t), ""))
    print(page.markdown()[:1500]); print("quoting ok")
