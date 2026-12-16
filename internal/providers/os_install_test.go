package providers

import (
	"os/exec"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

func TestPlatformInstallProfiles(t *testing.T) {
	rt := platformRuntime(t)
	n := 0
	for _, o := range rt.b.Objects {
		m, ok := o.Spec.(*api.MachineSpec)
		if !ok || m.OS.Install == nil {
			continue
		}
		p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
		d := osInstall{runtime: rt, name: o.Metadata.Name, m: m, profile: p, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
		root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
		j, err := d.documents(root)
		if err != nil {
			t.Fatal(o.Identity(), err)
		}
		ks := textField(j.request, "kickstart")
		for _, field := range []string{"ROOT-001", "@@BOOTWRIGHT_INSTALLER_UUID@@", "mode=active-backup", "--vlanid=200", "@@BOOTWRIGHT_MARKER@@", "--encrypted", "@@BOOTWRIGHT_PRIVATE_URL@@", "--exclude-weakdeps", "clevis luks bind"} {
			if !strings.Contains(ks, field) {
				t.Errorf("missing %q", field)
			}
		}
		if j.request["private"] == nil || j.request["registration"] == nil || j.request["diskEncryption"] == nil {
			t.Fatal("lost install requirements")
		}
		clone := *p
		clone.Installer, clone.Partitioning, clone.Customizations = nil, nil, nil
		clone.VSphereClone = &api.VSphereClone{Template: "/inventory/templates/linux", RequireFIPS: new(true)}
		d.profile = &clone
		d.guest = &sphereVM{request: object{"tpm": false}}
		seed, err := d.documents(root)
		if err != nil || seed.request["kickstart"] != "" || seed.request["bootMedia"] != nil || seed.request["private"] != nil || pathValue(seed.request, "requires.fips") != true || pathValue(seed.request, "cloudInit.network.version") != 2 || pathValue(seed.request, "cloudInit.network.bonds") == nil || pathValue(seed.request, "cloudInit.network.vlans") == nil || seed.request["registration"] == nil {
			t.Fatal("missing independent clone configuration", err)
		}
		d.profile = p
		d.guest = nil
		root.Serial = "invalid'$(rejected)"
		if _, err = d.documents(root); err == nil {
			t.Fatal("unsafe serial")
		}
		n++
	}
	if n != 6 {
		t.Fatal("incomplete machine set")
	}
	proxy, build, _, err := rt.proxy("platform")
	if err != nil || proxy["httpsProxy"] == nil || build["NO_PROXY"] != proxy["noProxy"] {
		t.Fatal("egress")
	}
}

// Proves: MACHINES-30, MACHINES-49, SAFETY-6.
func TestInstallClearSelection(t *testing.T) {
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	profile := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	d := osInstall{runtime: rt, name: name, m: m, profile: profile, hardware: &physical{}}
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	m.Hardware.DataDisks = []api.DataDisk{
		{SerialNumber: "DATA-B", SizeBytes: 2 << 40, WWN: "0x5000000000000002", OnInstall: "metadataClear"},
		{SerialNumber: "RETAIN", SizeBytes: 2 << 40, OnRemoval: "metadataClear"},
		{SerialNumber: "DATA-A", SizeBytes: 2 << 40, OnInstall: "metadataClear"},
	}
	j, err := d.documents(root)
	if err != nil {
		t.Fatal(err)
	}
	ks := textField(j.request, "kickstart")
	_, script, ok := strings.Cut(ks, "%pre --erroronfail --interpreter=/bin/bash\n")
	script, _, end := strings.Cut(script, "%end")
	if !ok || !end {
		t.Fatal("missing guarded installer script")
	}
	syntax := exec.CommandContext(t.Context(), "bash", "-n")
	syntax.Stdin = strings.NewReader(script)
	if out, err := syntax.CombinedOutput(); err != nil {
		t.Fatalf("invalid installer script: %s", out)
	}
	if err := d.Act(t.Context(), plan.Step{}, engine.Record{Attempt: 2, Creator: "initial"}); err == nil {
		t.Fatal("replayed installer")
	}
	firstWrite := strings.Index(ks, "dd if=/dev/zero")
	for _, term := range []string{"bootwright_resolve 'DATA-A'", "/dev/disk/by-id/wwn-0x5000000000000002", "DATA-B"} {
		if pos := strings.Index(ks, term); pos < 0 || pos >= firstWrite {
			t.Errorf("missing proof before clearing: %s", term)
		}
	}
	if strings.Contains(ks, "RETAIN") || !strings.Contains(ks, "does not read back as zeros") || strings.LastIndex(ks, "bootwright_reprove_root") < firstWrite {
		t.Fatal("invalid clear or read-back scope")
	}
	// Proves: MACHINES-65.
	volume := inspectedDisk{VolumeProof: strings.Repeat("e", 64), WWN: "0x60000000000000000000000000000001", Size: root.Size}
	raid, err := d.documents(volume)
	if err != nil {
		t.Fatal(err)
	}
	selector := raid.request["target"].(object)["hardware"].(object)["rootDisk"].(object)
	raidKS := textField(raid.request, "kickstart")
	if selector["volumeProof"] != volume.VolumeProof || selector["serialNumber"] != nil ||
		!strings.Contains(raidKS, "/dev/disk/by-id/wwn-"+volume.WWN) || !strings.Contains(raidKS, "bootwright_expected_serial=''") ||
		!strings.Contains(raidKS, "bootwright_resolve 'DATA-A'") {
		t.Fatal("missing logical target or direct data-disk proof")
	}
	disks := m.Hardware.DataDisks
	disks[0], disks[2] = disks[2], disks[0]
	next, err := d.documents(root)
	if err != nil || ks != textField(next.request, "kickstart") {
		t.Fatal("reordering changed the installation", err)
	}
	disks[0].SerialNumber = root.Serial
	if _, err := d.documents(root); err == nil {
		t.Fatal("root alias admitted")
	}
	disks[0].SerialNumber = "DATA-A"
	d.guest = &sphereVM{}
	if _, err := d.documents(root); err == nil {
		t.Fatal("guest clear admitted")
	}
}

func TestSatelliteBypass(t *testing.T) {
	rt := platformRuntime(t)
	satellite := rt.index["Entitlement/rhel"].Spec.(*api.EntitlementSpec).RHSM.Satellite
	satellite.Hostname = "satellite.example.test"
	satellite.ContentBaseURL = "https://satellite.example.test/content"
	profile := &api.MachineInstallProfileSpec{EgressProfileRef: "platform", Installer: &api.OSInstaller{PackageSource: "subscription"}, Subscription: &api.OSSubscription{EntitlementRef: "rhel"}}
	d := osInstall{runtime: rt, profile: profile}
	if !d.directSubscription() {
		t.Fatal("explicit Satellite bypass refused")
	}
	satellite.ContentBaseURL = "https://uncovered.invalid/content"
	if d.directSubscription() {
		t.Fatal("allowed an unapproved package route")
	}
	satellite.ContentBaseURL = ""
	if !d.directSubscription() {
		t.Fatal("default Satellite content path refused")
	}
	satellite.Hostname = "uncovered.invalid"
	if d.directSubscription() {
		t.Fatal("registration bypassed required proxy")
	}
}
