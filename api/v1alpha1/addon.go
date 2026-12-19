package v1alpha1

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// AddonSpec is a package descriptor. The selected package gives dynamic
// binding inputs their types and defines which inputs may reach Git.
type AddonSpec struct {
	Version              string                `json:"version"`
	Description          string                `json:"description,omitempty"`
	Target               AddonTarget           `json:"target"`
	SupportsDirect       *bool                 `json:"supportsDirect,omitempty"`
	ExternalRequirements []ExternalRequirement `json:"externalRequirements,omitzero"`
	Repeatable           *bool                 `json:"repeatable,omitempty"`
	Inputs               *AddonInputs          `json:"inputs,omitempty"`
	Requires             []Requirement         `json:"requires,omitzero"`
	Flow                 []Step                `json:"flow"`
	Delivers             []Capability          `json:"delivers,omitzero"`
}
type AddonTarget struct {
	HubRole string `json:"hubRole,omitempty" enum:"active,passive"`
	Kind    Kind   `json:"kind" enum:"OpenShiftCluster,CephCluster,Machine,Fleet"`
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
	Type string `json:"type" enum:"string,integer,boolean,list,object,addressRanges,addressPools,networkAttachments"`
}
type ObjectInput struct {
	InputDefinition
	Kind Kind `json:"kind" enum:"OpenShiftCluster,CephCluster,Machine,CephPool,CephFilesystem,CephObjectGateway,CephObjectBucket,LDAPServer,OIDCProvider"`
}
type SecretInput struct {
	InputDefinition
	OnMissing string   `json:"onMissing,omitempty" enum:"fail,skip,prompt"`
	Parts     []string `json:"parts,omitzero"`
	Type      string   `json:"type" enum:"token,usernamePassword,caBundle,tlsCertificate,sshKeyPair,dockerConfigJson,opaque"`
}

// SecretPolicy distinguishes a binding omission from an absent stored value.
// Omission of the policy never weakens an existing Secret reference.
func (a AddonSpec) SecretPolicy(name string) string {
	if a.Inputs != nil {
		for _, in := range a.Inputs.Secrets {
			if in.Name == name {
				return in.OnMissing
			}
		}
	}
	return ""
}

type ExternalRequirement struct {
	Name     string `json:"name"`
	InputRef string `json:"inputRef"`
	Check    string `json:"check" enum:"dnsTLS,postgresql,redis,s3"`
}
type Requirement struct {
	Capability string `json:"capability"`
	OnInput    string `json:"onInput,omitempty"`
	OnFleet    string `json:"onFleet,omitempty" enum:"activeHub,members"`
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
	Reverts      string          `json:"reverts,omitempty"`
	Hosts        []HostGroup     `json:"hosts,omitzero"`
	Target       *PlaybookTarget `json:"target,omitempty"`
	Values       []string        `json:"values,omitzero"`
	Objects      []string        `json:"objects,omitzero"`
	Secrets      []string        `json:"secrets,omitzero"`
	Outputs      []StepOutput    `json:"outputs,omitzero"`
	Trust        *StepTrust      `json:"trust,omitempty"`
}

// A set inputRef adds a trust effect (PACKAGES-58); it never grants consent.
type StepTrust struct {
	Action   string   `json:"action"`
	InputRef string   `json:"inputRef"`
	Shows    []string `json:"shows,omitzero"`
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
	Name     string   `json:"name"`
	Type     string   `json:"type" enum:"string,integer,boolean,list,object,addressRanges,token,usernamePassword,caBundle,tlsCertificate,sshKeyPair,dockerConfigJson,opaque"`
	Parts    []string `json:"parts,omitzero"`
	ExpiryOf string   `json:"expiryOf,omitempty"`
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
	access := a.Target != nil && a.Target.Access != nil && *a.Target.Access
	if a.VendorScript != "" && !access {
		return errors.New("vendor script requires target access")
	}
	if a.Reverts != "" && (a.Undo == "" || !access) {
		return errors.New("reverts requires an undo and target access")
	}
	if t := a.Trust; t != nil && (!validName(t.Action) || t.InputRef == "" || slices.Contains(t.Shows, t.InputRef)) {
		return errors.New("trust requires an action label and an input that shows is not repeating")
	}
	for _, h := range a.Hosts {
		if !exactlyOne(h.InputRef != "", h.Target != nil) || h.Target != nil && !*h.Target || h.Count != nil && *h.Count < 1 {
			return errors.New("invalid playbook host selection")
		}
	}
	return nil
}

