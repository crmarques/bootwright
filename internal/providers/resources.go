package providers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/renderer"
)

func (p *runtime) tree(ctx context.Context, name string) (map[string][]byte, error) {
	tree := map[string][]byte{}
	commit, ok := p.op.Commits[name]
	if !ok {
		return nil, errors.New("missing repository pin")
	}
	if commit == "" {
		return tree, nil
	}
	repo := p.index["GitRepository/"+name].Spec.(*api.GitRepositorySpec)
	layer, exists, err := p.active.Layer(ctx, name, repo.Branch)
	if err != nil || !exists {
		return nil, errors.New("missing repository")
	}
	files, err := layer.Files(ctx, commit)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		tree[f.Path()] = f.Bytes()
	}
	return tree, nil
}

// Only a controller-local engine step can request trust material.
func (d *packageStep) prepare() (delivery.Candidate, error) {
	if d.step.K8s.ApplyBy != "bootwright" {
		return delivery.Prepare(d.b, d.binding, d.step)
	}
	return delivery.PrepareEngine(d.b, d.binding, d.step, func(input string) ([]byte, error) {
		parts, err := d.input(input)
		if err != nil {
			return nil, err
		}
		return parts["ca.crt"], nil
	})
}

func (d *packageStep) candidate(ctx context.Context, s plan.Step) (delivery.Candidate, error) {
	c, err := d.prepare()
	if err != nil {
		return c, err
	}
	if d.binding.RepositoryRef != "" && d.step.K8s.ApplyBy != "bootwright" {
		tree, err := d.tree(ctx, d.binding.RepositoryRef)
		if err != nil {
			return c, err
		}
		c, err = c.Resolve(delivery.IndexLayer(tree), s.Candidate.Existing)
		if err != nil {
			return c, err
		}
	}
	sum, err := c.Digest()
	if err != nil || s.Candidate.Digest != "" && s.Candidate.Digest != sum {
		return c, errors.New("engine.invalid: candidate changed")
	}
	return c, nil
}
func stepValues(c delivery.Candidate) (map[string]string, error) {
	var in object
	values := map[string]string{}
	name := "inputs.yaml"
	if c.Renderer == "helm" {
		name = "values.yaml"
	}
	data := c.Files[path.Join(c.Path, name)]
	if data == nil {
		return values, nil
	}
	if yaml.Unmarshal(data, &in) != nil {
		return nil, errors.New("invalid step values")
	}
	source, _ := in["data"].(object)
	if c.Renderer == "helm" {
		if len(in) != 1 {
			return nil, errors.New("ambiguous Helm values")
		}
		for _, v := range in {
			source, _ = v.(object)
		}
	}
	for k, v := range source {
		if text, ok := v.(string); ok {
			values[k] = text
		}
	}
	return values, nil
}

type resources struct {
	render     RenderEvidence
	approvals  []approvalTarget
	c          cluster
	objects    []object
	values     map[string]string
	step       api.Step
	identity   string
	defaults   map[string]string
	placements map[string]string
	saved      func(string) (string, error)
	remember   func(string, string) error
}

