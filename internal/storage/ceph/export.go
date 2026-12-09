package ceph

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
)

const ConsumerImplementation = "ceph-export-v1"
const ConsumerVersion = "ceph-export-request-v1"
const ConsumerEvidenceVersion = "ceph-export-evidence-v1"
const ConsumerOutput = "external-details"

func ConsumerBlockID(name string) string { return reconciliation.BlockIdentity("ceph-consumer-", name) }
func ConsumerContentDigest() string {
	return reconciliation.ContentDigestOf(ConsumerImplementation, ConsumerVersion, ConsumerEvidenceVersion, "disjoint-ceph-journal-keys-v1", "remote-run-lease-v1")
}

type ConsumerGateway struct {
	Addresses      []string `json:"addresses"`
	CertificateRef string   `json:"certificateRef"`
	FQDN           string   `json:"fqdn"`
	IndexPool      string   `json:"indexPool"`
	Name           string   `json:"name"`
	Port           int      `json:"port"`
	Realm          string   `json:"realm"`
	TLS            bool     `json:"tls"`
	Zone           string   `json:"zone"`
	ZoneGroup      string   `json:"zoneGroup"`
}
type ConsumerRequest struct {
	Budgets         ConsumerBudgets              `json:"budgets"`
	Cluster         string                       `json:"cluster"`
	Controller      string                       `json:"controller"`
	DefaultDataPool string                       `json:"defaultDataPool"`
	Filesystem      string                       `json:"filesystem"`
	Gateway         *ConsumerGateway             `json:"gateway,omitempty"`
	HostSecretRefs  []string                     `json:"hostSecretRefs"`
	KeyType         string                       `json:"keyType"`
	Machines        []string                     `json:"machines"`
	MonitoringHosts []string                     `json:"monitoringHosts"`
	MonitoringPort  int                          `json:"monitoringPort"`
	Monitors        map[string]string            `json:"monitors"`
	Name            string                       `json:"name"`
	PhysicalHosts   bool                         `json:"physicalHosts"`
	Pool            string                       `json:"pool"`
	Principals      map[string]map[string]string `json:"principals"`
	Provided        []string                     `json:"providedMachines"`
	Scope           json.RawMessage              `json:"scope,omitempty"`
	Version         string                       `json:"version"`
}

func (r ConsumerRequest) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "Ceph consumer")
}

