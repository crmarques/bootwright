package runner

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/nativeexec"
)

var offlineFailed = errors.New("offline tool command failed")

// Offline runs a verified vendor client for a question it answers from its
// own content: no network, cluster, credential or caller environment. The
// output is bounded and never forwarded as a diagnostic.
func Offline(ctx context.Context, binary string, args ...string) ([]byte, error) {
	binary, err := nativeexec.Qualify(binary)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "bootwright-offline-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := nativeexec.Refusing(1 << 20)
	ended := nativeexec.Run(ctx, nativeexec.Command{
		Path: binary, Args: args, Dir: dir, Stdout: out,
		Env:         []string{"LC_ALL=C", "HOME=" + dir, "XDG_CACHE_HOME=" + dir, "TMPDIR=" + dir, "PATH=/nonexistent", "KUBECONFIG=/dev/null"},
		ParentDeath: syscall.SIGKILL,
	})
	if !ended.Succeeded() {
		return nil, offlineFailed
	}
	return out.Bytes(), nil
}
