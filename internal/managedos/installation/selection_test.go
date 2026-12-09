package installation

import (
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func onlyRequest(t *testing.T, catalog api.Catalog) (Request, Requirements) {
	t.Helper()
	requests, requirements, err := requestsFor(catalog, "controller", lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwnershipID}, nil, nil, true)
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests = %d (%v)", len(requests), err)
	}
	return requests[0], requirements[0]
}

func TestRequestFreezesThePublishedContentAndItsURLs(t *testing.T) {
	request, _ := onlyRequest(t, labCatalog())
	if request.Identity.Block != "os-install-rhel-01" || request.Identity.Profile != "rhel-9-8" {
		t.Fatalf("identity = %+v", request.Identity)
	}
	root := "/var/lib/bootwright-hosted/lab/services/artifact-server/lab-artifacts/public"
	if request.Image.Path != root+"/os/machines/rhel-01/ctx-cccccccccccccccccccccccccccccccc/install.iso" {
		t.Fatalf("image path = %q", request.Image.Path)
	}
	if request.Image.URL != "https://192.0.2.1:8443/os/machines/rhel-01/ctx-cccccccccccccccccccccccccccccccc/install.iso" {
		t.Fatalf("image url = %q", request.Image.URL)
	}
	if request.Tree == nil || request.Tree.Path != root+"/os/trees/rhel-9-8/ctx-cccccccccccccccccccccccccccccccc/tree" {
		t.Fatalf("tree = %+v", request.Tree)
	}
	if request.Tree.URL != "http://192.0.2.1:8080/os/trees/rhel-9-8/ctx-cccccccccccccccccccccccccccccccc/tree" {
		t.Fatalf("tree url = %q", request.Tree.URL)
	}
	if request.BootMedia.Name != "rhel-9.8-x86_64-boot.iso" || request.TreeMedia.Name != "rhel-9.8-x86_64-dvd.iso" {
		t.Fatalf("media = %+v %+v", request.BootMedia, request.TreeMedia)
	}
	if !slices.Equal(request.MediaNames(), []string{"rhel-9.8-x86_64-boot.iso", "rhel-9.8-x86_64-dvd.iso"}) {
		t.Fatalf("media names = %v", request.MediaNames())
	}
}

// The Machine is booted through its own controller, at the endpoint its
// provider's allocation rule derives, and proved through the channel that
// substrate offers. The installation reads both from the derived target and
// names no substrate itself.
func TestRequestBootsThroughTheMachinesOwnController(t *testing.T) {
	request, _ := onlyRequest(t, labCatalog())
	if !strings.HasPrefix(request.Target.Controller.Endpoint, "https://192.0.2.1:8000/redfish/v1/Systems/") {
		t.Fatalf("endpoint = %q", request.Target.Controller.Endpoint)
	}
	if request.Target.Controller.CredentialsRef != "lab-bmc-credentials" {
		t.Fatalf("credentials = %q", request.Target.Controller.CredentialsRef)
	}
	if request.Target.Domain != "bootwright-lab-rhel-01" || request.Target.URI != "qemu:///system" {
		t.Fatalf("identity operation target = %q over %q", request.Target.Domain, request.Target.URI)
	}
	if request.Target.Channel != substrate.ChannelGuestAgent || request.Target.Physical {
		t.Fatalf("target = %+v", request.Target)
	}
	if request.Target.Hardware != nil {
		t.Fatal("a machine its substrate creates carries no hardware to prove")
	}
}

// Every service the guest uses while installing is a requirement, so those
// blocks complete before the installer needs them.
func TestRequirementsNameEveryServiceTheGuestUses(t *testing.T) {
	_, needs := onlyRequest(t, labCatalog())
	if needs.Machine != "rhel-01" {
		t.Fatalf("machine = %q", needs.Machine)
	}
	if !slices.Equal(needs.ArtifactServers, []string{"lab-artifacts"}) {
		t.Fatalf("artifact servers = %v", needs.ArtifactServers)
	}
	if !slices.Equal(needs.DNSServers, []string{"lab-dns"}) || !slices.Equal(needs.NTPServers, []string{"lab-ntp"}) {
		t.Fatalf("services = %v %v", needs.DNSServers, needs.NTPServers)
	}
}

// A Machine's own NTP override replaces the profile's list as a whole, which is
// what the API contract says it does.
func TestAMachineNTPOverrideReplacesTheProfileList(t *testing.T) {
	override := guest(field("os", guest().Spec().Get("os").With("install", guest().Spec().Get("os", "install").With("ntp", api.ListValue()))))
	request, needs := onlyRequest(t, labCatalog(override))
	if len(needs.NTPServers) != 0 {
		t.Fatalf("an empty override kept %v", needs.NTPServers)
	}
	if strings.Contains(request.Kickstart, "--ntpservers=") {
		t.Fatal("an empty override still rendered time sources")
	}
}

// The boot media must be an entry of the host store, because an installation
// serves exactly what the operator imported and proved.
func TestOnlyStoreMediaIsSupported(t *testing.T) {
	remote := api.NewObject(api.MachineImage, "rhel-9-8-boot", api.Value{}, api.MapValue(
		text("bootMedia", "https://example.test/boot.iso"),
		text("checksum", strings.Repeat("a", 64)),
	))
	_, _, err := Requests(labCatalog(remote), "controller", testContext)
	expectRefusal(t, err, "install.media-unusable")
}

