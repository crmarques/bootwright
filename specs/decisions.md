# Decisions

This file records the design choices that had real alternatives. A rule in
another file that rests on a `proposed` decision names it under the rule.

- **Area:** none
- **Owns:** which choice was made, by whom, and what was rejected
- **Related:** [product](product.md), [glossary](glossary.md)

Status values:

| Status | Meaning |
| --- | --- |
| `accepted` | The project owner decided. |
| `decided` | Decided while these specs were written. The project owner did not review it and may overturn it. |
| `proposed` | Open. It has options and a recommendation, and the specs follow the recommendation. It waits for the project owner. |
| `later` | Postponed. The specs say nothing about it. |

Only this file holds a status. Other files cite a decision by its id.

## Accepted

| Id | Decision | Rejected |
| --- | --- | --- |
| DEC-1 | Bootwright drives the vendor's documented tool for every effect. | Own implementations of what a vendor tool does. |
| DEC-2 | Kubernetes content is delivered from Git by a GitOps engine. Bootwright builds what the loop needs, starts it and hands it over. | Bootwright applying Kubernetes content itself for day 2. |
| DEC-3 | After the hand-off Git owns the content. A value that Bootwright wrote is a first value. A rebuild uses what Git holds. | The binding staying the owner of values. |
| DEC-4 | `Addon` and `AddonBinding` replace `ClusterAddon`, `ClusterAddonProfile` and `ClusterAddonBinding`. | Keeping both models. |
| DEC-5 | An add-on is a package (`tar.gz`): a descriptor that Bootwright interprets, Kubernetes templates, and playbooks. Any package may carry playbooks. | Built-in add-ons in Go; an allow-list of packages with playbooks. |
| DEC-6 | One `Addon` kind serves every target kind: OpenShift cluster, Ceph cluster, machine, fleet. | One kind per target. |
| DEC-7 | Objects have labels, and a binding selects its targets by name or by label selector, in the Kubernetes syntax. | Names only. |
| DEC-8 | Every object uses the Kubernetes object format. | A format of Bootwright's own. |
| DEC-9 | The plan comes from what add-ons require and deliver, plus explicit order between bindings. | A fixed install order. |
| DEC-10 | A Git repository is a first-class object. Its home is a copy on the controller, which is synced back from the server. | Repositories that exist only on the server. |
| DEC-11 | The Git server is managed: an add-on installs it. | An external server (see DEC-100). |
| DEC-12 | A repository that already exists is used. | Creating it again; writing over it. |
| DEC-13 | Repository layout: `<add-on>/metadata.yaml`, `common/<step>/`, `clusters/<cluster>/<step>/`. One step folder per step. No version folder. | A folder per version. |
| DEC-14 | Repositories are layers: `infra-basic`, `management`, `platform`, `governance`, and one layer for the clusters' own versions. `foundation` is a repository but not a layer. | One repository for everything. |
| DEC-15 | Bootwright writes its folders to the main branch itself. | A merge request per addition. |
| DEC-16 | The FDF export script is trusted as the OLM operator ships it. The playbook keeps its four additions: owner marks on Ceph users, a stop on rotated keys, a completeness check, the two storage-class parameters. | A SHA-256 list for the script; Bootwright creating the Ceph users. |
| DEC-17 | The input files live in a Git repository. Commits replace revisions. `apply` stays a command. The repository is published like the others. | A history engine of Bootwright's own; applying on every merge. |
| DEC-18 | A compatibility check with three levels and two repairs guards a rebuild. | A third repair: rebuilding from an older commit. |
| DEC-19 | The versions of a cluster are kept in Git, and Git declares them. | Bootwright recording the installed versions (see DEC-103). |
| DEC-20 | A Ceph upgrade is one hop binding. A rebuild runs every hop again. | One binding with a hop list; a version edit in the cluster. |
| DEC-21 | The rebuild way of an OpenShift cluster is chosen with `--release-rebuild replay\|direct`. There is no default. When the versions differ, `apply` stops and explains. | A default; an automatic choice. |
| DEC-22 | OLM operators are installed directly at the version that Git names. Upgrades of an OLM operator go through Git. | A replay for OLM operators. |
| DEC-23 | The generic `git-content` add-on binds a repository and a path. A folder is applied only when a binding names it. | Applying every folder with the right shape. |
| DEC-24 | Names: `Addon`, `Fleet`, `GitOpsEngine`. | `GitOpsServer`. |
| DEC-25 | Bootwright itself applies what the Git server needs before it serves. | A Git service on the controller; a temporary Git server in the cluster. |
| DEC-26 | When the Git server does not answer, only what needs it waits. | Stopping everything; committing locally and publishing later. |
| DEC-27 | The engine's Application files live in Git, with one root Application per cluster and repository. | Applications owned only by Bootwright; an ApplicationSet. |
| DEC-28 | The engine has cluster-admin on its cluster, with one project per repository. | A role built from the packages (see DEC-101). |
| DEC-29 | A package is identified by its SHA-256, recorded when it is added to the catalog. | Signatures (see DEC-102). |
| DEC-30 | Vendor repositories are trusted, and so is what the operator adds to the catalog. | Digests and signatures that the operator types. |
| DEC-31 | A fleet groups clusters with an active hub and passive hubs. Bindings may target a fleet. | Per-cluster objects only. |
| DEC-32 | Standing rules: no backward compatibility before 1.0; no rule keyed to a component version; no hard-coded keys; no lock that makes independent work wait; physical paths are accepted on real hardware only; Bootwright installs the host packages it needs; things that outlive Bootwright get neutral names; an MTU is a capability of a network; one object per file. | |

