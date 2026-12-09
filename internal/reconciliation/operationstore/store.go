package operationstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const indexPath = "index.json"

var ErrForeignOwner = errors.New("lifecycle record belongs to another context owner")

// Store publishes the operation subtree and its logs through two held areas;
// the lease they were opened under makes a remembered expectation a safe guard.
// Blocks publish concurrently, each its own paths: the mutex guards the map.
type Store struct {
	area     Area
	logs     Area
	clock    func() time.Time
	running  *Executable
	mutex    sync.Mutex
	expected map[string][]byte
	kept     map[string]KeptNeed
	states   map[string]reconciliation.BlockState
	// outputs guards what the attempts' retained output may still add to the
	// log area beneath MaxContextLogBytes, which is measured once, at the
	// first flush: a JSONL log written since is never cut by that bound, so
	// it never takes what output may take.
	outputs  sync.Mutex
	measured bool
	room     int64
	attempts sync.Mutex
	inflight map[string]int
	reserves map[string]reservation
}

func New(records, logs Area, clock func() time.Time) *Store {
	return &Store{area: faulting(records), logs: faulting(logs), clock: clock, expected: map[string][]byte{}}
}

type KeptNeed int

const (
	KeepsHosts KeptNeed = iota + 1
	BlanksRoots
)

func (s *Store) KeptContracts(need KeptNeed, implementations ...string) *Store {
	if s.kept == nil {
		s.kept = map[string]KeptNeed{}
	}
	for _, implementation := range implementations {
		s.kept[implementation] = need
	}
	return s
}

func (s *Store) AdmitsKeptContract(implementation string) KeptNeed {
	return s.kept[implementation]
}

// Running names the executable that reads the store.
func (s *Store) Running(executable Executable) *Store {
	s.running = &executable
	return s
}

// remember records the exact bytes a later replacement must still find. A nil
// value remembers that the path was absent, which is a replacement guard of
// its own and not the same as never having read it.
func (s *Store) remember(target string, data []byte) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.expected[target] = data
}

// expectation reads back what this store last observed at a path, and whether
// it observed it at all.
func (s *Store) expectation(target string) ([]byte, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	data, read := s.expected[target]
	return data, read
}

func (s *Store) now() (string, error) {
	if s.clock == nil {
		return "", defectError("lifecycle record timestamps require an injected clock")
	}
	value := s.clock().UTC().Truncate(time.Second).Format(time.RFC3339)
	if err := validateTimestamps(value); err != nil {
		return "", err
	}
	return value, nil
}

func (s *Store) Index(ctx context.Context) (Index, error) {
	data, found, err := s.area.Read(ctx, indexPath, MaxIndexBytes)
	if err != nil {
		return Index{}, err
	}
	if !found {
		s.remember(indexPath, nil)
		return Index{Version: IndexVersion, SchemaDigest: storeSchemaDigest()}, nil
	}
	var index Index
	if err := decodeUnder(data, MaxIndexBytes, &index, s.running); err != nil {
		return Index{}, err
	}
	if validExecutable(index.Executable) && validDigest(index.SchemaDigest) && index.SchemaDigest != storeSchemaDigest() {
		return Index{}, unsupportedRecord(data, "lifecycle store schema "+index.SchemaDigest+" is unsupported", &index, s.running, nil, false)
	}
	if err := validateIndex(index); err != nil {
		return Index{}, err
	}
	s.remember(indexPath, slices.Clone(data))
	return index, nil
}

// Register publishes a plan and operation before the index names them.
// A claimed directory counts once toward the area limits.
func (s *Store) Register(ctx context.Context, operation Operation, plan reconciliation.Plan) (Operation, error) {
	owner := s.area.ContextOwnershipID()
	if !reconciliation.ValidContextOwnershipID(owner) || operation.OwnershipID != "" && operation.OwnershipID != owner {
		return Operation{}, defectError("lifecycle registration has no matching context ownership identity")
	}
	operation.OwnershipID = owner
	if operation.Verb == reconciliation.Update {
		return Operation{}, defectError("an update registers only beside the current operation")
	}
	retainedIndex, err := s.Index(ctx)
	if err != nil {
		return Operation{}, err
	}
	if operation.PreviousPublished != "" && operation.PreviousPublished != retainedIndex.Current {
		return Operation{}, defectError("an operation registration contradicts its previously published operation")
	}
	operation.PreviousPublished = retainedIndex.Current
	operation.Invocation = invocationFrom(ctx)

	if err := validateRegistration(operation); err != nil {
		return Operation{}, err
	}
	if err := s.checkLinks(ctx, operation); err != nil {
		return Operation{}, err
	}
	digest, err := plan.Digest()
	if err != nil {
		return Operation{}, err
	}
	if digest != operation.PlanDigest {
		return Operation{}, defectError("lifecycle operation does not carry its own plan digest")
	}
	if plan.Verb != operation.Verb {
		return Operation{}, defectError("lifecycle plan and operation disagree about the verb")
	}
	if err := checkContracts(operation, plan, s.kept); err != nil {
		return Operation{}, err
	}
	if err := checkPredecessor(operation, plan); err != nil {
		return Operation{}, err
	}
	if err := checkStage(operation, plan); err != nil {
		return Operation{}, err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return Operation{}, err
	}
	if err := admitOperations(len(slices.DeleteFunc(claimed, func(directory string) bool { return directory == operation.ID })), plan); err != nil {
		return Operation{}, err
	}
	encodedPlan, err := encode(plan, MaxPlanBytes)
	if err != nil {
		return Operation{}, boundError("lifecycle plan exceeds its encoded plan limit")
	}
	encoded, err := encodeOperation(operation)
	if err != nil {
		return Operation{}, err
	}
	retainedIndex.Current = operation.ID
	retainedIndex.Executable = operation.Executable
	index, err := encode(retainedIndex, MaxIndexBytes)
	if err != nil {
		return Operation{}, err
	}
	if err := s.admit(ctx, operation, plan, len(encodedPlan)+len(encoded.registration)+encoded.statusLimit()+len(index)); err != nil {
		return Operation{}, err
	}
	if err := s.ensureOperation(ctx, operation.ID); err != nil {
		return Operation{}, err
	}
	if err := s.area.WriteExclusive(ctx, path.Join(operation.ID, "plan.json"), encodedPlan); err != nil {
		return Operation{}, err
	}
	if err := s.area.WriteExclusive(ctx, s.operationPath(operation.ID), encoded.registration); err != nil {
		return Operation{}, err
	}
	if err := s.area.WriteExclusive(ctx, s.operationStatusPath(operation.ID), encoded.status); err != nil {
		return Operation{}, err
	}
	s.remember(s.operationPath(operation.ID), slices.Clone(encoded.registration))
	s.remember(s.operationStatusPath(operation.ID), slices.Clone(encoded.status))
	current, _ := s.expectation(indexPath)
	if err := s.area.Replace(ctx, indexPath, index, current); err != nil {
		return Operation{}, err
	}
	s.remember(indexPath, slices.Clone(index))
	if retention, retains := s.logs.(LogRetention); retains {
		retention.Retain(ctx, slices.DeleteFunc([]string{operation.PreviousPublished, operation.ID}, func(id string) bool { return id == "" }))
		retention.MarkCurrent(ctx, operation.ID)
	}
	return operation, nil
}

// Claim creates an operation's directory, empty, before anything names or
// fills it, so the identity is one invocation's own from then on: only a
// reclaim removes it, while it still holds nothing, and every later claim or
// registration allocates around it. It refuses an identity that already has a
// directory. Before bindings are available it keeps a complete registration
// envelope as well as the plan's removal reserve.
func (s *Store) Claim(ctx context.Context, id string, plan reconciliation.Plan) error {
	return s.ClaimAdding(ctx, id, plan, "", "")
}