func (a AddonSpec) validate() error {
	if a.Target.HubRole != "" && a.Target.Kind != ClusterRefKind {
		return errors.New("hubRole requires an OpenShiftCluster target")
	}
	if a.Version == "" || len(a.Flow) == 0 {
		return errors.New("expected a package version and nonempty flow")
	}
	kubernetes := slices.Contains(kubernetesTargetKinds, a.Target.Kind)
	capabilities := map[string]bool{}
	for _, c := range a.Delivers {
		if c.Capability == "" || capabilities[c.Capability] {
			return errors.New("capabilities must be nonempty and unique")
		}
		capabilities[c.Capability] = true
		if !kubernetes && len(c.Ready) > 0 {
			return errors.New("capability checks need a Kubernetes target")
		}
	}
	seen := map[string]bool{}
	repository := false
	engine := capabilities["gitOpsEngine"]
	packaged := false
	for i, s := range a.Flow {
		if seen[s.Name] {
			return errors.New("duplicate step name")
		}
		seen[s.Name] = true
		if s.Ansible != nil && s.Ansible.Reverts != "" {
			if i == 0 || a.Flow[i-1].Name != s.Ansible.Reverts || a.Flow[i-1].K8s == nil || a.Flow[i-1].K8s.Source == "repository" || a.Flow[i-1].K8s.ApplyBy == "bootwright" {
				return errors.New("reverts must name the package k8s step right before it")
			}
		}
		if !kubernetes && (s.Ansible == nil || len(s.Ready)+len(s.Failed) > 0) || a.Target.Kind == Fleet && s.K8s == nil {
			return errors.New("step incompatible with target kind")
		}
		if s.Ansible != nil && s.Ansible.Target != nil && s.Ansible.Target.Access != nil && *s.Ansible.Target.Access && !a.Target.Kind.IsKubernetes() {
			return errors.New("cluster access requires an OpenShift target")
		}
		if k := s.K8s; k != nil {
			if (k.ApplyBy == "bootwright") != engine || engine && k.Source == "repository" {
				return errors.New("only engine steps require direct application")
			}
			if k.Source == "repository" {
				if repository {
					return errors.New("duplicate repository source")
				}
				repository = true
			} else {
				packaged = true
			}
		}
	}
	if a.SupportsDirect != nil && *a.SupportsDirect && (!a.Target.Kind.IsKubernetes() || !packaged || repository || engine || capabilities["gitServer"]) {
		return errors.New("supportsDirect requires ordinary package-sourced cluster steps")
	}
	_, err := a.exports()
	return err
}

// PACKAGES-5 permits a playbook to reuse a plain value. Remember any
// Git consumer because such an input cannot be exported to other packages.
type addonInput struct {
	group       string
	objectKind  Kind
	typ         string
	parts       []string
	optional    bool
	destination string
}

type addonInputIndex map[string]addonInput

func (index addonInputIndex) use(names []string, group, destination string) error {
	for _, name := range names {
		input := index[name]
		if input.group != group {
			return errors.New("undeclared input or wrong input group")
		}
		if input.destination != "gitOps" {
			input.destination = destination
		}
		index[name] = input
	}
	return nil
}

func optionalInput(def InputDefinition) bool { return def.Required != nil && !*def.Required }

func (a AddonSpec) declaredInputs() addonInputIndex {
	inputs := addonInputIndex{}
	if in := a.Inputs; in != nil {
		for _, v := range in.Values {
			inputs[v.Name] = addonInput{group: "values", typ: v.Type, optional: optionalInput(v.InputDefinition)}
		}
		for _, v := range in.Secrets {
			inputs[v.Name] = addonInput{group: "secrets", typ: v.Type, parts: v.Parts, optional: optionalInput(v.InputDefinition)}
		}
		for _, v := range in.Objects {
			inputs[v.Name] = addonInput{group: "objects", objectKind: v.Kind, optional: optionalInput(v.InputDefinition)}
		}
	}
	return inputs
}

