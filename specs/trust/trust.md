# Trust

- **Area:** `trust` (rules `TRUST-n`, codes `trust.*`)
- **Owns:** Where content may come from, how its identity is checked, the
  catalog, the trust in package code, and SSH host identity
- **Related:** [secrets](secrets.md), [access](access.md),
  [extensions](../core/extensions.md), [downloads](../infra/downloads.md),
  [safety](../lifecycle/safety.md)

## Model

**Content** is every file or image that a step uses and that Bootwright did
not make itself: install media, packages, container images, installers,
client tools, extensions, add-ons and Git content.

| Origin | What it is | Why it is trusted |
| --- | --- | --- |
| Declared source | An endpoint that desired state accepts for that content (see below). | The operator chose it. Bootwright reaches it over verified TLS. |
| Catalog | The controller's store of what the operator added, and of what the build ships. | Adding an entry is the operator's trust decision. The SHA-256 recorded then is the entry's identity. |

A URL names its host and an image names its registry. That endpoint is a
declared source in three cases:

- It is the vendor's default endpoint for that content.
- An object declares it as a mirror, registry or artifact server.
- A field of desired state names it as the source of that content, for
  example `MachineOS.spec.image.url`.

Trust in a source does not remove the other checks:

| Check | Who checks | Where it applies |
| --- | --- | --- |
| TLS certificate of the endpoint | Bootwright | Every declared source, Git server, cluster API, hardware controller and catalog download. |
| Package signatures (`gpgcheck`) | dnf, with the keys of a vendor or declared repository definition | Packages of the controller host and of machines. |
| Vendor signature of a client download | Bootwright, with the one declared signer that covers the file | Automatic downloads ([downloads](../infra/downloads.md)). |
| Release digest or signature of a product | The vendor's own installer or updater, or the implementation | Where the extension says so. |
| Catalog SHA-256 and size | Bootwright | At add, at use, and at `catalog verify`. |
| SSH host key | Bootwright, through OpenSSH | Every SSH connection to a machine. |

Install media, extensions and add-ons have no vendor check. The catalog
SHA-256 is their only integrity check. It proves bytes and never permits an
undeclared source.

### The catalog

The catalog belongs to the controller, and its contexts share it.

| Entry | Key | Added by | Its own rules |
| --- | --- | --- | --- |
| Extension | name and version | `extension add` | [extensions](../core/extensions.md) |
| Add-on | name and version | `addon add` | [packages](../gitops/packages.md) |
| Artifact: a file that is no package, such as install media, an installer or a client tool | name | `catalog artifact add` | this file |

Extensions and add-ons are **packages**. `controller install` adds those that
the build ships ([controller](../infra/controller.md)). In this file,
`catalog ... add` means all three commands, and the rules for an entry hold
for all three.

## Rules

### Sources

- **TRUST-1** Bootwright MUST take content only from the catalog or from a
  declared source. It MUST verify TLS to that source, unless desired state
  declares an exception for that one connection (TRUST-8).
- **TRUST-2** Bootwright MUST record content identity automatically and
  verify an optional pin where one is supported. It MUST NOT require a typed
  checksum in place of source trust or of a vendor check.
- **TRUST-3** If a planned step needs content that no catalog entry holds,
  and its reference names an endpoint that is not a declared source,
  Bootwright MUST refuse the command before any change.
- **TRUST-4** When the catalog holds an entry that a step needs, Bootwright
  MUST use it before any mirror and before the vendor's endpoint.
- **TRUST-5** Where an object declares a mirror for a kind of content,
  Bootwright MUST NOT fetch that content from the vendor's endpoint.
- **TRUST-6** If content that a step needs is not in the catalog, and its
  declared source does not answer or does not hold it, Bootwright MUST block
  the object of that step.

### TLS

- **TRUST-7** Bootwright MUST verify TLS with the controller's system trust
  and the CA bundles that desired state declares for that endpoint.
- **TRUST-8** Bootwright MUST NOT skip TLS verification for a connection
  unless desired state declares that exception for that one connection: the
  endpoint, or the one object that connects. No exception is a default.
- **TRUST-9** A plan MUST list each of these as a `trust` effect when it is
  new or changed: a declared source that is not the vendor's default endpoint,
  a declared TLS exception, and a CA bundle that verifies an endpoint. A new
  version of a `caBundle` Secret that a field names is a changed bundle. Its
  effect names every endpoint that the bundle verifies and the SHA-256
  fingerprints of the old and the new certificates.

