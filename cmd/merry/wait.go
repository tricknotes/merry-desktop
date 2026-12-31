package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/envs"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// How `merry wait` ends, besides 0.
const (
	exitBroken  exitCode = 1
	exitTimeout exitCode = 124 // as timeout(1)
)

// report is what wait and why say about a project (F-39).
type report struct {
	Project string `json:"project"`
	Dir     string `json:"dir"`
	// Result is ready, broken or waiting (the time was up).
	Result   inventory.Progress `json:"result"`
	Services []finding          `json:"services"`
	// Absent are the services without a container, whether needed or not.
	Absent []string `json:"absent"`
	// Conflicts are ports and container names that something else has (F-40).
	Conflicts []inventory.Conflict `json:"conflicts"`
	// Needs are the projects this one is linked to (F-41). They do not change
	// Result.
	Needs []inventory.Need `json:"needs"`
	// Missing are the environment variables without a value.
	Missing []envs.Variable `json:"missingVariables"`
	// EnvError says why the variables are not known, if so.
	EnvError string `json:"envError"`
}

type finding struct {
	inventory.Check
	Logs []logLine `json:"logs"`
}

type logLine struct {
	Time   time.Time `json:"time"`
	Stderr bool      `json:"stderr"`
	Text   string    `json:"text"`
}

// choose returns the named project or, without a name, the one of the folder
// the user is in.
func choose(projects []inventory.Project, name, dir string) (inventory.Project, error) {
	if name != "" {
		i := slices.IndexFunc(projects, func(p inventory.Project) bool { return p.Name == name })
		if i < 0 {
			return inventory.Project{}, fmt.Errorf(i18n.T("プロジェクトがありません: %s(merry status で一覧を表示します)", "There is no such project: %s (merry status lists them)"), name)
		}
		return projects[i], nil
	}
	for d := dir; ; d = filepath.Dir(d) {
		var here []inventory.Project
		for _, p := range projects {
			if p.Dir == d && len(p.Services) > 0 {
				here = append(here, p)
			}
		}
		if len(here) == 1 {
			return here[0], nil
		}
		if len(here) > 1 {
			names := make([]string, len(here))
			for i, p := range here {
				names[i] = p.Name
			}
			return inventory.Project{}, fmt.Errorf(i18n.T("このフォルダのプロジェクトが複数あります。名前を指定してください: %s", "This folder has several projects. Give a name: %s"), strings.Join(names, ", "))
		}
		if filepath.Dir(d) == d {
			return inventory.Project{}, errors.New(i18n.T("このフォルダのプロジェクトのコンテナがありません。merry up で起動するか、プロジェクト名を指定してください", "The project of this folder has no containers. Start it with merry up, or give the name of a project"))
		}
	}
}

func (a *app) project(ctx context.Context, name string) (inventory.Project, error) {
	dir, err := os.Getwd()
	if err != nil {
		return inventory.Project{}, err
	}
	snap, err := a.board.Load(ctx)
	if err != nil {
		return inventory.Project{}, err
	}
	p, err := choose(snap.Projects, name, dir)
	if err == nil && len(p.Containers()) == 0 {
		err = fmt.Errorf(i18n.T("%s のコンテナがありません。merry up で起動してください", "%s has no containers. Start it with merry up"), p.Name)
	}
	return p, err
}

// projectArgs parses options before and after an optional project name.
func projectArgs(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	if fs.NArg() == 0 {
		return "", nil
	}
	name := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf(i18n.T("余分な引数があります: %s", "Unexpected arguments: %s"), strings.Join(fs.Args(), " "))
	}
	return name, nil
}

