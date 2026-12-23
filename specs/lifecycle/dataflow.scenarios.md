# Dataflow: scenarios

Rules: [dataflow](dataflow.md). All of them run against the extension `fake`.
PLAN-S25, PLAN-S27, INTERFACES-S2 and APPLY-S14 prove the rules that moved
here.

### DATAFLOW-S1 A source that does not fit

Proves: DATAFLOW-1, BINDINGS-12.

- Given a binding whose `inputs.from.endpoint` names an output that the
  add-on of the other binding does not deliver
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `bindings.invalid` and names the binding, the
  input and the output
- And the same holds for an output of another type, and for one that is a
  Secret where the input takes a value

### DATAFLOW-S2 A value that breaks its constraint during the run

Proves: DATAFLOW-2, CORE-18.

- Given a step that reads a port, and the step before it gave `70000` for it
- When Bootwright is about to start the call
- Then no call starts, and the step is `failed` with `apply.step-failed`
- And the message names the input, the step that gave it and the largest
  allowed port
- And for a wrong value of a Secret type, the message holds no part of it

### DATAFLOW-S3 A source changes later

Proves: DATAFLOW-3, PLAN-78.

- Given a managed `DNSServer` that is `done`, and a commit that declares the
  new Machine `store-04`
- When the operator runs `bootwright apply`
- Then the DNS server is decided `update`, because `consumers` changed
- And a cluster whose `immutable` field names a service with a new address is
  blocked with `apply.immutable-field-changed`

### DATAFLOW-S4 The record of an output is lost

Proves: DATAFLOW-4, PLAN-77.

- Given a cluster that is `done`, whose administrator login is no longer in
  the keyring, and a step that needs that login
- When the operator runs `bootwright apply`
- Then Bootwright reads the login again with `observe` and saves it
- And when `observe` cannot give it, that step is blocked with
  `safety.unknown-state`, and the cluster is not installed again

### DATAFLOW-S6 A password is lost with the controller

Proves: DATAFLOW-6, PROTOCOL-15, PROTOCOL-16.

- Given an `act` that names the new administrator password in `outputs` of
  `prepared`, and then sets it in the product
- When the controller loses power after the password is set, and the operator
  runs the same command again
- Then the keyring holds the password, and the next call gets it by its name
- Given instead that the act made the password only in the product, and the
  keyring lacks it
- Then the `present` thing counts as `partial`, and the next act makes a new
  password

### DATAFLOW-S7 A medium that nobody needs any more

Proves: DATAFLOW-5, ARCHITECTURE-6, ARCHITECTURE-14.

- Given a `prepare` that gave a boot medium, and an install that failed before
  any machine started
- When the attempt ends
- Then the medium and every private file of the attempt are gone from the
  controller and from the artifact server
- Given instead a cluster whose first member already started from the medium,
  and a controller that lost power
- Then the medium stays, and the next command offers the same one again

### DATAFLOW-S8 One call of a flow is refused

Proves: PLAN-73, PLAN-81, CLUSTERS-12.

- Given an install of `west` whose first three members already started from
  their media, and the controller of the fourth refuses its login
- When `boot` of the fourth member ends with `refused` and without a `prepared`
  record
- Then Bootwright observes `west` and records its step `unknown`, and the media
  stay
- When the login is repaired and the operator runs `bootwright apply` again
- Then only the fourth member starts, from the same medium
- Given instead a refusal of the only operation of a step
- Then that step is `failed` without an observation, and the next `apply` asks
  for no confirmation

### DATAFLOW-S9 A finished cluster lost a value

Proves: DATAFLOW-6, APPLY-30, APPLY-31.

- Given a `done` install of `west`, and a keyring that lacks a value that the
  install `produces`
- When the operator runs `bootwright apply`
- Then only `act` of the cluster runs again. It gives the value, or refuses with
  `safety.unknown-state`
- And no member starts from a medium

### DATAFLOW-S5 The reply of a call is lost

Proves: DATAFLOW-4, INTERFACES-4, PLAN-73, APPLY-28.

- Given a call that created a volume, and whose final record never arrived
- When the operator runs the same command again
- Then Bootwright proves that the call stopped, and observes the volume before
  any step that reads its outputs starts
- And the observation gives the outputs, and no second volume is created
