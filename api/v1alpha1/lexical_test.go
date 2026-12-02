package v1alpha1

import (
	"strings"
	"testing"
)

// A device path is rendered into installer directives and shell words, so a
// line break inside one would start a directive the declaration never made.
func TestDevicePathRejectsNewline(t *testing.T) {
	for name, value := range map[string]string{
		"trailing newline":    "/dev/sda\n",
		"embedded directive":  "/dev/sda\nclearpart --all --initlabel",
		"carriage return":     "/dev/sda\r",
		"newline in segment":  "/dev/disk/by-id/a\nb",
		"leading line break":  "\n/dev/sda",
		"vertical whitespace": "/dev/sda\v",
	} {
		t.Run(name, func(t *testing.T) {
			if ValidLexical("device-path", value) {
				t.Fatalf("%q was admitted", value)
			}
		})
	}
}

// Only letters, digits and the separators stable device names use are
// admitted, so no quote, space or shell metacharacter survives admission.
func TestDevicePathRejectsCharactersOutsideTheSafeSet(t *testing.T) {
	for name, value := range map[string]string{
		"space":          "/dev/disk/by-id/my disk",
		"tab":            "/dev/sd\ta",
		"single quote":   "/dev/sda'",
		"double quote":   `/dev/sda"`,
		"backslash":      `/dev/sd\a`,
		"command":        "/dev/$(reboot)",
		"backtick":       "/dev/`id`",
		"semicolon":      "/dev/sda;reboot",
		"glob":           "/dev/sd*",
		"equals":         "/dev/sda=1",
		"comma":          "/dev/sda,sdb",
		"NUL":            "/dev/sda\x00",
		"non-ASCII":      "/dev/sdá",
		"percent escape": "/dev/sd%61",
	} {
		t.Run(name, func(t *testing.T) {
			if ValidLexical("device-path", value) {
				t.Fatalf("%q was admitted", value)
			}
		})
	}
}

// A device path is a clean absolute descendant of /dev: no traversal, no
// empty or dot segment, and nothing outside that tree.
func TestDevicePathRejectsTraversalAndUncleanPaths(t *testing.T) {
	for name, value := range map[string]string{
		"parent escape":    "/dev/../etc/shadow",
		"parent segment":   "/dev/disk/../sda",
		"parent at end":    "/dev/disk/..",
		"parent only":      "/dev/..",
		"dot segment":      "/dev/./sda",
		"empty segment":    "/dev//sda",
		"trailing slash":   "/dev/sda/",
		"device root":      "/dev/",
		"device directory": "/dev",
		"relative":         "dev/sda",
		"outside /dev":     "/sda",
		"prefix only":      "/devices/sda",
		"empty":            "",
	} {
		t.Run(name, func(t *testing.T) {
			if ValidLexical("device-path", value) {
				t.Fatalf("%q was admitted", value)
			}
		})
	}
}

// The names operators actually select a disk by stay admitted, including the
// stable links udev publishes beneath /dev/disk.
func TestDevicePathAdmitsStableDeviceNames(t *testing.T) {
	for _, value := range []string{
		"/dev/sda",
		"/dev/vda",
		"/dev/nvme0n1",
		"/dev/disk/by-path/pci-0000:00:1f.2-ata-1",
		"/dev/disk/by-id/wwn-0x5000c500a1b2c3d4",
		"/dev/disk/by-id/scsi-SATA_Disk_1.0",
		"/dev/mapper/vg+root-lv_root",
	} {
		if !ValidLexical("device-path", value) {
			t.Fatalf("%q was refused", value)
		}
	}
}

// lexicalRows checks that rule admits every admitted value and refuses every
// refused one.
func lexicalRows(t *testing.T, rule LexicalRule, admitted, refused []string) {
	t.Helper()
	for _, value := range admitted {
		if !ValidLexical(rule, value) {
			t.Errorf("%s refused %q", rule, value)
		}
	}
	for _, value := range refused {
		if ValidLexical(rule, value) {
			t.Errorf("%s admitted %q", rule, value)
		}
	}
}

