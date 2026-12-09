package main

import (
	"context"
	"slices"
	"sort"
	"testing"

	"github.com/crmarques/bootwright/internal/machine/account"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/providedhostname"
	"github.com/crmarques/bootwright/internal/managedos/providedledger"
	"github.com/crmarques/bootwright/internal/managedos/providedregistration"
	"github.com/crmarques/bootwright/internal/managedos/providedtime"
	"github.com/crmarques/bootwright/internal/managedos/providedupdate"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// reapplyMarks are, by implementation offering abandon, the ownership mark its
// apply writes on the Machine part and its program compares before any
// effect: the enrollment's GECOS mark (account.py refuses another as
// foreign), the firewall service mark (firewall.foreign-service) and the
// cluster FSID (the Ceph host layout read refuses another FSID,
// test_foreign_layout_refuses_before_private_or_native_read).
var reapplyMarks = map[string]func(reconciliation.Block, string) (string, error){
	account.Implementation: func(block reconciliation.Block, operation string) (string, error) {
		return account.EnrollmentMark(operation, block.RequestDigest), nil
	},
	hostfirewall.FirewallImplementation: func(block reconciliation.Block, operation string) (string, error) {
		request, err := hostfirewall.DecodeFirewallRequest(block.Request)
		return hostfirewall.FirewallMark(request.Identity.Context, request.Identity.Block, operation), err
	},
	providedtime.Implementation:         providedRecord,
	providedregistration.Implementation: providedRecord,
	providedupdate.Implementation:       providedRecord,
	providedhostname.Implementation:     providedRecord,
	ceph.Implementation: func(block reconciliation.Block, operation string) (string, error) {
		request, err := ceph.DecodeRequest(block.Request)
		return ceph.FSIDFor(operation, request.Cluster), err
	},
}

// providedRecord is the provided-host record a provided step keys by its
// original apply: another apply's unreleased record refuses as foreign.
func providedRecord(block reconciliation.Block, operation string) (string, error) {
	return providedledger.RecordName(operation, block.ID), nil
}

// WP6.8 section 9.8 exit test, OD35's admission gate: every step part an
// example offers to abandon belongs to an arm with a re-apply case, and the
// next apply under the same context name, a new apply operation, writes a
// mark its program reads as foreign beside what the abandonment left, while
// the abandoned apply's own continuation reads its mark again.
func TestAbandoningOneLostMachinePassesTheReapplyRefusalOfEachAdmittedArm(t *testing.T) {
	t.Parallel()
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	const abandoned, next = "op-00000000000000000000000000000001", "op-00000000000000000000000000000002"
	exercised := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			continue
		}
		for _, block := range preview.Plan.Blocks {
			capability, _ := resolver.Resolve(block.Kind, block.Implementation)
			relaxer, offers := capability.(lifecycle.RemovalLoci)
			if !offers || !slices.ContainsFunc(relaxer.Loci(block), func(locus lifecycle.Locus) bool { return slices.Contains(locus.Methods, lifecycle.Abandon) }) {
				continue
			}
			mark, registered := reapplyMarks[block.Implementation]
			if !registered {
				t.Errorf("%s: the step %s (%s) offers abandon with no re-apply case", planned.name, block.ID, block.Implementation)
				continue
			}
			exercised[block.Implementation] = true
			left, err := mark(block, abandoned)
			if err != nil {
				t.Fatalf("%s: the step %s: %v", planned.name, block.ID, err)
			}
			again, _ := mark(block, abandoned)
			reapplied, _ := mark(block, next)
			if left == "" || left != again || reapplied == left {
				t.Errorf("%s: the step %s marks %q, its continuation %q and the next apply %q", planned.name, block.ID, left, again, reapplied)
			}
		}
	}
	var stale []string
	for implementation := range reapplyMarks {
		if !exercised[implementation] {
			stale = append(stale, implementation)
		}
	}
	sort.Strings(stale)
	if len(stale) != 0 {
		t.Errorf("no example offers abandon through %v, so their re-apply cases test nothing", stale)
	}
}
