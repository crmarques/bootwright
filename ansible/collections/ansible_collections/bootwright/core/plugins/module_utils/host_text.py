"""Bounded host text, the mirror of adapterprotocol.HostText.

Text a host or a native tool wrote is kept inside its bound and otherwise
withheld as `<withheld: N bytes>`, so published evidence never carries it.
"""

from __future__ import annotations

import re

DEFAULT_BOUND = 160
VALUE_BOUND = 200
WITHHELD = re.compile(r"<withheld: ([1-9][0-9]{0,8}) bytes>\Z")


def kept(value, bound=DEFAULT_BOUND):
    """Whether text stays inside its bound: printable ASCII of at most bound bytes."""
    return isinstance(value, str) and len(value) <= bound and all(" " <= char <= "~" for char in value)


def host_text(value, bound=DEFAULT_BOUND):
    """The text itself when it is inside its bound, else its withheld length; anything but text holds none."""
    if value is None:
        return ""
    if not isinstance(value, str):
        raise ValueError("host text")
    if WITHHELD.match(value) or kept(value, bound):
        return value
    return "<withheld: %d bytes>" % max(len(value.encode("utf-8", "surrogatepass")), 1)
