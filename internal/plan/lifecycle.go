package plan

import (
	"fmt"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"slices"
	"strings"
)

// Lifecycle is an upper bound. Native ownership and change checks can
// narrow it for a specific resource, driver or installation mode. Update,
// Replace and Remove are read by machines; the other text columns describe.
type Lifecycle struct {
	Actions, Create, Observe string
	Update                   Update
	Replace                  Replace
	Recover                  string
	Remove                   Remove
	DataLoss                 bool
	Recovery                 RecoveryEvidence
	// Pinned lists the parts PinCredentials reserves a version for before any
	// consumer runs. Settable lists the parts of the object that
	// 'secrets set --of' accepts. Every Pinned part is Settable.
	Pinned, Settable string
}

func (l Lifecycle) PinnedParts() []string   { return strings.Fields(l.Pinned) }
func (l Lifecycle) SettableParts() []string { return strings.Fields(l.Settable) }

const (
	openShiftParts = "kubeconfig kubeadmin-password installer-state"
	cephAdminParts = "admin-keyring admin-config"
	cephClientKey  = "key"
	machineSSHKeys = "ssh-host-keys"
)

type Update uint8

const (
	_ Update = iota
	UpdateUnsupported
	UpdateConsumer
	UpdateDriver
	UpdateRotation
	UpdateNativeRelease
	UpdateNativeReleaseOrWorkerJoin
	UpdateScopedSettings
	UpdateGrowth
	UpdateCredentialRotation
	UpdateProtectedPublication
	UpdateProtectedRevision
	UpdateDeclaration
	UpdatePackageOrGit
)

var updateText = [...]string{"", "unsupported", "consumer", "driver", "rotation", "native release", "native release or worker join", "scoped settings", "growth", "credential rotation", "protected publication", "protected revision", "declaration", "package or Git"}

func (u Update) String() string { return enumText(updateText[:], int(u)) }

type Replace uint8

const (
	_ Replace = iota
	ReplaceUnsupported
	ReplaceClusterMember
	ReplaceAttended
)

var replaceText = [...]string{"", "unsupported", "cluster member", "attended"}

func (r Replace) String() string { return enumText(replaceText[:], int(r)) }

type Remove uint8

const (
	_ Remove = iota
	RemoveUnsupported
	RemoveOwnedMachine
	RemoveManagedLibvirt
	RemoveManaged
	RemoveVerifiedShutdown
	RemoveExclusiveLVM
	RemoveWithCluster
	RemoveVerifiedDisposition
	RemoveVerifiedWithdrawal
)

var removeText = [...]string{"", "unsupported", "owned VM, claim or physical OS", "managed libvirt", "managed", "verified shutdown", "exclusive LVM", "with cluster", "verified disposition", "verified withdrawal"}

func (r Remove) String() string { return enumText(removeText[:], int(r)) }

// RecoveryEvidence is what a recovery must hold for a kind before it can
// verify the object in place. A spec can still narrow it for one object.
type RecoveryEvidence uint8

const (
	_ RecoveryEvidence = iota
	RecoveryNone
	RecoveryReobserve
	RecoveryReceipt
	RecoveryBackup
)

var recoveryText = [...]string{"", "none", "reobserve", "publication receipt", "external backup"}

func (e RecoveryEvidence) String() string { return enumText(recoveryText[:], int(e)) }

func enumText(text []string, i int) string {
	if i <= 0 || i >= len(text) {
		return "invalid"
	}
	return text[i]
}

const unsupported = "unsupported"

