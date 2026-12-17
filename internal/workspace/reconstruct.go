package workspace

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
)

var isolationRequired = diagnostics.ErrIsolationRequired
var proofID = regexp.MustCompile("^[a-zA-Z0-9][-a-zA-Z0-9._]{0,127}$")

var recoveryIncomplete = diagnostics.ErrRecoveryIncomplete

// SAFETY-52: the evidence file names a grant; its credential arrives on
// standard input and lives only in memory.
type recoveryGrant struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	CA     string `json:"ca,omitempty"`
}

type ReadCredential struct {
	User, Password []byte
}

func (g recoveryGrant) remote(c ReadCredential) HTTPSRemote {
	return HTTPSRemote{URL: g.URL, Branch: g.Branch, User: c.User, Password: c.Password, CA: []byte(g.CA)}
}

func WipeCredentials(logins map[string]ReadCredential) {
	for _, c := range logins {
		clear(c.User)
		clear(c.Password)
	}
}

func checkCredentials(e reconstruction, logins map[string]ReadCredential) error {
	for _, name := range slices.Sorted(maps.Keys(e.Repositories)) {
		if c, ok := logins[name]; !ok || len(c.User) == 0 || len(c.Password) == 0 {
			return recoveryIncomplete.Detailf("no read credential on standard input for repository %s", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(logins)) {
		if _, ok := e.Repositories[name]; !ok {
			return recoveryIncomplete.Detailf("standard input names repository %s, which the reconstruction file does not list", name)
		}
	}
	return nil
}

type reconstruction struct {
	Context        string                   `json:"context"`
	Name           string                   `json:"name"`
	IsolationProof string                   `json:"isolationProof"`
	Checked        time.Time                `json:"checked"`
	Expires        time.Time                `json:"expires"`
	Repositories   map[string]recoveryGrant `json:"repositories"`
}

type ReconstructionReview struct {
	Proof   string            `json:"isolationProof"`
	Checked time.Time         `json:"checked"`
	Expires time.Time         `json:"expires"`
	Heads   map[string]string `json:"commits"`
	Missing []string          `json:"missing,omitempty"`
}

// Reconstruct asks credentials for the repositories that the admitted file
// lists, in name order, before any fetch.
func (s Store) Reconstruct(ctx context.Context, name, owner, url string, dry bool, credentials func([]string) (map[string]ReadCredential, error), approve func(ReconstructionReview) error) (Context, error) {
	if !ownerID.MatchString(owner) {
		return Context{}, isolationRequired
	}
	file := filepath.Join("/etc/bootwright/reconstruction", owner+".json")
	guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
	read := func() ([]byte, error) {
		info, err := guard.Walk(file)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
			return nil, isolationRequired
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, isolationRequired
		}
		return data, nil
	}
	data, err := read()
	if err != nil {
		return Context{}, recoveryIncomplete.Detailf("missing or unsafe reconstruction file %s", file)
	}
	defer clear(data)
	var evidence reconstruction
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&evidence) != nil || dec.Decode(new(any)) != io.EOF || evidence.Name != name || evidence.Context != owner || evidence.Repositories[api.Blueprint].URL != url {
		return Context{}, recoveryIncomplete.Detailf("invalid reconstruction file %s or a different context, name or blueprint url", file)
	}
	logins, err := credentials(slices.Sorted(maps.Keys(evidence.Repositories)))
	defer WipeCredentials(logins)
	if err != nil {
		return Context{}, err
	}
	return s.reconstruct(ctx, evidence, logins, dry, func(r ReconstructionReview) error {
		if err := approve(r); err != nil {
			return err
		}
		fresh, err := read()
		defer clear(fresh)
		if err != nil || sha256.Sum256(fresh) != sha256.Sum256(data) {
			return isolationRequired
		}
		return nil
	})
}

func (c Context) reconstructBranch(ctx context.Context, remote HTTPSRemote, commit string) error {
	if !commitID.MatchString(commit) || strings.HasPrefix(remote.Branch, "-") {
		return isolationRequired
	}
	if err := os.MkdirAll(c.repository, 0700); err != nil {
		return err
	}
	if _, err := c.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+remote.Branch); err != nil {
		return isolationRequired
	}
	head, err := c.RemoteHead(ctx, remote)
	if err != nil || head == "" {
		return RemoteUnavailable
	}
	if head != commit {
		return Diverged
	}
	ref := "refs/heads/" + remote.Branch
	if _, err = c.transfer(ctx, remote, "fetch", "--quiet", "--no-auto-maintenance", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--", remote.URL, ref+":"+ref); err != nil {
		return err
	}
	got, err := c.Head(ctx)
	if err != nil || got != head {
		return Diverged
	}
	if _, err = c.Files(ctx, head); err != nil {
		return err
	}
	return nil
}