func (s *Store) ClaimAdding(ctx context.Context, id string, plan reconciliation.Plan, predecessor, restores string) error {
	if !reconciliation.ValidOperationID(id) {
		return defectError("lifecycle operation identity is invalid")
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return err
	}
	if err := admitOperations(len(claimed), plan); err != nil {
		return err
	}
	if slices.Contains(claimed, id) {
		return defectError("the lifecycle operation identity already has a directory")
	}
	registration, err := ClaimRegistrationBytes(plan)
	if err != nil {
		return err
	}
	if err := s.admit(ctx, Operation{ID: id, Verb: plan.Verb, Predecessor: predecessor, Restores: restores}, plan, registration); err != nil {
		return err
	}
	return s.ensureOperation(ctx, id)
}

const retainedMaximum = "the context has retained the maximum number of lifecycle operations"

// boundRefusal is a refusal at the retained-operation bound. Its exits depend
// on the context it is raised for, which the store does not know, so it names
// none, and AtTheBound lets the caller that knows that context name them.
type boundRefusal struct{ error }

func (r boundRefusal) Unwrap() error { return r.error }

func refuseAtTheBound(message string) error {
	return boundRefusal{operationsRetentionFull.Fail(message, "")}
}

// AtTheBound reports whether err is a claim's or a registration's refusal at
// the retained-operation bound.
func AtTheBound(err error) bool {
	var refusal boundRefusal
	return errors.As(err, &refusal)
}

// admitOperations refuses a new operation at the retained-operation bound once
// the context, retaining retained operation directories beside the one a
// claim made for it, could not retain what AdmissionOperations says it needs.
func admitOperations(retained int, plan reconciliation.Plan) error {
	needed := AdmissionOperations(plan)
	if retained+needed <= MaxOperations {
		return nil
	}
	holds := fmt.Sprintf("%s: it retains %d of its %d", retainedMaximum, retained, MaxOperations)
	if plan.Verb == reconciliation.Destroy {
		return refuseAtTheBound(holds + ", and this removal needs room for its own")
	}
	return refuseAtTheBound(fmt.Sprintf("%s, and this apply needs room for %d: its own, those of the removals that take back what the context would own, a staged destroy at each floor and the one that widens them, and that of one removal that replaces it", holds, needed))
}

// admit budgets the operation, an apply with its removal room, excluding its claim.
func (s *Store) admit(ctx context.Context, operation Operation, plan reconciliation.Plan, registration int) error {
	return s.admitWith(ctx, operation, plan, registration, 0, 0)
}

func (s *Store) admitWith(ctx context.Context, operation Operation, plan reconciliation.Plan, registration, extraEntries, extraBytes int) error {
	held, size, err := s.held(ctx, "", operation.ID)
	if err != nil {
		return err
	}
	if plan.Verb == reconciliation.Destroy {
		entries, needed := AdmissionEntries(plan)+extraEntries, AdmissionBytes(plan, registration)+int64(extraBytes)
		if held+entries > MaxEntries {
			return refuseAtTheBound(fmt.Sprintf("%s: its operation area holds %d of its %d entries, and this removal needs %d more for its first attempts and the writes that complete them",
				retainedMaximum, held, MaxEntries, entries))
		}
		if size+needed > MaxBytes {
			return refuseAtTheBound(fmt.Sprintf("%s: its operation area holds %d of its %d bytes, and this removal needs %d more for the records its registration writes", retainedMaximum, size, MaxBytes, needed))
		}
		return nil
	}
	room, err := s.roomOver(ctx, operation, plan)
	if err != nil {
		return err
	}
	own := FirstPassEntries(plan)
	if entries := own + room.Entries + extraEntries; held+entries > MaxEntries {
		return refuseAtTheBound(fmt.Sprintf("%s: its operation area holds %d of its %d entries, and this apply needs %d more: %d for its first attempts, %d for those of the removal that takes back what the context would own and of one removal that replaces it, and the %d it keeps for later attempts",
			retainedMaximum, held, MaxEntries, entries, own+extraEntries, room.Entries-ReservedEntries, ReservedEntries))
	}
	if needed := room.Bytes + int64(extraBytes) + int64(registration); size+needed > MaxBytes {
		if registration != 0 {
			return refuseAtTheBound(fmt.Sprintf("%s: its operation area holds %d of its %d bytes, and this apply needs %d more: %d for its plan, registration and status, and %d for the removal room and other records",
				retainedMaximum, size, MaxBytes, needed, registration, needed-int64(registration)))
		}
		return refuseAtTheBound(fmt.Sprintf("%s: its operation area holds %d of its %d bytes, and this apply needs %d more: %d for the plans and first attempts of the removal that takes back what the context would own and of one removal that replaces it, and the %d it keeps for later records",
			retainedMaximum, size, MaxBytes, needed, room.Bytes-ReservedBytes, needed-room.Bytes+ReservedBytes))
	}
	return nil
}

const AttemptEntries = 3

const AttemptBytes = 2 * MaxAttemptBytes

type reserveRefusal struct{ error }

func (r reserveRefusal) Unwrap() error { return r.error }

func IntoTheReserve(err error) bool {
	var refusal reserveRefusal
	return errors.As(err, &refusal)
}

// AdmitAttempt refuses, before it writes, an attempt or resolution of block
// that would take the area into the removal room, counting every one in
// flight. An apply's attempt keeps both removals' first passes; a removal's
// write before it registers keeps its own.
func (s *Store) AdmitAttempt(ctx context.Context, operation Operation, plan reconciliation.Plan, block string, removal bool) (func(), error) {
	s.attempts.Lock()
	defer s.attempts.Unlock()
	held, size, err := s.area.Usage(ctx)
	if err != nil {
		return nil, err
	}
	running := 1
	for _, count := range s.inflight {
		running += count
	}
	entries, bytes := running*AttemptEntries+1, int64(running)*AttemptBytes+s.statusHeadroom(operation.ID)
	keptEntries, keptBytes := 0, int64(0)
	apply := operation.Verb == reconciliation.Apply && !removal
	if operation.Verb == reconciliation.Apply {
		pass, err := s.firstRemoval(ctx, operation, plan)
		if err != nil {
			return nil, err
		}
		keptEntries, keptBytes = pass.entries, pass.bytes
	}
	if apply {
		keptEntries, keptBytes = RemovalOperations*keptEntries, RemovalOperations*keptBytes
		entries = running * AttemptEntries
		resolutions, err := s.resolutions(ctx, operation.ID, plan, block)
		if err != nil {
			return nil, err
		}
		keptEntries += resolutions * AttemptEntries
		keptBytes += int64(resolutions) * AttemptBytes
	}
	if held+entries+keptEntries > MaxEntries {
		return nil, refuseAttempt(apply, fmt.Sprintf("it holds %d of its %d entries", held, MaxEntries), int64(entries), int64(keptEntries))
	}
	if size+bytes+keptBytes > MaxBytes {
		return nil, refuseAttempt(apply, fmt.Sprintf("it holds %d of its %d bytes", size, MaxBytes), bytes, keptBytes)
	}
	if s.inflight == nil {
		s.inflight = map[string]int{}
	}
	s.inflight[block]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.attempts.Lock()
			defer s.attempts.Unlock()
			if s.inflight[block]--; s.inflight[block] == 0 {
				delete(s.inflight, block)
			}
		})
	}, nil
}

