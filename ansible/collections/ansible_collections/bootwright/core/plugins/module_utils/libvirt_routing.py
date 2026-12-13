"""The one nftables table a libvirt provider host owns: routing, NAT and isolation of its VLAN legs.

Each provider with a tagged managed Network holds one table,
`inet bootwright-<context>-<provider>-routing`, in one owned oneshot unit of
that name. The unit loads the ruleset with `nft -f` from an owned file under
/etc/bootwright/routing, so nft replaces the whole table in one transaction at
boot and at apply, before NetworkManager brings any leg up, and stopping the
unit deletes it. The ruleset is a file under /etc rather than the unit's
standard input because SELinux confines nft to iptables_t, which may not read
the memfd systemd passes as StandardInputData, while a file created under /etc
takes etc_t, which it may read. Firewalld's
own configuration is never changed: the table is an extra set of base chains
whose drop and reject verdicts are final whatever another table accepts.
"""

from __future__ import annotations

import errno
import ipaddress
import json
import os
import stat
import sys

from ansible_collections.bootwright.core.plugins.module_utils import atomic_publish, bounded_process, host_packages, owned_unit
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical
from ansible_collections.bootwright.core.plugins.module_utils.systemd_dropins import vendor_dropins
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_nm_connections import DEVICE, context_owner, identity, legs_of, trunks_of
from ansible_collections.bootwright.core.plugins.module_utils.libvirt_vlan_refusal import (
    ENVIRONMENT, SYSTEMCTL, SYSTEMD, WANTS, canonical_order, command)

NFT = "/usr/sbin/nft"
UNSHARE = "/usr/bin/unshare"
REFERENCE_TIMEOUT = 30
REFERENCE_RULE_COUNTS = {"input": 2, "forward": 12, "postrouting": 1}
REFERENCE_SETS = ("trunks", "legs", "nat_legs", "managed", "addressless", "routed", "nat_prefixes", "kept_prefixes")
# A list in the same nft transaction reads its pre-commit caches. The isolated
# helper commits the frozen rules first and then lists the kernel's result.
RENDER_REFERENCE = r"""
import os
import sys

nft, table = sys.argv[1:]
pid = os.posix_spawn(nft, [nft, "-f", "-"], os.environ)
_, result = os.waitpid(pid, 0)
if os.waitstatus_to_exitcode(result) != 0:
    sys.exit(1)
os.execv(nft, [nft, "-j", "list", "table", "inet", table])
"""
REFERENCE_UNANSWERED = (
    "the host could not render the reference routing table in a private network namespace (unshare --net). "
    "Restore namespace and nft access on the provider host, then repeat the apply."
)
SYSCTL = "/usr/sbin/sysctl"
FORWARDING = "/proc/sys/net/ipv4/ip_forward"
BRIDGE_SYSCTLS = "/proc/sys/net/bridge"
BRIDGE_INTERFACES = "/sys/class/net"
BRIDGE_FILTERS = ("iptables", "ip6tables")
MARK = "# Bootwright owned routing: "
RULES = "/etc/bootwright/routing"
MAX_RULES = 1 << 16
WRITE_ATTEMPTS = 3
TABLE_MARK = "Bootwright owned routing: "
MAX_OUTPUT = 1 << 20
MAX_DEVICES = 64
MAX_PREFIXES = 128
SETTINGS = "/var/lib/bootwright/host-settings"
SETTING_VERSION = "host-setting-prior-v1"
ROUTING_KEYS = frozenset(("bridges", "forwarding", "keptPrefixes", "managedDevices", "natPrefixes", "routed"))


def executable(path):
    return os.path.isfile(path) and os.access(path, os.X_OK)


def canonical_prefixes(values, what, version=None, ordered=True):
    if not isinstance(values, list) or len(values) > MAX_PREFIXES:
        raise ValueError("invalid %s" % what)
    networks = []
    for value in values:
        network = ipaddress.ip_network(value, strict=True)
        if str(network) != value or network.prefixlen == 0 or (version and network.version != version):
            raise ValueError("invalid %s" % what)
        networks.append(network)
    if len(set(networks)) != len(networks) or (ordered and networks != sorted(networks, key=canonical_order)):
        raise ValueError("the %s are not canonical" % what)
    return networks


