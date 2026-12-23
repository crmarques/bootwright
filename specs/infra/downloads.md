# Client tools and signed downloads

- **Area:** `controller` (rules `CONTROLLER-n`, `TRUST-47` to `TRUST-49`)
- **Owns:** Client tools, approval of downloads, signers, `tools.json`, the
  `controller trust` commands
- **Related:** [controller](controller.md), [trust](../trust/trust.md),
  [evidence](../lifecycle/evidence.md)

## Model

A **client tool** is a vendor's program that a step runs on the controller.
The implementation that needs it declares it in
[`spec.tools[]`](../api/definitions.md). The core has only Helm and Kustomize,
which build Kubernetes content. The build fixes their vendor locations.

| A declaration states | Meaning |
| --- | --- |
| Name | The **family**, for example `demo-client`. With a full version: the artifact name, `demo-client-2.4.1`. |
| Version | A fixed one, or where it comes from. |
| Executables | The programs that one artifact must hold. |
| Files | Other files of it that must stand beside them. |
| Location | The fixed vendor URL of a version. Without one, the tool comes only from the catalog. |
| Signature layout | Information for the operator; it approves nothing. |
| Image source | For a tool taken out of an OCI image (CONTROLLER-40). |

A fresh controller trusts no download. The administrator approves the
SHA-256 of one file, puts the file in the catalog
([trust](../trust/trust.md)), or declares a **signer**: a vendor's OpenPGP key
with the families that it may approve, the hosts that it covers and its
signature layout. A signature does not say that a file is safe now: an old,
vulnerable version still verifies. The declared version selects the file, and
`controller trust revoke` blocks bytes. `gpg` and `gpgv` run as root on files
from the network, so keep the host's `gnupg2` updated.

## Rules

### Declared tools

- **CONTROLLER-57** Bootwright MUST take a client tool only from a declaration
  of an implementation, except Helm and Kustomize. A declaration, like the
  build (TRUST-12), MUST NOT hold a digest, a key or a fingerprint of vendor
  content.
- **CONTROLLER-63** Each family name MUST have one owner among the active
  versions of the catalog, as EXTENSIONS-3 says (`extensions.conflict`).
  Another extension uses that tool through `requires`.
- **CONTROLLER-22** Bootwright MUST NOT search `PATH` for a client.

### Which version

- **CONTROLLER-16** For a running object, Bootwright MUST prefer the tool
  version that belongs to its verified release. Only when the catalog lacks
  it may an entry of `clients` in `tools.json` name another version, within
  the skew that the implementation allows.
- **CONTROLLER-17** Bootwright MUST check the version of both the client and
  the server that it talks to before use. A `clients` entry counts only while
  the server reports its `serverVersion`.