## Decided

| Id | Decision | Rejected |
| --- | --- | --- |
| DEC-36 | An object switches a default of the `Environment` off for itself with `null`. | A "direct" or "none" form per field; defaults that an object cannot switch off. |
| DEC-37 | The sign-on of the Ceph dashboard passes the other members of the vendor's `oauth2-proxy` document through as written. Who may sign in is decided at the identity provider. | A Bootwright field per vendor member; a group policy that Bootwright enforces in the proxy. |
| DEC-38 | A check of a package names one resource, or selects every resource of a kind by label. | Fixed names only: a step whose resources take their names from an input could not be waited for. |
| DEC-39 | A Machine selects one `NetworkConfig` and cannot change it. A Machine with another interface layout selects another `NetworkConfig`. | A per-Machine NMState fragment that is merged into the template. |
| DEC-40 | Trust comes from the source. No kind has a checksum, digest or signature field. `TrustedSigner` and every `signerRefs` field are gone. An image reference is a tag or a digest. | Optional pins; digest-only image references. |
| DEC-41 | The catalog records the SHA-256 of an entry when it is added. `--sha256` is optional and checked when given. The catalog refuses other bytes under a name and version that it holds. | A required checksum. |
| DEC-42 | When a declared reference gives other bytes than at the last use, Bootwright notes it and continues. (For a package, see DEC-91.) | Refusing changed bytes of a declared source. |
| DEC-43 | One step model for built-in kinds and add-ons: observe, act, undo, one record per step. A step that started remote work and then timed out is `unknown`, not `failed`. | Separate engines; a frozen plan. |
| DEC-44 | An observation answers `present`, `absent`, `partial`, `foreign` or `unknown`. Bootwright never adopts a foreign thing. A marked thing without a record is taken back only under the acceptance id. | Adoption; reading "no answer" as absent; rebuilding records from marks without asking. |
| DEC-45 | A random context id proves ownership. A native object carries it as an owner mark, and where a record exists its native id must match too. For a thing that cannot carry a mark, the native id that Bootwright recorded at creation is the proof. The context id is never written to Git. | Ownership by name; the id in `foundation`. |
| DEC-46 | Every field has a change class: `live`, `immutable` or `initial`. | A change route per field; destroy and create by `apply`. |
| DEC-47 | `apply` never removes. `destroy` is the only removing command: explicit selection by name, no cascade, and a member machine leaves its cluster first. `forget` drops records of what cannot be reached. | Removal by `apply`; staged destroy; `abandon`, `replace` and reset tokens. |
| DEC-48 | One consent mechanism: sensitive effects are accepted with the plan's acceptance id, which is bound to the context and to the native identities. `--yes` never accepts them. | Six authorization tokens; typing object names. |
| DEC-49 | `Environment` has no cluster selection lists. `CephConsumer` and `CustomPlaybook` are gone: a package does both jobs. | Keeping them. |
| DEC-50 | Secrets: seven types, an optional `generate` block, one encrypted keyring per context, values never in Git. Every credential that can be declared is a declared Secret. `secret show` is the only reveal command. Bootwright places a Secret in a cluster only through a `placeSecrets` step of a package and for the engine's Git credential. | Bootwright as a general secret distributor; special commands for rotation and for sign-on. |
| DEC-51 | `context backup` and `context restore` carry what Git and the vendors cannot give back. | A keyring export only; no backup. |
| DEC-52 | A diagnostic code is the name of its spec file and a situation, with one class. About one hundred codes. | Hundreds of codes with levels, causes and faults. |
| DEC-53 | CLI: one `get` for every kind; no `render`, `sbom`, `history`, `--until`, `--stage`, `--keep-going`, `--parallelism`. | |
| DEC-54 | A timer on the controller syncs back. `apply` and `destroy` sync first. A command that only reads never syncs. | A daemon; syncing only inside commands. |
| DEC-55 | The hand-off happens per cluster and repository. Bootwright owns the root Application, the project and the engine's Git credential; they are not in Git. | One hand-off for the whole environment. |
| DEC-56 | There is no lock on a context. A command holds the objects that it changes, and a second command reports them as busy and does not wait. One context per controller may claim a physical machine. | One changing command per context at a time. |
| DEC-57 | Ceph has one removal path: the vendor's purge of the cluster on every host. The FSID is made before the bootstrap. A cluster that never completed is destroyed and built again. | Per-device clean-up; partial reset. |
| DEC-58 | Power rules are per step. Bootwright powers off only machines that it installed. | "Stop every machine first." |
| DEC-59 | Names: `foundation`, `cluster-base`, `openshift-release`, `git-content`, `root-<repository>`. | |
| DEC-60 | Ceph resources stay typed kinds in `foundation`, changed in place. | An add-on per Ceph feature. |
| DEC-61 | TLS to a BMC has two modes: verified and unverified. Unverified is declared per machine and is a `trust` effect. | Three modes; four switches. |
| DEC-62 | A repository on the server is used when its branch equals, or is an ancestor of, the copy's branch. A diverged one refuses `apply`, and the operator chooses `git repo import` or `git repo publish --force`. | Merging; writing over without asking. |
| DEC-63 | Bootwright approves only the first install plan of an OLM operator, and only when it installs the version that Git names. | Bootwright approving upgrades. |
| DEC-64 | Bootwright writes a folder in Git only for a step that it never wrote. A folder that a person deleted is not written again; a rebuild then fails the compatibility check until Git is repaired. | Writing the folder again while a binding selects it. |
| DEC-65 | The rebuild way has no input field. | A field of the cluster as a standing value: it would be the default that DEC-21 rules out. |
| DEC-66 | The default add-ons ship inside the Bootwright build, and `install` adds them to the catalog. | The operator packing and adding each default add-on. |
| DEC-67 | A disk that Bootwright installs on or erases is named by serial number or WWN. The component that writes checks the identity before its first write. | Device paths; a check only before boot. |
| DEC-68 | A session policy selects its targets by name or by label selector. | Names only. |
| DEC-69 | A playbook of a package reaches only the hosts of its `hosts` entries and `localhost`. A package whose playbook uses `delegate_to`, `local_action` or `add_host` is refused when it is added to the catalog. | Playbooks that build their own inventory. |

