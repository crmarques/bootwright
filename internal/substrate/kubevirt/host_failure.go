package kubevirt

import (
	"errors"
	"slices"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type HostCause string

type HostFailure struct {
	Cause  HostCause            `json:"cause"`
	Detail adapterprotocol.Text `json:"detail"`
}

const credentialRefused HostCause = "credential-refused"

type hostCauseRow struct {
	cause    HostCause
	sentence string
}

var errNoCause = errors.New("a host failure names no cause")

var hostCauses = []hostCauseRow{
	{"read-unanswered", "the host did not answer a read"},
	{"read-refused", "the host refused a read"},
	{credentialRefused, "the host refused the kubeconfig's credential; if it was rotated or expired, continue with --authorize rebind=<kubeconfig Secret>"},
	{"not-kubernetes", "the server named by the kubeconfig is not a Kubernetes API server"},
	{"virtualization-absent", "the host cluster runs no OpenShift Virtualization"},
	{"cluster-identity-absent", "the kube-system namespace does not exist, so the host cluster has no identity to pin"},
	{"namespace-absent", "the namespace the provider uses does not exist; the operator creates it"},
	{"cdi-config-absent", "the CDI configuration does not exist, so the host publishes no upload proxy"},
	{"upload-proxy-unpublished", "the CDI configuration publishes no upload proxy URL"},
	{"ingress-ca-unpublished", "ConfigMap openshift-config-managed/default-ingress-cert publishes no ingress certificate authority"},
	{"storage-classes-absent", "the host serves no storage classes"},
	{"default-class-ambiguous", "the host marks more than one storage class as the default; set spec.kubevirt.storageClassRef to the root class"},
	{"default-class-absent", "the host declares no default virtualization or default storage class; set spec.kubevirt.storageClassRef"},
	{"storage-profile-absent", "the root storage class has no StorageProfile"},
	{"claim-sets-absent", "the StorageProfile of the root class lists no claimPropertySets, so CDI cannot size a disk on it"},
	{"root-class-not-rwx", "the root storage class offers no ReadWriteMany claim in the first claimPropertySet of its StorageProfile, so a host drain cannot migrate a VirtualMachine on it"},
	{"nodes-absent", "the host serves no node list"},
	{"nodes-unbounded", "the host lists more pages of nodes than the proof reads"},
	{"nodes-unschedulable", "no node of the host is schedulable for virtual machines with KVM"},
	{"permission-unread", "a permission of the kubeconfig's credential could not be read"},
	{"permission-denied", "the kubeconfig's credential lacks a permission the provider needs"},
	{"attachment-absent", "a NetworkAttachmentDefinition does not exist"},
	{"attachment-config-invalid", "the spec.config of a NetworkAttachmentDefinition is not a JSON object"},
	{"attachment-not-localnet", "the NetworkAttachmentDefinition of a ClusterUserDefinedNetwork is not an OVN localnet overlay"},
	{"attachment-ipam-enabled", "the NetworkAttachmentDefinition of a ClusterUserDefinedNetwork enables IPAM, which the arm's VirtualMachines need disabled"},
	{"attachment-not-bridge", "a NetworkAttachmentDefinition is neither a Localnet ClusterUserDefinedNetwork's nor a bridge"},
	{"network-unread", "a ClusterUserDefinedNetwork could not be read"},
	{"network-absent", "a ClusterUserDefinedNetwork does not exist"},
	{"network-not-created", "a ClusterUserDefinedNetwork does not report its network created"},
	{"template-snapshot-unproved", "a template snapshot could not be proved on the host cluster"},
}

func (HostCause) Values() []string {
	values := make([]string, len(hostCauses))
	for index, known := range hostCauses {
		values[index] = string(known.cause)
	}
	return values
}

func (c *HostCause) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		return errNoCause
	}
	return adapterprotocol.ParseEnum(c, text, c.Values())
}

func (f HostFailure) Sentence() string {
	index := slices.IndexFunc(hostCauses, func(known hostCauseRow) bool { return known.cause == f.Cause })
	if index < 0 {
		return "the provider proof reported an unknown cause"
	}
	sentence := hostCauses[index].sentence
	if f.Detail.Empty() {
		return sentence
	}
	return sentence + " (host detail: " + f.Detail.Render() + ")"
}
