"""The runbook: what a person types to get the same cluster."""

import json
import re
import textwrap

from bootwright import network
from lib import documents, installer

SITE = "https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp"
KEY = "/etc/bootwright/keys/openshift.asc"

TOOLS = """\
site=%(site)s
folder=%(tools)s
mkdir -p "$folder"
cd "$folder"
download() {
  echo "Gets $1"
  curl --fail --silent --show-error --location --output "$1" "$site/%(version)s/$1"
}
gpg --output "$FILES/key" --dearmor %(key)s
download sha256sum.txt.gpg
gpgv --keyring "$FILES/key" --output "$FILES/sums" sha256sum.txt.gpg
for file in %(archives)s; do
  download "$file"
  grep "  $file\\$" "$FILES/sums" | sha256sum --check
  tar -xzf "$file"
  rm "$file"
done
"""

FIPS = """\
enabled=$(cat /proc/sys/crypto/fips_enabled)
[ "$enabled" = 1 ] || stop 'This computer does not run in FIPS mode, and the installer of this cluster needs that.'

"""

FREE = """\
resolves() {
  local found
  found=$(getent ahosts "$1" | cut -d ' ' -f 1 | sort -u) || stop "No address was found for the name $1"
  [ "$found" = "$2" ] || stop "The name $1 must give only $2, and it gives: $found"
}
resolves "api.%(domain)s" "%(api)s"
resolves "api-int.%(domain)s" "%(api)s"
resolves "console-openshift-console.apps.%(domain)s" "%(ingress)s"

read -r -a addresses <<< "%(addresses)s"
for address in "${addresses[@]}"; do
  code=0
  ping -c 1 -w 12 "$address" > "$FILES/ping" || code=$?
  case $code in
    1) ;;
    0) stop "Something answers at $address. Turn the members off, or take another address." ;;
    *) stop "Nobody could ask for the address $address." ;;
  esac
done
"""

IMAGE = """\
# The installer calls the client of its release. What it unpacks is too large for the memory, where TMPDIR is.
PATH=%(tools)s:$PATH
folder="%(folder)s"
build=$folder/install
unpacked=$folder/unpacked
rm -rf "$build" "$unpacked"
finally rm -rf "$build" "$unpacked"
mkdir -p "$build" "$unpacked/cache"
installer() {
  TMPDIR=$unpacked XDG_CACHE_HOME=$unpacked/cache %(program)s "$@"
}
cp -R "$FILES/openshift" "$FILES/agent-config.yaml" "$build/"
jq --slurpfile pull "%(pull)s" %(login)s\\
  --from-file "$FILES/logins.jq" "$FILES/install-config.yaml" > "$build/install-config.yaml"
%(encrypt)sinstaller agent create image --dir "$build"
log=$(cat "$build/.openshift_install.log")
[[ $log != *"%(internet)s"* && $log != *"%(broken)s"* ]] ||
  stop 'The base image did not come from the release. Check the registries and their logins.'
"""

ENCRYPT = """\
installer agent create cluster-manifests --dir "$build"
manifest=$build/cluster-manifests/agent-cluster-install.yaml
count=$(grep -c '^spec:$' "$manifest")
[ "$count" = 1 ] || stop 'The installer wrote a manifest of an unknown form.'
sed -i 's/^spec:$/spec:\\n  diskEncryption:\\n    enableOn: all\\n    mode: tpmv2/' "$manifest"
"""

SAVE = """\

jq -n -j --rawfile state "$build/%(state)s" --rawfile login "$build/%(auth)s" \\
  --rawfile password "$build/%(secret)s" \\
  '{"%(state)s": $state, "%(auth)s": $login,
    "%(secret)s": $password}' \\
  > "${%(prefix)s_INSTALLER_STATE_FILE}"
printf 'apiVersion: v1\\nkind: Config\\n' > "${%(prefix)s_KUBECONFIG_FILE}"
grep -Ev '^(apiVersion|kind):' "$build/%(auth)s" >> "${%(prefix)s_KUBECONFIG_FILE}"
printf kubeadmin > "${%(prefix)s_KUBEADMIN_USERNAME_FILE}"
tr -d '\\n' < "$build/%(secret)s" > "${%(prefix)s_KUBEADMIN_PASSWORD_FILE}"
# The logins are safe before the image is there: without them nobody reaches a member that started.
keep %(saved)s
mv "$build/%(image)s" "$folder/%(first)s"
%(links)s
"""

