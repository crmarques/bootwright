# RHEL subscriptions, updates and host settings

- **Extension:** `rhel` (rules `RHEL-n`; it raises the core codes `os.*`)
- **Add-ons:** `rhel-update` (role `hostUpdate`), `rhel-hostname`,
  `rhel-ssh-sources`, `rhel-time-sync` and `tuned-profile`
- **Owns:** Registration, update modes, FIPS, disk encryption and day-2
  changes of a RHEL host
- **Related:** [RHEL installs](install.md), `infra/os.md`,
  add-on playbooks (`gitops/playbooks.md`),
  `gitops/bindings.md`, `trust/secrets.md`
- **Background:** `knowledge_base/machines/anaconda-satellite-registration.md`

## Model

`config.subscription` of a `MachineOS` says how a system registers: an
organization, an activation key and an optional Satellite. It has no step of
its own. Without a Satellite, the system registers with Red Hat's hosted
service. On a Satellite, the activation key also selects the content view and
the lifecycle environment.

The tool and vendor document of each effect are in
[vendor tools](vendor-tools.md).

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Registration | The consumer UUID that Bootwright recorded (RHEL-31). It cannot carry an owner mark. | The system reports no consumer. |

After a `lifecycle/reconstruction.md` a registration is
`foreign`: a person removes it with the vendor tool.

### Add-ons

A day-2 change of a RHEL host is an add-on run on its Machine, installed or
`provided` (OS-39, DEC-78, DEC-79).

| Add-on | Target | Delivers | Purpose |
| --- | --- | --- | --- |
| `rhel-update` | Machine, repeatable | | Pin and update RHEL 9 to one minor from Satellite before a cluster installation, optionally moving the registration to the declared Satellite (OS-67). |
| `rhel-time-sync` | Machine | `timeSync` | Set the chrony time servers (OS-63). |
| `rhel-hostname` | Machine | `hostName` | Set the static and kernel host name (OS-64). |
| `rhel-ssh-sources` | Machine | `sshSources` | Limit SSH to declared sources and the controller with firewalld (OS-65). |
| `tuned-profile` | Machine | `tunedProfile` | Apply a tuning profile with `tuned-adm`. |

A later update is one `rhel-update` binding per maintenance window, ordered
with `dependsOn.sameTargetRefs`. The SELinux mode of a `provided` Machine stays
with its owner, and so does its registration unless a binding moves it.

## Rules

### Registration

- **OS-28** Where the `MachineOS` has `config.subscription`, the installer MUST
  register the system with the Kickstart `rhsm` command, to Red Hat's hosted
  service or to the Satellite that `config.subscription.satellite` declares.
- **OS-21** Where the `MachineOS` of a clone has `config.subscription`,
  Bootwright MUST register the clone after its first boot with
  `subscription-manager register` over the lifecycle login.
- **OS-29** For a Satellite, Bootwright MUST give the installer the CA bundle
  and the RHSM settings of the Satellite over verified TLS.
- **RHEL-56** For a Satellite, the Kickstart MUST copy that CA bundle in a
  `%post --nochroot` to `/etc/rhsm/ca/satellite-ca.pem` of the installed system,
  owned by root, with mode `0644` and the SELinux label of its folder. The
  setting `rhsm.repo_ca_cert` names it. The installer itself copies the
  registration and `rhsm.conf`, but no CA. A clone gets the same file and
  setting before it registers (OS-21). The proof of the registration (RHEL-13)
  MUST include an answer of the Satellite to the installed system, with its
  certificate verified.
- **RHEL-57** Where `config.packageSource` is `subscription` with a Satellite,
  the `%pre` MUST write the major of `version`, for example `9`, into
  `/etc/dnf/vars/releasever` of the installer. An installed system without a
  release pin asks for the same content. Without it, the installer asks for the
  release of its boot medium, such as `9.8`, and a content view that holds only
  `9` stops the install. So the content view decides which minor is installed.
  Under `none` and `release`, its content for the major MUST NOT be newer than
  `version`: a later pin (OS-35) takes no package back. Otherwise RHEL-13 fails
  the install, and the message MUST name both minors and the content view.
