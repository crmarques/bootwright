//go:build linux && amd64

package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// corpusAddressRanges are the ranges any planning corpus address may fall in:
// documentation (RFC 5737, RFC 3849), loopback and link-local.
var corpusAddressRanges = corpusPrefixes("192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10")

// corpusReviewedPrefixes are the private prefixes a corpus value may name
// exactly, the proxy bypass supernets, and corpusClusterRanges the OpenShift
// default cluster and service networks a corpus CIDR under a network key may
// name within; a host address in them is not a network.
var (
	corpusReviewedPrefixes = corpusPrefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")
	corpusClusterRanges    = corpusPrefixes("10.128.0.0/14", "172.30.0.0/16")
	corpusNetworkKeys      = []string{"cidr", "clusterNetwork", "machineNetwork", "serviceNetwork"}
)

func corpusPrefixes(texts ...string) []netip.Prefix {
	var prefixes []netip.Prefix
	for _, text := range texts {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}
	return prefixes
}

// corpusReviewedHosts are the public registry, vendor and API group hosts a
// planning corpus input may name (testdata/planning/README.md).
var corpusReviewedHosts = []string{"bootwright.io", "docker.io", "cp.icr.io", "icr.io", "quay.io", "registry.access.redhat.com", "registry.redhat.io"}

// corpusPublicSuffixes are the last labels that make a two-label name a domain;
// any two-letter last label is a country code. A name of three labels or more
// is a domain whatever its last label.
var corpusPublicSuffixes = []string{"ai", "app", "biz", "cloud", "com", "dev", "edu", "gov", "info", "int", "io", "mil", "net", "org", "xyz"}

// corpusInternalSuffixes are the last labels of a private network's names: a
// two-label name ending in one is a real host, not a Ceph or YAML name.
var corpusInternalSuffixes = []string{"corp", "home", "internal", "intra", "intranet", "lan", "local", "localdomain", "private"}

// corpusCephNameKeys hold Ceph service and resource type names, and
// corpusCephNative matches a zone pool or NVMe-oF name a plan golden shows:
// each is dotted but names no host unless it ends in a public suffix.
var (
	corpusCephNameKeys = []string{"backend_service", "resource_type", "serviceRef", "service_id"}
	corpusCephNative   = regexp.MustCompile(`^[a-z0-9-]+\.rgw\.|^nvmeof\.`)
)

// corpusReservedNames are the reserved top-level names (RFC 2606, RFC 6761) and
// example second-level domains a corpus domain may end in.
var corpusReservedNames = []string{"test", "example", "invalid", "localhost", "example.com", "example.net", "example.org"}

