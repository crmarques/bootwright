# A managed service container starts but does not serve

What the pinned images behind the managed artifact server, proxy, DNS and time
services demand. The behavior is owned by
[the services spec](../../specs/base/services.md#ownership-readiness-and-removal);
the images and digests are pinned in
[`managed.go`](../../internal/services/managed.go), and the units and
configurations are the templates of
[`infra_managed_service`](../../ansible/collections/ansible_collections/bootwright/core/roles/infra_managed_service/templates/nginx.conf.j2).
Each item was a failed or surprising first attempt with podman 5.8 and Quadlet.
Revisit when an image changes its user, entrypoint or configuration path.

## All of them

- Every image ships an entrypoint wrapper or a default command that is not used. Each
  unit sets `Entrypoint` and `Exec` explicitly, so the frozen request alone decides what
  runs.
- Units run with `User=0` and `Network=host`, so the declared address and port are the
  real socket and port 53 or 123 can bind.
- A `Type=notify` unit with `--sdnotify=conmon` is active as soon as the container
  starts, so the unit's state never proves that the daemon answers. Readiness is probed
  per declared address and accepts any well-formed answer, not a particular code.

## nginx (artifact server, `ubi9/nginx-124`)

- The image is an s2i builder: its default command prints usage. Serving needs
  `Entrypoint=/usr/sbin/nginx` and `Exec=-g "daemon off;"`.
- It declares `USER 1001`, which cannot bind below 1024, hence `User=0`. Workers still
  drop privileges through the configuration.
- `user default;` fails with `getgrnam("default") failed`: the user `default` (1001)
  has group `root` and no group of its own name. The configuration says
  `user default root;`. Writable paths (`/run`, `/var/lib/nginx`, `/var/log/nginx`) are
  group-`0` writable, so a private group would not work.
- An empty served root answers `404` on `/` with `autoindex off`. That is the positive
  readiness answer before content exists, so the probe accepts any status line. A
  TLS readiness check compares the SHA-256 of the peer certificate's DER form with the
  bound certificate's.
- Workers open files as host uid 1001 with group `root` (rootful container, no user
  namespace). A `0600 root:root` file is unreadable, so staged images get `0640
  root:root` before atomic publication regardless of umask. Owning them by uid 1001
  would grant whichever host account holds that uid.
- A publication probe reads one byte with `Range: bytes=0-0` and accepts `200` and
  `206`, so a server that ignores the range does not stream an image into memory.
  A foreign certificate and a hostname mismatch report `CERTIFICATE_VERIFY_FAILED`;
  a refused connection and a missing CA file report status `-1` without it, and none of
  the messages names the URL.

## squid (proxy)

- The image entrypoint is `entrypoint.sh`. Use `Entrypoint=/usr/sbin/squid` with
  `-f /etc/squid/squid.conf -N`.
- `cache deny all`, `access_log none` (or a log file on the unit's size-capped tmpfs)
  and `pid_filename none` let it run with no writable cache or run directory. Its
  unprivileged effective user cannot reopen the container's standard output, hence the
  file log, and `shutdown_lifetime 2 seconds` keeps a stop inside podman's stop timeout.
- A bare `GET /` answers `400` (not a proxy request), which is the readiness answer, and
  a client outside the derived set answers `403`.
- Destinations are matched with `dstdomain -n`, so no lookup lets an IP-literal borrow a
  name or a name borrow a declared address.

## dnsmasq (DNS)

- `--conf-file=/etc/dnsmasq.conf` must be named explicitly. `listen-address` alone opens
  a wildcard socket and collides with another resolver, so `bind-interfaces` is set.
  `no-resolv` and `no-hosts` stop it reading the container's own configuration.
- A `host-record` line takes at most one IPv4 and one IPv6 address, so each address gets
  its own line (only the first creates the PTR record). Readiness queries A and AAAA for
  every record over both UDP and TCP and requires every declared address.

## chrony (time)

- The image entrypoint synthesizes a configuration from environment variables, so it is
  bypassed with `Entrypoint=/usr/sbin/chronyd` and `-d -x -f /etc/chrony/chrony.conf`.
- `-x` stops the container from disciplining the host clock but does not free the socket:
  a stock host chronyd binds `0.0.0.0:123`, which contends with a managed service on a
  specific address. Give the host daemon explicit `bindaddress` lines, or stop it, first.
- `cmdport 0` avoids `Wrong permissions on /run/chrony`. `local stratum 10 orphan`
  answers stratum 0 until peers agree, so the template writes plain `local stratum 10`.
  A `driftfile` is unnecessary. Readiness sends a mode-3 client packet and requires a
  mode-4 reply; an unsynchronized stratum is not a failure.
