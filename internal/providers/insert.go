package providers

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/workspace"
)

// BindMedia joins a durable boot intent with evidence written only after
// the provider acknowledged insertion. A stale work area cannot authorize a
// different attempt or another machine. Private URLs never leave the role.
func (m *Control) BindMedia(active workspace.Context, state *engine.State) {
	m.media = func() (string, error) {
		var result string
		for id, r := range state.Records {
			cluster, ok := strings.CutPrefix(id, "OpenShiftCluster/")
			if !ok || id != r.Object || r.Outcome == "done" || installAttempt(r) == "" {
				continue
			}
			proof, err := readBootIntent(active, id, installAttempt(r))
			if err != nil {
				return "", err
			}
			if proof.machines["Machine/"+m.name] == "" {
				continue
			}
			if proof.machines["Machine/"+m.name] != m.record.Identity || result != "" || !proof.recorded() || !safeName(cluster) || !safeName(m.name) || !safeName(active.Name) {
				return "", powerRefused
			}
			clean, err := readCleanProof(active, id, installAttempt(r))
			if err != nil || clean.stored {
				return "", powerRefused
			}
			nonce := digest([]string{active.ID, id, installAttempt(r)})
			file := filepath.Join("/var/lib/bootwright-hosted", active.Name, "clusters", cluster, ".bootwright-media-"+nonce+"-"+m.name)
			guard := nativefs.Ownership{Owners: nativefs.RootOwner, Sticky: nativefs.StickyRefused}
			st, err := guard.Walk(file)
			if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() != 64 {
				return "", powerRefused
			}
			data, err := os.ReadFile(file)
			if err != nil || len(data) != 64 {
				return "", powerRefused
			}
			result = string(data)
			if _, err = hex.DecodeString(result); err != nil {
				return "", powerRefused
			}
			if _, physical := m.driver.(*physical); !physical && result != proof.imageIdentity {
				return "", powerRefused
			}
		}
		return result, nil
	}
}

func safeName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}