def routed_pairs(values, devices):
    """The declared pairs of leg devices in request order, each with its reverse declared too."""
    if not isinstance(values, list) or len(values) > len(devices) * len(devices):
        raise ValueError("invalid routed pairs")
    pairs = []
    for value in values:
        if not isinstance(value, dict) or set(value) != {"from", "to"}:
            raise ValueError("invalid routed pair")
        source, target = value["from"], value["to"]
        if source not in devices or target not in devices or source == target:
            raise ValueError("a routed pair names no two legs of the provider")
        pairs.append((source, target))
    if len(set(pairs)) != len(pairs) or any((target, source) not in pairs for source, target in pairs):
        raise ValueError("a routed pair is repeated or lacks its reverse")
    return pairs


def unit_of(request):
    """The provider's routing unit, named whether or not it is wanted so a later apply or removal takes it back."""
    context, provider = identity(request)
    unit = "bootwright-%s-%s-routing.service" % (context, provider)
    if request.get("routingUnit") != unit:
        raise ValueError("the routing unit does not match the frozen provider")
    return unit


def idle(request):
    """The table a provider with no VLAN leg holds none of: its unit and marks only, for its removal by name."""
    unit = unit_of(request)
    return {"unit": unit, "table": unit[:-len(".service")], "forwarding": False, "owner": context_owner(request), "trunks": [], "legs": [],
            "nat_legs": [], "managed": [], "routed": [], "nat_prefixes": [], "kept_prefixes": [], "addressless": []}


def model(request):
    """The frozen table, or None when the provider has no VLAN leg.

    Every value is validated against the frozen trunks and legs, so the unit
    can only route, NAT and isolate what the request declares.
    """
    unit = unit_of(request)
    if not any(request.get(key) for key in ("legs", "routing", "trunks")):
        return None
    trunks = trunks_of(request)
    legs = legs_of(request, trunks)
    routing = request.get("routing")
    if not legs and not routing:
        return None
    if not isinstance(routing, dict) or not set(routing) <= ROUTING_KEYS:
        raise ValueError("invalid routing")
    bridges = routing.get("bridges", [])
    if (not isinstance(bridges, list) or any(not isinstance(name, str) or not DEVICE.fullmatch(name) for name in bridges)
            or bridges != sorted(set(bridges)) or not (bridges or legs)):
        raise ValueError("invalid managed bridges")
    forwarding = routing.get("forwarding", False)
    managed = routing.get("managedDevices") or []
    if not isinstance(forwarding, bool) or not isinstance(managed, list) or len(managed) > MAX_DEVICES:
        raise ValueError("invalid routing")
    # Each element is written into the ruleset quoted, so only an interface
    # name the request itself freezes may reach it.
    if any(not isinstance(device, str) or not DEVICE.match(device) for device in managed):
        raise ValueError("the managed devices are not interface names")
    devices = [leg["device"] for leg in legs]
    if managed != sorted({trunk["bridge"] for trunk in trunks} | set(devices) | set(bridges) | managed_bridges(request)):
        raise ValueError("the managed devices are not exactly the provider's trunks, legs and managed bridges")
    routed = routed_pairs(routing.get("routed") or [], devices)
    addressless = [leg["device"] for leg in legs if not leg["address"]]
    if any(source in addressless or target in addressless for source, target in routed):
        raise ValueError("an addressless leg cannot route")
    nat_legs = [leg["device"] for leg in legs if leg["forward"] == "nat"]
    nat = canonical_prefixes(routing.get("natPrefixes") or [], "NAT prefixes", 4, ordered=False)
    kept = canonical_prefixes(routing.get("keptPrefixes") or [], "kept prefixes", 4)
    if set(nat) != {ipaddress.ip_network(leg["cidr"]) for leg in legs if leg["forward"] == "nat"}:
        raise ValueError("the NAT prefixes are not exactly those of the NAT legs")
    if not {ipaddress.ip_network(leg["cidr"]) for leg in legs} <= set(kept):
        raise ValueError("the kept prefixes omit a leg")
    if forwarding != bool(nat_legs or routed):
        raise ValueError("forwarding is required exactly by a NAT leg or a routed pair")
    return {
        "unit": unit, "table": unit[:-len(".service")], "forwarding": forwarding, "owner": context_owner(request),
        "trunks": [trunk["bridge"] for trunk in trunks], "legs": devices, "nat_legs": nat_legs,
        "managed": list(managed), "routed": routed, "nat_prefixes": nat, "kept_prefixes": kept, "addressless": addressless,
    }


