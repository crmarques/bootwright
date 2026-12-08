package agentinstall

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func runtimeRefusals(contextName, continuation string, request InstallRequest) map[string]error {
	if continuation == "" {
		continuation = "bootwright apply --context " + contextName
	}
	refusals := map[string]error{}
	for index, node := range request.Nodes {
		for reason, test := range map[string]struct{ message, remedy string }{
			"media-missing":    {"the cluster published no boot image for this node", "repeat " + continuation + " so the media block publishes the cluster image"},
			"private-delivery": {"the private boot image could not be fetched through its verified artifact listener", "restore the artifact listener and its certificate trust, then repeat " + continuation},
			"controller-read":  {"the management controller did not answer a complete node state read", "restore the declared BMC connection and its trust, then repeat the command"},
			"media-insert":     {"the management controller refused the private boot image or its transport trust", "inspect the retained adapter output, correct the BMC's virtual-media trust, then repeat " + continuation},
			"media-eject":      {"the management controller did not prove the boot image released", "restore the BMC connection and virtual-media trust, then repeat the command"},
			"node-unreachable": {"the node did not answer its required installation ports within the frozen boot budget", "repair the node's installation network and boot path, then repeat " + continuation},
		} {
			refused := openshiftNodeRefused.Fail("node "+node.Name+" (Machine/"+node.Machine+", "+node.Address+") of OpenShiftCluster/"+request.Identity.Cluster+": "+test.message, test.remedy).(*diagnostics.Failure)
			refused.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: node.Machine}
			refusals[nodeRefusal(reason, index)] = refused
		}
	}
	return refusals
}

func preflightRefusals(request InstallRequest) map[string]error {
	refusals := map[string]error{}
	for index, node := range request.Nodes {
		if node.Hardware == nil || node.Hardware.RootSelector != linuxPreflightRoot {
			continue
		}
		expired := openshiftMachineProofMissing.Fail("the Linux root preflight of Machine/"+node.Machine+" expires within the boot budget, before any node of OpenShiftCluster/"+
			request.Identity.Cluster+" was handed media", "").(*diagnostics.Failure)
		expired.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: node.Machine}
		refusals[nodeRefusal("preflight-expired", index)] = lifecycle.ProofExpired{Objects: []string{node.Machine}, Refusal: expired}
	}
	return refusals
}

func rootVolumeRefusals(execution lifecycle.Execution, request InstallRequest) map[string]error {
	continuation := execution.Continuation
	if continuation == "" {
		continuation = execution.ContextCommand("apply")
	}
	refusals := map[string]error{}
	for index, node := range request.Nodes {
		if !node.Physical || node.Hardware == nil || node.Hardware.RootVolumeRef == nil {
			continue
		}
		machine := "Machine/" + node.Machine
		refused := clusterRootVolumeMismatch.Fail("the boot media for node "+node.Name+" of OpenShiftCluster/"+request.Identity.Cluster+
			" names a different logical root volume from the retained proof of "+machine,
			"verify the retained logical root-volume proof of "+machine+", rebuild the cluster boot media from that proof, then run "+continuation).(*diagnostics.Failure)
		refused.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: node.Machine}
		refusals[nodeRefusal("root-volume-mismatch", index)] = refused
	}
	return refusals
}
