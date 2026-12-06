package tooltable

import (
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// DependencyVersions is version intent: for a client one exact release or
// empty for the build's default. Libvirt is not declarable: it is the constant
// latest the frozen controller request still carries.
type DependencyVersions struct {
	Libvirt string `json:"libvirt"`
	Helm    string `json:"helm"`
	Govc    string `json:"govc"`
	Virtctl string `json:"virtctl"`
}

func DefaultDependencyVersions() DependencyVersions {
	return DependencyVersions{Libvirt: "latest"}
}

func SelectDependencyVersions(environment api.Object) (DependencyVersions, error) {
	versions := DefaultDependencyVersions()
	configured := environment.Spec().Get("dependencyVersions")
	if configured.Present() && configured.Type() != api.Mapping {
		return DependencyVersions{}, Failure(environment, "api.value", "$.spec.dependencyVersions", "dependency versions must be an object")
	}
	for _, field := range configured.Fields() {
		var target *string
		switch field.Name {
		case "helm":
			target = &versions.Helm
		case "govc":
			target = &versions.Govc
		case "virtctl":
			target = &versions.Virtctl
		default:
			return DependencyVersions{}, Failure(environment, "api.value", "$.spec.dependencyVersions."+field.Name, "dependency version names must identify a supported dependency")
		}
		if field.Value.Type() != api.String || !api.ValidLexical(api.LexicalCLIVersion, field.Value.Text()) {
			return DependencyVersions{}, Failure(environment, "api.value", "$.spec.dependencyVersions."+field.Name, "dependency version must be an exact publisher release tag")
		}
		*target = strings.TrimPrefix(field.Value.Text(), "v")
	}
	return versions, nil
}
