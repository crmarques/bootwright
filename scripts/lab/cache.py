"""Copies of the images that a cluster asks for, so that a slow network is used only once. What is `quay.io/a/b` for others
is `registry.example.test/quay.io/a/b` here. It knows images by digest only, and proves each file before it keeps it. The
signature of an image has a name that follows from the digest. OpenShift takes no image of a release without it.

    python3 cache.py                    serves; what is missing comes from the source, and goes to the client meanwhile
    python3 cache.py fill <image>...    asks for these images: of a release of OpenShift all that a physical node needs, and
                                        others by digest
"""

import base64
import concurrent.futures
import hashlib
import http.client
import json
import re
import ssl
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import authority
from place import DOMAIN, HOME, PULL_SECRET, REGISTRY

FOLDER = HOME / "images"
PATH = re.compile(r"/v2/(?P<host>[^/]+\.[^/]+)/(?P<repository>.+)/(?P<kind>blobs|manifests)/sha256:(?P<digest>[0-9a-f]{64})")
SIGNATURE = re.compile(r"/v2/(?P<host>[^/]+\.[^/]+)/(?P<repository>.+)/manifests/(?P<name>sha256-[0-9a-f]{64}\.sig)")
TYPES = ", ".join(["application/vnd.oci.image.index.v1+json", "application/vnd.oci.image.manifest.v1+json",
                   "application/vnd.docker.distribution.manifest.list.v2+json",
                   "application/vnd.docker.distribution.manifest.v2+json"])
PART, TRIES = 1 << 20, 20
# Images of a release that only other platforms, or only people, need.
ELSEWHERE = re.compile(
    "aws|azure|gcp|ibm|nutanix|openstack|vsphere|powervs|kubevirt|hypershift|ironic|cluster-api|csi-|karpenter|-extensions"
    "|coreos-10|baremetal-(installer|operator|machine|cluster)|installer-artifacts|must-gather|driver-toolkit|oc-mirror|microshift|tests")
TOKENS, COPIES, LOCK = {}, {}, threading.Lock()


def token(host, challenge):
    """Logs in where the registry says, with the login of the pull secret."""
    words = dict(re.findall(r'(\w+)="([^"]*)"', challenge))
    query = urllib.parse.urlencode({name: words[name] for name in ("service", "scope") if name in words})
    request = urllib.request.Request("%s?%s" % (words["realm"], query))
    login = json.loads(PULL_SECRET.read_text())["auths"].get(host, {}).get("auth")
    if login:
        request.add_unredirected_header("Authorization", "Basic " + base64.b64encode(base64.b64decode(login).strip()).decode())
    with urllib.request.urlopen(request, timeout=60) as answer:
        found = json.load(answer)
    return found.get("token") or found["access_token"]


def source(host, repository, kind, name, start=0):
    """The answer of the source, from this byte on."""
    url = "https://%s/v2/%s/%s/%s" % (host, repository, kind, name)
    headers = {"Accept": TYPES} if kind == "manifests" else {}
    if start:
        headers["Range"] = "bytes=%d-" % start
    for last in (False, True):
        request = urllib.request.Request(url, headers=headers)
        if (host, repository) in TOKENS:
            # The server with the content, to which the registry sends us, must not get it.
            request.add_unredirected_header("Authorization", "Bearer " + TOKENS[host, repository])
        try:
            return urllib.request.urlopen(request, timeout=60)
        except urllib.error.HTTPError as error:
            if error.code != 401 or last:
                raise
            TOKENS[host, repository] = token(host, error.headers["WWW-Authenticate"])


def signature(found):
    """The manifest of a signature. Its content comes by digest, as that of every image."""
    file = FOLDER / found["name"]
    if not file.exists():
        with source(found["host"], found["repository"], "manifests", found["name"]) as answer:
            content = answer.read()
        json.loads(content)
        new = file.with_suffix(".%d" % threading.get_ident())
        new.write_bytes(content)
        new.rename(file)
    return file.read_bytes()


