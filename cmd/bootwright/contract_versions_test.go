//go:build linux && amd64

package main

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/addons/instance"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/containercluster/networking"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/controller/runtimelock"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/dnsserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/infrastructureservices/ntpserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/proxy"
	"github.com/crmarques/bootwright/internal/infrastructureservices/registry"
	"github.com/crmarques/bootwright/internal/machine/account"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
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
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
	"github.com/crmarques/bootwright/internal/workspace/contextfs"
)

// contractVersion is one implementation's contract: its content digest and
// the Go types its request and evidence encode from.
type contractVersion struct {
	implementation string
	digest         string
	request        reflect.Type
	evidence       reflect.Type
}

func contractVersions() []contractVersion {
	versions := []contractVersion{
		{instance.Implementation, instance.ContentDigest(), reflect.TypeFor[instance.Request](), reflect.TypeFor[instance.Evidence]()},
		{networking.Implementation, networking.ContentDigest(), reflect.TypeFor[networking.Request](), reflect.TypeFor[driver.Evidence]()},
		{clients.Implementation, clients.ContentDigest(), reflect.TypeFor[clients.Request](), reflect.TypeFor[clients.Evidence]()},
		{libvirt.HostImplementation, libvirt.HostContentDigest(), reflect.TypeFor[libvirt.HostRequest](), reflect.TypeFor[libvirt.HostEvidence]()},
		{libvirt.MachineImplementation, libvirt.MachineContentDigest(), reflect.TypeFor[libvirt.MachineRequest](), reflect.TypeFor[libvirt.MachineEvidence]()},
		{vsphere.Implementation, vsphere.ContentDigest(), reflect.TypeFor[vsphere.Request](), reflect.TypeFor[vsphere.Evidence]()},
		{baremetal.Implementation, baremetal.ContentDigest(), reflect.TypeFor[baremetal.Request](), reflect.TypeFor[baremetal.Evidence]()},
		{kubevirt.HostImplementation, kubevirt.HostContentDigest(), reflect.TypeFor[kubevirt.HostRequest](), reflect.TypeFor[kubevirt.HostEvidence]()},
		{kubevirt.MachineImplementation, kubevirt.MachineContentDigest(), reflect.TypeFor[kubevirt.MachineRequest](), reflect.TypeFor[kubevirt.MachineEvidence]()},
		{installation.TreeImplementation, installation.TreeContentDigest(), reflect.TypeFor[installation.TreeRequest](), reflect.TypeFor[installation.TreeEvidence]()},
		{diskdiscovery.DiscoveryImplementation, diskdiscovery.DiscoveryContentDigest(), reflect.TypeFor[diskdiscovery.DiscoveryRequest](), reflect.TypeFor[diskdiscovery.DiscoveryEvidence]()},
		{physicalerase.EraseImplementation, physicalerase.EraseContentDigest(), reflect.TypeFor[physicalerase.EraseRequest](), reflect.TypeFor[physicalerase.EraseEvidence]()},
		{providedupdate.Implementation, providedupdate.ContentDigest(), reflect.TypeFor[providedupdate.Request](), reflect.TypeFor[providedupdate.Evidence]()},
		{providedhostname.Implementation, providedhostname.ContentDigest(), reflect.TypeFor[providedhostname.Request](), reflect.TypeFor[providedhostname.Evidence]()},
		{providedregistration.Implementation, providedregistration.ContentDigest(), reflect.TypeFor[providedregistration.Request](), reflect.TypeFor[providedregistration.Evidence]()},
		{hostselinux.Implementation, hostselinux.ContentDigest(), reflect.TypeFor[hostselinux.Request](), reflect.TypeFor[hostselinux.Evidence]()},
		{providedtime.Implementation, providedtime.ContentDigest(), reflect.TypeFor[providedtime.Request](), reflect.TypeFor[providedtime.Evidence]()},
		{hostfirewall.FirewallImplementation, hostfirewall.FirewallContentDigest(), reflect.TypeFor[hostfirewall.FirewallRequest](), reflect.TypeFor[hostfirewall.FirewallEvidence]()},
		{installation.Implementation, installation.ContentDigest(), reflect.TypeFor[installation.Request](), reflect.TypeFor[installation.Evidence]()},
		{agentinstall.MediaImplementation, agentinstall.MediaContentDigest(), reflect.TypeFor[agentinstall.MediaRequest](), reflect.TypeFor[agentinstall.MediaEvidence]()},
		{agentinstall.InstallImplementation, agentinstall.InstallContentDigest(), reflect.TypeFor[agentinstall.InstallRequest](), reflect.TypeFor[agentinstall.InstallEvidence]()},
		{artifactserver.Implementation, artifactserver.ContentDigest(), reflect.TypeFor[artifactserver.Request](), reflect.TypeFor[artifactserver.Evidence]()},
		{mirrorfill.FilesImplementation, mirrorfill.FilesContentDigest(), reflect.TypeFor[mirrorfill.FilesRequest](), reflect.TypeFor[mirrorfill.FilesEvidence]()},
		{account.Implementation, account.ContentDigest(), reflect.TypeFor[account.Request](), reflect.TypeFor[account.Evidence]()},
		{hardware.Implementation, hardware.ContentDigest(), reflect.TypeFor[hardware.Request](), reflect.TypeFor[hardware.Evidence]()},
		{mirrorfill.ImagesImplementation, mirrorfill.ImagesContentDigest(), reflect.TypeFor[mirrorfill.ImagesRequest](), reflect.TypeFor[mirrorfill.ImagesEvidence]()},
		{mirrorfill.ReleaseImplementation, mirrorfill.ReleaseContentDigest(), reflect.TypeFor[mirrorfill.ReleaseRequest](), reflect.TypeFor[mirrorfill.ReleaseEvidence]()},
		{ceph.Implementation, ceph.ContentDigest(), reflect.TypeFor[ceph.Request](), reflect.TypeFor[ceph.Evidence]()},
		{ceph.ImageImplementation, ceph.ImageContentDigest(), reflect.TypeFor[ceph.ImageRequest](), reflect.TypeFor[ceph.ImageEvidence]()},
		{ceph.HostImplementation, ceph.HostContentDigest(), reflect.TypeFor[ceph.HostRequest](), reflect.TypeFor[ceph.HostEvidence]()},
		{ceph.PhysicalRetirementImplementation, ceph.PhysicalRetirementContentDigest(), reflect.TypeFor[ceph.PhysicalRetirementRequest](), reflect.TypeFor[ceph.PhysicalRetirementEvidence]()},
		{ceph.SMBImplementation, ceph.SMBContentDigest(), reflect.TypeFor[ceph.SMBRequest](), reflect.TypeFor[ceph.SMBEvidence]()},
		{ceph.SignOnImplementation, ceph.SignOnContentDigest(), reflect.TypeFor[ceph.SignOnRequest](), reflect.TypeFor[ceph.Evidence]()},
		{ceph.ReplicationImplementation, ceph.ReplicationContentDigest(), reflect.TypeFor[ceph.ReplicationRequest](), reflect.TypeFor[ceph.ReplicationEvidence]()},
		{ceph.ConsumerImplementation, ceph.ConsumerContentDigest(), reflect.TypeFor[ceph.ConsumerRequest](), reflect.TypeFor[ceph.ConsumerEvidence]()},
	}
	for _, definition := range managedServiceDefinitions() {
		versions = append(versions, contractVersion{definition.Implementation, definition.ContentDigest(),
			reflect.TypeFor[managedservice.Request](), reflect.TypeFor[managedservice.Evidence]()})
	}
	return versions
}

// operationContractVersions are the contracts of operations an implementation
// runs outside any plan block, such as the root disk reset a staged destroy
// records beside its step's own contract. Each has a golden and a manifest
// entry like a block's, but no example plans it and no binding offers it.
func operationContractVersions() []contractVersion {
	return []contractVersion{
		{libvirt.RootResetImplementation, libvirt.RootResetContentDigest(), reflect.TypeFor[libvirt.MachineRequest](), reflect.TypeFor[libvirt.RootResetEvidence]()},
		{kubevirt.RootResetImplementation, kubevirt.RootResetContentDigest(), reflect.TypeFor[kubevirt.MachineRequest](), reflect.TypeFor[kubevirt.RootResetEvidence]()},
		{vsphere.RootResetImplementation, vsphere.RootResetContentDigest(), reflect.TypeFor[vsphere.Request](), reflect.TypeFor[vsphere.Evidence]()},
		{ceph.KeptImplementation, ceph.KeptContentDigest(), reflect.TypeFor[ceph.Request](), reflect.TypeFor[ceph.KeptTeardown]()},
		{ceph.KeptHostImplementation, ceph.KeptHostContentDigest(), reflect.TypeFor[ceph.HostRequest](), reflect.TypeFor[ceph.HostEvidence]()},
		{instance.OnlineRemovalImplementation, instance.OnlineRemovalContentDigest(), reflect.TypeFor[instance.Request](), reflect.TypeFor[instance.Evidence]()},
		{networking.OnlineRemovalImplementation, networking.OnlineRemovalContentDigest(), reflect.TypeFor[networking.Request](), reflect.TypeFor[driver.Evidence]()},
	}
}

