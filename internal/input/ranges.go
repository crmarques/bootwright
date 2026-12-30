package input

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/yamltext"
)

// span is a range of addresses that an add-on gives out on one target: a text with `x-address-range`.
type span struct {
	run         *Run
	at, text    string
	names       string     // the path of the field that names the Network
	first, last netip.Addr // not valid when the text is no range
	network     *Object    // nil: the binding names none
}

// spans gives the ranges of all runs, in a fixed order.
func (m *Model) spans() []span {
	var found []span
	for _, run := range m.Runs {
		for _, declared := range run.Addon.Inputs.Values {
			in := run.Inputs[declared.Name]
			if in == nil {
				continue
			}
			declared.Schema.Walk(in.Path, in.Value, func(at definition.Spot) {
				text, ok := at.Value.(string)
				if field := at.Schema.AddressRange; ok && field != "" {
					s := span{run: run, at: at.Path, text: text, names: yamltext.Key(at.Above, field)}
					s.network = run.Binding.refers(s.names)
					s.first, s.last = ends(text)
					found = append(found, s)
				}
			})
		}
	}
	return found
}

// ends gives the first and the last address of a CIDR or of `first-last`. For any other text they are not valid.
func ends(text string) (first, last netip.Addr) {
	if r, err := netip.ParsePrefix(text); err == nil && r == r.Masked() {
		end := r.Addr().AsSlice()
		for bit := r.Bits(); bit < 8*len(end); bit++ {
			end[bit/8] |= 0x80 >> (bit % 8)
		}
		last, _ = netip.AddrFromSlice(end)
		return r.Addr(), last
	}
	from, to, _ := strings.Cut(text, "-")
	first, wrong := netip.ParseAddr(from)
	last, alsoWrong := netip.ParseAddr(to)
	if wrong != nil || alsoWrong != nil || first.Is4() != last.Is4() || last.Less(first) {
		return netip.Addr{}, netip.Addr{}
	}
	return first, last
}

func (s span) holds(ip netip.Addr) bool {
	return s.first.IsValid() && s.first.Is4() == ip.Is4() && !ip.Less(s.first) && !s.last.Less(ip)
}

func (s span) overlaps(other span) bool {
	return other.first.IsValid() && (s.holds(other.first) || other.holds(s.first))
}

func rangesInNetwork(m *loader, say say) {
	for _, s := range m.spans() {
		if !s.first.IsValid() {
			say(s.run.Binding, s.at, "this is no range of addresses: write a CIDR that begins at its first address, or `first-last`")
			continue
		}
		if s.network == nil {
			continue
		}
		inside := false
		for _, r := range s.network.ranges() {
			inside = inside || isHost(r, s.first) && isHost(r, s.last)
		}
		if !inside {
			say(s.run.Binding, s.at, "each address must be a host address of `%s`", s.network.ID())
		}
	}
}

// rangesAtMembers finds the members of the target that the Network does not reach.
func rangesAtMembers(m *loader, say say) {
	for _, s := range m.spans() {
		if s.network == nil {
			continue
		}
		var without []string
		for _, member := range m.nodes(s.run.Target) {
			if there, ok := member.Object.arriving(); ok && !slices.Contains(there, s.network.Name) {
				without = append(without, "`"+member.Object.ID()+"`")
			}
		}
		if without != nil {
			say(s.run.Binding, s.names, "`%s` arrives at no port of %s, and any member of `%s` can be the one that answers for the addresses",
				s.network.ID(), strings.Join(without, ", "), s.run.Target.ID())
		}
	}
}

// arriving gives the Networks at all NICs of a Machine. ok is false when the input does not say it for each of them.
func (o *Object) arriving() (networks []string, ok bool) {
	owner, at, _ := o.ports()
	for _, nic := range owner.list(at) {
		name, _ := nic["name"].(string)
		untagged, tagged, known := o.carried(name)
		if !known {
			return nil, false
		}
		networks, ok = append(append(networks, untagged), tagged...), true
	}
	return networks, ok
}

func freeRanges(m *loader, say say) {
	all := slices.DeleteFunc(m.spans(), func(s span) bool { return s.network == nil })
	for _, o := range m.Objects() {
		if slices.Contains([]string{"AddonBinding", "Secret", "EgressProfile"}, o.Kind.Name) {
			continue
		}
		held(o.Spec, "spec", func(at string, ip netip.Addr) {
			for _, s := range all {
				if s.holds(ip) {
					say(s.run.Binding, s.at, "the range holds `%s`, which also stands in `%s` at `%s`", ip, o.ID(), at)
				}
			}
		})
	}
}

// held calls use for each text of a value that is an IP address, alone, with its prefix length or as the host of a URL.
func held(value any, at string, use func(at string, ip netip.Addr)) {
	switch v := value.(type) {
	case map[string]any:
		for _, name := range sorted(v) {
			held(v[name], yamltext.Key(at, name), use)
		}
	case []any:
		for i, one := range v {
			held(one, yamltext.Item(at, i), use)
		}
	case string:
		if u, err := url.Parse(v); err == nil && u.Host != "" {
			v = u.Hostname()
		}
		if ip, err := netip.ParseAddr(v); err == nil {
			use(at, ip)
		} else if r, err := netip.ParsePrefix(v); err == nil && (r != r.Masked() || r.IsSingleIP()) {
			use(at, r.Addr())
		}
	}
}

func separateRanges(m *loader, say say) {
	all := m.spans()
	for i, s := range all {
		for _, other := range all[:i] {
			if !s.overlaps(other) {
				continue
			}
			if slices.ContainsFunc(s.run.Target.StandsFor(), other.run.On) {
				say(s.run.Binding, s.at, "the range overlaps `%s` of `%s`", other.text, other.run.ID())
			} else if s.network != nil && s.network == other.network {
				say(s.run.Binding, s.at, "the range overlaps `%s` of `%s` in the same Network", other.text, other.run.ID())
			}
		}
	}
}
