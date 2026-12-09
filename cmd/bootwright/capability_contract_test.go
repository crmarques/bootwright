//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net"
	"net/netip"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"github.com/crmarques/bootwright/internal/controller/clients"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/infrastructureservices/ntpserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/proxy"
	"github.com/crmarques/bootwright/internal/infrastructureservices/registry"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/account"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/hostselinux"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/managedos/providedhostname"
	"github.com/crmarques/bootwright/internal/managedos/providedregistration"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/managedos/providedupdate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

// contractRow is one binding buildCapabilities offers and the example that
// plans blocks for it.
type contractRow struct {
	retirementOnly bool
	kind           string
	implementation string
	example        string
	// produced is what a run leaves under each output its request declares,
	// for a binding that validates it; any other run leaves a placeholder.
	produced func(*testing.T, lifecycle.Execution, string) secrets.Material
	// probes marks the one Quiescent that observes through the runner.
	probes bool
	// quiescenceDerivedBy is the rule, citing the spec section that states it,
	// by which a binding that does not probe derives its quiescence.
	quiescenceDerivedBy string
	// absence is what this binding's absence evidence carries beyond the
	// fields every binding's shares.
	absence map[string]any
	// presence is every field but the request digest of evidence that proves
	// the attempt's frozen block realized, built from that block's own request
	// and the material the attempt binds. Every runner-driven row has one, so
	// the digest and kind checks are held to the contract on evidence that
	// passes every other check. With its postcondition unproved it is the
	// row's partial realization.
	presence func(*testing.T, lifecycle.Execution) map[string]any
	// retains marks a binding whose own spec has its removal retain what its
	// apply realized, so its absence evidence proves that removal and not that
	// the apply had no effect, and an observation leaves it unknown:
	// specs/managed-os.md keeps the installed system with the Machine's disks,
	// and specs/substrates.md retains a claimed physical machine.
	retains bool
	// noEffect is what this binding's positive no-effect evidence carries
	// beyond its request digest, when its removal's absence does not prove
	// it: specs/managed-os.md proves an installation had no effect from a
	// powered-off Machine with no marker and no published content.
	noEffect map[string]any
	// noEffectUnreported says why a retaining binding names no no-effect
	// evidence: its spec proves no effect from something its adapter does not
	// report. Every retaining row names exactly one of the two.
	noEffectUnreported string
	// indivisible marks a binding whose block realizes nothing it could leave
	// part way, as specs/substrates.md says of a physical machine, whose
	// replay finds nothing realized that could drift, so an observation leaves
	// partial evidence unknown.
	indivisible bool
	// removalKeepsPresence marks a binding whose removal takes back nothing
	// its presence evidence reports, so a removal's resolution reads the
	// presence fixture, and that fixture with its postcondition unproved, as
	// the removal's completion: specs/openshift-clusters.md, Installation,
	// takes back the boot media each node presents, which a completed
	// installation already presents none of. What such a binding does take
	// back is held by its own package's tests. It is the converse of retains:
	// retains says the removal's absence proves nothing about the apply, and
	// this says the apply's presence proves nothing against the removal. An
	// installation retains the installed system but withdraws the content its
	// presence reports, so it does not keep presence.
	removalKeepsPresence bool
	// declared says, by its spec section, why a binding's removal declares no
	// action of its own: the engine settles it, so the suite never holds its
	// Destroy or ObserveRemoval to a run, only to refusing as a defect with
	// no request (declared-removal-runs-nothing).
	declared string
	// readiness names the presence field carrying what the listeners answered,
	// a provider host's driver daemons or the power state a machine's emulated
	// BMC reports, for a binding whose removal's resolution reads only what the
	// removal takes back and never the apply's readiness or postcondition:
	// specs/infrastructure-services.md, Unknown resolution, and
	// specs/substrates.md, Evidence and Machine realization. Such a binding
	// reads its presence with that field emptied, and the partial fixture,
	// which still reports everything the removal takes back, as positive no
	// effect.
	readiness string
	// removalPartial is what, over such a binding's presence evidence, leaves
	// only part of what its removal takes back; its removal's resolution reads
	// it as partial in place of the partial fixture. A row names it exactly
	// when it names readiness.
	removalPartial map[string]any
	// drift is what, over the binding's presence evidence, leaves this
	// request's own evidence that its apply's resolution reads as unknown, so
	// its capability names why (specs/state-reconciliation.md, Attempts and
	// unknown outcomes). driftUnreachable says, by its spec section, why no
	// evidence for this request that decodes reads as unknown. Every
	// runner-driven row names exactly one of the two.
	drift            map[string]any
	driftUnreachable string
	// synthetic says why a row's implementation has no collection role, so
	// the suite holds its requests to everything but role admission.
	synthetic string
	// noEffectOf is what the no-effect evidence carries that depends on the
	// attempt's block, over noEffect.
	noEffectOf func(*testing.T, lifecycle.Execution) map[string]any
	// completes names the dotted paths of the frozen request the binding
	// completes from its dependencies' apply evidence before it crosses the
	// boundary, so the bytes that cross differ from the frozen ones at these
	// and nowhere else.
	completes []string
	// completedBy returns what is wrong with the values the binding completes
	// those paths with, from the execution it was handed.
	completedBy func(*testing.T, lifecycle.Execution, []byte) []string
	// destroyOutcome is the outcome this binding's destroy records when the
	// adapter proves the removal, when it is not changed.
	destroyOutcome reconciliation.Outcome
	// applyOutcome is the outcome this binding's apply records whatever outcome
	// its adapter reports, and applyOutcomeWhy the spec that says so.
	applyOutcome    reconciliation.Outcome
	applyOutcomeWhy string
	// absenceOf is what absence evidence carries that depends on the attempt's
	// block, over absence.
	absenceOf func(*testing.T, lifecycle.Execution) map[string]any
	// partial is what, over the binding's presence evidence, leaves part of what
	// its apply realizes, when its postcondition unproved is not that: the
	// evidence a binding's own spec reads as partial.
	partial map[string]any
	// reads is what an observation reads this binding's evidence as where its
	// spec differs from the contract's default, by property, with readsWhy, the
	// spec that says why: for example a removal observation of its absence
	// evidence that is partial and not completion.
	reads    map[string]reconciliation.EffectState
	readsWhy string
	// runnerFree names, with the spec that says why, each operation this
	// binding answers from the frozen block and the evidence it was handed,
	// never reaching the runner, so no property that scripts the runner holds
	// it there.
	runnerFree map[string]string
	// absenceRefusal is the adapter refusal, by its token, through which this
	// binding's observation learns that its apply created nothing, where no
	// evidence of its says so: the observation of its absence scripts that
	// refusal in place of the absence fixture.
	absenceRefusal string
	// unretired is the stop a removal and its observation of this binding
	// refuse with, proving nothing, when the same destroy does not retire the
	// binding's hosts: a binding whose only removal is its retirement with them.
	unretired string
	// setup adds the inputs the engine hands this binding's executions beyond
	// its dependencies' evidence, as its spec names them.
	setup func(*testing.T, contractExample, *lifecycle.Execution)
}

// contractStoppedService leaves a managed service's unit stopped and its
// container gone beside its content root, as a removal killed after its stop
// does.
var contractStoppedService = map[string]any{"unit": "inactive", "container": "", "postcondition": false}

// contractStoppedPool leaves a provider host's pool stopped beside its
// networks and directory, part of what its removal takes back, since the
// removal stops the pool before it undefines it.
var contractStoppedPool = map[string]any{"pool": "inactive", "postcondition": false}

// contractStoppedController leaves a libvirt machine's controller unit stopped,
// its container gone and its emulated BMC silent beside its domain and disks,
// as a removal killed after its first step, stopping that unit, does.
var contractStoppedController = map[string]any{"unit": "inactive", "controller": "", "power": "", "postcondition": false}

func (r contractRow) binding() lifecycle.CapabilityBinding {
	return lifecycle.CapabilityBinding{Kind: r.kind, Implementation: r.implementation}
}

// contractIdentity is a binding by its kind and implementation alone, the key a
// row names it by.
func contractIdentity(binding lifecycle.CapabilityBinding) lifecycle.CapabilityBinding {
	return lifecycle.CapabilityBinding{Kind: binding.Kind, Implementation: binding.Implementation}
}

// contractRowVariants are the further rows of a binding a branch of its code
// is reached only from another example: a Ceph host on physical hardware, whose
// release reaches the management controller, and one retaining its root, a
// provided witness. The suite holds each to the contract beside the binding's
// own row; no other consumer of the rows reads them.
func contractRowVariants() []contractRow {
	host := func(example string) contractRow {
		for _, row := range contractRows() {
			if row.implementation == ceph.HostImplementation {
				row.example, row.readsWhy, row.reads = example, "", nil
				row.completes = append(slices.Clone(row.completes), ".cluster.hosts")
				row.runnerFree = map[string]string{
					"destroy":         "specs/ceph.md, Physical host retirement: a physical host's release is authorized by the original retirement policy and runs nothing on the host",
					"observe-removal": "specs/ceph.md, Physical host retirement: a removal observation reads the same policy the release authorizes",
				}
				return row
			}
		}
		panic("the Ceph host has no row")
	}
	variants := []contractRow{host("physical-3-nodes-ceph")}
	for _, row := range contractRows() {
		if row.implementation == ceph.Implementation && slices.Contains(contractCephPhysicalKinds, api.Kind(row.kind)) {
			row.example, row.completes = "physical-3-nodes-ceph", append(slices.Clone(row.completes), ".hosts")
			variants = append(variants, row)
		}
	}
	return variants
}

// contractCephPhysicalKinds are the Ceph core kinds physical-3-nodes-ceph
// plans, whose retirement reads the physical retirement policy.
var contractCephPhysicalKinds = []api.Kind{api.CephCluster, api.CephPlacementPolicy, api.CephPool, api.CephClient, api.CephRBDImage, api.CephFilesystem, api.CephSubvolume}

