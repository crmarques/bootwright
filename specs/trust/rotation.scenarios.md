# Rotation: scenarios

Rules: [rotation](rotation.md).

### SECRETS-S3 Rotating the grants of the Git server

Proves: SECRETS-39, SECRETS-40, SECRETS-50, SECRETS-41, SECRETS-42,
SECRETS-43, SECRETS-44, SECRETS-88.

- Given an active reader on the managed Git server `git` and independent
  engine grants
- When the operator stores a new version of the management token and approves
  the replacement controller grants
- Then the server issues distinct new reader and writer grants
- And an interrupted operation checks the saved ids before it continues
- And the former grants stay available until all consumers and backups are
  verified

### SECRETS-S6 Renewing the authority

Proves: SECRETS-18, SECRETS-50.

- Given `internal-ca`, `git-tls` that it signs, and `internal-ca-bundle` that
  names it, all with values
- When the operator runs
  `bootwright secret generate --name internal-ca --renew`
- Then the command asks once and gives new versions to `internal-ca`,
  `git-tls` and `internal-ca-bundle`
- And the next `apply` treats the inputs of the `git-service` and `engine`
  bindings as changed, each by its field's change class

### SECRETS-S8 Recover access with the server intact

Proves: SECRETS-32, SECRETS-43, SECRETS-59, SECRETS-60, SECRETS-93.

- Given both controller grants expired and one engine is unreachable
- When the operator authorizes repair on the proved Git server
- Then only access is repaired, a new plan needs current heads and the
  offline consumer stays pending
- And a different server at the recorded URL blocks the repair

### SECRETS-S9 Trust crosses a hand-off

Proves: SECRETS-18, SECRETS-41, SECRETS-42, SECRETS-58, SECRETS-88,
SECRETS-92.

- Given one CA name and a client that Git manages, with a trust bundle that is
  placed separately
- When the operator renews the CA and a rollout stalls
- Then the old certificate stays usable until both authorities are trusted
- And the old trust ends only after each connection and an independent backup
  are verified

### SECRETS-S12 Rotating the management token

Proves: SECRETS-65, SECRETS-66, SECRETS-67, SECRETS-64, SECRETS-91.

- Given the managed `GitServer` `git` names `git-owner-token` as its
  `managementTokenRef`, and the operator stored a new version with
  `secret set`
- When the operator runs `bootwright secret rotate --name git-root-password`
- Then Bootwright refuses with `cli.usage`
- When the operator runs `bootwright secret rotate --name git-owner-token`
  and types the acceptance id
- Then Bootwright issues new reader and writer grants, changes nothing else
  and ends with `apply.pending-object`
- When the operator runs it again after every consumer verified
- Then the plan asks for the confirmation `credential-released`, and without it
  the prior grants stay and the command ends with `apply.pending-object`

### SECRETS-S15 Removing a host after its controller password changed

Proves: SECRETS-71, SECRETS-84, SECRETS-85.

- Given an undeclared Machine `east-01` whose record pinned version `v1` of
  `controller-login`, the access login of its BareMetalHost `east-host-01`
