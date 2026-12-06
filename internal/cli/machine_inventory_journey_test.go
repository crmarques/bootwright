package cli

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/inventory"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
)

func TestADroppedRealizedMachineKeepsItsRow(t *testing.T) {
	f := journeyFixture(lifecycletest.Linking(journeyMachine, lifecycle.HostLink{Machine: "rhel-01", Relation: lifecycle.Realizes}))
	f.Declare(api.NewObject(api.Machine, "rhel-01", api.Value{}, api.Value{}))
	journeyApply(f, journeyContext())

	service := inventory.New(f, f.Service, nil, nil)
	request := inventory.ListRequest{ContextName: lifecycletest.ContextName, Names: []string{"rhel-01"}, Power: true}
	declared, err := service.List(t.Context(), inventory.ListRequest{ContextName: lifecycletest.ContextName})
	if err != nil || len(declared.Machines) != 1 || !declared.Machines[0].Declared {
		t.Fatalf("declared listing = %+v, %v", declared, err)
	}
	f.Declare()
	result, err := service.List(t.Context(), request)
	if err != nil || len(result.Machines) != 1 || result.PowerRead {
		t.Fatalf("listing = %+v, %v", result, err)
	}
	row := result.Machines[0]
	if row.Declared || row.Lifecycle != "applied" || row.OS != "undeclared" ||
		row.Address != "" || len(row.IPs) != 0 || len(row.Clusters) != 0 || row.Provider != "" || row.Power != "" {
		t.Fatalf("undeclared row = %+v", row)
	}
	for _, jsonMode := range []bool{false, true} {
		name := "machine-list-undeclared"
		var out bytes.Buffer
		if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 160}), "machine list", result, false, jsonMode); err != nil {
			t.Fatal(err)
		}
		if jsonMode {
			matchesGolden(t, name+"-json", out.Bytes(), true)
		} else {
			matchesTextGolden(t, name, out.Bytes())
		}
	}
	request.Power, request.InspectAccess = false, true
	_, err = service.List(t.Context(), request)
	if got := diagnostics.Of(err); len(got) != 1 || got[0].Code != "access.target" {
		t.Fatalf("machine info returned %v", err)
	}
}

func TestAProvidedMachineMovesWithItsOwnSteps(t *testing.T) {
	prepare := lifecycletest.Block("enrollment", "enroll the controller", "ArtifactServer", reconciliation.StageInfrastructureServices, journeyArtifact)
	firewall := lifecycletest.Block("firewall", "prepare the controller firewall", "ArtifactServer", reconciliation.StageInfrastructureServices, prepare.ID)
	for _, test := range []struct {
		name, want string
		prepare    bool
		fail       bool
		takeBack   bool
	}{
		{name: "preparation", want: "applied", prepare: true},
		{name: "controller services alone", want: "not-applied"},
		{name: "failed preparation", want: "failed", prepare: true, fail: true},
		{name: "preparation taken back", want: "not-applied", prepare: true, takeBack: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			blocks := []reconciliation.BlockDefinition{journeyBlocks()[0]}
			options := []lifecycletest.Option{lifecycletest.Linking(journeyArtifact, lifecycle.HostLink{Machine: "controller", Relation: lifecycle.RunsOn})}
			if test.prepare {
				blocks = append(blocks, prepare, firewall)
				link := lifecycle.HostLink{Machine: "controller", Relation: lifecycle.Prepares}
				options = append(options, lifecycletest.Linking(prepare.ID, link), lifecycletest.Linking(firewall.ID, link))
			}
			f := lifecycletest.New(blocks, options...)
			f.Declare(api.NewObject(api.Machine, "controller", api.Value{}, api.Value{}))
			if test.fail {
				f.Fail(firewall.ID, errors.New("preparation failed"))
			}
			journeyApply(f, journeyContext())
			if test.takeBack {
				journeyDestroy(f, lifecycle.DestroyRequest{})
			}
			service := inventory.New(f, f.Service, nil, nil)
			result, err := service.List(t.Context(), inventory.ListRequest{ContextName: lifecycletest.ContextName})
			if err != nil || !slices.Equal(inventory.Names(result.Machines), []string{"controller"}) || result.Machines[0].Lifecycle != test.want {
				t.Fatalf("listing = %+v, %v, want %s", result, err, test.want)
			}
		})
	}
}

func TestMachineListPowerAndStatusCountTheSameBlocks(t *testing.T) {
	firewall := lifecycletest.Block("controller-firewall", "prepare the controller firewall", "ArtifactServer", reconciliation.StageAddOns, journeyLogging)
	f := lifecycletest.New(append(journeyBlocks(), firewall),
		lifecycletest.Linking(journeyMachine, lifecycle.HostLink{Machine: "rhel-01", Relation: lifecycle.Realizes}),
		lifecycletest.Linking(journeyArtifact, lifecycle.HostLink{Machine: "controller", Relation: lifecycle.RunsOn}),
		lifecycletest.Linking(firewall.ID, lifecycle.HostLink{Machine: "controller", Relation: lifecycle.Prepares}),
		lifecycletest.Linking(journeyCluster, lifecycle.HostLink{Machine: "rhel-01", Relation: lifecycle.NodeOf}),
	)
	f.Declare(api.NewObject(api.Machine, "controller", api.Value{}, api.Value{}), api.NewObject(api.Machine, "rhel-01", api.Value{}, api.Value{}))
	f.Fail(firewall.ID, errors.New("the planned firewall preparation failed"))
	journeyApply(f, journeyContext())

	ctx, name := t.Context(), lifecycletest.ContextName
	held, err := f.Service.MachineProgress(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	service := inventory.New(f, f.Service, nil, nil)
	list, err := service.List(ctx, inventory.ListRequest{ContextName: name})
	if err != nil {
		t.Fatal(err)
	}
	status := journeyStatus(f)
	powered := power.NewEvidenceRealization(f.Service, func(implementation string) bool { return implementation == "fixture-v1" })
	want := []struct {
		name, lifecycle string
		blocking        []string
		power           bool
	}{
		{name: "controller", lifecycle: "failed", blocking: []string{firewall.ID}},
		{name: "rhel-01", lifecycle: "applied", power: true},
	}
	if len(list.Machines) != len(want) || len(status.Machines) != len(want) {
		t.Fatalf("list = %+v, status = %+v", list.Machines, status.Machines)
	}
	for i, expected := range want {
		row, summary := list.Machines[i], status.Machines[i]
		if row.Name != expected.name || summary.Name != expected.name ||
			!row.Declared || !summary.Declared || row.Lifecycle != expected.lifecycle || summary.Lifecycle != expected.lifecycle ||
			!slices.Equal(summary.Blocking, expected.blocking) || machine.LifecyclePosition(machine.Progress(held[row.Name])) != expected.lifecycle {
			t.Fatalf("%s list = %+v, status = %+v, held = %+v", expected.name, row, summary, held[expected.name])
		}
		state, found, err := powered.Realization(ctx, name, expected.name)
		if err != nil || found != expected.power || state.Realized() != expected.power {
			t.Fatalf("%s power = %+v, %t, %v", expected.name, state, found, err)
		}
	}
}
