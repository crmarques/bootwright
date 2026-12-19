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

// Proves: OS-35, INPUT-26
func TestPlatformInstallProfiles(t *testing.T) {
	rt := platformWithProfile(t, true)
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
		if textField(j.request, "update.policy") != "withinRelease" {
			t.Fatal("missing default release update")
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

func TestInstallRoute(t *testing.T) {
	// Proves: OS-11, OS-12
	rt := platformRuntime(t)
	satellite := rt.index["Entitlement/rhel"].Spec.(*api.EntitlementSpec).RHSM.Satellite
	satellite.Hostname = "satellite.example.test"
	satellite.ContentBaseURL = "https://satellite.example.test/content"
	profile := &api.MachineInstallProfileSpec{EgressProfileRef: "platform", Installer: &api.OSInstaller{PackageSource: "subscription"}, Subscription: &api.OSSubscription{EntitlementRef: "rhel"}}
	d := osInstall{runtime: rt, profile: profile}
	route, err := d.installRoute()
	if err != nil || route == nil || route.register || route.address != "" || route.reaches("repo.outsider.test") != "" {
		t.Fatal("a bypassed Satellite with no proxied repository must resolve no proxy", route, err)
	}
	profile.Customizations = &api.OSCustomizations{Repositories: &api.OSRepositories{Configure: []api.OSRepository{{ID: "outside", BaseURL: "https://repo.outsider.test/outside"}}}}
	route, err = d.installRoute()
	if err != nil || route.register || route.reaches("satellite.example.test") != "" || route.reaches("repo.outsider.test") == "" {
		t.Fatal("a bypassed Satellite must register directly and a foreign host take the proxy", route, err)
	}
	satellite.ContentBaseURL = "https://uncovered.invalid/content"
	if _, err := d.installRoute(); err == nil {
		t.Fatal("a bypass for only one registration endpoint was admitted")
	}
	satellite.Hostname, satellite.ContentBaseURL = "uncovered.invalid", ""
	route, err = d.installRoute()
	if err != nil || !route.register || !strings.HasPrefix(route.address, "http://") {
		t.Fatal("a proxied registration was refused", route, err)
	}
	profile.Subscription = nil
	if route, err = d.installRoute(); err != nil || route.register {
		t.Fatal("a profile with no registration registers through the proxy", route, err)
	}
	rt.index["Proxy/default"] = api.Object{Spec: &api.ProxySpec{External: &api.ExternalProxy{HTTPSProxy: "http://proxy.example.test:3128", CredentialsRef: "login"}}}
	if _, err := d.installRoute(); err == nil {
		t.Fatal("a proxy that asks for a login was written into the Kickstart")
	}
	rt.index["Proxy/default"] = api.Object{Spec: &api.ProxySpec{External: &api.ExternalProxy{HTTPSProxy: "https://proxy.example.test:3128"}}}
	if _, err := d.installRoute(); err == nil {
		t.Fatal("a TLS proxy address was written into the Kickstart")
	}
	profile.EgressProfileRef = ""
	if route, err = d.installRoute(); route != nil || err != nil {
		t.Fatal("a profile with no EgressProfile took a route", route, err)
	}
}

func TestInstallProxyReachesKickstartAndRegistration(t *testing.T) {
	// Proves: OS-11, OS-12
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	profile := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	satellite := rt.index["Entitlement/rhel"].Spec.(*api.EntitlementSpec).RHSM.Satellite
	satellite.Hostname, satellite.ContentBaseURL = "satellite.outsider.test", ""
	profile.EgressProfileRef = "platform"
	profile.Customizations.Repositories.Configure = []api.OSRepository{
		{ID: "inside", BaseURL: "https://repo.example.test/inside"},
		{ID: "outside", BaseURL: "https://repo.outsider.test/outside"},
	}
	d := osInstall{runtime: rt, name: name, m: m, profile: profile, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
	j, err := d.documents(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	if err != nil {
		t.Fatal(err)
	}
	ks := textField(j.request, "kickstart")
	inside := ks[strings.Index(ks, "name=inside"):strings.Index(ks, "name=outside")]
	outside := ks[strings.Index(ks, "name=outside"):]
	proxy := pathValue(j.request, "registration.proxy").(object)
	if !strings.Contains(inside, "\nproxy=\n") || !strings.Contains(outside, "\nproxy=http://") || !strings.Contains(ks, " --proxy=http://") ||
		proxy["scheme"] != "http" || proxy["hostname"] == "" || strings.Contains(ks, "@") && strings.Contains(ks, "://user") {
		t.Fatal("the proxy did not reach the repositories, the rhsm command and the registration request", proxy)
	}
	satellite.Hostname = "satellite.example.test"
	j, err = d.documents(inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true})
	if err != nil || j.request["registration"].(object)["proxy"] != nil || strings.Contains(textField(j.request, "kickstart"), " --proxy=") {
		t.Fatal("a bypassed Satellite registered through the proxy", err)
	}
}

func TestAnUnusedProxyStaysOutOfTheInstallRequest(t *testing.T) {
	// Proves: OS-11, OS-12
	rt := platformRuntime(t)
	const name = "ceph-dc1-01"
	m := rt.index["Machine/"+name].Spec.(*api.MachineSpec)
	profile := rt.index["MachineInstallProfile/"+m.OS.Install.ProfileRef].Spec.(*api.MachineInstallProfileSpec)
	satellite := rt.index["Entitlement/rhel"].Spec.(*api.EntitlementSpec).RHSM.Satellite
	satellite.Hostname, satellite.ContentBaseURL = "satellite.example.test", "https://satellite.example.test/content"
	profile.Installer.PackageSource = "subscription"
	profile.Customizations.Repositories = &api.OSRepositories{Subscription: profile.Customizations.Repositories.Subscription}
	root := inspectedDisk{Serial: "ROOT-001", WWN: "0x5000000000000001", Size: 500 << 30, Blank: true}
	d := osInstall{runtime: rt, name: name, m: m, profile: profile, hardware: &physical{claim: workspace.MachineClaim{Endpoint: "https://controller.example.test"}}}
	profile.EgressProfileRef = ""
	direct, err := d.documents(root)
	if err != nil {
		t.Fatal(err)
	}
	profile.EgressProfileRef = "platform"
	for name, proxy := range map[string]api.ProxySpec{
		"login": {External: &api.ExternalProxy{HTTPSProxy: "http://proxy.example.test:3128", CredentialsRef: "login"}},
		"tls":   {External: &api.ExternalProxy{HTTPSProxy: "https://proxy.example.test:3128", TLS: &api.ClientTLS{TrustBundleRef: "ca"}}},
	} {
		rt.index["Proxy/default"] = api.Object{Spec: &proxy}
		got, err := d.documents(root)
		if err != nil {
			t.Fatalf("%s: an installed host's profile was refused: %v", name, err)
		}
		if digest(got.request) != digest(direct.request) {
			t.Errorf("%s: an unused proxy moved the install request", name)
		}
	}
}
