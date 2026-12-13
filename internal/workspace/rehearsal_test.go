package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/crmarques/bootwright/addons"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/desiredstate/inputfs"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Replace native effects with a ledger that survives a controller restart.
// The real admission, graph, layer commits, scheduler and resume checks run.
type rehearsal struct {
	mu        sync.Mutex
	writes    map[string]int
	interrupt string
	lost      bool
}

func (r *rehearsal) Observe(_ context.Context, s plan.Step, _ engine.Record) (engine.Observation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.ID == r.interrupt && r.lost {
		return engine.Observation{State: "unknown"}, nil
	}
	if r.writes[s.ID] > 0 {
		return engine.Observation{State: "present", Verified: true, Refresh: true, Identity: s.ID, Pin: s.ID}, nil
	}
	for _, id := range s.Needs {
		if r.writes[id] == 0 {
			return engine.Observation{}, engine.AwaitingInput
		}
	}
	return engine.Observation{State: "absent", Stopped: true, RetrySafe: true, Pin: s.ID}, nil
}

func (r *rehearsal) Act(_ context.Context, s plan.Step, rec engine.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec.Outcome != "unknown" || rec.Request != s.Request || rec.ApprovedPin != s.ID {
		return errors.New("missing intent")
	}
	r.writes[s.ID]++
	if s.ID == r.interrupt {
		r.lost = true
		return errors.New("lost reply")
	}
	return nil
}

func TestPlatformRehearsal(t *testing.T) {
	ctx := t.Context()
	catalog, err := addons.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		guests    int
		interrupt string
	}{
		{"standalone", 0, "configure"},
		{"libvirt-lab", 0, "provision"},
		{"blank-vm", 3, "provision"},
		{"blank-vm", 64, "provision"},
		{"cloud-platform", 0, "adopt"},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.name, tc.guests), func(t *testing.T) {
			src, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/"+tc.name+"/input-files")
			if err != nil {
				t.Fatal(err)
			}
			files := src.Files
			if tc.guests > 1 {
				for _, f := range files {
					if f.Path() != "guest.yaml" {
						continue
					}
					for i := 1; i < tc.guests; i++ {
						name := fmt.Sprintf("guest-%03d", i)
						files = append(files, desiredstate.NewSourceFile(name+".yaml", bytes.Replace(f.Bytes(), []byte("name: guest"), []byte("name: "+name), 1)))
					}
				}
			}
			b, err := blueprint.Resolve(ctx, files, catalog)
			if err != nil {
				t.Fatal(err)
			}
			c, err := (Store{Root: t.TempDir(), Account: "tester"}).Init(ctx, "lab", files)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "cloud-platform" {
				if _, err = c.Generate(b.Objects, []string{"internal-ca-bundle"}, false, false); err != nil {
					t.Fatal(err)
				}
			}
			head, err := c.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			state := &engine.State{}
			native := &rehearsal{writes: map[string]int{}}
			operation := 0
			execute := func(scope *api.TargetSet, interrupt string) {
				t.Helper()
				operation++
				op := prepareRehearsal(t, c, b, head, scope, state, operation)
				p := op.Plan
				drivers := map[string]engine.Driver{}
				counts := map[string]int{}
				for _, step := range p.Steps {
					drivers[step.ID] = native
					counts[step.Action]++
					if step.Action == interrupt && native.interrupt == "" {
						native.interrupt = step.ID
					}
				}
				t.Logf("steps=%d actions=%v", len(p.Steps), counts)
				if counts["provision"] < tc.guests {
					t.Fatal("missing guests")
				}
				if scope != nil && (counts["adopt"] != 0 || counts["publish"] != 0 || counts["bootstrap"] == 0) {
					t.Fatal("invalid bootstrap scope")
				}
				if interrupt == "adopt" && (counts["publish"] != 6 || counts["activate"] == 0 || counts["reconcile"] == 0) {
					t.Fatal("missing GitOps flow")
				}
				run := engine.Execution{State: state, Operation: op, Drivers: drivers, Save: verifyPrerequisites}
				err = run.Execute(ctx, run.Preview(ctx, true))
				if interrupt != "" {
					if err == nil || !native.lost || state.Records[native.interrupt].Outcome != "unknown" {
						t.Fatal("missing interruption", native.interrupt, err)
					}
					for _, step := range p.Steps {
						if slices.Contains(step.Needs, native.interrupt) && state.Records[step.ID].Operation == op.ID {
							t.Fatal("dependent ran after lost reply", step.ID)
						}
					}
					if err = c.Save(state); err != nil {
						t.Fatal(err)
					}
					state, err = c.Records()
					if err != nil {
						t.Fatal(err)
					}
					native.lost = false
					operation++
					resume := *state.Last
					resume.ContinuedFrom = op.ID
					resume.ID = fmt.Sprintf("op-%032x", operation)
					run.State, run.Operation = state, &resume
					err = run.Execute(ctx, run.Preview(ctx, true))
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range run.Preview(ctx, true) {
					if d.Decision != "unchanged" || native.writes[d.Step] != 1 || state.Records[d.Step].Outcome != "done" {
						t.Fatal("did not converge", d, native.writes[d.Step])
					}
				}
			}
			if tc.name == "cloud-platform" {
				execute(&api.TargetSet{Kind: api.AddonBinding, Names: []string{"git-server"}}, "")
				execute(&api.TargetSet{Kind: api.GitServer, Names: []string{"platform-git"}}, "")
			}
			execute(nil, tc.interrupt)
			execute(nil, "")
			if tc.name == "cloud-platform" {
				// A Git-only edit must reach both consumers without changing
				// the prepared infrastructure or reseeding the operator folder.
				before := state.Last
				edit := editPlatformLayer(t, c, before.Commits["platform"])
				execute(nil, "")
				if state.Last.Commits["platform"] != edit {
					t.Fatal("overwrote operator edit")
				}
				changed := 0
				for i, s := range state.Last.Plan.Steps {
					prior := before.Plan.Steps[i]
					if prior.ID != s.ID {
						t.Fatal("unstable graph", s.ID)
					}
					if s.Binding != nil && s.Binding.RepositoryRef == "platform" && s.Action == "reconcile" {
						if s.Request == prior.Request || !s.Candidate.Edited {
							t.Fatal("missed changed content", s.ID)
						}
						changed++
					} else if s.Binding != nil && s.Request != prior.Request {
						t.Fatal("unrelated binding changed", s.ID)
					}
				}
				if changed != 2 {
					t.Fatalf("expected two affected clusters, got %d", changed)
				}
			}
		})
	}
}

