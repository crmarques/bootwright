# Handover: scenarios

Rules: [handover](handover.md). The IDs keep their old `PRODUCT` prefix.

### PRODUCT-S1 A first installation

Proves: CORE-6, CORE-8, CORE-14, PRODUCT-3.

- Given the example inputs and the external services that they name
- When the operator approves and runs `bootwright apply`
- Then independent installs start together
- And the hosting cluster and the Git server are ready before a consumer of
  Git starts
- And each delivered content has one verified owner

### PRODUCT-S2 A change after the hand-off

Proves: CORE-15, PRODUCT-4.

- Given the add-on `ingress` was transferred to Git on `east`
- When a merge changes its address pool while Bootwright is not running
- Then the engine applies the change
- And a later `bootwright apply` keeps the edited pool, and reports where the
  value is managed

### PRODUCT-S3 Loss and recovery

Proves: PRODUCT-5, CORE-10, CORE-11.

- Given the Git server is behind a network partition
- Then its state is `unknown`, and nothing replaces it
- When its loss is confirmed, and the operator restores a recovery point on a
  new controller
- Then the surviving things are identified before any write
- And a pending change of the infrastructure stays pending
- And the engines get access to the restored Git server again
- And data without a backup is shown as a gap

### PRODUCT-S4 One service

Proves: CORE-6, PRODUCT-11, PRODUCT-12.

- Given a `blueprint` with only a managed time server and its machine
- When the operator runs `bootwright apply`
- Then Bootwright verifies an answer of the service and records it
- And a second `apply` writes nothing
- And no remote Git server is contacted

### PRODUCT-S5 Infrastructure first

Proves: PRODUCT-3, PRODUCT-4, PRODUCT-11, PRODUCT-12.

- Given a running cluster and an add-on that allows direct delivery
- When the operator applies it without Git
- Then its native resources are verified
- When the binding later names a repository
- Then Bootwright transfers the content to it
- And if Git becomes unavailable after that, Bootwright leaves the content
  alone

### PRODUCT-S6 Permanent handover

Proves: CORE-14, CORE-16, PRODUCT-13, PRODUCT-14.

- Given a verified transfer in a rehearsal
- When the access of the controller is removed
- Then independent accounts can merge and revert a change, renew a credential,
  restart a manager and use the vendor's maintenance
- And a service can be restored from its own backup
- And a missing key, a needed controller job or a needed Bootwright program
  fails the rehearsal

### PRODUCT-S7 Two supported releases

Proves: CORE-9, CORE-14.

- Given two clusters of one product at different supported releases
- When the operator plans both
- Then each plan uses the client tool and the release data that its own
  declaration selects
- And without one of these tools, only its cluster is blocked, and no other
  release replaces it

### PRODUCT-S9 A transfer stalls

Proves: PRODUCT-17, PRODUCT-18, CORE-15.

- Given the engine on `east` has its read login, and the controller stops
  before the transfer is recorded
- When the operator runs `bootwright operation resume`, and the engine has
  applied nothing yet
- Then Bootwright still has the right to write, and continues at the step that
  has no record
- And when the engine does not answer, Bootwright writes nothing to these
  things and shows `safety.unknown-state`
- And after the recorded transfer, a change in Git takes effect while
  Bootwright does not run

### PRODUCT-S10 What still needs the controller

Proves: PRODUCT-19, PRODUCT-20, CORE-16.

- Given a finished platform whose DNS server runs on the controller, and whose
  engine package only an `apply` upgrades
- When the operator runs `bootwright status`
- Then it lists the DNS server as something that stops without the controller,
  and the engine package and the keys of the Machines as things that go on, each with
  the way to end it
- And after the DNS server moved to another Machine, `status` says that the
  platform runs independent of this controller, and still lists the other two
- And when the record of one service is missing, `status` says `unknown`
- And the vendor's own commands, as the spec of the extension names them,
  restart and upgrade the DNS server without Bootwright

### PRODUCT-S11 The host restarts and Bootwright is gone

Proves: PRODUCT-13, PRODUCT-21, PROVIDERS-64.

- Given a finished platform with a DNS server on `bastion-01`, and `guest-01`
  and `guest-02` on the hypervisor `kvm-01`
- And the operator stopped `guest-02` with `bootwright machine power stop`,
  and then removed Bootwright from the controller
- When `bastion-01` and `kvm-01` lose their power and start again
- Then the DNS server, the networks of `kvm-01` and `guest-01` run without any
  command
- And `guest-02` stays off
