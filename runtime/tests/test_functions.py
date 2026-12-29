"""Proves: RUNBOOK-3, RUNBOOK-14, RUNBOOK-29, RUNBOOK-41, SAFETY-1, SAFETY-3, ADDONS-26, ADDONS-28, ADDONS-29, ADDONS-30, ADDONS-31, ADDONS-32, ADDONS-33, ADDONS-36,
GIT-91, GIT-93, GIT-94, GIT-96 (the part of the shell functions of a runbook).

The functions run in a real bash, with the real `ssh`, `sshd`, `git`, `helm` and `kubectl`. The API of the cluster and `bootwright` are fakes.
"""

import base64
import getpass
import json
import os
import pathlib
import re
import select
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
from fake_cluster import Cluster
from support import Proxy, Server, certificate

from bootwright.testing import FUNCTIONS, PROGRAMS

LABELS = HERE.parents[1] / "internal/call/testdata/owner-labels.json"
OK = "\nok\n"
# What a shell starts behind `&` ignores Ctrl+C, and so would the blocks of these tests.
BASH = ["env", "--default-signal=INT,QUIT", "bash", "--norc", "--noprofile"]
# A program that notes each call. One of them says that it runs, and waits for the key. `end` is its code then, or it dies.
# It sleeps in small steps, because bash runs a trap only when the program that it started has ended.
STEP = """#!/bin/bash
echo "$*" >> "$STEPS/calls"
echo x
read -r number end < "$STEPS/at"
[ "$(wc -l < "$STEPS/calls")" -eq "$number" ] || exit 0
[ "$end" = dies ] || trap 'exit "$end"' INT QUIT
: > "$STEPS/runs"
[ "$end" != dies ] || exec sleep 600
while :; do sleep 0.1; done
"""
# Each place where a block can run a program.
PLACES = """
finally touch "$STEPS/tidy"
step plain
a=$(step value)
[ "$(step test)" = y ] || true
step pipe | cat
: | step 'end of a pipe'
if step condition; then :; fi
step or || true
(step brackets)
for i in 1 2; do step "loop $i"; done
while read -r i; do step 'loop that reads'; done <<< a
retry 600 step try
f() { step "one of $1"; step "two of $1"; }
retry 600 f 'a try'
a=$(retry 600 step 'value of a try')
once TOKEN f 'a secret'
step last
"""


class Person(unittest.TestCase):
    """Pastes blocks into a bash. The first line of a block holds the names for `begin`."""

    def setUp(self):
        folder = tempfile.TemporaryDirectory(prefix="bootwright-functions-")
        self.addCleanup(folder.cleanup)
        self.folder = pathlib.Path(folder.name)
        for name in ("bin", "values", "run", "state", "book", "steps"):
            (self.folder / name).mkdir()
        shutil.copy(FUNCTIONS, self.folder / "book")
        for name, text in PROGRAMS.items():
            self.program(name, text)
        self.start, self.commit, self.written = [], "c0ffee", ""
        self.environment = dict(os.environ, HOME=folder.name, PATH="%s:%s" % (self.folder / "bin", os.environ["PATH"]), RUNBOOK_PAUSE="0.05", VALUES=str(self.folder / "values"),
                                XDG_RUNTIME_DIR=str(self.folder / "run"), XDG_STATE_HOME=str(self.folder / "state"), STEPS=str(self.folder / "steps"))

    def program(self, name, text):
        (self.folder / "bin" / name).write_text(text)
        (self.folder / "bin" / name).chmod(0o755)

    def begins(self):
        """The start block. The start page has it too, or the line `written` in place of its second one."""
        line = "context demo 0123456789abcdef " + self.commit
        (self.folder / "book/README.md").write_text("# Runbook\n\n%s\n" % (self.written or line))
        return ["source %s/book/functions.sh" % self.folder, line, *self.start, "ready"]

    def paste(self, *blocks):
        """Gives for each block what it printed, and its code."""
        text = [*self.begins(), "echo \"=== $?\""]
        for block in blocks:
            names, _, commands = block.partition("\n")
            text += ["(", "set -e", "begin " + names, commands.strip("\n"), ")", "echo \"=== $?\""]
        parts = [line.split()[2:] for line in self.start if re.match(r"later \S+ \S+ \S+$", line)]
        (self.folder / "values.parts").write_text("".join("%s:%s\n" % (value.replace("/", "+"), part) for value, part in parts))
        done = subprocess.run(BASH, input="\n".join(text) + "\n", env=self.environment, cwd="/",
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=600, encoding="utf-8", start_new_session=True)
        parts = re.split(r"^=== (\d+)\n", done.stdout, flags=re.M)
        self.ready = parts[0], int(parts[1])
        self.assertEqual("", parts[-1])
        self.assertEqual([], list((self.folder / "run").iterdir()), "private files stay in memory after the shell")
        return list(zip(parts[2:-1:2], map(int, parts[3::2])))

    def one(self, block, *words, ends=True):
        """Pastes one block, and gives its text, which has the words. `ends` says whether the block ends well."""
        (text, code), = self.paste(block)
        self.assertEqual((ends, ends), (code == 0, text.endswith(OK)), text)
        self.assertNotIn("WRONG", text)
        self.assertNotIn("Terminated", text, "a person takes this for an error")
        for word in words:
            self.assertIn(word, text)
        return text

    def opens(self):
        """Pastes the start block into the bash of a real terminal, and gives this bash. There, it does other things with a signal."""
        self.program("step", STEP)
        (self.folder / "steps/at").write_text("0 0\n")
        self.keyboard, screen = os.openpty()
        self.addCleanup(os.close, self.keyboard)
        shell = subprocess.Popen(["setsid", "--ctty", *BASH, "--noediting", "-i"], stdin=screen, stdout=screen, stderr=screen, cwd="/",
                                 env=dict(self.environment, PS1="<$?>", PS2="", TERM="dumb"))
        os.close(screen)
        self.addCleanup(shell.wait)
        self.addCleanup(shell.kill)
        self.reads()
        for line in ["stty -echo", "ulimit -c 0", *self.begins()]:
            os.write(self.keyboard, line.encode() + b"\n")
            said, code = self.reads()
            self.assertEqual(0, code, said)
        return shell

    def until(self, done):
        end = time.monotonic() + 60
        while not done():
            self.assertLess(time.monotonic(), end)
            time.sleep(0.05)

    def reads(self, key=""):
        """Presses the key when a program waits for it. Gives all until the next prompt, and the code in it."""
        said, end = "", time.monotonic() + 300
        while time.monotonic() < end:
            if key and (self.folder / "steps/runs").exists():
                os.write(self.keyboard, key.encode())
                key = ""
            if select.select([self.keyboard], [], [], 0.01 if key else 1)[0]:
                said += os.read(self.keyboard, 65536).decode(errors="replace")
                found = re.search(r"<(\d+)>$", said)
                if found:
                    self.assertEqual("", key, "the block ends before the key: " + said)
                    return said[:found.start()].replace("\r\n", "\n"), int(found.group(1))
        self.fail("there is no prompt: " + said)

    def presses(self, block, number=0, end="0", key="\x03"):
        """Pastes a block, and presses the key while its program with this number runs. It gives the text, the code and the calls."""
        steps = self.folder / "steps"
        for file in steps.iterdir():
            file.unlink()
        (steps / "calls").touch()
        (steps / "at").write_text("%d %s\n" % (number, end))
        os.write(self.keyboard, ("(\nset -e\nbegin\n%s\n)\n" % block.strip("\n")).encode())
        said, code = self.reads(key if number else "")
        return said, code, (steps / "calls").read_text().splitlines()


