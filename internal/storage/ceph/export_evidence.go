package ceph

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type ConsumerEvidence struct {
	Address    string                       `json:"address"`
	Entries    map[string]string            `json:"entries"`
	FSID       string                       `json:"fsid"`
	KeyType    string                       `json:"keyType"`
	Leader     string                       `json:"leader"`
	Name       string                       `json:"name"`
	Owner      string                       `json:"owner"`
	Principals map[string]map[string]string `json:"principals"`
	Ready      bool                         `json:"ready"`
	Request    string                       `json:"request"`
	RGWUser    string                       `json:"rgwUser"`
	Version    string                       `json:"version"`
}

func decodeConsumerEvidence(data []byte) (ConsumerEvidence, error) {
	return reconciliation.DecodeEvidence[ConsumerEvidence](data, 16384, "Ceph consumer")
}

func EvaluateExportEvidence(data []byte, r ConsumerRequest, owner, digest string) (reconciliation.EffectState, error) {
	e, err := decodeConsumerEvidence(data)
	if err != nil {
		return reconciliation.EffectUnknown, cephEvidenceMismatch.Fail("Ceph consumer evidence does not match its frozen identity, principals and endpoints", "")
	}
	effect, refused := readExportEvidence(e, r, owner, digest)
	if refused.message != "" {
		return reconciliation.EffectUnknown, cephEvidenceMismatch.Fail("Ceph consumer evidence does not match its frozen identity, principals and endpoints", "")
	}
	return effect, nil
}

func readExportEvidence(e ConsumerEvidence, r ConsumerRequest, owner, digest string) (reconciliation.EffectState, evidenceRefusal) {
	unknown := reconciliation.EffectUnknown
	switch {
	case e.Version != ConsumerEvidenceVersion:
		return unknown, contradictedBy("it is evidence version " + strconv.Quote(e.Version) + " where this build reads " + ConsumerEvidenceVersion)
	case e.Name != r.Name:
		return unknown, contradictedBy("it describes consumer " + e.Name + ", not " + r.Name)
	case e.Owner != owner:
		return unknown, refusedBy("it names another owner than the operation that applied the block")
	case e.FSID != FSIDFor(owner, r.Cluster):
		return unknown, refusedBy("it names FSID " + e.FSID + " where the block's owner derives " + FSIDFor(owner, r.Cluster))
	case e.Request != digest:
		return unknown, contradictedBy("it names another request than the frozen one")
	}
	prefix := ConsumerPrincipalPrefix(owner, r.Name)
	principals := map[string]map[string]string{}
	for suffix, caps := range r.Principals {
		principals["client."+prefix+"-"+suffix] = caps
	}
	want, _ := json.Marshal(principals)
	got, _ := json.Marshal(e.Principals)
	entries, _ := json.Marshal(exportEntries(r, owner))
	actual, _ := json.Marshal(e.Entries)
	rgw := ""
	if r.Gateway != nil {
		rgw = prefix + "-ops"
	}
	switch {
	case e.KeyType != r.KeyType:
		return unknown, refusedBy("its CephX key type " + strconv.Quote(e.KeyType) + " is not the frozen " + strconv.Quote(r.KeyType))
	case r.Monitors[e.Leader] != e.Address || e.Address == "":
		return unknown, refusedBy("its monitor leader " + strconv.Quote(e.Leader) + " does not answer at the frozen monitor address")
	case string(want) != string(got):
		return unknown, refusedBy("the CephX principals it lists are not exactly the ones the request froze")
	case string(entries) != string(actual):
		return unknown, refusedBy("the external details it lists are not exactly the entries the request froze")
	case e.RGWUser != rgw:
		return unknown, refusedBy("its object gateway operations user is not the frozen " + strconv.Quote(rgw))
	}
	if !e.Ready {
		return reconciliation.EffectPartial, evidenceRefusal{}
	}
	return reconciliation.EffectCompleted, evidenceRefusal{}
}

func IdentifyConsumerDetails(produced []lifecycle.Produced, name string, evidence []byte) error {
	e, err := decodeConsumerEvidence(evidence)
	if err != nil {
		return cephEvidenceMismatch.Fail("Ceph consumer evidence does not name the cluster and principals of its external details", "")
	}
	principals := slices.Sorted(maps.Keys(e.Principals))
	if e.RGWUser != "" {
		principals = append(principals, "object user "+e.RGWUser)
	}
	identity := "cluster fsid " + e.FSID + " consumer " + name + " as " + strings.Join(principals, ", ")
	if e.FSID == "" || len(principals) == 0 || len(identity) > maxConsumerIdentity || strings.IndexFunc(identity, func(c rune) bool { return c < 0x20 || c > 0x7e }) >= 0 {
		return cephEvidenceMismatch.Fail("Ceph consumer evidence does not name the cluster and principals of its external details", "")
	}
	for i := range produced {
		if produced[i].Name == ConsumerOutput {
			produced[i].Identity = identity
		}
	}
	return nil
}

