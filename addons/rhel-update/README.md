# rhel-update

Run one approved package update on a registered RHEL 9 machine before
cluster installation. A provided machine keeps its OS, disks, registration
and SSH identity. Arrange a maintenance window and working remote sudo.
The playbook reboots the OS after package changes. Do not target a running
cluster or the controller. This package does not coordinate quorum or drains.

## Inputs

Supply the exact minor as a string in `release` and set `allowEarlierMinor`
to allow an upgrade from a lower RHEL 9 minor. Supply the HTTPS Satellite
`contentBaseURL` and the `contentView` label. By default, the host must already belong
to that view. Set `lifecycleEnvironment` to the exact destination label
to authorize changing the enrolled machine’s environment and view using [Subscription Manager](https://docs.redhat.com/en/documentation/red_hat_satellite/6.18/html/managing_content/managing-content-views-and-content-view-environments).
The exact pair must be available to the organization. The add-on
refuses multiple assignments. It never changes the consumer or organization.
Enable the necessary BaseOS, AppStream and supplemental repositories.
The view must offer the minor through `subscription-manager release --list`
and contain trusted signed RPMs. Install the vendor keys beforehand.

By default every enabled repository must come from the same Satellite
organization, environment and view under the configured content base.
HTTPS hostnames are case-insensitive and an omitted port means 443.
Content paths are case-sensitive. A view switch checks the current
sources before assignment and checks the destination after refresh.
Optional `repositories` selects exact enabled repository IDs for this
transaction. DNF plugins, excludes and module streams remain in effect.
An unavailable source, mixed views, a downgrade or a solver conflict blocks
the update.

Bind `spec.inputs.secrets.satellite` to a dedicated `usernamePassword`
Secret for view changes. If Satellite asks for authorization, Bootwright
uses the stored value or prompts interactively when the Secret has no
value. A prompt never saves credentials. For unattended runs, use
`bootwright secret set` before starting. Grant only
permission to list the available views and change this host's assignment.
Bootwright sends the login to the enrolled host only for a pending move.
The host's verified RHSM server must match the declared content endpoint.
Subscription Manager reads the two single-line fields from a private pipe.
Alternatively, move the host in Satellite and refresh its subscription
before preflight. An already assigned host needs no user login.

## Observed preflight

The observer reports which RHEL, registration, release, repository or
receipt check blocked the update. Check the current machine with
`subscription-manager identity`, `subscription-manager release --list`
and `dnf repolist --enabled` as an administrator. Verify the assigned
content view on Satellite. The add-on uses the system Python for DNF.
When changing views the observer checks the current source and offered
environments. Only apply assigns the new view and refreshes the host.
If the requested release is unavailable after assignment, the new view
remains selected. Correct its content in Satellite before retrying.
The add-on never unregisters or re-registers a host.

When an enabled repository comes from a different Satellite name, port
or content path than `contentBaseURL`, the refusal names the repository
ID, the origin it uses and the origin the binding expects. A host that is
registered with another Satellite name or a Capsule needs `contentBaseURL`
set to its own `rhsm.baseurl`, shown by `subscription-manager config
--list`. Otherwise re-register the host to the declared Satellite. Change
the input, import it and run `bootwright apply`.

A server without multi-environment support can list available views but
cannot switch a registered host through Subscription Manager. Assign the
requested view in Satellite, run `subscription-manager refresh` on the
host and repeat observed preflight. For this specific capability refusal,
the add-on verifies the existing single assignment through the consumer
identity and matching repository origins. Other query failures block the
operation.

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
