package v1alpha1

import (
	"errors"
	"regexp"
)

type EnvironmentSpec struct {
	Domains                 Domains     `json:"domains"`
	Sites                   []Site      `json:"sites,omitzero"`
	RemoteMachinesAccessKey *AccessKey  `json:"remoteMachinesAccessKey,omitempty"`
	BuildTools              *BuildTools `json:"buildTools,omitempty"`
	// Each value is checked against the named spec as a partial object.
	Defaults map[Kind]map[string]any `json:"defaults,omitzero"`
}

type Domains struct {
	Base     string `json:"base"`
	Machines string `json:"machines,omitempty"`
	Clusters string `json:"clusters,omitempty"`
}
type Site struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
type AccessKey struct {
	KeyPairRef string `json:"keyPairRef"`
}
type BuildTools struct {
	Kustomize string `json:"kustomize,omitempty"`
	Helm      string `json:"helm,omitempty"`
}

var buildToolSelector = regexp.MustCompile("^(0|[1-9][0-9]*)([.](0|[1-9][0-9]*)){0,2}$")

// ValidBuildToolSelector accepts canonical major, major.minor and exact versions.
func ValidBuildToolSelector(value string) bool { return buildToolSelector.MatchString(value) }

var releaseNumber = regexp.MustCompile("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")

func (e EnvironmentSpec) validate() error {
	if !validDomain(e.Domains.Base) {
		return errors.New("invalid base domain")
	}
	for _, domain := range []string{e.Domains.Clusters, e.Domains.Machines} {
		if domain != "" && !validDomain(domain) {
			return errors.New("invalid domain")
		}
	}
	seen := map[string]bool{}
	for _, site := range e.Sites {
		if !validName(site.Name) || seen[site.Name] {
			return errors.New("invalid or duplicate site")
		}
		seen[site.Name] = true
	}
	if e.BuildTools != nil {
		for _, version := range []string{e.BuildTools.Kustomize, e.BuildTools.Helm} {
			if version != "" && !ValidBuildToolSelector(version) {
				return errors.New("build tool requires a quoted major, major.minor or major.minor.patch version")
			}
		}
	}
	return nil
}
