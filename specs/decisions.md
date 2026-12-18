# Decisions

This file records the design choices that had real alternatives. A rule in
another file that rests on a `proposed` decision names it under the rule.

- **Area:** none
- **Owns:** decision status, rationale and alternatives
- **Related:** [product](product.md), [glossary](glossary.md)

Status values:

| Status | Meaning |
| --- | --- |
| `accepted` | Agreed product direction. |
| `decided` | A design choice in these specifications, open to revision. |
| `proposed` | Open for review. The named rules assume the recommended option. |
| `later` | Postponed. The specs say nothing about it. |

Only this file holds a status. Other files cite a decision by its id.

## Accepted

| Id | Decision | Rejected |
| --- | --- | --- |
| DEC-1 | Bootwright drives the vendor's documented tool for every effect. | Own implementations of what a vendor tool does. |
| DEC-2 | Provision infrastructure on demand. GitOps is optional. Eligible Kubernetes packages can stay under explicit direct management. Once transferred, a child belongs to Git. | A global delivery mode or a second reconciler. |
| DEC-3 | After hand-off Git owns content, including the first values. A rebuild uses the selected Git commits. | Reapplying the binding's original values. |
| DEC-4 | `Addon` and `AddonBinding` replace `ClusterAddon`, `ClusterAddonProfile` and `ClusterAddonBinding`. | Keeping both models. |
| DEC-5 | An add-on is a package (`tar.gz`): a descriptor that Bootwright interprets, Kubernetes templates, and playbooks. Any package may carry playbooks. | Built-in add-ons in Go; an allow-list of packages with playbooks. |
| DEC-6 | One `Addon` kind serves every target kind: OpenShift cluster, Ceph cluster, machine, fleet. | One kind per target. |
| DEC-7 | Objects have labels, and a binding selects its targets by name or by label selector, in the Kubernetes syntax. | Names only. |
| DEC-8 | Every object uses the Kubernetes object format. | A format of Bootwright's own. |
| DEC-9 | The plan comes from what add-ons require and deliver, plus explicit order between bindings. | A fixed install order. |
| DEC-10 | A repository has a durable controller copy. Once published, its protected branch supplies new desired state. | Server-only history or an untracked local fork. |
| DEC-11 | A managed Git service uses a binding. DEC-100 covers an independently operated server. | Assuming every deployment has to build or use a Git service. |
| DEC-12 | A repository that already exists is used. | Creating it again; writing over it. |
| DEC-13 | Repository layout: `<add-on>/metadata.yaml`, `common/<step>/`, `clusters/<cluster>/<step>/`. One step folder per step. No version folder. | A folder per version. |
| DEC-14 | Repositories are layers: `infra-basic`, `management`, `platform`, `governance`, and one layer for the clusters' own versions. `blueprint` is a repository but not a layer. | One repository for everything. |
| DEC-15 | Bootwright conditionally publishes prepared additions to the declared branch after validation. | Blind pushes or a mandatory manual merge for every seed. |
| DEC-16 | Use the vendor's FDF export script from the admitted release. Verify provenance automatically, track created users, guard key changes and check the complete export and storage parameters. | A manual hash list or managing pre-existing users. |
| DEC-17 | Every context keeps a versioned local `blueprint`. Publish it only when declared. Every infrastructure change requires an explicit operation. | A separate history engine or automatic apply on merge. |
| DEC-18 | Check structure, contract and plan. Repair current intent in Git or in the binding. A separate recovery operation restores an approved point. | Silent rollback on failed validation. |
| DEC-19 | A cluster starts at the declared release. A Git-managed release takes its subsequent target from the layer. | Treating an installation baseline edit as an upgrade. |
| DEC-20 | One Ceph binding describes one transition. A new cluster follows the chain. Existing clusters resume from verified progress on their FSID. | Repeating completed hops or editing the installation version. |
| DEC-22 | Install the declared OLM version and track upgrades through Git and an authorized InstallPlan approver. | Replaying old Subscriptions. |
| DEC-23 | The generic `git-content` add-on binds a repository and a path. A folder is applied only when a binding names it. | Applying every folder with the right shape. |
| DEC-24 | Names: `Addon`, `Fleet`, `GitOpsEngine`. | `GitOpsServer`. |
| DEC-25 | Bootwright applies the prerequisites of its managed Git endpoint before Git is available. | A temporary Git server. |
| DEC-26 | During a Git outage, continue authorized independent work and wait where fresh intent is required. | Starting new work from stale intent. |
| DEC-27 | Git holds child Application entries. Bootwright manages one root per cluster and repository. | A single global hand-off or ApplicationSet. |
| DEC-28 | Cluster privileges are reserved for platform administration. Scope delegated delivery by repository, destination and resource kind. | Inheriting administrative rights through a layer. |
| DEC-29 | A package is identified by its SHA-256, recorded when it is added to the catalog. | Signatures (see DEC-102). |
| DEC-30 | Vendor repositories are trusted, and so is what the operator adds to the catalog. A digest or fingerprint that the controller administrator types at a `controller trust` command, which runs as root and writes the root-owned `tools.json` (a key's fingerprint only at a terminal), is the accepted way to approve a vendor download or declare a signer (DEC-134 to DEC-138). | Digests, fingerprints and signatures typed into inputs that a non-root operator or Git controls, such as the blueprint, a context or an add-on input, where they would choose what the controller trusts. |
| DEC-31 | A fleet groups clusters with an active hub and passive hubs. DEC-82 covers how bindings target a fleet. | Per-cluster objects only. |
| DEC-32 | Standing rules: no backward compatibility before 1.0; no rule keyed to a component version; no hard-coded keys; no lock that makes independent work wait; physical paths are accepted on real hardware only; Bootwright installs the host packages it needs; things that outlive Bootwright get neutral names; an MTU is a capability of a network; one object per file except grouped Secrets. | |
| DEC-21 | Require an explicit rebuild route for each mismatched new installation. | Require rebuild choices on running clusters. |
| DEC-71 | Pin each selected route on continuation. Observe installed releases independently. | Reinterpret a running cluster as a new install. |
| DEC-78 | Model RHEL upgrades as explicit machine add-on hops. Use `rhel-update` for a Satellite minor release pin and package update. | Delegate all upgrades externally or update implicitly on apply. |
| DEC-80 | Offer `none`, `release` and `latest` for installation updates. | Add a fourth policy and a package-manager plug-in. |
| DEC-82 | Allow Fleet targets on the verified active hub. The example still names its hub directly. | Defer Fleet targets until membership and site recovery are settled. |
| DEC-83 | Have the operator or Git-managed content import members. | Supply an import package or leave member credentials on the hub. |
| DEC-98 | Separate membership changes from installation and [replace members explicitly](lifecycle/maintenance.md). Preserve provided machines. | Infer a swap from missing declarations. |
| DEC-99 | Set initial SSH sources in the install profile, preserving controller access. Use an add-on for later changes. | Configure access exclusively after installation. |
| DEC-118 | Separate reviewed revisions from effective inputs, preserve transferred ownership and report candidate, transition and recovery evidence independently. | Regenerate Git content on every apply or synchronize in both directions. |
| DEC-119 | Retain the last complete recovery selection independently of scoped operations. | Combine unrelated heads at backup time. |
| DEC-81 | [Select compatible tools](base/controller.md#client-tools), resolve renderer version prefixes within approved families, pin exact bytes per operation and verify engine rendering before transfer. | One global version, arbitrary host tools or per-package pins. |
| DEC-84 | [Qualify site recovery separately](gitops/fleet.md). For the multi-site example, GitOps manages IBM Fusion Data Foundation and ACM Metro-DR resources. Operators authorize recovery through the vendor procedures. | A fixed topology for every deployment or Bootwright performing failover. |
| DEC-87 | Keep every [Secret](trust/secrets.md) part out of Git. The controller keyring holds values. Deliver only what each authorized consumer needs. | Publishing even certificates, public keys or usernames from Secrets. |
| DEC-89 | Select the [catalog](gitops/versions.md#olm-operators) in the Subscription. Pin a package-supplied CatalogSource by image digest in the same step folder. | A separate cluster-wide catalog package. |
| DEC-95 | Bind each delegation policy to a context ID. Require delegated callers to select that context explicitly. | Use controller-wide grants or match by context name. |
| DEC-127 | Keep a bounded, root-only output file per effect attempt, written through the censoring callback with lent values redacted ([OUTPUT-34](cli/output.md)), and read it only with `logs --raw`. Progress still never relays it (OUTPUT-32). Replaces the 2026-12-15 choice to keep a failed play's cause in the error text only. | Discarding the output; streaming raw output into progress. |
| DEC-128 | Suspend and resume the Ceph dashboard sign-on with the live field `spec.access.dashboard.oidc.suspended` that `apply` converges, so the suspension is desired state with a plan, a consent and a record like any change. | A `cluster sign-on suspend` and `resume` command with its own suspension record outside the plan, as the earlier design had. |
| DEC-129 | Removing an OpenShift install that never recorded a cluster needs no cluster review file. The acceptance id and the proof that the workers stopped stay required (OPENSHIFT-45, DESTROY-48). | Always require the empty review file. An extra `--failed-install` flag. |
| DEC-130 | Two OpenShift clusters never share a node SSH key, even inside one environment. Separation compares key bytes, not Secret names (SECRETS-9, SECRETS-70). | Sharing a key inside one environment. Sharing a key with an explicit field. |
| DEC-131 | Removing a Ceph replication withdraws the peer first. The peer's mirrored images stay as plain images and the operator deletes them (CEPH-RESOURCES-56). | Delete the peer copies. A per-pool keep or delete field. |
| DEC-132 | Ceph hosts get packages only from the repositories that the install profile declares, a Satellite or operator-hosted trees. Direct Red Hat CDN registration is not supported now (CEPH-93, B64). | Register Ceph hosts directly to the Red Hat CDN. |
| DEC-133 | An add-on whose Kubernetes changes need a revert ships it as its own `undo`, on an `ansible` step that names the `k8s` step in `reverts` ([PACKAGES-56](gitops/packages.md)). On removal Bootwright withdraws that step without deleting its resources, then runs the `undo`, which reverts from the outputs frozen at apply. `node-networks` reverts its NMState policies this way (PACKAGES-57). | A general engine undo for `k8s` steps; deleting the policies through the engine's cascade, which leaves node state behind. |
| DEC-134 | The controller administrator declares each vendor signing key in `/etc/bootwright/tools.json` under `signers`, with its full fingerprint and a key file under `/etc/bootwright/trust/signers/`. Key files get the same protected file checks as `tools.json` (SAFETY-54). One declaration serves every context on the controller ([CONTROLLER-34](base/controller.md)). | Keys in the Git inputs, where whoever can write `blueprint` would choose what the controller trusts. Keys per context, which the shared catalog and tool cache could not honor: a file one context approved would serve all. |
| DEC-135 | Each signer names the tool families that it may approve and the download origins that it covers. A signer never approves another family or a file from another origin. Out of scope means unapproved, never a different signer tried ([TRUST-47](trust/trust.md)). The signer also declares how its vendor publishes signatures: a signed checksum list or a signature per file. So no vendor layout is in the build, and a change of key, layout or origins is a new approval. | Any declared key approving any tool, so that one key's compromise would let it vouch for every client. |
| DEC-136 | Verify signatures with `gpgv` of the host's `gnupg2` package, which `controller install` adds. Each check uses a keyring holding exactly the one declared key and accepts only a good signature by that key's fingerprint ([CONTROLLER-47](base/controller.md)). | A Go OpenPGP library in the build: own cryptography in place of the vendor tool (DEC-1), and a second implementation to keep current with new key types. |
| DEC-137 | `controller trust signer add` adds a key only at a terminal, and only when the full fingerprint that the operator typed equals the key's. It refuses short ids and expired, revoked or unsupported keys, and keys that cannot sign ([CONTROLLER-49](base/controller.md)). | Trust on first download: taking a key, or a digest, because it came from the vendor's site over TLS. A compromised site or proxy CA would then choose the key. |
| DEC-138 | The build holds no digest, key or fingerprint of vendor content. A fresh controller trusts no tool download. A download is approved only by a `downloads` digest or by a declared signer in `tools.json`. Otherwise the operator admits the file with `catalog artifact add`. This replaces the build approvals of DEC-123 ([CONTROLLER-39](base/controller.md)). A signed checksum list of an older, vulnerable version still verifies: the declared version selects, and `controller trust revoke` blocks bytes. No rule is keyed to a version. | Keeping built-in digests, which tie each security fix to a new Bootwright build. |
| DEC-139 | A signer that covers `openshift-install` with a listed layout also approves the FIPS release image of a version: its signed checksum list names `release.txt`, whose one `Pull From:` line names the release image by digest. An explicit `releaseImages` entry decides first, and `revoked` refuses either ([CONTROLLER-40](base/controller.md), CONTROLLER-53). | A `releaseImages` entry typed for every release; the vendor's separate release image signatures, which need another key and verification path; a digest read from the update service or the registry over TLS alone, which trusts whatever answers. |

## Decided

| Id | Decision | Rejected |
| --- | --- | --- |
| DEC-36 | An object switches a default of the `Environment` off for itself with `null`. | A "direct" or "none" form per field; defaults that an object cannot switch off. |
| DEC-37 | The sign-on of the Ceph dashboard passes the other members of the vendor's `oauth2-proxy` document through as written. Who may sign in is decided at the identity provider. | A Bootwright field per vendor member; a group policy that Bootwright enforces in the proxy. |
| DEC-38 | A check of a package names one resource, or selects every resource of a kind by label. | Fixed names only: a step whose resources take their names from an input could not be waited for. |
| DEC-39 | Select at most one `MachineNetworkConfig` per Machine. Its [initial reference](base/machines.md#machine) supplies installation settings. | A per-Machine NMState fragment that is merged into the template. |
| DEC-40 | Trust the declared source and record content identity. Verify an optional [media checksum](base/os.md#machineimage) when supplied. Container references can use tags or digests. | Mandatory operator-maintained checksums or digest-only references for all images. |
| DEC-41 | The catalog records the SHA-256 of an entry when it is added. `--sha256` is optional and checked when given. The catalog refuses other bytes under a name and version that it holds. | A required checksum. |
| DEC-42 | A changed source identity requires a new plan and explicit trust acceptance. Continuation and recovery use the recorded identities. | Continuing on a warning. |
| DEC-43 | Native and add-on steps share one record model. Preserve the request before acting and treat an ambiguous result as unknown. | Separate execution models or immediate retry after timeout. |
| DEC-44 | An observation answers `present`, `absent`, `partial`, `foreign` or `unknown`. Bootwright never changes a foreign thing. A marked thing without a record is taken back only under the acceptance id. | Managing foreign things; reading "no answer" as absent; rebuilding records from marks without asking. |
| DEC-45 | Keep the context id outside Git. Check the owner mark and recorded native id. An object unable to carry a mark requires the recorded native id. Without a record, apply the [take-back rules](lifecycle/safety.md). | Ownership by name; the id in `blueprint`. |
| DEC-46 | Every field has a change class: `live`, `immutable` or `initial`. | A change route per field; destroy and create by `apply`. |
| DEC-47 | Use `destroy` for explicit retirement. Stop consumers before providers and verify ownership. `forget` only drops records. | Implicit cascade or removal on deselection. |
| DEC-48 | One consent mechanism: every plan that changes something shows an acceptance id bound to the context, the scope, the pinned `blueprint` and GitOps commits, and the native identities of its sensitive effects. `--accept <id>` accepts a matching plan; `--yes` never accepts a sensitive effect. | Six authorization tokens; typing object names; an id over the effects only, which a merged commit leaves unchanged. |
| DEC-49 | `Environment` has no cluster selection lists. `CephConsumer` and `CustomPlaybook` are gone: a package does both jobs. | Keeping them. |
| DEC-50 | Seven Secret types, optional generation and one encrypted keyring per context. Keep values out of Git. Limit direct Kubernetes writes to the cases in [secrets](trust/secrets.md), including vCenter renewal. | General Secret distribution. |
| DEC-51 | An encrypted recovery backup and recovery manifest preserve applied inputs, pins, evidence and access. Verify independent copies and data recovery separately. | Equating Git history with a recoverable platform. |
| DEC-52 | Each diagnostic has a stable area, situation and class. | Embedding vendor error text in the identifier. |
| DEC-53 | CLI: one `get` for every kind; no `render`, `sbom`, `history`, `--until`, `--stage`, `--keep-going`. Independent tasks use the [command limit](cli/commands.md#parallelism) under PLAN-23. | |
| DEC-54 | A timer refreshes copies. Fresh operations sync before using new intent. Continuations preserve their pins. Read-only commands never sync. | A daemon; syncing only inside commands. |
| DEC-55 | Bootwright retains the projects, roots and Git credentials. See DEC-97 for the engine package. Verify the transfer of each child, including native readiness. | Inferring delivery from the root's sync status. |
| DEC-56 | Hold the affected objects for ordinary operations. [SAFETY-35](lifecycle/safety.md) reserves context-wide changes. A physical machine has at most one claimant per controller. | One changing command per context at a time. |
| DEC-57 | Ceph has one removal path: the vendor's purge of the cluster on every host. The FSID is made before the bootstrap. Resume an interrupted bootstrap under its FSID. If it cannot resume, explicitly destroy the incomplete cluster before rebuilding. | Per-device clean-up; partial reset. |
| DEC-58 | Power rules are per step. Bootwright powers off only machines that it installed. | "Stop every machine first." |
| DEC-59 | Names: `blueprint`, `cluster-base`, `openshift-release`, `git-content`, `root-<repository>`. | |
| DEC-60 | Ceph resources stay typed kinds in `blueprint`, changed in place. | An add-on per Ceph feature. |
| DEC-61 | Use verified BMC TLS with hostname validation by default. Allow an explicit exact server certificate per [BareMetalHost](base/machines.md#baremetalhost) for BMCs without matching DNS names. Keep unverified TLS a separate trust exception. | Silently dropping hostname verification or requiring a hostname match for every pinned certificate. |
| DEC-62 | Check ancestry and the remote head before publication. Resolve divergence with explicit import or authorized force publication after review. | Automatic merges and blind replacement. |
| DEC-63 | Bootwright approves the exact initial InstallPlan for a Git-managed operator. See DEC-97 for the engine. | Automatically approving upgrades. |
| DEC-64 | Seed a folder once. Preserve edits and retirement decisions across recovery. A missing required folder fails compatibility. | Regenerating deleted content. |
| DEC-65 | The rebuild way has no input field. | A field of the cluster as a standing value: it would be the default that DEC-21 rules out. |
| DEC-66 | The default add-ons ship inside the Bootwright build, and `controller install` adds them to the catalog. | The operator packing and adding each default add-on. |
| DEC-67 | A disk that Bootwright installs on or erases is named by serial number or WWN. The component that writes checks the identity before its first write. | Device paths; a check only before boot. |
| DEC-68 | A session policy selects its targets by name or by label selector. | Names only. |
| DEC-69 | A playbook of a package reaches only the hosts of its `hosts` entries and `localhost`. A package whose playbook uses `delegate_to`, `local_action` or `add_host` is refused when it is added to the catalog. | Playbooks that build their own inventory. |
| DEC-70 | Continue interrupted work on its original commits and inputs. Use `operation replan --id` to review an explicit change of intent. | Implicitly switching to newer heads. |
| DEC-72 | Follow transitive dependencies of Git across targets, including host virtualization. Reject unresolved cycles. | Bootstrapping every host add-on directly. |
| DEC-74 | Separate physical uplinks, network publication and policy in add-ons. Require `nmstate` only for node configuration. | Place them on `OpenShiftCluster`. |
| DEC-73 | Record an explicit disposition for each retired binding and target. | Automatic pruning or losing the decision during a rebuild. |
| DEC-76 | Review package and overlay changes together, verify all consumers and rehearse a cohort before wider promotion. | Overwriting common templates in place. |
| DEC-77 | Add workers through the [node-image flow](base/openshift.md#adding-a-worker). Keep the control plane fixed and require independent evidence of the requester and key for each CSR. | Fix all membership at installation. |
| DEC-79 | On a provided Machine Bootwright changes only what is declared. A declared managed service includes its own ports, opened through the one firewall service that Bootwright owns, marks and removes (SERVICES-10). It preserves the operating system and the machine. | Take over the operating system. Refuse services on the firewalls of provided hosts. |
| DEC-86 | Protect deployment branches and restrict `blueprint` and parent routing changes to administrators. | Treating every contributor as an administrator. |
| DEC-88 | Keep `GitOpsEngine` and `GitOpsBinding` explicit to describe placement, initial sync and rights. | Infer both from add-on runs. |
| DEC-91 | Keep each package name and version immutable across controllers. Supply original bytes or migrate to a new version. | Trusting different bytes on reimport. |
| DEC-92 | Require installed provider and service hosts, except the provided local controller where permitted. Allow a provided Ceph host only without OSD placement. | Exclude every provided host or allow every role. |
| DEC-94 | Keep a full vSphere RHEL clone with cloud-init, owner marks and installer-equivalent proof. | Require the installer or treat the clone as provided. |
| DEC-96 | Verify fencing and a single active hub before moving fleet Applications. Track incomplete cleanup. | Treating a Git commit as proof of failover. |
| DEC-97 | Keep the engine under Bootwright control. Upgrade it by an explicit package change with exact InstallPlan approval. | Self-manage the engine through Git or approve channel upgrades automatically. |
| DEC-100 | Support external Git over HTTPS with verified existing projects, explicit credentials and independently enforced publication controls. Never administer or remove the service. | Requiring a managed Git server to bootstrap every engine. |
| DEC-101 | Use a separate project for root management and declare child access on `GitOpsBinding`. | An unrestricted child project for every layer. |
| DEC-104 | Capture resolved identities in operation records and the recovery manifest. | Requiring hand-maintained hashes in `blueprint`. |
| DEC-105 | Check exact candidate commits before publication, then verify deployed revisions. | Discovering unsafe changes only on sync back. |
| DEC-106 | Use an explicit `ReleasePath` in Git for OpenShift replay. Recheck each transition against native evidence. | Deriving an upgrade route from commit order. |
| DEC-107 | Scoped apply follows hard prerequisites. `--with-bindings` includes other runs on selected targets. | Silently selecting downstream consumers during a scoped apply. |
| DEC-108 | Use one planner and durable records for standalone and multi-site provisioning. Bind approved creation requests to the identities returned by the provider. | Stateless runs, authorization by name or separate planners. |
| DEC-109 | Declare direct Kubernetes delivery only for a package that permits it. Move to Git through a verified transfer. | Falling back to direct writes when Git is unavailable. |
| DEC-110 | Separate replaceable credentials from proved host identity. Track the owner of each live consumer through rotation. | Rebuilding infrastructure on renewal. |
| DEC-111 | Use separate authored and effective schema views and retain original sources and field origins. | Rewriting authored inputs from resolved values. |
| DEC-112 | Use MachineProvider for shared provisioning, BareMetalHost for physical inventory and explicit host claims. Keep attachments under each backend. | A provider per server or an inline controller on Machine. |
| DEC-113 | Use EgressProfile for client routing. Bind directory and OIDC clients on their consumers. | Global bypasses or shared client identities. |
| DEC-75 | Keep RHEL Entitlement separate. Use Registry endpoints for image delivery. Licence acceptance belongs to the Ceph cluster. | Credentials on every cluster. |
| DEC-93 | Preserve the release and digest across approved mirror routes. Use oc-mirror for selected OpenShift releases and verify coverage separately for Ceph. | Treat a change of registry as an upgrade. |
| DEC-114 | Group Ceph installation versions as a release pair. Apply lifecycle rules at the leaf fields. | Group all changes under one installation version. |
| DEC-115 | Require native administration and recovery after permanent handover. Bootwright ownership bounds its own writes while in use. | Require the controller for routine operations or credential renewal. |
| DEC-116 | Install the GitLab Operator from its namespaced OpenShift release manifest. Permit one reviewed, version-qualified Toolbox enrollment for a new managed installation or an approved blank reconstruction. Use a dedicated non-admin Owner and REST thereafter (GIT-6). | Password grants, persistent administrator tokens, general Rails execution or automatic re-enrollment on loss of access. |
| DEC-117 | Select managed Git through a single binding and its trusted Git server adapter. Supply GitLab and Gitea. Use existing HTTPS repositories for external GitHub and GitLab. | A product switch in the planner or executing provider code from uploaded packages. |
| DEC-126 | Refuse at admission a `gitOpsEngine` package or a package with a shipped role (`openshift-release`, `ceph-upgrade`, `fdf-external-ceph`) unless its SHA-256 is the one the build ships ([TRUST-46](trust/trust.md)). A second trusted engine adds its package to the build. A stale copy refreshes before apply, destroy or sync. | First-run consent (DEC-121) for these packages, running their hooks for any copy of the same name or capability, or skipping the hooks for an unknown copy. |
| DEC-120 | A defect exits 70 and outranks an interrupt, so automation never retries a result that may be wrong. | Exit 1 shared with blocked and failed. |
| DEC-121 | Gate an add-on package that the build does not ship at its first run in each context, as a `trust` effect listing its `localhost` plays. Contexts separate data, not privilege, until DEC-102. DEC-126 refuses engine and role packages instead. | A gate at `catalog addon add`, which is shared by every context and has no context to bind the acceptance id to. |
| DEC-122 | Use repeatable bindings with one HAProxy and Keepalived DaemonSet per binding and network. Derive unicast VRRP preferences from the same static roster at each site. | One privileged proxy on the node network, or a permanent Bootwright scheduler. |
| DEC-123 | Prepare missing controller dependencies from the scoped plan. Require an approval in `tools.json` (DEC-138) for automatic imports, reuse the catalog offline and extract the FIPS installer with the verified release client. | Implicit downloads during inspection, trusting arbitrary URLs from inputs or requiring manual installation on every controller. |
| DEC-124 | Allow explicit pre-install hardware control with verified Redfish identity and a controller claim separate from installation. Require digest-bound consent for media without an insertion receipt. Keep DEC-58 for automatic steps. | Treat a declared endpoint as sufficient authority, or require installation before the first shutdown. |
| DEC-125 | Allow an explicit first-install overwrite of a physical OS disk only after a live inventory match and disk-specific data-loss approval. Keep blank inspection as the default. | Blanket permission to wipe all drives, inferring blankness from Redfish, or requiring an independent full read before an intentional overwrite. |
| DEC-140 | Redfish storage is an optional shortcut, and the RAM-only Linux inventory is the authority for the disks of a physical Machine. A qualified Redfish inventory that selects every declared disk skips the boot. Any answer that Redfish cannot prove, such as a sparse, placeholder, malformed or unrecognized drive, a missing state or chassis link, an unproved volume or an incomplete collection, sends a powered-off Machine to the Linux inventory and never refuses. Only a positive contradiction refuses before a boot: removable media, a network link or protocol, `Critical` health or a predicted failure, a spare designation or a conflicting chassis link. Linux then selects the declared disks by their selectors and requires each to be fixed, whole, writable and local, without comparing disk counts with Redfish. Before an OpenShift Agent install onto an overwrite root, every other fixed local disk Linux shows must be declared, because the Agent formats other bootable disks; RHEL ignores undeclared disks. Accepted limits: a degraded root that Redfish does not report as `Critical` is installed; a swapped RAID member goes undetected, because Linux sees only the volume; a dual-path SAS disk or a multi-namespace NVMe device shows Linux an extra or hidden path and refuses, which costs liveness, not safety ([MACHINES-33](base/machines.md), MACHINES-58, MACHINES-65). | A Redfish gate that refuses whatever Redfish cannot prove, which blocks servers whose BMC reports drives sparsely while powered off. A deferral of selected classes of unproved evidence on cold drives only, which refused each next gap a BMC showed. Equality between the Redfish drive count, the declared disks and the Linux disks, which refuses a RAID volume that Linux sees as one disk over several member drives. Binding the Linux report to the Redfish storage answer, which refuses a report when a BMC learns its inventory during the inventory boot. |
| DEC-141 | A failed attempt whose processes on the controller have ended is observed at once. When the observation answers `absent` and proves that nothing of it still works, the step is recorded `failed` and its retry needs no stop proof ([PLAN-73](lifecycle/plan.md)). A stopped `partial` answer stays `unknown`, so a recorded failure never hides what an attempt left. | Keeping every failed remote write `unknown` until the controller administrator writes a stop proof (SAFETY-56): it costs a root step after every failed playbook, and the driver's proof already covers a remote worker. |
| DEC-142 | An error that ends a command and carries no diagnostic code is a defect: `cli.defect`, exit code 70 ([OUTPUT-36](cli/output.md)). Every failure that the design expects has a code of its own. | `input.invalid` for such an error, which reads an unexpected failure as a mistake in the operator's input. |
| DEC-143 | `context delete --abandon` admits a hardware claim ledger that the build cannot read: it leaves the ledger unchanged, names it as a part it cannot read and gives the context up, so that `controller uninstall --discard-unreadable` can discard the ledger afterwards ([STATE-84](lifecycle/state.md)). | Refusing while the ledger cannot be read, which leaves a readable context beside such a ledger no exit but the build that wrote it. |
| DEC-144 | A BMC security service that already trusts another file-transfer authority, such as the issuer of an earlier context, does not block the import of this context's issuer: Bootwright imports it into a free slot, leaves the other slots as it found them and later removes only the authority with its own issuer's fingerprint. It refuses only when no file-transfer slot is free, naming the removal of an unused authority on the BMC, or when the import replaced another authority ([MACHINES-66](base/machines.md)). A refusal cannot withdraw the trust the BMC already grants, and each rebuilt context has a new issuer. | Refusing while any other file-transfer authority is present, which turns every rebuild of a context into a manual cleanup of the BMC. |
| DEC-145 | Certificate import stays the default for virtual media, and `spec.bmc.virtualMedia.verification: unverified` on a BareMetalHost is an explicit exception for every media kind, private, discovery, erase, OS install and `clusterInstalled` media included. Under it Bootwright writes no certificate, turns the BMC's media verification off before each insert when it reads on, proves the read-back and attaches; `restoreVerification: true` turns it on again after the eject. The exception is never a provider or environment default, and the plan shows it on each Machine with the warning that the media path can read or replace the image's secrets. Management TLS of the BMC stays verified ([MACHINES-18](base/machines.md), MACHINES-20, MACHINES-66). A BMC login that may not write certificates cannot complete the import, and the previous design shipped the same exception. | Refusing `unverified` for private and cluster media, which leaves a BMC login without certificate rights no way to boot any installer. Mapping `unverified` to leaving the BMC as found, which asks nothing of a BMC that verifies and so still refuses the untrusted listener. |

## Proposed

Each row gives the current recommendation and the alternative to decide.
The corresponding rules remain conditional until these choices are settled.

| Id | Recommendation | Alternative |
| --- | --- | --- |
| DEC-85 | Allow attended reconstruction from Git and an independently known owner ID. Re-prove each identity and replace missing credentials. This recovers only part of a context. | Require a complete recovery backup for every reconstruction. |
| DEC-90 | Declare release image digests and signatures in Git when the update service is absent. | Generate them in Bootwright or require an update service. |

## Later

| Id | Topic |
| --- | --- |
| DEC-102 | Package signatures and an isolated runner for playbooks. |
| DEC-103 | Bootwright recording the installed versions into Git on request. |
