package lifecycle

import (
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// MaterialConsumer is one closed kind of read of a block's bound material (specs/security.md, Lent material).
type MaterialConsumer string

const (
	ConsumeAttempt         MaterialConsumer = "attempt"
	ConsumeStartCheck      MaterialConsumer = "start check"
	ConsumeBindingProof    MaterialConsumer = "binding proof"
	ConsumeQuiescence      MaterialConsumer = "quiescence probe"
	ConsumeStartPower      MaterialConsumer = "start power proof"
	ConsumeKeptPower       MaterialConsumer = "kept power read"
	ConsumeRegisteredPower MaterialConsumer = "registered power"
	ConsumeDiffObservation MaterialConsumer = "diff observation"
	ConsumeRootReset       MaterialConsumer = "root reset"
	ConsumeSignOn          MaterialConsumer = "sign-on"
	ConsumeAdminCredential MaterialConsumer = "admin credential"
	ConsumeReadiness       MaterialConsumer = "readiness re-proof"
	ConsumeUpdate          MaterialConsumer = "update"
	ConsumeUpdateObserve   MaterialConsumer = "update observation"
)

var MaterialConsumers = []MaterialConsumer{
	ConsumeAttempt, ConsumeStartCheck, ConsumeBindingProof, ConsumeQuiescence, ConsumeStartPower,
	ConsumeKeptPower, ConsumeRegisteredPower, ConsumeDiffObservation, ConsumeRootReset, ConsumeSignOn, ConsumeAdminCredential, ConsumeReadiness, ConsumeUpdate, ConsumeUpdateObserve,
}

// lendDeclaration is each Secret a consumer reads with its parts; nil lends every part.
type lendDeclaration map[string][]secrets.Part

var anchorParts = []secrets.Part{secrets.ValuePart, secrets.UsernamePart, secrets.CertificatePart, secrets.PublicKeyPart}

func declaredLends(capability Capability, block reconciliation.Block, consumer MaterialConsumer) (lendDeclaration, error) {
	if !slices.Contains(MaterialConsumers, consumer) {
		return nil, lendUndeclared.Fail("the engine lends material to an unknown consumer "+string(consumer)+" of block "+block.ID, "")
	}
	declared := lendDeclaration{}
	if capability == nil {
		return nil, lendUndeclared.Fail("no capability of this build realizes block "+block.ID+", so nothing declares what it reads", "")
	}
	if consumer == ConsumeRootReset {
		resetter, resets := capability.(RootDiskReset)
		if !resets {
			return nil, lendUndeclared.Fail("the capability of block "+block.ID+" resets no root disk, so it declares nothing a root reset reads", "")
		}
		references, err := resetter.RootResetSecrets(block)
		if err != nil {
			return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets its root reset reads", "")
		}
		for _, reference := range references {
			declared[reference] = nil
		}
		return declared, nil
	}
	if consumer == ConsumeUpdate || consumer == ConsumeUpdateObserve {
		updater, updates := capability.(SecretLeafUpdater)
		if !updates {
			return nil, lendUndeclared.Fail("the capability of block "+block.ID+" updates no Secret in place, so it declares nothing an update reads", "")
		}
		leaves, err := updater.SecretLeaves(block)
		if err != nil {
			return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets its update reads", "")
		}
		reader, reads := capability.(SecretUpdateReader)
		if reads {
			parts, err := reader.UpdateReads(block, consumer == ConsumeUpdate)
			if err != nil {
				return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets its update re-proof reads", "")
			}
			for name, named := range parts {
				if name != "" && len(named) != 0 {
					declared[name] = slices.Clone(named)
				}
			}
		}
		for _, leaf := range leaves {
			declared[leaf] = nil
		}
		return declared, nil
	}
	referencer, names := capability.(SecretReferencer)
	if !names {
		return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets it reads", "")
	}
	references, err := referencer.SecretReferences(block)
	if err != nil {
		return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets it reads", "")
	}
	classes := secrets.Classes{}
	if classifier, classifies := capability.(SecretClassifier); classifies {
		if classes, err = classifier.SecretClasses(block); err != nil {
			return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot class the Secrets it reads", "")
		}
	}
	for _, reference := range references {
		anchor := classes.Of(reference) == secrets.TrustAnchor
		switch {
		case reference == "":
		case anchor:
			declared[reference] = anchorParts
		default:
			declared[reference] = nil
		}
	}
	return declared, nil
}

// LentMaterial is exactly the declared parts of bound; its holder clears the map, never the bytes.
func LentMaterial(capability Capability, block reconciliation.Block, consumer MaterialConsumer, bound map[string]secrets.Material) (map[string]secrets.Material, error) {
	declared, err := declaredLends(capability, block, consumer)
	if err != nil {
		return nil, err
	}
	lent := make(map[string]secrets.Material, len(declared))
	for name, parts := range declared {
		material, held := bound[name]
		if !held {
			continue
		}
		if parts == nil {
			parts = material.Parts()
		}
		lent[name] = material.Lend(parts...)
	}
	return lent, nil
}

// lendBound lends just the block's declared material; the caller clears its map on return.
func (m stepMaterial) lendBound(block reconciliation.Block, consumer MaterialConsumer) (map[string]secrets.Material, error) {
	return m.lendFrom(m.presents(block.ID), block, consumer)
}

func (m stepMaterial) lendFrom(binding string, block reconciliation.Block, consumer MaterialConsumer) (map[string]secrets.Material, error) {
	return LentMaterial(m.resolve(block), block, consumer, m.opened[binding])
}

func (m stepMaterial) resolve(block reconciliation.Block) Capability {
	var capability Capability
	if m.capabilities != nil {
		capability, _ = m.capabilities.Resolve(block.Kind, block.Implementation)
	}
	return capability
}

// lendHostKey lends the host-key qualifier only the value of the known_hosts Secret its claim names.
func (m stepMaterial) lendHostKey(binding, knownHostsRef string) map[string]secrets.Material {
	lent := map[string]secrets.Material{}
	if material, held := m.opened[binding][knownHostsRef]; held {
		lent[knownHostsRef] = material.Lend(secrets.ValuePart)
	}
	return lent
}

func (m stepMaterial) lendMachinePins(binding string, pins []machineHostPin, seen comparedMachineKeys) (bool, error) {
	bound, opened := m.opened[binding]
	if !opened {
		return false, nil
	}
	return true, seen.compare(pins, func(pin machineHostPin) ([]byte, bool) { return bound[pin.ref].Part(pin.keyPart()) })
}

func (m stepMaterial) lendPinned(block reconciliation.Block, verb reconciliation.Verb) (map[string]secrets.Material, error) {
	binding, routed := m.pinned[block.ID]
	if verb != reconciliation.Update || !routed {
		return nil, nil
	}
	lent, err := m.lendFrom(binding, block, ConsumeUpdateObserve)
	if err != nil {
		return nil, err
	}
	updater, updates := m.resolve(block).(SecretLeafUpdater)
	var leaves []string
	if updates {
		leaves, err = updater.SecretLeaves(block)
	}
	if !updates || err != nil {
		clear(lent)
		return nil, lendUndeclared.Fail("the capability of block "+block.ID+" cannot name the Secrets its update reads", "")
	}
	for name := range lent {
		if !slices.Contains(leaves, name) {
			delete(lent, name)
		}
	}
	return lent, nil
}

func (m stepMaterial) presents(block string) string {
	if binding, routed := m.steps[block]; routed {
		return binding
	}
	return m.base
}
