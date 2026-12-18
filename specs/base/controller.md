# Controller

- **Area:** `controller` (rules `CONTROLLER-n`, codes `controller.*`)
- **Owns:** Controller installation, permissions, client tools, logs, FIPS and removal
- **Related:** [machines](machines.md), [trust](../trust/trust.md),
  [access](../trust/access.md), [git](../gitops/git.md)

## Model

`controller status` and `controller check` only read. CONTROLLER-32 and
CONTROLLER-33 state what each reports.

`controller install` prepares the controller once for a Bootwright build. It reads no
desired state, so it works before any context exists. One prepared controller
serves every context on it.

| Item | What it is |
| --- | --- |
| Host packages | The packages that Bootwright needs on the controller, from the host's own repositories. |
| Ansible runtime | The runtime that runs playbooks. It ships inside the Bootwright build. |
| Default add-ons | The packages that ship inside the build, added to the catalog. |
| Sync timer units | Systemd templates for contexts with published repositories ([git](../gitops/git.md)). |
| Store | `/var/lib/bootwright`: the contexts, the catalog and the claims on physical machines. |
| Tool cache | The clients that steps need, kept by tool name and version. A step adds an entry when it first needs it. |
| Log directory | `/var/log/bootwright`: the logs of operations, `controller install` and `controller uninstall`, and the `packages-<UTC time>.output` of each package transaction. |
| Package record | `controller-packages.json` in the store: the packages that the `dnf` transactions of `controller install` and `controller prepare` added. |
| Hosted root | `/var/lib/bootwright-hosted`: what a context realizes on the controller as a workload host ([services](services.md)). |
| Staging | `/var/lib/bootwright-staging`: the executable scratch of playbook runs. |
| Image prefix | `/var/lib/libvirt/images/bootwright`: the guest disks of a libvirt provider on the controller ([providers](providers.md)). |

Base packages, which `controller install` adds when missing:

| Package | Why |
| --- | --- |
| `openssh-clients` | Bootwright reaches machines over SSH. |
| `git` | Bootwright keeps the copies of repositories. |
| `python3` | The Ansible runtime needs the host's Python. |
| `gnupg2` | `gpgv` verifies vendor signatures with a declared signer's key, and `gpg` reads a key file (CONTROLLER-47, CONTROLLER-49). |

A step that needs another package on the controller, for example `podman`
for a local service, adds it during apply (CONTROLLER-2). Controller
checks and preparation exclude service-host packages even when the service
runs locally. Image resolution can still need `skopeo` on the controller.
For physical Machines with an installer or maintenance image, check
and prepare the controller tools for RAM inventory with `lorax`,
`xorriso`, `squashfs-tools`, `e2fsprogs`, `binutils` and `dracut`.
The controller uses `unsquashfs` from `squashfs-tools` to extract the
installer filesystem for the inventory image's SSH runtime.

[Environment](../api/environment.md) can override the build defaults for
Helm and Kustomize.

`destroy` and `context delete` keep the tool cache. Only `controller uninstall` removes
it.

The controller host is the Machine with `spec.access.local`, and
[machines](machines.md) allows at most one such Machine. Declaring it lets a
service or a libvirt provider be placed on it. Bootwright reaches it locally,
without SSH. Use `spec.os.provided` and declare dial targets under
`spec.network.contacts`. Installing a service never gives Bootwright control
of the host's addresses.

```yaml
# excerpt of examples/cloud-platform/input-files/infra/machines/controller.yaml
apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: controller

spec:
  os:
    provided: {}

  access:
    local: {}
```

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Add host packages | The host's `dnf` with the host's repositories. Presence is read with `rpm`. |
| Sync timer units | systemd template service and timer units. [git](../gitops/git.md) enables a timer only while the context has a published repository. |
| Run playbooks | The `ansible-core` runtime of the build. |
| OpenShift installer, `oc`, `kubectl` | The OpenShift client and installer downloads of Red Hat, for one version. `kubectl` comes in the client archive. |
| FIPS installer | The OpenShift installer that Red Hat publishes for FIPS mode, for one version. |
| `oc-mirror` | The OpenShift mirror plugin download of Red Hat, for one version. |
| `virtctl` | The KubeVirt release download. |
| `govc` | The govmomi release download for steps that explicitly require the CLI. |
| pyVmomi | The vSphere adapter uses the SDK pinned in the [controller runtime](../../internal/controller/runtimelock/lock.json). |
| Read the FIPS state | The kernel flag `/proc/sys/crypto/fips_enabled` of the controller. |
| Verify a vendor signature | `/usr/bin/gpgv` of the host's `gnupg2`, with a keyring of exactly one declared key. `/usr/bin/gpg --show-keys` reads a key file in an empty private home directory. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Catalog entry of a default add-on | The SHA-256 that the catalog recorded when `controller install` added it. | `controller install` adds it. |
| Client in the tool cache | Its tool name and version, and a complete file. | The step that needs it gets it again. |
| Host package that Bootwright added | An entry of the package record: `<name>.<arch> <epoch>:<version>-<release> <install time>` as `rpm` lists it after the transaction, whose `<name>.<arch>` the listing before the transaction lacked. | The package was on the host before, or another tool added it. `controller uninstall` keeps it. |
| Store, log directory | The marker file `.bootwright`, a root-owned `0700` directory. | Not Bootwright's. |
| Hosted root, staging, image prefix | Its fixed name, a root-owned directory that no group or other may write, not a link and on its parent's device. | Not Bootwright's. |

The runtime, the template units and the controller Machine are never owned:
`controller install` makes the first two whole, and `controller uninstall`
removes only what CONTROLLER-29 and CONTROLLER-44 name. `/etc/bootwright`
holds files that the controller administrator writes, for example
`tools.json` and the signer keys under `trust/signers/` (CONTROLLER-34), and no
uninstall touches it.

## Rules

### Build

- **CONTROLLER-35** `make container-build` MUST use `CONTAINER_ENGINE`
  (Podman before Docker by default) to build the Linux CLI with the pinned
  Go toolchain and the same locked runtime as `make build`. Export only
  `bootwright` into `CONTAINER_OUT` (default `bin`). Pass proxy and module
  settings as build secrets. Capture the CLI-14 identity on the host and
  check that the binary reports the supplied commit before export. Keep
  Git metadata files out of the build context. A failed build or incomplete
  export MUST leave any existing executable intact.

### Install

- **CONTROLLER-1** If the host is not an x86_64 host of the Fedora or RHEL
  family with `dnf` and `rpm`, Bootwright MUST refuse `controller install`.
  The build targets `linux/amd64` only: code that needs the host's kernel
  interfaces carries the `linux && amd64` build constraint, and its
  `!(linux && amd64)` counterpart only refuses.
- **CONTROLLER-2** When `controller install` or a step needs a package that the
  controller lacks, Bootwright MUST add it with the host's own `dnf` and
  repositories before it acts, and MUST NOT change the repositories, turn off
  a check of `dnf` or ask the operator to install it.
- **CONTROLLER-3** If the host's repositories cannot supply such a package,
  Bootwright MUST refuse `controller install` (`controller.package-unavailable`) or fail
  the step (`apply.step-failed`, [apply](../lifecycle/apply.md)).
- **CONTROLLER-4** When `controller install` runs, Bootwright MUST prepare the Ansible
  runtime from files inside the build and MUST NOT download any Python
  package.
- **CONTROLLER-5** When `controller install` runs, Bootwright MUST add each default
  add-on of the build to the catalog and MUST NOT remove or replace any
  catalog entry.
- **CONTROLLER-6** When `controller install` runs, Bootwright MUST add the sync timer
  template units. Installation alone starts no timer. An infrastructure-only
  context needs neither a published Git repository nor a sync instance.
- **CONTROLLER-7** When the host already has everything that `controller install`
  prepares for this build, Bootwright MUST report "Nothing to do." and MUST
  NOT change anything or use the network.
- **CONTROLLER-8** While an operation runs in any context, Bootwright MUST
  refuse `controller install` (`safety.context-busy`,
  [safety](../lifecycle/safety.md)).
