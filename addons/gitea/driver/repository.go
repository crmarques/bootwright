package driver

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type repository struct {
	server
	gitserver.Project
}

func (s server) Repository(p gitserver.Project) gitserver.Repository { return repository{s, p} }

type repoInfo struct {
	ID                int64
	Owner             user
	FullName          string `json:"full_name"`
	Private, Archived *bool
	Description       string
	Permissions       struct{ Pull, Push, Admin *bool }
}

func (r repository) path() string {
	return "/repos/" + r.Namespace + "/" + url.PathEscape(strings.TrimPrefix(r.Path, r.Namespace+"/"))
}

func (r repository) find(ctx context.Context) (int64, error) {
	if _, err := r.namespace(ctx, false); err != nil || r.NamespaceID <= 0 || !strings.HasPrefix(r.Path, r.Namespace+"/") || strings.Count(r.Path, "/") != 1 {
		return 0, refusal(err)
	}
	var info repoInfo
	err := r.call(ctx, "GET", r.path(), nil, &info)
	if errors.Is(err, missing) {
		return 0, nil
	}
	if err != nil || info.ID <= 0 || info.FullName != r.Path || info.Owner.ID != r.NamespaceID || info.Private == nil || !*info.Private || info.Archived == nil || *info.Archived || info.Description != r.Project.Marker {
		return 0, refusal(err)
	}
	return info.ID, nil
}
func (r repository) teams(ctx context.Context, id int64, write bool) error {
	for _, role := range []string{"reader", "writer"} {
		team, err := r.team(ctx, role, false)
		if err != nil || team <= 0 {
			return refusal(err)
		}
		path := fmt.Sprintf("/teams/%d%s", team, r.path())
		var info repoInfo
		err = r.call(ctx, "GET", path, nil, &info)
		if errors.Is(err, missing) && write {
			if err = r.call(ctx, "PUT", path, nil, nil); err != nil {
				return err
			}
			err = r.call(ctx, "GET", path, nil, &info)
		}
		if err != nil || info.ID != id || info.FullName != r.Path {
			return refusal(err)
		}
	}
	return nil
}

type policy struct {
	Rule    string   `json:"rule_name"`
	Push    *bool    `json:"enable_push"`
	Force   *bool    `json:"enable_force_push"`
	Limited *bool    `json:"enable_push_whitelist"`
	Teams   []string `json:"push_whitelist_teams"`
	Users   []string `json:"push_whitelist_usernames"`
	Keys    *bool    `json:"push_whitelist_deploy_keys"`
}

func (r repository) protection(ctx context.Context) (bool, error) {
	var rules []policy
	if err := r.call(ctx, "GET", r.path()+"/branch_protections", nil, &rules); err != nil || rules == nil {
		return false, refusal(err)
	}
	found := false
	for _, p := range rules {
		if p.Rule == "" || strings.ContainsAny(p.Rule, "*?[]") {
			return false, refused
		}
		if p.Rule != r.Branch {
			continue
		}
		if found || p.Push == nil || !*p.Push || p.Force == nil || *p.Force || p.Limited == nil || !*p.Limited || p.Keys == nil || *p.Keys || len(p.Users) != 0 || !slices.Equal(p.Teams, []string{"bw-writer"}) {
			return false, refused
		}
		found = true
	}
	return found, nil
}

func (r repository) Inspect(ctx context.Context) (gitserver.State, error) {
	id, err := r.find(ctx)
	state := gitserver.State{NamespaceID: r.NamespaceID, Project: id}
	if err != nil || id == 0 {
		return state, err
	}
	if err = r.teams(ctx, id, false); err != nil {
		return state, err
	}
	state.Policy, err = r.protection(ctx)
	if err != nil {
		return state, err
	}
	state.Protected = state.Policy
	var reader user
	err = r.call(ctx, "GET", "/users/"+r.ReaderName, nil, &reader)
	if errors.Is(err, missing) {
		return state, nil
	}
	if err != nil || !reader.valid(r.ReaderName) || !reader.renewal().After(time.Now()) {
		return state, refusal(err)
	}
	var grant struct {
		Permission string
		User       user
	}
	err = r.call(ctx, "GET", r.path()+"/collaborators/"+r.ReaderName+"/permission", nil, &grant)
	if err != nil || grant.User.ID != reader.ID || grant.Permission != "read" {
		return state, refusal(err)
	}
	state.ReaderID, state.ReaderExpires = reader.ID, reader.renewal()
	return state, nil
}

