"""The hardest flow as instructions: a cluster on physical hosts that starts from a medium. Each instruction fits the schema, the
writer takes it, and `bash` follows it with stand-ins. It shows that the contract is enough; it is no test of the products."""
import base64, importlib.util, json, pathlib, shutil, subprocess, sys, tempfile, yaml
from jsonschema import Draft202012Validator
ROOT = pathlib.Path(__file__).resolve().parents[2]; sys.path.insert(0, str(ROOT/"scripts")); import runbook
defs = yaml.safe_load((ROOT/"apis/core/interfaces/protocol.yaml").read_text())["$defs"]; schema = {"$defs": defs, "$ref": "#/$defs/Instruction"}
L = lambda path, **how: {"later": path, **how}
K, O = "KubernetesCluster/east", "outputs/KubernetesCluster/east"; MED, BMC = f"{O}/medium/file", "bmc-login"
CURL = ["curl", "--fail", "--silent", "--show-error", "--config", "login.curl", "--cacert", L("secrets/bmc-ca/ca.crt", **{"as": "file"})]
URL = "https://192.0.2.90/redfish/v1/Systems/1"
prepare = [
 {"text": "Write what the installer reads.", "file": {"path": "install/install-config.yaml", "content": {"parts": ["metadata:\n  name: east\npullSecret: ", L("secrets/pull/.dockerconfigjson", encode="json"), "\nadditionalTrustBundle: ", L("secrets/registry-ca/ca.crt", encode="json"), "\nsshKey: ", L("secrets/machine-key/ssh-publickey", encode="json"), "\n"]}}},
 {"text": "Build the boot medium. It removes the files that it read.", "run": ["openshift-install", "agent", "create", "image", "--dir", "install"]},
 {"text": "Keep the medium.", "run": ["cat", "install/agent.x86_64.iso"], "gives": "medium.file"},
 {"text": "Keep its digest.", "run": ["sha256sum", L(MED, **{"as": "file"})], "gives": "medium.id"},
 {"text": "Keep the login of the administrator.", "run": ["cat", "install/auth/kubeconfig"], "gives": "kubeconfig", "secret": True}]
publish = [{"text": "Choose a name that nobody can guess.", "run": ["openssl", "rand", "-hex", "16"], "gives": "path"},
 {"text": "Put the medium on the artifact server.", "machine": "services-01", "run": ["install", "-D", "-m", "0644", "/dev/stdin", {"parts": ["/srv/media/", L(f"{O}/path"), "/east.iso"]}], "input": L(MED)}]
boot = [{"text": "Write the login of the hardware controller.", "file": {"path": "login.curl", "content": {"parts": ['user = ', L(f"secrets/{BMC}/login", encode="json"), "\n"]}}},
 {"text": "Read the serial number of the host.", "run": [*CURL, "--output", "system.json", URL]},
 {"text": "Compare it with the declared one.", "run": ["jq", "--exit-status", '.SerialNumber == "S-1"', "system.json"], "expect": "It prints `true`. Otherwise stop: it is another host."},
 {"text": "Write which medium to insert.", "file": {"path": "insert.json", "content": {"parts": ['{"Image": "https://192.0.2.20/', L(f"{O}/path"), '/east.iso"}']}}},
 {"text": "Insert the medium and start the host from it.", "run": [*CURL, "--request", "POST", "--header", "Content-Type: application/json", "--data", "@insert.json", f"{URL}/VirtualMedia/1/Actions/VirtualMedia.InsertMedia"],
  "effect": {"class": "data-loss", "action": "Overwrite the first disk", "object": "Machine/east-01", "identity": {"serialNumber": "S-1"}}}]
act = [{"text": "Wait until the cluster is installed.", "run": ["openshift-install", "agent", "wait-for", "install-complete", "--dir", "install"], "until": {"every": "1s", "limit": "10s"}},
 {"text": "See that each host has joined.", "run": ["oc", "--kubeconfig", L(f"produced/{K}/kubeconfig", **{"as": "file"}), "get", "nodes"], "expect": "Each host is `Ready`."}]
hash_ = [{"text": "Work out the hash of the password.", "run": ["openssl", "passwd", "-6", "-stdin"], "input": L("secrets/root/password"), "gives": "rootHash", "secret": True},
 {"text": "Write it for the installer.", "file": {"path": "users", "content": {"parts": ["root:", L(f"produced/{K}/rootHash"), "\n"]}}}]
hand = [{"text": "Put a cable from the first port of `east-01` into the switch `sw-1`."}]
parts = [("Prepare", hash_ + prepare), ("Publish", publish), ("Start the hosts", hand + boot), ("Install", act)]
for _, group in parts:
    for one in group:
        e = next(Draft202012Validator(schema).iter_errors(one), None); assert not e, (one["text"], e.message)
