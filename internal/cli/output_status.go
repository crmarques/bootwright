package cli

import (
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type statusResult struct {
	Context         resultContext          `json:"context"`
	Verdict         string                 `json:"verdict,omitempty"`
	MutationActive  bool                   `json:"mutationActive"`
	Holders         []statusHolder         `json:"holders,omitempty"`
	SetupChecks     []statusCheck          `json:"setupChecks"`
	Desired         statusDesired          `json:"desired"`
	Clusters        []statusCluster        `json:"clusters"`
	StorageClusters []statusStorageCluster `json:"storageClusters"`
	Machines        []statusMachine        `json:"machines,omitempty"`
	Shared          []statusService        `json:"shared"`
	Owned           []statusOwned          `json:"owned,omitempty"`
	AddonObjects    []statusAddonObject    `json:"addonObjects,omitempty"`
	Secrets         statusSecrets          `json:"secrets"`
	Readiness       []statusReadiness      `json:"readiness"`
	NextSteps       []string               `json:"nextSteps"`
	PowerIntents    []statusPowerIntent    `json:"powerIntents,omitempty"`
	Lifecycle       *statusLifecycle       `json:"lifecycle"`
	Registration    *statusRegistration    `json:"registration,omitempty"`
	Handoff         statusHandoff          `json:"handoff"`
	Contradictions  []string               `json:"contradictions"`
	Damaged         []statusDamage         `json:"damaged,omitempty"`
	Capacity        *statusCapacity        `json:"capacity,omitempty"`
	OutdatedClients []outdatedClient       `json:"outdatedClients,omitempty"`
	Paths           []statusPath           `json:"paths,omitempty"`
}

type statusPowerIntent struct {
	Machine   string `json:"machine"`
	Operation string `json:"operation"`
	Step      string `json:"step"`
	Found     string `json:"found"`
}

type statusOwned struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Life     string `json:"life"`
	Declared *bool  `json:"declared,omitempty"`
}

type statusAddonObject struct {
	Instance  string `json:"instance"`
	Step      string `json:"step"`
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	UID       string `json:"uid"`
}

type statusMachine struct {
	Name      string   `json:"name"`
	Site      string   `json:"site,omitempty"`
	Declared  *bool    `json:"declared,omitempty"`
	Lifecycle string   `json:"lifecycle"`
	Blocking  []string `json:"blocking"`
}

type statusHolder struct {
	Command string `json:"command"`
	PID     int    `json:"pid"`
	Since   string `json:"since"`
	Stopped bool   `json:"stopped"`
}

type statusDamage struct {
	Scope   string `json:"scope"`
	Subject string `json:"subject"`
	Refusal string `json:"code"`
	Message string `json:"message"`
	Exit    string `json:"exit"`
}

func displayStatusDamage(damaged []contexts.Damage) []statusDamage {
	if len(damaged) == 0 {
		return nil
	}
	out := make([]statusDamage, 0, len(damaged))
	for _, damage := range damaged {
		out = append(out, statusDamage{
			Scope: escapeDisplayLine(string(damage.Scope)), Subject: escapeDisplayLine(damage.Subject), Refusal: escapeDisplayLine(damage.Code),
			Message: escapeDisplayLine(damage.Message), Exit: escapeDisplayLine(damage.Exit),
		})
	}
	return out
}

type outdatedClient struct {
	Kind    string `json:"kind"`
	Release string `json:"release"`
	Minimum string `json:"minimum"`
	Apply   string `json:"apply"`
}

func displayOutdatedClients(clients []lifecycle.OutdatedClient) []outdatedClient {
	if len(clients) == 0 {
		return nil
	}
	out := make([]outdatedClient, 0, len(clients))
	for _, client := range clients {
		out = append(out, outdatedClient{
			Kind: escapeDisplayLine(client.Kind), Release: escapeDisplayLine(client.Release),
			Minimum: escapeDisplayLine(client.Minimum), Apply: escapeDisplayLine(client.Apply),
		})
	}
	return out
}

