"""The runbook: what a person types to get the same virtual machine. It makes the same calls as this extension, with
`kubectl` and `curl`, so nobody needs a program of the host cluster (KUBEVIRT-12)."""

import json
import re

from lib import host, machine, media

KUBE = """\
kube() { kubectl --kubeconfig "%(login)s" --namespace "%(space)s" "$@"; }
"""

# Each one gives a file: the machine in `machine`, its instance in `instance`.
OURS = """\
ours() {
  local good
  kube get virtualmachines "%(name)s" --output json > "$FILES/machine"
  good=$(jq --arg owner "%(mark)s" --arg uid "%(uid)s" \\
    '.metadata | .uid == $uid and .annotations["bootwright.io/owner"] == $owner' "$FILES/machine")
  [ "$good" = true ] || stop 'This virtual machine belongs to somebody else.'
}
running() { # prints the phase of the instance, or nothing when the machine is off and stays off
  local good
  kube get virtualmachineinstances "%(name)s" --ignore-not-found --output json > "$FILES/latest"
  jq 'select(.status.phase | IN("Succeeded", "Failed") | not)' "$FILES/latest" > "$FILES/instance"
  good=$(jq --arg uid "%(uid)s" 'any(.metadata.ownerReferences[]?; .uid == $uid)' \\
    "$FILES/instance")
  [ "$good" != false ] || stop 'The instance that runs belongs to another virtual machine.'
  jq -r '.status.phase // "Pending"' "$FILES/instance"
  [ -s "$FILES/instance" ] || jq -r 'select(.spec.runStrategy == "Always") | "about to start again"' "$FILES/machine"
}
"""

# A machine that somebody changed in between is refused, and `retry` reads it again.
EDIT = """\
edit() {
  local state
  ours
  state=$(running)
  jq --arg running "$state" --from-file "$FILES/$1" "$FILES/machine" > "$FILES/changed.json"
  kube replace --filename "$FILES/changed.json"
}
"""

DROP = """\
drop() { # deletes the volume of this name with its claim, when they have our mark
  local place found owner uid
  # An instance that ended stays until the next start, and its pod holds the volumes.
  uid=$(kube get virtualmachineinstances "%(name)s" --ignore-not-found --output json |
    jq -r --arg uid "%(uid)s" 'select((.status.phase | IN("Succeeded", "Failed"))
      and any(.metadata.ownerReferences[]?; .uid == $uid)) | .metadata.uid')
  [ -z "$uid" ] || retry 600 gone apis/kubevirt.io/v1/namespaces/"%(space)s"/virtualmachineinstances "%(name)s" "$uid"
  : > "$FILES/volumes"
  for place in apis/cdi.kubevirt.io/v1beta1/namespaces/"%(space)s"/datavolumes \\
    api/v1/namespaces/"%(space)s"/persistentvolumeclaims; do
    found=$(kube get "${place##*/}" "$1" --ignore-not-found --output json)
    [ -n "$found" ] || continue
    owner=$(jq -r '.metadata.annotations["bootwright.io/owner"]' <<< "$found")
    [ "$owner" = "%(mark)s" ] || stop "The volume $1 belongs to somebody else."
    uid=$(jq -r .metadata.uid <<< "$found")
    echo "$place $uid" >> "$FILES/volumes"
  done
  while read -r place uid <&3; do
    retry 600 gone "$place" "$1" "$uid"
  done 3< "$FILES/volumes"
}
gone() { # The host cluster can make a new volume of this name at once. Only the one with this UID must go.
  local uid
  uid=$(kube get "${1##*/}" "$2" --ignore-not-found --output 'jsonpath={.metadata.uid}')
  [ "$uid" = "$3" ] || return 0
  jq -n --arg uid "$3" '{apiVersion: "v1", kind: "DeleteOptions", preconditions: {uid: $uid}}' \\
    > "$FILES/uid.json"
  kube delete --raw "/$1/$2" --filename "$FILES/uid.json"
  echo "$2 in ${1##*/} is still there."
  return 1
}
"""

