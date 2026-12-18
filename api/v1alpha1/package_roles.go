package v1alpha1

// PackageRole names a part Bootwright plays in a lifecycle that only one
// shipped package fills. The GitOps engine is not a role: it is selected by
// capability.
type PackageRole string

const (
	// RoleClusterRelease hands an OpenShift cluster release to Git after install.
	RoleClusterRelease PackageRole = "ClusterRelease"
	// RoleCephReleaseTransition performs one Ceph release hop.
	RoleCephReleaseTransition PackageRole = "CephReleaseTransition"
	// RoleExternalCephExport exports an external Ceph cluster's connection data.
	RoleExternalCephExport PackageRole = "ExternalCephExport"
	// RoleHostUpdate updates a RHEL host under the host update lock that its
	// observer holds (OS-68).
	RoleHostUpdate PackageRole = "HostUpdate"
)

// packageRoles is the only place that maps a shipped package name to a role.
// A package of the same name from elsewhere gets the same role.
var packageRoles = map[string]PackageRole{
	"openshift-release": RoleClusterRelease,
	"ceph-upgrade":      RoleCephReleaseTransition,
	"fdf-external-ceph": RoleExternalCephExport,
	"rhel-update":       RoleHostUpdate,
}

// RoleOf returns the role of the package name, or "" when it has none.
func RoleOf(packageName string) PackageRole { return packageRoles[packageName] }

// PackageRoles returns the package name of each role.
func PackageRoles() map[string]PackageRole {
	out := make(map[string]PackageRole, len(packageRoles))
	for name, role := range packageRoles {
		out[name] = role
	}
	return out
}
