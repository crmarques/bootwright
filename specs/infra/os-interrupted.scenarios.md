# Interrupted and failed installs: scenarios

Rules: [interrupted installs](os-interrupted.md), [os](os.md).

### OS-S6 An install is interrupted

Proves: OS-4, OS-47, OS-48, OS-69, OS-70, OS-71, OS-79, OS-80, OS-81, SAFETY-57.

- Given an `apply` whose command died while the installer of `store-03` wrote
  its disk, so the install is `unknown` with the hand-off, the start and the
  power-on recorded, and its stop is admitted
- When the operator runs
  `bootwright operation resume --context lab --id <operation>`
- Then Bootwright observes the machine first, finds it on with this install's
  medium and answers `partial` with continuation `await`
- And it waits for the power-off within the time limit of the installer, ejects
  the medium, starts the root disk, removes the published content, proves OS-45
  and records the install `done`, with no new installer start and no
  `data-loss` effect
- When instead the command died after the hand-off and before the power-on, so
  the machine is off with this install's medium and no start recorded
- Then the continuation is `retry`: the plan shows the `data-loss` effect of
  the root disk again, and after its acceptance Bootwright ejects the medium
  and installs from the start
- When instead the start is recorded but the answer to the power-on was lost,
  so the machine is off with this install's medium and no power-on recorded
- Then the continuation is `retry` too, and the medium is never ejected to
  start the root disk
- When instead the owner mark with the recorded install id answers
- Then the continuation is `installed` and the install finishes without an
  installer start
- When instead the machine holds a medium that this install did not insert
- Then the step stays `safety.unknown-state`, names the foreign medium and
  gives the same `operation resume` as its next command

### OS-S10 An unfinished installer is not forgotten

Proves: OS-47, OS-60, DESTROY-46, MACHINES-98.

- Given the installer of `store-03` did not power the machine off in time
- When the operator powers the machine off, runs
  `bootwright forget --kind Machine --name store-03` and then
  `bootwright apply`
- Then the plan names the forgotten install and asks for the confirmation
  `forgotten-stopped`, and no installer starts before it is accepted
- And a new install needs a fresh root disk proof and the acceptance id of its
  `data-loss` effect, which names that install

### OS-S22 The controller's SSH policy refuses an install

Proves: OS-72, OS-73.

- Given `store-03` whose install generates `ecdsa-sha2-nistp256` host keys, and
  a controller crypto policy that admits no ECDSA host key
- When the operator runs `bootwright apply` and gives the acceptance id
- Then the install refuses before it publishes or starts anything, naming
  `Machine/store-03/ssh-host-keys` and the excluded key type
- And the step is `failed` with `os.install-refused`, and no
  confirmation is asked
- When the operator changes the crypto policy of the controller and runs
  `bootwright apply` again
- Then the install continues with `retry`, shows the `data-loss` effect again
  and, once accepted, installs `store-03` from the start
- And a refusal found after the hand-off record of OS-69 keeps the step
  `unknown`

### OS-S24 A stopped installer is read, powered off and installed again

Proves: OS-70, OS-71, OS-75, OS-76, OS-77, OS-81, OS-83, OS-84, OS-85.

- Given `store-02`, whose installer refuses the root disk before it writes
- When the operator runs `bootwright apply --context lab` and gives the
  acceptance id
- Then within about a minute Bootwright reads the refusal from the evidence
  endpoint, keeps the report in the retained output, records the installer
  failure, powers the machine off and ejects the medium
- And the step is `failed` with `os.install-failed`, its cause names the
  refusal line, and its next command is `bootwright logs --context lab
  --operation <operation> --raw --step Machine/store-02`
- And no lent value or private URL token appears in the retained output, and
  the private publication and the collection key of the attempt are gone
- When the operator corrects the declaration and runs `bootwright apply`
- Then the install continues with `retry` and the corrected request, shows the
  `data-loss` effect again and, once accepted, installs from the start; the
  root disk is never started after the failed installer
- Given instead an installer that stops after it wrote the disk
- Then the cause names the exception line, and the next `apply` is the same
  `retry`
- Given instead an evidence endpoint that never answers
- Then nothing changes, and the wait ends at its time limit with
  `os.installer-unfinished`

### OS-S29 An install that ended without a report

Proves: OS-4, OS-46, OS-70, OS-86.

- Given `store-03`, whose installer powered the machine off, and whose
  installed system then never answered, so the step is `failed` with
  `os.install-not-proved`
- When the operator finds a wrong gateway, corrects it and runs `bootwright
  apply`
- Then Bootwright proves the machine off and the recorded root disk, and the
  plan shows `retry` with the new request and its `data-loss` effect
- Given instead that only a cable was loose, and the operator repairs it and
  runs `bootwright machine power start --name store-03`
- Then the next `bootwright apply` reads the owner mark and finishes the
  install, and installs nothing again
- Given instead that the machine is on and does not answer
- Then the step is blocked with `safety.unknown-state`, and the next command
  is `bootwright machine power stop --name store-03`
- Given instead that the operator gives the machine up and runs `bootwright
  destroy --kind Machine --name store-03`
- Then no registration is asked for, the declared erase runs, and the claim
  ends
