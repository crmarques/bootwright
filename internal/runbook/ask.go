package runbook

import (
	"encoding/json"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

type in = map[string]any

// step is one instruction of a page.
type step struct {
	Title string            `json:"title"`
	About string            `json:"about"`
	Run   string            `json:"run"` // empty: work by hand
	Files map[string]string `json:"files"`
	Makes []string          `json:"makes"`
	Loses string            `json:"loses"`

	copies  map[string][]byte // files beside the page without a variable, for the same names below $FILES
	needs   []string          // the variables of its commands that must have a value
	inFiles []string          // those of its files
	unless  []string          // the times when a machine started: once one is known, the block does nothing (RUNBOOK-14)
	begun   string            // in the first block of a page: the variable that keeps its commit
}

// answer is what `runbook` of a module gives, besides the outputs.
type answer struct {
	Instructions []*step  `json:"instructions"`
	Programs     []string `json:"programs"`
	Variables    []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
		About string          `json:"about"`
	} `json:"variables"`
}

// ask lets the extension of an object describe one operation on this page. It gives the outputs of the operation, with
// variables.
func (p *page) ask(service string, o *input.Object, operation string, inputs in) in {
	outputs := p.describe(o, p.hand.Request(service, o, operation, inputs))
	if operation != "read" { // that one only looks
		p.hand.Give(service, o, outputs)
	}
	return outputs
}

// describe lets a module describe the operation of a call. After the first problem of the page, the outputs are made up:
// so each page behind it can still be looked at (RUNBOOK-6).
func (p *page) describe(about *input.Object, c *call.Call) in {
	operation, outputs := c.Operation, in(nil)
	if p.failed == nil {
		c.Operation = call.Operation{Name: "runbook", Outputs: []call.Output{{Name: "instructions"},
			{Name: "outputs", Optional: true}, {Name: "variables", Optional: true}, {Name: "programs", Optional: true}}}
		c.Limit = time.Minute
		p.cover(c)
		c.Inputs["real"] = p.real(in{"object": c.Object, "objects": c.Objects, "inputs": c.Inputs})
		c.Inputs["operation"], c.Inputs["prefix"] = operation.Name, p.prefix(c.Unit)
		result, err := p.call(c)
		if err == nil {
			outputs, err = p.take(about, c.Unit, operation, result.Outputs)
		}
		p.failed = err
	}
	if p.failed != nil {
		outputs = in{}
		for _, one := range operation.Outputs {
			v := variable{name: p.prefix(c.Unit) + "_" + upper(one.Name), of: c.Unit, file: one.Secret}
			p.declare(v)
			name := quoted(v.name)
			if outputs[one.Name] = name; !one.Secret {
				continue
			}
			parts := map[string]call.Private{}
			for part := range one.Parts {
				parts[part] = call.Private{Value: []byte(name)}
			}
			if len(parts) == 0 { // the names of its parts are free
				parts[""] = call.Private{Value: []byte(name)}
			}
			outputs[one.Name] = parts
		}
	}
	return outputs
}

// call runs a module. The other pages go on meanwhile.
func (p *page) call(c *call.Call) (*call.Result, error) {
	p.mu.Unlock()
	defer p.mu.Lock()
	return p.place.Run(p.ctx, c)
}

// cover puts variables in the place of all values in a call.
func (b *book) cover(c *call.Call) {
	objects := in{}
	for id, one := range c.Objects {
		objects[id] = b.shown(one.(in))
	}
	c.Object, c.Objects, c.Inputs = b.shown(c.Object.(in)), objects, paths(c.Inputs).(in)
	c.Record, _ = paths(c.Record).(in)
	for _, parts := range c.Secrets {
		for part, one := range parts {
			parts[part] = call.Private{Value: one.Value, Hide: call.Shown} // it is the name of a variable
		}
	}
}

// shown gives an object of a request with variables. The inputs of a binding, those of one target, have them already.
func (b *book) shown(given in) in {
	id := given["kind"].(string) + "/" + given["metadata"].(in)["name"].(string)
	spec := b.specs[id]
	if inputs := given["spec"].(in)["inputs"]; given["kind"] == "AddonBinding" {
		spec = maps.Clone(spec)
		spec["inputs"] = inputs
	}
	return in{"kind": given["kind"], "metadata": given["metadata"], "spec": spec, "facts": b.known(id, given["facts"].(in))}
}