// An HTTP(S) URL reaches native configuration verbatim, so it is written only
// in RFC 3986's own characters: no whitespace, control, non-ASCII or excluded
// printable character survives admission.
func TestAnHTTPURLIsWrittenInRFC3986Characters(t *testing.T) {
	refused := []string{
		"https://mirror.example.test/rhel 9",
		"https://mirror.example.test/x?a=b c",
		"https://mirror.example.test/x\u00a0y",
		"https://mirror.example.test/x\u0085y",
		"https://mirror.example.test/x\u2028y",
		"https://mirror.example.test/x\u2029y",
		"https://mirror.example.test/x\u200by",
		"https://mirror.example.test/x\ty",
		"https://mirror.example.test/x\x7fy",
		"https://mirror.example.test/m\u00fcnchen",
	}
	for _, excluded := range "\"<>\\^`{|}" {
		refused = append(refused, "https://mirror.example.test/x"+string(excluded)+"y")
	}
	admitted := []string{
		"https://mirror.example.test/rhel9/BaseOS",
		"https://[2001:db8::1]/x",
		"https://mirror.example.test/x?a=b&c=d",
		"https://mirror.example.test/x#frag",
		"https://mirror.example.test/a%20b",
	}
	lexicalRows(t, "http-url", append(admitted, "http://192.0.2.1:8080/os/x/tree"), refused)
	lexicalRows(t, "https-url", admitted, append(refused, "http://192.0.2.1:8080/os/x/tree"))
}

// A proxy endpoint names where every acquisition goes and nothing else: an
// http or https URL with a host, no credential and nothing after its authority.
func TestAProxyEndpointIsABareHTTPAuthority(t *testing.T) {
	lexicalRows(t, "proxy-endpoint",
		[]string{"http://proxy.example.test:3128", "https://proxy.example.test:8443/", "http://192.0.2.10:3128", "http://[2001:db8::1]:3128", "http://proxy"},
		[]string{"http://proxy.example.test:3128/path", "http://proxy.example.test:3128/?q=1", "http://proxy.example.test:3128/#x",
			"http://user@proxy.example.test:3128", "http://user:secret@proxy.example.test:3128", "socks5://proxy.example.test:1080",
			"mailto:proxy@example.test", "proxy.example.test:3128", "http:///", "http://proxy.example.test:3128/é",
			" http://proxy.example.test:3128", "http://" + strings.Repeat("a", 4096) + ".test", ""})
}

// A proxy bypass entry matches destinations without a resolver, so it is a
// wildcard, an address, a block or a name, optionally with a port, and never a
// URL fragment.
func TestAProxyBypassEntryIsAHostAddressOrBlock(t *testing.T) {
	lexicalRows(t, "proxy-bypass",
		[]string{"*", "10.0.0.0/8", "2001:db8::/32", "192.0.2.7", "2001:db8::1", "lab.example.test", ".example.test", "*.example.test",
			"registry.example.test:443", "192.0.2.7:8080", "[2001:db8::1]:443", "LAB.Example.TEST"},
		[]string{"10.0.0.0/33", "lab.example.test/path", "user@lab.example.test", "lab.example.test?", "lab.example.test#", "lab example",
			"lab.example.test.", "*.", ".", "**", "lab.example.test:", "lab.example.test:https", "a:1:2", "[2001:db8::1]", "[2001:db8::1]443",
			"lab_example.test", " lab.example.test", "http://lab.example.test", ""})
}

// A managed Proxy's allowed destination is what squid's dstdomain or dst
// matches exactly, optionally at one port.
func TestAProxyDestinationIsANameSuffixOrAddressAtAnOptionalPort(t *testing.T) {
	lexicalRows(t, "proxy-destination",
		[]string{"registry.redhat.io", ".redhat.com", "quay.io:443", ".example.test:8443", "192.0.2.7", "192.0.2.7:8443", "2001:db8::1",
			"[2001:db8::1]:8443", "localhost", "a:65535"},
		[]string{"*", "*.redhat.com", "10.0.0.0/8", "Registry.redhat.io", "registry.redhat.io.", ".", "..redhat.com", "registry.redhat.io:",
			"registry.redhat.io:0", "registry.redhat.io:08443", "registry.redhat.io:65536", "registry.redhat.io:https", "a:1:2",
			"[2001:db8::1]", "[2001:db8::1]443", "[192.0.2.7]:443", "fe80::1%eth0", "https://registry.redhat.io", "registry.redhat.io/path",
			"registry redhat.io", "lab_example.test", " quay.io", ""})
	for value, want := range map[string]struct {
		host string
		port int
	}{"[2001:DB8:0::1]:8443": {"2001:db8::1", 8443}, "2001:DB8::1": {"2001:db8::1", 0}, ".redhat.com": {".redhat.com", 0}, "quay.io:443": {"quay.io", 443}} {
		if host, port, ok := ProxyDestination(value); !ok || host != want.host || port != want.port {
			t.Errorf("ProxyDestination(%q) = %q, %d, %v", value, host, port, ok)
		}
	}
}

