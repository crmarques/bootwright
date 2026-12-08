package ceph

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

type releasedTiebreaker struct {
	capability Capability
	execution  lifecycle.Execution
	hosts      []string
	running    map[string]bool
	calls      *[]string
}

func physicalTiebreakerRetirement(t *testing.T, release func(map[string]bool, []string) error) releasedTiebreaker {
	t.Helper()
	capability, e, r := mixedRootRetirement(t)
	stretch := providedStretchRequest(t)
	r.Stretch = stretch.Stretch
	r.Hosts = append(r.Hosts, stretch.Hosts[slices.IndexFunc(stretch.Hosts, func(h Host) bool { return h.Provided })])
	canonical, err := r.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	e.Block = retirementBlock(t, e.Block.ID, e.Block.Kind, e.Block.Object, e.Block.Implementation, canonical)
	tied := tiebreakerExecution(t, stretch)
	e.Material["fleet-key"], e.Material["tie-known-hosts"] = tied.Material["fleet-key"], tied.Material["tie-known-hosts"]
	hosts := installedMachines(r)
	running := map[string]bool{}
	for _, name := range hosts {
		running[name] = true
	}
	calls := []string{}
	e.ReleaseHosts = func(_ context.Context, released []string) error {
		calls = append(calls, "release:"+strings.Join(released, ","))
		return release(running, released)
	}
	e.MachineStopped = func(_ context.Context, name string) (bool, error) { return !running[name], nil }
	e.PrepareRemoval = func(_ context.Context, receipt json.RawMessage) error {
		calls = append(calls, "receipt")
		e.RemovalPreparations = append(e.RemovalPreparations, receipt)
		return nil
	}
	runner := &tiebreakerRunner{
		managers: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
			calls = append(calls, "managers")
			return managersAnswer(request, true)
		},
		answer: func(request lifecycle.RunRequest) (lifecycle.RunResult, error) {
			calls = append(calls, "tiebreaker")
			var frozen Request
			if err := json.Unmarshal(request.Canonical, &frozen); err != nil {
				return lifecycle.RunResult{}, err
			}
			removed := removedTiebreaker(frozen, true, true)
			removed.Request = request.Digest
			data, _ := json.Marshal(removed)
			return lifecycle.RunResult{Outcome: "changed", Evidence: data}, nil
		},
	}
	return releasedTiebreaker{New(api.CephCluster, runner).WithProofs(capability.proofs), e, hosts, running, &calls}
}

func stopReleased(running map[string]bool, released []string) error {
	for _, name := range released {
		running[name] = false
	}
	return nil
}

func TestTheManagerRetirementReturnsItsHostsBeforeTheTiebreaker(t *testing.T) {
	f := physicalTiebreakerRetirement(t, stopReleased)
	result, err := f.capability.Destroy(context.Background(), f.execution)
	if err != nil || result.Outcome != reconciliation.OutcomeChanged {
		t.Fatalf("destroy %+v %+v", result, diagnostics.Of(err))
	}
	want := []string{"managers", "receipt", "release:" + strings.Join(f.hosts, ","), "tiebreaker"}
	if !slices.Equal(*f.calls, want) {
		t.Fatalf("retirement performed %v, want %v", *f.calls, want)
	}
}

func TestAManagerHostThatStillReadsOnAfterItsReleaseNeverReachesTheTiebreaker(t *testing.T) {
	f := physicalTiebreakerRetirement(t, func(running map[string]bool, released []string) error {
		return stopReleased(running, released[:len(released)-1])
	})
	last := f.hosts[len(f.hosts)-1]
	result, err := f.capability.Destroy(context.Background(), f.execution)
	reported := diagnostics.Of(err)
	if err == nil || result.Outcome == reconciliation.OutcomeChanged || len(reported) != 1 || reported[0].Code != "ceph.boundary-unproved" || !strings.Contains(reported[0].Message, "Machine/"+last) {
		t.Fatalf("a host still on after its release = %+v %+v", result, reported)
	}
	if slices.Contains(*f.calls, "tiebreaker") {
		t.Fatalf("the tiebreaker was reached: %v", *f.calls)
	}
}

func TestAManagerRetirementWithoutReleaseCustodyRefusesBeforeAnyRound(t *testing.T) {
	f := physicalTiebreakerRetirement(t, stopReleased)
	f.execution.ReleaseHosts = nil
	_, err := f.capability.Destroy(context.Background(), f.execution)
	if reported := diagnostics.Of(err); err == nil || len(reported) != 1 || reported[0].Code != diagnostics.Of(managerRetirementPowerError())[0].Code || len(*f.calls) != 0 {
		t.Fatalf("a retirement without release custody = %+v after %v", diagnostics.Of(err), *f.calls)
	}
}

// A manager host is never abandoned: the cluster step's locus on it guards
// other Machines and offers no abandonment, so the destroy plan refuses the
// token (destroy.abandon-unsafe); a frozen plan that holds one anyway refuses
// before any round reaches a host, rather than counting its managers stopped
// or reaching a host the session never started.
func TestAnAbandonedManagerHostRefusesBeforeAnyRound(t *testing.T) {
	f := physicalTiebreakerRetirement(t, stopReleased)
	loci := f.capability.Loci(f.execution.Block)
	r, err := DecodeRequest(f.execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	for _, machine := range managerRetirementMachines(r) {
		at := slices.IndexFunc(loci, func(locus lifecycle.Locus) bool { return locus.Machine == machine })
		if at < 0 || !loci[at].GuardsOthers || slices.Contains(loci[at].Methods, lifecycle.Abandon) {
			t.Fatalf("the manager host %s may be abandoned: %+v", machine, loci)
		}
	}
	abandoned := f.hosts[0]
	f.execution.Relaxations = map[string][]string{abandoned: {lifecycle.Abandon}}
	f.running[abandoned] = false
	_, err = f.capability.Destroy(context.Background(), f.execution)
	reported := diagnostics.Of(err)
	if len(reported) != 1 || reported[0].Code != "ceph.request-invalid" || !strings.Contains(reported[0].Message, "Machine/"+abandoned) || len(*f.calls) != 0 {
		t.Fatalf("an abandoned manager host = %+v after %v", reported, *f.calls)
	}
}
