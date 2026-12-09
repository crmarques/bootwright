# Context secret management

Secrets owns runtime custody, materialization, generation, immutable binding,
disclosure and the rule for native-side retention. Workspace owns context
identity, private paths and atomic publication.
The [Secret API](api/secrets.md) remains declarative. This contract covers local
management without platform, entitlement or lifecycle effects.

## Implementation selection

The standalone [Context configuration](contexts.md#context-configuration)
selects `spec.secretStore.type`, defaulting to `local-keyring`. An immutable
catalog injected at composition resolves exactly one implementation. Local
keyring persists the immutable backend-format identity `local-keyring-v1`.
The catalog maps that identity to the exact implementation and its public
component status (`local-v1`, custody `local-keyfile-v1`). Interface/configuration
metadata belongs to the catalog and is not repeated in persisted records. Context creation initializes
that implementation through a transaction-scoped Workspace area before ready
publication, without requiring Environment input or generating Secret values.

`secret encryption init` consumes that configuration and is idempotent; it has
no `--type` override. It also completes interrupted cleanup. Changing the
initialized type refuses. Subsequent commands
resolve exact persisted references; absent, ambiguous or incompatible
implementations never fall back. Rotation is a
[confirmed replacement](#confirmed-replacement) of the active key. It does not
migrate implementations, and reports the keys it retired and how many versions
and parts it re-encrypted.
Encryption initialization/status/rotation require context identity and
configuration, but no desired-state revision. Declaration-dependent commands
require an imported revision and provide `context update --input-dir` guidance
when it is absent.

Store access consumes a resolver interface, so the catalog itself is replaceable.
Every resolver preserves exact selection, returns a non-nil implementation on
success, and refuses missing or incompatible identities before acquisition or
effects. Type listings are independent snapshots. Custody and encryption each
own the narrow access interface their commands need; neither caller depends on
the other's operations or a concrete access service. Material acquisition owns
its input-reading port; the CLI supplies invocation input at composition.

Core services use semantic implementation/session interfaces for inspection,
publication, reading, binding and rotation, with no concrete imports or identity
branches. Implementations declare session requirements, acquired through an
injected confidential capability after target authorization. Capabilities are
invocation-owned, non-serializable and closed with best-effort memory clearing.
Local keyring requires no input. A second test implementation qualifies this
extension seam. No dynamic plugins, executable paths, ambient discovery,
mutable global registry or generic option maps are permitted.

## Acquisition and commands

Commands resolve one coherent context identity/revision/mode, frozen input and
compiled declaration snapshot. Mutators revalidate this token under the root
lock and context lease. `set` opens paths for supplied Secret material.
[Referenced host-key enrollment](cli.md#host-key-trust) may open an operator's
public-key path under the same public-key file rules and publish a verified
pin. Bind, `check` and `show` read only keyring versions.

`set --name` accepts only a declared contextStore Secret and these exact flags,
and stores the parts each type holds; the Generated column says whether the
type can use a [generated source](api/secrets.md#generated-source):

| Type | Input | Parts | Generated |
| --- | --- | --- | --- |
| opaque, dockerConfigJson | One of `--value-file` or `--value-stdin` | value | no |
| token | One of `--value-file` or `--value-stdin` | value | yes |
| usernamePassword | `--username` and one of `--password-file` or `--password-stdin` | username, password | yes |
| caBundle | `--certificate-file` | certificate | yes |
| trustBundle | `--certificate-file` | certificate | no |
| tlsCertificate | `--certificate-file` and `--private-key-file` | certificate, private-key | yes |
| sshKeyPair | `--private-key-file`, optional `--public-key-file` | private-key, public-key | yes |

A flag set that does not fit the declared type, including an inapplicable flag
supplied explicitly empty or false, refuses with `secret.input` naming the
Secret, its type and the flags it takes, and a remedy with the file flags of
its type, before any material is read or the store is opened, and exits `2` as a usage failure with concise help. The former
source flags have no aliases. Only the alternatives no type takes together,
`--value-file` with `--value-stdin`, `--password-file` with `--password-stdin`
and `--value-stdin` with `--password-stdin`, refuse before the context is read,
as `cli.usage`. Fresh set does not confirm. A file-input replacement is a
[confirmed replacement](#confirmed-replacement), and reads its files under the
lease. Standard input
is read with no store lock held, so a value still being typed or piped blocks
no other command: under a shared read, set refuses an uninitialized store with
`secret.store.uninitialized` and a replacement without `--yes` with
`secret.input`, both before any read; it then reads with no lock, and under
the lease refuses with `secret.store.conflict`, writing nothing, a current
version another command stored meanwhile unless `--yes` was given. An
elevated `set` with `--value-stdin` or `--password-stdin` reads nothing until
the [sudo I/O-log proof](#sudo-io-log-proof) admits its input. Equal material creates no new version. Multipart versions and generation batches
publish atomically.

When standard input is a terminal, "`--value-stdin` and `--password-stdin` at
a terminal prompt on standard error with echo off and read one line for tokens
and passwords; opaque and `dockerConfigJson` values refuse a terminal with a
pipe-or-file remedy" (D73). The prompt names the Secret and its context, as
`Token for Secret <name> in context <context>:` or
`Password for Secret <name> in context <context>:`. Line editing and
interrupts keep working, the typed line feed still moves to the next line, and
the terminal settings are restored on every return, including an interrupted
one. The line follows the token and password rule below. An opaque or
`dockerConfigJson` value at a terminal refuses before any read, as a usage
failure that exits `2`, because one typed line cannot carry its exact bytes;
the remedy pipes the value into the same command or names `--value-file`.
From a pipe or a file, standard input is read to its end. Inside an elevated
invocation the terminal is the pseudo-terminal sudo allocates, whose line
discipline honours the same settings.

`generate [--name] [--renew]` selects every effective generated declaration or
one named generated declaration. Unknown/non-generated names fail before writes.
Without renew, create missing/stale values, asking nothing. A renewal that
would replace an existing current version is a
[confirmed replacement](#confirmed-replacement) whose prompt names every
Secret it would replace. A Secret
[held as effect material](#effect-material-under-a-live-binding) is refused
when named and skipped, reported unchanged, when not. Generate reports by name the generated Secrets it changed and
those it left unchanged. `check` validates all declarations and their current keyring
material. `list` reads metadata only; an uninitialized store is empty.
`info [--name <list>]` reuses that same metadata listing and adds no material
read, availability check or reveal operation. The
[CLI selection rule](cli.md#parsing-and-input-conventions) owns how `--name`
selects rows and refuses an unknown name.
Selection copies the service result rather than
mutating its rows, parts or version pointers. Human info groups declared type
and parts under Identity, and source, current ordinal and bound-version count
under Custody; full detail also shows an available durable version identifier.
It reports no inferred usage, retention policy or readiness. JSON and YAML use
the same CLI-owned metadata row fields as `secret list`.
`delete --name` removes an active mapping, including orphans, while retaining
bound versions; deleting a current version is a
[confirmed replacement](#confirmed-replacement). A Secret
[held as effect material](#effect-material-under-a-live-binding) is refused.
A delete of a name with
no current version changes nothing, asks nothing, and reports that nothing was
deleted.

`show --name --part` requires a part and uses only the current declared source.
Parts are those the [set table](#acquisition-and-commands) lists. Generated
CA also retains explicitly revealable private-key; ordinary CA consumers receive
only certificates. Show never reveals superseded/bound versions or falls back.
Validate/authenticate the complete part before output. Default text mode emits
exact raw stdout without an added LF. Explicit JSON or YAML output uses the
[structured export envelope](cli/output.md#streams-and-exit-status), with UTF-8
content, or base64 when that section's rule says the bytes are not exportable
as text, under the same reveal authority. A
partial writer failure emits no secondary diagnostic.

Bounds: 1 MiB/part, 2 MiB/version, 64 MiB referenced material, 4096 versions and
4096 bindings. Opaque preserves exact bytes. Tokens/passwords are nonempty UTF-8
lines, strip one optional final LF and reject embedded CR/LF/NUL. A
`--username` is one nonempty UTF-8 line within the part bound holding no
whitespace and no colon; any other value refuses like a flag set that does not
fit, as a usage failure naming the Secret. It is non-secret identity metadata
(D183, Q98): it travels on the argument vector, a repeated command names it,
and only the password of a `usernamePassword` Secret is confidential. Docker
JSON rejects duplicates/trailing data and requires a nonempty auths object.
The limits apply to decoded, normalized parts. A token/password transport may
carry one extra final LF; an extra non-LF byte still exceeds the part limit.
Preflight transport bounds before reads and normalized bounds before material
copies; this does not enlarge logical material limits.
CA PEM contains CA signing certificates only. A `trustBundle` contains public
CA certificates, server certificates, or both, in any order; it accepts no
private key and cannot be generated or used as a signing issuer. Every member
is currently valid, has no unsupported critical extension, and is suitable
for its CA or server role; server RSA keys require at least 2048 bits.
No chain adjacency or bundle order is inferred.
`TestTrustBundleAcceptsPublicLeavesAndUnorderedMixedAnchors` in
[material tests](../internal/secrets/material/trust_test.go) holds this boundary.
TLS validates key agreement and server-auth
suitability, and a TLS leaf with an RSA key needs at least 2048 bits, refusing
with `secret.input` naming the key's size; a CA bundle's roots are not held to
that floor. SSH accepts one unencrypted Ed25519, RSA >=3072 or API-supported
ECDSA private key, derives/verifies public material, and rejects DSA, trailing
keys, unsupported curves and mismatches. Short of its final line feeds, the
whole public key line, its edges and field separators included, holds no
character a [generated comment](api/secrets.md#generated-source) refuses: its
fields are separated by spaces, any line ending it carries is a bare line
feed, and spaces at its edges pass. A tab between or around its fields, or a
CRLF line ending, therefore refuses at import, naming the line, for every
`sshKeyPair` Secret whatever consumes it: the fleet key, Machine host keys and
cluster node keys alike. A key already stored that way must be set again;
`secret check` names it as invalid.
Whole-version file reads hold verified no-follow handles and revalidate
stability. Each file, and every directory
above it, is opened under the invoking account's credentials, and root
re-proves type, owner, link count, permissions and stability on each
descriptor it receives. "`secret set` keeps its strict input-file rule for
files carrying a value, password, token or private key, and accepts a
certificate or public-key file that is a regular single-link file, not
writable by others and owned by the invoker or root" (D72):

| Input file | Rule |
| --- | --- |
| `--value-file`, `--password-file`, `--private-key-file` | A regular file with one link, no setuid, setgid or sticky bit, owned by the invoking account, mode exactly `0600` or `0400` |
| `--certificate-file`, `--public-key-file` | A regular file with one link, no setuid, setgid or sticky bit, owned by the invoking account or root, with no group or other write bit |

Each refusal is `secret.input` at the authored path, naming its one condition
and remedy: a missing file says to check the path; a symbolic link, such as a
distribution's CA-bundle path, is refused and the remedy names its target with
`readlink -f`; a symbolic link or non-directory above the file names the path
without links with `realpath`; a directory, device, socket or FIFO says to
name a regular file; a second hard link says to copy the file and name the
copy; a setuid, setgid or sticky bit gives `chmod u-s,g-s,o-t`; a strict file
of another owner says to copy it to a file the invoking account owns, and one
of another mode names that mode and gives `chmod 600`; a certificate or public
key of another owner than the invoking account or root says to copy it, and
one writable by its group or others gives `chmod go-w`. A permission denial
names the authored path and who was denied: the invoking account, or root
itself when the invoking account is root. Root cannot read a file in a
root-squashed network home, so that refusal says to copy the file to a local
directory and name the copy.

Generation uses OS entropy. Tokens use API entropy length; passwords 32 bytes;
both use unpadded base64url. TLS/CA uses P-256, PKCS#8 PEM, X.509,
random nonzero 128-bit serial, injected UTC-second clock and declared validity.
A generated certificate starts 24 hours before its generation second, so a
verifier whose clock trails accepts it, and ends `validityDays` after that
second.
Without `source.generated.issuerRef`, certificates are self-signed. With it,
a TLS Secret names a generated `caBundle` (owner decision D175, 2026-10-22).
Only TLS accepts the field, and a CA cannot have an issuer; cycles and external
CA signing are refused. Custody generates a missing/stale issuer before its
leaf in one atomic batch, or validates and reads its current certificate and
private key under the same store lock. A missing key, expired/not-yet-valid CA,
mismatched key or unproved declaration refuses before publishing any version.
The leaf receives a fresh independent key and a leaf-then-root certificate
chain. Its validity is capped at the issuer's actual expiration and never
starts before the issuer. Its chain, signature, serving identity and key are
validated on use. The CA key remains in encrypted custody and is never lent
to an ordinary CA or TLS consumer.

A named leaf generation may create its issuer dependency, but `--renew` renews
only the named Secret; an unnamed renewal renews all generated declarations in
dependency order. Renewing a CA alone leaves issued leaves unchanged. Explicitly
renew its leaves afterward, then replace consumers through their ordinary
retirement/recreation flow so both sides bind matching trust. Existing immutable
bindings retain their original leaf and CA versions. A changed trust pair must
pass the consumer's existing verified TLS checks; it never disables verification.
Externally issued certificates continue to use `contextStore` plus `secret set`
for their complete leaf chain and private key, with a separate CA bundle.

"Generated serving certificates stay P-256" (D113); a serving certificate with
an RSA key is a contextStore Secret stored with `secret set`.
CA has signing constraints; TLS server-auth usage. SSH follows API type with
RSA-3072 and OpenSSH public serialization. Entropy, time and input are injectable
where the platform API accepts them. A typed adapter-local crypto-operation port
qualifies RSA/ECDSA key-generation and certificate-creation failures without
changing core material services. Production uses standard-library OS entropy;
do not rely on Go's ignored key-generation Reader arguments or a process-global
compatibility setting for this seam.

SSH parsing and public-key codecs use the selected `golang.org/x/crypto` SSH
package at the version locked in `go.mod`; its declared module graph is reviewed
with the selected build graph. A managed Registry's bcrypt password file is
derived in the same package with the selected `golang.org/x/crypto` bcrypt
package ([managed registry](infrastructure-services.md#managed-registry)). The
standard library owns AES-GCM, X.509, key generation and entropy. Do not import
unrelated x/crypto packages.

### Confirmed replacement

A confirmed replacement is the prompt a command takes before it replaces or
removes what a context holds. These are its only users:

- a file-input `secret set` over a current version;
- `secret generate --renew` over a current version;
- `secret delete` of a current version;
- `secret encryption rotate`, over the active key.

Without `--yes`, the command runs these steps:

1. A shared read finds the current version, or for rotation the active key.
2. The prompt asks while the command holds no store lock and no context lease.
3. Under the lease the command refuses with `secret.store.conflict`, writing
   nothing, when what step 1 found changed meanwhile.

A prompt declined, or one no terminal can answer, refuses with
`secret.store.conflict` and writes nothing (`Confirmation.confirm`). Its
remedy names the same command with `--yes`, and the remedy of a set, renewal
or deletion names `secret check` before it. With `--yes` nothing is asked, and the command reads,
decides and writes in one lease. A standard-input `set` never prompts: it
refuses a replacement without `--yes` with `secret.input` before any read, as
the [set rule](#acquisition-and-commands) states
(`TestSecretPromptsHoldNoStoreReadAndNoLease`,
`TestASecretChangedDuringItsConfirmationIsRefusedAndNothingWritten`,
`TestSecretChangesWithYesTakeOneTransaction`,
`TestAnUnconfirmedChangeNamesTheSecretAndTheCommandWithYes`,
`TestARotationIsConfirmedWithNoStoreReadOrLeaseHeld`,
`TestARotationWhoseKeyChangedDuringItsPromptRotatesNothing`,
`TestAnUnconfirmedRotationNamesItsContextAndTheCommandWithYes`).

### Sudo I/O-log proof

A non-root invocation that [elevates through sudo](cli.md#local-privilege-and-user-identity)
proves, before sudo starts the command, that sudo's I/O log records neither
the sensitive input it reads nor the secret material it reveals (sudoers(5),
I/O LOGGING). Its supervisor reads sudo's policy listing (`sudo -n -ll`) with
a 2-second timeout and a 64 KiB bound, and reads nothing else first. An option
counts where the listing sets it: in the Defaults that match the invoking
user, in a Runas or command-specific Defaults line, or in a rule's Options; a
negated option sets nothing (`TestInputLoggingIsFoundWhereverSudoListsIt`,
`TestOutputLoggingIsFoundWhereverSudoListsIt`).

The guarded input is the standard input of `secret set --value-stdin` or
`--password-stdin`, the media URL of `--from-url-file -` and the login
password of `--ssh-ask-password`. A listing that sets `log_input`,
`log_ttyin` or `log_stdin` refuses it with `secret.input`, whether or not
standard input is a terminal: `log_ttyin` logs the keystrokes typed at the
terminal, `log_stdin` a standard input that is not the terminal, and
`log_input` sets both. The remedy names the file flag in place of the
standard-input flag (`--value-file`, `--password-file`, `--from-url-file
<path>` or `--ssh-id-file`).

The guarded output is the standard output of every reveal: `secret show`,
`cluster kubeconfig`, `cluster keyring`, and `cluster info` with `--secrets`
or `--object-user`. A listing that sets `log_output`, `log_ttyout` or
`log_stdout` refuses it with `secret.output` before any custody read, in every
output format; the remedy removes that option from the matching policy
(`TestElevatedRevealRefusesSudoOutputLogging`).

When sudo will not list its policy without a password, an invocation whose
standard input is a terminal first validates the credential with `sudo -v`,
which prompts on the terminal, and reads the listing again; a JSON or YAML
`secret set` never reads a terminal
([structured input](cli/output.md#streams-and-exit-status)). A non-terminal
invocation, a listing still unreadable, one that times out and one over
64 KiB each refuse the guarded
input with `secret.input` and the guarded output with `secret.output`, before
sudo starts the command, with the further remedy of `sudo -v` in the same
terminal for a noninteractive invocation
(`TestElevationRefusesAnUnprovenInputLoggingPolicy`,
`TestElevatedRevealRefusesAnUnreadableSudoListing`). `machine enroll` hands
its elevated child a password prompt only when the invocation is interactive
and the listing was read and sets none of the input options; otherwise it
prompts for no password, and a bootstrap with bound or key credentials still
proceeds (`TestEnrollmentPasswordsRequireAProvedLocalSudoInputPolicy`).

Every input and output refusal also names a root login session sudo did not
start (a console or SSH root login, or `su -`): a command run through sudo,
even from a `sudo -i` or `sudo su -` shell, is still subject to sudo's I/O
log. Such a session runs the command with no proof. A root invocation that no
supervisor started is sudo-started when its `SUDO_COMMAND` is set or any
process above it is sudo, read from `/proc` up to PID 1, an unreadable step
counting as sudo (`privilege.DirectRootInput`). Because nothing listed its
policy, it refuses before anything is read: a reveal with `secret.output`,
guarded input with `secret.input` and its file-flag remedy, and an
`--ssh-ask-password` prompt with `access.unavailable` and the `--ssh-id-file`
remedy (`TestARevealUsesTheSudoOutputGuard`,
`TestASudoAncestorRefusesUnprovedInputAndOutput`,
`TestDirectRootInputRejectsSudoAncestryWithoutEnvironment`,
`TestExplicitSSHPasswordUsesTheSudoInputGuard`).

## Client TLS trust

Trust material and endpoint identity are separate declarations. A verification
`trustBundleRef` accepts either a CA-only `caBundle` or a public `trustBundle`;
`issuerRef` remains a generated `caBundle` reference. Each consumer preserves
its declared replacement-versus-addition of system roots. A server certificate
in a bundle does not suppress matching the endpoint name.

Client `tlsVerification`, BMC `tls.verification`, and Ceph repository
`packageRepositoryTLSVerification` select these semantics:

| Mode | Rule |
| --- | --- |
| `full` | Default when omitted. Require certificate validation, server purpose, TLS crypto policy and matching hostname/IP. |
| `certificate` | Require an explicit bundle with exactly one non-CA server certificate, optionally beside CA certificates. Only that server certificate anchors this connection; compare the peer's exact DER before sending HTTP or credentials. Check dates, server purpose and TLS crypto policy; omit hostname matching. |
| `none` | Explicitly skip certificate and hostname checks on this connection. A trust-bundle reference is contradictory and refused. Encryption alone supplies no endpoint identity. |

Only an individual Machine's BMC accepts all three modes; provider
and kind defaults cannot select a non-full mode, and a non-full mode is
recorded in effective state. Other connections refuse
non-full policies during validation, naming the field and supported remedy;
they never translate certificate identity into an insecure native-tool flag.
An `OIDCProvider` and an `LDAPServer` carry no `tlsVerification`: every consumer
verifies them in `full` mode, against `trustBundleRef` or its system roots.
Native Satellite registration requires CA anchors even inside a `trustBundle`;
a direct server leaf refuses before its worker runs.
The installed OpenShift `additionalTrustBundleRefs` carries material, not an
endpoint policy, and cannot relax name verification across a cluster.

A BMC is verified when its `address` is `https://` and its
`tls.verification` is absent, `full` or `certificate`; every other BMC is
unverified (`substrate.BMCVerified`). An `http://` address has no TLS leg, so
admission refuses an authored `tls.verification` or `tls.trustBundleRef`
beside it with `api.invariant` at that field and the remedy of the `https://`
address (`TestTLSVerificationRefusesAPlainHTTPBMCAddress`,
`TestATrustBundleRefusesAPlainHTTPBMCAddress`); neither an Environment kind
default's `tls` block nor a provider bundle reaches such a Machine
(`TestAKindDefaultTLSBlockSkipsAPlainHTTPBMC`). Physical private installation,
logical-root proofs and physical erase refuse an unverified BMC
(`TestEraseRefusesAPlainHTTPBMC`), and the frozen controller of a plain-HTTP
leg verifies nothing (`TestAPlainHTTPControllerLegIsNeverVerified`). Exact-certificate
identity authenticates that BMC and satisfies verified transport; `none` does
not. None of these client settings changes the separate BMC-to-media-server
verification policy.

The [shared admission](../internal/secrets/admission.go) and its
[consumer-coverage tests](../internal/secrets/trust_test.go) hold every trust
reference to these rules. The [TLS handshake tests](../ansible/collections/ansible_collections/bootwright/core/tests/unit/plugins/module_utils/test_tls_trust.py)
prove rejection before credentials, different certificates with the same key
or issuer, unusable names, invalid dates and wrong purpose on the controller
and managed-host Python floor. Public test keys are synthetic fixed scalars.
OpenSSL partial-chain verification is enabled only when explicit trust
contains a non-CA anchor; host-only and CA-only trust keep their prior policy.

Replacing current Secret material does not replace the version an operation
already bound. Trust-policy changes require a new plan, and incompatible frozen
requests are retired with the build that created them under
[continuation and removal](state-reconciliation.md#continuation-and-removal).

## Immutable binding and contexts

Bind/Reopen/Release operate on whole versions with opaque IDs. Bind pins the
current keyring version of each declaration, and a store refuses a binding
input that names no version it holds. Reopen reads only the versions a binding
holds, and never reads a source path.
Replacement/deletion/rotation preserve bound versions; release drops only its
references.
[State reconciliation](state-reconciliation.md#plan-and-execution) is the
lifecycle consumer: it binds every consumed declaration before operation
registration, reopens bound material for each attempt, and releases the binding
only after a completed destroy has removed the effects that needed it. Each
adapter run is lent, of that material, only the parts its material files name,
as a view that copies nothing, and no Secret those files do not name; the
block's Go code is lent only what its capability declares for that read
([lent material](security.md#lent-material)). The
binding holds whole versions, so an artifact server's serving certificate
Secret is bound with the key the server's own block writes, and a consumer that
verifies the server against it, under the
[private consumer publication contract](infrastructure-services.md#private-consumer-publication),
is lent its certificate alone. A
registration that provably did not happen releases the binding it created, and
one that may have happened keeps it, because the operation it may have
registered reopens it for every later attempt and its removal. An additive
apply's binding is reopened for its own attempts and its steps' removal. A restoring apply binds
the current versions of what its added steps name in a binding of its own,
beside any rebind of a kept Machine's access credential it records. The
removal of a lineage presents each step the binding of the apply that created
it, and releases every member's
([removal over a lineage](state-reconciliation.md#removal-over-a-lineage)). A binding no
operation names, which an interrupted registration leaves, is released under
the [collection rule](state-reconciliation.md#context-mutation-evidence): after
the context's next fresh registration, a removal's finalization, or a destroy's
release of what the interrupted registration left, and only when read before
that invocation began and never kept by it. Beside a context at rest, with
pristine evidence and no reservation, the destroy that
[settles](state-reconciliation.md#lifecycle-unit) there releases it. A
consumer may list a context's binding identities for this; the listing unlocks
nothing, reveals no material or version, and a store never initialized lists
none. Bounded consumers bind nothing: `machine start`, `stop` and `restart`,
the reading `machine list --power-status` makes, `machine rsh` and
`machine exec` each read the current version of every Secret they name in one
keyring session under the store's shared lock, and raise the missing, stale
and validation refusals a binding raises. A caBundle reaches them narrowed to
its certificate. They publish no binding and no identity reservation, so any
number of them leaves the keyring as it found it, and bounded consumers of two
contexts read together. Their keyring read lives in memory for the length of
the call and is cleared when it returns, a call ended by cancellation
included. A run a power operation or the power-status reading starts receives
that material as lent files in its job directory, which the
[process boundary](security.md#process-boundary) removes or keeps
(`TestReadCurrentReadsInOneSessionAndPublishesNothing`,
`TestBoundedConsumersOfTwoContextsReadTogetherAndLeaveTheKeyringAsTheyFoundIt`).
A bind compares the SSH keys the role table requires to differ
([remote-machine access](api/environment.md#remote-machine-access-and-install-defaults)):
the lifecycle derives, in memory, the pairs of distinct `sshKeyPair` Secrets
its blocks reference in roles that must hold different keys, at a fresh apply
from its plan and at a rebind from the frozen blocks it presents, and passes
them only in the bind or rebind request; no plan, operation or binding record
holds them. Inside the store session that already holds the material, the bind
compares the SHA-256 of each pair's public key blob, taken from its public
part or derived from its private part, and a rebind compares each replaced
Secret with the versions its binding keeps. One key in two such roles refuses
with `secret.key-shared` before anything is bound, naming the two Secrets and
their roles, never the key or its fingerprint, and remedies one of them with
the command that gives it its own key (`TestBindRefusesTwoSecretsThatHoldOneKey`,
`TestRebindRefusesARotationOntoAKeyTheBindingKeeps`). The roles come from
each block's key references; a Secret a block classes as an access
credential, Machine lifecycle keys included, is a Machine access key. Only
Secrets the operation binds or keeps are paired. A restoring apply also
compares the keys its kept steps' bindings hold, and a rebind compares with
the bindings of every block it presents and with the current version of every
Secret the operation rotates. A paired `sshKeyPair` whose public key cannot be
read, or a paired Secret of which the session holds no version, refuses with
`secret.input` naming it rather than passing unchecked
(`TestBindRefusesAKeyItCannotCompare`). A continuation reopens its binding and
compares nothing again.
Binding and release occur outside the lifecycle
operation's own store transaction, because acquisition holds the same store
lock.
[Produced material](#produced-material) is the reverse: it is published
and withdrawn only inside that transaction, through the secret area it lends.
A binding an operation froze that can no longer be reopened, because the
keyring no longer lists it or cannot read its material, is never re-bound from
current declarations or replaced by other material; the lifecycle consumer
[refuses](state-reconciliation.md#continuation-and-removal) the operation that
names it.

A bound Secret is of one of three classes. Effect material is placed in or
derived into an effect, as a disk recovery passphrase, a delivered host key or
a generated certificate is, so only its bound version proves the effect it
created. An access credential is only presented to authenticate to an endpoint
the operator owns, as a management controller's password or a provider's
kubeconfig is, and no ownership proof rests on it. A trust anchor is only
verified against, as a `caBundle` that anchors a TLS leg or the `known_hosts`
entry that pins an SSH host key is: it is never presented to an endpoint and
never rebound. Each field that references a Secret names its class, and each
capability names, for every Secret its block references, the class that
field gives it: an SSH placement's `privateKeyRef` is an access credential and
its `knownHostsRef` a trust anchor, while the
[fleet key](api/environment.md#remote-machine-access-and-install-defaults) is
effect material wherever it is named, and so is a `known_hosts` pin an effect
writes, as a storage host's pin in its cluster's tunnel
([storage](api/ceph.md)). A Secret two fields of one block name
under different classes is effect material, and a reference the capability
leaves unclassified counts as effect material (fail closed); a contract-suite
test fails when a capability this build offers references a Secret without
classifying it (`TestEveryReferencedSecretIsClassified`). All three
classes follow the binding rule above: a continuation or removal presents the
version its operation bound. An access credential rotated at its endpoint is
presented at its current version only through the recorded
[access-credential rebind](state-reconciliation.md#access-credential-rebind),
which issues a new binding version; effect material and a trust anchor refuse
it (`TestAHostRebindsNoTrustAnchor`). The one other recorded binding change is
an [administrator credential update](cli/cluster-admin-credentials.md#grafana-administrator-password)
that has proved its effect: its new version of the Secret it updated is pinned in
a new binding version that the operation record names.

A Secret declaration's fingerprint drops its provenance and covers type,
source and parameters only (D71), so an identical import from another
directory, or with its documents reordered, keeps current every stored
version. Changed declarations make retained
values stale/orphaned, never automatically import/generate/delete. Context deletion permanently removes the
verified keyring under [permanent deletion](contexts.md#permanent-deletion),
including an orphan-acknowledged deletion, which abandons the context's realized
objects but still removes its keyring. Recreating a name starts with a new
keyring and never exposes prior keyring material;
[native-side retention](#native-side-retention) lies outside the keyring.

### Bound material proof

A capability whose frozen request names Secrets proves, before registration,
every rule its worker would apply to their material, on the material the
invocation just bound or rebound: a fresh apply proves each block it plans, an
additive apply or a restore each block it adds, and a rebind each block that
presents a rebound Secret, before the first attempt. A refusal releases the
binding the invocation created or the rebind issued, so a continuation keeps
the version its operation pinned; the dry run binds nothing and proves
nothing. A capability with no rule to prove declares why; the contract suite
refuses a capability that does neither:

| Capability | Why it proves no bound material |
| --- | --- |
| `storage-ceph-image-v1` | A registry credential has no rule but the registry's login, which the step itself performs. |
| `storage-ceph-smb-v1` | Its host access Secrets are proved by the Ceph host steps, and an SMB credential has no rule but the native service's own reading. |
| `storage-ceph-replication-v1` | The host access Secrets of both clusters are proved by their Ceph host steps. |

### Effect material under a live binding

While a binding that no completed removal released pins a version of
an effect-material Secret, `secret delete` refuses with `secret.held`. The
operator can only read the current version
([D160](milestones/backlog.md#d160)). At rest, `secret set` and
`secret generate --renew` can stage a new current version when every live
holder declares a leaf it can place through an
[update member](state-reconciliation.md#update-member). The next apply
places that version in each holder in graph order. An unfinished operation
blocks replacement and names its continuation. A holder without a leaf
blocks replacement and names the smallest available take-back. If every
holder still pins the same previous version, storing its bytes again selects
that version without creating another and clears the pending update. An
unnamed generation skips a Secret that cannot renew. The command checks
custody again under the write lease.

The administrator credential update writes its new current version in one
store session and rebinds to it in a second session under the same lease.
Until the operation record names the new binding, the replaced binding
keeps the earlier version pinned. Repeating the update converges.

The lifecycle names the holds: each binding that the current operation, and
the lineage it applies or takes back, names; and, under the binding of the
member that created each step no removal proved gone and the binding presenting
it to a removal, every Secret the step references that its capability classes
as effect material or leaves unclassified (the classes the
[access-credential rebind](state-reconciliation.md#access-credential-rebind)
reads). A step a [staged destroy](state-reconciliation.md#staged-destroy) took
back holds nothing, so while trimmed a Secret only taken-back steps used
renews and the restore binds its new version
(`TestARestoreBindsTheCurrentVersionsOfWhatItsAddedStepsName`). An access credential and a trust anchor are never held, so a libvirt
host's SSH key and `known_hosts` entry renew and are replaced while it stays
applied. A block whose capability cannot name or classify its Secrets holds
every version its binding pins. A `caBundle` is never held
(`holdIndex.holder`), and a block is lent only its certificate
(`narrowCABundles`).
Every Secret a capability's plan binds is named by one of the blocks it
planned, so a block's hold never rests on another block of the lineage;
planning refuses `engine.request-defect` for a capability that binds one none of its
blocks names, a defect of the build. A binding that no registered operation
names holds every version it pins in each of these cases:

- an apply has raised its running evidence and is not yet registered;
- the binding was missing from the keyring listing the command read to compute
  the holds, which it reads before any prompt or input read;
- the lifecycle records cannot be read.

Beside a context at rest it holds nothing
(`TestRenewRefusesALiveEffectMaterialBinding`,
`TestDeleteRefusesALiveEffectMaterialBinding`,
`TestACredentialVersionOverTheRealKeyringIsCurrentPinnedAndHeldInEveryWindow`,
`TestAnUnnamedBindingHoldsWhileAnApplyRegisters`,
`TestSecretHoldsNameTheEffectMaterialACompletedApplyBound`,
`TestSecretHoldsCoverEffectMaterialAlone`,
`TestALibvirtHostBindingHoldsNeitherItsSSHKeyNorItsKnownHosts`,
`TestEveryBoundSecretIsNamedByABlockThatBindsIt`,
`TestPlanningRefusesACapabilityThatBindsASecretNoBlockNames`).

## Produced material

Produced material is confidential output a lifecycle block's proved effect
leaves, such as the administrator kubeconfig a
[completed installation](openshift-clusters.md#installation) writes, or the
copy of it a removal keeps unproved (D124, below).
It is keyed by the block that captured it and the output's name, never by a
Secret declaration. Only the lifecycle holds and withdraws it: the engine
publishes a block's outputs in one publication, withdraws exactly the
entries a done removal froze in one publication, and discards one entry, a
[credential update](cli/cluster-admin-credentials.md#monitoring-logins)'s
retained candidate that nothing holds, in one publication, through the secret area the
[Workspace lends its transaction](contexts.md#storage-locking-and-publication)
([capture and withdrawal](state-reconciliation.md#produced-material-custody)).
A recapture of equal bytes publishes nothing; different bytes of the same
effect identity replace the entry's version, and the block's entries of other
names stay. A recapture keeps the identity of the effect it proved
([produced material custody](state-reconciliation.md#produced-material-custody)).
An entry kept from a copy a removal would otherwise delete, its effect never
proved, is marked unproved in the store's record; such a copy never replaces an entry the
store holds, and a proved capture of the same entry clears the mark. No other
capture carries the mark, and only the mark makes a reveal warn
`access.unproved`. A store never initialized refuses a capture with
`secret.store.uninitialized` and holds nothing to withdraw. No secret command
lists, checks, reveals, sets, generates, deletes or matches it to a declaration
of the same name. Only these outputs are revealed, each through its named command:

| Output (block kind) | Only command | Output field | Unproved copy |
| --- | --- | --- | --- |
| `kubeconfig` (an installation) | `cluster kubeconfig` under the [explicit sensitive-output boundary](cli.md#administrator-access-export) | the custodied bytes | revealed with one `access.unproved` warning |
| `client` (a CephClient) | `cluster keyring` under the [client keyring export](cli.md#client-keyring-export) | the native keyring form | revealed with one `access.unproved` warning |
| `dashboard` (a managed CephCluster) | `cluster info --secrets` under the [storage dashboard access](cli.md#storage-dashboard-access) boundary | `passwordValue` of `dashboard` | revealed with one `access.unproved` warning |
| `monitoring` (a management gateway unit of a managed CephCluster) | `cluster info --secrets`, same boundary | `user` and `passwordValue` of each Prometheus and Alertmanager `monitoring` row | revealed with one `access.unproved` warning |
| `console-password` (an OpenShiftCluster) | `cluster info --secrets` under the [console disclosure](cli/cluster-admin-credentials.md#console-credentials) boundary | `passwordValue` of `console`, beside user `kubeadmin` | refused `access.unavailable` |
| `admin-password` (an OpenShiftCluster or managed CephCluster) | `cluster info --secrets`, under the same disclosure boundaries | `passwordValue` of `console` or `dashboard` | console refused; dashboard revealed with one `access.unproved` warning |
| `object-user` (a CephObjectUser) | `cluster info --object-user <name>`, same boundary | `accessKey` and `secretKey` of the one entry of `objectUsers` | refused `access.unavailable`, with no partial output |

The protected candidates `admin-password-update`, `prometheus-update`,
`alertmanager-update` and `grafana-update` are never revealed. An
[unfinished update](cli/cluster-admin-credentials.md#administrator-credential-updates)
refuses the disclosure of its login until repetition proves completion.
No other output is revealed: a Ceph consumer's `external-details` reach only
the consuming cluster's [placed Secret](#material-placed-in-a-cluster). Beside
these outputs, `cluster info --secrets` also reveals the Secret a managed
CephCluster's frozen monitoring unit binds as Grafana's
`/spec/initial_admin_password`, at the version the binding holds: the one the
unit applied, or the one a later credential update proved. Once the unit applied
it, the operation's binding holds that version and
[nothing replaces it](#effect-material-under-a-live-binding) but that update;
before then, with no apply owning the block, it is the current version, which the
unit will apply. The
`object-user` reveal is authorized (D183, Q100). A dashboard whose evidence
does not prove it reachable and whose password carries no mark is revealed with
`dashboard.status` `unproved` and its reason, and no warning (D183, Q101).

Produced material's parts count in `materialParts`,
rotation re-encrypts it with every other version, and it is removed with the
keyring.

## Material placed in a cluster

A declared Secret reaches a cluster by one of two routes: as a confidential
[installer input](openshift-clusters.md#installer-inputs) the installation
writes into the cluster, such as its pull secret, or as an
[owned Secret](add-ons.md#owned-secrets) of a block that binds it. For an owned
Secret the request
names the target and the mapping of parts to keys, the attempt is lent exactly
the mapped parts, and no value or value-derived digest reaches a request,
record, evidence, log, diagnostic or adapter output. A Ceph consumer's
external-cluster details reach their consuming cluster the same way, as an
owned Secret placed from the consumer block's produced material, which no
command reveals. A placed copy of either route is outside custody once created: it leaves
with a virtual cluster's disks and stays on the disks of a physical cluster's
nodes, which its context's destroy releases powered off. Rotating the declaration never
changes a placed copy; a fresh apply after a destroy places the version it
binds. A cluster's administrator kubeconfig is never placed in a cluster:
planning [refuses every produced placement source](add-ons.md#owned-secrets)
outside its closed set. The external-cluster details give the consuming
cluster's administrators the [trust extent](ceph-resources.md#cephconsumer)
of the consumer's principals, which is not isolated from other consumers of the
same Ceph cluster. A placed copy is readable by every principal its namespace grants; a GitOps
repository credential, for example, is readable by Argo CD's components in
their namespace, so a credential placed there should be one scoped to reading
that repository.

## Native-side retention

Native-side retention is confidential material a lifecycle block keeps outside
the keyring, beside the native effect that minted or consumed it, so that a lost
reply recovers that material instead of minting it again. A Ceph object user's
S3 key pair, a Ceph consumer's CephX keys and RGW key pair, an RBD mirroring
bootstrap token, a Ceph cluster's original bootstrap configuration and
administrator keyring, a physical erase's original-attempt custody and the
material an installer keeps in its [work area](openshift-clusters.md#boot-media)
are retained this way, each where its owning page places it. The Ceph registry
login, an access credential, is also retained native-side: each Ceph host
keeps it in cephadm's registry login file `/etc/ceph/podman-auth.json`, which
cephadm reads for its own image pulls, and a rebind writes it there again,
before any native pull of any block, as the
[access-credential rebind](state-reconciliation.md#access-credential-rebind)
states.

Each retained file is private under the
[filesystem rules](security.md#filesystem-and-artifact-safety), lies beneath a
path its owning block reserves on the host that runs the effect, and is reached
through held descriptors. Its reservation and identity records hold scope and
file metadata, never the material or its digest. The material reaches no
request, record, evidence, diagnostic, argument or output; what a block answers
from it enters custody as [produced material](#produced-material). Retention
is not custody: keyring encryption, rotation, `secret` commands and
`context delete --purge` never reach it. The owning block's inverse removes it
with its effect, or it goes with the hosts it lives on. A deletion that
abandons the context's objects leaves it on those hosts, and its confirmation
names it. A context recreated under the same name never adopts retention an
earlier context left.
An installer work area an earlier context of the same name left is neither
rebuilt nor handed over, as its [build receipt](openshift-clusters.md#boot-media)
records which context built it.

## Local keyring

The `secrets/` subtree is initialized during context creation, independently
of the enclosing registry format. Empty or absent means uninitialized.
Nonempty state without `store.json` resumes, through `secret encryption init`,
only when everything in it is attributable initialization evidence or an
interrupted temporary described below; inspection never repairs it.

The normal layout has one atomically replaced `store.json`, immutable
`parts/<blob-id>.enc`, immutable 32-byte `keys/<key-id>.key` and independently
updated `keys/<key-id>.usage.json`; identity reservations live inside
`store.json`.
`init.json` exists only while initialization or its cleanup is incomplete. No
permanent initialization-key dependency exists. Dirs are 0700/files 0600 beneath held
verified handles; refuse unsafe ownership/modes, links, hardlinks, special
files, traversal, mount crossings and substitutions.

| Path | Why it remains separate |
| --- | --- |
| `store.json` | Atomic authenticated metadata, identity reservations included, and exact backend selection; replaces the old selector and index files. |
| `parts/*.enc` | Immutable encrypted material, allowing metadata changes without rewriting every secret. |
| `keys/*.key` | Required local decryption keys. Remove a retired key once retained material no longer references it. |
| `keys/*.usage.json` | Durable seal reservations, including failed attempts; committing usage separately prevents retries from forgetting encryption already performed. |
| `init.json` | Temporary authenticated recovery evidence; remove after successful publication and cleanup. |

The shared canonical `store.json` envelope contains `version`
(`secretstore.RecordVersion`), `context`,
`backend`, `generation`, then backend-owned `payload`. The context member is
the owning [context's name, which is its identity](contexts.md#identity-and-selection). Local payload is closed
JSON containing `keyId`, `nonce` and `ciphertext`. Its authenticated header
selects the exact backend and binds metadata to the expected context. Resolve
only catalog implementations; backend selection cannot authorize acquisition
or effects beyond the current command. Unsupported IDs refuse before session
acquisition. The encrypted metadata contains `activeKey`, `keys`, `versions`,
`current`, `bindings`, `produced` and `reserved`. It has one closed current shape, with no
minimum-reader member or reader-version negotiation. Unknown members refuse under strict
canonical decoding (`TestMetadataRejectsReaderNegotiation`), following the
[development policy](project.md#design-priorities-and-non-goals).

Each key record stores `id` and committed `seals`; presentation derives its
active/retired state. Each immutable version stores `id`, a `sequence` of at
least one, a declaration summary (`name`, `type`, `source`, `fingerprint`), and
parts (`part`, `blobId`, `keyId`, `generation`, `size`). A produced version's
summary is `name` (its entry's), `type` `opaque`, `source` `produced` and a
`fingerprint` that is the hexadecimal SHA-256 of the canonical JSON
`{"domain":"bootwright.secret.produced.v1","block":…,"name":…}`; its
`sequence` is 1 and it holds one `value` part of one byte up to the part bound.
`produced` is always present, `[]` when empty, and holds `block`, `name` and
`version` entries, each with the optional member `unproved`, written only as
`true`, and the optional member `identity`, the non-secret identity its
producer presented ([produced material custody](state-reconciliation.md#produced-material-custody)),
one line of printable ASCII of at most 512 bytes that an unproved entry never
carries, sorted by block and then name, unique on that pair. A
produced version is reached through exactly the one entry whose block and name
its fingerprint covers, never through a current mapping or a binding.

`sequence` is the version's ordinal within its own secret, counting from one.
A new version takes one more than the highest ordinal that secret has ever
reached, so deleting a version never renumbers the ones that remain and an
ordinal keeps naming the same material for as long as it exists. The ordinal is
how a person names a version: human lists show `v<sequence>`; full `secret info`
may also show the durable identifier. The identifier remains the only durable
reference, so current mappings, bindings, and JSON or YAML metadata results
continue to carry it. `sequence` is
required and at least 1; a version without it is corrupt and refuses with
`secret.store.corrupt`. A produced version takes no ordinal from a Secret of
the same name, whose series counts its own versions alone. Compute the
declaration fingerprint from its canonical type, source and parameters at
acquisition, then authenticate the summary.
Original paths, source fields and generation options are not copied into each
version. Current mappings contain `name` and `version`; bindings contain `id`
and a sorted `versions` array. They retain whole versions for exact reopening.

AES-256-GCM uses random 12-byte nonces and 16-byte tags, capped at 2^20 seals/key.
Durably reserve the full metadata/parts budget before sealing; abandoned work
counts. Usage records contain `formatVersion`, `keyId`, `seals`, and `mac`.
Their update is independent of metadata publication, and their authenticated
count must meet the metadata's committed floor. Separate canonical metadata/part
AAD domains bind format/algorithm, context, backend, generation/key/blob IDs,
declaration fingerprint, name/type/source, logical version and part. Reconstruct
part AAD from its original immutable metadata, never current input or the newest
metadata generation. The metadata header is authenticated without storing a
second full selector inside its ciphertext.

Identity reservations are the metadata's `reserved` member: the sorted, unique
version and binding IDs the store has ever issued, each a valid `ver-` or
`bind-` ID, at most 32768 (`maxReservations`). They are encrypted and
authenticated with the rest of the metadata, so they are bound to the store's
context, backend and generation, and they preserve issued IDs after logical
removal: a new ID is drawn again while it collides with a reservation. Every
version and binding the metadata holds is reserved. A publication adds the IDs
it issues to the record it commits, so a reservation is durable exactly when
the version or binding is; an uncommitted publication issued nothing anyone
holds. A `reserved` member that is missing or `null`, out of order, duplicated,
holds another kind of ID, exceeds its cap or omits a held version or binding
refuses with `secret.store.corrupt` before any session; a changed ciphertext
fails authentication, and a record sealed for another context or copied from
another keyring is refused (`TestATamperedOrMissingReservationRecordRefuses`,
`TestAForeignReservationRecordRefuses`). A publication that would exceed the
cap refuses with `secret.store.limit` before any effect, so the cap bounds the
identities one keyring can ever issue: reservations are never retired and
rekeying does not reset them. `secret encryption status` reports the reserved
identities against the cap. The refusal's remedy is the only exit, because a
keyring cannot be emptied in place: remove what the context owns with
`bootwright destroy --context <context>`, run
`bootwright context delete --name <context> --purge` (with `--allow-orphans` to
abandon what it owns instead) and create the context again, which starts a
keyring with no reservations
(`TestAFullReservationRecordRefusesNewIdentitiesBeforeEffects`). Only a
publication issues identities: one version per secret value written (set,
generate, renew), one per produced output whose material changes, and one
binding per fresh operation registration or rebind, so an apply issues about
one binding plus the versions of the declarations it newly materializes and of
the produced outputs it captures, and a registration retried after an
interruption issues another. Only the context's deletion frees them
([record catalog](contexts.md#durable-records)). The reservations publish with
`store.json` under the exclusive lock (staged, synced, renamed, then the
directory synced); a publication killed between stage and rename leaves the
earlier record and its reservations in force, and the stage is collected
(`TestACrashBetweenStageAndRenameKeepsTheEarlierReservations`). Initialization
uses an attributable, authenticated intent recording its context, backend, attempted key/generation
identities and MAC; never adopt arbitrary partial state by filename. A
publication stage (`pending-` and 32 lowercase hexadecimal digits) in the
subtree's root or in `keys/` whose bytes are not one complete JSON value is a
temporary a killed write left: initialization recovery skips it, and cleanup
after the next durable publication removes it. A stage that holds a complete
JSON value is attributed as initialization evidence or refused.

Sync new immutable material first, then revalidate the expected metadata inode,
bytes and context under the lease. Atomic `store.json` replacement is the
visibility commit, followed by parent sync. Readers observe a complete old or
new metadata snapshot. Outcomes distinguish not committed, committed and
uncertain; post-rename failure requires inspection before retry and never
falls back. Its `secret.store.conflict` remedy, bound to the context, is to
inspect with `secret encryption status` and `secret check` before retrying, and
names `secret encryption init` as what completes an interrupted cleanup.
Rotation reencrypts current, bound and produced material under a
fresh key without changing logical IDs. Current metadata references only
required encryption keys, so retired keys cannot prevent access once no retained material needs them.

The root shared lock protects the complete reader callback; its exclusive
writer lock supplies cleanup quiescence. Before a new valid publication and
after a durable publication, collect verified unreferenced material, retired
keys/ledgers, completed initialization intent and known interrupted temporaries.
First establish the exact selected metadata's file and parent durability, then
remove only previously observed objects after revalidating their identities,
parents and context. Sync every affected directory. Preserve current/bound
versions, required recovery evidence and identity reservations. A failed or
uncertain metadata publication never authorizes postpublication cleanup.
Cleanup failure, before or after commit, refuses with `secret.store.conflict`
naming `bootwright secret encryption init --context <name>` of the store's
context as what completes it; after commit it also reports the committed
outcome; inspection reports retained artifacts
without writing. Cleanup can run at the physical ceiling without first creating
another file. Publication still reserves room for new material and metadata.

Count all artifacts including crash orphans against 256 MiB physical storage
and 32768 entries; identity reservations are no artifact and count against
their own cap. Bound both the encoded metadata file and decrypted metadata
at 8 MiB, and initialization/usage records at 64 KiB. Encoding overhead counts
toward the physical limit. Logical material/version/binding limits also apply.
Secret IDs use 128 random bits with 16 exclusive collision attempts. Limit
failure never authorizes removal of referenced material or identity evidence.

A keyring holds only the current layout: an unknown root entry, or metadata
that lacks `reserved`, refuses with `secret.store.corrupt`, with the exits
below. A `secrets/` subtree that is nonempty, holds no `store.json` this
build can authenticate, and holds anything besides attributable initialization evidence and interrupted
temporaries refuses with `secret.store.corrupt` before any session is acquired.
A lifecycle verb that meets it while reopening a binding reports a
[lost binding](state-reconciliation.md#continuation-and-removal) instead; any
other command's refusal names the one exit, because Bootwright supports no
[restore](contexts.md#format-and-restore-boundary) of a keyring: run
`bootwright status --context <name>`, which lists the objects the context
owns, then `bootwright context delete --name <name> --purge --allow-orphans`,
which abandons them where they are, and create the context again.

A `store.json` that names a backend this
build's catalog lacks refuses every access,
`secret encryption init` included, with `secret.store.implementation` before
any session, naming that backend and the remedy: destroy the context's effects
with a Bootwright build that opens the store, or abandon them with
`bootwright context delete --name <context> --purge --allow-orphans`, then
create the context again.

Threat exclusions remain root, the same OS identity, process memory and theft
of the full store with its keys. Keys share the local filesystem custody
boundary with ciphertext, so local encryption defends one case: a copy of
`store.json` and `parts/` without `keys/`, such as a partial backup or an
attached diagnostic. Its authentication also detects corruption and
substitution and binds the store to its context. Every other local account is
kept out by the store's root-only modes alone, and a backup that holds `keys/`
needs the protection of plaintext. Lost keys cannot be recovered: Bootwright
supports no [restore](contexts.md#format-and-restore-boundary) of a keyring.
There are no recovery slots, secure erase, automatic expiry, remote KMS,
import/export or FIPS claims.

## Results and failures

Check/list/info JSON and YAML have context (name/mode) and name-sorted secrets.
Info uses the list row DTO and applies its optional exact-name filter. Check
rows:
name/type/source/parts/status/nullable version/sequence; statuses
available/missing/stale/invalid. A complete negative check keeps its result and
returns 1 with one diagnostic per Secret that is not available: missing as
`secret.input`, stale as `secret.source`, and invalid with the code and reason
its validation gave. List rows: name/type/source/parts/state/nullable
currentVersion/currentSequence/boundVersions; states current/stale/orphaned.
`sequence` and `currentSequence` are the
[per-secret ordinal](cli/output.md#json-output).

Encryption status fields: initialized/nullable implementation/nullable activeKey/
keys/items. Implementation exposes type/component references/state, no paths or
config. Keys expose id/state/seals. Items reports currentVersions/boundVersions/
materialParts/reservedIdentities/identityCap/retainedArtifacts/cleanupRequired.
Uninitialized has null IDs, empty keys and zero counts, including the identity
cap. Status never prompts/unlocks/initializes/writes. Human status lists the keys
as a `KEY`, `STATE`, `SEALS` table and shows reserved identities as the count of
the cap. When cleanup is required it closes with the next step
`secret encryption init` bound to the context.

Failures use the `secret.*` codes of the
[diagnostic taxonomy](cli/output.md#diagnostic-taxonomy-and-order). Existing CLI
envelope/exit/cancellation rules apply. Every refusal about a declared or named
Secret carries the object `Secret/<name>`, for a valid name, and a remedy; a
remedy that names a command binds it to the context with `--context`. A
[confirmed replacement](#confirmed-replacement) owns the refusal of a prompt
declined or no terminal can answer. The [diagnostic certainty](cli/stops.md#stop-vocabulary)
of a `secret.store.conflict` refusal describes the publication outcome.

| Certainty | Secret store situation |
| --- | --- |
| `none` | A concurrent change, a declined or unanswerable prompt, a context that is not ready, or a publication refused before it committed. A declined prompt keeps the consumer's code. |
| `owed` | Completion or cleanup remains after a committed publication. The outstanding work can come from an earlier publication and block the requested change before it writes. Incomplete cleanup names `secret encryption init`. |
| `unproved` | The rename was observed but its durability was unproved, or the store did not report its publication outcome. The message distinguishes uncertain durability from an unknown outcome, and the remedy calls for inspection before retrying. |

Held effect material refuses with `secret.held` and certainty `none`.

A missing
or stale Secret's remedy is by its source: `secret generate --name <name>` for
a generated Secret, which re-mints missing or stale material, and
`secret set --name <name>` with the file flags of its type for a contextStore
Secret, which for `usernamePassword` is `--username <username> --password-file <path>`
and never `--password-stdin`, whatever the host's sudo policy; current material its validation refuses adds `--renew` for a generated
Secret. A name the context does not declare refuses with `secret.declaration`
and points at `secret check`. Bind classifies every requested Secret before it
reads any material, and one refusal names every missing or stale Secret at
once. Normal results, logs, diagnostics and evidence never contain material or
material digests.
