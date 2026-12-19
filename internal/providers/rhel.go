package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/anaconda"
	"github.com/crmarques/bootwright/internal/diskid"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

type osInstall struct {
	*runtime
	hardware *physical
	guest    *sphereVM
	domain   *domain
	run      preparingRunner
	outputs  outputJournal
	name     string
	m        *api.MachineSpec
	profile  *api.MachineInstallProfileSpec
	job      func(context.Context, plan.Step, engine.Record) (osJob, error)
}

func (d osInstall) port() machinePort {
	if d.domain != nil {
		return d.domain
	}
	if d.guest != nil {
		return d.guest
	}
	return d.hardware
}

// vm reports a guest whose provider creates its root disk from the
// allocation request, so no inspection of that disk precedes the install.
func (d osInstall) vm() bool { return d.guest != nil || d.domain != nil }

func (p *runtime) environment() *api.EnvironmentSpec {
	for _, o := range p.b.Objects {
		if e, ok := o.Spec.(*api.EnvironmentSpec); ok {
			return e
		}
	}
	return nil
}

func (n nodeNetwork) boot(i *anaconda.Installation) error {
	// Normalize typed and unstructured NMState leaves for the boot network.
	data, err := json.Marshal(n.State)
	if err != nil {
		return err
	}
	var state struct {
		Interfaces []struct {
			Name, Type string
			VLAN       struct {
				Base string `json:"base-iface"`
				ID   int
			}
			Bond struct {
				Mode    string
				Port    []string
				Options map[string]any
			} `json:"link-aggregation"`
		}
		Routes struct {
			Config []struct {
				Destination string
				Gateway     string `json:"next-hop-address"`
				Device      string `json:"next-hop-interface"`
			}
		}
		DNS struct{ Config struct{ Server []string } } `json:"dns-resolver"`
	}
	if json.Unmarshal(data, &state) != nil {
		return layoutError
	}
	for _, iface := range state.Interfaces {
		if iface.Name == i.Interface {
			i.InterfaceType = iface.Type
			if iface.Type == "vlan" {
				i.VLANBase, i.VLANID = iface.VLAN.Base, iface.VLAN.ID
			}
		}
	}
	for _, iface := range state.Interfaces {
		if iface.Name == cmp.Or(i.VLANBase, i.Interface) && iface.Type == "bond" {
			i.BondPorts = iface.Bond.Port
			i.BondOptions = []string{"mode=" + iface.Bond.Mode}
			for _, key := range slices.Sorted(maps.Keys(iface.Bond.Options)) {
				i.BondOptions = append(i.BondOptions, key+"="+fmt.Sprint(iface.Bond.Options[key]))
			}
		}
	}
	for _, r := range state.Routes.Config {
		if r.Device == i.Interface && r.Destination == "0.0.0.0/0" {
			if i.Gateway != "" {
				return layoutError
			}
			i.Gateway = r.Gateway
		}
	}
	i.Nameservers = state.DNS.Config.Server
	if anaconda.ValidateBootNetwork(anaconda.BootNetworkOf(*i)) != "" {
		return layoutError
	}
	return nil
}

// installRoute is the credential-free Proxy address of the profile's
// EgressProfile and the destinations it carries. A Proxy that asks for a login
// or presents its own CA is refused, as is a bypass for only one registration
// endpoint (OS-11, OS-12).
type installRoute struct {
	address  string
	noProxy  []string
	register bool
}

var hostedRegistration = []string{"subscription.rhsm.redhat.com", "cdn.redhat.com"}

