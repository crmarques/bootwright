package storage

import (
	"fmt"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type ServiceAddress struct{ Path, Address string }

func ServiceAddresses(holder api.Object) []ServiceAddress {
	var addresses []ServiceAddress
	switch holder.Kind() {
	case api.CephCluster:
		for index, service := range holder.Spec().Get("services").Items() {
			switch service.Get("service_type").Text() {
			case "ingress", "nfs", "mgmt-gateway":
				addresses = append(addresses, ServiceAddress{
					Path: fmt.Sprintf("spec.services[%d].spec.virtual_ip", index), Address: service.Get("spec", "virtual_ip").Text(),
				})
			}
		}
	case api.CephSMBResource:
		for index, entry := range holder.Spec().Get("native", "public_addrs").Items() {
			addresses = append(addresses, ServiceAddress{
				Path: fmt.Sprintf("spec.native.public_addrs[%d].address", index), Address: entry.Get("address").Text(),
			})
		}
	}
	return addresses
}

func ServiceAddressCluster(holder api.Object, catalog api.Catalog) (api.Object, bool) {
	if holder.Kind() != api.CephSMBResource {
		return api.Object{}, false
	}
	return catalog.Find(api.CephCluster, holder.Spec().Get("clusterRef").Text())
}
