package adapterprotocol

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
)

var errIdentifier = errors.New("value is outside its closed grammar")

var (
	uidGrammar    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	nameGrammar   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
	digestGrammar = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ParseEnum[T ~string](target *T, text []byte, values []string) error {
	if len(text) != 0 && !slices.Contains(values, string(text)) {
		return errIdentifier
	}
	*target = T(text)
	return nil
}

// ParseGrammar sets target to text when valid accepts it; the empty text stays the empty value.
func ParseGrammar[T ~string](target *T, text []byte, valid func(string) bool) error {
	if len(text) != 0 && !valid(string(text)) {
		return errIdentifier
	}
	*target = T(text)
	return nil
}

type UID string

func (u *UID) UnmarshalText(text []byte) error {
	return ParseGrammar(u, text, uidGrammar.MatchString)
}

type KubernetesName string

func (n *KubernetesName) UnmarshalText(text []byte) error {
	return ParseGrammar(n, text, nameGrammar.MatchString)
}

type Digest string

func (d *Digest) UnmarshalText(text []byte) error {
	return ParseGrammar(d, text, digestGrammar.MatchString)
}

type Origin string

func (o *Origin) UnmarshalText(text []byte) error {
	return ParseGrammar(o, text, ValidOrigin)
}

func ValidOrigin(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && len(value) <= 256 && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil &&
		(parsed.Path == "" || parsed.Path == "/") && parsed.RawQuery == "" && parsed.Fragment == ""
}