func (d *packageStep) resources(ctx context.Context, s plan.Step, r engine.Record) (resources, error) {
	c, err := d.access(ctx, d.clusterName())
	if err != nil {
		return resources{}, err
	}
	if err = d.verifyHub(ctx, d.run.Target.Identity(), c); err != nil {
		return resources{}, err
	}
	set := resources{c: c, step: d.step, identity: c.id + "/" + d.runID() + "/" + s.FlowStep}
	// The creator survives retries. A new request cannot inherit
	// provisional identities from an unfinished request.
	version := digest([]any{r.Creator, r.Request, set.identity, r.Receipts})
	set.saved = func(key string) (string, error) {
		v, err := d.active.Outputs(s.ID+"/receipt/"+key, version)
		return string(v["uid"]), err
	}
	set.remember = func(key, id string) error {
		return d.active.SaveOutputs(s.ID+"/receipt/"+key, version, map[string][]byte{"uid": []byte(id)})
	}
	if len(d.step.PlaceSecrets) > 0 {
		set.objects, set.placements, err = d.placed()
		return set, err
	}
	candidate, err := d.candidate(ctx, s)
	if err != nil {
		return set, err
	}
	set.values, err = stepValues(candidate)
	if err != nil {
		return set, err
	}
	profile, err := d.profile(ctx, c, candidate.Renderer)
	if err != nil {
		return set, err
	}
	set.objects, err = renderer.Render(ctx, candidate, profile)
	if err != nil {
		return set, err
	}
	set.render, err = evidence(s, profile, d.op.Tools, set.objects)
	if err != nil {
		return set, err
	}
	err = set.validateRender(s)
	if err == nil && d.providesEngine() && s.FlowStep == "operator" {
		err = d.authorizeEngine(&set, s, r)
	}
	return set, err
}

