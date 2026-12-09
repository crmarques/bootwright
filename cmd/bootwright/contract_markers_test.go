//go:build linux && amd64

package main

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/storage/ceph"
)

// cephMarkerSources maps each Ceph plugin source that names a marker record,
// a file a Markers store keeps beneath a Ceph host root, to the
// implementations whose workers read or write it. The shared worker sources
// name every Ceph implementation whose worker derives from them.
func cephMarkerSources() map[string][]string {
	core, host := ceph.Implementation, ceph.HostImplementation
	export, smb, replication, signon := ceph.ConsumerImplementation, ceph.SMBImplementation, ceph.ReplicationImplementation, ceph.SignOnImplementation
	return map[string][]string{
		// Explicit credential updates are bounded commands; no lifecycle block consumes their journal.
		"ceph_admin_credentials_native.py": nil,
		"ceph_monitoring_logins_native.py": nil,
		"ceph_native.py":                   {core, host, export, smb, replication, signon, ceph.KeptImplementation, ceph.KeptHostImplementation},
		"ceph_native_bootstrap.py":         {core, export, smb, replication, signon},
		"ceph_native_dashboard.py":         {core, export, smb, replication, signon},
		"ceph_native_osd.py":               {core, export, smb, replication, signon},
		"ceph_native_registry.py":          {core, host, export, smb, replication, signon},
		"ceph_native_resources.py":         {core, export, smb, replication, signon},
		"ceph_native_nfs.py":               {core, smb, signon},
		"ceph_native_nvmeof.py":            {core, signon},
		"ceph_native_object.py":            {core, signon},
		"ceph_native_observability.py":     {core, signon},
		"ceph_monitoring_template.py":      {core, signon},
		"ceph_native_stretch.py":           {core, host, signon},
		"ceph_native_kept.py":              {ceph.KeptImplementation},
		"ceph_native_units.py":             {core, signon},
		"ceph_tunnel_custody.py":           {core, signon},
		"ceph_host_runtime.py":             {host, core, signon},
		"ceph_packages.py":                 {host},
		"ceph_export_native.py":            {export},
		"ceph_smb_native.py":               {smb},
		"ceph_replication_native.py":       {replication},
		"ceph_signon_native.py":            {signon},
	}
}

// cephMarkerNames is every marker record name, or literal fragment of one, the
// Ceph sources carry: TestEveryCephMarkerNameIsDeclared holds it to them, and
// each is a proof identifier of the implementations its sources name.
func cephMarkerNames() []string {
	return []string{
		"-attempt", "-attempt-%d.json", "-complete", "-id", "-pulled.json", ".json", "auth.json", "auxiliary-",
		"bootstrap~attempt", "bootstrap~completed", "bootstrap~enrollment", "bootstrap~output-source", "bootstrap~prepared", "bootstrap~protocol",
		"bootstrap~scope", "cache~directory", "cache~directory-intent", "cache~pending", "cache~ready", "call-home~accepted", "ceph-%s-%s.lock", "ceph-context-%s.lock",
		"ceph-retired-%s.json",
		"client~applied", "client~attempt", "client~generator", "client~owner", "cluster~artifact", "cluster~owner",
		"cluster~teardown", "complete.json", "dashboard~credential-update", "dashboard~port", "dashboard~port-repair",
		"dashboard~redeploy", "dashboard~redeployed", "decision.json", "device-identities.json", "device~identities",
		"enrollment~attempt", "enrollment~complete", "export~", "export~complete", "export~facts", "export~rgw-attempt",
		"export~scope", "filesystem~", "filesystem~id", "filesystem~owner", "gateway~", "kept-host-removal~attempt",
		"kept-host-removal~complete", "kept-host~zap", "kept~unused", "manager~ports", "manifest.json",
		"monitoring-log-config~attempt", "monitoring-log-config~complete", "monitoring-template~attempt",
		"monitoring-template~complete", "native-removal~config", "native-removal~sshd", "native-removal~sshd-reloaded",
		"nfs-export~attempt", "nfs-pool~id", "nfs-pool~owner", "nvmeof~attempt", "nvmeof~complete",
		"object-bucket~attempt", "object-user~attempt", "osd-device~", "osd-device~identity", "osd-device~intent",
		"osd-device~lv-clear", "osd-device~lv-cleared", "osd-device~purge", "osd-device~window", "osd-window~attempt",
		"owner.json", "physical-device-binding.json", "podman-auth.json", "policy.json", "policy~attempt", "policy~id",
		"policy~owner", "pool~", "pull-attempt-%d.json", "pulled.json", "rbd~", "registry~file", "registry~inode",
		"registry~intent", "registry~pending", "registry~removal", "registry~removed", "registry~rotated",
		"registry~rotating", "registry~route", "replication~", "replication~image", "rgw-root~owner", "route.json",
		"runtime-profile.json", "scope.json", "service~attempt", "service~complete", "service~inputs", "setting-",
		"smb~applied", "smb~attempt", "ssh~authorization", "ssh~policy", "stretch~attempt", "stretch~complete",
		"subvolume-group~", "subvolume~", "subvolume~owner", "synthetic.json",
		"tiebreaker-removal~attempt", "tiebreaker-removal~complete", "transport-file~ready", "transport-file~relabeled",
		"transport-file~reserved", "transport~directory", "transport~intent", "transport~ready", "transport~relabel",
		"transport~reserved", "tunnel-config~attempt", "tunnel-config~complete", "tunnel-config~reissue", "tunnel~config-intent", "tunnel~configured",
		"tunnel~manager-files", "tunnel~mgr-source", "tunnel~mounted", "tunnel~redeploy", "tunnel~stage", "unit~inputs",
		"verified.json",
	}
}

