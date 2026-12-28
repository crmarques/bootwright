package handover

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/addon"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"go.yaml.in/yaml/v3"
)

// Careful gives the runs whose applications never change or delete anything by themselves: each one that installs a Git
// server, and all that it needs on its cluster, or on a member of its group (ENGINE-74). needs gives what a unit waits for.
func Careful(model *input.Model, needs func(id string) []string) map[string]bool {
	all := map[string]bool{}
	for _, server := range model.Runs {
		if !slices.ContainsFunc(model.Objects("GitServer"), func(o *input.Object) bool { return o.Text("spec.addonBindingRef") == server.Binding.Name }) {
			continue
		}
		found := map[string]bool{}
		for open := []string{server.ID()}; len(open) > 0; open = open[1:] {
			beside := func(run *input.Run) bool {
				return run.ID() == open[0] && slices.ContainsFunc(server.Target.StandsFor(), run.On)
			}
			if !found[open[0]] && slices.ContainsFunc(model.Runs, beside) {
				found[open[0]] = true
				open = append(open, needs(open[0])...)
			}
		}
		maps.Copy(all, found)
	}
	return all
}

// Applications gives those of the runs that one engine takes over (ENGINE-61). files is the branch of the engine repository: an
// engine file that is there is taken as it is. objects gives what a step applied. The result has only plain values, for a
// request.
func Applications(runs []*addon.Run, careful map[string]bool, files fs.FS, objects func(*addon.Run, *definition.Step) (any, error)) ([]any, error) {
	all := []map[string]any{}
	for _, run := range runs {
		for _, s := range run.InGit() {
			one := map[string]any{"name": run.Application(s.Name), "repository": run.Git.Name, "path": run.Path(s),
				"selfHeal": run.Git.Get("spec.sync.selfHeal") != false && !careful[run.ID()],
				"prune":    run.Git.Get("spec.sync.prune") == true && !careful[run.ID()]}
			if run.Target.Kind.Name == "ClusterGroup" {
				one["group"] = run.Target.Name
			}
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

// Added gives the applications of an engine that only Git has (ENGINE-78), in the order of their names: each file in the
// folder of its cluster that is not the engine file of a run, also of one that is handed over already. The folder of a group
// with a workload belongs to the engine of the primary too. For every other member, those are in others: its engine only gets
// their repositories (GROUPS-9).
func Added(model *input.Model, cluster *input.Object, files fs.FS) (added, others []any, err error) {
	ofRuns, folders := map[string]string{}, []*input.Object{cluster} // the folder of an application by its name
	for _, one := range model.Runs {
		if !one.On(cluster) {
			continue
		}
		if !slices.Contains(folders, one.Target) {
			folders = append(folders, one.Target)
		}
		run := addon.New(model, one, files, func(string) map[string]any { return nil })
		for _, s := range run.InGit() {
			ofRuns[run.Application(s.Name)] = path.Dir(EngineFile(run, s))
		}
	}
	all, theirs := []map[string]any{}, []map[string]any{}
	for _, of := range folders {
		folder := "clusters/" + of.Name
		entries, err := fs.ReadDir(files, folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		for _, entry := range entries {
			name, ok := strings.CutSuffix(entry.Name(), ".yaml")
			if !ok || entry.IsDir() || ofRuns[name] == folder {
				continue
			}
			file := folder + "/" + entry.Name()
			content, err := engineFile(files, file)
			if err != nil {
				return nil, nil, err
			}
			one := map[string]any{"name": name, "file": content}
			if of != cluster {
				one["group"] = of.Name
			}
			if other := slices.IndexFunc(all, func(one map[string]any) bool { return one["name"] == name }); other >= 0 || ofRuns[name] != "" {
				e := fail.New("engine.invalid", "The cluster and its group both have the application `%s`, and it can only be in one of the two folders.", name)
				e.File = file
				return nil, nil, e
			}
			if of.StandsFor()[0] == cluster {
				all = append(all, one)
			} else {
				theirs = append(theirs, one)
			}
		}
	}
	slices.SortFunc(all, func(a, b map[string]any) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
	if added, err = plain(all); err == nil {
		others, err = plain(theirs)
	}
	return added, others, err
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