// Automation literal classes: what a versioned literal, or a literal naming a
// Bootwright host path, name prefix or mark, in the embedded collection names.
// A persisted format or a fixed value belongs to the contract of every
// implementation it names; the others are already a content-digest input,
// carried by the frozen request, or gated by the automation digest.
//
//   - persisted: a record format the automation writes on a host and a later
//     run reads back;
//   - mirrored: a version Go also holds, which the role refuses unless the
//     frozen request or evidence names it;
//   - transient: a value that lives within one run and is never read across
//     runs, such as a probe's scratch or a temporary name;
//   - controller: the controller stage's own format or store, not an effect's;
//   - fixed: a host path, name prefix, ownership mark or proof identifier the
//     automation fixes outside the frozen request, so a removal under another
//     build reads it from the build in hand (the exceptions to the rule that a
//     removal reads its target's identity from the frozen request);
//   - validated: a value that only bounds what a frozen request may carry, so
//     another build's value refuses the request rather than relocating it;
//   - documentation: text that runs nothing.
const (
	formatPersisted     = "persisted"
	formatMirrored      = "mirrored"
	formatTransient     = "transient"
	formatController    = "controller"
	formatFixed         = "fixed"
	formatValidated     = "validated"
	formatDocumentation = "documentation"
)

// The kinds of a persisted or fixed literal, each its own contract golden
// section: a mark that proves an object this context's own, the identifier of
// what an observation proves, and a place, the host path or name prefix where
// an effect lives.
const (
	kindMark  = "mark"
	kindProof = "proof"
	kindPlace = "place"
)

// automationFormat classifies one literal; a persisted or fixed one names
// every implementation whose effects it versions, places, marks or proves,
// and every class but persisted and mirrored records its reason.
type automationFormat struct {
	class           string
	kind            string
	implementations []string
	reason          string
}

func persistedBy(implementations ...string) automationFormat {
	return automationFormat{class: formatPersisted, implementations: implementations}
}

func fixedBy(kind, reason string, implementations ...string) automationFormat {
	return automationFormat{class: formatFixed, kind: kind, implementations: implementations, reason: reason}
}

func transient(reason string) automationFormat {
	return automationFormat{class: formatTransient, reason: reason}
}

func validated(reason string) automationFormat {
	return automationFormat{class: formatValidated, reason: reason}
}

// automationFormats classifies every literal the embedded collection carries
// that ends in a version or names a Bootwright host path, name prefix or
// mark, by where each is written and read.
func automationFormats() map[string]automationFormat {
	host, core := persistedBy(ceph.HostImplementation), persistedBy(ceph.Implementation)
	services := []string{artifactserver.Implementation, dnsserver.Implementation, ntpserver.Implementation, proxy.Implementation, registry.Implementation}
	formats := map[string]automationFormat{
		managedservice.OwnershipContract:     persistedBy(services...),
		".bootwright-service-owner":          fixedBy(kindMark, "the inode-bound service content directory mark", services...),
		".bootwright-manifest":               fixedBy(kindPlace, "the file list an artifact mirror's last label step recorded in its root", mirrorfill.FilesImplementation),
		"bootwright-service-owner":           validated("the artifact-server deny expression matches the inode-bound owner mark without its escaped dot"),
		"io.bootwright.service-owner":        fixedBy(kindMark, "the exact owner label on a Quadlet and its container", services...),
		"io.bootwright.service-owner=":       validated("the Quadlet template spells the owner label with its value separator"),
		vsphere.RequestVersion:               {class: formatMirrored},
		instance.RequestVersion:              {class: formatMirrored},
		ceph.ConsumerVersion:                 {class: formatMirrored},
		ceph.ConsumerEvidenceVersion:         {class: formatMirrored},
		networking.RequestVersion:            {class: formatMirrored},
		networking.EvidenceVersion:           {class: formatMirrored},
		instance.EvidenceVersion:             {class: formatMirrored},
		dnsserver.Implementation:             {class: formatMirrored},
		ntpserver.Implementation:             {class: formatMirrored},
		proxy.Implementation:                 {class: formatMirrored},
		registry.Implementation:              {class: formatMirrored},
		providedupdate.Version:               {class: formatMirrored},
		providedupdate.EvidenceVersion:       {class: formatMirrored},
		providedhostname.Version:             {class: formatMirrored},
		providedhostname.EvidenceVersion:     {class: formatMirrored},
		providedregistration.Version:         {class: formatMirrored},
		providedregistration.EvidenceVersion: {class: formatMirrored},
		providedtime.Version:                 {class: formatMirrored},
		hostselinux.Version:                  {class: formatMirrored},
		hostselinux.EvidenceVersion:          {class: formatMirrored},
		providedtime.EvidenceVersion:         {class: formatMirrored},
		clusterobjects.Version:               {class: formatMirrored},
		// The host block writes them; the core block's workers read them back
		// for the manager account, the cephadm cache and the OSD identities.
		"ceph-runtime-profile-v1":         persistedBy(ceph.HostImplementation, ceph.Implementation),
		"ceph-physical-device-binding-v1": persistedBy(ceph.HostImplementation, ceph.Implementation),
		"ceph-device-identities-v1":       persistedBy(ceph.HostImplementation, ceph.Implementation),
		"ceph-host-route-v1":              host,
		"ceph-package-decision-v1":        host,
		"ceph-package-artifacts-v1":       host,
		"ceph-package-complete-v1":        host,
		"ceph-crypto-policy-v1":           host,
		// The resolved package plan the host's package decision record holds.
		"bootwright.native-plan-v1": host,

		"ceph-tunnel-v1":                    core,
		"ceph-tunnel-custody-v1":            core,
		"ceph-replication-custody-v1":       persistedBy(ceph.ReplicationImplementation),
		"ceph-tunnel-relabel-v1":            core,
		"ceph-tunnel-stage-v1":              core,
		"ceph-tunnel-redeploy-v1":           core,
		"ceph-bootstrap-recovery-v1":        core,
		"ceph-bootstrap-state-v1":           core,
		"ceph-registry-v1":                  core,
		"machine-privilege-v1":              transient("the read-only placement privilege probe exists only before a runner starts its effect"),
		"ceph-native-route-v1":              core,
		"ceph-native-teardown-v1":           core,
		"ceph-tiebreaker-removal-v1":        core,
		"ceph-kept-host-removal-v1":         persistedBy(ceph.KeptImplementation),
		"ceph-pool-attempt-v1":              core,
		"ceph-policy-attempt-v1":            core,
		"ceph-rbd-image-attempt-v1":         core,
		"ceph-filesystem-attempt-v1":        core,
		"ceph-subvolume-group-attempt-v1":   core,
		"ceph-subvolume-attempt-v1":         core,
		"ceph-nfs-export-witness-v1":        core,
		"ceph-object-user-witness-v1":       core,
		"ceph-object-bucket-witness-v1":     core,
		"ceph-client-auth-v1":               core,
		"ceph-dashboard-redeploy-v1":        core,
		"ceph-dashboard-port-repair-v1":     core,
		"ceph-dashboard-port-attempt-v1":    core,
		"ceph-dashboard-user-v1":            core,
		"ceph-manager-ports-attempt-v1":     core,
		"ceph-dashboard-tls-v1":             core,
		"ceph-cluster-device-identities-v1": core,
		"ceph-osd-device-intent-v1":         core,
		"ceph-osd-device-clear-v1":          core,
		"ceph-osd-window-v1":                core,
		"ceph-osd-device-window-v1":         core,
		"ceph-osd-lv-clear-v1":              core,
		"ceph-service-inputs-v1":            core,
		// The core block's cache phase publishes cephadm on each host under it.
		"ceph-host-cache-v1": core,
		// The client and dashboard credential custody records, by kind.
		"-custody-v1": persistedBy(ceph.Implementation, ceph.ConsumerImplementation),

		// The namespace of the ownership metadata a libvirt network or
		// domain carries, which a root disk reset also proves its domain by.
		substrate.OwnershipNamespace: {class: formatPersisted, kind: kindMark,
			implementations: []string{libvirt.HostImplementation, libvirt.MachineImplementation, libvirt.RootResetImplementation}},

		"user.bootwright.libvirt-owner": {class: formatPersisted, kind: kindMark,
			implementations: []string{libvirt.HostImplementation, libvirt.MachineImplementation, libvirt.RootResetImplementation}},
		libvirt.RootResetMark: {class: formatPersisted, kind: kindMark,
			implementations: []string{libvirt.RootResetImplementation}},
		vsphere.RootResetMark: {class: formatPersisted, kind: kindMark,
			implementations: []string{vsphere.Implementation, vsphere.RootResetImplementation}},

		"ceph-host-image-v1":                         transient("the image facts a contained probe prints and the same call reads back"),
		"ceph-host-device-id-v1":                     transient("the device identity a contained probe prints and the same call reads back"),
		"bootwright-ceph-route-probe-v1":             transient("the result schema of the route probe, read back by the call that ran it"),
		"bootwright-ceph-route-prepare-v1":           transient("the result schema of the route probe's preparation, read back by the call that ran it"),
		"bootwright-ceph-route-synthetic-v1":         transient("the synthetic account the route probe creates and checks within one call"),
		"bootwright-ceph-metadata-v1":                transient("the registry client's User-Agent"),
		"bootwright-pull-broker-v1":                  transient("the pull broker's User-Agent"),
		"bootwright-contained-public-label-probe-v1": transient("the bytes the label probe writes in its own scratch and reads back"),
		"bootwright-image-":                          transient("the private directory one image pull is lent its credential and trust anchor in, removed after it"),
		"bootwright-mirror-":                         transient("the private directory one image mirror fill lends skopeo the mirror's credential and trust anchor in, removed after it"),
		"bootwright-mirror-trust-":                   transient("the private directory the image mirror's reads are lent its trust anchor in, removed after them"),
		"bootwright-release-":                        transient("the private tmpfs directory one release copy is lent its auth document and trust anchor in, removed after it or swept by a later copy"),
		"bootwright-release-trust-":                  transient("the private directory the release copy's reads of the mirror are lent its trust anchor in, removed after them"),
		"ceph-package-transaction-v1":                transient("the guest package transaction policy ceph_packages.transaction_request builds and the shared resolver reads within one run"),

		"export-prerequisite-monitor-v2": transient("the MON v2 prerequisite refusal token, read from the result channel within one adapter run"),

		ceph.HostVersion:                  {class: formatMirrored},
		ceph.HostEvidenceVersion:          {class: formatMirrored},
		"ceph-monitoring-template-v1":     persistedBy(ceph.Implementation),
		ceph.Version:                      {class: formatMirrored},
		ceph.EvidenceVersion:              {class: formatMirrored},
		ceph.TiebreakerEvidenceVersion:    {class: formatMirrored},
		ceph.KeptTeardownVersion:          {class: formatMirrored},
		ceph.ManagersEvidenceVersion:      {class: formatMirrored},
		ceph.GatewayUpdateEvidenceVersion: {class: formatMirrored},
		ceph.SignOnSuspensionVersion:      {class: formatMirrored},
		ceph.HostReadingVersion:           {class: formatMirrored},
		ceph.PackageVersion:               {class: formatMirrored},
		ceph.ImageVersion:                 {class: formatMirrored},
		ceph.SMBVersion:                   {class: formatMirrored},
		ceph.SMBEvidenceVersion:           {class: formatMirrored},
		installation.TreeEvidenceVersion:  {class: formatMirrored},
		mirrorfill.FilesEvidenceVersion:   {class: formatMirrored},
		mirrorfill.ImagesEvidenceVersion:  {class: formatMirrored},
		mirrorfill.ReleaseEvidenceVersion: {class: formatMirrored},
		hardware.EvidenceVersion:          {class: formatMirrored},
		ceph.ReplicationVersion:           {class: formatMirrored},
		ceph.ReplicationEvidenceVersion:   {class: formatMirrored},
		// The request versions each role refuses unless its request names.
		libvirt.HostRequestVersion:     {class: formatMirrored},
		libvirt.MachineRequestVersion:  {class: formatMirrored},
		baremetal.RequestVersion:       {class: formatMirrored},
		kubevirt.HostRequestVersion:    {class: formatMirrored},
		kubevirt.MachineRequestVersion: {class: formatMirrored},
		// The lend a hosted KubeVirt provider's runs take their access from:
		// its request and evidence, which the host and machine digests pin.
		kubevirt.LendVersion:                 {class: formatMirrored},
		kubevirt.LendEvidenceVersion:         {class: formatMirrored},
		installation.TreeImplementation:      {class: formatMirrored},
		mirrorfill.FilesImplementation:       {class: formatMirrored},
		mirrorfill.ImagesImplementation:      {class: formatMirrored},
		mirrorfill.ReleaseImplementation:     {class: formatMirrored},
		hardware.Implementation:              {class: formatMirrored},
		diskdiscovery.DiscoveryVersion:       {class: formatMirrored},
		diskselection.Version:                {class: formatMirrored},
		installation.RequestVersion:          {class: formatMirrored},
		physicalerase.EraseRequestVersion:    {class: formatMirrored},
		hostfirewall.FirewallImplementation:  {class: formatMirrored},
		hostfirewall.FirewallEvidenceVersion: {class: formatMirrored},
		agentinstall.MediaRequestVersion:     {class: formatMirrored},
		agentinstall.InstallRequestVersion:   {class: formatMirrored},
		artifactserver.RequestVersion:        {class: formatMirrored},
		managedservice.RequestVersion:        {class: formatMirrored},
		// Power is no plan block: each run binds its request to the power
		// content digest these implementations feed, and nothing is retained.
		power.RequestVersion:     {class: formatMirrored},
		power.ReadRequestVersion: {class: formatMirrored},

		"controller-prerequisites-v1": {class: formatController, reason: "the controller stage's request, which setup applies and no plan block retains"},
	}
	for literal, format := range automationIdentities() {
		if _, twice := formats[literal]; twice {
			panic(literal + " is classified twice")
		}
		formats[literal] = format
	}
	return formats
}

