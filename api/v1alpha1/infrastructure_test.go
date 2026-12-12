package v1alpha1

import (
	"strings"
	"testing"
)

func TestMachineDiskPolicy(t *testing.T) {
	const doc = `apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: member

spec:
  os:
    clusterInstalled: {}

  hardware:
    providerRef: physical

    bmc:
      address: https://bmc.example/redfish/v1/Systems/1

    nics:
      - name: primary
        macAddress: "00:00:5e:00:53:01"

    firmware:
      secureBoot: false

      biosAttributes:
        count: 1
        enabled: true

    workerImageRef: maintenance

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
		{"unverified erase", "bmc:", "bmc:\n      tls:\n        verification: unverified\n", "verified BMC"},
		{"missing maintenance image", "    workerImageRef: maintenance\n\n", "", "workerImageRef"},
		{"repeat root disk", "serialNumber: storage", "serialNumber: boot", "repeats a disk"},
		{"unsafe install clear", "onRemoval:", "onInstall:", "onInstall"},
		{"two root selectors", "serialNumber: boot", "discover: {}\n      serialNumber: boot", "serialNumber"},
		{"BIOS password setting", "enabled: true", "AdminPassWord: false", "biosAttributes"},
		{"nested BIOS value", "count: 1", "count:\n          - 1\n", "biosAttributes"},
		{"insecure endpoint", "https://", "http://", "HTTP BMC"},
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
		{"mixed providers", InfraProvider, `
baremetal: {}

libvirt:
  machineRef: host
`, false},
		{"external cluster labels", InfraProvider, `
kubevirt:
  namespace: test
  kubeconfigRef: external

  namespaceLabels:
    region: local
`, false},
		{"wrong segment", InfraProvider, `
baremetal: {}

segments:
  - name: net

    libvirt:
      bridge: br0
`, false},
		{"reserved disk", InfraProvider, `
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
  artifactServerRef: server
  packageSource: subscription
`, false},
		{"media only", MachineInstallProfile, `
os:
  version: '9.8'

installer:
  imageRef: img
  artifactServerRef: server

updates:
  policy: none
`, true},
		{"updates without source", MachineInstallProfile, `
os:
  version: '9.8'

installer:
  imageRef: img
  artifactServerRef: server
`, false},
		{"external proxy", Proxy, `
management: external

connection:
  httpsProxy: 'https://proxy.example:3128'
`, true},
		{"external service deployment", DNSServer, `
management: external
address: 192.0.2.1
machineRef: host
`, false},
		{"duplicate endpoints", NTPServer, `
management: managed
machineRef: host

endpoints:
  - name: ntp
    addressRef: a

  - name: ntp
    addressRef: b
`, false},
		{"anonymous bindings", LoadBalancer, `
bindAddresses:
  - address: 192.0.2.1
  - address: 192.0.2.2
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
