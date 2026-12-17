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
`tools.json` (CONTROLLER-34), and no uninstall touches it.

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
  Automatically import only exact versions from fixed vendor locations
  with build or protected policy SHA-256 approval. Never replace damaged,
  revoked or pinned content. Preserve normal catalog admission and check
  payloads before use. For a renderer family choose the highest approved
  patch in the supported range. Missing approvals require manual admission.
  Honor the selected egress profile, proxy exclusions and CA bundle.
  Require a local import when routes conflict. Check required Secret
  references after confirmation and before installing packages.
- **CONTROLLER-40** For automatic FIPS extraction, MUST use the verified
  matching `oc` and an approved release image digest. Use only a permitted
  vendor route and lend the declared pull Secret privately for this call.
  Never fall back to a different installer. Use a local catalog import
  for disconnected or custom sources. The declared proxy CA MUST extend
  the controller's system trust for registry requests and redirects, with
  no change to host trust. On failure, report the artifact and a safe
  reason when known. Never print subprocess output or credential material.

See DEC-123. The build approvals are in [preparation.go](../../internal/providers/preparation.go).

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
  and every field of the table below holds. An absent file means no approval
  and no revocation. An unsafe or invalid file blocks the dependent work
  (`trust.content-unavailable`). The file has no `context`, `checked` or
  `expires`: it applies to every context on the controller and holds until
  the controller administrator removes an entry. A digest in `revoked`
  overrides every approval and pin (CONTROLLER-20).

| Field | Required value |
| --- | --- |
| `runningClients` | A map from a verified release version to an approved client pair, or absent. |
| `runningClients.<release>.version` | The patch version of the pair. It is of the same minor as the release. |
| `runningClients.<release>.sha256` | The SHA-256 of the vendor artifact, 64 lower-case hex digits. It equals the digest of the catalog artifact of that version. |
| `virtualization` | A map from a MachineProvider name to an approved `virtctl` pair, or absent. |
| `virtualization.<provider>.version` | The version of the `virtctl` artifact. |
| `virtualization.<provider>.sha256` | The SHA-256 of the `virtctl` artifact, 64 lower-case hex digits. |
| `virtualization.<provider>.serverVersion` | The version that the virtualization host reports. |
| `downloads` | Optional map from exact vendor artifact name to approved SHA-256. Supports Helm, Kustomize and OpenShift client and regular installer archives. |
| `releaseImages` | Optional map from exact OpenShift version to approved amd64 release image SHA-256 for FIPS extraction. Use 64 lowercase hex digits without a prefix. |
| `revoked` | An array of SHA-256 digests, 64 lower-case hex digits each, of executables or artifacts that are never used, or absent. |

The controller administrator writes the file. The administrator approves a
client pair only after checking every serving API version, including during a
rolling update, and removes the approval when that evidence changes.
Bootwright does not check that evidence. The file is a root attestation of
checks done outside Bootwright, as the shared section states.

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

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `controller.unsupported` | refused | CONTROLLER-1 | Use an x86_64 Fedora or RHEL-family host with `dnf` and `rpm`. |
| `controller.package-unavailable` | refused | CONTROLLER-3 | Fix the host's repositories or its registration, then run `bootwright controller install` again. |
| `controller.not-installed` | refused | CONTROLLER-10 | Run `bootwright controller install`. |
| `controller.not-ready` | blocked | CONTROLLER-37 | Follow the failed items' remedies and repeat `bootwright controller check`. |
| `controller.root-required` | refused | CONTROLLER-12 | Run the command as root, or ask the host's administrator for `sudo`. |
| `controller.interpreter-unsafe` | refused | CONTROLLER-42 | Restore the named path to the host's Python package: owned by root, not writable by group or others, without the startup hook. `rpm -V` on the package shows what changed. Then repeat the command. |
| `controller.environment-refused` | refused | CONTROLLER-41 | Remove the named variable from what passes it to root: the sudo policy's `env_keep` or `SETENV`, `/etc/environment` or a `pam_env` configuration. Then repeat the command. |
| `controller.fips-required` | refused | CONTROLLER-25 | Put the controller in FIPS mode, or declare the cluster without FIPS. |
| `controller.uninstall-blocked` | refused | CONTROLLER-29, CONTROLLER-43, CONTROLLER-44 | Destroy the context that owns each named object, or remove it by hand; repair a named directory's ownership; run `bootwright controller install` to complete an interrupted package record. Then run `bootwright controller uninstall` again. |
| `controller.uninstall-incomplete` | failed | CONTROLLER-45 | Review the named package, unit or directory and the latest `packages-*.output` under `/var/log/bootwright`, reinstall a package that went by mistake, then run `bootwright controller uninstall` again. |
