"""The runbook of the made-up product: what a person types in place of each operation. Its tool is `democtl`."""

import json

from lib.world import place

FUNCTIONS = """\
# What the blocks of this page use. $mark is the mark of its owner.
mark="%s"

look() { # NAME: sets `found` to a thing, or to nothing. It goes on only when nobody else has it.
  local owner
  found=$(democtl get "$1")
  [ -n "$found" ] || return 0
  owner=$(jq -r .owner <<< "$found")
  [ "$owner" = "$mark" ] || stop "This belongs to somebody else: $1"
}

there() { # NAME: the same, but it must be there
  look "$1"
  [ -n "$found" ] || stop "This is missing: $1"
}

make() { # NAME FILE: makes a thing when there is none
  look "$1"
  if [ -z "$found" ]; then
    democtl set "$1" "$2"
    look "$1"
  fi
}

change() { # NAME FILTER [OPTION...]: changes the thing in `found`
  found=$(jq --arg mark "$mark" "${@:3}" "$2" <<< "$found")
  printf '%%s\\n' "$found" > "$FILES/new.json"
  democtl set "$1" "$FILES/new.json"
}

machine() { # reads the machine $name with the id $id. A physical one belongs to nobody, only what is in its drive.
  local same
  found=$(democtl get "$name")
  [ -n "$found" ] || stop 'The machine is missing.'
  same=$(jq --arg id "$id" '.nativeID == $id' <<< "$found")
  [ "$same" = true ] || stop 'This is another machine.'
  power=$(jq -r .power <<< "$found")
  medium=$(jq -r --arg mark "$mark" '.medium.owner // "nobody" | if . == $mark then "ours" else . end' <<< "$found")
}

is_off() {
  machine
  [ "$power" = off ] || { echo 'the machine is on'; return 1; }
}
"""


class Page:
    """The instructions of one operation."""

    def __init__(self, call):
        self.call, self.prefix, self.programs = call, call.inputs["prefix"], ["democtl", "jq"]
        self.instructions, self.outputs = [], {}

    def variable(self, name, output=""):
        """The name of a variable that a block makes."""
        if output:
            self.outputs[output] = "${%s_%s}" % (self.prefix, name)
        return "%s_%s" % (self.prefix, name)

    def block(self, title, about, run, files=None, words=(), **more):
        """Adds an instruction. The files are given as data."""
        texts = {name: json.dumps(value, indent=1) + "\n" for name, value in (files or {}).items()}
        self.instructions.append(dict(more, title=title, about=about, run='. "$FILES/demo.sh"\n' + run % dict(words, p=self.prefix),
                                      files={"demo.sh": FUNCTIONS % self.call.mark, **texts}))

    def answer(self):
        return {"instructions": self.instructions, "outputs": self.outputs, "programs": self.programs}