func contractRows() []contractRow {
	return []contractRow{
		contractAddonRow(), contractNetworkRow(),
		contractCephCoreRow(api.CephCluster, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephPlacementPolicy, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephPool, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephClient, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephRBDImage, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephFilesystem, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephSubvolume, "libvirt-3-nodes-ceph"),
		contractCephCoreRow(api.CephObjectGateway, "libvirt-3-nodes-ceph-object"),
		contractCephCoreRow(api.CephObjectUser, "libvirt-3-nodes-ceph-object+user"),
		contractCephCoreRow(api.CephObjectBucket, "libvirt-3-nodes-ceph-object+bucket"),
		contractCephCoreRow(api.CephNVMeoFSubsystem, "libvirt-5-nodes-ceph-nvmeof"),
		contractCephCoreRow(api.CephNFSExport, "libvirt-3-nodes-ceph-nfs"),
		{kind: string(api.CephCluster), implementation: ceph.HostImplementation, example: "libvirt-3-nodes-ceph", quiescenceDerivedBy: "a host retires with its cluster or refuses while its hosts survive (specs/ceph.md#removal-and-concurrency)", presence: contractCephHostPresence, retains: true,
			completes: []string{".cluster.fsid", ".cluster.image", ".cluster.owner", ".cluster.packages.sources"}, completedBy: contractCephHostCompleted, noEffectOf: contractCephHostNoEffect, absenceOf: contractCephHostAbsence, absence: map[string]any{"absent": nil, "postcondition": nil}, destroyOutcome: reconciliation.OutcomeUnchanged,
			partial: map[string]any{"postcondition": nil, "ready": false}, drift: map[string]any{"uid": 0, "gid": 0},
			noEffect:   map[string]any{"absent": nil, "postcondition": nil},
			runnerFree: map[string]string{"observe-removal": "specs/ceph.md, Frozen release and trust: a virtual host's release retains its packages and image, so its removal observation reads the frozen request and proves the release without contacting the host"}},
		{kind: string(api.CephCluster), implementation: ceph.PhysicalRetirementImplementation, example: "physical-3-nodes-ceph", quiescenceDerivedBy: "the retirement verification owns only a durable policy (specs/ceph.md#devices-and-destructive-ownership)", presence: contractRetirementPresence, setup: contractRetirementSetup,
			runnerFree: map[string]string{
				"apply":           "specs/ceph.md, Physical host retirement: an apply only records the retirement policy",
				"observe":         "specs/ceph.md, Physical host retirement: an apply's resolution reads the same record the apply wrote",
				"destroy":         "specs/ceph.md, Physical host retirement: physical retirement verifies original host disk bindings against complete original-policy erase receipts before claim release",
				"observe-removal": "specs/ceph.md, Physical host retirement: a removal observation reads the same receipts the removal verifies",
			}},
		{kind: string(api.CephReplication), implementation: ceph.ReplicationImplementation, example: "libvirt-2x4-nodes-ceph-multisite", quiescenceDerivedBy: "a Ceph effect retires with its hosts or refuses while they survive (specs/ceph.md#removal-and-concurrency)", presence: contractReplicationPresence,
			absenceOf: contractReplicationAbsence, absence: map[string]any{"absent": nil, "postcondition": nil}, partial: map[string]any{"postcondition": nil, "ready": false},
			completes: []string{".primary.scope", ".secondary.scope"}, setup: contractRetiredWithHosts, runnerFree: contractCephRetired, unretired: contractCephHostsSurvive,
			drift: map[string]any{"owned": false}},
		{kind: string(api.CephSMBResource), implementation: ceph.SMBImplementation, example: "libvirt-6-nodes-ceph-services", quiescenceDerivedBy: "a Ceph effect retires with its hosts or refuses while they survive (specs/ceph.md#removal-and-concurrency)", presence: contractSMBPresence,
			absenceOf: contractSMBAbsence, absence: map[string]any{"absent": nil, "postcondition": nil}, partial: map[string]any{"postcondition": nil, "ready": false, "partial": true},
			completes: []string{".images", ".scope"}, setup: contractRetiredWithHosts, runnerFree: contractCephRetired, unretired: contractCephHostsSurvive,
			drift: map[string]any{"resource": "ceph.smb.foreign"}},
		{kind: string(api.CephSignOn), implementation: ceph.SignOnImplementation, example: "libvirt-4-nodes-ceph-observability", quiescenceDerivedBy: "a Ceph effect retires with its hosts or refuses while they survive (specs/ceph.md#removal-and-concurrency)", presence: contractSignOnPresence,
			absenceOf: contractSignOnAbsence, absence: map[string]any{"absent": nil, "postcondition": nil}, partial: map[string]any{"postcondition": nil, "ready": false, "partial": true},
			completes: contractSignOnCompletes, completedBy: contractSignOnCompleted, setup: contractRetiredWithHosts, runnerFree: contractCephRetired, unretired: contractCephHostsSurvive,
			drift: map[string]any{"health": "HEALTH_ERR"}},
		{kind: string(api.CephConsumer), implementation: ceph.ConsumerImplementation, example: "lab-compact-df", quiescenceDerivedBy: "a Ceph effect retires with its hosts or refuses while they survive (specs/ceph.md#removal-and-concurrency)", presence: contractConsumerPresence, produced: contractConsumerProduced,
			partial: map[string]any{"postcondition": nil, "ready": false}, completes: []string{".scope"}, setup: contractConsumerSetup, runnerFree: contractCephRetired, unretired: contractCephHostsSurvive,
			absenceRefusal: "export-absent",
			drift:          map[string]any{"leader": "foreign"}},
		{kind: string(api.CephCluster), implementation: ceph.ImageImplementation, example: "libvirt-3-nodes-ceph", quiescenceDerivedBy: "a resolved image reference holds nothing in use (specs/ceph.md#image-resolution)", presence: contractImagePresence, indivisible: true,
			declared: "specs/ceph.md, Frozen release and trust: a resolution retains nothing, so its removal takes back nothing a run could observe",
			drift:    map[string]any{"platform": "linux/arm64"}},
		{kind: clients.Kind, implementation: clients.Implementation, example: "lab-rhel", quiescenceDerivedBy: "its removal retains the shared client closure (specs/controller.md#the-controller-stage)", presence: contractClientsPresence},
		{kind: libvirt.MachineKind, implementation: libvirt.MachineImplementation, example: "lab-rhel", probes: true,
			absence: map[string]any{"answered": true, "listener": false}, presence: contractMachinePresence,
			readiness: "power", removalPartial: contractStoppedController, drift: map[string]any{"controller": contractDriftedImage}},
		contractVSphereRow(),
		{kind: baremetal.Kind, implementation: baremetal.Implementation, example: "lab-baremetal", probes: true, presence: contractBareMetalPresence,
			retains: true, indivisible: true,
			noEffectUnreported: "specs/substrates.md proves no effect only from a claim never published, which the controller's reservations hold, not the adapter's evidence",
			declared:           "specs/substrates.md, Physical machine realization, releases only the claim and never contacts the machine",
			drift:              map[string]any{"power": ""}},
		{kind: kubevirt.HostKind, implementation: kubevirt.HostImplementation, example: "lab-kubevirt-external", quiescenceDerivedBy: "the provider proof takes nothing back (specs/substrates.md#kubevirt-machine-realization)", presence: contractKubeVirtHostPresence,
			retains: true, indivisible: true,
			noEffectUnreported: "specs/substrates.md, KubeVirt machine realization: the provider proof changes nothing, so its evidence never reports an effect it had",
			drift:              map[string]any{"readWriteMany": false}},
		{kind: kubevirt.MachineKind, implementation: kubevirt.MachineImplementation, example: "lab-kubevirt-external", probes: true, presence: contractKubeVirtMachinePresence,
			absenceOf: contractKubeVirtMachineAbsence, absence: map[string]any{"absent": nil, "postcondition": nil},
			readiness: "instance", removalPartial: map[string]any{"virtualMachine": "", "owned": false, "instance": "", "receipts": []any{}, "postcondition": false},
			drift: map[string]any{"foreign": true}},
		{kind: installation.TreeKind, implementation: installation.TreeImplementation, example: "lab-rhel", quiescenceDerivedBy: "every installation that reads the tree precedes it in removal (specs/managed-os.md#shared-package-tree-publication)", presence: contractTreePresence,
			noEffect: map[string]any{"version": installation.TreeEvidenceVersion}, absence: map[string]any{"version": installation.TreeEvidenceVersion},
			drift: map[string]any{"identity": strings.Repeat("a", 64)}},
		{kind: installation.Kind, implementation: installation.Implementation, example: "lab-rhel", quiescenceDerivedBy: "an installed Machine no longer reads the installer content, and its Machine is proved stopped (specs/managed-os.md#quiescence-and-cancellation)", presence: contractInstallationPresence, retains: true,
			noEffect: map[string]any{"power": "Off"}, drift: map[string]any{"reachable": false}},
		{kind: installation.Kind, implementation: providedupdate.Implementation, example: "lab-rhel+provided-update", quiescenceDerivedBy: "removal retains the Machine and its installed packages (specs/managed-os.md#provided-os-updates)",
			retains: true, presence: contractProvidedUpdatePresence,
			absence:  map[string]any{"absent": nil, "version": providedupdate.EvidenceVersion, "state": "released", "release": "9.8", "packages": 0, "rebooted": false, "postcondition": true},
			noEffect: map[string]any{"version": providedupdate.EvidenceVersion, "state": "absent", "release": "9.8"},
			reads:    map[string]reconciliation.EffectState{"observe-removal-reads-presence": reconciliation.EffectUnknown, "observe-removal-reads-partial": reconciliation.EffectUnknown},
			readsWhy: "specs/managed-os.md, Provided-host records: a removal observation reads only the record, released, held or absent, so a host answer proves nothing",
			drift:    map[string]any{"release": "9.9"}},
		{kind: installation.Kind, implementation: providedhostname.Implementation, example: "lab-rhel+provided-hostname", quiescenceDerivedBy: "removal retains the Machine and its hostname (specs/managed-os.md#provided-hostname)",
			retains: true, indivisible: true, presence: contractProvidedHostnamePresence,
			absence:  map[string]any{"absent": nil, "version": providedhostname.EvidenceVersion, "state": "released", "hostname": "witness.example.test", "postcondition": true, "changed": false},
			noEffect: map[string]any{"version": providedhostname.EvidenceVersion, "state": "absent", "hostname": "witness.example.test"},
			reads:    map[string]reconciliation.EffectState{"observe-removal-reads-presence": reconciliation.EffectUnknown, "observe-removal-reads-partial": reconciliation.EffectUnknown},
			readsWhy: "specs/managed-os.md, Provided-host records: a removal observation reads only the record, released, held or absent, so a host answer proves nothing",
			drift:    map[string]any{"hostname": "other.example.test"}},
		{kind: installation.Kind, implementation: providedregistration.Implementation, example: "lab-rhel+provided-registration", quiescenceDerivedBy: "removal retains the Machine, its registration and its configuration (specs/managed-os.md#provided-registration)",
			retains: true, presence: contractProvidedRegistrationPresence,
			absence:  map[string]any{"absent": nil, "version": providedregistration.EvidenceVersion, "state": "released", "consumer": "", "postcondition": true},
			noEffect: map[string]any{"version": providedregistration.EvidenceVersion, "state": "absent", "consumer": ""},
			reads:    map[string]reconciliation.EffectState{"observe-removal-reads-presence": reconciliation.EffectUnknown, "observe-removal-reads-partial": reconciliation.EffectUnknown},
			readsWhy: "specs/managed-os.md, Provided-host records: a removal observation reads only the record, released, held or absent, so a host answer proves nothing",
			drift:    map[string]any{"state": "registered"}},
		{kind: installation.Kind, implementation: providedtime.Implementation, example: "lab-rhel+provided-time", quiescenceDerivedBy: "removal retains the Machine's time configuration (specs/managed-os.md#provided-time-synchronization)",
			retains: true, presence: contractProvidedTimePresence,
			absence:  map[string]any{"absent": nil, "version": providedtime.EvidenceVersion, "state": "released", "servers": []string{"192.0.2.1"}, "postcondition": true, "changed": false},
			noEffect: map[string]any{"version": providedtime.EvidenceVersion, "state": "absent", "servers": []string{"192.0.2.1"}},
			reads:    map[string]reconciliation.EffectState{"observe-removal-reads-presence": reconciliation.EffectUnknown, "observe-removal-reads-partial": reconciliation.EffectUnknown},
			readsWhy: "specs/managed-os.md, Provided-host records: a removal observation reads only the record, released, held or absent, so a host answer proves nothing",
			drift:    map[string]any{"servers": []string{"192.0.2.2"}}},
		{kind: installation.Kind, implementation: hostselinux.Implementation, example: "lab-rhel+selinux", quiescenceDerivedBy: "removal retains the Machine's SELinux state (specs/managed-os.md#host-selinux)",
			retains: true, retirementOnly: true, presence: contractHostSELinuxPresence,
			absence:  map[string]any{"version": hostselinux.EvidenceVersion, "state": "retained"},
			noEffect: map[string]any{"version": hostselinux.EvidenceVersion, "state": "absent"},
			declared: "specs/managed-os.md, Host SELinux: removal retains the Machine's SELinux state without contacting it",
			drift:    map[string]any{"state": "unknown", "postcondition": false}},
		{kind: installation.Kind, implementation: hostfirewall.FirewallImplementation, example: "lab-rhel+firewall", quiescenceDerivedBy: "every block that published a requirement is removed before it, or its services leave with the Machine (specs/managed-os.md#firewall-requests-and-removal)", presence: contractFirewallPresence,
			reads: map[string]reconciliation.EffectState{"observe-removal-proves-absence": reconciliation.EffectPartial}, readsWhy: "specs/managed-os.md, Firewall requests and removal: an installed Machine's firewall removal ends by powering the Machine off, so its observation reads the absence of the services as partial until that attempt settles",
			partial: map[string]any{"services": []any{map[string]any{"name": contractFirewallService, "state": "owned", "digest": strings.Repeat("a", 64), "covered": false, "memberships": []any{}}}},
			absence: map[string]any{"version": hostfirewall.FirewallEvidenceVersion, "ready": true, "services": []any{map[string]any{"name": contractFirewallService, "state": "absent", "digest": "", "covered": false, "memberships": []any{}}}},
			drift:   map[string]any{"sshPolicy": "foreign"}, setup: contractFirewallSetup},
		{kind: installation.Kind, implementation: diskdiscovery.DiscoveryImplementation, example: "lab-baremetal+discovery", quiescenceDerivedBy: "discovery cleanup proves its own temporary boot (specs/managed-os.md#automatic-root-disk-discovery)", presence: contractDiscoveryPresence,
			reads:    map[string]reconciliation.EffectState{"observe-absence-proves-no-effect": reconciliation.EffectPartial, "observe-removal-reads-presence": reconciliation.EffectCompleted},
			readsWhy: "specs/managed-os.md, Automatic root-disk discovery: a boot whose inventory is unfinished is partial, never no effect, and a completed inventory stays recorded, so its removal takes back nothing",
			absence:  map[string]any{"absent": nil, "postcondition": nil, "version": diskdiscovery.DiscoveryImplementation, "cleaned": true, "completed": false},
			partial:  map[string]any{"postcondition": nil, "cleaned": false, "completed": false, "report": nil},
			drift:    map[string]any{"version": "os-disk-discovery-foreign"}, setup: contractDiscoverySetup,
			applyOutcome: reconciliation.OutcomeChanged, applyOutcomeWhy: "specs/managed-os.md, Automatic root-disk discovery: an apply prepares missing inventory, so one that completes its inventory and cleanup always records changed"},
		{kind: installation.Kind, implementation: physicalerase.EraseImplementation, example: "lab-baremetal+erase", quiescenceDerivedBy: "the offline erase requires a powered-off target or its authenticated RAM worker (specs/state-reconciliation.md#opt-in-physical-logical-overwrite)", presence: contractErasePresence,
			retains: true, noEffectUnreported: "specs/state-reconciliation.md, Opt-in physical logical overwrite: an erase proves no effect only from an installation that never booted its installer, which the original apply records show and its adapter never reports",
			runnerFree: map[string]string{
				"apply":   "specs/state-reconciliation.md, Opt-in physical logical overwrite: an apply only records the verified policy and the claim UUID the erase will require",
				"observe": "specs/state-reconciliation.md, Opt-in physical logical overwrite: an apply's resolution reads the same record the apply wrote",
			},
			reads: map[string]reconciliation.EffectState{"observe-removal-reads-presence": reconciliation.EffectPartial}, readsWhy: "specs/state-reconciliation.md, Opt-in physical logical overwrite: a removal that recorded its policy and no complete receipt has begun an erase, whose observation is partial",
			absence: map[string]any{"absent": nil, "postcondition": nil, "version": physicalerase.EraseImplementation, "prepared": true, "removed": true}, absenceOf: contractEraseAbsence,
			partial: map[string]any{"postcondition": nil}, drift: map[string]any{"prepared": false}, setup: contractEraseSetup},
		{kind: libvirt.HostKind, implementation: libvirt.HostImplementation, example: "lab-rhel", probes: true, presence: contractHostPresence,
			absence:   map[string]any{"uri": true, "poolAnswered": true, "directory": false, "carrierPolicy": map[string]any{"answered": true}, "firewallReady": map[string]any{"answered": true}, "connectionsAnswered": true},
			readiness: "services", removalPartial: contractStoppedPool, drift: map[string]any{"poolAutostart": false}},
		{kind: agentinstall.Kind, implementation: agentinstall.MediaImplementation, example: "lab-sno", quiescenceDerivedBy: "an installed cluster no longer reads its media, and its node Machines are proved stopped (specs/openshift-clusters.md#installation)", presence: contractMediaPresence,
			drift: map[string]any{"installer": "0.0.0"}},
		{kind: agentinstall.Kind, implementation: agentinstall.InstallImplementation, example: "lab-sno", quiescenceDerivedBy: "a running cluster no longer reads its installation state, and its node Machines are proved stopped (specs/openshift-clusters.md#installation)", presence: contractClusterPresence,
			absence: map[string]any{"booted": false, "inserted": false}, removalKeepsPresence: true, drift: map[string]any{"release": "0.0.0"}, produced: contractClusterProduced},
		{kind: string(proxy.Definition().Kind), implementation: proxy.Definition().Implementation, example: "lab-rhel", quiescenceDerivedBy: "the engine names each declared consumer that outlives the removal (specs/state-reconciliation.md#consumer-edges)", presence: contractServicePresence,
			readiness: "answers", removalPartial: contractStoppedService, drift: contractFailedUnit},
		{kind: string(dnsServerDefinition().Kind), implementation: dnsServerDefinition().Implementation, example: "lab-rhel", quiescenceDerivedBy: "the engine names each declared consumer that outlives the removal (specs/state-reconciliation.md#consumer-edges)", presence: contractServicePresence,
			readiness: "answers", removalPartial: contractStoppedService, drift: contractFailedUnit},
		{kind: string(ntpserver.Definition().Kind), implementation: ntpserver.Definition().Implementation, example: "lab-rhel", quiescenceDerivedBy: "the engine names each declared consumer that outlives the removal (specs/state-reconciliation.md#consumer-edges)", presence: contractServicePresence,
			readiness: "answers", removalPartial: contractStoppedService, drift: contractFailedUnit},
		{kind: string(registryDefinition().Kind), implementation: registryDefinition().Implementation, example: "lab-rhel+registry", quiescenceDerivedBy: "the engine names each declared consumer that outlives the removal (specs/state-reconciliation.md#consumer-edges)", presence: contractServicePresence,
			readiness: "answers", removalPartial: contractStoppedService, drift: contractFailedUnit},
		{kind: artifactserver.Kind, implementation: artifactserver.Implementation, example: "lab-rhel", quiescenceDerivedBy: "the engine names each declared consumer that outlives the removal (specs/state-reconciliation.md#consumer-edges)", presence: contractArtifactServerPresence,
			readiness: "listeners", removalPartial: contractStoppedService, drift: contractFailedUnit},
		{kind: mirrorfill.Kind, implementation: mirrorfill.FilesImplementation, example: "lab-sno-mirror-host", quiescenceDerivedBy: "every reader of the mirror precedes its fill in removal (specs/infrastructure-services.md#mirror-host)", presence: contractMirrorFilesPresence,
			noEffect: map[string]any{"version": mirrorfill.FilesEvidenceVersion}, absence: map[string]any{"version": mirrorfill.FilesEvidenceVersion},
			drift: map[string]any{"files": []any{map[string]any{"path": "foreign/v1/file", "verified": true}}}},
		{kind: account.Kind, implementation: account.Implementation, example: "lab-rhel+enrollment", quiescenceDerivedBy: "the owned access is removed after every dependent effect (specs/cli.md#managed-machine-enrollment)"},
		{kind: hardware.Kind, implementation: hardware.Implementation, example: "lab-rhel-mirror-host", quiescenceDerivedBy: "its removal retains the server and reads nothing (specs/substrates.md#physical-machine-realization)", presence: contractHardwarePresence,
			retains: true, indivisible: true, absence: map[string]any{"addresses": []any{}, "version": hardware.EvidenceVersion},
			noEffectUnreported: "specs/substrates.md, Physical machine realization: the hardware read changes nothing, so its evidence never reports an effect it had",
			declared:           "specs/substrates.md, Physical machine realization: the release of a server reached over SSH reads nothing",
			drift:              map[string]any{"postcondition": false}},
		{kind: mirrorfill.ImagesKind, implementation: mirrorfill.ImagesImplementation, example: "lab-rhel-mirror-host", quiescenceDerivedBy: "every reader of the mirror precedes its fill in removal (specs/infrastructure-services.md#mirror-host)", presence: contractMirrorImagesPresence, declared: contractFillSettled,
			noEffect: map[string]any{"images": []any{}, "version": mirrorfill.ImagesEvidenceVersion}, absence: map[string]any{"images": []any{}, "version": mirrorfill.ImagesEvidenceVersion},
			drift: map[string]any{"images": []any{map[string]any{"repository": "docker.io/foreign/image", "digest": "sha256:" + strings.Repeat("f", 64), "verified": true}}}},
		{kind: mirrorfill.ReleaseKind, implementation: mirrorfill.ReleaseImplementation, example: "lab-sno-release-mirror", quiescenceDerivedBy: "every reader of the mirror precedes its fill in removal (specs/infrastructure-services.md#mirror-host)", presence: contractMirrorReleasePresence, declared: contractFillSettled,
			noEffect: map[string]any{"components": []any{}, "version": mirrorfill.ReleaseEvidenceVersion}, absence: map[string]any{"components": []any{}, "version": mirrorfill.ReleaseEvidenceVersion},
			drift: map[string]any{"absent": true, "digest": "sha256:" + strings.Repeat("f", 64), "components": []any{}, "version": mirrorfill.ReleaseEvidenceVersion}},
	}
}

