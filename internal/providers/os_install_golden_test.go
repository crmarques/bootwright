package providers

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/workspace"
)

// TestOSInstallGolden pins the os-install request digest and the Kickstart
// bytes of every install shape the provider can render:
// ./scripts/go test ./internal/providers -run TestOSInstallGolden -update
func TestOSInstallGolden(t *testing.T) {
	rt := platformRuntime(t)
	var lines []string
	render := func(shape string, d osInstall, root inspectedDisk) {
		t.Helper()
		j, err := d.documents(root)
		if err != nil {
			t.Fatal(shape, err)
		}
		ks := textField(j.request, "kickstart")
		lines = append(lines, fmt.Sprintf("%s request=%s kickstart=%x", shape, digest(j.request), sha256.Sum256([]byte(ks))))
	}
	claim := func() *physical {
		return &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}
	}
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	for _, o := range rt.b.Objects {
		m, ok := o.Spec.(*api.MachineSpec)
		if !ok || m.OS.Install == nil {
			continue
		}
		p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
		d := osInstall{runtime: rt, name: o.Metadata.Name, m: m, profile: p, hardware: claim()}
		render(o.Metadata.Name+"/physical-serial-wwn", d, root)
		clone := *p
		clone.Installer, clone.Partitioning, clone.Customizations = nil, nil, nil
		clone.VSphereClone = &api.VSphereClone{Template: "/inventory/templates/linux", RequireFIPS: new(true), RequireDiskEncryption: new(true)}
		d.profile, d.guest = &clone, &sphereVM{request: object{"tpm": true}}
		render(o.Metadata.Name+"/vsphere-clone", d, root)
	}

	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	p := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	d := osInstall{runtime: rt, name: name, m: m, profile: p, hardware: claim()}
	render(name+"/linux-discovered-serial", d, inspectedDisk{LinuxProof: strings.Repeat("a", 64), Serial: "ROOT-001", WWN: root.WWN, Size: root.Size})
	render(name+"/raid-volume", d, inspectedDisk{VolumeProof: strings.Repeat("e", 64), WWN: "0x60000000000000000000000000000001", Size: root.Size})
	render(name+"/raid-volume-linux-serial", d, inspectedDisk{VolumeProof: strings.Repeat("e", 64), LinuxProof: strings.Repeat("b", 64), Serial: "VOL-001", WWN: "0x60000000000000000000000000000001", Size: root.Size})

	encrypted := *p
	customizations := *p.Customizations
	security := *customizations.Security
	encryption := *security.DiskEncryption
	encryption.Unlock.TPM2.PCRIDs = []int{7}
	security.DiskEncryption = &encryption
	security.FIPS = &api.FIPSConfig{Enabled: new(true)}
	customizations.Security = &security
	encrypted.Customizations = &customizations
	d.profile = &encrypted
	render(name+"/encryption-pcr-fips", d, root)

	satellite := rt.index["Entitlement/"+p.Subscription.EntitlementRef].Spec.(*api.EntitlementSpec).RHSM.Satellite
	satellite.Hostname, satellite.ContentBaseURL = "satellite.example.test", "https://satellite.example.test/content"
	sourced := *p
	installer := *p.Installer
	installer.PackageSource = "subscription"
	sourced.Installer, sourced.EgressProfileRef = &installer, "platform"
	sourcedCustomizations := *p.Customizations
	if r := sourcedCustomizations.Repositories; r != nil {
		sourcedCustomizations.Repositories = &api.OSRepositories{Subscription: r.Subscription}
	}
	sourced.Customizations = &sourcedCustomizations
	d.profile = &sourced
	render(name+"/satellite-source", d, root)

	d.profile = p
	m.Hardware.DataDisks = []api.DataDisk{
		{SerialNumber: "DATA-B", SizeBytes: 2 << 40, WWN: "0x5000000000000002", OnInstall: "metadataClear"},
		{SerialNumber: "RETAIN", SizeBytes: 2 << 40, OnRemoval: "metadataClear"},
		{SerialNumber: "DATA-A", SizeBytes: 2 << 40, OnInstall: "metadataClear"},
	}
	render(name+"/metadata-clear", d, root)
	render(name+"/metadata-clear-raid-volume", d, inspectedDisk{VolumeProof: strings.Repeat("e", 64), WWN: "0x60000000000000000000000000000001", Size: root.Size})

	if len(lines) != 19 || slices.ContainsFunc(lines, func(l string) bool { return strings.Count(l, "kickstart=") != 1 }) {
		t.Fatalf("incomplete shape set: %d", len(lines))
	}
	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("testdata", "os-install.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("os-install documents changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
