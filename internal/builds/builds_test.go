package builds

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

const source = "Dockerfile:3\n--------------------\n   2 |     RUN echo hi\n   3 | >>> RUN echo a; \\\n   4 | >>>     exit 3\n   5 |     \n--------------------\n\n"

func TestList(t *testing.T) {
	failed := `{"Name":"api","Context":"api","StartedAt":"2026-01-02T00:00:00Z","CompletedAt":"2026-01-02T00:00:01Z","Duration":1500000000,"Status":"failed",
"Error":{"Message":"exit code: 3","Name":"[2/2] RUN echo a;     exit 3","Logs":["a"],"Sources":"` + base64.StdEncoding.EncodeToString([]byte(source)) + `"},
"NumTotalSteps":5,"NumCachedSteps":1,"Labels":[{"Name":"com.docker.compose.project","Value":"shop"},{"Name":"com.docker.compose.service","Value":"api"}]}`
	records := map[string]string{
		"aa": failed,
		"bb": `{"Name":"x","Context":"/src/shop/web","Status":"completed","StartedAt":"2026-01-01T00:00:00Z","CompletedAt":"2026-01-01T00:00:01Z"}`,
		"cc": `{"Name":"x","Context":"/src/shop2","Status":"completed"}`,
		"dd": `{"Name":"x","Context":"/src/shop","Status":"completed","Labels":[{"Name":"com.docker.compose.project","Value":"other"}]}`,
	}
	asked := make(chan string, 100)
	h := &History{Docker: func(_ context.Context, args ...string) ([]byte, error) {
		if args[2] == "ls" {
			return []byte(`{"ref":"default/default/bb","created_at":"2026-01-01T00:00:00Z"}
{"ref":"default/default/aa","created_at":"2026-01-02T00:00:00Z"}
{"ref":"default/default/cc","created_at":"2025-01-02T00:00:00Z"}
{"ref":"default/default/dd","created_at":"2025-01-02T00:00:00Z"}
{"ref":"default/default/gone","created_at":"2025-01-02T00:00:00Z"}`), nil
		}
		asked <- args[3]
		if r := records[args[3]]; r != "" {
			return []byte("WARNING: something\n" + r), nil
		}
		return []byte("ERROR: no record found"), errors.New("exit status 1")
	}}
	for range 2 {
		l, err := h.List(context.Background(), "shop", "/src/shop")
		if err != nil || len(l) != 2 || l[0].Ref != "aa" || l[1].Ref != "bb" {
			t.Fatalf("%+v, %v", l, err)
		}
		f := l[0].Failure
		if l[0].Status != Failed || l[0].Service != "api" || l[0].Seconds != 1.5 || f == nil || f.File != "Dockerfile" || f.Line != 3 || f.Step != "[2/2] RUN echo a; exit 3" {
			t.Errorf("failed build: %+v, %+v", l[0], f)
		}
		want := []Source{{2, "    RUN echo hi", false}, {3, `RUN echo a; \`, true}, {4, "    exit 3", true}}
		want[0].Text = "RUN echo hi"
		if f != nil && !slices.Equal(f.Source, want) {
			t.Errorf("source: %+v", f.Source)
		}
	}
	if n := len(asked); n > 8 { // finished ones are asked once
		t.Errorf("%d questions", n)
	}
	h.Docker = func(context.Context, ...string) ([]byte, error) {
		return []byte(`ERROR: unknown command: "history"`), errors.New("exit status 1")
	}
	if _, err := h.List(context.Background(), "shop", ""); err != ErrNoHistory {
		t.Errorf("an old buildx: %v", err)
	}
	if _, err := h.Steps(context.Background(), "--help"); err == nil {
		t.Error("an option passes as a build")
	}
}

func TestParseSteps(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("line\n"))
	steps := parseSteps([]byte(strings.Join([]string{
		`{"vertexes":[{"digest":"b","name":"[2/2] RUN  make"},{"digest":"a","name":"[1/2] FROM alpine"},{"digest":"never","name":"[3/3] RUN x"}]}`,
		`{"vertexes":[{"digest":"a","name":"[1/2] FROM alpine","started":"2026-01-01T00:00:00Z","completed":"2026-01-01T00:00:00Z","cached":true}]}`,
		`{"vertexes":[{"digest":"b","name":"[2/2] RUN  make","started":"2026-01-01T00:00:01Z"}]}`,
		`{"logs":[{"vertex":"b","stream":1,"data":"` + data + `"}]}`,
		`{"vertexes":[{"digest":"b","name":"[2/2] RUN  make","started":"2026-01-01T00:00:01Z","completed":"2026-01-01T00:00:03.5Z","error":"exit code: 1"}]}`,
		`ERROR: exit code: 1`,
	}, "\n")))
	if len(steps) != 2 || !steps[0].Cached || steps[1].Name != "[2/2] RUN make" || steps[1].Seconds != 2.5 || steps[1].Log != "line\n" || steps[1].Error == "" {
		t.Errorf("%+v", steps)
	}
}
