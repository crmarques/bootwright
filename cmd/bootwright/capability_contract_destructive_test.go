//go:build linux && amd64

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/managedos/physicalerase"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// contractFirewallService is the one service the lab-rhel+firewall overlay
// freezes.
const contractFirewallService = "bootwright-lab-rhel-firewall-contract-ingress"

// contractFirewallPresence proves a host firewall realized: every frozen
// service written by this apply, its digest the one the request's content
// hashes to, admitted on an interface.
func contractFirewallPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := hostfirewall.DecodeFirewallRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	mark := hostfirewall.FirewallMark(request.Identity.Context, request.Identity.Block, execution.ApplyOperation)
	services := []any{}
	for _, service := range request.Services {
		sum := sha256.Sum256([]byte(hostfirewall.FirewallServiceContent(service, mark)))
		services = append(services, map[string]any{"name": service.Name, "state": "owned", "digest": hex.EncodeToString(sum[:]), "covered": true,
			"memberships": []any{map[string]any{"interface": "eth0", "zone": "public"}}})
	}
	result := map[string]any{"postcondition": true, "ready": true, "absent": false, "services": services, "version": hostfirewall.FirewallEvidenceVersion}
	if request.Preparation {
		result["packages"] = []hostfirewall.FirewallPackageEvidence{
			{Name: "firewalld", Version: "0:1.2.3-1.noarch", Signer: "abcdef0123456789"},
			{Name: "nftables", Version: "1:2.3.4-2.x86_64", Signer: "abcdef0123456789"},
		}
	}
	if len(request.Restrictions) != 0 {
		restrictions := make([]any, 0, len(request.Restrictions))
		for _, restriction := range request.Restrictions {
			restrictions = append(restrictions, map[string]any{"name": restriction.Name, "state": "ready"})
		}
		result["restrictions"] = restrictions
	}
	return result
}

// contractFirewallSetup gives a firewall removal the removal receipt port a
// destroy hands it.
func contractFirewallSetup(_ *testing.T, _ contractExample, execution *lifecycle.Execution) {
	execution.PrepareRemoval = func(context.Context, json.RawMessage) error { return nil }
}

// contractHostKey is the guest host key an installation's evidence captured: a
// valid ed25519 key of a fixed seed.
func contractHostKey(t *testing.T) string {
	t.Helper()
	key, err := ssh.NewPublicKey(ed25519.NewKeyFromSeed([]byte(strings.Repeat("k", ed25519.SeedSize))).Public())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// contractBareMetalUUID is the system UUID a physical machine's proof pins.
const contractBareMetalUUID = "4c4c4544-0000-1000-8000-000000000001"

// contractErasePresence is what an erase's apply records: the verified policy,
// prepared, with nothing erased yet.
func contractErasePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	if _, err := physicalerase.DecodeEraseRequest(execution.Block.Request); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"version": physicalerase.EraseImplementation, "prepared": true, "removed": false}
}

// contractEraseAbsence is the receipt of a complete erase of every frozen
// target under this removal's first attempt, bound to the claim UUID.
func contractEraseAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := physicalerase.DecodeEraseRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	macs := []string{}
	for _, nic := range request.Source.Target.Hardware.Interfaces {
		macs = append(macs, strings.ToLower(nic.MACAddress))
	}
	slices.Sort(macs)
	targets := []physicalerase.EraseCoverage{}
	for _, target := range request.Targets {
		covered := physicalerase.EraseCoverageBytes(target)
		targets = append(targets, physicalerase.EraseCoverage{EraseTarget: target, Written: covered, Verified: covered})
	}
	return map[string]any{"receipt": physicalerase.EraseReceipt{Version: physicalerase.EraseImplementation, State: "complete",
		OriginalAttempt: execution.Operation + "/" + execution.Block.ID + "/1", Request: execution.Block.RequestDigest, UUID: contractBareMetalUUID, MACs: macs, Targets: targets}}
}

