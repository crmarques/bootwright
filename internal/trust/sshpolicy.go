package trust

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

const maxPolicyBytes = 64 << 10

// PolicySource is the controller's system OpenSSH client crypto policy: the
// file that /etc/ssh/ssh_config reaches through its crypto-policies include,
// which `-F /dev/null` would otherwise skip.
type PolicySource struct {
	Path  string
	Owner int
}

var SystemPolicy = PolicySource{Path: "/etc/crypto-policies/back-ends/openssh.config", Owner: 0}

// The directives ceph_tunnel.py CRYPTO_DIRECTIVES admits, by the name each is
// rendered with. Aliases share one entry so the first obtained value wins.
var cryptoDirectives = map[string]string{
	"ciphers":                     "Ciphers",
	"macs":                        "MACs",
	"kexalgorithms":               "KexAlgorithms",
	"gssapikexalgorithms":         "GSSAPIKexAlgorithms",
	"hostkeyalgorithms":           "HostKeyAlgorithms",
	"pubkeyacceptedalgorithms":    "PubkeyAcceptedAlgorithms",
	"pubkeyacceptedkeytypes":      "PubkeyAcceptedAlgorithms",
	"hostbasedacceptedalgorithms": "HostbasedAcceptedAlgorithms",
	"hostbasedkeytypes":           "HostbasedAcceptedAlgorithms",
	"casignaturealgorithms":       "CASignatureAlgorithms",
	"requiredrsasize":             "RequiredRSASize",
	"rsaminsize":                  "RequiredRSASize",
	"rekeylimit":                  "RekeyLimit",
}

var policyLine = regexp.MustCompile(`^([A-Za-z]+)(?:\s*=\s*|\s+)([A-Za-z0-9@.,_+^*?!/-]+(?: [A-Za-z0-9@.,_+^*?!/-]+)?)$`)

// ClientPolicy holds the policy's crypto directives in file order, each once.
type ClientPolicy struct {
	names  []string
	values map[string]string
}

// Read returns the empty policy, which leaves OpenSSH's defaults, only when
// the file and any link to it are absent.
func (s PolicySource) Read() (ClientPolicy, error) {
	file, err := os.Open(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(s.Path); errors.Is(lerr, fs.ErrNotExist) {
			return ClientPolicy{}, nil
		}
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy link names a missing file")
	}
	if err != nil {
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy cannot be read")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy is not a regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != s.Owner || info.Mode().Perm()&0o022 != 0 {
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy is not owned by root and protected from other writers")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPolicyBytes+1))
	if err != nil {
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy cannot be read")
	}
	return ParseClientPolicy(string(data))
}

// ParseClientPolicy keeps only crypto directives and refuses every other line,
// so the policy can never carry an identity, a proxy or a forwarding.
func ParseClientPolicy(text string) (ClientPolicy, error) {
	if len(text) > maxPolicyBytes {
		return ClientPolicy{}, policyFailure("the controller's SSH crypto policy exceeds its size limit")
	}
	policy := ClientPolicy{values: map[string]string{}}
	for _, raw := range strings.Split(text, "\n") {
		line, _, _ := strings.Cut(raw, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		match := policyLine.FindStringSubmatch(line)
		if match == nil {
			return ClientPolicy{}, policyFailure("the controller's SSH crypto policy holds a line that is not one crypto directive")
		}
		directive, value := strings.ToLower(match[1]), match[2]
		if directive == "gssapikeyexchange" && strings.EqualFold(value, "no") {
			continue
		}
		name, ok := cryptoDirectives[directive]
		if !ok || strings.Contains(value, " ") && name != "RekeyLimit" {
			return ClientPolicy{}, policyFailure("the controller's SSH crypto policy holds a directive other than an algorithm or key size setting")
		}
		if _, seen := policy.values[name]; !seen {
			policy.names = append(policy.names, name)
			policy.values[name] = value
		}
	}
	return policy, nil
}

// Options are the policy's directives as client options. HostKeyAlgorithms is
// left to HostKeyAlgorithms, which narrows it to one pinned key.
func (p ClientPolicy) Options() []string {
	var out []string
	for _, name := range p.names {
		if name != "HostKeyAlgorithms" {
			out = append(out, "-o"+name+"="+p.values[name])
		}
	}
	return out
}

// HostKeyAlgorithms is the pinned key's signature algorithms that the policy
// admits, in pinned order. crypto-policies omits HostKeyAlgorithms from the
// client file and states its signature set as PubkeyAcceptedAlgorithms, so that
// list governs when the first is absent. Without either, OpenSSH's default
// applies, and that default excludes SHA-1 `ssh-rsa`.
func (p ClientPolicy) HostKeyAlgorithms(key HostKey) ([]string, error) {
	candidates := strings.Split(key.Algorithms(), ",")
	value, ok := p.values["HostKeyAlgorithms"]
	if !ok {
		value, ok = p.values["PubkeyAcceptedAlgorithms"]
	}
	defaults := slices.DeleteFunc(slices.Clone(candidates), func(name string) bool { return name == "ssh-rsa" })
	var admitted []string
	switch {
	case !ok:
		admitted = defaults
	case value[0] == '+' || value[0] == '^':
		admitted = slices.DeleteFunc(candidates, func(name string) bool { return name == "ssh-rsa" && !listed(name, value[1:]) })
	case value[0] == '-':
		admitted = slices.DeleteFunc(defaults, func(name string) bool { return listed(name, value[1:]) })
	default:
		admitted = slices.DeleteFunc(candidates, func(name string) bool { return !listed(name, value) })
	}
	if len(admitted) == 0 {
		return nil, diagnostics.NewFailureWithRemediation("access.host-key-excluded",
			"the controller's SSH crypto policy admits no signature algorithm of the pinned host key type "+key.Type, "",
			"record a host key of a type the policy admits with machine trust, or change the controller's crypto policy")
	}
	return admitted, nil
}

// listed follows OpenSSH match_pattern_list: a matching negated item excludes
// the name, and otherwise any matching item admits it.
func listed(name, patterns string) bool {
	found := false
	for _, item := range strings.Split(patterns, ",") {
		if negated, ok := strings.CutPrefix(item, "!"); ok {
			if pattern(name, negated) {
				return false
			}
		} else if pattern(name, item) {
			found = true
		}
	}
	return found
}

func pattern(name, glob string) bool {
	if glob == "" {
		return name == ""
	}
	switch glob[0] {
	case '*':
		for i := 0; i <= len(name); i++ {
			if pattern(name[i:], glob[1:]) {
				return true
			}
		}
		return false
	case '?':
		return name != "" && pattern(name[1:], glob[1:])
	}
	return name != "" && name[0] == glob[0] && pattern(name[1:], glob[1:])
}

func policyFailure(message string) error {
	return diagnostics.NewFailureWithRemediation("access.crypto-policy-invalid", message, "",
		"restore the controller's system crypto policy file, then repeat the command")
}
