package driver

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type controllerGrant struct {
	role, scope string
	level       int
}

var controllerGrants = []controllerGrant{{"reader", "read_repository", 20}, {"writer", "write_repository", 40}}

func (g gitLab) Reconcile(ctx context.Context, p gitserver.Custody, version string, write bool) (gitserver.Status, error) {
	if len(version) != 64 {
		return gitserver.Status{}, grantRefused
	}
	a, err := g.verifiedGroup(ctx, write)
	if errors.Is(err, gitLabMissing) && g.NamespaceID == 0 && !write {
		return gitserver.Status{}, nil
	}
	if err != nil {
		return gitserver.Status{}, err
	}
	if g.NamespaceID == 0 {
		if err = p.SaveNamespace(a.group); err != nil {
			return gitserver.Status{}, err
		}
	}
	status := gitserver.Status{Ready: true}
	for _, grant := range controllerGrants {
		name := "bw-" + grant.role + "-" + version[:32]
		saved, err := p.Load(grant.role)
		if err != nil {
			return gitserver.Status{}, err
		}
		live, err := a.lookup(ctx, name)
		if err != nil {
			return gitserver.Status{}, err
		}
		if len(saved) == 0 {
			// A successful POST is the only response that contains the token.
			// Never adopt or duplicate a grant when that response was lost.
			if live.ID != 0 {
				return gitserver.Status{}, grantRefused
			}
			if !write {
				status.Ready = false
				continue
			}
			issued, err := a.issue(ctx, name, grant.scope, grant.level, 90)
			if err != nil {
				return gitserver.Status{}, err
			}
			saved = map[string][]byte{"id": []byte(fmt.Sprint(issued.ID)), "token": []byte(issued.Token), "expires": []byte(issued.Expires), "namespace": []byte(fmt.Sprint(a.group))}
			if err = p.Save(grant.role, saved); err != nil {
				return gitserver.Status{}, err
			}
			live, err = a.lookup(ctx, name)
			if err != nil {
				return gitserver.Status{}, err
			}
		}
		soon, err := gitserver.Expiry(string(saved["expires"]))
		if err != nil {
			return gitserver.Status{}, err
		}
		status.Expiring = status.Expiring || soon
		if !live.valid(grant.scope, grant.level) || string(saved["id"]) != fmt.Sprint(live.ID) || string(saved["namespace"]) != fmt.Sprint(a.group) || string(saved["expires"]) != live.Expires || len(saved["token"]) == 0 {
			return gitserver.Status{}, grantRefused
		}
	}
	return status, nil
}

func (g gitLab) Retire(ctx context.Context, version, role string, id int64) error {
	a, err := g.verifiedGroup(ctx, false)
	if err != nil || a.group != g.NamespaceID {
		return grantRefused
	}
	for _, grant := range controllerGrants {
		if grant.role == role {
			return a.retireExact(ctx, version, grant, id)
		}
	}
	return grantRefused
}

func (a groupAPI) retireExact(ctx context.Context, version string, grant controllerGrant, id int64) error {
	if len(version) != 64 || id <= 0 {
		return grantRefused
	}
	name := "bw-" + grant.role + "-" + version[:32]
	check := func() (bool, error) {
		tokens, err := gitLabList[apiToken](ctx, a, a.tokensPath())
		if err != nil {
			return false, err
		}
		seen, live := false, false
		for _, token := range tokens {
			if token.Name != name && token.ID != id {
				continue
			}
			if token.ID != id || token.Name != name || token.Level != grant.level || !slices.Equal(token.Scopes, []string{grant.scope}) || seen || token.Active && token.Revoked {
				return false, grantRefused
			}
			seen, live = true, !token.Revoked
		}
		return live, nil
	}
	found, err := check()
	if err != nil || !found {
		return err
	}
	action := a.call(ctx, "DELETE", a.tokensPath()+"/"+fmt.Sprint(id), nil, nil)
	if live, err := check(); err != nil || live {
		return errors.Join(grantRefused, err, action)
	}
	return nil
}
