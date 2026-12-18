package anaconda

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diskid"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func goldenBase() Installation {
	return Installation{Address: "192.0.2.10", Collector: "192.0.2.5", Prefix: 24, Interface: "eno1", InterfaceType: "ethernet", Gateway: "192.0.2.1", Nameservers: []string{"192.0.2.53", "2001:db8::53"},
		Hostname: "m1.example.test", User: "lifecycle", RootWWN: "0x5000c500a1b2c3d4", RootSerial: "SER123", RootSizeBytes: 1 << 40,
		Language: "en_US.UTF-8", Keyboard: "us", Timezone: "UTC", SELinux: "enforcing", MarkerPath: "/etc/bootwright/install-marker.json",
		Packages: []string{"nmstate", "openssh-server", "sudo"}, EnabledServices: []string{"sshd"}, ExpectedMACs: []string{"52:54:00:00:00:01", "52:54:00:00:00:02"}}
}

type goldenShape struct {
	name  string
	input Installation
}

func goldenShapes() []goldenShape {
	clears := []ClearTarget{
		{SerialNumber: "DSER1", SizeBytes: 1 << 39, Intervals: diskid.MetadataClearRegions(1 << 39)},
		{DeviceName: "/dev/disk/by-id/wwn-0x5000c500a1b2c3d5", WWN: "0x5000c500a1b2c3d5", SerialNumber: "DSER2", SizeBytes: 1 << 39, Intervals: diskid.MetadataClearRegions(1 << 39)},
	}
	subscription := &KickstartSubscription{Hostname: "sat.example.test", Release: "9", ContentBaseURL: "https://sat.example.test/pulp/content"}
	shape := func(name string, change func(*Installation)) goldenShape {
		input := goldenBase()
		change(&input)
		return goldenShape{name, input}
	}
	return []goldenShape{
		shape("base", func(*Installation) {}),
		shape("guest-no-serial", func(i *Installation) { i.RootSerial, i.RawBIOSUUID = "", true }),
		shape("encryption", func(i *Installation) { i.DiskEncryption = &KickstartEncryption{} }),
		shape("encryption-pcr-fips", func(i *Installation) {
			i.DiskEncryption = &KickstartEncryption{PBKDF: "pbkdf2", PCRIDs: []int{0, 7}}
			i.HomePartition = "none"
		}),
		shape("subscription", func(i *Installation) { i.Subscription = subscription }),
		shape("subscription-encryption", func(i *Installation) {
			i.Subscription = subscription
			i.DiskEncryption = &KickstartEncryption{PCRIDs: []int{7}}
		}),
		shape("customized", func(i *Installation) {
			i.Repositories = []Repository{{ID: "extra", BaseURL: "https://repo.example.test/x", GPGKeyURL: "https://repo.example.test/key"}, {ID: "b", BaseURL: "https://repo.example.test/b"}}
			i.Release, i.Formats, i.AdditionalLocale = "9.4", "de_DE.UTF-8", []string{"de_DE.UTF-8"}
			i.NTPServers, i.Firewall = []string{"ntp1.example.test"}, "enabled"
			i.SSHSources = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/64")}
			i.WeakDeps, i.ExcludeDocs, i.DisabledServices, i.HomePartition = "--exclude-weakdeps", true, []string{"kdump"}, "automatic"
		}),
		shape("clear", func(i *Installation) { i.ClearTargets = clears }),
		shape("clear-encryption", func(i *Installation) {
			i.ClearTargets = clears
			i.DiskEncryption = &KickstartEncryption{}
		}),
		shape("clear-wwn", func(i *Installation) { i.ClearTargets = clears[1:] }),
		shape("vlan-over-bond", func(i *Installation) {
			i.Interface, i.InterfaceType, i.VLANBase, i.VLANID = "bond0.10", "vlan", "bond0", 10
			i.BondPorts, i.BondOptions = []string{"eno1", "eno2"}, []string{"mode=802.3ad", "miimon=100"}
			i.DiskEncryption = &KickstartEncryption{}
		}),
		shape("bond", func(i *Installation) {
			i.Interface, i.InterfaceType = "bond0", "bond"
			i.BondPorts, i.BondOptions = []string{"eno1", "eno2"}, []string{"mode=active-backup", "arp_ip_target=192.0.2.1,192.0.2.2"}
		}),
		shape("no-mac", func(i *Installation) { i.ExpectedMACs = nil }),
	}
}

// TestKickstartGolden pins the Kickstart bytes of each input shape:
// ./scripts/go test ./internal/anaconda -run TestKickstartGolden -update
func TestKickstartGolden(t *testing.T) {
	var lines []string
	for _, shape := range goldenShapes() {
		out, err := RenderKickstart(shape.input)
		if err != nil {
			t.Fatal(shape.name, err)
		}
		lines = append(lines, fmt.Sprintf("%s kickstart=%x", shape.name, sha256.Sum256([]byte(out))))
	}
	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("testdata", "kickstart.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run with -update to write it", err)
	}
	if string(want) != got {
		t.Errorf("Kickstart bytes changed; rerun with -update if intended\n--- golden\n%s\n--- got\n%s", want, got)
	}
}
