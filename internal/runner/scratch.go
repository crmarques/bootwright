package runner

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/crmarques/bootwright/internal/nativefs"
	"golang.org/x/sys/unix"
)

var invalidScratch = errors.New("runner requires private executable staging")

// Only roles that use lifecycle_scratch need an executable directory.
// Keys and credentials stay in their separate memory-backed material files.
func needsScratch(book string) bool {
	return slices.Contains(scratchBooks, book)
}

var scratchBooks = []string{
	"infrastructureservices/mirror_files_apply.yml",
	"infrastructureservices/mirror_files_destroy.yml",
	"infrastructureservices/mirror_files_observe.yml",
	"infrastructureservices/mirror_release_apply.yml",
	"infrastructureservices/mirror_release_observe.yml",
	"managedos/firewall_apply.yml",
	"managedos/firewall_destroy.yml",
	"managedos/firewall_observe.yml",
	"managedos/install_apply.yml",
	"managedos/install_destroy.yml",
	"managedos/install_observe.yml",
	"substrate/libvirt_host_apply.yml",
	"substrate/libvirt_host_destroy.yml",
	"substrate/libvirt_host_observe.yml",
	"substrate/libvirt_machine_apply.yml",
	"substrate/libvirt_machine_control.yml",
	"substrate/libvirt_machine_destroy.yml",
	"substrate/libvirt_machine_observe.yml",
	"substrate/libvirt_machine_root_reset.yml",
}

func prepareScratch(parent string, owner nativefs.Ownership, vars any) (map[string]any, func() error, error) {
	fields, ok := vars.(map[string]any)
	info, err := owner.Walk(parent)
	if !ok || fields == nil || err != nil || !info.IsDir() {
		return nil, nil, invalidScratch
	}
	for _, item := range []struct {
		name string
		mode os.FileMode
	}{{"bootwright-staging", 0711}, {"runs", 0700}} {
		parent = filepath.Join(parent, item.name)
		if err := os.Mkdir(parent, item.mode); err != nil && !os.IsExist(err) {
			return nil, nil, err
		}
		info, err = owner.Walk(parent)
		if err != nil || !info.IsDir() || item.name == "runs" && info.Mode().Perm() != 0700 {
			return nil, nil, invalidScratch
		}
	}
	var mount unix.Statfs_t
	if unix.Statfs(parent, &mount) != nil || mount.Flags&unix.ST_NOEXEC != 0 {
		return nil, nil, invalidScratch
	}
	root, err := os.MkdirTemp(parent, fmt.Sprintf("bootwright-scratch-%d-", os.Getpid()))
	if err != nil {
		return nil, nil, err
	}
	out := maps.Clone(fields)
	out["bootwright_run_scratch"] = root
	return out, func() error { return os.RemoveAll(root) }, nil
}
