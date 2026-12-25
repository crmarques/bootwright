"""What the input says about the hardware controller (BMC) of a machine. A host wins over its provider."""


def host_of(call):
    return call.objects["BareMetalHost/" + call.spec["hardware"]["hostRef"]]["spec"]


def provider_of(call):
    return call.objects["MachineProvider/" + host_of(call)["providerRef"]]["spec"]


def access(call):
    """The names of the login and of the authority, or `None`, and how the BMC is verified (PROVIDERS-10)."""
    bmc = host_of(call)["bmc"]
    default = provider_of(call).get("defaults", {}).get("bmc", {})
    login = bmc.get("credentialsRef") or default["credentialsRef"]
    verification = bmc.get("tls", {}).get("verification", "verified")
    trust = bmc.get("tls", {}).get("trustBundleRef")
    if verification == "verified":
        trust = trust or default.get("tls", {}).get("trustBundleRef")
    return login, trust, verification


def media_verification(call):
    """Whether the BMC checks the certificate of the media server: `verified` or `unverified` (REDFISH-28)."""
    for spec in (host_of(call), provider_of(call)):
        found = spec.get("config", {}).get("virtualMedia", {}).get("verification")
        if found:
            return found
    return "verified"
