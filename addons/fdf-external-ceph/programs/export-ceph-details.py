"""Makes the Ceph users of one cluster with the script of the installed operator, and gives its result as `details`.

The script runs as root on a host of the Ceph cluster. What it prints holds keys, also when it fails. So nothing of its
output is logged or shown: only known phrases of it are looked for. The rules are in specs/addons/data-foundation.md.
There is no `remove`, because the volumes of applications need the users (DATA-FOUNDATION-22).
"""

import base64
import binascii
import fcntl
import json
import os

from bootwright import kube, run, ssh, unit
from bootwright.call import Failure, NoAnswer, write_private

NAMESPACE, CONFIG_MAP = "openshift-storage", "rook-ceph-external-cluster-script-config"
REFUSED, INCOMPLETE = "data-foundation.refused", "data-foundation.incomplete"
# Entries of `ceph config-key`, one per user.
OWNER = "owner/CephUser/"
# Each type of key with the first characters of its keys.
KEY_TYPES = {"aes": "AQ", "aes256k": "Ag"}
SECRET = "csi.storage.k8s.io/%s-secret-%s"
MOUNT = "/mnt/export"
# This folder is on every host. The program and the page lock the same one (DATA-FOUNDATION-20).
LOCK = "/run/lock"
PHRASES = (
    ("unable to connect to endpoint", "an address of the monitoring or of the gateway did not answer with status 200"),
    ("Conversion of host", "the host cannot resolve the name of a Ceph manager"),
    ("equal to the ceph cluster fsid", "the gateway belongs to another Ceph cluster"),
    ("does not exist", "a pool does not exist"))
