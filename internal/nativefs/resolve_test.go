package nativefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

const ownedLink = fs.ModeSymlink | 0o777

type linkedTree struct {
	entries map[string]ownedEntry
	links   map[string]string
}

func (l linkedTree) rule(top string) Ownership {
	return Ownership{Owners: RootOwner, Top: top, Lstat: l.lstat, Readlink: l.readlink}
}

func (l linkedTree) lstat(path string) (fs.FileInfo, error) {
	if found, ok := l.entries[path]; ok {
		return found, nil
	}
	if _, ok := l.links[path]; ok {
		return ownedEntry{ownedLink, 0}, nil
	}
	return nil, fs.ErrNotExist
}

func (l linkedTree) readlink(path string) (string, error) {
	if target, ok := l.links[path]; ok {
		return target, nil
	}
	return "", fs.ErrInvalid
}

func fedoraTree() linkedTree {
	return linkedTree{
		entries: map[string]ownedEntry{
			"/": {ownedDirectory, 0}, "/usr": {ownedDirectory, 0}, "/usr/bin": {ownedDirectory, 0},
			"/usr/libexec": {ownedDirectory, 0}, "/usr/bin/python3.14": {0o755, 0}, "/etc": {ownedDirectory, 0},
			"/etc/alternatives": {ownedDirectory, 0}, "/opt": {ownedDirectory, 0},
		},
		links: map[string]string{
			"/bin": "usr/bin", "/usr/bin/python3": "python3.14", "/usr/bin/python": "/etc/alternatives/python",
			"/etc/alternatives/python": "../../usr/libexec/../bin/python3",
		},
	}
}

func TestResolveOwnedFollowsRelativeAndAbsoluteLinks(t *testing.T) {
	tree := fedoraTree()
	for _, path := range []string{"/bin/python", "/bin/python3", "/usr/bin/python", "/opt/../bin/./python3.14", "/bin/../bin/python3"} {
		resolved, leaf, err := tree.rule("").ResolveOwned(path)
		if err != nil || resolved != "/usr/bin/python3.14" || leaf == nil || !leaf.Mode().IsRegular() {
			t.Errorf("ResolveOwned(%q) = %q, %v, %v", path, resolved, leaf, err)
		}
	}
	if resolved, leaf, err := tree.rule("").ResolveOwned("/bin/"); err != nil || resolved != "/usr/bin" || !leaf.IsDir() {
		t.Errorf("ResolveOwned(/bin/) = %q, %v, %v", resolved, leaf, err)
	}
}

func TestResolveOwnedRefusesAForeignLinkInADirectoryComponent(t *testing.T) {
	tree := fedoraTree()
	tree.entries["/bin"] = ownedEntry{ownedLink, 1000}
	tree.links["/bin"] = "usr/bin"
	_, _, err := tree.rule("").ResolveOwned("/bin/python3.14")
	var fault *OwnershipFault
	if !errors.As(err, &fault) || fault.Path != "/bin" || fault.UID != 1000 || fault.Verdict != ForeignOwner {
		t.Fatalf("ResolveOwned through a foreign link = %#v", err)
	}
	tree = fedoraTree()
	tree.entries["/etc/alternatives/python"] = ownedEntry{ownedLink, 1000}
	if _, _, err := tree.rule("").ResolveOwned("/usr/bin/python"); !errors.As(err, &fault) || fault.Path != "/etc/alternatives/python" {
		t.Fatalf("ResolveOwned through a foreign final link = %#v", err)
	}
}

func TestResolveOwnedRefusesALinkInAWritableDirectory(t *testing.T) {
	for _, mode := range []fs.FileMode{fs.ModeDir | 0o775, fs.ModeDir | 0o757, fs.ModeDir | fs.ModeSticky | 0o777} {
		tree := fedoraTree()
		tree.entries["/etc/alternatives"] = ownedEntry{mode, 0}
		_, _, err := tree.rule("").ResolveOwned("/usr/bin/python")
		var fault *OwnershipFault
		if !errors.As(err, &fault) || fault.Path != "/etc/alternatives" || fault.Verdict != Writable {
			t.Errorf("a link below a %v directory = %#v", mode, err)
		}
	}
}

