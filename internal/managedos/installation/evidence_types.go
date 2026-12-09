package installation

import (
	"net/url"
	"regexp"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type (
	AddressBound      struct{}
	GuestBound        struct{}
	MediaBound        struct{}
	RootWWNBound      struct{}
	NetworkValueBound struct{}
)

func (AddressBound) MaxBytes() int      { return 128 }
func (AddressBound) Unicode() bool      { return false }
func (GuestBound) MaxBytes() int        { return 4096 }
func (GuestBound) Unicode() bool        { return false }
func (MediaBound) MaxBytes() int        { return 1024 }
func (MediaBound) Unicode() bool        { return false }
func (RootWWNBound) MaxBytes() int      { return 256 }
func (RootWWNBound) Unicode() bool      { return false }
func (NetworkValueBound) MaxBytes() int { return adapterprotocol.ValueBound{}.MaxBytes() }
func (NetworkValueBound) Unicode() bool { return false }

type (
	AddressText      = adapterprotocol.HostText[AddressBound]
	GuestText        = adapterprotocol.HostText[GuestBound]
	MediaText        = adapterprotocol.HostText[MediaBound]
	RootWWNText      = adapterprotocol.HostText[RootWWNBound]
	NetworkValueText = adapterprotocol.HostText[NetworkValueBound]
)

func NewAddressText(value string) AddressText {
	return adapterprotocol.NewHostText[AddressBound](value)
}
func NewGuestText(value string) GuestText { return adapterprotocol.NewHostText[GuestBound](value) }
func NewMediaText(value string) MediaText { return adapterprotocol.NewHostText[MediaBound](value) }
func NewRootWWNText(value string) RootWWNText {
	return adapterprotocol.NewHostText[RootWWNBound](value)
}
func NewNetworkValue(value string) NetworkValueText {
	return adapterprotocol.NewHostText[NetworkValueBound](value)
}

type Digest = adapterprotocol.Digest

type (
	PowerState       string
	MediaRetirement  string
	RegistrationKind string
	UpdateKind       string
	UpdatePin        string
	ReleaseVersion   string
	KernelVersion    string
	OSToken          string
	ConsumerID       string
	MediaOrigin      string
	NetworkReading   string
)

const (
	NetworkCompared   NetworkReading = "compared"
	NetworkUnreadable NetworkReading = "unreadable"
)

var (
	consumerGrammar = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	osTokenGrammar  = regexp.MustCompile(`^[A-Za-z0-9._-]{0,64}$`)
)

func (PowerState) Values() []string      { return []string{"On", "Off"} }
func (MediaRetirement) Values() []string { return []string{"none", "foreign"} }
func (RegistrationKind) Values() []string {
	return []string{registrationOwned, registrationPending, registrationAbsent, registrationForeign, registrationUnregistered, registrationRetained}
}
func (UpdateKind) Values() []string {
	return []string{updateNone, updateAbsent, updatePending, updateUpgraded, updateComplete, updateForeign}
}
func (UpdatePin) Values() []string {
	return []string{pinRelease, pinContentView, pinVariable, pinMajor}
}
func (NetworkReading) Values() []string {
	return []string{string(NetworkCompared), string(NetworkUnreadable)}
}

func (p *PowerState) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(p, text, p.Values())
}
func (m *MediaRetirement) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(m, text, m.Values())
}
func (r *RegistrationKind) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(r, text, r.Values())
}
func (u *UpdateKind) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(u, text, u.Values())
}
func (u *UpdatePin) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(u, text, u.Values())
}
func (n *NetworkReading) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(n, text, n.Values())
}
func (v *ReleaseVersion) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(v, text, updateRelease.MatchString)
}
func (k *KernelVersion) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(k, text, updateKernel.MatchString)
}
func (o *OSToken) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(o, text, osTokenGrammar.MatchString)
}
func (c *ConsumerID) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(c, text, consumerGrammar.MatchString)
}
func (o *MediaOrigin) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(o, text, validMediaOrigin)
}

func validMediaOrigin(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && len(value) <= 300 && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" &&
		parsed.User == nil && parsed.Path == "" && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" && parsed.String() == value
}
