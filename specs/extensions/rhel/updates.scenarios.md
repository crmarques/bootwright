# RHEL subscriptions, updates and host settings: scenarios

Rules: [RHEL subscriptions, updates and host settings](updates.md).

### OS-S8 An unrelated registration host

Proves: OS-58.

- Given a Satellite registration whose content URL points to a different host
- When the operator validates the `MachineOS`
- Then validation refuses that route before registration

### OS-S11 A provided machine needs a Satellite update

Proves: OS-39, OS-61, OS-62, RHEL-36, RHEL-44, BINDINGS-28.

- Given a provided RHEL 9.6 machine and a binding allowing a move to 9.8
- When the selected view offers 9.8 and the operator approves the hop
- Then DNF updates all eligible packages before the cluster installation,
  including on a machine already at 9.8
- With view management, observe the available target without changing
  assignment. On apply change the view once, refresh, verify and then pin
- An unmanaged view mismatch or unavailable release blocks the hop before
  pinning and the observer distinguishes the two causes
- And replay after a verified reboot leaves packages alone

### OS-S13 A provided arbiter gets time servers

Proves: OS-63, MACHINES-5.

- Given a `provided` Machine `arbiter` and a binding of `rhel-time-sync` with
  the servers `192.0.2.53` and `192.0.2.54`
- When the operator applies it and the host's clock synchronizes with them
- Then `/etc/chrony.conf` holds exactly those two `server` lines in place of
  the former ones and the other lines stay
- And the observer answers `present`, and a second apply changes nothing
- Given instead that the clock does not synchronize within 180 seconds
- Then the add-on restores the former file and service state and the step
  fails (`apply.step-failed`)

### OS-S14 SSH sources keep the controller

Proves: OS-65.

- Given a `provided` Machine with firewalld running and a binding of
  `rhel-ssh-sources` with the source `198.51.100.0/24`
- When the run's SSH session comes from `203.0.113.10`
- Then the zone that carries the session accepts SSH from `198.51.100.0/24`
  and from `203.0.113.10/32`, and rejects it from every other address
- And a later binding with another source list removes the rule of the first
  list that the second does not hold
- Given instead that firewalld does not run
- Then the add-on refuses and changes nothing

### OS-S15 A provided tiebreaker gets its name

Proves: OS-64.

- Given a `provided` Machine `arbiter` and a binding of `rhel-hostname` with
  the name `arbiter.example.com`
- When the operator applies it
- Then `hostnamectl` and the kernel both report `arbiter.example.com` and the
  observer answers `present`
- Given instead the name `Arbiter.example.com`
- Then the add-on refuses the name and changes nothing

### OS-S16 A provided Machine is never registered

Proves: OS-61, OS-66, RHEL-32.

- Given a `provided` Machine that is not registered
- When any binding runs on it
- Then no shipped add-on registers it, and `rhel-update` refuses it for lack
  of a registration

### OS-S17 A repository served by another Satellite name

Proves: OS-61, RHEL-37, RHEL-38, RHEL-39, PACKAGES-19.

- Given a provided RHEL host whose enabled `redhat.repo` repository comes from
  `https://capsule.example.com` while the binding's `contentBaseURL` names
  `https://satellite.example.com`
- When the operator runs `bootwright preflight --observe`
- Then the blocked step names the repository ID, `https://capsule.example.com`
  and `https://satellite.example.com` and no path or host output
- And the remedy first offers `reregisterFrom` naming the server the host is
  registered to, then setting `contentBaseURL` to a Capsule the host already
  uses, and its next step is the input change and `bootwright apply`

### OS-S18 A provided tiebreaker moves to the declared Satellite

Proves: OS-67, OS-61, OS-66, RHEL-46, RHEL-47, RHEL-48, RHEL-49, RHEL-50,
RHEL-53, PACKAGES-58.

- Given the provided Machine `arbiter` registered to `sat-a.example.com` in
  content view `ccv_std`, and an `rhel-update` binding with
  `contentBaseURL: https://sat-b.example.com/pulp/content`,
  `lifecycleEnvironment: DSV`, `contentView: ccv_minors`,
  `reregisterFrom: sat-a.example.com` and, as `organization`, `activationKey`
  and `satelliteTrust`, the Secrets that the `config.subscription` of a
  `MachineOS` names
