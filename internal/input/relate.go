package input

import (
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/yamltext"
)

const groupsInvalid = "groups.invalid"

// relation is one rule between objects that a core spec states. To add one, write its function and put it into the
// list. It only sees objects that passed every earlier stage. It does not run when an object of a kind in reads
// failed one, so it never blames a good object for a missing one.
type relation struct {
	rule  string
	code  string
	reads string // kinds, apart by blanks
	check func(m *loader, say say)
}

// say reports that a field of an object breaks the rule.
type say func(o *Object, path, format string, args ...any)

var relations = []relation{
	{"OBJECTS-8", invalid, "KubernetesCluster StorageCluster", clusterNames},
	{"MACHINES-9", invalid, "Machine", oneController},
	{"MACHINES-15", invalid, "", ownMACAddresses},
	{"MACHINES-57", invalid, "MachineProvider BareMetalHost", sortOfProvider},
	{"SAFETY-12", "safety.duplicate", "Machine BareMetalHost", physicalOnce},
	{"SAFETY-89", "safety.whole-machine", "", wholeMachine},
	{"DISKS-11", invalid, "", clusterDisks},
	{"TRUST-39", invalid, "", hostKeys},
	{"PROVIDERS-2", invalid, "", attachments},
	{"PROVIDERS-10", invalid, "MachineProvider", hardwareLogin},
	{"PROVIDERS-67", invalid, "MachineProvider BareMetalHost", onlyAttachment},
	{"CLUSTERS-1", invalid, "", oneCluster},
	{"CLUSTERS-2", invalid, "KubernetesCluster StorageCluster Machine", members},
	{"CLUSTERS-4", invalid, "Environment KubernetesCluster Machine", hostNames},
	{"CLUSTERS-33", invalid, "Machine Network MachineNetworkConfig", clusterEndpoints},
	{"SERVICES-44", invalid, "ArtifactServer", namedEndpoint},
	{"SERVICES-78", invalid, "Machine", artifactHost},
	{"SECRETS-14", invalid, "Secret", issuers},
	{"SECRETS-20", invalid, "Secret", authorities},
	{"SECRETS-114", invalid, "Secret", filledSecrets},
	{"GROUPS-1", groupsInvalid, "", groupMembers},
	{"GROUPS-3", groupsInvalid, "AddonBinding ClusterGroup GitOpsEngine KubernetesCluster", workloads},
	{"GROUPS-13", groupsInvalid, "AddonBinding ClusterGroup GitOpsEngine GitRepository KubernetesCluster", placedGroups},
	{"GIT-4", "git.invalid", "AddonBinding ClusterGroup KubernetesCluster", serverBinding},
	{"GIT-37", "git.invalid", "AddonBinding ClusterGroup KubernetesCluster", applicationNames},
	{"GIT-40", "git.invalid", "AddonBinding", contentPaths},
	{"GIT-88", "git.invalid", "GitRepository GitServer", repositories},
	{"BINDINGS-38", bindingsInvalid, "AddonBinding GitOpsEngine KubernetesCluster", gitTargets},
	{"ENGINE-5", "engine.invalid", "AddonBinding", engineBinding},
	{"ENGINE-6", "engine.invalid", "AddonBinding GitOpsEngine KubernetesCluster", oneEngine},
	{"ENGINE-46", "engine.invalid", "", limits},
	{"ENGINE-60", "engine.invalid", "AddonBinding GitOpsEngine GitRepository", engineRepositories},
	{"NETWORKS-1", networksInvalid, "", hasRange},
	{"NETWORKS-2", networksInvalid, "", firstOfRange},
	{"NETWORKS-3", networksInvalid, "", gateways},
	{"NETWORKS-6", networksInvalid, "", separateNetworks},
	{"NETWORKS-7", networksInvalid, "Network", addressInNetwork},
	{"NETWORKS-11", networksInvalid, "Network MachineNetworkConfig", vlanIDs},
	{"NETWORKS-12", networksInvalid, "Network MachineNetworkConfig MachineProvider BareMetalHost", carriedNetworks},
	{"NETWORKS-13", networksInvalid, "Network MachineNetworkConfig MachineProvider BareMetalHost", bondPorts},
	{"NETWORKS-15", networksInvalid, "Network MachineNetworkConfig", frameSizes},
	{"NETWORKS-16", networksInvalid, "MachineNetworkConfig", installAddresses},
	{"NETWORKS-18", networksInvalid, "MachineNetworkConfig", installFamily},
	{"NETWORKS-19", networksInvalid, "Network MachineNetworkConfig", nextHops},
	{"NETWORKS-22", networksInvalid, "", noStaticAddress},
	{"NETWORKS-23", networksInvalid, "MachineNetworkConfig", noDynamicAddress},
	{"NETWORKS-24", networksInvalid, "MachineNetworkConfig BareMetalHost", portNames},
	{"NETWORKS-26", networksInvalid, "", nameServers},
	{"NETWORKS-29", networksInvalid, "Network", clusterRanges},
	{"NETWORKS-35", networksInvalid, "Machine Network KubernetesCluster", uniqueAddresses},
	{"NETWORKS-40", networksInvalid, "", defaultRoutes},
	{"NETWORKS-43", networksInvalid, "", directDestinations},
	{"NETWORKS-45", networksInvalid, "AddonBinding Network", rangesInNetwork},
	{"NETWORKS-45", networksInvalid, "AddonBinding Network KubernetesCluster StorageCluster Machine BareMetalHost MachineProvider", rangesAtMembers},
	{"NETWORKS-46", networksInvalid, "AddonBinding Network", freeRanges},
	{"NETWORKS-47", networksInvalid, "AddonBinding Network", separateRanges},
}

