# An installer registers with a Satellite and fails or runs unverified code

What the Anaconda installer does with a Kickstart `rhsm` command that names a
Satellite. The rules are
[OS-28 to OS-31](../../specs/base/os.md#registration); the Kickstart is built in
[`subscription_source.go`](../../internal/anaconda/subscription_source.go). Read from
the installer sources of the `rhel-9` and `rhel-10` branches, not proved here by a
live installation.

- `--server-hostname=<host>` makes Anaconda treat the host as a Satellite. It then
  fetches `/pub/katello-rhsm-consumer` over plain HTTP with verification off and runs
  the result as root, in the installer and again in the installed system's chroot. That
  script installs the Satellite CA and edits `rhsm.conf`. OS-30 forbids it.
- The installer's own switch is the `not-satellite:` prefix on the host name. The
  installer then downloads nothing, strips the prefix and sets only `server.hostname`,
  the proxy keys and `rhsm.baseurl`. It does not set `server.prefix` (the hosted
  default is `/subscription`, a Satellite serves `/rhsm`), `server.port` or
  `rhsm.repo_ca_cert`, so a `%pre` sets them through the RHSM `Config` D-Bus object
  before registration. An installer older than the prefix passes it to RHSM as a host
  name, which fails. The service verifies its server against every PEM in `/etc/rhsm/ca`.
- dasbus resolves a member name to the standard interfaces first, and RHSM's `Config`
  names `Get`, `GetAll` and `Set` as `org.freedesktop.DBus.Properties` does. A call
  through a bare proxy then treats the key as an interface name and fails, while `SetAll`
  reaches RHSM. Pass `interface_name="com.redhat.RHSM1.Config"` as Anaconda does. The
  generated `%pre` does (`SetAll` in `subscription_source.go`).
- Order: `%pre` scripts run, then the Kickstart is parsed with its includes, then the
  registration thread starts when the organization and an activation key are present.
  Registration passes empty options, so no content view can be named there, and the
  activation key selects it.
- The installer copies the entitlement certificates, consumer key and certificate,
  `redhat.repo` and `rhsm.conf` to the installed system, and nothing from
  `/etc/rhsm/ca`. At the `DEBUG` log level the installer's `rhsm.log` can hold request
  paths, so check what the installed system keeps.
- DNF's `releasever` in the installer follows the boot image's leading digits (a 9.8
  image asks for `.../9.8/...`, an installed system `.../9/...`). A content view synced
  only at the major then fails the software source setup after every `%pre` passed. The
  base reads `/etc/dnf/vars` after setting the value, so a `%pre` that writes
  `/etc/dnf/vars/releasever` sets the path ([`ReleaseVariablePath`](../../internal/anaconda/validation.go),
  [OS-S5](../../specs/base/os.md#os-s5-the-content-view-serves-another-minor)).
- A `%pre` can rely on `mkdir`, `chmod`, `cat`, `rm`, `curl`, `nmcli` and `python3` with
  `dasbus`, not on `install(1)` ([the installer runtime](installer-runtime-boot-limits.md)).