class Blocks(Person):
    def keyring(self, first):
        """Puts a line before what `bootwright secret` does."""
        self.program("bootwright", PROGRAMS["bootwright"].replace("shift;", first + "\nshift;", 1))

    def test_a_value_of_a_page_is_there_in_a_new_shell(self):
        self.one("\nHOST_KEY='a key'\nkeep HOST_KEY")
        self.one("HOST_KEY\necho \"found $HOST_KEY\"", "found a key")

    def test_an_empty_variable_ends_the_block_first(self):
        self.start = ["value ADDRESS ''", "secret LOGIN true", "secret B sh -c 'echo the vault is closed >&2; exit 1'",
                      "secret A sh -c 'echo cli.unknown: no value >&2; exit 2'"]
        self.one("ADDRESS OTHER LOGIN_FILE CONTEXT\necho WRONG", "These variables have no value: ADDRESS OTHER LOGIN_FILE.", ends=False)
        self.assertEqual(("the vault is closed\nThese secrets have no value: A B LOGIN. Step 2 of README.md gives them one.\n"
                          "NOT READY. Correct this, then paste the block again.\n", 1), self.ready)
        for name in "CONTEXT", "OWNER", "COMMIT", "WORK":  # they come from `context`
            self.start = [name + "=''"]
            self.one("\necho WRONG", "These variables have no value: %s. Paste the start block of README.md again." % name, ends=False)
        self.assertFalse(pathlib.Path("/commit").exists())

    # Proves: RUNBOOK-3, RUNBOOK-46
    def test_what_is_kept_belongs_to_one_commit(self):
        def refused(said):
            block, = self.paste("\necho WRONG")
            for text, code in self.ready, block:
                self.assertIn(said, text)
                self.assertRegex(text, r"\nNOT (OK|READY)\.")
                self.assertNotIn("WRONG", text)
                self.assertNotEqual(0, code)
            return re.findall(r"^  (\S.*)$", block[0], re.M)

        def pastes(line):
            subprocess.run(["bash", "-c", line], check=True)
        self.commit = "c0ffee"
        self.paste()  # the start block alone builds nothing
        self.commit = "beef00"
        self.one("\nA=1\nkeep A")
        self.commit = "c0ffee"
        goes_on, _ = refused("the runbook for the commit beef00 of the input files, and this one is for the commit c0ffee.")
        refused('removed everything again, with "bootwright destroy --all" what the last step recorded and by hand the rest: ')
        pastes(goes_on)  # the input for beef00 was wrong
        self.one("A\n[ \"$A\" = 1 ]")
        self.commit = "beef00"
        goes_on, _ = refused("the runbook for the commit c0ffee of the input files, and this one is for the commit beef00.")
        pastes(goes_on)
        self.one("\necho taken > \"$WORK/commit\"")  # the last step does this
        remove, = refused("Bootwright has recorded what these pages built.")
        pastes(remove)
        self.commit = "c0ffee"
        self.one("A\ntrue", "These variables have no value: A.", ends=False)
        for folder in "WORK", "PRIVATE":
            _, after = self.paste("\nrm -r -- \"$%s\"" % folder, "\necho WRONG")
            self.assertEqual((True, False, False), ("Paste the start block of README.md again." in after[0], "WRONG" in after[0], after[1] == 0), after)

    # Proves: RUNBOOK-3
    def test_the_start_block_of_another_runbook(self):
        def refused(said):
            block, = self.paste("\necho WRONG")
            self.assertIn(said, self.ready[0])
            self.assertIn("\nNOT READY.", self.ready[0])
            self.assertNotEqual(0, self.ready[1])
            return block
        for self.written in "context demo 0123456789abcdef beef00", "context demo 0123456789abcdef " + self.commit * 2, "context demo ffffffffffffffff " + self.commit:
            said = "The start block does not come from the README.md in %s/book. " % self.folder
            text, code = refused(said)
            self.assertEqual((True, False, False), ("STOP. " + said in text, "WRONG" in text, code == 0), text)
        self.written = ""
        # The context was deleted, and perhaps made again.
        for said, commands in ("The context demo of this runbook is gone.", "echo 'demo yes ffffffffffffffff /input'"), ("no answer", "echo no answer >&2; exit 1"):
            self.program("bootwright", "#!/bin/sh\n%s\n" % commands)
            refused(said)

    def test_a_block_without_its_first_bracket_does_nothing(self):
        text = [*self.begins(), "set -e", "begin CONTEXT", "\"$VALUES/../bin/bootwright\" context list", "echo WRONG > \"$VALUES/x\"", ")", "echo WRONG"]
        done = subprocess.run(BASH, input="\n".join(text) + "\n", env=self.environment, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, encoding="utf-8")
        self.assertRegex(done.stdout, r"^ready\nNOT OK\. The bracket in the first line of the block is missing\..*\n$")
        self.assertEqual([], [*(self.folder / "values").iterdir(), *(self.folder / "run").iterdir()])

    def test_settings_of_the_shell_do_not_count(self):
        self.start = ["set -Cf"]
        self.one("\nfor A in 1 2; do keep A; echo \"$A\" > \"$FILES/one\"; done\necho \"$FILES\"/o*", "/one\n")

    def test_a_secret_goes_to_the_keyring_with_all_its_parts(self):
        self.start = ["later NAME StorageCluster/s/login username", "later PASSWORD StorageCluster/s/login password", "later KUBE KubernetesCluster/hub/kubeconfig"]
        self.keyring("echo \"$*\" >> \"$VALUES.log\"")
        # The keyring takes a login only as a whole. What it did not take is not used by the next try.
        self.one("\nonce PASSWORD echo lost", "The secret StorageCluster/s/login could not be saved.", "the part username is missing", ends=False)
        self.one("\n[ ! -e \"$PASSWORD_FILE\" ]")
        self.one("\nprintf admin > \"$NAME_FILE\"\nonce PASSWORD openssl rand -hex 8\nprintf 'x: 1\\n' > \"$KUBE_FILE\"\nkeep KUBE NAME PASSWORD")
        said = [line for line in (self.folder / "values.log").read_text().splitlines() if line.startswith("secret set")]
        password = (self.folder / "values/StorageCluster+s+login:password").read_text()
        self.assertEqual([False, True], ["--part username --from-file" in line and "--part password --from-file" in line for line in said if "login" in line], said)
        self.assertNotIn(password, "".join(said))
        self.assertEqual("x: 1\n", (self.folder / "values/KubernetesCluster+hub+kubeconfig:").read_text())
        # Pasted again, it is the same one. A keyring that gives no answer is not one without the value.
        self.one("\nonce PASSWORD echo WRONG\ncat \"$PASSWORD_FILE\"", password)
        self.start.append("later TOKEN StorageCluster/s/token")
        self.keyring("[ \"$2\" != set ] || { echo 'the disk is full' >&2; exit 1; }")
        failed, after = self.paste("\nonce TOKEN echo WRONG", "\n[ ! -e \"$TOKEN_FILE\" ]")
        self.assertIn("could not be saved. the disk is full", failed[0])
        self.assertTrue(after[0].endswith(OK), "a value that is not saved looks like one that is")
        self.program("bootwright", "#!/bin/sh\necho 'secrets.unreadable: the keyring is locked' >&2\nexit 2\n")
        self.one("\nonce PASSWORD echo WRONG\necho WRONG", "The keyring gave no answer: secrets.unreadable", ends=False)

    # Proves: RUNBOOK-41
    def test_an_interrupted_block_leaves_no_secret_that_is_not_saved(self):
        self.start = ["trap : INT", "later TOKEN StorageCluster/s/token"]
        self.program("bootwright", PROGRAMS["bootwright"].replace("shift;", "[ \"$2\" != set ] || { mkdir \"$VALUES/../once\" 2> /dev/null && kill -INT 0; }\nshift;", 1))
        first, second = self.paste("\nonce TOKEN echo one\necho WRONG", "\nonce TOKEN echo two\ncat \"$TOKEN_FILE\"")
        self.assertEqual((130, False), (first[1], "WRONG" in first[0]), first[0])
        self.assertEqual(("two" + OK, 0), second)
        self.assertEqual("two", (self.folder / "values/StorageCluster+s+token:").read_text())

    # Proves: RUNBOOK-41
    def test_a_secret_that_left_the_keyring_is_gone(self):
        """In the same terminal, after `destroy`."""
        self.start = ["later TOKEN StorageCluster/s/token"]
        again = ")\nrm -- \"$VALUES\"/*\nready\n(\nset -e\nbegin"
        for value in "two", "one":  # also when the page makes the same one again
            (self.folder / "values/other").touch()
            _, second = self.paste("\nonce TOKEN echo one", "\n%s\nonce TOKEN echo %s\ncat \"$TOKEN_FILE\"" % (again, value))
            self.assertTrue(second[0].endswith("\n" + value + OK), second[0])
            self.assertEqual(value, (self.folder / "values/StorageCluster+s+token:").read_text())
            (self.folder / "values/StorageCluster+s+token:").unlink()

    # Proves: RUNBOOK-45
    def test_a_page_stores_a_secret_only_for_its_unit(self):
        self.start = ["later THEIRS GitServer/forge/token", "later OURS StorageCluster/s/token"]
        (self.folder / "values/GitServer+forge+token:").write_text("theirs")
        self.keyring("echo \"$*\" >> \"$VALUES.log\"")
        self.one("\nonce THEIRS echo WRONG\nonce OURS echo ours\nkeep THEIRS OURS")
        said, = [line.split() for line in (self.folder / "values.log").read_text().splitlines() if line.startswith("secret set")]
        self.assertEqual(("StorageCluster/s/token", True), (said[said.index("--name") + 1], "--from-runbook" in said), said)
        # The keyring refuses to replace the one of the operator. The next block has that one.
        self.keyring("[ \"$2\" != set ] || { echo 'another one is there' >&2; exit 2; }")
        failed, after = self.paste("\nprintf new > \"$THEIRS_FILE\"\nkeep THEIRS\necho WRONG", "THEIRS_FILE\ncat \"$THEIRS_FILE\"")
        self.assertIn("STOP. The secret GitServer/forge/token could not be saved. another one is there\n", failed[0])
        self.assertEqual((False, "theirs" + OK), ("WRONG" in failed[0], after[0]))

    def test_files_are_filled(self):
        password = 'p"a\\s$s\nzwei'
        (self.folder / "password").write_text(password)
        (self.folder / "book/01-x").mkdir()
        (self.folder / "book/01-x/a.json").write_text(
            '{"text": "x ${TEXT}", "count": ${COUNT}, "pass": "${PASS}", "file": "${PASS_FILE}", "other": "${uri} ${Other} $TEXT ${", "two": "${COUNT}${COUNT}"}')
        (self.folder / "book/01-x/b.txt").write_text("plain ${TEXT}|\n\n  no line break at the end ${COUNT}")
        self.start = ["value TEXT $'a \"b\" \\\\c\\n$(d) & `e`'", "value COUNT 7", "secret PASS cat %s/password" % self.folder]
        text = self.one("\nfill 01-x a.json b.txt\njq -c . \"$FILES/a.json\"\ncat \"$FILES/b.txt\"; echo '<'\nstat -c %a \"$FILES/a.json\"")
        found, rest = text.split("\n", 1)
        found = json.loads(found)
        self.assertRegex(found.pop("file"), r"/run/runbook\.\w+/PASS$")
        self.assertEqual({"text": 'x a "b" \\c\n$(d) & `e`', "count": 7, "pass": password, "other": "${uri} ${Other} $TEXT ${", "two": "77"}, found)
        self.assertEqual('plain a "b" \\c\n$(d) & `e`|\n\n  no line break at the end 7<\n600\n' + OK, rest)
        self.one("\nfill 01-x nothing\necho WRONG", "The file 01-x/nothing is missing.", ends=False)

    def test_an_empty_variable_of_a_file_ends_the_block_first(self):
        (self.folder / "book/take.json").write_text('{"c": "${C}", "b": "${B_1}", "a": "${A}${B_1}", "other": "$A ${lower} ${A"}')
        (self.folder / "book/plain").write_text("no name")
        block = "\nfill . plain take.json\ncat \"$FILES/plain\" \"$FILES/take.json\""
        self.start = ["value A 1"]
        self.one(block, "These variables have no value: B_1 C.", ends=False)
        self.start += ["value B_1 2", "value C 3"]
        self.one(block, 'no name{"c": "3", "b": "2", "a": "12", "other": "$A ${lower} ${A"}')

    def test_retry(self):
        text = self.one("\nlook() { read -r line; echo x >> \"$FILES/count\"; [ \"$(wc -l < \"$FILES/count\")\" -ge 3 ]; echo \"got $line\"; }\nretry 20 look <<< hello", "got hello")
        self.assertEqual(1, text.count("not yet"))
        self.one("\nretry 0 sh -c 'echo why; echo and what >&2; exit 3'\necho WRONG", "not yet: why and what", "\nand what\n", "This did not succeed in 0 seconds: why and what", ends=False)
        self.one("\nretry 0 false", "not yet: it gives no reason", ends=False)

    # Proves: RUNBOOK-40
    def test_a_value_is_only_what_a_command_prints(self):
        self.one("\nID=$(retry 20 sh -c 'echo the cache is old >&2; echo 7')\n[ \"$ID\" = 7 ]", "the cache is old\n")

    def test_stop_ends_the_block_from_everywhere(self):
        self.one("\nbad() { stop 'this is final'; }\nretry 20 bad\necho WRONG", "STOP. this is final", ends=False)
        text = self.one("\nbad() { stop 'this is final'; }\nID=$(retry 60 bad)\necho WRONG", "STOP. this is final", ends=False)
        self.assertEqual((1, 0), (text.count("STOP"), text.count("not yet")), text)
        self.one("\nif [ \"$(stop 'not safe')\" = x ]; then echo WRONG; else echo WRONG; fi\necho WRONG", "STOP. not safe", ends=False)

    def test_finally(self):
        self.one("\nfinally echo first; finally echo last\necho work", "work\nlast\nfirst\n")
        self.one("\nfinally echo cleaned\nfalse\necho WRONG", "This command ended with 1: false", "cleaned\n", ends=False)
        self.one("\nfinally sh -c 'exit 4'", "This did not work: sh -c exit\\ 4", ends=False)

    def test_label(self):
        labels = {mark: label for mark, label in json.loads(LABELS.read_text(encoding="utf-8")).items() if mark.startswith("0123")}
        self.assertGreater(len(labels), 2)
        self.one("\n" + "\n".join("[ \"$(label '%s')\" = '%s' ]" % one for one in labels.items()))


