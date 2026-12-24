# Rotation

- **Area:** `secrets` (rules `SECRETS-n`, codes in [secrets](secrets.md))
- **Owns:** What happens when a stored value changes: renewal, overlap of old
  and new access, a Secret that a step fills, CA rollout, a login that changed
  at its endpoint, and repair of Git access
- **Related:** [secrets](secrets.md), [git](../gitops/git.md),
  [engine](../gitops/engine.md), [consent](../lifecycle/consent.md),
  [recovery](../lifecycle/recovery.md)

## Model

A new value in the keyring changes nothing outside it. The next fresh `apply`
moves each consumer. Old access works until every consumer has proved the new
one.

### The order of a rotation

| Step | What happens | What blocks or stops it | Rules |
| --- | --- | --- | --- |
| 1. Store | `secret set` or `secret generate --renew` changes only the keyring. | | SECRETS-40 |
| 2. Record | Old and proposed version ids, native credential ids and affected consumers go on record. | | SECRETS-41 |
| 3. Issue | The new grant exists beside the old one. | The provider cannot overlap two versions: `secrets.value-unfit`. | SECRETS-41 |
| 4. Prove | The provider accepts the new credential. | | SECRETS-42 |
| 5. Move | Each consumer changes, and proves the new version through its own connection. | A shared service login whose overlap is neither proved nor confirmed: `secrets.value-unfit`. | SECRETS-42, SECRETS-62 |
| 6. Clear | External holders are checked, consent is given where needed, and an independent copy holds the new version. | No such copy: both stay active, `apply.pending-object`. | SECRETS-88 |
| 7. Revoke | Only the recorded old grants end, and their end is verified. | | SECRETS-44 |

