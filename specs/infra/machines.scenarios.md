# Machines: scenarios

Rules: [machines](machines.md).

`store-01` is a physical machine of the provider `rack` and a member of the
storage cluster `store`. `east-01` is a physical member of `east`, whose
installer writes the system.

## Identity and inventory

### MACHINES-S2 A cable is moved to another server

Proves: MACHINES-22.

- Given `east-01` whose hardware controller reports a MAC set other than its
  `nics`
- When the operator runs `bootwright apply`
- Then Bootwright blocks `east-01` with `safety.identity-mismatch`
- And `east` waits for it, while `store` continues

### MACHINES-S6 A failed server is replaced

Proves: MACHINES-21.

- Given the server of `store-01` died and a new server took its place
- When the operator removes `store-01` from `blueprint`, runs `destroy
  --undeclared` and then `forget` for the parts that stay `unknown`
- And adds a Machine for the new server with its controller address and MAC set
- Then the next `apply` records the new identity and installs it

### MACHINES-S12 Exclusive host inventory

Proves: MACHINES-2, MACHINES-11, MACHINES-57.

- Given a physical Machine that references one host with two wired ports
- When another Machine claims that host, or a host repeats the MAC of a port
- Then validation fails before a provider acts
- And another system UUID at the same address blocks recovery

### MACHINES-S17 A controller address moves

Proves: MACHINES-62.

- Given `store-01` is recorded, and its host declares a new `bmc.address`
- When the new address reports another system UUID and the operator runs
  `bootwright apply`
- Then Bootwright blocks the Machine with `safety.identity-mismatch` and keeps
  the recorded address and claim
- And when the new address reports the recorded identity, the next `apply`
  uses it and moves the claim

### MACHINES-S24 An installed host keeps its install identity

Proves: MACHINES-67.

- Given an installed physical Machine
- When the operator changes how its controller verifies the artifact server
- Then Bootwright shows no change of the Machine and plans no reinstall
- And the next boot of the installer uses the new trust

### MACHINES-S31 A controller that cannot verify the artifact server

Proves: MACHINES-76, MACHINES-77.

- Given a physical machine whose controller cannot verify the artifact server
- When the operator runs `bootwright apply`
- Then Bootwright blocks it with `machines.media-trust-unavailable` before it
  publishes the medium
- And with an exception on its BareMetalHost, the plan shows a `trust` effect
  with the warning
- And a controller that redirects to another host never gets the login

## Writing disks

### MACHINES-S22 Firmware is proved before the installer boots

Proves: MACHINES-36, MACHINES-37, MACHINES-38.

- Given `east-01` whose firmware declares `mode: prove` and `secureBoot: true`
- When the operator runs `bootwright apply` and the machine reports Secure Boot
  off
- Then Bootwright fails the install step with `apply.step-failed`, names
  `firmware.secureBoot`, writes no setting and boots no installer
- And with `mode: enforce` Bootwright sets Secure Boot, reads it back and then
  boots the installer

## Provided and blank machines

### MACHINES-S8 A provided machine stays

Proves: MACHINES-4, MACHINES-6.

- Given a `provided` Machine with an add-on run
- When the operator destroys the Machine
- Then Bootwright removes the add-on run and its records
- And it does not power the machine on or off, erase it or change it

### MACHINES-S9 Allocate one blank guest

Proves: MACHINES-1, MACHINES-55.

- Given an `uninstalled` Machine with a profile and no guest settings
- When a creation reply is lost and the approved operation resumes
- Then Bootwright verifies the owned, stopped machine and its disk ids before
  it records completion
- And it starts neither an installer nor a second guest

### MACHINES-S10 A changed contact

Proves: MACHINES-56.

- Given a `provided` Machine with a new address under its existing contact
  name
- When the endpoint presents an unknown host key
- Then Bootwright blocks access, assigns no address and does not accept the
  new identity

## Power and media

### MACHINES-S4 A provided machine cannot be stopped

Proves: MACHINES-41.

- Given a `provided` Machine that is not the controller
- When the operator runs `bootwright machine power stop --name <m>`
- Then Bootwright refuses with `machines.power-refused` and changes nothing

### MACHINES-S16 A hard power-off of a cluster member

Proves: MACHINES-61.

- Given `store-01` is recorded as a member of `store`
- When the operator runs
  `bootwright machine power stop --name store-01 --hard --yes`
- Then Bootwright refuses with `safety.acceptance-required` before any power
  command
- And the same command with the acceptance id of its `data-loss` effect, which
  names `store`, powers the machine off

### MACHINES-S19 Prepare physical hosts before installation

Proves: MACHINES-41, MACHINES-44, MACHINES-45, MACHINES-63, MACHINES-64,
MACHINES-88, MACHINES-94.

- Given a declared physical host without an installation record
- When the operator runs `machine bmc info` and the NIC inventory is
  incomplete
- Then it shows the endpoint with identity unchecked and changes nothing
- When the operator checks power or previews a stop
- Then Bootwright reads the hardware without a claim or a power change
- And a rejected certificate names the TLS check and shows no response
- And a check of two hosts returns the second reading when the first fails
- And one conflicting or changed target prevents the whole batch from starting
- And an approved stop reserves the hardware and completes no installation
- And ejecting an unrecorded medium needs approval for the same host and
  image, and no preview or error shows its address

## Erase and removal

### MACHINES-S25 An installed virtual machine is destroyed

Proves: MACHINES-68, MACHINES-93, OS-50, PROVIDERS-7.

- Given `git-01`, a virtual machine that Bootwright installed and registered,
  and which runs
- When the operator runs `bootwright destroy --kind Machine --name git-01` and
  gives the acceptance id
- Then the plan shows one step for `Machine/git-01` that names the native id as
  a `data-loss` effect
- And Bootwright gives back the registration, stops the machine hard and
  deletes it with its recorded disks
- And it retires the install record and the allocation together once the
  provider reports the machine absent
- And a machine whose owner mark names another context blocks the step with
  `safety.identity-mismatch` and stays

### MACHINES-S32 A medium of another attempt

Proves: MACHINES-78.

- Given `store-01`, whose controller shows a medium that the receipt of the
  attempt does not name
- When the step reaches the eject
- Then it leaves the medium in place and blocks
- And a damaged receipt blocks too: it does not count as no receipt
