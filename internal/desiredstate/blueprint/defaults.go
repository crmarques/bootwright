package blueprint

import (
	"cmp"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Materialize literal field defaults on admitted objects only. Optional
// union arms, explicit zeroes and vendor-selected values stay untouched.
func literalDefaults(o api.Object) {
	switch s := o.Spec.(type) {
	case *api.EnvironmentSpec:
		s.Domains.Machines = cmp.Or(s.Domains.Machines, s.Domains.Base)
		s.Domains.Clusters = cmp.Or(s.Domains.Clusters, s.Domains.Base)
	case *api.MachineProviderSpec:
		if v := s.VSphere; v != nil {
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
	case *api.BareMetalHostSpec:
		if t := s.BMC.TLS; t != nil {
			t.Verification = cmp.Or(t.Verification, "verified")
		}
		if m := s.BMC.VirtualMedia; m != nil {
			m.Verification = cmp.Or(m.Verification, "verified")
		}
	case *api.MachineSpec:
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
	case *api.NetworkSpec:
		setIfNil(&s.MTU, 1500)
		if n := s.Libvirt; n != nil {
			n.Forward = cmp.Or(n.Forward, "nat")
		}
	case *api.ProxySpec:
		if m := s.Managed; m != nil {
			setIfNil(&m.Port, api.DefaultPort(api.Proxy))
		}
		if e := s.External; e != nil && e.TLS != nil {
			e.TLS.Verification = cmp.Or(e.TLS.Verification, "verified")
		}
	case *api.ArtifactServerSpec:
		setIfNil(&s.Port, api.DefaultPort(api.ArtifactServer))
		s.TLS.MinVersion = cmp.Or(s.TLS.MinVersion, "TLSv1.2")
	case *api.RegistrySpec:
		if m := s.Managed; m != nil {
			setIfNil(&m.Port, api.DefaultPort(api.Registry))
			m.TLS.MinVersion = cmp.Or(m.TLS.MinVersion, "TLSv1.2")
		}
		if e := s.External; e != nil && e.TLS != nil {
			e.TLS.Verification = cmp.Or(e.TLS.Verification, "verified")
		}
	case *api.MachineInstallProfileSpec:
		if i := s.Installer; i != nil {
			i.PackageSource = cmp.Or(i.PackageSource, "image")
		}
		if u := s.Updates; u != nil {
			u.Policy = cmp.Or(u.Policy, "release")
		}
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
	case *api.OpenShiftClusterSpec:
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
	case *api.CephClusterSpec:
		s.Access.SSH.User = cmp.Or(s.Access.SSH.User, "cephadm")
		s.Vendor.CallHome = cmp.Or(s.Vendor.CallHome, "disabled")
	case *api.CephPlacementPolicySpec:
		replicationDefaults(s.Replicated)
	case *api.CephPoolSpec:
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
	case *api.CephFilesystemSpec:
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
	case *api.CephSubvolumeSpec:
		setIfNil(&s.UID, 0)
		setIfNil(&s.GID, 0)
	case *api.CephObjectUserSpec:
		s.DisplayName = cmp.Or(s.DisplayName, o.Metadata.Name)
	case *api.CephNVMeoFSubsystemSpec:
		setIfNil(&s.ListenerPort, 4420)
	}
}

func replicationDefaults(r *api.CephReplicated) {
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