func contractProvidedHostnamePresence(_ *testing.T, _ lifecycle.Execution) map[string]any {
	return map[string]any{"postcondition": true, "version": providedhostname.EvidenceVersion, "state": "complete",
		"hostname": "witness.example.test", "changed": true}
}

// contractVSphereRow is the vSphere Machine's row: every operation reads the
// VM receipt its apply registered.
func contractVSphereRow() contractRow {
	return contractRow{kind: vsphere.Kind, implementation: vsphere.Implementation, example: "lab-vsphere-standalone", probes: true, presence: contractVSpherePresence,
		absenceOf: contractVSphereAbsence, absence: map[string]any{"absent": nil, "postcondition": nil}, partial: map[string]any{"power": "poweredOff"}, setup: contractVSphereSetup,
		drift: map[string]any{"moRef": "vm-999"}}
}

func contractSources(t *testing.T, name string) desiredstate.Sources {
	t.Helper()
	return corpusSources(t, name)
}

// contractCephCoreRow is the row of one Ceph core kind: every block of it
// takes its owner, FSID and resolved image from the original apply
// (specs/ceph.md, Frozen release and trust), as its presence fixture does.
func contractCephCoreRow(kind api.Kind, example string) contractRow {
	return contractRow{kind: string(kind), implementation: ceph.Implementation, example: example,
		quiescenceDerivedBy: "a Ceph effect retires with its hosts or refuses while they survive (specs/ceph.md#removal-and-concurrency)",
		presence:            contractCephCorePresence, absenceOf: contractCephCoreAbsence, produced: contractCephCoreProduced,
		absence:     map[string]any{"absent": nil, "postcondition": nil},
		partial:     map[string]any{"postcondition": nil, "ready": false, "partial": true},
		completes:   []string{".auxiliary", ".client.caps.mds", ".client.subvolumePath", ".fsid", ".image", ".nfsExport.subvolumePath", ".owner"},
		completedBy: contractCephCoreCompleted, setup: contractRetiredWithHosts, runnerFree: contractCephRetired, unretired: contractCephHostsSurvive,
		drift: map[string]any{"health": "HEALTH_ERR"}}
}

func contractImagePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := ceph.DecodeImageRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("c", 64)
	if authored, pinned := strings.CutPrefix(request.Image, request.Base+"@"); pinned {
		digest = authored
	}
	presence := map[string]any{"postcondition": true, "release": request.Release, "base": request.Base, "tag": request.Tag, "digest": digest, "platform": ceph.PinnedPlatform}
	if len(request.Auxiliary) != 0 {
		children := []any{}
		for _, child := range request.Auxiliary {
			childDigest := "sha256:" + strings.Repeat("a", 64)
			if authored, pinned := strings.CutPrefix(child.Image, child.Base+"@"); pinned {
				childDigest = authored
			}
			children = append(children, map[string]any{"name": child.Name, "base": child.Base, "tag": child.Tag, "digest": childDigest, "platform": ceph.PinnedPlatform})
		}
		presence["auxiliary"] = children
	}
	return presence
}

// contractDriftedImage is a controller image other than the one any example
// freezes.
const contractDriftedImage = "registry.example.test/other@sha256:0000000000000000000000000000000000000000000000000000000000000000"

// contractFailedUnit leaves a service whose postcondition its adapter claims
// with its unit failed, which neither its presence nor its partial
// realization accepts.
var contractFailedUnit = map[string]any{"unit": "failed"}

// contractPlanningOnly is the one exemption from the effect checks: the
// controller stage runs no adapter, exactly as
// TestBoundPlaybooksCoverExactlyTheOfferedCapabilities exempts it, so there is
// no runner request of its to hold to the contract.
func contractPlanningOnly(row contractRow) bool {
	return row.implementation == clients.Implementation || row.implementation == account.Implementation
}

// contractKnownDeviations names every contract property a binding fails today,
// by "<implementation>/<property>", and the backlog item (B<n>) that
// repairs it. It is exact: a failure missing from it, an entry whose property
// now holds and an entry naming no binding or property all fail, so it only
// shrinks.
func contractKnownDeviations() map[string]string {
	return map[string]string{
		"storage-ceph-replication-v1/runner-free-refuses-without-evidence": "B2234",
		"storage-ceph-smb-v1/runner-free-refuses-without-evidence":         "B2234",
		"ceph-export-v1/runner-free-refuses-without-evidence":              "B2234",
		"storage-ceph-core-v1/runner-free-refuses-without-evidence":        "B2234",
		"ceph-export-v1/diff-observation":                                  "B2236",
		"machine-kubevirt-v1/apply-proof-slot-unproved":                    "B2242",
		"machine-kubevirt-v1/destroy-proof-slot-unproved":                  "B2242",
		"machine-vsphere-v1/observe-unknown-explained":                     "B2264",
		"os-disk-discovery-v1/apply-outcome-of-runner-error":               "B2049",
		"os-disk-discovery-v1/destroy-outcome-of-runner-error":             "B2049",
	}
}

// contractProperties is every property the suite holds a binding to.
var contractProperties = []string{
	"plan-deterministic", "plan-identity", "plan-canonical", "planning-runs-nothing",
	"removal-reads-frozen-block", "removal-refuses-malformed-request",
	"apply-request", "observe-request", "destroy-request",
	"apply-outcome-of-runner-error", "destroy-outcome-of-runner-error",
	"apply-evidence-proves-request", "destroy-evidence-proves-request", "observe-evidence-proves-request",
	"apply-evidence-proves-presence", "destroy-evidence-proves-absence",
	"observe-absence-proves-no-effect", "observe-no-effect-proves-no-effect", "observe-partial-proves-partial",
	"observe-unproved", "observe-returns-runner-failure", "quiescence-unproved",
	"observe-removal-request", "observe-removal-unproved", "observe-removal-evidence-proves-request",
	"observe-removal-proves-absence", "observe-removal-reads-presence", "observe-removal-reads-partial",
	"observe-removal-ignores-readiness", "produced-only-on-proved-completion", "produced-declared-with-identity", "role-admits-request",
	"observe-unknown-explained", "runner-free-accepts-its-evidence", "runner-free-repeats-its-answer", "runner-free-refuses-without-evidence", "runner-free-refuses-unretired", "runner-free-never-reaches-the-runner", "observation-read-only", "probe-read-only", "diff-observation",
	"apply-outcome-of-cancellation", "destroy-outcome-of-cancellation", "cancellation-reaches-runner",
	"observe-cancellation-unproved", "apply-replay-identical", "destroy-replay-identical",
	"apply-proof-slot-unproved", "destroy-proof-slot-unproved", "declared-removal-runs-nothing",
}

// contractRunner is a scripted runner: it records every request and answers
// each with the one result it was given, leaving every output file the request
// declares, as an adapter that reached its end would.
type contractRunner struct {
	mutex    sync.Mutex
	requests []lifecycle.RunRequest
	canceled []bool
	result   lifecycle.RunResult
	err      error
	refuse   string
	leaves   func(string) secrets.Material
}

func (r *contractRunner) Run(ctx context.Context, request lifecycle.RunRequest) (lifecycle.RunResult, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	request.Canonical = slices.Clone(request.Canonical)
	r.requests = append(r.requests, request)
	r.canceled = append(r.canceled, ctx.Err() != nil)
	var produced []lifecycle.Produced
	if r.err == nil {
		for _, output := range request.Outputs {
			material := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("left by " + output.Name)})
			if r.leaves != nil {
				material = r.leaves(output.Name)
			}
			produced = append(produced, lifecycle.Produced{Name: output.Name, Material: material})
		}
	}
	if r.refuse != "" {
		refusal, offered := request.Refusals[r.refuse]
		if !offered {
			refusal = errors.New("the run offers no refusal " + r.refuse)
		}
		return lifecycle.RunResult{Outcome: reconciliation.OutcomeFailed}, refusal
	}
	return lifecycle.RunResult{Outcome: r.result.Outcome, Evidence: slices.Clone(r.result.Evidence), Produced: produced}, r.err
}

// script forgets every earlier request and answers the next ones with result
// and err.
func (r *contractRunner) script(result lifecycle.RunResult, err error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.requests, r.canceled, r.result, r.err, r.refuse = nil, nil, result, err, ""
}

// refusing has the runner answer the next runs with the adapter refusal its
// token names in the run's own refusals.
func (r *contractRunner) refusing(token string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.requests, r.canceled, r.refuse = nil, nil, token
}

// leave has the runner leave what the row's binding produces for the
// execution's block, until the next block.
func (r *contractRunner) leave(t *testing.T, row contractRow, execution lifecycle.Execution) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.leaves = nil
	if row.produced != nil {
		r.leaves = func(output string) secrets.Material { return row.produced(t, execution, output) }
	}
}

// sentCanceled reports, per request since the last script, whether its
// context was already canceled when the runner received it.
func (r *contractRunner) sentCanceled() []bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return slices.Clone(r.canceled)
}

func (r *contractRunner) sent() []lifecycle.RunRequest {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return slices.Clone(r.requests)
}

// contractExample is one example compiled and planned by every binding.
type contractExample struct {
	// applied is the apply evidence each block's own apply was handed, built
	// once per example.
	applied map[string][]lifecycle.BlockEvidence
	state   *compilation.State
	apply   lifecycle.PlanInput
	destroy lifecycle.PlanInput
	plan    reconciliation.Plan
	plans   map[lifecycle.CapabilityBinding]lifecycle.CapabilityPlan
}

const fixtureOwnershipID = "ctx-cccccccccccccccccccccccccccccccc"

func contractExampleOf(t *testing.T, resolver capabilityResolver, runner *contractRunner, name string) contractExample {
	t.Helper()
	if name == "contract-secondary-network" {
		return contractNetworkExample(t, resolver)
	}
	if name == "addon-fixture" {
		contractInstallFixtureRegistry(t, resolver, runner)
	}
	state, _ := compileAcceptance(t, contractSources(t, contractSourceName(name)))
	if name == "addon-fixture" {
		state = contractAddonState(state)
	}
	identity := lifecycle.ContextIdentity{OwnershipID: fixtureOwnershipID, Name: strings.ReplaceAll(name, "+", "-")}
	example := contractExample{
		applied: map[string][]lifecycle.BlockEvidence{},
		state:   state,
		apply:   lifecycle.PlanInput{Verb: reconciliation.Apply, Context: identity, State: state, Controller: "controller"},
		destroy: lifecycle.PlanInput{Verb: reconciliation.Destroy, Context: identity, State: state, Controller: "controller"},
		plans:   map[lifecycle.CapabilityBinding]lifecycle.CapabilityPlan{},
	}
	planned, err := lifecycle.PlanOffline(context.Background(), resolver, contractDoubleOptions(), identity, state, nil)
	refused := corpusRefusalCodes(t, name)
	listed := len(refused) != 0
	switch {
	case err != nil && !listed:
		t.Fatalf("%s: the engine refuses to plan it: %+v", name, diagnostics.Of(err))
	case listed && !slices.Equal(refusalCodes(err), refused):
		t.Fatalf("%s: the planning corpus lists %v, and the engine answers %v", name, refused, refusalCodes(err))
	}
	var definitions []reconciliation.BlockDefinition
	for _, binding := range resolver.Bindings() {
		capability, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		contribution, err := capability.Plan(context.Background(), example.apply)
		if listed && slices.Equal(refusalCodes(err), refused) {
			continue
		}
		if err != nil {
			t.Fatalf("%s: %s/%s refuses to plan it: %+v", name, binding.Kind, binding.Implementation, diagnostics.Of(err))
		}
		contribution.Definitions = familied(binding, contribution.Definitions)
		example.plans[contractIdentity(binding)] = contribution
		definitions = append(definitions, contribution.Definitions...)
	}
	plan := planned.Plan
	if listed {
		if plan, err = reconciliation.NewPlan(reconciliation.Apply, definitions); err != nil {
			t.Fatalf("%s: the plan model refuses what the bindings planned: %v", name, diagnostics.Of(err))
		}
	}
	example.plan = plan
	return example
}

