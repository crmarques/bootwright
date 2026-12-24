"""Follow the runbook of `existing-host` in a sandbox, where stand-ins play the programs of the machine. It reaches nothing real."""
import json, pathlib, re, shutil, subprocess, sys, tempfile, yaml
ROOT = pathlib.Path(__file__).resolve().parents[2]; sys.path.insert(0, str(ROOT/"scripts")); import runbook
E = ROOT/"apis/examples/existing-host"; BOOK = E/"input-files/runbook"
SHIMS = {
 "ssh": '#!/bin/bash\n[ "$1 $3" = "-F --" ] || exit 9\ngrep -q "UserKnownHostsFile" "$2" && [ -s "$RUN/ssh/$4.known" ] && [ -s "$RUN/secrets/machine-key/ssh-privatekey" ] || { echo "ssh: no trust or key" >&2; exit 255; }\nexec bash --posix -c "$5"\n',
 "sudo": '#!/bin/bash\n[ "$1" = -- ] && shift\nMACHINE=1 exec "$@"\n',
 "ssh-keyscan": '#!/bin/bash\necho "192.0.2.20 $(cut -d" " -f1,2 /state/hostkey.pub)"\n',
 "id": '#!/bin/bash\necho 0\n', "dnf": '#!/bin/bash\n[ -n "$MACHINE" ] || exit 9\ntouch /state/podman\n', "ss": '#!/bin/bash\necho "Netid State Recv-Q Send-Q Local Peer Process"\n',
 "skopeo": '#!/bin/bash\n[ -z "$MACHINE" ] || exit 9\necho sha256:' + "c5" * 32 + '\n',
 "ip": '''#!/bin/bash\necho '[{"ifname":"eth0"}]'\n''', "nc": '#!/bin/bash\n[ -f /state/active-bootwright-loadbalancer-front.service ] && grep -qx "add-service=bootwright-loadbalancer-front zone=public" /state/firewall\n',
 "dig": '#!/bin/bash\n[ -f /state/active-bootwright-dnsserver-names.service ] && sed -n "s/^host-record=bastion-01.example.test,//p" /var/lib/bootwright-hosted/lab/services/DNSServer/names/dnsmasq.conf\n',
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
elif sys.argv[1] == "is-active": sys.exit(print("active") if (state/f"active-{sys.argv[2]}").exists() else 3)
''',
 "podman": '''#!/usr/bin/python3 -I
import os, pathlib, re, sys
assert os.environ.get("MACHINE") and pathlib.Path("/state/podman").exists()
if sys.argv[1] == "--version": sys.exit(print("podman version 5.6.0"))
if sys.argv[1] == "run":
    conf = sys.argv[sys.argv.index("--volume") + 1].partition(":")[0]; assert "frontend https" in pathlib.Path(conf).read_text() and any("@sha256:" in a for a in sys.argv)
else:
    text = pathlib.Path(f"/etc/containers/systemd/{sys.argv[-1]}.container").read_text()
    print(re.search(r"@(sha256:.*)", text)[1] if "ImageDigest" in sys.argv[3] else re.search(r"owner=(.*)", text)[1])
''',
 "firewall-cmd": '''#!/usr/bin/python3 -I
import os, pathlib, sys
if any("get-zone-of-interface" in x for x in sys.argv) and pathlib.Path("/state/nozone").exists(): print("no zone", file=sys.stderr); sys.exit(2)
assert os.environ.get("MACHINE"); log, a = pathlib.Path("/state/firewall"), [x[2:] for x in sys.argv[1:] if x != "--permanent"]; old = log.read_text().splitlines() if log.exists() else []
if a == ["state"]: print("running")
elif a == ["get-default-zone"]: print("public" if pathlib.Path("/state/nozone").exists() else "drop")
elif a[0].startswith("get-zone-of-interface="): print("public"); assert a[0].endswith("=eth0")
elif a[0] in old and a[0].startswith("new-service"): print("NAME_CONFLICT", file=sys.stderr); sys.exit(26)
else: log.write_text("\\n".join([*old, " ".join(sorted(a))]) + "\\n")
'''}
def main():
    with tempfile.TemporaryDirectory(prefix="bw-follow-") as t:
        t = pathlib.Path(t); [(t/d).mkdir() for d in ("bin", "state", "etc", "var", "run")]
        for n, text in SHIMS.items(): (t/"bin"/n).write_text(text); (t/"bin"/n).chmod(0o755)
        subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", t/"state/hostkey"], check=True); (t/"run/secrets/machine-key").mkdir(parents=True)
        subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", t/"run/secrets/machine-key/ssh-privatekey"], check=True)
        for name, letters in (("passwd", "root:x:0:0::/:/bin/bash\n"),): (t/"etc"/name).write_text(letters)
        def follow(lines, start="", run="run"):
            script = f"set -u\nexport RUN=/w/run HOME=/w/run\ncd /w/book/{start} && . ./env.sh\n" + lines
            box = ["bwrap", "--unshare-all", "--uid", "0", "--gid", "0", "--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib64", "/lib64", "--symlink", "usr/lib", "/lib", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
                   "--bind", t/"etc", "/etc", "--bind", t/"var", "/var", "--bind", t/"state", "/state", "--ro-bind", t/"bin", "/shims", "--ro-bind", BOOK, "/w/book", "--bind", t/run, "/w/run", "--clearenv", "--setenv", "PATH", "/shims:/usr/bin:/usr/sbin", "bash", "-c", script]
            return subprocess.run(box, capture_output=True, text=True, timeout=60)
        def page(path, parts=None, run="run"):
            kind, name = path.split("/")[-2:]; text = (BOOK/f"{path}.md").read_text(); start = "/".join(path.split("/")[:2]) if path.startswith("changes") else ""
            if start: text = text.replace("$PAGES", "$PAGES"); assert "build/" not in text and "](../" not in text, "a change needs what a later commit can rewrite"
            if parts: text = "\n## ".join(x for x in text.split("\n## ") if x.split("\n")[0] in parts)
            on = [": go on." in x or ", go on:" in x for x in re.split(r"^\d+\. ", text, flags=re.M) if "```sh" in x]; found = runbook.blocks(text); assert len(on) == len(found)
            ended = follow(f"files {kind}/{name}\n" + "".join(f"{{\n{b}}} || {{ echo {'went on' if ok else 'stopped'} at {n} >&2; {':' if ok else 'exit 91'}; }}\n" for n, (b, ok) in enumerate(zip(found, on), 1)), start, run)
            return ended, len(found)
        def tree(): return {str(p): p.read_bytes() for d in ("etc", "var", "state") for p in sorted((t/d).rglob("*")) if p.is_file()}
        start = [b for b in runbook.blocks((BOOK/"README.md").read_text()) if "export RUN" not in b]; (t/"state/nozone").touch()
        first = follow("\n".join(start)); assert first.returncode == 0, first.stderr
        early, _ = page("build/DNSServer/names"); assert early.returncode == 91 and "no trust or key" in early.stderr, "a page works before the one that it needs"
        golden = [l.split(" | ") for l in (E/"plan.golden").read_text().splitlines() if l and not l.startswith("#")]
        order = re.findall(r"^\| \d+ \| \[[^]]+\]\(build/(\S+)\.md\)", (BOOK/"README.md").read_text(), re.M)
        assert sorted(order) == sorted({l[0] for l in golden}) and all(l[2] == "-" or order.index(l[2]) < order.index(l[0]) for l in golden), "the pages are not the steps of the plan"
        before = BOOK/"build/LoadBalancer/front/haproxy.cfg"
        for one in order:
            ended, count = page(f"build/{one}"); assert ended.returncode == 0, (one, ended.stdout[-300:], ended.stderr[-500:]); print(f"followed {one}: {count} commands")
            assert "went on" not in ended.stderr or "no zone" in ended.stderr, ended.stderr
        (t/"state/nozone").unlink(); again, _ = page("build/LoadBalancer/front"); assert again.returncode == 0 and "NAME_CONFLICT" in again.stderr, again.stderr; print("followed again:", again.stderr.strip().replace("\n", ", "))
        # A second person gets the owner id and the secrets, and follows only what changes nothing.
        (t/"second/secrets").mkdir(parents=True); shutil.copytree(t/"run/secrets/machine-key", t/"second/secrets/machine-key"); shutil.copy(t/"run/owner", t/"second/owner"); shutil.copy(t/"run/operation", t/"second/operation"); was = tree()
        for one in order:
            ended, _ = page(f"build/{one}", ("Reach it", "Check"), "second"); assert ended.returncode == 0, (one, ended.stderr)
        assert tree() == was, "to fill a work folder changed the platform"
        assert all((t/"second"/x).read_text() == (t/"run"/x).read_text() for x in ("owner", "secrets/machine-key/ssh-publickey", "ssh/bastion-01.known", "outputs/DNSServer/names/endpoints")); print("a second person filled a work folder, and nothing changed")
        shutil.rmtree(t/"second/ssh")
        # The change: the platform still has the former configuration.
        conf = t/"var/lib/bootwright-hosted/lab/services/LoadBalancer/front/haproxy.cfg"; old = "".join(l for l in before.read_text().splitlines(True) if "192.0.2.32" not in l); conf.write_text(old); (t/"state/active-bootwright-loadbalancer-front.service").write_text(old)
        for one in re.findall(r"\]\((\S+)\.md\)", (BOOK/"changes/0001/README.md").read_text()):
            ended, count = page(f"changes/0001/{one}", None, "second"); assert ended.returncode == 0, (one, ended.stderr)
        assert (t/"state/active-bootwright-loadbalancer-front.service").read_text() == before.read_text(), "the change gives another state than `build/`"; print(f"followed change 0001: {count} commands, and the result is that of build/")
        print("the firewall:", *(t/"state/firewall").read_text().splitlines(), sep="\n  ")
main()