A proxy that intercepts TLS needs a declared CA, which is then trusted for
every endpoint behind it.

### The vendor's own checks

- **TRUST-10** Bootwright MUST NOT turn off a check of a vendor tool, by a
  flag or by configuration that it writes. Only a declared TLS exception
  (TRUST-8) allows it. So it never writes `--nogpgcheck`, `gpgcheck=0`,
  `--insecure`, an insecure registry, a relaxed image policy or a forced
  update. A tool that always skips a check MAY run only where a rule says what
  Bootwright proves instead.
- **TRUST-11** Bootwright MUST NOT install a package signing key itself. A key
  reaches a host only through a vendor or declared repository definition,
  with its check on.
- **TRUST-12** The build of Bootwright MUST NOT hold a vendor key, a key
  fingerprint, a digest that approves vendor content or a token. The
  controller administrator supplies the keys that Bootwright verifies with.
- **TRUST-13** When Bootwright fills a mirror, it MUST use the vendor's
  mirror tool in a way that keeps the release signatures with the release.
  Later updates then need no forced step.

### Images

- **TRUST-14** If an image reference in desired state names the tag
  `latest`, Bootwright MUST refuse the command before any change.
- **TRUST-15** Within one operation, Bootwright MUST use one digest for each
  image tag: the digest that the tag gave at its first resolution.

### Adding to the catalog

- **TRUST-17** When `catalog ... add` adds an entry, Bootwright MUST verify the
  original file before it unpacks it, and record its SHA-256 and size. For an
  artifact it also records the resolved format, the selected member paths, and
  the size and SHA-256 of each payload. It MUST NOT execute anything from the
  file. The SHA-256 of an extension or an add-on is that of its content
  (EXTENSIONS-8), in each place: here, in `--sha256`, in `revoked` and in a
  declaration. So a package is the exception: it is read into a staging folder
  first, under the limits of TRUST-51, and gets an entry only after that
  comparison.
- **TRUST-18** If `catalog ... add` gets `--sha256` and the computed SHA-256
  differs, Bootwright MUST refuse the add.
- **TRUST-19** If `catalog ... add` gets other content under a key that the
  catalog holds, Bootwright MUST refuse the add. The same content with the same
  resolved selection changes nothing.
- **TRUST-24** When `catalog ... add` ends, Bootwright MUST print the
  recorded SHA-256, so that the operator can compare it with the value that
  the vendor or author publishes.
- **TRUST-50** `catalog artifact add` MUST select the content of a file as
  this table says, and refuse the add when it cannot.

  | Case | Selection |
  | --- | --- |
  | `--format auto` (default) | Finds tar.gz, tar.xz and ZIP by content. |
  | A raw file | Uses the format `binary`. |
  | An explicit format | Must match the content. |
  | No `--member` | The one file with the expected base name for each executable, or the one ISO or IMG for media. |
  | `--member <path>` | The exact relative path. Needed when the choice is ambiguous or the file has another name. |
  | An artifact with several outputs | `--member` once per output, as `<output>=<path>` for a renamed file. |

- **TRUST-51** Bootwright MUST refuse an archive with an unsafe or duplicate
  path, a link, a special file, a missing selection or a size over a limit.
  The limits apply before and after decompression: 10,000 entries; 1 GiB for a
  package; 3 GiB for tools, with 1 GiB per executable; 32 GiB for media.
- **TRUST-52** Bootwright MUST write only the selected files, under names that
  the controller assigns, and MUST NOT create a link. For a vendor archive, an
  extension may define one exact link that is accepted; its two names become
  two independent files with the same verified bytes.

An operator keeps the original file and the recipe that
`catalog artifact show` prints. A backup records the recipe of each approved
image, and operation state holds the pins of tools. A backup does not hold
the files: import them again with the recorded selection.

- **TRUST-20** For `catalog artifact add --from-url`, Bootwright MUST download
  the whole file over verified TLS before it records the entry.
- **TRUST-21** Bootwright MUST NOT follow a redirect of a catalog download to
  a URL that is not `https`. It verifies each hop like the first (TRUST-7).
- **TRUST-22** Bootwright MUST NOT record or print the user part or the query
  of a URL.
- **TRUST-23** Bootwright MUST accept the URL of `catalog artifact add` from
  a file with `--from-url-file <f>`, where `-` reads standard input. A
  credential in the URL then stays out of the process list and the shell
  history.