// A declared checksum is canonicalized and compared with the store's record,
// never frozen in its place: the request freezes the record alone.
func TestADeclaredChecksumIsComparedNotFrozen(t *testing.T) {
	pinned := api.NewObject(api.MachineImage, "rhel-9-8-boot", api.Value{}, api.MapValue(
		text("bootMedia", "local-media:rhel-9.8-x86_64-boot.iso"),
		text("checksum", "SHA256:"+strings.Repeat("A", 64)),
	))
	request, _ := onlyRequest(t, labCatalog(pinned))
	if request.BootMedia.SHA256 != "" || request.BootMedia.declared != strings.Repeat("a", 64) {
		t.Fatalf("boot media = %+v", request.BootMedia)
	}
	records := labRecords()
	records[bootImageName] = MediaRecord{SHA256: strings.Repeat("a", 64), Size: 7, Observed: 7}
	frozen, err := PinMedia(labCatalog(pinned), request, records)
	if err != nil || frozen.BootMedia.SHA256 != strings.Repeat("a", 64) || frozen.BootMedia.Size != 7 {
		t.Fatalf("frozen boot media = %+v (%v)", frozen.BootMedia, diagnostics.Of(err))
	}
	if _, err := PinMedia(labCatalog(pinned), request, labRecords()); err == nil {
		t.Fatal("a record differing from the declared checksum was frozen")
	}
	malformed := api.NewObject(api.MachineImage, "rhel-9-8-boot", api.Value{}, api.MapValue(
		text("bootMedia", "local-media:rhel-9.8-x86_64-boot.iso"), text("checksum", "abc"),
	))
	_, _, err = Requests(labCatalog(malformed), "controller", testContext)
	expectRefusal(t, err, "api.value")
}

// A profile with no package source installs from the boot media itself, which
// is the DVD case, and publishes no tree.
func TestAProfileWithoutAPackageSourceInstallsFromItsMedia(t *testing.T) {
	anaconda := installProfile().Spec().Get("installer", "anaconda")
	plain := installProfile(field("installer", api.MapValue(field("anaconda", api.MapValue(
		text("imageRef", anaconda.Get("imageRef").Text()),
		field("redfishVirtualMedia", anaconda.Get("redfishVirtualMedia")),
	)))))
	request, needs := onlyRequest(t, labCatalog(plain))
	if request.Tree != nil || request.TreeMedia != nil {
		t.Fatalf("a profile without a source published %+v", request.Tree)
	}
	if !strings.Contains(request.Kickstart, "\ncdrom\n") {
		t.Fatal("the installer was not pointed at its own media")
	}
	if !slices.Equal(needs.ArtifactServers, []string{"lab-artifacts"}) {
		t.Fatalf("artifact servers = %v", needs.ArtifactServers)
	}
}

// A profile without the anaconda arm is refused before registration, through
// the Machine that selects it, saying what the install profile lacks and
// naming the field to select on it.
func TestUnsupportedNamesEveryProfileArmThisContractRefuses(t *testing.T) {
	customizations := installProfile().Spec().Get("customizations")
	for name, test := range map[string]struct {
		profile api.Object
		refusal [2]string
	}{
		"template clone": {installProfile(field("installer", api.MapValue(field("templateClone", api.MapValue(
			field("seed", api.MapValue(field("cloudInit", api.MapValue()))),
		))))), [2]string{
			"the template clone installer requires a Machine profile with a source template on a substrate that supports cloning",
			"select spec.installer.anaconda on MachineInstallProfile/rhel-9-8, or select a machine profile with a source template",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			unsupported := lifecycle.Identities(Refusals(labCatalog(test.profile)))
			if !slices.Equal(unsupported, []string{"Machine/rhel-01"}) {
				t.Fatalf("unsupported = %v", unsupported)
			}
			want := []lifecycle.Refusal{{Kind: "Machine", Name: "rhel-01", Reason: test.refusal[0], Remediation: test.refusal[1]}}
			if refused := Refusals(labCatalog(test.profile)); !slices.Equal(refused, want) {
				t.Fatalf("refusals = %+v, want %+v", refused, want)
			}
		})
	}
	if unsupported := lifecycle.Identities(Refusals(labCatalog())); len(unsupported) != 0 {
		t.Fatalf("the supported shape reported %v", unsupported)
	}
	// A profile that declares FIPS disabled has selected nothing, so it
	// installs exactly as one that never mentioned it.
	disabled := installProfile(field("customizations", customizations.With("security", api.MapValue(
		field("fips", api.MapValue(field("enabled", api.BoolValue(false)))),
	))))
	if unsupported := lifecycle.Identities(Refusals(labCatalog(disabled))); len(unsupported) != 0 {
		t.Fatalf("a disabled FIPS declaration reported %v", unsupported)
	}
	if unsupported := lifecycle.Identities(Refusals(labCatalog(fipsProfile()))); len(unsupported) != 0 {
		t.Fatalf("an enabled FIPS declaration on a virtual Machine reported %v", unsupported)
	}
	if unsupported := lifecycle.Identities(Refusals(labCatalog(encryptingProfile(), recoverySecret(api.MapValue(field("generated", api.MapValue())))))); len(unsupported) != 0 {
		t.Fatalf("disk encryption on a virtual Machine reported %v", unsupported)
	}
}