def managed_bridges(request):
    """The bridge of every managed libvirt network the request freezes."""
    networks = request.get("networks") or []
    if not isinstance(networks, list):
        raise ValueError("invalid networks")
    found = set()
    for network in networks:
        if not isinstance(network, dict):
            raise ValueError("invalid network")
        if network.get("managed") is True:
            found.add(network.get("bridge"))
    return found


def set_line(name, kind, elements, interval=False):
    """One set on one line; a set with no element omits its elements clause."""
    clauses = ["type %s;" % kind] + (["flags interval;", "auto-merge;"] if interval else [])
    if elements:
        clauses.append("elements = { %s };" % ", ".join(elements))
    return "set %s { %s }" % (name, " ".join(clauses))


def ruleset(table):
    """The exact nft input the unit loads, one statement per line.

    The table is added and deleted first, so one transaction replaces it
    whether or not it exists. Base chain priorities run before libvirt's
    filter (0) and srcnat and firewalld's (filter + 10): a drop or reject here
    is final in any table, an accept only ends this table's chain. Forward
    order: anything untagged through a trunk drops, IPv6 to or from a leg is
    rejected, replies pass, declared pairs pass, anything new into a leg is
    rejected (a guest libvirt's own chain accepts out of a NAT network
    included), a NAT leg reaches every interface outside the provider's
    managed set except the kept prefixes, and anything else out of a leg is
    rejected. Only a NAT leg's prefix is masqueraded, and never towards a
    kept prefix or a managed interface.
    """
    name = table["table"]
    lines = ["table inet %s" % name, "delete table inet %s" % name, "table inet %s {" % name,
             'comment "%s"' % table_mark(table)]
    lines += [set_line(set_name, "ifname", ['"%s"' % device for device in table[set_name]])
              for set_name in ("trunks", "legs", "nat_legs", "managed", "addressless")]
    lines.append(set_line("routed", "ifname . ifname", ['"%s" . "%s"' % pair for pair in table["routed"]]))
    lines += [set_line(set_name, "ipv4_addr", [str(network) for network in table[set_name]], True)
              for set_name in ("nat_prefixes", "kept_prefixes")]
    lines += [
        "chain input {",
        "type filter hook input priority filter - 10; policy accept;",
        "iifname @trunks drop",
        "iifname @addressless drop",
        "}",
        "chain forward {",
        "type filter hook forward priority filter - 10; policy accept;",
        "iifname @trunks drop",
        "oifname @trunks drop",
        "iifname @addressless reject",
        "oifname @addressless reject",
        "meta nfproto ipv6 iifname @legs reject",
        "meta nfproto ipv6 oifname @legs reject",
        "iifname @managed oifname @managed iifname . oifname != @routed reject",
        "ct state established,related accept",
        "iifname . oifname @routed accept",
        "oifname @legs reject",
        "iifname @nat_legs oifname != @managed ip daddr != @kept_prefixes accept",
        "iifname @legs reject",
        "}",
        "chain postrouting {",
        "type nat hook postrouting priority srcnat - 10; policy accept;",
        "ip saddr @nat_prefixes ip daddr != @kept_prefixes oifname != @managed masquerade",
        "}",
        "}",
    ]
    return "\n".join(lines) + "\n"


def owned_of(table, root=SYSTEMD, owner=0, rules=RULES):
    return owned_unit.unit(table["unit"], (owner_mark(table) + table["unit"] + "\n").encode(), unit_content(table, rules), WANTS, root, owner)


def rules_path(table, rules=RULES):
    return os.path.join(rules, table["table"] + ".nft")


def table_mark(table):
    return TABLE_MARK + table["owner"] + " " + table["unit"]


def owner_mark(table):
    return MARK + table["owner"] + " "


def rules_content(table):
    """The owned ruleset file: the mark line naming the unit, then the ruleset nft loads."""
    return (owner_mark(table) + table["unit"] + "\n" + ruleset(table)).encode()


