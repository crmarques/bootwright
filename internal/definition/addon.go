package definition

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Addon is content for a cluster, or work on a machine.
type Addon struct {
	Name     string    `json:"-"`
	Own      bool      `json:"-"` // of the operator, not of the build
	Files    fs.FS     `json:"-"` // its folder
	Problems fail.List `json:"-"` // what is wrong with an own one: the other fields can then be empty

	Groups map[string]string `json:"-"` // that of each input: `values`, `objects` or `secrets`

	Description string `json:"description"`
	Target      struct {
		Kind      string `json:"kind"`
		Extension string `json:"extension"`
	} `json:"target"`
	Inputs struct {
		Values  []*ValueInput  `json:"values"`
		Objects []*ObjectInput `json:"objects"`
		Secrets []*SecretInput `json:"secrets"`
	} `json:"inputs"`
	Requires   []string     `json:"requires"`
	Repeatable bool         `json:"repeatable"`
	Flow       []*Step      `json:"flow"`
	Delivers   []Capability `json:"delivers"`
}

// ValueInput is a plain value that a binding gives.
type ValueInput struct {
	Name        string  `json:"name"`
	Type        string  `json:"type"` // `string`, `integer`, `boolean`, `object` or `list`
	Default     any     `json:"-"`
	Schema      *Schema `json:"-"` // of its type, with `schema` of the add-on
	Required    bool    `json:"required"`
	Description string  `json:"description"`
}

// ObjectInput is the name of an object that a binding gives.
type ObjectInput struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Extension string   `json:"extension"`
	Requires  []string `json:"requires"` // capabilities on the object
	Required  bool     `json:"required"`
}

// SecretInput is the name of a Secret that a binding gives.
type SecretInput struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Parts     []string `json:"parts"`
	Authority bool     `json:"authority"`
	Required  bool     `json:"required"`
}

// Step is one step of an add-on. Exactly one of K8s, Program and Secrets is set.
type Step struct {
	Name    string         `json:"name"`
	K8s     *K8sStep       `json:"k8s"`
	Program *ProgramStep   `json:"program"`
	Secrets []PlacedSecret `json:"secrets"`
	Ready   []Ready        `json:"ready"`
	Timeout string         `json:"timeout"`
}

// K8sStep applies the folder `k8s/<step>/`.
type K8sStep struct {
	Values       []string   `json:"values"`
	Facts        []string   `json:"facts"`
	PlacesRootOf string     `json:"placesRootOf"` // an object input
	Source       string     `json:"source"`       // `package` or `repository`
	KeepOutOfGit bool       `json:"keepOutOfGit"`
	CABundles    []string   `json:"caBundles"`
	Existing     []Existing `json:"existing"`
}

// Existing is an object that something else than Bootwright makes: an earlier step of the run, or the cluster.
type Existing struct {
	Resource
	FromRun bool `json:"fromRun"`
}

// ProgramStep runs a program on the controller.
type ProgramStep struct {
	Path      string         `json:"path"`
	Extension string         `json:"extension"`
	Config    map[string]any `json:"config"`
	Outputs   []StepOutput   `json:"outputs"`
}

// StepOutput is a value that a program gives. Its type is `value` or that of a Secret.
type StepOutput struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Parts []string `json:"parts"`
}

// PlacedSecret is a Kubernetes Secret with the value of an input or of an earlier step. NameFrom is the input that gives
// its name instead of Name.
type PlacedSecret struct {
	Input     string `json:"input"`
	Step      string `json:"step"`
	Output    string `json:"output"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	NameFrom  string `json:"nameFrom"`
	Key       string `json:"key"`
}

// Resource names an object in a cluster.
type Resource struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace"`
	Name       string `json:"name"`
}

// Ready is one check on the live cluster. Exactly one field is set.
type Ready struct {
	Condition *struct {
		Resource
		Type   string `json:"type"`
		Status string `json:"status"`
	} `json:"condition"`
	Field *struct {
		Resource
		Path      string   `json:"path"`
		Values    []string `json:"values"`
		ValueFrom string   `json:"valueFrom"`
	} `json:"field"`
	Exists *Resource `json:"exists"`
}

// Capability is what an add-on gives when its flow is done.
type Capability struct {
	Capability string   `json:"capability"`
	Outputs    []Output `json:"outputs"`
}

// Output is a value for `inputs.from` of other bindings: a fixed one, an input, or the output of a step.
type Output struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Input  string `json:"input"`
	Step   string `json:"step"`
	Output string `json:"output"`
}

