package operationstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	MaxIndexBytes     = 256 << 10
	MaxOperationBytes = 1 << 20
	MaxPlanBytes      = 10 << 20
	MaxAttemptBytes   = 64 << 10
	MaxOperations     = 1024
	MaxBindings       = 64
	maxTimestamp      = 32
	maxIdentifier     = 256
)

// MaxEntries bounds every directory and record of one operation area, the
// index included; the area refuses a write past it.
const MaxEntries = 12288

// ReservedEntries is what admission leaves free beyond the first passes the
// removal room holds, for the index and later attempts and resolutions.
const ReservedEntries = 1024

// FirstPassEntries counts the operation directory and its four entries plus
// three per attempted block. Logs live in a separate area.
func FirstPassEntries(plan reconciliation.Plan) int {
	return 5 + 3*len(plan.Blocks)
}

// AdmissionEntries is what the area must hold free to admit an operation of
// plan: an apply its own first pass and its removal room; a removal its
// first pass and one entry more.
func AdmissionEntries(plan reconciliation.Plan) int {
	if plan.Verb == reconciliation.Destroy {
		return FirstPassEntries(plan) + 1
	}
	return FirstPassEntries(plan) + RoomOf(RemovalBlocks(plan), 0).Entries
}

// AdmissionOperations is how many operation directories admission keeps
// free: an apply its own and RemovalDirectories, a removal its own.
func AdmissionOperations(plan reconciliation.Plan) int {
	if plan.Verb == reconciliation.Destroy {
		return 1
	}
	return 1 + RemovalDirectories()
}

// MaxBytes bounds the bytes one context's operation area holds in its records.
// The Workspace area refuses a write that would take it past them, and
// admission keeps what a new operation needs within them.
const MaxBytes = 160 << 20

// ReservedBytes is what the removal room holds beyond the plans and first
// passes of its two removals: their operation records, the index and later
// records. Logs and adapter output lie in the log area.
const ReservedBytes = 24 << 20

// FirstPassBlockBytes is what one removal block's first pass may write.
const FirstPassBlockBytes = 32 << 10

// AdmissionBytes is what the area must hold free to admit an operation of
// plan: an apply the room of a removal whose plan encodes in registration
// bytes, a removal the registration bytes it writes.
func AdmissionBytes(plan reconciliation.Plan, registration int) int64 {
	if plan.Verb == reconciliation.Destroy {
		return int64(registration)
	}
	return RoomOf(RemovalBlocks(plan), registration).Bytes
}

type Index struct {
	Version      int        `json:"version"`
	Current      string     `json:"current"`
	Update       string     `json:"update,omitempty"`
	Summary      string     `json:"summary,omitempty"`
	Executable   Executable `json:"executable"`
	SchemaDigest string     `json:"schemaDigest"`
}

// storeSchemaDigest names the record set the index opens; a new layout moves it.
func storeSchemaDigest() string {
	digest := sha256.Sum256([]byte("bootwright.lifecycle-store.window-b.writer-stamp-v1"))
	return hex.EncodeToString(digest[:])
}

type Executable struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	SHA256   string `json:"sha256"`
	Modified bool   `json:"modified"`
}

func SameBinary(recorded, running Executable) bool {
	return recorded.SHA256 != "" && recorded.SHA256 == running.SHA256
}

func BuildIdentity(e Executable) string {
	label := e.Version
	if e.Commit != "" {
		if label == "" {
			label = "devel"
		}
		label += " (" + e.Commit + ")"
	}
	return label
}

func RegisteringIdentity(e Executable) string {
	label := BuildIdentity(e)
	if e.SHA256 != "" {
		return strings.TrimSpace(label + " sha256:" + e.SHA256)
	}
	return label
}

type earlierExecutable struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func (e earlierExecutable) identity() Executable {
	return Executable{Version: e.Version, Commit: e.Commit}
}

// Build is the build that ran one attempt or resolution; the operation keeps naming its registering build.
type Build struct {
	AutomationDigest string     `json:"automationDigest"`
	ContentDigest    string     `json:"contentDigest"`
	Executable       Executable `json:"executable"`
}

// OperationVersion is the operation record every registration writes and the
// only one this build reads; each names the closure its effects ran in.
const (
	OperationVersion   = 1
	IndexVersion       = 1
	BlockRecordVersion = 1
	AttemptVersion     = 1
)