func keyOf(r api.ResourceCheck) string {
	return strings.Join([]string{r.APIVersion, r.Kind, r.Namespace, r.Name}, "/")
}
func includes(actual, want any) bool {
	switch w := want.(type) {
	case object:
		a, ok := actual.(object)
		if !ok {
			return false
		}
		for k, v := range w {
			if val, ok := a[k]; !ok || !includes(val, v) {
				return false
			}
		}
		return true
	case []any:
		a, ok := actual.([]any)
		if !ok || len(a) != len(w) {
			return false
		}
		for i, v := range w {
			if !includes(a[i], v) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(actual, want)
	}
}
func sameContent(actual, want object) bool {
	data, err := json.Marshal(want)
	if err != nil {
		return false
	}
	var normalized object
	if json.Unmarshal(data, &normalized) != nil {
		return false
	}
	if normalized["kind"] == "Secret" && !reflect.DeepEqual(actual["data"], normalized["data"]) {
		return false
	}
	return includes(actual, normalized)
}

func (set resources) expected(key string, r engine.Record) (string, error) {
	id, err := set.saved(key)
	if err != nil {
		return "", err
	}
	for _, prior := range r.Receipts {
		if prior.Kind != "Kubernetes" || prior.Name != key {
			continue
		}
		if id != "" && prior.UID != id && set.placementOwner(key, prior.UID, r) {
			continue
		}
		if prior.Basis != set.c.id || prior.UID == "" || id != "" && prior.UID != id {
			return "", diagnostics.ErrIdentityMismatch
		}
		id = prior.UID
	}
	if native := set.defaults[key]; native != "" {
		if id != "" && id != native {
			return "", diagnostics.ErrIdentityMismatch
		}
		id = native
	}
	return id, nil
}

func (set resources) placementOwner(key, id string, r engine.Record) bool {
	if set.placements[key] == "" || id == "" || r.Identity != set.identity || r.Creator == "" || r.Disposition == "detach" || r.Disposition == "remove" {
		return false
	}
	return slices.Contains(r.Receipts, engine.Receipt{Kind: "Kubernetes", Name: key, UID: id, Basis: set.c.id}) && set.placedVersion(key, r) != ""
}
func (set resources) placedVersion(key string, r engine.Record) string {
	for _, v := range r.Receipts {
		if v.Kind == "PlacementVersion" && v.Name == key && v.Basis == set.c.id {
			return v.UID
		}
	}
	return ""
}
func (set resources) permitsUpdate(key string, current, desired object, r engine.Record) bool {
	version := set.placements[key]
	if version == "" || resourceContent(current, desired) {
		return true
	}
	return set.placementOwner(key, uid(current), r) && set.placedVersion(key, r) != version
}

func permittedSecret(current, desired object) bool {
	if resource(desired).Kind != "Secret" {
		return true
	}
	mark, _ := metadata(desired)["annotations"].(object)
	have, _ := metadata(current)["annotations"].(object)
	want, _ := mark[ownerMark].(string)
	return want != "" && have[ownerMark] == want
}

func (set resources) inspect(ctx context.Context, r engine.Record) (engine.Observation, error) {
	o := engine.Observation{Identity: set.identity, Pin: set.c.id}
	missing, drift, configure := false, false, false
	if len(set.placements) > 0 {
		o.Pin = digest([]any{set.identity, r.Receipts, set.placements})
	}
	if len(set.defaults) > 0 {
		o.Pin = digest([]any{set.c.id, set.defaults})
	}
	for _, desired := range set.objects {
		ref := resource(desired)
		key := keyOf(ref)
		current, err := set.c.get(ctx, ref)
		if err != nil {
			return o, err
		}
		expected, err := set.expected(key, r)
		if err != nil {
			return o, err
		}
		if current == nil {
			if expected != "" && !set.placementOwner(key, expected, r) {
				return o, diagnostics.ErrIdentityMismatch
			}
			missing = true
			continue
		}
		if uid(current) != expected || !permittedSecret(current, desired) || !set.permitsUpdate(key, current, desired, r) {
			o.State = "foreign"
			return o, nil
		}
		o.Receipts = append(o.Receipts, engine.Receipt{Kind: "Kubernetes", Name: key, UID: expected, Basis: set.c.id})
		if v := set.placements[key]; v != "" {
			o.Receipts = append(o.Receipts, engine.Receipt{Kind: "PlacementVersion", Name: key, UID: v, Basis: set.c.id})
			if set.placedVersion(key, r) != v {
				o.Advanced = true
			}
		}
		if !resourceContent(current, desired) {
			if set.defaults[key] != "" && len(r.Receipts) == 0 {
				configure = true
			} else {
				drift = true
			}
		}
	}
	for _, prior := range r.Receipts {
		if prior.Kind == "Kubernetes" && !slices.ContainsFunc(set.objects, func(m object) bool { return keyOf(resource(m)) == prior.Name }) {
			return o, errors.New("retirement required for removed resource")
		}
	}
	if !drift && (missing && len(o.Receipts) == 0 && len(r.Receipts) == 0 || (missing || configure) && len(set.defaults) > 0 && len(r.Receipts) == 0) {
		o.State = "absent"
		o.Stopped = true
		o.RetrySafe = r.Creator != "" && len(r.Receipts) == 0
		return o, nil
	}
	ready := false
	if !missing && !drift {
		var err error
		ready, err = set.c.ready(ctx, set.step.Ready, set.values)
		if err != nil {
			return o, err
		}
		if ready {
			var chains []string
			ready, chains, err = set.c.installedNotes(ctx, set.approvals)
			if err != nil {
				return o, err
			}
			o.Note = strings.Join(chains, "; ")
		}
		for _, f := range set.step.Failed {
			matched, err := set.c.check(ctx, f.Check, set.values, true)
			if err != nil {
				return o, err
			}
			if matched {
				ready = false
			}
		}
	}
	if r.Outcome != "done" && !ready {
		o.State = "partial"
		if (!drift || len(set.placements) > 0) && r.Creator != "" {
			o.Stopped, o.RetrySafe = true, true
		}
		return o, nil
	}
	o.State = "present"
	o.Verified = ready
	o.LiveDrift = !ready
	o.Refresh = ready
	return o, nil
}

func (set resources) apply(ctx context.Context, r engine.Record) error {
	for _, desired := range set.objects {
		ref := resource(desired)
		key := keyOf(ref)
		actual, err := set.c.get(ctx, ref)
		if err != nil {
			return err
		}
		args := []string{"create", "-f", "-", "-o", "json"}
		expected, err := set.expected(key, r)
		if err != nil {
			return err
		}
		if actual == nil && set.placementOwner(key, expected, r) {
			expected = ""
		}
		if uid(actual) != expected || actual != nil && (!permittedSecret(actual, desired) || !set.permitsUpdate(key, actual, desired, r)) {
			return diagnostics.ErrForeign
		}
		if actual != nil {
			if resourceContent(actual, desired) {
				continue
			}
			if set.defaults[key] == "" && !slices.Contains(r.Receipts, engine.Receipt{Kind: "Kubernetes", Name: key, UID: expected, Basis: set.c.id}) {
				return diagnostics.ErrForeign
			}
			version := textField(actual, "metadata.resourceVersion")
			if version == "" {
				return errors.New("safety.unknown-state")
			}
			desired = maps.Clone(desired)
			desired["metadata"] = maps.Clone(metadata(desired))
			metadata(desired)["resourceVersion"] = version
			metadata(desired)["uid"] = uid(actual)
			args[0] = "apply"
			if ref.Kind == "Secret" {
				args[0] = "replace"
			} else if k := set.step.K8s; k != nil && k.Sync != nil && k.Sync.ServerSideApply != nil && *k.Sync.ServerSideApply {
				args = append(args, "--server-side")
			}
		}
		body, err := json.Marshal(desired)
		if err != nil {
			return err
		}
		reply, err := set.c.Command(ctx, body, args...)
		if err != nil {
			return err
		}
		var created object
		if json.Unmarshal(reply, &created) != nil || resource(created) != ref || uid(created) == "" || actual != nil && uid(created) != uid(actual) {
			return diagnostics.ErrIdentityMismatch
		}
		if err = set.remember(key, uid(created)); err != nil {
			return err
		}
	}
	return set.c.wait(ctx, set)
}

type directStep struct{ *packageStep }

func (d directStep) ExclusiveResource() string { return "cluster/" + d.clusterName() }
func (d directStep) TrustSource() string {
	if d.gitOpsStep("instance") {
		scope := "operator defaults"
		if inputs := d.run.Binding.Inputs; inputs != nil {
			if inputs.Values["grantClusterAdmin"] == true {
				scope = "grant cluster-admin"
			} else if _, indirect := inputs.From["grantClusterAdmin"]; indirect {
				scope = "producer may grant cluster-admin"
			}
		}
		return d.clusterName() + "/openshift-gitops application controller: " + scope
	}
	if len(d.step.PlaceSecrets) == 0 {
		return ""
	}
	var names []string
	for _, s := range d.step.PlaceSecrets {
		names = append(names, d.clusterName()+"/"+s.Namespace+"/"+s.Name)
	}
	return strings.Join(names, ",")
}
func (d directStep) transferred(s plan.Step) (bool, error) {
	if s.Action != "bootstrap" {
		return false, nil
	}
	state, err := d.active.Records()
	if err != nil {
		return false, err
	}
	record := state.Records[s.ID+"/adopt"]
	// Direct reconciliation ceases at the first child intent, including
	// when the controller lost the reply before it could record a UID.
	return record.Outcome != "", nil
}
func (d directStep) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	set, err := d.resources(ctx, s, r)
	if err != nil {
		return engine.Observation{}, err
	}
	owned, err := d.transferred(s)
	if err != nil {
		return engine.Observation{}, err
	}
	if owned {
		// Readiness belongs to the child after handover.
		if r.Outcome != "done" || r.Identity != set.identity {
			return engine.Observation{}, transferConflict
		}
		for _, receipt := range r.Receipts {
			if receipt.Basis != set.c.id {
				return engine.Observation{}, transferConflict
			}
		}
		return engine.Observation{State: "present", Verified: true, Refresh: true, Pin: set.c.id, Identity: r.Identity, Receipts: r.Receipts, Note: "Child owns reconciliation. Direct writes disabled."}, nil
	}
	if d.gitOpsStep("operator") {
		if err = d.beforeOperator(ctx, s, r, set.c, false); err != nil {
			return engine.Observation{}, err
		}
		o, err := set.inspect(ctx, r)
		if err != nil {
			return o, err
		}
		observed, err := set.witnessDefaults(ctx, o, r)
		if err == nil && observed.Verified {
			observed.Receipts = append(observed.Receipts, engine.Receipt{Kind: "EnginePackage", Name: set.values["startingCSV"], UID: s.PackageDigest, Basis: set.c.id})
		}
		return observed, err
	}
	if d.gitOpsStep("instance") {
		set.defaults, err = d.defaults(set)
		if err != nil {
			return engine.Observation{}, err
		}
	}
	return set.inspect(ctx, r)
}
func (d directStep) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	set, err := d.resources(ctx, s, r)
	if err != nil {
		return err
	}
	if owned, err := d.transferred(s); err != nil || owned {
		return transferConflict
	}
	if d.gitOpsStep("instance") {
		set.defaults, err = d.defaults(set)
		if err != nil {
			return err
		}
	}
	if d.gitOpsStep("operator") {
		if err = d.beforeOperator(ctx, s, r, set.c, true); err != nil {
			return err
		}
	}
	o, err := set.inspect(ctx, r)
	if err != nil {
		return err
	}
	if o.State == "foreign" || o.Pin != r.ApprovedPin {
		return diagnostics.ErrForeign
	}
	if err = set.apply(ctx, r); err != nil {
		return err
	}
	if d.gitOpsStep("operator") && r.Identity == "" {
		return set.awaitDefaults(ctx, r)
	}
	return nil
}