func refuseAttempt(apply bool, holds string, needed, kept int64) error {
	if apply {
		return reserveRefusal{operationsAreaReserved.Fail(fmt.Sprintf("the context's operation area keeps what is left of it for the removal that takes this apply back: %s, and this attempt needs %d more beside the %d that removal keeps",
			holds, needed, kept), "")}
	}
	if kept > 0 {
		return reserveRefusal{operationsAreaReserved.Fail(fmt.Sprintf("the context's operation area cannot hold another resolution before this removal registers: %s, and it needs %d more beside the %d its registration keeps", holds, needed, kept), "")}
	}
	return reserveRefusal{operationsAreaReserved.Fail(fmt.Sprintf("the context's operation area cannot hold another attempt of this removal: %s, and it needs %d more", holds, needed), "")}
}

func (s *Store) resolutions(ctx context.Context, id string, plan reconciliation.Plan, block string) (int, error) {
	blocks := map[string]bool{}
	if block != "" {
		blocks[block] = true
	}
	for name := range s.inflight {
		blocks[name] = true
	}
	for _, planned := range plan.Blocks {
		state, known := s.knownState(s.blockPath(id, planned.ID))
		if !known {
			record, err := s.readBlock(ctx, id, planned.ID)
			if err != nil {
				return 0, err
			}
			state = record.State
		}
		if state == reconciliation.BlockUnknown || state == reconciliation.BlockRunning {
			blocks[planned.ID] = true
		}
	}
	return len(blocks), nil
}

type reservation struct {
	entries int
	bytes   int64
}

// firstRemoval is read from the apply the index names or its removal takes back.
func (s *Store) firstRemoval(ctx context.Context, operation Operation, plan reconciliation.Plan) (reservation, error) {
	current, err := s.current(ctx)
	if err != nil {
		return reservation{}, err
	}
	key := operation.ID
	if current != "" && current != operation.ID {
		key = current + " " + operation.ID
	}
	if kept, read := s.reserves[key]; read {
		return kept, nil
	}
	head, headPlan := operation, plan
	if key != operation.ID {
		record, _, err := s.readOperation(ctx, current)
		if err != nil {
			return reservation{}, err
		}
		if record.Verb == reconciliation.Destroy {
			if record.Source == operation.ID {
				record = operation
			} else {
				current = record.Source
				if record, _, err = s.readOperation(ctx, current); err != nil {
					return reservation{}, err
				}
			}
		}
		if record.Verb != reconciliation.Apply {
			return reservation{}, RecordsDamaged.Fail("the indexed removal names a source that is no apply", "")
		}
		if record.ID != operation.ID {
			if headPlan, err = s.ReadPlan(ctx, current); err != nil {
				return reservation{}, err
			}
			head = record
		}
	}
	blocks, registration, err := s.removalOf(ctx, head, headPlan)
	if err != nil {
		return reservation{}, err
	}
	record, err := encodeOperation(head)
	if err != nil {
		return reservation{}, err
	}
	kept := removalPass(blocks, registration+len(record.registration)+record.statusLimit()+MaxIndexBytes)
	if s.reserves == nil {
		s.reserves = map[string]reservation{}
	}
	s.reserves[key] = kept
	return kept, nil
}

func (s *Store) roomOver(ctx context.Context, operation Operation, plan reconciliation.Plan) (Room, error) {
	blocks, encoded, err := s.removalOf(ctx, operation, plan)
	if err != nil {
		return Room{}, err
	}
	return RoomOf(blocks, encoded), nil
}

// removalOf sizes the removal the lineage's ownership fold decides, every
// frozen block included; removing nothing registers no plan.
func (s *Store) removalOf(ctx context.Context, operation Operation, plan reconciliation.Plan) (int, int, error) {
	if len(plan.Blocks) == 0 && operation.Predecessor == "" {
		return 0, 0, nil
	}
	removal, err := s.lineageRemoval(ctx, operation, plan)
	if err != nil {
		return 0, 0, err
	}
	encodedPlan, err := encode(removal, MaxPlanBytes)
	if err != nil {
		return 0, 0, boundError("lifecycle plan exceeds its encoded plan limit")
	}
	return RemovalBlocks(removal), len(encodedPlan), nil
}

func (s *Store) current(ctx context.Context) (string, error) {
	if data, read := s.expectation(indexPath); read {
		if data == nil {
			return "", nil
		}
		var index Index
		if err := json.Unmarshal(data, &index); err != nil {
			return "", recordError("the lifecycle operation index is unreadable")
		}
		return index.Current, nil
	}
	index, err := s.Index(ctx)
	return index.Current, err
}

func (s *Store) lineageRemoval(ctx context.Context, operation Operation, plan reconciliation.Plan) (reconciliation.Plan, error) {
	if operation.Predecessor == "" {
		return plan.Inverse()
	}
	chain, err := s.Lineage(ctx, operation, plan)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	members := make([]reconciliation.Member, 0, len(chain))
	for _, member := range chain {
		members = append(members, reconciliation.Member{Operation: member.Operation.ID, Plan: member.Plan, TakenBack: member.TakenBack})
	}
	lineage, err := reconciliation.LineageOf(members...)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	return lineage.Inverse()
}

// held counts the entries beneath target as the area's entry bound counts
// them, and the bytes their records hold as its byte bound does, leaving out
// skip and everything beneath it, and stops once the count passes MaxEntries.
func (s *Store) held(ctx context.Context, target, skip string) (int, int64, error) {
	entries, err := s.area.Entries(ctx, target)
	if err != nil {
		return 0, 0, err
	}
	count, size := 0, int64(0)
	for _, entry := range entries {
		name := path.Join(target, entry.Name)
		if name == skip {
			continue
		}
		count++
		if entry.Directory {
			nested, nestedSize, err := s.held(ctx, name, skip)
			if err != nil {
				return 0, 0, err
			}
			count, size = count+nested, size+nestedSize
		} else {
			size += entry.Size
		}
		if count > MaxEntries {
			break
		}
	}
	return count, size, nil
}

// outputRoom takes up to wanted bytes of what an attempt's retained output
// may still add to the log area beneath MaxContextLogBytes, and reports how
// many it took. Output that the area then refuses gives them back with
// returnRoom.
func (s *Store) outputRoom(ctx context.Context, wanted int) (int, error) {
	s.outputs.Lock()
	defer s.outputs.Unlock()
	if !s.measured {
		size, err := s.logBytes(ctx, "")
		if err != nil {
			return 0, err
		}
		s.measured, s.room = true, max(MaxContextLogBytes-size, 0)
	}
	taken := min(int64(wanted), s.room)
	s.room -= taken
	return int(taken), nil
}

// logBytes is what the log area holds beneath target, in every file.
func (s *Store) logBytes(ctx context.Context, target string) (int64, error) {
	entries, err := s.logs.Entries(ctx, target)
	if err != nil {
		return 0, err
	}
	size := int64(0)
	for _, entry := range entries {
		if !entry.Directory {
			size += entry.Size
			continue
		}
		nested, err := s.logBytes(ctx, path.Join(target, entry.Name))
		if err != nil {
			return 0, err
		}
		size += nested
	}
	return size, nil
}

func (s *Store) returnRoom(size int) {
	s.outputs.Lock()
	defer s.outputs.Unlock()
	s.room += int64(size)
}

// Claimed names every operation directory, in name order: each registered
// operation, each claim and each directory an interrupted registration left.
// It is exactly what the retained-operation bound counts.
func (s *Store) Claimed(ctx context.Context) ([]string, error) {
	entries, err := s.area.Entries(ctx, "")
	if err != nil {
		return nil, err
	}
	claimed := []string{}
	for _, entry := range entries {
		if entry.Directory {
			claimed = append(claimed, entry.Name)
		}
	}
	return claimed, nil
}

