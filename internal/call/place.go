package call

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var callID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// room holds the folders of one call. While the command lives, it has the lock of `private`.
//
//	<Place.Private>/<id>/         request.json, launch.json, result.json, cgroup
//	<Place.Private>/<id>/secrets/ the values that the core gives
//	<Place.Private>/<id>/private/ what the module writes itself
//	<Place.Large>/<id>/           work, home, cache and tmp of the module
type room struct {
	id, private, large string
	lock               *os.File
}

func (p *Place) room() (*room, error) {
	r, err := p.locked()
	if err != nil {
		return nil, err
	}
	for _, folder := range []string{r.private + "/secrets", r.private + "/private", r.large + "/work", r.large + "/home", r.large + "/cache", r.large + "/tmp"} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return nil, errors.Join(err, r.remove())
		}
	}
	return r, nil
}

// Room gives two folders to work that is no call and needs no lock of the context, such as a fetch: one in memory for a
// login, and one on the disk for what comes from a server, because nobody watches how much that is. A command that begins
// meanwhile leaves them alone, and after a kill the next one removes them, as those of a call. It makes Large and the folder
// around it, and none above: that is a context, and somebody can delete it now.
func (p *Place) Room() (private, large string, remove func() error, err error) {
	r, err := p.locked()
	if err != nil {
		return "", "", nil, err
	}
	for _, folder := range []string{filepath.Dir(p.Large), p.Large, r.large} {
		if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			err = errors.Join(err, r.remove())
			_ = os.Remove(p.Private) // only when it is empty: for a context that is gone, no later command does it
			return "", "", nil, err
		}
	}
	return r.private, r.large, r.remove, nil
}

// locked makes the private folder of a room, with its lock.
func (p *Place) locked() (*room, error) {
	if err := os.MkdirAll(p.Private, 0o700); err != nil {
		return nil, err
	}
	var where unix.Statfs_t
	if err := unix.Statfs(p.Private, &where); err != nil {
		return nil, &fs.PathError{Op: "statfs", Path: p.Private, Err: err}
	}
	if where.Type != unix.TMPFS_MAGIC && where.Type != unix.RAMFS_MAGIC {
		return nil, fmt.Errorf("%s is not in memory, so it may hold no secret value", p.Private)
	}
	for range 100 {
		random := make([]byte, 8)
		rand.Read(random)
		id := hex.EncodeToString(random)
		r := &room{id: id, private: filepath.Join(p.Private, id), large: filepath.Join(p.Large, id)}
		if err := os.Mkdir(r.private, 0o700); err != nil {
			return nil, err
		}
		// Another command can clean up between the two steps and take the folder away.
		if r.lock = tryLock(r.private); r.lock != nil {
			return r, nil
		}
	}
	return nil, fmt.Errorf("no folder below %s can be locked", p.Private)
}

// tryLock gives nil when somebody else holds the folder, or when it is gone.
func tryLock(folder string) *os.File {
	f, err := os.Open(folder)
	if err != nil {
		return nil
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
		mine, err := f.Stat()
		if now, errNow := os.Stat(folder); err == nil && errNow == nil && os.SameFile(mine, now) {
			return f
		}
	}
	f.Close()
	return nil
}

func (r *room) remove() error {
	err := errors.Join(remove(r.large), remove(r.private))
	return errors.Join(err, r.lock.Close())
}

// remove takes a folder away with all that is in it. It does nothing while something is mounted there: that belongs to
// others, and would be emptied too.
func remove(folder string) error {
	real, err := filepath.EvalSymlinks(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	mounts, errMounts := os.ReadFile("/proc/self/mountinfo")
	if err := errors.Join(err, errMounts); err != nil {
		return err
	}
	for line := range strings.Lines(string(mounts)) {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		at := mountEscapes.Replace(fields[4])
		if at == real || strings.HasPrefix(at, real+"/") {
			return fmt.Errorf("a call that ended left something mounted at %s. Unmount it, then run the command again", at)
		}
	}
	return os.RemoveAll(folder)
}

// mountEscapes is how proc(5) writes these characters in the path of a mount.
var mountEscapes = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// CleanUp ends and removes what an earlier command left because it was killed (CALLS-18). It touches no call of a
// command that still lives. A command that makes calls does this first.
func (p *Place) CleanUp() error {
	var errs []error
	for _, base := range []string{p.Large, p.Private} {
		entries, err := os.ReadDir(base)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, entry := range entries {
			if callID.MatchString(entry.Name()) {
				errs = append(errs, p.cleanUp(entry.Name()))
			}
		}
	}
	return errors.Join(errs...)
}

func (p *Place) cleanUp(id string) error {
	r := &room{id: id, private: filepath.Join(p.Private, id), large: filepath.Join(p.Large, id)}
	if _, err := os.Lstat(r.private); errors.Is(err, fs.ErrNotExist) {
		// The controller has started again, or that command was killed while it cleaned up.
		if _, err := (&group{id: id}).end(killed); err != nil {
			return err
		}
		return remove(r.large)
	}
	if r.lock = tryLock(r.private); r.lock == nil {
		return nil
	}
	g := &group{id: id}
	if path, err := os.ReadFile(r.cgroupFile()); err == nil && filepath.Base(string(path)) == cgroupName(id) && strings.HasPrefix(string(path), cgroupRoot+"/") {
		g.cgroup = string(path)
	}
	if _, err := g.end(killed); err != nil {
		r.lock.Close()
		return err
	}
	return errors.Join(g.removeCgroup(), r.remove())
}

func (r *room) cgroupFile() string { return r.private + "/cgroup" }

// killed is how long a process may need to go away after SIGKILL.
const killed = 20 * time.Second
