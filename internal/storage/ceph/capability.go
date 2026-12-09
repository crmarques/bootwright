package ceph

import (
	"context"
	"maps"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/capability"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// Capability owns one Ceph resource kind; all three share the native boundary.
type Capability struct {
	kind   api.Kind
	runner Runner
	proofs DependencyProofs
	keys   KeySource
}

func New(kind api.Kind, runner Runner) Capability { return Capability{kind: kind, runner: runner} }

func ClusterBlockID(cluster string) string {
	return reconciliation.BlockIdentity("ceph-cluster-", cluster)
}

func (c Capability) WithProofs(proofs DependencyProofs) Capability { c.proofs = proofs; return c }

func (c Capability) request(catalog api.Catalog, object api.Object, d derivation) (Request, error) {
	switch c.kind {
	case api.CephCluster:
		return d.base(catalog, object)
	case api.CephPlacementPolicy:
		return policyRequest(catalog, object, d)
	case api.CephPool:
		return poolRequest(catalog, object, d)
	case api.CephClient:
		return clientRequest(catalog, object, d)
	case api.CephRBDImage:
		return rbdImageRequest(catalog, object, d)
	case api.CephFilesystem:
		return filesystemRequest(catalog, object, d)
	case api.CephSubvolume:
		return subvolumeRequest(catalog, object, d)
	case api.CephNVMeoFSubsystem:
		return nvmeofRequest(catalog, object, d)
	case api.CephNFSExport:
		return nfsExportRequest(catalog, object, d)
	case api.CephObjectUser:
		return objectUserRequest(catalog, object, d)
	case api.CephObjectBucket:
		return objectBucketRequest(catalog, object, d)
	}
	return Request{}, cephUnsupportedProfile.Fail("the requested kind has no core Ceph adapter", "")
}

func (c Capability) Plan(ctx context.Context, input lifecycle.PlanInput) (lifecycle.CapabilityPlan, error) {
	plan := lifecycle.CapabilityPlan{Definitions: []reconciliation.BlockDefinition{}}
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if input.State == nil {
		return plan, cephRequestInvalid.Fail("Ceph planning requires compiled state", "")
	}
	catalog := input.State.Effective()
	for _, object := range catalog.OfKind(c.kind) {
		requests, err := c.objectRequests(catalog, object, planDerivation(input))
		if err != nil {
			return plan, err
		}
		for _, r := range requests {
			r.Controller = input.Controller
			if r.Action == "cluster" && input.Verb == reconciliation.Apply {
				if err := validateSSHSourceAdmission(catalog, r); err != nil {
					return plan, err
				}
			}
			definition, err := c.definition(input.Verb, object, r)
			if err != nil {
				return plan, err
			}
			if r.Action == "cluster" && signOnCapable(object) {
				restrictions, err := signOnRestrictions(catalog, object)
				if err != nil {
					return plan, err
				}
				definition.Requires = withSignOnFirewalls(definition.Requires, restrictions)
			}
			if r.Service != nil || r.Gateway != nil {
				cluster, _ := catalog.Find(api.CephCluster, r.Cluster)
				definition.Requires = append(definition.Requires, ingressNeeds(cluster, r)...)
			}
			if r.Action == "client" || r.Action == "rbd" || r.Action == "filesystem" {
				for i, ref := range definition.Requires {
					if ref.Kind != string(api.CephPool) {
						continue
					}
					for _, pool := range catalog.OfKind(api.CephPool) {
						if pool.Spec().Get("clusterRef").Text() == r.Cluster && nativePoolRef(catalog, pool.Name()) == ref.Object {
							definition.Requires[i].Object = pool.Name()
						}
					}
				}
			}
			plan.Definitions = append(plan.Definitions, definition)
		}
		if len(requests) == 0 {
			continue
		}
		request := requests[0]
		plan.Secrets = append(plan.Secrets, request.ClusterKeyRef, request.RegistryRef)
		for _, h := range request.Hosts {
			plan.Secrets = append(plan.Secrets, h.SSHKeyRef)
			for _, ref := range []string{h.HostKeyRef, h.KnownHostsRef} {
				if ref != "" {
					plan.Secrets = append(plan.Secrets, ref)
				}
			}
		}
		for _, r := range requests {
			if r.Gateway != nil {
				for _, b := range r.Gateway.Bindings {
					plan.Secrets = append(plan.Secrets, b.SecretRef)
				}
				plan.Secrets = append(plan.Secrets, r.Gateway.authSecrets()...)
			}
			if r.Service != nil {
				for _, b := range r.Service.Bindings {
					plan.Secrets = append(plan.Secrets, b.SecretRef)
				}
			}
			if r.ObjectBucket != nil && r.ObjectBucket.CertificateRef != "" {
				plan.Secrets = append(plan.Secrets, r.ObjectBucket.CertificateRef)
			}
		}
	}
	slices.Sort(plan.Secrets)
	plan.Secrets = slices.Compact(plan.Secrets)
	return plan, nil
}

func (c Capability) objectRequests(catalog api.Catalog, object api.Object, d derivation) ([]Request, error) {
	if c.kind == api.CephObjectGateway {
		return gatewayRequests(catalog, object, d)
	}
	request, err := c.request(catalog, object, d)
	if err != nil {
		return nil, err
	}
	requests := []Request{request}
	if c.kind == api.CephCluster {
		if settings, needed := settingsRequest(catalog, request, object); needed {
			requests = append(requests, settings)
		}
		units, err := serviceUnitRequests(request, object)
		if err != nil {
			return nil, err
		}
		if err := projectNVMeOFPools(catalog, object, units); err != nil {
			return nil, err
		}
		requests = append(requests, units...)
	}
	return requests, nil
}

func (c Capability) definition(verb reconciliation.Verb, object api.Object, request Request) (reconciliation.BlockDefinition, error) {
	canonical, err := request.Canonical()
	if err != nil {
		return reconciliation.BlockDefinition{}, err
	}
	impacts := []string{"realize Ceph " + subjectOf(request, object.Name())}
	if verb == reconciliation.Destroy {
		removal := retiringRemoval(coreRetiringOf(request, object.Name(), nil))
		impacts = removal.Impacts
	}
	description := impacts[0]
	if request.Service != nil && verb == reconciliation.Apply && unitTypes[request.Service.Type].impacts != nil {
		impacts = append(impacts, unitTypes[request.Service.Type].impacts(object, *request.Service)...)
	}
	if request.Gateway != nil && verb == reconciliation.Apply {
		impacts = append(impacts, objectGatewayImpacts(*request.Gateway)...)
	}
	if request.Action == "cluster" && verb == reconciliation.Apply && signOnCapable(object) {
		impacts = append(impacts, "restrict direct dashboard and monitoring listeners to the management gateway and declared Ceph clients, even when sign-on is off")
	}
	requires, dependencies, err := placement(object, request)
	if err != nil {
		return reconciliation.BlockDefinition{}, err
	}
	id := reconciliation.BlockIdentity("ceph-", request.Action+"-"+object.Name())
	if request.Service != nil {
		id = ServiceUnitBlockID(request.Cluster, *request.Service)
	}
	if c.kind == api.CephObjectGateway && request.Action == "pool" && request.Pool != nil {
		suffix, _ := zonePoolSuffix(request.Pool.Name)
		id = GatewayPoolBlockID(object.Name(), suffix)
	}
	return reconciliation.BlockDefinition{ID: id, Description: description, Stage: reconciliation.StageClusters, Requires: requires, Dependencies: dependencies, Provides: coreProvisions(request), Exclusive: exclusiveFor(request.Action, request), Throttle: ThrottleKey(request.Cluster), Impacts: impacts, Kind: string(c.kind), Object: object.Name(), Implementation: Implementation, ContentDigest: ContentDigest(), Request: canonical}, nil
}

var serializedFamilies = []string{"cluster", "consumer", "nvmeof", "replication"}

var serializedUnits = []string{"nvmeof", "rbd-mirror"}

var restartingUnits = []string{"monitoring"}

func OrchestratorKey(cluster string) string { return reconciliation.CephOrchestratorKey(cluster) }

func ManagerRestartKey(cluster string) string { return reconciliation.CephManagerKey(cluster) }

func ObjectRootKey(cluster string) string { return reconciliation.CephObjectRootKey(cluster) }

func ThrottleKey(cluster string) string { return reconciliation.CephOrchestratorKey(cluster) }

func exclusiveFor(family string, request Request) []string {
	serialized := []string{ManagerRestartKey(request.Cluster), OrchestratorKey(request.Cluster)}
	switch {
	case slices.Contains(serializedFamilies, family):
		return serialized
	case family == "service" && request.Service != nil && slices.Contains(serializedUnits, request.Service.Type):
		return serialized
	case family == "settings", family == "service" && request.Service != nil && slices.Contains(restartingUnits, request.Service.Type):
		return []string{ManagerRestartKey(request.Cluster)}
	case family == "gateway", family == "nfs-export" && request.NFSExport != nil && request.NFSExport.ObjectUser != nil:
		return []string{ObjectRootKey(request.Cluster)}
	}
	return nil
}

func placement(object api.Object, request Request) ([]reconciliation.ObjectRef, []string, error) {
	requires := []reconciliation.ObjectRef{}
	dependencies := []string{ClusterBlockID(request.Cluster), ImageBlockID(request.Cluster)}
	switch request.Action {
	case "cluster":
		dependencies = []string{ImageBlockID(request.Cluster)}
		requires = append(requires, hostRequirements(request.Controller, request.Hosts...)...)
		slices.SortFunc(requires, func(a, b reconciliation.ObjectRef) int {
			return strings.Compare(a.Kind+"/"+a.Object, b.Kind+"/"+b.Object)
		})
		requires = slices.Compact(requires)
		if len(request.Hosts) != 0 {
			requires = append(requires, clusterNeed(request.Cluster, HostFamily))
		}
	case "policy":
		dependencies = []string{ClusterBlockID(request.Cluster)}
	case "service":
		if request.Service != nil {
			unit, err := unitDependencies(request, object)
			if err != nil {
				return nil, nil, err
			}
			dependencies = unit
		}
	case "pool":
		if ref := object.Spec().Get("placementPolicyRef").Text(); ref != "" && object.Kind() == api.CephPool {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPlacementPolicy), Object: ref, Family: CoreFamily})
		}
	case "client":
		requires = append(requires, clientRequires(*request.Client)...)
	case "rbd":
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: request.RBD.Pool, Family: CoreFamily})
		if request.RBD.DataPool != "" {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: request.RBD.DataPool, Family: CoreFamily})
		}
	case "filesystem":
		for _, pool := range append([]string{request.Filesystem.MetadataPool}, request.Filesystem.DataPools...) {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: pool, Family: CoreFamily})
		}
	case "subvolume":
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephFilesystem), Object: request.Subvolume.Filesystem, Family: CoreFamily})
	case "nvmeof":
		dependencies = append(dependencies, ServiceUnitBlockID(request.Cluster, ServiceUnit{Type: "nvmeof", ID: request.NVMeOF.Service}))
		for _, namespace := range request.NVMeOF.Namespaces {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephRBDImage), Object: namespace.Image.Name, Family: CoreFamily})
		}
	case "nfs-export":
		dependencies = append(dependencies, ServiceUnitBlockID(request.Cluster, ServiceUnit{Type: "nfs", ID: request.NFSExport.Service}))
		backing := reconciliation.ObjectRef{Kind: string(api.CephFilesystem), Object: request.NFSExport.Filesystem, Family: CoreFamily}
		if request.NFSExport.Subvolume != "" {
			backing = reconciliation.ObjectRef{Kind: string(api.CephSubvolume), Object: request.NFSExport.Subvolume, Family: CoreFamily}
		}
		if request.NFSExport.ObjectUser != nil {
			backing = reconciliation.ObjectRef{Kind: string(api.CephObjectUser), Object: request.NFSExport.ObjectUser.Name, Family: CoreFamily}
		}
		requires = append(requires, backing)
	case "object-user":
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephObjectGateway), Object: request.ObjectUser.Gateway, Family: CoreFamily})
	case "object-bucket":
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephObjectUser), Object: request.ObjectBucket.Owner, Family: CoreFamily})
	case "gateway":
		for _, suffix := range derivedZonePools(object) {
			dependencies = append(dependencies, GatewayPoolBlockID(object.Name(), suffix))
		}
		for _, pool := range declaredPlacementPools(object) {
			requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: pool, Family: CoreFamily})
		}
		if request.Gateway != nil && len(request.Gateway.Documents) > 1 && len(request.Auxiliary) != 0 {
			dependencies = append(dependencies, SettingsBlockID(request.Cluster))
		}
	}
	requires, dependencies = imageNeedOf(request.Cluster, requires, dependencies)
	slices.Sort(dependencies)
	return requires, dependencies, nil
}