# For a person. The commands run on the Ceph host, and the checks on the host of the person.
USERS_BY_HAND = """
host="%(host)s"
fsid="%(fsid)s"
mark="%(mark)s"
users=(
  %(users)s
)
ceph() { on "$host" cephadm shell --fsid "$fsid" -- ceph "$@"; }
pool="%(pool)s"
others="%(filesystem)s %(cluster)s"
[[ $pool != *[._]* && $others != *.* ]] ||
  stop 'The script of the operator cuts a name at a dot, and that of a pool also at an underscore.'
ceph mon dump --format json > "$FILES/monitors"
jq -e --arg id "$fsid" '.fsid == $id' "$FILES/monitors" || stop 'This host belongs to another Ceph cluster.'
%(more)sceph mgr services --format json > "$FILES/services"
jq -e .prometheus "$FILES/services" || stop 'The manager module prometheus of Ceph does not run.'

ceph auth ls --format json > "$FILES/users" 2> "$FILES/why" ||
  stop 'Ceph does not list its users. What it says can hold keys, so it is not shown.'
renewed=$(jq -r --arg node "client.csi-rbd-node-%(cluster)s-$pool" '[.auth_dump[].entity
  | select(ltrimstr("client.") | contains("."))
  | select(startswith($node) or (sub("[.][^.]*$"; "") | IN($ARGS.positional[])))] | join(" ")' \\
  "$FILES/users" --args "${users[@]}")
[ -z "$renewed" ] || stop "Ceph has new keys for $renewed, and the script would give the old ones."
ceph config-key dump owner/CephUser/ --format json > "$FILES/marks"
for user in "${users[@]}"; do
  there=$(jq --arg user "$user" '[.auth_dump[] | select(.entity == $user)] | length' "$FILES/users")
  owner=$(jq -r --arg name "owner/CephUser/$user" '.[$name] // "nobody"' "$FILES/marks")
  [ "$there" = 0 ] || [ "$owner" = "$mark" ] ||
    stop "The Ceph user $user belongs to somebody else."
done
for user in "${users[@]}"; do
  ceph config-key set "owner/CephUser/$user" "$mark"
done
"""
KEY_TYPE_BY_HAND = """jq -e --arg type "%s" \\
  '[.auth_allowed_ciphers[]?.name] | if . == [] then ["aes"] else . end | index($type) != null' \\
  "$FILES/monitors" || stop 'The Ceph monitors do not allow keys of the declared type.'
"""
GATEWAY_BY_HAND = """on "$host" getent ahosts "%s" || stop 'The Ceph host does not resolve the name of the gateway.'
"""
EXPORT_BY_HAND = """
host="%(host)s"
fsid="%(fsid)s"
users=(
  %(users)s
)
ceph() { on "$host" cephadm shell --fsid "$fsid" -- ceph "$@"; }
known() {
  grep -o %(phrases)s \\
    "$FILES/said" || echo nothing
}
kubectl --kubeconfig "%(kubeconfig)s" get configmap rook-ceph-external-cluster-script-config \\
  --namespace openshift-storage --output jsonpath='{.data.script}' | base64 --decode > "$FILES/exporter.py"
[ -s "$FILES/exporter.py" ] || stop 'The ConfigMap holds no script of the operator.'

folder=$(on "$host" mktemp --directory --tmpdir=/dev/shm)
finally on "$host" rm -r -- "$folder"
on "$host" tee "$folder/exporter.py" < "$FILES/exporter.py" > "$FILES/copied"
%(trust)smonitoring=$(ceph mgr services --format json | jq -er .prometheus)
environment=(env)
if [[ $monitoring == https://* ]]; then
  ceph orch certmgr cert get cephadm_root_ca_cert > "$FILES/monitoring-ca.crt"
  on "$host" tee "$folder/monitoring-ca.crt" < "$FILES/monitoring-ca.crt" > "$FILES/copied"
  environment+=(REQUESTS_CA_BUNDLE=/mnt/export/monitoring-ca.crt)
fi

options=(
  %(options)s
)
on "$host" flock %(lock)s cephadm shell --fsid "$fsid" --mount "$folder:/mnt/export:z" -- \\
  "${environment[@]}" python3 /mnt/export/exporter.py "${options[@]}" \\
  --format=json --output=/mnt/export/details.json > "$FILES/said" 2>&1 ||
  stop "The script failed. Its words can hold keys, so here is only what is known to hold none: $(known)"
on "$host" cat "$folder/details.json" > "$FILES/details.json" ||
  stop "The script gave no result. Here is only what is known to hold no key: $(known)"
jq --arg pool "%(pool)s" --arg filesystem "%(filesystem)s" %(arguments)s\\
  --from-file "$FILES/result.jq" "$FILES/details.json" --args "${users[@]}" \\
  > "%(details)s" 2> "$FILES/why" ||
  stop "$(grep -o 'The result does not have.*' "$FILES/why" || echo 'The result has another form.')" \\
    "The script says: $(known)"
"""
RESULT_BY_HAND = """def given: . != null and . != "";
. as $all | (map({(.name): .data}) | add) as $data
| [.[] | select(.name != "rook-ceph-dashboard-link") | .data | select(.userID // .adminID)
    | {name: ("client." + (.userID // .adminID | ltrimstr("client."))),
       key: (.userKey // .adminKey // "")}] as $users
| "csi.storage.k8s.io/provisioner-secret-name" as $secret
| "csi.storage.k8s.io/controller-publish-secret-" as $publish
| {
    "a monitor with an address": ($data["rook-ceph-mon-endpoints"].data // "" | test("=.")),
    "the address of the monitoring":
      ($data["monitoring-endpoint"] | (.MonitoringEndpoint | given) and (.MonitoringPort | given)),
    "exactly the users of this cluster": ([$users[].name] | unique == ($ARGS.positional | unique)),
    "a key for each user, of the declared type":
      all($users[].key; . != "" and startswith(%s)),
    "the storage class of the pool": ($data["ceph-rbd"].pool == $pool),
    "the storage class of the file system": ($data.cephfs.fsName == $filesystem),
    "a Secret for each storage class":
      all($data["ceph-rbd"], $data.cephfs; $data[.[$secret] // ""] != null),
%s
  } | [to_entries[] | select(.value | not).key] as $missing
| if $missing != [] then error("The result does not have " + ($missing | join(", ")))
  else ([$ARGS.positional[] | select(startswith("client.csi-")) | "rook-" + ltrimstr("client.")
      | {(.): (split("-")[:4] | join("-"))}] | add) as $names
  | $all | map(.name |= ($names[.] // .) | if .name == "ceph-rbd" or .name == "cephfs"
    then .data |= ({($publish + "name"): .[$secret], ($publish + "namespace"): "openshift-storage"} + .
      | with_entries(if .key | endswith("-secret-name") then .value |= ($names[.] // .) else . end))
    else . end)
  end
"""
WITH_GATEWAY = """    "the declared gateway": ($data["ceph-rgw"] | .endpoint == $endpoint and .poolPrefix == $zone),
    "the keys of its user": ($data["rgw-admin-ops-user"] | (.accessKey | given) and (.secretKey | given)),
    "its certificate, or none without TLS": ($data["ceph-rgw-tls-cert"].cert | given == %s)"""
