package ceph

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const PhysicalRetirementImplementation = "storage-ceph-physical-retirement-v1"

type PhysicalEraseTarget struct {
	Serial    string `json:"serial"`
	SizeBytes int64  `json:"sizeBytes"`
	WWN       string `json:"wwn,omitempty"`
}

type PhysicalRetirementHost struct {
	Devices      []Device              `json:"devices"`
	EraseTargets []PhysicalEraseTarget `json:"eraseTargets"`
	Machine      string                `json:"machine"`
	Name         string                `json:"name"`
	RetainRoot   bool                  `json:"retainRoot,omitempty"`
}

type PhysicalRetirementRequest struct {
	Cluster string                   `json:"cluster"`
	Hosts   []PhysicalRetirementHost `json:"hosts"`
	Version string                   `json:"version"`
}

type PhysicalErasure struct {
	MACs    []string
	Targets []Device
}

type PhysicalEraseReader func(reconciliation.Block, lifecycle.BlockEvidence, string) (PhysicalErasure, bool, error)
type PhysicalUninstalledReader func([]lifecycle.BlockEvidence, []lifecycle.RemovalEvidence, string) (bool, error)

type PhysicalRetirementCapability struct {
	erasure     PhysicalEraseReader
	inventories []HostInventory
	proofs      DependencyProofs
	uninstalled PhysicalUninstalledReader
}

func NewPhysicalRetirement() PhysicalRetirementCapability { return PhysicalRetirementCapability{} }

func (c PhysicalRetirementCapability) WithHostInventories(inventories ...HostInventory) PhysicalRetirementCapability {
	c.inventories = slices.Clone(inventories)
	return c
}

func (c PhysicalRetirementCapability) WithProofs(proofs DependencyProofs) PhysicalRetirementCapability {
	c.proofs = proofs
	return c
}

func (c PhysicalRetirementCapability) WithErasureProofs(reader PhysicalEraseReader) PhysicalRetirementCapability {
	c.erasure = reader
	return c
}

func (c PhysicalRetirementCapability) WithUninstalledProofs(reader PhysicalUninstalledReader) PhysicalRetirementCapability {
	c.uninstalled = reader
	return c
}

func PhysicalRetirementBlockID(cluster string) string {
	return reconciliation.BlockIdentity("ceph-erase-", cluster)
}

func PhysicalRetirementContentDigest() string {
	digest := sha256.Sum256([]byte(PhysicalRetirementImplementation + ":original-host-preparation-and-terminal-retirement-receipts"))
	return hex.EncodeToString(digest[:])
}

func (r PhysicalRetirementRequest) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "physical Ceph retirement")
}

func DecodePhysicalRetirementRequest(data []byte) (PhysicalRetirementRequest, error) {
	r, err := reconciliation.ThawVersion[PhysicalRetirementRequest](data, "physical Ceph retirement", PhysicalRetirementImplementation)
	if err != nil {
		return r, err
	}
	previous := ""
	if r.Cluster == "" || len(r.Hosts) == 0 || len(r.Hosts) > maxClusterHosts {
		return r, physicalPolicyFailure()
	}
	for _, host := range r.Hosts {
		if host.Machine <= previous || host.Name == "" || len(host.Devices) > maxPhysicalDevices || len(host.EraseTargets) > maxEraseTargets || !validEraseTargets(host.EraseTargets) {
			return r, physicalPolicyFailure()
		}
		previous = host.Machine
		paths := []string{}
		for _, device := range host.Devices {
			if !retirementDevice(device) {
				return r, physicalPolicyFailure()
			}
			paths = append(paths, device.Path)
		}
		if len(paths) > 0 && !strictlySorted(paths) {
			return r, physicalPolicyFailure()
		}
	}
	return r, nil
}

func retirementDevice(device Device) bool {
	if device.Rotational {
		return false
	}
	if serial, ok := substrate.SerialDevicePath(device.Path); ok {
		return device.Serial == serial && device.WWN == "" && diskselection.ValidSize(device.SizeBytes)
	}
	return physicalWWN.MatchString(device.Path) && device.Path == "/dev/disk/by-id/wwn-"+device.WWN && device.Serial == "" && device.SizeBytes == 0
}