## Proposed

Each entry gives the question, the options and the recommendation. The specs
follow the recommendation.

### DEC-70 Does a second `apply` keep the commits of a failed one?

- (a) Every `apply` pins the head commits and plans again from the records.
  Half-done work continues under the request that its record holds.
- (b) A failed operation keeps its commits until it completes or is given up.

Recommended: (a). It removes the frozen plan, the "continue" rules and the
need to give up an operation. It replaces one accepted line: "an operation
that continues stays on the same commits".

### DEC-71 When is the release error raised?

- (a) Only when the operation installs the cluster and its release folder in
  Git names another version than the input file. A cluster that is running
  gets a note.
- (b) On every `apply` where the two versions differ.

Recommended: (a). After the first upgrade through Git the two versions always
differ, so (b) would need the flag on every `apply`.

### DEC-72 Who applies what a KubeVirt provider needs on its host cluster?

- (a) Bootwright itself. The provider declares the capabilities it needs
  (`spec.kubevirt.requires`), and the add-on runs that deliver them join the
  bootstrap set.
- (b) The engine, from Git. Then no cluster that runs the Git server may be
  built from KubeVirt machines.

Recommended: (a). The example needs it: the hub with the Git server runs on
virtual machines of another cluster.

### DEC-73 How is an add-on run removed from a cluster that stays?

- (a) `destroy` removes all of it: it deletes the step's Application file in
  Git, lets the engine delete what it applied, runs the `undo` playbook and
  deletes the placed Secrets. It is a `data-loss` effect. Step folders stay
  in Git.
