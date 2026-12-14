package providers

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// Admission already verifies the commit, destination and tracking. Retiring
// or replacing an existing identity also needs the exact before/after set.
func reviewedInventory(id string, prior, next []engine.Receipt, proof publicationReview) bool {
	var old []engine.Receipt
	for _, r := range prior {
		if r.Kind == "Kubernetes" {
			old = append(old, r)
		}
	}
	sensitive := func(r engine.Receipt) bool {
		for _, kind := range []string{"PersistentVolume", "PersistentVolumeClaim", "StorageClass", "CustomResourceDefinition", "Role", "ClusterRole", "RoleBinding", "ClusterRoleBinding", "ServiceAccount", "Namespace"} {
			if strings.Contains(r.Name, "/"+kind+"/") {
				return true
			}
		}
		return false
	}
	for _, r := range old {
		if !slices.Contains(next, r) {
			return proof.Inventory[id] == digest([]any{old, next})
		}
	}
	for _, r := range next {
		if sensitive(r) && !slices.Contains(old, r) {
			return proof.Inventory[id] == digest([]any{old, next})
		}
	}
	return true
}

// Only the independently administered engine upgrade record can authorize
// a later InstallPlan. Ordinary transferred subscriptions never enter here.
type engineUpgrade struct {
	Cluster         string    `json:"cluster"`
	FromPackage     string    `json:"fromPackage"`
	ToPackage       string    `json:"toPackage"`
	FromCSV         string    `json:"fromCSV"`
	ToCSV           string    `json:"toCSV"`
	SubscriptionUID string    `json:"subscriptionUID"`
	PlanUID         string    `json:"planUID"`
	PlanDigest      string    `json:"planDigest"`
	Expires         time.Time `json:"expires"`
}

func (u engineUpgrade) matches(sub, p object, target string) bool {
	generation, _ := pathValue(p, "spec.generation").(float64)
	return generation > 1 && u.ToCSV == target && u.FromCSV != "" && u.FromCSV != target && u.SubscriptionUID != "" && uid(sub) == u.SubscriptionUID && u.PlanUID != "" && u.PlanUID == uid(p) && time.Now().Before(u.Expires) && u.PlanDigest == digest([]any{pathValue(p, "spec.clusterServiceVersionNames"), generation, pathValue(p, "status.plan")})
}

func (d *packageStep) authorizeEngine(set *resources, s plan.Step, r engine.Record) error {
	for _, old := range r.Receipts {
		if old.Kind != "EnginePackage" || old.UID == s.PackageDigest {
			continue
		}
		if old.Basis != set.c.id || old.Name == "" || len(set.approvals) != 1 {
			return approvalMismatch
		}
		t := &set.approvals[0]
		if old.Name == t.csv {
			continue
		}
		var u engineUpgrade
		file := filepath.Join("/etc/bootwright/engine-upgrades", d.active.ID, d.clusterName()+".json")
		if protectedDocument(file, &u) != nil || u.Cluster != set.c.id || u.FromPackage != old.UID || u.ToPackage != s.PackageDigest || u.FromCSV != old.Name || u.ToCSV != t.csv || !time.Now().Before(u.Expires) {
			return approvalMismatch
		}
		t.upgrade = &u
	}
	return nil
}