// frozen is every block the plan froze for one binding.
func (e contractExample) frozen(binding lifecycle.CapabilityBinding) []reconciliation.Block {
	var blocks []reconciliation.Block
	for _, block := range e.plan.Blocks {
		if block.Kind == binding.Kind && block.Implementation == binding.Implementation {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// contractFindings collects which property each binding broke.
type contractFindings struct {
	failures map[string][]string
	misfiled []string
}

func (f *contractFindings) record(row contractRow, property, message string) {
	if !contractApplies(row, property) {
		f.misfiled = append(f.misfiled, row.implementation+"/"+property)
	}
	key := row.implementation + "/" + property
	f.failures[key] = append(f.failures[key], message)
}

// TestEveryCapabilityHonoursTheCapabilityContract runs one contract against
// every binding this build offers. Planning is pure, repeatable and canonical
// and runs nothing; a removal reads only its own frozen block. Every
// runner-driven binding sends exactly the frozen request under the block's own
// identity and a bounded deadline, a request the argument specification of the
// role entry point its playbook imports admits, keeps a lost or unknown-flagged runner
// failure unknown, accepts no outcome whose evidence does not prove this very
// request, and never reads a failed or empty observation, or one of another
// request, as proof. Evidence naming another request is the binding's own
// proof with only its digest swapped, so the digest check alone refuses it.
// Evidence is held to its kind as well: under this very request an apply
// accepts only presence and a removal only absence, and an observation never
// reads absence or a partial realization as completion but as positive no
// effect and partial; a binding whose removal's absence proves only that
// removal is held to its own no-effect evidence instead, and one its spec
// leaves with no partial state reads a partial realization as unknown. A
// destroy's resolution is held to what the removal proves: it observes through
// the same adapter operation, proves nothing from a failed or empty
// observation or one of another request, and reads absence, and any no-effect
// evidence, as the removal's completion, presence as positive no effect and a
// partial realization as partial. A binding whose removal reads only what it
// takes back reads its presence with readiness unproved, and a partial
// realization still reporting all of it, as positive no effect, and its own
// partial removal as partial. A binding whose removal keeps what its
// presence reports reads presence and a partial realization as completion too,
// and one whose removal changes nothing observable runs no adapter and reads
// everything as completion. A failed or empty probe never reads as quiescent.
func TestEveryCapabilityHonoursTheCapabilityContract(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	resolver = append(resolver, boundCapability{kind: string(api.Machine), implementation: contractDoubleImplementation, family: "contract-double", capability: contractDouble{adapter: runner.Run}})
	findings := contractHoldRows(t, resolver, runner, append(append(contractRows(), contractRowVariants()...), contractDoubleRow()))
	for _, key := range findings.misfiled {
		t.Errorf("%s was held to a property its row says does not apply to it", key)
	}
	for _, complaint := range contractComplaints(findings.failures, contractKnownDeviations()) {
		t.Error(complaint)
	}
}

// contractHoldRows holds each row's binding in the resolver to the contract
// and returns what it found.
func contractHoldRows(t *testing.T, resolver capabilityResolver, runner *contractRunner, rows []contractRow) *contractFindings {
	t.Helper()
	examples := map[string]contractExample{}
	findings := &contractFindings{failures: map[string][]string{}}
	for _, row := range rows {
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, ok := resolver.Resolve(row.kind, row.implementation)
		if !ok {
			t.Fatalf("%s/%s does not resolve", row.kind, row.implementation)
		}
		if len(example.frozen(row.binding())) == 0 {
			t.Fatalf("%s plans no %s block", row.example, row.implementation)
		}
		contractPlanning(t, row, example, capability, runner, findings)
		if row.retains && (row.noEffect == nil && row.noEffectOf == nil) == (row.noEffectUnreported == "") {
			t.Fatalf("%s retains what its apply realized, so its row names exactly one of its no-effect evidence and why its adapter reports none", row.implementation)
		}
		if !contractPlanningOnly(row) && contractRunsAny(row) && row.presence == nil {
			t.Fatalf("%s drives the runner but its row builds no presence evidence to hold its digest check to", row.implementation)
		}
		if (row.readiness == "") != (row.removalPartial == nil) {
			t.Fatalf("%s reads its removal from what it takes back, so its row names both the readiness it ignores and its partial removal", row.implementation)
		}
		if !contractPlanningOnly(row) && contractRunsAny(row) && (row.drift == nil) == (row.driftUnreachable == "") {
			t.Fatalf("%s drives the runner, so its row names exactly one of the drift its apply reads as unknown and why none exists", row.implementation)
		}
		if (row.applyOutcome != "") != (row.applyOutcomeWhy != "") {
			t.Fatalf("%s records an apply outcome unlike its adapter's exactly when its row names the spec that says so", row.implementation)
		}
		if (len(row.reads) != 0) != (row.readsWhy != "") {
			t.Fatalf("%s reads evidence unlike the contract's default exactly when its row names the spec that says why", row.implementation)
		}
		for _, block := range example.frozen(row.binding()) {
			contractUnresolved(t, row, example, block, capability, runner, findings)
		}
		if !contractPlanningOnly(row) {
			contractEffects(t, row, example, capability, runner, findings)
		}
		contractDeclared(row, example, capability, runner, findings)
	}
	return findings
}

// contractDeclared holds a binding's removal to its declaration: a row that
// says it declares no action has every frozen block's removal declare so, and
// its Destroy and ObserveRemoval refuse engine.request-defect with no request;
// a row that does not say so has no block whose removal declares it.
func contractDeclared(row contractRow, example contractExample, capability lifecycle.Capability, runner *contractRunner, findings *contractFindings) {
	for _, block := range example.frozen(row.binding()) {
		removal, err := capability.Removal(context.Background(), block)
		if err != nil || removal.TakesNoAction != (row.declared != "") {
			findings.record(row, "declared-removal-runs-nothing", fmt.Sprintf("%s declares no action %t (%v), and its row says %q", block.ID, removal.TakesNoAction, err, row.declared))
			continue
		}
		if row.declared == "" {
			continue
		}
		execution := lifecycle.Execution{Context: "alpha", Operation: "op-1", Attempt: 1, Block: block}
		for _, operation := range []string{"destroy", "observe-removal"} {
			runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
			_, _, err := contractCall(capability, operation, execution)
			if sent := runner.sent(); len(sent) != 0 || !slices.Equal(refusalCodes(err), []string{"engine.request-defect"}) {
				findings.record(row, "declared-removal-runs-nothing", fmt.Sprintf("%s %s sent %d requests and answered %v", block.ID, operation, len(sent), refusalCodes(err)))
			}
		}
	}
}

// contractComplaints holds the findings to the known deviations exactly: a
// failure not listed, an entry whose property now holds, an entry naming no
// binding or property, one naming a property that does not apply to its
// binding, and one naming no backlog item are each a complaint. A known
// deviation names an existing item, B<n>, or new:<slug> for a defect whose
// item integration allocates, a slug of at least two hyphenated words.
func contractComplaints(failures map[string][]string, known map[string]string) []string {
	var complaints []string
	implementations := map[string]bool{}
	applies := map[string]map[string]bool{}
	for _, row := range append(contractRows(), contractRowVariants()...) {
		implementations[row.implementation] = true
		for _, property := range contractProperties {
			if contractApplies(row, property) {
				if applies[row.implementation] == nil {
					applies[row.implementation] = map[string]bool{}
				}
				applies[row.implementation][property] = true
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(known)) {
		reason := known[key]
		implementation, property, _ := strings.Cut(key, "/")
		switch {
		case !implementations[implementation] || !slices.Contains(contractProperties, property):
			complaints = append(complaints, fmt.Sprintf("known deviation %s names no binding or property of the suite: remove it", key))
		case !applies[implementation][property]:
			complaints = append(complaints, fmt.Sprintf("known deviation %s names a property that does not apply to its binding: remove it", key))
		}
		if !regexp.MustCompile(`^(B[0-9]+|new:[a-z0-9]+(-[a-z0-9]+)+)$`).MatchString(reason) {
			complaints = append(complaints, fmt.Sprintf("known deviation %s names %q, which is not a backlog item", key, reason))
		}
		if _, failing := failures[key]; !failing {
			complaints = append(complaints, fmt.Sprintf("%s now holds: remove its known deviation", key))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(failures)) {
		if _, deviating := known[key]; !deviating {
			complaints = append(complaints, fmt.Sprintf("%s: %s", key, strings.Join(failures[key], "; ")))
		}
	}
	return complaints
}

// contractPlanning holds a binding's planning, removal and derived answers to
// the contract on its example.
func contractPlanning(t *testing.T, row contractRow, example contractExample, capability lifecycle.Capability, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	ctx := context.Background()
	runner.script(lifecycle.RunResult{}, errors.New("planning must not reach the runner"))
	first, firstErr := capability.Plan(ctx, example.apply)
	second, secondErr := capability.Plan(ctx, example.apply)
	if firstErr != nil || secondErr != nil || !reflect.DeepEqual(first, second) {
		findings.record(row, "plan-deterministic", fmt.Sprintf("two apply plans differ (%v, %v)", firstErr, secondErr))
	}
	for _, definition := range first.Definitions {
		if definition.Kind != row.kind || definition.Implementation != row.implementation {
			findings.record(row, "plan-identity", definition.ID+" is planned as "+definition.Kind+"/"+definition.Implementation)
		}
		if _, err := reconciliation.RequestDigest(definition); err != nil {
			findings.record(row, "plan-canonical", definition.ID+": "+err.Error())
		}
	}
	removals, err := capability.Plan(ctx, example.destroy)
	if err != nil {
		findings.record(row, "removal-reads-frozen-block", "destroy planning fails: "+err.Error())
	}
	planned := map[string]reconciliation.BlockDefinition{}
	for _, definition := range removals.Definitions {
		planned[definition.ID] = definition
	}
	if reporter, ok := capability.(lifecycle.UnsupportedReporter); ok {
		reporter.Unsupported(example.state)
	}
	for _, block := range example.frozen(row.binding()) {
		contractRemoval(t, row, capability, block, planned[block.ID], findings)
		if !row.probes {
			if _, err := capability.Quiescent(ctx, lifecycle.Probe{Block: block}); err != nil {
				findings.record(row, "planning-runs-nothing", block.ID+": a derived quiescence fails: "+err.Error())
			}
		}
	}
	if sent := runner.sent(); len(sent) != 0 {
		findings.record(row, "planning-runs-nothing", fmt.Sprintf("planning, removal and derived answers sent %d runner requests", len(sent)))
	}
}

// contractRemoval proves a removal reads only its frozen block and says what
// destroy-verb planning says about it.
func contractRemoval(t *testing.T, row contractRow, capability lifecycle.Capability, block reconciliation.Block, planned reconciliation.BlockDefinition, findings *contractFindings) {
	t.Helper()
	ctx := context.Background()
	before := contractCloneBlock(t, block)
	removal, err := capability.Removal(ctx, block)
	if err != nil {
		findings.record(row, "removal-reads-frozen-block", block.ID+": "+err.Error())
	}
	if !reflect.DeepEqual(block, before) {
		findings.record(row, "removal-reads-frozen-block", block.ID+": the removal changed its frozen block")
	}
	if removal.Description != planned.Description || !slices.Equal(removal.Impacts, planned.Impacts) ||
		!contractGroupsEqual(removal.Groups, planned.Groups) {
		findings.record(row, "removal-reads-frozen-block", fmt.Sprintf("%s: the removal says %+v, destroy planning %+v", block.ID, removal, planned))
	}
	malformed := contractCloneBlock(t, block)
	malformed.Request = json.RawMessage(`{}`)
	if _, err := capability.Removal(ctx, malformed); len(diagnostics.Of(err)) == 0 {
		findings.record(row, "removal-refuses-malformed-request", block.ID+": a removal of an empty request did not refuse with a diagnostic")
	}
}

func contractGroupsEqual(left, right []reconciliation.Group) bool {
	return slices.EqualFunc(left, right, func(x, y reconciliation.Group) bool {
		return x.ID == y.ID && x.Description == y.Description && slices.Equal(x.Machines, y.Machines)
	})
}

// contractCloneBlock deep-copies a frozen block through its own encoding, so
// nothing a removal is handed aliases the copy it is compared with.
func contractCloneBlock(t *testing.T, block reconciliation.Block) reconciliation.Block {
	t.Helper()
	data, err := json.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}
	var copied reconciliation.Block
	if err := json.Unmarshal(data, &copied); err != nil {
		t.Fatal(err)
	}
	copied.Requires = slices.Clone(block.Requires)
	return copied
}

// contractEffects holds a runner-driven binding's attempts, observations and
// probe to the contract, over every block it froze.
func contractEffects(t *testing.T, row contractRow, example contractExample, capability lifecycle.Capability, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	for _, block := range example.frozen(row.binding()) {
		execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
		runner.leave(t, row, execution)
		runner.script(lifecycle.RunResult{}, nil)
		contractRunnerFree(row, block, capability, execution, runner, findings)
		if !contractRunsAny(row) {
			continue
		}
		contractRequests(t, row, block, capability, execution, runner, findings)
		contractRunnerFailures(row, block, capability, execution, runner, findings)
		contractEvidence(t, row, example, block, capability, execution, runner, findings)
		contractObservations(row, block, capability, execution, runner, findings)
		contractObservationFailures(row, block, capability, execution, runner, findings)
		contractProduced(t, row, execution, capability, runner, findings)
		contractReadOnly(row, block, capability, execution, runner, findings)
		contractDiffObservation(row, block, capability, execution, runner, findings)
		contractCancellation(row, block, capability, execution, runner, findings)
		contractReplay(row, block, capability, execution, runner, findings)
	}
}

// contractExecutionOf is the execution an attempt of the block is handed: the
// original apply's operation, the row's material and tools, and the evidence
// the seed composes from the dependencies it holds.
func contractExecutionOf(t *testing.T, row contractRow, example contractExample, block reconciliation.Block, seed contractSeed) lifecycle.Execution {
	t.Helper()
	execution := lifecycle.Execution{
		Operation: contractApplyOperation, ApplyOperation: contractApplyOperation, ApplyRegistered: "2026-01-01T00:00:00Z", Attempt: 1, Block: block,
		Context: contractContextOf(block), OwnershipID: "ctx-0123456789abcdef0123456789abcdef",
		LendProduced: func(context.Context, lifecycle.ProducedInput) (secrets.Material, error) {
			return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("private-test-material")}), nil
		},
		Launch:   prerequisites.PythonLaunch{Program: "/runtime/bin/python", Shim: "/runtime/bootwright-python"},
		Material: contractMaterial(t, example, example.plans[row.binding()].Secrets),
		LocateTool: func(_ context.Context, tool evidence.InstalledTool) (string, error) {
			return "/var/lib/bootwright/tools/" + tool.Kind + "/" + tool.Version + "/" + tool.Executable, nil
		},
	}
	execution.Proved, execution.ApplyProved = seed.evidence(t, block)
	if row.setup != nil {
		row.setup(t, example, &execution)
	}
	return execution
}

// contractCancellation proves an invocation's cancellation reaches the runner
// and proves nothing (specs/state-reconciliation.md, Attempt outcomes): an
// attempt it interrupts returns its error and never reports changed or
// unchanged, which the engine records canceled whatever else it reports, and
// an observation it interrupts stays unknown.
func contractCancellation(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	operations := contractMutationOperations(row)
	operations = append(operations, contractObservationOperations(row, capability, block)...)
	for _, operation := range operations {
		runner.script(lifecycle.RunResult{}, context.Canceled)
		result, observation, err := contractCallIn(ctx, capability, operation, execution)
		for _, canceled := range runner.sentCanceled() {
			if !canceled {
				findings.record(row, "cancellation-reaches-runner", block.ID+": "+operation+" handed the runner a context its invocation's cancellation does not reach")
			}
		}
		switch operation {
		case "apply", "destroy":
			if result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged || err == nil {
				findings.record(row, operation+"-outcome-of-cancellation", fmt.Sprintf("%s: a canceled %s gave %q (%v)", block.ID, operation, result.Outcome, err))
			}
		default:
			if observation.Effect != reconciliation.EffectUnknown {
				findings.record(row, "observe-cancellation-unproved", fmt.Sprintf("%s: a canceled %s proved %q", block.ID, operation, observation.Effect))
			}
		}
	}
}

// contractReplay proves an attempt repeated over one frozen block sends the
// adapter the same request again (specs/state-reconciliation.md, Converging an
// effect): a retry converges what the first attempt left only because it
// crosses the very bytes, identity and outputs the first one did.
func contractReplay(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	for _, operation := range contractMutationOperations(row) {
		var sent [][]lifecycle.RunRequest
		for range 2 {
			runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
			_, _, _ = contractCall(capability, operation, execution)
			sent = append(sent, runner.sent())
		}
		if !slices.EqualFunc(sent[0], sent[1], contractSameRequest) {
			findings.record(row, operation+"-replay-identical", block.ID+": a repeated "+operation+" sent another request")
		}
	}
}

// contractSameRequest compares what crosses the boundary of two requests.
func contractSameRequest(x, y lifecycle.RunRequest) bool {
	return x.Implementation == y.Implementation && x.Operation == y.Operation && x.Variable == y.Variable &&
		x.Digest == y.Digest && bytes.Equal(x.Canonical, y.Canonical) && x.Deadline == y.Deadline &&
		reflect.DeepEqual(x.Placement, y.Placement) && reflect.DeepEqual(x.Materials, y.Materials) &&
		maps.Equal(x.MaterialValues, y.MaterialValues) && reflect.DeepEqual(x.Outputs, y.Outputs)
}

// contractProbeOf is the quiescence probe of an execution's block: the same
// identity, material and dependency evidence, as the engine hands both.
func contractProbeOf(execution lifecycle.Execution) lifecycle.Probe {
	return lifecycle.Probe{Block: execution.Block, Launch: execution.Launch, Material: execution.Material, Context: execution.Context,
		ApplyOperation: execution.ApplyOperation, ApplyProved: execution.ApplyProved, PreviousEvidence: execution.PreviousEvidence,
		RetiredWithHosts: execution.RetiredWithHosts}
}

// contractReadOnly proves a resolution's observations and a quiescence probe
// reach the runner only as the read-only observe operation, and a probe, which
// no operation records, declaring no output it would take over
// (specs/state-reconciliation.md, Attempts and unknown outcomes).
func contractReadOnly(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	resolution := execution
	resolution.Resolution = 1
	operations := contractObservationOperations(row, capability, block)
	for _, operation := range operations {
		runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil)
		_, _, _ = contractCall(capability, operation, resolution)
		for _, request := range runner.sent() {
			if request.Operation != lifecycle.ObserveOperation || !request.ReadOnly {
				findings.record(row, "observation-read-only", fmt.Sprintf("%s: a resolution's %s ran %s read-only %t", block.ID, operation, request.Operation, request.ReadOnly))
			}
		}
	}
	if !row.probes {
		return
	}
	runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil)
	_, _ = capability.Quiescent(context.Background(), contractProbeOf(execution))
	sent := runner.sent()
	if len(sent) == 0 {
		findings.record(row, "probe-read-only", block.ID+": a probing binding's probe sent no request")
	}
	for _, request := range sent {
		if request.Operation != lifecycle.ObserveOperation || !request.ReadOnly || !request.Unrecorded || len(request.Outputs) != 0 {
			findings.record(row, "probe-read-only", fmt.Sprintf("%s: a probe ran %s read-only %t unrecorded %t declaring %d outputs", block.ID, request.Operation, request.ReadOnly, request.Unrecorded, len(request.Outputs)))
		}
	}
}

// contractDiffObservation proves an observation that names no operation,
// attempt or resolution, as diff --observe runs it, declares no output the
// runner would refuse to take over (specs/state-reconciliation.md, Reading
// the real side live).
func contractDiffObservation(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	if !contractRuns(row, "observe") {
		return
	}
	inspection := execution
	inspection.Operation, inspection.Attempt, inspection.Resolution = "", 0, 0
	runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil)
	_, _, _ = contractCall(capability, "observe", inspection)
	for _, request := range runner.sent() {
		if request.Unrecorded && len(request.Outputs) != 0 {
			findings.record(row, "diff-observation", fmt.Sprintf("%s: an unrecorded observation declared %d outputs the runner refuses", block.ID, len(request.Outputs)))
		}
	}
}

