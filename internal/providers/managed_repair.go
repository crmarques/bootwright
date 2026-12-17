package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A rescue reader is tied to a single recorded publication. A later
// publication returns to its own independently verified controller pins.
func repairReaderKey(r engine.Record) workspace.ReaderRepair {
	return workspace.ReaderRepair{Object: r.Object, Identity: r.Identity, Secret: r.Object + "/fetch", Previous: digest([]string{r.Commit, r.Identity, r.Receipts[0].Basis, r.Request})}
}
func repairedLogin(active workspace.Context, a gitAccess, key workspace.ReaderRepair, project string) (gitAccess, error) {
	parts, err := active.Outputs(key.Secret, key.Version)
	if err != nil {
		return gitAccess{}, err
	}
	grant, err := gitserver.DecodeReaderGrant(parts)
	if err != nil || !grant.Expires.After(time.Now()) || grant.ID == 0 || grant.Project != project || grant.Identity != key.Identity {
		return gitAccess{}, grantRefused
	}
	a.reader, err = gitLogin(parts, a.reader.CA)
	if err != nil {
		return gitAccess{}, err
	}
	a.pins[key.Secret] = key.Version
	return a, nil
}

var repairHead = regexp.MustCompile("^[0-9a-f]{40}$")

type managedRepair struct {
	remote      managedProject
	project     repairProject
	key         workspace.ReaderRepair
	namespaceID int64
}

func (m managedRepair) inspect(ctx context.Context) (grantState, error) {
	s, err := m.remote.Inspect(ctx)
	if err != nil || s.NamespaceID <= 0 || m.namespaceID != 0 && s.NamespaceID != m.namespaceID || s.Project <= 0 || fmt.Sprint(s.Project) != m.project.ProjectID || !s.Protected {
		return grantState{}, grantRefused
	}
	return s, nil
}

func (m managedRepair) restore(ctx context.Context, c workspace.Context, authorized func() bool) error {
	s, err := m.inspect(ctx)
	if err != nil {
		return err
	}
	if s.Pending != 0 {
		// A previous invocation may have been interrupted before cleanup.
		if !authorized() {
			return reviewRequired
		}
		if err := m.remote.ClosePending(ctx); err != nil {
			return grantRefused
		}
		s, err = m.inspect(ctx)
		if err != nil || s.Pending != 0 {
			return grantRefused
		}
	}
	parts, err := c.Outputs(m.key.Secret, m.key.Version)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		// A token with no matching encrypted output cannot be re-read.
		// Never create a second one under the same reviewed identity.
		if s.ReaderID != 0 {
			return grantRefused
		}
		if !authorized() {
			return reviewRequired
		}
		err = m.remote.IssueReader(ctx, m.project.ProjectID, func(out map[string][]byte) error {
			grant, err := gitserver.DecodeReaderGrant(out)
			if err != nil {
				return err
			}
			grant.Project, grant.Identity = m.project.ProjectID, m.key.Identity
			return c.SaveOutputs(m.key.Secret, m.key.Version, grant.Encode())
		})
		if err != nil {
			return err
		}
	}
	return m.closed(ctx, c)
}
func (m managedRepair) closed(ctx context.Context, c workspace.Context) error {
	live, err := m.inspect(ctx)
	if err != nil || live.Pending != 0 || live.ReaderID <= 0 {
		return grantRefused
	}
	parts, err := c.Outputs(m.key.Secret, m.key.Version)
	if err != nil || !m.validGrant(parts, live) {
		return grantRefused
	}
	return m.checkReader(ctx, parts)
}

// GIT-66: an outage stays distinct from a grant the server rejected.
func (m managedRepair) checkReader(ctx context.Context, parts map[string][]byte) error {
	err := m.remote.CheckReader(ctx, parts)
	if err == nil || errors.Is(err, gitserver.Unavailable) {
		return err
	}
	return diagnostics.ErrReaderRefused
}

func repairManaged(ctx context.Context, store workspace.Store, c workspace.Context, server string, state *engine.State, proof repairProof, approve func([]map[string]any) error, dry bool, authorized func() bool) error {
	if !proof.Managed || !proof.valid(time.Now(), c.ID, server) {
		return reviewRequired
	}
	var jobs []managedRepair
	var effects []object
	var changes []workspace.ReaderRepair
	for _, id := range slices.Sorted(maps.Keys(state.Records)) {
		r := state.Records[id]
		if !strings.HasPrefix(id, "GitRepository/") || r.Action != "publish" {
			continue
		}
		d, err := recordedPublication(ctx, store, c, r)
		if err != nil {
			return err
		}
		if d.repo.ServerRef != server {
			continue
		}
		project, ok := proof.Projects[d.name]
		receipt := r.Receipts[0]
		if !ok || d.spec.Managed == nil || id != r.Object || receipt.Basis == "" || !repairHead.MatchString(project.Head) || project.ProjectID != receipt.UID || receipt.Name != workspace.PublicationReceiptName(project.URL, project.Branch) || r.Identity != digest([]string{receipt.Name, receipt.UID}) {
			return reviewRequired
		}
		access, err := d.resolveGit(repairManagedReader)
		if err != nil {
			return err
		}
		access, err = access.project(d.repo)
		if err != nil || access.base != state.Records["GitServer/"+server].Identity || access.reader.URL != project.URL || access.reader.Branch != project.Branch {
			return reviewRequired
		}
		key := repairReaderKey(r)
		key.Version = digest([]string{c.ID, server, key.Secret, key.Previous, proof.Version})
		remote, err := d.projectFor(ctx, access, key.Secret+"/"+key.Version, "bw-"+digest([]string{c.ID, key.Secret, "admin"})[:32])
		if err != nil {
			return err
		}
		job := managedRepair{remote: remote, key: key, project: project}
		current, err := job.inspect(ctx)
		if err != nil {
			return err
		}
		job.namespaceID = current.NamespaceID
		jobs = append(jobs, job)
		changes = append(changes, key)
		effects = append(effects, object{"class": "trust", "object": id, "project": project, "reader": key, "namespaceID": job.namespaceID, "grant": remote.name, "scope": "read-only", "authorization": digest(proof)})
	}
	if len(jobs) != len(proof.Projects) || !authorized() {
		return reviewRequired
	}
	if err := approve(effects); err != nil || dry {
		return err
	}
	op, cancel := context.WithDeadline(ctx, proof.Expires)
	defer cancel()
	for _, job := range jobs {
		if err := job.restore(op, c, authorized); err != nil {
			return err
		}
	}
	for _, job := range jobs {
		if err := job.closed(op, c); err != nil {
			return err
		}
		a, err := repairedLogin(c, job.remote.access, job.key, job.project.ProjectID)
		if err != nil {
			return err
		}
		a.reader.URL, a.reader.Branch = job.project.URL, job.project.Branch
		if err = c.VerifyReader(op, a.reader, job.project.Head); err != nil {
			return err
		}
	}
	if !authorized() || op.Err() != nil {
		return errors.Join(reviewRequired, op.Err())
	}
	return c.RepairReaders(server, changes)
}