// relate is stage 6.
func (l *loader) relate() {
	for _, r := range relations {
		if slices.ContainsFunc(strings.Fields(r.reads), func(kind string) bool { return l.failed[kind] }) {
			continue
		}
		r.check(l, func(o *Object, path, format string, args ...any) {
			e := o.Wrong(path, r.code, format, args...)
			e.Detail = append(e.Detail, "Rule "+r.rule+".")
			l.add(e)
		})
	}
}

// once reports each object after the first that has the same value.
func once(first map[string]*Object, value string, o *Object, report func(other *Object)) {
	if value == "" {
		return
	}
	if other := first[value]; other != nil {
		report(other)
		return
	}
	first[value] = o
}

func (m *Model) clusters() []*Object { return m.Objects("KubernetesCluster", "StorageCluster") }

// nodes gives the Machine of each member of a cluster, by the path of its reference.
func (m *Model) nodes(cluster *Object) []Reference {
	return slices.DeleteFunc(slices.Clone(cluster.References), func(r Reference) bool {
		return !strings.HasPrefix(r.Path, "spec.nodes[") || !strings.HasSuffix(r.Path, "].machineRef")
	})
}

// refers gives the object that a reference at a path names, or nil.
func (o *Object) refers(path string) *Object {
	for _, r := range o.References {
		if r.Path == path {
			return r.Object
		}
	}
	return nil
}

func clusterNames(m *loader, say say) {
	for _, o := range m.Objects("StorageCluster") {
		if other := m.Object("KubernetesCluster", o.Name); other != nil {
			say(o, "metadata.name", "`%s` has the same name, and a cluster gives a DNS domain its name", other.ID())
		}
	}
}

func oneController(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects("Machine") {
		if o.Get("spec.access.local") != nil {
			once(first, "controller", o, func(other *Object) {
				say(o, "spec.access.local", "`%s` is already the controller, and there is only one", other.ID())
			})
		}
	}
}

// macAddresses gives the MAC addresses that an object declares, by their path.
func macAddresses(o *Object) map[string]string {
	at, _ := o.hardware()
	found := map[string]string{}
	for i, nic := range o.list(at) {
		if mac, _ := nic["macAddress"].(string); mac != "" {
			found[yamltext.Item(at, i)+".macAddress"] = mac
		}
	}
	return found
}

func ownMACAddresses(m *loader, say say) {
	for _, o := range m.Objects("Machine", "BareMetalHost") {
		first := map[string]*Object{}
		for _, at := range sorted(macAddresses(o)) {
			once(first, macAddresses(o)[at], o, func(*Object) { say(o, at, "another port of the same machine has this MAC address") })
		}
	}
}