func (a *app) wait(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
	limit := fs.Duration("timeout", 5*time.Minute, i18n.T("待つ`時間`の上限", "longest `time` to wait"))
	tail := fs.Int("tail", 20, i18n.T("失敗したサービスごとに表示するログの`行数`", "`lines` of the log to show for each failed service"))
	name, err := projectArgs(fs, args)
	if err != nil {
		return err
	}
	p, err := a.project(ctx, name)
	if err != nil {
		return err
	}
	if !*asJSON {
		fmt.Fprintf(os.Stderr, i18n.T("%s の準備が終わるのを待っています…\n", "Waiting until %s is ready…\n"), p.Name)
	}
	var w inventory.Waiter
	end := time.Now().Add(*limit)
	for {
		checks := inventory.Checks(p)
		result := w.Next(checks, time.Now())
		if result != inventory.Waiting || !time.Now().Before(end) {
			r := report{Project: p.Name, Dir: p.Dir, Result: result, Absent: absent(p), Conflicts: conflicts(p), Needs: p.Needs}
			if result != inventory.Ready {
				a.explain(ctx, &r, p, checks, *tail)
			} else {
				r.Services, r.Missing = findings(checks), []envs.Variable{}
			}
			if err := a.print(r, *asJSON); err != nil {
				return err
			}
			switch result {
			case inventory.Broken:
				return exitBroken
			case inventory.Waiting:
				return exitTimeout
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		if p, err = a.project(ctx, p.Name); err != nil {
			return err
		}
	}
}

func (a *app) why(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("why", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
	tail := fs.Int("tail", 20, i18n.T("サービスごとに表示するログの`行数`", "`lines` of the log to show for each service"))
	name, err := projectArgs(fs, args)
	if err != nil {
		return err
	}
	p, err := a.project(ctx, name)
	if err != nil {
		return err
	}
	checks := inventory.Checks(p)
	r := report{Project: p.Name, Dir: p.Dir, Result: inventory.Ready, Absent: absent(p), Conflicts: conflicts(p), Needs: p.Needs}
	for _, c := range checks {
		if c.Progress == inventory.Broken || c.Progress == inventory.Trouble {
			r.Result = inventory.Broken
			break
		}
		if c.Progress == inventory.Waiting {
			r.Result = inventory.Waiting
		}
	}
	a.explain(ctx, &r, p, checks, *tail)
	return a.print(r, *asJSON)
}

func conflicts(p inventory.Project) []inventory.Conflict {
	return append([]inventory.Conflict{}, p.Conflicts()...)
}

func absent(p inventory.Project) []string {
	out := []string{}
	for _, s := range p.Services {
		if s.Absent {
			out = append(out, s.Name)
		}
	}
	return out
}

func findings(checks []inventory.Check) []finding {
	out := make([]finding, len(checks))
	for i, c := range checks {
		out[i] = finding{Check: c, Logs: []logLine{}}
	}
	return out
}

// explain adds what helps to find the cause. What cannot be read is left out:
// the state of the services is worth showing without it.
func (a *app) explain(ctx context.Context, r *report, p inventory.Project, checks []inventory.Check, tail int) {
	r.Services, r.Missing = findings(checks), []envs.Variable{}
	for i := range r.Services {
		f := &r.Services[i]
		ids := f.Containers
		if len(ids) == 0 && (f.Progress != inventory.Ready || f.Unchecked) { // it only looks fine now
			for _, s := range p.Services {
				if s.Name == f.Service {
					for _, c := range s.Containers {
						ids = append(ids, c.ID)
					}
				}
			}
		}
		if len(ids) == 0 || tail <= 0 {
			continue
		}
		lines, err := a.board.Logs(ctx, inventory.LogRequest{Containers: ids, Tail: tail})
		if err != nil {
			continue
		}
		for _, l := range lines[max(0, len(lines)-tail):] {
			f.Logs = append(f.Logs, logLine{l.Time, l.Stderr, l.Text})
		}
	}
	place, err := a.envs.Project(p, a.board.Engine(ctx).Endpoint)
	if err == nil {
		var c envs.Config
		if c, err = a.envs.Store.Get(place.Key); err == nil {
			var v envs.View
			if v, err = host.ReadFor(ctx, place, c, p); err == nil {
				for _, x := range v.Variables {
					if x.State == envs.Missing && !x.Later {
						r.Missing = append(r.Missing, x)
					}
				}
			}
		}
	}
	if err != nil {
		r.EnvError = err.Error()
	}
}

func (a *app) print(r report, asJSON bool) error {
	if asJSON {
		return writeJSON(a.out, r)
	}
	printReport(a.out, r)
	return nil
}

var progressMarks = map[inventory.Progress]i18n.Phrase{
	inventory.Broken: i18n.Lazy("✗ 異常", "✗ Failed"), inventory.Trouble: i18n.Lazy("✗ 異常", "✗ Failed"), inventory.Waiting: i18n.Lazy("… 準備中", "… Starting"),
}

func printReport(out io.Writer, r report) {
	unmet := (inventory.Project{Needs: r.Needs}).Unmet()
	switch {
	case r.Result == inventory.Ready && len(unmet) > 0:
		fmt.Fprintf(out, i18n.T("! %s: このプロジェクトのサービスは準備ができていますが、依存先の準備ができていません。\n", "! %s: its services are ready, but a project it depends on is not.\n"), r.Project)
	case r.Result == inventory.Ready && slices.ContainsFunc(r.Services, func(f finding) bool { return f.Unchecked }):
		fmt.Fprintf(out, i18n.T("✓ %s: コンテナはすべて動いています。中のアプリを確かめられないサービスがあります。\n", "✓ %s: all containers are running. For some services, the program inside cannot be checked.\n"), r.Project)
	case r.Result == inventory.Ready:
		fmt.Fprintf(out, i18n.T("✓ %s: すべてのサービスの準備ができています。\n", "✓ %s: all services are ready.\n"), r.Project)
	case r.Result == inventory.Waiting:
		fmt.Fprintf(out, i18n.T("… %s: まだ準備中のサービスがあります。\n", "… %s: some services are still starting.\n"), r.Project)
	default:
		fmt.Fprintf(out, i18n.T("✗ %s: このままでは準備が終わらないサービスがあります。\n", "✗ %s: some services will not get ready like this.\n"), r.Project)
	}
	for _, u := range unmet {
		fmt.Fprintf(out, "\n! %s\n", u)
	}
	for _, f := range r.Services {
		if f.Progress == inventory.Ready && f.Unchecked {
			fmt.Fprintf(out, i18n.T("\n%s  %s: 待ち受けているポートもないので、中のアプリは確かめていません\n", "\n%s  %s: it listens on no port either, so the program inside was not checked\n"), markUnchecked, f.Service)
			printLogs(out, f)
		}
		if f.Progress == inventory.Ready {
			continue
		}
		mark := progressMarks[f.Progress]
		if f.Stopped {
			mark = marks[inventory.Stopped]
		}
		fmt.Fprintf(out, "\n%s  %s: %s\n", mark, f.Service, f.Reason)
		if len(f.BlockedBy) > 0 {
			fmt.Fprintf(out, i18n.T("    先に調べるサービス: %s\n", "    Look at these first: %s\n"), strings.Join(f.BlockedBy, ", "))
		}
		if len(f.Affects) > 0 {
			fmt.Fprintf(out, i18n.T("    影響: %s\n", "    Affects: %s\n"), strings.Join(f.Affects, ", "))
		}
		if f.Output != "" {
			fmt.Fprintf(out, i18n.T("    healthcheck の出力:\n%s", "    Output of the healthcheck:\n%s"), indent(f.Output))
		}
		printLogs(out, f)
	}
	if len(r.Absent) > 0 {
		fmt.Fprintf(out, i18n.T("\n未作成: %s\n", "\nNot created: %s\n"), strings.Join(r.Absent, ", "))
	}
	for _, c := range r.Conflicts {
		if c.Name != "" { // a port is the reason of its service
			fmt.Fprintf(out, "    %s\n", c.Reason())
		}
	}
	if len(r.Missing) > 0 {
		fmt.Fprintln(out, i18n.T("\n値のない環境変数(merry env で、値の取り出し方を決められます):", "\nEnvironment variables without a value (merry env sets where the values come from):"))
		for _, v := range r.Missing {
			fmt.Fprintf(out, "    %s%s\n", v.Name, i18n.Paren(strings.Join(v.Services, ", ")))
		}
	}
	if r.EnvError != "" && r.Result != inventory.Ready {
		fmt.Fprintf(out, i18n.T("\n環境変数は調べられませんでした: %s\n", "\nCould not check the environment variables: %s\n"), r.EnvError)
	}
}

func printLogs(out io.Writer, f finding) {
	if len(f.Logs) == 0 {
		return
	}
	fmt.Fprintln(out, i18n.T("    ログ:", "    Log:"))
	for _, l := range f.Logs {
		fmt.Fprint(out, indent(l.Text))
	}
}

func indent(s string) string {
	return "      " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n      ") + "\n"
}