// Closure is the controller runtime closure an operation registered with: its
// identity over the runtime lock and interpreter ABI, and the ABI and
// ansible-core release a refusal names for the runtime a continuation needs.
type Closure struct {
	Digest  string `json:"digest"`
	Python  string `json:"python"`
	Ansible string `json:"ansible"`
}

// maxRelease bounds each release a closure names, as the runtime lock
// bounds its ansible-core release.
const maxRelease = 80

var (
	closureABI     = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	closureRelease = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
)

// Operation binds an operation to everything a continuation must re-prove
// before it does work: the exact context, input, plan, implementations,
// executable and execution closure that registered it.
type Operation struct {
	Version              int                           `json:"version"`
	ID                   string                        `json:"id"`
	Verb                 reconciliation.Verb           `json:"verb"`
	Context              string                        `json:"context"`
	OwnershipID          string                        `json:"ownershipId"`
	Revision             string                        `json:"revision"`
	PlanDigest           string                        `json:"planDigest"`
	AutomationDigest     string                        `json:"automationDigest"`
	Contracts            map[string]string             `json:"contracts"`
	Executable           Executable                    `json:"executable"`
	Closure              *Closure                      `json:"closure,omitempty"`
	PreviousPublished    string                        `json:"previousPublished"`
	Invocation           int                           `json:"invocation,omitempty"`
	Source               string                        `json:"source"`
	Replaces             string                        `json:"replaces,omitempty"`
	Stage                *Stage                        `json:"stage,omitempty"`
	DeferredSourceProofs []string                      `json:"deferredSourceProofs,omitempty"`
	Predecessor          string                        `json:"predecessor,omitempty"`
	Restores             string                        `json:"restores,omitempty"`
	Bindings             []string                      `json:"bindings"`
	Rebound              map[string]string             `json:"rebound,omitempty"`
	Update               *UpdateMember                 `json:"update,omitempty"`
	State                reconciliation.OperationState `json:"state"`
	LogFault             bool                          `json:"logFault"`
	Created              string                        `json:"created"`
	Updated              string                        `json:"updated"`
}

type BlockRecord struct {
	Version  int                       `json:"version"`
	Block    string                    `json:"block"`
	State    reconciliation.BlockState `json:"state"`
	Attempts int                       `json:"attempts"`
}

// Attempt records one effect attempt, or a resolution when Resolution is
// positive. Preparation is the before-state published before the host could
// change; its presence tells recovery the attempt may have installed something.
type Attempt struct {
	Version     int                        `json:"version"`
	Block       string                     `json:"block"`
	Number      int                        `json:"number"`
	Resolution  int                        `json:"resolution"`
	Invocation  int                        `json:"invocation"`
	Removal     bool                       `json:"removal,omitempty"`
	Phase       string                     `json:"phase"`
	Outcome     reconciliation.Outcome     `json:"outcome"`
	Effect      reconciliation.EffectState `json:"effect"`
	Evidence    json.RawMessage            `json:"evidence"`
	Preparation json.RawMessage            `json:"preparation,omitempty"`
	Failure     *ObservationFailure        `json:"failure,omitempty"`
	Warnings    []Warning                  `json:"warnings,omitempty"`
	Renewed     []string                   `json:"renewed,omitempty"`
	Build       Build                      `json:"build"`
	Started     string                     `json:"started"`
	Updated     string                     `json:"updated"`
}

// ObservationFailure is the first diagnostic of an unknown resolution's
// observation that could not run, or of an attempt that did not complete.
type ObservationFailure struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Remediation string `json:"remediation,omitempty"`
}

type Warning struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Object  *WarningObject `json:"object,omitempty"`
}

type WarningObject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

const (
	MaxWarnings       = 16
	MaxWarningMessage = 1024
	maxWarningObject  = 253
)

// Bounds of an ObservationFailure's fields, in bytes.
const (
	MaxFailureCode = 64
	MaxFailureText = 1024
)

func encode(value any, maximum int) ([]byte, error) {
	data, err := canonicaljson.Encode(value, canonicaljson.Line)
	if err != nil || len(data)-1 >= maximum {
		return nil, boundError("lifecycle record exceeds its encoding limit")
	}
	return data, nil
}

// decode accepts only the exact canonical encoding of the record type, so a
// reader and a writer can never disagree about what a stored operation says.
func decode(data []byte, maximum int, target any) error {
	return decodeUnder(data, maximum, target, nil)
}

