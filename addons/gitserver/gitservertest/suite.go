// Package gitservertest holds the executable contract of a Git server
// adapter and an in-memory server that passes it. A new adapter must pass Run
// against a fake of its vendor API before the controller may select it.
package gitservertest

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

// Control reaches the server behind the adapter so that Run can observe and
// provoke what the adapter must handle.
type Control interface {
	// Writes counts the requests that changed the server.
	Writes() int
	// RevokeReader makes the server reject the reader that Run issued.
	RevokeReader()
	// Outage makes the server stop answering reader checks.
	Outage(on bool)
	// ServerError makes the server answer every request with a 5xx status.
	ServerError(on bool)
	// StrandPending leaves a temporary grant open and reports true. An
	// adapter that never holds one reports false.
	StrandPending() bool
}

// Target is a fresh disposable server and the adapter that reaches it. The
// owner credential in Config is valid, the namespace does not exist yet, and
// Project.Path lies inside the namespace.
type Target struct {
	Factory gitserver.Factory
	Config  gitserver.Config
	Project gitserver.Project
	Control Control
}

// Backend starts one Target for each scenario.
type Backend func(*testing.T) Target

type custody struct {
	ns     int64
	grants map[string]map[string][]byte
}

func newCustody() *custody { return &custody{grants: map[string]map[string][]byte{}} }

func (c *custody) SaveNamespace(id int64) error { c.ns = id; return nil }
func (c *custody) Load(role string) (map[string][]byte, error) {
	return c.grants[role], nil
}
func (c *custody) Save(role string, parts map[string][]byte) error {
	c.grants[role] = parts
	return nil
}

func (c *custody) snapshot() map[string]map[string][]byte {
	out := map[string]map[string][]byte{}
	for role, parts := range c.grants {
		out[role] = maps.Clone(parts)
	}
	return out
}

func equalParts(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, func(x, y []byte) bool { return string(x) == string(y) })
}

func (c *custody) unchanged(before map[string]map[string][]byte) bool {
	if len(c.grants) != len(before) {
		return false
	}
	for role, parts := range before {
		if !equalParts(c.grants[role], parts) {
			return false
		}
	}
	return true
}

func generation(c byte) string { return strings.Repeat(string(c), 64) }

// bootstrap reconciles one generation against an empty server and returns
// the Server that carries the recorded namespace.
func bootstrap(t *testing.T, tg Target, c *custody, version string) gitserver.Server {
	t.Helper()
	cfg := tg.Config
	cfg.NamespaceID = 0
	status, err := tg.Factory(cfg).Reconcile(t.Context(), c, version, true)
	if err != nil || !status.Ready || c.ns <= 0 {
		t.Fatalf("bootstrap: ready=%v namespace=%d: %v", status.Ready, c.ns, err)
	}
	cfg.NamespaceID = c.ns
	return tg.Factory(cfg)
}

