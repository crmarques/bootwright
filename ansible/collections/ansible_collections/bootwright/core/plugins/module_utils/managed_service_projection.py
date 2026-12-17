"""Read bounded settings the managed container's startup attestation covers."""

from __future__ import annotations

import ipaddress
import re
from typing import Callable, NamedTuple

from ansible_collections.bootwright.core.plugins.module_utils import infra_service
from ansible_collections.bootwright.core.plugins.module_utils import unit_content
from ansible_collections.bootwright.core.plugins.module_utils.adapter_protocol import MAX_LINE
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical


DNS_NAME = re.compile(r"(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)*[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\Z")
IMAGE = re.compile(r"[A-Za-z0-9.:\[\]-]+(?:/[a-z0-9._-]+)+(?::[A-Za-z0-9_.-]{1,128}|@sha256:[a-f0-9]{64})\Z")
IDENTITY = '{{.ID}} {{.State.Running}} {{.ImageName}} {{with index .Config.Labels "%s"}}{{.}}{{else}}-{{end}}' % unit_content.LABEL


def dns_name(value):
    return len(value) <= 253 and DNS_NAME.fullmatch(value) is not None


def valid_host(value):
    try:
        ip_address(value)
    except ValueError:
        return dns_name(value)
    return True


def lines(configuration):
    return [line.strip() for line in configuration.splitlines() if line.strip() and not line.lstrip().startswith("#")]


def dns_settings(configuration):
    known = {"listen-address", "port", "bind-interfaces", "no-resolv", "no-hosts", "domain-needed", "bogus-priv",
             "local", "address", "host-record", "server"}
    configured = [line.partition("=") for line in lines(configuration)]
    if any(key not in known for key, _separator, _value in configured) or ("no-resolv", "", "") not in configured:
        return None
    forwarders, zones = set(), {}
    for key, _separator, value in configured:
        if key != "server":
            continue
        if value.startswith("/"):
            zone, sep, ip = value[1:].partition("/")
            if not sep or not dns_name(zone):
                return None
            zones.setdefault(zone, set()).add(ip_address(ip))
        else:
            forwarders.add(ip_address(value))
    if len(forwarders) > 256 or len(zones) > 128 or any(len(ips) > 256 for ips in zones.values()):
        return None
    return {"forwarders": sorted(forwarders), "forwardZones": [{"domain": domain, "forwarders": sorted(ips)}
                                                               for domain, ips in sorted(zones.items())]}


def ip_address(value):
    address = ipaddress.ip_address(value)
    if getattr(address, "scope_id", None):
        raise ValueError("unqualified address")
    return str(address)


def ntp_settings(configuration):
    allowed = {"bindaddress", "port", "cmdport", "allow", "local", "server"}
    fields = [line.split() for line in lines(configuration)]
    if any(parts[0] not in allowed or parts[0] == "server" and (len(parts) != 3 or parts[2] != "iburst") for parts in fields):
        return None
    sources = {parts[1] for parts in fields if parts[0] == "server"}
    if len(sources) > 256 or not all(valid_host(source) for source in sources):
        return None
    return {"upstreamSources": sorted(sources)}


