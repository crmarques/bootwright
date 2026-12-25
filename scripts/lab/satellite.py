"""A stand-in for Red Hat Satellite: it registers hosts, and gives them the packages that are on the DVD.

It answers the requests that `subscription-manager` of RHEL 9.8 makes. It checks the organization, the activation key and
the certificates of the hosts, and treats a host that it knows already as Satellite does. It is no proof for a real one:
content views, the settings of an activation key, and the time that a real one needs are missing.
"""

import base64
import datetime
import json
import mmap
import re
import socketserver
import ssl
import subprocess
import threading
import time
import traceback
import urllib.parse
import uuid
import zlib
from http.server import BaseHTTPRequestHandler, HTTPServer

import authority
from place import ACTIVATION_KEY, DVD, HOME, ORGANIZATION, SATELLITE

OID = "1.3.6.1.4.1.2312.9."  # of Red Hat, for the parts of an entitlement certificate
VIEW = "%s/Production/rhel" % ORGANIZATION  # organization, lifecycle environment, content view
REPOSITORIES = {"baseos": "BaseOS", "appstream": "AppStream"}
RELEASES = ["9", "9.8"]
OWNER = {"id": "1", "key": ORGANIZATION, "displayName": ORGANIZATION, "contentAccessMode": "org_environment"}
STATE, FAULT = HOME / "satellite.json", HOME / "run/fault"
LOCK = threading.Lock()
HOSTS = json.loads(STATE.read_text()) if STATE.exists() else {}  # by the id of the registration


class Refused(Exception):
    def __init__(self, status, text, **more):
        self.status, self.answer = status, {"displayMessage": text, "errors": [text], **more}


def fault(client):
    """What shall go wrong now for this client: one of `FAULTS`, or an empty text."""
    name, _, only = FAULT.read_text().partition(" ") if FAULT.exists() else ("", "", "")
    return name if only in ("", client) else ""


# --- The packages: read from the DVD where it lies ------------------------------------------------------------------

def contents(image):
    """Where each file lies in the image, and how long it is."""
    listed = subprocess.run(["xorriso", "-indev", str(image), "-find", "/", "-type", "f", "-exec", "report_lba", "--"],
                            capture_output=True, text=True, check=True).stdout
    found = re.finditer(r"^File data lba:\s*0 ,\s*(\d+) ,\s*\d+ ,\s*(\d+) , '(.*)'$", listed, re.M)
    return {one[3]: (int(one[1]) * 2048, int(one[2])) for one in found}


def package(path):
    """The place of a file by its address below /pulp/content/."""
    found = re.fullmatch(r"/pulp/content/%s/content/dist/rhel9/(%s)/x86_64/(\w+)/os/(.+)" % (
        re.escape(VIEW), "|".join(map(re.escape, RELEASES))), path)
    return FILES.get("/%s/%s" % (REPOSITORIES.get(found[2]), found[3])) if found else None


# --- The registrations ----------------------------------------------------------------------------------------------

def register(query, sent, wrong):
    if query.get("owner") != [ORGANIZATION]:
        raise Refused(404, "Couldn't find Organization '%s'." % "".join(query.get("owner", [])))
    if query.get("activation_keys") != [ACTIVATION_KEY]:
        raise Refused(404, "Couldn't find activation key '%s'" % "".join(query.get("activation_keys", [])))
    name, dmi = sent["name"], sent["facts"].get("dmi.system.uuid", "").lower()
    others = [host["name"] for host in HOSTS.values() if host["dmi"] == dmi and host["name"] != name]
    others += ["former." + name] * (wrong == "known-uuid")
    if others:
        raise Refused(422, "Validation failed: The DMI UUID of this host (%s) matches other registered hosts: %s" % (
            dmi, ", ".join(others)))
    # A host with the same name takes over the profile, and the certificate of the former one counts no more.
    for old in [key for key, host in HOSTS.items() if host["name"] == name]:
        print("    %s takes over the registration %s of the UUID %s" % (name, old, HOSTS[old]["dmi"]), flush=True)
        del HOSTS[old]
    key = str(uuid.uuid4())
    text, certificate, serial = authority.issue("satellite", "/O=%s/CN=%s" % (ORGANIZATION, key), [
        "extendedKeyUsage=clientAuth", "subjectAltName=URI:CN=" + name])
    HOSTS[key] = {"name": name, "dmi": dmi, "facts": sent["facts"], "release": "", "overrides": [],
                  "identity": {"key": text, "cert": certificate, "serial": {"serial": serial}},
                  "entitlement": entitle(wrong)}
    print("    registered %s with the UUID %s as %s" % (name, dmi, key), flush=True)
    return key