def provider(call):
    page, operation, name, hardware = Page(call), call.inputs["operation"], place(call.object), call.spec["hardware"]
    host = call.objects.get("BareMetalHost/" + hardware.get("hostRef", ""))
    words, first = {"name": name, "disk": name.replace("machine/", "disk/")}, ""
    for unit, one in call.objects.items():
        if unit.startswith("KubernetesCluster/"):  # the cluster that holds the virtual machine
            first = 'democtl login "%s" "%s"\n' % (one["metadata"]["name"], one["facts"]["kubeconfig"])
    known = first + 'name="%(name)s" id="${%(p)s_NATIVE_ID}"\nmachine\n'
    if operation == "create" and host:
        page.outputs["macAddresses"] = [nic["macAddress"] for nic in host["spec"]["nics"]]
        page.block("Check that this is the declared machine", "The addresses of its network ports say which one it is.", """\
found=$(democtl get "%(name)s")
same=$(jq --slurpfile macs "$FILES/macs.json" '.macAddresses == $macs[0]' <<< "$found")
[ "$same" = true ] || stop 'This is another machine.'
%(p)s_NATIVE_ID=$(jq -r .nativeID <<< "$found")
""", {"macs.json": page.outputs["macAddresses"]}, words, makes=[page.variable("NATIVE_ID", "nativeID")])
    elif operation == "create":
        cluster = "cluster/" + call.objects["MachineProvider/" + hardware["providerRef"]]["spec"]["config"]["hostClusterRef"]
        machine = {"owner": call.mark, "nativeID": "new", "power": "off", "medium": None, "disk": None, "on": cluster,
                   "macAddresses": [nic.get("macAddress", "02:00:00:00:99:01") for nic in hardware["nics"]], "spread": call.inputs.get("spread")}
        page.block("Create the virtual machine", "It has an empty disk, and it stays off.", first + """\
make "%(disk)s" "$FILES/disk.json"
make "%(name)s" "$FILES/machine.json"
%(p)s_NATIVE_ID=$(jq -r .nativeID <<< "$found")
%(p)s_MAC_ADDRESSES=$(jq -c .macAddresses <<< "$found")
""", {"disk.json": {"owner": call.mark, "on": cluster}, "machine.json": machine}, words,
                   makes=[page.variable("NATIVE_ID", "nativeID"), page.variable("MAC_ADDRESSES", "macAddresses")])
    elif operation == "start":
        words["source"] = "url" if host else "file"
        page.block("Put the medium into the machine", "The machine then finds it in its drive.", known + """\
[ "$medium" = ours ] || [ "$medium" = nobody ] || stop 'The drive has a medium of somebody else.'
if [ "$medium" = nobody ]; then
  [ "$power" = off ] || stop 'Somebody uses the machine: it is on.'
  change "$name" '.medium = {owner: $mark, from: "%(source)s"}'
fi
once %(p)s_MEDIUM democtl id
""", None, words, makes=[page.variable("MEDIUM", "medium")])
        page.block("Start the machine from the medium", "The installer then works alone.", known + """\
if [ "$power" = off ]; then
  unstarted %(p)s_STARTED
  [ "$medium" = ours ] || stop 'The medium is not in the machine. Go back to the block that puts it in.'
  %(p)s_STARTED=$(date --utc +%%Y-%%m-%%dT%%H:%%M:%%SZ)
  keep %(p)s_STARTED
  democtl boot "$name" "$FILES/medium.json"
else
  once %(p)s_STARTED stop 'The machine is on, and no page turned it on.'
fi
""", {"medium.json": call.inputs["medium"]}, words, makes=[page.variable("STARTED", "started")],
                   loses="The installer erases the disk of this machine. Look at its name first: nobody may need what is on it.")
    elif operation == "eject":
        page.block("Take the medium out", "Else the machine could start the installer again.", known + """\
[ "$medium" != ours ] || change "$name" '.medium = null'
""", None, words)
    elif operation == "power":
        page.block("Turn the machine on", "It starts the system on its disk.", known + """\
[ "$power" = on ] || change "$name" '.power = "on"'
""", None, words)
    elif call.inputs.get("until") == "off":
        page.block("Wait until the machine is off", "The installer turns it off when it is done.", known + "retry 900 is_off\n", None, words)
    else:
        page.block("Check the machine", "It is the declared one, and the install medium is out.", known + """\
[ "$medium" != ours ] || stop 'The install medium is still in the machine.'
""", None, words)
    return page.answer()