func (r ConsumerRequest) SecretReferences() []string {
	references := slices.Clone(r.HostSecretRefs)
	if r.Gateway != nil {
		references = append(references, r.Gateway.CertificateRef)
	}
	return lifecycle.SecretNames(references...)
}
func DecodeConsumerRequest(data []byte) (ConsumerRequest, error) {
	r, err := reconciliation.ThawVersion[ConsumerRequest](data, "Ceph consumer", ConsumerVersion)
	if err != nil {
		return r, err
	}
	if r.Cluster == "" || r.Controller == "" || !reconciliation.ValidSegment(r.Name) || r.Filesystem == "" || r.Pool == "" || r.DefaultDataPool == "" || !strictlySorted(r.Machines) || !validProvided(r.Machines, r.Provided) || !strictlySorted(r.HostSecretRefs) || len(r.Scope) != 0 || (r.KeyType != "aes" && r.KeyType != "aes256k") {
		return r, cephRequestInvalid.Fail("the frozen Ceph consumer request is inconsistent", "")
	}
	if len(r.Monitors) == 0 || len(r.Monitors) > 64 || !strictlySorted(r.MonitoringHosts) || r.MonitoringPort != 9283 {
		return r, cephRequestInvalid.Fail("Ceph consumer monitoring coordinates are inconsistent", "")
	}
	for name, address := range r.Monitors {
		if name == "" {
			return r, cephRequestInvalid.Fail("Ceph consumer monitor has no name", "")
		}
		if _, err := netip.ParseAddr(address); err != nil {
			return r, cephRequestInvalid.Fail("Ceph consumer monitor address is invalid", "")
		}
	}
	for _, address := range r.MonitoringHosts {
		if _, err := netip.ParseAddr(address); err != nil {
			return r, cephRequestInvalid.Fail("Ceph consumer manager address is invalid", "")
		}
	}
	if g := r.Gateway; g != nil {
		if g.Name == "" || g.FQDN == "" || g.Realm == "" || g.Zone == "" || g.ZoneGroup == "" || g.IndexPool == "" || g.Port < 1 || g.Port > 65535 || g.TLS != (g.CertificateRef != "") || !strictlySorted(g.Addresses) {
			return r, cephRequestInvalid.Fail("Ceph consumer gateway coordinates are inconsistent", "")
		}
		for _, addr := range g.Addresses {
			if _, err := netip.ParseAddr(addr); err != nil {
				return r, cephRequestInvalid.Fail("Ceph consumer gateway address is invalid", "")
			}
		}
	}
	expected, _ := json.Marshal(exportCaps(r))
	actual, _ := json.Marshal(r.Principals)
	if string(expected) != string(actual) {
		return r, cephRequestInvalid.Fail("the frozen Ceph consumer principal capabilities are inconsistent", "")
	}
	return r, nil
}
func exportCaps(r ConsumerRequest) map[string]map[string]string {
	health := "profile rbd-read-only"
	if g := r.Gateway; g != nil {
		health += ", allow rwx pool=" + g.Zone + ".rgw.meta, allow r pool=.rgw.root, allow rw pool=" + g.Zone + ".rgw.control, allow rx pool=" + g.Zone + ".rgw.log, allow x pool=" + g.IndexPool
	}
	return map[string]map[string]string{
		"health":   {"mon": "allow r, allow command quorum_status, allow command version", "mgr": "allow command config", "osd": health, "mds": "allow *"},
		"rbd-node": {"mon": "profile rbd, allow command 'osd blocklist'", "osd": "profile rbd pool=" + r.Pool},
		"rbd-prov": {"mon": "profile rbd, allow command 'osd blocklist'", "mgr": "allow rw", "osd": "profile rbd pool=" + r.Pool},
		"fs-node":  {"mon": "allow r, allow command 'osd blocklist'", "mgr": "allow rw", "osd": "allow rw tag cephfs *=" + r.Filesystem, "mds": "allow rw"},
		"fs-prov":  {"mon": "allow r, allow command 'osd blocklist'", "mgr": "allow rw", "osd": "allow rw tag cephfs metadata=" + r.Filesystem, "mds": "allow *"},
	}
}

type ConsumerCapability struct {
	runner Runner
	proofs DependencyProofs
}

