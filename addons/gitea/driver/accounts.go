package driver

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type user struct {
	ID                 int64
	Login              string
	Admin              *bool `json:"is_admin"`
	Active, Restricted *bool
	Blocked            *bool `json:"prohibit_login"`
	Created            time.Time
}

func (u user) valid(name string) bool {
	return u.ID > 0 && u.Login == name && u.Admin != nil && !*u.Admin && u.Active != nil && *u.Active && u.Restricted != nil && *u.Restricted && u.Blocked != nil && !*u.Blocked && !u.Created.IsZero() && !u.Created.After(time.Now().Add(time.Minute))
}
func (u user) renewal() time.Time { return u.Created.UTC().Truncate(time.Second).AddDate(0, 0, 90) }

type organization struct {
	ID                                int64
	Username, Description, Visibility string
}

func (s server) namespace(ctx context.Context, write bool) (int64, error) {
	var owner user
	if err := s.call(ctx, "GET", "/user", nil, &owner); err != nil {
		return 0, err
	}
	if owner.ID <= 0 || owner.Login == "" || owner.Admin == nil || !*owner.Admin || owner.Active == nil || !*owner.Active {
		return 0, refused
	}
	var org organization
	path := "/orgs/" + s.Namespace
	id := s.NamespaceID
	err := s.call(ctx, "GET", path, nil, &org)
	if errors.Is(err, missing) && id == 0 {
		if !write {
			return 0, nil
		}
		if err = s.call(ctx, "POST", "/orgs", object{"username": s.Namespace, "visibility": "private", "description": s.Marker}, &org); err != nil || org.ID <= 0 {
			return 0, refusal(err)
		}
		id = org.ID
		org = organization{}
		err = s.call(ctx, "GET", path, nil, &org)
	}
	if err != nil || id <= 0 || org.ID != id || org.Username != s.Namespace || org.Visibility != "private" || org.Description != s.Marker {
		return 0, refusal(err)
	}
	var auth struct {
		Owner bool `json:"is_owner"`
	}
	if err = s.call(ctx, "GET", "/users/"+owner.Login+path+"/permissions", nil, &auth); err != nil || !auth.Owner {
		return 0, refusal(err)
	}
	return id, nil
}

type team struct {
	ID                int64
	Name, Description string
	All               *bool             `json:"includes_all_repositories"`
	Create            *bool             `json:"can_create_org_repo"`
	Units             map[string]string `json:"units_map"`
}

func (s server) team(ctx context.Context, role string, write bool) (int64, error) {
	name := "bw-" + role
	permission := "read"
	if role == "writer" {
		permission = "write"
	}
	units := map[string]string{"repo.code": permission}
	path := "/orgs/" + s.Namespace + "/teams"
	teams, err := list[team](ctx, s, path)
	if err != nil {
		return 0, err
	}
	var id int64
	for _, v := range teams {
		if v.Name != name {
			continue
		}
		if id != 0 || v.ID <= 0 || v.Description != s.Marker || v.Create == nil || *v.Create || v.All == nil || *v.All || !maps.Equal(v.Units, units) {
			return 0, refused
		}
		id = v.ID
	}
	if id != 0 || !write {
		return id, nil
	}
	var made team
	err = s.call(ctx, "POST", path, object{"name": name, "description": s.Marker, "permission": permission, "units_map": units, "includes_all_repositories": false, "can_create_org_repo": false}, &made)
	if err != nil || made.ID <= 0 {
		return 0, refusal(err)
	}
	id, err = s.team(ctx, role, false)
	if err != nil || made.ID != id {
		return 0, refusal(err)
	}
	return id, nil
}

