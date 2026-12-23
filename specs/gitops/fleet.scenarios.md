# Fleet management: scenarios

Rules: [fleet](fleet.md).

The Fleet `main` has the active hub `hub` and the passive hub `hub-b`. Its
members are `east` and `west`, by the label `role: workload`.

### FLEET-S1 A valid Fleet is accepted

Proves: FLEET-1, FLEET-2.

- Given the bindings that deliver `fleetHub` and `gitOpsEngine` select both
  hubs
- When the operator runs `bootwright validate`
- Then the Fleet raises no diagnostic

### FLEET-S2 A hub without an engine

Proves: FLEET-2.

- Given the binding that delivers `gitOpsEngine` selects only `hub`
- When the operator runs `bootwright validate`
- Then Bootwright refuses the input with `bindings.not-delivered` and names
  `hub-b`

### FLEET-S3 A hub listed twice

Proves: FLEET-1.

- Given `hub` is the active hub and is also in `passiveClusterRefs`
- When the operator runs `bootwright apply`
- Then Bootwright refuses the command with `fleet.hub-listed-twice`
- And it changes nothing

### FLEET-S4 A new active hub, nothing bound to the Fleet

Proves: FLEET-4, FLEET-5, FLEET-6.

- Given a person has failed over to `hub-b` the vendor's way
- And the operator declares `hub-b` as the active hub
- When the operator runs `bootwright apply`
- Then no step acts on any cluster because of that change
- And no member cluster moves from one hub to another

### FLEET-S5 A fleet target follows the active hub

Proves: FLEET-7, FLEET-8, FLEET-10, FLEET-11, FLEET-12, FLEET-13.

- Given a binding that targets the Fleet `main`, with a package whose target
  kind is `Fleet`
- And its engine file is in the engine folder of `hub`
- And the fencing file for `fleet-main` is admitted, and Bootwright observes the
  recorded identity of `hub-b`, member access, storage and Git
- When the operator declares `hub-b` as the active hub and runs
  `bootwright apply` with the acceptance id
- Then Bootwright writes the engine file in the engine folder of `hub-b`
- And in the same commit it deletes the file in the engine folder of `hub`
- And, when `hub` answers, it deletes the child of that file on `hub`
- And the step folder under `<add-on>/fleets/main/` stays where it is

### FLEET-S6 No import of a member

Proves: FLEET-14, FLEET-15.

- Given no hub manages the member `east`
- When the operator runs `bootwright apply`
- Then Bootwright does nothing to join `east` to a hub
- And it writes no label of `east` to `hub`

### FLEET-S7 An old hub that does not answer

Proves: FLEET-11, FLEET-12, FLEET-21, FLEET-22.

- Given the operator names a new active hub while the old one does not answer
- When no fencing file says that the old hub is cut off
- Then the move is blocked with `safety.fencing-required`, and no new child or
  Git commit is created
- When the file is there, but the hub's entry of a member
  holds another cluster ID
- Then the move stays blocked with `safety.unknown-state`

### FLEET-S8 Overlapping selectors

Proves: FLEET-19.

- Given two Fleets with different active hubs
- When a member gains a label that matches both
- Then validation names both Fleets and the member before any route changes

### FLEET-S9 Qualify site recovery independently

Proves: FLEET-11, FLEET-16, FLEET-17, FLEET-18, FLEET-23.

- Given a live rehearsal of site loss and return with the vendor controllers,
  for each supported topology
- When the workload starts on the surviving site
- Then the policies from Git, one active writer, the integrity of workload
  data, the restored hub state, member access and the surviving Git endpoint
  are each verified
- And the recovery claim is withheld when Git is not available, even when the
  workload runs

### FLEET-S11 An add-on for the active hub only

Proves: FLEET-24.

- Given an add-on that states `target.hubRole: active`
- When a binding of it targets `hub-b`, the passive hub of `main`
- Then Bootwright blocks the binding with `bindings.invalid` and names `main`

### FLEET-S10 A changed member list

Proves: FLEET-9.

- Given a Helm step of a Fleet package that asks for the `members` fact, and
  a layer that pins `east` and `west`
- When the operator replaces a member in `blueprint` without a change of the
  layer
- Then Bootwright refuses the obsolete list before it applies the step
- And the step folder holds no hub name
