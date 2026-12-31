package inventory

import (
	"testing"

	"github.com/tricknotes/merry-desktop/internal/dockerapi"
)

func TestServicesWithoutContainers(t *testing.T) {
	var f fake
	f.container("app", "db", "running", "Up 3 minutes", "")
	p := Build(f.raw, nil, now).Projects[0]
	declared, err := ParseConfig([]byte(`{"name":"app","services":{
		"db":{"image":"postgres"},
		"migrate":{"image":"app","environment":{"PASSWORD":"x"},"depends_on":{"db":{"condition":"service_healthy","required":true}}},
		"web":{"build":{"context":"."},"depends_on":{"migrate":{"condition":"service_completed_successfully"},"db":{"condition":"service_started"}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	addAbsent(&p, declared, nil)
	if len(p.Services) != 3 || p.Health != OK || service(t, p, "db").Absent {
		t.Fatalf("project = %s with %d services", p.Health, len(p.Services))
	}
	web := service(t, p, "web")
	if !web.Absent || len(web.DependsOn) != 2 || web.DependsOn[0].Missing || !web.DependsOn[1].Missing {
		t.Errorf("web = %+v", web)
	}
}

// What the user did not create cannot be removed either.
func TestAbsentServicesAreNotOfferedForCleanup(t *testing.T) {
	var f fake
	f.container("app", "db", "running", "Up 3 minutes", "")
	snap := Build(f.raw, nil, now)
	addAbsent(&snap.Projects[0], []Declared{{Name: "web"}}, nil)
	plan := PlanCleanup(snap, dockerapi.DiskUsage{}, nil, now)
	for _, s := range plan.Sections {
		for _, g := range s.Groups {
			t.Errorf("offered: %+v", g)
		}
	}
}
