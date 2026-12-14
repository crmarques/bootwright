package providers

import (
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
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
