// Package confirm declares the one question a command asks before an effect
// and the one port that asks it.
package confirm

import (
	"context"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Kind is the closed set of effects a command asks about. The port renders
// each from its Question alone, so no consumer passes prompt text.
type Kind string

const (
	Apply            Kind = "apply"
	Destroy          Kind = "destroy"
	Install          Kind = "install"
	RebindHost       Kind = "rebind-host"
	Uninstall        Kind = "uninstall"
	DiscardStore     Kind = "discard-store"
	PurgeArtifact    Kind = "purge-artifact"
	PurgeMedia       Kind = "purge-media"
	DeleteArtifact   Kind = "delete-artifact"
	ReplaceMedia     Kind = "replace-media"
	DeleteMedia      Kind = "delete-media"
	Trust            Kind = "trust"
	HostKey          Kind = "host-key"
	DeletePolicy     Kind = "delete-policy"
	RotateEncryption Kind = "rotate-encryption"
	ReplaceSecret    Kind = "replace-secret"
	RenewSecret      Kind = "renew-secret"
	DeleteSecret     Kind = "delete-secret"
	StopMachine      Kind = "stop-machine"
	RestartMachine   Kind = "restart-machine"
	EjectMedia       Kind = "eject-media"
	RestartBMC       Kind = "restart-bmc"
	UpdateContext    Kind = "update-context"
	DeleteContext    Kind = "delete-context"
	AdminCredentials Kind = "admin-credentials"
	ResumeSignOn     Kind = "resume-sign-on"
	SuspendSignOn    Kind = "suspend-sign-on"
	UpdateSecrets    Kind = "update-secrets"
)

// Question is everything one confirmation asks. Context is the context the
// effect acts in, empty for this host; Objects are what it acts on; Detail is
// the consequence a kind states in the consumer's words; Plan binds a
// lifecycle answer to the plan the operator just read.
type Question struct {
	Kind    Kind
	Context string
	Objects []string
	Detail  string
	Force   bool
	Plan    *PlanBinding
	HostKey *ServerKey
}

// PlanBinding names the plan a lifecycle question approves: the digest its
// presented plan printed last, its step count, the steps it keeps, the steps
// that consume data-loss with the Machines and disks they affect, the floor
// flags of a staged destroy, what a lower floor widens and the access it withdraws. Attended
// marks a plan an unattended run refuses, so no refusal suggests --yes.
type PlanBinding struct {
	Digest    string
	Steps     int
	Kept      int
	Consuming int
	Machines  []string
	Disks     int
	Floor     []string
	Widening  string
	Attended  bool
	Retained  []string
	Remains   int
	Releases  []string
	Ends      bool
	Withdraws []string
	Exports   []string
}

// ServerKey is the server identity a trust-on-first-use question shows.
type ServerKey struct {
	Address, Type, Fingerprint string
}

// Confirmer is the one confirmation port. Interactive reports whether the
// answer can come from an operator; one that cannot makes the run unattended.
type Confirmer interface {
	Confirm(context.Context, Question) error
	Interactive() bool
}

// Required returns the confirmer a service is built with, or one that refuses
// every question when the composition supplied none, so a missing confirmer is
// a closed refusal and never a skipped question.
func Required(confirmer Confirmer) Confirmer {
	if confirmer == nil {
		return missing{}
	}
	return confirmer
}

const MissingRemedy = "report this build: it supplies no confirmation, so it cannot run a command that asks one"

type missing struct{}

func (missing) Confirm(ctx context.Context, asked Question) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return diagnostics.NewFailureWithRemediation("runtime.internal", "the "+string(asked.Kind)+" confirmation is not configured", "", MissingRemedy)
}

func (missing) Interactive() bool { return false }

// Func adapts a function to the port as an operator who is always present.
type Func func(context.Context, Question) error

func (f Func) Confirm(ctx context.Context, asked Question) error { return f(ctx, asked) }

func (Func) Interactive() bool { return true }
