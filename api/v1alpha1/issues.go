package v1alpha1

import (
	"errors"
	"fmt"
	"strings"
)

// InputIssue contains source coordinates and a safe explanation, never the
// submitted value. Multiple independent issues are returned with errors.Join.
type InputIssue struct {
	Code, File, Field, Reason, Identity string
	Column                              int
	Line                                int
}

func (i *InputIssue) Error() string {
	prefix := ""
	if i.File != "" {
		prefix = i.File + ": "
	}
	if i.Line > 0 {
		prefix += fmt.Sprintf("line %d, %s: ", i.Line, i.Field)
	}
	return prefix + i.Reason
}

// ObjectProblem keeps a cross-object error tied to the declaring document.
type ObjectProblem struct {
	Code     string
	Field    string
	Identity string
	Cause    error
}

func (e *ObjectProblem) Error() string { return e.Identity + ": " + e.Cause.Error() }
func (e *ObjectProblem) Unwrap() error { return e.Cause }

// Locate attaches provenance only after dependency resolution, so ordinary
// API callers can check a graph without supplying a source tree.
func (b *ResolvedBlueprint) Locate(err error) error {
	if err == nil {
		return nil
	}
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		var list []error
		for _, child := range group.Unwrap() {
			list = append(list, b.Locate(child))
		}
		return errors.Join(list...)
	}
	code, field := "input.invalid", "spec"
	var id string
	switch e := err.(type) {
	case *DependencyCycle:
		if len(e.Nodes) == 0 {
			return err
		}
		id, _, _ = strings.Cut(e.Nodes[0], " on ")
		code = "plan.cycle"
	case *ObjectProblem:
		id = e.Identity
		if e.Code != "" {
			code = e.Code
		}
		if e.Field != "" {
			field = e.Field
		}
		var v violation
		if e.Field == "" && errors.As(e.Cause, &v) {
			field = v.path
		}
	default:
		return err
	}
	origin, ok := b.Origin(id, field)
	if !ok {
		origin, _ = b.Origin(id, "spec")
		origin.File, origin.Path = b.File(id), field
	}
	return &InputIssue{Code: code, File: origin.File, Identity: id, Column: origin.Column, Field: origin.Path, Line: origin.Line, Reason: err.Error()}
}

func atFile(file string, err error) error { return atDeclaration(file, "", err) }
func atDeclaration(file, id string, err error) error {
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		var list []error
		for _, child := range group.Unwrap() {
			list = append(list, atDeclaration(file, id, child))
		}
		return errors.Join(list...)
	}
	var i *InputIssue
	if errors.As(err, &i) {
		item := *i
		item.Identity = id
		if item.File == "" {
			item.File = file
		}
		return &item
	}
	return &InputIssue{File: file, Identity: id, Code: "input.invalid", Reason: err.Error()}
}