### Using and deleting an entry

- **TRUST-25** Before a step uses a catalog entry, Bootwright MUST check that
  the entry exists and has its recorded size.
- **TRUST-26** When a step reads a catalog entry in full, Bootwright MUST
  fail the step if the SHA-256 of what it read differs from the recorded one.
- **TRUST-27** When the operator runs `catalog verify`, Bootwright MUST hash
  every entry again and report each entry whose SHA-256 or size differs.
- **TRUST-28** Bootwright MUST refuse `catalog artifact delete`
  (`destroy.in-use`) while a declared object names the artifact, an installed
  record or an unfinished operation of a context uses it, or a context cannot
  be read. The message names:

  | Part | Content |
  | --- | --- |
  | The context | And why it cannot be read, if so. |
  | The use | The object `Kind/name` with the repository or `blueprint` commit that declares it, the record, or the operation. |
  | The way out | Remove that use, or run `context delete --name <context>`, where `--abandon` gives the context up with what it owns. Then run the same command again. |

The deletion of a package has the same protection (EXTENSIONS-17,
PACKAGES-35).

### Package code

Code of an extension or an add-on is **trusted code**. It runs only after a
person accepted exactly its archive (TRUST-54), and only with the rights that
the archive states ([PROTOCOL-12](../core/protocol.md)). These limits stop a
mistake. They do not make a hostile package safe: read what you accept.

- **TRUST-54** Bootwright MUST run code of a package, also a pure operation or
  an observer, only after a person accepted that package for this controller.
  The build accepts what it ships, and the entry keeps that acceptance when a
  later build ships another version. For any other, `extension add`
  and `addon add` MUST show a `trust` effect before they write the
  entry, and record in it who accepted and when. The effect names:

  | Part | Content |
  | --- | --- |
  | The package | Name, version, SHA-256 and origin. |
  | What it adds | The kinds that it serves and its gates, or the target and the capabilities of an add-on. |
  | Its rights | Each right of PROTOCOL-12 that it states, marked when the last accepted version did not have it. A right on machines is shown with "root on this controller when the object is placed here", and `leftovers` with "root on this controller". Each play that runs on `localhost`. Each role of TRUST-46 that it can fill. |
  | What it needs here | Client tools and host packages. |

  An author who runs `extension check` on a folder accepts its code
  for that run only, under their own account (EXTENSIONS-7).
- **TRUST-29** Bootwright MUST run only the add-on identity that the pinned
  `blueprint` commit of the operation selects, and only the active version of an
  extension (EXTENSIONS-5). `operation resume` uses the recorded identity, and
  so does a recovery, except under STATE-56 and STATE-109. `leftovers` of
  EXTENSIONS-17 runs from the version that it asks about. The `undo` of an
  add-on run uses its recorded package and binding. For an `apply` or a removal
  of an object of an extension, EXTENSIONS-11 holds.
- **TRUST-55** Bootwright MUST NOT run code of a package whose SHA-256 is in
  `revoked` of `tools.json`, whatever accepted it before: not in new work, a
  continuation, an `undo` or after a restore. It blocks what needs the package
  (`trust.content-unavailable`), and no other version replaces it by itself.
  `controller trust revoke` names each context, object and unfinished
  operation that uses the package.
- **TRUST-57** Bootwright MUST read `revoked` right before each call of
  package code. A call that already runs goes on to its end; `controller trust
  revoke` names its operation, so that the operator can interrupt it. While
  `tools.json` is unsafe or invalid (CONTROLLER-34), no call starts.
- **TRUST-43** Bootwright MUST NOT present the rights of a call as more than
  they are. A call with the right `root` can read the keyring, and its key, of
  every context on the controller. Any other call can misuse what it was lent,
  and can connect to any address when it has the network. Only its deadline
  limits the memory, the processes and the disk that it uses. Contexts
  separate data, not privilege. Stronger limits are later work (DEC-102).
- **TRUST-44** Bootwright MUST list as a `trust` effect the first run in a
  context of an add-on identity (name, version and SHA-256) that the build
  does not ship, and each run whose binding names another identity than its
  record. The effect names the binding, the target, the old and the new
  SHA-256, and each play that runs on `localhost`. If Bootwright cannot read
  which identities its build ships, it treats none as shipped. An extension
  needs none: TRUST-54 holds for every context, with the exception of
  EXTENSIONS-12.
