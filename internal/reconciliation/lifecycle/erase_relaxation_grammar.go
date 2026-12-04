package lifecycle

import (
	"fmt"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	EraseAuthorization      = "erase="
	EraseMetadataClear      = reconciliation.RelaxMetadataClear
	EraseRetain             = reconciliation.RelaxRetain
	eraseLogical            = "logicalOverwrite"
	AbandonAuthorization    = "abandon="
	Abandon                 = reconciliation.RelaxAbandon
	Unregistered            = "unregistered"
	PoweredOffAuthorization = "powered-off="
	PoweredOff              = reconciliation.RelaxPoweredOff
)

func IsEraseAuthorization(token string) bool {
	return token == strings.TrimSuffix(EraseAuthorization, "=") || strings.HasPrefix(token, EraseAuthorization)
}

func IsAbandonAuthorization(token string) bool {
	return token == Abandon || strings.HasPrefix(token, AbandonAuthorization)
}

func IsPoweredOffAuthorization(token string) bool {
	return token == PoweredOff || strings.HasPrefix(token, PoweredOffAuthorization)
}

func IsRelaxationAuthorization(token string) bool {
	return IsEraseAuthorization(token) || IsAbandonAuthorization(token) || IsPoweredOffAuthorization(token)
}

func ParsePoweredOff(tokens []string) ([]string, error) {
	var machines []string
	for _, token := range tokens {
		if !IsPoweredOffAuthorization(token) {
			continue
		}
		machine, _ := strings.CutPrefix(token, PoweredOffAuthorization)
		switch {
		case token == PoweredOff || machine == "":
			return nil, fmt.Errorf("--authorize %s must be powered-off=<machine>", token)
		case !api.ValidLexical("name", machine):
			return nil, fmt.Errorf("--authorize %s: %q is not a Machine name; use the Machine's metadata.name, a lowercase DNS label", token, machine)
		case slices.Contains(machines, machine):
			return nil, fmt.Errorf("--authorize powered-off=%s names Machine %s more than once; name it once", machine, machine)
		}
		machines = append(machines, machine)
	}
	slices.Sort(machines)
	return machines, nil
}

func ParseRelaxations(tokens []string) (map[string]string, error) {
	poweredOff, err := ParsePoweredOff(tokens)
	if err != nil {
		return nil, err
	}
	var relaxations map[string]string
	for _, token := range tokens {
		if IsPoweredOffAuthorization(token) {
			continue
		}
		machine, method, err := parseRelaxation(token)
		if err != nil {
			return nil, err
		}
		if earlier, repeated := relaxations[machine]; repeated {
			if earlier != Abandon && method != Abandon {
				return nil, fmt.Errorf("--authorize erase=%s:... names Machine %s more than once; give each Machine one method", machine, machine)
			}
			return nil, fmt.Errorf("--authorize abandon=%s names Machine %s that another --authorize token also names; an abandoned Machine is neither erased nor relaxed, so name it once", machine, machine)
		}
		if relaxations == nil {
			relaxations = map[string]string{}
		}
		relaxations[machine] = method
	}
	for _, machine := range poweredOff {
		switch relaxations[machine] {
		case EraseRetain:
			return nil, fmt.Errorf("--authorize powered-off=%s and erase=%s:retain name one Machine; a Machine counted stopped on its BMC proof keeps its erase, so drop one", machine, machine)
		case Abandon:
			return nil, fmt.Errorf("--authorize powered-off=%s and abandon=%s name one Machine; a Machine counted stopped on its BMC proof is erased, never abandoned, so drop one", machine, machine)
		}
	}
	return relaxations, nil
}

func parseRelaxation(token string) (string, string, error) {
	if IsAbandonAuthorization(token) {
		machine, _ := strings.CutPrefix(token, AbandonAuthorization)
		switch {
		case token == Abandon || machine == "":
			return "", "", fmt.Errorf("--authorize %s must be abandon=<machine>", token)
		case !api.ValidLexical("name", machine):
			return "", "", fmt.Errorf("--authorize %s: %q is not a Machine name; use the Machine's metadata.name, a lowercase DNS label", token, machine)
		}
		return machine, Abandon, nil
	}
	value, _ := strings.CutPrefix(token, EraseAuthorization)
	machine, method, named := strings.Cut(value, ":")
	switch {
	case !named || machine == "" || method == "":
		return "", "", fmt.Errorf("--authorize %s must be erase=<machine>:metadataClear or erase=<machine>:retain", token)
	case !api.ValidLexical("name", machine):
		return "", "", fmt.Errorf("--authorize %s: %q is not a Machine name; use the Machine's metadata.name, a lowercase DNS label", token, machine)
	case method == eraseLogical:
		return "", "", fmt.Errorf("--authorize %s: a relaxation never strengthens or restates the declared method; name metadataClear or retain, or omit the token to erase as declared", token)
	case method != EraseMetadataClear && method != EraseRetain:
		return "", "", fmt.Errorf("--authorize %s: %q is not a relaxation; use metadataClear or retain", token, method)
	}
	return machine, method, nil
}
