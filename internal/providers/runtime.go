package providers

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/workspace"
)

type runtime struct {
	allocated map[string]*api.MachineProfile
	store     workspace.Store
	tools     sync.Map
	sealed    bool
	active    workspace.Context
	b         *blueprint.Admission
	op        *engine.Operation
	entries   delivery.Entries
	index     map[string]api.Object
	steps     map[string]plan.Step
	read      services.Credentials
	adapters  gitAdapters
	// booted holds, per Machine, the binding of the inventory this run booted.
	booted sync.Map
	// refused holds the install attempts whose effect in this run refused
	// before any effect (OS-73) or read its failed installer (OS-77).
	refused sync.Map
}

func (p *runtime) bootedInventory(name string) string {
	v, _ := p.booted.Load(name)
	s, _ := v.(string)
	return s
}

func (p *runtime) secret(ref string) (map[string][]byte, error) {
	parts, _, err := p.read(ref, "")
	if action := p.steps["Secret/"+ref].Action; errors.Is(err, services.PendingCredential) && (action == "generate" || action == "enroll") {
		return nil, engine.AwaitingInput
	}
	return parts, err
}
func (p *runtime) produced(object, part string) ([]byte, error) {
	name := object + "/" + part
	if p.op.SecretVersions[name] == "" {
		if _, ok := p.steps[object]; ok {
			return nil, engine.AwaitingInput
		}
		return nil, services.PendingCredential
	}
	parts, err := p.secret(name)
	if _, planned := p.steps[object]; planned && errors.Is(err, services.PendingCredential) {
		return nil, engine.AwaitingInput
	}
	if err != nil {
		return nil, err
	}
	if len(parts[part]) == 0 {
		return nil, services.PendingCredential
	}
	return parts[part], nil
}
func attempt(r engine.Record) string {
	if r.Attempt == 0 || r.Creator == "" {
		return ""
	}
	return fmt.Sprintf("%s-%d-%s", r.Creator, r.Attempt, cmp.Or(r.InstallRequest, r.Request))
}

func settled(r engine.Record) string {
	if r.PriorAttempt == 0 || r.Creator == "" || r.Outcome == "done" {
		return ""
	}
	return attempt(engine.Record{Creator: r.Creator, Attempt: r.PriorAttempt, InstallRequest: r.InstallRequest, Request: r.PriorRequest})
}
func outputLocation(id string, r engine.Record, prior bool) (string, string) {
	number := r.Attempt
	if prior {
		number = r.PriorAttempt
	}
	if r.PreviousProducer != "" && r.PreviousAttempt == number {
		return r.PreviousProducer, attempt(engine.Record{Creator: r.Creator, Attempt: number, Request: r.PreviousRequest})
	}
	if prior {
		return id, settled(r)
	}
	return id, attempt(r)
}

func (p *runtime) output(id, name string) ([]byte, error) {
	state, err := p.active.Records()
	if err != nil {
		return nil, err
	}
	rec := state.Records[id]
	if rec.Outcome != "done" || rec.Request != p.steps[id].Request {
		return nil, engine.AwaitingInput
	}
	data, err := p.active.Outputs(outputLocation(id, rec, false))
	if err != nil {
		return nil, err
	}
	if len(data[name]) == 0 {
		return nil, services.PendingCredential
	}
	return data[name], nil
}
func (p *runtime) machine(name string) (runner.SSH, error) {
	m, ok := p.index["Machine/"+name].Spec.(*api.MachineSpec)
	if !ok {
		return runner.SSH{}, diagnostics.ErrAccessNotReady
	}
	d, err := remote(p.active, p.op.SecretVersions, name, m, p.b.Objects)
	if err != nil {
		return runner.SSH{}, err
	}
	if d.host.HostKey.Validate() != nil {
		if p.steps["Machine/"+name].Action == "provision" {
			return runner.SSH{}, engine.AwaitingInput
		}
		return runner.SSH{}, runner.Untrusted
	}
	return d.host, nil
}