func NewConsumer(runner Runner) ConsumerCapability { return ConsumerCapability{runner: runner} }
func (c ConsumerCapability) WithProofs(proofs DependencyProofs) ConsumerCapability {
	c.proofs = proofs
	return c
}
func (c ConsumerCapability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("Ceph consumer planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, obj := range catalog.OfKind(api.CephConsumer) {
		cluster, _ := catalog.Find(api.CephCluster, obj.Spec().Get("clusterRef").Text())
		base, err := planDerivation(input).base(catalog, cluster)
		if err != nil {
			return plan, err
		}
		refs := obj.Spec().Get("dataFoundation")
		fs, _ := catalog.Find(api.CephFilesystem, refs.Get("filesystemRef").Text())
		data := filesystemDataPools(fs.Spec())
		if len(data) == 0 {
			return plan, cephRequestInvalid.Fail("Ceph consumer has no filesystem default data pool", "")
		}
		r := ConsumerRequest{Budgets: consumerBudgets, Cluster: cluster.Name(), Controller: input.Controller, DefaultDataPool: nativePoolRef(catalog, data[0]), Filesystem: fs.Name(), KeyType: refs.Get("cephxKeyType").Text(), Machines: requestMachines(base), Name: obj.Name(), HostSecretRefs: hostSecretRefs(base.Hosts), PhysicalHosts: physicalHosts(base.Hosts), Provided: providedMachines(base), Pool: nativePoolRef(catalog, refs.Get("rbdPoolRef").Text()), Version: ConsumerVersion}
		if err := exportMonitoring(catalog, cluster, &r); err != nil {
			return plan, err
		}
		requires := []reconciliation.ObjectRef{
			{Kind: string(api.CephCluster), Object: r.Cluster, Family: RootFacet, Field: "spec.clusterRef"},
			{Kind: string(api.CephCluster), Object: r.Cluster, Family: ImageFamily, Field: "spec.clusterRef"},
			{Kind: string(api.CephPool), Object: refs.Get("rbdPoolRef").Text(), Family: CoreFamily},
			{Kind: string(api.CephFilesystem), Object: r.Filesystem, Family: CoreFamily},
		}
		units, err := monitoringUnits(cluster)
		if err != nil {
			return plan, err
		}
		for _, unit := range units {
			requires = append(requires, clusterNeed(r.Cluster, UnitFacet(unit)))
		}
		if name := refs.Get("objectGatewayRef").Text(); name != "" {
			gateway, _ := catalog.Find(api.CephObjectGateway, name)
			r.Gateway, err = exportGateway(catalog, cluster, gateway, base)
			if err != nil {
				return plan, err
			}
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephObjectGateway), Object: name, Family: CoreFamily, Field: "spec.dataFoundation.objectGatewayRef"})
			for _, dns := range catalog.OfKind(api.DNSServer) {
				if dns.Spec().Get("management").Text() == "managed" {
					requires = append(requires, reconciliation.ObjectRef{Kind: string(api.DNSServer), Object: dns.Name(), Family: infrastructureservices.GatewayNameProvisionPrefix + r.Gateway.FQDN, Field: "spec.dataFoundation.objectGatewayRef"})
				}
			}
			if r.Gateway.CertificateRef != "" {
				plan.Secrets = append(plan.Secrets, r.Gateway.CertificateRef)
			}
		}
		r.Principals = exportCaps(r)
		canonical, err := r.Canonical()
		if err != nil {
			return plan, err
		}
		if _, err = DecodeConsumerRequest(canonical); err != nil {
			return plan, err
		}
		impacts := append([]string{"create per-consumer Ceph principals for " + obj.Name()}, exportGrant(r.Filesystem, refs.Get("objectGatewayRef").Text())...)
		if input.Verb == reconciliation.Destroy {
			removal := retiringRemoval(consumerRetiring(r))
			impacts = removal.Impacts
		}
		plan.Definitions = append(plan.Definitions, reconciliation.BlockDefinition{ID: ConsumerBlockID(obj.Name()), Description: impacts[0], Stage: reconciliation.StageClusters, Kind: string(api.CephConsumer), Object: obj.Name(), Implementation: ConsumerImplementation, ContentDigest: ConsumerContentDigest(), Request: canonical, Requires: requires, Dependencies: []string{}, Exclusive: exclusiveFor("consumer", Request{Cluster: r.Cluster}), Throttle: ThrottleKey(r.Cluster), Impacts: impacts})
		plan.Secrets = append(plan.Secrets, r.HostSecretRefs...)
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}
func (c ConsumerCapability) identity(ctx context.Context, e lifecycle.Execution) (ConsumerRequest, error) {
	if err := ctx.Err(); err != nil {
		return ConsumerRequest{}, err
	}
	r, err := DecodeConsumerRequest(e.Block.Request)
	if err != nil {
		return r, err
	}
	if e.ApplyOperation == "" || e.Block.Kind != string(api.CephConsumer) || e.Block.Object != r.Name || e.Block.ID != ConsumerBlockID(r.Name) || e.Block.Implementation != ConsumerImplementation {
		return r, cephRecordsMissing.Fail("Ceph consumer does not match its original apply identity", "")
	}
	return r, nil
}
func (c ConsumerCapability) runExport(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.RunResult, ConsumerRequest, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	if err := c.ProveBinding(ctx, "", e.Block, e.Material); err != nil {
		return lifecycle.RunResult{}, r, err
	}
	scope, err := ProvedCluster(provedFor(e), r.Cluster, e.ApplyOperation)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	if !slices.Equal(r.Machines, scope.Machines) || !slices.Equal(r.Provided, scope.Provided) || !slices.Equal(r.HostSecretRefs, hostSecretRefs(scope.Scope.Hosts)) {
		return lifecycle.RunResult{}, r, cephProofMismatch.Fail("Ceph consumer host set or its host keys differ from its proved cluster", "")
	}
	if err = bindPhysicalHosts(scope.Scope.Hosts, e, c.proofs); err != nil {
		return lifecycle.RunResult{}, r, err
	}
	execution, files, cleanup, err := smbMaterial(e, SMBRequest{}, scope.Scope, operation, c.proofs)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	defer cleanup()
	if r.Gateway != nil && r.Gateway.TLS {
		files = append(files, lifecycle.MaterialFile{Name: "gateway-certificate", Secret: r.Gateway.CertificateRef, Part: secrets.CertificatePart, Variable: "gatewayCertificate"})
	}
	r.Scope, err = json.Marshal(scope.Scope)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	canonical, err := r.Canonical()
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	if c.runner == nil {
		return lifecycle.RunResult{}, r, cephUnconfigured.Fail("the Ceph consumer adapter is not configured", "")
	}
	bound, err := consumerBound(r, operation)
	if err != nil {
		return lifecycle.RunResult{}, r, err
	}
	refusals := consumerRefusals()
	if r.Gateway != nil {
		refusals["gateway-dns"] = cephPrerequisite.Fail("object gateway FQDN "+r.Gateway.FQDN+" does not resolve to its declared terminating addresses", "correct DNS resolution on the bootstrap host before continuing")
	}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{Implementation: ConsumerImplementation, Operation: operation, Variable: "bootwright_ceph_export", Canonical: canonical, Placement: machine.Placement{Connection: machine.ConnectionLocal, Machine: r.Controller}, Materials: files, Outputs: []lifecycle.OutputFile{{Name: ConsumerOutput, Variable: "externalDetails"}}, Refusals: refusals, NativeErrors: true, Deadline: bound.Deadline()}))
	return result, r, err
}

