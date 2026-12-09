package operationstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	JournalVersion     = 1
	journalWindow      = 256
	journalHorizonPath = "horizon.json"
	// A full scope and per-target authorization list fit without truncation.
	maxJournalAuthorizations = 4*reconciliation.MaxBlocks + MaxBindings + 1
	MaxJournalRecordBytes    = 384 << 10
	MaxJournalEntries        = 2*journalWindow + 1
	MaxJournalSequence       = math.MaxInt32
	maxJournalAnchors        = MaxJournalEntries + 1
)

// Journal attributes commands. A failed write never refuses an admitted effect.
type Journal struct {
	area    Area
	clock   func() time.Time
	writer  Executable
	entropy reconciliation.Entropy
}

func NewJournal(area Area, clock func() time.Time) Journal {
	return Journal{area: area, clock: clock}
}

func (j Journal) held() Area { return faulting(j.area) }

// Writing stamps each event with its build and draws each admission nonce.
func (j Journal) Writing(build Executable, entropy reconciliation.Entropy) Journal {
	j.writer, j.entropy = build, entropy
	return j
}

type JournalActor struct {
	UID   uint32 `json:"uid"`
	Login string `json:"login"`
}

type JournalScope struct {
	Floor       reconciliation.Stage             `json:"floor,omitempty"`
	Stages      reconciliation.StageSelection    `json:"stages,omitempty"`
	Until       string                           `json:"until,omitempty"`
	Clusters    []string                         `json:"clusters,omitempty"`
	Machines    []string                         `json:"machines,omitempty"`
	Preparation *reconciliation.PreparationScope `json:"preparation,omitempty"`
}

// JournalAuthorization is a kind and target, never a token, digest or credential.
type JournalAuthorization struct {
	Kind   string `json:"kind"`
	Target string `json:"target,omitempty"`
}

type JournalAdmission struct {
	Verb          string                 `json:"verb"`
	Operation     string                 `json:"operation,omitempty"`
	Phase         string                 `json:"phase,omitempty"`
	Actor         JournalActor           `json:"actor"`
	Scope         JournalScope           `json:"scope"`
	Authorization []JournalAuthorization `json:"authorization,omitempty"`
	Confirmation  string                 `json:"confirmation"`
}

type journalHorizon struct {
	Version    int             `json:"version"`
	Owner      string          `json:"owner"`
	Executable Executable      `json:"executable"`
	Oldest     int             `json:"oldest"`
	Sequence   int             `json:"sequence"`
	Position   int             `json:"position"`
	Removed    int             `json:"removed"`
	Digest     string          `json:"digest,omitempty"`
	Anchors    []journalAnchor `json:"anchors,omitempty"`
}

type journalAnchor struct {
	Position int    `json:"position"`
	Digest   string `json:"digest"`
}

type journalEvent struct {
	Version    int               `json:"version"`
	Owner      string            `json:"owner"`
	Sequence   int               `json:"sequence"`
	Position   int               `json:"position"`
	Previous   string            `json:"previous,omitempty"`
	Executable Executable        `json:"executable"`
	Recorded   string            `json:"recorded"`
	Admitted   *JournalAdmission `json:"admitted,omitempty"`
	Terminal   InvocationOutcome `json:"terminal,omitempty"`
	// Nonce tells apart admissions whose values and time all match.
	Nonce           string `json:"nonce,omitempty"`
	AdmissionDigest string `json:"admissionDigest,omitempty"`
}

// JournalTicket binds a terminal event to the exact admission bytes.
type JournalTicket struct {
	sequence int
	digest   [sha256.Size]byte
	release  func()
}

func (t JournalTicket) Sequence() int { return t.sequence }

func (t JournalTicket) Release() {
	if t.release != nil {
		t.release()
	}
}

type JournalReceipt struct {
	Sequence    int
	Admission   JournalAdmission
	Build       Executable
	AdmittedAt  string
	Outcome     InvocationOutcome
	FinishedAt  string
	Interrupted bool
}

func journalVerb(verb string) bool {
	return leasedVerb(verb) || slices.Contains(commandVerbs, verb)
}

func leasedVerb(verb string) bool {
	return slices.Contains([]string{"apply", "prepare", "destroy", "credential-update", "sign-on-suspend", "sign-on-resume",
		"power-on", "power-off", "power-restart", "media-eject", "bmc-restart"}, verb)
}

