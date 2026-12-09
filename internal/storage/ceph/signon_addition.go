package ceph

import (
	"encoding/json"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func signOnCapable(cluster api.Object) bool {
	return cluster.Spec().Get("management").Text() != "external" && cluster.Spec().Get("images").Has(signOnImage) &&
		slices.ContainsFunc(cluster.Spec().Get("services").Items(), func(svc api.Value) bool { return svc.Get("service_type").Text() == "mgmt-gateway" })
}

func signOnSlot(cluster api.Object, hosts []string) []DelegatedService {
	if !signOnCapable(cluster) || len(hosts) == 0 {
		return nil
	}
	return []DelegatedService{{Name: SignOnUnitType, Hosts: slices.Sorted(slices.Values(hosts))}}
}

func (SignOnCapability) ReadsMaterialOnlyInApply(block reconciliation.Block) bool {
	_, err := DecodeSignOnRequest(block.Request)
	return err == nil
}

func (SignOnCapability) Addition(block reconciliation.Block) lifecycle.AdditionAnswer {
	r, err := DecodeSignOnRequest(block.Request)
	if err != nil {
		return lifecycle.AdditionAnswer{Never: true}
	}
	return lifecycle.AdditionAnswer{Objects: []lifecycle.AddedObject{{Kind: string(api.CephSignOn), Name: r.Object}, {Kind: string(api.OIDCProvider), Name: r.Provider.Name}}}
}

func (c SignOnCapability) AdmitAdded(lineage reconciliation.Plan, added reconciliation.Block) error {
	r, err := DecodeSignOnRequest(added.Request)
	if err != nil || added.Kind != string(api.CephSignOn) || added.ID != SignOnBlockID(r.Cluster) {
		return cephRequestInvalid.Fail("the Ceph sign-on "+added.ID+" added to a completed apply froze a request this build cannot read", "")
	}
	held := func(id, kind, object string) (reconciliation.Block, bool) {
		at := slices.IndexFunc(lineage.Blocks, func(b reconciliation.Block) bool {
			return b.ID == id && b.Kind == kind && (object == "" || b.Object == object)
		})
		if at < 0 {
			return reconciliation.Block{}, false
		}
		return lineage.Blocks[at], true
	}
	if _, found := held(ClusterBlockID(r.Cluster), string(api.CephCluster), r.Cluster); !found {
		return cephSignOnUnaddable.Fail("CephSignOn "+r.Object+" cannot be added: the completed apply did not install CephCluster "+r.Cluster, "declare it on a cluster that apply installed, or take the apply back and apply again")
	}
	if _, found := held(ServiceUnitBlockID(r.Cluster, ServiceUnit{Type: "mgmt-gateway"}), string(api.CephCluster), r.Cluster); !found {
		return cephSignOnUnaddable.Fail("CephSignOn "+r.Object+" cannot be added: the completed apply installed no management gateway of CephCluster "+r.Cluster, "declare a mgmt-gateway service; on an installed cluster that is an input change: take back what this context owns with bootwright destroy --context <context>, then apply")
	}
	image, found := held(ImageBlockID(r.Cluster), string(api.CephCluster), r.Cluster)
	frozen := ImageRequest{}
	if found {
		if frozen, err = DecodeImageRequest(image.Request); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(frozen.Auxiliary, func(a AuxiliaryImage) bool { return a.Name == signOnImage && a.Image == r.Image }) {
		return cephSignOnUnaddable.Fail("CephSignOn "+r.Object+" cannot be added: CephCluster "+r.Cluster+" froze no container_image_oauth2_proxy equal to spec.images.oauth2_proxy in the completed apply",
			"set spec.images.oauth2_proxy of CephCluster "+r.Cluster+" before its first apply; on an installed cluster that is an input change: take back what this context owns with bootwright destroy --context <context>, then apply")
	}
	if slices.ContainsFunc(lineage.Blocks, func(b reconciliation.Block) bool {
		other, err := DecodeSignOnRequest(b.Request)
		return b.ID == added.ID || b.Kind == string(api.CephSignOn) && (err != nil || other.Cluster == r.Cluster)
	}) {
		return cephSignOnUnaddable.Fail("CephSignOn "+r.Object+" cannot be added: the completed apply already holds a sign-on", "keep one CephSignOn per cluster; to change it, take back what this context owns with bootwright destroy --context <context>, then apply")
	}
	for _, listener := range r.Restrictions {
		block, found := lineage.Block(machine.FirewallBlockID(listener.Machine))
		if !found || c.firewall == nil || !c.firewall.Planned(block, listener) {
			return cephSignOnUnaddable.Fail("CephSignOn "+r.Object+" cannot be added: the completed apply lacks the frozen source restriction for "+listener.Publisher+" on Machine/"+listener.Machine,
				"take back what this context owns with bootwright destroy --context <context>, then apply with the managed listener firewalls")
		}
	}
	return nil
}

func (SignOnCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, owned []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeSignOnRequest(block.Request)
	if err != nil || verb != reconciliation.Apply {
		return lifecycle.Unresolved{}, false
	}
	if owned == nil {
		return signOnRecorded(r, block, data)
	}
	subject := signOnSubject(r)
	return lifecycle.Unresolved{Cause: lifecycle.UnknownContradictory, Subject: subject, Reason: subject + " did not prove its oauth2-proxy daemons, the dashboard's single sign-on and the gateway's enforcement",
		Remedy: "check the oauth2-proxy daemons with ceph orch ps --daemon_type oauth2-proxy and the identity provider of OIDCProvider " + r.Provider.Name + "; the lineage's one destroy takes the sign-on back with its cluster"}, true
}

func (SignOnCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephSignOn)
}