class Copy:
    """One file. It can be read while it still comes, by many at once."""

    def __init__(self, found):
        self.found, self.name = found, found["digest"]
        self.file, self.part = FOLDER / self.name, FOLDER / (self.name + ".part")
        self.news, self.error, self.size, self.type = threading.Condition(), None, None, None
        self.have = 0
        if self.file.exists():
            self.type, self.size = (FOLDER / (self.name + ".type")).read_text(), self.file.stat().st_size
            self.have = self.size
        else:
            threading.Thread(target=self.get, daemon=True).start()

    def get(self):
        """Whatever goes wrong, also with a full disk: nobody may wait for this thread for ever."""
        try:
            error = self.fetch()
        except Exception as problem:
            error = problem
        if error is None:
            return
        self.part.unlink(missing_ok=True)
        with LOCK:
            COPIES.pop(self.name, None)
        with self.news:
            self.error = error
            self.news.notify_all()

    def fetch(self):
        """The network can break at any byte. Then it goes on there. It gives what went wrong at last, or `None`."""
        proof, error = hashlib.sha256(), None
        with open(self.part, "a+b", buffering=0) as file:
            file.seek(0)
            while content := file.read(PART):
                proof.update(content)
            have = file.tell()
            for number in range(TRIES):
                try:
                    with source(*self.found.group("host", "repository", "kind"), "sha256:" + self.name, have) as answer:
                        if have and answer.status != 206:
                            raise OSError("the source begins anew")
                        self.tell(have, have + int(answer.headers["Content-Length"]), answer.headers["Content-Type"])
                        while content := answer.read(PART):
                            if file.write(content) != len(content):
                                raise OSError("the disk is full")
                            proof.update(content)
                            have += len(content)
                            self.tell(have)
                    if have == self.size:
                        break
                    error = "it ended after %d of %d bytes" % (have, self.size)
                except urllib.error.HTTPError as problem:
                    error = problem
                    if problem.code in (401, 403, 404, 416):  # with the last one, the part is wrong, and goes
                        break
                except (OSError, ValueError, http.client.HTTPException) as problem:
                    error = problem
                print(time.strftime("%H:%M:%S"), self.name[:12], "try", number + 1, error, flush=True)
                file.truncate(have)  # a part of what did not count can be there
                time.sleep(3)
        if have != self.size or proof.hexdigest() != self.name:
            return "wrong content" if have == self.size else error or "nothing came"
        (FOLDER / (self.name + ".type")).write_text(self.type or "")
        self.part.rename(self.file)
        return None

    def tell(self, have, size=None, kind=None):
        with self.news:
            self.have, self.size, self.type = have, size or self.size, kind or self.type
            self.news.notify_all()

    def ready(self):
        """Waits for the size. Whether the source has the file."""
        with self.news:
            self.news.wait_for(lambda: self.size is not None or self.error, timeout=120)
            return self.size is not None

    def read(self):
        """Its content, as fast as it comes."""
        # The name changes at the end, but the open file stays the same.
        try:
            file = open(self.part, "rb")
        except FileNotFoundError:
            file = open(self.file, "rb")
        with file:
            place = 0
            while place < self.size:
                with self.news:
                    self.news.wait_for(lambda: self.have > place or self.error)
                    if self.error:
                        raise OSError(self.error)
                content = file.read(min(PART, self.have - place))
                place += len(content)
                yield content


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        found, signed = PATH.fullmatch(self.path), SIGNATURE.fullmatch(self.path)
        if signed:
            try:
                return self.whole(signature(signed))
            except urllib.error.HTTPError as error:
                return self.empty(error.code)
            except (OSError, ValueError, http.client.HTTPException):
                return self.empty(503)
        if not found:
            return self.empty(200 if self.path == "/v2/" else 404)
        with LOCK:
            copy = COPIES.setdefault(found["digest"], None) or Copy(found)
            COPIES[found["digest"]] = copy
        if not copy.ready():
            return self.empty(404)
        self.send_response(200)
        for name, text in (("Content-Type", copy.type), ("Content-Length", copy.size),
                           ("Docker-Content-Digest", "sha256:" + copy.name)):
            self.send_header(name, str(text))
        self.end_headers()
        if self.command == "GET":
            try:
                for content in copy.read():
                    self.wfile.write(content)
            except OSError:
                self.close_connection = True  # the client sees that something is missing

    do_HEAD = do_GET

    def whole(self, content):
        self.send_response(200)
        for name, text in (("Content-Type", json.loads(content).get("mediaType", "application/vnd.oci.image.manifest.v1+json")),
                           ("Content-Length", len(content)),
                           ("Docker-Content-Digest", "sha256:" + hashlib.sha256(content).hexdigest())):
            self.send_header(name, str(text))
        self.end_headers()
        if self.command == "GET":
            self.wfile.write(content)

    def empty(self, status):
        self.send_response(status)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, text, *words):
        print(time.strftime("%H:%M:%S"), self.client_address[0], text % words, flush=True)


