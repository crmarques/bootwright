package handover

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/store/git"
)

// Repository is a platform repository on its server.
type Repository struct {
	Name, URL, Branch string
	Access            any    // `spec.access`; nil for the repository of an engine
	Trust             []byte // the authority of the server as PEM; empty: those of the system
	Read, Write       Login
	Folder            string // for its private copy; empty: beside the logins, which is in memory

	// The proxy of the controller, and the authority of one that opens TLS as PEM. A server that an add-on of this
	// platform runs is reached without them (NETWORKS-44).
	Proxy     call.Proxy
	Authority []byte
	ours      bool
}

// Login is a user, and the private file that holds only the password. The user for a token is `git` (GIT-85).
type Login struct{ User, File string }

// New gives the address of a GitRepository.
func New(model *input.Model, repository *input.Object) *Repository {
	server := model.Object("GitServer", repository.Text("spec.serverRef"))
	return &Repository{Name: repository.Name, ours: server.Get("spec.managed") != false, Branch: repository.Text("spec.branch"), Access: repository.Get("spec.access"),
		URL: strings.TrimSuffix(server.Text("spec.url"), "/") + "/" + repository.Text("spec.project") + ".git"}
}

// Look reads the branch with the read login. When it does not exist, commit is empty, and files holds nothing. copies and
// keep are those of Push, and may be nil.
func (r *Repository) Look(ctx context.Context, copies *git.Repo, keep func(commit string, from *git.Repo)) (commit string, files fs.FS, err error) {
	err = r.open(ctx, func(w *work) (err error) {
		if err = w.borrow(copies); err == nil {
			commit, files, err = w.look(ctx)
		}
		if err == nil && commit != "" && keep != nil {
			keep(commit, w.repo)
		}
		return err
	})
	return commit, files, err
}

// work is a private folder with a copy of the repository.
type work struct {
	*Repository
	folder string
	repo   *git.Repo
}

func (r *Repository) open(ctx context.Context, do func(*work) error) error {
	// Beside the logins, so that it goes with them, also after the command was killed (CALLS-18).
	folder, err := os.MkdirTemp(cmp.Or(r.Folder, filepath.Dir(r.Read.File)), "copy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)
	w := &work{Repository: r, folder: folder}
	trust, err := r.trust()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, "ca.crt"), trust, 0o600); err != nil {
		return err
	}
	if w.repo, err = git.InitKept(ctx, filepath.Join(folder, "repository"), "sha1"); err != nil {
		return err
	}
	return do(w)
}

// systemTrust is where the system keeps its authorities.
const systemTrust = "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem"

// Way gives the address of the proxy on the way to the server, without its password, or nothing for the direct way.
func (r *Repository) Way() string {
	to, err := url.Parse(r.URL)
	if err != nil || r.ours {
		return ""
	}
	way, err := r.Proxy.For(to)
	if err != nil || way == nil {
		return ""
	}
	shown := *way
	if shown.User != nil {
		shown.User = url.User(shown.User.Username()) // Git asks for the password
	}
	return shown.String()
}

// trust gives the authorities for the server, with that of the proxy (TRUST-58).
func (r *Repository) trust() ([]byte, error) {
	if r.ours || len(r.Authority) == 0 {
		return r.Trust, nil
	}
	trust, err := r.Trust, error(nil)
	if len(trust) == 0 {
		trust, err = os.ReadFile(systemTrust)
	}
	return slices.Concat(trust, []byte("\n"), r.Authority), err
}

// borrow lets Git take the commits from here that the copies have already, so that only new ones are loaded.
func (w *work) borrow(copies *git.Repo) error {
	if copies == nil {
		return nil
	}
	return os.WriteFile(filepath.Join(w.repo.Path(), "objects/info/alternates"), []byte(filepath.Join(copies.Path(), "objects")+"\n"), 0o600)
}

const seen = "refs/bootwright/seen"

func (w *work) look(ctx context.Context) (string, fs.FS, error) {
	tip, err := w.tip(ctx)
	if err != nil {
		return "", nil, err
	}
	if tip == "" {
		return "", embed.FS{}, nil
	}
	commit, err := w.fetch(ctx)
	if err != nil {
		return "", nil, err
	}
	files, err := w.repo.Read(ctx, commit)
	return commit, files, err
}

