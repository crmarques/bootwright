"""A Ceph cluster on running machines, built with cephadm.

The functions of the build stand in the order of the table "The build" in `specs/extensions/ceph/cluster.md`.
What runs on a member itself is in `lib/member.py` and `lib/disks.py`.
"""

import errno
import json
import types
import uuid

from bootwright import run
from bootwright.call import Failure, NoAnswer, pause
from bootwright.network import spec
from lib import byhand, disks, health, layout, member, rules, shell, signon, stretch
from lib.waiting import wait_for

# What another vendor does differently. `ibm-ceph` sets its own `call.vendor`.
COMMUNITY = types.SimpleNamespace(
    url="https://download.ceph.com/rpm-{version}/{system}/noarch", key="https://download.ceph.com/keys/release.asc",
    environment={}, options=[], after_hosts=lambda call, ceph: None, tolerated=(), by_hand=lambda page: [],
    functions="", check="")
KEYS = "The monitor there keeps the keys of all encrypted OSDs, so who gets that disk can also open these."
UNIT = "work"  # one name for all long work on a member, so that a removal can end whatever still runs
ASKS = "Asks the cluster whose it is"


def validate(call):
    found = rules.broken(call)
    for path, message, *other in found:
        call.finding(path, message, "ceph.invalid", *other)
    machines = [] if found else rules.open_monitors(call)
    if machines:
        call.note("The system disk of `%s` is not encrypted. %s Before the install, set `diskEncryption` in the "
                  "`MachineOS`." % ("`, `".join(machines), KEYS), code="ceph.monitor-not-encrypted")


def runbook(call):
    call.vendor = getattr(call, "vendor", COMMUNITY)
    return byhand.runbook(call)


# --- Reading (CEPH-40, CEPH-192) ------------------------------------------------------------------

def read(call):
    fsid = call.record.get("clusterID", "")
    found = survey(call, fsid, gone=True)
    if strangers(found, fsid):
        return call.answer("foreign", strangers(found, fsid))
    if not any(there["ours"] for _, there in found):
        return call.answer("absent")
    if not fsid:
        # The core tells the operator what this means (SAFETY-83).
        return call.answer("partial", "The members have the mark of this context, but the record has no FSID.")
    ceph, call.vendor = shell_of(call, fsid, found), getattr(call, "vendor", COMMUNITY)
    call.step(ASKS)
    try:
        # What a cut removal leaves gives no answer. Before `remove` clears a disk, it asks again, and waits longer.
        owner = ceph.owners(reach=20).get(shell.entry(call))
        if owner not in (None, call.mark):
            return call.answer("foreign", "The cluster `%s` belongs to `%s`." % (fsid, owner))
        missing = health.asleep(ceph) if owner else ["it has no owner mark"]
        if not missing:
            real = health.as_it_is(call, ceph)
            missing = health.for_read(ceph, health.missing(real, ceph, fsid))
        if not missing:
            facts = shell.everywhere(call, layout.members(real), member.facts, lambda one: {"image": ceph.image})
            return call.answer("present", clusterID=fsid, declared=health.declared(call, ceph, facts))
    except Failure as failure:
        # That a member does not answer, or is not the declared machine, says nothing about the cluster.
        if type(failure) not in (NoAnswer, shell.NoMonitor) and not failure.code.startswith("ceph."):
            raise
        missing = [failure.message.rstrip(".")]
    return call.answer("partial", "The cluster is not ready: %s.%s" % ("; ".join(missing), health.settles(missing)))


def survey(call, fsid, gone=False):
    """What each member has of others, and what of this cluster. It ends when one does not answer. With `gone`, one that
    the cluster does not have as a host any more is left out then."""
    silent = {}

    def look(one):
        try:
            return shell.everywhere(call, [one], member.look, lambda one: {"mark": call.mark, "fsid": fsid})[0]
        except NoAnswer as failure:
            silent[one.fqdn] = failure
    members = layout.members(call)
    found = [(one, there) for one, there in zip(members, run.each(look, members)) if there]
    if silent and gone and any(there["ours"] for _, there in found):
        try:
            hosts = shell_of(call, fsid, found).inventory()
            silent = {name: failure for name, failure in silent.items() if name in hosts}
        except Failure:
            pass  # a cluster that does not name its hosts can still have them
    run.each(refuse, silent.values())  # the first one, with the others in its detail
    return found


def refuse(failure):
    raise failure


def strangers(found, fsid):
    """A sentence about what belongs to another cluster, or an empty text. A member that shows nothing of ours is of
    others since, and stops nothing. Without an FSID, nobody can say so."""
    names = ["`%s` on `%s`" % (there["others"][0], one.fqdn) for one, there in found
             if there["others"] and (there["ours"] or not fsid)]
    return "This belongs to another cluster: %s." % ", ".join(names) if names else ""