// Unsupported runs before operation registration and before secret custody.
func (c Capability) Unsupported(state *compilation.State) []lifecycle.Refusal {
	if state == nil {
		return nil
	}
	var out []lifecycle.Refusal
	for _, object := range state.Effective().OfKind(c.kind) {
		cluster := object
		if c.kind != api.CephCluster {
			cluster, _ = state.Effective().Find(api.CephCluster, object.Spec().Get("clusterRef").Text())
		}
		ceph := cluster.Spec()
		if distribution := api.CephDistribution(ceph); distribution != "" && distribution != "ibm" {
			out = append(out, lifecycle.RefusalOf(object, distributionReason, distributionRemedy))
		}
		if !Supported(ceph.Get("release").Text(), ceph.Get("packageVersion").Text(), ceph.Get("cephadm", "ansible", "packageVersion").Text(),
			ceph.Get("image", "base").Text(), ceph.Get("image", "version").Text(), ceph.Get("cephadm", "clusterSSH", "transport").Text()) {
			out = append(out, lifecycle.RefusalOf(object, unsupportedReason, unsupportedRemedy))
		}
		if reason, remedy, gap := unselectedAuxiliary(cluster); gap {
			out = append(out, lifecycle.RefusalOf(object, reason, remedy))
		} else if reason, remedy, gap := unselectedSMBImages(state.Effective(), cluster); gap {
			out = append(out, lifecycle.RefusalOf(object, reason, remedy))
		} else if reason, remedy, gap := unselectedSignOnImage(state.Effective(), cluster); gap {
			out = append(out, lifecycle.RefusalOf(object, reason, remedy))
		} else if reason, remedy, gap := unneededAuxiliary(state.Effective(), cluster); gap {
			out = append(out, lifecycle.RefusalOf(object, reason, remedy))
		}
	}
	return out
}

