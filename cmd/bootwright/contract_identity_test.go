//go:build linux && amd64

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/instance"
	addonpackages "github.com/crmarques/bootwright/internal/addons/packages"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/containercluster/networking"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/dnsserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/infrastructureservices/ntpserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/proxy"
	"github.com/crmarques/bootwright/internal/infrastructureservices/registry"
	"github.com/crmarques/bootwright/internal/machine/account"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/hostselinux"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/managedos/providedhostname"
	"github.com/crmarques/bootwright/internal/managedos/providedregistration"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/managedos/providedupdate"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

// The role each value a content digest hashes plays in it: a domain tag that
// separates digests, the implementation identity, the request version the
// frozen request carries, another declared version, or an effect pin, a value
// Go owns outside the frozen request that fixes what an effect is.
const (
	digestDomain         = "domain"
	digestImplementation = "implementation"
	digestRequest        = "request"
	digestVersion        = "version"
	digestPin            = "pin"
)

type digestPart struct{ role, value string }

// digestRecipe is what one content digest hashes, in order, joined by its
// separator. TestEveryImplementationContractMatchesItsGolden holds
// it to the digest the implementation computes, so its effect pins are
// exactly the ones the contract golden lists.
type digestRecipe struct {
	separator string
	parts     []digestPart
}

func digestOf(parts ...digestPart) digestRecipe { return digestRecipe{separator: "\x00", parts: parts} }

func partDomain(value string) digestPart         { return digestPart{digestDomain, value} }
func partImplementation(value string) digestPart { return digestPart{digestImplementation, value} }
func partRequest(value string) digestPart        { return digestPart{digestRequest, value} }
func partVersion(value string) digestPart        { return digestPart{digestVersion, value} }
func partPin(value string) digestPart            { return digestPart{digestPin, value} }

func (r digestRecipe) digest() string {
	values := make([]string, 0, len(r.parts))
	for _, part := range r.parts {
		values = append(values, part.value)
	}
	sum := sha256.Sum256([]byte(strings.Join(values, r.separator)))
	return hex.EncodeToString(sum[:])
}

// requestVersionOf is the version the frozen request carries: the request
// part, or the implementation identity where the request is versioned by it.
func (r digestRecipe) requestVersionOf() string {
	named := ""
	for _, part := range r.parts {
		switch part.role {
		case digestRequest:
			return part.value
		case digestImplementation:
			named = part.value
		}
	}
	return named
}

func (r digestRecipe) pins() []string {
	var pins []string
	for _, part := range r.parts {
		if part.role == digestPin {
			pins = append(pins, part.value)
		}
	}
	return pins
}