An interruption at any step continues under SECRETS-43. For a Secret that a
[step fills](#a-secret-that-a-step-fills), `secret rotate` is the first step,
and the product makes the new value.

### The order of a CA rollout

1. Pin both authority versions and build combined trust.
2. Give the combined trust to every client, and prove it there.
3. Switch the serving certificates, after the operator confirmed the clients
   that Bootwright cannot see.
4. Verify every new connection and the independent recovery copy.
5. Remove the old trust, after the operator confirmed that nobody else needs
   it.

### What Bootwright cannot see

| Fact | Confirmation | Rule |
| --- | --- | --- |
| The old and the new credential both work at a service that has no check of its own. | `credential-overlap` | SECRETS-62 |
| Clients outside the plan trust the new authority. | `trust-rolled-out` | SECRETS-63 |
| Holders outside the plan no longer use the old access. | `credential-released` | SECRETS-63, SECRETS-64, SECRETS-99, SECRETS-103 |

## Rules

### Renewal

- **SECRETS-40** `secret set` and `secret generate --renew` MUST change
  only the keyring. The next fresh `apply` plans the dependent changes,
  subject to each field's change class.
- **SECRETS-49** `secret generate` without `--renew` MUST generate only
  missing values of declared Secrets with `spec.generate` and no recorded
  version. A lost version is recovered, or renewed explicitly.
- **SECRETS-50** `secret generate --renew` MUST give a new version to each
  selected Secret that has `spec.generate`.
- **SECRETS-18** When an authority gets a new version, Bootwright MUST give
  a new version, in the same command, to each certificate that it signs and
  to each bundle that names it.

### Overlap of old and new access

- **SECRETS-41** Before a migration, Bootwright MUST record the old and the
  proposed version ids, the native credential ids and the affected consumers.
  Old access stays valid through verification. When the provider cannot
  overlap versions, Bootwright MUST block the automatic rotation
  (`secrets.value-unfit`) and name the vendor transition that is needed. A
  replacement trust bundle covers both authorities until all clients and
  serving certificates have moved.
- **SECRETS-42** Bootwright MUST verify the new credential with the provider,
  test each consumer through its own connection, and record the version that
  each consumer proved. A scoped apply cannot end shared access while another
  consumer still depends on it.
- **SECRETS-88** Before it revokes old access, Bootwright MUST check external
  holders, get [consent](../lifecycle/consent.md) where it is needed, and prove
  that an independent recovery copy holds the new version. Without that copy
  it leaves both versions active and ends with `apply.pending-object`. The
  operator then makes the [backup](../lifecycle/recovery.md), records its
  receipt between two invocations, and repeats the original command.
- **SECRETS-43** After an interruption, Bootwright MUST observe native ids,
  version receipts and consumer access before it continues the pinned
  migration. A failure keeps working access. An uncertain registration or
  revocation stays `unknown`: Bootwright MUST NOT repeat it blindly, and
  reports the missing proofs and the original command.
- **SECRETS-62** For a changed shared login, storage key or add-on service
  credential, Bootwright MUST prove through the implementation or the gate of
  the service that the old and the new grant both work, before it switches a
  consumer. A service that gives no such proof needs the confirmation
  `credential-overlap`, with the Secret, both versions, the service and its
  consumers as subject. Without either, the switch is blocked
  (`secrets.value-unfit`). Neither permits a revocation.
- **SECRETS-89** Bootwright MUST NOT ask for the overlap of SECRETS-62 when
  each field that names the Secret has `x-in-place`
  ([definitions](../api/definitions.md)), and one object alone uses the
  Secret, or with the value `kind` only objects of that kind do. The next
  `apply` then changes the running login itself. Any other Secret that
  SECRETS-62 covers needs the overlap. An access login (SECRETS-71) is not one
  of them. A service that accepts only one login falls under SECRETS-41.

### The key of an installed Machine

- **SECRETS-103** When the key pair that `os.install.keyPairRef` names is not the
  accepted version of the record (SECRETS-106), the next `apply` MUST do this in
  order, logged in with the accepted version:

  1. Check the type of the new key (OS-42, OS-72), and add its public part beside
     the old one.
  2. Log in with the new key alone, on a connection of its own, and record it as
     the accepted version. Steps, lent logins and sessions use it from then on.
  3. As soon as SECRETS-88 allows it and the operator confirmed
     `credential-released`, remove exactly the other keys of the record
     (SECRETS-106), and prove that none of them logs in.

  The subject of the confirmation is the Machine, and the Secret and version of
  each key that goes. Each Machine moves alone, also when several name one
  Secret. A key that Bootwright did not put there stays, with a note.
- **SECRETS-104** After an interruption, a restore or a reconstruction,
  Bootwright MUST try the accepted version of the record first. When the Machine
  refuses it, Bootwright tries each other version in the keyring of the Secrets
  that the record and `os.install.keyPairRef` name, the newest first. It records
  what logs in as accepted and goes on from there. When none logs in, the
  Machine is `unknown`, every version stays, and the message asks for the saved
  key with `secret set`.
- **SECRETS-105** Bootwright MUST tell two keys apart by the public key that it
  derives from the private part, never by Secret, version or comment. When the
  new version holds the key of the accepted version, Bootwright records the new
  version as accepted, and adds no key. Other keys of an open move still go
  (SECRETS-106).
- **SECRETS-106** The record of the Machine MUST name the accepted version and
  each other key that Bootwright put there and did not yet prove removed. While
  it names more than one, the move is open: each `apply` goes on with it, also
  without a newer version, and a still newer version becomes the new key. In
  SECRETS-70 each key of the record counts as a key of the Machine.
- **SECRETS-107** In a move, Bootwright MUST NOT remove the key with which it is
  logged in, or the last key that it proved. Only the `undo` of the Machine
  removes that one (OS-55).
- **SECRETS-108** This move MUST be a step of its own, `Machine/<name>/key`,
  planned only while a move is due or open. The core does it itself, as for
  `machine enroll`. The install stays `done`, and the requests of the other steps
  of the Machine do not hold the key (PLAN-8). So APPLY-7, APPLY-31, PLAN-70,
  OS-70, INTERFACES-1 and ARCHITECTURE-23 do not hold for it, and no installer
  starts. Once part 2 is proved, the steps that need the Machine go on, also
  while part 3 waits.
- **SECRETS-109** Before the `undo` of a Machine with an open move, Bootwright
  MUST remove each key of the record but the one with which it is logged in.
  SECRETS-88 does not hold for this.
- **SECRETS-110** A `provided` Machine gets a new key from `machine enroll` or
  from whoever provides it (ACCESS-58). Bootwright MUST NOT remove a key there.
  `machine enroll` names in a note each earlier key of this login that the
  keyring knows and the account still accepts.

### Grants of a managed Git server

- **SECRETS-44** For a managed Git server, Bootwright MUST fetch with the last
  verified credential until its replacement works. It tests an authenticated
  push and fetch, and each engine's access to its repository, with the
  replacement grants. After SECRETS-42 and SECRETS-88 it uses the management
  authority to revoke only the recorded prior grants, and verifies their end.
  An ordinary repository credential cannot administer grants.
- **SECRETS-90** Bootwright MUST keep the native namespace and grant
  identities, and their expiry or renewal dates, in encrypted outputs of the
  [GitServer](../gitops/git.md).
- **SECRETS-60** Bootwright MUST verify that each engine grant can read
  its intended project, and cannot reach another project or write. Each grant
  is limited to one server, project and engine identity, except as ENGINE-57
  states. The controller's own credentials are separate. A grant rotates like a
  management token (SECRETS-41 to SECRETS-44, SECRETS-64 to SECRETS-68).

### Management token of a Git server

The operator stages the new token with `secret set`, and previews with
`secret rotate --name <name> --dry-run`. Each pass is one command:

| Pass | State before | Does | Ends with |
| --- | --- | --- | --- |
| First | A new token version is staged, and no replacement grant is recorded. | Issues the new reader and writer grants (SECRETS-66). | `apply.pending-object` |
| Later | Replacement grants are recorded. | Verifies each consumer with them (SECRETS-67). | `apply.pending-object`, until all are proved |
| Last | Every step is proved, and the operator confirmed the external holders (SECRETS-64). | Revokes the prior grants. | done |

- **SECRETS-65** `secret rotate --name <name>` MUST refuse (`cli.usage`)
  unless `<name>` is the `managementTokenRef` of a managed `GitServer`, or a
  Secret that a step fills (SECRETS-97). It then runs a full `apply` that may
  only advance that rotation. For a management token it MUST end with
  `apply.pending-object`, before any change, when no new version of `<name>`
  is staged or the pending rotation belongs to another credential. A full
  `apply` that finds a staged management token runs the same passes.
- **SECRETS-66** The first pass MUST do nothing in the operation but prepare
  the rotation. Its plan lists one `trust` effect that names the `GitServer`,
  the old and new versions and the pinned commits. After acceptance Bootwright
  records both grant generations, the project consumers and the previous
  native ids, then issues the new grants. While a CA rotation is unfinished,
  Bootwright MUST refuse this pass with `apply.pending-object`.
- **SECRETS-67** A later pass MUST verify each consumer with the replacement
  credentials: a successful read, and a dry-run push to the selected commit.
  Changed consumer evidence ends the pass with `apply.pending-object`. A
  credential test never changes a protected branch.
- **SECRETS-91** A plan MUST list the `trust` effect that revokes the prior
  grants only when every step of the full plan is `done`, unchanged and pinned
  to the new versions, and SECRETS-64 holds. After acceptance Bootwright
  revokes only the recorded prior grants and verifies their end.
- **SECRETS-64** Bootwright MUST revoke the prior grants of a managed Git
  server only after the confirmation `credential-released`, with the server and
  both versions as subject, and only when a verified backup holds the current
  keyring. Without them the operation ends with `apply.pending-object`.
- **SECRETS-68** After acceptance and before a pass acts, Bootwright
  MUST check that the records, the pinned Secret versions and the head of
  `blueprint` are unchanged since the plan was shown, and that no recovery point
  is pending (`state.recovery-required`). If anything changed, it ends without
  acting, and the next command shows a new plan.

### A Secret that a step fills

Some products make a credential themselves, and take one only where others can
read it, for example on a command line. The object then names a Secret without
`generate`, and its step stores there what the product made. The member `into`
of `produces` in the
[implementation](../../apis/core/Implementation.yaml) says so.

| Command | Does | Ends with |
| --- | --- | --- |
| `secret rotate --name <name>` | Asks the product for a second value, and moves each consumer to it. | `apply.pending-object`: both values work |
| `recovery backup --output-file <f>` | Writes an archive with the new value. The operator stores it outside the platform and tests it. | done |
| `recovery backup` again, with `--evidence <f>` | Proves that an independent copy holds the new value ([STATE-60](../lifecycle/recovery.md)). | done |
| `secret rotate --name <name>` again, or `apply` | Ends the former value, after the operator confirmed the external holders. | done |

- **SECRETS-97** Such a Secret MUST have no `generate`, and exactly one object
  may fill it (`secrets.invalid`). The Secret waits for the step of that
  object, and each reader waits for the Secret. While it has no value, it is
  `waiting`. The step stores each value as a new version. That version does not
  make the same step act again, but it is a change for each reader (PLAN-10).
  The value belongs to the Secret: the `secret` commands take it by `--name`,
  not `--of`, and its versions stay when the object is removed or forgotten.
- **SECRETS-98** When no rotation of such a Secret is open, `secret rotate`
  MUST reserve a new version, and call the step with the name of the produced
  value in `step.renew` ([protocol](../core/protocol.md)). The product then
  makes a second value beside the one in use: a `trust` effect. An answer with
  a value that the Secret had before is a failed call (`apply.step-failed`). In
  the same command each consumer moves (SECRETS-42). Until the new version has
  a value, each reader keeps the one in use. A command that continues the step
  after a cut gives the same `renew`, also a scoped one (APPLY-4).
- **SECRETS-101** For a reader of such a Secret, an observation of the object
  that shows both values active is the proof that SECRETS-62 asks for. When an
  observation shows that the product no longer has the former value, for
  example after a rebuild, there is no working access to keep: each reader MUST
  move at once, without an overlap.
- **SECRETS-99** As soon as the new version has a value, the former value is a
  part of the object that `observe` marks `undeclared`. Only a value that the
  record or an earlier version of the Secret names is a former value: any
  other stays, with a note. Bootwright MUST remove a former value only after
  SECRETS-42 and SECRETS-88, as a `data-loss` effect, with the confirmation
  `credential-released`. Its subject is the object, the Secret, the former and
  the current version, and the `public` part of both, for example both access
  keys. When there is more than one former value, each has its own line and
  its own confirmation. This holds for each command that keeps the object,
  also `destroy --undeclared`. A removal of the object, or of its cluster,
  ends all its values under its own consent.
- **SECRETS-102** A rotation is open while a reserved version has no value, or
  while an observation shows a former value, also one that the operator
  replaced with `secret set`. An object that was made again has none. While a
  rotation is open, the next `secret rotate` or full `apply` goes on with it,
  and MUST NOT start another one of that Secret. It ends with
  `apply.pending-object` as long as SECRETS-99 keeps a former value. A scoped
  `apply` never ends one.
- **SECRETS-100** A part that the implementation lists as `public` names the
  credential and is no secret value, such as the access key of a key pair. Only
  the `username` of a `usernamePassword` can be one. SECRETS-1 to SECRETS-3 do
  not hold for it: a record, a plan and a process argument may hold it. It MUST
  still stay out of Git (SECRETS-61).

### CA rollout

- **SECRETS-58** During the renewal of a CA, Bootwright MUST pin both
  authority versions and build temporary trust from their public certificates
  in protected operation state. It gives the combined trust to every client,
  the running clusters included, and verifies it before any serving
  certificate changes. An interrupted rollout continues at the last proved
  boundary. Temporary version ids never enter `blueprint`.
- **SECRETS-92** For a client that Git owns, Bootwright MUST respect its writer
  and wait for a rollout receipt of that client. It verifies all new
  connections and the independent recovery copy before it removes old trust.
- **SECRETS-63** A CA bundle rotates with a full `apply`. The first pass gives
  out combined trust and keeps the serving certificates pinned. The next pass
  MUST switch the serving certificates only after every client of the plan
  proved the new trust and the operator confirmed `trust-rolled-out`. The last
  pass MUST remove the old trust only after every connection was verified, a
  verified backup holds the new version, and the operator confirmed
  `credential-released`. Without them a pass ends with `apply.pending-object`.

### A login that changed at its endpoint

An access login (SECRETS-71) changes at its endpoint first and in the keyring
after that. The next `apply` uses the new version. `operation resume` needs
APPLY-26 for it.

- **SECRETS-84** When the recorded pins of a [removal](../lifecycle/destroy.md)
  differ from the current version of an access login, Bootwright MUST show the
  `trust` effect of APPLY-26 for each step that it reconstructs, present the
  current version only under `--accept`, and record the rebind in its
  operation before the first effect.
- **SECRETS-85** Any other Secret keeps its pin: a key, token, certificate,
  trust bundle, kubeconfig, generated value, or a login that a step writes
  into a product. A removal MUST present the recorded version, which the
  keyring keeps for it (SECRETS-25). It MUST refuse before any effect
  (`secrets.rebind-refused`) only when an operation that it runs reads that
  Secret and the version is gone. The way on is a new version, declared and
  brought in by `apply`, or `forget`.
- **SECRETS-74** A step reserves an identity for each part that it produces,
  before its effect. When no value exists under that identity, and none or
  only a retired output is current, the step never produced the part. A
  removal of that step MUST present the recorded identity and MUST NOT refuse
  under SECRETS-85, because nothing is rebound. A part that was produced under
  another identity keeps SECRETS-85.

### Repair of Git access

- **SECRETS-59** When no verified fetch credential works, Bootwright MUST
  block ordinary work before it synchronizes. Only the separate operation
  `git repair-access --server <name>` may restore access. It needs
  independently authorized access, the recorded server and project identities
  and explicit consent, and refuses an uncertain identity or scope.
- **SECRETS-93** A repair MUST NOT publish, change routing, conclude that the
  server is lost, or permit a deployment from cached intent. It keeps every
  working credential. It restores fetch, verifies that each temporary grant is
  closed, and then requires a fresh sync before new work. A reader that is
  offline stays pending, and proves its own connection before old access ends.
- **SECRETS-69** The plan of `git repair-access --server <name>` MUST show the
  recorded server identity and, per repository, the project id, URL, branch and
  head commit, as one `trust` effect. After acceptance Bootwright reads the
  server again and acts only when nothing of it changed
  (`safety.identity-mismatch`).
- **SECRETS-94** For an external Git server, a repair MUST change only the
  controller's fetch access and MUST NOT administer the service. It MUST prove
  the new credential by fetching every shown head into disposable storage
  before it changes the reader selection. The operator
  stores the new read credential with `secret set`, previews with `--dry-run`
  and accepts. The previous versions
  stay until all readers are verified.
- **SECRETS-95** For a managed Git server, the accepted plan covers one
  read-only grant per project and any temporary administration permission.
  Then the repair MUST do these steps in order:

  1. Check ownership and protection, with the pinned management credential,
     the recorded namespace identity and the server's trust bundle.
  2. Create one short-lived read-only grant per project, and verify its scope.
  3. Verify that any temporary administration permission is revoked, and check
     which repositories the new grant can reach.
  4. Encrypt the reader credentials, and fetch every shown head into
     disposable storage.
  5. Change the reader selection.

- **SECRETS-96** An interrupted repair MUST resume with the same version. A
  grant without a matching encrypted copy needs an independent investigation.
  Previous grants stay until all consumers are checked. A repair never
  replaces a writer or an engine credential; a new publication uses its
  own grants.
