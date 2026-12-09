package ceph

import (
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/storage/cephcluster"
	"github.com/crmarques/bootwright/internal/trust"
)

const FIPSKernelEnabled, FIPSPolicy = "1", "FIPS"

type HostFIPS struct {
	Kernel string `json:"kernel"`
	Policy string `json:"policy"`
}

func (f *HostFIPS) proved(admitted []string) bool {
	if f == nil || f.Kernel != FIPSKernelEnabled {
		return false
	}
	modules := strings.Split(f.Policy, ":")
	if modules[0] != FIPSPolicy {
		return false
	}
	seen := map[string]bool{}
	for _, module := range modules[1:] {
		if seen[module] || !slices.Contains(admitted, module) {
			return false
		}
		seen[module] = true
	}
	return true
}

func fipsSubpolicies(node api.Value) []string {
	modules := node.Get("fips", "subpolicies").Strings()
	if len(modules) == 0 {
		return nil
	}
	modules = slices.Clone(modules)
	slices.Sort(modules)
	return modules
}

func bindProvidedHost(r *Request, c api.Catalog, m api.Object, node api.Value, tiebreaker, bootstrap, addressRef string) error {
	name := cephcluster.NativeHostname(node)
	if tiebreaker == "" || node.Get("name").Text() != tiebreaker || node.Get("name").Text() == bootstrap {
		return cephUnsupportedTopology.Fail("Machine/"+m.Name()+" is provided, and a provided Machine joins a Ceph cluster only as its stretch tiebreaker, which runs a MON alone",
			"select a Bootwright-installed Machine for Ceph host "+name+", or make it spec.topology.stretch.tiebreaker.node")
	}
	if !machine.ProvidedHostnameRequested(m) {
		return cephUnsupportedTopology.Fail("the provided tiebreaker Machine/"+m.Name()+" does not ask Bootwright to set its hostname, and cephadm admits a host only under its own hostname "+name,
			"add hostname: {} under spec.os.provided of Machine/"+m.Name()+", so Bootwright sets the host's name to its fqdn address")
	}
	fleet, declared := machine.FleetKey(c)
	if !declared {
		return cephUnsupportedTopology.Fail("the provided tiebreaker Machine/"+m.Name()+" is dialed with the fleet SSH key, and the Environment declares none",
			"set Environment spec.remoteMachinesAccessKey.keyRef to an sshKeyPair Secret and authorize its public half for user "+r.ClusterSSHUser+" on Machine/"+m.Name())
	}
	ssh, ok := machine.SSH(m)
	user := ssh.User
	if _, enrolled := machine.BootstrapOf(m); enrolled {
		login := m.Spec().Get("access", "lifecycle")
		user = login.Get("user").Text()
		if login.Get("privateKeyRef").Text() == r.ClusterKeyRef {
			return cephUnsupportedTopology.Fail("the managed tiebreaker login cannot use the native Ceph cluster SSH key", "declare a dedicated lifecycle key on Machine/"+m.Name())
		}
	}
	if !ok || user != r.ClusterSSHUser || ssh.KnownHostsRef == "" || ssh.PrivateKeyRef == fleet || ssh.PrivateKeyRef == r.ClusterKeyRef {
		return cephUnsupportedTopology.Fail("the provided tiebreaker Machine/"+m.Name()+" needs SSH access as the cluster SSH user with a pinned host key, and Ceph dials it with the fleet key, which the Machine never names",
			"declare access.ssh on Machine/"+m.Name()+" with user "+r.ClusterSSHUser+" and knownHostsRef pinning its host key, keep its auth for operator sessions only (operatorIdentity or a key of its own), and authorize the public half of Secret "+fleet+" (bootwright secret show --name "+fleet+" --part public-key) for user "+r.ClusterSSHUser+" on that host")
	}
	if len(r.Hosts) > 0 && fleet != r.Hosts[0].SSHKeyRef {
		return cephUnsupportedTopology.Fail("core Ceph currently requires one fleet SSH key for its guests", "declare a shared fleet identity distinct from the native cluster identity")
	}
	if address, declared := infrastructureservices.AddressOf(m, "fqdn"); declared && address != name {
		return failure("api.invariant", "native Ceph hostname differs from the provided Machine hostname", "set topology.nodes[].fqdn to the Machine's declared fqdn")
	}
	if addressRef != "" {
		address, err := infrastructureservices.ResolveAddress(m, addressRef)
		if err != nil {
			return err
		}
		if address != ssh.Address {
			return cephUnsupportedTopology.Fail("spec.cephadm.addressRef resolves separately from provided Machine "+m.Name()+" fleet SSH", "select an addressRef resolving to the Machine access.ssh.addressRef address; separate orchestration addresses are not implemented")
		}
	}
	r.Hosts = append(r.Hosts, Host{Name: name, Machine: m.Name(), Address: ssh.Address, User: user, Port: ssh.Port, Devices: []Device{}, Labels: node.Get("labels").Strings(),
		Location: map[string]string{}, SSHKeyRef: fleet, KnownHostsRef: ssh.KnownHostsRef, Provided: true, FIPSSubpolicies: fipsSubpolicies(node), SELinux: machine.SELinuxManagement(m, c)})
	return nil
}