// Passwords are generated once. An unrecorded account is never adopted or reset.
func (s server) createUser(ctx context.Context, name string) (user, string, error) {
	password := rand.Text() + "aA1!"
	var created user
	err := s.call(ctx, "POST", "/admin/users", object{"username": name, "email": name + "@automation.invalid", "password": password, "must_change_password": false, "restricted": true, "visibility": "private", "send_notify": false}, &created)
	if err != nil || !created.valid(name) {
		return user{}, "", refusal(err)
	}
	return created, password, nil
}
func (s server) controller(ctx context.Context, store gitserver.Custody, version, role string, write bool) (bool, bool, error) {
	id, err := s.team(ctx, role, write)
	if err != nil {
		return false, false, err
	}
	name := "bw-" + role + "-" + version[:24]
	parts, err := store.Load(role)
	if err != nil {
		return false, false, err
	}
	var live user
	path := "/users/" + name
	err = s.call(ctx, "GET", path, nil, &live)
	if len(parts) == 0 {
		if !errors.Is(err, missing) {
			return false, false, refusal(err)
		}
		if !write {
			return false, false, nil
		}
		created, password, createErr := s.createUser(ctx, name)
		if createErr != nil {
			return false, false, createErr
		}
		parts = gitserver.ControllerGrant{ID: created.ID, Namespace: s.NamespaceID, Expires: created.renewal(), Username: name, Password: []byte(password), Extra: map[string][]byte{"team": []byte(fmt.Sprint(id))}}.Encode()
		if err = store.Save(role, parts); err != nil {
			return false, false, err
		}
		err = s.call(ctx, "GET", path, nil, &live)
		if err != nil {
			return false, false, err
		}
	}
	grant, decodeErr := gitserver.DecodeControllerGrant(parts)
	if err != nil || decodeErr != nil || id == 0 || !live.valid(name) || grant.ID != live.ID || grant.Namespace != s.NamespaceID || string(grant.Extra["team"]) != fmt.Sprint(id) || grant.Username != name || len(grant.Password) == 0 || grant.Expires.Format(time.DateOnly) != live.renewal().Format(time.DateOnly) {
		return false, false, refusal(err)
	}
	soon, err := grant.Expiry()
	if err != nil {
		return false, false, err
	}
	var member user
	path = fmt.Sprintf("/teams/%d/members/%s", id, name)
	err = s.call(ctx, "GET", path, nil, &member)
	if errors.Is(err, missing) {
		if !write {
			return false, false, nil
		}
		if err = s.call(ctx, "PUT", path, nil, nil); err != nil {
			return false, false, err
		}
		err = s.call(ctx, "GET", path, nil, &member)
	}
	if err != nil || member.ID != live.ID {
		return false, false, refusal(err)
	}
	return true, soon, nil
}

func (s server) Reconcile(ctx context.Context, store gitserver.Custody, version string, write bool) (gitserver.Status, error) {
	var status gitserver.Status
	if len(version) != 64 {
		return status, refused
	}
	id, err := s.namespace(ctx, write)
	if err != nil || id == 0 {
		return status, err
	}
	if s.NamespaceID == 0 {
		if err = store.SaveNamespace(id); err != nil {
			return status, err
		}
		s.NamespaceID = id
	}
	status.Ready = true
	for _, role := range []string{"reader", "writer"} {
		ready, soon, err := s.controller(ctx, store, version, role, write)
		if err != nil {
			return gitserver.Status{}, err
		}
		status.Ready = status.Ready && ready
		status.Expiring = status.Expiring || soon
	}
	return status, nil
}

func (s server) Retire(ctx context.Context, version, role string, id int64) error {
	if len(version) != 64 || id <= 0 || role != "reader" && role != "writer" {
		return refused
	}
	if ns, err := s.namespace(ctx, false); err != nil || ns <= 0 {
		return refusal(err)
	}
	name := "bw-" + role + "-" + version[:24]
	var live user
	if err := s.call(ctx, "GET", "/users/"+name, nil, &live); err != nil || live.ID != id || live.Login != name || live.Admin == nil || *live.Admin || live.Restricted == nil || !*live.Restricted || live.Blocked == nil {
		return refusal(err)
	}
	if *live.Blocked {
		return nil
	}
	if !live.valid(name) {
		return refused
	}
	if err := s.call(ctx, "PATCH", "/admin/users/"+name, object{"prohibit_login": true}, nil); err != nil {
		return err
	}
	var after user
	if err := s.call(ctx, "GET", "/users/"+name, nil, &after); err != nil || after.ID != id || after.Blocked == nil || !*after.Blocked {
		return refusal(err)
	}
	return nil
}