// Check the same dependency invariant at every checkpoint, including retries.
func verifyPrerequisites(st *engine.State) error {
	for id, r := range st.Records {
		if r.Operation != st.Last.ID {
			continue
		}
		for _, dep := range r.Needs {
			if d := st.Records[dep]; d.Operation != st.Last.ID || d.Outcome != "done" {
				return fmt.Errorf("%s before %s", id, dep)
			}
		}
	}
	return nil
}

func prepareRehearsal(t *testing.T, c Context, b *blueprint.Admission, head string, scope *api.TargetSet, state *engine.State, operation int) *engine.Operation {
	t.Helper()
	ctx := t.Context()
	p, err := plan.Build(b, scope, false)
	if err != nil {
		t.Fatal(err)
	}
	pins, err := c.Pins(ctx, b.Objects, p, head)
	if err != nil {
		t.Fatal(err)
	}
	view, seeds, err := c.StageLayers(ctx, b, p, pins, state)
	if err != nil {
		t.Fatal(err)
	}
	defer seeds.Close()
	if scope != nil {
		for _, paths := range seeds.Files {
			for _, path := range paths {
				if strings.HasPrefix(path, "argocd/") {
					t.Fatal("seeded a watched entry before handover", path)
				}
			}
		}
	}
	read := func(repo, commit string) ([]desiredstate.SourceFile, error) {
		layer, ok, err := view.Layer(ctx, repo, "main")
		if err != nil || !ok {
			return nil, errors.New("layer unavailable")
		}
		return layer.Files(ctx, commit)
	}
	if err = p.PinContent(b, pins, read, func(id string) bool { return state.Records[id].Outcome != "" }); err != nil {
		t.Fatal(err)
	}
	if err = seeds.Install(ctx, c); err != nil {
		t.Fatal(err)
	}

	return &engine.Operation{ID: fmt.Sprintf("op-%032x", operation), Command: "apply", Plan: p, Commits: pins, Commit: head}
}

func editPlatformLayer(t *testing.T, c Context, base string) string {
	t.Helper()
	ctx := t.Context()
	layer, ok, err := c.Layer(ctx, "platform", "main")
	if err != nil || !ok {
		t.Fatal("missing platform layer", err)
	}
	files, err := layer.Files(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(f desiredstate.SourceFile) bool { return strings.HasPrefix(f.Path(), "apps/") })
	edited, err := (inputfs.Reader{}).ReadDirectory(ctx, "../../examples/cloud-platform/gitops-repos/platform/apps")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range edited.Files {
		files = append(files, desiredstate.NewSourceFile("apps/"+file.Path(), file.Bytes()))
	}
	commit, err := layer.Update(ctx, base, files, "Add workload limits")
	if err != nil || commit == base {
		t.Fatal("missing operator edit", err)
	}
	return commit
}
