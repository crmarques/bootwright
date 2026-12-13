package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type BranchStatus struct {
	CheckedThrough string            `json:"checkedThrough,omitempty"`
	Confirmed      string            `json:"confirmed,omitempty"`
	Compatible     string            `json:"compatible,omitempty"`
	Checked        map[string]string `json:"checked,omitempty"`
	State          string            `json:"state"`
	Head           string            `json:"head,omitempty"`
	Server         string            `json:"server,omitempty"`
	LastSync       time.Time         `json:"lastSync,omitzero"`
	Failed         time.Time         `json:"lastFailure,omitzero"`
	Note           string            `json:"note,omitempty"`
}

func (c Context) SaveSyncStatus(s BranchStatus) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.repository, "bootwright-sync.json"), data)
}
func (c Context) SyncStatus() (BranchStatus, error) {
	var s BranchStatus
	data, err := os.ReadFile(filepath.Join(c.repository, "bootwright-sync.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

// SyncBranch fetches only the verified branch, without creating remote
// tracking refs. HEAD advances by compare-and-swap after ancestry checks.
func (c Context) SyncBranch(ctx context.Context, remote HTTPSRemote, published string, dry bool) (s BranchStatus, err error) {
	s, err = c.SyncStatus()
	if err != nil {
		return s, err
	}
	if !dry {
		defer func() {
			if err == nil {
				s.Confirmed = s.Server
				s.LastSync = time.Now().UTC()
				s.Failed = time.Time{}
			} else {
				s.Failed = time.Now().UTC()
			}
			e := c.SaveSyncStatus(s)
			if e != nil {
				err = e
			}
		}()
	}
	s.Note = ""
	s.State = "diverged"
	s.Head, err = c.Head(ctx)
	if err != nil || published == "" || c.FastForward(ctx, published, s.Head) != nil {
		return s, Diverged
	}
	s.Server, err = c.RemoteHead(ctx, remote)
	if err != nil {
		s.State = "unreachable"
		s.Note = "git.server-unreachable"
		return s, err
	}
	if s.Server == "" || s.Confirmed != "" && c.FastForward(ctx, s.Confirmed, s.Head) != nil {
		return s, Diverged
	}
	if s.Head == s.Server {
		s.State = "in-sync"
		return s, nil
	}
	if c.FastForward(ctx, s.Server, s.Head) == nil {
		if c.FastForward(ctx, published, s.Server) != nil || c.FastForward(ctx, s.Confirmed, s.Server) != nil {
			return s, Diverged
		}
		s.State = "ahead"
		return s, nil
	}
	if dry {
		s.State = "fetch-required"
		return s, nil
	}
	if _, err = c.transfer(ctx, remote, "fetch", "--quiet", "--no-auto-maintenance", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", remote.URL, "refs/heads/"+remote.Branch); err != nil {
		s.State = "unreachable"
		s.Note = "git.server-unreachable"
		return s, err
	}
	if c.FastForward(ctx, s.Head, s.Server) != nil {
		return s, Diverged
	}
	if _, err = c.Files(ctx, s.Server); err != nil {
		return s, err
	}
	confirmed, e := c.RemoteHead(ctx, remote)
	if e != nil {
		s.State = "unreachable"
		s.Note = "git.server-unreachable"
		return s, e
	}
	if confirmed != s.Server {
		return s, Diverged
	}
	if _, err = c.git(ctx, nil, "update-ref", "HEAD", s.Server, s.Head); err != nil {
		return s, Diverged
	}
	s.Head = s.Server
	s.State = "in-sync"
	return s, nil
}

// CommitsSince returns the full history in parent-before-child order.
func (c Context) CommitsSince(ctx context.Context, base, head string) ([]string, error) {
	if c.FastForward(ctx, base, head) != nil {
		return nil, Diverged
	}
	args := []string{"rev-list", "--reverse", "--topo-order", head}
	if base != "" {
		args = append(args, "^"+base)
	}
	data, err := c.oid(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(data), nil
}