// automationIdentities classifies the literals naming a Bootwright host path,
// name prefix or mark (TestEveryAutomationVersionLiteralIsClassified scans
// them): the exact list of values a removal may read from the build in hand
// rather than from its frozen request, and why every other one is safe.
func automationIdentities() map[string]automationFormat {
	core, host := ceph.Implementation, ceph.HostImplementation
	media, install := agentinstall.MediaImplementation, agentinstall.InstallImplementation
	addon, network := instance.Implementation, networking.Implementation
	anaconda, tree, erase := installation.Implementation, installation.TreeImplementation, physicalerase.EraseImplementation
	scratch := transient("a temporary name the call that creates it removes or renames before it returns")
	inProcess := transient("a name the plugin gives a module it loads into its own process")
	eraseRuntime := transient("the erase environment's RAM-only runtime, which exists only while that boot runs")
	scriptName := transient("the $0 word of a fixed shell probe")
	squidACL := validated("the ACL names the live Squid projector recognizes in a verified startup configuration")
	identities := map[string]automationFormat{
		"bootwright.":                                 validated("the reserved vSphere option prefix rejected on source templates"),
		"bootwright_clients":                          squidACL,
		"bootwright_destination_":                     squidACL,
		"bootwright_link_local_destinations":          squidACL,
		"bootwright_local_destinations":               squidACL,
		"bootwright_port_":                            squidACL,
		"bootwright_port_web":                         squidACL,
		"bootwright.bootISO":                          fixedBy(kindMark, "the Machine boot order is temporarily set to its published installer", vsphere.Implementation, installation.Implementation),
		"bootwright.cloneRoot":                        fixedBy(kindProof, "the independent clone root before target customization", vsphere.Implementation),
		"bootwright.removed":                          fixedBy(kindProof, "the original disk retirement receipt", vsphere.Implementation),
		"bootwright.templateRoot":                     fixedBy(kindProof, "the source identity and content revision carried in the clone request", vsphere.Implementation),
		"bootwright.disks":                            fixedBy(kindProof, "the VM option holding the original disk receipts", vsphere.Implementation),
		"bootwright.media":                            fixedBy(kindProof, "the VM option holding the staged private media receipt", vsphere.Implementation, installation.Implementation),
		"bootwright.operation":                        fixedBy(kindMark, "the VM creation block identity option", vsphere.Implementation),
		"bootwright.substrate.vsphere.incarnation-v1": fixedBy(kindMark, "the domain of the vSphere VM and media incarnation mark", vsphere.Implementation),
		"bootwright.owner":                            fixedBy(kindMark, "the VM context, Machine and operation owner option", vsphere.Implementation, installation.Implementation),
		"bootwright.seed":                             fixedBy(kindProof, "the VM option holding the clone seed identity", vsphere.Implementation, installation.Implementation),
		"/.bootwright-boot-handoff":                   fixedBy(kindMark, "the guarded installation's durable pre-insert marker", anaconda),
		"/bootwright-discovery/drivers.sh":            transient("fixed RAM-only bounded driver bootstrap"),
		"bootwright-discovery/drivers.sh":             transient("initramfs driver bootstrap archive member"),
		"/etc/.bootwright-discovery-resolv":           transient("atomic RAM-only resolver configuration stage"),
		"Bootwright discovery":                        transient("fixed secret-free console phase prefix"),
		"/bootwright-discovery/.":                     transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		"/bootwright-discovery/no-fallback":           transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		"/dev/bootwright-discovery-no-root":           transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		"Bootwright discovery refused":                transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		"bootwright-discovery/":                       transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		"bootwright-no-filesystem":                    transient("a RAM-only inventory bootstrap name, message or ephemeral certificate subject; no later removal reads it"),
		".bootwright-carrier-":                        transient("the hidden stage of one atomic carrier policy publication, removed on failure"),
		"90-bootwright-%s-%s-vlan-carrier.conf":       fixedBy(kindPlace, "the owned policy filename under the pinned NetworkManager conf.d directory", libvirt.HostImplementation),
		"device-bootwright-":                          fixedBy(kindMark, "the exact policy section prefix parsed to prove ownership", libvirt.HostImplementation),
		"device-bootwright-%s":                        fixedBy(kindMark, "the policy section template published from the frozen leg UUID", libvirt.HostImplementation),
		"bootwright.cluster-objects.owner-v1":         fixedBy(kindMark, "the domain an applied object's owner annotation is derived under", addon, network),
		"bootwright.io/ownership-id": fixedBy(kindMark, "the exact context incarnation on a VirtualMachine, its DataVolumes and its seed Secret",
			kubevirt.MachineImplementation, kubevirt.RootResetImplementation, installation.Implementation),
		"bootwright.io/owner": fixedBy(kindMark, "the annotation key of an applied object's owner mark",
			addon, network, kubevirt.MachineImplementation, installation.Implementation),
		"bootwright.substrate.kubevirt.owner-v1": fixedBy(kindMark, "the domain used for the owner annotation of a VirtualMachine, its DataVolumes and its seed Secret",
			kubevirt.MachineImplementation, installation.Implementation),
		"bootwright.substrate.kubevirt.name-v1":   fixedBy(kindPlace, "the domain a VirtualMachine's name is derived under from its context and Machine", kubevirt.MachineImplementation, kubevirt.RootResetImplementation),
		"bootwright.io/context":                   fixedBy(kindMark, "the label naming the context a VirtualMachine was realized for", kubevirt.MachineImplementation, kubevirt.RootResetImplementation),
		"bootwright.io/machine":                   fixedBy(kindMark, "the label naming the Machine a VirtualMachine realizes", kubevirt.MachineImplementation, kubevirt.RootResetImplementation),
		"bootwright.io/media-identity":            fixedBy(kindProof, "the annotation naming the media an upload DataVolume holds", kubevirt.MachineImplementation),
		"bootwright.io/lend":                      fixedBy(kindMark, "the label marking a per-lend Secret a lent host token is bound to, whose value is that token's lifetime", kubevirt.HostImplementation, kubevirt.MachineImplementation, install),
		"bootwright.io/root-reset":                fixedBy(kindMark, "the annotation naming the staged destroy, step and recreated root DataVolume of a kept VirtualMachine's root disk reset", kubevirt.RootResetImplementation),
		"bootwright.io/spread":                    fixedBy(kindPlace, "the template label one cluster role's VirtualMachines prefer distinct host nodes by", kubevirt.MachineImplementation),
		"bootwright-":                             fixedBy(kindPlace, "the prefix of the server-side apply field manager and of the install's wildcard DNS label", addon, network, install),
		"bootwright-cluster-install":              fixedBy(kindPlace, "the field manager of the JSON patch that places a completed cluster's node labels and taints", install),
		"bootwright-owner":                        fixedBy(kindMark, "the key of the owner mark on a Ceph resource", core, ceph.ConsumerImplementation, ceph.SMBImplementation, ceph.ReplicationImplementation),
		"bootwright:":                             fixedBy(kindMark, "the comment prefix that marks the cluster's authorized SSH key line as this owner's", core),
		".bootwright-registry-":                   fixedBy(kindMark, "the anchor naming the registry credential this owner placed", core),
		"bootwright-managed-export":               fixedBy(kindMark, "the argument the published handoff ConfigMap names the export by", ceph.ConsumerImplementation),
		"bootwright-bound:":                       fixedBy(kindProof, "the placeholder a stored service spec holds where a bound secret goes", core),
		"bootwright-bound:/spec/ssl_cert":         fixedBy(kindProof, "the placeholder a stored gateway spec holds for its bound certificate", core),
		"bootwright-bound:/spec/ssl_key":          fixedBy(kindProof, "the placeholder a stored gateway spec holds for its bound key", core),
		"bootwright.storage-export.principal-v1":  fixedBy(kindPlace, "the domain the export's principal name is derived under", ceph.ConsumerImplementation),
		"/var/lib/bootwright/ceph":                fixedBy(kindPlace, "the root of the cluster's tunnel, custody and native records on each host, which the export, SMB, sign-on and replication workers read and write under", core, ceph.ConsumerImplementation, ceph.SMBImplementation, ceph.SignOnImplementation, ceph.ReplicationImplementation),
		"/var/lib/bootwright/ceph-host":           fixedBy(kindPlace, "the root of the host's runtime profile", host, core),
		"/var/lib/bootwright/ceph-packages":       fixedBy(kindPlace, "the root of the host's package records", host),
		"/run/bootwright-ceph-ssh":                fixedBy(kindPlace, "the tunnel's mount point inside the cluster's containers", core),
		".bootwright-cephadm-":                    fixedBy(kindPlace, "the prefix of the staged cephadm name the host cache record holds", core),
		"05-bootwright-ceph-":                     fixedBy(kindPlace, "the prefix of the sshd policy include the cluster owns", core),
		"90-bootwright-ceph-":                     fixedBy(kindPlace, "the prefix of the podman engine route drop-in the cluster owns", core),
		"Bootwright: this host":                   fixedBy(kindMark, "the header line of the podman engine route drop-in, part of the bytes its record proves", core),
		".bootwright-tree-identity":               fixedBy(kindProof, "the identity file a published package tree carries", tree, anaconda, host),
		"/.bootwright-tree-identity":              fixedBy(kindProof, "the identity file a published package tree carries", tree),
		"bootwright-media.json":                   fixedBy(kindProof, "the receipt the published boot media carries", media),
		"/bootwright-media.json":                  fixedBy(kindProof, "the receipt the published boot media carries", media),
		".bootwright-booted":                      fixedBy(kindProof, "the marker the install leaves once its nodes booted the media", media, install),
		"/.bootwright-booted":                     fixedBy(kindProof, "the marker the install leaves once its nodes booted the media", install),
		".bootwright-inserted-":                   fixedBy(kindProof, "the prefix of the record the install writes before a node's insert", install),
		"/.bootwright-inserted-":                  fixedBy(kindProof, "the prefix of the record the install writes before a node's insert", install),
		"/.bootwright-agent-handoff-":             fixedBy(kindProof, "the prefix of the durable marker before a Linux-preflight node may power on into Agent media", install),
		"bootwright/containercluster/identity/v1": fixedBy(kindProof, "the domain the installed cluster's identity is derived under", install),
		".bootwright-kubeconfig":                  fixedBy(kindPlace, "the kept copy of the installer's kubeconfig in the work root", install),
		"/.bootwright-kubeconfig":                 fixedBy(kindPlace, "the kept copy of the installer's kubeconfig in the work root", media, install),
		"/etc/bootwright/cloud-init-instance":     fixedBy(kindProof, "the per-clone first-boot receipt bound to the instance, request and guest machine ID", anaconda),
		"bootwright-cloud-init":                   scriptName,
		"bootwright-clone-root":                   scriptName,
		"/etc/bootwright":                         fixedBy(kindPlace, "the guest directory of the registration and update records", anaconda),
		"/etc/bootwright/registration.json":       fixedBy(kindProof, "the registration record the unregistration reads", anaconda),
		"/etc/bootwright/provided":                fixedBy(kindPlace, "the root of the provided-host records each provided step keeps per original apply and block", providedregistration.Implementation, providedtime.Implementation, providedupdate.Implementation),
		"provided-ledger-v1":                      persistedBy(providedregistration.Implementation, providedtime.Implementation, providedupdate.Implementation),
		"Bootwright":                              {class: formatDocumentation, reason: "prose in a docstring or module documentation"},
		"Bootwright apply left":                   {class: formatDocumentation, reason: "prose in a docstring or module documentation"},
		"Bootwright record":                       {class: formatDocumentation, reason: "prose in a docstring or module documentation"},
		"/etc/bootwright/provided-updates":        fixedBy(kindPlace, "the root of the operation-owned provided OS update receipts", providedupdate.Implementation),
		"bootwright-provided-update:":             fixedBy(kindMark, "the DNF history comment identifying an operation-owned update transaction", providedupdate.Implementation),
		"bootwright_release_policy":               fixedBy(kindPlace, "the name of the persistent DNF release policy plugin and its package list in the native DNF plugin directory", providedupdate.Implementation),
		"bootwright-owned:":                       fixedBy(kindMark, "the ownership line a published DNF release policy plugin carries, without which a same-named plugin is foreign", providedupdate.Implementation),
		"bootwright-tree-":                        fixedBy(kindMark, "the prefix of the transient hosted DVD repository IDs a metadata refusal names", providedupdate.Implementation),
		"bootwright-tree-baseos":                  fixedBy(kindPlace, "the transient repository ID of the pinned hosted DVD's BaseOS, added to one DNF Base only", providedupdate.Implementation),
		"bootwright-tree-appstream":               fixedBy(kindPlace, "the transient repository ID of the pinned hosted DVD's AppStream, added to one DNF Base only", providedupdate.Implementation),
		"/etc/bootwright/update.json":             fixedBy(kindProof, "the update record the update worker resumes from and an observation reads", anaconda),
		"/etc/bootwright/root-wwn":                fixedBy(kindProof, "the WWN a root disk declared by serial number reported to the installer, which the completion and an observation read", anaconda),
		"/etc/rhsm/ca/bootwright-satellite.pem":   fixedBy(kindPlace, "the Satellite CA bundle the registration worker writes and rhsm.conf names", anaconda, providedregistration.Implementation),
		".bootwright-satellite.pem.tmp":           fixedBy(kindPlace, "the stage the registration worker renames onto the Satellite CA bundle", anaconda, providedregistration.Implementation),
		"/var/lib/bootwright-hosted":              fixedBy(kindPlace, "the hosted root the Machine's controller state, the installation's work area and the erase's per-operation area lie beneath", libvirt.MachineImplementation, anaconda, erase),
		"/run/bootwright":                         fixedBy(kindPlace, "the root-only runtime directory of the installed machine's network convergence and of host locks", anaconda),
		"bootwright-network-apply.service":        fixedBy(kindPlace, "the installed machine's network convergence unit", anaconda),
		"bootwright.erase=1":                      fixedBy(kindProof, "the kernel argument that proves the booted environment is the erase environment", erase),
		"/run/bootwright/lease": fixedBy(kindPlace, "the root-only area of the remote run leases every Ceph worker holds for its life", core, host,
			ceph.KeptImplementation, ceph.KeptHostImplementation, ceph.ConsumerImplementation, ceph.SMBImplementation, ceph.SignOnImplementation,
			ceph.ReplicationImplementation),

		"/run/bootwright-bootstrap":              transient("the clone guest's first-boot scratch directory"),
		"/run/bootwright-bootstrap/ca.pem":       transient("the public trust anchor of the first-boot private fetch"),
		"/run/bootwright-bootstrap/expected.pub": transient("the public host key the first-boot fetch must match"),
		"/run/bootwright-bootstrap/fetch.conf":   transient("the owner-only fetch configuration discarded after the fetch"),
		"/run/bootwright-bootstrap/host.key":     transient("the staged private host key discarded after installation"),
		"/run/bootwright-bootstrap/marker":       transient("the first-boot marker before it reaches its durable guest path"),
		"bootwright-bootstrap":                   transient("the static name of the guest's first-boot shell invocation"),
		"/var/lib/bootwright":                    fixedBy(kindPlace, "the clone guest's marker directory", kubevirt.MachineImplementation),
		"/var/lib/bootwright/template-bootstrap": fixedBy(kindProof, "the guest marker compared over pinned SSH after first boot", kubevirt.MachineImplementation),

		"/var/lib/bootwright-hosted/":                validated("the hosted root every service content root, package tree, publication and cluster work root a request names must lie beneath"),
		"bootwright-hosted":                          validated("the hosted root's name a service content root's normal form requires"),
		"/var/lib/bootwright-staging/runs":           validated("the private parent every runner-issued run scratch must lie directly beneath"),
		"/var/lib/libvirt/images/bootwright/":        validated("the media pool path every libvirt request must name"),
		"/etc/bootwright/install-marker.json":        validated("the marker path every installation request must name, and the guest agent may read"),
		"/etc/bootwright/host-key.pub":               validated("the host key path every installation request must name, and the guest agent may read"),
		"/etc/bootwright/network.yml":                validated("the network document path every installation request must name"),
		"/etc/bootwright/network-marker.json":        validated("the network marker path every installation request must name"),
		"/etc/bootwright/rgw-ldap-bind":              validated("the bind password mount path every LDAP object gateway request must name"),
		"/etc/bootwright/rgw-ldap-ca.pem":            validated("the CA bundle mount path an LDAP object gateway request with a trust bundle must name"),
		"bootwright-%s-%s-firewalld-ready.service":   validated("the readiness unit name a libvirt host request must carry"),
		"bootwright-%s-%s-vlan-refusal.service":      validated("the VLAN refusal unit name a libvirt host request must carry"),
		"bootwright-%s-%s":                           validated("the VLAN leg connection name a libvirt host request must carry"),
		"bootwright-%s-%s-trunk-%s":                  validated("the trunk connection name a libvirt host request must carry"),
		"bootwright-%s-":                             validated("the prefix of the keyfiles of one context the libvirt host scans for owned connections its request no longer freezes, each proved by its full identity"),
		"bootwright.substrate.libvirt.connection-v1": fixedBy(kindMark, "the derivation domain of a NetworkManager connection's UUID, which the libvirt host recomputes to prove an owned connection its request no longer freezes", libvirt.HostImplementation),
		"bootwright-%s-%s-routing.service":           validated("the routing unit name a libvirt host request must carry"),
		"/etc/bootwright/routing":                    fixedBy(kindPlace, "the directory of the routing unit's owned ruleset file, which the libvirt host writes, proves and removes beside the unit", libvirt.HostImplementation),
		"bootwright.io.ownership-id":                 fixedBy(kindMark, "the keyfile user data key naming the exact context incarnation", libvirt.HostImplementation),
		"/var/lib/libvirt/images/bootwright":         fixedBy(kindPlace, "the pinned root for marked libvirt storage directories", libvirt.HostImplementation, libvirt.MachineImplementation, libvirt.RootResetImplementation),
		"bootwright-%s-%s-vmedia":                    fixedBy(kindPlace, "the pool name re-derived from the frozen context and provider", libvirt.HostImplementation),
		"bootwright.io.context":                      fixedBy(kindMark, "the keyfile user data key naming the context a NetworkManager trunk or VLAN leg belongs to", libvirt.HostImplementation),
		"bootwright.io.network":                      fixedBy(kindMark, "the keyfile user data key naming the Network of a VLAN leg or the bridge of a trunk", libvirt.HostImplementation),
		"bootwright.io.provider":                     fixedBy(kindMark, "the keyfile user data key naming the provider a NetworkManager trunk or VLAN leg belongs to", libvirt.HostImplementation),
		"bootwright.io.role":                         fixedBy(kindMark, "the keyfile user data key saying whether a NetworkManager connection is a trunk or a VLAN leg", libvirt.HostImplementation),

		"/var/lib/bootwright/host-packages": fixedBy(kindPlace, "the root-only directory of each provider's package attempt records, which its removal releases", libvirt.HostImplementation),
		"/var/lib/bootwright/host-settings": fixedBy(kindPlace, "the root-only directory of the forwarding value a routing table found, which its removal releases", libvirt.HostImplementation),
		"host-packages-attempt-v1":          persistedBy(libvirt.HostImplementation),
		"host-setting-prior-v1":             persistedBy(libvirt.HostImplementation),

		"/var/lib/bootwright/media":  {class: formatController, reason: "the controller's media store; a block reads media by the name its request carries"},
		"/var/lib/bootwright/media/": {class: formatController, reason: "the controller's media store; a block reads media by the name its request carries"},

		"bootwright":                                        transient("the user of a parser-only SSH option set the host probe never dials"),
		"bootwright_native_cephadm":                         inProcess,
		"bootwright_tunnel_route":                           inProcess,
		"bootwright-ceph-bootstrap:":                        transient("the tag prefix for one pinned bootstrap call's advisory progress"),
		"bootwright_ceph_live_bootstrap_progress":           transient("the fixed Ceph apply task's opt-in for controller-side progress"),
		"<bootwright-fixed-":                                inProcess,
		"/bootwright/core/plugins/":                         inProcess,
		"bootwright_node_%03d":                              transient("the inventory alias the runner gives each node within one run"),
		".bootwright-":                                      scratch,
		".bootwright-unit-%s-":                              scratch,
		".bootwright-manifest-stage-":                       scratch,
		".bootwright-pending-":                              fixedBy(kindPlace, "the hidden file beside a redefined VLAN leg's keyfile naming the old device every later apply proves gone", libvirt.HostImplementation),
		"bootwright-ceph-":                                  scratch,
		"bootwright-ceph-packages-":                         scratch,
		"bootwright-host-probe-":                            scratch,
		"bootwright-route-probe-":                           scratch,
		"bootwright-scratch-":                               transient("the per-run scratch directory the runner creates and removes"),
		".bootwright-remote-staging-":                       scratch,
		"bootwright-remote-scratch":                         transient("the mark of run scratch a role creates over SSH, removed with that scratch by its issuer"),
		"/.bootwright-build":                                transient("the work area's private directory one image build lends its trust bundles and client wrapper in, removed by the same build"),
		"/run/bootwright-ceph-route":                        transient("the route probe's synthetic root, removed by the call that made it"),
		"bootwright-route":                                  transient("the route probe's synthetic account, removed by the call that made it"),
		"bootwright-probe":                                  transient("the host name of a probe container the same call removes"),
		"bootwright.ceph.host.probe=":                       transient("the label of a probe container the same call removes"),
		"/run/bootwright-label":                             transient("the label probe's mount inside its own container"),
		"/run/bootwright-label/proof":                       transient("the label probe's file inside its own container"),
		"bootwright-fips":                                   scriptName,
		"bootwright-network":                                scriptName,
		"bootwright-os-release":                             scriptName,
		"bootwright-root-encryption":                        scriptName,
		"bootwright-selinux":                                scriptName,
		"bootwright-selinux-converge":                       scriptName,
		"$6$bootwright$*":                                   eraseRuntime,
		"$6$bootwright$*:1:0:99999:7:::":                    transient("the discovery RAM boot's locked root shadow entry, which exists only while that boot runs"),
		"/run/bootwright-erase":                             eraseRuntime,
		"/run/bootwright-erase/authorized_keys":             eraseRuntime,
		"/run/bootwright-erase/host-key":                    eraseRuntime,
		"/run/bootwright-erase/runtime.py":                  eraseRuntime,
		"/run/bootwright-erase/sshd.pid":                    eraseRuntime,
		"/run/bootwright-erase/sshd_config":                 eraseRuntime,
		"/run/systemd/system/bootwright-erase-sshd.service": eraseRuntime,
		"/run/systemd/system/bootwright-erase.service":      eraseRuntime,
		"bootwright-erase-sshd.service":                     eraseRuntime,
		"bootwright-erase.service":                          eraseRuntime,
		"bootwright-erase-":                                 eraseRuntime,
		"bootwright-erase-port-":                            eraseRuntime,

		"//github.com/crmarques/bootwright": {class: formatDocumentation, reason: "the collection's repository URL in galaxy.yml"},
		"bootwright-lab-rhel-01":            {class: formatDocumentation, reason: "a domain name in guest_agent_read's EXAMPLES"},
	}
	for literal, format := range automationCapitalized() {
		identities[literal] = format
	}
	return identities
}

