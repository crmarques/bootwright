package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/runner"
)

const (
	packageRecord = "controller-packages.json"
	rpmFormat     = "%{NAME}.%{ARCH} %{EPOCHNUM}:%{VERSION}-%{RELEASE} %{INSTALLTIME}\\n"
)

var (
	rpmEntry = regexp.MustCompile(`^([A-Za-z0-9_.+-]{1,256})\.([A-Za-z0-9_]{1,32}|\(none\)) ([0-9]{1,10}):([A-Za-z0-9_.+~^-]{1,256})-([A-Za-z0-9_.+~^]{1,256}) ([0-9]{1,20})$`)
	neededBy = regexp.MustCompile(`^\s*(\S.*?) is needed by \(installed\) \S+$`)
)

// packageLedger names what the dnf transactions of install and prepare
// added; a pending row keeps the listing from before an unfinished one.
type packageLedger struct {
	Pending *pendingPackages `json:"pending,omitempty"`
	Added   []string         `json:"added,omitempty"`
}

type pendingPackages struct {
	Names  []string `json:"names"`
	Before []string `json:"before"`
}

func entryKey(line string) string { key, _, _ := strings.Cut(line, " "); return key }

// nvra is the label rpm and dnf both select one installed package by.
func nvra(line string) string {
	m := rpmEntry.FindStringSubmatch(line)
	return m[1] + "-" + m[4] + "-" + m[5] + "." + m[2]
}

func (h *Host) installedPackages(ctx context.Context) (map[string]string, error) {
	a, err := h.query(ctx, "rpm", "--query", "--all", "--queryformat", rpmFormat)
	if err != nil || a.code != 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, unproved("package", "rpm cannot list the installed packages")
	}
	installed := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(a.stdout)), "\n") {
		if !rpmEntry.MatchString(line) {
			return nil, unproved("package", "rpm answered a line that is not a package")
		}
		installed[entryKey(line)] = line
	}
	return installed, nil
}

func (h *Host) readLedger() (packageLedger, bool, error) {
	var l packageLedger
	path := filepath.Join(h.store.Root, packageRecord)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return l, false, nil
	}
	if _, err := h.guard.Walk(path); err != nil {
		return l, true, foreign
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &l) != nil || slices.ContainsFunc(l.Added, func(line string) bool { return !rpmEntry.MatchString(line) }) {
		return l, true, foreign
	}
	return l, true, nil
}

func (h *Host) writeLedger(ctx context.Context, l packageLedger) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return publish(ctx, h.store.Root, packageRecord, data, 0600)
}

// lockPackages serializes the record between the shared-lock operations of
// several contexts that prepare packages at once.
func (h *Host) lockPackages() (func(), error) {
	f, err := os.OpenFile(filepath.Join(h.store.Root, ".packages.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// pendingNames are the packages of an unfinished transaction, which install
// repeats so that the record completes (CONTROLLER-44).
func (h *Host) pendingNames() ([]string, error) {
	l, _, err := h.readLedger()
	if err != nil || l.Pending == nil {
		return nil, err
	}
	return l.Pending.Names, nil
}

func (h *Host) installPackages(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	unlock, err := h.lockPackages()
	if err != nil {
		return err
	}
	defer unlock()
	l, _, err := h.readLedger()
	if err != nil {
		return err
	}
	if l.Pending != nil {
		names = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(names), l.Pending.Names...))))
	} else {
		before, err := h.installedPackages(ctx)
		if err != nil {
			return err
		}
		l.Pending = &pendingPackages{Before: slices.Sorted(maps.Keys(before))}
	}
	l.Pending.Names = names
	if err = h.writeLedger(ctx, l); err != nil {
		return err
	}
	out := runner.NewOutput(h.packageLog, runner.MaxOutputBytes)
	failed := h.run(withOutput(ctx, out), "dnf", append([]string{"-y", "install"}, names...)...)
	_, _ = out.Finish()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after, err := h.installedPackages(ctx)
	if err != nil {
		return err
	}
	added := map[string]string{}
	for _, line := range l.Added {
		added[entryKey(line)] = line
	}
	for key, line := range after {
		if _, had := slices.BinarySearch(l.Pending.Before, key); !had {
			added[key] = line
		}
	}
	l = packageLedger{Added: slices.Sorted(maps.Values(added))}
	if err = h.writeLedger(ctx, l); err != nil {
		return err
	}
	if failed != nil {
		return fmt.Errorf("controller.package-unavailable: %s: %w", strings.Join(names, ", "), failed)
	}
	for _, name := range names {
		if h.run(ctx, "rpm", "-q", "--quiet", name) != nil {
			return errors.New("controller.package-unavailable: " + name)
		}
	}
	return nil
}