// RegisteredRevisions names every registration's input revision; one it cannot prove refuses.
func (s *Store) RegisteredRevisions(ctx context.Context) ([]string, error) {
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return nil, err
	}
	revisions := make([]string, 0, len(claimed))
	for _, id := range claimed {
		if !reconciliation.ValidOperationID(id) {
			return nil, recordError("the operation area holds a directory no operation names")
		}
		data, found, err := s.area.Read(ctx, s.operationPath(id), MaxOperationBytes)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		var registration operationRegistration
		if err := decodeUnder(data, MaxOperationBytes, &registration, s.running); err != nil {
			return nil, err
		}
		if registration.ID != id || registration.OwnershipID != s.area.ContextOwnershipID() || !reconciliation.ValidInputRevision(registration.Revision) {
			return nil, recordError("a registered operation names no input revision of its own context")
		}
		revisions = append(revisions, registration.Revision)
	}
	return revisions, nil
}

// Reclaim removes every operation directory that holds nothing, or only the
// records of a registration no operation the index reaches names; it keeps
// every directory with block records or other content.
func (s *Store) Reclaim(ctx context.Context) ([]string, error) {
	if err := s.finishCompaction(ctx); err != nil {
		return nil, err
	}
	reclaimed := []string{}
	err := s.eachIdle(ctx, func(idle idleDirectory) error {
		for _, record := range idle.records {
			if err := s.area.RemoveRecord(ctx, record.path, record.data); err != nil {
				return err
			}
		}
		for _, child := range idle.children {
			if err := s.area.RemoveDirectory(ctx, path.Join(idle.id, child)); err != nil {
				return err
			}
		}
		if err := s.area.RemoveDirectory(ctx, idle.id); err != nil {
			return err
		}
		reclaimed = append(reclaimed, idle.id)
		return nil
	})
	return reclaimed, err
}

