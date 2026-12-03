package cephcluster

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var (
	crushRuleName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	crushClassName   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	automaticClasses = []string{"hdd", "ssd", "nvme"}
	roleApplication  = map[string]string{"rbd": "rbd", "cephfsMetadata": "cephfs", "cephfsData": "cephfs", "rgw": "rgw"}
)

func PoolName(pool api.Object) string {
	if name := pool.Spec().Get("nativeName").Text(); name != "" {
		return name
	}
	return pool.Name()
}

func TargetSizeBytes(text string) (*big.Int, bool) {
	match := storageSize.FindStringSubmatch(text)
	if match == nil {
		return nil, false
	}
	n, ok := new(big.Int).SetString(match[1], 10)
	if !ok {
		return nil, false
	}
	power := 0
	if match[2] != "" {
		power = strings.IndexByte("BKMGTPE", match[2][0])
	}
	return n.Lsh(n, uint(10*power)), true
}

func RoleApplication(role string) string { return roleApplication[role] }

func declaredClassHosts(placed *placements) map[string][]string {
	out := map[string][]string{}
	for _, service := range placed.cluster.Spec().Get("services").Items() {
		if textOf(service, "service_type") != "osd" {
			continue
		}
		classes := []string{}
		for _, path := range service.Get("spec", "data_devices", "paths").Items() {
			classes = append(classes, effectiveClass(service, path))
		}
		if len(classes) == 0 {
			classes = append(classes, textOf(service, "spec", "crush_device_class"))
		}
		names, issues := placed.resolve(service)
		for _, class := range classes {
			if class == "" {
				continue
			}
			if out[class] == nil {
				out[class] = []string{}
			}
			if len(issues) == 0 {
				out[class] = append(out[class], names...)
			}
		}
	}
	for class, hosts := range out {
		slices.Sort(hosts)
		out[class] = slices.Compact(hosts)
	}
	return out
}

func classHostCount(placed *placements, class string) (int64, bool) {
	if slices.Contains(automaticClasses, class) {
		return automaticClassCapacity(placed, class)
	}
	hosts, declared := declaredClassHosts(placed)[class]
	if !declared {
		return osdHostCount(placed), false
	}
	return int64(len(hosts)), true
}

func automaticClassCapacity(placed *placements, class string) (int64, bool) {
	possible := map[string]bool{}
	for _, service := range placed.cluster.Spec().Get("services").Items() {
		if textOf(service, "service_type") != "osd" {
			continue
		}
		names, issues := placed.resolve(service)
		if len(issues) != 0 {
			return osdHostCount(placed), false
		}
		assigned := []string{}
		for _, path := range service.Get("spec", "data_devices", "paths").Items() {
			assigned = append(assigned, effectiveClass(service, path))
		}
		if len(assigned) == 0 {
			assigned = append(assigned, textOf(service, "spec", "crush_device_class"))
		}
		couldMatch, unknown := slices.Contains(assigned, class), slices.Contains(assigned, "")
		if couldMatch || unknown {
			for _, host := range names {
				possible[host] = true
			}
		}
	}
	count := int64(len(possible))
	return count, count < osdHostCount(placed)
}

func effectiveClass(service, path api.Value) string {
	if class := textOf(path, "crush_device_class"); path.Type() == api.Mapping && class != "" {
		return class
	}
	return textOf(service, "spec", "crush_device_class")
}

func validCrushClass(class string) bool {
	return len(class) <= 64 && crushClassName.MatchString(class)
}

func (a *admission) crushClass(value api.Value, field string) {
	if value.Present() && !validCrushClass(value.Text()) {
		a.issue("api.invariant", field, "device class "+value.Text()+" is not a native CRUSH class name of at most 64 letters, digits, '-', '_' and '.'", "rename the device class here and in every placement policy or pool that selects it")
	}
}

