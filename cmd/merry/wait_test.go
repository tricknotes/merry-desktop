package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

func TestChooseProject(t *testing.T) {
	services := []inventory.Service{{Name: "a"}}
	projects := []inventory.Project{
		{Name: "shop", Dir: "/src/shop", Services: services}, {Name: "left", Dir: "/src/shop"},
		{Name: "one", Dir: "/src/two", Services: services}, {Name: "two", Dir: "/src/two", Services: services},
	}
	for _, tc := range []struct{ name, dir, want string }{
		{"left", "/", "left"}, {"", "/src/shop", "shop"}, {"", "/src/shop/app/models", "shop"},
		{"", "/src/two", ""}, {"", "/src", ""}, {"nope", "/src/shop", ""},
	} {
		p, err := choose(projects, tc.name, tc.dir)
		if p.Name != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("choose(%q, %q) = %q, %v", tc.name, tc.dir, p.Name, err)
		}
	}
}

func TestPrintReport(t *testing.T) {
	var out bytes.Buffer
	printReport(&out, report{Project: "shop", Result: inventory.Broken, Services: []finding{
		{Check: inventory.Check{Service: "db", Progress: inventory.Broken, Reason: "だめ", Affects: []string{"api"}, Output: "no\nindex"}, Logs: []logLine{{Text: "boom"}}},
		{Check: inventory.Check{Service: "cache", Progress: inventory.Broken, Stopped: true, Reason: "止まっています"}},
		{Check: inventory.Check{Service: "web", Progress: inventory.Ready}},
	}, Absent: []string{"app", "seed"}, Missing: []envs.Variable{{Name: "SECRET", Services: []string{"api"}}}})
	for _, want := range []string{"✗ 異常  db: だめ", "影響: api", "      no\n      index\n", "      boom\n", "SECRET(api)", "- 停止  cache: 止まっています", "未作成: app, seed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "web") {
		t.Errorf("a ready service is shown:\n%s", out.String())
	}
}

func TestPrintReportOfUnmetNeed(t *testing.T) {
	var out bytes.Buffer
	printReport(&out, report{Project: "portal", Result: inventory.Ready, Needs: []inventory.Need{{Project: "idp", Progress: inventory.Broken, Reason: "止まっています"}}})
	if got := out.String(); strings.Contains(got, "✓") || !strings.Contains(got, "依存先の準備ができていません") || !strings.Contains(got, "依存先の idp: 止まっています") {
		t.Errorf("the headline hides the need:\n%s", got)
	}
}