// Idle names the directories a reclaim would remove now, and removes none.
func (s *Store) Idle(ctx context.Context) ([]string, error) {
	idle := []string{}
	err := s.eachIdle(ctx, func(directory idleDirectory) error {
		idle = append(idle, directory.id)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return idle, nil
}

type idleRecord struct {
	path string
	data []byte
}

type idleDirectory struct {
	id       string
	records  []idleRecord
	children []string
}

var registrationRecords = map[string]int{"plan.json": MaxPlanBytes, "operation.json": MaxOperationBytes, "status.json": MaxOperationStatusBytes}

// eachIdle visits, in name order, each directory a reclaim removes.
func (s *Store) eachIdle(ctx context.Context, visit func(idleDirectory) error) error {
	index, err := s.Index(ctx)
	if err != nil {
		return err
	}
	claimed, err := s.Claimed(ctx)
	if err != nil {
		return err
	}
	var linked map[string]bool
	proved := false
	for _, id := range claimed {
		if id == index.Current || id == index.Update || !reconciliation.ValidOperationID(id) {
			continue
		}
		children, empty, err := s.holdsNothing(ctx, id)
		if err != nil {
			return err
		}
		idle := idleDirectory{id: id, children: children}
		if !empty {
			if !proved {
				if linked, err = s.linkedFrom(ctx, index.Current, index.Update); err != nil {
					return err
				}
				proved = true
			}
			var interrupted bool
			if idle, interrupted, err = s.interrupted(ctx, id, linked); err != nil {
				return err
			}
			if !interrupted {
				continue
			}
		}
		if err := visit(idle); err != nil {
			return err
		}
	}
	return nil
}

// linkedFrom names the operations reached from current, or nothing when one cannot be read.
func (s *Store) linkedFrom(ctx context.Context, roots ...string) (map[string]bool, error) {
	linked := map[string]bool{}
	pending := []string{}
	for _, root := range roots {
		if root != "" {
			pending = append(pending, root)
		}
	}
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		if linked[id] {
			continue
		}
		linked[id] = true
		data, found, err := s.area.Read(ctx, s.operationPath(id), MaxOperationBytes)
		if err != nil {
			return nil, err
		}
		var registration operationRegistration
		if !found || decodeUnder(data, MaxOperationBytes, &registration, s.running) != nil {
			return nil, nil
		}
		links := []string{registration.PreviousPublished, registration.Predecessor, registration.Restores, registration.Source, registration.Replaces}
		if registration.Update != nil {
			links = append(links, registration.Update.Over, registration.Update.Prior)
		}
		for _, link := range links {
			if link == "" {
				continue
			}
			if !reconciliation.ValidOperationID(link) {
				return nil, nil
			}
			pending = append(pending, link)
		}
	}
	return linked, nil
}

// interrupted reports whether a directory holds only an unlinked registration's records.
func (s *Store) interrupted(ctx context.Context, id string, linked map[string]bool) (idleDirectory, bool, error) {
	if linked == nil || linked[id] {
		return idleDirectory{}, false, nil
	}
	entries, err := s.area.Entries(ctx, id)
	if err != nil {
		return idleDirectory{}, false, err
	}
	idle := idleDirectory{id: id}
	for _, entry := range entries {
		limit, record := registrationRecords[entry.Name]
		switch {
		case entry.Directory && entry.Name == "blocks":
			nested, err := s.area.Entries(ctx, path.Join(id, entry.Name))
			if err != nil || len(nested) != 0 {
				return idleDirectory{}, false, err
			}
			idle.children = append(idle.children, entry.Name)
		case !entry.Directory && record:
			data, found, err := s.area.Read(ctx, path.Join(id, entry.Name), limit)
			if err != nil || !found {
				return idleDirectory{}, false, err
			}
			idle.records = append(idle.records, idleRecord{path: path.Join(id, entry.Name), data: data})
		default:
			return idleDirectory{}, false, nil
		}
	}
	return idle, true, nil
}

// holdsNothing reports whether an operation directory holds at most an empty
// blocks/, and names it when it does.
func (s *Store) holdsNothing(ctx context.Context, id string) ([]string, bool, error) {
	entries, err := s.area.Entries(ctx, id)
	if err != nil {
		return nil, false, err
	}
	for _, entry := range entries {
		if !entry.Directory || entry.Name != "blocks" {
			return nil, false, nil
		}
	}
	children := []string{}
	for _, entry := range entries {
		nested, err := s.area.Entries(ctx, path.Join(id, entry.Name))
		if err != nil || len(nested) != 0 {
			return nil, false, err
		}
		children = append(children, entry.Name)
	}
	return children, true, nil
}

// Started reports whether an operation directory lists anything under its
// blocks, which only a registered operation's first start writes. A claimed
// directory, and the one an interrupted registration leaves, list nothing. It
// reads no record it finds.
func (s *Store) Started(ctx context.Context, id string) (bool, error) {
	entries, err := s.area.Entries(ctx, path.Join(id, "blocks"))
	if err != nil || len(entries) == 0 {
		return false, err
	}
	retired, err := s.retired(ctx, id)
	return !retired, err
}

func (s *Store) ensureOperation(ctx context.Context, id string) error {
	for _, directory := range []string{id, path.Join(id, "blocks")} {
		if err := s.area.EnsureDirectory(ctx, directory); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) operationPath(id string) string { return path.Join(id, "operation.json") }

func (s *Store) operationStatusPath(id string) string { return path.Join(id, "status.json") }

func (s *Store) statusHeadroom(id string) int64 {
	registration, _ := s.expectation(s.operationPath(id))
	status, _ := s.expectation(s.operationStatusPath(id))
	record := operationBytes{registration: registration}
	return int64(max(0, record.statusLimit()-len(status)))
}

func (s *Store) AdmitStatusUpdate(ctx context.Context, id string) error {
	if _, err := s.ReadOperation(ctx, id); err != nil {
		return err
	}
	_, used, err := s.area.Usage(ctx)
	if err != nil {
		return err
	}
	if used+s.statusHeadroom(id) > MaxBytes {
		return refuseAtTheBound("the operation area cannot hold the status update this action requires")
	}
	return nil
}

// ReadIndexedOperation reads the operation the held index bytes name.
func (s *Store) ReadIndexedOperation(ctx context.Context, expected []byte) (Operation, error) {
	index, err := s.Index(ctx)
	if err != nil {
		return Operation{}, err
	}
	read, _ := s.expectation(indexPath)
	if !bytes.Equal(read, expected) {
		return Operation{}, HistoryMoved()
	}
	if index.Current == "" {
		return Operation{}, nil
	}
	return s.ReadOperation(ctx, index.Current)
}

func (s *Store) ReadOperation(ctx context.Context, id string) (Operation, error) {
	operation, data, err := s.readOperation(ctx, id)
	if err != nil {
		return Operation{}, err
	}
	s.remember(s.operationPath(id), slices.Clone(data.registration))
	s.remember(s.operationStatusPath(id), slices.Clone(data.status))
	return operation, nil
}

// readOperation joins the write-once registration to only its own status,
// without establishing the expectation a later status update must find.
func (s *Store) readOperation(ctx context.Context, id string) (Operation, operationBytes, error) {
	var records operationBytes
	if !reconciliation.ValidOperationID(id) {
		return Operation{}, records, defectError("lifecycle operation identity is invalid")
	}
	data, found, err := s.area.Read(ctx, s.operationPath(id), MaxOperationBytes)
	if err != nil {
		return Operation{}, records, err
	}
	if !found {
		return Operation{}, records, operationsRecordMissing.Fail("the named lifecycle operation has no durable record", "")
	}
	var registration operationRegistration
	if err := decodeUnder(data, MaxOperationBytes, &registration, s.running); err != nil {
		return Operation{}, records, err
	}
	if registration.OwnershipID != s.area.ContextOwnershipID() {
		if reconciliation.ValidContextOwnershipID(registration.OwnershipID) {
			return Operation{}, records, errors.Join(ErrForeignOwner, recordError("lifecycle operation belongs to another context owner"))
		}
		return Operation{}, records, recordError("lifecycle operation has no valid context owner")
	}
	if registration.ID != id {
		return Operation{}, records, recordError("lifecycle operation record contradicts its location")
	}
	if registration.PreviousPublished == id || registration.Predecessor == id || registration.Restores == id ||
		registration.Source == id || registration.Replaces == id {
		return Operation{}, records, RecordsDamaged.Fail("a recorded operation links to itself", "")
	}
	contents, found, err := s.area.Read(ctx, s.operationStatusPath(id), MaxOperationStatusBytes)
	if err != nil {
		return Operation{}, records, err
	}
	if !found {
		return Operation{}, records, operationsRecordMissing.Fail("the named lifecycle operation has no durable status", "")
	}
	if len(data)+len(contents) > MaxOperationBytes {
		return Operation{}, records, recordError("lifecycle registration and status exceed their combined bound")
	}
	var status operationStatus
	if err := decodeOwned(contents, MaxOperationStatusBytes, &status, s.running, func() (Build, bool) {
		return Build{Executable: registration.Executable, AutomationDigest: registration.AutomationDigest}, validExecutable(registration.Executable)
	}); err != nil {
		return Operation{}, records, err
	}
	if status.RegistrationDigest != registrationDigest(data) {
		return Operation{}, records, RecordsDamaged.Fail("a lifecycle status names a different operation registration", "")
	}
	if status.PauseCause != pauseCause(status.State) {
		return Operation{}, records, recordError("lifecycle operation status has an invalid pause cause")
	}
	operation := registration.join(status)
	if err := validateOperation(operation); err != nil {
		return Operation{}, records, err
	}
	return operation, operationBytes{registration: data, status: contents}, nil
}

// ReadPlan reads an operation's frozen plan and holds it to the record of the
// same operation, as Register did: a plan whose digest or verb is not the one
// that record carries refuses, however valid it is. The record is read without
// being remembered, so a record another writer replaced since this store last
// read it still refuses the replacement guarded on that earlier read.
func (s *Store) ReadPlan(ctx context.Context, id string) (reconciliation.Plan, error) {
	if !reconciliation.ValidOperationID(id) {
		return reconciliation.Plan{}, defectError("lifecycle operation identity is invalid")
	}
	data, found, err := s.area.Read(ctx, path.Join(id, "plan.json"), MaxPlanBytes)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	if !found {
		return reconciliation.Plan{}, recordError("the named lifecycle operation has no frozen plan")
	}
	var plan reconciliation.Plan
	if err := s.decodeIn(ctx, id, data, MaxPlanBytes, &plan); err != nil {
		return reconciliation.Plan{}, err
	}
	// Rebuilding through NewPlan re-runs every structural rule, so a record
	// that decodes is still refused unless it is a plan this executable could
	// have produced.
	rebuilt, err := reconciliation.NewPlan(plan.Verb, definitions(plan))
	if err == nil {
		rebuilt, err = rebuilt.WithPreparation(plan.Preparation)
	}
	if err == nil {
		rebuilt, err = rebuilt.WithWithdraws(plan.Withdraws)
	}
	if err != nil {
		return reconciliation.Plan{}, s.planOtherBuild(ctx, id)
	}
	stored, err := plan.Digest()
	if err != nil {
		return reconciliation.Plan{}, err
	}
	rebuiltDigest, err := rebuilt.Digest()
	if err != nil || stored != rebuiltDigest {
		return reconciliation.Plan{}, s.planOtherBuild(ctx, id)
	}
	operation, _, err := s.readOperation(ctx, id)
	if err != nil {
		return reconciliation.Plan{}, err
	}
	if operation.PlanDigest != stored || operation.Verb != plan.Verb {
		return reconciliation.Plan{}, operationsPlanMismatch.Fail("the frozen plan is not the plan its operation recorded", "")
	}
	if err := checkContracts(operation, plan, s.kept); err != nil {
		return reconciliation.Plan{}, err
	}
	if err := checkPredecessor(operation, plan); err != nil {
		return reconciliation.Plan{}, err
	}
	if err := checkStage(operation, plan); err != nil {
		return reconciliation.Plan{}, err
	}
	return plan, nil
}

func (s *Store) planOtherBuild(ctx context.Context, id string) error {
	remedy := "destroy this context with the build that registered the operation, which its operation.json records"
	if operation, _, err := s.readOperation(ctx, id); err == nil {
		remedy = "destroy this context with " + buildName(Build{Executable: operation.Executable, AutomationDigest: operation.AutomationDigest}) + ", which registered the operation"
	}
	return operationsPlanOtherBuild.Fail("the frozen plan is not a plan this executable could have produced", remedy)
}

func checkPredecessor(operation Operation, plan reconciliation.Plan) error {
	if operation.Predecessor != "" {
		return nil
	}
	for _, block := range plan.Blocks {
		if len(block.Prerequisites) != 0 {
			return recordError("the frozen plan holds prerequisites beside an operation that names no predecessor")
		}
	}
	return nil
}

func definitions(plan reconciliation.Plan) []reconciliation.BlockDefinition {
	out := make([]reconciliation.BlockDefinition, 0, len(plan.Blocks))
	for _, block := range plan.Blocks {
		out = append(out, block.BlockDefinition)
	}
	return out
}

func (s *Store) UpdateOperation(ctx context.Context, operation Operation) error {
	registered := s.operationPath(operation.ID)
	registration, registeredRead := s.expectation(registered)
	target := s.operationStatusPath(operation.ID)
	expected, statusRead := s.expectation(target)
	if !registeredRead || registration == nil || !statusRead || expected == nil {
		return defectError("lifecycle operation replacement lacks its exact read expectation")
	}
	var previous operationRegistration
	if err := decodeUnder(registration, MaxOperationBytes, &previous, s.running); err != nil {
		return err
	}
	if operation.Source != previous.Source || operation.Predecessor != previous.Predecessor ||
		operation.Restores != previous.Restores || operation.Replaces != previous.Replaces ||
		operation.PreviousPublished != previous.PreviousPublished || operation.Invocation != previous.Invocation {
		return defectError("an operation update cannot change its registration links")
	}
	if operation.Executable != previous.Executable {
		return defectError("an operation update cannot change its registering build")
	}
	if previous.OwnershipID != s.area.ContextOwnershipID() || operation.OwnershipID != "" && operation.OwnershipID != previous.OwnershipID {
		return defectError("an operation update cannot change its context ownership identity")
	}
	operation.OwnershipID = previous.OwnershipID
	frozen, err := encode(registrationOf(operation), MaxOperationBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(frozen, registration) {
		return defectError("an operation status update cannot change its immutable registration")
	}
	if err := validateOperation(operation); err != nil {
		return err
	}
	updated, err := s.now()
	if err != nil {
		return err
	}
	operation.Updated = updated
	encoded, err := encodeOperationStatus(operation, registration)
	if err != nil {
		return err
	}
	current, found, err := s.area.Read(ctx, registered, MaxOperationBytes)
	if err != nil {
		return err
	}
	if !found || !bytes.Equal(current, registration) {
		return RecordsDamaged.Fail("the operation registration changed before its status could be updated", "")
	}
	if err := s.area.Replace(ctx, target, encoded, expected); err != nil {
		return err
	}
	s.remember(target, slices.Clone(encoded))
	return nil
}

func (s *Store) blockPath(id, block string) string {
	return path.Join(id, "blocks", block, "state.json")
}

func (s *Store) BlockStates(ctx context.Context, id string, plan reconciliation.Plan) (reconciliation.BlockStates, error) {
	states := make(reconciliation.BlockStates, len(plan.Blocks))
	for _, block := range plan.Blocks {
		record, err := s.readBlock(ctx, id, block.ID)
		if err != nil {
			return nil, err
		}
		states[block.ID] = record.State
	}
	return states, nil
}

// Block reports what one block's durable record proves. A reader outside the
// engine consumes it to reach the evidence an attempt published, so absence
// stays the pending record readBlock already reports rather than a failure.
func (s *Store) Block(ctx context.Context, id, block string) (BlockRecord, error) {
	return s.readBlock(ctx, id, block)
}

// LostBlockRecords names, in frozen order, each block of a plan that has no
// block record beside an attempt or resolution record of its own. A start
// publishes the block record before any attempt record, so such a block lost
// its record, and it reads back as pending as though it never started. The
// listing serves a refusal only: it reads no record it finds, and adopts and
// writes nothing.
func (s *Store) LostBlockRecords(ctx context.Context, id string, plan reconciliation.Plan) ([]string, error) {
	lost := []string{}
	for _, block := range plan.Blocks {
		_, recorded, err := s.readBlockRecord(ctx, id, block.ID)
		if err != nil {
			return nil, err
		}
		if recorded {
			continue
		}
		entries, err := s.area.Entries(ctx, path.Join(id, "blocks", block.ID))
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(entries, attemptRecordEntry) {
			lost = append(lost, block.ID)
		}
	}
	return lost, nil
}

// attemptRecordEntry reports whether an entry is a file named exactly as an
// attempt or a resolution record is published, with canonical numbers, so a
// staged file or any other name is never taken for one.
func attemptRecordEntry(entry Entry) bool {
	if entry.Directory {
		return false
	}
	numbers, found := strings.CutPrefix(entry.Name, "attempt-")
	if !found {
		return false
	}
	if numbers, found = strings.CutSuffix(numbers, ".json"); !found {
		return false
	}
	attempt, resolution, resolved := strings.Cut(numbers, "-resolution-")
	if _, err := reconciliation.ParseNumber(attempt); err != nil {
		return false
	}
	if !resolved {
		return true
	}
	_, err := reconciliation.ParseNumber(resolution)
	return err == nil
}

// Attempt reads one durable attempt record, including the evidence a completed
// one carries. It never reports a running attempt's absent evidence as content.
func (s *Store) Attempt(ctx context.Context, id, block string, number int) (Attempt, error) {
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return Attempt{}, err
	}
	data, found, err := s.area.Read(ctx, path.Join(id, "blocks", block, "attempt-"+name+".json"), MaxAttemptBytes)
	if err != nil {
		return Attempt{}, err
	}
	if !found {
		return Attempt{}, recordError("the lifecycle attempt record is missing")
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return Attempt{}, err
	}
	if err := validateAttempt(record); err != nil {
		return Attempt{}, err
	}
	if record.Block != block || record.Number != number {
		return Attempt{}, recordError("the lifecycle attempt record contradicts its location")
	}
	return record, nil
}

func (s *Store) readBlock(ctx context.Context, id, block string) (BlockRecord, error) {
	record, _, err := s.readBlockRecord(ctx, id, block)
	return record, err
}

// readBlockRecord also reports whether the record exists, because a start
// reasons from that: absence reads as pending, yet only a record that exists
// can prove which attempts it has already counted.
func (s *Store) readBlockRecord(ctx context.Context, id, block string) (BlockRecord, bool, error) {
	target := s.blockPath(id, block)
	data, found, err := s.area.Read(ctx, target, MaxAttemptBytes)
	if err != nil {
		return BlockRecord{}, false, err
	}
	if !found {
		s.remember(target, nil)
		s.knowState(target, reconciliation.BlockPending, true)
		return BlockRecord{Version: BlockRecordVersion, Block: block, State: reconciliation.BlockPending}, false, nil
	}
	var record BlockRecord
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return BlockRecord{}, false, err
	}
	if err := validateBlock(record); err != nil {
		return BlockRecord{}, false, err
	}
	if record.Block != block {
		return BlockRecord{}, false, recordError("lifecycle block record contradicts its location")
	}
	s.remember(target, slices.Clone(data))
	s.knowState(target, record.State, true)
	return record, true, nil
}

func (s *Store) publishBlock(ctx context.Context, id string, record BlockRecord) error {
	if err := validateBlock(record); err != nil {
		return err
	}
	encoded, err := encode(record, MaxAttemptBytes)
	if err != nil {
		return err
	}
	target := s.blockPath(id, record.Block)
	if err := s.area.EnsureDirectory(ctx, path.Join(id, "blocks", record.Block)); err != nil {
		return err
	}
	current, _ := s.expectation(target)
	if err := s.area.Replace(ctx, target, encoded, current); err != nil {
		s.knowState(target, "", false)
		return err
	}
	s.remember(target, slices.Clone(encoded))
	s.knowState(target, record.State, true)
	return nil
}

func (s *Store) knowState(target string, state reconciliation.BlockState, known bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if !known {
		delete(s.states, target)
		return
	}
	if s.states == nil {
		s.states = map[string]reconciliation.BlockState{}
	}
	s.states[target] = state
}

func (s *Store) knownState(target string) (reconciliation.BlockState, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	state, known := s.states[target]
	return state, known
}

// StartAttempt allocates the next attempt number and durably records running,
// naming build, before the caller performs any side effect. A start writes two
// records yet is one publication. The attempt record is created exclusively
// before the block record counts it, so the block record never names an
// attempt that has no record. A start that stops between the two leaves a
// running record of the next number that no effect ran under, because its
// caller begins nothing until a start returns; the next start adopts that
// record, rewritten to name its build, instead of refusing the number ever after.
func (s *Store) StartAttempt(ctx context.Context, id, block string, build Build) (int, error) {
	if err := validateBuild(build); err != nil {
		return 0, err
	}
	record, recorded, err := s.readBlockRecord(ctx, id, block)
	if err != nil {
		return 0, err
	}
	number := record.Attempts + 1
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return 0, err
	}
	target := path.Join(id, "blocks", block, "attempt-"+name+".json")
	existing, found, err := s.area.Read(ctx, target, MaxAttemptBytes)
	if err != nil {
		return 0, err
	}
	if found {
		adopted, err := s.adoptable(ctx, id, block, number, recorded, existing)
		if err != nil {
			return 0, err
		}
		if adopted.Build != build || adopted.Invocation != invocationFrom(ctx) {
			if err := s.adopt(ctx, target, adopted, build, existing); err != nil {
				return 0, err
			}
		}
	} else {
		// A block record exists before any of its attempts does, so an
		// attempt record beside no block record is a lost record and never
		// an interrupted start. This one reads exactly as the absence did.
		if !recorded {
			if err := s.publishBlock(ctx, id, record); err != nil {
				return 0, err
			}
		}
		started, err := s.now()
		if err != nil {
			return 0, err
		}
		attempt := Attempt{Version: AttemptVersion, Block: block, Number: number, Phase: "running", Invocation: invocationFrom(ctx), Build: build, Started: started, Updated: started}
		encoded, err := encode(attempt, MaxAttemptBytes)
		if err != nil {
			return 0, err
		}
		if err := s.area.EnsureDirectory(ctx, path.Join(id, "blocks", block)); err != nil {
			return 0, err
		}
		if err := s.area.WriteExclusive(ctx, target, encoded); err != nil {
			return 0, err
		}
	}
	record.Attempts = number
	record.State = reconciliation.BlockRunning
	if err := s.publishBlock(ctx, id, record); err != nil {
		return 0, err
	}
	return number, nil
}

