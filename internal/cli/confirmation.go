package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Confirmation uses lazy, invocation-owned capabilities. The read callback must
// observe cancellation even while awaiting input and must not read ahead.
type Confirmation struct {
	read       func(context.Context, []byte) (int, error)
	out        io.Writer
	isTerminal func() (bool, error)
	invocation []string
}

var _ confirm.Confirmer = (*Confirmation)(nil)

// NewConfirmation performs no input, output or terminal detection.
func NewConfirmation(read func(context.Context, []byte) (int, error), out io.Writer, isTerminal func() (bool, error)) *Confirmation {
	return &Confirmation{read: read, out: out, isTerminal: isTerminal}
}

// Repeating gives the confirmer the arguments of the invocation it confirms
// for, so a refusal's remedy repeats exactly that command with --yes rather
// than a shorter one that could do more than the plan the operator reviewed.
func (c *Confirmation) Repeating(args []string) *Confirmation {
	if c == nil {
		return nil
	}
	repeating := *c
	repeating.invocation = slices.Clone(args)
	return &repeating
}

// confirmation is how one question is asked and how it is refused when the
// answer is not yes: the code it refuses under, the exact prompt, the words
// its message opens with, what the operator reviews before repeating the
// command, and the context a context-backed command acts in, which the
// repeated command names.
type confirmation struct {
	code, prompt, label, review, scope string
	object                             *diagnostics.ObjectIdentity
	stop                               diagnostics.Stop
	attended                           bool
	hostKey                            string
}

func (c *Confirmation) Interactive() bool {
	if c == nil || c.isTerminal == nil {
		return false
	}
	interactive, err := c.isTerminal()
	return err == nil && interactive
}

// Confirm asks one typed question. Its kind alone selects the prompt and the
// refusal, so no consumer passes prompt text and no kind falls to a generic
// question.
func (c *Confirmation) Confirm(ctx context.Context, asked confirm.Question) error {
	question, err := questionOf(asked)
	if err != nil {
		return err
	}
	return c.confirm(ctx, question)
}

// ShownDigest is the prefix of a plan digest that a plan's last line and the
// question that confirms it both show.
func ShownDigest(digest string) string {
	if len(digest) > shownDigestLength {
		return digest[:shownDigestLength]
	}
	return digest
}

const shownDigestLength = 12

