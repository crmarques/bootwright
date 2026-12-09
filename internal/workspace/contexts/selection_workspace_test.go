package contexts_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/crmarques/bootwright/internal/secrets/secretstore"
	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

type secretSelectionReader struct {
	contexts.SelectionStore
	name  string
	err   error
	reads int
}

func (s *secretSelectionReader) Read(context.Context) (contexts.Selection, error) {
	s.reads++
	return contexts.Selection{Name: s.name}, s.err
}

type namedSecretWorkspace struct {
	secretstore.Workspace
	names []string
}

func (s *namedSecretWorkspace) SecretContext(_ context.Context, name string) (secretstore.ContextSnapshot, error) {
	s.names = append(s.names, name)
	return secretstore.ContextSnapshot{Context: secretstore.Context{Name: name}}, nil
}

func TestSecretContextDoesNotFallBackFromAnExplicitNameOrUnreadableSelection(t *testing.T) {
	cause := errors.New("selection unreadable")
	for _, tc := range []struct {
		name, explicit, selected, want string
		configured, target             bool
		readErr                        error
		reads                          int
	}{
		{name: "explicit ignores unreadable selection", explicit: "asked", selected: "elsewhere", want: "asked", configured: true, target: true, readErr: cause},
		{name: "omitted reads selection", selected: "chosen", want: "chosen", configured: true, target: true, reads: 1},
		{name: "omitted without a selection store", target: true},
		{name: "omitted on read failure", configured: true, target: true, selected: "elsewhere", readErr: cause, reads: 1},
		{name: "explicit without a secret workspace", explicit: "asked"},
		{name: "empty selection", configured: true, target: true, reads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection := &secretSelectionReader{name: tc.selected, err: tc.readErr}
			target := &namedSecretWorkspace{}
			workspace := contexts.SelectionWorkspace{}
			if tc.configured {
				workspace.Selection = selection
			}
			if tc.target {
				workspace.Workspace = target
			}
			got, err := workspace.SecretContext(t.Context(), tc.explicit)
			if selection.reads != tc.reads || got.Context.Name != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("secret context = %+v (%v), reads %d, want %q and %d reads", got, err, selection.reads, tc.want, tc.reads)
			}
			var wantCalls []string
			if tc.want != "" {
				wantCalls = []string{tc.want}
			}
			if !slices.Equal(target.names, wantCalls) || tc.readErr != nil && tc.reads != 0 && !errors.Is(err, tc.readErr) {
				t.Fatalf("workspace calls = %v (%v), want %v", target.names, err, wantCalls)
			}
		})
	}
}
