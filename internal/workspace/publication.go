package workspace

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
	"github.com/crmarques/bootwright/internal/workspace/gitexec"
)

var (
	RemoteUnavailable = gitserver.Unavailable
	Diverged          = diagnostics.ErrGitDiverged
)

// HTTPSRemote is constructed for a single project. It never consults
// configured remotes or stores credentials in the repository.
type HTTPSRemote struct {
	URL, Branch        string
	User, Password, CA []byte
}

func (r HTTPSRemote) config() ([]byte, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(r.URL, "%?#\r\n\\") || !strings.HasSuffix(u.Path, ".git") || len(r.User) == 0 || len(r.Password) == 0 || bytes.ContainsAny(r.User, ":\n\r\x00") || bytes.ContainsAny(r.Password, "\r\n\x00") {
		return nil, RemoteUnavailable
	}
	if len(r.CA) > 0 && !x509.NewCertPool().AppendCertsFromPEM(r.CA) {
		return nil, RemoteUnavailable
	}
	value := base64.StdEncoding.EncodeToString(bytes.Join([][]byte{r.User, r.Password}, []byte(":")))
	return []byte("[http]\n\textraHeader = Authorization: Basic " + value + "\n\tsslVerify = true\n\tfollowRedirects = false\n"), nil
}

type gitResponse []byte

func (r *gitResponse) Write(data []byte) (int, error) {
	if len(*r)+len(data) > 65536 {
		return 0, RemoteUnavailable
	}
	*r = append(*r, data...)
	return len(data), nil
}

func (c Context) transfer(ctx context.Context, r HTTPSRemote, action ...string) (string, error) {
	config, err := r.config()
	if err != nil {
		return "", err
	}
	if _, err = c.git(ctx, nil, "check-ref-format", "refs/heads/"+r.Branch); err != nil {
		return "", RemoteUnavailable
	}
	home, err := os.MkdirTemp("/dev/shm", "bootwright-git-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(home)
	file := filepath.Join(home, "auth")
	if err = os.WriteFile(file, config, 0600); err != nil {
		return "", err
	}
	ca := ""
	if len(r.CA) > 0 {
		ca = filepath.Join(home, "ca.pem")
		if err = os.WriteFile(ca, r.CA, 0600); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := transferCommand(ctx, c.repository, home, file, ca, action)
	var response gitResponse
	cmd.Stdout = &response
	if cmd.Run() != nil {
		return "", RemoteUnavailable
	}
	return string(response), nil
}

func transferCommand(ctx context.Context, dir, home, config, ca string, action []string) *exec.Cmd {
	lead, env := gitexec.Hardened(home, config)
	remote := []string{"-c", "credential.helper=", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "http.followRedirects=false", "-c", "http.sslVerify=true", "-c", "http.proxy="}
	cmd := exec.CommandContext(ctx, gitexec.Path, slices.Concat(lead, remote, action)...)
	cmd.Dir = dir
	cmd.Env = append(env, "GIT_ALLOW_PROTOCOL=https", "GIT_LFS_SKIP_SMUDGE=1")
	if ca != "" {
		cmd.Env = append(cmd.Env, "GIT_SSL_CAINFO="+ca)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second
	return nativeexec.Marked(ctx, cmd)
}

func (c Context) RemoteHead(ctx context.Context, r HTTPSRemote) (string, error) {
	ref := "refs/heads/" + r.Branch
	result, err := c.transfer(ctx, r, "ls-remote", "--refs", "--heads", "--", r.URL, ref)
	if err != nil || result == "" {
		return "", err
	}
	id, suffix, ok := strings.Cut(result, "\t")
	if !ok || suffix != ref+"\n" || !commitID.MatchString(id) {
		return "", RemoteUnavailable
	}
	return id, nil
}

// A lease alone would permit replacing history. Require a locally proved
// fast-forward as well, including the last observed server revision.
func (c Context) FastForward(ctx context.Context, base, target string) error {
	if !commitID.MatchString(target) {
		return Diverged
	}
	if typ, err := c.oid(ctx, nil, "cat-file", "-t", target); err != nil || typ != "commit" {
		return Diverged
	}
	if base == "" {
		return nil
	}
	if !commitID.MatchString(base) {
		return Diverged
	}
	if _, err := c.git(ctx, nil, "merge-base", "--is-ancestor", base, target); err != nil {
		return Diverged
	}
	return nil
}

func (c Context) Publish(ctx context.Context, r HTTPSRemote, base, target string) error {
	if err := c.FastForward(ctx, base, target); err != nil {
		return err
	}
	return c.pushLease(ctx, r, r, base, target, true)
}

// ReplaceBranch is only for an independently authorized, single-use
// lease. The ordinary publishing path always requires ancestry.
func (c Context) ReplaceBranch(ctx context.Context, writer, reader HTTPSRemote, base, target string) error {
	head, err := c.Head(ctx)
	if err != nil || head != target || !commitID.MatchString(base) || base == target {
		return Diverged
	}
	return c.pushLease(ctx, writer, reader, base, target, true)
}

// Stage publishes a content-addressed, create-only ref. Its acceptance
// never advances the watched branch or consumes the local proposal.
func (c Context) Stage(ctx context.Context, writer, reader HTTPSRemote, target string) error {
	if !commitID.MatchString(target) || writer.Branch == "" || writer.Branch != reader.Branch || writer.Branch == StagingBranch(target) {
		return Diverged
	}
	writer.Branch, reader.Branch = StagingBranch(target), StagingBranch(target)
	return c.pushLease(ctx, writer, reader, "", target, false)
}
func StagingBranch(target string) string { return api.StagingPrefix + target }

func (c Context) pushLease(ctx context.Context, r, reader HTTPSRemote, base, target string, advance bool) error {
	finish := func() error {
		if !advance {
			return nil
		}
		return c.finishPublication(ctx, target)
	}
	if r.URL != reader.URL || r.Branch != reader.Branch || !bytes.Equal(r.CA, reader.CA) {
		return Diverged
	}
	if _, err := c.PublicationBase(ctx, target); err != nil {
		return Diverged
	}
	// Check the exact revision before contacting the server, including a
	// recovered branch or a commit produced outside the normal update path.
	if _, err := c.Files(ctx, target); err != nil {
		return err
	}
	head, err := c.RemoteHead(ctx, reader)
	if err != nil {
		return err
	}
	if head == target {
		return finish()
	}
	if head != base {
		return Diverged
	}
	ref := "refs/heads/" + r.Branch
	_, err = c.transfer(ctx, r, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+base, "--", r.URL, target+":"+ref)
	// Even a transport error can mean the receive succeeded. Never send a
	// second push until a fresh observation has established the exact ref.
	now, checkErr := c.RemoteHead(ctx, reader)
	if checkErr != nil {
		return checkErr
	}
	if now == target {
		return finish()
	}
	if now != base {
		return Diverged
	}
	if err != nil {
		return err
	}
	return errors.New("apply.step-failed: publication not confirmed")
}

// VerifyWriter exercises the authenticated receive-pack endpoint without
// uploading content or changing the branch.
func (c Context) VerifyWriter(ctx context.Context, r HTTPSRemote, target string) error {
	if head, err := c.RemoteHead(ctx, r); err != nil || head != target || !commitID.MatchString(target) {
		return Diverged
	}
	ref := "refs/heads/" + r.Branch
	_, err := c.transfer(ctx, r, "push", "--dry-run", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+target, "--", r.URL, target+":"+ref)
	return err
}
