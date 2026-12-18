package runner

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

type ReleaseAccess struct {
	Pull, CA       []byte
	Proxy, NoProxy string
}

// ExtractFIPS streams only the vendor output to the catalog. Keep registry
// material on tmpfs and suppress untrusted subprocess diagnostics.
func ExtractFIPS(ctx context.Context, oc, image string, access ReleaseAccess, out io.Writer) error {
	material := map[string][]byte{"registry.json": access.Pull}
	if len(access.CA) > 0 {
		bundle, err := releaseRoots(access.CA)
		if err != nil {
			return err
		}
		material["ca.crt"] = bundle
	}
	files, release, err := Lend(material)
	if err != nil {
		return err
	}
	defer release()
	dir, err := os.MkdirTemp("", "bootwright-extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	args := []string{"adm", "release", "extract", "--registry-config", files["registry.json"], "--command=openshift-install-fips", "--to", dir}
	if ca := files["ca.crt"]; ca != "" {
		args = append(args, "--certificate-authority", ca)
	}
	cmd := exec.CommandContext(ctx, oc, append(args, image)...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "KUBECONFIG=/dev/null", "LC_ALL=C"}
	if ca := files["ca.crt"]; ca != "" {
		// Token and blob clients may use Go's default TLS transport.
		cmd.Env = append(cmd.Env, "SSL_CERT_FILE="+ca)
	}
	if access.Proxy != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+access.Proxy, "NO_PROXY="+access.NoProxy)
	}
	var stderr releaseStderr
	cmd.Stderr = &stderr
	if err := nativeexec.Marked(ctx, cmd).Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("oc adm release extract timed out: %w", ctx.Err())
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return errors.New("unable to start the verified oc client, check executable permissions and controller libraries")
		}
		return fmt.Errorf("oc adm release extract (%s): %s", exit.ProcessState, stderr.reason())
	}
	path := filepath.Join(dir, "openshift-install-fips")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return errors.New("oc did not produce the FIPS executable")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(out, f)
	return err
}

// oc replaces its registry roots when given --certificate-authority.
// Supply both sets, matching the additive trust used for HTTPS downloads.
// Only read system-managed PEM bundles, never the caller's environment.
func releaseRoots(extra []byte) ([]byte, error) {
	if !x509.NewCertPool().AppendCertsFromPEM(extra) {
		return nil, errors.New("invalid proxy CA bundle")
	}
	for _, path := range []string{
		"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
		"/etc/pki/tls/certs/ca-bundle.crt",
		"/etc/ssl/certs/ca-certificates.crt",
	} {
		roots, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !x509.NewCertPool().AppendCertsFromPEM(roots) {
			break
		}
		return append(append(roots, '\n'), extra...), nil
	}
	return nil, errors.New("cannot load controller TLS roots, check the system CA bundle")
}

// Registry errors can contain signed URLs, tokens or server-controlled
// text. Inspect only a bounded tail and return fixed descriptions.
type releaseStderr []byte

func (s *releaseStderr) Write(p []byte) (int, error) {
	const limit = 16 << 10
	n := len(p)
	if n >= limit {
		*s = append((*s)[:0], p[n-limit:]...)
	} else {
		if drop := len(*s) + n - limit; drop > 0 {
			*s = (*s)[drop:]
		}
		*s = append(*s, p...)
	}
	return n, nil
}

func (s releaseStderr) reason() string {
	msg := strings.ToLower(string(s))
	has := func(fragment string) bool { return strings.Contains(msg, fragment) }
	switch {
	case has("x509:"), has("tls: failed to verify"), has("certificate signed by unknown authority"):
		return "TLS certificate verification failed. Check controller trust, the proxy CA bundle and registry certificates."
	case has("no such host"), has("temporary failure in name resolution"):
		return "DNS lookup failed. Check registry and proxy name resolution."
	case has("proxyconnect"), has("proxy authentication required"), has("407 proxy"):
		return "proxy connection failed. Check the egress profile and proxy access to the registry."
	case has("unauthorized"), has("authentication required"), has("no basic auth credentials"),
		has("access denied"), has("denied:"), has("forbidden"), has("401 "), has("403 "):
		return "registry access denied. Check the declared pull secret and access to the release and installer images."
	case has("manifest unknown"), has("name unknown"), has("manifest not found"), has("digest mismatch"):
		return "release content unavailable or inconsistent. Verify the approved image digest and registry access."
	case has("containing the desired command is not available"), has("does not exist in targets"), has("is not available for"):
		return "the release does not provide the requested FIPS installer. Check the approved version and architecture."
	case has("no space left"), has("disk quota exceeded"):
		return "insufficient space. Check temporary storage and controller quotas."
	case has("timeout"), has("deadline exceeded"), has("timed out"):
		return "request timed out. Check the proxy and access to registry and blob endpoints."
	case has("connection refused"), has("connection reset"), has("network is unreachable"):
		return "connection failed. Check registry and proxy connectivity."
	default:
		return "check registry access, the pull secret and the approved release digest."
	}
}