def entitle(wrong):
    """The certificate that opens the packages. Its second block names the repositories."""
    content = [{"id": str(number), "type": "yum", "name": "Red Hat Enterprise Linux 9 for x86_64 - %s (RPMs)" % folder,
                "label": "rhel-9-for-x86_64-%s-rpms" % name, "vendor": "Red Hat",
                "path": "/%s/content/dist/rhel9/$releasever/x86_64/%s/os" % (VIEW, name),
                "gpg_url": "file:///etc/pki/rpm-gpg/RPM-GPG-KEY-redhat-release", "enabled": True, "metadata_expire": 1,
                "required_tags": [], "arches": ["x86_64"]} for number, (name, folder) in enumerate(REPOSITORIES.items(), 1)
               if wrong != "no-repositories"]
    data = {"consumer": "", "quantity": 1, "order": {}, "pool": {},
            "subscription": {"sku": "content_access", "name": "Content Access"},
            "products": [{"id": "content_access", "name": "Content Access", "version": "", "content": content}]}
    key, certificate, serial = authority.issue("satellite", "/O=%s/CN=content_access" % ORGANIZATION, [
        "extendedKeyUsage=clientAuth", OID + "6=ASN1:UTF8String:3.4", OID + "8=ASN1:UTF8String:OrgLevel"])
    text = base64.encodebytes(zlib.compress(json.dumps(data).encode())).decode()
    certificate += "-----BEGIN ENTITLEMENT DATA-----\n%s-----END ENTITLEMENT DATA-----\n" % text
    return {"key": key, "cert": certificate, "serial": {"serial": serial, "id": serial},
            "changed": time.strftime("%Y-%m-%dT%H:%M:%S+0000", time.gmtime())}


def shown(key):
    host = HOSTS[key]
    return {"id": key, "uuid": key, "name": host["name"], "username": None, "entitlementStatus": "disabled",
            "serviceLevel": "", "role": "", "usage": "", "addOns": [], "releaseVer": {"releaseVer": host["release"]},
            "owner": OWNER,
            "environment": {"id": "1", "name": "Production/rhel"}, "environments": [{"id": "1", "name": "Production/rhel"}],
            "facts": host["facts"], "type": {"id": "1", "label": "system", "manifest": False}, "autoheal": False,
            "installedProducts": [], "capabilities": [], "idCert": host["identity"]}


def answer(method, path, query, sent, caller, wrong):
    """The answer to one request below /rhsm. `caller` is the registration that the certificate of the client names."""
    if path in ("/", ""):
        names = ("consumers", "owners", "environments", "content_overrides", "available_releases", "status")
        return [{"rel": name, "href": "/" + name} for name in names]
    if path == "/status":
        now = datetime.datetime.now(datetime.timezone.utc)
        return {"result": True, "version": "4.6.3", "standalone": True, "timeUTC": now.strftime("%Y-%m-%dT%H:%M:%S+0000"),
                "managerCapabilities": ["org_level_content_access", "syspurpose", "multi_environment", "combined_reporting"]}
    if method == "POST" and path == "/consumers":
        return shown(register(query, sent, wrong))
    found = re.fullmatch(r"/consumers/([^/]+)(/.+)?", path)
    if not found:
        if re.fullmatch(r"/owners/[^/]+/(pools|servicelevels|environments|system_purpose)|/pools", path):
            return {} if path.endswith("system_purpose") else []
        raise Refused(404, "Runtime Error Could not find resource for full path: %s" % path)
    key, more = found[1], found[2] or ""
    if caller != key:
        raise Refused(401, "Invalid credentials.")
    if key not in HOSTS:
        raise Refused(410, "Unit %s has been deleted" % key, deletedId=key)
    host = HOSTS[key]
    if method == "DELETE" and not more:
        del HOSTS[key]
        print("    unregistered %s with the UUID %s" % (host["name"], host["dmi"]), flush=True)
        return None
    if method == "PUT" and not more:
        host["facts"] = sent.get("facts") or host["facts"]
        if "releaseVer" in sent:
            host["release"] = sent["releaseVer"] or ""
        return None
    if more == "/content_overrides":
        if method != "GET":
            changed = [(one["contentLabel"], one["name"]) for one in sent]
            host["overrides"] = [one for one in host["overrides"] if (one["contentLabel"], one["name"]) not in changed]
            host["overrides"] += sent if method == "PUT" else []
        return host["overrides"]
    if more == "/accessible_content":
        return {"lastUpdate": host["entitlement"]["changed"],
                "contentListing": {str(host["entitlement"]["serial"]["serial"]): [host["entitlement"]["cert"]]}}
    if method == "PUT" and more in ("/packages", "/profiles", "/certificates"):
        return {}
    known = {"": lambda: shown(key), "/owner": lambda: OWNER, "/release": lambda: {"releaseVer": host["release"]},
             "/available_releases": lambda: RELEASES, "/entitlements": lambda: [], "/guestids": lambda: [],
             "/certificates": lambda: [host["entitlement"]],
             "/certificates/serials": lambda: [host["entitlement"]["serial"]],
             "/compliance": lambda: {"status": "disabled", "compliant": True, "reasons": [], "compliantUntil": None,
                                     "nonCompliantProducts": [], **dict.fromkeys(
                                         ("compliantProducts", "partiallyCompliantProducts", "partialStacks"), {})},
             "/purpose_compliance": lambda: {"status": "disabled", "compliant": True, "reasons": {}}}
    if method == "GET" and more in known:
        return known[more]()
    raise Refused(404, "Runtime Error Could not find resource for full path: %s" % path)