def shell_of(call, fsid, found):
    """Asks only members that show the cluster. On another one, `cephadm shell` makes a folder with the FSID."""
    ceph, there = shell.Shell(call, fsid), [one.machine for one, there in found if there["ours"]]
    ceph.hosts = [host for host in ceph.hosts if host.name in there]
    return ceph


# --- The build ------------------------------------------------------------------------------------

def create(call):
    fsid = call.record.get("clusterID") or str(uuid.uuid4())
    ceph, call.vendor = shell.Shell(call, fsid), getattr(call, "vendor", COMMUNITY)
    check(call, fsid)
    call.keep(clusterID=fsid)
    prepare(call)
    bootstrap(call, ceph, fsid)
    configure(call, ceph)
    add_hosts(call, ceph)
    call.vendor.after_hosts(call, ceph)
    add_osds(call, ceph, fsid)
    if "stretch" in call.spec:
        call.step("Turns stretch mode on")
        stretch.enable(call, ceph)
    start_services(call, ceph)
    if layout.sign_on(call):
        call.step("Turns the sign-on on")
        signon.enable(call, ceph, fsid)
    wait_for(call, "the cluster is healthy", lambda: health.missing(call, ceph, fsid), limit=1800, ceph=ceph)


def check(call, fsid):
    """Step 1. It names every failure of every member (CEPH-28)."""
    call.step("Checks every member")
    key, admin, members = call.spec["ssh"]["keyPairRef"], call.spec["adminRef"], layout.members(call)
    if layout.fips(call) and public_key(call).startswith("ssh-ed25519 "):
        raise Failure("ceph.invalid", "FIPS mode does not allow the `ed25519` key `%s`." % key)
    if len(call.secret(admin, "password")) < 8:
        raise Failure("ceph.invalid", "The password in the Secret `%s` has fewer than 8 characters." % admin)
    names = {one.fqdn: one.address for one in members}
    found = shell.everywhere(call, members, member.check, lambda one: {"mark": call.mark, "fsid": fsid, "given": {
        "fqdn": one.fqdn, "names": names, "fips": layout.fips(call), "ports": layout.ports_of(call, one),
        "hardware": layout.hardware(call, one.machine)}})
    failed = [(code, "`%s`: %s" % (one.fqdn, reason))
              for one, reasons in zip(members, found) for code, reason in reasons]
    for code in "safety.foreign", "safety.identity", "safety.disk-not-empty", "ceph.host":
        if code in dict(failed):
            raise Failure(code, " ".join(reason for _, reason in failed))
    # The input does not say how others installed a host.
    holders = [one for one in layout.key_holders(call) if not layout.system(call, one.machine)]
    for one, encrypted in zip(holders, shell.everywhere(call, holders, member.is_encrypted, lambda one: {})):
        if not encrypted:
            call.note("`%s` shows no encryption (LUKS) under `/var/lib/ceph`. %s" % (one.machine, KEYS),
                      code="ceph.monitor-not-encrypted")


def prepare(call):
    """Step 3. It runs as a unit on each member, because an image can take many minutes."""
    call.step("Prepares every member")
    members = layout.members(call)
    done = shell.everywhere(call, members, member.prepare, lambda one: {"mark": call.mark, "given": {
        "user": layout.user(call), "publicKey": public_key(call), "rules": layout.firewall(call, one),
        "kernel": layout.kernel(call, one),
        "packages": layout.packages(call, one), "registry": registry(call, one),
        "images": layout.images_of(call, one), "md5": layout.needs_md5(call),
        "proxy": layout.proxy(call, one.machine)}}, unit=UNIT, until="has its packages and images", limit=3600)
    known = {}
    for one, found in zip(members, done):
        for name, content in zip(layout.images_of(call, one), found["images"]):
            if known.setdefault(name, content) != content:
                raise Failure("ceph.registry", "`%s` got another content of `%s` than another member." % (
                    one.fqdn, name))
    first = layout.bootstrap(call)
    refused = shell.everywhere(call, [first], member.try_logins, lambda _: {
        "user": layout.user(call), "key": call.secret(call.spec["ssh"]["keyPairRef"], "ssh-privatekey"),
        "members": [{"fqdn": one.fqdn, "address": one.address, "hostKeys": found["hostKeys"]}
                    for one, found in zip(members, done)]})[0]
    if refused:
        raise Failure("ceph.host", "`%s` cannot log in as `%s`: %s." % (
            first.fqdn, layout.user(call), "; ".join(refused)))


