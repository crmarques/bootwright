"""Verified, bounded acquisition for the owned DVD and IBM Ceph repositories."""

from __future__ import annotations

# Exact type identity is the validation here: a bool is not an int and a capability object is never a subclass.
# pylint: disable=unidiomatic-typecheck

import io
import socket
import hashlib
import http.client
import configparser
import contextlib
import bz2
import gzip
import ipaddress
import os
from pathlib import Path, PurePosixPath
import re
import ssl
import stat
import time
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET

from ansible_collections.bootwright.core.plugins.module_utils import (
    ceph_native, native_resolution, package_tree, private_files, tls_trust, transport_faults,
)

IBM_BASE = "https://public.dhe.ibm.com/ibmdl/export/pub/storage/ceph/9/rhel9/x86_64"
PROVIDER_ROOTS = {"cephadm", "ceph-common", "cephadm-ansible", "nfs-ganesha", "ibm-storage-ceph-license"}
TREE_SOURCE = {"host", "profile", "media", "mediaSHA256", "mediaSize", "publicationPath", "url", "certificateRef"}
SUBSCRIPTION_SOURCE = {"host", "profile", "certificateRef", "subscription"}
REDHAT_REPO = "/etc/yum.repos.d/redhat.repo"
ENTITLEMENT_DIRECTORY = "/etc/pki/entitlement"
ENTITLEMENT_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,254}")
DNS_LABEL = re.compile(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?")

NAMESPACE = "{http://linux.duke.edu/metadata/repo}"
METADATA_TYPES = {"primary", "filelists", "modules", "group", "group_gz", "updateinfo", "other"}
# A subscription repository serves every package of its release since GA: one
# full-history EL9 BaseOS primary member is 155 MiB stored and 1.12 GiB open,
# its AppStream filelists 1.62 GiB open, and the pair 3.4 GiB open in all.
METADATA_MEMBER_BYTES = 1 << 30
METADATA_OPEN_MEMBER_BYTES = 4 << 30
METADATA_OPEN_BYTES = 16 << 30
# Every createrepo comps member names its external DTD; only that exact prolog is admitted.
COMPS_PROLOG = re.compile(rb"""\A(?:<\?xml\s{1,8}version=(["'])1\.0\1(?:\s{1,8}encoding=(["'])(?i:UTF-8)\2)?"""
                          rb"""(?:\s{1,8}standalone=(["'])(?:yes|no)\3)?\s{0,8}\?>)?"""
                          rb"""\s{0,64}<!DOCTYPE\s{1,64}comps\s{1,64}PUBLIC\s{1,64}"""
                          rb"""(?:"[ \r\na-zA-Z0-9'()+,./:=?;!*#@$_%-]{0,128}"|'[ \r\na-zA-Z0-9()+,./:=?;!*#@$_%-]{0,128}')"""
                          rb"""\s{1,64}(?:"comps\.dtd"|'comps\.dtd')\s{0,64}>""")


class MetadataEncoding:
    """Keep declaration scanning ASCII-visible without buffering an XML header."""

    def __init__(self):
        self.prefix = b""
        self.started = False
        self.declaration = False
        self.previous = b""
        self.pending = b""
        self.state = "name"
        self.quote = b""
        self.value = b""

    def feed(self, block, final=False):
        ceph_native.require(b"\x00" not in block, "packages")
        if not self.started:
            needed = 9 - len(self.prefix)
            self.prefix += block[:needed]
            block = block[needed:]
            if len(self.prefix) < 9 and not final:
                return
            forbidden = (b"\xff\xfe", b"\xfe\xff", b"+/v8", b"+/v9", b"+/v+", b"+/v/",
                         b"\xf7\x64\x4c", b"\xdd\x73\x66\x73", b"\x0e\xfe\xff", b"\xfb\xee\x28", b"\x84\x31\x95\x33")
            ceph_native.require(not self.prefix.startswith(forbidden), "packages")
            prefix = self.prefix.removeprefix(b"\xef\xbb\xbf")
            self.declaration = prefix.startswith(b"<?xml") and prefix[5:6] in (b" ", b"\t", b"\r", b"\n")
            self.started = True
            block = prefix[5:] + block
        if not self.declaration:
            return
        end = (self.previous + block).find(b"?>")
        offset = len(self.previous)
        self.previous = block[-1:]
        if end >= 0:
            block = block[:max(0, end - offset)]
            self.declaration = False
        self.scan(block)

    def scan(self, block):
        block = self.pending + block
        self.pending = b""
        while block:
            if self.state == "name":
                index = block.find(b"encoding")
                if index < 0:
                    self.pending = block[-7:]
                    return
                block = block[index + 8:]
                self.state = "equals"
            elif self.state in ("equals", "quote"):
                block = block.lstrip(b" \t\r\n")
                if not block:
                    return
                if self.state == "equals" and block[:1] == b"=":
                    self.state = "quote"
                elif self.state == "quote" and block[:1] in (b"'", b'"'):
                    self.quote, self.value, self.state = block[:1], b"", "value"
                else:
                    self.state = "name"
                    continue
                block = block[1:]
            else:
                end = block.find(self.quote)
                value = block if end < 0 else block[:end]
                ceph_native.require(len(self.value) + len(value) <= 8, "packages")
                self.value += value.upper()
                allowed = (b"UTF-8", b"US-ASCII")
                ceph_native.require(any(candidate.startswith(self.value) for candidate in allowed), "packages")
                if end < 0:
                    return
                ceph_native.require(self.value in allowed, "packages")
                block, self.state = block[end + 1:], "name"


def source_for(request, host):
    ceph_native.validate_scope(request)
    package = request.get("packages")
    ceph_native.require(isinstance(package, dict) and {"version", "licenseAccepted", "sources", "repositoryProxy", "signers"} <= set(package)
                        <= {"version", "licenseAccepted", "sources", "repositoryProxy", "signers", "packageRepositoryTrustBundleRef", "repositoryProxyCredentialsRef", "repositoryProxyTrustBundleRef"}, "packages")
    ceph_native.require(package["version"] == "ceph-packages-v1" and package["licenseAccepted"] is True, "packages")
    ceph_native.require("packageRepositoryTrustBundleRef" not in package or ceph_native.named(package["packageRepositoryTrustBundleRef"]), "packages")
    ceph_native.package_proxy_material(package)
    sources = package["sources"]
    ceph_native.require(isinstance(sources, list) and len(sources) == len(request["hosts"]), "packages")
    names = []
    selected = None
    for source in sources:
        ceph_native.require(isinstance(source, dict) and set(source) in (TREE_SOURCE, SUBSCRIPTION_SOURCE), "packages")
        for field in ("host", "profile", "certificateRef"):
            ceph_native.require(ceph_native.named(source[field]), "packages")
        if set(source) == SUBSCRIPTION_SOURCE:
            subscription_source(source["subscription"])
        else:
            tree_source(source)
        names.append(source["host"])
        if source["host"] == host:
            selected = source
    ceph_native.require(names == sorted(h["name"] for h in request["hosts"]) and selected is not None, "packages")
    return selected


def tree_source(source):
    ceph_native.require(isinstance(source["media"], str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,254}\.iso", source["media"]) is not None,
                        "packages")
    ceph_native.require(ceph_native.digest(source["mediaSHA256"]) and type(source["mediaSize"]) is int and 0 < source["mediaSize"] <= 64 << 30, "packages")
    safe_url(source["url"])
    suffix = package_tree.owned_suffix(source["profile"], urllib.parse.urlsplit(source["url"]).path)
    ceph_native.require(bool(suffix) and isinstance(source["publicationPath"], str)
                        and source["publicationPath"].startswith("/var/lib/bootwright-hosted/")
                        and source["publicationPath"].endswith("/public" + suffix) and len(source["publicationPath"]) <= 1024,
                        "packages")


def subscription_source(satellite):
    ceph_native.require(isinstance(satellite, dict) and set(satellite) == {"hostname", "contentBaseURL"}, "packages")
    ceph_native.require(satellite_host(satellite["hostname"]), "packages")
    content = satellite["contentBaseURL"]
    safe_url(content)
    ceph_native.require("?" not in content and "#" not in content and "@" not in urllib.parse.urlsplit(content).netloc, "packages")


def satellite_host(value):
    if not isinstance(value, str) or not 0 < len(value) <= 253:
        return False
    try:
        ipaddress.ip_address(value)
        return True
    except ValueError:
        return all(DNS_LABEL.fullmatch(label) is not None for label in value.split("."))


def read_redhat_repo():
    import dnf
    import dnf.conf
    import dnf.rpm

    conf = dnf.conf.Conf()
    conf.config_file_path = REDHAT_REPO
    conf.reposdir = []
    conf.substitutions.update_from_etc("/")
    if "releasever" not in conf.substitutions:
        conf.substitutions["releasever"] = dnf.rpm.detect_releasever("/")
    base = dnf.Base(conf)
    base.read_all_repos()
    return [{"enabled": bool(repo.enabled), "baseurl": list(repo.baseurl), "sslverify": bool(repo.sslverify),
             "sslclientcert": repo.sslclientcert, "sslclientkey": repo.sslclientkey} for repo in base.repos.values() if repo.repofile == REDHAT_REPO]


def protected(info, kind):
    return kind(info.st_mode) and info.st_uid == 0 and not info.st_mode & 0o022


def entitlement_file(path, inspect):
    if not isinstance(path, str) or os.path.dirname(path) != ENTITLEMENT_DIRECTORY or ENTITLEMENT_NAME.fullmatch(os.path.basename(path)) is None:
        return False
    try:
        return protected(inspect(ENTITLEMENT_DIRECTORY), stat.S_ISDIR) and protected(inspect(path), stat.S_ISREG)
    except OSError:
        return False


def subscription_repositories(records, content, inspect):
    prefix = content.rstrip("/") + "/"
    selected = {"baseos": [], "appstream": []}
    for record in records:
        urls = list(record["baseurl"])
        if record["enabled"] is not True or record["sslverify"] is not True or len(urls) != 1 or not isinstance(urls[0], str):
            continue
        url = urls[0].rstrip("/")
        if not url.startswith(prefix) or not entitlement_file(record["sslclientcert"], inspect) or not entitlement_file(record["sslclientkey"], inspect):
            continue
        try:
            safe_url(url)
        except ceph_native.Refusal:
            continue
        for kind, found in selected.items():
            if urllib.parse.urlsplit(url).path.endswith("/" + kind + "/os"):
                found.append({"url": url, "certificate": record["sslclientcert"], "key": record["sslclientkey"]})
    ceph_native.require(all(len(found) == 1 for found in selected.values()), "packages")
    return {kind: found[0] for kind, found in selected.items()}


def safe_url(value):
    return ceph_native.package_url(value)


def child_url(base, relative):
    ceph_native.require(isinstance(relative, str) and relative and not relative.startswith("/") and not urllib.parse.urlsplit(relative).scheme, "packages")
    value = safe_url(base.rstrip("/") + "/" + relative)
    ceph_native.require(value.startswith(base.rstrip("/") + "/"), "packages")
    return value


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise ceph_native.Refusal("packages")


TRANSPORT_ATTEMPTS = 3
TRANSPORT_PAUSE = 2
TRANSPORT_FAULTS = transport_faults.FAULTS
TRANSPORT_LOSS = TRANSPORT_FAULTS + (urllib.error.URLError, OSError)


def transport_loss(error):
    """Only a connection lost in transport is retried, as transport_faults classifies it; TLS verification, HTTP status and content refusals are not."""
    return transport_faults.lost(error)


class AcquisitionLoss(Exception):
    """A selected artifact whose connection was lost in transport after its bounded attempts; it names only the artifact and the cause."""

    def __init__(self, artifact, cause):
        super().__init__(artifact)
        self.artifact, self.cause = artifact, cause


@contextlib.contextmanager
def artifact(coordinate):
    """Name the selected artifact of a lost connection, keeping the original exception as its cause and its traceback as its site."""
    try:
        yield
    except TRANSPORT_LOSS as error:
        if not transport_loss(error):
            raise
        raise AcquisitionLoss(coordinate, str(error)).with_traceback(error.__traceback__) from error


SATELLITE_ENTITLEMENT_ALERTS = frozenset((
    "SSLV3_ALERT_BAD_CERTIFICATE", "SSLV3_ALERT_CERTIFICATE_EXPIRED", "SSLV3_ALERT_CERTIFICATE_REVOKED",
    "SSLV3_ALERT_UNSUPPORTED_CERTIFICATE", "TLSV1_ALERT_UNKNOWN_CA", "TLSV13_ALERT_CERTIFICATE_REQUIRED",
))


class RepositoryTrustFailure(Exception):
    """A package repository connection its TLS anchor did not verify; the message names only the repository and the anchor."""


class OriginStream(io.RawIOBase):
    """Origin TLS records carried inside the verified proxy TLS stream."""

    def __init__(self, outer, context, host):
        super().__init__()
        self.outer = outer
        self.incoming, self.outgoing = ssl.MemoryBIO(), ssl.MemoryBIO()
        self.origin = context.wrap_bio(self.incoming, self.outgoing, server_hostname=host)
        self.exchange(self.origin.do_handshake)

    def exchange(self, operation, *args):
        while True:
            try:
                result = operation(*args)
            except ssl.SSLWantReadError:
                self.flush_records()
                block = self.outer.recv(16384)
                if block:
                    self.incoming.write(block)
                else:
                    self.incoming.write_eof()
            else:
                self.flush_records()
                return result

    def flush_records(self):
        while self.outgoing.pending:
            self.outer.sendall(self.outgoing.read())

    def readable(self):
        return True

    def readinto(self, buffer):
        return self.exchange(self.origin.read, len(buffer), buffer)

    def close(self):
        self.outer.close()
        super().close()


class OriginSocket:
    """One HTTP request. The response file takes custody of the tunnel."""

    def __init__(self, stream):
        self.stream = stream
        self.borrowed = False

    def sendall(self, data):
        pending = memoryview(data)
        while pending:
            written = self.stream.exchange(self.stream.origin.write, pending)
            pending = pending[written:]

    def makefile(self, mode):
        ceph_native.require(mode == "rb" and not self.borrowed, "packages")
        self.borrowed = True
        return io.BufferedReader(self.stream)

    def close(self):
        if not self.borrowed:
            self.stream.close()


class SecureTunnel(http.client.HTTPSConnection):
    def __init__(self, host, port, proxy, proxy_context, authorization, **options):
        super().__init__(host, port, **options)
        self.proxy = proxy
        self.proxy_context = proxy_context
        self.authorization = authorization

    def connect(self):
        endpoint = self.proxy.hostname, self.proxy.port or 443
        raw = socket.create_connection(endpoint, self.timeout)
        try:
            outer = self.proxy_context.wrap_socket(raw, server_hostname=self.proxy.hostname)
        except BaseException:
            raw.close()
            raise
        try:
            host = "[" + self.host + "]" if ":" in self.host else self.host
            target = host + ":" + str(self.port)
            headers = ["CONNECT " + target + " HTTP/1.1", "Host: " + target]
            if self.authorization:
                headers.append("Proxy-Authorization: Basic " + self.authorization)
            outer.sendall(("\r\n".join(headers) + "\r\n\r\n").encode("ascii"))
            # Never echo the proxy's status text or challenge headers.
            head = bytearray()
            deadline = time.monotonic() + self.timeout
            while not head.endswith(b"\r\n\r\n"):
                remaining = deadline - time.monotonic()
                if len(head) >= 16384 or remaining <= 0:
                    raise OSError("invalid proxy response")
                outer.settimeout(remaining)
                chunk = outer.recv(1024)
                if not chunk:
                    raise OSError("incomplete proxy response")
                head.extend(chunk)
            if len(head) > 16384 or not re.match(rb"HTTP/1\.[01] 200[ \r]", head) or head.find(b"\r\n\r\n") != len(head) - 4:
                raise OSError("proxy refused CONNECT")
            outer.settimeout(self.timeout)
            self.sock = OriginSocket(OriginStream(outer, self._context, self.host))
        except BaseException:
            outer.close()
            raise


class RepositoryHTTPS(urllib.request.HTTPSHandler):
    """Separate proxy and repository trust. No ambient proxy bypass."""

    def __init__(self, proxy, context, private=None):
        super().__init__(context=context)
        self.proxy = ceph_native.package_proxy(proxy, secure=True)
        private = private or {}
        ceph_native.require(not private or self.proxy and self.proxy.scheme == "https", "material")
        if self.proxy and self.proxy.scheme == "https":
            self.authorization = private.get("packageProxyAuth")
            if "packageProxyAuth" in private:
                ceph_native.require(isinstance(self.authorization, str) and len(self.authorization) <= 5500
                                    and re.fullmatch(r"[a-zA-Z0-9+/]+={0,2}", self.authorization), "material")
            self.proxy_context = (tls_trust.context(private["packageProxyCA"])[0] if "packageProxyCA" in private
                                  else ssl.create_default_context())
            self.proxy_context.minimum_version = ssl.TLSVersion.TLSv1_2

    def connection(self, authority, **options):
        target = urllib.parse.urlsplit("https://" + authority)
        if self.proxy.scheme == "https":
            return SecureTunnel(target.hostname, target.port or 443, self.proxy, self.proxy_context, self.authorization, **options)
        connection = http.client.HTTPSConnection(self.proxy.hostname, self.proxy.port or 80, **options)
        connection.set_tunnel(target.hostname, target.port or 443)
        return connection

    def https_open(self, req):
        if self.proxy is None:
            return super().https_open(req)
        return self.do_open(self.connection, req, context=self._context)


class Acquisition:
    """Never use ambient proxies, redirect credentials or unverified HTTPS."""

    def __init__(self, source, certificate, budget=1800, *, repository, trust=None, trust_ref=None, proxy="", proxy_private=None, reader=read_redhat_repo,
                 inspect=os.lstat):
        ceph_native.require(isinstance(certificate, str) and 0 < len(certificate.encode()) <= 1 << 20, "material")
        ceph_native.package_proxy(proxy, secure=True)
        self.repository_base = safe_url(repository).rstrip("/")
        self.source = source
        self.deadline = time.monotonic() + budget
        self.total = 0
        self.expanded = 0
        local, _certificate = tls_trust.context(certificate)
        local.minimum_version = ssl.TLSVersion.TLSv1_2
        self.local = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(), urllib.request.HTTPSHandler(context=local))
        self.certificate, self.reader, self.inspect, self.satellite = certificate, reader, inspect, None
        public = ssl.create_default_context()
        public.minimum_version = ssl.TLSVersion.TLSv1_2
        self.public = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(), RepositoryHTTPS(proxy, public, proxy_private))
        ceph_native.require((trust is None) == (trust_ref is None), "material")
        if trust is None:
            self.repository_opener = self.public
            self.anchor = "the host trust store"
            return
        ceph_native.require(isinstance(trust, str) and 0 < len(trust.encode()) <= 1 << 20 and ceph_native.named(trust_ref), "material")
        try:
            bundle, _certificate = tls_trust.context(trust)
        except (ssl.SSLError, ValueError, TypeError):
            raise ceph_native.Refusal("material") from None
        bundle.minimum_version = ssl.TLSVersion.TLSv1_2
        self.repository_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(), RepositoryHTTPS(proxy, bundle, proxy_private))
        self.anchor = "trust bundle Secret " + trust_ref

    def stream(self, url, output, limit, expected=None, size=None):
        safe_url(url)
        if "subscription" in self.source:
            opener, origin = self.satellite_route(url)
        else:
            opener, origin = self.route(url)
        start, total, attempt = output.tell(), self.total, 1
        while True:
            try:
                return self.attempt(url, opener, origin, output, limit, expected, size)
            except TRANSPORT_LOSS as error:
                pause = TRANSPORT_PAUSE * attempt
                if attempt >= TRANSPORT_ATTEMPTS or not transport_loss(error) or self.deadline - time.monotonic() <= pause:
                    raise
            output.seek(start)
            output.truncate()
            self.total = total
            time.sleep(pause)
            attempt += 1

    def route(self, url):
        prefix = self.source["url"].rstrip("/") + "/"
        ceph_native.require(url.startswith(prefix) or url.startswith(self.repository_base + "/"), "packages")
        if url.startswith(prefix):
            return self.local, None
        return self.repository_opener, ("the package repository " + self.repository_base, self.anchor)

    def satellite_route(self, url):
        satellite = self.source["subscription"]
        content = satellite["contentBaseURL"].rstrip("/")
        ceph_native.require(url.startswith(content + "/") or url.startswith(self.repository_base + "/"), "packages")
        if url.startswith(self.repository_base + "/"):
            return self.repository_opener, ("the package repository " + self.repository_base, self.anchor)
        for repository in self.satellite_repositories().values():
            if url.startswith(repository["url"] + "/"):
                origin = "the Satellite " + satellite["hostname"] + " content root " + content
                return repository["opener"], (origin, "CA bundle Secret " + self.source["certificateRef"])
        raise ceph_native.Refusal("package-source-moved")

    def satellite_repositories(self):
        if self.satellite is None:
            try:
                records = self.reader()
            except Exception:
                raise ceph_native.Refusal("packages") from None
            ceph_native.require(isinstance(records, list), "packages")
            selected = subscription_repositories(records, self.source["subscription"]["contentBaseURL"], self.inspect)
            for repository in selected.values():
                repository["opener"] = self.satellite_opener(repository)
            self.satellite = selected
        return self.satellite

    def satellite_opener(self, repository):
        context, _certificate = tls_trust.context(self.certificate)
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        try:
            context.load_cert_chain(repository["certificate"], repository["key"])
        except (ssl.SSLError, OSError):
            raise ceph_native.Refusal("packages") from None
        return urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(), urllib.request.HTTPSHandler(context=context))

    def attempt(self, url, opener, origin, output, limit, expected, size):
        remaining = self.deadline - time.monotonic()
        ceph_native.require(remaining > 0, "package-timeout")
        request = urllib.request.Request(url, headers={"Accept-Encoding": "identity"})
        hasher, count = hashlib.sha256(), 0
        with self.open(opener, request, min(60, remaining), origin) as response:
            ceph_native.require(response.status == 200 and response.geturl() == url, "packages")
            ceph_native.require(response.headers.get("Content-Encoding", "identity") == "identity", "packages")
            while True:
                ceph_native.require(time.monotonic() < self.deadline, "package-timeout")
                block = response.read(1 << 20)
                if not block:
                    break
                count += len(block)
                self.total += len(block)
                ceph_native.require(count <= limit and self.total <= 4 << 30, "package-limit")
                hasher.update(block)
                output.write(block)
        ceph_native.require(count > 0 and (size is None or count == size) and (expected is None or hasher.hexdigest() == expected), "packages")
        return hasher.hexdigest()

    def open(self, opener, request, timeout, origin=None):
        if origin is None:
            return opener.open(request, timeout=timeout)
        try:
            return opener.open(request, timeout=timeout)
        except (urllib.error.URLError, ssl.SSLError) as failure:
            error = failure.reason if isinstance(failure, urllib.error.URLError) else failure
            if isinstance(error, ssl.SSLCertVerificationError):
                refused = RepositoryTrustFailure("TLS verification of " + origin[0] + " failed against " + origin[1])
            elif not origin[0].startswith("the Satellite "):
                raise
            elif isinstance(error, ssl.SSLError) and getattr(error, "reason", None) in SATELLITE_ENTITLEMENT_ALERTS:
                refused = ceph_native.NativeFailure("packages", origin[0],
                                                    "the Satellite refused the host entitlement certificate during TLS authentication")
            elif isinstance(failure, urllib.error.HTTPError) and failure.code in (401, 403):
                failure.close()
                refused = ceph_native.NativeFailure("packages", origin[0],
                                                    "the Satellite denied access to the selected repository (HTTP %d)" % failure.code)
            else:
                raise
        raise refused

    def bytes(self, url, limit):
        import io

        output = io.BytesIO()
        self.stream(url, output, limit)
        return output.getvalue()

    def file(self, url, path, limit, expected=None, size=None):
        descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
        with os.fdopen(descriptor, "wb") as output:
            return self.stream(url, output, limit, expected, size)

    def repository(self, scratch, identifier, base, signer):
        with artifact("repository metadata " + identifier):
            return self.metadata(scratch, identifier, base, signer)

    def metadata(self, scratch, identifier, base, signer):
        data = self.bytes(child_url(base, "repodata/repomd.xml"), 1 << 20)
        ceph_native.require(b"<!DOCTYPE" not in data.upper() and b"<!ENTITY" not in data.upper(), "packages")
        MetadataEncoding().feed(data, final=True)
        tree = ET.fromstring(data)
        ceph_native.require(tree.tag == NAMESPACE + "repomd", "packages")
        records = tree.findall(NAMESPACE + "data")
        ceph_native.require(0 < len(records) <= 32, "packages")
        path = Path(scratch, "repositories", identifier)
        path.mkdir(parents=True, mode=0o700)
        (path / "repodata").mkdir(mode=0o700)
        private_files.write(str(path / "repodata" / "repomd.xml"), data)
        seen, types = set(), set()
        for record in records:
            kind = record.get("type")
            if kind not in METADATA_TYPES:
                continue
            ceph_native.require(kind not in types, "packages")
            types.add(kind)
            checksum, location, size = (record.find(NAMESPACE + name) for name in ("checksum", "location", "size"))
            ceph_native.require(checksum is not None and location is not None and size is not None, "packages")
            checksum = checksum.text if checksum.get("type") == "sha256" else None
            relative = location.get("href")
            ceph_native.require(ceph_native.digest(checksum) and isinstance(size.text, str) and re.fullmatch(r"[0-9]{1,12}", size.text) is not None, "packages")
            count = int(size.text)
            ceph_native.require(0 < count <= METADATA_MEMBER_BYTES and isinstance(relative, str)
                                and re.fullmatch(r"repodata/[A-Za-z0-9_.-]{1,240}", relative) is not None and relative not in seen, "packages")
            seen.add(relative)
            member = str(path / PurePosixPath(relative))
            self.file(child_url(base, relative), member, METADATA_MEMBER_BYTES, checksum, count)
            self.metadata_member(member, record, checksum, count)
        ceph_native.require({"primary", "filelists"} <= types, "packages")
        return {"id": identifier, "baseURL": base, "localPath": str(path), "metadataSHA256": hashlib.sha256(data).hexdigest(), "signer": signer}

    def metadata_member(self, path, record, checksum, size):
        opener = open
        # The fixed provider profile accepts codecs with bounded decoder windows.
        # XZ can request an attacker-sized dictionary before emitting any output.
        for suffix, decoder in ((".gz", gzip.open), (".bz2", bz2.open)):
            if path.endswith(suffix):
                opener = decoder
                break
        if opener is not open:
            expected = record.find(NAMESPACE + "open-checksum")
            expanded = record.find(NAMESPACE + "open-size")
            ceph_native.require(expected is not None and expanded is not None and expected.get("type") == "sha256" and ceph_native.digest(expected.text)
                                and re.fullmatch(r"[0-9]{1,12}", expanded.text or "") is not None, "packages")
            checksum, size = expected.text, int(expanded.text)
        else:
            ceph_native.require(path.endswith((".xml", ".yaml")), "packages")
        ceph_native.require(0 < size <= METADATA_OPEN_MEMBER_BYTES and self.expanded + size <= METADATA_OPEN_BYTES, "package-limit")
        count, digest, tail = 0, hashlib.sha256(), b""
        encoding = MetadataEncoding()
        with opener(path, "rb") as source:
            while True:
                ceph_native.require(time.monotonic() < self.deadline, "package-timeout")
                block = source.read(1 << 20)
                if not block:
                    break
                encoding.feed(block)
                visible = block
                if count == 0 and record.get("type") in ("group", "group_gz"):
                    prolog = COMPS_PROLOG.match(block)
                    visible = block[prolog.end():] if prolog else block
                count += len(block)
                ceph_native.require(count <= size, "package-limit")
                scanned = (tail + visible).upper()
                ceph_native.require(b"<!DOCTYPE" not in scanned and b"<!ENTITY" not in scanned, "packages")
                tail = scanned[-16:]
                digest.update(block)
        encoding.feed(b"", final=True)
        ceph_native.require(count == size and digest.hexdigest() == checksum, "packages")
        self.expanded += count

    def repositories(self, scratch):
        if "subscription" in self.source:
            satellite = self.satellite_repositories()
            return [
                self.repository(scratch, "rhel-baseos", satellite["baseos"]["url"], native_resolution.PLATFORM_SIGNER),
                self.repository(scratch, "rhel-appstream", satellite["appstream"]["url"], native_resolution.PLATFORM_SIGNER),
                self.repository(scratch, "ibm-storage-ceph", self.repository_base, native_resolution.CEPH_SIGNER),
            ]
        with artifact("installation tree metadata"):
            identity = self.bytes(child_url(self.source["url"], ".bootwright-tree-identity"), 65)
            ceph_native.require(identity.decode("ascii").strip() == self.source["mediaSHA256"], "packages")
            metadata = self.bytes(child_url(self.source["url"], ".treeinfo"), 1 << 20)
        tree = configparser.ConfigParser(interpolation=None, strict=True)
        tree.read_string(metadata.decode("utf-8"))
        ceph_native.require(tree.get("general", "family") == "Red Hat Enterprise Linux" and bool(tree.get("general", "version"))
                            and tree.get("general", "arch") == "x86_64", "packages")
        ceph_native.require(tree.get("tree", "arch") == "x86_64"
                            and {"BaseOS", "AppStream"} <= {variant.strip() for variant in tree.get("tree", "variants").split(",")}, "packages")
        repositories = {}
        for variant in ("BaseOS", "AppStream"):
            relative = tree.get("variant-" + variant, "repository")
            ceph_native.require(re.fullmatch(r"[A-Za-z0-9_-]{1,128}(?:/[A-Za-z0-9_-]{1,128}){0,3}", relative) is not None, "packages")
            repositories[variant] = child_url(self.source["url"], relative)
        ceph_native.require(repositories["BaseOS"] != repositories["AppStream"], "packages")
        return [
            self.repository(scratch, "rhel-baseos", repositories["BaseOS"], native_resolution.PLATFORM_SIGNER),
            self.repository(scratch, "rhel-appstream", repositories["AppStream"], native_resolution.PLATFORM_SIGNER),
            self.repository(scratch, "ibm-storage-ceph", self.repository_base, native_resolution.CEPH_SIGNER),
        ]

    def payloads(self, scratch, plan):
        if "subscription" in self.source:
            self.satellite_repositories()
        native_resolution.bound_roots(plan)
        result = {}
        for package in plan["packages"]:
            source = package["source"]
            if package["name"] in PROVIDER_ROOTS:
                ceph_native.require(package["signer"] == native_resolution.CEPH_SIGNER, "packages")
            ceph_native.require(re.fullmatch(r"native-[0-9a-f]{32}", source["id"]) is not None, "packages")
            path = str(Path(scratch, source["id"] + ".rpm"))
            epoch = str(package["epoch"]) + ":" if package["epoch"] else ""
            with artifact("RPM %s-%s%s-%s.%s" % (package["name"], epoch, package["version"], package["release"], package["architecture"])):
                self.file(source["url"], path, 256 << 20, source["sha256"], source["bytes"])
            result[source["id"]] = path
        return result
