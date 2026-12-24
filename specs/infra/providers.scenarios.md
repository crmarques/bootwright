# Machine providers: scenarios

Rules: [providers](providers.md).

### PROVIDERS-S1 The first apply of a provider that runs on a cluster

Proves: PROVIDERS-5, PROVIDERS-13, PROVIDERS-50, PROVIDERS-51.

- Given `cloud`, whose host is the installed cluster `west` and which requires
  `virtualization` and `storage` there
- And `cloud` gives the machines of `hub`, which runs the managed Git server
- When the operator runs `bootwright apply`
- Then Bootwright applies the add-on runs that deliver both capabilities on
  `west` itself
- And only then it creates the virtual machines, powered off

### PROVIDERS-S5 Removing the running virtual machine of a member that left

Proves: PROVIDERS-7, PROVIDERS-8, PROVIDERS-9.

- Given the Machine `hub-04`, a member of `hub`, whose virtual machine runs
- When the operator runs `bootwright destroy --kind Machine --name hub-04`
- Then the plan shows the leave step and a `data-loss` effect with the
  machine's native id and the acceptance id
- And after the operator accepts it, the member leaves `hub` and Bootwright
  stops the virtual machine with the hard stop
- And it deletes the virtual machine and its disks only after the provider
  reports it off

### PROVIDERS-S7 Renewed access to a host

Proves: PROVIDERS-54, PROVIDERS-55.

- Given a provider with a recorded host identity
- When the operator renews the login of the provider
- Then Bootwright verifies the rights and the identity before it switches
- And another identity blocks the change (`safety.identity-mismatch`) without
  recreating a virtual machine

### PROVIDERS-S8 A host changes its address

Proves: PROVIDERS-54, PROVIDERS-55.

- Given a provider whose host address changes in `blueprint`
- When the new address reports another native identity
- Then Bootwright blocks with `safety.identity-mismatch`
- And when it reports the recorded identity, the next `apply` uses it

### PROVIDERS-S11 A result on emulated hardware

Proves: PROVIDERS-11.

- Given a rule marked `[hardware]` whose test passed on a host of a provider
  with `emulated: true`
- When the evidence of that rule is reported
- Then the record says `emulated`, and the rule is still listed as missing
  live evidence

### PROVIDERS-S12 A default login of a physical provider

Proves: PROVIDERS-10.

- Given `rack` with a default login and default trust, and a host with a login
  of its own
- When Bootwright connects to the hardware controller of that host
- Then it uses the login of the host and the trust of the provider
- And a host without any login, below a provider without a default, is refused

### PROVIDERS-S13 A profile changes

Proves: PROVIDERS-6, PROVIDERS-61.

- Given a virtual machine made from the profile `member`
- When the operator makes `diskGiB` of `member` larger and runs
  `bootwright apply`
- Then the existing machine keeps its disk and is reported with
  `apply.initial-field-changed`
- And a new Machine gets the larger disk

### PROVIDERS-S14 A host without what a step needs

Proves: PROVIDERS-60.

- Given a provider whose host lacks the network of an attachment
- When the operator runs `bootwright apply`
- Then Bootwright blocks the provider with `providers.host-not-ready` and
  names the network
- And no virtual machine is created

### PROVIDERS-S15 A capability that nothing delivers

Proves: PROVIDERS-52.

- Given `cloud` requires `virtualization` and no binding delivers it on `west`
- When the operator runs `bootwright validate`
- Then Bootwright refuses `cloud` with `bindings.not-delivered`

### PROVIDERS-S16 A clone of an approved template

Proves: PROVIDERS-62.

- Given a provider with the feature `clone` and without `startsOnCreation`, and
  a template whose identity differs from the approved one
- When the operator runs `bootwright apply`
- Then no machine is cloned
- And with the approved template, the new disks are proved to be separate from
  those of the template before the first start

### PROVIDERS-S17 A medium that is already in the machine

Proves: PROVIDERS-63.

- Given a provider with `mediaBy: file`, and a `boot` that was cut off when
  the medium was in the machine
- When the operator runs `bootwright apply` again
- Then the provider names the medium by its SHA-256 and does not read it again
- And when the medium was built again since, the two values differ, and
  Bootwright does not take the old medium for the new one

### PROVIDERS-S18 A cloud gives the machines

Proves: PROVIDERS-65, PROVIDERS-66.

- Given a provider with the features `clone` and `startsOnCreation` and without
  `boot`, and a Machine on it whose `MachineOS` has an `image`
- When the operator runs `bootwright validate`
- Then it is refused with `interfaces.unsupported`, which names `boot`
- When the `MachineOS` has a `template` instead, and `bootwright apply` is cut
  off after the creation request was sent
- Then the next `apply` finds the machine by its owner mark and creates no
  second one
- And it checks the receipt and the disks before the first login
- When a disk of the new machine is one of the template
- Then Bootwright logs in nowhere, stops that machine, deletes its first-start
  data from the provider and blocks the Machine
