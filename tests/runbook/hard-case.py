"""The hardest flow as instructions: a cluster on physical hosts that starts from a medium. Each instruction fits the schema, the
writer takes it, and `bash` follows it with stand-ins. It shows that the contract is enough; it is no test of the products."""
import pathlib
import shlex
import shutil
import sys
import tarfile
import tempfile

import yaml
from jsonschema import Draft202012Validator

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import runbook  # noqa: E402

SCHEMA = {"$defs": yaml.safe_load((ROOT / "apis/core/interfaces/protocol.yaml").read_text())["$defs"], "$ref": "#/$defs/Instruction"}
CLUSTER, FOUND, MADE = "KubernetesCluster/east", "outputs/KubernetesCluster/east", "produced/KubernetesCluster/east"
CERTIFICATE, PULL = "-----BEGIN CERTIFICATE-----\nMIIB'\"\\\n-----END CERTIFICATE-----", '{"auths": {"r.example.test": {"auth": "eA=="}}}'
SECRETS = {"secrets/pull/.dockerconfigjson": PULL, "secrets/registry-ca/ca.crt": CERTIFICATE, "secrets/machine-key/ssh-publickey": "ssh-ed25519 AAAA x",
           "secrets/bmc-login/login": 'admin:p"w\\d', "secrets/bmc-ca/ca.crt": CERTIFICATE, "secrets/root/password": "synthetic"}
KEPT = ("kubeconfig", "installer-state")  # what goes to the keyring
VALUES = {"name": "east", "controller": "https://192.0.2.90/redfish/v1/Systems/1", "media": "https://192.0.2.20", "media-folder": "/srv/media"}


def of(path, **how):
    return {"later": path, **how}


def value(name):
    return of(f"values/{name}")


def curl(*words):
    login = {"parts": ["user = ", of("secrets/bmc-login/login", encode="json"), "\n"]}
    return {"run": ["curl", "--fail", "--silent", "--show-error", "--config", "-", "--cacert", of("secrets/bmc-ca/ca.crt", **{"as": "file"}), *words], "input": login}


SETTINGS = {"parts": ["metadata:\n  name: ", value("name"), "\npullSecret: ", of("secrets/pull/.dockerconfigjson", encode="json"), "\nadditionalTrustBundle: ",
                      of("secrets/registry-ca/ca.crt", encode="json"), "\nsshKey: ", of("secrets/machine-key/ssh-publickey", encode="json"), "\n"]}
PREPARE = [
    {"title": "Work out the hash of the password", "do": [{"run": ["openssl", "passwd", "-6", "-stdin"], "input": of("secrets/root/password"), "gives": "rootHash", "secret": True},
                                                          {"file": {"path": "users", "content": {"parts": ["root:", of(f"{MADE}/rootHash"), "\n"]}}}]},
    {"title": "Build the boot medium", "about": "The installer removes the files that it read.",
     "do": [{"file": {"path": "install/install-config.yaml", "content": SETTINGS}},
            {"unless": ["test", "-f", "install/agent.x86_64.iso"], "saysNo": [1], "run": ["openshift-install", "agent", "create", "image", "--dir", "install"]},
            {"run": ["realpath", "install/agent.x86_64.iso"], "gives": "medium.file", "path": True, "secret": False},
            {"run": ["sha256sum", of(f"{FOUND}/medium/file", **{"as": "file"})], "gives": "medium.id", "secret": False}]},
    {"title": "Keep the login of the administrator", "do": [{"run": ["cat", "install/auth/kubeconfig"], "gives": "kubeconfig"}]},
    {"title": "Keep the folder of the installer", "do": [{"run": ["tar", "--create", "--file", "state.tar", "--directory", "install", "auth"]}, {"run": ["realpath", "state.tar"], "gives": "installer-state", "path": True}]}]
PUBLISH = [
    {"title": "Put the medium on the artifact server", "about": "In a folder with a name that nobody can guess.",
     "do": [{"run": ["openssl", "rand", "-hex", "16"], "gives": "path", "once": True},
            {"machine": "services-01", "run": ["install", "-D", "-m", "0644", "/dev/stdin", {"parts": [value("media-folder"), "/", of(f"{FOUND}/path"), "/east.iso"]}], "input": of(f"{FOUND}/medium/file")}]}]
