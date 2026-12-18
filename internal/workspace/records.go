package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
)

var damagedRecords = errors.New("safety.unknown-state: current records and operation history disagree, preserve both and verify a recovery archive")

// Before 1.0 the format changes without conversion. A build reads only its
// own format and never part of another.
const recordsFormat = 1

var otherFormat = errors.New("state.store-format: another Bootwright build wrote these records, use that build, or review context delete --abandon or controller uninstall --discard-unreadable")

type storedState struct {
	Format int `json:"format"`
	*engine.State
}

func encodeState(state *engine.State) ([]byte, error) {
	return json.Marshal(storedState{recordsFormat, state})
}

func decodeState(data []byte) (*engine.State, error) {
	var marker struct {
		Format json.RawMessage `json:"format"`
	}
	if json.Unmarshal(data, &marker) != nil {
		return nil, damagedRecords
	}
	if string(marker.Format) != "1" {
		return nil, otherFormat
	}
	state := &engine.State{}
	if canonicaljson.DecodeClosed(data, &storedState{State: state}) != nil {
		return nil, otherFormat
	}
	return state, nil
}

func (c Context) Records() (*engine.State, error) {
	// A reader can cross the two atomic renames. Retry a disagreement once
	// without waiting for a writer. Never synthesize an empty ownership ledger.
	for range 2 {
		if pending, _, err := c.pendingRecords(); err != nil || pending != nil {
			return pending, err
		}
		data, err := nativefs.ReadPrivate(filepath.Join(c.dir, "records"))
		if errors.Is(err, os.ErrNotExist) {
			if c.checkJournal(&engine.State{}) != nil {
				continue
			}
			return &engine.State{}, nil
		}
		if err != nil {
			return nil, err
		}
		state, err := decodeState(data)
		if err != nil {
			return nil, err
		}
		if state.Records == nil || state.Last == nil || state.Last.Plan == nil || !operationID.MatchString(state.Last.ID) {
			return nil, damagedRecords
		}
		journal, err := nativefs.ReadPrivate(filepath.Join(c.dir, "operations", state.Last.ID+".json"))
		if err == nil && bytes.Equal(journal, data) {
			state.Revision = sha256.Sum256(data)
			return state, nil
		}
	}
	return nil, damagedRecords
}

// Recovery includes only its selected state. Recreate its matching operation
// snapshot before activating the directory, without inventing log events.
func (c Context) restoreRecords(state *engine.State) error {
	data, err := encodeState(state)
	if err != nil {
		return err
	}
	dir := filepath.Join(c.dir, "operations")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = writeFile(filepath.Join(dir, state.Last.ID+".json"), data); err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, "records"), data)
}

func (c Context) Save(state *engine.State) error {
	_, err := c.SaveWithEvent(state)
	return err
}

// SaveWithEvent returns the same event that was appended to the operation log.
// Callers can display it after releasing the records lock.
func (c Context) SaveWithEvent(state *engine.State) (Event, error) {
	data, err := encodeState(state)
	if err != nil {
		return Event{}, err
	}
	op := state.Last
	if op == nil || !operationID.MatchString(op.ID) {
		return Event{}, errors.New("invalid operation identity")
	}
	// Compare before publishing *either* history or current state. The
	// long-lived operations lock alone cannot reject a stale snapshot
	// handed back after its original holder exited.
	unlock, err := c.lock("records", false)
	if err != nil {
		return Event{}, err
	}
	defer unlock()
	pending, raw, err := c.pendingRecords()
	if err != nil {
		return Event{}, err
	}
	if pending != nil {
		if err = c.publishRecords(pending.Last.ID, raw); err != nil {
			return Event{}, err
		}
	}
	path := filepath.Join(c.dir, "records")
	prior, err := nativefs.ReadPrivate(path)
	var revision [sha256.Size]byte
	if err == nil {
		revision = sha256.Sum256(prior)
	} else if !os.IsNotExist(err) {
		return Event{}, err
	} else if c.checkJournal(&engine.State{}) != nil {
		return Event{}, damagedRecords
	}
	if revision != state.Revision {
		return Event{}, errors.New("safety.unknown-state: operation records changed")
	}
	dir := filepath.Join(c.dir, "operations")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Event{}, err
	}
	if err = c.prepareRecords(revision, data); err != nil {
		return Event{}, err
	}
	if err = c.publishRecords(op.ID, data); err != nil {
		return Event{}, err
	}
	state.Revision = sha256.Sum256(data)
	event := latestEvent(state)
	return event, c.appendEvent(event)
}

func (c Context) Hold() (func(), error) { return c.lock("operations", false) }

var operationID = regexp.MustCompile("^op-[a-f0-9]{32}$")

type Event struct {
	Time      time.Time `json:"time"`
	Operation string    `json:"operation"`
	Step      string    `json:"step,omitempty"`
	Outcome   string    `json:"outcome"`
}

func latestEvent(state *engine.State) Event {
	op := state.Last
	event := Event{Time: time.Now().UTC(), Operation: op.ID, Outcome: "started"}
	if op.Complete {
		event.Outcome = "done"
	} else {
		var last time.Time
		consider := func(id string, r engine.Record) {
			if r.Operation == op.ID && r.ObservedAt.After(last) {
				last = r.ObservedAt
				event.Step, event.Outcome = id, r.Outcome
			}
		}
		for id, r := range state.Records {
			consider(id, r)
		}
		for id, history := range state.Retired {
			if len(history) > 0 {
				consider(id, history[len(history)-1])
			}
		}
	}
	return event
}

func (c Context) appendEvent(event Event) error {
	file, err := nativefs.OpenPrivate(filepath.Join(c.dir, "operations", event.Operation+".log"), true)
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewEncoder(file).Encode(event)
}

func (c Context) openEvents(id string) (*os.File, error) {
	if !operationID.MatchString(id) {
		return nil, errors.New("invalid operation ID")
	}
	return nativefs.OpenPrivate(filepath.Join(c.dir, "operations", id+".log"), false)
}

// HasEvents checks for a readable operation log without loading its history.
func (c Context) HasEvents(id string) bool {
	f, err := c.openEvents(id)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	return err == nil && info.Size() > 0
}

func (c Context) Events(id string) ([]Event, error) {
	f, err := c.openEvents(id)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var events []Event
	for dec.More() {
		var event Event
		if err = dec.Decode(&event); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func (c Context) Running() bool {
	release, err := c.lock("operations", true)
	if err != nil {
		return errors.Is(err, syscall.EWOULDBLOCK)
	}
	release()
	return false
}
