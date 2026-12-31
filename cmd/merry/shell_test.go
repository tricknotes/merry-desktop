package main

import (
	"slices"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

func TestShellArgs(t *testing.T) {
	r, err := shellArgs([]string{"-u", "root", "db", "--project=shop", "--", "psql", "-U", "x"})
	if err != nil || r.user != "root" || r.service != "db" || r.project != "shop" || !slices.Equal(r.command, []string{"psql", "-U", "x"}) {
		t.Errorf("%+v, %v", r, err)
	}
	for _, bad := range [][]string{{"-u"}, {"db", "psql"}, {"-x"}, {"db", "--"}} {
		if _, err := shellArgs(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestInside(t *testing.T) {
	c := func(id, state string, oneOff bool) inventory.Container {
		return inventory.Container{ID: id, State: state, OneOff: oneOff}
	}
	p := inventory.Project{Name: "shop", Services: []inventory.Service{
		{Name: "api", Containers: []inventory.Container{c("run", "running", true), c("api", "running", false)}},
		{Name: "db", Containers: []inventory.Container{c("db", "running", false)}},
		{Name: "job", Containers: []inventory.Container{c("job", "exited", false)}},
	}}
	for service, want := range map[string]string{"api": "api", "db": "db", "job": "", "nope": "", "": ""} {
		if got, err := inside(p, service); got.ID != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", service, got.ID, err)
		}
	}
	p.Services = p.Services[1:]
	if got, err := inside(p, ""); got.ID != "db" || err != nil {
		t.Errorf("the only one: %q, %v", got.ID, err)
	}
}
