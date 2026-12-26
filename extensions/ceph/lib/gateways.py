"""The object gateway: realm, zone group and zone, their pools, and the `rgw` service with its ingress."""

import copy
import json
import re

from bootwright.call import Failure
from lib import pools, s3, shell
from lib.waiting import wait_for

ROOT = ".rgw.root"
CONTAINER = "/etc/bootwright/rgw-ldap-"  # files that only the container of the gateway has
SYSTEM_TRUST = "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem"
LDAP_CONF = "TLS_CACERT %s\nTLS_REQCERT demand\nNETWORK_TIMEOUT 3\nTIMEOUT 3\n"


def validate(call):
    def wrong(path, message):
        call.finding(path, message, "ceph.invalid")
    config, services = call.spec["config"], shell.cluster(call)["config"]["services"]
    pools.fits(call, "spec.config.pools.dataPoolRef", config["pools"]["dataPoolRef"], "object")
    name = config["serviceRef"]
    if not any(service_name(one) == name and one["service_type"] == "rgw" for one in services):
        wrong("spec.config.serviceRef", "`%s` is no `rgw` service of the cluster." % name)
    ingress = [one for one in services
               if one["service_type"] == "ingress" and one["spec"]["backend_service"] == name]
    if len(ingress) != 1:
        wrong("spec.config.serviceRef", "`%s` needs exactly one ingress with it as `backend_service`, and has %d." % (
            name, len(ingress)))
    elif not ingress[0]["spec"].get("ssl"):
        wrong("spec.config.serviceRef", "The ingress `%s` needs `ssl: true`: keys and passwords go over it."
              % service_name(ingress[0]))
    if "@USERNAME@" in _ldap(call.spec).get("users", {}).get("filter", ""):
        wrong("spec.authentication.ldap.users.filter", "Leave `@USERNAME@` out. Bootwright adds the sign-in name.")


def check_secrets(call):
    """The gateway accepts such a value and then refuses every sign-in (CEPH-RESOURCES-22)."""
    key, ldap = call.spec["config"].get("sts", {}).get("keyRef"), _ldap(call.spec)
    if key and not re.fullmatch("[A-Za-z0-9]{16}", call.secret(key)):
        raise Failure("ceph.secret", "The STS key in the Secret `%s` is not exactly 16 letters and digits." % key)
    if ldap:
        text = call.secret(ldap["bindPasswordRef"])
        if text != text.strip() or len(text.splitlines()) != 1 or len(text.encode("utf-8")) > 1023:
            raise Failure("ceph.secret", "The bind password in the Secret `%s` is empty, has a blank at its start or "
                          "end, more than one line or more than 1023 bytes." % ldap["bindPasswordRef"])


def find(call, ceph, ours):
    """The id of the zone. "" when only other parts of a gateway are there, and `None` without any."""
    zone, names = call.spec["config"]["zone"], pools.every(ceph)
    # `radosgw-admin` makes this pool even when it only lists. So look for the pool first.
    if ROOT in names:
        there = _layout(ceph)
        if zone in there["zone"]:
            return _zone(call, ceph)["id"]
        if any(there.values()) or ours:
            return ""
    left = _own_pools(call, names) or set(services_of(call)) & set(ceph.running())
    return "" if left else None


