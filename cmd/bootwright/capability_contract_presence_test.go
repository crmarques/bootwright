//go:build linux && amd64

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/adapterprotocol"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/ceph"
	"github.com/crmarques/bootwright/internal/substrate/kubevirt"
	"github.com/crmarques/bootwright/internal/substrate/vsphere"
)

// contractCephService is the part of a frozen native service document a Ceph
// core proof reads: its name and the hosts it places daemons on.
type contractCephService struct {
	Placement struct {
		Count *int64   `json:"count"`
		Hosts []string `json:"hosts"`
	} `json:"placement"`
	ServiceID   string `json:"service_id"`
	ServiceType string `json:"service_type"`
	Spec        struct {
		DataDevices *struct {
			Paths []json.RawMessage `json:"paths"`
		} `json:"data_devices"`
	} `json:"spec"`
}

func (s contractCephService) name() string {
	if s.ServiceID == "" {
		return s.ServiceType
	}
	return s.ServiceType + "." + s.ServiceID
}

// placed is the hosts the service runs its daemons on: as many of its placement
// hosts as its count names, or all of them.
func (s contractCephService) placed() []string {
	hosts := s.Placement.Hosts
	if s.Placement.Count != nil && int(*s.Placement.Count) < len(hosts) {
		hosts = hosts[:*s.Placement.Count]
	}
	return hosts
}

func contractCephServices(t *testing.T, raws []json.RawMessage) []contractCephService {
	t.Helper()
	services := []contractCephService{}
	for _, raw := range raws {
		var service contractCephService
		if err := json.Unmarshal(raw, &service); err != nil {
			t.Fatal(err)
		}
		services = append(services, service)
	}
	return services
}

// contractCephCore is the request a Ceph core execution crosses: its frozen
// request with the owner and FSID of the original apply, as every operation
// completes it.
func contractCephCore(t *testing.T, execution lifecycle.Execution) ceph.Request {
	t.Helper()
	request, err := ceph.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	request.Owner, request.FSID = execution.ApplyOperation, ceph.FSIDFor(execution.ApplyOperation, request.Cluster)
	return request
}

// contractCephCoreBase is what every Ceph core proof of this request carries
// whatever it proves: the request's action, the original apply's owner and
// FSID, every host of the frozen scope, and readiness lists that name nothing.
func contractCephCoreBase(request ceph.Request) ceph.Evidence {
	hosts := []string{}
	for _, host := range request.Hosts {
		hosts = append(hosts, host.Name)
	}
	return ceph.Evidence{
		Version: ceph.EvidenceVersion, Action: request.Action, Owner: request.Owner, FSID: request.FSID, Owned: true, Hosts: hosts,
		Monitors: []string{}, MGRStandbys: []string{}, MonAddrs: []ceph.MonitorAddress{}, OSDs: []ceph.OSDEvidence{}, Daemons: []ceph.UnitDaemon{},
		Readiness: ceph.ReadinessEvidence{Checks: []string{}, Scoped: []string{}, Pools: []string{}, Filesystems: []string{}},
	}
}

// contractCephCorePresence proves a Ceph core block realized, whatever its
// action: the cluster healthy with every frozen monitor, manager and data
// device, its placement groups clean, and the resource, client, daemons and
// endpoint the action creates, each named as the strict decoder of
// specs/ceph.md's core evidence requires.
func contractCephCorePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	return contractCephCoreFields(t, contractCephCoreReady(t, execution, contractCephCore(t, execution)))
}

