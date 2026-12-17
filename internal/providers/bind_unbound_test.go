package providers

import (
	"context"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

// A runner that can prepare an installation but cannot reach an installed host.
type withoutRemote struct{ controllerOnly }

func (withoutRemote) Prepared(context.Context, runner.Book, any, func([]byte) error) ([]byte, error) {
	return nil, nil
}

// A runner with no capability beyond the controller itself.
type controllerOnly struct{}

func (controllerOnly) Local(context.Context, runner.Book, any) ([]byte, error) { return nil, nil }

// The graph is built from the declared references, so the move has to put the
// service after its new host by hand, and the host needs the contacts.
func moveArtifactServer(machine string) exampleEdit {
	return exampleEdit{beforePlan: func(b *blueprint.Admission) {
		for _, o := range b.Objects {
			switch spec := o.Spec.(type) {
			case *api.ArtifactServerSpec:
				spec.MachineRef = machine
			case *api.MachineSpec:
				if o.Metadata.Name == machine {
					spec.Network.Contacts = append(spec.Network.Contacts,
						api.MachineContact{Name: "ip", Address: "192.0.2.20"},
						api.MachineContact{Name: "dns-alias", Address: "files.example.test"})
				}
			}
		}
	}, afterPlan: func(_ *blueprint.Admission, p *plan.Plan) {
		const id = "ArtifactServer/artifact-server"
		i := slices.IndexFunc(p.Steps, func(s plan.Step) bool { return s.ID == id })
		step := p.Steps[i]
		p.Steps = append(slices.Delete(p.Steps, i, i+1), step)
	}}
}

func checkUnbound(t *testing.T, e boundExample, id, cause string) {
	t.Helper()
	d := e.bound[id]
	if d == nil {
		t.Fatalf("%s has no driver, so preview cannot name why", id)
	}
	if _, ok := d.(interface{ Unbound() error }); !ok {
		t.Fatalf("%s is bound to %T, not to an unbound driver", id, d)
	}
	run := engine.Execution{State: &engine.State{Records: map[string]engine.Record{}}, Operation: e.op, Drivers: e.bound}
	decisions := run.Preview(t.Context(), true)
	for i, s := range e.op.Plan.Steps {
		if s.ID != id {
			continue
		}
		got := decisions[i]
		if got.Decision != "blocked" || !strings.Contains(got.Note+got.Reason, cause) {
			t.Fatalf("preview of %s = %+v, want blocked with %q", id, got, cause)
		}
		if err := run.Execute(t.Context(), decisions); err == nil {
			t.Fatalf("%s was executable", id)
		}
		return
	}
	t.Fatalf("no step %s", id)
}

// Proves: SERVICES-3
func TestUnboundServiceCarriesItsCause(t *testing.T) {
	t.Run("construction error", func(t *testing.T) {
		e := bindExample(t, "standalone", fullRunner{}, exampleEdit{afterPlan: func(b *blueprint.Admission, _ *plan.Plan) {
			for _, o := range b.Objects {
				if spec, ok := o.Spec.(*api.NTPServerSpec); ok {
					spec.Managed.MachineRef = "ghost"
				}
			}
		}})
		checkUnbound(t, e, "NTPServer/time", "services.host-not-supported")
		if e.bound["Machine/controller"] == nil {
			t.Fatal("an unrelated step lost its driver")
		}
	})
	t.Run("a service on an installed host binds with full capability", func(t *testing.T) {
		e := bindExample(t, "cloud-platform", fullRunner{}, moveArtifactServer("ceph-dc1-01"))
		if _, ok := e.bound["ArtifactServer/artifact-server"].(*services.Managed); !ok {
			t.Fatalf("bound to %T", e.bound["ArtifactServer/artifact-server"])
		}
	})
	t.Run("host without an installation driver", func(t *testing.T) {
		e := bindExample(t, "cloud-platform", controllerOnly{}, moveArtifactServer("ceph-dc1-01"))
		checkUnbound(t, e, "ArtifactServer/artifact-server", "no installation driver")
	})
	t.Run("runner without remote access", func(t *testing.T) {
		e := bindExample(t, "cloud-platform", withoutRemote{}, moveArtifactServer("ceph-dc1-01"))
		checkUnbound(t, e, "ArtifactServer/artifact-server", "cannot run commands on the remote Machine/ceph-dc1-01")
	})
	t.Run("nil runner stays unbound", func(t *testing.T) {
		e := bindExample(t, "standalone", nil, exampleEdit{})
		if e.bound["NTPServer/time"] != nil {
			t.Fatalf("bound to %T", e.bound["NTPServer/time"])
		}
	})
}
