package cephcluster

import (
	"fmt"
	"math/big"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/substrate"
)

func (a *admission) stretchWeight(ceph api.Value, sites []string) {
	if len(sites) != 2 {
		return
	}
	nodes := map[string]api.Value{}
	for _, node := range ceph.Get("topology", "nodes").Items() {
		nodes[textOf(node, "name")] = node
	}
	totals := map[string]*big.Int{sites[0]: new(big.Int), sites[1]: new(big.Int)}
	type device struct{ field, path, machine string }
	var unsized []device
	for i, service := range ceph.Get("services").Items() {
		if textOf(service, "service_type") != "osd" {
			continue
		}
		names, issues := a.placements().resolve(service)
		if len(issues) != 0 {
			return
		}
		for _, name := range names {
			node, found := nodes[name]
			site := textOf(node, "site")
			if !found || totals[site] == nil {
				continue
			}
			m, sized := a.sizedHost(textOf(node, "machineRef"))
			if !sized || !service.Get("spec", "data_devices").Has("paths") {
				return
			}
			for _, path := range nativeDevicePaths(service.Get("spec", "data_devices")) {
				if _, bySerial := substrate.SerialDevicePath(path); !bySerial && !strings.HasPrefix(path, "/dev/disk/by-id/wwn-") {
					return
				}
				size, declared := DeclaredDataDiskSize(m, path)
				if !declared {
					unsized = append(unsized, device{indexed("$.spec.services", i) + ".spec.data_devices", path, m.Name()})
					continue
				}
				totals[site].Add(totals[site], big.NewInt(size))
			}
		}
	}
	for _, d := range unsized {
		a.invalid(d.field, "stretch data device "+d.path+" of Machine "+d.machine+" declares no size, so the equal OSD capacity of both data sites cannot be proved before the cluster is built",
			"declare "+d.path+" in spec.hardware.dataDisks of Machine "+d.machine+" with its sizeBytes, by the serialNumber or wwn the path names")
	}
	if len(unsized) == 0 && totals[sites[0]].Cmp(totals[sites[1]]) != 0 {
		a.invalid("$.spec.topology.stretch.dataSites",
			fmt.Sprintf("stretch data site %s declares %s bytes of OSD data devices and data site %s declares %s, and stretch mode needs equal CRUSH weight at both", sites[0], totals[sites[0]], sites[1], totals[sites[1]]),
			"select data devices of the same total size at both data sites, in spec.services and the dataDisks of their Machines")
	}
}

func (a *admission) sizedHost(name string) (api.Object, bool) {
	m, found := a.catalog.Find(api.Machine, name)
	if !found || !machine.Installed(m) {
		return api.Object{}, false
	}
	provider, _ := a.catalog.Find(api.InfraProvider, api.MachineProviderRef(m))
	return m, substrate.RealizesPhysicalNICs(provider)
}

func DeclaredDataDiskSize(m api.Object, path string) (int64, bool) {
	serial, bySerial := substrate.SerialDevicePath(path)
	for _, disk := range substrate.MachineDataDisks(m) {
		wwn := disk.Get("wwn").Text()
		if bySerial && wwn == "" && disk.Get("serialNumber").Text() == serial || !bySerial && wwn != "" && substrate.WWNDevicePath(wwn) == path {
			if size, ok := disk.Get("sizeBytes").Int64(); ok && size > 0 {
				return size, true
			}
			return 0, false
		}
	}
	return 0, false
}
