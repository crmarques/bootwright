package lifecycle

import (
	"context"
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/trust"
)

type machineHostPin struct {
	machine string
	ref     string
	address string
	port    int
}

func machineHostPins(catalog api.Catalog) []machineHostPin {
	var pins []machineHostPin
	for _, object := range catalog.OfKind(api.Machine) {
		if ref := object.Spec().Get("os", "install", "hostKeyRef").Text(); ref != "" {
			pins = append(pins, machineHostPin{machine: object.Name(), ref: ref})
		}
		if endpoint, found := machine.SSH(object); found && endpoint.KnownHostsRef != "" {
			pins = append(pins, machineHostPin{machine: object.Name(), ref: endpoint.KnownHostsRef, address: endpoint.Address, port: endpoint.Port})
		}
	}
	return pins
}

func (p machineHostPin) keyPart() secrets.Part {
	if p.address == "" {
		return secrets.PublicKeyPart
	}
	return secrets.ValuePart
}

func (p machineHostPin) fingerprint(data []byte) string {
	var key trust.HostKey
	var err error
	if p.address == "" {
		key, err = trust.ParseAuthorizedKey(string(data))
	} else {
		key, err = trust.ParseKnownHostsLine(string(data), p.address, p.port)
	}
	if err != nil {
		return ""
	}
	return key.Fingerprint()
}

type comparedMachineKeys map[string]string

func (seen comparedMachineKeys) compare(pins []machineHostPin, read func(machineHostPin) ([]byte, bool)) error {
	for _, pin := range pins {
		data, held := read(pin)
		if !held {
			continue
		}
		fingerprint := pin.fingerprint(data)
		clear(data)
		if fingerprint == "" {
			return planHostKeyUnbound.Fail("Machine/"+pin.machine+" binds Secret "+pin.ref+", which holds no SSH host public key for its endpoint",
				"store the host's public key or a known_hosts line for its SSH address and port in that Secret")
		}
		if prior, found := seen[fingerprint]; found && prior != pin.machine {
			return apiHostKeyShared.Fail("Machine/"+prior+" and Machine/"+pin.machine+" bind the same SSH host key", "")
		}
		seen[fingerprint] = pin.machine
	}
	return nil
}

func (s Service) retainedMachinePinBindings(decided operationPlan) (map[string][]machineHostPin, error) {
	byRef := map[string][]machineHostPin{}
	for _, pin := range decided.binding.machineKeys {
		byRef[pin.ref] = append(byRef[pin.ref], pin)
	}
	byBinding := map[string][]machineHostPin{}
	for _, block := range decided.removed().Blocks {
		if _, adding := decided.plan.Block(block.ID); adding {
			continue
		}
		binding := decided.presents.of(block.ID)
		if binding == "" {
			continue
		}
		capability, _ := s.capabilities.Resolve(block.Kind, block.Implementation)
		referencer, ok := capability.(SecretReferencer)
		if !ok {
			continue
		}
		refs, err := referencer.SecretReferences(block)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			for _, pin := range byRef[ref] {
				if !slices.Contains(byBinding[binding], pin) {
					byBinding[binding] = append(byBinding[binding], pin)
				}
			}
		}
	}
	return byBinding, nil
}

func (s engine) proveDistinctMachineKeys(ctx context.Context, name string, decided operationPlan, material stepMaterial) error {
	pins := decided.binding.machineKeys
	if len(pins) < 2 {
		return nil
	}
	seen := make(comparedMachineKeys, len(pins))
	if _, err := material.lendMachinePins(material.base, pins, seen); err != nil {
		return err
	}
	if len(seen) == 0 || decided.predecessor == "" {
		return nil
	}
	retained, err := s.retainedMachinePinBindings(decided)
	if err != nil {
		return err
	}
	for _, binding := range slices.Sorted(maps.Keys(retained)) {
		if err := s.compareRetainedMachineKeys(ctx, name, decided, binding, retained[binding], seen, material); err != nil {
			return err
		}
	}
	return nil
}

func (s engine) compareRetainedMachineKeys(ctx context.Context, name string, decided operationPlan, binding string, pins []machineHostPin, seen comparedMachineKeys, material stepMaterial) error {
	if opened, err := material.lendMachinePins(binding, pins, seen); opened || err != nil {
		return err
	}
	retained := singleMaterial(nil, s.capabilities)
	defer retained.clear()
	if _, err := s.reopenEach(ctx, name, []string{binding}, retained); err != nil {
		return s.unreopenable(ctx, name, decided, binding, err)
	}
	_, err := retained.lendMachinePins(binding, pins, seen)
	return err
}
