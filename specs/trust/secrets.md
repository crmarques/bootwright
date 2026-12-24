# Secrets

- **Area:** `secrets` (rules `SECRETS-n`, codes `secrets.*`)
- **Owns:** `Secret` types and parts, generation, the keyring, values in an
  operation, expiry, placed Secrets and the `secret` commands
- **Related:** [rotation](rotation.md), [trust](trust.md),
  [access](access.md), [packages](../gitops/packages.md),
  [git](../gitops/git.md)

## Model

A `Secret` object lives in `blueprint`, usually under `secrets/<topic>.yaml`.
Secrets are the one kind that may share a file. The object declares a type
and, when Bootwright makes the value, a `generate` block. The value lives only
in the keyring of the context.

| Concept | Meaning |
| --- | --- |
| type | One of seven, always declared, never guessed. It fixes the named parts. |
| keyring | The encrypted store of values of one context. |
| version | One stored value of a Secret. A new value is a new version. |
| authority | A generated `tlsCertificate` Secret that signs other certificates. |
| bundle | A generated `caBundle` Secret with the public certificates of named authorities. |
| produced value | A credential that a step creates, kept in the keyring under its object, or in the Secret that `into` names. |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. |

### Types and parts

| Type | Parts | Generated as | Kubernetes type when placed |
| --- | --- | --- | --- |
| `token` | `token` | random token | `Opaque` |
| `usernamePassword` | `username`, `password` | user name and random password | `kubernetes.io/basic-auth` |
| `caBundle` | `ca.crt` | bundle of authorities | `Opaque` |
| `tlsCertificate` | `tls.crt`, `tls.key`, optional `ca.crt` | authority, or certificate signed by an authority | `kubernetes.io/tls` |
| `sshKeyPair` | `ssh-privatekey`, `ssh-publickey` | key pair | `kubernetes.io/ssh-auth` |
| `dockerConfigJson` | `.dockerconfigjson` | not generated | `kubernetes.io/dockerconfigjson` |
| `opaque` | the parts in `spec.parts` | not generated | `Opaque` |

### Produced values

| Object | Produced values (parts) | Made by |
| --- | --- | --- |
| Managed `KubernetesCluster` | `kubeconfig`, and what its implementation declares | the implementation |
| Another managed object | what its implementation declares | the implementation |
| `Machine` with `os.install` | `ssh-host-keys` | Bootwright, for the installer ([os](../infra/os.md)) |
| Managed `GitServer` | the read and the write grant of the controller | the server, after [enrollment](../gitops/git.md) |
| Target of an add-on run | a typed secret result, keyed by run identity, target generation, step, output and version | the package's playbook ([packages](../gitops/packages.md)) |

Each part is stated once, by the owner of the step, with two marks. `pinned`:
an operation reserves its version before any consumer runs. `settable`:
`secret set --of` accepts it, or `--name` when it fills a Secret (SECRETS-97).
Every pinned part is settable.

## Rules

### Values stay secret

- **SECRETS-1** Bootwright MUST NOT let a secret value appear in a Git
  repository, a record, a log, a plan or any output, except the output of
  `secret reveal`.
- **SECRETS-2** Bootwright MUST NOT write a digest of a secret value
  anywhere outside the keyring.
- **SECRETS-3** Bootwright MUST give a secret value to a vendor tool, a
  playbook or a program only through a channel of this table. It MUST NOT put
  it in a process argument or an environment variable.

  | Channel | Limit |
  | --- | --- |
  | Standard input or an open file descriptor | |
  | A private file | Removed when the tool ends. |
  | A file under a random path on the artifact server | Only for the installer of a machine. Over verified TLS, or unverified where a hardware controller fetches boot media under the declared exception of MACHINES-76. Removed when the install ends ([os](../infra/os.md)). |

- **SECRETS-4** Bootwright MUST give a step only the Secrets that the step's
  own fields or bound step inputs name (PROTOCOL-15 says whose fields count),
  for the declared operation, target and lifetime. For verification, a retry,
  an update that refreshes them or `undo`, the step may read its own recorded
  outputs as [private files](../gitops/packages.md). A host selector alone
  grants no credential.
- **SECRETS-5** If a Secret has no value in the keyring, Bootwright MUST NOT
  take one from another context, a file or the environment of the process.
- **SECRETS-61** No part of a Secret may enter Git, also not a user name, a
  public key or a certificate. Git may hold declarations, references and
  generation settings that are not secret. Bootwright MUST NOT copy a value
  into a template, an overlay, a patch or an encrypted manifest. A value
  that must last stays in the keyring (DEC-87).
