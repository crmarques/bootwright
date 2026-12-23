# Evidence: scenarios

Rules: [evidence](evidence.md).

### SAFETY-S10 Identity after creation

Proves: SAFETY-6, SAFETY-19, SAFETY-24, SAFETY-44, SAFETY-45, SAFETY-46.

- Given a new virtual machine, and an existing host whose disks need an
  inventory boot
- When the operator previews the plan
- Then the creation of the virtual machine and the write on its new disk have
  linked identities, and the existing host needs discovery before approval
- When the reply to the creation is lost and the operator tries again
- Then Bootwright observes the same provider task
- And a different disk or a missing receipt stops the write

### SAFETY-S12 A confirmed stop does not end an unknown state

Proves: SAFETY-43, SAFETY-55, SAFETY-56, SAFETY-57.

- Given an add-on step on `store` whose worker connection was lost after
  dispatch, so the record of the step holds its operation, request, attempt
  and pin and the outcome `unknown`
- When the operator runs `bootwright apply`
- Then the plan names the open call and the place where it worked, and asks
  for the confirmation `attempt-stopped`
- And without it the step stays blocked with `safety.unknown-state`
- When the operator checked the host and accepts the plan, and the observation
  of the native job times out
- Then the step stays `unknown` and does not act
- When a later command shows that the job ended
- Then the step goes on from the recorded attempt

### SAFETY-S13 A protected file that does not hold

Proves: SAFETY-49, SAFETY-50, SAFETY-51.

- Given a fencing file under `/etc/bootwright/fenced/<context-id>/` that is
  writable by its group
- When the operator runs `bootwright recovery activate`
- Then Bootwright treats the file as missing and reports
  `safety.fencing-required`
- When the file is root-owned and correct but names another context id
- Then Bootwright does not admit it
- When a correct file is admitted, and an administrator replaces it with other
  content during the operation
- Then the next check stops progress
- And an admitted file that only reaches `expires` during the operation does
  not stop it

### SAFETY-S29 The former writer may still be alive

Proves: SAFETY-79, SAFETY-80, SAFETY-81, SAFETY-53.

- Given a context that was restored after its controller stopped answering
- When the operator runs `bootwright recovery activate` with a correct
  acceptance id and no fencing file
- Then Bootwright contacts no target, reports `safety.fencing-required`, and
  names the path, the former controller and the activation id
- And no confirmation, no waiting time and no change of the declaration helps
- When the administrator cut that controller off and wrote the file
- Then the next plan has another acceptance id, and calls the file the word of
  its author
- And Bootwright checks the same bytes again before each publication and before
  the freeze ends

### SAFETY-S19 The command dies during a long apply

Proves: SAFETY-39, SAFETY-56, SAFETY-57, SAFETY-60, SAFETY-61, SAFETY-62,
SAFETY-67, PROTOCOL-20.

- Given an `apply` whose command died while it waited for the install of `east`
  and ran an add-on binding on `bastion-01`, so both records are `unknown` with
  the boot id, the dispatching process and the process namespaces of its calls
- And the implementation of `east` lists `act` in `provesStop`, and the add-on
  step does not declare it
- And no process of either attempt runs any more
- When the operator runs
  `bootwright apply --context lab`
- Then Bootwright admits the stop of the install by itself and observes it,
  and it waits for an install that still progresses
- And for the binding the plan names the open call and `bastion-01`, and asks
  for the confirmation `attempt-stopped`
- When instead the command died while it published a medium of `east`, and the
  implementation of the artifact server does not list `publish`
- Then that step needs the confirmation too, and the plan names that call
- When instead an SSH client in a namespace of the `east` attempt still runs as
  process 4242, started with `sudo` and an empty environment
- Then that step is blocked with `safety.unknown-state`, the message names
  process 4242 with its command name, process group and session and the
  command that stops it, Bootwright does not signal it, and the next command
  is the same `apply`
- And no confirmation is taken for that attempt while process 4242 runs
- When the controller rebooted since the dispatch
- Then the stop of the install is admitted whatever the process table holds
- And a record written without a worker identity needs the confirmation

### SAFETY-S31 A newer package does not vouch for the old one

Proves: SAFETY-67, EXTENSIONS-11.

- Given a call `act` of version 1.2 of an extension that was cut, and version
  1.2 does not list `act` in `provesStop`
- And a commit of `blueprint` that selects version 1.3, which lists it
- When the operator runs `bootwright apply`
- Then the plan continues the step with version 1.3, because that version
  reads the recorded state
- And it still asks for the confirmation `attempt-stopped`