def make(call, ceph, found, made):
    config, stretch = call.spec["config"], shell.cluster(call).get("stretch")
    realm, group, zone = config["realm"], config["zoneGroup"], config["zone"]
    in_realm, in_group = ["--rgw-realm=" + realm], ["--rgw-realm=" + realm, "--rgw-zonegroup=" + group]
    call.step("Making the zone")
    if stretch:
        _pool(ceph, ROOT)
    there = _layout(ceph)
    _refuse_others(call, there, new=found is None)
    if not there["realm"]:
        ceph.run("radosgw-admin", "realm", "create", *in_realm, "--default")
    if not there["zonegroup"]:
        ceph.run("radosgw-admin", "zonegroup", "create", *in_group, "--master", "--default")
    if not there["zone"]:
        ceph.run("radosgw-admin", "zone", "create", *flags(call.spec), "--master", "--default", secret=True)
    index, rest = zone + ".rgw.buckets.index", zone + ".rgw.buckets.non-ec"
    data = config["pools"]["dataPoolRef"]
    if _placement(_zone(call, ceph)) != (data, index, rest):
        ceph.run("radosgw-admin", "zone", "placement", "modify", *flags(call.spec),
                 "--placement-id=default-placement", "--data-pool=" + data, "--index-pool=" + index,
                 "--data-extra-pool=" + rest, secret=True)
    if not found:
        made(_zone(call, ceph)["id"])
    if stretch:
        # The gateway makes these two only with the first bucket, and step 6 is over then.
        _pool(ceph, index)
        _pool(ceph, rest)
    if not _committed(call, ceph):
        ceph.run("radosgw-admin", "period", "update", "--commit", *in_realm)

    documents = documents_of(call)
    kept = ceph.services()
    if any(shell.differences(one, kept.get(service_name(one), one)) for one in documents):
        # A running gateway takes no other password or key. Nobody uses one that is only half made.
        _stop(call, ceph)
    ceph.apply(documents)
    wait_for(call, "the gateway and its ingress run", lambda: ceph.short(services_of(call)), limit=900, ceph=ceph)
    options = documents[0]["spec"].get("config", {})
    wait_for(call, "each gateway has its options", lambda: _without_options(call, ceph, options), limit=300)
    if stretch:
        for name in [ROOT] + _own_pools(call, pools.every(ceph)):
            pools.protect(ceph, name, pools.STRETCH)
    ingress = documents[1]["spec"]
    wait_for(call, "the gateway answers at its endpoint", lambda: _endpoint(call, ceph, ingress), limit=300,
             code="ceph.endpoint")
    port = ingress["frontend_port"]
    return {"tls": True, "port": port, "objectGateway": "https://%s:%d" % (call.object["facts"]["endpoint"], port)}


def state(call, ceph, found):
    """What is not finished, and the real values."""
    if not found:
        return ["the zone `%s` is missing" % call.spec["config"]["zone"]], {}
    kept, (ingress, rgw) = ceph.services(), services_of(call)
    declared = {"config.pools.dataPoolRef": _placement(_zone(call, ceph))[0]}
    if rgw in kept:
        real = kept[rgw]["spec"]
        for field, option in ("realm", "rgw_realm"), ("zoneGroup", "rgw_zonegroup"), ("zone", "rgw_zone"):
            declared["config." + field] = real.get(option)
        ldap = _ldap_of(real.get("config", {}))
        if _ldap(call.spec):
            declared.update({"authentication.ldap." + field: ldap.get(field) for field in ("bindDN", "users")})
    # A service that is being removed can still run.
    wrong = ["the service `%s` is missing" % name for name in (ingress, rgw) if name not in kept]
    wrong = wrong or ceph.short([ingress, rgw])
    if rgw in kept and ldap and not _ldap(call.spec):  # nobody can read its Secrets, so `capture` cannot write it
        wrong.append("it takes users from a directory that its input does not name")
    if not _committed(call, ceph):
        wrong.append("its period is not committed")
    if shell.cluster(call).get("stretch"):
        names = pools.every(ceph)
        for name in [ROOT] + _own_pools(call, names):
            wrong += pools.unprotected(ceph, names[name], pools.STRETCH)
    if not wrong:
        wrong = _endpoint(call, ceph, kept[ingress]["spec"])
    return wrong, {"ObjectGateway.spec." + path: value for path, value in declared.items()}


def delete(call, ceph, there):
    names, config = pools.every(ceph), call.spec["config"]
    zones = _layout(ceph) if ROOT in names else {"realm": [], "zonegroup": [], "zone": []}
    _refuse_others(call, zones)
    if zones["zone"] and config["zone"] + ".rgw.meta" in names:
        buckets = ceph.json("radosgw-admin", "bucket", "list", *flags(call.spec))
        if buckets:
            raise Failure("ceph.in-use", "The gateway still has the buckets %s." % listed(buckets))
    _stop(call, ceph)
    realm, group = "--rgw-realm=" + config["realm"], "--rgw-zonegroup=" + config["zoneGroup"]
    if zones["zone"]:
        ceph.run("radosgw-admin", "zone", "delete", *flags(call.spec))
    if zones["zonegroup"]:
        ceph.run("radosgw-admin", "zonegroup", "delete", realm, group)
    if zones["realm"]:
        ceph.run("radosgw-admin", "realm", "rm", realm)
    names = pools.every(ceph)
    pools.remove(ceph, _own_pools(call, names) + [name for name in names if name == ROOT])


