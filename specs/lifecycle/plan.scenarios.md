# Plan: scenarios

Rules: [plan](plan.md), [dataflow](dataflow.md) for PLAN-75 and PLAN-77,
[apply](apply.md) for PLAN-3, PLAN-5, PLAN-38, PLAN-39, PLAN-46, PLAN-62 and
PLAN-66 to PLAN-69.

### PLAN-S1 A commit arrives while an operation works

Proves: PLAN-1, PLAN-3, PLAN-5.

- Given an `apply` that pinned commit `7f3a2c1` of `blueprint`
- When a person pushes a commit that adds a label to `west` while the
  operation still works
- Then the operation uses only `7f3a2c1`, and the binding selections do not
  change
- And the next `apply` syncs back, pins the new head and plans again

### PLAN-S2 A renewed login

Proves: PLAN-8, PLAN-10.

- Given every step of `hub` and of the add-on run `git-service` on it is
  `done`
- When the operator replaces the management login of the Git server and
  applies
- Then the request of the managed GitServer `git` changes
- And the install of `hub` and every step that does not read that Secret keep
  an equal request and are skipped

### PLAN-S3 An immutable field changes

Proves: PLAN-17, PLAN-26, PLAN-27.

- Given `east` and `west` are `done`
- When a commit changes an `immutable` field of `east`, and the operator runs
  `bootwright apply`
- Then `east` is blocked with `apply.immutable-field-changed`, which names the
  `destroy` command, and no step that needs `east` acts
- And every step of `west` and of `store` is decided and run as usual, and the
  command ends with exit code 1

### PLAN-S4 A half-done install with a changed declaration

Proves: PLAN-5, PLAN-11, PLAN-26, PLAN-30.

- Given an interrupted install in `op-40` that already runs its installed
  system, and a later commit that changes its disk
- When the operator runs `bootwright apply --dry-run`
- Then the plan shows the original disk and the changed one, and the `partial`
  install is blocked with `apply.pending-object`
- And Bootwright writes to neither disk

### PLAN-S5 A lost cluster is built again

Proves: PLAN-26, PLAN-31.

- Given a cluster on provider `cloud` whose steps are all `done`, and its
  Machines were deleted on `west`
- When the operator runs `bootwright apply`
- Then each of its Machines observes as `absent` and is created again
- And its install, its engine and its add-on runs are planned after that when
  they are absent, with fresh identity checks

### PLAN-S6 A cluster that does not answer

Proves: PLAN-17, PLAN-26.

- Given `west` is `done` and its API does not answer
- When the operator runs `bootwright apply`
- Then the steps of `west` observe as `unknown`, and `west` and the steps that
  need it are blocked with `safety.unknown-state`
- And `east`, `store` and `hub` continue, and nothing of `west` is created
  again

### PLAN-S7 A note shows once, and `diff` keeps it

Proves: PLAN-29, PLAN-35, PLAN-41.

- Given `east` is `done`
- When a commit changes an `initial` field of `east`, and the operator runs
  `bootwright apply` twice
- Then the first plan shows `apply.initial-field-changed` for `east`, and the
  second plan does not show it
- And `bootwright diff` lists the changed `initial` field every time

### PLAN-S8 A scoped apply

Proves: PLAN-38, PLAN-39, PLAN-66, PLAN-67.

- Given every object is `done`, and a commit changes an input of a binding
  that targets the Machines with the label `role=store`
- When the operator runs `bootwright apply --kind Machine -l role=store
  --with-bindings`
- Then the selector is resolved against the pinned commit, and the plan holds
  those Machines, the runs of the binding on them, and the steps that they
  need
- And only the runs with the changed input act, and every other step in the
  plan is observed and skipped
- And no step of `store`, `east` or `west` is in the plan

### PLAN-S9 Provision one cluster

Proves: PLAN-38, PLAN-39, PLAN-46, PLAN-66, PLAN-67.

- Given the full platform
- When the operator selects only `KubernetesCluster/east`
- Then the plan includes its physical machines and install prerequisites, but
  no application binding, publication or hub merely because of its labels
- And with `--with-bindings` the plan shows the path from an application
  binding through its repository to the Git server, the cluster that hosts it
  and the capabilities that it needs
- And an unchanged retry keeps that exact selection

### PLAN-S10 A missing publication pin

Proves: PLAN-47.

- Given a pinned publication and no pin for the repository of a later route
- When Bootwright plans
- Then the plan fails with `git.invalid` and changes no request
- And after the pin is restored, a retry gives the same requests as a fresh
  plan

### PLAN-S11 Preview an interrupted operation

Proves: PLAN-40, PLAN-44, APPLY-4.

- Given an interrupted `apply` for `east`, and a later commit that changes
  `store`
- When the operator runs `bootwright diff --kind KubernetesCluster --name
  east`
- Then it shows the unfinished steps of `east` as continued and does not
  change the operation record
- When the operator runs `bootwright diff` for `store` only
- Then it shows the change of `store`, and one note names the unfinished
  operation of `east`
- And `diff --observe` decides the same after it observed

### PLAN-S21 A marked thing without a record

Proves: PLAN-26, PLAN-65, SAFETY-10.

- Given a restored context with no record for Machine `east-03`, and a
  machine at the provider that carries this context's owner mark for it