- **OS-30** For a Satellite, Bootwright MUST NOT let the installer download or
  run the Satellite's provisioning script.
- **OS-58** For a Satellite registration, Bootwright MUST use an authenticated
  `https` content URL on the declared Satellite or Capsule host, verified
  against its selected trust bundle. It refuses a different host, credentials
  in the URL or a missing bundle (`input.invalid`).
- **OS-31** Bootwright MUST NOT run `subscription-manager clean` or pass
  `--force` or `--insecure` to `subscription-manager`.
- **OS-33** Bootwright MUST use the `config.subscription` of a `MachineOS` only
  to register a RHEL system that Bootwright installs with it. A move under
  OS-67 takes its organization, activation key and CA bundle as Secret inputs
  of its binding, which may name the Secrets that a `config.subscription`
  names.
- **RHEL-27** Where the registration goes through the Proxy of the selected
  `EgressProfile`, Bootwright MUST write the address of that Proxy, without
  credentials, as the proxy settings of `rhsm.conf`.
- **RHEL-28** The installer MUST use that Proxy for the registration
  (`rhsm --proxy`) and for every package that it downloads from the
  subscription content.
- **RHEL-29** The registration destinations are the Satellite host and its
  content host or, without a Satellite, `subscription.rhsm.redhat.com` and
  `cdn.redhat.com`. When `noProxy` covers all of them, the registration is
  direct with verified TLS. When it covers none, it goes through the Proxy. A
  bypass for only one of them MUST be refused before boot.
- **RHEL-30** When a registered system first answers, Bootwright MUST record
  the consumer UUID that `subscription-manager identity` reports, and its
  registration server (OS-32).
- **RHEL-31** `undo` MUST run `subscription-manager unregister` (OS-50) only
  when the system reports the recorded consumer UUID, its consumer certificate
  names that UUID, and its root-only registration record names the same
  install request. Afterwards it MUST verify that the consumer certificate is
  gone (OS-51). Then it does what OS-55 asks.
- **RHEL-32** The only registration changes of an add-on of this extension
  MUST be the move of OS-67, which a binding asks for by naming the server
  that it replaces, and the view change of RHEL-36 (OS-66).
- **RHEL-33** A new or changed URL or key URL of a configured repository, or
  host name of a Satellite, MUST be a `trust` effect.
- **RHEL-34** A Satellite that an object declares MUST count as a declared
  source of the packages that it serves (TRUST-3).

For `os.registration-unreachable`, the message names the consumer UUID and the
registration server. An operator removes a consumer by hand with the
Satellite's own tools or in the Red Hat Hybrid Cloud Console.

### Update mode

DEC-80 gives the reasons. The default of `config.updates.policy` is `release`.

- **OS-34** Where `config.updates.policy` is `none`, Bootwright MUST NOT update
  packages after the installer ends.
- **OS-35** Where `config.updates.policy` is `release`, Bootwright MUST pin the
  release to the `version` of the `MachineOS` before it runs
  `dnf upgrade --refresh`.
- **RHEL-58** If a Satellite does not offer that release, or lists none,
  Bootwright MUST remove any pin instead, and say so in the log of the step. The
  content view of the activation key then holds the minor, and RHEL-13 proves
  it. If Red Hat's hosted service does not offer the release, the step MUST fail
  (`apply.step-failed`).
- **OS-36** Where `config.updates.policy` is `latest`, Bootwright MUST remove
  any release pin before it runs `dnf upgrade --refresh`.
- **OS-37** When an update changed packages, Bootwright MUST reboot the system
  before it proves the install.
- **OS-38** If `config.updates.policy` is `release` or `latest` and the
  `MachineOS` has neither `config.subscription` nor a repository under
  `config.repositories.configure`, Bootwright MUST refuse the `MachineOS`
  (`os.invalid`). The remedy is one of them, or the mode `none`.

### FIPS and disk encryption

- **OS-40** Where `security.fips.enabled` is `true`, Bootwright MUST boot the
  installer with `fips=1`.