// Run checks the contract of gitserver.Server and gitserver.Repository.
func Run(t *testing.T, backend Backend) {
	t.Run("reconcile observes before it writes", func(t *testing.T) {
		// Proves: GIT-61
		tg := backend(t)
		c := newCustody()
		cfg := tg.Config
		cfg.NamespaceID = 0
		before := tg.Control.Writes()
		status, err := tg.Factory(cfg).Reconcile(t.Context(), c, generation('a'), false)
		if err != nil || status.Ready || c.ns != 0 || len(c.grants) != 0 || tg.Control.Writes() != before {
			t.Fatalf("observation wrote or claimed readiness: %+v writes %d to %d: %v", status, before, tg.Control.Writes(), err)
		}
		if _, err = tg.Factory(cfg).Reconcile(t.Context(), c, "short", true); !errors.Is(err, gitserver.Refused) {
			t.Fatalf("short generation: %v", err)
		}
		s := bootstrap(t, tg, c, generation('a'))
		for _, role := range []string{"reader", "writer"} {
			g, err := gitserver.DecodeControllerGrant(c.grants[role])
			if err != nil || g.ID <= 0 || g.Namespace != c.ns || len(g.Token) == 0 && len(g.Password) == 0 {
				t.Fatalf("%s grant %q: %v", role, c.grants[role], err)
			}
			if soon, err := g.Expiry(); err != nil || soon {
				t.Fatalf("%s grant expiry: %v %v", role, soon, err)
			}
		}
		saved, writes := c.snapshot(), tg.Control.Writes()
		for _, write := range []bool{false, true} {
			status, err = s.Reconcile(t.Context(), c, generation('a'), write)
			if err != nil || !status.Ready || !c.unchanged(saved) || tg.Control.Writes() != writes {
				t.Fatalf("replay write=%v changed the server or its grants: %+v: %v", write, status, err)
			}
		}
	})

	t.Run("reconcile refuses a grant it cannot recover", func(t *testing.T) {
		// Proves: GIT-61
		tg := backend(t)
		first := newCustody()
		s := bootstrap(t, tg, first, generation('a'))
		lost := newCustody()
		lost.ns = first.ns
		before := tg.Control.Writes()
		if _, err := s.Reconcile(t.Context(), lost, generation('a'), true); err == nil || tg.Control.Writes() != before {
			t.Fatalf("issued or adopted a grant with no saved value: %v", err)
		}
	})

	t.Run("retire needs the exact grant", func(t *testing.T) {
		// Proves: GIT-61
		tg := backend(t)
		old, next := newCustody(), newCustody()
		s := bootstrap(t, tg, old, generation('a'))
		if status, err := s.Reconcile(t.Context(), next, generation('b'), true); err != nil || !status.Ready {
			t.Fatalf("second generation: %v", err)
		}
		id := func(role string) int64 {
			g, err := gitserver.DecodeControllerGrant(old.grants[role])
			if err != nil {
				t.Fatal(err)
			}
			return g.ID
		}
		ctx := t.Context()
		for name, err := range map[string]error{
			"crossed role":  s.Retire(ctx, generation('a'), "reader", id("writer")),
			"unknown role":  s.Retire(ctx, generation('a'), "admin", id("reader")),
			"zero id":       s.Retire(ctx, generation('a'), "reader", 0),
			"short version": s.Retire(ctx, "a", "reader", id("reader")),
		} {
			if !errors.Is(err, gitserver.Refused) {
				t.Errorf("%s: %v", name, err)
			}
		}
		for range 2 {
			for _, role := range []string{"reader", "writer"} {
				if err := s.Retire(ctx, generation('a'), role, id(role)); err != nil {
					t.Fatalf("retire %s: %v", role, err)
				}
			}
		}
		if status, err := s.Reconcile(ctx, old, generation('a'), false); err == nil && status.Ready {
			t.Error("a retired generation still verifies")
		}
		if status, err := s.Reconcile(ctx, next, generation('b'), false); err != nil || !status.Ready {
			t.Fatalf("retirement reached another generation: %v", err)
		}
	})

	t.Run("a reader is issued once and bound to its project", func(t *testing.T) {
		// Proves: GIT-61, GIT-66
		tg := backend(t)
		s := bootstrap(t, tg, newCustody(), generation('a'))
		repo := s.Repository(tg.Project)
		ctx := t.Context()
		state, err := repo.Inspect(ctx)
		if err != nil || state.NamespaceID <= 0 || state.Project != 0 || state.ReaderID != 0 || state.Pending != 0 {
			t.Fatalf("empty namespace: %+v: %v", state, err)
		}
		if err = repo.Create(ctx); err != nil {
			t.Fatal(err)
		}
		state, err = repo.Inspect(ctx)
		if err != nil || state.Project <= 0 || !state.Policy || !state.Protected || state.ReaderID != 0 || state.Pending != 0 {
			t.Fatalf("created project: %+v: %v", state, err)
		}
		if err = repo.Protect(ctx, state.NamespaceID, state.Project); err != nil {
			t.Fatal("protect again:", err)
		}
		project := fmt.Sprint(state.Project)
		var saved map[string][]byte
		if err = repo.IssueReader(ctx, project, func(parts map[string][]byte) error { saved = parts; return nil }); err != nil {
			t.Fatal(err)
		}
		grant, err := gitserver.DecodeReaderGrant(saved)
		if err != nil || grant.ID <= 0 || grant.Username == "" || len(grant.Password) == 0 || !grant.Expires.After(time.Now()) || grant.Project != "" || grant.Identity != "" {
			t.Fatalf("reader grant %q: %v", saved, err)
		}
		after, err := repo.Inspect(ctx)
		if err != nil || after.ReaderID != grant.ID || after.Pending != 0 || !after.Protected || after.Project != state.Project {
			t.Fatalf("after issuance: %+v: %v", after, err)
		}
		grant.Project = project
		if err = repo.CheckReader(ctx, grant.Encode()); err != nil {
			t.Fatal("issued reader refused:", err)
		}
	})

	t.Run("a reader check asks the server", func(t *testing.T) {
		// Proves: GIT-66
		tg := backend(t)
		s := bootstrap(t, tg, newCustody(), generation('a'))
		repo := s.Repository(tg.Project)
		ctx := t.Context()
		if err := repo.Create(ctx); err != nil {
			t.Fatal(err)
		}
		state, err := repo.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		project := fmt.Sprint(state.Project)
		var good map[string][]byte
		if err = repo.IssueReader(ctx, project, func(parts map[string][]byte) error {
			g, err := gitserver.DecodeReaderGrant(parts)
			g.Project = project
			good = g.Encode()
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err = repo.CheckReader(ctx, good); err != nil {
			t.Fatal("live reader:", err)
		}
		stale := maps.Clone(good)
		stale["password"] = []byte("stale")
		if err = repo.CheckReader(ctx, stale); !errors.Is(err, gitserver.Refused) {
			t.Fatal("accepted a password the server rejects:", err)
		}
		tg.Control.Outage(true)
		err = repo.CheckReader(ctx, good)
		if !errors.Is(err, gitserver.Unavailable) || errors.Is(err, gitserver.Refused) {
			t.Fatal("outage is not Unavailable:", err)
		}
		tg.Control.Outage(false)
		tg.Control.RevokeReader()
		if err = repo.CheckReader(ctx, good); !errors.Is(err, gitserver.Refused) {
			t.Fatal("accepted a revoked reader:", err)
		}
	})

	t.Run("a server error is unavailable, not refused", func(t *testing.T) {
		// Proves: GIT-66
		tg := backend(t)
		c := newCustody()
		s := bootstrap(t, tg, c, generation('a'))
		repo := s.Repository(tg.Project)
		ctx := t.Context()
		if err := repo.Create(ctx); err != nil {
			t.Fatal(err)
		}
		state, err := repo.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		project := fmt.Sprint(state.Project)
		var good map[string][]byte
		if err = repo.IssueReader(ctx, project, func(parts map[string][]byte) error {
			g, err := gitserver.DecodeReaderGrant(parts)
			g.Project = project
			good = g.Encode()
			return err
		}); err != nil {
			t.Fatal(err)
		}
		saved, writes := c.snapshot(), tg.Control.Writes()
		tg.Control.ServerError(true)
		calls := map[string]func() error{
			"check reader": func() error { return repo.CheckReader(ctx, good) },
			"inspect":      func() error { _, err := repo.Inspect(ctx); return err },
			"observe": func() error {
				_, err := s.Reconcile(ctx, c, generation('a'), false)
				return err
			},
		}
		for name, call := range calls {
			if err := call(); !errors.Is(err, gitserver.Unavailable) || errors.Is(err, gitserver.Refused) {
				t.Errorf("%s answered %v on a 5xx", name, err)
			}
		}
		if !c.unchanged(saved) || tg.Control.Writes() != writes {
			t.Error("a 5xx changed the server or its grants")
		}
		tg.Control.ServerError(false)
		if err = repo.CheckReader(ctx, good); err != nil {
			t.Fatal("reader after the server recovered:", err)
		}
	})

	t.Run("pending grants close", func(t *testing.T) {
		// Proves: GIT-61
		tg := backend(t)
		s := bootstrap(t, tg, newCustody(), generation('a'))
		repo := s.Repository(tg.Project)
		ctx := t.Context()
		if err := repo.Create(ctx); err != nil {
			t.Fatal(err)
		}
		if !tg.Control.StrandPending() {
			state, err := repo.Inspect(ctx)
			if err != nil || state.Pending != 0 {
				t.Fatalf("adapter without temporary grants reports %+v: %v", state, err)
			}
			return
		}
		state, err := repo.Inspect(ctx)
		if err != nil || state.Pending == 0 {
			t.Fatalf("stranded grant not reported: %+v: %v", state, err)
		}
		if err = repo.ClosePending(ctx); err != nil {
			t.Fatal(err)
		}
		if state, err = repo.Inspect(ctx); err != nil || state.Pending != 0 {
			t.Fatalf("pending after close: %+v: %v", state, err)
		}
		tg.Control.StrandPending()
		if err = repo.IssueReader(ctx, fmt.Sprint(state.Project), func(map[string][]byte) error { return nil }); err != nil {
			t.Fatal("issuance beside a stranded grant:", err)
		}
		if state, err = repo.Inspect(ctx); err != nil || state.Pending != 0 || state.ReaderID == 0 {
			t.Fatalf("after issuance: %+v: %v", state, err)
		}
	})
}

// FakeBackend serves each scenario from a new in-memory Fake.
func FakeBackend(t *testing.T) Target {
	f := NewFake("platform")
	return Target{
		Factory: f.Factory,
		Config:  gitserver.Config{URL: "https://git.example.test", Namespace: "platform", Token: "owner", Marker: "marker"},
		Project: gitserver.Project{Path: "platform/project", Branch: "main", Marker: "mark", ReaderName: "fixture", Operation: "temporary"},
		Control: f,
	}
}
