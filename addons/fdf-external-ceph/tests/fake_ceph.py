"""A Ceph host in a folder: `cephadm`, `getent`, and the script of the vendor in the form of Rook 4.22.

`state` is the Ceph cluster, and says what goes wrong. The programs log each command in `state["calls"]`.
"""

import configparser
import json
import os
import pathlib
import sys

FSID = "11111111-2222-3333-4444-555555555555"
AUTHORITY = "-----BEGIN CERTIFICATE-----\nmonitoring\n-----END CERTIFICATE-----\n"
PROGRAM = """#!%s
import sys
sys.dont_write_bytecode = True
sys.path.insert(0, %r)
import fake_ceph
fake_ceph.%s(%r, sys.argv[1:])
"""
# It prints the whole result with every key, and ends with 0 after most errors, like the real one.
SCRIPT = """
import sys
sys.dont_write_bytecode = True
sys.path.insert(0, %r)
import fake_ceph
fake_ceph.vendor(%r, sys.argv[1:])
"""


class Host:
    def __init__(self, folder):
        self.file = pathlib.Path(folder, "state")
        self.write(calls=[], folders=[], marks={}, monitoring="http://192.0.2.31:9283/", names=["s3.example.com"], wrong="", ciphers=["aes", "aes256k"],
                   fsid=FSID, auth={"client.admin": "AQadminadminadmin==", "mgr.store-01.abcdef": "AQmgrmgrmgr==", "osd.0": "AQosdosdosd=="})
        here = str(pathlib.Path(__file__).resolve().parent)
        for name in ("cephadm", "getent"):
            program = pathlib.Path(folder, name)
            program.write_text(PROGRAM % (sys.executable, here, name, str(self.file)))
            program.chmod(0o755)
        self.script = SCRIPT % (here, str(self.file))

    def read(self):
        return json.loads(self.file.read_text())

    def write(self, **values):
        self.file.write_text(json.dumps(dict(self.read() if self.file.exists() else {}, **values)))


def getent(file, words):
    assert words[0] == "ahosts"
    sys.exit(0 if words[1] in json.loads(pathlib.Path(file).read_text())["names"] else 2)


def cephadm(file, words):
    state = json.loads(pathlib.Path(file).read_text())
    split = words.index("--")
    options, words = words[:split], words[split + 1:]
    assert options[:3] == ["shell", "--fsid", FSID], options
    state["calls"].append(" ".join(words))
    print("Inferring config /var/lib/ceph/%s/config/ceph.conf" % FSID, file=sys.stderr)
    if words[0] != "ceph":
        folder, place, flag = options[options.index("--mount") + 1].split(":")
        assert (place, flag) == ("/mnt/export", "z") and os.stat(folder).st_mode & 0o077 == 0
        state["folders"].append(folder)
        state["trust"] = {name: pathlib.Path(folder, name).read_text() for name in os.listdir(folder) if name.endswith(".crt")}
        pathlib.Path(file).write_text(json.dumps(state))
        words = [word.replace(place, folder) for word in words]
        os.execvp(words[0], words)
    asked = " ".join(words[1:]).replace(" --format json", "")
    if asked in state.get("refuses", []):
        sys.exit("Error EACCES: access denied %s" % (state["auth"] if words[1] == "auth" else ""))
    if asked == "mon dump":
        # Seen on version 20. Older ones do not name the ciphers.
        ciphers = {"auth_allowed_ciphers": [{"name": name, "value": number} for number, name in enumerate(state["ciphers"], 1)]}
        print(json.dumps(dict({"epoch": 3, "fsid": state["fsid"], "mons": []}, **ciphers if state["ciphers"] else {})))
    elif asked == "mgr services":
        print(json.dumps({"prometheus": state["monitoring"]} if state["monitoring"] else {}))
    elif asked == "auth ls":
        print("\n" + json.dumps({"auth_dump": [{"entity": name, "key": key, "caps": {}} for name, key in state["auth"].items()]}))
    elif asked == "config-key dump owner/CephUser/":
        print(json.dumps(state["marks"]))
    elif words[1:3] == ["config-key", "set"]:
        state["marks"][words[3]] = words[4]
        print("set " + words[3])
    elif asked == "orch certmgr cert get cephadm_root_ca_cert":
        print(AUTHORITY)
    else:
        sys.exit("Error EINVAL: invalid command")
    pathlib.Path(file).write_text(json.dumps(state))


