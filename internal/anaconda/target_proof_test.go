package anaconda

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeDisk is one /sys/class/block entry of a synthetic installer host. An
// empty dev marks a device that is not a disk the %pre may read, such as the
// installer's own device-mapper root.
type fakeDisk struct {
	name, dev, seq, wwid, serial string
	size                         string
	// nvme writes the identity as an NVMe namespace reports it: wwid on the
	// disk and the controller's native serial.
	usb, nvme bool
}

type installerHost struct {
	disks []fakeDisk
	// links maps a /dev/disk/by-id path to the node it resolves to.
	links map[string]string
	macs  []string
	// uuid is the controller's; reads, when set, is what Linux reports.
	uuid, reads string
	// storageExists makes the storage include directory exist already, a
	// failing command outside any named check.
	storageExists bool
}

type proofRun struct {
	output, include, refusal, console string
	err                               error
}

func writeAttribute(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// runTargetProof runs the rendered %pre with bash against a synthetic sysfs
// and /dev: block attributes under a temporary tree, and readlink, the
// block-device test, lsblk, blockdev and the descriptor open answering from it.
func runTargetProof(t *testing.T, input Installation, host installerHost) proofRun {
	t.Helper()
	rendered, err := RenderKickstart(input)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(rendered, "\n")
	start, end := -1, -1
	for index, line := range lines {
		if strings.HasPrefix(line, "%pre ") && start < 0 {
			start = index
		}
		if line == "%end" && start >= 0 && end < 0 {
			end = index
		}
	}
	if start < 0 || end < 0 {
		t.Fatalf("the Kickstart renders no %%pre section")
	}
	root := t.TempDir()
	net, blocks := filepath.Join(root, "net"), filepath.Join(root, "block")
	for index, mac := range host.macs {
		nic := filepath.Join(net, "eno"+string(rune('1'+index)))
		device, driver := filepath.Join(root, "devices", filepath.Base(nic)), filepath.Join(root, "drivers", "ixgbe")
		writeAttribute(t, filepath.Join(nic, "address"), []byte(mac+"\n"))
		writeAttribute(t, filepath.Join(device, "vendor"), []byte("0x8086\n"))
		if err := os.MkdirAll(driver, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, link := range [][2]string{{device, filepath.Join(nic, "device")}, {driver, filepath.Join(device, "driver")}} {
			if err := os.Symlink(link[0], link[1]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, disk := range host.disks {
		entry := filepath.Join(blocks, disk.name)
		if disk.usb {
			physical := filepath.Join(root, "devices", "pci0000:00", "usb1", "1-1", disk.name)
			if err := os.MkdirAll(physical, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(blocks, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(physical, entry); err != nil {
				t.Fatal(err)
			}
		}
		writeAttribute(t, filepath.Join(entry, "hidden"), []byte("0\n"))
		writeAttribute(t, filepath.Join(entry, "ro"), []byte("0\n"))
		writeAttribute(t, filepath.Join(entry, "removable"), []byte("0\n"))
		if disk.dev != "" {
			writeAttribute(t, filepath.Join(entry, "dev"), []byte(disk.dev+"\n"))
		}
		if disk.seq != "" {
			writeAttribute(t, filepath.Join(entry, "diskseq"), []byte(disk.seq+"\n"))
		}
		if disk.size != "" {
			writeAttribute(t, filepath.Join(entry, "test-size"), []byte(disk.size+"\n"))
		}
		switch {
		case disk.nvme:
			writeAttribute(t, filepath.Join(entry, "wwid"), []byte(disk.wwid+"\n"))
			writeAttribute(t, filepath.Join(entry, "device", "serial"), []byte(disk.serial+"  \n"))
		default:
			if disk.wwid != "" {
				writeAttribute(t, filepath.Join(entry, "device", "wwid"), []byte(disk.wwid+"\n"))
			}
			if disk.serial != "" {
				writeAttribute(t, filepath.Join(entry, "device", "vpd_pg80"), vpdSerial(disk.serial))
			}
		}
	}
	reads := host.uuid
	if host.reads != "" {
		reads = host.reads
	}
	writeAttribute(t, filepath.Join(root, "product_uuid"), []byte(strings.ToUpper(reads)+"\n"))
	links := []string{}
	for path, node := range host.links {
		links = append(links, path+") printf '%s\\n' '"+node+"';;")
	}
	refusal, console, cause := filepath.Join(root, "refusal"), filepath.Join(root, "console"), filepath.Join(root, "cause")
	storage := filepath.Join(root, "install-storage")
	if host.storageExists {
		if err := os.Mkdir(storage, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.NewReplacer("/sys/class/net", net, "/sys/class/block", blocks, "/sys/class/dmi/id/product_uuid", filepath.Join(root, "product_uuid"),
		installerUUIDToken, host.uuid, guardedDiskDirectory, storage, "/usr/bin/python3 -I - \"${bootwright_root}\"", "bootwright_test_open \"${bootwright_root}\"",
		"/tmp/bootwright-install-refusal", refusal, "/tmp/bootwright-root-cause", cause, "/dev/console", console,
		bootstrapConnections, filepath.Join(root, "connections"), "/tmp/bootwright-", filepath.Join(root, "tmp-")).Replace(strings.Join(lines[start+1:end], "\n"))
	mocks := `
readlink() { case "${@: -1}" in ` + strings.Join(links, " ") + ` /dev/disk/*) return 1;; /dev/*) printf '%s\n' "${@: -1}";; *) command readlink "$@";; esac; }
[() { if builtin [ "$1 $2" = "! -b" ]; then builtin [ ! -e "${blocks}/${3#/dev/}/dev" ]; return; fi; if builtin [ "$1 $2 $3" = "! -c /dev/tpmrm0" ]; then return 0; fi; builtin [ "$@"; }
nmcli() { return 1; }
curl() { return 1; }
lsblk() { local n="${@: -1}"; if builtin [ -e "${blocks}/${n#/dev/}/partition" ]; then echo part; else echo disk; fi; }
blockdev() { cat -- "${blocks}/${2#/dev/}/test-size"; }
bootwright_test_open() { cat > /dev/null; local n="${1#/dev/}"; printf '%s %s %s\n' "$(cat -- "${blocks}/${n}/dev")" "$(cat -- "${blocks}/${n}/diskseq")" "$(cat -- "${blocks}/${n}/test-size")"; }
`
	command := exec.Command("/bin/bash", "-c", mocks+script+"\necho 'reached storage'\n")
	command.Env = append(os.Environ(), "blocks="+blocks)
	output, err := command.CombinedOutput()
	run := proofRun{output: string(output), err: err}
	if err == nil && !strings.Contains(run.output, "reached storage") {
		t.Fatalf("the %%pre exited cleanly without reaching storage:\n%s", output)
	}
	if err != nil && strings.Contains(run.output, "reached storage") {
		t.Fatalf("the %%pre failed after reaching storage:\n%s", output)
	}
	read := func(path string) string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	run.include, run.refusal, run.console = read(filepath.Join(storage, "root.ks")), read(refusal), read(console)
	if err != nil && run.include != "" {
		t.Fatalf("a %%pre that stopped left a storage include:\n%s", run.include)
	}
	return run
}

// vpdSerial is a SCSI VPD page 0x80 carrying serial.
func vpdSerial(serial string) []byte {
	return append([]byte{0, 0x80, byte(len(serial) >> 8), byte(len(serial))}, serial...)
}

const (
	raidWWN    = "0x600062b2000000000000000000000001"
	raidSerial = "00000001b2620060"
	raidSize   = "959656755200"
	raidUUID   = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
)

func raidInstallation() Installation {
	input := goldenBase()
	input.RootWWN, input.RootSerial, input.RootSizeBytes = raidWWN, raidSerial, 959656755200
	return input
}

// raidHost is an installer environment on a server whose root is a hardware
// RAID logical volume: Linux shows the volume as one SCSI disk with an NAA
// type 6 WWN beside a SAS data disk, a disk that reports no identity, five
// NVMe OSD disks that still carry the logical volumes of an earlier Ceph
// install, and the installer's own device-mapper root (live-rw, live-base)
// and its loop, optical and swap devices.
func raidHost() installerHost {
	host := installerHost{
		disks: []fakeDisk{
			{name: "sda", dev: "8:0", seq: "9", wwid: "naa." + raidWWN[2:], serial: raidSerial, size: raidSize},
			{name: "sdb", dev: "8:16", seq: "10", wwid: "naa.5000c500a1b2c3d5", serial: "OSDSER1", size: "3840755982336"},
			{name: "sdc", dev: "8:32", seq: "11", size: "959656755200"},
			{name: "dm-0", dev: "253:0", seq: "4", size: "8589934592"},
			{name: "dm-1", dev: "253:1", seq: "5", size: "8589934592"},
			{name: "loop0", dev: "7:0", seq: "1", size: "1048576"},
			{name: "sr0", dev: "11:0", seq: "2", size: "1048576"},
			{name: "zram0", dev: "252:0", seq: "3", size: "1048576"},
		},
		links: map[string]string{"/dev/disk/by-id/wwn-" + raidWWN: "/dev/sda"},
		macs:  []string{"52:54:00:00:00:01", "52:54:00:00:00:02"},
		uuid:  raidUUID,
	}
	for index := range 5 {
		n := strconv.Itoa(index)
		host.disks = append(host.disks,
			fakeDisk{name: "nvme" + n + "n1", dev: "259:" + n, seq: strconv.Itoa(20 + index), wwid: "eui.00000000000000010000000000000" + strconv.Itoa(100+index), serial: "NVMESER" + n, size: "3840755982336", nvme: true},
			fakeDisk{name: "dm-" + strconv.Itoa(index+2), dev: "253:" + strconv.Itoa(index+2), seq: strconv.Itoa(30 + index), size: "3840751788032"})
	}
	return host
}

// The %pre accepts the RAID logical volume that the Linux report recorded,
// with the installer's own block devices and the other disks beside it.
// Proves: OS-17, MACHINES-65
func TestTargetProofAcceptsTheRAIDVolumeRootAmongInstallerDevices(t *testing.T) {
	run := runTargetProof(t, raidInstallation(), raidHost())
	if run.err != nil || run.refusal != "" {
		t.Fatalf("the recorded root was refused: %v\n%s", run.err, run.output)
	}
	want := "ignoredisk --only-use=disk/by-id/wwn-" + raidWWN + "\nclearpart --all --initlabel --drives=disk/by-id/wwn-" + raidWWN + "\n"
	if run.include != want {
		t.Fatalf("the storage include names another disk:\n%s", run.include)
	}
}

// A refusal inside a preparation subshell is the one the operator reads; the
// parent that the subshell's exit stops adds no second reason.
// Proves: OS-74
func TestTargetProofKeepsTheFirstRefusalOfASubshell(t *testing.T) {
	input := raidInstallation()
	input.DiskEncryption = &KickstartEncryption{}
	run := runTargetProof(t, input, raidHost())
	want := "Bootwright: this machine presents no TPM 2.0 device at /dev/tpmrm0, which its root-disk encryption binds to; refusing before any disk is touched.\n"
	if run.err == nil || run.refusal != want || strings.Count(run.output, "Bootwright: ") != 1 || !strings.Contains(run.console, want) {
		t.Fatalf("the subshell refusal is not the one reason:\n%s\n%s", run.refusal, run.output)
	}
}

// A by-id path that resolves to another disk, a second disk that reports the
// root's identity and a root that reports another serial number all stop the
// %pre before storage, and each refusal names its check and disk in one line
// on the console, in the script log and in the refusal file.
// Proves: OS-17, OS-74, MACHINES-65
func TestTargetProofRefusesADiskThatIsNotTheRecordedRoot(t *testing.T) {
	const (
		declared = "Bootwright: the declared root device /dev/disk/by-id/wwn-" + raidWWN
		unproved = "Bootwright: the root disk /dev/disk/by-id/wwn-" + raidWWN + " is not proved: "
		before   = "; refusing before any disk is touched."
		storage  = "; stopping before Anaconda storage."
	)
	for name, test := range map[string]struct {
		change  func(*installerHost)
		refusal string
	}{
		"the path resolves to the data disk": {func(h *installerHost) { h.links["/dev/disk/by-id/wwn-"+raidWWN] = "/dev/sdb" },
			declared + " (/dev/sdb) reports the WWN naa.5000c500a1b2c3d5, not " + raidWWN + before},
		"another disk reports the root WWN": {func(h *installerHost) { h.disks[2].wwid = h.disks[0].wwid },
			unproved + "/dev/sdc, not the root /dev/sda, also reports the root WWN " + raidWWN + storage},
		"another disk reports the root serial": {func(h *installerHost) { h.disks[2].serial = raidSerial },
			unproved + "/dev/sdc, not the root /dev/sda, also reports the root serial number " + raidSerial + storage},
		"the root reports another serial": {func(h *installerHost) { h.disks[0].serial = "00000002b2620060" },
			declared + " (/dev/sda) reports the serial number 00000002b2620060, not " + raidSerial + before},
		"the root reports another size": {func(h *installerHost) { h.disks[0].size = "959656751104" },
			declared + " (/dev/sda) reports 959656751104 bytes, not " + raidSize + before},
		"the root is attached over USB": {func(h *installerHost) { h.disks[0].usb = true },
			unproved + "the root /dev/sda is attached over USB" + storage},
		"the path resolves to nothing": {func(h *installerHost) { delete(h.links, "/dev/disk/by-id/wwn-"+raidWWN) },
			declared + " is not a block device here" + before},
		"another system UUID": {func(h *installerHost) { h.reads = "3f2504e0-4f89-41d3-9a0c-0305e82c3302" },
			"Bootwright: the system UUID this installer reads is unreadable or differs from " + raidUUID + ", the one the controller proved for this machine" + before},
		"an undeclared port": {func(h *installerHost) { h.macs = append(h.macs, "52:54:00:00:00:09") },
			"Bootwright: this machine reports 1 hardware address(es) its declaration does not name" + before},
		"a command outside a named check": {func(h *installerHost) { h.storageExists = true },
			"Bootwright: the installer script stopped at line "},
	} {
		t.Run(name, func(t *testing.T) {
			host := raidHost()
			test.change(&host)
			run := runTargetProof(t, raidInstallation(), host)
			if run.err == nil {
				t.Fatalf("%s reached storage:\n%s", name, run.output)
			}
			if !strings.HasPrefix(run.refusal, test.refusal) || strings.Count(run.refusal, "\n") != 1 {
				t.Fatalf("the refusal file does not hold the one-line reason %q:\n%s\n%s", test.refusal, run.refusal, run.output)
			}
			if !strings.Contains(run.output, run.refusal) || !strings.Contains(run.console, run.refusal) {
				t.Fatalf("the reason did not reach the script log and the console:\n%s\n%s", run.output, run.console)
			}
		})
	}
}