def registry(call, one):
    found = spec(call, "Registry", call.spec["registry"]["registryRef"])
    login, trust = found.get("credentialsRef"), found.get("trustBundleRef")
    return {"address": found["url"].split("://")[1], "trust": layout.reach(call, one.machine, found["url"], trust)[1],
            "login": login and {part: call.secret(login, part) for part in ("username", "password")}}


def public_key(call):
    """The key with the mark as its comment. So its line on a member can be found again."""
    return " ".join(call.secret(call.spec["ssh"]["keyPairRef"], "ssh-publickey").split()[:2] + [call.mark])


def bootstrap(call, ceph, fsid):
    """Step 4."""
    call.step("Starts the first monitor and manager")
    first, key = layout.bootstrap(call), call.spec["ssh"]["keyPairRef"]
    public = layout.first_networks(call)
    shell.everywhere(call, [first], member.bootstrap, lambda _: {
        "image": ceph.image, "fsid": fsid, "address": first.address, "public": ",".join(map(str, public)),
        "private": ",".join(map(str, layout.ranges(call, "privateRefs"))),
        "user": layout.user(call), "key": call.secret(key, "ssh-privatekey"), "public_key": public_key(call),
        "admin": call.secret(call.spec["adminRef"], "username"), "options": call.vendor.options},
        unit=UNIT, until="runs the first services", limit=1800)
    real = ceph.run("ceph", "fsid").out.strip()
    if real != fsid:
        raise Failure("ceph.bootstrap", "The new cluster has the FSID `%s` and not `%s`." % (real, fsid))

    def unavailable():
        return [] if ceph.json("ceph", "orch", "status")["available"] else ["it is not"]
    wait_for(call, "the orchestrator is available", unavailable, limit=300, code="ceph.bootstrap")


def configure(call, ceph):
    """Step 5."""
    call.step("Sets the owner mark, the login and the settings")
    ceph.run("ceph", "config-key", "set", shell.entry(call), call.mark)
    admin = call.spec["adminRef"]
    ceph.run("ceph", "dashboard", "ac-user-set-password", call.secret(admin, "username"), "-i", "-",
             input=call.secret(admin, "password"), secret=True)
    if layout.fips(call):
        ceph.run("ceph", "cephadm", "set-ssh-config", "-i", "-", input=member.SSH_CONFIG % layout.user(call))
    settings = layout.settings(call)
    for name, value in settings.items():
        ceph.run("ceph", "config", "set", layout.owner_of(name), name, value)
    real = ceph.options()
    wrong = [name for name, value in settings.items() if real.get(name) != value]
    if wrong:
        raise Failure("ceph.command", "Ceph did not keep the setting `%s`." % wrong[0])


def add_hosts(call, ceph):
    """Step 6 (CEPH-33)."""
    call.step("Adds the hosts, the monitors and the managers")
    hosts = [{"service_type": "host", "hostname": one.fqdn, "addr": one.address, "labels": one.labels}
             for one in layout.members(call)]
    ceph.apply(hosts + layout.services(call, "mon", "mgr"))
    wait_for(call, "every host is online and every monitor votes", lambda: health.hosts(call, ceph), limit=600,
             ceph=ceph)


def add_osds(call, ceph, fsid):
    """Step 7. cephadm takes a disk that looks blank to it. So each one is proved right before, and saved."""
    call.step("Proves the OSD disks")
    members = layout.running(call, "osd")
    shell.everywhere(call, members, disks.refuse_content, lambda one: layout.hardware(call, one.machine))
    found = [{"machine": one.machine, **{name: disk[name] for name in ("serialNumber", "wwn", "sizeBytes")}}
             for one in members for disk in layout.disks(call, one.machine)]
    call.keep(disks=found)
    shell.everywhere(call, members, disks.overwrite, lambda one: {
        **layout.hardware(call, one.machine), "image": ceph.image, "fsid": fsid}, limit=1800)
    call.step("Starts the OSDs")
    ceph.apply(layout.services(call, "osd"))
    ready, limit = 0, max(900, 60 * len(found))
    while True:
        try:
            return wait_for(call, "every disk has its OSD", lambda: health.osds(call, ceph, fsid), limit, ceph=ceph)
        except Failure as failure:
            # Ceph makes one OSD after the other. As long as their number grows, all is well.
            before, ready = ready, len(health.up(ceph))
            if failure.code != "ceph.not-ready" or ready <= before:
                raise


def start_services(call, ceph):
    """Step 9."""
    call.step("Starts the other services")
    for service in layout.services(call, "prometheus", "alertmanager"):
        ceph.run("ceph", "orch", service["service_type"], "set-credentials", "-i", "-",
                 input=json.dumps(layout.monitoring_login(call)))
    for part in layout.documents(call):
        ceph.apply(part)
        wait_for(call, "every service runs", lambda: health.services(call, ceph, part), limit=900, ceph=ceph)