func digest(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (d *packageStep) profile(ctx context.Context, c cluster, format string) (renderer.Profile, error) {
	access, err := d.grant()
	if err != nil {
		return renderer.Profile{}, err
	}
	if c.clusterCommand != nil {
		if err = c.confirmScope(ctx, access); err != nil {
			return renderer.Profile{}, err
		}
	}
	profile := renderer.Profile{Access: access, Release: d.release()}
	switch format {
	case "helm":
		profile.Helm, err = d.renderer(ctx, format)
		if err != nil {
			return profile, err
		}
		if c.clusterCommand != nil {
			profile.Version, profile.APIs, err = liveCapabilities(ctx, c)
		} else {
			state, e := d.active.Records()
			if e != nil {
				return profile, e
			}
			id := d.run.ClusterIdentity()
			release := verifiedRelease(state.Records[id])
			profile.Version, profile.APIs, err = recordedCapabilities(state.Records[id], release)
		}
	case "kustomize":
		profile.Kustomize, err = d.renderer(ctx, format)
		if err != nil {
			return profile, err
		}
	}
	return profile, err
}

func liveCapabilities(ctx context.Context, c cluster) (string, []string, error) {
	versions, err := c.Command(ctx, nil, "api-versions")
	if err != nil {
		return "", nil, err
	}
	apis := strings.Fields(string(versions))
	slices.Sort(apis)
	apis = slices.Compact(apis)
	data, err := c.Command(ctx, nil, "version", "-o", "json")
	if err != nil {
		return "", nil, err
	}
	var version object
	if json.Unmarshal(data, &version) != nil || len(apis) == 0 || len(apis) > 4096 {
		return "", nil, installUnverified
	}
	v := textField(version, "serverVersion.gitVersion")
	if v == "" {
		return "", nil, installUnverified
	}
	return v, apis, nil
}

// Use only the discovery result recorded with the matching installation.
// A candidate cannot nominate a cluster or supply Helm capabilities.
func recordedCapabilities(rec engine.Record, release string) (string, []string, error) {
	var version string
	var apis []string
	verified := false
	for _, r := range rec.Receipts {
		if r.Basis != rec.Identity {
			return "", nil, installUnverified
		}
		if r.Kind == "OpenShiftRelease" && r.Name == release {
			verified = true
		}
		if r.Kind != "KubernetesAPI" {
			continue
		}
		if version != "" && version != r.UID || r.UID == "" || r.Name == "" {
			return "", nil, installUnverified
		}
		version = r.UID
		apis = append(apis, r.Name)
	}
	if release == "" || !verified || rec.Outcome != "done" || rec.Identity == "" || len(apis) == 0 {
		return "", nil, installUnverified
	}
	slices.Sort(apis)
	return version, slices.Compact(apis), nil
}
