package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// markUnchecked is for a container that runs, when nothing tells about the
// program inside.
const markUnchecked = "? 動作中(healthcheck なし)"

var marks = map[inventory.Health]string{
	inventory.OK: "✓ 正常", inventory.Starting: "… 準備中", inventory.Warning: "! 注意",
	inventory.Failed: "✗ 異常", inventory.Done: "✓ 完了", inventory.Stopped: "- 停止",
}

func (a *app) status(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "JSON で出力する")
	if err := fs.Parse(args); err != nil {
		return err
	}
	snap, err := a.board.Load(ctx)
	if err != nil {
		return err
	}
	if names := fs.Args(); len(names) > 0 {
		snap.Projects = slices.DeleteFunc(snap.Projects, func(p inventory.Project) bool { return !slices.Contains(names, p.Name) })
		if len(snap.Projects) == 0 {
			return fmt.Errorf("プロジェクトがありません: %s", strings.Join(names, ", "))
		}
	}
	if *asJSON {
		return writeJSON(a.out, snap)
	}
	printStatus(a, snap, fs.NArg() > 0)
	return nil
}

func printStatus(a *app, snap inventory.Snapshot, all bool) {
	shown := 0
	for _, p := range snap.Projects {
		if len(p.Services) == 0 && !all {
			continue // only volumes are left: that is for clean
		}
		shown++
		fmt.Fprintf(a.out, "%s  %s", marks[p.Health], p.Name)
		if p.Dir != "" {
			fmt.Fprintf(a.out, "  %s", p.Dir)
		}
		if p.Folder.State == folders.Missing {
			fmt.Fprint(a.out, "(フォルダなし)")
		}
		fmt.Fprintln(a.out)
		for _, u := range p.Unmet() {
			fmt.Fprintf(a.out, "    ! %s\n", u)
		}
		var absent []string
		for _, s := range p.Services {
			if s.Absent {
				note := s.Name
				if s.Conflict != nil {
					note += "(" + s.Conflict.Reason() + ")"
				}
				absent = append(absent, note)
				continue
			}
			if !all && (s.Health == inventory.OK || s.Health == inventory.Done || p.Health == inventory.Stopped) {
				continue
			}
			mark := marks[s.Health]
			if s.Unchecked && s.Health == inventory.OK {
				mark = markUnchecked
			}
			line := fmt.Sprintf("    %s  %s", mark, s.Name)
			if s.Reason != "" {
				line += ": " + s.Reason
			}
			for _, c := range s.Containers {
				if c.Output != "" {
					line += "(" + strings.ReplaceAll(c.Output, "\n", " ") + ")"
					break
				}
			}
			if s.Health == inventory.Failed && len(s.Affects) > 0 {
				line += " → 影響: " + strings.Join(s.Affects, ", ")
			}
			fmt.Fprintln(a.out, line)
		}
		if len(absent) > 0 {
			fmt.Fprintf(a.out, "    未作成: %s\n", strings.Join(absent, ", "))
		}
	}
	if shown == 0 {
		fmt.Fprintln(a.out, "コンテナのある Compose プロジェクトはありません。")
	}
}

// cleanOptions say what `merry clean` removes.
type cleanOptions struct {
	project     string // everything of this project
	gone        bool   // only projects whose folder is gone
	stop        bool   // also what is running
	keepVolumes bool
	keepCache   bool
}