func (c ConsumerCapability) ProveBinding(ctx context.Context, contextName string, block reconciliation.Block, material map[string]secrets.Material) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := DecodeConsumerRequest(block.Request)
	if err != nil {
		return err
	}
	if r.Gateway == nil || !r.Gateway.TLS {
		return nil
	}
	leaf, ok := boundLeaf(material[r.Gateway.CertificateRef])
	if !ok || leaf.VerifyHostname(r.Gateway.FQDN) != nil {
		return failure("secret.part", "the consumer gateway certificate does not prove its endpoint "+r.Gateway.FQDN, "bind a certificate naming the gateway endpoint before applying")
	}
	return nil
}

func exportMonitoring(catalog api.Catalog, cluster api.Object, r *ConsumerRequest) error {
	r.Monitors = map[string]string{}
	r.MonitoringHosts = []string{}
	r.MonitoringPort = 9283
	for _, service := range cluster.Spec().Get("services").Items() {
		typ := service.Get("service_type").Text()
		if typ != "mon" && typ != "mgr" {
			continue
		}
		hosts, err := serviceHosts(cluster, service)
		if err != nil {
			return err
		}
		for _, node := range cluster.Spec().Get("topology", "nodes").Items() {
			name := cephcluster.NativeHostname(node)
			if !slices.Contains(hosts, name) {
				continue
			}
			obj, _ := catalog.Find(api.Machine, node.Get("machineRef").Text())
			candidates := []string{}
			for _, raw := range machine.IPAddresses(obj) {
				addr, err := netip.ParseAddr(raw)
				if err != nil {
					continue
				}
				for _, rawNet := range cluster.Spec().Get("networks", "publicCIDRs").Strings() {
					network, err := netip.ParsePrefix(rawNet)
					if err == nil && network.Contains(addr) {
						candidates = append(candidates, addr.Unmap().String())
						break
					}
				}
			}
			slices.Sort(candidates)
			candidates = slices.Compact(candidates)
			if len(candidates) != 1 {
				return failure("api.invariant", "Ceph consumer requires one unambiguous public address per monitor and manager host", "declare one address in the Ceph public networks on each selected host")
			}
			if typ == "mon" {
				id := cephcluster.NativeShortName(node)
				if _, taken := r.Monitors[id]; taken {
					return failure("api.invariant", "Ceph consumer requires monitor hosts whose short names are unique", "declare monitor hosts whose hostnames differ before the first dot")
				}
				r.Monitors[id] = candidates[0]
			} else {
				r.MonitoringHosts = append(r.MonitoringHosts, candidates[0])
			}
		}
	}
	slices.Sort(r.MonitoringHosts)
	r.MonitoringHosts = slices.Compact(r.MonitoringHosts)
	return nil
}