// contractCephCoreReady is the core evidence that proves the request it is
// handed realized, which a sign-on's unit request shares.
func contractCephCoreReady(t *testing.T, execution lifecycle.Execution, request ceph.Request) ceph.Evidence {
	t.Helper()
	evidence := contractCephCoreBase(request)
	evidence.Exists, evidence.Ready, evidence.Health, evidence.Incarnation = true, true, "HEALTH_OK", "2026-01-01T00:00:00.000000Z"
	evidence.Readiness.PGs = ceph.PGEvidence{Total: 32, Clean: 32}
	for _, service := range contractCephServices(t, request.Services) {
		switch service.ServiceType {
		case "mon":
			evidence.Monitors = append(evidence.Monitors, service.placed()...)
		case "mgr":
			placed := service.placed()
			evidence.MGRActive, evidence.MGRStandbys = placed[0], append([]string{}, placed[1:]...)
		case "osd":
			if service.Spec.DataDevices == nil {
				continue
			}
			for _, host := range service.Placement.Hosts {
				for _, raw := range service.Spec.DataDevices.Paths {
					var path struct {
						Path string `json:"path"`
					}
					if json.Unmarshal(raw, &path.Path) != nil {
						if err := json.Unmarshal(raw, &path); err != nil {
							t.Fatal(err)
						}
					}
					id := len(evidence.OSDs)
					evidence.OSDs = append(evidence.OSDs, ceph.OSDEvidence{Host: host, Path: path.Path, ID: id, UUID: "osd-" + strconv.Itoa(id)})
				}
			}
		}
	}
	var documents []json.RawMessage
	switch {
	case request.Gateway != nil:
		documents = request.Gateway.Documents
	case request.Service != nil:
		documents = request.Service.Documents
	}
	for _, document := range contractCephServices(t, documents) {
		host := document.Placement.Hosts[0]
		evidence.Daemons = append(evidence.Daemons, ceph.UnitDaemon{Host: host, Name: document.name() + "." + host + ".contract", Service: document.name()})
	}
	switch request.Action {
	case "cluster":
		evidence.Readiness.License = "accepted"
		evidence.Dashboard = ceph.DashboardEvidence{URL: "https://" + evidence.Hosts[0] + ":" + ceph.DashboardPort + "/", CertificateSHA256: strings.Repeat("d", 64), Reachable: true}
		for index, host := range evidence.Hosts {
			evidence.MonAddrs = append(evidence.MonAddrs, ceph.MonitorAddress{Host: host, Address: "192.0.2." + strconv.Itoa(index+1)})
		}
		if request.Stretch != nil {
			evidence.Stretch = &ceph.StretchEvidence{Stage: "verified", Enabled: true}
		}
	case "service":
		switch request.Service.Type {
		case ceph.SignOnUnitType:
			evidence.SSO, evidence.Endpoint = "oauth2", ceph.EndpointEvidence{CertificateSHA256: request.Service.SignOn.CertificateSHA256, Reachable: true}
		case "mgmt-gateway":
			evidence.Endpoint = ceph.EndpointEvidence{CertificateSHA256: contractCephGatewayCertificate(t, execution, request), Reachable: true}
		}
	case "policy", "pool", "filesystem":
		evidence.Resource = ceph.ResourceEvidence{ID: "7"}
	case "rbd":
		evidence.Resource = ceph.ResourceEvidence{ID: "a7"}
	case "client":
		evidence.Client = "client." + request.Client.Name
	case "subvolume":
		group := request.Subvolume.Group
		if group == "" {
			group = "_nogroup"
		}
		evidence.Resource = ceph.ResourceEvidence{ID: contractCephUUID, Path: "/volumes/" + group + "/" + request.Subvolume.Name + "/" + contractCephUUID}
	case "nvmeof":
		evidence.Resource = ceph.ResourceEvidence{ID: contractNVMeoFSerial(request)}
	case "nfs-export":
		evidence.Resource = ceph.ResourceEvidence{ID: "7", Path: request.NFSExport.Native.Pseudo}
	case "object-user":
		evidence.Resource = ceph.ResourceEvidence{ID: request.ObjectUser.Name}
	case "object-bucket":
		evidence.Resource = ceph.ResourceEvidence{ID: request.ObjectBucket.Name}
	case "gateway":
		evidence.Resource, evidence.Endpoint = ceph.ResourceEvidence{ID: contractCephUUID, Path: request.Gateway.Endpoint}, ceph.EndpointEvidence{Reachable: true}
		if len(request.Gateway.Bindings) != 0 {
			evidence.Endpoint.CertificateSHA256 = strings.Repeat("e", 64)
		}
	}
	return evidence
}

// contractCephCoreAbsence is a Ceph core block removed: nothing of it exists,
// in a cluster whose every frozen host still answers.
func contractCephCoreAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	evidence := contractCephCoreBase(contractCephCore(t, execution))
	evidence.Removed = true
	return contractCephCoreFields(t, evidence)
}

