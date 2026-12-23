# Client tools and signed downloads: scenarios

Rules: [downloads](downloads.md).

The example extension `demo` declares the families `demo-client`,
`demo-installer` and `demo-mirror` at `downloads.example.com`, and the tool
`demo-installer-fips`, which is taken out of the image
`demo-release-image-<version>` in `registry.example.com/demo/release`. Its
pointer file is `release.txt`.

## Selection

### CONTROLLER-S6 Clients without internet access

Proves: CONTROLLER-19, CONTROLLER-23.

- Given the catalog holds `demo-installer-2.4.1` and `demo-client-2.4.1`, and
  the controller has no route to the vendor
- When the operator runs `bootwright apply` for `east`
- Then Bootwright uses the catalog files for the install
- And without them Bootwright blocks `east` with `trust.content-unavailable`

### CONTROLLER-S9 A retry after a controller update

Proves: CONTROLLER-16, CONTROLLER-17, CONTROLLER-19, CONTROLLER-20,
CONTROLLER-22, CONTROLLER-23, CONTROLLER-64.

- Given an operation pinned the approved client of a running cluster, the
  client of a provider and a Helm catalog artifact
- When a newer default becomes available
- Then continuation uses the recorded versions and digests
- And a revoked pin or a changed server version blocks its use
- And a new plan may select a different approved version
- Given `helm-4.3` reports 4.3.3 and an operation has pinned that artifact
- When the operator adds `helm-4.3.10` and the environment selects `"4.3"`
- Then a fresh plan selects 4.3.10, and a retry still requires the original
  4.3.3 bytes

### CONTROLLER-S14 Prepare an unpopulated controller

Proves: CONTROLLER-2, CONTROLLER-38, CONTROLLER-39, CONTROLLER-40,
CONTROLLER-60.

- Given a fresh context whose cluster needs `demo-installer-fips`, and a
  missing host package
- When the operator checks and previews preparation
- Then Bootwright shows the package, the clients and the extraction, and
  fetches nothing
- And with a trusted executable only at the second of its listed paths, it
  does not install the package of that executable
- And with an unsafe first candidate it blocks, even if the second is trusted
- And after confirmation it verifies and imports the clients before the
  extraction
- And after an interrupted extraction it reuses the verified archive on retry
- And a changed or revoked digest prevents execution without a replacement
- And with a proxy CA, it verifies both proxy-signed and system-trusted
  connections
- When TLS or authentication fails
- Then the message gives the reason without the response, and no partial tool
  is admitted

### CONTROLLER-S32 A family with two owners

Proves: CONTROLLER-57, CONTROLLER-63.

- Given an active extension that declares `demo-client`
- When the operator runs `bootwright extension add` for another one that
  declares it too
- Then Bootwright refuses with `extensions.conflict` and names both
- And an extension that names the first one in `requires` can use the tool

## Approval by a signer

### TRUST-S15 A new patch release approved by the vendor's key

Proves: TRUST-47, TRUST-48, CONTROLLER-39, CONTROLLER-47.

- Given `tools.json` declares the signer `demo` for the three families with a
  `signedList` layout of `sha256sum.txt.gpg`, and no `downloads` entry for
  2.4.2
- And `east` now declares release `2.4.2`, which the catalog lacks
- When the operator runs `bootwright controller prepare`
- Then Bootwright fetches the signed message `sha256sum.txt.gpg` of 2.4.2,
  `gpgv` reports a good signature by the declared fingerprint and writes the
  signed checksum list, and the unsigned `sha256sum.txt` is never read
- And it downloads `demo-client-linux-2.4.2.tar.gz`, finds its SHA-256 on the
  one line of the list that names that file, and admits `demo-client-2.4.2`
  with the signer, the list and its SHA-256 and the signed message as its
  provenance
- And no Bootwright build and no typed digest were needed

### TRUST-S16 A tool outside the signer's scope

Proves: TRUST-47.

- Given the only signer is `demo` for the three families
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

- Given the signer `demo` covers `demo-client`, and the vendor's signed list
  for 2.4.2 names the archive with the SHA-256 `<hex>`
- And `revoked` of `tools.json` holds `<hex>`
- When the operator runs `bootwright apply` for `east`
- Then Bootwright blocks the dependent work with `trust.content-unavailable`
  and names the revocation
- And it admits nothing, though the signature is good

### TRUST-S18 A bad signature

Proves: TRUST-47, CONTROLLER-47, CONTROLLER-69.

- Given the signer `demo` covers `demo-client`
- And a proxy serves a checksum list for 2.4.2 whose bytes differ from those
  the vendor signed
- When the operator runs `bootwright controller prepare`
- Then `gpgv` reports a bad signature and Bootwright blocks the dependent
  work with `trust.signature-failed`, naming the artifact, the signer and
  the failed check