# OPENSHIFT-139, OPENSHIFT-64.
LOGINS = """\
.pullSecret = ($pull[0]
  | .auths |= map_values(if .auth then .auth |= (@base64d | sub("[\\r\\n]+\\\\z"; "") | @base64) else . end) | tojson)
"""
PROXY_LOGIN = """\
| .proxy |= with_entries(if .key == "noProxy" then .
  else .value |= sub("://"; "://\\($username | @uri):\\($password | @uri)@") end)
"""

WAIT = """\
# The members are reached directly.
unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy
installer=%(program)s
mkdir -p "$FILES/install/auth"
for file in %(state)s %(auth)s %(secret)s; do
  jq -j --arg file "$file" '.[$file]' "${%(prefix)s_INSTALLER_STATE_FILE}" > "$FILES/install/$file"
done

final='%(final)s'
for milestone in bootstrap-complete install-complete; do
  end=$((SECONDS + 5400))
  until "$installer" agent wait-for "$milestone" --dir "$FILES/install" --log-level debug 2>&1 |
    sed -u '/and password:/d; /KUBECONFIG/d; /To access the cluster/d; /level=debug/{/Still waiting for/!d}' | tee "$FILES/said"; do
    said=$(cat "$FILES/said")
    # The installer gives up after a time. Only then it is worth to go on.
    if [[ $said =~ $final || $SECONDS -ge $end ]] || ! grep -v level=debug "$FILES/said" | grep -Eqf "$FILES/only-time"; then
      stop 'The install failed. The messages above name the member and the reason.' \\
        'Correct the cause, turn the members off, and begin this page again.'
    fi
    sleep 30
  done
done
"""

KUBE = 'kube() { kubectl --kubeconfig "%(login)s" "$@"; }\n'

IDENTITY = """\
%(prefix)s_CLUSTER_ID=$(retry 600 kube get clusterversions version --output 'jsonpath={.spec.clusterID}')
"""

OWNER = """\
owner=$(retry 600 kube -n kube-system get configmap bootwright-owner --output 'jsonpath={.data.owner}')
[ "$owner" = "%(mark)s" ] || stop 'This cluster belongs to somebody else.'
"""

SAME = """\
identity=$(kube get clusterversions version --output 'jsonpath={.spec.clusterID}')
[ "$identity" = "%(cluster)s" ] || stop 'Another cluster answers at this address.'
"""

CHANNEL = 'retry 600 kube patch clusterversions version --type merge --patch-file "$FILES/channel.json"\n'

# OPENSHIFT-158.
OPEN = ("OpenShift %s cannot turn off that everybody with the role `admin` or `edit` in one namespace may create the objects of every "
        "operator there. Some operators then act for them with rights on the whole cluster. Read "
        "https://access.redhat.com/security/vulnerabilities/RHSB-2026-022, and update to a release that can. Then turn it off yourself, as "
        "the README of the extension `openshift` says: an update does not do it.")
OPERATORS = """\
retry 600 kube patch olmconfigs.operators.coreos.com cluster --type merge --patch-file "$FILES/operators.json" --output json > "$FILES/operators"
jq --exit-status .spec.features.roleAggregation.disable "$FILES/operators" > /dev/null || cat "$FILES/open"
"""

