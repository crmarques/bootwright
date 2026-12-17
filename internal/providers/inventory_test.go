package providers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/protected"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestBlankInventoryBoundToClaim(t *testing.T) {
	now := time.Now()
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{Discover: &api.DiskDiscovery{}}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: 512}}}
	root := inspectedDisk{Serial: "root", Size: 1024, Blank: true}
	data := inspectedDisk{Serial: "data", Size: 512}
	proof := rootInspection{Claim: "owner", Checked: now.Add(-time.Second), Expires: now.Add(time.Minute), Disks: []inspectedDisk{root, data}}
	if got, err := proof.selectRoot(now, "owner", hw); err != nil || got != root {
		t.Fatal(got, err)
	}
	if _, err := proof.selectRoot(now, "other", hw); err == nil {
		t.Fatal("different claim")
	}
	if _, err := proof.selectRoot(proof.Expires, "owner", hw); err == nil {
		t.Fatal("expired inspection")
	}
	for _, disks := range [][]inspectedDisk{
		{root}, {data, root, root}, {root, data, {Serial: "extra", Size: 1024, Blank: true}},
		{{Serial: "root", Size: 1024}, data}, {{Serial: "root", WWN: "data", Size: 1024, Blank: true}},
	} {
		proof.Disks = disks
		if _, err := proof.selectRoot(now, "owner", hw); err == nil {
			t.Fatal("unsafe selection", disks)
		}
	}
}

func TestDiskConsent(t *testing.T) {
	claim := workspace.MachineClaim{Context: "ctx", Machine: "Machine/node", UUID: "example", Addresses: []string{"example"}}
	root := inspectedDisk{Serial: "first", Size: 2048, WWN: "disk", Blank: true}
	p := physical{proof: claim}
	effect := p.approveRoot(root, "OpenShiftCluster/test")
	if effect["class"] != "data-loss" || effect["machineUUID"] != claim.UUID || effect["serialNumber"] != "first" {
		t.Fatal(effect)
	}
	if !p.acceptsRoot(claim.Identity(), root) {
		t.Fatal("reviewed root refused")
	}
	if p.acceptsRoot("different", root) {
		t.Fatal("swapped machine")
	}
	root.Serial = "second"
	if p.acceptsRoot(claim.Identity(), root) {
		t.Fatal("swapped root")
	}
}

// Proves: MACHINES-30, SAFETY-6, SAFETY-20.
func TestInstallClearConsent(t *testing.T) {
	const id = "Machine/node"
	claim := workspace.MachineClaim{Context: "ctx", Machine: id, UUID: "example", Addresses: []string{"example"}}
	h := &physical{proof: claim}
	hw := &api.MachineHardware{DataDisks: []api.DataDisk{
		{SerialNumber: "DATA-B", SizeBytes: 8192, OnInstall: "metadataClear"},
		{SerialNumber: "DATA-A", SizeBytes: 4096, OnInstall: "metadataClear"},
		{SerialNumber: "KEEP", SizeBytes: 4096, OnRemoval: "metadataClear"},
	}}
	d := osInstall{hardware: h, m: &api.MachineSpec{Hardware: hw}}
	prior := diskReview{records: map[string]engine.Record{id: {Attempt: 1, Creator: "interrupted"}}}
	if _, err := d.diskEffects(prior, engine.Decision{Step: id}); err != diskUnproved {
		t.Fatal("unexpected review for an interrupted installation", err)
	}
	targets, err := d.clearTargets()
	if err != nil || len(targets) != 2 {
		t.Fatal(targets, err)
	}
	root := inspectedDisk{Serial: "ROOT", Size: 8192, Blank: true}
	h.approveRoot(root, id)
	if d.consumeClearReview(id) == nil {
		t.Fatal("root review authorized data disks")
	}
	effects := h.reviewClears(id, targets)
	if len(effects) != 2 || effects[0]["identity"] == effects[1]["identity"] {
		t.Fatal(effects)
	}
	for i, e := range effects {
		if e["class"] != "data-loss" || e["action"] != "clear-on-install" || e["method"] != "metadataClear" ||
			e["object"] != id || e["machineUUID"] != claim.UUID || e["serialNumber"] != []string{"DATA-A", "DATA-B"}[i] || e["sizeBytes"] != targets[i].SizeBytes {
			t.Fatal(e)
		}
	}
	if d.consumeClearReview(id) != nil || d.consumeClearReview(id) == nil {
		t.Fatal("expected exactly one use")
	}
	h.reviewClears(id, targets)
	hw.DataDisks[0].SizeBytes *= 2
	if d.consumeClearReview(id) == nil {
		t.Fatal("changed disk size")
	}
	hw.DataDisks[0].SizeBytes /= 2
	h.reviewClears(id, targets)
	if d.consumeClearReview("Machine/other") == nil {
		t.Fatal("changed consumer")
	}
	h.reviewClears(id, targets)
	h.proof.UUID = "different"
	if d.consumeClearReview(id) == nil {
		t.Fatal("changed machine")
	}
	h.proof.UUID = claim.UUID
	h.reviewClears(id, targets)
	hw.DataDisks[0].OnInstall = "retain"
	if d.consumeClearReview(id) == nil {
		t.Fatal("changed target set")
	}
	hw.DataDisks[1].OnInstall = "retain"
	if err := d.consumeClearReview(id); err != nil {
		t.Fatal("retained disks need no clear approval", err)
	}
}