// contractCephCoreCompleted holds the values a Ceph core block completes its
// frozen request with to the original apply: its operation, the FSID that
// operation derives, and the images and subvolume paths its dependencies'
// proofs name.
func contractCephCoreCompleted(t *testing.T, execution lifecycle.Execution, canonical []byte) []string {
	t.Helper()
	frozen := contractCephCore(t, execution)
	sent, err := ceph.DecodeRequest(canonical)
	if err != nil {
		return []string{"crossed a request that does not decode: " + err.Error()}
	}
	var problems []string
	if sent.Owner != frozen.Owner || sent.FSID != frozen.FSID {
		problems = append(problems, "completed the owner and fsid as "+sent.Owner+" and "+sent.FSID+", not the original apply's")
	}
	image, err := ceph.ProvedImage(execution.ApplyProved, frozen.Cluster, frozen.Image)
	if err != nil {
		t.Fatal(err)
	}
	if sent.Image != image {
		problems = append(problems, "completed the image as "+sent.Image+", not the proved "+image)
	}
	auxiliary, err := ceph.ProvedAuxiliaryImages(execution.ApplyProved, frozen.Cluster, frozen.Auxiliary)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sent.Auxiliary, auxiliary) {
		problems = append(problems, fmt.Sprintf("completed the auxiliary images as %v, not the proved %v", sent.Auxiliary, auxiliary))
	}
	if frozen.NFSExport != nil && frozen.NFSExport.Subvolume != "" {
		if path, _, _, err := ceph.ProvedSubvolume(execution.ApplyProved, frozen.NFSExport.Subvolume); err != nil || sent.NFSExport.SubvolumePath != path {
			problems = append(problems, "completed the export's subvolume path as "+sent.NFSExport.SubvolumePath+", not the proved "+path)
		}
	}
	if frozen.Client != nil && frozen.Client.Subvolume != "" {
		if path, _, _, err := ceph.ProvedSubvolume(execution.ApplyProved, frozen.Client.Subvolume); err != nil || sent.Client.SubvolumePath != path {
			problems = append(problems, "completed the client's subvolume path as "+sent.Client.SubvolumePath+", not the proved "+path)
		}
	}
	return problems
}

// contractCephUUID is the zone and subvolume identifier a Ceph core proof names.
const contractCephUUID = "0b8c6f2e-3c1d-4a5e-9f70-1a2b3c4d5e6f"

// contractNVMeoFSerial is the serial a subsystem's proof names, which
// specs/ceph-resources.md derives from the original apply's owner and FSID and
// the subsystem's name and NQN.
func contractNVMeoFSerial(request ceph.Request) string {
	data, _ := json.Marshal(map[string]string{"owner": request.Owner, "fsid": request.FSID, "name": request.NVMeOF.Name, "nqn": request.NVMeOF.NQN})
	sum := sha256.Sum256(data)
	return "bw" + hex.EncodeToString(sum[:])[:18]
}

// contractCephGatewayCertificate is the SHA-256 of the leaf certificate the
// management gateway serves, from the material the attempt binds.
func contractCephGatewayCertificate(t *testing.T, execution lifecycle.Execution, request ceph.Request) string {
	t.Helper()
	for _, binding := range request.Service.Bindings {
		if binding.ServiceRef != "mgmt-gateway" || binding.Path != "/spec/ssl_cert" {
			continue
		}
		certificate, _ := execution.Material[binding.SecretRef].Part(secrets.CertificatePart)
		block, _ := pem.Decode(certificate)
		if block == nil {
			t.Fatalf("%s binds no certificate under %s", execution.Block.ID, binding.SecretRef)
		}
		sum := sha256.Sum256(block.Bytes)
		return hex.EncodeToString(sum[:])
	}
	return strings.Repeat("f", 64)
}

