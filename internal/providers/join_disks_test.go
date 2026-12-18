package providers

import (
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

type undeclaredHost struct {
	*physical
	disk inspectedDisk
}

func (h undeclaredHost) root(string, string, string, *api.MachineHardware) (inspectedDisk, error) {
	return h.disk, nil
}

// A worker join previewed from the declared identity still refuses at
// execution when the Linux report shows a fixed disk that is not declared,
// because the Agent formats other bootable disks (DEC-140).
//
// Proves: MACHINES-33, MACHINES-65.
func TestAWorkerJoinRefusesAnUndeclaredDiskAtExecution(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	d := &physical{hardware: hw, linuxPending: true, proof: workspace.MachineClaim{Machine: "Machine/n3", UUID: "11111111-1111-1111-1111-111111111111"}, claim: workspace.MachineClaim{Machine: "Machine/n3"}}
	if effect, err := d.installReview("n3", "OpenShiftCluster/demo/join/n3", hw); err != nil || effect["inventory"] != "planned" {
		t.Fatal("the preview must review the declared identity", effect, err)
	}
	if err := d.agentDisks("n3", hw); err != nil {
		t.Fatal("a pending report has no undeclared disk yet", err)
	}
	d.linuxPending, d.linuxUndeclared = false, 1
	disk := inspectedDisk{Serial: volumeSerial, WWN: volumeWWN, Size: size, LinuxProof: "proof"}
	join := workerJoin{runtime: &runtime{active: workspace.Context{ID: "ctx"}}, host: undeclaredHost{d, disk},
		node: installNode{spec: api.OpenShiftNode{Name: "n3", Role: "worker", MachineRef: "n3"}, machine: &api.MachineSpec{Hardware: hw}}, config: object{}}
	s := plan.Step{ID: "OpenShiftCluster/demo/join/n3", Request: strings.Repeat("a", 64)}
	c := cluster{id: "cluster-uid"}
	p := joinProof{MachineIdentity: "claim", Attempt: "attempt-000001"}
	r := engine.Record{ApprovedPin: digest([]any{s.Request, c.id, p.MachineIdentity, disk})}
	err := join.image(t.Context(), c, s, r, p)
	if err == nil || !strings.Contains(err.Error(), "machines.disk-ambiguous") || errors.Is(err, diskUnproved) {
		t.Fatal("the join must refuse an undeclared disk before it writes the image", err)
	}
}

// A report that does not match the declared identity the plan approved
// refuses as machines.disk-ambiguous, not as an unproved disk.
//
// Proves: MACHINES-33, MACHINES-65, SAFETY-44, MACHINES-S30.
func TestADeclaredApprovalRefusesAMismatchAsAmbiguous(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: volumeWWN, SerialNumber: volumeSerial, SizeBytes: &size, OnInstall: "overwrite"}}
	proof := workspace.MachineClaim{Context: "ctx", Machine: "Machine/n3", UUID: "11111111-1111-1111-1111-111111111111"}
	d := &physical{hardware: hw, power: "Off", linuxPending: true, proof: proof, claim: workspace.MachineClaim{Machine: "Machine/n3"}}
	if _, err := d.installReview("n3", "Machine/n3", hw); err != nil {
		t.Fatal(err)
	}
	d.linuxPending, d.linuxProof = false, "proof"
	d.disks = []Drive{{Serial: volumeSerial, WWN: "0x60000000000000000000000000000002", Size: size}}
	if _, err := d.root("ctx", "n3", proof.Identity(), hw); !errors.Is(err, diagnostics.ErrDiskAmbiguous) || inspectionNote(err) == "" {
		t.Fatal("a mismatch after a declared approval must refuse as machines.disk-ambiguous with its note", err)
	}
	d.disks = []Drive{{Serial: volumeSerial, WWN: volumeWWN, Size: size}}
	if disk, err := d.root("ctx", "n3", proof.Identity(), hw); err != nil || disk.WWN != volumeWWN {
		t.Fatal("an exact match must continue without a second approval", disk, err)
	}
}