def system(call):
    page, operation, name = Page(call), call.inputs["operation"], call.object["metadata"]["name"]
    words = {"name": name, "place": place(call.object), "folder": call.inputs.get("folder"), "log": call.inputs.get("accessLog"),
             "path": call.inputs.get("path"), "server": server_of(call)}
    if operation == "media":
        order = {"baseURL": call.inputs["baseURL"], "trustBundle": call.inputs["trustBundle"], "files": [name + ".conf"],
                 "rootDisk": call.spec["hardware"].get("rootDisk", {"sizeBytes": 64 << 30}), "disk": {"system": "", "owner": None}}
        page.outputs["media"] = [{"machine": name, "file": name + ".iso", "files": [name + ".conf"]}]
        page.block("Make the install medium", "The installer finds its orders on it.", """\
name="%(place)s" id="${%(p)s_NATIVE_ID}"
machine
once %(p)s_HOST_KEY democtl key
printf private > "%(folder)s/%(name)s.conf"
jq --arg key "$%(p)s_HOST_KEY" '.disk.system = $key' "$FILES/order.json" > "%(folder)s/%(name)s.iso"
""", {"order.json": order}, words, makes=[page.variable("HOST_KEY", "hostKey")])
    elif operation == "wait":
        page.block("Wait for the end of the install", "The installer tells the artifact server what it did.", """\
installed() {
  on "%(server)s" cat "%(log)s" > "$FILES/log"
  democtl report "$FILES/log" "%(path)s" done > "$FILES/done"
  [ -s "$FILES/done" ] || { echo 'the installer has not told that it is done'; return 1; }
}
retry 60 installed
democtl report "$FILES/log" "%(path)s" proved > "$FILES/proved"
%(p)s_ROOT_DISK=$(jq -c '{serialNumber, wwn, sizeBytes} | with_entries(select(.value != null))' "$FILES/proved")
""", None, words, makes=[page.variable("ROOT_DISK", "rootDisk")])
    elif operation == "create":
        page.outputs["hostKey"] = call.inputs["hostKey"]
        page.block("Mark the system", "The mark says that this platform has the machine.", """\
retry 900 on "%(name)s" true
owner=$(on "%(name)s" democtl owner)
[ "$owner" = nobody ] || [ "$owner" = "$mark" ] || stop 'The system belongs to somebody else.'
on "%(name)s" democtl own "$mark"
""", None, words)
    else:
        page.block("Check the system", "It answers with its own key, and it has our mark.", """\
owner=$(on "%(name)s" democtl owner)
[ "$owner" = "$mark" ] || stop 'The system does not have our mark.'
""", None, words)
    return page.answer()


def server_of(call):
    """The machine of the artifact server, which has the log."""
    return next((one["spec"]["machineRef"] for unit, one in call.objects.items() if unit.startswith("ArtifactServer/")), "")


