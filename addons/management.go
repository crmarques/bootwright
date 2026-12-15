package addons

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Management is controller input only. It is never a chart value.
type Management struct {
	Enrollment string `json:"enrollment"`
	Account    struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
	} `json:"account"`
	Token struct {
		LifetimeDays int `json:"lifetimeDays"`
	} `json:"token"`
}

var accountName = regexp.MustCompile("^[a-z][a-z0-9_-]{1,62}$")

func AutomaticManagement(run api.Run) (*Management, error) {
	if run.Binding.Inputs == nil || !run.Package.Provides("gitServer") {
		return nil, nil
	}
	values := run.Binding.Inputs.Values
	raw, ok := values["management"]
	if !ok {
		return nil, nil
	}
	invalid := errors.New("expected manual enrollment or automatic enrollment with a non-root username, email, displayName and token.lifetimeDays from 1 to 90")
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, invalid
	}
	var m Management
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil {
		return nil, invalid
	}
	if m == (Management{Enrollment: "manual"}) {
		return nil, nil
	}
	a := m.Account
	addr, err := mail.ParseAddress(a.Email)
	if m.Enrollment != "automatic" || !accountName.MatchString(a.Username) || a.Username == "root" || err != nil || addr.Address != a.Email || len(a.Email) > 254 || strings.TrimSpace(a.DisplayName) == "" || len(a.DisplayName) > 128 || strings.IndexFunc(a.DisplayName, unicode.IsControl) >= 0 || m.Token.LifetimeDays < 1 || m.Token.LifetimeDays > 90 {
		return nil, invalid
	}
	if run.Binding.Addon.Name != "gitlab" || values["chartVersion"] != "10.6.1" {
		return nil, errors.New("automatic enrollment requires the qualified GitLab chart 10.6.1")
	}
	return &m, nil
}