func questionOf(asked confirm.Question) (confirmation, error) {
	objects := escapeDisplayLine(strings.Join(asked.Objects, ", "))
	scope := escapeDisplayLine(asked.Context)
	in := objects + " in context " + scope
	switch asked.Kind {
	case confirm.Apply, confirm.Destroy, confirm.UpdateSecrets:
		return lifecycleQuestion(asked), nil
	case confirm.Install:
		return confirmation{code: "controller.install", label: "install", review: "the plan",
			prompt: "Confirm install on " + objects + "? [y/N] "}, nil
	case confirm.RebindHost:
		return confirmation{code: "controller.identity", label: "rebind", review: "both identities, affirm --recorded-host-retired and name this host's --machine-id, --product-uuid and --root-uuid",
			prompt: "Confirm the recorded host no longer runs this store, and rebind the controller record from " + objects + "? [y/N] "}, nil
	case confirm.Uninstall:
		return confirmation{code: "controller.uninstall", label: "uninstall", review: "the plan",
			prompt: "Confirm uninstall on " + objects + "? [y/N] "}, nil
	case confirm.DiscardStore:
		return confirmation{code: "controller.uninstall", label: "uninstall", review: "the plan",
			prompt: "Confirm the discard on " + objects + ", abandoning every context the unreadable store holds, whose objects and custodied access nothing names afterwards? [y/N] "}, nil
	case confirm.PurgeArtifact:
		return confirmation{code: "artifact.catalog", label: "artifact purge", review: "the purge plan",
			prompt: "Confirm purge of " + objects + " from the artifact catalog? [y/N] "}, nil
	case confirm.PurgeMedia:
		return confirmation{code: "media.store", label: "media purge", review: "the purge plan",
			prompt: "Confirm purge of " + objects + " from the media catalog? [y/N] "}, nil
	case confirm.DeleteArtifact:
		return confirmation{code: "artifact.catalog", label: "artifact deletion", review: "it",
			prompt: "Confirm deletion of " + objects + " from the artifact catalog? [y/N] "}, nil
	case confirm.ReplaceMedia, confirm.DeleteMedia:
		verb := map[confirm.Kind]string{confirm.ReplaceMedia: "replace", confirm.DeleteMedia: "delete"}[asked.Kind]
		return confirmation{code: "media.store", label: "media", review: "it",
			prompt: "Confirm " + verb + " of stored media " + objects + "? [y/N] "}, nil
	case confirm.Trust:
		return confirmation{code: "trust.identity", label: "trust", review: "the plan", scope: asked.Context,
			prompt: "Confirm trust for context " + scope + "? [y/N] "}, nil
	case confirm.HostKey:
		if asked.HostKey == nil {
			break
		}
		key := asked.HostKey
		return confirmation{code: "trust.identity", label: "host key",
			hostKey: "record it with bootwright machine trust --context " + asked.Context + " --name " + strings.Join(asked.Objects, ","),
			prompt: fmt.Sprintf("Trust %s %s for Machine %s at %s in context %s? [y/N] ",
				escapeDisplayLine(key.Type), escapeDisplayLine(key.Fingerprint), objects, escapeDisplayLine(key.Address), scope)}, nil
	case confirm.DeletePolicy:
		return confirmation{code: "access.policy", label: "policy deletion", review: "it with bootwright policy show", scope: asked.Context,
			prompt: "Confirm deletion of the session access policy of context " + scope + "? [y/N] "}, nil
	case confirm.RotateEncryption:
		return confirmation{code: "secret.store.conflict", label: "key rotation", review: "it", scope: asked.Context,
			prompt: "Confirm rotation of the secret encryption key of context " + scope + "? [y/N] "}, nil
	case confirm.ReplaceSecret, confirm.RenewSecret, confirm.DeleteSecret:
		noun := map[confirm.Kind]string{confirm.ReplaceSecret: "replacement", confirm.RenewSecret: "renewal", confirm.DeleteSecret: "deletion"}[asked.Kind]
		var identity *diagnostics.ObjectIdentity
		if len(asked.Objects) == 1 && api.ValidLexical(api.LexicalName, asked.Objects[0]) {
			identity = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Secret), Name: asked.Objects[0]}
		}
		return confirmation{code: "secret.store.conflict", label: "secret " + noun, object: identity,
			review: "it with bootwright secret check --context " + asked.Context, scope: asked.Context,
			prompt: "Confirm " + noun + " of secret " + in + "? [y/N] "}, nil
	case confirm.RestartBMC:
		noun, controllers, effect := "machine", "controller", "It becomes unreachable for minutes, its sessions, consoles and virtual media end, and the machine's power is not changed."
		if len(asked.Objects) > 1 {
			noun, controllers, effect = "machines", "controllers", "Each becomes unreachable for minutes, its sessions, consoles and virtual media end, and no machine's power is changed."
		}
		return confirmation{code: "machine.power", label: "management controller restart", review: "it", scope: asked.Context,
			prompt: "Confirm the restart of the management " + controllers + " of " + noun + " " + in + "? " + effect + " [y/N] "}, nil
	case confirm.StopMachine, confirm.RestartMachine, confirm.EjectMedia:
		noun := "machine"
		if len(asked.Objects) > 1 {
			noun = "machines"
		}
		if asked.Kind == confirm.EjectMedia {
			return confirmation{code: "machine.power", label: "media eject", review: "it", scope: asked.Context,
				prompt: "Confirm the media eject of " + noun + " " + in + "? [y/N] "}, nil
		}
		verb := map[confirm.Kind]string{confirm.StopMachine: "stop", confirm.RestartMachine: "restart"}[asked.Kind]
		if asked.Force {
			verb = "force " + verb
		}
		return confirmation{code: "machine.power", label: "power", review: "it", scope: asked.Context,
			prompt: "Confirm " + verb + " of " + noun + " " + in + "? [y/N] "}, nil
	case confirm.UpdateContext:
		return confirmation{code: "context.state", label: "context", review: "it",
			prompt: "Confirm update for context " + scope + "? [y/N] "}, nil
	case confirm.DeleteContext:
		return confirmation{code: "context.state", label: "context", review: "it",
			prompt: "Confirm " + escapeDisplayLine(asked.Detail) + " for context " + scope + "? [y/N] "}, nil
	case confirm.AdminCredentials:
		return confirmation{code: "context.state", label: "credential update", review: "it", scope: asked.Context,
			prompt: "Confirm the update of administrator credentials " + escapeDisplayLine(asked.Detail) + " of cluster " + in + "? [y/N] "}, nil
	case confirm.ResumeSignOn:
		return confirmation{code: "context.state", label: "sign-on", review: "it", scope: asked.Context,
			prompt: "Confirm resuming the single sign-on of cluster " + in + " through its identity provider? [y/N] "}, nil
	case confirm.SuspendSignOn:
		return confirmation{code: "context.state", label: "sign-on", review: "it", scope: asked.Context,
			prompt: "Confirm suspending the single sign-on of cluster " + in + ", returning its management gateway to local sign-in? [y/N] "}, nil
	}
	return confirmation{}, diagnostics.NewFailure("runtime.internal", "the "+escapeDisplayLine(string(asked.Kind))+" confirmation has no question", "")
}

