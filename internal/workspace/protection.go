package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// The write barrier survives a recovery restore. Acknowledged closures
// remain auditable and no ordinary publication can create a barrier.
var barrierID = regexp.MustCompile("^[a-f0-9]{64}$")

func (s Store) protectionPath(owner, repo string) (string, error) {
	if !ownerID.MatchString(owner) || !validName.MatchString(repo) {
		return "", Diverged
	}
	return filepath.Join(s.Root, "protection", owner, repo), nil
}

func (s Store) ProtectionBarrier(owner, repo string) (string, time.Time, error) {
	path, err := s.protectionPath(owner, repo)
	if err != nil {
		return "", time.Time{}, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", time.Time{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 64 {
		return "", time.Time{}, Diverged
	}
	data, err := os.ReadFile(path)
	if err != nil || !barrierID.Match(data) {
		return "", time.Time{}, Diverged
	}
	return string(data), info.ModTime(), nil
}

// ArmProtection runs while holding the context publication lock. Persist
// the review digest before any attempt, including a lost server response.
func (s Store) ArmProtection(owner, repo, previous, next string) error {
	current, _, err := s.ProtectionBarrier(owner, repo)
	if err != nil || current != previous || next == current || !barrierID.MatchString(next) {
		return Diverged
	}
	path, err := s.protectionPath(owner, repo)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err = syncDir(s.Root); err != nil {
		return err
	}
	if err = syncDir(filepath.Join(s.Root, "protection")); err != nil {
		return err
	}
	return writeFile(path, []byte(next))
}