# --- The removal ----------------------------------------------------------------------------------

def remove(call):
    fsid = call.record.get("clusterID")
    if not fsid:
        return  # it is saved before the first effect
    call.step("Looks at every member")
    found = survey(call, fsid)
    if strangers(found, fsid):
        raise Failure("safety.foreign", strangers(found, fsid))
    members, ceph = [one for one, there in found if not there["others"]], shell_of(call, fsid, found)
    for one, there in found:
        if there["others"]:
            call.note("`%s` has `%s` of others and nothing of the cluster `%s`. It stays as it is." % (
                one.fqdn, there["others"][0], fsid), "safety.foreign")
    run.each(lambda one: call.host(one.machine).unit(UNIT).stop(), members)
    call.step(ASKS)
    refuse_shared(call, ceph)
    # A disk that is not the declared one, or that cannot be cleared, ends the removal before it changes anything.
    found = shell.everywhere(call, members, member.left, lambda one: {
        "mark": call.mark, "fsid": fsid, "hardware": layout.to_clear(call, one.machine)})
    for one, disk in [(one, disk) for one, stay in zip(members, found) for disk in stay]:
        call.note("The disk `%s` (%s) of `%s` was not cleared: %s." % (
            disk["serialNumber"], disk["wwn"], one.fqdn, disk["reason"]), "destroy.not-cleared")
    call.step("Stops the managers")
    try:
        ceph.run("ceph", "mgr", "module", "disable", "cephadm", limit=60, check=False)
    except Failure:
        pass  # a cluster that is half made gives no answer
    # One that still lives starts the others again.
    for _ in range(10):
        if not any(shell.everywhere(call, members, member.stop, lambda one: {"fsid": fsid, "daemons": "mgr."})):
            break
    else:
        raise Failure("ceph.not-clean", "A manager of the cluster `%s` starts again and again." % fsid)
    call.step("Clears the disks and removes the cluster")
    shell.everywhere(call, members, member.clean, lambda one: {
        "mark": call.mark, "fsid": fsid, "image": ceph.image, "user": layout.user(call),
        "hardware": layout.to_clear(call, one.machine)}, unit=UNIT, until="is clean", limit=3600)
    prove_clean(call, fsid)
    pause(10)
    prove_clean(call, fsid)


def refuse_shared(call, ceph):
    """Asks the cluster itself whose it is, then for hosts that no object describes (CEPH-32, CEPH-66). It asks in any
    case: no unit of a member tells whether the cluster lives, because its monitors can run on such a host."""
    owner, had_osds, ceph.strict = None, call.record.get("disks"), True
    try:
        # Without its image, the question cannot run.
        ceph.on_host(lambda host: ceph.login and host.program(member.have_image, {"image": ceph.image}, timeout=1800))
        owner = ceph.owners(reach=60).get(shell.entry(call), call.mark)
    except shell.NoMonitor:
        pass  # it is dead
    except shell.Refused as refused:
        # It is dead too when no administration host has the configuration. But only a monitor that lives refuses a key.
        if had_osds and (ceph.login or refused.exit == errno.EACCES):
            raise
    except NoAnswer as failure:
        failure.message += " So nobody knows whether the cluster `%s` lives. Repair this and try again. When a host " \
            "is lost for good, `bootwright forget --name StorageCluster/%s` drops the record, and all that is left of " \
            "the cluster stays as it is." % (ceph.fsid, call.object["metadata"]["name"])
        raise
    if owner is None:
        ceph.hosts = []  # nobody waits for it again
        if had_osds:
            call.note("The cluster `%s` gives no answer. A host that somebody added to it, and that no object "
                      "describes, would still have its daemons and its disks." % ceph.fsid)
        return
    if owner != call.mark:
        raise Failure("safety.foreign", "The cluster `%s` belongs to `%s`." % (ceph.fsid, owner))
    others = sorted(set(ceph.inventory()) - {one.fqdn for one in layout.members(call)})
    if others:
        raise Failure("ceph.not-clean", "The cluster also has the host `%s`, and no object describes it. Take it out "
                      "of the cluster first, or declare it and run `bootwright capture`." % "`, `".join(others))


def prove_clean(call, fsid):
    """CEPH-196."""
    left = ["`%s` on `%s`" % (name, one.fqdn) for one, there in survey(call, fsid) for name in there["ours"]]
    if left:
        raise Failure("ceph.not-clean", "This is left of the cluster `%s`: %s." % (fsid, ", ".join(left)))