# Also for users and buckets.

def flags(spec):
    """The zone of a gateway. Without them, `radosgw-admin user list` makes a zone `default` with its own pools."""
    config = spec["config"]
    names = ("realm", config["realm"]), ("zonegroup", config["zoneGroup"]), ("zone", config["zone"])
    return ["--rgw-%s=%s" % one for one in names]


def of(call):
    """The `spec` of the gateway of a user or bucket."""
    return call.objects["ObjectGateway/" + call.spec["objectGatewayRef"]]["spec"]


def has_content(call, ceph):
    """Whether the zone of this user or bucket was ever used. Its users and buckets are in this pool."""
    return of(call)["config"]["zone"] + ".rgw.meta" in pools.every(ceph)


def daemons(ceph, service):
    """The running daemons of the `rgw` service."""
    return [one for one in ceph.json("ceph", "orch", "ps")
            if one.get("service_name") == service and one.get("status") == 1]


def service_name(document):
    return ".".join([document["service_type"]] + ([document["service_id"]] if "service_id" in document else []))


def listed(names):
    more = " and %d more" % (len(names) - 20) if len(names) > 20 else ""
    return ", ".join("`%s`" % name for name in sorted(names)[:20]) + more


# The zone and its pools.

def _layout(ceph):
    """The names of every realm, zone group and zone of the cluster."""
    return {kind: ceph.json("radosgw-admin", kind, "list")[kind + "s"] for kind in ("realm", "zonegroup", "zone")}


def _refuse_others(call, there, new=False):
    config = call.spec["config"]
    own = {"realm": config["realm"], "zonegroup": config["zoneGroup"], "zone": config["zone"]}
    others = ["%s `%s`" % (kind, name) for kind, names in there.items() for name in names
              if new or name != own[kind]]
    if others:
        raise Failure("safety.foreign", "The cluster has a gateway of others: %s." % ", ".join(others))


def _zone(call, ceph):
    # Each command of a zone shows the key of its system user, when it has one.
    return ceph.json("radosgw-admin", "zone", "get", *flags(call.spec), secret=True)


def _placement(zone):
    """The pools for data, index and the rest."""
    found = next(one["val"] for one in zone["placement_pools"] if one["key"] == "default-placement")
    return found["storage_classes"]["STANDARD"]["data_pool"], found["index_pool"], found["data_extra_pool"]


def _committed(call, ceph):
    period = ceph.json("radosgw-admin", "period", "get", "--rgw-realm=" + call.spec["config"]["realm"])
    return period["master_zone"] == _zone(call, ceph)["id"]


def _own_pools(call, names):
    """What the gateway and step 2 made. No StoragePool has such a name: it holds no dot."""
    return sorted(name for name in names if name.startswith(call.spec["config"]["zone"] + ".rgw."))


def _pool(ceph, name):
    if name not in pools.every(ceph):
        pools.new(ceph, name, pools.STRETCH[2])
    pools.protect(ceph, name, pools.STRETCH)
    pools.enable(ceph, pools.every(ceph)[name], "rgw")


# The two services.

def _ldap(spec):
    return spec.get("authentication", {}).get("ldap", {})


def services_of(call):
    """The names of the ingress and of the `rgw` service, in the order of their removal."""
    name = call.spec["config"]["serviceRef"]
    return [service_name(one) for one in shell.cluster(call)["config"]["services"]
            if one["service_type"] == "ingress" and one["spec"]["backend_service"] == name] + [name]