// automationCapitalized classifies the capitalized Bootwright tokens. The
// readiness unit's header lines are a mark: the libvirt host proves the unit
// its own by comparing the whole unit's bytes.
func automationCapitalized() map[string]automationFormat {
	readiness := fixedBy(kindMark, "a header line of the firewall readiness unit, whose exact bytes prove the unit the libvirt host's own", libvirt.HostImplementation)
	prose := automationFormat{class: formatDocumentation, reason: "prose in a docstring, module documentation or a message"}
	description := automationFormat{class: formatDocumentation, reason: "the Description of a unit the role writes from its template, which no run reads back"}
	eraseRuntime := transient("the erase environment's RAM-only runtime, which exists only while that boot runs")
	kickstart := transient("a placeholder the role replaces in the kickstart it renders in the same run")
	return map[string]automationFormat{
		"Bootwright owned readiness barrier":                readiness,
		"Bootwright owned VLAN refusal":                     fixedBy(kindMark, "the header line of the VLAN refusal unit, which the libvirt host reads to prove the unit its own", libvirt.HostImplementation),
		"Description=Bootwright refuses host routing":       description,
		"Bootwright owned VLAN carrier":                     fixedBy(kindMark, "the canonical ownership header of the provider VLAN carrier policy", libvirt.HostImplementation),
		"Bootwright carrier reload":                         fixedBy(kindMark, "the pending apply or removal reload comment in the owned carrier policy", libvirt.HostImplementation),
		"Bootwright owned routing":                          fixedBy(kindMark, "the header line of the routing unit and the comment of its nftables table, which the libvirt host reads to prove both its own", libvirt.HostImplementation),
		"Description=Bootwright routes and isolates":        description,
		"Description=Bootwright managed network firewall":   readiness,
		"SSH-2.0-BootwrightRoute":                           transient("the banner the route probe's control channel sends and checks within one call"),
		"CN=Bootwright ephemeral pull broker":               transient("the subject of the pull broker's certificate, made and discarded within one run"),
		"Bootwright-Controller/1":                           transient("the controller download's User-Agent"),
		"_BOOTWRIGHT_SOURCE":                                transient("the attribute that carries a helper's source into the worker process within one call"),
		"BOOTWRIGHT_STOP_RECORD":                            transient("the environment marker the lifecycle runner sets for one adapter run's stopped record"),
		"._BOOTWRIGHT_SOURCE":                               transient("the attribute that carries a helper's source into the worker process within one call"),
		"@@BOOTWRIGHT_INSTALLER_UUID@@":                     kickstart,
		"@@BOOTWRIGHT_VOLUME_WWN@@":                         kickstart,
		"@@BOOTWRIGHT_VOLUME_SIZE@@":                        kickstart,
		"@@BOOTWRIGHT_MARKER@@":                             kickstart,
		"@@BOOTWRIGHT_AUTHORIZED_KEY@@":                     kickstart,
		"@@BOOTWRIGHT_PRIVATE_URL@@":                        kickstart,
		"@@BOOTWRIGHT_REQUEST_DIGEST@@":                     kickstart,
		"@@BOOTWRIGHT_ARTIFACT_CERTIFICATE@@":               kickstart,
		"@@BOOTWRIGHT_PACKAGE_TREE_CERTIFICATE@@":           kickstart,
		"BOOTWRIGHT_ERASE_DATA":                             eraseRuntime,
		"BOOTWRIGHT_ERASE_SSH_UNIT":                         eraseRuntime,
		"BOOTWRIGHT_ERASE_UNIT":                             eraseRuntime,
		"Description=Bootwright RAM receipt transport":      eraseRuntime,
		"Description=Bootwright authorized offline logical": eraseRuntime,
		"Description=Bootwright managed artifact server":    description,
		"Description=Bootwright managed name resolution":    description,
		"Description=Bootwright managed proxy":              description,
		"Description=Bootwright managed registry":           description,
		"Description=Bootwright managed time service":       description,
		"Description=Bootwright management controller for":  description,
		"Bootwright contributors":                           {class: formatDocumentation, reason: "the author line of galaxy.yml and of each module's documentation"},
		"Bootwright capability adapters":                    {class: formatDocumentation, reason: "the collection description in galaxy.yml"},
		"Bootwright changed it":                             prose,
		"BOOTWRIGHT":                                        prose,
		"Bootwright addition":                               prose,
		"Bootwright bootstrap transaction":                  prose,
		"Bootwright cannot read":                            prose,
		"Bootwright coordinates":                            prose,
		"Bootwright does not realize":                       prose,
		"Bootwright installation publishes":                 prose,
		"Bootwright libvirt provider host":                  prose,
		"Bootwright local repository":                       prose,
		"Bootwright managed network service":                prose,
		"Bootwright never pins that":                        prose,
		"Bootwright writes atomically and":                  prose,
		"Bootwright neither installs nor":                   prose,
		"Bootwright never installs it":                      prose,
		"Bootwright process":                                prose,
		"Bootwright process reads":                          prose,
		"Bootwright proves the tool":                        prose,
		"Bootwright retains it":                             prose,
		"Bootwright sets a default":                         prose,
		"Bootwright sets is one":                            prose,
		"Bootwright uses":                                   prose,
		"Bootwright virtual machine and":                    prose,
		"Bootwright-managed operating system and":           prose,
		"Bootwright-managed host exactly as":                prose,
		"ceph-preflight-attempt-v1":                         persistedBy(ceph.HostImplementation),
	}
}

