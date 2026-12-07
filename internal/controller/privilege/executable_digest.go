package privilege

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"runtime"
	"sync"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativeexec"
)

func OperationExecutableDigest(needsRoot bool) (string, *diagnostics.Diagnostic) {
	if !needsRoot || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return "", nil
	}
	digest, err := runningExecutableSHA256()
	if err != nil {
		return "", &diagnostics.Diagnostic{
			Severity: "error", Code: "runtime.privilege",
			Message:     "the running executable's digest cannot be verified",
			Remediation: "run Bootwright on a controller with procfs available",
		}
	}
	return digest, nil
}

var runningExecutableSHA256 = sync.OnceValues(func() (string, error) {
	file, err := os.Open(nativeexec.SelfExecutable)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the running executable is not a regular file")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
})