def proxy_settings(configuration):
    access, acls = [], {}
    for parts in (row.split() for row in lines(configuration)):
        if parts[0] in ("include", "acl_file", "if", "else", "endif"):
            return None
        if parts[0] == "http_access":
            access.append(parts)
        if parts[0] == "acl" and len(parts) >= 4:
            acls.setdefault(parts[1], []).append(parts[2:])
    if (acls.get("bootwright_local_destinations") != [["dst", "127.0.0.0/8", "0.0.0.0/32", "::1/128", "::/128"]]
            or acls.get("bootwright_link_local_destinations") != [["dst", "169.254.0.0/16", "fe80::/10"]]
            or "manager" in acls):
        return None
    denies = [["http_access", "deny", target] for target in ("manager", "bootwright_local_destinations", "bootwright_link_local_destinations")]
    if access[:3] != denies or access[-1:] != [["http_access", "deny", "all"]]:
        return None
    allows = access[3:-1]
    if allows == [["http_access", "allow", "bootwright_clients"]]:
        return {"allowedDestinations": []}
    if not 0 < len(allows) <= 256:
        return None
    result = set()
    for rule in allows:
        if len(rule) != 5 or rule[:3] != ["http_access", "allow", "bootwright_clients"]:
            return None
        suffix = rule[3].removeprefix("bootwright_destination_")
        if re.fullmatch(r"[1-9][0-9]*", suffix) is None or not rule[3].startswith("bootwright_destination_"):
            return None
        target = acl_values(acls, rule[3], "dstdomain", "-n")
        ports = acl_values(acls, rule[4], "port")
        if not target or not valid_host(target[0].removeprefix(".")) or len(target) > 2 or len(target) == 2 and target[1] != "[" + target[0] + "]":
            return None
        if rule[4] == "bootwright_port_web" and ports == ["80", "443"]:
            result.add(target[0])
        elif rule[4] == "bootwright_port_" + suffix and ports and len(ports) == 1 and ports[0].isdigit() and 0 < int(ports[0]) <= 65535:
            address = "[" + target[0] + "]" if ":" in target[0] else target[0]
            result.add(address + ":" + ports[0])
        else:
            return None
    return {"allowedDestinations": sorted(result)}


def acl_values(acls, name, *prefix):
    values = acls.get(name, [])
    start = list(prefix)
    return values[0][len(start):] if len(values) == 1 and values[0][:len(start)] == start else None


PUBLICATION_HOUSEKEEPING = "location ~ (^|/)([.]service-[^/]+|[.]bootwright-service-owner|[.]stage(-[^/]+)?|tree[.]staging)(/|$) {"

PRIVATE_SUBTREE = "location ^~ /private/ {"

NGINX_DIRECTIVES = {
    "user", "worker_processes", "error_log", "pid", "worker_connections", "include", "default_type", "log_format",
    "access_log", "server_tokens", "sendfile", "keepalive_timeout", "listen", "ssl_certificate", "ssl_certificate_key",
    "ssl_protocols", "ssl_prefer_server_ciphers", "ssl_session_timeout", "root", "autoindex", "try_files",
}


class ArtifactConfiguration:
    """One pass over an nginx configuration in the artifact server's closed shape."""

    def __init__(self, mirror):
        self.mirror = mirror
        self.location, self.alias = mirror or ("", "")
        self.blocks, self.minimum = [], set()
        self.mapped = self.applied = self.protected = self.private_denied = self.refused = False
        self.mime_included = self.http_seen = False
        self.listen, self.protocol = "", ""

    def accept(self, line):
        owned = self.owned_location(line)
        if owned is not None:
            return owned
        if line.endswith(" {"):
            return self.open(line)
        if line == "}":
            return self.close()
        return self.directive(line)

    def owned_location(self, line):
        """Read the housekeeping and mirror locations; None when the line belongs to neither."""
        server = self.blocks == ["http", "server"]
        top = self.blocks[-1] if self.blocks else ""
        if line == PUBLICATION_HOUSEKEEPING and server and not self.protected:
            self.blocks.append("publication-housekeeping")
            self.protected, self.refused = True, False
            return True
        if line == PRIVATE_SUBTREE and server and not self.private_denied:
            self.blocks.append("private-subtree")
            self.private_denied, self.refused = True, False
            return True
        if top in ("publication-housekeeping", "private-subtree") and line != "}":
            if self.refused or line != "return 404;":
                return False
            self.refused = True
            return True
        if line == self.location and server and not self.mapped:
            self.blocks.append("mirror")
            self.mapped, self.applied = True, False
            return True
        if top == "mirror" and line != "}":
            if self.applied or line != self.alias:
                return False
            self.applied = True
            return True
        return None

    def open(self, line):
        if line not in ("http {", "events {", "server {", "location / {"):
            return False
        kind = line.split()[0]
        if kind == "http" and not self.blocks and not self.http_seen:
            self.http_seen = True
        elif (kind, self.blocks) not in (("events", []), ("server", ["http"]), ("location", ["http", "server"])):
            return False
        self.blocks.append(kind)
        return True

    def close(self):
        if not self.blocks:
            return False
        closed = self.blocks.pop()
        if (closed == "mirror" and not self.applied) or (closed in ("publication-housekeeping", "private-subtree") and not self.refused):
            return False
        if closed != "server":
            return True
        if not self.listen or (self.listen == "tls") != bool(self.protocol) or self.mapped != bool(self.mirror) or not self.protected:
            return False
        if self.private_denied != (self.listen == "plain"):
            return False
        if self.protocol:
            self.minimum.add(self.protocol)
        self.listen, self.protocol = "", ""
        self.mapped = self.protected = self.private_denied = False
        return True

    def directive(self, line):
        if "{" in line or "}" in line or not line.endswith(";") or line.count(";") != 1 or line.split()[0] not in NGINX_DIRECTIVES:
            return False
        name = line.split()[0]
        if name == "include":
            if self.blocks != ["http"] or line != "include /etc/nginx/mime.types;" or self.mime_included:
                return False
            self.mime_included = True
        elif name == "listen":
            options = line.removesuffix(";").split()
            if self.blocks != ["http", "server"] or self.listen or len(options) not in (2, 3):
                return False
            if len(options) == 3 and options[2] != "ssl":
                return False
            self.listen = "tls" if len(options) == 3 else "plain"
        elif name == "ssl_protocols":
            protocols = line.removesuffix(";").split()[1:]
            if self.blocks != ["http", "server"] or self.protocol:
                return False
            if protocols not in (["TLSv1.3"], ["TLSv1.2", "TLSv1.3"]):
                return False
            self.protocol = protocols[0]
        return True

    def settings(self):
        return {"minVersion": self.minimum.pop()} if not self.blocks and self.http_seen and len(self.minimum) == 1 else None