func sortOfProvider(m *loader, say say) {
	for _, o := range m.Objects("Machine", "BareMetalHost") {
		_, at := o.hardware()
		provider, physical := o.refers(at), o.Kind.Name == "BareMetalHost"
		if provider == nil {
			continue
		}
		if i := provider.Implementation("MachineProvider"); i != nil && i.Physical != physical {
			if physical {
				say(o, at, "`%s` creates virtual machines, and a `BareMetalHost` needs a provider of physical ones", provider.ID())
			} else {
				say(o, at, "`%s` has physical machines: name one with `hardware.hostRef`", provider.ID())
			}
		}
	}
}

func physicalOnce(m *loader, say say) {
	hosts, addresses, macs, disks := map[string]*Object{}, map[string]*Object{}, map[string]*Object{}, map[string]*Object{}
	for _, o := range m.Objects("Machine", "BareMetalHost") {
		if host := o.refers("spec.hardware.hostRef"); host != nil {
			once(hosts, host.Name, o, func(other *Object) {
				say(o, "spec.hardware.hostRef", "`%s` is already the machine of `%s`", host.ID(), other.ID())
			})
		}
		address := strings.TrimSuffix(strings.ToLower(o.Text("spec.bmc.address")), "/")
		once(addresses, address, o, func(other *Object) { say(o, "spec.bmc.address", "`%s` has the same hardware controller", other.ID()) })
		for _, at := range sorted(macAddresses(o)) {
			once(macs, macAddresses(o)[at], o, func(other *Object) {
				if other != o {
					say(o, at, "`%s` has a port with the same MAC address", other.ID())
				}
			})
		}
		disk := func(at string, fields map[string]any) {
			for _, name := range []string{"wwn", "serialNumber"} {
				if id, _ := fields[name].(string); id != "" {
					once(disks, name+strings.TrimSpace(id), o, func(other *Object) { say(o, at+"."+name, "`%s` already names this disk", other.ID()) })
				}
			}
		}
		root, _ := o.Get("spec.hardware.rootDisk").(map[string]any)
		disk("spec.hardware.rootDisk", root)
		for i, data := range o.list("spec.hardware.dataDisks") {
			disk(yamltext.Item("spec.hardware.dataDisks", i), data)
		}
	}
}

func wholeMachine(m *loader, say say) {
	for _, o := range m.Objects("Machine") {
		if o.Get("spec.os.clusterInstalled") != nil && o.Get("spec.hardware.rootDisk") != nil && o.Text("spec.hardware.rootDisk.onInstall") != "overwrite" {
			say(o, "spec.hardware.rootDisk.onInstall", "the installer of a cluster may write every disk of this machine, so this must be `overwrite`")
		}
	}
}

func clusterDisks(m *loader, say say) {
	for _, o := range m.Objects("Machine") {
		for _, at := range []string{"spec.hardware.rootDisk.discover", "spec.hardware.dataDisks"} {
			if o.Get("spec.os.clusterInstalled") != nil && o.Get(at) != nil {
				say(o, at, "a machine with `os.clusterInstalled` cannot have this: no program of Bootwright runs there before its disks are written")
			}
		}
	}
}

func hostKeys(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects("Machine") {
		once(first, o.Text("spec.access.ssh.hostKey"), o, func(other *Object) {
			say(o, "spec.access.ssh.hostKey", "`%s` has the same host key, so the key does not prove which of them answers", other.ID())
		})
	}
}

func attachments(m *loader, say say) {
	for _, o := range m.Objects("MachineProvider") {
		for i, a := range o.list("spec.networkAttachments") {
			at := yamltext.Item("spec.networkAttachments", i)
			untagged, _ := a["untaggedNetworkRef"].(string)
			tagged := texts(a["taggedNetworkRefs"])
			if untagged == "" && len(tagged) == 0 {
				say(o, at, "the attachment carries no Network: it needs `untaggedNetworkRef` or `taggedNetworkRefs`")
			}
			if slices.Contains(tagged, untagged) {
				say(o, at+".untaggedNetworkRef", "the attachment also carries this Network tagged")
			}
		}
		i := o.Implementation("MachineProvider")
		if i == nil {
			continue
		}
		if i.Physical && o.Get("spec.machineProfiles") != nil {
			say(o, "spec.machineProfiles", "a provider of physical machines has no sizes of machines")
		}
		if !i.Physical && o.Get("spec.defaults") != nil {
			say(o, "spec.defaults", "a provider that creates its machines has no hardware controllers")
		}
	}
}