WITHOUT_GATEWAY = """    "no gateway, because none is declared":
      ([$data["ceph-rgw", "rgw-admin-ops-user", "ceph-rgw-tls-cert"]] | all(. == null))"""


def program(call):
    wanted, hosts = declared(call), admins(call)
    refuse(problems(call, wanted))
    source = script(kube.Cluster(call, call.inputs["cluster"]["kubeconfig"]))
    host = chosen(map(call.host, hosts), wanted["fsid"])
    call.step("Running the script of the operator on %s, after any other export there" % host.name)
    found = host.program(export, {"source": source, "mark": call.mark, "wanted": wanted})
    call.output_secret("details", {"details": checked(found, wanted)})


# On the controller, before.

def chosen(hosts, fsid):
    """The first host that answers and has the login of the Ceph cluster. When none has it, the first that answers says
    what is wrong."""
    others, silent = [], []
    for host in hosts:
        try:
            if host.program(has_login, {"fsid": fsid}, timeout=120, reads=True):
                return host
            others.append(host)
        except (ssh.NotConnected, ssh.Lost) as error:
            silent.append(str(error))
    if not others:
        raise NoAnswer(" ".join(silent))
    return others[0]


def declared(call):
    """What the export needs, from the input alone."""
    names, cluster = call.inputs["objects"], call.inputs["target"].partition("/")[2]
    ceph, pool, filesystem = (call.objects[names[name]] for name in ("storageCluster", "rbdPool", "filesystem"))
    gateway = call.objects[names["objectGateway"]] if names.get("objectGateway") else None
    rbd, cephfs, config = pool["facts"]["nativeName"], filesystem["facts"]["name"], gateway and gateway["spec"]["config"]
    # Each volume user, and what its Secret is called on every cluster (DATA-FOUNDATION-23).
    volumes = {"csi-%s-%s-%s-%s" % (kind, role, cluster, name): "csi-%s-%s" % (kind, role)
               for kind, name in (("rbd", rbd), ("cephfs", cephfs)) for role in ("node", "provisioner")}
    return {"fsid": ceph["facts"]["clusterID"], "cluster": cluster, "pool": rbd, "filesystem": cephfs,
            "users": ["client.healthchecker-" + cluster] + ["client." + name for name in volumes],
            "secrets": {"rook-" + name: "rook-" + short for name, short in volumes.items()},
            "keyType": call.inputs["values"].get("cephxKeyType"),
            "trust": call.secret("gatewayTrust") if "gatewayTrust" in call.secrets else None,
            "gateway": gateway and {
                "name": gateway["facts"]["endpoint"], "port": gateway["facts"]["port"],
                "realm": config["realm"], "zoneGroup": config["zoneGroup"], "zone": config["zone"]}}


