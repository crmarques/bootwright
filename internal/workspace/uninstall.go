package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

// CanUninstall checks the shared store even when context list is empty.
// Return actionable diagnostics without exposing paths or claim contents.
func (s Store) CanUninstall() error {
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
		if !entry.IsDir() || !validName.MatchString(entry.Name()) {
			unknown("contexts")
			continue
		}
		refuse("Context "+entry.Name()+" still exists. Review its removal before uninstalling.", "bootwright context delete --name "+entry.Name()+" --dry-run")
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
	if len(entries("sync registrations", "sync")) != 0 {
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
	path := filepath.Join(s.Root, "claims.json")
	if info, err := os.Lstat(path); !os.IsNotExist(err) {
		if err != nil || !info.Mode().IsRegular() {
			unknown("hardware claims")
		} else {
			var claims []claimEntry
			data, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(data, &claims) != nil || claims == nil {
				unknown("hardware claims")
			} else if len(claims) > 0 {
				refuse("Hardware claims remain. Reconcile the owning contexts before uninstalling.", "bootwright context list")
			}
		}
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
			return inUse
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
			return inUse
		}
		mark, err := os.ReadFile(path)
		if err != nil || string(mark) != identity(p) {
			return inUse
		}
	}
	return nil
}
