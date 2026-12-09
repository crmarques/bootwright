package lifecycletest

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type Capability struct {
	mutex       sync.Mutex
	definitions []reconciliation.BlockDefinition
	outcomes    map[string]lifecycle.Result
	failures    map[string]error
	observation []lifecycle.Observation
	quiescence  map[string]lifecycle.Quiescence
	onApply     func(string)
	applies     []string
	destroys    []string
	retains     map[string][]string
	consumes    map[string][]string
	effects     map[string][]reconciliation.LocatedEffect
	impacts     map[string][]string
	links       map[string][]lifecycle.HostLink
	powered     map[string]bool
	rejects     map[string]error
}

func (c *Capability) Plan(context.Context, lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	return lifecycle.CapabilityPlan{Definitions: c.definitions, Secrets: []string{secretName}}, nil
}

func (c *Capability) Claimed(catalog api.Catalog) []string {
	var claimed []string
	for _, object := range catalog.Objects() {
		if slices.ContainsFunc(c.definitions, func(definition reconciliation.BlockDefinition) bool { return definition.Kind == string(object.Kind()) }) {
			claimed = append(claimed, object.Identity())
		}
	}
	return claimed
}

func (c *Capability) SecretReferences(block reconciliation.Block) ([]string, error) {
	if len(c.definitions) == 0 || c.definitions[0].ID != block.ID {
		return nil, nil
	}
	return []string{secretName}, nil
}

func (c *Capability) SecretClasses(block reconciliation.Block) (secrets.Classes, error) {
	classes := secrets.Classes{}
	references, _ := c.SecretReferences(block)
	for _, reference := range references {
		classes.Add(secrets.EffectMaterial, reference)
	}
	return classes, nil
}

func (c *Capability) Removal(_ context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return lifecycle.Removal{
		Description: "remove " + block.Kind + " " + block.Object,
		Impacts:     append([]string{"remove-" + block.Object}, c.impacts[block.ID]...),
		Effects:     slices.Concat(retained(c.retains[block.ID]), c.effects[block.ID], lossOf(block, c.consumes[block.ID])),
		Groups:      []reconciliation.Group{{ID: "remove", Description: "remove it", Machines: []string{block.Object}}},
		Reads:       true,
	}, nil
}

func lossOf(block reconciliation.Block, tokens []string) []reconciliation.LocatedEffect {
	if !slices.Contains(tokens, reconciliation.AuthorizationDataLoss) {
		return nil
	}
	return []reconciliation.LocatedEffect{reconciliation.RemovedEffect(reconciliation.EffectData, reconciliation.ExternalOf(block.ID), "the data of "+block.Object)}
}

func (c *Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts := lifecycle.Facts{OnKept: lifecycle.RefusedWhileKept(lifecycle.NoKeptRemoval)}
	if links, found := c.links[block.ID]; found {
		facts.Hosts = slices.Clone(links)
		return facts, nil
	}
	if block.Kind != string(api.Machine) {
		return facts, nil
	}
	return facts.Of(lifecycle.Prepares, block.Object), nil
}