var (
	corpusIPv4    = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?:/\d{1,2})?\b`)
	corpusIPv6    = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*(?:/\d{1,3})?`)
	corpusMAC     = regexp.MustCompile(`(?i)\b[0-9a-f]{2}(?::[0-9a-f]{2}){5}\b|\b[0-9a-f]{2}(?:-[0-9a-f]{2}){5}\b|\b[0-9a-f]{4}\.[0-9a-f]{4}\.[0-9a-f]{4}\b`)
	corpusBareMAC = regexp.MustCompile(`(?i)^[0-9a-f]{12}$`)
	corpusByID    = regexp.MustCompile(`/dev/disk/by-id/[^\s"'\x60]+`)
	corpusByIDOK  = regexp.MustCompile(`^wwn-0x[56]0{13}[0-9a-f]{2}$|(?:EXAMPLE|SYNTHETIC)-`)
	corpusDomain  = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]*(?:\.[a-z0-9-]+)*\.[a-z]{2,}\b`)
	corpusVersion = regexp.MustCompile(`^v?\d+(?:\.\d+){0,2}$`)
	corpusWWN     = regexp.MustCompile(`^0x60000000000000[0-9a-f]{2}$`)
)

func corpusAddressAllowed(key string, prefix netip.Prefix) bool {
	if prefix.Bits() == 0 && prefix.Addr().IsUnspecified() {
		return true
	}
	within := func(allowed netip.Prefix) bool {
		return allowed.Contains(prefix.Addr()) && prefix.Bits() >= allowed.Bits()
	}
	if slices.Contains(corpusReviewedPrefixes, prefix) || slices.ContainsFunc(corpusAddressRanges, within) {
		return true
	}
	return slices.Contains(corpusNetworkKeys, key) && prefix.Bits() < prefix.Addr().BitLen() && slices.ContainsFunc(corpusClusterRanges, within)
}

func corpusPublicSuffix(name string) bool {
	labels := strings.Split(strings.ToLower(name), ".")
	last := labels[len(labels)-1]
	return len(last) == 2 || slices.Contains(corpusPublicSuffixes, last)
}

func corpusDomainAllowed(name string) bool {
	name = strings.ToLower(name)
	labels := strings.Split(name, ".")
	last := labels[len(labels)-1]
	if len(labels) == 2 && len(last) != 2 && !slices.Contains(corpusPublicSuffixes, last) && !slices.Contains(corpusInternalSuffixes, last) {
		return true
	}
	return slices.ContainsFunc(corpusReservedNames, func(reserved string) bool { return name == reserved || strings.HasSuffix(name, "."+reserved) }) ||
		slices.ContainsFunc(corpusReviewedHosts, func(host string) bool { return name == host || strings.HasSuffix(name, "."+host) })
}

// corpusMACAllowed admits the documentation MAC block (RFC 7042) and a
// locally administered address.
func corpusMACAllowed(mac string) bool {
	hex := strings.NewReplacer(":", "", "-", "", ".", "").Replace(strings.ToLower(mac))
	var pairs []string
	for i := 0; i+2 <= len(hex); i += 2 {
		pairs = append(pairs, hex[i:i+2])
	}
	mac = strings.Join(pairs, ":")
	first, err := strconv.ParseUint(mac[:2], 16, 8)
	return strings.HasPrefix(mac, "00:00:5e:00:53:") || err == nil && first&0x02 != 0
}

// corpusLeaks names each value or comment of one corpus YAML file, in every
// document, that may be real.
func corpusLeaks(data []byte) []string {
	var leaks []string
	var walk func(node *yaml.Node, key string)
	walk = func(node *yaml.Node, key string) {
		for _, comment := range []string{node.HeadComment, node.LineComment, node.FootComment} {
			leaks = append(leaks, corpusValueLeaks("", comment)...)
		}
		switch node.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, child := range node.Content {
				walk(child, key)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				walk(node.Content[i], "")
				walk(node.Content[i+1], node.Content[i].Value)
			}
		case yaml.ScalarNode:
			leaks = append(leaks, corpusValueLeaks(key, node.Value)...)
		}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var document yaml.Node
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return leaks
		}
		if err != nil {
			return append(leaks, "unparsable YAML: "+err.Error())
		}
		walk(&document, "")
	}
}

func corpusValueLeaks(key, value string) []string {
	var leaks []string
	switch key {
	case "release":
		if corpusVersion.MatchString(value) {
			return nil
		}
	case "serialNumber":
		if !strings.HasPrefix(value, "EXAMPLE-") && !strings.HasPrefix(value, "SYNTHETIC-") {
			leaks = append(leaks, "the serial number "+value)
		}
	case "wwn":
		if !corpusWWN.MatchString(strings.ToLower(value)) {
			leaks = append(leaks, "the WWN "+value)
		}
	}
	for _, match := range corpusMAC.FindAllString(value, -1) {
		if !corpusMACAllowed(match) {
			leaks = append(leaks, "the MAC "+match)
		}
	}
	if bare := strings.TrimSpace(value); corpusBareMAC.MatchString(bare) && (strings.Contains(strings.ToLower(key), "mac") || strings.Contains(strings.ToLower(key), "hwaddr")) && !corpusMACAllowed(bare) {
		leaks = append(leaks, "the MAC "+bare)
	}
	for _, match := range corpusByID.FindAllString(value, -1) {
		if !corpusByIDOK.MatchString(strings.TrimPrefix(match, "/dev/disk/by-id/")) {
			leaks = append(leaks, "the disk identifier "+match)
		}
	}
	for _, match := range corpusIPv4.FindAllString(value, -1) {
		if prefix, ok := corpusPrefix(match); ok && !corpusAddressAllowed(key, prefix) {
			leaks = append(leaks, "the address "+match)
		}
	}
	for _, match := range corpusIPv6.FindAllString(corpusMAC.ReplaceAllString(value, ""), -1) {
		if prefix, ok := corpusPrefix(match); ok && !corpusAddressAllowed(key, prefix) {
			leaks = append(leaks, "the address "+match)
		}
	}
	for _, match := range corpusDomain.FindAllString(value, -1) {
		cephName := (slices.Contains(corpusCephNameKeys, key) || corpusCephNative.MatchString(match)) && !corpusPublicSuffix(match)
		if !corpusDomainAllowed(match) && !cephName {
			leaks = append(leaks, "the domain "+match)
		}
	}
	return leaks
}

func corpusPrefix(text string) (netip.Prefix, bool) {
	if prefix, err := netip.ParsePrefix(text); err == nil {
		return prefix.Masked(), true
	}
	if address, err := netip.ParseAddr(text); err == nil {
		return netip.PrefixFrom(address, address.BitLen()), true
	}
	return netip.Prefix{}, false
}

// corpusTextLeaks reads a file that is not YAML, such as a plan golden, line
// by line as values with no key.
func corpusTextLeaks(data []byte) []string {
	var leaks []string
	for _, line := range strings.Split(string(data), "\n") {
		leaks = append(leaks, corpusValueLeaks("", line)...)
	}
	return leaks
}

// corpusFileLeaks checks private terms first because a structural diagnostic
// can include an address or identifier from the file verbatim.
func corpusFileLeaks(path string, data []byte, privateTerms []string) []string {
	lower := bytes.ToLower(data)
	for _, term := range privateTerms {
		term = strings.ToLower(strings.TrimSpace(term))
		if term != "" && bytes.Contains(lower, []byte(term)) {
			return []string{"a locally configured private term"}
		}
	}
	switch filepath.Ext(path) {
	case ".md":
		return nil
	case ".yaml":
		return corpusLeaks(data)
	default:
		return corpusTextLeaks(data)
	}
}

// The planning corpus uses invented inputs. Local sessions can also protect
// newline-delimited terms without recording them in the repository.
func TestThePlanningCorpusHoldsNoRealLookingValue(t *testing.T) {
	t.Parallel()
	privateTerms := strings.Split(os.Getenv("BOOTWRIGHT_CORPUS_PRIVATE_TERMS"), "\n")
	files := 0
	for _, root := range []string{planningCorpus, filepath.Join("testdata", "plans")} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files++
			for _, leak := range corpusFileLeaks(path, data, privateTerms) {
				t.Errorf("%s holds %s", path, leak)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files == 0 {
		t.Fatal("walked no file")
	}
}

// The guard fails on each planted real-looking value and passes on the
// invented forms the corpus uses.
func TestTheCorpusGuardRefusesPlantedRealValues(t *testing.T) {
	t.Parallel()
	clean := []byte("# hosts live under example.test\nrelease: \"9.9.1\"\nclusterNetwork:\n  - cidr: 10.128.0.0/16\nserviceNetwork: [172.30.0.0/20]\nnoProxy: [10.0.0.0/8]\nimage: cp.icr.io/cp/ibm-ceph/ceph-9-rhel9\nhost: ceph-01.machines.example.test\n" +
		"v6: 2001:db8::10/64\nmac: 02:00:00:01:01:01\nother: 00:00:5e:00:53:0a\nserialNumber: SYNTHETIC-0001\nwwn: \"0x6000000000000001\"\nmacAddress: 020000010101\npath: /dev/disk/by-id/wwn-0x5000000000000001\nbackend_service: ingress.rgw.default\nhost: mirror.example.test\n---\nkind: Secret\n")
	if leaks := corpusLeaks(clean); len(leaks) != 0 {
		t.Fatalf("the clean values leak %v", leaks)
	}
	for planted, want := range map[string]string{
		"address: 8.8.8.8\n":                                      "the address 8.8.8.8",
		"network: 100.64.0.0/10\n":                                "the address 100.64.0.0/10",
		"bmc: https://10.20.30.40/redfish/v1\n":                   "the address 10.20.30.40",
		"v6: 2a00:1450::1\n":                                      "the address 2a00:1450::1",
		"url: https://portal.bank.gov.br/api\n":                   "the domain portal.bank.gov.br",
		"host: mirror.corp.com\n":                                 "the domain mirror.corp.com",
		"host: bmc01.datacenter.intra\n":                          "the domain bmc01.datacenter.intra",
		"kind: Secret\n---\nhost: mirror.corp.com\n":              "the domain mirror.corp.com",
		"# mirrored from mirror.corp.com\nkind: Secret\n":         "the domain mirror.corp.com",
		"kind: Secret # at 8.8.8.8\n":                             "the address 8.8.8.8",
		"macAddress: 3c:ec:ef:12:34:56\n":                         "the MAC 3c:ec:ef:12:34:56",
		"serialNumber: S3Z9NX0M123456\n":                          "the serial number S3Z9NX0M123456",
		"wwn: \"0x5000c500a1b2c3d4\"\n":                           "the WWN 0x5000c500a1b2c3d4",
		"release: 4.18 at 8.8.8.8\n":                              "the address 8.8.8.8",
		"bmc: https://10.129.30.40/redfish/v1\n":                  "the address 10.129.30.40",
		"bmc: https://172.30.4.5/redfish/v1\n":                    "the address 172.30.4.5",
		"cidr: 10.129.30.40/32\n":                                 "the address 10.129.30.40/32",
		"release: 10.20.30.40\n":                                  "the address 10.20.30.40",
		"host: mirror.intra\n":                                    "the domain mirror.intra",
		"host: mirror.corp\n":                                     "the domain mirror.corp",
		"host: nas.local\n":                                       "the domain nas.local",
		"host: git.internal\n":                                    "the domain git.internal",
		"host: gw.lan\n":                                          "the domain gw.lan",
		"macAddress: 3C-EC-EF-12-34-56\n":                         "the MAC 3C-EC-EF-12-34-56",
		"macAddress: 3cec.ef12.3456\n":                            "the MAC 3cec.ef12.3456",
		"macAddress: 3cecef123456\n":                              "the MAC 3cecef123456",
		"path: /dev/disk/by-id/wwn-0x5000c500a1b2c3d4\n":          "the disk identifier /dev/disk/by-id/wwn-0x5000c500a1b2c3d4",
		"path: /dev/disk/by-id/nvme-Samsung_SSD_S45NNA0M123456\n": "the disk identifier /dev/disk/by-id/nvme-Samsung_SSD_S45NNA0M123456",
		"backend_service: mirror.corp.com\n":                      "the domain mirror.corp.com",
		"name: zone.rgw.corp.com\n":                               "the domain zone.rgw.corp.com",
	} {
		if leaks := corpusLeaks([]byte(planted)); !slices.Contains(leaks, want) {
			t.Errorf("%q leaks %v, want %q", planted, leaks, want)
		}
	}
	if leaks := corpusTextLeaks([]byte("block mirror\n  names mirror.corp.com\n")); !slices.Contains(leaks, "the domain mirror.corp.com") {
		t.Errorf("a golden line leaks %v", leaks)
	}
}

func TestTheCorpusGuardProtectsLocallyConfiguredTerms(t *testing.T) {
	terms := []string{" ", " Example Protected Label ", "mirror.corp.com"}
	for _, path := range []string{"sample.md", "sample.yaml", "sample.golden"} {
		for _, content := range []string{"# eXaMpLe PrOtEcTeD LaBeL\n", "host: mirror.corp.com\n"} {
			if leaks := corpusFileLeaks(path, []byte(content), terms); !slices.Equal(leaks, []string{"a locally configured private term"}) {
				t.Errorf("%s reported %q for a protected term", path, leaks)
			}
		}
		if leaks := corpusFileLeaks(path, []byte("# synthetic fixture\n"), terms); len(leaks) != 0 {
			t.Errorf("%s reported %q for a clean fixture", path, leaks)
		}
	}
}

const capturedFixtureSuffix = ".capture.txt"

var (
	capturedFields           = []string{"hostnames", "users", "addresses", "machine-id", "boot-id", "invocation-ids", "timestamps", "paths"}
	capturedUsers            = []string{"ALL", "root", "fixture-user", "fixture-group"}
	capturedIDs              = regexp.MustCompile("(?i)(?:\\b[0-9a-f]{32}\\b|\\b[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\\b)")
	capturedDate             = regexp.MustCompile("\\b[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9]{2}:[0-9]{2}:[0-9]{2}")
	capturedHeader           = regexp.MustCompile("^(?:Matching Defaults entries for|Runas and Command-specific defaults for|User) +([^ :]+)(?: +(?:may run the following commands +)?on +([^ :]+))?")
	capturedHome             = regexp.MustCompile("/home/([^/[:space:]]+)")
	capturedRunAs            = regexp.MustCompile("^\\s*(?:RunAsUsers|RunAsGroups):\\s*(.*)$")
	capturedDefaultsIdentity = regexp.MustCompile("^\\s*Defaults[>:]\\s*([^,[:space:]]+(?:\\s*,\\s*[^,[:space:]]+)*)")
)

func capturedFixtureLeaks(data []byte, privateTerms []string) []string {
	header, body, _ := strings.Cut(string(data), "\n")
	fields, present := strings.CutPrefix(header, "Scrubbed: ")
	if !present {
		return []string{"no declared scrub fields"}
	}
	if fields != "none" {
		seen := map[string]bool{}
		for _, field := range strings.Split(fields, ", ") {
			if !slices.Contains(capturedFields, field) || seen[field] {
				return []string{"invalid or repeated scrub field"}
			}
			seen[field] = true
		}
	}
	if strings.TrimSpace(body) == "" {
		return []string{"no captured output"}
	}
	if len(corpusFileLeaks(capturedFixtureSuffix, []byte(body), privateTerms)) != 0 {
		return []string{"unapproved address, hostname, identifier or private term"}
	}
	var leaks []string
	for _, line := range strings.Split(body, "\n") {
		if matched := capturedHeader.FindStringSubmatch(line); matched != nil {
			if !slices.Contains(capturedUsers, matched[1]) {
				leaks = append(leaks, "unapproved sudo user")
			}
			if host := matched[2]; host != "" && host != "localhost" && !strings.HasSuffix(host, ".example.test") {
				leaks = append(leaks, "unapproved sudo hostname")
			}
		}
		for _, pattern := range []*regexp.Regexp{capturedRunAs, capturedDefaultsIdentity} {
			if matched := pattern.FindStringSubmatch(line); matched != nil {
				for _, identity := range strings.Split(matched[1], ",") {
					if !slices.Contains(capturedUsers, strings.TrimLeft(strings.TrimSpace(identity), "!%")) {
						leaks = append(leaks, "unapproved sudo binding identity")
					}
				}
			}
		}
		for _, match := range capturedHome.FindAllStringSubmatch(line, -1) {
			if !slices.Contains(capturedUsers, match[1]) {
				leaks = append(leaks, "unapproved home directory")
			}
		}
		for _, id := range capturedIDs.FindAllString(line, -1) {
			if strings.Trim(id, "0-") != "" {
				leaks = append(leaks, "unreplaced identifier")
			}
		}
		for _, timestamp := range capturedDate.FindAllString(line, -1) {
			if timestamp != "2000-01-01 00:00:00" && timestamp != "2000-01-01T00:00:00" {
				leaks = append(leaks, "unreplaced timestamp")
			}
		}
	}
	return leaks
}

// The owner stages only scrubbed fixtures. Missing roots are valid until
// the first captures are available, including on a clean pre-capture tree.
func TestCapturedFixturesPassTheNameAndAddressGuard(t *testing.T) {
	t.Parallel()
	privateTerms := strings.Split(os.Getenv("BOOTWRIGHT_CORPUS_PRIVATE_TERMS"), "\n")
	for _, root := range []string{
		"internal/controller/privilege/testdata",
		"internal/desiredstate/inputfs/testdata",
		"ansible/collections/ansible_collections/bootwright/core/tests/unit/fixtures/unit-removal",
	} {
		path := filepath.Join("..", "..", root)
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, capturedFixtureSuffix) {
				return err
			}
			if !entry.Type().IsRegular() {
				t.Errorf("%s must be a plain capture file", root)
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, leak := range capturedFixtureLeaks(data, privateTerms) {
				t.Errorf("%s: %s", root, leak)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Error(err)
		}
	}
}

func TestCapturedFixtureGuardRefusesUnscrubbedFields(t *testing.T) {
	t.Parallel()
	const header = "Scrubbed: hostnames, users, addresses\n"
	clean := header + "Matching Defaults entries for fixture-user on fixture.example.test:\n    log_input\n" +
		"User fixture-user may run the following commands on fixture.example.test:\n    RunAsUsers: ALL, root\n" +
		"Listen=192.0.2.12\n"
	if got := capturedFixtureLeaks([]byte(clean), nil); len(got) != 0 {
		t.Fatalf("scrubbed sample: %v", got)
	}
	for name, plant := range map[string]string{
		"address":      clean + "Listen=8.8.8.8\n",
		"domain":       clean + "Host=internal.invalid-domain.com\n",
		"username":     strings.ReplaceAll(clean, "fixture-user", "unscrubbed-user"),
		"host":         strings.ReplaceAll(clean, "fixture.example.test", "barehost"),
		"missing":      strings.TrimPrefix(clean, header),
		"unknown":      strings.Replace(clean, "addresses", "unsupported", 1),
		"invocation":   clean + "InvocationID=0123456789abcdeffedcba9876543210\n",
		"time":         clean + "ActiveEnterTimestamp=Mon 2026-12-06 12:00:00 UTC\n",
		"partial time": clean + "ActiveEnterTimestamp=Sat 2000-01-01 14:37:52 UTC\n",
		"run-as":       strings.Replace(clean, "ALL, root", "ALL, localuser", 1),
		"defaults":     clean + "    Defaults>root, sample-local-user log_input\n",
		"home":         clean + "WorkingDirectory=/home/localuser/\n",
		"policy term":  clean + "PRIVATE-CAPTURE-EXAMPLE\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got := capturedFixtureLeaks([]byte(plant), []string{"private-capture-example"}); len(got) == 0 {
				t.Fatal("guard accepted the planted field")
			}
		})
	}
}

func captureHostCommandChanges(data string) []string {
	allowed := []string{
		"record listing /usr/bin/sudo -n -ll",
		"record show /usr/bin/systemctl --no-pager show --property=LoadState,ActiveState,SubState,UnitFileState,FragmentPath,DropInPaths,Type,NeedDaemonReload,Result -- \"$unit\"",
		"record status /usr/bin/systemctl --no-pager --lines=0 status -- \"$unit\"",
	}
	seen := map[string]bool{}
	var changes []string
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") || !strings.Contains(line, "systemctl") && !strings.Contains(line, "sudo ") {
			continue
		}
		if !slices.Contains(allowed, line) || seen[line] {
			changes = append(changes, line)
		}
		seen[line] = true
	}
	for _, line := range allowed {
		if !seen[line] {
			changes = append(changes, "missing "+line)
		}
	}
	return changes
}

func TestHostFactCaptureUsesOnlyApprovedNativeQueries(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "capture-host-facts"))
	if err != nil {
		t.Fatal(err)
	}
	if changes := captureHostCommandChanges(string(script)); len(changes) != 0 {
		t.Fatalf("capture query allowlist differs: %v", changes)
	}
	for _, command := range []string{"/usr/bin/systemctl stop sample.service", "/usr/bin/sudo -n /usr/bin/id"} {
		if changes := captureHostCommandChanges(string(script) + "\n" + command); !slices.Contains(changes, command) {
			t.Fatalf("capture query check misses %q", command)
		}
	}
}