func (statusResult) resultKind() string { return "ContextStatus" }

type statusHandoff struct {
	Ready   bool     `json:"ready"`
	Reasons []string `json:"reasons"`
}

type statusCheck struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

type statusDesired struct {
	Revision    string          `json:"revision"`
	Environment string          `json:"environment"`
	Counts      admissionCounts `json:"counts"`
}

type statusCluster struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	Undeclared bool   `json:"undeclared,omitempty"`
}

type statusStorageCluster struct {
	Name       string           `json:"name"`
	Kind       string           `json:"kind"`
	Status     string           `json:"status"`
	Undeclared bool             `json:"undeclared,omitempty"`
	Resources  []statusResource `json:"resources"`
}

type statusResource struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type statusService struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Machine string `json:"machine"`
	Status  string `json:"status"`
}

type statusReadiness struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Remedy string `json:"remedy"`
}

type statusSecrets struct {
	Declared int `json:"declared"`
	Bindings int `json:"bindings"`
}

// statusLifecycle leaves out the registering build and the host log directory,
// which only a person reads.
type statusLifecycle struct {
	Operation    string          `json:"operation"`
	Verb         string          `json:"verb"`
	State        string          `json:"state"`
	Next         string          `json:"next"`
	AnotherBuild bool            `json:"anotherBuild"`
	Lineage      []statusLineage `json:"lineage,omitempty"`
	Stage        *statusStage    `json:"stage,omitempty"`
	Finalization string          `json:"finalization,omitempty"`
	Restore      *statusRestore  `json:"restore,omitempty"`
	Blocks       []statusBlock   `json:"blocks"`
	Logs         []string        `json:"logs"`
	Live         []statusLive    `json:"live"`
}

type statusRestore struct {
	Admitted  bool                  `json:"admitted"`
	Refused   *statusRestoreRefusal `json:"refused,omitempty"`
	Unchecked *statusRestoreReason  `json:"unchecked,omitempty"`
}

type statusRestoreRefusal struct {
	Stop    string `json:"code"`
	Message string `json:"message"`
	Remedy  string `json:"remedy"`
	Floor   string `json:"floor,omitempty"`
}

type statusRestoreReason struct {
	Reason string `json:"reason"`
}

func displayRestore(verdict *lifecycle.RestoreVerdict) *statusRestore {
	if verdict == nil {
		return nil
	}
	shown := &statusRestore{Admitted: verdict.Admitted}
	if verdict.Refused != nil {
		shown.Refused = &statusRestoreRefusal{Stop: escapeDisplayLine(verdict.Refused.Code), Message: escapeDisplayLine(verdict.Refused.Message), Remedy: escapeDisplayLine(verdict.Refused.Remedy), Floor: escapeDisplayLine(verdict.Refused.Floor)}
	}
	if verdict.Unchecked != "" {
		shown.Unchecked = &statusRestoreReason{Reason: escapeDisplayLine(verdict.Unchecked)}
	}
	return shown
}

func restoreRows(verdict *lifecycle.RestoreVerdict) []field {
	switch {
	case verdict == nil:
		return nil
	case verdict.Refused != nil:
		return []field{{Label: "Restore", Value: "refused (" + displayValue(verdict.Refused.Code) + "): " + displayValue(verdict.Refused.Message)}, {Label: "Remedy", Value: displayValue(verdict.Refused.Remedy)}}
	case verdict.Unchecked != "":
		return []field{{Label: "Restore", Value: "unchecked: " + displayValue(verdict.Unchecked)}}
	}
	return []field{{Label: "Restore", Value: "admitted"}}
}

type statusRegistration struct {
	State        string `json:"state"`
	Reservations int    `json:"reservations"`
}

type statusStage struct {
	Floor     string   `json:"floor"`
	Clusters  []string `json:"clusters"`
	Objects   []string `json:"objects,omitempty"`
	TakenBack []string `json:"takenBack"`
}

