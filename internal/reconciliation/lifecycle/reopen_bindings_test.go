package lifecycle

import (
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
)

// Bound Secret material an attempt could not read names the exact command
// that reopens the operation's bindings: an apply's continuation, which every
// run of that attempt carries, or, when the next command depends on what the
// whole run settles, status's next command.
func TestABindingRefusalNamesTheCommandThatReopensIt(t *testing.T) {
	t.Parallel()
	const continuation = "bootwright apply --context lab --authorize data-loss"
	if got, want := ReopenBindings("lab", continuation), "repeat "+continuation+", which reopens this operation's Secret bindings"; got != want {
		t.Fatalf("ReopenBindings = %q, want %q", got, want)
	}
	if got, want := ReopenBindings("lab", ""), "run bootwright status --context lab and repeat the command it names, which reopens this operation's Secret bindings"; got != want {
		t.Fatalf("ReopenBindings = %q, want %q", got, want)
	}
	if got := RunFor(Execution{Context: "lab", Continuation: continuation}, Invocation{}).Repeat; got != continuation {
		t.Fatalf("the run repeats %q, want %q", got, continuation)
	}
	if got := RunFor(Execution{Context: "lab"}, Invocation{}).Repeat; got != "" {
		t.Fatalf("a run without a continuation repeats %q", got)
	}
}

func TestTheBoundMaterialAccessorRefusesNamingTheReopen(t *testing.T) {
	t.Parallel()
	const continuation = "bootwright apply --context lab"
	execution := Execution{Context: "lab", Continuation: continuation, Material: map[string]secrets.Material{
		"client": secrets.NewMaterial(map[secrets.Part][]byte{secrets.UsernamePart: []byte("user")}),
	}}
	if value, err := BoundPart(execution, "client", secrets.UsernamePart); err != nil || string(value) != "user" {
		t.Fatalf("a bound part read %q, %v", value, diagnostics.Of(err))
	}
	for name, read := range map[string]func() error{
		"an unbound Secret": func() error { _, err := BoundMaterial(execution, "missing"); return err },
		"an unbound part":   func() error { _, err := BoundPart(execution, "client", secrets.PasswordPart); return err },
	} {
		reported := diagnostics.Of(read())
		if len(reported) != 1 || reported[0].Remediation != ReopenBindings("lab", continuation) {
			t.Errorf("%s refused %+v", name, reported)
		}
	}
}