// contractProduced proves material a run leaves reaches the engine only from
// a proved completion (specs/state-reconciliation.md, the custody of produced
// material): an apply whose evidence it accepted as changed or unchanged, or
// an apply's resolution that reads completion. A removal, by attempt or by
// resolution, offers nothing whatever its evidence, and nothing is offered
// under a name the run did not declare.
func contractProduced(t *testing.T, row contractRow, execution lifecycle.Execution, capability lifecycle.Capability, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	digest := execution.Block.RequestDigest
	evidence := []json.RawMessage{json.RawMessage(`{}`), contractPresence(t, row, execution, digest), contractAbsence(t, row, execution, digest), contractPartial(t, row, execution, digest)}
	for _, operation := range []string{"apply", "observe", "destroy", "observe-removal"} {
		if !contractRuns(row, operation) {
			continue
		}
		for _, outcome := range []reconciliation.Outcome{reconciliation.OutcomeChanged, reconciliation.OutcomeUnchanged} {
			for _, scripted := range evidence {
				runner.script(lifecycle.RunResult{Outcome: outcome, Evidence: scripted}, nil)
				result, observation, _ := contractCall(capability, operation, execution)
				produced := append(result.Produced, observation.Produced...)
				proved := operation == "apply" && (result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged) ||
					operation == "observe" && observation.Effect == reconciliation.EffectCompleted
				declared := map[string]bool{}
				for _, request := range runner.sent() {
					for _, output := range request.Outputs {
						declared[output.Name] = true
					}
				}
				for _, output := range produced {
					if !proved || !declared[output.Name] {
						findings.record(row, "produced-only-on-proved-completion",
							fmt.Sprintf("%s: %s reporting %s on %s offered %s", execution.Block.ID, operation, outcome, scripted, output.Name))
					}
					if contracted, found := capability.Contract().Output(output.Name); !found || output.Identity == "" || !lifecycleIdentityMode(contracted) {
						findings.record(row, "produced-declared-with-identity",
							fmt.Sprintf("%s: %s offered %s, which its contract does not declare or which presents no identity", execution.Block.ID, operation, output.Name))
					}
					output.Material.Clear()
				}
			}
		}
	}
}

func lifecycleIdentityMode(output capability.Output) bool {
	return capability.KnownIdentityMode(output.Identity)
}

// contractCall performs one operation, reporting the outcome an attempt
// records or the effect an observation proves. An operation it does not name
// panics, so a forgotten case can never silently measure another method.
func contractCall(capability lifecycle.Capability, operation string, execution lifecycle.Execution) (lifecycle.Result, lifecycle.Observation, error) {
	return contractCallIn(context.Background(), capability, operation, execution)
}

// contractCallIn is contractCall under the invocation's own context.
func contractCallIn(ctx context.Context, capability lifecycle.Capability, operation string, execution lifecycle.Execution) (lifecycle.Result, lifecycle.Observation, error) {
	switch operation {
	case "apply":
		result, err := capability.Apply(ctx, execution)
		return result, lifecycle.Observation{}, err
	case "destroy":
		result, err := capability.Destroy(ctx, execution)
		return result, lifecycle.Observation{}, err
	case "observe":
		observation, err := capability.Observe(ctx, execution)
		return lifecycle.Result{}, observation, err
	case "observe-removal":
		observation, err := capability.ObserveRemoval(ctx, execution)
		return lifecycle.Result{}, observation, err
	}
	panic("the capability contract suite performs no " + operation + " operation")
}

// contractRequests proves every operation sends exactly one request carrying
// the frozen bytes under the block's identity and a bounded deadline. A
// removal's resolution runs the observe operation, and one whose removal
// observes nothing sends no request at all.
func contractRequests(t *testing.T, row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	for _, operation := range []string{"apply", "observe", "observe-removal", "destroy"} {
		runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
		_, _, _ = contractCall(capability, operation, execution)
		sent := runner.sent()
		property := operation + "-request"
		want, runs := operation, 1
		if row.retirementOnly && operation == "destroy" || !contractRuns(row, operation) {
			runs = 0
		}
		if operation == "observe-removal" {
			want = "observe"
			if !contractRemovalReads(capability, block) {
				runs = 0
			}
		}
		if len(sent) != runs {
			findings.record(row, property, fmt.Sprintf("%s sent %d requests, want %d", block.ID, len(sent), runs))
			continue
		}
		if runs == 0 {
			continue
		}
		request := sent[0]
		switch {
		case request.Implementation != row.implementation:
			findings.record(row, property, block.ID+" ran "+request.Implementation)
		case request.Operation != want:
			findings.record(row, property, block.ID+" ran the "+request.Operation+" operation")
		case request.Digest != block.RequestDigest:
			findings.record(row, property, block.ID+" named another request digest")
		}
		if !bytes.Equal(request.Canonical, block.Request) {
			for _, path := range contractDifferingPaths(t, block.Request, request.Canonical) {
				if !slices.Contains(row.completes, path) {
					findings.record(row, property, fmt.Sprintf("%s crossed other bytes than its frozen request, differing at %s", block.ID, path))
				}
			}
			if row.completedBy != nil {
				for _, problem := range row.completedBy(t, execution, request.Canonical) {
					findings.record(row, property, block.ID+" "+problem)
				}
			}
		}
		if request.Deadline < 0 || request.Deadline > lifecycle.MaxDeadline {
			findings.record(row, property, fmt.Sprintf("%s asked for a %s deadline", block.ID, request.Deadline))
		}
		if row.synthetic != "" {
			continue
		}
		for _, problem := range roleRefusals(request) {
			findings.record(row, "role-admits-request", block.ID+" "+operation+": "+problem)
		}
	}
}

var contractUnproved = diagnostics.Stop{Code: "test.unproved", Level: diagnostics.LevelAdapterRun, Certainty: diagnostics.CertaintyUnproved, Cause: diagnostics.CauseUnclassified,
	Recovery: diagnostics.RecoveryRepeat, Meaning: "a contract double could not tell what it did", Remedy: "repeat the operation"}

// contractRunnerFailures proves an attempt keeps a lost or unknown-flagged
// runner failure unknown and records any other diagnosed one failed.
func contractRunnerFailures(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	scripted := []struct {
		name string
		err  error
		want reconciliation.Outcome
	}{
		{"an undiagnosed failure", errors.New("the adapter's result was lost"), reconciliation.OutcomeUnknown},
		{"a failure diagnosed unknown", contractUnproved.Fail("the adapter cannot tell what it did", ""), reconciliation.OutcomeUnknown},
		{"a diagnosed failure", diagnostics.NewFailure("lifecycle.state", "the adapter refused within its boundary", ""), reconciliation.OutcomeFailed},
	}
	for _, operation := range contractMutationOperations(row) {
		for _, script := range scripted {
			runner.script(lifecycle.RunResult{}, script.err)
			result, _, err := contractCall(capability, operation, execution)
			if result.Outcome != script.want || err == nil {
				findings.record(row, operation+"-outcome-of-runner-error",
					fmt.Sprintf("%s: %s gave %q (%v), want %q", block.ID, script.name, result.Outcome, err, script.want))
			}
		}
	}
}

// contractEvidence proves no changed or unchanged outcome is accepted, and no
// observation proves anything, on evidence that is empty or names another
// request: only positive evidence for this very request leaves unknown. The
// foreign evidence is this block's own presence, absence and partial fixtures,
// and any unready and partial-removal ones, with only the request digest
// swapped, and contractEvidenceControls proves
// the presence and absence fixtures naming this block's digest prove their
// operations, so a refusal of either by that operation is the digest check's
// alone. It then holds the same fixtures under this block's digest to their
// kind through contractEvidenceKinds.
func contractEvidence(t *testing.T, row contractRow, example contractExample, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	other := ""
	for _, candidate := range example.plan.Blocks {
		if candidate.RequestDigest != block.RequestDigest {
			other = candidate.RequestDigest
			break
		}
	}
	for _, failure := range contractEvidenceControls(t, row, block, capability, execution, runner) {
		t.Error(failure)
	}
	foreign := []json.RawMessage{
		contractPresence(t, row, execution, other), contractAbsence(t, row, execution, other), contractPartial(t, row, execution, other),
	}
	if row.noEffect != nil || row.noEffectOf != nil {
		foreign = append(foreign, contractNoEffect(t, row, execution, other))
	}
	if row.readiness != "" {
		foreign = append(foreign, contractUnready(t, row, execution, other), contractRemovalPartial(t, row, execution, other))
	}
	for _, operation := range contractMutationOperations(row) {
		for _, outcome := range []reconciliation.Outcome{reconciliation.OutcomeChanged, reconciliation.OutcomeUnchanged} {
			for _, evidence := range append([]json.RawMessage{json.RawMessage(`{}`)}, foreign...) {
				runner.script(lifecycle.RunResult{Outcome: outcome, Evidence: evidence}, nil)
				result, _, err := contractCall(capability, operation, execution)
				if result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged {
					findings.record(row, operation+"-evidence-proves-request",
						fmt.Sprintf("%s: %s on %s gave %q", block.ID, outcome, evidence, result.Outcome))
				}
				contractProofSlot(row, operation, block, evidence, result, err, findings)
			}
		}
	}
	for _, evidence := range foreign {
		if contractRuns(row, "observe") {
			runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: evidence}, nil)
			if _, observation, _ := contractCall(capability, "observe", execution); observation.Effect != reconciliation.EffectUnknown {
				findings.record(row, "observe-evidence-proves-request",
					fmt.Sprintf("%s: an observation of %s proved %q", block.ID, evidence, observation.Effect))
			}
		}
		if !contractRemovalReads(capability, block) || !contractRuns(row, "observe-removal") {
			continue
		}
		runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: evidence}, nil)
		if _, observation, _ := contractCall(capability, "observe-removal", execution); observation.Effect != reconciliation.EffectUnknown {
			findings.record(row, "observe-removal-evidence-proves-request",
				fmt.Sprintf("%s: a removal observation of %s proved %q", block.ID, evidence, observation.Effect))
		}
	}
	contractEvidenceKinds(t, row, block, capability, execution, runner, findings)
	contractRemovalObservations(t, row, block, capability, execution, runner, findings)
}

// contractProofSlot holds a refused proof of a finished run to the outcome
// join (specs/cli/stops.md, Stop vocabulary): every stop it raises is
// unproved, unless each is a declared retry boundary, and the outcome it
// returns is unknown, or failed only for such a boundary, so the attempt the
// engine records agrees with the certainty its stops declare.
func contractProofSlot(row contractRow, operation string, block reconciliation.Block, evidence json.RawMessage, result lifecycle.Result, err error, findings *contractFindings) {
	if result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged {
		return
	}
	boundary := diagnostics.OnlyRetryBoundaries(err)
	for _, entry := range diagnostics.Of(err) {
		if entry.Certainty != diagnostics.CertaintyUnproved && !boundary {
			findings.record(row, operation+"-proof-slot-unproved",
				fmt.Sprintf("%s: a refused proof of %s raised %s of certainty %q", block.ID, evidence, entry.Code, entry.Certainty))
		}
	}
	outcome := result.Outcome
	if !reconciliation.ValidOutcome(outcome) {
		outcome = reconciliation.OutcomeUnknown
	}
	if want := lifecycle.ProofOutcome(err); outcome != want {
		findings.record(row, operation+"-proof-slot-unproved",
			fmt.Sprintf("%s: a refused proof of %s gave %q, want %q (%v)", block.ID, evidence, result.Outcome, want, diagnostics.Of(err)))
	}
}

// contractRemovalObservations holds a destroy's resolution to what the
// removal proves, under this block's own digest (specs/state-reconciliation.md,
// Resolution outcomes): the removal's own absence, and a binding's no-effect
// evidence, which reports nothing the removal would take back, are its
// completion; presence is positive no effect, because the removal took
// nothing back; and a partial realization is partial, because the removal
// left part of what it takes back. A binding whose removal keeps what its
// presence reports, and one whose removal observes nothing, read presence and
// a partial realization as completion instead. A binding whose removal reads
// only what it takes back reads its presence with readiness unproved, and the
// partial fixture, which still reports all of it, as positive no effect, and
// its own partial removal as partial, so a silent listener never leaves a
// removal unresolvable. The fixtures are the ones contractEvidenceControls
// proves sound.
func contractRemovalObservations(t *testing.T, row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	kept := row.removalKeepsPresence || !contractRemovalReads(capability, block)
	presenceWant, partialWant := reconciliation.EffectNoEffect, reconciliation.EffectPartial
	if kept {
		presenceWant, partialWant = reconciliation.EffectCompleted, reconciliation.EffectCompleted
	}
	type removalRule struct {
		property string
		evidence json.RawMessage
		want     reconciliation.EffectState
	}
	partial := contractPartial(t, row, execution, block.RequestDigest)
	rules := []removalRule{
		{"observe-removal-proves-absence", contractAbsence(t, row, execution, block.RequestDigest), reconciliation.EffectCompleted},
		{"observe-removal-reads-presence", contractPresence(t, row, execution, block.RequestDigest), presenceWant},
	}
	if row.readiness == "" {
		rules = append(rules, removalRule{"observe-removal-reads-partial", partial, partialWant})
	} else {
		rules = append(rules,
			removalRule{"observe-removal-reads-partial", contractRemovalPartial(t, row, execution, block.RequestDigest), reconciliation.EffectPartial},
			removalRule{"observe-removal-ignores-readiness", contractUnready(t, row, execution, block.RequestDigest), reconciliation.EffectNoEffect},
			removalRule{"observe-removal-ignores-readiness", partial, reconciliation.EffectNoEffect})
	}
	if row.noEffect != nil || row.noEffectOf != nil {
		rules = append(rules, removalRule{"observe-removal-proves-absence", contractNoEffect(t, row, execution, block.RequestDigest), reconciliation.EffectCompleted})
	}
	for _, rule := range rules {
		if !contractRuns(row, "observe-removal") {
			break
		}
		rule.want = contractReads(row, rule.property, rule.want)
		runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: rule.evidence}, nil)
		if _, observation, _ := contractCall(capability, "observe-removal", execution); observation.Effect != rule.want {
			findings.record(row, rule.property,
				fmt.Sprintf("%s: a removal observation of %s proved %q, want %q", block.ID, rule.evidence, observation.Effect, rule.want))
		}
	}
}

// contractEvidenceKinds holds each operation to the kind of its evidence under
// this block's own digest, since only positive evidence of what an operation
// proves may justify its effect state (specs/state-reconciliation.md, attempts
// and resolution outcomes). An apply reporting either outcome on absence or a
// partial realization is neither changed nor unchanged, so nothing absent is
// recorded realized, and a removal reporting either on presence or a partial
// realization is neither, so nothing still running is recorded removed. An
// observation proves positive no effect from absence and partial from a
// partial realization, never completion, so nothing absent or half built is
// resolved done. A binding whose removal retains what its apply realized
// leaves that absence unknown instead, and is held to the no-effect evidence
// its spec names, when it names one, as absence is held elsewhere; an
// indivisible one leaves partial evidence unknown, as its spec says. Neither
// operation accepts that no-effect evidence, since a direct result with
// positive no effect is never success. The presence and absence fixtures are
// those contractEvidenceControls proves the other operation accepts, so
// refusing them is the kind check's alone. An observation here is an apply's
// resolution; contractRemovalObservations holds a destroy's resolution to the
// same fixtures.
func contractEvidenceKinds(t *testing.T, row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	presence := contractPresence(t, row, execution, block.RequestDigest)
	absence := contractAbsence(t, row, execution, block.RequestDigest)
	partial := contractPartial(t, row, execution, block.RequestDigest)
	attempts := []struct {
		operation string
		property  string
		evidence  []json.RawMessage
	}{
		{"apply", "apply-evidence-proves-presence", []json.RawMessage{absence, partial}},
		{"destroy", "destroy-evidence-proves-absence", []json.RawMessage{presence, partial}},
	}
	var noEffect json.RawMessage
	if row.noEffect != nil || row.noEffectOf != nil {
		noEffect = contractNoEffect(t, row, execution, block.RequestDigest)
		attempts[0].evidence = append(attempts[0].evidence, noEffect)
		attempts[1].evidence = append(attempts[1].evidence, noEffect)
	}
	if contractReads(row, "observe-removal-reads-presence", reconciliation.EffectNoEffect) == reconciliation.EffectCompleted {
		attempts[1].evidence = attempts[1].evidence[1:]
	}
	for _, attempt := range attempts {
		if row.retirementOnly && attempt.operation == "destroy" || !contractRuns(row, attempt.operation) {
			continue
		}
		for _, outcome := range []reconciliation.Outcome{reconciliation.OutcomeChanged, reconciliation.OutcomeUnchanged} {
			for _, evidence := range attempt.evidence {
				runner.script(lifecycle.RunResult{Outcome: outcome, Evidence: evidence}, nil)
				result, _, err := contractCall(capability, attempt.operation, execution)
				if result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged {
					findings.record(row, attempt.property, fmt.Sprintf("%s: %s on %s gave %q", block.ID, outcome, evidence, result.Outcome))
				}
				contractProofSlot(row, attempt.operation, block, evidence, result, err, findings)
			}
		}
	}
	type observationRule struct {
		property string
		evidence json.RawMessage
		want     reconciliation.EffectState
		unproved bool
	}
	observations := []observationRule{
		{"observe-absence-proves-no-effect", absence, reconciliation.EffectNoEffect, row.retains},
		{"observe-partial-proves-partial", partial, reconciliation.EffectPartial, row.indivisible},
	}
	if noEffect != nil {
		observations = append(observations, observationRule{"observe-no-effect-proves-no-effect", noEffect, reconciliation.EffectNoEffect, false})
	}
	for _, observed := range observations {
		if !contractRuns(row, "observe") {
			break
		}
		want := observed.want
		if observed.unproved {
			want = reconciliation.EffectUnknown
		}
		want = contractReads(row, observed.property, want)
		runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: observed.evidence}, nil)
		if observed.property == "observe-absence-proves-no-effect" && row.absenceRefusal != "" {
			runner.refusing(row.absenceRefusal)
		}
		if _, observation, _ := contractCall(capability, "observe", execution); observation.Effect != want {
			findings.record(row, observed.property,
				fmt.Sprintf("%s: an observation of %s proved %q, want %q", block.ID, observed.evidence, observation.Effect, want))
		}
	}
}

