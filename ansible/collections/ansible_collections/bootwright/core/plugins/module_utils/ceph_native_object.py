"""Fixed Ceph object gateway worker phases, shipped beside the core worker as source.

A gateway request carries one CephObjectGateway: its realm, zone group and zone, created with radosgw-admin and never
with --default (src/rgw/radosgw-admin/radosgw-admin.cc:5110-5133), its zone's default-placement pools, the period
commit, then its rgw document and the ingress that fronts it applied as one `orch apply -i -` stream. Every radosgw-admin access to the config
store creates the shared `.rgw.root` pool when it is absent (src/rgw/driver/rados/config/impl.h:93,
src/rgw/driver/rados/rgw_tools.cc:24-52), so the pool is proved absent or claimed through monitor commands, and the
claim is written, before the first radosgw-admin call; no radosgw-admin call runs while the pool is absent, so a
recorded realm that is gone refuses with no effect. On a stretch cluster the claiming gateway creates the pool itself, on the stretch rule at
4/2, before that first call, and one ingress fronts the rgw service over both data sites or one at each. The gateway's record is written
only after every name proof passes, before its first create, so a refused name leaves no record. A realm, zone group or zone of the gateway's
names is adopted only under this operation's attempt record. The gateway never reads or creates an object user. A TLS service's
`ssl_cert` and `ssl_key` are bound Secret leaves: the documents are normalized and recorded with fixed placeholders, the leaves are spliced into
the apply stream in memory only, and readiness proves the served leaf by SHA-256. A user request carries one CephObjectUser in its
gateway's zone. The worker reserves a keyless user and installs its declared pair over stdin. Buckets use SigV4 under the
proved owner's key and verify the declared HTTPS endpoint, issuing CA and bound leaf before sending a request. An NFS export of an object user extends the NFS export worker: the NFS manager
and NFS-Ganesha find RGW users through the default realm and its default zone only (src/rgw/driver/rados/rgw_zone.cc:1166-1245,
doc/mgr/nfs.rst:429-430), so its block, the one place Bootwright sets a default, makes its gateway's realm the default realm when none is set
and its zone that realm's default zone, refusing a default realm of another realm before any write. Like the core worker it imports only the
target Python standard library and the core worker modules.
"""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import contextlib
import hashlib
import hmac
import http.client
import ipaddress
import json
import os
import re
import secrets
import socket
import ssl
import stat
import time
import unicodedata
import urllib.parse

from ansible_collections.bootwright.core.plugins.module_utils import ceph_native, ceph_native_nfs, ceph_native_observability, ceph_native_units
from ansible_collections.bootwright.core.plugins.module_utils.ceph_native import (
    Custody, NativeFailure, Refusal, canonical, journal_key, named, read_regular, require, unique_object,
)
from ansible_collections.bootwright.core.plugins.module_utils.ceph_native_observability import (
    MAX_CERTIFICATE, MAX_KEY, MAX_LEAF, PRIVATE_KEY, answers, file_identity, leaf, opened_beneath, proxy_container, served, started_ns,
)

APPLY_PHASES = ("gateway_zone", "gateway_placement", "gateway_service")
UPDATE_PHASES = ("gateway_update", "gateway_redeploy")
UPDATE_READ_PHASES = ("gateway_update_read", "gateway_update_mounts")
PHASES = frozenset(APPLY_PHASES + UPDATE_PHASES + UPDATE_READ_PHASES + ("ingress_firewall", "vip_holder", "gateway_auth_mounts"))
# The update of a held LDAP bind password: the per-attempt key the controller drew, the pinned version's and the current version's keyed
# digests; no other version of the leaf than the current one ever reaches a worker.
UPDATE_KEY = "rgwUpdateKey"
BIND_VARIABLE = "rgwLDAPBindPassword"
CA_VARIABLE = "rgwLDAPCABundle"
STS_VARIABLE = "rgwSTSKey"
KEYED = re.compile(r"[0-9a-f]{64}\Z")
REDEPLOY_WAIT = 480
REDEPLOY_INTERVAL = 5
RADOSGW_ADMIN = "/usr/bin/radosgw-admin"
RGW_ROOT = ".rgw.root"
ROOT_CLAIM = journal_key("rgw-root", "owner")
# A zone pool's PG count (clampPGs in internal/storage/ceph), which the Go PG budget counts for `.rgw.root` too; the autoscaler moves it.
ROOT_PGS = 32
STRETCH_SIZE, STRETCH_MIN_SIZE = 4, 2
# cephadm's RGWSpec members the gateway realizes (src/python-common/ceph/deployment/service_spec.py, RGWSpec).
RGW_MEMBERS = frozenset(("certificate_source", "only_bind_port_on_networks", "rgw_exit_timeout_secs", "rgw_frontend_port", "rgw_frontend_type",
                         "rgw_realm", "rgw_zone", "rgw_zonegroup", "ssl"))
# IngressSpec members an rgw backend's ingress carries (IngressSpec, IBM python3-ceph-common 20.2.1 service_spec.py:2736-2800).
INGRESS_MEMBERS = frozenset(("backend_service", "certificate_source", "first_virtual_router_id", "frontend_port", "health_check_interval", "monitor_port",
                             "ssl", "virtual_interface_networks", "virtual_ip"))
LEAVES = {"/spec/ssl_cert": ("ssl_cert", "gatewayCertificate"), "/spec/ssl_key": ("ssl_key", "gatewayKey")}
# Non-secret stand-ins the SDK normalizes and the records hold in place of the bound leaves.
BOUND = {"ssl_cert": "bootwright-bound:/spec/ssl_cert", "ssl_key": "bootwright-bound:/spec/ssl_key"}
IMAGES = ("haproxy", "keepalived")
LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\Z")
ZONE_ID = ceph_native.SUBVOLUME_UUID
PLACEMENT = "default-placement"
# RGWSpec.get_port: 443 with ssl, else 80 (IBM python3-ceph-common 20.2.1 service_spec.py:1888-1909).
HTTP_PORT = 80
HTTPS_PORT = 443
PENDING = re.compile(r"(?:(?:rgw|http|tls|site|ldap|sts|mount)@rgw|tls@ingress|default@realm|stretch@)\.[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\Z")
MEMBERS = frozenset(("bindings", "dataExtraPool", "dataPool", "documents", "endpoint", "indexPool", "name", "realm", "zone", "zoneGroup", "zonePools"))
# The files and options a gateway's LDAP authentication derives (internal/storage/ceph gateway.go): RGW reads its bind password from a file
# path (rgw_ldap_secret, src/rgw/rgw_ldap.cc parse_rgw_ldap_bindpw) and its LDAP client sets no TLS option or timeout, so libldap reads them from
# ldap.conf; cephadm writes each custom config to custom_config_files/<daemon>/<basename> and bind-mounts it.
LDAP_BIND = "/etc/bootwright/rgw-ldap-bind"
LDAP_CONF = "/etc/openldap/ldap.conf"
LDAP_CA = "/etc/bootwright/rgw-ldap-ca.pem"
SYSTEM_BUNDLE = "/etc/pki/tls/certs/ca-bundle.crt"
AUTH_MEMBERS = frozenset(("bindSecretRef", "server", "trustSecretRef"))
LDAP_OPTIONS = frozenset(("rgw_ldap_binddn", "rgw_ldap_dnattr", "rgw_ldap_searchdn", "rgw_ldap_secret", "rgw_ldap_uri", "rgw_s3_auth_use_ldap"))
LDAP_FILTER = "rgw_ldap_searchfilter"
LDAP_TOKEN = "@USERNAME@"
# RGW's STS key: the raw AES-128 key of 16 letters and digits every RGW of the zone shares (src/rgw/rgw_sts.cc); the gateway binds it, never
# freezes it, so only its placeholder reaches a request, record or comparison.
STS_KEY = "rgw_sts_key"
STS_KEY_PATH = "/spec/config/" + STS_KEY
STS_OPTIONS = frozenset(("rgw_s3_auth_use_sts",))
STS_KEY_FORM = re.compile(r"[A-Za-z0-9]{16}\Z")
MAX_ISSUER = 2048
MAX_OPTION = 4096
# RGW trims the bind password file and reads at most 1023 bytes of it (src/rgw/rgw_ldap.cc parse_rgw_ldap_bindpw).
MAX_BIND = 1023
SPACE = " \t\n\v\f\r"
# The image's ceph user (`id ceph` in the selected IBM image), which owns every file cephadm writes for its daemons.
CEPH_UID = 167
CONFIG_SHOW_ENOENT = 2
MAX_RGW_CONTAINERS = 16
KINDS = ("realm", "zonegroup", "zone")
LISTS = {"realm": "realms", "zonegroup": "zonegroups", "zone": "zones"}
MAX_NAMES = 1024
TOOL_LIMIT = 64 * 1024 * 1024
USER_PHASES = frozenset(("object_user",))
USER_MEMBERS = frozenset(("displayName", "gateway", "name", "realm", "zone", "zoneGroup"))
# the mgr dashboard module creates a system user of this ID in each realm (src/pybind/mgr/dashboard/services/rgw_client.py); a CephObjectUser never takes it.
RESERVED_USERS = ("dashboard",)
MAX_USERS = 65536
MAX_DISPLAY = 256
KEY_LIMIT = 128
MAX_MATERIAL = 4096
MATERIAL_MEMBERS = frozenset(("accessKey", "secretKey", "uid"))
BUCKET_APPLY_PHASES = ("object_bucket",)
BUCKET_PHASES = frozenset(BUCKET_APPLY_PHASES)
BUCKET_MEMBERS = frozenset(("backend", "certificateRef", "endpoint", "gateway", "name", "owner", "policy", "port", "realm", "zone", "zoneGroup"))
MAX_BUCKETS = 65536
MAX_POLICY = 65536
MAX_BUCKET_NAME = 63
# encoding/json escapes these beyond the quote, backslash and control characters that json.dumps escapes too.
GO_ESCAPES = {"<": "\\u003c", ">": "\\u003e", "&": "\\u0026", "\u2028": "\\u2028", "\u2029": "\\u2029"}
MAX_RESPONSE = MAX_POLICY + 1
S3_SERVICE = "s3"
S3_TIMEOUT = 30
SIGNING = "AWS4-HMAC-SHA256"
UNRESERVED = "-_.~"
EMPTY_SHA256 = hashlib.sha256(b"").hexdigest()
S3_CODE = re.compile(rb"<Code>([A-Za-z0-9.]{1,64})</Code>")
S3_MESSAGE = re.compile(rb"<Message>([ -~]{0,256})</Message>")
BUCKET_ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,255}\Z")
EXPORT_USER_MEMBERS = frozenset(("gateway", "name", "realm", "zone", "zoneGroup"))


def label(value):
    return isinstance(value, str) and LABEL.fullmatch(value) is not None


def networks(value):
    require(isinstance(value, list) and 1 <= len(value) <= 8)
    for network in value:
        try:
            require(isinstance(network, str) and str(ipaddress.ip_network(network, strict=True)) == network)
        except ValueError:
            raise Refusal("request") from None


def port(value):
    return type(value) is int and 1 <= value <= 65535


def tls_members(spec):
    """`ssl` is a bool; an inline certificate source needs `ssl`; the leaves themselves are never frozen, only bound."""
    require("ssl" not in spec or type(spec["ssl"]) is bool)
    require("certificate_source" not in spec or spec["certificate_source"] == "inline" and spec.get("ssl") is True)


def validate_spec(spec, gateway):
    """The rgw document's spec: realm, zone group and zone are the gateway's, its frontend members, and TLS only through bindings."""
    require(isinstance(spec, dict) and set(spec) <= RGW_MEMBERS | {"config"})
    tls_members(spec)
    require(spec.get("rgw_realm") == gateway["realm"] and spec.get("rgw_zonegroup") == gateway["zoneGroup"] and spec.get("rgw_zone") == gateway["zone"])
    require("rgw_frontend_port" not in spec or type(spec["rgw_frontend_port"]) is int and 1 <= spec["rgw_frontend_port"] <= 65535)
    require("rgw_frontend_type" not in spec or spec["rgw_frontend_type"] == "beast")
    require("only_bind_port_on_networks" not in spec or type(spec["only_bind_port_on_networks"]) is bool)
    require("rgw_exit_timeout_secs" not in spec or type(spec["rgw_exit_timeout_secs"]) is int and spec["rgw_exit_timeout_secs"] >= 1)


def validate_ingress(spec, backend):
    """The ingress that fronts the rgw document: its backend, a virtual IP interface, its ports and optional keepalived members."""
    require(isinstance(spec, dict) and set(spec) <= INGRESS_MEMBERS)
    require(spec.get("backend_service") == ceph_native_units.service_name(backend))
    try:
        virtual = spec.get("virtual_ip")
        require(isinstance(virtual, str) and "/" in virtual and str(ipaddress.ip_interface(virtual)) == virtual)
    except ValueError:
        raise Refusal("request") from None
    require(port(spec.get("frontend_port")) and port(spec.get("monitor_port")))
    require("first_virtual_router_id" not in spec or type(spec["first_virtual_router_id"]) is int and 1 <= spec["first_virtual_router_id"] <= 255)
    require("health_check_interval" not in spec or isinstance(spec["health_check_interval"], str) and 1 <= len(spec["health_check_interval"]) <= 16)
    if "virtual_interface_networks" in spec:
        networks(spec["virtual_interface_networks"])
    tls_members(spec)