func (a *admission) deviceClass(cluster api.Object, value api.Value, field string) {
	if !value.Present() {
		return
	}
	class := value.Text()
	if !validCrushClass(class) {
		a.issue("api.invariant", field, "device class "+class+" is not a native CRUSH class name of at most 64 letters, digits, '-', '_' and '.'", "rename the device class here and on the OSD service that declares it")
		return
	}
	if _, declared := declaredClassHosts(a.placementsOf(cluster))[class]; declared || slices.Contains(automaticClasses, class) {
		return
	}
	a.issue("api.invariant", field, "device class "+class+" is neither an automatic class (hdd, ssd, nvme) nor a crush_device_class an OSD service of this cluster declares", "use hdd, ssd or nvme, or declare crush_device_class: "+class+" on the OSD service that owns those devices")
}

func stretchRule(cluster api.Object) string {
	return fallback(cluster.Spec().Get("topology", "stretch", "ruleName"), "stretch-rule")
}

func (a *admission) policy(cluster api.Object) {
	spec := a.object.Spec()
	if cluster.Spec().Has("topology", "stretch") {
		a.invalid("$.spec.clusterRef", "stretch cluster "+cluster.Name()+" places every pool with its own stretch rule "+stretchRule(cluster)+", so no placement policy applies",
			"remove this CephPlacementPolicy and every CephPool placementPolicyRef naming it; a stretch cluster's pools take the stretch rule and 4/2 protection implicitly")
		return
	}
	rule := textOf(spec, "ruleName")
	if spec.Has("ruleName") && !crushRuleName.MatchString(rule) {
		a.issue("api.invariant", "$.spec.ruleName", "a CRUSH rule name uses only letters, digits, '-', '_' and '.', starts with a letter or digit and has at most 128 characters", "rename spec.ruleName within that grammar")
	} else if rule == "replicated_rule" {
		a.issue("api.invariant", "$.spec.ruleName", "replicated_rule is the CRUSH rule the monitor creates at bootstrap; no placement policy owns it", "choose another spec.ruleName; a pool without placementPolicyRef already uses replicated_rule")
	}
	for _, other := range a.catalog.OfKind(api.CephPlacementPolicy) {
		if other.Name() != a.object.Name() && rule != "" && textOf(other.Spec(), "clusterRef") == cluster.Name() && textOf(other.Spec(), "ruleName") == rule {
			a.issue("api.invariant", "$.spec.ruleName", "placement policy "+other.Name()+" of this cluster already owns CRUSH rule "+rule, "give each placement policy of the cluster its own spec.ruleName")
		}
	}
	for _, pool := range a.catalog.OfKind(api.CephPool) {
		if PoolName(pool) == rule && textOf(pool.Spec(), "clusterRef") == cluster.Name() && PoolProtection(pool.Spec()) == "erasure" {
			a.issue("api.invariant", "$.spec.ruleName", "erasure-coded CephPool "+pool.Name()+" derives a CRUSH rule named "+rule, "rename spec.ruleName or the CephPool")
		}
	}
	a.deviceClass(cluster, spec.Get("crushDeviceClass"), "$.spec.crushDeviceClass")
}

func replicatedDefaults(cluster api.Object) (*big.Int, *big.Int) {
	if cluster.Spec().Has("topology", "stretch") {
		return big.NewInt(4), big.NewInt(2)
	}
	if size, minimum, declared := declaredPoolDefaults(cluster); declared {
		return size, minimum
	}
	if cluster.Spec().Get("cephadm", "bootstrap", "singleHostDefaults").Bool() {
		return big.NewInt(2), big.NewInt(2)
	}
	return big.NewInt(3), big.NewInt(2)
}

