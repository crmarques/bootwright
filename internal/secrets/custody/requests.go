package custody

import (
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type SetRequest struct {
	ContextName      string
	Name             string
	Input            secrets.Input
	SkipConfirmation bool
}

type GenerateRequest struct {
	ContextName      string
	Name             string
	Renew            bool
	SkipConfirmation bool
}

type CheckRequest struct{ ContextName string }

type ListRequest struct {
	ContextName string
	Names       []string
}

type ShowRequest struct {
	ContextName string
	Name        string
	Part        secrets.Part
}

type DeleteRequest struct {
	ContextName      string
	Name             string
	SkipConfirmation bool
}

type BindRequest struct {
	ContextName string
	Names       []string
	Distinct    []secrets.DistinctKeys
	Kept        []string
}

type BindingRequest struct {
	ContextName string
	BindingID   string
}

type RebindRequest struct {
	ContextName string
	BindingID   string
	Names       []string
	Distinct    []secrets.DistinctKeys
	Kept        []string
	Rotating    []string
}

type BindingsRequest struct{ ContextName string }

// ProduceRequest offers one block's outputs for custody.
type ProduceRequest struct {
	Block   string
	Outputs []secretstore.ProducedInput
}

// ReadProducedRequest names one produced entry of a context.
type ReadProducedRequest struct {
	ContextName string
	Block       string
	Name        string
}

// MutationResult reports a set, generate or delete. Generate names, sorted,
// the generated Secrets it changed and those it left unchanged; only set
// reports parts.
type MutationResult struct {
	Context        secretstore.Context
	Name           string
	Changed        int
	Unchanged      int
	ChangedNames   []string
	UnchangedNames []string
	Parts          []secrets.Part
}

type CheckRow struct {
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Source  string         `json:"source"`
	Parts   []secrets.Part `json:"parts"`
	Status  string         `json:"status"`
	Version *string        `json:"version"`
	// Sequence is the version's per-secret ordinal, zero when no version
	// applies. The identifier stays the durable reference.
	Sequence int `json:"sequence"`
}

type CheckResult struct {
	Context secretstore.Context `json:"context"`
	Secrets []CheckRow          `json:"secrets"`
}

type ReadinessRequest struct{ ContextName string }

type ReadinessRow struct {
	Name   string
	Status string
	Remedy string
}

type ListRow struct {
	Name           string         `json:"name"`
	Type           string         `json:"type"`
	Source         string         `json:"source"`
	Parts          []secrets.Part `json:"parts"`
	State          string         `json:"state"`
	CurrentVersion *string        `json:"currentVersion"`
	// CurrentSequence is the current version's per-secret ordinal, zero when no
	// current version applies.
	CurrentSequence int `json:"currentSequence"`
	BoundVersions   int `json:"boundVersions"`
}

type ListResult struct {
	Context secretstore.Context `json:"context"`
	Secrets []ListRow           `json:"secrets"`
}

type RevealResult struct {
	Material secrets.Material
	Part     secrets.Part
}
