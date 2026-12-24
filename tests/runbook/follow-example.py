"""Follow the runbook of `existing-host` in a sandbox, where stand-ins play the programs of the machine. It reaches nothing real."""
import os
import pathlib
import pty
import re
import select
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

EXAMPLE = ROOT / "apis/examples/existing-host"
BOOK = EXAMPLE / "input-files/runbook"
SERVICES = "var/lib/bootwright-hosted/lab/services"
FRONT = "bootwright-loadbalancer-front"
SHIMS = {
    # The keyring. As `sudo` would, it first takes what waits at the terminal: that must never be a line of the block.
    "bootwright": runbook.KEYRING.replace("args, keyring =", """import select
try:
    with open("/dev/tty") as tty:
        if select.select([tty], [], [], 0.1)[0]: open("/state/swallowed", "a").write(tty.readline())
except OSError: pass
args, keyring =""", 1),
    "ssh": r'''#!/usr/bin/python3 -I
import os, pathlib, re, sys
args = sys.argv[1:]; assert args.pop(0) == "-F"; conf = pathlib.Path(args.pop(0)).read_text()
if args[0] == "-n": args.pop(0); os.dup2(os.open("/dev/null", os.O_RDONLY), 0)
assert not os.isatty(0), "ssh would read what is pasted next"
dash, machine, command = args; assert dash == "--"
said = {line.split()[0]: line.split(maxsplit=1)[1].strip('"') for line in conf.splitlines()}
known, public = pathlib.Path(said["UserKnownHostsFile"]).read_text(), pathlib.Path("/state/hostkey.pub").read_text().split()
if said["HostName"] != "192.0.2.20" or said["Port"] != "22" or said["User"] != "automation" or known.split() != [machine, *public[:2]]: sys.exit(print("ssh: another machine", file=sys.stderr) or 255)
if pathlib.Path(said["IdentityFile"]).read_text() != pathlib.Path("/state/login").read_text(): sys.exit(print("ssh: permission denied", file=sys.stderr) or 255)
cut = pathlib.Path("/state/cut")
if cut.exists() and cut.read_text() in command: sys.exit(print("Connection reset", file=sys.stderr) or 255)
os.execv("/usr/bin/bash", ["bash", "--posix", "-c", command])
''',
    "sudo": '#!/bin/bash\n[ "$1" = -n ] && shift\n[ "$1" = -- ] && shift\nMACHINE=1 exec "$@"\n',
    "ssh-keyscan": '#!/bin/bash\n[ "$3 $4" = "-p 22" ] && echo "# $5:22 SSH-2.0-OpenSSH_10.2" && echo "$5 $(cut -d" " -f1,2 /state/hostkey.pub)"\n',
    "id": '#!/bin/bash\n[ -n "$MACHINE" ] && echo 0\n',
    "dnf": '#!/bin/bash\n[ -n "$MACHINE" ] || exit 9\ntouch /state/podman\n',
    "ss": '#!/bin/bash\n[ -n "$MACHINE" ] || exit 9\n[ ! -f /state/busy ] || echo "tcp LISTEN 0 1 0.0.0.0:443 0.0.0.0:* other"\n',
    "skopeo": '#!/bin/bash\n[ -z "$MACHINE" ] || exit 9\n[ "${!#}" = docker://docker.io/library/haproxy:3.0.8 ] && echo sha256:' + "c5" * 32 + "\n",
    "ip": """#!/bin/bash\necho '[{"ifname":"eth0"}]'\n""",
    "nc": f'#!/bin/bash\n[ "$4 $5" = "192.0.2.20 443" ] && [ -f /state/active-{FRONT}.service ] || exit 1\n[ -f /state/nofirewall ] || grep -qx "add-service={FRONT} zone=public" /state/firewall\n',
    "dig": '#!/bin/bash\n[ -f /state/active-bootwright-dnsserver-names.service ] && [[ "$*" == *"-p 53 @192.0.2.20 bastion-01.example.test A" ]] && sed -n "s/^host-record=bastion-01.example.test,//p" /' + SERVICES + "/DNSServer/names/dnsmasq.conf\n",
    "systemctl": '''#!/usr/bin/python3 -I
import os, pathlib, re, sys
assert os.environ.get("MACHINE"); state = pathlib.Path("/state")
if sys.argv[1] == "daemon-reload": (state/"loaded").write_text(" ".join(p.stem for p in pathlib.Path("/etc/containers/systemd").glob("*.container")))
elif sys.argv[1] == "restart":
    unit = sys.argv[2].removesuffix(".service"); text = pathlib.Path(f"/etc/containers/systemd/{unit}.container").read_text()
    assert unit in (state/"loaded").read_text().split() and (state/"podman").exists() and "@@" not in text and re.search(r"^Image=[a-z0-9./-]+@sha256:[0-9a-f]{64}$", text, re.M), text
    assert re.search(r"^Label=io.bootwright.owner=ctx-[0-9a-f]{32}/op-[0-9a-f]{32}$", text, re.M), text
    conf = pathlib.Path(re.search(r"^Volume=([^:]+):", text, re.M)[1]); assert conf.is_file() and (conf.parent/".owner").read_text().startswith("ctx-")
    (state/f"active-{unit}.service").write_text(conf.read_text())
elif sys.argv[1:] == ["is-active", "firewalld.service"]: sys.exit(4 if (state/"nofirewall").exists() else 0)
elif sys.argv[1] == "is-active": sys.exit(print("active") if (state/f"active-{sys.argv[2]}").exists() else 3)
''',
    "podman": '''#!/usr/bin/python3 -I
import os, pathlib, re, sys
assert os.environ.get("MACHINE") and pathlib.Path("/state/podman").exists()
if sys.argv[1] == "--version": sys.exit(print("podman version " + (pathlib.Path("/state/podman").read_text() or "5.6.0")))
if sys.argv[1] == "run":
    conf = sys.argv[sys.argv.index("--volume") + 1].partition(":")[0]; assert "frontend https" in pathlib.Path(conf).read_text() and any("@sha256:" in a for a in sys.argv)
else:
    text = pathlib.Path(f"/etc/containers/systemd/{sys.argv[-1]}.container").read_text()
    print(re.search(r"@(sha256:.*)", text)[1] if "ImageDigest" in sys.argv[3] else re.search(r"owner=(.*)", text)[1][:36])
''',
    "firewall-cmd": '''#!/usr/bin/python3 -I
import os, pathlib, sys
assert os.environ.get("MACHINE"); state = pathlib.Path("/state"); log, a = state/"firewall", [x[2:] for x in sys.argv[1:] if x != "--permanent"]; old = log.read_text().splitlines() if log.exists() else []
if a == ["state"]: sys.exit(print("not running", file=sys.stderr) or 252) if (state/"nofirewall").exists() else print("running")
elif (state/"nofirewall").exists(): sys.exit(252)
elif a == ["get-default-zone"]: print("public")
elif a[0].startswith("get-zone-of-interface="): assert a[0].endswith("=eth0"); sys.exit(print("no zone", file=sys.stderr) or 2) if (state/"nozone").exists() else print("public")
elif a[0].startswith("info-service="): sys.exit(0 if f"new-service={a[0][13:]}" in old else 101)
elif a[0].startswith("new-service") and a[0] in old: sys.exit(print("NAME_CONFLICT", file=sys.stderr) or 26)
else: log.write_text("\\n".join([*old, " ".join(sorted(a))]) + "\\n")
''',
}


