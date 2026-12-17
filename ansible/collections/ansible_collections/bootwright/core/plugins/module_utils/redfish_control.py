"""Bounded Redfish power, boot and virtual-media operations.

A power request is not evidence: every operation polls the resource to the
state it asked for within a bounded window and reports unknown when it does not
arrive. The client speaks to exactly the endpoint the frozen request names,
follows no redirect, and reaches it directly: a management controller is
addressed by the frozen request, so an ambient proxy variable must never
redirect the call and must never turn its own refusal into what looks like the
controller's.

Every reference the controller returns is held to that one endpoint before a
request or its credential is built. A resource that cannot be read is a
failure rather than an empty answer, and the one failure, ControllerError, is a
line naming what was being done, where and the status, never a body or the
credential. Its one subclass, UnverifiedCertificate, is a controller whose
certificate the declared trust refuses, which is never read as no answer.

The controller's own transport is verified against the declared public trust bundle
alone when one is given, against the system trust store otherwise, and not at
all only when verification is declared off. The leg on which the controller
fetches media from the artifact server is set on the discovered device around
an insert and an eject, exactly as the frozen trust says and with no fallback.
An insert carrying private material under established trust first reads, and
writes nothing while reading, whether the controller verifies that server: the
manager's HttpsTransferCertVerification decides when published; otherwise the
device's VerifyCertificate must read true, or the insert refuses.
"""

from __future__ import annotations

import base64
import hashlib
import http.client
import json
import posixpath
import re
import ssl
import time
import urllib.error
import urllib.request
from urllib.parse import unquote, urlsplit

from ansible_collections.bootwright.core.plugins.module_utils import adapter_fault
from ansible_collections.bootwright.core.plugins.module_utils import machine_identity, redfish_discovery, redfish_remote_ca, transport_faults, tls_trust
from ansible_collections.bootwright.core.plugins.module_utils import redfish_media_verification

MAX_BODY = 1 << 20
REQUEST_TIMEOUT = 30
# Inserting media makes the controller fetch the whole image, which is a
# transfer rather than a property read, so it is bounded far more generously.
MEDIA_TIMEOUT = 300
INSERT_ATTEMPTS = 3
INSERT_RETRY_DELAY = 10
# A fetch the controller reports failed is often its route or fetch worker busy
# for a short while, which several concurrent inserts make likelier, so it is
# attempted again after each of these pauses in turn instead of the flat
# INSERT_RETRY_DELAY. The attempts past INSERT_ATTEMPTS begin only while the
# whole insert still fits INSERT_WINDOW: the three attempts at their worst, each
# attach timeout, task poll and device read-back, and the two pauses between
# them, which is the figure the bounds around an insert are derived from.
INSERT_FETCH_DELAYS = (15, 30, 60, 120)
# A boot selection or a reset lost in transport is sent at most this many times
# in all, again only from its read-back poll, after a read that answered shows
# the state not reached: a request urllib could not hand to the controller,
# because it never arrived, and a boot-selection PATCH whatever the loss,
# because it sets the same values again. A reset that may have arrived is never
# sent twice; its poll decides.
WRITE_ATTEMPTS = 3
# A boot selection answered 409, 429 or 503, which a controller busy right after
# a media attach does, or 412 again after its retry with `*`, is sent again
# after each of these pauses, so at most WRITE_ATTEMPTS rounds in all; the
# reset and power requests are never sent again on such an answer, since
# sending them twice is not the same as sending them once.
BOOT_BUSY_DELAYS = (5, 10)
BOOT_BUSY_STATUSES = (409, 429, 503)
# A read nothing answered because the connection was lost, or that the controller
# answered as busy or failing, is made again after each of these pauses, so at
# most twice more. A 429's own numeric Retry-After sets the pause instead, cut
# to RETRY_AFTER_LIMIT. A read and its repeats end within one REQUEST_TIMEOUT of
# its first request, the one request the bounds derived from these figures
# count per read: a repeat is made only when its pause fits what that window has
# left, and is given the rest as its timeout.
READ_RETRY_DELAYS = (2, 4)
RETRY_AFTER_LIMIT = 10
BUSY_STATUSES = (429, 500, 502, 503, 504)
TASK_POLLS = 60
TASK_POLL_DELAY = 2
MEDIA_PROBES = 24
MEDIA_PROBE_DELAY = 5
_ATTACH_BOUND = MEDIA_TIMEOUT + TASK_POLLS * TASK_POLL_DELAY + MEDIA_PROBES * MEDIA_PROBE_DELAY
INSERT_ATTEMPT_BOUND = _ATTACH_BOUND + MEDIA_PROBES * MEDIA_PROBE_DELAY
INSERT_WINDOW = INSERT_ATTEMPTS * _ATTACH_BOUND + (INSERT_ATTEMPTS - 1) * (MEDIA_PROBES * MEDIA_PROBE_DELAY + INSERT_RETRY_DELAY)
POLL_DELAY = 2
POLL_ATTEMPTS = 60
# A boot selection is read back like any other effect. The bound is borrowed
# from the reference's power-state poll; no firmware has been observed taking
# this long to report a selection.
BOOT_POLLS = 12
BOOT_POLL_DELAY = 5
# Declared firmware settings applied by one power cycle into setup are read
# until they report the declared values. No firmware has been observed applying
# pending settings; the bound allows ten minutes for a POST that applies them.
FIRMWARE_POLLS = 60
FIRMWARE_POLL_DELAY = 10
# The wall-clock share of the firmware bound each poll of the firmware step may
# take: its pauses and the requests of its last round at the request timeout.
# Each read's socket timeout is cut to the share left, so a controller that
# stalls its reads spends the share sooner; one that trickles an answer can
# still outlast it, which the run deadline then ends. The power-on and the
# power-off poll take the same share.
BOOT_BUDGET = BOOT_POLLS * BOOT_POLL_DELAY + REQUEST_TIMEOUT
TASK_BUDGET = TASK_POLLS * TASK_POLL_DELAY + REQUEST_TIMEOUT
POWER_ON_BUDGET = POLL_ATTEMPTS * POLL_DELAY + REQUEST_TIMEOUT
FIRMWARE_POLL_BUDGET = FIRMWARE_POLLS * FIRMWARE_POLL_DELAY + 2 * REQUEST_TIMEOUT
# The firmware step's requests outside its polls: before the power-on, five
# reads of the system, its two resources and their settings, the reset metadata
# for each reset, two boot-selection PATCHes, a read, a PATCH, a retry of both
# after 412 and a read-back for each of the three writes, and a system read and
# the reset metadata again before the power-on; after it, the power-on, the
# ForceOff and the four resource reads of the final proof. The step does not
# power on once its share before the power-on is spent: those requests at the
# request timeout, the boot-selection poll and the three task polls.
FIRMWARE_WRITE_REQUESTS = 27
FIRMWARE_CYCLE_REQUESTS = 6
FIRMWARE_WRITES_BUDGET = FIRMWARE_WRITE_REQUESTS * REQUEST_TIMEOUT + BOOT_BUDGET + 3 * TASK_BUDGET
# Restarting the management controller is proved by watching its Manager: it
# must stay unreachable, RESTART_DOWN_PROBES probes in a row spanning at least
# RESTART_DOWN_SPAN seconds, a loss that began within RESTART_DOWN_WINDOW seconds,
# and then answer again, and the system with it, within RESTART_UP_WINDOW. One
# lapse is not a restart. Each probe is given at most RESTART_PROBE_TIMEOUT
# seconds, cut to what its window has left, and probes are RESTART_PROBE_DELAY
# apart, so the windows are the whole of the polls. The requests outside them,
# each at REQUEST_TIMEOUT, are the system read and its read again before the
# reset, the media discovery that read may need (MAX_MEDIA_CANDIDATES and three
# reads of the views and managers that lead to them), the service's systems
# when the Manager does not list its own (two), the manager read, the reset's
# metadata, the reset, the system read after the return and the three proofs of
# the machine's identity the caller may make: before, immediately before the
# reset, and after the controller returns.
RESTART_DOWN_WINDOW = 120
RESTART_DOWN_PROBES = 3
RESTART_DOWN_SPAN = 10
RESTART_UP_WINDOW = 600
RESTART_PROBE_TIMEOUT = 5
RESTART_PROBE_DELAY = 2
RESTART_REQUESTS = 22
POWER_STATES = ("On", "Off")
LINE_LIMIT = 200
PATH_LIMIT = 128
HOST_LIMIT = 64
# 401 and 403 mean the account lacks the privilege, which no retry and no
# other request changes, so they end an operation at once.
PRIVILEGE = (401, 403)
# The virtual-media trusts a frozen request names for the BMC-to-artifact-server
# leg. established asks nothing of the device.
TRUST_ESTABLISHED = "established"
TRUST_IMPORT = "importCertificate"
TRUST_DISABLED = "disableVerification"
# A device's certificate collection is read in full before anything is added to
# or removed from it, so one listing more members than this fails closed rather
# than being read in part.
CERTIFICATE_MEMBERS = 8
# The answers of a controller whose VerifyCertificate cannot be written: 501 on
# iBMC, 400 or 405 elsewhere (.agents/knowledge/redfish-physical-bmc.md).
PEM_BEGIN = "-----BEGIN CERTIFICATE-----"
PEM_END = "-----END CERTIFICATE-----"
# What importing leaves an operator when a controller cannot take it: no other
# trust is ever substituted.
STALE = ("remove the stale certificate from the controller's virtual-media certificate collection,"
         " or set removeCertificateAfterBoot")
