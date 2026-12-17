package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
)

// The fsynced intent is the commit point. Both the current ledger and the
// history snapshot are projections. Readers never repair files in a preview.
type recordIntent struct {
	Owner         string
	Before, After [32]byte
	Data          json.RawMessage
}

func (c Context) prepareRecords(before [32]byte, data []byte) error {
	raw, err := json.Marshal(recordIntent{c.ID, before, sha256.Sum256(data), data})
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, "records.pending"), raw)
}
func (c Context) pendingRecords() (*engine.State, []byte, error) {
	raw, err := nativefs.ReadPrivate(filepath.Join(c.dir, "records.pending"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	var intent recordIntent
	if err != nil || canonicaljson.DecodeClosed(raw, &intent) != nil || intent.Owner != c.ID || sha256.Sum256(intent.Data) != intent.After {
		return nil, nil, damagedRecords
	}
	s, err := decodeState(intent.Data)
	if err != nil {
		return nil, nil, err
	}
	if s.Last == nil || !operationID.MatchString(s.Last.ID) || s.Last.Plan == nil || s.Records == nil {
		return nil, nil, damagedRecords
	}
	for i, name := range []string{"records", "operations/" + s.Last.ID + ".json"} {
		prior, e := nativefs.ReadPrivate(filepath.Join(c.dir, name))
		if errors.Is(e, os.ErrNotExist) && (i == 1 || intent.Before == [32]byte{}) {
			continue
		}
		sum := sha256.Sum256(prior)
		if e != nil || sum != intent.After && sum != intent.Before {
			return nil, nil, damagedRecords
		}
	}
	s.Revision = intent.After
	return s, intent.Data, nil
}

// Caller holds the stable records lock. Replay is idempotent even when a
// subsequent crash interrupts recovery between the very same two renames.
func (c Context) publishRecords(id string, data []byte) error {
	if err := writeFile(filepath.Join(c.dir, "operations", id+".json"), data); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(c.dir, "records"), data); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(c.dir, "records.pending")); err != nil {
		return err
	}
	return syncDir(c.dir)
}
