"""What the input says about one Machine and its `MachineOS`. `apply` and the runbook read it with the same functions."""

import ipaddress

from bootwright import network
from bootwright.call import Failure


def name_of(call):
    return call.object["metadata"]["name"]


def os_name(call):
    return name_of(call) if call.object["kind"] == "MachineOS" else call.spec["os"]["install"]["osRef"]


def machine_os(call):
    """Its `spec`. The core fills in no default below `localization` when the input leaves that out."""
    spec = network.spec(call, "MachineOS", os_name(call))
    usual = {"language": "en_US.UTF-8", "keyboard": "us", "timezone": "UTC"}
    return {**spec, "localization": {**usual, **spec.get("localization", {})}}


def settings(spec):
    """What `system.settings` finds after `create`, also for each field that the input leaves out."""
    place, firewall = spec["localization"], spec.get("security", {}).get("firewall", {}).get("enabled")
    if firewall is None:  # the installer turns it on, and its packages always bring it
        firewall = not {"firewalld", "firewalld.service"} & set(spec.get("services", {}).get("disabled", []))
    return {
        "version": spec["version"], "language": place["language"], "formats": place.get("formats") or place["language"],
        "keyboard": place["keyboard"], "timezone": place["timezone"], "fips": enabled(spec, "fips"), "firewall": firewall,
        "satellite": spec["config"]["subscription"]["satellite"]["hostname"]}


def is_given(spec, path):
    for name in path.split("."):
        if name not in spec:
            return False
        spec = spec[name]
    return True


def nics(call):
    """With the MAC addresses that the provider read or gave, now or for the record."""
    given = call.inputs.get("macAddresses") or call.record.get("macAddresses") or []
    return network.nics(call, name_of(call), given)


def physical(call):
    return bool(call.spec["hardware"].get("hostRef"))


def root_bytes(call):
    """The size of the one disk of a virtual machine."""
    hardware = call.spec["hardware"]
    profiles = network.spec(call, "MachineProvider", hardware["providerRef"])["machineProfiles"]
    return next(one["diskGiB"] for one in profiles if one["name"] == hardware["profileRef"]) << 30


def key_pair(call):
    return call.spec["os"]["install"]["keyPairRef"]


def login_key_type(call):
    """From the key itself, or from what Bootwright will make."""
    if "ssh-publickey" in call.secrets.get(key_pair(call), {}):
        return call.secret(key_pair(call), "ssh-publickey").split()[0]
    generate = call.objects.get("Secret/" + key_pair(call), {"spec": {}})["spec"].get("generate")
    return "" if generate is None else generate.get("keyType", "ed25519")


def enabled(spec, name):
    return bool(spec.get("security", {}).get(name, {}).get("enabled"))


def encryption(spec):
    return spec.get("security", {}).get("diskEncryption")


def time_servers(call, spec):
    return [network.spec(call, "NTPServer", one["serverRef"])["address"] for one in spec.get("ntp") or []]


def server_address(call):
    use = machine_os(call)["artifactServer"]
    server = network.spec(call, "ArtifactServer", use["serverRef"])
    endpoint = next(one for one in server["endpoints"] if use.get("endpointRef", one["name"]) == one["name"])
    contacts = network.spec(call, "Machine", server["machineRef"])["network"]["contacts"]
    return next(one["address"] for one in contacts if one["name"] == endpoint["addressRef"])


def is_address(text):
    try:
        return bool(ipaddress.ip_address(text))
    except ValueError:
        return False


def proxy(call):
    """The proxy on the way to the Satellite, or nothing when the system reaches it directly (RHEL-29)."""
    spec = machine_os(call)
    if not spec.get("egressProfileRef"):
        return None
    profile = network.spec(call, "EgressProfile", spec["egressProfileRef"])
    host = spec["config"]["subscription"]["satellite"]["hostname"]
    direct = any(host == entry or entry.startswith(".") and host.endswith(entry) for entry in profile.get("noProxy", []))
    found = network.spec(call, "Proxy", profile["proxyRef"])
    return found if found.get("httpsProxy") and not direct else None


def proxy_url(call):
    return (proxy(call) or {}).get("httpsProxy", "")


def ssh_sources(call):
    """The addresses and ranges that may open SSH, or none for no limit. A Machine stands for all its addresses."""
    declared, found = machine_os(call).get("security", {}).get("ssh", {}), []
    for cidr in declared.get("allowedCIDRs", []):
        try:
            found.append(str(ipaddress.ip_network(cidr)))
        except ValueError:
            raise Failure("input.invalid", "`%s` in `allowedCIDRs` is no range." % cidr) from None
    for name in declared.get("allowedMachineRefs", []):
        place = network.spec(call, "Machine", name).get("network", {})
        ways = [one["address"] for one in place.get("addresses", []) + place.get("contacts", [])]
        if not any(map(is_address, ways)):
            raise Failure("input.invalid", "Machine/%s in `allowedMachineRefs` has no IP address." % name)
        found += filter(is_address, ways)
    return list(dict.fromkeys(found))


def texts(call, spec):
    """Every text of the input that becomes part of a line of the Kickstart."""
    for name in ("language", "formats", "keyboard", "timezone"):
        yield "spec.localization." + name, spec["localization"].get(name) or ""
    yield "spec.egressProfileRef", proxy_url(call)
    for path, found in (("spec.packages.install", spec.get("packages", {}).get("install", [])),
                        ("spec.services.enabled", spec.get("services", {}).get("enabled", [])),
                        ("spec.services.disabled", spec.get("services", {}).get("disabled", [])),
                        ("spec.ntp", time_servers(call, spec))):
        for number, text in enumerate(found):
            yield "%s[%d]" % (path, number), text


SHORTEST = {"recovery": 8}  # characters of a private file, else 1


def private_names(spec):
    """The Secret of each file that only the proved machine gets, by the name of the file (RHEL-60)."""
    subscription = spec["config"]["subscription"]
    names = {"organization": subscription["organizationRef"], "activation-key": subscription["activationKeyRef"]}
    if encryption(spec):
        names["recovery"] = encryption(spec)["recoveryPassphraseRef"]
    return names