func decodeUnder(data []byte, maximum int, target any, running *Executable) error {
	return decodeOwned(data, maximum, target, running, nil)
}

func decodeOwned(data []byte, maximum int, target any, running *Executable, owner func() (Build, bool)) error {
	if len(data) == 0 || len(data) > maximum || !utf8.Valid(data) {
		return recordError("lifecycle record exceeds its bounds or encoding")
	}
	switch err := canonicaljson.DecodeClosed(data, target); {
	case errors.Is(err, canonicaljson.ErrTrailing):
		return recordError("lifecycle record contains trailing data")
	case err != nil:
		return unsupportedRecord(data, "lifecycle record is malformed or unsupported", target, running, owner, onlyUnknownMembers(data, target))
	}
	canonical, err := encode(target, maximum)
	if err != nil {
		return err
	}
	if !bytes.Equal(canonical, data) {
		return unsupportedRecord(data, "lifecycle record is not canonical", target, running, owner, false)
	}
	if _, moved := movedVersion(data, target); moved {
		return unsupportedRecord(data, "lifecycle record version is unsupported", target, running, owner, false)
	}
	return nil
}

func (s *Store) decodeIn(ctx context.Context, id string, data []byte, maximum int, target any) error {
	return decodeOwned(data, maximum, target, s.running, func() (Build, bool) {
		operation, found, err := s.area.Read(ctx, s.operationPath(id), MaxOperationBytes)
		if err != nil || !found {
			return Build{}, false
		}
		return operationWriter(operation)
	})
}

func movedVersion(data []byte, target any) (string, bool) {
	raw, found := recordMember(data, "version")
	if !found {
		return "", false
	}
	var kind string
	var current int
	switch target.(type) {
	case *Index:
		kind, current = "index", IndexVersion
	case *Operation, *operationRegistration:
		kind, current = "operation", OperationVersion
	case *operationStatus:
		kind, current = "operation status", operationStatusVersion
	case *BlockRecord:
		kind, current = "block record", BlockRecordVersion
	case *Attempt:
		kind, current = "attempt record", AttemptVersion
	case *journalEvent:
		kind, current = "journal event", JournalVersion
	case *journalHorizon:
		kind, current = "journal horizon", JournalVersion
	case *RootReset:
		kind, current = "root reset record", RootResetVersion
	case *Suspension:
		var version string
		if canonicaljson.Decode(raw, &version, canonicaljson.Bare) != nil || version == SuspensionVersion ||
			len(version) > maxIdentifier || !utf8.ValidString(version) {
			return "", false
		}
		return "sign-on suspension version " + strconv.Quote(version), true
	default:
		return "", false
	}
	var version int
	if canonicaljson.Decode(raw, &version, canonicaljson.Bare) != nil || version == current {
		return "", false
	}
	return kind + " version " + strconv.Itoa(version), true
}

const damagedRecordRemedy = "report the refusal with the unreadable record, then delete the context with bootwright context delete --name <context> --purge, adding --allow-orphans unless its evidence is pristine"

const laterBuildRemedy = "if a later build wrote the record, continue or remove the operation with that build; otherwise " + damagedRecordRemedy

func onlyUnknownMembers(data []byte, target any) bool {
	return json.Unmarshal(data, reflect.New(reflect.TypeOf(target).Elem()).Interface()) == nil
}

type unreadableRegistration struct {
	error
	executable Executable
}

func (r unreadableRegistration) Unwrap() error { return r.error }

func RegisteringBuildHint(err error) Executable {
	var registration unreadableRegistration
	if errors.As(err, &registration) {
		return registration.executable
	}
	return Executable{}
}