// known gives the facts of an object with variables. Those that an operation gave have them already.
func (b *book) known(id string, given in) in {
	facts := in{}
	for name, value := range given {
		if of := b.facts[id]; reflect.DeepEqual(value, of.real[name]) {
			facts[name] = of.shown[name]
		} else {
			facts[name] = paths(value)
		}
	}
	return facts
}

// take adds the instructions of an answer to the page, and gives the outputs. A path stands for each secret one.
func (p *page) take(about *input.Object, unit string, operation call.Operation, given map[string]any) (in, error) {
	wrong := func(format string, args ...any) error {
		e := fail.New("calls.no-result", "`runbook` for `"+operation.Name+"`: "+format+".", args...)
		e.Object = unit
		return e
	}
	for _, problem := range p.Model.Definitions.Calls["Runbook"].Check("", given) {
		return nil, wrong("%s %s", problem.Path, problem.Message)
	}
	var a answer
	data, err := json.Marshal(given)
	if err == nil {
		err = json.Unmarshal(data, &a)
	}
	if err != nil {
		return nil, wrong("%v", err)
	}
	outputs, secret := in{}, map[string]bool{}                       // by variable: whether nobody may see it
	looks := operation.Name == "read" || operation.Name == "compare" // the block itself judges what it finds
	of, _ := given["outputs"].(in)
	for _, one := range operation.Outputs {
		value, ok := of[one.Name]
		switch {
		case !ok && (one.Optional || looks):
		case !ok:
			return nil, wrong("the output `%s` is missing", one.Name)
		case !one.Secret:
			outputs[one.Name] = value
		default:
			files, several := value.(in)
			if !several {
				files = in{"": value}
			}
			parts := map[string]call.Private{}
			for part, file := range files {
				text, _ := file.(string)
				found := inText.FindStringSubmatch(text)
				if found == nil || found[0] != text || !strings.HasSuffix(text, "_FILE}") {
					return nil, wrong("the secret output `%s` is no path such as `${NAME_FILE}`", one.Name)
				}
				if part == "" && len(one.Parts) == 1 {
					part = slices.Collect(maps.Keys(one.Parts))[0]
				}
				name := strings.TrimSuffix(found[1], "_FILE")
				secret[name], parts[part] = one.Parts[part] != call.Shown, call.Private{Value: []byte(quoted(name)), Hide: one.Parts[part]}
			}
			outputs[one.Name] = parts
		}
	}
	for _, v := range a.Variables {
		value, err := definition.Decode(v.Value)
		switch value.(type) {
		case string, int64, float64:
		default:
			return nil, wrong("the value of `%s` is no text and no number", v.Name)
		}
		if err != nil || !p.declare(variable{name: v.Name, of: unit, value: value, about: v.About}) {
			return nil, wrong("`%s` does not begin with `%s_`, or something else has this name", v.Name, p.prefix(unit))
		}
	}
	for _, s := range a.Instructions {
		if about != p.unit.Object { // a member of a cluster
			s.Title += " (" + about.Name + ")"
		}
		if err := p.put(s, unit, secret); err != nil {
			err.Message = "`runbook` for `" + operation.Name + "`: " + err.Message
			return nil, err
		}
	}
	for name := range secret {
		if v := p.all[name]; v == nil || !v.file {
			return nil, wrong("no instruction makes the secret `%s`", name)
		}
	}
	p.programs = append(p.programs, a.Programs...)
	return outputs, nil
}

var variableName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// declare notes a new variable of a unit, and says whether it may have this name.
func (b *book) declare(v variable) bool {
	if there := b.all[v.name]; there != nil {
		return there.of == v.of && there.value == v.value && there.file == v.file
	}
	b.all[v.name] = &v
	return strings.HasPrefix(v.name, b.prefix(v.of)+"_") && variableName.MatchString(v.name)
}

// put adds an instruction to the page. secret names the secret ones of what it makes.
func (p *page) put(s *step, unit string, secret map[string]bool) *fail.Error {
	known := maps.Clone(p.all)
	for _, name := range s.Makes {
		hidden, file := secret[name]
		if !p.declare(variable{name: name, of: unit, file: file, hidden: hidden}) {
			return p.wrong(unit, "calls.no-result", s, "makes `%s`, which does not begin with `%s_`, or something else has this name", name, p.prefix(unit))
		}
	}
	if err := p.uses(s, unit, known); err != nil {
		return err
	}
	p.steps = append(p.steps, s)
	return nil
}