# What "Reach it" does, for a shell that follows only another page.
REACH = """
BASTION_01_HOST_KEY=$(cut -d' ' -f1,2 /state/hostkey.pub)
machine "$BASTION_01" "$BASTION_01_USER" "$BASTION_01_ADDRESS" "$BASTION_01_PORT" MACHINE_KEY_SSH_PRIVATEKEY BASTION_01_HOST_KEY"""


def text(path):
    return (BOOK / f"{path}.md").read_text()


def section(page, *titles):
    """Only these parts of a page, and its beginning."""
    first, *rest = page.split("\n## ")
    return "\n## ".join([first, *(part for part in rest if part.split("\n")[0] in titles)])


def variables(folder=""):
    """The block that sets the variables: the only one of the start page that holds them."""
    [block] = [b for b in runbook.blocks(text(f"{folder}README")) if "ENVIRONMENT=" in b]
    return block


class Host:
    """One host of a person, one machine, and the keyring."""

    def __init__(self, top):
        self.top = top
        for name in ("bin", "state", "etc", "var", "home", "keys/Secret/machine-key"):
            (top / name).mkdir(parents=True)
        for name, body in SHIMS.items():
            (top / "bin" / name).write_text(body)
            (top / "bin" / name).chmod(0o755)
        for name in ("hostkey", "login"):
            subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", top / "state" / name], check=True)
        shutil.copy(top / "state/login", top / "keys/Secret/machine-key/ssh-privatekey")
        (top / "keys/id").write_text("ctx-" + "a1" * 16)
        (top / "etc/passwd").write_text("root:x:0:0::/:/bin/bash\n")

    def box(self, *command, home="home", tmp=()):
        places = [part for name, at in (("etc", "/etc"), ("var", "/var"), ("state", "/state"), ("keys", "/keys"), (home, "/home/me")) for part in ("--bind", self.top / name, at)]
        return ["bwrap", "--unshare-all", "--uid", "0", "--gid", "0", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib64", "/lib64", "--symlink", "usr/lib", "/lib", "--proc", "/proc",
                "--dev", "/dev", "--tmpfs", "/tmp", *places, "--ro-bind", self.top / "bin", "/shims", "--ro-bind", BOOK, "/book", "--clearenv", "--setenv", "HOME", "/home/me", "--setenv", "KEYRING", "/keys",
                "--setenv", "PATH", "/shims:/usr/bin:/usr/sbin", "--setenv", "TERM", "dumb", *command]

    def follow(self, *pages, folder="", home="home", before="", works=True):
        """Paste the variables and then each block, in a new shell. Gives what was printed and the number of blocks."""
        found = [block for page in pages for block in runbook.blocks(page)]
        script = f"set -u\ncd /book/{folder}\n{variables(folder)}{before}\n" + "".join(f"{{\n{block}}} || {{ echo 'stopped at block {n}' >&2; exit 91; }}\n" for n, block in enumerate(found, 1))
        ended = subprocess.run(self.box("bash", "-c", script + "exit 0", home=home), capture_output=True, text=True, timeout=60)
        assert ended.returncode == (0 if works else 91), (ended.returncode, ended.stdout[-600:], ended.stderr[-900:])
        assert all(b.startswith("page ") and b.endswith("echo ok\n") for b in found) and (not works or ended.stdout.count("ok\n") == len(found)), ended.stdout
        assert "PRIVATE KEY" not in ended.stdout + ended.stderr, "a secret is printed"
        return ended.stdout + ended.stderr, len(found)

    def paste(self, *pages):
        """The same in an interactive terminal, where a program could take the lines that come next."""
        pid, terminal = pty.fork()
        if not pid:
            command = [str(word) for word in self.box("bash", "--noprofile", "--norc", "-i")]
            os.execvp(command[0], command)
        said, end = "", time.monotonic() + 50

        def until(sign, times):
            nonlocal said
            while said.count(sign) < times:
                assert time.monotonic() < end and select.select([terminal], [], [], 20)[0], f"the terminal waits: {said[-900:]}"
                said += os.read(terminal, 65536).decode(errors="replace")
        blocks = [variables(), *(block for page in pages for block in runbook.blocks(page))]
        os.write(terminal, b"bind 'set enable-bracketed-paste off'; PS1='<ne''xt>'; PS2=; cd /book\n")
        until("<next>", 1)
        for count, block in enumerate(blocks, 2):
            for start in range(0, len(block), 1024):
                os.write(terminal, block[start:start + 1024].encode())
            until("<next>", count)
            assert re.search(r"^(ready|ok)\r?$", said.rsplit("<next>", 2)[1], re.M), (block, said[-900:])
        os.write(terminal, b"exit\n")
        os.waitpid(pid, 0)
        assert not (self.top / "state/swallowed").exists(), "a program took a line of the block"
        return len(blocks)

    def tree(self):
        return {str(p): p.read_bytes() for d in ("etc", "var", "state") for p in sorted((self.top / d).rglob("*")) if p.is_file()}