func (c Capability) Removal(ctx context.Context, block reconciliation.Block) (lifecycle.Removal, error) {
	return c.removal().Removal(ctx, block)
}

func (c Capability) removal() cephRemoval {
	return cephRemoval{retiring: coreRetiring, identity: identityOf(c.identity), retire: c.retire, observe: c.observeRetirement, keptDestroy: c.destroyKept, keptObserve: c.observeKept, surviving: mixedRootSurvivors}
}

func mixedRootSurvivors(block reconciliation.Block) (lifecycle.Quiescence, bool) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Quiescence{}, false
	}
	var erased, kept []string
	for _, host := range r.Hosts {
		switch {
		case erasedRoot(host):
			erased = append(erased, host.Machine)
		case host.Physical && !host.Provided && host.RetainRoot:
			kept = append(kept, host.Machine)
		}
	}
	if len(erased) == 0 || len(kept) == 0 {
		return lifecycle.Quiescence{}, false
	}
	slices.Sort(erased)
	slices.Sort(kept)
	return lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "this cluster's state stays on the roots of " + strings.Join(kept, ", ") + ", which the API keeps, while it selects the roots of " + strings.Join(erased, ", ") + " for erase, so the cluster cannot retire with its hosts",
		Remedy:  "declare spec.hardware.rootDisk.onRemoval on Machine/" + strings.Join(kept, ", Machine/") + " so every root is erased, or remove it from Machine/" + strings.Join(erased, ", Machine/") + " so every root is kept and each host step cleans the cluster's state off it, then apply again and repeat the destroy",
		Refused: true, Refusal: cephHostsSurvive}, true
}

