package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
)

func (c Context) Records() (*engine.State, error) {
	data, err := os.ReadFile(filepath.Join(c.dir, "records"))
	if errors.Is(err, os.ErrNotExist) {
		return &engine.State{}, nil
	}
	if err != nil {
		return nil, err
	}
	var state engine.State
	if json.Unmarshal(data, &state) != nil || state.Records == nil || state.Last == nil || state.Last.Plan == nil {
		return nil, errors.New("safety.unknown-state: unreadable operation records")
	}
	state.Revision = sha256.Sum256(data)
	return &state, nil
}

func (c Context) Save(state *engine.State) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	op := state.Last
	if op == nil || !operationID.MatchString(op.ID) {
		return errors.New("invalid operation identity")
	}
	// Compare before publishing *either* history or current state. The
	// long-lived operations lock alone cannot reject a stale snapshot
	// handed back after its original holder exited.
	unlock, err := c.lock("records", false)
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(c.dir, "records")
	prior, err := os.ReadFile(path)
	var revision [sha256.Size]byte
	if err == nil {
		revision = sha256.Sum256(prior)
	} else if !os.IsNotExist(err) {
		return err
	}
	if revision != state.Revision {
		return errors.New("safety.unknown-state: operation records changed")
	}
	dir := filepath.Join(c.dir, "operations")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = writeFile(filepath.Join(dir, op.ID+".json"), data); err != nil {
		return err
	}
	if err = writeFile(path, data); err != nil {
		return err
	}
	state.Revision = sha256.Sum256(data)
	return c.appendEvent(state)
}

func (c Context) Hold() (func(), error) { return c.lock("operations", false) }

var operationID = regexp.MustCompile("^op-[a-f0-9]{32}$")

type Event struct {
	Time      time.Time `json:"time"`
	Operation string    `json:"operation"`
	Step      string    `json:"step,omitempty"`
	Outcome   string    `json:"outcome"`
}

func (c Context) appendEvent(state *engine.State) error {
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
	file, err := os.OpenFile(filepath.Join(c.dir, "operations", op.ID+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	return json.NewEncoder(file).Encode(event)
}

func (c Context) Events(id string) ([]Event, error) {
	if !operationID.MatchString(id) {
		return nil, errors.New("invalid operation ID")
	}
	f, err := os.Open(filepath.Join(c.dir, "operations", id+".log"))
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