class Interrupted(Person):
    # Proves: RUNBOOK-14, RUNBOOK-41
    def test_nothing_runs_after_the_key(self):
        """Wherever a block is, and also when the program that runs then ends well, as many do."""
        self.start = ["later TOKEN StorageCluster/s/token"]
        # The keyring is one of these programs. It stores the value first.
        self.program("bootwright", PROGRAMS["bootwright"].replace("\n", "\ntrap : INT\n", 1) + "step \"keyring $action\" > /dev/null\n")
        self.opens()

        def presses(*how):
            for pattern in "values/*", "run/runbook.*/TOKEN*":  # those of the last time
                for file in self.folder.glob(pattern):
                    file.unlink()
            text, code, calls = self.presses(PLACES, *how)
            self.assertEqual([], [*self.folder.glob("run/runbook.*/block.*")], text)
            self.assertTrue((self.folder / "steps/tidy").exists(), text)
            return text, code, calls
        text, code, places = presses()
        self.assertEqual((0, True), (code, text.endswith(OK)), text)
        self.assertEqual(["plain", "value", "test", "pipe", "end of a pipe", "condition", "or", "brackets", "loop 1", "loop 2", "loop that reads", "try",
                          "one of a try", "two of a try", "value of a try", "one of a secret", "two of a secret", "keyring set", "last"], places)
        for number, place in enumerate(places, 1):
            for end in "0", ("1", "dies")[number % 2]:
                with self.subTest(place=place, end=end):
                    text, code, calls = presses(number, end)
                    self.assertEqual((130, places[:number]), (code, calls), text)
                    self.assertIn("This block was stopped with Ctrl+C.\n", text)
                    self.assertIn("NOT OK. To go on, paste this block again.", text)
                    self.assertNotIn(OK, text)
                    self.assertEqual([], [*self.folder.glob("run/runbook.*/TOKEN")], "a value that is not saved looks like one that is")
        text, code, calls = presses(7, "0", "\x1c")  # Ctrl+\
        self.assertEqual((130, places[:7]), (code, calls), text)

    # Proves: RUNBOOK-14
    def test_a_pressed_key_stays_visible(self):
        """While a program that died is cleaned up, the kernel shows for a moment that no signal came."""
        for key in "INT", "QUIT", "HUP":
            with self.subTest(key=key):
                text = self.one("\nfinally cp \"/proc/$runbook_witness/status\" \"$STEPS/%s\"\nkill -%s \"$runbook_witness\"\n"
                                "sleep 0.2\necho WRONG" % (key, key), "This block was stopped with Ctrl+C.\n", ends=False)
                self.assertNotIn("This did not work", text)
                self.assertRegex((self.folder / "steps" / key).read_text(), r"State:\tS[^$]*\nShdPnd:\t0*[1-9a-f]")

    # Proves: RUNBOOK-41
    def test_no_private_file_stays_when_the_shell_is_gone(self):
        self.start = ["secret LOGIN echo hidden"]
        steps, private = self.folder / "steps", self.folder / "run"
        for way in "closed", "killed":
            with self.subTest(way):
                shell = self.opens()
                (steps / "at").write_text("1 0\n")
                os.write(self.keyboard, b"(\nset -e\nbegin LOGIN_FILE\na=$(retry 600 step value)\n)\n")
                self.until((steps / "runs").exists)
                self.assertEqual(1, len([*private.glob("runbook.*/LOGIN")]))
                if way == "killed":
                    shell.kill()
                else:
                    with open(os.devnull) as nothing:
                        os.dup2(nothing.fileno(), self.keyboard)
                shell.wait(60)
                self.until(lambda: not [*private.iterdir()])
                for file in steps.iterdir():
                    file.unlink()