- **TRUST-56** Until the first use of a package in a context has the consent
  that TRUST-44 or EXTENSIONS-12 asks for, Bootwright MUST run no code of it
  there, except a pure operation of an extension. The plan that asks shows each
  step that needs its code with the decision `observe`. Bootwright records that
  consent, never asks for it again, and then observes and decides those steps. A
  sensitive effect that it finds only then stops for new
  [consent](../lifecycle/consent.md).
- **TRUST-46** Bootwright MUST admit an extension or an add-on that fills a
  role of this table like any other, whether or not the build ships it. Where
  a `trust` effect asks for it (TRUST-54, TRUST-44), and in each plan that uses
  an extension that the build does not ship (EXTENSIONS-12), Bootwright MUST
  also name the role and what the role gets.

  | Role | What it gets |
  | --- | --- |
  | GitOps engine | Administration of the cluster that it runs on, and the Git read login of its projects. |
  | Git server | The management login of the server, and the grants that it issues, with write access. |
  | Cluster, or change of a cluster's release | Administration of that cluster. |
  | Machine provider that runs on a cluster | Administration of that cluster. |
  | Export from one cluster to another | An administration login of the source cluster. |
  | Install or update of a machine's operating system | Root on that machine, and its host lock. |

- **TRUST-53** Bootwright MUST take a role only from what the descriptor
  states: the interface that it implements, the capability that it delivers
  or its `spec.role` (PACKAGES-71). A package name never gives a role, a right
  or a different check.

So an add-on that the build does not ship is accepted twice: for the controller
when it is added, and for each context at its first use there (DEC-121). An
extension is accepted once, or twice with `approval: independent` (DEC-213).

### Identity and changed content

- **TRUST-30** For each operation, Bootwright MUST record each content item
  that it used: the declared reference, the source and the identity. The
  identity is the digest of an image, the repository and commit of Git
  content, the full identity and checksum of a system package, or the SHA-256
  of a file or an archive. A record never holds a secret value (SECRETS-1).
- **TRUST-31** When a reference resolves to different content, Bootwright
  MUST show both identities and the affected consumers
  (`trust.content-changed`). A new plan needs explicit acceptance of the
  changed identity as a `trust` effect. A continuation or a recovery MUST use
  its pinned identities or block (`trust.content-unavailable`).
- **TRUST-32** Before use, Bootwright MUST compare a package with every
  recorded identity for that name and version, also from restored evidence.
  Other content under the same name and version MUST refuse the operation before
  any step (`trust.package-changed`). This holds too after an entry was
  deleted and added again, and on another controller.

### Git content is data

- **TRUST-33** Bootwright MUST pass every value from Git or from a binding to
  a playbook or program as data, and MUST NOT evaluate it as a template.
- **TRUST-34** When Bootwright builds a step folder on the controller, it
  MUST build it without network access, remote bases or exec plugins. This
  includes the bootstrap set, the compatibility check and the sync back.
- **TRUST-35** Bootwright MUST NOT write the catalog, the keyring, the
  host-key trust, the context id or a `SessionAccessPolicy` to a Git
  repository.

Bootwright treats a commit of `blueprint` as the operator's own input,
whoever made it. A person who can write there administers everything that
Bootwright drives. So:

- Protect the branch and require review.
- Let only administrators merge into the folder that the engine watches.
- For delegated content, limit each [project](../gitops/engine.md) to its
  source, namespaces and kinds.
- Treat administration of the cluster that runs the Git server as
  administration of every repository on it.
- Keep recovery material outside that boundary.

### Host identity

Bootwright knows the host key of a machine before it connects, and gives
OpenSSH only that key. For a machine that it installs, it makes the host keys
and gives them to the installer ([os](../infra/os.md)). A `provided` machine,
and an installed one whose context lost its host-key trust, gets its key
through `machine trust`. The host-key trust belongs to the context and is part
of its backup. A Machine with `spec.access.local` has no host key.

- **TRUST-36** Bootwright MUST open an SSH connection to a machine only when
  the host key that the machine shows equals the key in the context's
  host-key trust.
- **TRUST-37** If a machine shows another host key than the trusted one, or
  the context has no trusted key for it, Bootwright MUST block that machine
  before it sends the machine any credential.
- **TRUST-38** When the operator runs `machine trust`, Bootwright MUST show
  the fingerprint of each machine's host key as a `trust` effect before it
  records the key. The operator compares it with the machine's console.
