package v1alpha1

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Materialize literal field defaults on admitted objects only. Optional
// union arms, explicit zeroes and vendor-selected values stay untouched.
func literalDefaults(o Object) {
	switch s := o.Spec.(type) {
	case *EnvironmentSpec:
		s.Domains.Machines = cmp.Or(s.Domains.Machines, s.Domains.Base)
		s.Domains.Clusters = cmp.Or(s.Domains.Clusters, s.Domains.Base)
	case *MachineProviderSpec:
		if v := s.VSphere; v != nil {
			if len(v.Placements) == 1 {
				for i := range v.MachineProfiles {
					p := &v.MachineProfiles[i]
					p.PlacementRef = cmp.Or(p.PlacementRef, v.Placements[0].Name)
				}
			}
			for i := range v.VCenters {
				setIfNil(&v.VCenters[i].Port, 443)
			}
			for i := range v.Placements {
				if stage := v.Placements[i].ISOStaging; stage != nil {
					stage.Folder = cmp.Or(stage.Folder, "bootwright-vmedia")
				}
			}
		}
		if k := s.KubeVirt; k != nil {
			for i := range k.NetworkAttachments {
				h := &k.NetworkAttachments[i].HostNetwork
				h.Kind = cmp.Or(h.Kind, "ClusterUserDefinedNetwork")
			}
		}
	case *BareMetalHostSpec:
		if t := s.BMC.TLS; t != nil {
			t.Verification = cmp.Or(t.Verification, "verified")
		}
		if m := s.BMC.VirtualMedia; m != nil {
			m.Verification = cmp.Or(m.Verification, "verified")
		}
	case *MachineSpec:
		if s.Access != nil && s.Access.SSH != nil {
			ssh := s.Access.SSH
			setIfNil(&ssh.Port, 22)
			ssh.Privilege = cmp.Or(ssh.Privilege, "sudo")
		}
		if h := s.Hardware; h != nil {
			if f := h.Firmware; f != nil {
				f.Mode = cmp.Or(f.Mode, "enforce")
			}
			if d := h.RootDisk; d != nil {
				d.OnInstall = cmp.Or(d.OnInstall, "requireBlank")
				d.OnRemoval = cmp.Or(d.OnRemoval, "retain")
			}
			for i := range h.DataDisks {
				d := &h.DataDisks[i]
				d.OnInstall = cmp.Or(d.OnInstall, "retain")
				d.OnRemoval = cmp.Or(d.OnRemoval, "retain")
			}
		}
	case *NetworkSpec:
		setIfNil(&s.MTU, s.effectiveMTU())
		if n := s.Libvirt; n != nil {
			n.Forward = cmp.Or(n.Forward, "nat")
		}
	case *ProxySpec:
		if m := s.Managed; m != nil {
			setIfNil(&m.Port, DefaultPort(Proxy))
		}
		if e := s.External; e != nil && e.TLS != nil {
			e.TLS.Verification = cmp.Or(e.TLS.Verification, "verified")
		}
	case *ArtifactServerSpec:
		setIfNil(&s.Port, DefaultPort(ArtifactServer))
		s.TLS.MinVersion = cmp.Or(s.TLS.MinVersion, "TLSv1.2")
	case *RegistrySpec:
		if m := s.Managed; m != nil {
			setIfNil(&m.Port, DefaultPort(Registry))
			m.TLS.MinVersion = cmp.Or(m.TLS.MinVersion, "TLSv1.2")
		}
		if e := s.External; e != nil && e.TLS != nil {
			e.TLS.Verification = cmp.Or(e.TLS.Verification, "verified")
		}
	case *MachineInstallProfileSpec:
		if i := s.Installer; i != nil {
			i.PackageSource = cmp.Or(i.PackageSource, "image")
		}
		if s.Updates == nil {
			s.Updates = &OSUpdates{}
		}
		s.Updates.Policy = cmp.Or(s.Updates.Policy, "release")
		if p := s.Partitioning; p != nil {
			p.Home = cmp.Or(p.Home, "automatic")
		}
		if c := s.Customizations; c != nil {
			if l := c.Localization; l != nil {
				l.Keyboard = cmp.Or(l.Keyboard, "us")
				l.Timezone = cmp.Or(l.Timezone, "UTC")
			}
			if sec := c.Security; sec != nil && sec.SELinux != nil {
				sec.SELinux.Mode = cmp.Or(sec.SELinux.Mode, "enforcing")
			}
		}
	case *OpenShiftClusterSpec:
		if p := s.Install.Platform; p != nil && p.Baremetal != nil {
			p.Baremetal.ProvisioningNetwork = cmp.Or(p.Baremetal.ProvisioningNetwork, "disabled")
		}
		if p := s.Placement; p != nil {
			for i := range p.Spread {
				r := &p.Spread[i]
				r.Enforcement = cmp.Or(r.Enforcement, "preferred")
			}
		}
		if n := s.Networking; n != nil && n.OVNKubernetesConfig != nil {
			if g := n.OVNKubernetesConfig.GatewayConfig; g != nil {
				g.IPForwarding = cmp.Or(g.IPForwarding, "Restricted")
			}
		}
	case *CephClusterSpec:
		s.Access.SSH.User = cmp.Or(s.Access.SSH.User, "cephadm")
		s.Vendor.CallHome = cmp.Or(s.Vendor.CallHome, "disabled")
	case *CephPlacementPolicySpec:
		replicationDefaults(s.Replicated)
	case *CephPoolSpec:
		s.NativeName = cmp.Or(s.NativeName, o.Metadata.Name)
		replicationDefaults(s.Replicated)
		if ec := s.Erasure; ec != nil {
			ec.Plugin = cmp.Or(ec.Plugin, "isa")
			setIfNil(&ec.StripeUnit, 4096)
		}
		if a := s.Autoscale; a != nil {
			a.Mode = cmp.Or(a.Mode, "on")
		}
		if q := s.Quota; q != nil {
			setIfNil(&q.MaxBytes, int64(0))
			setIfNil(&q.MaxObjects, int64(0))
		}
		if c := s.Compression; c != nil {
			c.Mode = cmp.Or(c.Mode, "none")
		}
	case *CephFilesystemSpec:
		if m := s.MDS; m != nil {
			setIfNil(&m.ActiveCount, 1)
			setIfNil(&m.StandbyCountWanted, 0)
			setIfNil(&m.StandbyReplay, false)
		}
		for i := range s.SubvolumeGroups {
			g := &s.SubvolumeGroups[i]
			setIfNil(&g.UID, 0)
			setIfNil(&g.GID, 0)
		}
	case *CephSubvolumeSpec:
		setIfNil(&s.UID, 0)
		setIfNil(&s.GID, 0)
	case *CephObjectUserSpec:
		s.DisplayName = cmp.Or(s.DisplayName, o.Metadata.Name)
	case *CephNVMeoFSubsystemSpec:
		setIfNil(&s.ListenerPort, 4420)
	}
}

