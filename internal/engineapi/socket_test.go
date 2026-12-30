package engineapi

import (
	"os"
	"path/filepath"
	"testing"
)

// socketPath returns a path for a socket. t.TempDir contains the name of the
// test, and on macOS that gets too long for a socket (104 bytes).
func socketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "docker.sock")
}