// contractEraseSetup hands an erase removal the original installation record
// of its Machine and the removal receipt port.
func contractEraseSetup(t *testing.T, example contractExample, execution *lifecycle.Execution) {
	t.Helper()
	for _, block := range example.plan.Blocks {
		if block.Kind == installation.Kind && block.Implementation == installation.Implementation && block.Object == execution.Block.Object {
			execution.OriginalRemovalDependents = []lifecycle.BlockEvidence{newContractSeed(example).fixture(t, block)}
		}
	}
	if len(execution.OriginalRemovalDependents) == 0 {
		t.Fatalf("%s has no installation block in its plan", execution.Block.ID)
	}
	execution.PrepareRemoval = func(context.Context, json.RawMessage) error { return nil }
	execution.Continuation = "bootwright destroy --context " + execution.Context
}

// contractDiscoveryBinding is the attempt binding a discovery's first apply
// prepared, rebuilt from the execution the way the capability reads it back.
func contractDiscoveryBinding(t *testing.T, execution lifecycle.Execution) diskselection.Binding {
	t.Helper()
	request, err := diskdiscovery.DecodeDiscoveryRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	macs := []string{}
	for _, nic := range request.Interfaces {
		macs = append(macs, strings.ToLower(nic.MACAddress))
	}
	slices.Sort(macs)
	return diskselection.Binding{Attempt: "attempt-000001", Context: execution.Context, Incarnation: execution.Incarnation, Machine: request.Identity.Object, MACs: macs,
		MediaSHA256: request.BootMedia.SHA256, Nonce: strings.Repeat("e", 64), Operation: execution.ApplyOperation, RequestDigest: execution.Block.RequestDigest,
		ToolDigest: diskdiscovery.DiscoveryContentDigest(), UUID: contractBareMetalUUID}
}

// contractDiscoveryPresence is a completed, cleaned-up inventory of one disk
// under the attempt binding the apply prepared.
func contractDiscoveryPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := diskdiscovery.DecodeDiscoveryRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	unsorted, err := json.Marshal(diskselection.Report{Binding: contractDiscoveryBinding(t, execution), Source: diskselection.SourceLinux, Version: diskselection.Version,
		Disks: []diskselection.Disk{{DiskIdentity: diskselection.DiskIdentity{SerialNumber: "CONTRACT-DISK-1", SizeBytes: 1 << 40, WWN: "0x5000000000000001"}, Model: "Contract", Transport: "nvme", Fixed: true, Writable: true, Whole: true}}})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(unsorted, &object); err != nil {
		t.Fatal(err)
	}
	report, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	evidence := map[string]any{"cleaned": true, "completed": true, "report": json.RawMessage(report), "version": diskdiscovery.DiscoveryImplementation}
	if request.Agent != nil {
		evidence["bootStartedAt"] = 1
	}
	return evidence
}

// contractDiscoverySetup names the context and incarnation a discovery binds
// and hands its apply the attempt preparation an earlier attempt recorded.
func contractDiscoverySetup(t *testing.T, _ contractExample, execution *lifecycle.Execution) {
	t.Helper()
	execution.Context, execution.Incarnation = "contract-discovery", "incarnation-1"
	raw, err := json.Marshal(contractDiscoveryBinding(t, *execution))
	if err != nil {
		t.Fatal(err)
	}
	execution.ApplyPreparations = []json.RawMessage{raw}
}

// contractCephHostEvidence is the evidence of a Ceph host preparation as a
// map, which a test lays fields over.
func contractCephHostEvidence(t *testing.T, evidence ceph.HostEvidence) map[string]any {
	t.Helper()
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "request")
	return fields
}

