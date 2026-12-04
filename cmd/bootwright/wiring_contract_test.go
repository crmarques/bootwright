package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

type plantedRootReset struct{ vsphere.MachineCapability }

func (plantedRootReset) RootResetSecrets(reconciliation.Block) ([]string, error) { return nil, nil }
func (plantedRootReset) RootResetRefusal(reconciliation.Block) string            { return "" }
func (plantedRootReset) ResetRootDisk(context.Context, lifecycle.RootReset) (reconciliation.Outcome, reconciliation.EffectState, error) {
	return "", "", nil
}

func (plantedRootReset) ObserveRootDisk(context.Context, lifecycle.RootReset) (reconciliation.EffectState, error) {
	return "", nil
}

type plantedClaimPower struct{ hardware.Capability }

func (plantedClaimPower) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }
func (plantedClaimPower) StartPower(context.Context, lifecycle.Probe) (lifecycle.Quiescence, error) {
	return lifecycle.Quiescence{}, nil
}

func (p plantedClaimPower) Contract() capability.Contract {
	contract := p.Capability.Contract()
	contract.Faces = append(slices.Clone(contract.Faces), capability.StartPower)
	return contract
}

// plantedInto replaces the capability of one binding of the production composition.
func plantedInto(t *testing.T, implementation string, plant func(lifecycle.Capability) lifecycle.Capability) capabilityResolver {
	t.Helper()
	resolver := slices.Clone(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}))
	index := slices.IndexFunc(resolver, func(bound boundCapability) bool { return bound.implementation == implementation })
	if index < 0 {
		t.Fatalf("no binding %s", implementation)
	}
	resolver[index].capability = plant(resolver[index].capability)
	return resolver
}

// TestEveryBindingAgreesWithItsContract holds the production composition to
// the guard, and fails each planted disagreement of role, faces and methods.
func TestEveryBindingAgreesWithItsContract(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	if err := resolver.Agree(); err != nil {
		t.Fatalf("the composition disagrees with its contracts: %v", err)
	}
	for _, bound := range resolver {
		if !capability.KnownRole(bound.capability.Contract().Role) {
			t.Errorf("%s/%s declares no known role", bound.kind, bound.implementation)
		}
	}
	for name, test := range map[string]struct {
		implementation string
		plant          func(lifecycle.Capability) lifecycle.Capability
		want           string
	}{
		"an unnamed root reset": {vsphere.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedRootReset{bound.(vsphere.MachineCapability)}
		}, "has the RootDiskReset methods exactly when its contract names the root-reset face"},
		"a claims-machine binding with a power face": {hardware.Implementation, func(bound lifecycle.Capability) lifecycle.Capability {
			return plantedClaimPower{bound.(hardware.Capability)}
		}, "reads machine power exactly when its role realizes a Machine"},
	} {
		err := plantedInto(t, test.implementation, test.plant).Agree()
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "engine.wiring-missing" || !strings.Contains(reported[0].Message, test.implementation) || !strings.Contains(reported[0].Message, test.want) {
			t.Errorf("%s: the guard reported %v (%v)", name, reported, err)
		}
	}
}
