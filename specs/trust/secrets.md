# Secrets

This file governs the `Secret` kind and the values behind it: the types and
their parts, how Bootwright generates a value, the keyring, versions and
expiry, produced values, and the Secrets that Bootwright places in a cluster.
It also owns the `secret` commands. A `Secret` object never holds a value. It
says only that a value exists and what shape the value has.

- **Area:** `secrets` (rules `SECRETS-n`, codes `secrets.*`)
- **Owns:** the Secret types and parts, public parts, `spec.generate`
  (authorities, signed certificates, bundles), the keyring, versions, expiry,
  produced values, placed Secrets, rotation, the `secret` commands
- **Related:** [trust](trust.md), [access](access.md),
  [objects](../api/objects.md), [plan](../lifecycle/plan.md),
  [apply](../lifecycle/apply.md), [safety](../lifecycle/safety.md),
  [state](../lifecycle/state.md), [packages](../gitops/packages.md),
  [engine](../gitops/engine.md)

## Scope

- The registration of RHEL machines (`Entitlement`): [os](../base/os.md).
- TLS verification of sources, SSH host keys and `machine trust`:
  [trust](trust.md).
- Sessions, `machine enroll`, `cluster oc` and Bootwright's identity on a
  cluster: [access](access.md).
- The `placeSecrets` step, the secret inputs of a binding, and how a playbook
  gets a value: [packages](../gitops/packages.md) and
  [bindings](../gitops/bindings.md).
- The engine's Git credential: [engine](../gitops/engine.md).
- Which produced values an install makes: [openshift](../base/openshift.md)
  and [ceph](../base/ceph.md).
- How a new Secret version enters the request of a step, when a produced
  value is stored, notes, and the change classes:
  [plan](../lifecycle/plan.md) and [objects](../api/objects.md).
- The backup and restore of the keyring: [state](../lifecycle/state.md).
- The classes of sensitive effects, the acceptance id and holds:
  [safety](../lifecycle/safety.md).

## Model

A `Secret` object lives in `foundation`, usually under `secrets/<topic>.yaml`.
Secrets are the one kind that may share a file. The object declares a type
and, when Bootwright makes the value, a `generate` block. The value lives only
in the keyring of the context.

| Concept | Meaning |
| --- | --- |
| type | One of seven. It fixes the parts. It is always declared, never guessed. |
| part | One named value of a Secret, for example `password`. |
| public part | A part that may be shown and written to Git: `ca.crt`, `tls.crt`, `ssh-publickey`, `username`. Every other part is a secret value. Rests on DEC-87. |
| keyring | The encrypted store of values of one context. |
| version | One stored value of a Secret, with a random version id. A new value is a new version. |
| authority | A generated `tlsCertificate` Secret that signs other certificates. |
| bundle | A generated `caBundle` Secret with the public certificates of named authorities. |
| produced value | A credential that a vendor tool creates, kept in the keyring under its object. |
| placed Secret | A Kubernetes Secret that Bootwright writes into a cluster from the keyring. |

Types and parts:

| Type | Parts | Public parts | Generated as | Kubernetes type when placed |
| --- | --- | --- | --- | --- |
| `token` | `token` | none | random token | `Opaque` |
| `usernamePassword` | `username`, `password` | `username` | user name and random password | `kubernetes.io/basic-auth` |
| `caBundle` | `ca.crt` | `ca.crt` | bundle of authorities | `Opaque` |
| `tlsCertificate` | `tls.crt`, `tls.key`, optional `ca.crt` | `tls.crt`, `ca.crt` | authority, or certificate signed by an authority | `kubernetes.io/tls` |
| `sshKeyPair` | `ssh-privatekey`, `ssh-publickey` | `ssh-publickey` | key pair | `kubernetes.io/ssh-auth` |
| `dockerConfigJson` | `.dockerconfigjson` | none | not generated | `kubernetes.io/dockerconfigjson` |
| `opaque` | the parts in `spec.parts` | none | not generated | `Opaque` |

The example platform signs its certificates with one authority. Steps get
the bundle, never the authority. The GitLab server gets a certificate that
the authority signed:

