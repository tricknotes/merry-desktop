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
	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

// markUnchecked is for a container that runs, when nothing tells about the
// program inside.
var markUnchecked = i18n.Lazy("? 動作中(healthcheck なし)", "? Running (no healthcheck)")

var marks = map[inventory.Health]i18n.Phrase{
	inventory.OK: i18n.Lazy("✓ 正常", "✓ OK"), inventory.Starting: i18n.Lazy("… 準備中", "… Starting"), inventory.Warning: i18n.Lazy("! 注意", "! Warning"),
	inventory.Failed: i18n.Lazy("✗ 異常", "✗ Failed"), inventory.Done: i18n.Lazy("✓ 完了", "✓ Done"), inventory.Stopped: i18n.Lazy("- 停止", "- Stopped"),
}

func (a *app) status(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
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
			return fmt.Errorf(i18n.T("プロジェクトがありません: %s", "There is no such project: %s"), strings.Join(names, ", "))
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
			fmt.Fprint(a.out, i18n.T("(フォルダなし)", " (folder is gone)"))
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
					note += i18n.Paren(s.Conflict.Reason())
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
					line += i18n.Paren(strings.ReplaceAll(c.Output, "\n", " "))
					break
				}
			}
			if s.Health == inventory.Failed && len(s.Affects) > 0 {
				line += i18n.T(" → 影響: ", " → affects: ") + strings.Join(s.Affects, ", ")
			}
			fmt.Fprintln(a.out, line)
		}
		if len(absent) > 0 {
			fmt.Fprintf(a.out, i18n.T("    未作成: %s\n", "    Not created: %s\n"), strings.Join(absent, ", "))
		}
	}
	if shown == 0 {
		fmt.Fprintln(a.out, i18n.T("コンテナのある Compose プロジェクトはありません。", "There are no Compose projects with containers."))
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
	yes := fs.Bool("yes", false, i18n.T("表示するだけでなく、削除する", "remove the resources instead of only listing them"))
	asJSON := fs.Bool("json", false, i18n.T("JSON で出力する", "print JSON"))
	fs.StringVar(&o.project, "project", "", i18n.T("この`プロジェクト`のものを、すべて対象にする(使い終わった worktree など)", "everything of this `project` (such as a worktree you are done with)"))
	fs.BoolVar(&o.gone, "gone", false, i18n.T("フォルダがなくなったプロジェクトのものだけを対象にする", "only projects whose folder is gone"))
	fs.BoolVar(&o.stop, "stop", false, i18n.T("動いているコンテナも、停止して削除する(-project か -gone と使う)", "also stop and remove running containers (with -project or -gone)"))
	fs.BoolVar(&o.keepVolumes, "keep-volumes", false, i18n.T("ボリュームは消さない", "keep volumes"))
	fs.BoolVar(&o.keepCache, "keep-cache", false, i18n.T("ビルドキャッシュは消さない", "keep the build cache"))
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case fs.NArg() > 0:
		return fmt.Errorf(i18n.T("余分な引数があります: %s", "Unexpected arguments: %s"), strings.Join(fs.Args(), " "))
	case o.project != "" && o.gone:
		return errors.New(i18n.T("-project と -gone は、どちらか1つだけを指定してください", "Use either -project or -gone, not both"))
	case o.stop && o.project == "" && !o.gone:
		return errors.New(i18n.T("-stop は、-project か -gone と一緒に指定してください", "Use -stop together with -project or -gone"))
	}
	if !*asJSON {
		// Measuring big volumes and searching folders can take 10 seconds.
		fmt.Fprintln(os.Stderr, i18n.T("不要なものを探し、容量を測っています…", "Looking for unused resources and measuring their size…"))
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
		return fmt.Errorf(i18n.T("動いているコンテナが %d 個あるので、何も消しませんでした。-stop をつけると、停止して削除します", "Nothing was removed, because containers are running (%d). Add -stop to stop and remove them"), n)
	}
	if len(picked) == 0 {
		if *asJSON {
			return writeJSON(a.out, []inventory.Removed{})
		}
		fmt.Fprintln(a.out, i18n.T("消すものはありません。", "There is nothing to remove."))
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
		return fmt.Errorf(i18n.T("%d 件を削除できませんでした", "Could not be removed: %d"), failed)
	}
	return nil
}

var kinds = map[inventory.Kind]i18n.Phrase{
	inventory.KindContainer: i18n.Lazy("コンテナ", "Container"), inventory.KindVolume: i18n.Lazy("ボリューム", "Volume"), inventory.KindNetwork: i18n.Lazy("ネットワーク", "Network"),
	inventory.KindImage: i18n.Lazy("イメージ", "Image"), inventory.KindBuildCache: i18n.Lazy("ビルドキャッシュ", "Build cache"),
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
			ID: sectionProject, Title: i18n.T("プロジェクトのもの", "Everything of the project"), Why: i18n.T("ほかで使われているものは含みません。", "Without what others use."), Groups: []inventory.Group{g},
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
		fmt.Fprintln(a.out, i18n.T("かたづけるものはありません。", "There is nothing to clean up."))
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
				fmt.Fprintf(a.out, i18n.T("    残すもの: %s %s(%s が使っています)\n", "    Stays: %s %s (used by %s)\n"), kinds[k.Kind], k.Name, strings.Join(k.UsedBy, i18n.T("、", ", ")))
			}
		}
	}
	fmt.Fprintln(a.out)
	if len(picked) > 0 {
		fmt.Fprintf(a.out, i18n.T("[x] の %d 件(約 %s)は -yes をつけると削除します。\n", "Add -yes to remove what is marked [x] (%d, about %s).\n"), len(picked), formatSize(total))
	}
	project := plan.Sections[0].ID == sectionProject
	if n := running(plan); n > 0 && !slices.ContainsFunc(picked, func(r inventory.Removal) bool { return r.Stop }) {
		with := "-gone -stop"
		if project {
			with = "-stop"
		}
		fmt.Fprintf(a.out, i18n.T("動いているコンテナが %d 個あります。%s をつけると、停止して削除します。\n", "Containers are running (%d). Add %s to stop and remove them.\n"), n, with)
	}
	if !project {
		fmt.Fprintln(a.out, i18n.T("ほかは、画面(merry ui)か -project <名前> で選びます。", "Pick the others in the window (merry ui) or with -project <name>."))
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
