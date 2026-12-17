package driver

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type object = map[string]any

type gitLab struct {
	gitserver.Config
	project, mark, name, adminName, branch string
}

func New(c gitserver.Config) gitserver.Server { return gitLab{Config: c} }
func (g gitLab) Repository(p gitserver.Project) gitserver.Repository {
	g.project, g.mark, g.name, g.adminName, g.branch = p.Path, p.Marker, p.ReaderName, p.Operation, p.Branch
	return g
}

type branchPolicy struct {
	Name  string
	Force *bool         `json:"allow_force_push"`
	Push  []accessLevel `json:"push_access_levels"`
	Merge []accessLevel `json:"merge_access_levels"`
}

func (p branchPolicy) safe() bool {
	return p.Force != nil && !*p.Force && maintainers(p.Push) && maintainers(p.Merge)
}

func (g gitLab) Inspect(ctx context.Context) (gitserver.State, error) {
	a, err := g.verifiedGroup(ctx, false)
	if err != nil {
		return gitserver.State{}, err
	}
	s := gitserver.State{NamespaceID: a.group}
	pending, err := a.lookup(ctx, g.adminName)
	if err != nil {
		return gitserver.State{}, err
	}
	if pending.ID > 0 {
		s.Pending = 1
	}
	var project struct {
		ID                      int64
		Path                    string `json:"path_with_namespace"`
		Visibility, Description string
		Archived                *bool
		Namespace               struct{ ID int64 }
	}
	err = a.call(ctx, "GET", "/projects/"+url.PathEscape(g.project), nil, &project)
	if errors.Is(err, gitLabMissing) {
		return s, nil
	}
	if err != nil || project.ID <= 0 || project.Path != g.project || project.Namespace.ID != a.group || project.Visibility != "private" || project.Archived == nil || *project.Archived || project.Description != g.mark {
		return gitserver.State{}, grantRefused
	}
	s.Project = project.ID
	path := fmt.Sprintf("/projects/%d", s.Project)
	policies, err := gitLabList[branchPolicy](ctx, a, path+"/protected_branches")
	if err != nil {
		return gitserver.State{}, err
	}
	for _, p := range policies {
		// A wildcard rule can override a stricter exact match.
		if p.Name == "" || strings.Contains(p.Name, "*") {
			return gitserver.State{}, grantRefused
		}
		if p.Name == g.branch {
			if s.Policy {
				return gitserver.State{}, grantRefused
			}
			s.Policy, s.Protected = true, p.safe()
		}
	}
	type deployToken struct {
		ID               int64
		Name             string
		Revoked, Expired bool
		Expires          time.Time `json:"expires_at"`
		Scopes           []string
	}
	grants, err := gitLabList[deployToken](ctx, a, path+"/deploy_tokens")
	if err != nil {
		return gitserver.State{}, err
	}
	for _, t := range grants {
		if t.Name != g.name || t.Revoked {
			continue
		}
		if s.ReaderID != 0 || t.ID <= 0 || t.Expired || !t.Expires.After(time.Now()) || len(t.Scopes) != 1 || t.Scopes[0] != "read_repository" {
			return gitserver.State{}, grantRefused
		}
		s.ReaderID, s.ReaderExpires = t.ID, t.Expires.UTC().Truncate(time.Second)
	}
	return s, nil
}

func (g gitLab) ClosePending(ctx context.Context) error {
	a, err := g.verifiedGroup(ctx, false)
	if err != nil {
		return err
	}
	return a.closeGrant(ctx, g.adminName)
}