func coreRetiring(block reconciliation.Block) (cephRetiring, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return cephRetiring{}, err
	}
	return coreRetiringOf(r, block.Object, ownRelaxations(block)), nil
}

func coreRetiringOf(r Request, object string, own map[string][]string) cephRetiring {
	abandoned := tiebreakerAbandoned(r, own)
	subject := subjectOf(r, object)
	class := reconciliation.EffectData
	if r.Client != nil || r.ObjectUser != nil {
		class = reconciliation.EffectHandedOut
	}
	retiring := cephRetiring{subject: subject, clusters: []string{r.Cluster}, machines: installedMachines(r), class: class, object: "Ceph " + subject, access: handedOut(r),
		keptDescription: "take back Ceph " + subject + " with its cluster's teardown from its kept hosts", keptImpacts: []string{"remove Ceph " + subject}, reads: true, keptReads: r.Action == "cluster"}
	retiring.pending = func(_ context.Context, e lifecycle.Execution) (bool, error) {
		if !physicalHosts(r.Hosts) {
			return false, nil
		}
		return true, authorizePhysicalRetirement(e, r)
	}
	if retiresManagersOf(r, abandoned, own) {
		skipped := poweredOffMachines(r, own, own)
		for _, machine := range managerRetirementMachines(r) {
			if slices.Contains(skipped, machine) {
				continue
			}
			retiring.actions = append(retiring.actions, "stop the Ceph managers on "+machine)
		}
	}
	if tiebreaker, removes := removesTiebreaker(r); removes && abandoned {
		retiring.placed = append(retiring.placed, reconciliation.LeftEffect(reconciliation.EffectConfiguration, hostLocation(tiebreaker), tiebreakerMonitor(r)))
	} else if removes {
		retiring.undoings = append(retiring.undoings, lifecycle.Undoing{
			Effect: reconciliation.RemovedEffect(reconciliation.EffectConfiguration, hostLocation(tiebreaker), tiebreakerMonitor(r)),
			Impact: "remove every part of the footprint of " + r.Cluster + " from provided " + tiebreakerName(tiebreaker) + " but Bootwright's records (sshd reload)"})
	}
	if tiebreaker, removes := removesTiebreaker(r); removes {
		retiring.placed = append(retiring.placed, reconciliation.RetainedEffect(reconciliation.EffectConfiguration, hostLocation(tiebreaker), tiebreakerRecords(r), reconciliation.RetainedOperatorHost))
	}
	if r.Action == "cluster" {
		retiring.keptDescription = "take the Ceph cluster " + r.Cluster + " back from its kept hosts, which stay running"
		retiring.keptImpacts, retiring.keptEffects = keptClusterTeardown(r)
	}
	if tiebreaker, removes := removesTiebreaker(r); removes && r.Action == "cluster" {
		retiring.keptEffects = append(retiring.keptEffects, reconciliation.RemovedEffect(reconciliation.EffectConfiguration, hostLocation(tiebreaker), tiebreakerRecords(r)))
	}
	return retiring
}

