package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/diagnostics"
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
	// Output is the retained output of an observation that stopped the step.
	Output string `json:"-"`
	// Remedied: Next is the failure's own Remedy, not the check's generic text.
	Remedied bool `json:"-"`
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

// nextOf returns the remedy that a refusal or a failed effect names, or "".
func nextOf(err error) string {
	var r Remedy
	if !errors.As(err, &r) {
		return ""
	}
	return r.Next
}

type progressKey struct{}
type progress struct {
	sync.Mutex
	check    Check
	read     bool
	observed bool
	cause    string
	code     string
	blocked  string
	note     string
	next     string
	output   string
}

// reportBlocked keeps the reason code and the fixed note of a step that its
// observation at execution blocked, so the operator sees why it did not run.
func reportBlocked(ctx context.Context, d Decision) {
	p, ok := ctx.Value(progressKey{}).(*progress)
	if !ok || d.Decision != "blocked" || !strings.Contains(d.Reason, ".") || strings.ContainsAny(d.Reason, " \n") {
		return
	}
	p.Lock()
	p.blocked, p.note, p.next = d.Reason, d.Note, d.Next
	p.Unlock()
}

func reportOutput(ctx context.Context, path string) {
	if p, ok := ctx.Value(progressKey{}).(*progress); ok && path != "" {
		p.Lock()
		p.output = path
		p.Unlock()
	}
}

func reportCause(ctx context.Context, err error) {
	p, ok := ctx.Value(progressKey{}).(*progress)
	if !ok || err == nil {
		return
	}
	var cause ActionCause
	p.Lock()
	defer p.Unlock()
	switch {
	case errors.As(err, &cause):
		p.cause = cause.ActionCause()
	case noting(ctx):
		p.cause = ownFailure
	}
	if code, typed := diagnostics.RefusalCode(err); typed {
		p.code = code
	}
	if next := nextOf(err); next != "" {
		p.next = next
	}
}

const ownFailure = "Bootwright's own step failed; the retained output of the attempt ends with its error"

var errStopUnproved = errors.New("safety.unknown-state: verify worker termination before retry")

type outputNoteKey struct{}

// WithOutputNote gives the step executor the retained output that the
// OutputOpener opened under ctx, for Bootwright's own errors (OUTPUT-34).
func WithOutputNote(ctx context.Context, note func(string)) context.Context {
	return context.WithValue(ctx, outputNoteKey{}, note)
}

func noting(ctx context.Context) bool {
	_, ok := ctx.Value(outputNoteKey{}).(func(string))
	return ok
}

const maxNote = 1024

func noteOutput(ctx context.Context, what string, err error) {
	note, ok := ctx.Value(outputNoteKey{}).(func(string))
	if !ok || err == nil {
		return
	}
	text := strings.ToValidUTF8(strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(err.Error()), "?")
	if len(text) > maxNote {
		cut := maxNote
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + " [cut]"
	}
	note("# bootwright: " + what + ": " + text + "\n")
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
	details := &CheckProgress{Step: step.ID, Target: step.Target, Code: "apply.pending-object", Check: "native identity and readiness", Last: "no verified completion", Next: "Inspect the recorded operation and verify native ownership before retrying.", Cause: p.cause, Output: p.output}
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
	} else if p.code != "" {
		details.Code, details.Last = p.code, "the effect failed"
	}
	if p.next != "" {
		details.Next, details.Remedied = p.next, true
	}
	if timedOut {
		details.Code = "safety.unknown-state"
		details.Last += fmt.Sprintf(", exceeded %s", deadline(step))
	}
	return details
}

func (p *progress) effectCode() string {
	p.Lock()
	defer p.Unlock()
	return p.code
}

func (p *progress) recorded() bool {
	p.Lock()
	defer p.Unlock()
	return p.observed
}