type statusLineage struct {
	Operation string `json:"operation"`
	Verb      string `json:"verb"`
	State     string `json:"state"`
}

type statusBlock struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	Stage       string            `json:"stage"`
	State       string            `json:"state"`
	Outcome     string            `json:"outcome"`
	Attempts    int               `json:"attempts"`
	Unresolved  *statusUnresolved `json:"unresolved,omitempty"`
	Failure     *statusFailure    `json:"failure,omitempty"`
	WaitsFor    []string          `json:"waitsFor,omitempty"`
}

type statusUnresolved struct {
	Reason string `json:"reason"`
	Remedy string `json:"remedy"`
}

type statusFailure struct {
	Diagnostic string `json:"code"`
	Reason     string `json:"reason"`
	Remedy     string `json:"remedy,omitempty"`
}

func displayFailure(failure *lifecycle.BlockFailure) *statusFailure {
	if failure == nil {
		return nil
	}
	return &statusFailure{Diagnostic: escapeDisplayLine(failure.Code), Reason: escapeDisplayLine(failure.Message), Remedy: escapeDisplayLine(failure.Remedy)}
}

func displayHolders(holders []contexts.Holder) []statusHolder {
	out := make([]statusHolder, 0, len(holders))
	for _, holder := range holders {
		out = append(out, statusHolder{Command: escapeDisplayLine(holderCommand(holder)), PID: holder.PID,
			Since: holder.Since.UTC().Format(time.RFC3339), Stopped: holder.Stopped})
	}
	return out
}

func holderCommand(holder contexts.Holder) string {
	if holder.Command == "" {
		return "bootwright"
	}
	return "bootwright " + holder.Command
}

