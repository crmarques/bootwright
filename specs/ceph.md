# Managed storage lifecycle

This page owns the target runtime contract for managed Ceph, the storage
family's one implementation, which the CephCluster kind selects with
`management: managed`
([implementation selection](architecture.md#implementation-selection)). The
[storage API](api/ceph.md) owns admission and references;
[state reconciliation](state-reconciliation.md) owns operation state,
authorization, leases, continuation and removal. [M2](milestones/m2.md)
owns delivery and qualification. An accepted storage declaration does not
claim lifecycle support.

## Ownership and supported inputs

Storage owns Ceph topology, native projection, cluster identity, placement,
resources and their completion evidence. Go validates and freezes typed
provider intent, resolves the implementation, produces native inputs and
plans effects. Reconciliation orders capability blocks; Managed OS owns host
installation; Substrate owns Machine realization and physical identity;
Secrets owns confidential material. Each remote observation or effect crosses
one bounded Ansible adapter under the
[Go and Ansible boundary](architecture.md#go-and-ansible-responsibility-boundary).
Ansible invokes qualified provider mechanisms, including cephadm, without
choosing desired intent, dependencies, authorization or operation state.

The managed lifecycle consumes Storage's native projection directly without
M7's standalone renderer or operator scripts. Native inputs are frozen data;
native orchestration deploys daemons within the authorized request, while
Bootwright owns the plan, target proof and interpretation of its result.

Tested artifact and schema coordinates do not restrict the operator's
[version selection](api/ceph.md); the [coverage page](ceph-coverage.md) owns
the provider feature matrix and the tested-journey records. Each feature maps to
intent, projection, effects, readiness, access, continuation and removal gates.
Missing intent receives a deliberate API extension. Admission of other
distributions or external clusters does not select an M2 implementation.

The approved [native service target](ceph-native-api.md) uses complete
ServiceSpec documents under a closed allowlist of the service types Bootwright
realizes.
The [resource graph](ceph-resources.md) binds daemon owners and gives
imperative-only resources declarative identities. Explicit services and
native-generated children cannot duplicate ownership. Unknown service types,
incompatible fields and unsafe options refuse before registration. Native
maps do not override proved identity, versions, credentials, dependency edges
or safety policy. Arguments and custom configuration remain data, never shell
programs or Ansible templates.

Projection preserves authored native values unless an explicit API rule
normalizes them; it never silently drops a field or replaces it with a default.
Defaults affecting topology, durability, security or effects are frozen from
the selected artifacts or verified against the frozen expected value. Final
core services are explicit; omitted optional service families are absent and
bootstrap suppresses their automatic deployment. Unavoidable generated helpers
still have planned effects, images, dependencies and a derived owner.

## Selection and refusal

The selector follows the [domain template](architecture.md#implementation-selection).
A `CephCluster`'s `spec.management` selects: `managed` selects the
implementations whose block families [the plan](#plan-and-prerequisites)
freezes, and an `external` cluster selects none here. An effect-bearing Ceph
object that no bound implementation claims refuses by the
[unclaimed-object table](state-reconciliation.md#unrealizable-objects),
and the combinations the release does not support refuse as the
[unsupported combinations](ceph-coverage.md#unsupported-combinations) list.
`TestEveryExampleObjectIsClaimedOncePerFamily` holds every example to the claim.

## Single-host testing

The [explicit single-host profile](api/ceph.md#single-host-testing) is a typed
variant of the existing Ceph implementation. It freezes the opt-in with every
cluster child, host preparation and durable native ownership record. The
adapter validates the exact one-host, non-stretch scope and at least two
selected data disks before effects, passes the native bootstrap flag and
re-proves all four profile options in the configuration database. A conflicting
scope, mask or value refuses `config-drift`; it is never silently repaired.
Normal multi-host admission and disk identity/erase proofs remain unchanged.
`TestSingleHostTestClusterFreezesIntentAndDiskReplication` and the native
single-host tests cover the boundary.

## Frozen release and trust

A plan binds exact package, cephadm and tool coordinates, schema identity,
automation content and all daemon/auxiliary images by immutable digest.
Authored tags alone cannot identify execution. Resolution follows the
[supply-chain contract](security.md#cryptography-and-supply-chain); continuation
uses the frozen result and never refreshes a tag, upgrades a host implicitly or
substitutes an ambient tool. An unavailable or mismatching dependency refuses
with the required coordinate and recovery action.
The contained image profile accepts cephadm payloads up to 8 MiB and bounds
its output from that limit. A larger payload refuses `cephadm-payload-size`
with the measured byte count and limit before the host publishes the profile or
the cephadm payload. Package installation and image acquisition can precede
that check. When the executable also exceeds the artifact reader's 64 MiB
ceiling, the contained probe measures its verified file metadata without
reading its contents.

Registry and repository entitlement, transport trust, cluster SSH trust and
required publisher authenticity are explicit inputs. Registry login cannot
weaken TLS verification, and a declared Entitlement `registry.trustBundleRef`
is the only TLS anchor of that registry for image resolution and guest pulls,
and a declared `packageRepositoryTrustBundleRef` is the only TLS anchor
of the authored package repository for package acquisition, and a supplied digest does not substitute for required
publisher trust. FIPS, CephX, encryption and call-home choices retain their
independent API, trust and authorization requirements. Native tools determine
whether the selected versions can realize those choices; Bootwright does not
screen their version compatibility. A FIPS Ceph request freezes its FIPS
policy, requires a completed FIPS installation proof for every
installed host, and checks each host's kernel and inherited crypto policy
before cluster claims: exactly `1` and exactly `FIPS`, as the
[managed-OS proof](managed-os.md#fips-mode) reads them. A provided host has no
installation proof, so its host block reads the same two files over the fleet
connection before host preparation and on every apply and observation, and
records them as its `fips` host evidence, never as a Machine installation
proof; a mismatch or an unreadable file refuses `fips-not-enabled`, naming the
Machine, and the cluster block requires that evidence. A provided host's
operator may run a crypto policy that loosens `FIPS` with subpolicies, such as
`FIPS:AD-SUPPORT` on an Active Directory member, so its storage node's
`fips.subpolicies` names the ones the cluster admits, and every proof of that
host, on the host and of its evidence, also accepts `FIPS` followed by distinct
admitted names in any order. Omitting the field admits exactly `FIPS`; an
unadmitted, repeated or empty subpolicy refuses `fips-not-enabled` before
preparation, or `fips-policy` when the policy changes during a run. Bootwright
never admits a subpolicy implicitly, and an installed host's proof stays exactly
`FIPS`. Its pinned host key
must be ECDSA or RSA of at least 2048 bits. Bootwright never switches a
host's FIPS mode; FIPS mode at installation, disk encryption and patching of
a provided host stay the operator's. Under a FIPS Ceph request, an Ed25519
cluster SSH key refuses `api.value`: at plan when its Secret generates Ed25519,
the default included, and before host preparation when the bound public key is
Ed25519 (`TestFIPSPlanningFreezesPolicyAndRefusesUnsafeInputs`,
`TestFIPSImportedEd25519RefusesBeforeHostPreparation`). Synthetic route keys use ECDSA on an observed FIPS
kernel.

`spec.security.cephx.keyType` is a proof of the native outcome, never cipher
configuration, and admits only `aes256k`: CephX type 2 with a 32-byte secret,
the type the provider recommends wherever its clients support it. Omitting it
uses the selected build's own key type with no key-type proof. FIPS implies no
key type: FIPS is a host property the checks above prove. A declared type
freezes in the request; every native auth key, and every client key Bootwright
generates, must prove it before readiness or client-key publication. A
mismatch refuses `cephx-policy`, retains ownership and reports its cause
without disclosing key material or changing native cipher policy. An older
client's `aes` key is a consumer's own choice
([CephConsumer](ceph-resources.md#cephconsumer)), never a cluster-wide
policy, and only on a cluster that declares no key type: validation refuses a
consumer whose key type differs from the one its cluster declares. No FIPS service allowlist or vendor
qualification is inferred. Adapter
[version specializations](architecture.md#implementations-and-version-variation)
adapt native mechanics to capabilities read from the frozen, authenticated
artifacts; they neither screen nor approve a selection.

Bootwright acquires provider artifacts using the selected Entitlement's bound
Secret and the cluster's release/source intent. Operators import credentials;
they need not perform a separate registry login or image pre-pull. Resolution
freezes the authenticated immutable image reference before native execution,
and guest delivery uses that exact reference and original credential binding.
Ambient auth files, a cached tag and operator reports cannot replace those
proofs. The authored version and image coordinates select the artifacts;
native tools determine whether that selection can be installed and run.
Acquisition freezes the selected artifacts before their native effects, and
guest delivery uses the original binding. Bootwright does not substitute a
reviewed release or compare the selected versions for compatibility.
The [storage API](api/ceph.md) owns version selection, and
[image resolution](#image-resolution) owns the digest resolution and the
authored-digest rule.

Auxiliary images. A native service whose daemons run an image other than the
Ceph image needs an auxiliary image, named by cephadm's
`mgr/cephadm/container_image_<name>` setting. The operator authors each as
`spec.images.<name>` of the CephCluster, with `base` and `version`
under the rules of `image` ([admission](api/ceph.md)). The names form
a closed set, and each service type needs these:

| Service type | Auxiliary images |
| --- | --- |
| `alertmanager` | `container_image_alertmanager` |
| `alloy` | `container_image_alloy` |
| `grafana` | `container_image_grafana` |
| `ingress` | `container_image_haproxy` and `container_image_keepalived`; only `container_image_keepalived` with `spec.keepalive_only` |
| `loki` | `container_image_loki` |
| `mgmt-gateway` | `container_image_nginx` |
| `node-exporter` | `container_image_node_exporter` |
| `nvmeof` | `container_image_nvmeof` |
| `oauth2-proxy` | `container_image_oauth2_proxy` |
| `prometheus` | `container_image_prometheus` |
| `promtail` | `container_image_promtail` |
| `smb` | `container_image_samba` and `container_image_samba_metrics` |
| `snmp-gateway` | `container_image_snmp_gateway` |

Each authored auxiliary image sits beneath the Entitlement registry namespace,
resolves in the image block to its own linux/amd64 manifest digest under the
Ceph image's rules, the authored-digest rule included, and is frozen in the
image request and evidence. The cluster and host blocks take frozen auxiliary
digests only from that original resolution proof. A settings block
`ceph-settings-<cluster>`, planned only when the cluster freezes an auxiliary
image, a declared service derives a manager module or a CephSMBResource
names the cluster, is the single writer of these cluster-global settings: it
sets each frozen auxiliary digest with
`ceph config set mgr mgr/cephadm/container_image_<name> <image>` and enables
each derived manager module (`nfs` for a declared `nfs` service, `smb` when a
CephSMBResource names the cluster) with `ceph mgr module enable`. It writes
a setting only while the monitor configuration database holds no entry for it,
accepts an entry that holds
exactly the frozen digest in the `mgr` section, and refuses `foreign-image`
before any write for any other entry of that setting (another value, section,
mask or location), never overwriting it. Every other block only reads these
settings. The settings block follows the cluster block and, like every cluster
child, retires with the cluster. Bootwright keeps no default
auxiliary image and no table of values. A declared service or
CephSMBResource whose image is not authored, and an authored image that
nothing declared needs, refuse before operation registration (see the
[refusal table](#refusal-table)).
A native deploy that still pulls an image uses only the protected guest registry
record of the same registry authority.

IBM's public signed RPM repository does not require registry credentials.

A hosted-DVD installation lends Storage its proved original-apply media
identity and publication and the artifact server's TLS certificate; a
[subscription](ceph-subscription-dependencies.md) one, or a hosted-DVD one
its Satellite updates, lends that Satellite. Storage
uses the shared package resolver for its Ceph-owned roots; it does not acquire
RHSM registration or install another domain's prerequisites.
The resolver installs no weak dependency, so a tool the host phases run that
the provider packages only recommend is a root of its own: the container
runtime `podman`, which cephadm only recommends, is resolved at its latest
version from the host's BaseOS and AppStream sources, as `openssl`
for the pull broker is, on every Ceph host, provided ones included, and
cluster removal retains it like the other roots.
Each root key binds one signer and the repository roles its package may come
from; both the DVD tree and the Satellite layouts name their repositories by
these roles:

| Root key | Packages | Signer | Repository roles |
| --- | --- | --- | --- |
| `ceph`, `ansible`, `license`, `nfsGanesha` | `cephadm`, `ceph-common`, `cephadm-ansible`, `ibm-storage-ceph-license`, `nfs-ganesha` | IBM Ceph | `ibm-storage-ceph` |
| `broker`, `runtime`, `inherited-policy` | `openssl`, `podman`, `crypto-policies`, `crypto-policies-scripts` | Red Hat | `rhel-baseos`, `rhel-appstream` |

A root candidate, or an equal build of it, from another repository or one
whose repository's signer differs refuses `package-signature` at resolution;
a frozen decision whose root record names another signer, or whose source
lies outside its roles' repositories, refuses `package-signature` before any
payload is fetched and again when the transaction re-solves it.
Freeze repository metadata, the complete signed RPM closure, authenticated
package headers and the before/after RPM inventory in a separate durable
package decision before installation. Acquisition reads the authored
`packageRepository`, or its source default, over HTTPS without redirects
and never from another repository. `packageRepositoryProxy` independently
selects its acquisition route; omission or `direct: {}` means direct. The
selected external Proxy supplies an unauthenticated HTTP CONNECT endpoint in
`connection.httpsProxy`. Its bypass choice is resolved against the repository
origin while planning and the resulting endpoint is frozen with the package
request. This route covers metadata and payloads, while the bound hosted DVD
remains direct. Neither the process
environment nor controller, installation or subscription routes select this
connection. Proxy failure never falls back to direct access. HTTPS proxy
endpoints, authenticated proxies and a Proxy-bound trust bundle refuse at
admission; origin TLS still uses the repository trust policy. A changed route
requires a new plan and never changes an earlier frozen decision. Acquisition
verifies that repository against `packageRepositoryTrustBundleRef` alone
when it is set and
against the host trust store otherwise, and a connection the anchor does not
verify fails the package phase with a native error that names the repository
and the anchor, never a credential. No publisher key is downloaded: the
frozen request carries the OpenPGP key data of the TrustedSigners that
[`packages.ceph.signerRefs` and `packages.platform.signerRefs`](api/ceph.md#package-signers)
name for the `ceph` (IBM product) and `platform` (RHEL) roles, and
Bootwright embeds no key or fingerprint. Each repository binds one role: the IBM repository `ceph`, the
DVD or Satellite BaseOS and AppStream `platform`. Every downloaded RPM of the
closure verifies, through the DNF and RPM signature check, in a scratch RPM
database holding only its role's declared keys, any one of which may have
signed it; a role the plan needs with no declared key refuses before any key
import. Neither metadata nor RPM payloads fall back to public sources. A connection lost in transport (closed
before a response, reset, truncated, refused, timed out, ended by TLS EOF, or
without a route or a name answer yet because the network is down) is fetched
again from its first byte from the same URL, at most three attempts within the
acquisition budget, and each attempt is verified like the first; an HTTP
status, a TLS verification or protocol failure, a name that does not exist and
a size, digest or signer refusal are never retried. This is the same
classification as [image resolution's](#image-resolution). Continuation uses that decision and
refuses an unrelated inventory or changed installed payload. An explicitly
accepted IBM license authorizes only the provider's required `ACCEPT_EULA=yes`
transaction environment; missing acceptance refuses before package effects. The
provider's license record exceeds the MON's default config-key entry bound
while its store write reports success, so before acceptance the license call
raises the cluster's `mon_config_key_max_entry_size` to `LICENSE_STORE_FLOOR`
only while the persisted value is lower, never lowering it, and proves the
persisted and each quorum MON's running value within one manager wait,
refusing `not-ready` when the persisted readback stays lower or the wait
expires. A replay or an observation writes nothing once the bound holds, and
the value leaves with the cluster
([D219](milestones/backlog.md#d219)). Held by
`test_a_bound_already_at_or_above_the_floor_is_never_written_or_lowered` and
`test_a_running_mon_that_never_holds_the_bound_refuses_before_acceptance`.
The frozen closure carries the vendor preflight's packages, YAML reader and
signed Ansible and Python RPMs. Existing runtime providers keep their exact
versions. After installing the closure and before completing the decision,
the package step runs the pinned `cephadm-preflight.yml`
([B1370](milestones/m2.md#b1370)). It verifies and copies the tool, the two
collections, `ansible-playbook` and the Python runtime files against signed RPMs.
The private mount namespace binds the vendor and collection copies read-only
at their package paths. Ansible uses only those collections and empty ambient
plugin directories. Isolated Python skips site initialization and imports the
copied code. The installed OS supplies its interpreter, standard library and
native tools. Bootwright sets the launcher controls and variables the pinned
tool reads.

Under the inherited host-packages lock, the worker reads the attempt, re-proves
firewalld and managed or external SELinux, and checks the selected keys' full
fingerprints in the host's RPM keyring. It clears earlier repository residue
and records the package inventory and host settings before the run. The
namespace exposes only the run's local repository of verified RPMs. Package
manager plugins and weak dependencies are disabled. An independent watchdog
bounds the run after the worker dies. The playbook starts only with time
remaining in the package worker budget after reserving termination grace and
180 s for the readback and journal. Recovery removes the local repository.
Preflight leaves RPM key custody with the package transaction. On success,
inventory equals the frozen after inventory, added packages belong to the
closure, removals have replacements, and time service, firewall, SELinux and
registries configuration are unchanged. Any other result retains the attempt
and refuses before bootstrap. Bootstrap initializes its own container engine.
After the closure verifies in a scratch keyring, the host's RPM database gains
every declared key of each role the decision names, never a key file of the
host or a downloaded one, before the transaction checks them.
Cluster removal retains shared host packages, publisher keys and the pulled
image.

Each host-preparation block derives account, code and crypto-policy facts from
the exact immutable image pulled with the original registry binding. Its
contained probes have no network, credential mounts, inherited image
environment, hooks, automatic health checks or image volumes. Image code and
host RPM payloads are independently authenticated and bound to their frozen
artifacts; equality between different selected artifacts is not a version
compatibility gate. Installed RPM metadata agreement alone is not publisher
authentication, and an operator report cannot create a runtime authority.
The same contained image's SDK normalizes only the frozen core ServiceSpec
documents, including the code-owned protected MGR mount. These native defaults
are retained for exact stored-service comparison; Bootwright does not invent
or copy the provider's defaults. A held empty mount manifest disables Podman's
implicit host subscription copies before any probe starts.
Each probe's inspected configuration must prove the original image/user/code,
closed environment, read-only root, exact mounts, private namespaces, empty
effective/bounding capabilities and bounded resources before starting or
removing its original container. Creation flags alone supply no such proof.
The closed environment pins the hostname and its `HOSTNAME`, because Podman
adds one to a started container that sets none, so the proof before the start
and the one before removal read the same five variables. Exact mounts are the
requested read-only relabelled binds with only the propagation and `nosuid`,
`nodev`, `rbind` options Podman records beside them, and without `z` once the
start has relabelled the source. Podman's inspection reports no sysctls, so
they are the one setting proved from Podman's recorded create command, which
must name exactly the requested ones.
Image facts do not qualify the actual native SSH route or running MGR mounts.
The route probe exercises the authenticated provider SSH class inside the same
immutable image, under the host's inherited crypto policy, using only fresh
synthetic keys and loopback listeners in a private network namespace.
Correct-key forwarding must succeed; changed-key, unknown-target,
unavailable-proxy and missing-configuration cases must refuse with no direct
contact or remote effect. The host block records the result with its runtime
profile after exact container absence; an operator report cannot substitute
for it. These bounded cases do not qualify real guest forwarding policy or
running MGR restart/failover.
Probe cleanup proves each returned original container ID absent; a lost
creation reply retains uncertainty, without adopting a matching label or name.
Implementation is `ceph_host_runtime.py`, a session-free module the worker
ships.

The package phase authenticates inherited crypto-policies roots from the
frozen RHEL source and lends completed original generator/profile facts to a
descriptor-bound predefined OpenSSH-server policy alias resolver. Image
provenance never substitutes for that host-OS proof.

The host block's contained probe derives each selected SCSI SSD's complete
native device identifier through the exact image's SDK, using the host's udev
properties bound to the proved path, device number, serial, size and
nonrotational presentation; a virtio disk yields its serial form. It records
the identities before OSD realization. Later health checks compare the
complete identifiers and original OSD identities, and prove the SSD class; a
guessed serial projection or prefix-stripping comparison never proves the
device. A missing or contradicting identity record refuses.

### Image resolution

Apply resolves the authored tag or digest in a controller-local image block,
using the declared licensed Entitlement and its protected registry Secret, before any
native effect. Acquisition uses only the controller Machine's route already
frozen in its completed controller prerequisite, including its proxy bypass
rules; missing or inconsistent proof refuses before acquisition. Ambient proxy
variables and newly edited input never replace that recorded route. HTTP and
HTTPS proxies use CONNECT; an HTTPS proxy verifies against controller system
trust separately from the unchanged registry TLS anchor. A configuration-blob
delivery CONNECT targets only an address validated as public unicast under the [registry broker's delivery rule](#registry-broker), retaining the
original hostname for TLS verification, SNI and HTTP Host, without registry or
proxy credentials. Resolution authenticates the selected manifest and platform
from the declared registry origin. Its TLS verifies that origin against the
Entitlement's `registry.trustBundleRef` alone when it is set, and against the
host trust store otherwise, for the Ceph image and each auxiliary image; an
origin the anchor does not verify refuses resolution before any effect, and
the native error names the registry and the anchor. A registry or delivery
request whose connection is lost in transport (closed before a response,
reset, refused, timed out, ended by TLS EOF or truncated, or without a route or
a name answer yet because the network is down) is made again on a new
connection to the same host, at most three attempts within the resolution's
180-second budget and only while the pause fits it; the token exchange is
repeated only against the registry origin, and a delivery hop never carries a
credential. An HTTP status, a TLS verification or protocol failure, a name
that does not exist and every refusal fail at once, and exhausted attempts
refuse as one attempt would. A direct digest selects that artifact
without resolving or comparing it to a build-pinned tag. Resolution evidence
identifies the authored reference, selected digest and platform, and the cluster,
pool and client blocks depend on it. The result is frozen: continuation never
refreshes a tag or substitutes another release. Native acquisition failures
retain their cause and the requested coordinate through Bootwright's diagnostics.
The saved image-resolution output also retains that
bounded redacted projection, including a fixed transport category or validation
site when the registry returned no native error; raw exception values and
credential-bearing responses remain private.
The image block's removal takes nothing back: its apply only resolved an image
reference this context's records hold, so it locates no effect,
lists no impact and declares no action of its own, and the engine settles it
by declaration without an adapter run or the registry loan
([Removal dispositions](state-reconciliation.md#removal-dispositions)).
The guest re-proves the pulled image's platform and repository digest. The
operator supplies neither a Podman login nor a locally cached image.
Credential delivery and the original acquisition binding remain Secrets-owned.
Registry manifests and image configurations compare JSON member names as
case-sensitive decoded strings, including nested vendor metadata. Identical
decoded names at any depth, including escaped spellings of the same name,
refuse; distinct names that differ only in case remain distinct
([JSON string comparison](https://www.rfc-editor.org/rfc/rfc8259#section-8.3)).
The [canonical adapter channel](architecture.md#ansible-collection-plugins-and-results)
retains its own encoding requirements.
Signed package acquisition and the pull belong to host preparation. RHEL
installation media are a separate prerequisite.
Guest pull credentials are confined by the invocation-local
[registry broker](#registry-broker); the native client receives no real
registry credential or token.

## Plan and prerequisites

The complete dependency DAG precedes effects. Storage declares dependencies
through API identities, following the
[lifecycle port contract](architecture.md#lifecycle-ports), and freezes bounded
blocks, native inputs, target identities, impacts, authorization and exclusive
resources. Readiness is a proved block postcondition, never an ordering hint. Admission
requires each host’s resolved enrollment address, including the bootstrap
address, to equal its fleet SSH address; separate native enrollment addresses
have no qualified implementation.

One managed Ceph cluster plans in one context, because its cluster block
requires every node Machine in the same plan. One cluster is bounded by its
[run deadline](#cluster-execution-budget), not by the plan: 11 hosts, 7
stretched, beyond which planning refuses `plan.deadline-exceeded`
(`TestAClusterPastTheCeilingBoundsItsHostsUnclamped`). One context
plans at most the blocks the
[bounds table](contexts.md#storage-locking-and-publication) allows, a limit
derived from the operation area's bytes and sized for 64 managed physical
Ceph hosts in one context, in several clusters, beside the other objects of
the environment-ha template: each managed physical Ceph host costs about six
blocks (its Machine, disk discovery, physical erase, OS installation,
firewall and Ceph host), a provided host up to nine, a cluster seven plus one
per pool, filesystem, consumer and sign-on, and each object gateway eight.
That template grown to 64 such hosts plans 402 blocks, and with one 11-host
cluster more, 75 hosts, 462; it plans up to 110 hosts, and at 111 hosts it
refuses `records.plan-too-large`
before registration, naming its block count, the limit and its largest
families (`TestTheTemplateGrownToSixtyFourCephHostsPlans`). The removal of
the 110-host plan plans and fits what its apply kept
(`TestTheLargestAdmittedTemplatePlansAndFitsItsRemovalInLinearReads`).

The [storage family order](#storage-family-order) lists direct edges between
storage blocks. The [reference edges](state-reconciliation.md#reference-edges)
catalog lists the requirements each storage family emits. Selected ordering
and request contracts follow.

- Verified Machine and managed-OS completion, declared host networks, name and
  time services, trusted remote access, package and registry access, and
  container/runtime and host prerequisites precede bootstrap. A managed
  [host SELinux](managed-os.md#host-selinux) block precedes its Machine's Ceph
  host block, and each frozen host carries the Machine's resolved SELinux
  management in its `selinux` member, `managed` or `external`, which the
  [SELinux proof](ceph-native-api.md#hosts-placement-and-crush) names in its
  refusal.
- Bootstrap identity and seed readiness precede cluster host enrollment;
  per-host preparation precedes its service and OSD effects. Enrollment and
  required MON/MGR placement precede final membership, quorum and topology
  readiness. Seed readiness alone never proves the completed cluster ready.
- Ceph host preparation needs each physical peer's `host-present/<machine>`
  provision from the peer's substrate claim. A provided peer reached over SSH
  provides presence through its hardware claim
  (`TestACephHostNeedsItsPeersHostPresent`). Preparation also waits for each
  physical peer's Bootwright OS installation, including any erase policy the
  installation holds, before needing the peer powered on. Every host's original apply
  dependency evidence retains the physical presence proofs its worker reads
  (`TestACephHostsApplyProvedHoldsEveryPhysicalPeerPresence`).
- OSD inventory, CRUSH topology and any stretch activation precede the placement
  policies and pools that rely on them. Placement and pool protection are
  checked against proved live capacity as well as declared capacity.
- Pools precede their filesystems; filesystem/MDS or object storage prerequisites
  precede their NFS exports; gateways precede their ingress endpoints. An export
  for a downstream consumer waits for all resources and material it describes.
- Every child block of a cluster (its settings block, its service-unit blocks,
  object gateways and their zone pool blocks, placement policies, pools,
  clients, RBD images, filesystems, subvolumes, NFS exports and SMB resources)
  depends directly on the cluster block, and a client follows the CephPool it
  selects.
- A service-unit block `ceph-service-<cluster>-<type>[-<id>]` (Kind
  CephCluster, claims per [removal and concurrency](#claims-and-throttle)) applies the native documents of
  one unit type (for NFS, one `nfs` service with the ingress that fronts it)
  and depends on the cluster block, its image provision, the settings block
  when one is planned, and any blocks its type names; its deadline is fixed per
  type and does not grow with the host count, except the `nvmeof` unit's, which
  [NVMe-oF subsystems](#nvme-of-subsystems) derives from its placement. For monitoring, every declared `prometheus`, `alertmanager`,
  `grafana`, `node-exporter`, `ceph-exporter`, `snmp-gateway`, `loki`,
  `alloy` and `promtail` service forms one `ceph-service-<cluster>-monitoring` block, whose deadline is apply
  2280 s, observe 720 s, destroy 1380 s; its singleton documents carry no
  `service_id`. The unit request carries each grafana and snmp-gateway
  credential binding only as a Secret reference (`service.bindings`), lent as
  a protected file on apply alone; the core request never carries one. The
  block lists as impacts, after its description, that Grafana grants anonymous
  viewer access unless `anonymous_access` is `false`, that monitoring
  endpoints are unauthenticated without a management gateway, and that
  cephadm enables the prometheus manager module, whose exporter listens on
  port 9283 of every MGR host, for a declared prometheus service. The
  management gateway and every keepalive-only ingress whose
  `backend_service` is `mgmt-gateway` form one
  `ceph-service-<cluster>-mgmt-gateway` block: the ingress document comes
  first in native-name order, the singleton `mgmt-gateway` document carries no
  `service_id`, and both write `virtual_ip` in its canonical address form. The
  block never carries an `oauth2-proxy`: a [CephSignOn](#management-sign-on)
  realizes it in its own block, and a frozen gateway request holding an
  oauth2-proxy document refuses `ceph.other-build` ("the management gateway of
  CephCluster <cluster> froze an oauth2-proxy, which this build realizes as a
  CephSignOn"; destroy it with the build that applied it, then apply with this
  build). `enable_auth` is admitted either way and frozen as authored. The block also depends
  on `ceph-service-<cluster>-monitoring` when that block exists, and its
  deadline is apply 3600 s, observe 1380 s, destroy 1380 s, each apply and observation holding one native
  call for its monitoring logins. Its request also carries the cluster's
  effective [`managementGateway.fqdn`](api/ceph.md#cephcluster) as
  `service.endpoint`, when there is one, and as `service.monitoring` the
  sorted declared subset of `alertmanager`, `grafana` and `prometheus`, which
  the gateway serves under `/<service>/`; no other unit carries either. Its bindings are Secret references
  (`service.bindings`) lent as protected files: the gateway's certificate to
  every operation and its private key to apply only. Without the gateway's TLS binding the block lists the impact "cephadm
  signs the management gateway's TLS certificate; the readiness proof reports
  its SHA-256". Its
  evidence may carry an `endpoint` member whose lowercase SHA-256 is present
  exactly when the endpoint answered, and readiness needs that answer; of the
  other units only a sign-on's carries one (its enforcement proof). Only a
  sign-on's unit may report the `sso` member `"oauth2"`. Before a fresh apply registers, the bound certificate
  must name the frozen `service.endpoint` when one is declared. For a
  `virtual_ip` with no endpoint name, the certificate must name the IP
  address. Without a virtual IP, it must also name every host of its placement.
  The apply names the Secret in its refusal and keeps certificate bytes private.
  A certificate that does
  not name the frozen `service.endpoint`, including one a storage domain
  derived, refuses with the remedy to reissue it with that name as a DNS entry
  (or a matching wildcard), or to author a `managementGateway.fqdn` the
  certificate already holds. The readiness proof
  connects to the virtual IP or the hosts. With a virtual IP and an endpoint
  name, both the readiness and sign-on proofs dial the IP and use that name
  for TLS and HTTP.
  For RBD mirroring, a declared `rbd-mirror` service forms one
  `ceph-service-<cluster>-rbd-mirror` block whose one singleton document
  carries no `service_id` or `spec`; its daemons run the Ceph image, so it
  needs no auxiliary image, and its deadline is apply 2280 s, observe 720 s,
  destroy 1380 s.
  Every CephCluster plans one derived `ceph-service-<cluster>-crash` block,
  whether or not it declares a service: its one singleton `crash` document
  carries no `service_id`, `spec` or `networks` and places every cluster host
  in name order; it runs the Ceph image, needs no auxiliary image, depends on
  the cluster and image blocks, and its deadline is apply 2280 s, observe 720 s, destroy 1380 s. It is ready when every placed host
  runs one crash daemon on the frozen Ceph image. It retires with its cluster;
  removing it alone is [B491](milestones/m2.md#b491)'s.
- A gateway block `ceph-gateway-<gateway>` (Kind CephObjectGateway,
  exclusive `ceph-rgw/<cluster>`) executes its gateway's realm, zone group, zone,
  zone placement and rgw service on the bootstrap host. It depends on the
  cluster and image blocks, on each of its derived zone pool blocks by ID and,
  when an ingress fronts its rgw service, on the settings block, and on each
  declared placement CephPool through that pool; its deadline
  is fixed (apply 4260 s, observe 720 s, destroy 1380 s) and does not grow with
  the host count.
- An object user block `ceph-object-user-<user>` (Kind CephObjectUser,
  [unclaimed](#claims-and-throttle)) realizes one CephObjectUser on the bootstrap
  host. It depends on the cluster and image blocks by ID and on its
  CephObjectGateway through that object; its deadline is fixed (apply
  2280 s, observe 1380 s, destroy 1380 s) and does not grow with the host
  count.
- An object bucket block `ceph-object-bucket-<bucket>` (Kind
  CephObjectBucket, [unclaimed](#claims-and-throttle)) realizes one
  CephObjectBucket on the bootstrap host. It depends on the cluster and
  image blocks by ID and on its owner CephObjectUser through that object;
  its deadline is fixed (apply 2280 s, observe 1380 s, destroy 1380 s) and
  does not grow with the host count.
- An NFS export block `ceph-nfs-export-<export>` (Kind CephNFSExport,
  exclusive `ceph-rgw/<cluster>` when RGW-backed) realizes one CephNFSExport on the bootstrap
  host. It depends on the cluster and image blocks and on its NFS service-unit
  block `ceph-service-<cluster>-nfs-<serviceID>` by ID, and on its backing
  CephFilesystem, CephSubvolume or CephObjectUser through that
  object; its deadline is
  fixed (apply 2280 s, observe 720 s, destroy 1380 s) and does not grow with
  the host count.
- An SMB block `ceph-smb-<object>` (Kind CephSMBResource, implementation
  `storage-ceph-smb-v1`, [unclaimed](#claims-and-throttle)) realizes one
  CephSMBResource. It depends on the cluster, image and settings blocks by
  ID; a cluster requires its `resourceRefs` members, a share its SMB cluster
  and its CephFilesystem or CephSubvolume, so auth resources precede
  their cluster and a share follows its cluster and backing. Its deadline is
  fixed (apply 2040 s, a share 3600 s; observe 720 s, a share 1380 s).

The libvirt Machine blocks of a selection with managed Ceph pass the
[capacity admission](substrates.md#capacity-admission) gate like any others.

Storage preflight reports future Machines whose managed OS installation has
not started as pending without remote guest probes. Installed or provided OS
guests require actual prerequisite observations before readiness is proved.
A provided stretch tiebreaker is read as Ceph reaches it: as the cluster SSH
user with the fleet key against its pinned host key, never with its operator
`auth` arm or the operator's SSH options, and never when it pins no host key
([stretch topology](#stretch-topology)). A fleet connection that is not
established reports one `host.access` row naming the fleet key Secret to
authorize, its user and the pinned host key Secret. On any host whose key a
`knownHostsRef` pins, a `host.trust` refusal names that Secret rather than
`machine trust`.
A host identity, kernel, OS, time, privilege or DNS probe whose command runs
and exits nonzero fails its check; only a read that does not complete, the
SSH session included, leaves it unknown. So
`host.dns` fails when the host's resolver does not know its declared name.
cephadm writes some peers into a daemon's configuration by host name
([peers addressed by name](../.agents/knowledge/ibm-ceph-monitoring.md#peers-addressed-by-host-name)),
so on each host whose resolved placement runs `mgmt-gateway`,
`alertmanager`, `grafana`, `prometheus`, `loki`, `alloy` or `promtail`, and
on each MGR placement host of a cluster that declares one of them, a
`host.peer-names` check proves that every node's native hostname resolves
there; it fails naming the host, its services and each unresolved name.
A package that host preparation installs, the container runtime included,
is not a prerequisite, so preflight neither probes nor reports it.

Storage accepts any selected time source that answers
([time service readiness](infrastructure-services.md#managed-network-services))
and requires no proof of its upstream synchronization; Ceph's own `MON_CLOCK_SKEW` health check, which
the readiness set below does not tolerate, reports MON clocks that disagree.

Provider-specific ordering forbids cycles: a storage dependency edge that
closes one refuses planning. Storage installs no other domain's prerequisite;
preflight names each unmet prerequisite and its owner.

Topology placement binds nodes to proved Machines, which are Ceph nodes because
the topology names them ([hardware and substrate](api/machines.md#hardware-and-substrate),
[admission](api/ceph.md#complete-graph-invariants)), and to declared sites. Native cluster size and role counts are the native tools' to
judge ([release qualification](ceph-coverage.md#release-qualification));
acceptance-profile sizes impose no additional restriction. Native stretch mode
requires the complete two-data-site topology and an independent
third-site monitor-only tiebreaker, which [stretch topology](#stretch-topology)
owns. [Stretch services and front doors](#stretch-services-and-front-doors)
owns its service and endpoint restrictions, and
[B488](milestones/m2.md#b488) its failure and recovery acceptance.

A compiled graph resolves every reference field, so the plan looks up only
derived native service names, and each lookup that misses refuses by name
before any effect rather than as an unsupported capability. Every request of a
cluster refuses with `api.reference` when one of its `ingress` services names a
`spec.backend_service` that is not one declared service of the cluster. A
service-unit request refuses with `api.invariant` when the
`nvmeof.<service_id>` name that an `nvmeof` service's `service_id` derives is
not one declared service, and a filesystem request when the
`mds.<filesystem>` name its `spec.mdsServiceRef` names is not.

Each host preparation block depends by ID on its cluster's image block, whose
resolved digest its frozen request pulls, and, when any host of the cluster is
physical, on its physical-retirement block, so that retirement's verification
follows the release of every host's preparation; the Machine requirements are
the [reference edges](state-reconciliation.md#reference-edges) list. Each [host preparation](#bootstrap-identity-and-continuation) block freezes
[presentation groups](cli/output.md#multi-machine-presentation) of its
Machine, one per step it runs in this order as its own native call resuming
from the journals: `install-packages`, `pull-ceph-image`, one group per pull
batch of the host's auxiliary images, `prove-runtime`, `prove-route` and
`identify-devices`. A host pre-pulls an auxiliary image when the placement
of a declared service needing it (per the
[auxiliary image table](#frozen-release-and-trust)) can schedule a daemon
there: the topology nodes its `hosts`, `label` or `host_pattern` selects,
whatever its `count`, so a daemon cephadm moves to another candidate after a
host failure still finds its image already pulled through the broker. When a
needing service's candidates cannot be derived exactly (its placement does not
resolve to declared nodes) or the image serves a CephSMBResource (`samba`,
`samba_metrics`), every host pre-pulls it. The host request freezes these
images as batches; a batch's pulls run at once, each with its own broker,
scratch and journal records, and its call returns once every pull has,
raising the first refusal in name order. A deadline cannot leave an
unregistered worker behind, and native pulls retain the caller's original
signal mask. The images worker's deadline signal
comes 40 s before its supervisor stops it, so a batch it interrupts cancels
every pull, which stops its process and leaves its broker, and returns the
timeout while the worker still runs; a call under 180 s, which can start no
pull, keeps its whole budget. A batch holds up to three of the host's auxiliary images
in name order, every batch but the last holds three, and its group is
`pull-` followed by their closed cephadm names (`_` written `-`), such as
`pull-alertmanager-grafana-node-exporter`, described as `pull
container_image_alertmanager, container_image_grafana and
container_image_node_exporter by digest together`, so the running row names
every image then downloading; at most five batches keep a block within its 32
groups. Only the pulls run under the longer host launcher, and together within
its 4285 s, which the host request freezes as `imagesSeconds` and the role, the
module and the launcher's remote ceiling read there: each pull call receives
what the previous ones left of that budget and refuses `image-pull` once it
is spent. The host block's apply deadline is
the packages call's 1980 s, that budget with the last pull call's 60 s
transport slack, the four later 660 s calls, and 10 s for each role step's own
start-up and reports, counted for the largest pull plan (eleven steps with
five batches), 9075 s in all. The runtime profile runs under the
ordinary native ceiling and refuses a digest of the host's pulls that they
did not record. A final read proves the package decision the first step
reported and publishes the evidence, and a step a resumed attempt already
proved settles as soon as its journal proves it again. A release freezes no
group.

### Refusal table

Each row is one refusal of the Ceph capability, and
`TestCephRefusalTableMatchesUnsupported` holds its `Unsupported` to it before
operation registration and secret custody. Its reason and remedy are the
refusal's reason and remediation. A row's Path cell names the CephCluster; the
capability refuses it and every CephPlacementPolicy, CephPool and CephClient whose
`clusterRef` names it, each with the same row. [Unsupported combinations](ceph-coverage.md#unsupported-combinations)
links each matrix combination that this table refuses.

| Refusal | Path | Reason | Remedy |
| --- | --- | --- | --- |
| Incomplete or unsafe Ceph coordinates or transport | a CephCluster declaring an empty `release`, `packageVersion`, `cephadm.ansible.packageVersion` or `image.version`, an empty `image.base`, or a `cephadm.clusterSSH.transport` other than `verifiedTunnel` in an effective state that admission did not refuse (an omitted transport normalizes to `verifiedTunnel`, and `validate` refuses `native`) | `the selected Ceph coordinates or cluster SSH transport are incomplete or unsafe` | `declare bounded version strings, an image repository and verifiedTunnel transport; native transport is refused and host-key verification cannot be disabled` |
| A native service whose auxiliary image is not selected | a CephCluster declaring in `services` a service whose type needs an auxiliary image (an `alertmanager`, `alloy`, `grafana`, `ingress`, `loki`, `mgmt-gateway`, `node-exporter`, `nvmeof`, `oauth2-proxy`, `prometheus`, `promtail`, `smb` or `snmp-gateway` service) that `images` does not set; `<service>` is the first such service's qualified name in name order, `<family>` its `service_type`, `<name>` the first image it needs in name order that `images` does not set (only `keepalived` for an `ingress` with `spec.keepalive_only`) and `<cluster>` the CephCluster | `the <family> service <service> needs cephadm's container_image_<name>, and spec.images.<name> is not set; Bootwright keeps no default` | `set spec.images.<name> of CephCluster <cluster> to an image beneath its Entitlement registry, or remove <service> from its spec.services, together with its spec.serviceBindings entries` |
| CephSMBResource objects whose samba images are not selected | a CephCluster that a CephSMBResource of any resource type names in its `clusterRef` while `images` does not set both `samba` and `samba_metrics`, and that the native-service row does not refuse; `<smb>` is the first such CephSMBResource in name order, `<name>` is `samba` unless `images` sets it, else `samba_metrics`, and `<cluster>` the CephCluster | `CephSMBResource <smb> needs cephadm's container_image_<name>, and spec.images.<name> is not set; Bootwright keeps no default` | `set spec.images.<name> of CephCluster <cluster> to an image beneath its Entitlement registry, or remove every CephSMBResource whose spec.clusterRef is <cluster> from the selected Environment` |
| A CephSignOn whose oauth2-proxy image is not selected | a CephCluster that a CephSignOn names in its `clusterRef` while `images` does not set `oauth2_proxy`, and that neither the native-service nor the CephSMBResource row refuses; `<signon>` is the first such CephSignOn in name order and `<cluster>` the CephCluster | `CephSignOn <signon> needs cephadm's container_image_oauth2_proxy, and spec.images.oauth2_proxy of CephCluster <cluster> is not set; Bootwright keeps no default` | `set spec.images.oauth2_proxy of CephCluster <cluster> to an image beneath its Entitlement registry; on an installed cluster that is an input change: take back what this context owns with bootwright destroy --context <context>, then apply` |
| An auxiliary image that no declared service needs | a CephCluster setting `images.<name>` for an image that no service in `services` and no CephSMBResource naming it needs (per the auxiliary image table, with `samba` and `samba_metrics` for a CephSMBResource and `oauth2_proxy` for a declared `mgmt-gateway`) and that neither the native-service nor the CephSMBResource row refuses; `<name>` is the first such name in name order and `<cluster>` the CephCluster | `spec.images.<name> is set, but no declared service or CephSMBResource of CephCluster <cluster> needs cephadm's container_image_<name>` | `remove spec.images.<name> from CephCluster <cluster>` |
| A distribution that core Ceph does not realize | a CephCluster whose `distribution` selects the `oss` or `redhat` arm, an omitted `distribution` included, because omission selects `oss` ([distribution](api/ceph.md#cephcluster)) | `core Ceph realizes only the IBM Storage Ceph distribution` | `select spec.distribution.ibm` |

The [`clusterSSH.transport` field rule](api/ceph.md) states what omission
selects and that `validate` refuses `native`, so the transport part of this
row holds only as a guard behind admission.

## Storage family order

Each row lists direct prerequisites between storage blocks. The [reference edges](state-reconciliation.md#reference-edges)
hold prerequisites owned by other domains. A removal inverts the apply edges.
`TestTheStorageFamilyOrderTableMatchesTheFrozenGraphBothWays` compares the rows
with the frozen planning corpus and a monitored NFS ingress plan.

| Block | Waits for | Why | Condition |
| --- | --- | --- | --- |
| `client` | `cluster`, `filesystem`, `image`, `pool`, `subvolume` | Bind client capabilities to the proved cluster and ready targets. | Target edges follow the client references. |
| `cluster` | `host`, `image` | Bootstrap from prepared hosts using the resolved image. | Every prepared host of the cluster. |
| `consumer` | `cluster`, `filesystem`, `gateway`, `gateway zone pool`, `image`, `monitoring unit`, `pool` | Mint credentials for the selected resources and publish their connection details. | Gateway and zone pools follow the gateway reference. Monitoring is required when declared. |
| `crash unit` | `cluster`, `image`, `settings` | Apply crash services with the cluster's native configuration. | The settings step is required when planned. |
| `filesystem` | `cluster`, `image`, `pool` | Realize the filesystem over its ready metadata and data pools. | Each pool the filesystem names. |
| `gateway zone pool` | `cluster`, `image` | Realize the backing pool in the gateway's cluster. | Each pool that the gateway derives. |
| `gateway` | `cluster`, `gateway zone pool`, `image`, `monitoring unit`, `pool`, `settings` | Realize RGW over its ready zone pools and apply the ingress template. | Pool edges follow the zone placement. A fronted gateway needs the monitoring override when declared, and settings when its ingress uses auxiliary images. |
| `host` | `image`, `physical-retirement` | Prepare the host against the resolved images and physical retirement policy. | Physical retirement is required when the cluster has physical hosts. |
| `image` | none | Resolve the selected image and auxiliary images before host preparation. | Every managed cluster's image selection. |
| `mgmt-gateway unit` | `cluster`, `image`, `monitoring unit`, `settings` | Start the management gateway with the declared monitoring services and native settings. | The monitoring and settings steps are required when planned. |
| `monitoring unit` | `cluster`, `image`, `settings` | Apply the cluster's monitoring templates and native documents. | The settings step is required when planned. |
| `nfs unit` | `cluster`, `image`, `monitoring unit`, `settings` | Start the NFS service with its native settings and ingress template. | Settings are required when planned. A fronted NFS service needs the monitoring override when declared. |
| `nfs-export` | `cluster`, `filesystem`, `image`, `nfs unit`, `object-user`, `subvolume` | Export a ready backing resource through the selected NFS service. | The backing reference selects a filesystem, subvolume or object user. |
| `nvmeof unit` | `cluster`, `image`, `pool`, `settings` | Start the NVMe-oF service with its configuration pool and native settings. | The settings step is required when planned. |
| `nvmeof` | `cluster`, `image`, `nvmeof unit`, `rbd` | Publish namespaces on the gateway using the selected RBD images. | Each RBD image named by a namespace. |
| `object-bucket` | `cluster`, `image`, `object-user` | Create the bucket only after its owner is ready. | The bucket's owner reference. |
| `object-user` | `cluster`, `gateway`, `gateway zone pool`, `image` | Create the user against the realized gateway and its zone. | The user selects the gateway. |
| `physical-retirement` | none | Record the physical retirement policy before it can govern an erase. | A cluster with physical Machines. |
| `policy` | `cluster` | Check placement against the proved cluster's live inventory. | Each selected placement policy. |
| `pool` | `cluster`, `image`, `policy` | Create the pool under the cluster's declared placement. | The policy step is required when the pool names it. |
| `rbd-mirror unit` | `cluster`, `image` | Start the mirroring service on the proved cluster. | Each declared mirroring unit. |
| `rbd` | `cluster`, `image`, `pool` | Create the image in a ready pool. | The metadata pool and any separate data pool. |
| `replication` | `cluster`, `image`, `pool`, `rbd`, `rbd-mirror unit` | Configure mirroring across two proved clusters and their ready pools and images. | The secondary cluster supplies the mirroring unit. |
| `settings` | `cluster`, `image` | Apply configuration to the proved cluster using its resolved image. | The cluster derives a settings step. |
| `signon` | `cluster`, `image`, `mgmt-gateway unit`, `settings` | Attach sign-on to the ready management gateway. | The settings step is required when planned. |
| `smb` | `cluster`, `filesystem`, `image`, `settings`, `smb`, `subvolume` | Configure a service or share over the requested backing and SMB resources. | The resource references select its backing and sibling SMB resources. |
| `subvolume` | `cluster`, `filesystem`, `image` | Create the subvolume in the ready filesystem. | The subvolume's filesystem reference. |

## Stretch topology

A `topology.stretch` cluster is native
[stretch mode](https://docs.ceph.com/en/tentacle/rados/operations/stretch-mode/):
two data sites hold two replicas each and a third site holds only a
tiebreaker MON. [Admission](api/ceph.md#complete-graph-invariants) proves the
topology; this section owns what the plan derives and realizes (D196).

- **Failure domain and host location.** `failureDomain` is a native default
  CRUSH bucket type above `host`. Each data-site host is placed under its
  site's bucket of that type: a node's `location` names only that key, its
  value is the node's site, and an omitted `location` is derived from the
  site. The tiebreaker holds no OSD and has no host location. Outside stretch
  a host `location` refuses.
- **The tiebreaker.** It runs a MON alone: it is never the bootstrap node, and
  an authored service other than `mon` whose resolved placement includes it
  refuses; the derived per-host crash collector still runs there
  ([B686](milestones/m2.md#b686)). It may be a provided Machine
  (`os.provided: {}`), the only place a provided Machine joins a Ceph
  cluster. A provided tiebreaker is reached over the fleet connection with
  the [fleet key](api/environment.md#remote-machine-access-and-install-defaults),
  which its Machine never names, because that key is effect material and a
  Machine access key an access credential (D204). Its `access.ssh` names the
  cluster SSH user and a `knownHostsRef` pinning the one host key every Ceph
  connection verifies; its `auth` arm serves operator sessions only. The
  operator authorizes the fleet key's public half (`bootwright secret show
  --part public-key`) for that user on the host. With [managed enrollment](api/machines.md#managed-lifecycle-enrollment),
  `access.lifecycle.user` supplies the required cluster SSH user and enrollment
  authorizes the fleet public key before the Ceph host block. Storage preflight reads its
  prerequisites over the same fleet connection
  ([plan and prerequisites](#plan-and-prerequisites)), and the host block's
  first fleet call proves it again: a `transport` failure there names the
  Machine, the fleet key Secret, the user and the pinned host key beside the
  retained evidence to inspect. A tiebreaker without that user or pin, or with no fleet
  key declared, refuses at plan. Fresh apply proves the bound pin for its
  exact endpoint, including the full public key and applicable FIPS key
  constraints, before registration. It holds no device and no erase claim, needs
  no Machine block, and takes its OS dependency packages as
  [selection and request](ceph-subscription-dependencies.md#selection-and-request)
  states; a hosted tree that cannot serve the host's release fails the native
  package resolution. Its FIPS proof is
  [observed](#frozen-release-and-trust).
- **Networks.** `networks.publicCIDRs` may list several CIDRs, rendered as
  one comma-separated `public_network`; every MON host's address lies inside
  one of them, because cephadm places a MON only on such a host
  ([MON service](https://docs.ceph.com/en/tentacle/cephadm/services/mon/)).
  The sites talk over routed IP, so their hosts need no shared subnet; only
  an ingress's hosts do
  ([complete-graph invariants](api/ceph.md#complete-graph-invariants)).
- **Pools and placement.** The cluster owns one CRUSH rule, `ruleName`, in
  IBM's single-`take` form: `take default`, `choose firstn 0 type
  <failureDomain>`, `chooseleaf firstn 2 type host`
  ([IBM stretch mode](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=storage-stretch-mode)).
  Every pool of the cluster, service-created pools included, uses that rule
  with `size: 4` and `minSize: 2`; an authored other pair refuses, and so do
  erasure-coded pools and device-class rules. A CephPlacementPolicy of a
  stretch cluster refuses at validation and at plan, and so does a CephPool
  `placementPolicyRef`, each remedy saying that the stretch rule applies.
- **Activation.** Declarative where native specs exist: each data host's
  enrollment spec carries the `location` `{<failureDomain>: <site>, root:
  default}`, as IBM's bootstrap specification places a site bucket under
  the root the rule takes, and the MON spec carries a `crush_locations`
  entry `<failureDomain>=<site>` for every MON host, the tiebreaker's at its
  own site, all derived from the topology; an authored MON `spec` other than
  exactly those entries refuses at plan. Activation starts once the cluster
  is ready in every other respect (every MON in quorum, every OSD up),
  because `mon enable_stretch_mode` needs every MON's location, and runs in
  two bootstrap-host calls, `stretch_locate` and `stretch_enable`, through
  five ordered stages. Each stage writes an attempt record before its first
  native command and a completion record only after its readback shows its
  postcondition:
  - `located`: `osd crush tree` shows each data host's bucket under its
    site's failure-domain bucket under `default`, no bucket for the
    tiebreaker or its site, and `mon dump` shows the MON count, the
    tiebreaker's MON, a MON at each data site and each MON's location. A
    host's bucket is the one its OSDs join, named after its short hostname,
    because an OSD's CRUSH location names the short name and starts directly
    under `default`, while the enrollment spec's `location` places only a
    bucket of the registered hostname, which holds no OSD when that name is
    fully qualified. A data host's bucket, when absent or directly under
    `default`, is created or moved with `osd crush add-bucket <short name>
    host root=default <failureDomain>=<site>` or `osd crush move <short name>
    root=default <failureDomain>=<site>`, and a MON without a location takes
    `mon set_location <mon> <failureDomain>=<site>`, because cephadm sets no
    location on a MON it already deployed
    ([MON service](https://docs.ceph.com/en/tentacle/cephadm/services/mon/));
    any other misplacement refuses `stretch-location`.
  - `rule-present`: IBM's procedure (`osd getcrushmap`, `crushtool -d`, the
    rule appended with the next free rule ID, `crushtool -c`) compiled offline
    in the frozen image, then `osd setcrushmap -i - <crush_version>` guarded
    by the CRUSH version `osd dump` reported before the map was read and
    reports again after the compile (else `not-ready` before the attempt),
    read back from `osd crush rule dump`
    ([IBM CRUSH map for stretch mode](https://www.ibm.com/docs/en/SSEG27_9.9.1/administration/config-crush-map-stretch-mode.html)).
    A rule of that name without this operation's attempt refuses
    `stretch-rule`.
  - `election-connectivity`: `mon set election_strategy connectivity`, read
    from `mon dump`; a strategy already set to connectivity is recorded
    without a command.
  - `stretch-enabled`: `mon enable_stretch_mode <tiebreaker MON>
    <ruleName> <failureDomain>`, read from the stretch fields of `mon dump`
    and `osd dump`; stretch mode already enabled without this operation's
    attempt refuses `stretch-foreign`. Before its attempt record the stage
    proves what the command needs: exactly the two data-site buckets of the
    failure domain (else `stretch-location`), equal and positive CRUSH
    weights of those buckets as `osd crush dump` holds them (else
    `stretch-weight`; Bootwright never reweights an OSD) and every pool
    replicated at the default protection (else `stretch-pools`).
  - `verified`: every pool `osd dump` lists is on the rule at size 4 and
    min_size 2, otherwise `stretch-pools`.

  A stage's readback after its commands polls at most five times, 2 s
  apart, since a command can return before every map it changes commits.
  A stage whose attempt record exists without its completion record is read
  back: its postcondition completes it, and its absence refuses
  `stretch-interrupted` without repeating the command; a completed stage
  that no longer holds refuses `stretch-drift`. Only the manager's `.mgr`
  pool, which bootstrap creates at the default protection, exists before
  activation, which `enable_stretch_mode` moves to the rule; every other
  pool, a CephPool's, a gateway's zone pool or a service's own, is created
  by a later block, after the cluster block's readiness. A CephPool and a
  zone pool of a stretch cluster are created on the stretch rule at 4/2, and
  the PG budget counts them on it. Size 4 needs at least four OSD-bearing hosts
  declared, and fewer refuse `api.invariant`
  (`TestAStretchPoolOfSizeFourNeedsFourOSDBearingHosts`).
- **Frozen intent.** Stretch is day-1 intent of the frozen cluster request:
  adding or removing `topology.stretch`, changing its tiebreaker, failure
  domain or rule, or a host's site refuses `stretch-intent` against the
  ownership and bootstrap-scope records the cluster was created with, before
  any other proof, its remedy retiring the whole cluster, and `mon
  disable_stretch_mode` is never run as an inverse.
- **Readiness and observation.** The cluster evidence carries a `stretch`
  member, the last journaled stage and whether stretch mode is enabled as
  this request enabled it. Readiness requires the `verified` stage and every
  stage's postcondition observed again; observation reports the member, and
  `bootwright diff --observe` reports a cluster whose observed stretch state
  lacks a stage or no longer holds one as partial realization. A pool off
  the rule or protection keeps the cluster partial, whoever created it; the
  [qualified services](#stretch-services-and-front-doors) create none.
  Every block's frozen cluster scope carries the stretch block, so host,
  SMB, consumer and replication blocks prove the same bootstrap scope.

Not yet met: the JSON keys the stretch stages read that no cited page fixes are
unverified against the selected build ([stretch native
facts](../.agents/knowledge/ceph-stretch-native-facts.md)); tracked as
[B488](milestones/m2.md#b488).

Not yet met: an interrupted stretch stage has no forward exit short of
retiring the whole cluster; tracked as [B920](milestones/m2.md#b920).

### Stretch services and front doors

A stretch cluster realizes the services its storage consumers need (D203):
MON, MGR, OSD, the derived crash collector, MDS for CephFS, RGW with its
front doors, and the [CephConsumer](ceph-resources.md#cephconsumer) export.
Other services keep their ordinary admission and claim no site-loss
behaviour. NVMe-oF refuses, because IBM requires at least four Ceph nodes per
data site
([NVMe-oF in stretch](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=cluster-configuring-nvme-in-stretch)),
and so do an NFS service, a CephNFSExport and a CephSMBResource, whose
stretch behaviour has no qualified profile.

- **Placement.** Services keep native placement (`hosts`, `label`,
  `host_pattern`, `count`, `count_per_host`); a service's sites are those of
  its resolved hosts, so no site field exists. An `mgr`, `mds` or `rgw`
  service's resolved hosts exclude the tiebreaker and include a host at each
  data site, and a `count` set without `count_per_host` exceeds its hosts at
  either data site, so every choice cephadm can make places a daemon at
  each.
- **Pools.** A qualified service creates no pool off the stretch rule:
  `.mgr` moves at `stretch-enabled`, a filesystem's pools are CephPools, and
  a gateway's zone pools are created on the rule. `.rgw.root`, which any
  radosgw-admin call would create on the default rule, is created by the
  gateway that claims it, after its claim and before any radosgw-admin call,
  with `osd pool create .rgw.root 32 32 replicated --rule <ruleName>
  --autoscale_mode on --yes-i-really-mean-it`, then size 4 and min_size 2 and
  the `rgw` application; unconfirmed, the monitor creates no dot-prefixed
  pool yet answers success
  (`test_a_stretch_gateway_creates_the_rgw_root_on_the_stretch_rule_before_radosgw_admin`). A claimed `.rgw.root` on another
  rule refuses `stretch-pools`, and the gateway's readiness requires it on
  the rule at 4/2.
- **Front doors.** An `rgw` service is reached directly, through one ingress
  over both data sites, or through one ingress per data site. Directly, a
  daemon runs on every placed host and the endpoint FQDN resolves to every
  rgw host's public address at both sites, for an operator-owned load
  balancer or DNS or a declared DNSServer's records
  ([attached gateway DNS](ceph-resources.md#attached-gateway-dns)). One
  ingress over both sites places hosts at each data site and runs keepalived
  on every one, so it takes no `count` other than its host count, and its one
  `virtual_ip` moves to the surviving site; every placed host holds an address
  in that virtual IP's own subnet, whatever `virtual_interface_networks` says,
  so the public network is one layer 2 stretched across the sites, and the
  endpoint resolves to that virtual IP. On an inter-site partition both sides may hold the
  address until the link heals, while Ceph serves only the side that keeps
  quorum with the tiebreaker. Per site, each ingress is placed only at its own
  data site with its own `virtual_ip`, both carry the same `frontend_port`,
  `ssl` and bound certificate Secret, and the endpoint resolves to both
  virtual IPs. A single ingress whose hosts stand at one data site refuses,
  as does an ingress spanning both sites beside another ingress of the same
  service, because a front door at one site is lost with it.
- **Readiness.** The gateway is ready when its placement count of rgw
  daemons runs on the frozen image, at both data sites, each answering on its
  frontend port, and, behind ingresses, each ingress's haproxy and keepalived
  daemons run and each virtual IP answers, over TLS with the bound leaf.
  Client I/O through each site during a site loss is
  [B488](milestones/m2.md#b488)'s operator evidence.
- **Consumer export.** The export of a stretch cluster carries every MON,
  the tiebreaker's included, every manager host at both sites and the
  gateway's endpoint addresses. Data Foundation external mode against a
  stretched cluster is owner-run acceptance under B488; Bootwright records no
  compatibility rule for it (D163).

Not yet met: NVMe-oF has no stretch profile of at least four nodes per data
site; tracked as [B935](milestones/m2.md#b935).

Not yet met: NFS and SMB have no stretch profiles; tracked as
[B936](milestones/m2.md#b936).

Not yet met: observability and management services claim no site-loss
placement on a stretch cluster; tracked as [B937](milestones/m2.md#b937).

## Bootstrap identity and continuation

A cluster receives one stable FSID UUID, durably bound to its context, the apply
that creates it and its frozen bootstrap request before the first remote
effect. Its identity never derives from the context or object name alone:
recreating a name cannot address a previous cluster. Continuation, observation
and removal use the recorded FSID and the same proved Machines. Plan previews
stay pure and deterministic. A lost response never allocates a replacement;
unknown or contradictory identity records refuse before another bootstrap.

Before bootstrap, positive absence is proved on the exact target. Where a
cluster already exists, FSID, immutable provider identity, context ownership,
bootstrap target and relevant frozen configuration must agree. A matching name
or FSID alone does not prove ownership. An existing foreign cluster, replacement
host or ambiguous partial bootstrap refuses without adoption or cleanup.

Per-host preparation precedes bootstrap and enrollment. One block per host,
exclusive to that host and concurrent across hosts, journals four phases under
owned markers scoped by owner, FSID and host:

1. Package installation from the frozen package decision, keeping the
   inherited crypto-policy proof.
2. A pull of the frozen image digest and of each frozen auxiliary digest
   [it may run](#plan-and-prerequisites), each through its own
   invocation-local broker admitting only that repository and digest, with a
   protected authfile, a signature policy limited to that repository and at
   most three attempts per preparation run. A pull
   counts once local inspection proves the digest and the linux/amd64
   platform. Retained attempt records serve crash diagnosis and recovery.
   Scratch cleanup preserves validated durable records and refuses unvalidated
   names in their reserved namespace, unknown matching files, symlinks or
   foreign-owned directories. Incomplete scratch under the original owned
   temporary namespace remains recoverable. Those records do not consume a
   later apply's retry budget while the image is still absent: that apply
   makes its own three attempts. Bootstrap then skips cephadm's own pull
   (`--skip-pull`) and runs the image this phase proved, so no guest pull
   reaches the registry outside the broker.
3. A runtime profile from a contained probe of the image: the ceph account,
   crypto policy, SELinux label and cephadm bytes, bound to the authenticated
   frozen image. Host RPM payloads retain their independent authenticity and
   integrity proof without a package/image compatibility comparison.
4. A route probe of the provider's native SSH class inside the image.

[Frozen release and trust](#frozen-release-and-trust) owns the probe
and route requirements.

The cluster block depends on every host block, re-proves the recorded profile
against the inspected image, and refuses a missing or contradicting one. Between
the tunnel mount and enrollment it publishes and proves the exact cephadm bytes
in the cache. Host preparation retains packages and the image as shared host
state. The owned per-FSID host runtime tree under
`/var/lib/bootwright/ceph-host/<fsid>` (profile, route, payload, device
identities, pull journals, and the ephemeral broker material a killed pull can
leave) and the `ceph-packages/<fsid>` package journal are retained too; they
hold no credential. The [registry broker](#registry-broker) owns guest pulls.

Each bootstrap, enrollment, service and resource attempt observes first; the
[interruption table](#interruptions-and-their-exits) states the cluster's
partial-completion evidence and safe retry, and
[Resources, readiness and access](#resources-readiness-and-access) states each
resource's. Complete
owned state is unchanged; other owned differences converge only through
qualified transitions.
Command success alone proves neither ownership nor readiness.

A repeat that finds a fence attempted but not completed settles by its class in
`ceph_native.FENCES`: observe-complete (bootstrap, Call Home acceptance) goes
on only from the observed effect, else refuses `partial-cluster`;
reissue-idempotent (Call Home initialization and the four cephadm SSH settings)
repeats the effect once under the guard
[bootstrap and enrollment fences](ceph-native-api.md#bootstrap-and-enrollment-fences)
states; retry-after-proved-absent (Call Home route, enrollment, license,
service documents) repeats once a read proves the effect absent. Each repeat
runs inside the block's [remote run lease](security.md#process-boundary), so a worker of
an earlier attempt that still runs refuses it with `runner.remote-run-active`
instead of racing it.

Bootstrap runs as the cluster's one longer native call, under its own launcher
and worker budget, because cephadm restarts the manager several times before it
returns; the cluster block's deadline counts that call and both readiness
waits. cephadm writes its configuration file under the caller's umask, so
capture proves both bootstrap outputs root's own single-link files closed to
writes by others and makes them private before recording their identities;
observation never changes them. Every admin client (`ceph`, `rbd`, `rados`,
`radosgw-admin`) runs on those retained outputs and names its monitors with
`-m`: the seed `monIP`, then the canonical public-network IP of each host the
MON service places, by name. It overrides the retained file's seed-only
`mon_host` without rewriting it, so one MON outage with quorum held leaves
administration available. Each call also passes
`--auth_client_required=cephx`, as the file sets no client authentication and
the client default admits `none`, so only a MON completing CephX with the
retained admin keyring answers. The initial manager redeploy waits, bounded
and inside its worker budget, for the MON to report an available manager whose
orchestrator answers, and only then proves that manager's mounts and
configuration. The seed proof reads its orchestrator, and a mounted seed's
proof its cephadm SSH configuration, through the same bounded repeat, in an
observation too. Orchestrator reads, and the idempotent IBM enable-call-home
and accept-license declarations, repeat on any `native-command`,
`native-timeout` or `native-output` failure, whatever its cause, until the
manager wait ends; every wait of one phase ends by that phase's 480 s horizon,
and a command started before it keeps its own bound. Per-host enrollment
and label attempts and per-service apply attempts, including each document of
a service-unit block, retain exact intent before effects and exact completion
after native readback. A lost reply settles from
the same host/service identity; drift refuses. Native ServiceSpec defaults come
from the selected image's SDK and are frozen before effects.
An orchestrator service description is not by itself a stored specification:
native discovery can describe a bootstrap daemon through an inferred unmanaged
service. Only the exact owned bootstrap MON/MGR projection may be treated as
the absence of a stored specification, after full native descriptions prove
that distinction and current bootstrap, daemon and transport proofs agree.
A stored unmanaged specification receives the ordinary ownership checks.
Every observed service is checked before a new service effect. The inferred
projection never supplies desired placement or completion: normal frozen
service intent precedes apply, and exact readback precedes completion. Unknown
description shapes, foreign specifications and completed-service drift refuse.
OSD services use deterministic per-host children with the proved virtio or
QEMU SCSI serial aliases. Immediately before submission each host proves empty devices or exact
owned partial OSD/LV UUID and membership; raw path reuse cannot widen the write
target. Read-only device observation publishes no custody records. Pool setters
retain setting intent/completion, settle from the same numeric pool ID and
refuse `pool-drift` without writing when a completed setting
[drifted](state-reconciliation.md#comparing-desired-and-real-state).
An incomplete RBD init may repeat only the bounded native idempotent init of
that exact owned pool; an application flag alone proves no completed init.

Cancellation, lost response, unavailable evidence and contradictory native
state follow [unknown-effect recovery](state-reconciliation.md#converging-an-effect).
Unsupported
changes refuse with the object, observed difference and safe next action.

A host or cluster block that refuses publishes a
[`refused` record](architecture.md#the-adapter-result-protocol) in place of
completion. Its reason is only a closed token the block's caller gives a
diagnostic and remedy; a native or package worker's refusal is named by the
token its endpoint raised, and a package helper's own failure by the package
phase it failed in: resolution, signature or transaction. A connection to a
selected artifact lost in transport after its bounded attempts is instead
`package-acquisition`, whose coordinate names only that artifact:
`RPM <name>-[<epoch>:]<version>-<release>.<arch>`,
`repository metadata <repository id>` or `installation tree metadata`, never a
source URL; TLS verification, HTTP status, a name that does not exist, size,
digest and signer failures keep their phase. Its detail names that
token and the code site that refused, or an exception type and site, never a
value; an SSH crypto-policy refusal's detail is instead the host name and the
key type, both public. A token the block gives no remedy is published as `unknown`, or
`remote-refusal` from a native worker, with the token in the detail, so no
refusal reaches the operator without its reason. A refusal inside the package
worker whose token is outside that worker's closed set is published as
`packages`, with the original token in the detail. Selected native acquisition
and execution failures additionally carry the bounded redacted `nativeError`
projection defined by the adapter protocol, so the diagnostic retains the
requested coordinate and useful native cause without reflecting raw output.
A helper failing before its diagnostic validator initializes keeps its
type and code site and omits native error metadata.

The coordinate may end with the ids of the
[version specializations](architecture.md#implementations-and-version-variation)
applied in that run; within its bound, that suffix is truncated before the
image and package part. The same ids appear in the block's evidence: the Ceph
core and ceph-host evidence carry an optional `specializations` member naming,
sorted, the specializations the native phases of the execution that wrote it
applied, absent when none applied. The member holds 1 to 32 ids, strictly
ascending, each a lower-case hyphenated identifier of at most 64 bytes, and any
other shape refuses the evidence
(`TestEvidenceSpecializationsMemberIsOptionalAndClosed`). The member is informational: no effect,
ownership, readiness or identity decision reads it, and it enters no intent or
digest. [Named refusal outcomes](#named-refusal-outcomes) states how a refusal
ends the attempt.

### Cluster execution budget

The CephCluster's cluster block, the verifiedTunnel apply that bootstraps,
enrolls and deploys the cluster, covers every host count in
`spec.topology.nodes` that the selected native tools accept (D130), within
the deadline bound below. The [host floor](api/ceph.md#host-floor) bounds the
count from below. The deadline below is the only host bound: no fixed host count is added to it.
Every Ceph block that runs an adapter is held to the engine's
[run deadline](state-reconciliation.md#run-deadlines) rule: its capability
offers each planned block's bound, derived from its frozen request, and the
engine refuses a plan whose bound is past `lifecycle.MaxDeadline` with
`plan.deadline-exceeded`, before operation registration and secret custody.
A host count whose cluster deadline passes the run ceiling is such a plan: the
refusal names the cluster block, its deadline, its hosts at one 660 s native
call each, and the ceiling. Nothing is clamped, and Ceph adds no host bound of
its own.

The cluster block's deadline is at least the sum of the ceilings of the longest
call sequence its run can make: every 660 s native call, the 1860 s bootstrap
call and both 900 s readiness waits, plus 60 s. The run ceiling therefore never
ends a run that every per-call bound admits, and in particular never after the
first services call, the point from which an interrupted apply refuses
`partial-cluster`. The worst case is computed from the frozen request alone:
its `budgets` and its hosts. Every Ceph request freezes the seconds its
deadline derives from as `budgets`: the 660 s native call, the 1860 s
bootstrap call, the 900 s readiness wait and the 60 s margin, and, for the
cluster scope that host blocks carry, the host package, role-step, phase and
guest-boot seconds and the administrator login seconds. An export freezes its
apply and run seconds and an image resolution its run seconds. The run passes
the deadline of the same bound the plan admitted, so plan and run cannot
disagree. The adapter reads none of these members; its per-call bounds stay
its own.

The per-host calls of one step run as one round: prerequisites, devices, tunnel
preflight, claim, authorization, cache on the hosts other than the bootstrap
host, devices after enrollment, host device identities, and OSD preparation.
Every host's call of a round is in flight together, each with its own private
scratch directory; the transport proves its SSH crypto policy and known-hosts
preflight once, before the first round. A round ends when every call of it has
returned. A refusal in any call ends the run after its round with the first
refusal in host order, and no later round starts. The bootstrap host's cache
call stays a round of its own before the other hosts' cache round. OSD
preparation is one round over every host that carries an OSD service, because
its intent record covers every device of the host. Each call keeps its own
records exactly as the serial order does, so an interruption leaves the same
per-host stages.

Enrollment and an OSD service's per-host children are the two phases whose
native work grows with the host count inside one call. An OSD service submits
its per-host children to cephadm as one multi-document `ceph orch apply -i`
after writing every child's attempt record, then reads them back once and
writes the completion records; its call then issues one readback, one apply and
one readback whatever the host count, as a single-host service does, and leaves
daemon creation to the readiness wait. Enrollment cannot show the same bound:
its fixed proofs include a manager wait that may run to its 480 s horizon,
leaving 160 s of the 640 s worker budget, less than one 60 s command per host
document at six hosts plus a readback. Each enrollment call therefore admits
hosts in host order only while its remaining worker budget covers 60 s per
admitted host document plus the batch's readback. It writes the admitted hosts'
attempt records, submits their documents in one multi-document
`ceph orch apply -i` whose ceiling is 60 s per document, reads them back once
and writes their completion records. This post-apply readback makes one 60 s
command; a failed readback continues through the next apply, without repeating
a proved enrollment. The controller calls enrollment again
while hosts remain, at most once per host. A call that finds at least one
request host not yet enrolled, and whose remaining worker budget admits none of
them, refuses before any host attempt or native effect with the named token
`enrollment-budget`, coded `ceph.enrollment-budget`;
the bootstrap host stays `enrolling` and every other host `prepared`, which the
next apply continues. A call that finds every request host enrolled admits
none and completes after readback; on a
continuing apply that call is its first enrollment call, so it does not raise
the fresh apply's count of n enrollment calls. A separate license call then
re-proves every host's enrollment completion before checking or accepting the
provider license. Its native records and manager retries have their own 640 s
worker budget and 660 s transport bound: their variable command count cannot
be reserved as a fixed tail of a host enrollment batch. The services phase
never stops between its first daemon-deploying
apply and readiness except on a native failure.

#### Deadline calculations

The cluster block's apply deadline is
(10 rounds + 5 single calls + n enrollment calls + 1 services call) × 660 s +
1860 s + 2 × 900 s + 60 s, where n is the host count. The ten rounds are the
nine above with the bootstrap host's cache round; the five single calls are
the bootstrap state, tunnel configuration, tunnel mount, license and dashboard
calls. The services call validates every mon, mgr, osd and mds specification
and its original attempt, submits the pending documents together through the
native multi-document apply, and proves their readback. A lost response retains
each service's attempt identity; continuation never adopts a foreign service.
Physical hosts may therefore select their distinct devices in separate
OSD specifications without multiplying bounded remote calls.
A stretch cluster's deadline adds its two activation calls and one more
readiness wait, the one before activation: 2 × 660 s + 900 s. Seven stretch
hosts, the reference profile, need 21120 s, the most the ceiling fits, and
eight would need 21780 s; past seven, planning refuses a stretch cluster with
`plan.deadline-exceeded`.
Three hosts need 19 calls and 16260 s; six hosts need 22 calls and 18240 s,
including P1's physical shape with twelve host-specific OSD specifications;
seven need 23 calls and 18900 s; eleven need 27 calls and 21540 s, the most
the 21600 s ceiling fits, and twelve would need 22200 s. The services call's
documents do not enter the formula, so a host-specific OSD specification per
selected disk keeps it. Neither does a host's device count: each per-host call
proves, binds or prepares all of its host's selected disks, so more disks lengthen
calls, not the call sequence. The runner uses the full derived deadline for
the cluster and its size-dependent native calls. Per-call budgets, input
bounds and readiness proofs still apply.

The budget changes no `partial-cluster` refusal. Observation, destruction,
child blocks, host blocks and service units keep their deadlines; the ones that
grow with the host count n take n + 3 calls to observe the cluster, n + 2 to
destroy it and 2n + 3 to apply a block other than the cluster: 9, 8 and 15
calls at six hosts, and 14, 13 and 25 (9300 s, 8640 s and 16560 s) at eleven.
A CephFilesystem's apply adds one call per data pool and subvolume group to
its 2n + 3 and an extra readiness wait when it declares a group. A
CephNVMeoFSubsystem derives its deadline from its native work for the
gateways, namespaces, listeners and hosts it declares.
Every enrollment call admits at least one host within its worker budget, so n
calls enroll n hosts at any count. The services call submits at most the 128
specifications the worker admits, and at eleven hosts P1's physical shape with
three host-specific OSD specifications per host submits 35. Past 128 MON, MGR,
OSD and MDS services, which one specification per disk passes from nine
physical hosts of fifteen disks, planning refuses, coded
`ceph.unsupported-service`, with reason
`CephCluster <cluster> declares <services> MON, MGR, OSD and MDS services, past the 128 one services call submits`
and remedy
`list a host's disks in one OSD service of CephCluster <cluster> instead of one service per disk`.
With one OSD service per host, eleven hosts of fifteen disks plan, and their
frozen request, ready evidence, host evidence and physical retirement policy
stay inside their bounds. At eleven hosts the
frozen request and the ready cluster evidence stay well inside the 256 KiB
request and 60 KiB evidence bounds, and the physical retirement policy admits
the same host count as the cluster.

## Interruptions and their exits

Each readiness wait counts 900 s ([OSD creation wait](#osd-creation-wait)).
A readiness timeout after service submission preserves the open OSD intent
and records the block `unknown` ([named refusal outcomes](#named-refusal-outcomes)).
The next apply may prove a ready cluster and record completion.

| An apply that stops | The next apply |
| --- | --- |
| before the bootstrap call | continues each host from its `unclaimed`, `claimed` or `prepared` stage |
| inside bootstrap, tunnel configuration or tunnel mount, leaving the exact one-monitor, one-manager seed | continues from the seed stages of the [verified transport](ceph-native-api.md#verified-native-orchestration-transport) |
| inside bootstrap after its attempt record, leaving no seed or only part of it | refuses `partial-cluster` |
| inside enrollment, devices, host device identities or OSD preparation, before any non-bootstrap host carries a daemon | continues from `enrolling`, every other host `prepared` |
| after a non-bootstrap host is past `prepared`, with the cluster observed ready | passes, every host's stage complete |
| after a non-bootstrap host is past `prepared`, with the cluster observed not ready and no open OSD intent | continues from `enrolling` when every such host is enrolled by its receipts ([enrollment continuation](ceph-native-api.md#enrollment-continuation)), else refuses `partial-cluster` |
| after the cluster was recorded complete, with the cluster observed not ready | stays `complete` and only waits for readiness: no creation step runs again |
| inside OSD creation, leaving a native intent open and a cluster still unready | refuses `osd-window-open` before another preparation or submission |
| while a worker of the interrupted run still runs on a host | refuses `runner.remote-run-active`, and its observation reads the block in flight, never partial ([remote run leases](security.md#process-boundary)) |

The first apply whose postcondition reads the cluster ready records its
completion receipt, `bootstrap~completed`, holding the recovery scope, after
enrollment and every OSD service's completion record. From then on the
bootstrap state reads `complete` however readiness reads, a receipt of
another scope refuses `ownership`, and the services call refuses `ownership`:
OSD preparation's data-disk and DB or WAL clears and the orphan purges never
run again against a cluster that held data. An apply of such a cluster that
reads it unready reads it partial and waits for it.

The next apply raises `partial-cluster`, the stop `ceph.partial-cluster`, from
the host stages and bootstrap records it reads again and the cluster it
observes again, never from a stored stop. Its observation proves nothing either, so the cluster step stays
`unknown`, and its exits are these:

- Wait: when cephadm was still converging the services, apply again once it
  has finished; an apply that then observes the cluster ready with every host
  stage complete passes. A bootstrap attempt record, a partial seed or a host
  stage that never completes refuses again on every apply, so waiting clears
  only the convergence case.
- The whole destroy, which retires the cluster with its hosts
  ([removal](#removal-and-concurrency)), then a fresh apply. On
  Bootwright-owned virtual hosts `machine stop` precedes it. On physical
  hosts the only retirement is the erase-backed
  [physical retirement](#devices-and-destructive-ownership), which needs each
  Machine's original erase policy to cover every selected data, DB and WAL
  disk.
- Context deletion with orphan acknowledgement
  ([context deletion](contexts.md#permanent-deletion)), which abandons the
  hosts, their daemons, the claimed disks and their data.

A staged destroy that keeps the hosts ([a never-used cluster on kept
hosts](#a-never-used-cluster-on-kept-hosts)) admits only a `failed` or
`pending` cluster step, so it refuses this `unknown` one.

Not yet met: a cluster that refuses `partial-cluster` has no exit that keeps
its hosts, and an interrupted physical deployment whose Machines lack the
original erase policy has no retirement exit short of orphan-acknowledged
context deletion; tracked as [B659](milestones/m2.md#b659).

## OSD creation wait

cephadm creates the OSDs after the services call one host after another, so
the time grows with the OSD count and can pass 900 s. The cluster apply's first
readiness wait, the one before stretch activation or else its postcondition's,
therefore goes on past its own 900 s while cephadm visibly creates OSDs: while
the never-booted OSDs its observations name (`unbooted@osd.<id>.<osd fsid>`)
changed within the last 300 s; they are the never-booted OSDs the
[creation window](#osd-creation-windows) attributes, since every other
one refuses. Its latest end is the run's end less every call
and wait that may still follow it at its ceiling: for a stretch cluster the
two activation calls, the final wait, the dashboard call and the wait after
it, 3 × 660 s + 2 × 900 s; otherwise the dashboard call and its wait,
660 s + 900 s. The Ceph capability states the cluster apply's run deadline to
the adapter beside its material, in whole seconds; the run's end is that
deadline counted from the module's start, less 120 s for the playbook around
the module. The wait thus uses only time earlier calls left unspent, and the
deadline formula is unchanged. A cluster whose never-booted OSDs stop changing
keeps the 900 s bound, at most 300 s longer, and every other readiness wait
stays 900 s; a wait that ends refuses as its readiness timeout, naming what
blocks.

## Registry broker

Bootwright owns the broker's registry protocol for invocation-local
image pulls. The broker can confine upstream credentials to the frozen
authority and keep a delegated delivery URL private. The native client
receives only the local identity needed to use the broker.

Guest pull credentials enter only the invocation-local
registry broker over protected stdin. Podman receives an empty authfile and
an ephemeral mutual-TLS identity; upstream entitlement and bearer credentials
remain broker-owned. Authentication, token exchanges and manifest reads connect
only to the frozen registry authority. Every upstream connection, the delivery
hop included, verifies TLS against the Entitlement's `registry.trustBundleRef`
alone when it is set (no host trust store, default path or environment
override), and against the host trust store otherwise; one anchor serves the
Ceph image and every auxiliary image. A connection that does not verify fails
the pull, and its native error names the registry authority and the anchor,
never a credential, token or delivery location. A frozen
[`registryProxy`](api/ceph.md#cephcluster) tunnels each upstream connection
through HTTP CONNECT before TLS; the connection resolves only the proxy, apart
from the delivery hop's validation below, and no ambient route is read. A connection that does not open fails the pull, and its native error
names the registry authority or "its blob delivery endpoint", the route and a
fixed reason;
foreign token realms and manifest redirects refuse. The broker admits only
bounded reads within its one frozen repository; one broker serves each member
of the frozen image set, and a reference outside the set refuses before any
connection. Local clients without the invocation
certificate cannot use it, and a proxy bypass carries no entitlement or bearer
credential. The native client receives an empty signature-lookaside
configuration; trust stays the frozen digest and the signature policy.

For an admitted blob GET or HEAD, the verified registry may delegate delivery
through one redirect response (301, 302, 303, 307 or 308). The broker follows that one hop internally;
it never sends the Location to the native client. The destination must be
HTTPS on port 443, without userinfo or a fragment. Every resolved address must
be public unicast; a private, reserved, mixed, scoped, IPv4-mapped or IPv6
tunneling answer refuses the complete result. Connections use only those validated
numeric addresses, or a tunnel to the validated hostname through the proxy,
and verify TLS against that hostname with the same anchor. Through a
`registryProxy`, the broker still resolves and validates the redirect hostname
before it opens the tunnel; the proxy resolves the name itself, so the address
check does not bind the address the proxy dials, and TLS against the hostname
with the anchor is the remaining guarantee.
Redirect URLs, including signed queries, remain invocation-local private data.
Delivery requests contain no registry authorization, cookie, proxy credential
or Referer. A delivery authentication challenge or further redirect refuses
without another authentication exchange or hop. Delivery response metadata is
normalized and error bodies are not published, so it cannot echo a private URL
into the native client's output. The native client still verifies blobs against
the frozen manifest's digests; a redirect never substitutes an artifact.
Registry resolution follows the same single delivery hop, under the same rules,
when it reads a configuration blob.

Delivery shares the existing concurrency, byte and operation deadlines. DNS
runs in a bounded, isolated subprocess of the existing host interpreter,
receiving only the validated hostname through stdin and returning bounded
numeric addresses. Each lookup has at most five seconds plus the existing
one-second process cleanup allowance. Shutdown refuses admission after DNS and
at connection registration; already admitted connection attempts remain bounded
by the existing join deadline.
Listener, upstream sockets, resolver children and workers finish before the
private invocation directory is removed.

## Native pull route

The manager starts its own pulls on the hosts, outside the broker: license
acceptance and image information run `cephadm pull`, and a deploy pulls a
missing image. With a frozen `registryProxy`, each host's authorization
publishes, before its registry credential, a podman engine drop-in in
`/etc/containers/containers.conf.d` named for the cluster's FSID and owner. It
sets `HTTPS_PROXY` and `HTTP_PROXY` to the endpoint rebuilt from the frozen
proxy's parsed parts, and `[containers] http_proxy = false`, so containers
receive no proxy variable. podman applies an engine variable only when its
process lacks it, and a broker pull sets the same names, so the broker's route
stands. The file is root's, its directory writable by root alone, and its
record is durable before it; a name no record binds, other bytes, a link or a
direct route with a record refuses `registry-ownership`. Every registry proof
proves it, and a tiebreaker or retained-root removal removes it as part of the
cluster's footprint. A direct route publishes none. The host apply plan
names this host-wide Podman default. Other root Podman invocations may use
the engine environment defaults, and the setting changes the container
proxy-variable forwarding default. Authorization and proof refuse a competing
Bootwright Ceph route, including on a host with a direct selection.

### Native pull route table

Cephadm's own deployments use the manager's native registry login on
each host. Its retained login is a separate credential handoff from the
invocation-local broker. The custody records in this section govern the
retained login's refresh and removal.

A deploy pulls a missing image with the login in each host's retained
`/etc/ceph/podman-auth.json`. Each block whose apply makes cephadm deploy a
daemon writes the login its run bound into that file on every host of its
request, in one parallel round before its first listed phase, as the
[access-credential rebind](state-reconciliation.md#access-credential-rebind)
states. The table is `NATIVE_PULL_PHASES` in `ceph_core.py`;
`test_every_native_deploy_runs_in_a_phase_of_the_native_pull_route_table`
holds every deploying native call to a row of it.

| Block | Phases that can pull | What pulls | Refresh round |
| --- | --- | --- | --- |
| CephCluster | `cache`, `enroll`, `license`, `osd_prepare`, `services`, `stretch_locate`, `stretch_enable` | `cephadm pull` for license acceptance; host enrollment and every declared service's deploy | after the authorization round; before stretch activation when the cluster is already bootstrapped |
| service unit, CephSignOn | `unit`, `signon_resume_unit` | the unit's `orch apply` deploy | after the preparation proof and ingress firewall check |
| CephObjectGateway | `gateway_service` | the RGW and ingress `orch apply` deploy | after the preparation proof and ingress firewall check |
| CephObjectGateway authentication update | `gateway_update`, `gateway_redeploy` | service re-application or daemon redeploy | before either effect; the update observation lends no registry login |
| CephSMBResource | `smb_apply` | the SMB manager's samba deploy | before `smb_apply`, on every host of the cluster scope |

No other block refreshes: pools, policies, clients, RBD images, filesystems,
subvolumes, settings, NFS exports, NVMe-oF subsystems, object users and
buckets, replication and every observation and removal deploy no daemon; a
host block's pulls go through the [registry broker](#registry-broker) with its own
login. A dashboard MGR redeploy restarts a daemon in place with the image its
host holds, and a monitoring login update re-applies an unchanged Grafana
placement, so neither pulls. Each block that refreshes lends the registry login
on apply alone, and only that member, never the cluster key, to its refresh
round; an SMB or sign-on request freezes the cluster's `registryRef` and its
preparation refuses `ceph.proof-mismatch` when the cluster's creation proof
names another.

Every read and write of the retained file and its custody records on a host
holds one host lock per cluster, `ceph-registry-<digest>.lock` under
`/run/bootwright`, named from the cluster's owner and FSID digest, so
concurrent blocks of one cluster never interleave a rotation. A block that
waits past 60 seconds for it refuses `registry-busy`
(`ceph.not-ready`); applying again repeats the refresh, which the rotation
already made rewrites nothing.

This file custody is a justified exception, recorded in
[D309](milestones/backlog.md#d309), to letting cephadm do what it offers.
cephadm's own registry login stores the password in the manager's
configuration store (`mgr/cephadm/registry_credentials`), readable by any
cluster administrator, and runs `podman login -p <password>` on every host,
putting the password in each host's process arguments. Bootwright therefore
writes the root-only authfile itself, and a stored native registry credential
refuses.

## Call Home route

IBM's `call_home_agent` manager module sends each scheduled and
unsolicited-request report only through its `proxy` option
(`mgr/call_home_agent/proxy`), passed explicitly to each request, and reads
no host or container route; a host that reaches the internet only through a
proxy otherwise raises `CHA_ERROR_SENDING_REPORT` on every report. With
enabled Call Home and a frozen
[`callHomeProxy`](api/ceph.md#cephcluster), tunnel configuration, after the
Call Home acceptance, writes the route fence
(`tunnel-config-attempt-call_home_proxy.json`), then runs
`config set mgr mgr/call_home_agent/proxy <endpoint>` and reads the option
back from the MON configuration database before its completion record
(`tunnel-config-complete-call_home_proxy.json`). The module rereads its
options on each configuration change, so no restart follows. A lost reply
settles by readback; an attempt whose option is still absent sets it once
more with the same value. With a direct route the step sets nothing and
proves the option absent or empty. The option must be one `mgr`-section
entry without mask or location; any other value, scope or entry, a value
present before the fence, or an option gone after completion refuses
`call-home-drift`. Every observation of declared enabled Call Home proves the
option again. Bootwright leaves the module's `target` at its native default.
The proxy endpoint carries no secret.

## Named refusal outcomes

A named refusal of a Ceph block ends the attempt with its entry's code. An
entry is one token of the refusal map of the block that raised it, and that map
owns the token with its code, reason and remedy; the certainty column of the
[stop catalog](cli/stops.md) gives each code's certainty. The maps in
`internal/storage/ceph` are `adapterRefusals`, `loginRefusals` and
`consumerRefusals` (cluster adapter, login rotation and consumer), `hostRefusals`
with `packageRefusals`, `sshPolicyRefusals`, `serialDeviceRefusals` and
`rootDeviceRefusals` (host block), `osdDeviceRefusals`, `stretchRefusals`,
`imageRefusals`, `smbRefusals`, `replicationRefusals` and the map in
`tiebreaker_removal.go`. An entry whose stop's certainty is
`diagnostics.CertaintyUnproved` leaves the block's attempt outcome unknown, so
the next apply observes that block first and resolves it from the observed
evidence, a host block through its preparation evidence. Every other entry
leaves the attempt failed. A censored failure that names no refusal stays the
generic adapter failure, failing the attempt. A token that no map holds, such
as `registry-ownership`, is published as `unknown` with the token in the detail
under the [refusal publication rule](#bootstrap-identity-and-continuation),
held by `TestAnUnnamedRefusalTokenReachesTheOperatorInTheUnknownDetail`.

A `native-command`, `native-timeout` or `native-output` failure of a native
command carries the redacted `nativeError` projection, whose coordinate names
the command by its label in the runner's native command table
(`NATIVE_COMMANDS` in `ceph_native.py`): the program's basename and the
command's declared leading words, never an argument, image or secret. A
command no entry declares is labelled by its program's basename alone and still
runs; the collection's unit tests fail on any cluster command they reach that
the table does not declare.

A token's stop depends on the block that raises it:

- `package-license` refuses `ceph.license-unaccepted` (failed) from a host block
  when the IBM package transaction lacks the accepted provider license, and
  `ceph.boundary-unproved` (unknown) from the cluster adapter.
- `package-platform` refuses `ceph.package-source-unsupported` (failed) from a
  host block when the host lacks RHEL x86_64 package tooling, and
  `ceph.boundary-unproved` (unknown) from the cluster adapter.
- `dashboard-verify` refuses `ceph.unqualified` (failed) from the cluster adapter
  when the bootstrap host cannot verify the dashboard password hash; the check is
  never skipped.
- `client-quiescence-unqualified` refuses `ceph.unqualified` (failed) from the
  cluster adapter, because no client quiescence proof exists for online removal.
- `native-option-undeclared` refuses `ceph.unqualified` (failed) from the cluster
  adapter when the selected cephadm package does not declare a bootstrap option,
  and `ceph.boundary-unproved` (unknown) from a host block for a cleanup option.
- `hostname-mismatch`, `time-unsynchronized`, `selinux-not-enforcing` and
  `ingress-firewall` refuse
  `ceph.precondition-unmet` (failed) from the cluster adapter: each is read
  before the block's first effect, so the next apply retries the block without
  observing it first.
- `readiness-timeout` refuses `ceph.readiness-timeout` (unknown) from the
  cluster adapter: the controller publishes it only for a readiness wait whose
  window reached its bound, and the next apply observes the block, then
  continues the wait. A wait may run a remedy inside its window, so the
  timeout is no retry boundary. `not-ready` from a native command, inside the
  window, refuses `ceph.not-ready` (unknown).

## Devices and destructive ownership

When the original policy retains the root, the registered Ceph host inverse
runs after the cluster block's [manager retirement](#manager-retirement)
while the [power session](state-reconciliation.md#power-session) holds the
original Machine on. It uses the original cluster block's delegated
service placement to prove its daemon layout and removes its FSID, cluster-key
entry, sshd drop-in and bound registry credential without disk zap, each as
[a provided tiebreaker's removal](#a-provided-tiebreakers-removal) proves and
removes it. It records native absence; the session returns the Machine off after the step. A retry with the durable receipt
needs no guest cleanup. The terminal retirement
checks that receipt for each retained root, including an installed host with
no selected Ceph disks or erase targets, and checks the
physical retirement proof below for every physical host. An installed host whose Ceph host
preparation and core cluster blocks are both positively unstarted needs no
native cleanup receipt. Its disk policy still applies. Foreign state or an interrupted unproved
cleanup refuses or remains partial. Generic online removal remains closed by
the client-quiescence requirement. The physical retirement's observations read
only the policy and receipts it recorded, so they record no evidence that can
stay unknown, and a record they cannot read is their failure.

After a successful native removal, the worker reads the original absence
checks immediately and up to four more times, five seconds apart while any
find state. It does not repeat the mutation between reads. Persistent state
keeps retirement unproved and names the Machine and the remaining check
categories without reporting native paths or contents. The operator continues
the destroy with the same authorizations.

If the retained-root cleanup SSH command exits unsuccessfully, its transport
failure can report the exit status and a fixed category derived from SSH
stderr. Both raw command streams remain private.

Protected Bootwright recovery/custody and retry journals and the managed OS's
own SSH policy remain on the retained OS; native absence is not whole-filesystem
cleanup or sanitization. Reinstallation overwrites the independently selected
root, and an explicit root erasure applies its declared `rootDisk.onRemoval`
method ([erase methods](state-reconciliation.md#erase-methods-and-coverage));
only `logicalOverwrite` overwrites every byte.

The root is covered only when the original erase policy names it
([disk actions](api/machines.md#data-disks-and-disk-actions)); an omitted root
is retained. Machine removal erases only its frozen explicit targets; an
OS reinstall still overwrites its independently selected root volume.
The Machine's proved logical-volume NAA is excluded from OSD selection at the
live disk-identity boundary, even when the authored root uses firmware discovery.

An OSD declaration authorizes only a finite, proved device set on its bound
Machines. Before provisioning, dynamic selectors, including `all`, resolve to
concrete device identities; the operation durably binds that set before its
first destructive effect. A restart cannot discover additional disks and add
them to the same authorization. The capability re-proves identity and ownership
immediately before use, including data, DB and WAL devices and every intended
shared-device allocation.

The bounded core profile accepts explicit `data_devices.paths`, optional
`db_devices.paths` and `wal_devices.paths`, `encrypted` and `tpm2`, with one
OSD per data device. A `crush_device_class` at spec level, or on a
`{path, crush_device_class}` data path record, which takes precedence as in
ceph-volume, is the CRUSH class each such OSD takes: since cephadm's stored
spec keeps no path's class, the adapter submits one native OSD document per
host and class, with the class at spec level. Read-only readiness requires each
declared class in `ceph osd tree`; an OSD still starting without it stays
unready, and a booted OSD of another class refuses `osd-class-drift`
(`ceph.identity-drifted`), because cephadm classes only the OSDs it creates. A
class is a native CRUSH name of at most 64 letters, digits, `-`, `_` and `.`;
a DB or WAL path record's class refuses at validation, since cephadm classes
only data OSDs, and data devices of more than one class beside DB or WAL
devices refuse at plan, since per-class documents cannot share them. All
selected paths are distinct within a drive group and across services on a
host; dynamic selectors, slots and sizes remain
unsupported. TPM2 requires encryption and a declared TPM profile. Omitted
options retain native BlueStore defaults. A nonempty DB/WAL device is reused
only when the retained intent and complete native OSD/LV relationships prove
its entire allocation belongs to this operation. Foreign DB/WAL allocations
refuse before submission; the one leftover volume of an interrupted creation
has the bounded clear below. Read-only host readiness also proves completed data/DB/WAL
allocations by OSD identity and LV UUID relationships. Encryption requires
matching native `ceph.encrypted` and `ceph.with_tpm` tags, one active mapper
for the exact LV, and a LUKS header that the LV's non-key `cryptsetup luksDump`
text metadata reads; the host's udev record of the LV's filesystem type may be
absent or stale after the container's format, so it never proves the header
and only a contradicting type refuses. TPM2 also requires a `systemd-tpm2` token in that metadata. A submitted ServiceSpec alone
does not establish readiness. Encryption keys remain in Ceph's store and
are never read or exported by Bootwright.
No preparation step installs `cryptsetup` yet
([B1617](milestones/m2.md#b1617)). Until one does, the packages step of a host
that an `encrypted` OSD service places on first reads, read-only, whether
`/usr/sbin/cryptsetup` is a root-owned regular executable, and otherwise
refuses `cryptsetup-absent` (`ceph.cryptsetup-missing`) before any package or
OSD effect; the exit is to install the `cryptsetup` package on that host by
hand from its own repositories, then continue the apply or apply again. The
read adds nothing to the host request, the package journal or the host
evidence.

P1's HDD-data/SSD-DB prerequisite is bounded to declared libvirt `media: hdd`
and `media: ssd` disks. The frozen request binds rotational identity as well
as path, serial and size; the original Machine proof and host runtime must
agree. This proves virtual presentation, with no physical qualification claim.

Managed physical hosts use the same native explicit path selectors, restricted
here to `/dev/disk/by-id/wwn-0x` plus 16 or 32 lowercase hexadecimal digits,
or `/dev/disk/by-serial/<serialNumber>` with 1 to 128 ASCII letters, digits
and `._:+-`. No such directory exists on a host: the second form names the
disk its Machine declares as a
[`hardware.dataDisks[]`](api/machines.md#data-disks-and-disk-actions) entry with
that `serialNumber`, no `wwn` and a non-retain `onRemoval`, whose `sizeBytes` it
takes, because physical retirement needs that erase target anyway. A serial the
Machine declares no such entry for, one whose entry declares a `wwn`, and the
root disk's serial refuse `api.invariant` at the selector. A serial outside the
selector's grammar, such as one a Machine's `serialNumber` admits that is longer
than 128 characters or holds `/` or `=`, cannot be named by the serial form and
refuses `api.invariant` at the selector; select that disk by its
`/dev/disk/by-id/wwn-0x` path
(`TestASerialOSDPathNamesOnlyADiskItsInstalledBareMetalMachineDeclaresWithoutWWN`).
Preparation refuses
`device-root` a disk reporting a serial-declared root's serial.
It resolves the serial path on the live host, before the first destructive
effect, to the one whole disk, a hidden NVMe path node (`hidden` reads `1`)
excepted, whose sysfs serial number, read as the [physical
erase](state-reconciliation.md#opt-in-physical-logical-overwrite) worker reads
it, is that serial, a fixed, writable `sd` or `nvme` disk exactly `sizeBytes`
long. It records the disk's kernel path, its observed WWN when it has one, and
a stable alias: its `/dev/disk/by-id/wwn-0x` link when it has one, else the
first in byte order of its other `/dev/disk/by-id` links that contain the
serial and resolve to it. The alias, never the serial path, enters the native
service document; the binding is frozen with the host's device record, and
readback re-resolves the serial and refuses any change of kernel path, alias,
WWN or size. No such disk refuses `device-serial-absent`; more than one, such
as two paths of a multipath disk, namespaces of one NVMe controller or a
cloned serial, refuses `device-serial-ambiguous`; a disk of another size or
kind refuses `device-serial-mismatch`; one without such an alias refuses
`device-alias`. Each is coded `ceph.device-refused` and names the Machine
and the serials its host selects, and the first binding raises them before
any disk is written.
A physical host admits up to 15 distinct local whole disks its OSD services
select, data, DB and WAL paths together: the
[data disk](api/machines.md#data-disks-and-disk-actions) bound, within
the 16 targets of its Machine's
[erase policy](state-reconciliation.md#opt-in-physical-logical-overwrite)
([D198](milestones/backlog.md#d198), confirmed by
[D252](milestones/backlog.md#d252)). No call, round or deadline grows with the
device count, since every per-host call proves all of its host's disks at once
(the [cluster execution budget](#cluster-execution-budget)).
One disk past it refuses at request planning, coded `ceph.unsupported-disk`,
with reason
`CephCluster <cluster> selects <disks> disks on physical Ceph host <host>, past the 15 permitted by physical install-time clearing (erase policies allow 16 targets)`
and remedy
`select at most 15 distinct disks for host <host> across the data_devices, db_devices and wal_devices paths of the OSD services of CephCluster <cluster>`.
Shared WWN or serial selectors across hosts, partitions and multipath targets
refuse at admission at any count. Before OSD preparation or service submission, the
coordinator compares every host’s bound observed WWN and serial/size pair,
including disks selected through different forms. The native service worker
rechecks that aggregate before any service effect. The request records WWN intent without inventing a serial
or capacity, or a serial selection's serial and size from its Machine.
A fresh installation of a managed physical host can clear declared OSD disks
that a destroyed or abandoned cluster left, through its Machine's
[`onInstall: metadataClear`](managed-os.md#physical-data-disk-clear) data disks; nothing
else here clears a disk but the bounded owned clear of an interrupted OSD
creation, stated below.

Not yet met: a host's device-identity, device-proof, OSD-preparation (its
owned clears included) and device-readback calls, and the cluster observation's per-OSD configuration
reads, run per-disk or per-OSD native commands whose ceilings are not admitted
against the call's 640 s worker budget, on virtual and physical hosts alike, so a slow host
ends the call ambiguous rather than refusing by name; tracked as
[B900](milestones/m2.md#b900).

Original physical Machine presence evidence
supplies the system UUID and complete MAC inventory; installed-host SSH proof
remains mandatory. Before device binding, the host re-proves those hardware
facts from bounded kernel inventory. An unreadable or changed inventory refuses.
Bond slaves use the kernel's saved pre-enslavement address only when reciprocal
master/slave links and the complete physical bond membership agree. Missing
permanent-address metadata refuses; no current-address fallback replaces it.
Virtual bond and VLAN interfaces do not add hardware identities. The bounded
reader is shared with the offline erase worker. See the
[Linux bond-slave attribute](https://github.com/torvalds/linux/blob/v6.12/drivers/net/bonding/bond_sysfs_slave.c)
and [its original-address capture](https://github.com/torvalds/linux/blob/v6.12/drivers/net/bonding/bond_main.c).

Host preparation records each disk's observed WWN, serial, size, rotational status,
kernel path, stable alias for a serial selection, and native image SDK
identity. It compares lsblk and udev WWNs and
device numbers, rejects read-only/removable disks and ambiguous aliases, and
re-proves the same facts on read-only host readiness. A replay cannot extend
or replace the bound disk set. See the
[physical example](../examples/ceph-clusters/physical-3-nodes-ceph/README.md).

Physical retirement requires the original opt-in
[erase policy](state-reconciliation.md#opt-in-physical-logical-overwrite), with
either method on each disk as its Machine's owner chose, to cover every
selected data, DB and WAL disk, by its WWN or by its serial number and size,
and the root when the policy names it. A `metadataClear` OSD disk reads as
empty to native probes afterwards but is not sanitized. Ceph contributes
the retirement policy Managed OS installation and erasure honor through
[their retirement port](managed-os.md#physical-removal): each physical node's
Machine waits for its cluster's retirement verification, named as the
CephCluster in the storage physical-retirement family, and the verification
waits for each node's substrate claim the same way. Without it, a fresh
apply refuses as a [removal prerequisite](state-reconciliation.md#removal-prerequisites),
and a realized cluster's removal refuses before registration. Storage first records a pending-erasure disposition
so consumer removal and managed-OS cleanup can precede the offline erase worker.
A separate terminal verification block then matches every complete original-policy
erase receipt to the original machine UUID, complete MAC set and observed Ceph
disk serial and capacity, and its WWN where the erase target declares one. Only a terminal proof permits claim release: that
verification, the relaxed or unstarted forms below, or the retaining cleanup of
an unstarted policy.
An [erase relaxation](state-reconciliation.md#removal-time-relaxation) of one
destroy is honored the same way: a complete `metadataClear` receipt of the
relaxed removal, or its waived retention matched by the original policy's
targets and MAC set, retires the host, because retirement proves the cluster
no longer uses the disks, not that they are blank. A waived host keeps every
byte of its disks no earlier removal's erase overwrote, and a waived root
keeps its installed OS; its host step, reading the plan-wide relaxations,
still runs the FSID-scoped cleanup of a retained root, and the verification
records the host by that cleanup receipt
(`TestAWaivedRootRetiresWithItsHostCleanupReceipt`). A selected disk no
declared erase covers refuses `ceph.retirement-refused`; on a host that
answers, an attended `--authorize erase=<machine>:retain` (OD37) lists each
disk that keeps Ceph data and records the host the same way, never as erased
(`TestAWaivedCephDiskPassesThePhysicalRetirementOnlyUnderItsWaiver`).
A stopped host, a released claim, or a pending disposition proves no erasure.

When the original core cluster block is positively unstarted, the terminal
verification may use its frozen WWN or serial-and-size intent without an
observed OSD binding;
the original sealed dependency scope must prove that unstarted state. Missing
evidence cannot substitute for it. Every started core block requires its
completed original host binding. A partial or lost erase receipt leaves the
removal incomplete and resumes through the [receipt protocol](state-reconciliation.md#physical-disk-safety).

If both the original core cluster and every physical OS installation are
positively unstarted, terminal verification may instead prove retaining cleanup
without installation. The original installation owner must validate the frozen
erase-policy history, including an unstarted policy or its completed retaining
cleanup. This releases unused claims and records `retainedWithoutInstall`,
without claiming that any disk was erased. Unknown or missing history refuses.

Live checks exclude the OS root device and its backing devices, boot media,
mounted filesystems, swap, foreign signatures, foreign OSDs and devices owned by
another operation. Path spelling and native “available” status alone are
insufficient. Aliases, multipath views, partitions, overlapping selections and
replacement devices must resolve without ambiguity; unsupported layouts or
unreadable inventory refuse before mutation. Native drivegroups cannot
authorize later-attached devices.

A declared OSD disk that holds a partition table, filesystem, LVM or other
signature this operation did not write refuses with the named token
`device-not-empty`, and one that holds a Ceph OSD of another cluster or one
this operation did not create, on the disk or in the cluster map, refuses
`foreign-osd`; both are coded `ceph.device-refused`, because no retry clears
them. Their remedy names `wipefs --no-act <disk>` to see what the disk holds
and, for a disk of a Ceph cluster the operator destroyed or abandoned, either
declaring it in its Machine's `spec.hardware.dataDisks` with `onInstall: metadataClear`
([physical installation](managed-os.md#physical-installation)) and installing the
Machine again, or clearing it on the host after confirming the disk. The
refusal's detail names the token and the code site that refused, never the
disk: a native worker's cause carries no value, so the host and device are
not reported.

A host that already runs one of the cluster's OSDs proves, each time it is
observed, the completed OSD on every disk of its encrypted, TPM2, DB or WAL
OSD services. While cephadm creates the host's other OSDs, `ceph-volume` tags a
block volume before the host's device tree shows that volume and its dm-crypt
mapping, which appears only when cephadm deploys the OSD's daemon, so the same
proof would refuse the cluster's own OSD. A `foreign-osd` refusal of that proof
therefore reads the host as not settled when creation is visibly unfinished: a
process on the host runs `ceph-volume`, read before and after the proof, or
`lvs` lists a block volume tagged with this cluster's FSID whose OSD ID no
daemon of the host runs. That follows the rule
[readiness](#resources-readiness-and-access) states for a layout cephadm moves:
the readiness wait polls again and its timeout names `unsettled@<host>`, and
an action refuses `not-ready`. Nothing is admitted, and the same shape once
creation has finished, or an `lvs` read that fails, still refuses
`foreign-osd`.

An intent-marked data disk that holds LVM metadata without a complete OSD tag
set, the shape an interrupted `ceph-volume` creation leaves, refuses
`osd-partial`, coded `ceph.osd-unproved`, because an interrupted creation and a
foreign write cannot be told apart, except in one bounded owned clear. OSD
preparation clears the disk only when every read-only proof holds: the host's
OSD device intent record is this operation's; no OSD identity record is
retained for the disk; it is a data device of exactly one declared OSD service
on the host; `wipefs`
reports exactly one LVM signature and nothing on the disk is mounted; `pvs`
shows exactly one PV on it, in a volume group named `ceph-<uuid>` holding no
other PV; `lvs` shows exactly one volume in that group, named
`osd-block-<osd fsid>`, whose tags all start with `ceph.`, with no
`ceph.osd_id`, a `ceph.cluster_fsid` absent or this cluster's and a
`ceph.type` absent or `block`, and whose OSD fsid names no OSD this host
recorded; that volume is active as the disk's only holder and is itself held
by nothing, so an open dm-crypt mapping refuses; and no process on the host
runs `ceph-volume`. A volume group without its block volume refuses, because
no OSD in the map can be attributed to it.

The clear records its intent, which names the disk by its declared stable
alias, serial and size, the PV's UUID and the OSD fsid; reads `pvs` and `lvs`
again and requires the same PVs and volumes, because `--destroy` removes
every PV of the disk's volume group; and runs
`cephadm --image <frozen image> ceph-volume --fsid <fsid> -- lvm zap --destroy <disk>`
through the verified host cephadm, bounded at 120 s. It proves every declared
disk again as the first proof did, so the cleared disk must read empty; when
`/etc/lvm/devices/system.devices` lists the PV and `pvs` shows no PV of that
UUID on any disk, it removes only that entry with
`lvmdevices --yes --delpvid <PV UUID>`; then it records completion. A failed
zap refuses `osd-clear-failed`; a disk that does not read empty, or a
devices-file entry that survives, refuses `osd-clear-unproved`. Both are coded
`ceph.osd-unproved` and keep the intent: a replay admits the same disk's PV
with its volume group and no volume, or without a volume group, zaps it again,
and settles a disk already empty without a zap. A record whose serial or size
differs from the disk now behind its alias refuses `osd-partial`. Each disk is
cleared at most once per operation; a later partial shape on it refuses
`osd-partial`.

The leftover volume of an interrupted creation and the never-booted OSD it may
leave follow [OSD creation windows](#osd-creation-windows).

Provisioning records the relation between cluster FSID, OSD identity, Machine,
physical device identity and DB/WAL allocation. Existing owned OSDs are reused
only on exact proof. Erase, signature clearing, destructive replacement and any
zap other than the bounded owned clear of an interrupted OSD creation are
separate effects with explicit impacts, authorization and proof; an OSD
selector or permission to bootstrap does not authorize them.

Physical erase remains governed by
[physical disk safety](state-reconciliation.md#physical-disk-safety) and
[B70](milestones/m1.md#b70). Storage planning cannot authorize erase implicitly.
Any path requiring physical erase remains subject to that contract.
Virtual-disk ownership never establishes physical-disk safety.

## OSD creation windows

`ceph-volume` prepares an OSD in a fixed order (its `objectstore/lvm.py` in
the frozen image): `ceph osd new` allocates the ID; it creates the data volume
group and block volume, tagged only `ceph.type` and the block device; for the
DB and then the WAL device it creates a volume `osd-<db|wal>-<fresh UUID>` in
the device's existing `ceph-<uuid>` volume group, or a new one, untagged, and
then tags it with the whole set at once, OSD fsid included; only then does it
tag the block volume. The volume name never carries the OSD fsid. So before
the host's first OSD device intent, OSD preparation records the host's
creation window once, `osd-device~window`: for each declared OSD device its
alias, serial, size and the UUIDs of the PVs, volume groups and volumes on it,
from one `pvs` and `lvs` read. A DB or WAL device's volume is this cluster's
own when the window recorded it or an OSD's block volume names it in
`ceph.db_uuid` or `ceph.wal_uuid`; at most one other volume, a new one, is the
leftover of an interrupted creation, and OSD preparation clears it when every
read-only proof holds: the window exists and its serial and size match the
disk; no process runs `ceph-volume`; the new volume is in a `ceph-<uuid>`
group on that disk alone, named `osd-db-<uuid>` or `osd-wal-<uuid>` for the
role the service declares the disk in, closed and held by nothing; and its
tags are either empty or the complete set of this cluster, whose OSD fsid no
block volume carries and the map shows never booted: the bootstrap state
lends OSD preparation the OSD fsids its map shows booted once (`up_from` past
0 or a state other than `new`), and a tagged volume clears only when those
were lent and leave its fsid out, so a booted OSD's DB or WAL volume is never
a leftover even while its block volume is unlisted. Two or more new volumes, a new volume group without a
volume, or any other shape refuse `osd-partial` or `device-not-empty` with no
effect. The clear records its intent, `osd-device~lv-clear`, naming the
disk's alias, serial, size, PV, volume group and volume UUIDs and names, the
OSD fsid of a tagged volume and the kept volumes' UUIDs; reads `pvs` and
`lvs` again and requires the same; and runs
`lvremove --yes --select lv_uuid=<volume UUID> <volume group>`, bounded at
120 s, selecting the volume by its UUID so a renamed volume is never removed.
It then proves the volume gone, every kept volume still present and the disk
still holding only that volume group, and records completion,
`osd-device~lv-cleared`. The volume group stays for the next creation. A
failed `lvremove` refuses `osd-clear-failed`, and a proof that fails after it
refuses `osd-clear-unproved`, both keeping the intent; a replay whose volume
is already gone and whose kept set holds completes without a command, and a
second new volume after completion refuses `osd-partial`. The fsid of a
tagged volume joins the orphans the host's preparation reports, so its
never-booted OSD is purged as below.

`ceph-volume` allocates the OSD ID, with `ceph osd new`, before it creates the
volume, and a killed creation skips its rollback, so an interrupted creation
may leave an OSD in the map that no disk will ever start, while the OSD
service already submitted can create the disk's OSD again. The cluster keeps
one creation window, `osd-window~attempt`, under one host lock held by the
bootstrap host's services call from its start through its submission: the
call requires any earlier attempt to be closed, makes its proved purges,
and opens its own attempt, before any service attempt, on one
`ceph osd dump`, recording its epoch and the OSD IDs and fsids it holds. Every
apply that reaches the services call opens an attempt, since cephadm goes on
creating the OSDs of a service already submitted. The apply ends its
attempt after proving readiness. A transport failure leaves the native
intent open and an observation of that intent leaves the operation
unresolved. To end a proved attempt, the worker reads the map under the
same lock and records each OSD whose ID and fsid the opening read both
lacked. An OSD service attempt without the window refuses `ownership`; an
observation writes nothing. A never-booted OSD whose metadata names no device
is this cluster's own when an ended attempt allocated its ID with its fsid,
and tolerated while the attempt in flight may have (its opening read held
neither, and the map is not older), in both cases only when no purge of its
fsid was recorded under another ID; one made after its attempt ended, whoever
made it, is never attributed, and only an ended attempt's own OSD is purged.
Cluster observation, including the bootstrap state an apply reads before any
host's OSD preparation, counts such an owned OSD instead of refusing
`foreign-osd`, and such an OSD keeps the cluster unready, named in the
not-ready detail as `unbooted@osd.<id>.<osd fsid>`, so the apply goes on
to OSD preparation and the services call; every other OSD beyond the declared
disks still refuses `foreign-osd`, except to an observation no operation
records, a [`diff --observe` read](state-reconciliation.md#reading-the-real-side-live),
which reads the cluster partial, names it as `unplaced@osd.<id>` and returns
it in its inventory, so the comparison can show it; that read authorizes
nothing. A clear whose completion was never
recorded completes in OSD preparation when the disk now holds a complete OSD
carrying neither the OSD fsid nor the PV UUID its intent proved, since the
zap evidently ran: it drops the PV's devices-file entry as above and records
completion with no zap. Each host's OSD preparation returns the
OSD fsids of its completed clears, also once the disk holds an OSD of another
fsid again, and the bootstrap host's services call,
before it submits any service, reads `ceph osd dump`: an fsid no OSD carries
is settled; an OSD of that fsid that never booted (down, `up_from` 0, its state
`exists` and `new`) is recorded and purged with
`ceph osd purge-new osd.<id> --yes-i-really-mean-it`, then the map must no
longer hold it, or the call refuses `osd-orphan-unproved`; an OSD of that fsid
that booted refuses `osd-orphan-booted` with no purge. Both are coded
`ceph.osd-unproved`. Since every OSD preparation reports every completed
clear, a purge that an interrupted, lost or refused services call left
undone is finished by the next apply. A purge of an orphan no ended attempt
allocated refuses `foreign-osd`.

The owned never-booted OSDs the bootstrap state's first observation names are
also purged by that services call when no host's volume names them: each
host's OSD preparation reports whether no process ran `ceph-volume` before and
after it, and the OSD fsids its volumes carry, and the call receives these
candidates only when every OSD host read idle and none names the fsid. It
re-reads the map and metadata for each, skips one that booted, took a device
or changed ID since, and purges the rest as above.

## Retirement after discovery

The [physical retirement](#devices-and-destructive-ownership) verification acts on the disks
[automatic root-disk discovery](managed-os.md#automatic-root-disk-discovery)
identifies, and its [apply host column](state-reconciliation.md#apply-host-column)
needs its nodes running while that discovery needs them off. It therefore
waits for each node's discovery the apply plans: Storage owns a
`HostInventory` port that composition fills from every bound implementation,
and disk discovery answers with the node's Machine in its
`os-disk-discovery` family when it plans that Machine's discovery
(`TestAPhysicalCephRetirementRunsAfterTheDiscoveryOfEachHost`). A destroy
inverts the edge, so a node's discovery cleanup follows the verification.

## Resources, readiness and access

Each resource family has a closed request and native identity,
creation/update boundary, owned-state observation, readiness predicate and
inverse. B81 covers placement and replicated/erasure-coded pools; other families
include [CephFS/MDS](milestones/m2.md#b492), [RGW](milestones/m2.md#b477),
[NFS](milestones/m2.md#b478), [observability/management](milestones/m2.md#b479),
[NVMe](milestones/m2.md#b480),
[SMB](milestones/m2.md#b482), [multi-cluster/mirroring](milestones/m2.md#b483)
and [client handoff](milestones/m2.md#b489). The iSCSI gateway is not a family: admission refuses
`service_type: iscsi` ([B481](milestones/delivered.md#x58--iscsi-refusal)). Observation proves usability, not just object existence.
The [API ownership rules](api/ceph.md) prevent one resource from implicitly
creating or deleting another resource's pools, services or credentials.

### Evidence, pools, images, CephFS

Every evidence of `storage-ceph-core-v1` carries `incarnation`, the monitor
map's creation time from `ceph mon dump` as `YYYY-MM-DDTHH:MM:SS.ffffffZ`, or
`""` while no cluster exists, and `sso`, `""` or `"oauth2"`.

Resource evidence binds the logical object, cluster FSID, owning operation and
native immutable identity where the provider supplies one. Native-created
children have a named owner, creation boundary, dependency edges and qualified
absence/removal proof; they cannot become unrecorded side effects or acquire
ownership merely by matching a name. A service may not adopt another object's
pool or credential as its generated child.

A placement policy and a pool each write their attempt record before the
native create and record the native rule or pool ID after it. An erasure-coded
pool proves that no profile and no rule of its
name exist before it writes its attempt record, and sets its profile without
`--force`. A retry adopts a same-name rule or
profile only with that record and the frozen shape: the rule's steps, the
stored profile as exactly the passed keys plus the plugin's frozen defaults.
Before each pool create, the worker reads the cluster's OSD map to prove the
name absent and binds its `pool_max` to the frozen attempt. After a lost
reply, apply records a same-name pool only if exactly one matches, its
native ID exceeds that bound, and its creation parameters match. Observe
leaves that attempt unfinished until apply records the ID. Missing or
contradictory proof refuses `pool-identity`
(`test_a_lost_pool_creation_response_adopts_only_the_pool_above_its_bound`).
Before returning ready for a pool or filesystem, observation reads the exact
ID record and syncs its held read-only journal directory. A failed sync does
not confirm completion and observation changes no directory entries.
On the bootstrap host, a pool or filesystem apply holds an exclusive lock for
the cluster, resource kind and native name through native writes and marker
updates. A second worker finding it held refuses `creation-busy` before any
effect. A surviving worker retains the lock after the controller stops. That
lock does not cancel a proposal a monitor already accepted, so the next worker
still reads a new map before resubmitting.
Else: `foreign-rule` for a policy, `foreign-profile`, `foreign-rule` or
`native-output` for an erasure-coded pool. This adoption, like each adoption on an attempt
record and a frozen shape below, trusts the one writer of that native name:
the one block of the cluster that creates it, which planning proves and
[claims](#claims-and-throttle) serialize where several blocks write one
cluster-wide state; a writer outside Bootwright on a managed
cluster is outside that guarantee
([mutation safety](state-reconciliation.md#mutation-safety)). The same trust
covers an NFS export: the manager reuses the lowest free export ID and derives
the CephFS user ID from it, so an export deleted and recreated outside
Bootwright at the same pseudo path can carry the recorded identity, and apply
then corrects it as drift. Neither phase
ever removes a pool, profile or rule. A monitor's PG refusal of the create (`ERANGE`) refuses `pg-budget`. When fewer
hosts under root `default` hold an OSD of the class than the replica count or
the erasure-code row requires, the policy or erasure-coded pool refuses
`crush-capacity` before its rule or profile exists. Erasure-coded overwrites
are irreversible, so they are enabled only for rbd and cephfsData pools.
Every pool setting after the create (size and minimum size, erasure-coded
overwrites, both quotas, each declared compression option and the application
of a pool that is not a replicated rbd pool) keeps the pool setter
intent/completion records: it is sent only while its completion is absent and
its observed value differs, then read back, and a completed setting is never
sent again. A completed setting whose live value differs, or a completed RBD
init whose pool no longer carries the rbd application, refuses `pool-drift`
before any write: Bootwright never rewrites it, and the operator restores the
value outside Bootwright, or destroys and applies again. A setting or init
record that names another numeric pool ID refuses `pool-identity`. A
settled pool apply makes no native effect and reports no change. Pool
readiness compares every frozen attribute (type, rule, size, minimum size,
profile and stripe width, overwrites, bulk, autoscale mode, the PG count when
the autoscaler is off, quota, application and each owned pool option), and an
unset value must be absent; observation reports a mismatch as not ready and
refuses only an identity contradiction.

An RBD image is created only in pools this operation created and still holds
under their recorded IDs. It writes its attempt record
`ceph-rbd-image-attempt-v1` before `rbd create`, and records the native image
ID after it. A retry adopts a same-name image only
with that record and an image of exactly the frozen size, format, data pool and
features with no snapshot; an image without the record refuses
`foreign-rbd-image`. A declared size, data pool or feature set that differs
from the recorded one, a native image ID that differs from the recorded one,
or a recorded image that is gone refuses `rbd-image-identity`. Image readiness
compares the size, format 2, data pool and the frozen features plus the
implicit `data-pool`, and a clone is not ready; a native image that drifted
from them is not ready rather than refused, and a consumer's snapshot does not
make it unready. No phase removes, resizes, moves or re-features an image.

A CephFS is created only over pools this operation created and
still holds under their recorded IDs, and only when no filesystem of its name
exists. It binds the owned pools' numeric IDs, the committed FSMap epoch and
the highest visible filesystem ID before the one `ceph fs new` that also sets
`max_mds` and `standby_count_wanted`. It records the native filesystem ID
after it, attaches each unattached further data pool, and sets a
differing `allow_standby_replay` by `fs set`. A retry adopts a same-name
filesystem only in a newer committed map, with an ID above the bound and the
exact initial pools and MDS settings. Observe leaves it unfinished until apply
records the ID. The
[refusal table](ceph-resources.md#cephfilesystem) names each other outcome.
Subvolume groups follow once every active rank is held. Readiness
compares the pools, the MDS settings, the active ranks, standby-replay
followers and standbys of the bound service, and each declared group's owner,
mode, layout and quota; a drift is not ready rather than refused. No phase
removes a filesystem or group, fails a rank, or forces an operation.

A CephFS subvolume is created only after the worker proves the filesystem,
the layout pool and the named group this operation created, under their
recorded IDs and marks, and proves with `fs subvolume ls` that no subvolume of
its name exists in that filesystem and group. It writes its attempt record
before `fs subvolume create` with every attribute explicit, creates once more
when only the mode differs because a fresh create applies the manager's umask,
records the reported path, and sets the owner metadata `bootwright-owner` to
the operation ID. A retry adopts a same-name subvolume only with that record
and the frozen shape; the
[refusal table](ceph-resources.md#cephsubvolume) names each other outcome. Readiness compares the recorded path,
type, state, layout pool, namespace, quota, owner, mode and owner metadata; a
drift is not ready rather than refused. No phase removes, resizes, snapshots,
clones or re-creates a recorded subvolume; it retires with its cluster's
hosts, and [B491](milestones/m2.md#b491) owns its online removal.

### NFS, monitoring and consumers

A declared `nfs` service, with the `ingress` that fronts it when one is
declared, is realized by its service-unit block
`ceph-service-<cluster>-nfs-<id>`, which depends on the cluster, image and
settings blocks and runs its apply phases only on the bootstrap host; with an
ingress, the firewall check below first runs on each ingress host. Its apply
phase proves,
before any write: the cluster's ownership record and FSID; the `nfs` manager
module the settings block enabled (`nfs-module-disabled` when it is off; the
unit never enables a module); the shared `.nfs` pool, which may exist only
under the claim every NFS unit of the cluster shares and, once recorded, only
under its recorded ID (`nfs-pool-foreign`; it is never adopted, rewritten or
deleted); and, with an ingress, the frozen `container_image_keepalived`
setting and, unless the ingress is keepalive-only, `container_image_haproxy`
(`foreign-image` names a setting the settings block no longer holds; the unit
never writes one). It then retains the unit's normalized inputs record under
its own name, claims `.nfs` before cephadm creates it, writes each missing
document's attempt record and applies every missing document in one
`ceph orch apply -i -` stream, the ingress first so the virtual IP exists for
the NFS daemons. A readback of every stored specification precedes the
completion records; a stored specification without this operation's attempt,
or one that differs from a completed document, refuses `foreign-service`.
Last it waits, bounded by 120 s, for cephadm's asynchronous creation of `.nfs`
with its `nfs` application and records the pool's native ID. Readiness needs
every document completed, each daemon type's count running on its frozen image
(the Ceph image for `nfs`, the frozen auxiliary image for `haproxy` and
`keepalived`), `.nfs` with application `nfs` under its recorded ID, the unit's
ID in `nfs cluster ls` and, with an ingress, a TCP connect from the bootstrap
host to the virtual IP at the ingress `frontend_port`, or at the NFS `port`
when keepalive-only, and the virtual IP holder proof below; a
readiness timeout names `<daemon type>@<service>`, `vip@ingress.nfs.<id>`,
`noholder@ingress.nfs.<id>` and `holders@ingress.nfs.<id>` beside the blocking
health checks. Observation never
writes, and a stored specification, password or keyring never reaches
evidence, which lists only each daemon's host, name and service. The block's
deadline is fixed for its type (apply 2940 s, observe 720 s, destroy 1380 s).

The declared `prometheus`, `alertmanager`, `grafana`, `node-exporter`,
`ceph-exporter`, `snmp-gateway`, `loki`, `alloy` and `promtail` services are
realized by the one
service-unit block `ceph-service-<cluster>-monitoring`, whose apply phase runs
only on the bootstrap host. Before any write it proves the cluster's ownership
record and FSID and reads, never writes, the frozen `container_image_*`
setting of every auxiliary image its daemons run (`foreign-image` names one the
settings block no longer holds); ceph-exporter runs the Ceph image. The grafana
`initial_admin_password` and snmp-gateway `credentials` leaves that its
bindings name are normalized as fixed placeholders, so the normalization
input, the unit's inputs record and every attempt and completion record hold
placeholders only. The bound values, lent from the runner's private material
to that apply phase alone, are spliced in memory into the one
`ceph orch apply -i -` stream and never reach arguments, records, evidence or
refusals. The credential comparison covers only a service whose attempt record
this block holds; any other stored specification of a unit service refuses
`foreign-service` whatever credential it stores. For a covered service, a
stored specification whose bound leaves equal the bound values, or which omits
them all, is the applied document; a stored leaf of another value, an empty
one, or some leaves without the others refuses `service-credential-foreign`,
because Bootwright never replaces a credential of a deployed service. A lost reply continues with the same material and never
sends a stored document again. Readiness needs every document completed, each
type's daemon count running on its frozen image (the Ceph image for
ceph-exporter) and, with a prometheus service, an available MGR and a
non-empty `prometheus` endpoint in `ceph mgr services`: cephadm enables the
prometheus manager module itself for that service, and Bootwright never
enables a module. Readiness also needs every port `ceph mgr services`
publishes among each running declared MGR's `ceph orch ps --daemon_type mgr`
ports, the ones cephadm opens in firewalld; the apply's wait runs
`manager_ports`, which requests `ceph orch daemon reconfig mgr.<id>` for each
lagging MGR, active included, once per apply after its intent record. The
stored specifications and `ceph orch ps` are read as one manager-served
observation, so the MGR restart that enable causes leaves the observation
unfinished rather than refused. A readiness timeout names `<type>@<service>`,
`module@prometheus` and `ports@mgr` beside the blocking health checks.
Observation never writes, and no credential or stored specification reaches
evidence, which lists only each daemon's host, name and service. The block's
deadline is fixed for its type (apply 2280 s, observe 720 s, destroy 1380 s).

When `alloy` or `promtail` is declared, the monitoring unit's frozen `config`
contains exactly `global.log_to_file: "true"` and
`global.mon_cluster_log_to_file: "true"`. No agent means no derived config.
These options have one owner: authored values in `config` refuse. Before
any unit write, an existing native entry without this operation's configuration
attempt refuses `config-drift`, even when its value agrees. The attempt freezes
the configuration and recovery scope before native writes. Each absent option
is set once and read back; a lost reply continues from the same attempt without
repeating a proved write. Completion is retained only after both options agree.
Another section, mask, location, value, duplicate entry or completed option
that disappeared refuses without a repair write. Observation checks those
records and values without mutation. The options retire with the owned cluster;
removing an agent changes frozen intent and requires whole-cluster retirement
under the existing lifecycle contract, rather than an online configuration
transition.

A managed [CephConsumer](ceph-resources.md#cephconsumer) is realized by
its consumer block, which mints the consumer's own principals and produces its
external-cluster details in custody; it installs nothing on the consuming
cluster. The consumer waits directly for its cluster's root and image, its
RBD pool and filesystem, the declared monitoring unit and any named object
gateway (`TestTheConsumerDependsOnlyOnWhatItReads`). A managed gateway DNS
publication follows the [attached gateway DNS](ceph-resources.md#attached-gateway-dns) rule.

### Object users and buckets

A CephObjectUser is realized by its user block `ceph-object-user-<user>`
on the bootstrap host, in one `object_user` phase. Before any write it proves
the cluster's ownership record and FSID, the gateway's own records with its
realm, zone group and zone still listed under their recorded IDs
(`object-realm-foreign`), the gateway's committed period (`not-ready`) and
`radosgw-admin` itself against the digest the gateway recorded (`artifact`).
It runs `radosgw-admin` only with `--rgw-realm`, `--rgw-zonegroup` and
`--rgw-zone` of its gateway. A user ID that `user list` reports without this
operation's attempt record, or a user this operation created that is gone,
refuses `object-user-foreign` before the user's record is written. The phase
then records the user's intent and attempt and runs
`user create --uid <user> --display-name <name>` once, with no key argument,
so Ceph generates the S3 key pair. The pair crosses only that command's
output, which stays in the worker's memory: a failed `radosgw-admin` user
command reports its standard error only. The pair `user info` reports is
retained on the bootstrap host
([native-side retention](secrets.md#native-side-retention)) before the phase
answers; a lost reply is recovered under
the attempt record from `user info`, and a retained pair is never read again
from Ceph, regenerated or rotated. Readiness and every later phase prove with
`user info` that the user has the frozen display name, is not suspended, has
no subuser, Swift key, capability, system, admin or account role, and holds
exactly one active S3 key equal to the retained pair; anything else refuses
`object-user-identity`. The phase answers the retained pair as the block's
produced material `object-user`, and an observation that proves the user
ready recaptures it read-only with `object_user_read` when an attempt or a
resolution records it; an unrecorded observation, such as `diff --observe`,
declares no output and reads readiness alone. Evidence carries the
user ID only, never a key. The block never modifies, suspends or removes a
user, and adds no key, subuser or capability; it retires with the cluster's
hosts, and [B491](milestones/m2.md#b491) owns its online removal. S3 requests
with the pair are the operator's acceptance.

A CephObjectBucket is realized by its bucket block
`ceph-object-bucket-<bucket>` on the bootstrap host, in one `object_bucket`
phase. Before any write it proves what the user block proves of the gateway
(`object-realm-foreign`, `not-ready`, `artifact`), that its owner's completion
record names this operation, gateway and zone (`ownership`), and reads the
owner's one active S3 key pair with `user info` into the worker's memory
(`object-user-identity` otherwise). A bucket that `bucket list` reports without
this operation's attempt record, or one this operation created that is gone,
refuses `object-bucket-foreign` before the bucket's record is written. The
phase then records the bucket's intent and attempt and sends S3 CreateBucket,
signed with AWS Signature Version 4 under the owner's pair, to the first
running daemon of the gateway's rgw service, in daemon name order, whose
connection succeeds at its frozen frontend port. A request moves to the next
daemon only when the connection itself fails (the connect, the TLS handshake or
the certificate pin) before any byte of it is sent; once any byte was sent, a
read timeout, a closed connection or a status of 500 or more refuses
`object-bucket-s3`, the request goes to no other daemon, and the next apply
recovers from `bucket stats`. When that service terminates TLS, the block holds
the bound certificate only (never its key) and sends a request only to a daemon
whose served leaf has the bound leaf's SHA-256, with SNI set to the endpoint
FQDN; every other daemon is sent nothing. A plain-HTTP rgw backend sits behind
an ingress that terminates TLS, so its signed requests cross the cluster
network in clear: the access key ID and the signed, idempotent CreateBucket and
PutBucketPolicy are visible and replayable within RGW's clock-skew window,
and the secret key never crosses the wire. `bucket stats` then proves the bucket
under its name with no tenant, owned by its owner and in the gateway's zone
group: a bucket owned by anyone else that this operation never proved refuses
`object-bucket-foreign`, and the bucket ID is recorded. A lost reply is
recovered under the attempt record from `bucket stats`, never by a second
create. A declared policy is admitted only as a mapping with a `Version` string
and a non-empty `Statement` ([field rule](ceph-resources.md#cephobjectbucket-field-record)),
and the worker's request validator refuses any other text, a null or a
non-integer number, and a text that is not the planner's canonical JSON.
With a declared policy, the phase reads the stored one with
GetBucketPolicy and, before the bucket's completion record, puts the declared
canonical JSON with PutBucketPolicy when they differ. RGW's error answer to any
S3 request refuses `object-bucket-s3`, naming the request, HTTP status, error
code and message, never a key; no answering daemon is `not-ready` with
`http@<service>` or `tls@<service>`. Readiness and every later phase prove with
`bucket stats` the owner, the recorded bucket ID and the zone group, and with
the owner's GetBucketPolicy that the stored policy is exactly the declared one,
or absent when none is declared; that answer also proves the bucket usable by
its owner, because RGW refuses a suspended bucket's owner `UserSuspended`.
Another owner, ID, zone group or policy refuses `object-bucket-identity`, and
the block never removes or replaces a policy it did not put. Evidence carries
the bucket name only. The block never deletes a bucket or its objects; it
retires with the cluster's hosts, and [B491](milestones/m2.md#b491) owns its
online removal.

## Native services and readiness

### NFS exports and SMB

A CephNFSExport is realized by its export block `ceph-nfs-export-<export>`
on the bootstrap host. A subvolume binding binds the path the subvolume's
applied creation proof reports and never constructs one. Before any write the
apply proves the cluster's ownership record and FSID, the `nfs` manager module
(`nfs-module-disabled`), the NFS service in `nfs cluster ls`
(`nfs-export-apply`), for a subvolume binding that `fs subvolume getpath`
still reports the proved path (`subvolume-identity`), that an authored `path`
lies within that path and that `fsal.cmount_path` is `/`, the export path or a
directory above it (`nfs-export-path-escape`), and with `nfs export info` that
no export holds the pseudo path without this operation's attempt record
(`nfs-export-foreign`; the NFS manager upserts by pseudo path). It then writes
the creation witness, which freezes the export JSON with its resolved path, and
applies that JSON with `ceph nfs export apply <service> -i -`, never with an
export ID, cluster ID or CephX principal. A failed apply, a warning, an answer
other than `added` for a new export or `updated` for its own recorded one, or a
readback that differs refuses `nfs-export-apply`. A
[lost reply](state-reconciliation.md#mutation-safety) is adopted only
under the witness and only when the stored export equals the frozen JSON.
Before submitting or retrying, the worker rereads the pseudo path and requires
absence for a create or the recorded identity for an update. The generated
export ID and the CephFS principal the NFS manager derives are written in the
same witness. An export that is gone or holds another ID or principal refuses
`nfs-export-foreign`. The native ID is a reusable slot within the service, not
an incarnation proof on its own. Each readback drops `cephx_key`, `access_key_id` and
`secret_access_key` on the host before any comparison, so none reaches a
record, refusal or evidence. Readiness compares the stored export, apart from
its export ID, cluster ID and principal, with the frozen JSON; a drifted export
is not ready and the next apply re-applies it. Evidence carries the export ID
and pseudo path only. The block never removes an export, creates or removes an
NFS service, or changes a client key; it retires with the cluster's hosts, and
[B491](milestones/m2.md#b491) owns its online removal. Mounting from a client
is the operator's acceptance.

An `objectUserRef` binding freezes `fsal: {name: RGW, user_id: <user>}`, path
`/` and its gateway's realm, zone group and zone. Before any write the apply
also proves, as the user block does, the gateway's records, its committed
period and recorded `radosgw-admin`; the user's completion record of this
operation (`ownership`); the user's one active S3 key in `user info`
(`object-user-identity`); for an existing export, that its stored key pair
equals the user's (`nfs-export-foreign`); and with `radosgw-admin realm list`
that the default realm is unset or the gateway's realm
(`nfs-export-realm-default`). The NFS manager and NFS-Ganesha find the user
only through the default realm and its default zone, so the block then runs
`radosgw-admin zone default` for the gateway's zone, the realm's own pointer,
and, when no default realm is set, `radosgw-admin realm default` for the
gateway's realm, and proves both with `realm list` and `zone list`; the
[field record](ceph-resources.md#cephnfsexport) states this effect
restriction. On add the export JSON carries no key, and the NFS manager reads
the user's first key itself; an update must carry the stored pair, so the
worker reads it from `user info` into its memory, adds it to the apply's stdin
only and redacts each key from any refusal. Readiness also proves the stored
key pair, the gateway's names and both defaults; a moved default is not ready
(`default@realm.<realm>`) and the next apply sets it again, unless another
realm became the default.

A CephSMBResource is realized by its SMB block `ceph-smb-<object>`. Its
request freezes the admitted native document with only two changes, the
resolved placement of an SMB cluster and the `cephfs` leaves a share's
CephFilesystem or CephSubvolume reference supplies; the bound passwords
only as Secret references, lent as protected files on apply alone; the full
Machine set of its cluster; for an SMB cluster or share, the SMB cluster's
service name, hosts and effective clustering, the declared SMB cluster IDs of
the cluster and the samba image references. Execution takes the owner, FSID,
bootstrap host, cluster scope and the samba image digests only from the core
cluster and image proofs of the original apply. Evidence carries its flags,
owner, FSID, the native resource name and, for a share, the generated daemons'
host, name and service only. The block retires with its cluster's
hosts and refuses removal while any survives
([B491](milestones/m2.md#b491)). The block runs its native calls on the
bootstrap host. Before any effect it proves the cluster's ownership, that the
`smb` manager module is enabled (`smb-module-disabled`), and for an SMB cluster
or share that every SMB cluster `ceph smb cluster ls` lists and every `smb`
service `ceph orch ls` lists is declared by a CephSMBResource of the cluster
(`foreign-service`) and that the settings block holds both samba image settings
at the frozen digests (`foreign-image`); it never writes them. It records its
attempt, then runs `ceph smb apply -i - --password-filter=base64
--password-filter-out=hidden` with the resource as JSON on stdin, its bound
passwords base64-encoded in memory, and reads each one with
`ceph smb show <name> --password-filter=hidden`; no password reaches an
argument, a record, evidence or a diagnostic. An answer that is not one
successful result for the resource refuses `smb-result` without quoting the
manager, whose answer can echo its input. A resource without this operation's
attempt record, or one this operation applied that is gone or changed, refuses
`smb-identity`; Bootwright never adopts a foreign SMB resource. The remedies of
these refusals name only corrections outside Bootwright followed by an apply
with the same input, or a destroy before a changed CephSMBResource, because
a failed apply continues only with the input it froze
([state machine](state-reconciliation.md#state-machine)). The readback compares
every admitted leaf after the manager's defaults (a share's name defaults to
its ID, `readonly` false, `browseable` true, `restrict_access` false,
`cephfs.path` `/`, `cephfs.provider` `samba-vfs`, an omitted `subvolumegroup`
or `subvolume` empty, a source's `source_type` `resource`, a login entry's
`category` `user` and `access` `read`), requires each leaf admission refuses to
be unset and ignores leaves Bootwright does not author. Observation of an
applied resource refuses `smb-identity` if a realized leaf has changed. An SMB cluster, join
auth or users-and-groups resource is ready once it reads back equal; the SMB
manager generates the `smb.<cluster_id>` service only when the cluster has a
share, so a share is ready only when, in addition, that service runs its
daemons, as many as the placement count or else one per placement host, on the
SMB cluster's hosts with the frozen samba image, and each `public_addrs`
address of a clustered SMB cluster accepts TCP port 445 from the bootstrap
host. The apply proof reads no daemon, since the daemons follow the effect;
while it waits for a share's daemons, and when it observes a share, a daemon of
its `smb.<cluster_id>` service on a host outside the frozen hosts, or a daemon
of an undeclared `smb` service, refuses `foreign-service`. A share not ready
within 900 seconds refuses `smb-directory` for an
active-directory cluster, whose daemons join the directory before they start,
and `smb-unavailable` otherwise. The core request lists each declared SMB
cluster's `smb.<cluster_id>` service with its hosts among the services other
blocks execute, so core observation tolerates exactly those daemons.

### Object gateway

A CephObjectGateway's realm, zone group, zone, zone placement and rgw service
are realized by its gateway block `ceph-gateway-<gateway>`, which runs its
three phases only on the bootstrap host, after the firewall check below when an
ingress fronts its rgw service. Every `radosgw-admin` call that reaches the
configuration store creates the shared `.rgw.root` pool when it is absent, so
`gateway_zone` first proves the cluster's ownership record and FSID and
`radosgw-admin` itself (the verified `ceph-common` package and the hash its
record holds, `artifact` when it changes), then proves `.rgw.root` absent or
under the cluster's `.rgw.root` claim (owner and FSID), which every gateway of
the cluster shares, through monitor commands only,
and writes that claim before any `radosgw-admin` call; while `.rgw.root` is
absent no `radosgw-admin` call runs before every name proof passes. A realm,
zone group or zone of the gateway's names without its creation record, a
recorded one that is gone or now names another ID or realm, or a `.rgw.root`
without the claim refuses `object-realm-foreign` before any create and before
the gateway's own record is written, so renaming a refused name applies; the
refusal sends a recorded one that is gone or changed to `bootwright destroy`.
A name is adopted only under the attempt record written before its create. The phase creates the realm, then the zone group and zone with
`--master` and never with `--default`, records each native ID, and adds the
zone to its zone group once when a lost response left it outside.
`gateway_placement` binds the declared pools to the zone's `default-placement`
with one `zone placement modify` naming only the differing pools, refuses
`object-zone-pools` when the zone names a pool outside the gateway's derived
and declared set or its placement still differs, records the placement, and
only then commits the period with `period update --commit`; a derived pool the
zone does not name is accepted. `gateway_service` runs only after that commit
and applies the rgw document in one `ceph orch apply -i -` stream, with the
same inputs, attempt, readback and completion records as a service unit.
Readiness needs the committed period holding the zone, every record, the
placement count of `rgw` daemons running on the frozen Ceph image and an HTTP
status line from each daemon's frontend port, probed from the bootstrap host; a
readiness timeout names `rgw@rgw.<id>` and `http@rgw.<id>`. S3 requests are the
operator's acceptance. Observation never writes and never calls `radosgw-admin`
while `.rgw.root` is absent; evidence carries the zone ID, the endpoint FQDN,
each daemon's host, name and service, and an `endpoint` member holding whether
the terminating service answered and, with TLS, the SHA-256 of the leaf it
served, never zone keys, a stored specification, TLS material or user data. The block never reads or creates an object user
(cephadm's own `dashboard` user is tolerated), and the block retires only with
the cluster's hosts.

The gateway request carries the TLS bindings of its rgw service or of the
ingress that fronts it as Secret references only, and the ingress document
after the rgw document. Before an apply registers, the bound certificate must
name the endpoint FQDN in its subject alternative names (a DNS name or a
matching wildcard), or the apply refuses naming the Secret. The certificate is
bound to every operation of the block and the private key to apply only; the
worker normalizes the documents with placeholder leaves, splices the leaves
into the one `ceph orch apply -i -` stream in memory, and keeps them out of
every record, argument and result. A stored service whose leaves differ from
the bound Secret's refuses `object-endpoint-certificate`; one whose exported
specification omits them is accepted. With an ingress, the frozen
`container_image_haproxy` and `container_image_keepalived` settings must hold
before any record is written (`foreign-image`), haproxy and keepalived run on
those images, and the endpoint is the virtual IP at `frontend_port`. Endpoint
readiness opens TLS with SNI equal to the endpoint FQDN, requires the served
leaf's SHA-256 to equal the bound certificate's and an HTTP status line, and
each ingress passes the virtual IP holder proof below; a
timeout names `tls@`, `vip@`, `noholder@`, `holders@`, `haproxy@` or
`keepalived@` the service. An ingress plans once its auxiliary images are
authored ([refusal table](#refusal-table)).

### Readiness

Readiness reports bounded observations of FSID, quorum, orchestrator and host
state, expected daemons, OSD membership, placement/capacity, pool protection,
filesystem/MDS state and declared service endpoints as applicable. Waits bound
time, polling, response size, cancellation and any native asynchronous work.
Timeout reports unfinished or unknown according to evidence.
Blanket warning acceptance cannot claim readiness. The core profile requires
`HEALTH_OK`, or a health whose every check is in a closed tolerated set or is a
[scoped check](#scoped-health-checks) naming nothing that holds the block. The
tolerated set holds only `CHA_ERROR_SENDING_REPORT`: IBM Call Home's egress is
the operator's network, not the cluster's state, even once the
[Call Home route](#call-home-route) is proved. A readiness timeout names the
checks still blocking in its refusal detail. A read-only observation that is
not ready reports the same entries, at most 16, as `ceph.unready`
warnings `not ready: <entry>` beside its evidence, which `diff --observe`
shows as notes; an apply or removal reports none. A manager daemon
cephadm does not report running is not ready, named beside those checks,
its container unread; an observation never refuses it, but an action needing
its mounted bundle still does. A host's daemon layout that cephadm moves while it is
observed (a listing, directory or unit file whose identity changed between its
first read and its re-proof, an entry gone after it was listed, a running
unit whose container has exited, a container that runs while its unit does not
and whose unit reads otherwise when read again, a container that appeared after
its unit files' or unit's read and whose files or unit are there when read
again, a container whose inspection failed and that a second listing still
shows, a `podman` or `systemctl` read that exited non-zero, could not start or
timed out, or an FSID directory held by another user while a singleton listed
for the host has only an empty root-owned directory or none) is observed again
and never admitted. A new attempt starts at most ten times, 3 s apart, and none
starts 60 s after the first, though the attempt then running may still wait out
its command timeouts. One that never settles is not ready, never a
contradiction: the readiness wait polls again and its timeout names
`unsettled@<host>`, while an action refuses `not-ready` and the next apply
observes again; a foreign FSID holder beside such a singleton is therefore
refused late as not ready, never admitted. An owner, mode, link, name, FSID,
content, image or unit format contradiction, native output that does not parse
or exceeds its bound, a container that runs while its unit, read again
unchanged, does not, and a container whose unit files or unit are still absent
when read again still refuse at once. Either refusal's cause names the
observation site that refused.

The core profile proves a complete placement-group count and `active+clean`
states before claiming readiness. Zero placement groups are allowed only for
initial cluster readiness before user pools; pool and client readiness require
a positive count. Native MON IDs and generated MGR IDs must map uniquely to
the declared host's short name, then agree with that daemon row's full owned
hostname and pinned image. Short-name collisions refuse before effects;
quorum alone does not replace the running MON daemon proof. OSD metadata and
daemon rows must agree on the same numeric OSD identity, owned host and exact
declared disk identity. Declared enabled IBM Call Home requires current native module
state, frozen consent and its [Call Home route](#call-home-route); declared disabled Call Home is realized as
[storage API](api/ceph.md) states. IBM license readiness applies only
where the selected image carries the IBM license contract. There the MON must
hold the `mgr/cephadm/<version>_license_<digest>` record for the selected build
whose image ID equals the runtime profile's image ID; otherwise readiness reports
`IBM_LICENSE_NOT_ACCEPTED` as blocking. Expected manager-cache lag and OSDs still
starting yield partial evidence, including an OSD the map holds that has not
booted and so reports no device identity; effective daemon configuration is
checked only after the selected OSD is running, up and in. Apply may repeat
these read-only observations within one monotonic deadline, with each remote
timeout reduced to the remaining budget. Malformed evidence, foreign identity,
configuration drift and failed reads stop immediately, except a read the
manager serves, such as the orchestrator inventory or a daemon's running
configuration, which is unfinished while it fails as the active manager
restarts.
Waiting never repeats bootstrap or service effects and never authorizes
adoption of an unowned partial cluster. An owned
partial bootstrap may continue only through its separately journaled recovery
protocol: exact frozen scope, original private output custody and proved native
postconditions select the next transition. An attempted effect with no proved
result is unknown; absence does not permit repeating bootstrap or a setter.

Status and health use domain-owned read-only inspection. They distinguish
proved completion, current readiness, degradation, unreachable targets and
unknown evidence. They neither repair the cluster nor resolve lifecycle state
implicitly. Remote probes receive only needed bound credentials through
custody. Access resolves the selected owned cluster, native tool and trust under
[the access contract](cli.md#resource-inspection-and-explicit-access). Health
inspection never mutates or reveals keys.

## Object gateway authentication

The [object gateway](#object-gateway) block realizes a gateway's LDAP sign-in
and its STS trust of web identities.

A gateway with [`authentication.ldap`](ceph-resources.md#cephobjectgateway-authentication)
carries in its request the LDAPServer's name and the Secret references of its
bind password and optional trust bundle, never their values, and its rgw
document carries the derived `spec.config` options and the three
`custom_configs` mount paths, only `ldap.conf` with its frozen content. The bind
password and the CA bundle are bound to `gateway_service` only, never to an
observation or removal. The worker normalizes and records the document with the
placeholders `bootwright-bound:/custom_configs/0/content` and
`bootwright-bound:/custom_configs/2/content` and splices the leaves into the one
`ceph orch apply -i -` stream in memory, as it does the TLS leaves. Readback
compares each stored leaf of a service this operation's attempt record covers
with the held one (`hmac`), or, holding none, requires a string, then puts the
placeholder back before any record or comparison; a stored leaf other than the
Secret's refuses `object-auth-credential`, naming the service and pointer and
redacting the value, and a stored service without a leaf is a `foreign-service`.
Before the rgw service's first attempt, `gateway_service` reads `ceph config
dump` and refuses `object-auth-config`, naming each option and section, when
any frozen option is already set at `client.rgw.<service_id>` or a daemon's
section below it, so no value this operation did not write is adopted.
Readiness and observation then need each frozen option once at that section,
without a mask and with its frozen value (`ldap@rgw.<id>` while cephadm has not
set it, `object-auth-config` for another value, section or mask); each running
rgw daemon's `ceph config show client.rgw.<daemon> <option>`, served by the
manager, reading every frozen option (`ldap@rgw.<id>` until it does); and its
`rgw_s3_auth_order` still holding `local` and `rgw_s3_auth_use_rados` true or
unset, else `object-auth-config`, because that is the local-user fallback.
Readiness never contacts the directory. Once the gateway reads ready, an apply
asks every rgw host concurrently, in the phase `gateway_auth_mounts`, to prove
from Podman that each running container of the service, attributed by the
daemon directory its `/etc/ceph/ceph.conf` mount names, mounts each derived file
from `/var/lib/ceph/<fsid>/custom_config_files/rgw.<daemon>/`, each a regular
file with one link owned by the image's ceph user (167) with mode 0600 and the
SELinux label of the daemon's keyring, `ldap.conf` holding its frozen bytes, and
was started after every file was written; the round answers counts only, never
a path or byte, and readiness waits on `mount@rgw.<id>` until the placement
count proves.

The Ceph core's `SecretLeaves` port declares the LDAP bind password, optional
directory CA bundle and STS key of each gateway that places them. An
[update member](state-reconciliation.md#update-member) uses the current
version of each leaf and a keyed SHA-256 HMAC of its pinned version, with one
fresh key per attempt. The key, digests and material stay out of argv,
evidence and records. Removal reads none of the three leaves.

The worker proves the cluster, gateway records and owned service before
comparing the stored service's authentication leaves against the current
and pinned values. An unrecognized value refuses `object-auth-credential`,
and a missing leaf refuses `foreign-service`. A pinned service is replaced
with the frozen document and its current leaves through `ceph orch apply
-i -` on stdin, then read back. Before an STS update redeploys, it waits for
the configuration database to report the current key at the owned service
section. A foreign value, mask or daemon override refuses.

When the service changed or its daemons still hold an earlier value,
`gateway_redeploy` asks cephadm to redeploy the service and waits up to 480
seconds for every placed RGW daemon to run in a new container. Readiness
proves every LDAP mount, including the bind password and optional CA file
by keyed digests, and reads the STS key from the configuration database and
each running RGW daemon. The read-only observation reports `completed`
when those reads prove the current values and the gateway is ready,
`pinned` when the stored service and every placed daemon still prove the
pinned values, and `partial` while they differ. An interrupted update with
an already current service resumes at redeployment or readiness as those
proofs require. Bootwright does not bind to the directory to test the new
password.

A gateway with [`authentication.sts`](ceph-resources.md#cephobjectgateway-authentication)
carries in its request the Secret reference of its key and the name and
`issuerURL` of each OIDCProvider it lists, and its rgw document carries
`rgw_s3_auth_use_sts: "true"` but never `rgw_sts_key`: the worker places
`bootwright-bound:/spec/config/rgw_sts_key` in the normalized document and in
the inputs, attempt and completion records, and splices the key into the
service document only when it applies or updates that document. Readback compares the stored
key with the held one, or in observation requires 16 letters and digits, by
`hmac`, and refuses `object-auth-credential` otherwise; the key is never
compared with `==`, never recorded and never in a refusal, and every native
diagnostic of a command whose output may hold it (`ceph config dump`, `ceph
config show`) redacts it. The foreign-entry check before the first attempt
covers `rgw_sts_key` and `rgw_s3_auth_use_sts` by name. Readiness and
observation need `rgw_s3_auth_use_sts` once with its frozen value and
`rgw_sts_key` once equal by `hmac` to the stored service's key, which
`gateway_service` proved equal to the bound one (`sts@rgw.<id>` while cephadm
has not set them, `object-auth-config` naming option and section only for
another value, section or mask); each running daemon reading both, its key
equal by `hmac` (`sts@rgw.<id>` until it does); and its `rgw_s3_auth_order`
holding `sts` as well as `local`, else `object-auth-config`. An STS-only gateway
mounts no file, so no `gateway_auth_mounts` round runs. Readiness never
contacts the identity provider, and Bootwright never calls RGW's IAM API.

## Management gateway

The management gateway unit `ceph-service-<cluster>-mgmt-gateway` runs its
apply phase only on the bootstrap host, after the firewall check below on each
host of its keepalive-only ingress when it declares a `virtual_ip`. Before any
write it proves the cluster's ownership record and FSID and reads, never
writes, the frozen `container_image_nginx` setting and, with its ingress,
`container_image_keepalived` (`foreign-image` names one the settings block no
longer holds). The gateway's bound `ssl_cert` and `ssl_key` are placeholders in
the normalization input, the inputs record and every attempt and completion
record; the leaves are spliced in memory into the one `ceph orch apply -i -`
stream, the ingress document first, so the gateway document is never applied
without its bound leaves. The private key is lent to that apply phase alone,
the certificate also to every observation and removal. Stored leaves follow
the monitoring credential rule above (`service-credential-foreign`), and
without a binding cephadm signs the certificate. Readiness needs both
documents completed, the `mgmt-gateway` and `keepalived` daemon counts running
on their frozen images, and an endpoint proof from the bootstrap host: the
virtual IP at the gateway `port` (TLS name the address, the `Host` header
bracketing an IPv6 one), else every running gateway daemon at that port with
TLS name its host. Each endpoint must serve, with a binding, a leaf whose
SHA-256 equals the bound certificate's, and then an HTTP status line. Without
a binding, the worker retrieves `cephadm_root_ca_cert` through native
`orch certmgr cert get` over the verified administrative channel and checks
the chain, validity and TLS identity against that CA alone before sending HTTP.
A generated certificate lacking the endpoint identity remains not ready; supply
an operator certificate covering every endpoint or use a covered virtual IP.
Evidence's `endpoint` holds that SHA-256 once every endpoint passed, or without
a binding the SHA-256 of the cephadm-signed leaf the first endpoint served, and
the coordinator refuses `evidence` for any other digest of a bound unit. A
readiness timeout names `mgmt-gateway@mgmt-gateway`, `keepalived@ingress.<id>`,
`tls@mgmt-gateway`, `http@mgmt-gateway` and `standby@mgmt-gateway` beside the
blocking health checks. For the gateway Bootwright writes no dashboard setting
and runs no `dashboard` or `mgr module` command.
cephadm sets the standby options after the daemons deploy, so readiness waits
until `config get mgr` reads `mgr/dashboard/standby_behaviour` as `error` and
`mgr/dashboard/standby_error_status_code` as `503` (each the MON's bare one-line
answer, which ignores `--format`; another form is `native-output`), and no
standby redirects to the active manager.
Removing a gateway daemon resets both (cephadm's `post_remove`), and nothing
sets them again until `ceph orch reconfig mgmt-gateway` marks the daemons for
cephadm's post-deploy pass. The cluster's dashboard phase keeps its own
publication and readback.

A running management gateway turns on cephadm's monitoring security, which
puts Prometheus and Alertmanager behind basic authentication, with the login
`admin`/`admin` for a service cephadm holds none for. So that a cluster never
serves that default, the unit's first apply claims a login for each listed
`prometheus` or `alertmanager` before the gateway deploys, while the unit's
attempt record is absent, it sets the user `admin` and a
generated password of 32 login-alphabet characters with `orch <service>
set-credentials -i -`, on standard input only, replacing any default an earlier
Prometheus deploy stored. Cephadm keeps it until the read below captures it.

When the unit's
frozen `monitoring` lists `prometheus` or `alertmanager`, its apply runs, after
readiness on the bootstrap host, `orch <service> get-credentials` over the
verified administrative channel for those services only, because that command
stores the default `admin`/`admin` for a service cephadm holds no login for.
A recorded, non-removal observation proving the unit ready asks only when
`orch ps` shows a daemon proving cephadm already stores each login; otherwise
it reads and recaptures none. A login that still holds cephadm's default is
replaced with `bootwright cluster update-admin-creds --name <cluster> --login
prometheus,alertmanager`. A `user` or
`password` that is not a nonempty string, or an empty answer (security off),
refuses `material`; one outside 1 to 128 visible ASCII characters other than
`&`, `<` and `>` refuses `monitoring-login-unsupported`, naming the service and
member, never the value, with the remedy `ceph orch <service>
set-credentials`. The logins reach only the produced output `monitoring`, the
canonical JSON `{"<service>":{"password","user"}}` of exactly those services,
never evidence, a refusal, a record or a diagnostic. A unit listing neither
service, and a removal's observation, declare no output.

### Management sign-on

A [CephSignOn](ceph-resources.md#cephsignon) signs users in to the management
gateway through oauth2-proxy and one OIDCProvider in its own block
`ceph-signon-<cluster>`, implementation `ceph.SignOnImplementation`. cephadm
turns the gateway's sign-on on exactly while an oauth2-proxy daemon exists and
reconfigures the gateway, Grafana, Prometheus and Alertmanager itself, so their
blocks and requests do not change. The block depends on the cluster, image,
settings and management gateway unit blocks, claims no host, and runs on the
bootstrap host as a core service unit of type `oauth2-proxy`: the cluster
creation proof's frozen request with the sign-on's one oauth2-proxy document,
its bindings and the gateway target (its hosts, port, virtual IP, endpoint
name, daemon count, whether it fronts Grafana, and the certificate SHA-256 its
own apply proof reports). The owner and FSID are the cluster creation proof's
operation, never the operation that runs the sign-on block. Its deadline is
apply 5580 s (seven native calls and one readiness wait) and observe 1380 s
(the observation, one gateway route round and, when configured, one proxy
policy round). A restricted apply or resume reserves one more native call
and one readiness wait for withdrawal.

While sign-on is on, cephadm turns off Grafana's login form and Prometheus and
Alertmanager basic authentication, so their local logins gate nothing until
[`cluster sign-on suspend`](cli/cluster-sign-on.md); every user the identity
provider signs in for the sign-on's client reaches Prometheus and Alertmanager,
silences included, so the operator restricts that client to Ceph operators in
the provider when no `access` policy is declared. With a policy, OAuth2
Proxy admits only a matching group or mapped role through the gateway and
disables JWT bearer sign-in. The policy does not replace role assignment in
the dashboard, Grafana's fixed Viewer mapping, or RGW authorization. The plan
states the applicable audience and local-login impacts.

Its apply, in order:

1. Before any effect, each oauth2-proxy host reads, read-only and concurrently
   within one 120 s call, `<issuerURL>/.well-known/openid-configuration`: one
   HTTP/1.0 request without a proxy, following no redirect, at most 64 KiB in
   15 s, over TLS verified against the OIDCProvider's trust bundle alone, or
   the host's system store without one, its host name checked. A 200 JSON
   document whose `issuer` is exactly `issuerURL` and whose
   `authorization_endpoint` is an absolute `https` URL passes; otherwise the
   block refuses `sign-on-provider-unreachable`, naming the host, the stage
   (`dns`, `connect`, `tls`, `status <n>`, `content`, `issuer-mismatch` or
   `oversize`) and the issuer URL, never a byte of the bundle or the answer.
   Each host returns only the origin (scheme, host, port) of that
   authorization endpoint; hosts that read different origins refuse
   `sign-on-provider-unreachable` naming them, and this apply's enforcement
   proof compares the gateway's redirect with the one origin.
   oauth2-proxy discovers its issuer when it starts and exits when it cannot.
   The container adds the bundle to its image's own trust store, so the host
   check approximates the container's trust; the readiness proof that every
   proxy daemon kept running closes the gap.
2. The unit's one `ceph orch apply -i -` stream: the check reads, never
   writes, `container_image_oauth2_proxy`, and an oauth2-proxy service without
   this operation's attempt record refuses `foreign-service`. The proxy's five
   bound leaves (`client_secret`, `cookie_secret`, `ssl_cert`, `ssl_key` and
   `/custom_configs/0/content`, the OIDCProvider's trust bundle) are lent to
   the apply only and spliced in memory, as the gateway's are. Their
   placeholders pass cephadm's spec validation, so the `cookie_secret` one
   holds 32 bytes; a bound `cookie_secret` that validation refuses, neither
   16, 24 nor 32 bytes after URL-safe base64 decoding when it decodes, else as
   text, refuses `material` before any effect. The bundle reaches the
   container only through the document's `custom_configs` entry, which
   cephadm mounts at `/etc/pki/tls/certs/oauth2-proxy-idp-ca.pem`; no plan,
   record, argument, evidence or diagnostic carries a bundle or secret byte or
   a hash of one. When `access` is declared, the document passes one unsplit
   `--allowed-group` argument per value, `--oidc-groups-claim`, and
   `--skip-jwt-bearer-tokens=false` through cephadm's
   `extra_entrypoint_args`. Raw entrypoint arguments remain prohibited in
   authored input. If cephadm's normalization changes the policy, the block
   refuses `sign-on-access-unproved` before applying the proxy.
3. Each proxy host proves read-only, in concurrent rounds of at most 120 s,
   10 s apart, within a 600 s window, that every running oauth2-proxy
   container of this cluster there skips no identity provider certificate
   verification: neither its arguments (`--ssl-insecure-skip-verify`) nor its
   environment (`OAUTH2_PROXY_SSL_INSECURE_SKIP_VERIFY`) nor the
   configuration file its `--config` argument names, read through its mount
   beneath `/var/lib/ceph/<fsid>/` without following a link, sets the skip (a
   line naming the key other than as its bare assignment leaves the daemon
   unproved), and, with a bound bundle, its CA mount holds exactly that
   bundle. A skip refuses `sso-unverified`, naming the host, the daemon and
   whether the argument, environment or configuration skips. Each running
   proxy must also carry the exact frozen policy arguments without a request
   exemption when a policy is declared. A restricted proxy's mounted
   configuration must predate its container start. If the proxy proof fails
   with a policy declared, the block withdraws the owned proxy and proves
   local sign-in using the same removal and readiness checks as suspension.
   An uncertain deployment readback takes the same withdrawal path. The
   `sign-on-access-unproved` refusal states whether withdrawal was proved.
   A first apply that withdrew its completed native service requires destroy
   and a fresh apply after correcting the cause.
   Without a policy, the window's exhaustion refuses `not-ready`. Observation of an
   active sign-on reports `access@oauth2-proxy` pending if a declared policy is
   no longer proved.
4. Each management gateway host proves, in the same kind of rounds within its
   own 600 s window, that every running gateway container renders the
   protected sign-on routes, whatever the
   [gateway sign-on headers](#gateway-sign-on-headers) record selected: in the
   `external_server.conf` it mounts, no location but `/` proxies
   `dashboard_servers`, and `/` signs every request in with `auth_request
   /oauth2/auth;`, sends only the token oauth2-proxy answered
   (`auth_request_set $token $upstream_http_x_auth_request_access_token;`,
   `proxy_set_header X-Access-Token $token;`) and its only Cookie header is
   `proxy_set_header Cookie "";`, and, when the gateway fronts Grafana,
   `/grafana` signs every request in, its only role header is
   `proxy_set_header X-WEBAUTH-ROLE "Viewer";` and no statement names
   `$http_x_auth_request_role`. A gateway that still lacks a route when the
   window closes refuses `sign-on-unprotected`, naming the host and the route
   and, when this build's record selects no correction for it, that this
   build cannot correct the image's gateway template, which then never gets
   sign-on; otherwise the remedy is to realize the gateway with this build
   (destroy, then a fresh apply). The dashboard's single sign-on is never
   enabled over an unprotected gateway.
5. The bootstrap host runs the block's one dashboard write, `ceph dashboard sso
   enable oauth2`, only when `mgr/dashboard/sso_oauth2` is not already true and
   once `ceph orch ps --daemon_type oauth2-proxy` lists a running daemon, which
   the enable requires; until then it asks again 10 s apart within a 600 s
   window, whose exhaustion refuses `not-ready`. Then it reads the option back.

#### Sign-on readiness

Before enabling or resuming sign-on, its frozen firewall dependencies must
each prove the exact listener restriction ready. If every declared controller
address is outside the sources, the plan also freezes the manager addresses
to probe from the controller. A successful connection, missing route or probe
error refuses `ceph.sign-on-firewall-unproved` before sign-on changes
(`TestSignOnRefusesBeforeEnablingWhenARestrictionHasNoReadyProof`,
`TestSignOnRefusesWhenItsNegativeDashboardProbeConnects`). A timeout, reset or
refused connection supplements the firewall read-back. When the controller
is an allowed client or its source cannot be determined from declarations,
the firewall read-back supplies the proof.

Readiness needs the placed `oauth2-proxy` daemons running on their frozen
image, each one seen running by cephadm's last refresh at least 30 s after it
started (cephadm's own clock, so it did not exit on discovery), the option true,
read and never written (`dashboard sso status` is never run, because it answers
EPERM without python3-saml), every running gateway container still rendering
the protected routes, and the enforcement proof. That proof, run from the
bootstrap host against the virtual IP, else every running gateway daemon at
its own address, at the gateway port (as many as the gateway's placed count), sends an unauthenticated `GET /` with no cookie or authorization header
over TLS pinned to the gateway certificate's SHA-256. It passes only on the
answer the pinned image's templates give when sign-on is enforced: nginx's
`auth_request /oauth2/auth` answers 401, `error_page 401 = /oauth2/sign_in`
hands the request to oauth2-proxy, and with `skip_provider_button= true`
oauth2-proxy answers a 302 to the issuer's authorization endpoint
(`templates/services/mgmt-gateway/external_server.conf.j2`, `location /`;
`templates/services/oauth2-proxy/oauth2-proxy.conf.j2`), so the apply's proof
accepts exactly a 302 whose `Location` is an `https` URL on the origin of the
authorization endpoint its discovery read, lent to each readiness
observation. An observation no apply lent that origin accepts a 302 to an
`https` URL on no host the gateway answers as (its endpoint name, virtual IP
and probed daemons), since only oauth2-proxy sends a client off the gateway.
Any other answer, the dashboard's own page included, stays pending, never a
pass.
Evidence's `sso` is then `"oauth2"` and its `endpoint` holds the pinned
SHA-256 once every endpoint passed. A readiness timeout names
`oauth2-proxy@oauth2-proxy`, `stable@oauth2-proxy`, `sso@oauth2-proxy`,
`route@mgmt-gateway`, `tls@mgmt-gateway` and `enforce@mgmt-gateway`. Any end of the readiness wait but a ready
observation turns the dashboard's single sign-on back off on the bootstrap
host, `dashboard sso disable` unless the option already reads false, read back
false, asked again 10 s apart within 600 s while the host answers not-ready.
A wait that names any `route@mgmt-gateway`, `tls@mgmt-gateway` or
`enforce@mgmt-gateway` entry then refuses `sign-on-unenforced`, its native
error saying the dashboard's single sign-on is off again and local dashboard
sign-in works; any other keeps its own refusal. A disable the dashboard
refuses refuses `sign-on-unenforced` naming the dashboard as still in OAuth2
single sign-on and its answer, and a disable that cannot be proved names the
dashboard as possibly still in OAuth2 single sign-on.
Observation reads the daemons, their stability, the option and the
enforcement proof once and, once those read ready, one gateway route round:
a gateway re-rendered without the protected routes reads not ready with
`route@mgmt-gateway` pending. A suspended block's observation runs no route
round. cephadm's only dashboard
single sign-on write disables it when it removes the last running oauth2-proxy
daemon, so observation then reads the block not ready, unless
[`cluster sign-on suspend`](cli/cluster-sign-on.md) removed it: a suspended
block observes that the proxy and the single sign-on stay off and reads
present, never drift, and `cluster sign-on resume` runs this apply protocol
again over the frozen request. The block's suspension operations are
`suspend_prepare` (1380 s), `suspend` (3600 s) and `resume` (5580 s); their
evidence is `ceph-signon-suspension-v1`, closed `version`, `request`, `state`
(`prepared` or `suspended`), `changed` and `baseline`. The block retires
offline with its cluster's hosts; while the hosts survive its removal refuses
[`ceph.hosts-survive`](cli/stops.md) ([B491](milestones/m2.md#b491)), and destroy leaves the
dashboard's single sign-on setting to whole-cluster retirement. A sign-on
added after its cluster's apply is a [sign-on addition](#sign-on-addition).

### Sign-on addition

The addition freezes the original firewall blocks as prerequisites. It refuses
`ceph.sign-on-unaddable` if the lineage lacks any matching source restriction.
The original firewall requests remain byte-identical
(`TestASignOnAddedToTheObservabilityExampleAddsOnlyItsBlock`).

A cluster that declares a `mgmt-gateway` and sets `spec.images.oauth2_proxy`
delegates `oauth2-proxy` on every one of its hosts in its core request,
whether or not a CephSignOn names it
([delegated services](ceph-native-api.md#delegated-services)), so
a sign-on declared on day one and one added later leave the cluster, host,
image, settings and gateway requests the same. The cluster block's
observation (`ceph orch ps`) owns a running proxy only through the sign-on
block's own unit attempt record and refuses any other as `foreign-service`; a
retained host's removal admits an oauth2-proxy directory under the cluster's
FSID on any host, as it admits every delegated service's.

A CephSignOn added to a cluster an earlier apply completed is an
[additive apply](state-reconciliation.md#additive-apply): the storage
capability admits the sign-on block only when that lineage installed the
cluster and its management gateway unit, its image block froze the same
`container_image_oauth2_proxy` reference the sign-on names, and it holds no
sign-on; otherwise it refuses `ceph.sign-on-unaddable`. The added block runs
the same request a day-one sign-on freezes, its dependencies (the cluster,
image, settings and gateway unit blocks) frozen as prerequisites, and the lineage's one destroy retires it with its cluster's
hosts. A cluster applied without `spec.images.oauth2_proxy` gains a sign-on
only through destroy and a fresh apply, because adding the image changes its
image, settings and host blocks.

## Grafana routes

A management gateway unit whose frozen `monitoring` lists `grafana` owns up to
two cephadm template overrides, each when the
[artifact specialization catalog](../.agents/knowledge/version-specializations.md#ceph-gateway-grafana-sessions)
selects it: `mgr/cephadm/services/mgmt-gateway/nginx.conf` and
`mgr/cephadm/services/mgmt-gateway/external_server.conf`, each through an
attempt and a completion record named after its key. The first opens
Grafana's upstream with `ip_hash;`, so each client address reaches one Grafana
and keeps the session that Grafana issued. The second forwards the client's
`Host` in the `/grafana` location outside the template's oauth2-proxy branch,
whose own native branch already sets it, so Grafana's cross-origin check compares the
address the browser signed in at and nginx sends one Host header. Every other
byte stays native. When a Grafana fails, nginx sends its clients to another,
where they sign in again, and a Grafana that returns takes back the client
addresses that hash to it. The gateway block's plan states this impact
whenever the unit fronts Grafana. Each template is overridden only when its
own exact defect anchor is witnessed: a template that lacks its anchor, holds
it twice or already routes Grafana keeps its native bytes, and an image that
fixed one template keeps the other's override. No digest, release or tag
selects them.

Both follow the [monitoring template](#monitoring-scrape-templates) protocol
and its `monitoring-template-identity` refusal: the unit's check proves them
before any write, its apply completes each selected override before the
gateway's `ceph orch apply -i -` stream, so a gateway cephadm deploys after
the stream renders with them, and readiness needs each one completed. The
overrides reach a gateway block this build runs: a fresh apply, or the
continuation of an operation whose gateway block has not completed. A gateway
block an earlier build completed is not run again, so its cluster keeps the
native templates and nothing changes them implicitly; it takes the overrides
only when its context is realized afresh (`bootwright destroy`, then
`bootwright apply`), since a gateway's per-resource removal is
[B491](milestones/m2.md#b491)'s.

Inside the unit's readiness wait, once an observation reads the unit ready
(its placed gateway daemons running and its endpoint served), the bootstrap
host names the selected overrides, and then each round, called concurrently
on every gateway host, proves read-only how many running `mgmt-gateway`
containers of this cluster there serve each selected route: the files each
container mounts at `/etc/nginx/nginx.conf` and
`/etc/nginx_external_server.conf`, read beneath `/var/lib/ceph/<fsid>/` without
following a link, owned by root or by the container's user and writable by
their owner alone, hold `ip_hash;` in Grafana's upstream, or exactly one
`proxy_set_header Host $host;` in its location, and the container started after
both were written, because a file bind mount keeps the inode a container
started with and a reconfigure rewrites the files before it restarts the
daemon. A running daemon without a selected route, as one cephadm rendered
before the manager held the stored overrides, makes the bootstrap host run
`ceph orch reconfig mgmt-gateway` once in that apply. cephadm schedules the
action durably and coalesces a repeat, so the request keeps no record. Until
the placed gateway count serves every selected route the wait goes on, within
its own deadline, and its timeout names `route@mgmt-gateway`. No file byte or
path leaves a host.

Removal follows the monitoring templates: the overrides and their records stay
until whole-cluster retirement. A gateway that stops listing `grafana`, or an
artifact that no longer selects an owned override, while that override remains
refuses `monitoring-template-identity`.

The same `external_server.conf` override also carries the
[gateway sign-on headers](#gateway-sign-on-headers) corrections when they are
selected, so the gateway owns at most one override per template file.

## Gateway sign-on headers

Every management gateway unit corrects two lines of cephadm's
`external_server.conf` template, each inside its `{% if enable_oauth2_proxy %}`
branch, which renders only while a [CephSignOn](#management-sign-on)'s
oauth2-proxy runs, so the lines are inert without one and a sign-on added
later finds them in place; each is applied when the
[artifact specialization catalog](../.agents/knowledge/version-specializations.md#ceph-gateway-sign-on-headers)
selects it:

- the dashboard location `/` gains `proxy_set_header Cookie "";`, so no client
  cookie reaches the dashboard. In OAuth2 mode the dashboard reads a `token`
  cookie before the gateway's `X-Access-Token` header and decodes it without
  checking its signature, so a signed-in user could otherwise present a forged
  token naming the local `admin`
  ([the reproduction](../.agents/knowledge/ibm-ceph-sign-on.md#forged-dashboard-token));
- when the unit also fronts Grafana, the `/grafana` location sends
  `proxy_set_header X-WEBAUTH-ROLE "Viewer";` in place of the client's own
  `X-Auth-Request-Role` header, so no signed-in user chooses their Grafana
  role. Every user the identity provider signs in is a Grafana Viewer.

Each correction is applied only when its own exact anchor is witnessed: the
dashboard location opens with its `proxy_pass`, sets no Cookie header and
holds the template's one `X-Access-Token` line in its one oauth2-proxy branch;
Grafana's location holds the template's one client-role line there and sets
no other role. A template that lacks an anchor, holds it twice or already sets
the header keeps that line native, and no digest, release or tag selects
them. A dashboard location whose only Cookie header is already the empty one
inside its branch witnesses no defect; one that sets any other Cookie header
is an unknown shape, never a fixed one, so the template stays native and a
CephSignOn's route proof refuses it. The selected corrections join the [Grafana routes](#grafana-routes)
host correction in the one owned `external_server.conf` override, applied in
that order, under the same records, check, completion before the stream and
removal. A gateway override an earlier build completed without them keeps its
bytes and refuses `monitoring-template-identity` on its next run; realize the
context afresh to take them.

The gateway's own route proof counts only the lines it renders without a
proxy (the Grafana routes). A CephSignOn's block proves the protected sign-on
routes in the file each running gateway container mounts at
`/etc/nginx_external_server.conf`, whatever this record selected, before it
enables single sign-on, in its readiness and in its observation
([management sign-on](#management-sign-on)): the dashboard location's one
`auth_request /oauth2/auth;` and its only Cookie header
`proxy_set_header Cookie "";`, and, fronting Grafana, Grafana's one
`auth_request /oauth2/auth;`, its only role header `proxy_set_header
X-WEBAUTH-ROLE "Viewer";` and no `$http_x_auth_request_role`. Statements are
compared with comments dropped and whitespace collapsed; a location that nests
a block, names `include` or `satisfy`, or holds a `#` inside quotes is never
proved.

### Dashboard and monitoring listener sources

A managed cluster that declares both a management gateway and
`spec.images.oauth2_proxy` publishes
[auth-bypass listeners](security.md#listener-exposure) whether or not a
CephSignOn names it. The dashboard uses the manager placement. The Prometheus
manager module uses that placement when Prometheus is declared. Prometheus,
Alertmanager and Grafana use their own placements and declared or default
listener ports
(`TestACapableCephClusterPublishesBypassListenersOnTheirOwnHosts`). Browser
clients enter through the management gateway.

Sources are the declared addresses of the serving hosts, the gateway hosts
and its virtual IP, and the bootstrap host. A CephConsumer adds the Machines in
its frozen cluster request to the Prometheus manager module's sources. The
plan derives host prefixes from declared addresses. Every serving Machine
needs a [managed firewall](managed-os.md#listener-source-restrictions).
`firewall.listener-unenforceable` names the Machine, publisher, ports
and input remedies before registration
(`TestAnAuthBypassListenerOnAnExternalFirewallRefusesBeforeRegistration`).

The cluster and its sign-on depend on those firewall blocks, so the
restrictions are in effect before the sign-on starts and remain until the
cluster retires. Suspending sign-on keeps the restrictions. This closes the
direct browser route through which the native dashboard could bypass the
gateway's authentication.

## Monitoring scrape templates

The monitoring request freezes `scrapeIngress`, a map of every admitted native
ingress service name to `http` for HAProxy statistics or `drop` for
`keepalive_only`. It is derived from all cluster service intent, including
services deployed after monitoring; admission refuses statistics TLS overrides.
Without Prometheus no map is carried. The map changes no public input.

The [artifact specialization catalog](../.agents/knowledge/version-specializations.md#ceph-monitoring-plaintext-exporters)
owns qualification of a native template that incorrectly renders secure-stack
scrapes as HTTPS for plaintext exporters. Its pure rendering seam inserts
HTTP target relabels for NFS and SMB and exact mapped HAProxy ingress labels,
and drops only the mapped keepalive-only ingress labels. On the same qualified
artifact, an HAProxy template insertion enables `/metrics` for exactly those
mapped services when native `enable_stats` is unset or false; the statistics UI,
its authentication and unlisted services retain native behavior. Unlisted ingress,
other scrape targets, discovery authentication and TLS, Alertmanager,
federation and remote write retain their native bytes. Any unfamiliar source
fingerprint keeps the native template; no release string selects a variant.

The general monitoring worker owns a required override at
`mgr/cephadm/services/prometheus/prometheus.yml` through
`monitoring-template-attempt.json` and `monitoring-template-complete.json`.
The HAProxy override at `mgr/cephadm/services/ingress/haproxy.cfg` has separate
`monitoring-haproxy-attempt.json` and `monitoring-haproxy-complete.json` records
under the identical protocol. Both complete before any monitoring service
apply. When the cluster declares monitoring, each block with an ingress
waits for the monitoring unit's `ingress-override` provision
(`TestNFSIngressWaitsForMonitoringTemplatesWithoutACycle`,
`TestTheObjectGatewayWaitsForTheMonitoringOverride`). A management gateway
needs that provision whenever monitoring is declared
(`TestGatewayUnitDependsOnMonitoringUnit`).
Before any monitoring service apply, it binds the recovery scope, held image
ID, native source digests and desired template digest, records the attempt,
rechecks the native key and sets it through stdin. Exact readback precedes
completion and settles a lost reply. Absence is retryable only for an
incomplete matching attempt. A pre-existing unowned override, even identical,
a host-specific override, a changed intent or a missing or changed completed
value refuses `monitoring-template-identity`. Observation only reads these
proofs. An owned override whose artifact no longer selects the correction
also refuses; it must not mask a changed native template on upgrade.
Native config-key provides no compare-and-set contract; concurrent external
administrators must not edit this key during the operation.

The core request `Version` in `internal/storage/ceph/requests.go` is part of
its content digest, so an operation admitted by an earlier build requires its
original executable for continuation or removal. A separate operator repair of an existing cluster
must retain its own scoped evidence, preserve lifecycle records, reconfigure
Prometheus and verify active scrape health. Stored template readback alone
proves no daemon has reloaded. Inactive alert rules are definitions, not
firing alerts; they do not authorize certificate changes.

## Dashboard and client-data test

After readiness, a dashboard phase on the bootstrap host enables the Ceph
dashboard; bootstrap keeps skipping the dashboard and the monitoring stack, so
the staged MGR port proof is unchanged. The phase enables the module with TLS,
creates Ceph's self-signed certificate only when absent for a cluster without a
management gateway. When a management gateway is declared, it instead obtains
the dashboard certificate and key from cephadm's certificate manager: the
dashboard also uses that pair as its client identity for monitoring requests
through the gateway's internal mutual TLS listener. The pair is retained in
root-only produced custody before either setter, then installed through
standard input, key first. A retry reuses that pair and proves both native
values before any missing half is installed; completed material that disappears
or changes, foreign existing material and localized overrides refuse. Native
private output never enters diagnostics. The phase waits for publication
of the dashboard endpoint before an attempt-marked MGR redeploy, and proves
the dashboard port in every intended running MGR's refreshed deployment
metadata. When the service redeploy leaves some original containers running,
apply waits for dashboard publication and the complete running manager
inventory. Each host must report a newer refresh of the same container set
before apply can retry a remaining standby by daemon name, once per apply.
The standby must still run the recorded container and have no action queued
in cephadm’s host cache. For a sole
remaining active target, apply can fail its observed GID over to a declared
standby and reobserve the cluster before submitting a redeploy. When the inventory wait expires, its diagnostic names the outstanding
manager proof. If publication changes during failover, one scoped repair plan
redeploys each affected owned standby MGR after publication, failing over first
when the target is active; its per-daemon intent is written inside the transport
and cache holds just before the effect, and a target still on its recorded
container on a later apply is requested again once per apply, because a pending
redeploy coalesces.
Missing port proof never completes that phase. The phase then creates user
`admin` with a generated password. The password lives in produced
custody, reaches the native tool on standard input only and never appears in
arguments, logs, evidence or plans. A lost response recaptures from retained
custody and never regenerates. A user with no attempt marker, or a password
changed outside Bootwright, refuses as drift naming the custodied password and
is never reset by apply. Explicit [administrator credential updates](cli/cluster-admin-credentials.md)
are a separate operation. The proof is a controller-side TLS connect to the active MGR
URL, comparing the certificate SHA-256 with the stored certificate; an
unreachable port reports the dashboard unproved. The dashboard's direct
certificate and roles remain [B479](milestones/m2.md#b479); its OAuth2 single
sign-on is enabled by a [CephSignOn](#management-sign-on), and the monitoring
stack is realized by its service-unit block above.

The client-data test is operator-run through `cluster exec` with the
bootstrap node's administrator keyring. It writes, flushes, reads and compares
at most 1 MiB on a retained 16 MiB RBD image. Teardown removes the image; the
test never deletes it by name or repeats a write whose completion is
ambiguous. Bootwright creates no test data, and read-only readiness,
preflight, status, health and unknown-effect resolution never do. Passing
native readiness does not claim the client-data acceptance gate passed; that
gate is the owner-accepted run that [M2b](milestones/m2.md#m2b) requires.

## Scoped health checks

A *scoped check* is a Ceph health check whose detail names the pools or
filesystems it is about, from a closed table (`SCOPED_HEALTH` in the
collection's `ceph_native` module, after the Ceph tentacle health-check list
and the detail lines its monitor, OSD map, MDS map and `pg_autoscaler` module
write): `POOL_APP_NOT_ENABLED`, `POOL_FULL`, `POOL_NEAR_FULL`,
`POOL_NEARFULL`, `POOL_BACKFILLFULL`, `POOL_PG_NUM_NOT_POWER_OF_TWO`,
`POOL_NO_REDUNDANCY`, `POOL_TOO_FEW_PGS`, `POOL_TOO_MANY_PGS`,
`POOL_HAS_TARGET_SIZE_BYTES_AND_RATIO`, `SMALLER_PGP_NUM` and
`MANY_OBJECTS_PER_PG` name pools; `FS_DEGRADED`, `FS_WITH_FAILED_MDS`,
`FS_INLINE_DATA_DEPRECATED`, `MDS_ALL_DOWN`, `MDS_DAMAGE` and
`MDS_UP_LESS_THAN_MAX` name filesystems; `PG_AVAILABILITY`, `PG_DEGRADED`,
`PG_RECOVERY_FULL`, `PG_BACKFILL_FULL`, `PG_DAMAGED`, `PG_NOT_SCRUBBED` and
`PG_NOT_DEEP_SCRUBBED` name placement groups, `<pool id>.<seed>`. When one is
raised, the observation reads `ceph health detail` once and takes the names
from each of the check's detail lines by an exact pattern per check; for a
placement group check one `ceph osd pool ls detail` read maps each pool id to
its name, and an unmapped id keeps every block from ready, as does a
placement group check whose detail lines differ in number from its summary
count (a detail the monitor cut); a listing that repeats a pool id refuses
`native-output`. The placement-group count below stays cluster-wide: a PG
not `active+clean` in any pool keeps every block from ready. The check keeps a block
from [ready](#resources-readiness-and-access) only when it names a pool or
filesystem that holds the block: one the block owns, by declaring or deriving
it, or one its frozen request names as what it depends on. A CephPool is held
by its pool; a CephObjectGateway by its zone and placement pools and
`.rgw.root`; a CephFilesystem by itself and its metadata and data pools; a
CephRBDImage by its pool and data pool; a CephSubvolume by its filesystem and
pool; a CephClient by the pool, data pools or filesystem its capabilities
scope; a CephFS-backed NFS export by its filesystem; an NVMe-oF subsystem by
its pool and its namespaces' image pools and data pools. A service unit, the
settings block, a placement policy, an RGW-backed NFS export, an object user
or bucket (whose requests name only their gateway, which is held) and the
cluster block are held by none, and a CephSMBResource's observation reads no
cluster health. A request names only declared objects, so a check naming only
pools or filesystems no applied object declares holds no block. A scoped check keeps every block
from ready, as any other check does, when the detail omits it, when one of its
lines matches none of its patterns, or when it names a system pool (a name
starting with `.`) other than `.rgw.root`. Every other check outside the core
profile's [tolerated set](#resources-readiness-and-access), `MON_DOWN` and
`MDS_INSUFFICIENT_STANDBY` included, keeps every block of the cluster from
ready.

The core evidence carries these readiness facts raw, and Bootwright applies
the predicates above to them: its `readiness` member lists the health check
codes, whether a code fell outside the check grammar, the scoped checks whose
detail every line named, the pools and the filesystems those checks named,
the placement-group count with its `active+clean` count, and a cluster block's
IBM license state (`accepted`, `unneeded` where the image carries no license
contract, or `pending`). Evidence that claims ready while its facts fail a
predicate proves nothing. The worker applies the same predicates to the same
facts only to end its own readiness waits
([named exception](architecture.md#named-exceptions)).

A cluster block's read under `diff --observe` names each scoped check it
passed, one per pool or filesystem, as a `ceph.unhealthy` warning
`health: <check> names pool <name>` (or `filesystem <name>`), which
`diff --observe` shows as a note, so a check on a pool no object declares
stays visible beside the reading's
[undeclared pools](state-reconciliation.md#readings-and-their-fold).

## Ingress host firewall

Before the first effect of every apply of an NFS service unit, of the
management gateway unit with its ingress, or of a gateway whose request
carries an ingress, a read-only check runs on each host of the ingress's
placement. When `firewalld.service` is active there, the check finds
the interfaces cephadm puts the virtual IP and VRRP on: those with an address
whose network (the address and its prefix length, masked) contains the virtual
IP's address, else, when none does, those with an address whose network equals
one listed in `virtual_interface_networks`. It reads each one's runtime
firewalld zone, or the default zone for an interface bound to none, and refuses
`ingress-firewall`,
naming the host, the interface, the zone and what is missing, unless that zone
permits VRRP (IP protocol 112) and each port the ingress serves: the client
port, which is the ingress `frontend_port`, or the NFS `port` when the ingress
is keepalive-only, or the management gateway's `port` for its keepalive-only
ingress, and for the management gateway also its internal port 29443, which
Prometheus service discovery dials on the virtual IP. The internal port is one
constant of the cluster admission, the same on every release, that the
management gateway unit's request carries as `ingressPorts`; the worker never
names it itself. A zone
permits them through target `ACCEPT`, a listed protocol (`vrrp` or `112`) or
TCP port or port range, a service without a destination that grants them
(followed through its includes), or an unrestricted rich rule of the form
`rule [family="ipv4"|"ipv6"] protocol value="vrrp" accept` or
`rule [family=...] port port="<port>" protocol="tcp" accept`; rich rules of
other forms, source-bound zones, policies and direct rules are not evaluated,
so a permit given only that way refuses. An inactive or failed
`firewalld.service` passes, and an unsettled one refuses `ingress-firewall`
naming its state. A read that fails, times out or prints an unexpected form
refuses `native-command` or `native-output`, naming the host and the read, and
never passes. A host with no such interface passes, because cephadm reports
that itself. cephadm opens a deployed daemon's TCP ports only in the default
zone, after this check, and never opens VRRP, so the check assumes neither.
It changes no firewall ([D220](milestones/backlog.md#d220)) and runs on every
apply, since a later firewall change drops VRRP the same. Every
host's check runs in one concurrent round, each call bounded by 120 s, so the
check lasts one call whatever the placement's host count, within the one
native call of the block's deadline that covers it; every host answers before
the first refusal in host order is returned.

Storage publishes the same requirements as
[host firewall requirements](managed-os.md#host-firewall-requirements),
derived from the requests the plan freezes, so a published requirement equals
what this check verifies: for each ingress host, named by its Machine, the
publishing unit or gateway block, the networks (first the virtual IP itself as
a single-host prefix, `/32` or `/128`, then the ingress's
`virtual_interface_networks`), protocol `vrrp` and the TCP ports above. Every
consumer selects interfaces by the rule above: those whose address network
contains the first network's address, else those whose address network equals
a later one. A stretched gateway publishes each data site's ingress on that
site's hosts; a cluster without an ingress publishes none. SMB and CTDB public
addresses are not VRRP ingresses and publish nothing.

The clusters stage of `apply --dry-run` probes every ingress host live and read-only, with
the same interface selection and grant rules, which one shared fixture corpus
holds the Go and the worker's tests to. It reads `systemctl show
--property=ActiveState firewalld.service` (an inactive or failed firewalld
passes), `ip -json address show`, `firewall-cmd --get-active-zones` (an
interface it lists is in that zone, any other in `--get-default-zone`),
`--info-zone` and `--info-service`, and reports a `host.firewall` row naming
what each zone does not permit with both remedies. Every `firewall-cmd` read
runs as root, through `sudo -n` when the access user is not root and the
`host.privilege` probe proved `sudo -n` yields root, because firewalld on a
managed guest admits its reads only to an administrator. A read that fails or
prints an unexpected form leaves the row unknown, never passed, where an apply
refuses it as stated above.

The virtual IP holder proof: a service unit's or gateway's readiness wait
proves, once its own observation is ready and within the same wait window, that
each ingress's virtual IP has exactly one holder: each host the observation
lists running that ingress's keepalived, at both data sites or at one per
ingress on a stretch cluster, reports read-only whether one of its interfaces carries the address
(`ip -json address show`), each call bounded by 60 s; an idle placement host is
not asked. No holder blocks readiness with `noholder@<ingress service>`;
several holders, the split brain that dropped VRRP leaves, block it with
`holders@<ingress service>`; a keepalived host that does not answer blocks it
with `unreachable@<host>`. The wait polls again until the window closes, and
the proof sits beside, never in place of, the endpoint's answer on its port.

## Secret custody

Entitlement and registry credentials, SSH private keys, CephX keys, administrator
keyrings, TLS private keys and downstream access material follow
[Secrets](secrets.md) and the
[sensitive-material boundary](security.md#sensitive-material). Native inputs
refer to bound material; ordinary plans, evidence, logs and errors hold neither
secret bytes nor their digests. Public endpoints carry no embedded credentials.

The protected tunnel files, bootstrap outputs, registry authfile and cephadm
cache directory and executable bind their inode and birth proof without
recording the device number. The worker compares the opened entry with the
held parent on the current device
and checks the same inode generation or birth time it recorded. A reboot can
renumber the device without losing custody. A different inode, a changed or
unavailable birth proof, or a different current device refuses custody
(`test_original_custody_survives_a_device_renumber_but_not_a_different_parent_device`,
`test_registry_custody_survives_device_renumbering_without_trusting_another_filesystem`,
`test_a_renumbered_device_does_not_strand_cache_execution`).

Generated cluster access material is offered only with proved completion and
enters [produced-material custody](state-reconciliation.md#produced-material-custody)
before its block is done. Capture failure leaves an unknown outcome and safe
recapture. Retries keep identity and material without incidental rotation.
An observation that no attempt or resolution records, such as
`bootwright diff --observe`, declares no output: the cluster, client, object
user and management gateway blocks prove their postcondition without returning
the dashboard password, the client keyring, the S3 key pair or the monitoring
logins, and the cluster's bootstrap
host checks the dashboard account against its retained password with
`dashboard_present`, which answers presence alone.
Confidential material kept beside a native effect follows
[native-side retention](secrets.md#native-side-retention). Partial removal
preserves custody for recovery; final withdrawal follows the engine
transaction. Downstream material is scoped to declared resources and does not
install an add-on.

Produced storage material is not an authored Secret and cannot be revealed
through Secret commands under the [custody contract](secrets.md#produced-material),
whose table lists each storage output's one revealing command: the dashboard
administrator password, the management gateway's monitoring logins, one
CephClient's Ceph keyring and a CephObjectUser's S3 key pair. A client keyring is revealed in the native
keyring form, for one selected managed cluster and one of its declared clients
settled before any custody read, until the destroy that completes the removal
withdraws it. A bucket block reads its owner's S3 key pair only into its
worker's memory to sign the owner's S3 requests and never retains, answers or
records it. This contract adds no other command or implicit reveal.

## Removal and concurrency

Each Ceph step's removal, by how the destroy treats its hosts: retired with
it as virtual Machines it deletes, or as physical ones under the physical
retirement, kept by a staged destroy of a cluster no client used, or
surviving. A retirement is recorded evidence with no native call.

The core, SMB, sign-on, consumer and replication steps share one removal
dispatch (`cephRemoval` in `internal/storage/ceph/removal.go`); each supplies
only its frozen identity, clusters and hosts and its own retirement evidence,
whose bytes the shared dispatch leaves as they were
(`TestEveryCephDependentShareOneRemovalDispatch`). Each says `retire Ceph
<subject> with the hosts of <cluster>`, a replication naming both clusters
joined by `and`. What it consumes follows
[the data-loss criterion](state-reconciliation.md#the-data-loss-criterion):
a CephClient's key, a CephObjectUser's S3 keys and a CephConsumer's exported
keys are handed out beyond the plan, so their steps always consume
`data-loss`; a data step consumes it when it removes its data in a kept
teardown, and leaves with the hosts' removal, which consumes, otherwise; the
host step consumes it for the FSID state its cleanup removes; the sign-on and
image steps never do. Its
[effect](state-reconciliation.md#removal-dispositions) is its object in
`service/ceph/<cluster>`, which leaves with every step the step leaves with,
or stays retained when one of them is abandoned or its erase waived;
what it places on a host is located on that host's root: the sign-on's
material on each host, the cluster's provided tiebreaker monitor and records.
The cluster step adds its own actions from the predicates its run reads: the
[manager round](#manager-retirement) on each physical data host and the
[tiebreaker teardown](#a-provided-tiebreakers-removal).

| The destroy holds the step | Quiescence gate | Destroy and removal observation |
| --- | --- | --- |
| kept by a staged destroy | quiescent | the cluster's kept teardown (`TestAKeptClusterTakesItsTeardownThroughTheSharedDispatch`); any other step records it goes with it, with no call |
| retired with its hosts | quiescent | its retirement evidence; only the cluster step's own actions call |
| retired with physical hosts | quiescent, erase pending; with no erase-backed policy it refuses `ceph.hosts-survive` and asks for the exact repeat; damaged policy evidence stops it with `ceph.request-invalid` (`TestAMissingPhysicalPolicyRepeatsTheSurvivingRefusalAndADamagedOneStops`) | its evidence, erase pending; `ceph.retirement-refused` with no policy, `ceph.request-invalid` with a damaged one |
| neither | refuses `ceph.hosts-survive` | reads its frozen identity, then refuses `ceph.hosts-survive` (`TestACoreBlockNeitherKeptNorRetiredRefusesAfterIdentity`) |

| Step family | Hosts retired virtual | Hosts retired physical | Kept, never used | Hosts survive |
| --- | --- | --- | --- | --- |
| cluster | retirement recorded | retirement recorded, erase pending, after [manager retirement](#manager-retirement) | torn down on each host while `failed` or `pending` and not proved complete; else refuses `destroy.stage-keeps-host`, while `unknown` or `running` until `apply` resolves it | `ceph.hosts-survive` |
| host | release proved effect-free | release recorded; a retained root's FSID cleaned | host records removed, packages kept | `ceph.hosts-survive` on a retained root, else quiescent |
| image | image released | image released | image released | image released |
| core dependents | retirement recorded | retirement recorded, erase pending | goes with the teardown; one handing out access refuses as the cluster does | `ceph.hosts-survive` |
| SMB, sign-on | retirement recorded | retirement recorded, erase pending | goes with the teardown, or refuses as the cluster does | `ceph.hosts-survive` |
| consumer | retirement recorded; `destroy.consumer-survives` while a consumer survives | retirement recorded, erase pending | goes with the teardown, or refuses as the cluster does | `ceph.hosts-survive` |
| replication | retirement recorded for both clusters | retirement recorded, erase pending | goes with both clusters' teardown, or refuses as the cluster does | `ceph.hosts-survive` |
| physical retirement | not planned | erase receipts, retained-root cleanup or no install proved | kept below the floor | not reached |

Releasing the preparation records of a kept host requires both its owner
record and its exact host scope before the runtime tree is renamed aside.
A tree with missing or mismatched ownership evidence, including a partial
creation that published neither record, refuses `ownership`. An absent
tree is settled. A retry finishes an earlier discard already renamed aside.

Removal uses the frozen applied DAG and takes dependents before dependencies.
Cluster teardown cannot indiscriminately purge foreign services, pools, OSDs,
credentials or host packages. Every inverse re-proves identity, ownership,
authorization, dependency integrity and required absence, and has a qualified
partial-removal and retry contract. Data-bearing deletion consumes `data-loss`
by [the data-loss criterion](state-reconciliation.md#the-data-loss-criterion). A foreign dependent or inability to establish
safe removal refuses without cascading deletion.

A provider cluster-removal command supplies an effect, not the removal proof.
Its qualified wrapper must account for shared host configuration and runtime
files it can touch, and prove each owned or absent before invocation. Disk
removal re-proves the original allocation and live device/FSID/OSD identity;
it cannot broaden the target to a current inventory path. Ignored native errors
or a mixed-volume warning leave unresolved work until independent postcondition
probes establish complete cleanup.

A managed cluster whose hosts are all Bootwright-owned virtual Machines that
the same destroy removes is retired with them, with no native call: destroy
requires data-loss authorization and the operator's prior `machine stop`, and
each Machine inverse proves its target stopped and absent before deleting its
domain and disks, including every OSD disk. The hosts' stop proof stands in
for client quiescence only when no declared consumer of the cluster survives
the removal; the [CephConsumer](ceph-resources.md#cephconsumer) record
states that condition and its refusal for a consuming container cluster. A
surviving host refuses [`ceph.hosts-survive`](cli/stops.md) with no effect at
the removal's quiescence gate
(`TestACephClusterWhoseHostsSurviveNamesItsOwnRemedy`,
`TestASurvivingInstalledHostStillRefusesTheConsumerAndReplication`), and a bare-metal one retires only
through the erase-backed
[physical retirement](#devices-and-destructive-ownership). Every Ceph
host-bound step, the cluster, its resources, hosts, consumers, replication,
SMB and sign-on, declares the
[retirement need](state-reconciliation.md#retirement-need-and-host-coverage)
`host-released`, the Ceph service answer: each host is deleted, its OSD
disks erased, cleared or waived, or the physical retirement releases it. A
root the API keeps meets it, and the Ceph host step's own retained-root
cleanup then takes back what Ceph placed on that root; where the API selects
a physical host's root for erase, the core and host steps need `root-gone`
instead, which a waived erase of that root also meets, because the host
step's cleanup then takes the cluster's state off the kept root
(`TestAWaivedRootEraseRetiresAPhysicalCephClusterWithItsHosts`). A cluster
whose request erases some roots and keeps others therefore never retires:
its refusal names both sets and asks for one disposition of every root
(`TestAMixedRootCephClusterNamesItsRootsWhenItCannotRetire`). Retirement is
recorded as durable evidence, so continuation never contacts the stopped hosts.

A cluster no data client was handed access to is
[taken back on kept hosts](#a-never-used-cluster-on-kept-hosts).

Not yet met: the [online removal](deferred/ceph-online-removal.md) of a
cluster a data client may use, while hosts survive, including storage-native
consumer quiescence and complete owned cleanup; tracked as
[B491](milestones/m2.md#b491).

Not yet met: a provided tiebreaker's `rm-cluster` footprint is unverified on
the selected build; tracked as [B488](milestones/m2.md#b488).

Native principal or pool absence alone cannot prove
withdrawal of retained confidential material or sessions. B70 owns offline
physical erase; removing services or releasing claims proves no erasure.

### Manager retirement

A cluster block on physical hosts whose retirement precedes a removal of its
FSID from a host, because a host retains its root or the cluster has a
provided tiebreaker, first stops every manager of the FSID on each physical
host. Every host block's
removal follows the cluster block in the frozen DAG, so no host removes its
FSID while a manager runs. A running manager keeps the SSH connections it
opened past the removal of its cluster-key line and, refreshing a host, writes
the FSID's layout back onto one just cleaned
([cleanup facts](../.agents/knowledge/ibm-ceph-cleanup.md#a-live-manager-writes-a-cleaned-host-again)).

- **Effect.** The engine's [power session](state-reconciliation.md#power-session)
  holds each original installed physical Machine on, as the cluster step's
  `on` rows, before the retirement runs; the capability starts none. One
  bounded round waits for SSH and reaches each with its frozen fleet key
  and host key. A virtual host is shut off before its cluster retires, and
  the provided tiebreaker runs a MON alone: neither is reached. On each
  installed physical host, every unit
  `ceph-<fsid>@mgr.<id>.service` that systemd lists in a running state, or
  that `ceph-<fsid>.target.wants` names, is disabled and stopped by its
  validated name with `systemctl disable --now`, as `rm-cluster` later does
  to it. It then waits up to `MANAGER_SETTLE_TIMEOUT` for no such unit to run
  or stay enabled and no manager container to remain listed. cephadm's units
  leave their container to their own stop, so a unit stopped while its
  container stayed up leaves that container running with no unit: once no
  manager unit runs or stays enabled, each running container whose one name
  is a `ceph-<fsid>-mgr-` manager of this FSID is stopped by that name with
  `podman stop`, and the wait repeats. Past it the host refuses
  `managers-running`, naming its Machine and each unit or container left, by
  name and Podman state only. A disabled manager stays
  stopped when the session powers a retained-root host on for its cleanup. Nothing else of the FSID changes.
  The session returns each host it found off once no step needs it on, on
  failure and interruption too; a host found running stays as it was.
- **Absence.** A second round, after every host's stop, reads on each
  physical host that no such unit runs or is enabled and that Podman runs no
  `ceph-<fsid>-mgr-` container. A manager still running on a host whose stop
  has not finished can start one again on a host whose stop already has, so a
  read finding one repeats the stop round and the read, up to
  `MANAGER_STOP_ROUNDS` times; once a read finds every host stopped, no
  manager runs to start another. The controller publishes the closed manager
  proof for the frozen request. A destroy publishes success only when the
  proof affirms the stop. An observation may publish either state. The
  cluster block durably records the positive proof, then releases its hold
  through `ReleaseHosts`, which returns the hosts the session started off, and
  reads each host off again; one that reads on, such as a host found running,
  refuses `ceph.boundary-unproved` naming it. Only then does it reach the
  tiebreaker and record its retirement. A manager still
  running or enabled refuses `managers-running`, and a host that does not
  answer refuses `transport`. Both stop `ceph.boundary-unproved` with an
  unknown outcome and no retirement record.
- **Recovery.** A recorded manager proof leaves shutdown to complete without
  changing any manager again; the session still starts the hosts for the
  step's `on` rows and the release returns them, a named cost of the column. Read-only resolution checks the
  original Machines' native power. Without the manager proof, an original
  Machine proved off lets the retirement retry startup, never count its
  managers absent. If all answer on power, read-only resolution checks the
  manager postcondition through pinned SSH and leaves proof custody and
  shutdown to the next attempt. Unproved identity, power or SSH never
  completes retirement. The resumed removal's [automatic stop](state-reconciliation.md#quiescence-before-removal)
  waits for this retirement.
- **Plan.** The cluster step's removal names, for each installed physical
  host `<m>`, `stop the Ceph managers on <m>` (the engine adds its power
  impacts) from the same `retiresManagers` its run reads
  (`TestACephCoreRemovalNamesItsManagerRoundAndTiebreakerTeardown`).
- A cluster with no physical host, or with no retained root and no provided
  tiebreaker, makes no native call when it retires.
- **Powered off.** `--authorize powered-off=<machine>`, frozen in the
  inverse, counts an erased-root host's managers stopped while its power
  control reads it off, re-read before and after the round, before the
  tiebreaker removal, in observation and before each retained-root FSID
  removal; found on, it refuses `ceph.boundary-unproved`. Its erase runs.
- **Never abandoned.** The cluster step's part on each installed host guards
  other Machines and offers no abandonment, so `abandon=<m>` of a manager
  host refuses `destroy.abandon-unsafe`; a frozen plan that abandons one
  anyway refuses `ceph.request-invalid` before the round reaches any host
  (`TestAnAbandonedManagerHostRefusesBeforeAnyRound`).

Not yet met: a retained-root host that does not answer cannot retire;
[B1811](milestones/m2.md#b1811).

`TestARetainedRootClusterRetirementStopsEveryManagerBeforeAnyHostCleanup`,
`TestACompleteTiebreakerDestroyRemovesItsFootprintBeforeTheRetirementRecordGolden`
and `test_ceph_manager_stop.py` hold these rules; `ManagerStop` in
`plugins/module_utils/ceph_native_stretch.py` and `execute_managers` in
`plugins/module_utils/ceph_core.py` realize them.

### A provided tiebreaker's removal

A stretch cluster whose [tiebreaker](#stretch-topology) is a provided
Machine retires with its installed hosts, as above: it leaves only the
surviving-host binding and still counts for the retirement record and
consumer hosts. The cluster's core blocks read it from the frozen
host's `provided` member; a
[CephConsumer](ceph-resources.md#cephconsumer)'s request and each
[CephReplication](ceph-resources.md#cephreplication) endpoint freeze it in
`providedMachines` beside the `machines` they name, and their run refuses a
cluster proof that names other provided Machines (D206). Its cluster block removes the tiebreaker's
footprint itself, after every read-only refusal of the retirement and before
it records the retirement, so a failure stops the destroy before any
data-site Machine is deleted (D203). It reaches that host over the cluster's
fleet connection with its pinned host key, needing neither the bootstrap host
nor MON quorum.

- **Proof before effect.** Read-only: the owner marker under
  `/var/lib/bootwright/ceph/<fsid>` on the host equals this cluster's marker
  identity, for the FSID Bootwright recorded; the daemon inventory lists
  only `cephadm:v1` daemons, none of another FSID and, of this FSID, a
  subset of the host's `mon` and `crash`; `/var/lib/ceph` holds nothing but
  this FSID's directory; the cluster SSH user's `authorized_keys` names the
  recorded key in no line but the recorded one; this cluster's sshd drop-in
  `/etc/ssh/sshd_config.d/05-bootwright-ceph-<token>.conf` is absent, or is
  a regular, root-owned file with one link and no group or world write, in
  a directory root alone may write, whose bytes match the digest of the
  record the `authorize` phase writes before it publishes the drop-in; and
  each registry credential name is absent or carries the descriptor
  metadata its record holds. A host the cluster's claim never reached, as when its apply
  refused at the host prerequisites, holds no owner marker: with no record
  in that marker directory but a marker write's `.ownership-` stage name (a
  claim writes the marker first), no `authorized_keys` line of the cluster
  SSH user tagged `bootwright:<owner>`, no sshd drop-in and no podman engine
  drop-in of this cluster, and none of the FSID's own layout, which is
  `/var/lib/ceph/<fsid>` (where cephadm keeps each of the FSID's daemons),
  `/var/log/ceph/<fsid>`, the FSID's logrotate file, a `ceph-<fsid>` unit
  file in `/etc/systemd/system` or its `ceph.target.wants`, and an
  `/etc/ceph/ceph.conf` naming the FSID, read without following links, its
  observation proves the footprint removed with no attempt, and its removal
  changes nothing, writes no record and proves the same; another FSID's
  layout there is no part of this cluster's footprint and stays. This
  cluster's registry credential anchor counts as a trace and refuses as
  below; a registry credential without its record or anchor is not
  attributed and stays. A
  claimed host whose marker was lost with every such trace is
  indistinguishable from an unclaimed one and is proved the same way, with
  no confirmation. Anything
  else, an FSID-scoped part on an unclaimed host among it, refuses
  `tiebreaker-foreign` with no effect; it and `tiebreaker-unreachable`
  are reasons of the stop [`ceph.tiebreaker-unproved`](cli/stops.md). The
  inventory is the bounded read of cephadm's own layout every Ceph phase
  uses in place of `cephadm ls`, whose logging start writes host files
  ([cleanup facts](../.agents/knowledge/ibm-ceph-cleanup.md)).
- **Effect.** An attempt record in that marker directory, then, each only
  while its part remains: the cluster-key line the `authorize` phase added
  to the cluster SSH user's `authorized_keys`, exactly as recorded, removed
  by a staged rewrite that keeps every other byte, the file's owner and
  mode, and refuses a file changed since it was read; then this cluster's
  sshd drop-in, unlinked under its directory descriptor once the key line
  is gone, so the cluster SSH user never holds the cluster key without the
  drop-in's forwarding restriction, after a record that the reload is owed;
  then `sshd -t` proves the configuration left valid, `systemctl reload
  sshd.service` applies it, and a second record says it reloaded;
  the registry
  credential `/etc/ceph/podman-auth.json`, removed under its recorded
  descriptor metadata; the cluster's podman engine drop-in of the
  [native pull route](#native-pull-route), removed under its record after the
  credential; and, while any native part remains, the package
  cephadm binary's `rm-cluster --fsid <fsid> --force`, never `--zap-osds`,
  never the copy under `/var/lib/ceph/<fsid>`, the binary's package proof
  and its parser's declaration of every option passed both read before the
  attempt record. That command removes the FSID's units, data, log,
  run and temporary directories, logrotate and sysctl files; with no Ceph
  cluster left, cephadm's `ceph.target`, its logrotate file and its
  `cephadm.log` files; and, when `/etc/ceph/ceph.conf` names the FSID, that
  file, `ceph.pub` and the admin keyring.
  Packages, images, firewall openings, users, disks, the OS and Bootwright's
  own records under `/var/lib/bootwright/ceph*/<fsid>` stay.
- **Absence.** The inventory lists no daemon of the FSID, no unit file
  named `ceph-<fsid>` remains in `/etc/systemd/system` or its
  `ceph.target.wants`, neither `/var/lib/ceph/<fsid>`,
  `/var/log/ceph/<fsid>` nor the FSID's logrotate file exists,
  `/etc/ceph/ceph.conf` does not name the FSID, and neither the recorded
  `authorized_keys` line, this cluster's sshd drop-in, an owed sshd reload
  nor the credential nor the podman engine drop-in remains, the files read
  without following links. The FSID's systemd units, Podman objects, socket and temporary
  directories and sysctl fragments are absent. When
  removal attributed the default configuration to this FSID, the default
  public key and admin keyring are independently absent. Only then is the
  completion recorded beside the attempt and the
  cluster's retirement evidence names the tiebreaker as cleaned. A part still
  present after the effect refuses `not-removed` (`ceph.boundary-unproved`),
  leaving the outcome unknown; the next destroy observes, then retries. A
  residue with no part for `rm-cluster` refuses it before the attempt record.
- **Recovery.** A lost reply leaves the effect unknown: the next invocation's
  [resolution](state-reconciliation.md#resolution-outcomes) observes the
  tiebreaker first and completes without a command when absence is proved;
  otherwise a retry repeats each removal under its attempt record. A reload owed
  and not recorded done counts as part of the footprint, so a failed
  `sshd -t` or a lost reply after the unlink repeats the check and the
  reload, never the unlink, before completion. The removal
  observation reports a partial effect once an attempt record exists and
  no effect before one, so either retries the destroy. An unreachable
  tiebreaker is unknown, never absent, and refuses `tiebreaker-unreachable`
  before the retirement record.
- **Evidence.** The cluster block's retirement record carries version
  `ceph.RetirementVersion`, and its `tiebreaker` member names the host and
  Machine it cleaned; a record of another version refuses by name (D142).
  Other core blocks' records carry the version and no tiebreaker.

#### The tiebreaker in the removal plan

The cluster step's removal names the teardown `remove every part of the
footprint of <cluster> from provided <m> but Bootwright's records (sshd
reload)`: the FSID's daemons, units, data and logs, the `ceph.conf`,
`ceph.pub` and admin keyring that name it, the cluster key line, the registry
credential, the engine route and the sshd drop-in. It is the impact that takes back its removed effect, the tiebreaker
monitor and its Ceph state on that host's root, from the same
`removesTiebreaker` its run reads.
Only the cluster block reaches the tiebreaker; other Ceph steps leave it as a
[survivor](state-reconciliation.md#retirement-need-and-host-coverage). An export's principals and a replication's peer and bootstrap
credential live in the monitor store, whose tiebreaker copy goes with the
FSID's data under `rm-cluster`; their custody is on the bootstrap host, never
the tiebreaker; no rbd-mirror daemon runs there, as the tiebreaker
[runs a MON alone](#stretch-topology).
Bootwright's own records there stay, retained `operator-owned-host`, when
the step retires with its hosts; a kept teardown runs over the tiebreaker too
and names them removed
(`TestTheTiebreakersRecordsLeaveWithAKeptTeardownAndStayWithARetirement`).

Not yet met: a destroy that retires the cluster with its hosts leaves
Bootwright's own records on a provided tiebreaker;
[B2368](milestones/m2.md#b2368).

A lost tiebreaker exits by [abandonment](state-reconciliation.md#abandoned-removal):
no call reaches it, and the record has no `tiebreaker` member.

## Concurrency of Ceph blocks

### Claims and throttle

The context lease admits one mutator. Within its DAG, blocks declare exclusive
resources for cluster-wide orchestrator/configuration changes, host preparation,
device allocation and any shared native/package state they touch. Independent
blocks run concurrently only when those claims and dependency proofs permit it.

Three claims of the [claim catalog](state-reconciliation.md#claim-catalog)
serialize what several Ceph blocks write at once (`exclusiveFor` in
`internal/storage/ceph/capability.go` owns which block holds which).
`ceph-mgr/<cluster>` is held by the two blocks that restart the active
manager, the settings block (`mgr module enable`) and the monitoring unit
(cephadm's derived `prometheus` module), and by every block that also holds
`ceph-orchestrator/<cluster>`: the cluster block, NVMe-oF subsystems and their unit, the
`rbd-mirror` unit, CephConsumers and CephReplications (on both of their
clusters). `ceph-rgw/<cluster>` is held by gateways and
RGW-backed NFS exports, which write the cluster's `.rgw.root` and default
realm. Every other block claims nothing: the other service units, CephFS-backed
NFS exports, CephSMBResources, placement policies, pools (declared and a
gateway's zone pools), clients, RBD images, filesystems, subvolumes, object
users and object buckets; a host block claims nothing either. Every Ceph block of a cluster except its image and host blocks
also names the [throttle](state-reconciliation.md#stages-and-the-pause-boundary)
`ceph-orchestrator/<cluster>` (a CephReplication names its primary cluster's, the one key a
block can hold), so at most the class's throttle capacity, eight, of them run at once whatever the bound,
which keeps the bootstrap host's load and the manager's command queue
bounded. An unclaimed block runs beside the others because admission gives
each native name it creates one owning block in the cluster (a pool's native
name, including a name a gateway derives for a zone pool or `.rgw.root`, a
policy's rule, an erasure-coded pool's derived rule and profile) and because
every manager-served command it reaches (the native command table names
which commands the manager serves) survives a restart: a read repeats,
bounded by the manager wait, while a restarting manager cannot answer; an
observation reads it as unfinished work; and a declaration (`orch apply`,
`nfs export apply`, `smb apply`, `dashboard sso enable`) is made again,
after reading back an NFS export or the dashboard's SSO option a lost reply
may have applied, until the manager wait ends; each of its commands ends by
that deadline. Each native SSH effect holds the published cephadm cache
file's exact inode and metadata and the FSID directory's device, inode and
mode, refusing `cache-unproved` when any of them moved; the directory's owner
is proved only when the hold starts, because cephadm, as root, reassigns it
to each daemon it deploys, a sibling block's included.

Whether a call repeats is its caller's declared choice, never the table's: an
observation or probe reads a manager-served failure at once as unfinished
work, and the core cluster block's two `orch apply` calls (host enrollment and
service declaration), which declare under their own attempt and completion
records, are the declared exception that bypasses `manager_declare`.

A failure of a manager-served declaration is the command's own answer, and
refuses, only when the available manager it was sent to still holds one manager
interval (`MANAGER_INTERVAL`) later, its orchestrator answers with cephadm, and
the declaring `nfs`, `smb` or `dashboard` module answers a read-only command;
otherwise the declaration is made again until the manager wait ends. A
concurrent manager restart therefore never fails an unclaimed block. Readiness stays cluster-wide
except for the [scoped checks](#scoped-health-checks), which keep from
ready only the blocks owning the pools or filesystems they name: a sibling's
transient health check delays, and never fails, a block before its readiness
deadline.
Per-invocation scratch is private. Reservations prevent conflicting local
contexts from claiming the same target; a native name, process-local mutex or
context lease alone cannot coordinate another controller.

Not yet met: refusal of unproved cross-controller exclusivity before effects;
tracked as [B79](milestones/m2.md#b79).

### Shared host readings

A core block's observation reads its bootstrap host's `observe` and then each
cluster host's `host_state`, in request order. Within one
[`diff --observe`](state-reconciliation.md#reading-the-real-side-live) the
resource blocks (pools, a gateway's zone pools included, placement policies,
clients, RBD images, filesystems, subvolumes and the settings block) share one
host reading per reading scope instead: the frozen request without its action
and its block's own resource member, which is everything a host's
`host_state` reads, its action only ever compared with `cluster`. The first
such block of a scope runs a `hosts` reading (`ceph-host-reading-v1`), which
calls `host_state` on each host once, in request order, and stops at the
first host whose read refuses, recording the reason, detail and native cause
that read gives. Every block of the scope still reads its bootstrap host's
`observe` itself, then replays the reading in place of its host reads, so its
evidence, its `not ready` warnings and its refusal are those its own reads
would give, and a reading of another scope refuses `request` before any
call. A refusal the reading records, such as an SSH exit 255 from one host,
therefore marks every block of that scope unknown with that reason for the
rest of that diff, where each block's own read could have reached that host
or failed otherwise; the next diff reads again
([D256](milestones/backlog.md#d256) (2)). A host whose layout cephadm kept
moving replays as the same unsettled refusal its own read raises. A `hosts` reading that fails as a run, or returns evidence the
controller does not accept, leaves each block of the scope to read its hosts
itself. The cluster block, whose bootstrap host reads its recovery state
during an interrupted bootstrap, reads its hosts itself, as every block of an
apply, a destroy and a resolution does. The reading runs inside its first
block's [throttle](#claims-and-throttle) slot and claims no other.

## A never-used cluster on kept hosts

A [staged destroy](state-reconciliation.md#staged-destroy) that keeps a
cluster's host Machines takes the cluster back while they run only when no
step of it that hands out access ever completed or may have: the cluster (its
dashboard login), a client, an object user or bucket, an NFS export, an NVMe-oF
subsystem, an object gateway, a service unit, an SMB resource, a consumer, a
replication (the primary's peer credential) or a sign-on. Each core, host, SMB,
consumer, replication and sign-on step answers `lifecycle.KeptHostRemoval`
from its holder's records, and freezes `onKept` `online`
([kept and released modes](deferred/staged-destroy.md#kept-and-released-modes))
with every host Machine of its clusters, provided and physical ones included, or a host step
with its own. Such a step is admitted only `failed` or `pending`: one done
refuses `destroy.stage-keeps-host` naming what it handed out and B491, one
`unknown` or `running` naming `bootwright apply`, which resolves it unless its
observation keeps it `unknown`, as a cluster that refuses
[`partial-cluster`](#interruptions-and-their-exits) does; one any
earlier record of the lineage completed, done in an earlier member or with an
attempt or resolution that observed its effect completed, refuses as done.
Data-loss
is consumed; the preview names, per host, what goes and what stays.

- **Dependents.** An SMB, consumer, replication or sign-on step needs its
  cluster step done, which refuses first, so one admitted here is only ever
  pending: it never ran and left nothing. It makes no call and records under
  the teardown's contract that it goes with its cluster's teardown, retaining
  nothing. A replication is taken back only with both its clusters' cluster
  steps in the scope, so no kept cluster keeps a peer of a removed one;
  otherwise it refuses, naming the floor without `--clusters`.
- **Physical hosts.** A kept physical host is frozen `on` and proved running
  through its management controller. The teardown names its disks only by a
  WWN selection's path or the by-id alias its host preparation bound, never a
  kernel name. On a claimed host every named disk must be a row of that binding,
  re-proved on every call and resolving to the row's kernel node; a disk that
  died, changed or gained another by-id link refuses `device-identity` before
  any effect, naming the whole destroy. Its erase and physical
  retirement steps lie below `clusters` and stay; at `machines` a released
  physical host's never-used cluster is retired as the whole destroy retires it.
- **Erase-free cleanup.** No erase runs on a kept physical host. The zap
  removes each named disk's volumes, volume group and physical volume and wipes
  their signatures and labels, and the devices-file entries go; the next
  bootstrap's device check reads the disk empty and its claim finds no volume
  tagged with another FSID. Data the volumes held is not overwritten, which only
  the owner's [erase](#devices-and-destructive-ownership) proves.

- **Never used.** Before any manager stops, `ceph auth ls` on the bootstrap
  host may hold only `mon.`, `client.admin`, bootstrap keys and daemon keys
  of mgr, osd, crash, ceph-exporter and a placed mds, and `ceph df` no data
  outside `.mgr`, a dependent's keys and pools included; else it refuses `kept-foreign-client`, `kept-user-data` or `kept-unread`,
  naming the whole destroy; both are read each attempt, and `kept-unused.json`
  stands in only for a read the stopped daemons cannot answer: keys once no
  monitor answers, usage once no monitor answers or `ceph mgr stat` reads no
  manager available; any other failed read refuses `kept-unread`. Before
  `kept-unused.json` exists, a host whose `mon.<id>` directories hold no
  `store.db`, as a bootstrap that failed before its outputs were captured
  leaves, refuses `kept-no-store` without a read, naming only the whole
  destroy, since no monitor can answer or be started
  ([B537](milestones/backlog.md#b537) owns proving such a seed empty).
- **Effect.** The cluster step's removal runs on every host: it stops and
  disables each manager of the FSID, reads them stopped in a second round,
  both repeated as the [manager retirement](#manager-retirement) repeats them,
  then each host proves its footprint its own as a
  [tiebreaker's removal](#a-provided-tiebreakers-removal) does, any daemon type
  admitted, writes an attempt record, removes the recorded key line and sshd
  drop-in with its reload, stops the FSID's target and zaps (`ceph-volume lvm
  zap --destroy`, one device per call) each named device whose volumes all
  carry this FSID or still holds a recorded PV, after a record of its PVs; drops the devices-file entries
  of recorded PVs that are gone; removes the registry credential and engine
  drop-in; runs `rm-cluster --force`; and renames
  `/var/lib/bootwright/ceph/<fsid>` to `.discard-<fsid>`, then removes it. A volume of this
  FSID on an unnamed device or beside another's, or a volume group reaching
  another device, refuses `tiebreaker-foreign` before any effect. Every other core step records that it goes with the cluster. Each
  host step then removes `/var/lib/bootwright/ceph-host/<fsid>` once its scope
  record proves it this cluster's. Packages, the image and firewall openings
  stay, and the inverse freezes them as retained effects.
- **Absence.** A host is removed only with no daemon, unit, data, log,
  configuration, key line, drop-in, credential, tagged volume, owed
  devices-file entry and record of the FSID; the observation is complete when
  every host is, partial once one holds an attempt record or a residue, and
  unknown when one does not answer.
- **Recovery.** Each part repeats while it remains.
- **Restore.** The restoring apply bootstraps under its own identity, a new
  FSID, and a fresh claim finds no foreign cluster, OSD volume, drop-in, key
  line or record (`test_a_fresh_bootstrap_after_the_teardown_finds_nothing_foreign`).

The teardown is its own contract, `storage-ceph-kept-teardown-v1`, beside
`storage-ceph-host-kept-release-v1` (the record's kept-hosts contract). `test_ceph_kept_removal.py`,
`TestTheClusterBlockTearsTheClusterDownFromItsKeptHosts`, `TestAPhysicalKeptHostIsTornDownWithoutAnErase`,
`TestACephDependentIsTakenBackWithItsClustersTeardownWhileNothingHandedOutAccess` and
`TestAStepThatGoesWithAKeptTeardownRefusesWithoutIt`, `TestANarrowedStagedDestroyTakesAReplicationBackOnlyWithBothEnds` and
`TestARemovalReadsAStepCompletedWhenAnyEarlierRecordCompletedIt` hold these rules.

Not yet met: a cluster whose other hosts a staged destroy deletes or releases
is taken back from its kept hosts while they run; tracked as
[B1895](milestones/m2.md#b1895).

## NVMe-oF subsystems

A `ceph-service-<cluster>-nvmeof-<service-token>` unit realizes one gateway group,
after its explicitly declared configuration pool and image/settings proofs.
The service token is the first sixteen hexadecimal characters of SHA-256 of
the native service ID, preserving dotted native IDs within safe block names;
a long cluster name
[hashes an identity over 63 bytes](state-reconciliation.md#durable-identities-and-private-paths)
like every block identity.
Its daemon count and pinned auxiliary image, native host/group and completed
gateway initialization are readiness requirements. A
`ceph-nvmeof-<subsystem>` block (Kind CephNVMeoFSubsystem, exclusive
`ceph-orchestrator/<cluster>` and `ceph-mgr/<cluster>`) waits on that unit and every declared RBD image provider.
The request freezes group, pool, mTLS mode, gateway/listener endpoints,
authorized NQNs and each backing image's full identity and shape.

Before the first resource effect the bounded native worker proves the cluster
FSID and original owner, completed owned gateway service, exact dashboard
gateway registry and native gateway identities, configuration pool, and each
RBD creation attempt, image ID and shape. It refuses a pre-existing subsystem
without this attempt's intent. It records the exact request and stable serial
and namespace UUIDs before creation, then creates subsystem, namespaces,
listeners and authorized hosts. Exact readback is required before completion.
A lost reply resumes only an exact subset of the same original attempt; extra
hosts, listeners, namespaces, a foreign serial or UUID, or a changed group,
image, pool or owner refuses. Completed allocations are never silently
recreated. No provider key values are returned in evidence or refusals.

Observation is read-only and repeats identity, explicit authorization and HA
proofs. Every declared listener must be active and reachable by TCP from the
bootstrap host. Each namespace load-balancing group must have an optimized
path and only optimized/non-optimized advertised paths across its gateways.
Evidence carries the stable subsystem serial and no key material. Native
readiness is not an initiator login, I/O, failover or physical qualification
claim. The request-derived deadline includes preparation, bounded resource
creation, separate cluster and resource observation, and the readiness retry
window; Go freezes it, the two phase budgets and the observation window as the
request's `budgets`, and the worker uses them without deriving them; the
gateway service unit freezes its observer's read bound as `observeBudget`. A subsystem retires with its cluster.

`nvmeof-native` names unavailable/refused qualified native commands;
`nvmeof-identity` names a changed backing, gateway, authorization or native
identity; `nvmeof-foreign` names a subsystem without this attempt's intent.
These are fixed, non-secret refusals with recovery guidance.

## RBD replication

[CephReplication](ceph-resources.md#cephreplication) has its own
`storage-ceph-replication-v1` implementation, `ceph.ReplicationVersion` frozen
request and `ceph-replication-evidence-v1` observation. Its two runtime scopes
come only from both clusters' original apply proofs. Scoped SSH keys and
proved host keys reach the controller worker as private files; no ambient SSH
configuration or context is consulted. Each endpoint selects the SSH key of
its proved bootstrap host, independent of the host list order. The existing
bounded ResourceWorker, registered native worker and private per-cluster
custody directory own effects.

The fixed native interface is `rbd mirror pool enable`, `mirror pool info`,
`mirror pool peer bootstrap create`, `mirror pool peer bootstrap import
--direction rx-only <pool> -`, `mirror image enable <pool>/<image> journal`,
`info`, `ls` and `mirror image status`. Ordinary owned-pool and cluster proof
reads precede these commands. Import consumes the token on stdin. Pool info
never uses `--all`, which exposes peer credentials. The source permits no
peer; the receiver permits exactly its recorded source UUID, site FSID,
client and `rx-only` direction. Custom site names and preexisting bootstrap
credentials refuse. Each effect is preceded by a durable original-attempt
marker; immutable pool/image/peer IDs and constant-time comparison with the
retained original token detect replacement. Tokens are capped at 1023 bytes,
matching the native importer's fixed input buffer. The source retains the
ASCII token on its host under the `ceph-replication-custody-v1` reservation
([native-side retention](secrets.md#native-side-retention)). Continuation re-proves native output against the retained token and never
replaces completed custody. Raw tokens and CephX keys otherwise stay in
worker/controller memory and stdin, never observations, diagnostics, argv or
public produced files.

Native bootstrap internals have debug logging of decoded tokens, so every RBD
invocation explicitly disables `debug-rbd`, `debug-rados`, and `debug-ms`
(`0/0`) and native log sinks. Bootstrap/import failures are opaque named
refusals, never native stdout/stderr. This boundary follows Ceph's
[bootstrap implementation](https://github.com/ceph/ceph/blob/v20.2.2/src/librbd/api/Mirror.cc)
and [stdin token import](https://github.com/ceph/ceph/blob/v20.2.2/src/tools/rbd/action/MirrorPool.cc).
Journal readiness follows native
[image mirroring status](https://github.com/ceph/ceph/blob/v20.2.2/src/tools/rbd/action/MirrorImage.cc).

For `i` images (1–3), apply makes `8+3*i` bounded calls: prepare both pools,
create/import token, enable each source image, observe both pools and each
image on both sides, then commit both endpoints. Each call reserves 660
seconds around a 640-second worker with 60-second native commands. The
three-image commit reads at most nine commands (540 seconds). Initial sync
adds one 1800-second retry window, a 60-second interruption allowance and
60 seconds of local margin: `(8+3*i)*660+1860+60` seconds (13,140 at three).
Observe makes `2+2*i` calls and reserves `(2+2*i)*660+60` seconds. No calls run
concurrently; retry polling clips its call timeout to the remaining window.
The ceiling is independent of core cluster enrollment's budget.

Closed refusal names are `request`, `artifact`, `ownership`, `evidence`,
`material`, `transport`, `remote-refusal`, `adapter-exception`,
`native-command`, `native-timeout`, `native-output`, `unknown`,
`foreign-cluster`, `foreign-pool`, `pool-identity`, `foreign-image`,
`image-identity`, `replication-identity`, `replication-unavailable` and
`replication-token`, plus existing SSH-policy refusals. Each preserves unknown
or partial effect unless both endpoint proofs establish completion. Evidence
is bounded to 16 KiB and contains only owner/request identity, both FSIDs,
owned/existing/ready flags and the ordered image IDs and synchronization flags.

## RGW multisite blocker

The native `ceph rgw zone create` route cannot satisfy the no-argv/no-log
credential boundary. Ceph's
[RGW manager](https://github.com/ceph/ceph/blob/v20.2.2/src/pybind/mgr/rgw/module.py)
accepts a token on stdin, but its
[RGWAM implementation](https://github.com/ceph/ceph/blob/v20.2.2/src/python-common/ceph/rgw/rgwam_core.py)
passes decoded access and secret keys as `radosgw-admin realm pull` argv and
logs native invocations, output and failures. The
[native CLI](https://github.com/ceph/ceph/blob/v20.2.2/src/rgw/radosgw-admin/radosgw-admin.cc)
assigns those pull credentials from CLI options, with no qualified stdin or
config credential route. JSON realm/zone imports do not provide a period
import: realm creation resets current-period identity, so they cannot safely
bootstrap authenticated pulls from stored zone credentials. Bootwright does
not clone upstream behavior with internal RADOS writes or accept an input
that can only refuse at execution. Multisite refusals stay in force.

Not yet met: RGW multisite through a native secret-safe interface, with
initial-sync and failover evidence; tracked as
[B483](milestones/m2.md#b483).
