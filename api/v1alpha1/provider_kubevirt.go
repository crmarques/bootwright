package v1alpha1

import (
	"errors"
	"strings"
	"time"
)

func (p *KubeVirtProvider) backend() ProviderBackend {
	return ProviderBackend{
		Name:             "kubevirt",
		Attachments:      commonAttachments(p.NetworkAttachments, func(a KubeVirtAttachment) NetworkAttachment { return a.NetworkAttachment }),
		RequiresUntagged: true,
		PersistentTPM:    true,
		Install:          InstallBounds{Round: 40 * time.Minute, Margin: 1020 * time.Second},
		AssignsMAC:       true,
		arm:              p,
	}
}

func (p *KubeVirtProvider) admit() error {
	if !validName(p.Namespace) {
		return errors.New("spec.kubevirt.namespace must be a DNS label")
	}
	if !exactlyOne(p.HostClusterRef != "", p.KubeconfigRef != "") {
		return errors.New("spec.kubevirt requires one of hostClusterRef or kubeconfigRef")
	}
	if p.NamespaceSource == "existing" && (len(p.NamespaceLabels) == 0 || p.Namespace == "default" || strings.HasPrefix(p.Namespace, "openshift") || strings.HasPrefix(p.Namespace, "kube-")) {
		return errors.New("existing KubeVirt namespace must be dedicated and have explicit namespaceLabels")
	}
	if p.KubeconfigRef != "" && (p.NamespaceLabels != nil || p.Requires != nil || p.NamespaceSource != "") {
		return errors.New("spec.kubevirt namespaceLabels and requires need hostClusterRef")
	}
	for label := range p.NamespaceLabels {
		if strings.HasPrefix(label, "bootwright.io/") {
			return errors.New("spec.kubevirt.namespaceLabels uses a reserved prefix")
		}
	}
	return nil
}

func (p *KubeVirtProvider) admitAttachments() error { return nil }

func (p *KubeVirtProvider) profiles() []MachineProfile { return p.MachineProfiles }

func (p *KubeVirtProvider) fixed() []any { return []any{p.HostClusterRef, p.Namespace} }

func (p *KubeVirtProvider) references(g *infrastructure) error {
	if p.HostClusterRef != "" {
		if _, ok := lookup[OpenShiftClusterSpec](g.index, OpenShiftCluster, p.HostClusterRef); !ok {
			return errors.New("spec.kubevirt.hostClusterRef does not resolve")
		}
	} else if !validHostAccess(g.index, p.KubeconfigRef) {
		return errors.New("spec.kubevirt.kubeconfigRef requires an opaque Secret with a kubeconfig part")
	}
	return nil
}

func (p *KubeVirtProvider) secretRefs(func(path, ref string, types ...string)) {}