BOOT = [
    {"title": "Put a cable into `east-01`", "about": "From its first port into the switch `sw-1`."},
    {"title": "See that it is the right host", "do": [curl("--output", "system.json", value("controller")), {"run": ["jq", "--raw-output", ".SerialNumber", "system.json"], "prints": value("serial-number")}]},
    {"title": "Start the host from the medium", "effect": {"class": "data-loss", "action": "Overwrite the first disk", "object": "Machine/east-01", "identity": {"serialNumber": "S-1"}},
     "do": [{"file": {"path": "insert.json", "content": {"parts": ['{"Image": "', value("media"), "/", of(f"{FOUND}/path"), '/east.iso"}\n']}}},
            curl("--request", "POST", "--header", "Content-Type: application/json", "--data", "@insert.json", {"parts": [value("controller"), "/VirtualMedia/1/Actions/VirtualMedia.InsertMedia"]})]}]
INSTALL = [
    {"title": "Wait until the cluster is installed", "do": [{"run": ["openshift-install", "agent", "wait-for", "install-complete", "--dir", "install"], "until": {"every": "1s", "limit": "10s"}}]},
    {"title": "See that each host has joined", "do": [{"run": ["oc", "--kubeconfig", of(f"{MADE}/kubeconfig/kubeconfig", **{"as": "file"}), "get", "nodes"], "matches": "Ready"}]}]
PARTS = [("Prepare", PREPARE), ("Publish", PUBLISH), ("Start the hosts", BOOT), ("Install", INSTALL)]
WRONG = [
    {"do": [{"run": ["x"]}]}, {"title": "a", "do": []}, {"title": "a", "do": [{"run": []}]}, {"title": "a\nb"}, {"title": "a", "when": {"run": ["x"]}},
    {"title": "a", "do": [{"run": ["x"], "file": {"path": "p", "content": "c"}}]}, {"title": "a", "do": [{"run": [of("/etc/passwd")]}]}, {"title": "a", "do": [{"run": [of("outputs/../../x")]}]},
    {"title": "a", "do": [{"shell": "x"}]}, {"title": "a", "do": [{"run": ["x"], "secret": True}]}, {"title": "a", "do": [{"run": ["x"], "gives": "y", "unless": ["z"], "saysNo": [1]}]},
    {"title": "a", "when": {"run": ["x"]}, "do": [{"run": ["x"]}]}, {"title": "a", "do": [{"run": ["x"], "unless": ["y"]}]}, {"title": "a", "do": [{"run": ["x"], "or": ["y"]}]},
    *({"title": "a", "do": [{"run": ["x"], "unless": ["y"], "saysNo": no}]} for no in ([], [0], [126], [127], [255], "x", 1))]


def tools(t):
    """The stand-ins. The one of `ssh` is on the same host, below `t`."""
    return {
        "openshift-install": f'#!/bin/bash\n[ "$2 $3" = "create image" ] && {{ cp install/install-config.yaml {t}/seen.yaml; rm install/install-config.yaml; cp {t}/iso install/agent.x86_64.iso; mkdir -p install/auth; echo K > install/auth/kubeconfig; exit; }}\n'
                             f"[ -f {t}/booted ] && {{ [ -f {t}/second ] && exit; touch {t}/second; }}; exit 1\n",
        "curl": f'#!/bin/bash\n[ "$(cat)" = \'user = "admin:p\\"w\\\\d"\' ] || exit 9\ncase "$*" in *Insert*) cp insert.json {t}/booted;; *) echo \'{{"SerialNumber": "S-1"}}\' > system.json;; esac\n',
        "ssh": '#!/bin/bash\n[ "$3" = -- ] && exec bash --posix -c "$5"\n', "sudo": '#!/bin/bash\nshift; [ "$1" != -- ] || shift; exec "$@"\n', "oc": '#!/bin/bash\n[ "$(cat "$2")" = K ] && echo Ready\n', "bootwright": runbook.KEYRING}