func tiebreakerMonitor(r Request) string {
	return "the tiebreaker monitor of " + r.Cluster + " and its Ceph state"
}

func tiebreakerRecords(r Request) string {
	return "Bootwright's own Ceph records of " + r.Cluster + " under /var/lib/bootwright/ceph"
}

func tiebreakerName(host Host) string {
	if host.Machine != "" {
		return host.Machine
	}
	return host.Name
}

func leftOn(machines []string, class, object string) []reconciliation.LocatedEffect {
	effects := []reconciliation.LocatedEffect{}
	for _, machine := range machines {
		if machine != "" {
			effects = append(effects, reconciliation.LeftEffect(class, reconciliation.RootOf(machine), object))
		}
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
}

func hostLocation(host Host) string {
	if host.Machine != "" {
		return reconciliation.RootOf(host.Machine)
	}
	return reconciliation.LocationExternal + "/" + host.Name
}

func (Capability) Loci(block reconciliation.Block) []lifecycle.Locus {
	r, err := DecodeRequest(block.Request)
	if err != nil || r.Action != "cluster" {
		return nil
	}
	var loci []lifecycle.Locus
	if h, removes := removesTiebreaker(r); removes {
		loci = append(loci, lifecycle.Locus{Machine: h.Machine, Methods: []string{lifecycle.Abandon}})
	}
	for _, machine := range installedMachines(r) {
		locus := lifecycle.Locus{Machine: machine, GuardsOthers: true}
		if countsPoweredOff(r, machine, ownRelaxations(block), ownRelaxations(block)) {
			locus.Methods = []string{lifecycle.PoweredOff}
		}
		loci = append(loci, locus)
	}
	return loci
}

func (c Capability) Relax(ctx context.Context, block reconciliation.Block, method, machine string) (lifecycle.Removal, error) {
	if _, err := c.Removal(ctx, block); err != nil {
		return lifecycle.Removal{}, err
	}
	r, _ := DecodeRequest(block.Request)
	own := ownRelaxations(block)
	if !slices.Contains(own[machine], method) {
		own[machine] = append(own[machine], method)
	}
	removal := retiringRemoval(coreRetiringOf(r, block.Object, own))
	if method == lifecycle.PoweredOff && countsPoweredOff(r, machine, own, own) {
		removal.Impacts = append(removal.Impacts, "count the managers of "+machine+" stopped only while its registered power control proves it off, never powering it on; its erase still runs")
		return removal, nil
	}
	if h, removes := removesTiebreaker(r); !removes || method != lifecycle.Abandon || machine != h.Machine {
		return lifecycle.Removal{}, cephRequestInvalid.Fail("the Ceph "+subjectOf(r, block.Object)+" offers no "+method+" relaxation for Machine/"+machine, "")
	}
	removal.Description += ", leaving the footprint of the provided tiebreaker " + machine + " in place unmanaged"
	removal.Impacts = append(removal.Impacts, "abandon the tiebreaker footprint on "+machine+" (key line, sshd drop-in, registry credential, MON data and Bootwright's Ceph records); a later cluster refuses it as foreign")
	return removal, nil
}

func subjectOf(r Request, object string) string {
	if r.Service != nil {
		return "service " + r.Service.name() + " of " + object
	}
	if r.Gateway != nil {
		return "object gateway " + object
	}
	if r.NVMeOF != nil {
		return "NVMe-oF subsystem " + object
	}
	if r.NFSExport != nil {
		return "NFS export " + object
	}
	if r.ObjectUser != nil {
		return "object user " + object
	}
	if r.ObjectBucket != nil {
		return "object bucket " + object
	}
	if r.Pool != nil && r.Pool.Object == "" && r.Pool.Name != object {
		return "zone pool " + r.Pool.Name + " of object gateway " + object
	}
	return r.Action + " " + object
}
func (Capability) Facts(block reconciliation.Block) (lifecycle.Facts, error) {
	facts := lifecycle.Facts{OnKept: lifecycle.KeptAs(reconciliation.OnKeptRecords), Bound: true, OnlineRemoval: true, KeptOnline: true}
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return facts, err
	}
	facts.Hosts = lifecycle.LinkHosts(lifecycle.RunsOn, installedMachines(r))
	if retiresManagersOf(r, false, ownRelaxations(block)) {
		facts.OnlineRetirement = managerRetirementMachines(r)
	}
	facts.OnlineKept = requestMachines(r)
	facts.Outputs = coreOutputs(r)
	return facts, nil
}

