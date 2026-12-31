package builds

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	}, "\n")), record{}.masker())
	if len(steps) != 2 || !steps[0].Cached || steps[1].Name != "[2/2] RUN make" || steps[1].Seconds != 2.5 || steps[1].Log != "line\n" || steps[1].Error == "" {
		t.Errorf("%+v", steps)
	}
}

func TestSecretsAreHidden(t *testing.T) {
	const token = "canary-value-12345"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	record := `{"Status":"failed","CompletedAt":"2026-01-01T00:00:01Z","BuildArgs":[{"Name":"SHOP_TOKEN","Value":"` + token + `"},{"Name":"SHOP_SECRET","Value":"true"},{"Name":"VERSION","Value":"1.27.4-alpine"}],
"Error":{"Message":"failed: ` + token + `","Name":"[2/2] RUN echo ` + token + `","Logs":["using ` + token + `"],"Sources":"` + b64("Dockerfile:1\n   1 | >>> RUN echo "+token+"\n") + `"},
"Labels":[{"Name":"com.docker.compose.project","Value":"shop"}]}`
	logs := []string{`{"vertexes":[{"digest":"a","name":"[2/2] RUN  echo ` + token + ` 1.27.4-alpine true","started":"2026-01-01T00:00:00Z","error":"no ` + token + `"}]}`}
	// The secret comes in two parts, and where the log is cut.
	for _, part := range []string{"x" + token[:5], token[5:] + strings.Repeat("y", maxLog-5), strings.Repeat("z", maxLog), "https://" + token + "2:x@git.example/ ghp_" + strings.Repeat("a", 36)} {
		logs = append(logs, `{"logs":[{"vertex":"a","data":"`+b64(part)+`"}]}`)
	}
	inspect := errors.New("exit status 1")
	h := &History{Docker: func(_ context.Context, args ...string) ([]byte, error) {
		switch args[2] {
		case "ls":
			return []byte(`{"ref":"d/d/aa","created_at":"2026-01-01T00:00:00Z"}`), nil
		case "logs":
			return []byte(strings.Join(logs, "\n")), nil
		}
		return []byte(record), inspect
	}}
	if steps, err := h.Steps(context.Background(), "aa"); err == nil {
		t.Errorf("steps of an unknown build: %+v", steps)
	}
	inspect = nil
	steps, err := h.Steps(context.Background(), "aa")
	if err != nil || len(steps) != 1 {
		t.Fatalf("%+v, %v", steps, err)
	}
	if want := "[2/2] RUN echo xxxxx 1.27.4-alpine true"; steps[0].Name != want {
		t.Errorf("name %q, want %q", steps[0].Name, want)
	}
	if !strings.HasSuffix(steps[0].Log, "https://xxxxx@git.example/ xxxxx") {
		t.Errorf("log ends with %q", steps[0].Log[max(0, len(steps[0].Log)-80):])
	}
	list, err := h.List(context.Background(), "shop", "")
	if err != nil || len(list) != 1 || list[0].Failure == nil || len(list[0].Failure.Source) != 1 {
		t.Fatalf("%+v, %v", list, err)
	}
	for _, v := range []any{steps, list} {
		out, err := json.Marshal(v)
		if err != nil || strings.Contains(string(out), token) || strings.Contains(string(out), token[5:]) {
			t.Errorf("the token is shown: %.300s, %v", out, err)
		}
	}
}
