// Package anaconda renders validated, credential-free RHEL installer inputs.
package anaconda

import (
	"errors"
	"regexp"
	"strings"
)

var repoID = regexp.MustCompile(`^[A-Za-z0-9_][-A-Za-z0-9_.:]*$`)
var ifname = regexp.MustCompile(`^[A-Za-z0-9_][-.A-Za-z0-9_]{0,14}$`)
var serial = regexp.MustCompile(`^[A-Za-z0-9._:+/=-]{1,256}$`)
var naa = regexp.MustCompile(`^0x(?:[0-9a-f]{16}|[0-9a-f]{32})$`)

func ValidSize(n int64) bool    { return n >= 4096 && n <= 64<<40 && n%4096 == 0 }
func ValidSerial(s string) bool { return serial.MatchString(s) }
func ValidWWN(s string) bool    { return naa.MatchString(s) && strings.Trim(s[2:], "0") != "" }
func durableRootDevice(s string) bool {
	return strings.HasPrefix(s, "/dev/disk/by-id/wwn-") && ValidWWN(strings.TrimPrefix(s, "/dev/disk/by-id/wwn-"))
}
func invalid(reason, remedy string) error { return errors.New(reason + ". " + remedy) }

const (
	IdentityFile        = "identity"
	RecoveryFile        = "recovery"
	ReleaseVariablePath = "/etc/dnf/vars/releasever"
)

var bondOptionName = regexp.MustCompile("^[a-z0-9_]+$")

const RootWWNPath = "/etc/bootwright/root-wwn"
