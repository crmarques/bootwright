# Secrets

- **Area:** `secrets` (rules `SECRETS-n`, codes `secrets.*`)
- **Owns:** The `Secret` object, where its value comes from, the keyring, redaction, the
  `secret` commands
- **Related:** [trust](trust.md), [calls](../core/calls.md),
  [add-ons](../gitops/addons.md), [context](../lifecycle/context.md)

## Model

A `Secret` object says that a value exists, of which type it is and how it is made. It
never holds the value. The values are in the **keyring** of the context.

| A value comes from | When |
| --- | --- |
| The operator | `secret set`, before the `apply` that needs it |
| Bootwright | The object has `generate`: at the start of `apply`, or before with `secret generate` |
| A product | A call gives it, for example the login of a new server. Then the implementation or the add-on says so in `produces` or `outputs`. |

Each Secret has one value. A new one replaces it.

### Types and parts

A value consists of named **parts**.

| Type | Parts | Secret | Kubernetes type when it is placed in a cluster |
| --- | --- | --- | --- |
| `token` | `token` | all | `Opaque` |
| `usernamePassword` | `username`, `password` | `password` | `kubernetes.io/basic-auth` |
| `caBundle` | `ca.crt` | none | `Opaque` |
| `tlsCertificate` | `tls.crt`, `tls.key`, optional `ca.crt` | `tls.key` | `kubernetes.io/tls` |
| `sshKeyPair` | `ssh-privatekey`, `ssh-publickey` | `ssh-privatekey` | `kubernetes.io/ssh-auth` |
| `dockerConfigJson` | `.dockerconfigjson` | all | `kubernetes.io/dockerconfigjson` |
| `opaque` | those of `spec.parts` | all | `Opaque` |

The parts that are not secret are kept in the keyring too, but they can be shown.

### Names in the keyring

| Value | Name |
| --- | --- |
| Of a declared Secret | `Secret/<name>` |
| That a call gives, with `into` in `produces` | The declared Secret that this field of the object names |
| That a call gives, without `into` | `<unit>/<output>`, for example `KubernetesCluster/hub/kubeconfig` |
| That a program step of an add-on gives | `<binding>@<target>/<step>/<output>` |

### The keyring

Two files in the context folder, for `root` only, with mode `0600`:

| File | Holds |
| --- | --- |
| `key` | 32 random bytes |
| `keyring` | A JSON map from name to type, source, dates and parts, encrypted with this key: AES-256-GCM, a random nonce in front, the id of the context as additional data |