def unit_content(table, rules=RULES):
    """The owned unit: it loads the ruleset file before the network comes up and fails when no table results.

    The start and every reload load the same file in place: nft applies it in
    one transaction, and one it refuses leaves the table it replaced loaded,
    while a stop deletes the table. The listing after each load fails the
    start or reload when nft exited 0 having loaded nothing.
    """
    name, path = table["table"], rules_path(table, rules)
    lines = [owner_mark(table) + table["unit"], "[Unit]", "Description=Bootwright routes and isolates the VLAN legs on owned trunks",
             "Before=network-pre.target NetworkManager.service virtnetworkd.service", "Wants=network-pre.target", "",
             "[Service]", "Type=oneshot", "RemainAfterExit=yes"]
    load, listed, forwarding_line = "%s -f %s" % (NFT, path), "%s list table inet %s" % (NFT, name), "%s -w net.ipv4.ip_forward=1" % SYSCTL
    lines += ["ExecStart=" + load, "ExecStartPost=" + listed]
    if table["forwarding"]:
        lines.append("ExecStartPost=" + forwarding_line)
    lines += ["ExecReload=" + load, "ExecReload=" + listed]
    if table["forwarding"]:
        lines.append("ExecReload=" + forwarding_line)
    lines += ["ExecStopPost=-%s delete table inet %s" % (NFT, name), "", "[Install]", "WantedBy=multi-user.target", ""]
    return "\n".join(lines).encode()


def proved_directory(path, owner):
    """Whether one ruleset directory exists; one that is a link, not root's or writable by another user is refused."""
    try:
        info = os.lstat(path)
    except FileNotFoundError:
        return False
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != owner or stat.S_IMODE(info.st_mode) & 0o022:
        raise ValueError("unsafe routing ruleset directory %s" % path)
    return True


def rules_file(table, rules=RULES, owner=0):
    """What lies at the ruleset path: present, owned by its mark, and holding exactly the frozen ruleset.

    The owned file is a regular root file of mode 0644 with one link whose
    first line is the mark naming the unit; a link or anything else at the
    path is present and never owned.
    """
    if not all(proved_directory(path, owner) for path in (os.path.dirname(rules), rules)):
        return False, True, False
    expected = rules_content(table)
    try:
        fd = os.open(rules_path(table, rules), os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    except FileNotFoundError:
        return False, True, False
    except OSError:
        return True, False, False
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode):
            return True, False, False
        content = os.read(fd, max(MAX_RULES, len(expected) + 1))
    finally:
        os.close(fd)
    owned = (info.st_uid == owner and info.st_nlink == 1 and stat.S_IMODE(info.st_mode) == 0o644
             and content.startswith((owner_mark(table) + table["unit"] + "\n").encode()))
    return True, owned, owned and content == expected


def ensure_directory(path, owner):
    """Create one missing ruleset directory root:root 0755, then prove it."""
    if not proved_directory(path, owner):
        try:
            os.mkdir(path, 0o755)
        except FileExistsError:
            pass
        else:
            os.chmod(path, 0o755)
        if not proved_directory(path, owner):
            raise FileNotFoundError(errno.ENOENT, "a routing ruleset directory vanished", path)


def write_rules(table, rules, owner):
    """Publish the ruleset file atomically through a hidden stage in its own directory.

    A file created under /etc takes etc_t, the directory's default type, which
    the iptables_t domain nft runs in may read; os.replace keeps the stage's
    type, so nothing is relabeled. A removal on another provider may take back
    the shared, empty ruleset directory between its creation and the stage,
    so the write starts again a bounded number of times.
    """
    for attempt in range(WRITE_ATTEMPTS):
        try:
            for path in (os.path.dirname(rules), rules):
                ensure_directory(path, owner)
            held = os.open(rules, atomic_publish.DIRECTORY)
        except FileNotFoundError:
            if attempt == WRITE_ATTEMPTS - 1:
                raise
            continue
        try:
            prefix = owned_unit.stage_prefix(table["unit"]).replace("-unit-", "-routing-", 1)
            owned_unit.sweep(held, prefix)
            atomic_publish.publish(held, os.path.basename(rules_path(table, rules)), rules_content(table), 0o644, prefix)
        finally:
            os.close(held)
        return


def remove_rules(table, rules, owner):
    """Remove the owned ruleset file, then the ruleset directory while it is empty, never its parent."""
    removed = False
    path = rules_path(table, rules)
    if os.path.lexists(path):
        os.unlink(path)
        removed = True
    if proved_directory(rules, owner):
        try:
            os.rmdir(rules)
        except OSError as error:
            if error.errno not in (errno.ENOTEMPTY, errno.EEXIST, errno.ENOENT):
                raise
    return removed


