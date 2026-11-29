# Context ownership across reinitialization

Proposed definition for [B568](../milestones/backlog.md#b568) and
[Q130](../milestones/backlog.md#audit-remediation-decisions). It follows the
random identity direction in [D155](../milestones/backlog.md#d155). The next
implementation must qualify its affected ownership boundaries before switching
the default build to the new shape. The description rules can already be
inspected offline. [Field update rollout](reconciliation-scenarios.md#direction-for-scenarios-that-change-a-realized-object)

## Registry identity

Workspace allocates an opaque `ownershipId` from 16 bytes of operating-system
randomness when it saves the first initializing reservation. Its representation
is `ctx-` followed by 32 lowercase hexadecimal characters. The registry
requires it in every context record and refuses duplicate, missing and malformed
identifiers before opening lifecycle areas. Reuse the context store's random
allocation source and atomic registry publication. If allocation or publication
fails before the reservation commits, no candidate ID confers authority. If a
reservation commits and its reply is lost, retry reopens the exact ID from that
reservation. The ID is immutable through initialization, selection, apply,
destroy and local deletion. Initialization after deletion allocates a new ID.

The context name remains the lookup and presentation key. The existing
descriptor-based directory proof still guards reads and transactions. The new
field carries no secret material and has no authorizing power by itself. A
directory with the wrong inode still refuses even when its records carry the
expected ownership ID. A directory or native object with a copied ID still
needs the remaining identity proofs. [Reservation publication](../../internal/workspace/contextfs/initialization_linux_amd64.go) ·
[Registry validation](../../internal/workspace/contextfs/records.go) ·
[Directory identity](../contexts.md#recorded-directory-identity)

## Lifecycle and evidence

Workspace supplies the registry ID and the existing directory identity through
the same locked lifecycle snapshot. Lifecycle records the ID explicitly on
each operation and admitted invocation. Selection history remains owned by
Workspace. It binds each receipt to the ownership ID alongside its existing
directory proof. Store validators and the lifecycle readers verify the binding
on every reachable record before using it for settlement, exact continuation,
removal, inspection or readiness. An inconsistent chain refuses without
collection, secret reopening or native execution.

Every frozen request that can act on a Bootwright-owned native target carries
the expected ownership ID. Cross-context references carry the target owner's
proof from its own evidence when sharing is already supported. A removal
inherits its creator's frozen owner and native identifiers. A caller-supplied
name, a newly selected manifest or a runtime guess cannot supply that owner.
The exclusive lease verifies the registry ID, directory proof, selection and
recorded head against the reviewed decision before work starts. Keep context
ownership and creation identity distinct so a later apply in the same context
cannot satisfy an earlier holding's creator proof by matching the context ID
alone. Existing operation and provider identifiers keep that role where they
already prove it. [Lifecycle snapshot](../../internal/reconciliation/lifecycle/contracts.go) ·
[Operation record](../../internal/reconciliation/operationstore/records.go) ·
[Mutation safety](../state-reconciliation.md#mutation-safety)

## Native ownership

Keep human and native lookup names where the current implementation uses them
for diagnostics, networking or resource claims. A same-name occupant with
a different or missing valid ownership ID refuses. Derive new deterministic
libvirt UUIDs, MAC addresses, disk serials and NetworkManager connection UUIDs
using the ownership ID as a separate NUL-delimited input to their existing
domain-separated digests. Update all producers and consumers of those
identifiers together, including Redfish system URLs, inventory, installer
machine identity, disk selection and removal. The owner component of a structured
marker is the full `ownershipId`. Preserve the marker's existing target and
creator fields. Where a capability has no marker, use an exclusively created,
root-owned record adjacent to the resource or a proven native metadata field.

| Boundary | Required proof |
| --- | --- |
| Libvirt provider and Machine | Match the provider and resource identity, the full owner in domain, network and pool metadata, and the new UUID or existing native identity. Carry it through trunk and VLAN profiles, firewall and routing units, media roots, disk directories and the BMC unit and TLS files. A same-name occupant or disk directory without ownership evidence refuses before definition, writes, start, stop or deletion. [Frozen Libvirt requests](../../internal/substrate/libvirt/requests.go) · [Current identity derivations](../../internal/substrate/naming.go) |
| Managed services and artifact server | Require matching owner evidence for the content root and service unit before writing files, replacing a unit or accepting the active listener as owned. Check the bound address and transport separately. An active container and an answering port only prove presence. Keep retention and external service semantics. [Service observation](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/infra_service.py) · [Artifact server observation](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/artifact_server.py) |
| Installers and remote consumers | Include the owner in the installation marker and require it with the existing pinned target and request digest at every action boundary. Follow the frozen evidence to any emulated controller or shared artifact placement. Existing physical identity, disk selection, power and quiescence checks still apply. [Installation marker](../../internal/managedos/installation/requests.go) |
| Other integrations | Audit every owned create, adoption, observation and inverse against the new registry ID. Carry the owner through the operation and request evidence. Preserve stronger already-frozen provider identifiers, such as a KubeVirt UID, a vSphere instance UUID or the original Ceph apply and FSID. A native consumer continues to select the original creator and its evidence even after a desired-only receipt. [vSphere ownership](../../internal/substrate/vsphere/capability.go) · [KubeVirt reset proof](../../internal/substrate/kubevirt/root_reset.go) · [Ceph ownership](../../internal/storage/ceph/capability.go) |

The proof compares the full ID. A local controller lease coordinates only its
own contexts. Where two Bootwright writers can inspect the same target,
the capability uses a native create-if-absent or equivalent atomic claim for the
complete target set before creating or modifying it. Claim keys follow the
native contention scope, such as the bound port and transport or the disk
path. Writers with different ownership IDs contend on the same key. A wrapped
host operation may hold a common host-local lock around proof and effect where
all Bootwright writers participate. Each process that can change the target
proves the exact owner within the same fence. Shared external claims need
their own conditional mutation or the existing refusal. Treat timeout,
malformed output and disagreement as unknown. Unknown and foreign targets
refuse before effects.

A durable claim records the owner, resource key and creator before dispatch
where a create may leave partial state. If a process dies after claiming, only
the same admitted creator may resolve the interruption through its recorded
attempt and fresh read-back. Crashes before claim publication confer no right to
adopt a resource. An already present native target with a missing or
contradictory claim refuses. Remove a claim only after the owner's inverse
proves removal or an existing retention rule transfers the surviving artifact
out of the claim's scope. Keep path, marker, credentials and socket evidence
bounded and use the frozen target for every retry.

## Cutover and restore

Switch the registry shape and affected writer and reader contracts in the
same verified delivery. Use the fixed development format policy. A new build
refuses a live old-shape store before effects, and the prior build's strict
reader refuses new-shape live contexts. Do not infer an ID from a name, fill a
missing field on read or stamp new ownership onto an old resource. In-flight
operations and environments that still exist stay with the originating build
until completion or exact removal there. Keep the old state root and the
original executable available for that work. Use a fresh root on another
controller when both builds are needed, and keep shared host resources subject
to their ownership checks. The new build treats an occupied old-name locator
as foreign. Document the impact and retirement path with the implementation
contract change. [Development formats](../project.md#design-priorities-and-non-goals) ·
[Existing recovery guidance](../../internal/workspace/contextfs/registry.go)

A whole-store recovery preserves existing IDs together with their operation
and credential evidence. The existing matching-backup boundary governs which
image can be reopened. Ordinary directory copies cannot rebind the store, and
a recovered copy must never run alongside the original or beside native state
that moved after the backup. Random context IDs distinguish fresh
initialization. Clone detection and rollback safety retain their existing
gates. [Format and restore boundary](../contexts.md#format-and-restore-boundary) ·
[Snapshot detection](../milestones/backlog.md#b1346) ·
[Seal counter recovery](../milestones/backlog.md#b103)

## Implementation checkpoints

1. Build registry allocation and operation attribution together with the first
   Libvirt provider, machine and installer consumer in one task branch.
   Exercise init retry, cancellation, entropy and publication failures,
   delete/reinitialize and copied records. Prove two independent stores can
   describe the same context and Machine names while producing different
   identities. Verify that the directory proof and selected revision checks
   still refuse stale confirmation.
2. Close every affected writer and reader on that branch, including managed
   services and artifact publication. For each boundary test absent, owned,
   old-shape, foreign, unreadable, conflicting and partially created targets.
   Run the two-writer race against one target. Assert that the losing apply and
   destroy make zero effects and that any original owner can still recover its
   interrupted work and remove its holdings exactly once. Test old and new
   registry shapes against both closed readers with synthetic records.
3. Require the contract goldens, full gate, race checks and independent review
   for the combined activation. The release must prove agreement among every
   identity producer and consumer. Keep interactive description acceptance
   gated until that implementation passes and B568 closes. Deliver the
   receipt in its own lifecycle slice. Run the operator campaign after the
   complete low-risk field set is supported.

The first implementation checkpoint exercises a real consumer while the
feature branch is under review. Activate the registry change with the proved
native boundaries so the cutover provides ownership protection.