# What an operator checks when the controller reports that it could not fetch
# an image or never presents it: the fetch is the controller's own, so its
# causes are on the BMC side of the leg.
FETCH_CAUSES = ("the controller fetches the image itself: check its route and DNS to the image host from the BMC"
                " network, that it trusts the artifact server's certificate, and the TLS it negotiates; the"
                " artifact server unit's journal records each completed request")
NO_VERIFIED_FETCH = ("private delivery needs a controller that verifies the artifact server: import that server's CA"
                     " into the controller and turn its verification on, then apply again")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    """A management controller answers directly or not at all."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise urllib.error.HTTPError(req.full_url, code, "redirect refused", headers, fp)


def _trust_context(verify, ca_data, verification=""):
    """A declared bundle is the sole anchor; exceptions are endpoint scoped."""
    if verification not in ("", "full", "certificate", "none"):
        raise ControllerError("unsupported BMC TLS verification")
    if verification and verify != (verification != "none"):
        raise ControllerError("BMC TLS verification settings disagree")
    if ca_data and not verify:
        raise ControllerError("a BMC trust bundle requires verification, and verification is off")
    if not verify:
        context = ssl.create_default_context()
        context.check_hostname = False
        context.verify_mode = ssl.CERT_NONE
        return context
    if verification == "certificate" and not ca_data:
        raise ControllerError("certificate verification requires a server certificate trust bundle")
    if not ca_data:
        return None
    try:
        return tls_trust.context(ca_data, verification or "full")[0]
    except (OSError, ValueError, TypeError) as refused:
        raise ControllerError("the controller trust bundle cannot be loaded for the selected TLS verification") from refused


def _opener(verify=True, ca_data="", verification=""):
    """An opener that reaches exactly one endpoint with exactly one trust.

    The empty proxy handler is load-bearing rather than tidiness: urllib reads
    the ambient proxy environment by default and its bypass list does not treat
    a CIDR entry as covering a concrete controller address, so a proxy's own
    refusal arrives looking like the controller's. Passing it here removes
    urllib's own environment-reading handler from the chain.
    """
    handlers = [NoRedirect(), urllib.request.ProxyHandler({})]
    context = _trust_context(verify, ca_data, verification)
    if context is not None:
        if verification == "certificate":
            _context, certificate = tls_trust.context(ca_data, verification)
            handlers.append(tls_trust.CertificateHandler(context, certificate))
        else:
            handlers.append(urllib.request.HTTPSHandler(context=context))
    return urllib.request.build_opener(*handlers)


class ControllerError(Exception):
    """The one way this client fails: a line an operator can act on.

    It names what was being done, the resource path, the HTTP status (0 when
    nothing answered) and the controller's own message identifier. It is built
    only from those and cut to one printable line, so it never carries user
    information, the credential or a response body. A remedy, always one of
    this module's fixed texts and never the controller's, follows the line.
    The cause is static procedure metadata; consumers allowlist it instead of
    parsing or publishing firmware text. `line` is the bounded line alone, with
    no remedy, which a consumer may publish. `transient` says the controller did
    not answer, or answered busy, so a later read may succeed; such a failure is
    never remembered as the answer.
    """

    def __init__(self, line, remedy="", *, cause="request", transient=False, fault=None):
        self.line = _printable(line, LINE_LIMIT, " ")
        super().__init__(self.line + ("; " + remedy if remedy else ""))
        self.cause = cause
        self.transient = transient
        self.fault = fault


class UnverifiedCertificate(ControllerError):
    """The controller answered with a certificate its declared trust refuses.

    That is an answer, not silence: no retry changes it, so it ends any poll at
    once and is never read as a controller that did not answer or as an empty
    reading.
    """


# Bound native discovery independently of each response body size.
MAX_MEDIA_MANAGERS = 4
MAX_MEDIA_CANDIDATES = 8
MAX_HARDWARE_INTERFACES = 64


def require_media(client, digest):
    """Refuse an occupied slot unless the exact inserted address is known."""
    present, image = client.media_state()
    if present and (not image or hashlib.sha256(image.encode()).hexdigest() != digest):
        raise ControllerError("the inserted media does not match the reviewed address")
    client.eject_digest = digest


class Client:
    """One controller, driven by what it advertises rather than by its vendor.

    Every mutating call confirms its outcome by reading the resource back: a
    status code says a request was accepted, and only the resource says what is
    true. The discovery this uses lives in `redfish_discovery`, which names no
    vendor and decides from the controller's own metadata.

    The system is read once and kept until the client writes, and the media
    device is discovered once, so an operation makes one system read before its
    first write. `last_power` and `last_image` are what the controller last
    reported, which is what an operation reports back.
    """

    def __init__(self, endpoint, user, password, verify=True, ca_data="", verification=""):
        self.endpoint = endpoint.rstrip("/")
        self.user, self.password, self.verify, self.ca_data = user, password, verify, ca_data or ""
        if verification == "certificate" and urlsplit(self.endpoint).scheme != "https":
            raise ControllerError("certificate verification requires an HTTPS controller endpoint")
        self.verification = verification
        _trust_context(self.verify, self.ca_data, verification)
        self.home = _authority(self.endpoint)
        self.root = redfish_discovery.service_root(self.endpoint) if self.home else ""
        self.sleep, self.clock = time.sleep, time.monotonic
        self.last_power, self.last_image = "", ""
        self.last_trust_slot = None
        self.lost = self.unsent = False
        self.fault = self.inventory_fault = None
        self.unanswered = False
        self._system = self._media = self._member = None
        self._managers = []
        self._manager_attempts = 0
        self.write_proof = None
        self._proof_deadline = None

    def require_system_reference(self, url):
        path = posixpath.normpath(unquote(urlsplit(url).path))
        system = posixpath.normpath(unquote(urlsplit(self.endpoint).path))
        if path.lower().startswith("/redfish/v1/systems/") and path != system and not path.startswith(system + "/"):
            raise ControllerError("the controller referred the operation to another ComputerSystem")

    def fetch(self, reference="", method="GET", payload=None, headers=None, timeout=REQUEST_TIMEOUT, doing=""):
        """One bounded call, returning status, body and headers.

        This is the only place a request is built, and a reference is requested
        only when it names this controller's endpoint, so the credential never
        leaves it. The status is 0 when nothing answered, the body is one JSON
        object or None, and header names are lower-cased. A caller decides what
        a status means, because the same code is fatal in one place and
        expected in another: a controller that answers 404 for an ejected
        device has told us it is ejected. A write drops what was kept, because
        the controller has changed. A certificate the declared trust refuses is
        the one transport failure that is an answer, so it raises
        UnverifiedCertificate rather than reading as status 0. After status 0,
        `lost` says the connection was lost in transport, and `unsent` that it
        was lost before urllib handed the request over, which urllib reports
        wrapped in URLError, so the controller never received it.
        """
        doing = doing or ("reading" if method == "GET" else "writing")
        self.lost = self.unsent = False
        self.fault = None
        url = self._own(reference or self.endpoint, doing)
        if method != "GET":
            if self.write_proof is not None:
                self.require_system_reference(url)
                self.prove_write(*self.write_proof, complete=doing == "attaching")
            if doing == "ejecting" and hasattr(self, "eject_digest"):
                self._member = None
                require_media(self, self.eject_digest)
                if not self.last_image:
                    raise ControllerError("the reviewed media was removed before ejection")
            guard = getattr(self, "_installer_media_guard", None)
            if guard is not None:
                guard()
            self._system = self._member = None
        elif self._proof_deadline is not None:
            timeout = min(timeout, self._proof_deadline - self.clock())
            if timeout <= 0:
                raise ControllerError("the physical target proof exceeded its request budget")
        try:
            with (_opener(self.verify, self.ca_data, self.verification) if self.verification else _opener(self.verify, self.ca_data)).open(
                    self._request(url, method, payload, headers), timeout=timeout) as answer:
                return answer.status, _body(answer.read(MAX_BODY + 1), method), _lowered(answer.headers)
        except urllib.error.HTTPError as refused:
            return refused.code, _body(_drain(refused), method), _lowered(refused.headers)
        except (urllib.error.URLError, OSError, ValueError, http.client.HTTPException) as failed:
            self.fault = adapter_fault.classify(failed)
            if _unverified(failed):
                raise UnverifiedCertificate("%s %s: the controller's certificate did not verify against %s" % (
                    doing, _shown(url), "its declared trust bundle" if self.ca_data else "the system trust store"
                ), fault="certificate") from None
            self.lost = transport_faults.lost(failed)
            # urllib wraps any OSError from h.request in URLError, a send cut off part way included. That
            # still counts as unsent because http.client joins the headers and a bytes body into one send(),
            # and a Redfish POST or PATCH is small enough that the controller cannot receive it complete.
            self.unsent = self.lost and isinstance(failed, urllib.error.URLError)
            return 0, None, {}

    def resender(self, send, repeatable):
        """What a read-back poll calls after a read that answered without the
        state, for a write the last fetch lost: `send` again with that poll's
        request timeout while the write was lost before it reached the
        controller, or `repeatable` says sending it again sets nothing new, at
        most WRITE_ATTEMPTS sends in all. An answer, or a loss that may have
        reached the controller of a write that is not repeatable, ends the
        resends, and the poll alone decides."""
        state = {"sends": 1, "again": self.unsent or repeatable and self.lost}

        def again(timeout):
            if not state["again"] or state["sends"] >= WRITE_ATTEMPTS or timeout <= 0:
                return
            state["sends"] += 1
            status = send(timeout)[0]
            state["again"] = status == 0 and (self.unsent or repeatable and self.lost)
        return again

    def _request(self, url, method, payload, headers):
        data = None if payload is None else json.dumps(payload).encode("utf-8")
        call = urllib.request.Request(url, data=data, method=method)
        token = base64.b64encode(("%s:%s" % (self.user, self.password)).encode("utf-8")).decode("ascii")
        call.add_header("Authorization", "Basic " + token)
        call.add_header("Accept", "application/json")
        if data is not None:
            call.add_header("Content-Type", "application/json")
        for name, value in (headers or {}).items():
            call.add_header(name, value)
        return call

    def _own(self, reference, doing):
        """The URL to request for a reference, which must name this controller.

        A path reference resolves against the service root. One that names an
        authority, absolute or network-path, is requested only when its scheme,
        host and port are the endpoint's and it carries no user information.
        Anything else fails here, before a request or the credential exists, and
        nothing is rebased onto the endpoint.
        """
        reference = reference.strip() if isinstance(reference, str) else ""
        if not reference:
            raise ControllerError("%s: the controller named no resource" % doing)
        if not self.home:
            raise _refused(doing, self.endpoint, "")
        if not _names_authority(reference):
            return redfish_discovery.resolve(self.root, reference)
        if _authority(reference, self.home[0]) != self.home:
            raise _refused(doing, reference, self.home[0])
        return self.home[0] + ":" + reference if reference.startswith("//") else reference

    def _busy(self, status):
        """Whether the last fetch's status says the controller did not answer or is busy."""
        return status in BUSY_STATUSES or status == 0 and self.lost

    def _get(self, reference="", doing=""):
        """`fetch` for a read that a lost connection or a busy controller may fail once.

        The read is made again after each of READ_RETRY_DELAYS while its answer
        is a lost connection or a busy status. Nothing else is made again: a
        refusal of the account, a missing resource, a certificate the declared
        trust refuses and a write answer a repeat cannot change. The read and
        its repeats end within one REQUEST_TIMEOUT of its first request: a
        repeat is made only when its pause fits what is left of that window, or
        of the target proof's request budget, and is given the rest as its
        timeout, so a read that failed by spending its whole timeout is never
        made again.
        """
        window = self.clock() + REQUEST_TIMEOUT
        step, timeout = 0, REQUEST_TIMEOUT
        while True:
            status, body, headers = self.fetch(reference, timeout=timeout, doing=doing)
            pause = self._read_pause(step, status, headers, window)
            if pause is None:
                return status, body, headers
            self.sleep(pause)
            timeout = window - self.clock()
            if timeout <= 0:
                return status, body, headers
            step += 1

    def _read_pause(self, step, status, headers, window):
        if step >= len(READ_RETRY_DELAYS) or not self._busy(status):
            return None
        pause = READ_RETRY_DELAYS[step]
        wait = headers.get("retry-after", "")
        if status == 429 and re.fullmatch(r"[0-9]{1,6}", wait):
            pause = min(int(wait), RETRY_AFTER_LIMIT)
        deadline = window if self._proof_deadline is None else min(window, self._proof_deadline)
        if deadline - self.clock() <= pause:
            return None
        return pause

    def _read(self, reference="", doing="reading"):
        """A resource that must be readable: 200 with one object, or a failure."""
        status, body, headers = self._get(reference, doing)
        if status != 200 or not isinstance(body, dict):
            raise _failure(doing, reference or self.endpoint, status, body, transient=self._busy(status),
                           fault=self.fault if status == 0 else None)
        if not reference:
            self._keep(body, headers)
        return body, headers

    def _keep(self, system, headers):
        self._system = (system, headers)
        self.last_power = _power(system)

    def system(self):
        """The system resource, read once and kept until this client writes."""
        if self._system is None:
            try:
                self._read()
            except ControllerError as failure:
                if failure.transient:
                    raise
                self._system = failure
        if isinstance(self._system, ControllerError):
            raise type(self._system)(str(self._system), fault=self._system.fault)
        return self._system[0]

    def identity(self):
        """What the controller says this machine is, for a target proof."""
        system = self.system()
        return {field: str(system.get(field) or "") for field in
                ("UUID", "SerialNumber", "Manufacturer", "Model")}

    def require_identity(self, expected, uuid_pin, serial_pin):
        """A read-only target guard usable at any power state."""
        if expected is None:
            return
        if uuid_pin or serial_pin:
            identity = self.identity()
            matched = machine_identity.pinned(
                {"uuid": identity["UUID"], "serial": identity["SerialNumber"]}, uuid_pin, serial_pin,
            )
        else:
            matched = machine_identity.verdict(hardware_observation(self), expected=expected)["declared"]
        if not matched:
            raise ControllerError("the management controller did not prove the declared machine and its recorded identity")

    def prove_write(self, expected, uuid_pin, serial_pin, require_off, *, complete=False):
        """Re-read the selected system immediately before issuing a write."""
        self._proof_deadline = self.clock() + REQUEST_TIMEOUT
        try:
            self._system = None
            if complete or not (uuid_pin or serial_pin):
                observation = hardware_observation(self)
                verdict = machine_identity.verdict(observation, expected=expected,
                                                   pinned_uuid_base64=uuid_pin, pinned_serial_base64=serial_pin)
                if not verdict["declared"] or not verdict["pinned"]:
                    raise ControllerError("the management controller did not prove the declared machine and its recorded identity")
                self._system = None
                # Re-read system and power after the potentially long inventory walk.
                uuid_pin = base64.b64encode(observation["uuid"].strip().encode()).decode()
                serial_pin = base64.b64encode(observation["serial"].strip().encode()).decode()
            self.require_identity(expected, uuid_pin, serial_pin)
            if require_off and self.power_state() != "Off":
                raise ControllerError("the target did not report powered off")
        finally:
            self._proof_deadline = None

    def power_state(self):
        """The power state of the kept system read, or the empty string."""
        return _power(self.system())

    def hardware_addresses(self):
        """Every address this system reports, with any member that proved none.

        `unanswered` then says a read of the inventory got no answer, or a busy
        one, rather than an answer that shows another machine.

        The collection must be readable in full: a partial inventory cannot show
        that this is the machine the declaration names, so an unreadable or
        refused member is a failure rather than an absent address. A
        certificate the declared trust refuses is raised instead: it is not an
        unreadable inventory but a controller that must not be believed.
        """
        self.unanswered = False
        self.inventory_fault = None
        try:
            status, collection, _headers = self._get(self._interfaces_path())
            self.unanswered = self._busy(status)
            self.inventory_fault = self.fault if status == 0 else adapter_fault.from_status(status)
        except UnverifiedCertificate:
            raise
        except ControllerError:
            status, collection = 0, None
        listed = collection.get("Members") if isinstance(collection, dict) else None
        if status != 200 or not isinstance(listed, list):
            return [], ["the interface collection could not be read"]
        if len(listed) > MAX_HARDWARE_INTERFACES:
            return [], ["the interface inventory exceeds 64 members; no complete hardware proof was made"]
        if redfish_discovery.complete_members(collection, MAX_HARDWARE_INTERFACES) is None:
            return [], ["the interface collection is incomplete"]
        observed, failures = redfish_discovery.reported_macs([self._interface(link) for link in listed])
        if not observed and not failures:
            failures.append("the interface collection is empty")
        return observed, failures

    def _interfaces_path(self):
        try:
            declared = self.system().get("EthernetInterfaces")
        except UnverifiedCertificate:
            raise
        except ControllerError:
            declared = None
        if isinstance(declared, dict) and isinstance(declared.get("@odata.id"), str) and declared["@odata.id"]:
            return declared["@odata.id"]
        return self.endpoint + "/EthernetInterfaces"

    def _interface(self, link):
        """One interface member, or None when it cannot be read or is refused."""
        reference = link.get("@odata.id") if isinstance(link, dict) else None
        if not isinstance(reference, str) or not reference:
            return None
        try:
            status, member, _headers = self._get(reference)
        except UnverifiedCertificate:
            raise
        except ControllerError:
            return None
        self.unanswered = self.unanswered or self._busy(status)
        if not self.inventory_fault:
            self.inventory_fault = self.fault if status == 0 else adapter_fault.from_status(status)
        return member if status == 200 and isinstance(member, dict) else None

    def media_member(self):
        """The optical virtual-media member, or "" when the controller offers none.

        It is discovered once per client, from the system and every manager the
        system names, and fails closed: a view that cannot be read raises
        rather than reading as no media, because an ejection proved against a
        device that was never found proves nothing.
        """
        if self._media is None:
            try:
                self._media = self._discover()
            except ControllerError as failure:
                if failure.transient:
                    raise
                self._media = failure
        if isinstance(self._media, ControllerError):
            raise type(self._media)(str(self._media), fault=self._media.fault)
        return self._media

    def _manager_links(self, system):
        links = system.get("Links")
        managers = self._references(links.get("ManagedBy") if isinstance(links, dict) else None, self.endpoint)
        if len(managers) > MAX_MEDIA_MANAGERS:
            raise ControllerError("reading: virtual-media discovery exceeds four managers; no media state was proved")
        return managers

    def _discover(self):
        system = self.system()
        fetched = set()
        self._managers = []
        self._manager_attempts = 0
        listed = self._view(system, self.endpoint, fetched)
        managed = []
        for manager in self._manager_links(system):
            self._manager_attempts += 1
            body = self._read(manager)[0]
            self._managers.append((manager, body))
            managed.extend(self._view(body, manager, fetched))
        candidates = redfish_discovery.media_candidates(listed, managed)
        if len(candidates) > MAX_MEDIA_CANDIDATES:
            raise ControllerError("reading: virtual-media discovery exceeds eight candidates; no media state was proved")
        for url in candidates:
            member = self._read(url)[0]
            if redfish_discovery.optical(member):
                self._member = member
                return url
        return ""

    def manager_reports(self):
        """Complete a diagnostic read without retrying a denied GET or changing media evidence."""
        bodies = [body for _, body in self._managers]
        try:
            managers = self._manager_links(self.system())
        except ControllerError:
            return bodies
        for manager in managers[self._manager_attempts:]:
            try:
                bodies.append(self._read(manager)[0])
            except ControllerError:
                continue
        return bodies

    def _view(self, resource, owner, fetched):
        """The members one view lists: the system's or a manager's VirtualMedia.

        A declared collection must be readable. An undeclared one is probed at
        its conventional path, and only an answer saying it does not exist
        there, 404, 501 or another 4xx but 401 and 403, reads as none offered.
        """
        declared = resource.get("VirtualMedia")
        if declared is None:
            reference = owner.rstrip("/") + "/VirtualMedia"
        else:
            reference = declared.get("@odata.id") if isinstance(declared, dict) else None
        url = self._own(reference, "reading")
        if url in fetched:
            return []
        fetched.add(url)
        status, collection, _headers = self._get(url)
        if declared is None and (status == 501 or (400 <= status < 500 and status not in PRIVILEGE)):
            return []
        if status != 200 or not isinstance(collection, dict):
            raise _failure("reading", url, status, collection, transient=self._busy(status),
                           fault=self.fault if status == 0 else None)
        members = redfish_discovery.complete_members(collection, MAX_MEDIA_CANDIDATES)
        if members is None:
            raise _failure("reading", url, status, collection, "the virtual-media collection is incomplete or exceeds its bound")
        return self._references(members, url)

    def _references(self, links, where):
        """The distinct URLs a list of links names; a malformed link is unreadable."""
        if links is None:
            return []
        found = []
        for link in links if isinstance(links, list) else [None]:
            reference = link.get("@odata.id") if isinstance(link, dict) else None
            if not isinstance(reference, str) or not reference:
                raise _failure("reading", where, 200, {}, "a link names no resource")
            url = self._own(reference, "reading")
            if url not in found:
                found.append(url)
        return found

    def _probe(self, member, patient=False):
        """One fresh read of the device: its status and body, kept when readable.

        A poll reads again by itself; a read that stands alone is `patient`."""
        status, body, _headers = self._get(member) if patient else self.fetch(member)
        if status == 200 and isinstance(body, dict):
            self._member = body
            self.last_image = redfish_discovery.inserted_image(body)
        elif status == 404:
            self.last_image = ""
        return status, body

    def _device(self, member, doing):
        """The device as last read, reading it again after a write."""
        if self._member is None:
            status, body = self._probe(member, True)
            if self._member is None:
                raise _failure(doing, member, status, body, transient=self._busy(status),
                               fault=self.fault if status == 0 else None)
        return self._member

    def media_state(self):
        """Whether the optical device is occupied and the image name it reports.

        The body kept from discovery answers until the client writes; after
        that the device is read again, and a device that then answers 404 was
        removed with its media, which reads as nothing presented.
        """
        member = self.media_member()
        self.last_image = ""
        if member and self._member is None:
            status, body = self._probe(member, True)
            if status != 404 and self._member is None:
                raise _failure("reading", member, status, body, transient=self._busy(status),
                               fault=self.fault if status == 0 else None)
        if not member or self._member is None:
            return False, ""
        present = redfish_discovery.media_present(self._member)
        if present is None:
            raise ControllerError("reading: the optical device did not report whether media is inserted")
        self.last_image = redfish_discovery.inserted_image(self._member)
        return present, self.last_image

    def inserted(self):
        """Return the image name, refusing when the media is occupied but unnamed."""
        present, image = self.media_state()
        if present and not image:
            raise ControllerError("reading: virtual media is inserted but the controller reports no image identity")
        return image

    def insert(self, image, trust=TRUST_ESTABLISHED, certificate="", private=False, enable_verification=False):
        """Attach an image and confirm the device presents it; True when it changed.

        The response is never the evidence. An accepted request may still be
        reported as a failure by an asynchronous task, and a completed task may
        still leave nothing attached, so the device itself is read back. A
        device already presenting the image is left alone. Otherwise private
        material under established trust is attached only once reads alone
        prove the controller verifies the server it fetches from; a device
        presenting other media is then released and proved empty, so the first
        attach is never refused as occupied; and the device is made to trust
        the server once, before the first attempt and never again inside the
        retry. A failed attempt is retried only from a device proved empty and,
        under verified trust, only once reads prove verification is still on.
        A controller that restarted between attempts may have lost its trust. A fetch the
        controller reports failed names the causes on its side.
        """
        if enable_verification is not True and enable_verification is not False:
            raise ControllerError("media verification setup requires a boolean policy", cause="media-verification-config")
        if private and trust == TRUST_DISABLED and (self.verify is not True or self.verification == "none" or not self.home or self.home[0] != "https"):
            raise ControllerError("private media requires verified HTTPS BMC management access", cause="media-verification-config")
        member = self.media_member()
        if not member:
            raise ControllerError("attaching: the controller exposes no virtual-media device")
        if enable_verification and trust == TRUST_DISABLED:
            raise ControllerError("enabling media verification conflicts with disableVerification", cause="media-verification-config")
        delegated = enable_verification or trust == TRUST_DISABLED
        configured = self._configure_media_verification(member, image, trust != TRUST_DISABLED) if delegated else False
        if redfish_discovery.image_matches(self.media_state()[1], image):
            if trust != TRUST_DISABLED:
                self._verified_fetch(member)
            elif delegated:
                self._unverified_fetch(member)
            return configured
        if trust == TRUST_ESTABLISHED or trust == TRUST_IMPORT and not enable_verification:
            self._verified_fetch(member)
        manager_verified = trust == TRUST_IMPORT and self._verified_managers()
        if self.media_state()[0]:
            reason = self._release(member)[1]
            if reason:
                raise ControllerError("attaching: the device presents other media and was not released: " + reason)
        if not (delegated and trust == TRUST_DISABLED):
            self._trust_media(member, trust, certificate, manager_verified)
        started, attempt = self.clock(), 0
        while True:
            if trust != TRUST_DISABLED:
                self._verified_fetch(member)
            elif delegated and trust == TRUST_DISABLED:
                self._unverified_fetch(member)
            reason, fetch_failed = self._attach(member, image)
            if not reason:
                return True
            delay = self._insert_delay(attempt, fetch_failed, started)
            if delay is None:
                raise ControllerError(reason, FETCH_CAUSES if fetch_failed else "", cause="media-fetch" if fetch_failed else "request")
            if self._release(member)[1]:
                raise ControllerError("the device was not released after " + reason)
            self.sleep(delay)
            attempt += 1

    def _insert_delay(self, attempt, fetch_failed, started):
        """The pause before the attempt after number `attempt`, or None when none follows.

        A refused request is attempted INSERT_ATTEMPTS times in all, INSERT_RETRY_DELAY
        apart. A failed fetch is attempted once more after each of INSERT_FETCH_DELAYS,
        and an attempt past INSERT_ATTEMPTS begins only if its pause and its worst case
        still end inside INSERT_WINDOW from the first attempt.
        """
        delays = INSERT_FETCH_DELAYS if fetch_failed else (INSERT_RETRY_DELAY,) * (INSERT_ATTEMPTS - 1)
        if attempt >= len(delays):
            return None
        if attempt + 1 >= INSERT_ATTEMPTS and self.clock() - started + delays[attempt] + INSERT_ATTEMPT_BOUND > INSERT_WINDOW:
            return None
        return delays[attempt]

    def _configure_media_verification(self, member, image, wanted):
        occupied, current = self.media_state()
        if occupied and not redfish_discovery.image_matches(current, image):
            raise ControllerError("media verification setup refuses attached foreign media", cause="media-verification-config")
        try:
            rows = redfish_media_verification.preflight(self, member, wanted)
            if (wanted or any(value is not wanted for _url, _name, value, _tag in rows)) and (
                    self.verify is not True or self.verification == "none" or not self.home or self.home[0] != "https"):
                raise ControllerError("media verification setup requires verified HTTPS BMC access", cause="media-verification-config")
            changed = redfish_media_verification.configure(self, member, wanted, rows)
            self._member = None
            return changed
        except redfish_media_verification.Refused as error:
            raise ControllerError(str(error), cause=error.cause) from None

    def _unverified_fetch(self, member):
        settings = self._manager_verification("verifying the declared unverified fetch")
        if settings:
            proved = all(value is False for _url, value in settings)
        else:
            proved = self._read(member, "verifying the declared unverified fetch")[0].get("VerifyCertificate") is False
        if not proved:
            raise ControllerError("the requested unverified media fetch was not proved", cause="media-verification-config")

    def _verified_fetch(self, member):
        """Prove by reading alone that the controller verifies the server it
        fetches media from, or refuse before any write.

        Published manager switches decide instead of the device flag. Only
        when no manager publishes that switch does VerifyCertificate decide;
        an absent device flag then reads as off. An unreadable security service
        never supplies proof.
        """
        doing = "verifying the fetch"
        if self._verified_managers():
            return
        device = self._read(member, doing)[0]
        if device.get("VerifyCertificate") is not True:
            raise ControllerError("%s %s: VerifyCertificate reads %s" % (
                doing, _shown(member), "false" if "VerifyCertificate" in device else "nothing"), NO_VERIFIED_FETCH, cause="media-verification")

    def _manager_verification(self, doing):
        """Read every published authoritative switch without changing one."""
        settings = []
        setting = redfish_discovery.TRANSFER_VERIFICATION
        try:
            urls = redfish_media_verification.services(self)
        except redfish_media_verification.Refused as error:
            raise ControllerError(str(error), cause=error.cause) from None
        for url in urls:
            service = self._read(url, doing)[0]
            if setting in service:
                settings.append((url, service[setting]))
        return settings

    def _verified_managers(self):
        """Require every published manager switch on; return whether any exist."""
        settings = self._manager_verification("verifying the fetch")
        for url, value in settings:
            if value is not True:
                raise ControllerError("verifying the fetch %s: %s reads false" % (
                    _shown(url), redfish_discovery.TRANSFER_VERIFICATION), NO_VERIFIED_FETCH, cause="media-verification")
        return bool(settings)

    def _attach(self, member, image):
        """One attach: the reason it failed, or "" once the device presents the
        image, and whether the controller failed to fetch it.

        A refused privilege ends the insert at once. An attach nothing answered
        may still have happened, so it is read back before anything else. A
        task that settles unsuccessfully or never settles, and a device that
        never presents the image, are failed fetches; a POST answered with
        another status is a refused request.
        """
        target, payload = self._attach_request(self._device(member, "attaching"), member, image)
        status, body, headers = self.fetch(target, "POST", payload, timeout=MEDIA_TIMEOUT, doing="attaching")
        if status in PRIVILEGE:
            raise _failure("attaching", target, status, body)
        if status == 202:
            reason = self._await_task(body, headers)
            if reason:
                return reason, True
        elif status not in (0, 200, 204):
            return str(_failure("attaching", target, status, body)), False
        reason = self._presented(member, image)
        return reason, bool(reason)

    def _attach_request(self, resource, member, image):
        """The attach this device advertises and what it is sent, standard first.

        A vendor extension is used only where no standard action exists and the
        extension's own metadata proves it takes what this client sends.
        """
        payload = {"Image": image, "Inserted": True}
        if redfish_discovery.transfer_protocol(image):
            payload["TransferProtocolType"] = redfish_discovery.transfer_protocol(image)
        advertised = redfish_discovery.actions(resource, "#VirtualMedia.InsertMedia")
        standard = [entry for entry in advertised if entry["source"] == "standard"]
        if standard:
            return standard[0]["target"], payload
        control = self._vmm_control(resource, "attaching")
        if control:
            return control[0], {"Image": image, "VmmControlType": "Connect"}
        if advertised:
            return advertised[0]["target"], payload
        return member.rstrip("/") + "/Actions/VirtualMedia.InsertMedia", payload

    def _vmm_control(self, resource, doing):
        """The vendor media control whose own metadata proves it fits, or None."""
        for entry in redfish_discovery.actions(resource, "#VirtualMedia.VmmControl"):
            if entry["actionInfo"]:
                info = self._read(entry["actionInfo"], doing)[0]
                if redfish_discovery.accepts_connect_disconnect(info):
                    return entry["target"], info
        return None

    def _await_task(self, body, headers, doing="attaching", budget=None, stop=None):
        """Follow an accepted write's task: the reason it failed, or "" to read back.

        A reference that is absent or names another authority is never
        requested, and the resource read back decides. 202, a 5xx, no answer or a
        running state mean the task is not finished. A terminal state decides,
        Completed whatever its TaskStatus says; any other answer leaves the
        outcome to the resource read back. A budget and a stop end the poll as
        they end `_await`'s.
        """
        try:
            url = self._own(redfish_discovery.task_reference(body, headers), doing)
        except ControllerError:
            return ""
        status, task, polls = 0, None, 0
        deadline = None if budget is None else self.clock() + budget
        for poll in range(TASK_POLLS):
            left = self._window(REQUEST_TIMEOUT, deadline, stop)
            if left <= 0:
                break
            polls += 1
            status, task, _headers = self.fetch(url, timeout=left, doing=doing)
            settled, succeeded = redfish_discovery.task_settled(task)
            if settled and status in (200, 202):
                return "" if succeeded else str(_failure(doing, url, status, task, "task " + task["TaskState"]))
            if not _task_running(status, task):
                return ""
            if poll + 1 < TASK_POLLS:
                pause = self._window(TASK_POLL_DELAY, deadline, stop)
                if pause <= 0:
                    break
                self.sleep(pause)
        state = task.get("TaskState") if isinstance(task, dict) and isinstance(task.get("TaskState"), str) else ""
        return str(_failure(doing, url, status, task, "the task is still %s after %d polls" % (
            state[:32] or "unsettled", polls)))

    def _presented(self, member, image):
        """Read the device back until it presents the image: "" once it does."""
        status, body = 0, None
        for probe in range(MEDIA_PROBES):
            status, body = self._probe(member)
            if status == 200 and isinstance(body, dict) and redfish_discovery.image_matches(self.last_image, image):
                return ""
            if probe + 1 < MEDIA_PROBES:
                self.sleep(MEDIA_PROBE_DELAY)
        return str(_failure("attaching", member, status, body, "the device does not present the image"))

    def eject(self, restore_verification=False, remove_certificate=False, certificate=""):
        """Detach whatever the device presents and confirm it reports nothing.

        True when something was detached or settled. A removed device proves
        media absence but never bypasses requested manager restoration. Once
        media is proved empty, the per-boot trust is settled.
        """
        member = self.media_member()
        if not member:
            self.last_image = ""
            return self._configure_media_verification("", "", True) if restore_verification else False
        changed, reason = self._release(member)
        if reason:
            raise ControllerError(reason)
        return self._settle(member, restore_verification, remove_certificate, certificate) or changed

    def eject_installation(self, publication, machine, owner, *, private=False,
                           restore_verification=False, remove_certificate=False, certificate=""):
        """Eject only the frozen installation's media and settle its declared trust."""
        sample = publication + "/" + "0" * 64 + "/install.iso" if private and isinstance(publication, str) else publication
        if not redfish_discovery.owns_installer_image(sample, publication, machine, owner, private=private):
            raise ControllerError("the frozen installer media publication has no context ownership proof")
        if remove_certificate and _leaf(certificate) is None:
            raise ControllerError("an installation eject removing a certificate needs that certificate")
        member = self.media_member()
        self._member = None
        present, image = self.media_state()
        if present and not redfish_discovery.owns_installer_image(image, publication, machine, owner, private=private):
            self.last_image = ""
            return False, ("foreign" if image else "unknown"), redfish_discovery.installer_image_origin(image)
        changed = False
        if present:
            changed, reason = self._checked_media_write(image, lambda: self._release(member))
            if reason:
                raise ControllerError(reason)
        if not (restore_verification or remove_certificate):
            return changed, "none", ""
        self._member = None
        occupied, current = self.media_state()
        self.last_image = ""
        if occupied:
            return changed, ("foreign" if current else "unknown"), redfish_discovery.installer_image_origin(current)
        settled = self._checked_media_write(None, lambda: self._settle(member, restore_verification, remove_certificate, certificate))
        return changed or settled, "none", ""

    def _checked_media_write(self, image, action):
        def prove():
            self._member = None
            present, current = self.media_state()
            self.last_image = ""
            if (image is None and present) or (image is not None and (not present or current != image)):
                raise ControllerError("virtual media changed after its ownership was proved, so no further write was sent")

        previous = getattr(self, "_installer_media_guard", None)
        self._installer_media_guard = prove
        try:
            return action()
        finally:
            self._installer_media_guard = previous

    def _trust_media(self, member, trust, certificate="", manager_verified=False):
        """Make the device trust the server it fetches media from as the frozen
        trust says: whether a write was sent.

        established asks nothing. importCertificate adds the server's
        certificate unless it is present and turns verification on;
        disableVerification turns it off when it reads on. Neither falls back
        to the other or to anything else.
        """
        if trust == TRUST_IMPORT:
            return self._import(member, certificate, manager_verified)
        if trust == TRUST_DISABLED:
            return self._configure_media_verification(member, "", False)
        if trust != TRUST_ESTABLISHED:
            raise ControllerError("attaching: %s is not a virtual-media trust" % _printable(trust, 32))
        return False

    def _import(self, member, certificate, manager_verified=False):
        """Add the server's certificate to the device unless its DER is there,
        then prove verification remains on: whether a write was sent."""
        doing = "importing"
        leaf = _leaf(certificate)
        if leaf is None:
            raise ControllerError(doing + ": the server certificate given is not PEM")
        collection, present = self._certificates(member, doing)
        if not collection:
            return self._remote_trust(certificate)
        written = False
        if leaf[1] not in [der for _url, der in present]:
            status, body, _headers = self.fetch(
                collection, "POST", {"CertificateString": leaf[0], "CertificateType": "PEM"}, doing=doing)
            if redfish_remote_ca.denied(status, body):
                raise _privilege(doing, collection, status, body)
            if status != 0 and not 200 <= status < 300 and present:
                raise ControllerError("%s: HTTP %d; %s" % (doing, status, STALE))
            if not 200 <= status < 300:
                raise _failure(doing, collection, status, body)
            written = True
        if manager_verified:
            return written
        self._verified_fetch(member)
        return written

    def _settle(self, member, restore, remove, certificate):
        """Undo what a boot's trust needed once the device is proved empty:
        whether a write was sent.

        Each is a convergent target rather than the inverse of this attempt's
        own writes, so the eject after an interrupted attempt settles what that
        attempt left. Restoration requires conditional writes and read-back;
        removal deletes only the given certificate.
        """
        if not (restore or remove):
            return False
        restored = False
        if restore:
            restored = self._configure_media_verification(member, "", True)
        if not member:
            return restored
        return (self._remove(member, certificate) if remove else False) or restored

    def _remove(self, member, certificate):
        doing = "removing a certificate"
        leaf = _leaf(certificate)
        if leaf is None:
            raise ControllerError(doing + ": the server certificate given is not PEM")
        collection, present = self._certificates(member, doing)
        if not collection:
            return self._remote_trust(certificate, remove=True)
        for url, der in present:
            if der != leaf[1]:
                continue
            status, body, _headers = self.fetch(url, "DELETE", doing=doing)
            if redfish_remote_ca.denied(status, body):
                raise _privilege(doing, url, status, body)
            if status != 404 and not 200 <= status < 300:
                raise _failure(doing, url, status, body)
            return True
        return False

    def _remote_trust(self, certificate, remove=False):
        try:
            return redfish_remote_ca.RemoteCA(self).apply(certificate, remove=remove)
        except redfish_remote_ca.TrustError as error:
            raise ControllerError(str(error), cause=error.cause) from None

    def _certificates(self, member, doing):
        """The certificate collection a device links and each member's URL and
        DER, or ("", []) when it links none.

        The collection is read in full, and one listing more than
        CERTIFICATE_MEMBERS fails rather than being read in part. A member whose
        certificate cannot be read as PEM has a DER of None, which matches
        nothing.
        """
        link = self._device(member, doing).get("Certificates")
        reference = link.get("@odata.id") if isinstance(link, dict) else None
        if not isinstance(reference, str) or not reference:
            return "", []
        collection = self._own(reference, doing)
        listed = self._read(collection, doing)[0].get("Members")
        if not isinstance(listed, list):
            raise _failure(doing, collection, 200, {}, "the collection lists no members")
        if len(listed) > CERTIFICATE_MEMBERS:
            raise _failure(doing, collection, 200, {}, "it lists %d certificates, more than the %d read" % (
                len(listed), CERTIFICATE_MEMBERS))
        found = []
        for url in self._references(listed, collection):
            string = self._read(url, doing)[0].get("CertificateString")
            leaf = _leaf(string)
            found.append((url, leaf[1] if leaf else None))
        return collection, found

    def _release(self, member):
        """Detach what the device presents: whether a detach was sent, and why the
        device is not proved empty, which is "" once it is."""
        if self._member is None:
            status, body = self._probe(member, True)
            if status == 404:
                return False, ""
            if self._member is None:
                return False, str(_failure("ejecting", member, status, body))
        present = redfish_discovery.media_present(self._member)
        if present is None:
            return False, "the optical device did not report whether media is inserted"
        if not present:
            self.last_image = ""
            return False, ""
        target, payload = self._eject_request(self._member, member)
        status, body, _headers = self.fetch(target, "POST", payload, doing="ejecting")
        if status in PRIVILEGE:
            raise _failure("ejecting", target, status, body)
        return True, self._emptied(member)

    def _eject_request(self, resource, member):
        """The detach this device advertises and what it is sent, standard first."""
        advertised = redfish_discovery.actions(resource, "#VirtualMedia.EjectMedia")
        standard = [entry for entry in advertised if entry["source"] == "standard"]
        if standard:
            return standard[0]["target"], {}
        control = self._vmm_control(resource, "ejecting")
        if control:
            payload = {"VmmControlType": "Disconnect"}
            if redfish_discovery.parameter_required(control[1], "Image"):
                payload["Image"] = redfish_discovery.inserted_image(resource)
            return control[0], payload
        if advertised:
            return advertised[0]["target"], {}
        return member.rstrip("/") + "/Actions/VirtualMedia.EjectMedia", {}

    def _emptied(self, member):
        """Read the device back until it reports nothing: "" once it does."""
        status, body = 0, None
        for probe in range(MEDIA_PROBES):
            status, body = self._probe(member)
            if status == 404 or (status == 200 and redfish_discovery.media_present(body) is False):
                self.last_image = ""
                return ""
            if probe + 1 < MEDIA_PROBES:
                self.sleep(MEDIA_PROBE_DELAY)
        return str(_failure("ejecting", member, status, body, "the device still presents media"))

    def boot_once(self, target="Cd", budget=None, stop=None, *, allow_continuous=False):
        """Select the next boot device and read the selection back.

        The precondition some firmware requires is the system's entity tag,
        from its ETag header or its body, and `*` is the one retry after a 412.
        A PATCH lost in transport is sent again from the read-back poll, with
        the tag of the read that showed no selection, as `resender` says. A
        budget and a stop end the read-back poll as they end `_await`'s.
        """
        doing = "selecting the boot device"
        payload = {"Boot": {"BootSourceOverrideEnabled": "Once", "BootSourceOverrideTarget": target}}
        status, body = self._patch_boot(payload, doing)
        if status != 0 and not 200 <= status < 300:
            raise _failure(doing, self.endpoint, status, body)

        def send(timeout):
            seen = self._tag()
            return self.fetch(method="PATCH", payload=payload, headers={"If-Match": seen} if seen else {},
                              timeout=timeout, doing=doing)

        status = self._await(BOOT_POLLS, BOOT_POLL_DELAY, lambda seen: redfish_discovery.boot_selected(seen, target, allow_continuous),
                             budget, stop, self.resender(send, True) if status == 0 else None)
        if status is not None:
            raise _failure(doing, self.endpoint, status, None, "the system does not report %s for the next boot" % target)

    def _patch_boot(self, payload, doing):
        """The boot selection's PATCH and its answer, sent again while the controller is busy.

        A 409, 429 or 503 is sent again after each of BOOT_BUSY_DELAYS with the tag
        a fresh read gives, since the PATCH sets the same values again. A 412 is
        retried once with `*`, and a 412 that answers the wildcard too is sent
        again after the next pause with a fresh tag, as a busy answer is: a
        system whose state moves during POST moves its tag between the kept
        read and the write, and some firmware refuses `*`. The target proof
        before each write is repeated by `fetch`, as for every write.
        """
        for delay in (*BOOT_BUSY_DELAYS, None):
            tag = self._tag()
            status, body, _headers = self.fetch(
                method="PATCH", payload=payload, headers={"If-Match": tag} if tag else {}, doing=doing)
            if status == 412:
                status, body, _headers = self.fetch(method="PATCH", payload=payload, headers={"If-Match": "*"}, doing=doing)
            if delay is None or status not in BOOT_BUSY_STATUSES + (412,):
                return status, body
            self.sleep(delay)

    def _tag(self):
        system = self.system()
        tag = self._system[1].get("etag") or system.get("@odata.etag")
        return tag if isinstance(tag, str) else ""

    def power(self, kind, expected, attempts=POLL_ATTEMPTS):
        """Ask for one reset and poll to the state it reaches; True when one was sent.

        A reset lost before it reached the controller is sent again from the
        poll, as `resender` says; one that may have reached it never is.
        """
        if kind in ("GracefulRestart", "ForceRestart"):
            return self.restart_system(kind, attempts)
        if self.power_state() == expected:
            return False
        target, chosen = self._reset_request(kind)
        status, body, _headers = self.fetch(target, "POST", {"ResetType": chosen}, doing="resetting")
        if status != 0 and not 200 <= status < 300:
            raise _failure("resetting", target, status, body)
        again = self.resender(lambda timeout: self.fetch(target, "POST", {"ResetType": chosen}, timeout=timeout,
                                                         doing="resetting"), False) if status == 0 else None
        status = self._await(attempts, POLL_DELAY, lambda seen: _power(seen) == expected, again=again)
        if status is not None:
            raise _failure("resetting", self.endpoint, status, None, "the system does not report %s" % expected,
                           fault=self.fault if status == 0 else None)
        return True

    def restart_system(self, kind, attempts):
        """A running system is already on. Require independent evidence of a restart."""
        prior = self.system()
        if _power(prior) != "On":
            raise ControllerError("a restart requires a powered-on system")
        target, chosen = self._reset_request(kind)
        status, body, _ = self.fetch(target, "POST", {"ResetType": chosen}, doing="resetting")
        if not 200 <= status < 300:
            raise _failure("resetting", target, status, body)
        transitioned = False

        def restarted(seen):
            nonlocal transitioned
            state = seen.get("PowerState")
            transitioned = transitioned or state in ("Off", "PoweringOff", "PoweringOn")
            timestamp = prior.get("LastResetTime")
            return state == "On" and (transitioned or (timestamp and seen.get("LastResetTime")
                                                        and timestamp != seen["LastResetTime"]))

        if self._await(attempts, POLL_DELAY, restarted) is not None:
            raise ControllerError("the hardware did not prove a completed restart")
        return True

    def _reset_request(self, kind):
        """Where the reset goes and which advertised type it asks for.

        A type is chosen from what the controller advertises and never
        substituted: power-on takes the first of ForceOn, On and PushPowerButton,
        and a stop requires exactly the type it names. A controller that
        advertises no list is sent the operation's own type.
        """
        system = self.system()
        action = redfish_discovery.reset_action(system)
        info = None
        if action and action["actionInfo"] and not isinstance(
                action["action"].get("ResetType@Redfish.AllowableValues"), list):
            info = self._read(action["actionInfo"], "resetting")[0]
        allowed = redfish_discovery.allowed_reset_types(system, info)
        target = action["target"] if action else self.endpoint + "/Actions/ComputerSystem.Reset"
        if allowed is None:
            return target, kind
        chosen = redfish_discovery.power_on_reset_type(allowed) if kind == "On" else (kind if kind in allowed else "")
        if not chosen:
            wanted = " or ".join(redfish_discovery.POWER_ON_ORDER) if kind == "On" else kind
            raise ControllerError("resetting %s: the controller advertises no %s, only %s" % (
                _shown(target), wanted, ", ".join(allowed) or "nothing"))
        return target, chosen

    def _await(self, polls, delay, reached, budget=None, stop=None, again=None):
        """Read the system fresh until `reached` holds: None once it does, else
        the last status. An answer that is not a readable resource is not yet
        the state, so only exhaustion fails. A budget in seconds also ends the
        poll once that much time has passed, and a `stop` that returns true
        ends it at its next read or pause as a spent budget does. `again`, a
        `resender`, is called with the request timeout the budget leaves after
        each read that answered without the state."""
        status, deadline = 0, None if budget is None else self.clock() + budget
        for poll in range(polls):
            left = self._window(REQUEST_TIMEOUT, deadline, stop)
            if left <= 0:
                break
            status, body, headers = self.fetch(timeout=left)
            if status == 200 and isinstance(body, dict):
                self._keep(body, headers)
                if reached(body):
                    return None
                if again is not None:
                    again(self._window(REQUEST_TIMEOUT, deadline, stop))
            if poll + 1 < polls:
                pause = self._window(delay, deadline, stop)
                if pause <= 0:
                    break
                self.sleep(pause)
        return status

    def _window(self, wanted, deadline, stop=None):
        """The seconds a poll's next read or pause may take: `wanted`, cut to
        what its budget has left, and none once it is spent or `stop` holds.
        A read is given that as its socket timeout, which bounds each socket
        operation, not a whole answer the controller trickles."""
        if stop is not None and stop():
            return 0
        return wanted if deadline is None else min(wanted, deadline - self.clock())


