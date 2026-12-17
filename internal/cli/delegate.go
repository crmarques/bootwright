package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/controller/privilege"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/providers"
	"github.com/crmarques/bootwright/internal/workspace"
)

const DelegateEntry = "__bootwright_delegate"

var denied = errors.New("access.denied")

type delegation struct {
	account  privilege.Account
	audit    func(context.Context, string, string, string, string) error
	admitted bool
}

// Query sudo's policy without running either command. Never fall back to
// another execution after a session has been attempted.
func (c *command) elevate(ctx context.Context) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	route, err := c.ambientRoute()
	if err != nil {
		return err
	}
	sudo, err := privilege.QualifiedSudo()
	if err != nil {
		return denied
	}
	args := os.Args[1:]
	if canDelegate(c.path) {
		allowed := func(line []string) bool {
			probe := exec.CommandContext(ctx, sudo, append([]string{"-n", "-l", "--", exe}, line...)...)
			probe.Env = privilege.ElevationEnvironment(os.Environ())
			return probe.Run() == nil
		}
		entry := append([]string{DelegateEntry}, args...)
		if !allowed(args) && allowed(entry) {
			return syscall.Exec(sudo, append([]string{sudo, "-n", "--", exe}, entry...), privilege.ElevationEnvironment(os.Environ()))
		}
	}
	return c.superviseSudo(ctx, sudoArgv(sudo, route.Assignments(), exe, args))
}

// Keep the unprivileged parent alive so sudo associates validation with the
// same terminal and parent as the original command. The child owns cleanup
// after interruption and must be allowed to finish reporting its status.
func (c *command) superviseSudo(ctx context.Context, argv []string) error {
	child := exec.CommandContext(ctx, argv[0], argv[1:]...)
	child.Env = privilege.ElevationEnvironment(os.Environ())
	child.Stdin, child.Stdout, child.Stderr = c.In, c.Out, c.Err
	child.Cancel = func() error {
		if err := child.Process.Signal(syscall.SIGTERM); err != nil {
			return err
		}
		return os.ErrProcessDone
	}
	if err := child.Start(); err != nil {
		return err
	}
	refresh, stop := context.WithCancel(ctx)
	stopped := make(chan bool, 1)
	go func() { stopped <- privilege.RefreshSudo(refresh, argv[0]) }()
	err := child.Wait()
	stop()
	if <-stopped && c.output == "text" && c.Err != nil {
		fmt.Fprintln(c.Err, "  ! Local sudo credential refresh stopped. The command continued.")
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return err
	}
	c.elevated = true
	c.code = child.ProcessState.ExitCode()
	if status, ok := child.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		c.code = 128 + int(status.Signal())
	}
	return nil
}

// A NAME=value argument is an assignment only before the option terminator.
func sudoArgv(sudo string, assignments []string, exe string, args []string) []string {
	argv := append([]string{sudo}, assignments...)
	return append(append(argv, "--", exe), args...)
}

func (a App) RunDelegated(ctx context.Context, account privilege.Account, args []string) int {
	if os.Geteuid() != 0 || account.SudoParentPID <= 1 || account.SudoParentPID != os.Getppid() || account.UID == 0 || account.Name != a.Store.Account || a.Controller == nil {
		fmt.Fprintln(a.Err, denied)
		return 255
	}
	a.delegate = &delegation{account: account, audit: a.Controller.AuditSession}
	return a.Run(ctx, args)
}

// Resolve all subjects, even after finding a match. A broken name service
// or stale entry makes the policy unusable for this invocation.
func (d *delegation) filter(doc api.Object) (api.Object, error) {
	spec, ok := doc.Spec.(*api.SessionAccessPolicySpec)
	if !ok {
		return api.Object{}, denied
	}
	result := &api.SessionAccessPolicySpec{Grants: []api.SessionGrant{}}
	for _, g := range spec.Grants {
		match := false
		for _, s := range g.Subjects {
			if s.User != "" {
				u, err := user.Lookup(s.User)
				if err != nil {
					return api.Object{}, denied
				}
				match = match || u.Uid == strconv.Itoa(d.account.UID) && u.Username == d.account.Name
			} else {
				group, err := user.LookupGroup(s.Group)
				if err != nil {
					return api.Object{}, denied
				}
				id, err := strconv.ParseUint(group.Gid, 10, 32)
				if err != nil {
					return api.Object{}, denied
				}
				match = match || slices.Contains(d.account.Groups, uint32(id))
			}
		}
		if match {
			result.Grants = append(result.Grants, g)
		}
	}
	doc.Spec = result
	return doc, nil
}

func allows(g api.SessionGrant, remote string, args []string) bool {
	if g.RemoteUser != remote {
		return false
	}
	if len(args) == 0 {
		return g.RSH != nil
	}
	return g.Exec != nil && slices.ContainsFunc(g.Exec.Commands, func(v []string) bool { return slices.Equal(v, args) })
}

func member(o api.Object, name string) bool {
	switch s := o.Spec.(type) {
	case *api.MachineSpec:
		return o.Metadata.Name == name
	case api.MemberMachiner:
		return slices.Contains(s.MemberMachines(), name)
	}
	return false
}