// A physical installation erases the disk it names, so a Machine that names
// none by its wwn, serial number and size or a logical volume refuses before
// registration rather than leaving the installer to clear every disk the
// server holds. A device path names no root on a physical Machine: a kernel
// name another boot gives another disk, and a by-id WWN path refuses naming
// the wwn it spells.
func TestAPhysicalInstallationWithoutANamedRootDeviceRefuses(t *testing.T) {
	const everyForm = "spec.hardware.rootDisk.wwn"
	for name, test := range map[string]struct {
		hints  api.Value
		remedy []string
	}{
		"predicates only":         {api.MapValue(text("model", "PERC H755"), number("minSizeGigabytes", "400")), []string{everyForm + " on Machine/metal-01", "its volumeRef to an existing logical volume", "default to bootVolume"}},
		"a kernel name":           {api.MapValue(text("deviceName", "/dev/sda")), []string{"remove spec.hardware.rootDisk.hints.deviceName from Machine/metal-01", everyForm, "volumeRef", "bootVolume"}},
		"another by-id path":      {api.MapValue(text("deviceName", "/dev/disk/by-id/ata-ST4000NM0035_ZC1A2B3C")), []string{"remove spec.hardware.rootDisk.hints.deviceName from Machine/metal-01", everyForm, "volumeRef", "bootVolume"}},
		"a by-id partition":       {api.MapValue(text("deviceName", "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4-part1")), []string{"remove spec.hardware.rootDisk.hints.deviceName from Machine/metal-01", everyForm}},
		"a by-id WWN path":        {api.MapValue(text("deviceName", "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4")), []string{"replace spec.hardware.rootDisk.hints.deviceName on Machine/metal-01 with " + everyForm + ": 0x5000c500a1b2c3d4"}},
		"a by-id path beside wwn": {api.MapValue(text("deviceName", "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4"), text("wwn", "0x5000c500a1b2c3d4")), []string{everyForm + ": 0x5000c500a1b2c3d4"}},
		"an uppercase wwn":        {api.MapValue(text("wwn", "0x5000C500A1B2C3D4")), []string{everyForm + " on Machine/metal-01 to the disk's WWN in that form"}},
		"a wwn of another length": {api.MapValue(text("wwn", "0x5000c500a1b2c3")), []string{everyForm + " on Machine/metal-01 to the disk's WWN in that form"}},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := labCatalog(metalProvider(), server(test.hints))
			if unsupported := lifecycle.Identities(Refusals(catalog)); !slices.Equal(unsupported, []string{"Machine/metal-01"}) {
				t.Fatalf("unsupported = %v", unsupported)
			}
			_, _, err := Requests(catalog, "controller", testContext)
			expectRefusal(t, err, "install.unsupported")
			remediation := diagnostics.Of(err)[0].Remediation
			for _, want := range test.remedy {
				if !strings.Contains(remediation, want) {
					t.Fatalf("remediation = %q, want %q", remediation, want)
				}
			}
		})
	}
}

// The explicit exception is frozen in the request rather than widening the
// provider default or management TLS policy.
func TestAPrivateInstallationFreezesExplicitDisabledVerification(t *testing.T) {
	metal := metalOn("eno1", hardwareNIC("eno1", "52:54:00:9a:1b:01"))
	metal = metal.WithSpec(metal.Spec().WithPath(api.StringValue(substrate.TrustDisableVerification),
		"hardware", "bmc", "virtualMedia", "tls", "trust"))
	catalog := metalCatalog(metal, metalNetwork(declaredInterface("eno1", "ethernet")))
	if unsupported := lifecycle.Identities(Refusals(catalog)); len(unsupported) != 0 {
		t.Fatalf("unsupported = %v", unsupported)
	}
	requests, _, err := Requests(catalog, "controller", testContext)
	index := slices.IndexFunc(requests, func(request Request) bool { return request.Identity.Object == metal.Name() })
	if err != nil || index < 0 || requests[index].Target.Controller.VirtualMedia.Trust != substrate.TrustDisableVerification || requests[index].Target.Controller.VirtualMedia.EnableVerification {
		t.Fatalf("explicit exception lost for the physical target: %v", err)
	}
}

// Importing the server's certificate is the one trust with no fallback: it
// needs the image served over https and the certificate that server presents,
// and a request that lacks either refuses naming the Machine. No selection
// reaches this today, because only a delivered-key target imports and it
// always publishes privately, so the rule is proved on its own statement.
func TestImportCertificateNeedsAnHttpsImageAndItsCertificate(t *testing.T) {
	machine := server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4")))
	importing := func(url string) Request {
		return Request{
			Private:           &Publication{URL: url},
			Target:            Target{Controller: Controller{VirtualMedia: VirtualMedia{Trust: substrate.TrustImportCertificate}}},
			TLSCertificateRef: "lab-artifacts-tls",
		}
	}
	if err := mediaTrustRefusal(machine, importing("https://artifacts.lab.example.test/private/os/metal-01")); err != nil {
		t.Fatalf("an https image with its certificate refused: %v", err)
	}
	public := importing("")
	public.Private, public.Image = nil, &Publication{URL: "https://artifacts.lab.example.test/os/metal-01/install.iso"}
	if err := mediaTrustRefusal(machine, public); err != nil {
		t.Fatalf("an https public image with its certificate refused: %v", err)
	}
	for name, change := range map[string]func(*Request){
		"a plain http image":     func(r *Request) { r.Private.URL = "http://artifacts.lab.example.test/private/os/metal-01" },
		"no server certificate":  func(r *Request) { r.TLSCertificateRef = "" },
		"neither of them at all": func(r *Request) { r.Private.URL, r.TLSCertificateRef = "http://a.test/p", "" },
	} {
		t.Run(name, func(t *testing.T) {
			request := importing("https://artifacts.lab.example.test/private/os/metal-01")
			change(&request)
			err := mediaTrustRefusal(machine, request)
			expectRefusal(t, err, "install.input-invalid")
			reported := diagnostics.Of(err)[0]
			if !strings.Contains(reported.Message, "Machine/metal-01") ||
				reported.Remediation != "select an https artifactServerEndpoint on a server declaring spec.tls.secretRef" {
				t.Fatalf("refusal = %#v", reported)
			}
		})
	}
	for _, trust := range []string{substrate.TrustEstablished, substrate.TrustDisableVerification} {
		request := importing("http://a.test/p")
		request.TLSCertificateRef = ""
		request.Target.Controller.VirtualMedia.Trust = trust
		if err := mediaTrustRefusal(machine, request); err != nil {
			t.Fatalf("%s needs no certificate to import, yet refused: %v", trust, err)
		}
	}
}

