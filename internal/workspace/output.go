package workspace

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/nativefs"
)

const maxAttempts = 999999

var ErrNoOutput = errors.New("no retained output")

// outputDir names one step's retained outputs in an operation's log area
// (OUTPUT-34). A step id holds slashes, so it is escaped to one component.
func (c Context) outputDir(operation, step string) (string, error) {
	if !operationID.MatchString(operation) || step == "" {
		return "", errors.New("invalid operation or step")
	}
	name := url.PathEscape(step)
	if len(name) > 200 || name == "." || name == ".." {
		name = fmt.Sprintf("sha256-%x", sha256.Sum256([]byte(step)))
	}
	return filepath.Join("operations", operation, name), nil
}

// OpenOutput creates the next attempt's output file of a step, readable only
// by its owner, and returns it with its path in the context.
func (c Context) OpenOutput(operation, step string) (*os.File, string, error) {
	rel, err := c.outputDir(operation, step)
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(c.dir, rel)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, "", err
	}
	parent, err := nativefs.OpenNoFollow(dir, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil, "", err
	}
	defer parent.Close()
	for n := 1; n <= maxAttempts; n++ {
		name := fmt.Sprintf("attempt-%06d.output", n)
		fd, err := nativefs.OpenBeneath(int(parent.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_APPEND|unix.O_NOCTTY, 0600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return os.NewFile(uintptr(fd), name), filepath.Join(rel, name), nil
	}
	return nil, "", errors.New("too many output attempts")
}

// Attempts lists the attempt numbers of a step's retained outputs in order.
func (c Context) Attempts(operation, step string) ([]int, error) {
	rel, err := c.outputDir(operation, step)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(c.dir, rel))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var attempts []int
	for _, entry := range entries {
		digits, ok := strings.CutPrefix(entry.Name(), "attempt-")
		digits, done := strings.CutSuffix(digits, ".output")
		n, err := strconv.Atoi(digits)
		if ok && done && err == nil && len(digits) == 6 && n > 0 {
			attempts = append(attempts, n)
		}
	}
	slices.Sort(attempts)
	return attempts, nil
}

// ReadOutput opens one attempt's retained output for reading.
func (c Context) ReadOutput(operation, step string, attempt int) (*os.File, string, error) {
	rel, err := c.outputDir(operation, step)
	if err != nil {
		return nil, "", err
	}
	if attempt < 1 || attempt > maxAttempts {
		return nil, "", ErrNoOutput
	}
	rel = filepath.Join(rel, fmt.Sprintf("attempt-%06d.output", attempt))
	file, err := nativefs.OpenPrivate(filepath.Join(c.dir, rel), false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrNoOutput
	}
	return file, rel, err
}

// OutputPath is the host path of a retained output named by its record.
func (c Context) OutputPath(rel string) string { return filepath.Join(c.dir, rel) }
