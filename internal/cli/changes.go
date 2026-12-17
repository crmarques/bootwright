package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

const (
	changedObjectLimit = 5
	changedPathLimit   = 3
)

type inputChange struct {
	Step    string              `json:"step"`
	Base    string              `json:"base,omitempty"`
	Objects []plan.ObjectChange `json:"objects"`
}

// PLAN-71. A step whose pinned parts differ from its record is compared
// with the input at the record's commit.
func changedStep(s plan.Step, r engine.Record, versions map[string]string) bool {
	if r.Request == "" {
		return false
	}
	if _, name, _ := strings.Cut(s.Object, "/"); plan.IsSecret(s.Object) && r.Identity != "" && r.Identity != versions[name] {
		return true
	}
	return r.Request != s.Request || r.Immutable != s.Immutable || r.Outcome == "done" && (r.Initial != s.Initial || !reflect.DeepEqual(s.Profile, r.Profile))
}

func (c *command) inputChanges(ctx context.Context, working workspace.Context, current *blueprint.Admission, op *engine.Operation, state *engine.State) ([]inputChange, map[string]*blueprint.Admission) {
	earlier := map[string]*blueprint.Admission{}
	var out []inputChange
	for _, s := range op.Plan.Steps {
		r := state.Records[s.ID]
		if !changedStep(s, r, op.SecretVersions) {
			continue
		}
		change := inputChange{Step: s.ID, Base: r.Commit}
		switch {
		case plan.IsSecret(s.Object):
			change.Objects = plan.Explain(nil, nil, s.Object)
		case r.Commit == op.Commit:
			continue
		default:
			before, seen := earlier[r.Commit]
			if !seen {
				before = c.admissionAt(ctx, working, r.Commit)
				earlier[r.Commit] = before
			}
			if before == nil {
				change.Objects = []plan.ObjectChange{{Object: s.Object, Change: plan.PreviousUnavailable}}
			} else {
				change.Objects = plan.Explain(before, current, s.Object)
			}
		}
		if len(change.Objects) > 0 {
			out = append(out, change)
		}
	}
	return out, earlier
}

// A pruned or unreadable commit leaves the change unexplained, never the
// plan undecided.
func (c *command) admissionAt(ctx context.Context, working workspace.Context, commit string) *blueprint.Admission {
	files, err := working.Files(ctx, commit)
	if err != nil {
		return nil
	}
	packages, err := c.Store.PackagesContext(ctx)
	if err != nil {
		return nil
	}
	b, err := blueprint.Resolve(ctx, files, packages)
	if err != nil {
		return nil
	}
	return b
}

// The notes of PLAN-27 and PLAN-29 name the paths of their class.
func annotateChanges(view *reviewPlan, changes []inputChange) {
	byStep := map[string]inputChange{}
	for _, change := range changes {
		byStep[change.Step] = change
	}
	for i := range view.Objects {
		for j := range view.Objects[i].Steps {
			step := &view.Objects[i].Steps[j]
			change, ok := byStep[step.ID]
			if !ok {
				continue
			}
			if step.Reason == "apply.immutable-field-changed" {
				if paths := classPaths(change, step.Object, plan.ClassImmutable); len(paths) > 0 {
					step.Note = strings.TrimSpace(step.Note + " immutable: " + plan.Bounded(paths, changedPathLimit))
				}
			}
			if strings.Contains(step.Note, "apply.initial-field-changed") {
				if paths := classPaths(change, step.Object, plan.ClassInitial); len(paths) > 0 {
					step.Note = strings.Replace(step.Note, "apply.initial-field-changed", "apply.initial-field-changed ("+plan.Bounded(paths, changedPathLimit)+")", 1)
				}
			}
		}
	}
}

func classPaths(change inputChange, owner, class string) []plan.FieldChange {
	var paths []plan.FieldChange
	for _, object := range change.Objects {
		for _, f := range object.Fields {
			if f.Class != class {
				continue
			}
			if object.Object != owner {
				f.Path = object.Object + " " + f.Path
			}
			paths = append(paths, f)
		}
	}
	return paths
}

// One entry per object, in plan order, with the union of its paths.
func changedObjects(changes []inputChange) []plan.ObjectChange {
	var out []plan.ObjectChange
	at := map[string]int{}
	for _, change := range changes {
		for _, object := range change.Objects {
			i, seen := at[object.Object]
			if !seen {
				at[object.Object] = len(out)
				out = append(out, plan.ObjectChange{Object: object.Object, Change: object.Change})
				i = len(out) - 1
			}
			for _, f := range object.Fields {
				if !slices.ContainsFunc(out[i].Fields, func(g plan.FieldChange) bool { return g.Path == f.Path }) {
					out[i].Fields = append(out[i].Fields, f)
				}
			}
		}
	}
	return out
}

func (c *command) textChanges(b *strings.Builder, changes []inputChange) {
	objects := changedObjects(changes)
	if len(objects) == 0 {
		return
	}
	c.section(b, "Changed inputs")
	for i, object := range objects {
		if i == changedObjectLimit {
			fmt.Fprintf(b, "    and %d more objects\n", len(objects)-changedObjectLimit)
			break
		}
		fmt.Fprintf(b, "    %s", c.style(c.Out, identity, plain(object.Object)))
		if object.Change != plan.ObjectChanged {
			fmt.Fprintf(b, "  %s", plain(object.Change))
		}
		b.WriteByte('\n')
		for k, f := range object.Fields {
			if k == changedPathLimit {
				fmt.Fprintf(b, "      and %d more\n", len(object.Fields)-changedPathLimit)
				break
			}
			fmt.Fprintf(b, "      %s", plain(f.Path))
			if f.Class != "" {
				fmt.Fprintf(b, "  %s", plain(f.Class))
			}
			b.WriteByte('\n')
		}
	}
	fmt.Fprintln(b, "    For every changed path, repeat the preview with -o json.")
}

// PLAN-72. Secrets are never written.
func writeChanges(dir string, changes []inputChange, earlier map[string]*blueprint.Admission, current *blueprint.Admission) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return invalid("--output-dir must name a new or empty directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	find := func(b *blueprint.Admission, id string) (api.Object, bool) {
		if b == nil {
			return api.Object{}, false
		}
		i := slices.IndexFunc(b.Objects, func(o api.Object) bool { return o.Identity() == id })
		if i < 0 {
			return api.Object{}, false
		}
		return b.Objects[i], true
	}
	for _, change := range changes {
		for _, object := range change.Objects {
			if plan.IsSecret(object.Object) || object.Change == plan.PreviousUnavailable {
				continue
			}
			kind, name, _ := strings.Cut(object.Object, "/")
			if !filepath.IsLocal(kind) || !filepath.IsLocal(name) || filepath.Base(name) != name || filepath.Base(kind) != kind {
				continue
			}
			for side, b := range map[string]*blueprint.Admission{"applied": earlier[change.Base], "desired": current} {
				o, ok := find(b, object.Object)
				if !ok {
					continue
				}
				data, err := o.YAML()
				if err != nil {
					return err
				}
				folder := filepath.Join(dir, side, kind)
				if err = os.MkdirAll(folder, 0o700); err != nil {
					return err
				}
				if err = os.WriteFile(filepath.Join(folder, name+".yaml"), data, 0o600); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
