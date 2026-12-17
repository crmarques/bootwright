package providers

import (
	"fmt"

	"github.com/crmarques/bootwright/internal/services"
)

// installProxy selects the route the installation uses. A credential joins
// only the bound material of the media build, never the frozen request.
func (d clusterInstall) installProxy(ref string, install object, parts map[string][]byte) (config, build object, ca string, request object, err error) {
	choice, err := d.proxyChoice(ref)
	if err != nil {
		return nil, nil, "", nil, err
	}
	domain := fmt.Sprintf("%s.%v", d.name, install["baseDomain"])
	var networks []string
	if networking, ok := install["networking"].(object); ok {
		subnets, _ := networking["machineNetwork"].([]object)
		for _, subnet := range subnets {
			if cidr, ok := subnet["cidr"].(string); ok {
				networks = append(networks, cidr)
			}
		}
	}
	config, build = choice.render(installNoProxy(choice.noProxy, domain, networks))
	if choice.credentials != "" {
		login, err := d.secret(choice.credentials)
		if err != nil {
			return nil, nil, "", nil, err
		}
		if len(login["username"]) == 0 || len(login["password"]) == 0 {
			return nil, nil, "", nil, services.PendingCredential
		}
		parts["proxyUsername"], parts["proxyPassword"] = login["username"], login["password"]
		request = object{"credentialsRef": choice.credentials}
	}
	return config, build, choice.ca, request, nil
}
