package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/trust"
)

// Replacement shows identities only. Current branch tips and credential
// versions survive. An archive must never supersede later native evidence.
type Replacement struct {
	Heads       map[string]string `json:"preservedHeads"`
	Versions    map[string]string `json:"preservedVersions,omitempty"`
	Incoming    map[string]string `json:"archiveVersions,omitempty"`
	Records     []string          `json:"recordsToRestore,omitempty"`
	Retained    []string          `json:"retainedRecords,omitempty"`
	Unreadable  bool              `json:"keyringUnreadable,omitempty"`
	Fingerprint string            `json:"fingerprint"`
}

var changedRecovery = diagnostics.ErrRecoveryIncomplete.Detail("later evidence conflicts with the selected point")

func (r *Restore) Replacement() *Replacement {
	if r.replacement == nil {
		return nil
	}
	p := *r.replacement
	p.Heads = maps.Clone(p.Heads)
	p.Versions = maps.Clone(p.Versions)
	p.Incoming = maps.Clone(p.Incoming)
	p.Records = slices.Clone(p.Records)
	p.Retained = slices.Clone(p.Retained)
	return &p
}

// A missing records file can coexist with a later operation saved to
// disk before the process stopped. Never let the archive erase that fact.
func (c Context) checkJournal(selected *engine.State) error {
	dir := filepath.Join(c.dir, "operations")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		if !operationID.MatchString(id) || selected.Last == nil {
			return changedRecovery
		}
		data, err := nativefs.ReadPrivate(filepath.Join(dir, entry.Name()))
		if err != nil {
			return changedRecovery
		}
		prior, err := decodeState(data)
		if err != nil || prior.Last == nil || prior.Last.ID != id {
			return changedRecovery
		}
		if id == selected.Last.ID {
			// Compare persisted state. A writer's in-memory revision is
			// deliberately absent from both history and backup archives.
			prior.Revision = selected.Revision
			if !reflect.DeepEqual(prior, selected) {
				return changedRecovery
			}
		} else if !prior.Last.Started.Before(selected.Last.Started) {
			return changedRecovery
		}
	}
	return nil
}