- **SECRETS-75** Before it writes Git objects, accepts a commit or publishes
  it, Bootwright MUST check the content and refuse private key blocks that it
  recognizes, `Secret` and `SealedSecret` manifests, and Kustomize secret
  generators (`secrets.invalid`). A person still reviews free text and
  external history ([package inputs](../gitops/packages.md)).

### Declared credentials

- **SECRETS-6** Bootwright MUST take every credential that can be chosen
  before an install from a declared Secret, for example the first login of a
  dashboard or the management token of a Git server. A login that an operator
  types to authorize one invocation is not such a credential: SECRETS-76
  governs it.
- **SECRETS-76** For a Machine authorization input with `onMissing: prompt`,
  Bootwright MUST first use the pinned version of its bound Secret. Without a
  value it asks during the preview only after the observer requests that
  input (PACKAGES-19), and before the first effect under SECRETS-73. A missing
  reference, an invalid or expired stored value or a lost pin never permits a
  prompt. Any other consumer stays strict (SECRETS-28).
- **SECRETS-77** For an input of SECRETS-76, only `preflight --observe`, and
  `apply` with its preview, and `operation resume`, may prompt, in text mode at
  a terminal, also with `--yes`. Any other command that needs such a login MUST
  block with `secrets.interaction-required`.
- **SECRETS-78** Bootwright MUST hide each prompt and show one at a time. It
  shares an answer only within the invocation, and only between authorized
  consumers of that same Secret. It MUST NOT save an answer to the keyring,
  the plan, the history, output or a log, and clears its buffers on exit. A
  resume asks again if a login is still needed.
- **SECRETS-73** After acceptance and before the first effect of `apply` or
  `operation resume`, Bootwright MUST ask for every login that a step still to
  run may request (DEC-148):

  | Point | Condition |
  | --- | --- |
  | Which logins | Each authorization input of SECRETS-76 of a step whose decision is not `unchanged`, whose Secret has no pinned value and that no earlier answer covers. This includes a step whose observation waits for a planned input. |
  | Order | First list each Secret once, with the steps and inputs that may request it. Then ask once per Secret, in name order. |
  | No terminal, or no answer | Refuse with `secrets.interaction-required` before any change, and name the Secrets. |

- **SECRETS-79** After the point of SECRETS-73, and after an acceptance that
  needs no login, Bootwright MUST NOT prompt in the invocation, for a login or
  for any other input. A request that no answer covers blocks only that step
  (`secrets.interaction-required`).
- **SECRETS-80** When the observer reports that a login was refused
  (PACKAGES-19), Bootwright MUST block the step with `secrets.login-refused`,
  forget the login and send it to no other consumer. Each other step that
  would send it blocks in the same way. This code and that of SECRETS-79 name
  `operation resume`, which asks again.
- **SECRETS-7** Bootwright MUST NOT leave a vendor's default login in place
  on a thing that it installs.
- **SECRETS-8** `validate` MUST refuse a field or a binding input that names
  a Secret of a type that the field or the input does not accept
  (`secrets.invalid`).
- **SECRETS-9** `validate` MUST refuse (`secrets.invalid`) one `sshKeyPair`
  Secret in two roles that must differ. The message names both roles and
  objects, never a key (DEC-130).

  | Role | Field | Must differ from |
  | --- | --- | --- |
  | Machine key | `os.install` or `access.ssh` of a Machine | every cluster key. Several Machines MAY name one Secret, or hold one key in Secrets of their own. |
  | Cluster key | each `sshKeyPair` field of a cluster kind | every Machine key, and the key of every other cluster, also in one Environment. No field allows sharing. |

- **SECRETS-70** Before it builds a plan, `apply`, `apply --dry-run`, `diff`
  and `preflight` MUST compare the public keys of each pair that SECRETS-9
  separates, where the keyring holds both values. One key under two Secrets
  is refused (`secrets.invalid`); the message names both roles, objects and
  Secrets, never the key. The public key is derived from the private part when
  only that is stored. A Secret without a value or with an unreadable key is
  left to its step (SECRETS-28). A generated key is compared at the next plan.

### Generation