type packageStep struct {
	*runtime
	step    api.Step
	binding api.BindingPlan
	run     api.Run
}

func (p *runtime) packageStep(s plan.Step) (*packageStep, error) {
	if s.Binding == nil {
		return nil, errors.New("missing binding")
	}
	r, ok := p.b.Runs[s.Binding.ID()]
	if !ok || p.b.Packages[r.Binding.Addon].Digest != s.PackageDigest {
		return nil, errors.New("pinned package unavailable")
	}
	for _, step := range r.Package.Flow {
		if step.Name == s.FlowStep {
			return &packageStep{p, step, *s.Binding, r}, nil
		}
	}
	return nil, errors.New("missing flow step")
}

func (d *packageStep) input(name string) (map[string][]byte, error) {
	_, ref, err := delivery.ResolveInput(d.b, d.run, name)
	var parts map[string][]byte
	if err == nil {
		if ref == "" {
			return nil, nil
		}
		parts, err = d.secret(ref)
	} else if errors.Is(err, delivery.PendingInput) {
		f := d.run.Binding.Inputs.From[name]
		id := api.BindingGoal{BindingRef: f.BindingRef, TargetKind: d.run.Target.Kind, TargetName: d.run.Target.Metadata.Name}
		producer, ok := d.b.Runs[d.b.RunID(id)]
		if !ok {
			return nil, err
		}
		for _, cap := range producer.Package.Delivers {
			for _, out := range cap.Outputs {
				if out.Name == f.OutputRef && out.FromStep != nil {
					parts, err = d.fromStep(d.b.RunID(id), producer, *out.FromStep)
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	for _, spec := range d.run.Package.Inputs.Secrets {
		if spec.Name == name && len(spec.Parts) > 0 {
			filtered := map[string][]byte{}
			for _, k := range spec.Parts {
				if len(parts[k]) == 0 {
					return nil, services.PendingCredential
				}
				filtered[k] = parts[k]
			}
			return filtered, nil
		}
	}
	return parts, nil
}
func (d *packageStep) fromStep(id string, r api.Run, ref api.OutputRef) (map[string][]byte, error) {
	for _, s := range r.Package.Flow {
		if s.Name != ref.StepRef || s.Ansible == nil {
			continue
		}
		for _, out := range s.Ansible.Outputs {
			if out.Name == ref.OutputRef {
				data, err := d.output(id+"/"+s.Name, out.Name)
				if err != nil {
					return nil, err
				}
				return outputParts(out, data)
			}
		}
	}
	return nil, services.PendingCredential
}
func outputParts(out api.StepOutput, data []byte) (map[string][]byte, error) {
	keys := out.Parts
	if out.Type == "token" {
		keys = []string{"token"}
	}
	if len(keys) == 1 && len(data) > 0 {
		return map[string][]byte{keys[0]: data}, nil
	}
	var parts map[string][]byte
	if len(keys) == 0 || json.Unmarshal(data, &parts) != nil || len(parts) != len(keys) {
		return nil, services.PendingCredential
	}
	for _, k := range keys {
		if len(parts[k]) == 0 {
			return nil, services.PendingCredential
		}
	}
	return parts, nil
}

func (d *packageStep) object(input string) (api.Object, error) {
	for _, def := range d.run.Package.Inputs.Objects {
		if def.Name == input {
			name := d.run.Binding.Inputs.Objects[input]
			if name == "" && def.Required != nil && !*def.Required {
				return api.Object{}, nil
			}
			if o, ok := d.index[string(def.Kind)+"/"+name]; ok {
				return o, nil
			}
		}
	}
	return api.Object{}, errors.New("unresolved add-on object")
}

func (d *packageStep) facts(o api.Object) (map[string]any, error) {
	if m := delivery.IdentityFacts(o); m != nil {
		return m, nil
	}
	name := o.Metadata.Name
	v := map[string]any{"name": name}
	switch s := o.Spec.(type) {
	case *api.CephPoolSpec:
		v["nativeName"] = cmp.Or(s.NativeName, name)
		v["cluster"] = s.ClusterRef
	case *api.CephFilesystemSpec:
		v["cluster"] = s.ClusterRef
	case *api.CephObjectBucketSpec:
		v["cluster"] = s.ClusterRef
	case *api.CephObjectGatewaySpec:
		cluster, ok := d.index["CephCluster/"+s.ClusterRef].Spec.(*api.CephClusterSpec)
		if !ok {
			return nil, unverifiedCeph
		}
		domains := d.environment().Domains
		return gatewayFacts(name, s, cluster, cmp.Or(domains.Clusters, domains.Base))
	case *api.MachineSpec:
		h, err := d.machine(name)
		if err != nil {
			return nil, err
		}
		v["address"] = h.Address
	case *api.OpenShiftClusterSpec:
		for _, f := range []string{"appsDomain", "apiUrl", "releaseChannel", "releaseVersion"} {
			value, ok := delivery.TargetFact(d.b, o, f)
			if !ok {
				return nil, services.PendingCredential
			}
			v[f] = value
		}
	case *api.CephClusterSpec:
		state, err := d.active.Records()
		if err != nil {
			return nil, err
		}
		record := state.Records[o.Identity()]
		if record.Outcome != "done" || record.Identity == "" {
			return nil, engine.AwaitingInput
		}
		v["fsid"] = record.Identity
		if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition {
			all, core, err := inventory(record)
			if err != nil {
				return nil, err
			}
			v["allDaemons"], v["imageDaemons"] = all, core
		}
		v["packagesRepository"] = ""
		if s.Sources.PackageRepository != nil {
			v["packagesRepository"] = s.Sources.PackageRepository.URL
		}
		v["cephxKeyType"] = declaredKeyType(s)
	}
	return v, nil
}

func declaredKeyType(s *api.CephClusterSpec) string {
	if s.Security.CephX == nil {
		return ""
	}
	return s.Security.CephX.KeyType
}

func (d *packageStep) group(g api.HostGroup) (map[string]runner.SSH, error) {
	o := d.run.Target
	if g.InputRef != "" {
		var err error
		o, err = d.object(g.InputRef)
		if err != nil {
			return nil, err
		}
	}
	var names []string
	switch spec := o.Spec.(type) {
	case *api.MachineSpec:
		names = []string{o.Metadata.Name}
	case *api.CephClusterSpec:
		for _, h := range spec.Topology.Hosts {
			if g.CephadmLabel == "" || slices.Contains(h.Labels, g.CephadmLabel) {
				names = append(names, h.MachineRef)
			}
		}
	}
	if len(names) == 0 {
		return nil, errors.New("missing playbook hosts")
	}
	slices.Sort(names)
	if g.Count != nil && len(names) > *g.Count {
		names = names[:*g.Count]
	}
	result := map[string]runner.SSH{}
	for _, name := range names {
		host, err := d.machine(name)
		if err != nil {
			return nil, err
		}
		result[name] = host
	}
	return result, nil
}
func (d *packageStep) runID() string {
	key := d.active.ID + "/" + d.run.Binding.Addon.Name + "/" + d.run.Target.Identity()
	if repeat := d.run.Package.Repeatable; repeat != nil && *repeat {
		key += "/" + d.binding.BindingRef
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

type packageRunner interface {
	Package(context.Context, runner.PackageJob) (map[string][]byte, error)
}
type playStep struct {
	*packageStep
	runner        packageRunner
	authorization *authorization
	login         map[string]map[string][]byte
	// jobs replaces the target-bound job only in tests.
	jobs func(context.Context, plan.Step, engine.Record, bool, map[string][]byte) (runner.PackageJob, error)
}

// Logins is the login session of one invocation and its selected steps.
type Logins struct {
	session *authorization
	steps   map[string]*playStep
}

// BindAuthorization scopes login reuse to one invocation and its selected steps.
// A nil prompt still permits pinned values, including for unattended runs.
func BindAuthorization(drivers map[string]engine.Driver, prompt CredentialPrompt) *Logins {
	l := &Logins{session: &authorization{prompt: prompt, logins: map[string]map[string][]byte{}}, steps: map[string]*playStep{}}
	for id, driver := range drivers {
		if locked, ok := driver.(lockedPlay); ok {
			driver = locked.playStep
		}
		if d, ok := driver.(*playStep); ok {
			d.authorization = l.session
			l.steps[id] = d
		}
	}
	return l
}

// Close forgets and clears every login of the invocation.
func (l *Logins) Close() {
	for _, d := range l.steps {
		d.login, d.authorization = nil, nil
	}
	for _, login := range l.session.logins {
		clearLogin(login)
	}
	clear(l.session.logins)
}

func (d *playStep) ExclusiveResource() string { return "keyring" }

// The play reuses the target its access check resolved.
func (d *playStep) targetAccess(ctx context.Context, j *runner.PackageJob, c cluster, at clusterTarget) error {
	if d.step.Ansible.VendorScript != "" {
		script, err := d.vendor(ctx, c)
		if err != nil {
			return err
		}
		j.VendorScript = script
	}
	j.OC, j.Kubeconfig = at.tool, at.kubeconfig
	return nil
}

// An unfinished update reads the outputs of the last verified attempt
// until its own are complete (PACKAGES-55). The bool reports that case.
func (d *playStep) recorded(s plan.Step, r engine.Record, observe bool) (map[string][]byte, bool, error) {
	current, err := d.active.Outputs(outputLocation(s.ID, r, false))
	prior := settled(r)
	if err != nil || prior == "" || observe && d.complete(current) {
		return current, false, err
	}
	old, err := d.active.Outputs(outputLocation(s.ID, r, true))
	return old, true, err
}

func (d *playStep) complete(outputs map[string][]byte) bool {
	for _, def := range d.step.Ansible.Outputs {
		if len(outputs[def.Name]) == 0 {
			return false
		}
	}
	return true
}

func (d *playStep) job(ctx context.Context, s plan.Step, r engine.Record, observe bool, recorded map[string][]byte) (runner.PackageJob, error) {
	if d.jobs != nil {
		return d.jobs(ctx, s, r, observe, recorded)
	}
	a := d.step.Ansible
	j := runner.PackageJob{Package: d.b.Packages[d.run.Binding.Addon], Book: a.Playbook, RunID: d.runID(), Observe: observe, Groups: map[string]map[string]runner.SSH{}, Values: map[string]any{}, Secrets: map[string]map[string][]byte{}, Objects: map[string]any{}, Target: map[string]any{"name": d.run.Target.Metadata.Name}, Recorded: recorded}
	if observe {
		j.Book = a.Observe
	}
	var err error
	for _, def := range a.Outputs {
		j.Outputs = append(j.Outputs, def.Name)
	}
	if a.Target != nil {
		if a.Target.Access != nil && *a.Target.Access {
			client, at, e := d.accessTarget(ctx, d.clusterName())
			if err = e; err != nil {
				return j, err
			}
			if err = d.targetAccess(ctx, &j, client, at); err != nil {
				return j, err
			}
		}
		if len(a.Target.Facts) > 0 {
			facts, err := d.facts(d.run.Target)
			if err != nil {
				return j, err
			}
			for _, k := range a.Target.Facts {
				v, ok := facts[k]
				if !ok {
					return j, errors.New("unverified target fact")
				}
				j.Target[k] = v
			}
		}
	}
	for _, name := range a.Values {
		v, ref, err := delivery.ResolveInput(d.b, d.run, name)
		if err != nil || ref != "" {
			return j, delivery.PendingInput
		}
		if v != nil {
			j.Values[name] = v
		}
	}
	for _, name := range a.Secrets {
		login, ok, err := d.lent(name)
		if err != nil {
			return j, err
		}
		if ok {
			j.Secrets[name] = login
			j.Logins = append(j.Logins, name)
			continue
		}
		if d.run.Package.SecretPolicy(name) == "prompt" {
			// Only a read-only observer may request the credential.
			continue
		}
		if d.run.Package.SecretPolicy(name) == "skip" && d.run.Binding.Inputs != nil {
			ref := d.run.Binding.Inputs.Secrets[name]
			if ref != "" && d.steps["Secret/"+ref].OptionalSecret && d.op.SecretVersions[ref] == "" {
				continue
			}
		}
		parts, err := d.input(name)
		if err != nil {
			return j, err
		}
		if len(parts) > 0 {
			j.Secrets[name] = parts
		}
	}
	for _, name := range a.Objects {
		o, err := d.object(name)
		if err != nil {
			return j, err
		}
		if o.Kind != "" {
			j.Objects[name], err = d.facts(o)
			if err != nil {
				return j, err
			}
		}
	}
	for _, g := range a.Hosts {
		if g.InputRef != "" && j.Objects[g.InputRef] == nil {
			o, e := d.object(g.InputRef)
			if e != nil {
				return j, e
			}
			j.Objects[g.InputRef], err = d.facts(o)
			if err != nil {
				return j, err
			}
		}
		j.Groups[g.Group], err = d.group(g)
		if err != nil {
			return j, err
		}
	}
	if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition {
		if err = d.hop(ctx, &j); err != nil {
			return j, err
		}
	}
	// A completed hop is read-only. The admitted roster can change after
	// maintenance. Its FSID and terminal image remain pinned in the receipt.
	if observe && r.Outcome == "done" && api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition {
		return j, nil
	}
	return j, verifyAttempt(r, playPin(j))
}
func (d *playStep) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	var o engine.Observation
	if r.Request != "" && r.Request != s.Request {
		return d.changed(ctx, s, r)
	}
	if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition && r.Outcome == "done" {
		if prior, ok, err := d.superseded(ctx, s, r); ok || err != nil {
			return prior, err
		}
	}
	recorded, refreshing, err := d.recorded(s, r, true)
	if err != nil {
		return o, err
	}
	return d.look(ctx, s, r, recorded, refreshing)
}

func (d *playStep) look(ctx context.Context, s plan.Step, r engine.Record, recorded map[string][]byte, refreshing bool) (engine.Observation, error) {
	var o engine.Observation
	j, err := d.job(ctx, s, r, true, recorded)
	if err != nil {
		return o, err
	}
	var files map[string][]byte
	for {
		files, err = d.runner.Package(ctx, j)
		if err != nil {
			o.Note = "The add-on observer did not return a verified result. Check the Ansible runtime and target access."
			if len(j.Groups) > 0 {
				o.Note += " Verify SSH, Python, staging and sudo access for the lifecycle account."
			}
			return o, err
		}
		o.State = strings.TrimSpace(string(files["observation"]))
		if name, refused := strings.CutPrefix(o.State, "credentials-refused:"); refused {
			if len(files) != 1 || j.Secrets[name] == nil || d.run.Package.SecretPolicy(name) != "prompt" {
				return engine.Observation{Note: "Invalid add-on credential refusal."}, diagnostics.ErrUnfitValue
			}
			note, err := d.refused(name)
			return engine.Observation{Note: note}, err
		}
		name, asked := strings.CutPrefix(o.State, "credentials:")
		if !asked {
			break
		}
		if len(files) != 1 || j.Secrets[name] != nil {
			return engine.Observation{Note: "Invalid or repeated add-on credential request."}, diagnostics.ErrUnfitValue
		}
		parts, note, err := d.authorize(ctx, name)
		if err != nil {
			return engine.Observation{Note: note}, err
		}
		if d.login == nil {
			d.login = map[string]map[string][]byte{}
		}
		d.login[name] = parts
		j.Secrets[name] = parts
		j.Logins = append(j.Logins, name)
	}
	o.Pin = playPin(j)
	if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition && r.Outcome == "done" {
		if o.State != "present" || r.ApprovedPin == "" {
			return o, unverifiedCeph
		}
		o.Pin = r.ApprovedPin
	}
	if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition && r.ApprovedPin == "" && o.State != "absent" {
		return o, unverifiedCeph
	}
	switch o.State {
	case "present":
		for _, key := range j.Outputs {
			if len(j.Recorded[key]) == 0 || len(files[key]) != 0 && !slices.Equal(files[key], j.Recorded[key]) {
				return engine.Observation{}, errors.New("missing or conflicting output")
			}
		}
		if refreshing {
			o.State, o.Stopped, o.RetrySafe = "partial", true, d.step.Ansible.Retry == "safe"
			o.Note = refreshNote(s, d.binding.BindingRef) + " The last run did not record new outputs, so the step runs again."
			return o, nil
		}
		o.Verified = true
		o.Identity = d.runID() + "/" + s.FlowStep
		if api.RoleOf(d.run.Binding.Addon.Name) == api.RoleCephReleaseTransition {
			to, ok := j.Values["to"].(api.PinnedRelease)
			if !ok {
				return engine.Observation{}, unverifiedCeph
			}
			o.Receipts = []engine.Receipt{{Kind: "CephUpgrade", UID: to.DaemonImage, Name: to.HostPackageVersion, Basis: j.Target["fsid"].(string)}}
			if r.Outcome == "done" && !slices.Equal(r.Receipts, o.Receipts) {
				return engine.Observation{}, unverifiedCeph
			}
		}
	case "absent", "partial":
		o.Stopped = true
		o.RetrySafe = d.step.Ansible.Retry == "safe"
	case "foreign":
	default:
		_, machine, _ := strings.Cut(s.Target, "/")
		operation := "<operation>"
		if d.op != nil && d.op.ID != "" {
			operation = d.op.ID
		}
		remedy := o.State
		if o.State == "unknown:running" {
			remedy, operation = addons.RunningElsewhere, ""
			if r.Outcome == "unknown" && r.Operation != "" {
				remedy, operation = o.State, r.Operation
			}
		}
		named := strings.NewReplacer("<binding>", d.binding.BindingRef, "<machine>", machine, "<operation>", operation)
		note := addons.ObservationHint(j.Package.Ref.Name, o.State, j.Values)
		next := addons.ObservationNext(j.Package.Ref.Name, remedy)
		failure := error(errors.New("unknown observation"))
		if next != "" {
			failure = engine.Remedy{Err: failure, Next: named.Replace(next)}
		}
		return engine.Observation{Note: named.Replace(note)}, failure
	}
	return o, nil
}
func (d *playStep) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	recorded, _, err := d.recorded(s, r, false)
	if err != nil {
		return err
	}
	j, err := d.job(ctx, s, r, false, recorded)
	if err != nil {
		return err
	}
	files, err := d.runner.Package(ctx, j)
	if err != nil {
		return err
	}
	if len(j.Outputs) == 0 {
		return nil
	}
	for _, out := range d.step.Ansible.Outputs {
		data := files[out.Name]
		if len(data) == 0 {
			return services.PendingCredential
		}
		if len(out.Parts) > 0 {
			if _, err = outputParts(out, data); err != nil {
				return err
			}
		}
	}
	return d.active.SaveOutputs(s.ID, attempt(r), files)
}

// Reuse the original hardware request even after a lost allocation
// reply. Only retirement releases the profile held by this Machine.
func (p *runtime) allocation(name string, want api.MachineProfile) api.MachineProfile {
	if p != nil {
		if prior := p.allocated["Machine/"+name]; prior != nil && prior.Name == want.Name {
			return *prior
		}
	}
	return want
}
