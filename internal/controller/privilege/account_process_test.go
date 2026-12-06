package privilege

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type countingResolver struct {
	calls   int
	account Account
	err     error
}

func (r *countingResolver) Resolve(ctx context.Context) (Account, error) {
	r.calls++
	return r.account, r.err
}

func TestAProcessAccountResolvesOnceAndHandsOutCopies(t *testing.T) {
	source := &countingResolver{account: Account{UID: 1152, Name: "carol", Groups: []uint32{10, 20}}}
	resolver := NewProcessAccount(source)
	first, err := resolver.Resolve(t.Context())
	if err != nil || first.UID != 1152 {
		t.Fatalf("first = %+v (%v)", first, err)
	}
	first.Groups[0] = 99
	second, err := resolver.Resolve(t.Context())
	if err != nil || source.calls != 1 || !slices.Equal(second.Groups, []uint32{10, 20}) {
		t.Fatalf("second = %+v (%v) after %d lookups", second, err, source.calls)
	}
}

func TestAProcessAccountRemembersARefusalButNotACancelledCall(t *testing.T) {
	refused := accountRefusal{unansweredDirectory}
	source := &countingResolver{err: refused}
	resolver := NewProcessAccount(source)
	for range 3 {
		if _, err := resolver.Resolve(t.Context()); !errors.Is(err, errAccount) {
			t.Fatal(err)
		}
	}
	if source.calls != 1 {
		t.Fatalf("a remembered refusal looked up %d times", source.calls)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	source = &countingResolver{account: Account{UID: 1152}}
	resolver = NewProcessAccount(source)
	if _, err := resolver.Resolve(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	account, err := resolver.Resolve(t.Context())
	if err != nil || account.UID != 1152 {
		t.Fatalf("after a cancelled call = %+v (%v)", account, err)
	}
}

func TestAMalformedAnswerNamesItsShapeAndStillMatchesErrMalformed(t *testing.T) {
	files := accountFiles{passwd: []byte("carol:x:1152:1022::/home/carol:/bin/sh\ncarol:x:1152:1022::/home/carol:/bin/sh\n")}
	_, err := files.byUID(t.Context(), 1152)
	var answer malformedAnswer
	if !errors.Is(err, errMalformed) || !errors.As(err, &answer) || answer.lines != 2 {
		t.Fatalf("duplicate entry = %v", err)
	}
	_, err = accountFrom(t.Context(), files, accountRequest{uid: 1152, euid: 1152})
	var refusal accountRefusal
	if !errors.As(err, &refusal) || refusal.reason != "the account database returned 2 lines for the passwd lookup of UID 1152, not one" {
		t.Fatalf("refusal = %v", err)
	}
}