- **CONTROLLER-19** Bootwright MUST select Helm or Kustomize by the first row
  that applies. A full version requires the exact name. Selection stays
  within the minor families that the build accepts.

  | Order | Source |
  | --- | --- |
  | 1 | The exact version, source, artifact name and digests that the operation recorded. |
  | 2 | The highest matching catalog name for the [build tool selector](../api/environment.md#build-tools) or, by default, for the major of the build's preferred release. |
  | 3 | The host's executable (CONTROLLER-58). |

- **CONTROLLER-64** Bootwright MUST compare catalog names by numeric
  component, with a missing component below zero: 4.3.10, 4.3.9, 4.3,
  4.2.9, 4. It probes only the winner, whose exact version MUST match the name
  and the selector. Invalid, changed or revoked content blocks the use,
  without a downgrade.
- **CONTROLLER-58** Only when no entry, pin or override matches, Bootwright MAY
  use `/usr/bin/helm` or `/usr/bin/kustomize`. It MUST be a root-owned regular
  file in protected directories with a version of an accepted family.
  Bootwright MUST pin its SHA-256 like any other client, refuse a revoked
  digest, and use no other tool of the host (`trust.content-unavailable`).
- **CONTROLLER-65** To download Helm or Kustomize, Bootwright MUST choose the
  highest patch that a `downloads` entry approves in the supported range. When
  there is none and a signer covers the family, it chooses the exact version
  that the selector names, else the build's default version.
- **CONTROLLER-20** Bootwright MUST record the selected versions, sources and
  SHA-256 digests apart from resource requests, and verify the pins again when
  an operation continues. A revocation overrides a pin.
- **CONTROLLER-21** Bootwright MUST verify catalog bytes and extracted
  executables before use. It pins the format, the members and the digest of
  each executable with the digest of the source. Executables of one artifact
  are verified together.
- **CONTROLLER-23** A missing, changed, revoked or incompatible tool MUST block
  the dependent work (`trust.content-unavailable`). The message, the same in
  check and planning, names the rejected source, the failed check, the
  expected catalog entry or host executable and a remedy. It tells an exact
  pin from a fallback and repeats no probe output. A new plan can change a
  selection. An unused override needs no download.

The [renderer policy](../../internal/workspace/tools.go) lists the accepted
families and defaults. `catalog artifact add` takes the vendor's original
file, under a name with a full version. One executable can be a raw Linux
amd64 file or an archive; several need one archive. An executable in a tar
needs an execute bit.

### Whose bytes

- **CONTROLLER-39** Bootwright MUST decide the bytes of each tool in this
  order and stop at the first row that decides. It downloads only an exact
  version, from its fixed location.

  | Order | When | Decision |
  | --- | --- | --- |
  | 1 | `revoked` in `tools.json` holds the SHA-256 | Refuse, whatever approves the bytes (`trust.content-unavailable`). |
  | 2 | The catalog has the exact name (TRUST-4) | Its recorded provenance approves it. No provenance, or a `downloads` entry of that name with another SHA-256, blocks (`trust.content-unavailable`). |
  | 3 | `downloads` has the exact name | Approve that SHA-256. |
  | 4 | A signer covers the family and the origin (TRUST-47) | Approve a download that passes CONTROLLER-47. A failed check blocks (`trust.signature-failed`); no other signer or row is tried. |
  | 5 | Otherwise | Block (`trust.content-unavailable`). Name the artifact, the family, the origin, and the remedies `controller trust approve`, `controller trust signer add` and `catalog artifact add`. |

- **CONTROLLER-66** Bootwright MUST NOT replace damaged, revoked or pinned
  content. It MUST admit each download to the catalog with its provenance and
  check the payloads before use.
- **CONTROLLER-67** A download MUST use the selected egress profile, its proxy
  exclusions and its CA bundle. When the routes of its users conflict,
  Bootwright MUST require a local import.
- **CONTROLLER-40** For a tool that is taken out of an OCI image, Bootwright
  MUST approve the digest of the image in the order of CONTROLLER-39. The
  image has its own artifact name in `downloads`, and a signer approves it
  under CONTROLLER-53. Bootwright MUST pull by that digest, never by a tag,
  over a route that the vendor permits, and never fall back to another tool.

  | Point | Obligation |
  | --- | --- |
  | Review | At acquisition, a `downloads` digest still equals the one of the review, else a new review is needed (`trust.content-unavailable`). |
  | Check and dry run | Show an approved extraction as ready for preparation and name its approval, `downloads` or the signer. A signer's digest is known only at acquisition. |
  | Revocation | A revoked image digest also blocks the use, and fails the `catalog verify`, of a tool taken from it before. |
  | Login and trust | Lend the pull Secret for this call only. The declared proxy CA extends the system trust for registry requests and redirects, not the host's trust. |
  | Failure | Name the artifact and a safe reason, never subprocess output or credentials. |

### Signers

- **TRUST-47** Bootwright MUST let a signer approve only a file of a family in
  its `tools`, fetched with the files of its layout from a host in its
  `origins`, after redirects, and only after CONTROLLER-47 passes. It MUST
  verify with that one signer's key and never try another. A file out of
  every scope is unapproved (`trust.content-unavailable`). A revoked digest is
  refused also with a good signature.
- **CONTROLLER-47** To approve a download by a signer, Bootwright MUST pass
  every check of this table, over verified TLS (TRUST-7, TRUST-21) and the
  route of the download. Any other result MUST block the dependent work
  (`trust.signature-failed`), and nothing of that artifact is admitted.

  | Check | Obligation |
  | --- | --- |
  | Host | A fetch may follow redirects. The host it finally reads from is in `origins`; this is checked before the body is read. |
  | Layout files | `signedList`: the signed message, from the directory of the download, before the download. `checksumList`: the list and its detached signature, from there. `perFile`: the URL of the download with the suffix appended. Each, and the content that `gpgv` takes out of a message, is at most 1 MiB. |
  | Key | `gpg --show-keys`, in an empty private home directory, shows one public primary key with the declared fingerprint, neither expired nor revoked. |
  | Keyring | Holds exactly that key, in a private temporary directory. Never the keyring of root or of the operator. |
  | Signature | `/usr/bin/gpgv` with that keyring and machine-readable status exits 0 with one `VALIDSIG` whose primary key fingerprint is the declared one and whose hash is not MD5, SHA-1 or RIPEMD-160, and with no `BADSIG`, `ERRSIG`, `EXPSIG`, `EXPKEYSIG`, `REVKEYSIG` or `NO_PUBKEY`. |
  | Signed content | With `signedList`, only what `gpgv --output` writes is the list. An unsigned list beside it is never read. |
  | List | Every non-empty line is 64 lower-case hex digits, a space, a space or `*`, and a file name. Exactly one line names the exact file name of the download, with the SHA-256 of the downloaded bytes. |
  | Per file | `gpgv` verifies a copy whose SHA-256 equals that of the bytes that the catalog admits. |
  | Version | At least one file name in the list, or with `perFile` the name of the download itself, carries the requested version (CONTROLLER-68). |

- **CONTROLLER-68** A file name carries a version when the version appears in
  it with no digit or `.` before it, and no digit, or `.` followed by a digit,
  after it. `demo-client-linux-2.4.1.tar.gz` carries `2.4.1`. So the genuine
  list of another release never approves a file like `demo-mirror.tar.gz`.
- **CONTROLLER-69** The message of a failed signature check MUST name the
  artifact, the signer and the check. It never prints the output of `gpg` or
  `gpgv`, the list, the signature or the pointer file.
- **CONTROLLER-53** To approve an image by a signer, Bootwright MUST verify the
  list of the signer that covers the family that the declaration names, under
  CONTROLLER-47, in the directory of that family's fixed location. The list
  names a **pointer file**, a text file of the vendor that gives the image
  digest. `perFile` signers cannot do this. Any other result blocks
  (`trust.signature-failed`, CONTROLLER-69).

  | Check | Obligation |
  | --- | --- |
  | List | Names the pointer file on exactly one line, and a file that carries the version. |
  | Pointer file | Fetched in the same way. Its SHA-256 equals the digest on that line. |
  | Content | On the one line that the declaration describes, names the declared repository with `@sha256:` and 64 lower-case hex digits. Also names the version. A tag, another algorithm or repository, or a missing, repeated or contradicting line fails. |
  | Revocation | A revoked digest of the pointer file or of the image refuses it (`trust.content-unavailable`). |
  | Policy | An acquisition uses the `tools.json` read at its start. A `downloads` entry for the image added since the review needs a new review. |

### Provenance

- **TRUST-48** Bootwright MUST record with each catalog entry the provenance of
  this table. `catalog artifact show` prints it without the signature bytes.

  | Approved by | Recorded |
  | --- | --- |
  | A signer | Signer name and fingerprint, layout, the host and URL path that each file was finally read from, without user part or query (TRUST-22), and the bytes and SHA-256 of the list, if any, and of the signature or signed message. |
  | A signer, through a pointer file | The same, where the list names the pointer file, and the bytes and SHA-256 of the pointer file and the image digest. |
  | A `downloads` digest | That digest. |
  | `catalog ... add` | That admission. |

- **CONTROLLER-70** An entry without recorded provenance MUST NOT be used.
  Every read of it except `catalog artifact delete` refuses it
  (`trust.content-unavailable`), `catalog verify` included. The remedy is to
  delete and add it again, after each context released it (TRUST-28).
- **TRUST-49** `catalog verify` MUST check each entry with signer provenance
  as this table states.

  | Finding | Result |
  | --- | --- |
  | The list, signature or pointer file differs from its recorded SHA-256; the list no longer names the entry's file, or the pointer file, with its SHA-256; a signed message gives another list; a signature is bad or its key is revoked | `trust.provenance-changed` |
  | For an image: the pointer file no longer names the recorded digest for the version of the entry's name, the list names no file of that version, or the recorded source is not the declared repository at that digest | `trust.provenance-changed` |
  | No declared signer has the recorded fingerprint, its key file is unusable, or its key has since expired | The note `trust.provenance-unchecked`. The entry stays usable until revoked. |
  | A tool taken out of an approved image | The note `trust.provenance-extracted`: the extraction attests its bytes. |
  | `revoked` holds the image digest that approved it | `trust.content-unavailable`. The entry is unusable. |

  While a signer has the recorded fingerprint, the signature is verified again
  under CONTROLLER-47.

### The tool policy

- **CONTROLLER-34** Bootwright MUST read the optional
  `/etc/bootwright/tools.json` only if it passes the
  [checks of a protected file](../lifecycle/evidence.md) (SAFETY-54)
  and [the fields](#toolsjson) hold. Each key file that `signers` names MUST
  pass the same checks, be at most 64 KiB and hold one ASCII-armored OpenPGP
  public key block.

  | State | Result |
  | --- | --- |
  | No file | No approval, no signer, no revocation. |
  | Unsafe or invalid | Blocks dependent work (`trust.content-unavailable`). |
  | A key file missing, unsafe or not one such block | Only its signer is unusable: downloads in its scope are blocked (`trust.content-unavailable`). `controller check` and `controller trust show` name it. |

The file has no `context`, `checked` or `expires`: it applies to every
context until the administrator removes an entry. Approve a client for a
running object only after you checked every version that serves it, also
during a rolling update, and remove the entry when that changes. Bootwright
does not check it.

### The trust commands

- **CONTROLLER-48** Every `controller trust` command except `show` MUST run as
  root through `sudo` (CONTROLLER-11, CONTROLLER-41, CLI-38), change only
  `tools.json` and files under `/etc/bootwright/trust/signers`, and follow
  this order.

  | Step | Obligation |
  | --- | --- |
  | 1. Read | Check the controller, and read the file under CONTROLLER-34. An unsafe or invalid file refuses the command, naming the check but no content (`trust.content-unavailable`). |
  | 2. Show | A diff of `tools.json`, and each key file added or removed by path, fingerprint and SHA-256 of the bytes written or removed. `--dry-run` ends here. |
  | 3. Confirm | Hold the controller's lock only from the confirmation to the end of the write. Refuse while `controller install` or `controller uninstall` works. |
  | 4. Compare | If `tools.json` no longer has the SHA-256 that the diff was made from, refuse before any write (`safety.object-busy`). |
  | 5. Write | CONTROLLER-71. The activity log records only confirmed writes. |

- **CONTROLLER-71** Bootwright MUST write each file to a new file in the same
  directory, sync it and rename it into place, with the owner and mode of the
  file it replaces, or `root:root` `0644`. It creates the signers directory as
  `root:root` `0755`. It MUST check new content with the reader of
  CONTROLLER-34 before the rename, and never write what that reader refuses.
- **CONTROLLER-72** A key file MUST be written before `tools.json` names it,
  and removed only after `tools.json` no longer names it. A command never
  names a key that it adds or replaces unless that file is usable. Another
  signer's unusable key never blocks it. A signer with an unusable key file
  can be removed or added again; that file goes first. The rename of
  `tools.json` publishes the change: when the sync of the directory then
  fails, Bootwright reports it and never restores a key file.
- **CONTROLLER-49** `controller trust signer add` MUST be attended only. It
  reads one key of at most 64 KiB from `--from-file`, or over verified TLS
  from an `https` URL with `--from-url` (TRUST-21, TRUST-22, CLI-38). It
  inspects the key with `gpg --show-keys` in an empty private home directory
  and MUST refuse:

  | Refused | Code |
  | --- | --- |
  | A `--fingerprint` that is not a full one, 40 or 64 hex digits once spaces are removed, compared without case; or that differs from the key's primary fingerprint. The key's own one is never printed. | `trust.signer-fingerprint-mismatch` |
  | A second armor block of any kind, an armor line inside the text or the block, or a bad checksum or encoding. | `trust.signer-key-refused` |
  | No key, several primary keys, any secret key material, or a key that is expired, revoked or has no key or subkey that can sign. | `trust.signer-key-refused` |
  | An algorithm that the controller's `gnupg2` cannot verify. | `trust.signer-key-unsupported` |
  | An undeclared family, an invalid origin, file name or suffix, the fingerprint of another signer, not exactly one layout, or `--from-url` with `--dry-run`. | `cli.usage` |

- **CONTROLLER-73** A given key file MAY hold text before and after its one
  armored block. Bootwright MUST store only the key, encoded again as a bare
  block without armor headers, and never store, show or trust the text.
- **CONTROLLER-74** The plan of `signer add` MUST show, as a `trust` effect,
  fingerprint, user ids, creation and expiry times, scope and layout. The
  operator types the acceptance id at the question. The origins are the hosts
  of the families' fixed locations and those of `--origins`.

  | Case | The plan and `--dry-run` also show |
  | --- | --- |
  | An extra origin, an added family, or a changed key, layout or origin | A new approval, with old and new values. Only removing families is none. |
  | It replaces a signer of that name | The current key's fingerprint, state (usable, expired, revoked or unusable) and dates. |
  | The new file is the same key without a revocation that the current one has | A warning that the key becomes usable again. |

- **CONTROLLER-50** The other `controller trust` commands MUST do only this:

  | Command | Does |
  | --- | --- |
  | `show` | Reads only. Prints each signer with fingerprint, scope, layout and key expiry, the downloads, clients and revocations, never key material. For an image without a `downloads` entry, names its signer, or why that one is unusable. |
  | `signer remove` | Removes signer and key file. What it approved stays usable until revoked. |
  | `approve` | Sets `downloads.<artifact>` to `--sha256`. Refuses an undeclared name or a revoked digest (`cli.usage`). |
  | `approve --from-url` | Attended only, no `--dry-run`. Downloads the whole file over verified TLS (TRUST-20 to TRUST-22), shows SHA-256 and size as a `trust` effect and keeps no bytes. Warns when the host is not the fixed one. |
  | `approve --remove` | Deletes `downloads.<artifact>`; an absent one is refused (`cli.usage`). An admitted artifact stays usable until revoked. |
  | `revoke`, `revoke --remove` | Adds a digest to `revoked` and names what uses the bytes (TRUST-55), or deletes it (CONTROLLER-51). |
  | `client set`, `client remove` | Edits `clients.<Kind>/<name>`, given with `--for`. |

- **CONTROLLER-51** `controller trust revoke --remove` MUST be attended only:
  it takes no `--yes` or `--accept`, and unattended it is refused with
  `cli.not-confirmed` (CLI-31, CLI-32). A digest that `revoked` lacks is
  refused (`cli.usage`). The plan shows the digest as a `trust` effect and
  warns that the bytes become usable again wherever they are approved, pinned
  or stored, and to do this only once the reason for the revocation is
  resolved. The operator types the acceptance id.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `trust.signature-failed` | blocked | CONTROLLER-47, CONTROLLER-53, TRUST-47 | Do not approve the file by digest unless you verified it independently. Check that the egress route and proxy reach the vendor's origin unchanged. For a new, expired or revoked key, or a changed layout, add the signer again. Then run the command again. |
| `trust.provenance-changed` | failed | TRUST-49 | Delete the entry with `catalog artifact delete`, then add it again or run `controller prepare`. Then run `catalog verify` again. |
| `trust.provenance-extracted` | note | TRUST-49 | Nothing is required. To stop its use, revoke the image digest or the entry's SHA-256. |
| `trust.provenance-unchecked` | note | TRUST-49 | The entry stays usable. To check it again, declare the vendor's key. To stop its use, revoke its SHA-256. |

## Fields

### tools.json

A digest is 64 lower-case hex digits of a SHA-256, without a prefix. An
unknown or repeated member, or a repeated digest in `revoked`, makes the file
invalid. The commands write two-space indented JSON with sorted members and
one final line feed. Every top-level member is optional.

| Field | Required value |
| --- | --- |
| `signers` | A map from a signer name to a declared key. A name is 1 to 63 lower-case letters, digits and `-`, starting with a letter. |
| `signers.<name>.keyFile` | `/etc/bootwright/trust/signers/<name>.asc`. |
| `signers.<name>.fingerprint` | The full fingerprint of the key file's primary key in upper-case hex without spaces: 40 digits for OpenPGP v4, 64 for v6. No two signers share one. |
| `signers.<name>.tools` | A non-empty set of families. |
| `signers.<name>.origins` | A non-empty set of lower-case host names without port: the fixed hosts of the families, and hosts that these redirect to, such as a CDN. No two signers cover one family on one host: when a vendor signs with a new key, add the signer again with it. |
| `signers.<name>.signedList.file` | One signed OpenPGP message per release directory holds the checksum list, for example `sha256sum.txt.gpg`. |
| `signers.<name>.checksumList.file`, `.signature` | A checksum list and its detached signature per release directory, for example `sha256sum.txt` and `sha256sum.txt.asc`. |
| `signers.<name>.perFile.suffix` | Each file has a detached signature. Starts with `.`, for example `.asc`. |
| `clients.<Kind>/<name>` | The client of one running object: `version` and `sha256` of the catalog artifact, and `serverVersion`, which the object reports. All three are required. |
| `downloads` | A map from an exact artifact name to the digest of the original download, or of the image. |
| `revoked` | A list of digests of executables, artifacts, packages or images that are never used. |

Exactly one of `signedList`, `checksumList` and `perFile` is set. A file name
or suffix is one path segment of at most 64 letters, digits, `.`, `-` and
`_`, and neither `.` nor `..`. A family that no extension in the catalog
declares, or whose fixed host is not in `origins`, is not covered; it does
not make the file invalid.
