package clients

import (
	"regexp"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type (
	ToolKind    string
	ToolVersion string
)

var (
	toolKindGrammar    = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	toolVersionGrammar = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+~:-]{0,63}$`)
)

func (k *ToolKind) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(k, text, toolKindGrammar.MatchString)
}

func (v *ToolVersion) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(v, text, toolVersionGrammar.MatchString)
}