@unittest.skipUnless(os.path.exists("/usr/sbin/sshd") and os.geteuid(), "needs sshd and a normal account")
class Machines(Person):
    def setUp(self):
        super().setUp()
        for name, kind in (("host", "ecdsa"), ("host-rsa", "rsa"), ("other", "ecdsa"), ("login", "ecdsa")):
            subprocess.run(["ssh-keygen", "-q", "-t", kind, "-N", "", "-C", "a comment", "-f", str(self.folder / name)], check=True)
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            self.port = probe.getsockname()[1]
        self.serve()
        self.start = ["value HOST_KEY '%s'" % (self.folder / "host.pub").read_text().strip(), "secret KEY cat %s/login" % self.folder,
                      "machine store-01 %s@127.0.0.1 %d KEY HOST_KEY" % (getpass.getuser(), self.port)]

    def serve(self):
        config = self.folder / "sshd_config"
        config.write_text("ListenAddress 127.0.0.1:%d\nHostKey %s\nHostKey %s\nAuthorizedKeysFile %s\nStrictModes no\nUsePAM no\nPidFile none\nSetEnv PATH=%s\n" % (
            self.port, self.folder / "host", self.folder / "host-rsa", self.folder / "login.pub", self.environment["PATH"]))
        server = subprocess.Popen(["/usr/sbin/sshd", "-D", "-e", "-f", str(config)], stderr=subprocess.PIPE, start_new_session=True)
        for clean in (server.stderr.close, server.wait, server.kill):
            self.addCleanup(clean)
        self.assertIn("listening", server.stderr.readline().decode())

    def test_input_arguments_and_code(self):
        text = self.one("""
printf 'the input' | on store-01 sh -c 'cat; echo " [$1] [$2] $LC_ALL"' x "it's \\$HOME" 'a  b *'
code=0; on store-01 sh -c 'exit 7' || code=$?; echo "code $code"
on store-01 bash -s -- "a b" <<< 'echo "script [$1]"'""", "the input [it's $HOME] [a  b *] C.UTF-8\n", "code 7\n", "script [a b]\n")
        self.assertNotIn("Warning", text)

    def test_a_machine_with_an_rsa_key(self):
        self.start[0] = "value HOST_KEY '%s'" % (self.folder / "host-rsa.pub").read_text().strip()
        self.one("\non store-01 echo reached", "reached")

    def test_a_question_without_an_answer_ends_the_block(self):
        self.start[-1] = "machine store-01 %s@127.0.0.1 1 KEY HOST_KEY" % getpass.getuser()
        self.one("\nif [ \"$(on store-01 echo yes)\" = yes ]; then echo WRONG; else echo WRONG; fi", "Connection refused", "The connection to store-01 failed.", ends=False)

    def test_another_host_key(self):
        self.start[0] = "value HOST_KEY '%s'" % (self.folder / "other.pub").read_text().strip()
        self.one("\non store-01 echo WRONG\necho WRONG", "HOST IDENTIFICATION HAS CHANGED", ends=False)

    def test_retry_waits_for_a_machine(self):
        early = socket.create_server(("127.0.0.1", 0))
        self.port = early.getsockname()[1]
        self.start[-1] = "machine store-01 %s@127.0.0.1 %d KEY HOST_KEY" % (getpass.getuser(), self.port)

        def start():
            with early:
                for _ in range(2):  # the first two times nobody answers
                    early.accept()[0].close()
            self.serve()
        waiting = threading.Thread(target=start, daemon=True)
        waiting.start()
        self.one("\nask() { local said; said=$(on store-01 echo back | cat); [ \"$said\" = back ] && echo \"it is $said\"; }\nretry 600 ask",
                 "  not yet: no connection to store-01\n", "it is back\n")
        waiting.join()

    # Proves: RUNBOOK-14
    def test_the_key_ends_what_waits_for_a_machine(self):
        self.opens()
        text, code, _ = self.presses("retry 600 on store-01 sh -c ': > \"$1\"; while echo x; do sleep 0.1; done' x \"$STEPS/runs\"", 1)
        self.assertEqual((130, False), (code, "not yet" in text), text)

    def test_root_of_this_computer_has_the_proxy(self):
        self.program("sudo", '#!/bin/bash\nshift\necho "$*" >> "$VALUES.log"\nexec env -i PATH="$PATH" "$@"\n')
        (self.folder / "name").write_text("ann@corp")
        (self.folder / "password").write_text('p:w/% &"x')
        self.start = ["machine near local", "secret NAME cat %s/name" % self.folder, "secret PASS cat %s/password" % self.folder,
                      "value IMAGE_FILE /no/such/image.iso",  # a value of the input with such a name is no login of a cluster
                      "secret KUBE echo '{\"clusters\":[{\"cluster\":{\"server\":\"https://[2001:db8::7]:6443\"}}]}'",
                      "proxy http://proxy.example.com:3128 https://proxy.example.com:3129 .example.com,192.0.2.0/24 NAME PASS"]
        look = "import os, urllib.parse as u; p = u.urlsplit(os.environ[\"HTTPS_PROXY\"]); print([u.unquote(p.username), u.unquote(p.password), p.port, os.environ[\"NO_PROXY\"]])"
        (self.folder / "book/tool.sh").write_text("kubeconfig=${KUBE_FILE}")
        for begin in "KUBE_FILE IMAGE_FILE\n", "IMAGE_FILE\nfill . tool.sh\n":
            text = self.one("%spython3 -c '%s'\non near python3 -c '%s'" % (begin, look, look))
            self.assertEqual(2, text.count("""['ann@corp', 'p:w/% &"x', 3129, '.example.com,192.0.2.0/24,2001:db8::7']\n"""), text)
        self.assertNotRegex((self.folder / "values.log").read_text(), "corp|%61")


