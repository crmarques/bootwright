# Architecture: scenarios

Rules: [architecture](architecture.md). `store` is a storage cluster on the
physical machines `store-01` to `store-06` and on `store-arbiter`, which
others installed. `east` and `west` are Kubernetes clusters. `hub` runs on
virtual machines that the provider `cloud` creates on `west`.

### ARCHITECTURE-S1 A machine and an add-on run in one plan

Proves: ARCHITECTURE-2, ARCHITECTURE-3.

- Given the seven machines of `store`, and a binding of the add-on
  `host-tuning` on them
- When the operator runs `bootwright apply`
- Then the plan installs six machines and only checks the provided one
- And the step of the add-on waits for its machine to be ready
- And the runner starts the install and the add-on playbook in the same way,
  and each step has a record of the same form
- And a request for a target outside the plan is refused before it starts

### ARCHITECTURE-S2 A result is lost

Proves: ARCHITECTURE-4.

- Given a step of `store` has started an upgrade in the product
- When the Bootwright process is killed before the call returns its result
- Then the step is `unknown`, and nothing that needs it starts
- And the next `bootwright apply` observes the step before it acts

### ARCHITECTURE-S3 A step reads a secret value

Proves: ARCHITECTURE-5, ARCHITECTURE-6.

- Given a step with a declared password as input
- When the step runs
- Then the call gets the value as a private file
- And after the step no file with the value remains on the controller
- And the record holds the version id of the value, never the value

### ARCHITECTURE-S4 Only the sync runs between commands

Proves: ARCHITECTURE-8, ARCHITECTURE-9.

- Given an `apply` that ended with every object done
- When a person pushes a commit to a repository on the Git server
- Then only the sync back that the timer of the context starts fetches the
  commit into the copy
- And the engine of each cluster applies the change, and Bootwright changes
  nothing there
- And no service, agent or timer of Bootwright exists on a machine or in a
  cluster

### ARCHITECTURE-S5 Removal through the vendor's tool

Proves: ARCHITECTURE-1.

- Given a cluster of the extension `fake`, whose product has a removal command
- When the operator runs `bootwright destroy --all` and types the acceptance id
- Then Bootwright removes the cluster with that command
- And it deletes no file and no process of the product in another way

### ARCHITECTURE-S6 A provider does not answer

Proves: ARCHITECTURE-7.

- Given the API of `west`, the host of the provider `cloud`, does not answer
- When the operator runs `bootwright apply`
- Then the machines of `hub` are blocked as `unknown`, and so is `hub`
- And Bootwright creates none of them through another provider
- And `east` and its machines continue

### ARCHITECTURE-S7 A refusal keeps its code

Proves: ARCHITECTURE-20.

- Given an implementation that refuses with one of its codes and adds local
  context
- When the step ends
- Then the message shows that code
- And an ordinary vendor error whose text holds the same code gives
  `safety.unknown-state`
- And neither one permits a write

### ARCHITECTURE-S8 A reviewed source changes

Proves: ARCHITECTURE-12, SAFETY-19, SAFETY-20.

- Given the plan of a service update with a new image digest
- When the same review is shown twice
- Then its effect names the old and the new digest, and the acceptance id is
  the same
- And another new digest gives another acceptance id

### ARCHITECTURE-S9 The controller is killed during an install

Proves: ARCHITECTURE-13, ARCHITECTURE-14.

- Given the install of `store-01`, whose record names a private path on the
  artifact server `files` and a temporary file of the runner that hold its
  recovery passphrase
- When the Bootwright process is killed before the machine starts from the
  medium
- Then the next `bootwright apply` removes both locations and records the
  removals, before another step acts
- And if `files` does not answer, the step of `store-01` stays blocked with
  `safety.unknown-state`, and the message names the private path
- And when it was killed while the installer ran, the private path stays until
  the installer has powered the machine off

### ARCHITECTURE-S10 A package imports a lower row

Proves: ARCHITECTURE-11, ARCHITECTURE-18.

- Given a change that makes `internal/plan` import `internal/workspace`
- When the architecture tests run
- Then they fail and name both packages with their rows
- And a new package that no row lists fails until a row names it
- And `internal/engine` fails when it imports `os/exec`

### ARCHITECTURE-S11 A call ends without its final record

Proves: ARCHITECTURE-4, PROTOCOL-6, PROTOCOL-7.

- Given a call of an install step that exits with status 0 and wrote no
  `completed` record
- When the call ends
- Then the runner has no result, and the step stays `unknown`
- And a record with a member that its phase does not define gives the same
  answer

### ARCHITECTURE-S12 The sync admits the recorded commit

Proves: ARCHITECTURE-10.

- Given a `done` publication of a repository recorded at blueprint commit A,
  and a later commit B that changes its route
- When the sync timer reads the recorded publication
- Then it admits commit A and uses the route of A, never the route of B

### ARCHITECTURE-S13 A product name enters the core

Proves: ARCHITECTURE-22, ARCHITECTURE-23, ARCHITECTURE-24, CORE-1.

- Given a change that adds to a core file a word from the `words` of an
  extension, or an import of a package under `extensions/`, or a comparison of
  `extension` with the name of one product
- When the architecture tests run
- Then each of the three fails, and the message names the file and the
  extension that the word belongs to