def documents_of(call):
    """The documents of the `rgw` service and its ingress."""
    config, declared = call.spec["config"], shell.cluster(call)["config"]["services"]
    ingress, rgw = (copy.deepcopy(next(one for one in declared if service_name(one) == name))
                    for name in services_of(call))
    ingress["spec"].update(ssl_cert=call.secret(config["certificateRef"], "tls.crt"),
                           ssl_key=call.secret(config["certificateRef"], "tls.key"))
    rgw["spec"].update(rgw_realm=config["realm"], rgw_zonegroup=config["zoneGroup"], rgw_zone=config["zone"])
    options, ldap = {}, _ldap(call.spec)
    if config.get("sts"):
        options.update(rgw_s3_auth_use_sts="true", rgw_sts_key=call.secret(config["sts"]["keyRef"]))
    if ldap:
        server, users = call.objects["LDAPServer/" + ldap["serverRef"]]["spec"], ldap["users"]
        options.update(rgw_s3_auth_use_ldap="true", rgw_ldap_uri=" ".join(server["urls"]),
                       rgw_ldap_binddn=ldap["bindDN"], rgw_ldap_secret=CONTAINER + "bind",
                       rgw_ldap_searchdn=users["baseDN"], rgw_ldap_dnattr=users["nameAttribute"])
        if users.get("filter"):
            options["rgw_ldap_searchfilter"] = "(&%s(%s=@USERNAME@))" % (users["filter"], users["nameAttribute"])
        files, authority = {CONTAINER + "bind": call.secret(ldap["bindPasswordRef"])}, SYSTEM_TRUST
        if server.get("trustBundleRef"):
            authority = CONTAINER + "ca.pem"
            files[authority] = call.secret(server["trustBundleRef"])
        # The gateway sets neither trust nor a time limit itself, so the file of the LDAP library does.
        files["/etc/openldap/ldap.conf"] = LDAP_CONF % authority
        rgw["custom_configs"] = [{"mount_path": path, "content": content} for path, content in files.items()]
    if options:
        rgw["spec"]["config"] = options
    return [rgw, ingress]


def _ldap_of(options):
    """The real values behind the options of a gateway, in the fields of the input."""
    if "rgw_ldap_binddn" not in options:
        return {}
    users = {"baseDN": options.get("rgw_ldap_searchdn"), "nameAttribute": options.get("rgw_ldap_dnattr")}
    text, end = options.get("rgw_ldap_searchfilter"), "(%s=@USERNAME@))" % users["nameAttribute"]
    if text:
        users["filter"] = text[2:-len(end)] if text.startswith("(&") and text.endswith(end) else text
    return {"bindDN": options["rgw_ldap_binddn"], "users": users}


def _stop(call, ceph):
    """Removes the ingress and then the gateway, each until its last daemon is gone."""
    for name in services_of(call):
        if name in ceph.running():
            ceph.run("ceph", "orch", "rm", name)
            wait_for(call, "no daemon of `%s` is left" % name,
                     lambda: ["it still runs"] if name in ceph.running() else [], limit=900, ceph=ceph)


def _without_options(call, ceph, options):
    """Which option a running daemon lacks. cephadm ignores one that it does not know (CEPH-RESOURCES-89)."""
    service = call.spec["config"]["serviceRef"]
    running = daemons(ceph, service)
    missing = [] if running else ["`%s` runs nowhere" % service]
    for one in running:
        name = "client.rgw." + one["daemon_id"]
        shown = ceph.run("ceph", "config", "show", name, "--format", "json", secret=True, check=False)
        real = {} if shown.code else {option["name"]: option["value"] for option in json.loads(shown.out)}
        # Only the names: one of the values is a key.
        lacking = [option for option in options if real.get(option) != options[option]]
        missing += ["`%s` does not have %s as declared" % (name, listed(lacking))] if lacking else []
    return missing


def _endpoint(call, ceph, ingress):
    """Why the endpoint does not serve the gateway, as seen from the administration host (CEPH-RESOURCES-90)."""
    certificate = call.spec["config"]["certificateRef"]
    authority = call.secret(certificate, "ca.crt") if "ca.crt" in call.secrets[certificate] else ""
    wrong = ceph.on_host(lambda host: host.program(s3.check_endpoint, {
        "name": call.object["facts"]["endpoint"], "address": ingress["virtual_ip"].split("/")[0],
        "port": ingress["frontend_port"], "authority": authority}, timeout=120))
    return [wrong] if wrong else []