DISK = """\
disk() {
  local claim volume
  claim=$(kube get persistentvolumeclaims "%(root)s" --output 'jsonpath={.status.phase}')
  volume=$(kube get datavolumes "%(root)s" --ignore-not-found --output 'jsonpath={.status.phase}')
  [ "$claim, ${volume:-Succeeded}" != 'Bound, Succeeded' ] || return 0
  echo "The root disk is $claim, $volume."
  return 1
}
"""

# PROVIDERS-42.
CHECK = """\
kube get --raw /apis/kubevirt.io/v1 > "$FILES/kubevirt"
address=$(kube get cdiconfigs config --output 'jsonpath={.status.uploadProxyURL}')
[ -n "$address" ] || stop 'CDI has no address for uploads.'
kube get nodes --selector kubevirt.io/schedulable=true --output json > "$FILES/nodes"
count=$(jq '[.items[] | select((.status.allocatable["devices.kubevirt.io/kvm"] // "0") != "0")] | length' \\
  "$FILES/nodes")
[ "$count" -gt 0 ] || stop 'No node takes virtual machines and offers KVM.'
%(find_class)smodes=$(kube get storageprofiles "%(class)s" \\
  --output 'jsonpath={.status.claimPropertySets[*].accessModes[*]}')
[[ $modes == *ReadWriteMany* ]] || stop 'The storage class does not offer ReadWriteMany.'
"""
FIND_CLASS = """\
kube get storageclasses --output json > "$FILES/classes"
%(class_name)s=$(jq -r --from-file "$FILES/class.jq" "$FILES/classes")
[ -n "$%(class_name)s" ] || stop 'The host cluster has no default storage class.'
"""
CLASS = """\
(.items | sort_by(.metadata.name)) as $classes
| [("%s", "%s") as $mark | $classes[] | select(.metadata.annotations[$mark] == "true")]
| .[0].metadata.name // empty
""" % (host.VIRTUAL_DEFAULT, host.DEFAULT)
CREATED = """\
created=$(kube get clusteruserdefinednetworks "%s" \\
  --output 'jsonpath={.status.conditions[?(@.type=="NetworkCreated")].status}')
[ "$created" = True ] || stop 'The host cluster did not make the network %s yet.'
"""
ATTACHMENT = """\
kube get network-attachment-definitions "%s" \\
  --namespace "%s"
"""
ADDRESS = """\
digest=$(printf %%s "%s/%s" | sha256sum)
%s=$(sed -E 's/^(..)(..)(..)(..)(..).*/02:\\1:\\2:\\3:\\4:\\5/' <<< "$digest")
"""

CREATE = """\
found=$(kube get virtualmachines "%(name)s" --ignore-not-found --output json)
if [ -z "$found" ]; then
  rest=$(kube get --ignore-not-found --output name "datavolumes/%(root)s" "datavolumes/%(medium)s" \\
    "persistentvolumeclaims/%(root)s" "persistentvolumeclaims/%(medium)s")
  [ -z "$rest" ] || stop "A new machine takes only new disks. Look whose these are: $rest"
  space=$(kube get namespaces "%(space)s" --ignore-not-found --output json)
  [ -n "$space" ] || space=$(kube create --filename "$FILES/namespace.json" --output json)
  good=$(jq --slurpfile wanted "$FILES/namespace.json" \\
    '.metadata.labels as $has | $wanted[0].metadata.labels | to_entries | all($has[.key] == .value)' \\
    <<< "$space")
  [ "$good" = true ] || stop 'The namespace is there, but it has not the declared labels.'
  apply "%(login)s" "%(mark)s" "$FILES/machine.json"
else
  owner=$(jq -r '.metadata.annotations["bootwright.io/owner"]' <<< "$found")
  [ "$owner" = "%(mark)s" ] || stop 'This virtual machine belongs to somebody else.'
fi
retry 600 disk
%(prefix)s_NATIVE_ID=$(kube get virtualmachines "%(name)s" --output 'jsonpath={.metadata.uid}')
"""

