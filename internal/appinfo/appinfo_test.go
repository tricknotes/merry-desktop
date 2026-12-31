package appinfo

import (
	"runtime/debug"
	"testing"
)

func TestWithCommit(t *testing.T) {
	built := func(modified string) *debug.BuildInfo {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "58170291d18f2e"}, {Key: "vcs.modified", Value: modified},
		}}
	}
	for _, tc := range []struct {
		version string
		info    *debug.BuildInfo
		want    string
	}{
		{"0.1.1-dev", built("false"), "0.1.1-dev (5817029)"},
		{"0.1.1-dev", built("true"), "0.1.1-dev (5817029+)"},
		{"0.1.0", built("true"), "0.1.0"},
		{"dev", &debug.BuildInfo{}, "dev"},
		{"dev", nil, "dev"},
	} {
		if got := withCommit(tc.version, tc.info); got != tc.want {
			t.Errorf("withCommit(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}
