"""IBM Storage Ceph: its packages, its licence and Call Home. `call.inherited()` does all the rest as `ceph` does."""

import json
import types

from bootwright.call import Failure
from lib import layout, shell

SOURCE = "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/"
UNREACHED = "CHA_ERROR_SENDING_REPORT"
LARGEST, NEEDED = "mon_config_key_max_entry_size", 1048576  # the text of the licence has about 123 KB


def validate(call):
    if not call.spec["config"]["license"]["accept"]:
        call.finding("spec.config.license.accept", "Read the licence of IBM Storage Ceph. Only `true` accepts it.",
                     "ceph.invalid")
    return call.inherited()


def read(call):
    call.vendor = vendor(call)
    found = call.inherited()
    if found.name == "present":
        ceph = shell.Shell(call, call.record["clusterID"])
        if not accepted(ceph):
            return call.answer("partial", "The cluster is not ready: Ceph has no acceptance of the licence.")
        reports = "enabled" if reporting(ceph) else "disabled"
        found.outputs["declared"]["StorageCluster.spec.config.callHome"] = reports
    return found


def create(call):
    call.vendor = vendor(call)
    call.inherited()
    trouble = shell.Shell(call, call.kept["clusterID"]).health().get(UNREACHED)
    if trouble:
        call.note("Call Home does not reach IBM: %s" % trouble)


def runbook(call):
    call.vendor = vendor(call)
    return call.inherited()


def vendor(call):
    """What the functions of `ceph` do differently here (CEPH-43, CEPH-44, CEPH-203)."""
    return types.SimpleNamespace(
        url=SOURCE + "9/rhel9/x86_64/", key=SOURCE + "RPM-GPG-KEY-IBM-CEPH", environment={"ACCEPT_EULA": "yes"},
        options=["--automatically-accept-license"] + ([] if wanted(call) else ["--disable-ibm-call-home"]),
        after_hosts=accept, tolerated=(UNREACHED,), by_hand=accept_by_hand, functions=LICENSED, check="  licensed\n")


def accept(call, ceph):
    """After step 6 of the build. The bootstrap can report success and store no acceptance (CEPH-200, CEPH-201)."""
    if not accepted(ceph):
        call.step("Accepts the licence again")
        ceph.run("ceph", "config", "set", "mon", LARGEST, NEEDED)
        for name in ceph.json("ceph", "quorum_status")["quorum_names"]:
            if int(ceph.json("ceph", "tell", "mon." + name, "config", "get", LARGEST)[LARGEST]) < NEEDED:
                raise Failure("ceph.licence", "The monitor `%s` takes no entry as large as the licence." % name)
        ceph.run("ceph", "orch", "accept-license", "--image", ceph.image, limit=600)
        if not accepted(ceph):
            raise Failure("ceph.licence", "Ceph did not store that the licence is accepted.")
    call_home(call, ceph)


def accepted(ceph):
    names = ceph.json("ceph", "config-key", "ls")
    return any(name.startswith("mgr/cephadm/") and "_license_" in name for name in names)


def call_home(call, ceph):
    """CEPH-44, CEPH-202. The acceptance can turn the module on. Then a warning waits for a word of the operator."""
    if wanted(call):
        proxy = layout.proxy(call, call.spec["config"]["bootstrapMachineRef"]).get("HTTPS_PROXY")
        if proxy:
            ceph.run("ceph", "config", "set", "mgr", "mgr/call_home_agent/proxy", proxy)
        ceph.run("ceph", "orch", "accept", "call-home-enabled")
    elif reporting(ceph):
        # In the other order, the last command never ends.
        ceph.run("ceph", "mgr", "module", "disable", "call_home_agent")
        ceph.run("ceph", "orch", "deny", "call-home-enabled")
    if reporting(ceph) != wanted(call):
        raise Failure("ceph.command", "Call Home is not as `spec.config.callHome` declares it.")


def wanted(call):
    return call.spec["config"].get("callHome") == "enabled"


def reporting(ceph):
    """Whether the module runs that reports to IBM."""
    return "call_home_agent" in ceph.json("ceph", "mgr", "module", "ls")["enabled_modules"]


# --- The runbook ----------------------------------------------------------------------------------

# Like `accepted`. Each block for the cluster has it.
LICENSED = """
licence() { # prints whether Ceph has stored that you accept the licence
  json ceph config-key ls --format json | jq 'any(.[]; startswith("mgr/cephadm/") and contains("_license_"))'
}

licensed() {
  local stored
  stored=$(licence)
  [ "$stored" = true ] || { echo 'Ceph has not stored that you accept the licence'; return 1; }
}
"""
LICENCE = """\
accept() {
  # The text of the licence is larger than what a monitor takes by default.
  ceph config set mon %(largest)s %(needed)d
  ceph orch accept-license --image "$image"
  licensed
}
stored=$(licence)
[ "$stored" = true ] || retry 600 accept

agent() { # prints whether Call Home is on
  json ceph mgr module ls --format json | jq 'any(.enabled_modules[]; . == "call_home_agent")'
}
%(call_home)sstate=$(agent)
[ "$state" = %(wanted)s ] || stop 'Call Home is not as the input files want it.'
"""
PROXY = """\
ceph config set mgr mgr/call_home_agent/proxy "%s"
"""
ON = """\
retry 300 ceph orch accept call-home-enabled
"""
OFF = """\
state=$(agent)
if [ "$state" = true ]; then
  # In the other order, the last command never ends.
  ceph mgr module disable call_home_agent
  retry 300 ceph orch deny call-home-enabled
fi
"""


def accept_by_hand(page):
    on = wanted(page.call)
    proxy = layout.way_out(page.call, page.words["first"])[1].get("httpsProxy")
    return [page.ours(
        "Accept the licence, and turn Call Home %s" % ("on" if on else "off"), LICENCE,
        about="The input files accept the licence of IBM Storage Ceph, and these commands make sure that Ceph stored "
              "this. " + ("Call Home sends reports about the cluster to IBM." if on else
                          "The acceptance alone would turn Call Home on, which sends reports to IBM."),
        largest=LARGEST, needed=NEEDED, wanted=json.dumps(on),
        call_home=(PROXY % proxy if proxy else "") + ON if on else OFF)]
