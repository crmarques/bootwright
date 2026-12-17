// Package gitserver is the boundary between trusted Git add-ons and the
// controller. Each adapter has access only to the selected server and its own grants.
package gitserver

import (
	"context"
	"errors"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

var Refused = errors.New("git.invalid: grant identity or scope not verified")

const Unavailable = diagnostics.ErrServerUnreachable

// RefusedStatus classifies a non-success HTTP status of a server call: a 5xx
// means the server did not answer (GIT-66), any other status is a refusal.
func RefusedStatus(code int) error {
	if code >= 500 {
		return Unavailable
	}
	return Refused
}

// Refusal is the error of a failed verification: Unavailable stays as it is
// because the server did not answer (GIT-66), anything else is Refused.
func Refusal(err error) error {
	if errors.Is(err, Unavailable) {
		return err
	}
	return Refused
}

type Config struct {
	URL, Namespace, Token, Marker string
	OwnerUsername                 string
	CA                            []byte
	NamespaceID                   int64
}

type Factory func(Config) Server

// OwnerIssuer is optional. Reserve records durable intent immediately before
// the one-time write. The caller owns storage of the returned token.
type OwnerIssuer interface {
	IssueOwner(ctx context.Context, userID int64, expiry string, reserve func() error) ([]byte, error)
}

type Server interface {
	// Reconcile observes first. Writes require authorization and an absent
	// resource. Persist one-time credentials before any further API call.
	Reconcile(context.Context, Custody, string, bool) (Status, error)
	Retire(ctx context.Context, generation, role string, id int64) error
	Repository(Project) Repository
}

// Custody is scoped to one server and generation. Only the controller
// chooses storage paths, encrypts credentials and opens the Git client.
// Grants are ControllerGrant values: decimal id and namespace, expires (UTC
// date), and either token or username/password. Adapters may retain other
// private evidence in Extra.
// Only the reader and writer roles have controller slots.
type Custody interface {
	SaveNamespace(int64) error
	Load(role string) (map[string][]byte, error)
	Save(role string, parts map[string][]byte) error
}

type Status struct{ Ready, Expiring bool }

type Project struct {
	Path, Branch, Marker, ReaderName, Operation string
}

// State reports a verified namespace and native repository. Zero project
// or reader IDs mean proven absence. Pending counts temporary grants that
// must close before the caller can proceed.
type State struct {
	Policy, Protected              bool
	ReaderID, NamespaceID, Project int64
	ReaderExpires                  time.Time
	Pending                        int
}

type Repository interface {
	Inspect(context.Context) (State, error)
	Create(context.Context) error
	Protect(ctx context.Context, namespace, project int64) error
	ClosePending(context.Context) error
	// CheckReader proves the saved reader grant against the live server
	// with that grant (GIT-66). A rejection returns Refused and a server
	// that does not answer returns Unavailable.
	CheckReader(context.Context, map[string][]byte) error
	// IssueReader saves a ReaderGrant: username, password, decimal id and an
	// RFC3339 renewal deadline in expires. The caller binds these to the project.
	IssueReader(ctx context.Context, project string, save func(map[string][]byte) error) error
}

// BootstrapOwner is available only to a trusted native server adapter. The
// controller verifies the installation and reserves the write before Issue.
// Verify is read-only and can be repeated after a lost verification response.
type BootstrapOwner interface {
	Issue(context.Context, Installation, Account) (IssuedOwner, error)
	Verify(context.Context, Account, IssuedOwner) error
}

type Account struct {
	Username, Email, DisplayName, Marker, Expires string
}

type IssuedOwner struct {
	UserID, TokenID int64
	Token           []byte
}

type Installation struct {
	Reserve   func() error
	Resources map[string]string
	Command   func(context.Context, []byte, ...string) ([]byte, error)
}
