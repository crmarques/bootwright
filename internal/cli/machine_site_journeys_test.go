package cli

import (
	"bytes"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine/inventory"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle/lifecycletest"
)

func multisiteMachineJourney(options ...lifecycletest.Option) *lifecycletest.Fixture {
	blocks := []reconciliation.BlockDefinition{journeyBlocks()[0]}
	var machines []api.Object
	for _, name := range []string{"rhel-01", "rhel-02", "rhel-03", "rhel-04"} {
		site := "dc1"
		switch name {
		case "rhel-03":
			site = "dc2"
		case "rhel-04":
			site = ""
		}
		machines = append(machines, api.NewObject(api.Machine, name, api.Value{}, api.MapValue(api.FieldValue{
			Name: "site", Value: api.StringValue(site),
		})))
		id := "machine-" + name
		block := lifecycletest.Block(id, "realize Machine/"+name, "Machine", reconciliation.StageMachines, journeyArtifact)
		block.Object = name
		blocks = append(blocks, block)
		options = append(options, lifecycletest.Linking(id, lifecycle.HostLink{Machine: name, Relation: lifecycle.Realizes}))
	}
	for _, test := range []struct {
		id, subject string
		hosts       []string
	}{
		{id: "firewall-dc1", subject: "prepare the dc1 firewall", hosts: []string{"rhel-01", "rhel-02"}},
		{id: "replication", subject: "configure replication", hosts: []string{"rhel-01", "rhel-03"}},
		{id: "unplaced", subject: "configure an unplaced host with dc1", hosts: []string{"rhel-01", "rhel-04"}},
	} {
		options = append(options, lifecycletest.Linking(test.id, lifecycle.LinkHosts(lifecycle.RunsOn, test.hosts)...))
		blocks = append(blocks, lifecycletest.Block(test.id, test.subject, "ArtifactServer", reconciliation.StageAddOns))
	}
	f := lifecycletest.New(blocks, options...)
	f.Declare(machines...)
	return f
}

func TestPlanPreviewNamesASingleSite(t *testing.T) {
	f := multisiteMachineJourney()
	for _, verb := range []reconciliation.Verb{reconciliation.Apply, reconciliation.Destroy} {
		result, err := f.Service.Plan(t.Context(), lifecycle.PlanRequest{ContextName: lifecycletest.ContextName, Verb: verb})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"machine-rhel-01": "dc1", "machine-rhel-02": "dc1", "machine-rhel-03": "dc2", "firewall-dc1": "dc1"}
		for _, step := range result.Steps {
			if step.Site != want[step.ID] {
				t.Errorf("%s step %s site = %q, want %q", verb, step.ID, step.Site, want[step.ID])
			}
			delete(want, step.ID)
		}
		if len(want) != 0 {
			t.Fatalf("%s preview omitted named-site steps %v", verb, want)
		}
		name := "multisite-" + string(verb) + "-preview"
		matchesTextGolden(t, name, renderJourney(t, name, result))
		if verb == reconciliation.Apply {
			journeyApply(f, journeyContext())
		}
	}
}

func TestStatusShowsMachineRowsWithSites(t *testing.T) {
	f := multisiteMachineJourney()
	journeyApply(f, journeyContext())
	status := journeyStatus(f)
	service := inventory.New(f, f.Service, nil, nil)
	list, err := service.List(t.Context(), inventory.ListRequest{ContextName: lifecycletest.ContextName})
	want := []string{"dc1", "dc1", "dc2", ""}
	if err != nil || len(list.Machines) != len(want) || len(status.Machines) != len(want) {
		t.Fatalf("status = %+v, list = %+v, %v", status.Machines, list, err)
	}
	for index, site := range want {
		if status.Machines[index].Site != site || list.Machines[index].Site != site {
			t.Fatalf("status = %+v, list = %+v, want site %q", status.Machines[index], list.Machines[index], site)
		}
	}
	for _, structured := range []bool{false, true} {
		var statusOutput, listOutput bytes.Buffer
		if err := writeLifecycleStatus(&statusOutput, status, structured); err != nil {
			t.Fatal(err)
		}
		if err := writeMachineList(&listOutput, "machine list", list, false, structured); err != nil {
			t.Fatal(err)
		}
		if structured {
			matchesGolden(t, "multisite-status-json", statusOutput.Bytes(), true)
			matchesGolden(t, "multisite-machine-list-json", listOutput.Bytes(), true)
		} else {
			matchesTextGolden(t, "multisite-status", statusOutput.Bytes())
			matchesTextGolden(t, "multisite-machine-list", listOutput.Bytes())
		}
	}
}

func TestAStartPowerRefusalNamesSites(t *testing.T) {
	f := multisiteMachineJourney(lifecycletest.PoweredOnAtEntry("rhel-01", "rhel-02", "rhel-03", "rhel-04"))
	var out, errOut bytes.Buffer
	code := New(Config{Out: &out, ErrOut: &errOut, Services: Services{Lifecycle: f.Service}}).
		Run(t.Context(), []string{"apply", "--context", lifecycletest.ContextName, "--yes"})
	for _, part := range []string{"Machine/rhel-04 (the fixture reports running)", "site dc1: Machine/rhel-01 (the fixture reports running), Machine/rhel-02", "site dc2: Machine/rhel-03"} {
		output := strings.Join(strings.Fields(errOut.String()), " ")
		if code == 0 || !strings.Contains(output, part) {
			t.Fatalf("apply returned %d, stdout %q, stderr %q", code, out.String(), errOut.String())
		}
	}
	matchesTextGolden(t, "multisite-start-power-refusal", errOut.Bytes())
}
