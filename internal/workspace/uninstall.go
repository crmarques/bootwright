package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// Discard is what controller uninstall --discard-unreadable gives up: each
// context entry and claim this build cannot read.
type Discard struct {
	Contexts         []string `json:"contexts,omitempty"`
	Unnamed          int      `json:"unnamedEntries,omitempty"`
	SyncTimers       []string `json:"syncTimers,omitempty"`
	Claims           []string `json:"claims,omitempty"`
	UnreadableClaims bool     `json:"claimsUnreadable,omitempty"`
}

// CanUninstall checks the shared store even when context list is empty.
// Return actionable diagnostics without exposing paths or claim contents.
func (s Store) CanUninstall() error { return s.uninstallBlockers(nil) }

// ReviewDiscard admits the entries this build cannot read and proves that
// no process holds a lock of them. Every other blocker still refuses.
func (s Store) ReviewDiscard() (Discard, error) {
	var d Discard
	if err := s.uninstallBlockers(&d); err != nil {
		return d, err
	}
	release, err := s.holdContexts()
	if err != nil {
		return d, err
	}
	release()
	return d, nil
}

// HoldDiscarded holds every lock of the reviewed entries until release, so
// the store can be removed while no command of any build works in it.
func (s Store) HoldDiscarded(review Discard) (func(), error) {
	release, err := s.holdContexts()
	if err != nil {
		return nil, err
	}
	var current Discard
	if err = s.uninstallBlockers(&current); err == nil && !reflect.DeepEqual(current, review) {
		err = errors.New("safety.acceptance-required: the unreadable store changed")
	}
	if err != nil {
		release()
		return nil, err
	}
	return release, nil
}

func (s Store) holdContexts() (func(), error) {
	root := filepath.Join(s.Root, "contexts")
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	var releases []func()
	release := func() {
		for _, r := range releases {
			r()
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		r, err := holdLocks(filepath.Join(root, entry.Name()))
		if err != nil {
			release()
			return nil, err
		}
		releases = append(releases, r)
	}
	return release, nil
}

func (s Store) readable(name string) bool {
	c, err := s.Open(name)
	if err != nil {
		return false
	}
	state, err := c.Records()
	return err == nil && c.checkJournal(state) == nil
}

func (s Store) claimMachines() ([]string, error) {
	var machines []string
	err := s.updateClaims(true, func(claims *[]claimEntry) (bool, error) {
		for _, c := range *claims {
			machines = append(machines, c.Machine)
		}
		return false, nil
	})
	slices.Sort(machines)
	return machines, err
}

func (s Store) uninstallBlockers(discard *Discard) error {
	var blocked diagnostics.Failure
	refuse := func(message, next string) {
		blocked.Diagnostics = append(blocked.Diagnostics, diagnostics.Diagnostic{
			Severity: "error", Code: "destroy.in-use", Message: message, Remediation: next,
		})
	}
	unknown := func(area string) {
		refuse("Cannot verify the controller's "+area+". Check store ownership and integrity before uninstalling.", "bootwright controller status")
	}
	entries := func(area, dir string) []os.DirEntry {
		path := filepath.Join(s.Root, dir)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err == nil && info.IsDir() {
			if list, err := os.ReadDir(path); err == nil {
				return list
			}
		}
		unknown(area)
		return nil
	}
	for _, entry := range entries("contexts", "contexts") {
		switch {
		case (!entry.IsDir() || !validName.MatchString(entry.Name())) && discard != nil:
			discard.Unnamed++
		case !entry.IsDir() || !validName.MatchString(entry.Name()):
			unknown("contexts")
		case s.readable(entry.Name()):
			refuse("Context "+entry.Name()+" still exists. Review its removal before uninstalling.", "bootwright context delete --name "+entry.Name()+" --dry-run")
		case discard != nil:
			discard.Contexts = append(discard.Contexts, entry.Name())
		default:
			refuse("This build cannot read context "+entry.Name()+". Use the build that wrote it, or review discarding it.", "bootwright controller uninstall --discard-unreadable --dry-run")
		}
	}
	if info, err := os.Lstat(filepath.Join(s.Root, "catalog")); !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
		unknown("catalog")
	} else {
		for _, entry := range entries("catalog artifacts", "catalog/artifacts") {
			if !entry.IsDir() || !artifactName.MatchString(entry.Name()) {
				unknown("catalog artifacts")
				continue
			}
			refuse("The shared catalog still holds artifact "+entry.Name()+". Review its removal before uninstalling.", "bootwright catalog artifact delete --name "+entry.Name()+" --dry-run")
		}
		if list := entries("add-on catalog", "catalog/addons"); len(list) > 0 {
			if err := s.checkDefaultPackages(list, refuse); err != nil {
				refuse("Cannot verify the installed add-ons. Check the catalog before uninstalling.", "bootwright catalog verify")
			}
		}
	}
	registrations := entries("sync registrations", "sync")
	if discard != nil {
		registrations = slices.DeleteFunc(registrations, func(entry os.DirEntry) bool {
			name, _, _ := strings.Cut(entry.Name(), ":")
			if !entry.Type().IsRegular() || !slices.Contains(discard.Contexts, name) {
				return false
			}
			discard.SyncTimers = append(discard.SyncTimers, entry.Name())
			return true
		})
	}
	if len(registrations) != 0 {
		refuse("Git sync registrations remain. Reconcile the registered timers with their owning contexts before uninstalling.", "bootwright context list")
	}
	// Uninstall removes valid session policies with the store.
	for _, entry := range entries("session policies", "policies") {
		id, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok {
			unknown("session policies")
			break
		}
		if doc, err := s.Policy(Context{ID: id}); err != nil || doc.Kind == "" {
			unknown("session policies")
			break
		}
	}
	present, err := s.CheckClaims()
	switch {
	case err != nil && !os.IsNotExist(err) && discard != nil:
		discard.UnreadableClaims = true
	case err != nil && !os.IsNotExist(err):
		unknown("hardware claims")
	case present && discard != nil:
		if discard.Claims, err = s.claimMachines(); err != nil {
			discard.Claims, discard.UnreadableClaims = nil, true
		}
	case present:
		refuse("Hardware claims remain. Reconcile the owning contexts before uninstalling.", "bootwright context list")
	}
	if len(blocked.Diagnostics) > 0 {
		return &blocked
	}
	return nil
}

func (s Store) checkDefaultPackages(entries []os.DirEntry, refuse func(string, string)) error {
	packages, err := s.Packages()
	if err != nil {
		return err
	}
	byKey := make(map[string]int, len(packages))
	for i, p := range packages {
		byKey[packageKey(p)] = i
	}
	for _, entry := range entries {
		index, ok := byKey[entry.Name()]
		if !ok {
			return held("the add-on catalog holds %s, which is no recorded package; run bootwright catalog verify", entry.Name())
		}
		p := packages[index]
		path := filepath.Join(s.addonDir(), entry.Name(), "default")
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			refuse(fmt.Sprintf("Add-on %s version %s was installed separately. Review its removal before uninstalling.", p.Ref.Name, p.Ref.Version),
				"bootwright catalog addon delete --name "+p.Ref.Name+" --version "+p.Ref.Version+" --dry-run")
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return held("the default mark of add-on %s version %s cannot be read; run bootwright catalog verify", p.Ref.Name, p.Ref.Version)
		}
		mark, err := os.ReadFile(path)
		if err != nil || string(mark) != identity(p) {
			return held("the default mark of add-on %s version %s does not match the package; run bootwright catalog verify", p.Ref.Name, p.Ref.Version)
		}
	}
	return nil
}
