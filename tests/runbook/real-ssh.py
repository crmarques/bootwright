"""Follow the page of a machine with the real `ssh`, `ssh-keyscan` and `sshd`, in a network of its own that reaches nothing. Only
`sudo`, `id` and the keyring are stand-ins."""
import getpass
import os
import pathlib
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

BOOK = ROOT / "apis/examples/existing-host/input-files/runbook"
PORT = "2222"
FAR = {  # `sudo` ends with 1 when it finds no program, as the real one
    "sudo": '#!/bin/bash\n[ "$1" = -n ] && shift\n[ "$1" = -- ] && shift\ncommand -v "$1" > /dev/null || exit 1\nROOT=1 exec "$@"\n',
    "id": '#!/bin/bash\n[ -n "$ROOT" ] && echo 0 || echo 1000\n'}
MORE = """
page build/Machine/bastion-01 BASTION_01 || exit 80
feed ~/data on "$BASTION_01" cat | cmp - ~/data || exit 81
said=$(on "$BASTION_01" printf '%s|' "it's" '$(id)' 'a "b"' '*' '') && [ "$said" = "it's|\\$(id)|a \\"b\\"|*||" ] || exit 82
answer 7 on "$BASTION_01" sh -c 'exit 7' && [ $ANSWER = no ] || exit 83
answer 1 on "$BASTION_01" no-such-program && exit 84
answer 1 on "$BASTION_01" sh -c 'kill -9 $$' && exit 85
answer 1 on "$BASTION_01" test -e / && [ $ANSWER = yes ] || exit 86
kill $FIRST; wait $FIRST
/usr/sbin/sshd -D -e -f ~/other.conf 2> /dev/null & sleep 0.5
answer 1 on "$BASTION_01" true && exit 87
echo sound
"""


def main():
    with tempfile.TemporaryDirectory(prefix="bw-ssh-") as folder:
        t = pathlib.Path(folder)
        for part in ("bin", "far", "memory", "keys/Secret/machine-key"):
            (t / part).mkdir(parents=True)
        for name, place, text in (*((name, "far", text) for name, text in FAR.items()), ("bootwright", "bin", runbook.KEYRING)):
            (t / place / name).write_text(text)
            (t / place / name).chmod(0o755)
        for name in ("host", "other", "login"):
            subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", t / name], check=True)
        for name in ("host", "other"):
            (t / f"{name}.conf").write_text(f"ListenAddress 127.0.0.1\nPort {PORT}\nHostKey {t}/{name}\nPidFile none\nAuthorizedKeysFile {t}/login.pub\nStrictModes no\nUsePAM no\nPasswordAuthentication no\nSetEnv PATH={t}/far:/usr/bin\n")
        (t / "keys/Secret/machine-key/ssh-privatekey").write_text((t / "login").read_text())
        (t / "keys/id").write_text("ctx-" + "a1" * 16)
        (t / "data").write_bytes(os.urandom(3_000_000))
        [start] = [b for b in runbook.blocks((BOOK / "README.md").read_text()) if "ENVIRONMENT=" in b]
        for old, new in (("BASTION_01_USER=automation ", f"BASTION_01_USER={getpass.getuser()} "), ("BASTION_01_ADDRESS=192.0.2.20 ", "BASTION_01_ADDRESS=127.0.0.1 "), ("BASTION_01_PORT=22 ", f"BASTION_01_PORT={PORT} ")):
            assert start.count(old) == 1, old
            start = start.replace(old, new)
        pages = runbook.blocks((BOOK / "build/Machine/bastion-01.md").read_text())
        script = f"/usr/sbin/sshd -D -e -f {t}/host.conf 2> /dev/null & FIRST=$!\nsleep 0.5\ncd {BOOK}\n{start}" + "".join(f"{{\n{block}}} || exit 9{n}\n" for n, block in enumerate(pages))
        env = {"HOME": str(t), "KEYRING": str(t / "keys"), "XDG_RUNTIME_DIR": str(t / "memory"), "PATH": f"{t}/bin:/usr/bin:/usr/sbin"}
        ended = subprocess.run(["bwrap", "--unshare-net", "--unshare-pid", "--die-with-parent", "--dev-bind", "/", "/", "--proc", "/proc", "--clearenv", *(word for pair in env.items() for word in ("--setenv", *pair)),
                                "bash", "-c", script + MORE], capture_output=True, text=True, timeout=60, stdin=subprocess.DEVNULL)
        assert ended.returncode == 0 and ended.stdout.endswith("sound\n"), (ended.returncode, ended.stdout[-600:], ended.stderr[-900:])
        shown = subprocess.run(["ssh-keygen", "-l", "-f", t / "host.pub"], capture_output=True, text=True, check=True).stdout.split()[1]
        assert shown in ended.stdout and not list((t / "memory").iterdir()), ended.stdout
        print(f"followed the page of the machine with the real ssh: {len(pages)} blocks")


main()
