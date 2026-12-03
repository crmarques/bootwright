package ceph

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func subvolumeProof(t *testing.T, name, group, path string) lifecycle.BlockEvidence {
	t.Helper()
	frozen := frozenSubvolume()
	frozen.Subvolume.Name, frozen.Subvolume.Group = name, group
	data, err := frozen.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	runtime := runtimeRequest()
	runtime.Action, runtime.Subvolume = "subvolume", frozen.Subvolume
	e := readyEvidence(runtime)
	e.Resource = ResourceEvidence{ID: subvolumeID, Path: path}
	block := reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: "ceph-subvolume-" + name, Kind: string(api.CephSubvolume), Object: "docs", Implementation: Implementation, Request: data}, RequestDigest: "digest"}
	return lifecycle.BlockEvidence{Block: block, Kind: string(api.CephSubvolume), Object: "docs", Implementation: Implementation, Verb: reconciliation.Apply, State: reconciliation.BlockDone, Evidence: evidenceBytes(t, e)}
}

func provedFails(t *testing.T, stop diagnostics.Stop, proofs []lifecycle.BlockEvidence, message, remedy string) {
	t.Helper()
	_, _, _, err := ProvedSubvolume(proofs, "docs")
	refusedStop(t, err, stop, message, remedy)
}

func TestProvedSubvolumeDecodesOnlyOwnerEvidence(t *testing.T) {
	exact := "/volumes/csi/docs/" + subvolumeID
	valid := subvolumeProof(t, "docs", "csi", exact)
	path, filesystem, group, err := ProvedSubvolume([]lifecycle.BlockEvidence{valid}, "docs")
	if err != nil || path != exact || filesystem != "files" || group != "csi" {
		t.Fatalf("the valid proof returned %q %q %q (%v)", path, filesystem, group, err)
	}
	const lacks, lacksRemedy = "CephSubvolume docs lacks its applied creation proof", "apply CephSubvolume docs first; a consumer binds the path its creation reported and never constructs one"
	foreignKind := valid
	foreignKind.Kind, foreignKind.Block.Kind = string(api.CephFilesystem), string(api.CephFilesystem)
	other := valid
	other.Implementation, other.Block.Implementation = ImageImplementation, ImageImplementation
	destroy := valid
	destroy.Verb = reconciliation.Destroy
	pending := valid
	pending.State = reconciliation.BlockFailed
	for _, ignored := range []lifecycle.BlockEvidence{foreignKind, other, destroy, pending} {
		provedFails(t, cephRecordsMissing, []lifecycle.BlockEvidence{ignored}, lacks, lacksRemedy)
	}
	provedFails(t, cephRecordsMissing, nil, lacks, lacksRemedy)
	const restore = "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"
	provedFails(t, cephProofMismatch, []lifecycle.BlockEvidence{subvolumeProof(t, "docs", "csi", "/srv/docs")}, "the creation proof of CephSubvolume docs does not prove a ready subvolume at its reported path", restore)
	provedFails(t, cephRecordsMissing, []lifecycle.BlockEvidence{valid, valid}, "CephSubvolume docs has ambiguous creation proofs", restore)
	provedFails(t, cephProofMismatch, []lifecycle.BlockEvidence{subvolumeProof(t, "notes", "csi", "/volumes/csi/notes/"+subvolumeID)}, "the creation proof of CephSubvolume docs names another request", restore)
}

func settingsProof(t *testing.T) lifecycle.BlockEvidence {
	t.Helper()
	proof := coreClusterProof(t, settingsRequestFor(coreRequest()), nil)
	proof.Block.ID = SettingsBlockID("example")
	return proof
}

func TestProvedClusterDecodesOnlyTheCoreClusterEvidence(t *testing.T) {
	core := coreRequest()
	unit := settingsProof(t)
	unit.Block.ID = "ceph-service-example-nfs-files"
	image := imageProof(t, "example", core.Image, resolvedDigest)
	proofs := []lifecycle.BlockEvidence{settingsProof(t), unit, image, hostProof(t, "node-1", nil), coreClusterProof(t, core, nil)}
	scope, err := ProvedCluster(proofs, "example", "apply-original")
	if err != nil {
		t.Fatalf("the cluster proof is refused: %+v", err)
	}
	if scope.Scope.Owner != "apply-original" || scope.Scope.FSID != FSIDFor("apply-original", "example") || scope.Scope.Image != PinnedRepository+"@"+resolvedDigest ||
		scope.Bootstrap.Name != "node-1" || len(scope.Machines) != 3 || scope.Scope.Cluster != "example" || len(scope.Scope.Hosts) != 3 || len(scope.Authored) != 0 {
		t.Fatalf("the proved scope is %+v", scope)
	}
	const restore = "delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"
	const lacks, lacksRemedy = "CephCluster example lacks its applied cluster creation proof", "apply CephCluster example first; an SMB resource takes its cluster's FSID, bootstrap host and images only from that proof"
	fails := func(stop diagnostics.Stop, proofs []lifecycle.BlockEvidence, owner, message, remedy string) {
		t.Helper()
		_, err := ProvedCluster(proofs, "example", owner)
		refusedStop(t, err, stop, message, remedy)
	}
	fails(cephRecordsMissing, []lifecycle.BlockEvidence{settingsProof(t), unit, image}, "apply-original", lacks, lacksRemedy)
	fails(cephRecordsMissing, append(proofs, coreClusterProof(t, core, nil)), "apply-original", "CephCluster example has ambiguous cluster creation proofs", restore)
	fails(cephProofMismatch, proofs, "apply-other", "the creation proof of CephCluster example belongs to another operation", restore)
	unready := coreClusterProof(t, core, func(e *Evidence) { e.Ready, e.Partial = false, true })
	fails(cephProofMismatch, []lifecycle.BlockEvidence{unready, image}, "apply-original", "the creation proof of CephCluster example does not prove a ready cluster", restore)
	pool := coreRequest()
	pool.Action, pool.Pool = "pool", &Pool{Name: "volumes"}
	fails(cephProofMismatch, []lifecycle.BlockEvidence{coreClusterProof(t, pool, nil), image}, "apply-original", "the creation proof of CephCluster example names another request", restore)
	lost := coreRequest()
	lost.Bootstrap = "node-9"
	fails(cephProofMismatch, []lifecycle.BlockEvidence{coreClusterProof(t, lost, nil), image}, "apply-original", "the creation proof of CephCluster example names no bootstrap host among its hosts", restore)
	destroyed := coreClusterProof(t, core, nil)
	destroyed.Verb = reconciliation.Destroy
	other := coreClusterProof(t, core, nil)
	other.Kind, other.Block.Kind = string(api.CephPool), string(api.CephPool)
	for _, ignored := range []lifecycle.BlockEvidence{destroyed, other} {
		fails(cephRecordsMissing, []lifecycle.BlockEvidence{ignored, image}, "apply-original", lacks, lacksRemedy)
	}
}