func displayStatus(result *lifecycle.StatusResult) statusResult {
	out := statusResult{
		Context:        resultContext{Name: escapeDisplayLine(result.Context.Name), Mode: escapeDisplayLine(result.Context.Mode)},
		Verdict:        lifecycle.StatusVerdict(result),
		MutationActive: result.MutationActive,
		Holders:        displayHolders(result.Holders),
		SetupChecks:    make([]statusCheck, 0, len(result.SetupChecks)),
		Desired: statusDesired{
			Revision: escapeDisplayLine(result.Desired.Revision), Environment: escapeDisplayLine(result.Desired.Environment),
			Counts: admissionCounts{FilesSeen: result.Desired.Files, ObjectsDecoded: result.Desired.Objects},
		},
		Clusters:        displayStatusClusters(result.Clusters),
		StorageClusters: displayStatusStorageClusters(result.StorageClusters),
		Shared:          make([]statusService, 0, len(result.Shared)),
		Secrets:         statusSecrets{Declared: result.Secrets.Declared, Bindings: result.Secrets.Bindings},
		Readiness:       displayStatusReadiness(result.Readiness),
		NextSteps:       displayLines(result.NextSteps),
		PowerIntents:    displayPowerIntents(result.PowerIntents),
		Handoff:         statusHandoff{Ready: result.Handoff.Ready, Reasons: displayLines(result.Handoff.Reasons)},
		Contradictions:  displayLines(result.Contradictions),
		Damaged:         displayStatusDamage(result.Damaged),
		Capacity:        displayStatusCapacity(result.Capacity),
		OutdatedClients: displayOutdatedClients(result.OutdatedClients),
		Paths:           displayPaths(result.Paths),
	}
	for _, check := range result.SetupChecks {
		out.SetupChecks = append(out.SetupChecks, statusCheck{ID: escapeDisplayLine(check.ID), Status: escapeDisplayLine(check.Status)})
	}
	for _, service := range result.Shared {
		out.Shared = append(out.Shared, statusService{
			Kind: escapeDisplayLine(service.Kind), Name: escapeDisplayLine(service.Name),
			Machine: escapeDisplayLine(service.Machine), Status: escapeDisplayLine(string(service.Status)),
		})
	}
	for _, owned := range result.Owned {
		row := statusOwned{
			Kind: escapeDisplayLine(owned.Kind), Name: escapeDisplayLine(owned.Name),
			Life: escapeDisplayLine(string(owned.Life)),
		}
		if !owned.DeclarationUnreadable {
			row.Declared = &owned.Declared
		}
		out.Owned = append(out.Owned, row)
	}
	for _, object := range result.AddonObjects {
		out.AddonObjects = append(out.AddonObjects, statusAddonObject{
			Instance: escapeDisplayLine(object.Instance), Step: escapeDisplayLine(object.Step),
			Group: escapeDisplayLine(object.Group), Kind: escapeDisplayLine(object.Kind),
			Namespace: escapeDisplayLine(object.Namespace), Name: escapeDisplayLine(object.Name),
			UID: escapeDisplayLine(object.UID),
		})
	}
	for _, machine := range result.Machines {
		row := statusMachine{
			Name: escapeDisplayLine(machine.Name), Site: escapeDisplayLine(machine.Site), Lifecycle: escapeDisplayLine(machine.Lifecycle),
			Blocking: displayLines(machine.Blocking),
		}
		if !machine.DeclarationUnreadable {
			row.Declared = &machine.Declared
		}
		out.Machines = append(out.Machines, row)
	}
	if summary := result.Lifecycle; summary != nil {
		blocks := make([]statusBlock, 0, len(summary.Blocks))
		for _, block := range summary.Blocks {
			outcome := block.Outcome
			if outcome == "" {
				outcome = block.State
			}
			row := statusBlock{
				ID: escapeDisplayLine(block.ID), Description: escapeDisplayLine(block.Description),
				Stage: escapeDisplayLine(block.Stage), State: escapeDisplayLine(block.State), Outcome: escapeDisplayLine(outcome), Attempts: block.Attempts,
			}
			if block.Unresolved != nil {
				row.Unresolved = &statusUnresolved{Reason: escapeDisplayLine(block.Unresolved.Reason), Remedy: escapeDisplayLine(block.Unresolved.Remedy)}
			}
			row.Failure = displayFailure(block.Failure)
			row.WaitsFor = displayLines(block.WaitsFor)
			blocks = append(blocks, row)
		}
		out.Lifecycle = &statusLifecycle{
			Operation: escapeDisplayLine(summary.Operation), Verb: escapeDisplayLine(summary.Verb),
			State: escapeDisplayLine(summary.State), Next: escapeDisplayLine(summary.Next),
			AnotherBuild: summary.AnotherBuild, Blocks: blocks, Logs: displayLines(summary.Logs), Live: displayLive(summary.Live),
			Finalization: escapeDisplayLine(summary.Finalization), Restore: displayRestore(summary.Restore),
		}
		out.Lifecycle.Stage = displayStage(summary.Floor, summary.Clusters, summary.Objects, summary.TakenBack)
		for _, entry := range summary.Lineage {
			out.Lifecycle.Lineage = append(out.Lifecycle.Lineage, statusLineage{
				Operation: escapeDisplayLine(entry.Operation), Verb: escapeDisplayLine(entry.Verb), State: escapeDisplayLine(entry.State),
			})
		}
	}
	if registration := result.Registration; registration != nil {
		out.Registration = &statusRegistration{State: escapeDisplayLine(registration.State), Reservations: registration.Reservations}
	}
	return out
}

func displayStatusReadiness(gaps []lifecycle.ReadinessGap) []statusReadiness {
	out := make([]statusReadiness, 0, len(gaps))
	for _, gap := range gaps {
		out = append(out, statusReadiness{
			Kind: escapeDisplayLine(gap.Kind), Name: escapeDisplayLine(gap.Name),
			State: escapeDisplayLine(gap.State), Remedy: escapeDisplayLine(gap.Remedy),
		})
	}
	return out
}

