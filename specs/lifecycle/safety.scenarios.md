# Safety: scenarios

Rules: [safety](safety.md).

### SAFETY-S1 A lab context finds the production virtual machines

Proves: SAFETY-1, SAFETY-2, SAFETY-8.

- Given a context `lab` on another controller, whose `blueprint` is a clone
  of the production one
- And its provider `cloud` reaches the same host cluster as production
- When the operator runs `bootwright apply` in `lab`
- Then the observation finds the virtual machine `hub-01`, with the owner mark
  of the production context
- And Bootwright reports it with `safety.foreign` and blocks `hub` and
  everything that needs it
- And it changes nothing on that virtual machine

### SAFETY-S3 A hardware controller that does not answer

Proves: SAFETY-3, SAFETY-8, SAFETY-39.

- Given the last install of `store-02` ended `unknown`
- When the operator runs `bootwright apply` and the hardware controller of
  `store-02` times out
- Then Bootwright keeps the state `unknown` and reports
  `safety.unknown-state`
- And it does not install the machine again
- And `store` and what needs it are blocked, while the installs of `east` and
  `west` continue
- And the command ends with exit code 1

### SAFETY-S4 A second command during an apply

Proves: SAFETY-5, SAFETY-33, SAFETY-34, SAFETY-35.

- Given an `apply` that is installing the machines of `store`
- When the operator runs `bootwright machine power stop --name store-01`
- Then that command reports `safety.object-busy`, names the `apply`, its
  operation id and when it started, and ends without acting
- When the operator runs `bootwright secret set --name git-root-password`
- Then the value is stored, and the running apply keeps its pinned version
- When the operator runs `bootwright recovery backup --output-file b.enc`
- Then it is refused with `safety.context-busy`

### SAFETY-S5 Two contexts declare one server

Proves: SAFETY-12, SAFETY-13, SAFETY-14.

- Given a context `prod` that has installed `store-01` and claimed it
- And a context `lab` on the same controller that declares a Machine with the
  same hardware controller endpoint
- When the operator runs `bootwright apply` in `lab`
- Then `lab` blocks that Machine with `safety.claimed-elsewhere` before any
  power or media effect
- And if one `blueprint` declared that endpoint twice, Bootwright would refuse
  it with `safety.duplicate-hardware`

### SAFETY-S6 The installer finds another disk

Proves: SAFETY-6, SAFETY-17, SAFETY-18.

- Given the root disk of `east-02` is declared by serial number
- And someone replaced that disk with another disk of the same size
- When the installer of `east` checks the disk right before its first write
- Then it finds no disk with that serial number and size, and it stops
- And it writes no disk
- And Bootwright reports `safety.identity-mismatch` and blocks `east`

### SAFETY-S7 Taking back after a restore

Proves: SAFETY-9, SAFETY-10, SAFETY-11.

- Given a context that was restored from a backup older than its last
  operation
- And the DemoVolume `data` carries the context's owner mark but has no record
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then the plan shows "take back DemoVolume data" as a `trust` effect, with
  its native id
- And the volume is not changed until the operator accepts the acceptance id
- And after the acceptance Bootwright records the volume and compares its
  request

### SAFETY-S8 Two add-ons that change one credential

Proves: SAFETY-32, SAFETY-38, SAFETY-39, SAFETY-40.

- Given two binding targets, `east` and `west`, whose steps change the same
  credential of `store`
- When the first step loses its worker connection
- Then the second cannot change credentials while the first may still run
- And a repeated command observes the first intent before it attempts another
  change

### SAFETY-S14 A step that targets the controller host

Proves: SAFETY-30, SAFETY-31.

- Given a Machine `edge-01` without `spec.access.local` whose recorded system
  UUID equals the system UUID of the controller host
- When the operator runs `bootwright apply --kind Machine --name edge-01`
- Then Bootwright refuses with `safety.controller-target` before any change
- And `bootwright machine power restart --name edge-01` is refused in the same
  way

### SAFETY-S15 Power off only what Bootwright installed

Proves: SAFETY-25, SAFETY-26, SAFETY-27, SAFETY-28.

- Given a physical Machine `east-04` that is on and whose system Bootwright
  did not install, and a `provided` Machine `bastion-01`
- When `bootwright apply` reaches the install step of `east-04`
- Then Bootwright does not power it off and inserts no media
- And it blocks the Machine with `safety.machine-on`
- And `bootwright machine power stop --name bastion-01` is refused
- When the operator runs
  `bootwright machine power stop --name store-01 --hard` on a recorded member
  of `store`
- Then the plan shows a `data-loss` effect that names `store` and an
  acceptance id, and `--yes` alone does not accept it

### SAFETY-S16 A hold left by a command that is gone

Proves: SAFETY-33, SAFETY-37.

- Given an `apply` that started the install step of `west` and was killed
  while the playbook of that step still runs
- When the operator runs
  `bootwright forget --kind KubernetesCluster --name west` with the
  acceptance id
- Then the command reports `safety.object-busy`, names the killed `apply` as a
  stale holder and ends without acting, and the hold stays
- When the playbook has ended and the operator runs the same command again
- Then the command takes the hold

### SAFETY-S17 One server used over SSH and through its hardware controller

Proves: SAFETY-14, SAFETY-15, SAFETY-58, SAFETY-64.

- Given a context `prod` that applied `store-04` as a `provided` Machine over
  SSH, so it claimed the MAC addresses and the UUID that the host reports
- And a context `lab` on the same controller that declares a physical Machine
  whose `BareMetalHost` lists one of those MAC addresses
- When the operator runs `bootwright apply` in `lab`
- Then `lab` blocks that Machine with `safety.claimed-elsewhere` before any
  power or media effect
- And had `lab` claimed the server first, `prod` would block `store-04` with
  `safety.claimed-elsewhere` before any add-on run or cluster member on it
- When the operator runs `bootwright forget --kind Machine --name store-04` in
  `prod`
- Then the claim is released and `lab` can claim the server
- And a `done` record of a `provided` Machine without its claim digest blocks
  with `safety.unknown-state` before any read or add-on run

### SAFETY-S18 A creation cut at any point

Proves: SAFETY-59.

- Given an `apply` that was killed while it created the firewall service of a
  managed `DNSServer`, and the admitted stop of that attempt (SAFETY-56)
- When the operator runs `bootwright apply` again
- Then the firewall service is absent or carries the owner mark of the
  context, at whichever call the earlier command was killed
- And the step continues, and nothing reports `safety.foreign`

### SAFETY-S20 A mark whose creator cannot be read

Proves: SAFETY-65.

- Given the DemoVolume `data` has no record, and its implementation reports
  the context's owner mark without a creating operation
- When the operator runs `bootwright apply`
- Then Bootwright counts the volume as `foreign` and offers no take back

### SAFETY-S23 Two systems behind one hardware controller

Proves: SAFETY-38, PROTOCOL-2.

- Given two `BareMetalHost` objects whose addresses name two systems on one
  host, and a third on another host
- When the operator powers on the Machines of all three
- Then the first two run one after the other, and the third in parallel
- And a step of a cluster that only reads the facts of these Machines waits
  for none of them
