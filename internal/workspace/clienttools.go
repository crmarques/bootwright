package workspace

import (
	"runtime"
	"slices"
	"strings"
)

// A client tool is one catalog artifact family. The artifact name is the key,
// the executables it provides are its members, and a caller reads every
// per-artifact fact here instead of switching on a name.
type clientTool struct {
	consumer       string
	members        []string
	memberDir      string
	format         string
	defaultVersion string
	defaultSHA256  string
}

// A machine substrate consumes its tools under its MachineProvider
// Backend().Name, so consumerKubeVirt must equal that name.
const (
	consumerOpenShift = "openshift"
	consumerKubeVirt  = "kubevirt"
	consumerRenderer  = "renderer"
)

var clientTools = map[string]clientTool{
	"openshift-clients":      {consumer: consumerOpenShift, members: []string{"oc", "kubectl"}, format: "tar.gz"},
	"openshift-install":      {consumer: consumerOpenShift, members: []string{"openshift-install"}, format: "tar.gz"},
	"openshift-install-fips": {consumer: consumerOpenShift, members: []string{"openshift-install-fips"}, format: "tar.gz"},
	"oc-mirror":              {consumer: consumerOpenShift, members: []string{"oc-mirror"}, format: "tar.gz"},
	"virtctl": {
		consumer: consumerKubeVirt, members: []string{"virtctl"}, format: "binary",
		defaultVersion: "1.10.0", defaultSHA256: "a46a344917e7131c5bdebcc186804b16127b9b6606525e39beacfbb9e326e737",
	},
	"helm": {
		consumer: consumerRenderer, members: []string{"helm"}, format: "tar.gz",
		memberDir:      runtime.GOOS + "-" + runtime.GOARCH + "/",
		defaultVersion: "4.3.3", defaultSHA256: "6cdf79e68da335e67f615c89c9ff090ff4733dbfef5ee8fd5f93ffbdd7460656",
	},
	"kustomize": {
		consumer: consumerRenderer, members: []string{"kustomize"}, format: "tar.gz",
		defaultVersion: "5.8.3", defaultSHA256: "cb9e31198d3f63b44848bd0afc4c8efc56e6cfef9c93a4a39a211940e6decd61",
	},
}

// archiveMembers lists the member paths inside the vendor archive, in the
// form the controller file projection records.
func (t clientTool) archiveMembers() []string {
	paths := make([]string, len(t.members))
	for i, member := range t.members {
		paths[i] = t.memberDir + member
	}
	return paths
}

// ClientArtifact names the artifact that provides an executable.
func ClientArtifact(member string) (string, bool) {
	for artifact, tool := range clientTools {
		if slices.Contains(tool.members, member) {
			return artifact, true
		}
	}
	return "", false
}

// ClientDefault returns the build's default version and archive digest.
func ClientDefault(artifact string) (version, sha256 string) {
	tool := clientTools[artifact]
	return tool.defaultVersion, tool.defaultSHA256
}

// clientArtifactNames lists the catalog names of a consumer's artifacts,
// each at the version the pick function chooses for it.
func clientArtifactNames(consumer string, pick func(artifact string, tool clientTool) string) []string {
	var names []string
	for artifact, tool := range clientTools {
		if tool.consumer == consumer {
			names = append(names, artifact+"-"+pick(artifact, tool))
		}
	}
	return names
}

// SubstrateClients lists, sorted, the client artifacts that a machine
// substrate needs, by its MachineProvider Backend().Name.
func SubstrateClients(backend string) []string {
	var names []string
	for artifact, tool := range clientTools {
		if tool.consumer == backend {
			names = append(names, artifact)
		}
	}
	slices.Sort(names)
	return names
}

func clientOutputs(name string) ([]string, bool) {
	for artifact, tool := range clientTools {
		if version, ok := strings.CutPrefix(name, artifact+"-"); ok && len(version) > 0 && version[0] >= '0' && version[0] <= '9' {
			return slices.Clone(tool.members), true
		}
	}
	return nil, false
}