func (s ClusterScope) proveProvidedPins(contextName string, material map[string]secrets.Material) error {
	for _, host := range s.Hosts {
		if !host.Provided {
			continue
		}
		key, err := machine.BoundHostKey(contextName, host.Machine, host.Address, host.Port, host.KnownHostsRef, material)
		if err != nil {
			return err
		}
		if s.Security != nil && s.Security.FIPS {
			if err := fipsHostKey(host, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func providedTransport(h Host) error {
	return cephTiebreakerUnproved.Fail("the Ceph host preparation could not prove its transport boundary with the provided tiebreaker Machine/"+h.Machine+" at "+machine.SSHHost(h.Address, h.Port),
		"inspect the retained operation evidence; when the SSH session itself was refused, authorize the public half of the fleet key Secret "+h.SSHKeyRef+" (bootwright secret show --name "+h.SSHKeyRef+" --part public-key) for user "+h.User+" on Machine/"+h.Machine+
			", check that it offers the host key Secret "+h.KnownHostsRef+" pins and that the controller reaches it, then repeat the operation")
}

func providedRegistration(h Host, satellite SubscriptionSource) error {
	return cephPackageUnproved.Fail("the Ceph host package preparation refused its request, source or result on the provided tiebreaker Machine/"+h.Machine+", which takes its RHEL dependencies from the Satellite "+satellite.Hostname+" through its own registration",
		"the adapter detail names the refusing step; declare spec.os.provided.subscription.entitlementRef on Machine/"+h.Machine+" so Bootwright converges its registration onto the Satellite "+satellite.Hostname+
			", or register it with that Satellite so that /etc/yum.repos.d/redhat.repo holds exactly one enabled BaseOS and one enabled AppStream repository beneath "+satellite.ContentBaseURL+
			", check that the IBM Ceph repository serves the authored package selection to the host, then apply again")
}

func pinnedHostKey(h Host, e lifecycle.Execution) (trust.HostKey, error) {
	value, err := materialPart(e.Material, h.KnownHostsRef, secrets.ValuePart)
	if err != nil {
		return trust.HostKey{}, err
	}
	defer clear(value)
	key, err := trust.ParseKnownHostsLine(string(value), h.Address, h.Port)
	if err != nil {
		return trust.HostKey{}, cephHostKeyInvalid.Fail("the SSH host key Secret "+h.KnownHostsRef+" of Machine/"+h.Machine+" is not one known-hosts entry for "+machine.SSHHost(h.Address, h.Port),
			"author access.ssh.knownHostsRef on Machine/"+h.Machine+" as one known-hosts entry for "+machine.SSHHost(h.Address, h.Port))
	}
	return key, nil
}

func fipsHostKey(h Host, key trust.HostKey) error {
	remedy := "pin an ECDSA or an RSA (2048 bits or more) host key of Machine/" + h.Machine + " in Secret " + h.KnownHostsRef + "; a FIPS-mode host offers no Ed25519 key"
	switch key.Type {
	case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		return nil
	case "ssh-rsa":
		if bits, ok := rsaBits(key.PublicKey); ok && bits >= 2048 {
			return nil
		}
		return failure("api.value", "FIPS Ceph refuses the RSA host key that Secret "+h.KnownHostsRef+" pins for Machine/"+h.Machine+": it is not at least 2048 bits", remedy)
	}
	return failure("api.value", "FIPS Ceph refuses the "+key.Type+" host key that Secret "+h.KnownHostsRef+" pins for Machine/"+h.Machine, remedy)
}

func rsaBits(encoded string) (int, bool) {
	blob, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return 0, false
	}
	fields := [][]byte{}
	for len(blob) > 0 && len(fields) < 3 {
		if len(blob) < 4 {
			return 0, false
		}
		size := binary.BigEndian.Uint32(blob)
		if uint64(size) > uint64(len(blob)-4) {
			return 0, false
		}
		fields, blob = append(fields, blob[4:4+size]), blob[4+size:]
	}
	if len(fields) != 3 || string(fields[0]) != "ssh-rsa" {
		return 0, false
	}
	return new(big.Int).SetBytes(fields[2]).BitLen(), true
}

func selinuxNotEnforcing(machineName, management string) error {
	host := "a Ceph host"
	if machineName != "" {
		host = "Ceph host Machine/" + machineName
	}
	remedy := "make " + host + " enforce the targeted policy, with SELINUX=enforcing and SELINUXTYPE=targeted in /etc/selinux/config, no selinux=0 or enforcing=0 kernel argument and getenforce reporting Enforcing, or set its spec.selinux.management to managed so Bootwright converges it"
	if management == "managed" {
		remedy = "apply again, so the SELinux preparation of " + host + " converges it; when that refuses, follow its remedy"
	}
	return cephPreconditionUnmet.Fail(host+" does not prove SELinux enforcing the targeted policy, which Ceph requires; the native error names the first part that does not hold",
		remedy+"; the block changed nothing on any Ceph host before the check")
}

func fipsNotEnabled(machineName string, admitted []string) error {
	host := "a provided Ceph host"
	if machineName != "" {
		host = "provided Ceph host Machine/" + machineName
	}
	policy := "exactly " + FIPSPolicy
	if len(admitted) > 0 {
		policy = FIPSPolicy + " alone or followed by subpolicies among " + strings.Join(admitted, ", ")
	}
	return failure("api.value", host+" does not report FIPS mode: /proc/sys/crypto/fips_enabled must read exactly "+FIPSKernelEnabled+" and /etc/crypto-policies/state/current "+policy,
		"when the kernel reads 0, enable FIPS mode on "+host+" (fips-mode-setup --enable, then reboot); when the crypto policy carries another subpolicy, set it on that host (update-crypto-policies --set "+FIPSPolicy+", then reboot) or admit that subpolicy in spec.topology.nodes[].fips.subpolicies of its storage node; then apply again; Bootwright never switches a host's FIPS mode or crypto policy")
}

func EnrollmentClusterKey(catalog api.Catalog, machineName string) string {
	for _, cluster := range catalog.OfKind(api.CephCluster) {
		topology := cluster.Spec().Get("topology")
		tiebreaker := topology.Get("stretch", "tiebreaker", "node").Text()
		for _, node := range topology.Get("nodes").Items() {
			if tiebreaker != "" && node.Get("name").Text() == tiebreaker && node.Get("machineRef").Text() == machineName {
				return cluster.Spec().Get("cephadm", "clusterSSH", "keyRef").Text()
			}
		}
	}
	return ""
}
