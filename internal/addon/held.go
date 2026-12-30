package addon

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strconv"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// Held is what the folder of a step in Git has for its run, as people left it there. A name that is not there is missing
// in its map.
type Held struct {
	Step   *definition.Step
	File   string         // with the values, in the input repository
	Values map[string]any // by input; a text has the type of the input when it says such a value
	Facts  map[string]any // of the target
	Err    error          // why nothing can be read. It names the file, and nothing that it holds
}

// Held reads back what generate wrote for each step that takes a value or a fact and has a folder of its own in Git. For one
// that the input lacks, the folder of the branch counts, when the caller knows this one.
func (r *Run) Held(branch fs.FS) []Held {
	var all []Held
	for _, s := range r.InGit() {
		if len(s.K8s.Values)+len(s.K8s.Facts) == 0 { // as the content of the operator, which has no such folder
			continue
		}
		for _, files := range []fs.FS{r.Repository, branch} {
			if files == nil {
				continue
			}
			if there, _ := fs.ReadDir(files, r.Path(s)); len(there) > 0 {
				all = append(all, r.held(s, files))
				break
			}
		}
	}
	return all
}

// Found gives what the folders have for a value input, with its defaults. Two steps with the same value give one.
func Found(all []Held, in *definition.ValueInput) (values []any) {
	for _, h := range all {
		if value, there := h.Values[in.Name]; there {
			value = in.Schema.Complete(value)
			if !slices.ContainsFunc(values, func(other any) bool { return reflect.DeepEqual(in.Schema.Canonical(other), in.Schema.Canonical(value)) }) {
				values = append(values, value)
			}
		}
	}
	return values
}

func (r *Run) held(s *definition.Step, files fs.FS) Held {
	h := Held{Step: s, Values: map[string]any{}, Facts: map[string]any{}}
	read := func(name string) []*yamltext.Document {
		name = r.Path(s) + "/" + name
		h.File = "gitops-repos/" + r.Git.Name + "/" + name
		data, err := fs.ReadFile(files, name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		var docs []*yamltext.Document
		if err == nil {
			docs, err = yamltext.Parse(h.File, data)
		}
		h.Err = err
		return docs
	}
	var values, facts *yamltext.Node
	main := read("Chart.yaml")
	if h.Err != nil {
		return h
	}
	isChart := main != nil
	if isChart {
		key := alias(main, s)
		for _, doc := range read("values.yaml") {
			if n := doc.Root.Field(key); n != nil {
				values, facts = n, n.Field("target")
			}
		}
	} else {
		for _, doc := range read("inputs.yaml") {
			if text(doc.Root, "kind") == "ConfigMap" && text(doc.Root, "metadata.name") == "inputs" {
				values = doc.Root.Field("data")
				facts = values
			}
		}
	}
	for _, name := range s.K8s.Values {
		i := slices.IndexFunc(r.Addon.Inputs.Values, func(in *definition.ValueInput) bool { return in.Name == name })
		if value := typed(field(values, name), r.Addon.Inputs.Values[i].Type, isChart); value != nil {
			h.Values[name] = value
		}
	}
	for _, name := range s.K8s.Facts {
		if value := typed(field(facts, name), "", isChart); value != nil {
			h.Facts[name] = value
		}
	}
	return h
}

// alias gives the key under which the main chart of a step gives values to the common one.
func alias(main []*yamltext.Document, s *definition.Step) string {
	for _, doc := range main {
		if all := doc.Root.Field("dependencies"); all != nil {
			for _, d := range all.Items {
				if text(d, "repository") == local(s) {
					return cmp.Or(text(d, "alias"), text(d, "name"))
				}
			}
		}
	}
	return ""
}

func field(n *yamltext.Node, name string) *yamltext.Node {
	if n == nil {
		return nil
	}
	return n.Field(name)
}

func text(n *yamltext.Node, path string) string {
	if n = n.Find(path); n == nil {
		return ""
	}
	return n.Raw()
}

// typed gives the value of a node. Everything in a ConfigMap is a text. In the values of a chart, a number and its text
// are mixed up easily, and a template writes the same for both: `4.21` is "4.21", and `4.20` is "4.2". What is no value of
// the type stays as it is.
func typed(n *yamltext.Node, kind string, isChart bool) any {
	if n == nil {
		return nil
	}
	value := n.Value()
	if value == nil || n.Kind != yamltext.Scalar {
		return value
	}
	number, err := strconv.ParseInt(n.Raw(), 10, 64)
	_, isInteger := value.(int64)
	_, isFloat := value.(float64)
	switch {
	case kind == "integer":
		if err == nil {
			return number
		}
	case kind == "boolean":
		if raw := n.Raw(); !isChart && (raw == "true" || raw == "false") {
			return raw == "true"
		}
	case !isChart, kind == "string" && isInteger:
		return n.Raw()
	case kind == "string" && isFloat:
		return fmt.Sprint(value) // as Helm does
	}
	return value
}