def serve():
    FOLDER.mkdir(exist_ok=True)
    trust = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    key, certificate = authority.server("registry", "registry")
    trust.load_cert_chain(certificate, key)
    server = ThreadingHTTPServer((REGISTRY, 443), Handler)
    server.socket = trust.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    server.serve_forever()


def fill(*wanted):
    trust = ssl.create_default_context(cafile=authority.authority("registry")[1])

    def get(repository, kind, digest, keep=False):
        with urllib.request.urlopen("https://registry.%s/v2/%s/%s/%s" % (DOMAIN, repository, kind, digest), context=trust) as answer:
            if keep:
                return json.load(answer)
            while answer.read(PART):
                pass

    def parts(image):
        """Every file of an image for this kind of processor."""
        repository, digest = image.split("@")
        needed = [get(repository, "manifests", digest, keep=True)]
        try:
            needed.append(get(repository, "manifests", digest.replace(":", "-") + ".sig", keep=True))
        except urllib.error.HTTPError as error:
            if error.code != 404:
                raise
        if "manifests" in needed[0]:
            digest = next(one["digest"] for one in needed[0]["manifests"] if one["platform"]["architecture"] == "amd64")
            needed[0] = get(repository, "manifests", digest, keep=True)
        return [(one["digest"], one["size"], repository) for found in needed for one in [found["config"], *found["layers"]]]

    images = []
    for image in wanted:
        if "/ocp-release" not in image:
            images.append(image)
            continue
        said = json.loads(subprocess.check_output(["oc", "adm", "release", "info", image, "-a", PULL_SECRET, "-o", "json"]))
        images += [one["from"]["name"] for one in said["references"]["spec"]["tags"] if not ELSEWHERE.search(one["name"])]
        images.append("%s@%s" % (re.split("[@:]", image)[0], said["digest"]))
    with concurrent.futures.ThreadPoolExecutor(4) as pool:
        files = {digest: (size, repository) for found in pool.map(parts, images) for digest, size, repository in found}
        total, done, start = sum(size for size, _ in files.values()), 0, time.monotonic()
        print("%d images, %d files, %.1f GB" % (len(images), len(files), total / 1e9), flush=True)
        jobs = {pool.submit(get, repository, "blobs", digest): size
                for digest, (size, repository) in sorted(files.items(), key=lambda one: -one[1][0])}
        for job in concurrent.futures.as_completed(jobs):
            job.result()
            done += jobs[job]
            print("%s %.2f of %.1f GB, %d minutes" % (
                time.strftime("%H:%M:%S"), done / 1e9, total / 1e9, (time.monotonic() - start) / 60), flush=True)


if __name__ == "__main__":
    fill(*sys.argv[2:]) if sys.argv[1:2] == ["fill"] else serve()
