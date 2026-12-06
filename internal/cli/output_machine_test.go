package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/machine/inventory"
	"github.com/crmarques/bootwright/internal/machine/power"
)

func machineList() *inventory.ListResult {
	return &inventory.ListResult{Context: "lab", Machines: []inventory.MachineRow{
		{
			Name: "guest", Declared: true, Address: "guest.lab.example.test", IPs: []string{"198.51.100.20", "192.0.2.20"},
			OS: "installed", Provider: "lab", Clusters: []string{}, Lifecycle: "applied",
		},
		{Name: "node", Declared: true, OS: "provided", IPs: []string{}, Clusters: []string{"ocp"}, Lifecycle: "not-applied"},
	}}
}

func TestMachineListPresentsEveryRowAndItsAbsentValues(t *testing.T) {
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", machineList(), false, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(strings.TrimSpace(lines[0]), "NAME") {
		t.Fatalf("table = %q", out.String())
	}
	if !strings.Contains(lines[0], "LIFECYCLE") || strings.Contains(lines[0], "POWER") {
		t.Fatalf("a listing that read no controller showed a power column: %q", lines[0])
	}
	if !strings.Contains(lines[1], "guest") || !strings.Contains(lines[1], "guest.lab.example.test") || !strings.Contains(lines[1], "applied") {
		t.Fatalf("row = %q", lines[1])
	}
	if !strings.Contains(lines[2], "-") || !strings.Contains(lines[2], "ocp") {
		t.Fatalf("a Machine with no contact did not read as absent: %q", lines[2])
	}
}

// A Machine reached by name still shows every IP it declares, in the order it
// declares them, because the contact and the addresses are different facts.
func TestMachineListShowsEveryDeclaredIPBesideTheContact(t *testing.T) {
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", machineList(), false, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if !strings.Contains(lines[0], "CONTACT") || !strings.Contains(lines[0], "ADDRESSES") {
		t.Fatalf("headings = %q", lines[0])
	}
	if !strings.Contains(lines[1], "198.51.100.20,192.0.2.20") {
		t.Fatalf("declared addresses did not read in their declared order: %q", lines[1])
	}
	if strings.Contains(lines[2], "192.0.2") {
		t.Fatalf("a Machine declaring no IP reported one: %q", lines[2])
	}
}

// The power column belongs to the invocation that asked for a reading: it
// names what each controller answered, and reads as absent for a Machine this
// context reaches no controller for.
func TestMachineListShowsPowerOnlyWhereAReadingWasTaken(t *testing.T) {
	result := machineList()
	result.PowerRead, result.Machines[0].Power = true, "on"
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", result, false, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if !strings.HasSuffix(lines[0], "POWER") {
		t.Fatalf("headings = %q", lines[0])
	}
	if !strings.HasSuffix(lines[1], "on") || !strings.HasSuffix(lines[2], "-") {
		t.Fatalf("rows = %q, %q", lines[1], lines[2])
	}
}

// A silent invocation is for a consumer, so it prints sorted names and nothing
// else at all.
func TestMachineListSilentPrintsOnlyNames(t *testing.T) {
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", machineList(), true, false); err != nil {
		t.Fatal(err)
	}
	if out.String() != "guest\nnode\n" {
		t.Fatalf("short output = %q", out.String())
	}
	var empty bytes.Buffer
	if err := writeMachineList(&empty, "machine list", &inventory.ListResult{Context: "lab"}, true, false); err != nil {
		t.Fatal(err)
	}
	if empty.Len() != 0 {
		t.Fatalf("an empty selection printed %q", empty.String())
	}
}

func TestMachineListJSONCarriesItsContextAndRows(t *testing.T) {
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", machineList(), false, true); err != nil {
		t.Fatal(err)
	}
	want := `{"schemaVersion":"v1alpha1","command":"machine list","ok":true,"exitCode":0,` +
		`"result":{"kind":"MachineList","context":"lab","machines":[` +
		`{"name":"guest","contact":"guest.lab.example.test","addresses":["198.51.100.20","192.0.2.20"],` +
		`"os":"installed","provider":"lab","clusters":[],"lifecycle":"applied","declared":true},` +
		`{"name":"node","addresses":[],"os":"provided","clusters":["ocp"],"lifecycle":"not-applied","declared":true}` +
		`],"powerRead":false},"diagnostics":[],"logs":[]}` + "\n"
	if out.String() != want {
		t.Fatalf("JSON = %q, want %q", out.String(), want)
	}
}