func validEraseTargets(targets []PhysicalEraseTarget) bool {
	for i, target := range targets {
		if !diskselection.ValidSerial(target.Serial) || !diskselection.ValidSize(target.SizeBytes) || len(target.WWN) > 256 || i > 0 && targets[i-1].Serial >= target.Serial {
			return false
		}
	}
	return true
}

const PhysicalRetirementFamily = "storage-physical-retirement"

func (PhysicalRetirementCapability) PhysicalRetirement(catalog api.Catalog, machineName string) ([]reconciliation.ObjectRef, error) {
	references := []reconciliation.ObjectRef{}
	machine, found := catalog.Machine(machineName)
	provider, _ := catalog.Find(api.InfraProvider, machine.ProviderRef)
	if !found || !substrate.RealizesPhysicalNICs(provider) {
		return references, nil
	}
	for _, cluster := range catalog.CephClusters() {
		for _, node := range cluster.Nodes {
			if node.MachineRef == machineName {
				references = append(references, reconciliation.ObjectRef{Kind: string(api.CephCluster), Object: cluster.Object.Name(), Family: PhysicalRetirementFamily})
				break
			}
		}
	}
	return references, nil
}

func physicalRetirementRequest(catalog api.Catalog, cluster Request) PhysicalRetirementRequest {
	r := PhysicalRetirementRequest{Version: PhysicalRetirementImplementation, Cluster: cluster.Cluster, Hosts: []PhysicalRetirementHost{}}
	for _, host := range cluster.Hosts {
		if !host.Physical {
			continue
		}
		machine, _ := catalog.Find(api.Machine, host.Machine)
		entry := PhysicalRetirementHost{RetainRoot: host.RetainRoot, Name: host.Name, Machine: host.Machine, Devices: slices.Clone(host.Devices), EraseTargets: []PhysicalEraseTarget{}}
		for _, target := range substrate.EraseTargets(machine) {
			entry.EraseTargets = append(entry.EraseTargets, PhysicalEraseTarget{Serial: target.SerialNumber, SizeBytes: target.SizeBytes, WWN: target.WWN})
		}
		slices.SortFunc(entry.EraseTargets, func(a, b PhysicalEraseTarget) int { return strings.Compare(a.Serial, b.Serial) })
		r.Hosts = append(r.Hosts, entry)
	}
	slices.SortFunc(r.Hosts, func(a, b PhysicalRetirementHost) int { return strings.Compare(a.Machine, b.Machine) })
	return r
}

func physicalPolicyFailure() error {
	return cephRequestInvalid.Fail("the physical Ceph retirement policy is incomplete or inconsistent", "")
}

func (r PhysicalRetirementRequest) authorized() error {
	return r.authorizedWaiving(nil)
}

func (r PhysicalRetirementRequest) authorizedWaiving(relaxations map[string][]string) error {
	for _, host := range r.Hosts {
		if slices.Contains(relaxations[host.Machine], lifecycle.EraseRetain) {
			continue
		}
		if len(host.EraseTargets) == 0 && (len(host.Devices) != 0 || !host.RetainRoot) {
			return physicalRemovalRefusal()
		}
		for _, device := range host.Devices {
			if !host.covers(device) {
				return cephRetirementRefused.Fail("physical Ceph retirement of Machine/"+host.Machine+" requires explicit erasure of every selected data, DB and WAL disk, and "+device.Path+" has none", retirementRemedy(host.Machine))
			}
		}
	}
	return nil
}

func (c PhysicalRetirementCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, physicalPolicyFailure()
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(api.CephCluster) {
		cluster, err := planDerivation(input).base(catalog, object)
		if err != nil {
			return plan, err
		}
		if !physicalHosts(cluster.Hosts) {
			continue
		}
		request := physicalRetirementRequest(catalog, cluster)
		claims := []reconciliation.ObjectRef{}
		for _, host := range request.Hosts {
			claims = append(claims, reconciliation.ObjectRef{Kind: string(api.Machine), Object: host.Machine, Family: substrate.MachineFamily})
			for _, inventory := range c.inventories {
				claims = append(claims, inventory.HostInventory(catalog, host.Machine)...)
			}
		}
		canonical, err := request.Canonical()
		if err != nil {
			return plan, err
		}
		definition := reconciliation.BlockDefinition{ID: PhysicalRetirementBlockID(cluster.Cluster), Description: "retain the physical Ceph retirement policy of " + cluster.Cluster,
			Stage: reconciliation.StageMachines, Requires: claims, Kind: string(api.CephCluster), Object: cluster.Cluster, Family: PhysicalRetirementFamily, Implementation: PhysicalRetirementImplementation,
			ContentDigest: PhysicalRetirementContentDigest(), Request: canonical}
		if input.Verb == reconciliation.Destroy {
			definition.Description = "verify physical Ceph retirement before releasing " + cluster.Cluster
		}
		plan.Definitions = append(plan.Definitions, definition)
	}
	return plan, nil
}

