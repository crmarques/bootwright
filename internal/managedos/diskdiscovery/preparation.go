package diskdiscovery

import (
	"context"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

type DiscoveryRefinement func(api.Object, api.Object, reconciliation.Plan) bool

type DiscoverRequest struct {
	ContextName          string
	Names                []string
	PreparePrerequisites bool
	SkipConfirmation     bool
}

func (c Capability) AutomaticPreparation(ctx context.Context, input lifecycle.PlanInput, selection reconciliation.Selection) ([]string, error) {
	requests, _, err := c.requests(ctx, input, false)
	if err != nil {
		return nil, err
	}
	var pending, targets []string
	for _, r := range requests {
		if input.AppliedEvidence == nil {
			return nil, discoveryUnconfigured.Fail("automatic preparation has no ownership reader", "")
		}
		owned, err := input.AppliedEvidence(ctx, installation.Kind, r.Identity.Object)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(owned, func(record lifecycle.BlockEvidence) bool {
			return installation.IsInstallation(record.Implementation) || physicalerase.IsErase(record.Implementation)
		}) {
			continue
		}
		targets = append(targets, r.Identity.Object)
		_, found, err := c.completedInventory(ctx, input, r)
		if err != nil {
			return nil, err
		}
		if !found {
			pending = append(pending, r.Identity.Object)
		}
	}
	if len(pending) == 0 && !selection.Targeted() && !selection.Stages.Selects(reconciliation.StageMachines) {
		return targets, nil
	}
	return pending, nil
}

func (c Capability) ValidatePreparation(ctx context.Context, input lifecycle.PlanInput, scope reconciliation.PreparationScope) error {
	if input.State == nil || input.AppliedEvidence == nil {
		return discoveryUnconfigured.Fail("disk discovery needs compiled state and durable ownership", "")
	}
	for _, name := range scope.Targets {
		m, found := input.State.Effective().Find(api.Machine, name)
		if !found || !(discoveryMachine(m) || agentInventoryMachine(m)) || name == input.Controller {
			return refusal("api.invariant", "discovery selects only non-controller physical Machines declaring spec.hardware.rootDisk.discover or, on an Agent node, spec.hardware.rootDisk.linuxPreflight",
				"select a powered-off physical RHEL installation target or Agent node")
		}
		if agentInventoryMachine(m) {
			if err := ownedClusterRefusal(ctx, input, m); err != nil {
				return err
			}
		}
		owned, err := input.AppliedEvidence(ctx, installation.Kind, name)
		if err != nil {
			return err
		}
		for _, record := range owned {
			if installation.IsInstallation(record.Implementation) || physicalerase.IsErase(record.Implementation) {
				return discoveryMachineInstalled.Fail("Machine/"+name+" already has installation ownership and cannot be booted for discovery", "retain the existing installation or remove it through its recorded lifecycle first")
			}
		}
	}
	if scope.PreparePrerequisites {
		return nil
	}
	requests, requirements, err := c.requests(ctx, input, false)
	if err != nil {
		return err
	}
	for index, r := range requests {
		for _, ref := range installation.RequiredObjects(requirements[index]) {
			if ref.Kind == installation.Kind {
				continue
			}
			owned, err := input.AppliedEvidence(ctx, ref.Kind, ref.Object)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(owned, func(record lifecycle.BlockEvidence) bool {
				return record.Verb == reconciliation.Apply && record.State == reconciliation.BlockDone
			}) {
				return discoveryPrerequisitesMissing.Fail("discovery prerequisites are not applied for Machine/"+r.Identity.Object,
					"bootwright machine discover --context "+input.Context.Name+" --name "+strings.Join(scope.Targets, ",")+" --stage controller --dry-run")
			}
		}
	}
	return nil
}

func ownedClusterRefusal(ctx context.Context, input lifecycle.PlanInput, m api.Object) error {
	cluster, err := agentCluster(input.State.Effective(), m)
	if err != nil {
		return err
	}
	owned, err := input.AppliedEvidence(ctx, string(api.OpenShiftCluster), cluster.Name())
	if err != nil {
		return err
	}
	if len(owned) != 0 {
		return discoveryMachineInstalled.Fail("Machine/"+m.Name()+" is a node of "+cluster.Identity()+", which this context already owns, and discovery never boots a node of an owned cluster",
			"inventory the node before its cluster's first apply, or remove the cluster through its recorded lifecycle first")
	}
	return nil
}

func (c Capability) AdvancePreparation(ctx context.Context, input lifecycle.PreparationAdvance) error {
	if input.Before != nil {
		if err := c.refinement(input.Before.Effective(), input.State.Effective(), input.Owned, c.refinementInventory(ctx, input), recordedInventory(ctx, input)); err != nil {
			return err
		}
	}
	for _, block := range input.Fresh.Blocks {
		if !installation.IsInstallation(block.Implementation) {
			continue
		}
		r, err := installation.DecodeRequest(block.Request)
		if err != nil {
			return err
		}
		m, found := input.State.Effective().Find(api.Machine, r.Identity.Object)
		if found && discoveryMachine(m) && r.DiscoveryProof == nil {
			return discoveryRecordsMissing.Fail("installation addition has no frozen discovery proof", "")
		}
	}
	return ctx.Err()
}

func (c Capability) refinement(before, after api.Catalog, owned reconciliation.Plan, inventory func(string) ([]diskselection.Disk, error), recorded func(string) (DiscoveryInventory, bool, error)) error {
	refused := func() error {
		return discoveryRefinementRefused.Fail("only root-discovery policy and unowned storage-device refinements may follow preparation", "keep prepared ownership unchanged and update only the disk-selection fields")
	}
	if len(before.Objects()) != len(after.Objects()) {
		return refused()
	}
	installationOwned := slices.ContainsFunc(owned.Blocks, func(block reconciliation.Block) bool {
		m, found := before.Find(api.Machine, block.Object)
		return found && discoveryMachine(m) && (installation.IsInstallation(block.Implementation) || physicalerase.IsErase(block.Implementation))
	})
	for _, current := range after.Objects() {
		old, found := before.Find(current.Kind(), current.Name())
		if !found {
			return refused()
		}
		if current.Value().Equal(old.Value()) {
			continue
		}
		if installationOwned {
			return refused()
		}
		allowed := false
		if current.Kind() == api.Machine && agentInventoryMachine(current) && agentInventoryMachine(old) &&
			withoutRootIdentity(old).Value().Equal(withoutRootIdentity(current).Value()) {
			if err := declaresRecordedRoot(current, recorded); err != nil {
				return err
			}
			continue
		}
		if current.Kind() == api.Machine && discoveryMachine(current) && discoveryMachine(old) {
			left := substrate.WithMachineDiscoveryPolicy(old, api.MapValue())
			right := substrate.WithMachineDiscoveryPolicy(current, api.MapValue())
			allowed = left.Value().Equal(right.Value())
			if !allowed && inventory != nil {
				oldClaims, oldErr := c.protectedClaims(before, old)
				newClaims, newErr := c.protectedClaims(after, current)
				facts, err := inventory(current.Name())
				if oldErr != nil || newErr != nil || err != nil || len(facts) == 0 {
					return refused()
				}
				allowed = machine.RefinesUnownedDataTargets(left, right, oldClaims, newClaims, facts)
			}
		}
		for _, owner := range c.refinements {
			allowed = allowed || owner(old, current, owned)
		}
		if !allowed {
			return refused()
		}
	}
	return nil
}

func withoutRootIdentity(m api.Object) api.Object {
	root := substrate.MachineRootDisk(m).Without("wwn").Without("serialNumber").Without("sizeBytes")
	return m.WithSpec(m.Spec().WithPath(root, "hardware", "rootDisk"))
}

func declaresRecordedRoot(m api.Object, recorded func(string) (DiscoveryInventory, bool, error)) error {
	if machine.LinuxPreflightPending(m) {
		return nil
	}
	inspect := "bootwright machine inventory --name " + m.Name()
	hints := substrate.MachineRootDeviceHints(m)
	size, err := strconv.ParseInt(hints.SizeBytes, 10, 64)
	if err != nil {
		return discoveryRefinementRefused.Fail("Machine/"+m.Name()+" declares a partial Linux root identity", "copy rootDisk.wwn, serialNumber and sizeBytes from "+inspect)
	}
	if recorded == nil {
		return discoveryUnconfigured.Fail("disk refinement has no original inventory reader", "")
	}
	inventory, found, err := recorded(m.Name())
	if err != nil {
		return err
	}
	root := diskselection.DiskIdentity{WWN: hints.WWN, SerialNumber: hints.SerialNumber, SizeBytes: size}
	if !found || !soleAgentRoot(diskselection.Report{Source: inventory.Source, Disks: inventory.Disks}, root) {
		return discoveryRefinementRefused.Fail("Machine/"+m.Name()+" declares a root identity that its recorded inventory does not show as its only supported whole disk",
			"copy rootDisk.wwn, serialNumber and sizeBytes from "+inspect+"; the Linux preflight also refuses any additional disk")
	}
	return nil
}

func recordedInventory(ctx context.Context, input lifecycle.PreparationAdvance) func(string) (DiscoveryInventory, bool, error) {
	return func(name string) (DiscoveryInventory, bool, error) {
		if input.AppliedEvidence == nil {
			return DiscoveryInventory{}, false, discoveryUnconfigured.Fail("disk refinement has no original inventory reader", "")
		}
		records, err := input.AppliedEvidence(ctx, installation.Kind, name)
		if err != nil {
			return DiscoveryInventory{}, false, err
		}
		return RecordedInventory(name, records)
	}
}

func (c Capability) protectedClaims(catalog api.Catalog, target api.Object) ([]diskselection.DiskIdentity, error) {
	var claims []diskselection.DiskIdentity
	for _, owner := range c.protections {
		found, err := owner(catalog, target)
		if err != nil {
			return nil, err
		}
		claims = append(claims, found...)
	}
	return claims, nil
}

func (c Capability) refinementInventory(ctx context.Context, input lifecycle.PreparationAdvance) func(string) ([]diskselection.Disk, error) {
	return func(name string) ([]diskselection.Disk, error) {
		controller, err := lifecycle.ControllerMachine(input.State.Effective())
		if err != nil || input.AppliedEvidence == nil {
			return nil, discoveryUnconfigured.Fail("disk refinement has no original inventory reader", "")
		}
		if _, _, err := c.Roots(ctx, lifecycle.PlanInput{Context: input.Context, State: input.State, Controller: controller, AppliedEvidence: input.AppliedEvidence}); err != nil {
			return nil, err
		}
		records, err := input.AppliedEvidence(ctx, installation.Kind, name)
		if err != nil {
			return nil, err
		}
		inventory, found, err := RecordedInventory(name, records)
		if err != nil || !found {
			return nil, discoveryRecordsMissing.Fail("disk refinement has no matching original inventory", "")
		}
		return inventory.Disks, nil
	}
}
