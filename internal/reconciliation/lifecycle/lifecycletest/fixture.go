// Package lifecycletest builds a lifecycle Service over in-memory ports and a
// scripted capability, so a test outside the engine renders the results the
// engine itself returns. Only tests import it.
package lifecycletest

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const automation = "aaaa0123456789abcdef0123456789abcdef0123456789abcdef0123456789ab"

var lock = lifecycle.RuntimeLock{Digest: strings.Repeat("4", 64), AnsibleCore: "2.21.5"}

type Fixture struct {
	Service    lifecycle.Service
	Confirmer  *Confirmer
	Presenter  *Presenter
	capability *Capability
	workspace  *workspace
	compiler   *compiler
}

type config struct {
	deletes  map[string]bool
	online   map[string]bool
	onlineOn string
	leaves   map[string]bool
	retains  map[string][]string
	consumes map[string][]string
	effects  map[string][]reconciliation.LocatedEffect
	impacts  map[string][]string
	links    map[string][]lifecycle.HostLink
	powered  map[string]bool
}

type Option func(*config)

func Deleting(blocks ...string) Option {
	return func(c *config) {
		c.deletes = map[string]bool{}
		for _, block := range blocks {
			c.deletes[block] = true
		}
	}
}

func Online(machine string, blocks ...string) Option {
	return func(c *config) {
		c.online, c.onlineOn = map[string]bool{}, machine
		for _, block := range blocks {
			c.online[block] = true
		}
	}
}

func Abandoning(blocks ...string) Option {
	return func(c *config) {
		c.leaves = map[string]bool{}
		for _, block := range blocks {
			c.leaves[block] = true
		}
	}
}

func Retaining(block string, what ...string) Option {
	return func(c *config) {
		if c.retains == nil {
			c.retains = map[string][]string{}
		}
		c.retains[block] = what
	}
}

func Declaring(block string, effects ...reconciliation.LocatedEffect) Option {
	return func(c *config) {
		if c.effects == nil {
			c.effects = map[string][]reconciliation.LocatedEffect{}
		}
		c.effects[block] = append(c.effects[block], effects...)
	}
}

func Impacting(block string, impacts ...string) Option {
	return func(c *config) {
		if c.impacts == nil {
			c.impacts = map[string][]string{}
		}
		c.impacts[block] = append(c.impacts[block], impacts...)
	}
}

func Linking(block string, links ...lifecycle.HostLink) Option {
	return func(c *config) {
		if c.links == nil {
			c.links = map[string][]lifecycle.HostLink{}
		}
		c.links[block] = slices.Clone(links)
	}
}

func PoweredOnAtEntry(machines ...string) Option {
	return func(c *config) {
		c.powered = map[string]bool{}
		for _, name := range machines {
			c.powered[name] = true
		}
	}
}

func Consuming(token string, blocks ...string) Option {
	return func(c *config) {
		if c.consumes == nil {
			c.consumes = map[string][]string{}
		}
		for _, block := range blocks {
			c.consumes[block] = append(c.consumes[block], token)
		}
	}
}

func Block(id, description, kind string, stage reconciliation.Stage, dependencies ...string) reconciliation.BlockDefinition {
	return reconciliation.BlockDefinition{
		ID: id, Description: description, Stage: stage, Kind: kind, Object: id,
		Implementation: "fixture-v1", ContentDigest: strings.Repeat("c", 64),
		Request:      json.RawMessage(`{"name":"` + id + `"}`),
		Dependencies: dependencies,
		Groups:       []reconciliation.Group{{ID: "pull-image", Description: "acquire the pinned image", Machines: []string{"controller"}}},
	}
}