func declaredPoolDefaults(cluster api.Object) (*big.Int, *big.Int, bool) {
	global := cluster.Spec().Get("config", "global")
	size, sized := new(big.Int).SetString(textOf(global, "osd_pool_default_size"), 10)
	minimum, bounded := new(big.Int).SetString(textOf(global, "osd_pool_default_min_size"), 10)
	return size, minimum, sized && bounded
}
func effectiveReplicas(value api.Value, size, minimum *big.Int) (*big.Int, *big.Int) {
	if positive(value.Get("size")) {
		size = numeric(value.Get("size"))
	}
	if positive(value.Get("minSize")) {
		minimum = numeric(value.Get("minSize"))
	}
	return size, minimum
}
func osdHostCount(placed *placements) int64 {
	var count int64
	for _, node := range placed.cluster.Spec().Get("topology", "nodes").Items() {
		if placed.member("osd", textOf(node, "name")) {
			count++
		}
	}
	return count
}
func (a *admission) replication(cluster, policy api.Object) {
	spec := a.object.Spec()
	size, minimum := replicatedDefaults(cluster)
	defaultSize := size
	if policy.Kind() != "" {
		size, minimum = effectiveReplicas(policy.Spec().Get("replicated"), size, minimum)
	}
	size, minimum = effectiveReplicas(spec.Get("replicated"), size, minimum)
	if minimum.Cmp(size) > 0 && !(positive(spec.Get("replicated", "size")) && positive(spec.Get("replicated", "minSize"))) {
		a.invalid("$.spec.replicated", "effective minimum replicas must not exceed effective replica size", "lower spec.replicated.minSize or raise spec.replicated.size, including inherited placement-policy values")
	}
	if cluster.Spec().Has("topology", "stretch") && (size.Cmp(big.NewInt(4)) != 0 || minimum.Cmp(big.NewInt(2)) != 0) {
		a.invalid("$.spec.replicated", "stretch fixes replicated protection at size four and minimum two", "set spec.replicated.size to 4 and spec.replicated.minSize to 2, including inherited policy values")
	}
	domain := textOf(spec, "failureDomain")
	if domain == "" {
		domain = textOf(policy.Spec(), "failureDomain")
	}
	if domain == "" {
		domain = "host"
	}
	class := textOf(policy.Spec(), "crushDeviceClass")
	if policy.Kind() == "" && a.object.Kind() == api.CephPlacementPolicy {
		class = textOf(spec, "crushDeviceClass")
	}
	if cluster.Spec().Get("cephadm", "bootstrap", "singleHostDefaults").Bool() && policy.Kind() == "" && a.object.Kind() == api.CephPool {
		if size.Cmp(big.NewInt(a.placementsOf(cluster).singleHostOSDCount())) > 0 {
			a.invalid("$.spec.replicated.size", "single-host replicas exceed explicitly selected OSD-disk capacity", "select more distinct OSD data disks, or lower replicated.size while keeping size and minSize at least two")
		}
		return
	}
	if domain == "host" && cluster.Spec().Get("topology", "nodes").Len() > 0 {
		hosts := big.NewInt(osdHostCount(a.placementsOf(cluster)))
		classHosts, bounded := classHostCount(a.placementsOf(cluster), class)
		if size.Cmp(hosts) > 0 {
			a.issue("api.invariant", "$.spec.replicated.size", "host-domain replicas exceed declared OSD-host capacity", "add OSD-bearing hosts, or lower replicated.size to at most the declared OSD-host count")
		} else if bounded && size.Cmp(big.NewInt(classHosts)) > 0 {
			if slices.Contains(automaticClasses, class) {
				a.issue("api.invariant", "$.spec.replicated.size", fmt.Sprintf("declared OSD services allow device class %s on at most %d OSD hosts", class, classHosts), fmt.Sprintf("declare OSD services that permit device class %s on at least %s hosts, or lower replicated.size", class, size))
			} else {
				a.issue("api.invariant", "$.spec.replicated.size", fmt.Sprintf("host-domain replicas exceed the %d OSD hosts whose OSD services declare device class %s", classHosts, class), fmt.Sprintf("declare crush_device_class %s on OSD services of at least %s hosts, or lower replicated.size", class, size))
			}
		} else if !cluster.Spec().Has("topology", "stretch") && size.Cmp(hosts) == 0 {
			a.issue("api.invariant", "$.spec.replicated.size", "host-domain replication needs an OSD-bearing host beyond the effective replica size to recover a lost host's replicas", "add OSD-bearing hosts, or explicitly select replicated.size: 2 and minSize: 2 for three OSD-bearing hosts; omitted or zero size takes the cluster default of "+defaultSize.String())
		} else if !cluster.Spec().Has("topology", "stretch") && bounded && size.Cmp(big.NewInt(classHosts)) == 0 {
			spare := new(big.Int).Add(size, big.NewInt(1))
			if slices.Contains(automaticClasses, class) {
				a.issue("api.invariant", "$.spec.replicated.size", fmt.Sprintf("declared OSD services allow device class %s on at most %d OSD hosts, so host-domain replication of size %s has no host of that class beyond its replicas to recover a lost host's replicas", class, classHosts, size), fmt.Sprintf("declare OSD services that permit device class %s on at least %s hosts, or lower replicated.size", class, spare))
			} else {
				a.issue("api.invariant", "$.spec.replicated.size", fmt.Sprintf("host-domain replication needs an OSD host whose OSD services declare device class %s beyond the effective replica size to recover a lost host's replicas; %d declare it", class, classHosts), fmt.Sprintf("declare crush_device_class %s on OSD services of at least %s hosts, or lower replicated.size", class, spare))
			}
		}
	}
}
func (a *admission) pool(cluster api.Object) {
	for _, other := range a.catalog.OfKind(api.CephPool) {
		if other.Name() != a.object.Name() && other.Spec().Get("clusterRef").Text() == cluster.Name() && PoolName(other) == PoolName(a.object) {
			a.issue("api.invariant", "$.spec.nativeName", "CephPool "+other.Name()+" already owns native pool "+PoolName(a.object)+" in this cluster", "give each pool in a cluster a distinct native name")
		}
	}
	for _, gateway := range a.catalog.OfKind(api.CephObjectGateway) {
		if textOf(gateway.Spec(), "clusterRef") != cluster.Name() {
			continue
		}
		if owned, derived := gatewayOwnsPool(gateway, PoolName(a.object)); derived {
			a.issue("api.invariant", "$.spec.nativeName", "CephObjectGateway "+gateway.Name()+" already owns native pool "+owned+" in this cluster", "give the CephPool a native name no gateway of the cluster derives, or bind it to that gateway's spec.pools")
		}
	}

	spec := a.object.Spec()
	policy := api.Object{}
	policyReady := true
	if name := textOf(spec, "placementPolicyRef"); name != "" && cluster.Spec().Has("topology", "stretch") {
		a.invalid("$.spec.placementPolicyRef", "a pool of stretch cluster "+cluster.Name()+" is placed by the cluster's stretch rule "+stretchRule(cluster)+", never by a placement policy",
			"remove spec.placementPolicyRef; the pool takes the stretch rule and 4/2 protection implicitly")
		policyReady = false
	} else if name != "" {
		policy, policyReady = a.sameOwner(api.CephPlacementPolicy, name, "$.spec.placementPolicyRef", cluster)
	}
	protection := PoolProtection(spec)
	if protection == "replicated" {
		a.forbid(spec, "$.spec", "erasure")
		if policyReady {
			a.replication(cluster, policy)
		}
	}
	if protection == "erasure" {
		a.erasure(cluster)
	}
	role := textOf(spec, "role")
	if role == "cephfsMetadata" && protection != "replicated" {
		a.issue("api.invariant", "$.spec.erasure", "CephFS metadata pools require replicated protection", "remove spec.erasure and declare spec.replicated for this cephfsMetadata pool")
	}
	if spec.Has("mirroring") && role != "rbd" {
		a.invalid("$.spec.mirroring", "pool mirroring requires the rbd role", "set spec.role to rbd or remove spec.mirroring")
	}
	compression := spec.Get("compression")
	if compression.Len() > 0 && !compression.Has("mode") {
		a.required(compression, "mode", "$.spec.compression")
	}
	if derived := roleApplication[role]; derived != "" && spec.Has("application") && textOf(spec, "application") != derived {
		a.issue("api.invariant", "$.spec.application", "application "+textOf(spec, "application")+" disagrees with role "+role+", which derives application "+derived, "set spec.application to "+derived+" or omit it; the role owns the application")
	}
	for _, key := range []string{"pgNumMin", "pgNumMax"} {
		if role == "cephfsMetadata" && spec.Get("autoscale").Has(key) {
			a.issue("api.invariant", "$.spec.autoscale."+key, "ceph fs new sets pg_num_min on a CephFS metadata pool, so its filesystem owns the pool's placement-group bounds", "remove spec.autoscale.pgNumMin and spec.autoscale.pgNumMax from this cephfsMetadata pool")
		}
	}
}