class Files(Person):
    """What the pages do with an artifact server on this computer."""

    def setUp(self):
        super().setUp()
        # In a user namespace this account is root, but only for its own files.
        self.program("sudo", '#!/bin/bash\nshift\nexec unshare --user --map-root-user -- "$@"\n')
        self.server, self.media = self.folder / "services/a server", self.folder / "media"
        for path in (self.server / "served", self.server / "log", self.media / "boot"):
            path.mkdir(parents=True)
        (self.server / "log/access.log").write_text("a line\n")
        for name in ("install.iso", "a key", "boot/kernel"):
            (self.media / name).write_text(name)
        self.start = ["machine near local", "value SERVER '%s'" % self.server, "value MEDIA %s" % self.media]

    def publish(self, path, *names, ends=True):
        return self.one("SERVER MEDIA\npublish near \"$SERVER\" '%s' \"$MEDIA\" %s" % (path, " ".join(map(json.dumps, names))), ends=ends)

    def served(self):
        return {str(path.relative_to(self.server / "served")): oct(path.stat().st_mode & 0o777) for path in (self.server / "served").rglob("*")}

    # Proves: SERVICES-80, SERVICES-40
    def test_publish_and_withdraw(self):
        for _ in range(2):  # pasted twice
            self.publish("one", "install.iso", "a key", "boot/kernel")
            self.assertEqual({"one": "0o711", "one/install.iso": "0o640", "one/a key": "0o640", "one/boot": "0o711", "one/boot/kernel": "0o640"}, self.served())
        self.assertEqual("boot/kernel", (self.server / "served/one/boot/kernel").read_text())
        self.publish("two", "install.iso")
        there = self.served()
        self.publish("", "install.iso", ends=False)
        self.assertEqual(there, self.served(), "without a path, all paths are gone")
        self.one("SERVER\nPLACE=one\nwithdraw near \"$SERVER\" PLACE")
        self.assertEqual({"two": "0o711", "two/install.iso": "0o640"}, self.served())
        self.assertEqual("a line\n", (self.server / "log/access.log").read_text(), "another machine still installs")
        self.one("SERVER\nPLACE=two\nkeep PLACE")
        self.one("SERVER\nwithdraw near \"$SERVER\" PLACE\nwithdraw near \"$SERVER\" NOTHING")
        self.assertEqual(({}, ""), (self.served(), (self.server / "log/access.log").read_text()))

    def test_nothing_is_there_when_a_file_is_missing(self):
        self.one("SERVER MEDIA\npublish near \"$SERVER\" one \"$MEDIA\" install.iso nothing", "nothing", ends=False)
        self.assertEqual({}, self.served())

    def test_the_log_is_no_link(self):
        (self.folder / "other").write_text("of somebody else")
        (self.server / "log/access.log").unlink()
        (self.server / "log/access.log").symlink_to(self.folder / "other")
        self.one("SERVER\nPLACE=two\nwithdraw near \"$SERVER\" PLACE")
        self.assertEqual("of somebody else", (self.folder / "other").read_text())

    # Proves: RUNBOOK-3
    def test_no_second_start_of_an_installer(self):
        block = "\nunstarted A_STARTED B_STARTED\necho anew"
        self.one(block, "anew")
        self.one("\nA_STARTED=10:20\nkeep A_STARTED")
        text = self.one(block, "The installer was started before (10:20).", ends=False)
        self.assertNotIn("anew", text)
        remove = re.search(r"^  (rm -- .*)$", text, re.M).group(1)
        subprocess.run(["bash", "-c", remove], check=True)
        self.one(block, "anew")


def widget(name="one", **spec):
    return {"apiVersion": "example.com/v1", "kind": "Widget", "metadata": {"name": name, "namespace": "demo"}, "spec": spec}


class Asked(Cluster):
    """`asked` is the name of an object, how often the page asks for it, and what happens right after that."""

    asked = "", 0, None

    def answer(self, handler, method, path, body):
        if path == "/version":
            return 200, {"Content-Type": "application/json"}, b'{"gitVersion": "v1.34.2"}'
        found = super().answer(handler, method, path, body)
        name, times, act = self.asked
        if times and method == "GET" and path.partition("?")[0].endswith("/" + name):
            self.asked = name, times - 1, act
            if times == 1:
                act()
        return found


