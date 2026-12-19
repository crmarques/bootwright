# Operating systems

- **Area:** `os` (rules `OS-n`, codes `os.*`)
- **Owns:** `MachineImage`, `MachineInstallProfile` and `Entitlement` for RHEL
  installation, registration and updates
- **Related:** [machines](machines.md), [providers](providers.md),
  [environment](../api/environment.md), [trust](../trust/trust.md)

## Model

| Kind | Declares | Used by |
| --- | --- | --- |
| `MachineImage` | The install media: a catalog artifact, or an HTTPS URL. | A `MachineInstallProfile`. |
| `MachineInstallProfile` | The RHEL version, the image, the package source, the update mode, the proxy and time servers, the partitioning, the packages, the security settings and the registration. | A Machine with `spec.os.install.profileRef`. |
| `Entitlement` | How a RHEL system registers: the organization, the activation key, and an optional Satellite. | A `MachineInstallProfile`. |

One [install step](../lifecycle/plan.md) requires the Machine and its
managed dependencies. The media method also requires an `ArtifactServer`.
The order is fixed.

1. Make an install id and record it as intent. Generate the SSH host keys.
2. Derive the Kickstart and build the install image with `mkksiso`.
3. Publish the install image and the private files on the artifact server.
4. Boot the installer in the provider's way ([machines](machines.md)). The
   installer partitions, installs, registers and writes the owner mark. Then
   it powers the machine off.
5. Eject the media and boot the installed disk.
6. Apply the composed NMState of the Machine.
7. Update the packages as the update mode asks.
8. Prove that the install is done, record it, and withdraw what was published.

