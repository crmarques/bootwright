package power

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// PowerRequest is what one invocation asks for, for each of Names.
type PowerRequest struct {
	Hold             *lifecycle.RunHold
	ContextName      string
	Names            []string
	Verb             Verb
	Force            bool
	SkipConfirmation bool
}

// MediaStatusRequest selects the Machines whose virtual media to read.
type MediaStatusRequest struct {
	ContextName string
	Names       []string
}

type MediaStatusResult struct {
	Context  string
	Machines []MediaStatusRow
	Warnings []diagnostics.Diagnostic
}

type MediaStatusRow struct {
	Machine string
	Media   string
}

// Identity names the context and Machine one request acts on.
type Identity struct {
	Context api.ContextName `json:"context"`
	Object  string          `json:"object"`
}

// Access is the management endpoint the Machine's arm reaches it through, the
// declaration or host cluster whose credential answers it, and how its
// transport is verified. No material is named here.
type Access struct {
	CredentialsRef  string `json:"credentialsRef"`
	Endpoint        string `json:"endpoint"`
	HostCluster     string `json:"hostCluster,omitempty"`
	TLSVerification string `json:"tlsVerification,omitempty"`
	// TLSVerify and TrustBundleRef carry the Machine's declared trust to the
	// adapter: a controller whose certificate an internal authority issued is
	// verified against the bundle naming that authority alone, one with no
	// bundle against the system trust store, and one declared unverified is
	// not verified at all.
	TLSVerify      bool   `json:"tlsVerify"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

// Request is the complete frozen intent for one power operation. It carries no
// secret value: the controller credential reaches the adapter as an
// operation-scoped file at execution.
type Request struct {
	// Arm keys the substrate machine port that answers this request.
	Arm         substrate.Arm         `json:"arm"`
	Controller  Access                `json:"controller"`
	Force       bool                  `json:"force"`
	Identity    Identity              `json:"identity"`
	MachinePort substrate.MachinePort `json:"machinePort"`
	Placement   machineref.Placement  `json:"placement"`
	Verb        Verb                  `json:"verb"`
	// Version is the request shape the adapter validates before it acts, so
	// automation never runs against a request it does not understand.
	Version string `json:"version"`
}

// Result is what the operation proved. Power is the state the controller
// reported after the operation settled, never the state it was asked for. A
// run that fails once its runtime is lent proves nothing, so its row names only
// its Machine and where its adapter output is retained.
type Result struct {
	Context       string
	Machine       string
	Verb          Verb
	Power         string
	Previous      string
	Changed       bool
	Media         string
	PreviousMedia string
	// LogLocation and Logs name this run's retained adapter output on this host
	// and in the log root: troubleshooting material, never evidence.
	LogLocation string
	Logs        []string
	// Run is the bounded run's name, such as run-000003; empty if none.
	Run string
}

// Results holds a row per admitted Machine, in ascending name order.
type Results struct {
	Context  string
	Verb     Verb
	Machines []Result
	Warnings []diagnostics.Diagnostic
}

// Canonical encodes the request exactly as the adapter consumes it, refusing
// anything a later reader could interpret differently.
func (r Request) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "power")
}