func (a *admission) erasure(cluster api.Object) {
	spec := a.object.Spec()
	a.required(spec, "erasure", "$.spec")
	if cluster.Spec().Has("topology", "stretch") {
		a.invalid("$.spec.erasure", "stretch does not support erasure pools", "remove spec.erasure and declare spec.replicated for a stretch cluster")
	}
	if role := textOf(spec, "role"); role != "" && !slices.Contains([]string{"rbd", "cephfsData", "rgw"}, role) {
		a.issue("api.invariant", "$.spec.role", "pool role does not permit erasure protection", "use role rbd, cephfsData or rgw for an erasure-coded pool, or replace spec.erasure with spec.replicated")
	}
	if spec.Has("placementPolicyRef") {
		a.issue("api.invariant", "$.spec.placementPolicyRef", "an erasure-coded pool derives its CRUSH rule from its own erasure-code profile, so a placement policy cannot own its placement", "remove spec.placementPolicyRef; set spec.erasure.crushDeviceClass to place the pool on a device class")
	}
	for _, policy := range a.catalog.OfKind(api.CephPlacementPolicy) {
		if textOf(policy.Spec(), "clusterRef") == cluster.Name() && textOf(policy.Spec(), "ruleName") == PoolName(a.object) {
			a.issue("api.invariant", "$.metadata.name", "placement policy "+policy.Name()+" already owns CRUSH rule "+a.object.Name()+", which this erasure-coded pool would derive", "rename the CephPool or the policy's spec.ruleName")
		}
	}
	erasure := spec.Get("erasure")
	a.deviceClass(cluster, erasure.Get("crushDeviceClass"), "$.spec.erasure.crushDeviceClass")
	stripe := big.NewInt(4096)
	if erasure.Has("stripeUnit") {
		stripe = numeric(erasure.Get("stripeUnit"))
		if new(big.Int).Rem(stripe, big.NewInt(4096)).Sign() != 0 || stripe.Sign() <= 0 {
			a.issue("api.invariant", "$.spec.erasure.stripeUnit", "the monitor refuses a stripe unit that is not a multiple of 4096 bytes unless forced, and Bootwright never forces it", "set spec.erasure.stripeUnit to a positive multiple of 4096 or omit it (4096)")
		}
	}
	data := erasure.Get("dataChunks")
	if new(big.Int).Mul(numeric(data), stripe).Cmp(big.NewInt(4294967295)) > 0 {
		a.issue("api.invariant", "$.spec.erasure.stripeUnit", "the stripe width dataChunks × stripeUnit exceeds the native 32-bit stripe width", "lower spec.erasure.stripeUnit")
	}
	a.erasureProfile(cluster, erasure)
	for _, key := range []string{"dataChunks", "codingChunks", "plugin", "technique", "crushDeviceClass", "crushRoot", "stripeUnit", "failureDomain", "k", "m", "crush-device-class", "crush-root", "crush-failure-domain", "stripe_unit"} {
		if erasure.Get("parameters").Has(key) {
			a.invalid("$.spec.erasure.parameters", "erasure parameters cannot repeat typed or derived fields", "remove typed or derived options from spec.erasure.parameters and use the corresponding typed fields")
		}
	}
}