- And the operator stored the changed password of the hardware controller as
  `v2`
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name east-01 --dry-run`
- Then the plan shows a `trust` effect that rebinds `Secret/controller-login`
  from `v1` to `v2` for the step `Machine/east-01`, and an acceptance id
- And with that id the removal records the rebind in its operation and
  reaches the hardware controller with `v2`
- Given instead that the record pinned `v1` of a `token` and the keyring
  holds `v2`
- Then the same removal refuses with `secrets.rebind-refused` before any
  effect

### SECRETS-S19 A CA rollout that nobody confirmed

Proves: SECRETS-58, SECRETS-63.

- Given every client in the plan proved the combined trust after the renewal
  of a CA, and a client outside the platform uses the same endpoint
- When the operator runs `bootwright apply`
- Then the plan asks for `trust-rolled-out`, and without it the serving
  certificates stay pinned and the pass ends with `apply.pending-object`
- When the operator accepts the plan with that confirmation
- Then the serving certificates change, and the old trust stays
- And the old trust ends only in a later pass, with `credential-released` and a
  verified backup that holds the new version

### SECRETS-S20 A login that changes in place

Proves: SECRETS-89.

- Given `store` names the Secret `store-admin` in a field with
  `x-in-place: object`, and no other object names it
- When the operator renews `store-admin` and runs `bootwright apply`
- Then the login changes on the running `store`, and no confirmation is asked
  for
- And when a second object names the same Secret, the same `apply` blocks with
  `secrets.value-unfit` until both versions are proved or confirmed to work
  (SECRETS-62)

### SECRETS-S21 Rotating a Secret that a step fills

Proves: SECRETS-65, SECRETS-97, SECRETS-98, SECRETS-99, SECRETS-102.

- Given an object that fills the Secret `app-key`, and two readers of it
- When the operator runs `bootwright apply` for the first time
- Then no reader starts before the step of the object stored a value
- When the operator runs `bootwright secret rotate --name app-key` and one
  reader cannot be reached
- Then the product has two values, the other reader uses the new one, and the
  command ends with `apply.pending-object`
- When the operator runs `bootwright destroy --undeclared` for the object, or
  the same `secret rotate` again
- Then the former value stays, and no third value is made
- When both readers proved the new value and a verified independent copy holds
  it, but the operator leaves out the confirmation `credential-released`
- Then the former value still stays
- When the operator stores another working value with `bootwright secret set`,
  and runs `bootwright secret rotate --name app-key`
- Then no further value is made, and each former value has its own confirmation
- When the operator removes the object itself, with its own consent
- Then all its values end with it, and `app-key` keeps its versions

### SECRETS-S22 A Secret that cannot be filled

Proves: SECRETS-97, SECRETS-100.

- Given an object fills `app-key`, and `app-key` has a `generate` block
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `secrets.invalid`
- And it refuses in the same way when two objects would fill `app-key`
- When `app-key` is corrected, and the operator runs `bootwright apply`
- Then the record holds the `public` part of the value, and no record, log or
  plan holds another part

### SECRETS-S23 A new key for installed Machines

Proves: SECRETS-103, SECRETS-106, SECRETS-108.

- Given `store-01` and `store-02`, installed by Bootwright, which both name the
  Secret `store-key`
- When the operator runs `bootwright secret generate --name store-key --renew`,
  makes a backup and records its receipt, and `store-02` does not answer the
  next `bootwright apply`, whose plan the operator accepts with
  `credential-released` for both Machines
- Then `store-01` accepts only the new key, `store-02` is `unknown`, and a session
  to `store-02` still uses the old version once it answers
- When `store-02` answers, and the operator runs `bootwright apply` again and
  confirms `credential-released` for it
- Then `store-02` accepts only the new key, and no installer started
- Given instead no backup that holds the new version
- Then both keys stay on `store-01`, the services on it go on, and the command
  ends with `apply.pending-object`
- When the operator then renews the key once more, makes a backup, records its
  receipt, runs `bootwright apply` and confirms `credential-released`
- Then `store-01` accepts only the third key

### SECRETS-S24 A key move that goes wrong

Proves: SECRETS-45, SECRETS-104, SECRETS-105, SECRETS-107, SECRETS-109.

- Given `store-01`, installed by Bootwright with the key of the Secret `shared`
- When the operator stores the same key in `store-01-key`, lets the Machine name
  it, and runs `bootwright apply`
- Then Bootwright records the new Secret, and `store-01` keeps its one key
- When the operator runs `bootwright secret set` with the public part of another
  pair
- Then Bootwright refuses it with `secrets.value-invalid`
- Given instead a cut right after the new key was added, a verified independent
  copy that holds the new version, and `credential-released` confirmed
- Then the next `bootwright apply` logs in with the old key, proves the new one,
  and removes the old one last
- Given instead a controller that is restored from a backup, whose record names
  the old key but whose keyring holds the new one
- Then Bootwright logs in with the new key and records it
- When the operator removes `store-01` while two of its keys are recorded
- Then neither key is left on it