// contractRecipes is every implementation's digest recipe. The values Go keeps
// unexported are spelled out, so moving one fails the recipe until it is
// restated here.
func contractRecipes() map[string]digestRecipe {
	recipes := map[string]digestRecipe{
		instance.Implementation: digestOf(partImplementation(instance.Implementation), partRequest("addon-instance-request-v1"), partVersion("addon-instance-evidence-v1"),
			partVersion(clusterobjects.Version), partPin(clusterobjects.OwnerDomain), partPin(clusterobjects.ObjectDomain), partPin(clusterobjects.ExactRule),
			partPin(clusterobjects.OperatorManagedRule), partPin(clusterobjects.DependentExactRule), partPin(addonpackages.RegistryDigest())),
		networking.Implementation: digestOf(partImplementation(networking.Implementation), partRequest("cluster-network-request-v1"), partVersion("cluster-network-evidence-v1"),
			partVersion(clusterobjects.Version)),
		instance.OnlineRemovalImplementation: digestOf(partImplementation(instance.OnlineRemovalImplementation), partRequest("addon-instance-request-v1"), partVersion("addon-instance-evidence-v1"),
			partVersion(clusterobjects.Version), partPin("uid-preconditioned-foreground-delete"), partPin("positive-absence-by-not-found"), partPin("mark-recovered-never-deleted"), partPin("olm-footprint-retained")),
		networking.OnlineRemovalImplementation: digestOf(partImplementation(networking.OnlineRemovalImplementation), partRequest("cluster-network-request-v1"), partVersion("cluster-network-evidence-v1"),
			partVersion(clusterobjects.Version), partPin("uid-preconditioned-foreground-delete"), partPin("positive-absence-by-not-found"), partPin("mark-recovered-never-deleted"), partPin("node-network-state-retained")),
		clients.Implementation: digestOf(partDomain("bootwright.controller.client-stage-v1"), partImplementation(clients.Implementation), partRequest(clients.Version), partPin("installer-media-qualified-ssh-source-tools-v1"), partPin("managed-mirror-https-authority"), partPin("host-repository-libvirt")),
		libvirt.HostImplementation: digestOf(partDomain("bootwright.substrate.libvirt.host-v1"), partImplementation(libvirt.HostImplementation), partRequest("substrate-host-libvirt-v1"),
			partPin(strings.Join(libvirt.HypervisorPackages(), ",")), partPin(substrate.ImagePrefix), partPin(substrate.Prefix), partPin(strings.Join(libvirt.ServiceUnits(), ",")), partPin("provider-and-machine-bridge-use-v1"), partPin("vlan-refusal-v1"), partPin("nm-trunk-legs-v1"), partPin("routing-table-v1"), partPin("nm-unfrozen-connections-v1"), partPin("routing-ruleset-file-v1"), partPin("nm-carrier-policy-v1"), partPin("/etc/NetworkManager/conf.d"), partPin("context-pool-and-connection-ownership-v1"), partPin("nm-connection-shape-drift-v1"), partPin("nm-pending-redefinition-v1")),
		libvirt.MachineImplementation: digestOf(partDomain("bootwright.substrate.libvirt.machine-v1"), partImplementation(libvirt.MachineImplementation), partRequest("machine-libvirt-v1"),
			partPin("quay.io/metal3-io/sushy-tools@sha256:f760343718e1175343f230ec43496a4f0d850f1d0a3139b92db1e475ac91d11e"),
			partPin(substrate.ImagePrefix), partPin(substrate.Prefix), partPin("data-media-ssd-scsi-v1"), partPin("shared-bmc-claim"), partPin("attached-disk-evidence-v1"), partPin(substrate.RedfishMediaPolicy), partPin("typed-domain-definition-evidence-v1"), partPin("exact-whole-gib-disk-size-v1"), partPin("context-disk-custody-v1"), partPin("emulator-socket-order-and-restart")),
		libvirt.RootResetImplementation: digestOf(partDomain("bootwright.substrate.libvirt.machine-root-reset-v1"), partImplementation(libvirt.RootResetImplementation), partRequest("machine-libvirt-v1"),
			partPin("blank-root-image-v1"), partPin(libvirt.RootResetMark), partPin("exact-whole-gib-disk-size-v1"), partPin("exclusive-image-fence"), partPin(libvirt.MachineContentDigest())),
		kubevirt.RootResetImplementation: digestOf(partDomain("bootwright.substrate.kubevirt.machine-root-reset-v1"), partImplementation(kubevirt.RootResetImplementation), partRequest("machine-kubevirt-v1"),
			partPin("root-volume-deleted-by-uid"), partPin("template-recreates-blank"), partPin("uid-tested-mark"), partPin(kubevirt.RootResetMark), partPin("bound-new-volume"), partPin("kubeconfig-ref-only"), partPin("context-incarnation-mark")),
		kubevirt.HostImplementation: digestOf(partDomain("bootwright.substrate.kubevirt.host-v1"), partImplementation(kubevirt.HostImplementation), partRequest("substrate-host-kubevirt-v1"),
			partVersion("substrate-host-kubevirt-evidence-v1"), partPin("access-reviews"), partPin("root-class-rwx"), partPin("kube-system-uid"), partPin("ingress-ca"),
			partPin("substrate-access-kubevirt-v1"), partPin("substrate-access-kubevirt-evidence-v1"), partPin("lend-bound-secret"), partPin("root-class-first-set"),
			partPin("schedulable-kvm-node"), partPin("attachment-kind"), partPin("cdi-and-kube-system-present"), partPin("one-default-class"), partPin("published-template-snapshot-binding"), partPin("context-incarnation")),
		kubevirt.MachineImplementation: digestOf(partDomain("bootwright.substrate.kubevirt.machine-v1"), partImplementation(kubevirt.MachineImplementation), partRequest("machine-kubevirt-v1"),
			partVersion("machine-kubevirt-evidence-v1"), partPin("run-strategy-manual"), partPin("efi-no-secure-boot"), partPin("evict-live-migrate"), partPin("bridge-binding"),
			partPin("root-template-blank"), partPin("owner-annotation-mark"), partPin("context-incarnation-mark"), partPin("substrate-access-kubevirt-v1"), partPin("substrate-access-kubevirt-evidence-v1"),
			partPin("spread-preferred-anti-affinity"), partPin("lend-bound-secret"), partPin("pinned-snapshot-root"),
			partPin("virtual-machine-name-limit="+strconv.Itoa(substrate.MaxKubeVirtName))),
		vsphere.Implementation: digestOf(partDomain("bootwright.substrate.vsphere.machine-v1"), partImplementation(vsphere.Implementation), partRequest("machine-vsphere-v1"), partPin("verified-session+atomic-operation-owner+full-clone+efi+stable-disk-uuid+vmxnet3+vtpm+owned-vmdk-set"), partPin("context-incarnation-mark"),
			partPin("prepared-intent+entity-history-inflight+queued-task-inflight+bound-leaves-task+stop-cancels-task+refused-evidence"), partPin("root-reset-recorded-evidence")),
		vsphere.RootResetImplementation: digestOf(partDomain("bootwright.substrate.vsphere.machine-root-reset-v1"), partImplementation(vsphere.RootResetImplementation), partRequest("machine-vsphere-v1"),
			partPin("blank-root-vmdk-v1"), partPin(vsphere.RootResetMark), partPin("exact-frozen-root-size"), partPin("pending-mark+guarded-replace+guarded-reseal"),
			partPin("mark-derived-root-file-in-vm-home"), partPin("recorded-reset-evidence"), partPin(vsphere.ContentDigest())),
		baremetal.Implementation: digestOf(partDomain("bootwright.substrate.baremetal.machine-v1"), partImplementation(baremetal.Implementation), partRequest("machine-baremetal-v1"),
			partPin("identity+exact-addresses+power+system-claim+every-mac-claim+logical-volume")),
		installation.TreeImplementation: digestOf(partImplementation(installation.TreeImplementation), partVersion(installation.TreeEvidenceVersion), partPin("owned-tree-publication")),
		mirrorfill.FilesImplementation: digestOf(partDomain("bootwright.infrastructureservices.mirror-fill-v1"), partImplementation(mirrorfill.FilesImplementation),
			partVersion(mirrorfill.FilesEvidenceVersion), partPin("explicit-https-route-for-each-publisher-hop"), partPin("pinned-catalog-sources"), partPin("owned-mirror-directory")),
		account.Implementation: digestOf(partDomain("bootwright.machine.enrollment-v1"), partImplementation(account.Implementation), partPin(account.WorkerDigest())),
		hardware.Implementation: digestOf(partDomain("bootwright.machine.hardware-v1"), partImplementation(hardware.Implementation), partVersion(hardware.EvidenceVersion),
			partPin(hardware.AddressRule), partPin(hardware.ClaimRule)),
		mirrorfill.ImagesImplementation: digestOf(partDomain("bootwright.infrastructureservices.mirror-fill-v1"), partImplementation(mirrorfill.ImagesImplementation),
			partVersion(mirrorfill.ImagesEvidenceVersion), partPin("registry-incarnation-data")),
		mirrorfill.ReleaseImplementation: digestOf(partDomain("bootwright.infrastructureservices.mirror-fill-v1"), partImplementation(mirrorfill.ReleaseImplementation),
			partVersion(mirrorfill.ReleaseEvidenceVersion), partPin("explicit-https-route-for-client-downloads"), partPin("registry-incarnation-data"), partPin("copy-by-verified-signature-digest")),
		diskdiscovery.DiscoveryImplementation: {separator: ":", parts: []digestPart{partImplementation(diskdiscovery.DiscoveryImplementation), partRequest("os-disk-discovery-v1"), partPin("bmc-drive-inventory-or-minimal-ram-boot-pinned-ssh-bmc-poweroff-agent-root-v1"), partPin(substrate.RedfishMediaPolicy), partPin("agent-preflight-per-machine-media-trust"), partPin("owned-installer-publication")}},
		physicalerase.EraseImplementation:     {separator: ":", parts: []digestPart{partImplementation(physicalerase.EraseImplementation), partRequest("physical-erase-v1"), partPin("descriptor-diskseq-method-regions-readback-dm-release-by-number-parallel-paced-union-scan-receipt-v1"), partPin(substrate.RedfishMediaPolicy), partPin("install-contract"), partPin(installation.ContentDigest())}},
		providedhostname.Implementation:       digestOf(partImplementation(providedhostname.Implementation), partRequest(providedhostname.Version), partVersion(providedhostname.EvidenceVersion), partPin(providedhostname.WorkerRule)),
		providedupdate.Implementation:         digestOf(partImplementation(providedupdate.Implementation), partRequest(providedupdate.Version), partVersion(providedupdate.EvidenceVersion), partPin(providedupdate.WorkerRule), partPin("owned-tree-publication")),
		hostselinux.Implementation:            digestOf(partImplementation(hostselinux.Implementation), partRequest(hostselinux.Version), partVersion(hostselinux.EvidenceVersion), partPin(hostselinux.WorkerRule)),
		providedtime.Implementation:           digestOf(partImplementation(providedtime.Implementation), partRequest(providedtime.Version), partVersion(providedtime.EvidenceVersion), partPin(providedtime.WorkerRule)),
		providedregistration.Implementation:   digestOf(partImplementation(providedregistration.Implementation), partRequest(providedregistration.Version), partVersion(providedregistration.EvidenceVersion), partPin(providedregistration.WorkerRule)),
		hostfirewall.FirewallImplementation: digestOf(partDomain("bootwright.managedos.host-firewall-v1"), partImplementation(hostfirewall.FirewallImplementation),
			partVersion(hostfirewall.FirewallEvidenceVersion), partPin(hostfirewall.FirewallServiceRoot),
			partPin("bootwright-host-firewall context=context block=os-firewall-machine apply=operation"), partPin("bootwright-context-publisher"),
			partPin("e04c153c9c84d6a73bfb3f05e09e0e7b4f4104332ee1d318cc4b3021570dc1a5"), partPin("power-cycled-guest-removal"), partPin("nftables-systemd-ssh-ingress"),
			partPin(hostfirewall.FirewallPolicyRoot), partPin(hostfirewall.FirewallIPSetRoot), partPin("bw-4364b7ac4553"),
			partPin("c1504db91028633a21a508e5034c0f8cf705b8c355335aab973c95ab624c5266"), partPin("4ef78ab91cc7e1edd3e9f30d791e563c0486f841335ec9cf99bdd6439eb08d83"),
			partPin("firewalld-policy-source-restriction"), partPin("provided-signed-packages-v1"), partPin("host-control-destination-policy-v1")),
		installation.Implementation: digestOf(partDomain("bootwright.managedos.install-anaconda-v1"), partImplementation(installation.Implementation), partRequest("os-install-anaconda-v1"),
			partVersion("kickstart-anaconda-v1"), partPin("os"), partPin("private"), partPin("public"), partPin(installation.MarkerPath), partPin(installation.HostKeyPath),
			partPin(installation.NetworkDocumentPath), partPin(installation.NetworkMarkerPath), partPin(strconv.Itoa(300)), partPin("proved-installation-disk-boot,replay-safe-unread-registration,bond-permanent-lower-links"), partPin(substrate.RedfishMediaPolicy), partPin(substrate.PhysicalBootProof), partPin("private-guestinfo-clone"), partPin("pinned-pushed-iso"), partPin("anaconda-home-partition-policy"), partPin("subscription-package-source"), partPin("explicit-repository-proxy-policy"), partPin("power-cycled-guest-removal"),
			partPin("linux-discovered-root-installer-guard"), partPin("@@BOOTWRIGHT_INSTALLER_UUID@@"), partPin("kubevirt-seed-context-mark"), partPin("install-context-incarnation"), partPin("owned-baremetal-media"), partPin("marked-publication-directories"), partPin("frozen-installed-release-proof")),
		agentinstall.MediaImplementation: digestOf(partDomain("bootwright.containercluster.media-agent-v1"), partImplementation(agentinstall.MediaImplementation), partRequest("cluster-media-agent-v1"),
			partPin("clusters"), partPin(agentinstall.ImageFile), partPin("/var/lib/bootwright-hosted"), partPin("clusters"), partPin("openshift-install"), partPin("rebuild-never-over-insert"), partPin("native-proxy-endpoint-and-bypass"), partPin("linux-preflight-native-wwn")),
		agentinstall.InstallImplementation: digestOf(partDomain("bootwright.containercluster.install-agent-v1"), partImplementation(agentinstall.InstallImplementation), partRequest("cluster-install-agent-v1"),
			partPin("clusters"), partPin(agentinstall.ImageFile), partPin("/var/lib/bootwright-hosted"), partPin("clusters"), partPin("openshift-install"), partPin("openshift-clients"), partPin("substrate-access-kubevirt-v1"), partPin("lend-bound-secret"), partPin("booted-never-no-effect"), partPin("insert-recorded-before-media"), partPin(substrate.RedfishMediaPolicy), partPin(substrate.PhysicalBootProof), partPin("physical-root-and-release-proof"), partPin("linux-single-disk-preflight"), partPin("agent-preflight-per-machine-media-trust")),
		artifactserver.Implementation: digestOf(partDomain("bootwright.infrastructureservices.artifact-server-v1"), partImplementation(artifactserver.Implementation), partRequest("artifact-server-nginx-v1"),
			partPin("registry.access.redhat.com/ubi9/nginx-124@sha256:bff0f204cfef8af0b21a2e683a9d1231da98a429d856ee29ebd0e2691d919b56"),
			partPin("/var/lib/bootwright-hosted"), partPin("services"), partPin("bootwright"), partPin("hosted-service-owner-v1"), partPin("incarnation-mirror-route"), partPin("https-only-private-subtree")),
		ceph.Implementation: digestOf(partImplementation(ceph.Implementation), partRequest(ceph.Version), partVersion(ceph.EvidenceVersion), partVersion(ceph.PackageVersion),
			partVersion(ceph.RetirementVersion), partVersion(ceph.TiebreakerEvidenceVersion), partVersion(ceph.ManagersEvidenceVersion),
			partPin("managers-stopped-before-fsid-removal"), partPin("registered-manager-power-and-stop-receipt"), partPin("selected-tunnel-image-v1"),
			partPin("health-scoped-to-owned-pools-and-filesystems-v1"), partPin("gateway-dashboard-cephadm-client-tls-v1"), partPin("gateway-native-ca-endpoint-proof-v1"), partPin("gateway-monitoring-logins-v1"),
			partPin("gateway-generated-monitoring-logins-v1"), partPin("positive-pool-creation-and-typed-keys"), partPin("registry-inode-before-link"), partPin("independent-native-removal-absence"), partPin("gateway-ldap-authentication-v1"), partPin("gateway-sts-authentication-v1"), partPin("disjoint-ceph-journal-keys-v1"), partPin(ceph.RegistryRefreshRule),
			partPin("remote-run-lease-v1"), partPin("reissue-idempotent-tunnel-setters-v1"), partPin("enrollment-continues-from-receipts-v1"),
			partPin("osd-creation-window-set-difference-v1"), partPin("osd-auxiliary-one-lv-clear-v1")),
		ceph.KeptImplementation: digestOf(partImplementation(ceph.KeptImplementation), partRequest(ceph.Version), partVersion(ceph.KeptTeardownVersion),
			partPin("managers-stopped-before-fsid-removal"), partPin("fsid-tagged-named-volume-zap"), partPin("positive-absence-per-host"), partPin("fsid-records-removed-last"),
			partPin("auth-and-pools-unused-before-manager-stop"), partPin("one-device-zap-per-call"), partPin("physical-disks-by-bound-alias-never-kernel-name"),
			partPin("claimed-physical-disks-each-reproved"), partPin("dependents-go-with-the-teardown"), partPin("disjoint-ceph-journal-keys-v1"), partPin("remote-run-lease-v1")),
		ceph.KeptHostImplementation: digestOf(partImplementation(ceph.KeptHostImplementation), partRequest(ceph.HostVersion), partVersion(ceph.HostEvidenceVersion),
			partPin("host-records-removed-packages-and-image-kept"), partPin("physical-host-records-removed"), partPin("remote-run-lease-v1")),
		ceph.ImageImplementation: digestOf(partImplementation(ceph.ImageImplementation), partRequest(ceph.ImageVersion), partPin("selected-artifact-manifest-v1")),
		ceph.HostImplementation: digestOf(partImplementation(ceph.HostImplementation), partRequest(ceph.HostVersion), partVersion(ceph.HostEvidenceVersion),
			partPin("selected-packages-repository-proxy-runtime-placement-pulls-profile-route-devices-v1"), partPin("pull-registration-and-joined-cancellation-v1"), partPin("exclusive-podman-proxy-default"), partPin("registered-retained-root-removal"), partPin("disjoint-ceph-journal-keys-v1"), partPin("owned-tree-publication"), partPin("vendor-preflight-remaining-budget"), partPin("remote-run-lease-v1")),
		ceph.PhysicalRetirementImplementation: {separator: ":", parts: []digestPart{partImplementation(ceph.PhysicalRetirementImplementation), partPin("original-host-preparation-and-terminal-retirement-receipts")}},
		ceph.SMBImplementation: digestOf(partImplementation(ceph.SMBImplementation), partRequest(ceph.SMBVersion), partVersion(ceph.SMBEvidenceVersion),
			partPin(ceph.PhysicalRetirementImplementation), partPin("disjoint-ceph-journal-keys-v1"), partPin(ceph.RegistryRefreshRule), partPin("remote-run-lease-v1")),
		ceph.SignOnImplementation: digestOf(partImplementation(ceph.SignOnImplementation), partRequest(ceph.SignOnVersion), partVersion(ceph.EvidenceVersion),
			partVersion(ceph.SignOnSuspensionVersion), partPin(ceph.PhysicalRetirementImplementation), partPin(ceph.SignOnAccessRule), partPin("disjoint-ceph-journal-keys-v1"), partPin(ceph.RegistryRefreshRule), partPin("frozen-listener-source-restrictions"), partPin("remote-run-lease-v1")),
		ceph.ReplicationImplementation: digestOf(partImplementation(ceph.ReplicationImplementation), partRequest(ceph.ReplicationVersion), partVersion(ceph.ReplicationEvidenceVersion),
			partPin(ceph.PhysicalRetirementImplementation), partPin("disjoint-ceph-journal-keys-v1"), partPin("remote-run-lease-v1")),
		ceph.ConsumerImplementation: digestOf(partImplementation(ceph.ConsumerImplementation), partRequest(ceph.ConsumerVersion), partVersion(ceph.ConsumerEvidenceVersion), partPin("disjoint-ceph-journal-keys-v1"), partPin("remote-run-lease-v1")),
	}
	for _, definition := range managedServiceDefinitions() {
		pins := []digestPart{partDomain("bootwright.infrastructureservices.managed-service-v1"), partImplementation(definition.Implementation),
			partRequest(definition.Version), partPin(definition.Image), partPin(managedservice.HostedRoot), partPin(managedservice.ServicesArea), partPin(managedservice.UnitPrefix),
			partPin("hosted-service-owner-v1")}
		if definition.Implementation == registry.Implementation {
			pins = append(pins, partPin("registry-incarnation-data"))
		}
		recipes[definition.Implementation] = digestOf(pins...)
	}
	return recipes
}