func (a *admission) erasureProfile(cluster api.Object, erasure api.Value) {
	data, coding := erasure.Get("dataChunks"), erasure.Get("codingChunks")
	if cluster.Spec().Get("topology", "nodes").Len() > 0 && positive(data) && positive(coding) {
		k, m := numeric(data), numeric(coding)
		width := new(big.Int).Add(k, m)
		class := textOf(erasure, "crushDeviceClass")
		hosts, bounded := classHostCount(a.placementsOf(cluster), class)
		if width.Cmp(big.NewInt(hosts)) > 0 {
			if bounded && slices.Contains(automaticClasses, class) {
				a.issue("api.invariant", "$.spec.erasure", fmt.Sprintf("erasure profile %d+%d needs %d OSD hosts with device class %s, but declared OSD services allow at most %d OSD hosts", k, m, width, class, hosts), fmt.Sprintf("declare OSD services that permit device class %s on at least %d hosts, or lower dataChunks and codingChunks", class, width))
			} else if bounded {
				a.issue("api.invariant", "$.spec.erasure", fmt.Sprintf("erasure profile %d+%d needs %d OSD hosts whose OSD services declare device class %s, one per chunk under failure domain host; %d are declared", k, m, width, class, hosts), fmt.Sprintf("declare crush_device_class %s on OSD services of at least %d hosts, or lower dataChunks and codingChunks", class, width))
			} else {
				a.issue("api.invariant", "$.spec.erasure", fmt.Sprintf("erasure profile %d+%d needs %d OSD hosts, one per chunk under failure domain host; %d are declared", k, m, width, hosts), fmt.Sprintf("add OSD-bearing hosts until %d carry OSDs, or lower dataChunks and codingChunks", width))
			}
		}
	}
	if plugin := textOf(erasure, "plugin"); slices.Contains([]string{"clay", "lrc", "shec"}, plugin) {
		a.issue("api.invariant", "$.spec.erasure.plugin", "Bootwright does not realize the "+plugin+" erasure-code plugin; it realizes isa and jerasure", "omit spec.erasure.plugin (isa) or set isa or jerasure")
	}
	if technique := textOf(erasure, "technique"); erasure.Has("technique") && technique != "reed_sol_van" {
		a.issue("api.invariant", "$.spec.erasure.technique", "Bootwright does not realize the "+technique+" erasure-code technique; it realizes reed_sol_van", "omit spec.erasure.technique or set reed_sol_van")
	}
}

