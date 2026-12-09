package custody

import (
	"context"

	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type StoreAccess interface {
	Context(context.Context, string) (secretstore.ContextSnapshot, error)
	View(context.Context, secretstore.Context, bool, func(secretstore.StoreSession, secretstore.Selection) error) error
	Mutate(context.Context, secretstore.Context, func(secretstore.StoreSession, secretstore.Selection) error) error
	// MutateArea opens the store in an area the caller already holds, so a
	// lifecycle transaction publishes produced material without a second lock.
	MutateArea(context.Context, secretstore.Context, secretstore.Area, func(secretstore.StoreSession, secretstore.Selection) error) error
}

type Materializer interface {
	Acquire(context.Context, secrets.Declaration, secrets.Input) (secrets.Material, error)
	Generate(context.Context, secrets.Declaration) (secrets.Material, error)
	GenerateSigned(context.Context, secrets.Declaration, secrets.Declaration, secrets.Material) (secrets.Material, error)
	Validate(context.Context, secrets.Declaration, secrets.Material) error
	PublicKeyDigest(secrets.Material) ([32]byte, bool)
}

type Compiler interface {
	Compile(context.Context, desiredstate.Sources) (*compilation.State, *compilation.Report, error)
}

type HoldReader interface {
	SecretHolds(context.Context, string) (Holds, error)
}

// Holds names what the lifecycle holds. AtRest reports a completed apply or
// done staged destroy with no unfinished update; otherwise Finish names the
// command that finishes it. Exits maps a Secret to the smallest take-back of
// its holder steps that cannot update it in place.
type Holds struct {
	Bindings    []Hold
	Registering bool
	AtRest      bool
	Finish      string
	Exits       map[string]string
}

// Hold is one binding's hold. Presenting lists effect Secrets presented by
// this binding to live holders. Unleafed maps those Secrets to the holders
// that do not declare an update leaf.
type Hold struct {
	Binding    string
	Operation  string
	Secrets    []string
	Presenting []string
	All        bool
	Unleafed   map[string][]string
}
