//go:build linux && amd64

package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
)

const (
	templateCephHosts    = 6
	grownClusterHosts    = 11
	largestAdmittedHosts = 110
	removalThawsPerBlock = 76
	removalThawsSpread   = 3.0
)

func grownMachine(cluster, host, index, address int, mgrs []string) string {
	name := fmt.Sprintf("ceph-g%02d-%02d", cluster, host)
	var sources strings.Builder
	for _, peer := range append([]string{"controller"}, mgrs...) {
		address := "ssh"
		if peer == "controller" {
			address = "ip"
		}
		fmt.Fprintf(&sources, "        - machine:\n            machineRef: %s\n            addressRef: %s\n", peer, address)
	}
	return fmt.Sprintf(`apiVersion: bootwright.io/v1alpha1
kind: Machine
metadata:
  name: %[1]s
spec:
  site: dc1
  hardware:
    providerRef: bare-metal
    bmc:
      address: https://bmc-%[1]s.example.test/redfish/v1/Systems/1
      tls:
        verification: full
        trustBundleRef: ceph-bmc-ca-bundle
    nics:
      - name: ens65f0
        macAddress: 02:00:01:%02[2]x:%02[3]x:01
        segmentRef: ceph-network
      - name: ens65f1
        macAddress: 02:00:01:%02[2]x:%02[3]x:02
        segmentRef: ceph-network
      - name: ens66f0
        macAddress: 02:00:01:%02[2]x:%02[3]x:03
        segmentRef: ceph-network
      - name: ens66f1
        macAddress: 02:00:01:%02[2]x:%02[3]x:04
        segmentRef: ceph-network
    rootDisk:
      wwn: '0x61%014[4]x'
      serialNumber: GROWN-ROOT-%[4]d
      sizeBytes: 53687091200
    dataDisks:
      - serialNumber: "GROWN-%[4]d-D01"
        sizeBytes: 3840755982336
        onRemoval: metadataClear
      - serialNumber: "GROWN-%[4]d-D02"
        sizeBytes: 3840755982336
        onRemoval: metadataClear
  os:
    install:
      profileRef: rhel-ceph-node
      hostKeyRef: %[1]s-host-key
  firewall:
    management: managed
    ssh:
      allowedSources:
%[5]s  network:
    configRef: ceph-network
    installAddressRef: ssh
    addresses:
      - name: fqdn
        address: %[1]s.machines.example.test
      - name: ssh
        address: 198.51.100.%[6]d
        interface: bond0.200
      - name: cluster
        address: 203.0.113.%[6]d
        interface: bond0.201
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: %[1]s-host-key
spec:
  type: sshKeyPair
  source:
    generated:
      keyType: ecdsaP256
      comment: %[1]s-host-key
`, name, cluster, host, index, sources.String(), address)
}

func grownCluster(cluster, hosts int) string {
	name := fmt.Sprintf("ceph-g%02d", cluster)
	fqdn := func(host int) string { return fmt.Sprintf("ceph-g%02d-%02d.machines.example.test", cluster, host) }
	var nodes, osds strings.Builder
	monitors := []string{}
	for host := 1; host <= hosts; host++ {
		labels := "[osd]"
		if host <= 3 {
			labels, monitors = "[_admin, mon, mgr, osd]", append(monitors, fqdn(host))
		}
		fmt.Fprintf(&nodes, "      - name: node-%02d\n        machineRef: ceph-g%02d-%02d\n        labels: %s\n", host, cluster, host, labels)
		index := cluster*100 + host
		fmt.Fprintf(&osds, "    - service_type: osd\n      service_id: data-%02d\n      placement:\n        hosts: [%s]\n      spec:\n        data_devices:\n          paths: [/dev/disk/by-serial/GROWN-%d-D01, /dev/disk/by-serial/GROWN-%d-D02]\n        encrypted: true\n        tpm2: true\n", host, fqdn(host), index, index)
	}
	return fmt.Sprintf(`apiVersion: bootwright.io/v1alpha1
kind: CephCluster
metadata:
  name: %[1]s
spec:
  management: managed
  packageRepositoryProxy:
    direct: {}
  registryProxy:
    direct: {}
  distribution:
    ibm:
      callHome: enabled
      packages:
        source: vendor
  release: "9.9.1"
  packageVersion: "20.2.1-405.el9cp"
  packages:
    ceph:
      signerRefs:
        - ibm-ceph-packages
    platform:
      signerRefs:
        - rhel-packages
  image:
    base: cp.icr.io/cp/ibm-ceph/ceph-9-rhel9
    version: "v9.9.1-27200"
  entitlementRef: ceph-entitlement
  cephadm:
    ansible:
      packageVersion: "5.0.3-1.el9cp"
    addressRef: ssh
    clusterSSH:
      user: bootwright
      keyRef: %[1]s-cephadm-ssh-key
    bootstrap:
      nodeRef: node-01
  networks:
    publicCIDRs: ["198.51.100.0/24"]
    clusterCIDRs: ["203.0.113.0/24"]
  security:
    fips:
      enabled: true
  topology:
    nodes:
%[2]s  services:
    - service_type: mon
      placement:
        hosts: [%[3]s]
    - service_type: mgr
      placement:
        hosts: [%[3]s]
%[4]s---
apiVersion: bootwright.io/v1alpha1
kind: CephPool
metadata:
  name: %[1]s-rbd
spec:
  clusterRef: %[1]s
  role: rbd
  replicated:
    size: 2
    minSize: 2
---
apiVersion: bootwright.io/v1alpha1
kind: Secret
metadata:
  name: %[1]s-cephadm-ssh-key
spec:
  type: sshKeyPair
  source:
    generated:
      keyType: rsa
      comment: bootwright-%[1]s-cephadm
`, name, nodes.String(), strings.Join(monitors, ", "), osds.String())
}