func Contract(kind api.Kind) (Lifecycle, bool) {
	const no = unsupported
	switch kind {
	case api.Environment, api.BareMetalHost, api.EgressProfile, api.MachineNetworkConfig, api.MachineInstallProfile, api.Entitlement, api.LoadBalancer, api.OIDCProvider, api.LDAPServer, api.Addon, api.AddonContent, api.ReleasePath, api.SessionAccessPolicy:
		return Lifecycle{"", no, "consumer", UpdateConsumer, ReplaceUnsupported, "consumer", RemoveUnsupported, false, RecoveryNone, "", ""}, true
	case api.Machine:
		return Lifecycle{"verify claim allocate inventory provision", "backend", "identity", UpdateUnsupported, ReplaceClusterMember, "verified retry", RemoveOwnedMachine, true, RecoveryReobserve, "", machineSSHKeys}, true
	case api.MachineProvider:
		return Lifecycle{"provision verify", "libvirt", "backend", UpdateUnsupported, ReplaceUnsupported, "recheck", RemoveManagedLibvirt, false, RecoveryNone, "", ""}, true
	case api.Network:
		return Lifecycle{"provision declare", "libvirt", "libvirt or declaration", UpdateUnsupported, ReplaceUnsupported, "recheck", RemoveManagedLibvirt, false, RecoveryNone, "", ""}, true
	case api.MachineImage:
		return Lifecycle{"verify", "download", "digest", UpdateUnsupported, ReplaceUnsupported, "catalog", RemoveUnsupported, false, RecoveryNone, "", ""}, true
	case api.Secret:
		return Lifecycle{"verify generate enroll", "generated", "keyring", UpdateRotation, ReplaceUnsupported, "keyring", RemoveUnsupported, false, RecoveryNone, "", ""}, true
	case api.DNSServer, api.NTPServer, api.Proxy:
		return Lifecycle{"configure", "managed", "native", UpdateDriver, ReplaceUnsupported, "reobserve", RemoveManaged, false, RecoveryNone, "", ""}, true
	case api.Registry, api.ArtifactServer:
		return Lifecycle{"configure", "managed", "native", UpdateDriver, ReplaceUnsupported, "reobserve", RemoveManaged, true, RecoveryNone, "", ""}, true
	case api.OpenShiftCluster:
		return Lifecycle{"install join", "agent", "native", UpdateNativeReleaseOrWorkerJoin, ReplaceAttended, "checkpoints", RemoveVerifiedShutdown, true, RecoveryBackup, openShiftParts, openShiftParts}, true
	case api.CephCluster:
		return Lifecycle{"install", "cephadm", "native", UpdateNativeRelease, ReplaceAttended, "owned bootstrap", RemoveExclusiveLVM, true, RecoveryBackup, "", cephAdminParts}, true
	case api.CephReplication:
		return Lifecycle{"configure", "native", "native", UpdateUnsupported, ReplaceUnsupported, "reobserve", RemoveVerifiedWithdrawal, true, RecoveryNone, "", ""}, true
	case api.CephPlacementPolicy, api.CephPool, api.CephRBDImage, api.CephClient, api.CephFilesystem, api.CephSubvolume, api.CephObjectGateway, api.CephObjectUser, api.CephObjectBucket, api.CephNFSExport, api.CephSMBResource, api.CephNVMeoFSubsystem:
		change, pinned, settable := UpdateUnsupported, "", ""
		if kind == api.CephClient {
			pinned, settable = cephClientKey, cephClientKey
		}
		switch kind {
		case api.CephObjectBucket, api.CephObjectUser:
			change = UpdateScopedSettings
		case api.CephRBDImage, api.CephSubvolume:
			change = UpdateGrowth
		case api.CephObjectGateway:
			change = UpdateCredentialRotation
		}
		return Lifecycle{"configure", "native", "native", change, ReplaceUnsupported, "reobserve", RemoveWithCluster, true, RecoveryNone, pinned, settable}, true
	case api.GitServer:
		return Lifecycle{"configure verify", "managed grants", "adapter", UpdateCredentialRotation, ReplaceUnsupported, "attended", RemoveUnsupported, false, RecoveryBackup, "", ""}, true
	case api.GitRepository:
		return Lifecycle{"publish stage", "managed", "remote", UpdateProtectedPublication, ReplaceUnsupported, "verified history", RemoveUnsupported, false, RecoveryReceipt, "", ""}, true
	case api.GitOpsEngine:
		return Lifecycle{"verifyEngine", no, "native", UpdateUnsupported, ReplaceUnsupported, "recheck", RemoveUnsupported, false, RecoveryReobserve, "", ""}, true
	case api.GitOpsBinding:
		return Lifecycle{"authorize activate", "scoped", "native", UpdateProtectedRevision, ReplaceUnsupported, "recheck", RemoveUnsupported, false, RecoveryNone, "", ""}, true
	case api.Fleet:
		return Lifecycle{"verify", no, "declaration", UpdateDeclaration, ReplaceUnsupported, "recheck", RemoveUnsupported, false, RecoveryNone, "", ""}, true
	case api.AddonBinding:
		return Lifecycle{"ansible placeSecrets k8s direct bootstrap adopt reconcile", "package", "step", UpdatePackageOrGit, ReplaceUnsupported, "step evidence", RemoveVerifiedDisposition, false, RecoveryNone, "", ""}, true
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
	if c.Remove == RemoveUnsupported || c.Remove == RemoveWithCluster || s.Action == "join" || s.Action == "allocate" || s.Action == "inventory" || s.Action == "declare" || s.Action == "verify" {
		return fmt.Errorf("destroy.in-use: no independent removal for %s (%s)", s.Object, s.Action)
	}
	return nil
}