Bootwright uses the controller's cryptographic random source. It never
generates a server credential. The management token of a managed Git server
comes from [enrollment](../gitops/git.md), and other credentials from the
[step that fills them](rotation.md#a-secret-that-a-step-fills). Their Secrets
have no `generate`.

- **SECRETS-10** Bootwright MUST make a token or a password from
  `spec.generate.bytes` random bytes, encoded as base64url without padding.
- **SECRETS-11** Where `spec.generate.authority` is `true`, Bootwright MUST
  make a self-signed certificate authority with an ECDSA P-256 key and store
  it as `tls.crt` and `tls.key`.
- **SECRETS-12** Where `spec.generate.issuerRef` is declared, Bootwright MUST
  make an ECDSA P-256 key and a certificate that the named authority signs,
  and store the certificate of the authority as the `ca.crt` part.
- **SECRETS-14** `validate` MUST refuse an `issuerRef` or an `authorityRefs`
  entry that names a Secret without `generate.authority: true`, and an
  authority that declares `issuerRef` (`secrets.invalid`).
- **SECRETS-15** Where `spec.generate.authorityRefs` is declared, Bootwright
  MUST store in `ca.crt` the certificates of the named authorities, in the
  declared order.
- **SECRETS-16** Bootwright MUST put in a generated certificate only the
  names that `commonName`, `dnsNames` and `ipAddresses` declare. It never
  derives a name from the objects that use the certificate.
- **SECRETS-72** Bootwright MUST start the validity of a generated certificate
  24 hours before its generation, and of a signed one no earlier than its
  authority. `validityDays` still counts from the generation. A verifier with
  a slow clock, such as a hardware controller that fetches boot media, then
  accepts a certificate that is minutes old.
- **SECRETS-17** When Bootwright generates a signed certificate or a bundle
  whose authority has no value, it MUST generate the authority first, in the
  same command.
- **SECRETS-19** Where an `sshKeyPair` is generated, Bootwright MUST make a
  key pair of `spec.generate.keyType` and store the public key in OpenSSH
  format with the declared comment.
- **SECRETS-81** A change of `spec.generate` MUST only give the note of a
  changed `initial` field; the next `secret generate --renew` uses it. After a
  change of `spec.type` or `spec.parts` the current value counts as missing
  (`secrets.value-missing`) until `secret set` or `secret generate --renew`
  stores one that fits. `validate` refuses a field that the type does not use
  (`secrets.invalid`).

### Authorities stay on the controller

- **SECRETS-20** `validate` MUST refuse an authority Secret as the value of
  a field of an object or of a binding input, except `generate.issuerRef` and
  `generate.authorityRefs` of another Secret (`secrets.invalid`). A step gets
  the bundle, or a certificate that the authority signed.
- **SECRETS-21** Bootwright MUST NOT place the private key of an authority,
  or an administrator kubeconfig, in any cluster.

### The keyring

`context init` creates the keyring. The keyring and the key that opens it stay
on the controller; `recovery backup` carries them
([recovery](../lifecycle/recovery.md)).

- **SECRETS-22** Bootwright MUST keep every stored value encrypted and
  authenticated, in the keyring of its own context only, under a random
  version id that is not derived from the value.
- **SECRETS-24** A failed write to the keyring MUST leave the previous version
  current.
- **SECRETS-25** Bootwright MUST keep each version that a running or
  continuable operation, an unfinished rotation or an active consumer
  references. That never makes expired or revoked access valid again.
- **SECRETS-26** If the keyring cannot be opened or fails its
  authentication, Bootwright MUST refuse every command that reads it
  (`secrets.keyring-unreadable`). It reads the keyring and its key only from
  root-owned regular files with one link and mode `0600`, inside the private
  context folder, through a path without a symbolic link.

### Values in an operation

- **SECRETS-27** When a plan needs a Secret with `spec.generate` that has no
  value, and no record names a version of it, Bootwright MUST generate the
  value in that operation and pin the version before its first use. The plan
  shows only the name and the generation.
- **SECRETS-28** If a plan needs a stored Secret value that is missing, and
  neither SECRETS-27, a planned enrollment of a Git server (GIT-69) nor a
  planned step that fills it (SECRETS-97) gives it, Bootwright MUST refuse the
  command before any change (`secrets.value-missing`).
- **SECRETS-71** An **access login** is a `usernamePassword` Secret without
  `spec.generate` that a step's object names only as the login of an endpoint
  that the object declares apart from the Secret. The step presents it only to
  authenticate. Its definition marks such a field with `x-login`, for example
  `bmc.credentialsRef` of a `BareMetalHost` or of the defaults of its provider,
  and a login in the `config` of a provider. The login of a provider with
  `emulated: true` is none: its step writes it into the endpoint. `secret set`
  MUST accept a new version of an access login of an unfinished operation. It
  keeps the pinned version (SECRETS-25) and changes no pin.
- **SECRETS-82** `secret set` MUST also accept a new version of any other
  Secret that an unfinished operation or an unresolved attempt pins, and keep
  the pinned one. So a wrong value never blocks its own repair.
- **SECRETS-83** Each `apply` and `destroy` pins the newest version of each
  Secret that it needs. `operation resume` MUST use the pins of its operation.
  It may present a newer version of an access login only through the accepted
  rebind of APPLY-26. A removal follows [rotation](rotation.md).

A new version counts as a change of the field that names the Secret
([plan](../lifecycle/plan.md)): only a note where that field is `initial`.

### Expiry

- **SECRETS-29** Bootwright MUST record an expiry date with a stored value
  when `secret set --expires` gives one, or when the step that registered the
  value in a product reports one.
- **SECRETS-30** When a stored value holds a certificate, Bootwright MUST
  record as its expiry date the earliest end of validity in its parts, and
  always enforce that date.
- **SECRETS-31** When a plan reads a value that expires within 30 days,
  Bootwright MUST give the note `secrets.expires-soon` in that plan, as a
  note about a condition of the operation ([preview](../lifecycle/preview.md)).
- **SECRETS-32** If a step needs a value whose expiry date has passed,
  Bootwright MUST block the object of that step (`secrets.expired`).
- **SECRETS-86** `secret list` MUST report the same expiry window for current
  declared and produced values, apart from their use and availability. An
  unknown expiry never means "not expired". An update of one part keeps the
  previous expiry date unless the operator gives a new one.

### Life of a produced value

- **SECRETS-33** Bootwright MUST remove produced values from the keyring
  only after an authorized removal or `forget`, and after all dependents
  released them (SECRETS-25). Retain and detach never revoke a credential.
- **SECRETS-34** When a step makes a produced value again, Bootwright MUST
  store it as a new version of that produced value.

A produced value is in the keyring before its step is `done`
([plan](../lifecycle/plan.md)). `secret set --of <Kind>/<name>` stores one
that the operator saved, for example an administrator kubeconfig that is newer
than the restored backup.

### Placed Secrets

- **SECRETS-35** Bootwright MUST write a Kubernetes Secret only for a declared
  `placeSecrets` step, a repository grant of the
  [engine](../gitops/engine.md), or a verified rotation of a credentials Secret
  that the cluster's vendor owns. For that rotation it proves the cluster, the
  endpoint and the identity of the existing Secret, and updates only the
  selected credential.
- **SECRETS-87** Bootwright MUST limit each placement to the declared cluster
  and namespace, and give access only to the workloads and service accounts
  that consume it. A Git reader needs no access to the keyring. Outputs of an
  installer stay under their own authority.
- **SECRETS-36** When a `placeSecrets` step places a Secret, Bootwright MUST
  give it its owner mark and the Kubernetes type of its Secret type
  ([Model](#types-and-parts)). A secret output of a step is placed as `Opaque`.
  The keys are the part names, except the one key that `placeSecrets[].key`
  names for a value with one part.
- **SECRETS-39** For an active placement that it owns, Bootwright MUST write
  the pinned value only when the Secret is proved absent or its version change
  is authorized. It proves the cluster and the Secret before it replaces one,
  and never overwrites a foreign, detached or transferred credential.

A new placement is a `trust` effect.

### The `secret` commands

- **SECRETS-45** `secret set` MUST refuse a value that does not fit the type
  (`secrets.value-invalid`): a missing part; a certificate or key that does
  not parse; a certificate or an SSH public key that does not match its private
  key; an encrypted private key; an RSA key shorter than 2048 bits for TLS or
  3072 bits for SSH; a `.dockerconfigjson` that is not JSON.
- **SECRETS-46** `secret set` MUST read a value only from standard input or
  from the file that `--from-file` names. It refuses one that is not a regular
  file readable only by its owner (`secrets.value-invalid`).
- **SECRETS-48** `secret set` MUST take several parts at once, each as `--part
  <part>` followed by its `--from-file <file>`. It combines them with the
  other parts of the current version and checks the whole under SECRETS-45
  before it stores one new version. Without a complete version, all parts are
  given together; only `ssh-publickey` may be missing: Bootwright derives it. A new
  `ssh-privatekey` alone replaces the pair.
  A failed update leaves the current version unchanged.
- **SECRETS-51** `secret reveal` MUST reveal exactly one part of the current
  version of a Secret or a produced value, and log the reveal without the
  value. `--output-file` makes a file of mode `0600`. Without a value it
  refuses (`secrets.value-missing`).
- **SECRETS-54** In document mode, `secret reveal` MUST put the part in
  `result.content` and its encoding in `result.encoding`: `utf-8` when the
  bytes are valid UTF-8, otherwise `base64`.
- **SECRETS-55** Under `sudo`, Bootwright MUST read the sudo policy of the
  invoking account (`sudo -n -ll -U <account>`, at most 2 seconds and 64 KiB)
  before it reads a secret from the terminal or standard input, or writes one
  to standard output. It refuses as this table says. The options count in a
  matching or command-specific Defaults entry and in a rule's options. A
  negated option sets nothing. A policy without them MUST NOT cause a refusal.

  | The policy sets, or sudo does not list it | Refused | Code |
  | --- | --- | --- |
  | `log_input`, `log_ttyin` or `log_stdin` | Before reading: the hidden prompts of `machine enroll` and of add-on authorization, the backup passphrase, `secret set` from standard input, and `catalog artifact add --from-url-file -`. | `secrets.input-logged` |
  | `log_output`, `log_ttyout` or `log_stdout` | `secret reveal` without `--output-file`. | `secrets.reveal-logged` |

- **SECRETS-56** `secret delete` MUST refuse while a record or
  SECRETS-25 protects a version of the Secret (`destroy.in-use`).
- **SECRETS-57** `secret rekey` MUST encrypt the whole keyring under a
  new key, so that the old key no longer opens it.

`secret list` shows the availability of each declaration as `present`,
`missing`, `waiting` (for enrollment or its step) or `unused` (no reference).
`--produced` lists by object. `secret describe` reports versions, expiry and
direct consumers.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `secrets.interaction-required` | blocked | SECRETS-73, SECRETS-77, SECRETS-79 | Run interactively in text mode or set the named Secret with `bootwright secret set`. For a step blocked during a run, run the `operation resume` it names at a terminal. |
| `secrets.login-refused` | blocked | SECRETS-80: the observer reports that the vendor refused the login the step received | Check the account and its permissions, then run the `operation resume` it names and type the login again, or store a working value with `bootwright secret set`. |
| `secrets.value-missing` | refused | SECRETS-28, SECRETS-51, SECRETS-81 | Run `secret set` with the saved value, and try again. |
| `secrets.expired` | blocked | SECRETS-32 | Run `secret generate --renew`, or `secret set --expires` with a new value, then `apply`. |
| `secrets.expires-soon` | note | SECRETS-31 | Plan a renewal: `secret generate --renew` or `secret set`, then `apply`. |
| `secrets.invalid` | refused | SECRETS-8, SECRETS-9, SECRETS-14, SECRETS-20, SECRETS-70, SECRETS-75, SECRETS-81, SECRETS-97 | Remove inline values and use a keyring reference. Match the required type and reserve authorities for `issuerRef` or `authorityRefs`. Use one key pair per role. Then run `bootwright validate`. |
| `secrets.value-invalid` | refused | SECRETS-45, SECRETS-46, SECRETS-48 | Fix the value or the file as the message says, then run `secret set` again. |
| `secrets.value-unfit` | blocked | SECRETS-41, SECRETS-62: a rotation whose credential overlap is neither proved nor confirmed. Or a stored value does not suit a step: wrong length or characters, a key that does not match, an expired or CA certificate, or a certificate that does not cover an endpoint. | Complete the vendor transition shown, or supply a suitable replacement. Then preview `bootwright apply --dry-run`. |
| `secrets.rebind-refused` | refused | SECRETS-85: a removal must read a Secret whose recorded version the keyring no longer has. | Restore the keyring from a backup that has it. Or store the value again if the endpoint still accepts it, run `bootwright apply` with the object still declared, then repeat the removal. |
| `secrets.reveal-logged` | refused | SECRETS-55 | Run `secret reveal` with `--output-file`, or ask the host's administrator to turn off output logging for Bootwright. |
| `secrets.input-logged` | refused | SECRETS-55 | Run `secret set` with `--from-file` or `catalog artifact add` with a `--from-url-file` file. For a prompt or the backup passphrase, ask the host's administrator to turn off input logging for Bootwright, or run it as root without `sudo`. |
| `secrets.keyring-unreadable` | refused | SECRETS-26 | Check that the keyring key file of this context exists and is readable by root, that the permissions of the store are unchanged, and that the disk is mounted, healthy and not full. Fix it and run the command again. Only when the keyring itself is damaged, run `bootwright recovery restore --from-file <file> --replace` with the latest backup: this loses every Secret version newer than that backup. Without one, only `context delete --abandon` is left. |

## Kinds

- [Secret](../../apis/core/Secret.yaml): the type and parts of one value, and
  how Bootwright generates it.
