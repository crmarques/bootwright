package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ReaderRepair changes only how the controller fetches a recorded project.
// It confers no push permission and cannot select a different endpoint.
type ReaderRepair struct {
	Object   string `json:"object"`
	Identity string `json:"identity"`
	Previous string `json:"previous"`
	Secret   string `json:"secret"`
	Version  string `json:"version"`
}

func (c Context) repairs(server string) (string, []ReaderRepair, error) {
	if !validName.MatchString(server) {
		return "", nil, Diverged
	}
	path := filepath.Join(c.dir, "reader-"+server+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil, nil
	}
	var repairs []ReaderRepair
	if err != nil || json.Unmarshal(data, &repairs) != nil {
		return "", nil, Diverged
	}
	return path, repairs, nil
}

func (c Context) ReaderVersion(server, object, identity, secret, previous string) (string, error) {
	_, repairs, err := c.repairs(server)
	if err != nil {
		return "", err
	}
	for _, r := range repairs {
		if r.Object == object && r.Identity == identity && r.Secret == secret && r.Previous == previous {
			return r.Version, nil
		}
	}
	return previous, nil
}

// Caller holds Maintenance. A single rename switches all project readers.
// Retain earlier overrides for any projects outside this repair.
func (c Context) RepairReaders(server string, changes []ReaderRepair) error {
	path, prior, err := c.repairs(server)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, r := range changes {
		if seen[r.Object] || r.Identity == "" || r.Secret == "" || r.Version == "" || r.Previous == "" || r.Version == r.Previous {
			return Diverged
		}
		seen[r.Object] = true
	}
	for _, r := range prior {
		if !seen[r.Object] {
			changes = append(changes, r)
		}
	}
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// VerifyReader fetches into a disposable bare repository. No tracking ref,
// sync watermark, public branch or controller branch can move during repair.
func (c Context) VerifyReader(ctx context.Context, r HTTPSRemote, head string) error {
	dir, err := os.MkdirTemp("", "bootwright-fetch-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	c.repository = dir
	return c.reconstructBranch(ctx, recoveryGrant{URL: r.URL, Branch: r.Branch, Commit: head, Username: string(r.User), Password: string(r.Password), CA: string(r.CA)})
}
