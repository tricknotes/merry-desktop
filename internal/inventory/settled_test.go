package inventory

import (
	"testing"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
)

func TestSettled(t *testing.T) {
	for _, tt := range []struct {
		name, listState, listStatus, state, health string
		exit                                       int
		want                                       Health
	}{
		{"stopped a moment ago", "running", "Up 3 seconds (healthy)", "exited", "unhealthy", 143, Stopped},
		{"started a moment ago", "exited", "Exited (0) 1 second ago", "running", "starting", 0, Starting},
		{"both agree", "running", "Up 3 seconds (unhealthy)", "running", "healthy", 0, Failed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var d dockerapi.ContainerDetail
			d.State.Status, d.State.ExitCode = tt.state, tt.exit
			d.State.Health = &dockerapi.Health{Status: tt.health}
			rc := settled(dockerapi.Container{State: tt.listState, Status: tt.listStatus}, d)
			if c := container(rc, d, true); c.State != tt.state || c.Health != tt.want {
				t.Errorf("%s, %s (%s)", c.State, c.Health, c.Reason)
			}
		})
	}
}
