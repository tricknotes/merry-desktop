package inventory

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEngineShell(t *testing.T) {
	m := realManager(t)
	const name = "merry-test-shell"
	docker := func(args ...string) string { return docker(t, "", args...) }
	docker("run", "-d", "--init", "--name", name, "alpine:3.22", "sleep", "600")
	t.Cleanup(func() { docker("rm", "-f", name) })

	ctx := context.Background()
	open := func(user string) *Shell {
		t.Helper()
		s, err := m.OpenShell(ctx, name, user, 97, 31)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var got string // what is not looked at yet
	until := func(s *Shell, want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			o := s.Read(100 * time.Millisecond)
			got += string(o.Data)
			if _, rest, ok := strings.Cut(got, want); ok {
				got = rest
				return
			}
			if o.Ended {
				break
			}
		}
		t.Fatalf("no %q in %q", want, got)
	}

	s := open("")
	_ = s.Write([]byte("stty size; echo \"$TERM $(id -un)\"\n"))
	until(s, "31 97")
	until(s, "xterm-256color root")
	if err := s.Resize(ctx, 120, 40); err != nil {
		t.Error(err)
	}
	_ = s.Write([]byte("stty size\n"))
	until(s, "40 120")
	_ = s.Write([]byte("exit 7\n"))
	var o ShellOutput
	for i := 0; i < 10 && !o.Ended; i++ {
		o = s.Read(time.Second)
	}
	if !o.Ended || o.ExitCode != 7 {
		t.Errorf("after exit 7: %+v", o)
	}
	if err := s.Write([]byte("x")); err != ErrShellEnded {
		t.Errorf("write after the end: %v", err)
	}

	// Closing the window ends the shell and what runs in it.
	s, got = open("nobody"), ""
	_ = s.Write([]byte("id -un; sleep 456\n"))
	until(s, "nobody")
	time.Sleep(300 * time.Millisecond)
	s.Close()
	time.Sleep(time.Second)
	if left := docker("exec", name, "ps", "-o", "pid,args"); strings.Contains(left, "456") || strings.Contains(left, " sh") {
		t.Errorf("still running:\n%s", left)
	}

	docker("exec", name, "rm", "/bin/sh")
	s = open("")
	o = s.Read(5 * time.Second)
	if o.Error != ErrNoShell.Error() || !o.Ended || len(o.Data) != 0 {
		t.Errorf("without a shell: %+v", o)
	}
	docker("stop", "-t", "0", name)
	if _, err := m.OpenShell(ctx, name, "", 80, 24); err == nil {
		t.Error("a shell in a stopped container")
	}
}