func displayStatusClusters(clusters []lifecycle.ClusterSummary) []statusCluster {
	out := make([]statusCluster, 0, len(clusters))
	for _, cluster := range clusters {
		out = append(out, statusCluster{
			Name: escapeDisplayLine(cluster.Name), Kind: escapeDisplayLine(cluster.Kind), Status: escapeDisplayLine(string(cluster.Status)), Undeclared: cluster.Undeclared,
		})
	}
	return out
}

func displayStatusStorageClusters(clusters []lifecycle.ClusterSummary) []statusStorageCluster {
	out := make([]statusStorageCluster, 0, len(clusters))
	for _, cluster := range clusters {
		resources := make([]statusResource, 0, len(cluster.Resources))
		for _, r := range cluster.Resources {
			resources = append(resources, statusResource{Kind: escapeDisplayLine(r.Kind), Name: escapeDisplayLine(r.Name), Status: escapeDisplayLine(string(r.Status))})
		}
		out = append(out, statusStorageCluster{
			Name: escapeDisplayLine(cluster.Name), Kind: escapeDisplayLine(cluster.Kind), Status: escapeDisplayLine(string(cluster.Status)), Undeclared: cluster.Undeclared, Resources: resources,
		})
	}
	return out
}

// writeLifecycleStatus presents the JSON membership in the JSON order. The
// human text passes raw values, because display escapes each one it writes.
func writeLifecycleStatus(out io.Writer, result *lifecycle.StatusResult, jsonMode bool) error {
	if jsonMode {
		return writeEnvelope(out, newEnvelope("status", 0, displayStatus(result), displayDiagnostics(result.Warnings), []string{}))
	}
	var text display
	text.headline(statusHeadline(result))
	text.section("")
	mutation := "no"
	if result.MutationActive {
		mutation = "yes"
	}
	text.mutedFields(field{Label: "Mode", Value: displayValue(result.Context.Mode), Tone: "state"})
	text.mutedFields(field{Label: "Active mutation", Value: mutation, Tone: "state"})
	for _, holder := range result.Holders {
		value := holderCommand(holder) + " (pid " + strconv.Itoa(holder.PID) + ", since " + holder.Since.Local().Format("15:04:05")
		if holder.Stopped {
			value += ", process stopped"
		}
		text.mutedFields(field{Label: "Held by", Value: value + ")"})
	}
	for _, intent := range result.PowerIntents {
		text.mutedFields(field{Label: "Left on", Value: "Machine/" + intent.Machine + " by " + intent.Operation + " for " + intent.Step})
	}
	writeStatusCause(&text, result)
	if len(result.NextSteps) != 0 {
		title := "Next steps"
		if result.MutationActive {
			title = "Next steps after the mutation ends"
		}
		text.section(title)
		text.commands(result.NextSteps)
	}
	writeStatusLifecycle(&text, result)
	writeStatusRegistration(&text, result.Registration)
	text.section("Handoff")
	if result.Handoff.Ready {
		text.statusLine("ready", "ready")
	} else {
		text.statusLine("not ready", "pending")
		text.lines(result.Handoff.Reasons)
	}
	writeStatusSetup(&text, result.SetupChecks)
	writeStatusDesired(&text, result.Desired)
	writeStatusClusters(&text, "Clusters", result.Clusters)
	writeStatusClusters(&text, "Storage clusters", result.StorageClusters)
	writeStatusResources(&text, result.StorageClusters)
	writeStatusMachines(&text, result.Machines)
	writeStatusShared(&text, result.Shared)
	writeStatusOwned(&text, result.Owned)
	text.section("Secrets")
	text.fields(
		field{Label: "Declared", Value: strconv.Itoa(result.Secrets.Declared)},
		field{Label: "Bindings", Value: strconv.Itoa(result.Secrets.Bindings)},
	)
	writeStatusReadiness(&text, result.Readiness)
	writeStatusCapacity(&text, result.Capacity)
	writeStatusPaths(&text, result.Paths)
	return text.writeTo(out)
}