def validate_bindings(gateway, documents):
    """No binding, or both leaves of each TLS service, the one TLS service or every ingress of a stretch cluster, all of one Secret, with an endpoint its
    certificate names."""
    bindings = gateway["bindings"]
    secure = [ceph_native_units.service_name(document) for document in documents if document["spec"].get("ssl") is True]
    require(isinstance(bindings, list) and len(bindings) == 2 * len(secure))
    for binding in bindings:
        require(isinstance(binding, dict) and set(binding) == {"path", "secretRef", "serviceRef"} and binding["path"] in LEAVES)
        require(named(binding["secretRef"]) and isinstance(binding["serviceRef"], str))
    if not bindings:
        return
    require(bindings == sorted(bindings, key=lambda binding: (binding["serviceRef"], binding["path"])))
    require(all({binding["path"] for binding in bindings if binding["serviceRef"] == name} == set(LEAVES) for name in secure))
    require(len({binding["secretRef"] for binding in bindings}) == 1)
    require(sorted({binding["serviceRef"] for binding in bindings}) == sorted(secure) and gateway["endpoint"] != "")


def ldap_conf(trusted):
    """The libldap client file the gateway mounts: the directory's CA bundle, else the image's system bundle, verified in full, with bounds."""
    return "TLS_CACERT " + (LDAP_CA if trusted else SYSTEM_BUNDLE) + "\nTLS_REQCERT demand\nNETWORK_TIMEOUT 3\nTIMEOUT 3\n"


def option_text(value):
    """An RGW option value the request derives: non-empty text of at most MAX_OPTION bytes without control characters."""
    return (isinstance(value, str) and 0 < len(value.encode("utf-8", "surrogatepass")) <= MAX_OPTION
            and not any(unicodedata.category(char) == "Cc" for char in value))


def validate_authentication(gateway):
    """No authentication, or (ldap, sts): an LDAP block naming its server and the Secrets its bind password and optional trust bundle come
    from, an STS block naming its key's Secret or both."""
    if "authentication" not in gateway:
        return None, None
    authentication = gateway["authentication"]
    require(isinstance(authentication, dict) and authentication and set(authentication) <= {"ldap", "sts"})
    ldap, sts = authentication.get("ldap"), authentication.get("sts")
    if ldap is not None:
        require(isinstance(ldap, dict) and {"bindSecretRef", "server"} <= set(ldap) <= AUTH_MEMBERS)
        require(all(named(ldap[key]) for key in ldap))
    if sts is not None:
        require(isinstance(sts, dict) and set(sts) == {"keySecretRef"} and named(sts["keySecretRef"]))
    return ldap, sts


def validate_auth_document(document, ldap):
    """The rgw document's derived custom configs: exactly the bind file, ldap.conf and, with a trust bundle, the CA file, only ldap.conf with content."""
    if ldap is None:
        require("custom_configs" not in document)
        return
    mounts = [{"mount_path": LDAP_BIND}, {"content": ldap_conf("trustSecretRef" in ldap), "mount_path": LDAP_CONF}]
    if "trustSecretRef" in ldap:
        mounts.append({"mount_path": LDAP_CA})
    require(document.get("custom_configs") == mounts)


def validate_auth_spec(spec, ldap, sts):
    """The rgw spec's derived config: exactly the LDAP options, the bind file path and a search filter holding the user token once, and
    with STS its switch; the STS key itself is bound, so the request never holds it."""
    if ldap is None and sts is None:
        require("config" not in spec)
        return
    config = spec.get("config")
    require(isinstance(config, dict) and all(option_text(value) for value in config.values()))
    keys = set(config)
    if sts is not None:
        require(STS_OPTIONS <= keys and config["rgw_s3_auth_use_sts"] == "true")
        keys -= STS_OPTIONS
    if ldap is None:
        require(not keys)
        return
    require(keys in (LDAP_OPTIONS, LDAP_OPTIONS | {LDAP_FILTER}))
    require(config["rgw_ldap_secret"] == LDAP_BIND and config["rgw_s3_auth_use_ldap"] == "true")
    require(all(url.startswith("ldaps://") for url in config["rgw_ldap_uri"].split(" ")))
    require(LDAP_FILTER not in config or config[LDAP_FILTER].count(LDAP_TOKEN) == 1)


def validate_document(document, kind, request, hosts):
    """One placed document of its type, listed in `delegated` with exactly its hosts."""
    members = ceph_native_units.DOCUMENT_MEMBERS | ({"custom_configs"} if kind == "rgw" else set())
    require(isinstance(document, dict) and {"placement", "service_id", "service_type", "spec"} <= set(document) <= members)
    require(document["service_type"] == kind and named(document["service_id"]))
    placement = document["placement"]
    require(isinstance(placement, dict) and "hosts" in placement and set(placement) <= {"hosts", "count"})
    listed = placement["hosts"]
    names = [host["name"] for host in hosts]
    require(isinstance(listed, list) and bool(listed) and all(isinstance(host, str) and host in names for host in listed))
    require(len(set(listed)) == len(listed))
    require("count" not in placement or type(placement["count"]) is int and placement["count"] >= 1)
    delegated = {entry["name"]: entry["hosts"] for entry in request.get("delegated", [])}
    require(delegated.get(ceph_native_units.service_name(document)) == listed)
    if "networks" in document:
        networks(document["networks"])


def validate(request, hosts):
    """One gateway: its native names, its frozen pools and endpoint, its rgw document, the ingress that fronts it and their TLS bindings."""
    gateway = request.get("gateway")
    require(isinstance(gateway, dict) and MEMBERS <= set(gateway) <= MEMBERS | {"authentication"})
    ldap, sts = validate_authentication(gateway)
    require(named(gateway["name"]) and label(gateway["name"]))
    require(all(label(gateway[key]) for key in ("realm", "zoneGroup", "zone")))
    placement = [gateway[key] for key in ("indexPool", "dataPool", "dataExtraPool")]
    require(all(named(pool) for pool in placement))
    pools = gateway["zonePools"]
    require(isinstance(pools, list) and 1 <= len(pools) <= 16 and all(named(pool) for pool in pools) and pools == sorted(set(pools)))
    require(set(placement) <= set(pools))
    endpoint = gateway["endpoint"]
    require(isinstance(endpoint, str) and (endpoint == "" or len(endpoint) <= 253 and all(label(part) for part in endpoint.split("."))))
    documents = gateway["documents"]
    stretch = request.get("stretch")
    require(isinstance(documents, list) and 1 <= len(documents) <= (1 + len(stretch["dataSites"]) if stretch else 2))
    validate_document(documents[0], "rgw", request, hosts)
    validate_spec(documents[0]["spec"], gateway)
    validate_auth_document(documents[0], ldap)
    validate_auth_spec(documents[0]["spec"], ldap, sts)
    for ingress in documents[1:]:
        validate_document(ingress, "ingress", request, hosts)
        validate_ingress(ingress["spec"], documents[0])
        require(documents[0]["spec"].get("ssl") is not True)
        require(all(ingress["spec"].get(member) == documents[1]["spec"].get(member) for member in ("frontend_port", "ssl")))
        auxiliary = request.get("auxiliary", [])
        require(isinstance(auxiliary, list) and set(IMAGES) <= {entry.get("name") for entry in auxiliary if isinstance(entry, dict)})
    if stretch is not None and len(documents) > 1:
        sites = [{site_of(request, name) for name in ingress["placement"]["hosts"]} for ingress in documents[1:]]
        stretched = (len(sites) == 1 and sorted(sites[0]) == stretch["dataSites"]
                     and documents[1]["placement"].get("count", len(documents[1]["placement"]["hosts"])) == len(documents[1]["placement"]["hosts"]))
        per_site = (len(sites) == len(stretch["dataSites"]) and all(len(held) == 1 for held in sites)
                    and sorted(site for held in sites for site in held) == stretch["dataSites"])
        require(stretched or per_site)
    validate_bindings(gateway, documents)
    front = documents[1:] or documents[:1]
    require(ldap is None and sts is None or all(document["spec"].get("ssl") is True for document in front))


def site_of(request, name):
    """A host's data site on a stretch cluster: its failure-domain location, empty for the tiebreaker."""
    host = next((host for host in request["hosts"] if host["name"] == name), None)
    require(host is not None)
    return host["location"].get(request["stretch"]["failureDomain"], "")


def display_name(value):
    """Text of at most 256 bytes without control characters, as admission admits, and not beginning with `-`, which radosgw-admin's
    argument parsing would take for an option."""
    return (isinstance(value, str) and 0 < len(value.encode("utf-8")) <= MAX_DISPLAY and not value.startswith("-")
            and not any(unicodedata.category(c) == "Cc" or c in "\u2028\u2029" for c in value))


def visible(key):
    """An S3 key as Bootwright retains it: 1 to 128 visible ASCII characters other than `&`, `<` and `>`, which the controller's canonical
    JSON escapes. radosgw-admin generates 20 of 0-9A-Z and 40 of A-Za-z0-9 (src/rgw/driver/rados/rgw_user.h:22-23,
    src/common/random_string.cc); Bootwright never pins that format."""
    return isinstance(key, str) and 0 < len(key) <= KEY_LIMIT and all("!" <= c <= "~" and c not in "&<>" for c in key)


def configuration(value):
    return hashlib.sha256(value.encode("utf-8")).hexdigest()


def validate_change(body, members):
    require(isinstance(body, dict) and members <= set(body) <= members | {"previous"})
    if "previous" in body:
        previous = body["previous"]
        require(isinstance(previous, dict) and set(previous) == {"config", "id"} and ceph_native.digest(previous["config"])
                and isinstance(previous["id"], str) and BUCKET_ID.fullmatch(previous["id"]))


def validate_user(request, hosts):
    """One object user of one gateway: its native user ID, never the reserved `dashboard`, its display name and its gateway's names."""
    del hosts
    user = request.get("objectUser")
    validate_change(user, USER_MEMBERS)
    require(named(user["name"]) and label(user["name"]) and user["name"] not in RESERVED_USERS)
    require(named(user["gateway"]) and label(user["gateway"]) and all(label(user[key]) for key in ("realm", "zoneGroup", "zone")))
    require(display_name(user["displayName"]))


def validate_export_user(user):
    """The object user an NFS export serves: its native user ID and its gateway's names, as the user's own block froze them."""
    require(isinstance(user, dict) and set(user) == EXPORT_USER_MEMBERS)
    require(named(user["name"]) and label(user["name"]) and user["name"] not in RESERVED_USERS)
    require(named(user["gateway"]) and label(user["gateway"]) and all(label(user[key]) for key in ("realm", "zoneGroup", "zone")))


def user_material(data, uid, reason="object-user-identity"):
    """The retained key pair: canonical JSON of exactly {accessKey, secretKey, uid} for this user."""
    try:
        require(isinstance(data, bytes) and 0 < len(data) <= MAX_MATERIAL, reason)
        value = json.loads(data, object_pairs_hook=unique_object)
        require(isinstance(value, dict) and set(value) == MATERIAL_MEMBERS and value["uid"] == uid, reason)
        require(visible(value["accessKey"]) and visible(value["secretKey"]) and canonical(value) == data, reason)
        return value
    except (ValueError, UnicodeError, TypeError):
        raise Refusal(reason) from None


def validate_bucket(request, hosts):
    """Every bucket requires a named HTTPS endpoint, a bound certificate and a canonical policy or no policy."""
    del hosts
    bucket = request.get("objectBucket")
    validate_change(bucket, BUCKET_MEMBERS)
    require(named(bucket["name"]) and label(bucket["name"]) and 3 <= len(bucket["name"]) <= MAX_BUCKET_NAME)
    require(named(bucket["owner"]) and label(bucket["owner"]) and bucket["owner"] not in RESERVED_USERS)
    require(named(bucket["gateway"]) and label(bucket["gateway"]) and all(label(bucket[key]) for key in ("realm", "zoneGroup", "zone")))
    require(isinstance(bucket["backend"], str) and bucket["backend"].startswith("rgw.") and named(bucket["backend"][4:]))
    require(port(bucket["port"]))
    endpoint, certificate = bucket["endpoint"], bucket["certificateRef"]
    require(named(certificate))
    require(isinstance(endpoint, str) and 0 < len(endpoint) <= 253 and all(label(part) for part in endpoint.split(".")))
    policy_text(bucket["policy"])


def refuse_number(unused):
    raise ValueError("a number that is not an integer")


def policy_value(value):
    """The values the declared policy may hold, as the planner freezes them: strings, int64 integers, booleans, lists and mappings."""
    kind = type(value)
    if kind is dict:
        for item in value.values():
            policy_value(item)
    elif kind is list:
        for item in value:
            policy_value(item)
    else:
        require(kind in (str, bool) or kind is int and -(2 ** 63) <= value < 2 ** 63)


def policy_shape(value):
    """A native IAM policy document: a mapping with a Version and a Statement, one mapping or a list, that is not empty."""
    statement = value.get("Statement")
    require(isinstance(value.get("Version"), str) and value["Version"] != "" and isinstance(statement, (dict, list)) and len(statement) > 0)


def policy_text(policy):
    """The bucket's policy: empty, or the exact encoding/json text of one policy document, no longer than MAX_POLICY bytes and holding no
    null or non-integer number."""
    require(isinstance(policy, str))
    if policy == "":
        return
    try:
        require(len(policy.encode("utf-8")) <= MAX_POLICY)
        value = json.loads(policy, parse_float=refuse_number, parse_constant=refuse_number)
        require(isinstance(value, dict))
        policy_value(value)
        policy_shape(value)
        text = json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
        for character, escape in GO_ESCAPES.items():
            text = text.replace(character, escape)
        require(text == policy)
    except (ValueError, RecursionError):
        raise Refusal("request") from None


def bucket_material(request, phase, private):
    """Trust only the terminating service's CA, DNS name and bound leaf."""
    require(isinstance(private, dict), "material")
    if phase not in BUCKET_PHASES | {"observe", "destroy"}:
        require(not private, "material")
        return None
    require(set(private) == {"gatewayCertificate", "gatewayCA"} and request["objectBucket"]["certificateRef"], "material")
    return gateway_tls(private)


def gateway_tls(private):
    ca = private["gatewayCA"]
    cert = private["gatewayCertificate"]
    require(isinstance(ca, str) and 0 < len(ca) <= MAX_CERTIFICATE and not PRIVATE_KEY.search(ca)
            and isinstance(cert, str) and not PRIVATE_KEY.search(cert), "material")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.minimum_version = ssl.TLSVersion.TLSv1_2
    context.hostname_checks_common_name = False
    try:
        context.load_verify_locations(cadata=ca)
    except (OSError, ValueError, TypeError):
        raise Refusal("material") from None
    return context, hashlib.sha256(leaf(cert)).digest()


