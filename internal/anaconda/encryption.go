package anaconda

import (
	"encoding/json"
	"strconv"
	"strings"
)

type KickstartEncryption struct {
	PBKDF  string
	PCRIDs []int
}

const storageInclude = "/tmp/bootwright-storage.ks"

var encryptionPackages = []string{"clevis-dracut", "clevis-luks", "clevis-systemd"}

const (
	encryptionField      = "spec.customizations.security.diskEncryption"
	maxGeneratedRecovery = 192
)

func encryptionValue(read func(KickstartEncryption) string) func(Installation) []string {
	return func(i Installation) []string {
		if i.DiskEncryption == nil {
			return nil
		}
		return []string{read(*i.DiskEncryption)}
	}
}

func recoveryFetchLines() []string {
	return []string{
		"cat > /tmp/bootwright-artifact-ca.pem <<'BOOTWRIGHT_ARTIFACT_CA_EOF'",
		CertificateToken,
		"BOOTWRIGHT_ARTIFACT_CA_EOF",
		"bootwright_recovery=$(curl --fail --silent --show-error --cacert /tmp/bootwright-artifact-ca.pem '" + PrivateURLToken + "/" + RecoveryFile + "')",
		"shred -u /tmp/bootwright-artifact-ca.pem 2>/dev/null || rm -f /tmp/bootwright-artifact-ca.pem",
	}
}

func encryptionPreLines(input Installation) []string {
	if input.DiskEncryption == nil {
		return nil
	}
	pbkdf := ""
	if input.DiskEncryption.PBKDF != "" {
		pbkdf = " --pbkdf=" + input.DiskEncryption.PBKDF
	}
	lines := []string{
		"%pre --erroronfail --interpreter=/bin/bash",
		"set -euo pipefail",
		"umask 077",
		"export LC_ALL=C",
		"if [ ! -c /dev/tpmrm0 ]; then",
		"echo 'Bootwright: this machine presents no TPM 2.0 device at /dev/tpmrm0, which its root-disk encryption binds to; refusing before any disk is touched.' >&2",
		"exit 1",
		"fi",
	}
	lines = append(lines, bootstrapNetworkLines(input)...)
	lines = append(lines, recoveryFetchLines()...)
	return append(lines,
		"bootwright_class='^[]!$%&(-[^-~]{8,256}$'",
		"if [[ ! ${bootwright_recovery} =~ ${bootwright_class} ]]; then",
		"echo 'Bootwright: the recovery passphrase this installation fetched is not 8 to 256 printable characters free of spaces, quotes, backslashes and #; refusing before any disk is touched.' >&2",
		"exit 1",
		"fi",
		`printf '%s%s\n' '`+autopartLine(input)+` --encrypted --luks-version=luks2`+pbkdf+` --passphrase=' "${bootwright_recovery}" > `+storageInclude,
		"unset bootwright_recovery",
		"%end",
		"",
	)
}

func encryptionPostLines(input Installation) []string {
	if input.DiskEncryption == nil {
		return nil
	}
	lines := []string{"%post --erroronfail --interpreter=/bin/bash", "set -euo pipefail", "umask 077", "export LC_ALL=C"}
	devices := `$(lsblk -rpno NAME,FSTYPE | awk '$2 == "crypto_LUKS" {print $1}')`
	if input.Physical {
		lines = append(lines, physicalEncryptionScope(input)...)
		devices = `"${bootwright_devices[@]}"`
	}
	lines = append(lines, recoveryFetchLines()...)
	lines = append(lines,
		"bootwright_bound=0",
		`for bootwright_device in `+devices+`; do`,
		`printf '%s' "${bootwright_recovery}" | clevis luks bind -y -d "${bootwright_device}" -k - tpm2 '`+clevisTPM2Config(*input.DiskEncryption)+`'`,
		`bootwright_slot=$(clevis luks list -d "${bootwright_device}" | awk -F': ' '$2 ~ /^tpm2 / && !found {print $1; found=1}')`,
		`test -n "${bootwright_slot}"`,
	)
	if len(input.DiskEncryption.PCRIDs) == 0 {
		lines = append(lines, `clevis luks pass -d "${bootwright_device}" -s "${bootwright_slot}" | cryptsetup open --test-passphrase --key-slot "${bootwright_slot}" --key-file - "${bootwright_device}"`)
	}
	return append(lines,
		"bootwright_bound=$((bootwright_bound + 1))",
		"done",
		"unset bootwright_recovery",
		`if [ "${bootwright_bound}" -eq 0 ]; then`,
		"echo 'Bootwright: the installed system holds no LUKS device to bind to the TPM; refusing to finish an installation whose root disk is not encrypted.' >&2",
		"exit 1",
		"fi",
		"/usr/bin/dracut -f --regenerate-all",
		"%end",
		"",
	)
}

func clevisTPM2Config(encryption KickstartEncryption) string {
	if len(encryption.PCRIDs) == 0 {
		return "{}"
	}
	ids := make([]string, 0, len(encryption.PCRIDs))
	for _, id := range encryption.PCRIDs {
		ids = append(ids, strconv.Itoa(id))
	}
	// The empty pcr_bank key is part of the frozen binding bytes.
	data, _ := json.Marshal(struct {
		PCRBank string `json:"pcr_bank"`
		PCRIDs  string `json:"pcr_ids"`
	}{"", strings.Join(ids, ",")})
	return string(data)
}

func RecoveryCarried(value []byte) bool {
	if len(value) < 8 || len(value) > 256 {
		return false
	}
	for _, b := range value {
		if b < 0x21 || b > 0x7e || b == '"' || b == '#' || b == '\'' || b == '\\' {
			return false
		}
	}
	return true
}

func physicalEncryptionScope(input Installation) []string {
	lines := []string{`bootwright_root=$(readlink -f -- '` + input.RootDevice + `')`}
	if serialRootInstallation(input) {
		lines = append(identityFunctionLines(), serialResolverLines()...)
		lines = append(lines,
			`read -r bootwright_count bootwright_root_name <<< "$(bootwright_resolve '`+input.RootSerial+`')"`,
			`test "${bootwright_count}" = 1`,
			`[[ "${bootwright_root_name}" =~ ^(sd[a-z]+|nvme[0-9]+n[0-9]+)$ ]] || exit 1`,
			`bootwright_root="/dev/${bootwright_root_name}"`)
	}
	return append(lines,
		`test -n "${bootwright_root}"`,
		`test "$(lsblk -dnro TYPE -- "${bootwright_root}")" = disk`,
		`bootwright_root_source=$(findmnt -nvo SOURCE /)`,
		`test -n "${bootwright_root_source}"`,
		`bootwright_parents=$(lsblk -srpn -o NAME,TYPE -- "${bootwright_root_source}" | awk '$2 == "disk" {print $1}' | sort -u)`,
		`test "${bootwright_parents}" = "${bootwright_root}"`,
		`bootwright_tree=$(lsblk -rpn -o NAME,TYPE,FSTYPE -- "${bootwright_root}")`,
		`bootwright_luks=$(printf '%s\n' "${bootwright_tree}" | awk '$3 == "crypto_LUKS" {print $1}' | sort -u)`,
		`test -n "${bootwright_luks}"`,
		`mapfile -t bootwright_devices <<< "${bootwright_luks}"`,
		`for bootwright_device in "${bootwright_devices[@]}"; do`,
		`bootwright_parents=$(lsblk -srpn -o NAME,TYPE -- "${bootwright_device}" | awk '$2 == "disk" {print $1}' | sort -u)`,
		`test "${bootwright_parents}" = "${bootwright_root}"`,
		`done`,
	)
}