for wrong in ({"run": ["x"]}, {"text": "a", "run": [], }, {"text": "a", "run": ["x"], "file": {"path": "p", "content": "c"}}, {"text": "a", "run": [{"later": "/etc/passwd"}]}, {"text": "a", "run": [{"later": "outputs/../../x"}]}, {"text": "a", "shell": "x"}):
    assert next(Draft202012Validator(schema).iter_errors(wrong), None), f"the schema takes {wrong}"
CERT = "-----BEGIN CERTIFICATE-----\nMIIB'\"\\\n-----END CERTIFICATE-----\n"; PULL = '{"auths": {"r.example.test": {"auth": "eA=="}}}'
bring = {"owner": "ctx-1\n", "operation": "op-1\n", "secrets/pull/.dockerconfigjson": PULL + "\n", "secrets/registry-ca/ca.crt": CERT, "secrets/machine-key/ssh-publickey": "ssh-ed25519 AAAA x\n", f"secrets/{BMC}/login": 'admin:p"w\\d\n', "secrets/bmc-ca/ca.crt": CERT, "secrets/root/password": "synthetic\n"}
with tempfile.TemporaryDirectory() as t:
    t = pathlib.Path(t); pages, run, tools = t/"pages", t/"run", t/"bin"; [d.mkdir() for d in (pages, run, tools)]; shutil.copy(ROOT/"scripts/env.sh", pages)
    iso = bytes(range(256)) * 4096
    (t/"iso").write_bytes(iso)
    for name, text in {
      "openshift-install": f'#!/bin/bash\n[ "$2 $3" = "create image" ] && {{ cp install/install-config.yaml {t}/seen.yaml; rm install/install-config.yaml; cp {t}/iso install/agent.x86_64.iso; mkdir -p install/auth; echo K > install/auth/kubeconfig; exit; }}\n[ -f {t}/booted ] && {{ [ -f {t}/second ] && exit; touch {t}/second; }}; exit 1\n',
      "curl": f'#!/bin/bash\ngrep -qF \'user = "admin:p\\"w\\\\d"\' login.curl || exit 9\ncase "$*" in *Insert*) cp insert.json {t}/booted;; *) echo \'{{"SerialNumber": "S-1"}}\' > system.json;; esac\n',
      "ssh": f'#!/bin/bash\ncd {t} && exec bash --posix -c "${{5//\\/srv/{str(t).replace("/", chr(92) + "/")}\\/srv}}"\n', "sudo": '#!/bin/bash\nshift; exec "$@"\n', "oc": '#!/bin/bash\n[ "$(cat "$2")" = K ] && echo Ready\n'}.items(): (tools/name).write_text(text); (tools/name).chmod(0o755)
    for path, text in bring.items(): (run/path).parent.mkdir(parents=True, exist_ok=True); (run/path).write_text(text)
    page = runbook.Page(K, "KubernetesCluster/east", set(bring), lambda g: f"{O}/{g.replace('.', '/')}")
    for title, group in parts: page.part(title, group)
    for n, text in page.files.items(): p = pages/"build"/K/n; p.parent.mkdir(parents=True, exist_ok=True); p.write_text(text)
    ended = runbook.follow(page.markdown(), pages, run, "KubernetesCluster", "east", {"PATH": f"{tools}:/usr/bin"}); assert ended.returncode == 0, ended.stderr
    seen = yaml.safe_load((t/"seen.yaml").read_text()); assert seen["pullSecret"] == PULL and seen["additionalTrustBundle"] == CERT.rstrip("\n"), seen
    medium = next((t/"srv/media").glob("*/east.iso")); assert medium.read_bytes() == iso; assert medium.parent.name in (t/"booted").read_text()
    text = page.markdown() + "".join(page.files.values()); assert not [v for v in ("synthetic", "eA==", "MIIB", 'p"w') if v in text], "a secret is in the page"
    assert page.byhand == [hand[0]["text"]] and "**This loses data:** Overwrite the first disk: Machine/east-01, serialNumber `S-1`" in text
    try: runbook.Page(K, "x", set(bring) | {f"produced/{K}/rootHash"}, str).part("Do", [{"text": "Bad.", "run": ["usermod", "--password", L(f"produced/{K}/rootHash"), "root"]}]); sys.exit("a derived secret is taken as a word")
    except runbook.Invalid: pass
    print("the cluster flow:", page.count, "instructions,", len(runbook.blocks(page.markdown())), "commands, all followed")