// formatSelfHealing is a store format Go code writes and reads itself: another
// build's copy is discarded by setup after confirmation and refuses a launch
// naming setup, so it versions no implementation's contract (D152.9).
// formatRuntimeIdentity is a digest domain the setup receipt records: a moved
// one names another runtime, which setup prepares beside the old (D152.7).
const (
	formatSelfHealing     = "self-healing"
	formatRuntimeIdentity = "runtime-identity"
)

// storeFormats classifies the versioned formats the store persists outside
// any implementation's automation, by how another build's copy is met.
func storeFormats() map[string]string {
	return map[string]string{
		prerequisites.SetupStateFormat:     formatSelfHealing,
		runtimelock.Format:                 formatRuntimeIdentity,
		prerequisites.RuntimeFormat:        formatRuntimeIdentity,
		prerequisites.RuntimeClosureFormat: formatRuntimeIdentity,
	}
}

// TestEveryStoreFormatIsClassified holds each store format to a versioned
// name no automation literal also claims, so a moved setup format is a new,
// classified literal rather than a silent reuse.
func TestEveryStoreFormatIsClassified(t *testing.T) {
	t.Parallel()
	versioned := regexp.MustCompile(`-v[0-9]+$`)
	automation := automationFormats()
	for literal, class := range storeFormats() {
		if !versioned.MatchString(literal) {
			t.Errorf("store format %q does not end in a version", literal)
		}
		if class != formatSelfHealing && class != formatRuntimeIdentity {
			t.Errorf("store format %q has class %q, want %q or %q", literal, class, formatSelfHealing, formatRuntimeIdentity)
		}
		if _, claimed := automation[literal]; claimed {
			t.Errorf("store format %q is also classified as an automation literal", literal)
		}
	}
	for literal, want := range map[string]string{
		prerequisites.SetupStateFormat:     "bootwright.setup-state-v1",
		runtimelock.Format:                 "bootwright.controller.runtime-lock-v1",
		prerequisites.RuntimeFormat:        "bootwright.controller.runtime-v1",
		prerequisites.RuntimeClosureFormat: "bootwright.controller.execution-closure-v1",
	} {
		if literal != want {
			t.Errorf("the store format %q moved to %q: classify the new literal", want, literal)
		}
	}
}