def admins(call):
    """The Machines on which the export can run (DATA-FOUNDATION-18)."""
    name = call.inputs["objects"]["storageCluster"]
    found = [node["machineRef"] for node in call.objects[name]["spec"]["nodes"] if "_admin" in node.get("labels", [])]
    if not found:
        raise Failure(REFUSED, "No host of `%s` has the label `_admin`. No Ceph user was created." % name)
    return found


def mixed(call, wanted):
    """What of the input does not go together. It needs no value of a text, so it is also for a runbook."""
    names, trust = call.inputs["objects"], wanted["trust"]
    tls = bool(wanted["gateway"] and call.objects[names["objectGateway"]]["facts"]["tls"])
    found = ["`%s` is not of `%s`, so its keys would be for another cluster." % (names[name], names["storageCluster"])
             for name in ("rbdPool", "filesystem", "objectGateway")
             if names.get(name) and call.objects[names[name]]["spec"]["clusterRef"] != names["storageCluster"].partition("/")[2]]
    if tls and not trust:
        found.append("`%s` ends TLS, so the input `gatewayTrust` is needed." % names["objectGateway"])
    if trust and not tls:
        found.append("The input `gatewayTrust` has a value, but no gateway that ends TLS is given.")
    return found


def problems(call, wanted):
    """The checks that ask no machine (DATA-FOUNDATION-6, -7, -19)."""
    found, key_type, rbd = mixed(call, wanted), wanted["keyType"], wanted["pool"]
    if "." in rbd or "_" in rbd:
        found.append("The name of the pool `%s` has a `.` or a `_`, and the script cuts such a name." % rbd)
    found += ["The name `%s` has a `.`, and the script cuts such a name." % name
              for name in (wanted["filesystem"], wanted["cluster"]) if "." in name]
    if key_type and key_type not in KEY_TYPES:
        found.append("`cephxKeyType` is `%s`, and Ceph knows only `aes` and `aes256k`." % key_type)
    return found


def refuse(found):
    if found:
        raise Failure(REFUSED, " ".join(found) + " No Ceph user was created.")


def options(wanted):
    """The options of the script, besides those for its output (PACKAGES-52, PACKAGES-54)."""
    given = [
        "--rbd-data-pool-name=" + wanted["pool"], "--cephfs-filesystem-name=" + wanted["filesystem"],
        "--k8s-cluster-name=" + wanted["cluster"], "--run-as-user=" + wanted["users"][0], "--restricted-auth-permission=true"]
    if wanted["keyType"]:
        given.append("--cephx-key-type=" + wanted["keyType"])
    gateway = wanted["gateway"]
    if gateway:
        given += [
            "--rgw-endpoint=%s:%s" % (gateway["name"], gateway["port"]), "--rgw-realm-name=" + gateway["realm"],
            "--rgw-zonegroup-name=" + gateway["zoneGroup"], "--rgw-zone-name=" + gateway["zone"],
            "--rgw-pool-prefix=" + gateway["zone"]]
    if wanted["trust"]:
        given.append("--rgw-tls-cert-path=%s/gateway-ca.crt" % MOUNT)
    return given


def script(cluster):
    """The script of the installed operator, and no other one (DATA-FOUNDATION-17)."""
    found = cluster.get("v1", "ConfigMap", CONFIG_MAP, NAMESPACE)
    try:
        text = base64.b64decode("".join(found["data"]["script"].split()), validate=True).decode("utf-8")
    except (TypeError, KeyError, binascii.Error, UnicodeDecodeError):
        text = ""
    if not text:
        raise Failure("addons.not-ready", "ConfigMap/%s in %s holds no script of the operator." % (CONFIG_MAP, NAMESPACE))
    return text


# For a person.