def amz_quote(value):
    return urllib.parse.quote(value, safe=UNRESERVED)


def canonical_query(query):
    """Each name=value pair URI-encoded and sorted; a name without `=` has an empty value."""
    pairs = []
    for part in query.split("&") if query else ():
        name, unused, value = part.partition("=")
        pairs.append((amz_quote(urllib.parse.unquote(name)), amz_quote(urllib.parse.unquote(value))))
    return "&".join(name + "=" + value for name, value in sorted(pairs))


def canonical_request(method, path, query, headers, payload_hash):
    """AWS Signature Version 4 canonical request: S3 paths are encoded once and never normalized; header names lowercased and sorted, values
    trimmed with inner runs of spaces collapsed."""
    entries = sorted((name.lower(), " ".join(value.split())) for name, value in headers.items())
    signed = ";".join(name for name, unused in entries)
    lines = [method, urllib.parse.quote(path, safe="/" + UNRESERVED), canonical_query(query)]
    lines += [name + ":" + value for name, value in entries]
    return "\n".join(lines + ["", signed, payload_hash]), signed


def sigv4(method, path, query, headers, payload_hash, pair, region, service, stamp):
    """The Authorization value of one request under Signature Version 4: headers must hold host and x-amz-date equal to stamp."""
    request, signed = canonical_request(method, path, query, headers, payload_hash)
    scope = stamp[:8] + "/" + region + "/" + service + "/aws4_request"
    text = "\n".join((SIGNING, stamp, scope, hashlib.sha256(request.encode("utf-8")).hexdigest()))
    key = ("AWS4" + pair["secretKey"]).encode("utf-8")
    for part in (stamp[:8], region, service, "aws4_request"):
        key = hmac.new(key, part.encode("utf-8"), hashlib.sha256).digest()
    signature = hmac.new(key, text.encode("utf-8"), hashlib.sha256).hexdigest()
    return SIGNING + " Credential=" + pair["accessKey"] + "/" + scope + ", SignedHeaders=" + signed + ", Signature=" + signature


class Unanswered(Exception):
    """A request was sent, in whole or in part, and no complete answer came back: the daemon may have acted on it."""


def s3_exchange(address, number, method, path, query, body, pair, region, *, tls, clock=time.time):
    """Verify chain, hostname and pinned leaf before sending. Never replay an unanswered request."""
    host = address + ":" + str(number)
    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime(clock()))
    digest = hashlib.sha256(body).hexdigest()
    headers = {"host": host, "x-amz-content-sha256": digest, "x-amz-date": stamp}
    headers["authorization"] = sigv4(method, path, query, headers, digest, pair, region, S3_SERVICE, stamp)
    target = path + ("?" + query if query else "")
    lines = [method + " " + target + " HTTP/1.1"] + [name + ": " + value for name, value in sorted(headers.items())]
    data = ("\r\n".join(lines + ["content-length: " + str(len(body)), "connection: close", "", ""])).encode("ascii") + body
    sent = False
    try:
        with contextlib.ExitStack() as stack:
            channel = stack.enter_context(socket.create_connection((address, number), timeout=S3_TIMEOUT))
            context, pin = tls
            channel = stack.enter_context(context.wrap_socket(channel, server_hostname=address))
            presented = channel.getpeercert(binary_form=True)
            if not isinstance(presented, bytes) or not hmac.compare_digest(hashlib.sha256(presented).digest(), pin):
                return None
            sent = True
            channel.sendall(data)
            response = http.client.HTTPResponse(channel, method=method)
            stack.callback(response.close)
            response.begin()
            answer = response.read(MAX_RESPONSE + 1)
    except (OSError, ValueError, http.client.HTTPException):
        if sent:
            raise Unanswered(address) from None
        return None
    if len(answer) > MAX_RESPONSE:
        return response.status, "", "", None
    code, message = S3_CODE.search(answer), S3_MESSAGE.search(answer)
    return (response.status, code[1].decode("ascii") if code else "", message[1].decode("ascii") if message else "",
            answer if 200 <= response.status < 300 else None)


def frontends(request):
    """Each ingress that fronts the gateway, on a stretch cluster one over every data site or one per data site, with its client port, the
    ingress frontend port."""
    return [(document, document["spec"]["frontend_port"]) for document in request["gateway"]["documents"][1:]]


def auth_variables(gateway):
    """The material variables of the gateway's authentication leaves: the LDAP bind password and, with a trust bundle, the CA bundle; the
    STS key."""
    authentication = gateway.get("authentication", {})
    ldap = authentication.get("ldap")
    leaves = {}
    if ldap is not None:
        leaves["/custom_configs/0/content"] = BIND_VARIABLE
        if "trustSecretRef" in ldap:
            leaves["/custom_configs/2/content"] = CA_VARIABLE
    if "sts" in authentication:
        leaves[STS_KEY_PATH] = STS_VARIABLE
    return leaves


def sts_key(value):
    """An STS key RGW accepts: exactly 16 letters and digits."""
    return isinstance(value, str) and STS_KEY_FORM.match(value) is not None


def bind_password(value):
    """A bind password RGW reads back unchanged: one line of 1 to 1023 bytes of UTF-8 without leading or trailing whitespace."""
    try:
        data = value.encode("utf-8") if isinstance(value, str) else b""
    except UnicodeError:
        return False
    return 0 < len(data) <= MAX_BIND and not any(char in value for char in "\x00\r\n") and value[0] not in SPACE and value[-1] not in SPACE


def material(request, phase, private):
    """The bound leaves a phase may hold: certificate, key and the LDAP leaves to the service apply, the certificate to observation and
    removal."""
    require(isinstance(private, dict), "material")
    expected = set()
    if request["gateway"]["bindings"]:
        expected = {"gateway_service": {"gatewayCertificate", "gatewayKey"}, "observe": {"gatewayCertificate"},
                    "destroy": {"gatewayCertificate"}}.get(phase, set())
        expected |= {"gateway_update": {"gatewayCertificate", "gatewayKey"}, "gateway_update_read": {"gatewayCertificate"}}.get(phase, set())
        if "gatewayCertificate" in expected:
            expected.add("gatewayCA")
    auth = set(auth_variables(request["gateway"]).values())
    if phase in ("gateway_service", "gateway_update", "gateway_update_read"):
        expected |= auth
    digests = set()
    if phase in ("gateway_update", "gateway_update_read"):
        require(bool(auth), "material")
        digests = {UPDATE_KEY} | {name + "Pinned" for name in auth}
    if phase == "gateway_update_mounts":
        mounted = auth & {BIND_VARIABLE, CA_VARIABLE}
        require(bool(mounted), "material")
        digests = {UPDATE_KEY} | {name + version for name in mounted for version in ("Current", "Pinned")}
    require(set(private) == expected | digests, "material")
    for name in digests:
        require(isinstance(private[name], str) and KEYED.fullmatch(private[name]) is not None, "material")
    if "rgwLDAPBindPassword" in private:
        require(bind_password(private["rgwLDAPBindPassword"]), "material")
    if "rgwSTSKey" in private:
        require(sts_key(private["rgwSTSKey"]), "material")
    if "rgwLDAPCABundle" in private:
        bundle = private["rgwLDAPCABundle"]
        require(isinstance(bundle, str) and 0 < len(bundle.encode("utf-8")) <= MAX_CERTIFICATE, "material")
        leaf(bundle)
    if "gatewayCertificate" in private:
        gateway_tls(private)
    if "gatewayKey" in private:
        key = private["gatewayKey"]
        require(isinstance(key, str) and len(key.encode("utf-8")) <= MAX_KEY and PRIVATE_KEY.search(key) is not None, "material")
    return private


def zone_pools(value):
    """Every pool a zone names: each non-empty value of a `*_pool` or `domain_root` member, cut at its namespace."""
    found = set()
    if isinstance(value, dict):
        for key, item in value.items():
            if isinstance(item, str) and isinstance(key, str) and (key.endswith("_pool") or key == "domain_root"):
                if item:
                    found.add(item.partition(":")[0])
            else:
                found |= zone_pools(item)
    elif isinstance(value, list):
        for item in value:
            found |= zone_pools(item)
    return found


def text(value):
    return value if isinstance(value, str) else ""


def default_placement(zone):
    """The default-placement index, STANDARD data and data-extra pools; `placement_pools` reads as a list of key/val entries or a mapping."""
    entries = zone.get("placement_pools") if isinstance(zone, dict) else None
    if isinstance(entries, list):
        entries = {entry.get("key"): entry.get("val") for entry in entries if isinstance(entry, dict) and isinstance(entry.get("key"), str)}
    target = entries.get(PLACEMENT) if isinstance(entries, dict) else None
    if not isinstance(target, dict):
        return "", "", ""
    classes = target.get("storage_classes")
    standard = classes.get("STANDARD") if isinstance(classes, dict) else None
    data = text(standard.get("data_pool")) if isinstance(standard, dict) else ""
    return text(target.get("index_pool")), data, text(target.get("data_extra_pool"))


def identities(value):
    """The IDs of a zone group's zones or a period's zone groups: a list of objects or IDs, or a mapping of them."""
    entries = list(value.values()) if isinstance(value, dict) else value if isinstance(value, list) else []
    return {entry.get("id") if isinstance(entry, dict) else entry for entry in entries if isinstance(entry, (dict, str))}


