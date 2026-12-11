# tuned-profile

Sets the TuneD profile of a machine.

## What it installs

It installs no package and no Kubernetes resource. It runs the vendor's
`tuned-adm` command on the target machine. The step `profile` first checks
that the `tuned` service is enabled and running, and fails otherwise. It reads
the active profile with `tuned-adm active`. If it differs from the input, the
step runs `tuned-adm profile <name>`. Then it runs `tuned-adm active` until it
shows the profile, as proof. If the profile is already active, the step
changes nothing.

The read-only observer checks the service and the active profile. An
unrecognized or unsuccessful answer blocks changes. A different active
profile permits a retry with the same requested name. No cleanup runs.

The machine must already have the `tuned` package and its service. On a
machine that Bootwright installs, that install owns the package. This add-on
does not install it.

## Inputs

| Name | Group | Type | Required | Goes to | Meaning |
| --- | --- | --- | --- | --- | --- |
| `profile` | value | string | yes | reaches Bootwright | A profile that `tuned-adm list` shows on the machine, for example `throughput-performance`. One profile name. |

## What it delivers

- Capability `tunedProfile` on the machine. It counts as delivered when the
  flow is done. A machine has no ready checks.
- No outputs.

## What a removal leaves behind

The profile stays active. The add-on has no `undo`. To change it, bind the
add-on again with another `profile`, or run `tuned-adm` on the machine.

## Limits

- On a provided Machine, the tuned package and an enabled tuned service are
  the owner's job. The step fails when the service is not enabled and running.
- It takes one profile name. It does not take a list of profiles.
- It does not create custom profiles. The profile must exist on the machine.
- It checks the profile only when a run happens. It does not watch for a later
  change by hand.
- It does not tune anything itself: the effect is what the profile does.

## Not verified

No part of this package has run against a cluster or a host. These vendor
facts come from the vendor's documentation or from the behavior of the
current product. Check them before the first use:

- `tuned-adm active` prints the line "Current active profile: <name>" on the
  tuned version of RHEL 9. The step matches that exact text. If a version adds
  a different prefix, the comparison always sets the profile and the wait
  fails.
- `tuned-adm profile` exits non-zero for a profile that `tuned-adm list` does
  not show. The step relies on this to fail on an unknown name.
- The `tuned` package and its service are present and enabled on a RHEL
  machine that Bootwright installs (the example profile `rhel-ceph-node`
  installs `tuned`). On that machine, `systemctl is-enabled tuned.service`
  prints `enabled` and `systemctl is-active tuned.service` prints `active`.
