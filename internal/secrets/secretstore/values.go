package secretstore

import (
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
)

type Context struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Revision    string `json:"-"`
	OwnershipID string `json:"-"`
}

type ContextSnapshot struct {
	Context         Context
	Inputs          desiredstate.Sources
	SecretStoreType string
}

type Entry struct {
	Name      string
	Directory bool
	Size      int64
}

type RecordExpectation struct {
	Path string
	Data []byte
}

type Outcome string

const (
	NotCommitted Outcome = "not-committed"
	Committed    Outcome = "committed"
	Uncertain    Outcome = "uncertain"
)

type ComponentRef struct {
	ID               string   `json:"id"`
	InterfaceVersion int      `json:"interfaceVersion"`
	StateVersion     int      `json:"stateVersion"`
	ConfigVersion    int      `json:"configVersion"`
	Config           struct{} `json:"config"`
}

type Selection struct {
	Type       string       `json:"type"`
	Store      ComponentRef `json:"store"`
	KeyCustody ComponentRef `json:"keyCustody"`
}

type Selector struct {
	SelectorVersion int    `json:"version"`
	Context         string `json:"context"`
	Backend         string `json:"backend"`
	Generation      string `json:"generation"`
}

type SessionRequirement struct{ Kind string }

type Version struct {
	ID string `json:"id"`
	// Sequence is the version's durable per-secret ordinal, counting from one.
	// The identifier remains the only durable reference; the ordinal exists so
	// a person can name a version without reading a digest.
	Sequence    int                        `json:"sequence"`
	Declaration secrets.VersionDeclaration `json:"declaration"`
	Parts       []secrets.Part             `json:"parts"`
}

type Current struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Binding struct {
	ID       string   `json:"id"`
	Versions []string `json:"versions"`
}

// Produced names material one lifecycle block captured from a proved effect,
// keyed by that block and the output's name. Only the lifecycle holds and
// withdraws it; no Secret declaration names it. Unproved marks material kept
// from a copy a removal would otherwise delete, whose effect was never proved
// (D124); a proved capture of the same entry clears it.
type Produced struct {
	Block    string `json:"block"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Unproved bool   `json:"unproved,omitempty"`
	Identity string `json:"identity,omitempty"`
}

// ProducedInput is one output a block offers for custody. Material is bounded
// memory the caller owns and clears. An unproved input never replaces an
// entry custody already holds.
type ProducedInput struct {
	Name     string
	Material secrets.Material
	Unproved bool
	Identity string
}

// ProducedMaterial is one produced entry's material as custody holds it, and
// whether its effect was never proved. Material is bounded memory the caller
// owns and clears.
type ProducedMaterial struct {
	Material secrets.Material
	Unproved bool
	Identity string
}

type Key struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Seals uint64 `json:"seals"`
}

type Snapshot struct {
	Versions          []Version
	Current           []Current
	Bindings          []Binding
	Produced          []Produced
	ActiveKey         string
	Keys              []Key
	Reserved          int
	ReservationCap    int
	RetainedArtifacts int
	CleanupRequired   bool
}

type Put struct {
	Declaration secrets.Declaration
	Material    secrets.Material
}

type BoundInput struct {
	Declaration secrets.Declaration
	Version     string
	Material    secrets.Material
}

type BoundMaterial struct {
	Version  Version
	Material secrets.Material
}

func Failure(code, message string) error {
	return OutcomeFailure(code, message, "", NotCommitted)
}

// OutcomeFailure reports the certainty the store can prove about a mutation.
func OutcomeFailure(code, message, remedy string, outcome Outcome) error {
	certainty := diagnostics.CertaintyUnproved
	switch outcome {
	case NotCommitted:
		certainty = diagnostics.CertaintyNone
	case Committed:
		certainty = diagnostics.CertaintyOwed
	}
	return &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{{
		Severity: "error", Code: "secret." + code, Message: message, Remediation: remedy, Certainty: certainty,
	}}}
}

// Unlisted refuses a keyring whose listing failed without naming why.
func Unlisted() error {
	return diagnostics.NewFailure("secret.store", "the context's keyring cannot list its Secret bindings", "")
}

// Uninitialized refuses a read or write of a store no encryption init has
// created, naming the init of the context whose store it is.
func Uninitialized(contextName string) error {
	message := "the secret store is not initialized"
	if contextName != "" {
		message = "the secret store of context " + contextName + " is not initialized"
	}
	return diagnostics.NewFailureWithRemediation("secret.store.uninitialized", message, "", secrets.Command(contextName, "encryption init"))
}