class ObjectWorker(ceph_native_units.UnitWorker):
    """The core worker with one object gateway's zone, placement and service phases and its observation."""

    OWN_MEMBER = "gateway"

    tls = None
    stored_sts_key = None

    def gateway(self):
        return self.request["gateway"]

    def unit_key(self):
        return "gateway-" + self.gateway()["name"]

    def ingress_frontend(self):
        """The ingress whose placement holds this host; a gateway has one ingress, or per-site ingresses holding disjoint hosts."""
        return next((found for found in frontends(self.request) if self.host["name"] in found[0]["placement"]["hosts"]), None)

    def ingress_ports(self):
        """A gateway's ingress serves only its client port."""
        return []

    def bound_services(self):
        return sorted({binding["serviceRef"] for binding in self.gateway()["bindings"]})

    def auth_leaves(self):
        return auth_variables(self.gateway())

    def unit_groups(self):
        """Each document; a TLS service's and the rgw document's LDAP leaves hold the placeholders, so the SDK, the records and every
        comparison see no leaf."""
        bound = self.bound_services()
        documents = list(self.gateway()["documents"])
        documents[0] = ceph_native_units.placed(documents[0], sorted(self.auth_leaves()))
        return [[dict(document, spec=dict(document["spec"], **BOUND)) if ceph_native_units.service_name(document) in bound else document]
                for document in documents]

    def leaves(self):
        require(isinstance(self.tls, dict) and "gatewayCertificate" in self.tls, "material")
        return self.tls

    def leaf_digest(self):
        return hashlib.sha256(leaf(self.leaves()["gatewayCertificate"])).hexdigest()

    def splice(self, value):
        """The apply stream's copy of one normalized document, the bound leaves in place of their placeholders; never recorded."""
        name = ceph_native_units.service_name(value)
        if name == self.unit_names()[0] and self.auth_leaves():
            value = self.splice_auth(value)
        if name not in self.bound_services():
            return value
        spec = value.get("spec")
        require(isinstance(spec, dict) and all(spec.get(member) == placeholder for member, placeholder in BOUND.items()), "native-output")
        bound = self.leaves()
        require("gatewayKey" in bound, "material")
        return dict(value, spec=dict(spec, ssl_cert=bound["gatewayCertificate"], ssl_key=bound["gatewayKey"]))

    def splice_auth(self, value):
        """The rgw document with each LDAP leaf in place of its placeholder, from this phase's held material."""
        value = json.loads(canonical(value))
        held = self.tls if isinstance(self.tls, dict) else {}
        for path, variable in sorted(self.auth_leaves().items()):
            present, found = ceph_native_units.leaf(value, path)
            require(present and found == ceph_native_units.placeholder(path), "native-output")
            require(variable in held, "material")
            parts = path.split("/")[1:]
            target = value
            for part in parts[:-1]:
                unused, target = ceph_native_units.step(target, part)
            target[parts[-1]] = held[variable]
        return value

    def tls_specs(self, stored):
        """Each stored TLS service in placeholder form: its leaves omitted, or equal to the bound ones; any other leaf is not this Secret's.
        The rgw service's LDAP leaves likewise, once this operation's attempt record covers it."""
        for bound in self.bound_services():
            stored = self.tls_spec(stored, bound)
        return self.auth_spec(stored)

    def auth_spec(self, stored):
        """The stored rgw service with its LDAP leaves in placeholder form when each is a string equal to the held one (any string where the
        phase holds none); a differing leaf is not its Secret's. A stored service missing a leaf stays as stored, so the record checks refuse it.
        Only a service this operation's attempt record covers is compared, so a foreign one is refused as foreign first."""
        leaves = self.auth_leaves()
        name = self.unit_names()[0]
        value = stored.get(name)
        if not leaves or not isinstance(value, dict) or self.markers.read(journal_key("service", "attempt", name)) is None:
            return stored
        held = {key: item for key, item in (self.tls or {}).items() if key in leaves.values()}
        found = [(path, variable) + ceph_native_units.leaf(value, path) for path, variable in sorted(leaves.items())]
        if not all(present and isinstance(current, str) for unused, unused_variable, present, current in found):
            return stored
        for path, variable, unused, current in found:
            same = bool(current) and (variable not in held or hmac.compare_digest(
                current.encode("utf-8", "surrogatepass"), held[variable].encode("utf-8", "surrogatepass")))
            if not same or path == STS_KEY_PATH and not sts_key(current):
                raise NativeFailure("object-auth-credential", self.native_coordinate(), name + " " + path, secrets=tuple(held.values()) + (current,))
            if path == STS_KEY_PATH:
                self.stored_sts_key = current
        return dict(stored, **{name: ceph_native_units.placed(value, sorted(leaves))})

    def tls_spec(self, stored, bound):
        value = stored.get(bound)
        spec = value.get("spec") if isinstance(value, dict) else None
        if not isinstance(spec, dict):
            return stored
        held = self.leaves()

        def same(member, name):
            return isinstance(spec.get(member), str) and hmac.compare_digest(spec[member].encode("utf-8"), held[name].encode("utf-8"))

        omitted = "ssl_cert" not in spec and "ssl_key" not in spec
        key = same("ssl_key", "gatewayKey") if "gatewayKey" in held else isinstance(spec.get("ssl_key"), str)
        if not omitted and not (same("ssl_cert", "gatewayCertificate") and key):
            raise NativeFailure("object-endpoint-certificate", self.native_coordinate(), bound)
        return dict(stored, **{bound: dict(value, spec=dict(spec, **BOUND))})

    def ingress_images(self):
        """With an ingress, the settings block's frozen haproxy and keepalived settings hold; the gateway only reads them."""
        if len(self.gateway()["documents"]) < 2:
            return
        unused, held = self.image_settings()
        missing = sorted(self.image_key(name) for name in IMAGES if self.image_key(name) not in held)
        if missing:
            raise NativeFailure("foreign-image", self.native_coordinate(), ", ".join(missing))

    def unit_names(self):
        return [ceph_native_units.service_name(document) for document in self.gateway()["documents"]]

    def record(self, suffix):
        return journal_key("gateway", suffix, self.gateway()["name"])

    def frozen(self, kind):
        return self.gateway()[{"realm": "realm", "zonegroup": "zoneGroup", "zone": "zone"}[kind]]

    def site(self, *kinds):
        options = {"realm": "--rgw-realm", "zonegroup": "--rgw-zonegroup", "zone": "--rgw-zone"}
        return tuple(token for kind in kinds for token in (options[kind], self.frozen(kind)))

    def intent(self):
        gateway = self.gateway()
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "gateway": gateway["name"], "realm": gateway["realm"],
                "zoneGroup": gateway["zoneGroup"], "zone": gateway["zone"]}

    def placement_intent(self):
        gateway = self.gateway()
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "gateway": gateway["name"], "indexPool": gateway["indexPool"],
                "dataPool": gateway["dataPool"], "dataExtraPool": gateway["dataExtraPool"], "zonePools": gateway["zonePools"]}

    def root_claim(self):
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "pool": RGW_ROOT}

    def foreign(self, detail):
        return NativeFailure("object-realm-foreign", self.native_coordinate(), detail)

    def radosgw(self, *args, json_result=True):
        """radosgw-admin with the cluster's original admin custody, as `ceph` runs; never a user, key, caps or metadata command."""
        with self.bootstrap_hold():
            return self.command([*self.admin_argv(RADOSGW_ADMIN), "--format", "json", *args], json_result=json_result)

    def tool_digest(self):
        require(os.path.isfile(RADOSGW_ADMIN) and os.access(RADOSGW_ADMIN, os.X_OK), "host-prerequisite")
        return hashlib.sha256(read_regular(RADOSGW_ADMIN, maximum=TOOL_LIMIT)).hexdigest()

    def owned_cluster(self):
        require(self.markers.owned(), "ownership")
        require(self.ceph("fsid") == {"fsid": self.request["fsid"]}, "ownership")

    def root_present(self):
        """`.rgw.root` exists, by monitor command only; when it does, it carries the claim the first gateway wrote."""
        present = any(isinstance(entry, dict) and entry.get("pool_name") == RGW_ROOT for entry in self.pools())
        if present and self.markers.read(ROOT_CLAIM) != self.root_claim():
            raise self.foreign(RGW_ROOT)
        return present

    def listed(self):
        names = {}
        for kind in KINDS:
            value = self.radosgw(kind, "list")
            entries = value.get(LISTS[kind]) if isinstance(value, dict) else None
            require(isinstance(entries, list) and len(entries) <= MAX_NAMES and all(isinstance(name, str) for name in entries), "native-output")
            names[kind] = set(entries)
        return names

    def recorded(self):
        """This gateway's recorded native IDs by kind; an attempt record is always this gateway's intent."""
        ids = {}
        for kind in KINDS:
            attempt = self.markers.read(self.record(kind + "-attempt"))
            require(attempt is None or attempt == self.intent(), "ownership")
            identity = self.markers.read(self.record(kind + "-id"))
            if identity is not None:
                require(isinstance(identity, dict) and set(identity) == {"id"} and isinstance(identity["id"], str)
                        and ZONE_ID.fullmatch(identity["id"]) is not None, "ownership")
                ids[kind] = identity["id"]
        return ids

    def foreign_check(self, names):
        """Before any create: a listed name needs this gateway's record, and a recorded one must still be listed."""
        ids = self.recorded()
        for kind in KINDS:
            name = self.frozen(kind)
            if name in names[kind] and kind not in ids and self.markers.read(self.record(kind + "-attempt")) is None:
                raise self.foreign(kind + " " + name)
            if name not in names[kind] and kind in ids:
                raise self.foreign(kind + " " + name + " is gone")
        return ids

    def get(self, kind):
        arguments = {"realm": ("realm",), "zonegroup": ("realm", "zonegroup"), "zone": ("realm", "zone")}[kind]
        value = self.radosgw(kind, "get", *self.site(*arguments))
        require(isinstance(value, dict), "native-output")
        return value

    def proved(self, kind, value, ids):
        """The entity under its frozen name in its recorded realm, with the recorded ID when one is recorded."""
        identifier = value.get("id")
        require(isinstance(identifier, str) and ZONE_ID.fullmatch(identifier) is not None, "native-output")
        name = self.frozen(kind)
        if value.get("name") != name or kind != "realm" and value.get("realm_id") != ids.get("realm") or ids.get(kind, identifier) != identifier:
            raise self.foreign(kind + " " + name + " changed")
        return identifier

    def master_zone(self, names, ids):
        """Realm, zone group and zone in order: proved by recorded ID, adopted under this gateway's attempt record, or created without --default."""
        creates = {"realm": ("realm", "create") + self.site("realm"),
                   "zonegroup": ("zonegroup", "create") + self.site("realm", "zonegroup") + ("--master",),
                   "zone": ("zone", "create") + self.site("realm", "zonegroup", "zone") + ("--master",)}
        changed = False
        for kind in KINDS:
            if self.frozen(kind) not in names[kind]:
                self.markers.write(self.record(kind + "-attempt"), self.intent())
                self.radosgw(*creates[kind], json_result=False)
                changed = True
            identifier = self.proved(kind, self.get(kind), ids)
            self.markers.write(self.record(kind + "-id"), {"id": identifier})
            ids[kind] = identifier
        return changed

    def member(self, ids):
        value = self.get("zonegroup")
        self.proved("zonegroup", value, ids)
        return ids["zone"] in identities(value.get("zones")) and value.get("master_zone") == ids["zone"]

    def gateway_zone(self):
        """Every proof before any write; the claim, and on a stretch cluster `.rgw.root` on the stretch rule, before any radosgw-admin call; the
        record once no name refuses; then realm, zone group and zone."""
        self.owned_cluster()
        self.ingress_images()
        self.verify_tool()
        digest = self.tool_digest()
        tool = self.markers.read(self.record("tool"))
        require(tool is None or tool == {"sha256": digest}, "artifact")
        present = self.root_present()
        names = self.listed() if present else {kind: set() for kind in KINDS}
        ids = self.foreign_check(names)
        if not present:
            self.markers.write(ROOT_CLAIM, self.root_claim())
        changed = self.stretch_root()
        self.markers.write(self.record("intent"), self.intent())
        self.markers.write(self.record("tool"), {"sha256": digest})
        changed = self.master_zone(names, ids) or changed
        if not self.member(ids):
            self.radosgw("zonegroup", "add", *self.site("realm", "zonegroup", "zone"), "--master", json_result=False)
            changed = True
            require(self.member(ids), "not-ready")
        return {"changed": changed}

    def stretch_root(self):
        """On a stretch cluster, under this cluster's claim and before any radosgw-admin call: `.rgw.root` exists on the stretch rule, created
        here when absent, because radosgw-admin would create it on the default rule; then size 4, min_size 2 and the rgw application. A
        claimed `.rgw.root` on another rule refuses stretch-pools and is never moved."""
        if "stretch" not in self.request:
            return False
        require(self.markers.read(ROOT_CLAIM) == self.root_claim(), "ownership")
        rule = self.rule_dump(self.request["stretch"]["rule"])["rule_id"]
        changed = False
        if self.root_entry() is None:
            # The monitor answers success yet creates nothing for a name beginning with "." unless it is confirmed (B1073).
            self.ceph("osd", "pool", "create", RGW_ROOT, str(ROOT_PGS), str(ROOT_PGS), "replicated", "--rule", self.request["stretch"]["rule"],
                      "--autoscale_mode", "on", "--yes-i-really-mean-it", json_result=False)
            changed = True
        entry = self.root_entry()
        require(entry is not None, "not-ready")
        require(entry.get("crush_rule") == rule, "stretch-pools")
        for field, wanted in (("size", STRETCH_SIZE), ("min_size", STRETCH_MIN_SIZE)):
            if entry.get(field) != wanted:
                self.ceph("osd", "pool", "set", RGW_ROOT, field, str(wanted), json_result=False)
                changed = True
        if "rgw" not in (entry.get("application_metadata") or {}):
            self.ceph("osd", "pool", "application", "enable", RGW_ROOT, "rgw", json_result=False)
            changed = True
        require(self.stretch_root_ready(), "not-ready")
        return changed

    def root_entry(self):
        entries = [entry for entry in self.pools() if isinstance(entry, dict) and entry.get("pool_name") == RGW_ROOT]
        require(len(entries) <= 1, "native-output")
        return entries[0] if entries else None

    def stretch_root_ready(self):
        """Read-only: off a stretch cluster nothing; on one, `.rgw.root` on the stretch rule at 4/2, else stretch-pools for another rule."""
        if "stretch" not in self.request:
            return True
        entry = self.root_entry()
        if entry is None:
            self.pending("stretch@" + RGW_ROOT)
            return False
        require(entry.get("crush_rule") == self.rule_dump(self.request["stretch"]["rule"])["rule_id"], "stretch-pools")
        held = (entry.get("size"), entry.get("min_size")) == (STRETCH_SIZE, STRETCH_MIN_SIZE)
        if not held:
            self.pending("stretch@" + RGW_ROOT)
        return held

    def proved_records(self):
        """The owned cluster, this gateway's record and all three recorded IDs, each still listed under its name."""
        self.owned_cluster()
        require(self.markers.read(self.record("intent")) == self.intent(), "ownership")
        ids = self.foreign_check(self.listed() if self.root_present() else {kind: set() for kind in KINDS})
        require(len(ids) == len(KINDS), "ownership")
        return ids

    def zone(self, ids):
        value = self.get("zone")
        self.proved("zone", value, ids)
        return value

    def zone_check(self, zone):
        """Every pool the zone names is planned, and default-placement holds exactly the frozen pools; never the zone's content."""
        gateway = self.gateway()
        unplanned = sorted(zone_pools(zone) - set(gateway["zonePools"]))
        if unplanned:
            raise NativeFailure("object-zone-pools", self.native_coordinate(), ", ".join(unplanned))
        if default_placement(zone) != (gateway["indexPool"], gateway["dataPool"], gateway["dataExtraPool"]):
            raise NativeFailure("object-zone-pools", self.native_coordinate(), PLACEMENT)

    def committed(self, ids):
        period = self.radosgw("period", "get", *self.site("realm"))
        require(isinstance(period, dict), "native-output")
        if (period.get("realm_id"), period.get("master_zonegroup"), period.get("master_zone")) != (ids["realm"], ids["zonegroup"], ids["zone"]):
            return False
        groups = period.get("period_map", {}).get("zonegroups") if isinstance(period.get("period_map"), dict) else None
        entries = list(groups.values()) if isinstance(groups, dict) else groups if isinstance(groups, list) else []
        return any(isinstance(group, dict) and group.get("id") == ids["zonegroup"] and ids["zone"] in identities(group.get("zones"))
                   for group in entries)

    def gateway_placement(self):
        """Bind the frozen pools to default-placement, refuse an unplanned zone pool, then commit the period; RGW is not applied yet."""
        ids = self.proved_records()
        gateway = self.gateway()
        zone = self.zone(ids)
        flags = []
        for flag, current, wanted in zip(("--index-pool", "--data-pool", "--data-extra-pool"), default_placement(zone),
                                         (gateway["indexPool"], gateway["dataPool"], gateway["dataExtraPool"])):
            if current != wanted:
                flags += [flag, wanted]
        changed = bool(flags)
        if flags:
            self.radosgw("zone", "placement", "modify", *self.site("realm", "zonegroup", "zone"), "--placement-id", PLACEMENT, *flags, json_result=False)
            zone = self.zone(ids)
        self.zone_check(zone)
        self.markers.write(self.record("placement"), self.placement_intent())
        if not self.committed(ids):
            self.radosgw("period", "update", "--commit", *self.site("realm", "zonegroup", "zone"), json_result=False)
            changed = True
            require(self.committed(ids), "not-ready")
        return {"changed": changed}

    def gateway_service(self):
        """After the committed period only: the rgw document's inputs record, attempts, one stdin batch, readback and completions."""
        ids = self.proved_records()
        self.zone(ids)
        placement = self.markers.read(self.record("placement"))
        require(placement is None or placement == self.placement_intent(), "ownership")
        require(placement is not None and self.committed(ids), "not-ready")
        self.ingress_images()
        values = [group[0] for group in self.normalized_services(self.unit_groups(), record=journal_key("unit", "inputs", self.unit_key()))]
        scope = self.recovery_scope()
        observed = self.tls_specs(self.manager_retry(self.unit_specs))
        self.unit_records(values, observed, scope)
        names = self.unit_names()
        missing = [(name, value) for name, value in zip(names, values) if name not in observed]
        if names[0] in dict(missing):
            self.foreign_auth_config()
        for name, value in missing:
            self.markers.write(journal_key("service", "attempt", name), {"scope": scope, "service": value})
        if missing:
            data = b"---\n".join(canonical(self.splice(value)) + b"\n" for unused, value in missing)
            self.manager_declare(self.tunnel_effect, "orch", "apply", "-i", "-", data=data, json_result=False)
            observed = self.tls_specs(self.manager_retry(self.unit_specs))
            require(all(observed.get(name) == value for name, value in zip(names, values)), "not-ready")
        for name, value in zip(names, values):
            self.markers.write(journal_key("service", "complete", name), {"scope": scope, "service": value})
        return {"changed": bool(missing)}

    def auth_options(self):
        """The RGW options the rgw document's spec.config freezes, or none without authentication; never the bound STS key."""
        return self.gateway()["documents"][0]["spec"].get("config", {})

    def auth_bound_options(self):
        """The RGW options the gateway binds rather than freezes: the STS key with STS."""
        return (STS_KEY,) if "sts" in self.gateway().get("authentication", {}) else ()

    def sts_reference(self):
        """The STS key a stored option must equal: the held one in the service apply, else the stored service's, which the apply proved
        equal to the held one; None before either is read."""
        held = (self.tls or {}).get("rgwSTSKey") if isinstance(self.tls, dict) else None
        return held if held is not None else self.stored_sts_key

    def auth_secrets(self):
        """Every bound value this worker holds or read, which a native diagnostic redacts."""
        held = tuple(value for key, value in (self.tls or {}).items() if key in self.auth_leaves().values()) if isinstance(self.tls, dict) else ()
        return held + ((self.stored_sts_key,) if self.stored_sts_key is not None else ())

    def same_bound(self, value):
        """Whether a stored or running STS key equals the reference, compared in constant time and never echoed."""
        reference = self.sts_reference()
        return isinstance(value, str) and isinstance(reference, str) and hmac.compare_digest(
            value.encode("utf-8", "surrogatepass"), reference.encode("utf-8", "surrogatepass"))

    def auth_token(self, name):
        """The readiness entry an option that is not read yet blocks: sts@ for STS's, else ldap@."""
        return ("sts@" if name == STS_KEY or name in STS_OPTIONS else "ldap@") + self.unit_names()[0]

    def auth_section(self):
        return "client." + self.unit_names()[0]

    def auth_entries(self):
        """The configuration database's entries of the frozen and bound options for this service's daemons: its section or a daemon's below
        it. The dump holds the STS key, which stays in this worker's memory and is redacted from any native diagnostic."""
        names, section = set(self.auth_options()) | set(self.auth_bound_options()), self.auth_section()
        rows = self.ceph("config", "dump", secrets=self.auth_secrets())
        require(isinstance(rows, list) and all(isinstance(row, dict) for row in rows), "native-output")
        return [row for row in rows if row.get("name") in names and isinstance(row.get("section"), str)
                and (row["section"] == section or row["section"].startswith(section + "."))]

    def foreign_auth_config(self):
        """Before the rgw service's first attempt: no frozen or bound option is set for its daemons yet, since cephadm would then keep a value
        this operation never wrote and the gateway never adopts one. Names and sections only reach the refusal, never a value."""
        if self.auth_options() and self.markers.read(journal_key("service", "attempt", self.unit_names()[0])) is None:
            entries = self.auth_entries()
            if entries:
                raise NativeFailure("object-auth-config", self.native_coordinate(),
                                    ", ".join(sorted({row["name"] + " at " + row["section"] for row in entries})), secrets=self.auth_secrets())

    def auth_config_ready(self):
        """Read-only: every frozen option once at the service's section without a mask and with its frozen value, and the STS key equal to
        the bound one by constant-time comparison, as cephadm sets spec.config; an absent one is pending, and another value, section or mask
        is drift. A refusal names the option and section only."""
        options, bound, section = self.auth_options(), self.auth_bound_options(), self.auth_section()
        entries = self.auth_entries()
        held = {}
        for row in entries:
            name = row["name"]
            same = self.same_bound(row.get("value")) if name in bound else row.get("value") == options[name]
            if row["section"] != section or row.get("mask") or name in held or not same or any(
                    field in row for field in ("location_type", "location_value", "device_class")):
                raise NativeFailure("object-auth-config", self.native_coordinate(), name + " at " + row["section"], secrets=self.auth_secrets())
            held[name] = True
        missing = (set(options) | set(bound)) - set(held)
        for name in sorted(missing):
            self.pending(self.auth_token(name))
        return not missing

    def auth_ready(self, running):
        """Without LDAP authentication nothing; with it, the stored options and each running rgw daemon's readback."""
        if not self.auth_options():
            return True
        with self.manager_served():
            stored = self.auth_config_ready()
        started = [row for row in running if row["service_name"] == self.unit_names()[0] and row["daemon_type"] == "rgw"
                   and type(row.get("status")) is int and row["status"] == 1]
        return stored and self.daemon_auth(started)

    def daemon_option(self, who, option):
        """One option of a running daemon as the manager reports it: its one-line text, or None when the manager reports none."""
        absent = []

        def recover(code, unused):
            absent.append(code == CONFIG_SHOW_ENOENT)
            return absent[-1]

        with self.bootstrap_hold():
            output = self.command([*self.admin_argv("/usr/bin/ceph"), "config", "show", who, option], json_result=False, recover=recover,
                                  secrets=self.auth_secrets())
        if absent and absent[-1]:
            return None
        require(isinstance(output, bytes) and len(output) <= MAX_OPTION + 1 and output.endswith(b"\n"), "native-output")
        try:
            return output[:-1].decode("utf-8")
        except UnicodeError:
            raise Refusal("native-output") from None

    def daemon_auth(self, rows):
        """Read-only: each running rgw daemon reads every frozen option, and its sign-in order still reaches local users; a daemon that does not
        read them yet is pending, and one whose order lost local refuses."""
        ready = True
        for row in rows:
            who = "client.rgw." + row["daemon_id"]
            with self.manager_served():
                lagging = sorted({option for option, value in sorted(self.auth_options().items()) if self.daemon_option(who, option) != value}
                                 | {option for option in self.auth_bound_options() if not self.same_bound(self.daemon_option(who, option))})
                order, rados = self.daemon_option(who, "rgw_s3_auth_order"), self.daemon_option(who, "rgw_s3_auth_use_rados")
            engines = re.split(r"[\s,]+", order) if order is not None else None
            if engines is not None and ("local" not in engines or self.auth_bound_options() and "sts" not in engines) or rados not in (None, "true"):
                raise NativeFailure("object-auth-config", self.native_coordinate(), who + " rgw_s3_auth_order or rgw_s3_auth_use_rados",
                                    secrets=self.auth_secrets())
            for option in lagging:
                ready = False
                self.pending(self.auth_token(option))
        return ready

    def gateway_auth_mounts(self):
        """Read-only, on one rgw host once the gateway reads ready: this host's running rgw containers of the gateway's service, each
        attributed by the daemon directory its ceph.conf mount names, and how many of them prove every derived file mounted. No path or byte
        is returned."""
        daemons = proved = 0
        for inspected, daemon in self.rgw_containers():
            daemons += 1
            proved += mount_proved(self.request["fsid"], inspected, daemon, self.auth_mounts())
        return {"changed": False, "daemons": daemons, "proved": proved}

    def auth_mounts(self, bind=None):
        """Each derived file's size bound and expected content: ldap.conf's frozen bytes, and the bind file's only when a check is given."""
        ldap = self.gateway()["authentication"]["ldap"]
        expected = {LDAP_BIND: (MAX_BIND, bind), LDAP_CONF: (MAX_OPTION, ldap_conf("trustSecretRef" in ldap).encode("ascii"))}
        if "trustSecretRef" in ldap:
            expected[LDAP_CA] = (MAX_CERTIFICATE, None)
        return expected

    def rgw_containers(self):
        """This host's running rgw containers of the gateway's service with LDAP authentication, each with the daemon its ceph.conf mount
        names."""
        document = self.gateway()["documents"][0]
        ldap = self.gateway().get("authentication", {}).get("ldap")
        require(ldap is not None and self.host["name"] in document["placement"]["hosts"])
        fsid = self.request["fsid"]
        daemon_id = re.compile(re.escape(document["service_id"]) + r"\." + re.escape(self.host["name"].split(".")[0]) + r"\.[a-z]{6}")
        config = re.compile(re.escape(ceph_native_observability.DATA_ROOT + "/" + fsid + "/rgw.") + r"([A-Za-z0-9][A-Za-z0-9_.-]{0,250})/config")
        prefix = "ceph-" + fsid + "-rgw"
        rows = self.command([ceph_native_units.PODMAN, "ps", "--all", "--format", "json", "--filter", "name=^" + prefix + "[.-]"],
                            timeout=ceph_native_units.SSO_TIMEOUT)
        require(isinstance(rows, list) and len(rows) <= MAX_RGW_CONTAINERS and all(isinstance(row, dict) for row in rows), "native-output")
        for row in rows:
            identifier = row.get("Id")
            if row.get("State") != "running":
                continue
            require(isinstance(identifier, str) and ceph_native_units.CONTAINER_ID.fullmatch(identifier) is not None, "native-output")
            inspected = self.command([ceph_native_units.PODMAN, "inspect", "--type", "container", identifier], timeout=ceph_native_units.SSO_TIMEOUT)
            require(isinstance(inspected, list) and len(inspected) == 1 and isinstance(inspected[0], dict), "native-output")
            sources = [config.fullmatch(source) for target, source in proxy_container(inspected[0])[3] if target == "/etc/ceph/ceph.conf"]
            if len(sources) != 1 or sources[0] is None or daemon_id.fullmatch(sources[0].group(1)) is None:
                continue
            yield inspected[0], sources[0].group(1)

    def gateway_update_mounts(self):
        """Count running RGW daemons with all LDAP files at current or pinned content. Only the counts leave the worker."""
        key, fsid = self.tls[UPDATE_KEY], self.request["fsid"]

        def holds(variable, version):
            return lambda value: hmac.compare_digest(keyed(key, value), self.tls[variable + version])

        def expected(version):
            files = self.auth_mounts(holds(BIND_VARIABLE, version))
            if LDAP_CA in files:
                files[LDAP_CA] = (MAX_CERTIFICATE, holds(CA_VARIABLE, version))
            return files

        current_files, pinned_files = expected("Current"), expected("Pinned")
        daemons = current = pinned = 0
        for inspected, daemon in self.rgw_containers():
            daemons += 1
            current += mount_proved(fsid, inspected, daemon, current_files)
            pinned += mount_proved(fsid, inspected, daemon, pinned_files)
        return {"changed": False, "daemons": daemons, "current": current, "pinned": pinned}

    def update_value(self, variable, value):
        """Classify one readback against the current value and the pinned value's keyed digest."""
        if not isinstance(value, str) or not value:
            return set()
        actual = value.encode("utf-8", "surrogatepass")
        current = self.tls[variable].encode("utf-8", "surrogatepass")
        states = set()
        if hmac.compare_digest(actual, current):
            states.add("current")
        if hmac.compare_digest(keyed(self.tls[UPDATE_KEY], actual), self.tls[variable + "Pinned"]):
            states.add("pinned")
        return states

    def stored_auth(self):
        """Prove the owned, frozen service and every bound authentication leaf before any change. A service write is one document."""
        ids = self.proved_records()
        self.zone(ids)
        values = self.unit_inputs()
        require(values is not None, "ownership")
        name = self.unit_names()[0]
        stored = self.manager_retry(self.unit_specs)
        require(isinstance(stored.get(name), dict), "foreign-service")
        retained = stored[name]
        states = {"current", "pinned"}
        for path, variable in self.auth_leaves().items():
            present, value = ceph_native_units.leaf(retained, path)
            require(present and isinstance(value, str) and value, "foreign-service")
            states &= self.update_value(variable, value)
            if not states:
                raise NativeFailure("object-auth-credential", self.native_coordinate(), name + " " + path)
            retained = with_leaf(retained, path, self.tls[variable])
        observed = self.tls_specs(dict(stored, **{name: retained}))
        self.unit_records(values, observed, self.recovery_scope())
        require(self.markers.read(journal_key("service", "complete", name)) is not None and observed.get(name) == values[0], "foreign-service")
        return "current" if "current" in states else "pinned", values

    def update_sts_config(self):
        """Read the STS config only at the owned service section. A foreign value, override, or mask blocks the update."""
        rows = [row for row in self.auth_entries() if row["name"] == STS_KEY]
        if not rows:
            return set()
        row = rows[0]
        states = self.update_value(STS_VARIABLE, row.get("value"))
        if (len(rows) != 1 or row["section"] != self.auth_section() or row.get("mask") or not states
                or any(field in row for field in ("location_type", "location_value", "device_class"))):
            raise NativeFailure("object-auth-config", self.native_coordinate(), STS_KEY + " at " + row["section"])
        return states

    def update_sts_runtime(self):
        """Read the running RGW keys and the stored config. The built-in default is pending; any other unproved value is drift."""
        if STS_VARIABLE not in self.tls:
            return "both"
        states = self.manager_retry(self.update_sts_config)
        daemons = self.manager_retry(self.rgw_daemons)
        running = [daemon for daemon, (unused_id, unused_start, up) in daemons.items() if up]
        for daemon in running:
            who = "client.rgw." + daemon
            value = self.manager_retry(self.daemon_option, who, STS_KEY)
            observed = self.update_value(STS_VARIABLE, value)
            if not observed and value not in (None, "sts"):
                raise NativeFailure("object-auth-config", self.native_coordinate(), STS_KEY + " at " + who)
            states &= observed
        if len(running) != ceph_native_observability.placed_count(self.gateway()["documents"][0]) or not states:
            return "partial"
        if len(states) == 2:
            return "both"
        return states.pop()

    def gateway_update_read(self):
        """Prove the stored service and, if it binds STS, which key the configuration and running daemons use."""
        state, unused = self.stored_auth()
        return {"changed": False, "stored": state, "runtime": self.update_sts_runtime()}

    def gateway_update(self):
        """Apply exactly the owned RGW document through stdin, then wait for the current STS config before any redeploy."""
        state, values = self.stored_auth()
        restart = self.update_sts_runtime() not in ("both", "current")
        changed = state == "pinned"
        if changed:
            data = canonical(self.splice(values[0])) + b"\n"
            self.manager_declare(self.tunnel_effect, "orch", "apply", "-i", "-", data=data, json_result=False)
            state, unused = self.stored_auth()
            require(state == "current", "not-ready")
        if STS_VARIABLE in self.tls:
            deadline = min(self.phase_deadline(), self.clock() + REDEPLOY_WAIT)
            while "current" not in self.manager_retry(self.update_sts_config):
                if self.clock() >= deadline:
                    raise NativeFailure("native-timeout", self.native_coordinate(), STS_KEY + " at " + self.auth_section())
                self.pause(REDEPLOY_INTERVAL)
        return {"changed": changed, "restart": restart}

    def rgw_daemons(self):
        """The gateway's rgw daemons as the orchestrator reports them after a refresh: (container ID, start time, running) by daemon ID."""
        name = self.unit_names()[0]
        rows = self.ceph("orch", "ps", "--service_name", name, "--refresh")
        require(isinstance(rows, list) and all(isinstance(row, dict) for row in rows), "native-output")
        daemons = {}
        for row in rows:
            if row.get("service_name") != name or row.get("daemon_type") != "rgw":
                continue
            daemon, container = row.get("daemon_id"), row.get("container_id")
            require(isinstance(daemon, str) and named(daemon) and daemon not in daemons, "native-output")
            daemons[daemon] = (container if isinstance(container, str) and container else None, started_ns(row.get("started")),
                               type(row.get("status")) is int and row["status"] == 1)
        return daemons

    def gateway_redeploy(self):
        """cephadm's own redeploy of every rgw daemon of the gateway, which rewrites its custom config files from the stored service and
        restarts it, then a bounded wait until every placed daemon runs in a new container started later than its previous one; a timeout
        fails the attempt and the next run redeploys again."""
        self.proved_records()
        name, count = self.unit_names()[0], ceph_native_observability.placed_count(self.gateway()["documents"][0])
        before = self.manager_retry(self.rgw_daemons)
        self.manager_declare(self.tunnel_effect, "orch", "redeploy", name, json_result=False)
        deadline = min(self.phase_deadline(), self.clock() + REDEPLOY_WAIT)
        while True:
            after = self.manager_retry(self.rgw_daemons)
            running = [daemon for daemon, (container, started, up) in after.items() if up and container is not None and started is not None]
            replaced = [daemon for daemon in running if daemon not in before
                        or after[daemon][0] != before[daemon][0] and (before[daemon][1] is None or after[daemon][1] > before[daemon][1])]
            if len(replaced) == len(running) == count:
                return {"changed": True}
            if self.clock() >= deadline:
                raise NativeFailure("native-timeout", self.native_coordinate(), "%s redeploy: %d of %d daemons replaced" % (name, len(replaced), count))
            self.pause(REDEPLOY_INTERVAL)

    def unfinished(self, evidence):
        if self.request["action"] != "gateway":
            return super().unfinished(evidence)
        evidence["owned"] = self.markers.read(self.record("intent")) == self.intent()
        evidence["exists"] = evidence["owned"]
        evidence["partial"] = evidence["owned"]
        return evidence

    def observe_resource(self, evidence, ready):
        if self.request["action"] != "gateway":
            return super().observe_resource(evidence, ready)
        record = self.markers.read(self.record("intent"))
        require(record is None or record == self.intent(), "ownership")
        owned = record is not None
        present = self.root_present()
        names = self.listed() if present else {kind: set() for kind in KINDS}
        ids = self.foreign_check(names)
        services = self.unit_names()
        with self.manager_served():
            exported = self.unit_specs()
            rows = self.ceph("orch", "ps")
        stored = self.tls_specs(exported)
        specs = {name: stored[name] for name in services if name in stored}
        require(isinstance(rows, list) and all(isinstance(row, dict) for row in rows), "native-output")
        running = [row for row in rows if row.get("service_name") in services]
        for row in running:
            require(named(row.get("hostname")) and isinstance(row.get("daemon_type"), str) and isinstance(row.get("daemon_id"), str), "native-output")
        require(owned or not specs and not running, "foreign-service")
        evidence["owned"] = owned
        evidence["exists"] = owned or any(self.frozen(kind) in names[kind] for kind in KINDS) or bool(specs) or bool(running)
        proved = owned and self.observe_gateway(evidence, ids, specs)
        documents = self.gateway()["documents"]
        backend = self.gateway_daemons([row for row in running if row["service_name"] == services[0]])
        ingress, reachable = True, backend
        if len(documents) > 1:
            fronted = [self.ingress_daemons(document, [row for row in running if row["service_name"] == name])
                       for document, name in zip(documents[1:], services[1:])]
            answered = [self.endpoint_ready(document) for document in documents[1:]]
            ingress, reachable = all(fronted), all(answered)
        root = self.stretch_root_ready()
        auth = not (owned and proved and backend) or self.auth_ready(running)
        tls = bool(self.bound_services())
        evidence["endpoint"] = {"certificateSHA256": self.leaf_digest() if tls and reachable else "", "reachable": reachable}
        evidence["daemons"] = sorted(({"host": row["hostname"], "name": row["daemon_type"] + "." + row["daemon_id"], "service": row["service_name"]}
                                      for row in running), key=lambda item: item["name"])[:ceph_native_units.MAX_DAEMONS]
        return ready and owned and proved and backend and ingress and reachable and root and auth

    def observe_gateway(self, evidence, ids, specs):
        """Read-only: the recorded IDs, the zone's pools and placement, membership, the committed period and every service record."""
        if len(ids) != len(KINDS):
            return False
        self.ingress_images()
        zone = self.zone(ids)
        evidence["resource"] = {"id": ids["zone"], "path": self.gateway()["endpoint"]}
        placement = self.markers.read(self.record("placement"))
        require(placement is None or placement == self.placement_intent(), "ownership")
        if placement is not None:
            self.zone_check(zone)
        ready = placement is not None and self.member(ids) and self.committed(ids)
        values = self.unit_inputs()
        if values is None:
            return False
        self.unit_records(values, specs, self.recovery_scope())
        return ready and all(self.markers.read(journal_key("service", "complete", name)) is not None for name in self.unit_names())

    def gateway_daemons(self, running):
        """The placement count of rgw daemons on the frozen Ceph image, each answering on its frontend port: over TLS with the bound leaf
        when the rgw service terminates TLS, else an HTTP status line."""
        document = self.gateway()["documents"][0]
        service = ceph_native_units.service_name(document)
        count = document["placement"].get("count", len(document["placement"]["hosts"]))
        secure = document["spec"].get("ssl") is True
        number = document["spec"].get("rgw_frontend_port", HTTPS_PORT if secure else HTTP_PORT)
        image = self.request["image"]
        started = []
        ready = True
        for row in running:
            images = row.get("container_image_digests") or []
            require(isinstance(images, list) and all(isinstance(item, str) for item in images), "native-output")
            if row["daemon_type"] != "rgw":
                ready = False
                self.pending("rgw@" + service)
                continue
            require(not images or image in images, "artifact")
            if type(row.get("status")) is int and row["status"] == 1 and image in images:
                started.append(row)
        if len(started) != count:
            ready = False
            self.pending("rgw@" + service)
        if "stretch" in self.request and {site_of(self.request, row["hostname"]) for row in started} != set(self.request["stretch"]["dataSites"]):
            ready = False
            self.pending("site@" + service)
        for row in started:
            address = self.daemon_address(row, number)
            blocked = "http" if address is None else self.secured(address, number) if secure else None if answers(address, number) else "http"
            if blocked is not None:
                ready = False
                self.pending(blocked + "@" + service)
        return ready

    def secured(self, address, number):
        """None when the TLS frontend served the bound leaf for the endpoint's name and an HTTP status line, else what blocked."""
        presented, status = served(address, number, self.gateway()["endpoint"], ca=self.leaves()["gatewayCA"])
        if not isinstance(presented, bytes) or not 0 < len(presented) <= MAX_LEAF:
            return "tls"
        if not hmac.compare_digest(hashlib.sha256(presented).hexdigest(), self.leaf_digest()):
            return "tls"
        return None if status else "http"

    def ingress_daemons(self, ingress, running):
        """The ingress placement count of haproxy and keepalived daemons, each on its frozen auxiliary image."""
        name = ceph_native_units.service_name(ingress)
        count = ingress["placement"].get("count", len(ingress["placement"]["hosts"]))
        return self.unit_daemons({(name, "haproxy"): count, (name, "keepalived"): count}, running)

    def endpoint_ready(self, ingress):
        """The virtual IP at the frontend port: the bound leaf and a status line over TLS, else a status line."""
        name, spec = ceph_native_units.service_name(ingress), ingress["spec"]
        address, number = spec["virtual_ip"].split("/")[0], spec["frontend_port"]
        blocked = self.secured(address, number) if spec.get("ssl") is True else None if answers(address, number) else "http"
        if blocked is not None:
            self.pending(("tls@" if blocked == "tls" else "vip@") + name)
        return blocked is None