func (a AddonSpec) validateMissingPolicy(in SecretInput) error {
	switch in.OnMissing {
	case "", "fail":
		return nil
	case "skip":
		if !optionalInput(in.InputDefinition) {
			return errors.New("skip requires an optional input")
		}
	case "prompt":
		if a.Target.Kind != Machine || in.Type != "usernamePassword" && in.Type != "token" || !validName(in.Name) {
			return errors.New("prompt requires a named Machine usernamePassword or token login")
		}
	default:
		return errors.New("expected fail, skip or prompt")
	}
	used := false
	for _, step := range a.Flow {
		if step.K8s != nil && slices.Contains(step.K8s.Secrets, in.Name) {
			return errors.New("only playbooks can omit stored credentials")
		}
		for _, place := range step.PlaceSecrets {
			if place.InputRef == in.Name {
				return errors.New("placed credentials need a stored value")
			}
		}
		if play := step.Ansible; play != nil && slices.Contains(play.Secrets, in.Name) {
			used = true
			if in.OnMissing == "prompt" && (len(play.Hosts) != 1 || play.Hosts[0].Target == nil || !*play.Hosts[0].Target || play.VendorScript != "" || len(play.Outputs) != 0) {
				return errors.New("prompt requires a target-only playbook without outputs or vendor scripts")
			}
		}
	}
	for _, capability := range a.Delivers {
		for _, out := range capability.Outputs {
			if out.InputRef == in.Name {
				return errors.New("exported credentials need a stored value")
			}
		}
	}
	if !used {
		return errors.New("expected a playbook consumer")
	}
	return nil
}

func (a AddonSpec) exports() (addonInputIndex, error) {
	inputs := a.declaredInputs()
	if in := a.Inputs; in != nil {
		for _, s := range in.Secrets {
			if err := a.validateMissingPolicy(s); err != nil {
				return nil, fmt.Errorf("spec.inputs.secrets %q onMissing: %w", s.Name, err)
			}
			if err := (SecretSpec{Type: s.Type, Parts: s.Parts}).validate(); err != nil {
				return nil, err
			}
		}
		if _, empty := inputs[""]; empty || len(inputs) != len(in.Values)+len(in.Secrets)+len(in.Objects) {
			return nil, errors.New("input names must be nonempty and unique across groups")
		}
	}
	for _, r := range a.Requires {
		if r.OnFleet != "" && (a.Target.Kind != Fleet || r.OnInput != "") {
			return nil, errors.New("onFleet requires a Fleet target and excludes onInput")
		}
		if r.OnInput != "" && inputs[r.OnInput].group != "objects" {
			return nil, errors.New("onInput must name an object input")
		}
	}

	services := map[string]bool{}
	for _, r := range a.ExternalRequirements {
		in := inputs[r.InputRef]
		if !validName(r.Name) || services[r.Name] || in.typ != "string" || in.optional {
			return nil, errors.New("external requirements need distinct names and required string inputs")
		}
		services[r.Name] = true
	}
	outputs := map[OutputRef]addonInput{}
	for i, s := range a.Flow {
		if err := s.validateReferences(a.Target.Kind, inputs, outputs); err != nil {
			return nil, fmt.Errorf("flow[%d]: %w", i, err)
		}
	}
	exports := addonInputIndex{}
	for i, c := range a.Delivers {
		if err := c.validateOutputs(inputs, outputs, exports); err != nil {
			return nil, fmt.Errorf("delivers[%d]: %w", i, err)
		}
	}
	return exports, nil
}