- **CONTROLLER-9** While `controller install` or `controller uninstall` works, Bootwright MUST
  refuse a second `controller install` or `controller uninstall` and every operation
  (`safety.context-busy`).
- **CONTROLLER-10** If this build of Bootwright has not completely prepared
  the controller, Bootwright MUST refuse every command except `controller install`,
  `controller uninstall`, `controller status`, `controller check`, `version`, `help`, `completion`, `explain`, `schema` and
  offline `validate --from-dir` without a context. This CI check uses
  the build's public packages and requires no access to controller state.

- **CONTROLLER-32** `controller status` MUST only read the installation
  receipt. It MUST report whether the controller is installed, the recorded
  build and runtime, and whether the receipt matches this executable
  (`matchesBuild`). With no receipt it reports not installed and still
  succeeds.
- **CONTROLLER-33** `controller check` MUST report local readiness even
  before installation. Check the supported platform, base RPMs, Python ABI
  against the embedded lock, protected store and log directories, receipt
  and executable match, runtime digest, sync templates and default add-ons.
  Check `tools.json` and, for each signer, that its key file passes the
  checks of CONTROLLER-34 and that the key is not expired or revoked. A
  signer that fails is reported by name and blocks only the downloads in
  its scope.
  Check the hardware ledger and operation log if present. Verify their
  protection under CONTROLLER-13 and CONTROLLER-14 without changing them.
  Include the status fields. A different build fails the check.
- **CONTROLLER-36** Check the named context or, when omitted, the current
  context of the invoking account. Both forms MUST give the same report.
  Only an absent selection allows a host-only check. An invalid, stale or
  unknown selection MUST fail. Verify context identity, readable keyring,
  records, local blueprint and required packages and executables. For an
  unfinished operation use its recorded inputs and tool pins. Check local
  archives and existing cached clients without installing or refreshing them.
  Leave remote checks to execution. Never contact a target, fetch content,
  write controller state or print credentials.
- **CONTROLLER-37** Report each independent check and a remedy for each
  failure. Return the completed report with exit 1 (`controller.not-ready`)
  if any check fails. Mark missing dependencies eligible for preparation
  with `[NEED]` and `canPrepare: true`. Use `[FAIL]` for other problems.
  A refusal before inspection has no report.
- **CONTROLLER-42** Before Bootwright starts the host's Python interpreter
  and on every entry into the prepared runtime, it MUST check the base
  interpreter outside the pinned runtime tree: the resolved executable,
  the standard library `lib64/python<abi>` and its `lib-dynload` beside it,
  and every directory above each, MUST be owned by root and not writable by
  group or others. Neither standard library directory may hold a
  `sitecustomize`, `usercustomize` or `.pth` startup hook. A started
  interpreter MUST report the checked directories as its standard library.
  Otherwise Bootwright MUST refuse (`controller.interpreter-unsafe`), and
  `controller check` reports the interpreter as failed.

Use a root-owned executable and protected parent directories. Preparation
binds the SHA-256 of that executable and the runtime tree in a private
installation receipt. Job files stay outside the prepared tree. The
controller uses one `bootwright-sync@` instance per context and published
repository so each branch can have its own interval. The service receives
validated names and runs only `git sync`. Credentials stay in the
controller keyring.

An upgrade of Bootwright is a new build, then `controller install`. The new build
continues from the records of the contexts ([plan](../lifecycle/plan.md)).

### Who may run Bootwright, and logs

- **CONTROLLER-11** When a command needs root rights and the account is not
  root, Bootwright MUST use the host's `sudo`.
- **CONTROLLER-12** If the account is not root and the host's `sudo` does not
  allow it, Bootwright MUST refuse the command, except a session command or
  `access show` that [access](../trust/access.md) passes to the delegated
  entry.
- **CONTROLLER-54** Bootwright MUST create each file and folder that a
  command writes at a path the operator names (`--output-file`,
  `--output-dir`) with the rights of the invoking account. When `sudo`
  started Bootwright, it never creates them as root, and what it creates
  belongs to the invoking account.
- **CONTROLLER-55** Bootwright MUST refuse with `cli.usage` an output path
  that the invoking account cannot write, and an output file that already
  exists, and write nothing there.
- **CONTROLLER-56** When Bootwright cannot resolve the invoking account,
  from the identity that `sudo` reports when it runs as root or from its own
  process otherwise, it MUST refuse the command before it acts
  (`controller.account-unverified`).
- **CONTROLLER-41** When `sudo` starts Bootwright as root, Bootwright MUST,
  before it reads any other variable, remove every environment variable
  except those that sudo sets (`HOME`, `LOGNAME`, `USER`, `USERNAME`,
  `MAIL`, `SHELL`, `PATH`, `TERM`, `LANG`, `LANGUAGE`, `LC_*`,
  `SUDO_COMMAND`, `SUDO_USER`, `SUDO_UID`, `SUDO_GID`, `SUDO_HOME`,
  `SUDO_TTY`), the ambient proxy names `HTTPS_PROXY`, `https_proxy`,
  `NO_PROXY` and `no_proxy`, and the terminal hints `COLORTERM` and
  `NO_COLOR`. A variable that acts on the process before it can be removed,
  `GODEBUG`, `GOTRACEBACK`, `GOGC`, `GOMEMLIMIT`, `GOMAXPROCS`, `GORACE`,
  `GLIBC_TUNABLES` or a name that starts with `LD_` or `MALLOC_`, MUST
  refuse the command before it acts (`controller.environment-refused`).
  Before it runs `sudo`, Bootwright MUST pass it only the variables it keeps.
- **CONTROLLER-52** While an ordinary command runs through Bootwright's
  own sudo elevation, the unprivileged parent MUST refresh the local sudo
  timestamp noninteractively. Keep the same parent and terminal. Use half
  the listed positive timeout, at most 30 seconds, or 30 seconds when
  unknown. Skip disabled, unlimited or impractically short timeouts.
  Never read a password, change policy or refresh delegated sessions.
  Bound each refresh to five seconds. On failure stop refreshing and let
  the command finish. Warn once in text mode after the child exits if
  refresh stopped after a success. Forward cancellation, stop and reap
  helpers and preserve the child's output and exit status.
- **CONTROLLER-13** Bootwright MUST keep the store, with the keyrings and the
  catalog, readable by root only. Read or append hardware claims,
  context records, journal snapshots, event logs and audit logs only
  through verified root-owned regular files with mode `0600` and one
  link. Reject symbolic links in the path and refuse special files.
- **CONTROLLER-14** Bootwright MUST write the log of every operation, of
  `controller install` and of `controller uninstall` under `/var/log/bootwright`.
  Keep the output of each package installation that `controller install`
  or `controller prepare` runs, and of the package removal that
  `controller uninstall` runs, there as `packages-<UTC time>.output`,
  readable only by root and bounded as [OUTPUT-34](../cli/output.md) states.
  A completed uninstall removes these files with the log directory; a
  failed one keeps them.

The host's administrator decides which accounts may become root. The
`SessionAccessPolicy` of [access](../trust/access.md) does not govern this.
An account that `sudo` admits only to the delegated entry reaches the session
commands through [access](../trust/access.md).
No rule reads a log, so losing the logs changes no outcome.

### Context preparation

- **CONTROLLER-38** For a new operation, `controller prepare` and `apply`
  MUST derive preparation from the selected context and scope. Review
  missing host packages, downloads and extractions before changing the
  controller. Preparation alone MUST leave the platform and Git copies
  untouched. Check and dry run MUST do no acquisition. When preparation
  is needed, apply previews that phase first. Review infrastructure after
  preparation. A prior infrastructure acceptance never approves new tools.
