//go:build linux && amd64

package kernel

import (
	"os"
	"strings"
	"sync"
	"syscall"
)

func OpenHolder(dir *Directory, name string, maximum int64) (*os.File, bool) {
	file, err := OpenRelative(dir, name, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, false
	}
	stat, err := StatHandle(file)
	if err != nil || !Private(stat, syscall.S_IFREG, dir.Identity.Uid, dir.Identity.Gid) || stat.Size > maximum {
		file.Close()
		return nil, false
	}
	return file, true
}

func HolderNames(dir *Directory, maximum int, suffix string) []string {
	file, err := OpenWithin(dir, ".", syscall.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	names, _ := file.Readdirnames(maximum)
	kept := names[:0]
	for _, name := range names {
		if strings.HasSuffix(name, suffix) {
			kept = append(kept, name)
		}
	}
	return kept
}

func SweepHolders(dir *Directory, maximum int, suffix string, size int64) {
	for _, name := range HolderNames(dir, maximum, suffix) {
		file, ok := OpenHolder(dir, name, size)
		if !ok {
			continue
		}
		if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			_ = syscall.Unlinkat(int(dir.File.Fd()), name)
		}
		file.Close()
	}
}

func PublishHolder(dir *Directory, stage, final string, data []byte) (func(), bool) {
	file, err := OpenRelative(dir, stage, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, false
	}
	written := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	if written {
		_, err = file.Write(data)
		written = err == nil
	}
	if written {
		written = syscall.Renameat(int(dir.File.Fd()), stage, int(dir.File.Fd()), final) == nil
	}
	if !written {
		_ = syscall.Unlinkat(int(dir.File.Fd()), stage)
		file.Close()
		return nil, false
	}
	return sync.OnceFunc(func() {
		_ = syscall.Unlinkat(int(dir.File.Fd()), final)
		file.Close()
	}), true
}