func TestResolveOwnedBoundsLinkHops(t *testing.T) {
	tree := fedoraTree()
	tree.links["/opt/a"], tree.links["/opt/b"] = "b", "/opt/a"
	_, _, err := tree.rule("").ResolveOwned("/opt/a")
	var fault *OwnershipFault
	if !errors.As(err, &fault) || fault.Verdict != LinkLoop || fault.Error() != fault.Path+" passes through too many symbolic links" {
		t.Fatalf("ResolveOwned around a loop = %#v", err)
	}
	for hop := range maxLinkHops {
		tree.links["/opt/chain/"+strconv.Itoa(hop)] = strconv.Itoa(hop + 1)
	}
	tree.entries["/opt/chain"] = ownedEntry{ownedDirectory, 0}
	tree.entries["/opt/chain/"+strconv.Itoa(maxLinkHops)] = ownedEntry{0o755, 0}
	if _, _, err := tree.rule("").ResolveOwned("/opt/chain/0"); err != nil {
		t.Fatalf("ResolveOwned over %d hops = %v", maxLinkHops, err)
	}
}

func TestResolveOwnedFailsClosed(t *testing.T) {
	for _, row := range []struct {
		name, path, at string
		verdict        Verdict
		change         func(linkedTree)
	}{
		{"relative path", "usr/bin/python3.14", "usr/bin/python3.14", Unavailable, func(linkedTree) {}},
		{"missing leaf", "/usr/bin/tool", "/usr/bin/tool", Unavailable, func(linkedTree) {}},
		{"parent of a followed link", "/bin/../usr/bin/python3", "/usr/usr", Unavailable, func(linkedTree) {}},
		{"unreadable link", "/bin/python3", "/bin", Unavailable, func(l linkedTree) { delete(l.links, "/bin"); l.entries["/bin"] = ownedEntry{ownedLink, 0} }},
		{"file in a middle component", "/usr/bin/python3.14/x", "/usr/bin/python3.14", NotDirectory, func(linkedTree) {}},
		{"file before a parent component", "/usr/bin/python3.14/..", "/usr/bin/python3.14", NotDirectory, func(linkedTree) {}},
		{"foreign leaf", "/bin/python3", "/usr/bin/python3.14", ForeignOwner, func(l linkedTree) { l.entries["/usr/bin/python3.14"] = ownedEntry{0o755, 7} }},
		{"writable leaf", "/bin/python3", "/usr/bin/python3.14", Writable, func(l linkedTree) { l.entries["/usr/bin/python3.14"] = ownedEntry{0o775, 0} }},
	} {
		t.Run(row.name, func(t *testing.T) {
			tree := fedoraTree()
			row.change(tree)
			_, _, err := tree.rule("").ResolveOwned(row.path)
			var fault *OwnershipFault
			if !errors.As(err, &fault) || fault.Path != row.at || fault.Verdict != row.verdict {
				t.Fatalf("ResolveOwned(%q) = %#v, want %s reason %d", row.path, err, row.at, row.verdict)
			}
		})
	}
}

func TestResolveOwnedSkipsOnlyTheDirectoriesAboveItsTop(t *testing.T) {
	tree := fedoraTree()
	tree.entries["/"] = ownedEntry{fs.ModeDir | fs.ModeSticky | 0o777, 1000}
	if _, _, err := tree.rule("/usr").ResolveOwned("/usr/bin/python3"); err != nil {
		t.Fatalf("ResolveOwned below its top = %v", err)
	}
	tree.entries["/usr"] = ownedEntry{fs.ModeDir | 0o775, 0}
	if _, _, err := tree.rule("/usr").ResolveOwned("/usr/bin/python3"); err == nil {
		t.Fatal("a writable top admitted")
	}
}

func TestResolveOwnedWalksARealTree(t *testing.T) {
	root := t.TempDir()
	for _, step := range []error{
		os.MkdirAll(filepath.Join(root, "usr", "bin"), 0o755),
		os.WriteFile(filepath.Join(root, "usr", "bin", "tool"), nil, 0o755),
		os.Symlink("usr/bin", filepath.Join(root, "bin")),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	rule := Ownership{Owners: AccountOwner(uint32(os.Getuid())), Top: root}
	resolved, leaf, err := rule.ResolveOwned(filepath.Join(root, "bin", "tool"))
	if err != nil || resolved != filepath.Join(root, "usr", "bin", "tool") || !leaf.Mode().IsRegular() {
		t.Fatalf("ResolveOwned = %q, %v, %v", resolved, leaf, err)
	}
}