- **CONTROLLER-39** MUST reuse eligible catalog and host tools first.
  Check host executables in the same fixed order used at runtime. For
  `unsquashfs`, try `/usr/bin` then `/usr/sbin`. Only an absent path permits
  fallback. After installation, report any missing executable with its
  package and checked paths.
  Download automatically only an exact version of a family that
  CONTROLLER-34 lists, from the build's fixed vendor location of that
  family. Decide the bytes of each tool in this order and stop at the first
  step that decides:
  1. A SHA-256 in `revoked` of `tools.json` refuses those bytes, whatever
     approves them (`trust.content-unavailable`).
  2. A catalog artifact of the exact name supplies the tool (TRUST-4). Its
     recorded provenance (TRUST-48) approves it; an entry without one is
     refused (`trust.content-unavailable`). A
     `downloads` entry of that name with another SHA-256 blocks it
     (`trust.content-unavailable`).
  3. A `downloads` entry of the exact artifact name approves a download
     whose bytes have that SHA-256.
  4. A signer whose scope covers the family and the origin (TRUST-47)
     approves a download that passes CONTROLLER-47. A failed check blocks
     (`trust.signature-failed`) and never falls through to another
     signer or step.
  5. Otherwise Bootwright MUST block the dependent work
     (`trust.content-unavailable`). It names the artifact, the family and
     the origin, and the remedies `controller trust approve`,
     `controller trust signer add` and `catalog artifact add`.

  The build approves nothing. Never replace damaged, revoked or pinned
  content. Admit each download to the catalog with its provenance and
  check payloads before use. For a renderer family choose the highest
  patch that a `downloads` entry approves in the supported range. When
  none does and a signer covers the family, choose the build's default
  version, or the exact version that the build tool selector names. A
  signer approves a family's download only from the build's fixed vendor
  location, so `origins` names that location's host and the hosts that
  its redirects may end on.
  Honor the selected egress profile, proxy exclusions and CA bundle.
  Require a local import when routes conflict. Check required Secret
  references after confirmation and before installing packages.
- **CONTROLLER-40** For automatic FIPS extraction, MUST use the verified
  matching `oc` and a release image digest approved for that exact
  version. Decide the digest in this order and stop at the first step that
  decides:
  1. A digest in `revoked` of `tools.json` refuses that release image,
     whatever approves it (`trust.content-unavailable`).
  2. A `releaseImages` entry of the version approves its digest.
  3. A signer whose `tools` include `openshift-install`, whose `origins`
     hold the host of that family's fixed vendor location, and whose layout
     is `signedList` or `checksumList`, approves the digest that the
     release's signed `release.txt` names (CONTROLLER-53). A failed check
     blocks (`trust.signature-failed`) and never falls through.
  4. Otherwise block the extraction (`trust.content-unavailable`). The
     message names `controller trust release-image set`,
     `controller trust signer add` for a signer that covers
     `openshift-install` with a listed layout, and `catalog artifact add`.

  Pull the release image by that digest, never by a tag. At acquisition a
  `releaseImages` digest MUST still equal the one the review showed, or
  Bootwright refuses until the operator reviews again
  (`trust.content-unavailable`). Revoking a release image digest also
  blocks the use, and fails the `catalog verify`, of an installer already
  extracted from it (CONTROLLER-20, TRUST-49). `controller check`
  reports an extraction that step 2 or 3 approves as ready for
  preparation and names its approval: `releaseImages`, or the signer. Check
  and dry run fetch nothing, so a signer's digest is known only at
  acquisition. Use only a permitted
  vendor route and lend the declared pull Secret privately for this call.
  Never fall back to a different installer. Use a local catalog import
  for disconnected or custom sources. The declared proxy CA MUST extend
  the controller's system trust for registry requests and redirects, with
  no change to host trust. On failure, report the artifact and a safe
  reason when known. Never print subprocess output or credential material.

See DEC-123 and DEC-138. The build holds, for each family, the fixed
vendor location of the download, and no digest, key, fingerprint or
signature layout (TRUST-12, CONTROLLER-34).

### Client tools

- **CONTROLLER-15** Installation and replay MUST use the exact release's
  installer (including the FIPS variant) and OpenShift client archive.
- **CONTROLLER-16** For a running cluster, Bootwright MUST prefer the
  `openshift-clients-<version>` pair from its verified release. Only when
  absent may a site approve another patch of the same minor for that
  release. Require vendor support and skew checks against every API server.
- **CONTROLLER-17** Select `virtctl` for the hosting provider. Bootwright
  MUST check both client and host versions before upload. For `govc` use
  the build default.