func (b *book) wrong(unit, code string, s *step, format string, args ...any) *fail.Error {
	e := fail.New(code, "`%s` "+format+".", append([]any{s.Title}, args...)...)
	e.Object = unit
	return e
}

var (
	// A command in `$(...)` that prints a secret file, and where its text goes: into a variable or a builtin of the
	// shell, which no list of processes shows.
	readsFile = regexp.MustCompile(`\$\((?:\s*cat(?:\s+--)?\s*|\s*<\s*)"?\$\{?([A-Z][A-Z0-9_]*)_FILE\}?"?\s*\)`)
	staysHere = regexp.MustCompile(`(?:^|[;&|({]|\b(?:local|then|do|else|if))\s*(?:[A-Za-z_][A-Za-z0-9_]*\+?=\S*|(?:printf|echo|test|\[\[?)\s[^|;&]*)$`)
	isYAML    = regexp.MustCompile(`\.(?:json|ya?ml)$`)
)

// uses notes which variables an instruction needs, and refuses what no page may have. known are those that are there when
// it begins.
func (b *book) uses(s *step, unit string, known map[string]*variable) *fail.Error {
	use := func(name string, inFile bool) *fail.Error {
		base := b.secretOf(name)
		v, isPath := b.all[base], base != name
		switch {
		case v == nil:
			return b.wrong(unit, "calls.no-result", s, "uses the unknown variable `%s`", name)
		case inFile && slices.Contains(reserved, name):
			return b.wrong(unit, "calls.no-result", s, "has a file with `${%s}`. There, only a variable of the runbook has braces", name)
		case v.file && !isPath && !inFile: // RUNBOOK-12
			return b.wrong(unit, "runbook.unsafe", s, "has the secret `%s` in its commands. Only the file `$%s_FILE` has it", name, name)
		case inFile && known[v.name] == nil:
			return b.wrong(unit, "calls.no-result", s, "has a file with `%s`, which only this block makes", name)
		case inFile:
			s.inFiles = append(s.inFiles, name)
		case known[v.name] != nil && !slices.Contains(reserved, name) && !slices.Contains(s.needs, name):
			s.needs = append(s.needs, name)
		}
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		if name != path.Clean(name) || path.IsAbs(name) || strings.HasPrefix(name, "..") {
			return b.wrong(unit, "calls.no-result", s, "has a file with the name `%s`", name)
		}
		for _, found := range inText.FindAllStringSubmatch(s.Files[name], -1) {
			if err := use(found[1], true); err != nil {
				return err
			}
		}
		if isYAML.MatchString(name) {
			s.Files[name] = b.unquoted(s.Files[name])
		}
	}
	for _, found := range inShell.FindAllStringSubmatch(s.Run, -1) {
		if err := use(found[1], false); err != nil {
			return err
		}
	}
	for line := range strings.Lines(s.Run) {
		for _, at := range readsFile.FindAllStringSubmatchIndex(line, -1) {
			if v := b.all[line[at[2]:at[3]]]; v != nil && v.hidden && !staysHere.MatchString(line[:at[0]]) {
				return b.wrong(unit, "runbook.unsafe", s, "gives the secret `%s` to a program as an argument", v.name)
			}
		}
	}
	if strings.Contains(s.Run, "\t") {
		return b.wrong(unit, "calls.no-result", s, "has a tab, and a terminal takes it for a question")
	}
	slices.Sort(s.needs)
	return nil
}

// secrets gives the parts of a declared Secret, each with a variable of its own.
func (b *book) secret(o *input.Object) (keyring.Value, error) {
	spec, err := keyring.ParseSpec(o.Spec)
	if err != nil {
		return keyring.Value{}, err
	}
	value := keyring.Value{Type: spec.Type, Parts: map[string][]byte{}}
	parts := keyring.Ring{}.Missing("", spec)
	if spec.Type == "tlsCertificate" {
		parts = append(parts, authority) // the operator may have given it: nothing here knows that
	}
	for _, part := range parts {
		name := b.prefix(o.ID())
		if len(parts) > 1 {
			name += "_" + upper(part)
		}
		name = b.add(variable{name: name, of: o.ID(), file: true, hidden: value.IsSecret(part)})
		value.Parts[part] = []byte(quoted(name))
	}
	return value, nil
}

// authority is the only part of a Secret that can be absent.
const authority = "ca.crt"
