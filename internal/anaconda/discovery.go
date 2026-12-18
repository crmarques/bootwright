package anaconda

import (
	"strconv"
	"strings"
)

const guardedDiskDirectory = "/run/bootwright-install-storage"
const guardedDiskInclude = guardedDiskDirectory + "/root.ks"

// rootCausePath carries the failed check of a root read out of the command
// substitution it runs in, so the refusal can name it (OS-74).
const rootCausePath = "/tmp/bootwright-root-cause"

func linuxDiscoveryHostLines(raw bool) []string {
	check := `IFS= read -r -n 37 uuid < /sys/class/dmi/id/product_uuid && [ "${uuid,,}" = '` + installerUUIDToken + `' ];`
	if raw {
		// Linux formats the first three UUID fields according to SMBIOS
		// version. Compare the original type-1 bytes with vCenter instead.
		check = `uuid=$(od -An -tx1 -j8 -N16 /sys/firmware/dmi/entries/1-0/raw | tr -d '[:space:]') && [ "$uuid" = "$(printf %s '` + installerUUIDToken + `' | tr -d '-')" ];`
	}
	return []string{
		`bootwright_prove_uuid() {`,
		`local uuid`,
		check,
		`}`,
		`if ! bootwright_prove_uuid; then`,
		refuse("Bootwright: the system UUID this installer reads is unreadable or differs from " + installerUUIDToken + ", the one the controller proved for this machine; refusing before any disk is touched."),
		`fi`,
	}
}