func (a *app) clean(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	var o cleanOptions
	yes := fs.Bool("yes", false, "表示するだけでなく、削除する")
	asJSON := fs.Bool("json", false, "JSON で出力する")
	fs.StringVar(&o.project, "project", "", "この`プロジェクト`のものを、すべて対象にする(使い終わった worktree など)")
	fs.BoolVar(&o.gone, "gone", false, "フォルダがなくなったプロジェクトのものだけを対象にする")
	fs.BoolVar(&o.stop, "stop", false, "動いているコンテナも、停止して削除する(-project か -gone と使う)")
	fs.BoolVar(&o.keepVolumes, "keep-volumes", false, "ボリュームは消さない")
	fs.BoolVar(&o.keepCache, "keep-cache", false, "ビルドキャッシュは消さない")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case fs.NArg() > 0:
		return fmt.Errorf("余分な引数があります: %s", strings.Join(fs.Args(), " "))
	case o.project != "" && o.gone:
		return errors.New("-project と -gone は、どちらか1つだけを指定してください")
	case o.stop && o.project == "" && !o.gone:
		return errors.New("-stop は、-project か -gone と一緒に指定してください")
	}
	if !*asJSON {
		// Measuring big volumes and searching folders can take 10 seconds.
		fmt.Fprintln(os.Stderr, "不要なものを探し、容量を測っています…")
	}
	plan, err := a.plan(ctx, o)
	if err != nil {
		return err
	}
	picked := pick(plan, o)
	if !*yes {
		if *asJSON {
			return writeJSON(a.out, map[string]any{"plan": plan, "selected": picked})
		}
		printPlan(a, plan, picked)
		return nil
	}
	if n := running(plan); n > 0 && !o.stop && (o.project != "" || len(picked) == 0) {
		return fmt.Errorf("動いているコンテナが %d 個あるので、何も消しませんでした。-stop をつけると、停止して削除します", n)
	}
	if len(picked) == 0 {
		if *asJSON {
			return writeJSON(a.out, []inventory.Removed{})
		}
		fmt.Fprintln(a.out, "消すものはありません。")
		return nil
	}
	res, err := a.board.Remove(ctx, picked, nil)
	if err != nil {
		return err
	}
	failed := 0
	for _, r := range res {
		if r.Error != "" {
			failed++
		}
	}
	if *asJSON {
		if err := writeJSON(a.out, res); err != nil {
			return err
		}
	} else {
		for _, r := range res {
			if r.Error != "" {
				fmt.Fprintf(a.out, "✗ %s %s: %s\n", kinds[r.Kind], r.Name, r.Error)
			} else {
				fmt.Fprintf(a.out, "✓ %s %s\n", kinds[r.Kind], r.Name)
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d 件を削除できませんでした", failed)
	}
	return nil
}

var kinds = map[inventory.Kind]string{
	inventory.KindContainer: "コンテナ", inventory.KindVolume: "ボリューム", inventory.KindNetwork: "ネットワーク",
	inventory.KindImage: "イメージ", inventory.KindBuildCache: "ビルドキャッシュ",
}

// sectionProject is the only section of a plan for one project.
const sectionProject = "project"

func (a *app) plan(ctx context.Context, o cleanOptions) (inventory.Plan, error) {
	if o.project != "" {
		g, err := a.board.ProjectItems(ctx, o.project)
		if err != nil {
			return inventory.Plan{}, err
		}
		return inventory.Plan{Sections: []inventory.Section{{
			ID: sectionProject, Title: "プロジェクトのもの", Why: "ほかで使われているものは含みません。", Groups: []inventory.Group{g},
		}}}, nil
	}
	plan, err := a.board.Cleanup(ctx)
	if o.gone {
		plan.Sections = slices.DeleteFunc(plan.Sections, func(s inventory.Section) bool {
			return s.ID != inventory.SectionGone && s.ID != inventory.SectionRunning
		})
	}
	return plan, err
}

func running(plan inventory.Plan) int {
	n := 0
	for _, s := range plan.Sections {
		for _, g := range s.Groups {
			for _, i := range g.Items {
				if i.Running {
					n++
				}
			}
		}
	}
	return n
}

// pick returns what the window would select at first, or what the options ask
// for. Nothing that runs is picked without -stop.
func pick(plan inventory.Plan, o cleanOptions) []inventory.Removal {
	picked := []inventory.Removal{}
	for _, s := range plan.Sections {
		if !s.Preselect && s.ID != sectionProject && (s.ID != inventory.SectionRunning || !o.stop) {
			continue
		}
		for _, g := range s.Groups {
			if !o.stop && slices.ContainsFunc(g.Items, func(i inventory.Item) bool { return i.Running }) {
				continue
			}
			for _, i := range g.Items {
				if o.keepVolumes && i.Kind == inventory.KindVolume || o.keepCache && i.Kind == inventory.KindBuildCache {
					continue
				}
				r := inventory.Removal{Kind: i.Kind, ID: i.ID, Name: i.Name, Stop: i.Running}
				if s.ID == inventory.SectionGone || s.ID == inventory.SectionRunning {
					r.Gone = g.Project
				}
				picked = append(picked, r)
			}
		}
	}
	return picked
}

func printPlan(a *app, plan inventory.Plan, picked []inventory.Removal) {
	if len(plan.Sections) == 0 {
		fmt.Fprintln(a.out, "かたづけるものはありません。")
		return
	}
	selected := map[string]bool{}
	for _, r := range picked {
		selected[string(r.Kind)+r.ID] = true
	}
	var total int64
	for _, s := range plan.Sections {
		fmt.Fprintf(a.out, "\n%s\n  %s\n", s.Title, s.Why)
		for _, g := range s.Groups {
			fmt.Fprintf(a.out, "  %s", g.Title)
			if g.Detail != "" {
				fmt.Fprintf(a.out, " — %s", g.Detail)
			}
			fmt.Fprintln(a.out)
			for _, i := range g.Items {
				box := "[ ]"
				if selected[string(i.Kind)+i.ID] {
					box = "[x]"
					total += max(i.Size, 0)
				}
				size := ""
				if i.Size >= 0 {
					size = "  " + formatSize(i.Size)
				}
				detail := ""
				if i.Detail != "" {
					detail = "  (" + i.Detail + ")"
				}
				fmt.Fprintf(a.out, "    %s %s %s%s%s\n", box, kinds[i.Kind], i.Name, size, detail)
			}
			for _, k := range g.Kept {
				fmt.Fprintf(a.out, "    残すもの: %s %s(%s が使っています)\n", kinds[k.Kind], k.Name, strings.Join(k.UsedBy, "、"))
			}
		}
	}
	fmt.Fprintln(a.out)
	if len(picked) > 0 {
		fmt.Fprintf(a.out, "[x] の %d 件(約 %s)は -yes をつけると削除します。\n", len(picked), formatSize(total))
	}
	project := plan.Sections[0].ID == sectionProject
	if n := running(plan); n > 0 && !slices.ContainsFunc(picked, func(r inventory.Removal) bool { return r.Stop }) {
		with := "-gone -stop"
		if project {
			with = "-stop"
		}
		fmt.Fprintf(a.out, "動いているコンテナが %d 個あります。%s をつけると、停止して削除します。\n", n, with)
	}
	if !project {
		fmt.Fprintln(a.out, "ほかは、画面(merry ui)か -project <名前> で選びます。")
	}
}

func formatSize(n int64) string {
	v, units := float64(n), []string{"B", "kB", "MB", "GB", "TB"}
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