// requestIdentities names, for each implementation, the members of its frozen
// request that fix an effect's identity, place, ownership mark or claimed host
// resource: what a removal reads from the request its apply froze rather than
// from the build in hand. Each must be a member of the request schema.
func requestIdentities() map[string][]string {
	service := []string{"identity.context", "identity.ownershipId", "identity.service", "identity.block", "contentRoot", "unit", "bindAddress", "port", "placement.machine"}
	identities := map[string][]string{
		instance.Implementation:                {"cluster", "package", "binding", "placement.machine"},
		networking.Implementation:              {"cluster", "placement.machine"},
		instance.OnlineRemovalImplementation:   {"cluster", "package", "binding", "placement.machine"},
		networking.OnlineRemovalImplementation: {"cluster", "placement.machine"},
		clients.Implementation:                 {"packages", "tools[].kind"},
		libvirt.HostImplementation: {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "uri", "poolName", "poolPath", "poolUUID", "networks[].name", "networks[].uuid",
			"networks[].bridge", "firewallReadyUnit", "vlanRefusalUnit", "trunks[].bridge", "trunks[].name", "trunks[].uuid", "legs[].name", "legs[].device", "legs[].uuid", "routingUnit"},
		libvirt.MachineImplementation: {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "uri", "domain", "uuid", "directory", "poolName",
			"poolPath", "disks[].name", "disks[].path", "interfaces[].macAddress", "controller.unit", "controller.port"},
		libvirt.RootResetImplementation:       {"identity.context", "identity.ownershipId", "identity.object", "uri", "domain", "uuid", "directory", "disks[].name", "disks[].path", "disks[].sizeGiB", "disks[].target"},
		vsphere.RootResetImplementation:       {"identity.context", "identity.ownershipId", "identity.object", "server", "owner", "folder", "name", "datastore", "diskGiB"},
		vsphere.Implementation:                {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "server", "owner", "folder", "name", "datastore", "interfaces[].macAddress"},
		baremetal.Implementation:              {"identity.context", "identity.object", "identity.block", "provider", "controller.endpoint", "hardware[].macAddress"},
		kubevirt.HostImplementation:           {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "namespace", "kubeconfigRef", "hostCluster", "templateSnapshots"},
		kubevirt.MachineImplementation:        {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "provider", "namespace", "name", "rootVolume", "mediaVolume", "interfaces[].macAddress", "templateSnapshot"},
		kubevirt.RootResetImplementation:      {"identity.context", "identity.ownershipId", "identity.object", "provider", "namespace", "name", "rootVolume", "diskGiB", "storageClass"},
		installation.TreeImplementation:       {"identity.context", "identity.ownershipId", "identity.profile", "media.name", "publication.path", "placement.machine"},
		mirrorfill.FilesImplementation:        {"identity.context", "identity.environment", "identity.ownershipId", "identity.server", "root", "files[].path", "files[].catalogIdentity", "placement.machine"},
		account.Implementation:                {"placement.machine", "placement.user"},
		hardware.Implementation:               {"identity.context", "identity.object", "identity.block", "placement.machine"},
		mirrorfill.ImagesImplementation:       {"identity.context", "identity.environment", "identity.ownershipId", "identity.registry", "mirror.host", "images[].repository", "images[].digest", "placement.machine"},
		mirrorfill.ReleaseImplementation:      {"identity.context", "identity.cluster", "identity.ownershipId", "identity.registry", "mirror.host", "release.repository", "release.components", "release.tag", "placement.machine"},
		providedhostname.Implementation:       {"identity.context", "identity.object", "identity.block", "placement.machine", "hostname"},
		providedupdate.Implementation:         {"identity.context", "identity.object", "identity.block", "placement.machine", "release"},
		hostselinux.Implementation:            {"identity.context", "identity.object", "identity.block", "placement.machine"},
		providedtime.Implementation:           {"identity.context", "identity.object", "identity.block", "placement.machine", "servers"},
		providedregistration.Implementation:   {"identity.context", "identity.object", "identity.block", "placement.machine", "satellite.hostname", "satellite.contentBaseURL"},
		hostfirewall.FirewallImplementation:   {"identity.context", "identity.object", "identity.block", "services[].name", "restrictions[].name", "address", "placement.machine"},
		diskdiscovery.DiscoveryImplementation: {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "agent.cluster", "agent.root.wwn", "agent.root.serialNumber", "agent.root.sizeBytes"},
		physicalerase.EraseImplementation: {"source.identity.context", "source.identity.object", "source.identity.block", "original.block", "original.digest", "original.implementation", "publication.path",
			"targets[].deviceName", "targets[].serialNumber", "targets[].sizeBytes", "targets[].wwn"},
		installation.Implementation: {"identity.context", "identity.ownershipId", "identity.object", "identity.block", "identity.profile", "hostname", "markerPath",
			"hostKeyPath", "network.documentPath", "network.markerPath", "private.path", "image.path", "target.domain", "target.uri",
			"target.hardware.rootDevice", "target.hardware.serialNumber", "target.hardware.sizeBytes", "target.hardware.wwn", "placement.machine"},
		agentinstall.MediaImplementation: {"identity.context", "identity.cluster", "identity.block", "workRoot", "image.path", "placement.machine"},
		agentinstall.InstallImplementation: {"identity.context", "identity.cluster", "identity.block", "workRoot", "image.path", "nodes[].name",
			"nodes[].machine", "vips[].address", "placement.machine"},
		artifactserver.Implementation: {"identity.context", "identity.ownershipId", "identity.service", "identity.block", "contentRoot", "unit", "bindAddress",
			"listeners[].port", "placement.machine"},
		ceph.Implementation: {"cluster", "fsid", "owner", "clusterSSHUser", "cephadm.path", "hosts[].name", "hosts[].machine",
			"hosts[].devices[].path", "hosts[].devices[].serial", "hosts[].devices[].sizeBytes", "hosts[].devices[].wwn", "pool.name", "rbd.name", "filesystem.name",
			"subvolume.name", "client.name", "service.id", "objectUser.name", "objectBucket.name", "nvmeof.name", "nfsExport.name", "policy.name"},
		ceph.KeptImplementation: {"cluster", "fsid", "owner", "clusterSSHUser", "cephadm.path", "hosts[].name", "hosts[].machine",
			"hosts[].devices[].path", "hosts[].devices[].serial", "hosts[].devices[].sizeBytes", "hosts[].devices[].wwn"},
		ceph.KeptHostImplementation: {"host", "cluster.cluster", "cluster.fsid", "cluster.owner"},
		ceph.ImageImplementation:    {"cluster", "image", "registry", "auxiliary[].image"},
		ceph.HostImplementation: {"host", "cluster.cluster", "cluster.fsid", "cluster.owner", "cluster.clusterSSHUser", "cluster.cephadm.path",
			"cluster.hosts[].name", "cluster.hosts[].machine", "cluster.hosts[].devices[].path", "cluster.hosts[].devices[].serial",
			"cluster.hosts[].devices[].sizeBytes", "cluster.hosts[].devices[].wwn"},
		ceph.PhysicalRetirementImplementation: {"cluster", "hosts[].name", "hosts[].machine", "hosts[].eraseTargets[].serial", "hosts[].eraseTargets[].sizeBytes",
			"hosts[].eraseTargets[].wwn", "hosts[].devices[].path", "hosts[].devices[].serial", "hosts[].devices[].sizeBytes", "hosts[].devices[].wwn"},
		ceph.SMBImplementation:    {"cluster", "object", "id", "clusterIDs", "scope", "resourceType", "service.name"},
		ceph.SignOnImplementation: {"cluster", "object", "document", "provider.issuerURL"},
		ceph.ReplicationImplementation: {"object", "primary.cluster", "primary.poolObject", "primary.scope", "secondary.cluster",
			"secondary.poolObject", "secondary.scope", "images[].name"},
		ceph.ConsumerImplementation: {"cluster", "name", "scope", "principals"},
	}
	for _, definition := range managedServiceDefinitions() {
		identities[definition.Implementation] = service
	}
	return identities
}

