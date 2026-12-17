package controller

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

const (
	ownedPrefix    = "bootwright-"
	ownerNamespace = "https://bootwright.io/substrate/v1"
	libvirtURI     = "qemu:///system"
	maxObjects     = 4096
	uninstallAgain = "then run bootwright controller uninstall again"
	blockedCode    = "controller.uninstall-blocked"
	incompleteCode = "controller.uninstall-incomplete"
)

func unproved(what, detail string) error {
	return diagnostics.NewFailureWithRemediation(blockedCode,
		"Cannot prove that no Bootwright "+what+" remains on the controller: "+detail+".", "",
		"Make the listing answer as root, "+uninstallAgain+".")
}

// ownedObjects lists every host object that a Bootwright name or owner mark
// identifies (CONTROLLER-43). Each answer it cannot read refuses.
func (h *Host) ownedObjects(ctx context.Context) ([]string, error) {
	var found []string
	for _, probe := range []func(context.Context) ([]string, error){h.libvirtObjects, h.unitObjects, h.containerObjects, h.fileObjects} {
		names, err := probe(ctx)
		if err != nil {
			return nil, err
		}
		found = append(found, names...)
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

func ownedRefusal(objects []string) error {
	var blocked diagnostics.Failure
	for _, object := range objects {
		blocked.Diagnostics = append(blocked.Diagnostics, diagnostics.Diagnostic{Severity: "error", Code: blockedCode,
			Message:     "The " + object + " that Bootwright created remains on the controller.",
			Remediation: "Destroy the context that owns it, or remove it by hand, " + uninstallAgain + "."})
	}
	return &blocked
}

// listing answers present=false only when the tool itself is absent. exit
// is the one non-zero code that means "nothing" when both streams are empty.
func (h *Host) listing(ctx context.Context, what string, exit int, name string, args ...string) ([]byte, bool, error) {
	a, err := h.query(ctx, name, args...)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if ctx.Err() != nil {
		return nil, true, ctx.Err()
	}
	command := strings.Join(append([]string{name}, args...), " ")
	if err != nil {
		return nil, true, unproved(what, command+" could not run")
	}
	if a.code != 0 && a.code == exit && len(a.stdout) == 0 && len(a.stderr) == 0 {
		return nil, true, nil
	}
	if a.code != 0 {
		return nil, true, unproved(what, fmt.Sprintf("%s exited %d", command, a.code))
	}
	return a.stdout, true, nil
}

func listedNames(data []byte) ([]string, bool) {
	var names []string
	for line := range strings.SplitSeq(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !printableName(name) || len(names) == maxObjects {
			return nil, false
		}
		names = append(names, name)
	}
	return names, true
}

func printableName(name string) bool {
	return len(name) <= 256 && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}

func (h *Host) libvirtObjects(ctx context.Context) ([]string, error) {
	var found []string
	for _, kind := range []struct{ what, list, dump string }{{"libvirt domain", "list", "dumpxml"}, {"libvirt network", "net-list", "net-dumpxml"}, {"libvirt pool", "pool-list", "pool-dumpxml"}} {
		data, present, err := h.listing(ctx, kind.what, 0, "virsh", "-c", libvirtURI, "-q", kind.list, "--all", "--name")
		if err != nil {
			return nil, err
		}
		if !present {
			if socket, err := socketBeneath(h.roots.libvirtRun); err != nil || socket {
				return nil, unproved("libvirt object", "a libvirt socket may exist under "+h.roots.libvirtRun+" but virsh is missing")
			}
			return nil, nil
		}
		names, ok := listedNames(data)
		if !ok {
			return nil, unproved(kind.what, "virsh "+kind.list+" did not answer a list of names")
		}
		for _, name := range names {
			marked := strings.HasPrefix(name, ownedPrefix)
			if !marked {
				document, _, err := h.listing(ctx, kind.what, 0, "virsh", "-c", libvirtURI, "-q", kind.dump, "--inactive", "--", name)
				if err != nil {
					return nil, err
				}
				if marked, ok = h.markedDocument(document, kind.what == "libvirt pool"); !ok {
					return nil, unproved(kind.what, "the XML of "+name+" cannot be read")
				}
			}
			if marked {
				found = append(found, kind.what+" "+name)
			}
		}
	}
	return found, nil
}

func (h *Host) markedDocument(document []byte, pool bool) (marked, ok bool) {
	decoder := xml.NewDecoder(bytes.NewReader(document))
	var path []string
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return marked, len(path) == 0
		}
		if err != nil {
			return false, false
		}
		switch element := token.(type) {
		case xml.StartElement:
			if element.Name.Space == ownerNamespace {
				marked = true
			}
			path = append(path, element.Name.Local)
		case xml.EndElement:
			path = path[:len(path)-1]
		case xml.CharData:
			target := strings.TrimSpace(string(element))
			if pool && slices.Equal(path, []string{"pool", "target", "path"}) && (target == h.roots.images || strings.HasPrefix(target, h.roots.images+"/")) {
				marked = true
			}
		}
	}
}