// An unreadable record cannot direct the operator back to status, which needs
// the same record. Its unambiguous writer, or else its operation's registering
// build, is a recovery hint only: no other format is read or adopted.
func unsupportedRecord(data []byte, message string, target any, running *Executable, owner func() (Build, bool), unknown bool) (refusal error) {
	version, moved := movedVersion(data, target)
	writes := "the build that writes " + version
	damaged := damagedRecordRemedy
	if moved {
		message += "; it carries " + version
	} else if unknown {
		damaged = laterBuildRemedy
	}
	writer, identified := recordWriter(data, target)
	registering := false
	if !identified && owner != nil {
		writer, identified = owner()
		registering = identified
	}
	if !identified {
		if moved {
			return operationsRecordUnsupported.Fail(message, "continue or remove the operation with "+writes)
		}
		return operationsRecordUnsupported.Fail(message, damaged)
	}
	named := buildName(writer)
	this := running != nil && SameBinary(writer.Executable, *running)
	switch target.(type) {
	case *Operation, *operationRegistration:
		defer func() { refusal = unreadableRegistration{error: refusal, executable: writer.Executable} }()
	}
	switch {
	case this && !registering:
		return operationsRecordUnsupported.Fail(message+"; it names "+named+", this executable", damagedRecordRemedy)
	case this && moved:
		return operationsRecordUnsupported.Fail(message+"; its operation names "+named+", this executable, as its registering build", "continue or remove this operation with "+writes)
	case this:
		return operationsRecordUnsupported.Fail(message+"; its operation names "+named+", this executable, as its registering build", damaged)
	case registering && moved:
		return operationsRecordUnsupported.Fail(message+"; its operation names "+named+" as its registering build", "continue or remove this operation with "+named+", which registered it, or with "+writes)
	case registering:
		return operationsRecordUnsupported.Fail(message+"; its operation names "+named+" as its registering build", "continue or remove this operation with "+named+", which registered it")
	}
	return operationsRecordUnsupported.Fail(message+"; "+named+" wrote it", "continue or remove this operation with "+named+", which reads the record")
}

func recordWriter(data []byte, target any) (Build, bool) {
	switch target.(type) {
	case *Operation, *operationRegistration, *Index, *journalEvent, *journalHorizon:
		return operationWriter(data)
	}
	return recordBuild(data)
}

func operationWriter(data []byte) (Build, bool) {
	var executable Executable
	raw, found := recordMember(data, "executable")
	if !found {
		return Build{}, false
	}
	if canonicaljson.Decode(raw, &executable, canonicaljson.Bare) == nil {
		return Build{Executable: executable}, validExecutable(executable)
	}
	var hint earlierExecutable
	if canonicaljson.Decode(raw, &hint, canonicaljson.Bare) != nil {
		return Build{}, false
	}
	executable = hint.identity()
	return Build{Executable: executable}, executable != (Executable{}) && validSourceStamp(executable)
}

func validateIndex(index Index) error {
	if index.Version != IndexVersion {
		return recordError("lifecycle index version is unsupported")
	}
	if index.Current != "" && !reconciliation.ValidOperationID(index.Current) {
		return recordError("lifecycle index names an invalid operation")
	}
	if index.Summary != "" && !validDigest(index.Summary) {
		return recordError("lifecycle index names an invalid history summary")
	}
	if !validExecutable(index.Executable) || !validDigest(index.SchemaDigest) {
		return recordError("lifecycle index has no valid writer and schema stamp")
	}
	if index.Update != "" && (index.Current == "" || !reconciliation.ValidOperationID(index.Update) || index.Update == index.Current) {
		return recordError("lifecycle index names an invalid update")
	}
	return nil
}

func validateOperation(operation Operation) error {
	if operation.Version != OperationVersion {
		return recordError("lifecycle operation version is unsupported")
	}
	if operation.Contracts == nil || len(operation.Contracts) > reconciliation.MaxBlocks {
		return recordError("lifecycle operation execution contracts are missing or exceed their bound")
	}
	for implementation, digest := range operation.Contracts {
		decoded, err := hex.DecodeString(digest)
		if !reconciliation.ValidSegment(implementation) || err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != digest {
			return recordError("lifecycle operation execution contract is invalid")
		}
	}
	if err := validateClosure(operation.Closure); err != nil {
		return err
	}
	if !reconciliation.ValidOperationID(operation.ID) {
		return recordError("lifecycle operation identity is invalid")
	}
	if !reconciliation.ValidContextOwnershipID(operation.OwnershipID) {
		return recordError("lifecycle operation context ownership identity is invalid")
	}
	if operation.Verb != reconciliation.Apply && operation.Verb != reconciliation.Destroy && operation.Verb != reconciliation.Update {
		return recordError("lifecycle operation verb is invalid")
	}
	if err := validateUpdate(operation); err != nil {
		return err
	}
	if !reconciliation.ValidOperationState(operation.State) {
		return recordError("lifecycle operation state is invalid")
	}
	if err := validateOperationLinks(operation); err != nil {
		return err
	}
	for _, value := range []string{operation.Context, operation.Revision, operation.PlanDigest, operation.AutomationDigest} {
		if value == "" || len(value) > maxIdentifier {
			return recordError("lifecycle operation identity fields are incomplete")
		}
	}
	if !reconciliation.ValidInputRevision(operation.Revision) {
		return recordError("lifecycle operation names no valid input revision")
	}
	if !validExecutable(operation.Executable) {
		return recordError("lifecycle operation executable identity is invalid")
	}
	if operation.Bindings == nil || len(operation.Bindings) > MaxBindings || !slices.IsSorted(operation.Bindings) {
		return recordError("lifecycle operation bindings must be a bounded ordered set")
	}
	for _, binding := range operation.Bindings {
		if binding == "" || len(binding) > maxIdentifier {
			return recordError("lifecycle operation binding identity is invalid")
		}
	}
	if len(slices.Compact(slices.Clone(operation.Bindings))) != len(operation.Bindings) {
		return recordError("lifecycle operation bindings must be unique")
	}
	if err := validateRebound(operation); err != nil {
		return err
	}
	return validateTimestamps(operation.Created, operation.Updated)
}

