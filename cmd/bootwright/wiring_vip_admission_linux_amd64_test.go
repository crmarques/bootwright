package main

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type vipAdmissionProbe struct {
	dials []netip.AddrPort
}

func (p *vipAdmissionProbe) Reach(_ context.Context, addr netip.Addr, ports []int) (vipprobe.Answer, vipprobe.Flow, error) {
	for _, port := range ports {
		p.dials = append(p.dials, netip.AddrPortFrom(addr, uint16(port)))
	}
	if addr == netip.MustParseAddr("198.51.100.10") {
		flow := vipprobe.Flow{Source: netip.MustParseAddrPort("198.51.100.2:20000"), Destination: netip.AddrPortFrom(addr, uint16(ports[0]))}
		return vipprobe.Answered, flow, nil
	}
	return vipprobe.Silent, vipprobe.Flow{}, nil
}

func (*vipAdmissionProbe) Neighbour(vipprobe.Flow) (net.HardwareAddr, bool, error) {
	return net.HardwareAddr{0x02, 0x00, 0x00, 0x00, 0x09, 0x0a}, true, nil
}

func TestVIPFreeDryRunAndApplyRefuseWithTheSameStop(t *testing.T) {
	t.Parallel()
	const name = "lab-physical"
	root := filepath.Join(t.TempDir(), "state")
	repository := testRepository(root)
	deps := testContextWiring(t, root)
	deps.Repository, deps.Workspace, deps.Trust = repository, repository, repository
	deps.Controller.Lock = testRuntimeLock
	probe := &vipAdmissionProbe{}
	deps.Lifecycle = lifecycleDependencies{
		Workspace: preparedController{repository}, Setup: preparedSetup{},
		Host: testLifecycleHost{}, Guard: testLifecycleGuard{}, Selection: deps.Selection,
		Presenter: testLifecyclePresenter{}, Confirmer: deps.Confirmer,
		Capabilities: buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}),
		VIPProbe:     probe,
	}
	services := assembleServices(deps)
	input := filepath.Join(t.TempDir(), name)
	copySources(t, exampleDirectory(t, name), input)
	contextRun(t, services, 0, "context", "init", "--name", name, "--input-dir", input)
	before := stateFingerprint(t, root)

	for _, args := range [][]string{
		{"apply", "--dry-run", "--context", name, "--output", "json"},
		{"apply", "--context", name, "--yes", "--output", "json"},
	} {
		probe.dials = nil
		code, output := outputRun(t, services, args...)
		want := []netip.AddrPort{netip.MustParseAddrPort("198.51.100.10:6443"), netip.MustParseAddrPort("198.51.100.11:443")}
		if code != 4 || !strings.Contains(output, "cluster.vip-answered") ||
			!strings.Contains(output, "api VIP 198.51.100.10") || !strings.Contains(output, "spec.install.endpoints.api.address") ||
			!slices.Equal(probe.dials, want) {
			t.Fatalf("%v: exit %d, dials %v, output %s", args, code, probe.dials, output)
		}
		if !sameFingerprints(before, stateFingerprint(t, root)) {
			t.Fatalf("%v changed state before refusing", args)
		}
	}
}

func TestVIPFreeSkipsACompletedInstall(t *testing.T) {
	compiled, _, err := wireCompiler().Compile(t.Context(), exampleDirectory(t, "lab-physical"))
	if err != nil {
		t.Fatal(err)
	}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{
		ID: agentinstall.InstallBlockID("physical"), Object: "physical", Implementation: agentinstall.InstallImplementation,
	}}
	probe := &vipAdmissionProbe{}
	admission := vipFreeAdmission{probe: probe}
	request := lifecycle.AdmissionRequest{
		ContextName: "lab-physical", Catalog: compiled.Effective(), Starting: []reconciliation.Block{block},
		Plan: reconciliation.Plan{Verb: reconciliation.Apply}, States: reconciliation.BlockStates{block.ID: reconciliation.BlockDone},
	}
	if rows, err := admission.Admit(t.Context(), request); len(rows) != 0 || err != nil || len(probe.dials) != 0 {
		t.Fatalf("completed installer was probed: %v, %v, %v", rows, err, probe.dials)
	}
	delete(request.States, block.ID)
	if rows, err := admission.Admit(t.Context(), request); len(rows) != 3 || err == nil || len(probe.dials) != 2 {
		t.Fatalf("pending installer must be probed: %v, %v, %v", rows, err, probe.dials)
	}
}