def hardware_observation(client):
    """Read the system and its hardware identity without changing it."""
    identity = client.identity()
    power = client.power_state()
    addresses, failures = client.hardware_addresses()
    return {
        "addresses": addresses, "failures": failures, "power": power,
        "manufacturer": identity["Manufacturer"], "model": identity["Model"],
        "serial": identity["SerialNumber"], "uuid": identity["UUID"],
    }


def _power(system):
    state = system.get("PowerState")
    return state if state in POWER_STATES else ""


def _task_running(status, task):
    """Whether a task answer says the task has not finished yet."""
    if status == 0 or status >= 500 or status == 202:
        return True
    return status == 200 and (not isinstance(task, dict) or "TaskState" in task)


def _body(raw, method):
    """One JSON object, or None: never a list, a scalar or a cut-off body.

    A write answered with nothing has told us nothing, which is an empty
    object; a read answered with nothing has not answered.
    """
    if raw is None or len(raw) > MAX_BODY:
        return None
    if not raw:
        return {} if method in ("POST", "PATCH") else None
    try:
        value = json.loads(raw)
    except (ValueError, RecursionError):
        return None
    return value if isinstance(value, dict) else None


def _drain(refused):
    """An error answer's body, or None when even that cannot be read."""
    try:
        return refused.read(MAX_BODY + 1)
    except (OSError, ValueError, http.client.HTTPException):
        return None
    finally:
        refused.close()