func coreOutputs(r Request) []lifecycle.ProducedOutput {
	var names []string
	switch {
	case r.Action == "client":
		names = []string{ClientOutput}
	case r.Action == "object-user":
		names = []string{ObjectUserOutput}
	case r.Action == "cluster":
		names = []string{DashboardOutput}
	case len(credentialServices(r)) != 0:
		names = []string{MonitoringOutput}
	}
	outputs := make([]lifecycle.ProducedOutput, 0, len(names))
	for _, name := range names {
		outputs = append(outputs, lifecycle.ProducedOutput{Name: name, Location: reconciliation.ServiceOf("ceph", r.Cluster)})
	}
	return outputs
}

func (c Capability) identity(ctx context.Context, e lifecycle.Execution) (Request, error) {
	if err := ctx.Err(); err != nil {
		return Request{}, err
	}
	r, err := DecodeRequest(e.Block.Request)
	if err != nil {
		return Request{}, err
	}
	action := map[api.Kind]string{api.CephCluster: "cluster", api.CephPlacementPolicy: "policy", api.CephPool: "pool", api.CephClient: "client", api.CephRBDImage: "rbd", api.CephFilesystem: "filesystem", api.CephSubvolume: "subvolume", api.CephObjectGateway: "pool", api.CephNFSExport: "nfs-export", api.CephObjectUser: "object-user", api.CephObjectBucket: "object-bucket", api.CephNVMeoFSubsystem: "nvmeof"}[c.kind]
	object := r.Cluster
	if row := actions[r.Action]; row.object != nil && row.arm(r) {
		object = row.object(r)
	}
	if c.kind == api.CephObjectGateway {
		object = gatewayPoolObject(e.Block, r)
		if r.Action == "gateway" && r.Gateway != nil && e.Block.ID == GatewayBlockID(r.Gateway.Name) {
			action, object = r.Action, r.Gateway.Name
		}
	}
	if c.kind == api.CephCluster && (r.Action == "settings" || r.Action == "service") {
		action = r.Action
	}
	if action == "" || r.Action != action || !onlyOwnArm(r) || r.NFSExport != nil && r.NFSExport.SubvolumePath != "" || r.Client != nil && r.Client.SubvolumePath != "" || e.Block.Kind != string(c.kind) || e.Block.Object != object {
		return Request{}, cephRequestInvalid.Fail("Ceph request does not match its frozen resource identity", "")
	}
	if r.Client != nil {
		if caps, _ := scopeCaps(*r.Client); !maps.Equal(caps, r.Client.Caps) {
			return Request{}, cephOtherBuild.Fail("CephClient "+r.Client.Name+" froze capability grants this build does not derive", "destroy it with the build that applied it, then apply with this build")
		}
	}
	if r.Owner != "" || r.FSID != "" || e.ApplyOperation == "" {
		return Request{}, cephRecordsMissing.Fail("Ceph requires the immutable original apply identity", "")
	}
	if err := bindPhysicalHosts(r.Hosts, e, c.proofs); err != nil {
		return Request{}, err
	}
	r.Owner = e.ApplyOperation
	r.FSID = FSIDFor(e.ApplyOperation, r.Cluster)
	return r, nil
}