// A repository base URL reaches a Kickstart command line, where '#' ends the
// line and a quote re-tokenizes it.
func TestARepositoryURLRefusesAFragmentOrAQuote(t *testing.T) {
	lexicalRows(t, "repository-url",
		[]string{"https://mirror.example.test/extras", "http://192.0.2.1:8080/extras?arch=x86_64"},
		[]string{"https://mirror.example.test/x#frag", "https://mirror.example.test/x#", "https://mirror.example.test/it's", `https://mirror.example.test/a"b`})
}

func TestASystemdUnitNameIsOneToken(t *testing.T) {
	lexicalRows(t, "systemd-unit",
		[]string{"chronyd", "sshd", "qemu-guest-agent", "cockpit.socket", "kdump", "getty@tty1.service", "dev-sda1.device", "a:b_c", strings.Repeat("a", 255)},
		[]string{"sshd\n%post", "my service", "a,b", "a#b", `a\x2db`, "a'b", `a"b`, "-sshd", ".sshd", "%post", "a/b", "a$b", "s\u00fcd", strings.Repeat("a", 256)})
}

func TestAPackageEntryIsAPackageSpec(t *testing.T) {
	lexicalRows(t, "package-spec",
		[]string{"chrony", "kernel-*", "*-devel", "@container-tools", "@^minimal-environment", "@nodejs:18/common", "bash-5.1.8-9.el9.x86_64", "libstdc++", "tar?", "glibc-langpack-[a-z][a-z]", "vim-enhanced-2:8.2~rc1^git", "_x"},
		[]string{"%end", "%post", "-kernel", "a#b", "touch${IFS}/x", "a,b", "bad package", "a'b", `a"b`, `a\b`, "a{b}", "p\u00e4ck", "a\nb", ".x"})
}

func TestAKickstartTokenCarriesNoSeparator(t *testing.T) {
	lexicalRows(t, "kickstart-token",
		[]string{"en_US.UTF-8", "sr_RS@latin", "us", "de-latin1-nodeadkeys", "Etc/UTC", "America/Port-au-Prince", "a%b"},
		[]string{"%post", "us#x", "en_US,de_DE", "a b", "a'b", `a"b`, `a\b`, "a\tb", "a\u00a0b", "\u00e9", "a\x7fb", "a\nb", "a\u2028b"})
}

func TestAnInterfaceNameIsALinuxInterfaceName(t *testing.T) {
	lexicalRows(t, "ifname",
		[]string{strings.Repeat("e", 15), "enp1s0", "eno1", "eth0", "bond0.100", "br-ceph-public", "a+b_c"},
		[]string{strings.Repeat("e", 16), "eth0/1", "eth0:1", ".", "..", "eth0\n%post", "eth 0", "\u00ebth0", "eth0'", `eth0"`})
}

// A bridge name is an interface name without the `+` firewalld reads as an
// interface wildcard, because a managed network puts its bridge in zone
// trusted by name, which would pull every matching interface into that zone.
func TestABridgeNameRefusesFirewalldsWildcard(t *testing.T) {
	lexicalRows(t, "bridge",
		[]string{strings.Repeat("b", 15), "virbr0", "virbr-lab", "br_lab.10"},
		[]string{"virbr+", "+", "a+b", strings.Repeat("b", 16), ".", "..", "eth0/1", "eth 0"})
}

// cephadm reserves the leading underscore for special host labels; only
// _admin, which keeps the admin keyring under /etc/ceph, is qualified.
func TestACephHostLabelAdmitsOnlyTheQualifiedSpecialLabel(t *testing.T) {
	lexicalRows(t, "ceph-host-label",
		[]string{"_admin", "ceph-mon", "storage", "rgw.objects", "a_b", strings.Repeat("l", 128)},
		[]string{"_no_schedule", "_no_conf_keyring", "_no_autotune_memory", "_admins", "_", "-mon", ".mon", "a b", "a:b", strings.Repeat("l", 129), ""})
}

const lexicalDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// A repository path component follows the OCI distribution grammar, so
// admission refuses what a container runtime would refuse to pull.
func TestImageAndRegistryPathsFollowTheOCIGrammar(t *testing.T) {
	refusedComponents := []string{"Bad", "a+b", "a!b", "-a", "a..b", "a_-b", "a___b", "a.", "_a"}
	admittedComponents := []string{"a.b", "a_b", "a__b", "a--b", "ocp-v4.0-art-dev", "ubi9"}
	for _, rule := range []LexicalRule{LexicalRegistry, LexicalRegistryBase} {
		admitted, refused := []string{"registry.example.test:5000", "registry.example.test"}, []string{}
		for _, component := range admittedComponents {
			admitted = append(admitted, "registry.example.test/team/"+component)
		}
		for _, component := range refusedComponents {
			refused = append(refused, "registry.example.test/team/"+component)
		}
		lexicalRows(t, rule, admitted, refused)
	}
	admitted, refused := []string{"registry.example.test/squid:V6.10-Beta_1", "registry.example.test/squid@SHA256:" + strings.ToUpper(lexicalDigest[7:])}, []string{}
	for _, component := range admittedComponents {
		admitted = append(admitted, "registry.example.test/"+component+":1", "registry.example.test/"+component+"@"+lexicalDigest)
	}
	for _, component := range refusedComponents {
		refused = append(refused, "registry.example.test/"+component+":1", "registry.example.test/"+component+"@"+lexicalDigest)
	}
	lexicalRows(t, "image", admitted, append(refused, "registry.example.test/squid:latest", "squid:6.10", "registry.example.test:5000", "squid@"+lexicalDigest))
}

func TestRegistryHostsAreAHostWithAnOptionalPortAndNoPath(t *testing.T) {
	lexicalRows(t, "registry-host",
		[]string{"cp.icr.io", "registry.example.test:5000", "192.0.2.10", "192.0.2.10:5000", "[2001:db8::1]:5000"},
		[]string{"cp.icr.io/cp", "registry.example.test:5000/team", "https://cp.icr.io", "cp.icr.io/", "/cp.icr.io", "user@cp.icr.io", "cp.icr.io:99999", "cp icr.io", "Cp.icr.io", ""})
}

// A download mirror is an HTTPS base URL the controller stage appends a
// release path to, so nothing after the path and no escape in it survives.
func TestMirrorURLsAreHTTPSBaseURLs(t *testing.T) {
	lexicalRows(t, "mirror-url",
		[]string{"https://mirror.example.test/helm", "https://mirror.example.test:443/helm", "https://mirror.example.test", "https://192.0.2.1/tools/", "https://[2001:db8::1]/tools", "https://mirror.example.test:8443/helm", "https://[2001:db8::1]:8443/tools"},
		[]string{"http://mirror.example.test/helm", "https://mirror.example.test:65536/helm", "https://mirror.example.test/helm?q", "https://mirror.example.test/helm?",
			"https://mirror.example.test/helm#f", "https://mirror.example.test/helm#", "https://user@mirror.example.test/helm", "https://mirror.example.test/a%2Fb",
			"https://mirror.example.test/" + strings.Repeat("a", 4096), "https://Mirror.example.test/helm", "https://mirror.example.test/rhel 9", ""})
}

func TestExternalArtifactMirrorURLStillUsesTheDefaultHTTPSPort(t *testing.T) {
	const managed = "https://mirror.example.test:8443/tools"
	if !ValidArtifactMirrorEndpoint(managed) || ValidLexical(LexicalArtifactMirrorURL, managed) {
		t.Fatal("an external mirror URL admitted a non-default port or a managed endpoint refused it")
	}
}