// A delivered-key installation hands its controller the private installer
// image URL, so a controller reached over plain http, or over https without
// verifying its certificate, refuses before registration with the one reason
// and remedy, and Unsupported agrees with the request builder.
func TestAPrivateInstallationRefusesAnUnverifiedController(t *testing.T) {
	const reason = "a Machine whose installation delivers private material hands its BMC the private installer image URL, " +
		"so the BMC must be reached over https with its certificate verified"
	const remedy = "address the BMC of Machine/metal-01 with an https:// spec.hardware.bmc.address and remove the tls.verification: none opt-out " +
		"on Machine/metal-01; " +
		"name the authority that issued its certificate in tls.trustBundleRef when the system trust store does not hold it"
	for name, change := range map[string]func(api.Value) api.Value{
		"an http controller": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("http://bmc-01.lab.example.test/redfish/v1/Systems/1"), "hardware", "bmc", "address")
		},
		"verification disabled": func(spec api.Value) api.Value {
			return spec.WithPath(api.StringValue("none"), "hardware", "bmc", "tls", "verification")
		},
	} {
		t.Run(name, func(t *testing.T) {
			metal := server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4")))
			metal = metal.WithSpec(change(metal.Spec()))
			catalog := labCatalog(metalProvider(), metal, sshKeySecret(api.MapValue(field("generated", api.MapValue(text("keyType", "ed25519"))))))
			refusals := Refusals(catalog)
			if unsupported := lifecycle.Identities(refusals); !slices.Equal(unsupported, []string{"Machine/metal-01"}) {
				t.Fatalf("unsupported = %v", unsupported)
			}
			_, _, err := Requests(catalog, "controller", testContext)
			expectRefusal(t, err, "install.unsupported")
			reported := diagnostics.Of(err)[0]
			if reported.Message != reason || reported.Remediation != remedy {
				t.Fatalf("refusal = %q / %q", reported.Message, reported.Remediation)
			}
		})
	}
}

// A delivered key's URL is named by the Kickstart implanted in the installer
// image, so that image is never derived as a public publication.
func TestAPhysicalInstallationRefusesWhileItsHostKeyWouldBePublic(t *testing.T) {
	catalog := labCatalog(metalProvider(), server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4"))),
		sshKeySecret(api.MapValue(field("generated", api.MapValue()))))
	requests, _, err := Requests(catalog, "controller", testContext)
	if err != nil {
		t.Fatalf("requests: %v", diagnostics.Of(err))
	}
	delivered := 0
	for _, request := range requests {
		if request.Target.Channel != substrate.ChannelDeliveredKey {
			continue
		}
		delivered++
		if request.Image != nil || request.Private == nil {
			t.Fatalf("a delivered-key installation of %s derived a public image: %+v", request.Identity.Object, request.Image)
		}
	}
	if delivered != 1 {
		t.Fatalf("%d delivered-key installations derived, want 1", delivered)
	}
}

// A physical Machine whose controller is reached over verified https derives
// a request that publishes its installer image only beneath its private
// subtree: no public image, the private parent and URL, the serving
// certificate the installer verifies, and the key type it installs.
func TestAVerifiedPhysicalInstallationDerivesAPrivateRequest(t *testing.T) {
	catalog := labCatalog(metalProvider(), server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4"))),
		sshKeySecret(api.MapValue(field("generated", api.MapValue(text("keyType", "rsa"))))))
	if refusals := Refusals(catalog); len(refusals) != 0 {
		t.Fatalf("refusals = %v", refusals)
	}
	requests, requirements, err := requestsFor(catalog, "controller", lifecycle.ContextIdentity{Name: testContext, OwnershipID: testOwnershipID}, nil, nil, true)
	if err != nil {
		t.Fatalf("requests: %v", diagnostics.Of(err))
	}
	var request Request
	var needs Requirements
	for index, candidate := range requests {
		if candidate.Identity.Object == "metal-01" {
			request, needs = candidate, requirements[index]
		}
	}
	root := "/var/lib/bootwright-hosted/lab/services/artifact-server/lab-artifacts/public"
	if request.Image != nil {
		t.Fatalf("a delivered-key installation froze a public image: %+v", request.Image)
	}
	if request.Private == nil || request.Private.Path != root+"/private/os/machines/metal-01/ctx-cccccccccccccccccccccccccccccccc" || request.Private.URL != "https://192.0.2.1:8443/private/os/machines/metal-01/ctx-cccccccccccccccccccccccccccccccc" {
		t.Fatalf("private = %+v", request.Private)
	}
	if request.TLSCertificateRef != "lab-artifacts-tls" || request.Target.HostKeyType != "rsa" || !request.Target.Physical {
		t.Fatalf("request = %+v", request)
	}
	if !slices.Contains(needs.ArtifactServers, "lab-artifacts") || needs.Machine != "metal-01" {
		t.Fatalf("requirements = %+v", needs)
	}
	if keys := request.ReservationKeys(); !slices.Contains(keys, "path:"+root+"/private/os/machines/metal-01/ctx-cccccccccccccccccccccccccccccccc") || slices.Contains(keys, "path:") {
		t.Fatalf("reservation keys = %v", keys)
	}
	if !strings.Contains(request.Kickstart, PrivateURLToken) {
		t.Fatalf("the kickstart names no private URL")
	}
}