// removablePackages is the recorded set still installed unchanged, less
// each package that something outside the set requires (CONTROLLER-44).
func (h *Host) removablePackages(ctx context.Context) ([]string, error) {
	l, exists, err := h.readLedger()
	if err != nil || !exists {
		return nil, err
	}
	if l.Pending != nil {
		return nil, diagnostics.NewFailureWithRemediation(blockedCode,
			"An earlier package transaction of the controller did not finish, so the packages that Bootwright added are not known.", "",
			"Run bootwright controller install, "+uninstallAgain+".")
	}
	installed, err := h.installedPackages(ctx)
	if err != nil {
		return nil, err
	}
	set := map[string]string{}
	for _, line := range l.Added {
		if !strings.Contains(entryKey(line), ".(none)") && installed[entryKey(line)] == line {
			set[entryKey(line)] = line
		}
	}
	for range len(set) + 1 {
		if len(set) == 0 {
			return nil, nil
		}
		labels := packageLabels(set)
		a, err := h.query(ctx, "rpm", append([]string{"--erase", "--test", "--"}, labels...)...)
		if err != nil {
			return nil, unproved("package", "rpm --erase --test could not run")
		}
		if a.code == 0 {
			return labels, nil
		}
		kept := 0
		for line := range strings.SplitSeq(string(a.stderr), "\n") {
			m := neededBy.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			p, err := h.query(ctx, "rpm", "--query", "--whatprovides", "--queryformat", "%{NAME}.%{ARCH}\\n", "--", m[1])
			if err != nil || p.code != 0 {
				return nil, unproved("package", "rpm cannot name what provides a requirement")
			}
			for key := range strings.SplitSeq(strings.TrimSpace(string(p.stdout)), "\n") {
				if _, ok := set[key]; ok {
					delete(set, key)
					kept++
				}
			}
		}
		if kept == 0 {
			return nil, unproved("package", "rpm --erase --test refused the removal for a reason it did not name")
		}
	}
	return nil, unproved("package", "rpm --erase --test did not settle")
}

func packageLabels(set map[string]string) []string {
	labels := make([]string, 0, len(set))
	for _, line := range set {
		labels = append(labels, nvra(line))
	}
	slices.Sort(labels)
	return labels
}

// removePackages runs one dnf removal and reads back that exactly the set
// went (CONTROLLER-45).
func (h *Host) removePackages(ctx context.Context, labels []string, logged bool) error {
	if len(labels) == 0 {
		return nil
	}
	before, err := h.installedPackages(ctx)
	if err != nil {
		return err
	}
	removing := map[string]bool{}
	for key, line := range before {
		if slices.Contains(labels, nvra(line)) {
			removing[key] = true
		}
	}
	args := append([]string{"-y", "remove", "--setopt=clean_requirements_on_remove=False", "--"}, labels...)
	// The rpm read-back below, not dnf's exit code, decides the outcome.
	if logged {
		out := runner.NewOutput(h.packageLog, runner.MaxOutputBytes)
		_ = h.run(withOutput(ctx, out), "dnf", args...)
		_, _ = out.Finish()
	} else {
		_ = h.run(ctx, "dnf", args...)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after, err := h.installedPackages(ctx)
	if err != nil {
		return err
	}
	var remains, went []string
	for key := range before {
		_, present := after[key]
		if removing[key] && present {
			remains = append(remains, key)
		} else if !removing[key] && !present {
			went = append(went, key)
		}
	}
	slices.Sort(remains)
	slices.Sort(went)
	var failed diagnostics.Failure
	if len(remains) > 0 {
		failed.Diagnostics = append(failed.Diagnostics, diagnostics.Diagnostic{Severity: "error", Code: incompleteCode,
			Message:     "dnf did not remove the packages that Bootwright added: " + strings.Join(remains, ", ") + ".",
			Remediation: "Review the latest packages-*.output under /var/log/bootwright and the host's dnf configuration, " + uninstallAgain + "."})
	}
	if len(went) > 0 {
		failed.Diagnostics = append(failed.Diagnostics, diagnostics.Diagnostic{Severity: "error", Code: incompleteCode,
			Message:     "dnf also removed packages that Bootwright did not add: " + strings.Join(went, ", ") + ".",
			Remediation: "Install them again, " + uninstallAgain + "."})
	}
	if len(failed.Diagnostics) > 0 {
		return &failed
	}
	return nil
}