UPLOAD = """\
phase() {
  local found
  found=$(kube get datavolumes "%(medium)s" --output 'jsonpath={.status.phase}')
  [ "$found" = "$1" ] || { echo "The volume of the medium is $found."; return 1; }
}
send() { # each try gets a new token, because one is good for 5 minutes
  local found
  found=$(kube get datavolumes "%(medium)s" --output 'jsonpath={.status.phase}')
  [ "$found" != Succeeded ] || return 0
  kube --namespace openshift-config-managed get configmaps default-ingress-cert \\
    --output 'jsonpath={.data.ca-bundle\\.crt}' > "$FILES/authority" # its certificate can change meanwhile
  kube create --filename "$FILES/token.json" --output json > "$FILES/token"
  jq -r '"header = \\"Authorization: Bearer \\(.status.token)\\""' "$FILES/token" > "$FILES/login"
  curl --config "$FILES/login" --cacert "$FILES/authority" --fail --silent --show-error --request POST \\
    --header 'Content-Type: application/octet-stream' --upload-file "%(file)s" \\
    "https://${address##*://}%(uploads)s-async"
}

ours
state=$(running)
[ -z "$state" ] || stop 'The machine runs. A medium goes only into a machine that is off.'
foreign=$(jq -r --from-file "$FILES/foreign.jq" "$FILES/machine")
[ -z "$foreign" ] || stop "The machine has a CD-ROM that this runbook did not put in: $foreign"
address=$(kube get cdiconfigs config --output 'jsonpath={.status.uploadProxyURL}')
[ -n "$address" ] || stop 'CDI has no address for uploads.'

retry 60 edit out.jq
drop "%(medium)s"
used=$(jq -r '.metadata.annotations["%(started)s"] // empty' "$FILES/machine")
[ -z "$used" ] || drop "%(root)s"
retry 600 disk

bytes=$(stat --format %%s "%(file)s")
jq --arg size "$(((bytes + 2 ** 30 - 1) / 2 ** 30 + 1))Gi" --slurpfile machine "$FILES/machine" \\
  --from-file "$FILES/size.jq" "$FILES/volume.json" > "$FILES/medium.json"
apply "%(login)s" "%(mark)s" "$FILES/medium.json"
retry 300 phase UploadReady
retry 300 send
retry 300 phase Succeeded
retry 60 edit in.jq
"""
SIZE = """\
.spec.storage.resources.requests.storage = $size
| .spec.storage.storageClassName = $machine[0].spec.dataVolumeTemplates[0].spec.storage.storageClassName
"""
# Every one of them can run twice: the answer to the first time can be lost.
FOREIGN = """\
.spec.template.spec | (.volumes | map({(.name): .dataVolume.name}) | add) as $volumes
| .domain.devices.disks[] | select(.cdrom and $volumes[.name] != "%s") | .name
"""
OUT = """\
.spec.template.spec |= if any(.volumes[]; .name == "medium" and .dataVolume.name == "%s")
  then del(.volumes[] | select(.name == "medium")) | del(.domain.devices.disks[] | select(.name == "medium"))
  else . end
"""
IN = """\
| .metadata.annotations["%s"] = "true"
| .spec.runStrategy = "Manual"
| .spec.template.spec.volumes += [{name: "medium", dataVolume: {name: "%s"}}]
| .spec.template.spec.domain.devices.disks += [{name: "medium", bootOrder: 2, cdrom: {bus: "sata"}}]
"""
# KUBEVIRT-16.
SURVIVES = """\
| if $running != "" then .spec.runStrategy = "Always" else . end
"""
ON = """\
if any(.spec.template.spec.volumes[]; .dataVolume.name == "%s") then . else .spec.runStrategy = "Always" end
"""