def _lowered(message):
    """Response headers under lower-cased names, which every reader uses."""
    items = message.items() if message is not None and hasattr(message, "items") else []
    return {str(name).lower(): str(value) for name, value in items}


def _names_authority(reference):
    try:
        return bool(urlsplit(reference).scheme) or reference.startswith("//")
    except ValueError:
        return True


def _authority(reference, scheme=""):
    """The scheme, host and port an http or https reference names, or None.

    None is anything this client never speaks to: another scheme, user
    information, no host, or an authority urlsplit cannot read. The host is
    compared without case, and an absent port is the scheme's default.
    """
    try:
        parts = urlsplit(reference)
        port = parts.port
    except ValueError:
        return None
    scheme = parts.scheme or scheme
    if scheme not in redfish_discovery.DEFAULT_PORTS or "@" in parts.netloc or not parts.hostname:
        return None
    return scheme, parts.hostname.lower(), redfish_discovery.DEFAULT_PORTS[scheme] if port is None else port


def _refused(doing, reference, scheme):
    """The line for a reference this client will not follow.

    It names the scheme, the host and the port only, so user information in
    the reference never reaches it.
    """
    try:
        parts = urlsplit(reference)
        port = parts.port
    except ValueError:
        return ControllerError("%s: refused a reference whose authority cannot be read" % doing)
    scheme = parts.scheme or scheme
    if "@" in parts.netloc:
        why = "it carries user information"
    elif scheme not in redfish_discovery.DEFAULT_PORTS:
        why = "only http and https are spoken"
    else:
        why = "it is not this controller's endpoint"
    if port is None:
        port = redfish_discovery.DEFAULT_PORTS.get(scheme, 0)
    return ControllerError("%s: refused %s://%s:%d because %s" % (
        doing, _printable(scheme, 16), _printable(parts.hostname or "", HOST_LIMIT), port, why))