// writeStatusSetup labels each check as controller readiness does. A binding
// still pending says what publishes it.
func writeStatusSetup(text *display, checks []lifecycle.SetupCheck) {
	if len(checks) == 0 {
		return
	}
	text.section("Setup")
	rows := make([][]string, 0, len(checks))
	for _, check := range checks {
		row := []string{checkToken(check.Status), controllerActionLabel(check.ID)}
		if check.ID == "controller-binding" && check.Status == "pending" {
			row = append(row, "bound by the first apply")
		}
		rows = append(rows, row)
	}
	text.stateRows(rows, 0)
}

func writeStatusReadiness(text *display, gaps []lifecycle.ReadinessGap) {
	if len(gaps) == 0 {
		return
	}
	text.section("Recorded prerequisites")
	rows := make([][]string, 0, len(gaps))
	for _, gap := range gaps {
		rows = append(rows, []string{gap.State, strings.ToUpper(gap.Kind[:1]) + gap.Kind[1:] + "/" + gap.Name})
	}
	text.stateRows(rows, 0)
}

func writeStatusDesired(text *display, desired lifecycle.DesiredSummary) {
	text.section("Desired")
	text.mutedFields(
		field{Label: "Revision", Value: displayValue(desired.Revision)},
		field{Label: "Environment", Value: displayValue(desired.Environment)},
		field{Label: "Files seen", Value: strconv.Itoa(desired.Files)},
		field{Label: "Objects decoded", Value: strconv.Itoa(desired.Objects)},
	)
}

func writeStatusClusters(text *display, title string, clusters []lifecycle.ClusterSummary) {
	if len(clusters) == 0 {
		return
	}
	text.section(title)
	rows := make([][]string, 0, len(clusters))
	for _, cluster := range clusters {
		name := cluster.Kind + "/" + cluster.Name
		if cluster.Undeclared {
			name += " (no longer declared)"
		}
		rows = append(rows, []string{serviceStatusToken(cluster.Status), name})
	}
	text.resourceTable([]string{"State", "Cluster"}, rows, tableStyle{Kind: "cluster", Identity: 1, States: []int{0}})
}

func writeStatusOwned(text *display, objects []lifecycle.OwnedObjectSummary) {
	if len(objects) == 0 {
		return
	}
	text.section("Owned objects")
	rows := make([][]string, 0, len(objects))
	for _, object := range objects {
		name := object.Kind + "/" + object.Name
		if !object.DeclarationUnreadable && !object.Declared {
			name += " (no longer declared)"
		}
		rows = append(rows, []string{string(object.Life), name})
	}
	text.resourceTable([]string{"Life", "Object"}, rows, tableStyle{Kind: "owned object", Identity: 1, States: []int{0}})
}

func writeStatusResources(text *display, clusters []lifecycle.ClusterSummary) {
	var rows [][]string
	for _, cluster := range clusters {
		for _, r := range cluster.Resources {
			rows = append(rows, []string{serviceStatusToken(r.Status), r.Kind + "/" + r.Name, cluster.Name})
		}
	}
	if len(rows) == 0 {
		return
	}
	text.section("Storage resources")
	text.resourceTable([]string{"State", "Resource", "Cluster"}, rows, tableStyle{Kind: "resource", Identity: 1, States: []int{0}})
}

func writeStatusShared(text *display, services []lifecycle.ServiceSummary) {
	if len(services) == 0 {
		return
	}
	text.section("Shared services")
	rows := make([][]string, 0, len(services))
	for _, service := range services {
		rows = append(rows, []string{serviceStatusToken(service.Status), service.Kind + "/" + service.Name, displayValue(service.Machine)})
	}
	text.resourceTable([]string{"State", "Service", "Machine"}, rows, tableStyle{Kind: "service", Identity: 1, States: []int{0}})
}

func writeStatusMachines(text *display, machines []lifecycle.MachineSummary) {
	if len(machines) == 0 {
		return
	}
	rows := make([][]string, 0, len(machines))
	for _, machine := range machines {
		name := machine.Name
		if !machine.Declared && !machine.DeclarationUnreadable {
			name += " (no longer declared)"
		}
		rows = append(rows, []string{name, displayValue(machine.Site), machine.Lifecycle, displayValue(strings.Join(machine.Blocking, ", "))})
	}
	text.section("Machines")
	text.resourceTable([]string{"Name", "Site", "Lifecycle", "Blocking"}, rows, tableStyle{Kind: "machine", Identity: 0, States: []int{2}})
}

