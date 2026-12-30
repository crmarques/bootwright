package build

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// service is what an extension does for one object. The object can be another one than that of the unit: the flow of a
// cluster starts the machines of its members.
type service struct {
	*try
	name   string // of the interface
	with   *definition.Implementation
	object *input.Object
	unit   string // whose record has the outputs
}

func (t *try) service(name string, o *input.Object) service {
	s := service{t, name, o.Implementation(name), o, o.ID()}
	if o == t.Object {
		s.unit = t.ID
	}
	return s
}

// services gives those of an object that has an implementation for them.
func (t *try) services(o *input.Object) []service {
	var all []service
	for _, served := range o.Kind.ServedBy {
		if s := t.service(served.Interface, o); s.with != nil {
			all = append(all, s)
		}
	}
	return all
}

// call runs one operation. When it returns, everything that the operation gave is on the disk (CALLS-17). The call gets
// the programs of the clusters whose login it has (CALLS-29).
func (s service) call(ctx context.Context, name string, inputs in, logins ...*cluster) (*call.Result, error) {
	if s.model.Definitions.Interfaces[s.name].Operation(name).Pure {
		c := s.request(name, inputs) // CALLS-2: no secret, no login, no record
		c.Mark = s.mark(s.unit)
		return s.start(ctx, c, nil)
	}
	tools, err := s.Tools(ctx, s.object, s.with)
	if err != nil {
		return nil, err
	}
	var host *cluster
	if o := plan.Host(s.model, s.object); s.name == "MachineProvider" && o != nil {
		if host, err = s.cluster(ctx, o); err != nil {
			return nil, err
		}
		logins = append(logins, host)
	}
	c := s.request(name, inputs)
	if host != nil {
		c.Objects["KubernetesCluster/"+host.name].(in)["facts"].(in)["kubeconfig"] = call.Private{Value: host.login}
	}
	c.Mark, c.Tools = s.mark(s.unit), maps.Clone(tools)
	for _, one := range logins {
		if c.Tools == nil {
			c.Tools = map[string]string{}
		}
		maps.Copy(c.Tools, one.tools)
	}
	c.Record, c.Hosts = s.saved(name), s.hosts(name)
	c.Secrets = s.secrets(len(c.Hosts) == 0)
	if name == "read" {
		return s.start(ctx, c, nil) // what it gives is an answer, and never enters the record
	}
	return s.start(ctx, c, s.save)
}

// do is a call whose outputs nobody needs here.
func (s service) do(ctx context.Context, name string, inputs in, logins ...*cluster) error {
	_, err := s.call(ctx, name, inputs, logins...)
	return err
}

// request is the part of a call that also a pure operation gets.
func (s service) request(name string, inputs in) *call.Call {
	operation := s.model.Definitions.Interfaces[s.name].Operation(name)
	c := &call.Call{Unit: s.unit, Operation: call.Operation{Name: name, Outputs: s.outputs(operation)}, Modules: modules(s.with),
		Object: s.describe(s.object), Objects: in{}, Inputs: inputs, Limit: 30 * time.Minute}
	if limit, err := time.ParseDuration(s.with.Limits[name]); err == nil {
		c.Limit = limit
	}
	objects := reach(s.model, s.object)
	if s.name == "KubernetesCluster" {
		objects = append(objects, s.model.Environment) // its domains
	}
	if s.name == "GitOpsEngine" && name == "validate" {
		objects = append(objects, s.model.Objects("GitRepository", "AddonBinding", "ClusterGroup")...)
	}
	for _, o := range objects {
		c.Objects[o.ID()] = s.describe(o)
	}
	return c
}

// noted gives each note of a call to a function, as one about the unit of the call.
func noted(c *call.Call, to func(*fail.Error)) {
	c.Note = func(code, message string) {
		e := fail.New(code, "%s", message)
		e.Object = c.Unit
		to(e)
	}
}