- And it prints none of the list, the signature or the `gpgv` output, tries
  no other signer and admits nothing
- And a list whose only line for the archive is missing, repeated or carries
  63 hex digits fails the same way

### TRUST-S21 A redirect to another host

Proves: TRUST-47, TRUST-48, CONTROLLER-47, CONTROLLER-74.

- Given the signer `demo` covers `demo-client` with the origins
  `downloads.example.com`
- And that host redirects the 2.4.2 archive to `cdn.example.com`
- When the operator runs `bootwright controller prepare`
- Then Bootwright refuses the fetch before it reads the body, blocks the
  dependent work with `trust.signature-failed` naming `cdn.example.com`, and
  admits nothing
- When the operator adds the signer again with `--origins cdn.example.com`
- Then `--dry-run` labels the extra origin as a new approval
- And the next preparation admits the archive, and its provenance records
  `cdn.example.com` and the path it was read from

### TRUST-S22 Another release's list served for this one

Proves: CONTROLLER-47, CONTROLLER-68.

- Given the signer `demo` covers `demo-mirror` with a `signedList` layout
- And the 2.4.23 directory serves the genuine signed list of 2.4.2 and its
  `demo-mirror.tar.gz`
- When the operator runs `bootwright controller prepare`
- Then the signature is good and the list names `demo-mirror.tar.gz` with the
  digest of the served file, but no file name in it carries 2.4.23
- And Bootwright blocks the dependent work with `trust.signature-failed` and
  admits nothing

### CONTROLLER-S33 A tool from a signed image

Proves: CONTROLLER-40, CONTROLLER-53, TRUST-48, TRUST-49.

- Given the signer `demo` covers `demo-installer` with a `signedList` layout,
  and `downloads` has no entry `demo-release-image-2.4.1`
- When the operator runs `bootwright controller prepare` for a cluster that
  needs `demo-installer-fips-2.4.1`
- Then Bootwright verifies the signed list, checks `release.txt` against its
  line, pulls the image by the digest that it names, and records the signer,
  list, `release.txt` and image digest as provenance
- When `release.txt` differs from its line, names a tag, another repository or
  two images, or no file name in the list carries 2.4.1
- Then it blocks with `trust.signature-failed`, pulls no image and admits
  nothing
- When `revoked` later holds the image digest
- Then each use of the tool blocks with `trust.content-unavailable`, and
  `catalog verify` reports the entry

### TRUST-S19 A changed provenance

Proves: TRUST-48, TRUST-49.

- Given the catalog holds `demo-client-2.4.2` with the provenance of the
  signer `demo`
- And the recorded signature bytes in the catalog were changed on disk
- When the operator runs `bootwright catalog verify`
- Then Bootwright reports `trust.provenance-changed` for that entry
- Given instead the operator removed the signer `demo`
- Then `catalog verify` reports `trust.provenance-unchecked` as a note, and
  the entry stays usable

## The tool policy and its commands

### CONTROLLER-S10 An invalid tool policy

Proves: CONTROLLER-34.

- Given `/etc/bootwright/tools.json` is writable by its group, or holds a
  `sha256` that is not 64 hex digits
- When the operator runs `bootwright apply` for a cluster whose client needs
  an approval
- Then Bootwright blocks the dependent work with `trust.content-unavailable`
- And it starts no download and uses no entry of the file

### CONTROLLER-S20 Adding a vendor signing key

Proves: CONTROLLER-48, CONTROLLER-49, CONTROLLER-71, CONTROLLER-72,
CONTROLLER-74.

- Given a prepared controller whose `tools.json` declares no signer, and the
  file `release-key.asc` with one RSA public key whose fingerprint is
  `A1B2 C3D4 E5F6 0718 293A 4B5C 6D7E 8F90 0112 2334`
- When the operator runs `bootwright controller trust signer add --name demo
  --from-file release-key.asc --fingerprint "A1B2 C3D4 E5F6 0718 293A 4B5C
  6D7E 8F90 0112 2334" --tools demo-client,demo-installer,demo-mirror
  --signed-list sha256sum.txt.gpg --dry-run`
- Then Bootwright prints the diff of `tools.json` that adds `signers.demo`
  with the fingerprint `A1B2C3D4E5F60718293A4B5C6D7E8F9001122334`, the origin
  of those families and the layout, and the key file
  `/etc/bootwright/trust/signers/demo.asc` by path, fingerprint and SHA-256
- And it changes nothing
- When the operator runs it again at a terminal without `--dry-run` and types
  the acceptance id
- Then `/etc/bootwright/trust/signers/demo.asc` is written before
  `tools.json`, both are root-owned and not writable by group or others, and
  `bootwright controller trust show` lists the signer, its scope and layout