func (g gitLab) administer(ctx context.Context, fn func(groupAPI) error) (err error) {
	a, err := g.verifiedGroup(ctx, false)
	if err != nil {
		return err
	}
	if err = a.closeGrant(ctx, g.adminName); err != nil {
		return err
	}
	// A lost POST reply can still leave a live token. Re-read by exact
	// operation name on every exit, even if the parent call was canceled.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		err = errors.Join(err, a.closeGrant(cleanup, g.adminName))
	}()
	grant, err := a.issue(ctx, g.adminName, "api", 40, 1)
	if err != nil {
		return err
	}
	found, err := a.lookup(ctx, g.adminName)
	if err != nil || found.ID != grant.ID || !found.valid("api", 40) {
		return grantRefused
	}
	scoped := a
	scoped.token = grant.Token
	return fn(scoped)
}

func (g gitLab) Create(ctx context.Context) error {
	name := strings.TrimPrefix(g.project, g.Namespace+"/")
	if name == "" || strings.Contains(name, "/") {
		return grantRefused
	}
	return g.administer(ctx, func(a groupAPI) error {
		var project struct {
			ID         int64
			Path       string `json:"path_with_namespace"`
			Visibility string
		}
		body := object{"name": name, "path": name, "namespace_id": a.group, "visibility": "private", "description": g.mark, "initialize_with_readme": false}
		if err := a.call(ctx, "POST", "/projects", body, &project); err != nil {
			return err
		}
		if project.ID <= 0 || project.Path != g.project || project.Visibility != "private" {
			return grantRefused
		}
		return a.protect(ctx, project.ID, g.branch)
	})
}

func (a groupAPI) protect(ctx context.Context, project int64, branch string) error {
	var policy branchPolicy
	body := object{"name": branch, "allow_force_push": false, "push_access_level": 40, "merge_access_level": 40}
	if err := a.call(ctx, "POST", fmt.Sprintf("/projects/%d/protected_branches", project), body, &policy); err != nil {
		return err
	}
	if policy.Name != branch || !policy.safe() {
		return grantRefused
	}
	return nil
}

// Inspect verifies the native deploy token ID, project and exact read scope.
// A deploy token cannot call the REST API, so the Git endpoint proves it.
func (g gitLab) CheckReader(ctx context.Context, parts map[string][]byte) error {
	if len(parts["username"]) == 0 || len(parts["password"]) == 0 || g.project == "" {
		return grantRefused
	}
	a, err := g.api()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(g.URL, "/")+"/"+g.project+".git/info/refs?service=git-upload-pack", nil)
	if err != nil {
		return grantRefused
	}
	req.SetBasicAuth(string(parts["username"]), string(parts["password"]))
	res, err := a.client.Do(req)
	if err != nil {
		return gitserver.Unavailable
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		return gitserver.Unavailable
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK || media != "application/x-git-upload-pack-advertisement" {
		return grantRefused
	}
	return nil
}

func (g gitLab) IssueReader(ctx context.Context, project string, save func(map[string][]byte) error) error {
	return g.administer(ctx, func(a groupAPI) error {
		var grant struct {
			ID                    int64
			Username, Token, Name string
			Scopes                []string
			Expires               time.Time `json:"expires_at"`
		}
		body := object{"name": g.name, "scopes": []string{"read_repository"}, "expires_at": time.Now().UTC().AddDate(0, 3, 0).Format(time.RFC3339)}
		if err := a.call(ctx, "POST", "/projects/"+project+"/deploy_tokens", body, &grant); err != nil {
			return err
		}
		if grant.ID <= 0 || grant.Name != g.name || grant.Username == "" || grant.Token == "" || !grant.Expires.After(time.Now()) || len(grant.Scopes) != 1 || grant.Scopes[0] != "read_repository" {
			return grantRefused
		}
		return save(map[string][]byte{"username": []byte(grant.Username), "password": []byte(grant.Token), "id": []byte(fmt.Sprint(grant.ID)), "expires": []byte(grant.Expires.UTC().Format(time.RFC3339))})
	})
}

func (g gitLab) Protect(ctx context.Context, namespace, project int64) error {
	return g.administer(ctx, func(a groupAPI) error {
		if a.group != namespace {
			return grantRefused
		}
		return a.protect(ctx, project, g.branch)
	})
}