func (*Capability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (*Capability) Contract() capability.Contract { return capability.Contract{} }

func (*Capability) StartPowerSecrets(reconciliation.Block) ([]string, error) { return nil, nil }

func (c *Capability) StartPower(_ context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	if c.powered[probe.Block.Object] {
		return lifecycle.Quiescence{State: lifecycle.Live, Reason: "the fixture reports running"}, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "the fixture reports native absence"}, nil
}

func (c *Capability) Quiescent(_ context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if state, found := c.quiescence[probe.Block.ID]; found {
		return state, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "nothing it owns is in use"}, nil
}

func (c *Capability) outcome(block string, verb string) (lifecycle.Result, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if verb == "apply" {
		c.applies = append(c.applies, block)
	} else {
		c.destroys = append(c.destroys, block)
	}
	if err := c.failures[block]; err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if scripted, found := c.outcomes[block]; found {
		return scripted, nil
	}
	return lifecycle.Result{Outcome: reconciliation.OutcomeChanged, Evidence: json.RawMessage(`{"ok":true}`)}, nil
}

func (c *Capability) Apply(ctx context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	c.mutex.Lock()
	hook := c.onApply
	c.mutex.Unlock()
	if hook != nil {
		hook(execution.Block.ID)
	}
	result, err := c.outcome(execution.Block.ID, "apply")
	if err == nil && execution.Progress != nil {
		execution.Progress(ctx, "pull-image", "running", lifecycle.ByteProgress{})
		execution.Progress(ctx, "pull-image", "ok", lifecycle.ByteProgress{})
	}
	return result, err
}

func (c *Capability) Destroy(_ context.Context, execution lifecycle.Execution) (lifecycle.Result, error) {
	return c.outcome(execution.Block.ID, "destroy")
}

func (c *Capability) Observe(_ context.Context, _ lifecycle.Execution) (lifecycle.Observation, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if len(c.observation) == 0 {
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, nil
	}
	value := c.observation[0]
	c.observation = c.observation[1:]
	return value, nil
}

func (c *Capability) ObserveRemoval(ctx context.Context, execution lifecycle.Execution) (lifecycle.Observation, error) {
	return c.Observe(ctx, execution)
}

func (c *Capability) ValidateEvidence(block reconciliation.Block, _ reconciliation.Verb, _ json.RawMessage) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.rejects[block.ID]
}

func (c *Capability) RejectEvidence(block string, err error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.rejects == nil {
		c.rejects = map[string]error{}
	}
	c.rejects[block] = err
}

type deleting struct {
	*Capability
	deletes map[string]bool
}

func (c deleting) DeletesMachine(block reconciliation.Block) bool { return c.deletes[block.ID] }

func (c deleting) Coverage(block reconciliation.Block) string {
	if c.deletes[block.ID] {
		return reconciliation.CoverageDeleted
	}
	return ""
}

type online struct {
	*Capability
	blocks  map[string]bool
	machine string
}

func (c online) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts, err := c.Capability.Facts(block)
	facts.OnlineRemoval = c.blocks[block.ID]
	if facts.OnlineRemoval {
		facts.Hosts = append(facts.Hosts, lifecycle.LinkHosts(lifecycle.RunsOn, []string{c.machine})...)
	}
	return facts, err
}

func (online) Contract() capability.Contract { return capability.Contract{ProbesQuiescence: true} }

type abandoning struct {
	*Capability
	blocks map[string]bool
}

func (c abandoning) Loci(block reconciliation.Block) []lifecycle.Locus {
	if !c.blocks[block.ID] {
		return nil
	}
	return []lifecycle.Locus{{Machine: block.Object, Methods: []string{lifecycle.Abandon}}}
}

func (c abandoning) Relax(_ context.Context, block reconciliation.Block, _, _ string) (lifecycle.Removal, error) {
	return lifecycle.Removal{Description: "leave " + block.Object + " in place", Impacts: []string{"abandon-" + block.Object}, Reads: true}, nil
}

type resolver struct{ capability lifecycle.Capability }

func (resolver) Bindings() []lifecycle.CapabilityBinding {
	return []lifecycle.CapabilityBinding{{Kind: "ArtifactServer", Implementation: "fixture-v1"}}
}

func (r resolver) Resolve(string, string) (lifecycle.Capability, bool) { return r.capability, true }

func (resolver) Agree() error { return nil }

func retained(objects []string) []reconciliation.LocatedEffect {
	var effects []reconciliation.LocatedEffect
	for _, object := range objects {
		effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectData, reconciliation.LocationController, object, reconciliation.RetainedOutlivesContext))
	}
	return effects
}

func (*Capability) FieldCoverage() []lifecycle.FieldCoverage { return nil }
