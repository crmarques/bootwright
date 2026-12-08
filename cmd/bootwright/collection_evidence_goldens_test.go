//go:build linux && amd64

package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/containercluster/agentinstall"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/infrastructureservices/managedservice"
	"github.com/crmarques/bootwright/internal/infrastructureservices/mirrorfill"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/substrate/baremetal"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

const collectionGoldens = "../../ansible/collections/ansible_collections/bootwright/core/tests/unit/goldens"

// collectionEvidenceGoldens are the collection goldens that carry evidence the
// plugins emit, each with the evidence shapes its records may hold. A
// protocol golden lists records as [record, final] pairs per case; a golden
// with an "evidence" member holds one.
func collectionEvidenceGoldens() map[string][]reflect.Type {
	return map[string][]reflect.Type{
		"protocol_records/artifact_server_protocol.json":                       {reflect.TypeFor[artifactserver.Evidence]()},
		"protocol_records/containercluster_install_protocol.json":              {reflect.TypeFor[agentinstall.InstallEvidence]()},
		"protocol_records/containercluster_media_protocol.json":                {reflect.TypeFor[agentinstall.MediaEvidence]()},
		"protocol_records/infra_service_protocol.json":                         {reflect.TypeFor[managedservice.Evidence]()},
		"protocol_records/infrastructureservices_mirror_files_protocol.json":   {reflect.TypeFor[mirrorfill.FilesEvidence]()},
		"protocol_records/infrastructureservices_mirror_images_protocol.json":  {reflect.TypeFor[mirrorfill.ImagesEvidence]()},
		"protocol_records/infrastructureservices_mirror_release_protocol.json": {reflect.TypeFor[mirrorfill.ReleaseEvidence]()},
		"protocol_records/machine_hardware_protocol.json":                      {reflect.TypeFor[hardware.Evidence]()},
		"protocol_records/machine_power_protocol.json":                         {reflect.TypeFor[power.Evidence](), reflect.TypeFor[power.ReadEvidence]()},
		"protocol_records/managedos_install_private_delivery.json":             {reflect.TypeFor[installation.Evidence]()},
		"protocol_records/managedos_install_protocol.json":                     {reflect.TypeFor[installation.Evidence]()},
		"protocol_records/managedos_tree_protocol.json":                        {reflect.TypeFor[installation.TreeEvidence]()},
		"protocol_records/substrate_host_protocol.json":                        {reflect.TypeFor[libvirt.HostEvidence]()},
		"protocol_records/substrate_libvirt_machine_protocol.json":             {reflect.TypeFor[libvirt.MachineEvidence]()},
		"protocol_records/substrate_physical_protocol.json":                    {reflect.TypeFor[baremetal.Evidence]()},
		"libvirt_host_tagged.json":                                             {reflect.TypeFor[libvirt.HostEvidence]()},
	}
}

// collectionEvidenceExclusions are the collection goldens that hold no
// evidence for a Go decoder to read, each with why.
func collectionEvidenceExclusions() map[string]string {
	requests := "requests the plugins read, which the Go request tests of its package freeze"
	return map[string]string{
		"canonical_json_records.json":               "protocol record lines, decoded by the adapterprotocol canonical vectors test",
		"ceph_readiness_cases.json":                 "inputs and verdicts of the readiness checks, which produce no evidence record",
		"ceph_request_goldens.json":                 requests,
		"ceph_signon_cookie_secrets.json":           "cookie secret values and verdicts, read by the ceph sign-on binding proof test",
		"cluster_objects_ownership.json":            "ownership vectors, decoded by the clusterobjects vectors test",
		"cluster_objects_vocabulary.json":           "the check vocabulary, decoded by the clusterobjects vocabulary test",
		"containercluster_wildcard_labels.json":     "a label table, read by the openshift endpoints test",
		"controller_tool_vocabulary.json":           "the tool vocabulary, written by the tooltable vocabulary test and read by the controller files test",
		"disk_identity_trees.json":                  "sysfs trees and verdicts, read by the disk identity corpus tests",
		"proxy_bypass_cases.json":                   "proxy bypass rules and targets, read by the infrastructureservices bypass test",
		"protocol_records/controller_protocol.json": "the controller stage's own evidence, which ansiblelocal reads through an unexported shape that no Go decoder of an implementation shares",
		"extra_vars/controller.json":                requests,
		"extra_vars/lifecycle.json":                 requests,
		"fdf-gateway.json":                          "cluster object checks, which carry no evidence record",
		"ingress_firewall_grants.json":              "firewall service listings, which carry no evidence record",
		"kubevirt_host_grants.json":                 "access grants, read by the kubevirt grants test",
		"kubevirt_host_request.json":                requests,
		"kubevirt_machine_request.json":             requests,
		"libvirt_addressless_nft.json":              "a request and the ruleset it renders",
		"libvirt_routing_ruleset.txt":               "a rendered ruleset",
		"libvirt_routing_unit.txt":                  "a rendered unit",
		"managedos_request_goldens.json":            requests,
		"physical_erase_boot_networks.json":         "typed boot-network facts and verdicts",
		"physical_erase_relaxation.json":            "declared and discovered disks and the relaxation verdicts",
		"ssh_crypto_policy_lines.json":              "policy lines and verdicts",
		"managed_unit_walks/artifact-plain.json":    "the commands a managed unit walk runs, which carry no evidence record",
		"managed_unit_walks/artifact-tls.json":      "the commands a managed unit walk runs, which carry no evidence record",
		"managed_unit_walks/dns.json":               "the commands a managed unit walk runs, which carry no evidence record",
		"managed_unit_walks/ntp.json":               "the commands a managed unit walk runs, which carry no evidence record",
		"managed_unit_walks/proxy.json":             "the commands a managed unit walk runs, which carry no evidence record",
		"managed_unit_walks/registry.json":          "the commands a managed unit walk runs, which carry no evidence record",
	}
}

