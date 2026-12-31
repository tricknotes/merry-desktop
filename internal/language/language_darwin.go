package language

import (
	"context"
	"os"
	"os/exec"
)

// preferred asks the system settings when there is no locale, as in an app
// started from the Finder.
func preferred(ctx context.Context) string {
	if tag := fromEnv(os.Getenv); tag != "" {
		return tag
	}
	out, err := exec.CommandContext(ctx, "defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return ""
	}
	return firstOfList(string(out))
}
