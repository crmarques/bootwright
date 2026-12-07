package contextfs

import (
	"encoding/hex"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/controller/evidence"
	"github.com/crmarques/bootwright/internal/controller/prerequisites"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// controllerFailure is a controller-state refusal and the action that settles
// it, which belongs to the command that met it.
func controllerFailure(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}

const toolSourcesRemedy = "no command of this build frees a retained tool source, because it never retires one; run this context's controller stage on another controller host, " +
	"or start this host afresh: destroy every environment (bootwright destroy --context <name>), delete every context (bootwright context delete --name <name> --purge) " +
	"and delete every stored image (bootwright catalog media delete --name <image>) on it, then run bootwright uninstall --keep-packages and bootwright install"

// controllerVersionRemedy is the fresh install of a store whose controller
// record another version wrote. No command rebuilds the record alone, so the
// whole root goes once the contexts and the stored media it holds are deleted.
const controllerVersionRemedy = "with a build that reads it, destroy each environment (bootwright destroy --context <name>), delete each context " +
	"(bootwright context delete --name <name> --purge) and delete each stored image (bootwright catalog media delete --name <image>); " +
	"then run bootwright uninstall --discard-unreadable and bootwright install with this build, which never reads the controller record. " +
	"Recreate the contexts and media afterwards from your input directories and images with bootwright context init and bootwright catalog media add."

// ControllerRecordVersion is the private shared-host evidence format. It
// holds host identity, bindings, tool sources and areas, and reservations,
// whose keys an SSH-placed claim may qualify by its host's address and by its
// pinned host key.
// The setup receipt lives in the setup subtree.
const ControllerRecordVersion = 1

const (
	maxControllerState        = 4 << 20
	maxControllerToolSources  = 4096
	maxControllerStages       = 32
	maxControllerReservations = 256
)

type controllerHostRecord struct {
	Provider       string `json:"provider"`
	MachineID      string `json:"machineID"`
	ProductUUID    string `json:"productUUID"`
	FilesystemUUID string `json:"filesystemUUID"`
}

type controllerStateRecord struct {
	Version      int                                      `json:"version"`
	Host         controllerHostRecord                     `json:"host"`
	Bindings     []prerequisites.ControllerBinding        `json:"bindings"`
	ToolSources  []prerequisites.DependencySource         `json:"toolSources"`
	ToolAreas    []controllerBundleReservation            `json:"toolAreas"`
	Reservations []infrastructureservices.HostReservation `json:"reservations,omitempty"`
}

type controllerBundleReservation struct {
	ID              string         `json:"id"`
	Mode            string         `json:"mode"`
	DirectoryDevice uint64         `json:"directoryDevice"`
	DirectoryInode  uint64         `json:"directoryInode"`
	DirectoryBirth  string         `json:"directoryBirth"`
	Owner           *toolAreaOwner `json:"owner,omitempty"`
	EmptyOnly       bool           `json:"emptyOnly,omitempty"`
}

type toolAreaOwner struct {
	Context     string `json:"context"`
	OwnershipID string `json:"ownershipId"`
}

func (o *toolAreaOwner) valid() bool {
	return o != nil && contextName(o.Context) && identifier(o.OwnershipID, "ctx-")
}

func (r controllerBundleReservation) valid() bool {
	if !validControllerDigest(r.ID) || !validDirectoryBinding(r.DirectoryDevice, r.DirectoryInode, r.DirectoryBirth) {
		return false
	}
	if r.EmptyOnly {
		return r.Mode == retiringArea && r.Owner.valid()
	}
	switch r.Mode {
	case "reserved":
		return r.DirectoryInode == 0 && r.Owner.valid()
	case "attributed":
		return r.DirectoryInode != 0 && r.Owner.valid()
	case "sealed":
		return r.DirectoryInode != 0 && r.Owner == nil
	case retiringArea:
		return r.DirectoryInode != 0 && (r.Owner == nil || r.Owner.valid())
	default:
		return false
	}
}

// controllerRecord takes the tool area reservations explicitly, so a
// publication that changes another part of the record cannot silently drop the
// attribution that proves this store owns its area directories.
func controllerRecord(value prerequisites.HostState, areas []controllerBundleReservation) controllerStateRecord {
	held := slices.Clone(areas)
	if held == nil {
		held = []controllerBundleReservation{}
	}
	sources := slices.Clone(value.ToolSources)
	if sources == nil {
		sources = []prerequisites.DependencySource{}
	}
	bindings := slices.Clone(value.Bindings)
	if bindings == nil {
		bindings = []prerequisites.ControllerBinding{}
	}
	return controllerStateRecord{Version: ControllerRecordVersion, Host: controllerHostRecord{value.Host.Provider(), value.Host.MachineID(), value.Host.ProductUUID(), value.Host.FilesystemUUID()}, Bindings: bindings, ToolSources: sources, ToolAreas: held, Reservations: value.Reservations}
}

func decodeControllerRecord(data []byte) (prerequisites.HostState, []controllerBundleReservation, error) {
	var record controllerStateRecord
	if err := decodeRecord(data, maxControllerState, &record); err != nil {
		return prerequisites.HostState{}, nil, err
	}
	if record.Version != ControllerRecordVersion {
		return prerequisites.HostState{}, nil, contexts.StateErrorWithRemediation(
			"controller evidence version "+strconv.Itoa(record.Version)+" is unsupported: this build reads version "+strconv.Itoa(ControllerRecordVersion)+" only and converts none",
			controllerVersionRemedy)
	}
	host, err := evidence.NewInstalledHostIdentity(record.Host.Provider, record.Host.MachineID, record.Host.ProductUUID, record.Host.FilesystemUUID)
	if err != nil {
		return prerequisites.HostState{}, nil, state("controller host evidence is malformed")
	}
	if record.ToolAreas == nil {
		return prerequisites.HostState{}, nil, state("controller tool areas are missing")
	}
	value := prerequisites.HostState{Host: host, Bindings: record.Bindings, ToolSources: record.ToolSources, Reservations: record.Reservations}
	if err := validateControllerState(value, record.ToolAreas); err != nil {
		return prerequisites.HostState{}, nil, err
	}
	return value, record.ToolAreas, nil
}

func cloneControllerState(value prerequisites.HostState) prerequisites.HostState {
	value.Bindings = slices.Clone(value.Bindings)
	value.ToolSources = slices.Clone(value.ToolSources)
	value.Reservations = slices.Clone(value.Reservations)
	for index := range value.Reservations {
		value.Reservations[index].Keys = slices.Clone(value.Reservations[index].Keys)
	}
	return value
}

func validControllerDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}