func replicationDefaults(r *CephReplicated) {
	if r != nil {
		setIfNil(&r.Size, 3)
		setIfNil(&r.MinSize, 2)
	}
}
func setIfNil[T any](field **T, value T) {
	if *field == nil {
		*field = &value
	}
}

var admissionOrder = []Kind{
	Environment, Secret, MachineProvider, BareMetalHost, Machine,
	Network, MachineNetworkConfig, MachineImage, MachineInstallProfile,
	Entitlement, EgressProfile, Proxy, DNSServer, NTPServer,
	ArtifactServer, Registry, LoadBalancer, OIDCProvider,
	LDAPServer, OpenShiftCluster, CephCluster, CephPlacementPolicy,
	CephPool, CephRBDImage, CephClient, CephFilesystem,
	CephSubvolume, CephObjectGateway, CephObjectUser, CephObjectBucket,
	CephNFSExport, CephSMBResource, CephNVMeoFSubsystem, CephReplication,
	AddonBinding, GitServer, GitRepository, GitOpsEngine,
	GitOpsBinding, Fleet,
}

// Present resolved input in the order of specs/api/kinds.md. Preserve
// authored source and provenance separately on the resolved blueprint.
func applyDefaults(objects []Object) error {
	for _, o := range objects {
		if !slices.Contains(admissionOrder, o.Kind) {
			return fmt.Errorf("kind %s has no admission rank", o.Kind)
		}
	}
	slices.SortFunc(objects, func(a, b Object) int {
		return cmp.Or(cmp.Compare(slices.Index(admissionOrder, a.Kind), slices.Index(admissionOrder, b.Kind)), strings.Compare(a.Metadata.Name, b.Metadata.Name))
	})
	for _, o := range objects {
		literalDefaults(o)
		switch s := o.Spec.(type) {
		case *GitRepositorySpec:
			if s.Branch == "" {
				s.Branch = DefaultBranch
			}
			if s.SyncBack == nil {
				s.SyncBack = &SyncBack{}
			}
			if s.SyncBack.Interval == "" {
				s.SyncBack.Interval = "10m"
			}
		case *SecretSpec:
			if g := s.Generate; g != nil {
				switch s.Type {
				case "usernamePassword":
					if g.Username == nil {
						g.Username = new("admin")
					}
					fallthrough
				case "token":
					if g.Bytes == nil {
						g.Bytes = new(32)
					}
				case "tlsCertificate":
					if g.ValidityDays == nil {
						g.ValidityDays = new(3650)
					}
				case "sshKeyPair":
					if g.KeyType == nil {
						g.KeyType = new("ed25519")
					}
				}
			}
		}
	}
	ApplyDerivedDefaults(objects)
	return nil
}