COMPLETE = """\
complete() {
  local lacks
  kube get clusterversions,clusteroperators,nodes --output json > "$FILES/cluster"
  lacks=$(jq -r --arg version "%(version)s" --slurpfile members "$FILES/members.json" \\
    --from-file "$FILES/lacks.jq" "$FILES/cluster")
  [ -z "$lacks" ] || { echo "$lacks"; return 1; }
}
"""

# OPENSHIFT-27.
LACKS = """\
def is(name; wanted): any(.status.conditions[]?; .type == name and .status == wanted);
def of(kind): .items | map(select(.kind == kind));
def role: .metadata.labels // {}
  | if has("node-role.kubernetes.io/control-plane") or has("node-role.kubernetes.io/master")
    then "controlPlane" else "worker" end;

(of("ClusterVersion")[0] | .status.history[0] as $newest
  | select((is("Available"; "True") and $newest.state == "Completed" and $newest.version == $version) | not)
  | "the release is not complete"),
(of("ClusterOperator")[] | select((is("Available"; "True") and is("Degraded"; "False")) | not)
  | "the operator \\(.metadata.name) is not healthy"),
(of("Node") | map({(.metadata.name): role}) | add | select(. != $members[0])
  | "the nodes are not the declared ones: \\(.)"),
(of("Node")[] | select(is("Ready"; "True") | not) | "the node \\(.metadata.name) is not ready")
"""

VERSION = """\
kube get --raw /version > "$FILES/version"
%(prefix)s_KUBERNETES_VERSION=$(jq -r '.gitVersion | ltrimstr("v")' "$FILES/version")
"""

OF_OTHERS = """\
found=$(kube get clusterversions version --output 'jsonpath={.spec.clusterID}')
[ -n "$found" ] || stop 'This cluster is not OpenShift.'
%(prefix)s_CLUSTER_ID=$(kube get namespace kube-system --output 'jsonpath={.metadata.uid}')
%(prefix)s_API_URL=$(kube config view --minify --output 'jsonpath={.clusters[0].cluster.server}')
%(prefix)s_APPS_DOMAIN=$(kube get ingresses.config.openshift.io cluster --output 'jsonpath={.spec.domain}')
echo "The cluster: ${%(prefix)s_API_URL}"
"""


def runbook(call):
    prefix, operation = call.inputs["prefix"], call.inputs["operation"]
    words = {"prefix": prefix, "mark": call.mark, "cluster": call.record.get("clusterID"),
             "login": "${%s_KUBECONFIG_FILE}" % prefix}
    if not call.spec.get("managed", True):
        words["login"] = call.secret_file(call.spec["kubeconfigRef"], "kubeconfig")
        return of_others(words)
    words.update(
        version=call.spec["version"], domain=documents.domain(call), site=SITE, key=KEY,
        tools='"$WORK/openshift-%s"' % call.spec["version"],
        # With its path: another release on this computer must not do the work after a refused download.
        program='"$WORK/openshift-%s/openshift-install%s"' % (
            call.spec["version"], "-fips" if documents.fips(call) else ""),
        state=installer.STATE, auth=installer.LOGIN, secret=installer.PASSWORD, image=installer.IMAGE,
        final=installer.FINAL.pattern.replace("(?![-a-z])", "([^-a-z]|$)"),
        internet=installer.FROM_INTERNET[0], broken=installer.FROM_INTERNET[1])
    return {"media": media, "wait": wait, "create": create, "read": read}[operation](call, words)