// lifecycleQuestion names the plan the operator approves: the digest its plan
// printed last and what it does, so the answer is bound to that plan whatever
// order the plan and the prompt reach the terminal in.
func lifecycleQuestion(asked confirm.Question) confirmation {
	if asked.Kind == confirm.UpdateSecrets {
		return updateQuestion(asked)
	}
	verb, scope := string(asked.Kind), escapeDisplayLine(asked.Context)
	asking := confirmation{stop: commandUnconfirmed, label: verb, review: "the plan", scope: asked.Context}
	plan := asked.Plan
	if plan == nil {
		asking.prompt = "Confirm " + verb + " for context " + scope + "? [y/N] "
		return asking
	}
	asking.attended = plan.Attended
	action := verb
	if len(plan.Floor) != 0 {
		action += " " + escapeDisplayLine(strings.Join(plan.Floor, " "))
	}
	parts := []string{"plan " + escapeDisplayLine(ShownDigest(plan.Digest))}
	if plan.Ends {
		parts = append([]string{"settling with no step and ending the trimmed state for good"}, parts...)
	}
	if len(plan.Releases) != 0 {
		parts = append(parts, "releasing "+escapeDisplayLine(strings.Join(plan.Releases, ", "))+" for good")
	}
	if len(plan.Retained) != 0 {
		parts = append([]string{"keeping Ceph data on " + escapeDisplayLine(strings.Join(plan.Retained, ", "))}, parts...)
	}
	if len(plan.Withdraws) != 0 {
		export := "export first"
		if len(plan.Exports) != 0 {
			export = "export first with " + escapeDisplayLine(strings.Join(plan.Exports, "; "))
		}
		parts = append(parts, "withdrawing "+escapeDisplayLine(strings.Join(plan.Withdraws, ", "))+" for good, "+export)
	}
	if len(plan.Abandoned) != 0 {
		parts = append([]string{"leaving " + escapeDisplayLine(strings.Join(plan.Abandoned, ", ")) + " in place unmanaged with their disks, data and ownership marks"}, parts...)
	}
	switch {
	case plan.Ends:
	case len(plan.Floor) != 0:
		parts = append(parts, "taking back "+strconv.Itoa(plan.Steps)+" steps and keeping "+strconv.Itoa(plan.Kept))
	case plan.Steps == 1:
		parts = append(parts, "1 step")
	default:
		parts = append(parts, strconv.Itoa(plan.Steps)+" steps")
	}
	if plan.Consuming != 0 {
		loss := strconv.Itoa(plan.Consuming) + " losing data"
		if len(plan.Machines) != 0 {
			loss += " on Machines " + escapeDisplayLine(strings.Join(plan.Machines, ", "))
		}
		if plan.Disks != 0 {
			loss += " (" + strconv.Itoa(plan.Disks) + " disks)"
		}
		parts = append(parts, loss)
	}
	if plan.Widening != "" {
		parts = append(parts, escapeDisplayLine(plan.Widening))
	}
	switch {
	case plan.Remains == 1:
		parts = append(parts, "1 Machine keeps effects named under Remains")
	case plan.Remains > 1:
		parts = append(parts, strconv.Itoa(plan.Remains)+" Machines keep effects named under Remains")
	}
	asking.prompt = "Confirm " + action + " for context " + scope + ": " + strings.Join(parts, ", ") + "? [y/N] "
	return asking
}

