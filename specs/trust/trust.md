# Trust

- **Area:** `trust` (rules `TRUST-n`, codes `trust.*`)
- **Owns:** Declared sources, TLS verification, catalog integrity, SSH host identity and
  administrative boundaries
- **Related:** [services](../base/services.md), [secrets](secrets.md),
  [access](access.md), [safety](../lifecycle/safety.md)

## Model

Content is every file or image that a step uses and that Bootwright did not
make itself. This covers OS media, RPM packages, container images, installers,
client tools, add-on packages and Git content.

Source trust and content identity serve different purposes. Optional
[media checksums](../base/os.md#machineimage) and catalog hashes verify
bytes. They grant no authority to use an undeclared source.

| Origin | What it is | Why it is trusted |
| --- | --- | --- |
| Declared source | The vendor's default endpoint; a mirror, Satellite, registry or artifact server that an object declares; or an endpoint that a field names as the source of that content. | The operator chose it in desired state. Bootwright reaches it over verified TLS. |
| Catalog | The controller's store of packages and artifacts that the operator added. | Adding an entry is the operator's trust decision. The SHA-256 recorded at that moment is the entry's identity. |

Trust by source does not remove every check. The table says what is checked,
and who checks it.

| Check | Who checks | Where it applies |
| --- | --- | --- |
| TLS certificate of the endpoint | Bootwright | Every declared source, the Git server, cluster APIs, BMCs, catalog downloads. |
| RPM signatures (`gpgcheck`) | dnf, with the keys of a vendor or declared repository definition | Host packages, Ceph packages. |
| Ceph and platform package signatures | Bootwright, with the public keys that the controller administrator supplies (TRUST-42) | Packages of a Ceph install. |
| Release digest of an OpenShift version | The vendor's installer for that version | Every OpenShift install. |
| Release signatures | The cluster's own updater | Every OpenShift upgrade. |
| Vendor signature of a client download | Bootwright, through `gpgv`, with the one declared signer whose scope covers the file (TRUST-47) | Automatic client downloads ([controller](../base/controller.md)). |
| Catalog SHA-256 and size | Bootwright | At add, at use, and at `catalog verify`. |
| SSH host key | Bootwright, through OpenSSH | Every SSH connection to a machine. |

Some things are not checked. Bootwright verifies no signature itself,
except the Ceph and platform package signatures of TRUST-42 and the vendor
signatures of client downloads (TRUST-47). Both use keys that the controller
administrator supplies. Its build holds no vendor key, fingerprint or
digest of vendor content (TRUST-12). An optional `--sha256` on catalog admission verifies operator-supplied
bytes. The catalog computes identities even when that flag is absent. Install media and add-on packages
have no vendor check, so the catalog SHA-256 is their only integrity check.

Bootwright's own build is fixed when it is made: its code, its Ansible runtime
and the default add-ons. The build asks nothing of the operator.

## Rules

### Sources

- **TRUST-1** Bootwright MUST take content only from the catalog or from a
  declared source. It MUST verify TLS to that source, unless desired state
  declares an exception for that one connection (TRUST-8).

- **TRUST-2** Bootwright MUST record content identity automatically.
  Verify optional pins where supported. Never require a manually entered
  checksum as a substitute for source trust or vendor verification.

A reference in desired state names an endpoint. A URL names its host, and an
image names its registry. The endpoint is a declared source in three cases:
it is the vendor's default endpoint for that content; an object declares it
as a mirror, Satellite, registry or artifact server; or a field of desired
state names it as the source of that content, for example
`MachineImage.spec.url` or `CephCluster.spec.sources.packageRepository.url`.

- **TRUST-3** If a planned step needs content that no catalog entry holds,
  and its reference names an endpoint that is not a declared source,
  Bootwright MUST refuse the command before any change.

- **TRUST-4** When the catalog holds an entry that a step needs, Bootwright
  MUST use that entry before any mirror and before the vendor's endpoint.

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
  endpoint, or the one object that makes the connection.

No exception is a default. The field that declares an exception belongs to
the kind of the endpoint or of the object that connects.
[Machines](../base/machines.md) owns the BMC modes.

- **TRUST-9** When a plan uses a declared source that is new or changed and
  is not the vendor's default endpoint, or a new or changed declared TLS
  exception, Bootwright MUST list it as a `trust` effect. A new or changed
  CA bundle that verifies an endpoint is also a `trust` effect. This
  includes a new version of a `caBundle` Secret that a field names, for
  example a `trustBundleRef`. The effect names every endpoint that the
  bundle verifies and the SHA-256 fingerprints of the old and the new
  certificates.

A proxy that intercepts TLS works only when its CA is declared. Bootwright
then trusts that CA like any other declared CA, for every endpoint that goes
through the proxy.

### The vendor's own checks

- **TRUST-10** Bootwright MUST NOT turn off a check of a vendor tool, by a
  flag or by configuration that it writes. The only exception is a TLS
  exception that desired state declares for one connection (TRUST-8).

Bootwright never writes `--nogpgcheck`, `gpgcheck=0` or `--insecure`. It
never writes an insecure registry or a relaxed image policy. It never sets
`force: true` on an OpenShift update ([versions](../gitops/versions.md)).

- **TRUST-11** Bootwright MUST NOT install an RPM signing key itself. A key
  reaches a host only through a vendor or declared repository definition,
  with its check on.

- **TRUST-42** Before a Ceph step changes a host, Bootwright MUST read
  the public keys that verify its packages from two directories that the
  controller administrator supplies: the vendor keys in
  `/etc/bootwright/trust/rpm/ceph` and the operating system keys in
  `/etc/bootwright/trust/rpm/platform`. Each directory and each file in it
  is root-owned, not writable by group or other, and reached through no
  symbolic link. Each directory holds one to eight ASCII-armored public key
  files ending in `.asc`, each at most 64 KiB. If a directory is missing,
  empty or holds more than eight files, or a file fails a check, Bootwright
  MUST block that step before any host change
  (`compatibility.source-unknown`). Bootwright uses these keys only to verify
  package signatures. It never writes them to Git or to the RPM keyring of
  a host.

- **TRUST-12** Bootwright MUST NOT embed a vendor key, a key fingerprint, a
  digest that approves vendor content or a token in its build.

- **TRUST-13** When Bootwright fills a mirror, it MUST use the vendor's
  mirror tool in a way that keeps the release signatures with the release.

[Services](../base/services.md) owns the fill. The updater then needs no `force`.

### Images and releases

An image reference in desired state names a tag or a digest.

- **TRUST-14** If an image reference in desired state names the tag
  `latest`, Bootwright MUST refuse the command before any change.

- **TRUST-15** Within one operation, Bootwright MUST use one digest for each
  image tag: the digest that the tag gave at its first resolution.

- **TRUST-16** Bootwright MUST install an OpenShift cluster only from the
  release that the vendor's installer of the version that the operation
  installs names ([versions](../gitops/versions.md)).

The operator declares only `release.version` and `release.channel`
([openshift](../base/openshift.md)). No input file and no Git content names a
release image for an install. An upgrade goes through the cluster's own
updater, which checks the release signatures
([versions](../gitops/versions.md)).

### The catalog

The catalog belongs to the controller, and its contexts share it. It holds
packages ([packages](../gitops/packages.md)) and artifacts. An artifact is a
file that is not a package: OS install media, an installer or a client tool.
`controller install` adds the default add-ons that ship inside the Bootwright build
([controller](../base/controller.md)).

The key of a package is its name and version. The key of an artifact is its
name. In this section, `catalog ... add` means both `catalog addon add` and
`catalog artifact add`.

- **TRUST-17** When `catalog ... add` adds an entry, Bootwright MUST record
  its SHA-256 and its size. For artifacts, record the resolved format,
  selected member paths, payload sizes and SHA-256 values. Verify the
  original file before unpacking. Never execute a tool during import.

  `--format auto` (default) detects tar.gz, tar.xz and ZIP by content.
  A raw file uses `binary`. An explicit format MUST match. Select a unique
  basename per executable or a single ISO or IMG for media. Use an exact
  relative `--member` path to resolve ambiguity or a different filename.
  For paired clients repeat the flag once per output, using `oc=path`
  and `kubectl=path` for renamed files. Reject unsafe or duplicate paths,
  links, special files, missing selections and oversized expansions.
  For the Red Hat client tar only, accept a root-level `kubectl` hard
  link naming the preceding verified regular `oc` member. Materialize
  two independent files from the same bytes. Never create a link.
  Write only selected files under controller-assigned names. Limit packages
  to 10,000 entries, 3 GiB for tools (1 GiB per executable) and 32 GiB for
  media. The package limits apply before and after decompression.

- **TRUST-18** If `catalog ... add` gets `--sha256` and the computed SHA-256
  differs, Bootwright MUST refuse the add.

- **TRUST-19** If `catalog ... add` gets other bytes under a key that the
  catalog holds, Bootwright MUST refuse the add.

Reimport is idempotent only with the same bytes and resolved selection.
Retain the original file and the recipe from `catalog artifact show`
for recovery. The backup manifest records the recipe for each approved
catalog image. Tool pins travel with operation state. Backups exclude
the downloaded files. Reimport them with the recorded selection.

- **TRUST-20** When the operator runs `catalog artifact add --from-url`,
  Bootwright MUST download the whole file over verified TLS before it records
  the entry.

- **TRUST-21** Bootwright MUST NOT follow a redirect of a catalog download to
  a URL that is not `https`.

Each hop of a redirect is verified like the first one (TRUST-7).

- **TRUST-22** Bootwright MUST NOT record or print the user part or the query
  of a URL.

- **TRUST-23** Bootwright MUST accept the URL of `catalog artifact add` from
  a file with `--from-url-file <f>`, where `-` reads standard input.

The operator gives a URL with a credential this way. The credential then stays
out of the process list and the shell history.

- **TRUST-24** When `catalog ... add` ends, Bootwright MUST print the
  recorded SHA-256.

The operator may compare it with the value that the vendor publishes.
`catalog artifact list --detailed` shows each artifact with its SHA-256, size and origin.

- **TRUST-25** Before a step uses a catalog entry, Bootwright MUST check that
  the entry exists and has its recorded size.

- **TRUST-26** When a step reads a catalog entry in full, Bootwright MUST
  fail the step if the SHA-256 of the bytes it read differs from the
  recorded one.

- **TRUST-27** When the operator runs `catalog verify`, Bootwright MUST hash
  every entry again and report each entry whose SHA-256 or size differs.

- **TRUST-28** If an object that a context declares names an artifact,
  Bootwright MUST refuse `catalog artifact delete` for that artifact with
  `destroy.in-use` ([destroy](../lifecycle/destroy.md)). So it does while
  an installed record or an unfinished operation of a context uses it, or a
  context cannot be read. The refusal names the context and the use: the
  object `Kind/name` and the repository or blueprint commit that declares
  it, the record or the operation, or why the context cannot be read. It
  says to remove that use, or to delete the context with
  `context delete --name <context>`, where `--abandon` gives it up with what
  it owns, and then to run the same command again.

### Signers

A signer is a vendor's OpenPGP signing key that the controller administrator
declares in `/etc/bootwright/tools.json` with `controller trust signer add`
([CONTROLLER-34](../base/controller.md), DEC-134). A fresh controller has no
signer, and the build holds none (TRUST-12, DEC-138). A signer lets
Bootwright download a new release of a client, for example a patch with a
security fix, without a new Bootwright build and without a digest typed for
each file. Its scope is the tool families it may approve and the download
origins it covers, and its layout says where its vendor publishes the
signatures ([controller](../base/controller.md#signed-downloads-and-the-trust-commands)).

- **TRUST-47** Bootwright MUST let a signer approve only a file of a family
  in its `tools`, fetched with the files of its layout from a host in its
  `origins`, after redirects, and only after the checks of CONTROLLER-47
  pass. It MUST verify with that one signer's key and MUST NOT try another
  signer when the file is out of every signer's scope or a check fails. A
  file out of scope is unapproved (`trust.content-unavailable`), and a
  failed check blocks (`trust.signature-failed`). A digest in `revoked` refuses the
  file even when its signature is good (CONTROLLER-39).
- **TRUST-48** When Bootwright admits a file that a signer approved to the
  catalog, it MUST record its provenance with the entry: the signer name
  and fingerprint, the layout, the host and URL path that each fetched file
  was finally read from after redirects, without user part or query
  (TRUST-22), and the bytes and SHA-256 of the checksum list, if any, and
  of the signature, which for a `signedList` is the signed message. For a
  FIPS installer extracted from a release image that a signer approved
  (CONTROLLER-53), the list names `release.txt` instead of the entry's
  file, and the record adds the bytes and SHA-256 of `release.txt` and
  the release image digest. An
  entry that a `downloads` digest approved records that digest, and an
  entry that `catalog ... add`
  admitted records that admission. `catalog artifact show` prints the
  provenance without the signature bytes. An entry without recorded
  provenance MUST NOT be used: every read of the entry, `catalog verify`
  included, refuses it (`trust.content-unavailable`) and names
  `catalog artifact delete` followed by `catalog artifact add` as the
  remedy, and says that a context that uses the entry must release it
  first (TRUST-28). Only `catalog artifact delete` still removes it.
- **TRUST-49** `catalog verify` MUST, for each entry with signer
  provenance, check the recorded list and signature against their recorded
  SHA-256, check that the list still names the entry's file with the
  entry's SHA-256, or, for a release image approval, names `release.txt`
  with its recorded SHA-256, whose recorded bytes have that SHA-256 and
  still name the recorded release image digest under CONTROLLER-53 for the
  version of the entry's name, while the list names a file of that version
  and the entry's recorded source is the release repository at that
  digest, and,
  while a signer with the recorded fingerprint is
  declared, verify the recorded signature again under CONTROLLER-47; a
  signed message MUST again give exactly the recorded list. A mismatch or
  a bad signature MUST be reported (`trust.provenance-changed`).
  When no declared signer has the recorded fingerprint, its key file is
  unusable under CONTROLLER-34, or its key has since expired, it reports
  that the signature can no longer be checked, as a note
  (`trust.provenance-unchecked`), and the entry stays usable until its
  digest is revoked. A revoked key is a bad signature. An installer that
  Bootwright extracted from a release image carries no signature of its
  own: its bytes are attested by the extraction from the approved image,
  and `catalog verify` says so as a note (`trust.provenance-extracted`).
  When `revoked` holds the release image digest that approved it, by
  `releaseImages` or by a signer, the entry is unusable and
  `catalog verify` reports it (`trust.content-unavailable`).

The signer's approval is a decision made once, when the file is admitted.
Removing a signer stops new downloads in its scope, not the use of what it
already approved: `controller trust revoke` blocks bytes. A vendor's
signature says that the vendor published the file, not that the file is
safe now. A signed list for an older version with a known vulnerability
still verifies. The declared release version selects the file, and
`controller trust revoke` blocks bytes that must not be used. No rule is
keyed to a version (DEC-32).

These limits are accepted. `gpg` and `gpgv` run as root, in an empty
private home directory and without fetching anything themselves, on files
fetched from the network:
a flaw in their parsers is a flaw of the controller, so the host's
`gnupg2` updates are part of its upkeep. Each family has one fixed host,
and at most one signer covers a family on a host, so one key approves a
family's downloads: a vendor that signs with two keys at once, or rotates
to a new key, needs the signer added again with the key that signs the
release to be downloaded. There is no version floor: a signer approves any
release of its families that the declared version selects, older ones
included.

### Add-on packages

- **TRUST-29** Bootwright MUST run only the package identity authorized by
  the binding in the operation's pinned `blueprint` commit. A retry, recovery
  or `undo` of an earlier run uses its recorded binding and package identity.

- **TRUST-43** Bootwright MUST treat package code as trusted controller
  code: its playbooks run with Bootwright's rights, on the controller and on
  the targets. A `localhost` play runs as root on the controller
  ([PACKAGES-17](../gitops/packages.md)). Until DEC-102 (later) gives
  playbooks an isolated runner, such a play can read the keyring and the
  keyring key of every context on the controller. Contexts separate data,
  not privilege. So a person who can add packages and write bindings can run
  any code on the controller and the targets.
- **TRUST-44** Bootwright MUST list as a `trust` effect the first add-on run
  in a context of a package identity (name, version and SHA-256) that the
  Bootwright build does not ship, and every add-on run whose binding now
  names another package identity than its record. The effect names the
  binding, the target, the old and the new SHA-256 and each play of the
  package that runs on `localhost`. The catalog is shared by all contexts,
  so this consent is asked in each context at the first run, not at
  `catalog addon add`. See DEC-121. TRUST-46 refuses some packages instead.
- **TRUST-46** At admission, Bootwright MUST refuse each `AddonBinding`
  whose package delivers `gitOpsEngine`, or whose name has a shipped
  package role, unless the package's SHA-256 is the one that the build
  ships for that capability or role (`trust.package-untrusted`). The roles
  are `ClusterRelease` (`openshift-release`), `CephReleaseTransition`
  (`ceph-upgrade`), `ExternalCephExport` (`fdf-external-ceph`) and
  `HostUpdate` (`rhel-update`, whose observer holds the host lock of OS-68).
  Bootwright derives the shipped SHA-256 values from its embedded catalog.
  A missing descriptor or an unreadable embedded catalog also refuses. Code
  that Bootwright runs for these packages witnesses objects that only the
  shipped bytes are known to produce, so consent cannot replace the match.
  A same-name copy with other bytes gets no role.

### What is recorded

- **TRUST-30** For each operation, Bootwright MUST record each content item
  that the operation used, with its declared reference, its source and the
  identity it got.

Record the digest of an image, the repository and commit of a Git revision,
the full package identity and checksum of an RPM, or the SHA-256 of a file
or add-on archive.
[State](../lifecycle/state.md) keeps these records on the controller, with
the operation. They never hold a secret value (`SECRETS-1`).

### Changed content

- **TRUST-31** When a reference resolves to different content, Bootwright
  MUST show both identities and the affected consumers (`trust.content-changed`).
  A new plan requires explicit acceptance of the changed source identity
  as a `trust` effect. A continuation or recovery MUST use its pinned
  identities or block (`trust.content-unavailable`).
- **TRUST-32** Before use, Bootwright MUST compare a package with recorded
  identities for that name and version, including restored evidence. Other
  bytes under the same identity MUST refuse the operation before any step
  (`trust.package-changed`). Supply the original bytes or review a
  [new version](../gitops/git.md).

This rule also applies after deleting and re-adding an entry or changing
controllers. A trusted source can publish a new release. Trusting the source
does not make different files interchangeable.

### Git content is data

- **TRUST-33** Bootwright MUST pass every value from Git or from a binding to
  a playbook as data, and MUST NOT evaluate it as a template.

- **TRUST-34** When Bootwright builds a step folder on the controller, it
  MUST build it without network access, remote bases or exec plugins.

This holds for every such build: the bootstrap set, the compatibility check
and the sync back.

### Who administers what

Bootwright treats a commit of `blueprint` as the operator's own input,
whoever made it. A person who can write to `blueprint` administers
everything that Bootwright drives: machines, clusters, sources, exceptions
and bindings. Protect the branch and require review. Restrict merge rights
on the watched Application directory to administrators. For delegated
content, limit each [project](../gitops/engine.md) to its authorized source,
namespaces and kinds. Treat administration of the server's hosting cluster
as administration of all repositories on it. Keep recovery material outside
that trust boundary.

- **TRUST-35** Bootwright MUST NOT write the catalog, the keyring or the
  host-key trust to a Git repository.

The context id ([safety](../lifecycle/safety.md)) and `SessionAccessPolicy`
([access](access.md)) never go to Git either.

### Host identity

Bootwright knows the host key of a machine before it connects to it by SSH.
It gives OpenSSH only that key. For a machine that Bootwright installs,
Bootwright makes the host keys and gives them to the installer
([os](../base/os.md)). Any other machine gets its key through
`machine trust`. This covers a `provided` machine, and an installed machine
whose context lost its host-key trust ([state](../lifecycle/state.md)). The
host-key trust belongs to the context and is part of its backup.

- **TRUST-36** Bootwright MUST open an SSH connection to a machine only when
  the host key that the machine shows equals the key in the context's
  host-key trust.

- **TRUST-37** If a machine shows a host key other than the trusted one, or
  the context has no trusted key for it, Bootwright MUST block that machine
  before it sends the machine any credential.

A Machine with `spec.access.local` is reached without SSH and has no host key.

- **TRUST-38** When the operator runs `machine trust`, Bootwright MUST show
  the fingerprint of each machine's host key as a `trust` effect before it
  records the key.

The operator compares the fingerprint with one read from the machine's
console before accepting it.

- **TRUST-39** If `machine trust` would record a host key that the context
  already trusts for another Machine, Bootwright MUST refuse the command.

- **TRUST-45** If host-key material that the operator supplies or the
  desired state declares is not exactly one complete host key of an accepted
  type, or is a known-hosts entry that is hashed, a pattern, a marker, or
  bound to another address than the Machine's SSH address, Bootwright MUST
  refuse it (`trust.identity`) before it records any key.
- **TRUST-40** When Bootwright installs a machine, it MUST replace the
  machine's entry in the host-key trust with the host keys that it made for
  that install.

- **TRUST-41** When Bootwright drops the records of a Machine, it MUST remove
  that Machine's entry from the host-key trust.

So a later machine under the same name is never accepted with an old key.

## Scenarios

### TRUST-S1 An install from the vendor's source

Proves: TRUST-1, TRUST-7, TRUST-16, TRUST-30.

- Given `ocp-east` declares release `4.22.22` and no image mirror
- When the operator runs `bootwright apply`
- Then Bootwright installs from the release that the vendor's installer for
  `4.22.22` names
- And each fetch goes over TLS that is verified against the system trust
- And the operation records each image with its source and its digest

### TRUST-S2 Content from an endpoint that is not declared

Proves: TRUST-3.

- Given the binding `ceph-upgrade-01` names its `image` on
  `registry.example.test`
- And no `Registry` object, no vendor default and no field declares that
  registry as a source, and the catalog has no entry for it
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `trust.source-not-declared` before any change

### TRUST-S3 Other bytes under a catalog key

Proves: TRUST-19.

- Given the catalog holds the package `gitlab` version `0.2.0`
- When the operator runs `catalog addon add` with a changed
  `gitlab-0.2.0.tar.gz`
- Then Bootwright refuses with `trust.catalog-key-taken`
- And the catalog entry and its SHA-256 do not change

### TRUST-S4 A package added again on a new controller

Proves: TRUST-32.

- Given a restored operation records the SHA-256 of `gitlab` `0.2.0`
- And the new controller's catalog holds different bytes for that version
- When an operator runs `bootwright apply` with a binding to that package
- Then Bootwright refuses with `trust.package-changed` and both identities
- And it starts no playbook

### TRUST-S5 A tag that moved

Proves: TRUST-15, TRUST-31.

- Given `ceph-stretch` names its image by the tag `v9.9.1-27200`
- And the vendor rebuilt that tag after the last operation
- When the operator runs `bootwright apply`
- Then the plan reports `trust.content-changed` and requires acceptance
- And only a new approved operation can use the changed digest

### TRUST-S6 Trusting a machine's host key without a question

Proves: TRUST-36, TRUST-38.

- Given the context was made with `recovery reconstruct --from-git`, so it has no
  trusted host key for `ceph-dc1-01`
- When the operator runs `machine trust --name ceph-dc1-01 --dry-run`
- Then Bootwright shows the fingerprint as a `trust` effect, with an
  acceptance id
- And when the operator runs the command again with `--accept <id>`, and the
  key has not changed since the command with `--dry-run`
- Then Bootwright records the key, and later SSH connections to
  `ceph-dc1-01` succeed

### TRUST-S7 A host key that changed

Proves: TRUST-37.

- Given the key that `ceph-dc1-01` shows differs from its trusted host key
- When the operator runs `bootwright apply` and a step needs `ceph-dc1-01`
- Then Bootwright blocks `ceph-dc1-01` with `trust.host-key-not-trusted` and
  sends it no credential
- And every step that does not need that machine goes on

### TRUST-S8 A declared TLS exception

Proves: TRUST-9.

- Given a new commit of `blueprint` declares unverified TLS for the BMC of
  `ceph-dc1-01`
- When a pipeline runs `bootwright apply --yes` with no terminal
- Then Bootwright refuses with `safety.acceptance-required`
- And the plan lists the exception as a `trust` effect, with its acceptance
  id

### TRUST-S9 A binding moves to a new package version

Proves: TRUST-44.

- Given the add-on run of the binding `load-balancer` on `ocp-east` is done
  with `metallb` `0.1.1`
- And the operator added `metallb` `0.2.0` to the catalog, and a new commit
  of `blueprint` names `0.2.0` in the binding
- When a pipeline runs `bootwright apply --yes` with no terminal
- Then Bootwright refuses with `safety.acceptance-required` before any change
- And the plan lists the add-on run as a `trust` effect with the old and the
  new SHA-256 and each `localhost` play of `0.2.0`

### TRUST-S10 A changed CA bundle

Proves: TRUST-9.

- Given `CephCluster/ceph-stretch` names the `caBundle` Secret
  `mirror-ca` in `spec.sources.packageRepository.trustBundleRef`
- And the operator stored a new version of `mirror-ca` with `secret set`
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists a `trust` effect that names the package repository
  endpoint and the fingerprints of the old and the new certificates
- And the effect has an acceptance id

### TRUST-S11 The Ceph package keys are missing

Proves: TRUST-42.

- Given `/etc/bootwright/trust/rpm/platform` on the controller holds no
  `.asc` file
- When the operator runs `bootwright apply` and the plan installs
  `ceph-stretch`
- Then Bootwright blocks the `CephCluster` step with
  `compatibility.source-unknown`
- And no Ceph host gets a package or a key

### TRUST-S12 A catalog entry changed under its key

Proves: TRUST-26.

- Given the catalog entry `rhel-9.6-dvd` keeps its recorded size, but its
  bytes changed on disk
- When a step reads the entry in full to publish it
- Then Bootwright fails the step with `trust.catalog-entry-changed`
- And no machine boots from those bytes

### TRUST-S13 A Machine is dropped and comes back

Proves: TRUST-41, TRUST-37.

- Given the operator ran `bootwright forget --kind Machine --name ceph-dc1-01`
- And a later commit declares `ceph-dc1-01` again, as a `provided` machine
- When the operator runs `bootwright apply`
- Then Bootwright blocks `ceph-dc1-01` with `trust.host-key-not-trusted`
- And it sends the machine no credential until `machine trust` records a key

### TRUST-S14 A same-name fork of a role package

Proves: TRUST-46.

- Given the catalog holds a `ceph-upgrade` `0.1.1` whose SHA-256 differs
  from the one the build ships
- And the binding `ceph-upgrade` names that package
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `trust.package-untrusted` before any change
- And a changed `metallb` package instead reaches the TRUST-44 consent

### TRUST-S15 A new patch release approved by the vendor's key

Proves: TRUST-47, TRUST-48, CONTROLLER-39, CONTROLLER-47.

- Given `tools.json` declares the signer `redhat` for `openshift-clients`,
  `openshift-install` and `oc-mirror` on the vendor's mirror host, with a
  `signedList` layout of `sha256sum.txt.gpg`, and no `downloads` entry for
  4.22.23
- And `ocp-east` now declares release `4.22.23`, which the catalog lacks
- When the operator runs `bootwright controller prepare`
- Then Bootwright fetches the vendor's signed message `sha256sum.txt.gpg`
  for 4.22.23, `gpgv` reports a good signature by the declared fingerprint
  and writes the signed checksum list, and the unsigned `sha256sum.txt` is
  never read
- And it downloads `openshift-client-linux-4.22.23.tar.gz`, finds its
  SHA-256 on the one line of the signed list that names that file, and
  admits `openshift-clients-4.22.23` with the signer, the list and its
  SHA-256 and the signed message as its provenance
- And no Bootwright build and no typed digest were needed

### TRUST-S16 A tool outside the signer's scope

Proves: TRUST-47.

- Given the only signer is `redhat` for `openshift-clients`,
  `openshift-install` and `oc-mirror`
- And the environment selects `helm-4.3.10`, which the catalog and
  `downloads` lack
- When the operator runs `bootwright controller prepare`
- Then Bootwright tries no signer for `helm`, downloads nothing and blocks
  the dependent work with `trust.content-unavailable`
- And the message names `helm-4.3.10`, its origin, and the remedies
  `controller trust approve`, `controller trust signer add` and
  `catalog artifact add`

### TRUST-S17 A revoked digest with a good signature

Proves: TRUST-47, CONTROLLER-39.

- Given the signer `redhat` covers `openshift-clients`, and the vendor's
  signed list for 4.22.23 names the archive with the SHA-256 `<hex>`
- And `revoked` of `tools.json` holds `<hex>`
- When the operator runs `bootwright apply` for `ocp-east`
- Then Bootwright blocks the dependent work with `trust.content-unavailable`
  and names the revocation
- And it admits nothing, though the signature is good

### TRUST-S18 A bad signature

Proves: TRUST-47, CONTROLLER-47.

- Given the signer `redhat` covers `openshift-clients`
- And a proxy serves a checksum list for 4.22.23 whose bytes differ from
  those the vendor signed
- When the operator runs `bootwright controller prepare`
- Then `gpgv` reports a bad signature and Bootwright blocks the dependent
  work with `trust.signature-failed`, naming the artifact, the signer and
  the failed check
- And it prints none of the list, the signature or the `gpgv` output, tries
  no other signer and admits nothing
- And a list whose only line for the archive is missing, repeated or
  carries 63 hex digits fails the same way

### TRUST-S19 A changed provenance

Proves: TRUST-48, TRUST-49.

- Given the catalog holds `openshift-clients-4.22.23` with the provenance
  of the signer `redhat`
- And the recorded signature bytes in the catalog were changed on disk
- When the operator runs `bootwright catalog verify`
- Then Bootwright reports `trust.provenance-changed` for that entry
- Given instead the operator removed the signer `redhat`
- Then `catalog verify` reports, as a note, that the signature can no
  longer be checked, and the entry stays usable

### TRUST-S20 An entry without provenance

Proves: TRUST-28, TRUST-48.

- Given the catalog holds `helm-4.3.10` whose record has no provenance
- When `controller prepare` needs `helm-4.3.10`, or the operator runs
  `bootwright catalog verify` or `catalog artifact show --name helm-4.3.10`
- Then Bootwright refuses with `trust.content-unavailable`, names the entry
  and says to delete it with `catalog artifact delete` and add it again,
  after a context that uses it releases it
- And `bootwright catalog artifact delete --name helm-4.3.10` removes it
- Given instead the blueprint of context `prd` declares an object that
  names `helm-4.3.10`
- Then `catalog artifact delete` refuses with `destroy.in-use`, names `prd`
  and that object, and says to remove the use or delete `prd` with
  `context delete --name prd`, naming `--abandon` for a context that owns
  resources

### TRUST-S21 A redirect to another host

Proves: TRUST-47, TRUST-48, CONTROLLER-47.

- Given the signer `redhat` covers `openshift-clients` with the origins
  `mirror.openshift.com`
- And the mirror redirects the 4.22.23 archive to `cdn.example.com`
- When the operator runs `bootwright controller prepare`
- Then Bootwright refuses the fetch before it reads the body, blocks the
  dependent work with `trust.signature-failed` naming
  `cdn.example.com`, and admits nothing
- When the operator adds the signer again with `--origins cdn.example.com`
- Then `--dry-run` labels the extra origin as a new approval
- And the next preparation admits the archive, and its provenance records
  `cdn.example.com` and the path it was read from

### TRUST-S22 Another release's list served for this one

Proves: CONTROLLER-47.

- Given the signer `redhat` covers `oc-mirror` with a `signedList` layout
- And the 4.22.23 directory serves the genuine signed list of 4.22.2 and
  its `oc-mirror.tar.gz`
- When the operator runs `bootwright controller prepare`
- Then the signature is good and the list names `oc-mirror.tar.gz` with
  the digest of the served file, but no file name in it carries 4.22.23
- And Bootwright blocks the dependent work with `trust.signature-failed`
  and admits nothing

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `trust.source-not-declared` | refused | TRUST-3 | Declare the endpoint as a source, or add the file with `catalog artifact add`. Then run the command again. |
| `trust.content-unavailable` | blocked | Required content is missing, incompatible, changed, revoked or unapproved, a catalog entry has no recorded provenance, or `tools.json` or a key file is unsafe or invalid (TRUST-4, TRUST-6, TRUST-47, TRUST-48, TRUST-49, CONTROLLER-19, CONTROLLER-23, CONTROLLER-34, CONTROLLER-39, CONTROLLER-40, CONTROLLER-48, CONTROLLER-53). | Run `bootwright controller check` for the selected context. Verify the named source, version and digest. Approve the download with `bootwright controller trust approve`, declare its vendor's key with `bootwright controller trust signer add`, for a FIPS installer with `openshift-install` in its tools or approve the release image with `bootwright controller trust release-image set`, or import the file with `bootwright catalog artifact add`. Delete a named catalog entry without provenance with `bootwright catalog artifact delete` and add it again; a context that uses the entry must release it first. Repair the named file of `/etc/bootwright` when it is unsafe. Restore existing pins or review a replan. |
| `trust.signature-failed` | blocked | CONTROLLER-47, TRUST-47: a signed download failed a check: the signer's key file no longer matches its fingerprint or is expired or revoked, a layout file is missing or too large, a fetch was redirected to a host outside the signer's `origins`, `gpgv` reports no good signature by the declared key, the checksum list is malformed or does not name the file with its digest, or neither the list nor the file name carries the requested version. CONTROLLER-53: the signed `release.txt` of a FIPS release image differs from its line, or does not name exactly one release image of the build's release repository by digest. | Do not approve the file by digest until you have verified it independently. Check that the egress route and proxy reach the vendor's origin unchanged. If the message names an expired or revoked key, add the vendor's current key with `bootwright controller trust signer add`. If the vendor changed where it publishes signatures, add the signer again with the new layout. Then run the command again. |
| `trust.signer-fingerprint-mismatch` | refused | CONTROLLER-49: `--fingerprint` is not a full 40 or 64 hex digit fingerprint, or differs from the key's primary fingerprint. | Read the full fingerprint from the vendor's published key page, not from the key file, and type all of it. If it still differs, the file is not the vendor's key: get the key again. |
| `trust.signer-key-refused` | refused | CONTROLLER-49: the key file holds no public key block, a second armor block or an armor line in its text, no key, more than one primary key or secret key material, or the key is expired, revoked or cannot sign. | Get the vendor's current public signing key, one key per file, and run `bootwright controller trust signer add` again. Never supply a private key. |
| `trust.signer-key-unsupported` | refused | CONTROLLER-49: the controller's `gnupg2` cannot verify the key's algorithm. | Declare another key that the vendor publishes for the same content, for example its RSA release key. Or move the controller to a host release whose `gnupg2` supports the algorithm and run `bootwright controller install`. |
| `trust.provenance-changed` | failed | TRUST-49: the recorded checksum list or signature of a catalog entry differs from its recorded SHA-256, no longer names the entry's file and digest, or no longer verifies with the declared key. | Run `catalog artifact delete` for the entry, then let `controller prepare` download it again or add it with `catalog artifact add`. Then run `catalog verify` again. |
| `trust.provenance-extracted` | note | TRUST-49: the catalog entry is an installer that Bootwright extracted from an approved release image, so its bytes are attested by that extraction, not by a signature over them. | Nothing is required. To stop its use, revoke the release image digest or the entry's SHA-256 with `bootwright controller trust revoke`. |
| `trust.provenance-unchecked` | note | TRUST-49: no declared signer has the recorded fingerprint, its key file is missing, unsafe or invalid, or its key has expired, so the recorded signature of a catalog entry can no longer be checked. The entry stays usable. | Nothing is required. To check it again, declare the vendor's key with `bootwright controller trust signer add`. To stop its use, run `bootwright controller trust revoke` with its SHA-256. |
| `trust.tls-verification-failed` | failed | TLS verification of an endpoint failed (TRUST-7). | Declare the CA bundle of the endpoint, or correct the endpoint. Then run the command again. |
| `trust.latest-tag` | refused | TRUST-14 | Name another tag, or a digest, in the input file. Then run the command again. |
| `trust.sha256-mismatch` | refused | TRUST-18 | Check the file and the value. Then run `catalog ... add` again with the right file. |
| `trust.catalog-key-taken` | refused | TRUST-19 | Add the bytes under a new version or name, or run `catalog ... delete` first. |
| `trust.catalog-entry-changed` | failed | TRUST-25, TRUST-26, TRUST-27 | Run `catalog ... delete`, then `catalog ... add` with the right file. Then run the command again. |
| `trust.content-changed` | note | TRUST-31 | Review the changed identity before accepting a new plan. |
| `trust.package-changed` | refused | TRUST-32 | Restore the pinned package or migrate to a new version. |
| `trust.package-untrusted` | refused | TRUST-46 | Bind the package version that this build ships, after replacing any stale catalog copy of it with `catalog addon delete` and `catalog addon add`. Or bind a package without the capability or role. Then run the command again. |
| `trust.identity` | refused | TRUST-45 | Supply one complete host key line for the Machine's SSH address, as its console shows it, and repeat the command. |
| `trust.host-key-not-trusted` | blocked | TRUST-37, or a session meets a host key that is not trusted ([access](access.md)). | Check the machine. Then run `machine trust --name <m>` and accept the fingerprint. |
| `trust.host-key-shared` | refused | TRUST-39 | Check both machines and give each its own host key. Then run `machine trust` again. |
