"""The certificate authorities of the lab, made with `openssl`: one for the hardware controllers, one for the Satellite."""

import secrets
import subprocess
import tempfile
import time

from place import DOMAIN, HOME

FOLDER = HOME / "authorities"


def openssl(*words):
    return subprocess.run(["openssl", *map(str, words)], check=True, capture_output=True, text=True).stdout


def authority(name):
    """The key and the certificate of the authority `name`. They are made once."""
    key, certificate = FOLDER / (name + "-ca.key"), FOLDER / (name + "-ca.crt")
    if not certificate.exists():
        FOLDER.mkdir(parents=True, exist_ok=True)
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", 365, "-keyout", key, "-out", certificate, "-subj",
                "/O=Example/CN=Lab %s authority" % name, "-addext", "basicConstraints=critical,CA:TRUE",
                "-addext", "keyUsage=critical,keyCertSign,cRLSign")
    return key, certificate


def issue(name, subject, extensions, days=365):
    """A new key and a certificate of the authority `name`. Gives both as PEM, and the serial number. The certificate is
    good since an hour, as Candlepin does it, because the clock of a host can be a little slow."""
    by_key, by_certificate = authority(name)
    serial, start = secrets.randbits(62), time.strftime("%Y%m%d%H%M%SZ", time.gmtime(time.time() - 3600))
    with tempfile.TemporaryDirectory() as folder:
        with open(folder + "/extensions", "w") as file:
            file.write("\n".join(["basicConstraints=CA:FALSE", *extensions]) + "\n")
        openssl("req", "-newkey", "rsa:2048", "-nodes", "-keyout", folder + "/key", "-out", folder + "/request",
                "-subj", subject)
        certificate = openssl("x509", "-req", "-in", folder + "/request", "-CA", by_certificate, "-CAkey", by_key,
                              "-days", days, "-not_before", start, "-set_serial", serial, "-extfile", folder + "/extensions")
        with open(folder + "/key") as file:
            return file.read(), certificate, serial


def server(name, host):
    """The files with the key and the certificate of a server of the lab. They are made once."""
    key, certificate = FOLDER / (host + ".key"), FOLDER / (host + ".crt")
    if not certificate.exists():
        fqdn = "%s.%s" % (host, DOMAIN)
        texts = issue(name, "/O=Example/CN=" + fqdn, ["subjectAltName=DNS:" + fqdn, "extendedKeyUsage=serverAuth"])
        for file, text in zip((key, certificate), texts):
            file.write_text(text)
    return key, certificate