func socketBeneath(root string) (bool, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Type()&fs.ModeSocket != 0 {
			return true, nil
		}
		if !entry.IsDir() {
			continue
		}
		nested, err := os.ReadDir(filepath.Join(root, entry.Name()))
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(nested, func(inner fs.DirEntry) bool { return inner.Type()&fs.ModeSocket != 0 }) {
			return true, nil
		}
	}
	return false, nil
}

func (h *Host) unitObjects(ctx context.Context) ([]string, error) {
	var found []string
	for _, listing := range []struct {
		exit int
		args []string
	}{
		{0, []string{"list-units", "--all", "--plain", "--no-legend", "--no-pager", "--full", "--", ownedPrefix + "*"}},
		{1, []string{"list-unit-files", "--no-legend", "--no-pager", "--full", "--", ownedPrefix + "*"}},
	} {
		data, present, err := h.listing(ctx, "systemd unit", listing.exit, "systemctl", listing.args...)
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, unproved("systemd unit", "systemctl is missing")
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			unit := fields[0]
			if !printableName(unit) || !strings.HasPrefix(unit, ownedPrefix) || !strings.Contains(unit, ".") || len(found) == maxObjects {
				return nil, unproved("systemd unit", "systemctl "+listing.args[0]+" did not answer a list of units")
			}
			if unit != serviceTemplate && unit != timerTemplate {
				found = append(found, "systemd unit "+unit)
			}
		}
	}
	return found, nil
}

func (h *Host) containerObjects(ctx context.Context) ([]string, error) {
	data, present, err := h.listing(ctx, "podman container", 0, "podman", "ps", "--all", "--format", "{{.Names}}")
	if err != nil || !present {
		return nil, err
	}
	names, ok := listedNames(data)
	if !ok {
		return nil, unproved("podman container", "podman ps did not answer a list of names")
	}
	var found []string
	for _, name := range names {
		if strings.HasPrefix(name, ownedPrefix) {
			found = append(found, "podman container "+name)
		}
	}
	return found, nil
}

func (h *Host) fileObjects(context.Context) ([]string, error) {
	var found []string
	for _, kind := range []struct{ what, dir, suffix string }{
		{"quadlet source", h.roots.quadlets, ".container"},
		{"firewalld service", h.roots.firewall, ".xml"},
		{"NetworkManager connection", h.roots.connections, ".nmconnection"},
	} {
		entries, err := os.ReadDir(kind.dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || len(entries) > 1<<16 {
			return nil, unproved(kind.what, kind.dir+" cannot be listed")
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ownedPrefix) && strings.HasSuffix(entry.Name(), kind.suffix) {
				found = append(found, kind.what+" "+filepath.Join(kind.dir, entry.Name()))
			}
		}
	}
	if _, err := os.Lstat(h.roots.route); err == nil {
		found = append(found, "routing rules "+h.roots.route)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, unproved("routing rules", h.roots.route+" cannot be read")
	}
	return found, nil
}