func (d osInstall) installRoute() (*installRoute, error) {
	p := d.profile
	if p.EgressProfileRef == "" {
		return nil, nil
	}
	egress, ok := d.index["EgressProfile/"+p.EgressProfileRef].Spec.(*api.EgressProfileSpec)
	if !ok {
		return nil, layoutError
	}
	route := &installRoute{noProxy: egress.NoProxy}
	needed := false
	if c := p.Customizations; c != nil && c.Repositories != nil {
		for _, r := range c.Repositories.Configure {
			if u, err := url.Parse(r.BaseURL); err == nil && !directDestination(u.Hostname(), route.noProxy) {
				needed = true
			}
		}
	}
	if p.Subscription != nil {
		hosts := hostedRegistration
		if e, ok := d.index["Entitlement/"+p.Subscription.EntitlementRef].Spec.(*api.EntitlementSpec); ok && e.RHSM.Satellite != nil {
			sat := e.RHSM.Satellite
			hosts = []string{sat.Hostname}
			if content, err := url.Parse(satelliteContentURL(sat)); err == nil && content.Hostname() != "" {
				hosts = append(hosts, content.Hostname())
			}
		}
		proxied := 0
		for _, host := range hosts {
			if !directDestination(host, route.noProxy) {
				proxied++
			}
		}
		if proxied != 0 && proxied != len(hosts) {
			return nil, installUnverified
		}
		route.register = proxied != 0
		needed = needed || route.register
	}
	if !needed {
		return route, nil
	}
	choice, err := d.proxyChoice(p.EgressProfileRef)
	if err != nil {
		return nil, err
	}
	if choice.credentials != "" || choice.ca != "" {
		return nil, installUnverified
	}
	raw := cmp.Or(choice.https, choice.http)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || strings.ContainsAny(raw, "%\\$`'\" ") {
		return nil, installUnverified
	}
	route.address = "http://" + u.Host
	return route, nil
}

// reaches is the proxy address a destination takes, empty when it is bypassed.
func (r *installRoute) reaches(host string) string {
	if r == nil || directDestination(host, r.noProxy) {
		return ""
	}
	return r.address
}

type osDocuments struct {
	boot                         anaconda.BootNetwork
	request                      object
	keyRef, certRef, recoveryRef string
	subscription                 *api.RHSMRegistration
}

