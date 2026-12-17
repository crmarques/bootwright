package workspace

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/protected"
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
	var e reconstruction
	admission, err := protected.Reconstruction.Admit(protected.Reconstruction.Path(owner, ""), owner, time.Now(), &e, func() bool {
		return e.Name == name && e.Repositories[api.Blueprint].URL == url
	})
	if err != nil {
		return Context{}, recoveryIncomplete.Detailf("%v", err)
	}
	logins, err := credentials(slices.Sorted(maps.Keys(e.Repositories)))
	defer WipeCredentials(logins)
	if err != nil {
		return Context{}, err
	}
	return s.reconstruct(ctx, e, logins, dry, approve, admission.Recheck)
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
// recheck finds the admitted file again; its expiry no longer matters
// (SAFETY-51).
func (s Store) reconstruct(ctx context.Context, e reconstruction, logins map[string]ReadCredential, dry bool, approve func(ReconstructionReview) error, recheck func() error) (Context, error) {
	var none Context
	if !ownerID.MatchString(e.Context) || !proofID.MatchString(e.IsolationProof) {
		return none, recoveryIncomplete.Detail("the reconstruction file has no valid isolation proof")
	}
	changed := func() error {
		if recheck() != nil {
			return recoveryIncomplete.Detail("the reconstruction file changed after admission")
		}
		return nil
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
	if err = changed(); err != nil {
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
	if err = changed(); err != nil {
		return none, err
	}
	return s.createContext(ctx, e.Name, e.Context, func(c Context) error {
		if err := os.CopyFS(c.dir, os.DirFS(dir)); err != nil {
			return err
		}
		if err := syncRestoredTree(ctx, c.dir); err != nil {
			return err
		}
		return changed()
	})
}