def mounted_file(fsid, source, limit):
    """(bytes, modification time in nanoseconds, SELinux label) of a regular, singly linked file beneath DATA_ROOT/<fsid>/ owned by the image's
    ceph user with mode 0600 and 1 to limit bytes, opened component by component without following a link; else None."""
    root = ceph_native_observability.DATA_ROOT
    parts = source[len(root) + 1:].split("/") if isinstance(source, str) and source.startswith(root + "/" + fsid + "/") else [""]
    if any(part in ("", ".", "..") for part in parts):
        return None
    descriptors = opened_beneath(parts[:-1])
    if descriptors is None:
        return None
    try:
        descriptor = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=descriptors[-1])
        with os.fdopen(descriptor, "rb") as handle:
            before = os.fstat(handle.fileno())
            if not (stat.S_ISREG(before.st_mode) and before.st_nlink == 1 and before.st_uid == CEPH_UID and stat.S_IMODE(before.st_mode) == 0o600
                    and 0 < before.st_size <= limit):
                return None
            value = handle.read(limit + 1)
            label = selinux_label(handle.fileno())
            if len(value) != before.st_size or file_identity(os.fstat(handle.fileno())) != file_identity(before):
                return None
            return value, before.st_mtime_ns, label
    except OSError:
        return None
    finally:
        for descriptor in descriptors:
            os.close(descriptor)


