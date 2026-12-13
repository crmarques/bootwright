package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// Reveal records access before releasing exactly one part. The durable
// audit contains names and version IDs only.
func (c Context) Reveal(name, part, typ string) ([]byte, error) {
	unlock, err := c.lock("keyring", true)
	if err != nil {
		return nil, err
	}
	defer unlock()
	ring, err := c.Keyring()
	if err != nil {
		return nil, err
	}
	v := ring.Current(name)
	if v.Type != typ || len(v.Parts[part]) == 0 {
		return nil, invalidValue
	}
	event, err := json.Marshal(map[string]any{
		"account": c.account, "context": c.ID, "time": time.Now().UTC(),
		"object": name, "part": part, "version": v.ID,
	})
	if err != nil {
		return nil, err
	}
	path := filepath.Join(c.dir, "reveals.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(append(event, '\n')); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err = syncDir(c.dir); err != nil {
		return nil, err
	}
	return v.Parts[part], nil
}
