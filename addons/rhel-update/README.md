# rhel-update

Run one approved package update on a registered RHEL 9 machine before
cluster installation. A provided machine keeps its OS, disks and SSH
identity, and its registration unless the binding moves it (see
[Moving the registration](#moving-the-registration)). Arrange a
maintenance window and working remote sudo.
The playbook reboots the OS after package changes. Do not target a running
cluster or the controller. This package does not coordinate quorum or drains.

## Inputs

Supply the exact minor as a string in `release` and set `allowEarlierMinor`
to allow an upgrade from a lower RHEL 9 minor. Supply the HTTPS Satellite
`contentBaseURL` and the `contentView` label. By default, the host must already belong
to that view. Set `lifecycleEnvironment` to the exact destination label
to authorize changing the enrolled machine’s environment and view using [Subscription Manager](https://docs.redhat.com/en/documentation/red_hat_satellite/6.18/html/managing_content/managing-content-views-and-content-view-environments).
The exact pair must be available to the organization. The add-on
refuses multiple assignments. It changes the consumer and organization only
by moving the registration.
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
uses the stored value. When the Secret has no value, an interactive apply
asks for the login before its first change whenever this step may run,
and never stops to ask later. A prompt never saves credentials. If
Satellite refuses the login, the step blocks with `secrets.login-refused`
and `operation resume` asks again. For unattended runs, use
`bootwright secret set` before starting. Grant only
permission to list the available views and change this host's assignment.
Bootwright sends the login to the enrolled host only for a pending move.
The host's verified RHSM server must match the declared content endpoint.
Subscription Manager refuses a login on a pipe, so the add-on types the
two single-line fields at its `Username:` and `Password:` prompts on a
private terminal, with echo off. The values never appear in arguments,
environment or kept output. If the prompts do not come, the step blocks
with `login-prompt`.
Alternatively, move the host in Satellite and refresh its subscription
before preflight. An already assigned host needs no user login.

## Moving the registration

A host registered to another Satellite or Capsule fails the source checks
with `repo-host`. To move it, set `reregisterFrom` to the host name that
`server.hostname` in `/etc/rhsm/rhsm.conf` names now. Bind the
declared Satellite's `organization` and `activationKey` (`token`) and
`satelliteTrust` (`caBundle`) Secrets; the Secrets of the `Entitlement`
that installs the other machines fit. The plan lists the move as a
`trust` effect `re-register` that names the Machine, `reregisterFrom`,
`contentBaseURL` and the pinned version of each bound Secret, and apply
needs its acceptance id. A new version of a bound Secret asks again.

Before any change, apply requests `/rhsm/status` from the `contentBaseURL`
host and port over TLS verified by the bound bundle alone, with host name
checking. It uses the `rhsm.conf` proxy unless `no_proxy` exempts the
host, and refuses with `registration-precheck` if that fails. Only an
`http` proxy is supported. Then the add-on records a root-only receipt
and runs `subscription-manager unregister` against the earlier server. It
writes the bundle to `/etc/rhsm/ca/bootwright-satellite.pem` and points
Subscription Manager at the `contentBaseURL` host: port, prefix `/rhsm`,
verification on, `rhsm.baseurl` and that CA. Then it registers through
the RHSM D-Bus `RegisterWithActivationKeys` call, the same way Bootwright
registers the machines it installs, with connection options naming that
host, port and `/rhsm`. The organization and key never appear in
arguments, environment, receipts, logs or observations. It never runs
`subscription-manager clean`, `--force` or `--insecure`, and never
installs or removes `katello-ca-consumer`. It proves the new consumer and
the server, runs `subscription-manager refresh` so the content
certificates exist before any repository check, and runs the view, release
and update checks above on the new registration. Repositories of the
earlier view, such as custom products, disappear unless the new view
serves them; select `repositories` accordingly.

A host already registered to the `contentBaseURL` host is left as it is.
A host registered to any other server, or with `server.insecure` on, is
refused (`registration-server`). A host without a consumer is registered
only when its RHSM server is still `reregisterFrom` or the receipt shows
an interrupted move, so an unregistered machine is never enrolled. An
unreadable or malformed receipt is refused (`receipt`).

If the earlier server cannot be reached, `unregister` fails and the host
stays registered there (`unregister`). Run `subscription-manager clean` as
root on the machine, which keeps `rhsm.conf` naming `reregisterFrom`, and
run apply again. If the registration fails afterward, the error says the
host is unregistered. A DMI UUID collision means Satellite already holds a
host with this machine's identity. Remove that stale host record in
Satellite. A failed refresh (`registration-refresh`) leaves the host
registered; the next apply refreshes before anything else. Repeat apply
in each case: the receipt resumes the move without a second
unregistration.

Changing `contentBaseURL` while a move is pending blocks the step with
`apply.pending-object`, because a partial step continues only with its
recorded request. Finish the move with the original `contentBaseURL`,
then set `reregisterFrom` to that server and change `contentBaseURL` for a
second move. A host that returns to `reregisterFrom` after a completed
move is observed `absent`, and the plan asks again before moving it. A
host that is unregistered or on another server after a completed move is
refused (`registration-left`).

The earlier registration is never restored. RHSM trusts every CA file in
`/etc/rhsm/ca`, so a TLS failure (`registration-trust`) names that
directory. The earlier server's `katello-ca-consumer` package and its CA
files stay installed: the package owns them, and removing or reinstalling
it runs scripts that rewrite `rhsm.conf` toward that server. The declared
`server.hostname` and host name checking decide which server RHSM uses.

## Observed preflight

The observer reports which RHEL, registration, release, repository or
receipt check blocked the update. It classifies a failed
`subscription-manager` command from its output, which is never shown.
`server-unreachable` means a refused connection, an unreachable server or
a timeout: check the host's route, DNS, proxy settings and that the
Satellite answers on its rhsm port. `server-trust` is a TLS verification
failure: check the CA files in `/etc/rhsm/ca`. `server-proxy` is a proxy
failure: check the proxy in `rhsm.conf` and root's `HTTPS_PROXY` and
`NO_PROXY`. Only `login-refused` (refused credentials) and
`login-permission` (a permission refusal) blame the login. Satellite
answers `Access denied (HTTP error code 403: Forbidden)` when a correct
login may not change the host's view: grant the user `edit_hosts` in the
organization, register the host with an activation key that assigns the
view, or declare the view the host already has. After the
cause is fixed, run `bootwright operation resume` or `bootwright apply`.
Check the current machine with
`subscription-manager identity`, `subscription-manager release --list`
and `dnf repolist --enabled` as an administrator. Verify the assigned
content view on Satellite. The add-on uses the system Python for DNF.
When changing views the observer checks the current source and offered
environments. Only apply assigns the new view and refreshes the host.
If the requested release is unavailable after assignment, the new view
remains selected. Correct its content in Satellite before retrying.
Without `reregisterFrom` the add-on never unregisters or re-registers a
host. While a move is pending the observer checks only the earlier
registration and the bound Secrets. The destination view and minor are
checked after the move.

When an enabled repository comes from a different Satellite name, port
or content path than `contentBaseURL`, the refusal names the repository
ID, the origin it uses and the origin the binding expects. To move the
host to the declared Satellite, set `reregisterFrom` and bind the
registration Secrets ([Moving the registration](#moving-the-registration)).
A host that uses a Capsule or another name of the declared Satellite
needs `contentBaseURL` set to its own `rhsm.baseurl` instead, shown by
`subscription-manager config --list`. Change the input, import it and
run `bootwright apply`.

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

Every apply holds `/run/bootwright-rhel-update.lock` for its whole module
run, and the observer answers only while it holds the same lock
([OS-68](../../specs/base/os.md#update-mode)). When a command dies and its
module still runs on the host, the observer answers `unknown:running`: the
step stays blocked, names the Machine and the lock, and its next command is
the `operation resume` of the unfinished operation. Bootwright never stops
the module; resume again once it ends.
Successful replay does not pick up later promotions. Use a new binding
ordered with `dependsOn.sameTargetRefs` for another patch window at the
same minor. There is no undo. The release lock, RPMs and receipt remain.

Offline tests cover source, transaction and registration checks against a
fake Subscription Manager. Qualify the repository layout, RHSM release
listing, the D-Bus registration, DNF plugins and SSH reboot on a test host
before production use.
