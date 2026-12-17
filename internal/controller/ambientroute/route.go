// Package ambientroute reads the proxy variables of an environment for a
// command that belongs to no context (CLI-38). A command that belongs to a
// context never calls it: its proxy is desired state (CLI-39).
package ambientroute

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const maxBypassEntries = 256

var domain = regexp.MustCompile(`^\.?[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// Route is a checked proxy and bypass list. The zero value connects directly.
type Route struct {
	https  *url.URL
	bypass []string
}

func invalid(name, reason string) error {
	return fmt.Errorf("cli.proxy-invalid: %s %s", name, reason)
}

// FromEnvironment reads HTTPS_PROXY and NO_PROXY, each in upper or lower
// case. No error text carries a value.
func FromEnvironment(lookup func(string) (string, bool)) (Route, error) {
	var r Route
	proxy, err := value(lookup, "HTTPS_PROXY")
	if err != nil {
		return Route{}, err
	}
	list, err := value(lookup, "NO_PROXY")
	if err != nil {
		return Route{}, err
	}
	if proxy != "" {
		if r.https, err = endpoint(proxy); err != nil {
			return Route{}, err
		}
	}
	if list != "" {
		if r.bypass, err = entries(list); err != nil {
			return Route{}, err
		}
	}
	if r.https == nil {
		r.bypass = nil
	}
	return r, nil
}

func value(lookup func(string) (string, bool), name string) (string, error) {
	upper, _ := lookup(name)
	lower, _ := lookup(strings.ToLower(name))
	upper, lower = strings.TrimSpace(upper), strings.TrimSpace(lower)
	if upper != "" && lower != "" && upper != lower {
		return "", invalid(name, "and "+strings.ToLower(name)+" are set to different values")
	}
	if upper == "" {
		upper = lower
	}
	for _, c := range upper {
		if c <= 32 && c != ' ' || c >= 127 {
			return "", invalid(name, "holds a control or non-ASCII character")
		}
	}
	return upper, nil
}

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	bad := err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.Path != "" && u.Path != "/"
	if !bad {
		if port := u.Port(); port != "" {
			n, perr := strconv.Atoi(port)
			bad = perr != nil || n < 1 || n > 65535
		}
		bad = bad || strings.ContainsAny(u.Host, " ")
	}
	if bad {
		return nil, invalid("HTTPS_PROXY", "must be an http or https URL with a host and an optional port, without a user, path, query or fragment")
	}
	return &url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}, nil
}

func entries(list string) ([]string, error) {
	seen := map[string]bool{}
	var result []string
	for _, entry := range strings.Split(list, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" || seen[entry] {
			continue
		}
		if _, err := netip.ParsePrefix(entry); err != nil {
			if _, err = netip.ParseAddr(entry); err != nil && !domain.MatchString(entry) {
				return nil, invalid("NO_PROXY", "has an entry that is not a host, a .domain suffix, an IP address or a CIDR")
			}
		}
		seen[entry] = true
		result = append(result, entry)
	}
	if len(result) > maxBypassEntries {
		return nil, invalid("NO_PROXY", "has too many entries")
	}
	return result, nil
}

// Direct reports that no proxy was selected.
func (r Route) Direct() bool { return r.https == nil }

// Host names the proxy without credentials, for a log line.
func (r Route) Host() string {
	if r.https == nil {
		return ""
	}
	return r.https.Host
}

func (r Route) list() string { return strings.Join(r.bypass, ",") }

// Assignments are the arguments that give `sudo` exactly this route. They go
// before the `--` of `sudo`: after it, `sudo` runs an assignment as a command.
func (r Route) Assignments() []string {
	if r.https == nil {
		return nil
	}
	result := []string{"HTTPS_PROXY=" + r.https.String()}
	if len(r.bypass) > 0 {
		result = append(result, "NO_PROXY="+r.list())
	}
	return result
}

// Environment is the route for a child tool such as dnf, whose HTTP library
// reads the lower-case names.
func (r Route) Environment() []string {
	if r.https == nil {
		return nil
	}
	result := []string{"https_proxy=" + r.https.String()}
	if len(r.bypass) > 0 {
		result = append(result, "no_proxy="+r.list())
	}
	return result
}

// Proxy is the proxy function of an HTTP transport. A destination that the
// bypass list names connects directly; no resolver is consulted.
func (r Route) Proxy(req *http.Request) (*url.URL, error) {
	if r.https == nil || bypassed(req.URL.Hostname(), r.bypass) {
		return nil, nil
	}
	u := *r.https
	return &u, nil
}

func bypassed(host string, bypass []string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	ip, ipErr := netip.ParseAddr(host)
	for _, entry := range bypass {
		if network, err := netip.ParsePrefix(entry); err == nil {
			if ipErr == nil && network.Contains(ip) {
				return true
			}
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil {
			if ipErr == nil && addr == ip {
				return true
			}
			continue
		}
		if entry == host || strings.HasPrefix(entry, ".") && strings.HasSuffix(host, entry) {
			return true
		}
	}
	return false
}

type key struct{}

// WithContext carries a route to the one call that may use it, so a command
// that belongs to a context finds none.
func WithContext(ctx context.Context, r Route) context.Context {
	return context.WithValue(ctx, key{}, r)
}

func FromContext(ctx context.Context) Route {
	r, _ := ctx.Value(key{}).(Route)
	return r
}