func grownTemplate(t *testing.T, clusters []int) desiredstate.Sources {
	t.Helper()
	base := corpusSources(t, "env-ha-shape")
	root := base.Roots[len(base.Roots)-1]
	grown := desiredstate.Sources{Files: slices.Clone(base.Files), Roots: base.Roots, SkippedSecrets: base.SkippedSecrets}
	address, selected := 100, []string{}
	for cluster, hosts := range clusters {
		number := cluster + 1
		mgrs := []string{}
		for host := 1; host <= min(hosts, 3); host++ {
			mgrs = append(mgrs, fmt.Sprintf("ceph-g%02d-%02d", number, host))
		}
		for host := 1; host <= hosts; host++ {
			path := filepath.Join(root, "grown", fmt.Sprintf("ceph-g%02d", number), fmt.Sprintf("machine-%02d.yaml", host))
			grown.Files = append(grown.Files, desiredstate.NewSourceFile(path, []byte(grownMachine(number, host, number*100+host, address, mgrs))))
			address++
		}
		path := filepath.Join(root, "grown", fmt.Sprintf("ceph-g%02d", number), "cluster.yaml")
		grown.Files = append(grown.Files, desiredstate.NewSourceFile(path, []byte(grownCluster(number, hosts))))
		selected = append(selected, fmt.Sprintf("    - ceph-g%02d\n", number))
	}
	environment := slices.IndexFunc(grown.Files, func(file desiredstate.SourceFile) bool { return file.Path() == filepath.Join(root, "environment.yaml") })
	if environment < 0 || !strings.HasSuffix(string(grown.Files[environment].Bytes()), "    - ceph-shape\n") {
		t.Fatal("the env-ha-shape input selects its storage clusters elsewhere")
	}
	grown.Files[environment] = desiredstate.NewSourceFile(grown.Files[environment].Path(), append(grown.Files[environment].Bytes(), strings.Join(selected, "")...))
	return grown
}

func clustersFor(extra int) []int {
	var clusters []int
	for extra > 0 {
		size := min(extra, grownClusterHosts)
		clusters, extra = append(clusters, size), extra-size
	}
	return clusters
}

func plannedBlocks(t *testing.T, clusters []int) (int, error) {
	t.Helper()
	state, _, err := compiledAcceptance(grownTemplate(t, clusters))
	if err != nil {
		t.Fatalf("the grown template %v does not compile: %+v", clusters, diagnostics.Of(err))
	}
	frozen, err := planOffline(t, state, "env-ha-grown")
	return len(frozen.Plan.Blocks), err
}

func hostsOf(clusters []int) int {
	hosts := templateCephHosts
	for _, size := range clusters {
		hosts += size
	}
	return hosts
}

func TestTheTemplateGrownToSixtyFourCephHostsPlans(t *testing.T) {
	t.Parallel()
	supported := clustersFor(64 - templateCephHosts)
	blocks, err := plannedBlocks(t, supported)
	if err != nil {
		t.Fatalf("the template grown to 64 managed physical Ceph hosts %v refuses: %+v", supported, diagnostics.Of(err))
	}
	margin := append(slices.Clone(supported), grownClusterHosts)
	marginBlocks, err := plannedBlocks(t, margin)
	if err != nil {
		t.Fatalf("one %d-host cluster beyond 64 hosts refuses: %+v", grownClusterHosts, diagnostics.Of(err))
	}
	clusters := margin
	for {
		clusters = append(clusters, grownClusterHosts)
		if _, err := plannedBlocks(t, clusters); err != nil {
			break
		}
		if hostsOf(clusters) > 150 {
			t.Fatal("the template grows past 150 Ceph hosts without a refusal")
		}
	}
	last := len(clusters) - 1
	var refused error
	for size := 3; size <= grownClusterHosts; size++ {
		clusters[last] = size
		if _, refused = plannedBlocks(t, clusters); refused != nil {
			break
		}
	}
	reported := diagnostics.Of(refused)
	if len(reported) != 1 || reported[0].Code != "records.plan-too-large" ||
		!strings.Contains(reported[0].Message, fmt.Sprintf("over its limit of %d; its largest families are Machine ", reconciliation.MaxBlocks)) {
		t.Fatalf("the template grown to %d hosts refuses %+v", hostsOf(clusters), reported)
	}
	if blocks != 402 || marginBlocks != 462 || hostsOf(clusters) != 111 {
		t.Fatalf("64 managed physical Ceph hosts plan %d blocks and %d hosts %d, and %d hosts refuse first, which ceph.md states as 402, 462 and 111: %s",
			blocks, hostsOf(margin), marginBlocks, hostsOf(clusters), reported[0].Message)
	}
}