def nft_items(output):
    if len(output) >= MAX_OUTPUT:
        return None
    try:
        items = json.loads(output or "{}").get("nftables")
    except (ValueError, AttributeError, RecursionError):
        return None
    return items if isinstance(items, list) else None


def nft_json(runner, arguments):
    code, output, _error = command(runner, [NFT, "-j"] + arguments)
    return nft_items(output) if code == 0 else None


def table_listed(runner, name):
    """Whether the host holds an inet table of that name, or None when nft did not answer."""
    items = nft_json(runner, ["list", "tables"])
    if items is None:
        return None
    return any(isinstance(item, dict) and isinstance(item.get("table"), dict) and item["table"].get("family") == "inet"
               and item["table"].get("name") == name for item in items)


def reference_listing(table):
    """Render the frozen ruleset in its own network namespace and return nft's JSON."""
    argv = [UNSHARE, "--net", "--", sys.executable, "-I", "-B", "-c", RENDER_REFERENCE, NFT, table["table"]]
    try:
        result = bounded_process.run(argv, data=rules_content(table), timeout=REFERENCE_TIMEOUT,
                                     limit=MAX_OUTPUT, environment=ENVIRONMENT)
    except bounded_process.Failure:
        return None
    return nft_items(result.stdout) if result.code == 0 else None


def _without_handles(value, depth=0):
    if depth > 32:
        raise ValueError("routing data is too deeply nested")
    if isinstance(value, dict):
        return {key: _without_handles(nested, depth + 1) for key, nested in value.items() if key != "handle"}
    if isinstance(value, list):
        return [_without_handles(nested, depth + 1) for nested in value]
    return value


def canonical_listing(items, table):
    """Compare every nft field except handles, metadata and order between independent objects."""
    if items is None:
        return None
    entities, rules = {}, {}
    for item in items:
        if not isinstance(item, dict) or len(item) != 1:
            return None
        kind, entry = next(iter(item.items()))
        if not isinstance(entry, dict):
            return None
        if kind == "metainfo":
            continue
        if entry.get("family") != "inet":
            return None
        native_table = entry.get("name") if kind == "table" else entry.get("table")
        if native_table != table["table"]:
            return None
        try:
            value = _without_handles(entry)
        except ValueError:
            return None
        if kind == "rule":
            chain = entry.get("chain")
            if not isinstance(chain, str) or not isinstance(entry.get("expr"), list):
                return None
            rules.setdefault(chain, []).append(canonical(value))
            continue
        name = entry.get("name")
        if kind not in ("table", "set", "chain") or not isinstance(name, str) or (kind, name) in entities:
            return None
        if kind == "set" and "elem" in value:
            elements = value["elem"]
            if not isinstance(elements, list):
                elements = [elements]
            value["elem"] = sorted(elements, key=canonical)
        if kind == "table" and value.get("comment") != table_mark(table):
            return None
        entities[kind, name] = canonical(value)
    if ("table", table["table"]) not in entities or any(("chain", chain) not in entities for chain in rules):
        return None
    if any(("set", name) not in entities for name in REFERENCE_SETS):
        return None
    if {chain: len(entries) for chain, entries in rules.items()} != REFERENCE_RULE_COUNTS:
        return None
    return entities, rules


def loaded(items, table, reference):
    """The live table equals the complete reference, in each chain's rule order."""
    expected = canonical_listing(reference, table)
    return expected is not None and canonical_listing(items, table) == expected


def checked_prior(row):
    """A forwarding record this version wrote: the value the host held before this provider first set it."""
    if not isinstance(row, dict) or set(row) != {"version", "key", "prior"} or row["version"] != SETTING_VERSION:
        return None
    return row if row["key"] == "net.ipv4.ip_forward" and row["prior"] in ("0", "1") else None


def prior_record(table, settings=SETTINGS, owner=0):
    return host_packages.FileJournal(settings, "%s-%s.json" % (table["owner"], table["table"]), owner, checked_prior)


def record_prior_forwarding(table, settings=SETTINGS, owner=0):
    """Record the host's forwarding value once, before the unit first sets it; a later apply keeps the first record."""
    record = prior_record(table, settings, owner)
    try:
        if record.read() is not None:
            return
    except host_packages.Unknown as unknown:
        raise ValueError(journal_refusal(unknown, "the forwarding record")) from None
    try:
        with open(FORWARDING, encoding="ascii") as source:
            value = source.read(8).strip()
    except (OSError, ValueError):
        value = ""
    if value not in ("0", "1"):
        raise ValueError("the host's net.ipv4.ip_forward could not be read before the routing table first sets it")
    try:
        record.write({"version": SETTING_VERSION, "key": "net.ipv4.ip_forward", "prior": value})
    except host_packages.Unknown as unknown:
        raise ValueError(journal_refusal(unknown, "the forwarding record")) from None


