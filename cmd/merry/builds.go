package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/builds"
	"github.com/tricknotes/merry-desktop/internal/host"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

var buildsUsage = i18n.Lazy(`使い方: merry builds [オプション] [番号か ID]

このフォルダのプロジェクトのビルドを、新しい順に表示します。
一覧の番号か ID を付けると、そのビルドの失敗した行、時間のかかった段階、出力を表示します。

  merry builds            一覧
  merry builds 1          いちばん新しいビルド
  merry builds -failed    最後に失敗したビルドの、失敗した行と出力

`, `usage: merry builds [options] [number or ID]

Lists the builds of the project of this folder, newest first.
With the number or ID of one, shows its failed line, slowest steps and output.

  merry builds            the list
  merry builds 1          the newest build
  merry builds -failed    the failed line and the output of the last failed build

`)

var buildMarks = map[builds.Status]i18n.Phrase{
	builds.Completed: i18n.Lazy("✓ 成功", "✓ Succeeded"), builds.Failed: i18n.Lazy("✗ 失敗", "✗ Failed"), builds.Running: i18n.Lazy("… 実行中", "… Running"), builds.Canceled: i18n.Lazy("- 中止", "- Canceled"),
}

// builds shows the build history of a project (F-46).
func (a *app) builds(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("builds", flag.ContinueOnError)
	name := fs.String("project", "", i18n.T("`プロジェクト`(省くと、いまのフォルダのもの)", "`project` (default: the one of the current folder)"))
	failed := fs.Bool("failed", false, i18n.T("最後に失敗したビルドを詳しく表示する", "show the last failed build in detail"))
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
	limit := fs.Int("n", 10, i18n.T("一覧に出す`件数`", "`number` of builds to list"))
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), buildsUsage)
		fs.PrintDefaults()
	}
	ref, err := projectArgs(fs, args)
	if err != nil {
		return err
	}
	project, dir, err := a.whose(ctx, *name)
	if err != nil {
		return err
	}
	history := host.NewHistory(a.board)
	list, err := history.List(ctx, project, dir)
	if err != nil {
		return err
	}
	if ref == "" && !*failed {
		list = list[:min(len(list), max(*limit, 0))]
		if *asJSON {
			return writeJSON(a.out, list)
		}
		printBuilds(a.out, project, list)
		return nil
	}
	i := findBuild(list, ref)
	if i < 0 && ref == "" {
		fmt.Fprintf(a.out, i18n.T("%s の失敗したビルドは、履歴にありません。\n", "The history has no failed build of %s.\n"), project)
		return nil
	}
	if i < 0 {
		return errors.New(i18n.T("そのビルドはありません(merry builds で一覧を表示します)", "There is no such build (merry builds lists them)"))
	}
	steps, err := history.Steps(ctx, list[i].Ref)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(a.out, struct {
			builds.Build
			Details []builds.Step `json:"details"`
		}{list[i], steps})
	}
	printBuild(a.out, list[i], steps)
	return nil
}

// findBuild takes the number in the list or the start of the ID. Without
// either, it finds the last build that failed.
func findBuild(list []builds.Build, ref string) int {
	if n, err := strconv.Atoi(ref); err == nil && n >= 1 && n <= len(list) {
		return n - 1
	}
	return slices.IndexFunc(list, func(b builds.Build) bool {
		return ref != "" && strings.HasPrefix(b.Ref, ref) || ref == "" && b.Status == builds.Failed
	})
}

// whose finds the project. After a first build that failed, it has no
// container yet, so docker compose is asked too.
func (a *app) whose(ctx context.Context, name string) (project, dir string, err error) {
	p, err := a.project(ctx, name)
	if err == nil {
		return p.Name, p.Dir, nil
	}
	if name != "" {
		return "", "", err
	}
	cwd, werr := os.Getwd()
	if werr != nil {
		return "", "", err
	}
	place, perr := a.envs.Dir(cwd, nil)
	if perr != nil {
		return "", "", err
	}
	if d, ok := a.identify(ctx, place); ok {
		return d.name, place.Dir, nil
	}
	return "", "", err
}

func seconds(s float64) string {
	if s < 60 {
		return fmt.Sprintf(i18n.T("%.1f 秒", "%.1f s"), s)
	}
	return fmt.Sprintf(i18n.T("%d 分 %d 秒", "%d min %d s"), int(s)/60, int(s)%60)
}

func buildName(b builds.Build) string {
	if b.Service != "" {
		return b.Service
	}
	return b.Name
}

func printBuilds(out io.Writer, project string, list []builds.Build) {
	if len(list) == 0 {
		fmt.Fprintf(out, i18n.T("%s のビルドは、履歴にありません。\n", "The history has no builds of %s.\n"), project)
		return
	}
	for i, b := range list {
		fmt.Fprintf(out, i18n.T("%2d  %s  %s  %s  %s(%d 段階のうち %d はキャッシュ)  %s\n", "%2d  %s  %s  %s  %s (%d steps, %d cached)  %s\n"),
			i+1, buildMarks[b.Status], buildName(b), b.Started.Local().Format(time.DateTime), seconds(b.Seconds), b.Steps, b.Cached, b.Ref)
		if f := b.Failure; f != nil && f.Line > 0 {
			fmt.Fprintf(out, "        %s:%d %s\n", f.File, f.Line, f.Step)
		}
	}
}

func printBuild(out io.Writer, b builds.Build, steps []builds.Step) {
	fmt.Fprintf(out, "%s  %s  %s  %s  %s\n", buildMarks[b.Status], buildName(b), b.Started.Local().Format(time.DateTime), seconds(b.Seconds), b.Ref)
	if f := b.Failure; f != nil {
		fmt.Fprintf(out, "\n%s\n", f.Message)
		if f.File != "" {
			fmt.Fprintf(out, "\n%s:%d\n", f.File, f.Line)
		}
		for _, s := range f.Source {
			mark := "   "
			if s.Failed {
				mark = ">>>"
			}
			fmt.Fprintf(out, "%5d %s %s\n", s.Line, mark, s.Text)
		}
		text := strings.Join(f.Logs, "\n")
		for _, s := range steps { // the whole output is better, if it is there
			if s.Name == f.Step && s.Log != "" {
				lines := strings.Split(strings.TrimRight(s.Log, "\n"), "\n")
				text = strings.Join(lines[max(0, len(lines)-50):], "\n")
			}
		}
		if text != "" {
			fmt.Fprintf(out, i18n.T("\n出力:\n%s", "\nOutput:\n%s"), indent(text))
		}
	}
	slow := slices.DeleteFunc(slices.Clone(steps), func(s builds.Step) bool { return s.Cached || s.Seconds < 0.1 })
	slices.SortStableFunc(slow, func(x, y builds.Step) int { return int((y.Seconds - x.Seconds) * 1000) })
	if len(slow) > 0 {
		fmt.Fprintln(out, i18n.T("\n時間のかかった段階:", "\nSlowest steps:"))
	}
	for _, s := range slow[:min(len(slow), 5)] {
		fmt.Fprintf(out, "%10s  %s\n", seconds(s.Seconds), s.Name)
	}
}