func hardwareLogin(m *loader, say say) {
	for _, o := range m.Objects("BareMetalHost") {
		provider := o.refers("spec.providerRef")
		if o.Get("spec.bmc.credentialsRef") == nil && provider.Get("spec.defaults.bmc.credentialsRef") == nil {
			say(o, "spec.bmc.credentialsRef", "the hardware controller has no login, neither here nor in `spec.defaults.bmc` of `%s`", provider.ID())
		}
		if o.Text("spec.bmc.tls.verification") == "certificate" && o.Get("spec.bmc.tls.trustBundleRef") == nil {
			say(o, "spec.bmc.tls.trustBundleRef", "`verification: certificate` needs the certificate of this one server here")
		}
	}
}

func onlyAttachment(m *loader, say say) {
	for _, o := range m.Objects("Machine", "BareMetalHost") {
		at, way := o.hardware()
		provider := o.refers(way)
		for i, nic := range o.list(at) {
			if n := len(provider.list("spec.networkAttachments")); nic["attachmentRef"] == nil && n > 1 {
				say(o, yamltext.Item(at, i)+".attachmentRef", "`%s` has %d attachments: name one of them", provider.ID(), n)
			}
		}
	}
}

func oneCluster(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.clusters() {
		for _, r := range m.nodes(o) {
			once(first, r.Object.Name, o, func(other *Object) { say(o, r.Path, "`%s` is already a member of `%s`", r.Object.ID(), other.ID()) })
		}
	}
}

func members(m *loader, say say) {
	joined := map[*Object]bool{}
	for _, o := range m.clusters() {
		for _, r := range m.nodes(o) {
			byCluster := r.Object.Get("spec.os.clusterInstalled") != nil
			switch {
			case o.Kind.Name == "KubernetesCluster" && !byCluster:
				say(o, r.Path, "`%s` needs `os.clusterInstalled`, because the installer of this cluster writes its operating system", r.Object.ID())
			case o.Kind.Name == "StorageCluster" && byCluster:
				say(o, r.Path, "`%s` has `os.clusterInstalled`, but a storage cluster is built on an operating system that is there", r.Object.ID())
			default:
				joined[r.Object] = true
			}
		}
	}
	for _, o := range m.Objects("Machine") {
		if o.Get("spec.os.clusterInstalled") != nil && !joined[o] {
			say(o, "spec.os.clusterInstalled", "no `KubernetesCluster` has this machine as a member, so nobody installs it")
		}
	}
}

func hostNames(m *loader, say say) {
	first := map[string]*Object{}
	claim := func(o *Object, at, name string) {
		once(first, strings.ToLower(name), o, func(other *Object) { say(o, at, "the host name `%s` also belongs to `%s`", name, other.ID()) })
	}
	inCluster := map[*Object]bool{}
	for _, o := range m.Objects("KubernetesCluster") {
		if !o.Built() {
			continue
		}
		claim(o, "metadata.name", "api."+m.Domain(o))
		claim(o, "metadata.name", "ingress."+m.Domain(o))
		for i, node := range o.list("spec.nodes") {
			at := yamltext.Item("spec.nodes", i)
			inCluster[o.refers(at+".machineRef")] = true
			if fqdn, _ := node["fqdn"].(string); fqdn != "" {
				claim(o, at+".fqdn", fqdn)
			} else {
				name, _ := node["name"].(string)
				claim(o, at+".name", name+"."+m.Domain(o))
			}
		}
	}
	for _, o := range m.Objects("Machine") {
		if !inCluster[o] {
			claim(o, "metadata.name", m.HostName(o))
		}
	}
}

func namedEndpoint(m *loader, say say) {
	for _, o := range m.Objects() {
		for _, r := range o.References {
			at, isServer := strings.CutSuffix(r.Path, ".serverRef")
			if isServer && r.Entry == "" && r.Object.Kind.Name == "ArtifactServer" && o.Get(at+".endpointRef") == nil && len(r.Object.list("spec.endpoints")) > 1 {
				say(o, at+".endpointRef", "`%s` has several endpoints: name the one that the machine reaches", r.Object.ID())
			}
		}
	}
}

func artifactHost(m *loader, say say) {
	for _, o := range m.Objects("ArtifactServer") {
		if host := o.refers("spec.machineRef"); host.Get("spec.access.local") == nil {
			say(o, "spec.machineRef", "`%s` is not the controller (`access.local`), and in this version the server runs only there", host.ID())
		}
	}
}

