package delivery

import (
	"errors"
	"path"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

func repositoryContent(folder, name, cluster, step string, ref api.AddonRef, perCluster *bool) (Candidate, error) {
	c := Candidate{Path: folder, Renderer: "directory", Files: map[string][]byte{}}
	if perCluster == nil || !*perCluster {
		c.Files[path.Join(folder, ".gitkeep")] = []byte{}
		return c, nil
	}
	c.Renderer = "kustomize"
	c.Path = path.Join(folder, "clusters", cluster, step)
	meta := api.Object{APIVersion: api.APIVersion, Kind: api.AddonContent, Metadata: api.Metadata{Name: name}, Spec: &api.AddonContentSpec{Addon: ref, Steps: []api.ContentStep{{Name: step, Renderer: c.Renderer}}}}
	data, err := meta.YAML()
	if err != nil {
		return c, err
	}
	c.Files[path.Join(folder, "metadata.yaml")] = data
	type kustomization struct {
		APIVersion string   `json:"apiVersion"`
		Kind       string   `json:"kind"`
		Components []string `json:"components,omitempty"`
	}
	component, err := yamlformat.Marshal(kustomization{APIVersion: "kustomize.config.k8s.io/v1alpha1", Kind: "Component"})
	if err != nil {
		return c, err
	}
	c.Files[path.Join(folder, "common", step, "kustomization.yaml")] = component
	return c, c.write("kustomization.yaml", kustomization{APIVersion: "kustomize.config.k8s.io/v1beta1", Kind: "Kustomization", Components: []string{"../../../common/" + step}})
}

var missingContent = errors.New("git.invalid: recorded content missing from pinned repository")
var ambiguousContent = errors.New("git.invalid: ambiguous or conflicting step content")

// Layer indexes a single pinned Git tree. The caller transfers ownership
// of the tree and its bytes. Consumers treat file content as read-only.
type Layer struct {
	files map[string][]byte
	paths []string
}

func IndexLayer(files map[string][]byte) Layer {
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return Layer{files: files, paths: paths}
}

func (l Layer) Lookup(name string) ([]byte, bool) {
	data, found := l.files[name]
	return data, found
}

// Resolve uses whole folders from the pinned tree. A missing individual
// file in an existing folder is an operator edit. Only a new target may
// receive first values and it never replaces an existing common base.
func (c Candidate) Resolve(layer Layer, recorded bool) (Candidate, error) {
	out := Candidate{Path: c.Path, Renderer: c.Renderer, Files: map[string][]byte{}}
	if c.Path == "" {
		return out, ambiguousContent
	}
	copyFolder := func(dir string) (bool, error) {
		for ancestor := dir; ancestor != "." && ancestor != "/"; ancestor = path.Dir(ancestor) {
			if _, exists := layer.files[ancestor]; exists {
				return false, ambiguousContent
			}
		}
		prefix := dir + "/"
		start, _ := slices.BinarySearch(layer.paths, prefix)
		existing := false
		for _, file := range layer.paths[start:] {
			if !strings.HasPrefix(file, prefix) {
				break
			}
			existing = true
			out.Files[file] = layer.files[file]
		}
		if !existing {
			if recorded {
				return false, missingContent
			}
			for file, data := range c.Files {
				if strings.HasPrefix(file, prefix) {
					out.Files[file] = data
				}
			}
		}
		return existing, nil
	}
	var err error
	out.Existing, err = copyFolder(c.Path)
	if err != nil {
		return out, err
	}
	if c.Renderer == "directory" {
		hasChart := out.Files[path.Join(c.Path, "Chart.yaml")] != nil
		hasOverlay := out.Files[path.Join(c.Path, "kustomization.yaml")] != nil
		switch {
		case hasChart && hasOverlay:
			return out, ambiguousContent
		case hasChart:
			out.Renderer = "helm"
		case hasOverlay:
			out.Renderer = "kustomize"
		}
		return out, nil
	}
	folder := path.Dir(path.Dir(path.Dir(c.Path)))
	meta := path.Join(folder, "metadata.yaml")
	common := path.Join(folder, "common", path.Base(c.Path))
	hasCommon, err := copyFolder(common)
	if err != nil {
		return out, err
	}
	current, ok := layer.files[meta]
	if !ok {
		if recorded || out.Existing || hasCommon {
			return out, missingContent
		}
		out.Files[meta] = c.Files[meta]
	} else {
		authored, err := api.Decode(current)
		expected, parseErr := api.Decode(c.Files[meta])
		if err != nil || parseErr != nil || len(authored) != 1 || len(expected) != 1 || authored[0].Kind != api.AddonContent || authored[0].Metadata.Name != expected[0].Metadata.Name || !reflect.DeepEqual(authored[0].Spec, expected[0].Spec) {
			return out, ambiguousContent
		}
		out.Files[meta] = current
	}
	if len(c.fabricInputs) > 0 && out.Existing {
		key := path.Join(c.Path, "values.yaml")
		var want, got map[string]map[string]any
		if yaml.Unmarshal(c.Files[key], &want) != nil || yaml.Unmarshal(out.Files[key], &got) != nil || len(got) != 1 {
			return out, ambiguousContent
		}
		for _, name := range c.fabricInputs {
			if !reflect.DeepEqual(want[c.fabricChart][name], got[c.fabricChart][name]) {
				return out, errors.New("git.invalid: review the network inputs in the blueprint and pinned overlay together")
			}
		}
	}
	if c.memberChart != "" && out.Existing {
		var values map[string]struct {
			Target struct {
				Members []string `yaml:"members"`
			} `yaml:"target"`
		}
		if yaml.Unmarshal(out.Files[path.Join(c.Path, "values.yaml")], &values) != nil || len(values) != 1 || !slices.Equal(c.members, values[c.memberChart].Target.Members) {
			return out, errors.New("git.invalid: review the Fleet member list in the pinned Helm values before delivery")
		}
	}
	if out.Existing && !hasCommon {
		return out, missingContent
	}
	return out, nil
}
