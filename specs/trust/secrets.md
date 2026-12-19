# Secrets

- **Area:** `secrets` (rules `SECRETS-n`, codes `secrets.*`)
- **Owns:** `Secret` types, parts, generation, encrypted storage, placement, rotation
  and `secret` commands
- **Related:** [trust](trust.md), [access](access.md),
  [packages](../gitops/packages.md), [git](../gitops/git.md)

## Model

A `Secret` object lives in `blueprint`, usually under `secrets/<topic>.yaml`.
Secrets are the one kind that may share a file. The object declares a type
and, when Bootwright makes the value, a `generate` block. The value lives only
in the keyring of the context.

| Concept | Meaning |
| --- | --- |
| type | One of seven. It fixes the parts. It is always declared, never guessed. |
| part | One named value of a Secret, for example `password`. |
| keyring | The encrypted store of values of one context. |
| version | One stored value of a Secret, with a random version id. A new value is a new version. |
| authority | A generated `tlsCertificate` Secret that signs other certificates. |
| bundle | A generated `caBundle` Secret with the public certificates of named authorities. |
| produced value | A credential that a vendor tool creates, kept in the keyring under its object. |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. |

Types and parts:

| Type | Parts | Generated as | Kubernetes type when placed |
| --- | --- | --- | --- |
| `token` | `token` | random token | `Opaque` |
| `usernamePassword` | `username`, `password` | user name and random password | `kubernetes.io/basic-auth` |
| `caBundle` | `ca.crt` | bundle of authorities | `Opaque` |
| `tlsCertificate` | `tls.crt`, `tls.key`, optional `ca.crt` | authority, or certificate signed by an authority | `kubernetes.io/tls` |
| `sshKeyPair` | `ssh-privatekey`, `ssh-publickey` | key pair | `kubernetes.io/ssh-auth` |
| `dockerConfigJson` | `.dockerconfigjson` | not generated | `kubernetes.io/dockerconfigjson` |
| `opaque` | the parts in `spec.parts` | not generated | `Opaque` |

The [example Secrets](../../examples/cloud-platform/input-files/secrets/)
include an internal authority. The Git server receives only its certificate
and public trust bundle.

Produced values, by kind of object:

| Object | Produced values (parts) | Made by | Owner of the detail |
| --- | --- | --- | --- |
| `OpenShiftCluster` | `kubeconfig`, `kubeadmin-password` | the agent-based installer | [openshift](../base/openshift.md) |
| `OpenShiftCluster` | `installer-state` | the vendor's installer | [openshift](../base/openshift.md) |
| `CephCluster` | `admin-keyring`, `admin-config` | `cephadm bootstrap` | [ceph](../base/ceph.md) |
| `CephClient` | `key` | Ceph (`ceph auth add`) | [ceph-resources](../base/ceph-resources.md) |
| `Machine` that Bootwright installs | `ssh-host-keys` | Bootwright, for the installer | [os](../base/os.md) |
| target of an add-on run | A typed secret result keyed by run identity, target generation, step, output and version | the package's playbook | [packages](../gitops/packages.md) |

The code states these parts once, in the `Pinned` and `Settable` columns of
the plan contract (`internal/plan.Contract`). `Pinned` names the parts whose
versions an operation reserves before any consumer runs. `Settable` names the
parts that `secret set --of` accepts, and every pinned part is settable. A
`Machine` offers `ssh-host-keys` only while `os.install` is set.

## Rules

### Values stay secret

- **SECRETS-1** Bootwright MUST NOT let a secret value appear in a Git
  repository, a record, a log, a plan or any output, except the output of
  `secret reveal`.
- **SECRETS-2** Bootwright MUST NOT write a digest of a secret value
  anywhere outside the keyring.
- **SECRETS-3** Bootwright MUST give a secret value to a vendor tool or a
  playbook only through standard input, an open file descriptor, a private
  file that it removes when the tool ends, or, for the installer of a
  machine, a file under a random path on the artifact server over verified
  TLS, or unverified where the BMC fetches boot media under the exception of
  [MACHINES-18](../base/machines.md), that it removes when the install ends
  ([os](../base/os.md)), and MUST
  NOT put it in a process argument or an environment variable.
- **SECRETS-4** Bootwright MUST give a step only the Secrets that the step's
  own fields or explicitly bound step inputs name. For verification,
  retry, an update that refreshes them or undo, the step may read its own
  recorded outputs through the
  [private file interface](../gitops/packages.md). Restrict material to
  the declared operation, target and lifetime. A host selector alone grants
  no credential.
- **SECRETS-5** If a Secret has no value in the keyring, Bootwright MUST NOT
  take one from another context, a file or the environment of the process.