@unittest.skipUnless(shutil.which("kubectl"), "kubectl is not installed")
class Objects(Person):
    """The same cases as those of `kube.apply` in test_kube.py."""

    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.pair = certificate(folder.name)

    def setUp(self):
        super().setUp()
        self.api = Asked(self.folder, *self.pair)
        self.addCleanup(self.api.server.stop)
        self.start = ["secret KUBE cat " + self.api.kubeconfig]

    def apply(self, *objects, words=(), ends=True, more=""):
        (self.folder / "objects.json").write_text("\n".join(map(json.dumps, objects)))
        return self.one("KUBE_FILE OWNER\napply \"$KUBE_FILE\" \"$OWNER/Demo/x\" %s/objects.json %s" % (self.folder, more), *words, ends=ends)

    def foreign(self, *objects, **more):
        self.apply(*objects, words=["This is there already and belongs to somebody else: Widget %s in demo" % objects[-1]["metadata"]["name"]], ends=False, **more)

    def now(self):
        """Per name, the size and whether it has the mark."""
        return {one["metadata"]["name"]: (one["spec"].get("size"), "bootwright.io/owner" in (one["metadata"].get("labels") or {})) for one in self.api.objects.values()}

    def replace(self, name, **metadata):
        del self.api.objects[next(path for path in self.api.objects if path.endswith("/" + name))]
        self.api.put(widget(name, size=1), **metadata)

    def test_order_and_mark(self):
        crd = {"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": {"name": "lates.example.com"}, "spec": {"group": "example.com"}}
        late, space = {**widget("late", size=2), "kind": "Late"}, {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "demo"}}
        for _ in range(2):  # pasted twice
            self.apply(widget("a", size=1), late, crd, space, more="engine")
            self.assertEqual(["demo", "lates.example.com", "a", "late"], [one["metadata"]["name"] for one in sorted(self.api.objects.values(), key=lambda one: int(one["metadata"]["uid"][4:]))])
            for one in self.api.objects.values():
                self.assertRegex(one["metadata"]["labels"]["bootwright.io/owner"], r"^0123456789abcdef-Demo-x-[0-9a-f]{16}$")
                self.assertEqual("engine", one["metadata"]["managedFields"][0]["manager"])

    def test_one_foreign_object_and_nothing_changes(self):
        self.api.put(widget("b", size=1))
        self.foreign(widget("a", size=2), widget("b", size=2))
        self.assertEqual({"b": (1, False)}, self.now())

    def test_somebody_makes_the_object_in_between(self):
        """Between the first look at all and its own write, and between its own look and its write."""
        self.api.after = lambda: self.api.put(widget("b", size=1))
        self.foreign(widget("a", size=1), widget("b", size=2))
        self.api.before = lambda: self.api.put(widget("c", size=1))
        self.foreign(widget("c", size=2))
        self.assertEqual({"a": (1, True), "b": (1, False), "c": (1, False)}, self.now())

    def test_somebody_replaces_the_object_in_between(self):
        self.apply(widget("a", size=1), widget("b", size=1))
        self.api.before = lambda: self.replace("a")
        self.foreign(widget("a", size=2))
        mark = next(one["metadata"]["labels"] for one in self.api.objects.values() if one["metadata"]["name"] == "b")
        self.api.before = lambda: self.replace("b", labels=mark)
        self.apply(widget("b", size=2))
        self.assertEqual({"a": (1, False), "b": (2, True)}, self.now())

    def test_somebody_deletes_the_object_in_between(self):
        self.apply(widget("a", size=1))
        self.api.before = self.api.objects.clear
        self.apply(widget("a", size=2))
        self.assertEqual({"a": (2, True)}, self.now())

    def test_a_write_without_an_answer(self):
        self.api.lost = True
        self.apply(widget("a", size=1), words=["not yet: "])
        self.api.lost, self.api.after = True, lambda: self.replace("b")
        self.foreign(widget("b", size=2))
        self.assertEqual({"a": (1, True), "b": (1, False)}, self.now())

    def test_an_old_object_goes_first(self):
        self.apply(widget("a", size=1))
        next(iter(self.api.objects.values()))["metadata"]["deletionTimestamp"] = "2026-12-24T00:00:00Z"
        self.api.asked = "a", 3, self.api.objects.clear
        self.apply(widget("a", size=2), words=["not yet: the old one is on its way out"])
        self.assertNotIn("deletionTimestamp", next(iter(self.api.objects.values()))["metadata"])

    def test_what_the_cluster_makes_itself(self):
        self.api.asked = "b", 3, lambda: self.api.put(widget("b", size=1))
        self.apply(widget("a", size=2), widget("b", size=2), words=["not yet: the cluster has not made it yet"], more="engine 'Widget b in demo'")
        self.assertEqual({"a": (2, True), "b": (2, False)}, self.now())

    def test_busy_or_refused(self):
        self.api.broken = [("PATCH", self.api.status(503, "ServiceUnavailable", "please wait")), ("PATCH", self.api.status(500, "InternalError", "failed calling webhook"))]
        self.apply(widget("a", size=1), words=["please wait", "failed calling webhook"])
        self.apply(widget("a", unknown=1), words=["The cluster refuses this", ".spec.unknown: field not declared in schema"], ends=False)
        self.apply({**widget("a"), "metadata": {"name": "a", "namespace": "demo", "labels": 7}}, ends=False)

    def test_what_was_applied(self):
        """The list for `context take`, also after a write without an answer."""
        self.api.lost = True
        space = {"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "demo"}}
        text = self.apply(widget("a", size=1), widget("b", size=1), space, more="\necho \"list=$(applied)\"")
        found = json.loads(re.search("^list=(.*)$", text, re.M).group(1))
        self.assertEqual([("v1", "Namespace", None, "demo"), ("example.com/v1", "Widget", "demo", "a"), ("example.com/v1", "Widget", "demo", "b")],
                         [(one["apiVersion"], one["kind"], one.get("namespace"), one["name"]) for one in found])
        self.assertEqual({one["metadata"]["name"]: one["metadata"]["uid"] for one in self.api.objects.values()}, {one["name"]: one["uid"] for one in found})
        self.assertIn("applied: Widget b in demo\n", text)
        self.one("\n[ \"$(applied)\" = '[]' ]")

    # Proves: ADDONS-35
    def test_secrets(self):
        (self.folder / "key").write_bytes(b"\0\xff binary\n")
        self.start += ["secret KEY cat %s/key" % self.folder, "optional CA sh -c 'echo cli.unknown >&2; exit 2'", "value MARK 0123456789abcdef/Demo/x"]
        block = """KUBE_FILE KEY_FILE CA_FILE MARK
{
  kube_namespace "$KUBE_FILE" "$MARK" new
  kube_secret new one kubernetes.io/tls "tls.key=$KEY_FILE" "ca.crt=$CA_FILE"
} > "$FILES/all"
apply "$KUBE_FILE" "$MARK" "$FILES/all" """
        for _ in range(2):  # pasted twice
            self.one(block)
            space, one = sorted(self.api.objects.values(), key=lambda one: one["kind"])
            self.assertEqual(({"tls.key": base64.b64encode(b"\0\xff binary\n").decode()}, "kubernetes.io/tls"), (one["data"], one["type"]))
            self.assertIn("bootwright.io/owner", space["metadata"]["labels"])
        self.api.put({"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": "new"}}, labels={"of": "others"})
        self.one(block)
        self.assertEqual({"of": "others"}, next(one for one in self.api.objects.values() if one["kind"] == "Namespace")["metadata"]["labels"])

    def test_what_the_run_brings_must_not_be_there(self):
        (self.folder / "made.json").write_text("\n".join(map(json.dumps, (widget("a"), {**widget("b"), "kind": "Unknown"}))))
        block = "KUBE_FILE\nabsent ALONE \"$KUBE_FILE\" %s/made.json\nkeep ALONE\necho \"alone: $ALONE\"" % self.folder
        names, theirs = "alone: Widget a in demo\nUnknown b in demo\n", "This is there already, so it belongs to somebody else: Widget "
        self.api.put(widget("a"))
        self.one(block, theirs + "a in demo", ends=False)
        self.api.objects.clear()
        self.one(block, names)
        self.api.put(widget("a"))  # the run has made it meanwhile, and the block is pasted again
        self.one(block, names)
        (self.folder / "made.json").write_text("\n".join(map(json.dumps, (widget("a"), widget("c")))))  # the input was wrong
        self.api.put(widget("c"))
        self.one(block, theirs + "c in demo", ends=False)

    @unittest.skipUnless(shutil.which("helm"), "helm is not installed")
    def test_chart(self):
        files = {"common/part/Chart.yaml": "apiVersion: v2\nname: demo\nversion: 1.0.0\n", "common/part/crds/a.yaml": "kind: CustomResourceDefinition\n",
                 "common/part/templates/a.yaml": "is: {{ .Release.Name }} {{ .Release.Namespace }} {{ .Values.text }} {{ .Capabilities.KubeVersion }} "
                 '{{ .Capabilities.APIVersions.Has "example.com/v1/Widget" }} {{ .Capabilities.APIVersions.Has "example.com/v1/Other" }}\n',
                 "clusters/hub/part/values.yaml": 'demo: {text: "a value"}\n',
                 "clusters/hub/part/Chart.yaml": "apiVersion: v2\nname: part\nversion: 0.0.0\ndependencies: [{name: demo, version: 1.0.0, repository: file://../../../common/part}]\n"}
        for name, text in files.items():
            (self.folder / "book" / name).parent.mkdir(parents=True, exist_ok=True)
            (self.folder / "book" / name).write_text(text)
        text = self.one("KUBE_FILE\ncp -r %s/book/c* \"$FILES\"\nchart \"$KUBE_FILE\" \"$FILES/clusters/hub/part\" release space" % self.folder)
        self.assertIn("is: release space a value v1.34.2 true false\n", text)
        self.assertIn("kind: CustomResourceDefinition\n", text)
        self.assertNotIn("symbolic link", text)  # Helm says this about a link, and a person takes it for an error

    def test_no_answer_is_not_absent(self):
        self.api.broken = [("/apis/example.com/v1/namespaces/demo/widgets/a", self.api.status(500, "InternalError", "no"))] * 20
        self.apply(widget("a", size=1), words=["The cluster did not say whether this is there: Widget a in demo"], ends=False)
        self.assertEqual({}, self.now())