func New(definitions []reconciliation.BlockDefinition, options ...Option) *Fixture {
	var chosen config
	for _, option := range options {
		option(&chosen)
	}
	host, err := evidence.NewInstalledHostIdentity(evidence.LinuxInstalledIdentityV1,
		"0123456789abcdef0123456789abcdef", "12345678-1234-5678-9abc-def012345678", "fedcba98-7654-3210-fedc-ba9876543210")
	if err != nil {
		panic(err)
	}
	digest, err := host.PrivateDigest()
	if err != nil {
		panic(err)
	}
	pristine, err := reconciliation.PristineEvidence().Bytes()
	if err != nil {
		panic(err)
	}
	catalog := api.NewCatalog([]api.Object{api.NewObject(api.Environment, "lab", api.Value{}, api.MapValue(
		api.FieldValue{Name: "controller", Value: api.MapValue(api.FieldValue{Name: "machineRef", Value: api.StringValue("controller")})},
	))})
	workspace := &workspace{
		records:  newArea("contexts/lab/state/operations", "/var/lib/bootwright/contexts/lab/state/operations"),
		logs:     newArea("contexts/lab/operations", "/var/log/bootwright/contexts/lab/operations"),
		runs:     newArea("contexts/lab/runs", "/var/log/bootwright/contexts/lab/runs"),
		evidence: pristine,
		inputs: desiredstate.Sources{Roots: []string{"/synthetic"}, Files: []desiredstate.SourceFile{
			desiredstate.NewSourceFile("/synthetic/environment.yaml", []byte("kind: Environment\n")),
		}},
		controller: prerequisites.StorageView{
			Exists: true, Initialized: true, Prepared: true,
			State: prerequisites.HostState{
				Host:     host,
				Bindings: []prerequisites.ControllerBinding{{Context: ContextName, Machine: "controller", HostDigest: digest}},
			},
		},
	}
	capability := &Capability{definitions: definitions, retains: chosen.retains, consumes: chosen.consumes, effects: chosen.effects, impacts: chosen.impacts, links: chosen.links, powered: chosen.powered}
	var served lifecycle.Capability = capability
	switch {
	case chosen.deletes != nil:
		served = deleting{Capability: capability, deletes: chosen.deletes}
	case chosen.online != nil:
		served = online{Capability: capability, blocks: chosen.online, machine: chosen.onlineOn}
	case chosen.leaves != nil:
		served = abandoning{Capability: capability, blocks: chosen.leaves}
	}
	clock := &clock{moment: time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)}
	entropy := byte(1)
	compiled := &compiler{}
	compiled.state.Store(compilation.NewState(catalog, catalog, nil))
	fixture := &Fixture{Confirmer: &Confirmer{}, Presenter: &Presenter{}, capability: capability, workspace: workspace, compiler: compiled}
	fixture.Service = lifecycle.New(workspace, compiled, &binder{}, hostIdentity{host},
		automationDigest(automation), &guard{}, resolver{capability: served}, lifecycle.Options{
			Contracts: func(block reconciliation.Block) (lifecycle.ExecutionContract, bool) {
				return lifecycle.ExecutionContract{ContentDigest: block.ContentDigest, Fingerprint: strings.Repeat("4", 64)}, true
			},
			Confirmer: fixture.Confirmer, Presenter: fixture.Presenter, Clock: clock,
			EffectBearing: func(api.Object) (lifecycle.Bearing, bool) { return lifecycle.Bearing{}, false },
			Entropy: func(buffer []byte) (int, error) {
				for index := range buffer {
					buffer[index] = entropy
				}
				entropy++
				return len(buffer), nil
			},
			Concurrency: 1,
			Selection:   func(context.Context) (string, error) { return ContextName, nil },
			Executable:  lifecycle.Executable{Version: "devel", Commit: "abcdef1"},
			Operations: func(records, logs operationstore.Area) lifecycle.OperationStore {
				return operationstore.New(records, logs, clock.Now)
			},
			Setup: setup{}, Lock: lock,
		})
	return fixture
}

func (f *Fixture) Fail(block string, err error) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	if f.capability.failures == nil {
		f.capability.failures = map[string]error{}
	}
	f.capability.failures[block] = err
}

func (f *Fixture) Script(block string, result lifecycle.Result) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	if f.capability.outcomes == nil {
		f.capability.outcomes = map[string]lifecycle.Result{}
	}
	f.capability.outcomes[block] = result
}

