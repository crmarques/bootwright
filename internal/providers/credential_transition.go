package providers

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/workspace"
)

var transitionRequired = diagnostics.ErrUnfitValue.Detail("verify the vendor credential transition, affected consumers and independent keyring copy")

type serviceReview struct {
	Context   string            `json:"context"`
	Secret    string            `json:"secret"`
	Previous  string            `json:"previous"`
	Next      string            `json:"next"`
	OldGrant  string            `json:"oldGrant"`
	NewGrant  string            `json:"newGrant"`
	Overlap   bool              `json:"overlap"`
	Copy      string            `json:"copy"`
	Consumers map[string]string `json:"consumers"`
	Checked   time.Time         `json:"checked"`
	Expires   time.Time         `json:"expires"`
}

func (p serviceReview) matches(now time.Time, owner, name string, t engine.TrustTransition) bool {
	return p.Context == owner && p.Secret == name && p.Previous == t.Previous && p.Next == t.Next &&
		p.OldGrant != "" && p.NewGrant != "" && p.OldGrant != p.NewGrant && p.Overlap && p.Copy != "" &&
		fresh(p.Checked, p.Expires, now) &&
		len(t.Consumers) > 0 && maps.Equal(p.Consumers, t.Consumers)
}

// Compute the dependency closure over the installed graph as well as the
// proposed one. A removed binding may still use the old login.
func serviceConsumers(key string, steps []plan.Step, records map[string]engine.Record) (map[string]string, error) {
	selected := map[string]plan.Step{}
	for _, s := range steps {
		selected[s.ID] = s
	}
	consumers := map[string]string{}
	queue := []string{key}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for id, r := range records {
			if id == key || consumers[id] != "" || !slices.Contains(r.Needs, parent) {
				continue
			}
			s, ok := selected[id]
			if !ok || r.Outcome != "done" || r.Identity == "" || r.Request != s.Request || !slices.Equal(r.Needs, s.Needs) {
				return nil, transitionRequired
			}
			consumers[id] = r.Identity
			queue = append(queue, id)
		}
	}
	return consumers, nil
}

// A recorded consumer is classified by the kind in its record id, so one
// that left the current blueprint still forces the review.
func servesService(id string, r engine.Record) bool {
	return api.IsCephObject(id) || r.Recipe != nil
}

// CEPH-49: the cluster's own update step is the vendor transition of a
// login that only that cluster consumes.
func cephLoginOnly(objects []api.Object, name string, consumers []string) bool {
	if len(consumers) != 1 {
		return false
	}
	for _, o := range objects {
		spec, ok := o.Spec.(*api.CephClusterSpec)
		if ok && o.Identity() == consumers[0] {
			a := spec.Access
			return name == a.Dashboard.AdminRef || name == a.MonitoringRef || name == a.GrafanaRef
		}
	}
	return false
}

func PlanServiceCredentials(ctx context.Context, c workspace.Context, objects []api.Object, op *engine.Operation, state *engine.State) error {
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	for name, id := range op.SecretVersions {
		key := "Secret/" + name
		old := state.Records[key].Identity
		if old == "" || id == old || id == "" || strings.Contains(name, "/") {
			continue
		}
		switch ring.Pinned(op.SecretVersions, name).Type {
		case "caBundle", "tlsCertificate":
			continue
		}
		var direct []string
		service := false
		for child, r := range state.Records {
			if !slices.Contains(r.Needs, key) {
				continue
			}
			direct = append(direct, child)
			service = service || servesService(child, r)
		}
		if len(direct) < 2 && !service || cephLoginOnly(objects, name, direct) {
			continue
		}
		consumers, err := serviceConsumers(key, op.Plan.Steps, state.Records)
		if err != nil {
			return err
		}
		if op.Credentials == nil {
			op.Credentials = map[string]engine.TrustTransition{}
		}
		op.Credentials[name] = engine.TrustTransition{Phase: "switch", Previous: old, Next: id, Consumers: consumers}
	}
	return VerifyServiceCredentials(ctx, c, op, state)
}

func VerifyServiceCredentials(ctx context.Context, c workspace.Context, op *engine.Operation, state *engine.State) error {
	for name, t := range op.Credentials {
		var p serviceReview
		if !safeName(name) || op.SecretVersions[name] != t.Next || protectedDocument(filepath.Join("/etc/bootwright/services", c.ID, name+".json"), &p) != nil ||
			!p.matches(time.Now(), c.ID, name, t) || !c.VerifiedKeyring(ctx, p.Copy) {
			return transitionRequired
		}
		for id, identity := range t.Consumers {
			if state.Records[id].Identity != identity {
				return transitionRequired
			}
		}
		// A renewed review may extend the window, never change a grant.
		fingerprint := digest([]string{p.OldGrant, p.NewGrant})
		if t.Approval != "" && t.Approval != fingerprint {
			return transitionRequired
		}
		t.Approval = fingerprint
		op.Credentials[name] = t
	}
	return nil
}
