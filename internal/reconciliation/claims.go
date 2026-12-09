package reconciliation

import (
	"slices"
	"strings"
)

type ClaimScope string

const (
	ScopeBMC      ClaimScope = "bmc"
	ScopeHost     ClaimScope = "host"
	ScopeCluster  ClaimScope = "cluster"
	ScopeRegistry ClaimScope = "registry"
)

type ClaimRemoval string

const (
	RemovalKept    ClaimRemoval = "kept"
	RemovalDropped ClaimRemoval = "dropped"
)

type ClaimLifetime string

const (
	LifetimeBlock            ClaimLifetime = "block"
	LifetimeBlockReservation ClaimLifetime = "block and context reservation"
	LifetimeReservation      ClaimLifetime = "context reservation"
)

type ClaimClass struct {
	Name        string
	Constructor string
	Resource    string
	Scope       ClaimScope
	Writers     []string
	Capacity    int
	Removal     ClaimRemoval
	Lifetime    ClaimLifetime
	separator   string
}

func (c ClaimClass) Key(subject string) string { return c.Name + c.separator + subject }

func (c ClaimClass) holds(key string) bool {
	subject, found := strings.CutPrefix(key, c.Name+c.separator)
	return found && subject != ""
}

func (c ClaimClass) inPlan() bool { return c.Lifetime != LifetimeReservation }

var claimCatalog = []ClaimClass{
	{Name: "bmc", Constructor: "infrastructureservices.ControllerReservationKey", Resource: "one physical System behind its BMC",
		Scope: ScopeBMC, Writers: []string{"os-disk-discovery"}, Removal: RemovalKept, Lifetime: LifetimeBlockReservation, separator: ":"},
	{Name: "bmc-media", Constructor: "infrastructureservices.ControllerMediaReservationKey", Resource: "the virtual media and shared security settings of one BMC origin",
		Scope: ScopeBMC, Writers: []string{"cluster-install", "os-disk-discovery", "os-install", "physical-erase"}, Removal: RemovalKept, Lifetime: LifetimeBlockReservation, separator: ":"},
	{Name: "bridge-use", Constructor: "infrastructureservices.BridgeUseReservationKey", Resource: "one existing host bridge a libvirt provider host proves present and its Machines attach to",
		Scope: ScopeHost, Writers: []string{"substrate-host", "substrate-machine"}, Removal: RemovalKept, Lifetime: LifetimeReservation, separator: ":"},
	{Name: "ceph-mgr", Constructor: "ceph.ManagerRestartKey", Resource: "the manager modules of one Ceph cluster, which a change restarts",
		Scope: ScopeCluster, Writers: []string{"storage-consumer", "storage-core", "storage-replication", "storage-signon", "storage-smb"}, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: "/"},
	{Name: "ceph-orchestrator", Constructor: "ceph.OrchestratorKey", Resource: "the orchestrator of one Ceph cluster",
		Scope: ScopeCluster, Writers: []string{"storage-consumer", "storage-core", "storage-replication"}, Capacity: 8, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: "/"},
	{Name: "ceph-rgw", Constructor: "ceph.ObjectRootKey", Resource: "the object gateway root of one Ceph cluster",
		Scope: ScopeCluster, Writers: []string{"storage-core"}, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: "/"},
	{Name: "host-config", Constructor: "reconciliation.HostConfigKey", Resource: "the host-wide configuration of one Machine: packages, daemons, firewall, time and reboots",
		Scope: ScopeHost, Writers: []string{"os-host-firewall", "os-provided-hostname", "os-provided-time", "os-provided-update", "os-selinux", "substrate-host"}, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: "/"},
	{Name: "path", Constructor: "infrastructureservices.PathReservationKey", Resource: "one published directory on the host that serves it",
		Scope: ScopeHost, Writers: []string{"mirror-fill", "os-package-tree"}, Removal: RemovalKept, Lifetime: LifetimeBlockReservation, separator: ":"},
	{Name: "registry-push", Constructor: "reconciliation.RegistryPushKey", Resource: "the content pushed into one Registry",
		Scope: ScopeRegistry, Writers: []string{"mirror-fill"}, Removal: RemovalKept, Lifetime: LifetimeBlock, separator: ":"},
	{Name: "ssh-ingress", Constructor: "infrastructureservices.SSHIngressReservationKey", Resource: "the SSH source filter of one host, which is host-global",
		Scope: ScopeHost, Writers: []string{"os-host-firewall"}, Removal: RemovalKept, Lifetime: LifetimeReservation, separator: ":"},
}

func ClaimCatalog() []ClaimClass {
	catalog := slices.Clone(claimCatalog)
	for index := range catalog {
		catalog[index].Writers = slices.Clone(catalog[index].Writers)
	}
	return catalog
}

func ClaimClassOf(key string) (ClaimClass, bool) {
	for _, class := range claimCatalog {
		if class.holds(key) {
			return class, true
		}
	}
	return ClaimClass{}, false
}

func claimClass(name string) ClaimClass {
	index := slices.IndexFunc(claimCatalog, func(class ClaimClass) bool { return class.Name == name })
	return claimCatalog[index]
}

func ThrottleCapacity(key string) int {
	class, found := ClaimClassOf(key)
	if !found {
		return 0
	}
	return class.Capacity
}

func HostConfigKey(machine string) string { return claimClass("host-config").Key(machine) }

func RegistryPushKey(registry string) string { return claimClass("registry-push").Key(registry) }

func CephOrchestratorKey(cluster string) string { return claimClass("ceph-orchestrator").Key(cluster) }

func CephManagerKey(cluster string) string { return claimClass("ceph-mgr").Key(cluster) }

func CephObjectRootKey(cluster string) string { return claimClass("ceph-rgw").Key(cluster) }

func keptOnRemoval(keys []string) []string {
	if keys == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
		class, found := ClaimClassOf(key)
		return found && class.Removal == RemovalDropped
	})
}

func validClaims(definition BlockDefinition) error {
	for _, key := range definition.Exclusive {
		if class, found := ClaimClassOf(key); !found || !class.inPlan() {
			return planError("lifecycle block exclusive resource " + key + " belongs to no claim class a block may hold")
		}
	}
	if definition.Throttle != "" && ThrottleCapacity(definition.Throttle) == 0 {
		return planError("lifecycle block throttle " + definition.Throttle + " belongs to no claim class with a capacity")
	}
	return nil
}