func contractCephCoreFields(t *testing.T, evidence ceph.Evidence) map[string]any {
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

// contractCephCoreProduced is what a Ceph core run leaves under each output
// its request declares, in the form specs/ceph.md has the adapter publish it.
func contractCephCoreProduced(t *testing.T, execution lifecycle.Execution, output string) secrets.Material {
	t.Helper()
	request := contractCephCore(t, execution)
	var value []byte
	switch output {
	case ceph.DashboardOutput:
		value = []byte(strings.Repeat("Ab0", 11)[:32])
	case ceph.ClientOutput:
		value, _ = json.Marshal([]map[string]any{{"caps": request.Client.Caps, "entity": "client." + request.Client.Name, "key": base64.StdEncoding.EncodeToString([]byte("contract-key"))}})
	case ceph.ObjectUserOutput:
		value, _ = json.Marshal(map[string]string{"accessKey": "CONTRACTACCESS", "secretKey": "contract-secret", "uid": request.ObjectUser.Name})
	case ceph.MonitoringOutput:
		logins := map[string]map[string]string{}
		for _, service := range request.Service.Monitoring {
			if service == "alertmanager" || service == "prometheus" {
				logins[service] = map[string]string{"password": "contract-password", "user": service}
			}
		}
		value, _ = json.Marshal(logins)
	default:
		value = []byte("left by " + output)
	}
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: value})
}

// contractRetiredWithHosts hands an execution what the engine hands every
// removal of a whole example: the blocks retired with the hosts the same
// destroy removes (specs/ceph.md, Removal and concurrency).
func contractRetiredWithHosts(_ *testing.T, _ contractExample, execution *lifecycle.Execution) {
	execution.RetiredWithHosts = true
}

// contractCephHostsSurvive is the stop a Ceph step that only retires with its
// hosts refuses its removal with when the destroy keeps them (specs/ceph.md,
// Removal and concurrency).
const contractCephHostsSurvive = "ceph.hosts-survive"

// contractCephRetired is why a Ceph step retired with its hosts answers its
// removal from the frozen block and its dependencies' evidence alone.
var contractCephRetired = map[string]string{
	"destroy":         "specs/ceph.md, Removal and concurrency: a step whose hosts the same destroy removes is retired with them, recorded with no native call",
	"observe-removal": "specs/ceph.md, Removal and concurrency: the retirement's observation reads the same record its removal writes",
}

// contractReplicationPresence proves an RBD replication realized: both
// clusters of the original apply and every frozen image synchronized under
// its global and per-cluster identities.
func contractReplicationPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	evidence := contractReplicationBase(t, execution)
	evidence.Owned, evidence.Exists, evidence.Ready = true, true, true
	for index := range evidence.Images {
		evidence.Images[index].GlobalID, evidence.Images[index].PrimaryID, evidence.Images[index].SecondaryID, evidence.Images[index].Synced = contractCephUUID, "a"+strconv.Itoa(index+1), "b"+strconv.Itoa(index+1), true
	}
	return contractFieldsOf(t, evidence)
}

// contractReplicationAbsence is a replication nothing of which exists.
func contractReplicationAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	return contractFieldsOf(t, contractReplicationBase(t, execution))
}

func contractReplicationBase(t *testing.T, execution lifecycle.Execution) ceph.ReplicationEvidence {
	t.Helper()
	request, err := ceph.DecodeReplicationRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := ceph.ReplicationEvidence{Version: ceph.ReplicationEvidenceVersion, Owner: execution.ApplyOperation, Object: request.Object,
		PrimaryFSID: ceph.FSIDFor(execution.ApplyOperation, request.Primary.Cluster), SecondaryFSID: ceph.FSIDFor(execution.ApplyOperation, request.Secondary.Cluster),
		Images: []ceph.ReplicatedImageEvidence{}}
	for _, image := range request.Images {
		evidence.Images = append(evidence.Images, ceph.ReplicatedImageEvidence{Name: image.Name})
	}
	return evidence
}

// contractSMBPresence proves an SMB resource realized in the cluster of the
// original apply: the resource cephadm names and, for a share, a daemon of
// its service on one of its hosts.
func contractSMBPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, evidence := contractSMBBase(t, execution)
	evidence.Exists, evidence.Owned, evidence.Ready = true, true, true
	switch request.ResourceType {
	case api.SMBShare:
		evidence.Resource = request.ResourceType + "." + strings.TrimPrefix(request.Service.Name, "smb.") + "." + request.ID
		evidence.Daemons = []ceph.SMBDaemon{{Host: request.Service.Hosts[0], Name: request.Service.Name + "." + request.Service.Hosts[0] + ".contract", Service: request.Service.Name}}
	default:
		evidence.Resource = request.ResourceType + "." + request.ID
	}
	return contractFieldsOf(t, evidence)
}