func (r repository) Create(ctx context.Context) error {
	id, err := r.find(ctx)
	if err != nil || id != 0 {
		return refusal(err)
	}
	var created repoInfo
	body := object{"name": strings.TrimPrefix(r.Path, r.Namespace+"/"), "description": r.Project.Marker, "auto_init": false, "private": true, "default_branch": r.Branch}
	if err = r.call(ctx, "POST", "/orgs/"+r.Namespace+"/repos", body, &created); err != nil {
		return err
	}
	id, err = r.find(ctx)
	if err != nil || id <= 0 || created.ID != id {
		return refusal(err)
	}
	if err = r.teams(ctx, id, true); err != nil {
		return err
	}
	return r.Protect(ctx, r.NamespaceID, id)
}

func (r repository) Protect(ctx context.Context, namespace, project int64) error {
	id, err := r.find(ctx)
	if err != nil || namespace != r.NamespaceID || id <= 0 || id != project {
		return refusal(err)
	}
	exists, err := r.protection(ctx)
	if err != nil || exists {
		return err
	}
	body := object{"rule_name": r.Branch, "enable_push": true, "enable_force_push": false, "enable_push_whitelist": true, "push_whitelist_teams": []string{"bw-writer"}, "push_whitelist_deploy_keys": false}
	if err = r.call(ctx, "POST", r.path()+"/branch_protections", body, nil); err != nil {
		return err
	}
	if ok, err := r.protection(ctx); err != nil || !ok {
		return refusal(err)
	}
	return nil
}

// This adapter never creates temporary administrator grants.
func (r repository) ClosePending(context.Context) error { return refused }

func (r repository) IssueReader(ctx context.Context, project string, save func(map[string][]byte) error) error {
	state, err := r.Inspect(ctx)
	if err != nil || !state.Protected || state.ReaderID != 0 || fmt.Sprint(state.Project) != project {
		return refusal(err)
	}
	reader, password, err := r.createUser(ctx, r.ReaderName)
	if err != nil {
		return err
	}
	if err = r.call(ctx, "PUT", r.path()+"/collaborators/"+r.ReaderName, object{"permission": "read"}, nil); err != nil {
		return err
	}
	state, err = r.Inspect(ctx)
	if err != nil || state.ReaderID != reader.ID || fmt.Sprint(state.Project) != project || !state.Protected {
		return refusal(err)
	}
	return save(gitserver.ReaderGrant{ID: reader.ID, Username: reader.Login, Password: []byte(password), Expires: reader.renewal()}.Encode())
}

func (r repository) CheckReader(ctx context.Context, parts map[string][]byte) error {
	grant, err := gitserver.DecodeReaderGrant(parts)
	if err != nil || grant.Username != r.ReaderName || len(grant.Password) == 0 {
		return refused
	}
	client := r.server
	client.basicUser, client.Token = r.ReaderName, string(grant.Password)
	repos, err := list[repoInfo](ctx, client, "/user/repos")
	if errors.Is(err, gitserver.Unavailable) {
		return err
	}
	if err != nil || len(repos) != 1 || repos[0].FullName != r.Path || fmt.Sprint(repos[0].ID) != grant.Project {
		return refused
	}
	p := repos[0].Permissions
	if p.Pull == nil || !*p.Pull || p.Push == nil || *p.Push || p.Admin == nil || *p.Admin {
		return refused
	}
	return nil
}
