"""What must hold before the first member starts: names, free addresses, the release in its registry (CLUSTERS-5)."""

import ipaddress
import json
import os
import socket

from bootwright import network, run
from bootwright.call import Failure, write_private
from lib import documents, installer

# Seconds. When the controller still knows the address from a machine that is off now, Linux sends to that one for
# 8 seconds, and only then asks the network who has the address.
PING, CONNECT = 12, 2


def check(call, image):
    problems = names(call) + taken(call) or release(call, image)
    if problems:
        raise Failure("clusters.not-ready", " ".join(problems))


def names(call):
    """Asks the resolver of the system, as the installer and `oc` do (OPENSHIFT-22)."""
    held, problems = documents.endpoints(call), []
    for name, address in (("api", held["api"]), ("api-int", held["api"]),
                          ("console-openshift-console.apps", held["ingress"])):
        name = "%s.%s" % (name, documents.domain(call))
        try:
            found = {one[4][0] for one in socket.getaddrinfo(name, None, type=socket.SOCK_STREAM)}
        except socket.gaierror as error:
            problems.append("`%s` does not resolve on the controller: %s." % (name, error.strerror))
            continue
        if found != {str(ipaddress.ip_address(address))}:
            problems.append("`%s` must resolve only to %s, and gives %s."
                            % (name, address, ", ".join(sorted(found))))
    return problems


def taken(call):
    """All members are off now, also after a failed try. So who answers is another machine, or one that is not off."""
    held = {address: "`%s`" % name for name, address in documents.endpoints(call).items()}
    held.update({network.install_address(call, one.machine)["address"]: "Machine/" + one.machine
                 for one in documents.members(call)})
    ping = call.tool("ping")
    found = zip(held.items(), run.each(lambda address: answers(ping, address), held, limit=len(held)))
    return ["Something answers already on %s, the address of %s: %s." % (address, name, how)
            for (address, name), how in found if how]


def answers(ping, address):
    """What something at this address answers to, or an empty text. What the controller remembers of the address is no
    answer. A firewall can stop a ping, and a refused connection is an answer too."""
    if run.command([ping, "-c", "1", "-w", str(PING), address], check=False).code == 0:
        return "it answers a ping"
    for port in (6443, 443, 22):
        try:
            socket.create_connection((address, port), timeout=CONNECT).close()
            return "it takes connections to port %d" % port
        except ConnectionRefusedError:
            return "it refuses port %d" % port
        except OSError:
            pass
    return ""


def release(call, image):
    """Reads the release image with the login and the trust of the input. The installer reads it too, but never
    checks the certificate of the registry. With mirrors, one of them must have it: the nodes ask them first."""
    folder = os.path.join(call.private, "registry")
    os.makedirs(os.path.join(folder, "trust"))
    write_private(os.path.join(folder, "logins.json"), documents.pull_secret(call))
    write_private(os.path.join(folder, "trust", "ca.crt"), documents.trust(call))
    # This folder comes on top of the authorities of the system.
    environment = dict(installer.environment(call, documents.proxy(call)),
                       SSL_CERT_DIR=os.path.join(folder, "trust"))
    repository = image.partition("@")[0]
    places = [mirror + image[len(one["source"]):] for one in documents.image_sources(call)
              if documents.covers(one["source"], repository)
              for mirror in one["mirrors"]] or [image]
    problems = []
    for place in places:
        found = run.command([call.tool("oc"), "image", "info", place, "--filter-by-os=linux/amd64", "-o", "json",
                             "--registry-config", os.path.join(folder, "logins.json")],
                            timeout=120, check=False, env=environment)
        if found.code == 0 and json.loads(found.out).get("digest"):
            return []
        problems.append("`%s` cannot be read: %s."
                        % (place, (found.err.strip().splitlines() or ["no message"])[-1]))
    return problems