// contractSMBAbsence is an SMB resource removed.
func contractSMBAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	_, evidence := contractSMBBase(t, execution)
	evidence.Owned, evidence.Removed = true, true
	return contractFieldsOf(t, evidence)
}

func contractSMBBase(t *testing.T, execution lifecycle.Execution) (ceph.SMBRequest, ceph.SMBEvidence) {
	t.Helper()
	request, err := ceph.DecodeSMBRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return request, ceph.SMBEvidence{Version: ceph.SMBEvidenceVersion, Owner: execution.ApplyOperation, FSID: ceph.FSIDFor(execution.ApplyOperation, request.Cluster), Daemons: []ceph.SMBDaemon{}}
}

// contractSignOnUnit is the service unit request a sign-on crosses, completed
// as the sign-on completes it from its cluster's creation proof and its
// management gateway's apply proof (specs/ceph-resources.md, CephSignOn).
func contractSignOnUnit(t *testing.T, execution lifecycle.Execution) ceph.Request {
	t.Helper()
	request, err := ceph.DecodeSignOnRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	var unit ceph.Request
	certificate := ""
	for _, proof := range execution.ApplyProved {
		if proof.Implementation != ceph.Implementation {
			continue
		}
		switch proof.Block.ID {
		case ceph.ClusterBlockID(request.Cluster):
			if unit, err = ceph.DecodeRequest(proof.Block.Request); err != nil {
				t.Fatal(err)
			}
		case ceph.GatewayBlock(request.Cluster):
			var gateway ceph.Evidence
			if err := json.Unmarshal(proof.Evidence, &gateway); err != nil {
				t.Fatal(err)
			}
			certificate = gateway.Endpoint.CertificateSHA256
		}
	}
	if unit.Cluster == "" || certificate == "" {
		t.Fatalf("%s: its cluster and management gateway proofs are not among its dependencies' evidence", execution.Block.ID)
	}
	unit.Action, unit.Owner, unit.FSID = "service", execution.ApplyOperation, ceph.FSIDFor(execution.ApplyOperation, request.Cluster)
	unit.Service = &ceph.ServiceUnit{Bindings: request.Bindings, Documents: []json.RawMessage{request.Document}, Type: ceph.SignOnUnitType,
		SignOn: &ceph.SignOnTarget{CertificateSHA256: certificate, Count: request.Gateway.Count, Endpoint: request.Gateway.Endpoint, Grafana: request.Gateway.Grafana,
			Hosts: request.Gateway.Hosts, Port: request.Gateway.Port, VirtualIP: request.Gateway.VirtualIP}}
	return unit
}

// contractSignOnPresence proves a sign-on enforced: its oauth2-proxy unit
// running in the cluster of the original apply and answering on the
// certificate its management gateway proof reports.
func contractSignOnPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	return contractCephCoreFields(t, contractCephCoreReady(t, execution, contractSignOnUnit(t, execution)))
}

// contractSignOnAbsence is a sign-on unit nothing of which exists.
func contractSignOnAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	evidence := contractCephCoreBase(contractSignOnUnit(t, execution))
	evidence.Removed = true
	return contractCephCoreFields(t, evidence)
}

// contractConsumerPresence proves a consumer's export complete: the frozen
// principals under the original apply's prefix, every external detail entry,
// and the frozen leader's address.
func contractConsumerPresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, err := ceph.DecodeConsumerRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	owner := execution.ApplyOperation
	prefix := ceph.ConsumerPrincipalPrefix(owner, request.Name)
	principals := map[string]map[string]string{}
	for suffix, caps := range request.Principals {
		principals["client."+prefix+"-"+suffix] = caps
	}
	entries := map[string]string{}
	for _, entry := range contractConsumerDetails(request, owner, secrets.Material{}) {
		entries[entry.Name] = entry.Kind
	}
	leader := slices.Sorted(maps.Keys(request.Monitors))[0]
	rgw := ""
	if request.Gateway != nil {
		rgw = prefix + "-ops"
	}
	return contractFieldsOf(t, ceph.ConsumerEvidence{Version: ceph.ConsumerEvidenceVersion, Name: request.Name, Owner: owner, FSID: ceph.FSIDFor(owner, request.Cluster),
		KeyType: request.KeyType, Leader: leader, Address: request.Monitors[leader], Principals: principals, Entries: entries, RGWUser: rgw, Ready: true})
}

