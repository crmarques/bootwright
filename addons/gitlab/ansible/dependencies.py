"""Private GitLab pre-start checks. Only paths and public inputs arrive on stdin."""
import configparser
import contextlib
import hmac
import json
import os
from pathlib import Path
import re
import secrets
import selectors
import socket
import ssl
import subprocess
import sys
from urllib.parse import urlsplit

import yaml

KINDS = "artifacts lfs uploads packages externaldiffs terraformstate dependencyproxy cisecurefiles agentplancontent cicatalogbundles duosessioncapsules".split()
BASE_ENV = {"LANG": "C", "PATH": "/usr/bin:/usr/sbin"}


def require(condition):
    if not condition:
        raise ValueError("unverified GitLab dependency")


def host(value):
    require(isinstance(value, str) and len(value) <= 253 and "." in value)
    for label in value.split("."):
        require(re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label))
    return value


def run(*args, env=None, data=b""):
    return subprocess.run(args, env={**BASE_ENV, **(env or {})}, input=data,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          check=True, timeout=25).stdout


@contextlib.contextmanager
def connect(bw, name, port):
    # libpq keeps the real DNS name for verify-full over a loopback tunnel.
    name = host(name)
    if not name.endswith(".svc"):
        yield name, port
        return
    service = {5432: "postgres", 6379: "redis"}[port]
    require(name == service + ".gitlab-services.svc")
    target = bw["target"]
    args = [target["oc"], "--kubeconfig", target["kubeconfig"], "-n", "gitlab-services",
            "port-forward", "--address=127.0.0.1", "service/"+service, ":"+str(port)]
    with subprocess.Popen(args, env={**BASE_ENV, "HOME": bw["outputs"]},
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL) as proc:
        try:
            with selectors.DefaultSelector() as sel:
                sel.register(proc.stdout, selectors.EVENT_READ)
                require(sel.select(25))
                line = proc.stdout.readline(160).strip().decode()
            match = re.fullmatch(r"Forwarding from 127\.0\.0\.1:(\d+) -> "+str(port), line)
            require(match and proc.poll() is None)
            yield "127.0.0.1", int(match.group(1))
        finally:
            proc.terminate()
            try:
                proc.wait(3)
            except subprocess.TimeoutExpired:
                proc.kill()


def read(path):
    return Path(path).read_text().rstrip("\n")


def database(bw):
    creds = bw["secrets"]["databasePassword"]
    name = bw["inputs"]["databaseHost"]
    query = ("SELECT current_user='gitlab' AND current_database()='gitlabhq_production' "
             "AND (SELECT count(*) FROM pg_extension WHERE extname IN "
             "('amcheck','btree_gist','pg_trgm'))=3")
    with connect(bw, name, 5432) as (address, port):
        env = dict(PGSSLMODE="verify-full", PGSSLCERT=creds["client.crt"],
                   PGSSLKEY=creds["client.key"], PGSSLROOTCERT=creds["ca.crt"],
                   PGPASSWORD=read(creds["password"]), PGCONNECT_TIMEOUT="10")
        if name != address:
            env["PGHOSTADDR"] = address
        result = run("/usr/bin/psql", "-XAtw", "-h", name, "-p", str(port),
                     "-U", "gitlab", "-d", "gitlabhq_production", "-c", query, env=env)
        require(result.strip() == b"t")


def redis(bw, ca):
    name = bw["inputs"]["redisHost"]
    with connect(bw, name, 6379) as (address, port):
        with socket.create_connection((address, port), timeout=10) as sock:
            with ssl.create_default_context(cafile=ca).wrap_socket(sock, server_hostname=name):
                pass
        args = ["/usr/bin/redis-cli", "--tls", "--cacert", ca, "--sni", name,
                "-h", address, "-p", str(port), "--raw"]
        # AUTH failures may be followed by a successful PING on an open server.
        require(b"NOAUTH" in run(*args, "PING"))
        env = {"REDISCLI_AUTH": read(bw["secrets"]["redisPassword"]["password"])}
        require(run(*args, "PING", env=env).strip() == b"PONG")