def _unverified(failed):
    """Whether a transport failure is a certificate the declared trust refused."""
    reason = failed.reason if isinstance(failed, urllib.error.URLError) else failed
    return isinstance(reason, ssl.SSLCertVerificationError)


def _leaf(pem):
    """The first certificate of a PEM text and its DER, or None.

    ssl.PEM_cert_to_DER_cert decodes everything between the first header and
    the last footer, so over a chain it returns bytes that are no certificate
    at all; the first block is cut out before it is converted.
    """
    if not isinstance(pem, str):
        return None
    start = pem.find(PEM_BEGIN)
    end = pem.find(PEM_END, start) if start >= 0 else -1
    if end < 0:
        return None
    block = pem[start:end + len(PEM_END)]
    try:
        return block + "\n", ssl.PEM_cert_to_DER_cert(block)
    except ValueError:
        return None


def _privilege(doing, reference, status, body):
    """The line for a write the account's role may not make."""
    return _failure(doing, reference, status, body, "the account's role lacks the privilege to configure virtual media")


def _failure(doing, reference, status, body=None, detail="", transient=False, fault=None):
    """The line for an answer an operation cannot use."""
    if not detail and status == 200 and not isinstance(body, dict):
        detail = "the body is not a Redfish resource"
    line = "%s %s: HTTP %d" % (doing, _shown(reference), status)
    if detail:
        line += ", " + detail
    found = redfish_discovery.message_id(body)
    return ControllerError(line + (" (%s)" % found if found else ""), cause="privilege" if redfish_remote_ca.denied(status, body) else "request",
                           transient=transient, fault=fault or adapter_fault.from_status(status))


def _shown(reference):
    """The path of a reference, bounded and printable, for a failure line."""
    try:
        path = urlsplit(reference).path if isinstance(reference, str) else ""
    except ValueError:
        path = ""
    return _printable(path or "/", PATH_LIMIT)


def _printable(text, limit, keep=""):
    """Text cut to a bound, with anything but printable ASCII replaced."""
    return "".join(char if "!" <= char <= "~" or char in keep else "?" for char in str(text)[:limit])