const automationCollection = "collections/ansible_collections/bootwright/core/"

var (
	automationTexts  = []string{".py", ".yml", ".yaml", ".j2"}
	versionedLiteral = regexp.MustCompile(`"([^"\\\n]*-v[0-9]+)(?:\\[nrt0])?"|'([^'\\\n]*-v[0-9]+)(?:\\[nrt0])?'`)
	// plainVersionedLiteral is a YAML scalar written without quotes, as a
	// mapping value or a list item.
	plainVersionedLiteral = regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]+)?(?:[A-Za-z0-9_.-]+:[ \t]+)?([A-Za-z0-9][A-Za-z0-9._]*(?:-[A-Za-z0-9_.]+)*-v[0-9]+)[ \t]*(?:#.*)?$`)
	// identityLiteral is a token, quoted or not, naming a bootwright.io URI or
	// key, a host path with bootwright in it, a name, prefix or mark beginning
	// with bootwright and a separator, or a quoted bootwright name.
	identityLiteral = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.%{/$<-])(https://bootwright\.io/[^\s"'\\]*|/[A-Za-z0-9._/%-]*bootwright[A-Za-z0-9._/%-]*|[A-Za-z0-9_%$<-]*\.?bootwright[-.:=$/][A-Za-z0-9._/%:=$*-]*)|["'](bootwright(?:_[A-Za-z0-9_%]*)?)["']`)
	// capitalLiteral is a capitalized Bootwright or BOOTWRIGHT token, with the
	// characters joined to it and up to three following words, such as a unit
	// header, a banner, a certificate subject, a heredoc delimiter or prose.
	capitalLiteral = regexp.MustCompile(`[A-Za-z0-9_.@=-]*(?:Bootwright|BOOTWRIGHT)[A-Za-z0-9_./:=@-]*(?: [A-Za-z][A-Za-z0-9-]*){0,3}`)
	// unescaped turns a string escape into the separator it writes, so the
	// escape's letter never joins the capitalized token after it.
	unescaped = strings.NewReplacer(`\n`, " ", `\r`, " ", `\t`, " ")
)

// identityLiterals is every token of one file identityLiteral finds outside a
// comment line, except the collection's own module and package names.
func identityLiterals(text string) []string {
	var literals []string
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, match := range identityLiteral.FindAllStringSubmatch(line, -1) {
			literal := match[1] + match[2]
			if strings.HasPrefix(literal, "bootwright.core") || strings.Contains(literal, "ansible_collections.bootwright") {
				continue
			}
			literals = append(literals, literal)
		}
		literals = append(literals, capitalLiteral.FindAllString(unescaped.Replace(line), -1)...)
	}
	return literals
}

