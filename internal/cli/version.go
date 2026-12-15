package cli

import (
	"runtime/debug"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// Both Make targets stamp these at link time. Plain go builds can still
// supply their own VCS settings without a checkout on the controller.
var buildCommit, buildSource, buildTag string

func versionResult() map[string]string {
	commit, source, tag := buildCommit, buildSource, buildTag
	if commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			if info.Main.Version != "(devel)" && !strings.Contains(info.Main.Version, "+dirty") {
				tag = info.Main.Version
			}
			for _, setting := range info.Settings {
				switch setting.Key {
				case "vcs.revision":
					commit = setting.Value
				case "vcs.modified":
					source = "clean"
					if setting.Value == "true" {
						source = "modified"
					}
				}
			}
		}
	}
	return versionFields(commit, source, tag)
}

func versionFields(commit, source, tag string) map[string]string {
	version := "devel"
	if commit == "" {
		commit, source = "unknown", "unknown"
		if tag != "" {
			version = tag
		}
	} else {
		version += "+" + commit
		switch source {
		case "clean":
			if tag != "" {
				version = tag
			}
		case "modified":
			version += ".dirty"
		default:
			source = "unknown"
		}
	}
	return map[string]string{"version": version, "build": commit, "source": source, "apiVersion": api.APIVersion}
}