- **TRUST-39** If `machine trust` would record a host key that the context
  already trusts for another Machine, Bootwright MUST refuse the command.
- **TRUST-45** Bootwright MUST refuse supplied or declared host-key material
  (`trust.identity`), before it records any key, unless it is exactly one
  complete host key of an accepted type. It also refuses a known-hosts entry
  that is hashed, a pattern, a marker, or bound to another address than the
  Machine's SSH address.
- **TRUST-40** When Bootwright installs a machine, it MUST replace the
  machine's entry in the host-key trust with the host keys that it made for
  that install.
- **TRUST-41** When Bootwright drops the records of a Machine, it MUST remove
  that Machine's entry from the host-key trust. A later machine with the same
  name is then never accepted with an old key.

## Diagnostics

The codes of signatures and provenance are in
[downloads](../infra/downloads.md).

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `trust.source-not-declared` | refused | TRUST-3 | Declare the endpoint as a source, or add the file with `catalog artifact add`. Then run the command again. |
| `trust.content-unavailable` | blocked | Required content is missing, incompatible, changed, revoked or not approved, a catalog entry has no recorded provenance, or `tools.json` or a key file is unsafe or invalid (TRUST-4, TRUST-6, TRUST-31, TRUST-55, TRUST-57, TRUST-47, TRUST-48, TRUST-49, CONTROLLER-19, CONTROLLER-23, CONTROLLER-34, CONTROLLER-39, CONTROLLER-40, CONTROLLER-48, CONTROLLER-53). | Run `bootwright controller check` for the selected context. Verify the named source, version and digest. Approve the download with `bootwright controller trust approve --artifact <name>`, declare its vendor's key with `bootwright controller trust signer add`, or import the file with `bootwright catalog artifact add`. Delete a named entry without provenance with `bootwright catalog artifact delete` and add it again; a context that uses it must release it first. Repair the named file of `/etc/bootwright` when it is unsafe. Restore existing pins, or preview `bootwright apply --dry-run`. For a revoked add-on, name another version in `blueprint`; for a revoked extension, `extension add` another one; then run `bootwright apply`; for its `undo`, retain the content or remove it with the vendor's tools. |
| `trust.tls-verification-failed` | failed | TLS verification of an endpoint failed (TRUST-7). | Declare the CA bundle of the endpoint, or correct the endpoint. Then run the command again. |
| `trust.latest-tag` | refused | TRUST-14 | Name another tag, or a digest, in the input file. Then run the command again. |
| `trust.sha256-mismatch` | refused | TRUST-18 | Check the file and the value. Then run `catalog ... add` again with the right file. |
| `trust.catalog-key-taken` | refused | TRUST-19 | Add the bytes under a new version or name, or run `catalog ... delete` first. |
| `trust.catalog-entry-changed` | failed | TRUST-25, TRUST-26, TRUST-27 | Run `catalog ... delete`, then `catalog ... add` with the right file. Then run the command again. |
| `trust.content-changed` | note | TRUST-31 | Review the changed identity before you accept a new plan. |
| `trust.package-changed` | refused | TRUST-32 | Restore the pinned package, or move to a new version. |
| `trust.signer-fingerprint-mismatch` | refused | CONTROLLER-49: `--fingerprint` is not a full fingerprint, or differs from that of the key. | Read the full fingerprint on the vendor's key page, not in the key file. If it still differs, the file is not the vendor's key: get the key again. |
| `trust.signer-key-refused` | refused | CONTROLLER-49: the key file has no or several keys, a second armor block, an armor line in its text or private key material, or the key is expired, revoked or cannot sign. | Get the vendor's current public signing key, one per file, and run `controller trust signer add` again. Never supply a private key. |
| `trust.signer-key-unsupported` | refused | CONTROLLER-49: the `gnupg2` of the controller cannot verify the algorithm of the key. | Declare another key that the vendor publishes for the same content, or move the controller to a host release that supports it. |
| `trust.identity` | refused | TRUST-45 | Supply one complete host key line for the Machine's SSH address, as its console shows it, and repeat the command. |
| `trust.host-key-not-trusted` | blocked | TRUST-37, or a session meets a host key that is not trusted ([access](access.md)). | Check the machine. Then run `machine trust --name <m>` and accept the fingerprint. |
| `trust.host-key-shared` | refused | TRUST-39 | Check both machines and give each its own host key. Then run `machine trust` again. |
