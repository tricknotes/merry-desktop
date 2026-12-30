package endpoint

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindOrdersTheCurrentContextFirst(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".docker/config.json"), `{"currentContext":"colima"}`)
	write(t, filepath.Join(home, ".docker/contexts/meta/aaa/meta.json"),
		`{"Name":"remote","Endpoints":{"docker":{"Host":"ssh://me@example.com:2222"}}}`)
	write(t, filepath.Join(home, ".docker/contexts/meta/bbb/meta.json"),
		`{"Name":"colima","Endpoints":{"docker":{"Host":"unix:///x/colima.sock"}}}`)
	f := &Finder{Home: home, GOOS: "linux", Getenv: func(string) string { return "" },
		Distros: func(context.Context) []string { return []string{"Ubuntu"} }}
	var ids []string
	for _, e := range f.Find(context.Background()) {
		if e.ID != "default" { // depends on the machine
			ids = append(ids, e.ID)
		}
	}
	if want := []string{"context:colima", "context:remote", "wsl:Ubuntu"}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}

	f.Getenv = func(k string) string {
		return map[string]string{"DOCKER_HOST": "unix:///x/colima.sock"}[k]
	}
	if got := f.Find(context.Background()); got[0].ID != "env" || slices.ContainsFunc(got, func(e Endpoint) bool { return e.ID == "context:colima" }) {
		t.Errorf("DOCKER_HOST must come first, and its address only once: %+v", got)
	}
}

func TestRemote(t *testing.T) {
	for addr, want := range map[string]bool{
		"unix:///var/run/docker.sock": false, "npipe:////./pipe/docker_engine": false, "wsl://Ubuntu": false,
		"tcp://127.0.0.1:2375": false, "tcp://10.0.0.1:2375": true, "ssh://host": true,
	} {
		if got := (Endpoint{Address: addr}).Remote(); got != want {
			t.Errorf("Remote(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestSSHArgs(t *testing.T) {
	u, _ := url.Parse("ssh://me@example.com:2222")
	args, err := sshArgs(u)
	if err != nil || !slices.Equal(args[4:], []string{"-l", "me", "-p", "2222", "--", "example.com", "docker", "system", "dial-stdio"}) {
		t.Errorf("args = %q, err = %v", args, err)
	}
	if _, err := sshArgs(&url.URL{Scheme: "ssh", Host: "-oProxyCommand=x"}); err == nil {
		t.Error("a host that looks like an option must be refused")
	}
}

func TestDialUnixAndCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix tools")
	}
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := Endpoint{Address: "unix://" + sock}.Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()

	c, err = dialCommand("cat")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Errorf("read %q, %v", buf, err)
	}

	failing, err := dialCommand("sh", "-c", "echo 'no such distro' >&2; exit 1")
	if err != nil {
		t.Fatal(err)
	}
	defer failing.Close()
	if _, err := failing.Read(buf); err == nil || err == io.EOF {
		t.Errorf("the reason must be in the error, got %v", err)
	}
}