def kubernetes(call):
    page, operation, name = Page(call), call.inputs["operation"], call.object["metadata"]["name"]
    labels = call.spec.get("config", {}).get("labels")
    login = call.record.get("kubeconfig") or "${%s_KUBECONFIG_FILE}" % page.prefix
    if "kubeconfigRef" in call.spec:  # others run it
        login = call.secret_file(call.spec["kubeconfigRef"], "kubeconfig")
    words = {"name": name, "folder": call.inputs.get("folder"), "login": login}
    facts = {"apiURL": "https://api.%s.example.test:6443" % name, "appsDomain": "apps.%s.example.test" % name}
    if operation == "media":
        members = {one["machine"]: place(call.objects["Machine/" + one["machine"]]) for one in call.inputs["members"]}
        order = {"name": name, "baseURL": call.inputs["baseURL"], "trustBundle": call.inputs["trustBundle"], "files": [name + ".ign"],
                 "members": sorted(members.values()), "disk": {"cluster": call.mark, "id": ""}}
        page.outputs.update(apiURL=facts["apiURL"], kubeconfig=words["login"], media=[
            {"machine": machine, "file": machine + ".iso", "files": [name + ".ign"]} for machine in members])
        words["media"] = " ".join('"%s.iso"' % machine for machine in members)
        page.block("Make the install media", "Each machine gets one, and all of them make one cluster.", """\
while read -r name <&3; do
  found=$(democtl get "$name")
  same=$(jq --arg name "$name" --slurpfile macs "$FILES/macs.json" \\
    '.macAddresses == ($macs[0][$name] | if type == "string" then fromjson else . end)' <<< "$found")
  [ "$same" = true ] || stop "This is another machine: $name"
done 3< "$FILES/members"
printf private > "%(folder)s/%(name)s.ign"
new=$(democtl id)
for file in %(media)s; do
  jq --arg id "$new" '.disk.id = $id' "$FILES/order.json" > "%(folder)s/$file"
done
democtl kubeconfig "%(name)s" > "%(login)s"
""", {"order.json": order, "macs.json": {members[one["machine"]]: one["macAddresses"] for one in call.inputs["members"]}}, words,
                   makes=[page.variable("KUBECONFIG")])
        page.instructions[0]["files"]["members"] = "".join(one + "\n" for one in members.values())
    elif operation == "wait":
        page.outputs.update(facts, kubeconfig=words["login"])
        page.block("Wait for the end of the install", "The machines make the cluster by themselves.", """\
installed() {
  found=$(democtl get "cluster/%(name)s")
  [ -n "$found" ] || { echo 'the machines still work'; return 1; }
}
retry 900 installed
there "cluster/%(name)s"
%(p)s_CLUSTER_ID=$(jq -r .id <<< "$found")
""", None, words, makes=[page.variable("CLUSTER_ID", "clusterID")])
    elif operation == "create":
        if labels:
            page.block("Set the labels", "The running cluster gets them.", """\
there "cluster/%(name)s"
change "cluster/%(name)s" '.labels = $labels' --arg labels "%(labels)s"
""", None, dict(words, labels=labels))
        page.block("Close the cluster", "This is its last step.", """\
there "cluster/%(name)s"
change "cluster/%(name)s" '.closed = true'
""", None, words)
    elif operation == "read":
        page.outputs.update(facts, clusterID=call.record.get("clusterID"), kubernetesVersion="v1.34.2")
        if not page.outputs["clusterID"]:  # others run it
            page.outputs["clusterID"] = "${%s_CLUSTER_ID}" % page.prefix
            more = {"makes": [page.variable("CLUSTER_ID")]}
            words["check"] = "%s_CLUSTER_ID=$(jq -r .id <<< \"$found\")" % page.prefix
        else:
            more, words["check"] = {}, """there "cluster/%s"
id=$(jq -r .id <<< "$found")
[ "$id" = "%s" ] || stop 'This is another cluster.'""" % (name, page.outputs["clusterID"])
        page.block("Check the cluster", "The login works, and it is the right cluster.", """\
democtl login "%(name)s" "%(login)s"
found=$(democtl get "cluster/%(name)s")
%(check)s
""", None, words, **more)
    return page.answer()


def files(call):
    page, name = Page(call), call.object["metadata"]["name"]
    words = {"name": name, "server": call.spec["machineRef"]}
    if call.inputs["operation"] == "read":
        page.block("Check the server", "It is there, and it is ours.", 'there "server/%(name)s"\n', None, words)
        return page.answer()
    folder = call.inputs["served"].rpartition("/")[0]
    contacts = {one["name"]: one["address"] for one in call.objects["Machine/" + call.spec["machineRef"]]["spec"]["network"]["contacts"]}
    page.outputs = {"accessLog": folder + "/log/access.log",
                    "urls": {one["name"]: "https://%s:%s" % (contacts[one["addressRef"]], call.spec["port"]) for one in call.spec["endpoints"]}}
    page.block("Start the server", "It gives the files of its folder over HTTPS.", """\
mode=$(on "%(server)s" stat --format %%a -- "%(served)s")
[ "$mode" = 711 ] || stop 'The folder has another mode.'
openssl pkey -in "%(key)s" -noout
on "%(server)s" mkdir -p -- "%(folder)s/log"
make "server/%(name)s" "$FILES/server.json"
""", {"server.json": {"owner": call.mark, "served": True}},
               dict(words, folder=folder, served=call.inputs["served"], key=call.secret_file(call.spec["tls"]["secretRef"], "tls.key")))
    page.programs.append("openssl")
    return page.answer()