// The scan uses the same bounded attribute readers as the other physical
// selectors and, as the Linux inventory does, takes only whole sd and nvme
// disks: an unreadable identity cannot match the root. The native writer
// reopens the destination after %pre returns.
func linuxDiscoveryProofLines(input Installation) []string {
	wwid := "naa." + strings.TrimPrefix(input.RootWWN, "0x")
	cause := func(what string) string { return `bootwright_cause "` + what + `"; return 1` }
	return []string{
		`bootwright_expected_wwid='` + wwid + `' bootwright_expected_serial='` + input.RootSerial + `'`,
		`bootwright_cause() { printf '%s\n' "$1" > ` + rootCausePath + `; }`,
		`bootwright_scan_disks() {`,
		`local entry name hidden ro rm dev seq path wwid serial wwn_matches=0 serial_matches=0 count=0`,
		`for entry in /sys/class/block/*; do`,
		`name="${entry##*/}"`,
		`if [ -e "${entry}/partition" ] || [[ ! "${name}" =~ ^(sd[a-z]+|nvme[0-9]+n[0-9]+)$ ]]; then continue; fi`,
		`if [ -e "${entry}/hidden" ]; then`,
		`IFS= read -r hidden < "${entry}/hidden" || hidden=unreadable`,
		`case "${hidden}" in 1) continue;; 0) ;; *) ` + cause("/dev/${name} reports no readable hidden flag") + `;; esac`,
		`fi`,
		`count=$((count + 1))`,
		`if [ "${count}" -gt ` + strconv.Itoa(256) + ` ]; then ` + cause("Linux shows more than 256 whole disks") + `; fi`,
		`if ! IFS= read -r dev < "${entry}/dev" || ! IFS= read -r seq < "${entry}/diskseq" || [[ ! "${dev}" =~ ^[0-9]+:[0-9]+$ || ! "${seq}" =~ ^[1-9][0-9]*$ ]]; then`,
		cause("/dev/${name} reports no readable device number and disk sequence"),
		`fi`,
		`serial='-'`,
		`wwid=$(bootwright_wwn_of "${entry}" 2>/dev/null) || wwid='-'`,
		`if [ "${wwid}" = "${bootwright_expected_wwid}" ]; then`,
		`if [ "/dev/${name}" != "${bootwright_root}" ]; then ` + cause("/dev/${name}, not the root ${bootwright_root}, also reports the root WWN "+input.RootWWN) + `; fi`,
		`wwn_matches=$((wwn_matches + 1))`,
		`fi`,
		`if [ -n "${bootwright_expected_serial}" ]; then`,
		`serial=$(bootwright_serial_of "${entry}" 2>/dev/null) || serial='-'`,
		`if [ "${serial}" = "${bootwright_expected_serial}" ]; then`,
		`if [ "/dev/${name}" != "${bootwright_root}" ]; then ` + cause("/dev/${name}, not the root ${bootwright_root}, also reports the root serial number "+input.RootSerial) + `; fi`,
		`serial_matches=$((serial_matches + 1))`,
		`fi`,
		`fi`,
		`if [ "/dev/${name}" = "${bootwright_root}" ]; then`,
		`if ! IFS= read -r ro < "${entry}/ro" || ! IFS= read -r rm < "${entry}/removable" || [ "${ro}" != 0 ] || [ "${rm}" != 0 ]; then`,
		cause("the root ${bootwright_root} is read-only or removable, or reports neither flag"),
		`fi`,
		`if ! path=$(readlink -f -- "${entry}"); then ` + cause("the sysfs path of the root ${bootwright_root} cannot be resolved") + `; fi`,
		`case "${path}" in */usb[0-9]*) ` + cause("the root ${bootwright_root} is attached over USB") + `;; esac`,
		`fi`,
		`printf '%s %s %s %s %s\n' "${name}" "${dev}" "${seq}" "${wwid}" "${serial}"`,
		`done`,
		`if [ "${wwn_matches}" != 1 ]; then ` + cause("the root ${bootwright_root} is not among the whole disks here that report the WWN "+input.RootWWN) + `; fi`,
		`if [ -n "${bootwright_expected_serial}" ] && [ "${serial_matches}" != 1 ]; then ` + cause("the root ${bootwright_root} is not among the whole disks here that report the serial number "+input.RootSerial) + `; fi`,
		`}`,
		`bootwright_open_root() {`,
		`/usr/bin/python3 -I - "${bootwright_root}" <<'BOOTWRIGHT_OPEN_DISK_EOF'`,
		`import fcntl, os, stat, struct, sys`,
		`try:`,
		`    fd = os.open(sys.argv[1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)`,
		`    try:`,
		`        info = os.fstat(fd)`,
		`        if not stat.S_ISBLK(info.st_mode):`,
		`            raise ValueError()`,
		`        def number(request):`,
		`            return struct.unpack('=Q', fcntl.ioctl(fd, request, bytes(8)))[0]`,
		`        sequence = number(0x80081280)  # BLKGETDISKSEQ`,
		`        size = number(0x80081272)  # BLKGETSIZE64`,
		`        if sequence == 0 or sequence != number(0x80081280):`,
		`            raise ValueError()`,
		`        print(f'{os.major(info.st_rdev)}:{os.minor(info.st_rdev)} {sequence} {size}')`,
		`    finally:`,
		`        os.close(fd)`,
		`except (OSError, ValueError):`,
		`    sys.exit(1)`,
		`BOOTWRIGHT_OPEN_DISK_EOF`,
		`}`,
		`bootwright_discovered_path='` + input.RootDevice() + `'`,
		`bootwright_read_root() {`,
		`local before after node dev seq bytes opened`,
		`if [ "$(readlink -f -- "${bootwright_discovered_path}")" != "${bootwright_root}" ]; then ` + cause("${bootwright_discovered_path} no longer resolves to ${bootwright_root}") + `; fi`,
		`before=$(bootwright_scan_disks) || return 1`,
		`if ! opened=$(bootwright_open_root) || ! read -r dev seq bytes <<< "${opened}"; then`,
		cause("${bootwright_root} cannot be opened to read its device number, disk sequence and size"),
		`fi`,
		`if [ "${bytes}" != '` + strconv.FormatInt(input.RootSizeBytes, 10) + `' ]; then ` + cause("${bootwright_root} opens with ${bytes} bytes, not "+strconv.FormatInt(input.RootSizeBytes, 10)) + `; fi`,
		`node="${bootwright_root##*/}"`,
		`case $'\n'"${before}" in *$'\n'"${node} ${dev} ${seq} "*) ;; *) ` + cause("${bootwright_root} opens as another device than its sysfs entry shows") + `;; esac`,
		`after=$(bootwright_scan_disks) || return 1`,
		`if [ "${before}" != "${after}" ]; then ` + cause("the whole disks changed while the root was read") + `; fi`,
		`if ! bootwright_prove_uuid; then ` + cause("the system UUID changed or became unreadable") + `; fi`,
		`bootwright_prove_macs || return 1`,
		`if [ "$(readlink -f -- "${bootwright_discovered_path}")" != "${bootwright_root}" ]; then ` + cause("${bootwright_discovered_path} no longer resolves to ${bootwright_root}") + `; fi`,
		`printf '%s\n' "${after}"`,
		`}`,
		`bootwright_reprove_root() {`,
		`rm -f ` + rootCausePath,
		`if ! bootwright_now=$(bootwright_read_root); then`,
		refuseExpanded("Bootwright: the root disk " + input.RootDevice() + " is not proved: $(cat " + rootCausePath + " 2>/dev/null || printf 'no check recorded its cause'); stopping before Anaconda storage."),
		`fi`,
		`if [ -n "${bootwright_proof:-}" ] && [ "${bootwright_now}" != "${bootwright_proof}" ]; then`,
		refuse("Bootwright: the whole disks or the root disk changed since the root disk was first proved; stopping before Anaconda storage."),
		`fi`,
		`bootwright_proof="${bootwright_now}"`,
		`}`,
		`bootwright_reprove_root`,
	}
}

func linuxStorageIncludeLines(device string) []string {
	return []string{
		"mkdir -m 0700 " + guardedDiskDirectory,
		`(umask 077; set -o noclobber; printf '%s\n' "ignoredisk --only-use=` + device + `" "clearpart --all --initlabel --drives=` + device + `" > ` + guardedDiskInclude + `)`,
	}
}