const maxConsumerIdentity = 512

func ConsumerPrincipalPrefix(owner, name string) string {
	sum := sha256.Sum256([]byte("bootwright.storage-export.principal-v1\x00" + owner + "\x00" + name))
	return "bw-" + hex.EncodeToString(sum[:8])
}

type exportEntry struct {
	Data map[string]string `json:"data"`
	Kind string            `json:"kind"`
	Name string            `json:"name"`
}

func validateExportProduced(produced []lifecycle.Produced, r ConsumerRequest, owner string) error {
	fail := func() error {
		return cephEvidenceMismatch.Fail("Ceph consumer external details are incomplete or inconsistent", "")
	}
	if len(produced) != 1 || produced[0].Name != ConsumerOutput || !slices.Equal(produced[0].Material.Parts(), []secrets.Part{secrets.ValuePart}) {
		return fail()
	}
	data, ok := produced[0].Material.Part(secrets.ValuePart)
	defer clear(data)
	if !ok {
		return fail()
	}
	entries, err := reconciliation.DecodeEvidence[[]exportEntry](data, secrets.MaxPartBytes, "Ceph consumer details")
	if err != nil {
		return fail()
	}
	byName := map[string]exportEntry{}
	for _, entry := range entries {
		if _, ok := byName[entry.Name]; ok {
			return fail()
		}
		byName[entry.Name] = entry
		for _, v := range entry.Data {
			if v == "" {
				return fail()
			}
		}
	}
	expected := exportEntries(r, owner)
	prefix := ConsumerPrincipalPrefix(owner, r.Name)
	if len(expected) != len(entries) {
		return fail()
	}
	for name, kind := range expected {
		if byName[name].Kind != kind {
			return fail()
		}
	}
	if err := validateExportEntryKeys(byName); err != nil {
		return err
	}
	for name, kind := range map[string]string{"ceph-rbd": "rbd", "cephfs": "cephfs"} {
		for field, role := range map[string]string{"provisioner": "provisioner", "controller-expand": "provisioner", "node-stage": "node"} {
			if byName[name].Data["csi.storage.k8s.io/"+field+"-secret-name"] != "rook-csi-"+kind+"-"+role+"-"+prefix {
				return fail()
			}
		}
	}
	if byName["rook-ceph-mon"].Data["admin-secret"] != "admin-secret" || byName["rook-ceph-mon"].Data["mon-secret"] != "mon-secret" {
		return fail()
	}
	if byName["rook-ceph-mon"].Data["fsid"] != FSIDFor(owner, r.Cluster) || byName["ceph-rbd"].Data["pool"] != r.Pool || byName["cephfs"].Data["fsName"] != r.Filesystem || byName["cephfs"].Data["pool"] != r.DefaultDataPool {
		return fail()
	}
	for _, suffix := range []string{"health", "rbd-node", "rbd-prov", "fs-node", "fs-prov"} {
		name, id := csiSecretNames[suffix]+prefix, prefix+"-"+suffix
		if suffix == "health" {
			name, id = "rook-ceph-operator-creds", "client."+id
		}
		entry := byName[name]
		if len(entry.Data) != 2 || entry.Data["userID"] != id || !exportKey(entry.Data["userKey"], r.KeyType) {
			return fail()
		}
	}
	monitor := byName["monitoring-endpoint"].Data
	if len(monitor) != 2 || monitor["MonitoringEndpoint"] != strings.Join(r.MonitoringHosts, ",") || monitor["MonitoringPort"] != strconv.Itoa(r.MonitoringPort) {
		return fail()
	}
	mon := byName["rook-ceph-mon-endpoints"].Data
	leader, addr, ok := strings.Cut(mon["data"], "=")
	declared := r.Monitors[leader]
	if strings.Contains(declared, ":") {
		declared = "[" + declared + "]"
	}
	if !ok || declared == "" || addr != declared+":3300" || mon["maxMonId"] != "0" || mon["mapping"] != "{}" || len(mon) != 3 {
		return fail()
	}
	if byName["external-cluster-user-command"].Data["args"] != "bootwright-managed-export" {
		return fail()
	}
	return validateExportGatewayEntries(byName, r.Gateway)
}
func (c ConsumerCapability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	result, r, err := c.runExport(ctx, e, "apply")
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	effect, err := EvaluateExportEvidence(result.Evidence, r, e.ApplyOperation, e.Block.RequestDigest)
	if err == nil && effect == reconciliation.EffectCompleted {
		err = validateExportProduced(result.Produced, r, e.ApplyOperation)
	}
	if err == nil && effect == reconciliation.EffectCompleted {
		err = IdentifyConsumerDetails(result.Produced, r.Name, result.Evidence)
	}
	outcome, ok := result.Outcome, result.Outcome.Settled()
	if err != nil || effect != reconciliation.EffectCompleted || !ok {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("Ceph consumer did not prove its complete postcondition", "")
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence, Produced: result.Produced}, nil
}
func (c ConsumerCapability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, "")(c.observeApplied(ctx, e))
}