# --- The server -----------------------------------------------------------------------------------------------------

class Handler(BaseHTTPRequestHandler):
    protocol_version, server_version, sys_version = "HTTP/1.1", "Apache", ""

    def setup(self):
        self.request.do_handshake()
        super().setup()
        names = dict(pair for part in (self.request.getpeercert() or {}).get("subject", ()) for pair in part)
        self.caller = names.get("commonName")

    def handle_any(self):
        path, _, query = self.path.partition("?")
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        try:
            if path.startswith("/pulp/content/"):
                return self.give(path)
            if not path.startswith("/rhsm"):
                raise Refused(404, "Not found")
            with LOCK:
                found = answer(self.command, urllib.parse.unquote(path[5:]).rstrip("/") or "/", urllib.parse.parse_qs(query),
                               json.loads(body) if body else {}, self.caller, fault(self.client_address[0]))
                STATE.write_text(json.dumps(HOSTS, indent=1))
            status = 204 if found is None else 200
        except Refused as error:
            status, found = error.status, error.answer
        except Exception as error:
            traceback.print_exc()
            status, found = 500, {"displayMessage": "Runtime Error %s" % error, "errors": [str(error)]}
        text = b"" if found is None else json.dumps(found).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(text)))
        self.end_headers()
        self.wfile.write(text)

    do_GET = do_POST = do_PUT = do_DELETE = do_HEAD = handle_any

    def give(self, path):
        if self.caller != "content_access":
            raise Refused(403, "no entitlement certificate")
        place, wrong = package(urllib.parse.unquote(path)), fault(self.client_address[0])
        missing = {"no-metadata": "/repomd.xml", "no-package": "/chrony-"}.get(wrong)
        if not place or missing and missing in path:
            raise Refused(404, "Not found")
        start, length = place
        wanted = re.fullmatch(r"bytes=(\d+)-(\d*)", self.headers.get("Range") or "")
        first, last = 0, length - 1
        if wanted:
            first, last = int(wanted[1]), min(int(wanted[2] or last), last)
        self.send_response(206 if wanted else 200)
        self.send_header("Content-Length", str(last - first + 1))
        self.send_header("Accept-Ranges", "bytes")
        if wanted:
            self.send_header("Content-Range", "bytes %d-%d/%d" % (first, last, length))
        self.end_headers()
        if self.command != "HEAD":
            for at in range(start + first, start + last + 1, 1 << 20):
                self.wfile.write(IMAGE[at:min(at + (1 << 20), start + last + 1)])

    def log_message(self, form, *values):
        print("%s %s %s %s" % (time.strftime("%H:%M:%S"), self.client_address[0], self.caller or "-", form % values),
              flush=True)


class Server(socketserver.ThreadingMixIn, HTTPServer):
    daemon_threads = True
    request_queue_size = 64

    def handle_error(self, request, client_address):
        print("%s %s the connection broke" % (time.strftime("%H:%M:%S"), client_address[0]), flush=True)


if __name__ == "__main__":
    FILES = contents(DVD)
    with open(DVD, "rb") as stream:
        IMAGE = mmap.mmap(stream.fileno(), 0, access=mmap.ACCESS_READ)
    key, certificate = authority.server("satellite", "satellite")
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(certificate, key)
    context.load_verify_locations(authority.authority("satellite")[1])
    context.verify_mode = ssl.CERT_OPTIONAL
    server = Server((SATELLITE, 443), Handler)
    server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    print("%d files of the DVD" % len(FILES), flush=True)
    server.serve_forever()