def main():
    golden = [line.split(" | ") for line in (EXAMPLE / "plan.golden").read_text().splitlines() if line and not line.startswith("#")]
    order = re.findall(r"^\| \d+ \| \[[^]]+\]\(build/(\S+)\.md\)", text("README"), re.M)
    steps = {line[0] for line in golden if not line[0].startswith("Secret/")}
    assert sorted(order) == sorted(steps) and all(line[2] not in steps or order.index(line[2]) < order.index(line[0]) for line in golden if line[0] in steps), "the pages are not the steps of the plan"
    pages = [text(f"build/{one}") for one in order]
    with tempfile.TemporaryDirectory(prefix="bw-follow-") as folder:
        host = Host(pathlib.Path(folder))
        state, top = host.top / "state", host.top
        # Before anything: a page does not work before the one that it needs, and a missing secret has a name.
        assert "no trusted host key of the machine: bastion-01" in host.follow(pages[1], works=False)[0]
        shutil.move(top / "keys/Secret", top / "away")
        said = host.follow(pages[0], works=False)[0]
        assert "no value for MACHINE_KEY_SSH_PRIVATEKEY" in said and "stop: first paste the block" in said and "ready\n" not in said, said
        shutil.move(top / "away", top / "keys/Secret")
        shutil.rmtree(top / "home")
        (top / "home").mkdir()
        # Everything in one shell, from the first page to the last one.
        (state / "nozone").touch()
        said, count = host.follow(*pages)
        fingerprint = subprocess.run(["ssh-keygen", "-l", "-f", state / "hostkey.pub"], capture_output=True, text=True, check=True).stdout.split()[1]
        assert fingerprint in said, "nobody can compare the host key"
        print(f"followed {len(pages)} pages in one shell: {count} blocks")
        built = (state / f"active-{FRONT}.service").read_text()
        assert "@@" not in built and "server target-2 192.0.2.32:8443 check" in built
        # Each page again, each in a new shell: nothing breaks and the result is the same.
        (state / "nozone").unlink()
        for page in pages:
            host.follow(page)
        assert (state / f"active-{FRONT}.service").read_text() == built
        print("followed each page again in a new shell")
        # Somebody else, with an empty folder and the same keyring: only what changes nothing.
        (top / "second").mkdir()
        was = host.tree()
        host.follow(*(section(page, "Reach it", "Check") for page in pages), home="second")
        assert host.tree() == was, "to look at the platform changed it"
        print("a second person reached everything, and nothing changed")
        # What must stop a person who only pastes.
        conf = top / SERVICES / "LoadBalancer/front/haproxy.cfg"
        good, front = conf.read_text(), text("build/LoadBalancer/front")
        conf.write_text(good + "#\n")
        assert "stopped at" in host.follow(section(front, "Check"), works=False)[0], "another configuration passes"
        conf.write_text(good)
        (top / "keys/id").write_text("ctx-" + "b2" * 16)
        assert "it must print" in host.follow(section(front, "Check"), works=False)[0], "the service of somebody else passes"
        was = host.tree()
        for page, change in ((front, ""), (text("build/DNSServer/names"), ""), (section(text("changes/0001/LoadBalancer/front"), "Do"), "changes/0001/")):
            said = host.follow(page, folder=change, before=REACH, works=False)[0]
            assert "it must print" in said and "stopped at block 1\n" in said, said
        assert host.tree() == was, "a page changed the service of somebody else"
        (top / "keys/id").write_text("ctx-" + "a1" * 16)
        # A connection that breaks during a question is no answer.
        for question in ("get-zone-of-interface", "is-active", "firewalld", "--info-service", "-e"):
            (state / "cut").write_text(question)
            assert "no answer (255)" in host.follow(front, works=False)[0], f"no answer to {question} counts as `no`"
        (state / "cut").unlink()
        (state / "podman").write_text("4.9.4")
        assert "does not fit" in host.follow(front, works=False)[0], "an old podman passes"
        (state / "podman").write_text("")
        active = (state / f"active-{FRONT}.service").rename(state / "off")
        (state / "busy").touch()
        assert "it must print" in host.follow(front, works=False)[0], "a port of somebody else passes"
        (state / "busy").unlink()
        active.rename(state / f"active-{FRONT}.service")
        print("each fault stops the page")
        # The change: the platform still has the former configuration.
        old = "".join(line for line in good.splitlines(True) if "192.0.2.32" not in line)
        conf.write_text(old)
        (state / f"active-{FRONT}.service").write_text(old)
        steps = re.findall(r"^\| \d+ \| \[[^]]+\]\((\S+)\.md\)", text("changes/0001/README"), re.M)
        assert not re.search(r"\]\(\.\./\.\./|build/", "".join(text(f"changes/0001/{one}") for one in ["README", *steps])), "a change needs what a later commit can rewrite"
        count = host.follow(*(text(f"changes/0001/{one}") for one in steps), folder="changes/0001/", home="second")[1]
        assert (state / f"active-{FRONT}.service").read_text() == built, "the change gives another state than `build/`"
        host.follow(section(text("changes/0001/LoadBalancer/front"), "Look first"), folder="changes/0001/", home="second", before="given BASTION_01_HOST_KEY", works=False)
        print(f"followed change 0001: {count} blocks, and the result is that of build/")
    with tempfile.TemporaryDirectory(prefix="bw-follow-") as folder:
        host = Host(pathlib.Path(folder))
        (host.top / "state/nofirewall").touch()
        count = host.paste(*pages)
        assert (host.top / f"state/active-{FRONT}.service").read_text() == built and not (host.top / "state/firewall").exists()
        print(f"pasted {count} blocks into a terminal, on a machine without a firewall")


main()