def media(call, words):
    prefix, variables = words["prefix"], {}

    def variable(name, value):
        """The variable of a computed value. A list or a map gets a sign, because it stands in a file without quotes."""
        title = "%s_%s" % (prefix, re.sub("[^A-Z0-9]+", "_", name.upper()))
        text = value if isinstance(value, str) else json.dumps(value, ensure_ascii=False)
        variables[title] = {"name": title, "value": text, "about": name}
        return ("${%s}" if isinstance(value, str) else "<%s>") % title

    def part(_, name, function, *arguments):
        if function is documents.pull_secret:
            return ""  # `logins.jq` puts the logins in
        if function is network.nics:
            machine, addresses = arguments
            return [{"name": one["name"], "macAddress": address}
                    for one, address in zip(network.nics(call.real, machine), addresses)]
        value = documents.proxy(call.real, False) if function is documents.proxy else function(call.real, *arguments)
        return variable(name, value) if value else value

    files = {name: re.sub(r'"<(\w+)>"', r"${\1}", text) for name, text in documents.files(call, part).items()}
    held = documents.endpoints(call.real if len(call.spec["nodes"]) == 1 else call)
    if len(call.spec["nodes"]) == 1:
        held = dict.fromkeys(held, variable("rendezvous", held["api"]))
    asked = [*documents.endpoints(call.real).values(), *(
        network.install_address(call.real, one.machine)["address"] for one in documents.members(call))]
    archives = ["openshift-client-linux-%(version)s.tar.gz", "openshift-install-linux-%(version)s.tar.gz"]
    if documents.fips(call):
        archives[1] = "openshift-install-rhel9-amd64.tar.gz"
    words.update(held, addresses=variable("addresses", " ".join(dict.fromkeys(asked))),
                 archives=" \\\n  ".join('"%s"' % one % words for one in archives), folder=call.inputs["folder"],
                 pull=call.secret_file(call.spec["config"]["pullSecretRef"], ".dockerconfigjson"), login="",
                 encrypt=ENCRYPT % words if documents.encrypted(call) else "")
    files["logins.jq"] = LOGINS
    proxy = proxy_login(call)
    if proxy:
        files["logins.jq"] += PROXY_LOGIN
        words["login"] = "".join('\\\n  --rawfile %s "%s" ' % (part, call.secret_file(proxy, part))
                                 for part in ("username", "password"))
    secret = ["%s_%s" % (prefix, one) for one in ("KUBECONFIG", "INSTALLER_STATE", "KUBEADMIN_USERNAME",
                                                  "KUBEADMIN_PASSWORD")]
    images = [installer.image(one.machine) for one in documents.members(call)]
    words.update(saved=" ".join(secret), first=images[0],
                 links="\n".join('ln -f "$folder/%s" "$folder/%s"' % (images[0], one) for one in images[1:]))
    paths = ["${%s_FILE}" % one for one in secret]
    return {
        "programs": ["curl", "gpg", "gpgv", "tar", "jq", "getent", "ping", "nmstatectl"],
        "variables": list(variables.values()),
        "outputs": {"media": [{"machine": one.machine, "file": installer.image(one.machine)}
                              for one in documents.members(call)],
                    "apiURL": documents.api_url(call), "kubeconfig": paths[0], "installer-state": paths[1],
                    "kubeadmin-password": {"username": paths[2], "password": paths[3]}},
        "instructions": [
            {"title": "Get the programs of this release", "run": (FIPS if documents.fips(call) else "") + TOOLS % words,
             "about": "The vendor signs the list of its files. The block compares each file with this list. It gets about "
                      "500 MB.",
             "loses": "From now on this computer trusts what the key in `%s` signs. The first fingerprint that "
                      "`gpg --show-keys --with-fingerprint %s` prints must be that of the release key 2 on "
                      "https://access.redhat.com/security/team/key." % (KEY, KEY)},
            {"title": "Build the boot image", "makes": secret, "files": files,
             "about": "All members start from the same image, and they install each other. Its folder holds logins, so "
                      "keep it private. The block needs about 6 GB on the disk with your home folder, and gives most of it back. Its warnings "
                      "about a mirror do not matter when it ends with `ok`.",
             "run": FREE % words + IMAGE % words + SAVE % words}]}


def proxy_login(call):
    """The name of the Secret with the login of the cluster's proxy, or `None`."""
    if not call.spec.get("egressProfileRef"):
        return None
    profile = network.spec(call, "EgressProfile", call.spec["egressProfileRef"])
    return network.spec(call, "Proxy", profile["proxyRef"]).get("credentialsRef")


