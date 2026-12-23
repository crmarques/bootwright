# The image `ubi9/nginx-124` prints its usage instead of serving

- **Rules:** HOST-SERVICES-2, SERVICES-36
- **Source:** seen with podman 5.8 and Quadlet
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/roles/infra_managed_service/templates/nginx.conf.j2`

## Start

- The image is an s2i builder: its default command prints usage. Serving needs
  `Entrypoint=/usr/sbin/nginx` and `Exec=-g "daemon off;"`.
- It declares `USER 1001`, which cannot bind a port below 1024. Run it with
  `User=0`. The workers still drop privileges through the configuration.
- `user default;` fails with `getgrnam("default") failed`: the user `default`
  (1001) has the group `root` and no group of its own name. Write
  `user default root;`. The writable paths (`/run`, `/var/lib/nginx`,
  `/var/log/nginx`) are writable for group 0, so a private group would not work.

## Files

Workers open files as host uid 1001 with group `root` (rootful container, no
user namespace). A file `0600 root:root` is unreadable. Set `0640 root:root`
before the atomic publication, whatever the umask. Making uid 1001 the owner
would give the file to whichever host account holds that uid.

## Readiness and publication probes

- An empty served root answers `404` on `/` with `autoindex off`. That is a
  good readiness answer before content exists, so accept any status line.
- To check TLS, compare the SHA-256 of the DER form of the peer certificate with
  that of the bound certificate.
- A probe of a published file reads one byte with `Range: bytes=0-0` and accepts
  `200` and `206`. So a server that ignores the range does not stream an image
  into memory.
- With Ansible's `uri` module, a foreign certificate and a wrong host name
  report `CERTIFICATE_VERIFY_FAILED`. A refused connection and a missing CA file
  report status `-1` without it. None of these messages names the URL.
