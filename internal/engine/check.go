package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/plan"
)

// Only fixed descriptions cross the observation boundary. A native message,
// value, command, credential or response body must never enter this channel.
type Check uint8

const (
	NativeState Check = iota
	Subscription
	Readiness
	Application
	Child
	Storage
	JoinImage
	ClientCSR
	ServingCSR
	WorkerPlacement
)

type CheckProgress struct {
	Step   string `json:"step"`
	Target string `json:"target"`
	Check  string `json:"check"`
	Last   string `json:"lastObservation"`
	Next   string `json:"next"`
	Cause  string `json:"cause,omitempty"`
	Code   string `json:"-"`
}

func (p *CheckProgress) Error() string {
	text := fmt.Sprintf("%s: %s on %s: %s (%s)", p.Code, p.Step, p.Target, p.Check, p.Last)
	if p.Cause != "" {
		text += "; the effect failed: " + p.Cause
	}
	return text
}

// ActionCause is a failed effect's own account: bounded, printable text that
// holds no secret value. Only such an error reaches CheckProgress.
type ActionCause interface{ ActionCause() string }

type progressKey struct{}
type progress struct {
	sync.Mutex
	check    Check
	read     bool
	observed bool
	cause    string
	blocked  string
	note     string
}

// reportBlocked keeps the reason code and the fixed note of a step that its
// observation at execution blocked, so the operator sees why it did not run.
func reportBlocked(ctx context.Context, d Decision) {
	p, ok := ctx.Value(progressKey{}).(*progress)
	if !ok || d.Decision != "blocked" || !strings.Contains(d.Reason, ".") || strings.ContainsAny(d.Reason, " \n") {
		return
	}
	p.Lock()
	p.blocked, p.note = d.Reason, d.Note
	p.Unlock()
}

func reportCause(ctx context.Context, err error) {
	var cause ActionCause
	if p, ok := ctx.Value(progressKey{}).(*progress); ok && errors.As(err, &cause) {
		p.Lock()
		p.cause = cause.ActionCause()
		p.Unlock()
	}
}

func ReportCheck(ctx context.Context, check Check, read bool) {
	if p, ok := ctx.Value(progressKey{}).(*progress); ok {
		p.Lock()
		p.check, p.read, p.observed = check, read, true
		p.Unlock()
	}
}
func (p *progress) result(step plan.Step, timedOut bool) *CheckProgress {
	p.Lock()
	defer p.Unlock()
	details := &CheckProgress{Step: step.ID, Target: step.Target, Code: "apply.pending-object", Check: "native identity and readiness", Last: "no verified completion", Next: "Inspect the recorded operation and verify native ownership before retrying.", Cause: p.cause}
	if details.Target == "" {
		details.Target = step.Object
	}
	if details.Target == "" {
		details.Target = step.ID
	}
	switch p.check {
	case Subscription:
		details.Check = "Subscription and InstallPlan"
		details.Next = "Verify read access, the catalog, channel and expected CSV before retrying."
	case Readiness:
		details.Check = "Kubernetes readiness"
		details.Next = "Inspect the target resource conditions and operator events."
	case Application, Child:
		details.Check = "Argo CD Application revision and health"
		if p.check == Child {
			details.Check = "Argo CD child ownership and revision"
		}
		details.Next = "Compare the live Application, tracking identity and reviewed revision before resuming."
	case JoinImage:
		details.Check = "worker boot image"
		details.Next = "Deliver the private image once through the verified console, then supply independent client CSR evidence and resume apply."
	case ClientCSR, ServingCSR:
		details.Code = "openshift.request-not-approved"
		details.Check = "worker client certificate"
		details.Next = "Verify the client CSR key and requester against the independent console. Leave other requests pending."
		if p.check == ServingCSR {
			details.Check = "worker serving certificate"
			details.Next = "Verify media removal, serving key and node addresses from the trusted console before resuming."
		}
	case WorkerPlacement:
		details.Check = "worker identity, readiness and placement"
		details.Next = "Check the machine UUID, internal IP, readiness and conflicting labels or taints."
	case Storage:
		details.Check = "Ceph endpoint and native inventory"
		details.Next = "Verify connectivity, cluster identity and service health before resuming."
	}
	if p.observed {
		details.Last = "check could not be verified"
		if p.read {
			details.Last = "resource observed without confirmed readiness"
		}
	}
	if p.check == JoinImage && p.read {
		details.Last = "private image generated and recorded"
	}
	if p.blocked != "" {
		details.Code, details.Check, details.Last = p.blocked, "observation before the effect", "blocked"
		details.Next = "Resolve the cause, then resume the operation."
		if p.note != "" {
			details.Last = p.note
		}
	}
	if timedOut {
		details.Code = "safety.unknown-state"
		details.Last += fmt.Sprintf(", exceeded %s", deadline(step))
	}
	return details
}

func (p *progress) recorded() bool {
	p.Lock()
	defer p.Unlock()
	return p.observed
}
