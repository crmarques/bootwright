package build

import (
	"io/fs"
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/handover"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// This file is what `runbook` needs. Free looks into the contexts. The rest is for the package `runbook`: the calls of a
// flow, made for a person. In the keyring and in what the calls give, a text such as `${STORE_KEY}` stands for a value that
// only the person will have. Nothing there reads or changes the context, and nothing is contacted.

// Free refuses an input whose pages would take something away: a machine that a context on this controller has recorded,
// because they install it anew (SAFETY-12), and a value of the keyring that a unit would replace (SECRETS-114). What an
// earlier runbook stored has the name of its unit. So the pages can replace it.
func Free(context *store.Context, model *input.Model) error {
	p, err := plan.Make(model, nil, nil)
	if err != nil {
		return err
	}
	b := &Builder{Settings: Settings{Context: context}}
	if b.ring, err = context.Keyring(); err != nil {
		return err
	}
	records, err := context.Records()
	if err != nil {
		return err
	}
	w := &Work{Plan: p, source: &source{model: model}}
	problems := append(b.duplicates(w), b.overwrites(w)...)
	for _, u := range p.Units {
		if _, known := records[u.ID]; known && u.Object.Kind.Name == "Machine" {
			e := u.Object.Wrong("", "runbook.recorded", "this context has recorded this machine, so it is there already")
			e.Next = "Go on with `bootwright apply`. A runbook is only for the first build."
			problems = append(problems, e)
		}
	}
	return problems.Err()
}

// Hands makes the calls for all units of one input.
type Hands struct {
	b *Builder
	s *source
}

// ByHand takes a context whose name and id are variables too. The ring has the parts of each Secret, and gets what the
// units give.
func ByHand(context *store.Context, files fs.FS, model *input.Model, ring keyring.Ring) *Hands {
	b := &Builder{Settings: Settings{Context: context, Calls: &call.Place{}}, records: map[string]store.Record{}, ring: ring, clusters: map[string]*cluster{}}
	return &Hands{b, &source{files: files, model: model}}
}

// Record gives what the calls for a unit gave until now.
func (h *Hands) Record(unit string) store.Record { r, _ := h.b.record(unit); return r }

// Value gives a value of the ring, and Values all of them, for when every page is done.
func (h *Hands) Value(name string) keyring.Value { return h.b.value(name) }
func (h *Hands) Values() keyring.Ring            { return h.b.ring }

// Facts gives those of an object: what the input says, and what the calls gave until now.
func (h *Hands) Facts(o *input.Object) map[string]any { return h.b.try(h.s, &plan.Unit{}).factsOf(o) }

// Host says how to reach a Machine.
func (h *Hands) Host(machine *input.Object) call.Host {
	return h.b.try(h.s, &plan.Unit{}).host(machine)
}

// Hand makes the calls for one unit, in the order of its flow.
type Hand struct{ t *try }

// Unit begins with a unit.
func (h *Hands) Unit(u *plan.Unit) Hand { return Hand{h.b.try(h.s, u)} }

// Request gives the call of an operation for an object: that of the unit, or a machine of it. It gives nil when no
// extension serves the object there.
func (h Hand) Request(service string, o *input.Object, operation string, inputs map[string]any) *call.Call {
	s := h.t.service(service, o)
	if s.with == nil {
		return nil
	}
	c := s.request(operation, inputs)
	c.Mark = h.t.mark(s.unit)
	if h.t.model.Definitions.Interfaces[service].Operation(operation).Pure {
		return c
	}
	if host := plan.Host(h.t.model, o); service == "MachineProvider" && host != nil {
		c.Objects[host.ID()].(in)["facts"].(in)["kubeconfig"] = h.Login(host)
	}
	c.Record, c.Secrets = s.saved(operation), s.secrets(false)
	return c
}

// Program gives the call of the program of a step. own is the folder with the unpacked add-ons of the operator.
func (h Hand) Program(p addon.Program, own string) *call.Call {
	c := h.t.asked(p, own)
	if h.t.Target.Kind.Name == "KubernetesCluster" {
		c.Inputs["cluster"] = in{"kubeconfig": h.Login(h.t.Target)}
	}
	if p.Operation == "program" {
		c.Operation.Outputs, _ = stepOutputs(p.Step)
	}
	return c
}

// Give takes what an operation gives, for the later calls. A secret one is a map[string]call.Private.
func (h Hand) Give(service string, o *input.Object, outputs map[string]any) {
	s := h.t.service(service, o)
	h.give(s.unit, outputs, s.secret, func(r *store.Record, name string, value any) {
		r.Outputs[name] = value
		if slices.Contains(s.facts(o), name) {
			r.Facts[name] = value
		}
	})
}

// GiveStep takes what the program of a step gives, and Given the outputs of the whole run that are no secret.
func (h Hand) GiveStep(s *definition.Step, outputs map[string]any) {
	_, specs := stepOutputs(s)
	h.give(h.t.ID, outputs, func(name string) (string, keyring.Spec) { return outputName(h.t.Run, s.Name, name), specs[name] },
		func(r *store.Record, name string, value any) { r.Outputs[s.Name+"/"+name] = value })
}

func (h Hand) Given(outputs map[string]any) {
	h.t.mu.Lock()
	defer h.t.mu.Unlock()
	r := h.t.records[h.t.ID]
	r.Facts = outputs
	h.t.records[h.t.ID] = r
}

func (h Hand) give(unit string, outputs map[string]any, secret func(string) (string, keyring.Spec), plain func(*store.Record, string, any)) {
	h.t.mu.Lock()
	defer h.t.mu.Unlock()
	r := h.t.records[unit]
	if r.Outputs == nil {
		r.Outputs, r.Facts = in{}, in{}
	}
	for name, value := range outputs {
		if unit == h.t.ID {
			h.t.given[name] = true
		}
		given, ok := value.(map[string]call.Private)
		if !ok {
			plain(&r, name, value)
			continue
		}
		key, spec := secret(name)
		parts := map[string][]byte{}
		for part, one := range given {
			if part == "" { // a single file, for a type whose parts are free
				part = spec.Parts[0]
			}
			parts[part] = one.Value
		}
		h.t.ring[key] = keyring.Value{Type: spec.Type, From: unit, Parts: parts}
		r.Secrets = append(r.Secrets, key)
	}
	h.t.records[unit] = r
}

// Learn takes what `read` gives about a cluster, as its first use in a flow does.
func (h Hand) Learn(o *input.Object, outputs map[string]any) {
	facts := maps.Clone(outputs)
	maps.DeleteFunc(facts, func(name string, _ any) bool { return !slices.Contains(h.t.facts(o), name) })
	h.t.mu.Lock()
	defer h.t.mu.Unlock()
	h.t.clusters[o.ID()] = &cluster{name: o.Name, facts: facts}
}

// Login gives the kubeconfig of a cluster.
func (h Hand) Login(o *input.Object) call.Private {
	name := o.ID() + "/kubeconfig"
	if !o.Built() {
		name = keyring.Name(o.Text("spec.kubeconfigRef"))
	}
	return call.Private{Value: h.t.value(name).Parts["kubeconfig"]}
}

// Spread is the input of `create` of a provider.
func (h Hand) Spread() map[string]any { return h.t.spread() }

// Addresses is the input `members` of a cluster.
func (h Hand) Addresses() []any { return h.t.addresses() }

// Run gives a run of the input with its values and facts.
func (h Hand) Run(run *input.Run) *addon.Run { return h.t.resolved(run) }

// Secret gives the parts of a secret input of the run, or of a secret output of an earlier step.
func (h Hand) Secret(from definition.PlacedSecret) map[string][]byte {
	name := outputName(h.t.Run, from.Step, from.Output)
	if from.Input != "" {
		name = secretName(h.t.Run, from.Input)
	}
	return h.t.value(name).Parts
}

// Remote gives a GitRepository. The File of a login is the variable of its password.
func (h Hand) Remote(o *input.Object) *handover.Repository {
	r, read, write := h.t.address(o)
	login := func(v keyring.Value) handover.Login {
		user, password := userOf(v)
		return handover.Login{User: user, File: string(password)}
	}
	r.Read, r.Write = login(read), login(write)
	return r
}