def journal_refusal(unknown, what):
    if unknown.path:
        return "%s %s cannot be read by this version; remove it and repeat" % (what, unknown.path)
    return "%s could not be read or written safely; check its directory and repeat" % what


def release_prior_forwarding(request, settings=SETTINGS, owner=0):
    """Release the forwarding record and answer the value it held, or empty when none was recorded; the setting stays."""
    try:
        row = prior_record(idle(request), settings, owner).remove()
    except host_packages.Unknown as unknown:
        raise ValueError(journal_refusal(unknown, "the forwarding record")) from None
    return row["prior"] if row else ""


def forwarding():
    try:
        with open(FORWARDING, encoding="ascii") as source:
            return source.read(8).strip() == "1"
    except (OSError, ValueError):
        return False


def blank(name="", table=""):
    return {"name": name, "table": table, "answered": True, "present": False, "owned": False, "enabled": False,
            "state": "", "loaded": False, "forwarding": False}


def unit_state(runner, name, root):
    """The unit's active state, whether systemd loads only its own file and whether it loaded it, or None when systemd did not answer.

    A loaded unit whose file changed since systemd read it (NeedDaemonReload)
    counts as not loaded, so an apply cut off before its daemon-reload repeats it.
    """
    code, output, _error = command(runner, [SYSTEMCTL, "show", "--property=LoadState", "--property=ActiveState",
                                            "--property=FragmentPath", "--property=DropInPaths", "--property=NeedDaemonReload", name])
    values = dict(line.split("=", 1) for line in output.splitlines() if "=" in line)
    if code not in (0, 4) or values.get("LoadState") not in ("loaded", "not-found"):
        return None
    state = values.get("ActiveState", "")
    if values.get("LoadState") == "not-found" and state == "inactive":
        state = ""
    own = vendor_dropins(values.get("DropInPaths")) and values.get("FragmentPath", "") in ("", os.path.join(root, name))
    return state, own, values.get("LoadState") == "loaded", values.get("NeedDaemonReload") == "yes"


def inspect(runner, request, root=SYSTEMD, owner=0, rules=RULES, prove_presence=True):
    """The frozen table's unit, ruleset file, enablement and live table, read-only, or a blank answer when there is none."""
    table = model(request)
    if table is None:
        return inspect_table(runner, idle(request), root, owner, rules, False), None
    return inspect_table(runner, table, root, owner, rules, prove_presence), table


def removed_pending_reload(shown):
    """A unit systemd still holds after its files went, stopped and awaiting the reload a cut-off removal did not reach."""
    return shown[3] and shown[0] in ("inactive", "failed")


def inspect_table(runner, table, root=SYSTEMD, owner=0, rules=RULES, prove_presence=True):
    """The unit, its ruleset file, its enablement and the live table: `held` is whether the host lists the table at all.

    The ruleset file counts as part of the unit: present when either is, owned
    only while every one present carries this provider's mark, and current
    only while both hold exactly the frozen content.
    """
    result = blank(table["unit"])
    try:
        present, owned, current, enabled = owned_unit.inspect(owned_of(table, root, owner, rules))
    except OSError:
        # A symbolic link or another file that cannot be opened as a regular one is never the owned unit.
        present, owned, current, enabled = True, False, False, os.path.lexists(os.path.join(root, WANTS, table["unit"]))
    filed, file_owned, file_current = rules_file(table, rules, owner)
    held_any = present or enabled or filed
    result.update(present=held_any, owned=owned and file_owned and held_any, enabled=enabled, current=current and file_current,
                  unit_current=current, rules_current=file_current, filed=filed, held=False)
    shown = unit_state(runner, table["unit"], root)
    if shown is None:
        result["answered"] = False
        return result
    result["state"], result["stale"] = shown[0], shown[3]
    if not shown[1] or (not present and shown[2] and not removed_pending_reload(shown)):
        result.update(present=True, owned=False)
    listed = table_listed(runner, table["table"]) if executable(NFT) or table["legs"] else False
    if listed is None:
        result["answered"] = False
        return result
    result["held"] = listed
    if listed:
        result.update(present=True, table=table["table"])
        items = nft_json(runner, ["list", "table", "inet", table["table"]])
        if items is None:
            result["answered"] = False
            return result
        if prove_presence and result["owned"] and result["state"] == "active":
            reference = reference_listing(table)
            result["reference_unanswered"] = canonical_listing(reference, table) is None
            result["loaded"] = loaded(items, table, reference)
    result["forwarding"] = forwarding()
    return result


