package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/inventory"
)

func testPlan() inventory.Plan {
	item := func(kind inventory.Kind, name string) inventory.Item {
		return inventory.Item{Kind: kind, ID: name, Name: name, Size: 1500}
	}
	return inventory.Plan{Sections: []inventory.Section{
		{ID: inventory.SectionGone, Preselect: true, Groups: []inventory.Group{{Title: "old", Project: "old",
			Items: []inventory.Item{item(inventory.KindContainer, "c"), item(inventory.KindVolume, "v")}}}},
		{ID: inventory.SectionRunning, Groups: []inventory.Group{{Title: "ghost", Project: "ghost", Items: []inventory.Item{item(inventory.KindContainer, "run")}}}},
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
	for _, tc := range []struct {
		project string
		keep    bool
		want    string
	}{
		{"", false, "c/old v/old"},
		{"", true, "c/old"},
		{"down", false, "data/"},
		{"ghost", false, ""}, // running: only in the window
	} {
		if got := picked(pick(testPlan(), tc.project, tc.keep)); got != tc.want {
			t.Errorf("pick(%q, %v) = %q, want %q", tc.project, tc.keep, got, tc.want)
		}
	}
}

func TestPrintPlanMarksWhatIsSelected(t *testing.T) {
	var out bytes.Buffer
	plan := testPlan()
	printPlan(&app{out: &out}, plan, pick(plan, "", false))
	for _, want := range []string{"[x] ボリューム v  1.5 kB", "[ ] ボリューム data", "2 件(約 3.0 kB)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