func validateOperationLinks(operation Operation) error {
	if p := operation.PreviousPublished; p != "" && (!reconciliation.ValidOperationID(p) || p == operation.ID) {
		return recordError("the previous published operation is invalid")
	}
	if operation.Invocation < 0 || operation.Invocation > MaxJournalSequence {
		return recordError("the journal admission of the operation is invalid")
	}
	if operation.Source != "" && !reconciliation.ValidOperationID(operation.Source) {
		return recordError("lifecycle operation source is invalid")
	}
	if operation.Verb == reconciliation.Destroy && operation.Source == "" {
		return recordError("a destroy operation requires the applied operation it removes")
	}
	if err := validateDeferredSourceProofs(operation.Verb, operation.DeferredSourceProofs); err != nil {
		return err
	}
	if operation.Replaces != "" && (operation.Verb != reconciliation.Destroy || !reconciliation.ValidOperationID(operation.Replaces) || operation.Replaces == operation.ID || operation.Replaces == operation.Source) {
		return recordError("lifecycle operation replacement is invalid")
	}
	if operation.Predecessor != "" && (operation.Verb != reconciliation.Apply || !reconciliation.ValidOperationID(operation.Predecessor) || operation.Predecessor == operation.ID) {
		return recordError("lifecycle operation predecessor is invalid")
	}
	if operation.Restores != "" && (operation.Predecessor == "" || !reconciliation.ValidOperationID(operation.Restores) || operation.Restores == operation.ID || operation.Restores == operation.Predecessor) {
		return recordError("lifecycle operation restore is invalid")
	}
	return validateStage(operation.Verb, operation.Stage)
}

func validateRebound(operation Operation) error {
	if len(operation.Rebound) == 0 {
		return nil
	}
	if operation.Verb != reconciliation.Destroy && operation.Restores == "" || len(operation.Rebound) > MaxBindings {
		return recordError("only a removal or a restore records the bindings its rebinds replaced")
	}
	for replaced, issued := range operation.Rebound {
		if replaced == "" || issued == "" || len(replaced) > maxIdentifier || len(issued) > maxIdentifier || replaced == issued || !slices.Contains(operation.Bindings, issued) {
			return recordError("a rebind names an invalid binding or one its operation does not record")
		}
		steps := 0
		for next, found := operation.Rebound[issued]; found && steps <= len(operation.Rebound); next, found = operation.Rebound[next] {
			steps++
		}
		if steps > len(operation.Rebound) {
			return recordError("the rebinds an operation records replace one another in a cycle")
		}
	}
	return nil
}

type Stage struct {
	Floor     reconciliation.Stage `json:"floor,omitempty"`
	Clusters  []string             `json:"clusters,omitempty"`
	Objects   []string             `json:"objects,omitempty"`
	TakenBack []string             `json:"takenBack"`
	KeptPower []KeptPower          `json:"keptPower,omitempty"`
}

type KeptPower struct {
	Block   string `json:"block"`
	Machine string `json:"machine"`
	Power   string `json:"power"`
}

const (
	PoweredOff = "off"
	PoweredOn  = "on"
	Reachable  = "reachable"
)