var commandVerbs = []string{"context-update", "policy-set", "policy-delete", "machine-trust",
	"secret-set", "secret-generate", "secret-delete", "secret-encryption-init", "secret-encryption-rotate",
	"machine-rsh", "machine-exec", "machine-cp", "cluster-rsh", "cluster-exec"}

func validateJournalAdmission(a JournalAdmission) error {
	if !journalVerb(a.Verb) {
		return recordError("context journal has an invalid verb")
	}
	if a.Operation != "" && !reconciliation.ValidOperationID(a.Operation) {
		return recordError("context journal names an invalid operation")
	}
	if a.Phase != "" && (a.Phase != "finalization" || a.Confirmation != "not-required" || len(a.Authorization) != 0 ||
		(a.Verb != "apply" && a.Verb != "prepare" && a.Verb != "destroy")) {
		return recordError("context journal has an invalid recovery phase")
	}
	if !printable(a.Actor.Login, maxIdentifier) ||
		!slices.Contains([]string{"interactive", "unattended", "not-required"}, a.Confirmation) {
		return recordError("context journal has an invalid actor, build or confirmation")
	}
	if a.Scope.Floor != "" && (a.Verb != "destroy" || !reconciliation.ValidFloor(a.Scope.Floor)) ||
		(a.Verb == "prepare") != (a.Scope.Preparation != nil) {
		return recordError("context journal has an invalid scope")
	}
	if a.Scope.Preparation != nil {
		if err := a.Scope.Preparation.Validate(); err != nil {
			return recordError("context journal has an invalid preparation scope")
		}
	}
	if len(a.Scope.Clusters)+len(a.Scope.Machines) > reconciliation.MaxBlocks {
		return recordError("context journal target scope exceeds its bound")
	}
	selection, err := reconciliation.ParseSelection(a.Scope.Stages.Names(), a.Scope.Until)
	if err != nil || !slices.Equal(selection.Stages, a.Scope.Stages) ||
		a.Scope.Until != "" && !reconciliation.ValidUntilTarget(a.Scope.Until) {
		return recordError("context journal has an invalid stage selection")
	}
	selection, err = selection.WithTargets(a.Scope.Clusters, a.Scope.Machines)
	if err != nil || !slices.Equal(selection.Clusters, a.Scope.Clusters) || !slices.Equal(selection.Machines, a.Scope.Machines) {
		return recordError("context journal has invalid targets")
	}
	if len(a.Authorization) > maxJournalAuthorizations {
		return recordError("context journal authorization exceeds its bound")
	}
	seen := map[JournalAuthorization]bool{}
	for _, authorization := range a.Authorization {
		switch authorization.Kind {
		case reconciliation.AuthorizationDataLoss:
			if authorization.Target != "" {
				return recordError("context journal data loss authorization may not carry a value")
			}
		case "abandon", "erase", "powered-off", "rollback", "rebind", "unregistered", "force":
			if !api.ValidLexical(api.LexicalName, authorization.Target) {
				return recordError("context journal has an invalid authorization target")
			}
		default:
			return recordError("context journal has an invalid authorization kind")
		}
		if seen[authorization] {
			return recordError("context journal has invalid authorization kinds or targets")
		}
		seen[authorization] = true
	}
	return nil
}

// Admission n owns slots 2n-1 and 2n, so a lost terminal is never reattributed.
func journalPath(slot int) string { return fmt.Sprintf("event-%d.json", slot) }

func JournalAdmissionEvent(sequence int) string { return journalPath(2*sequence - 1) }

func journalSlot(name string) (int, bool) {
	number, ok := strings.CutPrefix(name, "event-")
	if !ok {
		return 0, false
	}
	number, ok = strings.CutSuffix(number, ".json")
	if !ok {
		return 0, false
	}
	slot, err := strconv.Atoi(number)
	return slot, err == nil && slot > 0 && slot <= 2*MaxJournalSequence && journalPath(slot) == name
}

func IsJournalRecordName(name string) bool {
	_, event := journalSlot(name)
	return name == journalHorizonPath || event
}

type journalSlotRead struct {
	data  []byte
	event journalEvent
	err   error
}

func (r *journalSlotRead) digest() string {
	sum := sha256.Sum256(r.data)
	return hex.EncodeToString(sum[:])
}

type journalScan struct {
	head     journalHorizon
	headData []byte
	headErr  error
	valid    bool
	oldest   int
	latest   int
	events   map[int]*journalSlotRead
	retained []int
	stale    []int
	invalid  []string
}