// RollForward publishes the block state an observed step record gives when a cut left its block record behind it.
func (s *Store) RollForward(ctx context.Context, id, block string) (reconciliation.BlockState, bool, error) {
	record, recorded, err := s.readBlockRecord(ctx, id, block)
	if err != nil || !recorded || record.Attempts < 1 || record.State != reconciliation.BlockRunning && record.State != reconciliation.BlockUnknown {
		return record.State, false, err
	}
	resolution, resolved, err := s.LastResolution(ctx, id, block, record.Attempts)
	if err != nil {
		return record.State, false, err
	}
	var state reconciliation.BlockState
	switch {
	case resolved && resolution.Phase != "observed":
		return record.State, false, nil
	case resolved:
		_, state, err = reconciliation.RecordedResolution(resolution.Effect, resolution.Outcome)
	case record.State != reconciliation.BlockRunning:
		return record.State, false, nil
	default:
		attempt, err := s.Attempt(ctx, id, block, record.Attempts)
		if err != nil || attempt.Phase != "observed" {
			return record.State, false, err
		}
		if len(attempt.Renewed) != 0 {
			return s.finishRenewal(ctx, id, block, attempt.Renewed)
		}
		_, state, err = reconciliation.AttemptTransition(attempt.Outcome)
		if err != nil {
			return record.State, false, err
		}
	}
	if err != nil || state == record.State {
		return record.State, false, err
	}
	record.State = state
	if err := s.publishBlock(ctx, id, record); err != nil {
		return "", false, err
	}
	return state, true, nil
}

