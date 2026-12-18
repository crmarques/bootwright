package providers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
)

// Proves: OS-68, OS-S21, SAFETY-62
func TestAnEarlierUpdateModuleKeepsTheStepBlocked(t *testing.T) {
	d := loginStep(t, "usernamePassword")
	d.op.ID = "op-7"
	d.runner = &loginObserver{request: "unknown:running"}
	d.jobs = func(context.Context, plan.Step, engine.Record, bool, map[string][]byte) (runner.PackageJob, error) {
		j := runner.PackageJob{Secrets: map[string]map[string][]byte{}}
		j.Package.Ref.Name = "rhel-update"
		return j, nil
	}
	o, err := d.look(t.Context(), plan.Step{Target: "Machine/bastion-01"}, engine.Record{}, nil, false)
	var remedy engine.Remedy
	if !errors.As(err, &remedy) || remedy.Next != "bootwright operation resume --context <context> --id op-7" {
		t.Fatal("a held update lock must name the resume of the operation", err)
	}
	if o.State != "" || o.Stopped || !strings.Contains(o.Note, "still runs on bastion-01") || !strings.Contains(o.Note, "/run/bootwright-rhel-update.lock") {
		t.Fatal("a held update lock must stay unknown and name the machine", o)
	}
}