- **RHEL-54** Where `security.fips.enabled` or `config.template.requireFIPS` is
  `true`, `validate` MUST give only FIPS-approved SSH key types, never Ed25519.
  So no Ed25519 host key is generated (OS-41), and an Ed25519 lifecycle key is
  refused (OS-42): declare an RSA or ECDSA key.
- **OS-43** Where `security.diskEncryption` is declared, Bootwright MUST make
  the installer encrypt the root disk with LUKS2, bind it to the TPM2 with
  clevis, and put the recovery passphrase in a second key slot.
- **OS-44** If `unlock.tpm2.pcrIds` holds 4, 8 or 9, Bootwright MUST refuse
  the `MachineOS` (`os.invalid`).

An update of the kernel or the boot loader changes PCRs 4, 8 and 9. A disk
sealed to them then waits for the recovery passphrase at the console.

### `rhel-update`: release and view

- **RHEL-35** The descriptor of `rhel-update` MUST state
  `spec.role: hostUpdate`, and its step `provesStop: true`, which OS-68 makes
  true (PACKAGES-72). Its first use in a context names root on the
  Machine and the lock of OS-68 (TRUST-46).
- **OS-61** The add-on MUST require an existing registration, the selected
  Satellite content view and an offered exact minor. It refuses a downgrade, a
  major change, or an earlier minor without explicit permission
  (`allowEarlierMinor`). It keeps ownership unchanged, and the registration
  unless OS-67 moves it.
- **RHEL-36** With an explicit `lifecycleEnvironment` and `contentView`, the
  add-on may replace one assigned environment and view with Subscription
  Manager. It MUST do so in this order:

  1. Verify the consumer, the content source and that the exact destination is
     available. Refuse ambiguous assignments and unavailable destinations.
  2. Change the assignment and refresh.
  3. Check again the same consumer, organization and requested assignment, and
     verify the resulting single assignment and the repository origins.
  4. Verify the minor against the new view, and only then pin.

- **RHEL-37** The add-on MUST compare `https` repository origins by
  case-insensitive host name and effective port (default 443). It requires the
  exact content path prefix of `contentBaseURL`, ending at a segment boundary,
  and verifies the assigned view.
- **RHEL-38** When an enabled repository comes from another origin or path,
  the refusal (`unknown:repo-host`, `unknown:repo-port`, `unknown:repo-path`)
  MUST name the repository ID, the found and the expected origin. An origin is
  `https://` with the lower-case host name and a port other than 443, and
  nothing else. The ID matches `[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}`.
- **RHEL-39** The remedy of RHEL-38 MUST first offer `reregisterFrom` with the
  host's current Subscription Manager server, which moves the host (OS-67).
  Then it offers `contentBaseURL` set to the host's own `rhsm.baseurl`, for a
  host that uses a Capsule or another name of that Satellite. Its next step
  MUST be the input change and `bootwright apply`, not `preflight --observe`.
- **RHEL-44** Observed preflight and `apply` MUST name the failed prerequisite
  without host output. They tell apart an unsupported environment operation, a
  failed query and an ambiguous assignment. For an unavailable minor, they
  tell apart a check of the current registration, without an assignment
  request, and one of the declared destination. When a server cannot change
  environments, the operator assigns the destination in Satellite.
- **OS-62** On approval the add-on MUST pin the release and upgrade all
  eligible packages from that view with DNF. It verifies the transaction
  before it commits it. After package changes it reboots through the operating
  system and proves a new boot, the release, the pin and a settled solver
  before dependents start. A completed binding MUST NOT start another
  transaction when content changes. An interrupted action with uncertain
  results needs the operator's review.

### `rhel-update`: Satellite login

- **RHEL-40** When a move of the assignment needs a Satellite user, the add-on
  MUST take it only from a dedicated bound `usernamePassword` Secret, with the
  authorization on demand of
  SECRETS-76. It uses the login
  only to list and assign destinations on the selected host, never the SSH
  login or the activation key instead. The login never appears in arguments,
  environment variables, receipts, logs or observation results.