// tip asks the server where the branch is. Without the branch it is empty.
func (w *work) tip(ctx context.Context) (string, error) {
	branch := "refs/heads/" + w.Branch
	list, err := w.git(ctx, w.Read, nil, "ls-remote", w.URL, branch)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(list) { // a longer name can end like this one
		if commit, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t"); name == branch {
			return commit, nil
		}
	}
	return "", nil
}

// fetch loads the branch with its history.
func (w *work) fetch(ctx context.Context) (commit string, err error) {
	if _, err := w.git(ctx, w.Read, nil, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", w.URL, "+refs/heads/"+w.Branch+":"+seen); err != nil {
		return "", err
	}
	return w.git(ctx, Login{}, nil, "rev-parse", "--verify", seen+"^{commit}")
}

// Fetch reads the branch for the copy of the controller, with the read login (COPIES-1). keep gets the commit, and a
// private repository with it. That one borrows from kept, which may be nil, so only what is new gets loaded. Both hold no
// lock while the server answers. Nothing is loaded for the known commit, and none exists without a branch: then the
// repository is nil.
func (r *Repository) Fetch(ctx context.Context, kept *git.Repo, known string, keep func(commit string, from *git.Repo) error) error {
	return r.open(ctx, func(w *work) error {
		commit, err := w.tip(ctx)
		if err != nil {
			return err
		}
		if commit == "" || commit == known {
			return keep(commit, nil)
		}
		if err = w.borrow(kept); err == nil {
			commit, err = w.fetch(ctx)
		}
		if err != nil {
			return err
		}
		return keep(commit, w.repo)
	})
}

// helper is what Git asks for a login. The password goes from the private file to Git by a pipe. No argument and no
// environment ever has it (GIT-96).
const helper = `!f() { test "$1" = get && printf 'username=%s\npassword=%s\n' "$LOGIN_USER" "$(cat "$LOGIN_FILE")"; }; f`

// git runs one command in the copy, without any configuration of this host, and gives its answer.
func (w *work) git(ctx context.Context, login Login, in io.Reader, args ...string) (string, error) {
	lead := []string{"-c", "core.hooksPath=/dev/null", "-c", "gc.auto=0", "-c", "credential.helper=", "-c", "credential.helper=" + helper,
		"-c", "http.followRedirects=false", "-c", "http.sslVerify=true", "-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=120"}
	if len(w.Trust) > 0 || !w.ours && len(w.Authority) > 0 {
		lead = append(lead, "-c", "http.sslCAInfo="+filepath.Join(w.folder, "ca.crt"))
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(lead, args...)...)
	var out, complaint bytes.Buffer
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = w.repo.Path(), in, &out, &complaint
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + w.folder, "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=/bin/false", "GIT_ALLOW_PROTOCOL=https", "LOGIN_USER=" + login.User, "LOGIN_FILE=" + login.File}
	if !w.ours {
		cmd.Env = append(cmd.Env, "http_proxy="+w.Proxy.HTTP, "https_proxy="+w.Proxy.HTTPS, "no_proxy="+w.Proxy.Exceptions)
	}
	// Its own process group: Ctrl-C ends Bootwright, which then ends Git with its helpers.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if _, ended := errors.AsType[*exec.ExitError](err); ended {
		e := fail.New("git.refused", "`git %s` for %s did not end well.", args[0], w.URL)
		e.Object, e.Detail = "GitRepository/"+w.Name, strings.Split(strings.TrimSpace(complaint.String()), "\n")
		return "", e
	}
	return strings.TrimSuffix(out.String(), "\n"), err
}

func (r *Repository) host() string {
	address, err := url.Parse(r.URL)
	if err != nil {
		return "localhost"
	}
	return address.Hostname()
}

// Input gives the entry of `repositories` in a call of the engine. Without a login it is for a pure operation.
func (r *Repository) Input(engine bool) map[string]any {
	entry := map[string]any{"name": r.Name, "url": r.URL, "branch": r.Branch, "engine": engine}
	if r.Access != nil {
		entry["access"] = r.Access
	}
	if len(r.Trust) > 0 {
		entry["trustBundle"] = string(r.Trust)
	}
	if r.Read.File != "" {
		entry["login"] = map[string]any{"username": r.Read.User, "password": r.Read.File}
	}
	return entry
}