// Request hashes cover effective specs and static dependencies. Fetch
// metadata separately because labels can change without a native write.
func (c *command) admissionEvidence(ctx context.Context, active workspace.Context, b *blueprint.Admission) (map[string]api.Object, error) {
	state, err := active.Records()
	if err != nil {
		return nil, denied
	}
	graph, err := plan.Build(b, nil, false)
	if err != nil {
		return nil, denied
	}
	packages, err := c.Store.Packages()
	if err != nil {
		return nil, denied
	}
	pins, err := active.Hosts()
	if err != nil {
		return nil, denied
	}
	previous := map[string]map[string]api.Object{}
	proof := map[string]api.Object{}
	for _, step := range graph.Steps {
		kind, _, _ := strings.Cut(step.ID, "/")
		if k := api.Kind(kind); k != api.Machine && !k.HasMemberMachines() {
			continue
		}
		r := state.Records[step.ID]
		if r.Object != step.ID || r.Commit == "" || r.Identity == "" || r.Outcome != "done" || r.Action != step.Action {
			continue
		}
		if kind == string(api.OpenShiftCluster) {
			if !providers.VerifiedMembership(active, b, graph, state, step) {
				continue
			}
		} else if r.Request != step.Request || r.Immutable != step.Immutable {
			continue
		}
		if previous[r.Commit] == nil {
			files, err := active.Files(ctx, r.Commit)
			if err != nil {
				return nil, denied
			}
			snapshot, err := blueprint.Resolve(ctx, files, packages)
			if err != nil {
				return nil, denied
			}
			previous[r.Commit] = map[string]api.Object{}
			for _, o := range snapshot.Objects {
				previous[r.Commit][o.Identity()] = o
			}
		}
		if o, ok := previous[r.Commit][step.ID]; ok {
			if m, isMachine := o.Spec.(*api.MachineSpec); isMachine && m.OS.Provided != nil {
				pin, exists := pins.Find(o.Metadata.Name)
				if !exists || pin.Fingerprint != r.Identity {
					continue
				}
			}
			if kind == string(api.OpenShiftCluster) {
				// VerifiedMembership proved every node, including additions
				// after the installation commit. Keep the applied labels.
				for _, current := range b.Objects {
					if current.Identity() == step.ID {
						o.Spec = current.Spec
						break
					}
				}
			}
			proof[step.ID] = o
		}
	}
	return proof, nil
}

func (c *command) admit(ctx context.Context, active workspace.Context, b *blueprint.Admission, names, args []string) error {
	d := c.delegate
	approved := map[string]string{}
	if err := c.checkGrants(ctx, active, b, d, names, args, approved); err != nil {
		return err
	}
	for _, name := range names {
		if err := d.audit(ctx, c.path, name, approved[name], "admitted"); err != nil {
			return denied
		}
	}
	d.admitted = true
	return nil
}

func (c *command) checkGrants(ctx context.Context, active workspace.Context, b *blueprint.Admission, d *delegation, names, args []string, approved map[string]string) error {
	doc, err := c.Store.Policy(active)
	if err != nil {
		return denied
	}
	doc, err = d.filter(doc)
	if err != nil {
		return denied
	}
	spec := doc.Spec.(*api.SessionAccessPolicySpec)
	if _, err = validateGrants(spec, b.Objects); err != nil {
		return denied
	}
	evidence, err := c.admissionEvidence(ctx, active, b)
	if err != nil {
		return err
	}
	for _, name := range names {
		c.deniedTarget = name
		machine := evidence["Machine/"+name]
		m, ok := machine.Spec.(*api.MachineSpec)
		if !ok || m.Access != nil && m.Access.Local != nil {
			return denied
		}
		host, err := providers.SSHContact(name, m, b.Objects)
		if err != nil {
			return denied
		}
		clusterOK := c.path == "access check" || strings.HasPrefix(c.path, "machine ")
		for _, o := range b.Objects {
			if o.Kind == api.Machine || !member(o, name) {
				continue
			}
			// A cluster's membership can select the node or supply its key.
			if !member(evidence[o.Identity()], name) {
				return denied
			}
			if o.Metadata.Name == c.name {
				clusterOK = true
			}
		}
		if !clusterOK {
			return denied
		}
	search:
		for _, g := range spec.Grants {
			if !allows(g, host.User, args) {
				continue
			}
			for _, target := range g.Targets {
				for _, o := range b.Objects {
					old, exists := evidence[o.Identity()]
					if exists && target.Matches(o) && target.Matches(old) && member(o, name) && member(old, name) {
						approved[name] = g.Name
						break search
					}
				}
			}
		}
		if approved[name] == "" {
			return denied
		}
	}

	return nil
}

func (c *command) accessCheck(ctx context.Context) error {
	u, err := user.Lookup(c.user)
	if err != nil {
		return denied
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil || uid <= 0 {
		return denied
	}
	groups, err := u.GroupIds()
	if err != nil {
		return denied
	}
	d := &delegation{account: privilege.Account{Name: u.Username, UID: uid}}
	for _, g := range groups {
		id, err := strconv.ParseUint(g, 10, 32)
		if err != nil {
			return denied
		}
		d.account.Groups = append(d.account.Groups, uint32(id))
	}
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	if err = active.RequireActive(); err != nil {
		return err
	}
	b, _, err := c.load(ctx)
	if err != nil {
		return err
	}
	approved := map[string]string{}
	if err = c.checkGrants(ctx, active, b, d, []string{c.name}, c.argv, approved); err != nil {
		return err
	}
	c.result = map[string]any{"user": u.Username, "machine": c.name, "action": c.action, "grant": approved[c.name], "allowed": true}
	return nil
}
