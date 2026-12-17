package driver

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

var grantRefused = gitserver.Refused
var grantRefusal = gitserver.Refusal
var gitLabMissing = errors.New("git.invalid: GitLab resource unavailable")

type groupAPI struct {
	base, token, ownerUsername string
	group                      int64
	client                     *http.Client
}

func (g gitLab) api() (groupAPI, error) {
	pool := x509.NewCertPool()
	endpoint, err := url.Parse(g.URL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || g.Token == "" || !pool.AppendCertsFromPEM(g.CA) {
		return groupAPI{}, grantRefused
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return groupAPI{strings.TrimSuffix(g.URL, "/") + "/api/v4", g.Token, g.OwnerUsername, g.NamespaceID, client}, nil
}

// Never follow redirects, pagination URLs or include response bodies in errors.
func (a groupAPI) request(ctx context.Context, method, path string, body, out any) (string, error) {
	var in io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return "", grantRefused
		}
		in = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, in)
	if err != nil {
		return "", grantRefused
	}
	req.Header.Set("PRIVATE-TOKEN", a.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return "", gitserver.Unavailable
	}
	defer res.Body.Close()
	if method == http.MethodGet && res.StatusCode == 404 {
		return "", gitLabMissing
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", gitserver.RefusedStatus(res.StatusCode)
	}
	if out == nil {
		return "", nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	defer clear(data)
	if err != nil || len(data) >= 1<<20 || json.Unmarshal(data, out) != nil {
		return "", grantRefused
	}
	return res.Header.Get("X-Next-Page"), nil
}
func (a groupAPI) call(ctx context.Context, method, path string, body, out any) error {
	_, err := a.request(ctx, method, path, body, out)
	return err
}

func gitLabList[T any](ctx context.Context, a groupAPI, path string) ([]T, error) {
	var result []T
	for page := 1; page <= 50; page++ {
		var items []T
		next, err := a.request(ctx, "GET", path+"?per_page=100&page="+strconv.Itoa(page), nil, &items)
		if err != nil {
			return nil, err
		}
		if items == nil || len(items) > 100 || next != "" && next != strconv.Itoa(page+1) {
			return nil, grantRefused
		}
		result = append(result, items...)
		if next == "" && len(items) < 100 {
			return result, nil
		}
	}
	return nil, grantRefused
}

type apiToken struct {
	ID              int64
	UserID          int64 `json:"user_id"`
	Name, Token     string
	Level           int `json:"access_level"`
	Active, Revoked bool
	Scopes          []string
	Expires         string `json:"expires_at"`
}

func (t apiToken) valid(scope string, level int) bool {
	expires, err := time.Parse(time.DateOnly, t.Expires)
	return err == nil && expires.After(time.Now()) && t.ID > 0 && t.Active && !t.Revoked && t.Level == level && slices.Equal(t.Scopes, []string{scope})
}

func (a groupAPI) owner(ctx context.Context) (int64, error) {
	var user struct {
		ID              int64
		State, Username string
		Bot             bool
		Admin           bool `json:"is_admin"`
	}
	var pat apiToken
	if err := a.call(ctx, "GET", "/user", nil, &user); err != nil {
		return 0, grantRefusal(err)
	}
	if user.ID <= 0 || user.Bot || user.Admin || user.Username == "" || user.Username == "root" || a.ownerUsername != "" && a.ownerUsername != user.Username || user.State != "active" {
		return 0, grantRefused
	}
	if err := a.call(ctx, "GET", "/personal_access_tokens/self", nil, &pat); err != nil {
		return 0, grantRefusal(err)
	}
	if !pat.valid("api", 0) || pat.UserID != user.ID {
		return 0, grantRefused
	}
	return user.ID, nil
}

type accessLevel struct {
	Level     int   `json:"access_level"`
	User      int64 `json:"user_id"`
	Group     int64 `json:"group_id"`
	DeployKey int64 `json:"deploy_key_id"`
}

func maintainers(items []accessLevel) bool {
	return len(items) == 1 && items[0] == (accessLevel{Level: 40})
}

func branchDefaults() object {
	levels := []object{{"access_level": 40}}
	return object{"allowed_to_push": levels, "allowed_to_merge": levels, "allow_force_push": false, "developer_can_initial_push": false}
}

type labGroup struct {
	ID                      int64
	Parent                  *int64 `json:"parent_id"`
	Path                    string `json:"full_path"`
	Visibility, Description string
	Creation                string `json:"project_creation_level"`
	Policy                  struct {
		Push      []accessLevel `json:"allowed_to_push"`
		Merge     []accessLevel `json:"allowed_to_merge"`
		Force     *bool         `json:"allow_force_push"`
		Developer bool          `json:"developer_can_initial_push"`
	} `json:"default_branch_protection_defaults"`
}

func (g gitLab) verifiedGroup(ctx context.Context, create bool) (groupAPI, error) {
	a, err := g.api()
	if err != nil {
		return groupAPI{}, err
	}
	owner, err := a.owner(ctx)
	if err != nil {
		return groupAPI{}, err
	}
	path := "/groups/" + url.PathEscape(g.Namespace) + "?with_projects=false"
	var group labGroup
	err = a.call(ctx, "GET", path, nil, &group)
	// A pre-existing group (including a lost creation reply) must have
	// its numeric identity recorded before we can manage its tokens.
	if err == nil && a.group == 0 {
		return groupAPI{}, grantRefused
	}
	if errors.Is(err, gitLabMissing) && create && a.group == 0 {
		var created labGroup
		body := object{"path": g.Namespace, "name": g.Namespace, "visibility": "private", "description": g.Marker, "project_creation_level": "maintainer", "default_branch_protection_defaults": branchDefaults()}
		if err = a.call(ctx, "POST", "/groups", body, &created); err != nil || created.ID <= 0 {
			return groupAPI{}, grantRefusal(err)
		}
		a.group = created.ID
		err = a.call(ctx, "GET", path, nil, &group)
	}
	if err != nil {
		return groupAPI{}, err
	}
	p := group.Policy
	if group.ID <= 0 || a.group != 0 && a.group != group.ID || group.Parent != nil || group.Path != g.Namespace || group.Visibility != "private" || group.Description != g.Marker || group.Creation != "maintainer" ||
		p.Force == nil || *p.Force || p.Developer || !maintainers(p.Push) || !maintainers(p.Merge) {
		return groupAPI{}, grantRefused
	}
	var member struct {
		ID    int64
		Level int `json:"access_level"`
		State string
	}
	err = a.call(ctx, "GET", fmt.Sprintf("/groups/%d/members/%d", group.ID, owner), nil, &member)
	if err != nil || member.ID != owner || member.Level != 50 || member.State != "active" {
		return groupAPI{}, grantRefusal(err)
	}
	a.group = group.ID
	return a, nil
}

func (a groupAPI) tokensPath() string { return fmt.Sprintf("/groups/%d/access_tokens", a.group) }
func (a groupAPI) lookup(ctx context.Context, name string) (apiToken, error) {
	tokens, err := gitLabList[apiToken](ctx, a, a.tokensPath())
	if err != nil {
		return apiToken{}, err
	}
	var found apiToken
	for _, t := range tokens {
		if t.Name != name || t.Revoked {
			continue
		}
		if found.ID != 0 || t.ID <= 0 {
			return apiToken{}, grantRefused
		}
		found = t
	}
	return found, nil
}
func (a groupAPI) issue(ctx context.Context, name, scope string, level, days int) (apiToken, error) {
	expiry := time.Now().UTC().AddDate(0, 0, days).Format(time.DateOnly)
	var grant apiToken
	body := object{"name": name, "scopes": []string{scope}, "access_level": level, "expires_at": expiry}
	err := a.call(ctx, "POST", a.tokensPath(), body, &grant)
	if err != nil || grant.Name != name || grant.Token == "" || grant.Expires != expiry || !grant.valid(scope, level) {
		return apiToken{}, grantRefusal(err)
	}
	return grant, nil
}
func (a groupAPI) closeGrant(ctx context.Context, name string) error {
	t, err := a.lookup(ctx, name)
	if err != nil || t.ID == 0 {
		return err
	}
	if t.Level != 40 || !slices.Equal(t.Scopes, []string{"api"}) {
		return grantRefused
	}
	if err = a.call(ctx, "DELETE", a.tokensPath()+"/"+fmt.Sprint(t.ID), nil, nil); err != nil {
		return err
	}
	if remaining, err := a.lookup(ctx, name); err != nil || remaining.ID != 0 {
		return grantRefusal(err)
	}
	return nil
}
