package providers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

// The administrator creates only the namespace and its narrowly scoped
// account. Each guest mutation gets its own short-lived service token.
func (h *virtHost) account() string { return "bootwright-" + digest([]string{h.owner, h.name})[:16] }
func (h *virtHost) grantObjects() []object {
	k := h.provider.KubeVirt
	ns, account := k.Namespace, h.account()
	mark := digest([]string{h.owner, h.name})
	create := func(version, kind, name string) object {
		m := object{"name": name, "annotations": object{"bootwright.io/owner": mark}}
		if kind != "Namespace" {
			m["namespace"] = ns
		}
		return object{"apiVersion": version, "kind": kind, "metadata": m}
	}
	namespace := create("v1", "Namespace", ns)
	if k.NamespaceSource == "existing" {
		delete(metadata(namespace), "annotations")
	}
	if len(k.NamespaceLabels) > 0 {
		metadata(namespace)["labels"] = k.NamespaceLabels
	}
	sa := create("v1", "ServiceAccount", account)
	sa["automountServiceAccountToken"] = false
	const rbac = "rbac.authorization.k8s.io"
	role := create(rbac+"/v1", "Role", account)
	role["rules"] = []object{
		{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "resourceNames": []string{account}, "verbs": []string{"get"}},
		{"apiGroups": []string{""}, "resources": []string{"persistentvolumeclaims", "pods"}, "verbs": []string{"list", "get"}},
		{"apiGroups": []string{"kubevirt.io"}, "resources": []string{"virtualmachines"}, "verbs": []string{"create", "get", "list", "delete"}},
		{"apiGroups": []string{"kubevirt.io"}, "resources": []string{"virtualmachineinstances"}, "verbs": []string{"get", "list"}},
		{"apiGroups": []string{"cdi.kubevirt.io"}, "resources": []string{"datavolumes"}, "verbs": []string{"get", "list", "delete"}},
	}
	binding := create(rbac+"/v1", "RoleBinding", account)
	binding["roleRef"] = object{"apiGroup": rbac, "kind": "Role", "name": account}
	binding["subjects"] = []object{{"kind": "ServiceAccount", "name": account, "namespace": ns}}
	out := []object{namespace, sa, role, binding}
	if len(h.spread) == 0 {
		return out
	}
	var names []string
	for machine := range h.spread {
		names = append(names, h.vmName(machine))
	}
	slices.Sort(names)
	role["rules"] = append(role["rules"].([]object),
		object{"apiGroups": []string{"kubevirt.io"}, "resources": []string{"virtualmachines"}, "resourceNames": names, "verbs": []string{"patch"}},
		object{"apiGroups": []string{"subresources.kubevirt.io"}, "resources": []string{"virtualmachines/start", "virtualmachines/stop", "virtualmachines/restart"}, "resourceNames": names, "verbs": []string{"update"}},
		object{"apiGroups": []string{"cdi.kubevirt.io"}, "resources": []string{"datavolumes"}, "verbs": []string{"create"}},
		object{"apiGroups": []string{"upload.cdi.kubevirt.io"}, "resources": []string{"uploadtokenrequests"}, "verbs": []string{"create"}})
	for _, read := range []struct{ namespace, group, resource, name string }{{"", "cdi.kubevirt.io", "cdiconfigs", "config"}, {"openshift-config-managed", "", "configmaps", "default-ingress-cert"}} {
		kind := "Role"
		if read.namespace == "" {
			kind = "ClusterRole"
		}
		id := account + "-upload"
		viewer := create(rbac+"/v1", kind, id)
		link := create(rbac+"/v1", kind+"Binding", id)
		for _, o := range []object{viewer, link} {
			if read.namespace == "" {
				delete(metadata(o), "namespace")
			} else {
				metadata(o)["namespace"] = read.namespace
			}
		}
		viewer["rules"] = []object{{"apiGroups": []string{read.group}, "resources": []string{read.resource}, "resourceNames": []string{read.name}, "verbs": []string{"get"}}}
		link["roleRef"] = object{"apiGroup": rbac, "kind": kind, "name": id}
		link["subjects"] = binding["subjects"]
		out = append(out, viewer, link)
	}
	return out
}
func (h *virtHost) TrustSource() string {
	k := h.provider.KubeVirt
	if k.HostClusterRef == "" {
		return ""
	}
	return "OpenShiftCluster/" + k.HostClusterRef + "/namespaces/" + k.Namespace + "/serviceaccounts/" + h.account()
}
func (h *virtHost) grants(ctx context.Context, c cluster, create bool) ([]engine.Receipt, error) {
	var receipts []engine.Receipt
	for _, want := range h.grantObjects() {
		ref := resource(want)
		got, err := c.get(ctx, ref)
		if err != nil {
			return nil, err
		}
		if got == nil {
			if ref.Kind == "Namespace" && h.provider.KubeVirt.NamespaceSource == "existing" {
				return nil, hostNotReady
			}
			if !create {
				return receipts, nil
			}
			data, err := json.Marshal(want)
			if err != nil {
				return nil, err
			}
			if _, err = c.Command(ctx, data, "create", "-f", "-", "-o", "json"); err != nil {
				return nil, err
			}
			got, err = c.get(ctx, ref)
			if err != nil || got == nil {
				return nil, hostNotReady
			}
		}
		if !sameContent(got, want) || (ref.Kind == "Role" && digest(got["rules"]) != digest(want["rules"])) {
			return nil, diagnostics.ErrForeign
		}
		receipts = append(receipts, engine.Receipt{Kind: ref.Kind, Name: keyOf(ref), UID: uid(got), Basis: c.id})
	}
	return receipts, nil
}