func (d osInstall) documents(root inspectedDisk) (osDocuments, error) {
	var j osDocuments
	p := d.profile
	e := d.environment()
	if p == nil || p.Installer == nil && (d.guest == nil || p.VSphereClone == nil) || e == nil || e.RemoteMachinesAccessKey == nil || !d.vm() && !diskid.ValidSerial(root.Serial) && !root.validVolume() || !diskid.ValidSize(root.Size) || !diskid.ValidWWN(root.WWN) {
		return j, installUnverified
	}
	route, err := d.installRoute()
	if err != nil {
		return j, err
	}
	n, err := d.network(d.name)
	if err != nil {
		return j, err
	}
	j.keyRef = e.RemoteMachinesAccessKey.KeyPairRef
	i := anaconda.Installation{Address: n.Install, Hostname: d.name + "." + cmp.Or(e.Domains.Machines, e.Domains.Base), User: "lifecycle", RootSerial: root.Serial, RootWWN: root.WWN, RootSizeBytes: root.Size, RawBIOSUUID: d.guest != nil, Language: "en_US.UTF-8", Keyboard: "us", Timezone: "UTC", SELinux: "enforcing", MarkerPath: "/etc/bootwright/install-marker.json", Packages: []string{"nmstate", "openssh-server", "sudo"}, EnabledServices: []string{"sshd"}}
	for _, a := range d.m.Network.Addresses {
		if a.Address == n.Install {
			i.Interface = a.Interface
		}
	}
	i.Prefix, err = d.prefix(d.m.SiteRef, n.Install)
	if err != nil {
		return j, err
	}
	if err = n.boot(&i); err != nil {
		return j, err
	}
	j.boot = anaconda.BootNetworkOf(i)
	i.NTPServers, err = d.servers("NTPServer", p.NTP)
	if err != nil {
		return j, err
	}
	if p.Partitioning != nil {
		i.HomePartition = p.Partitioning.Home
	}
	var args []string
	for _, nic := range n.Interfaces {
		i.ExpectedMACs = append(i.ExpectedMACs, nic["macAddress"])
		args = append(args, "ifname="+nic["name"]+":"+nic["macAddress"])
	}
	slices.Sort(i.ExpectedMACs)
	i.ClearTargets, err = d.clearTargets()
	if err != nil {
		return j, err
	}
	fips := false
	enable, disable := []string{}, []string{}
	if c := p.Customizations; c != nil {
		if l := c.Localization; l != nil {
			i.Language, i.Keyboard, i.Formats, i.Timezone = cmp.Or(l.Language, i.Language), cmp.Or(l.Keyboard, i.Keyboard), l.Formats, cmp.Or(l.Timezone, i.Timezone)
			i.AdditionalLocale = l.AdditionalLocales
			if lang, _, ok := strings.Cut(i.Formats, "_"); ok && len(lang) == 2 {
				i.Packages = append(i.Packages, "glibc-langpack-"+lang)
			}
		}
		if v := c.Packages; v != nil {
			i.Packages = append(i.Packages, v.Install...)
			i.ExcludeDocs = v.ExcludeDocs != nil && *v.ExcludeDocs
			if v.InstallWeakDeps != nil && !*v.InstallWeakDeps {
				i.WeakDeps = "--exclude-weakdeps"
			}
		}
		if v := c.Services; v != nil {
			i.EnabledServices = append(i.EnabledServices, v.Enabled...)
			i.DisabledServices = slices.Clone(v.Disabled)
		}
		if v := c.Repositories; v != nil {
			if v.Subscription != nil {
				enable = append(enable, v.Subscription.Enable...)
				disable = append(disable, v.Subscription.Disable...)
			}
			for _, r := range v.Configure {
				repository := anaconda.Repository{ID: r.ID, BaseURL: r.BaseURL, GPGKeyURL: r.GPGKeyURL}
				if u, err := url.Parse(r.BaseURL); err == nil {
					repository.Proxy = route.reaches(u.Hostname())
				}
				i.Repositories = append(i.Repositories, repository)
			}
		}
		if v := c.Security; v != nil {
			if v.SELinux != nil {
				i.SELinux = cmp.Or(v.SELinux.Mode, i.SELinux)
			}
			if v.Firewall != nil && v.Firewall.Enabled != nil {
				i.Firewall = "disabled"
				if *v.Firewall.Enabled {
					i.Firewall = "enabled"
				}
			}
			if fips = v.FIPS != nil && v.FIPS.Enabled != nil && *v.FIPS.Enabled; fips {
				args = append(args, "fips=1")
			}
			if v.SSH != nil && len(v.SSH.AllowedSources) > 0 {
				if i.Firewall != "enabled" {
					return j, installUnverified
				}
				i.SSHSources, err = d.sshSources(v.SSH.AllowedSources)
				if err != nil {
					return j, err
				}
				i.Packages = append(i.Packages, "firewalld")
			}
			if x := v.DiskEncryption; x != nil {
				j.recoveryRef = x.RecoveryPassphraseRef
				i.DiskEncryption = &anaconda.KickstartEncryption{PCRIDs: x.Unlock.TPM2.PCRIDs}
				if fips {
					i.DiskEncryption.PBKDF = "pbkdf2"
				}
				i.Packages = append(i.Packages, "clevis-dracut", "clevis-luks", "clevis-systemd")
			}
		}
	}
	clone := p.VSphereClone
	var base, dir, cert string
	if clone == nil {
		base, dir, cert, err = d.mediaServer(p.Installer.ArtifactServer)
		if err != nil {
			return j, err
		}
		j.certRef = cert
		i.Collector = collectorAddress(base)
	}
	sub := "/private/os/machines/" + d.name + "/" + d.active.ID
	hardware := object{"interfaces": n.Interfaces, "rootDevice": i.RootDevice(), "serialNumber": root.Serial, "sizeBytes": root.Size, "wwn": root.WWN}
	if root.validVolume() || root.LinuxProof != "" {
		hardware["rootDisk"] = root.selector()
	}
	// The substrate facts read here do not depend on the allocation record.
	var pin portPin
	if d.domain != nil {
		pin.Arm, pin.TPM = "libvirt", d.domain.guest["tpm"]
	} else if pin, err = d.port().pin(engine.Record{}); err != nil {
		return j, err
	}
	target := object{"channel": "delivered-key", "hardware": hardware, "hostKeyRef": hostKeyRef(d.name), "hostKeyType": anaconda.DeliveredKeyType, "physical": pin.Arm == "baremetal", "substrate": pin.Arm, "tpm2": i.DiskEncryption != nil, "portMACs": i.ExpectedMACs}

	if !d.vm() {
		port := object{"endpoint": pin.Endpoint, "userVariable": "controllerUser", "passwordVariable": "controllerPassword", "verify": true, "verification": pin.Verification, "pinnedUUIDVariable": "uuid", "pinnedSerialVariable": "serial"}
		if pin.Bundle != "" {
			port["caVariable"] = "controllerCA"
		}
		controller := object{"endpoint": pin.Endpoint, "credentialsRef": pin.Login, "tlsVerification": pin.Verification, "tlsVerify": true, "trustBundleRef": pin.Bundle, "virtualMedia": installedMediaTrust}

		target["controller"], target["machinePort"] = controller, port
		if h := d.m.Hardware; h != nil {
			firmware, err := firmwareRequest(h.Firmware)
			if err != nil {
				return j, err
			}
			if firmware != nil {
				target["firmware"] = firmware
			}
		}
	} else {
		target["tpm2"] = pin.TPM
	}
	profile := d.m.OS.Install.ProfileRef
	identity := object{"context": d.active.Name, "object": d.name, "ownershipId": d.active.ID, "block": "Machine/" + d.name, "profile": profile}
	requires := object{"fips": fips, "registration": p.Subscription != nil, "rootEncryption": i.DiskEncryption != nil, "tpm2": i.DiskEncryption != nil, "selinux": i.SELinux == "enforcing", "update": false}
	network := object{"document": n.State, "documentPath": "/etc/bootwright/network.yml", "markerPath": "/etc/bootwright/network-marker.json", "checkpointSeconds": 180}
	j.request = object{"version": "os-install-anaconda-v1", "identity": identity, "address": n.Install, "user": i.User, "hostname": i.Hostname, "budgets": osBudgets(), "expectedRelease": p.OS.Version, "markerPath": i.MarkerPath, "hostKeyPath": "/etc/bootwright/host-key.pub", "requires": requires, "selinux": "managed", "network": network, "target": target, "placement": object{"connection": "local"}, "fleetKeyRef": j.keyRef, "installerArguments": args, "servedRoot": dir, "tlsCertificateRef": cert, "private": object{"url": base + sub, "path": dir + sub, "certificateRef": cert}}
	if clone != nil {
		delete(j.request, "private")
		delete(j.request, "tlsCertificateRef")
		requires["cloudInit"] = true
		requires["fips"] = clone.RequireFIPS != nil && *clone.RequireFIPS
		requires["rootEncryption"] = clone.RequireDiskEncryption != nil && *clone.RequireDiskEncryption
		cloud, err := cloneSeed(n, i, root.Size)
		if err != nil {
			return j, err
		}
		j.request["cloudInit"] = cloud
		j.request["kickstart"] = ""
	}
	if j.recoveryRef != "" {
		j.request["diskEncryption"] = object{"recoveryPassphraseRef": j.recoveryRef}
	}
	if p.Subscription != nil {
		ref := p.Subscription.EntitlementRef
		entitlement, ok := d.index["Entitlement/"+ref].Spec.(*api.EntitlementSpec)
		if !ok {
			return j, installUnverified
		}
		j.subscription = &entitlement.RHSM
		rh := j.subscription
		reg := object{"activationKeyRef": rh.ActivationKeyRef, "organizationRef": rh.OrganizationRef, "entitlementRef": ref, "repositories": object{"enable": enable, "disable": disable}, "installSource": p.Installer != nil && p.Installer.PackageSource == "subscription"}
		if sat := rh.Satellite; sat != nil {
			content := satelliteContentURL(sat)
			reg["satellite"] = object{"hostname": sat.Hostname, "contentBaseURL": content, "trustBundleRef": sat.TrustBundleRef, "tlsVerification": "full"}
			if reg["installSource"] == true {
				major, _, _ := strings.Cut(p.OS.Version, ".")
				i.Subscription = &anaconda.KickstartSubscription{Hostname: sat.Hostname, Release: major, ContentBaseURL: content}
				if route != nil && route.register {
					i.Subscription.Proxy = route.address
				}
			}
		}
		if route != nil && route.register {
			u, _ := url.Parse(route.address)
			reg["proxy"] = object{"hostname": u.Hostname(), "port": cmp.Or(u.Port(), "80"), "scheme": u.Scheme}
		}
		i.Packages = append(i.Packages, "subscription-manager")
		j.request["registration"] = reg
	}
	if p.Installer != nil && p.Installer.PackageSource == "subscription" && i.Subscription == nil {
		return j, installUnverified
	}
	if p.Updates == nil || p.Updates.Policy == "" {
		return j, installUnverified
	}
	if p.Updates.Policy != "none" {
		policy := "withinRelease"
		if p.Updates.Policy == "latest" {
			policy = "toLatest"
			major, _, _ := strings.Cut(p.OS.Version, ".")
			j.request["expectedRelease"] = major
		} else if j.subscription == nil || j.subscription.Satellite == nil {
			i.Release = p.OS.Version
		}
		j.request["update"] = object{"policy": policy}
		requires["update"] = true
	}
	if clone != nil {
		return j, nil
	}
	i.Packages = anaconda.SortedUnique(i.Packages)
	i.EnabledServices = anaconda.SortedUnique(i.EnabledServices)
	j.request["kickstart"], err = anaconda.RenderKickstart(i)
	return j, err
}