def bridge_netfilter(table, proc=BRIDGE_SYSCTLS, interfaces=BRIDGE_INTERFACES):
    """Refuse an enabled or unproved bridge hook before a routing apply.

    Linux calls an IP hook if either the network namespace or the bridge has
    its flag set. See br_nf_pre_routing in
    https://github.com/torvalds/linux/blob/v6.18/net/bridge/br_netfilter_hooks.c.
    A missing sysctl directory means the module is unavailable. A new trunk
    has no bridge directory yet, so only the namespace flags apply to it.
    """
    if table is None or not table["trunks"]:
        return []
    trunks = table["trunks"]
    if not _directory_available(os.path.dirname(proc)):
        return [f"cannot read the network sysctl directory for trunk {trunks[0]}"]
    try:
        if not stat.S_ISDIR(os.stat(proc).st_mode):
            return [f"cannot read br_netfilter settings at {proc}"]
    except FileNotFoundError:
        return []
    except OSError:
        return [f"cannot read br_netfilter settings at {proc}"]

    for family in BRIDGE_FILTERS:
        flag = "bridge-nf-call-" + family
        refusal = _bridge_filter_refusal(os.path.join(proc, flag), flag, trunks[0])
        if refusal:
            return [refusal]
    if not _directory_available(interfaces):
        return [f"cannot read the network interfaces directory for trunk {trunks[0]}"]
    for trunk in trunks:
        bridge = os.path.join(interfaces, trunk, "bridge")
        try:
            if not stat.S_ISDIR(os.stat(bridge).st_mode):
                return [f"cannot read br_netfilter settings for trunk {trunk}"]
        except FileNotFoundError:
            continue
        except OSError:
            return [f"cannot read br_netfilter settings for trunk {trunk}"]
        for family in BRIDGE_FILTERS:
            flag = "nf_call_" + family
            refusal = _bridge_filter_refusal(os.path.join(bridge, flag), flag, trunk)
            if refusal:
                return [refusal]
    return []


def _directory_available(path):
    try:
        return stat.S_ISDIR(os.stat(path).st_mode)
    except OSError:
        return False


def _bridge_filter_refusal(path, flag, trunk):
    try:
        with open(path, encoding="ascii") as stream:
            raw = stream.read(8)
            value = raw.strip() if len(raw) < 8 else ""
    except (OSError, UnicodeError):
        value = ""
    if value == "0":
        return ""
    if value != "1":
        return f"cannot prove whether br_netfilter passes bridged frames of trunk {trunk}: read {path} on the provider host"
    return (
        f"br_netfilter passes bridged frames of trunk {trunk} to the routing chains ({flag}=1). "
        "Set net.bridge.bridge-nf-call-iptables, net.bridge.bridge-nf-call-ip6tables and enabled per-bridge flags to 0, "
        "or unload br_netfilter, then repeat the apply after correcting the host."
    )


def routing_apply_refusals(request):
    if not request.get("trunks"):
        return []
    try:
        table = model(request)
    except (ValueError, KeyError, TypeError):
        return ["the frozen routing table could not be read"]
    return bridge_netfilter(table)


def forwarding_required(request):
    """Whether the frozen table needs IPv4 forwarding; a request that does not validate needs none it can prove."""
    try:
        table = model(request)
    except (ValueError, KeyError, TypeError):
        return False
    return bool(table and table["forwarding"])


def evidence(result):
    return {key: result[key] for key in ("name", "table", "answered", "present", "owned", "enabled", "state", "loaded", "forwarding")}


def observe(runner, request, root=SYSTEMD, owner=0, rules=RULES, prove_presence=True):
    """The routing evidence and why an apply or removal would refuse."""
    try:
        result, table = inspect(runner, request, root, owner, rules, prove_presence)
    except (ValueError, KeyError, TypeError, OSError):
        unit = request.get("routingUnit")
        return dict(blank(unit if isinstance(unit, str) else ""), answered=False), ["the frozen routing table could not be read"], []
    apply_refusals = [REFERENCE_UNANSWERED] if result.get("reference_unanswered") else []
    return evidence(result), refusals(result, table or idle(request), table is not None), apply_refusals


