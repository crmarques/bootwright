package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/registeredpower"
)

func TestMachineArmTableMatchesPorts(t *testing.T) {
	documented := machineArmTable(t)
	runner := &contractRunner{}
	resolver := withContractHostPorts(buildCapabilitiesWith(systemClock{}, exampleControllerPorts(t), runner, exampleMediaRecords{}), runner)
	for _, binding := range resolver.Bindings() {
		bound, _ := resolver.Resolve(binding.Kind, binding.Implementation)
		if bound.Contract().Role != capability.RealizesMachine {
			continue
		}
		name := binding.Implementation
		cells, found := documented[name]
		if !found {
			t.Errorf("%s has no row in the Machine arm lifecycle contract", name)
			continue
		}
		delete(documented, name)
		t.Run(name, func(t *testing.T) {
			want := machineArmContract(t, resolver, runner, binding, bound)
			for index, field := range []string{"role", "registered power", "quiescence", "removal", "data loss", "root reset", "claim keys", "containment", "capacity admission", "abandon loci"} {
				if cells[index] != want[index] {
					t.Errorf("%s = %q, want %q", field, cells[index], want[index])
				}
			}
		})
	}
	for name := range documented {
		t.Errorf("%s has a Machine arm row without a realizing binding", name)
	}
}

func machineArmTable(t *testing.T) map[string][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "substrates.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(data), "\n## Machine arm lifecycle contract\n")
	if !found {
		t.Fatal("Machine arm lifecycle contract is missing")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	rows := map[string][]string{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		fields := strings.Split(strings.Trim(line, "|"), "|")
		if len(fields) != 11 {
			t.Fatalf("expected 11 columns in %q", line)
		}
		for i, field := range fields {
			fields[i] = strings.Trim(strings.TrimSpace(field), "`")
		}
		if _, exists := rows[fields[0]]; exists {
			t.Fatalf("duplicate row for %s", fields[0])
		}
		rows[fields[0]] = fields[1:]
	}
	return rows
}

func machineArmContract(t *testing.T, resolver capabilityResolver, runner *contractRunner, binding lifecycle.CapabilityBinding, bound lifecycle.Capability) []string {
	t.Helper()
	corpus := contractRows()
	index := slices.IndexFunc(corpus, func(row contractRow) bool { return row.implementation == binding.Implementation })
	if index < 0 {
		t.Fatalf("no contract fixture for %s", binding.Implementation)
	}
	row := corpus[index]
	example := contractExampleOf(t, resolver, runner, row.example)
	frozen := example.frozen(contractIdentity(binding))
	if len(frozen) == 0 {
		t.Fatalf("%s plans no Machine in its contract fixture", binding.Implementation)
	}
	block := frozen[0]
	execution := contractExecutionOf(t, row, example, block, newContractSeed(example))
	evidence := contractPresence(t, row, execution, block.RequestDigest)
	realizer, ok := bound.(registeredpower.RegisteredPower)
	if !ok {
		t.Fatalf("%s has no registered power port", binding.Implementation)
	}
	proof := lifecycle.BlockEvidence{Operation: execution.Operation, Verb: reconciliation.Apply, State: reconciliation.BlockDone,
		Block: block, Kind: block.Kind, Object: block.Object, Implementation: block.Implementation, Evidence: evidence}
	request, _, err := power.RegisteredRequest(proof, power.Stop, realizer)
	if err != nil {
		t.Fatal(err)
	}
	removal, err := bound.Removal(t.Context(), block)
	if err != nil {
		t.Fatal(err)
	}
	contract := bound.Contract()
	deletion, _ := bound.(lifecycle.MachineDeletion)
	release, _ := bound.(lifecycle.MachineRelease)
	deletes, releases := deletion != nil && deletion.DeletesMachine(block), release != nil && release.ReleasesMachine(block)
	if deletes == releases || deletes != contract.Has(capability.Deletion) || releases != contract.Has(capability.Release) {
		t.Fatalf("%s disposition conflicts with its contract: deletes %t, releases %t", block.ID, deletes, releases)
	}
	loci, _ := bound.(lifecycle.RemovalLoci)
	abandons := armCell(loci != nil && len(loci.Loci(block)) != 0, "present", "none")
	if hosted, offers := bound.(lifecycle.HostedAbandonment); offers && abandons == "none" {
		if host, guest, err := hosted.AbandonHost(block); err == nil && guest && host == "" {
			abandons = "remote provider host only"
		}
	}
	allocations, err := libvirt.CapacityAllocations(example.state.Effective(), example.apply.Context.Name)
	if err != nil {
		t.Fatal(err)
	}
	capacityAdmission := "none"
	for _, allocation := range allocations {
		if allocation.Machine == block.Object {
			capacityAdmission = "libvirt capacity"
		}
	}
	claimKeys := armClaimKeys(t, bound, example.plans[row.binding()], block, example.apply.Context.Name, evidence)
	return []string{
		string(contract.Role), substrate.ControllerName(request.Arm), armCell(contract.ProbesQuiescence, "native observation", "start power"),
		armCell(deletes, "delete", "release"),
		armCell(slices.Contains(reconciliation.ConsumedBy(removal.Effects), reconciliation.AuthorizationDataLoss), "data-loss", "none"),
		armCell(contract.Has(capability.RootReset), contract.RootReset.Implementation, "none"), claimKeys,
		armContainment(t, bound, block, request.Arm), capacityAdmission, abandons,
	}
}

func armContainment(t *testing.T, bound lifecycle.Capability, block reconciliation.Block, arm substrate.Arm) string {
	t.Helper()
	container, hasPort := bound.(lifecycle.PowerContainment)
	if !hasPort {
		return "none"
	}
	external, err := container.PowerContainer(block)
	if err != nil {
		t.Fatal(err)
	}
	if arm != substrate.ArmKubeVirt {
		return armCell(external.Object != "", "host cluster", "none")
	}
	hosted := kubevirtPowerProof(t, func(request *kubevirt.MachineRequest, _ *kubevirt.MachineEvidence) {
		request.KubeconfigRef, request.HostCluster = "", "host"
	})
	host, err := container.PowerContainer(hosted.Block)
	if err != nil || host.Object != "host" || external.Object != "" {
		t.Fatalf("KubeVirt containment returned external %+v, hosted %+v, %v", external, host, err)
	}
	return "hostClusterRef only"
}

func armClaimKeys(t *testing.T, bound lifecycle.Capability, plan lifecycle.CapabilityPlan, block reconciliation.Block, contextName string, evidence json.RawMessage) string {
	t.Helper()
	reservations := slices.Clone(plan.Reservations)
	for _, entry := range plan.SSHReservations {
		reservations = append(reservations, entry.Reservation)
	}
	if claimer, found := bound.(lifecycle.ProvingClaimer); found {
		claim, proved, err := claimer.ProvedClaim(contextName, block, evidence)
		if err != nil || !proved {
			t.Fatalf("%s claim = %+v, %t, %v", block.ID, claim, proved, err)
		}
		reservations = append(reservations, claim)
	}
	var classes []string
	for _, reservation := range reservations {
		if reservation.Service != block.Object {
			continue
		}
		for _, text := range reservation.Keys {
			key, ok := infrastructureservices.ParseKey(text)
			if !ok {
				t.Fatalf("%s holds an invalid claim key", block.ID)
			}
			classes = append(classes, key.Class)
		}
	}
	if len(classes) == 0 {
		return "none"
	}
	slices.Sort(classes)
	return strings.Join(slices.Compact(classes), ", ")
}

func armCell(condition bool, yes, no string) string {
	if condition {
		return yes
	}
	return no
}
