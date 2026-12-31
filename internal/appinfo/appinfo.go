// Package appinfo holds the names the app uses for itself.
//
// The product name is not decided yet (it must not contain "Docker"). Every
// user-visible name and every OS resource name derives from these constants,
// so renaming the app is a change in this file only.
package appinfo

import (
	"runtime/debug"
	"strings"
)

const (
	// DisplayName is shown in the tray tooltip and window titles.
	DisplayName = "Merry Desktop"
	// ID is used for OS resources: the WSL distro, the named pipe, data directories.
	ID = "merry-desktop"
	// EngineName is the name of the VM that runs the container engine.
	EngineName = ID + "-engine"
)

// Version is set when a release is built (-ldflags "-X ...appinfo.Version=0.1.0").
var Version = "dev"

// FullVersion adds the commit to a version that is not released, because many
// builds share its number: "0.1.1-dev (5817029)", with a "+" for local changes.
func FullVersion() string {
	info, _ := debug.ReadBuildInfo()
	return withCommit(Version, info)
}

func withCommit(version string, info *debug.BuildInfo) string {
	if info == nil || !strings.HasSuffix(version, "dev") {
		return version
	}
	commit, changed := "", ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision" && len(s.Value) >= 7:
			commit = s.Value[:7]
		case s.Key == "vcs.modified" && s.Value == "true":
			changed = "+"
		}
	}
	if commit == "" {
		return version
	}
	return version + " (" + commit + changed + ")"
}
