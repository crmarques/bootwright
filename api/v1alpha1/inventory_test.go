package v1alpha1

import (
	"slices"
	"strings"
	"testing"
)

func TestInventoryEdges(t *testing.T) {
	objects, packages := exampleDocuments(t)
	deps, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	for owner, expected := range map[string][]string{
		"Machine/ceph-dc1-01":           {"BareMetalHost/ceph-dc1-01", "MachineNetworkConfig/ceph-network"},
		"BareMetalHost/ceph-dc1-01":     {"MachineProvider/ceph-bare-metal", "Secret/ceph-bmc-ca-bundle"},
		"EgressProfile/platform":        {"Proxy/default"},
		"Machine/controller":            {"EgressProfile/platform"},
		"CephCluster/ceph-stretch":      {"Registry/ceph-vendor", "OIDCProvider/ceph-oidc"},
		"CephObjectGateway/rgw-default": {"LDAPServer/ceph-ldap", "Secret/ceph-ldap-bind-password"},
		"OpenShiftCluster/ocp-east":     {"Registry/openshift-vendor", "Registry/ceph-vendor", "EgressProfile/platform"},
	} {
		for _, id := range expected {
			if !slices.Contains(deps.Needs[owner], id) {
				t.Errorf("%s missing %s, got %v", owner, id, deps.Needs[owner])
			}
		}
	}
	if slices.Contains(deps.Needs["MachineInstallProfile/rhel-ceph-node"], "EgressProfile/platform") {
		t.Fatal("null failed to suppress profile")
	}
}

func TestInventoryRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]Object)
	}{
		{"duplicate host claim", func(x map[string]Object) {
			x["Machine/ceph-dc1-02"].Spec.(*MachineSpec).Hardware.HostRef = "ceph-dc1-01"
		}},
		{"endpoint alias", func(x map[string]Object) {
			x["BareMetalHost/ceph-dc1-01"].Spec.(*BareMetalHostSpec).BMC.Address = strings.Replace(x["BareMetalHost/ceph-dc1-02"].Spec.(*BareMetalHostSpec).BMC.Address, "example.test/", "EXAMPLE.test:443/", 1)
		}},
		{"missing host pin", func(x map[string]Object) {
			x["BareMetalHost/ceph-dc1-01"].Spec.(*BareMetalHostSpec).BMC.TLS = &BMCTLS{Verification: "certificate"}
		}},
		{"shared host pin", func(x map[string]Object) {
			for _, name := range []string{"ceph-dc1-01", "ceph-dc1-02"} {
				x["BareMetalHost/"+name].Spec.(*BareMetalHostSpec).BMC.TLS = &BMCTLS{Verification: "certificate", TrustBundleRef: "ceph-bmc-ca-bundle"}
			}
		}},
		{"unsafe root overwrite", func(x map[string]Object) {
			size := int64(8192)
			x["Machine/ocp-east-01"].Spec.(*MachineSpec).Hardware.RootDisk = &RootDisk{SerialNumber: "os", SizeBytes: &size, OnInstall: "overwrite"}
			x["BareMetalHost/ocp-east-01"].Spec.(*BareMetalHostSpec).BMC.TLS = &BMCTLS{Verification: "unverified"}
		}},
		{"unsafe erase", func(x map[string]Object) {
			x["BareMetalHost/ceph-dc1-01"].Spec.(*BareMetalHostSpec).BMC.TLS = &BMCTLS{Verification: "unverified"}
		}},
		{"trunk delivered untagged", func(x map[string]Object) {
			a := &x["MachineProvider/ceph-bare-metal"].Spec.(*MachineProviderSpec).Baremetal.NetworkAttachments[0]
			a.UntaggedNetworkRef = a.TaggedNetworkRefs[0]
			a.TaggedNetworkRefs = a.TaggedNetworkRefs[1:]
		}},
		{"missing profile", func(x map[string]Object) { x["Machine/controller"].Spec.(*MachineSpec).EgressProfileRef = "unknown" }},
		{"missing registry", func(x map[string]Object) {
			x["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec).Sources.Images.RegistryRef = "unknown"
		}},
		{"disconnected without mirrors", func(x map[string]Object) {
			x["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec).Sources.Images.SourcePolicy = "NeverContactSource"
		}},
		{"wrong client secret", func(x map[string]Object) {
			x["CephObjectGateway/rgw-default"].Spec.(*CephObjectGatewaySpec).Authentication.LDAP.BindPasswordRef = "ceph-bmc-ca-bundle"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects, packages := exampleDocuments(t)
			tc.change(objectIndex(objects))
			if err := ValidateBlueprint(objects, packages); err == nil {
				t.Fatal("accepted unsafe configuration")
			}
		})
	}
}

// Proves: MACHINES-18, MACHINES-S11
func TestMediaExceptionCoversEveryMediaKind(t *testing.T) {
	objects, packages := exampleDocuments(t)
	x := objectIndex(objects)
	restore := true
	for _, host := range []string{"ocp-east-01", "ceph-dc1-01"} {
		x["BareMetalHost/"+host].Spec.(*BareMetalHostSpec).BMC.VirtualMedia = &BMCVirtualMedia{Verification: "unverified", RestoreVerification: &restore}
	}
	if x["Machine/ocp-east-01"].Spec.(*MachineSpec).OS.ClusterInstalled == nil || x["Machine/ceph-dc1-01"].Spec.(*MachineSpec).OS.Install == nil {
		t.Fatal("the example no longer pairs a cluster node with an OS install")
	}
	if err := ValidateBlueprint(objects, packages); err != nil {
		t.Fatal(err)
	}
}

func TestMirrorRoutingPreservesHops(t *testing.T) {
	objects, packages := exampleDocuments(t)
	x := objectIndex(objects)
	mirror := x["Registry/ceph-vendor"]
	mirror.Metadata.Name = "replica"
	mirror.Spec = &RegistrySpec{External: &ExternalRegistry{URL: "https://mirror.example.test"}}
	objects = append(objects, mirror)
	source := &x["CephCluster/ceph-stretch"].Spec.(*CephClusterSpec).Sources.Images
	source.Mirrors = []RegistryLocation{{RegistryRef: "replica", RepositoryPrefix: "mirror/ceph"}}
	source.SourcePolicy = "NeverContactSource"
	deps, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	routes := deps.ImageSources["CephCluster/ceph-stretch"]
	if len(routes) != 1 || routes[0].Origin != "cp.icr.io/cp/ibm-ceph" || len(routes[0].Attempts) != 1 || routes[0].Attempts[0].Repository != "mirror.example.test/mirror/ceph" || routes[0].Attempts[0].CredentialsRef != "" {
		t.Fatalf("origin leaked into mirror route: %+v", routes)
	}
	if slices.Contains(deps.Needs["CephCluster/ceph-stretch"], "Registry/ceph-vendor") {
		t.Fatal("disconnected operation would contact the origin")
	}
	if !slices.Contains(deps.Needs["CephCluster/ceph-stretch"], mirror.Identity()) {
		t.Fatal("missing mirror dependency")
	}
}

func TestCephProofRequiresDeclaredVerifiedLocation(t *testing.T) {
	objects, packages := exampleDocuments(t)
	deps, err := ResolveDependencies(objects, packages)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for key, run := range deps.Runs {
		if run.Binding.Addon.Name == "ceph-upgrade" {
			id = key
			break
		}
	}
	run := deps.Runs[id]
	route := &deps.ImageSources[run.Target.Identity()][0]
	route.Attempts = []PullLocation{{Repository: "mirror.example.test/ceph"}}
	proof := func(key, digit string) CephImageEvidence {
		release, ok := releaseInput(run.Binding.Inputs.Values[key])
		if !ok {
			t.Fatal(key)
		}
		name, _, _ := strings.Cut(release.DaemonImage, ":")
		digest := "sha256:" + strings.Repeat(digit, 64)
		return CephImageEvidence{FSID: "cluster", Release: release, CanonicalRepository: route.Origin + "/" + name, Digest: digest, VerifiedRepositories: map[string]string{"mirror.example.test/ceph/" + name: digest}}
	}
	from, to := proof("from", "a"), proof("to", "b")
	pins, err := deps.PinCephUpgrade(id, "cluster", from, to)
	if err != nil || len(pins["from"].VerifiedImages) != 2 || !strings.HasPrefix(pins["to"].DaemonImage, "mirror.example.test/ceph/") {
		t.Fatal(pins, err)
	}
	for _, change := range []func(*CephImageEvidence){
		func(e *CephImageEvidence) { e.FSID = "another" },
		func(e *CephImageEvidence) { e.Digest = from.Digest },
		func(e *CephImageEvidence) { e.CanonicalRepository = "other.example.test/ceph" },
		func(e *CephImageEvidence) {
			e.VerifiedRepositories = map[string]string{"other.example.test/ceph": e.Digest}
		},
		func(e *CephImageEvidence) {
			for k := range e.VerifiedRepositories {
				e.VerifiedRepositories[k] = from.Digest
			}
		},
	} {
		bad := proof("to", "b")
		change(&bad)
		if _, err := deps.PinCephUpgrade(id, "cluster", from, bad); err == nil {
			t.Fatal("accepted invalid proof", bad)
		}
	}
}

func TestPhysicalAndVirtualMACConflict(t *testing.T) {
	objects, _ := exampleDocuments(t)
	index := objectIndex(objects)
	host := index["BareMetalHost/ceph-dc1-01"]
	mac := host.Spec.(*BareMetalHostSpec).NICs[0].MACAddress
	index["MachineProvider/vc"] = Object{Spec: &MachineProviderSpec{VSphere: &VSphereProvider{
		MachineProfiles:    []MachineProfile{{Name: "small"}},
		NetworkAttachments: []VSphereAttachment{{NetworkAttachment: NetworkAttachment{Name: "port"}}},
	}}}
	vm := Object{Kind: Machine, Metadata: Metadata{Name: "guest"}, Spec: &MachineSpec{
		OS:       MachineOS{Uninstalled: &struct{}{}},
		Hardware: &MachineHardware{ProviderRef: "vc", ProfileRef: "small", NICs: []MachineNIC{{Name: "eth0", MACAddress: mac}}}}}
	for _, order := range [][]Object{{host, vm}, {vm, host}} {
		g := &infrastructure{index: index, hardware: map[string]string{}}
		if err := g.validateObject(order[0]); err != nil {
			t.Fatal(err)
		}
		if err := g.validateObject(order[1]); err == nil {
			t.Fatalf("%s accepted duplicate MAC", order[1].Identity())
		}
	}
}

// Proves: MACHINES-16, PROVIDERS-10
func TestBMCVerification(t *testing.T) {
	b := MachineBMC{Address: "https://controller.example.test/redfish/v1/Systems/1", TLS: &BMCTLS{Verification: "certificate"}}
	if b.validate() == nil {
		t.Fatal("accepted a missing trust reference")
	}
	b.TLS.TrustBundleRef = "pin"
	if err := b.validate(); err != nil {
		t.Fatal(err)
	}
	b.Address = strings.Replace(b.Address, "https:", "http:", 1)
	if b.validate() == nil {
		t.Fatal("accepted a pin over HTTP")
	}
}

// Proves: OBJECTS-16.
func TestCloudPlatformGroups(t *testing.T) {
	objects, _ := exampleDocuments(t)
	for _, o := range objects {
		if o.Metadata.Labels["component"] == "" {
			t.Errorf("%s/%s has no component", o.Kind, o.Metadata.Name)
		}
	}
	for expr, want := range map[string]int{
		"component=ceph":                                     7,
		"component=ceph,node-role=osd":                       6,
		"component=ceph,platform=provided,node-role=arbiter": 1,
		"cluster=ocp-east,platform=bare-metal":               3,
		"cluster=hub-east,host-cluster=ocp-east":             6,
		"role=hub,node-role=worker":                          6,
	} {
		sel, err := ParseSelector(expr)
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, o := range objects {
			if o.Kind == "Machine" && sel.Matches(o.Metadata.Labels) {
				got++
			}
		}
		if got != want {
			t.Errorf("%s selected %d machines, want %d", expr, got, want)
		}
	}
}
