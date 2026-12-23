# Anaconda runs unverified code, or fails, when it registers with a Satellite

- **Rules:** OS-28, OS-29, OS-30, OS-35, RHEL-56 to RHEL-58
- **Source:** read in the installer sources of the `rhel-9` and `rhel-10`
  branches. Not proved by a live installation.
- **Code on main:** `internal/anaconda/subscription_source.go`

## `--server-hostname` runs a script that nothing verifies

`rhsm --server-hostname=<host>` makes Anaconda treat the host as a Satellite.
It fetches `/pub/katello-rhsm-consumer` over plain HTTP, with verification off,
and runs the result as root. It does so in the installer and again in the
chroot of the installed system. The script installs the Satellite CA and edits
`rhsm.conf`.

The installer's own switch against it is the prefix `not-satellite:` on the
host name. The installer then downloads nothing. It strips the prefix and sets
only `server.hostname`, the proxy keys and `rhsm.baseurl`. An installer older
than the prefix passes it to RHSM as part of the host name, which fails.

## What a `%pre` must then set itself

- `server.prefix`: the hosted default is `/subscription`, a Satellite serves
  `/rhsm`.
- `server.port` and `rhsm.repo_ca_cert`.

Set them before registration through the RHSM D-Bus object `Config`
(`com.redhat.RHSM1`, `/com/redhat/RHSM1/Config`). The service verifies its
server against every PEM file in `/etc/rhsm/ca`.

**dasbus trap:** dasbus resolves a member name to the standard interfaces
first, and `Config` names `Get`, `GetAll` and `Set` as
`org.freedesktop.DBus.Properties` does. A call through a bare proxy then treats
the key as an interface name and fails, while `SetAll` reaches RHSM. Pass
`interface_name="com.redhat.RHSM1.Config"`, as Anaconda does.

## Order in the installer

`%pre` scripts run. Then the Kickstart is parsed with its includes. Then the
registration thread starts, when the organization and an activation key are
present. Registration passes empty options, so no content view can be named
there: the activation key selects it.

## What reaches the installed system

The installer copies the entitlement certificates, the consumer key and
certificate, `redhat.repo` and `rhsm.conf`. It copies **nothing** from
`/etc/rhsm/ca`. A Satellite CA must be copied by the Kickstart, for example in
`%post --nochroot`.

At the log level `DEBUG`, the installer's `rhsm.log` can hold request paths.
Check what the installed system keeps.

## The content view is synced for another path

In the installer, the `releasever` of DNF follows the leading digits of the
boot image: a 9.8 image asks for `.../9.8/...`. An installed system asks for
`.../9/...`. A content view that is synced only for the major version then
fails the setup of the software source, after every `%pre` passed.

The installer reads `/etc/dnf/vars` after it sets the value. So a `%pre` that
writes `/etc/dnf/vars/releasever` sets the path (RHEL-57). This holds for the
content of a registration. For an install tree given by its URL, the installer
takes the version of that tree instead. DNF documents the file; no document of
Red Hat was found that supports it in the installer.

Such a view offers no minor either: `subscription-manager release --list` fails
or names none, and `release --set 9.8` is refused. The view is then the pin. The
code on main unsets the release in that case (RHEL-58). A view that is already at
9.9 installs 9.9, and no later pin takes that back (RHEL-57).

## Tools a `%pre` can use here

`mkdir`, `chmod`, `cat`, `rm`, `curl`, `nmcli` and `python3` with `dasbus`. Not
`install(1)`. See [installer runtime](installer-runtime.md).