func (j Journal) scan(ctx context.Context, writing bool) (journalScan, error) {
	s := journalScan{events: map[int]*journalSlotRead{}, oldest: 1}
	if j.area == nil {
		return s, defectError("context journal has no held area")
	}
	owner := j.held().ContextOwnershipID()
	if !reconciliation.ValidContextOwnershipID(owner) {
		return s, defectError("context journal has no matching context ownership identity")
	}
	data, found, err := j.held().Read(ctx, journalHorizonPath, MaxJournalRecordBytes)
	if err != nil {
		return s, err
	}
	if found {
		s.headData = data
		s.headErr = decode(data, MaxJournalRecordBytes, &s.head)
		if s.headErr == nil {
			s.headErr = validJournalHead(s.head, owner)
		}
		s.valid = s.headErr == nil
	}
	entries, err := j.held().Entries(ctx, "")
	if err != nil {
		return s, err
	}
	var slots []int
	lowest := 0
	for _, entry := range entries {
		if !entry.Directory && entry.Name == journalHorizonPath {
			continue
		}
		slot, ok := journalSlot(entry.Name)
		if !ok || entry.Directory {
			s.invalid = append(s.invalid, entry.Name)
			continue
		}
		slots = append(slots, slot)
		invocation := (slot + 1) / 2
		s.latest = max(s.latest, invocation)
		if lowest == 0 || invocation < lowest {
			lowest = invocation
		}
	}
	slices.Sort(slots)
	switch {
	case s.valid:
		s.oldest, s.latest = s.head.Oldest, max(s.latest, s.head.Sequence)
	case lowest > 0:
		s.oldest = lowest
	}
	for _, slot := range slots {
		if (slot+1)/2 < s.oldest {
			s.stale = append(s.stale, slot)
		} else {
			s.retained = append(s.retained, slot)
		}
	}
	if writing && s.valid && len(s.retained) == s.head.Position-s.head.Removed {
		return s, nil
	}
	for _, slot := range s.retained {
		if err := j.load(ctx, &s, slot); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (j Journal) load(ctx context.Context, s *journalScan, slot int) error {
	if s.events[slot] != nil {
		return nil
	}
	read := &journalSlotRead{}
	read.event, read.data, _, read.err = j.event(ctx, slot)
	if read.data == nil && read.err == nil {
		return nil
	}
	if read.data == nil {
		raw, _, err := j.held().Read(ctx, journalPath(slot), MaxJournalRecordBytes)
		if err != nil {
			return err
		}
		read.data = raw
	}
	s.events[slot] = read
	return nil
}

func validJournalHead(head journalHorizon, owner string) error {
	if head.Owner != owner || !validExecutable(head.Executable) || head.Oldest < 1 || head.Oldest > MaxJournalSequence ||
		head.Sequence < 0 || head.Sequence > MaxJournalSequence || head.Position < 0 || head.Position > 4*MaxJournalSequence || head.Removed < 0 || head.Removed > head.Position ||
		(head.Position == 0) != (head.Digest == "") || head.Digest != "" && !validDigest(head.Digest) || len(head.Anchors) > maxJournalAnchors {
		return recordError("context journal horizon is invalid")
	}
	for _, anchor := range head.Anchors {
		if anchor.Position < 1 || anchor.Position > head.Position || !validDigest(anchor.Digest) {
			return recordError("context journal horizon has an invalid anchor")
		}
	}
	return nil
}

func (s journalScan) tip() (int, string) {
	position, digest := 0, ""
	if s.valid {
		position, digest = s.head.Position, s.head.Digest
	}
	for _, read := range s.events {
		if read.err == nil && read.event.Position > position {
			position, digest = read.event.Position, read.digest()
		}
	}
	return position, digest
}

func (j Journal) event(ctx context.Context, slot int) (journalEvent, []byte, bool, error) {
	data, found, err := j.held().Read(ctx, journalPath(slot), MaxJournalRecordBytes)
	if err != nil || !found {
		return journalEvent{}, nil, found, err
	}
	var event journalEvent
	if err := decode(data, MaxJournalRecordBytes, &event); err != nil {
		return event, nil, true, err
	}
	if event.Admitted != nil && !journalVerb(event.Admitted.Verb) && api.ValidLexical(api.LexicalName, event.Admitted.Verb) {
		return event, nil, true, unsupportedRecord(data, "context journal names verb "+strconv.Quote(event.Admitted.Verb)+", which this build does not know", &event, nil, nil, true)
	}
	if event.Version != JournalVersion || !validExecutable(event.Executable) || event.Owner != j.held().ContextOwnershipID() || event.Sequence != (slot+1)/2 ||
		(event.Admitted != nil) != (slot%2 != 0) || (event.Terminal == InvocationOpen) != (event.Admitted != nil) || event.Terminal > InvocationUnknown ||
		event.Position < 1 || event.Position > 4*MaxJournalSequence || (event.Position == 1) != (event.Previous == "") || event.Previous != "" && !validDigest(event.Previous) {
		return event, nil, true, recordError("context journal has an invalid event")
	}
	if err := validateTimestamps(event.Recorded); err != nil {
		return event, nil, true, err
	}
	if event.Admitted != nil {
		if !validDigest(event.Nonce) || event.AdmissionDigest != "" {
			return event, nil, true, recordError("context journal admission identity is invalid")
		}
		if err := validateJournalAdmission(*event.Admitted); err != nil {
			return event, nil, true, err
		}
	} else if event.Nonce != "" || !validDigest(event.AdmissionDigest) {
		return event, nil, true, recordError("context journal terminal event has no admission identity")
	}
	return event, data, true, nil
}

func (j Journal) encodeEvent(slot, position int, previous string, admitted *JournalAdmission, terminal InvocationOutcome, proof string) ([]byte, error) {
	if !validExecutable(j.writer) {
		return nil, defectError("context journal has no writing build")
	}
	now, err := (&Store{clock: j.clock}).now()
	if err != nil {
		return nil, err
	}
	event := journalEvent{Version: JournalVersion, Owner: j.held().ContextOwnershipID(), Sequence: (slot + 1) / 2,
		Position: position, Previous: previous, Executable: j.writer, Recorded: now, Admitted: admitted, Terminal: terminal}
	if admitted != nil {
		event.Nonce = proof
	} else {
		event.AdmissionDigest = proof
	}
	return encode(event, MaxJournalRecordBytes)
}

func (j Journal) nextHead(s journalScan) journalHorizon {
	head := journalHorizon{Version: JournalVersion, Owner: j.held().ContextOwnershipID(), Executable: j.writer, Oldest: s.oldest}
	if s.valid {
		head.Sequence, head.Anchors = s.head.Sequence, s.head.Anchors
	}
	head.Position, head.Digest = s.tip()
	head.Removed = max(head.Position-len(s.retained), 0)
	return head
}

func (j Journal) compact(ctx context.Context, s *journalScan, head *journalHorizon, oldest int) error {
	if oldest > s.oldest {
		anchors := slices.Clone(head.Anchors)
		var compacted []int
		for _, slot := range s.retained {
			if (slot+1)/2 >= oldest {
				continue
			}
			compacted = append(compacted, slot)
			if err := j.load(ctx, s, slot); err != nil {
				return err
			}
			if read := s.events[slot]; read != nil && read.err == nil {
				anchors = append(anchors, journalAnchor{Position: read.event.Position, Digest: read.digest()})
			}
		}
		head.Oldest, head.Removed = oldest, head.Removed+len(compacted)
		head.Anchors = anchors[max(len(anchors)-maxJournalAnchors, 0):]
		next, err := encode(*head, MaxJournalRecordBytes)
		if err != nil {
			return err
		}
		// The head moves first, so a crash never hides a lost retained event.
		if err := j.held().Replace(ctx, journalHorizonPath, next, s.headData); err != nil {
			return err
		}
		s.headData, s.head, s.valid, s.oldest = next, *head, true, oldest
		s.stale = append(s.stale, compacted...)
		s.retained = slices.DeleteFunc(s.retained, func(slot int) bool { return slices.Contains(compacted, slot) })
		for _, slot := range compacted {
			delete(s.events, slot)
		}
	} else if len(s.stale) != 0 {
		if err := j.held().Replace(ctx, journalHorizonPath, s.headData, s.headData); err != nil {
			return err
		}
	}
	slices.Sort(s.stale)
	for _, slot := range s.stale {
		// Removed by exact bytes, uninterpreted, so another build never blocks a trim.
		expected, found, err := j.held().Read(ctx, journalPath(slot), MaxJournalRecordBytes)
		if err != nil {
			return err
		}
		if found {
			if err := j.held().RemoveRecord(ctx, journalPath(slot), expected); err != nil {
				return err
			}
		}
	}
	s.stale = nil
	return nil
}

func (j Journal) append(ctx context.Context, s journalScan, head journalHorizon, slot int, admitted *JournalAdmission, terminal InvocationOutcome, proof string) ([]byte, error) {
	data, err := j.encodeEvent(slot, head.Position+1, head.Digest, admitted, terminal, proof)
	if err != nil {
		return nil, err
	}
	if err := j.held().WriteExclusive(ctx, journalPath(slot), data); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	head.Position, head.Digest = head.Position+1, hex.EncodeToString(sum[:])
	head.Sequence = max(head.Sequence, (slot+1)/2)
	next, err := encode(head, MaxJournalRecordBytes)
	if err != nil {
		return data, err
	}
	return data, j.held().Replace(ctx, journalHorizonPath, next, s.headData)
}

func (j Journal) Admit(ctx context.Context, a JournalAdmission) (JournalTicket, error) {
	var absent JournalTicket
	if err := validateJournalAdmission(a); err != nil {
		return absent, err
	}
	s, err := j.scan(ctx, true)
	if err != nil {
		return absent, err
	}
	if s.latest >= MaxJournalSequence {
		return absent, boundError("context journal sequence is exhausted")
	}
	sequence := s.latest + 1
	var nonce [32]byte
	if j.entropy == nil {
		return absent, defectError("context journal has no entropy for its admission nonce")
	}
	if n, err := j.entropy(nonce[:]); err != nil || n != len(nonce) {
		return absent, fmt.Errorf("draw the admission nonce: %d bytes, %w", n, err)
	}
	if !validExecutable(j.writer) {
		return absent, defectError("context journal has no writing build")
	}
	head := j.nextHead(s)
	if err := j.compact(ctx, &s, &head, max(s.oldest, sequence-journalWindow+1)); err != nil {
		return absent, err
	}
	data, err := j.append(ctx, s, head, 2*sequence-1, &a, InvocationOpen, hex.EncodeToString(nonce[:]))
	if data == nil {
		return absent, err
	}
	ticket := JournalTicket{sequence: sequence, digest: sha256.Sum256(data)}
	if live, ok := j.area.(JournalLiveness); ok {
		var held error
		ticket.release, held = live.HoldRecord(ctx, journalPath(2*sequence-1))
		err = errors.Join(err, held)
	}
	return ticket, err
}

func (j Journal) Finish(ctx context.Context, ticket JournalTicket, outcome InvocationOutcome) error {
	sequence := ticket.Sequence()
	if sequence < 1 || sequence > MaxJournalSequence || outcome == InvocationOpen || outcome > InvocationUnknown {
		return defectError("context journal cannot close an invalid invocation")
	}
	s, err := j.scan(ctx, true)
	if err != nil {
		return err
	}
	if sequence < s.oldest || sequence > s.latest {
		return defectError("context journal cannot close an invocation outside the retained window")
	}
	if err := j.load(ctx, &s, 2*sequence-1); err != nil {
		return err
	}
	admission := s.events[2*sequence-1]
	if admission == nil {
		return recordError("context journal is missing the admission its terminal event closes")
	}
	if sha256.Sum256(admission.data) != ticket.digest {
		return recordError("context journal admission changed before its terminal event")
	}
	_, err = j.append(ctx, s, j.nextHead(s), 2*sequence, nil, outcome, hex.EncodeToString(ticket.digest[:]))
	return err
}

type JournalView struct {
	Oldest         int
	Receipts       []JournalReceipt
	Contradictions []string
	first          error
}

func (v *JournalView) contradict(err error, format string, values ...any) {
	message := fmt.Sprintf(format, values...)
	if err != nil {
		message += ": " + err.Error()
	} else {
		err = recordError("context journal: " + message)
	}
	v.Contradictions = append(v.Contradictions, message)
	if v.first == nil {
		v.first = err
	}
}

func (j Journal) Receipts(ctx context.Context) (oldest int, receipts []JournalReceipt, err error) {
	view, err := j.Read(ctx)
	if err != nil {
		return 0, nil, err
	}
	return view.Oldest, view.Receipts, view.first
}

func (j Journal) Read(ctx context.Context) (JournalView, error) {
	s, err := j.scan(ctx, false)
	if err != nil {
		return JournalView{}, err
	}
	view := JournalView{Oldest: s.oldest}
	switch {
	case s.headErr != nil:
		view.contradict(s.headErr, "the journal horizon %s cannot be read", journalHorizonPath)
	case !s.valid && len(s.events) != 0:
		view.contradict(nil, "the journal horizon %s is missing", journalHorizonPath)
	}
	for _, name := range s.invalid {
		view.contradict(nil, "%s is not a journal event", name)
	}
	slots := slices.Sorted(maps.Keys(s.events))
	for _, slot := range slots {
		if read := s.events[slot]; read.err != nil {
			view.contradict(read.err, "%s cannot be read", journalPath(slot))
		}
	}
	for n := s.oldest; n <= s.latest; n++ {
		admitted, terminal := s.events[2*n-1], s.events[2*n]
		if admitted == nil {
			view.contradict(nil, "command #%d has no admission: %s is missing", n, journalPath(2*n-1))
			continue
		}
		if admitted.err != nil {
			continue
		}
		receipt := JournalReceipt{Sequence: n, Admission: *admitted.event.Admitted, Build: admitted.event.Executable, AdmittedAt: admitted.event.Recorded}
		if terminal != nil && terminal.err == nil {
			if terminal.event.AdmissionDigest != admitted.digest() {
				view.contradict(nil, "%s closes an admission other than %s", journalPath(2*n), journalPath(2*n-1))
			} else {
				receipt.Outcome, receipt.FinishedAt = terminal.event.Terminal, terminal.event.Recorded
			}
		}
		view.Receipts = append(view.Receipts, receipt)
	}
	j.markLiveness(ctx, view.Receipts)
	view.chain(s, slots)
	return view, nil
}

func (v *JournalView) chain(s journalScan, slots []int) {
	at := map[int]int{}
	anchors := map[int]string{}
	if s.valid {
		for _, anchor := range s.head.Anchors {
			anchors[anchor.Position] = anchor.Digest
		}
	}
	for _, slot := range slots {
		read := s.events[slot]
		if read.err != nil {
			continue
		}
		if other, taken := at[read.event.Position]; taken {
			v.contradict(nil, "%s and %s claim the same place in the journal", journalPath(other), journalPath(slot))
			continue
		}
		at[read.event.Position] = slot
	}
	for _, slot := range slots {
		read := s.events[slot]
		if read.err != nil || at[read.event.Position] != slot || read.event.Position == 1 {
			continue
		}
		previous := read.event.Position - 1
		if earlier, found := at[previous]; found {
			if s.events[earlier].digest() != read.event.Previous {
				v.contradict(nil, "%s does not follow %s: the earlier event was altered or replaced", journalPath(slot), journalPath(earlier))
			}
		} else if anchors[previous] != read.event.Previous {
			v.contradict(nil, "%s follows a journal event that is missing", journalPath(slot))
		}
	}
	if !s.valid {
		return
	}
	if s.head.Position != 0 {
		slot, found := at[s.head.Position]
		if found && s.events[slot].digest() != s.head.Digest || !found && anchors[s.head.Position] != s.head.Digest {
			v.contradict(nil, "the latest journal event the horizon %s names is missing or altered", journalHorizonPath)
		}
	}
	for _, position := range slices.Sorted(maps.Keys(at)) {
		slot := at[position]
		if position > s.head.Position+1 || position == s.head.Position+1 && s.events[slot].event.Previous != s.head.Digest {
			v.contradict(nil, "%s was written after the journal head without following it", journalPath(slot))
		}
	}
}

func sharedLeaseVerb(verb string) bool {
	return slices.Contains([]string{"power-on", "power-off", "power-restart", "media-eject", "bmc-restart"}, verb)
}

// markLiveness uses the event lock when the area supports it.
func (j Journal) markLiveness(ctx context.Context, receipts []JournalReceipt) {
	live, ok := j.area.(JournalLiveness)
	if !ok {
		markInterrupted(receipts)
		return
	}
	for index := range receipts {
		receipt := &receipts[index]
		if receipt.Outcome != InvocationOpen {
			continue
		}
		held, err := live.RecordHeld(ctx, JournalAdmissionEvent(receipt.Sequence))
		receipt.Interrupted = err == nil && !held
	}
}

// markInterrupted marks an open admission a later, lease-excluding one proves ended.
func markInterrupted(receipts []JournalReceipt) {
	exclusiveLater, anyLater := false, false
	for index := range slices.Backward(receipts) {
		receipt := &receipts[index]
		if !leasedVerb(receipt.Admission.Verb) {
			continue
		}
		shared := sharedLeaseVerb(receipt.Admission.Verb)
		receipt.Interrupted = receipt.Outcome == InvocationOpen && (exclusiveLater || anyLater && !shared)
		exclusiveLater, anyLater = exclusiveLater || !shared, true
	}
}
