//go:build !windows && !darwin

package language

import (
	"context"
	"os"
	"os/exec"

	"github.com/tricknotes/merry-desktop/internal/folders"
)

// preferred asks Windows when a WSL distro has no locale: C.UTF-8 is what
// Ubuntu is installed with there.
func preferred(ctx context.Context) string {
	if tag := fromEnv(os.Getenv); tag != "" || !folders.InWSL() {
		return tag
	}
	// The PATH of Windows can be turned off (appendWindowsPath in wsl.conf).
	for _, reg := range []string{"reg.exe", "/mnt/c/Windows/System32/reg.exe"} {
		out, err := exec.CommandContext(ctx, reg, "query", `HKCU\Control Panel\Desktop`, "/s", "/f", "PreferredUILanguages", "/v").Output()
		if err == nil {
			return fromRegistry(string(out))
		}
	}
	return ""
}