// The Kickstart selects its root disk by name alone, so a Machine declaring any
// other hint refuses before registration on either arm, naming each field to
// remove, rather than being installed onto a disk those hints did not select;
// only a physical Machine's wwn and serialNumber are carried, as proofs. A
// physical Machine reaches this refusal before the delivered-key one, so its
// remediation is the hint and not the key.
func TestAnInstallationRefusesARootDeviceHintItCannotCarry(t *testing.T) {
	onGuest := func(hints api.Value) api.Object {
		declared := guest()
		return declared.WithSpec(declared.Spec().WithPath(hints, "hardware", "rootDisk", "hints"))
	}
	for name, test := range map[string]struct {
		overrides   []api.Object
		machine     string
		remediation string
	}{
		"a physical model": {
			[]api.Object{metalProvider(), server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4"), text("model", "PERC H755")))},
			"Machine/metal-01", "remove spec.hardware.rootDisk.hints.model from Machine/metal-01",
		},
		"a physical hctl beside its wwn and serial": {
			[]api.Object{metalProvider(), server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4"),
				text("serialNumber", "ZC1A2B3C"), text("hctl", "0:0:0:0")))},
			"Machine/metal-01", "remove spec.hardware.rootDisk.hints.hctl from Machine/metal-01",
		},
		"a guest's rotational": {
			[]api.Object{onGuest(api.MapValue(field("rotational", api.BoolValue(false))))},
			"Machine/rhel-01", "remove spec.hardware.rootDisk.hints.rotational from Machine/rhel-01",
		},
		"a guest's model alone": {
			[]api.Object{onGuest(api.MapValue(text("model", "QEMU HARDDISK")))},
			"Machine/rhel-01", "remove spec.hardware.rootDisk.hints.model from Machine/rhel-01",
		},
		"a guest's vendor and size": {
			[]api.Object{onGuest(api.MapValue(text("vendor", "QEMU"), number("minSizeGigabytes", "40")))},
			"Machine/rhel-01",
			"remove spec.hardware.rootDisk.hints.minSizeGigabytes, spec.hardware.rootDisk.hints.vendor from Machine/rhel-01",
		},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := labCatalog(test.overrides...)
			if unsupported := lifecycle.Identities(Refusals(catalog)); !slices.Equal(unsupported, []string{test.machine}) {
				t.Fatalf("unsupported = %v", unsupported)
			}
			_, _, err := Requests(catalog, "controller", testContext)
			expectRefusal(t, err, "install.unsupported")
			reported := diagnostics.Of(err)[0]
			if reported.Message != "a managed-OS installation selects its root disk by wwn, serialNumber and sizeBytes or a volumeRef or bootVolume logical volume, and cannot carry the root-disk hints the Machine declares" {
				t.Fatalf("message = %q", reported.Message)
			}
			if reported.Remediation != test.remediation {
				t.Fatalf("remediation = %q", reported.Remediation)
			}
			// Plan and apply refuse before registration with this same
			// reason and remedy, naming the Machine.
			name := strings.TrimPrefix(test.machine, "Machine/")
			want := []lifecycle.Refusal{{Kind: "Machine", Name: name, Reason: reported.Message, Remediation: test.remediation}}
			if refused := Refusals(catalog); !slices.Equal(refused, want) {
				t.Fatalf("refusals = %+v, want %+v", refused, want)
			}
		})
	}
	request, _ := onlyRequest(t, labCatalog(guest()))
	if !strings.Contains(request.Kickstart, "ignoredisk --only-use=vda") {
		t.Fatal("a libvirt guest was not installed onto its derived /dev/vda")
	}
}

