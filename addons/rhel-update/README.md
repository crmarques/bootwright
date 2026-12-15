# rhel-update

Run one approved package update on a registered RHEL 9 machine before
cluster installation. A provided machine keeps its OS, disks, registration
and SSH identity. Arrange a maintenance window and working remote sudo.
The playbook reboots the OS after package changes. Do not target a running
cluster or the controller. This package does not coordinate quorum or drains.

## Inputs

Supply the exact minor as a string in `release` and set `allowEarlierMinor`
to allow an upgrade from a lower RHEL 9 minor. Supply the HTTPS Satellite
`contentBaseURL` and the `contentView` label. The host must already belong
to that view. Verify its lifecycle environment, refresh its entitlement and
enable the necessary BaseOS, AppStream and supplemental repositories.
The view must offer the minor through `subscription-manager release --list`
and contain trusted signed RPMs. Install the vendor keys beforehand.

By default every enabled repository must come from the same Satellite
organization, environment and view under the configured content base.
Optional `repositories` selects exact enabled repository IDs for this
transaction. DNF plugins, excludes and module streams remain in effect.
An unavailable source, mixed views, a downgrade or a solver conflict blocks
the update. No registration key or Satellite administrator access is needed.

## Recovery and removal

The observer checks the release, pin and a root-owned receipt under
`/var/lib` keyed by run and request. A recorded transaction awaiting reboot
can resume. After a lost reboot reply the new boot ID prevents a second
reboot. An uncertain package transaction blocks retry. Inspect DNF history,
the installed release and the receipt before manual recovery.
Successful replay does not pick up later promotions. Use a new binding
ordered with `dependsOn.sameTargetRefs` for another patch window at the
same minor. There is no undo. The release lock, RPMs and receipt remain.

Offline tests cover source and transaction checks. Qualify the repository
layout, RHSM release listing, DNF plugins and SSH reboot on a test host
before production use.