// automationLiterals is every quoted versioned literal, and every token
// naming a Bootwright host path, name prefix or mark, that the collection's
// embedded plugins, roles and playbooks carry, with the files that carry it,
// and the collection's automation files whose extension it does not read.
func automationLiterals() (map[string][]string, []string) {
	found := map[string][]string{}
	var unread []string
	assets := ansible.Automation()
	for _, name := range slices.Sorted(maps.Keys(assets)) {
		if !strings.HasPrefix(name, automationCollection) {
			continue
		}
		if !slices.Contains(automationTexts, filepath.Ext(name)) {
			unread = append(unread, name)
			continue
		}
		var literals []string
		for _, match := range versionedLiteral.FindAllStringSubmatch(string(assets[name]), -1) {
			literals = append(literals, match[1]+match[2])
		}
		if ext := filepath.Ext(name); ext == ".yml" || ext == ".yaml" {
			for _, match := range plainVersionedLiteral.FindAllStringSubmatch(string(assets[name]), -1) {
				literals = append(literals, match[1])
			}
		}
		literals = append(literals, identityLiterals(string(assets[name]))...)
		for _, literal := range literals {
			if !slices.Contains(found[literal], name) {
				found[literal] = append(found[literal], name)
			}
		}
	}
	return found, unread
}

// automationCarries is whether any of the collection's embedded automation files carries text.
func automationCarries(text string) bool {
	for name, content := range ansible.Automation() {
		if strings.HasPrefix(name, automationCollection) && strings.Contains(string(content), text) {
			return true
		}
	}
	return false
}

// TestEveryAutomationVersionLiteralIsClassified holds the classification of
// the quoted literals ending in a version, of the tokens naming a
// bootwright.io URI or key or a Bootwright host path, name prefix or mark, and
// of the capitalized Bootwright tokens, that the collection's automation files
// carry (.py, .yml, .yaml and .j2; any other extension fails it) exact, so a
// new or renamed format, place or mark cannot
// reach a host without saying whether it is part of an implementation's
// contract. It is also the guard that removal automation reads a target's
// identity only from the frozen request: every value it reads from the build
// in hand instead is a fixed literal naming its implementations, which their
// contract goldens list. A dynamically built value, or one naming no
// Bootwright token, is outside what it sees.
func TestEveryAutomationVersionLiteralIsClassified(t *testing.T) {
	t.Parallel()
	found, unread := automationLiterals()
	formats := automationFormats()
	if len(found) == 0 {
		t.Fatal("the embedded collection carries no versioned literal: the scan is broken")
	}
	for _, name := range unread {
		t.Errorf("%s is embedded automation the scan does not read: read its extension in automationTexts, or make it collection documentation", name)
	}
	for _, sentinel := range []string{"ceph-tunnel-v1", "addon-instance-evidence-v1", "cluster-network-evidence-v1", "/var/lib/bootwright/ceph", "bootwright.io/owner", "/var/lib/bootwright-hosted", "bootwright-network-apply.service"} {
		if _, ok := found[sentinel]; !ok {
			t.Errorf("the scan no longer finds %q: the scan is broken, or the literal moved and another sentinel must replace it", sentinel)
		}
	}
	implementations := map[string]bool{}
	for _, version := range append(contractVersions(), operationContractVersions()...) {
		implementations[version.implementation] = true
	}
	for _, literal := range slices.Sorted(maps.Keys(found)) {
		if _, ok := formats[literal]; !ok {
			t.Errorf("%q in %s is not classified: classify it in automationFormats or automationIdentities", literal, strings.Join(found[literal], ", "))
		}
	}
	developmentVersion := regexp.MustCompile(`[-/]v([0-9]+)$`)
	for _, literal := range slices.Sorted(maps.Keys(formats)) {
		format := formats[literal]
		if format.class == formatPersisted || format.class == formatMirrored || format.class == formatFixed {
			if match := developmentVersion.FindStringSubmatch(literal); match != nil && match[1] != "1" {
				t.Errorf("%q: development automation formats stay at 1", literal)
			}
		}
		if _, ok := found[literal]; !ok {
			t.Errorf("%q is classified but no embedded plugin or role carries it: stale classification, remove it", literal)
		}
		named := format.class == formatPersisted || format.class == formatFixed
		if named != (len(format.implementations) != 0) {
			t.Errorf("%q: only a persisted or fixed literal names implementations, and each names one", literal)
		}
		kinds := []string{kindMark, kindProof, kindPlace}
		switch format.class {
		case formatPersisted:
			kinds = append(kinds, "")
		case formatFixed:
		default:
			kinds = []string{""}
		}
		if !slices.Contains(kinds, format.kind) {
			t.Errorf("%q: a fixed literal is a mark, a proof or a place, and only a persisted one may also be one", literal)
		}
		if (format.reason == "") == slices.Contains([]string{formatTransient, formatController, formatFixed, formatValidated, formatDocumentation}, format.class) {
			t.Errorf("%q: a %s literal records its reason, and only it", literal, format.class)
		}
		for _, implementation := range format.implementations {
			if !implementations[implementation] {
				t.Errorf("%q names %s, which no contract version names", literal, implementation)
			}
		}
	}
}

// controllerOnlyPlaces are the host paths only the controller writes, which
// no embedded automation may carry, so a role can never take one over or
// collide with it: the per-boot root of lock holder records.
var controllerOnlyPlaces = map[string]string{
	contextfs.HolderRoot: "the per-boot root of the records that name a busy lock's holder",
}

// TestNoAutomationCarriesAControllerOnlyPlace holds the controller-only host
// paths out of the embedded collection, and holds each apart from every place
// the collection classifies.
func TestNoAutomationCarriesAControllerOnlyPlace(t *testing.T) {
	t.Parallel()
	found, _ := automationLiterals()
	formats := automationFormats()
	for place, reason := range controllerOnlyPlaces {
		if place != "/run/bootwright-holders" || reason == "" {
			t.Errorf("the controller-only place %q moved or lost its reason: review this row", place)
		}
		if automationCarries(strings.TrimPrefix(place, "/run/")) {
			t.Errorf("embedded automation carries the controller-only place %s", place)
		}
		for literal := range found {
			if strings.HasPrefix(literal, place) || strings.HasPrefix(place, literal+"/") {
				t.Errorf("the embedded literal %q overlaps the controller-only place %s", literal, place)
			}
		}
		if _, ok := formats[place]; ok {
			t.Errorf("the controller-only place %s is classified as automation", place)
		}
	}
}

