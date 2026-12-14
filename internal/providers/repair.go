package providers

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

type repairProof struct {
	Managed  bool                     `json:"managed,omitempty"`
	Context  string                   `json:"context"`
	Server   string                   `json:"server"`
	Version  string                   `json:"version"`
	Secret   string                   `json:"secret"`
	Checked  time.Time                `json:"checked"`
	Expires  time.Time                `json:"expires"`
	ReadOnly bool                     `json:"readOnly"`
	Projects map[string]repairProject `json:"projects"`
}

type repairProject struct {
	ProjectID string `json:"projectID"`
	URL       string `json:"url"`
	Branch    string `json:"branch"`
	Head      string `json:"head"`
}

func (p repairProof) valid(now time.Time, owner, server string) bool {
	if p.Context != owner || p.Server != server || !p.ReadOnly || p.Version == "" || len(p.Projects) == 0 || p.Checked.IsZero() || now.Before(p.Checked) || !now.Before(p.Expires) {
		return false
	}
	if p.Managed {
		return p.Secret == "" && p.Expires.Sub(p.Checked) <= 15*time.Minute
	}
	return p.Secret != ""
}

func RepairAccess(ctx context.Context, store workspace.Store, active workspace.Context, server string, approve func([]map[string]any) error, dry bool) error {
	state, err := active.Records()
	if err != nil {
		return err
	}
	serverRec := state.Records["GitServer/"+server]
	if serverRec.Outcome != "done" || serverRec.Identity == "" || serverRec.Object != "GitServer/"+server || filepath.Base(server) != server || server == "." || server == ".." {
		return errors.New("cli.unknown-object: recorded Git server required")
	}
	if state.Last == nil || !state.Last.Complete {
		return errors.New("apply.pending-object")
	}
	var proof repairProof
	file := filepath.Join("/etc/bootwright/repairs", active.ID, server+".json")
	if err = protectedDocument(file, &proof); err != nil {
		return err
	}
	if proof.Managed {
		return repairManaged(ctx, store, active, server, state, proof, approve, dry, func() bool {
			var current repairProof
			return protectedDocument(file, &current) == nil && digest(current) == digest(proof) && proof.valid(time.Now(), active.ID, server)
		})
	}
	verify := func() ([]workspace.ReaderRepair, []map[string]any, error) {
		return verifyRepair(ctx, store, active, state, server, proof)
	}
	changes, effects, err := verify()
	if err != nil {
		return err
	}
	if err = approve(effects); err != nil || dry {
		return err
	}
	var renewed repairProof
	if protectedDocument(file, &renewed) != nil || digest(renewed) != digest(proof) {
		return reviewRequired
	}
	current, _, err := verify()
	if err != nil {
		return err
	}
	if !slices.Equal(current, changes) || !proof.valid(time.Now(), active.ID, server) || ctx.Err() != nil {
		return reviewRequired
	}
	return active.RepairReaders(server, changes)
}

func verifyRepair(ctx context.Context, store workspace.Store, active workspace.Context, state *engine.State, server string, proof repairProof) ([]workspace.ReaderRepair, []map[string]any, error) {
	if !proof.valid(time.Now(), active.ID, server) {
		return nil, nil, reviewRequired
	}
	ring, err := active.Keyring()
	if err != nil {
		return nil, nil, err
	}
	candidate := ring.Current(proof.Secret)
	if candidate.ID != proof.Version || candidate.Expired(time.Now()) {
		return nil, nil, reviewRequired
	}
	var changes []workspace.ReaderRepair
	var effects []map[string]any
	for _, id := range slices.Sorted(maps.Keys(state.Records)) {
		rec := state.Records[id]
		if !strings.HasPrefix(id, "GitRepository/") || rec.Action != "publish" {
			continue
		}
		d, err := recordedPublication(ctx, store, active, rec)
		if err != nil {
			return nil, nil, err
		}
		if d.repo.ServerRef != server {
			continue
		}
		ext := d.spec.External
		if ext == nil {
			return nil, nil, reviewRequired
		}
		receipt := rec.Receipts[0]
		project := proof.Projects[d.name]
		if id != rec.Object || project.ProjectID != receipt.UID || receipt.Basis == "" || project.Head == "" || ext.ReadCredentialsRef != proof.Secret || ext.URL != state.Records["GitServer/"+server].Identity || rec.Identity != digest([]string{receipt.Name, receipt.UID}) {
			return nil, nil, reviewRequired
		}
		pins := maps.Clone(rec.Pins)
		if pins[proof.Secret] == "" || pins[proof.Secret] == candidate.ID {
			return nil, nil, reviewRequired
		}
		change := workspace.ReaderRepair{Object: id, Identity: rec.Identity, Secret: proof.Secret, Previous: pins[proof.Secret], Version: candidate.ID}
		pins[proof.Secret] = candidate.ID
		d.op.SecretVersions = pins
		d.read = credentials(active, pins)
		access, err := d.readerAccess()
		if err != nil {
			return nil, nil, err
		}
		access, err = access.project(d.repo)
		if err != nil || access.reader.URL != project.URL || access.reader.Branch != project.Branch || receipt.Name != project.URL+"#"+project.Branch {
			return nil, nil, reviewRequired
		}
		if err = active.VerifyReader(ctx, access.reader, project.Head); err != nil {
			return nil, nil, err
		}
		changes = append(changes, change)
		effects = append(effects, object{"class": "trust", "object": id, "project": project, "reader": change, "authorization": digest(proof)})
	}
	if len(changes) != len(proof.Projects) {
		return nil, nil, reviewRequired
	}
	return changes, effects, nil
}