def storage(bw, ca, write):
    inputs, private = bw["inputs"], bw["secrets"]
    endpoint = host(inputs["storageHost"])
    prefix = inputs["bucketPrefix"]
    require(re.fullmatch(r"[a-z0-9][a-z0-9-]{0,41}[a-z0-9]", prefix))
    cfg = yaml.safe_load(read(private["objectStorageConnection"]["connection"]))
    require(cfg["provider"] == "AWS" and cfg["path_style"] is True and
            cfg["endpoint"] == "https://"+endpoint and cfg["aws_signature_version"] == 4)
    backup = configparser.ConfigParser(interpolation=None)
    backup.read_string(read(private["backupStorageConfig"]["config"]))
    tools = backup["default"]
    require(tools["host_base"] == tools["host_bucket"] == endpoint and all(
        tools.getboolean(k) for k in ("use_https", "check_ssl_certificate", "check_ssl_hostname")))
    region = cfg["region"]
    require(re.fullmatch(r"[a-z0-9-]+", region))
    for kind in KINDS + ["backups", "restore"]:
        if kind in ("backups", "restore"):
            user, password = tools["access_key"], tools["secret_key"]
        else:
            user, password = cfg["aws_access_key_id"], cfg["aws_secret_access_key"]
        require(all(re.fullmatch(r"[a-zA-Z0-9_+/=-]+", v) for v in (user, password)))
        # Credentials never enter argv. Disable implicit curlrc and redirects.
        auth = ('user = "'+user+':'+password+'"\n').encode()
        url = "https://"+endpoint+"/"+prefix+"-"+kind
        def request(method, path, *options):
            raw = run("/usr/bin/curl", "-q", "--silent", "--max-time", "20",
                      "--cacert", ca, "--aws-sigv4", "aws:amz:"+region+":s3",
                      "--config", "-", "-X", method, *options, "-w", "%{http_code}",
                      url+path, data=auth)
            require(raw[-3:] in (b"200", b"204"))
            return raw[:-3]
        listed = request("GET", "?list-type=2&max-keys=1")
        require(b"ListBucketResult" in listed)
        if write:
            key = "/bootwright-probe-"+secrets.token_hex(24)
            payload = "bootwright-storage-probe"
            request("PUT", key, "-H", "If-None-Match: *", "--data-binary", payload)
            try:
                require(request("GET", key) == payload.encode())
            finally:
                request("DELETE", key)


def identity(bw):
    values, objects, private = bw["inputs"], bw["objects"], bw["secrets"]
    result = {"ldapBind": b"disabled", "provider": b"disabled"}
    for name, ref, token in (("ldap", "directory", "ldapPassword"), ("oidc", "identity", "oidcSecret")):
        require((name in values) == (ref in objects) == (token in private))
        if name not in values:
            continue
        settings = values[name]
        secret = read(private[token]["token"])
        require(secret)
        if name == "ldap":
            require(set(settings) == {"host", "port", "uid", "bindDN", "baseDN", "filter"})
            require(type(settings["port"]) is int and 1 <= settings["port"] <= 65535)
            require(all(isinstance(settings[k], str) and settings[k].strip()
                        for k in ("uid", "bindDN", "baseDN", "filter")))
            url = "ldaps://"+host(settings["host"])+":"+str(settings["port"])
            require(url in objects[ref]["urls"])
            result["ldapBind"] = secret.encode()
        else:
            require(set(settings) == {"issuerURL", "clientID"} and
                    isinstance(settings["clientID"], str) and settings["clientID"].strip())
            issuer = objects[ref]["issuerURL"]
            parsed = urlsplit(issuer)
            require(issuer == settings["issuerURL"] and parsed.scheme == "https" and
                    parsed.hostname and parsed.username is None and not parsed.query and not parsed.fragment)
            client = dict(identifier=settings["clientID"], secret=secret, redirect_uri=(
                "https://"+host(values["host"])+"/users/auth/openid_connect/callback"))
            args = dict(name="openid_connect", scope=["openid", "profile", "email"],
                        response_type="code", issuer=issuer, discovery=True,
                        uid_field="sub", pkce=True, client_options=client)
            result["provider"] = yaml.safe_dump(dict(name="openid_connect", label="SSO", args=args),
                                                default_flow_style=False).encode()
    return result


def check(bw, write):
    os.umask(0o077)
    endpoint = host(bw["inputs"]["host"])
    require(socket.getaddrinfo(endpoint, 443, type=socket.SOCK_STREAM))
    ca = bw["secrets"]["trustBundle"]["ca.crt"]
    tls = bw["secrets"]["tls"]
    run("/usr/bin/openssl", "verify", "-purpose", "sslserver", "-verify_hostname",
        endpoint, "-CAfile", ca, tls["tls.crt"])
    require(run("/usr/bin/openssl", "x509", "-in", tls["tls.crt"], "-noout", "-pubkey") ==
            run("/usr/bin/openssl", "pkey", "-in", tls["tls.key"], "-pubout"))
    outputs = identity(bw)
    database(bw)
    redis(bw, ca)
    storage(bw, ca, write)
    root = Path(bw["outputs"])
    if write:
        for name, data in outputs.items():
            (root/name).write_bytes(data)
    else:
        recorded = bw.get("recordedOutputs") or {}
        require(not recorded or (set(recorded) == set(outputs) and all(
            hmac.compare_digest(Path(recorded[k]).read_bytes(), v) for k, v in outputs.items())))
        (root/"observation").write_text("present" if recorded else "absent")


if __name__ == "__main__":
    try:
        check(json.load(sys.stdin), sys.argv[1] == "apply")
    except Exception:
        sys.exit("GitLab prerequisite verification failed")