func controllerToken(value string) bool {
	if value == "" || len(value) > 256 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._+-:/@", c)) {
			return false
		}
	}
	return true
}

func controllerURL(value string, local bool) bool {
	if value == "" || len(value) > maxPath {
		return false
	}
	for _, c := range value {
		if c <= 32 || c >= 127 {
			return false
		}
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	if local && parsed.Scheme == "file" {
		return parsed.Host == "" && canonicalPath(parsed.Path)
	}
	return (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.Host == strings.ToLower(parsed.Host)
}

func validateControllerSources(values []prerequisites.DependencySource, maximum int) error {
	if values == nil || len(values) > maximum {
		return state("controller source count is invalid")
	}
	previous := ""
	for _, value := range values {
		if !controllerToken(value.ID) || value.ID <= previous || !controllerURL(value.URL, true) || !validControllerDigest(value.SHA256) || value.Bytes <= 0 || value.Bytes > 4<<30 {
			return state("controller source identity or acquisition bound is invalid")
		}
		previous = value.ID
	}
	return nil
}

func validateControllerState(value prerequisites.HostState, areas []controllerBundleReservation) error {
	if !value.Host.Valid() {
		return state("controller host evidence is invalid")
	}
	if err := validateControllerSources(value.ToolSources, maxControllerToolSources); err != nil {
		return err
	}
	if err := validateControllerReservations(value.Reservations); err != nil {
		return err
	}
	if len(areas) > maxControllerBundles {
		return state("controller tool areas exceed their bounds")
	}
	previous := ""
	for _, area := range areas {
		if area.ID <= previous || !area.valid() {
			return state("controller tool area reservation is invalid")
		}
		previous = area.ID
	}
	return validateControllerBindings(value, areas)
}

func validateControllerBindings(value prerequisites.HostState, areas []controllerBundleReservation) error {
	hostDigest, _ := value.Host.PrivateDigest()
	if value.Bindings == nil || len(value.Bindings) > maxContexts {
		return state("controller binding count is invalid")
	}
	previous := ""
	for _, binding := range value.Bindings {
		if !contextName(binding.Context) || binding.Context <= previous || !contextName(binding.Machine) || binding.HostDigest != hostDigest {
			return state("controller binding identity is invalid")
		}
		if binding.Tools != "" && !slices.ContainsFunc(areas, func(area controllerBundleReservation) bool { return area.ID == binding.Tools && area.Mode == "sealed" }) {
			return state("controller binding names a tool area this host does not hold sealed")
		}
		previous = binding.Context
	}
	return nil
}

func validateControllerReferences(value prerequisites.HostState, registry contexts.Registry) error {
	for _, binding := range value.Bindings {
		if !slices.ContainsFunc(registry.Contexts, func(record contexts.Record) bool {
			return record.Name == binding.Context && record.Mode != contexts.Initializing
		}) {
			return state("controller binding references an absent context")
		}
	}
	return nil
}

// validateControllerReservations keeps the stored claim set canonical and one
// key to one context. The wildcard socket relation is enforced where a claim
// is published.
func validateControllerReservations(values []infrastructureservices.HostReservation) error {
	if len(values) > maxControllerReservations {
		return state("controller host reservations exceed their bound")
	}
	previous := [3]string{}
	claimed := map[string]string{}
	for _, reservation := range values {
		if !contextName(reservation.Context) || !contextName(reservation.Kind) || !contextName(reservation.Service) || reservation.ObjectKind != "" && (!objectKindName(reservation.ObjectKind) || infrastructureservices.ClaimKindNamesObject(reservation.Kind)) {
			return state("controller host reservation identity is invalid")
		}
		current := [3]string{reservation.Context, reservation.Kind, reservation.Service}
		if current[0] < previous[0] || current[0] == previous[0] && (current[1] < previous[1] || current[1] == previous[1] && current[2] <= previous[2]) {
			return state("controller host reservations are unordered or duplicated")
		}
		previous = current
		if len(reservation.Keys) == 0 || len(reservation.Keys) > infrastructureservices.MaxPublishedReservationKeys {
			return state("controller host reservation key count is invalid")
		}
		if !slices.IsSorted(reservation.Keys) {
			return state("controller host reservation keys are unordered")
		}
		for _, key := range reservation.Keys {
			if !controllerToken(key) {
				return state("controller host reservation key is invalid")
			}
			// A shared claim records that a resource is still in use rather
			// than who owns it, so several contexts may hold the same key.
			if reservation.Shared {
				continue
			}
			if owner, taken := claimed[key]; taken && owner != reservation.Context {
				return state("controller host reservation key is claimed by two contexts")
			}
			claimed[key] = reservation.Context
		}
		if len(slices.Compact(slices.Clone(reservation.Keys))) != len(reservation.Keys) {
			return state("controller host reservation keys must be unique")
		}
	}
	return nil
}

func objectKindName(value string) bool {
	if len(value) > 63 || value[0] < 'A' || value[0] > 'Z' {
		return false
	}
	for _, c := range []byte(value) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// maxControllerBundles bounds the tool areas a controller record holds.
const maxControllerBundles = 16

// toolAreasName is the controller directory's tool area parent.
const toolAreasName = "tools"

// retiringArea marks an area whose retirement began: its entry outlives its
// directory, so a crash leaves an entry the next retirement finishes rather
// than a directory no record explains.
const retiringArea = "retiring"

// heldAreas is what a view tells the controller stage about the tool areas
// this record holds; an area being retired is no longer held.
func heldAreas(areas []controllerBundleReservation) []prerequisites.HeldArea {
	held := make([]prerequisites.HeldArea, 0, len(areas))
	for _, area := range areas {
		if area.Mode != retiringArea {
			held = append(held, prerequisites.HeldArea{ID: area.ID})
		}
	}
	return held
}