// contractCephHostBase is what identifies a host preparation: the host, the
// original apply's owner and FSID, and the image its dependency proved.
func contractCephHostBase(t *testing.T, execution lifecycle.Execution) (ceph.HostRequest, ceph.HostEvidence) {
	t.Helper()
	request, err := ceph.DecodeHostRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	image, err := ceph.ProvedImage(execution.ApplyProved, request.Cluster.Cluster, request.Cluster.Image)
	if err != nil {
		t.Fatalf("%s: its image proof: %v", execution.Block.ID, contractWhy(err))
	}
	return request, ceph.HostEvidence{Version: ceph.HostEvidenceVersion, Host: request.Host, Owner: execution.ApplyOperation,
		FSID: ceph.FSIDFor(execution.ApplyOperation, request.Cluster.Cluster), Image: image, Devices: []ceph.HostDevice{}}
}

// contractCephHostPresence is a prepared host: its runtime proved, its route
// verified, and every frozen device bound to its identity.
func contractCephHostPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, evidence := contractCephHostBase(t, execution)
	for _, host := range request.Cluster.Hosts {
		if host.Name != request.Host {
			continue
		}
		for index, device := range host.Devices {
			bound := ceph.HostDevice{Path: device.Path, Serial: device.Serial}
			if host.Physical {
				bound.SizeBytes, bound.WWN, bound.KernelPath = device.SizeBytes, device.WWN, "/dev/sd"+string(rune('a'+index))
				if bound.Serial == "" {
					bound.Serial, bound.SizeBytes = contractObservedDisk(t, execution, host.Machine, device.WWN)
				}
				if device.WWN == "" {
					bound.Alias = "/dev/disk/by-id/contract-" + device.Serial
				}
			}
			bound.DeviceID = "contract-" + bound.Serial
			evidence.Devices = append(evidence.Devices, bound)
		}
	}
	evidence.Ready, evidence.Route, evidence.ImageID, evidence.UID, evidence.GID, evidence.Label = true, true, strings.Repeat("1", 64), 167, 167, ceph.SharedLabel
	evidence.PolicySHA256, evidence.CephadmSHA256, evidence.PlanDigest = strings.Repeat("2", 64), strings.Repeat("3", 64), strings.Repeat("4", 64)
	return contractCephHostEvidence(t, evidence)
}

// contractCephHostAbsence is a released host: nothing of the preparation left,
// marked removed.
func contractCephHostAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	_, evidence := contractCephHostBase(t, execution)
	evidence.Removed = true
	return contractCephHostEvidence(t, evidence)
}

// contractCephHostNoEffect is a host nothing was prepared on.
func contractCephHostNoEffect(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	_, evidence := contractCephHostBase(t, execution)
	return contractCephHostEvidence(t, evidence)
}

// contractDifferingPaths lists the dotted JSON paths at which two frozen
// requests differ, so a request completed from evidence names exactly the
// fields it completes.
func contractDifferingPaths(t *testing.T, frozen, sent []byte) []string {
	t.Helper()
	var left, right any
	if err := json.Unmarshal(frozen, &left); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(sent, &right); err != nil {
		return []string{"(not JSON)"}
	}
	var paths []string
	var walk func(path string, x, y any)
	walk = func(path string, x, y any) {
		xo, xok := x.(map[string]any)
		yo, yok := y.(map[string]any)
		if !xok || !yok {
			if !reflect.DeepEqual(x, y) {
				paths = append(paths, path)
			}
			return
		}
		for key := range xo {
			walk(path+"."+key, xo[key], yo[key])
		}
		for key := range yo {
			if _, present := xo[key]; !present {
				paths = append(paths, path+"."+key)
			}
		}
	}
	walk("", left, right)
	slices.Sort(paths)
	return paths
}

// contractRetirementPresence is the policy record a retirement's apply writes
// and its dependency chain proves: prepared, nothing retired, no receipt.
func contractRetirementPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := ceph.DecodePhysicalRetirementRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"cluster": request.Cluster, "fsid": ceph.FSIDFor(execution.ApplyOperation, request.Cluster), "owner": execution.ApplyOperation,
		"prepared": true, "receipts": []any{}, "retired": false, "version": ceph.PhysicalRetirementImplementation}
}