// A consumer tells a reading nobody asked for from one that came back with no
// answer through the result, because both leave the row's power empty.
func TestMachineListJSONSaysWhetherControllersWereAsked(t *testing.T) {
	result := machineList()
	result.PowerRead, result.Machines[0].Power = true, "off"
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", result, false, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"lifecycle":"applied","power":"off"`) || !strings.Contains(out.String(), `"powerRead":true`) {
		t.Fatalf("JSON = %q", out.String())
	}
}

// A row omits a scalar the Machine does not have instead of writing it empty,
// so a consumer reads an absent power as no reading at all, never as a reading
// that came back unknown.
func TestMachineListJSONOmitsAbsentScalars(t *testing.T) {
	result := &inventory.ListResult{Context: "lab", PowerRead: true, Machines: []inventory.MachineRow{
		{Name: "rhel-01", Address: "rhel-01.lab.example.test", IPs: []string{"198.51.100.11"}, OS: "installed", Provider: "lab-libvirt", Clusters: []string{}, Lifecycle: "applied", Power: "unknown"},
		{Name: "sno-01", OS: "provided", Clusters: []string{"sno"}, Lifecycle: "not-applied"},
	}}
	var out bytes.Buffer
	if err := writeMachineList(WithPresentation(&out, PresentationOptions{Width: 220}), "machine list", result, false, true); err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Result struct {
			Machines []map[string]json.RawMessage `json:"machines"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || len(envelope.Result.Machines) != 2 {
		t.Fatalf("JSON = %s: %v", out.String(), err)
	}
	read, absent := envelope.Result.Machines[0], envelope.Result.Machines[1]
	for _, key := range []string{"contact", "provider", "power"} {
		if _, found := absent[key]; found {
			t.Errorf("a Machine with no %s wrote the key: %s", key, out.String())
		}
		if _, found := read[key]; !found {
			t.Errorf("a Machine with a %s omitted it: %s", key, out.String())
		}
	}
	if string(absent["addresses"]) != "[]" || string(absent["clusters"]) != `["sno"]` {
		t.Errorf("collections = %s and %s, want [] and [\"sno\"]", absent["addresses"], absent["clusters"])
	}
	if string(read["power"]) != `"unknown"` {
		t.Errorf("the reading that came back unknown = %s", read["power"])
	}
}

func TestMachineListRefusesToPresentAnIncompleteRow(t *testing.T) {
	if validMachineList(nil) || validMachineList(&inventory.ListResult{}) {
		t.Fatal("an empty result was presented")
	}
	if validMachineList(&inventory.ListResult{Context: "lab", Machines: []inventory.MachineRow{{Name: "guest"}}}) {
		t.Fatal("a row with no lifecycle position was presented")
	}
	unreadable := []inventory.MachineRow{{Name: "guest", Lifecycle: "applied", Power: "paused"}}
	if validMachineList(&inventory.ListResult{Context: "lab", Machines: unreadable, PowerRead: true}) {
		t.Fatal("a power state this command cannot name was presented")
	}
	unasked := []inventory.MachineRow{{Name: "guest", Lifecycle: "applied", Power: "on"}}
	if validMachineList(&inventory.ListResult{Context: "lab", Machines: unasked}) {
		t.Fatal("a reading was presented although no controller was asked")
	}
}

func batchOf(rows ...power.Result) *power.Results {
	return &power.Results{Context: "lab", Verb: "stop", Machines: rows}
}

func TestPowerResultReportsTheProvedStateAndWhetherItChanged(t *testing.T) {
	var out bytes.Buffer
	result := batchOf(power.Result{Context: "lab", Machine: "guest", Verb: "stop", Power: "off", Previous: "on", Changed: true})
	if err := writeMachinePower(&out, "machine stop", result, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "✓ Machine is off") || !strings.Contains(out.String(), "Previous") {
		t.Fatalf("human output = %q", out.String())
	}
	var settled bytes.Buffer
	unchanged := batchOf(power.Result{Context: "lab", Machine: "guest", Verb: "stop", Power: "off", Previous: "off"})
	if err := writeMachinePower(&settled, "machine stop", unchanged, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(settled.String(), "○ Machine is off") {
		t.Fatalf("settled output = %q", settled.String())
	}
	var encoded bytes.Buffer
	if err := writeMachinePower(&encoded, "machine stop", result, true); err != nil {
		t.Fatal(err)
	}
	want := `{"schemaVersion":"v1alpha1","command":"machine stop","ok":true,"exitCode":0,` +
		`"result":{"kind":"MachinePower","context":"lab","verb":"stop","machines":[{"machine":"guest","power":"off","previous":"on","changed":true,"logs":[]}]},` +
		`"diagnostics":[],"logs":[]}` + "\n"
	if encoded.String() != want {
		t.Fatalf("JSON = %q, want %q", encoded.String(), want)
	}
}

// A controller that reported no earlier state leaves previous out rather than
// claiming an empty one.
func TestMachinePowerJSONOmitsAnUnreportedPrevious(t *testing.T) {
	for _, test := range []struct {
		previous string
		want     string
	}{
		{previous: "", want: `"power":"off","changed":true,"logs":[]`},
		{previous: "on", want: `"power":"off","previous":"on","changed":true,"logs":[]`},
	} {
		var out bytes.Buffer
		result := batchOf(power.Result{Context: "lab", Machine: "guest", Verb: "stop", Power: "off", Previous: test.previous, Changed: true})
		if err := writeMachinePower(&out, "machine stop", result, true); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), test.want) {
			t.Errorf("previous %q encoded %s, want %s", test.previous, out.String(), test.want)
		}
	}
}

// A power run retains what its adapter printed, so the result names it the way
// an operation names its logs: the directory to open in the human result, and
// the path inside the context's state in JSON.
func TestPowerResultNamesWhereItsAdapterOutputWasRetained(t *testing.T) {
	var out bytes.Buffer
	result := batchOf(power.Result{
		Context: "lab", Machine: "guest", Verb: "stop", Power: "off", Previous: "on", Changed: true,
		LogLocation: "/var/log/bootwright/contexts/lab/runs/run-000003.output",
		Logs:        []string{"contexts/lab/runs/run-000003.output"},
	})
	if err := writeMachinePower(&out, "machine stop", result, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Logs      /var/log/bootwright/contexts/lab/runs/run-000003.output\n") {
		t.Fatalf("the result did not name where its output is: %q", out.String())
	}
	var encoded bytes.Buffer
	if err := writeMachinePower(&encoded, "machine stop", result, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded.String(), `"logs":["contexts/lab/runs/run-000003.output"]`) {
		t.Fatalf("JSON = %q", encoded.String())
	}
}

// Display escapes each cell and field once, so a backslash reads as the two
// JSON's safe display text carries and never as four.
func TestMachineListAndPowerTextEscapeOnce(t *testing.T) {
	raw := func(label string) string { return label + `\x` }
	shown := func(label string) string { return label + `\\x` }
	listing := &inventory.ListResult{Context: "lab", PowerRead: true, Machines: []inventory.MachineRow{{
		Name: raw("name"), Declared: true, Address: raw("address"), IPs: []string{raw("ip1"), raw("ip2")}, OS: raw("os"),
		Provider: raw("provider"), Clusters: []string{raw("c1"), raw("c2")}, Lifecycle: raw("lifecycle"), Power: raw("power"),
	}}}
	var list bytes.Buffer
	if err := writeMachineList(WithPresentation(&list, PresentationOptions{Width: 220}), "machine list", listing, false, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(list.String(), "\n"), "\n")
	want := []string{
		shown("name"), shown("address"), shown("ip1") + "," + shown("ip2"), shown("os"), shown("provider"),
		shown("c1") + "," + shown("c2"), shown("lifecycle"), shown("power"),
	}
	if len(lines) != 2 || !slices.Equal(strings.Fields(lines[1]), want) {
		t.Fatalf("machine list = %q, want the row %q", list.String(), want)
	}
	result := batchOf(power.Result{
		Context: "lab", Machine: raw("machine"), Verb: "stop", Power: raw("power"), Previous: raw("previous"),
		Changed: true, LogLocation: raw("location"),
	})
	var text bytes.Buffer
	if err := writeMachinePower(&text, "machine stop", result, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text.String(), `\\\\`) {
		t.Fatalf("power text escaped a value twice: %q", text.String())
	}
	for _, want := range []string{
		"✓ Machine is " + shown("power") + "\n", "    Machine   " + shown("machine") + "\n",
		"    Power     " + shown("power") + "\n", "    Previous  " + shown("previous") + "\n",
		"    Logs      " + shown("location") + "\n",
	} {
		if !strings.Contains(text.String(), want) {
			t.Fatalf("power text = %q, missing %q", text.String(), want)
		}
	}
}

func TestPowerRefusesToPresentAStateItCannotName(t *testing.T) {
	if validMachinePower(nil, false) || validMachinePower(batchOf(power.Result{Machine: "guest", Power: "paused"}), false) {
		t.Fatal("an unreportable power state was presented")
	}
	if validMachinePower(batchOf(power.Result{Machine: "guest", Power: "off"}, power.Result{Machine: "other"}), false) {
		t.Fatal("an unsettled row was presented as a success")
	}
	if !validMachinePower(batchOf(power.Result{Machine: "guest", Power: "off"}, power.Result{Machine: "other"}), true) {
		t.Fatal("an unsettled row was refused beside the failure that explains it")
	}
	if validMachinePower(&power.Results{Context: "lab", Verb: "stop"}, true) {
		t.Fatal("a batch with no admitted row was presented")
	}
}

// A run that fails once its runtime is lent, however it fails, names the
// output it retained in its JSON failure envelope: an adapter that timed out,
// a canceled or interrupted run, and one whose service answered nothing
// presentable.
func TestAFailedPowerRunNamesItsOutputInEveryFailureEnvelope(t *testing.T) {
	const retained = "contexts/lab/runs/run-000003.output"
	for _, test := range []struct {
		name      string
		err       error
		interrupt bool
		code      int
		want      string
	}{
		{name: "deadline", err: context.DeadlineExceeded, code: 1, want: "runtime.deadline"},
		{name: "canceled", err: context.Canceled, code: 1, want: "runtime.canceled"},
		{name: "interrupted", interrupt: true, code: 130, want: "runtime.interrupted"},
		{name: "unsupported", err: errors.New("the adapter answered nothing"), code: 1, want: "runtime.internal"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var cancel context.CancelCauseFunc
			record := &dispatchRecord{err: test.err}
			record.result.power = batchOf(power.Result{Machine: "guest", LogLocation: "/var/log/bootwright/contexts/lab/runs/run-000003.output", Logs: []string{retained}})
			if test.interrupt {
				record.afterCall = func() { cancel(ErrInterrupted) }
			}
			var out, errOut bytes.Buffer
			code := New(Config{Out: &out, ErrOut: &errOut, Services: dispatchSpies(record), BeginOperation: func(ctx context.Context) (context.Context, func()) {
				ctx, cancel = context.WithCancelCause(ctx)
				return ctx, func() { cancel(nil) }
			}}).Run(context.Background(), []string{"machine", "stop", "--name", "guest", "--yes", "--output", "json"})
			var envelope struct {
				Result      any
				Diagnostics []diagnostic
				Logs        []string
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || code != test.code || errOut.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q: %v", code, out.String(), errOut.String(), err)
			}
			if envelope.Result != nil || len(envelope.Diagnostics) != 1 || envelope.Diagnostics[0].Code != test.want {
				t.Fatalf("envelope = %s", out.String())
			}
			if !slices.Equal(envelope.Logs, []string{retained}) {
				t.Fatalf("the failure envelope named %q, not the run's retained output", envelope.Logs)
			}
		})
	}
}