- And the same command in a script is refused with `cli.not-confirmed`
- When the operator later runs the same command with
  `--checksum-list sha256sum.txt --checksum-signature sha256sum.txt.sig` and
  `--dry-run`
- Then the diff labels the change of `signers.demo` a new approval and shows
  the old and the new layout

### CONTROLLER-S27 A vendor key file with text around its block

Proves: CONTROLLER-48, CONTROLLER-49, CONTROLLER-73.

- Given a vendor's key file that starts with lines of the form
  `pub 4096R/01122334`, `Key fingerprint = ...` and `uid ...` before one
  ASCII-armored public key block with a `Version:` header
- When the operator runs `bootwright controller trust signer add` with that
  file and the fingerprint from the vendor's page
- Then the plan shows the key from the block, and the SHA-256 of the key file
  is that of the bare block that Bootwright writes
- And the written key file holds only that block, without the text or the
  armor header
- When the file holds a second armor block after the key, such as a private
  key block or a signature block, or an armor line inside its text
- Then Bootwright refuses with `trust.signer-key-refused` and writes nothing

### CONTROLLER-S21 A key that does not match or cannot sign

Proves: CONTROLLER-49.

- Given the same `release-key.asc`
- When the operator types `--fingerprint 01122334`, the key's short id
- Then Bootwright refuses with `trust.signer-fingerprint-mismatch` and asks
  for the full fingerprint
- When the operator types a full fingerprint that differs in one digit
- Then Bootwright refuses with `trust.signer-fingerprint-mismatch` and adds
  nothing
- Given instead a key whose expiry time has passed, or that carries a
  revocation
- Then Bootwright refuses with `trust.signer-key-refused` and names the
  reason
- Given instead a post-quantum key that the controller's `gnupg2` cannot
  verify
- Then Bootwright refuses with `trust.signer-key-unsupported`
- And in every case `tools.json` and `/etc/bootwright/trust/signers` do not
  change

### CONTROLLER-S22 Two edits of the tool policy at once

Proves: CONTROLLER-48, CONTROLLER-50.

- Given the operator runs `bootwright controller trust revoke --sha256 <hex>`
  and leaves the question open
- And meanwhile another root session runs `bootwright controller trust
  approve --artifact helm-4.3.10 --sha256 <hex> --yes`
- When the operator answers `yes`
- Then Bootwright refuses with `safety.object-busy` and writes nothing
- And running the revoke again shows a diff that keeps the approval of
  `helm-4.3.10`

### CONTROLLER-S23 Withdrawing a download approval

Proves: CONTROLLER-50.

- Given `tools.json` approves `helm-4.3.10` under `downloads`
- When the operator runs `bootwright controller trust approve --remove
  --artifact helm-4.3.10 --dry-run`
- Then Bootwright prints the diff of `tools.json` that deletes
  `downloads.helm-4.3.10` and changes nothing
- When the operator runs it again with `--yes`
- Then `tools.json` no longer holds the approval, and the catalog artifact
  `helm-4.3.10`, if any, stays usable
- And `controller trust approve --remove --artifact helm-4.3.11`, which
  `downloads` does not hold, is refused with `cli.usage`

### CONTROLLER-S24 Undoing a revocation

Proves: CONTROLLER-51.

- Given `tools.json` revokes the digest `<hex>`
- When a script runs `bootwright controller trust revoke --remove --sha256
  <hex>`
- Then Bootwright refuses with `cli.not-confirmed` and changes nothing
- And with `--yes` it refuses with `cli.usage`
- When the operator runs it at a terminal
- Then Bootwright shows the diff that deletes `<hex>` from `revoked` and a
  warning that the bytes become usable again
- And after the operator types the acceptance id, `tools.json` no longer
  holds the revocation

### CONTROLLER-S25 A broken signer key

Proves: CONTROLLER-34, CONTROLLER-48, CONTROLLER-71, CONTROLLER-72.

- Given `tools.json` declares the signers `demo` and `helm`, approves
  `kustomize-5.8.3` by digest, and the key file of `helm` is missing or
  writable by its group
- When the operator runs `bootwright controller prepare`
- Then the download of `kustomize-5.8.3` and the downloads that `demo`
  approves proceed, and a download in the scope of `helm` is blocked with
  `trust.content-unavailable` naming the key file
- And `bootwright controller trust show` reports the key of `helm` as
  unusable with the reason
- When the operator runs `bootwright controller trust signer add --name helm`
  with the vendor's current key, or `controller trust signer remove --name
  helm`
- Then the command succeeds, and an added key is written as `root:root`
  `0644`
- When the rename of `tools.json` succeeds and the sync of its directory
  fails
- Then Bootwright keeps the new key file that `tools.json` names and reports
  the failed sync