A declared [vSphere template](#template-clone) replaces parts 2 to 5 with a clone.
[Add-ons](../gitops/bindings.md) wait for installation. These steps never
install or register a [provided Machine](machines.md).

A day-2 change to an operating system, such as its packages, registration,
firewall, SELinux mode, hostname or time servers, is an add-on hop on the
Machine, never a Bootwright step. This holds for installed and provided
Machines alike (DEC-78, DEC-79). The shipped hops are `rhel-update`,
`rhel-time-sync`, `rhel-hostname` and `rhel-ssh-sources`
([day-2 host settings](#day-2-host-settings)). A SELinux mode stays with
the owner of a provided Machine, and so does its registration unless an
`rhel-update` binding moves it (OS-67).

The six Ceph data machines share this profile.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: MachineInstallProfile
metadata:
  name: rhel-ceph-node

spec:
  os:
    version: "9.8"

  installer:
    imageRef: rhel-boot
    packageSource: subscription

    artifactServer:
      serverRef: artifact-server
      endpointRef: ip-https

  subscription:
    entitlementRef: rhel

  updates:
    policy: release

  customizations:
    localization:
      timezone: America/Sao_Paulo

    packages:
      install:
        - podman
        - lvm2
        - chrony
        - firewalld

    repositories:
      subscription:
        enable:
          - rhel-9-for-x86_64-baseos-rpms
          - rhel-9-for-x86_64-appstream-rpms

    services:
      enabled:
        - sshd
        - chronyd
        - firewalld

      disabled:
        - kdump

    security:
      firewall:
        enabled: true

      fips:
        enabled: true

      diskEncryption:
        unlock:
          tpm2: {}

        recoveryPassphraseRef: rhel-luks-recovery
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Install the system | Anaconda with a Kickstart (`autopart`, `clearpart`, `network`, `rhsm`, `%pre`, `%post`). |
| Put the Kickstart in the install image | Lorax `mkksiso`. |
| Boot the installer | The provider's boot path: Redfish virtual media, or the hypervisor, for libvirt `virsh change-media` from the provider's media pool ([machines](machines.md)). |
| Install by a template clone | A vCenter full clone of the template; cloud-init with `guestinfo.metadata` and `guestinfo.userdata`. |
| Register in the installer | The Kickstart `rhsm` command with `--organization`, `--activation-key`, `--rhsm-baseurl`, `--proxy`, and for a Satellite `--server-hostname` with the `not-satellite:` prefix. |
| Trust a Satellite | Its CA bundle in `/etc/rhsm/ca/`, and the RHSM settings `server.hostname`, `server.prefix`, `server.port`, `server.insecure=0` and `rhsm.baseurl`. |
| Register a clone, read and remove a registration | `subscription-manager register`, `subscription-manager identity`, `subscription-manager unregister`. |
| Configure the network of the installed system | `nmstatectl apply` with a checkpoint, `nmstatectl show`. |
| Pin the release | `subscription-manager release --set` or `--unset`; on a system without registration, dnf's `releasever` variable. |
| Update the packages | `dnf upgrade --refresh`. |
| Read the installed version | `VERSION_ID` in `/etc/os-release`. |
| FIPS mode | The `fips=1` installer boot option; `fips-mode-setup --check`. |
| Encrypt the root disk | Kickstart LUKS2 encryption; `clevis luks bind` with the `tpm2` pin. |
| Read a stopped installer | The installer environment's own `sshd`, started by the `%pre` with a forced read-only command; `ssh` from the publication host. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| An installed system | A root-only file identifies the context, Machine and installation. Any recorded install ID must match. | Verified absence of the VM or root disk, a [fresh root disk](machines.md), or verified removal of this installation on the same hardware (OS-55) with no intervening use. |
| A registration | The consumer UUID that Bootwright recorded. The system must report the same UUID. | The system reports no consumer. |
| What an install publishes on the artifact server | The path under this context's own folder that the record names ([services](services.md)). | The path does not exist. |

Bootwright owns the installed system only. A live system without the
expected mark is `foreign` unless a verified removal accounts for it.
An unreadable system stays `unknown`. Power state and missing records
never prove absence. See [recovery](../lifecycle/state.md).

## Rules

### Install

- **OS-1** For `spec.os.install`, Bootwright MUST select exactly one profile
  method. Use Anaconda with a Kickstart derived from the pinned declaration
  for `installer`. Use [a full clone](#template-clone) for `vsphereClone`.
  Media, Kickstart and installer boot rules apply only to `installer`.
- **OS-2** Bootwright MUST build the install image from the declared
  `MachineImage` with Lorax `mkksiso`, with the Kickstart inside it.
- **OS-3** Bootwright MUST NOT put a secret value in the Kickstart or in the
  install image.
- **OS-4** Bootwright MUST boot an installer only on a Machine whose installed
  system observes as `absent`.
- **OS-5** When a field of the profile, the image or the Entitlement changes
  after an install, Bootwright MUST report `apply.initial-field-changed` and
  MUST NOT install again.
- **OS-59** During planning Bootwright MUST show the resolved media digest
  and source of each `MachineImage`. Compare both with the recorded values.
  Treat changed bytes at the same URL as a changed input. Before using the
  image, verify it against the approved digest and block on a mismatch.

  For packaged `spec.artifact` media, `catalog artifact add --sha256`
  identifies the download. `spec.sha256` always identifies the selected
  image. Verify both before staging. A direct `spec.url` supplies raw media.

  A verified URL image is stored as `machine-image-<sha256>`. When the
  declaration pins a digest, use matching catalog bytes first. For an
  unpinned URL, hash the current response when planning a new operation.
  Limit redirects to HTTPS on the same authority. Keep the URL query
  out of diagnostics and catalog metadata.
- **OS-6** Bootwright MUST set the host name of the installed system to the
  Machine's fully qualified name ([machines](machines.md)).
- **OS-7** Bootwright MUST lock the root account of the installed system.
- **OS-8** Bootwright MUST turn off SSH password login on the installed system.
- **OS-9** Where the profile declares `security.ssh.allowedSources`,
  Bootwright MUST make the Kickstart write firewalld rules that accept SSH
  only from those sources and from the controller. See DEC-99.
- **OS-10** Bootwright MUST make the last part of the Kickstart remove every
  copy of the Kickstart from the installed system.
- **OS-11** Where the profile selects an EgressProfile, Bootwright MUST write
  the address of its Proxy, without credentials, as `proxy=` into the `.repo`
  file of each `customizations.repositories.configure[]` entry, and as the
  proxy settings of `rhsm.conf` where the registration goes through the
  Proxy. A repository whose host `noProxy` covers gets an empty `proxy=`.
- **OS-12** Where the profile selects an EgressProfile and the registration
  goes through its Proxy, Bootwright MUST make the installer use it for the
  registration (`rhsm --proxy`) and for every package that the installer
  downloads from the subscription content.

Apply the selected egress profile to each destination separately. The
registration destinations are the Satellite host and its content host or,
without a Satellite, Red Hat's `subscription.rhsm.redhat.com` and
`cdn.redhat.com`. When `noProxy` covers all of them the registration is direct
with verified TLS; when it covers none, it goes through the Proxy. Refuse,
before boot, a bypass for only one of them. Refuse a Proxy that asks for a
login, presents its own CA or is addressed over `https`: the Kickstart and
`rhsm.conf` carry only a credential-free `http` address.
Read the Proxy only for a destination that takes it. A profile whose
repositories and registration all bypass the Proxy carries no proxy text, so
its install request, and the pin of a host installed from it, stay what they
were; the Proxy's login, CA and scheme are not examined for it.

The install address and its checks: [networks](networks.md). The installer
brings up that one static IPv4 address from its boot options, before it
fetches its files from the artifact server.

A changed profile acts only at the next install. After a verified `destroy`,
run `apply` to install again. [Forgetting](../lifecycle/destroy.md) an
unreachable system never authorizes a replacement.

### Private files and media

- **OS-13** Bootwright MUST give the installer the registration values, the
  recovery passphrase and the private host keys only as private content of
  the artifact server ([services](services.md)).
- **OS-14** Bootwright MUST make the installer verify the artifact server with
  the CA certificate that Bootwright puts into the install image.
- **OS-15** When the install is done, Bootwright MUST remove from the artifact
  server everything that it published for that install.
- **OS-16** When the installer has powered the machine off, Bootwright MUST
  eject the install media before it boots the installed disk.

### Disks

- **OS-17** Bootwright MUST give the installer the identity of every disk that
  the install overwrites or clears, the root disk and each data disk with
  `onInstall: metadataClear`, so that the installer stops before its first
  write to a disk whose identity does not match (`SAFETY-6`).

  The identity is the one the inventory recorded, the Linux report's
  where Linux decided (MACHINES-33), because Linux in the installer reads
  the same attributes. The installer MUST prove the root disk positively:
  the `/dev/disk/by-id/wwn-` path of its WWN resolves to a whole, fixed,
  writable disk outside USB that reports that WWN, the recorded serial
  number and the exact size, and no other whole SCSI or NVMe disk reports
  that WWN or serial number. Only whole `sd` and `nvme` disks that are not
  hidden are candidates. The installer ignores every other block device,
  the device-mapper, loop, zram and optical devices of its own environment
  and a logical volume left on a data disk included, and a disk whose WWN
  or serial number it cannot read, which can be neither the root nor a
  second disk with its identity (MACHINES-65).
- **OS-74** Every check of the installer's `%pre` that stops the
  installation MUST say which check failed and on which disk or address,
  in one line, before the script exits non-zero: on the machine's console,
  in the script's own log and in `/tmp/bootwright-install-refusal`, which
  keeps the first refusal of the attempt. A command that fails outside a
  named check names its section and line. An operator reads the reason on
  the installer's shell console (`cat /tmp/bootwright-install-refusal`)
  or on the BMC console.

### Network of the installed system

- **OS-18** After the installed system first boots, Bootwright MUST apply the
  composed NMState of the Machine ([networks](networks.md)) with
  `nmstatectl apply` under a checkpoint, and MUST NOT commit the checkpoint
  before the lifecycle login answers again.

A checkpoint that is not committed rolls back, so a wrong NMState never cuts
Bootwright off from the system.

### Template clone

Record powered-off allocation separately from guest enrollment. Pin the
vCenter, template object, instance UUID and root backing revision at
preview. Recheck them before the full clone. Pass only the owned clone's
disk and instance receipts to the first boot. Never fall back to an
installer when a clone or its guest proof is unavailable.

- **OS-19** Where the profile selects `vsphereClone.template`,
  Bootwright MUST install the Machine as a full clone of that template
  ([providers](providers.md)) and MUST NOT boot the RHEL installer on it.
- **OS-20** Bootwright MUST give a clone its generated host keys, the
  lifecycle login, the network and the owner mark as cloud-init guestinfo,
  and MUST NOT use vSphere guest customization.
- **OS-21** Where the profile of a clone names an `Entitlement`, Bootwright
  MUST register the clone after its first boot with
  `subscription-manager register` over the lifecycle login.

- **OS-57** For a clone, `validate` MUST require a vSphere Machine and
  reject `installer`, `partitioning` and `customizations`. Resolve the template
  in the placement's vCenter and pin its identity before creation. Block a
  changed template. The template supplies packages and security settings.
  Verify its OS version, required FIPS and encryption, and all install proof
  under OS-45 before completion. No media or artifact server is needed.
- **OS-58** For a Satellite registration, Bootwright MUST use an authenticated
  HTTPS content URL on the declared Satellite or Capsule host, verified
  against its selected trust bundle. Reject a different host, credentials in
  the URL, or a missing bundle (`input.invalid`).

### Owner mark, host keys and lifecycle login

- **OS-22** Before Bootwright boots an installer, it MUST record a new install
  id for the Machine.
- **OS-23** Bootwright MUST make the installer write the owner mark on the
  installed system, with the context id, the Machine name and the install id.
- **OS-24** Before an install, Bootwright MUST generate the SSH host key pairs
  of the system and keep them in the keyring as the produced value
  `ssh-host-keys` of the Machine.
- **OS-25** Bootwright MUST connect to an installed system only when the
  system presents one of the host keys that Bootwright generated for it.
- **OS-26** Bootwright MUST make the installer create the lifecycle login: the
  account `lifecycle`, with no password, the public part of the Environment's
  lifecycle key as its only key, and `sudo` without a password.
- **OS-27** Bootwright MUST reach an installed system for its own steps only
  through the lifecycle login.
- **OS-72** Before an install publishes or boots anything, Bootwright MUST
  check that the SSH crypto policy of the controller admits the type of the
  lifecycle key and the type of the host keys of OS-24. The check names each
  key by its reference, as given: the lifecycle key as `Secret/<name>` and
  the host keys as `Machine/<name>/ssh-host-keys`. A type that the policy
  excludes, or a policy that cannot be read, refuses the install under OS-73.
- **OS-73** When an installer install, first or continued with `retry`,
  refuses before it publishes or boots anything, under OS-72, for missing
  image tooling or for a boot image that changed since the plan, Bootwright
  MUST record the step `failed` (`os.install-refused`) once the installer
  play has ended and the observation that follows it in the same run finds
  the machine off, nothing of the install published, no media inserted, no
  owner mark saved or read and none of the hand-off, start and power-on
  records of OS-69. Hosted ancestor and scratch directories may exist before
  a refusal for missing image tooling or a changed boot image; they are no
  publication. The next `apply` continues the install with `retry` (OS-70),
  with no stop proof (DEC-141, [PLAN-73](../lifecycle/plan.md)) and with
  the `data-loss` effect shown again for acceptance (OS-71). A refusal of a
  `proved`, `installed`, `await` or `answer` continuation, of a clone or a
  seeded image, or one that a later run finds after a lost command, stays
  `unknown` and continues only under OS-70.

The host keys are known before the first connection, so nobody confirms them
with `machine trust`. A controller without a backup reaches the system only
as [state](../lifecycle/state.md) describes.

### Registration

- **OS-28** Where the profile names an `Entitlement`, Bootwright MUST make the
  installer register the system with the Kickstart `rhsm` command, to Red
  Hat's hosted service or to the Satellite that the Entitlement declares.
- **OS-29** Where the Entitlement declares a Satellite, Bootwright MUST give
  the installer the Satellite's CA bundle and RHSM settings over verified TLS.
- **OS-30** Where the Entitlement declares a Satellite, Bootwright MUST NOT let
  the installer download or run the Satellite's provisioning script.
- **OS-31** Bootwright MUST NOT run `subscription-manager clean` or pass
  `--force` or `--insecure` to `subscription-manager`.
- **OS-32** When a registered system first answers, Bootwright MUST record the
  consumer UUID that `subscription-manager identity` reports.
- **OS-33** Bootwright MUST use an `Entitlement` only to register a RHEL
  system that Bootwright installs. A registration move under OS-67 takes
  its organization, activation key and CA bundle as Secret inputs of its
  binding, which may name the Entitlement's Secrets.

On a Satellite, the activation key also selects the content view and the
lifecycle environment.

### Update mode

- **OS-34** Where `spec.updates.policy` is `none`, Bootwright MUST NOT update
  packages after the installer ends.
  See DEC-80.
- **OS-35** Where `spec.updates.policy` is `release`, Bootwright MUST pin the
  release to `spec.os.version` before it runs `dnf upgrade --refresh`.
  See DEC-80.
- **OS-36** Where `spec.updates.policy` is `latest`, Bootwright MUST remove any
  release pin before it runs `dnf upgrade --refresh`.
  See DEC-80.
- **OS-37** When an update changed packages, Bootwright MUST reboot the system
  before it proves the install.
  See DEC-80.
- **OS-38** If `spec.updates.policy` is `release` or `latest` and the profile
  names no Entitlement and no `repositories.configure` entry, Bootwright MUST
  refuse the profile (`os.invalid`).
  See DEC-80.
- **OS-39** Bootwright MUST NOT update the packages of an installed system
  after its install step, except through an add-on run on that Machine.
  See DEC-78.

A later update is a hop: one binding of a `repeatable` add-on whose target
kind is `Machine`, ordered with `dependsOn.sameTargetRefs`. The [rhel-update add-on](../../addons/rhel-update/README.md) supports
one RHEL 9 minor and package update from Satellite.

- **OS-61** The add-on MUST require an existing registration, the selected
  Satellite content view and an offered exact minor. Refuse a downgrade,
  a major change or an earlier minor without explicit permission. Keep
  ownership unchanged, and the registration unless OS-67 moves it. With an explicit
  `lifecycleEnvironment` and `contentView`, the add-on may replace one
  assigned environment and view using Subscription Manager. Before writing,
  verify the consumer, content source and exact destination availability.
  Compare HTTPS repository origins by case-insensitive hostname and
  effective port (default 443). Require the exact configured content
  path prefix at a segment boundary and verify the assigned view.
  Recheck the same consumer, organization and requested assignment after
  refresh. Verify the minor against the new view before pinning. Refuse
  ambiguous assignments and unavailable destinations. Identify the failed
  prerequisite in observed preflight and apply without exposing host output.
  When an enabled repository comes from another origin or content path than
  `contentBaseURL`, the refusal (`unknown:repo-host`, `unknown:repo-port`,
  `unknown:repo-path`) MUST name the repository ID, the found origin and
  the expected origin. An origin is `https://` with the lowercase hostname
  and a port other than 443 and nothing else, and the ID matches
  `[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}`. Its remedy MUST first offer
  `reregisterFrom` naming the host's current Subscription Manager server,
  which moves the host to the declared Satellite (OS-67). It then offers
  setting `contentBaseURL` to the host's own `rhsm.baseurl` when the host
  uses a Capsule or another name of that Satellite. Its next step MUST be
  the input change followed by `bootwright apply`, not `preflight --observe`.
  When a move requires Satellite user authorization, accept a dedicated
  bound `usernamePassword` Secret with the on-demand authorization in
  [SECRETS-6](../trust/secrets.md). Use it only for destination listing
  and assignment on the selected host. Never use the SSH login or activation
  key for this purpose. Never include credentials in arguments, environment
  variables, receipts, logs or observation results.
  `subscription-manager` refuses a login on a pipe and may still exit 0, so
  type the username and password at its `Username:` and `Password:`
  prompts on a new pseudo-terminal that is its controlling terminal, with
  echo off, within the command's 120-second limit (DEC-151). Output that
  says the command requires user credentials or a parameter in
  non-interactive mode is a failure whatever the exit status: without a
  login it requests one, and with a login whose prompts did not come it is
  `unknown:login-prompt`, as is a prompt that returns after both answers.
  Distinguish unsupported environment operations, failed queries and
  ambiguous assignments. Classify a failed `subscription-manager` command
  from its output, which is never shown, for every command, not only one
  that carries a login. A refused connection, an unreachable server or a
  timeout is `unknown:server-unreachable`, a TLS verification failure is
  `unknown:server-trust` and a proxy failure is `unknown:server-proxy`.
  Only a refused credential (`unknown:login-refused`) and, for a command
  that carries a login, a permission refusal (`unknown:login-permission`)
  blame the login. A connection failure MUST NOT be reported as a bad
  login. Each hint names the likely cause and what to check on the host,
  and the next step of a `server-*` check names that check and then
  `bootwright operation resume` or `bootwright apply`. A server that cannot change environments requires
  the operator to assign the destination in Satellite. Verify the resulting
  single assignment and repository origins before proceeding.
  If the minor is unavailable, distinguish checking the current registration
  without an assignment request from checking the declared destination.
- **OS-62** On approval the add-on MUST pin the release and upgrade all
  eligible packages from that view with DNF. Verify the transaction before
  committing it. After package changes reboot through the OS and prove
  a new boot, the release, pin and a settled solver before allowing dependents.
  A completed binding MUST NOT start another transaction when content changes.
  An interrupted action with uncertain results requires operator review.
- **OS-68** The `rhel-update` observer MUST answer only while it holds
  `/run/bootwright-rhel-update.lock` on the host, taken without waiting,
  the lock that every apply of the add-on holds for its whole module run.
  Every process the module starts MUST inherit the locked descriptor, so a
  `subscription-manager` child that outlives the module keeps the lock held.
  When another process holds it, the observer MUST answer
  `unknown:running` and read nothing else, so an apply whose SSH session
  died while its module still resolves, downloads or commits keeps the step
  `unknown` (SAFETY-39). The block MUST say that an earlier `rhel-update`
  module still runs on the named Machine. Its next command MUST be the
  `operation resume` of the operation whose attempt of this step is
  unfinished; when no attempt of the step is unfinished, it MUST say to wait
  for the other run to end and then apply. Bootwright never stops
  that module and never breaks the lock. Because of this lock the step of a
  `rhel-update` binding declares that its observation shows its remote work
  (SAFETY-61); only the shipped bytes run under that name, through the
  `HostUpdate` role of TRUST-46. The step of any other add-on play does not.
- **OS-67** Where the binding sets `reregisterFrom`, the add-on MUST move
  a registration on that Subscription Manager server to the
  `contentBaseURL` host before the checks of OS-61. It MUST require the
  bound `organization` and `activationKey` (`token`) and `satelliteTrust`
  (`caBundle`) Secrets and a `reregisterFrom` other than the
  `contentBaseURL` host. A host whose RHSM server is already that host,
  with a consumer certificate, MUST be left registered without an effect.
  The add-on MUST refuse a host on any other server or with
  `server.insecure` on (`registration-server`). It MUST refuse a host
  without a consumer unless its RHSM server is still `reregisterFrom` or
  its receipt records an interrupted move, and an unreadable or malformed
  receipt (`receipt`). It reads `/etc/rhsm/rhsm.conf` itself. Before any
  change, apply MUST prove read-only that `/rhsm/status` on the
  `contentBaseURL` host and port answers over TLS verified by the bound
  bundle alone, with host name checking and through the `rhsm.conf` proxy
  unless `no_proxy` exempts the host, and refuse otherwise
  (`registration-precheck`). Then record a root-only receipt, run
  `subscription-manager unregister` and require the consumer certificate
  to be gone. Write the bundle as the root-owned
  `/etc/rhsm/ca/bootwright-satellite.pem`, refusing an unsafe directory.
  Run `subscription-manager config` naming the server, port, prefix
  `/rhsm`, `server.insecure=0`, `rhsm.baseurl` and that CA. Register
  through the RHSM D-Bus `RegisterWithActivationKeys` call with connection
  options naming that host, port and handler `/rhsm`. Never run `clean`,
  `--force` or `--insecure` (OS-31), install or remove
  `katello-ca-consumer`, or put the organization or key in arguments,
  environment variables, receipts, logs or observation results. After
  registration prove a consumer certificate whose identity is the returned
  consumer and an RHSM server equal to the `contentBaseURL` host. Then run
  `subscription-manager refresh` before any repository inspection, and
  apply OS-61 and OS-62 to the new registration. The update receipt binds
  the consumer it updated and ignores `reregisterFrom`. An interrupted move
  resumes from its receipt without a second unregistration, also toward a
  changed `contentBaseURL`. Report a pending move as `partial`. A host
  that returns to `reregisterFrom` after a completed move is a new move,
  observed `absent`. A host that is unregistered or on another server
  after a completed move is refused (`registration-left`). Every failure
  after the unregistration MUST say that the host is unregistered.
  Distinguish an unreachable service, failed TLS verification against the
  CA files in `/etc/rhsm/ca`, a DMI UUID collision, a refused activation
  key and a failed refresh without carrying service text. The earlier
  registration is never restored, and the earlier server's CA files stay
  in `/etc/rhsm/ca`. See DEC-147.

When the earlier server cannot be reached, `unregister` fails and the host
stays registered there. The operator then runs `subscription-manager
clean` as root, which keeps `rhsm.conf` naming `reregisterFrom`, and runs
`apply` again. A changed `contentBaseURL` while a move is pending blocks
the step with `apply.pending-object` (PLAN-30). Finish the move with the
original `contentBaseURL`, then set `reregisterFrom` to that server for the
next move. Only a step whose engine record holds the changed request
resumes toward the new destination.

### Day-2 host settings

Three shipped Machine add-ons change one setting of a running RHEL host. Each
is non-repeatable, has no `undo` and ends with a read-only observer that
answers `present`, `absent`, `partial` or `unknown`
([PACKAGES-19](../gitops/packages.md)). They never install or register the
host.

- **OS-63** The [rhel-time-sync add-on](../../addons/rhel-time-sync/README.md)
  MUST make the `server` lines of `/etc/chrony.conf` equal the declared
  servers, replacing every `server`, `pool` and `peer` line and keeping all
  other lines, and MUST enable and restart `chronyd`. It MUST refuse a host
  where `systemd-timesyncd`, `ntpd`, `ntpsec`, `openntpd` or `timemaster` is
  enabled or active, and a host without the `chrony` package. It MUST count
  the step done only when `timedatectl` reports the clock as synchronized
  within 180 seconds. When it does not, the add-on MUST put back the previous
  file and service state, and fail the step.
- **OS-64** The [rhel-hostname add-on](../../addons/rhel-hostname/README.md)
  MUST set the static and the kernel host name of the target Machine to the
  declared name with `hostnamectl set-hostname`. It MUST refuse a name that is
  not a lower-case DNS name of at most 253 characters with labels of at most
  63, and MUST
  count the step done only when both names read back equal to it.
- **OS-65** The [rhel-ssh-sources add-on](../../addons/rhel-ssh-sources/README.md)
  MUST make firewalld accept SSH only from the declared addresses and from the
  address of its own SSH session, with the rich rules that the Kickstart of
  [OS-9](#install) writes, in the zone that carries that session. It MUST
  refuse a host whose firewalld is not running, whose session address it
  cannot read or whose declared sources are not addresses or CIDRs. It MUST
  NOT start or install firewalld. It MUST add every accept rule before the
  reject rule, MUST remove only rules of that exact shape that the declaration
  no longer holds, and MUST save the result to the permanent configuration.
- **OS-66** Bootwright MUST NOT register, re-register or unregister a
  `provided` Machine, except the registration move of [OS-67](#update-mode)
  that its binding requests by naming the server it replaces. The other
  day-2 registration change of a provided or installed Machine is the content
  view move of [OS-61](#update-mode); an `Entitlement` stays for a Machine
  that Bootwright installs (OS-33).

A host name, time servers and SSH sources are also what an operator may set
after the install through the profile. Choose the add-on only for a later
change or for a `provided` Machine ([MACHINES-5](machines.md)).

### FIPS and disk encryption

- **OS-40** Where `security.fips.enabled` is `true`, Bootwright MUST boot the
  installer with `fips=1`.
- **OS-41** Where `security.fips.enabled` or `vsphereClone.requireFIPS`
  is `true`, Bootwright MUST generate
  only host keys of a FIPS-approved type and MUST NOT generate an Ed25519 key.
- **OS-42** Where either method requires FIPS and the lifecycle key is
  Ed25519, Bootwright MUST refuse the profile (`os.invalid`).
- **OS-43** Where `security.diskEncryption` is declared, Bootwright MUST make
  the installer encrypt the root disk with LUKS2, bind it to the TPM2 with
  clevis, and put the recovery passphrase in a second key slot.
- **OS-44** If `unlock.tpm2.pcrIds` holds 4, 8 or 9, Bootwright MUST refuse
  the profile (`os.invalid`).

An update of the kernel or the boot loader changes PCRs 4, 8 and 9. A disk
sealed to them then waits for the recovery passphrase at the console.

### Proof of an install

- **OS-45** Bootwright MUST record an install `done` only when all of these
  hold:
  - the system answers through the lifecycle login, with its generated host key;
  - the owner mark holds this context id and the recorded install id;
  - the media is ejected and the machine runs from its installed disk;
  - the interfaces, addresses and routes of the composed NMState read back as declared;
  - `VERSION_ID` equals `spec.os.version` (`none`, `release`), or has its major (`latest`);
  - FIPS mode is on, where the profile asks for it;
  - the root device is LUKS2 with a `tpm2` binding, where the profile asks for it;
  - the consumer UUID is recorded, where the profile registers.
- **OS-46** If one of these does not hold after the installer ended,
  Bootwright MUST record the step `failed` (`os.install-not-proved`).
- **OS-47** If the machine has not powered off when the timeout of the
  installer passes, Bootwright MUST record the step `unknown`
  (`os.installer-unfinished`).
- **OS-60** Bootwright MUST turn an `unknown` install into `absent` only by
  an observation that gives positive proof of the disk state: verified
  absence of the VM or root disk, or a fresh root disk that MACHINES-59
  accepts. `forget`, time, an acceptance or a power state never do. A new
  install on that disk is a `data-loss` effect that needs its own acceptance.
  The `retry` continuation of OS-70 is the one exception: its checkpoints
  show that no installer of the interrupted attempt started, and it shows the
  same `data-loss` effect again for acceptance.
- **OS-48** When an observation of an install that is not recorded `done`
  finds the owner mark with this context id and the recorded install id while
  the proof is not complete, Bootwright MUST answer `partial` and MUST NOT
  boot an installer.
- **OS-49** When Bootwright observes an install that is recorded `done`, it
  MUST NOT compare `VERSION_ID` with `spec.os.version`.

Under `latest`, the installed minor can be newer than `spec.os.version`, so
Bootwright records the minor that it finds. A later update by a hop leaves
the install `present`.

### An interrupted install

A command can die at any point of an install of hours. `operation resume`,
or an `apply` that supersedes the operation, continues the same install
from what it observes, with no new installer boot unless nothing of the
attempt reached the machine (DEC-150).

- **OS-69** Before it inserts the installer media, Bootwright MUST record
  in the install's work area on the publication host that the installer is
  handed to the machine, and flush it. With that record it MUST record a
  digest of the private media token it hands over, never the token. After
  the insert and right before it powers the machine on from that media, it
  MUST record there that the installer starts, and flush it. Only after the
  management controller acknowledged the power-on and reported the machine
  running from that media MUST it record that the installer was powered on,
  and flush it. Every record goes with the work area when the install
  withdraws it.
- **OS-70** For an Anaconda install recorded `unknown`, the observation
  MUST choose one continuation from the table below, answer `partial` with
  it and boot no installer. It MUST choose only from evidence that answers
  for the frozen request digest and address of the install. The observation
  classes the inserted media as this install's own only when its URL, with
  the token redacted, is this install's image URL and its private token has
  the digest recorded at the hand-off, or when a machine port with a media
  volume proves it. A machine found off after a recorded start is not proof
  that the installer ran: only the recorded power-on is, so a start without
  it never ejects the media and boots the root disk.
  Anything the table does not list MUST stay blocked with
  `safety.unknown-state`, name what the observation found and give the
  `operation resume` of the operation as its next command. A vSphere clone
  or a cloud-init seed is not continued (SAFETY-62).
- **OS-71** A continuation MUST use the frozen request, approval pin, host
  key and root disk of the install's first attempt. Bootwright MUST observe
  the machine again right before it acts and MUST NOT act when that
  observation chooses another continuation. The wait of `await` takes the
  installer budget of the frozen request again (OS-47). Only `retry`
  rebuilds the work area, proves the root disk again, requiring the same
  disk, and shows the `data-loss` effect of the install again, which needs
  the acceptance id. On physical hardware the root disk is proved before
  any disk-clear review is consumed, and a `retry` whose run reviewed no
  root disk refuses. Every other continuation skips the rebuild of the work
  area, the image and the private publication, so a continuation that boots
  no installer publishes none of them again.

| The observation finds | Continuation | What Bootwright does |
| --- | --- | --- |
| The owner mark with this context id and install id answers | `installed` | Finishes OS-45 on the installed disk (OS-48). |
| The install recorded its proved owner mark, and the machine is off | `proved` | Boots the root disk, reads the mark again and finishes OS-45. |
| The power-on is recorded, no installer failure is, and this install's media is inserted, or the machine is off with this install's media or none | `await` | Waits for the installer's power-off, ejects the media, boots the root disk and finishes OS-45, with no rebuild of the work area or its private publication. |
| The power-on is recorded, the machine is on and no media is inserted | `answer` | Waits for the installed system's answer and finishes OS-45. |
| No host key was saved, or no power-on is recorded and the machine is off, with this install's media after a recorded hand-off or with none | `retry` | Ejects this install's media, proves it ejected, rebuilds the work area and installs again from the start. |
| The installer failure of OS-77 is recorded and the machine is off, with this install's media or none | `retry` | The same as above: the failed installer never boots the root disk. |

A mark of another install, media that this install did not insert, media
without a recorded hand-off, an unread power or media state, a machine on
before a recorded start or power-on, a machine on after a recorded
installer failure, evidence for another request or address, and a proved
install that is on and does not answer stay blocked.
A machine on after a start whose power-on is not recorded may be running
the installer: it stays blocked until it is off, and then `retry` installs
again under a new acceptance.
A `proved` install always boots its disk, never an installer, because the
mark was proved before the network restart of OS-45.

The install step does not declare that its observation shows its remote
work (SAFETY-61): a module that publishes the image on an SSH publication
host can outlive the command, and these records do not show it. After a
lost command, the stop proof file of SAFETY-56 admits the stop first, then
`operation resume` continues as the table says.

### A failed installer

The installer keeps its logs in memory, so a machine that is powered off
loses them. Bootwright reads them from the running installer first, then
powers the machine off (DEC-152).

- **OS-75** For an installer install, Bootwright MUST generate a collection
  key pair for each attempt on the publication host, keep its private part
  in the install's work area, where it goes when the work area goes, and
  put only its public part into the Kickstart. Before its first check, the
  `%pre` MUST start an evidence endpoint: an `sshd` of the installer
  environment, on port 22 of the install address only, that admits only
  that key for `root` and only from the IPv4 address of the artifact
  server that serves the installation, which Bootwright reads it from,
  runs only a fixed read-only report command and refuses passwords,
  terminals and forwarding. An artifact server without an IPv4 address
  gives no endpoint. An endpoint that does not start changes nothing else
  of the install. Once Anaconda has read the Kickstart, a `%pre-install`
  MUST remove the generated includes that hold the recovery passphrase and
  the registration material, before any package is installed. A vSphere
  clone or a cloud-init seed has no installer and no endpoint.
- **OS-76** While it waits for the installer's power-off (OS-47),
  Bootwright MUST read the endpoint about every 60 seconds, from the
  artifact server's address on the publication host, with the SSH options
  of the inventory session: batch mode, a 10-second connect timeout, no
  agent and a bound on the time and output of each read. The reads MUST
  keep the wait within its budget: they take the place of the delay between
  two controller reads, the controller is read no more often than without
  them, and no read runs past the wall-clock deadline that the budget's
  reads and delays give from the start of the wait. It MUST trust the host key that the endpoint
  presents at its first answer for that attempt only and refuse any other
  key after it. The report says whether the installer stopped, with a
  refusal in `/tmp/bootwright-install-refusal` (OS-74) or an Anaconda
  traceback `/tmp/anaconda-tb-*`. Once stopped, it gives the refusal line,
  the traceback up to its local variables, and the last 200 lines, at most
  64 KiB in whole lines, of each of `anaconda.log`, `storage.log`, `program.log`,
  `packaging.log` and the four newest `ks-script-*.log` in `/tmp`. An
  endpoint that does not answer, or answers with another key, changes
  nothing: the wait goes on under OS-47.
- **OS-77** When the report shows that the installer stopped, Bootwright
  MUST, in this order: record in the work area that the installer of this
  attempt failed, and flush it; write the report to the step's retained
  output (OUTPUT-34), with every value lent to the play, every run of 64
  hexadecimal characters, every key-shaped run of 48 or more base64 or
  base64url characters, every line of a PEM block and the value of every
  line that names a passphrase, password, activation key, organization,
  secret or token replaced by `[redacted]`, each whole line before any cut;
  power the machine off; eject the install media; withdraw the private
  publication and the attempt's collection key, keeping the work area that
  records the failure; and record the step `failed` with
  `os.install-failed`. The cause is labelled as the installer's report and
  names the refusal line, or `Anaconda stopped with a traceback:` and the
  exception line. It says that the machine was powered off and its media
  ejected only when the controller read it off and completed the eject, and
  otherwise that Bootwright asked for both. The next `apply` continues with
  `retry` (OS-70) and shows the `data-loss` effect again (OS-71), with no
  stop proof: a `%pre` refusal stopped before storage, and a traceback may
  come after the installer wrote the disk.

The endpoint's host key is generated by the installer itself, so nothing
proves it before its first answer. The endpoint gives only the report. A
host on the install network that answers first in its place has its key
trusted for that attempt: it can make Bootwright power off an installer and
ask for the `data-loss` acceptance again, and it can put up to the report's
bound of printable text into the retained output and the cause. That text
is why the cause is labelled as the installer's report: an operator follows
its advice only after reading the report. A `%post` that
fails, or an installer that stops without a refusal or a traceback, is not
recognized and ends at the budget as before.

### Removal

- **OS-50** When `destroy` removes an installed Machine, Bootwright MUST
  unregister its recorded consumer with `subscription-manager unregister`
  before it removes the installed system or the machine.
- **OS-51** Bootwright MUST unregister a consumer only when the system reports
  the recorded consumer UUID, its consumer certificate names that UUID and
  its root-only registration record names the same install request.
  It MUST verify that the consumer certificate is gone afterwards.
- **OS-52** If the system reports another consumer, Bootwright MUST leave that
  registration in place and list it as left in place
  (`destroy.left-in-place`).
- **OS-53** When the system is off at `destroy`, Bootwright MUST power it on
  for the unregistration and power it off again once the unregistration
  completes. A system that did not answer stays on, so the next `destroy`
  reads it without another boot.
- **OS-54** If the system does not answer at `destroy`, Bootwright MUST NOT
  unregister it and MUST NOT continue the removal of that Machine. Name the
  recorded consumer UUID and registration server
  (`os.registration-unreachable`). Continue only independent removal steps
  whose safety checks pass.
- **OS-55** Before releasing a physical Machine, Bootwright MUST verify
  removal of the owner mark and lifecycle key after handling registration.
  Record the machine, disk and installation identities. If the system
  cannot be reached, keep the removal `unknown` and retain its claim.
- **OS-56** When `forget` drops an installed Machine, Bootwright MUST list its
  recorded consumer UUID and the registration server as things that may
  still exist.

On a physical Machine the installed system stays on the disk unless the
disk's `onRemoval` erases it ([machines](machines.md)). On a vSphere Machine,
installed by media or by full clone, the VM is deleted with its disks after
the unregistration (MACHINES-68).

### Sensitive effects

The classes are defined in [safety](../lifecycle/safety.md).

| Effect | Class |
| --- | --- |
| An install on a root disk. Use the [Machine's disk proof](machines.md#disks), including the creation request for a new VM. | `data-loss` |
| A new or changed `MachineImage` URL, `repositories.configure` URL or key URL, or Satellite host name. | `trust` |
| Taking back an installed system that carries this context's owner mark and has no record. | `trust` |

## Scenarios

### OS-S1 A Ceph machine is installed and registered with the Satellite

Proves: OS-1, OS-15, OS-16, OS-22, OS-23, OS-28, OS-30, OS-32, OS-35, OS-45, OS-18.

- Given `ceph-dc1-01` with profile `rhel-ceph-node` and the Entitlement `rhel` with a Satellite
- When the operator runs `bootwright apply` and gives the acceptance id
- Then the installer registers the system with the activation key and does not run the Satellite's provisioning script
- And Bootwright ejects the media, applies the composed NMState, pins release `9.8`, runs `dnf upgrade --refresh` and reboots
- And it records the install `done` with the install id and the consumer UUID
- And nothing of the install stays on the artifact server

### OS-S2 A profile changes after the install

Proves: OS-4, OS-5.

- Given the six Ceph data machines are installed with `rhel-ceph-node`
- When a commit adds a package to `rhel-ceph-node` and the operator runs `bootwright apply`
- Then the plan shows the note `apply.initial-field-changed` for each of the six Machines
- And no installer boots

### OS-S3 A Ceph machine is destroyed

Proves: OS-50, OS-51, OS-55.

- Given `ceph-dc2-03` is installed, registered and recorded
- When the operator runs `bootwright destroy --kind Machine --name ceph-dc2-03` and gives the acceptance id
- Then, after the Machine left `ceph-stretch`, Bootwright unregisters the recorded consumer
- And it removes the owner mark and the lifecycle login's key, then powers the machine off
- And the system stays on the disk, because the disk declares no erase

### OS-S4 The system does not answer at destroy

Proves: OS-54, OS-55.

- Given an installed and registered Machine `ceph-dc2-03` whose system does not answer
- When the operator runs `bootwright destroy --kind Machine --name ceph-dc2-03` and gives the acceptance id
- Then Bootwright leaves the system registered and keeps its removal
  `unknown`, retaining the physical claim
- And `os.registration-unreachable` names the recorded consumer UUID and the Satellite

### OS-S5 The content view serves another minor

Proves: OS-45, OS-46.

- Given a profile with `updates.policy: release` and `os.version: "9.8"`, and an activation key whose content view serves only 9.6
- When the install ends
- Then the step is `failed` with `os.install-not-proved`, and the message names `VERSION_ID` 9.6
- And no add-on run on that Machine starts

### OS-S6 An install is interrupted

Proves: OS-4, OS-47, OS-48, OS-69, OS-70, OS-71, SAFETY-57.

- Given an `apply` whose command died while the installer of `ceph-dc1-03`
  wrote its disk, so the install is `unknown` with the hand-off, the start
  and the power-on recorded
- When the operator runs `bootwright operation resume --context lab --id
  <operation>`
- Then Bootwright observes the machine first, finds it on with this
  install's media and answers `partial` with continuation `await`
- And it waits for the power-off within the installer budget, ejects the
  media, boots the root disk, removes the published image and private
  material, proves OS-45 and records the install `done`, with no new
  installer boot and no `data-loss` effect
- When instead the command died after the hand-off and before the machine
  powered on, so it is off with this install's media and no start recorded
- Then the continuation is `retry`: the plan shows the `data-loss` effect of
  the root disk again, and after its acceptance Bootwright ejects the media
  and installs from the start
- When instead the start is recorded but the controller's power-on answer
  was lost, so the machine is off with this install's media and no power-on
  recorded
- Then the continuation is `retry` too, and the media is never ejected to
  boot the root disk
- When instead the owner mark with the recorded install id answers
- Then the continuation is `installed` and the install finishes without an
  installer boot
- When instead the machine holds media this install did not insert
- Then the step stays `safety.unknown-state`, names the foreign media and
  gives the same `operation resume` as its next command

### OS-S7 Full clone with no installer

Proves: OS-1, OS-19, OS-57.

- Given a vSphere Machine whose install profile requires an encrypted clone
- When the operator applies the profile without media or an artifact server
- Then the VM is cloned only from the pinned template
- And a missing LUKS2 binding prevents completion

### OS-S8 An unrelated registration host

Proves: OS-58.

- Given a Satellite registration whose content URL points to a different host
- When the operator validates the profile
- Then validation refuses that route before registration

### OS-S9 Install media changes at a stable URL

Proves: OS-5, OS-59.

- Given a MachineImage whose URL still points at the same file name
- When a plan resolves a different digest
- Then it reports the changed image without reinstalling an existing host
- And a later mismatch with the approved digest blocks installation

### OS-S10 An unfinished installer is not forgotten

Proves: OS-47, OS-60.

- Given the installer of `ceph-dc1-03` did not power the machine off in time
- When the operator powers the machine off, runs `bootwright forget --kind Machine --name ceph-dc1-03` and then `bootwright apply`
- Then the next plan still treats the install as `unknown` and no installer boots
- And a new install needs a fresh root disk proof and the acceptance id of its `data-loss` effect

### OS-S11 A provided machine needs a Satellite update

Proves: OS-39, OS-61, OS-62, BINDINGS-28.

- Given a provided RHEL 9.6 machine and a binding allowing a move to 9.8
- When the selected view offers 9.8 and the operator approves the hop
- Then DNF updates all eligible packages before Ceph installation, including on a machine already at 9.8
- With view management, observe the available target without changing
  assignment. On apply change the view once, refresh, verify and then pin
- An unmanaged view mismatch or unavailable release blocks the hop before pinning
  and the observer distinguishes the two causes
- And replay after a verified reboot leaves packages alone

### OS-S12 A profile behind a proxy

Proves: OS-11, OS-12.

- Given a profile that selects an EgressProfile with a managed Proxy, `noProxy` covering the internal repository host and not the Satellite, and a configured repository on each
- When the operator runs `bootwright apply`
- Then the Kickstart writes `proxy=<Proxy address>` for the outside repository and an empty `proxy=` for the internal one, the installer registers with `rhsm --proxy`, and the registration worker writes the same proxy into `rhsm.conf`
- Given instead that `noProxy` covers the Satellite host but not its content host
- Then Bootwright refuses the installation before boot
- Given instead that the Proxy asks for a login
- Then Bootwright refuses the installation before boot
- Given instead that `noProxy` covers the Satellite host, its content host and every configured repository, and the Proxy asks for a login
- Then the installation is accepted, the Kickstart and the registration carry no proxy

### OS-S13 A provided arbiter gets time servers

Proves: OS-63, MACHINES-5.

- Given a `provided` Machine `arbiter` and a binding of `rhel-time-sync` with the servers `192.0.2.53` and `192.0.2.54`
- When the operator applies it and the host's clock synchronizes with them
- Then `/etc/chrony.conf` holds exactly those two `server` lines in place of the former ones and the other lines stay
- And the observer answers `present`, and a second apply changes nothing
- Given instead that the clock does not synchronize within 180 seconds
- Then the add-on restores the former file and service state and the step fails (`apply.step-failed`)

### OS-S14 SSH sources keep the controller

Proves: OS-65.

- Given a `provided` Machine with firewalld running and a binding of `rhel-ssh-sources` with the source `198.51.100.0/24`
- When the run's SSH session comes from `203.0.113.10`
- Then the zone that carries the session accepts SSH from `198.51.100.0/24` and from `203.0.113.10/32`, and rejects it from every other address
- And a later binding with another source list removes the rule of the first list that the second does not hold
- Given instead that firewalld does not run
- Then the add-on refuses and changes nothing

### OS-S15 A provided tiebreaker gets its name

Proves: OS-64.

- Given a `provided` Machine `arbiter` and a binding of `rhel-hostname` with the name `arbiter.example.com`
- When the operator applies it
- Then `hostnamectl` and the kernel both report `arbiter.example.com` and the observer answers `present`
- Given instead the name `Arbiter.example.com`
- Then the add-on refuses the name and changes nothing

### OS-S16 A provided Machine is never registered

Proves: OS-66.

- Given a `provided` Machine that is not registered
- When any binding runs on it
- Then no shipped add-on registers it, and `rhel-update` refuses it for lack of a registration

### OS-S17 A repository served by another Satellite name

Proves: OS-61, PACKAGES-19.

- Given a provided RHEL host whose enabled `redhat.repo` repository comes from `https://capsule.example.com` while the binding's `contentBaseURL` names `https://satellite.example.com`
- When the operator runs `bootwright preflight --observe`
- Then the blocked step names the repository ID, `https://capsule.example.com` and `https://satellite.example.com` and no path or host output
- And the remedy first offers `reregisterFrom` naming the server the host is registered to, then setting `contentBaseURL` to a Capsule the host already uses, and its next step is the input change and `bootwright apply`

### OS-S18 A provided tiebreaker moves to the declared Satellite

Proves: OS-67, OS-61, OS-66, PACKAGES-58.

- Given the provided Machine `ceph-dc3-arbiter` registered to
  `sat-a.example.com` in content view `ccv_std`, and an `rhel-update`
  binding with `contentBaseURL: https://sat-b.example.com/pulp/content`,
  `lifecycleEnvironment: DSV`, `contentView: ccv_minors`,
  `reregisterFrom: sat-a.example.com` and the `organization`,
  `activationKey` and `satelliteTrust` Secrets of the Entitlement
- When the operator runs `bootwright apply --dry-run`
- Then the observer answers `absent` without contacting `sat-b`, and the
  plan lists the `trust` effect `re-register` on `Machine/ceph-dc3-arbiter`
  with both servers and the pinned versions of the bound Secrets
- And apply checks `https://sat-b.example.com/rhsm/status` with the bound
  bundle alone before it unregisters the host
- When the operator accepts the plan and the registration is interrupted
  after the unregistration
- Then the observer answers `partial`, the next apply registers the host
  with `sat-b.example.com` without a second unregistration, refreshes its
  content, assigns `DSV/ccv_minors`, pins and updates the release
- And the activation key never appears in an argument, a receipt or an
  observation
- And the same binding on a host registered to `sat-c.example.com` is
  refused with `registration-server` before any change

### OS-S19 A correct login on a host that cannot reach the Satellite

Proves: OS-61, PACKAGES-19.

- Given a provided RHEL host whose `subscription-manager` fails with
  `Connection refused (error code 111)` while the bound login is correct
- When the operator runs `bootwright apply`
- Then the step blocks with `unknown:server-unreachable`, not with a login
  check, and its hint names the host's route, DNS, proxy settings and the
  Satellite's rhsm port
- And the same failure with `Invalid credentials` blocks as
  `unknown:login-refused`, with a TLS verification error as
  `unknown:server-trust` and with an HTTP 403 as `unknown:login-permission`

### OS-S20 The Satellite login reaches subscription-manager at its prompts

Proves: OS-61, SECRETS-3.

- Given a provided RHEL host whose `subscription-manager` prints
  `--username is a required parameter in non-interactive mode` and exits 0
  when its input is a pipe
- When a view switch lists and sets the destination with the bound login
- Then the add-on types the username and password at the tool's prompts
  on its controlling terminal, and the destination is listed and set
- And neither value appears in the tool's arguments, its environment or
  the output the add-on keeps
- And a prompt that never comes ends the command at its time limit, and a
  prompt that returns after both answers blocks as `unknown:login-prompt`

### OS-S21 An update module outlives its command

Proves: OS-68, SAFETY-39.

- Given an `apply` whose command died while the `rhel-update` module on
  `ceph-dc3-arbiter` downloaded packages, and the module still runs and
  holds `/run/bootwright-rhel-update.lock`
- When the operator runs `bootwright operation resume --context lab --id
  <operation>`
- Then the observer answers `unknown:running` and never `absent`, the step
  is blocked and names `ceph-dc3-arbiter` and the lock, and its next
  command is the same `operation resume`
- And no second module starts while the earlier one holds the lock
- When the earlier module has ended
- Then the observer reads the receipt and the step continues as OS-62
  describes

### OS-S22 The controller's SSH policy refuses an install before boot

Proves: OS-72, OS-73.

- Given `ceph-dc1-03` whose install generates `ecdsa-sha2-nistp256` host keys
  and a controller crypto policy that admits no ECDSA host key
- When the operator runs `bootwright apply` and gives the acceptance id
- Then the install refuses before it publishes or boots anything, naming
  `Machine/ceph-dc1-03/ssh-host-keys` and the excluded key type
- And the step is `failed` with `os.install-refused`, and no stop proof is asked
- When the operator changes the controller's crypto policy and runs
  `bootwright apply` again
- Then the install continues with `retry`, shows the `data-loss` effect
  again and, once accepted, installs `ceph-dc1-03` from the start
- And a refusal found after the hand-off record of OS-69 keeps the step
  `unknown`

### OS-S23 The installer proves a RAID volume root among its own devices

Proves: OS-17, OS-74, MACHINES-65.

- Given `ceph-dc1-02`, whose root is a hardware RAID logical volume that
  the Linux report recorded with an NAA type 6 WWN, its serial number and
  size, beside a data disk with a logical volume left on it and a disk
  that reports no WWN or serial number
- When its installer runs the `%pre`, with the installer's own
  device-mapper, loop, zram and optical devices present
- Then the `%pre` proves the volume and writes the storage include that
  names only its by-id path
- When instead the by-id path resolves to the data disk, or a second disk
  reports the volume's WWN or serial number
- Then the `%pre` stops before storage, and the installer's shell console
  shows the failed check and the disk in
  `/tmp/bootwright-install-refusal` and on the machine's console

### OS-S24 A stopped installer is read, powered off and installed again

Proves: OS-75, OS-76, OS-77, OS-70, OS-71.

- Given `ceph-dc1-02`, whose by-id root path resolves to a data disk, so
  its `%pre` refuses before storage
- When the operator runs `bootwright apply --context lab` and gives the
  acceptance id
- Then within about a minute Bootwright reads the refusal from the
  installer's evidence endpoint, keeps the report in the step's retained
  output, records the installer failure, powers the machine off and ejects
  the media
- And the step is `failed` with `os.install-failed`, its cause names the
  refusal line, and its next command is `bootwright logs --context lab
  --operation <operation> --raw --step Machine/ceph-dc1-02`
- And no lent value, private URL token, recovery passphrase or activation
  key appears in the retained output, and the private publication and the
  attempt's collection key are gone
- When the operator corrects the declaration and runs `bootwright apply`
- Then the install continues with `retry`, shows the `data-loss` effect
  again and, once accepted, installs from the start; the root disk is never
  booted after the failed installer
- Given instead an installer that stops with a traceback after it wrote
  the disk
- Then the cause starts with `Anaconda stopped with a traceback:` and names
  the exception line, and the next `apply` is the same `retry`
- Given instead an evidence endpoint that never answers
- Then nothing changes, and the wait ends at its budget with
  `os.installer-unfinished`

### OS-S25 Repository transport

Proves: OS-38, TRUST-1.

- Given an install profile with HTTP as its repository or signing key URL
- When the operator validates the blueprint
- Then validation reports `os.invalid` at that URL and accepts the HTTPS pair

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `os.invalid` | refused | OS-38, OS-42, OS-44, or a condition of a field table of this file | Correct the profile as the message says, then run `bootwright validate`. For an Ed25519 lifecycle key, declare an RSA or ECDSA key and run `bootwright secret generate --name <secret> --renew`. For updates, name an Entitlement or a `repositories.configure` entry, or set `spec.updates.policy: none`. |
| `os.installer-unfinished` | blocked | OS-47, OS-60, OS-70, OS-74 | Read the installer's message on the machine's console; a stopped `%pre` leaves its reason in `/tmp/bootwright-install-refusal` on the installer's shell console. If it still works, run `bootwright operation resume --context <context> --id <operation>`, which waits again (`await`). Otherwise fix the cause and power the machine off with `bootwright machine power stop --name <m>`, adding `--hard` if it does not stop; the next resume ejects the media and boots the root disk, and a disk without the owner mark fails. A new install needs positive proof of the disk state (OS-60) and the recorded `data-loss` acceptance; `forget` never replaces that proof. Remove a host that the installer registered with the Satellite's or Red Hat's own tools. |
| `os.registration-unreachable` | blocked | OS-54, OS-55, MACHINES-68: at `destroy` the installed system did not answer over its lifecycle login, or its VM is already gone, so its recorded consumer was not unregistered. The message names the Machine, the consumer UUID and the registration server. The removal stays `unknown` and the claim stays held. | Make the system answer: read its console, fix its network or boot, and leave it powered on. Then run the same `destroy` again; it unregisters the consumer and continues the removal. If the system can never answer, remove the named consumer by hand, with the Satellite's own tools or in the Red Hat Hybrid Cloud Console, then run `bootwright forget --kind Machine --name <m>`: its disks are not erased. |
| `os.install-refused` | failed | OS-72, OS-73: the install refused before it published or booted anything. The cause names the reason, for an SSH policy refusal the key reference and its type. | Fix what the cause names: change the controller's crypto policy or the key type for an SSH policy refusal, run `bootwright controller install` for missing image tooling, or check the boot image for a changed one. Then run `bootwright apply`. |
| `os.install-failed` | failed | OS-77: the installer stopped with a `%pre` refusal or an Anaconda traceback; Bootwright kept its report, had the machine powered off and its media ejected, and withdrew its private publication. The cause, labelled as the installer's report, names the refusal line or the exception, and says whether the controller confirmed the power-off and the eject. | Read the report with `bootwright logs --context <context> --operation <operation> --raw --step Machine/<m>`, fix what it names, then run `bootwright apply`; it installs again with `retry` after the `data-loss` acceptance. |
| `os.install-not-proved` | failed | OS-46 | Fix what the message names, for example the content view or the declared version. Then run `bootwright destroy --kind Machine --name <m>` and `bootwright apply`. |

## Fields

### MachineImage

The install media of a profile, from the catalog or from an HTTPS URL. A URL
is a declared source ([trust](../trust/trust.md)). Every field is `initial`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.sha256` | string | no | | | Lowercase SHA-256 of the image. When set, verify the bytes before staging or booting and refuse a mismatch. |
| `spec.artifact` | string | one of | | | The name of a catalog artifact (`catalog artifact add`). |
| `spec.url` | string | one of | | | An `https` URL of the media. |
| `spec.trustBundleRef` | string | no | | | A `caBundle` Secret that verifies the server of `spec.url`. Only with `spec.url`. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: MachineImage
metadata:
  name: rhel-boot

spec:
  artifact: rhel-9.8-x86_64-boot.iso
```

### MachineInstallProfile

How a RHEL system is installed. Every field is `initial`. An installed
Machine takes the proxy and the time servers of its profile; the Environment
gives the defaults ([environment](../api/environment.md)).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.os.version` | string | yes | | | The RHEL release as `<major>.<minor>`, for example `9.8`. |
| `spec.installer` | object | one of two | | | Install from media. |
| `spec.vsphereClone` | object | one of two | | | Make a full vSphere clone. |
| `spec.vsphereClone.template` | string | yes | | | Absolute inventory path in the selected vCenter. |
| `spec.vsphereClone.requireFIPS` | boolean | no | `false` | | Require a FIPS-enabled template. |
| `spec.vsphereClone.requireDiskEncryption` | boolean | no | `false` | | Require a LUKS2 root device bound to TPM 2.0. |
| `spec.installer.imageRef` | string | yes | | | The `MachineImage` that the installer boots. |
| `spec.installer.artifactServer.serverRef` | string | yes | | | The managed `ArtifactServer` that serves the install image and the private files. |
| `spec.installer.artifactServer.endpointRef` | string | when | | | The endpoint of that ArtifactServer that the BMC and the installer use. Required when it has several ([services](services.md)). |
| `spec.installer.packageSource` | string | no | `image` | | `image`: packages come from the install media. `subscription`: packages come from the content that the activation key selects; needs `spec.subscription.entitlementRef`. |
| `spec.subscription.entitlementRef` | string | no | | | The `Entitlement` that the installer registers with. Clones register after their first boot. Omit for an unregistered system. |
| `spec.updates.policy` | string | no | `release` | | `none`, `release` or `latest` (OS-34 to OS-36). |
| `spec.egressProfileRef` | string | no | direct | initial | Select one EgressProfile. Null suppresses inheritance. |
| `spec.ntp[].serverRef` | string | yes, in the entry | | | An `NTPServer` that the installed system uses. When `spec.ntp` is absent, the vendor's default stays. |
| `spec.ntp[].endpointRef` | string | when | | | One endpoint of a managed NTPServer. Required when it has several ([services](services.md)); refused for an external one. |
| `spec.partitioning.home` | string | no | `automatic` | | `automatic`: the installer's automatic layout, with its own `/home`. `none`: no separate `/home`. |
| `spec.customizations.localization.language` | string | no | `en_US.UTF-8` | | The system language. |
| `spec.customizations.localization.formats` | string | no | the language | | The locale of dates, numbers and money. |
| `spec.customizations.localization.keyboard` | string | no | `us` | | The keyboard layout. |
| `spec.customizations.localization.timezone` | string | no | `UTC` | | The time zone. |
| `spec.customizations.localization.additionalLocales` | list of strings | no | `[]` | | More locales to install. |
| `spec.customizations.packages.install` | list of strings | no | `[]` | | Packages and `@groups` to install. |
| `spec.customizations.packages.excludeDocs` | boolean | no | `false` | | Leave out package documentation. |
| `spec.customizations.packages.installWeakDeps` | boolean | no | the vendor's default | | Install weak dependencies. |
| `spec.customizations.repositories.subscription.enable` | list of strings | no | `[]` | | Repository ids to enable on the registration. Needs an Entitlement. |
| `spec.customizations.repositories.subscription.disable` | list of strings | no | `[]` | | Repository ids to disable on the registration. Needs an Entitlement. |
| `spec.customizations.repositories.configure[].id` | string | yes | | | The id of a repository that the installed system reads. |
| `spec.customizations.repositories.configure[].baseURL` | string | yes | | | Its absolute `https` URL without user information. GPG checking stays on. |
| `spec.customizations.repositories.configure[].gpgKeyURL` | string | no | | | The absolute `https` URL without user information of the key that signs the repository, a declared source ([trust](../trust/trust.md)). It becomes the `gpgkey` of the repository definition. When absent, the key must already be on the system. |
| `spec.customizations.services.enabled` | list of strings | no | `[]` | | systemd units to enable. `sshd` is always enabled. |
| `spec.customizations.services.disabled` | list of strings | no | `[]` | | systemd units to disable. Must not name `sshd`. |
| `spec.customizations.security.selinux.mode` | string | no | `enforcing` | | `enforcing`, `permissive` or `disabled`. |
| `spec.customizations.security.firewall.enabled` | boolean | no | the vendor's default | | Turns on firewalld. `true` needs `firewalld` in the packages. |
| `spec.customizations.security.ssh.allowedSources` | list of strings | no | none | | CIDRs and Machine names that may open SSH. A Machine name stands for every address that the Machine declares, and the controller is always added. Needs `firewall.enabled: true`. When absent, the firewall does not limit the sources of SSH. |
| `spec.customizations.security.fips.enabled` | boolean | no | `false` | | Installs the system in FIPS mode. |
| `spec.customizations.security.diskEncryption.unlock.tpm2` | object | with `diskEncryption` | | | Binds the root disk to the TPM2. |
| `spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds` | list of integers | no | `[]` | | The PCRs that the binding seals to, from 0 to 23. Not 4, 8 or 9. |
| `spec.customizations.security.diskEncryption.recoveryPassphraseRef` | string | with `diskEncryption` | | | A `token` Secret with the recovery passphrase. |

### Entitlement

How a RHEL system registers for content. When `spec.rhsm.satellite` is
absent, the system registers with Red Hat's hosted service. Every field is
`initial`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.rhsm.organizationRef` | string | yes | | | A `token` Secret with the organization id. |
| `spec.rhsm.activationKeyRef` | string | yes | | | A `token` Secret with the activation key. |
| `spec.rhsm.satellite.hostname` | string | with `satellite` | | | The host name of the Satellite or Capsule. |
| `spec.rhsm.satellite.trustBundleRef` | string | with `satellite` | | | A `caBundle` Secret that verifies the Satellite. |
| `spec.rhsm.satellite.contentBaseURL` | string | no | `https://<hostname>/pulp/content` | | The content root of the Satellite. |

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Entitlement
metadata:
  name: rhel

spec:
  rhsm:
    organizationRef: satellite-org
    activationKeyRef: satellite-activation-key

    satellite:
      hostname: satellite.example.test
      trustBundleRef: satellite-ca-bundle
```
