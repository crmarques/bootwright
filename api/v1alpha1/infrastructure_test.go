package v1alpha1

import (
	"strings"
	"testing"
)

// Proves: MACHINES-24, MACHINES-65.
func TestOverwriteRoot(t *testing.T) {
	const prefix = `os:
  clusterInstalled: {}

hardware:
  hostRef: physical

  rootDisk:
    onInstall: overwrite
    `
	for _, tt := range []struct {
		fields string
		valid  bool
	}{
		{"wwn: '0x5000000000000001'\n    sizeBytes: 8192", true},
		{"serialNumber: os\n    sizeBytes: 8192", true},
		{"wwn: '0x5000000000000001'\n    serialNumber: os\n    sizeBytes: 8192", true},
		{"wwn: '0x5000000000000001'", false},
		{"wwn: '0x0000000000000000'\n    sizeBytes: 8192", false},
		{"discover: {}", false},
		{"sizeBytes: 8192", false},
	} {
		_, err := Decode(wire(Machine, prefix+tt.fields))
		if (err == nil) != tt.valid {
			t.Errorf("%s: %v", tt.fields, err)
		}
	}
}

func TestMachineDiskPolicy(t *testing.T) {
	const doc = `apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: member

spec:
  os:
    clusterInstalled: {}

  hardware:
    hostRef: physical

    firmware:
      secureBoot: false

      biosAttributes:
        count: 1
        enabled: true

    maintenanceImageRef: maintenance

    rootDisk:
      serialNumber: boot
      sizeBytes: 5368709120

    dataDisks:
      - serialNumber: storage
        sizeBytes: 8589934592
        onRemoval: metadataClear
`
	objects, err := Decode([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	machine := objects[0].Spec.(*MachineSpec)
	if firmware := machine.Hardware.Firmware; firmware.SecureBoot == nil || *firmware.SecureBoot || machine.Hardware.DataDisks[0].SizeBytes != 8589934592 {
		t.Fatal("explicit false or 64-bit disk size was lost")
	}
	for _, tc := range []struct{ name, from, to, want string }{

		{"missing maintenance image", "    maintenanceImageRef: maintenance\n\n", "", "maintenanceImageRef"},
		{"repeat root disk", "serialNumber: storage", "serialNumber: boot", "repeats a disk"},
		{"unsafe install clear", "onRemoval:", "onInstall:", "onInstall"},
		{"two root selectors", "serialNumber: boot", "discover: {}\n      serialNumber: boot", "serialNumber"},
		{"BIOS password setting", "enabled: true", "AdminPassWord: false", "biosAttributes"},
		{"nested BIOS value", "count: 1", "count:\n          - 1\n", "biosAttributes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode([]byte(strings.Replace(doc, tc.from, tc.to, 1)))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestInfrastructureDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  Kind
		spec  string
		valid bool
	}{
		{"provided machine", Machine, `
os:
  provided: {}

access:
  local: {}
`, true},
		{"two OS modes", Machine, `
os:
  clusterInstalled: {}
  provided: {}

access:
  local: {}
`, false},
		{"mixed providers", MachineProvider, `
baremetal: {}

libvirt:
  machineRef: host
`, false},
		{"external cluster labels", MachineProvider, `
kubevirt:
  namespace: test
  kubeconfigRef: external

  namespaceLabels:
    region: local
`, false},
		{"wrong attachment", MachineProvider, `
baremetal: {}

attachments:
  - name: net
    libvirt:
      bridge: br0
`, false},
		{"reserved disk", MachineProvider, `
libvirt:
  machineRef: host

  machineProfiles:
    - name: vm
      cpu: 2
      memoryMiB: 1024
      diskGiB: 25
      dataDisks:
        - name: root
          sizeGiB: 5
`, false},
		{"point to point", Network, `
ipv4:
  cidr: 192.0.2.0/31
  gateway: 192.0.2.0
`, true},
		{"broadcast", Network, `
ipv4:
  cidr: 192.0.2.0/24
  gateway: 192.0.2.255
`, false},
		{"host bits", Network, `
ipv6:
  cidr: '2001:db8::1/64'
`, false},
		{"two image sources", MachineImage, `
artifact: install
url: 'https://repo.example/image.iso'
`, false},
		{"subscription without entitlement", MachineInstallProfile, `
os:
  version: '9.8'

installer:
  imageRef: img
  packageSource: subscription

  artifactServer:
    serverRef: server
`, false},
		{"media only", MachineInstallProfile, `
os:
  version: '9.8'

installer:
  imageRef: img

  artifactServer:
    serverRef: server

updates:
  policy: none
`, true},
		{"updates without source", MachineInstallProfile, `
os:
  version: '9.8'

installer:
  imageRef: img

  artifactServer:
    serverRef: server
`, false},
		{"external proxy", Proxy, `
external:
  httpsProxy: 'https://proxy.example:3128'
`, true},
		{"external service deployment", DNSServer, `
external:
  address: 192.0.2.1
  machineRef: host
`, false},
		{"duplicate endpoints", NTPServer, `
managed:
  machineRef: host

  endpoints:
    - name: ntp
      addressRef: a

    - name: ntp
      addressRef: b
`, false},
		{"blank VM", Machine, `
os:
  uninstalled: {}

hardware:
  providerRef: hypervisor
  profileRef: small
`, true},
		{"blank guest config", Machine, `
os:
  uninstalled: {}

hardware:
  providerRef: hypervisor
  profileRef: small

network:
  configRef: net
`, false},
		{"provided assignment", Machine, `
os:
  provided: {}

access:
  local: {}

network:
  addresses:
    - name: ip
      address: 192.0.2.1
      interface: eth0
`, false},
		{"contact", Machine, `
os:
  provided: {}

access:
  local: {}

network:
  contacts:
    - name: ip
      address: 192.0.2.1
`, true},
		{"clone without media", MachineInstallProfile, `
os:
  version: '9.8'

vsphereClone:
  template: /templates/rhel
  requireFIPS: true

updates:
  policy: none
`, true},
		{"ambiguous install route", MachineInstallProfile, `
os:
  version: '9.8'

vsphereClone:
  template: /templates/rhel

installer:
  imageRef: img

  artifactServer:
    serverRef: server

updates:
  policy: none
`, false},
		{"same-name zones", DNSServer, `
managed:
  machineRef: host
  bindAddress: 192.0.2.5

  forwardZones:
    - domain: example.test
      forwarders:
        - 192.0.2.1

    - domain: example.test
      forwarders:
        - 192.0.2.2
`, false},
		{"anonymous bindings", LoadBalancer, `
bindAddresses:
  - address: 192.0.2.1
  - address: 192.0.2.2
`, false},
		{"external registry with trust", Registry, `
external:
  url: https://registry.example.test

  tls:
    trustBundleRef: ca
`, true},
		{"registry missing both bind and endpoint", Registry, `
managed:
  machineRef: host
  credentialsRef: credentials
  pullCredentialsRef: reader

  tls:
    secretRef: cert
`, false},
		{"managed registry", Registry, `
managed:
  machineRef: host
  bindAddress: 192.0.2.5
  credentialsRef: credentials
  pullCredentialsRef: reader

  tls:
    secretRef: cert
`, true},
		{"ambiguous registry", Registry, `
managed:
  machineRef: host
  bindAddress: 192.0.2.5
  credentialsRef: credentials
  pullCredentialsRef: reader

  tls:
    secretRef: cert

external:
  url: https://registry.example.test
`, false},
		{"single node plus worker", OpenShiftCluster, `
release:
  version: 4.22.22

install:
  pullSecretRef: pull

  nodeSSH:
    keyPairRef: key

nodes:
  - name: control
    role: controlPlane
    machineRef: m1

  - name: worker
    role: worker
    machineRef: m2
`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := namedWire(tc.kind, "example", tc.spec)
			if _, err := Decode(doc); (err == nil) != tc.valid {
				t.Fatalf("valid = %t, error = %v", tc.valid, err)
			}
		})
	}
}

func TestVSphereSelection(t *testing.T) {
	const spec = `vsphere:
  vcenters:
    - name: main
      server: vc.example.test
      credentialsRef: operator

  placements:
    - name: compute
      vCenterRef: main
      datacenter: /dc
      computeCluster: /dc/host/compute
      resourcePool: /dc/host/compute/Resources
      datastore: /dc/datastore/fast
      folder: /dc/vm/workloads

  machineProfiles:
    - name: small
      cpu: 2
      memoryMiB: 4096
      diskGiB: 40
      placementRef: compute`
	// Proves: OBJECTS-24
	objects, err := Decode(wire(MachineProvider, strings.TrimSuffix(spec, "\n      placementRef: compute")))
	if err != nil {
		t.Fatal(err)
	}
	literalDefaults(objects[0])
	v := objects[0].Spec.(*MachineProviderSpec).VSphere
	if v.MachineProfiles[0].PlacementRef != v.Placements[0].Name || v.Placements[0].VCenterRef != "main" {
		t.Fatal("unresolved default placement")
	}
	if _, err := Decode(wire(MachineProvider, spec)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to, want string }{
		{"vCenterRef: main", "vCenterRef: missing", "vCenterRef"},
		{"placementRef: compute", "placementRef: missing", "placementRef"},
		{"folder: /dc", "folder: dc", "absolute"},
	} {
		_, err := Decode(wire(MachineProvider, strings.Replace(spec, tc.from, tc.to, 1)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v", tc.want, err)
		}
	}
}

// Proves: MACHINES-18, MACHINES-S11
func TestMediaAndRegistration(t *testing.T) {
	const media = `providerRef: physical

bmc:
  address: https://bmc.example.test/redfish/v1/Systems/1

  virtualMedia:
    verification: unverified

nics:
  - name: eth0
    macAddress: "00:00:5e:00:53:01"`
	if _, err := Decode(wire(BareMetalHost, media)); err != nil {
		t.Fatal(err)
	}
	for _, restore := range []string{"true", "false"} {
		doc := strings.Replace(media, "verification: unverified", "verification: unverified\n    restoreVerification: "+restore, 1)
		objects, err := Decode(wire(BareMetalHost, doc))
		if err != nil {
			t.Fatal(err)
		}
		got := objects[0].Spec.(*BareMetalHostSpec).BMC.VirtualMedia.RestoreVerification
		if got == nil || *got != (restore == "true") {
			t.Fatalf("restoreVerification %s decoded as %v", restore, got)
		}
	}
	for _, tc := range []struct{ from, to, want string }{
		{"verification: unverified", "verification: verified\n    restoreVerification: true", "restoreVerification requires"},
		{"verification: unverified", "restoreVerification: false", "restoreVerification requires"},
		{"verification: unverified", "verification: unverified\n    restoreVerification: \"yes\"", "restoreVerification"},
		{"verification: unverified", "verification: unverified\n    restoreAfterBoot: true", "unknown field"},
	} {
		_, err := Decode(wire(BareMetalHost, strings.Replace(media, tc.from, tc.to, 1)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: want %q, got %v", tc.to, tc.want, err)
		}
	}
	const registration = `rhsm:
  organizationRef: org
  activationKeyRef: key

  satellite:
    hostname: satellite.example.test
    trustBundleRef: ca
    contentBaseURL: https://satellite.example.test/pulp/content`
	if _, err := Decode(wire(Entitlement, registration)); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://other.example.test", "http://satellite.example.test", "https://user@satellite.example.test"} {
		doc := wire(Entitlement, strings.Replace(registration, "https://satellite.example.test", url, 1))
		if _, err := Decode(doc); err == nil {
			t.Errorf("accepted unrelated or untrusted content source")
		}
	}
}
