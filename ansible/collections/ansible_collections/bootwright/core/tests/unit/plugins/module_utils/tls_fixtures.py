"""Synthetic TLS fixtures, generated once per test process with the openssl CLI.

No key is tracked: the keys, the test authority and every leaf are made at first
use in a private directory under the runner's TMPDIR and reused for the rest of
the process. P-256 keys; certificates cover 2020 to 2120 unless a fixture
exercises invalid dates. `openssl ca` sets the dates, so OpenSSL 3.0 suffices.

tls-trust names: ca (the test authority); issued, renewed (two certificates of
one key from the authority), other-leaf (another key), self-signed, wrong-name
(SAN DNS:other.example.test), no-san, expired (2020 to 2021), future (2119 to
2120) and client-only (clientAuth only). Every server leaf but no-san and
wrong-name names IP 127.0.0.1. server.key holds the key of every leaf but
other-leaf, whose key is other-server.key.
"""

from __future__ import annotations

import functools
import os
from pathlib import Path
import subprocess
import tempfile

OPENSSL = "/usr/bin/openssl"
SERVER = "/CN=Synthetic test server"
AUTHORITY = "/CN=Synthetic test authority"
LIFETIME = ("20200101000000Z", "21200101000000Z")

CONFIG = """\
[ca]
default_ca = test_ca

[test_ca]
dir = {root}
database = {root}/index.txt
serial = {root}/serial
new_certs_dir = {root}/issued
default_md = sha256
policy = anything
unique_subject = no
preserve = yes
email_in_dn = no
copy_extensions = none

[anything]
commonName = supplied

[req]
distinguished_name = dn
prompt = no

[dn]
CN = unused

[authority]
basicConstraints = critical, CA:TRUE
keyUsage = critical, keyCertSign, cRLSign

[server]
basicConstraints = critical, CA:FALSE
keyUsage = critical, digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = IP:127.0.0.1

[wrong_name]
basicConstraints = critical, CA:FALSE
keyUsage = critical, digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:other.example.test

[no_san]
basicConstraints = critical, CA:FALSE
keyUsage = critical, digitalSignature
extendedKeyUsage = serverAuth

[client_only]
basicConstraints = critical, CA:FALSE
keyUsage = critical, digitalSignature
extendedKeyUsage = clientAuth
subjectAltName = IP:127.0.0.1
"""

# name: (signing key, request key, extensions, start, end); a None signer is the test authority.
LEAVES = {
    "issued": (None, "server", "server") + LIFETIME,
    "renewed": (None, "server", "server") + LIFETIME,
    "other-leaf": (None, "other-server", "server") + LIFETIME,
    "self-signed": ("server", "server", "server") + LIFETIME,
    "wrong-name": (None, "server", "wrong_name") + LIFETIME,
    "no-san": (None, "server", "no_san") + LIFETIME,
    "expired": (None, "server", "server", "20200101000000Z", "20210101000000Z"),
    "future": (None, "server", "server", "21190101000000Z", "21200101000000Z"),
    "client-only": (None, "server", "client_only") + LIFETIME,
}


class Authority:
    """One private openssl CA directory."""

    def __init__(self, root):
        self.root = root
        (root / "issued").mkdir()
        (root / "index.txt").write_text("")
        (root / "serial").write_text("01\n")
        self.config = root / "openssl.cnf"
        self.config.write_text(CONFIG.format(root=root))

    def run(self, *arguments):
        environment = dict(os.environ, OPENSSL_CONF=str(self.config))
        subprocess.run([OPENSSL, *arguments], check=True, capture_output=True, env=environment, timeout=60)

    def key(self, name):
        path = self.root / (name + ".key")
        if not path.exists():
            self.run("genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256", "-out", str(path))
        return path

    def request(self, key, subject):
        """Each key's one request; a key always carries the same subject."""
        path = self.root / (key + ".csr")
        if not path.exists():
            self.run("req", "-new", "-config", str(self.config), "-key", str(self.key(key)), "-subj", subject, "-out", str(path))
        return path

    def sign(self, out, request, extensions, start, end, signer=None, issuer=None):
        arguments = ["ca", "-batch", "-notext", "-config", str(self.config), "-in", str(request), "-out", str(out),
                     "-extensions", extensions, "-startdate", start, "-enddate", end]
        if issuer is None:
            arguments += ["-selfsign", "-keyfile", str(self.key(signer))]
        else:
            arguments += ["-cert", str(issuer), "-keyfile", str(self.key(signer))]
        self.run(*arguments)
        return out

    def self_signed_authority(self, out, key, subject):
        return self.sign(out, self.request(key, subject), "authority", *LIFETIME, signer=key)


@functools.lru_cache(maxsize=None)
def directory():
    """The private directory holding the tls-trust certificates and keys."""
    root = Path(tempfile.mkdtemp(prefix="bootwright-tls-fixtures-"))
    authority = Authority(root)
    ca = authority.self_signed_authority(root / "ca.pem", "ca", AUTHORITY)
    for name, (signer, key, extensions, start, end) in LEAVES.items():
        request = authority.request(key, SERVER)
        if signer is None:
            authority.sign(root / (name + ".pem"), request, extensions, start, end, signer="ca", issuer=ca)
        else:
            authority.sign(root / (name + ".pem"), request, extensions, start, end, signer=signer)
    return root


@functools.lru_cache(maxsize=None)
def utf8_bundle():
    """A system-trust-shaped bundle of two authorities, each after a '# <label>' line, one label in UTF-8."""
    root = Path(tempfile.mkdtemp(prefix="bootwright-tls-bundle-"))
    authority = Authority(root)
    blocks = []
    for key, label in (("root-one", "Synthetic Root X1"), ("root-two", "Synthetic Arany (Class Gold) Főtanúsítvány")):
        pem = authority.self_signed_authority(root / (key + ".pem"), key, "/CN=" + key)
        blocks.append(b"# " + label.encode("utf-8") + b"\n" + pem.read_bytes())
    return b"".join(blocks)
