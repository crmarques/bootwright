package v1alpha1

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// AddonSpec is a package descriptor. The selected package gives dynamic
// binding inputs their types and defines which inputs may reach Git.
type AddonSpec struct {
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Target      AddonTarget   `json:"target"`
	Repeatable  *bool         `json:"repeatable,omitempty"`
	Inputs      *AddonInputs  `json:"inputs,omitempty"`
	Requires    []Requirement `json:"requires,omitzero"`
	Flow        []Step        `json:"flow"`
	Delivers    []Capability  `json:"delivers,omitzero"`
}
type AddonTarget struct {
	Kind Kind `json:"kind" enum:"OpenShiftCluster,CephCluster,Machine,Fleet"`
}
type AddonInputs struct {
	Values  []ValueInput  `json:"values,omitzero"`
	Objects []ObjectInput `json:"objects,omitzero"`
	Secrets []SecretInput `json:"secrets,omitzero"`
}
type InputDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    *bool  `json:"required,omitempty"`
}
type ValueInput struct {
	InputDefinition
	Type string `json:"type" enum:"string,integer,boolean,list,object,addressRanges"`
}
type ObjectInput struct {
	InputDefinition
	Kind Kind `json:"kind" enum:"OpenShiftCluster,CephCluster,Machine,CephPool,CephFilesystem"`
}
type SecretInput struct {
	InputDefinition
	Type string `json:"type" enum:"token,usernamePassword,caBundle,tlsCertificate,sshKeyPair,dockerConfigJson,opaque"`
}
type Requirement struct {
	Capability string `json:"capability"`
	OnInput    string `json:"onInput,omitempty"`
}
type Step struct {
	Name         string          `json:"name"`
	Timeout      string          `json:"timeout,omitempty"`
	K8s          *KubernetesStep `json:"k8s,omitempty"`
	Ansible      *AnsibleStep    `json:"ansible,omitempty"`
	PlaceSecrets []PlacedSecret  `json:"placeSecrets,omitzero"`
	Approve      []Approval      `json:"approve,omitzero"`
	Ready        []Check         `json:"ready,omitzero"`
	Failed       []FailureCheck  `json:"failed,omitzero"`
}

type KubernetesStep struct {
	Source  string       `json:"source,omitempty" enum:"package,repository"`
	Path    string       `json:"path,omitempty"`
	Values  []string     `json:"values,omitzero"`
	Secrets []string     `json:"secrets,omitzero"`
	Target  *TargetFacts `json:"target,omitempty"`
	ApplyBy string       `json:"applyBy,omitempty" enum:"gitOps,bootwright"`
	Sync    *StepSync    `json:"sync,omitempty"`
}
type TargetFacts struct {
	Facts []string `json:"facts,omitzero"`
}
type StepSync struct {
	SelfHeal        *bool `json:"selfHeal,omitempty"`
	Prune           *bool `json:"prune,omitempty"`
	ServerSideApply *bool `json:"serverSideApply,omitempty"`
}