def storage(call):
    page = Page(call)
    words = {"name": "storage/" + call.object["metadata"]["name"], "members": " ".join('"%s"' % one["machineRef"] for one in call.spec["nodes"])}
    if call.inputs["operation"] == "read":
        page.block("Check the storage cluster", "It has all members.", """\
there "%(name)s"
id=$(jq -r .id <<< "$found")
[ "$id" = "${%(p)s_CLUSTER_ID}" ] || stop 'This is another cluster.'
for member in %(members)s; do
  has=$(jq --arg member "$member" '.members | index($member) != null' <<< "$found")
  [ "$has" = true ] || stop "This member is missing: $member"
done
""", None, words)
        return page.answer()
    page.block("Create the storage cluster", "It begins without a member. Then each machine joins it.", """\
make "%(name)s" "$FILES/cluster.json"
%(p)s_CLUSTER_ID=$(jq -r .id <<< "$found")
for member in %(members)s; do
  on "$member" true
  has=$(jq --arg member "$member" '.members | index($member) != null' <<< "$found")
  [ "$has" = true ] || change "%(name)s" '.members += [$member]' --arg member "$member"
done
""", {"cluster.json": {"owner": call.mark, "id": "new", "members": [], "release": call.spec["config"]["release"]}}, words,
               makes=[page.variable("CLUSTER_ID", "clusterID")])
    return page.answer()


def inside(call):
    page, kind = Page(call), call.object["kind"]
    words = {"name": "object/%s/%s/%s" % (call.spec["clusterRef"], kind, call.object["metadata"]["name"])}
    if call.inputs["operation"] == "read":
        page.block("Check it", "The storage cluster has it, and it is complete.", """\
there "%(name)s"
complete=$(jq .complete <<< "$found")
[ "$complete" = true ] || stop 'It is not complete.'
""", None, words)
        return page.answer()
    run, more = """\
make "%(name)s" "$FILES/new-one.json"
change "%(name)s" '.complete = true'
""", {}
    if kind == "ObjectUser":
        page.outputs["accessKey"] = {part: "${%s_%s_FILE}" % (page.prefix, part.upper()) for part in ("username", "password")}
        more["makes"] = [page.variable("USERNAME"), page.variable("PASSWORD")]
        run += """\
printf user > "${%(p)s_USERNAME_FILE}"
jq -j .key <<< "$found" > "${%(p)s_PASSWORD_FILE}"
"""
    page.block("Create it in the storage cluster", "Nothing changes when it is there already.", run, {
        "new-one.json": {"owner": call.mark, "complete": False, "key": "new", "on": "storage/" + call.spec["clusterRef"]}}, words, **more)
    return page.answer()


def git(call):
    page, operation = Page(call), call.inputs["operation"]
    repository = call.object["kind"] != "GitServer"
    server = "git/" + (call.spec["serverRef"] if repository else call.object["metadata"]["name"])
    name, login = ("project/" + call.spec["project"], "reader") if repository else (server, "writer")
    words, output = {"name": name, "server": server, "login": login}, "readCredentials" if repository else "writeCredentials"
    if operation == "read":
        page.block("Check it", "It is ours, and its login works.", """\
there "%(name)s"
token=$(jq -r '.%(login)s // ""' <<< "$found")
[ "$token" = "$(cat "%(file)s")" ] || stop 'Its login does not work.'
""", None, dict(words, file=call.record[output] if repository else call.secret_file(call.spec["managementTokenRef"], "token")))
        return page.answer()
    page.outputs[output] = "${%s_FILE}" % page.variable("TOKEN")
    thing = {"owner": call.mark, login: None, "on": "cluster/hub"}
    if repository:
        page.outputs["url"] = "%s/%s.git" % (call.objects["GitServer/" + call.spec["serverRef"]]["spec"]["url"], call.spec["project"])
        words["first"] = """\
found=$(democtl get "%s")
token=$(jq -r .writer <<< "$found")
[ "$token" = "$(cat "%s")" ] || stop 'The login of the server does not work.'
""" % (server, call.secret_file(call.objects["GitServer/" + call.spec["serverRef"]]["spec"]["managementTokenRef"], "token"))
    else:
        cluster = call.inputs["cluster"]
        thing.update(group=call.spec["namespace"], on="cluster/" + cluster["name"])
        words["first"] = 'democtl login "%s" "%s"\n' % (cluster["name"], cluster["kubeconfig"])
        words["first"] += '[ "%s" = "%s" ] || stop \'The server runs in another namespace.\'\n' % (call.inputs["namespace"], NAMESPACE)
    page.block("Create the project" if repository else "Prepare the Git server", "It gets a login of its own.", """\
%(first)smake "%(name)s" "$FILES/new-one.json"
once %(p)s_TOKEN democtl id
change "%(name)s" '.%(login)s = ($token | rtrimstr("\\n"))' --rawfile token "${%(p)s_TOKEN_FILE}"
%(p)s_EXPIRES=$(date --utc --date '300 days' +%%Y-%%m-%%d)
""", {"new-one.json": thing}, words, makes=[page.variable("TOKEN"), page.variable("EXPIRES", "expires")])
    return page.answer()