class Git(Person):
    """The pages push to the real `git http-backend`. The user `git` can only read, `writer` can also push."""

    @classmethod
    def setUpClass(cls):
        folder = tempfile.TemporaryDirectory()
        cls.addClassCleanup(folder.cleanup)
        cls.pair = certificate(folder.name)

    def setUp(self):
        super().setUp()
        self.program("git", '#!/bin/bash\necho "$*" >> "$VALUES.log"\nexec /usr/bin/git "$@"\n')
        self.input, self.remote = self.folder / "input", self.folder / "remote.git"
        (self.input / "content/a folder").mkdir(parents=True)
        (self.input / "content/.gitattributes").write_text("* text=auto eol=lf ident\n")
        (self.input / "content/run").write_text("#!/bin/sh\n")
        (self.input / "content/run").chmod(0o755)
        (self.input / "content/a folder/crlf ä.txt").write_bytes(b"one\r\ntwo $Id$\r\n")
        self.git("init", "-q", str(self.input))
        self.at(self.input, "add", ".")
        # The blob has its line ends, although the attributes would change them.
        raw = self.at(self.input, "hash-object", "-w", "--no-filters", "content/a folder/crlf ä.txt")
        self.at(self.input, "update-index", "--cacheinfo", "100644,%s,content/a folder/crlf ä.txt" % raw)
        self.at(self.input, "commit", "-qm", "input")
        self.git("init", "-q", "--bare", str(self.remote))
        self.at(self.remote, "config", "http.receivepack", "true")
        self.server, self.blind = Server(self.serve, *self.pair), False
        self.addCleanup(self.server.stop)
        (self.folder / "book/01").mkdir()
        (self.folder / "book/01/message").write_text("Hand over\n\nInput: x\n")
        self.passwords = {"git": "a-password that reads $HOME `id` %s\\n'\"", "writer": "a-password-that-writes"}
        for name, text in self.passwords.items():
            (self.folder / name).write_text(text)
        self.commit = self.at(self.input, "rev-parse", "HEAD")
        self.start = ["value REPOSITORY %s" % self.input, "value URL %s/remote.git" % self.server.url,
                      "secret READ cat %s/git" % self.folder, "secret WRITE cat %s/writer" % self.folder, "secret TRUST cat %s" % self.pair[1]]

    @staticmethod
    def git(*words):
        who = {"GIT_%s_%s" % (role, field): "a@example.com" for role in ("AUTHOR", "COMMITTER") for field in ("NAME", "EMAIL")}
        environment = dict(os.environ, GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1", **who)
        return subprocess.run(["/usr/bin/git", *words], env=environment, check=True, stdout=subprocess.PIPE, encoding="utf-8").stdout.strip()

    def at(self, folder, *words):
        return self.git("-C", str(folder), *words)

    def serve(self, handler, method, path, body):
        login = base64.b64decode((handler.headers.get("Authorization") or "").rpartition(" ")[2]).decode()
        user, _, password = login.partition(":")
        if self.passwords.get(user) != password:
            return 401, {"WWW-Authenticate": "Basic realm=x"}, b"Access denied"
        if "git-receive-pack" in path and user != "writer":
            return 403, {}, b"You are not allowed to push."
        path, _, query = path.partition("?")
        if user == "git" and self.blind:
            path = path.replace("remote.git", "empty.git")
        environment = dict(PATH=os.environ["PATH"], GIT_PROJECT_ROOT=str(self.folder), GIT_HTTP_EXPORT_ALL="1", REMOTE_USER=user, PATH_INFO=path, QUERY_STRING=query,
                           REQUEST_METHOD=method, CONTENT_TYPE=handler.headers.get("Content-Type") or "", HTTP_CONTENT_ENCODING=handler.headers.get("Content-Encoding") or "")
        done = subprocess.run(["/usr/bin/git", "http-backend"], input=body, env=environment, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        head, _, content = done.stdout.partition(b"\r\n\r\n")
        headers = dict(line.split(": ", 1) for line in head.decode().splitlines())
        return int(headers.pop("Status", "200").split()[0]), headers, content

    def push(self, *words, more="", login='writer "$WRITE_FILE"', known="", folder="content", then="", ends=True):
        return self.one("""REPOSITORY COMMIT URL READ_FILE WRITE_FILE TRUST_FILE
content %s "$FILES/files"
%s
fill 01
remote "$URL" main "$TRUST_FILE" git "$READ_FILE" %s
push PUSHED "$FILES/files" "$FILES/message" %s
%s
echo "pushed=$PUSHED" """ % (folder, more, login, known, then), *words, ends=ends)

    def head(self):
        return self.at(self.remote, "rev-parse", "refs/heads/main")

    def others(self, name):
        """Somebody else pushes a file with this name."""
        self.git("clone", "-q", "-b", "main", str(self.remote), str(self.folder / name))
        (self.folder / name / name).write_text("x\n")
        self.at(self.folder / name, "add", name)
        self.at(self.folder / name, "commit", "-qm", name)
        self.at(self.folder / name, "push", "-q", "origin", "main")

    def files(self):
        return {line.partition("\t")[2]: line.split()[0] for line in self.at(self.remote, "ls-tree", "-rz", "main").split("\0") if line}

    def test_the_first_push(self):
        text, head = self.push(), self.head()
        self.assertIn("pushed=%s\n" % head, text)
        self.assertEqual({"a folder/crlf ä.txt": "100644", ".gitattributes": "100644", "run": "100755"}, self.files())
        self.assertEqual(self.at(self.input, "rev-parse", "HEAD:content"), self.at(self.remote, "rev-parse", "main^{tree}"), "these are not the same bytes")
        date = self.at(self.input, "show", "-s", "--format=%cI")
        self.assertEqual("Bootwright <bootwright@localhost> %s|Bootwright|%s|Hand over\n\nInput: x" % (date, date),
                         self.at(self.remote, "show", "-s", "--format=%an <%ae> %aI|%cn|%cI|%B", "main"))
        self.assertIn("pushed=%s\n" % head, self.push(), "it was pasted twice")
        self.assertNotRegex((self.folder / "values.log").read_text(), "a-password")

    def test_a_branch_of_others(self):
        self.push()
        before, more = self.head(), 'echo more > "$FILES/files/more"'
        self.push("has content that no page of this runbook pushed", more=more, ends=False)
        self.push("has content that no page of this runbook pushed", more=more, known="1" * 40, ends=False)
        self.assertEqual(before, self.head())

    def test_later_files(self):
        self.push()
        first, more = self.head(), 'echo other > "$FILES/files/run"\necho more > "$FILES/files/more"'
        self.push(more=more, known=first)
        second = self.head()
        self.assertEqual(first, self.at(self.remote, "rev-parse", "main^"))
        self.assertEqual({"a folder/crlf ä.txt": "100644", ".gitattributes": "100644", "run": "100755", "more": "100644"}, self.files())
        self.assertEqual("#!/bin/sh", self.at(self.remote, "show", "main:run"), "a file of the branch changed")
        self.assertIn("pushed=%s\n" % second, self.push(more=more, known=first), "it was pasted twice")

    # Proves: RUNBOOK-14, RUNBOOK-46
    def test_the_commit_that_is_kept(self):
        keeps, change = {"then": "keep PUSHED"}, 'echo other > "$FILES/files/run"'
        self.push(**keeps)
        first = self.head()
        self.others("of a team")
        self.assertIn("pushed=%s\n" % first, self.push(**keeps), "it names the commit of somebody else")
        self.push("has content that no page of this runbook pushed", more=change, **keeps, ends=False)
        self.at(self.remote, "update-ref", "-d", "refs/heads/main")  # the input was wrong, and somebody removed the branch
        text = self.push(more=change, **keeps)
        self.assertNotEqual(first, self.head())
        self.assertIn("pushed=%s\n" % self.head(), text)
        self.assertEqual("other", self.at(self.remote, "show", "main:run"))
        self.assertNotIn("fatal", text, "a person takes this for an error")

        # The files of an engine come on top of the first ones.
        (self.folder / "state/runbook/demo-0123456789abcdef/values/PUSHED").unlink()
        first, more = self.head(), 'echo more > "$FILES/files/more"'
        self.push(more=more, known=first, **keeps)
        second = self.head()
        self.others("of another team")
        self.assertIn("pushed=%s\n" % second, self.push(more=more, known=first, **keeps), "it names the commit of somebody else")
        theirs = self.head()
        self.push(more=more + '\necho x > "$FILES/files/x"', known=first, **keeps)
        self.assertEqual(theirs, self.at(self.remote, "rev-parse", "main^"), "the corrected input has one more file")
        self.assertEqual({"a folder/crlf ä.txt", ".gitattributes", "run", "more", "of another team", "x"}, set(self.files()))

    # Proves: RUNBOOK-14, RUNBOOK-40
    def test_each_call_of_git_fails(self):
        self.push()
        more, calls = {"more": 'echo more > "$FILES/files/more"', "known": self.head()}, pathlib.Path("%s.calls" % (self.folder / "values"))
        self.program("git", """#!/bin/bash
echo x >> "$VALUES.calls"
read -r number way < "$VALUES.fails"
[ "$(wc -l < "$VALUES.calls")" = "$number" ] || exec /usr/bin/git "$@"
[ "$way" = before ] || /usr/bin/git "$@"
exit 1
""")
        def push(number, way, ends):
            self.at(self.remote, "update-ref", "refs/heads/main", before)
            (self.folder / "values.fails").write_text("%s %s\n" % (number, way))
            calls.write_text("")
            return self.push(**more, ends=ends)

        for again in False, True:
            before = self.head()
            push(0, "never", True)
            last = len(calls.read_text().split())
            self.assertGreater(last, 10)
            for number in range(1, last + 1):
                for way in "before", "after":
                    with self.subTest(again=again, number=number, way=way):
                        push(number, way, False)
            if not again:  # the next time, the page has kept its commit, and somebody pushed after it
                push(0, "never", True)
                self.push(**more, then="keep PUSHED")
                self.others("of a team")

    def test_refused(self):
        self.push("403", login='git "$READ_FILE"', ends=False)
        self.push("Authentication failed", login='writer "$READ_FILE"', ends=False)
        self.passwords["git"] = "another one"
        self.push("Authentication failed", ends=False)
        self.assertEqual("", self.at(self.remote, "for-each-ref"))

    def test_behind_a_proxy_that_asks_for_a_login(self):
        name, password = "ann@corp", 'p:w/% &"x'
        server = Server(self.serve, *certificate(str(self.folder), "git.example.com"))
        proxy = Proxy(name + ":" + password, server.server_port)
        self.addCleanup(server.stop)
        self.addCleanup(proxy.stop)
        for part, text in (("name", name), ("password", password)):
            (self.folder / part).write_text(text)
        self.start[1:] = ["value URL https://git.example.com/remote.git", *self.start[2:4], "secret TRUST cat %s/git.example.com.crt" % self.folder,
                          "secret NAME cat %s/name" % self.folder, "secret PASS cat %s/password" % self.folder,
                          "proxy '' http://localhost:%d .example.org NAME PASS" % proxy.server_address[1]]
        self.push("200 from curl", more='curl --silent --show-error --cacert "$TRUST_FILE" --output "$FILES/x" --write-out "%{http_code} from curl\\n" '
                  '--user "git:$(cat "$READ_FILE")" "$URL/info/refs?service=git-upload-pack"')
        self.assertEqual({"git.example.com:443"}, set(proxy.hosts))
        self.assertEqual({"a folder/crlf ä.txt", ".gitattributes", "run"}, set(self.files()))

    def test_the_engine_would_not_see_it(self):
        self.git("init", "-q", "--bare", str(self.folder / "empty.git"))
        self.blind = True
        self.push("The login that only reads does not see the pushed commit", ends=False)

    def test_a_repository_without_a_file(self):
        self.push(more='find "$FILES/files" -mindepth 1 -delete')
        self.assertEqual({}, self.files())

    def test_a_folder_that_the_commit_does_not_have(self):
        self.push("Not a valid object name", folder="nothing", ends=False)


if __name__ == "__main__":
    unittest.main()