// contractEvidenceControls proves the evidence fixtures sound: presence naming
// this block's digest is accepted by an apply reporting either outcome and
// observed as completion, and absence naming it proves the removal. A fixture
// a binding no longer accepts fails the suite itself, because a refusal of its
// foreign copy would then prove nothing about the digest, nor a refusal of it
// by the other operation anything about the kind. The partial fixture is
// presence with its postcondition unproved; the observe-partial-proves-partial
// property is its control.
func contractEvidenceControls(t *testing.T, row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner) []string {
	t.Helper()
	var failures []string
	presence := contractPresence(t, row, execution, block.RequestDigest)
	absence := contractAbsence(t, row, execution, block.RequestDigest)
	applyWant := reconciliation.OutcomeUnchanged
	if row.applyOutcome != "" {
		applyWant = row.applyOutcome
	}
	destroyWant := reconciliation.OutcomeChanged
	switch {
	case row.destroyOutcome != "":
		destroyWant = row.destroyOutcome
	case row.retirementOnly:
		destroyWant = reconciliation.OutcomeUnchanged
	}
	controls := []struct {
		operation string
		outcome   reconciliation.Outcome
		evidence  json.RawMessage
		want      reconciliation.Outcome
	}{
		{"apply", "changed", presence, reconciliation.OutcomeChanged},
		{"apply", "unchanged", presence, applyWant},
		{"destroy", destroyWant, absence, destroyWant},
	}
	for _, control := range controls {
		if !contractRuns(row, control.operation) {
			continue
		}
		runner.script(lifecycle.RunResult{Outcome: control.outcome, Evidence: control.evidence}, nil)
		if result, _, err := contractCall(capability, control.operation, execution); result.Outcome != control.want {
			failures = append(failures, fmt.Sprintf("%s: the evidence fixture %s no longer proves a %s of %s reporting %s (%q, want %q, %v)",
				row.implementation, control.evidence, control.operation, block.ID, control.outcome, result.Outcome, control.want, contractWhy(err)))
		}
	}
	if !contractRuns(row, "observe") {
		return failures
	}
	runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: presence}, nil)
	if _, observation, err := contractCall(capability, "observe", execution); observation.Effect != reconciliation.EffectCompleted {
		failures = append(failures, fmt.Sprintf("%s: the presence evidence fixture %s is no longer observed as the completion of %s (%q, %v)",
			row.implementation, presence, block.ID, observation.Effect, contractWhy(err)))
	}
	return failures
}

// contractPresence is the row's presence evidence for the attempt's block,
// naming one request digest.
func contractPresence(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	fields := row.presence(t, execution)
	fields["request"] = digest
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// contractPartial is the row's partial realization of the attempt's block,
// naming one request digest: its presence evidence with the postcondition
// unproved, so everything the frozen request names is reported present while
// the adapter proved no settled state, which every binding that is not
// indivisible reads as this context's work part way through. A binding whose
// removal reads only what it takes back reads it, for a removal, as no effect.
func contractPartial(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	fields := row.presence(t, execution)
	fields["request"], fields["postcondition"] = digest, false
	contractOverlay(fields, row.partial)
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// contractUnready is the row's presence evidence with its readiness unproved,
// naming one request digest: everything the removal takes back reported
// present while no listener answered, as a service whose one probe went
// unanswered reports it, or while an emulated BMC reported no power state.
// The field is emptied in its own type, a list or a string.
func contractUnready(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	var unready any = []any{}
	if _, text := row.presence(t, execution)[row.readiness].(string); text {
		unready = ""
	}
	return contractPresenceOver(t, row, execution, digest, map[string]any{row.readiness: unready})
}

// contractRemovalPartial is the row's partial removal, naming one request
// digest: its presence evidence with removalPartial over it.
func contractRemovalPartial(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	return contractPresenceOver(t, row, execution, digest, row.removalPartial)
}

// contractPresenceOver is the row's presence evidence with fields replaced,
// naming one request digest.
func contractPresenceOver(t *testing.T, row contractRow, execution lifecycle.Execution, digest string, over map[string]any) json.RawMessage {
	t.Helper()
	fields := row.presence(t, execution)
	maps.Copy(fields, over)
	fields["request"] = digest
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// contractNoEffect is the row's positive no-effect evidence for one request
// digest: nothing the apply would realize reported, and what the binding's own
// spec requires to prove it.
func contractNoEffect(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	fields := map[string]any{"request": digest}
	contractOverlay(fields, row.noEffect)
	if row.noEffectOf != nil {
		contractOverlay(fields, row.noEffectOf(t, execution))
	}
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// contractContextOf is the context a frozen request names, as the attempt that
// runs it would carry.
func contractContextOf(block reconciliation.Block) string {
	var request struct {
		Identity struct {
			Context string `json:"context"`
		} `json:"identity"`
	}
	_ = json.Unmarshal(block.Request, &request)
	return request.Identity.Context
}

// contractAbsence is absence evidence for one request digest: removal proved,
// nothing owned left, and what the binding's own evidence adds.
func contractAbsence(t *testing.T, row contractRow, execution lifecycle.Execution, digest string) json.RawMessage {
	t.Helper()
	fields := map[string]any{"absent": true, "postcondition": true, "request": digest}
	contractOverlay(fields, row.absence)
	if row.absenceOf != nil {
		contractOverlay(fields, row.absenceOf(t, execution))
	}
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// contractOverlay lays fields over evidence; a nil value leaves the field out,
// for evidence whose own type has no such field.
func contractOverlay(fields, over map[string]any) {
	for key, value := range over {
		if value == nil {
			delete(fields, key)
			continue
		}
		fields[key] = value
	}
}

// contractMachinePresence proves a libvirt machine realized: the hypervisor
// answered with the frozen domain, owned, every frozen disk present at its
// size, and the controller unit running the frozen image and exposing the
// frozen system with a power state.
func contractMachinePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := libvirt.DecodeMachineRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	disks := []map[string]any{}
	for _, disk := range request.Disks {
		observed := map[string]any{"name": disk.Name, "present": true, "sizeGiB": disk.SizeGiB}
		if disk.Media == "ssd" {
			observed["bus"], observed["target"], observed["rotationRate"] = disk.Bus, disk.Target, disk.RotationRate
		}
		disks = append(disks, observed)
	}
	return map[string]any{
		"postcondition": true, "answered": true, "domain": request.Domain, "owned": true, "state": "running",
		"unit": "active", "controller": request.Controller.Image, "system": request.UUID, "power": "On", "disks": disks,
		"definition": lifecycletest.LibvirtDefinition(request),
	}
}

// contractBareMetalPresence proves a physical machine answered: an identity,
// a power state and every declared hardware address in its inventory.
func contractBareMetalPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := baremetal.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"postcondition": true, "uuid": contractBareMetalUUID, "manufacturer": "Contract", "model": "Contract",
		"serial": "CONTRACT1", "power": "On", "addresses": request.Addresses(),
	}
}

// contractKubeVirtHostPresence proves a provider's host: a Kubernetes API with
// OpenShift Virtualization, a cluster identity, a migratable root class, a
// published upload proxy and every network present.
func contractKubeVirtHostPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := kubevirt.DecodeHostRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	networks := []any{}
	for _, network := range request.Networks {
		held := map[string]any{"attachment": network.Attachment, "cniType": "bridge", "present": true}
		if network.Derived != "" {
			held["cniType"], held["topology"] = "ovn-k8s-cni-overlay", "localnet"
		}
		networks = append(networks, held)
	}
	return map[string]any{
		"failures": []any{}, "kubeSystemUID": "6c1f2b8e-0000-4000-8000-000000000001", "macPool": "outside", "networks": networks,
		"postcondition": true, "readWriteMany": true, "rootAccessModes": []any{"ReadWriteMany"}, "rootVolumeMode": "Block", "schedulableNodes": 3,
		"server": "https://api.host.example.test:6443", "storageClass": "guest-block-storage",
		"uploadProxy": "https://cdi-uploadproxy.apps.host.example.test", "version": "v1.34.2",
	}
}

// contractInstallationPresence proves an installation finished: the frozen
// marker for this block's digest, the frozen address answering on a host key
// as the fleet account, the media ejected, the machine running and every
// publication its boot needs present, its tree extracted from the frozen DVD.
func contractInstallationPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := installation.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := installation.MarkerFor(request, execution.Block.RequestDigest)
	if err != nil {
		t.Fatal(err)
	}
	presence := map[string]any{
		"postcondition": true, "marker": string(marker), "address": request.Address,
		"hostKey": contractHostKey(t), "reachable": true,
		"power": "On", "image": true, "tree": request.Tree != nil,
		"network": true, "networkReboot": true, "networkReading": "compared", "networkDifferences": []any{},
		"os":      map[string]any{"id": "rhel", "versionId": request.ExpectedRelease},
		"selinux": request.Requires.SELinux,
	}
	if request.TreeMedia != nil {
		presence["treeIdentity"] = request.TreeMedia.SHA256
	}
	presence["update"] = map[string]any{"kernel": "", "packages": 0, "pin": "", "rebooted": false, "release": "", "state": "none", "transaction": 0}
	if request.Update != nil {
		pin := "variable"
		if request.Registration != nil {
			pin = "release"
		}
		presence["update"] = map[string]any{"kernel": "5.14.0-611.5.1.el9_7.x86_64", "packages": 0, "pin": pin, "rebooted": false,
			"release": request.ExpectedRelease, "state": "complete", "transaction": 0}
	}
	return presence
}

// contractHostPresence proves a provider host realized: the closure present,
// every frozen driver daemon active and enabled, the URI answering, the pool
// active, set to autostart and targeting its directory beside it, and every
// frozen network present, managed ones active, owned and set to autostart. The
// directory is always reported, because the adapter
// publishes no evidence without it.
func contractHostPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := libvirt.DecodeHostRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	services := []map[string]any{}
	for _, name := range request.Services {
		services = append(services, map[string]any{"name": name, "state": "active", "enabled": true})
	}
	networks := []map[string]any{}
	for _, network := range request.Networks {
		networks = append(networks, map[string]any{
			"name": network.Name, "managed": network.Managed, "answered": network.Managed, "bridge": true, "state": "active", "owned": network.Managed,
			"definition": network.Managed, "autostart": network.Managed,
		})
	}
	ready := map[string]any{"name": request.FirewallReadyUnit, "answered": true}
	if len(request.Legs) > 0 || slices.ContainsFunc(request.Networks, func(network libvirt.Network) bool { return network.Managed }) {
		ready["present"], ready["owned"], ready["enabled"], ready["ready"], ready["state"] = true, true, true, true, "active"
	}
	refusal := map[string]any{"name": request.VLANRefusalUnit, "answered": true, "routes": request.RefusedPrefixes}
	if len(request.RefusedPrefixes) > 0 {
		refusal["present"], refusal["owned"], refusal["enabled"], refusal["state"] = true, true, true, "active"
	}
	return map[string]any{
		"postcondition": true, "hypervisor": true, "services": services, "uri": true, "pool": "active", "poolAnswered": true, "networks": networks,
		"firewallReady": ready, "vlanRefusal": refusal, "connectionsAnswered": true, "routing": map[string]any{"name": request.RoutingUnit, "answered": true},
		"carrierPolicy": map[string]any{"answered": true, "definition": true, "name": "90-bootwright-" + request.Identity.Context + "-" + request.Identity.Object + "-vlan-carrier.conf", "present": len(request.Legs) > 0, "owned": len(request.Legs) > 0},
		"directory":     true, "poolAutostart": true, "poolOwned": true,
	}
}

// contractMediaPresence proves boot media published from this block's request
// by the declared release's installer.
func contractMediaPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := agentinstall.DecodeMediaRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"postcondition": true, "image": true, "inputs": execution.Block.RequestDigest, "installer": request.Release.Version,
	}
}

// contractClusterPresence proves the cluster this operation installed answers
// at the declared release, reports its installation completed, holds every
// declared node and presents no boot media.
func contractClusterPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := agentinstall.DecodeInstallRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	identity := "contract-cluster-identity"
	return map[string]any{
		"postcondition": true, "identity": identity, "cluster": identity, "release": request.Release.Version, "completed": true,
		"booted": true, "inserted": true,
	}
}

// contractServicePresence proves a managed network service realized: its unit
// active, the frozen image running since after every file it runs from was
// published, its content root present and every probe target answering on the
// frozen port, one that serves TLS presenting the certificate the attempt binds.
func contractServicePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := managedservice.DecodeRequest(execution.Block.Request, contractServiceVersion(execution.Block.Implementation))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := ""
	if request.TLS != nil {
		certificate, err := artifactserver.ValidateServingCertificate(execution.Material[request.TLS.Secret], request.TLS.Secret, execution.Context, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		fingerprint = certificate.Fingerprint
	}
	answers := []map[string]any{}
	for _, address := range request.ProbeTargets() {
		answer := map[string]any{"address": address, "answer": "contract answer", "port": request.Port}
		if fingerprint != "" {
			answer["fingerprint"] = fingerprint
		}
		answers = append(answers, answer)
	}
	return map[string]any{
		"postcondition": true, "unit": "active", "container": request.Image, "contentRoot": true, "answers": answers,
		"startedAfterFiles": true,
	}
}

// contractServiceVersion is the request version the managed service bound to
// implementation writes, which is not its implementation's own name.
func contractServiceVersion(implementation string) string {
	for _, definition := range managedServiceDefinitions() {
		if definition.Implementation == implementation {
			return definition.Version
		}
	}
	return ""
}

// contractArtifactServerPresence proves an artifact server realized: its unit
// active, the frozen image running, its content root present, and every probe
// target answering with an HTTP status line, each HTTPS one presenting the
// certificate the attempt binds.
func contractArtifactServerPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := artifactserver.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := ""
	if request.TLS != nil {
		certificate, err := artifactserver.ValidateServingCertificate(execution.Material[request.TLS.Secret], request.TLS.Secret, execution.Context, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		fingerprint = certificate.Fingerprint
	}
	listeners := []map[string]any{}
	for _, target := range request.ProbeTargets() {
		listener := map[string]any{"address": target.Address, "name": target.Name, "port": target.Port, "protocol": target.Protocol, "status": "HTTP/1.1 200 OK"}
		if target.Protocol == "https" {
			listener["fingerprint"] = fingerprint
		}
		listeners = append(listeners, listener)
	}
	return map[string]any{
		"postcondition": true, "unit": "active", "container": request.Image, "contentRoot": true, "listeners": listeners, "startedAfterFiles": true,
	}
}