This protects a copy of the file `keyring`. It does not protect from `root` on the
controller, and not a copy of the whole folder. An `export` is encrypted with a
passphrase instead ([context](../lifecycle/context.md#export-and-import)).

## Rules

### Where a value may be

- **SECRETS-1** A secret value MUST NOT appear in a file of the input repository, a
  record, a log, a plan or any output, except the output of `secret reveal`.
- **SECRETS-2** Bootwright MUST NOT write a digest of a secret value anywhere outside
  the keyring.
- **SECRETS-75** Bootwright MUST refuse a private key block, a `Secret` or
  `SealedSecret` manifest and a Kustomize `secretGenerator` in the files that it reads
  from `gitops-repos/` and `addons/`, and in what it pushes (`secrets.in-git`).
- **SECRETS-12** Before Bootwright shows or stores what a call printed, it MUST replace
  each secret value that this call got or gave by `***`. This includes each line of a
  value with several lines, its base64 form, its form in a JSON text, and a value that
  arrives in two pieces. A password or a token counts always, another value from 8
  characters.
- **SECRETS-111** A call MUST get only the Secrets that its own object, the inputs of
  its add-on or the objects that it names refer to, each part as one private file
  (CALLS-13). It never gets the key of an authority that signed one of them. A secret
  output of an earlier call comes back only while its value is the one that the unit gave,
  not one that an operator set since. Only the kubeconfig of a cluster is always the
  present one, and in `read` and `project` also the read login of a `GitRepository`,
  because engines use it (SECRETS-117).

### Which Secret fits

- **SECRETS-20** A Secret with `generate.authority: true` can sign for every name.
  `validate` MUST refuse it in every field and input except `generate.issuerRef` and
  `generate.authorityRefs` (`input.invalid`). So its key never leaves the keyring. Only
  SECRETS-120 has an exception.
- **SECRETS-120** Some products sign certificates themselves. For them, `authority: true`
  together with `issuerRef` makes an **intermediate authority**: another key, which the
  first one signed. `validate` MUST take it only in an input of an add-on that asks for an
  authority (`bindings.invalid`), and there no generated certificate that is none.
- **SECRETS-14** `validate` MUST refuse an `issuerRef` or `authorityRefs` that names a
  Secret without `generate.authority: true`, or an intermediate authority, and an
  `issuerRef` whose Secret has the same `commonName`: programs would take the certificate
  for one that signed itself (`input.invalid`).
- **SECRETS-7** Bootwright MUST NOT leave the default login of a vendor on a thing that
  it installs.

### Generated values

- **SECRETS-27** `apply` MUST generate each value that a unit of this command needs,
  that has `generate` and that the keyring does not hold: after the consent, before the
  first unit. A value that exists is never replaced.
- **SECRETS-17** When a certificate or a bundle needs an authority that has no value,
  Bootwright MUST generate the authority first.
- **SECRETS-10** A generated token or password MUST be `generate.bytes` random bytes,
  written as base64url without padding.
- **SECRETS-11** An authority MUST have an RSA key of 2048 bits that may sign certificates.
  Hardware controllers accept this type. Without `issuerRef`, it signs itself. An
  intermediate one is signed by the authority of `issuerRef`, and MUST NOT be able to sign
  another authority. Bootwright MUST NOT use an authority that an operator set for what this
  one may not sign.
- **SECRETS-112** Any other generated certificate MUST be signed by the authority of
  `issuerRef`, with an RSA key of 2048 bits of its own, for servers and clients. Its `ca.crt`
  is the certificate of the authority.
- **SECRETS-15** A generated `caBundle` MUST hold the certificates of its
  `authorityRefs`, in their order.
- **SECRETS-16** A generated certificate MUST hold only the names and addresses of
  `commonName`, `dnsNames` and `ipAddresses`. Bootwright adds none by itself.
- **SECRETS-72** The validity of a generated certificate MUST start 24 hours before its
  generation, so that a machine with a slow clock accepts it. It never ends after its
  authority.
- **SECRETS-19** A generated `sshKeyPair` MUST have the declared `keyType` and
  `comment`, the private key in the OpenSSH format, without a passphrase.

### Values that a product gives

- **SECRETS-113** Bootwright MUST store a secret output under its name of [the table
  above](#names-in-the-keyring) before the unit goes on (CALLS-17).
- **SECRETS-114** An output MUST NOT replace a value that the operator set or that
  Bootwright generated. `plan`, `apply` and `runbook` refuse before the first effect
  when a unit would give a value that is there already (`secrets.value-invalid`). A unit
  that is only connected again is not refused: the value stays, and a note names it.
  `validate` refuses `generate` on a Secret that a `produces.into` fills, and one Secret
  that two objects fill (`input.invalid`).
- **SECRETS-115** After the removal of a unit, Bootwright MUST delete the values that
  this unit gave, also one that the operator has replaced since.

### Missing and old values

- **SECRETS-28** `plan` and `apply` MUST report every value that a unit of this command
  needs, that the keyring lacks and that nothing generates or gives, all together and
  before the first effect (`secrets.value-missing`). The message names each Secret, its
  missing parts, and what needs it.
- **SECRETS-116** When a value comes from a unit that is built in this command, it is
  not missing. `plan` names that unit.
- **SECRETS-30** The end date of a value with certificates MUST be the earliest end of
  them. A login has the end that its product reports. `status` and `secret list` show it
  (CONTEXT-19).
- **SECRETS-32** When a value of a unit that would be built has passed its end date,
  `apply` MUST refuse before the first effect (`secrets.expired`).

### The keyring

- **SECRETS-22** Bootwright MUST write the keyring only as described
  [above](#the-keyring), as a new file that replaces the old one at once. A failed write
  leaves the old one.
- **SECRETS-26** When the keyring or its key is missing, cannot be opened, or belongs to
  another context, Bootwright MUST stop every command that needs a value
  (`secrets.keyring-unreadable`). It never starts a new keyring by itself.

### The commands

- **SECRETS-46** `secret set` MUST read a value from the file of `--from-file`, from
  standard input, or from the terminal without showing it. It removes nothing from the
  value, except the last line break of a token, a password or a user name, and text
  between certificates.
- **SECRETS-48** `secret set` MUST take one or more pairs of `--part` and `--from-file`.
  `--part` can be left out when the type has a single part. Parts that are not given
  keep their value. A given `ssh-privatekey` alone also gives the public key.
- **SECRETS-45** `secret set` MUST store a value only as a whole, and refuse one that
  does not fit (`secrets.value-invalid`): a missing or unknown part, a certificate or
  key that cannot be read, a certificate or public key of another private key, a key
  with a passphrase, an RSA key below 2048 bits, a `.dockerconfigjson` that is no JSON.
- **SECRETS-117** `secret set` MUST refuse a name that no input file declares and that
  no unit gave (`input.unknown-reference`). It MUST also refuse a value that a unit of
  the input gives, until this unit is built (`secrets.value-invalid`): `apply` would
  refuse then (SECRETS-114). It does not refuse an optional output, such as the token of
  a Git server, nor a new value in place of one that somebody else gave. It MUST say
  which finished units use the value: they are not changed. Bootwright uses the new value
  at its next contact. With `--from-runbook`, which only the pages of a runbook use, the
  name MUST be one that a unit of the input gives. The value is then one of this unit,
  and replaces no other one than its own (SECRETS-114).
- **SECRETS-118** `secret generate` MUST generate every missing value that has
  `generate`, or only that of `--name`. It never replaces one.
- **SECRETS-119** `secret list` MUST show per value its name, type, source, end date and
  whether it is there, missing, given later by a unit, or used by nothing. It shows no
  value.
- **SECRETS-51** `secret reveal` MUST print exactly one part, byte for byte, to standard
  output. `--part` can be left out when the type has a single part. `sudo` already
  writes who asked for it into the log of the system.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `secrets.value-missing` | SECRETS-28 | Run `bootwright secret set --name <name>` for each named Secret. |
| `secrets.value-invalid` | SECRETS-45, SECRETS-114, SECRETS-117 | Correct the named part, or do what the message says. The keyring was not changed. |
| `secrets.expired` | SECRETS-32 | Get a new value and store it with `secret set`. |
| `secrets.keyring-unreadable` | SECRETS-26 | Copy the folder of the context to a safe place first. Then look for the last export and its date: import it after `context delete --abandon`. Without an export, keep everything and ask for help. |
| `secrets.in-git` | SECRETS-75 | Take the value out of the named file. When it was committed, it is known: replace it at its source. |
