"""Classify a recorded media member against this installation's publication URLs."""

from __future__ import annotations

import re
from dataclasses import dataclass
from urllib.parse import urlsplit

from ansible_collections.bootwright.core.plugins.module_utils.redfish_discovery import (
    DEFAULT_PORTS, image_matches, inserted_image, media_present,
)

MAX_EXPECTED_URLS = 16
AUTHORITY = re.compile(r"(?:[a-z0-9._-]+|\[[0-9a-f:.]+\])(?::[0-9]+)?", re.ASCII | re.IGNORECASE)


@dataclass(frozen=True)
class Decision:
    media: str
    eject: bool = False
    settle_trust: bool = False
    foreign_host: str = ""


def decide(member, expected):
    """Return what recovery may do from this observation, without contacting the BMC."""
    if not isinstance(expected, list) or not 1 <= len(expected) <= MAX_EXPECTED_URLS:
        raise ValueError("expected between one and sixteen installer publication URLs")
    publications = [(image, _url(image)) for image in expected]
    if not all(_publication(url) for _image, url in publications):
        raise ValueError("expected HTTP or HTTPS publication URLs with an authority and path without credentials")

    present = media_present(member)
    if present is None:
        return Decision("unknown")
    if not present:
        return Decision("none", settle_trust=True)

    image = inserted_image(member)
    parsed = _url(image)
    if _publication(parsed) and any(
        _port(parsed) == _port(url) and image_matches(image, publication)
        for publication, url in publications
    ):
        return Decision("own", eject=True, settle_trust=True)
    return Decision("foreign", foreign_host=_origin(parsed))


def _url(image):
    if not isinstance(image, str) or any(not char.isprintable() or char.isspace() for char in image):
        return None
    try:
        url = urlsplit(image)
        port = url.port
    except ValueError:
        return None
    authority = url.netloc.rsplit("@", 1)[-1]
    if url.scheme and AUTHORITY.fullmatch(authority) and port != 0:
        return url
    return None


def _publication(url):
    return (
        url is not None and url.scheme in ("http", "https") and url.path.startswith("/")
        and url.username is None and not url.fragment
    )


def _port(url):
    # An omitted port cannot prove a nonstandard authority during removal.
    return url.port if url.port is not None else DEFAULT_PORTS.get(url.scheme)


def _origin(url):
    if url is None:
        return ""
    host = url.hostname
    if ":" in host:
        host = "[" + host + "]"
    port = "" if url.port is None else f":{url.port}"
    return f"{url.scheme}://{host}{port}"
