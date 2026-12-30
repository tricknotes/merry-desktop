package main

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/tricknotes/merry-desktop/internal/folders"
	"github.com/tricknotes/merry-desktop/internal/inventory"
)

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
		var absent []string
		for _, s := range p.Services {
			if s.Absent {
				absent = append(absent, s.Name)
				continue
			}
			if !all && (s.Health == inventory.OK || s.Health == inventory.Done || p.Health == inventory.Stopped) {
				continue
			}
			line := fmt.Sprintf("    %s  %s", marks[s.Health], s.Name)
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

func (a *app) clean(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "表示するだけでなく、削除する")
	asJSON := fs.Bool("json", false, "JSON で出力する")
	project := fs.String("project", "", "このプロジェクトのものだけを対象にする(「確かめてから消すもの」も含む)")
	keepVolumes := fs.Bool("keep-volumes", false, "ボリュームは消さない")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("余分な引数があります: %s", strings.Join(fs.Args(), " "))
	}
	plan, err := a.board.Cleanup(ctx)
	if err != nil {
		return err
	}
	picked := pick(plan, *project, *keepVolumes)
	if !*yes {
		if *asJSON {
			return writeJSON(a.out, map[string]any{"plan": plan, "selected": picked})
		}
		printPlan(a, plan, picked)
		return nil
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

// pick returns what the window would select at first, or everything offered
// for one project. A running container is never picked here.
func pick(plan inventory.Plan, project string, keepVolumes bool) []inventory.Removal {
	picked := []inventory.Removal{}
	for _, s := range plan.Sections {
		for _, g := range s.Groups {
			if project == "" && !s.Preselect || project != "" && g.Project != project || s.ID == inventory.SectionRunning {
				continue
			}
			for _, i := range g.Items {
				if keepVolumes && i.Kind == inventory.KindVolume {
					continue
				}
				r := inventory.Removal{Kind: i.Kind, ID: i.ID, Name: i.Name}
				if s.ID == inventory.SectionGone {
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
				fmt.Fprintf(a.out, "    %s %s %s%s\n", box, kinds[i.Kind], i.Name, size)
			}
		}
	}
	fmt.Fprintf(a.out, "\n[x] の %d 件(約 %s)は -yes をつけると削除します。ほかは画面(merry ui)か -project で選びます。\n", len(picked), formatSize(total))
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