func (c ConsumerCapability) observeApplied(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	result, r, err := c.runExport(ctx, e, "observe")
	if observed := (observedEffect{}); errors.As(err, &observed) {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Observation{Effect: observed.effect}, nil
	}
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown}, err
	}
	effect, err := EvaluateExportEvidence(result.Evidence, r, e.ApplyOperation, e.Block.RequestDigest)
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: result.Evidence}
	if err != nil {
		lifecycle.ClearProduced(result.Produced)
		unknown.Unknown = consumerUnread(r, result.Evidence)
		return unknown, nil
	}
	if effect == reconciliation.EffectCompleted {
		if err := validateExportProduced(result.Produced, r, e.ApplyOperation); err != nil {
			lifecycle.ClearProduced(result.Produced)
			return unknown, nil
		}
		if err := IdentifyConsumerDetails(result.Produced, r.Name, result.Evidence); err != nil {
			lifecycle.ClearProduced(result.Produced)
			return unknown, nil
		}
		return lifecycle.Observation{Effect: effect, Evidence: result.Evidence, Produced: result.Produced}, nil
	}
	lifecycle.ClearProduced(result.Produced)
	return lifecycle.Observation{Effect: effect, Evidence: result.Evidence}, nil
}
func (ConsumerCapability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	r, err := DecodeConsumerRequest(block.Request)
	if err == nil && (block.Kind != string(api.CephConsumer) || block.Object != r.Name || block.ID != ConsumerBlockID(r.Name) || block.Implementation != ConsumerImplementation) {
		err = cephRequestInvalid.Fail("Ceph consumer output does not match its frozen block identity", "")
	}
	facts := lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Hosts: lifecycle.LinkHosts(lifecycle.RunsOn, boundMachines(r.Machines, r.Provided)), Bound: true, OnlineRemoval: true, KeptOnline: true, OnlineKept: r.Machines}
	if err == nil {
		facts.Outputs = []lifecycle.ProducedOutput{{Name: ConsumerOutput, Location: reconciliation.ServiceOf("ceph", r.Cluster)}}
	}
	return facts, err
}
func (c ConsumerCapability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().Removal(ctx, block)
}

func consumerRetiring(r ConsumerRequest) cephRetiring {
	return cephRetiring{subject: "consumer " + r.Name, clusters: []string{r.Cluster}, machines: r.Machines, class: reconciliation.EffectHandedOut, object: "the Ceph consumer " + r.Name + " and its keys",
		access:          "the CephX keys of consumer " + r.Name,
		keptDescription: "take back Ceph consumer " + r.Name + " of " + r.Cluster + " with its cluster's teardown from its kept hosts",
		keptImpacts:     []string{"take back consumer " + r.Name + " with the cluster", keptWithCluster}}
}

func (c ConsumerCapability) removal() cephRemoval {
	retire, observe := recordedRetirement(c.retirement)
	return cephRemoval{retiring: func(block reconciliation.Block) (cephRetiring, error) {
		r, err := DecodeConsumerRequest(block.Request)
		retiring := consumerRetiring(r)
		retiring.pending = func(ctx context.Context, e lifecycle.Execution) (bool, error) {
			if _, err := c.identity(ctx, e); err != nil {
				return false, err
			}
			pending, err := pendingPhysicalClusters(e, []string{r.Cluster}, r.Machines)
			if err == nil && r.PhysicalHosts && len(pending) == 0 {
				err = policyRefused{physicalRemovalRefusal(), false}
			}
			return len(pending) != 0, err
		}
		return retiring, err
	}, identity: identityOf(c.identity), retire: retire, observe: observe}
}

func (c ConsumerCapability) retirement(ctx context.Context, e lifecycle.Execution) (json.RawMessage, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return nil, err
	}
	if !e.RetiredWithHosts {
		return nil, cephHostsSurvive.Fail(survivingReason, survivingRemedy)
	}
	pending, err := pendingPhysicalClusters(e, []string{r.Cluster}, r.Machines)
	if err != nil {
		return nil, err
	}
	if r.PhysicalHosts && len(pending) == 0 {
		return nil, physicalRemovalRefusal()
	}
	return json.Marshal(Retirement{Action: "export", Cluster: r.Cluster, FSID: FSIDFor(e.ApplyOperation, r.Cluster), RetiredWith: r.Machines, PendingErase: len(pending) != 0})
}
func (c ConsumerCapability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.removal().Destroy(ctx, e)
}
func (c ConsumerCapability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.removal().ObserveRemoval(ctx, e)
}
func (c ConsumerCapability) Quiescent(ctx context.Context, p lifecycle.Probe) (lifecycle.Quiescence, error) {
	return c.removal().Quiescent(ctx, p)
}

