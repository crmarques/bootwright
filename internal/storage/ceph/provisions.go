package ceph

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	RootFacet            = "ceph-root"
	SettingsFacet        = "ceph-settings"
	IngressOverrideFacet = "ingress-override"
)

func UnitFacet(unit ServiceUnit) string {
	if unit.ID == "" {
		return "ceph-unit/" + unit.Type
	}
	return "ceph-unit/" + unit.Type + "/" + unit.ID
}

func clusterNeed(cluster, provision string) reconciliation.ObjectRef {
	return reconciliation.ObjectRef{Kind: string(api.CephCluster), Object: cluster, Family: provision}
}

func coreProvisions(request Request) []reconciliation.Provision {
	provision := func(name string) []reconciliation.Provision {
		return []reconciliation.Provision{{Kind: string(api.CephCluster), Object: request.Cluster, Name: name}}
	}
	switch {
	case request.Service != nil && request.Service.Type == "monitoring":
		return append(provision(UnitFacet(*request.Service)), provision(IngressOverrideFacet)...)
	case request.Service != nil:
		return provision(UnitFacet(*request.Service))
	case request.Action == "cluster":
		return provision(RootFacet)
	case request.Action == "settings":
		return provision(SettingsFacet)
	}
	return nil
}

func imageNeedOf(cluster string, requires []reconciliation.ObjectRef, dependencies []string) ([]reconciliation.ObjectRef, []string) {
	index := slices.Index(dependencies, ImageBlockID(cluster))
	if index < 0 {
		return requires, dependencies
	}
	return append(requires, clusterNeed(cluster, ImageFamily)), slices.Delete(dependencies, index, index+1)
}
