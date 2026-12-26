# squid, dnsmasq or chrony in a container fails or takes the wrong socket

**For later.** In the first version others run DNS, time and proxy servers
([plan](../../PLAN.md)). This note helps a person who runs one of these images, and the
extension that may do it one day.

- **Source:** seen with podman 5.8 and Quadlet
- **Code on main-v3:** the templates of the role `infra_managed_service`

## squid

- The entry point of the image is `entrypoint.sh`. Use `Entrypoint=/usr/sbin/squid` with
  `-f /etc/squid/squid.conf -N`.
- `cache deny all`, `pid_filename none` and `access_log none` (or a log file on a
  size-capped tmpfs of the unit) let it run without a writable cache or run folder.
- Its unprivileged effective user cannot reopen the standard output of the container, so
  log to a file.
- `shutdown_lifetime 2 seconds` keeps a stop inside the stop timeout of podman.
- A bare `GET /` answers `400` (not a proxy request). That is the readiness answer. A
  client that the rules do not admit gets `403`.
- Match destinations with `dstdomain -n`. Then no lookup lets an IP literal borrow a
  name, or a name borrow a declared address.

## dnsmasq

- Name the file: `--conf-file=/etc/dnsmasq.conf`.
- `listen-address` alone still opens a wildcard socket, which collides with another
  resolver. Set `bind-interfaces`.
- `no-resolv` and `no-hosts` keep it from reading the files of the container.
- A `host-record` line takes at most one IPv4 and one IPv6 address. Give each further
  address its own line. Only the first line creates the PTR record.
- Readiness: ask A and AAAA of every record over UDP and over TCP, and require every
  declared address.

## chrony

- The entry point of the image builds a configuration from environment variables. Bypass
  it with `Entrypoint=/usr/sbin/chronyd` and `-d -x -f /etc/chrony/chrony.conf`.
- `-x` keeps the container from setting the host clock. It does not free the socket: a
  host `chronyd` on `0.0.0.0:123` collides with a service on one address. Give the host
  daemon explicit `bindaddress` lines, or stop it.
- `cmdport 0` avoids `Wrong permissions on /run/chrony`.
- `local stratum 10 orphan` answers stratum 0 until peers agree. Write plain
  `local stratum 10`.
- No `driftfile` is needed.
- Readiness: send a client packet (mode 3) and require a server reply (mode 4). An
  unsynchronized stratum is not a failure.