def selinux_label(descriptor):
    """A file's SELinux label, or the empty bytes where the host keeps none."""
    try:
        return os.getxattr(descriptor, "security.selinux")
    except OSError:
        return b""


def keyring_label(fsid, daemon):
    """The SELinux label of the daemon's own keyring, which cephadm writes for the same container; read by its descriptor, never its bytes."""
    descriptors = opened_beneath([fsid, "rgw." + daemon])
    if descriptors is None:
        return None
    try:
        descriptor = os.open("keyring", os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=descriptors[-1])
        try:
            return selinux_label(descriptor) if stat.S_ISREG(os.fstat(descriptor).st_mode) else None
        finally:
            os.close(descriptor)
    except OSError:
        return None
    finally:
        for descriptor in descriptors:
            os.close(descriptor)


def with_leaf(document, path, value):
    """A copy of the document with one leaf replaced; never recorded."""
    copied = json.loads(canonical(document))
    parts = path.split("/")[1:]
    target = copied
    for part in parts[:-1]:
        unused, target = ceph_native_units.step(target, part)
    target[int(parts[-1]) if isinstance(target, list) else parts[-1]] = value
    return copied


def held_content(value, content):
    """Whether a mounted file holds what its proof expects: anything, exactly the frozen bytes, or what a keyed comparison accepts."""
    if content is None:
        return True
    return content(value) if callable(content) else value == content


def keyed(key, value):
    """The keyed digest of one leaf version under the attempt's key, compared in constant time and never returned."""
    return hmac.new(bytes.fromhex(key), value if isinstance(value, bytes) else value.encode("utf-8", "surrogatepass"), hashlib.sha256).hexdigest()


def mount_proved(fsid, inspected, daemon, expected):
    """Whether one running rgw container mounts each derived file from cephadm's custom config directory of its daemon, each owned by the
    ceph user with mode 0600 and the keyring's SELinux label, ldap.conf holding exactly its frozen bytes, and started after every file was
    written; no path or byte leaves this function."""
    unused, unused_environment, unused_user, mounts = proxy_container(inspected)
    state = inspected.get("State")
    started = started_ns(state.get("StartedAt")) if isinstance(state, dict) else None
    label = keyring_label(fsid, daemon)
    if started is None or label is None:
        return False
    directory = ceph_native_observability.DATA_ROOT + "/" + fsid + "/custom_config_files/rgw." + daemon + "/"
    for destination, (limit, content) in expected.items():
        sources = [source for target, source in mounts if target == destination]
        found = mounted_file(fsid, sources[0], limit) if sources == [directory + destination.rsplit("/", 1)[1]] else None
        if found is None or found[1] > started or found[2] != label or not held_content(found[0], content):
            return False
    return True