def wait(call, words):
    cluster = words["prefix"] + "_CLUSTER_ID"
    return {
        "programs": ["jq", "kubectl"],
        "outputs": {"clusterID": "${%s}" % cluster, "apiURL": documents.api_url(call),
                    "appsDomain": "apps." + words["domain"], "kubeconfig": words["login"]},
        "instructions": [
            {"title": "Wait for the install", "run": WAIT % words,
             "files": {"only-time": installer.ONLY_TIME.pattern.replace("|", "\n") + "\n"},
             "about": "It takes one to three hours, and the members go on without this computer. Paste the block again "
                      "after a break."},
            {"title": "Read the identity of the cluster", "makes": [cluster], "run": (KUBE + IDENTITY) % words,
             "about": "It shows later that the same cluster answers."}]}


def checks(call):
    """What a finished cluster must look like: the files for `COMPLETE`."""
    return {"lacks.jq": LACKS, "members.json": json.dumps({one.fqdn: one.role for one in documents.members(call)})}


def create(call, words):
    prefix = words["prefix"]
    channel, variables = call.spec["config"].get("channel"), []
    if not channel:
        channel = "${%s_CHANNEL}" % prefix
        variables = [{"name": prefix + "_CHANNEL", "about": "the update channel of this version",
                      "value": documents.channel(call.real)}]
    return {
        "programs": ["jq", "kubectl"], "variables": variables,
        "instructions": [
            {"title": "Set the update channel", "run": (KUBE + OWNER + CHANNEL) % words,
             "files": {"channel.json": json.dumps({"spec": {"channel": channel}})},
             "about": "The cluster looks for updates there. It installs none by itself."},
            {"title": "Keep the operators for administrators", "run": (KUBE + OWNER + OPERATORS) % words,
             "files": {"operators.json": json.dumps({"spec": {"features": {"roleAggregation": {"disable": True}}}}),
                       "open": "\n".join(textwrap.wrap(OPEN % call.spec["version"], 100, break_long_words=False)) + "\n"},
             "about": "Without this, everybody with the role `admin` or `edit` in one namespace can create the objects of every operator there."},
            {"title": "Wait until the cluster is complete", "files": checks(call),
             "run": (KUBE + COMPLETE) % words + "retry 600 complete\n",
             "about": "The API restarts some times after the install."}]}


def read(call, words):
    version = words["prefix"] + "_KUBERNETES_VERSION"
    return {
        "programs": ["jq", "kubectl"],
        "outputs": {"clusterID": words["cluster"], "apiURL": documents.api_url(call),
                    "appsDomain": "apps." + words["domain"], "kubernetesVersion": "${%s}" % version},
        "instructions": [
            {"title": "Check the cluster", "makes": [version], "files": checks(call),
             "run": (KUBE + SAME + OWNER + COMPLETE + "complete\n" + VERSION) % words,
             "about": "It is the declared release, every member is ready, and every operator is healthy. "
                      "`bootwright secret reveal --context \"$CONTEXT\" --name %s/kubeconfig` prints the login for "
                      "`kubectl`. With `/kubeadmin-password --part password` at the end, it prints the password of the "
                      "user `kubeadmin` for the console." % call.unit}]}


def of_others(words):
    made = {"clusterID": "CLUSTER_ID", "apiURL": "API_URL", "appsDomain": "APPS_DOMAIN",
            "kubernetesVersion": "KUBERNETES_VERSION"}
    names = {output: "%s_%s" % (words["prefix"], name) for output, name in made.items()}
    return {
        "programs": ["jq", "kubectl"], "outputs": {output: "${%s}" % name for output, name in names.items()},
        "instructions": [
            {"title": "Check the cluster", "makes": list(names.values()), "run": (KUBE + OF_OTHERS + VERSION) % words,
             "about": "Others run this cluster. The block only reads it.",
             "loses": "Later pages trust this cluster. Compare the address that the block prints with that of your "
                      "cluster."}]}