def main():
    check = Draft202012Validator(SCHEMA)
    for title, group in PARTS:
        for one in group:
            error = next(check.iter_errors(one), None)
            assert not error, (title, one["title"], error.message)
    for wrong in WRONG:
        assert next(check.iter_errors(wrong), None), f"the schema takes {wrong}"
    with tempfile.TemporaryDirectory(prefix="bw-hard-") as folder:
        t = pathlib.Path(folder)
        pages, keys, memory = t / "pages", t / "keys", t / "memory"
        for place in (pages / "build" / CLUSTER, keys, memory, t / "work", t / "bin"):
            place.mkdir(parents=True)
        shutil.copy(ROOT / "scripts/functions.sh", pages)
        (t / "iso").write_bytes(bytes(range(256)) * 4096)
        for name, text in tools(t).items():
            (t / "bin" / name).write_text(text)
            (t / "bin" / name).chmod(0o755)
        for path, text in SECRETS.items():
            _, name, part = path.split("/")
            (keys / "Secret" / name).mkdir(parents=True, exist_ok=True)
            (keys / "Secret" / name / part).write_text(text)
        page = runbook.Page(CLUSTER, CLUSTER, set(SECRETS), lambda gives: f"{MADE}/{gives}/{gives}" if gives in KEPT else f"{MADE}/{gives}" if gives == "rootHash" else f"{FOUND}/{gives.replace('.', '/')}",
                            whole=lambda path: (["--of", CLUSTER], {path.rpartition("/")[2]: path}) if path.rpartition("/")[2] in KEPT else None)
        values = {name: {"text": name, "value": str(t / "srv/media") if name == "media-folder" else text} for name, text in VALUES.items()} | {"serial-number": {"text": "What proves the host", "value": "S-1"}}
        for title, group in PARTS:
            page.part(title, group, values)
        for name, text in page.files.items():
            (pages / "build" / CLUSTER / name).write_text(text)
        written = page.markdown() + "".join(page.files.values())
        names = page.names
        assert names.stable, names.of
        lines = [runbook.fetch(names, path) for path in list(names.of) if path in SECRETS] + [runbook.fetch(names, f"{MADE}/{one}/{one}", paths=[f"{MADE}/{one}/{one}"] if one == "installer-state" else []) for one in KEPT]
        assert names.stable, names.of
        start = "\n".join([runbook.assign(names, page.values), *lines, f"OWNER=ctx-{'0' * 32} SERVICES_01=services-01 KEY=k HOST_KEY='ssh-ed25519 AAAA'", 'machine "$SERVICES_01" root 192.0.2.20 22 KEY HOST_KEY', runbook.load([page])])
        env = {"PATH": f"{t}/bin:/usr/bin", "KEYRING": str(keys), "XDG_RUNTIME_DIR": str(memory)}
        for _ in range(2):  # and once more, in a new shell
            ended = runbook.follow(page.markdown(), pages, t / "work", env, start)
            assert ended.returncode == 0, ended.stderr
        # In a new shell, the archive is a private file again, with the same bytes.
        look = 'cmp "$EAST_INSTALLER_STATE" "$KEYRING/KubernetesCluster/east/installer-state" && stat --format %a "$EAST_INSTALLER_STATE"\n'
        ended = runbook.follow(f"```sh\npage build/{CLUSTER} EAST_INSTALLER_STATE &&\n{look}```\n", pages, t / "work", env, start)
        assert ended.returncode == 0 and ended.stdout == "600\n", ended.stderr
        seen = yaml.safe_load((t / "seen.yaml").read_text())
        assert seen["pullSecret"] == PULL and seen["additionalTrustBundle"] == CERTIFICATE and seen["metadata"]["name"] == "east", seen
        [medium] = (t / "srv/media").glob("*/east.iso")
        assert medium.read_bytes() == (t / "iso").read_bytes() and medium.parent.name in (t / "booted").read_text()
        assert tarfile.open(keys / CLUSTER / "installer-state").getnames() == ["auth", "auth/kubeconfig"]
        assert (keys / CLUSTER / "kubeconfig").read_text() == "K" and not list(memory.iterdir())
        assert not [text for text in ("synthetic", "eA==", "MIIB", 'p"w', "192.0.2.", "S-1") if text in written], "a value is in the page"
        assert page.byhand == ["Put a cable into `east-01`"] and "> **This loses data.** Overwrite the first disk: Machine/east-01. The right one has the value of `$EAST_SERIAL_NUMBER`." in written
        spoilt = [{"title": "Bad", "do": [{"run": ["usermod", "--password", of(f"{MADE}/rootHash"), "root"]}]}]
        try:
            runbook.Page(CLUSTER, "x", {f"{MADE}/rootHash"}, str).part("Do", spoilt)
            sys.exit("a derived secret is taken as a word")
        except runbook.Invalid:
            pass
        assert shlex.split(start)
        print("the cluster flow:", page.count, "instructions,", len(runbook.blocks(page.markdown())), "blocks, all followed twice")


main()
