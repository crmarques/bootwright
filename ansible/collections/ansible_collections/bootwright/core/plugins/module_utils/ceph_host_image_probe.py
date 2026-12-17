"""Reads the frozen Ceph image's own artifacts and parser for the host profile; the source runs alone inside the image."""

from __future__ import annotations

import base64
import hashlib
import json
import os
import pwd
import stat
import sys
import tempfile


MAX_ARTIFACT = 64 << 20


def file(path, payload_limit=None):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    with os.fdopen(fd, "rb") as handle:
        before = os.fstat(handle.fileno())
        if (not stat.S_ISREG(before.st_mode) or before.st_uid != 0 or
                before.st_mode & 0o022 or before.st_nlink != 1 or before.st_size <= 0):
            raise ValueError("artifact")
        metadata_only = before.st_size > MAX_ARTIFACT
        if metadata_only and payload_limit is None:
            raise ValueError("artifact")
        carry_payload = payload_limit is not None and before.st_size <= payload_limit
        digest, data, count = hashlib.sha256(), bytearray(), 0
        if metadata_only:
            count = before.st_size
        else:
            while True:
                chunk = handle.read(65536)
                if not chunk:
                    break
                count += len(chunk)
                if count > before.st_size:
                    raise ValueError("artifact")
                digest.update(chunk)
                if carry_payload:
                    data.extend(chunk)
        fields = ("st_dev", "st_ino", "st_uid", "st_gid", "st_mode", "st_nlink", "st_size", "st_mtime_ns", "st_ctime_ns")
        expected = tuple(getattr(before, key) for key in fields)
        if count != before.st_size or any(tuple(getattr(info, key) for key in fields) != expected
                                          for info in (os.fstat(handle.fileno()), os.stat(path, follow_symlinks=False))):
            raise ValueError("artifact")
        result = {"sha256": "" if metadata_only else digest.hexdigest(), "bytes": count, "mode": stat.S_IMODE(before.st_mode),
                  "uid": before.st_uid, "gid": before.st_gid}
        return result, base64.b64encode(data).decode() if payload_limit is not None else None


def prove_parser(asyncssh):
    """The image's AsyncSSH applies a configuration's ProxyCommand and, for CEPH-91, its algorithm lists."""
    with tempfile.TemporaryDirectory(prefix="bw-parser-", dir="/tmp") as directory:
        path = directory + "/ssh_config"
        with open(path, "x") as destination:
            destination.write("Host *\n  ProxyCommand /bin/false\n  Ciphers aes256-ctr\n  MACs hmac-sha2-256\n  KexAlgorithms ecdh-sha2-nistp256\n")
        options = asyncssh.SSHClientConnectionOptions(host="192.0.2.1", username="bootwright",
                                                      client_keys=[], known_hosts=None, config=[path])
        if options.proxy_command != ["/bin/false"]:
            raise ValueError("parser")
        narrowed = (list(options.encryption_algs), list(options.mac_algs), list(options.kex_algs))
        if narrowed != ([b"aes256-ctr"], [b"hmac-sha2-256"], [b"ecdh-sha2-nistp256"]):
            raise ValueError("parser")


def algorithm_names(asyncssh, *getters):
    """The names the first getter returns, followed by those of the optional ones; None when the first is missing.

    AsyncSSH exports each getter at its top level and in its submodule; a getter is read from either, never guessed.
    """
    lists = []
    for module, name in getters:
        getter = getattr(asyncssh, name, None) or getattr(getattr(asyncssh, module, None), name, None)
        if not callable(getter):
            if not lists:
                return None
            continue
        lists.append(getter())
    result = []
    for names in lists:
        for value in names:
            name = value.decode("ascii") if isinstance(value, bytes) else value
            if not isinstance(name, str):
                raise ValueError("algorithms")
            if name not in result:
                result.append(name)
    return result


def supported_algorithms(asyncssh):
    """What the image's AsyncSSH implements for each list cephadm's configuration narrows (CEPH-91)."""
    return {"Ciphers": algorithm_names(asyncssh, ("encryption", "get_encryption_algs")),
            "MACs": algorithm_names(asyncssh, ("mac", "get_mac_algs")),
            "KexAlgorithms": algorithm_names(asyncssh, ("kex", "get_kex_algs")),
            "HostKeyAlgorithms": algorithm_names(asyncssh, ("public_key", "get_public_key_algs"), ("public_key", "get_certificate_algs"))}


def collect(payload_limit):
    import asyncssh
    account = pwd.getpwnam("ceph")
    if account.pw_uid <= 0 or account.pw_uid != account.pw_gid or account.pw_uid >= 65536:
        raise ValueError("account")
    artifacts, payload = {}, None
    paths = ("/usr/sbin/cephadm", "/usr/share/ceph/mgr/cephadm/ssh.py", "/usr/share/ceph/mgr/cephadm/module.py",
             "/usr/share/ceph/mgr/cephadm/serve.py", "/usr/bin/ceph", "/usr/bin/ceph-authtool")
    for path in paths:
        artifact, body = file(path, payload_limit=payload_limit if path == "/usr/sbin/cephadm" else None)
        artifacts[path] = artifact
        if body is not None:
            payload = body
    prove_parser(asyncssh)
    policy_path = os.path.realpath("/etc/crypto-policies/back-ends/openssh.config")
    if not policy_path.startswith(("/etc/crypto-policies/", "/usr/share/crypto-policies/")):
        raise ValueError("policy")
    fd = os.open(policy_path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    with os.fdopen(fd, "rb") as handle:
        info = os.fstat(handle.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022 or info.st_size > 65536:
            raise ValueError("policy")
        policy = handle.read(65537)
        if len(policy) != info.st_size or len(policy) > 65536:
            raise ValueError("policy")
        policy = policy.decode("ascii")
    return {"version": "ceph-host-image-v1", "uid": os.getuid(), "gid": os.getgid(),
            "cephUID": account.pw_uid, "cephGID": account.pw_gid, "machine": os.uname().machine,
            "artifacts": artifacts, "cephadm": payload, "cryptoPolicy": policy, "sshAlgorithms": supported_algorithms(asyncssh)}


def main():
    try:
        if len(sys.argv) != 2 or not sys.argv[1].isascii() or not sys.argv[1].isdigit() or len(sys.argv[1]) > 8:
            raise ValueError("payload bound")
        payload_limit = int(sys.argv[1])
        if not 0 < payload_limit <= MAX_ARTIFACT:
            raise ValueError("payload bound")
        sys.stdout.write(json.dumps(collect(payload_limit), sort_keys=True, separators=(",", ":")) + "\n")
    except Exception:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