const cephMarkerProof = "marker:"

var (
	cephLeaseName  = regexp.MustCompile(`(?m)^(?:LEASE_NAME|LEASE_GATE) = "([^"\n]+\.lock)"`)
	cephMarkerCall = regexp.MustCompile(`markers\.(?:read|write(?:_anonymous)?)\(`)
	cephJournalKey = regexp.MustCompile(`journal_key\("([a-zA-Z0-9_.-]+)"(?:,\s*"([a-zA-Z0-9_.-]+)")?(?:,|\))`)
	// cephMarkerJSON is a quoted record name; cephMarkerOperand is a quoted
	// operand of a concatenation that builds one.
	cephMarkerJSON    = regexp.MustCompile(`"([^"\\\n]*\.json)"`)
	cephMarkerOperand = regexp.MustCompile(`"([^"\\\n]*)"\s*\+|\+\s*"([^"\\\n]*)"`)
)

// cephMarkerLiterals finds quoted record names and the literal components of
// journal keys, with the sources that carry them. It also records quoted
// fragments that still build filenames in the host and package journals.
func cephMarkerLiterals() (map[string][]string, []string) {
	found, sources := map[string][]string{}, []string(nil)
	assets := ansible.Automation()
	for _, name := range slices.Sorted(maps.Keys(assets)) {
		if !strings.HasPrefix(name, automationCollection+"plugins/") || path.Ext(name) != ".py" {
			continue
		}
		text := string(assets[name])
		leases := cephLeaseName.FindAllStringSubmatch(text, -1)
		if len(leases) == 0 && !cephMarkerCall.MatchString(text) && !strings.Contains(text, "class Markers") && !strings.Contains(text, "journal_key(") {
			continue
		}
		source := path.Base(name)
		sources = append(sources, source)
		add := func(literal string) {
			if strings.ContainsFunc(literal, func(r rune) bool { return 'a' <= r && r <= 'z' }) && !slices.Contains(found[literal], source) {
				found[literal] = append(found[literal], source)
			}
		}
		for _, lease := range leases {
			add(lease[1])
		}
		for line := range strings.SplitSeq(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for _, match := range cephJournalKey.FindAllStringSubmatch(line, -1) {
				family := match[1] + "~"
				if match[2] != "" {
					family += match[2]
				}
				add(family)
			}
			for _, match := range cephMarkerJSON.FindAllStringSubmatch(line, -1) {
				add(match[1])
			}
			builds := cephMarkerJSON.MatchString(line)
			start := len(line)
			if call := cephMarkerCall.FindStringIndex(line); call != nil {
				start = call[1]
			}
			if builds {
				start = 0
			}
			for _, match := range cephMarkerOperand.FindAllStringSubmatch(line[start:], -1) {
				add(match[1] + match[2])
			}
		}
	}
	return found, sources
}

// cephMarkerProofs is each Ceph implementation's marker proof identifiers.
func cephMarkerProofs() map[string][]string {
	proofs, sources := map[string][]string{}, cephMarkerSources()
	found, _ := cephMarkerLiterals()
	for _, literal := range cephMarkerNames() {
		named := map[string]bool{}
		for _, source := range found[literal] {
			for _, implementation := range sources[source] {
				named[implementation] = true
			}
		}
		for implementation := range named {
			proofs[implementation] = append(proofs[implementation], cephMarkerProof+literal)
		}
	}
	return proofs
}

// TestEveryCephMarkerNameIsDeclared holds the declared Ceph marker record
// names to the literals the sources that keep Markers records carry, and each
// such source to the implementations it names, so a renamed, added or removed
// marker changes the proof identifiers of the contract goldens that list it.
// A name built only from values, with no quoted record name or operand, is
// outside what it sees.
func TestEveryCephMarkerNameIsDeclared(t *testing.T) {
	t.Parallel()
	found, sources := cephMarkerLiterals()
	known := cephMarkerSources()
	for _, source := range sources {
		if _, ok := known[source]; !ok {
			t.Errorf("%s keeps Markers records but cephMarkerSources names no implementation for it", source)
		}
	}
	for source := range known {
		if !slices.Contains(sources, source) {
			t.Errorf("cephMarkerSources names %s, which keeps no Markers record: remove it", source)
		}
	}
	if _, found := found["cluster~owner"]; !found {
		t.Error(`the scan no longer finds the cluster owner key`)
	}
	declared := cephMarkerNames()
	for _, literal := range slices.Sorted(maps.Keys(found)) {
		if !slices.Contains(declared, literal) {
			t.Errorf("%q in %s is a Ceph marker record name the contract does not declare: add it to cephMarkerNames", literal, strings.Join(found[literal], ", "))
		}
	}
	for _, literal := range declared {
		if _, ok := found[literal]; !ok {
			t.Errorf("%q is declared but no Ceph source carries it: remove it from cephMarkerNames", literal)
		}
	}
	if !slices.IsSorted(declared) || len(slices.Compact(slices.Clone(declared))) != len(declared) {
		t.Error("cephMarkerNames is not sorted and unique")
	}
}
