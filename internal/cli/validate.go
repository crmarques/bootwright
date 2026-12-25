package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/yamlformat"
)

// validate checks the files as they lie on the disk (INPUT-15).
func validate(s *session) error {
	folder := s.get("--repository")
	if folder == "" {
		folder = s.context.Repository
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return usage("%s is no folder that can be read", folder)
	}
	place, err := s.ownPlace()
	if err != nil {
		return err
	}
	s.checks = true // from here on, every finding is about the input
	model, err := s.load(os.DirFS(folder), build.Validate(s.ctx, place))
	if err != nil {
		return err
	}
	s.notes = append(s.notes, model.Notes...)
	if s.has("--effective") {
		return s.effective(model)
	}
	counts := map[string]int{}
	kinds, bindings, disks := rows{columns: "kind objects"}, rows{columns: "binding targets"}, overwritten(model)
	for _, o := range model.Objects() {
		counts[o.Kind.Name]++
		if o.Kind.Built == "perTarget" {
			targets := []string{}
			for _, target := range model.Targets(o) {
				targets = append(targets, target.ID())
			}
			bindings.add(o.ID(), targets)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(counts)) {
		kinds.add(kind, counts[kind])
	}
	s.show(map[string]any{"kinds": kinds, "bindings": bindings, "disks": disks}, func(w io.Writer) {
		fmt.Fprintln(w, "The input is valid.")
		kinds.write(w, "What it declares:")
		bindings.write(w, "What each binding selects:")
		disks.write(w, "Disks of physical machines that `apply` can write:")
	})
	return nil
}

// overwritten lists the disks of physical machines that an install or a storage cluster writes (INPUT-17).
func overwritten(model *input.Model) rows {
	list := rows{columns: "machine before disk"}
	add := func(m *input.Object, what string, d map[string]any) {
		before := "must be blank, or left by an earlier try"
		if d["onInstall"] == "overwrite" {
			before = "LOSES ITS DATA"
		}
		list.add(m.ID(), before, what+diskName(d))
	}
	for _, m := range model.Objects("Machine") {
		if m.Text("spec.hardware.hostRef") == "" || m.Get("spec.os.provided") != nil {
			continue
		}
		if m.Get("spec.os.clusterInstalled") != nil {
			list.add(m.ID(), "LOSES ITS DATA", "every disk of the machine, also one that is not declared")
			continue
		}
		if root, ok := m.Get("spec.hardware.rootDisk").(map[string]any); ok {
			add(m, "root disk ", root)
		}
		others, _ := m.Get("spec.hardware.dataDisks").([]any)
		for _, other := range others {
			d, _ := other.(map[string]any)
			add(m, "data disk ", d)
		}
	}
	return list
}

func diskName(d map[string]any) string {
	bounds, ok := d["discover"].(map[string]any)
	if !ok {
		return plan.DiskName(d)
	}
	text := "the only one that fits"
	for _, bound := range []struct{ field, words string }{{"model", "model %v"}, {"minSizeBytes", "at least %v bytes"}, {"maxSizeBytes", "at most %v bytes"}} {
		if bounds[bound.field] != nil {
			text += ", " + fmt.Sprintf(bound.words, bounds[bound.field])
		}
	}
	return text
}

// effective prints every object with its defaults (INPUT-20). Each document can stand in an input file.
func (s *session) effective(model *input.Model) error {
	objects := []map[string]any{}
	for _, o := range model.Objects() {
		metadata := map[string]any{"name": o.Name}
		if len(o.Labels) > 0 {
			metadata["labels"] = o.Labels
		}
		objects = append(objects, map[string]any{
			"apiVersion": "bootwright.io/" + o.Kind.Version, "kind": o.Kind.Name, "metadata": metadata, "spec": o.Spec,
		})
	}
	var text strings.Builder
	for i, object := range objects {
		document, err := yamlformat.Marshal(object)
		if err != nil {
			return err
		}
		if i > 0 {
			text.WriteString("---\n")
		}
		text.Write(document)
	}
	s.show(objects, func(w io.Writer) { io.WriteString(w, text.String()) })
	return nil
}
