package addon_test

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/crmarques/bootwright/internal/definition"
)

const (
	inputsFile = "sample/clusters/west/base/inputs.yaml"
	valuesFile = "sample/clusters/west/instance/values.yaml"
	chartFile  = "sample/clusters/west/instance/Chart.yaml"
)

// inRepository puts the files of the hand-over into the repository, with some changed ones.
func (w *world) inRepository(changed map[string]string) {
	w.t.Helper()
	r := w.run()
	all := map[string][]byte{}
	for _, name := range []string{"base", "instance"} {
		files, err := r.Files(step(w.t, r, name), nil)
		if err != nil {
			w.t.Fatal(err)
		}
		maps.Copy(all, files)
	}
	for name, data := range changed {
		if all[name] = []byte(data); data == "" {
			delete(all, name)
		}
	}
	for name, data := range all {
		w.input["gitops-repos/base/"+name] = &fstest.MapFile{Data: data}
	}
}

// heldBy gives what each step has in Git: its values and facts as JSON, or its error.
func (w *world) heldBy() map[string]string {
	all := map[string]string{}
	for _, h := range w.run().Held(nil) {
		values, err := json.Marshal(h.Values)
		facts, err2 := json.Marshal(h.Facts)
		if all[h.Step.Name] = string(values) + " " + string(facts); h.Err != nil {
			all[h.Step.Name] = h.Err.Error()
		}
		if err := errors.Join(err, err2); err != nil {
			w.t.Fatal(err)
		}
	}
	return all
}

// Proves: CAPTURE-10
func TestHeld(t *testing.T) {
	t.Parallel()
	const (
		base     = `{"channel":"stable"} {"appsDomain":"apps.west.example.test"}`
		instance = `{"extra":"more","replicas":2} {"appsDomain":"apps.west.example.test"}`
	)
	inputs := func(data string) string {
		return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: inputs\n\n" + data
	}
	for name, c := range map[string]struct {
		file, text string
		step, want string
	}{
		"as it was made":                      {"", "", "base", base},
		"the text of a number keeps its form": {inputsFile, inputs("data:\n  channel: 4.20 # not 4.2\n"), "base", `{"channel":"4.20"} {}`},
		"a key that nobody knows":             {inputsFile, inputs("data:\n  other: a\n  channel: fast\n"), "base", `{"channel":"fast"} {}`},
		"an empty value":                      {inputsFile, inputs("data:\n  channel:\n  appsDomain: \"\"\n"), "base", `{} {"appsDomain":""}`},
		"a value that is no text":             {inputsFile, inputs("data:\n  channel:\n    - a\n"), "base", `{"channel":["a"]} {}`},
		"another document first":              {inputsFile, "kind: ConfigMap\nmetadata:\n  name: other\n\ndata:\n  channel: no\n---\n" + inputs("data:\n  channel: fast\n"), "base", `{"channel":"fast"} {}`},
		"no ConfigMap":                        {inputsFile, "- a\n- b\n", "base", `{} {}`},
		"a ConfigMap without data":            {inputsFile, inputs("data: []\n"), "base", `{} {}`},
		"an empty file":                       {inputsFile, "\n", "base", `{} {}`},
		"no file":                             {inputsFile, "", "base", `{} {}`},
		"no YAML":                             {inputsFile, "a: [\n", "base", "gitops-repos/base/" + inputsFile + ":"},
		"an anchor":                           {inputsFile, inputs("data: &a\n  channel: fast\n"), "base", "gitops-repos/base/" + inputsFile + ":6: anchors and aliases"},

		"a chart":                         {"", "", "instance", instance},
		"a number of a chart in quotes":   {valuesFile, "sample-instance:\n  replicas: \"4\"\n", "instance", `{"replicas":4} {}`},
		"a text of a chart without them":  {valuesFile, "sample-instance:\n  extra: 4\n", "instance", `{"extra":"4"} {}`},
		"a text with a point":             {valuesFile, "sample-instance:\n  extra: 4.21\n", "instance", `{"extra":"4.21"} {}`},
		"a text that lost its last digit": {valuesFile, "sample-instance:\n  extra: 4.20\n", "instance", `{"extra":"4.2"} {}`},
		"a text that is a whole number":   {valuesFile, "sample-instance:\n  extra: 1.0\n", "instance", `{"extra":"1"} {}`},
		"a text that is a boolean":        {valuesFile, "sample-instance:\n  extra: true\n", "instance", `{"extra":true} {}`},
		"a number that is none":           {valuesFile, "sample-instance:\n  replicas: many\n", "instance", `{"replicas":"many"} {}`},
		"a second document":               {valuesFile, "sample-instance:\n  replicas: 4\n---\nother: a\n", "instance", `{"replicas":4} {}`},
		"another chart":                   {valuesFile, "other:\n  replicas: 4\n", "instance", `{} {}`},
		"no values":                       {valuesFile, "sample-instance:\n", "instance", `{} {}`},
		"no file of values":               {valuesFile, "", "instance", `{} {}`},
		"facts that are none":             {valuesFile, "sample-instance:\n  replicas: 4\n  target: west\n", "instance", `{"replicas":4} {}`},
		"a main chart that is no YAML":    {chartFile, "a: [\n", "instance", "gitops-repos/base/" + chartFile + ":"},
		"a main chart that names nothing": {chartFile, "name: a\ndependencies: b\n", "instance", `{} {}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			changed := map[string]string{}
			if c.file != "" {
				changed[c.file] = c.text
			}
			w.inRepository(changed)
			if got := w.heldBy()[c.step]; got != c.want && (strings.HasPrefix(got, "{") || !strings.HasPrefix(got, c.want)) {
				t.Errorf("%s, not %s", got, c.want)
			}
		})
	}

	w := newWorld(t)
	w.inRepository(map[string]string{
		chartFile:  "apiVersion: v2\nname: mine\nversion: 1.0.0\n\ndependencies:\n  - name: other\n    version: 1.0.0\n\n  - name: sample-instance\n    alias: short\n    version: 0.3.0\n    repository: file://../../../common/instance\n",
		valuesFile: "short:\n  replicas: 7\n",
	})
	if got := w.heldBy()["instance"]; got != `{"replicas":7} {}` {
		t.Error("a chart with another name gives", got)
	}
}

// Proves: CAPTURE-10
func TestHeldOnlyInGit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if got := w.heldBy(); len(got) > 0 {
		t.Error("a repository without folders has", got)
	}
	w.inRepository(nil)
	r := w.run()
	step(t, r, "base").K8s.KeepOutOfGit = true
	step(t, r, "instance").K8s = &definition.K8sStep{Source: "repository"}
	if got := r.Held(nil); len(got) > 0 {
		t.Error("values that nobody gave:", got)
	}
}