- **RHEL-41** The add-on MUST type the username and the password at the
  `Username:` and `Password:` prompts of `subscription-manager`, on a new
  pseudo-terminal that is its controlling terminal, with echo off, within the
  command's limit of 120 seconds (DEC-151). The tool refuses a login on a pipe
  and may still exit 0.
- **RHEL-42** Output that says that the command requires user credentials, or
  a parameter in non-interactive mode, MUST count as a failure whatever the
  exit status. Without a login, the add-on then requests one. With a login
  whose prompts did not come, or whose prompt returns after both answers, it
  is `unknown:login-prompt`.
- **RHEL-43** The add-on MUST classify every failed `subscription-manager`
  command from its output, which is never shown, whether or not the command
  carries a login. It MUST NOT report a connection failure as a bad login.

  | Output | Check |
  | --- | --- |
  | Refused connection, unreachable server or timeout | `unknown:server-unreachable` |
  | TLS verification failure | `unknown:server-trust` |
  | Proxy failure | `unknown:server-proxy` |
  | Refused credential | `unknown:login-refused` |
  | Permission refusal of a command that carries a login | `unknown:login-permission` |

  Each hint names the likely cause and what to check on the host. The next
  step of a `server-*` check names that check, and then
  `bootwright operation resume` or `bootwright apply`.

### `rhel-update`: host lock

- **OS-68** The observer MUST answer only while it holds
  `/run/bootwright/rhel-update.lock` on the host, taken without waiting. Every
  apply of the add-on holds that lock for its whole module run, and every
  process that the module starts MUST inherit the locked descriptor, so a
  child that outlives the module keeps the lock. When another process holds
  it, the observer MUST answer `unknown:running` and read nothing else, so the
  step stays `unknown` (SAFETY-39).
- **RHEL-45** That block MUST say that an earlier `rhel-update` module still
  runs on the named Machine. Its next command MUST be the `operation resume`
  of the operation whose attempt of this step is unfinished. Without such an
  attempt, it says to wait for the other run to end and then apply. Bootwright
  never stops that module and never breaks the lock.

Because of this lock, the step declares that its observation shows its remote
work (SAFETY-67). The step of no other add-on of this extension does.

### `rhel-update`: move to another Satellite

- **OS-67** Where the binding sets `reregisterFrom`, the add-on MUST move a
  registration on that Subscription Manager server to the `contentBaseURL`
  host before the checks of OS-61, with the steps of RHEL-48 (DEC-147). It
  requires the bound Secrets `organization` and `activationKey` (`token`) and
  `satelliteTrust` (`caBundle`), and a `reregisterFrom` other than the
  `contentBaseURL` host. A pending move is `partial`.
- **RHEL-46** The add-on MUST read `/etc/rhsm/rhsm.conf` itself and decide by
  this table:

  | The host | Result |
  | --- | --- |
  | Its server is the `contentBaseURL` host, and it has a consumer certificate. | It stays registered, without an effect. |
  | Its server is neither that host nor `reregisterFrom`, or `server.insecure` is on. | Refused (`registration-server`). |
  | It has no consumer. | Refused, unless its server is still `reregisterFrom` or its receipt records an interrupted move. |
  | Its receipt is unreadable or malformed. | Refused (`receipt`). |
  | It returned to `reregisterFrom` after a completed move. | A new move, observed `absent`. |
  | It is unregistered or on another server after a completed move. | Refused (`registration-left`). |

- **RHEL-47** Before any change, apply MUST prove read-only that `/rhsm/status`
  on the `contentBaseURL` host and port answers over TLS. The bound bundle
  alone verifies it, with host name checking, and through the proxy of
  `rhsm.conf` unless `no_proxy` exempts the host. Otherwise it refuses
  (`registration-precheck`).
