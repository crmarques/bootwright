# Apply: scenarios

Rules: [apply](apply.md).

### APPLY-S1 The first apply of the example platform

Proves: APPLY-3, APPLY-23.

- Given a new context with the example `blueprint` and no record
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright validates and plans everything before the first effect
- And it builds `store` and its Machines, and at the same time `east` and
  `west`
- And it applies the bootstrap set on `west` and `hub`
- And once `git-service` is done, it publishes the repositories
- And the steps that the engine applies follow, then the hand-off of each
  cluster and repository
- And the command reports every object as done and ends with exit code 0

### APPLY-S2 A failure in one branch

Proves: APPLY-8, APPLY-9.

- Given an `apply` where the add-on run `storage` on `hub` fails its `ready`
  check
- Then Bootwright reports `apply.step-failed` for that add-on run
- And `git-service` on `hub` is blocked with `apply.dependency-not-done`
- And completed prerequisites stay done, and independent authorized work on
  `west` can continue
- And the command ends with exit code 1
- When the operator fixes the cause and runs `bootwright apply` again
- Then the failed step is observed and started again with the newest input, and
  every completed step is skipped

### APPLY-S3 The Git server does not answer

Proves: APPLY-19, APPLY-20, APPLY-21.

- Given a published `blueprint`, an unreachable Git server and a local
  proposal for an upgrade of `store`
- When the operator runs a fresh `bootwright apply`
- Then no upgrade starts, the plan reports `apply.waiting-for-git` and the
  command ends with exit code 4
- And a separate authorized operation may finish its pinned independent work,
  but its Git publication waits

### APPLY-S4 An interrupt during an install

Proves: APPLY-13, APPLY-14, APPLY-15.

- Given an `apply` that is installing `hub`
- When the operator interrupts the command
- Then Bootwright starts no other step and tells the running steps to stop
- And it records the install of `hub` as `unknown`, and the command ends with
  exit code 130
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install first
- And if the cluster answers that its install completed, the step is recorded
  `done` and the steps that need it are planned

### APPLY-S5 An install passes its time limit

Proves: APPLY-11, APPLY-12.

- Given an `apply` whose install of `west` passes its time limit
- And the state of the installer does not prove that the install stopped
- Then Bootwright stops its own process for that step
- And it records the install as `unknown` with `safety.unknown-state`, which
  names the time limit
- And no step that needs `west` starts, while `east` and `store` go on
- When the operator runs `bootwright apply` again
- Then Bootwright observes the install of `west` before it decides it

### APPLY-S6 A lost hub

Proves: APPLY-22.

- Given the observations of `hub` and of its Machines answer `absent`, and
  their records say `done`
- And the old Git service is fenced and a verified point is available
- When the operator runs `bootwright recovery activate --point <point-id>`
- Then Bootwright plans to build the Machines, `hub`, its engine, and
  `storage`, `ingress` and `git-service` on it again
- And after it verified the replacement, it restores the selected
  repositories, verifies surviving engines and checks each transfer before
  branch tracking

### APPLY-S7 A binding is removed

Proves: APPLY-1, APPLY-2.

- Given an add-on run on `hub` that the engine applies is done
- When a commit removes its binding from `blueprint`, and the operator runs
  `bootwright apply`
- Then the plan lists the add-on run with `apply.undeclared-owned` and the
  retain, detach and remove options
- And Bootwright removes nothing, and the engine goes on applying the folder
- And when a commit also removes the `NTPServer` `time-01` that `apply`
  created, the same plan and `bootwright diff` list `apply.undeclared-owned`
  for it, with
  `bootwright destroy --undeclared --kind NTPServer --name time-01 --dry-run`
  as the next command, and the exit code stays 0

### APPLY-S8 A later commit changes an interrupted operation

Proves: APPLY-4, APPLY-6, APPLY-7, APPLY-32, APPLY-33, PLAN-5, CORE-19.

- Given an interrupted `op-41` that left the `k8s` step `ingress` and the
  creation of the DemoVolume `data` unfinished, both partly made
- And a new commit that changes a value of `ingress` and nothing else
- When the operator runs `bootwright apply --dry-run`
- Then the plan names `op-41` and the new commit, shows the changed value for
  `ingress` and "as before" for `data`, and shows a new acceptance id
- When the operator accepts it
- Then both steps go on, `ingress` with the new value, as one operation
  that names `op-41` in `continuedFrom`
- And an effect that `op-41` left `unknown` is observed and never repeated

### APPLY-S16 Finish exactly the accepted plan

Proves: APPLY-5, PLAN-5, CLI-42.

- Given an interrupted `op-44`, and a newer commit that nobody wants to
  install in this time window
- When the operator runs `bootwright operation resume --id op-44`
- Then the steps that are not `done`, also those that never started, go on with
  the commits that `op-44` pinned
