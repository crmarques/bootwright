package v1alpha1

import (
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
	var docs []document
	var environment *document
	for _, file := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasSuffix(file, ".yaml") && !strings.HasSuffix(file, ".yml") {
			continue
		}
		parsed, err := parse(files[file])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		for _, doc := range parsed {
			doc.file = file
			if doc.Kind.Location() != Input {
				return nil, fmt.Errorf("%s: kind belongs in %s", file, doc.Kind.Location())
			}
			if doc.Kind == Environment {
				if environment != nil {
					return nil, fmt.Errorf("%s and %s: multiple environments", environment.file, file)
				}
				environment = &doc
			}
			docs = append(docs, doc)
		}
	}
	if environment == nil {
		return nil, errors.New("blueprint requires one Environment")
	}
	slices.SortFunc(docs, func(a, b document) int { return strings.Compare(a.Identity(), b.Identity()) })
	return materialize(docs, member(environment.spec, "defaults"))
}

func materialize(docs []document, defaults *yaml.Node) ([]Object, error) {
	seen := make(map[string]string, len(docs))
	for _, doc := range docs {
		key := doc.Identity()
		if doc.Kind == OpenShiftCluster || doc.Kind == CephCluster {
			key = "cluster/" + doc.Metadata.Name
		}
		if old, ok := seen[key]; ok {
			if doc.file == "" {
				return nil, errors.New("duplicate document identity")
			}
			return nil, fmt.Errorf("%s and %s: duplicate object or cluster name", old, doc.file)
		}
		seen[key] = doc.file
	}
	out := make([]Object, 0, len(docs))
	for _, doc := range docs {
		obj, err := doc.typed(member(defaults, string(doc.Kind)))
		if err != nil {
			if doc.file != "" {
				return nil, fmt.Errorf("%s: %w", doc.file, err)
			}
			return nil, err
		}
		out = append(out, obj)
	}
	return out, nil
}

func (doc document) typed(defaults *yaml.Node) (Object, error) {
	spec := reflect.New(documents[doc.Kind].spec)
	if doc.Kind == Environment {
		if err := checkDefaults(member(doc.spec, "defaults")); err != nil {
			return Object{}, err
		}
	}
	if err := readValue(doc.spec, defaults, spec.Elem(), "spec", false); err != nil {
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
		if err := readValue(n, nil, value, "spec.defaults."+string(kind), true); err != nil {
			return err
		}
	}
	return nil
}
