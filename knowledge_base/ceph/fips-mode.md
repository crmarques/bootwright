# In FIPS mode, cephadm fails or a file system does not mount

- **Rules:** CEPH-7, CEPH-40, CEPH-91, CEPH-208
- **Source:** seen in the lab on 2026-12-25 with the community release 20.2.6 on
  RHEL 9.8 (kernel 5.14.0-687.5.3.el9_8) in FIPS mode, except where marked

## `[digital envelope routines] unsupported`

FIPS mode forbids MD5, except when the caller says `usedforsecurity=False`. The manager
of cephadm makes the short form of a certificate with MD5, to see whether it changed:
the function `md5_hash` in `/usr/share/ceph/mgr/cephadm/utils.py`. In some releases it
does not say so.

| Who calls it | What you see |
| --- | --- |
| Prometheus and Alertmanager, when a `mgmt-gateway` runs | `HEALTH_ERR`, `MGR_MODULE_ERROR: Module 'cephadm' has failed`. cephadm starts nothing any more, but `ceph orch ls` still answers. |
| An ingress with TLS | `CEPHADM_APPLY_SPEC_FAIL` with the name of the service |
| An object gateway with a certificate of its own | Not seen, only read in the source |

| Image | Its `md5_hash` in FIPS mode |
| --- | --- |
| Community 19.2.3 | Does not exist (read) |
| Community 20.2.1 | Fails (read) |
| Community 20.2.6 | Fails |
| IBM 9.9.1, `ceph-9-rhel9:v9.9.1-25074` | Fails (only this function ran, with the OpenSSL of the image in FIPS mode) |
| IBM 9.9.2, `ceph-9-rhel10:v9.9.2-26947` | Works (tried in the same way) |

This shows it for another image. Each call must have `usedforsecurity=False`:

```
podman run --rm --entrypoint grep <image> -A 3 hashlib.md5 \
  /usr/share/ceph/mgr/cephadm/utils.py
```

With this one argument corrected in the running managers, the whole build of the lab
ended well, also the encrypted OSDs and the SSH algorithms of CEPH-91. That was only a
trial: a manager that starts again has the text of its image.

## `mount` says `No route to host`

The kernel log of the client says `libceph: cannot prepare key: -65`. The client is in
FIPS mode, and its key is of the type `aes256k`. Without FIPS mode, the same kernel
mounts with the same key. [Key types](cephx-key-types.md) says which kernels can.

With this kernel, a client in FIPS mode needs a key of the type `aes`. A cluster that
began with `aes256k` refuses to make one (`creating key with insecure key type`), also
after `ceph mon set auth_preferred_cipher aes`. This gives one to a new client, and the
mount works:

```
ceph mon set auth_allowed_ciphers aes,aes256k
ceph config set mon mon_auth_allow_insecure_key true
ceph auth get-or-create client.<name> <rights> --key-type aes
ceph config rm mon mon_auth_allow_insecure_key
```

- The health stays `HEALTH_WARN`, with `AUTH_INSECURE_KEYS_ALLOWED` and
  `AUTH_INSECURE_CLIENT_KEY_TYPE`.
- Each `ceph mon set auth_...` changes the monitor map. So cephadm starts every OSD
  again, one after the other.
