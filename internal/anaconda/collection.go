package anaconda

import "net/netip"

// CollectionKeyToken is the public part of the attempt's collection key,
// substituted at execution like the marker; the private part never leaves
// the publication host (OS-75).
const CollectionKeyToken = "@@BOOTWRIGHT_COLLECTION_KEY@@"

// CollectionDirectory holds the endpoint's files in the installer's memory.
// It is below /run, because sshd refuses an authorized keys file below a
// world-writable directory such as /tmp.
const CollectionDirectory = "/run/bootwright-collect"

// CollectionReady and CollectionStopped open the two answers of the report.
const (
	CollectionReady   = "bootwright-installer-report 1 running"
	CollectionStopped = "bootwright-installer-report 1 stopped"
)

// collectionLines start the evidence endpoint of OS-75 before the first
// check. The function runs in an || list, so no command in it stops the
// %pre or reaches its ERR trap, and a key that is not one ECDSA public key,
// as in an unsubstituted Kickstart, starts nothing. With no publication host
// address to admit, the Kickstart has no endpoint at all.
func collectionLines(input Installation) []string {
	if !collects(input) {
		return nil
	}
	d := CollectionDirectory
	lines := []string{
		`bootwright_collect_key='` + CollectionKeyToken + `'`,
		`bootwright_collector() {`,
		`if [[ ! "${bootwright_collect_key}" =~ ^ecdsa-sha2-nistp256\ [A-Za-z0-9+/]+=*$ ]] || [ ! -x /usr/sbin/sshd ]; then return 0; fi`,
		`umask 077`,
		`install -d -m 0700 ` + d + ` || return 1`,
		`rm -f ` + d + `/host-key ` + d + `/host-key.pub || return 1`,
		`ssh-keygen -q -t ecdsa -b 256 -N '' -C '' -f ` + d + `/host-key </dev/null >/dev/null 2>&1 || return 1`,
		`printf 'restrict,from="%s",command="%s" %s\n' ` + input.Collector + ` ` + d + `/report "${bootwright_collect_key}" > ` + d + `/authorized_keys || return 1`,
		`cat > ` + d + `/report <<'BOOTWRIGHT_COLLECT_EOF' || return 1`,
	}
	lines = append(lines, collectionReport()...)
	lines = append(lines,
		`BOOTWRIGHT_COLLECT_EOF`,
		`chmod 0700 `+d+`/report || return 1`,
		`cat > `+d+`/sshd_config <<'BOOTWRIGHT_COLLECT_EOF' || return 1`,
		`Port 22`,
		`ListenAddress `+input.Address,
	)
	lines = append(lines, collectionServer(input.Collector)...)
	return append(lines,
		`BOOTWRIGHT_COLLECT_EOF`,
		`/usr/sbin/sshd -t -f `+d+`/sshd_config </dev/null >/dev/null 2>&1 || return 1`,
		`setsid /usr/sbin/sshd -f `+d+`/sshd_config </dev/null >/dev/null 2>&1 || return 1`,
		`}`,
		`bootwright_collector || { printf '\n%s\n' 'Bootwright: the installer evidence endpoint did not start; a failure shows only on this console.' 2>/dev/null > /dev/console || true; }`,
	)
}

// collects is whether the Kickstart starts the endpoint: only for a
// publication host address the endpoint can admit as its one source.
func collects(input Installation) bool {
	address, err := netip.ParseAddr(input.Collector)
	return err == nil && address.Is4() && address.String() == input.Collector
}

// collectionServer admits the collection key for root from the publication
// host only and runs only the report, with no password, terminal or
// forwarding.
func collectionServer(collector string) []string {
	d := CollectionDirectory
	return []string{
		`AddressFamily inet`,
		`HostKey ` + d + `/host-key`,
		`AuthorizedKeysFile ` + d + `/authorized_keys`,
		`PidFile ` + d + `/sshd.pid`,
		`AuthenticationMethods publickey`,
		`PubkeyAuthentication yes`,
		`PasswordAuthentication no`,
		`KbdInteractiveAuthentication no`,
		`PermitEmptyPasswords no`,
		`HostbasedAuthentication no`,
		`GSSAPIAuthentication no`,
		`KerberosAuthentication no`,
		`PermitRootLogin forced-commands-only`,
		`UsePAM no`,
		`AllowUsers root@` + collector,
		`StrictModes yes`,
		`DisableForwarding yes`,
		`AllowTcpForwarding no`,
		`AllowStreamLocalForwarding no`,
		`AllowAgentForwarding no`,
		`X11Forwarding no`,
		`PermitTunnel no`,
		`PermitTTY no`,
		`PermitUserRC no`,
		`PermitUserEnvironment no`,
		`AuthorizedKeysCommand none`,
		`AuthorizedPrincipalsCommand none`,
		`TrustedUserCAKeys none`,
		`UseDNS no`,
		`PrintMotd no`,
		`PrintLastLog no`,
		`LoginGraceTime 10`,
		`MaxAuthTries 2`,
		`MaxSessions 1`,
		`MaxStartups 4:30:8`,
		`ForceCommand ` + d + `/report`,
		`LogLevel ERROR`,
	}
}

// collectionReport is the one command the endpoint runs (OS-76). It reads
// only, answers running until a refusal or a traceback exists, and bounds
// every part it prints in whole lines, so no cut splits a value the
// publication host redacts. The refusal line is Bootwright's own text.
func collectionReport() []string {
	return []string{
		`#!/bin/bash`,
		`export LC_ALL=C PATH=/usr/bin:/usr/sbin:/bin:/sbin`,
		`shopt -s nullglob`,
		`refusal=` + refusalPath,
		`tracebacks=(/tmp/anaconda-tb-*)`,
		`if [ ! -s "${refusal}" ] && [ "${#tracebacks[@]}" -eq 0 ]; then printf '%s\n' '` + CollectionReady + `'; exit 0; fi`,
		`printf '%s\n' '` + CollectionStopped + `'`,
		`if [ -s "${refusal}" ]; then printf '%s\n' '=== refusal'; head -n 1 "${refusal}" | head -c 1024; printf '\n'; fi`,
		`for file in "${tracebacks[@]:0:1}"; do`,
		`printf '=== traceback %s\n' "${file##*/}"`,
		`sed '/^Local variables in innermost frame:/,$d' "${file}" | head -n 200 | awk '{ n += length($0) + 1; if (n > 65536) exit; print }'`,
		`printf '\n'`,
		`done`,
		`scripts=(/tmp/ks-script-*.log)`,
		`newest=()`,
		`if [ "${#scripts[@]}" -gt 0 ]; then mapfile -t newest < <(ls -1t -- "${scripts[@]}" | head -n 4); fi`,
		`for file in /tmp/anaconda.log /tmp/storage.log /tmp/program.log /tmp/packaging.log "${newest[@]}"; do`,
		`if [ ! -f "${file}" ]; then continue; fi`,
		`printf '=== log %s\n' "${file##*/}"`,
		`tail -n 200 "${file}" | tac | awk '{ n += length($0) + 1; if (n > 65536) exit; print }' | tac`,
		`printf '\n'`,
		`done`,
	}
}