def vendor(file, words):
    given = dict(word[2:].partition("=")[::2] for word in words)
    if "config-file" in given:
        last = configparser.ConfigParser()
        last.read_string(pathlib.Path(given["config-file"]).read_text().replace("/mnt/export", os.path.dirname(given["config-file"])))
        given = dict(last["Configurations"], **given)
    state = json.loads(pathlib.Path(file).read_text())
    wrong, cluster, pool, filesystem = state["wrong"], given["k8s-cluster-name"], given["rbd-data-pool-name"], given["cephfs-filesystem-name"]
    # What it dialled, and with which authority.
    state["dialled"] = [state["monitoring"], os.environ.get("REQUESTS_CA_BUNDLE") and pathlib.Path(os.environ["REQUESTS_CA_BUNDLE"]).read_text()]

    def user(name):
        kind = {"": "AQ", "aes": "AQ", "aes256k": "Ag"}[given.get("cephx-key-type", "")]
        return state["auth"].setdefault(name, "%skey-of-%s==" % (kind, name.replace(".", "-")))

    checker = given["run-as-user"]
    if "upgrade" in given:
        # It gives no result. Without this option it would add the rights on every pool.
        assert given["restricted-auth-permission"] == "true"
        there = checker in state["auth"]
        state["upgraded"] = state.get("upgraded", []) + [checker] * there
        print("Updated user %s successfully." % checker if there else "user %s not found for upgrading." % checker)
        pathlib.Path(file).write_text(json.dumps(state))
        return
    # Each renewal makes new volume users with the next number. That of the operator gets it only in the result.
    first = "client.csi-rbd-node-%s-%s" % (cluster, pool)
    number = max([int(name[len(first) + 1:] or 0) for name in state["auth"] if (name + ".").startswith(first + ".")], default=0)
    number += "cephx-key-rotate" in given
    suffix = ".%d" % number if number else ""
    # The real one runs in the container and knows no other folder.
    line = "[Configurations]\n" + "".join("%s = %s\n" % (name, value.replace(os.path.dirname(given["output"]), "/mnt/export"))
                                         for name, value in given.items() if name not in ("config-file", "cephx-key-rotate"))
    result = [
        {"name": "external-cluster-user-command", "kind": "ConfigMap", "data": {"args": '"%s"' % line}},
        {"name": "rook-ceph-mon-endpoints", "kind": "ConfigMap", "data": {"data": "store-01=192.0.2.31:3300", "maxMonId": "0", "mapping": "{}"}},
        {"name": "rook-ceph-mon", "kind": "Secret", "data": {"admin-secret": "admin-secret", "fsid": FSID, "mon-secret": "mon-secret"}},
        {"name": "rook-ceph-operator-creds", "kind": "Secret", "data": {"userID": checker + suffix, "userKey": user(checker)}},
        {"name": "monitoring-endpoint", "kind": "CephCluster", "data": {"MonitoringEndpoint": "192.0.2.31,192.0.2.32", "MonitoringPort": "9283"}}]
    names = {}
    for kind, role, thing in (("rbd", "node", pool), ("rbd", "provisioner", pool), ("cephfs", "provisioner", filesystem), ("cephfs", "node", filesystem)):
        name = names[kind, role] = "csi-%s-%s-%s-%s" % (kind, role, cluster, thing)
        fields = ("adminID", "adminKey") if kind == "cephfs" and wrong == "older" else ("userID", "userKey")
        result.append({"name": "rook-" + name, "kind": "Secret", "data": dict(zip(fields, (name + suffix, user("client." + name + suffix))))})
    result.append({"name": "rook-ceph-dashboard-link", "kind": "Secret",
                   "data": {"userID": "ceph-dashboard-link", "userKey": "https://192.0.2.31:8443/"}})
    for name, kind, data in (("ceph-rbd", "rbd", {"pool": pool}), ("cephfs", "cephfs", {"fsName": filesystem, "pool": filesystem + "-data"})):
        result.append({"name": name, "kind": "StorageClass", "data": dict(data, **{
            "csi.storage.k8s.io/provisioner-secret-name": "rook-" + names[kind, "provisioner"],
            "csi.storage.k8s.io/controller-expand-secret-name": "rook-" + names[kind, "provisioner"],
            "csi.storage.k8s.io/node-stage-secret-name": "rook-" + names[kind, "node"]})})
    pathlib.Path(file).write_text(json.dumps(state))
    if "rgw-endpoint" in given and wrong == "gateway":
        sys.stderr.write("unable to connect to endpoint: %s, failed error: timed out" % given["rgw-endpoint"])
    elif "rgw-endpoint" in given:
        result += [{"name": "ceph-rgw", "kind": "StorageClass", "data": {"endpoint": given["rgw-endpoint"], "poolPrefix": given["rgw-pool-prefix"]}},
                   {"name": "rgw-admin-ops-user", "kind": "Secret", "data": {"accessKey": "GATEWAYACCESS", "secretKey": "gateway-secret-key"}}]
    if "rgw-tls-cert-path" in given:
        result.append({"name": "ceph-rgw-tls-cert", "kind": "Secret", "data": {"cert": pathlib.Path(given["rgw-tls-cert-path"]).read_text().rstrip()}})
    if wrong == "stops":
        print("Execution Failed: Invalid csi ceph user name found in the auth ls output: '%s'" % state["auth"])
        sys.exit("ExecutionFailureException: %s" % state["auth"])
    if wrong == "error":
        print("KeyError: 'key' %s" % state["auth"])
        return
    if wrong.startswith("without "):
        result = [one for one in result if one["name"] != wrong[8:]]
    for one in result:
        for field, value in state.get("change", {}).get(one["name"], {}).items():
            one["data"][field] = value
    text = json.dumps(result) + "\n"
    print("WARNING: Multiple data pools detected\n" + text)
    pathlib.Path(given["output"]).write_text(text if wrong != "half" else text[:200])
