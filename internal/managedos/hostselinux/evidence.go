package hostselinux

import (
	"regexp"

	"github.com/crmarques/bootwright/internal/adapterprotocol"
)

type Evidence struct {
	Changed       bool                   `json:"changed"`
	Postcondition bool                   `json:"postcondition"`
	Prior         *Prior                 `json:"prior,omitempty"`
	Rebooted      bool                   `json:"rebooted"`
	Request       adapterprotocol.Digest `json:"request"`
	State         State                  `json:"state"`
	Version       ReceiptVersion         `json:"version"`
}

type Prior struct {
	KernelArguments []KernelArgument `json:"kernelArguments"`
	Mode            *Mode            `json:"mode"`
	Policy          *Policy          `json:"policy"`
	Runtime         Mode             `json:"runtime"`
}

func (p *Prior) valid() bool {
	if p.Runtime == "" || p.Mode != nil && *p.Mode == "" || p.Policy != nil && *p.Policy == "" || len(p.KernelArguments) > 4 {
		return false
	}
	for _, argument := range p.KernelArguments {
		if argument == "" {
			return false
		}
	}
	return true
}

type (
	State          string
	ReceiptVersion string
	Mode           string
	Policy         string
	KernelArgument string
)

func (s *State) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(s, text, []string{"absent", "partial", "complete", "unknown"})
}

func (v *ReceiptVersion) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(v, text, []string{EvidenceVersion})
}

func (m *Mode) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseEnum(m, text, []string{"enforcing", "permissive", "disabled"})
}

var (
	policyGrammar         = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	kernelArgumentGrammar = regexp.MustCompile(`^(?:selinux|enforcing)=[0-9]{1,3}$`)
)

func (p *Policy) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(p, text, policyGrammar.MatchString)
}

func (a *KernelArgument) UnmarshalText(text []byte) error {
	return adapterprotocol.ParseGrammar(a, text, kernelArgumentGrammar.MatchString)
}