// Output gives an output of any capability, with its type and parts as a program step would declare them.
func (a *Addon) Output(name string) (StepOutput, bool) {
	for _, c := range a.Delivers {
		for _, o := range c.Outputs {
			if o.Name != name {
				continue
			}
			if o.Step != "" {
				from, ok := a.stepOutput(o.Step, o.Output)
				return StepOutput{name, from.Type, from.Parts}, ok
			}
			for _, s := range a.Inputs.Secrets {
				if s.Name == o.Input {
					return StepOutput{name, s.Type, s.Parts}, true
				}
			}
			return StepOutput{Name: name, Type: "value"}, true
		}
	}
	return StepOutput{}, false
}

func (a *Addon) stepOutput(step, output string) (StepOutput, bool) {
	for _, s := range a.Flow {
		if s.Name == step && s.Program != nil {
			for _, o := range s.Program.Outputs {
				if o.Name == output {
					return o, true
				}
			}
		}
	}
	return StepOutput{}, false
}

// Provides says whether the add-on delivers a capability with these outputs.
func (a *Addon) Provides(capability string, outputs ...string) bool {
	return slices.ContainsFunc(a.Delivers, func(c Capability) bool {
		return c.Capability == capability && !slices.ContainsFunc(outputs, func(name string) bool {
			return !slices.ContainsFunc(c.Outputs, func(o Output) bool { return o.Name == name })
		})
	})
}

// GoesToGit says whether a step has content that Git gets at the hand-over.
func (a *Addon) GoesToGit() bool {
	return slices.ContainsFunc(a.Flow, func(s *Step) bool { return s.K8s != nil && !s.K8s.KeepOutOfGit })
}

func (l *loader) addons(own fs.FS) {
	load := func(files fs.FS, isOwn bool) {
		if files == nil {
			return
		}
		entries, _ := fs.ReadDir(files, "addons")
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			before := l.problems
			l.problems = nil
			a := l.addon(files, entry.Name())
			a.Own = isOwn
			if isOwn && l.set.Addons[a.Name] != nil {
				l.wrong(place{file: "addons/" + a.Name}, "Bootwright has an add-on with this name: give yours another one")
			}
			for _, p := range l.problems {
				p.Code = "addons.invalid"
			}
			if l.set.Addons[a.Name] = a; isOwn {
				a.Problems, l.problems = l.problems, nil
			}
			l.problems = append(before, l.problems...)
		}
	}
	load(l.build, false)
	load(own, true)
}

// Label is the form of a DNS label: the name of an object, and of a step.
var Label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// addon reads one add-on and checks what ADDONS-21 lists.
func (l *loader) addon(files fs.FS, name string) *Addon {
	a := &Addon{Name: name}
	folder := "addons/" + name
	a.Files, _ = fs.Sub(files, folder)
	whole := place{file: folder}
	_ = fs.WalkDir(files, folder, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			l.wrong(place{file: file}, "this cannot be read")
		} else if entry.Type()&fs.ModeSymlink != 0 {
			l.wrong(place{file: file}, "an add-on cannot hold a symbolic link")
		}
		return nil
	})
	if !isFile(a.Files, "README.md") {
		l.wrong(whole, "the add-on has no `README.md`")
	}
	d := l.definition(files, folder+"/addon.yaml", "Addon", name)
	if d == nil {
		return a
	}
	d.decode(a)
	a.Groups = map[string]string{}
	v := addonCheck{l, d, a}
	v.check()
	return a
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}

type addonCheck struct {
	*loader
	*document
	addon *Addon
}

func (v *addonCheck) say(at, format string, args ...any) {
	v.wrong(v.place("spec."+at), format, args...)
}

// known checks that names are inputs of a group.
func (v *addonCheck) known(at, group string, names ...string) {
	for _, name := range names {
		if v.addon.Groups[name] != group {
			v.say(at, "`%s` is no input of `inputs.%s`", name, group)
		}
	}
}