// start runs a call with a log of its own. keep stores what it gives, and gets the outputs of an event at once.
func (t *try) start(ctx context.Context, c *call.Call, keep func(map[string]any) error) (*call.Result, error) {
	known := func(machine string) bool { return reachable(machine, c.Hosts[machine]) == nil }
	if machines := slices.Sorted(maps.Keys(c.Hosts)); len(machines) > 0 && !slices.ContainsFunc(machines, known) {
		return nil, reachable(machines[0], c.Hosts[machines[0]]) // a module could ask nobody (CALLS-20)
	}
	file, name, err := t.logs.New(c.Unit, c.Operation.Name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	c.Log, c.Keep = file, keep
	c.Step = func(text string) {
		if c.Unit != t.ID {
			text = c.Unit + ": " + text
		}
		t.step(text)
	}
	noted(c, t.note)
	place := *t.Calls
	place.Proxy = t.proxy()
	result, err := place.Run(ctx, c)
	if err == nil && keep != nil {
		err = keep(result.Outputs)
	}
	t.logged(name, err != nil)
	return result, err
}

func (t *try) step(text string) {
	if t.Show.Step != nil {
		t.Show.Step(t.ID, text)
	}
}

// modules gives the file of an implementation, and that of each one that it extends (CALLS-7).
func modules(with *definition.Implementation) []call.Module {
	var all []call.Module
	for _, folder := range with.Folders { // `extensions/<extension>/<interface>`
		all = append(all, call.Module{Folder: path.Dir(folder), File: path.Base(folder) + "/main.py"})
	}
	return all
}

// outputs are those that the interface names. An operation with an effect can also give products and facts of the
// implementation (CALLS-15).
func (s service) outputs(operation *definition.Operation) []call.Output {
	var all []call.Output
	add := func(o call.Output) {
		if !slices.ContainsFunc(all, func(other call.Output) bool { return other.Name == o.Name }) {
			all = append(all, o)
		}
	}
	for name, schema := range operation.Outputs {
		o := call.Output{Name: name, Optional: schema.Optional, Check: func(value any) error {
			for _, problem := range schema.Check("", value) {
				return fmt.Errorf("%s %s", problem.Path, problem.Message)
			}
			return nil
		}}
		if len(schema.SecretTypes) > 0 {
			o.Secret, o.Parts, o.Check = true, parts(keyring.Spec{Type: schema.SecretTypes[0]}), nil
		}
		add(o)
	}
	if operation.Pure || operation.Name == "read" {
		return all
	}
	for _, p := range s.with.Produces {
		add(call.Output{Name: p.Name, Optional: true, Secret: true, Parts: parts(keyring.Spec{Type: p.Type})})
	}
	for _, fact := range s.facts(s.object) {
		add(call.Output{Name: fact, Optional: true})
	}
	return all
}

// facts names those that others can read from an object.
func (t *try) facts(o *input.Object) []string {
	var names []string
	for _, fact := range o.Kind.Facts {
		names = append(names, fact.Name)
	}
	for _, s := range t.services(o) {
		for _, fact := range s.with.Facts {
			if fact.Kind == o.Kind.Name {
				names = append(names, fact.Name)
			}
		}
	}
	return names
}

// parts gives the parts of a Secret, and how each one is hidden (SECRETS-12). Those of `opaque` are free when none is named.
func parts(spec keyring.Spec) map[string]call.Hide {
	names := keyring.Ring{}.Missing("", spec)
	if spec.Type == "tlsCertificate" {
		names = append(names, "ca.crt") // it can be absent
	}
	if len(names) == 0 {
		return nil
	}
	all := map[string]call.Hide{}
	for _, name := range names {
		all[name] = hide(spec.Type, name)
	}
	return all
}

func hide(kind, part string) call.Hide {
	switch {
	case !keyring.Value{Type: kind}.IsSecret(part):
		return call.Shown
	case kind == "token" || kind == "usernamePassword":
		return call.Always
	}
	return call.Hidden
}

func private(v keyring.Value) map[string]call.Private {
	all := map[string]call.Private{}
	for name, value := range v.Parts {
		all[name] = call.Private{Value: value, Hide: hide(v.Type, name)}
	}
	return all
}

// secret says where a secret output goes: its name in the keyring, and what the value must be.
func (s service) secret(output string) (string, keyring.Spec) {
	spec := keyring.Spec{Type: "opaque", Parts: []string{output}}
	for _, o := range s.model.Definitions.Interfaces[s.name].Operations {
		if schema := o.Outputs[output]; schema != nil && len(schema.SecretTypes) > 0 {
			spec.Type = schema.SecretTypes[0]
		}
	}
	for _, p := range s.with.Produces {
		if p.Name != output {
			continue
		}
		if declared := s.model.Object("Secret", s.object.Text(p.Into)); declared != nil {
			spec, _ = keyring.ParseSpec(declared.Spec) // it was parsed for the plan
			return keyring.Name(declared.Name), spec
		}
		spec.Type = p.Type
	}
	return s.unit + "/" + output, spec
}

// save stores outputs: the secret ones in the keyring first, then the others in the record with the names of all.
func (s service) save(outputs map[string]any) error {
	return s.keep(s.unit, outputs, s.secret, func(r *store.Record, name string, value any) {
		r.Outputs[name] = value
		if slices.Contains(s.facts(s.object), name) {
			if r.Facts == nil {
				r.Facts = map[string]any{}
			}
			r.Facts[name] = value
		}
	})
}

// keep stores what a call gave.
func (t *try) keep(unit string, outputs map[string]any, secret func(string) (string, keyring.Spec), plain func(*store.Record, string, any)) error {
	if len(outputs) == 0 {
		return nil
	}
	shown, hidden, names := map[string]any{}, map[string]map[string]call.Private{}, []string{}
	for name, value := range outputs {
		if files, ok := value.(map[string]call.Private); ok {
			hidden[name] = files
		} else {
			shown[name] = value
		}
	}
	if len(hidden) > 0 {
		expires, _ := outputs["expires"].(string)
		end, _ := time.Parse(time.DateOnly, expires[:min(len(expires), len(time.DateOnly))]) // zero when there is none
		err := t.changeRing(func(ring keyring.Ring) error {
			for name, files := range hidden {
				key, spec := secret(name)
				if old, there := ring[key]; there && old.From != unit && t.Action == plan.Connect { // SECRETS-114
					continue
				}
				values := map[string][]byte{}
				for part, one := range files {
					if part == "" { // a single file, for a type whose parts are free
						part = spec.Parts[0]
					}
					values[part] = one.Value
				}
				if err := ring.Give(key, spec, unit, values, end); err != nil {
					return err
				}
				names = append(names, key)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	err := t.change(unit, func(r *store.Record) {
		for name, value := range shown {
			plain(r, name, value)
		}
		r.Secrets = slices.Compact(slices.Sorted(slices.Values(append(r.Secrets, names...))))
	})
	if err == nil && unit == t.ID {
		for name := range outputs {
			t.given[name] = true
		}
	}
	return err
}

// saved gives the outputs that an operation may know (CALLS-17): `read`, `remove` and a call for another unit all of
// them, any other one only those of this flow, and of a former try those of `keeps` (BUILD-14).
func (s service) saved(operation string) map[string]any {
	r, _ := s.record(s.unit)
	outputs, keeps := map[string]any{}, []string{}
	maps.Copy(outputs, r.Outputs)
	// What an operator has set since is not what this thing gave. Only two logins are always the present ones (SECRETS-111).
	present := func(output string) bool {
		return output == "kubeconfig" || output == "readCredentials" && (operation == "read" || operation == "project")
	}
	for _, other := range s.services(s.object) {
		keeps = append(keeps, other.with.Keeps...)
		for _, one := range s.model.Definitions.Interfaces[other.name].Operations {
			for _, output := range other.outputs(one) {
				key, _ := other.secret(output.Name)
				value := s.value(key)
				if output.Secret && slices.Contains(r.Secrets, key) && (value.From == s.unit || present(output.Name)) {
					files := private(value)
					if outputs[output.Name] = files; len(files) == 1 { // one file is one path
						outputs[output.Name] = slices.Collect(maps.Values(files))[0]
					}
				}
			}
		}
	}
	if operation != "read" && operation != "remove" && s.unit == s.ID {
		maps.DeleteFunc(outputs, func(name string, _ any) bool { return !s.given[name] && !slices.Contains(keeps, name) })
	}
	return outputs
}

// secrets gives the values that the object names, or something that only describes a part of it (SECRETS-111). For a
// Machine, its provider gets those of the hardware, and its system the others. here says that the programs of the call
// work on the controller, and not on machines, whose way to a registry is another one.
func (s service) secrets(here bool) map[string]map[string]call.Private {
	all := map[string]map[string]call.Private{}
	seen := map[*input.Object]bool{}
	var visit func(o *input.Object)
	visit = func(o *input.Object) {
		if seen[o] {
			return
		}
		seen[o] = true
		if o.Kind.Name == "Secret" {
			if value := s.value(keyring.Name(o.Name)); value.Parts != nil {
				all[o.Name] = private(value)
			}
			return // not to the authority that signs it (SECRETS-20)
		}
		for _, r := range o.References {
			hardware := strings.HasPrefix(r.Path, "spec.hardware.")
			if o == s.object && o.Kind.Name == "Machine" && hardware != (s.name == "MachineProvider") {
				continue
			}
			if describes(r.Object) || o.Kind.Name == "GitRepository" && r.Object.Kind.Name == "GitServer" {
				visit(r.Object)
			}
		}
	}
	visit(s.object)
	if s.object.Kind.Name == "StorageCluster" { // its programs on a member use the proxy of this machine (TRUST-58)
		for _, o := range reach(s.model, s.object) {
			if trust := s.model.Object("Secret", o.Text("spec.trustBundleRef")); o.Kind.Name == "Proxy" && trust != nil {
				visit(trust)
			}
		}
	}
	for o := range seen {
		trust := all[o.Text("spec.trustBundleRef")]
		if here && o.Kind.Name == "Registry" && trust != nil && s.opened(o.Text("spec.url")) { // TRUST-58
			trust["ca.crt"] = call.Private{Value: slices.Concat(trust["ca.crt"].Value, []byte("\n"), s.Authority), Hide: call.Shown}
		}
	}
	return all
}

// describes says whether an object is no unit of its own.
func describes(o *input.Object) bool { return !o.Built() && o.Kind.Built != "perTarget" }

// reach gives an object with each one that a call for it can need: what it names, directly or through another one. The
// way ends at what is a unit of its own, except where the call works on that one too.
func reach(m *input.Model, from *input.Object) []*input.Object {
	var order []*input.Object
	further := map[*input.Object]bool{}
	var visit func(o *input.Object, on bool)
	visit = func(o *input.Object, on bool) {
		went, seen := further[o]
		if !seen {
			order = append(order, o)
		}
		if further[o] = went || on; went || !on || o.Kind.Name == "Secret" {
			return
		}
		for _, r := range o.References {
			visit(r.Object, leads(o, r.Object))
		}
		if o.Kind.Name == "Machine" { // a machine names its networks only by its addresses
			for _, address := range m.Addresses(o) {
				visit(address.Network, true)
			}
		}
	}
	visit(from, true)
	return order
}

func leads(from, to *input.Object) bool {
	switch to.Kind.Name {
	case "Machine": // the members
		return from.Kind.Name == "KubernetesCluster" || from.Kind.Name == "StorageCluster"
	case "StorageCluster": // the holder
		return from.Kind.MemberOf != ""
	case "GitServer":
		return from.Kind.Name == "GitRepository"
	case "ArtifactServer":
		return true
	}
	return describes(to)
}

// describe gives an object as a request has it.
func (t *try) describe(o *input.Object) in {
	return in{"kind": o.Kind.Name, "metadata": in{"name": o.Name}, "spec": o.Spec, "facts": t.factsOf(o)}
}

// factFields are the fields of those facts that have another name in the input.
var factFields = map[string]string{"cluster": "spec.clusterRef", "realm": "spec.activeDirectory.realm", "releaseVersion": "spec.version"}

// factsOf gives the facts of an object: what the input says, and what its unit gave. Those of a running cluster are
// there when somebody uses it (see cluster).
func (t *try) factsOf(o *input.Object) map[string]any {
	facts := map[string]any{}
	for _, name := range t.facts(o) {
		value := o.Get(cmp.Or(factFields[name], "spec."+name))
		switch name {
		case "name":
			value = o.Name
		case "fqdn":
			value = t.model.HostName(o)
		case "address":
			value = t.host(o).Address
		case "endpoint":
			domain := t.model.Domain(t.model.Object("StorageCluster", o.Text("spec.clusterRef")))
			value = cmp.Or(o.Text("spec.endpoint.fqdn"), o.Name+"."+domain)
		case "installed":
			value = o.Built()
		}
		if value != nil && value != "" {
			facts[name] = value
		}
	}
	r, _ := t.record(o.ID())
	maps.Copy(facts, r.Facts)
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.clusters[o.ID()]; c != nil {
		maps.Copy(facts, c.facts)
	}
	return facts
}

// hosts gives the logins of the machines on which an operation works.
func (s service) hosts(operation string) map[string]call.Host {
	var machines []*input.Object
	switch s.name {
	case "MachineOS":
		if operation != "media" && operation != "wait" { // before them there is no system
			machines = append(machines, s.object)
		}
	case "ArtifactServer":
		machines = append(machines, s.model.Object("Machine", s.object.Text("spec.machineRef")))
	case "StorageCluster":
		machines = plan.Members(s.model, s.object)
	case "StorageObject":
		machines = plan.Members(s.model, s.model.Object("StorageCluster", s.object.Text("spec.clusterRef")))
	}
	hosts := map[string]call.Host{}
	for _, machine := range machines {
		hosts[machine.Name] = s.host(machine)
	}
	return hosts
}

// host says how to reach a Machine: as its `access` says, or as Bootwright installed it (OS-26).
func (t *try) host(machine *input.Object) call.Host {
	key := func(path string) call.Private {
		return private(t.value(keyring.Name(machine.Text(path))))["ssh-privatekey"]
	}
	contact := func(name string) string {
		return machine.Text(yamltext.Entry("spec.network.contacts", yamltext.Match{Field: "name", Value: name}) + ".address")
	}
	if machine.Get("spec.os.provided") == nil {
		h := call.Host{Port: 22, User: "lifecycle", Sudo: true, Key: key("spec.os.install.keyPairRef")}
		if address, ok := t.model.InstallAddress(machine); ok {
			h.Address = address.IP.String()
		}
		r, _ := t.record(machine.ID())
		h.HostKey, _ = r.Outputs["hostKey"].(string)
		return h
	}
	const ssh = "spec.access.ssh."
	h := call.Host{Local: machine.Get("spec.access.local") != nil, User: machine.Text(ssh + "user"), Key: key(ssh + "keyPairRef"),
		HostKey: machine.Text(ssh + "hostKey"), Sudo: machine.Text(ssh+"privilege") == "sudo", Port: 22}
	if port, ok := machine.Get(ssh + "port").(int64); ok {
		h.Port = int(port)
	}
	if name := machine.Text(ssh + "addressRef"); name != "" {
		h.Address = contact(name)
	} else if h.Address = contact("ssh"); h.Address == "" {
		h.Address = t.model.HostName(machine)
	}
	return h
}
