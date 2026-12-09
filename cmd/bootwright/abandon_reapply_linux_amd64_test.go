package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"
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
	"github.com/crmarques/bootwright/internal/substrate"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

// reapplyMarks are, by implementation offering abandon, the ownership mark its
// apply writes on the Machine part and its program compares before any
// effect: the enrollment's GECOS mark (account.py refuses another as
// foreign), the firewall service mark (firewall.foreign-service) and the
// cluster FSID (the Ceph host layout read refuses another FSID,
// test_foreign_layout_refuses_before_private_or_native_read). The virtual
// Machine arms mirror the mark their Python reader compares: the libvirt
// domain owner (substrate_libvirt.names_owner), the KubeVirt object mark
// (kubevirt_machine.machine_mark) and the vSphere owner mark
// (vsphere_machine). Providers also leave a media pool directory claim
// (libvirt_pool_directory.claim), even without a managed network. Each takes
// the context ownership ID, so a recreated context reads the leftover as
// foreign. The empty string keeps the frozen ownership ID.
var reapplyMarks = map[string]func(reconciliation.Block, string, string) (string, error){
	account.Implementation: func(block reconciliation.Block, operation, _ string) (string, error) {
		return account.EnrollmentMark(operation, block.RequestDigest), nil
	},
	hostfirewall.FirewallImplementation: func(block reconciliation.Block, operation, _ string) (string, error) {
		request, err := hostfirewall.DecodeFirewallRequest(block.Request)
		return hostfirewall.FirewallMark(request.Identity.Context, request.Identity.Block, operation), err
	},
	providedtime.Implementation:         providedRecord,
	providedregistration.Implementation: providedRecord,
	providedupdate.Implementation:       providedRecord,
	providedhostname.Implementation:     providedRecord,
	ceph.Implementation: func(block reconciliation.Block, operation, _ string) (string, error) {
		request, err := ceph.DecodeRequest(block.Request)
		return ceph.FSIDFor(operation, request.Cluster), err
	},
	libvirt.MachineImplementation: func(block reconciliation.Block, operation, ownership string) (string, error) {
		request, err := libvirt.DecodeMachineRequest(block.Request)
		id := request.Identity
		return strings.Join([]string{"context=" + id.Context, "machine=" + id.Object, "ownershipId=" + incarnation(id.OwnershipID, ownership), "creator=" + operation}, "\x00"), err
	},
	libvirt.HostImplementation: func(block reconciliation.Block, operation, ownership string) (string, error) {
		request, err := libvirt.DecodeHostRequest(block.Request)
		id := request.Identity
		// The directory claim holds the provider's media pool even if a
		// provider has no managed network to mark.
		marks := []string{strings.Join([]string{incarnation(id.OwnershipID, ownership), operation, id.Context, id.Object, request.PoolUUID}, "\n")}
		for _, network := range request.Networks {
			if network.Managed {
				marks = append(marks, strings.Join([]string{"context=" + id.Context, "attachment=" + network.Name, "ownershipId=" + incarnation(id.OwnershipID, ownership), "provider=" + id.Object, "creator=" + operation}, "\x00"))
			}
		}
		return strings.Join(marks, "\n"), err
	},
	kubevirt.MachineImplementation: func(block reconciliation.Block, operation, ownership string) (string, error) {
		request, err := kubevirt.DecodeMachineRequest(block.Request)
		id := request.Identity
		sum := sha256.Sum256([]byte(strings.Join([]string{"bootwright.substrate.kubevirt.owner-v1", incarnation(id.OwnershipID, ownership), operation, id.Block, "VirtualMachine", request.Namespace, request.Name}, "\x00")))
		return hex.EncodeToString(sum[:]), err
	},
	vsphere.Implementation: func(block reconciliation.Block, operation, ownership string) (string, error) {
		request, err := vsphere.DecodeRequest(block.Request)
		id := request.Identity
		return substrate.VSphereOwner(id.Context, id.Object, incarnation(id.OwnershipID, ownership)) + ":" + operation, err
	},
}

// ownershipWitnessed are the arms whose leftover carries only a
// context-keyed mark, so their re-apply case must also refuse a recreated
// context's apply that reuses the operation ID.
var ownershipWitnessed = []string{libvirt.HostImplementation, libvirt.MachineImplementation, kubevirt.MachineImplementation, vsphere.Implementation}

func incarnation(frozen, recreated string) string {
	if recreated != "" {
		return recreated
	}
	return frozen
}

// providedRecord is the provided-host record a provided step keys by its
// original apply: another apply's unreleased record refuses as foreign.
func providedRecord(block reconciliation.Block, operation, _ string) (string, error) {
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
	const recreatedContext = "ctx-ffffffffffffffffffffffffffffffff"
	exercised := map[string]bool{}
	for _, planned := range plannedCorpus(t) {
		preview, err := lifecycle.RemovalPreview(context.Background(), resolver, planned.plan.Plan, nil)
		if err != nil {
			continue
		}
		for _, block := range slices.Concat(preview.Plan.Blocks, remotelyPlaced(t, preview.Plan.Blocks)) {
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
			left, err := mark(block, abandoned, "")
			if err != nil {
				t.Fatalf("%s: the step %s: %v", planned.name, block.ID, err)
			}
			again, _ := mark(block, abandoned, "")
			reapplied, _ := mark(block, next, "")
			if left == "" || left != again || reapplied == left {
				t.Errorf("%s: the step %s marks %q, its continuation %q and the next apply %q", planned.name, block.ID, left, again, reapplied)
			}
			if recreated, _ := mark(block, abandoned, recreatedContext); slices.Contains(ownershipWitnessed, block.Implementation) && recreated == left {
				t.Errorf("%s: the step %s marks %q again under the recreated context %s", planned.name, block.ID, recreated, recreatedContext)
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

// remotelyPlaced are the corpus's libvirt provider and guest steps on the
// controller, placed instead on a remote provider host, where each offers
// abandon: no example places a libvirt provider off the controller.
func remotelyPlaced(t *testing.T, blocks []reconciliation.Block) []reconciliation.Block {
	t.Helper()
	var placed []reconciliation.Block
	for _, block := range blocks {
		if block.Implementation != libvirt.HostImplementation && block.Implementation != libvirt.MachineImplementation {
			continue
		}
		var request map[string]any
		if err := json.Unmarshal(block.Request, &request); err != nil {
			t.Fatal(err)
		}
		request["placement"] = map[string]any{"connection": "ssh", "machine": "hypervisor"}
		encoded, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		block.Request = encoded
		placed = append(placed, block)
	}
	return placed
}