- **SECRETS-61** No part of a Secret may enter Git, including a username,
  public key or certificate. Bootwright MUST keep persistent values in the
  controller keyring and restrict delivery to the declared consumer.
  Invocation-only logins follow SECRETS-6.
  Git may hold declarations, references and non-secret generation settings.
  Never copy values into templates, overlays, patches or encrypted manifests.
  Check content before writing Git objects, accepting a revision or
  publishing it. Reject recognizable private key blocks, Secret and
  SealedSecret manifests and Kustomize secret generators (`secrets.invalid`). Template review still
  needs to check free text and external history. See
  [package inputs](../gitops/packages.md#inputs) and DEC-87.

### Declared credentials

`secret describe --name <name>` reports versions, expiry and direct
consumers without reading values into the output. Use `secret reveal`
for an audited read of one part. `secret rekey` changes keyring encryption.

For a managed GitServer, stage a new management token with `secret set`
and preview `secret rotate --name <name> --dry-run`. The
[management token rotation](#management-token-rotation) rules say what
each pass does. Other credential types use their own renewal or
replacement procedure.

- **SECRETS-6** Bootwright MUST take every credential that can be chosen
  before an install from a declared Secret, for example the Ceph dashboard
  login, the Ceph monitoring logins, the keys of a Ceph object user and the
  tokens of the Git server. An operator login authorizing a single
  invocation is separate from a credential being installed. For a
  Machine authorization input with `onMissing: prompt`, Bootwright MUST
  first use the pinned version of its explicitly bound Secret. When no
  value exists, ask during the preview only after the observer requests
  that input (PACKAGES-19), and ask under SECRETS-73 before the first
  effect. A missing reference, an invalid or expired stored value
  or a lost pin never authorizes a prompt. Keep mandatory consumers strict.
  Only interactive text-mode `preflight --observe`, `apply` (including
  preview), apply resume and replan may prompt, even with `--yes`.
  Otherwise block with `secrets.interaction-required` when a login is needed.
  Serialize hidden prompts. Share a response only within the invocation
  and only between authorized consumers requesting that same Secret.
  Never save it to the keyring, plan, history, output or logs. Clear
  buffers on exit. Resume must ask again if a login is still needed.
  To persist a value the operator uses `secret set` separately.
- **SECRETS-73** After acceptance and before the first effect of `apply`,
  apply resume or replan, Bootwright MUST ask for every login that a step
  still to run may request: each authorization input of SECRETS-6 of a
  step whose decision is not `unchanged`, whose bound Secret has no pinned
  value and that no earlier answer of the invocation covers. This includes
  a step whose observation waits for a planned input, whose need shows only
  later. It MUST first list each such Secret once, with the steps and
  inputs that may request it, then ask once per Secret in name order, and
  share the answer between those consumers. Without a terminal, or when the
  operator gives no answer, it MUST refuse with
  `secrets.interaction-required` before any change, naming the Secrets.
  After that point, and after an acceptance that needs no login, Bootwright
  MUST NOT prompt in the invocation, for a login or for any other input. A
  request that no collected answer covers blocks only that step with
  `secrets.interaction-required`. A login that the observer reports as
  refused (PACKAGES-19) blocks that step with `secrets.login-refused`;
  Bootwright MUST then forget it and send it to no other consumer, and each
  other step that would send it blocks the same way. Either code names
  `operation resume`, which asks again. See DEC-148.
- **SECRETS-7** Bootwright MUST NOT leave a vendor's default login in place
  on a thing that it installs.
- **SECRETS-8** `validate` MUST refuse a field or a binding input that names
  a Secret of a type that the field or the input does not accept
  (`secrets.invalid`).
- **SECRETS-9** `validate` MUST refuse (`secrets.invalid`) one `sshKeyPair`
  Secret named in two roles that this rule separates. The roles are the
  Environment lifecycle key (`remoteMachinesAccessKey`), a Machine
  lifecycle key (`access.ssh`), the node login key of an OpenShift cluster
  (`install.nodeSSH`) and the SSH key of a Ceph cluster (`access.ssh`). These
  pairs differ: the Environment key and any Machine key; any lifecycle key
  and any cluster key; the key of one cluster and the key of another, so two
  OpenShift clusters never share a node login key, even in one Environment
  and with no field that allows it. Several Machines MAY share one Machine
  key. The message names both roles and objects, never a key
  ([DEC-130](../decisions.md)).
- **SECRETS-70** Where the keyring holds a value for both Secrets, `apply`,
  `apply --dry-run`, `diff` and `preflight` MUST compare the public key of
  each pair that SECRETS-9 separates, derived from the stored public part or,
  if only the private part is stored, from it. Two Secrets that hold one key
  MUST refuse (`secrets.invalid`) before any plan is built, and the message
  names both roles, objects and Secrets, never the key. A Secret with no
  stored value yet or with an unreadable key is skipped here: the step that
  uses it refuses it (SECRETS-28). Generation draws a fresh key, so a
  generated Secret is compared at its next plan. The Ceph install also
  compares the manager key with the host logins when it builds its job.

One key per role keeps a leak of a cluster's key away from every lifecycle
login, and the reverse.

### Generation

The managed server's management token, such as the GitLab Owner token, comes
from [enrollment](../gitops/git.md#the-server) after installation. Keep its named Secret without a `generate` block.
The controller stores the verified token as a version with its expiry.
Automatic enrollment reserves a version and protects the pending value
in the encrypted keyring until verification. This is a planned producer
under SECRETS-28.
Ordinary generation cannot issue a server credential.

`spec.generate` asks Bootwright to make the value. It is allowed on `token`,
`usernamePassword`, `tlsCertificate`, `caBundle` and `sshKeyPair`. Bootwright
uses the controller's cryptographic random source.

- **SECRETS-10** Bootwright MUST make a token or a password from
  `spec.generate.bytes` random bytes, encoded as base64url without padding.
- **SECRETS-11** Where `spec.generate.authority` is `true`, Bootwright MUST
  make a self-signed certificate authority with an ECDSA P-256 key and store
  it as `tls.crt` and `tls.key`.
- **SECRETS-12** Where `spec.generate.issuerRef` is declared, Bootwright MUST
  make an ECDSA P-256 key and a certificate that the named authority signs.
- **SECRETS-13** Where `spec.generate.issuerRef` is declared, Bootwright MUST
  store the certificate of the authority as the `ca.crt` part.
- **SECRETS-14** `validate` MUST refuse an `issuerRef` or an `authorityRefs`
  entry that names a Secret without `generate.authority: true`, and an
  authority that declares `issuerRef` (`secrets.invalid`).
- **SECRETS-15** Where `spec.generate.authorityRefs` is declared, Bootwright
  MUST store in `ca.crt` the certificates of the named authorities, in the
  declared order.
- **SECRETS-16** Bootwright MUST put in a generated certificate only the
  names that `commonName`, `dnsNames` and `ipAddresses` declare.
- **SECRETS-72** Bootwright MUST start the validity of a generated
  certificate 24 hours before its generation, and a signed certificate no
  earlier than its authority, so a verifier whose clock trails, such as a
  BMC fetching virtual media, accepts a certificate generated minutes
  before. `validityDays` still counts from the generation.
- **SECRETS-17** When Bootwright generates a signed certificate or a bundle
  whose authority has no value, it MUST generate the authority first, in the
  same command.
- **SECRETS-18** When an authority gets a new version, Bootwright MUST give
  a new version, in the same command, to each certificate that it signs and
  to each bundle that names it.
- **SECRETS-19** Where an `sshKeyPair` is generated, Bootwright MUST make a
  key pair of `spec.generate.keyType` and store the public key in OpenSSH
  format with the declared comment.

Bootwright never derives a name of a certificate from the objects that use
it. Renewing an authority changes what every client must trust, so its
certificates and bundles change together.

### Authorities stay on the controller

- **SECRETS-20** `validate` MUST refuse an authority Secret as the value of
  a field of an object or of a binding input, except `generate.issuerRef` and
  `generate.authorityRefs` of another Secret (`secrets.invalid`).
- **SECRETS-21** Bootwright MUST NOT place the private key of an authority,
  or an administrator kubeconfig, in any cluster.

A step gets the bundle, or a certificate that the authority signed.

### The keyring

Each context has one keyring. `context init` creates it. The keyring and the
key that opens it stay on the controller; `recovery backup` carries them
([state](../lifecycle/state.md)).

- **SECRETS-22** Bootwright MUST keep every stored value encrypted and
  authenticated, in the keyring of its own context only.
- **SECRETS-23** Bootwright MUST give each stored value a random version id
  that is not derived from the value.
- **SECRETS-24** If a write to the keyring fails, Bootwright MUST leave the
  previous version current.
- **SECRETS-25** Bootwright MUST keep versions referenced by running or
  continuable operations, unfinished rotations or active consumers.
  Retention never restores the validity of expired or revoked access.
- **SECRETS-26** If the keyring cannot be opened or fails its
  authentication, Bootwright MUST refuse every command that reads it
  (`secrets.keyring-unreadable`). Read the encrypted keyring and its key
  only from root-owned, single-link regular files with mode `0600`
  inside the private context directory. Reject symbolic links in the path.

### Values in an operation

A fresh operation pins the proposed version of each required Secret.
A continuation uses its original pins, except a reviewed rebind of an
access login (SECRETS-71). A credential already active at a
provider can differ from the proposal until [rotation](#rotation) completes.

- **SECRETS-27** When a plan needs a Secret with `spec.generate` that has no
  value, and no record names a version of it, Bootwright MUST generate the
  value in that operation. The plan shows only the name and generation
  action. Pin the resulting version before its first use.
- **SECRETS-28** If a plan requires a stored Secret value (including any strict consumer) and it is missing, and neither SECRETS-27
  nor a planned GIT-6 enrollment provides it, Bootwright MUST refuse the command
  before any change (`secrets.value-missing`).
- **SECRETS-71** An access login is a `usernamePassword` Secret without
  `spec.generate` that a step's object names only as the login of an
  endpoint that the object declares apart from the Secret:
  `spec.bmc.credentialsRef` of a `BareMetalHost`, and
  `spec.baremetal.defaults.bmc.credentialsRef` or
  `spec.vsphere.vcenters[].credentialsRef` of a `MachineProvider`. The step
  presents it only to authenticate, so a newer version that the operator
  stored after changing it at the endpoint carries no effect of its own.
  `secret set` MUST accept a new version of an access login of the
  plan of an unfinished operation, keeps the pinned version under
  SECRETS-25 and changes no pin; it still refuses (`destroy.in-use`) any
  other Secret that an unfinished operation or an unresolved attempt pins.
  A continuation MAY present that newer version only through the reviewed
  rebind of APPLY-26. A removal ([destroy](../lifecycle/destroy.md)) whose
  recorded pins differ from the current version of an access login MUST
  show the same `trust` effect for each step it reconstructs, present the
  current version only under `--accept` and record the rebind in its
  operation before the first effect. Any other Secret, such as a key,
  token, certificate, trust bundle, kubeconfig, generated value or a
  login that a step writes into a product, keeps its pin; a removal whose
  recorded pin of such a Secret differs from the current version MUST
  refuse before any effect (`secrets.rebind-refused`).
- **SECRETS-74** A step reserves an identity for each part it produces,
  such as the installer state of an OpenShift cluster, before its effect.
  When no value exists under the recorded identity and none, or only a
  retired output, is current, the step never produced the part. A removal
  of that step MUST present the recorded identity and MUST NOT refuse
  under SECRETS-71, because nothing is rebound. A part produced under
  another identity keeps SECRETS-71.

[Plan](../lifecycle/plan.md) treats a new version as a change of the field
that names the Secret. So a new pull secret is only a note for an installed
cluster, because its field is `initial`. A new Git token requires a migration
on the next fresh `apply`. Recover a lost credential from approved saved
material before using it again.

### Expiry

- **SECRETS-29** Bootwright MUST record an expiry date with a stored value
  when `secret set --expires` gives one, or when the step that registered the
  value in a product reports one.
- **SECRETS-30** When a stored value holds a certificate, Bootwright MUST
  record as its expiry date the earliest end of validity in its parts.
- **SECRETS-31** When a plan reads a value that expires within 30 days,
  Bootwright MUST give the note `secrets.expires-soon` in that plan, as a
  note about a condition of the operation ([plan](../lifecycle/plan.md)).
- **SECRETS-32** If a step needs a value whose expiry date has passed,
  Bootwright MUST block the object of that step (`secrets.expired`).
  `secret list` reports the same expiry window for current declared and
  produced values. Preserve the separate use and availability status.
  Unknown expiry never implies an unexpired credential. A partial update
  that retains other parts must preserve the previous expiry unless
  the operator explicitly supplies a new date. Always enforce the
  earliest certificate deadline.

### Produced values

A produced value is in the keyring before its step is `done`
([plan](../lifecycle/plan.md)).

- **SECRETS-33** Bootwright MUST remove produced values from the keyring
  only after authorized removal or forget and release by all dependents
  under SECRETS-25. Retain and detach never revoke credentials.
- **SECRETS-34** When a step makes a produced value again, Bootwright MUST
  store it as a new version of that produced value.

`secret set --of <Kind>/<name>` stores a produced value that the operator
saved, for example the administrator kubeconfig of a cluster on a controller
without a backup ([state](../lifecycle/state.md)).

### Placed Secrets

- **SECRETS-35** Bootwright MUST restrict its Kubernetes Secret writes to
  declared `placeSecrets` steps, repository-scoped engine grants and a
  verified [vCenter rotation](../base/openshift.md) of the existing vendor
  credentials Secret. For rotation prove the cluster, provider, vCenter and
  existing Secret identities and update only the selected credential.
  Installer outputs stay under their own authority. Scope each placement
  to the intended cluster and namespace. Grant access only to the workloads
  and service accounts that consume it. A Git reader needs no keyring access.
- **SECRETS-36** When a `placeSecrets` step places a Secret, Bootwright MUST
  give it the Kubernetes type that the table in [Model](#model) gives for its
  Secret type; a secret output of a step is placed as `Opaque`.
- **SECRETS-37** When a `placeSecrets` step places a Secret, Bootwright MUST
  use the part names as keys, except the one key that `placeSecrets[].key`
  names for a value with one part ([packages](../gitops/packages.md)).
- **SECRETS-38** Bootwright MUST put its owner mark on every placed Secret.
- **SECRETS-39** For an active owned placement, Bootwright MUST write the
  pinned value only on proved absence or an authorized version change.
  Prove cluster and Secret identity before replacement. Never overwrite
  foreign, detached or transferred credentials.

The engine's [Git credential](../gitops/engine.md) remains a Bootwright
placement. A new placement is a `trust` effect. Application secrets managed
by another controller remain with that controller.

### Rotation

- **SECRETS-40** `secret set` and `secret generate --renew` MUST change
  only the keyring. The next fresh `apply` plans the dependent changes,
  subject to each field's change class.
- **SECRETS-41** Bootwright MUST record old and proposed version ids, native
  credential ids and affected consumers before migration. Keep old access
  valid through verification. When the provider cannot overlap versions,
  block automatic rotation with `secrets.value-unfit` and identify the
  required vendor transition. A replacement trust bundle must cover both
  authorities until all clients and server certificates have moved.
- **SECRETS-42** Bootwright MUST verify the new credential with the provider
  and test each consumer through its own connection. Record the version
  each consumer proved. A scoped apply cannot retire shared access while
  another consumer still depends on it. Before revoking old access, check
  external holders, require [consent](../lifecycle/safety.md) where needed
  and preserve the new version in independent recovery material.
  If no independent copy covers the new version, leave both active and
  end with `apply.pending-object`. Record the [backup](../lifecycle/state.md)
  and its receipt between invocations, then repeat the original command.
- **SECRETS-62** For a changed shared login, storage key or add-on service
  credential, Bootwright MUST verify the overlap through the native owner and
  MUST switch consumers only while a review at
  `/etc/bootwright/services/<context-id>/<secret>.json` matches the
  transition. The file is a protected evidence file of
  [safety](../lifecycle/safety.md#protected-evidence-files), with
  the fields of the table below. It lasts at most 15 minutes. A review renewed
  for interrupted work keeps the same grant ids. The file authorizes a switch
  only: Bootwright never revokes a grant because of it. A missing, expired or
  mismatched file blocks the switch (`secrets.value-unfit`). A service that
  accepts only one login falls under SECRETS-41. A Ceph login Secret that
  only its CephCluster consumes is neither: its owner changes it in place
  under [CEPH-49](../base/ceph.md), and no review file applies. The same
  holds for a bind password or STS key that only object gateways consume:
  each gateway changes it in place under
  [CEPH-RESOURCES-54](../base/ceph-resources.md).

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `secret` | The name of the Secret, equal to the file name. |
| `previous`, `next` | The old and the new version id. `next` is the pinned version. |
| `oldGrant`, `newGrant` | Two distinct native grant identifiers. |
| `overlap` | `true`. |
| `copy` | The id of a verified independent keyring copy. |
| `consumers` | Every enrolled dependent step, mapped to its recorded native identity. |
| `checked`, `expires` | RFC 3339 times. `expires` is at most 15 minutes after `checked`. |

- **SECRETS-43** After interruption Bootwright MUST observe native ids,
  version receipts and consumer access before continuing the pinned
  migration. Preserve working access on failure. An uncertain registration
  or revocation remains `unknown`. Report missing proofs and the original
  command. Never repeat issuance or revocation blindly.
- **SECRETS-44** For managed Git, Bootwright MUST fetch using the last
  verified credential until its replacement works. Keep native namespace
  and grant identities and expiry or renewal deadlines in encrypted
  [GitServer](../gitops/git.md#managed-server-contract) outputs. Test
  authenticated push, fetch and each engine's repository access with the
  replacement grants. After SECRETS-42, use the adapter's management
  authority to retire only the recorded prior grants and verify retirement.
  Ordinary repository credentials cannot administer grants.

- **SECRETS-58** During CA renewal Bootwright MUST pin both authority
  versions. Build temporary trust from their public certificates in
  protected operation state. Distribute combined trust to every client and
  verify it before switching serving certificates. Require a rollout
  receipt from each [Git-owned client](../base/openshift.md), including the
  running cluster. Respect its writer. Verify all new connections and the
  independent recovery copy before removing old trust. Resume at the last
  proved boundary. Keep temporary version IDs out of the blueprint.
- **SECRETS-59** When no verified fetch credential works, Bootwright MUST
  block ordinary work before synchronizing. Allow only a separate
  `git repair-access --server <name>` operation using independently
  authorized access, the recorded server and project identities and
  explicit consent. Repair managed credentials with a short-lived grant.
  For an external service verify operator-supplied replacements without
  administering the service. Never publish, change routing, infer server loss
  or authorize deployment from cached intent during repair. Restore fetch,
  verify closure of any temporary grant, then require a fresh sync before
  new work. Track offline readers as pending and reverify each through its
  own connection before retirement. Preserve every working credential.
  Refuse uncertain identity or scope.
- **SECRETS-60** Bootwright MUST verify that each engine grant can read
  its intended project and cannot reach other projects or write. Scope
  each grant by server, project and engine identity. Keep controller
  credentials separate. Rotate grants under SECRETS-41 through SECRETS-44 and as `Management
  token rotation` states.

- **SECRETS-63** A CA bundle rotates with a full `apply`. The first pass
  distributes combined trust and keeps the serving certificates pinned
  (SECRETS-58). Bootwright MUST switch the serving certificates, and later
  remove the old trust, only while a review at
  `/etc/bootwright/authorities/<context-id>/<bundle>.json` matches that phase.
  The file is a protected evidence file of [safety](../lifecycle/safety.md#protected-evidence-files), with the fields of the table below.
  It lasts at most 15 minutes. A renewed file for the same rollout keeps
  every other field. A missing, expired or mismatched file ends the pass
  with `apply.pending-object`.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `bundle` | The name of the `caBundle` Secret, equal to the file name. |
| `phase` | `switch` after the client rollout, `retire` after every server and client connection is verified. |
| `previous`, `next` | The old and the new version id of the bundle. |
| `consumers` | Every consumer step, mapped to its verified native identity. |
| `copy` | For `retire`: the id of a verified backup point that holds `next`. |
| `checked`, `expires` | RFC 3339 times. `expires` is at most 15 minutes after `checked`. |

#### Management token rotation

- **SECRETS-64** Bootwright MUST retire the prior grants of a managed Git
  server only while a review at
  `/etc/bootwright/rotations/<context-id>/<server>.json` matches the
  rotation. The file is a protected evidence file of
  [safety](../lifecycle/safety.md#protected-evidence-files), with
  the fields of the table below. It lasts at most 15 minutes. A missing,
  expired or mismatched file, or a `copy` that is not a verified backup of the
  current keyring, ends the operation with `apply.pending-object`.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `server` | The name of the `GitServer`, equal to the file name. |
| `previous`, `next` | The old and the new version id of the management token. |
| `copy` | The id of a verified backup point that covers the current encrypted keyring. |
| `externalHoldersCleared` | `true`. |
| `checked`, `expires` | RFC 3339 times. `expires` is at most 15 minutes after `checked`. |

- **SECRETS-65** `secret rotate --name <name>` MUST refuse (`cli.usage`)
  unless `<name>` is the `managementTokenRef` of a managed `GitServer`. It
  then runs a full `apply` that may only advance that rotation. It MUST end
  with `apply.pending-object`, before any change, when no new version of
  `<name>` is staged or the pending rotation belongs to another credential.
  A full `apply` runs the same passes when it finds a staged management
  token, so the two commands are interchangeable for this rotation.
- **SECRETS-66** In the first pass, when a new version of the management
  token is staged and no replacement grant is recorded, Bootwright MUST do
  nothing in the operation but prepare the rotation. The plan lists one
  `trust` effect that names the `GitServer`, the old and new versions and the
  pinned commits. After acceptance Bootwright records both grant
  generations, the project consumers and the previous native ids, then
  issues the new reader and writer grants, and ends with
  `apply.pending-object`. While a CA rotation is unfinished, Bootwright MUST
  refuse this pass with `apply.pending-object`.
- **SECRETS-67** In a later pass, Bootwright MUST verify each consumer with
  the replacement credentials: a successful read and a dry-run push to the
  selected commit. Only when every step of the full plan is `done`, unchanged
  and pinned to the new versions, and SECRETS-64 holds, does the plan list the
  `trust` effect that retires the prior grants. After acceptance Bootwright
  retires only the recorded prior grants and verifies the retirement
  (SECRETS-44). Changed consumer evidence ends the pass with
  `apply.pending-object`. A credential test never changes a protected
  branch.
- **SECRETS-68** After acceptance and before either pass acts, Bootwright
  MUST check that the records, the pinned Secret versions and the head of
  `blueprint` are unchanged since the review, and that no recovery point is
  pending (`state.recovery-required`). If anything changed, it ends without
  acting and asks for a new review.

#### Git access repair

- **SECRETS-69** `git repair-access --server <name>` MUST act only while a
  review at `/etc/bootwright/repairs/<context-id>/<server>.json` matches the
  repair. The file is a protected evidence file of
  [safety](../lifecycle/safety.md#protected-evidence-files), with
  the fields of the table below. It lasts at most 15 minutes. Bootwright
  reads it again after consent and acts only if its digest is unchanged. A
  missing, expired or mismatched file refuses the repair
  (`git.review-required`). The repair then runs as `Git access repair`
  states.

| Field | Required value |
| --- | --- |
| `context` | The context id. |
| `server` | The name of the `GitServer`, equal to the file name. |
| `managed` | `true` for a managed server. Absent for an external one. |
| `secret` | External server only: the Secret that holds the new read credential. Absent for a managed server. |
| `version` | External server: the new version id of `secret`. Managed server: a new identifier for this repair. |
| `readOnly` | `true`. |
| `projects` | Each recorded repository by name, with `projectID`, `url`, `branch` and the exact `head`. |
| `checked`, `expires` | RFC 3339 times. `expires` is at most 15 minutes after `checked`. |

For an external server, the operator installs the new read credential with
`secret set`, has the review written, previews
`git repair-access --server <name> --dry-run` and accepts the same scope.
The repair changes only controller fetch access. Bootwright keeps the
previous versions until all readers have been verified.

For a managed server, the review covers one read-only grant per project and
any temporary administration permission. The controller needs the pinned
management credential, the recorded namespace identity and the server trust
bundle. After consent the adapter checks ownership and protection, creates a
project reader and verifies its scope. It verifies the revocation of any
temporary administration permission and checks the repositories that the
reader can reach. The grant is the adapter's choice: the
[GitLab](../gitops/git.md#gitlab-adapter) adapter uses a temporary group grant
and the [Gitea](../gitops/git.md#gitea-adapter) adapter a restricted
collaborator. The controller encrypts the
reader credentials and fetches every reviewed head into disposable
storage before changing the reader selection.
An interrupted repair resumes with the same version. An existing token
without a matching encrypted copy requires independent investigation.
Bootwright keeps previous grants until all consumers have been checked. This
operation does not replace writers or engine credentials. A new publication
uses its own reviewed grants.

### The `secret` commands

- **SECRETS-45** `secret set` MUST refuse a value that does not fit the type:
  a missing part, a certificate or key that does not parse, a certificate
  that does not match its key, a private key that is encrypted, an RSA key
  shorter than 2048 bits for TLS or 3072 bits for SSH, or a
  `.dockerconfigjson` that is not JSON (`secrets.value-invalid`).
- **SECRETS-46** `secret set` MUST read a value only from standard input or
  from the file that `--from-file` names.
- **SECRETS-47** `secret set` MUST refuse a `--from-file` that is not a
  regular file readable only by its owner (`secrets.value-invalid`).
- **SECRETS-48** For a multipart Secret, `secret set --part` MUST combine
  the replacement with the other parts of the current version and validate
  the complete value under SECRETS-45 before publishing one new version.
  If no complete version exists, supply all parts together. A failed update
  leaves the current version unchanged.
- **SECRETS-49** `secret generate` without `--renew` MUST generate only
  missing declared values with `spec.generate` and no recorded version.
  Recover a lost version or explicitly renew it under the rotation rules.
- **SECRETS-50** `secret generate --renew` MUST give a new version to each
  selected Secret that has `spec.generate`.
- **SECRETS-51** `secret reveal` MUST reveal exactly one part of the current
  version of a declared Secret or of a produced value.
- **SECRETS-52** When `secret reveal` reveals a part, Bootwright MUST log the
  reveal without the value.
- **SECRETS-53** `secret reveal --output-file` MUST create the file readable
  only by its owner.
- **SECRETS-54** In document mode, `secret reveal` MUST put the part in
  `result.content` and its encoding in `result.encoding`: `utf-8` when the
  bytes are valid UTF-8, otherwise `base64`.
- **SECRETS-55** If Bootwright runs under `sudo`, it MUST read the sudo
  policy of the invoking account (`sudo -n -ll -U <account>`, at most 2
  seconds and 64 KiB) before it reads a secret from the terminal or standard
  input, or writes one to standard output. If the policy sets `log_input`,
  `log_ttyin` or `log_stdin` in a matching Defaults entry, a command-specific
  Defaults entry or a rule's options, or if sudo does not list the policy,
  Bootwright MUST refuse before it reads: the hidden prompts of
  `machine enroll` and add-on authorization, the backup passphrase,
  `secret set` from standard input and `catalog artifact add --from-url-file -`
  (`secrets.input-logged`). If the policy sets `log_output`, `log_ttyout` or
  `log_stdout`, or if sudo does not list it, Bootwright MUST refuse
  `secret reveal` without `--output-file` (`secrets.reveal-logged`). A policy
  without these options MUST NOT cause a refusal. A negated option sets
  nothing.
- **SECRETS-56** `secret delete` MUST refuse while a record or
  SECRETS-25 protects a version of the Secret (`destroy.in-use`).
- **SECRETS-57** `secret rekey` MUST encrypt the whole keyring under a
  new key, so that the old key no longer opens it.

`secret list` shows type, expiry state and availability for each declaration.
Availability is `present`, `missing`, `waiting` for Git enrollment or `unused`
(no references). Use `--produced` to list credentials by object. Both views
include part names and expiry times with `--detailed`.

## Scenarios

### SECRETS-S1 The first apply makes the certificates

Proves: SECRETS-1, SECRETS-12, SECRETS-13, SECRETS-15, SECRETS-17, SECRETS-27.

- Given `internal-ca`, `internal-ca-bundle` and `gitlab-tls` declared with
  `generate`, and no value in the keyring
- When the operator runs `bootwright apply`
- Then the plan lists the three values that it generates, `internal-ca`
  first
- And `gitlab-tls` holds a certificate for `git.example.test` with `ca.crt`
  equal to the certificate of `internal-ca`
- And `internal-ca-bundle` holds that same certificate
- And no plan line, log line or record holds a value

### SECRETS-S2 A pull secret that nobody set

Proves: SECRETS-28.

- Given `openshift-pull-secret` of type `dockerConfigJson` with no value
- When the operator runs `bootwright apply`
- Then Bootwright refuses before any change with `secrets.value-missing`
- And `next` names
  `bootwright secret set --name openshift-pull-secret --from-file <file>`

### SECRETS-S3 Rotating the Git read token

Proves: SECRETS-39, SECRETS-40, SECRETS-50, SECRETS-41, SECRETS-42, SECRETS-43, SECRETS-44.

- Given an active GitLab reader and independent engine grants
- When the operator supplies a new Owner credential version and approves
  the replacement controller grants
- Then GitLab issues distinct new reader and writer tokens
- And an interrupted operation checks saved IDs before continuing
- And the former grants stay available until all consumers and backups are verified

### SECRETS-S4 A token near its end

Proves: SECRETS-29, SECRETS-31, SECRETS-32.

- Given GitServer recorded an expiry date for the writer
  that is 20 days away
- When the operator runs `bootwright apply`
- Then the plan shows `secrets.expires-soon` for the writer
- Given the date has passed
- When the operator runs `bootwright apply`
- Then each object whose step needs the writer is blocked with
  `secrets.expired`, and the other objects continue

### SECRETS-S5 An authority given to a binding

Proves: SECRETS-20.

- Given a binding whose input `trustBundle` names `internal-ca`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `secrets.invalid`, and the message names
  `internal-ca-bundle` as the Secret to use

### SECRETS-S6 Renewing the authority

Proves: SECRETS-18, SECRETS-50.

- Given all three Secrets of the example have values
- When the operator runs
  `bootwright secret generate --name internal-ca --renew`
- Then the command asks once and gives new versions to `internal-ca`,
  `gitlab-tls` and `internal-ca-bundle`
- And the next `apply` treats the inputs of the `git-server` and
  `gitops-engine` bindings as changed, each by its field's change class

### SECRETS-S7 Deleting a value in use

Proves: SECRETS-56.

- Given the record of the `git-server` add-on run names a version of
  `gitlab-root-password`
- When the operator runs
  `bootwright secret delete --name gitlab-root-password`
- Then Bootwright refuses with `destroy.in-use` and names the add-on run

### SECRETS-S8 Recover access with the server intact

Proves: SECRETS-32, SECRETS-43, SECRETS-59, SECRETS-60.

- Given both controller grants expired and one engine is unreachable
- When the operator authorizes repair on the proved Git server
- Then only access is repaired, a new plan requires current heads and
  the offline consumer remains pending
- And a different server at the recorded URL blocks repair

### SECRETS-S9 Trust crosses a hand-off

Proves: SECRETS-18, SECRETS-41, SECRETS-42, SECRETS-58.

- Given one CA name and a Git-managed client using a separately placed trust bundle
- When the operator renews the CA and a rollout stalls
- Then the old certificate remains usable until both authorities are trusted
- And retirement waits for each verified connection and independent backup

### SECRETS-S10 Trust bootstrap without a Git copy

Proves: SECRETS-1, SECRETS-4, SECRETS-61, PACKAGES-5, PACKAGES-6.

A controller-only engine step reads the pinned CA certificate. Git staging
has no keyring reader and produces the same commits before and after CA
rotation. Reject a Git-deliverable template requesting any Secret input,
even under direct delivery. Reject a rendered Kubernetes Secret even
under an administrative grant.

### SECRETS-S11 The keyring cannot be opened

Proves: SECRETS-26.

- Given the keyring key file of the context is not readable after a disk fault
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `secrets.keyring-unreadable` before any change
- And the action names the key file, its permissions and the disk before a
  restore from backup

### SECRETS-S12 Rotating the management token

Proves: SECRETS-65, SECRETS-66, SECRETS-67, SECRETS-64.

- Given the managed `GitServer` `platform-git` names `gitlab-owner-token` as its
  `managementTokenRef`, and the operator stored a new version with
  `secret set`
- When the operator runs `bootwright secret rotate --name gitlab-root-password`
- Then Bootwright refuses with `cli.usage`
- When the operator runs `bootwright secret rotate --name gitlab-owner-token`
  and types the acceptance id
- Then Bootwright issues new reader and writer grants, changes nothing else
  and ends with `apply.pending-object`
- When the operator runs it again after every consumer verified, but with no
  file under `/etc/bootwright/rotations/`
- Then Bootwright keeps the prior grants and ends with `apply.pending-object`

### SECRETS-S13 One key under two Secret names

Proves: SECRETS-9, SECRETS-70.

- Given the Environment names `fleet-key` and an OpenShift cluster names
  `node-key` as its node login key, and an operator imported one key into both
  Secrets with `secret set`
- When the operator runs `bootwright validate`
- Then validation passes, because the names differ
- When the operator runs `bootwright apply --dry-run`
- Then Bootwright refuses with `secrets.invalid`, names the Environment
  lifecycle role and the node login role, and builds no plan
- When the operator gives `node-key` a key of its own
- Then the same command shows the plan
- Given instead two OpenShift clusters in one Environment whose node login Secrets `node-key-a` and `node-key-b` hold one key
- Then `bootwright apply --dry-run` refuses with `secrets.invalid` naming both clusters and both Secrets

### SECRETS-S14 A sudo policy that logs input

Proves: SECRETS-55.

- Given the host's sudo policy sets `log_input` for the operator's account
- When the operator runs `sudo bootwright machine enroll --name host-a
  --ssh-ask-password` or `sudo bootwright secret set --name gitlab-tls`
  with the value on standard input
- Then Bootwright refuses with `secrets.input-logged` before it prompts or
  reads, and nothing reaches the sudo I/O log
- And `sudo bootwright secret reveal --name gitlab-tls --part tls.key` still
  prints the part, because the policy logs no output
- Given a policy that sets neither input nor output logging
- When the operator runs the same commands
- Then Bootwright prompts, reads and reveals as without `sudo`

### SECRETS-S15 Removing a host after its BMC password changed

Proves: SECRETS-71.

- Given an undeclared Machine `r1-01` whose record pinned version `v1` of
  `bmc-r1`, the access login of its BareMetalHost `r1-host`
- And the operator stored the changed BMC password as `v2`
- When the operator runs `bootwright destroy --undeclared --kind Machine
  --name r1-01 --dry-run`
- Then the plan shows a `trust` effect that rebinds `Secret/bmc-r1` from
  `v1` to `v2` for the step `Machine/r1-01`, and an acceptance id
- And with that id the removal records the rebind in its operation and
  reaches the BMC with `v2`
- Given instead that the record pinned `v1` of a `token` and the keyring
  holds `v2`
- Then the same removal refuses with `secrets.rebind-refused` before any
  effect

### SECRETS-S16 A Machine playbook requests a login

Proves: SECRETS-6, SECRETS-28, SECRETS-55, PACKAGES-19.

- Given two Machine playbooks that bind the same empty operator Secret with
  `onMissing: prompt`
- When both observers request that login during interactive apply
- Then Bootwright asks once, repeats each observation with the login and
  leaves no stored value or Secret receipt
- A later invocation asks again only if an observer still needs the login
  or a step still to run may request it (SECRETS-73). Without a terminal
  it blocks before acting. A pinned value satisfies the request without a
  prompt.

### SECRETS-S17 A late step needs a login during a long apply

Proves: SECRETS-73, SECRETS-6.

- Given an apply whose first step boots a Machine for minutes and whose
  last step, an add-on on that Machine, binds the empty operator Secret
  `satellite-login` with `onMissing: prompt`
- And the preview cannot observe the last step until the Machine is ready,
  so its decision waits for a planned input
- When the operator runs `bootwright apply --yes` at a terminal
- Then before the first step acts Bootwright lists `Secret/satellite-login`
  with the step that may request it and asks for its username and password
  once
- And when the last step's observer requests the login, the answer is used
  without a prompt
- Given instead that two steps bind the same Secret, Bootwright asks once
- Given instead no terminal, the apply refuses with
  `secrets.interaction-required` naming the Secret before any change
- Given instead that the observer reports the typed login as refused, only
  that step blocks with `secrets.login-refused` and names
  `operation resume`, which asks again

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `secrets.interaction-required` | blocked | SECRETS-6, SECRETS-73 | Run interactively in text mode or set the named Secret with `bootwright secret set`. For a step blocked during a run, run the `operation resume` it names at a terminal. |
| `secrets.login-refused` | blocked | SECRETS-73: the observer reports that the vendor refused the login the step received | Check the account and its permissions, then run the `operation resume` it names and type the login again, or store a working value with `bootwright secret set`. |
| `secrets.value-missing` | refused | SECRETS-28 | Run `secret set` with the saved value, then the same command. |
| `secrets.expired` | blocked | SECRETS-32 | Run `secret generate --renew`, or `secret set --expires` with a new value, then `apply`. |
| `secrets.expires-soon` | note | SECRETS-31 | Plan a renewal: `secret generate --renew` or `secret set`, then `apply`. |
| `secrets.invalid` | refused | SECRETS-8, SECRETS-9, SECRETS-70, SECRETS-14, SECRETS-20, SECRETS-61, or a field that the Secret's type does not use ([Fields](#secret)) | Remove inline values and use a keyring reference. Match the required type and reserve authorities for `issuerRef` or `authorityRefs`. Use one key pair per role. Then run `bootwright validate`. |
| `secrets.value-invalid` | refused | SECRETS-45, SECRETS-47, SECRETS-48 | Fix the value or the file as the message says, then run `secret set` again. |
| `secrets.value-unfit` | blocked | SECRETS-41, SECRETS-62: an unsafe rotation without credential overlap or a missing service review, or a stored value unsuitable for a step due to wrong length or characters, a key that does not match, an expired or CA certificate, or a certificate that does not cover an endpoint | Complete the vendor transition shown, or supply a suitable replacement. Preview `bootwright operation replan --id <operation> --dry-run` for changed pins. |
| `secrets.rebind-refused` | refused | SECRETS-71: a removal reconstructs a step whose recorded pin of a Secret that is not an access login differs from the current version. | Run `bootwright apply` with the object still declared, so that its steps record the current version, then repeat the removal. Or store the recorded version again if the endpoint still accepts it. |
| `secrets.reveal-logged` | refused | SECRETS-55 | Run `secret reveal` with `--output-file`, or ask the host's administrator to turn off output logging for Bootwright. |
| `secrets.input-logged` | refused | SECRETS-55 | Run `secret set` with `--from-file` or `catalog artifact add` with a `--from-url-file` file. For a prompt or the backup passphrase, ask the host's administrator to turn off input logging for Bootwright, or run it as root without `sudo`. |
| `secrets.keyring-unreadable` | refused | SECRETS-26 | First check that the keyring key file of this context exists and is readable by root, that the permissions of the store are unchanged, and that the disk is mounted, healthy and not full. Fix what is wrong and run the same command again. Only as a last resort, when the keyring itself is damaged, run `bootwright recovery restore --from-file <file> --replace` with the latest backup of this context: this loses every Secret version newer than that backup. |

## Fields

### Secret

A Secret declares the type and parts of one value, and how Bootwright
generates it. The fields of `spec.generate` are `initial`: a change gives the
note of a changed `initial` field and is used at the next
`secret generate --renew`. A change of `spec.type` or `spec.parts` makes the
current value count as missing (`secrets.value-missing`) until `secret set` or
`secret generate --renew` stores a value of the new type. The new version then
takes effect by the change class of each field that names the Secret.
`validate` refuses a field that the type does not use (`secrets.invalid`).

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.type` | string | yes | | live | `token`, `usernamePassword`, `caBundle`, `tlsCertificate`, `sshKeyPair`, `dockerConfigJson` or `opaque`. |
| `spec.parts` | list of strings | for `opaque` | | live | `opaque` only. One or more unique part names in Kubernetes key syntax. |
| `spec.generate` | object | no | | initial | Present: Bootwright generates the value. Absent: the operator sets it. Not allowed on `dockerConfigJson` and `opaque`. |
| `spec.generate.bytes` | integer | no | `32` | initial | `token`, `usernamePassword`. Random bytes of the token or password, 16 to 1024. |
| `spec.generate.username` | string | no | `admin` | initial | `usernamePassword`. The user name. |
| `spec.generate.authority` | boolean | no | `false` | initial | `tlsCertificate`. `true` makes a certificate authority. |
| `spec.generate.issuerRef` | string | for a `tlsCertificate` that is not an authority | | initial | `tlsCertificate`. The authority Secret that signs the certificate. |
| `spec.generate.commonName` | string | for `tlsCertificate` | | initial | `tlsCertificate`. The subject common name. |
| `spec.generate.dnsNames` | list of strings | no | | initial | `tlsCertificate`. DNS names of the certificate. |
| `spec.generate.ipAddresses` | list of strings | no | | initial | `tlsCertificate`. IP addresses of the certificate. |
| `spec.generate.validityDays` | integer | no | `3650` | initial | `tlsCertificate`. Days of validity from generation, 1 to 36500. |
| `spec.generate.authorityRefs` | list of strings | for `caBundle` | | initial | `caBundle`. The authority Secrets whose certificates the bundle holds. |
| `spec.generate.keyType` | string | no | `ed25519` | initial | `sshKeyPair`. `ed25519`, `rsa`, `ecdsaP256`, `ecdsaP384` or `ecdsaP521`. |
| `spec.generate.comment` | string | no | | initial | `sshKeyPair`. The comment of the public key. One line, no quote and no backslash. |
