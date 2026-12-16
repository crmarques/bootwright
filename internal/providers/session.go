package providers

import (
	"errors"
	"fmt"
	"slices"

	"golang.org/x/crypto/ssh"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

func loginKey(name string, m *api.MachineSpec, objects []api.Object) string {
	if m.Access != nil && m.Access.SSH != nil {
		return m.Access.SSH.KeyPairRef
	}
	for _, o := range objects {
		switch s := o.Spec.(type) {
		case *api.EnvironmentSpec:
			if m.OS.Install != nil && s.RemoteMachinesAccessKey != nil {
				return s.RemoteMachinesAccessKey.KeyPairRef
			}
		case *api.OpenShiftClusterSpec:
			if m.OS.ClusterInstalled != nil && slices.ContainsFunc(s.Nodes, func(n api.OpenShiftNode) bool { return n.MachineRef == name }) {
				return s.Install.NodeSSH.KeyPairRef
			}
		}
	}
	return ""
}

// SessionHosts snapshots all credentials before opening a connection. A broken
// pin or an absent key on one member therefore blocks the whole selection.
func SessionHosts(active workspace.Context, b *blueprint.Admission, names []string, user string, identity []byte) (map[string]runner.SSH, error) {
	pins := map[string]string{}
	if len(identity) == 0 {
		k, err := active.Keyring()
		if err != nil {
			return nil, err
		}
		for name := range k {
			pins[name] = k.Current(name).ID
		}
	}
	rt := newRuntime(active, b, &engine.Operation{SecretVersions: pins})
	hosts := map[string]runner.SSH{}
	for _, name := range names {
		host, err := rt.machine(name)
		if errors.Is(err, runner.InvalidAccess) {
			return nil, fmt.Errorf("%w: Machine/%s — verify the declared SSH address and port", runner.InvalidAccess, name)
		}
		if errors.Is(err, runner.Untrusted) {
			return nil, fmt.Errorf("%w: Machine/%s — verify the SSH host key independently before using machine trust", runner.Untrusted, name)
		}
		if err != nil {
			return nil, err
		}
		if user != "" {
			host.User = user
		}
		key := identity
		if len(key) == 0 {
			key, err = host.PrivateKey()
			if err != nil || len(key) == 0 {
				return nil, fmt.Errorf("%w: Machine/%s — the lifecycle SSH private key is unavailable. Check the referenced key pair in this context", runner.InvalidAccess, name)
			}
		}
		if _, err = ssh.ParsePrivateKey(key); err != nil {
			source := "the lifecycle SSH key"
			if len(identity) > 0 {
				source = "the supplied SSH key"
			}
			return nil, fmt.Errorf("%w: Machine/%s — %s must be a valid unencrypted private key", runner.InvalidAccess, name, source)
		}
		host.PrivateKey = func() ([]byte, error) { return key, nil }
		hosts[name] = host
	}
	return hosts, nil
}

func SessionCluster(store workspace.Store, active workspace.Context, b *blueprint.Admission, name, tool string) (runner.Cluster, error) {
	id := "OpenShiftCluster/" + name
	rt := newRuntime(active, b, &engine.Operation{})
	rt.store = store
	binary, err := rt.clusterTool(name, tool)
	if err != nil {
		return runner.Cluster{}, diagnostics.ErrContentUnavailable
	}
	endpoint, ok := delivery.TargetFact(b, rt.index[id], "apiUrl")
	if !ok {
		return runner.Cluster{}, fmt.Errorf("%w: %s — cannot resolve the declared API endpoint", runner.InvalidAccess, id)
	}
	k, err := active.Keyring()
	if err != nil {
		return runner.Cluster{}, err
	}
	ref := id + "/kubeconfig"
	data, _, err := credentials(active, map[string]string{ref: k.Current(ref).ID})(ref, "")
	if err != nil || len(data["kubeconfig"]) == 0 {
		return runner.Cluster{}, fmt.Errorf("%w: %s — the administrator kubeconfig is unavailable. Check provisioning status or restore the saved kubeconfig", runner.InvalidAccess, id)
	}
	client, err := runner.OpenCluster(data["kubeconfig"], endpoint, binary)
	if errors.Is(err, runner.InvalidAccess) {
		return runner.Cluster{}, fmt.Errorf("%w: %s — check that the administrator kubeconfig contains one context for the declared API endpoint", runner.InvalidAccess, id)
	}
	return client, err
}