- **CONTROLLER-18** A release copy MUST use the `oc-mirror-<version>` of that release. Without it in the catalog, Bootwright MUST prepare it under CONTROLLER-39 or block the copy with `trust.content-unavailable`.
- **CONTROLLER-19** Bootwright MUST reuse an operation's exact renderer
  version, source, artifact name and digests. For a new selection, use
  the [build tool selector](../api/environment.md#build-tools) or, by
  default, the major of the build's preferred release. Limit selection
  to accepted minor families. A full version requires the exact name.
  Otherwise choose the highest matching catalog name by numeric component,
  with a missing component ordered below zero. Thus `helm-4.3.10` outranks
  `helm-4.3.9`, then `helm-4.3`, then `helm-4.2.9`, then `helm-4`.
  Probe only the winner. Its exact version MUST match the name and selector.
  Invalid, changed or revoked content blocks use without downgrade. Only
  when there is no matching entry, pin or override may
  Bootwright use the executable `/usr/bin/helm` or `/usr/bin/kustomize`,
  and only if it is a root-owned regular file in protected directories and
  its probed version belongs to a family that the build accepts. Bootwright
  MUST pin its SHA-256 like any other client, MUST refuse it when its digest
  is revoked, and MUST use no other tool of the host
  (`trust.content-unavailable`).
- **CONTROLLER-20** Bootwright MUST record selected versions, sources and
  SHA-256 digests separately from resource requests. Verify pins again
  on continuation. Revocation overrides a pin.
- **CONTROLLER-21** Bootwright MUST verify catalog bytes and extracted
  executables before use. Pin the format, members and executable
  digests alongside the source digest. Verify both clients as a pair.
- **CONTROLLER-22** Bootwright MUST NOT search `PATH` for a client.
- **CONTROLLER-23** Missing, changed, revoked or incompatible tools MUST
  block dependent work (`trust.content-unavailable`). Replan to change
  a selection. Unused overrides require no download. For a renderer,
  report the rejected source and failing check. Name the expected
  catalog entry or protected executable, distinguish an exact pin from
  an optional fallback and give a remedy without echoing probe output.
  Use the same explanation during controller inspection and planning.

Use `catalog artifact add` with the SHA-256 of the original download.
The [catalog](../trust/trust.md) handles packaging independently of
version selection. Use a full version in each name for patch upgrades.
Single tools accept raw Linux amd64 executables or archives. The paired
clients require one archive. Executables in tar must have an execute bit.

| Artifact name prefix | Required executable names |
| --- | --- |
| `helm-` | `helm` (for example `linux-amd64/helm`) |
| `kustomize-` | `kustomize` |
| `openshift-clients-` | `oc` and `kubectl` |
| `openshift-install-` | `openshift-install` |
| `openshift-install-fips-` | `openshift-install-fips` |
| `oc-mirror-` | `oc-mirror` |
| `virtctl-` | `virtctl` |

The [renderer policy](../../internal/workspace/tools.go) lists accepted
families and defaults. The [client policy](../../internal/providers/tools.go)
defines the default host pair. Compatibility still requires
successful rendering and [engine parity](../gitops/engine.md).

- **CONTROLLER-34** Bootwright MUST read the optional file
  `/etc/bootwright/tools.json` only if it passes the file checks of
  [Protected evidence files](../lifecycle/safety.md#protected-evidence-files)
  and every field of the table below holds. Each key file that `signers`
  names MUST pass the same file checks, be at most 64 KiB and hold one
  ASCII-armored OpenPGP public key block. An absent file means no approval,
  no signer and no revocation. An unsafe or invalid `tools.json` blocks the
  dependent work (`trust.content-unavailable`). A key file that is
  missing, unsafe or not one armored public key block makes only its
  signer unusable: that signer approves nothing, so a download in its
  scope is blocked (`trust.content-unavailable`), while every other
  approval, signer and revocation still holds. `controller check` and
  `controller trust show` name the unusable signer, and
  `controller trust signer remove` or `controller trust signer add` of the
  same name repairs it (CONTROLLER-48). The file
  has no `context`, `checked` or `expires`: it applies to every context on
  the controller and holds until the controller administrator removes an
  entry. A digest in `revoked` overrides every approval and pin
  (CONTROLLER-20).

The families that a download approval or a signer can name are
`openshift-clients`, `openshift-install`, `oc-mirror`, `helm` and
`kustomize`. The build fixes the vendor location of each family. A family
whose vendor signs nothing gets only digest approvals.

| Field | Required value |
| --- | --- |
| `signers` | A map from a signer name to a declared signing key, or absent. A name is 1 to 63 lower-case letters, digits and `-`, starting with a letter. |
| `signers.<name>.keyFile` | `/etc/bootwright/trust/signers/<name>.asc`. |
| `signers.<name>.fingerprint` | The full fingerprint of the key's primary key in upper-case hex without spaces: 40 digits for an OpenPGP v4 key, 64 for a v6 key. It equals the fingerprint of the key file. No two signers have the same fingerprint. |
| `signers.<name>.tools` | A non-empty set of families from the list above that the signer may approve. |
| `signers.<name>.origins` | A non-empty set of lower-case host names without port. It holds the host of the fixed vendor location of every family in `tools`, and may add hosts that those locations redirect to, such as a vendor's download CDN. Every fetch starts at the fixed location, so the signer covers a family on its fixed host only, and a file only when every fetch of it and of its layout files ended, after redirects, on one of these hosts (CONTROLLER-47). No two signers cover the same family on the same host, so at most one signer can approve a file. |
| `signers.<name>.signedList` | The layout of a vendor that publishes one signed OpenPGP message per release directory whose content is the checksum list, as Red Hat does with `sha256sum.txt.gpg`. Exactly one of `signedList`, `checksumList` and `perFile` is set. |
| `signers.<name>.signedList.file` | The file name of the signed message in the directory of the download, for example `sha256sum.txt.gpg`. |
| `signers.<name>.checksumList` | The layout of a vendor that signs one checksum list per release directory with a detached signature. |
| `signers.<name>.checksumList.file` | The file name of the checksum list in the directory of the download, for example `sha256sum.txt`. |
| `signers.<name>.checksumList.signature` | The file name of the list's detached OpenPGP signature in the same directory, for example `sha256sum.txt.asc`. |
| `signers.<name>.perFile` | The layout of a vendor that signs each file. |
| `signers.<name>.perFile.suffix` | The suffix that, appended to the download's URL, gives the file's detached OpenPGP signature, for example `.asc`. It starts with `.`. |
| `runningClients` | A map from a verified release version to an approved client pair, or absent. |
| `runningClients.<release>.version` | The patch version of the pair. It is of the same minor as the release. |
| `runningClients.<release>.sha256` | The SHA-256 of the vendor artifact, 64 lower-case hex digits. It equals the digest of the catalog artifact of that version. |
| `virtualization` | A map from a MachineProvider name to an approved `virtctl` pair, or absent. |
| `virtualization.<provider>.version` | The full version of the `virtctl` artifact. |
| `virtualization.<provider>.sha256` | The SHA-256 of the `virtctl` artifact, 64 lower-case hex digits. |
| `virtualization.<provider>.serverVersion` | The version that the virtualization host reports. |
| `downloads` | Optional map from an exact vendor artifact name, a family and a full version, to the approved SHA-256 of the original download, 64 lower-case hex digits. |
| `releaseImages` | Optional map from exact OpenShift version to approved amd64 release image SHA-256 for FIPS extraction. Use 64 lowercase hex digits without a prefix. An entry decides before a signer; a version without one may be approved by a signer that covers `openshift-install` (CONTROLLER-40). |
| `revoked` | An array of SHA-256 digests, 64 lower-case hex digits each, of executables or artifacts that are never used, or absent. |

A file name or suffix of a layout is one path segment of at most 64
letters, digits, `.`, `-` and `_`, and is neither `.` nor `..`. An unknown
or repeated member in any object, or a repeated digest in `revoked`, makes
the file invalid. The `controller trust` commands write the file as
two-space indented JSON with sorted members and one final line feed.

The controller administrator writes the file. The administrator approves a
client pair only after checking every serving API version, including during a
rolling update, and removes the approval when that evidence changes.
Bootwright does not check that evidence. The file is a root attestation of
checks done outside Bootwright, as the shared section states.

### Signed downloads and the trust commands

A signer is a vendor's OpenPGP key that the controller administrator
declared in `tools.json`. It approves a download of a family in its scope
when the vendor's signature over that file verifies with that key. Some
vendors sign a checksum list that names each file of a release. Others sign
each archive. The signer declares which layout its vendor uses, so no
vendor layout is in the build. The build fixes only the location of each
family's download. [Trust](../trust/trust.md)
states what a signer means and what the catalog records (TRUST-47,
TRUST-48).

- **CONTROLLER-47** When a signer approves a download (CONTROLLER-39),
  Bootwright MUST fetch the files of the signer's layout over verified TLS
  (TRUST-7, TRUST-21) from the covered origin, over the route of the
  download. Each fetch starts at the URL below and MAY follow redirects,
  but the host it finally reads from MUST be in the signer's `origins`:
  Bootwright checks that host before it reads the body, and a fetch that
  ends elsewhere blocks the download (`trust.signature-failed`). With
  `signedList` it fetches the signed message under its
  declared file name in the directory of the download's URL, before it
  downloads the file. With `checksumList` it fetches the list and its
  detached OpenPGP signature there instead. With `perFile` it fetches the
  URL of the download with the declared suffix appended. Each fetched file,
  and the content that `gpgv` takes out of a signed message, is at most
  1 MiB.
  Bootwright MUST then:
  1. Read the signer's key file with `gpg --show-keys` in an empty private
     home directory. Refuse unless it holds one public primary key whose
     fingerprint equals the declared one, and the key is neither expired
     nor revoked.
  2. Build, in a private temporary directory, a keyring that holds exactly
     that key. Never use the keyring of root or of the operator.
  3. Run `/usr/bin/gpgv` with that keyring and machine-readable status
     output. Accept only exit status 0 with one `VALIDSIG` whose primary
     key fingerprint equals the declared one and whose hash algorithm is
     none of MD5, SHA-1 and RIPEMD-160, and no `BADSIG`, `ERRSIG`,
     `EXPSIG`, `EXPKEYSIG`, `REVKEYSIG` or `NO_PUBKEY` status. With
     `signedList`, `gpgv --output` writes the signed content, and only that
     content is the checksum list: an unsigned list beside it is never
     read.
  4. With `signedList` or `checksumList`, require every non-empty line of
     the list to be 64 lower-case hex digits, a space, a space or `*`, and
     a file name. Exactly one line MUST name the exact file name of the
     download, and the SHA-256 of the downloaded bytes MUST equal the
     digest on that line. With `perFile`, `gpgv` verifies the signature
     over the downloaded bytes themselves: over a copy whose SHA-256
     equals that of the bytes the catalog admits.
  5. Bind the signature to the requested version. A file name carries a
     version when the version appears in it with no digit or `.` before it
     and no digit, or `.` followed by a digit, after it, as
     `openshift-client-linux-4.22.23.tar.gz` carries `4.22.23`. With
     `signedList` or `checksumList`, at least one file name in the list
     MUST carry the requested version, so the genuine list of another
     release, served in the directory of this one, never approves a file
     whose name has no version, such as `oc-mirror.tar.gz`. With `perFile`,
     the download's own file name MUST carry the requested version.

  Any other result MUST block the dependent work with
  `trust.signature-failed`. The message names the artifact, the signer and
  the check that failed, and never prints the output of `gpg` or `gpgv`,
  the list or the signature. Bootwright admits nothing it downloaded for
  that artifact.
- **CONTROLLER-53** When a signer approves the release image of a FIPS
  extraction (CONTROLLER-40 step 3), Bootwright MUST, at acquisition, fetch
  and verify the signer's checksum list under CONTROLLER-47 in the
  directory of the fixed vendor location of `openshift-install` of that
  version, over the route of the extraction and with the same redirect,
  TLS and size checks. Then:
  1. The list MUST pass the grammar of CONTROLLER-47 step 4, name
     `release.txt` on exactly one line, and name a file that carries the
     version (CONTROLLER-47 step 5).
  2. Bootwright fetches `release.txt` from that directory the same way.
     Its SHA-256 MUST equal the digest on that line.
  3. `release.txt` MUST hold exactly one line that starts with
     `Pull From:` followed by white space and
     `quay.io/openshift-release-dev/ocp-release@sha256:` with 64
     lower-case hex digits, the build's release repository. A tag, another
     algorithm, another repository, or a missing or repeated line fails.
     Exactly one line starts with `Name:` and names the version. At most
     one line starts with `Digest:`, and it MUST name `sha256:` and the
     same digest.

  Any other result MUST block the extraction with `trust.signature-failed`,
  naming the artifact, the signer and the check, never the content of
  either file. A revoked digest of `release.txt` or of the release image
  refuses it (`trust.content-unavailable`). Each acquisition decides with
  the `tools.json` it read when it started; a later change applies to the
  next run.
  A `releaseImages` entry for the version added since the review refuses
  it until the operator reviews again. Bootwright then extracts with that
  digest under CONTROLLER-40 and admits the installer with the provenance
  of TRUST-48.

See DEC-139. The signed list of a release names its `release.txt`, which
names the release image by digest, so the key that approves the release's
client archives also approves its release image.
- **CONTROLLER-48** Every `controller trust` command except
  `controller trust show` changes only `tools.json` and files under
  `/etc/bootwright/trust/signers`. It MUST run as root through the same `sudo`
  re-execution as `controller install` (CONTROLLER-11, CONTROLLER-41,
  CLI-38), and its write is refused while `controller install` or
  `controller uninstall` works (CONTROLLER-9). It checks the controller
  when it starts, then holds the controller's lock only from the
  operator's confirmation to the end of the write, so a question left open
  never blocks `controller install` or `controller uninstall`; the
  operation log records only confirmed writes. It reads the current file under the
  checks of CONTROLLER-34. An unsafe or invalid file refuses the command,
  naming the failed check without echoing the file
  (`trust.content-unavailable`). It shows the change as a diff of
  `tools.json`, and each key file it adds or removes by path, fingerprint
  and SHA-256. That SHA-256 is of the bytes it writes or removes, so for a
  key that `signer add` read it is the digest of the bare block of
  CONTROLLER-49, never of the file the operator gave. `--dry-run` prints that diff and changes nothing. After
  confirmation, if `tools.json` no longer has the SHA-256 that the diff
  was made from, it MUST refuse before any write (`safety.object-busy`).
  It writes each file to a new file in the same directory, with the owner
  and mode of the file it replaces, or `root:root` and `0644` for a new
  file, syncs it and renames it into place. It creates
  `/etc/bootwright/trust/signers` as `root:root` `0755` when absent. A key file is
  written before `tools.json` names it, and removed only after
  `tools.json` no longer names it. Bootwright MUST check the new content
  with the reader of CONTROLLER-34 before the rename and never write a file
  that the reader would refuse, nor name a key that it adds or replaces
  unless that key file is usable. Another signer's unusable key never
  blocks a command, and a signer whose own key file is unusable can still
  be removed or added again: a replacing key first removes the unusable
  file. Once the rename of `tools.json` has happened, the change is
  published even if syncing its directory then fails: Bootwright never
  restores a key file that the new `tools.json` names, and reports the
  failed sync.
- **CONTROLLER-49** `controller trust signer add` MUST be attended only. It
  reads one key from `--from-file` or, over verified TLS, from an `https`
  URL given with `--from-url` (TRUST-21, TRUST-22, CLI-38), at most 64 KiB.
  With `--dry-run`, `--from-url` is a usage error: preview with
  `--from-file`. The file MAY hold text before and after one
  ASCII-armored public key block, as a vendor's key page does with a
  summary of the key. Bootwright takes out that block and MUST refuse a file
  with a second armor block of any kind, a private key or signature block
  included, an armor line inside the text or the block, or a block whose
  checksum or encoding is bad (`trust.signer-key-refused`). It stores only
  the key, re-encoded as a bare block without armor headers, so the key
  file passes the reader of CONTROLLER-34. The text around the block is
  never stored, shown or trusted: only the fingerprint check below
  identifies the key. Bootwright MUST inspect the key with `gpg --show-keys` in
  an empty private home directory and MUST refuse:
  - a value of `--fingerprint` that is not the full fingerprint, 40 or 64
    hex digits once spaces are removed, compared without case, or that
    differs from the key's primary fingerprint
    (`trust.signer-fingerprint-mismatch`). A short or long key id is never
    enough. The refusal never prints the key's own fingerprint, so that a
    mismatch cannot be repaired by copying it from the key.
  - a file that holds no key, more than one primary key or any secret key
    material; or a key that is expired, revoked or has no signing-capable
    primary key or subkey (`trust.signer-key-refused`).
  - a key whose algorithm the controller's `gnupg2` cannot verify, for
    example a post-quantum key on an older `gnupg2`
    (`trust.signer-key-unsupported`).
  - a family in `--tools` outside the list of CONTROLLER-34, an origin in
    `--origins` that is not a lower-case host name without port, a layout
    file name or suffix
    outside the grammar of CONTROLLER-34, or a fingerprint that another
    signer already declares (`cli.usage`).

  The layout comes from `--signed-list <file>`, from
  `--checksum-list <file>` with `--checksum-signature <file>`, or from
  `--signature-suffix <suffix>`; exactly one form is required. The origins
  are the hosts of the listed families' fixed vendor locations and the
  extra hosts that `--origins` names, where those locations redirect to,
  such as a vendor's download CDN. An extra host is a new approval: the
  diff and `--dry-run` label it so. The plan shows the
  fingerprint, the user ids, the creation and expiry times, the scope and
  the layout as a `trust` effect. The operator compares the fingerprint
  with the one the vendor publishes, and types the acceptance id at the
  question. A signer of the same name is replaced; the plan also shows the
  current key's fingerprint, state (usable, expired, revoked or unusable)
  and dates. When the new file is a copy of the same key that lacks a
  revocation the current file records, the plan warns, as
  `controller trust revoke --remove` does, that the key becomes usable
  again. A change of its key,
  layout or origins, or an added family, is a new approval: the diff and
  `--dry-run` label it so and show the old and the new values. A change
  that only removes families is not.
- **CONTROLLER-50** The other `controller trust` commands MUST do only this:
  - `controller trust show` reads only. It prints each signer with its
    fingerprint, scope and key expiry, and the downloads, client pairs,
    release images and revocations, never key material. It names the
    signer, if any, that approves the release image of a version that
    `releaseImages` does not name (CONTROLLER-40 step 3), or, when that
    signer's key file is unusable, the signer and the reason instead.
  - `controller trust signer remove` removes the signer and its key file.
    Catalog artifacts it approved stay usable until their digest is
    revoked. Later downloads of its families need another approval.
  - `controller trust approve` sets `downloads.<artifact>` to the digest of
    `--sha256`, or, attended only, of the file that `--from-url` downloads
    whole over verified TLS (TRUST-20, TRUST-21, TRUST-22). It prints the
    SHA-256 and size as a `trust` effect and keeps no bytes. When the host
    of `--from-url` is not the host of the artifact's fixed vendor
    location, the plan warns that the file came from elsewhere. The
    operator compares the digest with the one the vendor publishes. It
    refuses an artifact name outside the families of CONTROLLER-34 or a
    digest that `revoked` holds (`cli.usage`). With `--dry-run`, `--from-url` is a
    usage error: preview with `--sha256`.
  - `controller trust approve --remove` deletes `downloads.<artifact>`. A
    catalog artifact that the approval admitted stays usable until its
    digest is revoked; later downloads of that artifact need another
    approval. An artifact that `downloads` does not hold refuses the
    command (`cli.usage`).
  - `controller trust revoke` adds a digest to `revoked`.
  - `controller trust revoke --remove` deletes a digest from `revoked`
    under CONTROLLER-51.
  - `controller trust client set` and `controller trust client remove`
    edit `runningClients.<release>` with `--release`, or
    `virtualization.<provider>` with `--provider`, which also requires
    `--server-version`.
  - `controller trust release-image set` and
    `controller trust release-image remove` edit
    `releaseImages.<version>`.
- **CONTROLLER-51** `controller trust revoke --remove` MUST be attended
  only: it takes no `--yes` or `--accept`, and unattended it is refused
  with `cli.not-confirmed` (CLI-31, CLI-32). A digest that `revoked` does
  not hold refuses the command (`cli.usage`). The plan shows the digest
  as a `trust` effect with a warning that the bytes become usable again
  through every approval, signature, pin and catalog artifact that names
  them, and that a revocation is undone only after the reason for it is
  resolved. The operator types the acceptance id at the question.

### FIPS

- **CONTROLLER-24** Where the plan installs an OpenShift cluster that
  declares FIPS, Bootwright MUST use the vendor's FIPS installer of the
  version that the step installs.
- **CONTROLLER-25** If the plan installs an OpenShift cluster that declares
  FIPS and the controller kernel is not in FIPS mode, Bootwright MUST refuse
  the command.

Bootwright does not turn FIPS mode on and does not state that the controller
is FIPS compliant.

### The controller as a Machine

- **CONTROLLER-26** Where a service or a libvirt provider is placed on the
  controller Machine, Bootwright MUST do its steps on the controller host
  directly, without SSH.

On the controller Machine, the steps of [services](services.md),
[providers](providers.md) and this file act directly. On any other `provided`
Machine, [machines](machines.md) limits what Bootwright changes.
[safety](../lifecycle/safety.md) states that the controller host is never a
target of a step that installs, erases, powers off or removes.

### Uninstall

- **CONTROLLER-27** If a context exists, or Bootwright cannot tell whether one
  exists, Bootwright MUST refuse `controller uninstall` (`destroy.in-use`,
  [destroy](../lifecycle/destroy.md)), except under CONTROLLER-46.
- **CONTROLLER-28** If the catalog holds an artifact, or a package that
  `controller install` did not add, Bootwright MUST refuse `controller uninstall`
  (`destroy.in-use`). This includes downloads from `controller prepare`.
  Name each blocking context, artifact and add-on version and give the
  command to review its removal. Also refuse if sync registrations or
  hardware claims remain or a required check fails. Identify the affected
  store without echoing unverified names or file contents.
- **CONTROLLER-29** When `controller uninstall` runs, Bootwright MUST remove the sync
  timer template units, the Ansible runtime, the tool cache, every
  `SessionAccessPolicy`, the staging, the hosted root, the store and the
  log directory, each whole, and the image prefix when it is empty. Each
  of these that exists MUST pass its ownership proof, or Bootwright MUST
  refuse before any effect and name it (`controller.uninstall-blocked`).
  An entry under the image prefix is a guest disk that no removal took
  back and may hold data: Bootwright MUST refuse and name each entry.
- **CONTROLLER-30** When `controller uninstall` runs, Bootwright MUST NOT remove the
  Bootwright executable, `/etc/bootwright`, a backup, or a host package
  that the package record does not name. A package that a step added
  stays: its record goes with the context that owns it.
- **CONTROLLER-31** When nothing of Bootwright is on the host, Bootwright MUST
  report "Nothing to do." for `controller uninstall`.
- **CONTROLLER-43** Before the plan and again after confirmation, under the
  controller lock and as root, Bootwright MUST prove that no object that
  Bootwright's names or owner marks identify remains on the controller.
  It lists libvirt domains, networks and pools on `qemu:///system` named
  `bootwright-*`, or whose inactive XML carries the namespace
  `https://bootwright.io/substrate/v1`, or a pool whose target is the
  image prefix or beneath it. It lists systemd units and unit files named
  `bootwright-*` other than the two sync templates, podman containers
  named `bootwright-*`, and the files `/etc/containers/systemd/bootwright-*.container`,
  `/etc/firewalld/services/bootwright-*.xml`,
  `/etc/NetworkManager/system-connections/bootwright-*.nmconnection` and
  `/etc/bootwright/routing`. Any of them refuses naming each, with the
  remedy to destroy the context that owns it, or to remove it by hand
  (`controller.uninstall-blocked`). The proof fails closed: a missing
  `virsh` counts as no libvirt only when no socket exists under
  `/run/libvirt`, a missing `podman` as no container and a missing
  directory as no file; a missing `systemctl`, a non-zero exit other than
  a unit-file listing's empty exit 1, or output that is not a bounded
  list of names refuses with what it could not read.
- **CONTROLLER-44** When `controller uninstall` runs, Bootwright MUST remove
  each package of the package record whose entry the current `rpm` listing
  still shows unchanged, install time included, and that no other
  installed package requires. A package updated, installed again or
  removed since stays. `rpm --erase --test` decides what is required: a
  requirement that it reports is mapped with `rpm --query --whatprovides`
  to the package of the set that provides it, which stays, and the test
  runs again until it passes. Output that it cannot read refuses
  (`controller.uninstall-blocked`). The removal is one
  `dnf remove` of the remaining set with `clean_requirements_on_remove`
  off. A record whose transaction did not finish refuses, with the remedy
  to run `controller install` first, which repeats that transaction and
  completes the record.
- **CONTROLLER-45** After the removal, Bootwright MUST read back that every
  removed package, unit and directory is absent and that no other package
  went. Anything else fails `controller.uninstall-incomplete` and names
  what remains or what went. A failure before the store goes keeps the
  package record, so the same command continues.
- **CONTROLLER-46** `controller uninstall --discard-unreadable` MUST be
  attended only. It MUST discard each entry of the context store that this
  build cannot read: an entry without a valid name or identity, or a context
  whose records are unreadable, disagree with the operation history or have
  another format ([STATE-83](../lifecycle/state.md)). It MUST also discard
  the hardware claims, or a claim ledger it cannot read. Its one `data-loss`
  effect, bound to the acceptance id, MUST list each discarded context and
  claim and count the unnamed entries. It MUST refuse with
  `safety.object-busy` while any process holds a lock of a discarded
  context, and keep every such lock until the store is gone. Every other
  refusal of CONTROLLER-27, CONTROLLER-28 and CONTROLLER-43 still holds: a
  context this build can read still needs `context delete`, and what a
  discarded context left on the controller still blocks.

A backup written by `recovery backup` lies where the operator put it, and
`controller uninstall` does not touch it. What a context realized on
another host is out of reach; only destroying that context removes it.
`/run` holds only runtime files, which the next boot clears.

## Scenarios

### CONTROLLER-S1 First install

Proves: CONTROLLER-2, CONTROLLER-4, CONTROLLER-5, CONTROLLER-6.

- Given a Fedora controller without `git`
- When the operator runs `bootwright controller install`
- Then Bootwright shows the missing packages and asks once
- And it adds `git`, prepares the runtime, adds the default add-ons to the
  catalog and adds the sync timer template units
- And `bootwright context init --name cloud-platform` works afterwards

### CONTROLLER-S2 Install on a ready controller

Proves: CONTROLLER-7.

- Given a controller that this build has prepared
- When the operator runs `bootwright controller install` again
- Then Bootwright says "Nothing to do." and changes nothing

### CONTROLLER-S3 A package that the repositories lack

Proves: CONTROLLER-3.

- Given a host whose repositories do not offer `git`
- When the operator runs `bootwright controller install`
- Then Bootwright refuses with `controller.package-unavailable`
- And the message names `git` and the answer of `dnf`

### CONTROLLER-S4 A new build before install

Proves: CONTROLLER-10.

- Given a controller that an older build prepared
- When the operator runs `bootwright apply` with the new build
- Then Bootwright refuses with `controller.not-installed`
- And after `bootwright controller install` the same `apply` continues from the records

### CONTROLLER-S5 A FIPS cluster on a controller outside FIPS mode

Proves: CONTROLLER-24, CONTROLLER-25.

- Given `ocp-east` declares FIPS and the controller kernel is not in FIPS mode
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `controller.fips-required` before any change

### CONTROLLER-S6 Clients without internet access

Proves: CONTROLLER-15, CONTROLLER-19, CONTROLLER-23.

- Given the catalog holds the artifacts `openshift-install-4.22.22` and
  `openshift-clients-4.22.22`, and the controller has no route to the vendor
- When the operator runs `bootwright apply` for `ocp-east`
- Then Bootwright uses the catalog files for the install
- And without them Bootwright blocks `ocp-east` with
  `trust.content-unavailable`

### CONTROLLER-S7 Uninstall while a context exists

Proves: CONTROLLER-27.

- Given the context `cloud-platform` exists
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use` and names the context
- And the next step is `bootwright context delete --name cloud-platform --dry-run`

### CONTROLLER-S8 Uninstall with an artifact in the catalog

Proves: CONTROLLER-28, CONTROLLER-30.

- Given no context exists and the catalog holds the artifact `openshift-clients-4.22.22`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use` and names the artifact
- And after `bootwright catalog artifact delete --name openshift-clients-4.22.22` the same
  command removes Bootwright's files and keeps every host package that
  Bootwright did not add

### CONTROLLER-S17 Uninstall with a guest left behind

Proves: CONTROLLER-29, CONTROLLER-43.

- Given no context exists, but the libvirt domain `bootwright-lab-node-1`,
  the unit `bootwright-lab-dns.service` and a disk under the image prefix
  remain after a `forget`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `controller.uninstall-blocked`, names each of
  them and changes nothing
- And after the operator removes them the same command removes the store,
  the log directory, the hosted root, the staging and the image prefix,
  and reads back that each is gone

### CONTROLLER-S18 Uninstall removes only the packages it added

Proves: CONTROLLER-30, CONTROLLER-44, CONTROLLER-45.

- Given `controller install` added `git` and its dependency `perl-Git`,
  the host had `openssh-clients` before, and the operator later installed
  a package that requires `perl-Git`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright removes `git` with `dnf`, keeps `perl-Git` and
  `openssh-clients`, and reads back that only `git` went
- And when `rpm` still lists `git` afterwards, Bootwright fails with
  `controller.uninstall-incomplete` and keeps the store

### CONTROLLER-S19 Uninstall over a store another build wrote

Proves: CONTROLLER-27, CONTROLLER-46.

- Given the context `lab` whose records another build wrote and no other context
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use`, says it cannot read `lab`
  and names `bootwright controller uninstall --discard-unreadable --dry-run`
- When the operator runs it with `--discard-unreadable` while an operation
  of `lab` holds its lock
- Then Bootwright refuses with `safety.object-busy`
- After that operation ends and the operator types the acceptance id, the
  store, `lab` and the log directory are gone

### CONTROLLER-S9 A retry after a controller update

Proves: CONTROLLER-16, CONTROLLER-17, CONTROLLER-19, CONTROLLER-20, CONTROLLER-22, CONTROLLER-23.

- Given an operation pinned a running cluster's approved client patch,
  the host's `virtctl` and a Helm catalog artifact
- When a newer default becomes available
- Then continuation uses the recorded versions and digests
- And a revoked pin or a changed virtualization host version blocks its use
- And a new plan may select a different approved version
- Given `helm-4.3` reports 4.3.3 and an operation has pinned that artifact
- When the operator adds `helm-4.3.10` and the environment selects `"4.3"`
- Then a fresh plan selects 4.3.10 and a retry still requires the original 4.3.3 bytes

### CONTROLLER-S10 An invalid tool policy

Proves: CONTROLLER-34.

- Given `/etc/bootwright/tools.json` is writable by its group, or holds a
  `sha256` that is not 64 hex digits
- When the operator runs `bootwright apply` for a cluster whose client
  needs an approved pair
- Then Bootwright blocks the dependent work with `trust.content-unavailable`
- And it starts no download and uses no pair from the file

### CONTROLLER-S11 A check on a half-prepared controller

Proves: CONTROLLER-10, CONTROLLER-32, CONTROLLER-33.

- Given a controller whose runtime tree no longer matches its receipt
- When the operator runs `bootwright controller check`
- Then Bootwright reports `controller.not-ready` and names the runtime tree
- And it changes nothing, and `bootwright controller status` still reports the recorded build

### CONTROLLER-S13 Local readiness with a current context

Proves: CONTROLLER-33, CONTROLLER-36, CONTROLLER-37.

- Given a current context and a controller prepared for a different executable
- When the operator checks with and without naming that context
- Then both reports identify the build mismatch and every missing tool
- And the checks leave the context, catalog and cache unchanged
- And an unknown explicit name fails without falling back to the current one

### CONTROLLER-S12 Container build

Proves: CONTROLLER-35.

Build with an explicit engine and output directory on a host without Go.
Run the exported CLI with `--help`. Outside the checkout, verify that
`version` reports the host commit. Repeat with an engine that fails or
exports no executable. Check that the previous binary still runs and the
temporary settings and export directory have been removed.

### CONTROLLER-S14 Prepare an unpopulated controller

Proves: CONTROLLER-2, CONTROLLER-38, CONTROLLER-39, CONTROLLER-40.

- Given a fresh context with a FIPS cluster and a missing host package
- When the operator checks and previews preparation
- Then show the package, paired clients and extraction without fetching
- With a trusted `/usr/sbin/unsquashfs` alone, skip installing `squashfs-tools`
- With an unsafe first candidate, block even if the second is trusted
- And after confirmation verify and import clients before extraction
- And after an interrupted extraction reuse the verified archive on retry
- And a changed or revoked digest prevents execution without replacement
- With a proxy CA, verify both proxy-signed and system-trusted connections
- When TLS or authentication fails, distinguish the reason without exposing
  the response or admitting a partial installer

### CONTROLLER-S15 A variable that sudo keeps

Proves: CONTROLLER-41.

- Given a sudo policy whose `env_keep` passes `ANSIBLE_CONFIG` and `GODEBUG`
- When the operator runs `sudo bootwright apply` with
  `ANSIBLE_CONFIG=/tmp/a.cfg`
- Then the root process removes `ANSIBLE_CONFIG` before it reads any setting
  and continues
- When the operator runs it with `GODEBUG=x509sha1=1`
- Then Bootwright refuses with `controller.environment-refused`, names
  `GODEBUG` and changes nothing
- And an unprivileged run passes neither variable to `sudo`

### CONTROLLER-S16 A writable standard library

Proves: CONTROLLER-42.

- Given a prepared controller whose `/usr/lib64/python3.12` became
  group-writable, or holds a `sitecustomize.py`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `controller.interpreter-unsafe` and names the
  path before any Python process starts
- And `bootwright controller check` reports the Python interpreter as failed

### CONTROLLER-S20 Adding a vendor signing key

Proves: CONTROLLER-48, CONTROLLER-49.

- Given a prepared controller whose `tools.json` declares no signer, and
  the file `release-key.asc` with one RSA public key whose fingerprint is
  `A1B2 C3D4 E5F6 0718 293A 4B5C 6D7E 8F90 0112 2334`
- When the operator runs `bootwright controller trust signer add --name
  redhat --from-file release-key.asc --fingerprint "A1B2 C3D4 E5F6 0718
  293A 4B5C 6D7E 8F90 0112 2334" --tools
  openshift-clients,openshift-install,oc-mirror --signed-list
  sha256sum.txt.gpg --dry-run`
- Then Bootwright prints the diff of `tools.json` that adds `signers.redhat`
  with the fingerprint `A1B2C3D4E5F60718293A4B5C6D7E8F9001122334`, the
  origin of those families and the layout, and the key file
  `/etc/bootwright/trust/signers/redhat.asc` by path, fingerprint and SHA-256
- And it changes nothing
- When the operator runs it again at a terminal without `--dry-run` and types
  the acceptance id
- Then `/etc/bootwright/trust/signers/redhat.asc` is written before `tools.json`,
  both are root-owned and not writable by group or others, and
  `bootwright controller trust show` lists the signer, its scope and layout
- And the same command in a script is refused with `cli.not-confirmed`
- When the operator later runs the same command with
  `--checksum-list sha256sum.txt --checksum-signature sha256sum.txt.sig`
  and `--dry-run`
- Then the diff labels the change of `signers.redhat` a new approval and
  shows the old and the new layout

### CONTROLLER-S27 A vendor key file with text around its block

Proves: CONTROLLER-48, CONTROLLER-49.

- Given the vendor's key file `fd431d51.txt` that starts with lines of the
  form `pub 4096R/FD431D51`, `Key fingerprint = ...` and `uid ...` before
  one ASCII-armored public key block with a `Version:` header
- When the operator runs `bootwright controller trust signer add` with that
  file and the fingerprint from the vendor's page
- Then the plan shows the key from the block, and the SHA-256 of the key
  file is that of the bare re-encoded block that Bootwright writes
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
- And in every case `tools.json` and `/etc/bootwright/trust/signers` do not change

### CONTROLLER-S22 Two edits of the tool policy at once

Proves: CONTROLLER-48, CONTROLLER-50.

- Given the operator runs `bootwright controller trust revoke --sha256
  <hex>` and leaves the question open
- And meanwhile another root session runs
  `bootwright controller trust approve --artifact helm-4.3.10 --sha256
  <hex> --yes`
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

Proves: CONTROLLER-34, CONTROLLER-48.

- Given `tools.json` declares the signers `redhat` and `helm`, approves
  `kustomize-5.8.3` by digest, and the key file of `helm` is missing or
  writable by its group
- When the operator runs `bootwright controller prepare`
- Then the download of `kustomize-5.8.3` and the downloads that `redhat`
  approves proceed, and a download in the scope of `helm` is blocked
  with `trust.content-unavailable` naming the key file
- And `bootwright controller trust show` reports the key of `helm` as
  unusable with the reason
- When the operator runs `bootwright controller trust signer add --name
  helm` with the vendor's current key, or `controller trust signer remove
  --name helm`
- Then the command succeeds, and an added key is written as `root:root`
  `0644`
- When the rename of `tools.json` succeeds and the sync of its directory
  fails
- Then Bootwright keeps the new key file that `tools.json` names and
  reports the failed sync

### CONTROLLER-S26 A command outlasts the sudo timestamp

Proves: CONTROLLER-11, CONTROLLER-41, CONTROLLER-52.

- Given a local sudo policy with a one-minute timeout
- When an operator runs an apply that takes several minutes
- Then the parent runs `sudo -n -u '#0' -v` every 30 seconds without
  reading the terminal or writing to the progress display
- If a refresh fails, the apply continues and its result determines the
  exit status. A structured invocation still writes only one document.
- On interruption the parent stops refreshing and waits for sudo to exit.

### CONTROLLER-S28 A FIPS installer from the signed release.txt

Proves: CONTROLLER-37, CONTROLLER-40, CONTROLLER-53, TRUST-48, TRUST-49.

- Given `tools.json` declares the signer `redhat` for `openshift-clients`
  and `openshift-install` with a `signedList` layout of
  `sha256sum.txt.gpg`, and no `releaseImages` entry for 4.22.22
- And `ocp-east` declares FIPS and release 4.22.22, which the catalog lacks
- When the operator runs `bootwright controller check`
- Then `openshift-install-fips/4.22.22` is `[NEED]`, and its remedy names
  the release image digest from the `release.txt` that signer `redhat`
  signs
- When the operator runs `bootwright controller prepare`
- Then Bootwright verifies the signed list of 4.22.22, which names
  `openshift-client-linux-4.22.22.tar.gz` and `release.txt`, fetches
  `release.txt`, finds its SHA-256 on its line, and reads the one
  `Pull From:` digest
- And it extracts the installer from
  `quay.io/openshift-release-dev/ocp-release@sha256:<that digest>` with
  the verified `oc`, and records the signer, the signed message, the
  list, `release.txt` and the release image digest as its provenance
- And `bootwright catalog verify` checks that record again
- Given instead `releaseImages` names another digest for 4.22.22
- Then that digest is extracted and no `release.txt` is fetched

### CONTROLLER-S29 A release.txt that does not bind its release image

Proves: CONTROLLER-20, CONTROLLER-40, CONTROLLER-53, TRUST-49.

- Given the signer `redhat` covers `openshift-install` with a
  `signedList` layout
- When the served `release.txt` differs from its line in the signed list,
  the list does not name `release.txt` or names no file of 4.22.22,
  `release.txt` has two `Pull From:` lines, a tag in place of a digest,
  another repository or a `Digest:` line that disagrees, or a fetch is
  redirected outside the signer's origins
- Then `bootwright controller prepare` blocks the extraction with
  `trust.signature-failed` naming `openshift-install-fips-4.22.22`, the
  signer and the check, pulls no image and admits nothing
- And when `revoked` holds the digest that `release.txt` names, it blocks
  with `trust.content-unavailable` instead
- Given the catalog already holds `openshift-install-fips-4.22.22`
  extracted from that image, and the operator then revokes the image digest
- Then every use of the installer blocks with `trust.content-unavailable`,
  and `catalog verify` reports the entry
- Given instead the recorded provenance of `openshift-install-fips-4.21.0`
  under an entry named `openshift-install-fips-4.22.22`, or a recorded
  source at another digest
- Then `catalog verify` reports `trust.provenance-changed`
- Given no signer covers `openshift-install` and no `releaseImages` entry
  names 4.22.22
- Then the block names `controller trust release-image set`,
  `controller trust signer add` for a signer that covers
  `openshift-install`, and `catalog artifact add`

### CONTROLLER-S30 Output under a path that the operator names

Proves: CONTROLLER-54, CONTROLLER-55.

- Given an operator account that runs Bootwright through `sudo`, and a
  context with a changed Machine
- When the operator runs `bootwright diff --output-dir review`
- Then every file and folder under `review` belongs to the operator's
  account, which can read them
- And when `review` is a link to a folder that only root can write, the
  command is refused with `cli.usage` and writes nothing there

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `controller.unsupported` | refused | CONTROLLER-1 | Use an x86_64 Fedora or RHEL-family host with `dnf` and `rpm`. |
| `controller.package-unavailable` | refused | CONTROLLER-3 | Fix the host's repositories or its registration, then run `bootwright controller install` again. |
| `controller.not-installed` | refused | CONTROLLER-10 | Run `bootwright controller install`. |
| `controller.not-ready` | blocked | CONTROLLER-37 | Follow the failed items' remedies and repeat `bootwright controller check`. |
| `controller.root-required` | refused | CONTROLLER-12 | Run the command as root, or ask the host's administrator for `sudo`. |
| `controller.interpreter-unsafe` | refused | CONTROLLER-42 | Restore the named path to the host's Python package: owned by root, not writable by group or others, without the startup hook. `rpm -V` on the package shows what changed. Then repeat the command. |
| `controller.account-unverified` | refused | CONTROLLER-56 | Run Bootwright from an account that the host's name service resolves, directly or through `sudo` without changing `SUDO_UID`, `SUDO_GID` or `SUDO_USER`. Check the account with `getent passwd <account>`, then repeat the command. |
| `controller.environment-refused` | refused | CONTROLLER-41 | Remove the named variable from what passes it to root: the sudo policy's `env_keep` or `SETENV`, `/etc/environment` or a `pam_env` configuration. Then repeat the command. |
| `controller.fips-required` | refused | CONTROLLER-25 | Put the controller in FIPS mode, or declare the cluster without FIPS. |
| `controller.uninstall-blocked` | refused | CONTROLLER-29, CONTROLLER-43, CONTROLLER-44 | Destroy the context that owns each named object, or remove it by hand; repair a named directory's ownership; run `bootwright controller install` to complete an interrupted package record. Then run `bootwright controller uninstall` again. |
| `controller.uninstall-incomplete` | failed | CONTROLLER-45 | Review the named package, unit or directory and the latest `packages-*.output` under `/var/log/bootwright`, reinstall a package that went by mistake, then run `bootwright controller uninstall` again. |