// writeStatusLifecycle adds what JSON leaves out: the build that registered
// the operation, which a removal is planned from and a refusal names as its
// remedy, and the host directory of its logs.
func displayStage(floor string, clusters, objects, takenBack []string) *statusStage {
	if floor == "" && len(objects) == 0 {
		return nil
	}
	stage := &statusStage{Floor: escapeDisplayLine(floor), Clusters: displayLines(clusters), TakenBack: displayLines(takenBack)}
	if len(objects) != 0 {
		stage.Objects = displayLines(objects)
	}
	return stage
}

func writeStatusLifecycle(text *display, result *lifecycle.StatusResult) {
	summary := result.Lifecycle
	if summary == nil {
		return
	}
	text.section("Lifecycle")
	rows := []field{
		{Label: "Operation", Value: displayValue(summary.Operation)},
		{Label: "Verb", Value: displayValue(summary.Verb)},
		{Label: "State", Value: displayValue(summary.State), Tone: "state"},
	}
	if summary.State == "running" && !result.MutationActive {
		rows = append(rows, field{Label: "Process", Value: "interrupted at read time: no process held the context; a command between its transactions reads the same"})
	}
	if summary.Finalization == lifecycle.FinalizationOwed {
		rows = append(rows, field{Label: "Finalization", Value: "owed at read time: the " + displayValue(summary.Verb) + " completed and its finalization did not, or a later apply had not registered; the next step finishes it without effects, and over a changed input then also plans the change"})
	}
	rows = append(rows, restoreRows(summary.Restore)...)
	text.verbatimFields(rows...)
	if summary.Floor != "" || len(summary.Objects) != 0 {
		stage := displayValue(summary.Floor) + " and every stage built on it"
		if len(summary.Objects) != 0 {
			stage = "the objects " + displayValue(strings.Join(summary.Objects, ", ")) + " and everything built on them"
		}
		if len(summary.TakenBack) != 0 {
			stage += ", taking back " + stepReferences(stepPositions(summary.Blocks), summary.TakenBack)
		}
		text.verbatimFields(field{Label: "Stage", Value: stage})
		if len(summary.Clusters) != 0 {
			text.verbatimFields(field{Label: "Clusters", Value: displayValue(strings.Join(summary.Clusters, ", "))})
		}
	}
	if len(summary.Lineage) != 0 {
		text.section("Lineage")
		lineage := make([]field, 0, len(summary.Lineage))
		for _, entry := range summary.Lineage {
			lineage = append(lineage, field{Label: "Operation", Value: displayValue(entry.Operation) + "  " + displayValue(entry.Verb) + "  " + displayValue(entry.State)})
		}
		text.verbatimFields(lineage...)
	}
	if len(summary.Blocks) != 0 {
		text.section("")
		text.lifecycleOutcomes(summary.Blocks)
	}
	var tail []field
	switch {
	case summary.Executable != "" && summary.AnotherBuild:
		tail = append(tail, field{Label: "Registered by", Value: summary.Executable + ", another build than this one"})
	case summary.Executable != "":
		tail = append(tail, field{Label: "Registered by", Value: summary.Executable})
	case summary.AnotherBuild:
		tail = append(tail, field{Label: "Registered by", Value: "another build than this one"})
	}
	tail = append(tail, logFields(result.LogLocation, logsHint{Context: result.Context.Name, Operation: summary.Operation, Running: result.MutationActive && summary.State == "running"})...)
	if len(tail) != 0 {
		text.section("")
		text.mutedVerbatimFields(tail...)
	}
	writeStatusLive(text, summary, result.Context.Name, result.MutationActive, result.ReadAt)
}