// Check independent references before asking the graph to resolve anything
// that depends on them. Open vendor payloads never supply references here.
func (b *ResolvedBlueprint) CheckReferences(packages []Object) error {
	g := infrastructure{index: objectIndex(b.Objects), secrets: map[string][]string{}}
	sites := map[string]bool{}
	for _, o := range b.Objects {
		if e, ok := o.Spec.(*EnvironmentSpec); ok {
			for _, site := range e.Sites {
				sites[site.Name] = true
			}
		}
	}
	catalog := map[AddonRef]*AddonSpec{}
	for _, o := range packages {
		if a, ok := o.Spec.(*AddonSpec); ok {
			catalog[AddonRef{Name: o.Metadata.Name, Version: a.Version}] = a
		}
	}
	var problems []error
	for _, o := range b.Objects {
		report := func(path, code, reason string) {
			loc, ok := b.Origin(o.Identity(), path)
			if !ok {
				loc, _ = b.Origin(o.Identity(), "spec")
				loc.Path = path
			}
			problems = append(problems, &InputIssue{Code: code, Line: loc.Line, Column: loc.Column, Identity: o.Identity(), File: loc.File, Field: loc.Path, Reason: reason})
		}
		check := func(path string, kind Kind, name string) bool {
			if name == "" {
				return false
			}
			if _, ok := g.index[string(kind)+"/"+name]; !ok {
				report(path, "input.unknown-reference", "no matching "+string(kind)+" declaration")
				return false
			}
			return true
		}
		many := func(path string, kind Kind, names []string) {
			for i, name := range names {
				check(fmt.Sprintf("%s[%d]", path, i), kind, name)
			}
		}
		g.checkSecrets(o, func(path, ref string, types []string) {
			if check("spec."+path, Secret, ref) {
				report("spec."+path, "secrets.invalid", "requires a Secret of type "+strings.Join(types, " or "))
			}
		})
		if svc := serviceBinding(o); svc != nil {
			path := "spec.managed.machineRef"
			if o.Kind == ArtifactServer {
				path = "spec.machineRef"
			}
			check(path, Machine, svc.MachineRef)
		}
		if member, ok := o.Spec.(CephMember); ok {
			check("spec.clusterRef", CephCluster, member.CephClusterRef())
		}
		cephFS := func(fs, subvolume string) {
			check("spec.filesystemRef", CephFilesystem, fs)
			check("spec.subvolumeRef", CephSubvolume, subvolume)
		}
		switch s := o.Spec.(type) {
		case *MachineNetworkConfigSpec:
			for i, dns := range s.DNS {
				check(fmt.Sprintf("spec.dns[%d].serverRef", i), DNSServer, dns.ServerRef)
			}
		case *MachineInstallProfileSpec:
			if v := s.Installer; v != nil {
				check("spec.installer.imageRef", MachineImage, v.ImageRef)
				check("spec.installer.artifactServer.serverRef", ArtifactServer, v.ArtifactServer.ServerRef)
			}
			if v := s.Subscription; v != nil {
				check("spec.subscription.entitlementRef", Entitlement, v.EntitlementRef)
			}
			for i, ntp := range s.NTP {
				check(fmt.Sprintf("spec.ntp[%d].serverRef", i), NTPServer, ntp.ServerRef)
			}
			check("spec.egressProfileRef", EgressProfile, s.EgressProfileRef)
		case *GitOpsEngineSpec:
			check("spec.managed.addonBindingRef", AddonBinding, s.Managed.AddonBindingRef)
		case *GitServerSpec:
			if s.Managed != nil {
				check("spec.managed.addonBindingRef", AddonBinding, s.Managed.AddonBindingRef)
				check("spec.managed.managementTokenRef", Secret, s.Managed.ManagementTokenRef)
			} else if e := s.External; e != nil {
				check("spec.external.readCredentialsRef", Secret, e.ReadCredentialsRef)
				check("spec.external.writeCredentialsRef", Secret, e.WriteCredentialsRef)
				check("spec.external.trustBundleRef", Secret, e.TrustBundleRef)
			}
		case *CephFilesystemSpec:
			check("spec.metadataPoolRef", CephPool, s.MetadataPoolRef)
			check("spec.defaultDataPoolRef", CephPool, s.DefaultDataPoolRef)
			many("spec.additionalDataPoolRefs", CephPool, s.AdditionalDataPoolRefs)
		case *CephRBDImageSpec:
			check("spec.poolRef", CephPool, s.PoolRef)
			check("spec.dataPoolRef", CephPool, s.DataPoolRef)
		case *CephSubvolumeSpec:
			cephFS(s.FilesystemRef, "")
		case *CephClientSpec:
			cephFS(s.FilesystemRef, s.SubvolumeRef)
			check("spec.poolRef", CephPool, s.PoolRef)
		case *CephNFSExportSpec:
			cephFS(s.FilesystemRef, s.SubvolumeRef)
		case *CephSMBResourceSpec:
			cephFS(s.FilesystemRef, s.SubvolumeRef)
		case *MachineSpec:
			if s.SiteRef != "" && !sites[s.SiteRef] {
				report("spec.siteRef", "input.unknown-reference", "no matching Environment site")
			}
			if h := s.Hardware; h != nil {
				check("spec.hardware.providerRef", MachineProvider, h.ProviderRef)
				check("spec.hardware.hostRef", BareMetalHost, h.HostRef)
			}
			if s.OS.Install != nil {
				check("spec.os.install.profileRef", MachineInstallProfile, s.OS.Install.ProfileRef)
			}
			if s.Network != nil {
				check("spec.network.configRef", MachineNetworkConfig, s.Network.ConfigRef)
			}
		case *MachineProviderSpec:
			if v := s.KubeVirt; v != nil {
				check("spec.kubevirt.hostClusterRef", OpenShiftCluster, v.HostClusterRef)
				const path = "spec.kubevirt.kubeconfigRef"
				if check(path, Secret, v.KubeconfigRef) && !validHostAccess(g.index, v.KubeconfigRef) {
					report(path, "secrets.invalid", "requires an opaque Secret with a kubeconfig part")
				}
			}
			if v := s.Libvirt; v != nil {
				check("spec.libvirt.machineRef", Machine, v.MachineRef)
			}
		case *BareMetalHostSpec:
			check("spec.providerRef", MachineProvider, s.ProviderRef)
		case *OpenShiftClusterSpec:
			for i, n := range s.Nodes {
				check(fmt.Sprintf("spec.nodes[%d].machineRef", i), Machine, n.MachineRef)
			}
		case *CephClusterSpec:
			for i, n := range s.Topology.Hosts {
				check(fmt.Sprintf("spec.topology.hosts[%d].machineRef", i), Machine, n.MachineRef)
			}
			many("spec.networking.publicNetworkRefs", Network, s.Networking.PublicNetworkRefs)
			many("spec.networking.clusterNetworkRefs", Network, s.Networking.ClusterNetworkRefs)
		case *FleetSpec:
			check("spec.hubs.activeClusterRef", OpenShiftCluster, s.Hubs.ActiveClusterRef)
			many("spec.hubs.passiveClusterRefs", OpenShiftCluster, s.Hubs.PassiveClusterRefs)
			if s.Members != nil {
				many("spec.members.names", OpenShiftCluster, s.Members.Names)
			}
		case *GitRepositorySpec:
			check("spec.serverRef", GitServer, s.ServerRef)
		case *GitOpsBindingSpec:
			check("spec.repositoryRef", GitRepository, s.RepositoryRef)
			check("spec.engineRef", GitOpsEngine, s.EngineRef)
			many("spec.destination.names", s.Destination.Kind, s.Destination.Names)
		case *AddonBindingSpec:
			a := catalog[s.Addon]
			if a == nil {
				report("spec.addon.version", "packages.not-in-catalog", "missing package version in the selected catalog")
			} else if a.Target.Kind != s.Targets.Kind {
				report("spec.targets.kind", "bindings.invalid", "wrong target kind for package")
			}
			many("spec.targets.names", s.Targets.Kind, s.Targets.Names)
			if s.GitOps != nil {
				check("spec.gitOps.repositoryRef", GitRepository, s.GitOps.RepositoryRef)
			}
			if d := s.DependsOn; d != nil {
				many("spec.dependsOn.sameTargetRefs", AddonBinding, d.SameTargetRefs)
				many("spec.dependsOn.allTargetRefs", AddonBinding, d.AllTargetRefs)
			}
			inputs := func(path string, in *BindingInputs) {
				if in == nil {
					return
				}
				if a != nil {
					a.validateInputs(AddonBindingSpec{Inputs: in}, false, func(group, name string, err error) {
						field := path
						if group != "" {
							field = fmt.Sprintf("%s.%s[%q]", path, group, name)
						}
						report(field, "bindings.invalid", err.Error())
					})
				}
				for name, output := range in.From {
					check(fmt.Sprintf("%s.from[%q].bindingRef", path, name), AddonBinding, output.BindingRef)
				}
				for name, ref := range in.Secrets {
					check(fmt.Sprintf("%s.secrets[%q]", path, name), Secret, ref)
				}
				if a == nil || a.Inputs == nil {
					return
				}
				for _, v := range a.Inputs.Objects {
					check(fmt.Sprintf("%s.objects[%q]", path, v.Name), v.Kind, in.Objects[v.Name])
				}
				for _, v := range a.Inputs.Secrets {
					ref := in.Secrets[v.Name]
					if sec, ok := lookup[SecretSpec](g.index, Secret, ref); ok && (sec.Type != v.Type || isAuthority(sec)) {
						report(fmt.Sprintf("%s.secrets[%q]", path, v.Name), "secrets.invalid", "incompatible Secret type for package input")
					}
				}
			}
			inputs("spec.inputs", s.Inputs)
			for i, ov := range s.Overrides {
				inputs(fmt.Sprintf("spec.overrides[%d].inputs", i), &ov.Inputs)
			}
		}
	}
	return errors.Join(problems...)
}