func removalOfTheGrownTemplate(t *testing.T, hosts int) (reconciliation.Plan, lifecycle.PreviewedRemoval, float64) {
	t.Helper()
	state, _, err := compiledAcceptance(grownTemplate(t, clustersFor(hosts-templateCephHosts)))
	if err != nil {
		t.Fatalf("the template grown to %d hosts does not compile: %+v", hosts, diagnostics.Of(err))
	}
	frozen, err := planOffline(t, state, "env-ha-grown")
	if err != nil {
		t.Fatalf("the template grown to %d managed physical Ceph hosts refuses: %+v", hosts, diagnostics.Of(err))
	}
	resolver := buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{})
	before := reconciliation.Thaws()
	removal, err := lifecycle.RemovalPreview(t.Context(), resolver, frozen.Plan, nil)
	thaws := float64(reconciliation.Thaws()-before) / float64(len(frozen.Plan.Blocks))
	if err != nil {
		t.Fatalf("the removal of %d managed physical Ceph hosts in %d blocks refuses: %+v", hosts, len(frozen.Plan.Blocks), diagnostics.Of(err))
	}
	return frozen.Plan, removal, thaws
}

func TestTheLargestAdmittedTemplatePlansAndFitsItsRemovalInLinearReads(t *testing.T) {
	_, _, small := removalOfTheGrownTemplate(t, templateCephHosts+grownClusterHosts)
	applied, removal, largest := removalOfTheGrownTemplate(t, largestAdmittedHosts)
	if small > removalThawsPerBlock || largest > removalThawsPerBlock || math.Abs(small-largest) > removalThawsSpread {
		t.Fatalf("the removal reads frozen requests %.1f times per applied block at %d hosts and %.1f at %d, over %d or %.0f apart",
			small, templateCephHosts+grownClusterHosts, largest, largestAdmittedHosts, removalThawsPerBlock, removalThawsSpread)
	}
	gates := 0
	for _, block := range removal.Plan.Blocks {
		if reconciliation.IsStopGate(block.BlockDefinition) {
			gates++
		}
	}
	inverse, err := applied.Inverse()
	if err != nil {
		t.Fatal(diagnostics.Of(err))
	}
	if len(applied.Blocks) != 652 || len(removal.Plan.Blocks) != 664 || len(removal.Plan.Blocks)-gates != len(applied.Blocks) || gates > reconciliation.StopGateBound(inverse) {
		t.Fatalf("the largest admitted apply plans %d blocks and its removal %d with %d stop steps, of a bound of %d", len(applied.Blocks), len(removal.Plan.Blocks), gates, reconciliation.StopGateBound(inverse))
	}
	encoded, err := canonicaljson.Encode(removal.Plan, canonicaljson.Line)
	if err != nil || len(encoded)-1 >= operationstore.MaxPlanBytes {
		t.Fatalf("the removal of the largest admitted apply encodes in %d bytes (%v), past its limit of %d", len(encoded), err, operationstore.MaxPlanBytes)
	}
	reserved, err := canonicaljson.Encode(inverse, canonicaljson.Line)
	if err != nil {
		t.Fatal(err)
	}
	room := operationstore.RoomOf(operationstore.RemovalBlocks(inverse), len(reserved))
	if entries := operationstore.AdmissionEntries(removal.Plan); operationstore.RemovalOperations*(entries-1) > room.Entries-operationstore.ReservedEntries {
		t.Fatalf("each removal of the largest admitted apply needs %d entries, and its apply keeps %d for two", entries, room.Entries-operationstore.ReservedEntries)
	}
	registration := len(encoded) + operationstore.MaxOperationBytes + operationstore.MaxIndexBytes
	if needed := int64(operationstore.RemovalOperations) * (int64(registration) + int64(len(removal.Plan.Blocks))*operationstore.FirstPassBlockBytes); needed > room.Bytes {
		t.Fatalf("two removals of the largest admitted apply register and run their first passes in %d bytes, and its apply keeps %d", needed, room.Bytes)
	}
	t.Logf("the removal of %d applied blocks plans %d with %d stop steps and encodes in %d of %d bytes; %.1f and %.1f reads per applied block",
		len(applied.Blocks), len(removal.Plan.Blocks), gates, len(encoded), operationstore.MaxPlanBytes, small, largest)
}