def refusals(result, table, wanted=True):
    found = []
    if wanted and not executable(NFT):
        found.append("a tagged managed Network needs /usr/sbin/nft installed; Bootwright never installs it")
    if not result["answered"]:
        found.append("the host did not answer systemctl show or nft list for routing unit %s, so nothing proves it free; "
                     "restore them and repeat" % table["unit"])
    elif result["held"] and not (result["owned"] and result["state"] == "active"):
        found.append("nftables table inet %s exists while its owned unit %s does not run, so nothing proves it this provider's; "
                     "remove it with nft delete table inet %s and repeat" % (table["table"], table["unit"], table["table"]))
    elif result["present"] and not result["owned"]:
        found.append("routing unit %s or its ruleset file under %s is not this provider's, or the unit carries a drop-in or another "
                     "enablement; remove it and repeat" % (table["unit"], RULES))
    return found


def require(runner, arguments):
    code, _output, _error = command(runner, arguments)
    if code != 0:
        raise ValueError("a routing table operation failed; check systemctl status of the unit and repeat")


def settle(runner, table, root, owner, rules, before, settings=SETTINGS):
    """Install, enable and start the unit, or reload it while its files or live table drifted.

    The ruleset file is written before the unit that loads it. A reload
    replaces the table in place and never stops the unit, whose stop deletes
    the table, so the legs are never left without one; only a unit that does
    not run is started.
    """
    name = table["unit"]
    changed = False
    if table["forwarding"]:
        record_prior_forwarding(table, settings, owner)
    if not before["rules_current"]:
        write_rules(table, rules, owner)
        changed = True
    changed = owned_unit.converge(runner, owned_of(table, root, owner, rules)) or changed
    if before["state"] != "active":
        require(runner, [SYSTEMCTL, "start", name])
        changed = True
    elif not before["current"] or not before["loaded"] or (table["forwarding"] and not before["forwarding"]):
        require(runner, [SYSTEMCTL, "reload", name])
        changed = True
    after = inspect_table(runner, table, root, owner, rules)
    if after.get("reference_unanswered"):
        raise ValueError(REFERENCE_UNANSWERED)
    if not (after["answered"] and after["owned"] and after["enabled"] and after["state"] == "active" and after["loaded"]
            and (after["forwarding"] or not table["forwarding"])):
        raise ValueError("the host does not hold the frozen routing table %s under its owned unit" % table["table"])
    return changed


def retire(runner, table, root, owner, rules, before):
    """Stop and remove the unit, delete the table it held, then remove its ruleset file, and prove all gone."""
    name = table["unit"]
    changed = False
    if before["state"] not in ("", "inactive"):
        require(runner, [SYSTEMCTL, "stop", name])
        changed = True
    changed = owned_unit.remove(runner, owned_of(table, root, owner, rules)) or changed
    if before["state"] == "active" and table_listed(runner, table["table"]):
        require(runner, [NFT, "delete", "table", "inet", table["table"]])
    changed = remove_rules(table, rules, owner) or changed
    after = inspect_table(runner, table, root, owner, rules, prove_presence=False)
    if not after["answered"] or after["present"] or after["filed"] or after["enabled"] or after["state"] or after["held"]:
        raise ValueError("routing unit %s, its ruleset file or table inet %s remains after removal" % (name, table["table"]))
    return changed


def manage(runner, request, state, root=SYSTEMD, owner=0, rules=RULES, settings=SETTINGS):
    """Hold the frozen table under its owned unit and ruleset file, or remove them, refusing what is not this provider's."""
    table = model(request)
    wanted = table is not None
    if not wanted:
        table, state = idle(request), "absent"
    result = inspect_table(runner, table, root, owner, rules, prove_presence=state == "present")
    found = refusals(result, table, wanted)
    if state == "present":
        found += bridge_netfilter(table)
        if result.get("reference_unanswered"):
            found.append(REFERENCE_UNANSWERED)
    if found:
        raise ValueError("the routing table refuses before any change: %s" % "; ".join(found))
    if state == "absent":
        return retire(runner, table, root, owner, rules, result)
    return settle(runner, table, root, owner, rules, result, settings)