def runbook(call):
    wanted, prefix = declared(call), call.inputs["prefix"]
    refuse(mixed(call, wanted))
    host, details = "${%s_CEPH_HOST}" % prefix, "%s_DETAILS" % prefix
    gateway, key_type = wanted["gateway"], wanted["keyType"]
    words = {name: wanted[name] for name in ("fsid", "cluster", "pool", "filesystem")}
    words.update(
        host=host, lock=LOCK, mark=call.mark, kubeconfig=call.inputs["cluster"]["kubeconfig"], details="${%s_FILE}" % details,
        users="\n  ".join('"%s"' % user for user in wanted["users"]),
        options="\n  ".join('"%s"' % one for one in options(wanted)),
        phrases=" \\\n    ".join("-e '%s'" % phrase for phrase, _ in PHRASES),
        more=(KEY_TYPE_BY_HAND % key_type if key_type else "") + (GATEWAY_BY_HAND % gateway["name"] if gateway else ""),
        trust='on "$host" tee "$folder/gateway-ca.crt" < "%s" > "$FILES/copied"\n' % call.secret_file("gatewayTrust", "ca.crt")
        if wanted["trust"] else "",
        arguments=('\\\n  --arg type "%s" ' % key_type if key_type else "") + (
            '\\\n  --arg endpoint "%s:%s" --arg zone "%s" ' % (
                gateway["name"], gateway["port"], gateway["zone"]) if gateway else ""))
    result = RESULT_BY_HAND % (
        "%s[$type]" % json.dumps(KEY_TYPES) if key_type else '""',
        WITH_GATEWAY % json.dumps(bool(wanted["trust"])) if gateway else WITHOUT_GATEWAY)
    return {
        "programs": ["kubectl", "jq"], "outputs": {"details": {"details": "${%s_FILE}" % details}},
        "variables": [{"name": host[2:-1], "value": admins(call.real)[0], "about": "the first Ceph host with the label `_admin`"}],
        "instructions": [
            {"title": "Mark the Ceph users of this cluster", "run": USERS_BY_HAND % words,
             "about": "The next block makes these users. A user of the same name that belongs to somebody else ends this one."},
            {"title": "Run the script of the operator on a Ceph host", "files": {"result.jq": result}, "makes": [details],
             "about": "It makes the Ceph users and gives their keys, which the operator reads later. "
                      "It can end without an error and still leave something out, so the block checks its result.",
             "loses": "The script comes from the cluster and runs as root on a Ceph host. It must be the one that the operator "
                      "put into the ConfigMap `rook-ceph-external-cluster-script-config`: its `metadata.managedFields` "
                      "names who wrote it.",
             "run": EXPORT_BY_HAND % words}]}


# On the host of Ceph, as root.

def has_login(fsid):
    """Whether this host can ask the cluster. One that was installed again has nothing of it, and cephadm takes the key
    from one that loses the label `_admin`."""
    try:
        with open("/etc/ceph/ceph.conf", encoding="utf-8") as stream:
            return fsid in stream.read() and os.path.exists("/etc/ceph/ceph.client.admin.keyring")
    except FileNotFoundError:
        return False


def export(source, mark, wanted):
    """Gives the result of the script as it wrote it, or `None`, and in own words what the script complained about."""
    lock = os.open(LOCK, os.O_RDONLY)  # it ends with this process
    fcntl.flock(lock, fcntl.LOCK_EX)
    shell = ["cephadm", "shell", "--fsid", wanted["fsid"]]
    authority = prove(shell, wanted)
    own_users(shell, wanted, mark)

    text = None
    with unit.folder() as folder:
        write_private(os.path.join(folder, "exporter.py"), source)
        environment = []
        if authority:
            write_private(os.path.join(folder, "monitoring-ca.crt"), authority)
            environment = ["env", "REQUESTS_CA_BUNDLE=%s/monitoring-ca.crt" % MOUNT]
        if wanted["trust"]:
            write_private(os.path.join(folder, "gateway-ca.crt"), wanted["trust"])
        result = run.command(
            shell + ["--mount", "%s:%s:z" % (folder, MOUNT), "--"] + environment
            + ["python3", MOUNT + "/exporter.py"] + options(wanted)
            + ["--format=json", "--output=%s/details.json" % MOUNT], check=False, quiet=True)

        path = os.path.join(folder, "details.json")
        if result.code == 0 and os.path.exists(path):
            with open(path, encoding="utf-8") as stream:
                text = stream.read()
    return {"text": text, "said": [own for phrase, own in PHRASES if phrase in result.out + result.err]}