func isAuthority(o *Object) bool { return o.Get("spec.generate.authority") == true }

// isIntermediate says whether another authority signed this one. It signs in a product, and no Secret.
func isIntermediate(o *Object) bool { return isAuthority(o) && o.Get("spec.generate.issuerRef") != nil }

// signs says whether a field of a Secret names an authority that signs it.
func signs(o *Object, path string) bool {
	return o.Kind.Name == "Secret" && (path == "spec.generate.issuerRef" || strings.HasPrefix(path, "spec.generate.authorityRefs["))
}

func issuers(m *loader, say say) {
	for _, o := range m.Objects("Secret") {
		for _, r := range o.References {
			if signs(o, r.Path) && (!isAuthority(r.Object) || isIntermediate(r.Object)) {
				say(o, r.Path, "`%s` is no authority for Secrets: it needs `generate.authority: true`, and no `issuerRef`", r.Object.ID())
			} else if r.Path == "spec.generate.issuerRef" && o.Text("spec.generate.commonName") == r.Object.Text("spec.generate.commonName") {
				say(o, "spec.generate.commonName", "it is the name of its authority `%s`, so the certificate looks as if it signed itself", r.Object.ID())
			}
		}
	}
}

func authorities(m *loader, say say) {
	for _, o := range m.Objects() {
		for _, r := range o.References {
			input := o.Kind.Name == "AddonBinding" && isIntermediate(r.Object) // SECRETS-120 looks at it
			if r.Object.Kind.Name == "Secret" && isAuthority(r.Object) && !signs(o, r.Path) && !input {
				say(o, r.Path, "`%s` is an authority that can sign for every name. Only `issuerRef` and `authorityRefs` of a Secret can name it", r.Object.ID())
			}
		}
	}
}

func filledSecrets(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects() {
		if !o.Built() {
			continue
		}
		for _, name := range sorted(o.serving) {
			for _, p := range o.serving[name].Produces {
				secret := o.refers(p.Into)
				if secret == nil {
					continue
				}
				if secret.Get("spec.generate") != nil {
					say(o, p.Into, "`%s` has `generate`, but the product gives this value: take `generate` away", secret.ID())
				}
				once(first, secret.Name, o, func(other *Object) { say(o, p.Into, "`%s` already fills `%s`", other.ID(), secret.ID()) })
			}
		}
	}
}

func groupMembers(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects("ClusterGroup") {
		for _, cluster := range m.clusters() {
			if cluster.Name == o.Name {
				say(o, "metadata.name", "`%s` has the same name, and each of the two gives folders in Git its name", cluster.ID())
			}
		}
		if primary := o.refers("spec.primaryRef"); primary != nil && !slices.Contains(o.StandsFor(), primary) {
			say(o, "spec.primaryRef", "`%s` is no member of this group", primary.ID())
		}
		for _, r := range o.References {
			if r.Path != "spec.primaryRef" {
				once(first, r.Object.Name, o, func(other *Object) { say(o, r.Path, "`%s` is already a member of `%s`", r.Object.ID(), other.ID()) })
			}
		}
	}
}

func workloads(m *loader, say say) {
	for _, r := range m.Runs {
		o, group := r.Binding, r.Target
		if group.Kind.Name != "ClusterGroup" {
			continue
		}
		if group.Get("spec.primaryRef") == nil {
			say(group, "spec.primaryRef", "`%s` has this group as its target: name here the member that gets it", o.ID())
		}
		if !r.Addon.GoesToGit() {
			say(o, "spec.targets", "nothing of the add-on `%s` goes to Git, so it cannot have a group as its target", r.Addon.Name)
		} else if o.Get("spec.gitOps") == nil {
			say(o, "spec.gitOps", "the content for a group must go to Git: name the repository here")
		}
		for _, step := range r.Addon.Flow {
			if step.K8s != nil && len(step.K8s.Facts) > 0 {
				say(o, "spec.targets", "the step `%s` of the add-on `%s` takes a fact of its cluster, but Git holds one content for all members", step.Name, r.Addon.Name)
			}
		}
		repositories := map[string]bool{}
		for _, member := range group.StandsFor() {
			if engine := m.engine(member); engine != nil {
				repositories[engine.Text("spec.repositoryRef")] = true
			} else {
				say(o, "spec.targets", "`%s` gets no `GitOpsEngine`, so it cannot take this add-on over", member.ID())
			}
		}
		if len(repositories) > 1 {
			say(o, "spec.targets", "the engines of the members have different repositories: `%s`", strings.Join(sorted(repositories), "`, `"))
		}
	}
}