// contractObservations proves a failed or empty observation proves nothing,
// for an apply's resolution and a removal's alike, and that a probe reading
// one is never quiescent. A removal that observes nothing reads no evidence,
// so only its request check holds it.
func contractObservations(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	scripted := []struct {
		name   string
		result lifecycle.RunResult
		err    error
	}{
		{"after a runner failure", lifecycle.RunResult{}, errors.New("the observation could not be made")},
		{"on empty evidence", lifecycle.RunResult{Outcome: "unchanged", Evidence: json.RawMessage(`{}`)}, nil},
	}
	for _, script := range scripted {
		if contractRuns(row, "observe") {
			runner.script(script.result, script.err)
			if _, observation, _ := contractCall(capability, "observe", execution); observation.Effect != reconciliation.EffectUnknown {
				findings.record(row, "observe-unproved", fmt.Sprintf("%s: an observation %s proved %q", block.ID, script.name, observation.Effect))
			}
		}
		if contractRemovalReads(capability, block) && contractRuns(row, "observe-removal") {
			runner.script(script.result, script.err)
			if _, observation, _ := contractCall(capability, "observe-removal", execution); observation.Effect != reconciliation.EffectUnknown {
				findings.record(row, "observe-removal-unproved", fmt.Sprintf("%s: a removal observation %s proved %q", block.ID, script.name, observation.Effect))
			}
		}
		if !row.probes {
			continue
		}
		runner.script(script.result, script.err)
		quiescence, err := capability.Quiescent(context.Background(), contractProbeOf(execution))
		if err == nil && quiescence.Settled() {
			findings.record(row, "quiescence-unproved", fmt.Sprintf("%s: a probe %s reads quiescent", block.ID, script.name))
		}
	}
}

// contractObservationFailures proves an observation that could not run returns
// the runner's failure with the effect unknown, so the engine records why
// (specs/state-reconciliation.md, Attempts and unknown outcomes).
func contractObservationFailures(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	failed := diagnostics.NewFailureWithRemediation("lifecycle.state", "the observation could not reach its target", "", "restore its target")
	for _, operation := range contractObservationOperations(row, capability, block) {
		runner.script(lifecycle.RunResult{}, failed)
		_, observation, err := contractCall(capability, operation, execution)
		if !reflect.DeepEqual(diagnostics.Of(err), diagnostics.Of(failed)) || observation.Effect != reconciliation.EffectUnknown {
			findings.record(row, "observe-returns-runner-failure", fmt.Sprintf("%s: %s after a runner failure returned %q (%v)", block.ID, operation, observation.Effect, diagnostics.Of(err)))
		}
	}
}

// contractUnresolved proves a binding names why a resolution left one of its
// blocks unknown from the evidence that resolution recorded
// (specs/state-reconciliation.md, Attempts and unknown outcomes). Every
// binding either explains, with a closed cause, a subject, a reason and a
// remedy, or declares with a spec section that it records no evidence that can
// stay unknown. Its row's drift, which its apply's observation reads as unknown
// and returns as evidence rather than as a failure, is explained, and no two
// kinds of evidence it explains share a reason. A declaration is refused when
// the binding explains anything or its drift reads as unknown.
func contractUnresolved(t *testing.T, row contractRow, example contractExample, block reconciliation.Block, capability lifecycle.Capability, runner *contractRunner, findings *contractFindings) {
	t.Helper()
	declared := capability.Contract().RecordsNoUnknownEvidence
	declares := declared != ""
	if declares && !specAnchorExists(t, declared) {
		findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: it declares it records no evidence that can stay unknown without naming an existing spec section: %q", block.ID, declared))
	}
	variants := []struct {
		name     string
		evidence json.RawMessage
	}{{"empty evidence", nil}, {"undecodable evidence", json.RawMessage(`"undecodable"`)}}
	if row.drift != nil {
		execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
		runner.leave(t, row, execution)
		drift := contractPresenceOver(t, row, execution, block.RequestDigest, row.drift)
		variants = append(variants, struct {
			name     string
			evidence json.RawMessage
		}{"its drift", drift})
		if contractRuns(row, "observe") {
			runner.script(lifecycle.RunResult{Outcome: "unchanged", Evidence: drift}, nil)
			_, observation, err := contractCall(capability, "observe", execution)
			switch {
			case observation.Effect != reconciliation.EffectUnknown:
				findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: its drift reads as %q, not unknown", block.ID, observation.Effect))
			case declares:
				findings.record(row, "observe-unknown-explained", block.ID+": it declares it records no evidence that can stay unknown, yet its drift reads as unknown")
			case len(diagnostics.Of(err)) != 0:
				findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: its drift is returned as the failure %v, so a resolution records that failure and never reads the evidence", block.ID, diagnostics.Of(err)))
			}
		}
	}
	reasons := map[string]string{}
	for _, variant := range variants {
		unresolved, explains := capability.Unresolved(reconciliation.Apply, block, variant.evidence, nil)
		switch {
		case !explains && variant.name == "its drift" && !declares:
			findings.record(row, "observe-unknown-explained", block.ID+": its drift is not explained")
		case !explains:
		case declares:
			findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: it declares it records no evidence that can stay unknown, yet explains %s", block.ID, variant.name))
		case !slices.Contains(lifecycle.UnknownKinds(), unresolved.Cause) || unresolved.Subject == "" || unresolved.Reason == "" || unresolved.Remedy == "":
			findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: %s is explained without a closed cause, a subject, a reason and a remedy: %+v", block.ID, variant.name, unresolved))
		case unresolved.Reason == contractGeneralReason:
			findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: %s is explained with the engine's general reason", block.ID, variant.name))
		case reasons[unresolved.Reason] != "":
			findings.record(row, "observe-unknown-explained", fmt.Sprintf("%s: %s and %s share the reason %q", block.ID, reasons[unresolved.Reason], variant.name, unresolved.Reason))
		default:
			reasons[unresolved.Reason] = variant.name
		}
	}
	if !declares && len(reasons) == 0 {
		findings.record(row, "observe-unknown-explained", block.ID+": it names no reason for any unknown evidence and declares none it records")
	}
}

// contractGeneralReason is the engine's reason for evidence no capability
// explains, which a capability's own explanation never repeats.
const contractGeneralReason = "its observation proved neither the effect nor its absence"

// contractMaterial synthesizes well-formed material for every Secret a plan
// declares, by the type its declaration names.
func contractMaterial(t *testing.T, example contractExample, references []string) map[string]secrets.Material {
	t.Helper()
	material := map[string]secrets.Material{}
	for _, reference := range references {
		declaration, found := example.state.Effective().Find(api.Secret, reference)
		if !found {
			t.Fatalf("the plan declares the Secret %s, which the example does not", reference)
		}
		switch kind := declaration.Spec().Get("type").Text(); kind {
		case "tlsCertificate":
			material[reference] = contractServingCertificate(t, contractServedAddresses(t, example))
		case "usernamePassword":
			material[reference] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("admin"), secrets.PasswordPart: []byte("contract-password")})
		case "dockerConfigJson":
			material[reference] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte(`{"auths":{"quay.io":{"auth":"cXVheTpzZWNyZXQ="},"registry.example.test":{"auth":"Y29udHJhY3Q6c2VjcmV0"}}}`)})
		case "sshKeyPair":
			material[reference] = contractKeyPair(t, reference)
		case "caBundle":
			certificate, _ := contractServingCertificate(t, nil).Part(secrets.CertificatePart)
			material[reference] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.CertificatePart: certificate})
		case "opaque", "token":
			material[reference] = secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: []byte("contract-value")})
		default:
			t.Fatalf("the Secret %s is a %s, which the suite synthesizes no material for", reference, kind)
		}
	}
	return material
}

// contractServedAddresses is every endpoint address the example's artifact
// servers and registries froze, which a serving certificate must cover.
func contractServedAddresses(t *testing.T, example contractExample) []string {
	t.Helper()
	var addresses []string
	for _, block := range example.plan.Blocks {
		if block.Implementation == registry.Implementation {
			request, err := managedservice.DecodeRequest(block.Request, managedservice.RequestVersion)
			if err != nil {
				t.Fatal(err)
			}
			for _, address := range request.ServedAddresses() {
				if !slices.Contains(addresses, address) {
					addresses = append(addresses, address)
				}
			}
		}
		if block.Implementation != artifactserver.Implementation {
			continue
		}
		request, err := artifactserver.DecodeRequest(block.Request)
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range request.Endpoints {
			if !slices.Contains(addresses, endpoint.Address) {
				addresses = append(addresses, endpoint.Address)
			}
		}
	}
	return addresses
}

// contractServingCertificate is a self-signed, non-CA server certificate valid
// now whose subject alternative names cover every address.
func contractServingCertificate(t *testing.T, addresses []string) secrets.Material {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "contract.example.test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: false,
	}
	for _, address := range addresses {
		if ip := net.ParseIP(address); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, address)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.CertificatePart: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		secrets.PrivateKeyPart:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}),
	})
}

// contractKeyPair is an ed25519 SSH key pair in the OpenSSH encodings a bound
// sshKeyPair Secret carries.
func contractKeyPair(t *testing.T, comment string) secrets.Material {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := ssh.MarshalPrivateKey(private, comment)
	if err != nil {
		t.Fatal(err)
	}
	authorized, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return secrets.NewMaterial(map[secrets.Part][]byte{
		secrets.PrivateKeyPart: pem.EncodeToMemory(encoded),
		secrets.PublicKeyPart:  ssh.MarshalAuthorizedKey(authorized),
	})
}

// TestEveryBindingJoinsTheCapabilityContractSuite keeps the suite's rows and
// this build's bindings one list: a binding with no row, or a row naming no
// binding, fails.
func TestEveryBindingJoinsTheCapabilityContractSuite(t *testing.T) {
	t.Parallel()
	rows := map[lifecycle.CapabilityBinding]bool{}
	for _, row := range contractRows() {
		if rows[row.binding()] {
			t.Errorf("%s/%s has two rows", row.kind, row.implementation)
		}
		rows[row.binding()] = true
	}
	for _, binding := range buildCapabilities(systemClock{}, controllerDependencies{}, nil).Bindings() {
		if !rows[contractIdentity(binding)] {
			t.Errorf("%s/%s is offered by this build but has no row in the capability contract suite", binding.Kind, binding.Implementation)
		}
		delete(rows, contractIdentity(binding))
	}
	for binding := range rows {
		t.Errorf("the capability contract suite has a row for %s/%s, which this build does not offer", binding.Kind, binding.Implementation)
	}
}

// TestEveryBindingNamesTheSecretsItsRequestReferences keeps a rebind from
// guessing which blocks use a Secret: a capability this build offers that
// cannot name them fails here rather than at an operator's rebind.
func TestEveryBindingNamesTheSecretsItsRequestReferences(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	for _, binding := range resolver.Bindings() {
		capability, found := resolver.Resolve(binding.Kind, binding.Implementation)
		if _, named := capability.(lifecycle.SecretReferencer); !found || !named {
			t.Errorf("%s/%s is offered by this build but cannot name the Secrets its request references", binding.Kind, binding.Implementation)
		}
		if _, classifies := capability.(lifecycle.SecretClassifier); !found || !classifies {
			t.Errorf("%s/%s is offered by this build but cannot name the class of the Secrets its request references", binding.Kind, binding.Implementation)
		}
	}
}

// TestEveryReferencedSecretIsClassified keeps a live binding's hold to effect
// material: every Secret a block of a contract example references has its
// class named by its capability, so none is held only because it was left
// unclassified.
func TestEveryReferencedSecretIsClassified(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	offered := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	examples := map[string]contractExample{}
	for _, row := range contractRows() {
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, _ := offered.Resolve(row.kind, row.implementation)
		for _, block := range example.frozen(row.binding()) {
			references, err := capability.(lifecycle.SecretReferencer).SecretReferences(block)
			if err != nil {
				t.Fatalf("%s: %v", block.ID, err)
			}
			classes, err := capability.(lifecycle.SecretClassifier).SecretClasses(block)
			if err != nil {
				t.Fatalf("%s: %v", block.ID, err)
			}
			for _, reference := range references {
				if classes.Of(reference) == "" {
					t.Errorf("%s/%s block %s references Secret %s without naming its class", row.kind, row.implementation, block.ID, reference)
				}
			}
		}
	}
}

// TestEveryBindingThatReferencesSecretsProvesThem keeps every bound Secret
// proved before registration: a capability whose block of a contract example
// references a Secret proves its material on bind and rebind, or declares the
// spec that states it checks none.
func TestEveryBindingThatReferencesSecretsProvesThem(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	offered := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	examples := map[string]contractExample{}
	checked := 0
	for _, row := range contractRows() {
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		capability, _ := offered.Resolve(row.kind, row.implementation)
		referenced := false
		for _, block := range example.frozen(row.binding()) {
			references, err := capability.(lifecycle.SecretReferencer).SecretReferences(block)
			if err != nil {
				t.Fatalf("%s: %v", block.ID, err)
			}
			referenced = referenced || len(references) != 0
		}
		if !referenced {
			continue
		}
		checked++
		_, proves := capability.(interface {
			ProveBinding(context.Context, string, reconciliation.Block, map[string]secrets.Material) error
		})
		exemption := capability.Contract().NoMaterialRule
		exempt := exemption != ""
		switch {
		case proves && exempt:
			t.Errorf("%s/%s both proves its bound material and declares it checks none", row.kind, row.implementation)
		case exempt && !specAnchorExists(t, exemption):
			t.Errorf("%s/%s declares it checks no bound material without naming an existing spec section that states it: %q", row.kind, row.implementation, exemption)
		case !proves && !exempt:
			t.Errorf("%s/%s references bound Secrets in example %s but neither proves their material before registration nor declares why it checks none", row.kind, row.implementation, row.example)
		}
	}
	if checked == 0 {
		t.Fatal("no contract example references a Secret")
	}
}

func TestEveryContractReasonCitesAnExistingSection(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		contract := bound.Contract()
		for _, reason := range []string{contract.RetiresOffline, contract.NoRootReset, contract.NoMaterialRule,
			contract.RecordsNoUnknownEvidence, contract.Preparation} {
			if reason != "" && !specAnchorExists(t, reason) {
				t.Errorf("%s/%s has a reason with no spec anchor: %q", binding.Kind, binding.Implementation, reason)
			}
		}
		for _, group := range contract.Convergible {
			if !specAnchorExists(t, group.Reason) {
				t.Errorf("%s/%s has a convergence group with no spec anchor: %q", binding.Kind, binding.Implementation, group.Reason)
			}
		}
	}
}

func TestEveryConvergibleFieldIsAFrozenRequestPath(t *testing.T) {
	t.Parallel()
	requests := map[string]map[string]bool{}
	for _, version := range contractVersions() {
		paths := map[string]bool{}
		for _, field := range schemaFingerprint(version.request) {
			path, _, _ := strings.Cut(field, " ")
			paths[path] = true
		}
		requests[version.implementation] = paths
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		for _, group := range bound.Contract().Convergible {
			if len(group.Fields) == 0 {
				t.Errorf("%s/%s declares an empty convergence group", binding.Kind, binding.Implementation)
			}
			for _, field := range group.Fields {
				if !requests[binding.Implementation][field] {
					t.Errorf("%s/%s converges %q, which its frozen request does not name", binding.Kind, binding.Implementation, field)
				}
			}
		}
	}
}

var specAnchorCitation = regexp.MustCompile(`specs/([a-z0-9./-]+\.md)#([a-z0-9_-]+)`)

func specAnchorExists(t *testing.T, text string) bool {
	t.Helper()
	cited := specAnchorCitation.FindStringSubmatch(text)
	if cited == nil {
		return false
	}
	page, err := os.ReadFile("../../specs/" + cited[1])
	if err != nil {
		return false
	}
	fenced := false
	for _, line := range strings.Split(string(page), "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		if fenced || !strings.HasPrefix(line, "#") {
			continue
		}
		var slug strings.Builder
		for _, r := range strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#"))) {
			switch {
			case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '-' || r == '_':
				slug.WriteRune(r)
			case r == ' ':
				slug.WriteRune('-')
			}
		}
		if slug.String() == cited[2] {
			return true
		}
	}
	return false
}

func TestASpecAnchorCitationMustNameAnExistingSection(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"checks none (specs/secrets.md#bound-material-proof)":      true,
		"checks none (specs/secrets.md#no-such-section)":           false,
		"checks none (specs/no-such-page.md#bound-material-proof)": false,
		"checks none (specs/secrets.md)":                           false,
	} {
		if got := specAnchorExists(t, text); got != want {
			t.Errorf("specAnchorExists(%q) = %v, want %v", text, got, want)
		}
	}
}

