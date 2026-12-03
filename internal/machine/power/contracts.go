package power

import (
	"context"
	"time"

	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
)

type CurrentSelection func(context.Context) (string, error)

// EffectiveState compiles the selected context's immutable input into the
// graph a power operation resolves its target in.
type EffectiveState interface {
	RenderEffective(context.Context, compilation.EffectiveRequest) (*compilation.EffectiveResult, error)
}

// Realization reports the verb of the context's current operation and the
// state of the one block that realizes a Machine on its provider, and whether
// the current plan names such a block. An emulated management controller is
// one of that block's effects, so a power operation asks it rather than the
// Machine as a whole, whose installation may still be unsettled.
type Realization interface {
	Realization(ctx context.Context, contextName, name string) (machine.OwnershipState, bool, error)
}

type RealizationEvidence interface {
	Evidence(ctx context.Context, contextName, kind, object string) ([]lifecycle.BlockEvidence, error)
	AppliedEvidence(ctx context.Context, contextName, kind, object string) ([]lifecycle.BlockEvidence, error)
}

// Identities reports the identity the context's current apply proved for one
// physical Machine, which a power operation holds it to before any request,
// and the controller host's own, read locally, which no request may reach.
type Identities interface {
	ProvedIdentity(context.Context, string, string) (machine.HardwareIdentity, bool, error)
	ControllerHost(context.Context) (HostIdentity, error)
}

type HostIdentity struct {
	UUID string
	MACs []string
}

// Runtime lends the controller's private execution boundary for exactly one
// bounded adapter call, with the Secret material that call needs bound.
type Runtime interface {
	WithRuntime(context.Context, lifecycle.RuntimeRequest, func(context.Context, lifecycle.Runtime) error) error
}

// Runner is the one Ansible boundary every power effect crosses. Power goes
// through the Machine's management controller, never through a hypervisor, so
// this is the same path a physical server takes.
type Runner interface {
	Run(context.Context, lifecycle.RunRequest) (lifecycle.RunResult, error)
}

type RegisteredLender interface {
	LendHostAccess(ctx context.Context, execution lifecycle.Execution, cluster, namespace string, placement machine.Placement, deadline time.Duration) (secrets.Material, func(), error)
}

// HostAccess mints one run's hosted KubeVirt access and the call that revokes it.
type HostAccess interface {
	LendHostAccess(context.Context, HostLend) (secrets.Material, func(), error)
}

type HostLend struct {
	Runtime    lifecycle.Runtime
	Cluster    string
	Namespace  string
	Machine    string
	Placement  machine.Placement
	Digest     string
	Deadline   time.Duration
	NotRevoked func(message string)
}

// Confirmer is the confirmation capability the composition supplies. Power
// asks through its ContextConfirmer when it has one, so a prompt names the
// Machine and the context it acts in.
type Confirmer interface {
	Confirm(context.Context, string, string) error
}

type ContextConfirmer interface {
	ConfirmIn(ctx context.Context, action, object, contextName string) error
}

// Reporter names where this run retains what its adapter prints, before that
// adapter runs, because a run that refuses reports a diagnostic rather than a
// result and its retained output is what an operator is told to read. It then
// carries the run as one progress step whose sub-steps are the adapter's
// groups, so a stop that waits on a guest is never silent.
type Reporter interface {
	ReportLogLocation(context.Context, lifecycle.LogLocation)
	ReportProgress(context.Context, lifecycle.ProgressEvent)
}

func failure(code, message, remediation string) error {
	return diagnostics.NewFailureWithRemediation(code, message, "", remediation)
}