// updateQuestion names the held Secrets and the update plan, never the apply's.
func updateQuestion(asked confirm.Question) confirmation {
	asking := confirmation{stop: commandUnconfirmed, label: "update", review: "the updates", scope: asked.Context}
	plan := ""
	if asked.Plan != nil {
		asking.attended = asked.Plan.Attended
		plan = ": plan " + escapeDisplayLine(ShownDigest(asked.Plan.Digest)) + ", " + strconv.Itoa(asked.Plan.Steps) + " update steps"
	}
	asking.prompt = "Confirm placing the current version of held secret " + escapeDisplayLine(strings.Join(asked.Objects, ", ")) +
		" in context " + escapeDisplayLine(asked.Context) + " before the apply" + plan + "? [y/N] "
	return asking
}

// remedy repeats the invocation with --yes, in the context it acts in. A
// confirmer that was not given the invocation names the same command, never a
// shorter one. A plan an unattended run refuses is never repeated with --yes:
// the operator is asked again in a terminal.
func (c *Confirmation) remedy(asked confirmation) string {
	command := "the same command"
	if c != nil {
		if repeated := repeatedCommand(c.invocation, asked.scope); repeated != "" {
			command = repeated
		}
	}
	if asked.attended {
		return "review " + asked.review + ", then repeat " + command + " in a terminal to be asked again"
	}
	return "review " + asked.review + ", then repeat " + command + " with --yes"
}

// confirm asks one confirmation. Every refusal but a cancellation names the
// command that repeats it, so the remedy rather than the message carries the
// flag. A host key is never accepted with --yes: its refusal names the command
// that records it.
func (c *Confirmation) confirm(ctx context.Context, asked confirmation) error {
	refuse := func(reason string) error {
		message, remedy := asked.label+" confirmation "+reason, "repeat the command to be asked again"
		switch {
		case asked.hostKey != "":
			remedy = asked.hostKey
		case reason != canceled:
			remedy = c.remedy(asked)
		}
		if asked.stop.Code != "" {
			return asked.stop.Fail(message, remedy)
		}
		diagnostic := diagnostics.Diagnostic{Severity: "error", Code: asked.code, Message: message, Object: asked.object, Remediation: remedy}
		if asked.code == "secret.store.conflict" {
			diagnostic.Certainty = diagnostics.CertaintyNone
		}
		return &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{diagnostic}}
	}
	if ctx.Err() != nil {
		return refuse(canceled)
	}
	if c == nil || c.read == nil || c.out == nil || c.isTerminal == nil {
		return refuse("is not configured")
	}
	interactive, err := c.isTerminal()
	if ctx.Err() != nil {
		return refuse(canceled)
	}
	if err != nil || !interactive {
		return refuse("requires an interactive terminal")
	}
	if err := c.ask(ctx, asked.prompt); err != nil {
		reason := strings.TrimPrefix(err.Error(), "confirmation ")
		if reason == declined {
			reason += "; nothing changed"
		}
		return refuse(reason)
	}
	return nil
}

const (
	canceled = "was canceled"
	declined = "was declined"
)

// ask writes one prompt and reads a single answer. It reads one byte at a time
// to avoid consuming input after the answer, and its 64-byte ceiling includes
// the LF that terminates it.
func (c *Confirmation) ask(ctx context.Context, prompt string) error {
	if n, err := io.WriteString(c.out, prompt); err != nil || n != len(prompt) {
		return errors.New("confirmation prompt could not be written")
	}
	var answer [64]byte
	for i := range answer {
		if ctx.Err() != nil {
			return errors.New("confirmation " + canceled)
		}
		n, err := c.read(ctx, answer[i:i+1])
		if ctx.Err() != nil {
			return errors.New("confirmation " + canceled)
		}
		if err != nil || n != 1 {
			return errors.New("confirmation answer could not be read")
		}
		if answer[i] == '\n' {
			value := strings.ToLower(strings.TrimSpace(string(answer[:i])))
			if value == "y" || value == "yes" {
				return nil
			}
			return errors.New("confirmation " + declined)
		}
	}
	return errors.New("confirmation answer exceeds the 64-byte limit")
}