// adoptable proves that the record already at a block's next attempt number is
// an interrupted start of that block and nothing else: its block record exists
// and counts every earlier attempt, and the record is running, published no
// before-state and has no resolution allocated against it. Only such a record
// is one no effect can have run under; anything else there refuses rather than
// starting over an effect that may have begun or reusing a number.
func (s *Store) adoptable(ctx context.Context, id, block string, number int, recorded bool, data []byte) (Attempt, error) {
	if !recorded {
		return Attempt{}, recordError("the block holds an attempt record but no block record that counts it")
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return Attempt{}, err
	}
	if err := validateAttempt(record); err != nil {
		return Attempt{}, err
	}
	if record.Block != block || record.Number != number || record.Resolution != 0 {
		return Attempt{}, recordError("the lifecycle attempt record contradicts its location")
	}
	if record.Phase != "running" || len(record.Preparation) != 0 {
		return Attempt{}, recordError("the block's next attempt number already holds an attempt that may have begun its effect")
	}
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return Attempt{}, err
	}
	entries, err := s.area.Entries(ctx, path.Join(id, "blocks", block))
	if err != nil {
		return Attempt{}, err
	}
	prefix := "attempt-" + name + "-resolution-"
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name, prefix) {
			return Attempt{}, recordError("the block's next attempt number already has a resolution allocated against it")
		}
	}
	return record, nil
}

func (s *Store) adopt(ctx context.Context, target string, record Attempt, build Build, data []byte) error {
	updated, err := s.now()
	if err != nil {
		return err
	}
	invocation := invocationFrom(ctx)
	if record.Invocation != invocation {
		record.Started = updated
	}
	record.Build, record.Updated, record.Invocation = build, updated, invocation
	if err := validateAttempt(record); err != nil {
		return err
	}
	encoded, err := encode(record, MaxAttemptBytes)
	if err != nil {
		return err
	}
	return s.area.Replace(ctx, target, encoded, data)
}

// RecordPreparation publishes the before-state one running attempt observed,
// before that attempt is allowed to change the host. It never replaces a
// published preparation: the first record is the one a recovery reasons from.
func (s *Store) RecordPreparation(ctx context.Context, id, block string, number int, preparation json.RawMessage) error {
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return err
	}
	target := path.Join(id, "blocks", block, "attempt-"+name+".json")
	data, found, err := s.area.Read(ctx, target, MaxAttemptBytes)
	if err != nil {
		return err
	}
	if !found {
		return recordError("the lifecycle attempt record is missing its durable start")
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return err
	}
	if record.Phase != "running" || record.Block != block || record.Number != number || record.Resolution != 0 {
		return recordError("only a running lifecycle attempt may publish its before-state")
	}
	if len(record.Preparation) != 0 {
		if !bytes.Equal(record.Preparation, preparation) {
			return recordError("the lifecycle attempt published a different before-state")
		}
		return nil
	}
	updated, err := s.now()
	if err != nil {
		return err
	}
	record.Preparation, record.Updated = preparation, updated
	if err := validateAttempt(record); err != nil {
		return err
	}
	encoded, err := encode(record, MaxAttemptBytes)
	if err != nil {
		return err
	}
	return s.area.Replace(ctx, target, encoded, data)
}

func (s *Store) CompleteAttempt(ctx context.Context, id, block string, number int, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState, evidence json.RawMessage, warnings ...Warning) error {
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return err
	}
	return s.completeRecord(ctx, id, block, path.Join(id, "blocks", block, "attempt-"+name+".json"), number, 0, outcome, effect, state, evidence, nil, warnings)
}

func (s *Store) CompleteAttemptWithFailure(ctx context.Context, id, block string, number int, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState, evidence json.RawMessage, failure *ObservationFailure) error {
	name, err := reconciliation.FormatNumber(number)
	if err != nil {
		return err
	}
	return s.completeRecord(ctx, id, block, path.Join(id, "blocks", block, "attempt-"+name+".json"), number, 0, outcome, effect, state, evidence, failure, nil)
}