// contractConsumerSetup retires a consumer with its hosts and binds its
// gateway a serving certificate naming the gateway's endpoint, which
// specs/ceph-resources.md, CephConsumer, requires before any run.
func contractConsumerSetup(t *testing.T, example contractExample, execution *lifecycle.Execution) {
	t.Helper()
	contractRetiredWithHosts(t, example, execution)
	request, err := ceph.DecodeConsumerRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	if request.Gateway != nil && request.Gateway.TLS {
		execution.Material = maps.Clone(execution.Material)
		execution.Material[request.Gateway.CertificateRef] = contractServingCertificate(t, []string{request.Gateway.FQDN})
	}
}

// contractConsumerEntry is one external detail a consumer publishes.
type contractConsumerEntry struct {
	Data map[string]string `json:"data"`
	Kind string            `json:"kind"`
	Name string            `json:"name"`
}

// contractConsumerDetails is every external detail
// specs/ceph-resources.md, CephConsumer, has the adapter publish.
func contractConsumerDetails(request ceph.ConsumerRequest, owner string, certificate secrets.Material) []contractConsumerEntry {
	prefix := ceph.ConsumerPrincipalPrefix(owner, request.Name)
	key := make([]byte, 28)
	key[0], key[10] = 1, 16
	userKey := base64.StdEncoding.EncodeToString(key)
	if request.KeyType == "aes256k" {
		key = make([]byte, 44)
		key[0], key[10] = 2, 32
		userKey = base64.StdEncoding.EncodeToString(key)
	}
	leader := slices.Sorted(maps.Keys(request.Monitors))[0]
	address := request.Monitors[leader]
	if strings.Contains(address, ":") {
		address = "[" + address + "]"
	}
	csi := func(kind string) map[string]string {
		return map[string]string{"csi.storage.k8s.io/provisioner-secret-name": "rook-csi-" + kind + "-provisioner-" + prefix,
			"csi.storage.k8s.io/controller-expand-secret-name":       "rook-csi-" + kind + "-provisioner-" + prefix,
			"csi.storage.k8s.io/controller-publish-secret-name":      "rook-csi-" + kind + "-provisioner-" + prefix,
			"csi.storage.k8s.io/controller-publish-secret-namespace": "openshift-storage",
			"csi.storage.k8s.io/node-stage-secret-name":              "rook-csi-" + kind + "-node-" + prefix}
	}
	rbd, cephfs := csi("rbd"), csi("cephfs")
	rbd["pool"] = request.Pool
	cephfs["fsName"], cephfs["pool"] = request.Filesystem, request.DefaultDataPool
	entries := []contractConsumerEntry{
		{Name: "external-cluster-user-command", Kind: "ConfigMap", Data: map[string]string{"args": "bootwright-managed-export"}},
		{Name: "rook-ceph-mon-endpoints", Kind: "ConfigMap", Data: map[string]string{"data": leader + "=" + address + ":3300", "mapping": "{}", "maxMonId": "0"}},
		{Name: "rook-ceph-mon", Kind: "Secret", Data: map[string]string{"admin-secret": "admin-secret", "fsid": ceph.FSIDFor(owner, request.Cluster), "mon-secret": "mon-secret"}},
		{Name: "rook-ceph-operator-creds", Kind: "Secret", Data: map[string]string{"userID": "client." + prefix + "-health", "userKey": userKey}},
		{Name: "monitoring-endpoint", Kind: "CephCluster", Data: map[string]string{"MonitoringEndpoint": strings.Join(request.MonitoringHosts, ","), "MonitoringPort": strconv.Itoa(request.MonitoringPort)}},
		{Name: "ceph-rbd", Kind: "StorageClass", Data: rbd},
		{Name: "cephfs", Kind: "StorageClass", Data: cephfs},
	}
	for suffix, name := range map[string]string{"rbd-node": "rook-csi-rbd-node-", "rbd-prov": "rook-csi-rbd-provisioner-", "fs-node": "rook-csi-cephfs-node-", "fs-prov": "rook-csi-cephfs-provisioner-"} {
		entries = append(entries, contractConsumerEntry{Name: name + prefix, Kind: "Secret", Data: map[string]string{"userID": prefix + "-" + suffix, "userKey": userKey}})
	}
	if request.Gateway != nil {
		entries = append(entries,
			contractConsumerEntry{Name: "ceph-rgw", Kind: "StorageClass", Data: map[string]string{"endpoint": request.Gateway.FQDN + ":" + strconv.Itoa(request.Gateway.Port), "poolPrefix": request.Gateway.Zone}},
			contractConsumerEntry{Name: "rgw-admin-ops-user", Kind: "Secret", Data: map[string]string{"accessKey": "CONTRACTACCESS", "secretKey": "contract-secret"}})
		if request.Gateway.TLS {
			chain, _ := certificate.Part(secrets.CertificatePart)
			entries = append(entries, contractConsumerEntry{Name: "ceph-rgw-tls-cert", Kind: "Secret", Data: map[string]string{"cert": string(chain)}})
		}
	}
	slices.SortFunc(entries, func(x, y contractConsumerEntry) int { return strings.Compare(x.Name, y.Name) })
	return entries
}