func (v *addonCheck) check() {
	a := v.addon
	v.kind("target", a.Target.Kind, a.Target.Extension)
	declare := func(group, name string) {
		switch at := "inputs." + group; {
		case name == "target":
			v.say(at, "no input can have the name `target`")
		case a.Groups[name] != "":
			v.say(at, "the input `%s` is also in `inputs.%s`", name, a.Groups[name])
		default:
			a.Groups[name] = group
		}
	}
	for i, input := range a.Inputs.Values {
		declare("values", input.Name)
		v.value(yamltext.Item("inputs.values", i), input)
	}
	for i, input := range a.Inputs.Objects {
		declare("objects", input.Name)
		at := yamltext.Item("inputs.objects", i)
		v.kind(at, input.Kind, input.Extension)
		if input.Requires != nil && input.Kind != "KubernetesCluster" && input.Kind != "ClusterGroup" {
			v.say(at+".requires", "only a `KubernetesCluster` or a `ClusterGroup` gets add-ons that deliver a capability")
		}
	}
	for i, input := range a.Inputs.Secrets {
		declare("secrets", input.Name)
		if (input.Type == "opaque") != (input.Parts != nil) {
			v.say(yamltext.Item("inputs.secrets", i), "`parts` belongs to the type `opaque`, and is required there")
		}
		if input.Authority && input.Type != "tlsCertificate" {
			v.say(yamltext.Item("inputs.secrets", i)+".authority", "it belongs to the type `tlsCertificate`")
		}
	}
	for i, step := range a.Flow {
		v.step(yamltext.Item("flow", i), i, step)
	}
	for i, c := range a.Delivers {
		for j, o := range c.Outputs {
			at := yamltext.Item(yamltext.Item("delivers", i)+".outputs", j)
			switch {
			case o.Value != "" && o.Input+o.Step+o.Output == "":
			case o.Input != "" && o.Value+o.Step+o.Output == "":
				if a.Groups[o.Input] == "" || a.Groups[o.Input] == "objects" {
					v.say(at, "`%s` is no input for a value or a Secret", o.Input)
				}
			case o.Step != "" && o.Output != "" && o.Value+o.Input == "":
				v.output(at, len(a.Flow), o.Step, o.Output)
			default:
				v.say(at, "one of these is required: `value`, `input`, `step` and `output`")
			}
		}
	}
}

func (v *addonCheck) kind(at, kind, extension string) {
	k := v.set.Kinds[kind]
	if k == nil || k.Location != "input" {
		v.say(at+".kind", "`%s` is no kind of the input files", kind)
	}
	if extension != "" && v.set.Extensions[extension] == nil {
		v.say(at+".extension", "there is no extension `%s`", extension)
	}
}

func (v *addonCheck) value(at string, input *ValueInput) {
	input.Schema = &Schema{Type: input.Type, Description: input.Description}
	if input.Type == "list" {
		input.Schema.Type = "array"
	}
	node := v.from.Find(at)
	if schema := node.Field("schema"); schema != nil {
		before := len(v.problems)
		if s := v.compile(v.at.file, "spec."+at+".schema", schema); s != nil {
			if s.Type != input.Schema.Type {
				v.say(at+".schema", "the `type` of the schema must be `%s`", input.Schema.Type)
			}
			if len(v.problems) == before {
				v.schema(s, nil, scope{fixed: true, input: true})
			}
			input.Schema = s
		}
	}
	if fixed := node.Field("default"); fixed != nil {
		input.Default = fixed.Value()
		for _, p := range input.Schema.Check("default", input.Default) {
			v.say(yamltext.Key(at, "default"), "%s", p.Message)
		}
		names := false
		input.Schema.Walk("default", input.Default, func(s Spot) { names = names || s.Schema.Ref != "" || s.Schema.AddressRange != "" })
		if names {
			v.say(yamltext.Key(at, "default"), "a `default` cannot name an object or a range of addresses (DEFINITIONS-39)")
		}
	}
}

func (v *addonCheck) output(at string, before int, step, output string) {
	n := slices.IndexFunc(v.addon.Flow, func(s *Step) bool { return s.Name == step })
	if n < 0 || n >= before {
		v.say(at, "`%s` is no earlier step", step)
	} else if _, ok := v.addon.stepOutput(step, output); !ok {
		v.say(at, "the step `%s` has no output `%s`", step, output)
	}
}

func (v *addonCheck) step(at string, n int, step *Step) {
	a := v.addon
	if !Label.MatchString(step.Name) {
		v.say(at+".name", "the name must have lower-case letters, digits and `-`, with a letter or digit at both ends")
	}
	if a.Target.Kind != "KubernetesCluster" && step.Program == nil {
		v.say(at, "a target that is no `KubernetesCluster` can only have `program` steps")
	}
	for i, r := range step.Ready {
		if r.Field != nil && r.Field.ValueFrom != "" {
			v.known(yamltext.Item(at+".ready", i), "values", r.Field.ValueFrom)
		}
	}
	for i, s := range step.Secrets {
		at := yamltext.Item(at+".secrets", i)
		if s.Input != "" {
			v.known(at, "secrets", s.Input)
		} else {
			v.output(at, n, s.Step, s.Output)
		}
		if s.NameFrom != "" {
			v.known(at, "values", s.NameFrom)
		}
		for _, input := range a.Inputs.Values {
			if input.Name == s.NameFrom && (input.Type != "string" || !input.Required && input.Default == nil) {
				v.say(at, "`nameFrom` needs an input of the type `string` that is required or has a default")
			}
		}
	}
	if p := step.Program; p != nil {
		files := a.Files
		if p.Extension != "" {
			files = nil
			if v.set.Extensions[p.Extension] != nil {
				files, _ = fs.Sub(v.build, "extensions/"+p.Extension)
			}
		}
		if files == nil || !fs.ValidPath(p.Path) || !isFile(files, path.Join("programs", p.Path)) {
			v.say(at+".program", "there is no file `programs/%s`", p.Path)
		}
		for i, o := range p.Outputs {
			if (o.Type == "opaque") != (o.Parts != nil) {
				v.say(yamltext.Item(at+".program.outputs", i), "`parts` belongs to the type `opaque`, and is required there")
			}
		}
	}
	if step.K8s != nil {
		v.k8s(at+".k8s", step)
		if n == 0 && slices.ContainsFunc(step.K8s.Existing, func(one Existing) bool { return one.FromRun }) {
			v.say(at+".k8s.existing", "`fromRun` makes no sense in the first step, because no earlier one can have made the object")
		}
	}
}

