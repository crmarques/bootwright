# Bootwright

See [lifecycle support](LIFECYCLE.md) and [release qualification](QUALIFICATION.md)
for operation limits, version combinations and acceptance exercises.

Bootwright is an on-demand infrastructure orchestrator in development.
A local `blueprint` describes anything from [one service](examples/standalone/README.md)
to a [multi-site private cloud](examples/cloud-platform/README.md).
The [Metro-DR rehearsal](examples/metro-dr/README.md) adds ACM backup and
Fusion Data Foundation protection to the multi-site example.
The goal is to provision the selected resources and their dependencies in
one approved `apply`, verify the result and resume interrupted work from
saved evidence.

GitOps is optional. [Choose managed GitLab or Gitea, or connect existing
GitHub or GitLab repositories](examples/git-servers/README.md). Managed
services require one-time management enrollment. Managed GitLab can
[enroll the Owner during the first apply](addons/gitlab/README.md#access-and-renewal).
For a GitOps deployment,
the plan includes publication, Argo CD installation and transfer of
selected Kubernetes content. After transfer, the engine should continue
reconciling that content while Bootwright is offline. For permanent
withdrawal, use the [operator handover checklist](HANDOVER.md) to verify
independent access, renewals and recovery before retiring the controller.

**Implementation status.** The [Go API](api/v1alpha1/README.md),
[specifications](specs/README.md), packages and offline examples are available.
Build the CLI with `make build` or [use a container](#build-the-cli-in-a-container). Run `bin/bootwright validate --from-dir
examples/cloud-platform/input-files` to inspect the binding order and
`bin/bootwright schema --kind Machine` to export the authored schema.
Local contexts keep blueprint commits and encrypted credentials. Scoped
previews cover infrastructure, add-on flows and GitOps dependencies.
The [blank VM rehearsal](examples/blank-vm/README.md) exercises creation,
replay, controller recovery, power operations and removal through the CLI against a local
KubeVirt API fixture. The [libvirt lab](examples/libvirt-lab/README.md)
shows managed networks, a shared VLAN trunk and a stopped guest. [Other offline tests](PLAN.md#runtime-implementation)
cover SSH trust, hardware claims, managed services and Git layer edits.
The cloud example has drivers for all planned steps. Offline tests
cover package rendering, GitOps seed commits, authenticated Git transfers,
online blueprint review, history repair and native Ceph request validation. The [release blockers](PLAN.md#release-blockers)
include live verification of OS and cluster installation, GitLab bootstrap,
handoff, upgrades and disaster recovery. The command reference
describes the target contract. Use `--help` for currently wired commands.
See [PLAN.md](PLAN.md) for acceptance cases and [BACKLOG.md](BACKLOG.md)
for unverified outcomes.

See the [optional global load balancer](addons/global-load-balancer/README.md) for shared application VIPs and its live qualification requirements.

## Identify a build

Run `bootwright version` when reporting an issue. With Git available on
the build host, both Make targets record the full commit and the working
tree state. A clean checkout at a release tag such as `v1.2.3` shows that
tag. Other Git builds show `devel+<commit>` with `.dirty` if
there were local changes. Keep the local diff for those builds. Without
Git metadata, the commit and source state are `unknown`.

For scripts, `bootwright version -o json` returns the commit in `result.build`
and the tree state in `result.source`. These values travel with the binary.
If the commit is unknown, run `git rev-parse --verify HEAD` and `git status`
as the build user in the source directory. The container build reads these
values on the host and keeps the Git directory out of the build context.

## Build the CLI in a container

Run from the repository root with GNU Make, Bash and either Podman or
Docker with BuildKit. The container supplies Go and builds the Linux CLI
for the builder architecture, including the locked controller runtime.

```sh
make container-build
bin/bootwright --help
```

The target prefers Podman, falls back to Docker and writes
`bin/bootwright`. Select another engine executable and output directory
with `make container-build CONTAINER_ENGINE=docker CONTAINER_OUT=dist`.
The exported file is then `dist/bootwright`. A failed build leaves the
previous executable in place.

The first build needs access to the pinned Go image, Go modules and
locked Python wheels. Set `GO_IMAGE` to a trusted mirror of the pinned
builder if needed. The target passes HTTP and HTTPS proxy settings,
`NO_PROXY` (including lowercase variants) and Go module proxy and checksum
settings as build secrets. Set `PROXY_CA` to a PEM file to add trust for
a proxy during the build. Keep credentials out of Make command lines.

## Check and reuse a blueprint

```sh
bin/bootwright validate --from-dir examples/cloud-platform/input-files
bin/bootwright validate --from-dir examples/cloud-platform/input-files --effective -o json
bin/bootwright validate --from-dir examples/cloud-platform/input-files --portable -o json
```

Review `result.selections` for the add-on targets, override matches, GitOps
destinations and Fleet members. A preview compares the complete blueprint
with the last operation's commit when available. The plan still limits
execution to its selected scope. Review `added`, `removed` and changes to
access or the active hub before approving a wider deployment.

Use `--effective` to inspect resolved values. For reimport, save every
`result.portable` element as a separate YAML or JSON document with a
`.yaml` extension in a new directory, including the Environment. Validate
that directory with the same package catalog. This preserves explicit nulls
that suppress a default. Keep the originals for comments and edits.

Automation consuming JSON or YAML diagnostics should read `source` for
the input location and iterate over `next` as an array. Existing consumers
that expect a single string need updating. See the [API guide](api/v1alpha1/README.md).

## Choose a workflow

| Goal | Start with |
| --- | --- |
| Review local state and readiness | `context current`, `validate`, `preflight`, `diff` |
| Review the target and provision | `preflight --observe`, `apply --dry-run`, `apply` |
| Inspect or resume work | `status`, `operation list`, `operation show --id <id>`, `operation resume --id <id> --dry-run` |
| Update desired state | `git update --from-dir ./blueprint --dry-run`, `git check` |
| Replace a member or disk | `maintenance status`, `maintenance replace --help` |
| Check backup coverage and restore | `recovery status`, `recovery verify --from-file <file>`, `recovery restore --help` |
| Check the host and local access | `controller status`, `controller check`, `access check --help` |

Prefix each command with `bootwright`. See the [command tree](specs/cli/commands.md)
for selection flags and approval requirements. Offline preflight leaves
native checks unverified.

Every `list` command and `get` shows a compact table. Add `--detailed` for
one block per item. For example, use `bootwright secret list` to spot a
missing credential and `bootwright secret list --detailed` to check part
names and expiry dates. For scripts, use `-o json` or `-o yaml`. The flag
leaves both document formats unchanged.

`context init --name lab --from-dir ./blueprint` creates the first
blueprint commit. After editing the folder, preview it with
`bootwright git update --context lab --from-dir ./blueprint --dry-run`.
Omit `--name` to update the blueprint. To edit a separate GitOps
repository, check `bootwright git list --context lab` and use its own
folder with `--name <repository> --local`.

## Check controller readiness

Run `bootwright controller check` to verify the host and the current
account's selected context. Use `--context <name>` to check another
context without switching. With no selection the check covers the host
alone. A stale selection fails. Use `controller status` for the receipt alone.

The check reads local files and probes tool versions. It reports missing
packages, a different installed build, and unavailable tools without
installing them. Exit 1 means a completed check found blockers. Review the
remedies in the report, then run the check again. Remote access and
cluster readiness require separate checks. See the [storage and permissions
guide](PRODUCTION.md#storage-and-permissions) for the host paths, backup
boundaries and how to interpret an empty destroy plan.

## Prepare a controller

Offline validation of a directory and schema export run without installation.
For operations, put the built executable in a root-owned path on a supported
controller, for example `/usr/local/bin/bootwright`. Its parent directories
must also be protected against unprivileged writes. Review the changes with
`bootwright controller install --dry-run` before running `bootwright controller install`.
The command checks host packages, prepares the pinned Python environment,
admits shipped add-ons and installs inactive systemd templates.
A different build requires another installation. The controller checks
the build and runtime before opening a context.

For a new context, run these commands as the operator after installation.
Replace `lab` and the input directory with your own. For an existing context,
start with `bootwright context use --name lab` and skip creation.

```sh
bootwright validate --from-dir ./input-files
bootwright context init --name lab --from-dir ./input-files --default
bootwright context current
bootwright controller prepare --dry-run
bootwright controller prepare
bootwright controller check
bootwright catalog verify
bootwright preflight --offline
bootwright apply --dry-run
```

Stop at a failed check. Supply the missing prerequisites and repeat it.
Review blocked steps and unverified observations in the plan before applying.
After provisioning and Git publication, run `bootwright status`, then
`bootwright git check --name blueprint` to check the blueprint and its
dependencies. That check can read live state. A fresh context can lack
release evidence, installed operators and published Git contents, so
it cannot yet prove that the platform can be rebuilt.

Preparation installs missing host packages and imports approved tools for
the selected scope. Store any declared proxy CA bundle and FIPS pull Secret
before confirming. A check labels missing tools it can prepare with
`[NEED]`. Resolve `[FAIL]` items using the listed remedies.
Bootwright uses the matching `oc` to extract the FIPS installer from a
digest-pinned release image. The proxy CA supplements the controller's
trusted roots for this command. If extraction fails, correct the reported
issue and repeat `bootwright controller prepare`. Verified downloads remain
available for reuse. A new apply can prepare dependencies before it reviews
infrastructure. Use `controller prepare` separately to stage a
controller or to obtain an infrastructure acceptance ID on the next preview.

The build approves no download. Administrators approve exact downloads,
or declare a vendor's signing key that approves the vendor's releases,
with `bootwright controller trust` ([controller tool policy](specs/base/controller.md)).
The [approval guide](TOOL-TRUST.md) shows how to add the Red Hat signer
and approve each tool.
For disconnected use or a version without an approval,
import the approved bytes before preparation. For example, verify the
vendor Kustomize tarball and use its independently approved SHA-256 digest.

```sh
bootwright catalog artifact add --name kustomize-5.8.3 \
  --from-file ./kustomize.tar.gz --sha256 "$KUSTOMIZE_SHA256"
bootwright controller check
```

The [catalog](specs/trust/trust.md) accepts raw files, tar.gz, tar.xz
and ZIP. Import a standalone tool or select an image from an archive.

```sh
bootwright catalog artifact add --name helm-4.3.3 \
  --from-file ./helm --format binary --sha256 "$HELM_SHA256"
bootwright catalog artifact add --name install-media \
  --from-file ./images.zip --member images/boot.iso --sha256 "$ZIP_SHA256"
bootwright catalog artifact show --name install-media
```

Use `install-media` in `MachineImage.spec.artifact` and the extracted
image digest in `spec.sha256`. Retain the original ZIP and selection.

For patch updates, import each approved renderer under its full version.
In the Environment, quote the selector to preserve its numeric components.

```yaml
spec:
  buildTools:
    helm: "4.3"
    kustomize: "5.8"
```

A new plan selects the highest matching approved patch. Use `"4"` for
any supported Helm 4 family or `"4.3.3"` to require exactly that archive.
With no override, the controller selects within its preferred major.
Short catalog names such as `kustomize-5.8` work for a matching family,
but a full name within the family takes precedence. Keep previous archives
for pinned operations. Review `controller check` and `apply --dry-run`
after imports. Replan if an unfinished operation needs different bytes.

Only a missing default catalog selection permits a qualified system tool
under `/usr/bin`. Bootwright never searches the shell's `PATH`.
See [client tools](specs/base/controller.md#client-tools) for archive
formats, accepted families and release-specific policies.

Use an isolated host for acceptance. The [setup tests](internal/controller/setup_test.go)
exercise the embedded runtime with temporary directories and simulated host
package and service managers. Live installation and timer activation still
need verification.

### Check bare metal before installation

After setting the declared BMC credentials and trust bundles, you can
inspect hardware or preview commands before the first apply. Start with
`machine bmc info` for a read-only view of the configured Redfish endpoint.
It reports power, media, controller firmware and available drive status
even when hardware identity cannot be proved. Drive numbers indicate
report order only. Use `machine check` to verify the target. Each command
that changes a machine performs its own live identity checks.

For any command accepting a list of names, use `-l` or `--selector` instead
to match labels. Machine commands use the labels on Machine objects.
Review the selection with `get` before a change.

```sh
bootwright get --kind Machine -l group=blue
bootwright machine bmc info -l group=blue
bootwright machine check --name node-1
bootwright machine power stop --name node-1,node-2 --dry-run
bootwright machine media eject --name node-1,node-2 --dry-run
bootwright machine bmc restart --selector group=blue --dry-run
```

Review each operation separately. A forced shutdown or restart of a
recorded cluster member and ejection of unrecorded bare-metal media
require `--accept <id>` from the matching preview. An empty media slot
needs no change. Clear the slot before starting or restarting the server
or restarting the BMC. A direct change reserves the hardware for this
context. The OS remains unprovisioned until installation succeeds.
See [hardware control](specs/base/machines.md#power-media-and-the-bmc).

### Resolve first-install checks

An imported context uses its own Git history. Re-rendering a chart alone
does not change the selected blueprint. Check the declared Machine and
preview the changes from the complete rendered input directory.

```sh
bootwright get --context lab --kind Machine --name node-1 -o yaml
bootwright git update --context lab --from-dir ./input-files --dry-run
```

If the preview is correct, repeat the update with `--yes` in place of
`--dry-run`. An unfinished operation stays pinned to its original commit.
Review `bootwright operation list` before requesting a replan.

The default OS disk policy requires independent proof of a blank disk.
`machine discover` checks hardware identity and selection only.
It reports each failed Machine and keeps successful inventories. Check
Redfish Storage for complete fixed-drive identities and capacities.
If Redfish lacks them, the default policy can use a trusted inspection
of the powered-off machine. For a deliberately reused OS disk, explicitly
declare `spec.hardware.rootDisk.onInstall` as `overwrite` on that Machine
with its exact size and WWN or serial. When Redfish cannot prove that
disk, `apply` plans a RAM-only Linux inventory boot of the powered-off
machine as a step after its `ArtifactServer`, and the installation goes
on only when the report matches the declared identity exactly.
**The native installer can destroy all data on that OS disk.** Review
each `overwrite-root` effect in `bootwright apply --dry-run` and supply
the matching acceptance ID. Data disks have separate policies.

### Enroll a provided machine

Use an existing administrator after independently verifying the SSH host
key. Enrollment defaults to your controller username, even when Bootwright
elevates locally. Use `--ssh-user` for a different administrator.

```sh
bootwright machine enroll --context lab --name host --dry-run
bootwright machine enroll --context lab --name host
```

Enter your SSH password. For a non-root login, press Enter at the sudo
prompt to reuse the SSH password for this enrollment, or type a separate
sudo password. `--yes` confirms enrollment only.

Use `--sudo-ask-password=false` for passwordless sudo. To authenticate with
a key, use `--ssh-id-file <file>` or `--ssh-ask-password=false` for the
lifecycle key. Key logins use noninteractive sudo unless you add
`--sudo-ask-password`. Bootwright verifies the lifecycle login independently.

## Choose the outcome

| Operation | What the operator controls | Contract |
| --- | --- | --- |
| Declare | A local `blueprint` Git repository holds the infrastructure, bindings and references to secrets. Keep secret values in the keyring and packages in the catalog. | [Inputs](specs/api/kinds.md) and [validation](specs/lifecycle/input.md) |
| Provision | Review the pinned plan. For one component, select it by kind and name. Include optional targeting add-ons with `--with-bindings`. For the whole blueprint omit the selection. Infrastructure-only work can finish here. | [Planning](specs/lifecycle/plan.md) and [apply](specs/lifecycle/apply.md) |
| Hand over when requested | Supply external dependencies or declare their producers. Bootwright seeds the layers, verifies that the engine can read them and checks each child's readiness before the root takes control. Bootwright retains roots, projects and Git credentials. | [Publication](specs/gitops/git.md) and [hand-off](specs/gitops/engine.md) |
| Change | Merge workload changes in the owning GitOps layer. Review and apply infrastructure changes in `blueprint`. Preserve edited values and record the route for upgrades. Retire resources explicitly. | [Compatibility](specs/gitops/compatibility.md), [versions](specs/gitops/versions.md) and [removal](specs/lifecycle/destroy.md) |
| Recover | Choose current intent for a rebuild or an independently saved recovery point for a restore. Verify surviving resources and restore data with its owners. Prove another blueprint change and a Git-only change for transferred content. | [State and recovery](specs/lifecycle/state.md) and [ownership](specs/lifecycle/safety.md) |

`blueprint` is the reserved input repository. No GitOps engine applies it.
The [example input directory](examples/cloud-platform/input-files) supplies
its initial tree. The [example layer repositories](examples/cloud-platform/gitops-repos)
show the separate content Argo CD consumes. The [delivery example](examples/delivery/README.md)
shows how one directly managed operator can move to an existing Git service.

## Rules that guide the design

- A plan fixes the revisions, targets and effects under review. Verify
  ownership and authority again before acting. A failed observation leaves
  the resource's state unknown.
- Give each resource one writer. Use native tools for provisioning and
  upgrades. After seeding, preserve edits in the owning layer across retries,
  upgrades and rebuilds.
- Keep enough material outside the platform to recover Git, controller
  records, credentials, packages and application data. A Git checkout alone
  cannot restore lost secrets or data.

Read the [product principles](specs/product.md) and [architecture](specs/architecture.md)
first. The [spec map](specs/README.md) points to each rule, field table,
diagnostic and scenario. The [decision log](specs/decisions.md) separates
accepted choices from open proposals. Bootwright manages the engine package
under DEC-97.

## Work on Bootwright

Start with [contributor and agent guidance](AGENTS.md). Use `make check`
for formatting, vet, Go tests, fixture checks and documentation checks.
`make verify` also runs the race detector. These checks require Git, Make,
Python 3 with PyYAML and jsonschema and Go with the [pinned toolchain](scripts/go) and
[module](go.mod) available. The race detector needs a supported C toolchain.
With Helm installed, `make docs-check` also verifies the YAML layout of
rendered charts. With dependencies cached, the checks run offline and use
no platform. With the pinned Ansible runtime on `PATH`, run
`python3 -I tests/test_machine_ports.py` to validate the OpenShift
installation tasks against the provider argument schemas on localhost.
