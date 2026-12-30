package addon

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/yamlformat"
	"github.com/crmarques/bootwright/internal/yamltext"
	"go.yaml.in/yaml/v3"
)

type secrets = func(definition.PlacedSecret) (map[string][]byte, error)

// Files gives the source of a step in the form that Git gets, by path in the repository. What `gitops-repos/` has is
// taken as it is (ADDONS-24). Only a step with `caBundles` needs secret, and such a step never goes to Git.
func (r *Run) Files(s *definition.Step, secret secrets) (map[string][]byte, error) {
	files := map[string][]byte{}
	if ofOperator(s) {
		if err := copyFolder(files, r.Folder(), r.Repository, r.Folder()); err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fail.New("git.invalid", "There is no folder `gitops-repos/%s/%s/`.", r.Git.Name, r.Folder())
		}
		return files, nil
	}
	common, own := r.common(s), r.Path(s)
	if r.inGit(s) {
		if err := copyFolder(files, common, r.Repository, common); err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		if err := copyFolder(files, common, r.Addon.Files, "k8s/"+s.Name); err != nil {
			return nil, err
		}
	}
	shared := len(files)
	if r.inGit(s) {
		if err := copyFolder(files, own, r.Repository, own); err != nil {
			return nil, err
		}
	}
	if len(files) > shared {
		return files, nil
	}
	return files, r.generate(files, s, secret)
}

// copyFolder adds the files of a folder under another path. A folder that is missing has no files.
func copyFolder(into map[string][]byte, to string, from fs.FS, folder string) error {
	err := fs.WalkDir(from, folder, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		into[to+strings.TrimPrefix(name, folder)], err = fs.ReadFile(from, name)
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// The files for a Kustomize step, as specs/gitops/addons.md shows them.
const (
	kustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

%scomponents:
  - ../../../common/%s
`
	inputsHead = `apiVersion: v1
kind: ConfigMap
metadata:
  name: inputs

  annotations:
    config.kubernetes.io/local-config: "true"

`
)

// chart is a `Chart.yaml`.
type chart struct {
	APIVersion   string       `json:"apiVersion" yaml:"apiVersion"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Dependencies []dependency `json:"dependencies"`
}

type dependency struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Repository string `json:"repository"`
}

func local(s *definition.Step) string { return "file://../../../common/" + s.Name }

// generate writes the files of this cluster (ADDONS-23).
func (r *Run) generate(files map[string][]byte, s *definition.Step, secret secrets) error {
	own := r.Path(s) + "/"
	values, facts, texts := map[string]any{}, map[string]any{}, map[string]string{}
	for _, name := range s.K8s.Values {
		if value, ok := r.Values[name]; ok {
			values[name], texts[name] = value, yamltext.Text(value)
		}
	}
	for _, name := range s.K8s.Facts {
		if value, ok := r.Facts[name]; ok {
			facts[name], texts[name] = value, yamltext.Text(value)
		}
	}
	for _, name := range s.K8s.CABundles {
		if r.Inputs[name] == nil {
			continue
		}
		parts, err := secret(definition.PlacedSecret{Input: name})
		if err != nil {
			return err
		}
		texts[name+".ca.crt"] = string(parts["ca.crt"])
		values[name] = map[string]any{"ca.crt": string(parts["ca.crt"])}
	}
	source, isChart := files[r.common(s)+"/Chart.yaml"]
	if !isChart {
		resources := ""
		if len(texts) > 0 {
			data, err := yamlformat.Marshal(map[string]any{"data": texts})
			if err != nil {
				return err
			}
			files[own+"inputs.yaml"] = append([]byte(inputsHead), data...)
			resources = "resources:\n  - inputs.yaml\n\n"
		}
		files[own+"kustomization.yaml"] = fmt.Appendf(nil, kustomization, resources, s.Name)
		return nil
	}
	var from chart
	if err := yaml.Unmarshal(source, &from); err != nil || from.Name == "" || from.Version == "" {
		return wrong(s, "`Chart.yaml` has no `name` and `version`")
	}
	if len(facts) > 0 {
		values["target"] = facts
	}
	if s.K8s.PlacesRootOf != "" {
		values[s.K8s.PlacesRootOf] = r.Root
	}
	var err, err2 error
	files[own+"Chart.yaml"], err = yamlformat.Marshal(chart{"v2", s.Name, "0.0.0", []dependency{{from.Name, from.Version, local(s)}}})
	files[own+"values.yaml"], err2 = yamlformat.Marshal(map[string]any{from.Name: values})
	return errors.Join(err, err2)
}

// wrong is an error of rendering. It names the step.
func wrong(s *definition.Step, format string, args ...any) *fail.Error {
	return fail.New("addons.render", "The step `%s`: %s.", s.Name, fmt.Sprintf(format, args...))
}