// placedGroups leaves to GROUPS-3 what a group with a workload needs.
func placedGroups(m *loader, say say) {
	first := map[*Object]*Run{}
	for _, r := range m.Runs {
		in := r.placed()
		if in == nil {
			continue
		}
		o, group, at := r.Binding, in.Object, in.Path
		if other := first[group]; other != nil {
			say(o, at, "`%s` places this group too", other.ID())
		}
		first[group] = r
		if member := slices.IndexFunc(r.Target.StandsFor(), func(one *Object) bool { return slices.Contains(group.StandsFor(), one) }); member >= 0 {
			say(o, at, "`%s` is a member of this group, and what places it must stand beside it", r.Target.StandsFor()[member].ID())
		}
		if len(m.RunsOn(group)) == 0 {
			say(o, at, "no add-on has `%s` as its target, so there is nothing to place", group.ID())
		}
		if repository := o.refers("spec.gitOps.repositoryRef"); repository != nil && repository.Get("spec.access.admin") != true {
			say(o, "spec.gitOps.repositoryRef", "this content can start applications, so the repository needs `access.admin: true`")
		}
	}
}

func serverBinding(m *loader, say say) {
	for _, o := range m.Objects("GitServer") {
		binding := o.refers("spec.addonBindingRef")
		if binding == nil {
			continue
		}
		if targets := m.Targets(binding); len(targets) != 1 || targets[0].StandsFor()[0].Kind.Name != "KubernetesCluster" {
			say(o, "spec.addonBindingRef", "`%s` must select exactly one `KubernetesCluster` or `ClusterGroup`", binding.ID())
		}
		if !m.Definitions.Addons[binding.Text("spec.addon")].Provides("gitServer", "namespace") {
			say(o, "spec.addonBindingRef", "the add-on of `%s` does not deliver `gitServer` with the output `namespace`", binding.ID())
		}
	}
}

func applicationNames(m *loader, say say) {
	used := map[string]*Run{}
	for _, r := range m.Runs {
		for _, step := range r.Addon.Flow {
			if step.K8s == nil {
				continue
			}
			name := r.Application(step.Name)
			if len(name) > 53 {
				say(r.Binding, "metadata.name", "the application `%s` has more than 53 characters: take a shorter name", name)
			}
			for _, cluster := range r.Target.StandsFor() {
				at := cluster.ID() + " " + name
				if other := used[at]; other != nil && other != r {
					say(r.Binding, "metadata.name", "the application `%s` on `%s` also comes from `%s`", name, cluster.ID(), other.Binding.ID())
				}
				used[at] = r
			}
		}
	}
}

func contentPaths(m *loader, say say) {
	for _, o := range m.Objects("AddonBinding") {
		folder, repository := o.Text("spec.gitOps.path"), o.Text("spec.gitOps.repositoryRef")
		if folder == "" {
			continue
		}
		if !fs.ValidPath(folder) || folder == "." {
			say(o, "spec.gitOps.path", "this must be a folder inside the repository, relative and without `..`")
			continue
		}
		if info, err := fs.Stat(m.repository, path.Join("gitops-repos", repository, folder)); err != nil || !info.IsDir() {
			say(o, "spec.gitOps.path", "there is no folder `gitops-repos/%s/%s/`", repository, folder)
		}
		for _, r := range m.Runs {
			if r.Binding == o || r.Binding.Text("spec.gitOps.repositoryRef") != repository {
				continue
			}
			if other := r.Folder(); strings.HasPrefix(folder+"/", other+"/") || strings.HasPrefix(other+"/", folder+"/") {
				say(o, "spec.gitOps.path", "`%s` uses the folder `%s/` of the same repository", r.Binding.ID(), other)
			}
		}
	}
}