NAMESPACE = "forge-system"  # of the add-on that installs the server


def engine(call):
    page, operation, cluster = Page(call), call.inputs["operation"], call.inputs["cluster"]
    words = {"name": "engine/" + cluster["name"], "cluster": cluster["name"], "login": cluster["kubeconfig"]}
    first = 'democtl login "%(cluster)s" "%(login)s"\n'
    if operation == "read":
        page.block("Check the engine", "It keeps every application.", first + """\
there "%(name)s"
open=$(jq -r --slurpfile names "$FILES/names.json" '. as $all
  | [$names[0][] | select($all.applications[.].automatic | not)] | join(", ")' <<< "$found")
[ -z "$open" ] || stop "The engine does not keep these applications: $open"
""", {"names.json": [one["name"] for one in call.inputs["applications"]]}, words)
        return page.answer()
    repositories = call.inputs["repositories"]
    urls = {one["url"]: one["name"] for one in call.real.inputs["repositories"]}
    applications = {}
    group = call.inputs.get("group")
    placed = group and group.get("placed")
    for one, real in zip(call.inputs["applications"], call.real.inputs["applications"]):
        only_git = "path" not in one
        applications[one["name"]] = {"path": one["file"]["path"] if only_git else one["path"], "automatic": False,
                                     "repository": urls[real["file"]["url"]] if only_git else one["repository"]}
        applications[one["name"]].update({"group": one["group"]} if "group" in one else {})
    if operation == "create":
        page.block("Create the applications", "They only look at Git, and change nothing.", first + """\
make "%(name)s" "$FILES/engine.json"
change "%(name)s" '.applications = $new[0].applications + .applications
  | .repositories = (.repositories + $new[0].repositories | unique)
  | . + ($new[0] | {groups} | map_values(values))' --slurpfile new "$FILES/wanted.json"
""", {"engine.json": {"owner": call.mark, "applications": {}, "repositories": [], "on": "cluster/" + cluster["name"]},
              "wanted.json": dict({"applications": applications, "repositories": sorted(one["name"] for one in repositories)},
                                  **{"groups": {group["name"]: group["mark"]}} if group and not placed else {})}, words)
        return page.answer()
    known = {"commits": call.inputs["commits"], "applications": applications, "repositories": [
        {"name": one["name"], "url": one["url"], "engine": one["engine"], "password": one["login"]["password"]} for one in repositories]}
    if operation == "compare":
        page.block("See that the engine would change nothing", "Each application finds its folder in Git.",
                   first + 'democtl compare "%(cluster)s" "$FILES/known.json"\n', {"known.json": known}, words)
    else:
        if placed:
            page.block("Look for the root of the group", "Something else places it here.", first + """\
found=$(democtl get "root/%(group)s on %(cluster)s")
[ -n "$found" ] || stop 'The root of the group is not here.'
""", None, dict(words, group=group["name"]))
        page.block("Let the engine take over", "From now on, it applies what is in Git.", first + """\
democtl compare "%(cluster)s" "$FILES/known.json" activate
there "%(name)s"
change "%(name)s" 'reduce ($known[0].applications | keys[]) as $one (.; .applications[$one].automatic = true)' \\
  --slurpfile known "$FILES/known.json"
""", {"known.json": known}, words)
    return page.answer()