- When the operator runs `bootwright apply --dry-run`
- Then the observer answers `absent` without contacting `sat-b`, and the plan
  lists the `trust` effect `re-register` on `Machine/arbiter` with both
  servers and the pinned versions of the bound Secrets
- And apply checks `https://sat-b.example.com/rhsm/status` with the bound
  bundle alone before it unregisters the host
- When the operator accepts the plan and the registration is interrupted after
  the unregistration
- Then the observer answers `partial`, the next apply registers the host with
  `sat-b.example.com` without a second unregistration, refreshes its content,
  assigns `DSV/ccv_minors`, pins and updates the release
- And the activation key never appears in an argument, a receipt or an
  observation
- And the same binding on a host registered to `sat-c.example.com` is refused
  with `registration-server` before any change

### OS-S19 A correct login on a host that cannot reach the Satellite

Proves: OS-61, RHEL-43, PACKAGES-19.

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

Proves: OS-61, RHEL-40, RHEL-41, RHEL-42, SECRETS-3.

- Given a provided RHEL host whose `subscription-manager` prints
  `--username is a required parameter in non-interactive mode` and exits 0
  when its input is a pipe
- When a view switch lists and sets the destination with the bound login
- Then the add-on types the username and password at the tool's prompts on its
  controlling terminal, and the destination is listed and set
- And neither value appears in the tool's arguments, its environment or the
  output the add-on keeps
- And a prompt that never comes ends the command at its time limit, and a
  prompt that returns after both answers blocks as `unknown:login-prompt`

### OS-S21 An update module outlives its command

Proves: OS-68, RHEL-45, SAFETY-39.

- Given an `apply` whose command died while the `rhel-update` module on
  `arbiter` downloaded packages, and the module still runs and holds
  `/run/bootwright/rhel-update.lock`
- When the operator runs
  `bootwright operation resume --context lab --id <operation>`
- Then the observer answers `unknown:running` and never `absent`, the step is
  blocked and names `arbiter` and the lock, and its next command is the same
  `operation resume`
- And no second module starts while the earlier one holds the lock
- When the earlier module has ended
- Then the observer reads the receipt and the step continues as OS-62
  describes

### RHEL-S6 A move to another Satellite asks for consent

Proves: RHEL-53, PACKAGES-58, SAFETY-21.

- Given the `rhel-update` step `update` declares `trust` with the action
  `re-register`, the input `reregisterFrom` and the shown input
  `contentBaseURL`
- And a binding on Machine `arbiter` sets `reregisterFrom: sat-a.example.com`
  and `contentBaseURL: https://sat-b.example.com/pulp/content`
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists a `trust` effect `re-register` on `Machine/arbiter`
  naming the binding, both values and the pinned version of
  `satellite-ca-bundle`, and the acceptance id covers it
- And a new version of `satellite-ca-bundle` changes the acceptance id

### RHEL-S7 A `MachineOS` without an updates block

Proves: INPUT-26, OS-35.

- Given a `MachineOS` with `extension: rhel` and without `config.updates`
- When the blueprint validates and Bootwright plans the installation
- Then the installation request selects `release` updates, as it does for the
  explicit default

### RHEL-S8 An update mode without a package source

Proves: OS-38, RHEL-4.

- Given a `MachineOS` with `config.updates.policy: latest`, without
  `config.subscription` and without a configured repository, and another with
  `version: "9"`
- When the operator runs `bootwright validate`
- Then both are refused with `os.invalid`
- And the first message names both sources and the mode `none`

### RHEL-S9 An install from a Satellite

Proves: OS-29, OS-35, RHEL-56, RHEL-57, RHEL-58.

- Given a `MachineOS` with `packageSource: subscription`, a Satellite with a
  private CA, `version: "9.8"`, `config.updates.policy: release`, a 9.8 boot
  medium, and a content view that holds the content of 9.8 only as release `9`
- When the operator runs `bootwright apply`
- Then the installer asks the Satellite for the content of `9`
- And after the first boot the system reaches the Satellite with its certificate
  verified by `/etc/rhsm/ca/satellite-ca.pem`, and `dnf upgrade --refresh` works
- And the system has no release pin, and the install is `done` with 9.8
- Given instead a Satellite that also offers the release `9.8`
- Then the system is pinned to `9.8`
- Given instead a content view whose release `9` already holds 9.9
- Then the install fails with `os.install-not-proved`, and the message names
  9.8, 9.9 and the content view
