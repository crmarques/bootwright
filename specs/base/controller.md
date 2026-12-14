# Controller

- **Area:** `controller` (rules `CONTROLLER-n`, codes `controller.*`)
- **Owns:** Controller installation, permissions, client tools, logs, FIPS and removal
- **Related:** [machines](machines.md), [trust](../trust/trust.md),
  [access](../trust/access.md), [git](../gitops/git.md)

## Model

`controller status` reads the installation receipt and compares the
installed build with this executable. `controller check` also verifies
the protected directories, runtime digest and systemd templates.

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
| Log directory | `/var/log/bootwright`: the logs of operations, `controller install` and `controller uninstall`. |

Base packages, which `controller install` adds when missing:

| Package | Why |
| --- | --- |
| `openssh-clients` | Bootwright reaches machines over SSH. |
| `git` | Bootwright keeps the copies of repositories. |
| `python3` | The Ansible runtime needs the host's Python. |

A step that needs another package on the controller, for example `podman`
for a service, adds it itself (CONTROLLER-2). The file of that step names it.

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

Host packages, the runtime, the template units and the controller Machine are
never owned: `controller install` makes the first three whole, and `controller uninstall` removes
only what CONTROLLER-29 names.

## Rules

### Install

- **CONTROLLER-1** If the host is not an x86_64 host of the Fedora or RHEL
  family with `dnf` and `rpm`, Bootwright MUST refuse `controller install`.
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
  `controller uninstall`, `controller status`, `version`, `help`, `completion`, `explain`, `schema` and
  offline `validate --from-dir` without a context. This CI check uses
  the build's public packages and requires no access to controller state.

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
- **CONTROLLER-13** Bootwright MUST keep the store, with the keyrings and the
  catalog, readable by root only.
- **CONTROLLER-14** Bootwright MUST write the log of every operation, of
  `controller install` and of `controller uninstall` under `/var/log/bootwright`.

The host's administrator decides which accounts may become root. The
`SessionAccessPolicy` of [access](../trust/access.md) does not govern this.
An account that `sudo` admits only to the delegated entry reaches the session
commands through [access](../trust/access.md).
No rule reads a log, so losing the logs changes no outcome.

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
- **CONTROLLER-18** A release copy MUST use its exact `oc-mirror`.
- **CONTROLLER-19** Bootwright MUST honor the existing operation pin, then
  an exact renderer override, then the build default in the catalog. Only
  an absent default permits a qualified `/usr/bin` renderer within policy.
- **CONTROLLER-20** Bootwright MUST record selected versions, sources and
  SHA-256 digests separately from resource requests. Verify pins again
  on continuation. Revocation overrides a pin.
- **CONTROLLER-21** Bootwright MUST verify catalog bytes and extracted
  executables before use. Cache by tool, version and archive digest.
- **CONTROLLER-22** Bootwright MUST NOT search `PATH` for a client.
- **CONTROLLER-23** Missing, changed, revoked or incompatible tools MUST
  block dependent work (`trust.content-unavailable`). Replan to change
  a selection. Unused overrides require no download.

Use `catalog artifact add` for vendor archives. The OpenShift archive
contains both `oc` and `kubectl`. Helm uses `linux-amd64/helm`, Kustomize
uses `kustomize` and `virtctl` is a standalone binary. The [renderer policy](../../internal/workspace/tools.go) lists accepted
families and defaults. The [client policy](../../internal/providers/tools.go)
defines the default host pair. Compatibility still requires
successful rendering and [engine parity](../gitops/engine.md).

An optional root-owned `/etc/bootwright/tools.json` holds `runningClients`
keyed by verified release, `virtualization` keyed by MachineProvider name,
and `revoked`, an array of SHA-256 digests. Each approved pair gives
`version` and `sha256` of the vendor artifact. Virtualization entries also
give `serverVersion` from the host. Approve a client pair only after
checking every serving API version, including during a rolling update.
Remove approval when that evidence changes.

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
  [destroy](../lifecycle/destroy.md)).
- **CONTROLLER-28** If the catalog holds an artifact, or a package that
  `controller install` did not add, Bootwright MUST refuse `controller uninstall`
  (`destroy.in-use`).
- **CONTROLLER-29** When `controller uninstall` runs, Bootwright MUST remove the sync
  timer template units, the Ansible runtime, the tool cache, every
  `SessionAccessPolicy`, the store and the log directory.
- **CONTROLLER-30** When `controller uninstall` runs, Bootwright MUST NOT remove a host
  package or the Bootwright executable.
- **CONTROLLER-31** When nothing of Bootwright is on the host, Bootwright MUST
  report "Nothing to do." for `controller uninstall`.

A backup written by `recovery backup` lies where the operator put it, and
`controller uninstall` does not touch it.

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
- And the next step is `bootwright destroy --all`, then
  `bootwright context delete --name cloud-platform`

### CONTROLLER-S8 Uninstall with an artifact in the catalog

Proves: CONTROLLER-28, CONTROLLER-30.

- Given no context exists and the catalog holds the artifact `openshift-clients-4.22.22`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use` and names the artifact
- And after `bootwright catalog artifact delete --name openshift-clients-4.22.22` the same
  command removes Bootwright's files and keeps every host package

### CONTROLLER-S9 A retry after a controller update

Proves: CONTROLLER-16, CONTROLLER-17, CONTROLLER-19, CONTROLLER-20, CONTROLLER-22, CONTROLLER-23.

- Given an operation pinned a running cluster's approved client patch,
  the host's `virtctl` and a Helm catalog artifact
- When a newer default becomes available
- Then continuation uses the recorded versions and digests
- And a revoked pin or a changed virtualization host version blocks its use
- And a new plan may select a different approved version

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `controller.unsupported` | refused | CONTROLLER-1 | Use an x86_64 Fedora or RHEL-family host with `dnf` and `rpm`. |
| `controller.package-unavailable` | refused | CONTROLLER-3 | Fix the host's repositories or its registration, then run `bootwright controller install` again. |
| `controller.not-installed` | refused | CONTROLLER-10 | Run `bootwright controller install`. |
| `controller.root-required` | refused | CONTROLLER-12 | Run the command as root, or ask the host's administrator for `sudo`. |
| `controller.fips-required` | refused | CONTROLLER-25 | Put the controller in FIPS mode, or declare the cluster without FIPS. |