func (s Step) validateReferences(target Kind, inputs addonInputIndex, outputs map[OutputRef]addonInput) error {
	if k := s.K8s; k != nil {
		destination := "gitOps"
		if k.ApplyBy == "bootwright" {
			destination = "bootwright"
		}
		if err := inputs.use(k.Values, "values", destination); err != nil {
			return err
		}
		for _, a := range s.Approve {
			e := a.Expect
			for _, name := range []string{e.StartingCSV, e.CatalogSource, e.CatalogImage, e.Channel} {
				if name != "" && inputs[name].typ != "string" {
					return errors.New("approval requires string inputs")
				}
			}
		}
		if len(k.Secrets) > 0 && k.ApplyBy != "bootwright" {
			return errors.New("k8s.secrets is restricted to controller-only engine trust")
		}
		if err := inputs.use(k.Secrets, "secrets", "bootwright"); err != nil {
			return err
		}
		for _, name := range k.Secrets {
			if inputs[name].typ != "caBundle" {
				return errors.New("k8s.secrets requires caBundle inputs")
			}
		}
		return nil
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
		if t := p.Trust; t != nil {
			for _, name := range append([]string{t.InputRef}, t.Shows...) {
				if !slices.Contains(p.Values, name) {
					return errors.New("trust must name value inputs of its own step")
				}
			}
			if in := inputs[t.InputRef]; !in.optional || in.typ != "string" && in.typ != "boolean" || len(t.Shows) != len(slices.Compact(slices.Sorted(slices.Values(t.Shows)))) {
				return errors.New("trust inputRef must be an optional string or boolean input and shows distinct")
			}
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
			if o.ExpiryOf != "" && (o.Type != "string" || !slices.Contains(p.Secrets, o.ExpiryOf)) {
				return errors.New("expiryOf must name a Secret input of this step")
			}
			if err := (SecretSpec{Type: o.Type, Parts: o.Parts}).validate(); err != nil {
				return err
			}
			group := "secrets"
			switch o.Type {
			case "string", "integer", "boolean", "list", "object", "addressRanges":
				group = "values"
			}
			outputs[ref] = addonInput{group: group, typ: o.Type, parts: o.Parts}
		}
	}
	for _, p := range s.PlaceSecrets {
		source := inputs[p.InputRef]
		if p.FromStep != nil {
			source = outputs[*p.FromStep]
			if source.group != "secrets" {
				return errors.New("placement requires a secret output of an earlier step")
			}
		} else if err := inputs.use([]string{p.InputRef}, "secrets", "bootwright"); err != nil {
			return err
		}
		if p.Key != "" && !(source.typ == "token" || source.typ == "caBundle" || source.typ == "dockerConfigJson" || source.typ == "opaque" && len(source.parts) == 1) {
			return errors.New("key requires a single-part Secret")
		}
	}
	return nil
}

func (c Capability) validateOutputs(inputs addonInputIndex, outputs map[OutputRef]addonInput, exports addonInputIndex) error {
	names := map[string]string{}
	for _, out := range c.Outputs {
		if !exactlyOne(out.Value != nil, out.InputRef != "", out.FromStep != nil) {
			return errors.New("expected exactly one capability output source")
		}
		if _, ok := exports[out.Name]; ok || out.Name == "" {
			return errors.New("capability output names must be nonempty and unique across the package")
		}
		source := addonInput{group: "values", typ: "string"}
		switch {
		case out.InputRef != "":
			in, ok := inputs[out.InputRef]
			if !ok || in.destination == "gitOps" || in.group == "objects" {
				return errors.New("capability output requires a declared value or Secret input outside Git")
			}
			source = in
		case out.FromStep != nil:
			in, ok := outputs[*out.FromStep]
			if !ok {
				return errors.New("capability output names an unknown step output")
			}
			source = in
		}
		names[out.Name] = source.typ
		exports[out.Name] = source
	}
	switch c.Capability {
	case "gitServer":
		if host := inputs["host"]; host.group != "values" || host.typ != "string" || host.optional {
			return errors.New("gitServer requires a host string input")
		}
		if names["trustBundle"] != "caBundle" || inputs["trustBundle"].typ != "caBundle" || inputs["trustBundle"].optional || !slices.ContainsFunc(c.Outputs, func(o CapabilityOutput) bool { return o.Name == "trustBundle" && o.InputRef == "trustBundle" }) {
			return errors.New("gitServer requires the trustBundle CA output")
		}
	case "gitOpsEngine":
		if names["namespace"] != "string" {
			return errors.New("gitOpsEngine requires a string namespace output")
		}
	}
	return nil
}

// CheckOutput checks a consumer input against the typed export of a resolved
// producer. Its private step outputs are never available through this API.
func (a AddonSpec) CheckOutput(input string, producer AddonSpec, output string) error {
	exports, err := producer.exports()
	if err != nil {
		return err
	}
	from, ok := exports[output]
	to := a.declaredInputs()[input]
	if !ok || from.group != to.group || from.typ != to.typ || !slices.Equal(slices.Sorted(slices.Values(from.parts)), slices.Sorted(slices.Values(to.parts))) {
		return errors.New("missing output or incompatible input type or Secret parts")
	}
	return nil
}

// CheckBinding checks one target's effective inputs after applying overrides.
// The caller resolves the package name, referenced objects and producer runs.
func (a AddonSpec) CheckBinding(b AddonBindingSpec) error {
	if err := a.checkPlacement(b); err != nil {
		return err
	}
	var problems []error
	a.checkInputs(b, func(_, _ string, err error) { problems = append(problems, err) })
	return errors.Join(problems...)
}