- When the operator runs `bootwright apply --dry-run`
- Then the plan shows a `trust` effect to take `east-03` back, with an
  acceptance id
- And when the operator runs `bootwright apply --yes`, Bootwright neither
  changes nor removes `east-03`, and its record stays `none`

### PLAN-S22 A live change that the implementation cannot make

Proves: PLAN-65, PLAN-70.

- Given `DemoVolume/data` is `done`, and its implementation cannot change the
  `live` field `size`
- When a commit changes `size`, and the operator runs `bootwright apply`
- Then `data` is blocked with `apply.update-unsupported`, which names the
  missing support and no `destroy` command
- And the record of `data` stays `done`, and the volume and its content are
  untouched

### PLAN-S23 Independent work with a limit

Proves: PLAN-23, PLAN-25.

- Given two independent tasks, one slow, and a consumer of the faster task
- When the operator runs `apply --parallelism 2`
- Then the consumer can start while the slow task is running
- And destroy waits for the consumer before it removes its provider
- And a retry with `--parallelism 1` uses the same reviewed plan

### PLAN-S24 A changed field is named

Proves: PLAN-71, PLAN-72, PLAN-80.

- Given `NTPServer/time-01` is `done` at one commit of `blueprint`
- When a later commit adds an upstream source, and the operator runs
  `bootwright diff --output-dir review`
- Then the plan names `NTPServer/time-01` with the path of the changed field
- And `review/applied/NTPServer/time-01.yaml` and
  `review/desired/NTPServer/time-01.yaml` hold the two documents
- When the earlier commit can no longer be read
- Then the plan says `previous input unavailable` for `NTPServer/time-01` and
  still shows its decision

### PLAN-S25 The graph comes from definitions

Proves: PLAN-22, PLAN-74, PLAN-75.

- Given `StoragePool/data` with an `x-ref` field that names `store`, a provider
  `cloud` that needs a capability on `west`, and a step that reads an output
  of `store`
- When Bootwright plans a first apply
- Then `data` needs `store`, and the Machines on `cloud` need the run that
  delivers the capability on `west`
- And the step that reads the output is decided `prepare`, and is decided
  again when `store` is `done`
- And no code of the core names `demo-store` or `demo-cloud`

### PLAN-S29 An object that only describes something

Proves: PLAN-79, SERVICES-2.

- Given an external `DNSServer` whose login is the Secret `dns-login`, and a
  Machine that uses that server
- When the operator runs `bootwright apply --dry-run`
- Then the plan has a step for the Machine and one for the Secret, and none
  for the `DNSServer`
- And the step of the Machine waits for that of `dns-login`

### PLAN-S31 One image for many machines

Proves: PLAN-83.

- Given a `MachineOS` `node` with an `image`, a proxy and two time servers,
  and three Machines that are installed with it
- When the operator runs `bootwright apply --dry-run`
- Then the plan has one step `MachineOS/node/image`, which needs only what
  `spec.image` names
- And each Machine needs that step, the proxy and both time servers

### PLAN-S32 A new release for the next machine

Proves: PLAN-8, PLAN-83, OS-5.

- Given `node-01` was installed with the `MachineOS` `node`, whose `version`
  and `spec.image` then name a newer release, and `node-02` is new
- When the operator runs `bootwright apply`
- Then the step `MachineOS/node/image` gets and verifies the new image, and
  `node-02` is installed from it
- And `node-01` is not touched, and gets the note `apply.initial-field-changed`
- And an install that was cut before `spec.security` of `node` changed is
  decided as one with a changed request (APPLY-7)

### PLAN-S26 A step whose path does not exist

Proves: PLAN-63.

- Given a Machine with disks to erase, whose installer does not list the
  feature `inventoryMedium`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `interfaces.unsupported` before the first
  effect and names the Machine, the extension of its `MachineOS` and the
  feature

### PLAN-S27 An output of a machine that was replaced

Proves: PLAN-77.

- Given a cluster step that waits for the address of `store-01`, and
  `store-01` was destroyed and created again since that address was recorded
- When the operator runs `bootwright apply`
- Then the cluster step gets only the outputs of the new machine
- And when the record of one output is lost, Bootwright reads it again with
  `observe` and creates no second machine for it

### PLAN-S30 A damaged thing with a changed declaration

Proves: PLAN-26, PLAN-27, PLAN-30.

- Given a managed `DNSServer` that is `done`, whose unit someone deleted, and a
  commit that changes one `live` field
- When the operator runs `bootwright apply`
- Then the step is decided `update`, and its one act restores the unit and
  applies the change
- Given instead a commit that changes an `immutable` field
- Then the object is blocked with `apply.immutable-field-changed`
- Given instead that the last attempt failed in the middle
- Then the object is blocked with `apply.pending-object`, and the message names
  the recorded request

### PLAN-S28 A field that no step reads

Proves: PLAN-74, HARNESS-10.

- Given a kind whose `plan` gives the steps `network` and `disks`, and neither
  names the `live` field `spec.colour` in `reads`
- When a commit changes that field and the operator runs `bootwright apply`
- Then Bootwright blocks the object with `apply.update-unsupported`, names the
  field, and changes nothing
- And a change of a field that only `disks` names leaves `network` unchanged