// A physical Machine's wwn names its root disk, the installer writing through
// the /dev/disk/by-id path it derives, and a serialNumber and sizeBytes beside
// it are proofs; a serialNumber with its sizeBytes names the disk alone. Each
// is frozen for the %pre to compare. A wwn in another form, or a serial number
// the %pre cannot carry as one word, refuses before registration instead, and
// a serial number without its size names no root disk.
func TestAPhysicalInstallationFreezesTheRootDiskIdentityItDeclares(t *testing.T) {
	const path, wwn = "/dev/disk/by-id/wwn-0x5000c500a1b2c3d4", "0x5000c500a1b2c3d4"
	const badWWN = "a physical installation names its root disk by a wwn of 0x followed by 16 or 32 lowercase hexadecimal digits, and the wwn the Machine declares is not one"
	const badSerial = "a physical installation compares its root disk's serial number inside the installer, and the serialNumber the Machine declares is not one it can compare"
	size := field("sizeBytes", api.IntegerValue("480103981056"))
	for name, test := range map[string]struct {
		hints               api.Value
		wwn, serial, reason string
	}{
		"a wwn alone":                  {api.MapValue(text("wwn", wwn)), wwn, "", ""},
		"a wwn and serial":             {api.MapValue(text("wwn", wwn), text("serialNumber", "ZC1A2B3C")), wwn, "ZC1A2B3C", ""},
		"a serial and size":            {api.MapValue(text("serialNumber", "ZC1A2B3C"), size), "", "ZC1A2B3C", ""},
		"a wwn and size":               {api.MapValue(text("wwn", wwn), size), wwn, "", ""},
		"a wwn beside serial and size": {api.MapValue(text("serialNumber", "ZC1A2B3C"), size, text("wwn", wwn)), wwn, "ZC1A2B3C", ""},
		"a serial without its size": {api.MapValue(text("serialNumber", "ZC1A2B3C")), "", "",
			"a physical installation erases only a root disk named by its wwn, by its serial number and exact size, or by a volumeRef or bootVolume logical volume, and the Machine names none of them"},
		"an uppercase wwn":          {api.MapValue(text("wwn", "0X5000C500A1B2C3D4")), "", "", badWWN},
		"a wwn without its 0x":      {api.MapValue(text("wwn", "5000c500a1b2c3d4")), "", "", badWWN},
		"a wwn in another form":     {api.MapValue(text("wwn", "naa.5000c500a1b2c3d4")), "", "", badWWN},
		"a bad wwn beside a serial": {api.MapValue(text("serialNumber", "ZC1A2B3C"), size, text("wwn", "0X5000C500A1B2C3D4")), "", "", badWWN},
		"a serial with a space":     {api.MapValue(text("wwn", wwn), text("serialNumber", "ZC1A 2B3C")), "", "", badSerial},
		"a serial with a quote":     {api.MapValue(text("wwn", wwn), text("serialNumber", "ZC1A'2B3C")), "", "", badSerial},
		"a serial beyond its bound": {api.MapValue(text("wwn", wwn), text("serialNumber", strings.Repeat("Z", 257))), "", "", badSerial},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := physicalVariantCatalogOn(installProfile(), "ed25519", test.hints)
			if test.reason != "" {
				refused := Refusals(catalog)
				if len(refused) != 1 || refused[0].Name != "metal-01" || refused[0].Reason != test.reason {
					t.Fatalf("refusals = %+v", refused)
				}
				_, _, err := Requests(catalog, "controller", testContext)
				expectRefusal(t, err, "install.unsupported")
				return
			}
			if refused := Refusals(catalog); len(refused) != 0 {
				t.Fatalf("a carried root disk identity was refused: %+v", refused)
			}
			request, _ := onlyRequest(t, catalog)
			wantPath, wantSize := path, int64(0)
			if !test.hints.Has("wwn") {
				wantPath = ""
			}
			if test.hints.Has("sizeBytes") {
				wantSize = 480103981056
			}
			if hardware := request.Target.Hardware; hardware == nil || hardware.RootDevice != wantPath || hardware.WWN != test.wwn || hardware.SerialNumber != test.serial || hardware.SizeBytes != wantSize {
				t.Fatalf("frozen hardware = %+v", request.Target.Hardware)
			}
			if wantPath != "" && (!strings.Contains(request.Kickstart, "\nignoredisk --only-use=disk/by-id/wwn-0x5000c500a1b2c3d4\n") ||
				!strings.Contains(request.Kickstart, "\nclearpart --all --initlabel --drives=disk/by-id/wwn-0x5000c500a1b2c3d4\n") ||
				!strings.Contains(request.Kickstart, "readlink -f -- '"+path+"'")) {
				t.Fatal("the installer does not write through the by-id path the wwn derives")
			}
			if wantSize != 0 && !strings.Contains(request.Kickstart, "!= '480103981056'") {
				t.Fatal("the target proof does not compare the frozen root disk size")
			}
			if wantPath == "" && (!strings.Contains(request.Kickstart, "%include "+diskInclude) || strings.Contains(request.Kickstart, "\nclearpart --all --initlabel\n")) {
				t.Fatal("a root disk named by serial number is not partitioned through the include its target proof writes")
			}
			if test.wwn != "" && !strings.Contains(request.Kickstart, "!= 'naa.5000c500a1b2c3d4'") ||
				test.serial != "" && !strings.Contains(request.Kickstart, "!= '"+test.serial+"'") {
				t.Fatal("the target proof does not compare the frozen root disk identity")
			}
		})
	}
}

