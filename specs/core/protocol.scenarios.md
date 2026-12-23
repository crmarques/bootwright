# Protocol: scenarios

Rules: [protocol](protocol.md). Each one runs with both runtimes.

### PROTOCOL-S1 What a call receives

Proves: PROTOCOL-1, PROTOCOL-2, PROTOCOL-8.

- Given a controller process with a token in its environment, and a step whose
  input holds the text `{{ lookup('env', 'HOME') }}`
- When the step runs
- Then the call sees only the variables of PROTOCOL-1, and the input as that
  text
- And its Secret file can be read only by the account of the call, and is gone
  after the attempt

### PROTOCOL-S13 The machines of a playbook

Proves: PROTOCOL-19, EXTENSIONS-22.

- Given an implementation with the right `members`, whose `act` is a playbook
  with a play for `members` and one for `localhost`, and which uses a module of
  its `shared/`
- When the step of a cluster with three members runs
- Then the first play reaches exactly these three Machines, each with the lent
  key and its recorded host key, and no other host is in the inventory
- And the second runs on the controller as the account of the call
- And both use the module as `bootwright.<name>.<module>`

### PROTOCOL-S2 A success that is no result

Proves: PROTOCOL-6, PROTOCOL-7, PROTOCOL-9.

- Given a call that ends with exit status 0, prints `done`, and writes no
  final record
- When the step ends
- Then Bootwright records it as `unknown`
- And the same holds for a record over 64 KiB, or with an unknown member, and
  for a `completed` of `observe` without `evidence`
- And the printed text is only in the retained output

### PROTOCOL-S3 A call passes its deadline

Proves: PROTOCOL-5, PROTOCOL-11.

- Given a call that started a task in the product and wrote its id in
  `prepared`
- When the deadline passes
- Then the runner stops the call and each process that it started
- And the next `observe` gets that id in `unverified`, and answers `unknown`
  while the task still runs

### PROTOCOL-S4 A reason that the extension does not define

Proves: PROTOCOL-10.

- Given a call that refuses with a code of another extension
- When the step ends
- Then the message shows an unknown error of this implementation, and keeps
  the text it gave as retained output

### PROTOCOL-S5 A newer core and an older implementation

Proves: PROTOCOL-3.

- Given a request with one more member than the implementation knows
- When the operation runs
- Then it gives the same result as without that member

### PROTOCOL-S6 A vendor error that repeats a password

Proves: PROTOCOL-13.

- Given a call whose vendor tool prints the lent password in its error, and
  an implementation that copies the error into `nativeError`
- When the step fails
- Then the message, the record and the log show `[redacted]` in its place
- And a control character in the same text is shown escaped

### PROTOCOL-S7 A pure call reaches out

Proves: PROTOCOL-14, INTERFACES-5.

- Given an implementation whose `validate` opens a connection, reads the
  keyring and writes a file outside its work folder
- When the operator runs `bootwright validate`
- Then each of the three fails inside the call, and nothing changed outside
  the work folder
- And on a controller that cannot give these limits the call does not start:
  the command ends with `controller.not-ready`

### PROTOCOL-S10 A call goes beyond its rights

Proves: PROTOCOL-12, TRUST-43, EXTENSIONS-12.

- Given an implementation whose `act` has only the right `network`
- When that `act` tries to read the keyring, to write below `/etc`, to end a
  process of Bootwright and to log in to a machine
- Then each try fails inside the call, and only its connections work
- And a process that it left in the background is gone when the call ends
- When version `1.1.0` of the extension adds the right `members`
- Then `extension add` marks that right as new and asks for a `trust`
  acceptance again, and no context uses `1.1.0` before it

### PROTOCOL-S8 Two implementations work on one machine

Proves: PROTOCOL-15, INTERFACES-3.

- Given the install of `store-01`, whose host has a controller login and whose
  profile names a passphrase for its disks
- When the flow calls `boot` of the provider and `prepare` of the installer
- Then `boot` gets the controller login and the `spec` of the host and of its
  provider, and no passphrase
- And `prepare` gets the passphrase and the host keys that the core made, and
  no controller login
- And a later `act` of the installer reaches `store-01` in the group `machine`

### PROTOCOL-S11 A controller is lost while a machine starts

Proves: PROTOCOL-17, STATE-93, INTERFACES-8.

- Given a `boot` that gave `prepared` with the point `inserted`, and the
  controller lost power before the machine ran
- When the operator runs `bootwright operation resume`
- Then the record says that the medium is in, and not that the machine started
- And a `boot` that completes without the point `started` has failed

### PROTOCOL-S12 An output that is a link

Proves: PROTOCOL-18, INTERFACES-4.

- Given a call that puts a link to `/etc/shadow` in `bw.outputs` under the name
  of an output
- When the call ends
- Then the core does not follow the link, and the step fails with
  `apply.step-failed`
- And the same holds for a second name of another file, for a folder, and for
  an output of more than 1 MiB

### PROTOCOL-S9 The core does not answer

Proves: PROTOCOL-16, PLAN-11.

- Given a call that wrote `prepared` and waits, and the core cannot save the
  record of it
- When the core closes the reply channel
- Then the call ends without an effect
- And the step is not `done`, and nothing was changed in the product