// TestEveryImplementationContractMatchesItsGolden pins the current development
// contract. Intentional changes update the golden without moving its version;
// the pre-production policy promises no compatibility with earlier builds.
func TestEveryImplementationContractMatchesItsGolden(t *testing.T) {
	versions := contractVersions()
	recipes, identities := contractRecipes(), requestIdentities()
	sections, formats := map[string]map[string][]string{}, automationFormats()
	literals, _ := automationLiterals()
	for literal := range literals {
		format := formats[literal]
		section := map[string]string{kindMark: "mark-formats", kindProof: "proof-ids", kindPlace: "fixed-places"}[format.kind]
		for _, implementation := range format.implementations {
			if sections[implementation] == nil {
				sections[implementation] = map[string][]string{}
			}
			if format.class == formatPersisted {
				sections[implementation]["automation-formats"] = append(sections[implementation]["automation-formats"], literal)
			}
			if section != "" {
				sections[implementation][section] = append(sections[implementation][section], literal)
			}
		}
	}
	for implementation, proofs := range cephMarkerProofs() {
		if sections[implementation] == nil {
			sections[implementation] = map[string][]string{}
		}
		sections[implementation]["proof-ids"] = append(sections[implementation]["proof-ids"], proofs...)
	}
	records := contractRecordSections(t, buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}), operationContractVersions())
	directory := filepath.Join("testdata", "contracts")
	wanted := map[string]bool{}
	manifest := map[string]lifecycle.ExecutionContract{}
	for _, version := range append(versions, operationContractVersions()...) {
		name := version.implementation + ".golden"
		wanted[name] = true
		recipe, ok := recipes[version.implementation]
		if !ok || recipe.digest() != version.digest {
			t.Errorf("%s: its digest recipe does not reproduce its content digest: restate in contractRecipes exactly what its ContentDigest hashes", version.implementation)
			continue
		}
		if !contractIdentitiesInSchema(t, version, identities[version.implementation]) {
			continue
		}
		listed := sections[version.implementation]
		if listed == nil {
			listed = map[string][]string{}
		}
		listed["effect-pins"] = recipe.pins()
		listed["request-identity"] = identities[version.implementation]
		if listed["capability-contract"] = records[version.implementation]; len(listed["capability-contract"]) == 0 {
			t.Errorf("%s: no binding offers it and no capability contract names it as an operation contract", version.implementation)
		}
		text := contractText(version, recipe.requestVersionOf(), listed)
		contractHoldGolden(t, version, filepath.Join(directory, name), text)
		sum := sha256.Sum256([]byte(text))
		manifest[version.implementation] = lifecycle.ExecutionContract{ContentDigest: version.digest, Fingerprint: hex.EncodeToString(sum[:])}
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *update {
		if err := os.WriteFile("execution-contracts.json", data, 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		if string(executionManifest) != string(data) {
			t.Error("execution-contracts.json differs from the current contracts; regenerate with the contract golden guard -update")
		}
		// Planning uses the embedded manifest. Run it after recompiling a
		// regenerated manifest, not in the process that just wrote it.
		contractOfferedImplementations(t, versions)
	}
	entries, err := os.ReadDir(directory)
	if err != nil && !*update {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !wanted[entry.Name()] {
			t.Errorf("%s names no implementation a contract version names: remove it", filepath.Join(directory, entry.Name()))
		}
	}
}

// contractIdentitiesInSchema proves an implementation lists the request
// members that carry its effects' identity, and that each is one.
func contractIdentitiesInSchema(t *testing.T, version contractVersion, identities []string) bool {
	t.Helper()
	if len(identities) == 0 {
		t.Errorf("%s lists no request member carrying its effects' identity: add it to requestIdentities", version.implementation)
		return false
	}
	members := map[string]bool{}
	for _, line := range schemaFingerprint(version.request) {
		member, _, _ := strings.Cut(line, " ")
		members[member] = true
	}
	ok := true
	for _, identity := range identities {
		if !members[identity] {
			t.Errorf("%s names %s as a request identity member, which its request schema lacks", version.implementation, identity)
			ok = false
		}
	}
	return ok
}

// contractOfferedImplementations proves the versions name exactly the
// implementations the composition root offers, and each its digest as the
// real capability plans it on the examples the capability contract plans.
func contractOfferedImplementations(t *testing.T, versions []contractVersion) {
	t.Helper()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	offered, listed := map[string]bool{}, map[string]string{}
	for _, binding := range resolver.Bindings() {
		offered[binding.Implementation] = true
	}
	for _, version := range versions {
		if _, twice := listed[version.implementation]; twice {
			t.Errorf("%s is listed twice", version.implementation)
		}
		listed[version.implementation] = version.digest
		if !offered[version.implementation] {
			t.Errorf("%s is listed but the composition root offers no such implementation", version.implementation)
		}
	}
	for implementation := range offered {
		if _, ok := listed[implementation]; !ok {
			t.Errorf("%s is offered but has no contract version: add it to contractVersions", implementation)
		}
	}
	planned := map[string]bool{}
	examples := map[string]bool{}
	for _, row := range contractRows() {
		if examples[row.example] {
			continue
		}
		examples[row.example] = true
		for _, block := range contractExampleOf(t, resolver, runner, row.example).plan.Blocks {
			planned[block.Implementation] = true
			if digest, ok := listed[block.Implementation]; ok && block.ContentDigest != digest {
				t.Errorf("%s plans %s under content digest %s, not the %s its contract version names", block.Implementation, block.ID, block.ContentDigest, digest)
			}
		}
	}
	for implementation := range listed {
		if !planned[implementation] {
			t.Errorf("no example plans %s, so its contract digest is not held to what it plans", implementation)
		}
	}
}

// contractListSections are the sections that list values one per line.
var contractListSections = []string{"effect-pins", "request-identity", "request-schema", "evidence-schema", "capability-contract"}

func TestExecutionFingerprintIncludesOptionalSchemaAndPersistedContracts(t *testing.T) {
	t.Parallel()
	type original struct {
		Name string `json:"name"`
	}
	type extended struct {
		Name     string `json:"name"`
		Optional string `json:"optional,omitempty"`
	}
	type retyped struct {
		Name checkedName `json:"name"`
	}
	fingerprint := func(request, evidence reflect.Type, persisted string) [32]byte {
		contract := contractVersion{implementation: "fixture", digest: strings.Repeat("a", 64), request: request, evidence: evidence}
		return sha256.Sum256([]byte(contractText(contract, "fixture-v1", map[string][]string{"automation-formats": {persisted}})))
	}
	baseline := fingerprint(reflect.TypeFor[original](), reflect.TypeFor[original](), "saved-record-v1")
	for _, changed := range [][32]byte{
		fingerprint(reflect.TypeFor[extended](), reflect.TypeFor[original](), "saved-record-v1"),
		fingerprint(reflect.TypeFor[original](), reflect.TypeFor[extended](), "saved-record-v1"),
		fingerprint(reflect.TypeFor[original](), reflect.TypeFor[original](), "changed-saved-record-v1"),
		fingerprint(reflect.TypeFor[original](), reflect.TypeFor[retyped](), "saved-record-v1"),
	} {
		if changed == baseline {
			t.Fatal("a changed optional schema or persisted contract kept its execution fingerprint")
		}
	}
}

type checkedName string

func (c *checkedName) UnmarshalText(text []byte) error { *c = checkedName(text); return nil }

func contractText(version contractVersion, requestVersion string, listed map[string][]string) string {
	var text strings.Builder
	fmt.Fprintf(&text, "implementation: %s\ncontent-digest: %s\nrequest-version: %s\n", version.implementation, version.digest, requestVersion)
	for _, section := range []string{"automation-formats", "mark-formats", "proof-ids", "fixed-places"} {
		values := "none"
		if len(listed[section]) != 0 {
			values = strings.Join(slices.Sorted(slices.Values(listed[section])), ", ")
		}
		fmt.Fprintf(&text, "%s: %s\n", section, values)
	}
	listed["request-schema"], listed["evidence-schema"] = schemaFingerprint(version.request), schemaFingerprint(version.evidence)
	for _, section := range contractListSections {
		text.WriteString(section + ":\n")
		lines := listed[section]
		if len(lines) == 0 {
			lines = []string{"none"}
		}
		for _, line := range lines {
			text.WriteString("  " + line + "\n")
		}
	}
	return text.String()
}

func contractHoldGolden(t *testing.T, version contractVersion, path, text string) {
	t.Helper()
	golden, err := os.ReadFile(path)
	if err != nil {
		if !*update {
			t.Errorf("%s: %v; run with -update to write it", version.implementation, err)
			return
		}
		contractWriteGolden(t, path, text)
		return
	}
	if string(golden) == text {
		return
	}
	if !*update {
		t.Errorf("%s: its development contract changed; review and rerun with -update:\n%s", version.implementation, lineDiff(string(golden), text))
		return
	}
	contractWriteGolden(t, path, text)
}

func contractWriteGolden(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	schemaRawMessage    = reflect.TypeFor[json.RawMessage]()
	schemaJSONMarshaler = reflect.TypeFor[json.Marshaler]()
	schemaTextMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
	schemaTextReader    = reflect.TypeFor[encoding.TextUnmarshaler]()
	schemaJSONReader    = reflect.TypeFor[json.Unmarshaler]()
)

// schemaFingerprint is one line per field encoding/json writes for a value
// of t, in declared order: its path, kind and tag options. A nested struct
// names its Go type, so a type swap shows; raw JSON, interfaces and
// map[string]any are opaque leaves whose nested schema it never sees.
func schemaFingerprint(t reflect.Type) []string {
	if t == nil {
		return nil
	}
	walker := schemaWalker{visiting: map[reflect.Type]bool{}}
	walker.fields("", t)
	return walker.lines
}

type schemaWalker struct {
	lines    []string
	visiting map[reflect.Type]bool
}

func (w *schemaWalker) fields(path string, t reflect.Type) {
	if w.visiting[t] {
		w.lines = append(w.lines, path+" cycle "+t.String())
		return
	}
	w.visiting[t] = true
	defer delete(w.visiting, t)
	for index := range t.NumField() {
		field := t.Field(index)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		inner := field.Type
		if inner.Kind() == reflect.Pointer {
			inner = inner.Elem()
		}
		if field.Anonymous && name == "" && inner.Kind() == reflect.Struct {
			w.fields(path, inner)
			continue
		}
		if !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		line := path + name + " " + w.kind(field.Type)
		if options != "" {
			line += " " + strings.ReplaceAll(options, ",", " ")
		}
		w.lines = append(w.lines, line)
		w.nested(path+name, field.Type)
	}
}

// kind names how encoding/json writes a value of t.
func (w *schemaWalker) kind(t reflect.Type) string {
	switch {
	case t == schemaRawMessage || t.Kind() == reflect.Interface:
		return "opaque"
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.Interface:
		return "opaque"
	case t.Implements(schemaJSONMarshaler) || reflect.PointerTo(t).Implements(schemaJSONMarshaler):
		return "marshaler " + t.String()
	case t.Implements(schemaTextMarshaler) || reflect.PointerTo(t).Implements(schemaTextMarshaler):
		return "text " + t.String()
	case reflect.PointerTo(t).Implements(schemaTextReader) || reflect.PointerTo(t).Implements(schemaJSONReader):
		return "validated " + t.String()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + w.kind(t.Elem())
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && t.Kind() == reflect.Slice {
			return "bytes"
		}
		return "[]" + w.kind(t.Elem())
	case reflect.Map:
		return "map[" + t.Key().Kind().String() + "]" + w.kind(t.Elem())
	case reflect.Struct:
		return "struct " + t.String()
	}
	return t.Kind().String()
}

// nested walks the fields of every struct a field of t holds, under the path
// its encoding nests them at.
func (w *schemaWalker) nested(path string, t reflect.Type) {
	if kind := w.kind(t); kind == "opaque" || strings.HasPrefix(kind, "marshaler ") || strings.HasPrefix(kind, "text ") || strings.HasPrefix(kind, "validated ") {
		return
	}
	switch t.Kind() {
	case reflect.Pointer:
		w.nested(path, t.Elem())
	case reflect.Slice, reflect.Array:
		w.nested(path+"[]", t.Elem())
	case reflect.Map:
		w.nested(path+"{}", t.Elem())
	case reflect.Struct:
		w.fields(path+".", t)
	}
}