- (b) `destroy` removes only Bootwright's own part: the `undo` playbook, the
  placed Secrets, the records. A person removes the Application in Git and in
  the engine.
- (c) An add-on run cannot be removed. It is only reported.

Recommended: (a). One command for one job, in the right order, and the loss
is shown and accepted first. With (b) and (c) a person must know the reverse
order of the steps.

### DEC-74 Where do the secondary networks of a cluster go?

- (a) An add-on, `secondary-networks`, that needs `nmstate`.
- (b) A field of `OpenShiftCluster`, applied by Bootwright.

Recommended: (a). They are Kubernetes resources, so they belong in Git.

### DEC-75 What is an `Entitlement`?

- (a) The registration of RHEL machines only. The Ceph registry login and
  the licence acceptance are fields of `CephCluster`.
- (b) One kind for RHEL and Ceph.

Recommended: (a). The two have different owners and different lifetimes.

### DEC-76 How does a new version of a package reach a folder that exists?

- (a) A person brings it. The person merges the new templates into Git and
  sets `metadata.yaml` to the new version; the binding names the same
  version. While the two differ, the add-on runs are blocked.
  `catalog addon export` gives the new templates.
- (b) Bootwright replaces `common/` when nobody changed it, and refuses
  otherwise.
- (c) A folder per version.

Recommended: (a). After the hand-off only people write the content of Git,
which is what DEC-3 says. (b) is more comfortable, but Bootwright would then
compare and replace content that Git owns. (c) was rejected in DEC-13.

### DEC-77 How does a running OpenShift cluster get one more worker?

- (a) `apply` adds a declared worker with the vendor's node-image flow, and
  approves only the certificate requests of that machine. The control plane
  stays as installed.
- (b) Membership never changes after the install.

Recommended: (a).

### DEC-78 Who updates the operating system of a RHEL machine?

- (a) A machine add-on with one hop binding per update, like a Ceph upgrade.
- (b) Nobody: the operator's own tools.
- (c) Every `apply` moves the machine to the declared version.

Recommended: (a). It can be tested in a lab and repeated in a rebuild. The
default add-ons do not include it.

### DEC-79 What does Bootwright do with a machine it did not install?

- (a) It only reaches it: a declared login, add-ons on it, and it is kept at
  `destroy`. Its host name, time, registration and firewall stay the work of
  whoever provides it.
- (b) It takes over its operating system.

Recommended: (a).

### DEC-80 Which update does an install apply?

- (a) One field with `none`, `release` or `latest`. No install media pin.
- (b) Four policies and a package-manager plug-in on the machine.

Recommended: (a).

### DEC-81 Which kustomize and Helm build a step folder on the controller?

- (a) The versions that ship with the Bootwright build, with an override in
  `Environment`.
- (b) The versions that the package names.
- (c) The engine's own tools, run inside the cluster.

Recommended: (a). The aim is the same result as the engine's own build. A
difference shows as an Application that is out of sync after the hand-off.

### DEC-82 How much of the fleet works?

- (a) The kind, its checks, and fleet targets: a binding may target a fleet
  with an add-on whose target kind is `Fleet`, and the target resolves to
  the engine of the declared active hub. Bootwright imports no member and
  starts no failover.
- (b) Only the kind. A binding that targets a fleet is refused until DEC-83
  and DEC-84 are closed.

Recommended: (a). The API can then name the fleet instead of single
clusters. No default add-on targets a fleet yet, so the example binds its
fleet content to the active hub by name.

### DEC-83 Who imports a member cluster into a hub?

- (a) A person, or content in Git. Bootwright does nothing.
- (b) A package: the `ManagedCluster` goes to Git, and a playbook applies the
  hub's import manifests on a member that has no agent of a hub. A member
  that already follows a hub is never moved.
- (c) A package that places a credential of the member on the hub, for the
  vendor's automatic import.

Recommended: (a) until the package of (b) is written. (c) stores a credential
of one cluster on another.

### DEC-84 How does the fleet recover from the loss of a site?

Three questions are open, and Bootwright does none of this:

- the recovery mode between sites: the vendor's Metro-DR on the stretched
  Ceph cluster, or Regional-DR;
- the backup of the hub, with the vendor's cluster backup operator;
- where Git lives while the hub that runs it is lost. The copies on the
  controller are the source for a rebuild. A second Git server on the passive
  hub would be a further design.

Options: (a) design it in its own step, after the base of the product is
built again; (b) design it before any code.

Recommended: (a). The specs state only what Bootwright does not do.

### DEC-85 Can a context come back without a backup?