class UserWorker(ObjectWorker):
    """Provision only the declared S3 pair on a fresh, exclusively reserved user."""

    OWN_MEMBER = "objectUser"

    def user(self):
        return self.request["objectUser"]

    def gateway(self):
        user = self.user()
        return {"name": user["gateway"], "realm": user["realm"], "zoneGroup": user["zoneGroup"], "zone": user["zone"]}

    def user_record(self):
        return journal_key("object-user", "attempt", self.user()["name"])

    def user_intent(self):
        user = self.user()
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "gateway": user["gateway"], "user": user["name"],
                "displayName": user["displayName"], "realm": user["realm"], "zoneGroup": user["zoneGroup"], "zone": user["zone"]}

    @staticmethod
    def user_witness(intent, native_id="", reservation="", changing=""):
        return {"version": "ceph-object-user-witness-v1", "intent": intent, "nativeId": native_id,
                "reservation": reservation, "changing": changing}

    def recorded_user(self):
        record = self.markers.read(self.user_record())
        intent = self.user_intent()
        if record is None:
            return None
        require(isinstance(record, dict) and isinstance(record.get("intent"), dict), "ownership")
        if record.get("nativeId"):
            old = record["intent"].get("displayName")
            changing = record.get("changing")
            require(display_name(old) and changing in ("", configuration(intent["displayName"]))
                    and record == self.user_witness(dict(intent, displayName=old), self.user()["name"], changing=changing), "ownership")
        else:
            marker = record.get("reservation")
            require(isinstance(marker, str) and re.fullmatch("bootwright-[a-f0-9]{32}", marker)
                    and record == self.user_witness(intent, reservation=marker), "ownership")
        return record

    def completed_user_pair(self, ids):
        """An indirect consumer must name the same completed UID and gateway scope, regardless of its display label."""
        user = self.user()
        record = self.markers.read(self.user_record())
        intent = record.get("intent") if isinstance(record, dict) else None
        require(isinstance(intent, dict) and isinstance(intent.get("displayName"), str), "ownership")
        expected = {"owner": self.request["owner"], "fsid": self.request["fsid"], "gateway": user["gateway"], "user": user["name"],
                    "displayName": intent["displayName"], "realm": user["realm"], "zoneGroup": user["zoneGroup"], "zone": user["zone"]}
        require(record == self.user_witness(expected, user["name"]), "ownership")
        self.markers.confirm_durable(self.user_record(), record)
        material = self.user_store().material(self.user_scope(ids, expected))
        self.prove_user(self.info(), material, expected["displayName"])
        return material

    def user_scope(self, ids, intent=None):
        stable = dict(intent or self.user_intent())
        del stable["displayName"]
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "host": self.host["name"], "user": stable, "zoneID": ids["zone"]}

    def user_store(self):
        return Custody(self, "object-user", "-" + self.user()["name"], MAX_MATERIAL,
                       lambda data: user_material(data, self.user()["name"]), journal_kind="object-user-custody")

    def user_foreign(self, detail):
        user = self.user()
        return NativeFailure("object-user-foreign", self.native_coordinate(), "user " + user["name"] + " in realm " + user["realm"] + " " + detail)

    def rgw_json(self, *args, data=b""):
        """Never forward command output, including diagnostics that can echo the input."""
        argv = [*self.admin_argv(RADOSGW_ADMIN), "--format", "json", *args, *self.site("realm", "zonegroup", "zone")]
        with self.bootstrap_hold():
            code, output = self.run(argv, data=data, timeout=60)
        require(code == 0, "native-command")
        if data:
            return None
        try:
            return json.loads(output, object_pairs_hook=unique_object)
        except (ValueError, UnicodeError, RecursionError):
            raise Refusal("native-output") from None

    def user_command(self, *args):
        return self.rgw_json("user", *args)

    def users(self):
        """`user list` prints the metadata keys of every user as one JSON array (src/rgw/radosgw-admin/radosgw-admin.cc:9740-9797)."""
        value = self.user_command("list")
        require(isinstance(value, list) and len(value) <= MAX_USERS and all(isinstance(uid, str) for uid in value), "native-output")
        return set(value)

    def info(self):
        """`user info` prints RGWUserInfo::dump (src/rgw/rgw_common.cc:2837-2897); each S3 key as {user, access_key, secret_key, active,
        create_date} (:3036-3050)."""
        value = self.user_command("info", "--uid", self.user()["name"])
        require(isinstance(value, dict) and value.get("user_id") == self.user()["name"], "native-output")
        return value

    def native_pair(self, info):
        """The one active S3 key the user holds, as retained material; a user with another key set, or whose key an operator deactivated
        (`user info` always dumps `active`, src/rgw/rgw_common.cc:3036-3050), is not this operation's."""
        keys = info.get("keys")
        require(isinstance(keys, list) and len(keys) == 1 and isinstance(keys[0], dict) and keys[0].get("user") == self.user()["name"]
                and keys[0].get("active") is True, "object-user-identity")
        pair = {"accessKey": keys[0].get("access_key"), "secretKey": keys[0].get("secret_key"), "uid": self.user()["name"]}
        require(visible(pair["accessKey"]) and visible(pair["secretKey"]), "object-user-identity")
        return canonical(pair)

    def prove_user(self, info, material, display_name):
        """The user as created: its display name, unsuspended, one S3 key equal to the retained pair, no Swift key, subuser or
        capability, no system, admin or account role."""
        held = canonical(material)
        try:
            same = hmac.compare_digest(self.native_pair(info), held)
        finally:
            del held
        require(same, "object-user-identity")
        self.prove_account(info, display_name)

    @staticmethod
    def prove_account(info, display_name):
        require(info.get("display_name") == display_name and info.get("suspended") == 0
                and info.get("subusers") == [] and info.get("swift_keys") == [] and info.get("caps") == []
                and info.get("system", False) is False and info.get("admin", False) is False
                and info.get("type") == "rgw" and info.get("account_id") == "", "object-user-identity")

    def proved_user_zone(self):
        """The gateway's records and IDs, its committed period and the radosgw-admin its record holds."""
        ids = self.proved_records()
        require(self.committed(ids), "not-ready")
        require(self.markers.read(self.record("tool")) == {"sha256": self.tool_digest()}, "artifact")
        return ids

    def object_user(self):
        """Every proof before any write; the user created once under its attempt record; its key pair retained before the result."""
        with self.creation_claim("objectUser"):
            return self.object_user_locked()

    def declared_pair(self, material):
        require(hmac.compare_digest(canonical(material), canonical(self.desired)), "object-user-identity")
        return material

    def install_first_pair(self, reserved, material):
        """metadata put is unconditional. Limit it to our still-empty reservation under the creation claim."""
        uid = self.user()["name"]
        key = "user:" + uid
        doc = self.rgw_json("metadata", "get", key)
        require(isinstance(doc, dict) and doc.get("key") == key and isinstance(doc.get("data"), dict), "object-user-identity")
        version, info = doc.get("ver"), doc["data"]
        require(isinstance(version, dict) and type(version.get("ver")) is int and version["ver"] == 1
                and isinstance(version.get("tag"), str) and version["tag"], "object-user-identity")
        require(info.get("keys") == [] and info.get("display_name") == reserved and info.get("user_id") == uid
                and info.get("attrs") in (None, [], {}) and info.get("email") == "" and info.get("create_date")
                and not any(info.get(name) for name in ("group_ids", "tags", "temp_url_keys", "mfa_ids")), "object-user-identity")
        self.prove_account(info, reserved)
        require(self.rgw_json("metadata", "get", key) == doc, "object-user-identity")
        version["ver"] += 1
        info["display_name"] = self.user()["displayName"]
        info["keys"] = [{"user": uid, "access_key": material["accessKey"], "secret_key": material["secretKey"],
                         "active": True, "create_date": info["create_date"]}]
        self.rgw_json("metadata", "put", key, data=canonical(doc))

    def check_user(self, record, material):
        info = self.info()
        old = record["intent"]["displayName"]
        actual = info.get("display_name")
        require(actual == old or record["changing"] and actual == self.user()["displayName"], "object-user-identity")
        self.prove_user(info, material, actual)
        return actual

    def rename_user(self, record, material):
        actual = self.check_user(record, material)
        old = record["intent"]["displayName"]
        desired = self.user()["displayName"]
        uid = record["nativeId"]
        if old == desired:
            require(not record["changing"], "ownership")
            return {"changed": False}
        require(self.user().get("previous") == {"id": uid, "config": configuration(old)}, "ownership")
        if not record["changing"]:
            pending = dict(record, changing=configuration(desired))
            self.markers.refresh(self.user_record(), record, pending)
            record = pending
        if actual != desired:
            self.user_command("modify", "--uid", uid, "--display-name", desired)
        self.prove_user(self.info(), material, desired)
        self.markers.refresh(self.user_record(), record, self.user_witness(self.user_intent(), uid))
        return {"changed": True}

    def object_user_locked(self):
        self.verify_tool()
        ids = self.proved_user_zone()
        record = self.recorded_user()
        uid = self.user()["name"]
        scope = self.user_scope(ids)
        store = self.user_store()
        reserved, ready = store.records(scope)
        listed = uid in self.users()
        if "previous" in self.user():
            require(record and record["nativeId"] == self.user()["previous"]["id"], "ownership")
        if record is None:
            if listed or reserved is not None or ready is not None:
                raise self.user_foreign("has no creation record of this operation")
            record = self.user_witness(self.user_intent(), reservation="bootwright-" + secrets.token_hex(16))
            self.markers.refresh(self.user_record(), None, record)
        self.markers.confirm_durable(self.user_record(), record)
        if record["nativeId"]:
            if not listed:
                raise self.user_foreign("that this operation created is gone")
            return self.rename_user(record, self.declared_pair(store.material(scope)))
        if listed and ready is None:
            raise self.user_foreign("was not reserved with this operation's key pair")
        material = self.declared_pair(store.prepare(scope, lambda: canonical(self.desired)))
        marker = record["reservation"]
        if not listed:
            created = self.user_command("create", "--uid", uid, "--display-name", marker, "--generate-key=false")
            require(isinstance(created, dict) and created.get("user_id") == uid and created.get("keys") == []
                    and created.get("display_name") == marker, "object-user-identity")
        info = self.info()
        if info.get("keys") == []:
            self.install_first_pair(marker, material)
            info = self.info()
        self.prove_user(info, material, self.user()["displayName"])
        self.markers.refresh(self.user_record(), record, self.user_witness(self.user_intent(), uid))
        return {"changed": True}

    def unfinished(self, evidence):
        if self.request["action"] != "object-user":
            return super().unfinished(evidence)
        evidence["owned"] = self.recorded_user() is not None
        evidence["exists"] = evidence["owned"]
        evidence["partial"] = evidence["owned"]
        return evidence

    def observe_resource(self, evidence, ready):
        """Read-only: radosgw-admin runs only once the gateway's realm, zone group and zone are recorded and listed."""
        if self.request["action"] != "object-user":
            return super().observe_resource(evidence, ready)
        with self.creation_claim("objectUser"):
            return self.observe_user(evidence, ready)

    def observe_user(self, evidence, ready):
        record = self.recorded_user()
        owned = record is not None
        present = self.root_present()
        ids = self.foreign_check(self.listed() if present else {kind: set() for kind in KINDS})
        listed = len(ids) == len(KINDS) and self.user()["name"] in self.users()
        if listed and not owned:
            raise self.user_foreign("has no creation record of this operation")
        if not listed and owned and record["nativeId"]:
            raise self.user_foreign("that this operation created is gone")
        evidence["owned"] = owned
        evidence["exists"] = owned or listed
        proved = False
        if owned:
            self.markers.confirm_durable(self.user_record(), record)
            if listed and record["nativeId"]:
                actual = self.check_user(record, self.declared_pair(self.user_store().material(self.user_scope(ids))))
                if not record["changing"]:
                    evidence["objectConfig"] = configuration(actual)
                    proved = True
            if not proved and ready:
                evidence["objectPending"] = True
        evidence["resource"] = {"id": record["nativeId"] if owned else "", "path": ""}
        return ready and proved