// TestEveryQuiescenceProbesOrNamesItsDerivation keeps every quiescence answer
// read or ruled: each row probes through the runner or names, by an existing
// spec section, the rule that derives its answer; a binding with a power reader
// or a provider host whose role carries networks cannot derive, and a managed
// service derives by the consumer-edge rule.
func TestEveryQuiescenceProbesOrNamesItsDerivation(t *testing.T) {
	t.Parallel()
	offered := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	for _, row := range append(contractRows(), contractRowVariants()...) {
		capability, ok := offered.Resolve(row.kind, row.implementation)
		if !ok {
			t.Fatalf("%s/%s does not resolve", row.kind, row.implementation)
		}
		derived := row.quiescenceDerivedBy != ""
		_, readsPower := capability.(lifecycle.MachineStartPower)
		carriesNetworks := slices.Contains(capability.Contract().Carried, string(api.Network))
		switch {
		case row.probes == derived:
			t.Errorf("%s/%s must either probe its quiescence or name the rule that derives it, not both or neither", row.kind, row.implementation)
		case derived && readsPower:
			t.Errorf("%s/%s reads its Machine's power, so it probes its quiescence instead of deriving it", row.kind, row.implementation)
		case derived && carriesNetworks:
			t.Errorf("%s/%s owns networks other domains may use, so it probes its quiescence instead of deriving it", row.kind, row.implementation)
		case derived && !specAnchorExists(t, row.quiescenceDerivedBy):
			t.Errorf("%s/%s names no existing spec section for its derivation: %q", row.kind, row.implementation, row.quiescenceDerivedBy)
		case infrastructureservices.IsService(api.Kind(row.kind)) && capability.Contract().ServesDependants && !strings.Contains(row.quiescenceDerivedBy, "#consumer-edges"):
			t.Errorf("%s/%s is a managed service, so its quiescence follows the consumer-edge rule", row.kind, row.implementation)
		}
	}
}

func contractMirrorReleasePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := mirrorfill.DecodeReleaseRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("2", 64)
	components := []any{map[string]any{"name": "cli", "digest": "sha256:" + strings.Repeat("1", 64)}}
	signature := map[string]any{"digest": digest, "signer": request.Signature.Signers[0].Name}
	return map[string]any{"postcondition": true, "digest": digest, "components": components, "signature": signature, "version": mirrorfill.ReleaseEvidenceVersion}
}

func contractHardwarePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	if _, err := hardware.DecodeRequest(execution.Block.Request); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"postcondition": true, "addresses": []any{"52:54:00:00:00:21"}, "version": hardware.EvidenceVersion}
}

// TestEveryBoundSecretIsNamedByABlockThatBindsIt keeps a live binding's hold
// from leaning on another block: every Secret a capability's plan of a contract
// example binds, and every known_hosts pin its SSH placements claim, is named
// by a block that capability planned, so a plan holding that block alone holds
// it by its class.
func TestEveryBoundSecretIsNamedByABlockThatBindsIt(t *testing.T) {
	t.Parallel()
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	offered := buildCapabilities(systemClock{}, controllerDependencies{}, nil)
	examples := map[string]contractExample{}
	checked := 0
	for _, row := range contractRows() {
		example, built := examples[row.example]
		if !built {
			example = contractExampleOf(t, resolver, runner, row.example)
			examples[row.example] = example
		}
		contribution, planned := example.plans[row.binding()]
		if !planned {
			continue
		}
		capability, _ := offered.Resolve(row.kind, row.implementation)
		named := map[string]bool{}
		for _, block := range example.plan.Blocks {
			if !slices.ContainsFunc(contribution.Definitions, func(definition reconciliation.BlockDefinition) bool { return definition.ID == block.ID }) {
				continue
			}
			references, err := capability.(lifecycle.SecretReferencer).SecretReferences(block)
			if err != nil {
				t.Fatalf("%s: %v", block.ID, err)
			}
			for _, reference := range references {
				named[reference] = true
			}
		}
		bound := slices.Clone(contribution.Secrets)
		for _, claim := range contribution.SSHReservations {
			bound = append(bound, claim.KnownHostsRef)
		}
		for _, reference := range bound {
			if reference == "" {
				continue
			}
			checked++
			if !named[reference] {
				t.Errorf("%s/%s binds Secret %s in example %s, which none of its blocks names", row.kind, row.implementation, reference, row.example)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no contract example binds a Secret")
	}
}

func contractMirrorImagesPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := mirrorfill.DecodeImagesRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	images := []any{}
	for _, image := range request.Images {
		images = append(images, map[string]any{"repository": image.Repository, "digest": image.Digest, "verified": true})
	}
	return map[string]any{"postcondition": true, "images": images, "version": mirrorfill.ImagesEvidenceVersion}
}

func contractMirrorFilesPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := mirrorfill.DecodeFilesRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	files := []any{}
	for _, file := range request.Files {
		files = append(files, map[string]any{"path": file.Path, "verified": true})
	}
	return map[string]any{"postcondition": true, "files": files, "version": mirrorfill.FilesEvidenceVersion}
}

func contractTreePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := installation.DecodeTreeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"postcondition": true, "content": true, "tree": true, "identity": request.Media.SHA256, "version": installation.TreeEvidenceVersion}
}

func contractHostPorts(catalog api.Catalog) ([]hostfirewall.HostPortRequirement, error) {
	published, err := hostPortRequirements(catalog)
	if err != nil {
		return nil, err
	}
	// The contract resolver still owes the real typed restriction whenever a
	// recorded sign-on plan requires it. The ordinary grant below is synthetic.
	found := slices.DeleteFunc(published, func(requirement hostfirewall.HostPortRequirement) bool {
		return requirement.Exposure != machine.ExposureAuthBypass
	})
	for _, machine := range installation.InstalledMachines(catalog) {
		if hostfirewall.RealizesHostPorts(catalog, machine.Name()) {
			found = append(found, hostfirewall.HostPortRequirement{Machine: machine.Name(), Publisher: "contract-ingress", Networks: []string{"198.51.100.60/32"}, Exposure: "service", Open: "operator-access",
				Protocols: []string{"vrrp"}, Ports: []hostfirewall.HostPort{{Number: 443, Transport: "tcp"}}})
		}
	}
	return found, nil
}

func withContractHostPorts(resolver capabilityResolver, runner capabilityRunner) capabilityResolver {
	for index, bound := range resolver {
		switch bound.implementation {
		case hostfirewall.FirewallImplementation:
			resolver[index].capability = hostfirewall.New(runner).WithHostPorts(contractHostPorts)
		case ceph.SignOnImplementation:
			resolver[index].capability = ceph.NewSignOn(runner).WithProofs(cephDependencyProofs{}).
				WithFirewallProofs(cephSignOnFirewallProofs{probe: contractDashboardProbe{}})
		}
	}
	return resolver
}

type contractDashboardProbe struct{}

func (contractDashboardProbe) Reach(_ context.Context, address netip.Addr, ports []int) (vipprobe.Answer, vipprobe.Flow, error) {
	if !address.IsValid() || !slices.Equal(ports, []int{cephcluster.DashboardListenerPort}) {
		return vipprobe.ProbeError, vipprobe.Flow{}, errors.New("the contract probed something other than a dashboard listener")
	}
	return vipprobe.Silent, vipprobe.Flow{}, nil
}

func (contractDashboardProbe) Neighbour(vipprobe.Flow) (net.HardwareAddr, bool, error) {
	return nil, false, nil
}

func contractHostSELinuxPresence(_ *testing.T, _ lifecycle.Execution) map[string]any {
	prior := map[string]any{"kernelArguments": []any{"selinux=0"}, "mode": "disabled", "policy": "targeted", "runtime": "disabled"}
	return map[string]any{"postcondition": true, "version": hostselinux.EvidenceVersion, "state": "complete", "prior": prior}
}

func contractProvidedTimePresence(_ *testing.T, _ lifecycle.Execution) map[string]any {
	return map[string]any{"postcondition": true, "version": providedtime.EvidenceVersion, "state": "complete", "servers": []string{"192.0.2.1"}}
}

func contractProvidedRegistrationPresence(_ *testing.T, _ lifecycle.Execution) map[string]any {
	return map[string]any{"postcondition": true, "version": providedregistration.EvidenceVersion, "state": "converged",
		"consumer": "11111111-2222-3333-4444-555555555555"}
}

func contractProvidedUpdatePresence(_ *testing.T, _ lifecycle.Execution) map[string]any {
	return map[string]any{"postcondition": true, "version": providedupdate.EvidenceVersion, "state": "complete",
		"release": "9.8", "packages": 2, "rebooted": true}
}

// contractReads is what an observation of this property's evidence is read as:
// the row's own reading, when its spec differs, or the contract's.
func contractReads(row contractRow, property string, want reconciliation.EffectState) reconciliation.EffectState {
	if own, differs := row.reads[property]; differs {
		return own
	}
	return want
}

// contractWhy is an error's first diagnostic, the code and message a refusal
// carries.
func contractWhy(err error) string {
	if found := diagnostics.Of(err); len(found) != 0 {
		return found[0].Code + ": " + found[0].Message
	}
	return fmt.Sprint(err)
}

// contractRunsAny reports whether any operation of the binding reaches the
// runner, so the properties that script one apply to it.
func contractRunsAny(row contractRow) bool {
	for _, operation := range []string{"apply", "observe", "destroy", "observe-removal"} {
		if _, free := row.runnerFree[operation]; !free {
			return true
		}
	}
	return false
}

// contractRunnerFree holds the operations a row answers from the frozen block
// to the contract that needs no runner. Handed the evidence its dependencies
// left, an apply or its observation accepts it and repeats the same answer;
// handed none, every such operation refuses before any effect.
func contractRunnerFree(row contractRow, block reconciliation.Block, capability lifecycle.Capability, execution lifecycle.Execution, runner *contractRunner, findings *contractFindings) {
	bare := execution
	bare.Proved, bare.ApplyProved = nil, nil
	unremoved := execution
	unremoved.RemovalProved = nil
	for _, operation := range slices.Sorted(maps.Keys(row.runnerFree)) {
		runner.script(lifecycle.RunResult{Outcome: "changed", Evidence: json.RawMessage(`{}`)}, nil)
		first, firstObservation, firstErr := contractCall(capability, operation, execution)
		second, secondObservation, secondErr := contractCall(capability, operation, execution)
		if firstErr != nil || secondErr != nil {
			findings.record(row, "runner-free-accepts-its-evidence", fmt.Sprintf("%s: %s refused the evidence its dependencies left: %s", block.ID, operation, contractWhy(errors.Join(firstErr, secondErr))))
		} else if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(firstObservation, secondObservation) {
			findings.record(row, "runner-free-repeats-its-answer", block.ID+": "+operation+" answered a repeat differently")
		}
		without := []lifecycle.Execution{bare}
		if len(execution.RemovalProved) != 0 && (operation == "destroy" || operation == "observe-removal") {
			unerased := execution
			unerased.RemovalProved = slices.DeleteFunc(slices.Clone(execution.RemovalProved), func(pair lifecycle.RemovalEvidence) bool {
				return pair.Applied.Implementation == physicalerase.EraseImplementation
			})
			without = []lifecycle.Execution{bare, unremoved, unerased}
		}
		for _, missing := range without {
			result, observation, err := contractCall(capability, operation, missing)
			proved := result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged || observation.Effect != "" && observation.Effect != reconciliation.EffectUnknown
			if len(diagnostics.Of(err)) == 0 || proved {
				findings.record(row, "runner-free-refuses-without-evidence", fmt.Sprintf("%s: %s without the evidence its dependencies or its removal left proved %t (%v)", block.ID, operation, proved, err))
			}
		}
		if row.unretired != "" && (operation == "destroy" || operation == "observe-removal") {
			surviving := execution
			surviving.RetiredWithHosts = false
			result, observation, err := contractCall(capability, operation, surviving)
			proved := result.Outcome == reconciliation.OutcomeChanged || result.Outcome == reconciliation.OutcomeUnchanged || observation.Effect != "" && observation.Effect != reconciliation.EffectUnknown
			if found := diagnostics.Of(err); len(found) == 0 || found[0].Code != row.unretired || proved {
				findings.record(row, "runner-free-refuses-unretired", fmt.Sprintf("%s: %s of hosts the destroy keeps proved %t (%s), not the refusal %s", block.ID, operation, proved, contractWhy(err), row.unretired))
			}
		}
		if len(runner.sent()) != 0 {
			findings.record(row, "runner-free-never-reaches-the-runner", fmt.Sprintf("%s: %s, which its row says needs no runner, reached it", block.ID, operation))
		}
	}
}

// contractPropertyOperations names, for each property that scripts the runner,
// the operations it needs to reach it; a property it does not list holds every
// binding.
var contractPropertyOperations = map[string][]string{
	"apply-request": {"apply"}, "apply-outcome-of-runner-error": {"apply"}, "apply-evidence-proves-request": {"apply"},
	"apply-evidence-proves-presence": {"apply"}, "apply-outcome-of-cancellation": {"apply"}, "apply-replay-identical": {"apply"},
	"destroy-request": {"destroy"}, "destroy-outcome-of-runner-error": {"destroy"}, "destroy-evidence-proves-request": {"destroy"},
	"destroy-evidence-proves-absence": {"destroy"}, "destroy-outcome-of-cancellation": {"destroy"}, "destroy-replay-identical": {"destroy"},
	"observe-request": {"observe"}, "observe-evidence-proves-request": {"observe"}, "observe-absence-proves-no-effect": {"observe"},
	"observe-no-effect-proves-no-effect": {"observe"}, "observe-partial-proves-partial": {"observe"}, "observe-unproved": {"observe"},
	"observe-returns-runner-failure": {"observe"}, "observe-cancellation-unproved": {"observe"},
	"diff-observation":        {"observe"},
	"observe-removal-request": {"observe-removal"}, "observe-removal-unproved": {"observe-removal"}, "observe-removal-evidence-proves-request": {"observe-removal"},
	"observe-removal-proves-absence": {"observe-removal"}, "observe-removal-reads-presence": {"observe-removal"}, "observe-removal-reads-partial": {"observe-removal"},
	"observe-removal-ignores-readiness": {"observe-removal"},
	"observation-read-only":             {"observe", "observe-removal"}, "produced-only-on-proved-completion": {"apply", "observe", "destroy", "observe-removal"},
	"produced-declared-with-identity":  {"apply", "observe"},
	"role-admits-request":              {"apply", "observe", "destroy", "observe-removal"},
	"runner-free-accepts-its-evidence": {}, "runner-free-repeats-its-answer": {}, "runner-free-refuses-without-evidence": {}, "runner-free-refuses-unretired": {}, "runner-free-never-reaches-the-runner": {},
}

// contractApplies derives from the row whether a property holds its binding:
// a property that scripts the runner needs an operation that reaches it, and
// the ones tied to a feature of the row need that feature.
func contractApplies(row contractRow, property string) bool {
	if property == "declared-removal-runs-nothing" {
		return row.declared != ""
	}
	if property == "quiescence-unproved" || property == "probe-read-only" {
		return row.probes && !contractPlanningOnly(row)
	}
	operations, scripted := contractPropertyOperations[property]
	if !scripted {
		return true
	}
	if property == "runner-free-refuses-unretired" {
		return row.unretired != ""
	}
	if strings.HasPrefix(property, "runner-free-") {
		return len(row.runnerFree) != 0
	}
	if contractPlanningOnly(row) {
		return false
	}
	reached := false
	for _, operation := range operations {
		reached = reached || contractRuns(row, operation) && (operation != "destroy" || !row.retirementOnly)
	}
	switch {
	case !reached:
		return false
	case property == "observe-no-effect-proves-no-effect":
		return row.noEffect != nil || row.noEffectOf != nil
	case property == "observe-removal-ignores-readiness":
		return row.readiness != ""
	case property == "role-admits-request":
		return row.synthetic == ""
	}
	return true
}

// familied stamps each definition with its binding's family, as the engine
// does before it resolves needs.
func familied(binding lifecycle.CapabilityBinding, definitions []reconciliation.BlockDefinition) []reconciliation.BlockDefinition {
	definitions = slices.Clone(definitions)
	for index := range definitions {
		definitions[index].Family = binding.Family
	}
	return definitions
}
