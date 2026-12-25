package handover

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"go.yaml.in/yaml/v3"
)

// Careful gives the runs whose applications never change or delete anything by themselves: the one that installs a Git
// server on this cluster, and all that it needs there (ENGINE-74). needs gives what a unit waits for.
func Careful(model *input.Model, cluster *input.Object, needs func(id string) []string) map[string]bool {
	on, found := map[string]bool{}, map[string]bool{}
	var open []string
	for _, run := range model.RunsOn(cluster) {
		on[run.ID()] = true
		for _, server := range model.Objects("GitServer") {
			if server.Text("spec.addonBindingRef") == run.Binding.Name {
				open = append(open, run.ID())
			}
		}
	}
	for len(open) > 0 {
		id := open[0]
		open = open[1:]
		if on[id] && !found[id] {
			found[id] = true
			open = append(open, needs(id)...)
		}
	}
	return found
}

// Applications gives those of the runs of one cluster (ENGINE-61). files is the branch of the engine repository: an
// engine file that is there is taken as it is. objects gives what a step applied. The result has only plain values, for a
// request.
func Applications(runs []*addon.Run, careful map[string]bool, files fs.FS, objects func(*addon.Run, *definition.Step) (any, error)) ([]any, error) {
	all := []map[string]any{}
	for _, run := range runs {
		for _, s := range run.InGit() {
			one := map[string]any{"name": run.Application(s.Name), "repository": run.Git.Name, "path": run.Path(s),
				"selfHeal": run.Git.Get("spec.sync.selfHeal") != false && !careful[run.ID()],
				"prune":    run.Git.Get("spec.sync.prune") == true && !careful[run.ID()]}
			if namespace := run.Git.Text("spec.access.namespaces[0]"); namespace != "" {
				one["namespace"] = namespace
			}
			switch content, err := engineFile(files, EngineFile(run, s)); {
			case err == nil:
				one["file"] = content
			case !errors.Is(err, fs.ErrNotExist):
				return nil, err
			}
			if s.K8s.Source != "repository" {
				applied, err := objects(run, s)
				if err != nil {
					return nil, err
				}
				one["objects"] = applied
			} else if existing := run.Binding.Get("spec.gitOps.existing"); existing != nil {
				one["existing"] = existing
			}
			all = append(all, one)
		}
	}
	return plain(all)
}

// Added gives the applications of a cluster that only Git has (ENGINE-78), in the order of their names: each file of its
// folder in the engine repository that is not the engine file of a run, also of one that is handed over already.
func Added(model *input.Model, cluster *input.Object, files fs.FS) ([]any, error) {
	ofRuns := map[string]bool{}
	for _, one := range model.RunsOn(cluster) {
		run := addon.New(model, one, files, func(string) map[string]any { return nil })
		for _, s := range run.InGit() {
			ofRuns[EngineFile(run, s)] = true
		}
	}
	folder := "clusters/" + cluster.Name + "/"
	entries, err := fs.ReadDir(files, strings.TrimSuffix(folder, "/"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	all := []map[string]any{}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok || entry.IsDir() || ofRuns[folder+entry.Name()] {
			continue
		}
		content, err := engineFile(files, folder+entry.Name())
		if err != nil {
			return nil, err
		}
		all = append(all, map[string]any{"name": name, "file": content})
	}
	slices.SortFunc(all, func(a, b map[string]any) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
	return plain(all)
}

// engineFile reads an engine file, which holds exactly one YAML document, and this is a mapping.
func engineFile(files fs.FS, name string) (map[string]any, error) {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return nil, err
	}
	var content map[string]any
	documents := yaml.NewDecoder(bytes.NewReader(data))
	err = documents.Decode(&content)
	if err == nil {
		_, err = json.Marshal(content) // a key that is no text
	}
	if err != nil || content == nil || !errors.Is(documents.Decode(new(any)), io.EOF) {
		e := fail.New("engine.invalid", "The engine file must hold exactly one YAML document, which is a mapping.")
		e.File = name
		return nil, e
	}
	return content, nil
}

// plain gives the values as a request holds them.
func plain(all []map[string]any) ([]any, error) {
	data, err := json.Marshal(all)
	if err != nil {
		return nil, err
	}
	decoded, err := definition.Decode(data)
	list, _ := decoded.([]any)
	return list, err
}

// EngineFile gives the path of the engine file of a step, in the engine repository.
func EngineFile(run *addon.Run, s *definition.Step) string {
	return "clusters/" + run.Target.Name + "/" + run.Application(s.Name) + ".yaml"
}
