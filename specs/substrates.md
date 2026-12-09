# Substrates

Substrate owns the realization of a declared `InfraProvider` and of the
Machines it hosts: the provider host's virtualization runtime and networks,
each Machine's virtual hardware and management controller, and the normalized
identity and power operations other domains consume. The
[kind schemas](api/machines.md) own declaration; [state reconciliation](state-reconciliation.md)
owns operations, ordering and durable records; [managed OS](managed-os.md)
owns what is installed on a realized Machine.

A substrate is a [lifecycle capability](state-reconciliation.md#plan-and-execution)
that plans two block families: one provider-host block per `InfraProvider` in
the `substrates` stage, and one machine block per hosted Machine in the
`machines` stage. A substrate whose provider host runs nothing Bootwright
installs plans no host block at all, so an Environment of physical machines
has an empty `substrates` stage; a KubeVirt provider's host block is a
read-only proof of the host cluster it is given. The machine family has one implementation
per substrate arm, so a block resolves by kind and implementation together.

## Selection and refusal

### Selection

This contract realizes the libvirt, bare-metal, KubeVirt and vSphere Machine arms. The arm an
`InfraProvider` declares is the selector: `libvirt` selects the implementation
identities `substrate-host-libvirt-v1` and `machine-libvirt-v1`, `baremetal`
selects `machine-baremetal-v1`, and `kubevirt` selects
`substrate-host-kubevirt-v1` and `machine-kubevirt-v1`, whether it names its
host through `kubeconfigRef` or `hostClusterRef`. `vsphere` selects
`machine-vsphere-v1`. A provider host block
is planned for every libvirt and KubeVirt `InfraProvider` in the selected
graph, and a machine block for every Machine on any realized provider whose
OS is not provided (`os.install` or `os.clusterInstalled`). A bare-metal `InfraProvider` plans no block
of its own: `machine-baremetal-v1` claims it, realized only through its
Machines. A KubeVirt provider's block only proves the host it is given and
changes nothing on it. Provided Machines are never realized; one reached over
SSH plans only the [server claim](#physical-machine-realization) of
`machine-hardware-v1`. On a vSphere provider, the Machine block serves standalone
`os.install` Machines. [M9](milestones/m9.md) owns cluster workload qualification.

### Implementations

Which arm realizes a Machine is settled once from its provider and frozen in
the realized target. No consumer derives those facts again. Consumers hand
the frozen arm to the machine port dispatcher, which refuses an unknown arm
before the consumer's first effect ([machine port](architecture.md#roles)). Each request that
reaches a machine port also freezes one `machinePort` object per target from
the realized target: the controller's endpoint and transport verification, the
volume a pushed image is written to, and the names of the material variables
that hold the controller's account, trust bundle and pinned identity, never
their values. The capability writes the controller's material under those
names, and the collection's `machine_port_access` filter resolves it, so a
consumer adds only its operation's arguments. A new arm follows
the [implementation touch set](architecture.md#adding-an-implementation-of-an-existing-capability).

Each arm's Machine binding declares the role realizes-machine in its
[contract record](state-reconciliation.md#capability-contract): it reads the
Machine's power, deletes (libvirt, KubeVirt, vSphere) or releases (bare
metal) it, and resets its root disk (libvirt, KubeVirt) or says why it does
not (vSphere, bare metal). The libvirt provider host is the input-carrier
that carries its managed Networks. The hardware binding of a provided host
claims the Machine and never powers it (claims-machine).

### Realized target fields

`TestRealizedTargetFieldTableMatchesTarget` holds this sole field inventory
to [`substrate.Target`](../internal/substrate/target.go).

| Field | Meaning |
| --- | --- |
| `Delivery` | The arm's boot-media delivery method. |
| `Provider` | The selected InfraProvider's name, when one is declared. |
| `Substrate` | The Machine's substrate arm, which follows its provider ([hardware and substrate](api/machines.md#hardware-and-substrate)). |
| `Port` | The arm whose machine port reaches it. |
| `Physical` | Whether operator-owned hardware exists before and outlives this context. |
| `TPM2` | Whether pre-boot verification must prove the TPM requested by the selected VM profile. |
| `Controller` | The exact management endpoint, its credential and transport trust, including an arm's management API and the volume a pushed image is written to. |
| `Identity` | The channel and handles that prove the Machine's contents. |
| `Interfaces` | Presented interface names and reported hardware addresses, in declared order. |
| `RootDeviceHints` | The Machine's whole-root-disk selectors. |
| `Firmware` | The selected firmware settings, when present. |
| `PlacementMachine` | The Machine whose host reaches the management endpoint. |

KubeVirt realizes installer-provisioned Machines for a cluster.
[vSphere Machine realization](#vsphere-machine-realization) serves standalone
managed RHEL Machines. Both use their native management API behind the
substrate port.

The libvirt provider host is the Machine `spec.libvirt.machineRef` names. It
must be OS-ready and reachable through one of the
[placement arms](infrastructure-services.md#placement-arms-and-credentials)
managed services use: the controller arm when it is the Environment
controller, otherwise the SSH arm with its bound identity and host key. Either
arm's claims, its emulated BMC's socket included, are published as
[host reservations](infrastructure-services.md#host-reservations) states,
SSH-placed ones qualified by that host and its BMC endpoint's shared `bmc:`
key unqualified on every placement. A bare-metal
provider has no host: its Machines are reached at the BMCs they
declare, always from the controller Machine.

A provider whose emulated BMC would listen on an address a BMC endpoint
cannot name, such as a wildcard, refuses at admission
([libvirt arm](api/machines.md#libvirt-arm)): every hosted Machine's BMC
endpoint must be one address its consumers can name. Selection keeps the same
refusal, before registration, for state that bypassed admission. A provider
whose `certificateRef` names a generated `tlsCertificate` whose
`ipAddresses` do not include that `bindAddress`, compared as Go's hostname
verification compares an IP, also refuses at admission, with the remedy to add
the address to the Secret's `spec.source.generated.ipAddresses`, import the
change with `bootwright context update`, then run `bootwright secret generate`.
A stored certificate's names are proved only when a fresh apply binds it.

### Refusal table

Each row is one refusal of the provider host lifecycle capability, and
`TestSubstrateRefusalTableMatchesUnsupported` holds its `Unsupported` to it.
Its reason and remedy are the diagnostic's message and remediation, in which
`<provider>` is the refused provider or the refused Machine's provider and
`<machine>` the refused Machine and `<cluster>` the provider's host cluster. A Machine is refused beside its provider.

| Refusal | Path | Reason | Remedy |
| --- | --- | --- | --- |
| A KubeVirt provider on a host without OpenShift Virtualization | a KubeVirt provider's `spec.kubevirt.hostClusterRef` naming a cluster on which no add-on instance provides `kubevirt` | `a KubeVirt provider hosted by <cluster> needs an add-on instance on that cluster that provides kubevirt, which owns the provider's namespace and access` | `bind the kubevirt package to <cluster>, or name the host through spec.kubevirt.kubeconfigRef on <provider>` |
| A KubeVirt provider on a host whose kubevirt add-on is authored | a KubeVirt provider's `spec.kubevirt.hostClusterRef` naming a cluster on which only an authored `ClusterAddon` that declares `provides: [kubevirt]` provides `kubevirt` | `a KubeVirt provider hosted by <cluster> needs the built-in kubevirt package on that cluster, which alone renders the provider's namespace, service account and roles, and <addon> that provides kubevirt does not` | `bind the kubevirt package to <cluster>, or name the host through spec.kubevirt.kubeconfigRef on <provider>` |
| A hosted KubeVirt provider's segment on no host secondary network | a segment of a KubeVirt provider with `spec.kubevirt.hostClusterRef` whose `networkRef` names no `ClusterUserDefinedNetwork` among the host's `spec.networking.secondaryNetworks` | `a KubeVirt provider hosted by <cluster> attaches only to that cluster's secondary networks, whose selectors label the namespace its kubevirt instance owns, and segment <segment> names another network` | `name a ClusterUserDefinedNetwork among spec.networking.secondaryNetworks of <cluster> in segment <segment> of <provider>` |
| A template-backed Machine on KubeVirt | a Machine on a KubeVirt provider whose install profile selects `templateClone` | `this executable cannot yet provision a KubeVirt Machine from a template snapshot` | `use a build that realizes KubeVirt template cloning (B1166)` |
| A Bootwright-installed Machine on KubeVirt | a Machine on a KubeVirt provider that selects the Anaconda install path | `a KubeVirt Machine is realized for an installer that supplies its operating system, and this one names an install profile` | `declare spec.os.clusterInstalled on <machine> instead of spec.os.install, or host it on a baremetal or libvirt provider` |
| A KubeVirt profile without a size | a non-provided Machine on a KubeVirt provider whose profile's `cpu`, `memoryMiB` or `diskGiB` is `0` | `a KubeVirt machine is created with the CPU count, memory and root disk its profile declares, and its profile <profile> declares one as zero` | `set cpu, memoryMiB and diskGiB above zero on profile <profile> of <provider>` |
| A KubeVirt NIC on an unrealized network kind | a NIC of such a Machine whose segment's `networkRef` is neither a `k8s.ovn.org` `ClusterUserDefinedNetwork` nor a `k8s.cni.cncf.io` `NetworkAttachmentDefinition` | `a KubeVirt NIC attaches to a Localnet ClusterUserDefinedNetwork or a bridge NetworkAttachmentDefinition, and segment <segment> names another kind` | `select a ClusterUserDefinedNetwork or NetworkAttachmentDefinition segment for every NIC of <machine>` |
| An emulated BMC no endpoint can name | a libvirt provider's `spec.libvirt.bmcEmulation.bindAddress` that is not one unicast host address | `an emulated BMC listens on one unicast address its Machines' BMC endpoints can name, and this provider's bindAddress is not one` | `set spec.libvirt.bmcEmulation.bindAddress on <provider> to one unicast host address` |
| A provider using more existing bridges than its use reservation holds | a libvirt provider whose `segments[]` name more than 64 distinct bridges | `a libvirt provider's bridge-use reservation claims one shared key for each bridge its existing-bridge segments use, within the 64 keys one reservation holds, so they use at most 64 bridges` | `name at most 64 distinct bridges in spec.segments of <provider>` |

## Qualification

One row per realized arm and management-controller family, with the operator
gates that qualify it. The [acceptance ledger](../docs/acceptance.md#ledger)
owns the dated rows that accepted part of it. The vSphere gate covers standalone Machines.

| Arm | Management controller | Operator gates | Ledger rows |
| --- | --- | --- | --- |
| `vsphere` | vCenter | [B99](milestones/m1.md#b99) | [acceptance ledger](../docs/acceptance.md#ledger) |
| `libvirt` | emulated Redfish service (sushy-tools) | [B74](milestones/m1.md#b74), [B75](milestones/m1.md#b75), [B76](milestones/m1.md#b76), [B326](milestones/m1.md#b326), [B346](milestones/m1.md#b346), [B703](milestones/m1.md#b703) | [the ledger](../docs/acceptance.md#ledger)'s rows whose example runs a libvirt provider |
| `baremetal` | physical Redfish BMC | [B70](milestones/m1.md#b70), [B73](milestones/m1.md#b73), [B78](milestones/m1.md#b78), [B305](milestones/m1.md#b305), [B319](milestones/m1.md#b319) | `unrun` |
| `kubevirt` | the host cluster's Kubernetes API (OpenShift Virtualization) | [B731](milestones/m3.md#b731), [B732](milestones/m3.md#b732), [B883](milestones/m4.md#b883), [B88](milestones/m3.md#b88) | `unrun` |

### Candidate qualification

Qualify a candidate against the changed boundary. A workload-only change uses
paired intent fixtures and an emulated lifecycle rehearsal. A change to a
physical arm, ownership proof, management transport, disk identity or retry
behavior also exercises that path on a spare with the production hardware
model, BMC firmware and relevant storage and network capabilities. Record the
build and the observed limit of each result in the
[acceptance ledger](../docs/acceptance.md#physical-qualification-row).
Emulated controller responses qualify shared contracts, not physical firmware
behavior.

Use a separate non-production context and scoped credentials for the spare.
Start with the [read-only Machine check](cli/commands.md#command-and-flag-catalog).
An incomplete observation does not authorize an effect. A successful check
does not prove virtual-media boot, installer disk selection, reboot or removal.
Exercise the affected effects only after reviewing the spare plan and its
data-loss authorizations. The
[spare rehearsal](../examples/machines/lab-baremetal/README.md#candidate-hardware-rehearsal)
owns the operator sequence.

If the candidate will take over a context created with a deployed build,
rehearse from completed and interrupted operations made by that build, not
only from a fresh candidate operation. Keep the originating executable and
matching runtime available. A candidate that cannot prove the saved contract
refuses before effects. Demonstrate continuation or cleanup with the
originating build under the
[saved-operation guard](state-reconciliation.md#dependency-safety-during-recovery).
`TestAnIncompatibleCandidateLeavesTheDeployedBuildAbleToRemoveItsEffects`
holds that refusal and recovery in-tree.

## Provider host realization

The block `substrate-host-<provider>` realizes the host's virtualization
runtime, the managed Networks that name the provider, with the trunks and
VLAN legs of its tagged ones, the bridges its segments name, and the pool its
emulated BMCs stage virtual media in.

**Hypervisor closure.** The runtime is the libvirt daemon with its QEMU/KVM
emulator, `qemu-img`, `swtpm` for emulated TPMs, the libvirt client, and `podman`,
which runs the emulated BMC's container. On the
controller it is a [context prerequisite](controller.md#the-controller-stage)
selected by the provider's host reference, so the controller block installs it
and this block proves presence only, refusing before it defines anything and
naming the stage that supplies it. On an SSH host this block installs the named
packages, `podman` among them, with the host's native package manager, which
resolves them when the block applies from the repositories that host already
configures; a host holding the hypervisor but not `podman` installs it too
(`TestAProviderHostOnAnSSHMachineInstallsTheContainerRuntime`): versions are
not pinned, and no before-state is published or authorized, so this
installation is not the frozen native transaction the controller stage makes.
The libvirt driver daemons this provider's own resources
live in — the hypervisor the `uri` answers on, the network driver that owns a
managed Network's bridge, and the storage driver that owns the media pool —
are each started and enabled to start with the host, because a network or pool
set to autostart is only restored by the driver that owns it: a socket-activated
driver leaves both absent until something asks for them, so a host that
restarts carries neither. The declared `uri` must answer before any network or
pool is defined. The apply reads every network, bridge and pool it decides on —
the foreign-network refusal, the proof that each external bridge is present,
the identity a definition offers back, and whether the pool is defined — from
an observation taken once those daemons run and the `uri` answers, because a
driver that was stopped answers for none of them and virsh reports that exactly
as nothing defined, and the bridge of a network set to autostart appears only
once its driver runs. A managed network or the pool whose driver still does not
answer refuses before anything is defined.

**Managed networks.** Each [managed `Network`](api/networks.md#libvirt-arm)
without `vlan` naming the provider becomes one persistent libvirt network named
`bootwright-<context>-<network>`, owning its `bridge`, which the
definition writes as an XML-escaped attribute value, carrying its
`hostAddress` with its CIDR's prefix, forwarding as `forward` selects, with the
built-in resolver and DHCP disabled so a managed `DNSServer` may bind the
bridge address, placed in the host firewall's trusted zone through explicit
`zone="trusted"` on the XML bridge so its guests reach the controller's managed
services, and carrying ownership metadata naming the context, its
`ownershipId`, the provider, the Network and the creating apply (the XML attribute keeps the name
`attachment`). A
provider segment's bridge is proved present as a bridge
device, a `/sys/class/net/<name>/bridge` directory rather than any interface of
that name, and is never defined, changed or removed; the fabric behind it is
provided and only verified ([project](project.md#product-scope)). The
[host-wide rules](api/networks.md#libvirt-arm) give each bridge and each
managed prefix of a host one owner
(`TestOneHostNeverOverlapsTwoManagedPrefixes`). A
network requires the frozen UUID and exact owner metadata for this context,
its ownership ID, provider, Network and creating apply. Mutations use the
UUID, not the reusable name. A same-named network with a different UUID or
with missing or different owner metadata refuses on apply and
on destroy before any network or pool is defined, stopped or removed; an owned
network whose definition differs from the frozen request is redefined, and
restarted while it runs another one. Each managed network is started before it
is set to autostart, so a start that fails leaves no definition that starts
with the host.

An ordinary main-table default route through gateways is neither a collision
nor a shadow warning. Defaults in policy tables and on-link defaults still
refuse when their address family overlaps the managed prefix.

Before it defines a managed network, the apply reads the host's addresses,
routes, IPv4 and IPv6, and link names. A link of the managed bridge's name that
no owned network of this context runs, or a route that no owned network of this
context holds and that is identical to the managed prefix, nested inside it or
broader than it and on-link (no gateway), refuses `runner.task-failed` before any
network is defined, naming the link or the route and the Network's `bridge`
or address as the field to change. A route of the main table that is broader
than the managed prefix and names a gateway on every hop, a VPN `/8` covering
it for one, is admitted with a warning: the managed network's connected route
wins by longest prefix, so only that route's hosts inside the prefix stop being
reached through the gateway. The apply reports each such route, as the host
carried it before any network was defined, as a `libvirt.network-shadowed`
[adapter warning](architecture.md#the-adapter-result-protocol) of its completed
result, which the run's diagnostics and `status` carry; it names the route, its
gateway and device, the prefix and the Network, and is no evidence and
changes no outcome. The apply also writes each to the adapter's output before it
defines anything, so one that does not complete, and so reports none, still
shows it there. Such
a route in any other table still refuses, because a policy rule, a strongSwan
table 220 for one, can select that table before main and send the host's
traffic for the prefix through the gateway; so does a multipath route with an
on-link hop. A route is held by an owned network only when every hop is on that
network's bridge. A read the host does not answer proves nothing and refuses
the same way, because libvirt's own collision checks are partial and come only
once a network starts.

**Refused VLAN subnets.** A managed bridge carries each Network in
`taggedNetworkRefs` between guests only, so the host holds no connected route
for its subnet and a guest's packet for it would follow the host's default
route out through the NAT. For each such Network, in each family it declares,
whose subnet the host holds no address in (a managed Network of a provider on
that host has its own connected route, and an address the host Machine declares
inside the subnet is one), the request freezes the subnet in `refusedPrefixes`,
canonical and in order, once however many bridges carry it; more than 64
refuse `api.invariant` at the provider, with no field path, when the request
is planned; the message names the managed Networks' `spec.libvirt.taggedNetworkRefs`. The host holds an
`unreachable` route for each, so the guest is refused with an ICMP unreachable
and nothing leaves through the uplink. libvirt's network XML cannot express it:
its `<route>` element needs a gateway and adds a route through that gateway,
and the host firewall's configuration is never changed.

The routes belong to one unit,
`bootwright-<context>-<provider>-vlan-refusal.service`, set in
`vlanRefusalUnit` whenever the provider defines a managed network or a VLAN
leg, with or without a subnet to refuse, so an apply that stops refusing a subnet removes
the unit it installed. It is a oneshot with
`RemainAfterExit=yes`, enabled under `multi-user.target.wants` so the routes
return after a restart, and its file names each route as `ip route add
unreachable <subnet> proto 251 metric <metric>`, deleted by the same key when
the unit stops, also after a failed start. Ownership is the unit: a regular
root-owned file of mode 0644 that starts with the mark line naming its own
name (mark `# Bootwright owned VLAN refusal: <unit>`, held by
`test_a_foreign_unit_refuses_before_mutation`), a symbolic enablement link pointing at it, no
`<unit>.d` drop-in directory and no override beyond
[owned unit drop-ins](#owned-unit-drop-ins) allows; anything else of that name refuses, naming it, on apply
and on destroy before an effect. A route's identity is its `unreachable` type,
protocol 251, the main table and the unit's metric: 2^30 plus the first four
bytes of the SHA-256 of the unit name, big-endian, modulo 2^30. The kernel keys
a route by table, destination, TOS and metric, so two units that refuse one
subnet, two providers of one context on one host or two contexts, hold two
routes; a unit adds, deletes and reports only routes of its own metric and
never removes another's. Each provider refuses every subnet its own managed
Networks carry, so a
provider's apply or removal never depends on another's and its subnets stay
refused while any unit holding them runs. Metrics from distinct names differ
unless their hashes collide, which no host-wide registry rules out; the
[collision refusal](#refusing-routes-left-behind) catches it. An apply
rewrites the file when the subnets changed, stopping the running unit first so
its old routes go, and starts it again; a replay over a unit that holds exactly
its routes changes nothing, and one whose route was deleted restarts the unit.
Destroy stops and removes the unit and its enablement after the networks, and
resets a failed unit's state, then deletes the refusing routes the unit's own
key still holds, as [refusing routes left behind](#refusing-routes-left-behind)
specifies.

Not yet met: a provider that loses its last Network keeps its units; tracked as [B1229](milestones/backlog.md#b1229).

Before it installs anything, and before any network is defined, the apply reads
every IPv4 and IPv6 route of every table, and an unanswered listing refuses.
A route that is identical to a subnet, nested inside it or broader than it
refuses `runner.task-failed` naming the route, its type, device and table and
the subnet, and is never replaced, unless it is the main table's route through a
gateway on every hop that is strictly broader than the subnet, the default
route for one, which the refusal exists to override. Another unit's refusing
route, protocol 251 in the main table under another metric, refuses the same
traffic under its own key and coexists; a refusing route under this unit's
metric for a frozen subnet is the unit's own key: the apply deletes it by that
key before it starts an absent or stopped unit, and the unit's `ip route add`
still refuses a foreign route that appears under it. One for another subnet is
exempt only while the owned unit runs, and otherwise refuses. The listing is
numeric (`ip -N`), because `ip` prints a protocol by any name the host's
`rt_protos` gives it. This includes the host's own `local` and `broadcast`
routes, so an address the host holds inside a subnet it was to refuse also
refuses the apply. The request reserves the unit beside the readiness unit. The
observation reports `vlanRefusal`: the unit's `name`, `answered`, `present`,
`owned`, `enabled` and `state` and `routes`, the frozen subnets the host holds
as an unreachable route of protocol 251 in the main table under the unit's
metric, in canonical order. Presence evidence requires the unit owned, enabled
and active and `routes` equal to `refusedPrefixes`, or neither unit nor route
when there is none; removal evidence requires an answered observation with the
unit, its enablement and every route gone.

A managed network carries one IPv4 or IPv6 prefix, and its Network's `mtu`
unless that is 1500, the MTU libvirt and the kernel already give; a Machine's
NICs attach, each in declared order, to the segment its `nics` entry names
([machines](api/machines.md#machine-profiles-and-segments)).

A [tagged managed `Network`](api/networks.md#tagged-managed-networks) is a
VLAN leg on a trunk instead, as [trunks and VLAN legs](#trunks-and-vlan-legs)
specifies.

**Firewall readiness.** A provider with a managed network or a VLAN leg
requires firewalld enabled and running, prepared by a
[managed host firewall](managed-os.md#host-firewall-requirements) or the
operator. It owns only its NetworkManager connections, whose trusted-zone binding NetworkManager
makes when it activates them, and its own nftables
[routing table](#routing-table).
It owns one readiness unit named
`bootwright-<context>-<provider>-firewalld-ready.service` and exactly its
enablement link under `virtnetworkd.service.wants`. The oneshot unit runs after
`firewalld.service` and before `virtnetworkd.service`, checks actual
`firewall-cmd --state` readiness with a 75-second start bound, and keeps its
successful state with `RemainAfterExit=yes`. The driver pulls it in through
`Wants`, delaying network autostart until the probe succeeds or its bound
expires; a failed probe does not prove provider completion. Every host adapter
apply attempt also probes current firewall readiness rather than trusting a successful oneshot
from earlier in the boot. Missing readiness
refuses with a remedy; it is never inferred from systemd's active state alone.
An external-only provider creates no readiness unit.

The unit and enablement link must match this provider's exact frozen ownership;
unknown files and different enablement targets refuse before replacement or
removal, and overrides follow [owned unit drop-ins](#owned-unit-drop-ins). A loaded
barrier must still prove effective `Type=oneshot`, `RemainAfterExit=yes`, its
75-second start timeout and the required firewall-before-driver ordering;
incompatible defaults refuse. Host completion proves its
`firewallReady` evidence (`name`, `answered`, `present`, `owned`, `enabled`,
`ready`, `state`) covers the frozen unit and that it is owned, active and
enabled. Its `ready` flag proves current firewalld enablement and readiness,
independently of an earlier oneshot success.
Destroy removes only that unit and link, and absence requires both gone.

The explicit XML zone is required: libvirt 12's
[`networkAddFirewallRules`](https://github.com/libvirt/libvirt/blob/v12.0.0/src/network/bridge_driver_linux.c)
selects its own default zone when the XML omits one, overriding an earlier
bridge binding. Its
[`firewalld_dbus_signal_callback`](https://github.com/libvirt/libvirt/blob/v12.0.0/src/network/bridge_driver.c)
reapplies network firewall rules after firewalld reloads. A permanent bridge
binding alone therefore cannot preserve trusted-zone access. The readiness
barrier retains libvirt's zone ownership without changing global daemon units
or their drop-ins.

The apply reads, for each managed network, both the definition it runs and the
one libvirt keeps for its next start, and compares each value this contract
sets, ignoring what libvirt adds of its own such as the UUID and the bridge MAC
address. A network carrying the frozen request in both is left as it is, so a
replay defines nothing; any other, a missing one included, is defined from the
frozen request. Defining an active network changes only the definition it next
starts from, so an owned active network that runs another definition is then
stopped and started again, and runs the frozen one, which its completion
proves. Stopping a network disconnects every domain plugged into it or its
bridge, so the apply restarts it only when the hypervisor answers, by UUID, for
every domain that is not shut off and none is plugged into it
(`test_a_numeric_guest_name_cannot_select_another_running_domain`). Before
changing a network in use, `libvirt.guests-running` lists
attached domains up to the refusal record's bound. It gives a context-bound
`bootwright machine stop` command for each named Machine it proves is this
context's. Stop or detach foreign domains on the host and verify any remaining
attachments before repeating. `libvirt.guests-unanswered` names the connection
to restore when the hypervisor did not answer.

**Virtual-media pool.** One directory pool `bootwright-<context>-<provider>-vmedia`
beneath `/var/lib/libvirt/images/bootwright/<context>/providers/<provider>/vmedia`,
targeting exactly that directory, active and set to autostart, is the only
location the provider's emulated BMCs may fetch media into. It is started
before it is set to autostart. A pool carries no ownership metadata. Its
definition must have the frozen UUID and target path, and its directory must
bear the creating apply's ownership mark. A same-named pool or a directory
that fails either proof refuses on apply and destroy. Bootwright also refuses
to remove a media directory that still holds files or volumes.

The networks and pool this block owns are out of use only when the host shows
it. A fresh destroy probes the host under the
[removal gate](state-reconciliation.md#quiescence-before-removal) before it
registers: an unrecorded observation publishes, instead of the evidence, each
owned active network and present trunk with whether the hypervisor answered
for its guests and every domain but the removed Machines', which probe
themselves (a listing past its bound says there are more). Such a domain refuses `destroy.in-use`, naming it and the
network or trunk, with stopping or detaching it as the remedy; an unanswered
listing reads unproved. The removal still refuses, before it stops anything,
while the hypervisor does not answer which domains are plugged into a managed
network or its bridge, or answers one that is not shut off, naming the
network and each such domain as the apply's restart refusal does: that guards
a domain started after the probe.

**Reservations.** `bridge:<name>` for every managed Network, because a
bridge name is host-global; `prefix:<masked prefix>` for every managed
Network, because the host routes its prefix to that bridge;
`libvirt-network:<name>` for every managed network; `libvirt-pool:<name>` for
the pool and `path:` for its directory; `bridge:<bridge>` for every trunk,
and `bridge:<device>` and `prefix:<masked prefix>` for every leg, because a
link name and a connected route are host-global; `nm-connection:<name>` for
every trunk and leg, because a NetworkManager connection name is host-global
and two contexts can derive one name (context `a` with Network `b-c` and
context `a-b` with Network `c` both name `bootwright-a-b-c`); and `unit:<name>` without the
`.service` suffix for the provider's
firewall readiness unit and for its VLAN-refusal unit when it has managed
networks or legs, and for its routing unit, whose name is also its table's
(`TestHostReservationsClaimEveryManagedNetworkAndThePool`,
`TestTheHostReservationClaimsTheTrunkLegsAndRoutingUnit`). One host defines
at most 20 managed Networks across its providers, a host-wide rule of the
[Libvirt arm](api/networks.md#libvirt-arm), so a provider's reservation uses at
most 64 keys, all one reservation holds: 20 × 3 network keys, two pool keys
and the readiness and VLAN-refusal unit keys. Each trunk counts as a managed
Network and claims two keys, each leg three and the routing unit one, so k legs
on t trunks claim at most 4 + 1 + 3 × (20 − k − t) + 3k + 2t = 65 − t ≤ 64
keys, the bound unchanged, with exactly 64 when one trunk carries every leg
([controller record](contexts/controller-record.md#bounds),
`TestTheManagedNetworkBoundKeepsTheHostReservationWithinItsKeys`,
`TestTheManagedNetworkBoundWithATrunkKeepsTheHostReservationWithinItsKeys`).

The provider host, which proves each existing bridge present, and each
Machine attached to one claim the shared key `bridge-use:<name>`. The [`bridge-use` row](infrastructure-services.md#host-reservations) owns
the removal refusal, its re-proof and its durable `releasing` mark.
These keys travel in a shared reservation of their own, which holds at most 64
keys, so a provider's segments name at most 64 distinct bridges
(the refusal table's external-bridge row). A `bridge-use:` key an abandoned
context held is released with that context's deletion (D38), so it strands a
removal only while the using context exists.

**Evidence.** Completion requires the hypervisor present by package name, every
driver daemon active and enabled to start with the host, the `uri` answering,
the provider's owned readiness resources proved as above, every managed
network active with its ownership metadata, running and keeping
the frozen definition and set to autostart, every external bridge present,
the pool active, set to autostart and targeting the frozen directory, and the trunks and legs as
[their evidence](#connection-lifecycle-and-evidence) requires. Replay
reports `completed` with no change when live state matches. The differences it
converges, each reported as a change, are an owned network whose definition
differs, which is redefined under the identity it already holds and restarted
while it runs another definition and nothing runs on it, a missing network or
pool, which is defined again, and a network or the pool whose autostart was
switched off, which is set to autostart again, and missing owned readiness
resources, which are restored under their frozen identity.
The inverse refuses before its first effect when the `uri` does not answer,
or when the network driver did not answer for a managed network or the storage
driver for the pool, or when a same-named network, pool or readiness resource
is foreign or unknown, then
destroys and undefines the networks and pool this context owns, removes the
marked pool directory without removing its unmarked ancestors, and proves
each absent: the networks
and pool through a `uri` that answers and the driver that owns each, and the
directory by its path. It also removes the [owned units](#provider-host-footprint) by name and
proves their absence. It leaves packages, foreign networks and external
bridges untouched. Observation is read-only against the frozen request and
reports whether the `uri` answered, which a host without the libvirt client,
as a freshly installed one is until the apply installs its closure, reads as
not answering, and, for each managed network and the pool,
whether the driver that owns it answered for it: returned it, or completed a
listing that does not name it. The `uri` answering proves only that the
hypervisor driver did, and virsh reports a lookup a silent driver failed
exactly as one that found nothing. The pool, its directory
or an owned managed network or readiness resource present without the whole
is a positive partial realization the next attempt converges. A managed network the hypervisor
defines without this context's ownership is foreign and stays unknown. A
connection that does not answer reports no network and no pool either, so its
silence proves neither absent: it is never positive no effect or positive
absence. A network or pool whose driver did not answer for it is proved
neither present nor absent in the same way. Evidence without the directory
proves it neither present nor absent. Missing, unanswered or mismatched
readiness evidence similarly proves neither presence nor absence; an owned
orphan unit or link remains a partial effect to recover.
The hypervisor closure is shared host software this block never removes, so its
presence alone is not a partial realization. A removal's resolution reads the
same observation for what the removal takes back, not for what the apply
proves. None of the owned networks, the pool and its directory present, through
a `uri` and drivers that answered, is its completion. All of them present is
positive no effect: every managed network answered for, owned and active, the
pool answered for and active, and the directory present. The rest of what the
apply proves, the driver daemons, the hypervisor closure, whether a declared
bridge exists and whether a network carries its frozen definition, is nothing
the removal takes back, so it plays no part: a drifted network or a disabled
daemon still reads no effect. The removal stops each network and the pool
before undefining it, so one of them stopped may be its first effect: that,
like some of them present, is a positive partial realization. The adapter's
postcondition is the apply's, which leaves the directory out, so it plays no
part here either: a host holding everything the apply proves except the pool
directory is a positive partial realization.
The readiness unit's active state is no part of positive no effect: a unit that
failed at boot but is still owned and enabled is held, so the removal has taken
nothing back.

## Owned unit drop-ins

The readiness unit, the [VLAN refusal](#provider-host-realization) unit and the
[routing](#routing-table) unit share one drop-in rule. A unit-specific or
administrative override of any of them refuses before replacement or removal.
The qualified operating system's vendor-wide defaults are trusted only for
regular `.conf` files directly under `/usr/lib/systemd/system/service.d`, with
root ownership, no group/world write and no symbolic links in either file or
directory ancestry. These
[type-wide drop-ins](https://github.com/systemd/systemd/blob/main/man/systemd.unit.xml)
remain outside Bootwright ownership and are never changed or removed.

Code: `vendor_dropins` in the collection's `libvirt_firewall_ready` module
utility, which the three units call.
Held by: `test_malformed_specific_or_unproved_dropins_refuse`,
`test_vendor_provenance_rejects_unsafe_files_and_ancestors` and the `dropin`
collision cases of the VLAN refusal and routing unit tests.

## Provider host footprint

What a libvirt provider host leaves on a host it does not delete is a row of
the [shared host footprint](state-reconciliation.md#shared-host-footprint).

**Owned units.** The request always names the readiness, VLAN refusal and
routing units, wanted or not, so an apply that drops the last managed network
or VLAN leg removes the unit an earlier apply installed, by name, only when
its mark carries this ownership identity
(`TestEveryProviderNamesItsUnitsSoALaterApplyRemovesThem`). Each goes through
the collection's `owned_unit` helper. No systemd option writes a unit file,
so the helper publishes the file atomically; it enables and disables the unit
with `systemctl enable --no-reload` and `systemctl disable --no-reload`, then
proves with reads that follow no link that exactly the owned link exists or
is gone, and refuses a foreign unit or link. It reloads systemd only when the
unit or its link changed or systemd reports `NeedDaemonReload`, so an
unchanged apply reloads nothing and one cut off before its reload reloads on
the next.

**Packages.** On an SSH host the one dnf transaction, without weak
dependencies, runs under the host-wide `host-packages.lock` through the
collection's `host_packages` helper, so two contexts' package steps on one
host serialize; a holder past its wait refuses
[`libvirt.host-packages-busy`](cli/stops.md#libvirt-substrate-stops), naming
the other context when its label is one Bootwright wrote. Before the
transaction a pending record under `/var/lib/bootwright/host-packages`, one per
ownership identity and provider, carries the installed set; after it the
record holds exactly the packages the transaction added, so a package present
before is never recorded, and an attempt cut off after dnf is settled from that
pending record by the next apply (`test_host_packages.py`). dnf runs the
transaction; the record comes from the installed set read with `rpm` before
and after it, not from `dnf history`, because a history entry cannot separate
two contexts' transactions on one host or name what a transaction cut off
before its history entry added. A removal releases the record and leaves the
packages, which the plan reports as retained.

## Provider host trunks and routing

The [provider host block](#provider-host-realization) realizes its tagged
managed Networks on trunks it owns.

### Trunks and VLAN legs

Each
[tagged managed `Network`](api/networks.md#tagged-managed-networks) naming the
provider is a host VLAN leg on a trunk; both are NetworkManager connections
this block owns, frozen in the request's `trunks` and `legs`, and neither is a
libvirt network (`TestATaggedManagedNetworkFreezesALegAndItsTrunk`). The
provider has one trunk per distinct `bridge` of its tagged managed Networks, a
`trunks[]` entry `{bridge, mac, name, uuid}` in name order: the connection
`bootwright-<context>-<provider>-trunk-<bridge>` of type `bridge` with
`connection.interface-name` `<bridge>`, `bridge.stp no`,
`bridge.vlan-filtering no`, `bridge.mac-address` `<mac>`, `ipv4.method
disabled`, `ipv6.method disabled`, `connection.autoconnect yes` and
`connection.zone trusted`. Its `mac` is `52:54:00:` followed by the first three
bytes of the SHA-256 of `bootwright.substrate.libvirt.trunk-v1`, NUL, the
context, NUL, the provider, NUL, the bridge, in lowercase hexadecimal pairs, so
a tap that joins or leaves never changes the bridge's address. Each leg is a
`legs[]` entry `{cidr, device, forward, name, network, trunk, uuid, vlan}` with
an optional `address`, in
name order: the connection `bootwright-<context>-<network>` of type `vlan` with
`connection.interface-name` `<device>`, which is `<trunk>.<vlan>`, `vlan.parent`
`<trunk>`, `vlan.id` `<vlan>`, `ipv4.method manual`, `ipv4.addresses`
`<address>` (the host address with its CIDR's prefix), `ipv4.never-default
yes`, `ipv6.method disabled`, `connection.autoconnect yes` and `connection.zone
trusted`, with no gateway, DNS or DHCP, so a managed `DNSServer` may bind the
leg's address under the existing rules. An addressless leg instead has
`ipv4.method disabled` and `ipv6.method disabled`, no address, and no IP routes.
Observation checks live addresses and routes as well as the profile; an
unanswered read proves no postcondition. Its CIDR still owns the same prefix
reservation and participates in host collision and isolation checks.
NetworkManager binds both to
firewalld's trusted zone when it activates them, a runtime binding like the
one libvirt makes for its bridges; firewalld's configuration is never changed.
The trunk carries the guest VLAN tags of each of its legs and of each leg's
`taggedNetworkRefs`; a Machine NIC on a leg's segment is an `<interface
type='bridge'>` on the trunk with no libvirt network
(`TestAMachineNICOnALegSegmentAttachesToTheTrunkBridge`). The trunk filters
no VLAN (`bridge.vlan-filtering no`), so a guest on it can send and receive any
802.1Q tag, not only those its segment declares, and reach every other guest
on that trunk in that VLAN; isolation between the trunk's guests is the guests'
own configuration, and only the host side of each leg is judged by the
[routing table](#routing-table).

Not yet met: VLAN filtering per tap, which
would admit only the declared tags on each Machine NIC; tracked as
[B1303](milestones/backlog.md#b1303).

### Routing table

Addressless legs keep their CIDR for reservations and isolation, without host
IPs, NAT or routed pairs. The derived `addressless` set drops host input and
rejects forwarding before any allowance. Tagged L2 carriage is unchanged.

A provider with a leg owns one nftables table `inet <table>` that routes the
pairs its tagged managed Networks declare in
[`routedNetworkRefs`](api/networks.md#tagged-managed-networks), masquerades the
legs whose `forward` is `nat` to the uplink, and refuses every other pair; the
request freezes it in `routing` `{forwarding, keptPrefixes, managedDevices,
natPrefixes, routed[]{from, to}, unit}`, absent without a leg
(`TestTheRoutingRequestFreezesEveryDeclaredPairAndNoOther`). `unit` is
`bootwright-<context>-<provider>-routing.service` and `<table>` its name
without `.service`. `managedDevices` holds every trunk, leg device and managed
libvirt bridge of the provider; `routed` each pair of leg devices one of the two
Networks names, in both directions, ordered by `from` then `to`; `natPrefixes`
the masked prefix of each `nat` leg; `keptPrefixes` every IPv4 managed and
refused prefix of the provider, canonical and in order; `forwarding` whether a
`nat` leg or a routed pair exists. The uplink is every interface outside
`managedDevices`. Every value reaches the ruleset only once the collection
proves it against the frozen trunks, legs and networks: `managedDevices` must
be exactly the sorted trunk bridges, leg devices and managed network bridges of
the request, each an interface name of at most 15 bytes of `A-Za-z0-9_.-`, so
no element can carry a quote or a statement
(`test_a_managed_device_that_would_inject_a_statement_never_reaches_the_ruleset`).

The unit holds the table as the VLAN refusal unit holds its routes, with the
same ownership mark rule (mark `# Bootwright owned routing: <ownershipId> <unit>`),
enablement under `multi-user.target.wants`, the [drop-in rule](#owned-unit-drop-ins)
and removal. Its file is exactly:

```text
# Bootwright owned routing: <ownershipId> <unit>
[Unit]
Description=Bootwright routes and isolates the VLAN legs on owned trunks
Before=network-pre.target NetworkManager.service
Wants=network-pre.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f /etc/bootwright/routing/<table>.nft
ExecStartPost=/usr/sbin/nft list table inet <table>
ExecStartPost=/usr/sbin/sysctl -w net.ipv4.ip_forward=1
ExecReload=/usr/sbin/nft -f /etc/bootwright/routing/<table>.nft
ExecReload=/usr/sbin/nft list table inet <table>
ExecReload=/usr/sbin/sysctl -w net.ipv4.ip_forward=1
ExecStopPost=-/usr/sbin/nft delete table inet <table>

[Install]
WantedBy=multi-user.target
```

The `sysctl` lines are present only with `forwarding`. The start and every
reload load the same ruleset file, so a reload replaces the table in place,
and the listing after each load fails the start or reload when `nft` exited 0
having loaded no table. Forwarding is the
one host setting outside its NetworkManager connections and table that
Bootwright sets, and it is never reset: before the unit first sets it, the
apply records the value the host held under `/var/lib/bootwright/host-settings`,
refusing when it cannot read it, and keeps that first record across later
applies; the removal releases the record, leaves the setting and reports the
prior value as the removal evidence's `priorForwarding` (`0` or `1`, absent
when no record was held), which the plan shows as a retained
`set-only-setting`; a record this version cannot read refuses naming its
path (`test_prior_ip_forward_recorded_before_first_forwarding_load`,
`TestHostAbsenceReportsTheForwardingValueItsRecordHeld`).

#### Routing ruleset file

The ruleset is the file `/etc/bootwright/routing/<table>.nft`, never the
unit's standard input: SELinux runs `nft` in the `iptables_t` domain, which
may not read the memfd systemd passes as `StandardInputData`, so `nft -f -`
reads nothing and exits 0
([lesson](../.agents/knowledge/selinux-nft-standard-input.md)), whereas a file
under `/etc` takes `etc_t`, as Fedora's own `/etc/sysconfig/nftables.conf`
does, which that domain reads. The file is created through a hidden stage in
its own directory and renamed into place, so it takes the directory's default
type when created and Bootwright never relabels anything. It is a regular
root file of mode 0644 with one link whose first line is the mark; anything
else at the path is foreign, and apply and destroy refuse it before any effect
with [`runner.task-failed`](cli/stops.md#adapter-run-stops).
`/etc/bootwright` and `/etc/bootwright/routing` are root's directories of
mode 0755, created when absent, and must be real directories owned by root
and writable by no one else, or the observation refuses unread. The ruleset
file counts as part of the unit: the unit is present while either is, owned
while each present one is, and current only while both hold exactly the
frozen content. The file replaces the table atomically and is exactly:

```text
# Bootwright owned routing: <ownershipId> <unit>
table inet <table>
delete table inet <table>
table inet <table> {
comment "Bootwright owned routing: <ownershipId> <unit>"
set trunks { type ifname; elements = { <trunks> }; }
set legs { type ifname; elements = { <legs> }; }
set nat_legs { type ifname; elements = { <nat legs> }; }
set managed { type ifname; elements = { <managedDevices> }; }
set addressless { type ifname; elements = { <addressless> }; }
set routed { type ifname . ifname; elements = { <routed> }; }
set nat_prefixes { type ipv4_addr; flags interval; auto-merge; elements = { <natPrefixes> }; }
set kept_prefixes { type ipv4_addr; flags interval; auto-merge; elements = { <keptPrefixes> }; }
chain input {
type filter hook input priority filter - 10; policy accept;
iifname @trunks drop
iifname @addressless drop
}
chain forward {
type filter hook forward priority filter - 10; policy accept;
iifname @trunks drop
oifname @trunks drop
iifname @addressless reject
oifname @addressless reject
meta nfproto ipv6 iifname @legs reject
meta nfproto ipv6 oifname @legs reject
ct state established,related accept
iifname . oifname @routed accept
oifname @legs reject
iifname @nat_legs oifname != @managed ip daddr != @kept_prefixes accept
iifname @legs reject
}
chain postrouting {
type nat hook postrouting priority srcnat - 10; policy accept;
ip saddr @nat_prefixes ip daddr != @kept_prefixes oifname != @managed masquerade
}
}
```

Elements are written `, `-separated in request order: `<trunks>` each
`trunks[].bridge` and `<legs>` each `legs[].device`, quoted, `<nat legs>` the
quoted devices of the `nat` legs, `<managedDevices>` quoted, `<routed>` each
pair as `"<from>" . "<to>"`, and the prefixes unquoted; a set with none omits
its `elements = { ... };` clause. The chains run before libvirt's (priority 0
and `srcnat`) and firewalld's (`filter + 10`), and a drop or reject in any base
chain is final, so traffic into a leg is refused before libvirt's own rules
would accept it. Traffic into a libvirt NAT or isolated network stays refused
by libvirt.

The chains judge routed traffic. Before any effect, an apply with trunks
refuses if the provider's `bridge-nf-call-iptables` or
`bridge-nf-call-ip6tables` setting is enabled, or an existing trunk's
`nf_call_iptables` or `nf_call_ip6tables` flag is enabled. An unreadable
setting refuses too. An absent bridge sysctl directory is accepted.
Bootwright leaves these settings to the administrator. Removal skips this
check. The routing evidence omits these flags, so an observed diff cannot
report drift in them.

#### Routing apply, removal and observation

Before any effect, on apply and on destroy, a table of the name while its unit
is not both owned and active, and an `nft` read that does not answer, refuse
`runner.task-failed`; `/usr/sbin/nft` must be present. The refusal for a table
left without its unit names the table, says nothing proves it this provider's,
and tells the operator to delete it with `nft delete table inet <table>`. Bootwright never
deletes a table because its comment matches, since a table belongs to its unit and only the unit's stop deletes it
(`test_a_foreign_table_of_the_units_name_refuses_before_any_effect`). An apply writes the
ruleset file when its content differs, then rewrites the unit when its content
differs and reloads systemd, as it also does while systemd reports the unit
needs a daemon reload, starts the unit while it does not run, and
otherwise reloads it while either file differed, its loaded table differs or,
with `forwarding`, `net.ipv4.ip_forward` is not 1; it never restarts or stops
it, because only a stop deletes the table. An owned unit that is active with no loaded table converges by a reload
(`test_an_owned_unit_with_an_outdated_definition_and_no_table_converges_by_reloading`).
`nft -f` applies the ruleset in one transaction, so a ruleset it refuses on a
reload leaves the table it would replace loaded and the unit active, and the
apply refuses; one it refuses on a start leaves no table and the unit failed
(`test_a_failed_reload_keeps_the_table_it_would_replace_and_a_replay_converges`).
A removal stops, disables and removes the unit, whose stop deletes the table,
then removes the ruleset file and `/etc/bootwright/routing` while it is empty;
it never removes `/etc/bootwright`, which a managed operating system's records
share and whose creator nothing proves.

Not yet met: a unit that fails at boot leaves no table while NetworkManager
still brings the legs up, which then reach whatever firewalld's trusted zone
and libvirt's rules admit; tracked as
[B1304](milestones/backlog.md#b1304).

The observation reports `routing` `{name, table,
answered, present, owned, enabled, state, loaded, forwarding}`: the unit, the
table's name when `nft` lists one of it, whether systemd and `nft` answered,
the presence and ownership of the unit with its ruleset file, the unit's
enablement and state, whether the live table matches the full table nft
renders from the frozen ruleset in a private network namespace, and whether
`net.ipv4.ip_forward` is 1. The comparison ignores handles and the order of set
elements. Rules in each chain must keep their order. An unanswered reference
leaves `loaded` false and refuses apply. Destroy does not render a reference.

Presence
requires the unit owned, enabled and active, the table loaded and, with
`forwarding`, forwarding on, in the collection's postcondition as in Go's
judgment, or nothing reported without `routing`; removal
requires an answered observation with unit, ruleset file, enablement and table
gone; a
removal took nothing back while the unit is owned and enabled; and a table or
unit of the name without this provider's ownership is foreign
(`TestTheRoutingTableIsProvedOwnedLoadedAndForwarding`).

## Provider host connections

The [trunks and VLAN legs](#trunks-and-vlan-legs) are NetworkManager
connections whose ownership and lifecycle follow.

### Connection keyfiles and ownership

Each connection's `connection.uuid` is
`uuid`: the version-8 UUID of the SHA-256 of
`bootwright.substrate.libvirt.connection-v1`, NUL, the context, NUL, the
context's ownership ID, NUL, the connection name. `nmcli` can neither set nor show a profile's user data:
`nm-settings-nmcli(5)` lists no `user` setting, which only `nm-settings-dbus(5)`
defines, so a native write would need a D-Bus client in the host's Python. So
each connection is the keyfile
`/etc/NetworkManager/system-connections/<name>.nmconnection`, a regular root
file of mode `0600` written atomically (a hidden `.bootwright-` staging name in
that directory, synced, then renamed) and loaded with `nmcli connection load
<path>`. It holds, in order, the groups and keys `[connection]` `id=<name>`,
`uuid=<uuid>`, `type=bridge` or `type=vlan`, `interface-name=<bridge>` or
`<device>`, `autoconnect=true`, `zone=trusted`; for a trunk `[bridge]`
`mac-address=<mac in uppercase>`, `stp=false`, `vlan-filtering=false` and
`[ipv4]` `method=disabled`; for a leg `[vlan]` `id=<vlan>`, `parent=<trunk>`
and `[ipv4]` `address1=<address>`, `method=manual`, `never-default=true`, or,
for an addressless leg, `[ipv4]` `method=disabled`; then
`[ipv6]` `method=disabled`; and `[user]` with exactly the five keys, sorted,
`bootwright.io.context` (the context), `bootwright.io.network` (a leg's Network,
a trunk's bridge), `bootwright.io.ownership-id` (the context's ownership ID),
`bootwright.io.provider` (the provider) and `bootwright.io.role` (`trunk` or
`leg`); each line is `key=value`, each group ends with an empty line. A
connection is this context's only when the profile holding its UUID has its
name and type, `nmcli` reports its keyfile as the profile's `FILENAME`, and
that keyfile, read without following links, is a regular root file of mode
`0600` with one link whose `[connection]` `id`, `uuid` and `type` are the
frozen ones and whose `[user]` group is exactly the five keys with their frozen
values; any other profile of its name or UUID is foreign. Device, VLAN and
parent are shape: a proved connection whose device, `vlan.id` or `vlan.parent`
differs from the frozen one is owned and drifted, its evidence naming each
(`drift`) beside `observedDevice`, `observedVlan` and `observedParent`; a
shape NetworkManager could not hold proves nothing. The apply
redefines it in place after the guest check on the observed device and proves
the old device gone
(`test_a_changed_vlan_redefines_its_own_leg_after_the_guest_check`). Before
redefining, it publishes the old device's name to the hidden file
`.bootwright-pending-<uuid>` in that directory, and every later apply proves
that device gone again and removes the file only once one does; a destroy
removes it with the keyfile
(`test_a_redefined_leg_whose_old_device_remains_refuses`). Removing the old
device drops any address held on it, so the apply plan of a provider with a
leg names that, not only `diff --observe`
(`TestTheApplyPlanNamesTheAddressARedefinedLegDrops`).

An empty trunk has no carrier before any guest attaches. Static VLAN legs must
still activate autonomously after host boot, including their IPv4 addresses
and trusted-zone bindings. For providers with legs the block owns
`/etc/NetworkManager/conf.d/90-bootwright-<context>-<provider>-vlan-carrier.conf`,
a single-link regular root file of mode `0644`, under root-owned directories
not writable by group or others, read without following links. Its first line
is `# Bootwright owned VLAN carrier policy: context=<context> provider=<provider>`.
For each frozen leg, in device-name order, an empty line precedes
`[device-bootwright-<uuid>]`, `match-device=interface-name:=<device>` and
`ignore-carrier=yes`, each newline terminated. It contains no trunk or wildcard
match and changes no operator-owned file. Ownership requires this exact
canonical grammar and owner; a foreign or unread path refuses before any
provider mutation, including pruning when no legs remain.

After the routing table is loaded and before connection activation, the block
atomically publishes this file with the second-line comment
`# Bootwright carrier reload: apply`, syncs it, and runs
`nmcli general reload conf` against an active NetworkManager. This is a
daemon-wide configuration reload: it can also accept pending trusted operator
configuration, including device settings for other interfaces. It neither
reloads connection profiles nor deliberately reapplies an unrelated connection.
The operator owns that ambient configuration. A successful reload removes the
pending comment by atomic publication; a failure leaves it owned and pending,
so replay repeats the reload even if the desired device settings already match.
When NetworkManager is positively stopped, its next start reads the file.

Pruning removes stale profiles and devices before the carrier policy loses their
matches. Removing the last leg or destroying the provider first proves the
owned links and profiles gone, then atomically writes an owner-marked empty
policy with `# Bootwright carrier reload: remove`, reloads configuration, and
unlinks and syncs the file. Failure preserves the tombstone for replay. No
policy and no legs is an unchanged no-op, including without NetworkManager.
An observation reports `carrierPolicy` with exactly `answered`, `definition`,
`name`, `owned` and `present`; the name is the derived filename above. Presence
needs its canonical final definition and the live connection/address/zone
proofs. A pending comment never satisfies the completed definition. Absence
needs an answered read with no file or ownership; an owned file alone is a
partial realization. Native acceptance includes boot with an empty trunk and
positive absence after final removal.

### Connection lifecycle and evidence

The [trunks and VLAN legs](#trunks-and-vlan-legs) are held, pruned, removed
and proved as follows.

A connection the request does not freeze is still this context's when its
keyfile `/etc/NetworkManager/system-connections/<name>.nmconnection`, read as
above, has a `[user]` group of exactly the five keys naming this context,
ownership ID and provider, and its `[connection]` `id`, `uuid` and `type` are
the ones the same derivation gives that name and role: a trunk named
`bootwright-<context>-<provider>-trunk-<network>` of type `bridge`, or a leg
named `bootwright-<context>-<network>` of type `vlan`, whatever device, VLAN or
parent it names; the profile holding its UUID, if any, must have its name,
type and keyfile, and report the keyfile's `interface-name`. Such a connection,
the leg of a Network the provider no longer declares or the trunk of its last
one, even with a hand-changed device, is deleted as below by the apply and by
the removal after the guest check on its observed device, so
it never stays up outside the table the apply rewrites
(`test_a_dropped_network_leaves_no_leg_up_once_the_apply_prunes_it`,
`test_a_dropped_leg_whose_device_changed_by_hand_is_pruned_after_the_guest_check_on_it`).

A provider with a leg requires `NetworkManager.service` active and
`/usr/bin/nmcli` present; the host block proves both and never installs,
enables or starts them, and their absence refuses before any effect, as
firewall readiness does. Before any effect on apply each of these refuses
`runner.task-failed`, naming it: a profile of a frozen connection's
name with another UUID; a profile of its UUID this context does not own; any
other profile whose `connection.interface-name` is the trunk or a leg device; a
link of the trunk's or a leg device's name that no owned active connection
holds; a route that the [managed-network route rules](#provider-host-realization) refuse for a leg's
prefix, read with the leg device as its bridge; a file at a frozen keyfile path
that is not this connection's keyfile; a profile holding the UUID of an owned
connection the request no longer freezes that does not have its name, type,
keyfile and interface name; and an `nmcli` read that does not answer. Before
any effect on destroy, only an `nmcli` read that does not answer, a profile
holding a frozen or owned UUID that is not this context's, and a file at a
frozen keyfile path that is not this connection's keyfile, whose absence the
removal could never prove, refuse
(`test_a_removal_refuses_a_foreign_keyfile_at_a_frozen_path_before_any_effect`);
the removal deletes only what this context owns, so another profile of a frozen
name or device leaves it unaffected. The apply first deletes each owned
connection the request no longer freezes, legs before trunks, refusing while a
domain is plugged into such a trunk or into the device such a leg holds, and
proves each profile, keyfile and device gone; it reads NetworkManager for that only while such a keyfile exists,
so a provider without a leg on a host without one reads nothing. The apply writes the keyfile of an absent connection or of an owned one
whose definition differs and loads it, then activates it with `nmcli -w 60
connection up uuid <uuid>`, and activates one that is down the same way; a
trunk whose definition differs while a domain is plugged into it refuses as a
network restart does. `nmcli` only reads, loads, activates and deletes. The
apply runs, in order, the removal of each owned connection the request no
longer freezes, the VLAN refusal unit, the routing unit, each trunk, its legs
(read again once the trunks are up), the libvirt networks and the pool.
The removal refuses as above or while a domain is plugged into a trunk or a
leg's observed device, then
removes the legs, the trunks, frozen or no longer frozen (each with `nmcli
-w 60 connection delete uuid <uuid>` and its keyfile, proving every profile,
keyfile and device gone), the libvirt networks, the pool, the firewall
barrier, the routing unit and the VLAN refusal unit, so in apply and removal
order isolation is never absent while a leg exists; boot is the exception
([B1304](milestones/backlog.md#b1304)).

Presence evidence requires `connectionsAnswered` true and
`unfrozenConnections` empty and, with a leg, `networkManager` true and
`connections[]` covering exactly the frozen
trunks and legs, each answered, present, owned, without drift, carrying its
frozen definition, active and in zone `trusted`
(`TestHostPresenceRequiresEveryOwnedConnection`). `connectionsAnswered` is
whether every NetworkManager read of the observation answered, and
`unfrozenConnections` names each owned connection the request no longer
freezes; an observation that fails reports each frozen connection unanswered
and `connectionsAnswered` false, never an empty `connections[]` that reads as
absent (`test_a_failed_observation_reports_every_frozen_connection_unanswered`). `networkManager` is whether
`NetworkManager.service` is active and `/usr/bin/nmcli` present. Each
`connections[]` entry is `{name, role, device, answered, present, owned,
active, definition, zone}`, one per frozen trunk and leg: whether `nmcli`
answered for its profile, whether a profile holding its UUID exists, whether
it is owned as above, whether it is active on its device, whether its keyfile
carries every value above and `nmcli` reports each of its properties as above
(no gateway on a leg), and the zone NetworkManager reports for it. A host with
neither the `NetworkManager.service` unit nor `/usr/bin/nmcli` holds no
profile, which answers each as absent. Removal evidence requires
`connectionsAnswered` true, `unfrozenConnections` empty and each entry answered
and neither present, owned nor active; positive no effect of a removal requires
`connectionsAnswered` and each entry present, owned and active; an owned
connection present without the whole, or one the request no longer freezes,
is a positive partial realization, and one present without this context's
ownership is foreign and stays unknown
(`TestAnOwnedConnectionAloneIsAPartialRealization`,
`TestAnOwnedConnectionNoLongerFrozenRefusesPresenceAndAbsence`).

## Refusing routes left behind

The removal of a [VLAN refusal unit](#provider-host-realization) deletes by its
full key (type, subnet, protocol, metric and table) every refusing route still
held under the unit's own metric inside the frozen subnets, even when the unit
was already gone, such as one removed by hand or whose stop step was skipped:
the metric derives from the unit name and protocol 251 is reserved, so such a
route is this provider's own effect. The IPv6 delete matches table, destination,
metric and protocol, as exact as the kernel's IPv6 route key. The observation
after the delete settles a route that went meanwhile and refuses while one
remains. When another refusal unit file's name derives the same metric and a
refusing route is held, nothing proves whose it is: the observation reports this
unit present and not owned. The apply refuses before it changes the refusal unit
or any route, naming the other unit; a removal refuses the same way with the
collision stated but not the other unit's name, because the destroy assert reads
fixed-key evidence. Held routes alone read as this provider's remains, so a
removal over them is unfinished, not unknown.

## Machine arm lifecycle contract

Each Machine arm proves its own target from the frozen apply request and
its recorded evidence. The [capability contract](state-reconciliation.md#capability-contract)
defines the realizing role, and [quiescence before removal](state-reconciliation.md#quiescence-before-removal)
defines how the engine reacts when a probe cannot prove the target's state.
Silence leaves the state unknown.

| Implementation | Role | Registered power | Quiescence | Removal | Data loss | Root reset | Claim keys | Containment | Capacity admission | Abandon loci |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `machine-libvirt-v1` | realizes-machine | emulated management controller | native observation | delete | data-loss | machine-libvirt-root-reset-v1 | bmc, libvirt-domain, path, socket, unit | none | libvirt capacity | remote provider host only |
| `machine-kubevirt-v1` | realizes-machine | VirtualMachine on its host cluster | native observation | delete | data-loss | machine-kubevirt-root-reset-v1 | kubevirt-vm | hostClusterRef only | none | present |
| `machine-vsphere-v1` | realizes-machine | VM on its vCenter | native observation | delete | data-loss | machine-vsphere-root-reset-v1 | none | none | none | present |
| `machine-baremetal-v1` | realizes-machine | BMC | start power | release | none | none | bmc, bmc-mac, bmc-system | none | none | none |

`TestMachineArmTableMatchesPorts` checks this table against the bound
implementations and their recorded-request fixtures. KubeVirt's reset
requires an external kubeconfig and an ordinary root volume. Hosted and
template-backed Machines have no reset through that arm. A libvirt, KubeVirt or
vSphere realizing step offers the [abandonment](state-reconciliation.md#abandoned-removal)
of its own Machine, a libvirt guest's only on a remote provider host and
beside it, so the controller-hosted example offers none; a bare
metal step offers none, and other abandon loci belong to eligible steps on the
Machine's host. A new arm follows the [implementation touch set](architecture.md#adding-an-implementation-of-an-existing-capability).

## Machine realization

Planning checks the context's Machine NICs and tagged libvirt trunks for a
shared MAC address whenever either address is derived. It names both holders
with `substrate.nic-mac-shared`. Admission compares authored MAC addresses
when it validates Machine declarations.

For lifecycle power admission, libvirt queries the active system driver's domain
inventory and never wakes an inactive one, whose start could autostart a guest.
An inactive driver reads the target stopped only when the host's own process
namespace runs no QEMU, KVM or libvirt daemon process. On first apply it proves
a bare provider when its QEMU packages and native domain directories are
absent as well. Missing command output alone leaves the target unproved.

The block `machine-<machine>` realizes one Machine's virtual hardware together
with its own management controller, and requires its provider host block. It
also requires the host block of each other provider on the same host whose
managed Network's host address is the emulated BMC's `bindAddress`, because
that listener cannot open before the bridge exists, so its removal also runs
before that bridge's.

**Domain.** One libvirt domain named `bootwright-<context>-<machine>` with a
deterministic UUID derived from the context and Machine names, `q35` machine
type with KVM and BIOS firmware, the selected profile's vCPU count and memory,
a root disk of `diskGiB` and one disk per `dataDisks[]` entry, at most seven,
as `qcow2` images beneath
`/var/lib/libvirt/images/bootwright/<context>/machines/<machine>/`, one interface per
`hardware.nics` entry, in order, on that NIC's segment, with a locally
administered MAC derived from the context, Machine and NIC names, an
emulated TPM 2.0 when the profile declares `tpm`, a serial console, a
standard VGA adapter behind a VNC display on a UNIX socket with no TCP
listener ([guest display](security.md#listener-exposure)), and
ownership metadata naming the context and Machine. A running guest keeps a
display listener it started with until its QEMU process restarts, by a stop and
start or a power cycle through its BMC; nothing refuses it. Every device is one the
QEMU core builds in, so the host's emulator is `qemu-kvm-core` with no display,
audio or block module package ([D247](milestones/backlog.md#d247)). Provider media and machine
disks occupy separate `providers` and `machines` subtrees, including when a
provider and Machine share a name
(`TestHostRequestFreezesTheNetworksAndPoolItOwns` and
`TestMachineRequestDerivesTheDomainDisksAndController` hold the two paths).
Host and Machine
requests each carry a contract version, which `hostRequestVersion` and
`machineRequestVersion` in `internal/substrate/libvirt/catalog.go` own.
The root disk remains virtio-blk `vda`; unmarked data disks preserve successive
virtio-blk targets `vdb` through `vdh`. Explicit `media: ssd` or `media: hdd`
data disks instead use a virtio-SCSI controller, successive `sda` through `sdg`
targets, target `rotation_rate="1"` for SSD or `rotation_rate="7200"` for HDD,
and distinct controller-0 drive units in the same order.
Each sequence is independent in a mixed profile. The domain inspection proves
the frozen volume, target, bus, rotation rate, drive address and derived data
disk serial separately from the domain's ownership. Positive explicit-media
disk evidence carries the actual bus, target and rotation rate. A domain with
an extra attachment or a changed frozen binding still reports its owner and
refuses removal or redefinition until the operator reconciles its bindings. The pinned sushy emulator places
optical media on `sdx` and a free SCSI unit, avoiding the data units.
Virtual media type proves guest presentation rather than physical storage
performance. The root carries no WWN or serial
for a [root-disk hint](api/machines.md#root-disk) to match; the installer
uses `/dev/vda`, derived.
Each interface carries the
same derived address the realized target reports, so a consumer that must
declare this Machine's hardware to an installer names exactly what the domain
presents. An interface attaches to the
libvirt network a managed Network defines, and to the bridge alone for a
provider segment, which the definition writes as an XML-escaped attribute value,
so the hypervisor holds the dependency on a network this context owns and
refuses to start a Machine whose network is down rather than starting
it unreachable. Admission refuses a non-provided Machine that declares no NIC,
which would leave its domain without an interface
([network configuration](api/machines.md#network-configuration)).
The domain is defined without autostart and left powered off;
booting it is the work of whichever consumer installs it. Its boot order is the
root disk first and optical media second: an empty disk falls through to
inserted installer media, and once an installer has written that disk the
machine boots it again without anything having to change the domain between the
two boots. An eject leaves the disk the only bootable device, so the
[boot entry point](#identity-and-power-operations) writes it again. The UUID,
generated interface MACs and data-disk serials include the context ownership
ID. The same name with a different UUID, ownership ID or original apply is
foreign. The disk directory and each image carry marks tied to their inodes.
Apply and destroy refuse unproved ownership or unexpected entries before
touching an image. A disk whose size differs from its frozen profile refuses
with its size unchanged.

**Emulated BMC.** Each realized Machine has its own management controller: one
sushy-tools container, digest-pinned in the substrate catalog and qualified as
recorded in [development](../docs/development.md), running under the host
service manager with host networking as unit
`bootwright-<context>-bmc-<machine>`. It exposes exactly this Machine's domain
as its one ComputerSystem, so a guest is managed through the same Redfish
system, virtual-media and power resources a physical server presents. It
listens on the provider's `bindAddress` at the port the
[allocation rule](api/machines.md#libvirt-arm) assigns this Machine, serves
HTTPS with the bound `certificateRef` serving certificate, requires the bound
`auth.credentialsRef` credential through basic
authentication with a bcrypt password file published `0600`, and starts with
media-fetch verification enabled.
Each consumer imports the artifact server's certificate through the common
Redfish media adapter before insertion, without changing that default. It stores
that media as a volume in the provider's pool through its libvirt connection,
so its unit mounts no pool directory: it mounts its configuration and password
file and TLS certificate/key read-only and the host's libvirt socket directory.
The BMC
endpoint is `https://<bindAddress>:<port>/redfish/v1/Systems/<uuid>`, with an
IPv6 `bindAddress` bracketed (`https://[fd00::1]:8000/redfish/v1/Systems/<uuid>`),
so it meets the BMC address grammar of
[machines](api/machines.md#bmc-endpoint-identity). The original apply claims
the unit, private directory and listener in the host's ownership ledger before
publishing the controller. It proves the matching Quadlet, running container
and directory before taking them back. The plan's listener impact
prints the socket in the same form. The password file keeps the hash it
holds while bcrypt's `checkpw` still verifies the bound password with it,
because bcrypt salts every hash afresh: hashing the password again would
rewrite the file and restart the BMC on every replay.

The pinned image is pulled only when the host does not already hold it, through
the provider host Machine's normalized [proxy choice](api/machines.md#machine-proxy)
with every spelling of the proxy variables set to that route and no ambient
one, under the rule a managed service's image acquisition follows: a managed or
authenticated proxy refuses. The unit stops the emulator with `SIGINT`, the
signal its Python runtime handles as PID 1, so the unit stops cleanly instead
of waiting for the kill and failing. Its configuration renders every request
value as a quoted literal, so no value is ever read as code.

**Reservations.** `libvirt-domain:<name>`, `unit:` for the BMC unit,
`socket:<bindAddress>:<port>` for its listener, and `path:` for the Machine's
disk directory. The socket key never brackets the address: it is the form a
managed service's listener claims, so another context's managed service on the
same address and port conflicts with the emulated BMC. The block also claims,
shared, the `bmc:` key of its BMC endpoint, the key a physical Machine that
addresses that endpoint claims exclusively. Its removal refuses
`controller.conflict` while another context holds that key exclusively, naming
that context and `bootwright destroy --context <holder>`, and the registration
that carries this Machine's installation refuses while another context holds
it, as a physical Machine's registration refuses while this one holds it
shared.

**Evidence.** Completion proves the domain name, ownership, UUID, frozen disk
sizes, the active BMC unit on its pinned image, the ComputerSystem answering
with the bound credential and power state, and the persistent domain
definition. Go compares the reported maximum and startup vCPU count and memory in bytes,
each interface's MAC and network or bridge in device order, the TPM model and both forms of boot
order with the frozen request. An unreadable definition cannot establish
completion. Redefining an existing domain requires proving the owner in its
persistent XML before writing it. Each apply rewrites the persistent
definition, which a running domain takes at its next power cycle. It reports
`changed` when inactive reads differ in vCPU, memory, interface MAC or network
source, TPM model, or boot order, or either read cannot answer. Replay restores
a missing disk, domain or BMC unit. A bound
password the published hash no longer verifies is hashed again. A running BMC
whose container label cannot be read or does not name the content of its unit,
configuration, password and TLS files on the host is restarted ([rule](infrastructure-services.md#managed-artifact-serving)),
because the BMC reads only what it started with. An apply stopped between
publishing a file and restarting the BMC is therefore completed by the
next one. An owned domain with an owned disk, root or data, whose size differs
refuses rather than resizing.
A live diff observes the provider placement, the root and data disk sizes, each
data disk's media, the domain state and the BMC's power; vCPU, memory,
interfaces and TPM are not observed. Disk sizes and media are rendered when the
machine reads partial, such as a stopped BMC or a missing disk; a running
machine whose disk differs from its frozen size reads unknown, with the size
refusal as its reason. The [observable
fields](state-reconciliation.md#observable-fields-by-implementation) table owns
the paths.
The inverse refuses a domain not shut off, as Quiescence states, or another
name holding the frozen UUID. It stops the BMC unit and reads by UUID again,
restarting the BMC on a refusal. `libvirt.machine-not-shut-off` names the
context-bound stop command when the domain's power was read.
`libvirt.machine-shutdown-unproved` asks the operator to restore the read
or verify ownership when the shutdown could not be proved. Once the checks
pass, the inverse removes the BMC, undefines the domain,
reads again, deletes the disks this context owns and proves each absent.
The removal proves no other domain names a final or prepared image, by path
or inode. An opaque disk source or a foreign layered image with dependencies
the hypervisor cannot prove is left untouched and the removal refuses. The
BMC state is
`/var/lib/bootwright-hosted/<context>/machines/<machine>/bmc/` in the
context's [hosted directory](contexts.md#hosted-root). The inverse removes
only the marked disk and controller state directories, leaving their unmarked
ancestors. It proves
nothing listens on the BMC's socket before that reservation is released.
A disk is present while anything exists at its path, whatever its image
reports. Because the deleted disks may hold an installed operating system, the
block consumes `data-loss` on destroy, so the operator acknowledges the loss
before the plan registers.

**Root reset.** For a [staged destroy](state-reconciliation.md#staged-destroy)
that keeps the Machine, the block offers `lifecycle.RootDiskReset` (operation
`root_reset`) under its own contract `machine-libvirt-root-reset-v1`, its
evidence never the Machine's; the removal records it and proves it, and the
Machine block's contract, before each attempt, resolution and continuation.
The reset first proves its target as the apply derives it: the directory
`/var/lib/libvirt/images/bootwright/<context>/machines/<object>`, resolving to
itself, its `root.qcow2` a regular file or absent, and the domain's `vda`
reading it. On this context's own domain, shut off, it stages an empty image at the frozen size with `qemu-img create -f qcow2`
while the replacement inode is still unnamed and attaches the reset witness `<operation>/<step>` to the new inode.
It holds QEMU's exclusive file locks on the old and replacement images
through the rename, so a guest cannot open either for writing during the
replacement. It proves
the domain still owned and shut off before atomically replacing the root image.
The rename commits the new disk and its witness together, so a retry can
recognize an image already blanked by this removal. The
domain, its UUID, MACs, data disks, TPM state, BMC unit and claims stay. Its
reading, in check mode too, is completed only under that mark at the frozen
size with the domain shut off, so a reset cut short is redone. The mark stays
after the restore; the disk directory's removal takes it
(`TestARootDiskResetIsCompletedOnlyUnderItsMarkAtTheFrozenSize`,
`test_libvirt_root_reset.py`).

Observation is read-only, and a removal's resolution reads the same
observation for what the removal takes back, not for what the apply proves:

| Verb | State observed | Resolution |
| --- | --- | --- |
| apply | Nothing present, with no recorded before-state | positive no effect |
| apply | The domain, its BMC unit or a disk present without the whole | positive partial, which the next attempt converges |
| apply | A listener on the BMC socket with none of those present | unknown: not proved to be this Machine's |
| apply | A same-name domain without this context's ownership | unknown: foreign |
| removal | None of the domain, its BMC unit, its disks and a listener on its socket present | completion |
| removal | Through a hypervisor that answered ([Hypervisor answer](#machine-realization)), the domain with this context's ownership, its BMC unit active with its container, and every frozen disk | positive no effect |
| removal | Any of the domain, unit, container or disks present without the whole, a unit that is not active included | positive partial |
| removal | A listener on the BMC socket with none of those present, or a same-name domain without this context's ownership | unknown |

The rest of what the apply proves is nothing the removal takes back: the image
the BMC runs, a power state its ComputerSystem reports, the domain's UUID and
each disk's size play no part, so a BMC on another image, a silent emulated
BMC or a resized disk still reads no effect, and so does a socket nothing
listens on. The removal stops the BMC unit first, so a unit that is not active
may be its first effect. The adapter's postcondition is the apply's, so it
plays no part in a removal.

An owned domain with a readable definition that differs from the frozen
request reads partial. An unreadable definition leaves an otherwise complete
apply observation unknown. Disk sizes are proved independently. The native
virtual size must be a positive whole number of GiB to prove the requested
size. A fractional size or other mismatch leaves apply observation unknown
and the next apply refuses it.

**Unresolved.** An observation that proves nothing
[names why](state-reconciliation.md#attempts-and-unknown-outcomes), first
match first. One that returned no evidence names the Machine the adapter runs
on, with the address it is reached at, and its remedy is to read why in the
resolution log and restore that host. A same-name domain without this
context's ownership is named with that host, and its remedy is to remove or
rename it. A hypervisor that did not answer is named by the frozen libvirt URI
on that host, and its remedy is to restore that connection. A listener on the
BMC socket with none of the domain, its BMC unit and its disks
present is named by that socket, and its remedy is to stop what listens there.
A domain this context owns, through a hypervisor that answered, whose
observation proves the adapter's postcondition but not the frozen request is
named by the first difference: the BMC image, the system the BMC
exposes, a power state or a disk's size. Its remedy is to restore the machine
to what its frozen request names. A removal's own resolution reads such a
machine as no effect, and a removal that supersedes the apply, whose apply
observation proves no completion, reads it by that check and takes it back
([resolution outcomes](state-reconciliation.md#resolution-outcomes)). Evidence that names another request or does not decode is left to the
general reason.

**Hypervisor answer.** The observation and its evidence report whether the
hypervisor answered for the domain, because a hypervisor that does not answer
reports no domain either. It answered when virsh returned the domain's
definition, or when it said no such domain exists: the lookup exits non-zero
with virsh's `failed to get domain` refusal and a complete
`virsh list --all --name` does not name the domain. The listing is needed
because virsh discards libvirt's reason for a failed lookup, so the refusal
alone proves only that the connection opened
([virsh-util.c](https://gitlab.com/libvirt/libvirt/-/blob/master/tools/virsh-util.c)).
Any other failure is no answer, and then an empty domain proves nothing: it is
never positive no effect or positive absence, removal evidence requires the
answer, and the inverse refuses before it stops the BMC unit. Evidence without
the field reads as no answer. Evidence without the listener proves the
BMC's socket neither held nor free.

**Quiescence.** A Machine is quiescent only when the hypervisor reports its
domain `shut off`, or answers that no domain is defined at all. Every other
state, including paused and suspended, still holds the memory and disks a
removal would delete. A hypervisor that will not answer is never read as a
domain that is not defined: the management controller's power state is then
the second opinion, `Off` quiescent, `On` in use and anything else unproved,
and a Machine neither can account for is treated as in use. The second opinion
decides only the stop proof before registration; the inverse still requires a
hypervisor answer ([Hypervisor answer](#machine-realization)) and refuses without one. The refusal names
`bootwright machine stop --context <context> --name <machine>`, and the inverse refuses a domain
that is not shut off rather than forcing it, under the
[removal gate](state-reconciliation.md#quiescence-before-removal).

## Capacity admission

Before every apply invocation, fresh or continuing, claims an operation or binds secrets, when
the blocks it may start hold any step of a libvirt-placed Machine (its libvirt
Machine block or a later step of that Machine, such as its installation), the
`capacity` row of the
[checks before the first effect](state-reconciliation.md#checks-before-the-first-effect)
observes each
provider host's aggregate libvirt CPU, memory and backing-filesystem disk
capacity against every declared libvirt guest placed there, including guests
outside the selection, and the reserve the provider authors in
`libvirt.capacityReserve`. It refuses before registration when the guests and
the reserve do not fit or a fact is unknown; an unknown fact never authorizes
an effect. The apply re-proves the gate under its exclusive transaction before
registration or native effects. The provider authors its reserve explicitly
through `libvirt.capacityReserve`; no vendor sizing profile or default reserve
is inferred. An owned allocation receives credit only after exact protected
domain, process and backing-file proofs. A foreign configured domain,
including an inactive one, reserves its vCPUs. Memory uses the observed
available memory plus the proved owned resident memory, bounded by total
physical memory after charging the full configured memory of other
Bootwright-marked domains. Each domain is counted once even when it has both
persistent and active records. The larger configured value is charged when
those records differ. The remote inventory proves its roots are directories
or absent before using their contents. Disk uses backing-filesystem availability plus unique
proved allocations, and the provider can thin-provision each virtual disk.
Two applies that both reach admission before either domain exists can read
the same available capacity. Pure
planning probes nothing; `apply --dry-run` runs the row when every declared
libvirt guest sits on the controller's own host, and shows it `deferred` while
any sits on a remote provider host, started or not, since the observation
reads every guest's host under its managed login with `sudo`, which a dry run
never binds or uses. With local guests and a remote publication, a dry run
checks the local demand and defers the remote filesystem reading. A
continuation whose Machine blocks are all done is not gated.

| Arm | Capacity policy |
| --- | --- |
| `libvirt` | Gated as above, before registration. |
| `kubevirt` | Not gated; a start the host cluster cannot place is refused at start, naming the instance's scheduling condition ([KubeVirt power](#kubevirt-machine-realization)). |
| `vsphere`, `baremetal` | Not gated; Bootwright reads no capacity of the host. |

Each backing filesystem's disk check also counts what the apply itself writes
there beside the guests' disks ([D242](milestones/backlog.md#d242)): each hosted package tree publication path, once, while its
tree block may still start, and, for each Bootwright-installed Machine whose
installation block may still start, its installer image as the artifact server
publishes it and, on a libvirt provider, the copy its emulated controller
stages in that provider's virtual-media pool. A block is read by its kind,
object and implementation, so a Machine's firewall, erase or realization block
never stands for its installation. A publication counts on the filesystem of
its artifact server's content root, which the server owns for the context, and
a staged copy on that of the pool path. Each destination is read once on the
host where the write lands, at a regular file or directory or at the nearest
existing ancestor of an absent path. An SSH write observation
uses the managed host's Python 3 to walk directory descriptors without
following symlinks, then reads `stat --file-system` through the retained
descriptor. Permission failures leave the result unknown. When the capacity
row runs, writes sharing a filesystem on the same host share a disk budget.
A filesystem that holds counted guest disks uses the configured provider
reserve. A filesystem that holds only writes receives a disk-only check against the
available bytes there. The filesystem is identified by its statfs id (the `%i`
of `stat --file-system` over SSH), so two subvolumes of one btrfs filesystem
receive separate checks. The projection covers the destinations above. A
transient installer work copy on a filesystem other than its publication's
remains outside this projection
(`TestRemoteDiskIdentityIsStablePerFilesystemAndNeverLocal`). A write whose
filesystem cannot be observed makes that host's disk checks unknown.

Sizes are known before the effect. The admission reads the image sizes its
plan froze; preflight reads the media store's records, and an image without a
record leaves the check unknown. Each write is an upper bound: a tree counts
its image's recorded size plus `installation.TreeAllowance` (256 MiB, block
rounding for up to 65,536 extracted entries at 4 KiB), and each installer
copy its boot image's size plus `installation.InstallerAllowance` (64 MiB, the
kickstart and boot configuration mkksiso adds). A write receives no credit for
bytes already present: a retried tree publication clears its staging before it
extracts, and a rebuilt installer image replaces the published one only by
rename, so each needs its full size again. Preflight counts the writes of an
installation or tree block the context's applied operation has not completed,
reading that block's own record; a completed block's bytes are already absent
from the observed availability. Preflight projects publication disk demand
even if the context has no libvirt guest. Container-cluster preflight scopes
its writes to the provider hosts it checks for the selected clusters. Dry-run
preflight projects no writes. The disk check names the groups it counts,
including guest disks, each hosted package tree, published and staged
installer media, and the reserve.

A provider host on the SSH arm is observed over its placement connection,
pinned to its `knownHostsRef` key and authenticated by its `privateKeyRef`.
The observation runs fixed, read-only commands with absolute paths, and no
authored or observed value forms shell text
([process boundary](security.md#process-boundary)):
- `nproc` for its CPUs;
- `/proc/meminfo` for `MemAvailable`;
- `stat --file-system` of the pool path, or its nearest existing ancestor, for
  its disk;
- the libvirt domain definitions under `/etc/libvirt/qemu` and
  `/run/libvirt/qemu`, which it lists in one bounded `find` and then reads in
  one bounded read. When that listing fails, it lists each root alone, each
  within half the listing bound; a root that does not list counts as holding
  no domain only when a successful listing of an existing ancestor, `find -H
  PARENT -mindepth 1 -maxdepth 1 -name CHILD -print` within the fact bound
  (`-H` follows a symlinked ancestor, which would otherwise list nothing),
  walking up while the parent itself does not list, names no such child. A
  failed command never proves absence, since it also means a read the login
  is denied, so a root an ancestor shows present but that does not list stays
  unknown (`TestRemoteObservationReadsAnAbsentDomainRootOnlyFromAParentListing`,
  `TestEachRemoteCommandCarriesItsNamedOutputBound`).

Each command travels as one SSH command string that the remote account's
login shell parses, every word quoted by `sshlocal.quoteWord`. When the
lifecycle login's `privilege` is `sudo`, each command runs as root through
the fixed absolute `/usr/bin/sudo -H -n -k -u root -- /bin/sh -c <wrapper>
bootwright-capacity <command>`. The wrapper is the literal
`"$@"; status=$?; if [ "$status" -eq 1 ]; then exit 41; fi; exit "$status"`
(`capacityProbeWrapper`), and the command's arguments, a listed domain path
included, reach it only as positional parameters. sudo exits 1 when it
refuses, so the wrapper turns the command's own exit 1 into 41
(`capacityProbeExit1`), which Bootwright maps back to the command's exit 1;
none of the fixed commands exits 41 itself. An exit 1 is then a sudo refusal
and makes that fact unknown; it is never read as an absent path.
`escalatedCapacityProbe` and
`capacityProbeStatus` in `cmd/bootwright/wiring_preflight.go` hold this, and
`TestTheEscalatedCapacityProbeKeepsSudoRefusalApartFromAnAbsentPath` tests
it.

It parses those bytes exactly as the local observation parses the files it
reads. A foreign domain reserves its vCPUs, and a remote filesystem never
compares equal to a local one. Each command has its own output bound, a
constant in `internal/storage/preflightlocal/remote.go`: `remoteFactBound` for
`nproc`, `/proc/meminfo` and each `stat`, `remoteListingBound` for the listing
of both directories, and `remoteDomainReadBound` for the domain definitions;
`TestEachRemoteCommandCarriesItsNamedOutputBound` holds them. The disk walk climbs only past a path `stat`
reports absent. An untrusted or changed host key, a command that does not
complete, any other non-zero exit or output past its bound makes that fact
unknown. The observation of such a host has 60 seconds, since each command
opens its own session; a local one keeps 10 seconds.

A remote allocation receives reuse credit only after the proofs a local one
passes.

Not yet met: a remote allocation receives no reuse credit and is reported
unproved; tracked as [B1099](milestones/backlog.md#b1099).

## Physical machine realization

The block `machine-<machine>` on a bare-metal provider realizes nothing. A
physical server exists before Bootwright is told about it and outlives every
context that uses it, so this block proves the exact machine the desired state
names and claims it for this context; it creates no hardware, changes no
firmware setting and powers nothing on or off. What it establishes is the
identity every later effect depends on, proved once, in one place, rather than
re-derived by each consumer. A declared [firmware block](#physical-firmware)
is applied by an installation's pre-boot proof, never by this block.

**Target proof.** The Machine's `hardware.bmc.address` names one
exact ComputerSystem. The block reads that resource with the bound credential
and records its reported `UUID`, `SerialNumber`, `Manufacturer` and `Model`;
then reads the system's complete `EthernetInterfaces` collection and requires
the MACs it reports to equal the set the Machine declares, under the one
MAC-set predicate of
[physical disk safety](state-reconciliation.md#physical-disk-safety). A member
that links a Redfish host interface (`Links.HostInterface`) is the management
controller's host interface and is excepted. The
collection must be present, non-empty and readable in full: a member that answers with an error, a
malformed body or no MAC leaves the proof unknown, never satisfied, because a
partial inventory cannot show that this is the server the operator meant. A
declared MAC the hardware does not report refuses, and so does a reported MAC
the Machine does not declare. The refusal names each
declared NIC the inventory lacks, by its declared name and address, the number
of reported addresses the Machine does not declare, and each
member that proved nothing, by its position counted from zero, never a value
the BMC reported; the repeated proof before media is inserted names the
declared addresses. The power state is read and recorded but never changed
here.

A reported `UUID` and `SerialNumber` are recorded without their surrounding
space, and each must then be at most 128 characters, every one of them
printable: a letter, mark, number, punctuation, symbol or the ASCII space, by Go
`unicode.IsPrint` and Python `str.isprintable`, the rule the CLI's [safe display
text](cli/output.md#json-output) escapes by. One that is longer, or holds any
other character, a control, a space other than U+0020 or a format character such
as a bidi override, a zero-width space or a byte-order mark, refuses
`baremetal.controller-report-incomplete` naming the field and the BMC endpoint,
never the value, because a pin carries that identity into every later comparison
and refusal. The adapter that publishes the proof and the decoder that accepts
it each apply the rule, and so does every reading of a recorded proof, so a pin
never holds such a character; a recorded proof that breaks it refuses naming the
Machine and the field. `Manufacturer` and `Model` are only trimmed and bounded
to 128 characters, because nothing compares or prints them.

This proof is what the [installation](managed-os.md#physical-installation)
relies on before it erases a disk, and it is deliberately stricter than a name
or an address: those locate a machine, and only the complete MAC set together
with the ComputerSystem identity distinguishes it from another server that
answers at the same endpoint after a re-cabling or a re-addressing.

An installation and a cluster boot each repeat that proof immediately before
they insert media: the BMC is read again, a declaration with no NIC
refuses because an empty set proves nothing, a complete inventory must report
exactly the declared MAC set, and the machine must be off. The repeated
proof also compares the BMC's answer with the identity this block pinned
earlier in the same operation, under the same rule a
[machine power command](#identity-and-power-operations) applies: a `UUID` that
differs other than in letter case or surrounding space, or a `SerialNumber`
that differs other than in surrounding space, refuses, naming the BMC
endpoint and the remedy but neither identity. A Machine with no pin is compared
with nothing.

**Claim.** The block claims `bmc:<host>:<port>/<system>` for its BMC
endpoint, normalized for the key alone: the host as the address writes it, the
port it names or else its scheme's default, and the system's path below
`/redfish/v1/Systems`; the address itself is never rewritten. Once its proof
records a `UUID`, the block also claims the exclusive `bmc-system:<UUID>` key,
the `UUID` in lower case, in the same controller record and before any media is
inserted, so a second spelling of one server's address refuses
`controller.conflict` naming the context that holds it. Every proved system, with
or without a `UUID`, one reporting a serial number alone included, also claims
one exclusive `bmc-mac:<mac>` key for each declared MAC, in its
colon-separated lower-case form, at the
same point, because the proof showed a complete inventory reporting exactly
that set ([D252](milestones/backlog.md#d252) (2), widened by
[D253](milestones/backlog.md#d253);
`TestTwoSpellingsOfOneUUIDLessServerConflict`). A claim whose `bmc:` key,
`bmc-system:` key and MAC keys would exceed the 64 keys one reservation holds
refuses `baremetal.claim-unnameable` naming the Machine's `nics`
(`TestAProvedClaimRefusesMoreMACsThanOneReservationHolds`). Two contexts of one controller
store that both drive one server by its BMC therefore never drive it at once:
the second registration refuses, and so does a
[machine power command](cli.md#machine-power-operations) of the second
context, a pin-less one included, which meets the MAC keys under any spelling
of the address
(`TestAPinLessPowerCommandRefusesAServerAnotherSpellingProvedByItsUUID`).
Contexts in different stores are not coordinated. The claim serializes use; it
is not ownership of the machine and never authorizes destroying it.

**OS-ready server claim.** A context that uses a server as an OS-ready
Machine reached over SSH claims it the same way, so it and a context that
drives the server by its BMC never use it at once ([D257](milestones/backlog.md#d257) (2)).
Each Machine, other than the controller and a Machine Bootwright installs
(whose own realization claims it), that a managed service, an artifact server
or a libvirt provider host is placed on through the SSH arm, or that a
cluster names as a node with `os.provided: {}`, dialed as its `access.ssh` user with the
Environment's fleet key as Ceph dials an OS-ready node, plans one block `machine-hardware-<machine>` of
`machine-hardware-v1` in the infrastructure services stage. Every block placed
there requires it, and so does each Ceph host and core block that names the
node (`TestACephNodeOnAnOSReadyServerIsClaimedAndMeetsItsBMCDriver`). It
connects as the placement does, or as Ceph dials the node, without escalation,
and reads, changing nothing, the address each network interface of the host carries in hardware:
an Ethernet interface backed by a device, by the permanent address its driver
reports, or else by its own address when the kernel marks it permanent
(`addr_assign_type` 0). A bond, VLAN, bridge, veth, tun or other software
interface, a virtual function and an address that was randomized or set count
for nothing, and so does a NIC on USB, such as a BMC's Redfish host interface,
whose address can repeat across servers of one model; a locally administered
address counts, and a bond member counts by its permanent address
(`test_only_a_device_backed_nic_by_its_permanent_address_is_reported`). A
listing it cannot read in full proves nothing and fails the block. The block's
proof claims one exclusive, unqualified `bmc-mac:<mac>` key per address, in
colon-separated lower-case form, before any block placed on the Machine
starts, and a fresh apply keeps the keys its held claim proved; a host
reporting no such address refuses `hardware.addresses-none` naming the Machine,
because an empty set claims nothing and so serializes nothing against a
context that drives the server by its BMC, as the BMC proof's empty set refuses
(`TestAHostReportingNoPermanentAddressRefuses`), and one reporting more than 64 refuses `hardware.addresses-too-many`. Either context's claim therefore refuses
`controller.conflict` while the other holds the server, under any spelling of
its BMC address or of a declared MAC
(`TestAnSSHReachedServerAndItsBMCDriverConflictInEitherOrder`). A guest
reached over SSH claims the addresses of its virtual NICs too, so it meets a
context that drives the same guest through an emulated BMC as a physical
Machine. Its removal step declares no action of its own: the engine settles
it by declaration, runs no adapter and lends it nothing, and the server is
retained (`operator-owned-host`); the claim leaves when the destroy completes
(`TestTheReleaseDeclaresNoActionAndRunsNothing`).

**Reservations.** `bmc:<host>:<port>/<system>` and, once proved,
`bmc-system:<UUID>` when its proof records one, and each `bmc-mac:<mac>`. A physical block owns no path, unit, socket or hypervisor
object.

**Evidence.** Completion requires the ComputerSystem answering with the bound
credential, its recorded identity, a complete inventory reporting exactly the
declared MAC set, and a reported power state. An apply that proves the machine reports `completed` with no
change, the first proof included, and so does a resolution that proves it,
because its observation repeats that proof: the `bmc:` key is taken as the
operation's reservation when the operation registers, not by the adapter; the
`bmc-system:` and `bmc-mac:` keys its proof adds are written to the same
controller record before any media is inserted, and neither counts as a change;
and the block realizes nothing that could drift. The differences it
converges are none: hardware is not converged, and a machine whose MAC set no
longer matches fails naming what it lacks rather than adopting the new
hardware. The adapter task that publishes a proof or an observation reads no
bound material and is not `no_log`, so its refusal, which names fields, counts
and the BMC endpoint but never a reported value, is printed in the
attempt's [retained output](cli/output.md#private-operation-logs). The
`UUID` and `SerialNumber` recorded by the apply attempt that proved the machine,
or by the [resolution](state-reconciliation.md#resolution-outcomes) that proved
it after an attempt whose outcome was not proved, are its pin, read from the done proof block the context's lineage holds: the pre-boot proof above compares the
BMC's answer with them before any media is inserted, and the machine power
commands below before any power request, and each refuses a machine that
answers as a different system. Destroy keeps the original apply's identity
available for its target checks, including the [OpenShift inverse](openshift-clusters.md#installation),
and releases the claim when it completes. A block an apply creates again pins what its own
proof finds and proves the complete MAC set again; a kept block's pin stays its
creator's ([restoring apply](state-reconciliation.md#restoring-apply)).
Observation is read-only: the exact identity with its complete MAC set is
positive completion, an endpoint that answers as another system or does not
answer at all stays unknown, and there is no absence to prove, because this
block never created anything whose removal could be observed. It therefore
reports positive no effect only when its own claim was never published.

**Inverse.** Destroy releases the claim and proves nothing else. The server,
its firmware settings, those a [firmware block](#physical-firmware) set
included, its disks and whatever operating system is installed on it are
retained exactly as they are, so the block's removal description says it
retains the machine and lists no impact. It consumes no authorization, because
it destroys nothing. The removal declares no action of its own: it freezes
the effect `machine/<m>/root` retained for `released-machine` and basis
`declared`, and the engine settles it by declaration, running no adapter and
lending it no BMC material
([Removal dispositions](state-reconciliation.md#removal-dispositions)).
Physical
erasure belongs to the separately selected
[Managed OS erase policy](state-reconciliation.md#opt-in-physical-logical-overwrite),
which orders its verified receipt and cleanup before this claim is released.
The claim block itself never writes a disk or turns retention into erase proof.

**Quiescence.** The removal takes back only a claim, but the
[removal gate](state-reconciliation.md#quiescence-before-removal) still proves
the Machine stopped: its probe is the same BMC power reader
as the entry check, over the BMC material lent to the quiescence probe, so
`Off` is quiescent, `On` is in use with its `machine stop` command, and a
BMC that does not prove the machine's identity and power is unproved.
The running operating system is not this block's to stop: a removal that leaves
the machine untouched interrupts nothing, and the installation that would
change it has its own gate below. No effect of this block can be left half
performed by cancellation, because it performs none.

## Physical firmware

A bare-metal Machine's [firmware block](api/machines.md#firmware-block)
declares Secure Boot, the boot mode and BIOS attributes. The bare-metal
`pre_boot` entry point applies or proves them, after the target proof and
before any media is inserted, for the
[managed-OS](managed-os.md#installation) and the
[cluster installation](openshift-clusters.md#installation) alike; nothing else
writes firmware. Only an apply that boots the installer runs that `pre_boot`:
never a replay, a proved boot or an apply that finds the installation done.

**Resources.** Secure Boot is `SecureBootEnable` on the resource the system's
`SecureBoot` link names. The boot mode is the system's
`Boot.BootSourceOverrideMode`, because Redfish defines no persistent boot-mode
property; a persistent switch is a vendor BIOS attribute. BIOS attributes are
the `Attributes` of the resource the system's `Bios` link names, passed
verbatim and never interpreted. A setting is written to the resource's
`@Redfish.Settings.SettingsObject` when it publishes one, and to the resource
itself otherwise. Every resource is reached through the BMC's own links, never
a path built from another. `SecureBootCurrentBoot` is neither required nor
recorded; `ResetKeys` and `SecureBootMode` are never touched. A value equals
the declared one only in both type and value, so `true` never matches `1`.

**Sequence.** Each step runs only once the one before it holds:

1. The [target proof](#physical-machine-realization) holds: identity, the
   complete MAC set, the pin and power `Off`. Nothing is written before it.
2. The step reads the system, its Secure Boot and BIOS resources and the
   SettingsObject each links, and compares every declared field with both its
   current value and any pending value, because the next reset applies the
   pending one: a declared field whose pending value differs from the
   declaration is a difference. When none differs it changes nothing. Under `mode: prove` it stops here, and any difference or
   unpublished resource refuses `firmware-setting-mismatch`.
3. Under `enforce` it refuses `firmware-setting-not-applied` before any write
   when its own system read does not report `PowerState: Off`, a resource or
   SettingsObject it needs is unpublished, an advertised
   `@Redfish.AllowableValues` excludes a declared value, or the
   SettingsObject holds a pending attribute the Machine does not declare whose
   value differs from the current one, because a reset would apply another
   party's change.
4. It sets the one-time override `BootSourceOverrideTarget: BiosSetup`,
   `BootSourceOverrideEnabled: Once` and reads it back, so the power-on that
   applies the settings stops in firmware setup rather than booting the
   operator's disk. An unproved override refuses before any further write.
5. It patches `Boot.BootSourceOverrideMode` when it differs, then the Secure
   Boot target, then the BIOS SettingsObject. Each PATCH carries `If-Match`
   from a fresh read; `@Redfish.SettingsApplyTime` asks for `OnReset` only
   where the SettingsObject advertises it; a task the BMC answers with is
   polled; and the pending read-back must show the declared values.
6. A fresh system read must still report the one-time override and power
   `Off`, and both resets must resolve to a type the BMC accepts, at a
   target on the BMC's own endpoint, or it refuses without any power request.
   It also refuses, with the machine still `Off`, once the share of the
   [bound](#identity-and-power-operations) before the power-on, measured on a
   monotonic clock from the step's start, is spent: the writes took longer
   than their share. It then powers the machine on, polls to `On`, and polls
   the BIOS and Secure Boot resources until the declared values read back or
   the bound is spent.
7. Whatever happened once the power-on was sent, it sends `ForceOff` and
   polls to `Off`, since a power-on may land whatever a read showed; no failed
   read skips it. A `ForceOff` answered 400 or 409 passes only when a fresh
   read then shows `Off`; one refused with any other status is still polled
   and passes on an `Off` read; a poll that spends its share has not proved
   it off.
8. It reads again and proves every declared field; any difference refuses
   `firmware-setting-not-applied`.
9. When the step changed anything, `pre_boot` repeats the whole target proof,
   and the TPM proof reads that fresh answer, so an attribute that enables the
   TPM counts.

Every poll of the step, the boot selection's, each task's, `On`, the settings
and `Off`, stops at its wall-clock share of the bound: its pauses and the reads
of its last round at the request timeout. Each read's socket timeout is cut to
the share left, which bounds each socket operation but not a whole answer, so
a BMC that trickles a response, or a name that resolves slowly, can still
outlast a share; the run deadline then ends the step.

A SIGTERM sent to the step while it enforces is only recorded. The poll under
way ends at its next read or pause as a spent share would, no further write
or power-on is sent, a machine the step powered on is still forced off and
polled to `Off`, and the step reports `firmware-setting-not-applied` because
it was asked to stop, with any power-off failure. A run deadline or a
cancellation likewise still forces a machine the step powered on off: a request
that enforces firmware declares the stop grace
`substrate.FirmwareStopGrace`, one request and the power poll's share, and
counts it in its deadline, so the supervisor sends the step that SIGTERM and
waits that grace before its kill, and the runner starts a deadline's stop that
long before the deadline.

`boot_media`'s later override names no mode, so the declared one stands. A
refusal names the declared field paths and the BMC's
`@Redfish.Settings.Messages` or task `MessageId`s, never a reported value. A
PATCH the BMC answers with HTTP 400 refuses carrying its `MessageId`; a read
the BMC does not answer before any write, and a 401 or 403, keep the client's
own rules ([adapter boundary](#adapter-boundary)); once a write was sent, any
failure, a refused certificate included, refuses
`firmware-setting-not-applied` and keeps the power-off outcome: only that
poll or fresh read proves the machine off, and a refused certificate ends it.

**Power.** This is the only bare-metal step that powers an operator-owned
machine on. It finds the machine off, starts it only into firmware setup and
leaves it off, so it powers off only what it powered on.

**Ownership.** Firmware settings are set-only: no removal of the block, no
destroy and no erase reverts them, they are no part of the
[claim](#physical-machine-realization), and the claim's evidence and
observation are unchanged. An `enforce` block's write is authorized by the
installation's `data-loss`
([physical disk safety](state-reconciliation.md#physical-disk-safety)). Bootwright
itself never clears a physical TPM; an authored attribute that clears or
disables one is the operator's explicit native instruction.

**Measurement.** Every write precedes the installer's first TPM seal, so no
later apply moves a sealed disk's measurements. A block changed after
installation reaches the machine only through destroy and a fresh
installation, because a context continues its frozen plan. An installation
that fails after a write leaves the system already on the disk measured
differently; the consumed `data-loss` acknowledges that.

**Recovery.** Either refusal leaves the attempt
[unknown](state-reconciliation.md#attempts-and-unknown-outcomes). A
continuing apply reads and compares first, so an unproved write converges and
is never repeated blind. A refusal after the setup override leaves the
machine off when the `ForceOff` poll proved it off, and otherwise unproved,
with that one-time override, and any pending SettingsObject the
step wrote, in place: both apply at the machine's next boot, whoever starts it.

These rules are proved in-tree; no BMC's firmware behavior is claimed.

## KubeVirt machine realization

A KubeVirt provider names an existing host cluster with OpenShift
Virtualization through `spec.kubevirt.kubeconfigRef`, an `opaque` Secret
holding one kubeconfig, and a namespace on it that the operator owns. Every
effect speaks the host's Kubernetes API to exactly the server that kubeconfig
names, with no redirect and bounded requests, under the
[verification and refusal rules](security.md#network-remote-systems-and-privilege)
of a host cluster's kubeconfig; `virtctl image-upload` is the one command the
arm runs. The kubeconfig is lent to a run as an operation-scoped file and
removed on every return. It is an
[access credential](secrets.md#immutable-binding-and-contexts): the arm's
blocks present it only to authenticate, so a continuation or removal over a
token that expired or was rotated since its operation bound it presents the
current version through the
[access-credential rebind](state-reconciliation.md#access-credential-rebind),
and every ownership proof the arm runs is unchanged. The adapter accepts one
form of it, refused before its first request in every block and port entry
point: exactly one cluster, one user and one context, which `current-context`
names; the cluster's `server` one `https` URL with no path, query or user
information and its `certificate-authority-data` embedded; and the user
authenticating by `client-certificate-data` with `client-key-data`, or by
`token`. Any other member, an `exec` or `auth-provider` entry, a file
reference, `insecure-skip-tls-verify`, `proxy-url`, `tls-server-name`, a
username or password, or a second credential refuses, naming the Secret.

**A host this context builds.** A provider may instead name, through
`spec.kubevirt.hostClusterRef`, an `OpenShiftCluster` of the same context
([D202](milestones/backlog.md#d202)). Its
namespace, ServiceAccount and access are then the host's
[`kubevirt` instance's](api/addons.md#package-kubevirt), which owns one
Namespace per hosted provider namespace, labelled with the union of the
`namespaceSelector.matchLabels` of the host secondary networks the providers'
segments name; admission refuses two such networks that give one key two
values, naming both, more than 16 hosted namespaces on one host, and a
segment that names a host network with `ipam.mode: Enabled`, because OVN
would enforce IP port security on the addresses it assigns while the install
address is static (a VirtualMachine attaches to a network whose IP address
management is `Disabled`, the default); a hosted segment's capacity is the
`mtu` of the host network it names (1500 when that declares none), and a
guest interface above it refuses as on every substrate
([segments](api/machines.md#machine-profiles-and-segments)); and
planning refuses, as the [refusal table](#refusal-table) rows state, a host
without the built-in `kubevirt` package and a segment on no host secondary
network, because only the built-in package renders the Namespace,
ServiceAccount and roles. The provider proof
requires the host's installation, every add-on instance on it but a
[last package's](add-ons.md#built-in-packages-and-selection) and its
[cluster network block](openshift-clusters.md#post-installation-network-configuration)
when it declares secondary networks; each Machine block requires the proof,
and a removal inverts these edges, so the child's Machines leave before the
host's blocks. The child's VirtualMachines are the removal's
[online effects](state-reconciliation.md#quiescence-before-removal): with the
child stopped, a continuing removal registers while the host runs, removes them
through its API, releases the proof without reaching the host, and, when the
host's own Machines probe quiescence, as libvirt's do, pauses before the
first of them until the operator stops them, listed under `Stop after online
cleanup`; repeating destroy then completes it.
Edges that close a cycle, such as a host add-on ordered after
its own child, refuse planning, naming the cycle's blocks in order. No arm block, port entry point or consumer is lent the host
installation's administrator kubeconfig: before each run the substrate's
lend, implementation `substrate-host-kubevirt-v1` operation `lend` with
request `substrate-access-kubevirt-v1`, borrows that kubeconfig as the
[produced input](state-reconciliation.md#produced-material-custody) of the
host's installation block, creates in the provider's namespace one per-lend
Secret, named by the request (`bootwright-kubevirt-lend-` and 16 hex digits
of a digest of the context, the run's request digest, the moment and a
counter, so no two lends share one), holding no data and labelled `bootwright.io/lend` with the token's
lifetime in seconds, and posts one `TokenRequest` for the ServiceAccount
`bootwright-kubevirt` of that namespace, bound to that Secret by
`boundObjectRef` (kind `Secret`, its name and UID), with an
`expirationSeconds` of the consuming run's deadline plus 600 seconds (600 at
least) under no fixed cap, so a cluster installation's lend outlives its
derived deadline however many nodes it counts, and leaves,
as its one output, a kubeconfig of the same server and authority carrying
that token alone, which is lent to that one run as its kubeconfig and cleared
when it returns. A Secret of that name already present refuses and is never
adopted, and a token the host answers unbound to it refuses. A granted
`spec.expirationSeconds` shorter than requested
refuses, so no run outlives its access. When the run returns, done, failed or
cancelled, the lend's return deletes that Secret, so the host stops accepting
the token within seconds ([lent access revocation](#lent-kubevirt-access-revocation)). The
token is never evidence,
custody, a record or a log, and every continuation, observation, probe and
removal that reaches the host mints again, the proof's removal reaching
nothing; the evidence (`substrate-access-kubevirt-evidence-v1`)
names the server, the per-lend Secret and the granted lifetime. A host the
lend cannot reach leaves
the block unknown, never absent, as every unanswered host does. A hosted
Machine's entry [power check](state-reconciliation.md#power-before-a-new-apply-or-destroy)
mints nothing: its own reading answers unproved, and the engine settles it
off by containment from the host cluster's node Machines, which it reads
first. A registered removal starts those node Machines and reads the hosted
Machine through the lend before its inverse
([online removal order](state-reconciliation.md#online-and-pre-stop-removal-order)).

A [power command or the power reading](#identity-and-power-operations) on
such a Machine runs outside any operation, so it takes its access the same
way, through no operation of its own ([D207](milestones/backlog.md#d207)):
inside the command's bounded runtime and before its power or reading run, it
runs the same `lend` as an unrecorded, read-only execution bound to that run's
request digest, borrowing the host installation's administrator kubeconfig
from the context's custody (block `cluster-install-<cluster>`, output
`kubeconfig`, read under custody's shared lock as `diff --observe` reads it),
and lends the minted kubeconfig to that one run, clearing it and revoking its
token when the run returns. Only a proved entry is lent; a missing or unproved one refuses a
power command `access.unavailable`, naming the apply that completes the host.
Custody keeps the entry until the host installation's removal completes,
which follows the removal of every Machine the host runs, so the entry stays
readable while any of their VirtualMachines may exist. A power run's deadline
is the arm's power bound plus two state reads and 300 s for the run itself
(1260 s), and a reading's one state read per Machine and the same 300 s; a
reading runs and lends once per host namespace, and a lend that fails, or a
run that ends unanswered, leaves that namespace's Machines `unknown`, never
absent, without denying any other reading. Every verb, `--force` included, is
held to the pin of the current operation as
[Machine power commands](#identity-and-power-operations) states, including
which Machines a current destroy has removed.

**Provider proof.** The block `substrate-host-<provider>`, implementation
`substrate-host-kubevirt-v1`, proves the host before any Machine of the
provider is touched; each Machine's block requires it. It changes nothing and
its removal reads nothing and is lent no access: its run publishes the
released proof, so it mints no token and needs no running host. In order it reads `/version`, then
`/apis/subresources.kubevirt.io/v1/version`, so a host without OpenShift
Virtualization is told from a wrong kubeconfig; the `kube-system` namespace's
UID; the provider's namespace, which must exist; the CDI configuration's
`status.uploadProxyURL`; ConfigMap `openshift-config-managed/default-ingress-cert`,
the certificate authority the upload proxy is verified against; the root
class and its StorageProfile; the node list; one SelfSubjectAccessReview per
verb the arm uses on VirtualMachines, VirtualMachineInstances, DataVolumes,
PersistentVolumeClaims and the `start` and `stop` subresources in the
namespace; and each referenced attachment's NetworkAttachmentDefinition in
its namespace, the derived one of a ClusterUserDefinedNetwork's name in the
provider's namespace. The `kube-system` namespace and the CDI configuration
must exist. The root class is the provider's `storageClassRef`, or else the
one class annotated `storageclass.kubevirt.io/is-default-virt-class: "true"`,
or else the one class annotated
`storageclass.kubernetes.io/is-default-class: "true"`. Two or more classes
carrying the annotation that decides refuse, naming each of them. While the
root class's StorageProfile is absent or lists no `claimPropertySets`, the
proof reads it again every 5 s for up to 120 s within its deadline, since CDI
fills a new class's StorageProfile shortly after the class appears. The root
DataVolume names no access or volume mode, so CDI applies the StorageProfile's
first claim property set. That set must offer `ReadWriteMany`, since the arm
sets `evictionStrategy: LiveMigrate` and a root a host drain cannot migrate
would block it (the refusal names the class). The evidence records that set's
access modes and volume mode. The node list is read in pages of 500, at most
10 pages. At least one node must be labelled `kubevirt.io/schedulable: "true"`
and allocate a positive `devices.kubevirt.io/kvm` quantity, and the evidence
records how many do. Each segment's definition is its `spec.config`, which
must be a JSON object. A derived definition must be of CNI type
`ovn-k8s-cni-overlay` with topology `localnet` and no `subnets`, since with
IPAM enabled OVN enforces IP port security and assigns addresses the static
install address ignores. A declared definition must be of CNI type `bridge`
or `cnv-bridge`, the name OpenShift Virtualization ships it under, either as
its config's `type` or as the first plugin of its `plugins` list.
The evidence records each definition's CNI type, and its topology and MTU
where the config declares them. It records a bridge's `macspoofchk` where the
config declares it and refuses neither value, since whether its machines need
installer VIPs is not known to the proof. A derived segment's
ClusterUserDefinedNetwork must exist, with its `NetworkCreated` condition true
where the credential may read it. Where it may, it reads
KubeMacPool's range and records the pinned MACs as inside, outside or unknown
of it, refusing nothing. Its evidence records the server, the `kube-system`
UID, the upload proxy and each answer. A check it cannot read is unknown and
fails the block as `kubevirt.host-unproved`, so no machine effect follows. A
failed check is a closed cause with an optional
[bounded detail](architecture.md#evidence-host-text); a refused credential
gives the `--authorize rebind=<kubeconfig Secret>` remedy.

**Names and ownership.** The VirtualMachine is `<machine>-<digits>`: the
Machine name cut to 38 bytes, without a trailing `-`, and the first 8
hexadecimal digits of the SHA-256 of `bootwright.substrate.kubevirt.name-v1`,
NUL, the context name, NUL and the Machine name. The 47-byte ceiling follows
the [live-migration limit](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/release-notes).
Root and upload DataVolumes are `<vm>-root` and `<vm>-media`, at most 63
bytes. The objects label the logical context, Machine and exact incarnation
(`bootwright.io/ownership-id`). The VM and root DataVolume annotate
`bootwright.io/owner` with a digest of the incarnation, creating apply,
frozen block and native address. Ports derive the name from the logical
labels and require its native UID. Only media attachment and withdrawal
patch the owned VM, testing its UID. A UID does not waive the incarnation
check. Without a UID receipt the block also requires the exact creation
mark and a timestamp no earlier than registration within clock tolerance.
A foreign incarnation refuses `kubevirt.machine-foreign`. DataVolumes
proved by owner reference still need the incarnation label, and claims
are traced through recorded owner UIDs. Template bootstrapping checks the
template and root DataVolume incarnation before attaching or booting its
private seed. Attach, boot and withdraw require that Secret's incarnation
and creation mark even when the name and owner reference match.
Each Machine block reads
the `kube-system` UID and refuses when it differs from the provider proof's
apply record or its own, as `kubevirt.host-changed`, so a kubeconfig that now reaches another
cluster never acts there. Each VirtualMachine claims
`kubevirt-vm:<server>/<namespace>/<name>` once its block proves it, so two
contexts of one controller store never realize one VirtualMachine.

**Machine.** The machine block `machine-<machine>`, implementation
`machine-kubevirt-v1`, creates, once, a VirtualMachine with
`runStrategy: Manual`, so no later write changes its power, the profile's CPU
count as the cores of one socket and its memory, EFI firmware with
`secureBoot: false` and no SMM, frozen at creation, `evictionStrategy:
LiveMigrate`, and a persistent vTPM, `devices.tpm.persistent` as the profile's
`tpm.persistent` (default `true`), only when the profile declares `tpm`. A
Machine that is a node of an `OpenShiftCluster` carries the template label
`bootwright.io/spread`, the first 16 hexadecimal digits of the SHA-256 of
`bootwright.substrate.kubevirt.spread-v1`, NUL, the context, NUL, the cluster,
NUL and the node's role, and a preferred pod anti-affinity of weight 100
on `kubernetes.io/hostname` for that label, so the nodes of one role prefer
distinct host nodes; it is never required, because a required rule on a host
with fewer nodes than the role would leave a node unscheduled and block a
host drain. Its
root DataVolume template is requested through `spec.storage` with the root
class the proof read, naming neither access mode nor volume mode so the
class's StorageProfile decides them, at the profile's `diskGiB`, blank, and
annotated `cdi.kubevirt.io/storage.bind.immediate.requested: "true"` so a
stopped machine's claim binds on a WaitForFirstConsumer class. The root disk
is the first `virtio` disk, presented as `/dev/vda`, with `bootOrder: 1`; the
Machine presents no data disk ([profile fields](api/machines.md#machine-profiles-and-segments)),
so no Ceph OSD runs on one. Each
`hardware.nics` entry becomes, in order, one interface named `nic<index>` with
the `bridge` binding and a pinned `macAddress`, libvirt's derivation from the
context, Machine and NIC names with QEMU's locally administered prefix
`52:54:00`, never authored (a KubeVirt [Machine NIC](api/machines.md#hardware-and-substrate) has no
MAC field; planning refuses, naming both Machines and the address, two
NICs of the selected graph that derive one address, with the remedy to
rename a NIC of one Machine or that Machine, because the derivation hashes
the context name and no admission rule can see it; libvirt Machines derive
through the same function and have no such refusal), on the network its segment's `networkRef` names: for a
`Localnet` ClusterUserDefinedNetwork the derived NetworkAttachmentDefinition
of the same name in the provider's namespace, and for a
NetworkAttachmentDefinition of type `bridge` that object, in the namespace
admission gave it. A reread VirtualMachine whose frozen fields (CPU, memory,
firmware, TPM, interfaces and their MACs, spread, root size and class) differ from the
request refuses in both apply and observation. An apply reports
`kubevirt.machine-drifted` with the first differing field when the field fits
the refusal record. An observation reports unknown with cause `drifted-frozen`.
Restore the field outside Bootwright before repeating the apply, or review the
Machines-stage removal preview. The arm writes memory and root size in the canonical quantity form the API
server stores, the largest binary unit that divides them (`32Gi`, not
`32768Mi`), so the reread compares like with like. Both paths prove the owned root DataVolume is `Succeeded` before
reporting completion; a Pending or otherwise unfinished root never completes. A vTPM's state claim is
placed on the host's VM state class.

Not yet met: a Bootwright-installed Machine on KubeVirt is realized with the
delivered host key as its identity channel; until then it refuses as the
[refusal table](#refusal-table) states; tracked as
[B905](milestones/m1.md#b905).

Not yet met: a KubeVirt interface on a namespaced `UserDefinedNetwork`
refuses; tracked as [B909](milestones/backlog.md#b909).

**Root reset.** Like [libvirt's](#machine-realization), under
`machine-kubevirt-root-reset-v1`: on its own stopped VirtualMachine by UID,
it deletes the root DataVolume by UID precondition; once its template
remade it blank at the frozen size and class, on a new claim and volume, and
still stopped, a UID-tested patch writes
`bootwright.io/root-reset: <operation>/<step>/<uid>`, the old mark dropped
first; only that mark reads completed. A Retain class keeps the old volume
(`test_kubevirt_root_reset.py`).

Not yet met: a VirtualMachine on a host cluster of the context blanks no root
disk; tracked as [B1890](milestones/m1.md#b1890).

**Port.** The realized target names, as its management controller, the
endpoint `kubevirt:<namespace>/<vm>` and the provider's `kubeconfigRef` as its
credential, or, on a host this context builds, that host cluster, whose
lend mints the credential for each run. A consumer lends a controller credential by the parts the
substrate's `ControllerCredential` fact names: an account's username and
password for a Redfish arm, and for this one the kubeconfig's value alone, as
the port's `user` file; `password` and `ca` stay empty. The port is pinned
(the substrate's `PortPinned` fact): a consumer passes the identity the
Machine's completed block recorded, in the apply lineage behind the current
operation, the host's `kube-system` UID as
`pinned_uuid_base64` and the VirtualMachine's UID as `pinned_serial_base64`.
Before any request that writes, every entry point re-reads both and refuses
`identity-mismatch`, changing nothing, when either differs, when the
VirtualMachine's labels do not derive its name, or when no record exists yet;
only the machine block creates and records. The upload DataVolume carries an
owner reference to the pinned VirtualMachine and is this Machine's only
through it.

The live power read (`machine_power_read`) passes the same pin: each read
target of a pinned port names the values that carry its own Machine's pin,
so the read reports the power of a Machine whose block recorded one, and
reads `unknown` for one that recorded none or whose pin the host refuses. The machine must be off before `media_insert` writes: its
VirtualMachineInstance absent by a positive `NotFound` or in a final phase
(`Succeeded` or `Failed`), which every entry point, the removal and the
quiescence read as stopped. `media_insert` takes the
image file as `image_path` and the controller's `virtctl` as `virtctl`; it
waits until no claim named `<vm>-media` remains from an earlier upload, then
creates the upload DataVolume `<vm>-media`, blank with `source.upload`, on the
storage class the VirtualMachine's root template names, sized
to the image rounded up to the next GiB plus one, labelled with the media
identity, waits until it is `UploadReady`, runs `virtctl image-upload dv
<vm>-media --no-create` with the image file under what the boot budget has
left, verifying the upload proxy the provider proof read against the ingress
certificate authority the host publishes in ConfigMap
`openshift-config-managed/default-ingress-cert` read through the verified API
(as the process's only trust anchor, never with `--insecure`), waits until it has `Succeeded`, and
then adds the volume to the stopped VirtualMachine as a SATA `cdrom` with
`bootOrder: 2`. An upload DataVolume already present is reused when it is
this Machine's with the same media identity and `Succeeded`, and is otherwise
ejected first, or refuses as foreign. The persistent boot order sends a blank
disk to the image and an installed disk to itself, so the arm makes no boot selection. `boot_media` starts the
VirtualMachine through its `start` subresource and polls until its
VirtualMachineInstance exists and runs. `media_eject` runs at either power state; it removes the volume from
the VirtualMachine and deletes the upload DataVolume with its UID as
precondition and background propagation, waiting only for its absence; the claim stays bound under `kubernetes.io/pvc-protection` until
the instance next stops, and the state read reports the media the
VirtualMachine will present. `boot_disk` makes no request unless asked to power
on. `power` starts through `start` over an absent or final instance, and once
more after a `stop` when the start has not replaced a final instance within
60 seconds, so a start stays inside the power bound; stops a
running instance through `stop` and polls until it is no longer running; and
restarts as a stop and a start. After a graceful stop answers HTTP 503, the
power port polls within the same stop bound. It re-proves the pinned cluster
and VirtualMachine and retries the stop only while the same owned instance
still runs and has no deletion timestamp. An accepted stop or an instance
already stopping is polled for completion. An unanswered write, a forced
stop, or another HTTP refusal ends the submission without replay
(`test_a_graceful_stop_only_retries_a_503_for_the_same_running_instance`).
A start whose instance does not run within the
start bound is refused naming the instance's scheduling condition
(`PodScheduled`, or a condition whose reason is `Unschedulable`) when that is
not `True`, and otherwise the first condition of the instance, or of the
VirtualMachine when no instance exists, that is not `True`; a stop
the guest has not finished within the stop bound reports the machine still
running, and `force` stops it with a zero grace period. `pre_boot` proves the
VirtualMachine this context's and off, and, given `require_tpm`, that it
presents a persistent vTPM; it applies no firmware settings and refuses a
non-empty firmware declaration. `identity_read` answers that the arm has no
identity channel.

**Removal.** It requires the VirtualMachineInstance absent or final, even
with no VirtualMachine, under the [removal gate](state-reconciliation.md#quiescence-before-removal);
deletes by `preconditions.uid` the upload DataVolume, then the VirtualMachine
or, once gone, each owned DataVolume with no controller other than a
recorded VirtualMachine; and proves each VirtualMachine, DataVolume and
claim it owned, its TPM state claim included, absent by a positive
`NotFound` or a complete listing without them. The claim
listing is read to its last page, at most `MAX_CLAIM_PAGES` pages of 500; one
that fails or keeps a `continue` token proves no
absence and leaves the block unknown (`claims`,
`test_removal_reads_every_claim_page_and_counts_a_truncated_listing_unanswered`). The upload claim a live
eject left after its DataVolume went is read by name `<vm>-media`
and counted present while it exists. It consumes `data-loss`:
it deletes the disks. The namespace and every network object are the
operator's, or the host's `kubevirt` instance's and its cluster network
block's, and the arm never writes them. A host that cannot be read, refuses the
request or answers what is not the expected object is unknown, never absent.

## KubeVirt machine bounds

The arm publishes, with every request bounded at 30 seconds:
state read 120 s, power read 60 s,
pre-boot 120 s, media insert 1800 s (a 1200 s upload and the DataVolume's
readiness waits), media eject 420 s, power 720 s, media boot and disk boot
360 s each, a per-node margin of 1020 s (two state reads, an eject and a disk boot), a boot allowance of 2400 s and a
fan-out of 4 nodes, the uploads the upload proxy serves at once. A read or access review the host answers
with 429, 502, 503 or 504, or a connection it refuses or resets before answering,
is retried at most twice, each retry waiting the answer's `Retry-After` up to
10 s or else 1 s and then 2 s. A poll counts such a reading as not yet done,
and one whose bound ends on it reports that failure, never an earlier reading.
A request that timed out is never retried. Only the graceful stop's explicitly
answered HTTP 503 permits a write to be reissued.

## Lent KubeVirt access revocation

The return of a [lend](#kubevirt-machine-realization) runs operation `revoke`
of `substrate-host-kubevirt-v1` with the lend's own request, again borrowing
the host installation's administrator kubeconfig: it reads the per-lend Secret
and deletes it by its UID only when it carries the `bootwright.io/lend` mark,
one already gone proving the revoke too, by a delete it sends again when the
host's answer is transient, since the UID precondition makes a repeat find the
Secret gone or another in its place. The API server then stops accepting the
token bound to it within seconds: it remembers a successful token check for
about ten seconds, and a Secret another controller holds with a finalizer
keeps binding its token for up to a minute after its deletion began, while
the lend's Secret carries none. Only the runner's admission of this
implementation's `revoke` lets it run in a read-only or unrecorded execution
([produced material custody](state-reconciliation.md#produced-material-custody)).
It runs once the consuming run returns, done, failed
or cancelled, under its own 180-second bound and outside the caller's
cancellation. A lend that fails after its run started, or whose runner cannot say that its
job never started, revokes the same way before it answers, and its adapter deletes a Secret it created before it
refuses.

A lend's `TokenRequest`, which stores nothing and whose every token ends when
the per-lend Secret is deleted, is retried as a read is ([Bounds](#kubevirt-machine-realization));
the Secret's creation never is. A lend or revoke the host does not answer
names the request it sent and how the answer failed: a timeout, a refused,
closed or failed connection, a name that did not resolve, a failed TLS
session, or an answer that is not HTTP, exceeds its bound or, when
successful, is not JSON.

A revoke that fails changes no run's result. A block's attempt reports it as
the warning `kubevirt.access-unrevoked`, naming the Secret and the lifetime
that still bounds the token, which then expires at that lifetime as an
unbound token would. A power command and a power or media reading report the
same warning in their result, a failed power command beside its error: on
standard error in human output and among the diagnostics of the JSON envelope;
a later recorded lend's sweep removes the Secret.

A Secret a crashed controller or a failed revoke left behind is found by its
mark. A lend whose request sets `sweep`, which only a recorded attempt that
may change its host does, never a read-only, resolution or unrecorded
execution such as a power command or reading, after creating its own Secret, lists the namespace's marked Secrets
(at most 64, one page) and deletes, by UID, each whose creation time plus its
labelled lifetime precedes its own Secret's creation time, so the host's clock
alone decides that the token bound to it has expired; it keeps one with no
readable lifetime. The sweep is bounded so it never spends the lend's own
bound: it stops at the first delete the host does not answer and issues none
once 30 seconds have passed since it began, leaving the rest for a later
lend. The namespace's removal with the host's `kubevirt` instance
removes any still left. Creating, listing and deleting Secrets there is the
administrator kubeconfig's right, never the ServiceAccount's, so the provider
proof's access reviews do not check it.

## vSphere machine realization

A [vSphere provider](api/machines.md#vsphere-arm) uses an existing vCenter,
placement and network. The Machine implementation uses the built-in Ansible
boundary and the controller's locked pyVmomi runtime. It resolves absolute
inventory references on verified TLS and checks that every object belongs to
the chosen datacenter, pool and compute cluster. Provisioning credentials are
access credentials. It opens private material only in the adapter attempt.

The Machine is created powered off, or full-cloned powered off from the
selected operator-owned template. A template has one snapshot-free, independent
SCSI root VMDK. Verify that the powered-off source and clone have the same
native backing content ID and distinct storage identities before customizing
the target. Refuse an unavailable or changed revision. Before first power, verify EFI,
`disk.EnableUUID=TRUE`, CPU, memory, ordinary root/data VMDKs and each NIC's
selected portgroup and MAC. The first disk is `/dev/sda`. An omitted MAC derives
from context, Machine and NIC in the manual range `00:50:56:00:00:00` through
`00:50:56:3f:ff:ff`. For guest VLANs the provider verifies the backing
portgroup's tag policy and MTU; Managed OS owns the guest NMState. TPM 2.0
needs an existing key provider. A TPM-enabled clone gets a new device identity
and persistent key state; it never inherits the template's TPM secrets.

### Ownership and evidence

The create or clone request writes an ownership marker binding the exact context
incarnation, logical context, Machine and original apply operation atomically
with creation. The inventory name remains stable across incarnations so a
same-named VM is found and refused before any new create or clone. Replay
requires the exact marker. Persist the vCenter instance UUID, VM
managed-object reference and instance UUID, and the identity of every owned
disk. Compare live evidence before power, media, seed and removal effects.
The binding has no separate reservation key. vCenter's ownership marker and
recorded native identifiers bind the VM and its backing to the apply.

### Observation and quiescence

A failed observation is unknown. Refuse a conflicting live identity, an
ambiguous recovery or an unproved backing before issuing a destructive call.
The quiescence probe accepts proved absence, a stopped VM with its disks
already retired, a VM proved off in its creating phase, or a proved owned VM
that is off. A Machine no apply of the context created owns no VM, so its
entry power proof is quiescent without a vCenter read; a VM of its name is
then foreign, and the apply refuses it. A proved running VM names its stop command. A reading that
cannot prove the VM's identity or power is unproved. A creation in flight
since its apply's intent (below) reads unknown with cause `in-flight`
(`lifecycle.UnknownInFlight`), and its probe, which reads that intent too,
is unproved.

### Media and removal

The media port reserves a unique private staging location before uploading,
checks ownership and read-back before attachment, and binds each release to
the staged identity. Restrict writers to the provisioning account and trusted
administrators in that subtree. Datastore file upload and deletion offer no
conditional version. After eject, delete and prove absence of the owned file.
Keep empty reservation directories because vCenter deletes directories recursively.
If the final name is occupied and the move's proof was lost, stop for operator
reconciliation with the vCenter task history and the recorded staging identity.
The template path injects sensitive cloud-init material through guestinfo
only on the owned VM. Both paths require a pinned Machine host key and a
positive completion witness. Removal consumes `data-loss` authorization and
requires power off and a complete disk
inventory. Preserve the source template and foreign backing, dispose only of
recorded ordinary disks and media, and observe their absence. Remove each
owned VMDK under the configuration revision used to inspect it, then unregister
the VM. The original VM home can retain configuration, NVRAM, TPM state and
logs. Record and report its location for the operator. Datastore permissions
continue to protect those files after VM removal. Raw devices and cluster-created
volumes require separate storage contracts.

An apply that may create its VM first records an intent through its
attempt's acknowledged prepared record, before any vCenter effect: the VM
name, the datacenter and folder, the owner mark (owner and apply operation)
and creation block, the template or `create` source, and the event history's
position (`EventManager.latestEvent` key and `ServiceInstance.CurrentTime`,
vCenter's own clock). The intent's form is `vsphere.Intent`; the runner
refuses a changed apply that recorded none, and an operation hands the
adapter the earliest intent its apply recorded, refusing intents that name
different VMs, folders or vCenters. A creation is in flight while vCenter
lists a task queued or running on the intent's folder or template since the
intent, or while the events of that folder and template since the intent
list a begun creation of the VM's name (a create, a clone from any template,
a deploy) whose event chain holds no end and whose task vCenter still lists
as queued or running. vCenter logs a begun event only once its task runs, so
a task queued behind provisioning limits counts by its task alone; it purges
only tasks that ended, so a chain it no longer lists has ended. Neither an
apply's new creation, an adoption from the intent nor a removal's absence
proof is accepted then: the operation stops with `vsphere.machine-in-flight`
and is repeated once the task ends. A history or task list vCenter refuses,
or does not list within one bounded read, proves nothing and stops with
`vsphere.machine-history-unread`. Reading them needs System.View and
System.Read (every role but No Access) on the folder and template.

An apply that stopped in the creating phase leaves an owned VM without a disk
receipt, and one killed before it published evidence leaves only its intent.
A removal with no apply evidence observes from the intent: it finds the VM by
name, owner mark and creation block, and accepts it only when exactly one
completed creation of that name since the intent is this VM; another number
of completions, or one of another VM, reads the VM foreign. It reads that VM
as partial and takes it back: it proves the single creation event again,
seals the observed disk keys as the receipt in the configuration revision it
read them from, then removes the VM as above. A VM whose creation event
vCenter has already purged, so that no completion is listed, is never
adopted and never read foreign: observation and removal stop with
`vsphere.machine-creation-unrecorded`, whose exit is a review in vCenter,
then removing or renaming that VM. A refusal raised after an apply proved
the VM's identity, before any ready receipt was recorded, publishes the
evidence proved so far with it, so the attempt records the VM a later removal
reads; the disk receipt it publishes is the one it read live, never only the
recorded one. A refusal during a destroy names the destroy, never an apply.

Every vCenter task an operation waits for is bounded by the request's frozen
`budgets` (`vsphere.Budgets`): the creation, at most `tasks` others, each at
its own bound. A task still running at its bound is never cancelled: the
attempt ends unknown and the task is left to finish, a creation with
`vsphere.machine-in-flight`, so a later run waits for it and then adopts
the VM through the intent; a guarded change on a VM with a task still
queued or running refuses until it ends. Only a stop within the declared
`termination.graceSeconds` cancels the task, then waits for it to end at
most `cancelSeconds` from the stop; every vCenter request ends within its
30-second socket bound, so the stop ends within the grace, and a task still
running then leaves the attempt unknown. The run deadline is the budgets'
sum plus that grace (`Request.Bound`).

### Staged root VMDK reset

A staged destroy that keeps a vSphere Machine whose installation it takes
back blanks the Machine's root VMDK through the root disk reset
(`vsphere.RootResetImplementation`), named by the [root disk reset
contract](state-reconciliation.md). Only a Machine of this build's contract,
whose apply recorded a ready VM and VMDK receipt, is reset, and never a
Machine whose root was cloned from a template, which a blank VMDK cannot
replace. The VM must be off and free of snapshots and not retiring. The reset
runs in three guarded reconfigurations, each in the configuration revision
its proof was read from:

1. The `bootwright.rootReset` option is set to `<removal>/<step>:pending`
   once the live disks equal the recorded receipt. Nothing is destroyed
   before this mark is on the VM.
2. The root VMDK, only when its key and identity are the root entry of the
   receipt, is removed with its file destroyed, and a blank thin VMDK at
   the frozen root size is created in the same SCSI slot, in the same task,
   with the one file name the mark determines in the VM's own home folder:
   `root-<first 32 hex digits of SHA-256(<removal>/<step>)>.vmdk`
   (`vsphere.RootResetBacking`). Every data VMDK stays as recorded.
3. Once the old root VMDK is proved gone from its recorded file, the
   `bootwright.disks` receipt is resealed with the new root entry, the
   option becomes `<removal>/<step>`, the boot order names the new root
   first, and any `bootwright.bootISO` option is cleared.

A run stopped between any two resumes from the pending mark. A slot still
holding the recorded root is replaced. An empty slot gets a blank VMDK. A
slot holding the VMDK this reset created (the mark's file in the VM home, a
new identity, the frozen size, the selected datastore) is resealed, never
created again; any other VMDK there refuses, however fresh it looks. A
pending mark of another step, a retiring VM, a moved VM home or a root of
any other identity refuses. An old root whose file survives its destroying
reconfiguration refuses and names that file; the remedy is to delete it in
vCenter once no VM uses it and repeat the destroy. The reset reads completed
only under its own sealed mark, over the mark's file, with the VM off, the
data VMDKs unchanged, the previous root absent from its backing, and the
new boot order and cleared boot ISO marker read back.

A reset root is the Machine's own only through what the engine recorded,
never through the VM's own options, which anyone with the VM's advanced
configuration right can write. Once the reset reads completed, the staged
destroy records the Machine's evidence after it (the apply's evidence with
the new root entry and the mark) as a [root reset
record](state-reconciliation.md#root-reset) of the kept Machine block; a
repeat of the step observes the VM against that record. From then on
observation, an apply continuation, the Machine's ports, its dependents'
proofs and its removal read that record in place of the apply's receipt, so
the removal destroys, and after unregistering proves absent, exactly the
recorded root file. A VM whose `bootwright.disks` and `bootwright.rootReset`
claim a reset the engine did not record, sealed or pending, is a changed
disk.

## Identity and power operations

Substrate publishes the operations other domains use to act on a realized
Machine. An installation composes them through the argument-spec entry points
of each machine role, which the [adapter boundary](#adapter-boundary) names:
consumer roles include them by exactly those names, and ansible-core validates
their inputs before their first task. On the libvirt and bare-metal arms, power
and media operations go through the Machine's management controller over
Redfish, never through the hypervisor directly, so a consumer takes the same
path to a virtual and a physical server: read the power state and the inserted
media, insert and eject virtual media, set a one-time boot device, power on,
power off. On the KubeVirt and vSphere arms the same operations go through the
arm's own management API, behind the same entry points, and media is pushed
rather than fetched: the run that holds the image transfers it to where the
machine reads it, so no BMC fetches anything and no artifact server
publishes it. Each arm publishes the worst-case bound of every entry point and
the share of a boot budget one node's boot takes, as constants its consumers
sum. A power read reads the system
alone and never looks for media; a media read discovers the device first. Both
run through a module that cannot drive the machine. A poll treats a failed read
as not yet at the state it waits for, so one failure spends one attempt rather
than ending the poll. A power request is not evidence; every operation polls the resource
to its expected state within a bounded window and reports unknown when it does
not arrive. A boot selection is read back like any other effect. A power
request or boot selection lost in transport is sent again only from that
poll, after a read that answered shows the state not yet reached, and at most
three sends in all: a reset only when its request never reached the BMC (its
connection failed before the request was handed over), because a reset that
may have arrived must not be repeated, and a boot selection whatever the loss,
because it sets the same values again. An answer, a certificate failure and a
failure that is not transport loss send nothing more. The resends fall within
the poll's own window. Physical write proofs have their own allowance. A read that
cannot reach a resource the BMC reports, or that receives a body which
is not a Redfish resource, fails rather than answering empty, and the target
proof reports what it could not read as unobserved, which proves nothing; a
BMC that offers no virtual media reports none, and inserting into it
refuses. A media observation distinguishes occupancy from the image name.
The device's `Inserted` decides occupancy. A device that reports it null or
omits it is read by its `ConnectedVia`: `NotConnected` with no image named
is empty, and `URI`, `Applet` or `Oem` is occupied; a `NotConnected` device
that names an image is an unreadable insertion state and refuses
(`test_insertion_is_read_from_inserted_then_from_the_connection`).
An occupied device without an image name cannot prove absence or ownership,
and an unreadable insertion state refuses. A partial NIC or virtual-media
collection cannot prove identity or absence.

The per-arm port budgets live in `internal/substrate/machine_bounds.go`.
Physical virtual-media discovery admits at most four distinct managers and
eight distinct device candidates; an inventory over either bound refuses
without reporting media absent. Hardware inspection admits at most 64
interface members and otherwise reports an incomplete inventory without
reading a partial set. The physical pre-boot read budget is therefore 33
minutes at the per-request timeout. `BaremetalFirmwareBound`, 74 minutes 30
seconds, bounds a pre-boot that carries an `enforce`
[firmware block](#physical-firmware): that read budget for the repeated target
proof; the 22 minutes 30 seconds before the power-on, after which the step
refuses to power on, which are 27 requests outside polls, the 1 minute 30
seconds the boot-selection poll stops at and the 2 minutes 30 seconds each of
three PATCH task polls stops at; then the power-on, the `ForceOff` and the
final proof's four reads, the 2 minutes 30 seconds each of the `On` and `Off`
polls stops at, and the 11 minutes the settings poll stops at. An
installation's media margin and a cluster node's boot share add it for such a
Machine. The physical boot and cleanup budgets also reserve time for
a fresh target proof before each Redfish write. Each such proof has a
30-second read budget. A missing or slow proof refuses the write. The overall
boot phase budget can still expire, leaving the attempt unknown.

Each call's worst case follows from the Redfish client's fixed bounds, and a
consumer's run [deadline](architecture.md#the-adapter-result-protocol) allows
every call it makes that bound: every pause the call's polls may take, and
every request outside those polls at its full timeout, 5 minutes for an attach
and 30 seconds for any other. The bounds are `ControllerPowerReadBound`, `ControllerMediaReadBound`,
`ControllerInsertBound`, `ControllerEjectBound`, `ControllerBootSelectionBound`
and `ControllerPowerBound` in `internal/substrate/redfish.go`, held by
`TestTheControllerBoundsAreTheirDerivedFigures`. A media read is
the four requests the pinned emulator takes to report its power and find its
device. An insert is the certificate import, the release of any other media
before its first attach, three attaches with their polls and the release and
pause between each two, and the security service a private delivery reads. A
power operation polls 60 times. A BMC that needs
more requests to find its device takes longer, and one whose polled reads also
run to their timeout can take up to the second bound the client documents; a
run that reaches its deadline then leaves its attempt unknown.

Booting a machine from inserted media is one operation, `boot_media`, rather
than a fixed sequence every consumer repeats, because how a boot is selected is
the substrate's own answer. Its consumer says whether the installer ends by
powering the machine off, rather than by rebooting into what it wrote. A
physical BMC consumes a one-time override and forgets it, so the
bare-metal arm sets one from the media, requires positive `Once` read-back
before powering the machine on, and the machine returns to its disk by itself; it never powers an operator-owned
machine off. An emulated BMC has no one-time override: selecting a
device rewrites the domain's persistent boot order, which then survives every
reboot. The libvirt arm therefore powers its own machine off first, which
narrows the window in which it was started after the pre-boot proof, selects
the media, and powers the machine on. For an installer that reboots, a blank
root disk boots the inserted media and a written disk boots itself, whatever
the device's insert and eject history: an eject leaves the disk the only
bootable device and an insert gives the new media no boot entry, so the arm
writes the [boot order](#machine-realization) the domain declares again before
every such boot, selecting the media, which gives it an entry, and then the
disk, whose read-back is the postcondition that the disk boots first and keeps
the media after it. Booting the installed
disk is the operation `boot_disk`, which a consumer runs only once the
installer has proved it ran: on either arm it selects the disk, and it powers
the machine on only when its consumer asks. The
[managed-OS installation](managed-os.md#installation) boots the media for an
installer that powers off and, once it has, ejects the media and boots the
disk. The [cluster installation](openshift-clusters.md#installation) boots the
media for an installer that reboots, and points each node at its disk when it
releases the media.

Machine power commands, admitted operator utilities
([project](project.md#design-priorities-and-non-goals)), consume exactly these
operations. `machine start`, `machine stop`, `machine restart` and
`machine media eject` freeze one request naming the Machine's arm, its management endpoint and the declaration
whose credential answers it, then cross the same adapter boundary a lifecycle block does, under
the context's shared lock. They register no operation and publish no ownership, because a power
state is not desired state. On the libvirt and bare-metal arms, where the
endpoint comes from is the only difference: a Machine that authors
`hardware.bmc` is reached at that address from the controller, and
a Machine whose provider emulates a BMC is reached at its allocated port from
the provider host, and only while the context owns the realization that BMC
belongs to. A pin is read from the apply behind the current operation: the
current apply, or, while a destroy is current, the apply it takes back, whose
record must be readable. Power refuses if the target differs from the identity
the apply this context holds proved. A Machine its substrate created is
removed when the current destroy proved its realization block gone, or when that destroy replaces a failed one and no longer names a block
its apply completed, since a replacement keeps only what is not proved gone: `machine stop`, `--force` included, reports it
`off` and unchanged with no `previous`, lending, binding and running nothing;
`machine start` and `machine restart` refuse `access.unavailable`, naming the
removal. An unfinished destroy must finish before apply can run. After a
completed destroy, the remedy names apply alone. The reading omits the
removed Machine ([D234](milestones/backlog.md#d234) (1)). On the KubeVirt and
vSphere arms a power command goes through the arm's `power` and `state_read` [entry points](#adapter-boundary), never a BMC.
`machine media eject` crosses `state_read` with media discovery and
`media_eject` instead of `power`, on every arm, and holds a Machine to its pin
and refuses as a power command does before its first media read.
[`machine media status`](cli.md#machine-media-status) uses the observation
path of `machine list --power-status` with media discovery enabled in
`state_read`.
A Machine on a bare-metal provider is held to its
[pin](#physical-machine-realization) first: the operation reads the identity
its BMC reports and refuses, before it sends any power request, a `UUID`
that differs other than in letter case or surrounding space, or a
`SerialNumber` that differs other than in surrounding space. A pinned value the
BMC no longer reports differs, and a value the proof recorded empty is not
compared. A Machine with no pin is proved by the full
[target proof](#physical-machine-realization) before any power request: a
complete inventory reporting exactly its declared MAC set; a Machine that
declares no MAC, or whose proof does not hold, refuses. A power command naming
the Environment's controller Machine refuses, and so does one whose BMC reports
the controller host's own `UUID` or one of its MAC addresses, read locally and
compared as a pin is, because no power command may stop the host that runs Bootwright.
A power command, `--force` and `--yes` included, also refuses
`controller.conflict` before any power request while another context of the
controller store holds what its run drives, read from the controller record
under the shared lock that run holds: a physical Machine drives, exclusively,
its BMC endpoint's `bmc:` key, a `bmc-mac:` key for each MAC it declares and,
once pinned, its pin's `bmc-system:` key; an emulated BMC drives its endpoint's
`bmc:` key shared, which only an exclusive holder refuses
([host reservations](infrastructure-services.md#host-reservations)). This
context's own claims never refuse it. A batch, after its confirmation, checks
every member in one hold and refuses whole, naming each held Machine, before
any power request (`TestAPowerBatchRefusesWholeWhenAnyMemberIsHeld`). The
diagnostic's object is the Machine, it names the holding context and its object but no key value, and its remedy
is to act on the machine through that context or destroy it first
(`TestAPowerCommandRefusesAServerAnotherContextReserves`).
The [CLI journey](cli.md#machine-power-operations) owns the rest.

Every BMC leg carries the trust its declaration sets. The
controller-to-BMC leg follows `bmc.tls.verification` and verifies against its
effective `bmc.tls.trustBundleRef` as [Machine BMC trust](api/machines.md#bmc) and
[client TLS trust](secrets.md#client-tls-trust) own them. A physical BMC whose certificate an
internal authority issued is therefore verified against that authority, and an
opt-out is endpoint-scoped, recorded in effective state and never a global
default. A certificate the declared trust refuses fails the operation at once,
as an answer rather than a BMC that did not answer. The emulated
BMC serves HTTPS; all consumers pin the provider's serving certificate.
Its private key is bound only for emulator apply. This does not expand the
authored physical `caBundle` contract to accept a non-CA serving leaf.

The BMC-to-artifact-server leg follows the realized target's frozen
`bmc.virtualMedia.tls` policy under the
[media transport trust](api/machines.md#media-transport-trust), which defines
the deciding verification setting. Under the `trust`
mode `importCertificate`, the default, the client imports a trust anchor and
enables that setting: the artifact server's serving leaf into a device
certificate collection, or the chain's terminal issuer into a qualified
discovered SecurityService. Under `established` the client imports no
trust. The explicit per-Machine `disableVerification` exception instead
proves verification off,
including for private media, with its weaker bootstrap provenance recorded.
It never changes BMC-management or controller-listener verification.

Configuration discovers and deduplicates every linked SecurityService,
bounded to four; which setting decides, the ETag preflight, the conditional
writes and the read-back are those of
[media transport trust](api/machines.md#media-transport-trust). A firmware HTTP
400 privilege MessageId is a privilege denial. Shared origin-scoped
[media reservations](infrastructure-services.md#host-reservations) serialize
physical-media consumers even when enabling is omitted.

The deciding state is reproved before returning for already attached media
and before each managed attach attempt. Successful enables remain enabled after
eject and destroy. Under
the disabling exception, `restoreVerificationAfterBoot` determines whether
cleanup enables it after proving media empty, including interrupted insertion;
false causes no cleanup enable. Manager restoration uses the same conditional
write/read-back path. Read and power entry points never configure verification.

These tests prove the manager-over-device decision and the disable proof
in-tree:
`test_private_delivery_accepts_the_manager_switch_with_a_false_readonly_device`,
`test_private_delivery_refuses_a_manager_that_does_not_verify`,
`test_private_import_cannot_bypass_a_manager_whose_verification_is_off`,
`test_import_uses_an_authoritative_manager_without_patching_the_device` and
`test_disable_verification_proves_authoritative_state_or_refuses_before_writing`
in the
[Redfish client tests](../ansible/collections/ansible_collections/bootwright/core/tests/unit/plugins/modules/test_redfish_boot.py);
a physical capture of the device flag stays
[B305](milestones/m1.md#b305)'s observation. Before the trust is set, a device presenting other
media is released and proved empty. The imported trust and the deciding setting
are each set once, before the first attach attempt and never inside its retry; under `importCertificate` decided by the device
flag, each retry first reads that flag and refuses before attaching when it
no longer reads `true`, as a controller that restarted between attempts may
(`test_an_import_retry_refuses_once_the_device_stopped_verifying`). Nothing
falls back from one mode to another: a
device that cannot import fails, naming the exceptions an operator may declare
instead. The consumer's eject, once the device is proved empty, settles what
the insert needed: it turns verification back on after `disableVerification`
unless the Machine declares otherwise, and deletes the imported certificate
after `importCertificate` when the Machine asks. Settling converges to that
target rather than undoing the attempt's own writes, so the eject after an
interrupted attempt settles what it left. The emulated arm uses the same
automatic verified trust policy, with
certificate removal after boot. It starts verification enabled because the
pinned emulator supplies no ETag for changing that property. A drifted false
setting therefore refuses automatic setup until the operator restores the
verified configuration; no unconditional write weakens the common contract.
The shared Redfish insert and eject task entry points translate the full port
request for both arms. Substrate wrappers publish their own result channels.

**SecurityService media trust.** A manager-discovered security service can
provide the qualified remote-HTTPS CA actions. Bootwright requires the full
serving certificate chain, one unambiguous service, enabled transfer
verification, a complete readable slot inventory and advertised action
parameter metadata. The published FileTransfer text-import operation selects
an unused slot without an authored slot ID; Bootwright never uses its
replacement operation. An existing different FileTransfer authority, unknown
inventory, changed slots or unsupported metadata refuses before a trust write.
After import the exact authority's SHA256 must read back in one FileTransfer
slot before media insertion. Eject removes only a slot proved to contain that
authority and verifies its absence; event-subscription slots are untouched.
The module returns the proved slot identity as bounded evidence. The account
needs the BMC's security-configuration privilege. HTTP 400 responses
whose registered message identifies a missing privilege remain privilege
refusals during import, deletion and verification restoration. No trust mode
falls back to another. The qualified wire contract of this variant is the public
[iBMC API description](https://www.xfusion.com/wp-content/uploads/2025/11/Server-V6-or-Later-iBMC-Redfish-API-Description-.pdf),
sections 2.2.46, 2.2.49 and 2.2.50; physical behavior remains
[B305](milestones/m1.md#b305)'s acceptance gate.

The identity operation proves what a machine holds without trusting the
network, and each substrate supplies the channel it has. Two exist.

**Guest agent**, for a libvirt Machine that authors no `os.install.hostKeyRef`. It reads a bounded guest file through the QEMU
guest agent over the hypervisor's channel, returning its bytes and nothing
else; a guest without the agent, or a file outside the allowed set, is unknown.
An unknown answer carries the agent's own refusal, bounded to one line, so a
channel that will never answer is told apart from one that has not answered yet
by reading the result rather than by waiting out the consumer's whole retry
budget.

The allowed set holds only files the installation itself wrote, beneath one
directory it owns. A confined guest agent cannot read the directory sshd keeps
its keys in, and the policy that would permit it reaches the private halves as
well, so the installation republishes the public key rather than the operation
reaching for it where it was generated. The allowed set is the channel's only
boundary: it is fixed in the adapter, never derived from a request, and every
addition is a deliberate widening of what the channel can ever read.

**Delivered key**, for a Machine with no out-of-band channel into it, which is
every physical server and every vSphere Machine, every KubeVirt
template-snapshot Machine, and a libvirt Machine that authors
`os.install.hostKeyRef`
([delivered identity](managed-os.md#delivered-identity-off-the-hypervisor));
any other KubeVirt Machine uses neither channel. The installation delivers the host
key the installed system will present, so the key is known before the machine
is ever contacted, and the operation reads the machine over SSH pinned to
exactly that key and to the fleet identity. The SSH connection also pins
`HostKeyAlgorithms` to the delivered key's type under the
[managed-OS installation rule](managed-os.md#installation). The order
establishes the proof: the key is declared in desired state and bound with the plan, the
installation writes it, and the read accepts no other key, so a machine
answering on the network can neither be substituted nor be trusted on first
sight. A reachable machine that presents a different key is not this
installation; an unreachable one has not answered yet. Each is unknown, and
neither is absence.

The channel a Machine uses is chosen once at target selection from its
substrate and its authored host key, and frozen with the request, so a consumer asks for the marker and the host key and never learns
which mechanism answered. A substrate that has neither channel must define its
own identity proof before its installation path is promoted. A consumer bounds
a read's wait by a retry count and delay and may add a deadline: the poll then
ends once no further read could start before it, and the read in flight ends
within its own timeout.

## Adapter boundary

Every substrate effect crosses the
[Go/Ansible boundary](architecture.md#go-and-ansible-responsibility-boundary)
through one fixed entrypoint per block family, implementation and operation,
under [the adapter result protocol](architecture.md#the-adapter-result-protocol)
and the [process](security.md#process-boundary) and
[Secret-material](security.md#sensitive-material) rules. The adapter invokes
`virsh`, `qemu-img`, `podman`, `systemctl` and `virtctl` with exact argument
vectors, or speaks Redfish or a KubeVirt host's Kubernetes API to exactly the
endpoint the frozen request or its lent kubeconfig names. Both placement
arms use the same roles, requests and evidence.

Each substrate's machine role also publishes eight entry points that
consumers compose by qualified role name and entry-point key, each validated
by the role's argument specification before its first task: `pre_boot`
proves the exact target immediately before destructive media is inserted
and, given a firmware declaration, applies or proves it
([physical firmware](#physical-firmware)), `boot_media` boots from inserted media, `boot_disk` boots the installed disk,
`identity_read` performs the identity read above, `state_read` reads the
power state and whether the media presented is the consumer's own, another
or none, `media_insert` presents an image, from the published address on a
fetching arm or the image file on a pushing one, `media_eject` takes it back
and settles what the insert needed, and `power` powers on, off or restarts.
A consumer reaches them through the substrate's one dispatcher by the frozen
arm, as [selection](#selection-and-refusal) states, and a
substrate supplies them or its installation path is not promoted. Because
they are named entry points of a role rather than free variables, the
binding is allowlisted and frozen: authored data can never select which of
them runs. An input is a value or the path of a material file, never secret
bytes, because the validation is not hidden from output and echoes a value it
refuses. A private image URL travels as the path of a mode-0600 file in the runner's
controller-local scratch, so argument validation never echoes its capability URL.
The state entry point returns normalized power and media classifications beside
the native observation its existing consumers use; an unreadable probe remains
unknown. A requested physical TPM proof accepts only an enabled TPM 2.0 in the
BMC's `TrustedModules` inventory and otherwise names `tpm-absent` before
any image is inserted. The TPM proof reads the system after any firmware step.

The fetching arms' `media_insert` entry points admit the boolean
`enable_verification` and pass it unchanged to the shared Redfish client. A
port omission supplies no setup authorization; installation consumers carry
the effective [Machine media policy](api/machines.md#media-transport-trust)
in their frozen request. Only insertion consumes this setup authorization;
eject uses its separate restoration policy.

The bare-metal entry points that reach the BMC also take the
path of its trust-bundle material, empty when it declares none.
The pre-boot port takes an optional `root_disk` proof with `serialNumber` and
exact `sizeBytes` for an [agent-installed physical root](openshift-clusters.md#selection).
The physical arm proves one matching whole Drive through the complete system
Storage inventory before media insertion; virtual arms refuse a nonempty proof.

The physical installation port requires the declared MAC set on
`media_insert`, `boot_media` and `boot_disk`. Each physical Redfish write follows only references within the selected
system or its shared controller resources. The write proves the current system against its stored identity pin when present or
against the complete declared MAC inventory when unpinned. Each media attach
attempt proves both the complete MAC inventory and the recorded identity when
present. Media insertion, optical boot and disk boot that powers on also
require a fresh Off observation.
The shutdown-to-disk continuation uses these same guards before checking
its saved guest installation marker. Online disk selection after an agent
installation requires identity proof and leaves power unchanged.

The result channel belongs to the consumer, so `pre_boot` leaves the refusal
its failed check makes in a fact of its own role, cleared before the proof and
once it holds, and the consumer names that refusal to its runner under the
[adapter result protocol](architecture.md#the-adapter-result-protocol) before
its run fails, a cluster under the node's position in its frozen request. The
operator then receives the installation's diagnostic under the code
[the stop catalog](cli/stops.md) lists for each reason, whose object is the
Machine, instead of the adapter's failure. The reasons each arm may refuse, the
object refused and the remedy are those of `PreBootRefusals` in
`internal/substrate/preboot.go`, held by
`TestEachPreBootRefusalNamesTheMachineWhatWasRefusedAndTheRemedy` and
`TestEachPreBootRefusalReasonKeepsItsCodeAndCertainty`; the libvirt arm refuses
only `machine-running`. A reason's code is `preboot.` and the reason, except
`firmware-setting-mismatch`, which is `preboot.firmware-mismatch`, and
`firmware-setting-not-applied`, which is `preboot.firmware-not-applied`. A remedy
that corrects the declaration names `bootwright destroy --context <context>`,
the corrected field, `bootwright context update --name <context> --input-dir
<directory>` and the plain apply. The KubeVirt `identity-mismatch` remedy
restores the Secret `spec.kubevirt.kubeconfigRef` names and continues with
`--authorize rebind=<Secret>`. A `firmware-setting-not-applied` remedy first
names `bootwright machine stop --context <context> --name <machine> --force`
when the machine was not proved off. Every remedy that continues names the exact command the
lifecycle hands the attempt, `bootwright apply --context <context>` with every
`--authorize` token its frozen plan consumes, and the plain apply when the
attempt carries none; the apply after a destroy plans anew and names its own. A read the
BMC did not answer names `target-unanswered` and remains unknown; the BMC's
bounded, sanitized cause in the retained output is the reason, rather than a
hardware mismatch.

A Redfish client speaks to one endpoint and follows no redirect, uses no
ambient proxy or credential, bounds every request and response, and treats a
request it issued as a request rather than an outcome. Firmware differs widely
in where virtual media lives, whether an update needs the resource's current
entity tag, and whether an insertion completes synchronously, so the client
discovers what a BMC offers and adapts to it, and records what it could
not determine as unknown rather than assuming the common case. That discovery
reads only the resources a BMC advertises and is never keyed on a vendor or
model name. The one
endpoint bounds every reference the BMC returns, whether a member, an
action target, an action's metadata, a task or a Location header: a reference
naming another scheme, host or port, or carrying user information, is refused
before any request is built, so it never receives the credential and nothing it
could answer is taken as evidence. The insert asks for exactly `Image`,
`Inserted` and the `TransferProtocolType` its URL's scheme names. A device's
echo matches when scheme, host without case, path and query are the requested
ones and it names no port or the requested one; a different port refuses. An
attach the BMC reports failed, or after which the device never presents
the image, fails naming the BMC-side causes (route and DNS to the image
host from the BMC network, trust of the artifact server's certificate, TLS) and
the artifact server unit's journal, which records each completed request
without its path.
