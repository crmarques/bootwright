package providers

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
)

const signOnDeclaredReceipt = "CephSignOnDeclared"

// CEPH-52: the applied sign-on, without its suspension, which is live
// (CEPH-97).
func (d cephInstall) declaredSignOn() string {
	o := d.index["CephCluster/"+d.cluster].Spec.(*api.CephClusterSpec).Access.Dashboard.OIDC
	if o == nil {
		return digest((*api.CephOIDC)(nil))
	}
	held := *o
	held.Suspended = nil
	return digest(held)
}

func (d cephInstall) signOnDeclaredReceipt(fsid string) engine.Receipt {
	return engine.Receipt{Kind: signOnDeclaredReceipt, Name: d.cluster, UID: d.declaredSignOn(), Basis: fsid}
}

// CEPH-52, CEPH-95: a sign-on may be added to a built cluster; once
// recorded it cannot change in place.
func (d cephInstall) signOnChange(r engine.Record) (engine.Observation, error) {
	_, signed := recordedSignOn(r)
	at := slices.IndexFunc(r.Receipts, func(p engine.Receipt) bool { return p.Kind == signOnDeclaredReceipt })
	switch {
	case at < 0 && signed:
		return engine.Observation{}, unverifiedCeph
	case at < 0 || r.Receipts[at].UID == d.declaredSignOn():
		return engine.Observation{}, nil
	}
	note := "spec.access.dashboard.oidc of CephCluster/" + d.cluster + " changed after the build and cannot change in place"
	return engine.Observation{Note: note}, diagnostics.ErrCephChangeUnsupported
}