// StartResolution allocates and durably records the resolution identity, naming
// build, and its log before any observation begins, so an observation can never
// happen under an identity that was never reserved; removal marks a removal's.
func (s *Store) StartResolution(ctx context.Context, id, block string, attempt int, build Build, removal bool) (int, error) {
	if err := validateBuild(build); err != nil {
		return 0, err
	}
	attemptName, err := reconciliation.FormatNumber(attempt)
	if err != nil {
		return 0, err
	}
	entries, err := s.area.Entries(ctx, path.Join(id, "blocks", block))
	if err != nil {
		return 0, err
	}
	prefix := "attempt-" + attemptName + "-resolution-"
	next := 1
	for _, entry := range entries {
		if entry.Directory || len(entry.Name) != len(prefix)+11 || entry.Name[:len(prefix)] != prefix {
			continue
		}
		number, err := reconciliation.ParseNumber(entry.Name[len(prefix) : len(prefix)+6])
		if err != nil {
			return 0, err
		}
		if number >= next {
			next = number + 1
		}
	}
	name, err := reconciliation.FormatNumber(next)
	if err != nil {
		return 0, err
	}
	started, err := s.now()
	if err != nil {
		return 0, err
	}
	record := Attempt{Version: AttemptVersion, Block: block, Number: attempt, Resolution: next, Removal: removal, Phase: "running", Invocation: invocationFrom(ctx), Build: build, Started: started, Updated: started}
	encoded, err := encode(record, MaxAttemptBytes)
	if err != nil {
		return 0, err
	}
	if err := s.area.WriteExclusive(ctx, path.Join(id, "blocks", block, prefix+name+".json"), encoded); err != nil {
		return 0, err
	}
	return next, nil
}

// CompleteResolution records the outcome it is given, as CompleteAttempt does,
// so a resolution reads back what its capability proved rather than an
// outcome the store derived from the effect. A resolution whose observation
// could not run also records the failure it reported.
func (s *Store) CompleteResolution(ctx context.Context, id, block string, attempt, resolution int, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState, evidence json.RawMessage, failure *ObservationFailure) error {
	attemptName, err := reconciliation.FormatNumber(attempt)
	if err != nil {
		return err
	}
	name, err := reconciliation.FormatNumber(resolution)
	if err != nil {
		return err
	}
	target := path.Join(id, "blocks", block, "attempt-"+attemptName+"-resolution-"+name+".json")
	return s.completeRecord(ctx, id, block, target, attempt, resolution, outcome, effect, state, evidence, failure, nil)
}

// LastResolution reads the last resolution allocated against one attempt and
// reports whether there is one. Only an unproved attempt is resolved, and each
// resolution supersedes the one before it, so the last one is the record that
// settled its block. Only a file named as a resolution record of that attempt
// is read, and one whose number is not canonical refuses rather than being
// passed over.
func (s *Store) LastResolution(ctx context.Context, id, block string, attempt int) (Attempt, bool, error) {
	attemptName, err := reconciliation.FormatNumber(attempt)
	if err != nil {
		return Attempt{}, false, err
	}
	entries, err := s.area.Entries(ctx, path.Join(id, "blocks", block))
	if err != nil {
		return Attempt{}, false, err
	}
	prefix := "attempt-" + attemptName + "-resolution-"
	last := 0
	for _, entry := range entries {
		digits, found := strings.CutPrefix(entry.Name, prefix)
		if entry.Directory || !found {
			continue
		}
		if digits, found = strings.CutSuffix(digits, ".json"); !found {
			continue
		}
		number, err := reconciliation.ParseNumber(digits)
		if err != nil {
			return Attempt{}, false, err
		}
		last = max(last, number)
	}
	if last == 0 {
		return Attempt{}, false, nil
	}
	name, err := reconciliation.FormatNumber(last)
	if err != nil {
		return Attempt{}, false, err
	}
	data, found, err := s.area.Read(ctx, path.Join(id, "blocks", block, prefix+name+".json"), MaxAttemptBytes)
	if err != nil {
		return Attempt{}, false, err
	}
	if !found {
		return Attempt{}, false, recordError("the lifecycle resolution record is missing")
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return Attempt{}, false, err
	}
	if err := validateAttempt(record); err != nil {
		return Attempt{}, false, err
	}
	if record.Block != block || record.Number != attempt || record.Resolution != last {
		return Attempt{}, false, recordError("the lifecycle resolution record contradicts its location")
	}
	return record, true, nil
}

func (s *Store) completeRecord(ctx context.Context, id, block, target string, number, resolution int, outcome reconciliation.Outcome, effect reconciliation.EffectState, state reconciliation.BlockState, evidence json.RawMessage, failure *ObservationFailure, warnings []Warning) error {
	data, found, err := s.area.Read(ctx, target, MaxAttemptBytes)
	if err != nil {
		return err
	}
	if !found {
		return recordError("the lifecycle attempt record is missing its durable start")
	}
	updated, err := s.now()
	if err != nil {
		return err
	}
	var record Attempt
	if err := s.decodeIn(ctx, id, data, MaxAttemptBytes, &record); err != nil {
		return err
	}
	if record.Phase != "running" || record.Block != block || record.Number != number || record.Resolution != resolution {
		return recordError("the lifecycle attempt record contradicts its completion")
	}
	record.Phase, record.Outcome, record.Effect, record.Updated = "observed", outcome, effect, updated
	record.Evidence, record.Failure = evidence, failure
	encoded, err := warnedRecord(record, warnings)
	if err != nil {
		return err
	}
	if err := s.area.Replace(ctx, target, encoded, data); err != nil {
		return err
	}
	current, err := s.readBlock(ctx, id, block)
	if err != nil {
		return err
	}
	current.State = state
	return s.publishBlock(ctx, id, current)
}

func warnedRecord(record Attempt, warnings []Warning) ([]byte, error) {
	if len(warnings) != 0 {
		warned := record
		warned.Warnings = slices.Clone(warnings)
		if validateAttempt(warned) == nil {
			if encoded, err := encode(warned, MaxAttemptBytes); err == nil {
				return encoded, nil
			}
		}
	}
	if err := validateAttempt(record); err != nil {
		return nil, err
	}
	return encode(record, MaxAttemptBytes)
}

// LastAttempt names the attempt an unresolved block is waiting on, so a
// resolution is always allocated against the exact effect that is unknown.
func (s *Store) LastAttempt(ctx context.Context, id, block string) (int, error) {
	record, err := s.readBlock(ctx, id, block)
	if err != nil {
		return 0, err
	}
	if record.Attempts < 1 {
		return 0, recordError("the block has no durable attempt to resolve")
	}
	return record.Attempts, nil
}

func checkContracts(operation Operation, plan reconciliation.Plan, admitted map[string]KeptNeed) error {
	mismatch := recordError("lifecycle operation execution contracts do not match its plan")
	used, needs := map[string]bool{}, map[KeptNeed]bool{}
	for _, block := range plan.Blocks {
		used[block.Implementation] = true
		if operation.Verb == reconciliation.Destroy && block.Inverse != nil {
			needs[KeepsHosts] = needs[KeepsHosts] || len(block.Inverse.KeptHosts) != 0
			needs[BlanksRoots] = needs[BlanksRoots] || len(block.Inverse.Blanks) != 0
		}
	}
	recorded := map[KeptNeed]bool{}
	for implementation, fingerprint := range operation.Contracts {
		if fingerprint == "" {
			return mismatch
		}
		if used[implementation] {
			continue
		}
		need := admitted[implementation]
		if need == 0 || !needs[need] {
			return mismatch
		}
		recorded[need] = true
	}
	if needs[BlanksRoots] && !recorded[BlanksRoots] {
		return mismatch
	}
	for implementation := range used {
		if operation.Contracts[implementation] == "" {
			return mismatch
		}
	}
	return nil
}
