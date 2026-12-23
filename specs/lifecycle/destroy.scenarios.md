# Destroy and forget: scenarios

Rules: [destroy](destroy.md). Scenarios of add-on runs are in
[retirement](retirement.scenarios.md).

### DESTROY-S1 Retire the whole environment

Proves: DESTROY-3, DESTROY-15, DESTROY-33, DESTROY-34, DESTROY-39,
DESTROY-60.

- Given the example environment, built and handed off
- When the operator runs `bootwright destroy --all --dry-run`, and then
  `bootwright destroy --all --accept <id>` with the id it printed
- Then Bootwright syncs back every repository from `git`
- And it removes `hub` and its virtual Machines, `east`, `west`, the volumes
  of `store`, `store` and its Machines, in reverse build order
- And every add-on run retires with the cluster it runs on. No `undo` runs:
  the logins that `storage` made in `store` go with `store`
- And nothing changes in Git
- And the context, the copies, the keyring, the catalog and `blueprint`
  remain, and `apply` can build the environment again

### DESTROY-S2 A shared cluster is refused

Proves: DESTROY-1, DESTROY-8.

- Given the example environment
- When the operator runs `bootwright destroy --kind StorageCluster --name store`
- Then Bootwright refuses with `destroy.in-use` before any change
- And the message names each run of `storage` that binds `store`, and the
  selection that would include them

### DESTROY-S4 A worker leaves a hub

Proves: DESTROY-9, DESTROY-14.

- Given `hub-03` and its member entry in `hub` are removed from `blueprint` in
  one commit
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name hub-03` with the acceptance id
- Then the first step drains the member and removes it from `hub`
- And then Bootwright deletes the virtual machine and its disks on `west`
- And `hub` keeps running with its other members

### DESTROY-S5 A member that is not safe to remove

Proves: DESTROY-10.

- Given stopping `store-03` would leave data without enough copies
- When the operator runs `bootwright destroy --kind Machine --name store-03`
- Then the vendor's safety check fails
- And Bootwright refuses with `destroy.leave-unsafe` before any change, and
  names the check

### DESTROY-S7 A storage member that burned

Proves: DESTROY-12, DESTROY-13, DESTROY-41, DESTROY-42, DESTROY-43, DESTROY-46.

- Given the hardware controller and the system of `store-03` are gone, the
  vendor's tool shows the member down, and the Machine and its member entry are
  removed from `blueprint`
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name store-03`
- Then the plan asks for the confirmation `member-isolated`, and once it is
  accepted the leave step removes the member from `store` as offline, and the
  removal steps of the Machine stay `unknown`
- When the operator runs `bootwright forget --kind Machine --name store-03`
  at a terminal and types the acceptance id
- Then the plan shows one `data-loss` line for the member that held data and
  one for each of its two disks with a declared erase
- And Bootwright drops the records and lists what may still exist: the disks,
  not erased, and the registration of the system
- When a later commit declares a new `store-03` on another host
- Then the plan asks once for `forgotten-stopped` with that retirement, and the
  install runs after it

### DESTROY-S10 A cluster that somebody still uses

Proves: DESTROY-48, DESTROY-49.

- Given a plan to remove `west`, and a declared object that still uses it
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  west`
- Then the consumer blocks the removal, and no confirmation replaces that
- When no declared consumer is left and the operator accepts the plan with
  `consumers-released`
- Then the retirement gets one id, which a repeated command keeps, and it
  erases no disk of the Machines of `west`

### DESTROY-S12 An apply that never completed

Proves: DESTROY-55, DESTROY-69.

- Given `apply` `op-41` whose start of the program of `time-01` failed, so the
  step is `unknown`
- When the operator runs `bootwright destroy --kind NTPServer --name time-01`
- Then the plan names `op-41`, goes on with the step as a removal, and asks for
  the confirmation `attempt-stopped`
- And `bootwright forget --kind NTPServer --name time-01 --dry-run` needs no
  such confirmation
- When the operator accepts the plan
- Then Bootwright observes the service absent and retires its records
- And `bootwright operation resume --id op-41` is refused with
  `apply.not-resumable`, and `bootwright context delete` succeeds

### DESTROY-S13 Removing a cluster that never finished

Proves: DESTROY-56.

- Given `store`, whose install stopped after its first member, and the
  admitted stop of that attempt
- When the operator runs `bootwright destroy --kind StorageCluster --name store`
  with the acceptance id
- Then Bootwright proves the recorded cluster identity on each recorded
  member and removes what the attempt made
- And it does not refuse because the cluster is incomplete or reports no
  health

### DESTROY-S14 An apply that failed in two kinds

Proves: DESTROY-55, DESTROY-57.

- Given `apply` `op-52` in context `lab` whose system installs of the Machines
  `east-01` and `east-02` failed, and whose install of the cluster `east` that
  they form failed too
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  east --dry-run`
- Then the plan removes the cluster, leaves both Machines unfinished and names
  them with a note