func (a AddonSpec) checkPlacement(b AddonBindingSpec) error {
	if err := b.validate(); err != nil {
		return err
	}
	if b.Targets.Kind != a.Target.Kind || b.Addon.Version != a.Version {
		return errors.New("binding target or version does not match package")
	}
	ordinary, repository := false, false
	for _, step := range a.Flow {
		if k := step.K8s; k != nil && k.ApplyBy != "bootwright" {
			ordinary = true
			repository = repository || k.Source == "repository"
		}
	}
	if ordinary != (b.Direct != nil || b.GitOps != nil) || b.Direct != nil && (a.SupportsDirect == nil || !*a.SupportsDirect) {
		return errors.New("delivery choice does not match package")
	}
	if repository != (b.GitOps != nil && b.GitOps.Path != "") {
		return errors.New("gitOps.path is required exactly for repository steps")
	}

	return nil
}

// ValidCatalogImage checks the same digest pin in binding values and Git renders.
func ValidCatalogImage(ref string) bool {
	return strings.Contains(ref, "@sha256:") && validateImageReference(ref) == nil
}

func (a AddonSpec) checkInputs(b AddonBindingSpec, report func(group, name string, err error)) {
	a.validateInputs(b, true, report)
}

// Declarations can be partial. A target run must be complete after overlays.
func (a AddonSpec) validateInputs(b AddonBindingSpec, complete bool, report func(group, name string, err error)) {
	var effective BindingInputs
	if b.Inputs != nil {
		effective = *b.Inputs
	}
	if err := effective.validate(); err != nil {
		report("", "", err)
		return
	}
	inputs := a.declaredInputs()
	for _, step := range a.Flow {
		for _, approval := range step.Approve {
			name := approval.Expect.CatalogImage
			if image, ok := effective.Values[name].(string); name != "" && ok && !ValidCatalogImage(image) {
				report("values", name, errors.New("catalog image requires a registry, repository and SHA-256 digest"))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(effective.Values)) {
		in := inputs[name]
		if in.group != "values" || !in.accepts(effective.Values[name]) {
			report("values", name, errors.New("undeclared or mistyped value input"))
		}
		delete(inputs, name)
	}
	for _, name := range slices.Sorted(maps.Keys(effective.Objects)) {
		if inputs[name].group != "objects" {
			report("objects", name, errors.New("undeclared or mistyped object input"))
		}
		delete(inputs, name)
	}
	for _, name := range slices.Sorted(maps.Keys(effective.Secrets)) {
		if inputs[name].group != "secrets" {
			report("secrets", name, errors.New("undeclared or mistyped Secret input"))
		}
		delete(inputs, name)
	}
	for _, name := range slices.Sorted(maps.Keys(effective.From)) {
		if policy := a.SecretPolicy(name); policy == "prompt" || policy == "skip" {
			report("from", name, errors.New("onMissing requires a direct Secret reference"))
		}
		if group := inputs[name].group; group != "values" && group != "secrets" {
			report("from", name, errors.New("a producer can supply only a declared value or Secret"))
		}
		delete(inputs, name)
	}
	if !complete {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		if !inputs[name].optional || a.SecretPolicy(name) == "fail" {
			report("", "", fmt.Errorf("missing required input %q", name))
		}
	}
	services := maps.Clone(b.ExternalServices)
	for _, r := range a.ExternalRequirements {
		if _, supplied := effective.From[r.InputRef]; supplied {
			continue
		}
		if _, ok := services[r.Name]; !ok {
			report("", "", fmt.Errorf("missing external service %q", r.Name))
		}
		delete(services, r.Name)
	}
	if len(services) > 0 {
		report("", "", errors.New("unexpected external service"))
	}
}

func (in addonInput) accepts(v any) bool {
	switch value := v.(type) {
	case string:
		return in.typ == "string"
	case int, int64, uint64:
		return in.typ == "integer"
	case bool:
		return in.typ == "boolean"
	case map[string]any:
		return in.typ == "object"
	case []any:
		if in.typ != "addressRanges" {
			return in.typ == "list" || (in.typ == "networkAttachments" || in.typ == "addressPools") && len(value) > 0
		}
		for _, item := range value {
			if _, ok := item.(string); !ok {
				return false
			}
		}
		return len(value) > 0
	}
	return false
}