func repositories(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects("GitRepository") {
		once(first, o.Text("spec.serverRef")+" "+o.Text("spec.project"), o, func(other *Object) { say(o, "spec.project", "`%s` has the same project", other.ID()) })
	}
	for _, folder := range m.folders {
		if m.Object("GitRepository", folder) == nil && m.Environment != nil {
			say(m.Environment, "", "the folder `gitops-repos/%s/` belongs to no `GitRepository`", folder)
		}
	}
}

// EnginesOf gives the repository with the folder of a group for the engines of its members.
func (m *Model) EnginesOf(group *Object) *Object {
	return m.Object("GitRepository", m.engine(group.StandsFor()[0]).Text("spec.repositoryRef"))
}

// RootOf says what the root of a group reads: the folder of the group in the repository of its engines (ADDONS-47).
func (m *Model) RootOf(group *Object) map[string]any {
	repository := m.EnginesOf(group)
	return map[string]any{"name": group.Name, "repository": m.URL(repository), "branch": repository.Text("spec.branch"), "path": "clusters/" + group.Name}
}

// URL gives the address of a GitRepository.
func (m *Model) URL(repository *Object) string {
	return strings.TrimSuffix(m.Object("GitServer", repository.Text("spec.serverRef")).Text("spec.url"), "/") + "/" + repository.Text("spec.project") + ".git"
}

// engine gives the GitOpsEngine of a cluster, or nil.
func (m *Model) engine(cluster *Object) *Object {
	for _, o := range m.Objects("GitOpsEngine") {
		if slices.Contains(m.Targets(o), cluster) {
			return o
		}
	}
	return nil
}

func gitTargets(m *loader, say say) {
	engines := map[string]bool{}
	for _, o := range m.Objects("GitOpsEngine") {
		engines[o.Text("spec.repositoryRef")] = true
	}
	for _, o := range m.Objects("AddonBinding") {
		if o.Get("spec.gitOps") == nil {
			continue
		}
		if engines[o.Text("spec.gitOps.repositoryRef")] {
			say(o, "spec.gitOps.repositoryRef", "this is the repository of an engine, which holds no content of an add-on")
		}
		for _, target := range m.Targets(o) {
			if target.Kind.Name != "ClusterGroup" && m.engine(target) == nil { // GROUPS-3 looks at the members of a group
				say(o, "spec.gitOps", "`%s` gets no `GitOpsEngine`, so nothing would apply the content there", target.ID())
			}
		}
	}
}

func engineBinding(m *loader, say say) {
	for _, o := range m.Objects("GitOpsEngine") {
		binding := o.refers("spec.addonBindingRef")
		if !m.Definitions.Addons[binding.Text("spec.addon")].Provides("gitOpsEngine", "namespace") {
			say(o, "spec.addonBindingRef", "the add-on of `%s` does not deliver `gitOpsEngine` with the output `namespace`", binding.ID())
		}
	}
}

func oneEngine(m *loader, say say) {
	first := map[string]*Object{}
	for _, o := range m.Objects("GitOpsEngine") {
		for _, target := range m.Targets(o) {
			for _, cluster := range target.StandsFor() {
				once(first, cluster.ID(), o, func(other *Object) {
					say(o, "spec.addonBindingRef", "`%s` already gets the engine `%s`", cluster.ID(), other.Name)
				})
			}
		}
	}
}

func limits(m *loader, say say) {
	for _, o := range m.Objects("GitRepository") {
		for i, kind := range o.list("spec.access.kinds") {
			if kind["kind"] == "Secret" {
				say(o, yamltext.Item("spec.access.kinds", i), "a repository never holds a `Secret`")
			}
		}
	}
}

func engineRepositories(m *loader, say say) {
	engines := map[*Object]bool{}
	for _, o := range m.Objects("GitOpsEngine") {
		engines[o.refers("spec.repositoryRef")] = true
	}
	for _, o := range m.Objects("GitRepository") {
		for _, name := range []string{"access", "sync"} {
			if at := "spec." + name; engines[o] && o.Get(at) != nil {
				say(o, at, "this repository holds the files of an engine, and `%s` is for one with content of add-ons", name)
			}
		}
	}
	for _, o := range m.Objects("AddonBinding") {
		repository := o.refers("spec.gitOps.repositoryRef")
		if repository != nil && !engines[repository] && repository.Get("spec.access") == nil {
			say(repository, "spec.access", "`%s` puts content there, so it must say what this content may change", o.ID())
		}
	}
}
