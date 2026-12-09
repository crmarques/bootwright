# OpenShift clusters

The container cluster domain owns the installation of an `OpenShiftCluster`, an
OpenShift or OKD cluster, from declared intent, and the evidence that it
completed. `spec.distribution.type` selects the distribution and the present
`spec.install` arm (`agent`, the only one) the installation method, and the
agent installation of OpenShift is the first implementation, the one this page
specifies
([implementation selection](architecture.md#implementation-selection)). The
[kind schema](api/openshift-clusters.md) owns `OpenShiftCluster`;
[substrates](substrates.md) own the Machines its nodes are bound to and the
management controllers they are booted through;
[infrastructure services](infrastructure-services.md#consumer-publication) own
the served root its boot media is published beneath; [Secrets](secrets.md) owns
the material it consumes.

One installation contract covers every substrate, as
[managed-OS installation](managed-os.md#installation) does. Each node's
[realized target](substrates.md#realized-target-fields) supplies its frozen
Machine facts. The installation hands the frozen arm to
the substrate's machine port dispatcher, which refuses an unknown arm before the
installation's first effect ([machine port](architecture.md#roles)).

## Selection and refusal

### Selection

**Supported shape.** An OpenShift cluster declaring an exact
`distribution.release.version`, installed by the `agent` method in `connected`
mode, whose nodes are Machines on a realized
substrate with `os.clusterInstalled`. Its endpoint slots resolve as
[endpoints](api/openshift-clusters.md#endpoints) states. Every other declaration
refuses before operation registration, in `apply --dry-run` as in `apply`, with one
diagnostic whose object is the cluster and which carries why it is refused and
the remedy: at admission as [the API](api/openshift-clusters.md) states, or
where this page states a rule beside its field, such as those listed under the
[refusal table](#refusal-table); otherwise as the refusal table states row by
row. A
multi-node cluster on `baremetal`, on `none` or with no declared platform is
accepted. A node whose realized target is physical installs through its
management controller under the trust its Machine declares, with the
[private delivery](#boot-media) rules below.
At [Machine admission](api/machines.md#os-lifecycle-and-substrate-invariants),
a physical agent node names its root in one of the forms of the
[root-disk rule](api/machines.md#root-disk): a WWN as `rootDisk.wwn`;
a serial number with exact `sizeBytes`; or `volumeRef` or `bootVolume`,
declared or defaulted, under verified BMC TLS ([D252](milestones/backlog.md#d252)).
A `hardware.rootDisk.hints.deviceName` refuses there, and each declared selector
must be valid. A libvirt or KubeVirt node declares no root disk: its root is `/dev/vda`,
derived; [vSphere machine realization](substrates.md#vsphere-machine-realization)
owns the presentation of a vSphere node's disk.

For a physical node using the default proof, the installation freezes each
authored WWN or serial-and-exact-size selector into its hardware proof. Immediately before media insertion, and
again after a firmware change, it reads the ComputerSystem's complete Storage
inventory over verified BMC TLS. A direct drive proof excludes absent bays,
requires readable presence, and refuses a logical layout. The selected drive
reports Enabled and no hot-spare assignment. Missing, unreadable, paginated,
oversized or ambiguous inventory refuses before insertion as the
[pre-boot refusal](substrates.md#adapter-boundary) `hardware-mismatch`. A serial must be
unique even if another drive with that serial reports a different size, and the
selected Drive's exact `CapacityBytes` must match. A WWN must match one
durable NAA identifier on a SAS or SATA Drive. The authored WWN must be the
installer-visible identity confirmed for that hardware. If the Machine declares
both selectors, they must agree on the same drive. The agent receives the WWN
or serial hint as declared. It provides no exact-size predicate. The
[controller-to-installer race](state-reconciliation.md#physical-disk-safety)
and real-hardware qualification remain.

A physical node may instead use a [logical-volume root](api/machines.md#existing-logical-root-volumes).
The media block waits for that Machine's proof and binds the native WWN hint
and its retained media receipt to the proved volume. A replay or installation
whose current proof differs from that receipt refuses before boot. The native
agent has no exact-capacity predicate; the BMC comparison and the existing
controller-to-installer race still require real-controller qualification.

A physical node whose BMC cannot prove the OS-visible disk may opt in to
[Linux root preflight](#linux-root-preflight).

An emulated BMC's verified image fetch follows the
[boot-media trust rule](#boot-media-trust). The placement, install-profile and physical-node refusals
and the root-device refusals name the bound Machine in the remediation the
refusal carries, because it is what the operator changes. A node whose
[realized target](substrates.md#realized-target-fields) does not derive, other
than on an unrealized substrate, refuses with the substrate's own reason and
remedy, which name the object to change. Node `labels` and `taints` reach no
installer input, because the agent installer has none for them; the
installation applies them once it completes ([node placement](#node-placement)).

The following admitted fields are preserved in effective state and never change
an agent-install plan; each is inert or refuses at plan, as its row states:

| Field | Meaning for the agent installer |
| --- | --- |
| `spec.distribution.release.channel` | Informational, including a channel derived from the version; release selection uses the exact version or image. |
| `spec.install.endpoints.*.dnsName` | Inert; the installer derives every endpoint name from the cluster name and zone. Only `api-int`'s `dnsName` is read: admission refuses an API named certificate that carries it. |
| `spec.install.endpoints.*.port` | Refused at plan when authored with a value other than the native endpoint port the installer uses. |
| `spec.install.endpoints.*.scheme` | Refused at plan when authored with a value other than the native endpoint protocol the installer uses. |
| `spec.install.endpoints.*.prefixLength` | Refused at plan when authored; no installer input consumes it. |
| `spec.install.endpoints.*.interfaceNetworks` | Refused at plan when authored non-empty; no installer input consumes it. |

Each authored field of this table except `channel` and the four endpoint
fields refused above makes `validate` and `apply` report an
`api.deferred` warning at its path, so an operator learns that it changes
nothing. An authored endpoint `port`, `scheme`, `prefixLength` or
`interfaceNetworks` that the installer does not use refuses at planning, naming
the field, because the installation would not follow the declaration; the
[refusal table](#refusal-table) holds one row for each.

A multi-node cluster's platform follows who answers its endpoints: on
`baremetal` the installer owns all three as virtual IPs its own VIP holders
answer, and on `none` an external or load-balancer address answers each, as
the [platform union](api/openshift-clusters.md#platform-union-and-derivation)
states.


Each [refusal-table](#refusal-table) row is one refusal of both blocks' capabilities, and
`TestOpenShiftClusterRefusalTableMatchesUnsupported` holds their `Unsupported`
to it. Its reason and remedy are the diagnostic's message and remediation, in
which `<cluster>` is the refused cluster, `<machine>` the Machine of the node
refused, `<provider>` and `<provider host>` that Machine's provider and the
Machine the provider runs on, and `<server>` and `<server host>` the selected
artifact server and its placement Machine. `<remedy>` replaces a
`/dev/disk/by-id/wwn-0x` root path with the `wwn` it names, and otherwise
removes the path and names every root form. The four endpoint rows name the
first refused endpoint `<slot>` in `api`, `api-int`, `ingress` order and its
native `<port>`, are checked only once no other row refuses the cluster, and
their diagnostic carries the refused field's path.

### Implementations

The [agent capability identities](../internal/containercluster/agentinstall/catalog.go)
realize media creation and cluster installation. Two blocks are planned for
every selected `OpenShiftCluster`, and both belong to the
[`clusters` stage](state-reconciliation.md#stages-and-the-pause-boundary).

### Refusal table


| Refusal | Path | Reason | Remedy |
| --- | --- | --- | --- |
| An agent OVN section | a node's composed `ovn` or `ovs-db` | `agent network configuration of <machine> contains an ovn or ovs-db section` | `declare OVN bridges through OpenShiftCluster secondaryNetworks` |
| An agent bridge interface | a node's bridge interface | `agent network configuration of <machine> contains an unqualified bridge interface <interface>` | `declare bridges through OpenShiftCluster secondaryNetworks` |
| An agent reserved interface | a node interface named `br-int` | `agent network configuration of <machine> uses reserved interface br-int` | `choose an interface name not reserved by OVN-Kubernetes` |
| An agent install interface off the default route | a node's install address and default route select different interfaces | `installation address of <machine> is not on its default-route interface` | `assign the installation address to the interface carrying its default route` |
| Ambiguous agent default-route interfaces | same-family default routes select different interfaces, regardless of metric or table | `installation address of <machine> has default routes on multiple interfaces` | `use one default-route interface for the installation address family` |
| A boot-image server off the controller | selected artifact server’s `spec.machineRef` differs from the controller Machine | `a cluster's boot image is built on the controller, so the server it is published through is placed there` | `set spec.machineRef on <server> to the controller Machine` |
| An OKD cluster | `spec.distribution.type: okd` | `this executable installs no OKD cluster` | `correct <cluster>` |
| A release pinned by image alone | `spec.distribution.release` without `version` | `a cluster pinned to a release image alone names no version for its installer to match` | `correct <cluster>` |
| A managed Registry mirror outside the image mirror | `spec.install.registries.mirror.registryRef` names a managed Registry while the Environment names no `spec.mirror.registry` | `a managed Registry is a cluster's mirror only as the Environment's image mirror, whose host copies the release` | `select an external Registry on <cluster>, or name <registry> in spec.mirror.registry.registryRef on the Environment` |
| A release image outside the release repository under a managed image mirror | `spec.distribution.release.image` outside `quay.io/openshift-release-dev/ocp-release` while the image mirror is a managed Registry | `the image mirror's host copies a release only from quay.io/openshift-release-dev/ocp-release` | `pin spec.distribution.release.image on <cluster> in quay.io/openshift-release-dev/ocp-release, or remove it` |
| A release image by another tag under a managed image mirror | that image naming a tag other than `<version>-x86_64`, or no digest and no tag, while the image mirror is a managed Registry | `the image mirror's host copies a release by its digest or by its version's x86_64 tag alone` | `pin spec.distribution.release.image on <cluster> by digest with no other tag, or remove it` |
| A disconnected cluster | `spec.install.mode: disconnected` | `this executable installs no disconnected cluster` | `correct <cluster>` |
| Serving certificates | `spec.install.servingCertificates` | `this executable does not install install.servingCertificates` | `correct <cluster>` |
| An endpoint port the installer does not serve | `spec.install.endpoints.<slot>.port` other than 6443 for `api` and `api-int`, or 443 for `ingress` | `the agent installer serves endpoint <slot> on port <port> and has no input for another` | `remove spec.install.endpoints.<slot>.port from <cluster>, or set it to <port>` |
| An endpoint scheme the installer does not serve | `spec.install.endpoints.<slot>.scheme` other than `https` | `the agent installer serves endpoint <slot> over https and has no input for another protocol` | `remove spec.install.endpoints.<slot>.scheme from <cluster>, or set it to https` |
| An endpoint prefix length | `spec.install.endpoints.<slot>.prefixLength` | `no agent installer input consumes endpoint <slot>'s prefixLength` | `remove spec.install.endpoints.<slot>.prefixLength from <cluster>` |
| Endpoint interface networks | a non-empty `spec.install.endpoints.<slot>.interfaceNetworks` | `no agent installer input consumes endpoint <slot>'s interfaceNetworks` | `remove spec.install.endpoints.<slot>.interfaceNetworks from <cluster>, or leave it empty` |
| Several nodes on another platform | `spec.install.platform.vsphere` or `external` with more than one of `spec.nodes` | `this executable installs no multi-node cluster on the declared platform` | `correct <cluster>` |
| A node with an install profile | `spec.os.install` on a node's Machine | `a declared node selects an install profile, so two installations would write its disk` | `declare spec.os.clusterInstalled on <machine> instead of spec.os.install, or drop it from <cluster>` |
| A node on a standalone-only substrate | a node binds a Machine on a substrate without a cluster implementation | `node <node> (<machine>) uses a substrate without cluster installation support` | `select a Machine on a substrate qualified for cluster installation, or remove <cluster> from the Environment` |
| A node whose emulated BMC port does not allocate | a virtual node whose provider's `spec.libvirt.bmcEmulation.port` plus the node's position among that provider's Machines is past 65535 | `node <node> (<machine>): the Machine's emulated BMC port does not allocate` | `correct spec.libvirt.bmcEmulation.port on <provider>` |
| A node's provider with no emulated BMC credential | a virtual node whose provider declares no `spec.libvirt.bmcEmulation.auth.credentialsRef` | `node <node> (<machine>): the provider declares no emulated BMC credential` | `set spec.libvirt.bmcEmulation.auth.credentialsRef on <provider>` |
| A physical node with an HTTP BMC | a physical node's BMC uses HTTP | `a physical node's private boot image requires an HTTPS management controller` | `set spec.hardware.bmc.address on <machine> to an HTTPS ComputerSystem endpoint` |
| A physical node with unverified BMC TLS | a physical node disables BMC TLS verification | `a physical node's private boot image requires a BMC connection that verifies its certificate` | `remove tls.verification: none from spec.hardware.bmc on <machine> and declare its trust bundle when needed` |
| A physical node without a stable root selector | a physical node names its root in none of the forms of the [root-disk rule](api/machines.md#root-disk), declares a malformed selector, or a `volumeRef` or `bootVolume` beside another root-disk field | `a physical agent installation requires a stable root selector: a wwn, serialNumber with exact sizeBytes, or a volumeRef or bootVolume logical volume` | `set spec.hardware.rootDisk.wwn on <machine> to the disk's WWN, 0x and 16 or 32 lowercase hexadecimal digits, or its serialNumber and sizeBytes to the disk's serial number and exact capacity, or its volumeRef to an existing logical volume, or remove every root-disk field to default to bootVolume` |
| A physical node's root named by a device path | any `hardware.rootDisk.hints.deviceName` on a physical node | `a bare-metal Machine an installer writes names its root WWN as spec.hardware.rootDisk.wwn, never by spec.hardware.rootDisk.hints.deviceName` | `<remedy>` |
| A root device size the frozen input cannot carry | a node whose `minSizeGigabytes` exceeds 9007199254740991, the largest integer the frozen input carries exactly, at `spec.hardware.rootDisk.hints` on its Machine | `a node's minSizeGigabytes is larger than the frozen installer input carries exactly` | `declare spec.hardware.rootDisk.hints.minSizeGigabytes on <machine> as at most 9007199254740991` |

The following items own these refusals.

- [B723](milestones/m3.md#b723) lifts the serving-certificate row.
- [B69](milestones/m3.md#b69) lifts the disconnected-cluster row.
- [B733](milestones/m9.md#b733) lifts the unqualified cluster substrate row for a node
  on a vSphere provider and the multi-node `vsphere` platform row.
- [B748](milestones/m8.md#b748) lifts the OKD row.

Each other row stays until an item names it.

Among the refusals stated beside their rule, at admission unless named
otherwise, and absent from the table:

- A cluster mixing KubeVirt nodes with nodes of another arm
  ([nodes on KubeVirt and vSphere](#nodes-on-kubevirt-and-vsphere)).
- A push-only cluster's `agent.redfishVirtualMedia`
  ([pushed delivery](#boot-media)).
- A port-qualified proxy bypass ([installation proxy](#installation-features)).
- A time server address outside the `host` rule, when the installer inputs are
  frozen ([install-time manifests](#install-time-manifests)).

### Boot-media trust

A physical node's BMC imports the artifact server's certificate under
`importCertificate`, its default, and the installation carries that trust
through the cluster role exactly as the managed-OS installation does: the
BMC leg's bundle to the pre-boot, boot and disk-boot entry points, and
the virtual-media trust, the server's certificate part, private delivery and
the restore and removal settings to the insert and the eject. Because the image
is private, a physical node whose BMC leg is `http` or does not verify refuses
before registration. Media trust is verified and configured by default; the one
[unverified-fetch exception](infrastructure-services.md#private-consumer-publication)
is that contract's. The [media transport trust rule](api/machines.md#media-transport-trust)
owns the trust default and the deciding verification setting; a physical node's
insert stops wherever that rule stops insertion.

Every emulated BMC freezes automatic verified media trust with certificate
removal after boot, independent of artifact-server placement. Its insert and
eject use the same Redfish adapter and verification implementation as physical
BMCs. Media sensitivity follows the image's contents on every substrate.

### Cluster size

A cluster's size is bounded by no deadline
([D235](milestones/backlog.md#d235) (3)): a cluster of any node count its
providers support plans, and its installation [deadline](#installation-budgets) is
derived from that count and its arms' published bounds. Its nodes' per-node
work runs at a fan-out frozen per provider kind, four nodes at a time behind
emulated BMCs and on KubeVirt Machines and sixteen behind physical ones, and a
cluster takes the smallest fan-out among its nodes. Each round adds its arm's
boot allowance to the boot budget and its round margin to the deadline: 600
seconds and 11 minutes behind emulated BMCs, the physical arm's published
allowance and margin including write proofs, and the KubeVirt arm's 2,400 seconds and 1,020
seconds. Each round that boots a node whose Machine declares `enforce`
[firmware](substrates.md#physical-firmware) adds that arm's firmware bound to
the boot budget, at most one per round. The runner holds the installation's
run to exactly the deadline its request states, which no shared ceiling cuts
short, so a 29-node emulated cluster installs under 6 hours 18 minutes and a
9-node KubeVirt cluster under 6 hours 21 minutes. The plan's
[Machine bound](contexts.md#storage-locking-and-publication) and the per-arm
call bounds still apply.

The agent installer starts installing only when every declared host has
registered and passed its validations, so one node that never comes up holds
the whole cluster: the boot fails naming a node whose image never reached the
network, the stall diagnosis names one that never registered, and the cluster
never starts with fewer nodes than it declares. Repairing the node and
repeating the apply boots only the nodes not already running this cluster's
image; dropping the node is a changed input, so the operation is destroyed and
applied again.

### Nodes on KubeVirt and vSphere

A cluster whose nodes are all Machines on KubeVirt providers, whether each
names its host through `kubeconfigRef` or `hostClusterRef`, or all Machines on
one vSphere provider, is a shape the product admits. Its nodes take pushed delivery, so the [boot media](#boot-media)
is built and not published, and the [installation](#installation) boots, reads
and releases each node through its arm's entry points. A cluster mixing such
nodes with nodes of another arm refuses at admission
(`TestKubeVirtClusterRefusesFetchSelectionAndMixedArms`). Libvirt and physical
nodes may share a cluster: both take fetched delivery, and a cluster whose nodes
are on more than one arm type declares its platform, which is derived only when
every node is on one arm type
([platform union](api/openshift-clusters.md#platform-union-and-derivation)).

Platform. Each arm's derivation, and the segment rule of a KubeVirt cluster
that authors `baremetal`, are in the
[platform union](api/openshift-clusters.md#platform-union-and-derivation). The
installer's keepalived holds the VIPs on the nodes' shared layer 2
([endpoints](api/openshift-clusters.md#endpoints)), which a
`Localnet` network with `ipam.mode: Disabled` permits by filtering by MAC alone;
a bridge NetworkAttachmentDefinition needs `macspoofchk` off
([evidence](../.agents/knowledge/kubevirt-agent-node-boot.md)).

The port is lent and pinned per node. The installation lends each node's
controller credential by the parts its arm's `ControllerCredential` fact names,
for KubeVirt the provider's kubeconfig as the port's `user` file and no password
or trust bundle, and for a node on a host this context builds the kubeconfig
the [arm's lend](substrates.md#kubevirt-machine-realization) mints once per
host namespace for the run's whole deadline; the request freezes that host as
the node's `controller.hostCluster` (the request's `installRequestVersion` constant) and names
the host installation's `kubeconfig` as its produced input, and a node whose arm's port is pinned (`PortPinned`) carries,
under its position, the cluster and VirtualMachine identity its Machine's
block recorded in the original apply, to every entry point every operation of
this block calls: pre-boot, insert, boot, the state reads, eject and disk boot,
in an apply, a removal and an observation alike. An apply that finds no such
record for a pinned node refuses before the adapter runs, and an entry point
handed none refuses `identity-mismatch` with nothing changed
([KubeVirt machine realization](substrates.md#kubevirt-machine-realization)).
The install request freezes the controller client the port runs, `virtctl` as
the Environment's controller stage installs it, and the attempt locates it
there.

Pushed boot, release and removal. A pushed node is handed the image file in
the work area, the controller's `virtctl` and the media identity the install
request froze, the media block's request digest, so no link is minted, proved,
retired or swept for it, and the boot requires that file in place. It presents
this cluster's own image when its port reports the media volume its machine
presents as that Machine's own, by the arm's ownership proof, carrying that
identity; any other volume is foreign. Its release removes the media volume and
deletes the upload DataVolume; the claim that held the image stays bound under
`kubernetes.io/pvc-protection` until the instance next stops, because the
running instance still mounts it, and no node is restarted to release it
([security](security.md#network-remote-systems-and-privilege)). Its disk boot
makes no request, the installed disk being first in its persistent boot order.
The installation's inverse ejects the same way, and each Machine's own removal,
which the plan orders after it and gates on the instance being absent, proves
the VirtualMachine, every DataVolume and every claim absent, so the cluster's
removal composes the arm's removal proof. Installer VIPs on a KubeVirt
attachment follow the [installation checks](#installation).

Not yet met: a node on a vSphere provider lacks cluster installation support,
and a multi-node `vsphere` cluster refuses as several nodes on
another platform; tracked as [B733](milestones/m9.md#b733).


## Linux root preflight

This per-Machine opt-in applies to physical Agent nodes whose storage is
stable across a temporary Linux boot and the native installer boot. It uses
the cluster's controller-local private HTTPS media listener and the Machine's
verified HTTPS Redfish connection. The controller always verifies the media
listener. The BMC verifies the listener using existing or imported trust
unless the Machine declares the [unverified media exception](api/machines.md#media-transport-trust).
The exception applies to both the RAM inventory ISO and the Agent ISO.
It weakens bootstrap provenance without changing the required disk and
Machine proofs or the `data-loss` authorization.

Import the qualified RHEL boot ISO with `bootwright catalog media add`, and
declare its `local-media:` entry and publisher SHA-256 on a `MachineImage`.
On each opted-in Machine, declare the preflight image and record the exact
Linux-visible WWN, serial number and byte capacity. To learn them, declare the
image alone, run `bootwright machine discover --name <machine>` before the
cluster's first apply, and copy the three fields `bootwright machine inventory`
offers ([Agent node inventory](managed-os.md#agent-node-inventory)).

```yaml
rootDisk:
  wwn: "0x5000000000000001"
  serialNumber: "EXAMPLE-OS"
  sizeBytes: 128849018880
  linuxPreflight:
    imageRef: inventory-rhel
```

`data-loss` authorizes the physical installation. The apply's own preflight supplies the fresh proof.
After building the Agent ISO, Bootwright boots a read-only RAM worker through
the BMC, verifies the original Machine UUID and full physical MAC set, and
reads the local block devices. The report must show precisely one supported
whole disk, fixed and writable, with the frozen WWN, serial and byte capacity.
Additional whole disks, unsupported block devices and multipath refuse. The
controller powers off only its owned inventory boot, ejects and retires the
private media, and seals a receipt for the original apply. It waits for every
opted-in node before Agent boot starts and verifies the live BMC host identity
and off state before each new insert. Root Storage inventory from Redfish
is unnecessary for this route.

A new Agent handoff can start for one hour following the controller's durable
RAM boot preparation: each node's preflight declares a
[proof window](state-reconciliation.md#proof-windows) that names its
cluster's installation and freezes that hour as
`diskdiscovery.AgentProofLifetimeSeconds` in its request. The preflights of one
cluster form the installation's group, so the installation's BMC media keys are
held from the first preflight's start until the installation settles, and no
other installation on the same BMC slips into that hour; clusters that share no
BMC run their preflights and installations together. Before its first handoff
the installation requires every node's receipt to stay valid for at least the
frozen boot budget (`budgets.bootSeconds`), the phase in which every node is
handed its media, so no receipt expires after another node received the
image; a receipt that started after the controller's current time (a clock
stepped back) counts as expired. The controller checks this before the
`prepared` record and the adapter checks it again before its own first
handoff, naming the node as the `preflight-expired` refusal. A window shorter
than the boot budget can never hand off and refuses as
`openshift.machine-proof-missing`. An installation that finds
a node's receipt expired before it handed media to any node ends its attempt
with no effect, and the apply runs the expired preflights again and then the
installation, at most twice in one apply; a third expiry stops with
`lifecycle.proof-window-exhausted`, and another apply renews them again with no
destroy. A candidate receipt from a different apply or an invalid receipt
prevents a new handoff. A retry may continue waiting for a node with a durable Agent boot mark
that is still running from this installation's owned media. A marked node
that stopped requires recovery because storage writes may have started. Existing scoped recovery enforces its custody
rules. Review `bootwright destroy --dry-run --from-stage clusters --clusters
<cluster> --context <context>` before taking back a pre-handoff failure.
If media may already have been handed to a node, follow the recovery scope
the refusal names. A new apply after recovery runs a fresh preflight for each
affected node. Inspect and explicitly update the declared identity when a
disk is replaced.

The stock Agent ISO receives the WWN as a native hint. Its Linux kernel
enumerates the devices again, and its installer opens its selected device
and controls preparatory disk cleanup. The RAM proof covers the earlier
inventory and the installer receives no locked descriptor. The operator
must hold disk attachment, RAID configuration and firmware stable and
qualify the exact inventory ISO, hardware and OpenShift release together
before provisioning. Confirm in both boots that the same single disk is
eligible, the Agent sees and honors the WWN, and a mismatch or extra disk
refuses before handoff. Compare the Agent's `ID_WWN_WITH_EXTENSION` when
udev provides that value. [Red Hat Agent root device
hints](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/installing_an_on-premise_cluster_with_the_agent-based_installer/index#root-device-hints_preparing-to-install-with-agent-based-installer)

## Installer inputs

Planning derives the complete installer input set from effective state alone,
and freezes its canonical bytes with the plan, so the plan digest covers
exactly the cluster this operation would install, except a logical-volume
root's `wwn`, the one value bound at run time, from the Machine proof the
frozen binding names ([hint projection](#root-device-hint-projection)).

`install-config.yaml` carries the base domain from
[the container-cluster zone](api/environment.md#domains), the cluster name, the
control-plane and compute replica counts the node roster implies, the
[networking](api/openshift-clusters.md#networking) the graph resolves, the
platform the API derived, the installation proxy choice, and the additional
trust bundles the cluster selects. `agent-config.yaml` carries the rendezvous
address — the install address of the first `controlPlane` node in node-name order — and one
host record per node: its declared node name, its installer role, every NIC the
realized target reports by name and hardware address, its root-device hints as
the [hint projection](#root-device-hint-projection) maps them, and the
node's own network configuration with its install address applied and the name
servers it selects as its resolvers. The selected NTP servers become additional
time sources (`additionalNTPSources`), the booted installer's only ones,
which its host checks use. Under the Environment's
[image mirror](api/environment.md#image-mirror), the nodes then keep those
servers alone: the install also writes one chrony MachineConfig per pool
([install-time manifests](#install-time-manifests)), and without the mirror
the operating system's default pool stays beside them. Each selected name or time server is written as a managed
server's endpoint address or as an external server's declared `address`. The
installation accepts a time source that answers, from an upstream source or
from its own clock ([time service readiness](infrastructure-services.md#managed-network-services)),
and requires no synchronized time of it.

### Root-device hint projection

Each admitted root-device hint reaches a host record's `rootDeviceHints` as
follows; a logical-volume root adds its hint once the media block has the Machine proof.

| Machine hint | `rootDeviceHints` key |
| --- | --- |
| a libvirt or KubeVirt node's derived root, `/dev/vda` | `deviceName` |
| `hardware.rootDisk.wwn`, `serialNumber`, `hints.hctl` | the same name |
| `hardware.rootDisk.hints.model`, `vendor` | the same name |
| `hardware.rootDisk.hints.minSizeGigabytes`, `rotational` | the same name, as an integer and a boolean |
| `hardware.rootDisk.sizeBytes` | not carried; the [pre-boot serial proof](#selection) compares it |
| `hardware.rootDisk.volumeRef`, `bootVolume` | not carried at planning; the media block writes the proved volume's NAA identifier as the only key, `wwn` |

The attempt writes `install-config.yaml`, with the bound material substituted,
and `agent-config.yaml` in JSON's syntax, which is YAML whose every string is
quoted, because the installer's YAML reader reads a plain `1e3`, `0o17` or
`0987654321` as a number and a plain `y` or `n` as a boolean, and passes the
installer different text, such as the name `1000` for a cluster named `1e3`.
Every character outside printable ASCII is escaped, a code point above U+FFFF
as the YAML escape `\UXXXXXXXX` rather than JSON's surrogate pair, because that
reader refuses a raw DEL or C1 control and any surrogate escape. Every value
therefore reaches the installer with the type and the text the request froze or
the bound material holds.

One value is derived rather than authored, because the agent installer refuses
the alternative: a single-node cluster renders `platform: none` whatever
platform the API derived, since the installer accepts no bare-metal or vSphere
platform for one control-plane node and no compute nodes. A multi-node
`baremetal` cluster renders its `api` address as `apiVIPs` and its `ingress`
address as `ingressVIPs`; no installer input names a load-balancer type, and an
external load balancer is modelled only as platform `none`
([evidence](../.agents/knowledge/openshift-agent-vips-and-platforms.md)). A
multi-node `none` cluster renders no virtual IP.

On `vsphere`, `platform.vsphere` carries `apiVIPs` and `ingressVIPs` from the
slots. When the cluster declares
[in-cluster vCenter credentials](api/openshift-clusters.md#platform-union-and-derivation),
it also carries `vcenters` and `failureDomains` from its nodes' provider: each
vCenter with `server`, its `port` when declared, `datacenters`, and `user` and
`password` frozen empty and substituted by the attempt like the pull secret;
each failure domain the nodes use with `name`, `region`, `zone`, `server` and a
`topology` of `datacenter`, `computeCluster`, `networks`, `datastore`, `folder`
and, when declared, `resourcePool`. Without them neither is written, and the
installer's own placeholders leave the cluster without vSphere integration,
which configuring later is day-2 and outside this product. `nodeNetworking`
reaches no input, because the agent installer forwards only the VIPs, vCenters
and failure domains of a `vsphere` platform.

Not yet met: no input carries `platform.vsphere`; tracked as
[B733](milestones/m9.md#b733).

The frozen inputs carry no secret value. The pull secret, the cluster SSH
public key and each additional trust bundle are named as declarations in the
request and substituted into the input files by the attempt that writes them.
A cluster that selects additional trust bundles freezes an empty
`additionalTrustBundle` in `install-config.yaml`, and the attempt fills it with
the certificate part of each bundle's Secret, in the order the cluster selects
them, each trimmed of surrounding whitespace and joined to the next by one line
break, because the installer refuses a bundle holding anything after its last
certificate. The optional `additionalTrustBundlePolicy` is written unchanged
when selected as `Always` or `Proxyonly`, and refuses without bundle references.
When omitted, the installer applies its own default.

### Node networking

A node's network configuration carries `ethernet`, `bond` and `vlan`
interfaces, static addresses, routes and resolvers into `agent-config.yaml`.
Every bond member carries its permanent hardware address with `identifier:
mac-address`, because a bond member reports the bond's address while it runs;
no bond or VLAN carries one. An `ethernet` interface with both families
disabled is an addressless NIC the substrate realizes and the image lists like
any other. Each host's `interfaces` lists only the NICs an available `ethernet`
interface matches, through the Machine's `network.interfaceMatches` (the NIC of
its name when omitted), on every substrate, under the interface name and with
that NIC's address; an unmatched NIC needs no name mapping, and the matched
addresses identify the host. Every listed `ethernet` interface carries the
realized target's address, its matched NIC's own, over any authored one.
Interface MTUs reach the installer as declared.
A node whose network configuration holds an OVS or Linux bridge, an `ovn` or
`ovs-db` section, or an interface named as OVN-Kubernetes reserves refuses (the
reserved set is `reservedOVNInterface` in
`internal/containercluster/openshift/network_admission.go`), and
so does a node whose install address is not on its default-route interface,
because the installed node builds `br-ex` from that interface on every boot.
Same-family default routes on distinct interfaces refuse regardless of metric
or routing table; multiple routes on the same interface remain supported. The
agent renames a logical interface name to the device's kernel name, so a node's
`ethernet` names are its kernel names once it is installed.

The name servers a node selects through its network's `dns` field become
`dns-resolver.config.server` in that node's host record. Admission refuses a
node whose composed network configuration authors `dns-resolver.config.server`
and also selects name servers, with an `api.invariant` diagnostic at
`nodes[i].machineRef` that directs the operator to keep one of the two on the
Machine. A node that authors `dns-resolver.config.server` and selects no name
servers reaches the installer with its authored list unchanged. A
[managed-OS installation](managed-os.md#refusal-table) refuses the same
combination under its own wording.

### Install-time manifests

The media block writes into `<work>/openshift/`, before it builds the image, the
manifests its frozen request carries: each a core-kind object, named
`bootwright-<nn>-<purpose>.yaml`, rendered from typed intent, never authored.
The admitted kinds are `MachineConfig`, `KubeletConfig` and the operator
`Network` named `cluster`. The `Network` source is `spec.networking.ovnKubernetesConfig`: when
it sets any field, the block writes `bootwright-00-ovn-network.yaml`, the
`operator.openshift.io/v1` `Network` `cluster` with `defaultNetwork.type:
OVNKubernetes` and the fields that are set
(`TestInstallNetworkManifestGolden`). The one MachineConfig source is the time configuration: under the
Environment's image mirror, a cluster that selects an NTP server gets
`bootwright-10-master-chrony.yaml` and `bootwright-11-worker-chrony.yaml`, the
MachineConfigs `99-master-bootwright-chrony` and `99-worker-bootwright-chrony`
(`machineconfiguration.openshift.io/v1`, labelled with their pool's
`machineconfiguration.openshift.io/role`), written for both pools whatever the
roster, since every topology has both and a node joined later follows its
pool. Each carries an Ignition 3.2.0 file `/etc/chrony.conf`, mode 0644
(`420`), `overwrite: true`, as a base64 data URL, holding one `server <address>
iburst` line per selected server, in selection order and at the address
`additionalNTPSources` names, followed by `driftfile /var/lib/chrony/drift`,
`makestep 1.0 3`, `rtcsync` and `logdir /var/log/chrony`, with no `pool`
line and no DHCP `sourcedir`. Its name sorts after the installer's own
`50-<role>s-chrony-configuration`, so the machine config operator writes this
file. An address outside the `host` rule refuses at `$.spec.install.ntp`, and a
frozen request admits a MachineConfig only in exactly this derived form, both
pools together, each naming exactly the agent's `additionalNTPSources`. The
one `KubeletConfig` source is `spec.kubelet.autoSizingReserved`: when it is
`true`, the block writes `bootwright-20-master-kubelet.yaml` and
`bootwright-21-worker-kubelet.yaml`, the `KubeletConfig`s
`bootwright-master-kubelet` and `bootwright-worker-kubelet`
(`machineconfiguration.openshift.io/v1`), each holding only
`autoSizingReserved: true` and a `machineConfigPoolSelector` matching its
pool's `pools.operator.machineconfiguration.openshift.io/<role>` label. The
machine config operator renders a `KubeletConfig` at bootstrap
(`RunKubeletBootstrap`), so the first boot of every node already carries the
sized reservation. A frozen request admits a `KubeletConfig` only in exactly
this derived form, both pools together
(`TestOnlyTheDerivedKubeletConfigsAreAdmitted`). No other operator custom resource is one, because the bootstrap control
plane retries a manifest whose kind it cannot map for 60 minutes after
bootstrap and then fails it; such objects are applied after installation by the
[cluster network block](#post-installation-network-configuration). A manifest
holding secret material names its Secret, and the attempt substitutes it.

Not yet met: MachineConfig projections other than the time configuration, and
Secret-part manifest projections, have no typed source; tracked as
[B1794](milestones/m3.md#b1794).

### Installation features

**Disk encryption.** The agent installer has no install-config field for it, so
the media block of an encrypted cluster runs `agent create cluster-manifests`,
sets `spec.diskEncryption.enableOn` (`all`, `masters` or `workers`) and
`spec.diskEncryption.mode` (`tpmv2`) in
`cluster-manifests/agent-cluster-install.yaml`, and then builds the image. Every
node of an encrypted role has a TPM 2.0: a libvirt node's profile declares one,
and a physical node's pre-boot proof reads one enabled.

**Installation proxy.** `install-config` carries the selected Proxy as
`proxy.httpProxy`, `proxy.httpsProxy` and `proxy.noProxy`, its credentials
substituted by the attempt. A managed proxy uses its effective listener port.
An external TLS-only proxy leaves `httpProxy` absent. The HTTP destination
field accepts an `http://` endpoint. A lone `*` bypasses all addresses. Other
bypass lists contain the translated authored entries followed by every
`networking.machineNetwork` CIDR and the cluster's own domain. An authored
port-qualified bypass refuses as the [API page](api/openshift-clusters.md#installation-network-services)
states. Each authored entry translates by
`installerBypass`, held by `TestInstallerBypassTranslation`:

| Authored entry | Installer entry |
| --- | --- |
| an IP or a CIDR | its canonical form |
| `*.<domain>` | `.<domain>` |
| a bare domain | itself |
| a bracketed IPv6 address | the address, bare |
| a lone `*` | `*` |
| any `host:port` form | refused |

A proxy's trust bundle must be
one the cluster selects. The image build reaches the release payload through the
controller Machine's own proxy choice.

**Registry mirrors.** `install-config` carries `imageDigestSources` as
authored. The selected mirror's credentials join the install pull secret as one
entry for its host, and its trust bundle must be one the cluster selects.
Under the Environment's [image mirror](api/environment.md#image-mirror), that
Registry is the cluster's mirror with none selected, its trust bundle joins the
cluster's own, and each release repository of the distribution that no
authored `source` maps, itself or by a path prefix, gains an entry naming
`<registry url>/<repository>` with `NeverContactSource`: for OpenShift
`quay.io/openshift-release-dev/ocp-release` and `ocp-v4.0-art-dev`, and for
OKD, once [B748](milestones/m8.md#b748) admits it, `quay.io/okd/scos-release`
and `scos-content`. The image build on the controller and every node then read
the release from the mirror. That Registry may be a managed one on the
[mirror host](infrastructure-services.md#mirror-host): its endpoint
`<address>:<port>` is the mirror's host, the issuer of its serving
certificate its trust bundle, its `credentialsRef` the pull secret's entry,
and the cluster's image build and installation wait for the release that
host copies into it, so the release image may only be quay.io's
`ocp-release`, pinned by digest or by its version's `x86_64` tag
([refusal table](#refusal-table)). A managed Registry is no other cluster's
mirror. A cluster mirror other than that Registry
refuses, because one install pull secret carries one mirror credential. An
`additionalTrustBundlePolicy` still needs an authored
`additionalTrustBundleRefs` entry.

Each entry of `install.registries.credentials` joins the same pull secret as one
entry for its registry, after the mirror's, with the mirror credential's merge:
a `usernamePassword` Secret gives `base64(user:password)` and a
`dockerConfigJson` Secret its `auths` entry for that registry, an identical
existing entry is kept, and a different one refuses the media build before the
installer runs, naming no secret material. An entry for the mirror's own host
refuses, as does an absent Secret or one of another type. Bootwright merges no credential into a
running cluster: a login added after installation needs a reinstall, which the
changed install input already requires
([D294](milestones/backlog.md#d294)).

**IPv6.** A cluster whose networks are all IPv6 installs with IPv6 VIPs and
rendezvous address, and each static IPv6 interface states `dhcp: false` and
`autoconf: false`.

## Boot media

OpenShiftCluster `metadata.name` follows the
[one name rule](api.md#object-names); a block identity such as
`cluster-install-<cluster>`
[hashes a tail that overflows](state-reconciliation.md#durable-identities-and-private-paths)
63 bytes.

The block `cluster-media-<cluster>` produces the cluster's agent boot image. It
requires the managed `ArtifactServer` its `agent.redfishVirtualMedia` selection
names, because that is where the image is published (none when every node takes
pushed delivery), the managed `Proxy` its installation proxy selects, whose
address its install-config carries, and, under a managed image mirror, that
Registry's release copy ([registry mirrors](#installation-features)), and
nothing else: the name and time services the cluster selects are baked into the
image as data rather than reached while it is built.

The image is built where the installer is, which is the controller: the
[controller stage](controller.md#the-controller-stage) installs a context's
clients there and nowhere else. A cluster whose selected artifact server is
placed on another Machine therefore refuses before registration rather than
building where no installer exists.

**The installer binary is the release pin.** The agent image embeds the release
payload compiled into the `openshift-install` the
[controller stage](controller.md#the-controller-stage) installed for the
declared release, and no later step reports which release was used. The attempt
therefore locates that exact executable in the sealed client area its own
context selected, reads the version it reports, and refuses before building
anything when that version is not the declared `release.version`, naming the
command that supplies the matching one. A build whose client area holds no such
executable refuses the same way.

**The image is built once, from frozen inputs.** The block owns one work area
on the artifact server's placement Machine,
`/var/lib/bootwright-hosted/<context>/clusters/<cluster>/` in the context's
[hosted directory](contexts.md#hosted-root), reserved by path and
created `0700` because the installer retains inside it the material it was
given, which makes the area [native-side
retention](secrets.md#native-side-retention). The attempt writes the frozen input files there, substitutes the bound
material into them, and invokes the installer once. The installer consumes its
inputs into its own asset state and writes beside the image the access the
installation later needs, whose admin client certificate is the cluster's
[identity](#installation), so the area outlives the attempt that created it, is
not enumerated in evidence, progress output or a log, and is discarded and
rebuilt rather than reused whenever the inputs it was built from are not the
inputs frozen now, unless a node may have been handed the image built there. The build
receipt also records the context's
[recorded directory identity](contexts.md#recorded-directory-identity); a context directory
with neither a birth time nor an inode generation refuses `context.state`. A build or a removal over an area whose receipt records
another recorded directory identity, as a recreated context of the same name finds one its
predecessor left, refuses before any effect, naming the area and keeping it,
and the hand-over of a kept kubeconfig to custody before a removal refuses
naming such an area rather than skipping it.
Only the fixed installer log leaf is named explicitly for troubleshooting by
the [CLI tool log rule](cli/output.md#reading-and-following-logs).

**A work area a node may have been handed the image in is never rebuilt.** The area also
holds the state the [installation](#installation) boots its nodes into and the
installer's own copy of the administrator access to the cluster they install,
the only one until the installation block proves the installation complete,
and a rebuild starts by discarding it. The installation block therefore marks
the area with the file `.bootwright-booted` before it hands any node the image,
and writes each node's `.bootwright-inserted-<index>` record there durably after
that node's pre-boot proof and before its insert. A node may have been handed
the image when the area exists but cannot be listed, holds an entry whose name contains
`.bootwright-inserted-` (the partial file of an interrupted write of a record
included), or holds a `.bootwright-booted` entry that is not a regular file
holding exactly the content this build writes there, which is this build's mark;
otherwise no node was. This block's observation reports that predicate
(`inserted` and `VOUCH` in `containercluster_work_area.py`,
`test_the_boot_mark_vouches_for_the_insert_records_and_is_never_rewritten`), and
the [Unknown resolution](#installation) of the installation reads it. An attempt that finds such an area
and would build again, because no image built there is published, no receipt
there records what it was built from, or the inputs or installer version it
records are not the ones frozen now, refuses before any effect, naming each
reason and directing the operator to destroy the cluster's installation first;
the discard reads the predicate again and keeps such an area whole. A published
image that is this request's is replayed as below, and any other area is
rebuilt. The mark and the records leave only with the area itself, in this
block's inverse, which a removal starts only once the installation's own
inverse has completed, because a removal
[waits on its dependents](state-reconciliation.md#continuation-and-removal). It
removes what says a node was handed the image last: the rest of the area, then
this build's mark, then the insert records, then any other mark, so a removal
stopped at any step leaves an area that still held an insert reading as one.

**Publication is private.** The image embeds the pull secret and the cluster
SSH key in its own ignition, so it is confidential on every substrate and is
published beneath the served root under the
[private consumer publication contract](infrastructure-services.md#private-consumer-publication),
at `private/clusters/<cluster>/<token>/`, with the token minted by the attempt
and appearing in no frozen request, evidence, progress output or log. The block
owns `private/clusters/<cluster>/` as its reserved path. Its request names the
selected server's serving certificate Secret among its bindings, and its apply
hands the adapter that Secret's certificate part alone, as the authority the
fetch proving the publication verifies the listener against.

The installation block reaches that reserved path by file descriptor and
follows no symbolic link from the artifact server's content root down, so a
link anywhere there refuses every proof, insert and retirement of its links.
The directories above the content root may be symbolic links, so a controller
can move its services root onto a larger disk, but every directory the walk to
the content root passes through, each link resolved, must be owned by root and
writable by neither group nor other; any other layout refuses as a publication
that could not be proved, in apply, observation and removal alike. The media
block proves the same layout, by the one rule both blocks share, before it
creates, mints, publishes, relabels or removes anything: it refuses a symbolic
link from the content root down to its published image or an untrusted
resolved ancestor, so a layout the installation would refuse is never
published. Because its later tasks resolve paths again, it also requires
every existing directory from the content root down to be owned by root and
writable by neither group nor other
(`test_the_apply_proves_the_layout_before_it_includes_the_build`). A missing
directory beneath the content root is accepted, because the publication
creates it; a missing content root refuses a publication and leaves a removal
nothing to remove. Either block's refusal names the directory to fix, never a
URL or a token
(`test_a_refusal_names_the_directory_and_no_url_or_token`).

The [private publication contract](infrastructure-services.md#private-consumer-publication)
owns when the fetcher verifies and its one unverified exception. A physical
management controller uses the verified Redfish connection to receive
the URL and verifies the fetch under the trust its Machine declares. An
[emulated BMC](substrates.md#machine-realization) receives the URL over
verified HTTPS, imports the artifact serving certificate and verifies the
fetch whether the server is local or remote.

**Pushed delivery.** A cluster whose every node takes pushed delivery needs no
artifact server: the block builds its image in the work area
`/var/lib/bootwright-hosted/<context>/clusters/<cluster>/` on the controller Machine,
publishes nothing, and its evidence is the receipt and the image in that area.
The installation freezes the image's path and its media identity, and each
node's `media_insert` transfers that file from the controller to where the node
reads it: the host cluster's CDI upload proxy or the vCenter's datastore, each
over the [verified connection](security.md#network-remote-systems-and-privilege)
security owns. Nothing fetches the image, so no placement
exception applies; what bounds its confidentiality is the destination's own
access control: whoever can read claims in the KubeVirt provider's namespace,
or browse the vSphere staging datastore, can read the pull secret the image
embeds, and on vSphere the vCenter password when the cluster declares one,
until that node's media is released, and on KubeVirt until the node's
VirtualMachine next stops after that release
([security](security.md#network-remote-systems-and-privilege)). A push-only cluster that selects
`agent.redfishVirtualMedia` refuses at admission, naming the field to remove
(`TestKubeVirtClusterRefusesFetchSelectionAndMixedArms`).

**Reservations.** `path:` for the work area and `path:` for the private
publication subtree, so a second context refuses rather than taking either.

**Evidence.** Completion requires an image published beneath the frozen path
and the receipt its build left in the work area naming the digest of the inputs
it was built from and the installer version that built it, both equal to the
ones frozen now. The evidence carries no digest of the image itself, so
completion claims which inputs and which installer produced the image, not its
bytes. Replay reports `completed` without rebuilding when the published image
was built from the same inputs by the same installer version. It publishes
nothing, yet it applies the published image's mode and label again and proves
the publication by the same fetch through the listener a build makes, as the
[private consumer publication contract](infrastructure-services.md#private-consumer-publication)
requires, before it reports: a published image with a mode the serving
process cannot read is repaired and reported changed, and one the listener
still refuses fails the block with its cause. The inverse
removes the published image and the private directory that held it, discards
the installer work directory, and proves each absent. That directory holds the
installation's kept administrator kubeconfig, which is never deleted while
custody holds none for the cluster (D124): before the inverse runs, when
custody holds no entry for the installation block's `kubeconfig`, the engine
runs this block's read-only observation with that one output declared, and the
role hands the kept kubeconfig over there, private to root, whatever the
installation proved. The engine keeps it in custody under the installation
block and `kubeconfig`, marked unproved, before the inverse deletes anything
([produced material custody](state-reconciliation.md#produced-material-custody),
which states what a copy that is not a regular file or exceeds the bound
does). A removal's resolution
reads the observation for what the removal proves: neither the image nor the
work area present is its completion, the image this request describes is
positive no effect, and anything else of this block's own left is a positive
partial realization.

## Installation

The block `cluster-install-<cluster>` boots the nodes from that image and
watches the cluster install. It depends on the media block, and requires every
node `Machine` and the managed name and time services the cluster and its
nodes select, and the managed `Proxy` its installation proxy selects. An
external one is used at its declared `address` and adds no requirement,
because no block of this product realizes it. The
[reference edges](state-reconciliation.md#reference-edges) catalog lists both
blocks' requirements.

**Installations run side by side.** An installation holds no context-wide key;
its edges alone order it, so a cluster on another cluster's nodes waits for it,
and clusters with no edge between them install together
(`TestInstallationsHoldNoContextKey`). Only a physical node's BMC media key
serializes installations sharing a BMC.
Pulls sharing an uplink can strand a host (v1; re-verify:
[knowledge](../.agents/knowledge/openshift-agent-install-waits.md)); the owner
accepts that risk. A registered apply keeps its frozen keys. Contexts on one
controller do not coordinate.

A node whose realized target is
[physical](substrates.md#physical-machine-realization) makes this block consume
`data-loss` on **apply**: the agent installer writes the release image to that
node's disk, and that is the moment its existing content is lost. A cluster of
virtual nodes consumes nothing here, because their disks are created by their
realization and removed by its inverse. A physical node's refusals are rows of the
[refusal table](#refusal-table).

**Resolution before boot.** The installer polls the cluster API from the
controller, so before anything is booted the block resolves the name of each
API, internal API and applications endpoint slot the plan froze an address for
(`api`, `api-int` or `console-openshift-console.apps`, then the cluster name
and the zone) through the controller's own resolver, for every address family
the controller is configured for. It proves that each name answers with its own
slot's address and nothing else, because any other answer is one the installer
may poll instead of the cluster. When the applications slot froze an address,
its name is a wildcard, so one more name beneath it is held to that address
too: its label is `bootwright-` followed by the cluster name, cut to 63
characters and to no trailing hyphen, so it is deterministic and names nothing
secret. A name that does not resolve, that resolves elsewhere, or that resolves
to its frozen address and any other fails the block naming each such name, its
answers and the address it must answer with, and nothing is booted.

The install waits for the managed DNSServers in the controller Machine's
network configuration and uses external resolvers through the host's existing
configuration (`TestTheInstallWaitsForTheControllersDNSServers`). The operator
routes each cluster zone to its server, as for any
[managed network service](infrastructure-services.md#managed-network-services).
[Preflight](#preflight) proves the route before apply with the same resolution.

**Boot.** Nodes are booted in rounds of the cluster's frozen fan-out, in
node-name order, each through
[its own substrate's boot operation](substrates.md#identity-and-power-operations).
The plan waits for virtual node realization, physical node presence and each
declared Linux preflight result
(`TestDroppingTheFamilyLessMachineNeedKeepsThePreflightOrdered`).
Before anything is presented, each node the boot does not skip is proved
through its substrate's pre-boot proof, exactly as an OS installation proves
its target: a machine the substrate created by its BMC answering with
the machine off, and a physical node against the declared NICs its install
request froze and the identity its Machine's
[bare-metal block pinned](substrates.md#physical-machine-realization) earlier in
the same operation; its Machine's declared
[firmware](substrates.md#physical-firmware) is applied or proved there. A node
that fails the proof is neither presented the image
nor booted. Then the image is presented through the node's `media_insert`, the
published image on a fetching arm and the image file on a pushing one, the
substrate applies whatever boot selection its machine needs, and the machine is
powered on and polled to running. The media stays inserted: a live agent image
is still being read after the node answers on the network, and removing it
early corrupts the running installer. A node that fails a step fails the block
naming it once the other nodes of its round have finished.

**Installer VIP checks before boot.** Apply and dry-run check each installer
VIP of a starting multi-node `baremetal` installation from the controller
before new registration or on continuation of an unfinished installation.
They make an unprivileged TCP connect to port 6443
for the API slots and 443 for ingress. A TCP answer attributed to a local
neighbour outside the declared nodes refuses with `cluster.vip-answered`.
An answer from a declared node, an answer without proved local attribution,
or an unavailable probe is `deferred`. TCP silence records that no host
answered the connect.

While no declared node is powered on, the installation checks the same TCP
ports from its controller placement, including IPv6 and addresses without a
bridge. For each IPv4 VIP on a managed libvirt bridge hosted on the controller,
it also sends three duplicate-address ARP probes within three seconds.
An answer, or a required ARP probe that could not complete, stops the attempt
with `cluster.preboot-vip-refused` before the work area is marked or a node
is handed media. The refusal names the frozen address and slot and how to
continue the registered apply. Evidence's `vipsNotProbed` lists addresses
without a selected bridge for a layer-2 probe. Once any declared node is
powered on, the pre-boot check is skipped because the cluster's own nodes
may answer its VIPs.

**Each insert has its own token.** A management controller holds the URL it is
handed until its media is ejected, and an emulated one writes it to its journal
when a fetch fails, so on a node whose arm fetches its media, no node is handed
the media block's own publication. Before each such insert the block mints a
token of at least 32 bytes from the operating system's cryptographic random
source, publishes beneath `private/clusters/<cluster>/<token>/` a hard link to
the image the media block published, proves that link by the
[publication fetch](infrastructure-services.md#private-consumer-publication),
and inserts its URL. After the eject that releases the node, in release or in
this block's inverse, it removes that token's directory and proves it absent.
A link no BMC presents is retired too, because a BMC may have
journaled it: an insert that fails has its link retired in the same attempt
once its BMC, read without being changed, answers presenting something
else, and every insert link no BMC presents is swept when an apply has
read its nodes and before it boots any, when a release has ejected every node,
and in this block's inverse after every eject is proved. A sweep preserves
the publication while any relevant occupied device names no image. A failed
eject keeps its link until removal can prove release. A link is presented when its token is a component of
the path of an image some BMC reports, whatever host and port that image
names, because a physical BMC may echo the image without its
non-default port; a token is too random for a foreign image to name it. The
sweep removes an unpresented link only when it is
a directory holding nothing but a file that is, by device and inode, the media
block's published image, or an empty directory an interrupted publication
left; any other entry named as an insert link is left in place and refuses the
block, once every provable link is removed, so that tampering with the
reserved path is never hidden. The sweep reports only how many links it
removed, kept and refused, and a refusal names those counts to the operator.
Observation never retires a link.
The token appears in no request, evidence, progress output or log. A fetching
node owns an image only when its scheme and host match the publication and
its path beneath `private/clusters/<cluster>/` names the published file by
device and inode. A missing echoed port is tolerated; an explicit port must
equal the publication's effective port (its scheme's default when omitted).
The
block writes only beneath the media block's reserved path, and that block's
inverse, which a removal orders after this one, removes whatever is left there.


**Booted nodes are proved to answer.** Once a node is booted, within what is
left of the boot budget, the block proves that the node answers a TCP
connection on port 22 at its installation address, which the live agent image
opens once it has applied the network configuration it found for the node's
hardware address, and then that the rendezvous address answers on port 8090,
where that image's assisted service listens, when the rendezvous node was
booted by this attempt. A node that has not answered by the boot deadline fails
the block as the boot budget spent, leading with each such node and its
address: it did not boot this cluster's image, or the image found no network
configuration for the hardware address it booted with. A repeated apply leaves
such a node as it is rather than booting it again, so the failure names those
causes instead of offering another boot. Without this proof the
installer's own wait watches for an hour a cluster that cannot form.


**Waiting.** The block waits for bootstrap completion and then for installation
completion, through the same installer that built the image. Each wait is a
read-only observation that starts nothing: the installer gives up on its own
compiled deadlines while the cluster keeps converging, so a give-up it can
resume from is re-invoked while that wait's own budget lasts, 30 seconds after
the last and at most 40 times. Every attempt runs under `timeout` with only
what the budget has left when that attempt starts, so the wait returns within
its budget and a 30-second grace: `timeout` sends the installer SIGTERM once
the budget is spent, and kills it with its process group once the grace has
passed too. Exit 124, 137 or -9 marks an attempt stopped by the budget.
An installer wait reports a closed reason including a host error, a stall,
the budget spent, the installer's own timeout, an unclassified failure or a
refused kubeconfig restore. An attempt stopped by the budget retains a stall
the preceding installer attempt proved. A host error takes precedence over
the stall and the budget diagnosis.

Go renders the remedy for the [installer stop](cli/stops.md#openshift-agent-install-stops).
A timeout or spent budget asks the operator to repeat the apply under a fresh
wait because the cluster can keep converging. A host in error requires a
fresh installation after repairing the node. Go names a destroy preview
limited to the cluster only when all its nodes are virtual. If a kept node
cannot be reset, the preview names a wider scope to review. A cluster with a
physical node gets a full-context preview. A failed read before media release
leaves the media attached and asks the operator to restore access and repeat
the apply. A comparable read that lacks proof of completion for the rendezvous node
also names the removal preview. The rendezvous host staying in the bootstrap
control plane after assisted recovery was observed by v1, with the
[conditions to re-verify](../.agents/knowledge/openshift-agent-install-waits.md).

The two installer give-ups a stall is recognized by, a cluster that stayed
ready without starting to install and one that failed to prepare its
installation, name no host, and the installer reports the hosts' events only
at debug level. So a bootstrap wait diagnosed as a stall, as the installer's own
timeout or as its budget spent, and no other, then reads once which hosts
registered with the assisted service on the rendezvous host, the only place
they can be read from: one request for the service's cluster with its hosts,
under `http://<rendezvous>:8090/api/assisted-install/v2`, carrying the watcher
token the installer keeps in its asset state in the work area, which travels in
cleartext ([security](security.md#network-remote-systems-and-privilege)). The
rendezvous address is the one that asset state names, and the read reaches it
only when the frozen request declares a node at that address. It follows no
redirect, reads no proxy setting, ends within 10 seconds of its start and
drops an answer past 16 MiB; it runs under `no_log`, and the token never
leaves the inspection that reads and sends it. The role carries a bounded
summary of unregistered node positions and reported states, with recognized
validation identifiers. Go names those nodes from the frozen request and
reports when the summary omits further registration details. Free-form installer output
and host status messages stay outside the refusal record. An unreadable
registration check leaves the wait's classification as its diagnostic.
The installation's deadline covers the read, which runs after the wait
returns.

**The access it produces.** The installer writes the cluster administrator
kubeconfig and the initial administrator password into the work area when it
builds the image, beside the state it keeps there, and a completed installation
is what they then grant access to. That area is root-owned, `0700` and never
served. The installer rewrites its own kubeconfig in place: each run of
`agent wait-for install-complete` prepends the router CA to it again (see
Completion), so it grows past any bound, and a budget kill during that write
can leave it cut short. The installation therefore keeps its own copy of that
file in the same work area, and every read of the cluster, before and after
completion is proved, goes through the kept copy, never the installer's file.
Only an apply keeps it: before any effect, and again after its waits, it
takes the installer's file as the kept copy, in one rename and private to
root, when that file is whole, within the inspection's 64 KiB read bound and
names an identity, and the kept copy is missing or names that same identity.
A file cut short, one grown past the bound, or one naming another identity is
never kept, so the kept copy stays at the last whole rewrite within the bound,
and a kept copy that names no identity is never replaced. An observation keeps
nothing. An apply that then holds no kept copy naming an identity refuses
before any effect, naming the destroy that discards the work area as the
remedy, rather than booting nodes no read could prove. The installer's own
waits never read the kept copy: each `agent wait-for` loads the installer's
file itself and exits when it cannot. So before each wait attempt runs the
installer, the apply restores that file from the kept copy, in one rename and
private to root, when the file is a regular file within the 64 KiB bound that
names no identity, as every file a kill during the installer's write cuts short
does, and the kept copy still names the identity the apply took from it before
its first effect; the completion evidence then records the restore. When the
kept copy names no identity or another one, the attempt refuses before it runs
the installer, naming the same destroy, and writes nothing. A file that names
an identity, whichever it names, is the installer's to read. A file past the
bound is judged by its last 8 KiB alone: it is whole when it ends with a line
break right after the `client-key-data` line the installer's writer puts last,
and is then the installer's to read; otherwise it was cut short, and is
restored like a cut file within the bound. A missing file or one that is not a
regular file is never read and left as it is. A wait that restored the file and
then fails says so in its failure. Once an apply's attempt
proves the installation complete, or a resolution of an apply's block reads it
complete, including a destroy's resolution of an incomplete apply, the role
copies the kept kubeconfig into a private output file of its run and the
engine keeps it in the context's
[custody](secrets.md#produced-material), keyed by this block and `kubeconfig`,
before it records the block done; a copy of equal bytes publishes nothing but
the clearing of an unproved mark. This block's removal offers nothing. Before the media block's removal deletes
a work area whose completion was never proved, it captures any kept kubeconfig
under the same entry, marked unproved. The custodied copy
is withdrawn when the removal taking this block back completes, not its
inverse, so a destroy that stops part way keeps the only access, and `cluster
kubeconfig` reveals it until then, with a warning when it is unproved
([administrator access export](cli.md#administrator-access-export)). Both
outputs open the cluster: a destroy that deletes its node Machines withdraws
them silently, and one that releases bare-metal nodes, which stay bootable,
withdraws them as a confirmed loss of data that names the export command
([custody follows its effect](state-reconciliation.md#custody-follows-its-effect)). The
installer console password is also captured as `console-password` after proved
completion; [explicit disclosure and updates](cli/cluster-admin-credentials.md)
use protected custody. No copy is ever
written to evidence, progress output or a log.

**Releasing the media.** Once the read that follows the installation wait
proves the installation complete, as Completion below defines it with every
declared node present, and only then, each node's virtual media is ejected and
its BMC is pointed at the installed disk through the substrate's
disk-boot entry point, which powers nothing on, in node-name order. An
installation wait that returns while a declared node is missing releases
nothing and reports bounded missing node names. Only a read in which every
request was answered by the cluster with this build's identity can establish
that a node is absent from the listing. If that read lacks the rendezvous
node, the stop keeps the media attached and names a destroy preview before
a fresh apply. When a request fails or the cluster answers with another
identity, the stop asks the operator to restore access and repeat the apply.
The unread case leaves the media attached.
Any other missing node or incomplete installation keeps the media attached
and asks for the cluster to be inspected before the apply is repeated.


**Completion.** Completion requires the cluster answering with this build's
identity, reporting the release it was installed for and its installation
completed at that release, holding every declared node, with no node's
BMC still presenting the media it booted from. The cluster reports its
installation completed only when its `ClusterVersion` condition `Available` is
`True` and the newest entry of its update history, `status.history[0]`, is
`Completed` at the declared release. The cluster opens that entry `Partial` when
it starts and marks it `Completed` once the whole release is applied, so a
cluster still installing reports no completion, and neither does an installer
that exited or an answer that lacks either field. The
identity is a domain-separated SHA-256 of the client certificate in the
administrator kubeconfig. That certificate is signed by a signer minted when the
image was built, so it names the cluster that image installs and no other.
`agent wait-for install-complete` rewrites the kubeconfig once the cluster
initializes, and again on each later run, prepending the router CA bundle to its
certificate authority and adding `apiVersion` and `kind`, but leaves the client
certificate unchanged, so each rewrite leaves the identity unchanged. Each run
grows the file by the encoded bundle, about 3 KiB when it is the ingress
operator's RSA-2048 wildcard certificate and CA, so it passes the 64 KiB the
inspection reads after roughly 18 rewrites; the kept copy stops following it
there and keeps naming the identity. The agent installer records no other
identity. The identity is taken from the kept copy alone. An installation
without one names none, and so does a kept copy that exceeds that bound, is
not whole (it lacks its final newline, its client key or the end line of a
certificate or key it embeds), is in neither form the installer writes, lacks
an embedded certificate authority, disables verification or authenticates any
other way. The cluster answers with the identity only when its
`ClusterVersion` is read through the kept copy with the
serving certificate verified against its certificate authority and the request
authenticated by that client certificate. An API that answers but rejects that
kubeconfig, with a certificate the authority does not verify or a 401 or 403,
is a foreign answer, recorded as a fixed marker that never equals an identity,
and an API that does not answer is recorded as none.
The cluster is read through its own API with the
client the controller stage published, so completion is what the cluster says
about itself rather than what the installer said before it exited. The evidence
records the identity, what answered, the release, whether the cluster reported
its installation completed, the declared nodes still missing, the nodes still
presenting media, which of them present this cluster's own image, and whether
a wait of the apply restored the installer's kubeconfig; it records no
credential and no path. A node presents this cluster's own image as the rule
under [each insert has its own token](#installation) defines it; any other
image is foreign.

**Replay.** A cluster already answering with this operation's identity, at the
declared release, reporting its installation completed and holding every
declared node, each placed, reports `completed` with the same evidence and
boots and waits for nothing. The only differences it converges are media it did not
finish releasing and each node's BMC pointed at its installed disk:
release runs on each attempt of a continuation or a new operation, never on
a [settled apply](state-reconciliation.md#lifecycle-unit).
The same cluster answering without reporting its installation completed, as
an interrupted installation wait leaves it, is not installed: the next attempt waits for bootstrap and installation completion
again before it releases any media. An attempt interrupted during boot or the
bootstrap wait, before the API answers, leaves nodes running from this
cluster's own image. The next attempt boots only the nodes that are not both
running and presenting that image: it inserts no media into such a node, which
would swap the image its installer is still reading, and sets no boot override
on it, which its installer's own reboot would obey, and then waits for
bootstrap and installation completion. A node running without this cluster's
own image is not skipped, and refuses at its pre-boot proof: nothing is
inserted into a running machine. A foreign answer is not
converged: there is no reinstall path, and installing again requires this
cluster's nodes to be destroyed and applied again.

**Inverse.** Destroy proves each node's media ejected before the media block
removes its work area and publication. Administrator access leaves when
removal completes. Physical disks and secondary networks stay. Destroy proves
the nodes off first
([power](state-reconciliation.md#power-before-a-new-apply-or-destroy)); it
leaves power as found, consumes no authorization and, before a physical
media read, eject or disk selection, repeats the
[target proof](substrates.md#physical-machine-realization). A staged destroy
keeping the nodes removes it only [before a boot](#removal-on-kept-nodes).

**Unknown resolution.** Observation is read-only against the frozen request. A
cluster answering with this operation's identity at the declared release,
reporting its installation completed, whole, with its media released and every
declared node placed, is positive completion. Nothing answering, no node running and no media inserted
is positive no effect only while no node was handed the image: the media
block's [predicate](#boot-media) finds no insert, and
no boot [before-state](state-reconciliation.md#operation-records) is recorded
unless the area still holds its mark (`ValidateInstallNoEffect`). Otherwise it stays
unknown and boots nothing; remedy: destroy before installing again, or start
installed nodes. That same cluster
answering while the completion is not yet true, a missing placement
included, is a positive partial realization the next attempt converges. So is nothing answering yet while this
operation recorded its identity, at least one node presents this cluster's own
image and no node presents any other, which an attempt interrupted during boot
or the bootstrap wait leaves. Anything else stays unknown, including a foreign
answer, a foreign image while nothing answers, and a node running while nothing
answers and no node presents this cluster's own image, because the first two
may belong to another installation and the last may be installing now. A
removal's resolution observes only the media each node's BMC presents and
nothing of the cluster: no node presenting
media is its completion; any of this cluster's declared Machines presenting
media, this cluster's own image or any other, is a positive partial
realization, because the removal ejects whatever a declared Machine's slot
presents, owned by its record, and repeating it converges; and it stays unknown when a node's BMC cannot be
read, which fails the observation, or when the evidence names a Machine that is
not one of the cluster's nodes.

**Quiescence and cancellation.** This block owns published boot media and
controller-side state that a running cluster does not read, so its quiescence
follows the Machines under the
[removal gate](state-reconciliation.md#quiescence-before-removal). An
installation already under way continues on the nodes after cancellation; the
attempt becomes unknown and is resolved by observing the cluster.

## Removal on kept nodes

A [staged destroy](state-reconciliation.md#staged-destroy) that keeps the node
Machines takes the installation and media blocks back
(`lifecycle.KeptHostRemoval`, frozen `onKept` `records`, see the
[kept and released modes](deferred/staged-destroy.md#kept-and-released-modes))
only while the apply holding the installation block recorded no boot, which the installation records before it hands any
node the image. No node then holds the cluster, so the removal retains none:
it ejects only this cluster's own image from each node, restoring no BMC-wide
verification or certificate, since a kept controller's other media and
settings are not its to change; it removes the media, and freezes the nodes,
which every invocation proves off. The records alone do not prove that no node
was handed the image: an apply can write the work area's insert or boot mark
before it records a boot. So the installation's removal and its resolution on
kept nodes also read the work area, as the [no-effect check](#installation)
does, and an insert or boot mark, or a node running, refuses
`openshift.kept-node-handed` before the media's removal, which waits on the
installation's, discards that work area; it names the whole destroy, or
`--from-stage machines` on virtual nodes
(`TestAKeptNodeRemovalStopsWhereTheWorkAreaProvesANodeWasHandedTheImage`).
The cluster's add-ons and secondary
networks retire offline with it, and every custody entry of the installation
block, the kept kubeconfig copy included, leaves at completion. After a
recorded boot the installation's removal is complete on kept nodes only where
it also blanks each node's root disk, its own inverse effect frozen as
`blanks` ([staged destroy](state-reconciliation.md#staged-destroy)): libvirt
and KubeVirt nodes, through their root reset ([libvirt](substrates.md#machine-realization),
[KubeVirt](substrates.md#kubevirt-machine-realization)). The
work area's marks are then expected and read nowhere. Otherwise a recorded
boot refuses `destroy.stage-keeps-host` naming why: a kept physical node
refuses, since a staged destroy blanks no physical node's disks; a whole
destroy erases each node disk whose `onRemoval` is not `retain`
([physical removal](managed-os.md#physical-removal))
(`TestAStagedDestroyBlanksTheRootDisksOfVirtualNodesAnInstallationBooted`).
A physical cluster's removal names its data on each node's root, so the plan
shows it leaving with that node's erase and retained on the others
(`TestAPhysicalClusterRetainsItsDataOnEachNodesRootSoAnEraseCoversItsOwnNode`). A
node the scope releases, as `--from-stage machines --clusters <c>` releases the
nodes only that cluster owns, needs no blank: the installation is taken back
as the whole destroy takes it back, and the node leaves with its installed
disks (D293, `TestOneClustersTakeBackReleasesTheNodesOnlyItOwns`). The
restoring apply then installs on the kept nodes under its own identity,
reading no earlier boot, after proving them off, a blank root disk falling
through to the inserted media
(`TestAStagedDestroyTakesBackAnInstallationNoNodeBootedOnItsKeptNodes`,
`TestAnInstallationIsTakenBackOnKeptNodesOnlyBeforeItRecordedABoot`).

## Installation budgets

Each long phase of a cluster's two blocks is bounded in wall-clock
time by a budget its frozen request carries, never by a value the adapter
chooses: the media request's build budget of 1,800 seconds, and the install
request's boot budget, the per-round boot allowance of its slowest arm for each
fan-out round, never less than 900 seconds, plus [firmware](#cluster-size),
and its bootstrap and installation wait budgets of 5,400 seconds each. The
[wait diagnostic](#installation) distinguishes a spent budget from the
installer exhausting its own timeout. A
round's allowance is 600 seconds behind emulated BMCs, 1,800 behind physical
ones; the
KubeVirt arm publishes its own ([cluster size](#cluster-size)). The image build runs
under `timeout` with the build budget and the same grace; a build the budget
stopped fails the media block as the budget spent, publishes nothing, and is
resumable, because the next apply discards the work area and builds again.
The boot budget bounds booting every node together and proving that each
answers: its deadline is taken once, before the first round, and each boot
step, the substrate's own included, runs under ansible-core's task timeout with
only what is left of it, so a node already running from this cluster's image,
which the boot leaves alone, takes none of it. A step still running at the deadline is stopped there, and a node reached
after it is not booted; either fails the block as the boot budget spent, and a
repeated apply boots only the nodes not already running from the image. Each
proof that a node answers waits for what is left of the same deadline, but for
no less than one second, so a node checked after an earlier one spent the
deadline still gets one connection attempt and is named only when it does not
answer. The read of a node's BMC after an insert it did not complete
runs under the media read's own bound plus 30 seconds rather than what is left
of the boot budget, so an insert that failed near the deadline still has its
link retired or the read's own failure named, rather than a censored timeout;
the block then fails, so the node's media read after boot does not run in that
attempt. The
task timeout ends the step but not the management-controller request the step
made, which ends within the adapter's own fixed bounds. Every read of the
cluster through its API passes oc's `--request-timeout` of 30 seconds, so each
request oc makes gives up rather than waiting on an API that accepted the
connection and never answers. Every run of either block is bounded by a
[deadline](architecture.md#the-adapter-result-protocol) derived from the
budgets its request froze: the build budget plus 30 minutes for the media
block, and for the installation its three budgets back to back plus 30 minutes
and one round margin for each round, which is 3 hours 56 minutes for up to four
nodes behind emulated BMCs. A round margin is exactly the
[bounds](substrates.md#identity-and-power-operations) its arm publishes for the
calls the installation makes to a node outside the boot budget: its media read
in each of the two state reads, and the eject and the disk selection that
release its media, 11 minutes behind an emulated BMC; a physical
BMC's margin is the one [B67](milestones/m3.md#b67) derives. Those
bounds count the requests of a call's polls as answered at once. The waits do
not grow with the nodes, which join concurrently. The runner holds every run of
the installation to exactly this deadline, however many rounds it counts, and
cuts none short at a shared ceiling; [cluster size](#cluster-size) states how
it grows.

## Node placement

Once the [installation](#installation) block has released the media and the
read after it proves the installation complete, and before the administrator
access is offered for custody, the block places each node that declares any
placement, as
[D199](milestones/backlog.md#d199) decides. A node's placement is its authored
`labels`, plus `node-role.kubernetes.io/infra` with an empty value on an
`infra` node whose labels do not author that key, and its authored `taints`,
one per key and effect. No taint is synthesized: infra nodes install through
the worker pool and keep its worker label, and the default ingress controller's
routers run on worker-labelled nodes without a toleration, so tainting an
all-infra compute pool would leave ingress unschedulable. Placement is written
through the cluster API with the kept administrator kubeconfig, never by
kubelet self-labelling, which the NodeRestriction admission plugin forbids for
`node-role.kubernetes.io/` labels and for every taint
([knowledge](../.agents/knowledge/openshift-node-placement.md)).

The block first reads every declared node's uid, labels and spec. A declared
label key the node carries with another value, or a declared taint whose key
and effect the node carries with another value, fails the block naming the
node and the key, writing nothing to any node: another manager's value is
never overwritten. A node already carrying its whole placement is left as it
is. Every other node receives one JSON patch under the field manager
`bootwright-cluster-install` that adds exactly its absent labels and taints,
pinned by `test` operations on the uid, the whole label map and the whole spec
it read, so nothing another manager owns is removed, taken over or replaced;
a node that changed since it was read fails the block naming it, and
repeating the apply reads it again. It is not a server-side apply, because an
apply to a node deleted meanwhile would create one and `spec.taints` is an
atomic list an apply would own whole. The block then reads the placement back:
completion also requires every declared node to carry its placement, and the
evidence records, for each node that declares one, the values of its declared
label keys and its taints of a declared key. Each read and patch passes the
same `--request-timeout`.
Placement is written only by an attempt that proves completion, so only until
the block is first recorded done: a [settled apply](state-reconciliation.md#lifecycle-unit)
reaches no host. A continuation after a lost reply reads the placement back,
never writing it twice. An observation reads every declared node's placement
from the cluster this operation installed; outside an operation, as
`bootwright diff --observe` runs it, it declares no administrator-access output,
and its projection renders the observed `spec.nodes[].labels` and
`spec.nodes[].taints`
([observable fields](state-reconciliation.md#observable-fields-by-implementation)),
so a label or taint removed or changed afterwards is reported, never repaired.
Taints compare in the [canonical form](state-reconciliation.md#comparing-desired-and-real-state): sorted
by key and effect, keeping the first occurrence for each pair on both sides.
A changed value or effect, an absent taint, and another effect on an authored
key remain differences.

## Preflight

The `cluster-readiness` entry of [`bootwright apply --dry-run`](cli/output.md#preflight) reports, for each
OpenShiftCluster whose starting step waits for no unfinished step, the checks
an apply of its installation would otherwise meet only after its image is
built, with no effect on any host. Every check is one plan row whose `summary`
names its target and reason and whose `remedy` is its `next`; its status is
`passed`, `failed`, `unknown` or `pending`, and only `passed` proves
readiness.

- `resolution.api`, `resolution.api-int`, `resolution.ingress` and
  `resolution.ingress-wildcard`: one check for each name
  [resolution before boot](#installation) proves, targeting that name:
  `api.<cluster>.<zone>`, `api-int.<cluster>.<zone>`,
  `console-openshift-console.apps.<cluster>.<zone>` and
  `<label>.apps.<cluster>.<zone>`, where `<label>` is `bootwright-` followed
  by the cluster name, cut to 63 characters and to no trailing hyphen. The
  applications name `apps.<cluster>.<zone>` itself is never resolved: a
  `*.apps` wildcard record does not answer it, and resolution before boot does
  not prove it. Each check resolves its name through the controller's own
  resolver exactly as the installation does, by running `getent ahosts` with
  exact arguments, because
  only the system's name-service configuration answers what the installer
  will poll. It passes when every answer is the slot's effective address, and
  fails naming each answer otherwise. Its `next` names the record and the
  route: when a managed DNSServer the cluster's nodes select serves the
  record, the controller's resolver routes the cluster zone to that server's
  endpoint address; otherwise the record is published in the resolver the
  controller uses. It is `pending` while that managed DNSServer's block is not
  done in the context's current operation, and its `next` is then the
  `infrastructure-services` stage apply. A slot with no effective address has no
  check.

The provider hosts' capacity is the list's own `capacity` row
([capacity admission](substrates.md#capacity-admission)). These checks read
nothing over SSH and bind no credential; the
[preflight rule](cli/output.md#preflight) owns their routing and refusal.

## Post-installation network configuration

The block `cluster-network-<cluster>`, in the `add-ons` stage, configures what
only a running cluster accepts: the cluster's
[secondary networks](api/openshift-clusters.md#networking) and the IP
forwarding its [MetalLB interface pools](api/addons.md#package-metallb) need.
It requires the
installation block and each add-on instance that provides what its intent
needs (`nmstate`), and reaches the cluster through the administrator kubeconfig
custody lends it. MetalLB address pools and advertisements are the MetalLB
package's configuration ([B727](milestones/m4.md#b727)), never the cluster's.

For each node it applies one `NodeNetworkConfigurationPolicy`,
`bootwright-<node>`, selecting that node by `kubernetes.io/hostname`, holding an
OVS bridge over that node's bridge interface for each new bridge (with
`allow-extra-patch-ports: true`) and
one `ovn.bridge-mappings` entry per network, and waits for each to report
`Available`. It then applies one `ClusterUserDefinedNetwork` per network, of
topology `Localnet`, role `Secondary` and `physicalNetworkName` equal to the
network's name, and waits for `NetworkCreated`; OVN-Kubernetes renders a
`NetworkAttachmentDefinition` of the same name into every namespace the
network's selector matches, so pods and VMs attach by that name.

On a bridge whose networks declare `bridgeMapping.hostAddresses: bridge`, the
policy also lists the bridge's internal port, holds an `ovs-interface` of the
bridge's name, DHCP and autoconf off, with exactly the static addresses the
Machine declares on the bridge interface, its declared MTU and `copy-mac-from`
it, so neighbours keep the node's hardware address, and restates the bridge
interface with both families disabled: the shape OpenShift documents for
`br-ex`; nothing else changes. A node with no address there gets the bridge as
under `none`, without the internal port.

Unless the cluster declares `ipForwarding: Global`, each node's policy also
enables IPv4 forwarding (`ipv4.forwarding: true`) on every interface an IPv4
MetalLB pool's `l2.interface` names: on the bridge's `ovs-interface` the
policy already holds, or on that interface restated with its type and exactly
its declared static IPv4 addresses, DHCP off. A cluster with such a pool and no
secondary network still gets the block, holding only those policies: it
states no bridge mapping, waits for each policy `Available` and creates no
ClusterUserDefinedNetwork ([D246](milestones/backlog.md#d246)). No other
interface forwards because of Bootwright. The policies change with the pools
only through a destroy and a fresh apply, like every object of the block, and
an online removal restates on each such interface the forwarding the
cluster's mode gave it before the policy, off under `Restricted` or no mode,
before it deletes the policy (below). Bootwright never enables forwarding on an
interface of a cluster that declares `Global`.

Every object is created through the
[cluster object program](add-ons.md#the-cluster-object-program) under its
[ownership receipts](add-ons.md#ownership-receipts), a foreign object of the
same name refuses, a continuation reports equal objects unchanged and fails
naming a difference, a settled apply reaches no cluster and
`bootwright diff --observe` reports drift as a partial realization
([observation](add-ons.md#observation-and-continuation)). A removal that also
takes the cluster's nodes retires the block with its cluster without contacting
it: the cluster leaves with its virtual disks, or remains installed on the
retained physical disks. A staged destroy that keeps the nodes running removes
it online like an [add-on instance](add-ons.md#retirement) (kept contract
`networking.OnlineRemovalImplementation`): each receipted policy and
ClusterUserDefinedNetwork is deleted by its recorded uid in reverse program
order and proved absent by not-found. Deleting a policy does not revert what
nmstate applied, so before it deletes a policy the removal applies nmstate's
documented removal to that policy's `spec.desiredState`, pinned by a `test`
on the policy's recorded uid: each bridge it created and that bridge's
`ovs-interface` become `state: absent`, each bridge mapping becomes
`{localnet, state: absent}`, each port the bridge releases is restated as its
Machine declares it (each declared IP family as declared, static addresses or
DHCP, an undeclared family disabled, and its declared MTU), and an interface
it forwarded is restated with the forwarding described above. Every created
policy freezes exactly one such revert, a program invariant; a frozen program
without one does not validate, so its removal refuses while the cluster runs
and a fresh apply with the current build is needed first. The removal then
waits until the node's `NodeNetworkConfigurationEnactment` (`<node>.<policy>`,
served at `nmstate.io/v1beta1`) reports a `status.policyGeneration` at least
the reverted policy's generation and `Available`, and only then deletes the
policy by its uid. An enactment reporting `Failing` or `Aborted` ends the
removal at once in `clusterobjects.revert-unenacted`, naming the node, the
enactment and its failure condition, the policy still in place and the node
as nmstate rolled it back. kubernetes-nmstate applies a policy again only when
its generation moves, so a repeated destroy whose revert leaves the generation
where it was and finds the enactment failing at it has nmstate apply the same
revert once more by setting the policy's `spec.maxUnavailable` to `1`, or to
`"100%"` when it already reads `1` (both allow its one matched node), records
the policy as retriggered in the removal evidence, and proceeds once the
enactment reports the new generation `Available`; failing again, it stops as
before, never retriggering twice in one destroy. An absent enactment while
the policy reports `Ignored` `True` with reason `NoMatchingNode` (nmstate
deletes a Node's enactments with it, and a selector that no longer matches
deletes them too) ends the removal at once in
`clusterobjects.revert-unmatched`, naming the node and the policy: a node that
left the cluster took the state with it, so the operator deletes the policy
and repeats the destroy, which reads it absent; a node still present needs its
`kubernetes.io/hostname` label back. None reaching `Available` before the
budget ends ends the removal unproved naming the node. The plan reports
each node's interface configuration removed, naming the policy and the node,
and a port no Machine declares retained `set-only-setting`, left
unconfigured, naming the port and the node. A ClusterUserDefinedNetwork whose
finalizer waits on attached pods or VMs stays present, and the attempt ends
unknown at its budget, naming it. A condition reporting `Degraded`, a
policy matching no node and a foreign attachment definition each fail the block
naming the object.

The request freezes a readiness budget of 30 minutes
(`readinessBudgetSeconds`) and a run deadline of that budget plus ten minutes
(`runDeadlineMargin`), held by `TestTheNetworkRequestFreezesItsReadinessBudgetAndRunDeadline`.
Every wait shares one absolute deadline and is read as the
[cluster object program's checks](add-ons.md#the-cluster-object-program) are;
at the deadline the block fails naming each unmet check and its last observation, and the next apply
retries.

## Adapter boundary

Installation crosses the
[Go/Ansible boundary](architecture.md#go-and-ansible-responsibility-boundary)
through one fixed entrypoint per block and operation, on the Machine the
artifact server is placed on, under
[the adapter result protocol](architecture.md#the-adapter-result-protocol) and
the [process](security.md#process-boundary) and
[Secret-material](security.md#sensitive-material) rules, composing each
substrate's pre-boot, boot and disk-boot entry points by fixed qualified name.
Go locates the exact installer executable and the same release's `oc`; the
adapter substitutes bound material into the installer inputs and invokes the
installer with exact argument vectors. The installer reads the release payload
through `oc`, which it finds by name and runs with `--insecure=true`, which
turns off the check of the registry's certificate. The image build's search
path therefore leads with a wrapper, private to the build, that drops that flag,
runs that client by its path and ends its arguments with `--insecure=false`,
followed by the client's directory and `/usr/bin:/usr/sbin`, so the build finds
no other `oc` on the controller and every release read verifies its registry's
certificate, a mirror's among them. The build's `SSL_CERT_DIR` names a private
directory holding the trust bundles the cluster selects, the same bundles as
`additionalTrustBundle`, followed by the system directories, and the system
bundle file is still read, so a registry verifies against the system roots or
a selected bundle and a mirror under a private authority needs nothing in the
controller's trust store. The selected bundles are thereby trusted for every
peer the installer reaches over TLS, the publisher registry, the base image's
host and an HTTPS proxy among them, as `additionalTrustBundlePolicy: Always`
trusts them on the nodes. A base-image read from the release that fails, for
an unverified certificate or a mirror without the release, only warns, and the
installer downloads the base image from its compiled stream URL instead; the
build refuses when the installer's log records that fallback, and nothing is
published.

A release read never reaches the source repository past a failing mirror. The
installer hands `oc` an `--icsp-file` when the install configuration has
mirrors, and `oc` then reads the source after every mirror fails, while its
architecture read carries no mirror file at all. The wrapper therefore drops
`--icsp-file` and routes the reads itself from the frozen
`imageDigestSources`: an image whose repository is a source, or lies under one
by namespace, is read from each listed mirror in order, and from its source
last only when no matching entry says `NeverContactSource`, as `oc` would. It
knows the call shapes the qualified installers make (`oc adm release info` of
the release, with or without `--image-for`, and `oc image extract` of one
component) and refuses, before `oc` runs, any other call that names a mapped
source, so an installer that adds a call shape fails its build rather than
reaching a source; while any entry says `NeverContactSource` it refuses every
other `oc adm release` call, whatever it names. A registry host matches in any
letter case and with or without its default port 443. An image no entry maps
is read as named.

The wrapper and the bundles are removed when the build ends, whatever its
outcome. No pull secret, private key or captured credential enters an
argument, an environment variable, the evidence or a log.

Both frozen requests carry the controller arm alone: connection `local` and the
controller Machine's name, with no other placement field, the only placement
planning produces because [the image is built on the controller](#boot-media).
Either decoder refuses any other placement with `openshift.request-invalid`, so
apply, destroy, observation and removal planning each refuse such a block
before an adapter runs, and no run carries a placement's identity or host key.

Selected FIPS clusters project `fips: true` and use the exact release's
publisher-verified RHEL 9 `openshift-install-fips` executable. Controller
preflight, `apply --dry-run` and `apply` admission require a positive kernel FIPS-mode
observation and otherwise refuse `controller.unsupported`. Admission refuses
`api.invariant` at `spec.install.nodeSSH` when Bootwright generates the
administration key as Ed25519, by `keyType: ed25519` or by omitting it, the
rule the managed OS applies to its fleet and host keys; a supplied key is
refused by the media block's [binding proof](secrets.md#bound-material-proof)
before registration, and media apply refuses an `ssh-ed25519` key again
before running the installer. These prerequisites make no claim about Bootwright's cryptography.