- Given instead that an `apply` ran before as `op-45`, which finished one of
  these steps and blocked another, `ingress`, with `apply.pending-object`
- Then the plan leaves the finished step out and names `op-45`, and `ingress`
  goes on as `op-44` began it
- Given instead that an `apply` of the whole context took over all of them
- Then the command is refused with `apply.not-resumable`, which names that
  operation and `bootwright apply`

### APPLY-S9 One service, then an edit

Proves: APPLY-3, APPLY-23, APPLY-24, APPLY-25.

- Given a local blueprint with only one managed time service on the
  controller
- When an approved apply succeeds and the operator repeats it
- Then the second run verifies the same service without a write or a
  publication
- And a changed upstream source updates only the service

### APPLY-S10 Two applies in one context

Proves: APPLY-34, SAFETY-33.

- Given an `apply --kind KubernetesCluster --name east` that is installing
  `east`
- When the operator runs `bootwright apply --kind StorageCluster --name store`
  in the same context, and the resolved scopes share no step and no object
- Then the second apply starts as its own operation with its own id and runs
  while the first goes on
- And each publishes its records without waiting for the other
- When the operator then runs `bootwright apply --kind Machine --name
  east-01`, whose scope overlaps the running install
- Then Bootwright reports `safety.object-busy` and names the first operation

### APPLY-S11 A rebuild whose retained run fails compatibility

Proves: APPLY-16, APPLY-17.

- Given a cluster on provider `cloud` whose steps are all `done`, its
  Machines observe as `absent`, and the observation of its engine answers
  `unknown`
- And the retained package bytes of `ingress` on it fail
  [compatibility level 3](../gitops/compatibility.md)
- When the operator runs `bootwright apply`
- Then the plan holds a rebuild of the Machines from current intent and no
  creation of the engine
- And the compatibility failure is reported before the first effect, and no
  Machine is created

### APPLY-S12 A login changed during an interrupted install

Proves: APPLY-4, APPLY-26.

- Given an interrupted `op-51` that pinned version `v1` of the
  `usernamePassword` Secret `bmc-r1` of BareMetalHost `r1-host`, with
  `Machine/r1-01` recorded `unknown`
- And the operator changed the password at the hardware controller and stored
  it with `bootwright secret set --name bmc-r1`, which made `v2` current and
  left `op-51` pinned to `v1`
- When the operator runs `bootwright operation resume --id op-51 --dry-run`
- Then the plan shows a `trust` effect that rebinds `Secret/bmc-r1` from `v1`
  to `v2` for the step `Machine/r1-01`, continuing `op-51`, and an acceptance
  id
- And the same command with `--yes` refuses without any effect
- When the operator runs it with `--accept <id>`
- Then the operation record holds the rebind before the first effect, and
  every step reads `v2`
- And a registration token that is not an access login and that changed in the
  same way keeps its pinned version and shows no rebind
- And a plain `bootwright apply` needs no rebind: it takes `v2` like any other
  new input

### APPLY-S13 A preflight while steps are unfinished

Proves: APPLY-27.

- Given an `apply` with operation id `op-7c1e` whose command died during the
  install of `east`
- When the operator runs `bootwright preflight --observe --context lab`
- Then Bootwright checks the plan that the next `apply` would run
- And it lists the install of `east` as unfinished since `op-7c1e`, with what
  it observes now, and changes nothing

### APPLY-S14 A flow is interrupted between two operations

Proves: APPLY-28, PLAN-76, PLAN-1.

- Given an install of `east` that recorded the result of `prepare`, and was
  interrupted before the media were published
- And the private media of that attempt were removed
- And a newer version of the extension is in the catalog
- When the operator runs `bootwright apply` again
- Then Bootwright observes `east` and proves that the attempt stopped
- And it makes the media again with the same inputs, and goes on with the
  first operation that did not complete
- And the step is `done` only after the observation of the whole install

### APPLY-S15 A partly made thing cannot take the change

Proves: APPLY-7.

- Given an install of `store-01` that stopped after its first write, and a
  commit that changes a field with the class `immutable`
- When the operator runs `bootwright apply`
- Then `store-01` is blocked with `apply.pending-object`, which names the field
- And the message offers `bootwright operation resume --id`, which finishes the
  install as it began, and `bootwright destroy`, which removes it
- And independent steps go on

### APPLY-S17 Two commands share an old operation

Proves: APPLY-4, APPLY-5, APPLY-7.

- Given `op-60`, which left the steps of `store-01` and `store-02` unfinished,
  and an `apply` for `store-01` alone that continued the first one
- When the operator runs `bootwright operation resume --id op-60`
- Then it continues `store-02` with the pins of `op-60` and names the
  operation that took `store-01` over
- When the operator runs it again after that
- Then it refuses with `apply.not-resumable` and names `bootwright apply`