def ceph(shell, *words):
    """One command of Ceph. Nothing that `ceph auth` says is ever shown: it holds the keys of all users."""
    result = run.command(shell + ["--", "ceph", *words], check=False, quiet=True, timeout=300)
    if result.code != 0:
        raise run.Failed("`ceph %s`" % " ".join(words[:2]), result, quiet=words[0] == "auth")
    return result.out


def asked(shell, *words):
    text = ceph(shell, *words, "--format", "json")
    try:
        return json.loads(text)
    except ValueError:
        raise NoAnswer("`ceph %s` gave no JSON." % " ".join(words[:2])) from None


def prove(shell, wanted):
    """The checks that only this host can do. It gives the authority of the monitoring, when that has a certificate."""
    monitors, gateway = asked(shell, "mon", "dump"), wanted["gateway"]
    if monitors["fsid"] != wanted["fsid"]:
        raise Failure("safety.identity", "This host belongs to the Ceph cluster %s and not to %s." % (
            monitors["fsid"], wanted["fsid"]))
    # A release that does not name the allowed types knows only the first one.
    allowed = [one["name"] for one in monitors.get("auth_allowed_ciphers", [])] or ["aes"]
    found = []
    if wanted["keyType"] and wanted["keyType"] not in allowed:
        found.append("The Ceph monitors allow keys of type %s, and not `%s`." % (", ".join(allowed), wanted["keyType"]))
    if gateway and run.command(["getent", "ahosts", gateway["name"]], check=False).code != 0:
        found.append("The Ceph host does not resolve the gateway `%s`." % gateway["name"])
    refuse(found)
    monitoring = asked(shell, "mgr", "services").get("prometheus")
    if not monitoring:
        raise Failure(INCOMPLETE, "The manager module `prometheus` of Ceph does not run, and the operator needs it."
                                  " No Ceph user was created.")
    if monitoring.startswith("https://"):
        return ceph(shell, "orch", "certmgr", "cert", "get", "cephadm_root_ca_cert")
    return None


def own_users(shell, wanted, mark):
    """Marks each name before the script creates or uses it (DATA-FOUNDATION-4)."""
    there = [one["entity"] for one in asked(shell, "auth", "ls")["auth_dump"]]
    # The script takes every name that starts with the first one here for a user of this cluster.
    renewed = [name for name in there if "." in name[len("client."):] and (
        name.startswith("client.csi-rbd-node-%s-%s" % (wanted["cluster"], wanted["pool"]))
        or name.rpartition(".")[0] in wanted["users"])]
    refuse(["The keys of `%s` were renewed in Ceph, and the script would give old ones." % name for name in renewed])
    marks = asked(shell, "config-key", "dump", OWNER)
    foreign = [user for user in wanted["users"] if user in there and marks.get(OWNER + user) != mark]
    if foreign:
        raise Failure("safety.foreign", "The Ceph user `%s` is there already and does not belong to this add-on." % (
            "`, `".join(foreign)))
    for user in wanted["users"]:
        if marks.get(OWNER + user) != mark:
            ceph(shell, "config-key", "set", OWNER + user, mark)


# On the controller, after.