func (PhysicalRetirementCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	request, err := DecodePhysicalRetirementRequest(block.Request)
	return lifecycle.Removal{Reads: false, Description: "verify physical Ceph retirement before releasing " + request.Cluster}, err
}

func (PhysicalRetirementCapability) Facts(reconciliation.Block) (lifecycle.Facts, error) {
	return lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}, nil
}

func (PhysicalRetirementCapability) Quiescent(ctx context.Context, _ lifecycle.Probe) (lifecycle.Quiescence, error) {
	if err := ctx.Err(); err != nil {
		return lifecycle.Quiescence{State: lifecycle.Unproved}, err
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "physical retirement verification owns only a durable policy"}, nil
}

func (PhysicalRetirementCapability) RetiresHost(block, dependent reconciliation.Block, machine string) bool {
	if !namesMachine(block.Request, machine) {
		return false
	}
	request, err := DecodePhysicalRetirementRequest(block.Request)
	if err != nil || block.ID != PhysicalRetirementBlockID(request.Cluster) || block.Object != request.Cluster {
		return false
	}
	return slices.ContainsFunc(request.Hosts, func(host PhysicalRetirementHost) bool {
		return host.Machine == machine && host.RetainRoot && len(host.EraseTargets) == 0 && (len(host.Devices) == 0 || waivedDisks(block, machine))
	}) && usesPhysicalRetirement(dependent, request.Cluster)
}

func namesMachine(request []byte, machine string) bool {
	return strings.Trim(machine, "abcdefghijklmnopqrstuvwxyz0123456789-.") != "" || bytes.Contains(request, []byte(`"`+machine+`"`))
}

func waivedDisks(block reconciliation.Block, machine string) bool {
	return block.Inverse != nil && slices.Contains(block.Inverse.Relaxed, reconciliation.RelaxedLocus{Machine: machine, Method: lifecycle.EraseRetain})
}

func (h PhysicalRetirementHost) uncovered() bool {
	return slices.ContainsFunc(h.Devices, func(device Device) bool { return !h.covers(device) })
}

func (PhysicalRetirementCapability) Loci(block reconciliation.Block) []lifecycle.Locus {
	request, err := DecodePhysicalRetirementRequest(block.Request)
	if err != nil {
		return nil
	}
	var loci []lifecycle.Locus
	for _, host := range request.Hosts {
		if host.uncovered() {
			loci = append(loci, lifecycle.Locus{Machine: host.Machine, Methods: []string{lifecycle.EraseRetain}})
		}
	}
	return loci
}

func (c PhysicalRetirementCapability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	removal, err := c.Removal(ctx, block)
	if err != nil {
		return lifecycle.Removal{}, err
	}
	request, _ := DecodePhysicalRetirementRequest(block.Request)
	at := slices.IndexFunc(request.Hosts, func(host PhysicalRetirementHost) bool { return host.Machine == machine && host.uncovered() })
	if method != lifecycle.EraseRetain || at < 0 {
		return lifecycle.Removal{}, cephRequestInvalid.Fail("the physical Ceph retirement of "+request.Cluster+" offers no "+method+" relaxation for Machine/"+machine, "")
	}
	for _, device := range request.Hosts[at].Devices {
		removal.Impacts = append(removal.Impacts, lifecycle.KeepsCephDataImpact+" "+machine+" "+device.Path)
		if !request.Hosts[at].covers(device) {
			removal.Effects = append(removal.Effects, reconciliation.RetainedEffect(reconciliation.EffectData, diskLocation(machine, device),
				"the Ceph data on "+device.Path+" of "+machine+", whose erase this destroy waives; the cluster's FSID state is still removed from the host", reconciliation.RetainedOperatorWaiver))
		}
	}
	slices.SortFunc(removal.Effects, reconciliation.CompareEffects)
	return removal, nil
}

