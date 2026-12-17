package providers

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	openshiftInstaller = "openshift-install"
	openshiftClients   = "openshift-clients"
)

func openshiftFIPS(spec *api.OpenShiftClusterSpec) bool {
	return spec.Security != nil && spec.Security.FIPS != nil && orDefault(spec.Security.FIPS.Enabled, false)
}

func (d installDocuments) fips() bool {
	return d.install["fips"] == true
}

func installerName(fips bool) string {
	if fips {
		return openshiftInstaller + "-fips"
	}
	return openshiftInstaller
}

// openshiftArtifacts names the catalog artifacts of one release.
func openshiftArtifacts(version string, fips bool) (installer, clients string) {
	return installerName(fips) + "-" + version, openshiftClients + "-" + version
}
