//go:build linux && amd64

package main

import (
	"bytes"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// corpusAddressRanges are the ranges a planning corpus address may fall in:
// documentation (RFC 5737, RFC 3849), private (RFC 1918, RFC 4193), loopback
// and link-local.
var corpusAddressRanges = func() []netip.Prefix {
	var ranges []netip.Prefix
	for _, text := range []string{
		"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32",
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7",
		"127.0.0.0/8", "::1/128", "169.254.0.0/16", "fe80::/10",
	} {
		ranges = append(ranges, netip.MustParsePrefix(text))
	}
	return ranges
}()

// corpusReviewedHosts are the public registry, vendor and API group hosts a
// planning corpus input may name (testdata/planning/README.md).
var corpusReviewedHosts = []string{"bootwright.io", "cp.icr.io", "icr.io", "quay.io", "registry.access.redhat.com", "registry.redhat.io"}

// corpusPublicSuffixes are the last labels that make a dotted name a public
// domain; any two-letter last label is a country code.
var corpusPublicSuffixes = []string{"ai", "app", "biz", "cloud", "com", "dev", "edu", "gov", "info", "int", "io", "mil", "net", "org"}

var (
	corpusIPv4   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?:/\d{1,2})?\b`)
	corpusIPv6   = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*(?:/\d{1,3})?`)
	corpusDomain = regexp.MustCompile(`(?i)\b[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+\b`)
)

func corpusAddressAllowed(prefix netip.Prefix) bool {
	if prefix.Bits() == 0 && prefix.Addr().IsUnspecified() {
		return true
	}
	return slices.ContainsFunc(corpusAddressRanges, func(allowed netip.Prefix) bool {
		return allowed.Contains(prefix.Addr()) && prefix.Bits() >= allowed.Bits()
	})
}

func corpusDomainAllowed(name string) bool {
	name = strings.ToLower(name)
	labels := strings.Split(name, ".")
	last := labels[len(labels)-1]
	if last == "test" || last == "example" || last == "invalid" || last == "localhost" {
		return true
	}
	if len(labels) >= 2 && labels[len(labels)-2] == "example" && slices.Contains([]string{"com", "net", "org"}, last) {
		return true
	}
	public := len(last) == 2 && strings.Trim(last, "abcdefghijklmnopqrstuvwxyz") == "" || slices.Contains(corpusPublicSuffixes, last)
	return !public || slices.ContainsFunc(corpusReviewedHosts, func(host string) bool { return name == host || strings.HasSuffix(name, "."+host) })
}

// corpusLeaks names each value of one corpus file that may be real: the name
// of the owner's organization, an address outside corpusAddressRanges, and a
// public domain off the reviewed list. A release string is no address.
func corpusLeaks(data []byte) []string {
	var leaks []string
	if bytes.Contains(bytes.ToLower(data), []byte("bndes")) {
		leaks = append(leaks, "the organization name bndes")
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return append(leaks, "unparsable YAML: "+err.Error())
	}
	var walk func(node *yaml.Node, key string)
	walk = func(node *yaml.Node, key string) {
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
	walk(&document, "")
	return leaks
}

func corpusValueLeaks(key, value string) []string {
	var leaks []string
	if key != "release" {
		for _, match := range corpusIPv4.FindAllString(value, -1) {
			if prefix, ok := corpusPrefix(match); ok && !corpusAddressAllowed(prefix) {
				leaks = append(leaks, "the address "+match)
			}
		}
	}
	for _, match := range corpusIPv6.FindAllString(value, -1) {
		if prefix, ok := corpusPrefix(match); ok && !corpusAddressAllowed(prefix) {
			leaks = append(leaks, "the address "+match)
		}
	}
	for _, match := range corpusDomain.FindAllString(value, -1) {
		if !corpusDomainAllowed(match) {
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

// No planning corpus file names the owner's organization, an address outside
// the documentation, private, loopback and link-local ranges, or a public
// domain off the reviewed list (OD3: the inputs are invented).
func TestThePlanningCorpusHoldsNoRealLookingValue(t *testing.T) {
	t.Parallel()
	files := 0
	err := filepath.WalkDir(planningCorpus, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		if strings.HasSuffix(path, ".md") {
			if bytes.Contains(bytes.ToLower(data), []byte("bndes")) {
				t.Errorf("%s names the organization bndes", path)
			}
			return nil
		}
		for _, leak := range corpusLeaks(data) {
			t.Errorf("%s holds %s", path, leak)
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("walked %d files: %v", files, err)
	}
}

// The guard fails on a planted public address, a planted public domain off the
// reviewed list and the organization's name, and passes on a private range,
// a reviewed registry host and a release string.
func TestTheCorpusGuardRefusesPlantedRealValues(t *testing.T) {
	t.Parallel()
	clean := []byte("release: \"9.9.1.2\"\nnetwork: 10.132.0.0/14\nimage: cp.icr.io/cp/ibm-ceph/ceph-9-rhel9\nhost: ceph-01.machines.example.test\nv6: 2001:db8::10/64\nmac: 02:00:00:01:01:01\n")
	if leaks := corpusLeaks(clean); len(leaks) != 0 {
		t.Fatalf("the clean values leak %v", leaks)
	}
	for planted, want := range map[string]string{
		"address: 8.8.8.8\n":                    "the address 8.8.8.8",
		"network: 100.64.0.0/10\n":              "the address 100.64.0.0/10",
		"v6: 2a00:1450::1\n":                    "the address 2a00:1450::1",
		"url: https://portal.bank.gov.br/api\n": "the domain portal.bank.gov.br",
		"host: mirror.corp.com\n":               "the domain mirror.corp.com",
		"name: BNDES-mirror\n":                  "the organization name bndes",
	} {
		if leaks := corpusLeaks([]byte(planted)); !slices.Contains(leaks, want) {
			t.Errorf("%q leaks %v, want %q", planted, leaks, want)
		}
	}
}
