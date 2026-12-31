package host

import (
	"context"
	"os/exec"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/endpoint"
)

// DockerCommand returns the user's docker CLI with args, for the engine e. It ends
// with ctx.
func DockerCommand(ctx context.Context, e endpoint.Endpoint, args ...string) (*exec.Cmd, error) {
	if distro := e.Distro(); distro != "" {
		return exec.CommandContext(ctx, "wsl.exe", append([]string{"--distribution", distro, "--exec", "docker"}, args...)...), nil
	}
	docker, err := findDocker()
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, docker, append(engineArgs(e), args...)...), nil
}

// engineArgs are the options that make the docker CLI use the engine e.
func engineArgs(e endpoint.Endpoint) []string {
	if name, ok := strings.CutPrefix(e.ID, "context:"); ok {
		return []string{"--context", name}
	}
	if e.ID == "env" {
		return nil // docker reads DOCKER_HOST too
	}
	return []string{"--host", e.Address}
}