- (a) Yes, attended: `context init --from-git <url> --owner-id <id>`. Marked
  things are taken back under the acceptance id. Secret values, saved
  kubeconfigs and SSH keys must be set again.
- (b) No: only from a backup.

Recommended: (a), and a backup after every operation that created something.

### DEC-86 Who may change `foundation` on the server?

- (a) The spec states that write access means full administration and
  recommends a protected branch with review. Changes that widen trust are
  sensitive effects, so `--yes` never accepts them.
- (b) Bootwright also requires signed commits.

Recommended: (a).

### DEC-87 May public parts of a Secret be written to Git?

- (a) Yes: a CA certificate, a certificate, a public key, a user name.
- (b) No part of a Secret is ever in Git.

Recommended: (a). They are needed as values of Kubernetes resources.

### DEC-88 Are `GitOpsEngine` and `GitOpsBinding` both needed?

- (a) Keep both. They say in one place which engine applies which repository
  to which clusters, and with which first sync policy.
- (b) Derive them. The engine of a cluster is the add-on run that delivers
  `gitOpsEngine`; a repository reaches every cluster that a binding targets
  with it.

Recommended: (a). The wiring stays readable, and narrower rights per layer
(DEC-101) need it.

### DEC-89 Does Git also keep the operator catalogs of a cluster?

- (a) No more than this: each add-on's Subscription in Git names its catalog
  source, its channel and its version. An add-on that needs a fixed catalog
  keeps the catalog image in its own folder.
- (b) One more default add-on in `cluster-base` that keeps the cluster's
  catalog sources in Git as first values.

Recommended: (a).

### DEC-90 What does a cluster without an update service need in Git?

The vendor's updater accepts a version alone only when an update service
answers.

- (a) A person adds the release image and the release signatures to the
  release folder, in the commit that changes the version.
- (b) Bootwright resolves the image from the declared mirror and writes it.
- (c) Such a cluster must run the vendor's update service.

Recommended: (a). Bootwright stays out of what Git owns, and the vendor's
mirror tool already writes both files.

### DEC-91 What happens when a package has other bytes than before?

The catalog refuses other bytes under a name and version that it holds
(DEC-41). So this can happen only after an entry was deleted and added
again, or on another controller.

- (a) A note, and the operation continues. What the operator added to the
  catalog is trusted (DEC-30). Nothing in Git records the SHA-256 of a
  package.
- (b) A refusal. `metadata.yaml` in Git records the SHA-256 of the package
  that wrote the folder, and an add-on run with other bytes is blocked until
  a person changes that value.

Recommended: (a). It is the simpler rule, and it follows the wish for less
strict checks of versions and SHA-256 values. It replaces one accepted line:
"a rebuild refuses other bytes" (part of DEC-29).

### DEC-92 Which work may Bootwright place on a machine it did not install?

- (a) None beyond DEC-79. A libvirt hypervisor, a managed service and every
  Ceph host must be the controller or a Machine that Bootwright installs.
  `validate` refuses any other.
- (b) As (a), with one exception: a Ceph host that no `osd` service places
  (for example the tiebreaker of a stretched cluster) may be `provided`.
  cephadm, the vendor's tool, adds its packages and containers there. Its
  removal is `ceph orch host rm` and never erases a disk.
- (c) Any role on a `provided` Machine. Bootwright never touches its
  firewall, gives a note with the ports to open, and proves them open through
  the real endpoints.

Recommended: (b). A hypervisor or a service needs Bootwright itself to change
NetworkManager, nftables and firewalld, which DEC-79 leaves to whoever
provides the machine. A tiebreaker joins through the vendor's documented host
add and holds no data, and real sites run it on a machine at a third site
that they provide.

### DEC-93 Who fills the Registry of a disconnected environment with images?

- (a) Bootwright runs the vendor's `oc-mirror` into the managed Registry
  before the steps that need the images. The image set comes from the bound
  add-ons (the catalog, channel and version that Git names), the Ceph image
  and the release folders.
- (b) Each package lists its images, and Bootwright copies them with
  `skopeo copy`.
- (c) The operator mirrors by hand. A disconnected Registry must already hold
  every image, and a step that cannot pull fails with a clear code.

Recommended: (a). It drives the vendor's tool, which handles operator bundles
and their related images correctly. A rebuild mirrors the same set again from
Git, and the operator types no digest.

### DEC-94 Does a vSphere Machine keep the template clone?

