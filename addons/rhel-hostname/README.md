# rhel-hostname

Sets the static and the kernel host name of a RHEL host. It is the day-2 way
to name a [provided](../../specs/base/machines.md) Machine, for example a Ceph
tiebreaker, and to rename an installed one
([OS-64](../../specs/base/os.md#day-2-host-settings)).

## What it installs

It installs no package. The step `hostname` runs `hostnamectl --static` and
reads the kernel name. When both equal the input, it changes nothing.
Otherwise it runs `hostnamectl set-hostname <name>` and reads both names again
as proof. A name that is not a lower-case DNS name (at most 253 characters,
labels of at most 63 lower-case letters, digits and hyphens that neither start
nor end with a hyphen) is refused before any change.

The read-only observer answers `present` when both names equal the input and
`absent` otherwise. A host that cannot be read answers `unknown:<check>`.

## Inputs

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `hostname` | value | string | yes | reaches Bootwright | The lower-case DNS name to set. |

## What it delivers

- Capability `hostName` on the machine. It counts as delivered when the flow
  is done. A machine has no ready checks.
- No outputs.

## What a removal leaves behind

The name stays. The add-on has no `undo`. To change it, bind the add-on again
with another `hostname`.

## Limits

- It does not edit `/etc/hosts`, DNS records, certificates or a Ceph host
  name that cephadm recorded earlier. Change a Ceph host name before it joins
  the cluster.
- It does not take the name from the Machine. Give the name in the binding.
- It checks the name only when a run happens.

## Not verified

No part of this package has run against a host. Check these facts before the
first use:

- `hostnamectl --static` prints the static name, and prints nothing when none
  is set, on RHEL 9.
- `hostnamectl set-hostname` sets the kernel name at once on RHEL 9, so the
  proof reads the same name from `uname`.
