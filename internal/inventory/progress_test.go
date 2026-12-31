package inventory

import (
	"slices"
	"testing"
	"time"
)

func ctr(state string, h Health) Container {
	return Container{ID: state, State: state, Health: h, Reason: "why"}
}

func svc(name string, c Container, deps ...Dependency) Service {
	return Service{Name: name, Health: c.Health, Containers: []Container{c}, DependsOn: deps}
}

func on(name, condition string) Dependency { return Dependency{Service: name, Condition: condition} }

func TestChecks(t *testing.T) {
	up, ended := ctr("running", OK), ctr("exited", Done)
	for _, tc := range []struct {
		name     string
		services []Service
		want     Progress // of the first one
	}{
		{"all run", []Service{svc("a", up)}, Ready},
		{"healthcheck starts", []Service{svc("a", ctr("running", Starting))}, Waiting},
		{"compose has not started it yet", []Service{svc("a", ctr("created", Stopped))}, Waiting},
		{"could not start", []Service{svc("a", ctr("created", Failed))}, Broken},
		{"unhealthy may recover", []Service{svc("a", ctr("running", Failed))}, Trouble},
		{"restarting may recover", []Service{svc("a", ctr("restarting", Failed))}, Trouble},
		{"crashed", []Service{svc("a", ctr("exited", Failed))}, Broken},
		{"stopped", []Service{svc("a", ctr("exited", Stopped))}, Broken},
		{"job ended", []Service{svc("job", ended), svc("a", up, on("job", "service_completed_successfully"))}, Ready},
		{"job runs", []Service{{Name: "job", Health: Starting, Containers: []Container{up}}, svc("a", ctr("created", Stopped), on("job", "service_completed_successfully"))}, Waiting},
		{"needed service ended with 0", []Service{svc("idp", ended), svc("portal", up, on("idp", "service_started"))}, Broken},
		{"needed service is absent", []Service{{Name: "idp", Absent: true}, svc("portal", up, on("idp", "service_started"))}, Broken},
		{"stopped with 0, nothing runs", []Service{svc("db", ended)}, Broken},
		{"stopped with 0, the one that needs it is absent", []Service{{Name: "app", Absent: true, DependsOn: []Dependency{on("db", "service_started")}}, svc("db", ended)}, Broken},
		{"a job ended, the rest is about to start", []Service{svc("seed", ended), svc("a", ctr("created", Stopped))}, Waiting},
		{"a job without a dependent ended", []Service{svc("seed", ended), svc("a", up)}, Ready},
		{"only docker compose run", []Service{{Name: "a", Health: Stopped, Containers: []Container{{State: "exited", Health: Done, OneOff: true}}}}, Broken},
		{"service of another profile", []Service{{Name: "debug", Absent: true}, svc("a", up)}, Ready},
	} {
		if got := Checks(Project{Services: tc.services})[0]; got.Progress != tc.want {
			t.Errorf("%s: %+v, want %s", tc.name, got, tc.want)
		}
	}
}

func TestChecksTellStoppedFromFailed(t *testing.T) {
	for _, tc := range []struct {
		c    Container
		want bool
	}{
		{ctr("exited", Done), true}, {ctr("exited", Stopped), true}, {ctr("exited", Failed), false}, {ctr("running", OK), false},
	} {
		if got := Checks(Project{Services: []Service{svc("a", tc.c)}})[0]; got.Stopped != tc.want {
			t.Errorf("%s: %+v, want stopped = %v", tc.c.Health, got, tc.want)
		}
	}
}

func TestChecksPutCausesFirst(t *testing.T) {
	bad := ctr("exited", Failed)
	got := Checks(Project{Services: []Service{
		svc("api", bad, on("db", "service_healthy")), svc("db", bad), svc("web", ctr("running", OK), on("api", "service_started")),
	}})
	if got[0].Service != "db" || got[1].Service != "api" || !slices.Equal(got[1].BlockedBy, []string{"db"}) || got[2].Service != "web" {
		t.Errorf("checks = %+v", got)
	}
}

func TestWaiter(t *testing.T) {
	type step struct {
		at       int // seconds
		progress Progress
		restarts int
		want     Progress
	}
	for name, steps := range map[string][]step{
		"ready after it settles": {{0, Ready, 0, Waiting}, {1, Ready, 0, Waiting}, {2, Ready, 0, Ready}},
		"ends at once":           {{0, Ready, 0, Waiting}, {1, Broken, 0, Broken}},
		"recovers":               {{0, Trouble, 0, Waiting}, {20, Trouble, 0, Waiting}, {25, Ready, 0, Waiting}, {27, Ready, 0, Ready}},
		"stays unhealthy":        {{0, Trouble, 0, Waiting}, {29, Trouble, 0, Waiting}, {30, Trouble, 0, Broken}},
		"looks fine between restarts": {{0, Ready, 1, Waiting}, {3, Ready, 1, Waiting}, {4, Trouble, 2, Waiting}, {5, Ready, 2, Waiting},
			{14, Ready, 3, Waiting}, {20, Ready, 4, Waiting}, {34, Ready, 5, Broken}},
		"restarted long ago": {{0, Ready, 3, Waiting}, {10, Ready, 3, Ready}},
	} {
		var w Waiter
		start := time.Now()
		for _, s := range steps {
			got := w.Next([]Check{{Service: "a", Progress: s.progress, restarts: s.restarts}}, start.Add(time.Duration(s.at)*time.Second))
			if got != s.want {
				t.Errorf("%s at %d s: %s, want %s", name, s.at, got, s.want)
			}
		}
	}
}
