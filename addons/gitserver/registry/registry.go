// Package registry binds the trusted server catalog to native implementations.
// Only the provider boundary needs to load these drivers.
package registry

import (
	"github.com/crmarques/bootwright/addons"
	gitea "github.com/crmarques/bootwright/addons/gitea/driver"
	gitlab "github.com/crmarques/bootwright/addons/gitlab/driver"
	"github.com/crmarques/bootwright/addons/gitserver"
)

// The shipped digest gates trust and covers the version, so a package bump
// needs no edit here.
var serverAdapters = map[string]gitserver.Factory{
	"gitlab": gitlab.New,
	"gitea":  gitea.New,
}

func Lookup(p addons.Package) gitserver.Factory {
	if !p.Trusted("gitServer") {
		return nil
	}
	return serverAdapters[p.Ref.Name]
}
