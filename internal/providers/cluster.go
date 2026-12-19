package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
)

type clusterCommand interface {
	Command(context.Context, []byte, ...string) ([]byte, error)
}
type cluster struct {
	clusterCommand
	id string
}

// A cluster target is resolved once per client, so an access check and the
// play that uses it reach the same cluster with the same kubeconfig and tool.
type clusterTarget struct {
	object     api.Object
	id         string
	endpoint   string
	kubeconfig []byte
	tool       string
}
type object = map[string]any

func pathValue(v any, path string) any {
	for _, part := range strings.Split(path, ".") {
		key, index, ok := strings.Cut(part, "[")
		fields, _ := v.(object)
		v = fields[key]
		if ok {
			list, _ := v.([]any)
			n, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
			if err != nil || n < 0 || n >= len(list) || !strings.HasSuffix(index, "]") {
				return nil
			}
			v = list[n]
		}
	}
	return v
}
func textField(o object, key string) string { v, _ := pathValue(o, key).(string); return v }
func metadata(o object) object              { m, _ := o["metadata"].(object); return m }
func uid(o object) string                   { return textField(o, "metadata.uid") }
func resource(o object) api.ResourceCheck {
	return api.ResourceCheck{APIVersion: textField(o, "apiVersion"), Kind: textField(o, "kind"), Namespace: textField(o, "metadata.namespace"), Name: textField(o, "metadata.name")}
}
func (c cluster) get(ctx context.Context, r api.ResourceCheck) (object, error) {
	return c.getWithOptions(ctx, r)
}
func (c cluster) getWithOptions(ctx context.Context, r api.ResourceCheck, options ...string) (object, error) {
	m := object{"name": r.Name}
	if r.Namespace != "" {
		m["namespace"] = r.Namespace
	}
	data, err := json.Marshal(object{"metadata": m, "apiVersion": r.APIVersion, "kind": r.Kind})
	if err != nil || r.Name == "" {
		return nil, runner.InvalidAccess
	}
	answer, err := c.Command(ctx, data, append([]string{"get", "--ignore-not-found", "-f", "-", "-o", "json"}, options...)...)
	if err != nil || len(bytes.TrimSpace(answer)) == 0 {
		return nil, err
	}
	var o object
	if json.Unmarshal(answer, &o) != nil || uid(o) == "" || resource(o) != r || metadata(o)["deletionTimestamp"] != nil {
		return nil, diagnostics.ErrIdentityMismatch
	}
	return o, nil
}