func validateStage(verb reconciliation.Verb, stage *Stage) error {
	if stage == nil {
		return nil
	}
	if verb != reconciliation.Destroy || stage.Floor != "" && !reconciliation.ValidFloor(stage.Floor) {
		return recordError("lifecycle operation stage is invalid")
	}
	if err := validateSeed(stage); err != nil {
		return err
	}
	if len(stage.TakenBack) == 0 || len(stage.TakenBack) > reconciliation.MaxBlocks || !slices.IsSorted(stage.TakenBack) ||
		len(slices.Compact(slices.Clone(stage.TakenBack))) != len(stage.TakenBack) {
		return recordError("a staged destroy's taken-back steps must form a bounded ordered set")
	}
	if len(stage.Clusters) != 0 && !reconciliation.NarrowsToClusters(stage.Floor) || len(stage.Clusters) > reconciliation.MaxBlocks ||
		!slices.IsSorted(stage.Clusters) || len(slices.Compact(slices.Clone(stage.Clusters))) != len(stage.Clusters) ||
		slices.ContainsFunc(stage.Clusters, func(name string) bool { return !reconciliation.ValidSegment(name) }) {
		return recordError("a staged destroy's clusters must form a bounded ordered set under the clusters, add-ons or machines floor")
	}
	for _, block := range stage.TakenBack {
		if !reconciliation.ValidSegment(block) {
			return recordError("a staged destroy's taken-back steps name an invalid block")
		}
	}
	if len(stage.KeptPower) > reconciliation.MaxBlocks || !slices.IsSortedFunc(stage.KeptPower, func(x, y KeptPower) int { return strings.Compare(x.Block, y.Block) }) {
		return recordError("a staged destroy's kept power targets must form a bounded ordered set")
	}
	for index, target := range stage.KeptPower {
		if !reconciliation.ValidSegment(target.Block) || !reconciliation.ValidSegment(target.Machine) || !slices.Contains([]string{PoweredOff, PoweredOn, Reachable}, target.Power) ||
			index != 0 && stage.KeptPower[index-1].Block == target.Block {
			return recordError("a staged destroy's kept power target is invalid")
		}
	}
	return nil
}

func validateSeed(stage *Stage) error {
	if (stage.Floor != "") == (len(stage.Objects) != 0) {
		return recordError("a staged destroy's seed must be exactly one of a floor or objects")
	}
	if len(stage.Objects) != 0 && len(stage.Clusters) != 0 {
		return recordError("a staged destroy seeded by objects names no clusters")
	}
	if len(stage.Objects) > reconciliation.MaxBlocks || !slices.IsSorted(stage.Objects) || len(slices.Compact(slices.Clone(stage.Objects))) != len(stage.Objects) ||
		slices.ContainsFunc(stage.Objects, func(object string) bool { return !reconciliation.ValidObjectSeed(object) }) {
		return recordError("a staged destroy's objects must form a bounded ordered set of Kind/name")
	}
	return nil
}

func checkStage(operation Operation, plan reconciliation.Plan) error {
	if operation.Stage == nil {
		for _, block := range plan.Blocks {
			if block.Inverse != nil && len(block.Inverse.KeptHosts) != 0 {
				return recordError("only a staged destroy keeps the hosts of a step it takes back")
			}
		}
		return nil
	}
	for _, block := range plan.Blocks {
		if _, held := slices.BinarySearch(operation.Stage.TakenBack, block.ID); !held && !reconciliation.IsStopGate(block.BlockDefinition) {
			return recordError("a staged destroy's plan holds a step its taken-back set does not name")
		}
		if block.Inverse == nil {
			continue
		}
		for _, machine := range block.Inverse.KeptHosts {
			if !slices.ContainsFunc(operation.Stage.KeptPower, func(target KeptPower) bool { return target.Machine == machine }) {
				return recordError("a staged destroy keeps a host no kept power target proves")
			}
		}
	}
	return nil
}

func validateDeferredSourceProofs(verb reconciliation.Verb, proofs []string) error {
	if len(proofs) > 0 && (verb != reconciliation.Destroy || len(proofs) > reconciliation.MaxBlocks ||
		!slices.IsSorted(proofs) || len(slices.Compact(slices.Clone(proofs))) != len(proofs)) {
		return recordError("deferred destroy source proofs must form a bounded ordered set")
	}
	for _, block := range proofs {
		if !reconciliation.ValidSegment(block) {
			return recordError("deferred destroy source proof names an invalid block")
		}
	}
	return nil
}