- **RHEL-48** The add-on MUST move the registration in this order:

  1. Record a root-only receipt.
  2. Run `subscription-manager unregister` and require the consumer
     certificate to be gone.
  3. Write the bundle as the root-owned
     `/etc/rhsm/ca/bootwright-satellite.pem`, refusing an unsafe directory.
  4. Run `subscription-manager config` with the server, port, prefix `/rhsm`,
     `server.insecure=0`, `rhsm.baseurl` and that CA.
  5. Register with the RHSM D-Bus call `RegisterWithActivationKeys`, with
     connection options that name that host, port and handler `/rhsm`.
  6. Prove a consumer certificate whose identity is the returned consumer, and
     an RHSM server equal to the `contentBaseURL` host.
  7. Run `subscription-manager refresh` before any repository inspection.
     Then apply OS-61 and OS-62 to the new registration.

- **RHEL-49** The move MUST NOT install or remove `katello-ca-consumer`, and
  MUST NOT put the organization or the key in arguments, environment
  variables, receipts, logs or observation results. OS-31 holds for it.
- **RHEL-50** An interrupted move MUST resume from its receipt without a second
  unregistration, also toward a changed `contentBaseURL`. The update receipt
  binds the consumer that it updated and ignores `reregisterFrom`.
- **RHEL-51** Every failure after the unregistration MUST say that the host is
  unregistered. Without service text, it tells apart an unreachable service,
  failed TLS verification against the CA files in `/etc/rhsm/ca`, a DMI UUID
  collision, a refused activation key and a failed refresh.
- **RHEL-52** The add-on MUST never restore the earlier registration, and MUST
  leave the earlier server's CA files in `/etc/rhsm/ca`.
- **RHEL-53** The step `update` MUST declare `trust` with the action
  `re-register`, the `inputRef` `reregisterFrom` and the shown input
  `contentBaseURL`, so that a move is a `trust` effect (PACKAGES-58).

When the earlier server cannot be reached, `unregister` fails and the host
stays registered there. The operator then runs `subscription-manager clean` as
root, which keeps `rhsm.conf` naming `reregisterFrom`, and runs `apply` again.

A changed `contentBaseURL` while a move is pending blocks the step with
`apply.pending-object` (PLAN-30). Finish the move with the original
`contentBaseURL`, then set `reregisterFrom` to that server for the next move.
Only a step whose record holds the changed request resumes toward the new
destination.

### Day-2 host settings

These add-ons change one setting of a running RHEL host. Each is not
repeatable and has no `undo`. Its read-only observer answers `present`,
`absent`, `partial` or `unknown`. They never install or register the host.
Where the `MachineOS` of the Machine has the same setting, use the add-on only
for a later change or for a `provided` Machine (MACHINES-5).

- **OS-63** `rhel-time-sync` MUST make the `server` lines of `/etc/chrony.conf`
  equal the declared servers, replacing every `server`, `pool` and `peer` line
  and keeping all other lines, and MUST enable and restart `chronyd`. It
  refuses a host without the `chrony` package, or where `systemd-timesyncd`,
  `ntpd`, `ntpsec`, `openntpd` or `timemaster` is enabled or active. It is done
  only when `timedatectl` reports a synchronized clock within 180 seconds.
  Otherwise it MUST put back the previous file and service state, and fail the
  step.
- **OS-64** `rhel-hostname` MUST set the static and the kernel host name to the
  declared name with `hostnamectl set-hostname`. It MUST refuse a name that is
  not a lower-case DNS name of at most 253 characters with labels of at most
  63. It is done only when both names read back equal to it.
- **OS-65** `rhel-ssh-sources` MUST make firewalld accept SSH only from the
  declared addresses and from the address of its own SSH session, with the
  rich rules of RHEL-5, in the zone that carries that session.

  | Subject | Behavior |
  | --- | --- |
  | Refuses | firewalld is not running, the session address cannot be read, or a declared source is no address or CIDR. It MUST NOT start or install firewalld. |
  | Order | It MUST add every accept rule before the reject rule. |
  | Removes | It MUST remove only rules of that exact shape that the declaration no longer holds. |
  | Saves | It MUST save the result to the permanent configuration. |

## Kinds

- `MachineOS/implementation.yaml`: the `config` fields `subscription`,
  `updates` and `repositories` of a `MachineOS`. Every field is `initial`.