RUNS = """\
ended() { # prints the UID of our instance when it ended in order
  jq -r --arg uid "%(uid)s" 'select(.status.phase == "Succeeded" and any(.metadata.ownerReferences[]?; .uid == $uid))
    | .metadata.uid' "$FILES/latest"
}
runs() { # [start [UID that ended before]]: a machine that always runs starts by itself
  local state uid place=%(request)s
  state=$(running)
  [ "$state" != Running ] || return 0
  if [ -z "$state" ] && [ "${1-}" = start ]; then
    uid=$(ended)
    # The answer to the start was lost, and the installer has turned the machine off meanwhile.
    [ -z "$uid" ] || [ "$uid" = "${2-}" ] || return 0
    kube replace --raw "$place/%(name)s/start" --filename "$FILES/options.json"
  fi
  echo "The machine is ${state:-off}."
  jq -r '.status.conditions[]? | select(.status != "True") | .message // empty' "$FILES/instance"
  return 1
}
"""
START = """\
ours
state=$(running)
before=$(ended)
if [ -z "$state" ]; then
  # A machine that is off after its start has ended its installer, or nobody knows what it did.
  unstarted %(prefix)s_STARTED
  ready=$(jq 'any(.spec.template.spec.volumes[]; .dataVolume.name == "%(medium)s")' "$FILES/machine")
  [ "$ready" = true ] || stop 'The boot medium is not in the machine. Do the block before this one first.'
  %(prefix)s_STARTED=$(date -u +%%Y-%%m-%%dT%%H:%%M:%%SZ)
  keep %(prefix)s_STARTED
else
  once %(prefix)s_STARTED stop 'The machine runs, and this block did not start it.'
fi
retry 300 runs start "$before"
"""

EJECT = """\
retry 60 edit eject.jq
volume=$(kube get datavolumes "%(medium)s" --ignore-not-found --output json)
held=$(jq 'any(.spec.volumes[]?; .dataVolume.name == "%(medium)s")' "$FILES/instance")
if [ "$held" != true ]; then
  drop "%(medium)s"
elif [ -n "$volume" ]; then
  owner=$(jq -r '.metadata.annotations["bootwright.io/owner"]' <<< "$volume")
  [ "$owner" = "%(mark)s" ] || stop 'The volume of the medium belongs to somebody else.'
  # Without the volume no other node could take the machine over. So it goes when this instance ends.
  jq '{metadata: {ownerReferences: [{apiVersion, kind, name: .metadata.name, uid: .metadata.uid}]}}' \\
    "$FILES/instance" > "$FILES/holder.json"
  kube patch datavolumes "%(medium)s" --type merge --patch-file "$FILES/holder.json"
fi
"""

READ = """\
ours
cdroms=$(jq '[.spec.template.spec.domain.devices.disks[] | select(.cdrom)] | length' "$FILES/machine")
[ "$cdroms" = 0 ] || stop 'The machine still has a CD-ROM.'
disk
"""
UNTIL_OFF = """\
is_off() {
  local state
  state=$(running)
  [ -z "$state" ] || { echo "The machine is still $state."; return 1; }
}
ours
retry 10800 is_off
"""


def runbook(call):
    prefix = call.inputs["prefix"]
    words = {"prefix": prefix, "mark": call.mark, "uid": call.record.get("nativeID"), "login": host.login(call),
             "space": host.namespace(call), "name": machine.name(call), "root": machine.root(call),
             "medium": machine.medium(call), "uploads": media.UPLOADS,
             "started": machine.STARTED}
    words["request"] = '/apis/subresources.kubevirt.io/v1/namespaces/"%(space)s"/virtualmachines' % words
    found = {"create": create, "start": start, "eject": eject, "power": power, "read": read}[
        call.inputs["operation"]](call, words)
    return dict({"programs": ["curl", "jq", "kubectl"]}, **found)