func onlyOwnArm(r Request) bool {
	for action, row := range actions {
		if row.arm != nil && row.arm(r) != (action == r.Action) {
			return false
		}
	}
	return true
}

func (c Capability) prepare(ctx context.Context, e lifecycle.Execution) (Request, error) {
	r, err := c.identity(ctx, e)
	if err != nil {
		return Request{}, err
	}
	proofs := e.ApplyProved
	if len(proofs) == 0 {
		proofs = e.Proved
	}
	image, err := ProvedImage(proofs, r.Cluster, r.Image)
	if err != nil {
		return Request{}, err
	}
	r.Image = image
	if r.Action == "cluster" {
		if err := proveDistinctHostDevices(e, r); err != nil {
			return Request{}, err
		}
	}
	if r.Auxiliary, err = ProvedAuxiliaryImages(proofs, r.Cluster, r.Auxiliary); err != nil {
		return Request{}, err
	}
	if r.NFSExport != nil && r.NFSExport.Subvolume != "" {
		path, filesystem, group, err := ProvedSubvolume(proofs, r.NFSExport.Subvolume)
		if err != nil {
			return Request{}, err
		}
		if filesystem != r.NFSExport.Filesystem || group != r.NFSExport.Group {
			return Request{}, cephProofMismatch.Fail("the creation proof of CephSubvolume "+r.NFSExport.Subvolume+" names another filesystem or group than CephNFSExport "+r.NFSExport.Name+" froze", "")
		}
		r.NFSExport.SubvolumePath = path
	}
	if r.Client != nil && r.Client.Subvolume != "" {
		path, filesystem, group, err := ProvedSubvolume(proofs, r.Client.Subvolume)
		if err != nil {
			return Request{}, err
		}
		if filesystem != r.Client.Filesystem || group != r.Client.Group {
			return Request{}, cephProofMismatch.Fail("the creation proof of CephSubvolume "+r.Client.Subvolume+" names another filesystem or group than CephClient "+r.Client.Name+" froze", "")
		}
		client := *r.Client
		client.SubvolumePath = path
		client.Caps = maps.Clone(client.Caps)
		client.Caps["mds"] += " path=" + path
		r.Client = &client
	}
	return r, nil
}