func statusHeadline(result *lifecycle.StatusResult) (string, string) {
	title := "Context " + result.Context.Name
	summary := result.Lifecycle
	state := ""
	switch {
	case summary != nil && summary.State == "running" && result.MutationActive:
		state = "running at read time"
	case summary != nil && summary.State == "running":
		state = "interrupted at read time"
	case summary != nil && (lifecycle.StatusVerdict(result) == lifecycle.VerdictWarn || summary.State == "failed" || summary.State == "unknown"):
		state = summary.State
	}
	if state != "" {
		title += ": " + strings.ToUpper(summary.Verb[:1]) + summary.Verb[1:] + " " + state
	}
	switch lifecycle.StatusVerdict(result) {
	case lifecycle.VerdictFail:
		if state == "" && len(result.Contradictions) != 0 {
			title += ": its records contradict"
		} else if state == "" && len(result.Damaged) != 0 {
			title += ": damaged"
		}
		return "FAIL", title
	case lifecycle.VerdictWarn:
		return "WARN", title
	}
	return "OK", title
}

func writeStatusCause(text *display, result *lifecycle.StatusResult) {
	if len(result.Contradictions) != 0 {
		text.section("Contradictions")
		text.lines(result.Contradictions)
	}
	if len(result.Damaged) != 0 {
		text.section("Damaged")
		for _, damage := range result.Damaged {
			text.lines([]string{damage.Message, "Next: " + damage.Exit})
		}
	}
	if result.Lifecycle == nil {
		return
	}
	for _, block := range result.Lifecycle.Blocks {
		if block.Failure != nil && block.Unresolved == nil {
			failed := []field{{Label: "Code", Value: block.Failure.Code}, {Label: "Reason", Value: block.Failure.Message}}
			if block.Failure.Remedy != "" {
				failed = append(failed, field{Label: "Remedy", Value: block.Failure.Remedy})
			}
			if block.Failure.Code != "" {
				failed = append(failed, field{Label: "Explain", Value: "bootwright explain --code " + block.Failure.Code})
			}
			text.section("Failed " + block.ID)
			text.fields(failed...)
		}
		if block.Unresolved == nil {
			continue
		}
		text.section("Unresolved " + block.ID)
		text.fields(
			field{Label: "Reason", Value: block.Unresolved.Reason},
			field{Label: "Remedy", Value: block.Unresolved.Remedy},
		)
	}
}

func writeStatusRegistration(text *display, registration *lifecycle.RegistrationSummary) {
	if registration == nil {
		return
	}
	text.section("Registration")
	if registration.State == lifecycle.RegistrationRegistering {
		text.lines([]string{"another process held the context's lease at read time, such as an apply that is registering"})
		return
	}
	text.lines([]string{"no operation was registered at read time; the context holds what an apply takes before it registers, " + strconv.Itoa(registration.Reservations) + " host reservations, and a command between its transactions reads the same"})
}

// serviceStatusToken presents a cluster or shared service status. A value
// outside the vocabulary proves nothing, so it never reads as a definite
// failure.
func serviceStatusToken(status lifecycle.RealizationStatus) string {
	switch status {
	case lifecycle.RealizationDone:
		return "[OK]"
	case lifecycle.RealizationPending:
		return "[PENDING]"
	case lifecycle.RealizationRetained:
		return "[RETAINED]"
	case lifecycle.RealizationFailed:
		return "[FAIL]"
	case lifecycle.RealizationUnsupported:
		return "[SKIPPED]"
	}
	return "[UNKNOWN]"
}

func displayPowerIntents(intents []lifecycle.PowerIntentSummary) []statusPowerIntent {
	var out []statusPowerIntent
	for _, intent := range intents {
		out = append(out, statusPowerIntent{Machine: escapeDisplayLine(intent.Machine), Operation: escapeDisplayLine(intent.Operation),
			Step: escapeDisplayLine(intent.Step), Found: escapeDisplayLine(intent.Found)})
	}
	return out
}