func TestCanonicalImageLowercasesOnlyTheDigest(t *testing.T) {
	upper := "SHA256:" + strings.ToUpper(lexicalDigest[7:])
	for value, want := range map[string]string{
		"registry.example.test/squid@" + upper:              "registry.example.test/squid@" + lexicalDigest,
		"registry.example.test:5000/squid@" + lexicalDigest: "registry.example.test:5000/squid@" + lexicalDigest,
		"registry.example.test/squid:V6.10-Beta":            "registry.example.test/squid:V6.10-Beta",
		"Registry.Example.Test/Squid:V1":                    "Registry.Example.Test/Squid:V1",
	} {
		if got := CanonicalImage(value); got != want {
			t.Errorf("CanonicalImage(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestNativeVersionStringsAreBoundedWithoutProviderGrammar(t *testing.T) {
	lexicalRows(t, "native-version", []string{"latest", "invalid version?", "--option-like", "1:other+build", "sha256:not-a-digest", "9.9.2.0-é"}, []string{"", "bad\nversion", "bad\x00version", strings.Repeat("a", 1025), "9.9\u00850", "9.9\u009f0", "9.9 0", "9.9 0", "9.9\xff0"})
	lexicalRows(t, "package-repository", []string{"https://packages.example.test/ceph/other"}, []string{"http://packages.example.test/ceph", "https://user:secret@packages.example.test/ceph", "https://packages.example.test/ceph#fragment"})
}

func TestPackageRepositoryAdmitsOnlyWhatTheGuestAcquisitionFetches(t *testing.T) {
	prefix := "https://packages.example.test/"
	longest := prefix + strings.Repeat("a", 1798-len(prefix))
	lexicalRows(t, "package-repository", []string{longest, longest + "/", "https://packages.example.test/ceph/.hidden/x", "https://packages.example.test/ceph/x..y"},
		[]string{longest + "a", prefix + strings.Repeat("a", 2048-len(prefix)), "https://packages.example.test/ceph/../x", "https://packages.example.test/ceph/./x", "https://packages.example.test/ceph/%2e%2e/x",
			"https://packages.example.test/ceph/%2E/x", "https://packages.example.test/ceph/..", "https://packages.example.test/ceph%5cx"})
}

func TestDNFRepositoryIDsAreLiteral(t *testing.T) {
	lexicalRows(t, LexicalDNFRepositoryID, []string{"snapshot:baseos_9.8", "AppStream", strings.Repeat("a", 90)},
		[]string{"", "*", "baseos?", "https://mirror.example.test", "baseos\n", "@System", strings.Repeat("a", 91)})
}

func TestCryptoSubpolicyIsOneModuleName(t *testing.T) {
	lexicalRows(t, LexicalCryptoSubpolicy, []string{"AD-SUPPORT", "OSPP", "NO-ENFORCE-EMS", "local_1", strings.Repeat("A", 64)},
		[]string{"", "FIPS:AD-SUPPORT", "-AD", "_AD", "AD SUPPORT", "AD.SUPPORT", "AD/SUPPORT", "AD\n", strings.Repeat("A", 65)})
}

func TestCLIVersionAdmitsAnyExactPublisherReleaseTagAndNoLatest(t *testing.T) {
	lexicalRows(t, "cli-version", []string{"1.2.3", "v1.2.3", "v1.9.0-rc.0", "4.22.0-rc.1", "1.2.3+build", "1.02.3", "v1.2", "4.18.0-okd-scos.8", strings.Repeat("1", 95), "v" + strings.Repeat("1", 95)},
		[]string{"", "latest", "v", "vlatest", "latest-1", "Latest", "-1.2.3", "1.2 3", "1.2.3/x", "1.2.3:x", "1.2.3~rc", "v1.2.3\n", strings.Repeat("1", 96), "v" + strings.Repeat("1", 96)})
}

func TestKubernetesLabelGrammar(t *testing.T) {
	lexicalRows(t, "kubernetes-label-key", []string{"plain", "example.test/Zone_Name", "kubernetes.io/role", strings.Repeat("a", 63)}, []string{"", "bad/key/extra", "Upper.Example/key", "bad space", "/empty", "example.test/", strings.Repeat("a", 64)})
	lexicalRows(t, "kubernetes-label-value", []string{"", "rack.A", "A_b-9", strings.Repeat("a", 63)}, []string{"bad value", "a/b", "_start", "end-", strings.Repeat("a", 64)})
}

func TestExactClusterReleaseGrammar(t *testing.T) {
	lexicalRows(t, "cluster-release", []string{"4.21.15", "4.22.0-rc.1", "4.18.0-okd-scos.8"}, []string{"4.21", "latest", "4.22.0-", "4.22.0/evil", "v4.22.0"})
}

func TestExactOSReleaseGrammar(t *testing.T) {
	lexicalRows(t, "os-release", []string{"9.8", "10.0", "11.2", "9.10", "1.0"}, []string{"", "9", "09.8", "9.08", "9.8.1", "rhel9", "0.1", "9.", ".8", "9.8 ", "v9.8", "9,8", "9.00"})
}

func TestOSVersionGrammarAdmitsAMajorOrAMajorAndMinor(t *testing.T) {
	lexicalRows(t, "os-version", []string{"9", "10", "9.8", "10.0", "11.2", "9.10", "1.0", "1"}, []string{"", "09", "09.8", "9.08", "9.8.1", "rhel9", "0", "0.1", "9.", ".8", "9.8 ", " 9", "v9", "v9.8", "9,8", "9.00", strings.Repeat("9", 65)})
}

func TestAnArtifactMirrorLeavesRoomForTheLongestClientPath(t *testing.T) {
	base := "https://mirror.example.test/"
	fits := base + strings.Repeat("a", maxMirrorURLBytes-maxArtifactMirrorSuffix-len(base))
	lexicalRows(t, "artifact-mirror-url", []string{"https://mirror.example.test/tools", fits}, []string{fits + "a", "http://mirror.example.test/tools", "https://mirror.example.test/tools?x"})
	if !validMirrorURL(fits + "/helm/v" + strings.Repeat("1", 95)) {
		t.Fatal("the longest derived helm mirror of an admitted artifact mirror is refused")
	}
}
