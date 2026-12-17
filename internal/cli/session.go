package cli

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/runner"
)

// A supplied key must never silently fall back to the lifecycle key.
func (c *command) readSSHKey(ctx context.Context) ([]byte, error) {
	key, err := c.Reader.ReadPrivate(ctx, c.sshID)
	if err != nil || len(key) == 0 {
		clear(key)
		return nil, diagnostics.ErrAccessNotReady.Detail("cannot read --ssh-id-file. Supply a nonempty owner-only SSH private key file.")
	}
	return key, nil
}

func isSession(path string) bool {
	switch path {
	case "machine rsh", "machine exec", "cluster rsh", "cluster exec", "cluster oc", "cluster kubectl":
		return true
	}
	return false
}

func clientArgs(args []string) error {
	refused := invalid("supply a client verb without configuration, credential or endpoint overrides")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || slices.Contains([]string{"login", "logout", "config", "plugin"}, args[0]) {
		return refused
	}
	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		if strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "s") {
			return refused
		}
		switch strings.ReplaceAll(flag, "_", "-") {
		case "--kubeconfig", "--context", "--cluster", "--user", "--server", "--token", "--username", "--password", "--client-certificate", "--client-key", "--certificate-authority", "--insecure-skip-tls-verify", "--tls-server-name", "--proxy-url", "--cache-dir", "--as", "--as-group", "--as-uid", "--as-user-extra", "--kuberc", "--profile-output", "--log-file":
			return refused
		}
	}
	return nil
}

func clusterNodes(b *blueprint.Admission, name, nodes string, client bool) ([]string, error) {
	var domain, first string
	var members []string
	var matches int
	for _, o := range b.Objects {
		if env, ok := o.Spec.(*api.EnvironmentSpec); ok {
			domain = cmp.Or(env.Domains.Machines, env.Domains.Base)
		}
		if o.Metadata.Name != name {
			continue
		}
		switch s := o.Spec.(type) {
		case *api.OpenShiftClusterSpec:
			matches++
			for _, n := range s.Nodes {
				members = append(members, n.MachineRef)
			}
		case *api.CephClusterSpec:
			if client {
				return nil, errors.New("access.not-applicable")
			}
			matches++
			first = s.Topology.BootstrapMachineRef
			for _, h := range s.Topology.Hosts {
				members = append(members, h.MachineRef)
			}
		}
	}
	if matches == 0 {
		return nil, errors.New("cli.unknown-object: cluster")
	}
	if matches != 1 || len(members) == 0 {
		return nil, errors.New("access.target-not-found")
	}
	if nodes == "" {
		return []string{cmp.Or(first, slices.Min(members))}, nil
	}
	var selected []string
	for _, n := range strings.Split(nodes, ",") {
		target := n
		if !slices.Contains(members, n) && domain != "" {
			target = strings.TrimSuffix(n, "."+domain)
		}
		if !slices.Contains(members, target) || slices.Contains(selected, target) {
			return nil, errors.New("access.target-not-found")
		}
		selected = append(selected, target)
	}
	return selected, nil
}

var sessionUser = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]*$`)

func (c *command) session(ctx context.Context) error {
	if c.output != "text" {
		return invalid("sessions require text output")
	}
	if c.sshUser != "" && !sessionUser.MatchString(c.sshUser) {
		return invalid("invalid --ssh-user")
	}
	if strings.HasSuffix(c.path, " rsh") && strings.Contains(c.name+c.node, ",") {
		return invalid("select one shell target")
	}
	client := c.path == "cluster oc" || c.path == "cluster kubectl"
	if client {
		if err := clientArgs(c.argv); err != nil {
			return err
		}
	}
	var release func()
	if c.delegate != nil {
		active, err := c.Store.Open(c.context)
		if err != nil {
			return denied
		}
		release, err = active.Maintenance()
		if err != nil {
			return denied
		}
		defer func() {
			if release != nil {
				release()
			}
		}()
		if active.RequireActive() != nil {
			return denied
		}
		c.context = active.Name
	} else {
		active, err := c.Store.Open(c.context)
		if err != nil {
			return err
		}
		if err = active.RequireActive(); err != nil {
			return err
		}
		c.context = active.Name
	}
	var names []string
	var b *blueprint.Admission
	var err error
	if strings.HasPrefix(c.path, "machine ") {
		c.kind = string(api.Machine)
		var scope *api.TargetSet
		b, _, scope, err = c.selected(ctx)
		if err != nil {
			return err
		}
		for _, o := range b.Objects {
			if scope.Matches(o) {
				names = append(names, o.Metadata.Name)
			}
		}
	} else {
		if c.name == "" || strings.Contains(c.name, ",") {
			return invalid("select one cluster")
		}
		b, _, err = c.load(ctx)
		if err != nil {
			return err
		}
		names, err = clusterNodes(b, c.name, c.node, client)
		if err != nil {
			return err
		}
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	stream := runner.Streams{In: c.In, Out: c.Out, Err: c.Err}
	if client {
		tool, err := providers.SessionCluster(c.Store, active, b, c.name, strings.TrimPrefix(c.path, "cluster "))
		if err != nil {
			return err
		}
		c.code, err = tool.Session(ctx, c.argv, stream)
		return err
	}
	var key []byte
	if c.sshID != "" {
		key, err = c.readSSHKey(ctx)
		if err != nil {
			return err
		}
		defer clear(key)
	}
	args := c.argv
	if c.sudo {
		args = append([]string{"/usr/bin/sudo", "-n", "--"}, args...)
	}
	if c.delegate != nil {
		c.notes = nil
		if err = c.admit(ctx, active, b, names, args); err != nil {
			return err
		}
	}
	hosts, err := providers.SessionHosts(active, b, names, c.sshUser, key)
	if err != nil {
		return err
	}
	if release != nil {
		release()
		release = nil
	}
	c.code, err = runner.Sessions(ctx, hosts, args, stream)
	return err
}