func (f *Fixture) Observe(observations ...lifecycle.Observation) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	f.capability.observation = observations
}

func (f *Fixture) Quiesce(block string, state lifecycle.Quiescence) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	if f.capability.quiescence == nil {
		f.capability.quiescence = map[string]lifecycle.Quiescence{}
	}
	f.capability.quiescence[block] = state
}

func (f *Fixture) OnApply(hook func(string)) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	f.capability.onApply = hook
}

func (f *Fixture) Drop(blocks ...string) {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	f.capability.definitions = slices.DeleteFunc(slices.Clone(f.capability.definitions), func(definition reconciliation.BlockDefinition) bool {
		return slices.Contains(blocks, definition.ID)
	})
}

func (f *Fixture) Reset() {
	f.capability.mutex.Lock()
	defer f.capability.mutex.Unlock()
	f.capability.outcomes, f.capability.failures, f.capability.observation, f.capability.onApply = nil, nil, nil, nil
}

type Confirmer struct {
	mutex     sync.Mutex
	questions []confirm.Question
}

func (*Confirmer) Interactive() bool { return true }

func (c *Confirmer) Confirm(_ context.Context, asked confirm.Question) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.questions = append(c.questions, asked)
	return nil
}

func (c *Confirmer) Questions() []confirm.Question {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return append([]confirm.Question(nil), c.questions...)
}

type Presenter struct {
	mutex     sync.Mutex
	presented []lifecycle.PlanResult
}

func (p *Presenter) PresentLifecyclePlan(_ context.Context, result lifecycle.PlanResult) error {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	p.presented = append(p.presented, result)
	return nil
}

func (p *Presenter) Presented() []lifecycle.PlanResult {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return append([]lifecycle.PlanResult(nil), p.presented...)
}

// Declare supplies the selected API objects for a subsequent fixture read.
// The fixture's Environment continues to name the same controller.
func (f *Fixture) Declare(objects ...api.Object) {
	environment := f.compiler.state.Load().Authored().OfKind(api.Environment)
	catalog := api.NewCatalog(append(environment, objects...))
	f.compiler.state.Store(compilation.NewState(catalog, catalog, nil))
}

func (f *Fixture) RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error) {
	return &compilation.EffectiveResult{Effective: f.compiler.state.Load().Effective()}, nil
}

type compiler struct {
	state atomic.Pointer[compilation.State]
}

func (c *compiler) Compile(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error) {
	return c.state.Load(), &compilation.Report{}, nil
}

type hostIdentity struct {
	identity evidence.InstalledHostIdentity
}

func (h hostIdentity) Identity(context.Context) (evidence.InstalledHostIdentity, error) {
	return h.identity, nil
}

type automationDigest string

func (a automationDigest) CatalogDigest() string { return string(a) }

type guard struct{}

func (guard) WithPython(_ context.Context, _ prerequisites.Runtime, use func(prerequisites.PythonLaunch) error) error {
	return use(prerequisites.PythonLaunch{Program: "/runtime/bin/python", Shim: "/runtime/bootwright-python"})
}

func (guard) Published(context.Context, prerequisites.Runtime) (bool, error) { return true, nil }

type setup struct{}

func (setup) ReadSetup(context.Context) (prerequisites.SetupView, error) {
	return prerequisites.SetupView{Exists: true, State: prerequisites.SetupState{
		Format: prerequisites.SetupStateFormat,
		Receipt: &prerequisites.HostReceipt{Lock: lock.Digest, Runtime: prerequisites.ReceiptRuntime{
			Interpreter: "/usr/bin/python3.14", Python: "3.14.8", ABI: "3.14", AnsibleCore: lock.AnsibleCore,
		}},
	}}, nil
}

type clock struct {
	mutex  sync.Mutex
	moment time.Time
}

func (c *clock) Now() time.Time {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.moment = c.moment.Add(time.Second)
	return c.moment
}