func exportGateway(catalog api.Catalog, cluster, gateway api.Object, base Request) (*ConsumerGateway, error) {
	gr, err := gatewayRequest(catalog, cluster, gateway, base)
	if err != nil {
		return nil, err
	}
	g := gr.Gateway
	addresses, err := cephcluster.GatewayDNSAddresses(catalog, gateway)
	if err != nil {
		return nil, failure("api.invariant", err.Error(), "correct the gateway placement and public addresses before planning")
	}
	service, _ := cephcluster.NativeService(cluster, gateway.Spec().Get("serviceRef").Text())
	tls := service.Get("spec", "ssl").Bool()
	port := int(positiveOr(service.Get("spec", "rgw_frontend_port"), 80))
	portDeclared := service.Has("spec", "rgw_frontend_port")
	certificate := ""
	terminating := cephcluster.NativeServiceName(service)
	if ingresses := frontingIngresses(cluster, cephcluster.NativeServiceName(service)); len(ingresses) != 0 {
		ingress := ingresses[0]
		terminating = cephcluster.NativeServiceName(ingress)
		tls = ingress.Get("spec", "ssl").Bool()
		port = int(positiveOr(ingress.Get("spec", "frontend_port"), 80))
		portDeclared = ingress.Has("spec", "frontend_port")
	}
	if tls && !portDeclared {
		port = 443
	}
	if tls {
		for _, binding := range g.Bindings {
			if binding.ServiceRef == terminating {
				certificate = binding.SecretRef
			}
		}
	}
	return &ConsumerGateway{Addresses: addresses, CertificateRef: certificate, FQDN: g.Endpoint, IndexPool: g.IndexPool, Name: g.Name, Port: port, Realm: g.Realm, TLS: tls, Zone: g.Zone, ZoneGroup: g.ZoneGroup}, nil
}

func (ConsumerCapability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}

func consumerBound(r ConsumerRequest, operation string) (lifecycle.Bound, error) {
	if r.Budgets.ApplySeconds <= 0 || r.Budgets.RunSeconds <= 0 {
		return lifecycle.Bound{}, budgetsInvalid("CephConsumer " + r.Name)
	}
	work := r.Budgets.RunSeconds
	if operation == "apply" {
		work = r.Budgets.ApplySeconds
	}
	return lifecycle.Bound{Work: seconds(work), Ceiling: lifecycle.MaxDeadline, Count: 1, Unit: "export runs", Each: seconds(work)}, nil
}

func (ConsumerCapability) RunBound(definition reconciliation.BlockDefinition) (lifecycle.Bound, error) {
	r, err := DecodeConsumerRequest(definition.Request)
	if err != nil {
		return lifecycle.Bound{}, err
	}
	return largestBound(func(operation string) (lifecycle.Bound, error) { return consumerBound(r, operation) }, "apply", "observe")
}
