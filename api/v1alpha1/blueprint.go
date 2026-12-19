package v1alpha1

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DecodeBlueprint consumes the files of one selected tree. The caller supplies
// regular file contents, after rejecting links. It never contacts Git or a host.
// This builds typed inputs, not a deployment plan or a proof of availability.
func DecodeBlueprint(files map[string][]byte) ([]Object, error) {
	return decodeTree(files, nil)
}

// FieldOrigin points to an authored value, a null that suppressed inheritance,
// or the exact Environment field that supplied it.
type FieldOrigin struct {
	File       string
	Line       int
	Column     int
	Path       string
	Inherited  bool
	Suppressed bool
}

// ResolvedBlueprint retains input and provenance separately from values.
// The typed objects include Environment defaults, not operational defaults.
type ResolvedBlueprint struct {
	Objects []Object
	sources map[string][]byte
	files   map[string]string
	origins map[string]map[string]FieldOrigin
}

// File returns the original input path for an admitted object identity.
func (b *ResolvedBlueprint) File(identity string) string { return b.files[identity] }

// Source returns an independent copy for a source-preserving edit.
func (b *ResolvedBlueprint) Source(file string) []byte { return bytes.Clone(b.sources[file]) }

// Origin takes a Kind/name identity and a spec path. Lists use zero-based
// indices. Map keys use quoted subscripts. An absent field has no origin.
func (b *ResolvedBlueprint) Origin(identity, path string) (FieldOrigin, bool) {
	o, ok := b.origins[identity][path]
	return o, ok
}

// ResolveBlueprint performs the same checks as DecodeBlueprint and keeps
// the original files for edits and inherited-field diagnostics.
func ResolveBlueprint(files map[string][]byte) (*ResolvedBlueprint, error) {
	b := &ResolvedBlueprint{files: map[string]string{}, sources: map[string][]byte{}, origins: map[string]map[string]FieldOrigin{}}
	objects, err := decodeTree(files, b)
	if err != nil {
		return nil, err
	}
	b.Objects = objects
	return b, nil
}

func decodeTree(files map[string][]byte, b *ResolvedBlueprint) ([]Object, error) {
	var docs []document
	var problems []error
	var environment *document
	for _, file := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasSuffix(file, ".yaml") && !strings.HasSuffix(file, ".yml") {
			continue
		}
		if b != nil {
			b.sources[file] = bytes.Clone(files[file])
		}
		parsed, err := parse(files[file])
		if err != nil {
			problems = append(problems, atFile(file, err))
			continue
		}
		for _, doc := range parsed {
			doc.file = file
			if doc.Kind.Location() != Input {
				problems = append(problems, atFile(file, fmt.Errorf("kind belongs in %s", doc.Kind.Location())))
				continue
			}
			if doc.Kind == Environment {
				if environment != nil {
					problems = append(problems, atFile(file, fmt.Errorf("multiple environments, first declared in %s", environment.file)))
					continue
				}
				environment = &doc
			}
			docs = append(docs, doc)
		}
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	if environment == nil {
		return nil, errors.New("blueprint requires one Environment")
	}
	slices.SortFunc(docs, func(a, b document) int { return strings.Compare(a.Identity(), b.Identity()) })
	return materialize(docs, environment, b)
}

func materialize(docs []document, environment *document, b *ResolvedBlueprint) ([]Object, error) {
	var defaults *yaml.Node
	var envFile string
	if environment != nil {
		defaults = member(environment.spec, "defaults")
		envFile = environment.file
		if err := checkDefaults(defaults); err != nil {
			return nil, atDeclaration(envFile, environment.Identity(), err)
		}
	}
	var problems []error
	seen := make(map[string]string, len(docs))
	for _, doc := range docs {
		key := doc.Identity()
		if doc.Kind.IsCluster() {
			key = "cluster/" + doc.Metadata.Name
		}
		if old, ok := seen[key]; ok {
			if doc.file == "" {
				return nil, errors.New("duplicate document identity")
			}
			problems = append(problems, atFile(doc.file, fmt.Errorf("duplicate object or cluster name, first declared in %s", old)))
			continue
		}
		seen[key] = doc.file
	}
	out := make([]Object, 0, len(docs))
	for _, doc := range docs {
		r := reader{kind: doc.Kind, file: doc.file, environment: envFile}
		fallback := member(defaults, string(doc.Kind))
		if b != nil || fallback != nil {
			r.origins = map[string]FieldOrigin{}
			if b != nil {
				b.files[doc.Identity()] = doc.file
				b.origins[doc.Identity()] = r.origins
			}
		}
		obj, err := doc.typed(fallback, r)
		if err != nil {
			if doc.file != "" {
				problems = append(problems, atDeclaration(doc.file, doc.Identity(), err))
				continue
			}
			return nil, err
		}
		out = append(out, obj)
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return out, nil
}

func (doc document) typed(defaults *yaml.Node, r reader) (Object, error) {
	spec := reflect.New(documents[doc.Kind].spec)
	if doc.Kind == Environment && doc.file == "" {
		if err := checkDefaults(member(doc.spec, "defaults")); err != nil {
			return Object{}, err
		}
	}
	if err := r.readValue(doc.spec, defaults, spec.Elem(), "spec", false); err != nil {
		return Object{}, err
	}
	doc.Spec = spec.Interface()
	return doc.Object, nil
}

func checkDefaults(node *yaml.Node) error {
	if node == nil || node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return invalid(node, "spec.defaults", "expected a map")
	}
	for i := 0; i < len(node.Content); i += 2 {
		kind, n := Kind(node.Content[i].Value), node.Content[i+1]
		if kind == Environment || kind.Location() != Input {
			return invalid(n, "spec.defaults", "unsupported default kind")
		}
		value := reflect.New(documents[kind].spec).Elem()
		if err := (reader{}).readValue(n, nil, value, "spec.defaults."+string(kind), true); err != nil {
			return err
		}
	}
	return nil
}

// EditSource applies an edit to an isolated copy of an authored file.
// Re-admit the returned tree before using it. Every unedited byte, including
// comments and null suppressions, comes from the original input.
func (b *ResolvedBlueprint) EditSource(file string, edit func([]byte) ([]byte, error)) (map[string][]byte, error) {
	if _, ok := b.sources[file]; !ok || edit == nil {
		return nil, errors.New("expected an authored file and edit")
	}
	data, err := edit(b.Source(file))
	if err != nil {
		return nil, err
	}
	tree := make(map[string][]byte, len(b.sources))
	for name := range b.sources {
		tree[name] = b.Source(name)
	}
	tree[file] = bytes.Clone(data)
	return tree, nil
}

// Portable returns one envelope per original declaration with explicit nulls
// and omissions intact. Export the entire set, including the Environment.
// Comments stay in Source. Portable objects are for transport, not execution.
func (b *ResolvedBlueprint) Portable() ([]Object, error) {
	byID := map[string]Object{}
	for _, data := range b.sources {
		docs, err := parse(data)
		if err != nil {
			return nil, err
		}
		for _, doc := range docs {
			var fields map[string]any
			if err := doc.spec.Decode(&fields); err != nil {
				return nil, err
			}
			doc.Spec = fields
			byID[doc.Identity()] = doc.Object
		}
	}
	result := make([]Object, 0, len(b.Objects))
	for _, o := range b.Objects {
		original, ok := byID[o.Identity()]
		if !ok {
			return nil, errors.New("missing authored document")
		}
		result = append(result, original)
	}
	return result, nil
}
