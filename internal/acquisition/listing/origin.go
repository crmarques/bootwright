package listing

import api "github.com/crmarques/bootwright/api/v1alpha1"

func clusterNodes(cluster api.Object) []string {
	var machines []string
	for _, node := range cluster.Spec().Get("nodes").Items() {
		if machine := node.Get("machineRef").Text(); machine != "" {
			machines = append(machines, machine)
		}
	}
	return machines
}