// OS-75: the artifact server's IPv4 address, which the installer already
// reaches and the role reads the endpoint from, or "" for no endpoint.
func collectorAddress(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	address, err := netip.ParseAddr(u.Hostname())
	if err != nil || !address.Is4() {
		return ""
	}
	return address.String()
}

// OS-72: the generated host keys are the Machine's produced value of OS-24.
func hostKeyRef(machine string) string { return "Machine/" + machine + "/ssh-host-keys" }

func osBudgets() object {
	b := object{"sessions": object{"registration": 900, "unregistration": 300, "update": 3600, "updateCompletion": 300, "inspection": 120}}
	for _, k := range []string{"identity", "installer", "networkApply", "networkReconnect", "reachability", "reboot"} {
		attempts := 24
		if k == "installer" {
			attempts = 240
		}
		b[k] = object{"attemptSeconds": 10, "delaySeconds": 5, "attempts": attempts}
	}
	return b
}

func (p *runtime) sshSources(refs []string) ([]netip.Prefix, error) {
	selected := map[netip.Prefix]bool{}
	add := func(address string) {
		if ip, err := netip.ParseAddr(address); err == nil && ip.Zone() == "" {
			selected[netip.PrefixFrom(ip, ip.BitLen())] = true
		}
	}
	take := func(m *api.MachineSpec) bool {
		if m.Network == nil {
			return false
		}
		found := false
		for _, addr := range m.Network.Addresses {
			add(addr.Address)
			found = true
		}
		for _, addr := range m.Network.Contacts {
			if _, err := netip.ParseAddr(addr.Address); err == nil {
				add(addr.Address)
				found = true
			}
		}
		return found
	}
	controller := false
	for _, o := range p.b.Objects {
		if m, ok := o.Spec.(*api.MachineSpec); ok && m.Access != nil && m.Access.Local != nil {
			if !take(m) {
				return nil, layoutError
			}
			controller = true
		}
	}
	if !controller {
		return nil, layoutError
	}
	for _, ref := range refs {
		if cidr, err := netip.ParsePrefix(ref); err == nil {
			selected[cidr.Masked()] = true
			continue
		}
		m, ok := p.index["Machine/"+ref].Spec.(*api.MachineSpec)
		if !ok || !take(m) {
			return nil, layoutError
		}
	}
	return slices.SortedFunc(maps.Keys(selected), func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) }), nil
}

func satelliteContentURL(sat *api.Satellite) string {
	return cmp.Or(sat.ContentBaseURL, "https://"+sat.Hostname+"/pulp/content")
}
