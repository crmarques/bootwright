package plan

import (
	"fmt"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"slices"
	"strings"
)

// Lifecycle is an upper bound. Native ownership and change checks can
// narrow it for a specific resource, driver or installation mode.
type Lifecycle struct {
	Actions, Create, Observe, Update, Replace, Recover, Remove string
}

const Unsupported = "unsupported"

func Contract(kind api.Kind) (Lifecycle, bool) {
	const no = Unsupported
	switch kind {
	case api.Environment, api.BareMetalHost, api.EgressProfile, api.MachineNetworkConfig, api.MachineInstallProfile, api.Entitlement, api.LoadBalancer, api.OIDCProvider, api.LDAPServer, api.Addon, api.AddonContent, api.ReleasePath, api.SessionAccessPolicy:
		return Lifecycle{"", no, "consumer", "consumer", no, "consumer", no}, true
	case api.Machine:
		return Lifecycle{"verify claim allocate provision", "backend", "identity", no, "cluster member", "verified retry", "owned VM, claim or physical OS"}, true
	case api.MachineProvider:
		return Lifecycle{"provision verify", "libvirt", "backend", no, no, "recheck", "managed libvirt"}, true
	case api.Network:
		return Lifecycle{"provision declare", "libvirt", "libvirt or declaration", no, no, "recheck", "managed libvirt"}, true
	case api.MachineImage:
		return Lifecycle{"verify", "download", "digest", no, no, "catalog", no}, true
	case api.Secret:
		return Lifecycle{"verify generate enroll", "generated", "keyring", "rotation", no, "keyring", no}, true
	case api.DNSServer, api.NTPServer, api.Registry, api.Proxy, api.ArtifactServer:
		return Lifecycle{"configure", "managed", "native", "driver", no, "reobserve", "managed"}, true
	case api.OpenShiftCluster:
		return Lifecycle{"install join", "agent", "native", "native release or worker join", "attended", "checkpoints", "verified shutdown"}, true
	case api.CephCluster:
		return Lifecycle{"install", "cephadm", "native", "native release", "attended", "owned bootstrap", "exclusive LVM"}, true
	case api.CephReplication:
		return Lifecycle{"configure", "native", "native", no, no, "reobserve", no}, true
	case api.CephPlacementPolicy, api.CephPool, api.CephRBDImage, api.CephClient, api.CephFilesystem, api.CephSubvolume, api.CephObjectGateway, api.CephObjectUser, api.CephObjectBucket, api.CephNFSExport, api.CephSMBResource, api.CephNVMeoFSubsystem:
		change := no
		switch kind {
		case api.CephObjectBucket, api.CephObjectUser:
			change = "scoped settings"
		case api.CephRBDImage, api.CephSubvolume:
			change = "growth"
		}
		return Lifecycle{"configure", "native", "native", change, no, "reobserve", "with cluster"}, true
	case api.GitServer:
		return Lifecycle{"configure verify", "managed grants", "adapter", "credential rotation", no, "attended", no}, true
	case api.GitRepository:
		return Lifecycle{"publish stage", "managed", "remote", "protected publication", no, "verified history", no}, true
	case api.GitOpsEngine:
		return Lifecycle{"verifyEngine", no, "native", no, no, "recheck", no}, true
	case api.GitOpsBinding:
		return Lifecycle{"authorize activate", "scoped", "native", "protected revision", no, "recheck", no}, true
	case api.Fleet:
		return Lifecycle{"verify", no, "declaration", "declaration", no, "recheck", no}, true
	case api.AddonBinding:
		return Lifecycle{"ansible placeSecrets k8s direct bootstrap adopt reconcile", "package", "step", "package or Git", no, "step evidence", "verified disposition"}, true
	}
	return Lifecycle{}, false
}

func (s Step) Lifecycle() (Lifecycle, error) {
	kind, name, ok := strings.Cut(s.Object, "/")
	c, known := Contract(api.Kind(kind))
	if !ok || name == "" || !known || !slices.Contains(strings.Fields(c.Actions), s.Action) {
		return Lifecycle{}, fmt.Errorf("unsupported lifecycle action %q for %s", s.Action, s.Object)
	}
	return c, nil
}

// Validate every step before observations can defer a driver until a
// prerequisite is ready. Recheck plans read back from durable storage.
func (p *Plan) CheckLifecycle() error {
	for _, s := range p.Steps {
		if _, err := s.Lifecycle(); err != nil {
			return err
		}
	}
	return nil
}

func (s Step) CheckRemoval() error {
	c, err := s.Lifecycle()
	if err != nil {
		return err
	}
	if c.Remove == Unsupported || c.Remove == "with cluster" || s.Action == "join" || s.Action == "allocate" || s.Action == "declare" || s.Action == "verify" {
		return fmt.Errorf("destroy.in-use: no independent removal for %s (%s)", s.Object, s.Action)
	}
	return nil
}