def probe(call):
    """The program of an add-on."""
    page = Page(call)
    words = {"name": "probe/" + call.inputs["target"], "login": call.secret_file("login", "password")}
    if call.inputs["operation"] == "read":
        page.block("Check the probe", "It is there, and it is ours.", 'there "%(name)s"\n', None, words)
        return page.answer()
    page.outputs = {"address": "192.0.2.99", "token": "${%s_CHECK_TOKEN_FILE}" % page.prefix}
    page.block("Create the probe", "It needs the login of the storage user, and gives a token.", """\
found=$(democtl get "object/store/ObjectUser/user")
key=$(jq -r .key <<< "$found")
[ "$key" = "$(cat "%(login)s")" ] || stop 'This is another login.'
make "%(name)s" "$FILES/probe.json"
jq -j .token <<< "$found" > "${%(p)s_CHECK_TOKEN_FILE}"
""", {"probe.json": {"owner": call.mark, "token": "new", "on": "cluster/" + call.inputs["target"].partition("/")[2], "size": call.inputs["config"]["size"],
                     "class": call.inputs["values"]["class"]}}, words, makes=[page.variable("CHECK_TOKEN")])
    return page.answer()


def mover(call):
    """The program of an add-on that places the root of a group."""
    page, places = Page(call), call.inputs["places"]
    primary = call.objects[call.inputs["objects"]["group"]]["spec"]["primaryRef"]
    words = {"name": "mover/" + call.unit, "root": "root/%s on %s" % (places["name"], primary)}
    if call.inputs["operation"] == "read":
        page.block("Check the hub", "It is there, and it is ours.", 'there "%(name)s"\n', None, words)
        return page.answer()
    page.block("Let the hub place the root", "The root of the group comes to the primary.", """\
make "%(name)s" "$FILES/hub.json"
make "%(root)s" "$FILES/root.json"
""", {"hub.json": {"owner": call.mark, "on": "cluster/" + call.inputs["target"].partition("/")[2], "mark": places["mark"], "objects": places["objects"]},
     "root.json": {"owner": call.mark, "on": "cluster/" + primary}}, words)
    return page.answer()


def member(call):
    """The other program of an add-on."""
    page = Page(call)
    words = {"name": "member/" + call.unit}
    if call.inputs["operation"] == "read":
        page.block("Check the member", "It is there, and it is ours.", 'there "%(name)s"\n', None, words)
        return page.answer()
    page.outputs = {"token": "${%s_JOIN_TOKEN_FILE}" % page.prefix}
    clusters = sorted(call.inputs["clusters"])
    here = next(one for one in clusters if call.inputs["clusters"][one] == call.inputs["cluster"])
    logins = "".join('democtl login %s "%s"\n' % (one.partition("/")[2], call.inputs["clusters"][one]["kubeconfig"]) for one in clusters)
    page.block("Join the clusters", "It needs the login of each one, and gives a token.", logins + """\
make "%(name)s" "$FILES/member.json"
jq -j .token <<< "$found" > "${%(p)s_JOIN_TOKEN_FILE}"
""", {"member.json": {"owner": call.mark, "token": "new", "on": "cluster/" + here.partition("/")[2], "clusters": [one.partition("/")[2] for one in clusters],
                      "knows": sorted(call.objects), "seed": bool(call.secrets.get("seed"))}}, words, makes=[page.variable("JOIN_TOKEN")])
    return page.answer()
