package libvirt

import (
	"context"
	"errors"
	"math"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/capacity"
)

func CapacityAllocations(catalog api.Catalog, contextName string) ([]capacity.Allocation, error) {
	controller, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return nil, err
	}
	requests, err := MachineRequests(catalog, controller, contextName)
	if err != nil {
		return nil, err
	}
	result := make([]capacity.Allocation, 0, len(requests))
	for _, request := range requests {
		object, _ := catalog.Find(api.Machine, request.Identity.Object)
		provider := api.MachineProviderRef(object)
		allocation := capacity.Allocation{Machine: request.Identity.Object, Provider: provider, Host: request.Placement.Machine, Pool: request.Directory, Staging: substrate.PoolPath(contextName, provider), Context: contextName, Domain: request.Domain, UUID: request.UUID, Local: request.Placement.Local(), Quantities: capacity.Quantities{CPU: int64(request.VCPU)}}
		if int64(request.MemoryMiB) > math.MaxInt64/(1<<20) {
			return nil, capacityProjectionFailure()
		}
		allocation.Quantities.Memory = int64(request.MemoryMiB) * (1 << 20)
		for _, disk := range request.Disks {
			allocation.Disks = append(allocation.Disks, disk.Path)
			if int64(disk.SizeGiB) > math.MaxInt64/(1<<30) {
				return nil, capacityProjectionFailure()
			}
			size := int64(disk.SizeGiB) * (1 << 30)
			if allocation.Quantities.Disk > math.MaxInt64-size {
				return nil, capacityProjectionFailure()
			}
			allocation.Quantities.Disk += size
		}
		result = append(result, allocation)
	}
	return result, nil
}

func capacityProjectionFailure() error {
	return errors.New("the aggregate declared resource budget overflows its supported quantity")
}

func AdmitCapacity(ctx context.Context, contextName string, catalog api.Catalog, owned map[string]lifecycle.ObjectOwnership, starting []reconciliation.Block, checker capacity.CapacityChecker, writes capacity.WriteProjector) error {
	allocations, err := CapacityAllocations(catalog, contextName)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(starting, func(block reconciliation.Block) bool {
		return block.Kind == MachineKind && slices.ContainsFunc(allocations, func(a capacity.Allocation) bool { return a.Machine == block.Object })
	}) {
		return nil
	}
	reserves := capacity.ReservesFromCatalog(catalog, allocations)
	for i := range allocations {
		a := &allocations[i]
		evidence, found := owned["Machine/"+a.Machine]
		state := machineref.OwnershipState{
			Verb: evidence.Verb, State: evidence.State, Life: evidence.Life, MixedOwnership: evidence.MixedOwnership,
		}
		a.Allocated = found && state.Credited()
		a.Reserve = reserves(capacity.Target{Host: a.Host, Pool: a.Pool, Context: a.Context, Local: a.Local})
	}
	var projected []capacity.Write
	if writes != nil {
		projected, err = writes(ctx, catalog, contextName, allocations, func(kind, implementation, object string) (bool, error) {
			return slices.ContainsFunc(starting, func(block reconciliation.Block) bool {
				return block.Kind == kind && block.Implementation == implementation && block.Object == object
			}), nil
		})
		if err != nil {
			return err
		}
	}
	return capacity.Admit(ctx, checker, allocations, projected)
}