// validateRegistration holds a new operation to the record version this build
// writes, so every registration names the closure its effects run in.
func validateRegistration(operation Operation) error {
	if operation.Version != OperationVersion {
		return defectError("a lifecycle operation registers only at the current record version")
	}
	if operation.Verb == reconciliation.Apply {
		if operation.Source != "" || operation.Replaces != "" {
			return defectError("an apply registers with no removal source or replacement")
		}
		if operation.Restores != "" && operation.Predecessor == "" {
			return defectError("a restoring apply registers with an apply predecessor")
		}
	}
	return validateOperation(operation)
}

// validateClosure admits only a closure a registration could have taken from
// a validated resolution, so what a refusal names is a digest and two releases
// rather than text a record smuggled in.
func validateClosure(closure *Closure) error {
	if closure == nil {
		return recordError("lifecycle operation names no execution closure")
	}
	decoded, err := hex.DecodeString(closure.Digest)
	if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != closure.Digest {
		return recordError("lifecycle operation execution closure identity is invalid")
	}
	if len(closure.Python) > maxRelease || len(closure.Ansible) > maxRelease || !closureABI.MatchString(closure.Python) || !closureRelease.MatchString(closure.Ansible) {
		return recordError("lifecycle operation execution closure releases are invalid")
	}
	return nil
}

func validateBlock(record BlockRecord) error {
	if record.Version != BlockRecordVersion || !reconciliation.ValidSegment(record.Block) {
		return recordError("lifecycle block record identity is invalid")
	}
	if !reconciliation.ValidBlockState(record.State) {
		return recordError("lifecycle block record state is invalid")
	}
	if record.Attempts < 0 || record.Attempts > reconciliation.MaxAttempt {
		return recordError("lifecycle block attempt count is out of range")
	}
	return nil
}

func validateAttempt(record Attempt) error {
	if record.Version != AttemptVersion || !reconciliation.ValidSegment(record.Block) {
		return recordError("lifecycle attempt identity is invalid")
	}
	if _, err := reconciliation.FormatNumber(record.Number); err != nil {
		return err
	}
	if record.Invocation < 0 || record.Invocation > MaxJournalSequence {
		return recordError("the journal admission of the attempt or resolution is invalid")
	}
	if record.Resolution != 0 {
		if _, err := reconciliation.FormatNumber(record.Resolution); err != nil {
			return err
		}
	}
	if record.Phase != "running" && record.Phase != "observed" {
		return recordError("lifecycle attempt phase is invalid")
	}
	if len(record.Preparation) > MaxAttemptBytes {
		return boundError("lifecycle attempt preparation exceeds its bound")
	}
	if record.Phase == "running" {
		// A record that was written without evidence reads back as JSON null,
		// so absence has two encodings and both mean the same thing.
		if record.Outcome != "" || record.Effect != "" || !(len(record.Evidence) == 0 || bytes.Equal(record.Evidence, []byte("null"))) {
			return recordError("a running lifecycle attempt carries no outcome or evidence")
		}
	} else {
		if !reconciliation.ValidOutcome(record.Outcome) || !reconciliation.ValidEffectState(record.Effect) {
			return recordError("an observed lifecycle attempt requires its outcome and effect state")
		}
		if len(record.Evidence) > MaxAttemptBytes {
			return boundError("lifecycle attempt evidence exceeds its bound")
		}
	}
	if record.Removal && record.Resolution == 0 {
		return recordError("only a lifecycle resolution record can be a removal's")
	}
	if record.Failure != nil && !validFailure(record) {
		return recordError("lifecycle attempt failure is invalid")
	}
	if !validWarnings(record) {
		return recordError("lifecycle attempt warnings are invalid")
	}
	if !validRenewal(record) {
		return recordError("lifecycle attempt renewal is invalid")
	}
	if err := validateBuild(record.Build); err != nil {
		return err
	}
	return validateTimestamps(record.Started, record.Updated)
}