func (h *virtHost) managedConfig(ctx context.Context, write bool) ([]byte, func(), error) {
	return h.issueConfig(ctx, write, "20m")
}

// The returned release deletes the Secret that the token is bound to.
func (h *virtHost) issueConfig(ctx context.Context, write bool, duration string) ([]byte, func(), error) {
	k := h.provider.KubeVirt
	c, err := h.runtime.access(ctx, k.HostClusterRef)
	if err != nil {
		return nil, noRelease, err
	}
	admin, err := h.runtime.produced("OpenShiftCluster/"+k.HostClusterRef, "kubeconfig")
	if err != nil || !write {
		return admin, noRelease, err
	}
	receipts, err := h.grants(ctx, c, false)
	if err != nil || len(receipts) != len(h.grantObjects()) || !slices.Equal(receipts, h.grantPins) {
		return nil, noRelease, diagnostics.ErrIdentityMismatch
	}
	system, err := c.get(ctx, api.ResourceCheck{Kind: "Namespace", APIVersion: "v1", Name: "kube-system"})
	if err != nil || uid(system) != h.pin.Cluster || receipts[0].UID != h.pin.Namespace {
		return nil, noRelease, diagnostics.ErrIdentityMismatch
	}
	token, release, err := h.mint(ctx, c, duration)
	if err != nil {
		return nil, noRelease, err
	}
	config, err := delegatedConfiguration(admin, token)
	if err != nil {
		release()
		return nil, noRelease, err
	}
	return config, release, nil
}
func delegatedConfiguration(admin, token []byte) ([]byte, error) {
	var config object
	value := strings.TrimSpace(string(token))
	if value == "" || strings.ContainsAny(value, " \n\r\t") || yaml.Unmarshal(admin, &config) != nil {
		return nil, hostNotReady
	}
	user := textField(config, "users[0].name")
	if user == "" {
		return nil, hostNotReady
	}
	config["users"] = []object{{"name": user, "user": object{"token": value}}}
	return json.Marshal(config)
}

func (h *virtHost) prepare(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	k := h.provider.KubeVirt
	c, err := h.runtime.access(ctx, k.HostClusterRef)
	if err != nil {
		return engine.Observation{}, err
	}
	if s.Action == "destroy" {
		return h.retiring(ctx, c, s, r)
	}
	grants, err := h.grants(ctx, c, false)
	if err != nil {
		return engine.Observation{}, err
	}
	if len(r.Receipts) > 0 && !slices.Equal(r.Receipts, grants) {
		return engine.Observation{}, diagnostics.ErrIdentityMismatch
	}
	if len(grants) != len(h.grantObjects()) {
		existingNamespace := k.NamespaceSource == "existing" && len(grants) == 1 && grants[0].Kind == "Namespace"
		if r.Outcome == "" && len(grants) != 0 && !existingNamespace {
			return engine.Observation{State: "foreign"}, nil
		}
		return engine.Observation{State: "absent", Stopped: true, Pin: c.id, RetrySafe: true}, nil
	}
	h.grantPins = grants
	o, err := h.prove(ctx, s, r)
	if err != nil || grants[0].UID != h.pin.Namespace {
		return engine.Observation{}, hostNotReady
	}
	o.Pin = c.id
	o.Receipts = grants
	return o, nil
}

func (h *virtHost) placement(objects []api.Object) {
	h.spread = map[string]string{}
	h.required = map[string]bool{}
	for _, o := range objects {
		spec, ok := o.Spec.(*api.OpenShiftClusterSpec)
		if !ok {
			continue
		}
		counts := map[string]int{}
		for _, node := range spec.Nodes {
			m, ok := h.machines[node.MachineRef]
			if !ok || m.Hardware == nil || m.Hardware.ProviderRef != h.name {
				continue
			}
			h.spread[node.MachineRef] = digest([]string{h.owner, o.Metadata.Name, node.Role})[:32]
			if spec.Placement == nil {
				continue
			}
			for _, rule := range spec.Placement.Spread {
				if rule.Role == node.Role && rule.Across == "host" && rule.Enforcement == "required" {
					h.required[node.MachineRef] = true
					counts[rule.Role]++
					h.minNodes = max(h.minNodes, counts[rule.Role])
				}
			}
		}
	}
}