// TestCheckCommitsContractPathsCoverEveryImplementation holds the paths on
// which scripts/check-commits asks for a Contract line to every package that
// defines an implementation's request, evidence, managed-service definition,
// power content digest or built-in add-on registry digest, and to the
// collection's meta, playbooks, plugins and roles, and holds each listed path
// to a directory that exists.
func TestCheckCommitsContractPathsCoverEveryImplementation(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "check-commits"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?s)\ncontract_paths='\n(.*?)'\n`).FindSubmatch(script)
	if match == nil {
		t.Fatal("scripts/check-commits declares no contract_paths")
	}
	prefixes := strings.Fields(string(match[1]))
	for _, prefix := range prefixes {
		if info, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(prefix))); err != nil || !info.IsDir() || !strings.HasSuffix(prefix, "/") {
			t.Errorf("contract path %s is not a directory of this repository ending in /", prefix)
		}
	}
	const module = "github.com/crmarques/bootwright/"
	required := map[string]string{
		"ansible/" + automationCollection + "meta/":      "the collection's meta",
		"ansible/" + automationCollection + "playbooks/": "the collection's playbooks",
		"ansible/" + automationCollection + "plugins/":   "the collection's plugins",
		"ansible/" + automationCollection + "roles/":     "the collection's roles",
	}
	for _, version := range append(contractVersions(), operationContractVersions()...) {
		for _, defined := range []reflect.Type{version.request, version.evidence} {
			required[strings.TrimPrefix(defined.PkgPath(), module)+"/"] = version.implementation
		}
	}
	for _, definition := range []any{proxy.Definition, dnsserver.Definition, ntpserver.Definition, registry.Definition, power.ContentDigest, power.ReadContentDigest, addonpackages.RegistryDigest} {
		name := runtime.FuncForPC(reflect.ValueOf(definition).Pointer()).Name()
		required[strings.TrimPrefix(name[:strings.LastIndex(name, ".")], module)+"/"] = name
	}
	for directory, owner := range required {
		if !slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(directory, prefix) }) {
			t.Errorf("scripts/check-commits asks no Contract line for %s, which defines %s: add it to contract_paths", directory, owner)
		}
	}
}