def artifact_settings(configuration, mirror=None):
    parsed = ArtifactConfiguration(mirror)
    for line in lines(configuration):
        if not parsed.accept(line):
            return None
    return parsed.settings()


def registry_settings(configuration):
    # Interpret only conventional indentation and simple scalar keys, never
    # YAML's alias, tag, sequence or composite forms.
    parents, values = [], {}
    for line in configuration.splitlines():
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        parsed = re.fullmatch(r"( *)[a-zA-Z][a-zA-Z0-9_]*:(?: +[^&*! ].*)?", line)
        if parsed is None:
            return None
        indent = len(parsed[1])
        if indent % 2 or indent // 2 > len(parents):
            return None
        del parents[indent // 2:]
        key, _separator, value = line.strip().partition(":")
        field = tuple(parents + [key])
        if field in values:
            return None
        values[field] = value.strip()
        if not value.strip():
            parents.append(key)
    minimum = {"tls1.2": "TLSv1.2", "tls1.3": "TLSv1.3"}.get(values.get(("http", "tls", "minimumtls")))
    return {"minVersion": minimum} if minimum else None


class Service(NamedTuple):
    """One implementation's container. `shared` content-root directories mount at the same path, `mounted`
    ones at a container path, and `data` names where the ownership-scoped data directory mounts."""
    basename: str
    destination: str
    executable: str
    arguments: str
    settings: Callable
    shared: tuple = ()
    mounted: tuple = ()
    data: str = ""
    tmpfs: tuple = ()


SERVICES = {
    "dns-server-dnsmasq-v1": Service("dnsmasq.conf", "/etc/dnsmasq.conf", "/usr/sbin/dnsmasq",
                                     r"--keep-in-foreground --conf-file=/etc/dnsmasq.conf", dns_settings),
    "ntp-server-chrony-v1": Service("chrony.conf", "/etc/chrony/chrony.conf", "/usr/sbin/chronyd",
                                    r"-d -x -[46] -f /etc/chrony/chrony.conf", ntp_settings),
    "proxy-squid-v1": Service("squid.conf", "/etc/squid/squid.conf", "/usr/sbin/squid",
                              r"-f /etc/squid/squid.conf -N", proxy_settings,
                              tmpfs=("/var/log/squid:rw,nosuid,nodev,noexec,size=64m,mode=1777",)),
    "registry-distribution-v1": Service("config.yml", "/etc/distribution/config.yml", "/bin/registry",
                                        r"serve /etc/distribution/config.yml", registry_settings,
                                        mounted=(("tls", "/etc/distribution/tls"), ("auth", "/etc/distribution/auth")),
                                        data="/var/lib/registry"),
    "artifact-server-nginx-v1": Service("nginx.conf", "/etc/nginx/nginx.conf", "/usr/sbin/nginx",
                                        r'-g "daemon off;"', artifact_settings, shared=("tls", "public")),
}


UNIT_FIELDS = {
    "[Unit]": {"Description", "After", "Wants"},
    "[Container]": {"Image", "ContainerName", "Label", "Network", "User", "Entrypoint", "Exec", "Environment",
                    "SecurityLabelLevel", "Volume", "Tmpfs"},
    "[Service]": {"Restart", "TimeoutStartSec"},
    "[Install]": {"WantedBy"},
}


def runs_configuration(unit, root, source, service, owner=""):
    section, sections, fields = "", set(), {}
    for line in lines(unit):
        if line in UNIT_FIELDS:
            if line in sections:
                return False
            sections.add(line)
            section = line
            continue
        key, delimiter, value = line.partition("=")
        if not delimiter or key not in UNIT_FIELDS.get(section, ()):
            return False
        if section == "[Container]":
            fields.setdefault(key, []).append(value)
    entry, execution = fields.get("Entrypoint"), fields.get("Exec", [])
    config = source + ":" + service.destination + ":ro,Z"
    volumes = fields.get("Volume", [])
    allowed = {config}
    allowed.update(root + "/" + name + ":" + root + "/" + name + ":ro,Z" for name in service.shared)
    allowed.update(root + "/" + name + ":" + path + ":ro,Z" for name, path in service.mounted)
    if service.data:
        if not isinstance(owner, str) or re.fullmatch(r"ctx-[0-9a-f]{32}", owner) is None:
            return False
        data = root + "/data/" + owner + ":" + service.data
        if data not in volumes:
            return False
        allowed.add(data)
    return (entry == [service.executable] and len(execution) == 1 and re.fullmatch(service.arguments, execution[0]) is not None
            and config in volumes and len(set(volumes)) == len(volumes) and set(volumes) <= allowed
            and all(value == "OTEL_TRACES_EXPORTER=none" for value in fields.get("Environment", []))
            and fields.get("Tmpfs", []) in ([], list(service.tmpfs)))


def running_container(runner, name):
    code, result = infra_service.podman(runner, ["inspect", "--type", "container", "--format", IDENTITY, name])
    if code != 0 or len(result) > 2048:
        return None
    fields = result.split()
    if len(fields) != 4 or fields[1] != "true" or re.fullmatch(r"[a-f0-9]{64}", fields[0]) is None:
        return None
    if IMAGE.fullmatch(fields[2]) is None or fields[3] != "-" and re.fullmatch(r"[a-f0-9]{64}", fields[3]) is None:
        return None
    return fields


def observe_projection(runner, request, observation, paths):
    if observation.get("unit") != "active" or not observation.get("container"):
        return None
    instance = running_container(runner, request["unit"])
    if instance is None or instance[2] != observation["container"]:
        return None
    image, digest = instance[2:]
    result = {"version": "1", "image": image}
    implementation = request.get("implementation") or request.get("version")
    selected = SERVICES.get(implementation)
    if not selected or digest == "-" or image != request["image"] or not observation.get("startedAfterFiles"):
        return result
    root = request["contentRoot"]
    source = root + "/config/" + selected.basename
    if source not in paths:
        return result
    unit = infra_service.UNIT_DIRECTORY + request["unit"] + ".container"
    matched, definition, contents = infra_service.startup_snapshot(unit, paths, digest, source)
    if running_container(runner, request["unit"]) != instance:
        return None
    owner = request.get("identity", {}).get("ownershipId", "")
    if not matched or contents is None or not runs_configuration(definition, root, source, selected, owner):
        return result
    try:
        if implementation == "artifact-server-nginx-v1" and request.get("mirrorEnvironment"):
            environment, owner = request["mirrorEnvironment"], request["identity"]["ownershipId"]
            path = "/mirror/" + environment + "/"
            fields = selected.settings(contents.decode("ascii"), ("location " + path + " {", "alias " + root + "/public" + path + owner + "/;"))
        else:
            fields = selected.settings(contents.decode("ascii"))
    except ValueError:
        return result
    if fields is not None:
        with_settings = dict(result, settings=fields)
        if len(canonical(with_settings)) <= MAX_LINE:
            return with_settings
    return result