func (v *addonCheck) k8s(at string, step *Step) {
	a, k := v.addon, step.K8s
	v.known(at+".values", "values", k.Values...)
	v.known(at+".caBundles", "secrets", k.CABundles...)
	for _, input := range a.Inputs.Secrets {
		if slices.Contains(k.CABundles, input.Name) && input.Type != "caBundle" {
			v.say(at+".caBundles", "`%s` is not of the type `caBundle`", input.Name)
		}
	}
	for _, fact := range k.Facts {
		if !v.fact(a.Target.Kind, fact) {
			v.say(at+".facts", "`%s` is no fact of a `%s`", fact, a.Target.Kind)
		}
	}
	if k.KeepOutOfGit && !a.Provides("gitOpsEngine") {
		v.say(at+".keepOutOfGit", "only an add-on that delivers `gitOpsEngine` can keep content out of Git")
	}
	if k.CABundles != nil && !k.KeepOutOfGit {
		v.say(at+".caBundles", "certificates can only be in content with `keepOutOfGit: true`")
	}
	if k.Source == "repository" {
		if len(a.Flow) > 1 {
			v.say(at+".source", "a step with content of the operator must be the only one")
		}
		return
	}
	folder := "k8s/" + step.Name
	chart, component := isFile(a.Files, folder+"/Chart.yaml"), isFile(a.Files, folder+"/kustomization.yaml")
	if chart == component {
		v.say(at, "the folder `%s/` must hold either a `Chart.yaml` or a `kustomization.yaml`", folder)
	}
	if k.PlacesRootOf != "" {
		if !slices.ContainsFunc(a.Inputs.Objects, func(in *ObjectInput) bool {
			return in.Name == k.PlacesRootOf && in.Kind == "ClusterGroup" && in.Required
		}) {
			v.say(at+".placesRootOf", "`%s` is no required input of the kind `ClusterGroup`", k.PlacesRootOf)
		}
		if slices.ContainsFunc(a.Flow, func(other *Step) bool { return other != step && other.K8s != nil && other.K8s.PlacesRootOf != "" }) {
			v.say(at+".placesRootOf", "only one step of an add-on can place the root of a group")
		}
	}
	if chart || !component {
		return
	}
	if k.PlacesRootOf != "" {
		v.say(at+".placesRootOf", "a Kustomize step cannot place the root of a group: use a chart")
	}
	data, _ := fs.ReadFile(a.Files, folder+"/kustomization.yaml")
	docs, err := yamltext.Parse(v.at.file[:strings.LastIndexByte(v.at.file, '/')+1]+folder+"/kustomization.yaml", data)
	if err != nil {
		v.problems = append(v.problems, fail.All(err)...)
	} else if len(docs) != 1 || docs[0].Root.Find("kind") == nil || docs[0].Root.Find("kind").Scalar != "Component" {
		v.say(at, "`%s/kustomization.yaml` must have `kind: Component`", folder)
	}
	for _, input := range a.Inputs.Values {
		if !slices.Contains(k.Values, input.Name) {
			continue
		}
		if input.Type == "object" || input.Type == "list" {
			v.say(at+".values", "a Kustomize step cannot take `%s`, which is of the type `%s`: use a chart", input.Name, input.Type)
		}
		if !input.Required && input.Default == nil {
			v.say(at+".values", "a Kustomize step cannot take `%s`, which can be absent: make it required or give a default", input.Name)
		}
	}
}

// fact says whether objects of a kind have a fact, by the kind or by one of the extensions.
func (l *loader) fact(kind, name string) bool {
	if k := l.set.Kinds[kind]; k != nil && slices.ContainsFunc(k.Facts, func(f Fact) bool { return f.Name == name }) {
		return true
	}
	for _, e := range l.set.Extensions {
		for _, i := range e.Implementations {
			if slices.ContainsFunc(i.Facts, func(f Fact) bool { return f.Kind == kind && f.Name == name }) {
				return true
			}
		}
	}
	return false
}