func exportKey(value, kind string) bool {
	data, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || base64.StdEncoding.EncodeToString(data) != value {
		return false
	}
	defer clear(data)
	size, typ := 16, uint16(1)
	if kind == "aes256k" {
		size, typ = 32, 2
	}
	return len(data) == 12+size && binary.LittleEndian.Uint16(data[:2]) == typ && int(binary.LittleEndian.Uint16(data[10:12])) == size
}

var csiSecretNames = map[string]string{"rbd-node": "rook-csi-rbd-node-", "rbd-prov": "rook-csi-rbd-provisioner-", "fs-node": "rook-csi-cephfs-node-", "fs-prov": "rook-csi-cephfs-provisioner-"}

func exportEntries(r ConsumerRequest, owner string) map[string]string {
	expected := map[string]string{"external-cluster-user-command": "ConfigMap", "rook-ceph-mon-endpoints": "ConfigMap", "rook-ceph-mon": "Secret", "rook-ceph-operator-creds": "Secret", "monitoring-endpoint": "CephCluster", "ceph-rbd": "StorageClass", "cephfs": "StorageClass"}
	prefix := ConsumerPrincipalPrefix(owner, r.Name)
	for _, name := range csiSecretNames {
		expected[name+prefix] = "Secret"
	}
	if r.Gateway != nil {
		expected["ceph-rgw"] = "StorageClass"
		expected["rgw-admin-ops-user"] = "Secret"
		if r.Gateway.TLS {
			expected["ceph-rgw-tls-cert"] = "Secret"
		}
	}
	return expected
}

func validateExportEntryKeys(byName map[string]exportEntry) error {
	fail := func() error {
		return cephEvidenceMismatch.Fail("Ceph consumer external details are incomplete or inconsistent", "")
	}
	keySets := map[string][]string{
		"external-cluster-user-command": {"args"}, "rook-ceph-mon-endpoints": {"data", "mapping", "maxMonId"}, "rook-ceph-mon": {"admin-secret", "fsid", "mon-secret"}, "monitoring-endpoint": {"MonitoringEndpoint", "MonitoringPort"},
		"ceph-rbd": {"pool", "csi.storage.k8s.io/provisioner-secret-name", "csi.storage.k8s.io/controller-expand-secret-name", "csi.storage.k8s.io/controller-publish-secret-name", "csi.storage.k8s.io/controller-publish-secret-namespace", "csi.storage.k8s.io/node-stage-secret-name"},
		"cephfs":   {"fsName", "pool", "csi.storage.k8s.io/provisioner-secret-name", "csi.storage.k8s.io/controller-expand-secret-name", "csi.storage.k8s.io/controller-publish-secret-name", "csi.storage.k8s.io/controller-publish-secret-namespace", "csi.storage.k8s.io/node-stage-secret-name"},
		"ceph-rgw": {"endpoint", "poolPrefix"}, "rgw-admin-ops-user": {"accessKey", "secretKey"}, "ceph-rgw-tls-cert": {"cert"},
	}
	for name, entry := range byName {
		keys, ok := keySets[name]
		if !ok {
			keys = []string{"userID", "userKey"}
		}
		if len(entry.Data) != len(keys) {
			return fail()
		}
		for _, key := range keys {
			if entry.Data[key] == "" {
				return fail()
			}
		}
	}
	return nil
}

func validateExportGatewayEntries(byName map[string]exportEntry, g *ConsumerGateway) error {
	fail := func() error {
		return cephEvidenceMismatch.Fail("Ceph consumer external details are incomplete or inconsistent", "")
	}
	if g != nil {
		endpoint := fmt.Sprintf("%s:%d", g.FQDN, g.Port)
		if byName["ceph-rgw"].Data["endpoint"] != endpoint || byName["ceph-rgw"].Data["poolPrefix"] != g.Zone {
			return fail()
		}
		if g.TLS {
			chain := []byte(byName["ceph-rgw-tls-cert"].Data["cert"])
			leaf := true
			for len(strings.TrimSpace(string(chain))) > 0 {
				block, rest := pem.Decode(chain)
				if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
					return fail()
				}
				certificate, err := x509.ParseCertificate(block.Bytes)
				if err != nil || leaf && certificate.VerifyHostname(g.FQDN) != nil {
					return fail()
				}
				leaf = false
				chain = rest
			}
			if leaf {
				return fail()
			}
		}
	}
	return nil
}

func (ConsumerCapability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodeConsumerRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostUses(r.Machines, capability.Placed), nil
}
