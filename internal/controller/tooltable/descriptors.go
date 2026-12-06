package tooltable

import (
	"slices"
	"strings"
)

type Descriptor struct {
	Kind            string
	Compatibilities []string
	Archive         string
	Members         []string
	PublicOrigin    bool
	ClusterRelease  bool
	Repository      string
	Base            string
	OKDBase         string
	Filename        string
	Checksum        string
	MirrorVersioned bool
	Refusal         string
}

const (
	generic   = "generic tool request has unqualified compatibility metadata"
	installer = "installer and client tools require the exact target distribution release"
	ocpBase   = "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/{version}"
	okdBase   = "https://github.com/okd-project/okd/releases/download/{version}"
	ocpSums   = "{directory}sha256sum.txt"
)

var descriptors = []Descriptor{
	{Kind: "helm", Compatibilities: []string{""}, Archive: "tar.gz", Members: []string{"linux-amd64/helm"}, PublicOrigin: true, Repository: "helm/helm",
		Base: "https://get.helm.sh", Filename: "helm-{v}-linux-amd64.tar.gz", Checksum: "{publisher}.sha256sum", Refusal: generic},
	{Kind: "govc", Compatibilities: []string{""}, Archive: "tar.gz", Members: []string{"govc"}, PublicOrigin: true, Repository: "vmware/govmomi",
		Base: "https://github.com/vmware/govmomi/releases/download/{v}", Filename: "govc_Linux_x86_64.tar.gz",
		Checksum: "https://github.com/vmware/govmomi/releases/download/{v}/checksums.txt", MirrorVersioned: true, Refusal: generic},
	{Kind: "kubectl", Compatibilities: []string{""}, Archive: "binary", Members: []string{"kubectl"}, PublicOrigin: true,
		Base: "https://dl.k8s.io/release/{v}/bin/linux/amd64", Filename: "kubectl", Checksum: "{publisher}.sha256", MirrorVersioned: true, Refusal: generic},
	{Kind: "virtctl", Compatibilities: []string{"kubevirt"}, Archive: "binary", Members: []string{"virtctl"}, PublicOrigin: true, Repository: "kubevirt/kubevirt",
		Base: "https://github.com/kubevirt/kubevirt/releases/download/{v}", Filename: "virtctl-{v}-linux-amd64", MirrorVersioned: true,
		Refusal: "virtctl requires the upstream KubeVirt publisher"},
	{Kind: "openshift-clients", Compatibilities: []string{"openshift", "okd"}, Archive: "tar.gz", Members: []string{"oc", "kubectl"}, ClusterRelease: true,
		Base: ocpBase, OKDBase: okdBase, Filename: "openshift-client-linux-{version}.tar.gz", Checksum: ocpSums, MirrorVersioned: true, Refusal: installer},
	{Kind: "openshift-install", Compatibilities: []string{"openshift", "okd"}, Archive: "tar.gz", Members: []string{"openshift-install"}, ClusterRelease: true,
		Base: ocpBase, OKDBase: okdBase, Filename: "openshift-install-linux-{version}.tar.gz", Checksum: ocpSums, MirrorVersioned: true, Refusal: installer},
	{Kind: "openshift-install-fips", Compatibilities: []string{"openshift"}, Archive: "tar.gz", Members: []string{"openshift-install-fips"}, ClusterRelease: true,
		Base: ocpBase, OKDBase: okdBase, Filename: "openshift-install-rhel9-amd64.tar.gz", Checksum: ocpSums, MirrorVersioned: true, Refusal: installer},
}

func Descriptors() []Descriptor {
	all := slices.Clone(descriptors)
	for index := range all {
		all[index].Compatibilities, all[index].Members = slices.Clone(all[index].Compatibilities), slices.Clone(all[index].Members)
	}
	return all
}

func DescriptorOf(kind string) (Descriptor, bool) {
	for _, descriptor := range Descriptors() {
		if descriptor.Kind == kind {
			return descriptor, true
		}
	}
	return Descriptor{}, false
}

func (d Descriptor) Admits(compatibility string) bool {
	return slices.Contains(d.Compatibilities, compatibility)
}

func (d Descriptor) Publisher(compatibility, version string) (string, string) {
	base := d.Base
	if compatibility == "okd" && d.OKDBase != "" {
		base = d.OKDBase
	}
	return expand(base, version, ""), expand(d.Filename, version, "")
}

func (d Descriptor) ChecksumURL(version, publisher string) (string, bool) {
	if d.Checksum == "" {
		return "", false
	}
	return expand(strings.ReplaceAll(d.Checksum, "{publisher}", publisher), version, publisher[:strings.LastIndex(publisher, "/")+1]), true
}

func expand(template, version, directory string) string {
	return strings.NewReplacer("{v}", "v"+strings.TrimPrefix(version, "v"), "{version}", version, "{directory}", directory).Replace(template)
}