class BucketWorker(UserWorker):
    """One bucket of one object user this operation created, in that user's gateway zone: S3 creates it and puts its policy under the user's
    key pair, held in this worker's memory only, and radosgw-admin proves its name, owner, zone group and bucket ID."""

    OWN_MEMBER = "objectBucket"

    pair = None
    wall = staticmethod(time.time)

    def bucket(self):
        return self.request["objectBucket"]

    def user(self):
        bucket = self.bucket()
        return {"name": bucket["owner"], "gateway": bucket["gateway"], "realm": bucket["realm"], "zoneGroup": bucket["zoneGroup"], "zone": bucket["zone"]}

    def bucket_record(self):
        return journal_key("object-bucket", "attempt", self.bucket()["name"])

    def bucket_intent(self):
        bucket = self.bucket()
        return {"owner": self.request["owner"], "fsid": self.request["fsid"], "gateway": bucket["gateway"], "bucket": bucket["name"], "user": bucket["owner"],
                "realm": bucket["realm"], "zoneGroup": bucket["zoneGroup"], "zone": bucket["zone"]}

    def bucket_witness(self, native_id="", config=EMPTY_SHA256, changing=None):
        if changing is None:
            changing = configuration(self.bucket()["policy"])
        return {"version": "ceph-object-bucket-witness-v1", "intent": self.bucket_intent(), "nativeId": native_id,
                "config": config, "changing": changing}

    def recorded_bucket(self):
        record = self.markers.read(self.bucket_record())
        if record is not None:
            require(isinstance(record, dict) and isinstance(record.get("nativeId"), str), "ownership")
            native_id, config, changing = record["nativeId"], record.get("config"), record.get("changing")
            require(ceph_native.digest(config) and changing in ("", configuration(self.bucket()["policy"]))
                    and (BUCKET_ID.fullmatch(native_id) if native_id else changing and config == EMPTY_SHA256)
                    and record == self.bucket_witness(native_id, config, changing), "ownership")
        return record

    def bucket_foreign(self, detail):
        bucket = self.bucket()
        return NativeFailure("object-bucket-foreign", self.native_coordinate(), "bucket " + bucket["name"] + " in realm " + bucket["realm"] + " " + detail)

    def bucket_identity(self, detail):
        return NativeFailure("object-bucket-identity", self.native_coordinate(), "bucket " + self.bucket()["name"] + " " + detail)

    def bucket_command(self, *args):
        return self.radosgw("bucket", *args, *self.site("realm", "zonegroup", "zone"))

    def buckets(self):
        """`bucket list` without a bucket or user prints every bucket's metadata key as one JSON array (src/rgw/driver/rados/rgw_bucket.cc:1868-1887)."""
        value = self.bucket_command("list")
        require(isinstance(value, list) and len(value) <= MAX_BUCKETS and all(isinstance(name, str) for name in value), "native-output")
        return set(value)

    def stats(self, ids, recorded_id):
        """`bucket stats` (src/rgw/driver/rados/rgw_bucket.cc:1514-1583, owner as its string, src/rgw/rgw_basic_types.cc:207-229): the bucket
        under its name with no tenant, its frozen owner, the gateway's zone group and the bucket ID this operation recorded."""
        bucket = self.bucket()
        value = self.bucket_command("stats", "--bucket", bucket["name"])
        require(isinstance(value, dict) and value.get("bucket") == bucket["name"], "native-output")
        identifier = value.get("id")
        require(isinstance(identifier, str) and BUCKET_ID.fullmatch(identifier) is not None, "native-output")
        if (value.get("tenant") != "" or value.get("owner") != bucket["owner"]) and not recorded_id:
            raise self.bucket_foreign("is owned by " + text(value.get("tenant")) + "$" + text(value.get("owner")) + ", not " + bucket["owner"])
        if value.get("tenant") != "" or value.get("owner") != bucket["owner"]:
            raise self.bucket_identity("is owned by " + text(value.get("tenant")) + "$" + text(value.get("owner")) + ", not " + bucket["owner"])
        if value.get("zonegroup") != ids["zonegroup"]:
            raise self.bucket_identity("is in zone group " + text(value.get("zonegroup")) + ", not " + bucket["zoneGroup"])
        if recorded_id and recorded_id != identifier:
            raise self.bucket_identity("now has bucket ID " + identifier + ", not the recorded " + recorded_id)
        return identifier

    def owner_pair(self, ids=None):
        """The owner's retained S3 key pair, re-proved against `user info` before signing requests."""
        if self.pair is None:
            self.pair = self.completed_user_pair(self.proved_user_zone() if ids is None else ids)
        return self.pair

    def s3(self, method, query, body=b""):
        """Use the declared TLS terminator even when its RGW backend speaks HTTP."""
        bucket = self.bucket()
        endpoint = bucket["endpoint"]
        require(self.tls is not None, "material")
        try:
            answer = s3_exchange(endpoint, bucket["port"], method, "/" + bucket["name"], query, body, self.owner_pair(),
                                 bucket["zoneGroup"], tls=self.tls, clock=self.wall)
        except Unanswered:
            raise self.s3_unanswered(method, query, endpoint) from None
        if answer is None:
            self.pending("tls@" + bucket["backend"])
        elif answer[0] >= 500:
            raise self.s3_refusal(method, query, answer)
        return answer

    def s3_refusal(self, method, query, answer):
        status, code, message, unused = answer
        target = method + " /" + self.bucket()["name"] + ("?" + query if query else "")
        return NativeFailure("object-bucket-s3", self.native_coordinate(), target + ": HTTP " + str(status) + " " + code + " " + message,
                             secrets=(self.pair["accessKey"], self.pair["secretKey"]))

    def s3_unanswered(self, method, query, address):
        target = method + " /" + self.bucket()["name"] + ("?" + query if query else "")
        return NativeFailure("object-bucket-s3", self.native_coordinate(), target + ": no complete answer from the daemon at " + address
                             + " after the request was sent", secrets=(self.pair["accessKey"], self.pair["secretKey"]))

    def policy_state(self):
        """The policy the owner reads (src/rgw/rgw_op.cc:8869-8905): the stored bytes, b"" for none, or None when no daemon answered. A
        suspended bucket refuses its owner (src/rgw/rgw_op.cc:387-400), so either answer also proves the bucket usable by its owner."""
        answer = self.s3("GET", "policy")
        if answer is None:
            return None
        status, code, unused, body = answer
        if status == 404 and code == "NoSuchBucketPolicy":
            return b""
        if status != 200 or body is None:
            raise self.s3_refusal("GET", "policy", answer)
        return body

    def checked_policy(self, record):
        stored = self.policy_state()
        if stored is None:
            return None
        actual = hashlib.sha256(stored).hexdigest()
        if actual not in (record["config"], record["changing"]):
            raise self.bucket_identity("holds an unrecorded policy")
        return actual

    def converge_policy(self, record):
        declared = self.bucket()["policy"].encode("utf-8")
        desired = hashlib.sha256(declared).hexdigest()
        actual = self.checked_policy(record)
        require(actual is not None, "not-ready")
        if not record["changing"]:
            if actual == desired:
                return False
            require(self.bucket().get("previous") == {"id": record["nativeId"], "config": actual}, "ownership")
            pending = dict(record, changing=desired)
            self.markers.refresh(self.bucket_record(), record, pending)
            record = pending
        if actual != desired:
            method = "PUT" if declared else "DELETE"
            answer = self.s3(method, "policy", declared)
            require(answer is not None, "not-ready")
            if not 200 <= answer[0] < 300:
                raise self.s3_refusal(method, "policy", answer)
            require(self.policy_state() == declared, "not-ready")
        self.markers.refresh(self.bucket_record(), record, self.bucket_witness(record["nativeId"], desired, ""))
        return True

    def object_bucket(self):
        """Every proof before any write; the bucket created once under its attempt record and proved by `bucket stats`; then its policy."""
        with self.creation_claim("objectBucket"):
            return self.object_bucket_locked()

    def object_bucket_locked(self):
        self.verify_tool()
        ids = self.proved_user_zone()
        self.owner_pair(ids)
        record = self.recorded_bucket()
        listed = self.bucket()["name"] in self.buckets()
        if "previous" in self.bucket():
            require(record and record["nativeId"] == self.bucket()["previous"]["id"], "ownership")
        if listed and (record is None or not record["nativeId"]):
            raise self.bucket_foreign("has no creation record of this operation")
        if not listed and record is not None and record["nativeId"]:
            raise self.bucket_foreign("that this operation created is gone")
        if record is not None:
            self.markers.confirm_durable(self.bucket_record(), record)
        changed = False
        if not listed:
            if record is None:
                record = self.bucket_witness()
                self.markers.refresh(self.bucket_record(), None, record)
            answer = self.s3("PUT", "")
            require(answer is not None, "not-ready")
            if not 200 <= answer[0] < 300:
                raise self.s3_refusal("PUT", "", answer)
            changed = True
        native_id = self.stats(ids, record["nativeId"])
        if not record["nativeId"]:
            identified = self.bucket_witness(native_id)
            self.markers.refresh(self.bucket_record(), record, identified)
            record = identified
        return {"changed": self.converge_policy(record) or changed}

    def unfinished(self, evidence):
        if self.request["action"] != "object-bucket":
            return super().unfinished(evidence)
        evidence["owned"] = self.recorded_bucket() is not None
        evidence["exists"] = evidence["owned"]
        evidence["partial"] = evidence["owned"]
        return evidence

    def observe_resource(self, evidence, ready):
        """Read-only: radosgw-admin runs once the gateway's realm, zone group and zone are recorded and listed; S3 reads the policy only."""
        if self.request["action"] != "object-bucket":
            return super().observe_resource(evidence, ready)
        with self.creation_claim("objectBucket"):
            return self.observe_bucket(evidence, ready)

    def observe_bucket(self, evidence, ready):
        record = self.recorded_bucket()
        owned = record is not None
        present = self.root_present()
        ids = self.foreign_check(self.listed() if present else {kind: set() for kind in KINDS})
        listed = len(ids) == len(KINDS) and self.bucket()["name"] in self.buckets()
        if listed and (not owned or not record["nativeId"]):
            raise self.bucket_foreign("has no creation record of this operation")
        if not listed and owned and record["nativeId"]:
            raise self.bucket_foreign("that this operation created is gone")
        evidence["owned"] = owned
        evidence["exists"] = owned or listed
        proved = False
        if owned and listed and record["nativeId"]:
            self.stats(ids, record["nativeId"])
        if owned:
            self.markers.confirm_durable(self.bucket_record(), record)
            if listed and record["nativeId"]:
                actual = self.checked_policy(record)
                if actual is not None and not record["changing"]:
                    evidence["objectConfig"] = actual
                    proved = True
            if ready and record["changing"] and (not listed or record["nativeId"]):
                evidence["objectPending"] = True
        evidence["resource"] = {"id": record["nativeId"] if owned else "", "path": ""}
        return ready and proved


class ExportGateway(UserWorker):
    """The object user an RGW export serves, seen through its gateway's records; every instance attribute is the export worker's."""

    def __init__(self, worker):  # pylint: disable=super-init-not-called
        self.worker = worker

    def __getattr__(self, name):
        return getattr(self.worker, name)

    def user(self):
        return dict(self.worker.request["nfsExport"]["objectUser"], displayName="")

    def default_id(self, kind):
        """`realm list` and `zone list` name the default realm, and that realm's default zone, as `default_info`, empty when none is set
        (src/rgw/radosgw-admin/radosgw-admin.cc:5297-5325, :6447-6475, src/rgw/driver/rados/rgw_zone.cc:981-1004). A read error other than
        ENOENT writes to stderr only, exits 0 and prints an empty `default_info` (:5299-5304), so any stderr refuses before a default is moved."""
        output = self.radosgw(kind, "list", json_result=False)
        require(not getattr(output, "stderr", b""), "native-output")
        try:
            value = json.loads(output)
        except (ValueError, UnicodeError):
            raise Refusal("native-output") from None
        current = value.get("default_info") if isinstance(value, dict) else None
        require(isinstance(current, str) and (current == "" or ZONE_ID.fullmatch(current) is not None), "native-output")
        return current

    def default_realm(self, ids):
        """Whether the gateway's realm is the default realm; any other default realm refuses before any write."""
        current = self.default_id("realm")
        if current not in ("", ids["realm"]):
            user = self.user()
            raise NativeFailure("nfs-export-realm-default", self.native_coordinate(), "the default realm has ID " + current + ", not realm "
                                + user["realm"] + " of CephObjectGateway " + user["gateway"])
        return current == ids["realm"]

    def defaulted(self, ids):
        return self.default_realm(ids) and self.default_id("zone") == ids["zone"]


class ExportUserWorker(ceph_native_nfs.ExportWorker):
    """One NFS export of one object user: `fsal: {name: RGW, user_id}` at path `/` (src/pybind/mgr/nfs/export.py:899-931). On add the NFS
    manager reads the user's first S3 key itself (:263-288, :1015-1016); an update must carry the stored pair unchanged (:1037-1045), so the
    worker reads the user's one key pair from `user info` into its memory, splices it into the apply's stdin only and redacts each key."""

    pair = None
    stored = None
    ids = None

    def gateway_view(self):
        return ExportGateway(self)

    def stored_keys(self, fsal):
        self.stored = (fsal.get("access_key_id"), fsal.get("secret_access_key"))

    def user_pair(self):
        """The user's one active S3 key pair, which the NFS manager takes as its first key; in this worker's memory only."""
        if self.pair is None:
            site = self.gateway_view()
            require(self.ids is not None, "ownership")
            self.pair = site.completed_user_pair(self.ids)
        return self.pair

    def same_keys(self):
        held = self.user_pair()
        stored = self.stored if isinstance(self.stored, tuple) else (None, None)
        return all(isinstance(value, str) for value in stored) and hmac.compare_digest(
            canonical(list(stored)), canonical([held["accessKey"], held["secretKey"]]))

    def prove_backing(self, info):
        """The gateway's records, committed period and radosgw-admin, the user this operation created with one active key, no default
        realm of another realm, and an existing export that holds that key; all before any write."""
        site = self.gateway_view()
        site.verify_tool()
        self.ids = site.proved_user_zone()
        self.user_pair()
        site.default_realm(self.ids)
        self.prove_stored_backing(info)

    def prove_stored_backing(self, info):
        """A newer export reading must not hold an S3 pair different from the one used to prove the backing user."""
        if info and not self.same_keys():
            raise self.foreign("that this operation created holds another S3 key than user " + self.export()["objectUser"]["name"])

    def bind_backing(self):
        """The zone becomes its realm's default zone and, when no default realm is set, the realm the default one: the zone first, so the
        default realm never lacks a default zone, which RGW would replace with a created `default` zone (rgw_zone.cc:1199-1217)."""
        site, ids = self.gateway_view(), self.ids
        if site.defaulted(ids):
            return False
        site.radosgw("zone", "default", *site.site("realm", "zone"), json_result=False)
        if not site.default_realm(ids):
            site.radosgw("realm", "default", *site.site("realm"), json_result=False)
        require(site.defaulted(ids), "not-ready")
        return True

    def payload(self, intent, expected):
        """An update carries the user's pair, which equals the stored one; an add carries none, as the NFS manager fetches it."""
        if expected != "updated":
            return super().payload(intent, expected)
        pair = self.user_pair()
        native = intent["native"]
        keyed = dict(native, fsal=dict(native["fsal"], access_key_id=pair["accessKey"], secret_access_key=pair["secretKey"]))
        return canonical(keyed), (pair["accessKey"], pair["secretKey"])

    def backing_ready(self, info):
        """Read-only: the gateway's names still listed and recorded, its realm and zone the defaults, and the export holding the user's key."""
        site = self.gateway_view()
        ids = site.foreign_check(site.listed() if site.root_present() else {kind: set() for kind in KINDS})
        if len(ids) != len(KINDS):
            return False
        self.ids = ids
        self.prove_stored_backing(info)
        if not site.defaulted(ids):
            self.blocking.append("default@realm." + site.user()["realm"])
            return False
        return True