// contractConsumerProduced is the external details a consumer's run leaves.
func contractConsumerProduced(t *testing.T, execution lifecycle.Execution, output string) secrets.Material {
	t.Helper()
	request, err := ceph.DecodeConsumerRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	value := []byte("left by " + output)
	if output == ceph.ConsumerOutput {
		var certificate secrets.Material
		if request.Gateway != nil {
			certificate = execution.Material[request.Gateway.CertificateRef]
		}
		if value, err = json.Marshal(contractConsumerDetails(request, execution.ApplyOperation, certificate)); err != nil {
			t.Fatal(err)
		}
	}
	return secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: value})
}

// contractFieldsOf is evidence as a map without its request digest, which a
// test lays fields over.
func contractFieldsOf(t *testing.T, evidence any) map[string]any {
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

// contractVSphereReceipt is the VM and disks a vSphere Machine's apply
// registered in the original vCenter.
func contractVSphereReceipt(t *testing.T, execution lifecycle.Execution) vsphere.Evidence {
	t.Helper()
	request, err := vsphere.DecodeRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := vsphere.Evidence{Answered: true, VCenterUUID: contractCephUUID, VMHome: "[datastore1] " + request.Name + "/" + request.Name + ".vmx", StagingDatastoreRef: "datastore-2",
		Owned: true, Owner: request.Owner + ":" + execution.ApplyOperation, InstanceUUID: "5a1b2c3d-0000-4000-8000-000000000001", MoRef: "vm-101", Power: "poweredOn", Postcondition: true}
	names := []string{"root"}
	for _, disk := range request.DataDisks {
		names = append(names, disk.Name)
	}
	for index, name := range names {
		evidence.Disks = append(evidence.Disks, vsphere.Disk{Name: name, Key: 2000 + index, UUID: fmt.Sprintf("%032x", index+1), Datastore: "datastore-1",
			Backing: "[datastore1] " + request.Name + "/" + request.Name + "_" + strconv.Itoa(index) + ".vmdk"})
	}
	return evidence
}

// contractVSpherePresence proves a vSphere Machine realized: its owned VM
// registered under the original operation's marker with every frozen disk.
func contractVSpherePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	return contractFieldsOf(t, contractVSphereReceipt(t, execution))
}

// contractVSphereAbsence is a vSphere Machine's VM and every recorded VMDK
// gone from the vCenter that registered them.
func contractVSphereAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	receipt := contractVSphereReceipt(t, execution)
	return contractFieldsOf(t, vsphere.Evidence{Answered: true, Absent: true, Postcondition: true, VCenterUUID: receipt.VCenterUUID, VMHome: receipt.VMHome,
		StagingDatastoreRef: receipt.StagingDatastoreRef, Disks: []vsphere.Disk{}})
}

// contractVSphereSetup hands a vSphere Machine's executions their context
// and the VM receipt its apply recorded, which every later operation reads
// (specs/substrates.md, vSphere machine realization).
func contractVSphereSetup(t *testing.T, example contractExample, execution *lifecycle.Execution) {
	t.Helper()
	execution.Context = example.apply.Context.Name
	execution.PreviousEvidence = contractPresence(t, contractVSphereRow(), *execution, execution.Block.RequestDigest)
}