def create(call, words):
    prefix, made = words["prefix"], []
    check, real = CHECK, machine.computes(call.real)
    computed = {"addresses": [], "memory": "${%s_MEMORY}" % prefix,
                "group": real["group"] and "${%s_SPREAD}" % prefix}
    variables = [{"name": prefix + "_MEMORY", "value": real["memory"], "about": "the memory of the machine"}]
    if real["group"]:
        variables.append({"name": prefix + "_SPREAD", "value": real["group"],
                          "about": "the label of the machines that go to different nodes"})
    words["class"], words["find_class"] = host.provider(call)["config"].get("storageClassName"), ""
    if not words["class"]:
        words.update({"class_name": prefix + "_STORAGE_CLASS", "class": "${%s_STORAGE_CLASS}" % prefix})
        words["find_class"] = FIND_CLASS % words
        made.append(words["class_name"])
    check %= words
    networks = [one["config"]["hostNetwork"] for one in host.attachments(call)]
    for number, one in enumerate(networks):
        if one in networks[:number]:
            continue
        check += ATTACHMENT % (one["name"], one.get("namespace") or words["space"]) \
            if one.get("kind") == "NetworkAttachmentDefinition" else CREATED % (one["name"], one["name"])
    for nic in call.spec["hardware"].get("nics", []):
        name = "%s_MAC_%s" % (prefix, re.sub("[^A-Z0-9]+", "_", nic["name"].upper()))
        if not nic.get("macAddress"):
            check += ADDRESS % (call.mark, nic["name"], name)
            made.append(name)
        computed["addresses"].append(nic.get("macAddress") or "${%s}" % name)
    return {
        "variables": variables,
        "outputs": {"nativeID": "${%s_NATIVE_ID}" % prefix, "macAddresses": computed["addresses"]},
        "instructions": [
            {"title": "Check the host cluster", "makes": made, "run": KUBE % words + check,
             "files": {"class.jq": CLASS} if words["find_class"] else {},
             "about": "It must have all that the virtual machine needs. The block changes nothing."},
            {"title": "Create the virtual machine", "makes": [prefix + "_NATIVE_ID"],
             "about": "It stays off, with a new and empty disk.",
             "files": {"namespace.json": json.dumps(host.namespace_body(call), indent=2),
                       "machine.json": json.dumps(machine.body(call, words["class"], computed), indent=2)},
             "run": (KUBE + DISK + CREATE) % words}]}


def start(call, words):
    title = words["medium"]
    words["file"] = call.inputs["medium"]["file"]
    owner = {"apiVersion": host.VM, "kind": "VirtualMachine", "name": words["name"], "uid": words["uid"]}
    out = OUT % title
    return {
        "outputs": {"medium": title, "started": "${%s_STARTED}" % words["prefix"]},
        "instructions": [
            {"title": "Put the boot medium in", "run": (KUBE + OURS + EDIT + DROP + DISK + UPLOAD) % words,
             "about": "The medium gets a volume of its own and becomes a CD-ROM of the machine. The upload can take "
                      "some minutes.",
             "loses": "When this machine started from a medium before, it gets a new and empty root disk. See in the "
                      "console of the host cluster that nobody needs what is on the old one.",
             "files": {"foreign.jq": FOREIGN % title, "out.jq": out, "in.jq": out + IN % (machine.STARTED, title),
                       "size.jq": SIZE, "token.json": json.dumps(media.token_request(call, title)),
                       "volume.json": json.dumps(media.definition(call, "", "", owner), indent=2)}},
            {"title": "Start the virtual machine", "makes": [words["prefix"] + "_STARTED"],
             "about": "Its disk is empty, so it starts from the medium.",
             "files": {"options.json": "{}"}, "run": (KUBE + OURS + RUNS + START) % words}]}


def eject(call, words):
    return {"instructions": [
        {"title": "Take the boot medium out", "files": {"eject.jq": OUT % words["medium"] + SURVIVES},
         "run": (KUBE + OURS + EDIT + DROP + EJECT) % words,
         "about": "A running machine keeps the volume until it stops. From now on the host cluster starts it again "
                  "when its node fails."}]}


def power(call, words):
    return {"instructions": [
        {"title": "Start the virtual machine", "files": {"on.jq": ON % words["medium"]},
         "run": (KUBE + OURS + EDIT + RUNS) % words + "retry 60 edit on.jq\nretry 300 runs\n",
         "about": "From now on the host cluster starts it again by itself, also after a shutdown from inside."}]}


def read(call, words):
    if call.real.inputs.get("until") == "off":
        return {"instructions": [
            {"title": "Wait until the virtual machine is off", "run": (KUBE + OURS + UNTIL_OFF) % words,
             "about": "The installer turns it off at its end. That can take an hour."}]}
    return {"outputs": {"nativeID": words["uid"], "macAddresses": call.record.get("macAddresses")},
            "instructions": [{"title": "Check the virtual machine", "run": (KUBE + OURS + DISK + READ) % words,
                              "about": "It is the one of this runbook, without a medium, and its disk is ready."}]}
