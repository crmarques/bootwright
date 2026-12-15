package driver

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// IssueOwner uses the administrator-only user tokens API. The initial
// password is never exchanged for a token. Owner rights follow group creation.
func (g gitLab) IssueOwner(ctx context.Context, userID int64, expiry string, reserve func() error) ([]byte, error) {
	a, err := g.api()
	if err != nil || userID <= 0 || g.Marker == "" {
		return nil, grantRefused
	}
	path := "/users/" + strconv.FormatInt(userID, 10)
	var user struct {
		ID              int64
		State, Username string
		Admin           *bool `json:"is_admin"`
		Bot             *bool
		CanCreate       bool `json:"can_create_group"`
	}
	if err = a.call(ctx, "GET", path, nil, &user); err != nil {
		return nil, err
	}
	if user.ID != userID || user.State != "active" || user.Username == "" || user.Username == "root" || user.Admin == nil || *user.Admin || user.Bot != nil && *user.Bot || !user.CanCreate {
		return nil, grantRefused
	}
	if user.Bot == nil {
		var humans []struct{ ID int64 }
		if a.call(ctx, "GET", "/users?humans=true&username="+url.QueryEscape(user.Username), nil, &humans) != nil || len(humans) != 1 || humans[0].ID != userID {
			return nil, grantRefused
		}
	}
	if err = reserve(); err != nil {
		return nil, err
	}
	var pat apiToken
	request := object{"name": g.Marker, "expires_at": expiry, "scopes": []string{"api"}}
	if err = a.call(ctx, "POST", path+"/personal_access_tokens", request, &pat); err != nil {
		return nil, err
	}
	if pat.UserID != userID || pat.Name != g.Marker || pat.Expires != expiry || !pat.valid("api", 0) || pat.Token == "" || pat.Token == g.Token || strings.ContainsAny(pat.Token, " \t\r\n") {
		return nil, grantRefused
	}
	return []byte(pat.Token), nil
}