func PoolProtection(spec api.Value) string {
	if spec.Has("erasure") {
		return "erasure"
	}
	return "replicated"
}

func poolRefName(value api.Value) string {
	if value.Type() == api.String {
		return value.Text()
	}
	return textOf(value, "name")
}
func (a *admission) poolRole(name, field, role string, cluster api.Object) {
	if pool, ok := a.sameOwner(api.CephPool, name, field, cluster); ok && textOf(pool.Spec(), "role") != role {
		a.invalid(field, "referenced pool does not have the consumer's required role", "set "+field+" to a CephPool with spec.role "+role)
	}
}
func (a *admission) export(cluster api.Object, managed bool) {
	spec := a.object.Spec()
	if managed {
		a.required(spec, "dataFoundation", "$.spec")
		a.forbid(spec, "$.spec", "externalDetails")
		refs := spec.Get("dataFoundation")
		pool, _ := a.catalog.Find(api.CephPool, textOf(refs, "rbdPoolRef"))
		if pool.Name() != "" && PoolProtection(pool.Spec()) != "replicated" {
			a.invalid("$.spec.dataFoundation.rbdPoolRef", "a managed export requires a replicated RBD pool", "select a replicated CephPool of role rbd")
		}
		filesystem, found := a.catalog.Find(api.CephFilesystem, textOf(refs, "filesystemRef"))
		if found && !slices.ContainsFunc(filesystem.Spec().Get("subvolumeGroups").Items(), func(group api.Value) bool { return group.Get("name").Text() == "csi" }) {
			a.invalid("$.spec.dataFoundation.filesystemRef", "a managed export requires the csi subvolume group", "declare subvolumeGroups with name csi on the referenced filesystem")
		}
		if !slices.ContainsFunc(cluster.Spec().Get("services").Items(), func(service api.Value) bool { return service.Get("service_type").Text() == "prometheus" }) {
			a.invalid("$.spec.clusterRef", "a managed export requires a prometheus service", "declare a prometheus service on the referenced CephCluster")
		}
		if declared := cluster.Spec().Get("security", "cephx", "keyType").Text(); declared != "" && ConsumerKeyType(a.catalog, spec) != declared {
			a.invalid("$.spec.dataFoundation.cephxKeyType", "the consumer's CephX key type differs from the "+declared+" key type its CephCluster proves", "set spec.dataFoundation.cephxKeyType to "+declared+", or remove spec.security.cephx.keyType from the CephCluster")
		}
		a.poolRole(textOf(refs, "rbdPoolRef"), "$.spec.dataFoundation.rbdPoolRef", "rbd", cluster)
		a.sameOwner(api.CephFilesystem, textOf(refs, "filesystemRef"), "$.spec.dataFoundation.filesystemRef", cluster)
		if refs.Has("objectGatewayRef") {
			a.sameOwner(api.CephObjectGateway, textOf(refs, "objectGatewayRef"), "$.spec.dataFoundation.objectGatewayRef", cluster)
			gateway, found := a.catalog.Find(api.CephObjectGateway, textOf(refs, "objectGatewayRef"))
			if found && gateway.Spec().Get("endpoint", "fqdn").Text() == "" {
				a.invalid("$.spec.dataFoundation.objectGatewayRef", "a managed export requires a gateway endpoint FQDN", "declare endpoint.fqdn on the referenced CephObjectGateway")
			}
		}
	} else {
		a.required(spec, "externalDetails", "$.spec")
		a.forbid(spec, "$.spec", "dataFoundation")
	}
}

