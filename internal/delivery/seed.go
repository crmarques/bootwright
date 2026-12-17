// Package delivery prepares immutable candidate content outside watched
// repositories. Preparing a candidate grants no authority to publish it.
package delivery

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

var PendingInput = errors.New("delivery requires a pinned credential or producer output")

type ReadCA func(input string) ([]byte, error)

type Candidate struct {
	Existing     bool
	Path         string
	Renderer     string
	Files        map[string][]byte
	memberChart  string
	fabricInputs []string
	fabricChart  string
	members      []string
}

func (c Candidate) Digest() (string, error) {
	data, err := json.Marshal(c.Files)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (c Candidate) write(name string, value any) error {
	data, err := yamlformat.Marshal(value)
	if err != nil {
		return err
	}
	c.Files[path.Join(c.Path, name)] = data
	return nil
}

// Prepare builds a plan or a Git seed. This path has no credential reader.
func Prepare(b *blueprint.Admission, binding api.BindingPlan, step api.Step) (Candidate, error) {
	return prepare(b, binding, step, nil)
}

// PrepareEngine supplies trust only to the local engine bootstrap renderer.
// Its output must never be staged as repository content.
func PrepareEngine(b *blueprint.Admission, binding api.BindingPlan, step api.Step, read ReadCA) (Candidate, error) {
	run := b.Runs[binding.ID()]
	if step.K8s == nil || step.K8s.ApplyBy != "bootwright" || step.K8s.Source == "repository" || run.Package == nil || !run.Package.Provides("gitOpsEngine") {
		return Candidate{}, errors.New("packages.invalid: expected controller-only engine step")
	}
	return prepare(b, binding, step, read)
}

func prepare(b *blueprint.Admission, binding api.BindingPlan, step api.Step, read ReadCA) (Candidate, error) {
	var c Candidate
	run, ok := b.Runs[binding.ID()]
	k := step.K8s
	if !ok || k == nil {
		return c, errors.New("expected a package Kubernetes step")
	}
	pkg := b.Packages[run.Binding.Addon]
	folder := pkg.Ref.Name
	if repeat := run.Package.Repeatable; repeat != nil && *repeat {
		folder += "-" + binding.BindingRef
	}
	if k.Source == "repository" {
		git := run.Binding.GitOps
		if git == nil || git.Path == "" {
			return c, errors.New("git.invalid: missing repository path")
		}
		return repositoryContent(git.Path, folder, run.Target.Metadata.Name, step.Name, pkg.Ref, git.PerCluster)
	}
	area := "clusters"
	if run.Target.Kind == api.Fleet {
		area = "fleets"
	}
	c.Path = path.Join(folder, area, run.Target.Metadata.Name, step.Name)
	c.Files = map[string][]byte{}
	spec := api.AddonContentSpec{Addon: pkg.Ref}
	for _, s := range run.Package.Flow {
		if s.K8s == nil || s.K8s.Source == "repository" {
			continue
		}
		renderer, _ := DetectRenderer(func(name string) bool {
			_, ok := pkg.File(path.Join(s.K8s.Path, name))
			return ok
		}, Kustomize)
		if s.Name == step.Name {
			c.Renderer = string(renderer)
		}
		if s.K8s.ApplyBy != "bootwright" {
			spec.Steps = append(spec.Steps, api.ContentStep{Name: s.Name, Renderer: string(renderer)})
		}
	}
	if k.ApplyBy != "bootwright" && binding.RepositoryRef != "" {
		meta := api.Object{APIVersion: api.APIVersion, Kind: api.AddonContent, Metadata: api.Metadata{Name: folder}, Spec: &spec}
		data, err := meta.YAML()
		if err != nil {
			return c, err
		}
		c.Files[path.Join(folder, "metadata.yaml")] = data
	}
	values, err := inputs(b, run, binding.BindingRef, k, c.Renderer == string(Helm), read)
	if err != nil {
		return c, err
	}
	common := pkg.Tree(k.Path)
	for file, f := range common {
		c.Files[path.Join(folder, "common", step.Name, file)] = f.Data
	}
	relative := "../../../common/" + step.Name
	if c.Renderer == string(Helm) {
		var chart struct{ Name, Version string }
		if yaml.Unmarshal(common["Chart.yaml"].Data, &chart) != nil || chart.Name == "" || chart.Version == "" {
			return c, errors.New("packages.invalid: missing chart identity")
		}
		wrapper := struct {
			APIVersion   string              `json:"apiVersion"`
			Name         string              `json:"name"`
			Version      string              `json:"version"`
			Dependencies []map[string]string `json:"dependencies"`
		}{"v2", "instance", "0.0.0", []map[string]string{{"name": chart.Name, "version": chart.Version, "repository": "file://" + relative}}}
		if err = c.write("Chart.yaml", wrapper); err != nil {
			return c, err
		}
		if run.Package.Inputs != nil {
			for _, input := range run.Package.Inputs.Values {
				if input.Type == "networkAttachments" && values[input.Name] != nil {
					c.fabricInputs = append(c.fabricInputs, input.Name)
					c.fabricChart = chart.Name
				}
			}
		}
		if facts, ok := values["target"].(map[string]any); ok {
			if members, ok := facts["members"].([]string); ok {
				c.memberChart = chart.Name
				c.members = members
			}
		}
		if len(values) > 0 {
			err = c.write(ValuesFile(Helm), map[string]any{chart.Name: values})
		}
		return c, err
	}
	overlay := struct {
		APIVersion string   `json:"apiVersion"`
		Kind       string   `json:"kind"`
		Resources  []string `json:"resources,omitempty"`
		Components []string `json:"components"`
	}{"kustomize.config.k8s.io/v1beta1", "Kustomization", nil, []string{relative}}
	if len(values) > 0 {
		overlay.Resources = []string{ValuesFile(Kustomize)}
		data := map[string]string{}
		for name, v := range values {
			data[name] = fmt.Sprint(v)
		}
		input := struct {
			APIVersion string            `json:"apiVersion"`
			Kind       string            `json:"kind"`
			Metadata   map[string]any    `json:"metadata"`
			Data       map[string]string `json:"data"`
		}{"v1", "ConfigMap", map[string]any{"name": "inputs", "annotations": map[string]string{"config.kubernetes.io/local-config": "true"}}, data}
		if err = c.write(ValuesFile(Kustomize), input); err != nil {
			return c, err
		}
	}
	return c, c.write("kustomization.yaml", overlay)
}

// Preflight explicit string choices before infrastructure provisioning.
// Helm validates the complete schema against the final rendered values.
func checkChoices(schema []byte, names []string, values map[string]any) error {
	var doc any
	if json.Unmarshal(schema, &doc) != nil {
		return errors.New("packages.invalid: unreadable values.schema.json")
	}
	root, _ := doc.(map[string]any)
	properties, _ := root["properties"].(map[string]any)
	facts, _ := values["target"].(map[string]any)
	if members, ok := facts["members"].([]string); ok {
		target, _ := properties["target"].(map[string]any)
		props, _ := target["properties"].(map[string]any)
		items, _ := props["members"].(map[string]any)
		minimum, _ := items["minItems"].(float64)
		maximum, bounded := items["maxItems"].(float64)
		if count := float64(len(members)); count < minimum || (bounded && count > maximum) {
			return fmt.Errorf("bindings.invalid: %d Fleet members outside the packaged chart's allowed range", len(members))
		}
	}
	for _, name := range names {
		value, ok := values[name].(string)
		if !ok {
			continue
		}
		property, _ := properties[name].(map[string]any)
		if choices, ok := property["enum"].([]any); ok && !slices.Contains(choices, any(value)) {
			return fmt.Errorf("bindings.invalid: %s is outside the packaged chart's allowed values", name)
		}
	}
	return nil
}

func inputs(b *blueprint.Admission, run api.Run, bindingName string, k *api.KubernetesStep, helm bool, read ReadCA) (map[string]any, error) {
	values := map[string]any{}
	for _, name := range k.Values {
		value, ref, err := ResolveInput(b, run, name)
		if err != nil {
			return nil, err
		}
		if ref != "" {
			return nil, errors.New("private input used as a value")
		}
		if value != nil {
			values[name] = value
		}
	}
	if k.Target != nil {
		facts := map[string]any{}
		for _, name := range k.Target.Facts {
			if name == "bindingName" {
				if !helm || bindingName == "" || run.Package == nil || run.Package.Repeatable == nil || !*run.Package.Repeatable {
					return nil, errors.New("packages.invalid: bindingName requires a repeatable Helm step")
				}
				facts[name] = bindingName
				continue
			}
			if name == "members" {
				f, ok := run.Target.Spec.(*api.FleetSpec)
				if !ok || !helm || f.Members == nil {
					return nil, errors.New("packages.invalid: members requires a Fleet with members and a Helm chart")
				}
				members := f.MemberNames(b.Objects)
				for _, name := range members {
					if name == f.Hubs.ActiveClusterRef || slices.Contains(f.Hubs.PassiveClusterRefs, name) {
						return nil, errors.New("bindings.invalid: a Fleet member list cannot include a hub")
					}
				}
				if len(members) == 0 {
					return nil, errors.New("bindings.invalid: empty Fleet member list")
				}
				facts[name] = members
				continue
			}
			v, ok := TargetFact(b, run.Target, name)
			if !ok {
				return nil, PendingInput
			}
			if helm {
				facts[name] = v
			} else {
				values[name] = v
			}
		}
		if len(facts) > 0 {
			values["target"] = facts
		}
	}
	if helm {
		pkg := b.Packages[run.Binding.Addon]
		if schema, ok := pkg.File(path.Join(k.Path, "values.schema.json")); ok {
			if err := checkChoices(schema.Data, k.Values, values); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range k.Secrets {
		if k.ApplyBy != "bootwright" || run.Package.Inputs == nil || !slices.ContainsFunc(run.Package.Inputs.Secrets, func(input api.SecretInput) bool { return input.Name == name && input.Type == "caBundle" }) {
			return nil, errors.New("packages.invalid: k8s.secrets requires controller-only engine trust")
		}
		in := run.Binding.Inputs
		if in == nil || (in.Secrets[name] == "" && in.From[name].BindingRef == "") {
			continue
		}
		if read == nil {
			return nil, PendingInput
		}
		cert, err := read(name)
		if err != nil {
			return nil, err
		}
		if len(cert) == 0 || !utf8.Valid(cert) {
			return nil, PendingInput
		}
		if helm {
			values[name] = map[string]string{"ca.crt": string(cert)}
		} else {
			values[name+".ca.crt"] = string(cert)
		}
	}
	return values, nil
}

func TargetFact(b *blueprint.Admission, target api.Object, fact string) (string, bool) {
	name := target.Metadata.Name
	if fact == "name" {
		return name, true
	}
	cluster, ok := target.Spec.(*api.OpenShiftClusterSpec)
	if !ok {
		return "", false
	}
	for _, o := range b.Objects {
		env, ok := o.Spec.(*api.EnvironmentSpec)
		if !ok {
			continue
		}
		zone := name + "." + cmp.Or(env.Domains.Clusters, env.Domains.Base)
		switch fact {
		case "appsDomain":
			return "apps." + zone, true
		case "apiUrl":
			return "https://api." + zone + ":6443", true
		case "releaseVersion":
			return cluster.Release.Version, true
		case "releaseChannel":
			version := strings.Split(cluster.Release.Version, ".")
			if len(version) < 2 {
				return "", false
			}
			return cmp.Or(cluster.Release.Channel, "stable-"+strings.Join(version[:2], ".")), true
		}
	}
	return "", false
}

// Admission already validated the producer type and target. Resolve only
// static exports here. A step output requires a durable producer receipt.
func ResolveInput(b *blueprint.Admission, run api.Run, name string) (any, string, error) {
	for range len(b.Runs) + 1 {
		in := run.Binding.Inputs
		if in == nil {
			return nil, "", nil
		}
		from, ok := in.From[name]
		if !ok {
			return in.Values[name], in.Secrets[name], nil
		}
		id := api.BindingGoal{BindingRef: from.BindingRef, TargetKind: run.Target.Kind, TargetName: run.Target.Metadata.Name}
		run, ok = b.Runs[id.ID()]
		if !ok {
			return nil, "", PendingInput
		}
		name = ""
		for _, capability := range run.Package.Delivers {
			for _, output := range capability.Outputs {
				if output.Name != from.OutputRef {
					continue
				}
				if output.Value != nil {
					return *output.Value, "", nil
				}
				name = output.InputRef
			}
		}
		if name == "" {
			return nil, "", PendingInput
		}
	}
	return nil, "", errors.New("cyclic input reference")
}

// Identity services expose discovery facts only. Client configuration and
// trust material travel through the declaring client's separate inputs.
func IdentityFacts(o api.Object) map[string]any {
	facts := map[string]any{"name": o.Metadata.Name}
	switch s := o.Spec.(type) {
	case *api.LDAPServerSpec:
		facts["urls"] = slices.Clone(s.URLs)
		if s.ActiveDirectory != nil {
			facts["realm"] = s.ActiveDirectory.Realm
		}
	case *api.OIDCProviderSpec:
		facts["issuerURL"] = s.IssuerURL
	default:
		return nil
	}
	return facts
}
