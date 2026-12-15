package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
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
		material["ca.crt"] = access.CA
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
	if access.Proxy != "" {
		cmd.Env = append(cmd.Env, "HTTPS_PROXY="+access.Proxy, "NO_PROXY="+access.NoProxy)
	}
	if cmd.Run() != nil {
		return errors.New("oc adm release extract failed, check registry access and the release digest")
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
