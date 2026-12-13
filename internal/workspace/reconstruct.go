package workspace

import (
	"bytes"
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

type recoveryGrant struct {
	URL      string `json:"url"`
	Branch   string `json:"branch"`
	Commit   string `json:"commit"`
	Username string `json:"username"`
	Password string `json:"password"`
	CA       string `json:"ca,omitempty"`
}

func (g recoveryGrant) remote() HTTPSRemote {
	return HTTPSRemote{URL: g.URL, Branch: g.Branch, User: []byte(g.Username), Password: []byte(g.Password), CA: []byte(g.CA)}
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

func (s Store) Reconstruct(ctx context.Context, name, owner, url string, dry bool, approve func(ReconstructionReview) error) (Context, error) {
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
		return Context{}, err
	}
	defer clear(data)
	var evidence reconstruction
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&evidence) != nil || dec.Decode(new(any)) != io.EOF || evidence.Name != name || evidence.Context != owner || evidence.Repositories[api.Blueprint].URL != url {
		return Context{}, isolationRequired
	}
	return s.reconstruct(ctx, evidence, dry, func(r ReconstructionReview) error {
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

func (c Context) reconstructBranch(ctx context.Context, g recoveryGrant) error {
	if !commitID.MatchString(g.Commit) || strings.HasPrefix(g.Branch, "-") {
		return isolationRequired
	}
	if err := os.MkdirAll(c.repository, 0700); err != nil {
		return err
	}
	if _, err := c.git(ctx, nil, "init", "--bare", "--template=", "--initial-branch="+g.Branch); err != nil {
		return isolationRequired
	}
	remote := g.remote()
	head, err := c.RemoteHead(ctx, remote)
	if err != nil || head == "" {
		return RemoteUnavailable
	}
	if head != g.Commit {
		return Diverged
	}
	ref := "refs/heads/" + g.Branch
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
	branch := repo.Branch
	if branch == "" {
		branch = "main"
	}
	return base != "" && g.URL == strings.TrimSuffix(base, "/")+"/"+strings.TrimSuffix(repo.Project, ".git")+".git" && branch == g.Branch
}

// Git supplies only private history. Do not synthesize receipts, controller
// credentials or a successful apply from server content.
func (s Store) reconstruct(ctx context.Context, e reconstruction, dry bool, approve func(ReconstructionReview) error) (Context, error) {
	var none Context
	valid := func() bool {
		now := time.Now()
		return ownerID.MatchString(e.Context) && proofID.MatchString(e.IsolationProof) && !e.Checked.IsZero() && !now.Before(e.Checked) && now.Before(e.Expires)
	}
	if !valid() {
		return none, isolationRequired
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
	if err = view.reconstructBranch(ctx, first); err != nil {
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
			if spec.External != nil {
				servers[o.Metadata.Name] = spec.External.URL
			} else {
				servers[o.Metadata.Name] = spec.Managed.URL
			}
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
		if err = layer.reconstructBranch(ctx, g); errors.Is(err, RemoteUnavailable) {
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
		got, err := view.RemoteHead(ctx, e.Repositories[name].remote())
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