```yaml
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: internal-ca
spec:
  type: tlsCertificate
  generate:
    authority: true
    commonName: cloud-platform internal CA
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: internal-ca-bundle
spec:
  type: caBundle
  generate:
    authorityRefs:
      - internal-ca
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: gitlab-tls
spec:
  type: tlsCertificate
  generate:
    issuerRef: internal-ca
    commonName: git.example.test
    dnsNames:
      - git.example.test
```

The `git-server` binding names `gitlab-tls` and `internal-ca-bundle` as
inputs. Only the two other Secrets name `internal-ca`.

Produced values, by kind of object:

| Object | Produced values (parts) | Made by | Owner of the detail |
| --- | --- | --- | --- |
| `OpenShiftCluster` | `kubeconfig`, `kubeadmin-password` | the agent-based installer | [openshift](../base/openshift.md) |
| `OpenShiftCluster` | `installer-state` | the vendor's installer | [openshift](../base/openshift.md) |
| `CephCluster` | `admin-keyring`, `admin-config` | `cephadm bootstrap` | [ceph](../base/ceph.md) |
| `CephClient` | `key` | Ceph (`ceph auth add`) | [ceph-resources](../base/ceph-resources.md) |
| `Machine` that Bootwright installs | `ssh-host-keys` | Bootwright, for the installer | [os](../base/os.md) |
| target of an add-on run | `<binding>.<output>`: a secret output of a playbook step | the package's playbook | [packages](../gitops/packages.md) |

## Rules

### Values stay secret

- **SECRETS-1** Bootwright MUST NOT let a secret value appear in a Git
  repository, a record, a log, a plan or any output, except the output of
  `secret show`.
- **SECRETS-2** Bootwright MUST NOT write a digest of a secret value
  anywhere outside the keyring.
- **SECRETS-3** Bootwright MUST give a secret value to a vendor tool or a
  playbook only through standard input, an open file descriptor, a private
  file that it removes when the tool ends, or, for the installer of a
  machine, a file under a random path on the artifact server over verified
  TLS that it removes when the install ends ([os](../base/os.md)), and MUST
  NOT put it in a process argument or an environment variable.
- **SECRETS-4** Bootwright MUST give a step only the Secrets that the step's
  own fields or its binding's inputs name.
- **SECRETS-5** If a Secret has no value in the keyring, Bootwright MUST NOT
  take one from another context, a file or the environment of the process.

A record and an operation hold only the version id of a value. A public part
reaches Git only as a first value of a package's template, through a binding
input ([packages](../gitops/packages.md)). After that, Git owns the copy.

### Declared credentials

- **SECRETS-6** Bootwright MUST take every credential that can be chosen
  before an install from a declared Secret, for example the Ceph dashboard
  login, the Ceph monitoring logins, the keys of a Ceph object user and the
  tokens of the Git server.
- **SECRETS-7** Bootwright MUST NOT leave a vendor's default login in place
  on a thing that it installs.
- **SECRETS-8** `validate` MUST refuse a field or a binding input that names
  a Secret of a type that the field or the input does not accept
  (`secrets.invalid`).
- **SECRETS-9** If one `sshKeyPair` Secret is named both as a key of the
  lifecycle login and as the node SSH key of an OpenShift cluster or the SSH
  key of a Ceph cluster, `validate` MUST refuse it (`secrets.invalid`).

One key per role keeps a leak of a cluster's key away from every lifecycle
login, and the reverse.

### Generation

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
key that opens it stay on the controller; `context backup` carries them
([state](../lifecycle/state.md)).

- **SECRETS-22** Bootwright MUST keep every stored value encrypted and
  authenticated, in the keyring of its own context only.
- **SECRETS-23** Bootwright MUST give each stored value a random version id
  that is not derived from the value.
- **SECRETS-24** If a write to the keyring fails, Bootwright MUST leave the
  previous version current.
- **SECRETS-25** While an operation runs, Bootwright MUST keep every version
  that the operation pinned at its start.
- **SECRETS-26** If the keyring cannot be opened or fails its
  authentication, Bootwright MUST refuse every command that reads it
  (`secrets.keyring-unreadable`).

### Values in an operation

An operation pins the current version of every Secret at its start
([apply](../lifecycle/apply.md)). A `secret set` or `secret generate` during
an operation never changes what that operation uses.

- **SECRETS-27** When a plan needs a Secret with `spec.generate` that has no
  value, and no record names a version of it, Bootwright MUST generate the
  value in that operation and show it in the plan.