func (r *Restore) reviewReplacement(ctx context.Context, c Context) (*Replacement, error) {
	if c.ID != r.archive.Point.Owner {
		return nil, errors.New("state.context-exists")
	}
	if held, err := c.Recovery(); err != nil || held != nil {
		return nil, errors.New("state.recovery-required")
	}
	current, err := c.Records()
	if err != nil {
		return nil, err
	}
	if current.OpenIntents().Any() {
		return nil, changedRecovery
	}
	archived := r.archive.State
	if err = c.checkJournal(archived); err != nil {
		return nil, err
	}
	p := &Replacement{Heads: map[string]string{}, Versions: map[string]string{}, Incoming: map[string]string{}}
	if current.Last != nil {
		// A transfer, retirement or newer operation is never undone by restore.
		// Recover such a controller from a point that includes those outcomes.
		if !reflect.DeepEqual(current.Records, archived.Records) || !reflect.DeepEqual(current.Retired, archived.Retired) || !current.Last.Complete {
			return nil, changedRecovery
		}
		p.Retained = slices.Sorted(maps.Keys(current.Records))
	} else {
		p.Records = slices.Sorted(maps.Keys(archived.Records))
	}
	repos, err := c.repositories()
	if err != nil {
		return nil, err
	}
	refs := map[string]repositoryCopy{}
	for name, repo := range repos {
		branches, err := repo.branches(ctx)
		if err != nil {
			return nil, err
		}
		if saved, exists := r.archive.Git[name]; exists && branches.Branch != saved.Branch {
			return nil, changedRecovery
		}
		p.Heads[name] = branches.Refs[branches.Branch]
		refs[name] = branches
	}
	ring, err := c.Keyring()
	if err != nil {
		p.Unreadable = true
	}
	for name := range ring {
		p.Versions[name] = ring.Current(name).ID
	}
	incoming, err := decryptRing(c.ID, r.archive.Key, r.archive.Keyring)
	if err != nil {
		return nil, err
	}
	for name := range incoming {
		p.Incoming[name] = incoming.Current(name).ID
	}
	hosts, err := c.Hosts()
	if err != nil {
		return nil, err
	}
	sealed, err := nativefs.ReadPrivate(filepath.Join(c.dir, "keyring"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	raw, err := json.Marshal([]any{refs, current, hosts, sha256.Sum256(sealed)})
	if err != nil {
		return nil, err
	}
	p.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(raw))
	return p, nil
}

func (r *Restore) mergeSecrets(c Context) error {
	incoming, err := decryptRing(c.ID, r.archive.Key, r.archive.Keyring)
	if err != nil {
		return err
	}
	live, err := c.Keyring()
	if err != nil && !r.replacement.Unreadable {
		return err
	}
	for name, versions := range live {
		byID := map[string]Version{}
		for _, v := range versions {
			byID[v.ID] = v
		}
		var merged []Version
		for _, v := range incoming[name] {
			if current, ok := byID[v.ID]; ok {
				if !reflect.DeepEqual(v, current) {
					return changedRecovery
				}
				continue
			}
			merged = append(merged, v)
		}
		incoming[name] = append(merged, versions...)
	}
	if r.replacement.Unreadable {
		if old, err := nativefs.ReadPrivate(filepath.Join(c.dir, "keyring")); err == nil {
			if err = writeFile(filepath.Join(c.dir, "displaced-"+r.digest), old); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		return c.replaceKey(incoming)
	}
	return c.save(incoming)
}

func (r *Restore) restoreEvidence(ctx context.Context, c Context) error {
	if err := r.mergeSecrets(c); err != nil {
		return err
	}
	hosts, err := c.Hosts()
	if err != nil {
		return err
	}
	for _, entry := range r.archive.Hosts.Hosts {
		matches := func(h trust.Record) bool {
			return entry.Machine == h.Machine || entry.Address == h.Address && entry.Port == h.Port
		}
		if idx := slices.IndexFunc(hosts.Hosts, matches); idx < 0 {
			hosts.Hosts = append(hosts.Hosts, entry)
		} else if hosts.Hosts[idx].Fingerprint != entry.Fingerprint {
			return changedRecovery
		}
	}
	if err = c.SaveHosts(hosts); err != nil {
		return err
	}
	current, err := c.Records()
	if err != nil {
		return err
	}
	if current.Last == nil && r.archive.State.Last != nil {
		if err = c.restoreRecords(r.archive.State); err != nil {
			return err
		}
	}
	// Import into independent bare copies. Keep archived heads reachable
	// without moving any existing branch, mark or pending proposal.
	tmp, err := os.MkdirTemp(c.dir, ".archive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	source := r.store.context(c.Name, c.ID, tmp)
	if err = source.restoreGit(ctx, r.archive.Git); err != nil {
		return err
	}
	repos, err := source.repositories()
	if err != nil {
		return err
	}
	copies, err := c.repositories()
	if err != nil {
		return err
	}
	for name, repo := range repos {
		dest, exists := copies[name]
		if !exists {
			root := filepath.Join(c.dir, "layers")
			if err = os.MkdirAll(root, 0700); err != nil {
				return err
			}
			if err = os.Rename(repo.repository, filepath.Join(root, name+".git")); err != nil {
				return err
			}
			continue
		}
		for _, hash := range r.archive.Git[name].Refs {
			if _, err = dest.git(ctx, nil, "fetch", "--no-auto-maintenance", "--no-tags", "--no-write-fetch-head", "--", repo.repository, hash+":"+historyRef(hash)); err != nil {
				return err
			}
		}
	}
	data, err := activationManifest(r.archive.Point)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, "recovery"), data)
}

func (r *Restore) replace(ctx context.Context) (Context, error) {
	var empty Context
	c, err := r.store.Open(r.archive.Point.Name)
	if err != nil {
		return empty, err
	}
	unlock, err := c.Maintenance()
	if err != nil {
		return empty, err
	}
	defer unlock()
	current, err := r.reviewReplacement(ctx, c)
	if err != nil {
		return empty, err
	}
	if !reflect.DeepEqual(current, r.replacement) {
		return empty, changedRecovery
	}
	parent := filepath.Dir(c.dir)
	temp, err := os.MkdirTemp(parent, ".replace-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(temp)
	if err = os.CopyFS(temp, os.DirFS(c.dir)); err != nil {
		return empty, err
	}
	if err = prepareRestoredTree(ctx, temp, false); err != nil {
		return empty, err
	}
	staged := r.store.context(c.Name, c.ID, temp)
	if err = r.restoreEvidence(ctx, staged); err != nil {
		return empty, err
	}
	for key, raw := range r.archive.Packages {
		if _, err = r.store.AddPackage(raw, r.archive.Point.Packages[key], false); err != nil {
			return empty, err
		}
	}
	if err = syncRestoredTree(ctx, temp); err != nil {
		return empty, err
	}
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if err = unix.Renameat2(unix.AT_FDCWD, temp, unix.AT_FDCWD, c.dir, unix.RENAME_EXCHANGE); err != nil {
		return empty, err
	}
	return c, syncDir(parent)
}
