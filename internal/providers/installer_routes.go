package providers

import (
	"fmt"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/services"
)

func originAllowed(route api.ImageRoute) bool {
	return slices.ContainsFunc(route.Attempts, func(where api.PullLocation) bool { return where.Repository == route.Origin })
}

// Both the installer and the controller-side oc wrapper consume this table.
// Omitting the policy on an isolated route would silently allow origin pulls.
func installerRoutes(routes []api.ImageRoute, sourcePolicy bool, pullRef string, bundles []string, parts map[string][]byte, read func(string) (map[string][]byte, error)) ([]object, []object, []string, error) {
	trust := slices.Clone(bundles)
	var sources, bindings []object
	bound := map[string]string{}
	for _, route := range routes {
		var mirrors []string
		fallback := originAllowed(route)
		for _, where := range route.Attempts {
			if where.Verification != "verified" {
				return nil, nil, nil, missingSource
			}
			if where.Repository != route.Origin {
				mirrors = append(mirrors, where.Repository)
			}
			if where.TrustBundleRef != "" && !slices.Contains(trust, where.TrustBundleRef) {
				trust = append(trust, where.TrustBundleRef)
			}
			ref := where.CredentialsRef
			if ref == "" || ref == pullRef {
				continue
			}
			host, _, _ := strings.Cut(where.Repository, "/")
			if old, ok := bound[host]; ok {
				if old != ref {
					return nil, nil, nil, missingSource
				}
				continue
			}
			bound[host] = ref
			login, err := read(ref)
			if err != nil {
				return nil, nil, nil, err
			}
			prefix := fmt.Sprintf("registryCredential%d", len(bindings))
			binding := object{"host": host, "credentialsRef": ref}
			switch {
			case len(login[".dockerconfigjson"]) != 0:
				binding["credentialsType"] = "dockerConfigJson"
				parts[prefix+"Auth"] = login[".dockerconfigjson"]
			case len(login["username"]) != 0 && len(login["password"]) != 0:
				binding["credentialsType"] = "usernamePassword"
				parts[prefix+"Username"], parts[prefix+"Password"] = login["username"], login["password"]
			default:
				return nil, nil, nil, services.PendingCredential
			}
			bindings = append(bindings, binding)
		}
		if len(mirrors) == 0 {
			if !fallback {
				return nil, nil, nil, missingSource
			}
			continue
		}
		source := object{"source": route.Origin, "mirrors": mirrors}
		if !fallback {
			if !sourcePolicy {
				return nil, nil, nil, sourcePolicyUnsupported
			}
			source["sourcePolicy"] = "NeverContactSource"
		}
		sources = append(sources, source)
	}
	return sources, bindings, trust, nil
}
