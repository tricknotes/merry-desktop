package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/builds"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

func testPlan() inventory.Plan {
	item := func(kind inventory.Kind, name string) inventory.Item {
		return inventory.Item{Kind: kind, ID: name, Name: name, Size: 1500}
	}
	return inventory.Plan{Sections: []inventory.Section{
		{ID: inventory.SectionGone, Preselect: true, Groups: []inventory.Group{{Title: "old", Project: "old",
			Items: []inventory.Item{item(inventory.KindContainer, "c"), item(inventory.KindVolume, "v")}}}},
		{ID: inventory.SectionRunning, Groups: []inventory.Group{{Title: "ghost", Project: "ghost", Items: []inventory.Item{{Kind: inventory.KindContainer, ID: "run", Running: true}}}}},
		{ID: inventory.SectionReview, Groups: []inventory.Group{{Title: "x", Project: "down", Items: []inventory.Item{item(inventory.KindVolume, "data")}}}},
	}}
}

func picked(rs []inventory.Removal) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID+"/"+r.Gone)
	}
	return strings.Join(out, " ")
}

func TestPick(t *testing.T) {
	project := func(isRunning bool) inventory.Plan {
		return inventory.Plan{Sections: []inventory.Section{{ID: sectionProject, Groups: []inventory.Group{{Project: "p", Items: []inventory.Item{
			{Kind: inventory.KindContainer, ID: "c", Running: isRunning}, {Kind: inventory.KindVolume, ID: "v"},
		}}}}}}
	}
	for _, tc := range []struct {
		name string
		plan inventory.Plan
		o    cleanOptions
		want string
	}{
		{"as the window", testPlan(), cleanOptions{}, "c/old v/old"},
		{"without volumes", testPlan(), cleanOptions{keepVolumes: true}, "c/old"},
		{"with what runs", testPlan(), cleanOptions{gone: true, stop: true}, "c/old v/old run/ghost"},
		{"a project", project(false), cleanOptions{project: "p"}, "c/ v/"},
		{"a running project", project(true), cleanOptions{project: "p"}, ""},
		{"a running project, stop", project(true), cleanOptions{project: "p", stop: true}, "c/ v/"},
	} {
		got := pick(tc.plan, tc.o)
		if picked(got) != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, picked(got), tc.want)
		}
	}
}

func TestPrintPlanMarksWhatIsSelected(t *testing.T) {
	var out bytes.Buffer
	plan := testPlan()
	printPlan(&app{out: &out}, plan, pick(plan, cleanOptions{}))
	for _, want := range []string{"[x] ボリューム v  1.5 kB", "[ ] ボリューム data", "2 件(約 3.0 kB)", "動いているコンテナが 1 個"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRebuildArgs(t *testing.T) {
	files, services, fresh, err := rebuildArgs([]string{"-f", "a.yml", "api", "-fresh-volumes", "--file=b.yml", "web"})
	if err != nil || !fresh || !slices.Equal(files, []string{"a.yml", "b.yml"}) || !slices.Equal(services, []string{"api", "web"}) {
		t.Errorf("files %v, services %v, fresh %v, %v", files, services, fresh, err)
	}
	for _, bad := range [][]string{nil, {"-f", "a.yml"}, {"--build", "api"}, {"api", "-f"}} {
		if _, _, _, err := rebuildArgs(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestFindBuild(t *testing.T) {
	list := []builds.Build{{Ref: "4abc", Status: builds.Completed}, {Ref: "x2", Status: builds.Failed}, {Ref: "x3", Status: builds.Failed}}
	for ref, want := range map[string]int{"": 1, "1": 0, "3": 2, "4": 0, "4abc": 0, "x3": 2, "9": -1, "0": -1} {
		if got := findBuild(list, ref); got != want {
			t.Errorf("findBuild(%q) = %d, want %d", ref, got, want)
		}
	}
}

func TestExplainRebuild(t *testing.T) {
	project := func(id, state string) inventory.Project {
		return inventory.Project{Services: []inventory.Service{{Name: "api", Containers: []inventory.Container{{ID: id, Service: "api", State: state}}}}}
	}
	for _, tc := range []struct {
		after inventory.Project
		kept  bool
	}{
		{project("a", "running"), true}, {project("a", "exited"), false}, {project("b", "running"), false}, {inventory.Project{}, false},
	} {
		var out bytes.Buffer
		explainRebuild(&out, project("a", "running"), tc.after, []string{"api"})
		if got := strings.Contains(out.String(), "api は、前のコンテナのまま動いています"); got != tc.kept {
			t.Errorf("after %+v:\n%s", tc.after, out.String())
		}
	}
}
