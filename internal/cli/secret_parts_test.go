package cli

import (
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Proves: SECRETS-22
//
// `secrets set --of` accepts exactly the produced parts of each kind, and a
// kind with one part needs no --part.
func TestSecretSpecProducedParts(t *testing.T) {
	install := &api.MachineSpec{}
	install.OS.Install = &api.MachineInstall{ProfileRef: "profile"}
	objects := map[api.Kind]any{
		api.OpenShiftCluster: &api.OpenShiftClusterSpec{},
		api.CephCluster:      &api.CephClusterSpec{},
		api.CephClient:       &api.CephClientSpec{},
		api.Machine:          install,
		api.CephPool:         &api.CephPoolSpec{},
	}
	for _, tc := range []struct {
		kind    api.Kind
		part    string
		want    string
		refused bool
	}{
		{kind: api.OpenShiftCluster, part: "kubeconfig", want: "kubeconfig"},
		{kind: api.OpenShiftCluster, part: "kubeadmin-password", want: "kubeadmin-password"},
		{kind: api.OpenShiftCluster, part: "installer-state", want: "installer-state"},
		{kind: api.OpenShiftCluster, refused: true},
		{kind: api.OpenShiftCluster, part: "key", refused: true},
		{kind: api.CephCluster, part: "admin-keyring", want: "admin-keyring"},
		{kind: api.CephCluster, part: "admin-config", want: "admin-config"},
		{kind: api.CephCluster, refused: true},
		{kind: api.CephClient, want: "key"},
		{kind: api.CephClient, part: "key", want: "key"},
		{kind: api.CephClient, part: "other", refused: true},
		{kind: api.Machine, want: "ssh-host-keys"},
		{kind: api.Machine, part: "ssh-host-keys", want: "ssh-host-keys"},
		{kind: api.Machine, part: "other", refused: true},
		{kind: api.CephPool, part: "key", refused: true},
	} {
		spec := objects[tc.kind]
		o := api.Object{Kind: tc.kind, Metadata: api.Metadata{Name: "x"}, Spec: spec}
		c := &command{}
		c.of, c.part = o.Identity(), tc.part
		name, got, err := c.secretSpec([]api.Object{o})
		if tc.refused {
			if err == nil {
				t.Errorf("%s --part %q accepted", tc.kind, tc.part)
			}
			continue
		}
		if err != nil || name != o.Identity()+"/"+tc.want || got.Type != "opaque" || len(got.Parts) != 1 || got.Parts[0] != tc.want {
			t.Errorf("%s --part %q: name %q spec %+v err %v, want part %q", tc.kind, tc.part, name, got, err, tc.want)
		}
	}
	plain := &api.MachineSpec{}
	o := api.Object{Kind: api.Machine, Metadata: api.Metadata{Name: "x"}, Spec: plain}
	c := &command{}
	c.of, c.part = o.Identity(), "ssh-host-keys"
	if _, _, err := c.secretSpec([]api.Object{o}); err == nil {
		t.Error("a Machine without OS.Install accepts ssh-host-keys")
	}
}