func matchesGrant(g recoveryGrant, repo *api.GitRepositorySpec, base string) bool {
	return base != "" && g.URL == api.GitProjectURL(base, repo.Project) && cmp.Or(repo.Branch, api.DefaultBranch) == g.Branch
}

// Git supplies only private history. Do not synthesize receipts, controller
// credentials or a successful apply from server content.
func (s Store) reconstruct(ctx context.Context, e reconstruction, logins map[string]ReadCredential, dry bool, approve func(ReconstructionReview) error) (Context, error) {
	var none Context
	valid := func() bool {
		now := time.Now()
		return ownerID.MatchString(e.Context) && proofID.MatchString(e.IsolationProof) && !e.Checked.IsZero() && !now.Before(e.Checked) && now.Before(e.Expires)
	}
	if !valid() {
		return none, recoveryIncomplete.Detail("the reconstruction file has no valid isolation proof or is not current")
	}
	if err := checkCredentials(e, logins); err != nil {
		return none, err
	}
	if err := s.CheckNew(e.Name); err != nil {
		return none, err
	}
	list, err := s.List(ctx)
	if err != nil {
		return none, err
	}
	for _, entry := range list {
		if entry.ID == "" || entry.ID == e.Context {
			return none, isolationRequired
		}
	}
	dir, err := os.MkdirTemp("", "bootwright-reconstruction-")
	if err != nil {
		return none, err
	}
	defer os.RemoveAll(dir)
	view := s.context(e.Name, e.Context, dir)
	first := e.Repositories[api.Blueprint]
	if err = view.reconstructBranch(ctx, first.remote(logins[api.Blueprint]), first.Commit); err != nil {
		return none, err
	}
	_, files, err := view.Read(ctx)
	if err != nil {
		return none, err
	}
	inputs := map[string][]byte{}
	for _, f := range files {
		inputs[f.Path()] = f.Bytes()
	}
	objects, err := api.DecodeBlueprint(inputs)
	if err != nil {
		return none, errors.New("input.invalid: cannot read the verified blueprint")
	}
	servers := map[string]string{}
	repos := map[string]*api.GitRepositorySpec{}
	for _, o := range objects {
		switch spec := o.Spec.(type) {
		case *api.GitServerSpec:
			servers[o.Metadata.Name] = spec.BaseURL()
		case *api.GitRepositorySpec:
			repos[o.Metadata.Name] = spec
		}
	}
	if repos[api.Blueprint] == nil {
		return none, isolationRequired
	}
	result := ReconstructionReview{Proof: e.IsolationProof, Checked: e.Checked, Expires: e.Expires, Heads: map[string]string{api.Blueprint: first.Commit}}
	for _, name := range slices.Sorted(maps.Keys(repos)) {
		repo := repos[name]
		g, ok := e.Repositories[name]
		if !ok {
			result.Missing = append(result.Missing, name)
			continue
		}
		if !matchesGrant(g, repo, servers[repo.ServerRef]) {
			return none, isolationRequired
		}
		if name == api.Blueprint {
			continue
		}
		layer, exists, err := view.Layer(ctx, name, g.Branch)
		if err != nil || exists {
			return none, isolationRequired
		}
		if err = layer.reconstructBranch(ctx, g.remote(logins[name]), g.Commit); errors.Is(err, RemoteUnavailable) {
			if err = os.RemoveAll(layer.repository); err != nil {
				return none, err
			}
			result.Missing = append(result.Missing, name)
			continue
		}
		if err != nil {
			return none, err
		}
		result.Heads[name] = g.Commit
	}
	if err = ctx.Err(); err != nil {
		return none, err
	}
	if err = approve(result); err != nil || dry {
		return none, err
	}
	for name, head := range result.Heads {
		got, err := view.RemoteHead(ctx, e.Repositories[name].remote(logins[name]))
		if err != nil {
			return none, err
		}
		if got != head {
			return none, Diverged
		}
	}
	if !valid() {
		return none, isolationRequired
	}
	return s.createContext(ctx, e.Name, e.Context, func(c Context) error {
		if err := os.CopyFS(c.dir, os.DirFS(dir)); err != nil {
			return err
		}
		if err := syncRestoredTree(ctx, c.dir); err != nil {
			return err
		}
		if !valid() {
			return isolationRequired
		}
		return nil
	})
}
