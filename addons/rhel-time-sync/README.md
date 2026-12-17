# rhel-time-sync

Sets the time servers of a RHEL host and proves that its clock synchronizes.
It is the day-2 way to change the servers of a
[provided](../../specs/base/machines.md) Machine or of an installed one after
its install ([OS-63](../../specs/base/os.md#day-2-host-settings)).

## What it installs

It installs no package. The step `time` runs on the target machine as root.
It refuses a host where `systemd-timesyncd`, `ntpd`, `ntpsec`, `openntpd` or
`timemaster` is enabled or running, and a host without the `chrony` package.
It replaces every `server`, `pool` and `peer` line of `/etc/chrony.conf` by
one `server <name> iburst` line for each input, at the place of the first
removed line, and keeps every other line, the file mode, the owner and the
SELinux label. Then it enables and restarts `chronyd` and reads
`timedatectl show --property=NTPSynchronized` every 5 seconds for up to 180
seconds. When the clock does not synchronize, it writes the former file back,
restores the former enabled and running state of `chronyd` and fails the step.
When the file, the service and the clock already match, it changes nothing.

The read-only observer answers `absent` when the file differs from the
request, `present` when it matches, `chronyd` is enabled and running and the
clock is synchronized, and `partial` when the file matches and one of the
others does not. A host that cannot be read answers `unknown:<check>`.

## Inputs

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `servers` | value | list | yes | reaches Bootwright | One to sixteen distinct time servers: DNS names or IP addresses, as strings. |

## What it delivers

- Capability `timeSync` on the machine. It counts as delivered when the flow
  is done. A machine has no ready checks.
- No outputs.

## What a removal leaves behind

The servers stay. The add-on has no `undo`. To change them, bind the add-on
again with other `servers`.

## Limits

- It does not install `chrony`. On a machine that Bootwright installs, the
  profile packages own it; on a provided machine, its owner does.
- It does not take a managed `NTPServer` by reference. Give the address that
  the NTPServer answers on.
- It does not set the time zone, `makestep`, `allow` lines or keys.
- It checks the file only when a run happens. It does not watch for a later
  change by hand.

## Not verified

No part of this package has run against a host. Check these facts before the
first use:

- `timedatectl show --property=NTPSynchronized --value` prints `yes` on RHEL 9
  once chronyd has selected a source.
- `systemctl is-enabled` and `is-active` print the words that the module
  compares (`enabled`, `active`) for chronyd and `disabled`, `inactive` or an
  error for a unit that does not exist.
- The shipped `/etc/chrony.conf` of RHEL 9 holds a `pool` line that the step
  replaces.