func clientRequires(c Client) []reconciliation.ObjectRef {
	switch {
	case c.Subvolume != "":
		return []reconciliation.ObjectRef{{Kind: string(api.CephSubvolume), Object: c.Subvolume, Family: CoreFamily}}
	case c.Filesystem != "":
		return []reconciliation.ObjectRef{{Kind: string(api.CephFilesystem), Object: c.Filesystem, Family: CoreFamily}}
	}
	requires := []reconciliation.ObjectRef{{Kind: string(api.CephPool), Object: c.Pool, Family: CoreFamily}}
	for _, pool := range c.DataPools {
		requires = append(requires, reconciliation.ObjectRef{Kind: string(api.CephPool), Object: pool, Family: CoreFamily})
	}
	return requires
}
func (c Capability) Apply(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.mutate(ctx, e, "apply")
}
func (c Capability) Destroy(ctx context.Context, e lifecycle.Execution) (lifecycle.Result, error) {
	return c.removal().Destroy(ctx, e)
}
func (c Capability) mutate(ctx context.Context, e lifecycle.Execution, operation string) (lifecycle.Result, error) {
	r, err := c.prepare(ctx, e)
	if err != nil {
		return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
	}
	if operation == "apply" {
		if err := proveDisks(e, r, c.proofs); err != nil {
			return lifecycle.Result{Outcome: reconciliation.OutcomeFailed}, err
		}
	}
	result, err := c.run(ctx, e, operation, r)
	if err != nil {
		return lifecycle.Result{Outcome: lifecycle.AttemptOutcome(err)}, err
	}
	effect, err := evaluateExecutionEvidence(result.Evidence, r, e, operation == "destroy")
	if err != nil || effect != reconciliation.EffectCompleted {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephUnproved.Fail("Ceph did not prove the requested postcondition", "")
	}
	outcome, usable := result.Outcome, result.Outcome.Settled()
	if !usable {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, cephResultInvalid.Fail("Ceph returned an unknown outcome", "")
	}
	if err := validateProduced(result.Produced, r, operation == "apply"); err != nil {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	if err := identifyProduced(result.Produced, r, result.Evidence); err != nil {
		lifecycle.ClearProduced(result.Produced)
		return lifecycle.Result{Outcome: reconciliation.OutcomeUnknown}, err
	}
	return lifecycle.Result{Outcome: outcome, Evidence: result.Evidence, Produced: result.Produced}, nil
}
func (c Capability) Observe(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return inFlight(e.Block, "")(c.observe(ctx, e, false))
}
func (c Capability) ObserveRemoval(ctx context.Context, e lifecycle.Execution) (lifecycle.Observation, error) {
	return c.removal().ObserveRemoval(ctx, e)
}
func (c Capability) observe(ctx context.Context, e lifecycle.Execution, removal bool) (lifecycle.Observation, error) {
	unknown := lifecycle.Observation{Effect: reconciliation.EffectUnknown}
	r, err := c.prepare(ctx, e)
	if err != nil {
		return unknown, err
	}
	var result lifecycle.RunResult
	if shared := c.sharedHosts(ctx, e, r, removal); shared != nil {
		result, err = c.invoke(ctx, e, "observe", r, shared, nil)
	} else {
		result, err = c.runFor(ctx, e, "observe", r, removal)
	}
	if err != nil {
		return unknown, err
	}
	if e.Projecting && len(result.Projected) != 0 && len(result.Produced) != 0 {
		lifecycle.ClearProduced(result.Produced)
		return unknown, cephResultInvalid.Fail("the Ceph projection reading came with material the observation did not declare", "")
	}
	effect, refused, unavailable := evaluateBoundEvidence(result.Evidence, r, e, removal)
	if unavailable != nil {
		lifecycle.ClearProduced(result.Produced)
		return unknown, unavailable
	}
	if refused != nil {
		lifecycle.ClearProduced(result.Produced)
		unknown.Evidence = result.Evidence
		unknown.Unknown = unreadCause(r, e.Block.Object, result.Evidence)
		return unknown, nil
	}
	if effect != reconciliation.EffectCompleted || removal {
		lifecycle.ClearProduced(result.Produced)
		result.Produced = nil
	} else if err := validateObserved(result.Produced, r, lifecycle.Recorded(e)); err != nil {
		lifecycle.ClearProduced(result.Produced)
		return unknown, err
	} else if err := identifyProduced(result.Produced, r, result.Evidence); err != nil {
		lifecycle.ClearProduced(result.Produced)
		return unknown, err
	}
	observation := lifecycle.Observation{Effect: effect, Evidence: result.Evidence, Produced: result.Produced}
	if !removal && e.Projecting && !lifecycle.Recorded(e) && r.Action == "cluster" {
		observation.Projected = result.Projected
	}
	return observation, nil
}

func (c Capability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	return c.removal().Quiescent(ctx, probe)
}

func hostUses(machines []string, use capability.Use) []capability.HostUse {
	uses := make([]capability.HostUse, 0, len(machines))
	for _, machine := range machines {
		if machine != "" && !slices.ContainsFunc(uses, func(listed capability.HostUse) bool { return listed.Machine == machine }) {
			uses = append(uses, capability.HostUse{Machine: machine, Use: use})
		}
	}
	return uses
}

func hostListUses(hosts []Host, use capability.Use) []capability.HostUse {
	machines := make([]string, 0, len(hosts))
	for _, host := range hosts {
		machines = append(machines, host.Machine)
	}
	return hostUses(machines, use)
}

func (Capability) Hosts(block reconciliation.Block) ([]capability.HostUse, error) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return hostListUses(r.Hosts, capability.Listens), nil
}

func (Capability) CleansSurvivors(block reconciliation.Block) ([]string, error) {
	if block.Kind != string(api.CephCluster) || block.ID != ClusterBlockID(block.Object) {
		return nil, nil
	}
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return nil, err
	}
	return providedMachines(r), nil
}

func (Capability) Addition(reconciliation.Block) lifecycle.AdditionAnswer {
	return lifecycle.AdditionAnswer{Never: true}
}