- **SECRETS-28** If a plan needs a Secret that has no value, and SECRETS-27
  does not allow Bootwright to generate it, Bootwright MUST refuse the command
  before any change (`secrets.value-missing`).

[Plan](../lifecycle/plan.md) treats a new version as a change of the field
that names the Secret. So a new pull secret is only a note for an installed
cluster, because its field is `initial`. A new Git read token is placed again
at the next `apply`. A lost value that was already used is never made again
in silence: the operator sets the saved one.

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

### Produced values

A produced value is in the keyring before its step is `done`
([plan](../lifecycle/plan.md)).

- **SECRETS-33** When Bootwright drops the record of an object, it MUST
  remove the produced values of that object from the keyring.
- **SECRETS-34** When a step makes a produced value again, Bootwright MUST
  store it as a new version of that produced value.

`secret set --of <Kind>/<name>` stores a produced value that the operator
saved, for example the administrator kubeconfig of a cluster on a controller
without a backup ([state](../lifecycle/state.md)).

### Placed Secrets

- **SECRETS-35** Bootwright MUST write a Kubernetes Secret into a cluster
  itself only for a `placeSecrets` step of a package or for the engine's Git
  credential. What a vendor installer writes from its inputs is not a placed
  Secret.
- **SECRETS-36** When a `placeSecrets` step places a Secret, Bootwright MUST
  give it the Kubernetes type that the table in [Model](#model) gives for its
  Secret type; a secret output of a step is placed as `Opaque`.
- **SECRETS-37** When a `placeSecrets` step places a Secret, Bootwright MUST
  use the part names as keys, except the one key that `placeSecrets[].key`
  names for a value with one part ([packages](../gitops/packages.md)).
- **SECRETS-38** Bootwright MUST put its owner mark on every placed Secret.
- **SECRETS-39** At each `apply`, Bootwright MUST place a placed Secret again
  when it is missing or its recorded version differs from the pinned version,
  and MUST NOT write to it otherwise.

The form of the engine's Git credential belongs to
[engine](../gitops/engine.md). A Kubernetes Secret with the expected name and
without this context's owner mark is `foreign`, and Bootwright never writes
over it ([safety](../lifecycle/safety.md)). A Secret placed where it was not
before is a `trust` effect. A change that a person makes to a placed Secret
stays until Bootwright places that Secret again. Day-2 Secrets of
applications belong to a secret-manager add-on whose content lives in Git.

### Rotation

A credential rotates in two commands: `secret generate --renew` or
`secret set`, then `apply`. There is no other command for rotation.

- **SECRETS-40** `secret set` and `secret generate` MUST change only the
  keyring, so that every effect of a new version comes from the next `apply`.

### The `secret` commands

- **SECRETS-41** `secret set` MUST refuse a value that does not fit the type:
  a missing part, a certificate or key that does not parse, a certificate
  that does not match its key, a private key that is encrypted, an RSA key
  shorter than 2048 bits for TLS or 3072 bits for SSH, or a
  `.dockerconfigjson` that is not JSON (`secrets.value-invalid`).
- **SECRETS-42** `secret set` MUST read a value only from standard input or
  from the file that `--from-file` names.
- **SECRETS-43** `secret set` MUST refuse a `--from-file` that is not a
  regular file readable only by its owner (`secrets.value-invalid`).
- **SECRETS-44** When `secret set --part` stores one part of a Secret with
  several parts, Bootwright MUST make a new version that keeps the other
  parts of the current version.
- **SECRETS-45** `secret generate` without `--renew` MUST generate only the
  selected declared values that are missing.
- **SECRETS-46** `secret generate --renew` MUST give a new version to each
  selected Secret that has `spec.generate`.
- **SECRETS-47** `secret show` MUST reveal exactly one part of the current
  version of a declared Secret or of a produced value.
- **SECRETS-48** When `secret show` reveals a part, Bootwright MUST log the
  reveal without the value.
- **SECRETS-49** `secret show --output-file` MUST create the file readable
  only by its owner.
- **SECRETS-50** In document mode, `secret show` MUST put the part in
  `result.content` and its encoding in `result.encoding`: `utf-8` when the
  bytes are valid UTF-8, otherwise `base64`.
- **SECRETS-51** If Bootwright runs under `sudo` with I/O logging of output
  or input on, Bootwright MUST refuse `secret show` without `--output-file`
  and `secret set` from standard input (`secrets.reveal-logged`).
- **SECRETS-52** `secret delete` MUST refuse while a record or a running
  operation names a version of the Secret (`destroy.in-use`).
- **SECRETS-53** `secret rotate-key` MUST encrypt the whole keyring under a
  new key, so that the old key no longer opens it.

`secret list` shows each declared Secret with its type, its parts, its expiry
date and its state: `present`, `missing` or `unused` (declared, and named by
no field and no binding). `--produced` lists the produced values by object.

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

Proves: SECRETS-39, SECRETS-40, SECRETS-46.

- Given the hand-off of `hub-east` is done and `git-read-token` is placed as
  the engine's Git credential on all four clusters
- When the operator runs
  `bootwright secret generate --name git-read-token --renew`
- Then nothing changes on GitLab or on a cluster
- When the operator then runs `bootwright apply`
- Then the `tokens` step of the `git-server` add-on run acts again and
  registers the new value
- And the engine's Git credential is placed again on each cluster

### SECRETS-S4 A token near its end

Proves: SECRETS-29, SECRETS-31, SECRETS-32.

- Given the `tokens` step recorded an expiry date for `git-write-token`
  that is 20 days away
- When the operator runs `bootwright apply`
- Then the plan shows `secrets.expires-soon` for `git-write-token`
- Given the date has passed
- When the operator runs `bootwright apply`
- Then each object whose step needs `git-write-token` is blocked with
  `secrets.expired`, and the other objects continue

### SECRETS-S5 An authority given to a binding

Proves: SECRETS-20.

- Given a binding whose input `trustBundle` names `internal-ca`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `secrets.invalid`, and the message names
  `internal-ca-bundle` as the Secret to use

### SECRETS-S6 Renewing the authority

Proves: SECRETS-18, SECRETS-46.

- Given all three Secrets of the example have values
- When the operator runs
  `bootwright secret generate --name internal-ca --renew`
- Then the command asks once and gives new versions to `internal-ca`,
  `gitlab-tls` and `internal-ca-bundle`
- And the next `apply` treats the inputs of the `git-server` and
  `gitops-engine` bindings as changed, each by its field's change class

### SECRETS-S7 Deleting a value in use

Proves: SECRETS-52.

- Given the record of the `git-server` add-on run names a version of
  `gitlab-root-password`
- When the operator runs
  `bootwright secret delete --name gitlab-root-password`
- Then Bootwright refuses with `destroy.in-use` and names the add-on run

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `secrets.value-missing` | refused | SECRETS-28 | Run `secret set` with the saved value, then the same command. |
| `secrets.expired` | blocked | SECRETS-32 | Run `secret generate --renew`, or `secret set --expires` with a new value, then `apply`. |
| `secrets.expires-soon` | note | SECRETS-31 | Plan a renewal: `secret generate --renew` or `secret set`, then `apply`. |
| `secrets.invalid` | refused | SECRETS-8, SECRETS-9, SECRETS-14, SECRETS-20, or a field that the Secret's type does not use ([Fields](#secret)) | Name a Secret that fits, as the message says: a type that the field accepts, an authority only in `issuerRef` or `authorityRefs`, the bundle or a signed certificate elsewhere, one key pair per role. Then run `bootwright validate`. |
| `secrets.value-invalid` | refused | SECRETS-41, SECRETS-43 | Fix the value or the file as the message says, then run `secret set` again. |
| `secrets.value-unfit` | blocked | A stored value does not fit the use that a step makes of it: wrong length or characters, a key that does not match, an expired or CA certificate, or a certificate that does not cover an endpoint | Run `bootwright secret set` with a value that fits, or `bootwright secret generate --renew`, then run `bootwright apply`. |
| `secrets.reveal-logged` | refused | SECRETS-51 | Run `secret show` with `--output-file`, or `secret set` with `--from-file`. |
| `secrets.keyring-unreadable` | refused | SECRETS-26 | Run `bootwright context restore --from-file <file> --replace` with the latest backup of this context. |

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
| `spec.parts` | list of strings | for `opaque` | | live | `opaque` only. The part names, in Kubernetes key syntax. |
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