const ConsumerDefaultKeyType = "aes256k"

func ConsumerKeyType(catalog api.Catalog, consumer api.Value) string {
	if kind := textOf(consumer.Get("dataFoundation"), "cephxKeyType"); kind != "" {
		return kind
	}
	if cluster, found := catalog.Find(api.CephCluster, textOf(consumer, "clusterRef")); found {
		if declared := cluster.Spec().Get("security", "cephx", "keyType").Text(); declared != "" {
			return declared
		}
	}
	return ConsumerDefaultKeyType
}

func DefaultReplicas(cluster api.Object) (int64, int64) {
	size, minimum := replicatedDefaults(cluster)
	return size.Int64(), minimum.Int64()
}

var ZonePlacementSuffixes = map[string]string{"indexPoolRef": "buckets.index", "dataExtraPoolRef": "buckets.non-ec", "dataPoolRef": "buckets.data"}

var ZonePoolSuffixes = []string{"meta", "control", "dedup", "log", "otp", "buckets.index", "buckets.non-ec", "buckets.data"}

func gatewayOwnsPool(gateway api.Object, name string) (string, bool) {
	if name == ".rgw.root" {
		return name, true
	}
	zone := textOf(gateway.Spec(), "zone")
	if zone == "" {
		return "", false
	}
	for _, suffix := range ZonePoolSuffixes {
		declared := false
		for key, replaced := range ZonePlacementSuffixes {
			declared = declared || replaced == suffix && textOf(gateway.Spec(), "pools", key) != ""
		}
		if !declared && name == zone+".rgw."+suffix {
			return name, true
		}
	}
	return "", false
}
