// Package anaconda renders validated, credential-free RHEL installer inputs.
package anaconda

import (
	"errors"
	"regexp"
	"strings"

	"github.com/crmarques/bootwright/internal/diskid"
)

var repoID = regexp.MustCompile(`^[A-Za-z0-9_][-A-Za-z0-9_.:]*$`)
var ifname = regexp.MustCompile(`^[A-Za-z0-9_][-.A-Za-z0-9_]{0,14}$`)

func durableRootDevice(s string) bool {
	return strings.HasPrefix(s, "/dev/disk/by-id/wwn-") && diskid.ValidWWN(strings.TrimPrefix(s, "/dev/disk/by-id/wwn-"))
}
func invalid(reason, remedy string) error { return errors.New(reason + ". " + remedy) }

const (
	IdentityFile        = "identity"
	RecoveryFile        = "recovery"
	ReleaseVariablePath = "/etc/dnf/vars/releasever"
)

var bondOptionName = regexp.MustCompile("^[a-z0-9_]+$")

const RootWWNPath = "/etc/bootwright/root-wwn"