- (a) Keep it as a second install way: a full clone of a RHEL template, with
  cloud-init guestinfo that carries the generated host keys, the lifecycle
  login, the network and the owner mark. It uses the same proof of an install
  as the RHEL installer, and never guest customization.
- (b) Drop it. Every vSphere Machine boots the RHEL installer.
- (c) A clone is treated as `provided`: Bootwright creates the virtual
  machine and then only reaches its system.

Recommended: (a). It is the fast vSphere path that operators use today, and
it drives the vendor's own mechanism. If it is declined, take (b), so that no
file keeps half a path.

### DEC-95 What binds a session policy to a context?

- (a) One policy per context. The `policy` commands take `--context`.
  `policy set` records the context id with the policy, and a policy whose
  context id differs from the context's grants nothing. A delegated command
  must name `--context`. `context delete` and `uninstall` remove the policy.
  A delegated caller may read its own grants.
- (b) One policy per controller, and each grant names the context of its
  targets.
- (c) The policy is bound by the context name only. A context that is made
  again under the same name inherits the old grants.

Recommended: (a). Grants resolve against one `foundation`, so they belong to
one context, and the context id stops a new context from inheriting old
grants. The delegate runs as root, so it must not guess a context.

### DEC-96 What happens to the old hub's fleet files when the active hub changes?

- (a) Bootwright deletes the old hub's Application files in the same commit
  that writes them under the new hub. The deletion is a sensitive effect,
  accepted with the acceptance id. It is one more case where Bootwright
  deletes a file in Git.
- (b) Bootwright writes the new files and reports the old ones. A person
  deletes them in Git, and until then both hubs apply the fleet content.
- (c) Every hub applies the fleet content, and the content checks for itself,
  through the hub's own ACM state, which hub is active.

Recommended: (a). A move of the active hub is one declared change, and one
commit keeps exactly one hub active. (b) leaves a time with two active hubs,
and (c) puts product logic into content.

### DEC-97 Who owns the GitOps engine after the hand-off, and how is it upgraded?

- (a) Bootwright. It applies the engine's package itself
  (`applyBy: bootwright`) and never writes it to Git. A new version comes
  through a new package version in the engine's binding in `foundation`, and
  Bootwright approves exactly the install plan of that version. This is a
  narrow exception to DEC-63.
- (b) Git. After the hand-off the engine's Subscription goes to Git like any
  add-on, the engine manages itself, and upgrades go through Git as DEC-22
  says.
- (c) The engine's Subscription uses automatic approval, and OLM upgrades it
  within its channel.

Recommended: (a). Git works only while the engine works, so the engine stays
declared in `foundation` and moves only on an explicit version, which a
rebuild repeats. With (b) a bad commit can break the engine that should
repair it, and (c) is not repeatable.

### DEC-98 Can a machine leave a cluster and stay?

- (a) No. A member leaves only when `destroy` removes its Machine.
- (b) Yes, for every cluster. Removing the member from the cluster's input
  and running `destroy --undeclared` on the cluster runs the leave step, and
  the Machine stays.
- (c) (b) for Ceph hosts, whose RHEL outlives the membership, and (a) for
  OpenShift nodes, whose system belongs to the cluster. One failed OSD disk
  is replaced the same way, with the vendor's `ceph orch osd rm --replace`
  as a `data-loss` effect.

Recommended: (c). The install of a Ceph host can be used again, so leaving
should not force a reinstall, and replacing one disk should not move all the
data of a host. An OpenShift node has no use outside its cluster.

### DEC-99 Where does an operator limit SSH to allowed sources on an installed machine?

- (a) An `initial` field of the install profile,
  `security.ssh.allowedSources` (CIDRs and Machine names). The Kickstart
  writes it as a firewalld rule, and the controller's own address is always
  added.
- (b) A default machine add-on that runs after the install, with an undo and
  a guard against a lockout.
- (c) A package that the operator writes.

Recommended: (a). It is a security baseline that sites use today. It is in
place before the first boot, so the machine is never exposed and no guard
against a lockout is needed. Later changes go through an add-on hop, like
operating system updates (DEC-78).

## Later

| Id | Topic |
| --- | --- |
| DEC-100 | An external Git server, and binding a repository that Bootwright does not manage. |
| DEC-101 | Narrower engine rights per layer. |
| DEC-102 | Package signatures and an isolated runner for playbooks. |
| DEC-103 | Bootwright recording the installed versions into Git on request. |
| DEC-104 | A lock file of resolved digests in `foundation`. |
| DEC-105 | The compatibility check as a merge-request check on the Git server. |