func TestSelectionRefusesWhatItCannotDerive(t *testing.T) {
	noKey := api.NewObject(api.Environment, "lab-rhel", api.Value{}, api.MapValue(
		field("controller", api.MapValue(text("machineRef", "controller"))),
	))
	noAddress := guest(field("network", guest().Spec().Get("network").With("installAddressRef", api.StringValue("absent"))))
	noInterface := guest(field("network", guest().Spec().Get("network").With("addresses", api.ListValue(
		api.MapValue(text("name", "fqdn"), text("address", "rhel-01.lab.example.test")),
		api.MapValue(text("name", "ip"), text("address", "198.51.100.11")),
	))))
	noFQDN := guest(field("network", guest().Spec().Get("network").With("addresses", api.ListValue(
		api.MapValue(text("name", "ip"), text("address", "198.51.100.11"), text("interface", "enp1s0")),
	))))
	for name, test := range map[string]struct {
		catalog api.Catalog
		code    string
	}{
		"no fleet key": {labCatalog(noKey), "api.required"},
		"no address":   {labCatalog(noAddress), "api.reference"},
		"no interface": {labCatalog(noInterface), "api.value"},
		"no fqdn":      {labCatalog(noFQDN), "api.required"},
		// An https publication is verified against its server's certificate
		// before any machine is given it, so a server declaring none refuses.
		"no serving certificate": {labCatalog(artifactServer(field("tls", api.MapValue()))), "api.required"},
		"absent server":          {catalogOf(environment(), controller(), provider(), networkConfig(), bootImage(), installProfile(), guest()), "api.reference"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Requests(test.catalog, "controller", testContext)
			expectRefusal(t, err, test.code)
		})
	}
}

// An unmanaged artifact server is not this product's to publish through,
// because nothing proves it serves what the installation publishes. Name and
// time services are another matter: an external one is used at the address it
// declares.
func TestOnlyManagedServicesAreUsed(t *testing.T) {
	external := api.NewObject(api.ArtifactServer, "lab-artifacts", api.Value{}, api.MapValue(
		text("management", "external"), text("machineRef", "controller"),
	))
	_, _, err := Requests(labCatalog(external), "controller", testContext)
	expectRefusal(t, err, "artifact.server-unmanaged")
}

func TestFrozenRequestsRoundTripExactly(t *testing.T) {
	request, _ := onlyRequest(t, labCatalog())
	data, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRequest(data)
	if err != nil || decoded.Kickstart != request.Kickstart {
		t.Fatalf("round trip: %v", err)
	}
	for name, damaged := range map[string][]byte{
		"trailing data": append(slices.Clone(data), '{', '}'),
		"unknown field": []byte(`{"unexpected":1}`),
		"empty":         {},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeRequest(damaged); err == nil {
				t.Fatal("a malformed frozen request was accepted")
			}
		})
	}
}

