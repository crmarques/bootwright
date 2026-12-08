# Secrets and entitlements

`Secret`, `Entitlement` and `TrustedSigner` carry names, types, source/generation declarations,
subscription and license intent and public signing keys, never Secret values.
[The compiler boundary](../api.md#compiler-boundary) applies; materialization,
generation, registration, login and license acceptance need effectful consumers.
[Environment kind defaults](environment.md#kind-defaults) may supply only the
fields permitted by that closed contract; this page owns their type-scoped
validation and built-in defaults.

`Secret`, `Entitlement` and `TrustedSigner` names follow the [one name rule](../api.md#object-names).

## Kinds

| Kind | Declares |
| --- | --- |
| `Secret` | One credential, key, certificate or token whose material Bootwright stores, generates or reads; its bytes never appear in desired state. |
| `Entitlement` | One product entitlement, `redhatRhel`, `redhatCeph` or `ibmStorageCeph`, with the subscription, registry and license arms its type permits. |
| `TrustedSigner` | One publisher signing key a consumer verifies signed content with: a sigstore public key or an OpenPGP key. |

## Secret

`Secret.spec` emits fields in this order:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `type` | string | yes | — | `opaque`, `token`, `usernamePassword`, `dockerConfigJson`, `caBundle`, `trustBundle`, `tlsCertificate`, or `sshKeyPair`. |
| `source` | object | no | `contextStore` | Closed source union described below. |

The type is explicit; Bootwright never infers it from a consumer or source.
It fixes the legal source fields and generated parameters. Every consumer
reference resolves by `metadata.name` and must accept the declared type.

### Source union

`spec.source` contains fields in the order `contextStore` then `generated`;
desired state names no path that a lifecycle operation reads after
admission (the [copied-input rule](../project.md#design-priorities-and-non-goals)).
At most one arm may be present. An omitted source first receives any applicable Environment kind
default; if it remains omitted, it selects context storage and stays omitted canonically. An authored `source: {}` blocks
Environment source inheritance and explicitly selects context storage;
normalization emits `source: {contextStore: {}}` so internal effective-state
serialization preserves that choice. An authored `contextStore: {}` likewise
remains explicit.
`contextStore` is an empty object and rejects parameters.

| Arm | Meaning |
| --- | --- |
| `contextStore: {}` | Material lives only in confidential per-context storage. This is the semantic default and is legal for every type. |
| `generated` | Material is minted from type-scoped parameters; legal only for `token`, `usernamePassword`, `tlsCertificate`, `caBundle`, and `sshKeyPair`. |

Each Secret owns its source. Supplied material enters Bootwright storage through
`contextStore` and an explicit `secret set`. The [referenced host-key enrollment](../cli.md#host-key-trust)
command may also publish a verified public host pin. Changing a declaration
neither imports nor generates bytes.

For `contextStore`, `metadata.name` identifies the entry within the selected
local context. A material consumer must refuse a missing entry without
falling back to a former file, another context, or ambient credentials. The
compiler validates the declaration without accessing the confidential store
or requiring an entry to exist. Store formats, encryption, key management and
materialization belong to their separately qualified consumers; declaring this
source does not implement them.

### Generated source

`source.generated` contains fields in this order: `issuerRef`, `username`, `commonName`,
`dnsNames`, `ipAddresses`, `validityDays`, `keyType`, `comment`, then `bytes`.
Parameters are flat and type-scoped:

| Field | Type | Secret types | Required | Default | Rule |
| --- | --- | --- | --- | --- | --- |
| `issuerRef` | string | `tlsCertificate` | no | omitted | Reference to a generated `caBundle` Secret; custody signs the leaf with its private CA key. External/contextStore issuers and CA issuer chains are refused. Omission keeps self-signing. Effect material: its CA key signs the leaf. |
| `username` | string | `usernamePassword` | no | `admin` | UTF-8 within the [part byte limit](../secrets.md#acquisition-and-commands); no whitespace, colon, newline or NUL. The password itself is randomly generated material. |
| `commonName` | string | `tlsCertificate`, `caBundle` | yes | — | Common name for the certificate: non-empty UTF-8 within the [part byte limit](../secrets.md#acquisition-and-commands), without NUL. |
| `dnsNames` | array of strings | `tlsCertificate`, `caBundle` | no | derived on `tlsCertificate`, else omitted | DNS subject-alternative names. |
| `ipAddresses` | array of strings | `tlsCertificate`, `caBundle` | no | derived on `tlsCertificate`, else omitted | IP subject-alternative names. |
| `validityDays` | integer | `tlsCertificate`, `caBundle` | no | `3650` | Inclusive range `1..36500`, counted from generation; the [generated certificate](../secrets.md#acquisition-and-commands) starts 24 hours before it. |
| `keyType` | string | `sshKeyPair` | no | `ed25519` | `ed25519`, `rsa`, `ecdsaP256`, `ecdsaP384`, or `ecdsaP521`. |
| `comment` | string | `sshKeyPair` | no | omitted | UTF-8 within the [part byte limit](../secrets.md#acquisition-and-commands); no leading/trailing whitespace, no control character (newline, tab and NUL included), no Unicode line or paragraph separator, no double quote and no backslash, so the key stays on its quoted Kickstart line. |
| `bytes` | integer | `token` | no | `32` | Token entropy in bytes; inclusive range `16..1024`. |

A type the [type table](../secrets.md#acquisition-and-commands) does not mark generated cannot use `generated`. A parameter not
consumed by the selected type is rejected. A generated `tlsCertificate` that
authors neither `dnsNames` nor `ipAddresses` derives both from what its
consumers serve it at: every address of an HTTPS endpoint of a managed
`ArtifactServer`, or of an endpoint of a managed `Registry`, whose
`tls.secretRef` names it, plus the `fqdn` address of that server's `machineRef`
Machine (`CertificateNames`, held for the Registry by
`TestAManagedRegistryServesHTTPSFromItsCertificateToItsCredential`), and the `bindAddress` of each libvirt
provider's emulated BMC whose `certificateRef` names it (never the host's
`fqdn`, since the BMC is dialed at its bind address), each list sorted and
without repeats; an IP goes to `ipAddresses` and a name to `dnsNames`. Authoring
either list overrides the derivation as a whole, so a descriptor that needs a
name beyond the derived ones restates the derived values it keeps, and its
consumers still refuse an address it does not name. Normalization materializes the
`username`, `validityDays`, and `keyType` defaults on their applicable arms.
The token-byte default is a generation-time semantic default and may remain
omitted in effective state. Normalization never fabricates secret bytes.

Materialization follows [security.md](../security.md) for randomness, storage
and non-disclosure, and [state reconciliation](../state-reconciliation.md) for
stable retry binding.
The [runtime Secrets contract](../secrets.md) owns implementation selection,
acquisition, encrypted custody and immutable bindings.

### Verification trust material

`type: trustBundle` is contextStore-only and takes `secret set --certificate-file`.
It holds CA and/or server certificates without private keys. Its
[validation and client policy](../secrets.md#client-tls-trust) differ from CA
issuance and from a `tlsCertificate` serving identity. A leaf without a matching
hostname/IP requires the consuming connection's explicit certificate identity.

## Entitlement

`Entitlement` declares named vendor-controlled access for one product. Its
secret fields are plain references to first-class `Secret` objects; the object
contains no organization ID, activation key, password, certificate, or token
bytes. Each such reference states the
[class of bound Secret](../secrets.md#immutable-binding-and-contexts) it names.

`Entitlement.spec` emits fields in the order `type`, `rhsm`, `registry`, then
`license`:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `type` | string | yes | — | `redhatRhel`, `redhatCeph`, or `ibmStorageCeph`. |
| `rhsm` | object | conditional | — | Required for both Red Hat types; forbidden for `ibmStorageCeph`. |
| `registry` | object | conditional | product registry | Credentials required for `redhatCeph` and `ibmStorageCeph`; forbidden for `redhatRhel`. |
| `license` | object | conditional | `accept: false` | Only for `ibmStorageCeph`, where `accept` must be `true`. |

Each type's arm set is closed:

| `spec.type` | Permitted arms | Required shape |
| --- | --- | --- |
| `redhatRhel` | `rhsm` | `rhsm`; managed RHSM requires `organizationRef` and `activationKeyRef`. |
| `redhatCeph` | `rhsm`, `registry` | `rhsm` plus `registry.credentialsRef`. |
| `ibmStorageCeph` | `registry`, `license` | `registry.credentialsRef` plus `license.accept: true`. |

An authored arm a type does not permit refuses with `api.field`, naming the
type and the arms it permits, and kind defaults never give an Entitlement such
an arm (`TestEntitlementKindDefaultsSkipTheArmsATypeForbids`).


IBM Storage Ceph does not itself entitle the RHEL operating system. A
`redhatRhel` Entitlement is selected separately by the owning machine-install
or storage-cluster field.

### RHSM

`rhsm` contains fields in the order `management`, `organizationRef`,
`activationKeyRef`, then `satellite`:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `management` | string | no | `managed` | `managed` or `external`; identifies who runs registration. |
| `organizationRef` | string | conditional | — | Required for managed RHSM; `opaque` Secret containing the organization identifier. Access credential: registration presents it. |
| `activationKeyRef` | string | conditional | — | Required for managed RHSM; `opaque` or `token` Secret containing the activation key. Access credential: registration presents it. |
| `satellite` | object | no | omitted | The Satellite or Capsule a managed registration uses instead of the hosted subscription service. |

An external RHSM arm may contain only `management: external`.
`organizationRef`, `activationKeyRef` and `satellite` are rejected there.

`satellite` contains `hostname`, `trustBundleRef`, `tlsVerification`, `contentBaseURL`,
`contentView`, then `lifecycleEnvironment`.
`hostname` is required when the block is present, names the Satellite or a
Capsule, and is a bare host with no scheme, path, whitespace, or surrounding
whitespace. `trustBundleRef` names a `caBundle` or `trustBundle` Secret holding CA signing anchors for that server's certificate, such as the Satellite's
`katello-server-ca.crt`, a trust anchor; on a `redhatRhel` Entitlement
it is required whenever `satellite` is present. `contentBaseURL` is the content
root rhsm appends every repository path to (`rhsm.baseurl`); omission derives
`https://<hostname>/pulp/content` during normalization, and on a `redhatRhel`
Entitlement it is an `https` URL of at most 2048 printable ASCII characters
with a host and no query, fragment or user information. Each refusal names its field and the change that admits it.

`contentView` and `lifecycleEnvironment` are optional together. When present,
each is a Satellite label of 1 to 255 ASCII letters, digits, underscores or
hyphens, rather than a display name or numeric ID. `contentView` selects a
published ordinary or composite content view; `lifecycleEnvironment` selects
the environment containing its published version. Neither has a default.
Omitting both uses the activation key's selection. Null, empty, invalid or
unpaired values are refused; no name is trimmed or inferred. Environment kind
defaults apply before the pair is validated. A profile installing from its
[subscription](machines.md#installer-arms) refuses an Entitlement that sets
them, because its installer registers with the activation key alone.

For example, within `spec.rhsm`:

```yaml
satellite:
  hostname: satellite.example.test
  trustBundleRef: satellite-ca
  contentView: composite_rhel9_ceph
  lifecycleEnvironment: Production
```

`management: managed` registers each Bootwright-installed Machine, virtual or
physical, whose install profile selects the Entitlement in
`spec.subscription`, proving and removing only the consumer its installation
created
([managed OS](../managed-os.md#registration)); `management: external` is a
declaration and runs no registration. With `satellite` the registration
reaches that server over its declared CA bundle
([registration](../managed-os.md#registration)), which never connects the
Machine to Insights.

The native Satellite registration client requires CA anchors, including when
the material is held by a `trustBundle`. A directly trusted server leaf
refuses before the worker runs.

Satellite `tlsVerification` is an optional sibling of `trustBundleRef`,
defaulting to `full`; its native registration consumer refuses `certificate`
and `none` under [client TLS trust](../secrets.md#client-tls-trust).

### Registry and license

`registry` contains `url`, `credentialsRef`, `trustBundleRef`, then `tlsVerification`:

| Field | Type | Required | Default | Rule |
| --- | --- | --- | --- | --- |
| `url` | string | no | `registry.redhat.io` for `redhatCeph`; `cp.icr.io/cp` for `ibmStorageCeph` | Scheme-less `host[:port][/namespace]`. |
| `credentialsRef` | string | conditional | — | Required for `redhatCeph` and `ibmStorageCeph`; `usernamePassword` registry credential Secret. Access credential: the registry login, which cephadm also retains [native-side](../secrets.md#native-side-retention). |
| `trustBundleRef` | string | no | — | `caBundle` or `trustBundle` Secret. When set, it is the only TLS anchor that Ceph image resolution and the guest pull broker use for this registry, for the Ceph image and every auxiliary image; without it they verify against the host trust store ([storage](../ceph.md#registry-broker)). Trust anchor. |
| `tlsVerification` | string | no | `full` | [Client TLS policy](../secrets.md#client-tls-trust). |

A registry address contains no scheme, inline credentials, query, fragment,
whitespace, leading or trailing slash, empty path segment, `.` segment, or
`..` segment. `license` contains only `accept`, a boolean defaulting to
`false`; the IBM product type requires it to be explicitly `true`, either in
the Entitlement or in an applicable authored Environment kind default. This
declarative acceptance is distinct from command authority for any later
license or registration operation.

## TrustedSigner

`TrustedSigner` declares one publisher key that a consumer verifies signed
content with. Its key is a public trust anchor, not Secret material: it sits in desired
state, and each consumer binds it into the request it freezes, so changing a
key moves that request. Bootwright ships no signing key, fingerprint or token
of its own; every key it verifies with is one an operator declares here.
A consumer names its signers by reference and accepts content that any one of
them signed; the consumer derives the signed identity it requires, so a
signer carries no identity. Two consumers name signers: the
[release fill](../infrastructure-services.md#mirror-host), through
[`spec.distribution.release.signerRefs`](openshift-clusters.md#distribution-and-release),
and Ceph package installation, through
[`CephCluster.spec.packages`](ceph.md#package-signers) `signerRefs`, which
accepts only the `signedBy` arm.

`TrustedSigner.spec` is a closed union of exactly one arm, spelled as the
matching requirement of the containers `policy.json`. Unlike that file's
base64 `keyData`, `keyData` here holds the key's own text, so the key a
publisher's page shows is pasted as it is; a consumer renders the requirement
from it. A signature made with any key the block holds is accepted, as the
vendor verifier accepts it:

| Arm | Field | Type | Required | Rule |
| --- | --- | --- | --- | --- |
| `sigstoreSigned` | `keyData` | string | yes | One PEM `PUBLIC KEY` block (ECDSA, RSA or Ed25519) that verifies sigstore signatures; text before the block, such as a publisher's download page heading, is ignored and the block alone is kept. |
| `signedBy` | `keyData` | string | yes | One ASCII-armored OpenPGP `PUBLIC KEY BLOCK` whose first packet is a public key; text before the block is ignored and the block alone is kept. It verifies simple (atomic container) signatures and RPM package signatures. |

Compilation checks only the key's shape: the PEM block parses as a public
key, and the armored block decodes to a public-key packet. Whether a signature
verifies is the consumer's verifier's judgment on the host that reads the
signed content.