def checked(found, wanted):
    """The result as the operator needs it, or a refusal. The script can leave entries out and end without an error."""
    hints = " The script says: %s." % "; ".join(found["said"]) if found["said"] else ""
    if found["text"] is None:
        raise Failure(INCOMPLETE, "The script of the operator gave no result.%s"
                                  " Its output can hold keys and is not shown." % hints)
    try:
        entries = json.loads(found["text"])
        differences = wrong(entries, wanted)
    except (ValueError, KeyError, TypeError, AttributeError):
        differences = ["it has another form than expected"]
    if differences:
        raise Failure(INCOMPLETE, "The result of the script cannot be used: %s.%s" % ("; ".join(differences), hints))
    names = wanted["secrets"]
    for one in entries:
        one["name"], data = names.get(one["name"], one["name"]), one["data"]
        if one["name"] in ("ceph-rbd", "cephfs"):
            data.setdefault(SECRET % ("controller-publish", "name"), data[SECRET % ("provisioner", "name")])  # DATA-FOUNDATION-21
            data.setdefault(SECRET % ("controller-publish", "namespace"), NAMESPACE)
            data.update({field: names.get(value, value) for field, value in data.items() if field.endswith("-secret-name")})
    return json.dumps(entries)


def wrong(entries, wanted):
    """Every difference from the tables of DATA-FOUNDATION-5 and DATA-FOUNDATION-8. It names no value."""
    data, gateway = {one["name"]: one["data"] for one in entries}, wanted["gateway"]
    # A name has `client.` only for the first user. Older releases call the fields of CephFS `adminID` and `adminKey`.
    # The dashboard link has the form of a user, but its key is an address.
    keys = {}
    for one in entries:
        name = one["data"].get("userID") or one["data"].get("adminID")
        if name and one["name"] != "rook-ceph-dashboard-link":
            name = name if name.startswith("client.") else "client." + name
            keys[name] = one["data"].get("userKey") or one["data"].get("adminKey") or ""

    def lacks(name, *fields):
        return not all(data.get(name, {}).get(field) for field in fields)

    def differs(name, **fields):
        return any(data.get(name, {}).get(field) != value for field, value in fields.items())

    secrets = [data.get(name, {}).get(SECRET % ("provisioner", "name")) for name in ("ceph-rbd", "cephfs")]
    rows = [
        ("no monitor has an address", not data.get("rook-ceph-mon-endpoints", {}).get("data", "").partition("=")[2]),
        ("the monitoring has no address", lacks("monitoring-endpoint", "MonitoringEndpoint", "MonitoringPort")),
        ("its Ceph users are not exactly those of this cluster", set(keys) != set(wanted["users"])),
        ("a Ceph user has no key", not all(keys.values())),
        ("`ceph-rbd` is not for the pool `%s`" % wanted["pool"], differs("ceph-rbd", pool=wanted["pool"])),
        ("`cephfs` is not for the file system `%s`" % wanted["filesystem"], differs("cephfs", fsName=wanted["filesystem"])),
        ("a storage class names no Secret", not all(name in data for name in secrets))]
    if wanted["keyType"]:
        # A user that is there keeps its key, whatever type is wanted now.
        rows += [("the key of `%s` is not of type `%s`: delete this user in Ceph first" % (user, wanted["keyType"]), True)
                 for user, key in sorted(keys.items()) if key and not key.startswith(KEY_TYPES[wanted["keyType"]])]
    if gateway:
        address = "%s:%d" % (gateway["name"], gateway["port"])
        rows += [
            ("the gateway is missing or has another address", differs("ceph-rgw", endpoint=address, poolPrefix=gateway["zone"])),
            ("`rgw-admin-ops-user` has no keys", lacks("rgw-admin-ops-user", "accessKey", "secretKey")),
            ("the certificate of the gateway is missing or not expected",
             lacks("ceph-rgw-tls-cert", "cert") != (not wanted["trust"]))]
    else:
        rows.append(("it has a gateway that nobody declared",
                     not {"ceph-rgw", "rgw-admin-ops-user", "ceph-rgw-tls-cert"}.isdisjoint(data)))
    return [text for text, bad in rows if bad]