// The marker names the request digest, so it can only be built at execution,
// and it is what completion compares byte for byte.
func TestTheMarkerNamesTheRequestItProves(t *testing.T) {
	request, _ := onlyRequest(t, labCatalog())
	request.Identity.OwnershipID = "ctx-cccccccccccccccccccccccccccccccc"
	marker, err := MarkerFor(request, fixtureDigest)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"context":"lab","image":"rhel-9.8-x86_64-boot.iso","machine":"rhel-01","ownershipId":"ctx-cccccccccccccccccccccccccccccccc","profile":"rhel-9-8","request":"` + fixtureDigest + `"}`
	if string(marker) != want {
		t.Fatalf("marker = %s", marker)
	}
	other, _ := MarkerFor(request, "another")
	if string(other) == string(marker) {
		t.Fatal("two requests produced one marker")
	}
	request.Identity.OwnershipID = "ctx-dddddddddddddddddddddddddddddddd"
	recreated, err := MarkerFor(request, fixtureDigest)
	if err != nil || string(recreated) == string(marker) {
		t.Fatalf("recreating the context did not change its marker: %q, %v", recreated, err)
	}
}

func TestMachineAndTreePublicationsCannotOwnEachOthersPaths(t *testing.T) {
	owner := "ctx-cccccccccccccccccccccccccccccccc"
	machine, machineID, err := publicationSubtree(machinePublications, "same-name", owner)
	if err != nil || machine != "os/machines/same-name" || machineID != owner {
		t.Fatalf("the Machine publication did not bind the context: %q, %q, %v", machine, machineID, err)
	}
	tree, treeID, err := artifactserver.TreePublication("same-name", owner)
	if err != nil || tree != "os/trees/same-name" || treeID != owner {
		t.Fatalf("the profile publication did not bind the context: %q, %q, %v", tree, treeID, err)
	}
	if _, _, err := publicationSubtree(machinePublications, "same-name", "../other"); err == nil {
		t.Fatal("an invalid incarnation was accepted as a publication path")
	}
}

// Every version but the one this build writes refuses, and the refusal names
// it so the remedy is the executable that registered the operation.
func TestAFrozenRequestOfAnyOtherVersionRefuses(t *testing.T) {
	for _, version := range []string{"os-install-anaconda-v0", "os-install-anaconda-v2"} {
		_, err := DecodeRequest([]byte(`{"version":"` + version + `"}`))
		if err == nil {
			t.Fatalf("version %q was accepted", version)
		}
		reported := diagnostics.Of(err)
		if len(reported) == 0 || !strings.Contains(reported[0].Message, version) {
			t.Fatalf("the refusal did not name %q: %v", version, err)
		}
	}
}

// A .repo file carries a proxy URL and nothing else, so a Proxy that needs a
// credential or a private trust anchor refuses while a repository would reach
// it, both before registration and in the request builder.
func TestAProxyWithCredentialsRefusesWhileRepositoriesUseIt(t *testing.T) {
	remediation := "select direct: {} or an external Proxy without spec.connection.auth and spec.connection.trustBundleRef in spec.proxy of Machine/rhel-01 or of MachineInstallProfile/rhel-9-8"
	credentialed := "the installed system's repositories would reach Proxy/corporate through a credential or private trust anchor, which an installation cannot carry"
	noURL := "select direct: {} or an external Proxy that declares spec.connection.httpProxy or spec.connection.httpsProxy, without spec.connection.auth and spec.connection.trustBundleRef, in spec.proxy of Machine/rhel-01 or of MachineInstallProfile/rhel-9-8"
	for name, test := range map[string]struct {
		proxy          api.Object
		reason, remedy string
	}{
		"auth": {externalProxy("corporate", text("httpsProxy", "http://proxy.example.test:3128"),
			field("auth", api.MapValue(text("proxyAuthRef", "proxy-credentials")))), credentialed, remediation},
		"trust bundle": {externalProxy("corporate", text("httpsProxy", "http://proxy.example.test:3128"),
			text("trustBundleRef", "corporate-ca")), credentialed, remediation},
		"no URL": {externalProxy("corporate"),
			"the installed system's repositories would be reached through Proxy/corporate, which declares no proxy URL, as a managed Proxy never does, so it cannot serve an installed system's repositories", noURL},
	} {
		t.Run(name, func(t *testing.T) {
			catalog := labCatalog(test.proxy, proxiedGuest(), repositoryProfile("https://mirror.example.test/a"))
			want := []lifecycle.Refusal{{Kind: "Machine", Name: "rhel-01", Reason: test.reason, Remediation: test.remedy}}
			if refused := Refusals(catalog); !slices.Equal(refused, want) {
				t.Fatalf("refusals = %+v, want %+v", refused, want)
			}
			_, _, err := Requests(catalog, "controller", testContext)
			reported := diagnostics.Of(err)
			if len(reported) != 1 || reported[0].Message != test.reason || reported[0].Remediation != test.remedy {
				t.Fatalf("the request builder refused %#v", reported)
			}
		})
	}
}

// With no configured repository the installed system reaches nothing through
// the proxy, so a credentialed one carries nothing and is accepted.
func TestAProxyWithCredentialsIsAcceptedWithoutRepositories(t *testing.T) {
	proxy := externalProxy("corporate", text("httpsProxy", "http://proxy.example.test:3128"), text("trustBundleRef", "corporate-ca"))
	catalog := labCatalog(proxy, proxiedGuest())
	if refused := Refusals(catalog); len(refused) != 0 {
		t.Fatalf("refusals = %+v", refused)
	}
	request, _ := onlyRequest(t, catalog)
	if strings.Contains(request.Kickstart, "proxy") {
		t.Fatalf("the kickstart names a proxy:\n%s", request.Kickstart)
	}
}

// The key a physical installation delivers is installed at its own type's
// path, and only a generated declaration names that type before the material
// exists: its keyType, or the ed25519 admission defaults it to. A key of any
// other source refuses, naming the Secret and the Machine that selects it.
func TestTheDeliveredHostKeyTypeIsItsGeneratedKeyType(t *testing.T) {
	machine := server(api.MapValue(text("wwn", "0x5000c500a1b2c3d4")))
	for _, row := range []struct {
		name   string
		source api.Value
		want   string
	}{
		{"rsa", api.MapValue(field("generated", api.MapValue(text("keyType", "rsa")))), "rsa"},
		{"ecdsaP256", api.MapValue(field("generated", api.MapValue(text("keyType", "ecdsaP256")))), "ecdsaP256"},
		{"defaulted", api.MapValue(field("generated", api.MapValue())), "ed25519"},
	} {
		t.Run(row.name, func(t *testing.T) {
			got, err := hostKeyType(labCatalog(metalProvider(), machine, sshKeySecret(row.source)), machine, "metal-01-host-key")
			if err != nil || got != row.want {
				t.Fatalf("host key type = %q (%v), want %q", got, diagnostics.Of(err), row.want)
			}
		})
	}

	_, err := hostKeyType(labCatalog(metalProvider(), machine,
		sshKeySecret(api.MapValue(field("contextStore", api.MapValue())))), machine, "metal-01-host-key")
	expectRefusal(t, err, "install.unsupported")
	reported := diagnostics.Of(err)[0]
	if reported.Message != "a physical installation installs its delivered SSH host key at the path of the type its generated declaration names, "+
		"and Secret/metal-01-host-key declares no generated source" {
		t.Fatalf("message = %q", reported.Message)
	}
	if reported.Remediation != "declare spec.source.generated.keyType on Secret/metal-01-host-key, "+
		"or name a generated sshKeyPair Secret in spec.os.install.hostKeyRef on Machine/metal-01" {
		t.Fatalf("remediation = %q", reported.Remediation)
	}

	_, err = hostKeyType(labCatalog(metalProvider(), machine), machine, "metal-01-host-key")
	expectRefusal(t, err, "api.reference")
	if reported := diagnostics.Of(err)[0]; reported.Remediation != "declare Secret/metal-01-host-key or correct spec.os.install.hostKeyRef on Machine/metal-01" {
		t.Fatalf("remediation = %q", reported.Remediation)
	}

	token := api.NewObject(api.Secret, "metal-01-host-key", api.Value{}, api.MapValue(
		text("type", "token"), field("source", api.MapValue(field("generated", api.MapValue(number("bytes", "32")))))))
	_, err = hostKeyType(labCatalog(metalProvider(), machine, token), machine, "metal-01-host-key")
	expectRefusal(t, err, "api.value")
}
