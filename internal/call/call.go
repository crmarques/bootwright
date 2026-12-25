package call

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
)

// Place is where the calls of one context run.
type Place struct {
	Context string        // its name, for the request
	Files   string        // the unpacked files of the build, see Unpack
	Private string        // a folder in memory for requests and secret values, such as `/run/bootwright/<context>`
	Large   string        // a folder on disk for the files of modules, in the folder of the context
	Proxy   Proxy         // for the modules and the commands that they start
	Python  string        // default: `/usr/bin/python3`
	Grace   time.Duration // from SIGTERM to SIGKILL; default: 30 seconds (CALLS-16)

	noCgroup bool // for tests: as on a host where none can be made
}

// Proxy is the proxy of the controller. A URL can hold a login: the log never shows its password.
type Proxy struct{ HTTP, HTTPS, Exceptions string }

// For gives the proxy for an `https` address, or nil for the direct way. An exception is a host name, a domain with a
// leading dot, an IP address or a CIDR (NETWORKS-43).
func (p Proxy) For(to *url.URL) (*url.URL, error) {
	host := strings.ToLower(to.Hostname())
	ip, _ := netip.ParseAddr(host)
	for exception := range strings.SplitSeq(strings.ToLower(p.Exceptions), ",") {
		exception = strings.TrimSpace(exception)
		network, err := netip.ParsePrefix(exception)
		if exception == "*" || exception == host || strings.HasPrefix(exception, ".") && strings.HasSuffix(host, exception) ||
			err == nil && ip.IsValid() && network.Contains(ip) {
			return nil, nil
		}
	}
	if p.HTTPS == "" {
		return nil, nil
	}
	return url.Parse(p.HTTPS)
}

// Call is one operation of an extension, or one program of an add-on.
type Call struct {
	Unit      string // for example `Machine/store-01`
	Mark      string // the owner mark of the unit
	Operation Operation
	Modules   []Module // the files that may have the function, best first: that of the extension, then of what it extends

	// In these, a Private stands for the path of a file with its value, and a map[string]Private for one path per part.
	Object  any            // with its effective `spec`
	Objects map[string]any // by `Kind/name`
	Inputs  map[string]any
	Record  map[string]any // what earlier calls gave, as far as this one may know it (CALLS-17)

	Secrets map[string]map[string]Private // by Secret, by part
	Hosts   map[string]Host               // by Machine
	Tools   map[string]string             // the path of each program

	Limit time.Duration

	// Step gets what the module does now, as one line of up to 200 characters. It may be nil.
	Step func(text string)
	// Note gets what the operator should know although nothing failed (CALLS-30), as one line of up to 1000 characters,
	// also from a call that fails later. A note of the module without a code has the code `calls.note`. It may be nil.
	Note func(code, message string)
	// Keep gets outputs before the module goes on to its next effect. When it fails, the call ends. Without Keep, the
	// operation may give no output early.
	Keep func(outputs map[string]any) error
	// Log gets everything that the call prints, without secret values. A fault of it changes nothing. It may be nil.
	Log io.Writer
}

// Module is one Python file. A path that is not absolute is below Place.Files.
type Module struct {
	Folder string // of the extension or the add-on: it can import from here
	File   string // below Folder, for example `Machine/main.py`
}

// Operation is what the interface and the implementation, or the step of an add-on, say about the operation.
type Operation struct {
	Name    string // `program` for a program of an add-on
	Outputs []Output
}

// Output is a value that the operation gives.
type Output struct {
	Name     string
	Optional bool
	Secret   bool // `x-secret`, `produces`, or a Secret type of an add-on: its value is a map[string]Private
	// Parts are those of the type of the Secret. Without it, every name is right, and a value that is one file has the
	// name "".
	Parts map[string]Hide
	// Check says what is wrong with a value. A whole number is an int64, any other one a float64.
	Check func(value any) error
}

// Host is how to reach a Machine.
type Host struct {
	Local   bool // it is the controller: nothing else is needed
	Address string
	Port    int
	User    string
	Key     Private // the private key
	HostKey string  // type and key, as in `known_hosts`
	Sudo    bool
}

// Hide says when a value must not be seen in what a call prints (SECRETS-12).
type Hide int

const (
	Hidden Hide = iota // from 8 characters on
	Always             // a password or a token: also a short one
	Shown              // it is no secret, for example a user name
)

// Private is a value that a module gets, or gives, as a private file. It cannot be printed or stored by accident.
type Private struct {
	Value []byte
	Hide  Hide
}

func (Private) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, marker) }

func (Private) MarshalJSON() ([]byte, error) {
	return nil, errors.New("a secret value cannot be written as JSON")
}

// Result is what a call gave.
type Result struct {
	// Answer is only for `read`: absent, present, partial, foreign or unknown. When the call failed or gave no result, it
	// is unknown: nothing was proved (SAFETY-3).
	Answer string
	// Reason says why, for partial, foreign and unknown.
	Reason *fail.Error
	// Outputs are all of them, also those that Keep got.
	Outputs map[string]any
	// Findings is only for `validate`.
	Findings fail.List
}
