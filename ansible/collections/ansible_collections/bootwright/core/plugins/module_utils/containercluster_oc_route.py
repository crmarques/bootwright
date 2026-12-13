"""The oc the agent image build finds: release reads routed to the mirrors only.

The installer runs every release read through `oc` with `--insecure=true` and,
with a mirror configuration, `--icsp-file`, which makes oc add the source
repository as the last alternate (addSourceAsLastAlternate in oc's
pkg/cli/image/strategy/explicit.go). This client drops both. It reads the
frozen install configuration's imageDigestSources: a reference whose repository
is a source, or lies under one, is read from each listed mirror in order, and
from its source last only when no matching entry says NeverContactSource. It
knows the call shapes the qualified installers make (DetermineReleaseImageArch
in pkg/asset/agent/common.go, and extractFileFromImage and getImageFromRelease
in pkg/asset/agent/image/releaseextract.go for 4.20 and 4.21,
pkg/asset/rhcos/releaseextract.go for 4.22 and later), and refuses any other
shape that names a mapped source, so no unknown call reaches one. Every call
ends with --insecure=false, since the last value of a flag wins.

The built script carries this source, standard library only, and the client
and the routes it was built with.
"""

from __future__ import annotations

import os
import subprocess
import sys

NEVER = "NeverContactSource"
SHAPES = {
    ("adm", "release", "info"): frozenset(("--image-for", "--filter-by-os", "-o", "--output", "--registry-config")),
    ("image", "extract"): frozenset(("--path", "--filter-by-os", "--registry-config")),
}
BARE = frozenset(("--confirm",))


class Refusal(ValueError):
    """A call this client does not run; its text names the call's first words and the source."""


def routes(sources):
    """The frozen imageDigestSources as (source, mirrors, never) rows."""
    result = []
    for entry in sources or ():
        source = entry.get("source") if isinstance(entry, dict) else None
        mirrors = entry.get("mirrors") or [] if isinstance(entry, dict) else []
        if not isinstance(source, str) or not source or not all(isinstance(mirror, str) and mirror for mirror in mirrors):
            raise Refusal("an image digest source is malformed")
        result.append((normal(source.rstrip("/")), [mirror.rstrip("/") for mirror in mirrors], entry.get("sourcePolicy") == NEVER))
    return result


def normal(reference):
    """A reference with its registry host in lower case and no default :443, as a registry resolves it."""
    host, separator, rest = reference.partition("/")
    host = host.lower()
    if host.endswith(":443"):
        host = host[:-len(":443")]
    return host + separator + rest


def split(reference):
    """A reference's repository and the tag or digest that follows it."""
    at = reference.find("@")
    name, suffix = (reference[:at], reference[at:]) if at >= 0 else (reference, "")
    colon = name.rfind(":")
    if colon > name.rfind("/"):
        name, suffix = name[:colon], name[colon:] + suffix
    return name, suffix


def matching(text, table):
    """The rows whose source is the repository text names, or a namespace of it, most specific first."""
    repository, unused = split(normal(text))
    rows = [row for row in table if repository == row[0] or repository.startswith(row[0] + "/")]
    return sorted(rows, key=lambda row: len(row[0]), reverse=True)


def names_mapped(argument, table):
    """Whether an argument, or a value it carries, names a mapped source anywhere."""
    text = argument.lower().replace(":443/", "/")
    return any(row[0].lower() in text for row in table)


def alternatives(reference, table):
    """The references to read in order: every mirror, then the source unless a row forbids it."""
    rows = matching(reference, table)
    if not rows:
        return [reference]
    repository, suffix = split(normal(reference))
    result = []
    for source, mirrors, unused in rows:
        for mirror in mirrors:
            candidate = mirror + repository[len(source):] + suffix
            if candidate not in result:
                result.append(candidate)
    if not any(never for unused, unused_mirrors, never in rows):
        result.append(reference)
    if not result:
        raise Refusal("a NeverContactSource image digest source lists no mirror")
    return result


def secured(arguments):
    """Drop every spelling of --insecure and the ICSP file, so no source is an alternate."""
    result, skip = [], False
    for argument in arguments:
        if skip:
            skip = False
        elif argument == "--icsp-file":
            skip = True
        elif argument == "--insecure" or argument.startswith("--insecure=") or argument.startswith("--icsp-file="):
            continue
        else:
            result.append(argument)
    return result


def shape(arguments):
    """The known shape's words and the index of its one image reference, or None."""
    for words, flags in SHAPES.items():
        if tuple(arguments[:len(words)]) != words:
            continue
        positions = []
        for index in range(len(words), len(arguments)):
            argument = arguments[index]
            if not argument.startswith("-"):
                positions.append(index)
            elif argument not in BARE and ("=" not in argument or argument.split("=", 1)[0] not in flags):
                return None
        return (words, positions[0]) if len(positions) == 1 else None
    return None


def attempts(arguments, table):
    """Every argument vector to try in order, the client path excluded."""
    arguments = secured(arguments)
    known = shape(arguments)
    if known is None and arguments[:2] == ["adm", "release"] and any(never for unused, unused_mirrors, never in table):
        raise Refusal("oc adm release is called in a shape this build does not route while a source must never be contacted")
    if not any(names_mapped(argument, table) for argument in arguments):
        return [arguments + ["--insecure=false"]]
    if known is None:
        words = []
        for argument in arguments[:3]:
            if not argument.isascii() or not argument.replace("-", "").isalpha() or argument.startswith("-"):
                break
            words.append(argument)
        raise Refusal(" ".join(["oc"] + words) + " names a mapped source in a call this build does not route")
    words, index = known
    reference = arguments[index]
    if any(names_mapped(argument, table) for position, argument in enumerate(arguments) if position != index):
        raise Refusal("oc " + " ".join(words) + " names a mapped source outside its image reference")
    return [arguments[:index] + [candidate] + arguments[index + 1:] + ["--insecure=false"] for candidate in alternatives(reference, table)]


def main(client, sources, arguments):
    try:
        planned = attempts(list(arguments), routes(sources))
    except Refusal as refusal:
        sys.stderr.write("bootwright: " + str(refusal) + "\n")
        return 2
    if len(planned) == 1:
        os.execv(client, [client] + planned[0])  # pylint: disable=ansible-bad-function
    code, errors = 1, b""
    for argv in planned:
        # pylint: disable-next=ansible-bad-function
        finished = subprocess.run([client] + argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=False)
        if finished.returncode == 0:
            sys.stdout.buffer.write(finished.stdout)
            sys.stderr.buffer.write(finished.stderr)
            return 0
        code, errors = finished.returncode, errors + finished.stderr
    sys.stderr.buffer.write(errors)
    return code
