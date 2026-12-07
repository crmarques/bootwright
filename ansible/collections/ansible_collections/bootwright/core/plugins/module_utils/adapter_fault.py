"""Closed transport diagnoses shared by the network adapters."""

from __future__ import annotations

import errno
import http.client
import socket
import ssl
import urllib.error

DETAIL_PREFIX = "fault:"
FAULTS = frozenset(("dns", "unreachable", "timeout", "certificate", "credential", "proxy"))
HTTP_FAULTS = {401: "credential", 403: "credential", 407: "proxy"}
NETWORK_ERRNOS = frozenset((errno.ENETDOWN, errno.ENETUNREACH, errno.EHOSTUNREACH, errno.ECONNREFUSED))
# Recognize the network libraries' exception classes without requiring those
# libraries on hosts that use only the standard-library adapters.
LIBRARY_FAULTS = {
    ("urllib3.exceptions", "NameResolutionError"): "dns",
    ("urllib3.exceptions", "NewConnectionError"): "unreachable",
    ("urllib3.exceptions", "ProtocolError"): "unreachable",
    ("urllib3.exceptions", "ConnectTimeoutError"): "timeout",
    ("urllib3.exceptions", "ReadTimeoutError"): "timeout",
    ("urllib3.exceptions", "ProxyError"): "proxy",
    ("requests.exceptions", "ProxyError"): "proxy",
    ("requests.exceptions", "Timeout"): "timeout",
}


def from_status(status):
    """The fault proved by an HTTP status at the adapter's refusal site."""
    return HTTP_FAULTS.get(status) if isinstance(status, int) and not isinstance(status, bool) else None


def classify(error):
    """Classify typed failures and known wrappers without any exception text."""
    pending, seen = [error], set()
    for _depth in range(16):
        if not pending:
            break
        current = pending.pop(0)
        if not isinstance(current, BaseException) or id(current) in seen:
            continue
        seen.add(id(current))
        if isinstance(current, urllib.error.HTTPError):
            return from_status(current.code)
        if isinstance(current, socket.gaierror):
            return "dns"
        if isinstance(current, ssl.SSLCertVerificationError):
            return "certificate"
        if isinstance(current, (TimeoutError, socket.timeout)) or isinstance(current, OSError) and current.errno == errno.ETIMEDOUT:
            return "timeout"
        if isinstance(current, (ConnectionError, http.client.IncompleteRead, ssl.SSLEOFError)):
            return "unreachable"
        if isinstance(current, OSError) and current.errno in NETWORK_ERRNOS:
            return "unreachable"
        for kind in type(current).__mro__:
            fault = LIBRARY_FAULTS.get((kind.__module__, kind.__name__))
            if fault:
                return fault
        if isinstance(current, urllib.error.URLError):
            pending.append(current.reason)
        for kind in type(current).__mro__:
            if kind.__module__ == "urllib3.exceptions" and kind.__name__ in ("MaxRetryError", "SSLError"):
                pending.append(getattr(current, "reason", None))
                pending.extend(value for value in current.args[:2] if isinstance(value, BaseException))
                break
        pending.append(current.__cause__)
    return None


def detail(fault):
    """Encode a classified fault for the existing refused record detail."""
    return DETAIL_PREFIX + fault if isinstance(fault, str) and fault in FAULTS else None


def valid_detail(token):
    return token.startswith(DETAIL_PREFIX) and token[len(DETAIL_PREFIX):] in FAULTS
