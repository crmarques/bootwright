package physicalerase

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

func EraseImageRef(machine api.Object) string {
	if reference := machine.Spec().Get("hardware", "eraseImageRef").Text(); reference != "" {
		return reference
	}
	return substrate.MachineLinuxPreflight(machine).Get("imageRef").Text()
}

func nodeCluster(catalog api.Catalog, machine api.Object) (api.Object, error) {
	var clusters []api.Object
	for _, candidate := range catalog.OfKind(api.OpenShiftCluster) {
		if candidate.Spec().Has("install", "agent") && slices.ContainsFunc(candidate.Spec().Get("nodes").Items(), func(node api.Value) bool {
			return node.Get("machineRef").Text() == machine.Name()
		}) {
			clusters = append(clusters, candidate)
		}
	}
	if len(clusters) != 1 {
		return api.Object{}, refusal("api.invariant", "physical erase of an installed cluster node requires the node of exactly one Agent-installed OpenShiftCluster", "bind "+machine.Identity()+" to the nodes of one Agent cluster, or set onRemoval to retain on its disks")
	}
	return clusters[0], nil
}

type ClusterInstall struct {
	Block          func(cluster string) string
	Implementation string
	NoneHanded     func(evidence []byte, digest string) bool
}

func (c Capability) WithClusterInstall(install ClusterInstall) Capability {
	c.clusterInstall = install
	return c
}

func (c Capability) nodeRequest(catalog api.Catalog, input lifecycle.PlanInput, machine api.Object, records map[string]installation.MediaRecord) (EraseRequest, installation.Requirements, error) {
	needs := installation.Requirements{Machine: machine.Name()}
	cluster, err := nodeCluster(catalog, machine)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	if c.clusterInstall.Block == nil || c.clusterInstall.Implementation == "" {
		return EraseRequest{}, needs, stopUnconfigured.Fail("physical erase of a cluster node requires the cluster installation contract", "")
	}
	target, err := installation.TargetFor(catalog, machine, input.Context, input.Controller)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	reference := EraseImageRef(machine)
	if !target.Physical || reference == "" {
		return EraseRequest{}, needs, refusal("api.invariant", "physical erase of an installed cluster node requires a physical Machine and the RHEL boot image its erase boots", "set spec.hardware.eraseImageRef on "+machine.Identity()+", or set onRemoval to retain on its disks")
	}
	media, err := installation.PinEraseImage(catalog, reference, machine.Identity(), records)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	boot, err := installation.EraseBootOn(catalog, cluster.Spec().Get("install", "agent", "redfishVirtualMedia", "artifactServerEndpoint"), input.Controller, input.Context.Name, input.Context.OwnershipID, machine.Name(), cluster.Identity())
	if err != nil {
		return EraseRequest{}, needs, err
	}
	if !boot.Placement.Local() || boot.Publication.CertificateRef == "" || !strings.HasPrefix(boot.Publication.URL, "https://") {
		return EraseRequest{}, needs, refusal("api.invariant", "physical erase of an installed cluster node requires a controller-local private HTTPS artifact server", "choose a controller-local HTTPS server for the virtual media of "+cluster.Identity())
	}
	needs.ArtifactServers = []string{boot.Server}
	derived, err := substrate.TargetForContext(catalog, machine, substrate.LibvirtIdentity{Context: input.Context.Name, OwnershipID: input.Context.OwnershipID}, input.Controller)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	network, err := installation.InventoryNetworkFor(catalog, machine, derived, &needs)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	block := c.clusterInstall.Block(cluster.Name())
	identity := installation.Identity{Block: block, Context: input.Context.Name, Object: machine.Name(), OwnershipID: input.Context.OwnershipID, Profile: reference}
	arguments, err := installation.InstallerArgumentsFor(catalog, machine, target, identity)
	if err != nil {
		return EraseRequest{}, needs, err
	}
	fleet := installation.FleetKeyRef(catalog)
	if fleet == "" {
		return EraseRequest{}, needs, refusal("api.required", "the Environment declares no fleet access key", "set spec.remoteMachinesAccessKey.keyRef")
	}
	source := EraseSource{Address: network.Address, BootMedia: media, FleetKeyRef: fleet, Identity: identity, InstallerArguments: arguments, Placement: boot.Placement, ServedRoot: boot.ServedRoot, Target: target}
	request, err := eraseRequestFrom(machine, source, EraseOriginal{Block: block, Implementation: c.clusterInstall.Implementation, Installer: OriginalAgent}, installation.BootNetworkOf(network), boot.Publication)
	return request, needs, err
}
