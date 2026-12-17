# Approve the tools a controller downloads

A controller downloads vendor tools such as `oc`, `openshift-install`,
`oc-mirror`, `helm` and `kustomize`. It uses a download only after the
controller administrator approved it. This page shows how to give that
approval once, keep it current and undo it. The contract is in the
[controller tool policy](specs/base/controller.md#signed-downloads-and-the-trust-commands)
and in [signers](specs/trust/trust.md#signers).

Run each command as the operator on the controller. Commands that change
the policy ask for `sudo` and write only `/etc/bootwright/tools.json` and the
key files under `/etc/bootwright/trust/signers/`. Add `--dry-run` to any of
them to see the change first.

## What a fresh controller trusts

Nothing. The Bootwright build holds no digest, no key and no fingerprint of
any vendor. A file that came with the build could be wrong, and a fix to it
would need a new build. So the administrator declares what to trust, on the
controller, in `/etc/bootwright/tools.json`. The policy applies to every
context on the controller.

Until you approve a download, `controller prepare` stops with
`trust.content-unavailable` and names the missing approval. It needs one of
three approvals for each file:

| Approval | Use it when | What it trusts |
| --- | --- | --- |
| A signer | The vendor signs its releases (Red Hat, Helm). | Every release of the covered tools that the vendor signs with that key, now and later. |
| A digest | The vendor signs nothing (Kustomize, virtctl), or you want one exact file. | Only the bytes with that SHA-256. |
| A catalog import | The controller has no route to the vendor. | The file you added, with the digest you checked. |

Show the current policy at any time. The command reads only and never prints
key material.

```sh
bootwright controller trust show
```

## Add the Red Hat signer once

Red Hat signs the checksum message of each OpenShift client release. The
message is `sha256sum.txt.gpg` in the release directory, for example
`https://mirror.openshift.com/pub/openshift-v4/x86_64/clients/ocp/<version>/`.
Red Hat release key 2 (key id `199E2F91FD431D51`) signs it. The message
holds the checksum list inside the signature, so Bootwright reads only the
list that the signature covers.

1. Open the Red Hat page for product signing keys,
   `https://access.redhat.com/security/team/key`, in a browser you trust.
2. Download the public key of release key 2 from the link on that page to a
   file, for example `redhat-release-key-2.asc`. As of this writing the link is
   `https://security.access.redhat.com/data/fd431d51.txt`, and it serves that
   key. The file starts with a few lines that describe the key, before the
   `-----BEGIN PGP PUBLIC KEY BLOCK-----` line. Keep the file as it is:
   Bootwright reads only the key block and stores only the key. It never
   trusts those lines, so do not take the fingerprint from them.
3. Copy the fingerprint of release key 2 from the page. Do not copy it from
   the key file: a substituted file would carry its own fingerprint. As of
   this writing the page shows `567E 347A D004 4ADE 55BA 8A5F 199E 2F91 FD43 1D51`.
   Compare it with the page yourself, because Red Hat can publish a new key.
4. Run the command with the full fingerprint. Spaces are allowed.

```sh
bootwright controller trust signer add --name redhat \
  --from-file ./redhat-release-key-2.asc \
  --fingerprint "567E 347A D004 4ADE 55BA 8A5F 199E 2F91 FD43 1D51" \
  --tools openshift-clients,openshift-install,oc-mirror \
  --signed-list sha256sum.txt.gpg
```

Bootwright shows the fingerprint, the user ids, the key's dates, the tools
and the origin. Check them against the page and type the acceptance id at the
question. The command refuses to run in a script, because only a person at a
terminal may add a key. `--from-url <https url>` reads the key from an
address instead of a file, but a file you checked is safer. With `--dry-run`
use `--from-file`.

The signer covers only the three families you named, and only downloads from
the vendor's location, `mirror.openshift.com`. It never approves `helm`.

Every download starts at that location. If the location redirects a file to
another host, such as a download CDN, Bootwright stops before it reads the
file, with `trust.signature-failed` naming that host. Confirm on the vendor's
pages that the vendor serves its files from that host, then add the signer
again with `--origins <host>` (several hosts are separated by commas). The
vendor's own host always stays. `--dry-run` labels an added host as a new
approval. The catalog then records the host each file really came from.

If the page lists a key that the controller's `gnupg2` cannot verify, such
as a post-quantum key, use the RSA release key instead. See
`trust.signer-key-unsupported` below.

## The FIPS installer

A FIPS cluster needs `openshift-install-fips`, which `oc` extracts from the
release image. When the Red Hat signer covers `openshift-install`, as in the
command above, there is no further step. The signed list of each release
also names `release.txt`, and its `Pull From:` line names the release image
by digest. `controller prepare` verifies the list, checks the SHA-256 of
`release.txt` against it, reads that one digest and pulls the image only by
that digest. `controller check` reports the installer as `[NEED]` with the
signer that approves it, and `controller trust show` names that signer as
`releaseImageSigner`.

If the signer was added without `openshift-install`, add it again with the
same key and `--tools openshift-clients,openshift-install,oc-mirror`.

A controller that does not use the signer for this, or that imports the
installer by hand, approves one release image per version instead. Take the
digest from the vendor's release notes or from `release.txt` and check it
there. An entry for a version decides before the signer.

```sh
bootwright controller trust release-image set --version 4.22.22 --sha256 <64 hex digits>
```

A revoked digest is refused whichever of the two approves it.

## Approve Helm

Helm publishes a detached signature next to each archive, with the suffix
`.asc`. Declare that layout with `--signature-suffix`:

```sh
bootwright controller trust signer add --name helm \
  --from-file ./helm-release-key.asc \
  --fingerprint "<full fingerprint from helm.sh>" \
  --tools helm \
  --signature-suffix .asc
```

Helm publishes the keys of its maintainers in a `KEYS` file. Find it and the
fingerprint of the key that signed your release in the Helm documentation on
helm.sh, and confirm both there. Bootwright accepts one key per signer, and
only one signer may cover `helm`, so put only the key that signed the release
in the file. When a later Helm release is signed by another maintainer's key,
add the `helm` signer again with that key.

## Approve Kustomize and virtctl

Kustomize and KubeVirt `virtctl` publish no signature that Bootwright can
check. Approve each exact file by its SHA-256 digest. Take the digest from
the vendor's release page, or from the checksum file next to the release,
and check that the page is the vendor's.

```sh
bootwright controller trust approve --artifact kustomize-5.8.3 --sha256 <64 hex digits>
```

When you have no digest from the vendor, let Bootwright download the file and
show its digest:

```sh
bootwright controller trust approve --artifact virtctl-1.10.0 \
  --from-url https://<vendor release url>
```

This works only at a terminal. Bootwright downloads the whole file over
verified TLS, prints its SHA-256 and size, keeps none of the bytes, and asks
you to confirm. When the address is not on the vendor location's host, for
example a mirror, it warns that the file came from elsewhere. Compare the
digest with what the vendor publishes before you confirm.

What this trust means: the approval is for those exact bytes under that exact
name. Bootwright has not shown that the vendor produced them. With
`--from-url` the digest proves only that the download matches itself at this
moment, so it is as good as the address and the TLS certificate you reached.
A new release needs a new approval.

## When a vendor ships a fix

If a signer covers the tool, there is nothing to do. Declare the new patch
release in the environment, and run:

```sh
bootwright controller prepare --dry-run
bootwright controller prepare
```

Bootwright fetches the vendor's signature for the new version, verifies it
with the signer's key, finds the file's digest in the signed list and admits
the file with that proof. No new Bootwright build and no typed digest are
needed.

For Kustomize and virtctl, approve the new digest as above.

To check what is approved, run `controller trust show` and see that the
tool's family is in a signer's tools. To check what is in the catalog, run
`bootwright catalog artifact show --name <tool>-<version>`. It prints how the
file was approved, without the signature bytes. `bootwright controller check`
reports tools that are still missing.

A signature says the vendor published a file, not that it is safe now. A
signed list for an older, vulnerable version still verifies. The declared
version selects the file. Block an unsafe build as shown next. Bootwright
does refuse an older release's list served in place of the requested one: the
list must name a file of the requested version, so it never approves a file
without a version in its name, such as `oc-mirror.tar.gz`, from another
release.

## Replace or repair a signer's key

Run `controller trust signer add` again with the same `--name` to replace a
key, for example when the vendor extends its expiry. The plan shows the
current key's state and dates beside the new one. If the current file records
that the key is revoked and the new copy does not, Bootwright warns that the
key would become usable again. Replace it only after the vendor confirms that
the key is not revoked.

A key file that is missing, unsafe or not one armored public key disables only
its signer. Other approvals and signers keep working. `controller trust show`
reports the signer's key as `unusable` with the reason, `controller check`
names it, and a download in its scope stops with `trust.content-unavailable`.
Repair it with `controller trust signer add` of the same name, which writes a
new `root:root` `0644` key file, or remove the signer with
`controller trust signer remove`.

A command that changes the policy holds the controller only from your
confirmation to the end of the write, so leaving its question open never
blocks `controller install` or `controller uninstall`.

## Revoke, withdraw and remove

Revoke a build that must not run again. A revoked digest beats every
approval, signature, pin and catalog entry. Find the digest with
`bootwright catalog artifact show --name <name>` or from the vendor notice.

```sh
bootwright controller trust revoke --sha256 <64 hex digits>
```

Undo a revocation only after the reason for it is gone. It needs a person at
a terminal and takes no `--yes`. Bootwright warns that the bytes become usable
again through every approval that names them.

```sh
bootwright controller trust revoke --remove --sha256 <64 hex digits>
```

Withdraw the approval of one download. A catalog entry that the approval
admitted stays usable until you revoke its digest. A later download of that
artifact needs a new approval.

```sh
bootwright controller trust approve --remove --artifact kustomize-5.8.3
```

Remove a signer and its key file. Files that the signer approved stay in the
catalog and stay usable until you revoke their digest. Later downloads of its
tools need another approval. `catalog verify` then reports those entries as
`trust.provenance-unchecked`.

```sh
bootwright controller trust signer remove --name redhat
```

To stop the use of a file that a removed signer approved, revoke its digest.

## Offline controllers

A controller with no route to the vendor imports the file instead. Download
and check the file on another host, then bring it over.

```sh
bootwright catalog artifact add --name kustomize-5.8.3 \
  --from-file ./kustomize.tar.gz --sha256 <64 hex digits>
bootwright catalog verify
```

The entry records its provenance: that the operator admitted it, with the
SHA-256 and size. Nothing checks a vendor signature, so the `--sha256` you pass
is your own check.

An entry that has no recorded provenance is refused. This covers an entry
that an earlier build added. Bootwright reads it nowhere, `catalog verify`
included. Delete it and add it again:

```sh
bootwright catalog artifact delete --name helm-4.3.3
bootwright catalog artifact add --name helm-4.3.3 \
  --from-file ./helm --format binary --sha256 <64 hex digits>
```

`catalog artifact delete` refuses with `destroy.in-use` while a declared
object still names the artifact.

## Troubleshooting

| Code | What it means | What to do |
| --- | --- | --- |
| `trust.content-unavailable` | A needed file is missing, unapproved, revoked, an entry has no provenance, `tools.json` is unsafe or invalid, or the signer that would approve the file has an unusable key file. | Run `bootwright controller check`. Read the artifact, family and origin in the message. Approve it with `controller trust approve` or `controller trust signer add`, or import it with `catalog artifact add`. For a revoked digest, undo the revocation only if the reason is gone. For an entry without provenance, delete and add it. For an unsafe `tools.json`, make it and its directories `root:root` and not writable by group or others. For an unusable key, add the signer again or remove it. |
| `trust.signature-failed` | The vendor's signature, the signer's key or the checksum list failed a check, a fetch was redirected to a host outside the signer's origins, neither the list nor the file name carries the requested version, or the signed `release.txt` of a FIPS installer differs from its line or does not name one release image by digest. | Do not approve the file by digest until you verified it elsewhere. Check that the proxy and egress route reach the vendor unchanged. If the message names a redirect host that the vendor really uses, add it with `--origins`. If the key is expired or revoked, add the vendor's current key. If the vendor moved its signatures, add the signer again with the new layout. |
| `trust.signer-fingerprint-mismatch` | `--fingerprint` is not a full fingerprint, or differs from the key's. | Copy all 40 or 64 digits from the vendor's page, not from the key file. If it still differs, the file is not the vendor's key: download it again. |
| `trust.signer-key-refused` | The file holds no key block, a second block such as a signature or a private key, several keys, a secret key, or a key that is expired, revoked or cannot sign. | Use the vendor's current public key, one key per file. Never supply a private key. |
| `trust.signer-key-unsupported` | The controller's `gnupg2` cannot verify the key's algorithm. | Use another key that the vendor publishes for the same content, such as its RSA release key. Or move to a host release whose `gnupg2` supports it and run `bootwright controller install`. |
| `trust.provenance-changed` | The recorded list or signature of a catalog entry changed, or no longer verifies. | Delete the entry with `catalog artifact delete`, let `controller prepare` download it again or add it, then run `catalog verify`. |
| `trust.provenance-unchecked` | A note: no declared signer has the entry's recorded fingerprint, its key file is unusable, or its key expired. The entry stays usable. | Nothing is required. To check it again, add or repair the vendor's signer. To stop its use, revoke its SHA-256. |
| `trust.tls-verification-failed` | TLS to the vendor or mirror failed. | Declare the CA bundle of the endpoint, or correct the address. |
| `trust.sha256-mismatch` | The file's digest differs from `--sha256`. | Check the file and the value, then add it again. |
| `trust.catalog-key-taken` | Other bytes already hold that catalog name. | Add the bytes under a new name, or delete the old entry first. |
| `trust.catalog-entry-changed` | A stored entry no longer matches its digest. | Delete the entry and add it again with the right file. |
| `cli.not-confirmed` | A command that needs a person ran in a script, or with `--yes`. | Run it at a terminal and type the acceptance id. |
| `cli.usage` | A flag value is wrong: a family outside the list, an origin that is not a lower-case host name, a digest that is revoked, or an artifact that has no approval to remove. | Read the message and correct the value. |
| `safety.object-busy` | Another administrator changed `tools.json` while you reviewed. | Run the command again and review the new diff. |

The other `trust.*` codes concern package, source and host-key trust. See
the [diagnostics table](specs/trust/trust.md#diagnostics).
