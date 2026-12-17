package providers

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/services"
)

// The installer's own names for the domain it derives from a single topology;
// several domains need region and zone tags in vCenter.
const (
	vsphereDomainName = "generated-failure-domain"
	vsphereRegion     = "generated-region"
	vsphereZone       = "generated-zone"
)

// vspherePlatform renders platform.vsphere. The login stays empty until the
// build binds it.
func vspherePlatform(domain api.VSphereDomain, apiVIP, ingressVIP string) object {
	place := domain.Placement
	datacenter := strings.TrimPrefix(place.Datacenter, "/")
	server := domain.VCenter.Server
	topology := object{"datacenter": datacenter, "computeCluster": place.ComputeCluster, "datastore": place.Datastore, "resourcePool": place.ResourcePool, "folder": place.Folder, "networks": []string{domain.Portgroup}}
	return object{
		"apiVIPs":        []string{apiVIP},
		"ingressVIPs":    []string{ingressVIP},
		"vcenters":       []object{{"server": server, "port": orDefault(domain.VCenter.Port, 443), "datacenters": []string{datacenter}, "user": "", "password": ""}},
		"failureDomains": []object{{"name": vsphereDomainName, "region": vsphereRegion, "zone": vsphereZone, "server": server, "topology": topology}},
	}
}

// vsphereLogin lends the cluster's vCenter login to the build. The request
// names only its Secret; the provider's own login never reaches a cluster.
func (d clusterInstall) vsphereLogin(domain api.VSphereDomain, parts map[string][]byte) (object, string, error) {
	login, err := d.secret(domain.CredentialsRef)
	if err != nil {
		return nil, "", err
	}
	if len(login["username"]) == 0 || len(login["password"]) == 0 {
		return nil, "", services.PendingCredential
	}
	parts["vCenterUsername"], parts["vCenterPassword"] = login["username"], login["password"]
	return object{"credentialsRef": domain.CredentialsRef}, domain.VCenter.TrustBundleRef, nil
}