// goldenEvidence lists every evidence member a collection golden holds: those
// of the records of a protocol golden's cases, or its own "evidence" member.
func goldenEvidence(t *testing.T, data []byte) []json.RawMessage {
	t.Helper()
	var found []json.RawMessage
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	var walk func(value any)
	walk = func(value any) {
		switch typed := value.(type) {
		case map[string]any:
			if evidence, ok := typed["evidence"]; ok && evidence != nil {
				encoded, err := json.Marshal(evidence)
				if err != nil {
					t.Fatal(err)
				}
				found = append(found, encoded)
				return
			}
			for _, member := range typed {
				walk(member)
			}
		case []any:
			for _, member := range typed {
				walk(member)
			}
		}
	}
	walk(document)
	return found
}

// readsStrictly is whether the production closed decoder reads evidence into
// one of shapes.
func readsStrictly(evidence json.RawMessage, shapes []reflect.Type) bool {
	return slices.ContainsFunc(shapes, func(shape reflect.Type) bool {
		return canonicaljson.DecodeClosed(evidence, reflect.New(shape).Interface()) == nil
	})
}

// TestEveryCollectionEvidenceGoldenDecodesStrictly holds every evidence record
// of the collection's goldens to the closed decoder of its implementation's
// evidence shape, and every other golden to a reviewed exclusion, so a plugin
// whose evidence Go would refuse on a real run fails here first.
func TestEveryCollectionEvidenceGoldenDecodesStrictly(t *testing.T) {
	decoded, excluded := collectionEvidenceGoldens(), collectionEvidenceExclusions()
	seen := map[string]bool{}
	err := filepath.WalkDir(collectionGoldens, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, _ := filepath.Rel(collectionGoldens, path)
		name = filepath.ToSlash(name)
		if strings.HasPrefix(name, "templates/") {
			return nil
		}
		seen[name] = true
		shapes, isDecoded := decoded[name]
		_, isExcluded := excluded[name]
		switch {
		case isDecoded && isExcluded:
			t.Errorf("%s is both decoded and excluded", name)
		case !isDecoded && !isExcluded:
			t.Errorf("%s is neither decoded nor excluded: decode its evidence in collectionEvidenceGoldens, or exclude it with its reason in collectionEvidenceExclusions", name)
		case isDecoded:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			records := goldenEvidence(t, data)
			if len(records) == 0 {
				t.Errorf("%s holds no evidence record: exclude it", name)
			}
			for index, record := range records {
				if !readsStrictly(record, shapes) {
					t.Errorf("%s: evidence record %d is refused by the closed decoder of %v: %s", name, index+1, shapes, record)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range []map[string]bool{boolSet(decoded), boolSet(excluded)} {
		for name := range listed {
			if !seen[name] {
				t.Errorf("%s is listed but is no collection golden: remove it", name)
			}
		}
	}
}

func boolSet[V any](values map[string]V) map[string]bool {
	set := map[string]bool{}
	for key := range values {
		set[key] = true
	}
	return set
}

// An evidence record with a member the shape does not declare is refused, so a
// plugin that emits a new member before Go reads it fails the golden decode.
func TestCollectionEvidenceDecoderRefusesAnExtraField(t *testing.T) {
	shapes := collectionEvidenceGoldens()["protocol_records/machine_hardware_protocol.json"]
	data, err := os.ReadFile(filepath.Join(collectionGoldens, "protocol_records/machine_hardware_protocol.json"))
	if err != nil {
		t.Fatal(err)
	}
	records := goldenEvidence(t, data)
	if len(records) == 0 || !readsStrictly(records[0], shapes) {
		t.Fatalf("the unplanted evidence record %s is refused", records)
	}
	var planted map[string]any
	if err := json.Unmarshal(records[0], &planted); err != nil {
		t.Fatal(err)
	}
	planted["extra"] = true
	encoded, err := json.Marshal(planted)
	if err != nil {
		t.Fatal(err)
	}
	if readsStrictly(encoded, shapes) {
		t.Fatalf("the evidence %s with an extra member was read", encoded)
	}
}
