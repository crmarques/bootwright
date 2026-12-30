# Downloads

- **Area:** `controller` (rules `CONTROLLER-n`, codes `downloads.*`)
- **Owns:** How a program of a vendor comes to the controller, who vouches for it, where
  it is kept
- **Related:** [controller](controller.md), [trust](../trust/trust.md),
  [networks](networks.md), [extensions](../core/extensions.md)

## Model

Some vendors tie a program to the release of their product, for example the installer of
a cluster. Such a program cannot be a package of the host. An implementation lists every
program that it calls on the controller in `tools`.

| Entry in `tools` | Where it comes from | Who vouches for it |
| --- | --- | --- |
| `package` | `controller install` adds it with the `dnf` of the host. | The signature check of `dnf` |
| `url` | Bootwright downloads it from the vendor, in the version that the object names. | A list of checksums that the vendor signed |

```
 url ──► file ──► SHA-256 ─────────────┐
                                       ├─ equal? ──► kept, then used
 list ─► signature ok? ─► its line ────┘
             ▲
   /etc/bootwright/keys/<extension>.asc
```

The key is a choice of the administrator. They get it from the vendor, compare its
fingerprint, and put it in place once. The README of the extension says where the vendor
publishes both. Bootwright holds no key.

A downloaded program lies below `/var/lib/bootwright/downloads/`, with its list and its
signature. All contexts use it. The folder can be deleted at any time. A controller
without a way to the vendor works too: put the same files there by hand.

Other content is not a download of this file:

| Content | Rule |
| --- | --- |
| The boot image of a `MachineOS` | The operator puts it on the controller. Its `sha256` in the input vouches for it (OS-59). |
| The container image of a service on the controller | The spec of its extension |
| Images and packages of a machine or cluster | The machine or cluster fetches them ([trust](../trust/trust.md)) |

## Rules

### Which program

- **CONTROLLER-57** Bootwright MUST take a program only from an entry in `tools` of the
  implementation that calls it. The entry holds no key and no checksum.
- **CONTROLLER-22** Bootwright MUST NOT search `PATH` for a program. One of a `package`
  comes from `/usr/bin` or `/usr/sbin`, one of a `url` from the folder of downloads.
- **CONTROLLER-83** A download MUST have exactly the version that the object names in
  the field of `versionFrom`. Two objects with different versions use two files side by
  side.

### Fetching

- **CONTROLLER-84** `apply` MUST have every program that its units need, downloaded and
  verified, before the first effect on the platform. `plan` downloads nothing and lists
  what is missing. What it cannot look at without that is `unknown`. Each other command
  downloads what is missing of an implementation right before the first call that can use
  it, for example `capture` after the update of a cluster, or on a new controller.
- **CONTROLLER-85** A download MUST use `https` with a verified certificate, also after
  each redirect, and the [proxy](networks.md) of the controller. When it fails, the
  message names the host that did not answer (`downloads.failed`).

### Verifying

- **CONTROLLER-47** Bootwright MUST keep or use a downloaded file only when all of this
  holds. Any other result refuses it (`downloads.signature`), and there is no flag to go
  on.

  | Check | Holds when |
  | --- | --- |
  | Signature | `gpgv` with only the key of this extension accepts the list. The key is not expired or revoked, and the hash is not MD5 or SHA-1. |
  | List | When the list is itself a signed message, only what `gpgv` writes out of it is the list. |
  | File | Exactly one line of the list names the file, with the SHA-256 of the downloaded bytes. |
  | Version | The name of at least one file in the list carries the version (CONTROLLER-68). |
- **CONTROLLER-68** A file name carries a version when no digit or period stands
  directly before it, and directly after it comes the end of the name, a file ending such
  as `.tar.gz`, or `-` with the name of an architecture and then one of these. So the
  genuine list of another release, also of `4.2.1-rc.1` for `4.2.1`, never vouches for a
  file whose name has no version.
- **CONTROLLER-86** The key MUST come from `/etc/bootwright/keys/<extension>.asc`, a
  file of `root` that no other account can write. When it is missing, Bootwright refuses
  before the download (`downloads.no-key`), and names the file and the README.
- **CONTROLLER-87** From an archive, Bootwright MUST take only the one regular file that
  has the name of the tool. When there is none or a second one, it refuses the archive
  (`downloads.archive`).

### Keeping

- **CONTROLLER-88** A file MUST get its final place only after it was verified, in one
  step. An interrupted download leaves nothing that a later command could use.
- **CONTROLLER-89** Before a command uses a kept file for the first time, it MUST pass
  CONTROLLER-47 again with the kept list, without the network. This holds in the same
  way for a file that a person put there.

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `downloads.failed` | CONTROLLER-85 | Check the proxy and the way to the named host. Or put the files into the named folder by hand. |
| `downloads.no-key` | CONTROLLER-86 | Get the key from the vendor, compare its fingerprint as the README of the extension says, and put it into the named file. |
| `downloads.signature` | CONTROLLER-47 | Do not use the file. Check that no proxy changes downloads, that the version exists, and that the key is the present one of the vendor. |
| `downloads.archive` | CONTROLLER-87 | This is a defect of the extension, or the vendor changed the archive. Report it. |
