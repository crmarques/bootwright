//go:build linux && amd64

package contextfs

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/crmarques/bootwright/internal/workspace/contexts"
)

// getInodeGeneration is FS_IOC_GETVERSION, _IOR('v', 1, long) in
// linux/fs.h, which golang.org/x/sys/unix does not name.
const getInodeGeneration = 0x80087601

// directoryBirth is what tells a context directory from a later one a
// filesystem gave the same freed inode: its birth time, or its inode
// generation where the filesystem reports no birth time.
type directoryBirth struct {
	born       bool
	seconds    int64
	nanos      uint32
	generation uint32
}

// incarnation names the context directory the registry holds, which a
// recreated context of the same name never shares; a directory that reports
// neither a birth time nor a generation refuses rather than name only an
// inode a filesystem reuses.
func incarnation(record contexts.Record, dir *directory) (string, error) {
	if record.DirectoryInode == 0 {
		return "", nil
	}
	if !recordedDirectory(dir, record.DirectoryInode, record.DirectoryBirth) {
		return "", state("context directory was replaced")
	}
	return formatDirectoryIdentity(record.DirectoryDevice, record.DirectoryInode, record.DirectoryBirth), nil
}

func directoryBirthOf(dir *directory) (string, error) {
	birth, err := birthOf(int(dir.File.Fd()))
	if err != nil {
		return "", err
	}
	return birth.identity(), nil
}

// newDirectoryBirth removes an empty directory this operation just created
// when its birth cannot be read, so a retry can create and attribute it.
func (s *Store) newDirectoryBirth(ctx context.Context, dir *directory) (string, error) {
	birth, err := directoryBirthOf(dir)
	if err == nil {
		return birth, nil
	}
	if cleanup := unlinkVerified(dir.Parent, dir.Name, dir.Identity, true); cleanup != nil {
		return "", errors.Join(err, cleanup)
	}
	return "", errors.Join(err, s.syncDirectory(ctx, dir.Parent))
}

func recordedDirectory(dir *directory, inode uint64, birth string) bool {
	if !dir.Recorded(inode) || birth == "" {
		return false
	}
	fd := int(dir.File.Fd())
	if birth[0] == 'b' {
		observed, ok := directoryBirthTime(fd)
		return ok && observed.identity() == birth
	}
	observed, err := directoryGeneration(fd)
	return err == nil && observed.identity() == birth
}

func birthOf(fd int) (directoryBirth, error) {
	if birth, ok := directoryBirthTime(fd); ok {
		return birth, nil
	}
	return directoryGeneration(fd)
}

func directoryBirthTime(fd int) (directoryBirth, bool) {
	var stat unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stat); err == nil && stat.Mask&unix.STATX_BTIME != 0 {
		return directoryBirth{born: true, seconds: stat.Btime.Sec, nanos: stat.Btime.Nsec}, true
	}
	return directoryBirth{}, false
}

func directoryGeneration(fd int) (directoryBirth, error) {
	generation, err := unix.IoctlGetInt(fd, getInodeGeneration)
	if err != nil {
		return directoryBirth{}, state("the context directory's filesystem reports neither a birth time nor an inode generation, so a context recreated under the same name cannot be told apart from it")
	}
	return directoryBirth{generation: uint32(generation)}, nil
}

func (birth directoryBirth) identity() string {
	if birth.born {
		return "b" + strconv.FormatInt(birth.seconds, 10) + "." + fmt.Sprintf("%09d", birth.nanos)
	}
	return "g" + strconv.FormatUint(uint64(birth.generation), 10)
}

func formatDirectoryIdentity(device, inode uint64, birth string) string {
	return strconv.FormatUint(device, 10) + ":" + strconv.FormatUint(inode, 10) + ":" + birth
}