type AnsibleStep struct {
	Playbook     string          `json:"playbook"`
	Observe      string          `json:"observe"`
	Retry        string          `json:"retry" enum:"safe,manual"`
	VendorScript string          `json:"vendorScript,omitempty"`
	Undo         string          `json:"undo,omitempty"`
	Hosts        []HostGroup     `json:"hosts,omitzero"`
	Target       *PlaybookTarget `json:"target,omitempty"`
	Values       []string        `json:"values,omitzero"`
	Objects      []string        `json:"objects,omitzero"`
	Secrets      []string        `json:"secrets,omitzero"`
	Outputs      []StepOutput    `json:"outputs,omitzero"`
}
type HostGroup struct {
	Group        string `json:"group"`
	InputRef     string `json:"inputRef,omitempty"`
	Target       *bool  `json:"target,omitempty"`
	CephadmLabel string `json:"cephadmLabel,omitempty"`
	Count        *int   `json:"count,omitempty"`
}
type PlaybookTarget struct {
	TargetFacts
	Access *bool `json:"access,omitempty"`
}
type StepOutput struct {
	Name     string `json:"name"`
	Secret   *bool  `json:"secret,omitempty"`
	ExpiryOf string `json:"expiryOf,omitempty"`
}
type OutputRef struct {
	StepRef   string `json:"stepRef"`
	OutputRef string `json:"outputRef"`
}
type PlacedSecret struct {
	InputRef  string     `json:"inputRef,omitempty"`
	FromStep  *OutputRef `json:"fromStep,omitempty"`
	Namespace string     `json:"namespace"`
	Name      string     `json:"name"`
	Key       string     `json:"key,omitempty"`
}
type Capability struct {
	Capability string             `json:"capability"`
	Ready      []Check            `json:"ready,omitzero"`
	Outputs    []CapabilityOutput `json:"outputs,omitzero"`
}
type CapabilityOutput struct {
	Name     string     `json:"name"`
	Value    *string    `json:"value,omitempty"`
	InputRef string     `json:"inputRef,omitempty"`
	FromStep *OutputRef `json:"fromStep,omitempty"`
}
type Approval struct {
	Namespace    string             `json:"namespace"`
	Subscription string             `json:"subscription"`
	Expect       SubscriptionInputs `json:"expect"`
}
type SubscriptionInputs struct {
	StartingCSV   string `json:"startingCSV"`
	CatalogSource string `json:"catalogSource,omitempty"`
	CatalogImage  string `json:"catalogImage,omitempty"`
	Channel       string `json:"channel,omitempty"`
}
type FailureCheck struct {
	Check
	For string `json:"for"`
}
type Check struct {
	Condition *ConditionCheck `json:"condition,omitempty"`
	Field     *FieldCheck     `json:"field,omitempty"`
	Exists    *ResourceCheck  `json:"exists,omitempty"`
}
type ResourceCheck struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Namespace  string            `json:"namespace,omitempty"`
	Name       string            `json:"name,omitempty"`
	Selector   *ResourceSelector `json:"selector,omitempty"`
}
type ResourceSelector struct {
	MatchLabels map[string]string `json:"matchLabels"`
}
type ConditionCheck struct {
	ResourceCheck
	Type   string `json:"type"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}
type FieldCheck struct {
	ResourceCheck
	Path      string   `json:"path"`
	Values    []string `json:"values,omitzero"`
	ValueFrom string   `json:"valueFrom,omitempty"`
}

func (c Check) validate() error {
	if !exactlyOne(c.Condition != nil, c.Field != nil, c.Exists != nil) {
		return errors.New("expected exactly one check")
	}
	if c.Field != nil {
		if !exactlyOne(c.Field.Values != nil, c.Field.ValueFrom != "") || c.Field.Values != nil && len(c.Field.Values) == 0 {
			return errors.New("expected field values or valueFrom")
		}
		return c.Field.ResourceCheck.validate()
	}
	return nil
}

func (c FailureCheck) validate() error {
	if !positiveDuration(c.For) {
		return errors.New("expected a positive check duration")
	}
	return c.Check.validate()
}
func (c ResourceCheck) validate() error {
	if !exactlyOne(c.Name != "", c.Selector != nil) || c.Selector != nil && len(c.Selector.MatchLabels) == 0 {
		return errors.New("expected a resource name or nonempty matchLabels")
	}
	return nil
}

func (s Step) validate() error {
	if !validName(s.Name) || s.Timeout != "" && !positiveDuration(s.Timeout) {
		return errors.New("invalid step name or timeout")
	}
	if !exactlyOne(s.K8s != nil, s.Ansible != nil, s.PlaceSecrets != nil) {
		return errors.New("expected exactly one step action")
	}
	if s.PlaceSecrets != nil && len(s.PlaceSecrets) == 0 {
		return errors.New("missing Secret placements")
	}
	for _, p := range s.PlaceSecrets {
		if !exactlyOne(p.InputRef != "", p.FromStep != nil) {
			return errors.New("expected one source for placed Secret")
		}
	}
	for _, a := range s.Approve {
		e := a.Expect
		if s.K8s == nil || e.StartingCSV == "" || !exactlyOne(e.CatalogSource != "", e.CatalogImage != "") {
			return errors.New("approval requires a Kubernetes step, starting CSV and one catalog input")
		}
		for _, name := range []string{e.StartingCSV, e.CatalogImage, e.CatalogSource, e.Channel} {
			if name != "" && !slices.Contains(s.K8s.Values, name) {
				return errors.New("approval must use value inputs of its own step")
			}
		}
	}
	if k := s.K8s; k != nil {
		if k.Source == "repository" {
			if k.Path != "" || k.Values != nil || k.Secrets != nil || k.Target != nil {
				return errors.New("repository step cannot supply package content")
			}
		} else if k.Path != "k8s/"+s.Name {
			return errors.New("expected k8s/<step>")
		}
	}
	return nil
}

func (a AnsibleStep) validate() error {
	for _, file := range []string{a.Playbook, a.Observe, a.Undo} {
		if file != "" && (!relativePath(file) || !strings.HasPrefix(file, "ansible/")) {
			return errors.New("playbook must be inside ansible/")
		}
	}
	if a.Playbook == "" || a.Observe == "" || a.Playbook == a.Observe {
		return errors.New("expected action and read-only observer paths")
	}
	if a.VendorScript != "" && (a.Target == nil || a.Target.Access == nil || !*a.Target.Access) {
		return errors.New("vendor script requires target access")
	}
	for _, h := range a.Hosts {
		if !exactlyOne(h.InputRef != "", h.Target != nil) || h.Target != nil && !*h.Target || h.Count != nil && *h.Count < 1 {
			return errors.New("invalid playbook host selection")
		}
	}
	return nil
}

func (a AddonSpec) validate() error {
	if a.Version == "" || len(a.Flow) == 0 {
		return errors.New("expected a package version and nonempty flow")
	}
	kubernetes := a.Target.Kind == OpenShiftCluster || a.Target.Kind == Fleet
	engine := false
	for _, c := range a.Delivers {
		if c.Capability == "gitOpsEngine" {
			engine = true
		}
		if !kubernetes && len(c.Ready) > 0 {
			return errors.New("capability checks need a Kubernetes target")
		}
	}
	seen := map[string]bool{}
	repository := false
	for _, s := range a.Flow {
		if seen[s.Name] {
			return errors.New("duplicate step name")
		}
		seen[s.Name] = true
		if !kubernetes && (s.Ansible == nil || len(s.Ready)+len(s.Failed) > 0) || a.Target.Kind == Fleet && s.K8s == nil {
			return errors.New("step incompatible with target kind")
		}
		if s.Ansible != nil && s.Ansible.Target != nil && s.Ansible.Target.Access != nil && *s.Ansible.Target.Access && a.Target.Kind != OpenShiftCluster {
			return errors.New("cluster access requires an OpenShift target")
		}
		if k := s.K8s; k != nil {
			if (k.ApplyBy == "bootwright") != engine {
				return errors.New("only engine steps require direct application")
			}
			if k.Source == "repository" {
				if repository {
					return errors.New("duplicate repository source")
				}
				repository = true
			}
		}
	}
	return a.validateReferences()
}

// PACKAGES-2 and PACKAGES-5 require each named input to have one group
// and one destination, even when several steps use it.
type addonInput struct {
	group       string
	objectKind  Kind
	secretType  string
	destination string
}

type addonInputIndex map[string]addonInput

func (index addonInputIndex) use(names []string, group, destination string) error {
	for _, name := range names {
		input := index[name]
		if input.group != group {
			return errors.New("undeclared input or wrong input group")
		}
		if input.destination != "" && input.destination != destination {
			return errors.New("an input cannot go to both Git and Bootwright")
		}
		input.destination = destination
		index[name] = input
	}
	return nil
}

func (a AddonSpec) validateReferences() error {
	inputs := addonInputIndex{}
	if in := a.Inputs; in != nil {
		for _, v := range in.Values {
			inputs[v.Name] = addonInput{group: "values"}
		}
		for _, v := range in.Secrets {
			inputs[v.Name] = addonInput{group: "secrets", secretType: v.Type}
		}
		for _, v := range in.Objects {
			inputs[v.Name] = addonInput{group: "objects", objectKind: v.Kind}
		}
		if _, empty := inputs[""]; empty || len(inputs) != len(in.Values)+len(in.Secrets)+len(in.Objects) {
			return errors.New("input names must be nonempty and unique across groups")
		}
	}
	for _, r := range a.Requires {
		if r.OnInput != "" && inputs[r.OnInput].group != "objects" {
			return errors.New("onInput must name an object input")
		}
	}

	// Only earlier secret outputs may be placed. A public output is
	// recorded as false and remains available to a capability.
	outputs := map[OutputRef]bool{}
	for i, s := range a.Flow {
		if err := s.validateReferences(a.Target.Kind, inputs, outputs); err != nil {
			return fmt.Errorf("flow[%d]: %w", i, err)
		}
	}
	for i, c := range a.Delivers {
		if err := c.validateOutputs(inputs, outputs); err != nil {
			return fmt.Errorf("delivers[%d]: %w", i, err)
		}
	}
	return nil
}

func (s Step) validateReferences(target Kind, inputs addonInputIndex, outputs map[OutputRef]bool) error {
	if k := s.K8s; k != nil {
		destination := "gitOps"
		if k.ApplyBy == "bootwright" {
			destination = "bootwright"
		}
		if err := inputs.use(k.Values, "values", destination); err != nil {
			return err
		}
		return inputs.use(k.Secrets, "secrets", destination)
	}
	if p := s.Ansible; p != nil {
		if err := inputs.use(p.Values, "values", "bootwright"); err != nil {
			return err
		}
		if err := inputs.use(p.Secrets, "secrets", "bootwright"); err != nil {
			return err
		}
		if err := inputs.use(p.Objects, "objects", "bootwright"); err != nil {
			return err
		}
		for _, h := range p.Hosts {
			kind := target
			if h.InputRef != "" {
				kind = inputs[h.InputRef].objectKind
			}
			if kind != CephCluster && (kind != Machine || h.CephadmLabel != "" || h.Count != nil) {
				return errors.New("host selection needs a Machine or CephCluster, with filters only for Ceph")
			}
		}
		for _, o := range p.Outputs {
			ref := OutputRef{StepRef: s.Name, OutputRef: o.Name}
			if _, ok := outputs[ref]; ok || o.Name == "" {
				return errors.New("step output names must be nonempty and unique")
			}
			if o.ExpiryOf != "" && !slices.Contains(p.Secrets, o.ExpiryOf) {
				return errors.New("expiryOf must name a Secret input of this step")
			}
			outputs[ref] = o.Secret != nil && *o.Secret
		}
	}
	for _, p := range s.PlaceSecrets {
		if p.FromStep != nil {
			if !outputs[*p.FromStep] {
				return errors.New("placement requires a secret output of an earlier step")
			}
		} else if err := inputs.use([]string{p.InputRef}, "secrets", "bootwright"); err != nil {
			return err
		}
	}
	return nil
}

func (c Capability) validateOutputs(inputs addonInputIndex, outputs map[OutputRef]bool) error {
	names := map[string]bool{}
	for _, out := range c.Outputs {
		if !exactlyOne(out.Value != nil, out.InputRef != "", out.FromStep != nil) {
			return errors.New("expected exactly one capability output source")
		}
		if out.Name == "" || names[out.Name] {
			return errors.New("capability output names must be nonempty and unique")
		}
		names[out.Name] = true
		if out.InputRef != "" {
			in, ok := inputs[out.InputRef]
			if !ok || in.destination == "gitOps" {
				return errors.New("capability output requires a declared input outside Git")
			}
		}
		if out.FromStep != nil {
			if _, ok := outputs[*out.FromStep]; !ok {
				return errors.New("capability output names an unknown step output")
			}
		}
		if c.Capability == "gitServer" && (out.Name == "writeCredentials" || out.Name == "readCredentials") {
			typ := inputs[out.InputRef].secretType
			if typ != "token" && typ != "usernamePassword" && (out.FromStep == nil || !outputs[*out.FromStep]) {
				return errors.New("Git credentials require a token, usernamePassword or secret step output")
			}
		}
	}
	switch c.Capability {
	case "gitServer":
		if !names["url"] || !names["writeCredentials"] || !names["readCredentials"] || !names["trustBundle"] {
			return errors.New("gitServer requires url, writeCredentials, readCredentials and trustBundle outputs")
		}
	case "gitOpsEngine":
		if !names["namespace"] {
			return errors.New("gitOpsEngine requires a namespace output")
		}
	}
	return nil
}