// Proves: MACHINES-59, MACHINES-60, SAFETY-49, SAFETY-50, SAFETY-51.
func TestInventoryContract(t *testing.T) {
	now := time.Now().UTC()
	claim := strings.Repeat("a", 64)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{SerialNumber: "demo"}}
	doc := map[string]any{"context": "test", "claim": claim, "checked": now, "expires": now.Add(15 * time.Minute), "disks": []inspectedDisk{{Serial: "demo", Size: 512, Blank: true}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	protected.Sandbox(t)
	file := inspectionPath("test", "node")
	for _, bad := range [][]byte{append([]byte("{}"), raw...), []byte(strings.Replace(string(raw), "checked", "inspected", 1)), []byte(strings.Replace(string(raw), "test", "wrong", 1))} {
		writeEvidence(t, file, bad)
		if _, err := inspectionFor("test", "node"); err == nil {
			t.Fatal("invalid inspection admitted")
		}
	}
	writeEvidence(t, file, raw)
	proof, err := inspectionFor("test", "node")
	if err != nil {
		t.Fatal(err)
	}
	host := &physical{}
	if _, err = host.validateInspection(proof, now, claim, hw); err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	if _, err = host.validateInspection(proof, later, claim, hw); err != nil {
		t.Fatal("identical recheck", err)
	}
	if _, err = (&physical{}).validateInspection(proof, later, claim, hw); err == nil {
		t.Fatal("expired admission")
	}
	writeEvidence(t, file, append(raw, ' '))
	changed, err := inspectionFor("test", "node")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = host.validateInspection(changed, now, claim, hw); err == nil {
		t.Fatal("substituted report")
	}
	if _, err = host.validateInspection(proof, later, "other", hw); err == nil {
		t.Fatal("changed hardware")
	}
}

// Proves: MACHINES-59, MACHINES-65, SAFETY-6, SAFETY-20.
func TestRootOverwrite(t *testing.T) {
	size := int64(8192)
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: "0x5000000000000001", SizeBytes: &size, OnInstall: "overwrite"}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: size}}}
	proof := workspace.MachineClaim{Context: "trial", Machine: "Machine/node", UUID: "example"}
	root := Drive{Serial: "os", WWN: hw.RootDisk.WWN, Size: size}
	data := Drive{Serial: "data", Size: size}
	d := &physical{proof: proof, claim: proof, power: "Off", disks: []Drive{data, root}}
	effect, err := d.installReview("node", "OpenShiftCluster/demo", hw)
	if err != nil || effect["action"] != "overwrite-root" || effect["serialNumber"] != "os" || effect["class"] != "data-loss" {
		t.Fatal(effect, err)
	}
	check := func(ok bool) {
		t.Helper()
		got, err := d.root("trial", "node", proof.Identity(), hw)
		if (err == nil) != ok || got.Blank {
			t.Fatal(got, err)
		}
	}
	check(true)
	d.power = "On"
	check(false)
	d.power = "Off"
	swapped := root
	swapped.Serial = "other"
	for _, drives := range [][]Drive{nil, {root}, {root, data, root}, {swapped, data}, {data, {Serial: "os", WWN: root.WWN, Size: 2 * size}}} {
		d.disks = drives
		check(false)
	}
	d.disks = []Drive{root, data}
	hw.RootDisk.OnInstall = "requireBlank"
	check(false)
}

// Proves: MACHINES-58, MACHINES-65, SAFETY-6.
func TestExistingRAIDRoot(t *testing.T) {
	size := int64(8192)
	wwn := "0x60000000000000000000000000000001"
	hw := &api.MachineHardware{RootDisk: &api.RootDisk{WWN: wwn, SizeBytes: &size, OnInstall: "overwrite", OnRemoval: "retain"}, DataDisks: []api.DataDisk{{SerialNumber: "data", SizeBytes: size, OnRemoval: "metadataClear"}}}
	proof := workspace.MachineClaim{Context: "trial", Machine: "Machine/node", UUID: "example"}
	volume := Drive{WWN: wwn, Size: size, VolumeProof: strings.Repeat("a", 64)}
	data := Drive{Serial: "data", Size: size}
	d := &physical{proof: proof, claim: proof, power: "Off", disks: []Drive{data, volume}}
	effect, err := d.installReview("node", "test", hw)
	if err != nil || effect["volumeProof"] != volume.VolumeProof || effect["wwn"] != wwn || effect["serialNumber"] != nil {
		t.Fatal(effect, err)
	}
	selected, err := d.root("trial", "node", proof.Identity(), hw)
	if err != nil || selected.selector()["volumeProof"] != volume.VolumeProof || selected.selector()["serialNumber"] != nil || selected.receiptName() != wwn {
		t.Fatal(selected, err)
	}
	targets, err := eraseTargets(hw, selected)
	if err != nil || len(targets) != 1 || targets[0]["serialNumber"] != "data" {
		t.Fatal(targets, err)
	}
	deny := func() {
		t.Helper()
		if _, err := d.root("trial", "node", proof.Identity(), hw); err == nil {
			t.Fatal("accepted unproven volume")
		}
	}
	d.disks[1].VolumeProof = strings.Repeat("b", 64)
	deny()
	d.reviewedRoot = ""
	d.disks[1].VolumeProof = ""
	deny()
	d.disks = []Drive{volume}
	deny()
	d.disks = []Drive{volume, data}
	hw.RootDisk.SerialNumber = "member"
	deny()
	hw.RootDisk.SerialNumber = ""
	hw.RootDisk.OnRemoval = "metadataClear"
	deny()
	hw.RootDisk.OnRemoval = "retain"
	hw.RootDisk.OnInstall = "requireBlank"
	if _, err := d.selectDrive(hw); err == nil {
		t.Fatal("volume selected without overwrite approval")
	}
}
