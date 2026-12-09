package instance

import (
	"github.com/crmarques/bootwright/internal/addons"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/addons/packages"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Kind            = "ClusterAddonBinding"
	Implementation  = "addon-instance-v1"
	Family          = addons.InstanceFamily
	RequestVersion  = "addon-instance-request-v1"
	EvidenceVersion = "addon-instance-evidence-v1"

	runOverheadSeconds = 600
)

func BlockID(pkg, cluster string) string {
	return reconciliation.BlockIdentity("addon-", pkg+"-"+cluster)
}
func Object(cluster, pkg string) string { return cluster + "." + pkg }

const OnlineRemovalImplementation = "addon-instance-online-removal-v1"

func OnlineRemovalContentDigest() string {
	return reconciliation.ContentDigestOf(OnlineRemovalImplementation, RequestVersion, EvidenceVersion, clusterobjects.Version, driver.UIDPreconditionRule, driver.AbsenceRule, driver.MarkRule, driver.FootprintRule)
}

func ContentDigest() string {
	return reconciliation.ContentDigestOf(Implementation, RequestVersion, EvidenceVersion, clusterobjects.Version, clusterobjects.OwnerDomain, clusterobjects.ObjectDomain, clusterobjects.ExactRule, clusterobjects.OperatorManagedRule, clusterobjects.DependentExactRule, packages.RegistryDigest())
}