// contractKubeVirtMachine is what a KubeVirt Machine's proof names whatever
// it proves: the cluster its provider's proof pins.
func contractKubeVirtMachine(t *testing.T, execution lifecycle.Execution) (kubevirt.MachineRequest, kubevirt.MachineEvidence) {
	t.Helper()
	request, err := kubevirt.DecodeMachineRequest(execution.Block.Request)
	if err != nil {
		t.Fatal(err)
	}
	return request, kubevirt.MachineEvidence{Answered: true, Server: "https://api.host.example.test:6443", KubeSystemUID: "6c1f2b8e-0000-4000-8000-000000000001",
		Receipts: []kubevirt.Receipt{}, Volumes: []kubevirt.VolumeEvidence{}}
}

// contractKubeVirtMachinePresence proves a KubeVirt Machine realized: its
// VirtualMachine owned by a receipt and its root and media DataVolumes
// present on the cluster its provider proved.
func contractKubeVirtMachinePresence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, evidence := contractKubeVirtMachine(t, execution)
	evidence.Owned, evidence.Postcondition, evidence.VirtualMachine, evidence.Instance = true, true, adapterprotocol.KubernetesName(request.Name), "Running"
	evidence.Receipts = []kubevirt.Receipt{{Basis: "created", Kind: "VirtualMachine", Name: adapterprotocol.KubernetesName(request.Name), UID: "6c1f2b8e-0000-4000-8000-000000000002"}}
	evidence.Volumes = []kubevirt.VolumeEvidence{{Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.RootVolume), Present: true}, {Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.MediaVolume), Present: true}}
	return contractFieldsOf(t, evidence)
}

// contractKubeVirtMachineAbsence is a KubeVirt Machine's VirtualMachine,
// instance and both DataVolumes read gone.
func contractKubeVirtMachineAbsence(t *testing.T, execution lifecycle.Execution) map[string]any {
	t.Helper()
	request, evidence := contractKubeVirtMachine(t, execution)
	evidence.Absent, evidence.Postcondition = true, true
	evidence.Volumes = []kubevirt.VolumeEvidence{{Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.RootVolume)}, {Kind: "DataVolume", Name: adapterprotocol.KubernetesName(request.MediaVolume)}}
	return contractFieldsOf(t, evidence)
}

// contractSignOnCompletes is every path at which the service unit request a
// sign-on crosses differs from its frozen request: the unit is built from
// its cluster's creation proof and its management gateway's apply proof.
// The inner unit's additional budgets must match the cluster request,
// checked with the rest of the completed unit by contractSignOnCompleted.
var contractSignOnCompletes = []string{".action", ".ansiblePackageVersion", ".auxiliary", ".bindings", ".bootstrap",
	".budgets.dashboardLoginSeconds", ".budgets.grafanaLoginSeconds", ".budgets.guestBootSeconds", ".budgets.hostPackagesSeconds",
	".budgets.hostPhaseSeconds", ".budgets.hostRoleStepSeconds", ".budgets.monitoringLoginSeconds", ".callHome", ".cephadm", ".clusterKeyRef",
	".clusterNetworks", ".clusterSSHTransport", ".clusterSSHUser", ".config", ".delegated", ".document", ".fsid", ".gateway", ".hosts", ".hostSecretRefs", ".image",
	".machines", ".monIP", ".negativeTargets", ".object", ".owner", ".packageRepository", ".provider", ".publicNetworks", ".registry", ".registryRef", ".release",
	".restrictions", ".service", ".services", ".version"}

// contractSignOnCompleted holds the unit request a sign-on crosses to the one
// its cluster's creation proof and its management gateway's apply proof
// give, with the images that cluster's proofs resolved.
func contractSignOnCompleted(t *testing.T, execution lifecycle.Execution, canonical []byte) []string {
	t.Helper()
	want := contractSignOnUnit(t, execution)
	var err error
	if want.Image, err = ceph.ProvedImage(execution.ApplyProved, want.Cluster, want.Image); err != nil {
		t.Fatal(err)
	}
	if want.Auxiliary, err = ceph.ProvedAuxiliaryImages(execution.ApplyProved, want.Cluster, want.Auxiliary); err != nil {
		t.Fatal(err)
	}
	expected, err := want.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	for _, path := range contractDifferingPaths(t, expected, canonical) {
		problems = append(problems, "completed its unit request at "+path+" otherwise than its cluster's proofs give")
	}
	return problems
}
