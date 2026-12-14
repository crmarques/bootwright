package providers

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var unverifiedHub = errors.New("safety.unknown-state: active hub, fencing or imported membership unverified")

// Only an independently observed ACM membership can authorize delivery.
// A declaration alone is deliberately usable without any native import.
type fleetProof struct {
	Context     string            `json:"context"`
	Fleet       string            `json:"fleet"`
	Active      string            `json:"active"`
	Members     map[string]string `json:"members"`
	ImportOwner string            `json:"importOwner"`
	Fencing     string            `json:"fencing"`
	Recovery    string            `json:"recovery"`
	Checked     time.Time         `json:"checked"`
	Expires     time.Time         `json:"expires"`
}

func (p fleetProof) valid(owner, fleet, hub string, members map[string]string, now time.Time) bool {
	return p.Context == owner && p.Fleet == fleet && hub != "" && p.Active == hub && p.Fencing != "" && p.Recovery != "" && p.ImportOwner != "" && maps.Equal(p.Members, members) && !p.Checked.After(now) && p.Expires.After(now) && p.Expires.Sub(p.Checked) <= 15*time.Minute
}

func (rt *runtime) verifyHub(ctx context.Context, id string, c cluster) error {
	if !strings.HasPrefix(id, "Fleet/") {
		return nil
	}
	spec, ok := rt.index[id].Spec.(*api.FleetSpec)
	if !ok {
		return unverifiedHub
	}
	state, err := rt.active.Records()
	if err != nil {
		return err
	}
	hub := state.Records["OpenShiftCluster/"+spec.Hubs.ActiveClusterRef]
	if hub.Outcome != "done" || hub.Identity != c.id {
		return unverifiedHub
	}
	members := map[string]string{}
	if m := spec.Members; m != nil {
		targets := api.TargetSet{Kind: api.OpenShiftCluster, Names: m.Names, Selector: m.Selector}
		for _, o := range rt.b.Objects {
			if !targets.Matches(o) {
				continue
			}
			r := state.Records[o.Identity()]
			if r.Outcome != "done" || r.Identity == "" {
				return unverifiedHub
			}
			members[o.Metadata.Name] = r.Identity
		}
	}
	var proof fleetProof
	file := filepath.Join("/etc/bootwright/fleets", rt.active.ID, strings.TrimPrefix(id, "Fleet/")+".json")
	if protectedDocument(file, &proof) != nil || !proof.valid(rt.active.ID, id, c.id, members, time.Now()) {
		return unverifiedHub
	}
	for name, identity := range members {
		got, err := c.get(ctx, api.ResourceCheck{APIVersion: "cluster.open-cluster-management.io/v1", Kind: "ManagedCluster", Name: name})
		if err != nil || uid(got) == "" || !condition(got, "ManagedClusterConditionAvailable", "True", "") || pathValue(got, "spec.hubAcceptsClient") != true {
			return unverifiedHub
		}
		claims, _ := pathValue(got, "status.clusterClaims").([]any)
		found := false
		for _, item := range claims {
			claim, _ := item.(object)
			if textField(claim, "name") == "id.openshift.io" {
				if found || textField(claim, "value") != identity {
					return unverifiedHub
				}
				found = true
			}
		}
		if !found {
			return unverifiedHub
		}
	}
	return nil
}