// recordBuild is the canonical build of a record's one member spelled build in any case.
func recordBuild(data []byte) (Build, bool) {
	raw, found := recordMember(data, "build")
	if !found {
		return Build{}, false
	}
	var build Build
	if canonicaljson.Decode(raw, &build, canonicaljson.Bare) == nil {
		return build, validateBuild(build) == nil
	}
	var hint struct {
		AutomationDigest string            `json:"automationDigest"`
		ContentDigest    string            `json:"contentDigest"`
		Executable       earlierExecutable `json:"executable"`
		Modified         bool              `json:"modified,omitempty"`
	}
	if canonicaljson.Decode(raw, &hint, canonicaljson.Bare) != nil {
		return Build{}, false
	}
	build = Build{AutomationDigest: hint.AutomationDigest, ContentDigest: hint.ContentDigest, Executable: hint.Executable.identity()}
	build.Executable.Modified = hint.Modified
	return build, validDigest(build.AutomationDigest) && validDigest(build.ContentDigest) && validSourceStamp(build.Executable)
}

// recordMember extracts only a uniquely and exactly spelled member. This
// never makes the containing record readable or usable as effect evidence.
func recordMember(data []byte, member string) (json.RawMessage, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	var raw json.RawMessage
	found := false
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || decoder.Decode(&value) != nil {
			return nil, false
		}
		if strings.EqualFold(key, member) {
			if key != member || found {
				return nil, false
			}
			raw, found = value, true
		}
	}
	return raw, found
}

func buildName(build Build) string {
	if build.Executable.Version == "" && build.Executable.Commit == "" {
		if build.Executable.SHA256 == "" {
			return "the build with automation digest " + build.AutomationDigest
		}
		return "the build with executable digest sha256:" + build.Executable.SHA256
	}
	name := "build " + strconv.Quote(build.Executable.Version) + " at commit " + strconv.Quote(build.Executable.Commit)
	if build.Executable.SHA256 != "" {
		name += " (sha256:" + build.Executable.SHA256 + ")"
	}
	return name
}

func validateBuild(build Build) error {
	if !validDigest(build.AutomationDigest) || !validDigest(build.ContentDigest) {
		return recordError("lifecycle attempt build digests are invalid")
	}
	if !validExecutable(build.Executable) {
		return recordError("lifecycle attempt build executable identity is invalid")
	}
	return nil
}

func validExecutable(executable Executable) bool {
	return validDigest(executable.SHA256) && validSourceStamp(executable)
}

func validDigest(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(digest)
	return err == nil && hex.EncodeToString(decoded) == digest
}

func validSourceStamp(executable Executable) bool {
	return len(executable.Version) <= maxIdentifier && len(executable.Commit) <= maxIdentifier &&
		utf8.ValidString(executable.Version) && utf8.ValidString(executable.Commit)
}

func validFailure(record Attempt) bool {
	failure := record.Failure
	return record.Phase == "observed" && record.Effect == reconciliation.EffectUnknown && (record.Resolution != 0 || !record.Outcome.Settled()) &&
		failure.Code != "" && len(failure.Code) <= MaxFailureCode &&
		failure.Message != "" && len(failure.Message) <= MaxFailureText && len(failure.Remediation) <= MaxFailureText &&
		utf8.ValidString(failure.Code) && utf8.ValidString(failure.Message) && utf8.ValidString(failure.Remediation)
}

func validWarnings(record Attempt) bool {
	if record.Warnings == nil {
		return true
	}
	if record.Resolution != 0 || len(record.Warnings) == 0 || len(record.Warnings) > MaxWarnings {
		return false
	}
	for _, warning := range record.Warnings {
		if !printable(warning.Code, MaxFailureCode) || !printable(warning.Message, MaxWarningMessage) {
			return false
		}
		if object := warning.Object; object != nil && (!printable(object.Kind, maxWarningObject) || !printable(object.Name, maxWarningObject)) {
			return false
		}
	}
	return true
}

func printable(value string, limit int) bool {
	if value == "" || len(value) > limit {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] > 0x7e {
			return false
		}
	}
	return true
}

func validateTimestamps(values ...string) error {
	for _, value := range values {
		if len(value) == 0 || len(value) > maxTimestamp {
			return recordError("lifecycle record timestamp is invalid")
		}
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil || parsed.UTC().Format(time.RFC3339) != value {
			return recordError("lifecycle record timestamp is not canonical UTC")
		}
	}
	return nil
}

func recordError(message string) error {
	return operationsRecordInvalid.Fail(message, "")
}

func defectError(message string) error {
	return operationsDefect.Fail(message, "")
}

func boundError(message string) error {
	return operationsBound.Fail(message, "")
}
