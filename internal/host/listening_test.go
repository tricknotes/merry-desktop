package host

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// The app in the container dies, and what started it stays (F-32).
func TestEngineUsualPorts(t *testing.T) {
	ctx := context.Background()
	e := newEngineProject(t, "merry-test-ports", map[string]string{"compose.yml": `services:
  web: {image: "alpine:3.22", init: true, command: ["sh", "-c", "nc -lk -p 5005 -e true & echo $$! >/tmp/pid; while :; do sleep 1; done"]}
  worker: {image: "alpine:3.22", init: true, command: sleep 600}
`})
	e.compose("up", "-d")
	later := time.Duration(0)
	e.board.Now = func() time.Time { return time.Now().Add(later) }
	check := func(service string, want inventory.Health, unchecked bool) inventory.Service {
		t.Helper()
		p := e.load()
		s := p.Services[slices.IndexFunc(p.Services, func(s inventory.Service) bool { return s.Name == service })]
		if s.Health != want || s.Unchecked != unchecked {
			t.Errorf("after %v: %s = %s %q, unchecked %v", later, service, s.Health, s.Reason, s.Unchecked)
		}
		return s
	}
	time.Sleep(time.Second)
	check("web", inventory.OK, false)
	check("worker", inventory.OK, true)
	later = 2 * time.Minute
	check("web", inventory.OK, false)
	e.compose("exec", "-T", "web", "sh", "-c", "kill $(cat /tmp/pid)")
	later = 10 * time.Minute
	check("web", inventory.Starting, false)
	later = 13 * time.Minute
	if s := check("web", inventory.Warning, false); !strings.Contains(s.Reason, "5005") || !slices.Equal(s.ClosedPorts, []int{5005}) {
		t.Errorf("web = %+v", s)
	}
	if err := e.board.ForgetPorts(ctx, e.name, "web"); err != nil {
		t.Fatal(err)
	}
	check("web", inventory.OK, true)
}