// contractCephHostCompleted holds the values a Ceph host completes its frozen
// request with to the original apply: its operation, the cluster identity that
// operation derives and the image its resolution proof names.
func contractCephHostCompleted(t *testing.T, execution lifecycle.Execution, canonical []byte) []string {
	t.Helper()
	frozen, err := ceph.DecodeHostRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := ceph.DecodeHostRequest(canonical)
	if err != nil {
		return []string{"crossed a request that does not decode: " + err.Error()}
	}
	var problems []string
	if sent.Cluster.Owner != execution.ApplyOperation {
		problems = append(problems, "completed the owner as "+sent.Cluster.Owner+", not the original apply")
	}
	if want := ceph.FSIDFor(execution.ApplyOperation, frozen.Cluster.Cluster); sent.Cluster.FSID != want {
		problems = append(problems, "completed the fsid as "+sent.Cluster.FSID+", not "+want)
	}
	want, err := ceph.ProvedImage(execution.ApplyProved, frozen.Cluster.Cluster, frozen.Cluster.Image)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Cluster.Image != want {
		problems = append(problems, "completed the image as "+sent.Cluster.Image+", not the proved "+want)
	}
	return problems
}

// contractRemovalPair is the original apply of a block and the removal that
// took it back, as a destroy of the retirement is handed them: each carries
// the evidence its own row's fixtures give.
func contractRemovalPair(t *testing.T, example contractExample, seed contractSeed, block reconciliation.Block) lifecycle.RemovalEvidence {
	t.Helper()
	row, found := seed.rows[contractIdentity(lifecycle.CapabilityBinding{Kind: block.Kind, Implementation: block.Implementation})]
	if !found {
		t.Fatalf("%s has no row to give its removal evidence", block.ID)
	}
	execution := contractExecutionOf(t, row, example, block, seed)
	record := lifecycle.BlockEvidence{Operation: contractApplyOperation, Block: block, Kind: block.Kind, Object: block.Object, Implementation: block.Implementation,
		Verb: reconciliation.Apply, State: reconciliation.BlockDone, Attempts: 1, Evidence: contractPresence(t, row, execution, block.RequestDigest)}
	removed := record
	removed.Verb, removed.Evidence = reconciliation.Destroy, contractAbsence(t, row, execution, block.RequestDigest)
	return lifecycle.RemovalEvidence{Applied: record, Removed: removed}
}

// contractRetirementSetup hands a physical retirement's removal what the
// removal of its hosts left: each Ceph host's original disk binding and each
// Machine's complete erase receipt.
func contractRetirementSetup(t *testing.T, example contractExample, execution *lifecycle.Execution) {
	t.Helper()
	seed := newContractSeed(example)
	execution.RemovalProved = nil
	for _, block := range example.plan.Blocks {
		if block.Kind == string(api.CephCluster) && block.Implementation == ceph.HostImplementation || block.Implementation == physicalerase.EraseImplementation {
			execution.RemovalProved = append(execution.RemovalProved, contractRemovalPair(t, example, seed, block))
		}
	}
	if len(execution.RemovalProved) == 0 {
		t.Fatalf("%s: the example plans no host or erase block for the retirement to read", execution.Block.ID)
	}
}

// contractObservedDisk is the serial number and capacity a physical host's
// preparation read off a disk its policy names only by WWN: the ones the
// retirement policy its dependency proved declares for that disk's erase.
func contractObservedDisk(t *testing.T, execution lifecycle.Execution, machine, wwn string) (string, int64) {
	t.Helper()
	for _, proof := range execution.ApplyProved {
		if proof.Implementation != ceph.PhysicalRetirementImplementation {
			continue
		}
		policy, err := ceph.DecodePhysicalRetirementRequest(proof.Block.Request)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range policy.Hosts {
			for _, target := range host.EraseTargets {
				if host.Machine == machine && target.WWN == wwn {
					return target.Serial, target.SizeBytes
				}
			}
		}
	}
	t.Fatalf("%s: no retirement policy declares the disk %s of %s", execution.Block.ID, wwn, machine)
	return "", 0
}