- When the operator runs `bootwright destroy --context lab --name
  Machine/east-01,Machine/east-02,KubernetesCluster/east --dry-run`
- Then the plan removes the cluster and both Machines, with the steps that
  `--kind Machine` and `--kind KubernetesCluster` would plan for the same names
- And `bootwright destroy --kind Machine --name KubernetesCluster/east` and
  `bootwright destroy --name east` are refused with `cli.usage`

### DESTROY-S15 A removal that would wait for a planned input

Proves: DESTROY-59.

- Given `apply` `op-61` in context `lab` whose install of `east` failed before
  its first boot, and the RAM-only disk inventory of the Machines of `east`
  expired
- When the operator runs `bootwright destroy --context lab --name
  KubernetesCluster/east --dry-run`
- Then the preview plans the removal of `east` from its record and its
  recorded commit, and boots no inventory
- When a removal step of another kind still asks for an input that a planned
  step produces
- Then Bootwright refuses with `destroy.input-unavailable`, names the input
  and the step, and names `bootwright forget --context lab --name <Kind>/<name>
  --dry-run`, never `cli.defect`

### DESTROY-S17 Child objects go with their cluster

Proves: DESTROY-61.

- Given `store` with two `DemoVolume` objects, one of which also references a
  second storage cluster `store-b`
- When the operator selects `store` and both volumes for removal
- Then the volume that references only `store` gets no removal of its own, is
  named in the consent of `store` and retires with the proved absence of
  `store`
- And the volume that also references `store-b` is removed before `store`
- And `destroy` of `store` alone refuses with `destroy.in-use` and names that
  volume

### DESTROY-S18 A part that the declaration no longer names

Proves: DESTROY-5, DESTROY-16, PLAN-78.

- Given `store` was applied with the pools `fast` and `slow`, which are parts
  of it, and a commit removed `slow`
- When the operator runs `bootwright destroy --undeclared --kind StorageCluster
  --name store --dry-run`, before or after a `bootwright apply`
- Then `slow` is still there with its data, and `observe` of the declared
  object marks it `undeclared`
- And the plan shows `slow` with its native name and identity as a
  `data-loss` effect, and no other part of `store`
- And with the acceptance id, `undo` gets only the name `slow`, and the part
  is gone when a new observation no longer lists it

### DESTROY-S19 A dead cluster is removed

Proves: DESTROY-7, DESTROY-18, DESTROY-48, DESTROY-56.

- Given `east`, whose API has not answered for a day, and whose three machines
  answer through their hardware controllers
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  east --dry-run`
- Then the plan is not refused. It lists what nobody could read in `east`, and
  asks for `consumers-released`
- When the operator accepts the plan
- Then Bootwright powers off the three machines, observes each one off, and
  only then removes what `east` used outside
- Given instead a declared cluster `lab` that runs on `east`
- Then the removal is refused with `destroy.in-use` and names `lab`

### DESTROY-S21 The cluster to remove is dead and holds the Git server

Proves: APPLY-19, DESTROY-18, DESTROY-35.

- Given `hub`, whose API no longer answers while its machines are on, and
  which runs the server `git` with the published `blueprint`
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  hub --dry-run`
- Then the plan does not wait for `git`: it names the last synced commit of
  `blueprint` and the time of that sync
- And it lists the loss of each repository as `data-loss`, and what nobody
  could read as part of `consumers-released`
- When the operator accepts it
- Then Bootwright first powers every member off and observes each one off, and
  only then removes anything
- Given instead a storage cluster without quorum on running machines
- Then its machines stay on, and `undo` stops the programs of the product on
  each of them first