func diskLocation(machine string, device Device) string {
	disk := reconciliation.LocationMachine + "/" + machine + "/" + reconciliation.MachineDisk + "/"
	for _, id := range []string{device.Serial, device.WWN} {
		if _, err := reconciliation.ParseLocation(disk + id); id != "" && err == nil {
			return disk + id
		}
	}
	return disk + "hex:" + hex.EncodeToString([]byte(device.Path))
}

func retirementRemedy(machine string) string {
	return "for a Machine/" + machine + " that answers, repeat bootwright destroy --dry-run with --authorize erase=" + machine + ":" + lifecycle.EraseRetain +
		", review the disks that keep their Ceph data, then run bootwright destroy with that token in a terminal and confirm them; for one that cannot answer, only bootwright context delete --name <context> --purge --allow-orphans remains, which abandons what the context owns"
}

func (h PhysicalRetirementHost) covers(device Device) bool {
	return slices.ContainsFunc(h.EraseTargets, func(target PhysicalEraseTarget) bool {
		if device.WWN != "" {
			return target.WWN == device.WWN
		}
		return target.Serial == device.Serial && target.SizeBytes == device.SizeBytes
	})
}

func (PhysicalRetirementCapability) RemovalPrerequisites(block reconciliation.Block) ([]lifecycle.Unremovable, error) {
	request, err := DecodePhysicalRetirementRequest(block.Request)
	if err != nil {
		return nil, err
	}
	var unmet []lifecycle.Unremovable
	for _, host := range request.Hosts {
		if len(host.Devices) == 0 && len(host.EraseTargets) == 0 && !host.RetainRoot {
			unmet = append(unmet, lifecycle.Unremovable{Kind: string(api.Machine), Object: host.Machine, Field: "spec.hardware.rootDisk.onRemoval",
				Reason: "declares no erase target, so a destroy could not retire CephCluster/" + request.Cluster + " from it",
				Remedy: "declare the root disk's removal policy on Machine/" + host.Machine + ", then apply again"})
		}
		for _, device := range host.Devices {
			if !host.covers(device) {
				unmet = append(unmet, lifecycle.Unremovable{Kind: string(api.Machine), Object: host.Machine, Field: "spec.hardware.dataDisks",
					Reason: "selects " + device.Path + " for CephCluster/" + request.Cluster + " with no erase policy, so a destroy could not retire the cluster",
					Remedy: "declare " + device.Path + " by its exact identity with a logicalOverwrite or metadataClear onRemoval in spec.hardware.dataDisks of Machine/" + host.Machine + ", then apply again"})
			}
		}
	}
	return unmet, nil
}

func usesPhysicalRetirement(block reconciliation.Block, cluster string) bool {
	switch block.Implementation {
	case Implementation:
		r, err := DecodeRequest(block.Request)
		return err == nil && r.Cluster == cluster
	case HostImplementation:
		r, err := DecodeHostRequest(block.Request)
		return err == nil && r.Cluster.Cluster == cluster
	case SMBImplementation:
		r, err := DecodeSMBRequest(block.Request)
		return err == nil && r.Cluster == cluster
	case SignOnImplementation:
		r, err := DecodeSignOnRequest(block.Request)
		return err == nil && r.Cluster == cluster
	case ConsumerImplementation:
		r, err := DecodeConsumerRequest(block.Request)
		return err == nil && r.Cluster == cluster
	case ReplicationImplementation:
		r, err := DecodeReplicationRequest(block.Request)
		return err == nil && (r.Primary.Cluster == cluster || r.Secondary.Cluster == cluster)
	}
	return false
}

func (PhysicalRetirementCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodePhysicalRetirementRequest(block.Request)
	if err != nil {
		return nil, err
	}
	machines := make([]string, 0, len(r.Hosts))
	for _, host := range r.Hosts {
		machines = append(machines, host.Machine)
	}
	return hostUses(machines, capability.Boot), nil
}

func (PhysicalRetirementCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