var selectorPart = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)?$`)

func (c cluster) list(ctx context.Context, r api.ResourceCheck) ([]object, error) {
	if r.Selector == nil {
		o, err := c.get(ctx, r)
		if err != nil || o == nil {
			return nil, err
		}
		return []object{o}, nil
	}
	var selector []string
	for _, k := range slices.Sorted(maps.Keys(r.Selector.MatchLabels)) {
		v := r.Selector.MatchLabels[k]
		if !selectorPart.MatchString(k) || !selectorPart.MatchString(v) {
			return nil, runner.InvalidAccess
		}
		selector = append(selector, k+"="+v)
	}
	if len(selector) == 0 || !selectorPart.MatchString(r.Kind) || !selectorPart.MatchString(r.APIVersion) {
		return nil, runner.InvalidAccess
	}
	group, version, ok := strings.Cut(r.APIVersion, "/")
	kind := r.Kind
	if ok {
		kind += "." + version + "." + group
	}
	args := []string{"get", kind, "-l", strings.Join(selector, ","), "-o", "json"}
	if r.Namespace != "" {
		args = append(args, "--namespace="+r.Namespace)
	}
	raw, err := c.Command(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	var list struct{ Items []object }
	if json.Unmarshal(raw, &list) != nil || list.Items == nil {
		return nil, runner.InvalidAccess
	}
	for _, o := range list.Items {
		actual := resource(o)
		if uid(o) == "" || actual.Kind != r.Kind || actual.APIVersion != r.APIVersion || actual.Namespace != r.Namespace {
			return nil, runner.InvalidAccess
		}
		labels, _ := metadata(o)["labels"].(object)
		for k, v := range r.Selector.MatchLabels {
			if labels[k] != v {
				return nil, runner.InvalidAccess
			}
		}
	}
	return list.Items, nil
}
func condition(o object, typ, status, reason string) bool {
	list, _ := pathValue(o, "status.conditions").([]any)
	for _, item := range list {
		v, _ := item.(object)
		if v["type"] == typ && v["status"] == status && (reason == "" || v["reason"] == reason) && generationSeen(o, v) {
			return true
		}
	}
	return false
}

// A controller that has not yet seen the latest spec leaves the previous
// generation's conditions in place. An absent generation counts as current.
func generationSeen(o, cond object) bool {
	generation := metadata(o)["generation"]
	if generation == nil {
		return true
	}
	for _, seen := range []any{pathValue(o, "status.observedGeneration"), cond["observedGeneration"]} {
		if seen != nil && !sameNumber(seen, generation) {
			return false
		}
	}
	return true
}

func sameNumber(a, b any) bool {
	x, ok := a.(float64)
	y, other := b.(float64)
	if !ok || !other {
		return fmt.Sprint(a) == fmt.Sprint(b)
	}
	return x == y
}

func (c cluster) check(ctx context.Context, ch api.Check, values map[string]string, anyMatch bool) (bool, error) {
	var r api.ResourceCheck
	switch {
	case ch.Exists != nil:
		r = *ch.Exists
	case ch.Condition != nil:
		r = ch.Condition.ResourceCheck
	case ch.Field != nil:
		r = ch.Field.ResourceCheck
	default:
		return false, runner.InvalidAccess
	}
	list, err := c.list(ctx, r)
	engine.ReportCheck(ctx, engine.Readiness, err == nil && len(list) > 0)
	if err != nil || len(list) == 0 {
		return false, err
	}
	for _, o := range list {
		match := true
		if q := ch.Condition; q != nil {
			match = condition(o, q.Type, q.Status, q.Reason)
		}
		if f := ch.Field; f != nil {
			allowed := f.Values
			if f.ValueFrom != "" {
				v, ok := values[f.ValueFrom]
				if !ok {
					return false, errors.New("missing pinned check input")
				}
				allowed = []string{v}
			}
			v := pathValue(o, f.Path)
			match = v != nil && slices.Contains(allowed, fmt.Sprint(v))
		}
		if match == anyMatch {
			return match, nil
		}
	}
	return !anyMatch, nil
}
func (c cluster) ready(ctx context.Context, checks []api.Check, values map[string]string) (bool, error) {
	for _, ch := range checks {
		if yes, err := c.check(ctx, ch, values, false); err != nil || !yes {
			return false, err
		}
	}
	return true, nil
}
func (c cluster) wait(ctx context.Context, set resources) error {
	step, values := set.step, set.values
	since := map[int]time.Time{}
	for {
		for i, f := range step.Failed {
			yes, err := c.check(ctx, f.Check, values, true)
			if err != nil {
				return err
			}
			if !yes {
				delete(since, i)
				continue
			}
			if since[i].IsZero() {
				since[i] = time.Now()
			}
			limit, _ := time.ParseDuration(f.For)
			if time.Since(since[i]) >= limit {
				return errors.New("apply.step-failed")
			}
		}
		approved := true
		for _, a := range set.approvals {
			engine.ReportCheck(ctx, engine.Subscription, false)
			err := c.subscription(ctx, a, true)
			if errors.Is(err, engine.AwaitingInput) {
				approved = false
				engine.ReportCheck(ctx, engine.Subscription, true)
			} else if err != nil {
				return err
			}
		}
		ready, err := c.ready(ctx, step.Ready, values)
		if err != nil {
			return err
		}
		if !approved {
			engine.ReportCheck(ctx, engine.Subscription, true)
		}
		if approved && ready && len(since) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (r *runtime) clusterClient(ctx context.Context, name string) (cluster, error) {
	return r.clientAt(ctx, name, "")
}

// clusterObject looks a bare cluster name up among the Kubernetes kinds.
func (r *runtime) clusterObject(name string) (api.Object, bool) {
	return api.KubernetesCluster(r.index, name)
}
func (r *runtime) clusterTarget(name, version string) (clusterTarget, error) {
	o, ok := r.clusterObject(name)
	if !ok {
		return clusterTarget{}, runner.InvalidAccess
	}
	t := clusterTarget{object: o, id: o.Identity()}
	var err error
	if t.kubeconfig, err = r.produced(t.id, "kubeconfig"); err != nil {
		return clusterTarget{}, err
	}
	if t.endpoint, ok = delivery.TargetFact(r.b, o, "apiUrl"); !ok {
		return clusterTarget{}, runner.InvalidAccess
	}
	if version == "" {
		t.tool, err = r.oc(name)
	} else {
		t.tool, err = r.tool("oc", version)
	}
	if err != nil {
		return clusterTarget{}, err
	}
	return t, nil
}
func (r *runtime) clientAt(ctx context.Context, name, version string) (cluster, error) {
	c, _, err := r.openTarget(name, version)
	return c, err
}
func (r *runtime) openTarget(name, version string) (cluster, clusterTarget, error) {
	t, err := r.clusterTarget(name, version)
	if err != nil {
		return cluster{}, clusterTarget{}, err
	}
	client, err := runner.OpenCluster(t.kubeconfig, t.endpoint, t.tool)
	if err != nil {
		return cluster{}, clusterTarget{}, err
	}
	return cluster{clusterCommand: client}, t, nil
}
func (r *runtime) access(ctx context.Context, name string) (cluster, error) {
	c, _, err := r.accessTarget(ctx, name)
	return c, err
}
func (r *runtime) accessTarget(ctx context.Context, name string) (cluster, clusterTarget, error) {
	c, t, err := r.openTarget(name, "")
	if err != nil {
		return c, t, err
	}
	if c.id, err = openshiftIdentity(ctx, c); err != nil {
		return cluster{}, clusterTarget{}, err
	}
	if _, err = c.owner(ctx, digest([]string{r.active.ID, name})); err != nil {
		return cluster{}, clusterTarget{}, err
	}
	state, err := r.active.Records()
	if err != nil {
		return cluster{}, clusterTarget{}, err
	}
	rec := state.Records[t.id]
	if rec.Outcome != "done" || rec.Identity != c.id {
		return cluster{}, clusterTarget{}, diagnostics.ErrIdentityMismatch
	}
	return c, t, nil
}

func (d *packageStep) clusterName() string {
	return d.run.ClusterName()
}
func (d *packageStep) grant() (api.ProjectAccess, error) {
	if direct := d.run.Binding.Direct; direct != nil {
		return direct.Access, nil
	}
	if d.step.K8s != nil && d.step.K8s.ApplyBy == "bootwright" {
		yes := true
		return api.ProjectAccess{Admin: &yes}, nil
	}
	id := d.b.GitOpsBindingID(d.clusterName(), d.binding.RepositoryRef)
	if g, ok := d.index[id].Spec.(*api.GitOpsBindingSpec); ok && g.RepositoryRef == d.binding.RepositoryRef {
		return g.Access, nil
	}
	return api.ProjectAccess{}, diagnostics.ErrAccessNotReady
}
func (d *packageStep) release() string {
	name := d.run.Binding.Addon.Name
	if d.run.Package.Repeatable != nil && *d.run.Package.Repeatable {
		name += "-" + d.binding.BindingRef
	}
	return name + "-" + d.step.Name
}
func (d *packageStep) placed() ([]object, map[string]string, error) {
	var result []object
	versions := map[string]string{}
	for _, s := range d.step.PlaceSecrets {
		var data map[string][]byte
		var err error
		typ := "Opaque"
		if s.FromStep != nil {
			data, err = d.fromStep(d.binding.ID(), d.run, *s.FromStep)
		} else {
			data, err = d.input(s.InputRef)
			for _, input := range d.run.Package.Inputs.Secrets {
				if input.Name == s.InputRef {
					typ = cmp.Or(map[string]string{"tlsCertificate": "kubernetes.io/tls", "usernamePassword": "kubernetes.io/basic-auth", "dockerConfigJson": "kubernetes.io/dockerconfigjson", "sshKeyPair": "kubernetes.io/ssh-auth"}[input.Type], "Opaque")
				}
			}
		}
		if err != nil {
			return nil, nil, err
		}
		if len(data) == 0 || s.Key != "" && len(data) != 1 {
			return nil, nil, errors.New("missing placed Secret parts")
		}
		parts := map[string][]byte{}
		for name, value := range data {
			parts[cmp.Or(s.Key, name)] = value
		}
		version, err := d.placementVersion(s)
		if err != nil {
			return nil, nil, err
		}
		key := keyOf(api.ResourceCheck{APIVersion: "v1", Kind: "Secret", Name: s.Name, Namespace: s.Namespace})
		if versions[key] != "" {
			return nil, nil, errors.New("duplicate Secret placement")
		}
		versions[key] = version
		result = append(result, object{"apiVersion": "v1", "kind": "Secret", "type": typ, "metadata": object{"name": s.Name, "namespace": s.Namespace, "annotations": object{"bootwright.io/owner": d.runID()}}, "data": parts})
	}
	return result, versions, nil
}

// Version evidence is derived only from a keyring pin or a recorded
// producer attempt. Never derive public identifiers from secret bytes.
func (d *packageStep) placementVersion(p api.PlacedSecret) (string, error) {
	producer, ref := d.binding.ID(), p.FromStep
	if ref == nil {
		_, key, err := delivery.ResolveInput(d.b, d.run, p.InputRef)
		if err == nil && key != "" && d.op.SecretVersions[key] != "" {
			return digest([]string{key, d.op.SecretVersions[key]}), nil
		}
		if !errors.Is(err, delivery.PendingInput) {
			return "", engine.AwaitingInput
		}
		from := d.run.Binding.Inputs.From[p.InputRef]
		producer = d.b.RunID(api.BindingGoal{BindingRef: from.BindingRef, TargetKind: d.run.Target.Kind, TargetName: d.run.Target.Metadata.Name})
		source, ok := d.b.Runs[producer]
		if !ok {
			return "", engine.AwaitingInput
		}
		for _, cap := range source.Package.Delivers {
			for _, out := range cap.Outputs {
				if out.Name == from.OutputRef && out.FromStep != nil {
					ref = out.FromStep
				}
			}
		}
	}
	if ref == nil {
		return "", engine.AwaitingInput
	}
	state, err := d.active.Records()
	if err != nil {
		return "", err
	}
	id := producer + "/" + ref.StepRef
	rec := state.Records[id]
	if rec.Outcome != "done" || rec.Request != d.steps[id].Request || attempt(rec) == "" {
		return "", engine.AwaitingInput
	}
	return digest([]string{id, ref.OutputRef, attempt(rec)}), nil
}

// Recheck scope on the selected cluster before granting access or applying.
func (c cluster) confirmScope(ctx context.Context, access api.ProjectAccess) error {
	if access.Admin != nil && *access.Admin {
		return nil
	}
	if len(access.Kinds) == 0 {
		return grantRefused
	}
	type discovery struct {
		GroupVersion string
		Resources    []struct {
			Name, Kind string
			Namespaced bool
		}
	}
	checked := map[string]discovery{}
	for _, kind := range access.Kinds {
		version := kind.DelegatedVersion()
		if version == "" {
			return grantRefused
		}
		list, ok := checked[version]
		if !ok {
			path := "/apis/" + version
			if version == "v1" {
				path = "/api/v1"
			}
			raw, err := c.Command(ctx, nil, "get", "--raw", path)
			if err != nil {
				return err
			}
			if json.Unmarshal(raw, &list) != nil || list.GroupVersion != version {
				return grantRefused
			}
			checked[version] = list
		}
		found := false
		for _, item := range list.Resources {
			if item.Kind == kind.Kind && item.Name != "" && !strings.Contains(item.Name, "/") {
				if !item.Namespaced {
					return grantRefused
				}
				found = true
			}
		}
		if !found {
			return grantRefused
		}
	}
	return nil
}
