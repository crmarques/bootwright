// Package registry binds the trusted server catalog to native implementations.
// Only the provider boundary needs to load these drivers.
package registry

import (
	"github.com/crmarques/bootwright/addons"
	gitea "github.com/crmarques/bootwright/addons/gitea/driver"
	gitlab "github.com/crmarques/bootwright/addons/gitlab/driver"
	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var serverAdapters = map[api.AddonRef]gitserver.Factory{
	{Name: "gitlab", Version: "0.3.0"}: gitlab.New,
	{Name: "gitea", Version: "0.1.0"}:  gitea.New,
}

func Lookup(p addons.Package) gitserver.Factory {
	if !p.Trusted("gitServer") {
		return nil
	}
	return serverAdapters[p.Ref]
}
