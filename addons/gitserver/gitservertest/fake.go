package gitservertest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
)

type grant struct {
	id      int64
	revoked bool
}

type reader struct {
	id       int64
	password string
	revoked  bool
	expires  time.Time
}

type project struct {
	id        int64
	protected bool
	reader    *reader
}

// Fake is an in-memory Git server. It keeps one namespace, the controller
// grants of each generation and one project. Its Server and Repository follow
// the contract, so tests of the controller need no vendor API.
type Fake struct {
	mu      sync.Mutex
	name    string
	ns      int64
	grants  map[string]*grant
	project *project
	pending bool
	outage  bool
	writes  int
	next    int64

	serverError bool
}

// NewFake returns a server whose namespace does not exist yet.
func NewFake(namespace string) *Fake {
	return &Fake{name: namespace, grants: map[string]*grant{}, next: 10}
}

// Factory builds the Server that the controller sees. It fits gitserver.Factory.
func (f *Fake) Factory(c gitserver.Config) gitserver.Server { return fakeServer{f, c} }

func (f *Fake) Writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

func (f *Fake) Outage(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outage = on
}

func (f *Fake) ServerError(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.serverError = on
}

func (f *Fake) RevokeReader() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.project != nil && f.project.reader != nil {
		f.project.reader.revoked = true
	}
}

func (f *Fake) StrandPending() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = true
	return true
}

func (f *Fake) id() int64 {
	f.next++
	return f.next
}

func renewal(days int) time.Time {
	n := time.Now().UTC().AddDate(0, 0, days)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

type fakeServer struct {
	f *Fake
	c gitserver.Config
}

func (s fakeServer) Reconcile(ctx context.Context, custody gitserver.Custody, version string, write bool) (gitserver.Status, error) {
	f := s.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.serverError {
		return gitserver.Status{}, gitserver.Unavailable
	}
	if len(version) != 64 || s.c.Namespace != f.name {
		return gitserver.Status{}, gitserver.Refused
	}
	if f.ns == 0 {
		if s.c.NamespaceID != 0 {
			return gitserver.Status{}, gitserver.Refused
		}
		if !write {
			return gitserver.Status{}, nil
		}
		f.ns = f.id()
		f.writes++
	}
	if s.c.NamespaceID == 0 {
		if err := custody.SaveNamespace(f.ns); err != nil {
			return gitserver.Status{}, err
		}
	} else if s.c.NamespaceID != f.ns {
		return gitserver.Status{}, gitserver.Refused
	}
	status := gitserver.Status{Ready: true}
	for _, role := range []string{"reader", "writer"} {
		key := role + "/" + version
		saved, err := custody.Load(role)
		if err != nil {
			return gitserver.Status{}, err
		}
		live := f.grants[key]
		if len(saved) == 0 {
			if live != nil {
				return gitserver.Status{}, gitserver.Refused
			}
			if !write {
				status.Ready = false
				continue
			}
			live = &grant{id: f.id()}
			f.grants[key] = live
			f.writes++
			saved = gitserver.ControllerGrant{ID: live.id, Namespace: f.ns, Expires: renewal(90), Token: []byte(fmt.Sprint("token-", live.id))}.Encode()
			if err = custody.Save(role, saved); err != nil {
				return gitserver.Status{}, err
			}
		}
		held, err := gitserver.DecodeControllerGrant(saved)
		if err != nil {
			return gitserver.Status{}, err
		}
		soon, err := held.Expiry()
		if err != nil {
			return gitserver.Status{}, err
		}
		if live == nil || live.revoked || held.ID != live.id || held.Namespace != f.ns {
			return gitserver.Status{}, gitserver.Refused
		}
		status.Expiring = status.Expiring || soon
	}
	return status, nil
}

func (s fakeServer) Retire(ctx context.Context, generation, role string, id int64) error {
	f := s.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.serverError {
		return gitserver.Unavailable
	}
	live := f.grants[role+"/"+generation]
	if len(generation) != 64 || id <= 0 || role != "reader" && role != "writer" || live == nil || live.id != id || s.c.NamespaceID != f.ns {
		return gitserver.Refused
	}
	if !live.revoked {
		live.revoked = true
		f.writes++
	}
	return nil
}

func (s fakeServer) Repository(p gitserver.Project) gitserver.Repository {
	return fakeRepository{s, p}
}

type fakeRepository struct {
	fakeServer
	p gitserver.Project
}

func (r fakeRepository) verified() error {
	if r.f.serverError {
		return gitserver.Unavailable
	}
	if r.f.ns == 0 || r.c.NamespaceID != r.f.ns || !strings.HasPrefix(r.p.Path, r.f.name+"/") {
		return gitserver.Refused
	}
	return nil
}

func (r fakeRepository) Inspect(ctx context.Context) (gitserver.State, error) {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := r.verified(); err != nil {
		return gitserver.State{}, err
	}
	state := gitserver.State{NamespaceID: f.ns}
	if f.pending {
		state.Pending = 1
	}
	if f.project == nil {
		return state, nil
	}
	state.Project, state.Policy, state.Protected = f.project.id, f.project.protected, f.project.protected
	if rd := f.project.reader; rd != nil && !rd.revoked {
		state.ReaderID, state.ReaderExpires = rd.id, rd.expires
	}
	return state, nil
}

func (r fakeRepository) Create(ctx context.Context) error {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := r.verified(); err != nil {
		return err
	}
	if f.project != nil {
		return gitserver.Refused
	}
	f.pending = false
	f.project = &project{id: f.id(), protected: true}
	f.writes++
	return nil
}

func (r fakeRepository) Protect(ctx context.Context, namespace, id int64) error {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := r.verified(); err != nil {
		return err
	}
	if f.project == nil || namespace != f.ns || id != f.project.id {
		return gitserver.Refused
	}
	if !f.project.protected {
		f.project.protected = true
		f.writes++
	}
	return nil
}

func (r fakeRepository) ClosePending(ctx context.Context) error {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := r.verified(); err != nil {
		return err
	}
	if f.pending {
		f.pending = false
		f.writes++
	}
	return nil
}

func (r fakeRepository) IssueReader(ctx context.Context, id string, save func(map[string][]byte) error) error {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := r.verified(); err != nil {
		return err
	}
	if f.project == nil || !f.project.protected || f.project.reader != nil || fmt.Sprint(f.project.id) != id {
		return gitserver.Refused
	}
	f.pending = false
	rd := &reader{id: f.id(), expires: time.Now().UTC().AddDate(0, 0, 90).Truncate(time.Second)}
	rd.password = fmt.Sprint("reader-", rd.id)
	f.project.reader = rd
	f.writes++
	return save(gitserver.ReaderGrant{ID: rd.id, Username: r.p.ReaderName, Password: []byte(rd.password), Expires: rd.expires}.Encode())
}

func (r fakeRepository) CheckReader(ctx context.Context, parts map[string][]byte) error {
	f := r.f
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outage || f.serverError {
		return gitserver.Unavailable
	}
	grant, err := gitserver.DecodeReaderGrant(parts)
	if err != nil || f.project == nil || f.project.reader == nil {
		return gitserver.Refused
	}
	rd := f.project.reader
	if rd.revoked || grant.ID != rd.id || grant.Username != r.p.ReaderName || string(grant.Password) != rd.password || grant.Project != fmt.Sprint(f.project.id) {
		return gitserver.Refused
	}
	return nil
}
