"""The content a container unit runs from, named by one digest its container carries.

A daemon keeps what it read at its start, so a running unit runs the files on
the host only when it started from them. The unit carries, as a container
label, one SHA-256 over its own definition and every file it runs from; a
running container whose label equals the digest of the files now on the host
runs them. Content identity, not the order of a start time and file times,
decides, so a host clock stepped back restarts nothing.

The label is part of the unit it names, so the unit is hashed with its label
line removed, each line without trailing space and without trailing blank
lines: the definition the role renders to compute the label and the one it
publishes then hash the same.
"""

from __future__ import annotations

import hashlib

LABEL = "run-content-sha256"
LINE = "Label=" + LABEL + "="


def unit_without_label(text):
    """The unit definition as its digest reads it: without the label line, trailing space or trailing blank lines."""
    lines = [line.rstrip() for line in text.splitlines() if not line.startswith(LINE)]
    while lines and not lines[-1]:
        lines.pop()
    return "\n".join(lines)


def content_digest(unit_text, files):
    """One SHA-256 over the unit definition and each file it runs from, by path and content digest.

    `files` maps each absolute path besides the unit to the SHA-256 of its
    bytes, in lowercase hexadecimal.
    """
    lines = ["unit " + hashlib.sha256(unit_without_label(unit_text).encode("utf-8")).hexdigest()]
    for path, digest in sorted(files.items()):
        if not isinstance(path, str) or not path.startswith("/") or "\n" in path:
            raise ValueError("path")
        if not isinstance(digest, str) or len(digest) != 64 or digest.strip("0123456789abcdef"):
            raise ValueError("digest")
        lines.append("file %s %s" % (path, digest))
    return hashlib.sha256(("\n".join(lines) + "\n").encode("utf-8")).hexdigest()
