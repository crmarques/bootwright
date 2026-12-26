# Anaconda runs unverified code, or fails, when it registers with a Satellite

- **Rules:** OS-30, RHEL-56, RHEL-57, RHEL-58, RHEL-67, RHEL-69
- **Source:** the parts marked "seen" ran on physical servers with RHEL 9 and a
  Satellite. The rest is read in the installer sources of the `rhel-9` and `rhel-10`
  branches. No document of Red Hat was found for `not-satellite:` or for the
  `releasever` file in the installer.
- **Code on main-v3:** `internal/anaconda/subscription_source.go`

## `--server-hostname` runs a script that nothing verifies

`rhsm --server-hostname=<host>` makes Anaconda treat the host as a Satellite. It fetches
`/pub/katello-rhsm-consumer` over plain HTTP, with verification off, and runs the result
as root: in the installer, and again in the installed system.

The switch against it is the prefix `not-satellite:` on the host name (seen to work).
The installer then downloads nothing. It strips the prefix and sets only
`server.hostname`, the proxy keys and `rhsm.baseurl`. An installer older than the prefix
passes it to RHSM as part of the host name, which fails.

## What a `%pre` must then set itself (seen)

Put the authority of the Satellite into `/etc/rhsm/ca/<name>.pem`, start `rhsm.service`,
and set these values through the D-Bus object `Config` (`com.redhat.RHSM1`,
`/com/redhat/RHSM1/Config`). Read them back.

| Key | Value |
| --- | --- |
| `server.prefix` | `/rhsm`. The default `/subscription` is for the service of Red Hat. |
| `server.port` | `443` |
| `server.insecure` | `0` |
| `rhsm.repo_ca_cert` | The file of the authority |

**Trap of dasbus (seen):** the console says `Running pre-installation scripts` and then
`ScriptError`. dasbus resolves a member name to the standard interfaces first, and
`Config` has `Get`, `GetAll` and `Set` like `org.freedesktop.DBus.Properties`. Pass
`interface_name="com.redhat.RHSM1.Config"` to `get_proxy`.

## `Error setting up software source` (seen)

The installer asks for the release of its own image: a 9.8 image asks for `.../9.8/...`.
A content view that is synced only for the major version offers `.../9/...`. Then the
setup of the software source fails after every `%pre` passed. The cause was concluded
from the screen and the content view, not from a log.

A `%pre` that writes `9` into `/etc/dnf/vars/releasever` helps. The installer reads this
file after it set its own value. For an install tree given by its address, the installer
takes the version of that tree instead.

Such a view decides which minor is installed: one that is already at 9.9 installs 9.9,
and no later pin takes that back (seen).

When the error comes back, read `/tmp/packaging.log` and `/tmp/dnf.librepo.log`.

## `RegistrationError` with only a host name (seen)

`anaconda.log` says `RegistrationError: old-name.example.com` and nothing else. The
Satellite answered 422 `Validation failed: The DMI UUID of this host (...) matches other
registered hosts: old-name.example.com`. RHSM cuts everything up to the last `: ` of the
text. The whole sentence is only in `/var/log/rhsm/rhsm.log`. Seen with a real installer
and a stand-in for the Satellite.

## Order in the installer

`%pre` scripts run. Then the Kickstart is parsed with its includes. Then the
registration starts, when the organization and an activation key are there. No content
view can be named: the activation key selects it.

## What reaches the installed system

The installer copies the entitlement certificates, the consumer key and certificate,
`redhat.repo` and `rhsm.conf`. It copies **nothing** from `/etc/rhsm/ca`. Copy the
authority in a `%post --nochroot`.

After the install: [registration of a running system](satellite-registration.md).
