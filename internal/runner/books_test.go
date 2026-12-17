package runner

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/crmarques/bootwright/ansible"
)

const playbookRoot = "collections/ansible_collections/bootwright/core/playbooks/"

func mustBook(t *testing.T, path string) Book {
	t.Helper()
	book, err := BookFor(path)
	if err != nil {
		t.Fatal(err)
	}
	return book
}

func embeddedPlaybooks() []string {
	var out []string
	for name := range ansible.Assets() {
		if path, ok := strings.CutPrefix(name, playbookRoot); ok && strings.HasSuffix(path, ".yml") {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// The old rules were prefixes on the playbook path. They are the oracle that
// shows what the compiled table decides in their place.
func oldTimeout(path string) time.Duration {
	if strings.HasPrefix(path, "containercluster/") || strings.HasPrefix(path, "managedos/") || strings.HasPrefix(path, "storage/") {
		return 4 * time.Hour
	}
	return 20 * time.Minute
}

func oldInventory(path string) Inventory {
	if strings.HasPrefix(path, "containercluster/install_") {
		return ClusterNodes
	}
	return Plain
}

func oldScratch(path string) bool {
	for _, prefix := range []string{"managedos/install_", "substrate/libvirt_host_", "substrate/libvirt_machine_", "infrastructureservices/mirror_files_", "infrastructureservices/mirror_release_"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func packageRun(path string) bool {
	return strings.HasPrefix(path, "addons/") || path == "storage/retire.yml" || path == "storage/resource.yml"
}

func TestBooksMatchTheOldPrefixRules(t *testing.T) {
	playbooks := embeddedPlaybooks()
	if len(playbooks) < 100 {
		t.Fatal("embedded playbooks not found", len(playbooks))
	}
	for _, path := range playbooks {
		book, err := BookFor(path)
		if packageRun(path) {
			if err == nil || needsScratch(path) {
				t.Errorf("%s runs through Package but has a lifecycle Book", path)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s has no Book", path)
			continue
		}
		if book.Path != path || book.Timeout != oldTimeout(path) || book.Inventory != oldInventory(path) || needsScratch(path) != oldScratch(path) {
			t.Errorf("%s: table %+v scratch %v, old rules %v %v scratch %v", path, book, needsScratch(path), oldTimeout(path), oldInventory(path), oldScratch(path))
		}
	}
	for _, b := range books {
		if !slices.Contains(playbooks, b.path) {
			t.Errorf("Book %s names no embedded playbook", b.path)
		}
	}
	for _, path := range scratchBooks {
		if _, err := BookFor(path); err != nil {
			t.Errorf("scratch entry %s names no Book", path)
		}
	}
	if len(books) != len(bookIndex) || enrollBook.Path != "machine/enroll.yml" {
		t.Fatal("duplicate or missing table rows")
	}
}

// Proves: ARCHITECTURE-2, ARCHITECTURE-3
func TestUnknownBookIsRefused(t *testing.T) {
	if _, err := BookFor("managedos/install_applyy.yml"); err == nil {
		t.Fatal("unknown playbook accepted")
	}
	a := &Ansible{}
	if _, err := a.Local(t.Context(), Book{Path: "machine/power.yml"}, nil); err == nil || a.dir != "" {
		t.Fatal("Book without a timeout ran", err)
	}
}
